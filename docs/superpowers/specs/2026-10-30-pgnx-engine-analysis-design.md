# pgnx: Engine Analysis Design (`pgnx analyze`, a port of uci-analyser)

**Date:** 2026-10-30
**Status:** Approved (reviewed 2026-11-25 against uci-analyser `analyse.cpp` `sendGame`/`saveEvaluation`/`worse_move`, `engine.cpp` `initEngine`; the decisions settled by that review are in [Review amendments](#review-amendments-2026-11-25), which override the earlier text where they differ; A1–A20). Plan: [`docs/superpowers/plans/2026-10-30-pgnx-engine-analysis.md`](../plans/2026-10-30-pgnx-engine-analysis.md). Tracking: beads epic `pgnx-engine`.
**Module:** `github.com/kyleboon/pgnx`
**Builds on:** [Phase 1](2026-08-07-pgnx-go-port-design.md), [Phase 2](2026-10-28-pgnx-phase2-filter-design.md), [Phase 3](2026-10-29-pgnx-phase3-positions-eco-design.md), [Phase 4](2026-11-04-pgnx-phase4-dedup-design.md) (all complete) and the `pipeline` package of [ADR 0002](../../adr/0002-pipeline-package-owns-pgn-extract-semantics.md)
**Oracle:** David J. Barnes' *uci-analyser* (C++, 2013–2021, GPL-3.0, `~/code/uci-analyser`), **not** pgn-extract. Nothing in this document is covered by the pgn-extract golden corpus or by `CONFORMANCE.md`'s byte-parity rule; see [Conformance](#conformance).

## Context

uci-analyser is the companion tool pgn-extract's author wrote for the
"chessplag" research on detecting engine-assisted play. Its pipeline is:

```
games.pgn ──pgn-extract -Wuci──▶ uci moves ──analyse──▶ XML / annotated text
                                             │
                                             └── UCI engine (stockfish), MultiPV, fixed depth
```

It is about 1,900 lines in four units:

- `engine.cpp` — fork/exec a UCI engine with pipes; `uci` → scrape
  `id name` → `uciok` → `setoption UCI_AnalyseMode true`, `MultiPV N`, user
  `--setoption` pairs → `ucinewgame`/`isready`. Blocking, line-oriented.
- `analyse.cpp readGame` — a hand-rolled reader of tag lines + whitespace-
  separated UCI moves (the `-Wuci` shape). Two tags matter: `FEN` (start
  position; disables book skipping) and `BookDepth` (per-game override of
  `--bookdepth`, default 8 plies, the opening theory to skip).
- `analyse.cpp sendGame` — per ply past the book, for the selected colours
  (`--whiteonly`/`--blackonly`): `position startpos moves …`, `go depth N`;
  collect `info … multipv` lines whose `depth == N`, keep the latest per
  first move, order best-first with mate-aware comparison
  (`saveEvaluation`); if the played move is not among the MultiPV lines,
  re-run `go depth N searchmoves <played>` and merge. The guarantee that
  **the played move always has an evaluation** is the one real idea in the
  tool.
- Output: XML (`<gamelist><game><tags/><moves/><analysis …><move player>
  <played/><evaluation move value/>…`), where `value` is centipawns from
  the **side to move's** perspective, `mate N`, or a `L`/`U` bound suffix;
  `--annotate` / `--annotatePGN` print `move { eval } ( best { eval } )…`
  inline, in UCI move strings with no move numbers (PGN-shaped, not PGN).

Known weaknesses the port must not inherit: fixed depth only; one engine,
one game at a time; scores left in side-to-move perspective; an engine that
stops short of the requested depth (forced mate, one legal move) produces
*no* evaluation and an "Internal error"; no evaluation cache, so shared
opening positions are searched once per game; 100-byte static read buffer.

pgnx already owns both ends of that pipeline: `replay.Result` has every
position and resolved `chess.Move` (so the UCI move strings and FENs need
no `-Wuci` pre-pass), and `pgn.Move` holds comments, NAGs and variations
(so annotations can be written back as *real* PGN through `output`). This
spec adds the middle.

## Decisions

| Question | Decision |
|---|---|
| Is this a pgn-extract phase? | No. pgn-extract has no engine support, so this is a feature family beside the port, not Phase 4 (dedup keeps that name). Conformance obligations are to uci-analyser's XML only, and only where documented below. |
| Library shape | Two new packages. `uci` is the engine protocol (process, handshake, options, search) and imports `chess` only. `analysis` walks a replayed game, drives `uci`, and produces a `Report`; it also owns the PGN annotation transforms and the XML/JSONL writers. `analysis` imports `chess`, `pgn`, `replay`, `uci`; `filter` and `info` consume `analysis.Summary` but never start an engine themselves. Only `cmd/pgnx` composes. |
| Search unit | One `go` per analysed position (the position **before** each selected ply), with `MultiPV N`. The played move's line gives the score *after* the move; centipawn loss = best score − played score, both from the mover's perspective. Same as uci-analyser, one search per ply. A final extra search of the terminal position runs only when `--eval` is on, so the last move's `%eval` reflects the position it produced. |
| Played-move fallback | Kept: when the played move is absent from the MultiPV set, re-search with `searchmoves <played>` and merge, so every analysed ply has a `PlayedScore`. |
| Depth matching | **Diverges** from uci-analyser: per first move, keep the line with the highest depth seen before `bestmove` (ties: latest), not only `depth == N`. Fixes the early-stop failure. The XML writer records the achieved depth per move. |
| Limits | `Depth`, `Nodes`, `MoveTime` — exactly one. uci-analyser only had depth. |
| Score model | `uci.Score{Kind: CP|Mate, Value int, Bound}` with a total order (`Compare`) that ranks: winning mates (shorter first) > centipawns (higher first) > losing mates (longer first); this is uci-analyser's `saveEvaluation`/`worse_move` ordering made explicit. `Negate()` flips perspective. Stored as the engine reports it (side to move); `analysis` converts to white's perspective for `%eval` and to the mover's perspective for loss. For loss and ACPL any score is clamped to ±1000 cp (mate counts as 1000). |
| `%eval` comment | `{[%eval 0.35]}` / `{[%eval #3]}` / `{[%eval #-3]}`, white's perspective, pawns with two decimals, appended as the move's **last** comment. This is the de facto standard read by lichess, Scid and ChessBase. The parser side (`analysis.ParseEval`) also accepts the `,depth` suffix some tools write. |
| NAG marking | `--nags` assigns one assessment NAG from the mover's loss: `?!` ($6) at ≥ `--inaccuracy`, `?` ($2) at ≥ `--mistake`, `??` ($4) at ≥ `--blunder`; defaults 50 / 100 / 300 cp. Any existing $1–$6 on the move is replaced; other NAGs are kept. |
| Best lines | `--best-lines N` inserts up to N engine lines whose first move differs from the played move as RAVs after the move, converted to SAN through `chess`, each with a leading `{[%eval …]}` prefix comment. `--only-worse` restricts all annotation to plies whose loss is ≥ `--inaccuracy`. |
| Summary tags | `--summary-tags` adds `WhiteACPL`, `BlackACPL`, `WhiteBlunders`, `BlackBlunders`, `WhiteTop1`, `BlackTop1` (integer percent of analysed plies whose played move was the engine's first choice) and `Annotator` (`"<engine id>, depth 20"` / `", 2s/move"`). Tag order is `output.TagRegistry`'s first-seen rule, as for ECO. |
| Book depth | `--book-depth N` default **0** (analyse everything); a `BookDepth` tag overrides it per game exactly as uci-analyser did; both are ignored when the game has a `FEN` tag, also as uci-analyser did. The 8-ply default was a research choice, not a tool default users annotating games expect. |
| Broken games | A game that fails replay cannot be analysed and is skipped (counted toward exit 2). `--keep-broken` passes it through unannotated in Source format, matching `convert`. |
| Parallelism | `--parallel N` runs N engine processes; games are dispatched to the pool and emitted in **input order** through a bounded window of N in-flight games, so streaming memory stays O(N). Engine threads are the engine's business: `--set-option Threads=4`. |
| Cache | `--cache FILE`: append-only JSONL keyed by (`replay.Position.Zobrist`, engine id, limit string, MultiPV); loaded on start, appended as searches complete. The full Polyglot hash is the key (side to move, castling and en passant matter to an evaluation), not `Placement`. |
| Legacy XML | `-f xml` on `analyze` reproduces uci-analyser's element layout (`gamelist`, `game`, `tags`, `moves`, `analysis`, `move`, `played`, `evaluation`) so chessplag-style consumers keep working. Values stay in **side-to-move perspective** there, as in the original. Additions are attribute-only (`depth` on `evaluation`, `limit` on `analysis`). The `--annotate` text format is **not** ported: it is neither PGN nor XML and has no consumer. |
| JSONL | `-f jsonl`: one object per game (`tags`, `engine`, `limits`, `plies[]` with `ply`, `color`, `played`, `score`, `best`, `loss`, `lines[]`, `summary`). Scores in white's perspective, mates as `{"mate": n}`. |
| Engine failure | Cannot start / no `uciok` → usage/environment error, exit 1, before any game is read. Engine dies mid-run → the current and all remaining games are counted failed, exit 2; the pool does not restart engines (a restart loop hides the real problem). |
| Tests without an engine | The test suite never shells out to a real engine. `internal/fakeuci` (module-root `internal`, so `cmd/pgnx` tests can import it too; see amendment A2) is a `chess`-powered stub (legal moves from `chess`, score = material in centipawns, mate from `chess` status, deterministic) that the test binary runs as itself via the `os.Args[0]` + env re-exec pattern. It speaks enough UCI for the handshake, options, `position`, `go` with every limit and `searchmoves`, `stop`, `quit`, and can be told to stop early or die on demand. |

## Scope

### In

- **`uci` package**: `Start`, handshake with id/option capture, `SetOption`,
  `NewGame`, `Search` (depth/nodes/movetime, MultiPV, searchmoves, bound
  flags, highest-depth-per-move collection), `Close`, context cancellation
  (`stop` then `quit`, kill on timeout), `Pool`.
- **`analysis` package**: `Analyzer.Game` → `Report` (per-ply lines, played
  score, best line, loss, achieved depth, colour); `Report.Summary` (ACPL,
  blunder counts, top-1 rate per colour); `Annotate` (eval comments, NAGs,
  best-line RAVs, summary tags, only-worse gating); `Summary` recovery from
  an already-annotated game (`FromGame`: summary tags if present, else
  `%eval` comments — top-1 rate is unavailable from comments alone);
  `WriteXML`, `WriteJSONL`; optional `Cache`.
- **`pgnx analyze`**: new subcommand (alias `analyse`) with all of
  `convert`'s output flags plus the engine, limit, scope, annotation and
  format flags below; `BookDepth` tag honoured; `--skip-analyzed`.
- **`pgnx filter`**: eval criteria read from existing annotation
  (`--max-acpl`, `--min-blunders`, `--min-top1`, each with an optional
  `white:`/`black:`/`either:` prefix, default `either:`), and `--engine` to
  compute the summary on the fly for games that lack it, after the existing
  criteria chain has passed.
- **`pgnx info`**: per-game ACPL / blunder / top-1 columns when annotation
  is present.
- **`pgnx convert --no-eval`**: strip `[%eval …]` comments (and comments
  left empty by that) while keeping everything else.
- `MIGRATION.md` gains a uci-analyser section; `CONFORMANCE.md` gains an
  "Engine analysis (uci-analyser)" section listing the divergences above.

### Out (with owner)

- uci-analyser's `--annotate` / `--annotatePGN` text formats (no consumer;
  `-f xml`, `-f jsonl` and real PGN cover every use).
- Engine-vs-engine play, pondering, `go infinite`, Syzygy/book probing →
  not a PGN tool's job.
- Win-percentage based accuracy (lichess 2020+) → possible later addition
  on top of `Report`; ACPL first.
- Annotating moves *inside* source variations → later; the main line only
  is what uci-analyser did and what `BookDepth`/colour selection is defined
  for.
- Re-analysing already-annotated games selectively (`--skip-analyzed` is
  all-or-nothing per game).
- pgn-extract's own `--evaluation` (static material comment) stays with the
  transforms epic; it is unrelated to engines.

## Architecture

```
github.com/kyleboon/pgnx
├── uci/                NEW  engine protocol; imports chess only
│     engine.go         Start, handshake, SetOption, NewGame, Search, Close
│     score.go          Score, Bound, Compare, Negate, Pawns
│     info.go           parse "info …" lines (depth, seldepth, multipv, score, nodes, nps, time, pv)
│     pool.go           Pool: N engines, Acquire/Release, Close
├── internal/fakeuci    NEW  chess-powered stub engine for tests (module-root internal: uci, analysis and cmd/pgnx tests all re-exec it)
├── analysis/           NEW  imports chess, pgn, replay, uci
│     analyze.go        Analyzer, Options, Game → Report; book depth, colour selection, searchmoves fallback
│     report.go         Report, Ply, Line, Summary, Report.Summary()
│     annotate.go       Annotate: %eval comments, NAGs, best-line RAVs, summary tags
│     eval.go           FormatEval / ParseEval, FromGame (summary from tags or %eval comments)
│     xml.go            WriteXML (uci-analyser layout)
│     jsonl.go          WriteJSONL
│     cache.go          Cache: JSONL load/append keyed by Zobrist+engine+options+limit+multipv+searchmoves
│     criteria.go       Criteria (--max-acpl, --min-blunders, --min-top1 with a side prefix) matched against a Summary
├── pgn/                + Commands / StripCommand: the [%name …] comment-command grammar (%eval, %clk, …)
├── transform/          + Options.StripEval (--no-eval): removes [%eval …] from comments and drops comments left empty
└── cmd/pgnx/           + analyze.go (its own exec loop: the in-order window over the pool); filter --engine and eval criteria in its route; info engine line
```

Dependency direction holds: `chess` ← `uci`; `chess`,`pgn`,`replay`,`uci`
← `analysis`; `filter`, `pipeline` and `output` are untouched and never
import `analysis` or `uci` (amendments A1, A4, A5); `transform` gains
`StripEval` through a `pgn` helper, not through `analysis`; only `cmd/pgnx`
composes `analysis` with the pipeline.

## Library API

```go
// uci
eng, err := uci.Start(ctx, uci.Config{
    Path:    "stockfish",
    Options: map[string]string{"Threads": "4", "Hash": "512"}, // after UCI_AnalyseMode=true, MultiPV
})
eng.ID()                                   // "Stockfish 17"
lines, err := eng.Search(ctx, uci.Position{FEN: fen, Moves: []string{"e2e4", "c7c5"}},
    uci.Limits{Depth: 20, MultiPV: 5, SearchMoves: nil})
// lines: []uci.Line{PV []string, Score, Depth, SelDepth, Nodes, Time}, best-first by Score.Compare
err = eng.NewGame(ctx); err = eng.Close()
pool, err := uci.NewPool(ctx, cfg, 4); e := pool.Acquire(); pool.Release(e)

// analysis
an := analysis.New(pool, analysis.Options{
    Limits: uci.Limits{Depth: 20}, MultiPV: 3,
    BookDepth: 0, Colors: analysis.Both, Cache: cache,
})
rep, err := an.Game(ctx, game, result)     // *analysis.Report; per ply: Index, Color, Played chess.Move,
                                           // PlayedScore, Lines []Line (best first), Loss int, Depth int
sum := rep.Summary()                       // {White, Black}: ACPL, Blunders, Top1Pct, Analysed plies
analysis.Annotate(game, result, rep, analysis.AnnotateOptions{
    Eval: true, NAGs: true, Thresholds: analysis.Thresholds{Inaccuracy: 50, Mistake: 100, Blunder: 300},
    BestLines: 1, OnlyWorse: false, SummaryTags: true,
})
sum, ok := analysis.FromGame(game)         // from WhiteACPL… tags, else from %eval comments
analysis.WriteXML(w, game, rep)            // uci-analyser layout
analysis.WriteJSONL(w, game, rep)
cache, err := analysis.OpenCache(path)     // nil cache = disabled
```

## CLI

```
pgnx analyze [output flags] [engine] [limits] [scope] [annotation] [file...]     (alias: analyse)

Engine:
    --engine PATH                 UCI engine program (default "stockfish", found on $PATH)
    --set-option NAME=VALUE       UCI option (repeatable; uci-analyser --setoption)
    --parallel N                  engine processes (default 1); output stays in input order
    --cache FILE                  JSONL evaluation cache, read on start and appended

Limits (exactly one):
    --depth N                     go depth N          (uci-analyser --searchdepth, default there 20)
    --nodes N                     go nodes N
    --movetime DURATION           go movetime (e.g. 500ms, 2s)
    --multipv N                   lines per position (default 3; uci-analyser --variations, default there 5)

Scope:
    --book-depth N                plies to skip at the start (default 0; a BookDepth tag overrides;
                                  ignored for games with a FEN tag)  (uci-analyser --bookdepth)
    --color white|black|both      whose moves to analyse (default both; --whiteonly/--blackonly)
    --skip-analyzed               pass through games that already carry %eval comments or summary tags

Annotation (PGN formats only):
    --eval                        append {[%eval …]} to every analysed move (and the final position)
    --nags                        assign ?! / ? / ?? from centipawn loss
    --inaccuracy N --mistake N --blunder N      thresholds in centipawns (50 / 100 / 300)
    --best-lines N                insert up to N better engine lines as variations (default 0)
    --only-worse                  annotate only plies whose loss reaches --inaccuracy
    --summary-tags                add WhiteACPL/BlackACPL/WhiteBlunders/BlackBlunders/WhiteTop1/BlackTop1/Annotator

Formats:
    -f san|source|lalg|…          convert's formats, annotated PGN
    -f xml                        uci-analyser XML (side-to-move scores; no PGN written)
    -f jsonl                      one JSON object per game (white-perspective scores)

pgnx filter … [--max-acpl [c:]N] [--min-blunders [c:]N] [--min-top1 [c:]PCT] [--engine PATH + limits]
pgnx info  …                      shows ACPL / blunders / top-1 when annotation is present
pgnx convert … --no-eval          strip [%eval …] comments
```

Usage errors (exit 1): no limit or more than one; `--multipv` < 1;
`--parallel` < 1; thresholds not increasing; `--best-lines`/`--eval`/
`--nags`/`--summary-tags` with `-f xml|jsonl`; `--min-top1` in `filter`
without `--engine` on a game that has no summary tags is **not** an error:
the game is simply unmatched (top-1 is unrecoverable from `%eval` alone),
and this is logged once per run. Engine start failure is exit 1.

With no annotation flag at all, `analyze -f san` is a usage error too:
the user asked for an engine run whose result would be discarded.

## Per-game pipeline (what the port must preserve)

For `analyze`, per game, in this order:

1. Parse, replay (Phase 1). Broken → skip or `--keep-broken` Source
   pass-through.
2. ECO classification if `--eco-file` (Phase 3; `analyze` carries the ECO
   flags like `convert`).
3. `--skip-analyzed`: if any main-line move has a `[%eval` comment or the
   game has a `WhiteACPL`/`BlackACPL` tag, emit unchanged.
4. Determine `startPly` = `BookDepth` tag (0..99, else warn and use the
   flag) or `--book-depth`; **0 when a `FEN` tag is present**.
5. `ucinewgame` (pool engine). For each main-line ply `i ≥ startPly` whose
   mover is selected by `--color`: build `uci.Position` from the game's FEN
   tag (or startpos) plus the UCI strings of moves `0..i-1` from
   `replay.Result.Moves[*].Move`; `Search` (cache first); if the played
   move's UCI string is not a line's first move, `Search` again with
   `SearchMoves=[played]` and merge; record `Ply{Lines, PlayedScore,
   Loss}` with `Loss = clamp(best) − clamp(played)` in the mover's
   perspective (0 when played is best, never negative).
6. If `--eval`, one more `Search` on the position after the last move for
   the terminal `%eval` (skipped when the terminal position is mate or
   stalemate: `#0`-style evals are written from `chess` status instead).
7. `Annotate` in this order so output is deterministic: NAG replacement →
   `%eval` comment appended → best-line RAVs appended after existing
   variations → summary tags appended (then `TagRegistry` orders them).
8. Render through `output` as `convert` does, or `WriteXML`/`WriteJSONL`.

For `filter` with eval criteria: the Phase 2/3 `Evaluate` chain runs
unchanged; only for games that pass does the CLI obtain a `Summary`
(`FromGame`, else analyse when `--engine` is given), then
`filter.EvaluateEval`. Engine work therefore never runs for games cheap
criteria already rejected.

## uci-analyser flag map (for MIGRATION.md)

| uci-analyser | pgnx |
|---|---|
| `analyse file` (after `pgn-extract -Wuci`) | `pgnx analyze -f xml file.pgn` (no pre-pass) |
| `--engine P` | `--engine P` |
| `--setoption N V` | `--set-option N=V` |
| `--searchdepth N` | `--depth N` |
| `--variations N` | `--multipv N` |
| `--bookdepth N` / `BookDepth` tag | `--book-depth N` / `BookDepth` tag |
| `--whiteonly` / `--blackonly` | `--color white` / `--color black` |
| `--annotate` | not ported; use `-f jsonl` |
| `--annotatePGN` | `--eval --best-lines 1` (real PGN) |
| default XML | `-f xml` |

## Conformance

uci-analyser output is the only oracle, and only for `-f xml`:

- Element and attribute layout, ordering, tag escaping (`&` → `&amp;`,
  `\"` → `&quot;`) match `analyse.cpp outputTag`/`showEvaluationsForMove`.
- Values are from the side to move, as the original; `mate N`; ` L`/` U`
  bound suffixes.
- **Documented divergences**: highest-depth-per-move collection instead of
  `depth == N` (so the early-stop case produces evaluations rather than an
  error); `depth` and `limit` attributes added; the `<!-- Processing … -->`
  comment is not emitted; `<moves>` content is pgnx's `-f uci` rendering
  (one line) rather than the input text echoed.

Engine numbers are not reproducible across engine versions, so there is no
byte-level golden against `example-output.xml`; the structural test below
is the check.

## Testing

1. **Unit, `uci`**: `info` line parsing table (cp, mate, bounds, missing
   fields, `pv` with promotions, Leela-style extra tokens); `Score.Compare`
   total order over mixed cp/mate including negative mates; handshake
   against `fakeuci` (id capture, options echoed, `uciok`/`readyok`); every
   limit kind; `searchmoves`; highest-depth collection when the stub stops
   early; cancellation sends `stop` then `quit`; engine death surfaces an
   error, not a hang; pool ordering under random per-game latency.
2. **Unit, `analysis`**: book depth from flag, from tag, out-of-range tag,
   FEN tag disables it; colour selection; played-move fallback path
   exercised (stub returns MultiPV without the played move); loss and clamp
   arithmetic incl. mates; `Summary` numbers on a hand-built report;
   `Annotate` on a game that already has comments/NAGs/variations (eval
   appended last, $1–$6 replaced, other NAGs kept, RAV after existing
   RAVs, SAN of PVs correct incl. castling/promotion/check suffix);
   `FormatEval`/`ParseEval` round trip; `FromGame` from tags and from
   comments; cache hit avoids a `Search` (counted on the stub).
3. **CLI**: `analyze` over `cmd/pgnx/testdata` games with the stub engine
   (committed expected PGN, XML and JSONL under `testdata/engine/`); exit
   codes for each usage error; `--parallel 3` output byte-identical to
   `--parallel 1`; `--skip-analyzed` idempotence (`analyze | analyze` is a
   no-op); `filter --max-acpl` on annotated input with and without
   `--engine`; `convert --no-eval` restores the pre-annotation file
   byte-for-byte for a game that had no comments.
4. **XML structure**: parse `~/code/uci-analyser/example-output.xml` and
   pgnx's XML for `example.pgn` with `encoding/xml` and compare the element
   tree shape and attribute names (not values).
5. **Manual smoke** (documented in the plan, not CI): Stockfish on the
   phase 3 golden inputs with `--depth 12 --parallel 4 --cache`, then
   lichess import of the annotated PGN to confirm `%eval` rendering.

## Non-goals

- Reproducing uci-analyser's evaluations numerically; engines moved on.
- Diagnostics wording; log lines from the engine's stderr are passed to
  `--log` verbatim and otherwise discarded.
- Windows process handling beyond what `os/exec` gives for free.
- Performance tuning beyond the pool and cache; a 20-ply search dominates
  everything pgnx does per game by orders of magnitude.

## Review amendments (2026-11-25)

The 2026-11-25 review of this spec against `analyse.cpp` and `engine.cpp`
and against the pgnx tree as of commit `634d733` (the `pipeline` package of
ADR 0002, the ordered `pgn.Move.Annotations` of beads
`pgnx-ordered-annotations`) settled the following. Where an amendment
differs from the text above, the amendment wins; the earlier text is kept
so the change is auditable.

- **A1. `analyze` is the pipeline's third caller; analysis is a
  post-`Process` stage, not a pipeline stage.** The "Per-game pipeline"
  section above predates `pipeline.New(Config).Process(g)`. Steps 1, 2
  and the broken-game decision are `Process` (Normalise, replay,
  keep-broken, ECO, the empty criteria, the transforms); steps 3–7 run in
  the `analyze` command on the `Outcome` (`Outcome.Game`,
  `Outcome.ReplayToEmit()`: a Broken outcome has no replay and passes
  through in Source format unannotated, as `convert --keep-broken` does);
  step 8 is the destination. `pipeline` gains no engine knowledge, no
  import and no stage, as ADR 0002 scopes it to pgn-extract's semantics;
  the analysis stage mutates the emitted game the way `dedupe`'s route
  consults the seen-set after `Process`. Because `Process` is
  concurrency-safe, the `analyze` worker runs `Process` + analyse +
  annotate for its game while the main goroutine does what is
  order-sensitive: `TagRegistry.Observe` in input order before dispatch,
  and writing in input order as the window completes. The summary tags
  need no registry seeding: the writer observes each game as it writes
  it, and writes happen in input order, so their first-seen position is
  deterministic under `--parallel`.
- **A2. `fakeuci` lives at `internal/fakeuci`.** A package under
  `uci/internal/` is importable only from `uci/...`; the CLI tests need
  it too. `fakeuci.Hook()` is called first thing in each test package's
  `TestMain` and turns the test binary into the stub when the
  `PGNX_FAKEUCI` environment variable is set; `fakeuci.Path()` is
  `os.Args[0]`, and `uci.Config.Env` carries the variable (and the knobs
  below) to the child. Knobs, all environment variables read by the stub:
  `FAKEUCI_STOP_AT_DEPTH` (emit `bestmove` after that depth, below the
  requested one), `FAKEUCI_DIE_AFTER` (exit after that many `go`
  commands), `FAKEUCI_DELAY_MS` (per-search latency, for pool-ordering
  tests), `FAKEUCI_NO_ID` (never send `id name`), `FAKEUCI_IGNORE_QUIT`
  (for kill-on-timeout), `FAKEUCI_ECHO` (echo every command received as
  `info string echo <command>`, for handshake-order tests). Scores: material after the move from the
  mover's perspective in centipawns, `mate 1` for a mating move, `cp 0`
  for stalemate; ties broken by UCI string so the stub's own MultiPV ranking is
  deterministic (the stub orders its lines itself and imports `chess`
  only; it does not use `uci.Compare`);
  one `info` line per depth 1..N and per MultiPV rank, `nodes = depth ×
  1000`, `time = depth`.
- **A3. Ordered annotations.** `pgn.Move.Annotations` is one ordered list
  of NAGs, comments and variations. `Annotate` edits it as follows, in
  this order per move: (1) `--nags`: the first NAG in 1..6 is replaced in
  place and any further NAG in 1..6 removed; with no such NAG the new one
  is inserted after the last leading comment (where `AddComment` puts
  generated comments, so `e4 {c} $2` is the shape); (2) `--eval`: the
  `[%eval …]` comment is inserted after the last non-variation annotation
  and before the first variation, so an existing `e4 {c} (…)` becomes
  `e4 {c} {[%eval 0.35]} (…)`, never `… (…) {[%eval]}`; (3)
  `--best-lines`: new variations are appended at the end of the list,
  after existing variations. Output follows the list order, so this
  fixes the emitted shape.
- **A4. Eval criteria live in `analysis`, and `filter` is unchanged.**
  `analysis.Criteria{MaxACPL, MinBlunders, MinTop1}` with a `Side`
  (`white:`/`black:`/`either:`, default either) per criterion,
  `analysis.ParseCriterion`, and `Criteria.Match(Summary) bool`. The
  `filter` command applies them in its route after `Process`, only for
  games whose `Outcome.Matched` is true (so engine work never runs for a
  game the cheap chain rejected), folding the result into the matched bit
  before `decideBySelector`, exactly as `dedupe` folds the duplicate
  disposition in. `filter` therefore keeps importing only `chess`, `pgn`,
  `replay`; the spec's `filter.Options.Eval`/`EvaluateEval` are
  withdrawn.
- **A5. `--no-eval` is a transform, not an output option.**
  `transform.Options.StripEval` removes every `[%eval …]` command from
  every comment of the game (main line and variations) and drops a
  comment left empty, using `pgn.StripCommand`, and removes the six
  summary tags (`WhiteACPL`, `BlackACPL`, `WhiteBlunders`,
  `BlackBlunders`, `WhiteTop1`, `BlackTop1`; `Annotator` is a standard
  tag a human may have written and stays); `pgn.Commands` parses the
  `[%name args]` grammar for `analysis.ParseEval` as well. A transform
  runs inside `Process`, before the analysis stage, so `analyze --no-eval
  --eval` re-analyses an already-annotated game with nothing stale left
  behind, and `--skip-analyzed` after `--no-eval` finds nothing to skip
  (allowed, pointless). `output.Options.StripEval` is withdrawn.
- **A6. Terminal mate and stalemate get no `%eval`.** With `--eval`, the
  terminal position is searched once unless it is checkmate or stalemate,
  in which case the final move carries no `%eval` (no `#0`/`#-0` token:
  neither is standard and `ParseEval` would need a special case). The
  "written from `chess` status" wording in step 6 is withdrawn.
- **A7. Which score a `%eval` comment carries.** Loss is always computed
  within one search (best line vs played line of the position before the
  move, as `worse_move` compares them). The `%eval` of move *i* is the
  evaluation of the position *after* it: the best line's score of the
  search at position *i+1* when that position was analysed (both colours,
  not the last move), else the played line's score from the search at
  position *i* (a `--color` run, or the last analysed move before an
  unanalysed one), else the terminal search of A6 for the last move.
  `Report.Ply.After` records which, and holds the score in the
  perspective of the side to move *after* the move (the natural
  perspective of the next search and of the terminal search); the
  played-line case is the one place `analysis/analyze.go` negates a
  score, since the played line is reported from the mover's side.
  Everything else is stored as the engine reports it and converted to
  white's perspective only at formatting time (`FormatEval` takes the
  side whose perspective the score holds).
- **A8. Cache key.** The JSONL cache key is (`Position.Zobrist` of the
  searched position, engine id, the `--set-option` pairs sorted and
  joined, the limit string, effective MultiPV, the `searchmoves` list).
  Options matter (`UCI_Elo`, `Skill Level`, `Hash` all change results);
  a `searchmoves` result is a different search from the full one.
  Appends are serialised through one writer under `--parallel`.
- **A9. Effective MultiPV** is `max(--multipv, --best-lines + 1)`, so the
  lines asked for exist; `--multipv` keeps its default of 3.
- **A10. `info` is aggregate.** `pgnx info` prints one extra line,
  `engine:`, only when at least one game carries summary tags or `%eval`
  comments: games analysed, mean White and Black ACPL over those games,
  total blunders per colour, and the top-1 rates per colour when tags
  provide them. There are no per-game columns; `info` has none today.
- **A11. `filter --engine` scope.** `filter` gains `--engine`,
  `--set-option`, the three limit flags, `--multipv` and `--cache`; one
  engine, no `--parallel` (the Selector route is sequential), both
  colours, book depth 0. The engine is started only when an eval
  criterion is present and `--engine` given; `--engine` without an eval
  criterion is a usage error.
- **A12. `analyze` refuses `--split-variants`** (usage error): variations
  are out of scope for this family, and analysing each split game would
  multiply engine work silently. It accepts every other `convert` flag,
  including `--eco-file`/`--eco-split` and the ECO routing.
- **A13. `-f xml|jsonl` are `analyze`'s own formats.** `analyze` parses
  `--format` itself: `xml` and `jsonl` select `analysis.WriteXML` /
  `WriteJSONL` through an `analyze`-owned destination (they need the
  `Report`, which `output.Writer` cannot take) and `--output` names the
  file; any other value goes through `outputOptions` unchanged. Under xml
  or jsonl, `--json`, `--eco-split` and every annotation flag are usage
  errors. A `--skip-analyzed` pass-through has a replay and is written
  with its moves and an empty `<analysis>` / empty `plies`; a Broken
  game has no replay, so no UCI move strings, and under xml or jsonl it
  is reported and counted failed but not written (`--keep-broken` only
  affects the PGN formats, whose Source rendering needs no replay).
- **A20. Names in the Library API sketch** above are superseded by the
  plan's: `Options.Colors` is `Sides` of type `Side` (`Both`, `White`,
  `Black`), shared with the criteria of A4 (`either:` is `Both`);
  `Options.Eval` is `TerminalSearch`; a ply's `PlayedScore`/`Depth` are
  one `PlayedEval analysis.Evaluation{Score, Depth}`, and `After` is the
  same type; there is no separate terminal-score field (the last ply's
  `After` carries it).
- **A19. Tie order follows `saveEvaluation`.** It inserts a line ahead
  of another only on a strictly better score, so equal scores keep the
  engine's MultiPV rank order (`example-output.xml`: `e8g8 -70` before
  `a7a6 -70`). `uci.Engine.Search` sorts stably by `Compare` with ties
  in rank order, never by move text; this fixes XML output and the top-1
  rate (played move equal to `Lines[0]`).
- **A14. The XML writer is hand-written.** uci-analyser writes
  `<tag name = "Event" value = "…" />` with spaces around `=`;
  `encoding/xml` cannot. The writer mirrors `outputTag` and
  `showEvaluationsForMove` byte for byte in layout, and escapes `&`,
  `"`, `<` and `>` (the original escapes only `&` and `\"`, a bug that
  produces ill-formed XML for a `<` in a tag; documented divergence).
  `searchDepth` is the requested depth, `0` under nodes or movetime;
  `limit` carries the limit as sent (`depth 20`, `nodes 1000000`,
  `movetime 2000`). The structural test parses both trees with
  `encoding/xml`.
- **A15. The in-order window is a `cmd/pgnx` helper**, not `uci.Pool`'s
  (`uci` knows engines, not games): `inOrder(items, n, work, emit)`
  dispatches up to `n` items to workers and calls `emit` in item order,
  blocking the reader when `n` results are pending, so streaming memory
  stays O(n) games (ADR 0003).
- **A16. Engine lifecycle details.** `uci.Start` passes `Config.Env`
  through to the child and connects stderr to `Config.Stderr` (the CLI
  gives it the `--log` writer, or discards it). `Close` sends `quit`,
  waits `Config.QuitTimeout` (default 2 s) and kills. Cancellation of a
  `Search` sends `stop`, waits for `bestmove`, and returns `ctx.Err()`.
  A read that hits EOF mid-search returns `uci.ErrEngineExited` with the
  exit status; the pool marks that engine dead and the run counts the
  current and remaining games failed (exit 2) without restarting it.
  Engine start failure or no `uciok` within `Config.StartTimeout`
  (default 10 s) is a usage error before any game is read (exit 1).
- **A17. `Annotator` wording.** `"<id name>, depth 20"`,
  `"<id name>, 1000000 nodes"`, `"<id name>, 2s/move"` (Go duration
  formatting of `--movetime`).
- **A18. Book-depth tag parsing.** `readGame` reads the `BookDepth`
  value with `atoi`, so a non-integer silently becomes 0 and only a
  value outside 0..99 is logged ("Unrealistic book depth") and ignored.
  pgnx treats both cases alike: a value that is not an integer in 0..99
  is logged and the flag value used (a deliberate divergence from the
  silent `atoi` zero); the tag is looked up by exact name (the original's
  substring `find` also matches `BookDepthX`, not reproduced). A `FEN` tag whose
  side to move cannot be read is a replay failure already, so the
  original's "Skipping the game" path is the Broken path.
