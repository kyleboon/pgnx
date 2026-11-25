# pgnx Engine Analysis Implementation Plan — `pgnx analyze` (port of uci-analyser)

> **Status: NOT STARTED** (plan written 2026-11-25). Spec: [`docs/superpowers/specs/2026-10-30-pgnx-engine-analysis-design.md`](../specs/2026-10-30-pgnx-engine-analysis-design.md) (Approved; its *Review amendments* section A1–A20 overrides the earlier text where they differ, and this plan follows the amendments). Tracking: beads epic `pgnx-engine` (one child task per task below, `pgnx-engine.2` … `pgnx-engine.14`; `pgnx-engine.1` was this plan).

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Claim the matching beads task (`bd update <id> --claim`) before starting one and close it when its commit lands. Tests never run a real engine: every engine in the test suite is `internal/fakeuci`, re-executed from the test binary.

**Goal:** `pgnx analyze` annotates PGN games with a UCI engine's evaluations (`%eval` comments, assessment NAGs, best-line variations, ACPL/blunder/top-1 summary tags), or writes uci-analyser's XML or a JSONL report, over a pool of engine processes with an evaluation cache; `pgnx filter` selects games by those summaries; `pgnx info` reports them; `pgnx convert --no-eval` strips them.

**Architecture:** Two new library packages, `uci` (engine process and protocol; imports `chess` only) and `analysis` (walks a replayed game, drives `uci`, produces a `Report`, annotates, writes XML/JSONL, caches, matches eval criteria; imports `chess`, `pgn`, `replay`, `uci`); a module-root `internal/fakeuci` stub engine; `pgn` gains the `[%name …]` comment-command grammar and `transform` gains `StripEval`. `pipeline`, `filter` and `output` are untouched (spec A1, A4, A5). `analyze` is the pipeline's third caller: the order-sensitive work (tag observation, in-order writing) stays on the main goroutine; `Process` + analyse + annotate run per game in a bounded in-order window over the engine pool.

**Tech Stack:** Go (pinned in `mise.toml`), cobra (CLI only), standard library (`os/exec`, `bufio`, `encoding/json`, `encoding/xml` for the structural test only). Reference C++: `~/code/uci-analyser` (`analyse.cpp` `sendGame`, `obtainEvaluations`, `extractInfo`, `saveEvaluation`, `worse_move`, `showEvaluationsForMove`, `outputTag`, `readGame`; `engine.cpp` `initEngine`, `go`, `searchMoves`, `setPosition`; `evaluation.cpp` `extractInfo`). Example input/output: `example-uci.pgn`, `example-output.xml` there.

## Global Constraints

Unchanged from Phases 1–4, plus the engine specifics:

- Module `github.com/kyleboon/pgnx`; GPL-3.0; cobra only under `cmd/`; library packages never `os.Exit`, never panic on user input, never write to stdout/stderr (`uci` writes to the engine's stdin only).
- Every task: `mise run ci` clean before committing (build, vet, gofmt, tidy, race tests, goreleaser check). Conventional commit messages. Tests run under `-race`, so every goroutine the pool and window start must be joined.
- **Oracle:** uci-analyser is the oracle for `-f xml` layout only (spec *Conformance*). Everything else in this family has no byte-level oracle; the fixtures under `cmd/pgnx/testdata/engine/` are pgnx's own, generated with `fakeuci` and reviewed by hand once.
- **No real engine in tests.** `grep -r 'stockfish' --include='*_test.go'` must find nothing but help text. The manual Stockfish smoke is Task 13 and is not CI.
- **Streaming (ADR 0003):** the only cross-game state is the engine pool, the cache, the `inOrder` window of at most `--parallel` outcomes, and the aggregate counters of `info`. No slice of games anywhere. The cache is the one deliberate tension with ADR 0003's "a few words per game": it holds every searched position's lines in memory (roughly 200 bytes × MultiPV per position), it exists only when the user names `--cache`, and a 20-ply search dominates its cost by orders of magnitude; Task 13's ADR 0006 records this, and a bounded or indexed cache is a later change behind the same `Cache` interface.
- **Dependency direction:** `chess` ← `uci`; `chess`,`pgn`,`replay`,`uci` ← `analysis`; `internal/fakeuci` imports `chess` only and ranks its own lines (it never imports `uci`, so `uci`'s tests can use it without a cycle); `pipeline`, `filter`, `output`, `eco`, `dedup` never import `uci` or `analysis`; `transform` imports `pgn` for `StripCommand`, never `analysis`; only `cmd/pgnx` composes.
- **Side-effect discipline:** `analysis.Annotate` is the only function in the family that mutates a `*pgn.Game` (comments, NAGs, variations, the summary tags); `transform.StripEval` is the only other new mutation. `uci` and the report/xml/jsonl writers never mutate.
- **Pipeline purity:** `pipeline/` is not modified. Analysis runs on `Outcome.Game` with `Outcome.ReplayToEmit()` after `Process` returns.
- **Perspective rule:** `uci.Score` is stored as the engine reports it (side to move of the searched position). Only `analysis` converts: to white's for `%eval` and JSONL, never for XML, to the mover's (no conversion needed, the mover is the side to move) for loss.

## Fixtures and oracles

| What | Where | Used by |
|---|---|---|
| uci-analyser example output | `analysis/testdata/uci-analyser/example-output.xml`, `example-uci.pgn` (copied verbatim from `~/code/uci-analyser`, GPL-3.0 like pgnx; note the origin in a `README.md` beside them) | Task 7 structural test (element tree and attribute names, not values) |
| Engine fixtures | `cmd/pgnx/testdata/engine/*.pgn` inputs (fools-mate, a game with existing comments/NAGs/variations, a FEN-start game, a `BookDepth "4"` game, a stalemate ending, an already-annotated game) and `*.expected.{pgn,xml,jsonl}` outputs generated with `fakeuci` | Task 9 CLI goldens, Tasks 10–12 |
| Stub engine | `internal/fakeuci` | every engine test |

---

### Task 1: `uci` — `Score`, `Compare`, `info` line parsing

**Files:**
- Create: `uci/doc.go`, `uci/score.go`, `uci/info.go`
- Test: `uci/score_test.go`, `uci/info_test.go`

**Interfaces:**
- `type Kind uint8` (`CP`, `Mate`); `type Bound uint8` (`Exact`, `Lower`, `Upper`); `type Score struct{ Kind Kind; Value int; Bound Bound }` — `Value` is centipawns for `CP`, moves to mate for `Mate` (negative: the side to move is mated), as the engine reports it.
- `func Compare(a, b Score) int` — the total order of `saveEvaluation`/`worse_move`: winning mates (shorter first) > centipawns (higher first) > losing mates (longer first); `-1` when `a` is better. `func (s Score) Negate() Score` flips perspective (`Mate` negates `Value`; a `Lower` bound becomes `Upper`). `func (s Score) Clamp(limit int) int` — centipawns clamped to ±limit, a mate is ±limit (spec: loss and ACPL use 1000). `func (s Score) String() string` — `"cp 35"`, `"mate 3"`, `"cp 35 lowerbound"` (the UCI spelling, for the cache and diagnostics).
- `type Line struct{ PV []string; Score Score; Depth, SelDepth int; MultiPV int; Nodes, NPS int64; Time time.Duration }`; `func ParseInfo(line string) (Line, bool)` — a `bool` false for an `info` line without `score` or `pv` (`info string …`, `currmove` lines); unknown tokens are skipped as `evaluation.cpp extractInfo` skips them; tokens after `pv` are the moves (`pv` is last in every engine; a `string` token ends parsing).

- [ ] **Step 1: Failing tests.** `TestCompareTotalOrder` over a shuffled table of `cp -50, cp 0, cp 35, mate 1, mate 3, mate -1, mate -5, cp 900` sorted into `mate 1, mate 3, cp 900, cp 35, cp 0, cp -50, mate -5, mate -1` (and `sort.SliceStable` with `Compare` is idempotent); `TestNegate` (cp, mate, bound flip); `TestClamp` (cp 1500 → 1000, mate -2 → -1000); `TestParseInfo` table: a Stockfish line with every field; `score mate -3`; `lowerbound`/`upperbound`; a line with no `multipv` (MultiPV 0 → treated as 1 by the caller); promotions `e7e8q` in the pv; a Leela line with `wdl` and `tbhits` tokens; `info string …` → false; `info depth 1 currmove e2e4 currmovenumber 1` → false.
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Commit** — `feat(uci): Score ordering and info-line parsing (saveEvaluation, extractInfo)`

---

### Task 2: `internal/fakeuci` — the chess-powered stub engine

**Files:**
- Create: `internal/fakeuci/fakeuci.go` (the engine loop), `internal/fakeuci/hook.go` (`Hook`, `Path`, `Env`)
- Test: `internal/fakeuci/fakeuci_test.go` (drives the stub over pipes with `os/exec` of the test binary itself; `TestMain` calls `Hook()`)

**Interfaces (spec A2):**
- `func Hook()` — when `PGNX_FAKEUCI` is set in the environment, runs the engine on stdin/stdout and exits 0; otherwise returns. `func Path() string` returns `os.Args[0]`. `func Env(knobs ...string) []string` returns `PGNX_FAKEUCI=1` plus the knobs (`FAKEUCI_STOP_AT_DEPTH=k`, `FAKEUCI_DIE_AFTER=n`, `FAKEUCI_DELAY_MS=n`, `FAKEUCI_NO_ID=1`, `FAKEUCI_IGNORE_QUIT=1`, `FAKEUCI_ECHO=1` echoes every command received as `info string echo <command>`).
- Protocol: `uci` → `id name fakeuci 1.0`, `id author pgnx`, `option name MultiPV type spin default 1 min 1 max 500`, `option name UCI_AnalyseMode type check default false`, `uciok`; `isready` → `readyok`; `setoption name N value V` (stores; `MultiPV` is honoured); `ucinewgame`; `position startpos|fen … [moves …]` applied with `chess`; `go` with `depth N`, `nodes N` (depth = N/1000 rounded up, min 1), `movetime T` (depth = T/100 ms, min 1), `infinite` (depth 100), optional `searchmoves m…`; per depth d = 1..N and per rank k ≤ MultiPV: `info depth d seldepth d multipv k score <s> nodes <d*1000> nps 1000000 time <d> pv <move> [<reply>]` where `<reply>` is the opponent's first legal move by UCI order (so every pv has two plies unless the move ends the game); then `bestmove <best>`. Score of a move: `mate 1` if it mates; `cp 0` if it stalemates; else material of the position after it from the mover's view in centipawns (P 100, N/B 300, R 500, Q 900). Ranks with the stub's own rule (mating moves first, then centipawns descending, ties by UCI string); it imports `chess` only. `stop` → `bestmove` now. `quit` → exit 0 (unless `FAKEUCI_IGNORE_QUIT`). Unknown commands are ignored, as real engines do.

- [ ] **Step 1: Failing tests.** `TestHandshake` (id name, two options, uciok); `TestGoDepthMultiPV` on startpos with `MultiPV 3`, depth 2: three ranks per depth, `bestmove` last, scores all `cp 0` and ranks in UCI order (`a2a3`, `a2a4`, `b1a3`); `TestMateScore` from `rnb1kbnr/pppp1ppp/8/4p3/6Pq/5P2/PPPPP2P/RNBQKBNR w` (`...Qh4#` already played is black's; use a position where the mover mates in one) returns `mate 1` ranked first; `TestSearchMoves` restricts the ranks; `TestStopAtDepth` emits `bestmove` after depth k; `TestDieAfter` exits after n `go`s; `TestNoID`; `TestEcho`.
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Commit** — `test(fakeuci): chess-powered UCI stub engine re-executed from the test binary`

---

### Task 3: `uci/engine.go` — process, handshake, options, `Search`, cancellation, `Close`

**Files:**
- Create: `uci/engine.go`, `uci/errors.go`
- Test: `uci/engine_test.go` (`TestMain` calls `fakeuci.Hook()`)

**Interfaces (spec Library API, A16):**
- `type Config struct{ Path string; Args []string; Options map[string]string; MultiPV int; Env []string; Stderr io.Writer; StartTimeout, QuitTimeout time.Duration }`; `func Start(ctx context.Context, cfg Config) (*Engine, error)` — starts the process, sends `uci`, collects `id name` and `option name` lines until `uciok` (`initEngine`), sends `setoption name UCI_AnalyseMode value true`, `setoption name MultiPV value N`, then `cfg.Options` in sorted name order (`std::map` order in `setOptions`), `ucinewgame`, `isready`/`readyok`, exactly `initEngine`'s sequence. No `id name` → `ErrNoIdentity`; no `uciok` within `StartTimeout` → `ErrNoUCIOK`; both wrap the exec error if the process died.
- `func (e *Engine) ID() string`; `func (e *Engine) Options() []string` (the option names the engine declared, for `--set-option` validation diagnostics only — an undeclared name is sent anyway, as `setOptions` does).
- `func (e *Engine) SetOption(name, value string) error`; `func (e *Engine) NewGame(ctx) error` (`ucinewgame` + `isready`).
- `type Position struct{ FEN string; Moves []string }` (`FEN` empty: `startpos`); `type Limits struct{ Depth, Nodes int; MoveTime time.Duration; MultiPV int; SearchMoves []string }`; `func (l Limits) String() string` — `"depth 20"`, `"nodes 1000000"`, `"movetime 2000"` (the `go` arguments, also the cache's limit string); `func (l Limits) Validate() error` (exactly one of Depth/Nodes/MoveTime, MultiPV ≥ 1).
- `func (e *Engine) Search(ctx, pos Position, lim Limits) ([]Line, error)` — `position …`, `go …`, reads until `bestmove`; **highest-depth-per-first-move collection** (spec *Depth matching*): keeps, per `PV[0]`, the line with the greatest `Depth` seen (ties: latest), returns them sorted best-first by a stable sort on `Compare` with ties left in the engine's MultiPV rank order (`saveEvaluation` inserts only on a strictly better score; spec A19), never by move text. A line without a pv is skipped. `ctx` done → sends `stop`, drains to `bestmove` (bounded by `QuitTimeout`), returns `ctx.Err()`. EOF or a read error → `*ExitError{Err, State *os.ProcessState}` (`errors.Is(err, ErrEngineExited)`), after which every method returns it.
- `func (e *Engine) Close() error` — `quit`, wait `QuitTimeout`, kill; idempotent.

- [ ] **Step 1: Failing tests.** `TestStartHandshake` (ID, options declared, `UCI_AnalyseMode`/`MultiPV`/user options/`ucinewgame`/`isready` sent in that order, asserted on the stub's `FAKEUCI_ECHO=1` lines); `TestSearchDepth`, `TestSearchNodes`, `TestSearchMoveTime` (each limit reaches `bestmove`; lines sorted best-first; `MultiPV` ranks present); `TestSearchTiesKeepRankOrder` (startpos: every line `cp 0`, returned in the stub's rank order, not alphabetical); `TestSearchMoves`; `TestHighestDepthCollection` with `FAKEUCI_STOP_AT_DEPTH=2` and `Depth: 5`: lines returned with `Depth == 2`, no error (the uci-analyser "Internal error" case); `TestSearchCancel` (a cancelled ctx with `FAKEUCI_DELAY_MS=500` returns `context.Canceled` and the engine is still usable for the next `Search`); `TestEngineDies` (`FAKEUCI_DIE_AFTER=1`: the second `Search` returns an error satisfying `errors.Is(_, ErrEngineExited)` within a second, never hangs); `TestNoIdentity`; `TestCloseKillsOnIgnoredQuit` (`FAKEUCI_IGNORE_QUIT=1`, `QuitTimeout: 100ms`, `Close` returns within 1 s); `TestStartMissingBinary` (exec error, exit path for the CLI's exit 1).
- [ ] **Step 2: Implement.** One reader goroutine owns stdout (`bufio.Scanner` with a 1 MiB buffer: no 100-byte static buffer) and feeds a channel; `Search` consumes it. Stderr goes to `cfg.Stderr` or `io.Discard`.
- [ ] **Step 3: Commit** — `feat(uci): engine process, handshake, Search with every limit and highest-depth collection, cancellation`

---

### Task 4: `uci/pool.go`

**Files:**
- Create: `uci/pool.go`
- Test: `uci/pool_test.go`

**Interfaces:**
- `func NewPool(ctx, cfg Config, n int) (*Pool, error)` — starts `n` engines (all or nothing: a failure closes the ones started and returns it); `func (p *Pool) Acquire(ctx) (*Engine, error)` blocks for a free live engine, returns `ErrPoolDead` when every engine has exited; `func (p *Pool) Release(e *Engine)` — an engine whose last error was `ErrEngineExited` is retired, not returned to the free list (spec: no restart); `func (p *Pool) ID() string` (the first engine's id); `func (p *Pool) Live() int`; `func (p *Pool) Close() error` joins every engine's `Close`.

- [ ] **Step 1: Failing tests.** `TestPoolAcquireRelease` (n=2, 8 goroutines each `Acquire`/`Search`/`Release`, at most 2 in flight, measured with an atomic counter); `TestPoolRetiresDeadEngine` (`FAKEUCI_DIE_AFTER=1`, n=2: after both die, `Acquire` returns `ErrPoolDead`, `Live() == 0`); `TestPoolStartFailureClosesAll` (bad path).
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Commit** — `feat(uci): Pool of N engines with acquire/release and dead-engine retirement`

---

### Task 5: `analysis` — `Report`, `Summary`, `Analyzer.Game`

**Files:**
- Create: `analysis/doc.go`, `analysis/report.go`, `analysis/analyze.go`, `analysis/book.go` (book depth and colour selection)
- Test: `analysis/report_test.go`, `analysis/analyze_test.go` (`TestMain` with `fakeuci.Hook()`), `analysis/book_test.go`

**Interfaces (spec Library API, A6, A7, A9):**
- `type Report struct{ Engine string; Limits uci.Limits; MultiPV, BookDepth int; Plies []Ply; Warnings []error }`; `type Evaluation struct{ Score uci.Score; Depth int }` (the one (score, depth) pair the package passes around: played, after, parsed `%eval`); `type Ply struct{ Index int; Color chess.Color; Played chess.Move; Lines []uci.Line; PlayedEval Evaluation; Loss int; After Evaluation; AfterFrom AfterSource }` — `Index` is the main-line index into `replay.Result.Moves`; `Lines` best-first, from the mover's perspective; `Loss = max(0, best.Clamp(1000) − PlayedEval.Score.Clamp(1000))`; `After`/`AfterFrom` per A7 (`FromNextSearch`, `FromPlayedLine`, `FromTerminalSearch`), always in the perspective of the side to move *after* the move, so the `FromPlayedLine` case is negated here, the one `Negate` call outside formatting. The terminal search's result is the last ply's `After` with `FromTerminalSearch`; there is no separate field.
- `type SideSummary struct{ Analysed, Inaccuracies, Mistakes, Blunders, Top1 int; ACPL float64 }`; `func (s SideSummary) Top1Pct() int` (integer percent, 0 when nothing analysed); `type Summary struct{ White, Black SideSummary }`; `type Thresholds struct{ Inaccuracy, Mistake, Blunder int }` (`DefaultThresholds` = 50/100/300; `Validate`: increasing and positive); `func (r *Report) Summary(t Thresholds) Summary`.
- `type Side int` (`Both`, `White`, `Black`): the colour selection here and the criterion prefix of Task 10 (`either:` parses to `Both`); `type Options struct{ Limits uci.Limits; MultiPV int; BookDepth int; Sides Side; TerminalSearch bool; Cache Cache; Thresholds Thresholds }` — `TerminalSearch` requests the extra search of the final position (A6; the CLI sets it from `--eval`); `Cache` is the interface `type Cache interface{ Get(Key) ([]uci.Line, bool); Put(Key, []uci.Line) error }` (nil: disabled) with `type Key struct{ Zobrist uint64; Engine, Options, Limit string; MultiPV int; SearchMoves string }` (A8; the file implementation is Task 8).
- `type Searcher interface{ ID() string; NewGame(ctx) error; Search(ctx, uci.Position, uci.Limits) ([]uci.Line, error) }` — satisfied by `*uci.Engine`; `type Analyzer struct{…}`; `func New(pool *uci.Pool, opts Options) *Analyzer`; `func (a *Analyzer) Game(ctx, g *pgn.Game, r *replay.Result) (*Report, error)` — acquires an engine, `NewGame`, runs the per-ply loop of spec steps 4–6 (`StartPly(g, flagDepth, logf)`; selected colours; `uci.Position{FEN: fenTag, Moves: UCI strings of Moves[0..i-1]}`; cache-first `Search`; the `searchmoves` fallback when `Played.UCI()` is not a line's `PV[0]`, merged by `Compare`; `After` per A7; the terminal search when `TerminalSearch`, the last move was analysed and the final board is neither checkmate nor stalemate), releases the engine; also `func (a *Analyzer) GameWith(ctx, s Searcher, g, r)` for tests and for `filter --engine`'s single engine. The null move (`chess.NullMove`, `--allow-null-moves`) in the main line ends analysis at that ply with a warning in `Report.Warnings` (UCI has no null move; `0000` is not portable).
- `func StartPly(g *pgn.Game, flagDepth int, warn func(string)) int` — `readGame`'s rule (A18): `BookDepth` tag 0..99 overrides; 0 with a `FEN` tag; capped at the game's ply count.

- [ ] **Step 1: Failing tests.** `TestStartPly` table (flag only; tag overrides; tag `"abc"`/`"150"` warns and uses the flag; `FEN` tag → 0; tag longer than the game → ply count); `TestSummaryHandBuilt` (a `Report` with known losses: ACPL per colour, counts at each threshold, top-1 where `Played == Lines[0].PV[0]`, `Top1Pct` rounding, a colour with nothing analysed → zero values); `TestGameFoolsMate` with fakeuci depth 2 MultiPV 3: four plies, `Loss ≥ 0`, white's `1.f3`/`2.g4` losses, black's last move `PlayedEval.Score == mate 1` and its `After` is `FromPlayedLine` (no terminal search: checkmate, A6); `TestGameSideSelection` (`White`: only even indices); `TestGameBookDepth` (tag 2 → first `Ply.Index == 2`); `TestPlayedMoveFallback` (a recording `Searcher` returning MultiPV lines without the played move: a second `Search` with `SearchMoves == [played]` is made and the merged list contains it); `TestAfterSource` (both colours: all but the last are `FromNextSearch` and equal the next ply's best score negated once; `--color white`: `FromPlayedLine`, negated from the played line; with `TerminalSearch` on a non-terminal ending: the last is `FromTerminalSearch`); `TestCacheHitSkipsSearch` (a map-backed `Cache`; the second analysis of the same game makes zero `Search` calls); `TestLossClampMate` (best `mate 2`, played `cp -300` → loss 1300); `TestNullMoveStopsAnalysis`; `TestEngineDeathSurfaces` (`FAKEUCI_DIE_AFTER`: `Game` returns an error wrapping `uci.ErrEngineExited`).
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Commit** — `feat(analysis): Report and Summary; Analyzer.Game with book depth, colour selection and the played-move fallback (sendGame)`

---

### Task 6: `pgn` comment commands; `analysis/eval.go` and `annotate.go`

**Files:**
- Create: `pgn/command.go`, `analysis/eval.go`, `analysis/annotate.go`
- Modify: `chess/move.go` (`ParseUCI`), `replay/san.go` (exported `SAN`)
- Test: `pgn/command_test.go`, `chess/move_test.go`, `replay/san_test.go`, `analysis/eval_test.go`, `analysis/annotate_test.go`, `analysis/testdata/annotated.pgn`

**Interfaces (spec `%eval`, NAG, best lines, summary tags; A3, A5, A17):**
- `pgn`: `type Command struct{ Name string; Args string }`; `func Commands(comment string) []Command` — every `[%name args]` in a comment; `func StripCommand(comment, name string) (string, bool)` — removes every `[%name …]` and collapses the whitespace it leaves, reporting whether the result is empty or whitespace only.
- `chess`: `func ParseUCI(s string) (Move, error)` — `e2e4`, `e7e8q`, `0000` → `NullMove`; castling is king from–to as every UCI engine writes it (the board decides it is a castle when applied). `replay`: `func SAN(b *chess.Board, m chess.Move) string` — the move's SAN on `b` with disambiguation and the `+`/`#` suffix, the exported face of `appendSAN`; `replay` stays the owner of SAN text (CLAUDE.md layer 3), `analysis` only calls it.
- `analysis`: `func FormatEval(s uci.Score, perspective chess.Color) string` — `perspective` is the side whose view `s` holds; the result is in white's perspective: `"0.35"`, `"-1.20"`, `"#3"`, `"#-3"`; `func ParseEval(comment string) (Evaluation, bool)` in white's perspective, accepting `[%eval 0.35]`, `[%eval #-3]`, `[%eval 0.35,20]`, surrounded by other text.
- `type AnnotateOptions struct{ Eval, NAGs bool; Thresholds Thresholds; BestLines int; OnlyWorse, SummaryTags bool }`; `func Annotate(g *pgn.Game, r *replay.Result, rep *Report, o AnnotateOptions)` — per analysed ply, in A3's order: NAG (replace the first $1–$6 in place, drop other $1–$6, else insert after the leading comments; `$6` at ≥ Inaccuracy, `$2` at ≥ Mistake, `$4` at ≥ Blunder; nothing below Inaccuracy), `%eval` comment `[%eval X]` inserted after the last non-variation annotation (uses `Ply.After`), then up to `BestLines` variations appended whose `PV[0] != Played.UCI()`, each converted to SAN by applying the PV's `chess.ParseUCI` moves to a copy of `r.BoardAt(Index)` and rendering each with `replay.SAN` (a PV move that is illegal truncates the line there) with `PrefixComments = ["[%eval X]"]` of the line's score; `OnlyWorse` gates all three on `Loss ≥ Inaccuracy`; `SummaryTags` sets `WhiteACPL` (`%.1f`), `BlackACPL`, `WhiteBlunders`, `BlackBlunders`, `WhiteTop1`, `BlackTop1`, only for colours with `Analysed > 0`, and `Annotator` per A17; the last analysed move's `%eval` comes from its `After` like every other (`FromTerminalSearch` when the terminal position was searched, A6/A7).
- `func FromGame(g *pgn.Game) (Summary, bool)` — from the summary tags when both `*ACPL` present (Top1 from `*Top1` tags, −1 when absent → `Top1Pct` reports unknown), else from consecutive `%eval` comments on main-line moves (loss = clamp(before) − clamp(after) in the mover's perspective, the before of move 0 being `0.00`; blunder counts with `DefaultThresholds`; `Top1 = -1`); false when neither exists. `func IsAnalyzed(g *pgn.Game) bool` — the `--skip-analyzed` predicate (any `%eval` on a main-line move, or a `WhiteACPL`/`BlackACPL` tag).

- [ ] **Step 1: Failing tests.** `TestCommands`/`TestStripCommand` (`{[%clk 0:05:00] [%eval 0.35]}` → clk kept; an eval-only comment → empty, true; nested brackets in args); `TestParseUCI` (normal, promotion, null, malformed); `TestSAN` (disambiguation `Nbd2`, `O-O`, `e8=Q+`, `#`); `TestFormatEvalParseEvalRoundTrip` table incl. a black-perspective score negated and `#-3`; `TestAnnotateOrder` on `annotated.pgn` (`e4 {c} $1 (1. d4) {after}`): `$1` replaced by `$2` in place; the eval comment inserted after `{after}`, the last non-variation annotation (A3); the best-line RAV appended after that, so the move renders as `e4 {c} $2 (1. d4) {after} {[%eval 0.35]} (1. Nf3 …)`; assert the emitted text via `output` in `san`; `TestAnnotateReplacesOnlyAssessmentNAGs` (`$14` kept); `TestBestLineSAN` (castling `O-O`, promotion `e8=Q+`, mate `#`); `TestOnlyWorse`; `TestSummaryTagsColorOnly` (`--color white` adds no Black tags); `TestFromGameTags`, `TestFromGameEvalComments`, `TestIsAnalyzed`.
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Commit** — `feat(analysis,pgn): %eval formatting and parsing, Annotate (NAGs, eval comments, best-line variations, summary tags), FromGame`

---

### Task 7: `analysis/xml.go` and `jsonl.go`

**Files:**
- Create: `analysis/xml.go`, `analysis/jsonl.go`, `analysis/testdata/uci-analyser/{example-output.xml,example-uci.pgn,README.md}`
- Test: `analysis/xml_test.go`, `analysis/jsonl_test.go`

**Interfaces (spec *Legacy XML*, *JSONL*, A13, A14):**
- `type XMLWriter struct{…}`; `func NewXMLWriter(w io.Writer) *XMLWriter` writes `<gamelist>\n`; `func (x *XMLWriter) Write(g *pgn.Game, r *replay.Result, rep *Report) error` writes `<game>`, `<tags>` with one `<tag name = "N" value = "V" />` per tag in game order (escaping `&`, `"`, `<`, `>`), `<moves>` with the main line in UCI strings (`replay.Result.Moves[i].Move.UCI()`) and the result on one line, `<analysis engine = "…" bookDepth = "N" searchDepth = "N" variations = "N" limit = "…" >`, per ply `<move player = "white" >`, `<played>e2e4</played>`, one `<evaluation move = "…" value = "…" depth = "N" />` per line (value as `showEvaluationsForMove`: centipawns, `mate N`, ` L`/` U` suffix; side-to-move perspective untouched), `</move>`, `</analysis>`, `</game>`; a nil `rep` with a replay writes an empty `<analysis>` (a `--skip-analyzed` pass-through); a nil replay is never passed (A13: a Broken game is not written in these formats); `func (x *XMLWriter) Close() error` writes `</gamelist>\n`.
- `func WriteJSONL(w io.Writer, g *pgn.Game, r *replay.Result, rep *Report) error` — one object per line: `tags` (object, game order preserved as an array of `{name,value}` pairs), `engine`, `limits` (`{"depth":20}` etc.), `multipv`, `bookDepth`, `plies[]` with `ply` (1-based ply number from `Position.PlyNumber`), `color`, `played` (UCI), `san`, `score` (white's perspective: `{"cp":35}` or `{"mate":3}`), `best`, `loss`, `depth`, `lines[]` (`{"pv":[…],"score":…,"depth":N}`), and `summary` (`{"white":{"acpl":…,"blunders":…,"top1":…,"analysed":…},"black":…}`); `encoding/json` with a fixed field order via structs.

- [ ] **Step 1: Failing tests.** `TestXMLLayoutMatchesUCIAnalyser`: run fakeuci over `example.pgn`, a SAN transcription of `example-uci.pgn` made once by hand (pgnx's parser does not read `-Wuci` movetext; the README beside it says so), parse pgnx's XML and `example-output.xml` with `encoding/xml` into a generic node tree, compare element names, nesting and attribute-name sets per element (pgnx adds `depth` and `limit`: assert they are the only additions); `TestXMLEscaping` (a tag value with `& " < >`); `TestXMLSideToMovePerspective` (a black ply's `value` is negative when black is worse — not flipped); `TestXMLBoundSuffix`; `TestXMLEmptyAnalysis` (nil report); `TestJSONLShape` (decode and assert the fields, white-perspective sign on a black ply, `mate` object), `TestJSONLOneLinePerGame`.
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Commit** — `feat(analysis): uci-analyser XML writer and JSONL report`

---

### Task 8: `analysis/cache.go`

**Files:**
- Create: `analysis/cache.go`
- Test: `analysis/cache_test.go`

**Interfaces (spec *Cache*, A8):**
- `func OpenCache(path string) (*FileCache, error)` — creates the file when missing, loads every line (`{"k":{"z":"<hex>","e":"…","o":"…","l":"…","m":N,"s":"…"},"lines":[…]}`), skipping malformed lines with a count available through `Skipped()`; `Get`/`Put` satisfy `Cache`; `Put` appends one line under a mutex and keeps the entry in memory; `func (c *FileCache) Close() error` flushes; `Len()`.

- [ ] **Step 1: Failing tests.** `TestCacheRoundTrip` (Put, Close, OpenCache again, Get hits with equal lines); `TestCacheKeyDiscriminates` (differs by engine, options, limit, multipv, searchmoves, zobrist); `TestCacheSkipsMalformedLines`; `TestCacheConcurrentPut` (16 goroutines, `-race`, every line decodes afterwards).
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Commit** — `feat(analysis): append-only JSONL evaluation cache keyed by position, engine, options and limits`

---

### Task 9: `pgnx analyze`

**Files:**
- Create: `cmd/pgnx/analyze.go`, `cmd/pgnx/engineflags.go` (`addEngineFlags`, `engineConfig`, `limitsFromFlags`; shared with Task 10; no test hooks: the child inherits the test process's environment), `cmd/pgnx/window.go` (`inOrder`), `cmd/pgnx/testdata/engine/*`
- Modify: `cmd/pgnx/root.go` (register; alias `analyse`); add `cmd/pgnx/main_test.go` with a `TestMain` whose first statement is `fakeuci.Hook()` (the package has no `TestMain` today)
- Test: `cmd/pgnx/analyze_test.go`, `cmd/pgnx/window_test.go`

**Interfaces (spec *CLI*, A1, A9, A12, A13, A15, A16):**
- `addEngineFlags(cmd)`: `--engine` (default `stockfish`), `--set-option NAME=VALUE` (StringArray), `--depth`, `--nodes`, `--movetime` (Duration), `--multipv` (3), `--cache FILE`. `analyze` adds `--parallel` (1), `--book-depth` (0), `--color` (both), `--skip-analyzed`, `--eval`, `--nags`, `--inaccuracy`/`--mistake`/`--blunder` (50/100/300), `--best-lines` (0), `--only-worse`, `--summary-tags`, plus `addOutputFlags` and `addECOFlags`; `--format`'s usage string is replaced to list `xml` and `jsonl`.
- Usage errors (exit 1, before the engine starts): no limit or more than one; `--multipv < 1`; `--parallel < 1`; thresholds not increasing; annotation flags with `-f xml|jsonl`; `--json`/`--eco-split` with `-f xml|jsonl`; `--split-variants`; no annotation flag with a PGN format; a `--set-option` without `=`; `--color` not in white/black/both. Engine start failure → exit 1 with the `uci` error.
- `inOrder[T any](items iter.Seq[Item], n int, work func(Item) T, emit func(Item, T))` — `n` workers, results emitted in item order, the reader blocked while `n` results are pending; nothing more until a second caller needs it.
- `runAnalyze`: validate flags → `uci.NewPool` → `analysis.OpenCache` if set → `newRunTo(cmd, nil, open)` where `open` is the analysis destination for xml/jsonl or nil for PGN formats → `inOrder` over `games(...)`: the main goroutine does `r.tags.Observe(g)` before dispatch; the worker does `o := r.pipe.Process(g)`, then for an OK outcome not skipped by `--skip-analyzed`/`IsAnalyzed`: `an.Game` → `Annotate` (PGN formats) and returns `{o, rep, err}`; `emit` writes through `r.write(decision{target: toOutput}, o)` for PGN formats or the XML/JSONL writer, records faults in the run report (an analysis error counts the game failed; `uci.ErrEngineExited` marks the pool dead and every later game fails without being searched), prints the summary line (`N games analysed out of M`).

- [ ] **Step 1: Failing tests.** `TestInOrder` (random per-item latency, output in input order, at most n in flight). CLI with `--engine fakeuci.Path()`: the test calls `t.Setenv` for `PGNX_FAKEUCI` and any knob, and the child inherits them because `uci.Config.Env` is nil in the CLI (`os/exec` inherits the parent environment); the parent is unaffected since `Hook()` already returned in `TestMain`: goldens for each `testdata/engine` input under `--eval --nags --summary-tags --depth 2 --multipv 3` (`.expected.pgn`), `-f xml` (`.expected.xml`), `-f jsonl` (`.expected.jsonl`); `TestAnalyzeParallelIdentical` (`--parallel 3` output byte-identical to `--parallel 1` over six games with `FAKEUCI_DELAY_MS` jitter); `TestAnalyzeSkipAnalyzedIdempotent` (`analyze | analyze --skip-analyzed` leaves the first output unchanged); `TestAnalyzeBookDepthTag`; `TestAnalyzeColor`; `TestAnalyzeBestLines`; `TestAnalyzeOnlyWorse`; `TestAnalyzeKeepBroken` (Source pass-through unannotated in `san`; under `-f xml` the game is absent and reported, exit 2); `TestAnalyzeCache` (second run with `--cache` makes no engine searches: assert through a `FAKEUCI_DIE_AFTER=0` engine that would die on the first `go`); `TestAnalyzeUsageErrors` table (every error above → exit 1, no engine started: use `--engine /nonexistent` and assert the message is the flag error, not the exec error); `TestAnalyzeEngineMissing` (exit 1); `TestAnalyzeEngineDiesMidRun` (`FAKEUCI_DIE_AFTER=3` over five games: exit 2, the first games written, the rest reported); `TestAnalyzeECOFlags` (`--eco-file` tags present alongside the summary tags); `TestAnalyseAlias`.
- [ ] **Step 2: Implement.** Keep `convert`/`filter` byte-identical (existing conformance rows guard it; `addOutputFlags` is not modified in this task).
- [ ] **Step 3: Commit** — `feat: pgnx analyze annotates games with a UCI engine over an ordered pool (uci-analyser port)`

---

### Task 10: `analysis/criteria.go`; `filter --max-acpl`, `--min-blunders`, `--min-top1`, `--engine`

**Files:**
- Create: `analysis/criteria.go`
- Modify: `cmd/pgnx/filter.go` (flags on `filter` only, not `addCriteriaFlags`: `dedupe` does not gain them), `cmd/pgnx/engineflags.go`
- Test: `analysis/criteria_test.go`, `cmd/pgnx/filter_test.go`

**Interfaces (A4, A11):**
- `type Criterion struct{ Side Side; Value float64 }` (`Side` is Task 5's type; `either:` is `Both`); `func ParseCriterion(s string) (Criterion, error)` — `[white:|black:|either:]N`; `type Criteria struct{ MaxACPL, MinBlunders, MinTop1 []Criterion }`; `func (c Criteria) Empty() bool`; `func (c Criteria) Match(s Summary) bool` — all criteria must hold; `either` holds when either colour does; a `MinTop1` criterion against a summary whose top-1 is unknown (−1) does not hold; `func (c Criteria) NeedsTop1() bool`.
- `filter`: flags `--max-acpl`, `--min-blunders`, `--min-top1` (StringArray), `addEngineFlags`. Route: `matched := o.Matched; if matched && !crit.Empty() { sum, ok := analysis.FromGame(o.Game); if !ok && eng != nil { rep, err := an.GameWith(ctx, eng, o.Game, o.ReplayToEmit()); sum = rep.Summary(DefaultThresholds) }; matched = ok && crit.Match(sum) }` then `decideBySelector`. The "top-1 unrecoverable" condition is logged once per run. `--engine` given without an eval criterion is a usage error; an eval criterion without `--engine` is fine (tags/`%eval` only). The engine is started after flag validation and closed by the run's `close`.

- [ ] **Step 1: Failing tests.** `TestParseCriterion` (prefixes, bad prefix, non-number); `TestCriteriaMatch` table (either/white/black, top-1 unknown → false, empty criteria → true). CLI: `filter --max-acpl 30` over an annotated fixture selects by tags; `--max-acpl white:30`; an unannotated game is unmatched without `--engine` and matched/unmatched with `--engine` + `--depth 2` (fakeuci); `--min-top1 50` on a `%eval`-only game is unmatched and the log says why once; `--engine` without a criterion → exit 1; engine work never runs for a game `--player` rejected (`FAKEUCI_DIE_AFTER=0` engine, criteria that reject every game → exit 0).
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Commit** — `feat(filter): --max-acpl, --min-blunders, --min-top1 from annotation or an on-the-fly engine summary`

---

### Task 11: `pgnx info` engine line

**Files:**
- Modify: `cmd/pgnx/info.go`
- Test: `cmd/pgnx/info_test.go` (create if absent)

**Interfaces (A10):** after the `tags:` line, when at least one game has `analysis.FromGame` true: `engine:  N analysed, ACPL white X.X black Y.Y, blunders white A black B, top-1 white P% black Q%` (the `top-1` part only when every analysed game's top-1 is known; otherwise `top-1 n/a`). Means are over the analysed games with that colour's `Analysed > 0`.

- [ ] **Step 1: Failing tests.** `TestInfoEngineLineAbsentWithoutAnnotation`; `TestInfoEngineLineFromTags` (two annotated games: means and totals); `TestInfoEngineLineFromEvalComments` (`top-1 n/a`).
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Commit** — `feat(info): aggregate engine line from summary tags or %eval comments`

---

### Task 12: `transform.StripEval` and `--no-eval`

**Files:**
- Modify: `transform/transform.go` (`Options.StripEval`, applied in `Apply` before the tag additions), `cmd/pgnx/convert.go` (`--no-eval` in `addOutputFlags`, read in `transformOptions`), `cmd/pgnx/analyze.go` (`--no-eval --eval` is the re-analyse combination; `--no-eval --skip-analyzed` is allowed and finds nothing to skip)
- Test: `transform/transform_test.go`, `cmd/pgnx/transforms_test.go`, `cmd/pgnx/analyze_test.go`

**Interfaces (A5):** `StripEval bool` — every comment of the game (prefix, main line, variations, variation prefixes) has its `[%eval …]` commands removed with `pgn.StripCommand`; a comment left empty is deleted from `Annotations`; other commands and text are kept; the six summary tags (`WhiteACPL` … `BlackTop1`) are deleted, `Annotator` kept.

- [ ] **Step 1: Failing tests.** `TestStripEval` on a game with `{[%clk 0:05:00] [%eval 0.35]}` (clk kept), an eval-only comment (removed), an eval inside a variation and a variation prefix comment; CLI: `convert --no-eval` on the Task 9 `.expected.pgn` of a fixture that had no comments restores the fixture byte-for-byte (less the summary tags: assert against `convert` of the original with the same tags added, or use a `--eval`-only fixture); `analyze --no-eval --eval --summary-tags` on an annotated input produces exactly one `%eval` per move and one set of summary tags; `analyze --no-eval --skip-analyzed --eval` re-analyses (nothing is skipped); `TestStripEvalRemovesSummaryTags`.
- [ ] **Step 2: Implement.** Keep every existing conformance row green (`--no-eval` is off by default).
- [ ] **Step 3: Commit** — `feat(transform): --no-eval strips [%eval] comment commands (re-analysis path for analyze)`

---

### Task 13: Docs, ADR, glossary, manual smoke, close-out

**Files:**
- Create: `docs/adr/0006-engine-analysis-beside-the-pipeline.md`
- Modify: `MIGRATION.md` (new section "uci-analyser flags (`pgnx analyze`)" with the spec's flag map, plus `--no-eval`, the `filter` and `info` additions; a note that `-Wuci` pre-passes are unnecessary), `CONFORMANCE.md` (new section "Engine analysis (uci-analyser)": the spec's *Conformance* divergences, A14's escaping, the empty `<analysis>` for pass-through games, `searchDepth = 0` under other limits, the missing `<!-- Processing -->` comment, `<moves>` as `-f uci` rendering, book depth default 0, highest-depth collection, side-to-move perspective in XML only), `README.md` (`pgnx analyze` section with the lichess-style example; `filter --max-acpl`; `convert --no-eval`), `CLAUDE.md` (`uci` and `analysis` in the layer list as packages 10 and 11 with their import rules, `internal/fakeuci`, `analyze` in the subcommand list and as the pipeline's third caller, the "no real engine in tests" rule, the feature-family status line), `GLOSSARY.md` (analysed ply, book depth, centipawn loss, ACPL, top-1, best line, played-move fallback, side-to-move vs white perspective, eval comment; words to avoid; and amend the existing *Annotation* entry: generated comments go after the leading comments as before, except the `%eval` comment, which goes after the last non-variation annotation per spec A3), this plan's banner, the spec's status (Implemented).
- ADR 0006: engine analysis is a post-pipeline stage owned by the command, not a pipeline stage, because the pipeline is scoped to pgn-extract's semantics (ADR 0002), the stage needs an external process and concurrency the pipeline has no business knowing, and the seam (`Outcome.Game` + `ReplayToEmit()`) is the same one `dedupe` consults; considered: a `Config.Annotator` hook (rejected: it would make `Process`'s cost and failure modes depend on a subprocess), analysis as a `transform` (rejected: transforms are pgn-extract's `rewrite_game`, and the engine must run after them to annotate the emitted moves). The ADR also records the evaluation cache as the one accepted tension with ADR 0003 (per-position state, opt-in, dwarfed by search cost) and the `Cache` interface as the seam for bounding it later.

- [ ] **Step 1: Manual smoke** (not CI; record the numbers here): Stockfish on `cmd/pgnx/testdata/golden/infiles/fischer.pgn` with `--depth 12 --parallel 4 --multipv 3 --eval --nags --summary-tags --cache /tmp/pgnx-cache.jsonl`; a second run hits the cache (time both); `-f xml` over the same file parsed with `xmllint --noout`; import the annotated PGN into lichess (study import) and confirm the `%eval` graph renders; `--parallel 1` vs `4` outputs identical (`cmp`).
- [ ] **Step 2: `MIGRATION.md`**, **Step 3: `CONFORMANCE.md`**, **Step 4: `README.md`, `CLAUDE.md`, `GLOSSARY.md`, ADR 0006** as listed above.
- [ ] **Step 5: Full check** — `mise run ci`; flip this plan's banner to **COMPLETE** with the verification date and commit range; set the spec's status to Implemented.
- [ ] **Step 6: Commit** — `docs: engine analysis migration, conformance, ADR 0006 and glossary; mark the engine family complete`

---

## Task dependency order

1 → 3 (Score/Line types), 2 → 3 (the stub the tests need), 3 → 4, 4 → 5, 5 → 6, 5 → 7, 5 → 8, {6, 7, 8} → 9, {6, 9} → 10 (FromGame; `addEngineFlags`), 6 → 11, 6 → 12 (`pgn.StripCommand`), {9, 10, 11, 12} → 13. Tasks 1 and 2 are independent; 6, 7 and 8 are independent of each other; 10, 11 and 12 are independent of each other.

## Self-Review (before marking complete)

- **Spec coverage:** `uci` package → 1, 3, 4 (tie order A19 → 3); `fakeuci` → 2; `Analyzer`/`Report`/`Summary` → 5; `%eval`/NAGs/best lines/summary tags/`FromGame` → 6; XML/JSONL → 7; cache → 8; `analyze` CLI incl. `--parallel`, `--skip-analyzed`, `--book-depth`, `--color`, usage errors, exit codes → 9; `filter` eval criteria and `--engine` → 10; `info` → 11; `--no-eval` → 12; MIGRATION/CONFORMANCE/README/CLAUDE/GLOSSARY/ADR → 13. Every amendment A1–A18 is cited by the task that implements it.
- **Perspective rule:** grep `analysis/` for `Negate`: `analyze.go` flips exactly once (the `FromPlayedLine` `After`), `eval.go` (`FormatEval`), `jsonl.go` and `FromGame` flip for white's view; `xml.go` and `Loss` never do.
- **Ordering parity with `sendGame`:** `ucinewgame` per game; `position` built from the FEN tag or `startpos` plus every earlier main-line move; the fallback `searchmoves` search only when the played move is absent; the result token never searched (pinned by `TestGameFoolsMate`'s ply count).
- **Side-effect discipline:** grep `uci/` and `analysis/` for writes to `g.Tags`/`Annotations`/`Moves`: only `annotate.go`. `pipeline/` diff is empty; `filter/` and `output/` diffs are empty.
- **Streaming:** no slice of games; `inOrder` holds at most `--parallel` outcomes (pinned by `TestInOrder`'s in-flight counter); the cache holds lines, not games.
- **No real engine:** `grep -rn stockfish --include='*_test.go'` matches only usage-error message assertions.
