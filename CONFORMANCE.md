# Conformance notes

pgnx is tested against pgn-extract's C implementation as a behavioral
oracle, via a golden-corpus harness (`cmd/pgnx/conformance_test.go`,
vendoring the C repo's `test/infiles`/`test/outfiles`) and a differential
script (`scripts/difftest.sh`) that runs both binaries over the same input
and diffs their output. This document lists known, intentional differences
— and a couple of open concerns surfaced by differential testing — so a
divergence can be triaged quickly instead of re-investigated from scratch.

Game/movetext output (the primary product) is held to byte-for-byte
parity wherever both tools implement the same feature. Diagnostics
(error/log wording and destination) and exit codes are explicitly *not*
held to parity; see below.

## Process-level differences

- **Exit codes.** pgnx uses 0 (success), 1 (usage/flag error), 2 (one or
  more games failed to parse/validate/convert). pgn-extract mostly exits 0
  even when individual games are rejected (it only signals failure via its
  diagnostic output, not the process exit status). Scripts that check
  pgnx's exit code to detect bad input should expect this; scripts ported
  from wrapping the C binary should not assume 0 means "no problems."
- **Diagnostics wording and destination.** Per-game error messages and the
  run summary are not required to match the C tool's text. pgnx's
  `--log FILE` is the equivalent of `-l`/`-L`, but message wording,
  formatting, and exact line numbers/columns differ. Only the emitted PGN
  (or other format) output is held to byte parity.

## Feature-scope differences

- **`-W` language-specific piece letters are a separate flag.**
  pgn-extract's `-Wsan[PNBRQK]` suffix (e.g. `-WsanBSLTDK`, exercised by
  the C test suite's `test-WWdeutsch` target, also accepted after `elalg`
  and `xlalg`) is `pgnx convert --piece-letters LETTERS` with `-f san`,
  `elalg` or `xlalg`; the emitted moves match byte for byte, the `X+Y`
  two-character form included. Two deliberate differences at the CLI:
  the C tool silently drops the suffix after `lalg`, `halg`, `uci` and
  `epd` (output.c `set_output_format` sets the letters for san, elalg,
  xlalg and xolalg only), where pgnx rejects `--piece-letters` as a usage
  error; and the C tool counts bytes, so a multi-byte UTF-8 letter is
  "too many piece letters", where pgnx counts runes and accepts e.g.
  Cyrillic `ПКСЛФК+р`. The suffix affects output only: on input both
  tools read the fixed English set plus the German D/T/S/L (decode.c
  `is_piece`; `replay/san.go`) whatever the suffix says, and never the
  suffix's own letters. Covered by the `test-WWdeutsch`
  golden row, `TestPieceLettersRendering` (output) and
  `TestConvertPieceLettersUsageErrors` (cmd/pgnx).
- **CM (ChessMaster) format is `-f cm`, byte-identical to `-Wcm`.**
  `output.c` `output_cm_game` ("probably obsolete"): a `WHITE:`/`BLACK:`
  header from those two tags alone, fixed-width move columns, SAN with
  checkmate spelled `++`, only the comments written directly after a
  move (the C `comment_list`; comments after a NAG or a variation are
  dropped with the NAGs and variations), the result as a `;` comment in
  words, and the layout's quirks (a game ending in white's mating move
  has no blank line after it; `-C` leaves a bare `;` line for a prefix
  comment; a FEN game is written numbered from its position). The format
  ignores every output option but the line width and `--no-comments`, as
  the C tool's does. `split -f cm` names its files `1.cm`, `2.cm`, ...
  (output.c `output_file_suffix`). Pinned by `TestCMOracle` (output) and
  `TestCMConformance` (cmd/pgnx, oracles the C binary produced under
  `cmd/pgnx/testdata/cm`, as the C test suite has no `-Wcm` target).
  Divergences, all outside the output: the C tool's "Unable to output CM
  games other than from the starting position." is a log line in both
  (pgnx's wording is the same; the game is written and the run does not
  fail); `--json` with `-f cm` is a usage error where the C tool warns
  and drops `--json`; `--piece-letters` with `-f cm` is a usage error
  where the C tool ignores the `-Wcm` suffix; and `--keep-broken` emits
  a broken game in Source format, as for every format (see the
  `--keep-broken` bullet). `--eco-split` files stay `.pgn` whatever the
  format, in both tools (eco.c hardcodes the suffix).
- **JSON output (`--json`) is byte-identical to the C tool's where the C
  tool's is JSON.** `convert`/`filter`/`split --json` writes pgn-extract's
  `--json` layout exactly (`output.c` `print_algebraic_game` under
  `json_format`: the `"Tag" : "value",` members, the blank line, the
  `"Moves":[{ "move" : "e4", "nags" : ["$1"]  }, ...]` array with its
  doubled spaces, the generated `evaluation`/`FEN`/`HashCode` fields and
  the trailing-space `-F` form, `[`/`,`/`]` framing per output file), as
  `TestJSONConformance` pins over the golden corpus with oracles the C
  binary produced. Four divergences, all where the C output is not JSON
  or not meant: (1) the C tool keeps writing move numbers through its
  line buffer under `--json`, so once a game passes about twenty moves
  a line of `1. 2. 3. ...` is flushed into the middle of the array;
  pgnx never writes them, which is what `pgn-extract --json
  --nomovenumbers` produces, and `--no-move-numbers` changes nothing
  under `--json`. (2) NAGs that follow one another directly are written
  `["$1""$2"]` by the C tool (`print_items_following_move` only puts a
  comma between separate `Nag` nodes, and consecutive NAGs share one);
  pgnx writes `["$1", "$2"]`. (3) The C tool's `-n` unmatched file gets
  an extra `,` line before each game once more than one game has
  matched (`grammar.c` writes the separator and `print_algebraic_game`
  writes it again by the matched count); pgnx frames each destination
  as one array. (4) `--keep-broken` emits a broken game's source moves,
  as it does in PGN output, where the C tool emits only the moves up to
  the one that failed (its PGN output turns the rest into a comment,
  which JSON output then drops). The
  combinations the C tool refuses with a warning ("JSON output is not
  currently supported with -E, -Wepd or -Wcm") are usage errors in
  pgnx: `--json` with `-f epd`, `-f fen`, `-f cm` or `--eco-split`. As in the C
  tool, `--json` forces comments, variations and results off, so
  `--split-variants` splits nothing and `--total-ply-count` counts the
  main line only; tag values are written exactly as the PGN output
  writes them (source escapes kept, no JSON escaping of anything else).
- **Argument files have pgnx's own grammar, not the C `:-` grammar.**
  pgn-extract's `-A FILE` reads `argsfile.c`'s format (`:-X` flag lines,
  `:-t`/`:-v`/`:-x` sections of bare criteria lines, `:file` inputs); pgnx
  reads `@FILE` arguments in its own one-argument-per-line grammar
  (MIGRATION.md, "Argument files"; ADR 0004). A C argsfile is not accepted
  as is, because its flags are C flags. The expanded arguments then behave
  exactly as typed, so output parity is unaffected: the `test-FENPattern`
  golden target runs both as direct `--tag` flags and through its argument
  file (`test-FENPattern-argfile`). `test-AA` stays excluded until
  duplicate detection lands (beads `pgnx-phase4`); its argument-file part
  is covered by `TestArgumentFileMatchesDirectFlags`.
- **`--keep-broken` always emits in Source format.** pgn-extract's
  `--keepbroken` re-emits a broken game in whatever `-W` format was
  requested. pgnx's `convert --keep-broken` (and `filter --keep-broken`)
  always emits broken games in Source format (SAN exactly as parsed)
  regardless of `-f`: the moves after the failure have no replay detail
  (`replay.Result`), which every other format needs. The rule lives in
  the writer: `output.Writer.WriteGame` given no replay renders Source
  with its other options (line width, roster, stripping) unchanged, and
  the CLI writes a broken game without its partial replay.
- **`validate`/`convert` I/O error lines go to stderr/`--log`, not
  stdout.** Unreadable input files are reported on the log writer
  (stderr by default, or `--log FILE`); they are not folded into
  `validate`'s findings stream on stdout, so `--summary` does not
  suppress them.

## Parser data-model differences

- **NAG/comment interleaving and comments after a variation's closing
  paren are preserved** since 2026-11-03: `pgn.Move` keeps one ordered
  list of the tokens that followed the move (`Annotations`: NAGs,
  comments, variations) in source order, and output walks it, so
  `$1 { c } $2` and `(2. Nf3) { c4 }` round-trip as the C tool writes
  them. See "Ordered annotations" below for the details and the
  remaining differences in that area.
- **A NAG after a variation is kept.** pgn-extract's grammar ends a
  move's annotations at its variations (`move = move_unit NAG_list
  variant*`), so `1. e4 (1. d4) $2 { b } e5 *` makes it abandon the
  movetext at `$2`: it reports "Missing result", emits the game with
  only its tags and `*`, and reads `{ b } e5 *` as a tagless second
  game whose first move fails. pgnx keeps the NAG on the move in place
  and emits `1. e4 (1. d4) $2 { b } 1... e5 *`, a leniency of the same
  kind as the stray-token recovery below.

## Filtering (Phase 2: `pgnx filter`)

`pgnx filter` ports pgn-extract's game-selection criteria (`lists.c`,
`taglines.c`, `end.c`, the bounds/end-state checks in `moves.c` and
`apply.c`, repetition counting in `hashing.c`) and evaluates them in the
same order as `grammar.c`'s `deal_with_game` chain, so which games reach
`--output` versus `--unmatched`, where `--mark-matches` comments land, and
what `--result` criteria see relative to `--fix-result-tags` all match the
oracle. Every in-scope target of the C test suite is a golden row
(`cmd/pgnx/conformance_test.go`), and a differential sweep of 33 flag
combinations over 15 inputs (every relevant golden input plus a 31-game
Chess.com export) produced byte-identical output. Known, intentional
differences:

- **`=~` uses Go RE2 syntax, not POSIX basic regular expressions.**
  pgn-extract compiles `=~` criteria with `regcomp(..., 0)` (POSIX BRE,
  where `+`, `?`, `|`, `(`, `)` are literals unless backslash-escaped).
  pgnx uses Go's `regexp` (RE2, Perl-like syntax). Patterns using only
  `.`, `*`, `^`, `$` and character classes behave the same; patterns
  relying on BRE-specific escaping differ. The golden corpus has no `=~`
  case.
- **Malformed criteria files are an error, not silently truncated.** The
  C tool stops reading a `-t` file at the first line that does not start
  with a tag name (`taglines.c` `process_tag_line` returns FALSE, and
  reading ends), and merely logs a line with a missing quoted value.
  pgnx's `--tag-file`/`--tag` reject any line that does not parse
  (`filter.ReadCriteria` names the line number) with exit status 1.
  `FEN`, `FENPattern` and `FENPatternI` lines parse as positional
  criteria (the pattern forms with the rest of the line as a label) and
  are routed to the positional matcher (see Phase 3 below).
- **A length bound of 0 is a usage error.** `-bl0`/`-b0` in C compute
  `2*(0-1)+1` in unsigned arithmetic and silently match nothing; `-bu`
  below `-bl` is logged and ignored. pgnx rejects `--moves`/`--min-moves`/
  etc. of 0, and a lower bound above the upper bound, with exit status 1.
- **pgnx always replays, so broken games that fail tag criteria are still
  reported.** The C tool skips `apply_move_list` for a game that fails the
  tag checks (unless `-n` is given), so an illegal move in such a game is
  never noticed. pgnx replays every game before evaluating criteria; a
  broken game is logged and makes the exit status 2 whether or not it
  would have matched. Output is unaffected (broken games are emitted
  nowhere unless `--keep-broken`).
- **`--stop-after`, `--select-only` and `--game-limit` stop before reading
  the next game.** The C tool parses one more game after the stop
  condition is met and discards it (`parse_opt_game_list` tests
  `finished_processing` after `parse_game`), so its "games processed"
  diagnostic is one higher and a parse error in that next game is still
  reported. pgnx stops after the game that triggers the condition. Output
  is identical.
- **`--keep-broken` evaluates the criteria against the partial replay.**
  A game whose replay fails is evaluated (length, end state, repetition,
  material) against the moves that did replay, then emitted in Source
  format wherever a matching/unmatched game would go, and still counted as
  broken (exit 2). The C tool with `--keepbroken` likewise evaluates what
  it managed to play, modulo the ordering notes above.
- **A game with `SetUp "1"` and no FEN tag (or an unparsable FEN) is
  emitted nowhere, not even to `--unmatched`.** In the C tool a
  `consistent_FEN_tags` failure only makes the game a non-match: the main
  output never sees it, but the non-matching branch of `deal_with_game`
  (`grammar.c`) still replays it from the standard start and writes it,
  `[SetUp "1"]` and all, to the `-n` file, exit 0:

  ```sh
  printf '[Event "a"]\n[SetUp "1"]\n\n1. e4 *\n' | pgn-extract -TpZZZ -n/dev/stdout -o/dev/null --quiet
  # logs "Missing FEN Tag to accompany SetUp Tag" and prints the game
  ```

  pgnx normalises every game once, before replay, for every command
  (`pipeline.Normalise`, ADR 0002), and a game that step rejects is
  Rejected in the glossary's sense: logged, emitted nowhere (matched,
  `--unmatched` and `--keep-broken` alike), exit 2. `convert` and
  `filter` therefore agree with each other; the `-n` emission of a game
  whose tags the C tool itself called inconsistent is a recovery artefact
  and is not copied. `TestFilterRejectsSetUpWithoutFEN`.
- **Verified: an invalid Result tag is rewritten to `*` on the unmatched
  path too.** `filter.Evaluate` applies the `apply.c` `play_moves` rule
  (an unrecognised Result tag becomes `*`) after the tag criteria have
  seen the tag as written, whether or not they passed (`pgnx-deepen.3`,
  commit 1b36160). Checked against the oracle on 2026-11-02: the C tool's
  non-matching branch replays the game before writing it to `-n`
  (`check_move_validity` repeats the rule), so `-n` carries `*` as well,
  and the tag criteria see the raw value (`-Tr1:` matches, `-Tr*` does
  not); with no criteria, and with a `*` movetext result, likewise:

  ```sh
  printf '[Event "x"]\n[Result "1:0"]\n\n1. e4 1-0\n' | pgn-extract -TpZZZ -n/dev/stdout -o/dev/null --quiet
  # prints the game with [Result "*"] and the 1-0 token, logging
  # "Inconsistent result strings * vs 1-0"
  printf '[Event "x"]\n[Result "1:0"]\n\n1. e4 *\n' | pgn-extract -TpZZZ -n/dev/stdout -o/dev/null --quiet
  # prints the game with [Result "*"]
  ```

  `pgnx filter --player ZZZ --unmatched -`, `pgnx convert`, `--result 1:`
  and `--result '*'` give byte-identical output for the same inputs.
  `TestEvaluateInvalidResultTagBecomesStar`.
- **The summary line counts matched games.** `filter` prints
  `"N game(s) matched out of M."` where N counts every game that satisfied
  the criteria (including games held back by `--select-only`/
  `--skip-matching`, as `num_games_matched` does in C) and M is the number
  of games read. It is suppressed by `--quiet` and by `--suppress-matched`.
- **Verified: FEN castling spelling matches for Chess960 positions.**
  Every FEN pgnx writes (`--mark-matches FEN`, `--fen-comments`, `-F`,
  `-f epd`, `-f fen`, `--json`, the FEN tag `--drop-ply` adds) comes
  from `chess.Board.FEN`,
  whose castling field now follows `build_basic_EPD_string` (apply.c):
  a side with both rights is `KQ`/`kq` whatever files its rooks start on
  (X-FEN), and a lone right is `K`/`Q` on the standard file or the rook's
  file letter otherwise (`Gd` for White's g-rook and Black's d-rook).
  Checked against the oracle on 2026-11-04 with `--fencomments`,
  `--markmatches FEN`, `-F` and `-Wepd` on Chess960 starts given as
  `KQkq`, `DGdg`, `GDgd`, `Kq` and `HAha` (`TestCastlingFENSpelling`),
  and over the Chess960 games of `twic1036` and `twic1215` with
  `--fencomments` (identical). `chess.FromFEN` reads a mixed field such
  as `Kd` back, as the C tool does, so the FEN tag `--drop-ply` writes
  for a Chess960 game replays.
  One divergence, where the C tool misreads its input: it assigns the
  first file letter of a Shredder-FEN castling field to the kingside
  right and the second to the queenside, so `DGdg` round-trips as
  `DGdg` where `GDgd` becomes `KQkq`; pgnx reads a letter by its file
  relative to the king and writes `KQkq` for both. In both tools the
  `KQ` of a side with both rights names the outermost rooks, so a right
  for the inner of two rooks on one wing is lost when the other wing's
  right is also held (a lone such right keeps its file letter).
- **Verified: the Chess960 `Variant` tag is added.** `pipeline.Normalise`
  ports `consistent_FEN_tags`/`chess960_setup` (grammar.c): a FEN game
  with no `Variant` tag whose start is a Chess960 setup (move 1, kings
  opposite on their home ranks, all four castling rights, full pawn and
  back ranks with the same piece type on each file for both sides, and
  not the standard back rank) gets `[Variant "chess 960"]`, emitted in
  the oracle's tag order (after `ECO`, before `SetUp`/`FEN`, and after
  the roster under `-7`). Checked against the oracle on 2026-11-04
  (`TestNormaliseAddsChess960Variant`, `TestConvertAddsChess960Variant`).
  The C tool logs "Missing Variant Tag for non-standard setup"; pgnx
  adds the tag silently, as both tools add `SetUp`. Its
  `--addfencastling` branch is not ported.

## Positional matching and ECO (Phase 3)

`pgnx filter` ports pgn-extract's positional criteria (`apply.c`
`play_moves`/`position_matches`, `fenmatcher.c`, the `-x` reader in
`moves.c`), move-sequence matching (`moves.c` `check_textual_variations`)
and their `--startply`/`--matchplylimit`/`--wtm`/`--btm`/`--markmatches`/
`--addlabeltag` modifiers; `convert` and `filter` port ECO classification
and ECO-split output (`eco.c`). Every in-scope target of the C test suite
is a golden row, and a differential sweep of fifteen flag combinations
(`-x`, `-v`, `-P -v`, `--vanywhere`, `-Tf`, `--fenpatterni`, `-H`, `-t`
with FEN lines, `-e`, `-e -7`, `-e -TeB1`, `--startply` with `-Tf`,
`--matchplylimit` with `-x`, `--wtm`, `--addlabeltag`) over the golden
inputs and one 8,005-game TWIC issue produced byte-identical output
apart from the pre-existing classes listed under the 2026-10-30 findings
below. Known, intentional differences:

- **pgnx replays past the search depth.** `play_moves` stops applying
  moves once the ply count passes the positional search depth
  (`--matchplylimit`, or the length of the longest `-x` line) without a
  match, so an illegal move beyond that depth in a non-matching game is
  never noticed by the C tool. pgnx replays every game in full before
  evaluating criteria: such a game is logged as broken and makes the
  exit status 2. Output is unaffected (the game is emitted nowhere
  unless `--keep-broken`); the matched and `-n` outputs were confirmed
  identical on the TWIC issue with `--matchplylimit 20`.
- **Malformed positional input is a usage error.** A FEN pattern that is
  "badly formed" is logged and dropped by the C tool, which then, with
  positional matching switched on but nothing to match, selects no
  games; a malformed material constraint is logged and the pattern kept
  without it; a `-v` line containing only move numbers becomes an empty
  sequence that every game matches. pgnx rejects all three with exit
  status 1 (`PatternSet.Add`, `ParseSequence`'s `ErrNoMoves`), naming
  the flag or file line. An unreplayable `-x` line, a non-hexadecimal
  `-H` value and an unreadable ECO file are fatal in both tools.
- **Sequence matching is textual on the moves as written**, whatever
  the output format. `-v`/`--sequence` compares the move text from the
  source (check glyphs normalised to a single `+`, `!`/`?` glyphs
  dropped), not the canonical SAN that `convert` emits, because the C
  tool runs `check_textual_variations` before its output-time rewrite.
  `Ngf3` in a sequence therefore matches only a game that wrote `Ngf3`,
  even though the `san` output of that game shows `Nf3`. This is parity,
  recorded here because it is easy to mistake for a bug.
- **The implicit ECO file is a separate flag.** `-e` with no file name
  uses `$ECO_FILE` or `eco.pgn` in the current directory; pgnx spells
  that `--eco-default`, because `--eco-file` with an optional value
  would make `--eco-file FILE` read FILE as an input. An empty
  `$ECO_FILE` counts as unset (the C tool tries to open `""` and fails).
- **ECO diagnostics differ.** The C tool logs every "ECO hash collision"
  (two lines in the ECO file reaching the same position at the same
  ply) and each line it fails to replay as the file is read. pgnx keeps
  the first of two colliding lines silently (the same line the C tool
  keeps) and reports unreplayable lines as one count on the log writer
  (`skipped N ECO lines that could not be replayed`), suppressed by
  `--quiet`.
- **An inverse pattern with a material constraint keeps the constraint.**
  `add_fen_pattern` builds the colour-reversed pattern by truncating the
  original text at the scan pointer, which has already stepped past the
  `:` when a constraint is present; the reversed text therefore starts
  with `rank1:` and is rejected as "badly formed", so `--fenpatterni
  'pattern:constraint'` silently matches only the original orientation
  (verified with the C binary). pgnx adds the reversed pattern with the
  same constraint. Because the C tool parses the constraint of an inverse
  pattern with `both_colours` set, the constraint is already
  colour-symmetric, so this only ever adds matches of the mirrored
  position, never changes which boards the original orientation matches.
- **`m` is colour-neutral under inversion.** `reverse_fen_pattern` swaps
  the case of every letter, turning the not-a-pawn metacharacter `m` into
  `M`, which matches nothing. pgnx leaves `m` unchanged in the reversed
  pattern.

## Output transforms (Phase 2b: convert transforms, `pgnx split`)

`convert`, `filter` and `split` port pgn-extract's output-side rewrites
(output.c `format_game`/`print_items_following_move`, apply.c
`rewrite_moves`/`drop_plies_from_start`/`shannonEvaluation`, map.c
`init_hashtab` for the HashCode tag, grammar.c `select_output_file` for
`-#`). Every in-scope target of the C test suite is a golden row or
harness function (test-plycount, test-addhashcode, test-plylimit,
test-FF, test-fencomments, test-evaluation, test-nochecks, test-notags,
test-linenumbers, test-dropply, test-hash), and a differential sweep of
nineteen flag combinations over the 6,083-game TWIC issue 1200
(`--plycount --totalplycount --addhashcode`, `--fencomments`,
`--hashcomments`, `--evaluation`, `-F`, `--commentlines`, `--commentlines
--fencomments -w40`, `--notags` in SAN and EPD, `--nochecks` in SAN and
ELALG, `--linenumbers`, `--plylimit 7` with and without `-V -C`,
`--dropply 6`, `--dropply -4 --plycount`, `--dropply 2 -Wfen`,
`-#500,3`) was byte-identical. Known, intentional differences:

- **A game too short for `--drop-ply` is reported.** The C tool's
  rewrite fails for a game with fewer plies than `--dropply` asks to
  drop (or to keep, for a negative count); `format_game` then emits
  nothing, silently, while the run's summary still counts the game as
  matched. pgnx Rejects the game with a reason on the log (`cannot drop
  N plies from a game of M`), emits it nowhere, and exits 2. Output is
  identical. Three games of TWIC 1200 (0- and 1-ply games) hit this.
  Under `--keep-broken` both tools emit the game untouched by the drop
  (`rewrite_game` keeps the board); pgnx also logs it and exits 2.
- **`--drop-before` reads only a move's leading comments**, as
  `find_matching_comment` reads only the C tool's `comment_list`: a
  comment written after a NAG (`e5 $1 { c2 }`) or after a variation
  drops nothing in either tool (`pgn.Move.LeadingComments`, since
  2026-11-03; before that pgnx matched every comment on the move).
- **Kept broken games count and annotate their typed moves.** With
  `--keep-broken`, the C tool's PlyCount, TotalPlyCount, `--evaluation`
  and `--fencomments` cover only the plies that replayed (the rest
  become a comment); pgnx counts every parsed move and, emitting the
  game in Source format without a replay (the `--keep-broken` entry
  above), adds no generated comments. HashCode sums the plies that
  replayed in both tools.
- **`--drop-before` counts absolute plies, as the C tool does.** The
  number of plies to drop is taken from the board's move number after
  the commented move (`(move_number - 1) * 2`, plus one for Black to
  move), which for a game starting from a FEN counts from move 1, not
  from the game's first move. So `--drop-before` on a FEN game can drop
  more plies than lie before the comment, or reject the game as too
  short. Mirrored deliberately (`transform.dropPlies`); it is what the
  C tool outputs.
- **A HashCode tag is always recomputed.** `format_game` rewrites a
  HashCode tag the game already carries whether or not `--addhashcode`
  was given; pgnx does the same (`transform.Apply` with zero options).
  The value is the C tool's: the low 32 bits of the sum of its weak
  hash (`chess.Board.WeakHash`, a port of map.c's table) over every
  main-line position after a move, taken before any plies are dropped.
- **`-Fpattern`, `--fencommentformat` and `--quiescent` are not
  ported.** `--final-fen` is the plain `-F` (a quoted FEN comment after
  the last move); the C form that replaces a comment matching a
  pattern with the FEN, the format string for FEN comments, and the
  quiescence threshold that lets `--plylimit` run on past the limit
  until a quiet move have no pgnx surface. The C test suite's
  test-FF-text target (`-Fdiagram`) is excluded from the golden harness
  on this basis.
- **`--split-variants` splits once, then transforms each game.**
  `--splitvariants` (grammar.c `split_variants`) is ported as
  `transform.SplitVariations`: the main line stripped of variations,
  then one game per variation, depth first, with the comments that
  followed a variation's closing paren moved before the preceding
  move's NAGs, a variation's prefix comment onto the move before the
  branch, a Result tag of `*` and the variation's own result token or
  `*`. test-splitvariants is a golden row, and a differential of the
  flag with `--ply-count --total-ply-count --add-hash-code`,
  `--fen-comments`, `--hash-comments`, `--evaluation`, `--final-fen`,
  `--ply-limit 3`, `--no-comments`, `--no-nags`, `--comment-lines`,
  `--split-depth 1` and the lalg/elalg/epd formats over every golden
  input with a variation was byte-identical. The C tool, though, calls
  `format_game` (which rewrites the game) on the *same* `Game` for
  every split game, so its other rewrites compound: `--linenumbers`
  prepends its comment once more per game emitted (the sixth game of a
  split carries six copies), `--dropply N` drops N further plies from
  each game in turn (and loses the variations of the plies dropped),
  and `--dropbefore` with `--splitvariants -o` crashes. pgnx splits the
  game as parsed and then runs the transforms over each emitted game
  independently, so each carries the line-number comment once, has its
  own first N plies dropped and its own `--drop-before` comment looked
  for. What the C tool does share is mirrored: every split game's
  HashCode is the main line's (`cumulative_hash_value` is summed when
  the game is replayed for matching), while PlyCount and TotalPlyCount
  count the emitted game. UCI output does not split (`-Wuci` turns
  `keep_variations` off, and `output_game` splits only with it on;
  the C tool makes `-Wuci --splitvariants`, in that order, a usage
  error, pgnx never does), and `--split-variants` with
  `--no-variations` is a usage error, as `-V` with `--splitvariants`
  is. `pgnx split --games N` counts source games, as `-#N` counts
  matched games (`select_output_file`), so a game's split parts stay
  in one file. Under `--keep-broken` every game split from
  a broken game is emitted in Source format; a variation that does not
  replay (which the C tool fails the whole game for, with or without
  the flag, and pgnx tolerates) is reported, emitted nowhere, and under
  `--keep-broken` emitted in Source format. Note that the C tool's
  `--splitvariants` reads a following numeric argument as its depth, so
  `--splitvariants -7` swallows `-7`; `-7 --splitvariants` is the
  equivalent of `--split-variants --seven-tag-roster`.
- **Usage errors instead of warnings.** `--no-tags` with
  `--seven-tag-roster` or `--roster`, a negative `--ply-limit`, a
  missing player file, and `split` with `--output` or `--eco-split`
  exit 1; the C tool exits 1 for the first three and warns-and-ignores
  `-o` with `-#`.
- **`--fen-comments` in UCI output.** `-Wuci` disables comments, NAGs,
  variations, move numbers and check suffixes in the C tool, but not
  the generated FEN/hash/evaluation comments, which it still emits; pgnx
  mirrors this.
- **`--ply-limit` in FEN output.** `print_FEN_move_list` tests the limit
  once, against the starting ply: a game that starts past it lists no
  positions, one within it lists every position; EPD output ignores the
  limit altogether. Mirrored.
- **`--no-checks` on Source output.** The C tool cuts the move text at
  its first `+` (failing that, `#`) and drops whatever followed. pgnx's
  Source format keeps `!`/`?` glyphs on the move text rather than
  turning them into NAGs (the C lexer does), so `Qh4#!!` becomes `Qh4`
  in both tools, but the C tool also emits `$3` where pgnx emits
  nothing; that is the pre-existing glyph difference, not a
  `--no-checks` one.

## Differential-testing findings (2026-08-07 run)

`scripts/difftest.sh` was run over every file in
`cmd/pgnx/testdata/golden/infiles/*.pgn` (56 files, default `san` format)
and over pgn-extract's own `eco.pgn` (2,014 games, ~12k lines) as a
larger real-world corpus. The full per-file table lived in an uncommitted
working-session report and was not preserved; to regenerate it, run
`for f in cmd/pgnx/testdata/golden/infiles/*.pgn; do scripts/difftest.sh "$f"; done`
(requires the C binary — see the script's `C_BIN` variable). Two findings
were fixed; the rest are the documented differences above.

- **Fixed:** a leading file-level comment with no tag section, no moves,
  and no result before it (e.g. `eco.pgn`'s opening `{ ... }` credits
  block, which precedes the first game's `[ECO ...]` tags with nothing in
  between) was parsed by pgnx as a phantom empty game (`Result: "*"`,
  default seven-tag-roster values) and emitted as spurious output. The C
  oracle (`grammar.c`'s `parse_game`) explicitly discards any prefix
  comment seen before a game's tag section and treats a "game" with no
  tags, no moves, and no result as nothing to emit. `pgn.parser.parseGame`
  now applies the same rule: a parsed unit with zero tags, zero moves, and
  an empty result is skipped rather than returned. Verified: pgnx's output
  over `eco.pgn` is now byte-identical to the C oracle's.
- **Intentional, behind a parser flag — tags-only game (no moves, no
  result).** A "game" consisting of a complete tag section but no movetext
  and no result token — a stub record some real-world PGN collections
  contain, e.g. a placeholder entry with `[Event]`/`[Site]`/etc. filled in
  but the game itself never played out — is never emitted by pgn-extract
  (`grammar.c`'s `parse_game` returns `current_symbol != EOF_TOKEN`, so a
  game that reaches end of input without a result token is never dealt
  with). pgnx's parser used to yield it, and the CLI emitted a full
  seven-tag header plus a bare `*`. Decided 2026-11-02 (ADR 0002, beads
  `pgnx-tagsonly-game`): the parser skips it behind
  `pgn.ParserOptions.SkipTagsOnly`, which all four commands set, so the
  CLI's game counts and numbering match the oracle; the library default
  keeps the record. The rule is "tags and an empty movetext" (no moves,
  no result token, nothing the parser discarded, no comment), or any
  game with no moves and no result token that ends at end of input; a
  mid-file zero-move game whose movetext held a stray token or a comment
  is still emitted, as the C tool emits it (the `+/-` forfeit in
  `TestStrayTokensConformance`). Mid-file, a stub followed directly by
  the next game's tags is not a game in either parser: both read tags
  across blank lines, so the stub's tags run on into the next game's
  (last occurrence wins) and the two outputs are identical.
  `TestScannerSkipTagsOnly`, `TestTagsOnlyGameSkipped`. Repro:

  ```sh
  cat > tagsonly.pgn <<'EOF'
  [Event "Test"]
  [Site "?"]
  [Date "????.??.??"]
  [Round "?"]
  [White "?"]
  [Black "?"]
  [Result "*"]

  EOF

  # Both emit nothing and exit 0.
  pgn-extract -7 --quiet tagsonly.pgn
  pgnx convert --quiet --seven-tag-roster tagsonly.pgn

  # Mid-file the stub's tags merge into the next game in both tools:
  # one game, Event "u", White "Ghost", Result "1-0".
  printf '[Event "t"]\n[White "Ghost"]\n[Result "1-0"]\n\n[Event "u"]\n\n1. d4 *\n' > stub.pgn
  pgn-extract --quiet stub.pgn
  pgnx convert --quiet stub.pgn
  ```
- **Fixed — invalid-UTF-8 bytes were corrupted to U+FFFD.** Several
  `odds.pgn` tag values (and many TWIC team/player/site tags) contain raw
  Latin-1 bytes (e.g. `0xE7`, `0xE9`). pgn-extract is byte-oriented and
  passes them through; pgnx's lexer used `bufio.Reader.ReadRune`, which
  substituted U+FFFD. `pgn/lexer.go` now scans a block buffer of raw
  bytes and takes a token's text as one sub-slice of it, so Latin-1 and
  UTF-8 alike pass through tag values and comments unchanged; bytes >= 0x80 outside
  strings/comments are skipped as unknown characters, as before. The
  scanner still streams one game at a time. Output wrapping counts bytes
  (`len`), as the C tool does. Covered by `pgn/bytes_test.go`. Tag output
  must not re-escape these bytes (every tag line now goes through
  `Writer.writeTag`/`quoteTagValue` in `output/output.go`, which escapes
  only a bare `"`; no Go `%q` remains); with raw quoting `difftest.sh`
  over `odds.pgn` and several Latin-1 TWIC issues is clean.
- **Script scope note, not a bug:** `difftest.sh` runs both binaries with
  no flags beyond `--quiet`/`-f`/`-o` (per its usage: `<input.pgn>
  [format]`). `testdata/golden/infiles/nested-comment.pgn` is designed to
  exercise `--nestedcomments`/`--nested-comments`; without that flag, both
  tools' lenient-recovery behavior differs (pgn-extract's per-token
  recovery still emits six empty games from the malformed movetext, while
  pgnx's replay drops the one game outright on the first illegal token).
  With `--nested-comments` passed to pgnx and `--nestedcomments` to
  pgn-extract — the flag combination the golden harness actually uses —
  output is byte-identical. Not a real divergence; the plain differential
  script simply doesn't thread per-file flags.

## Differential-testing findings (2026-10-29 run, Phase 2)

`scripts/difftest.sh` gained `PGNX_CMD`, `C_FLAGS` and `PGNX_FLAGS` so
filter runs can be diffed. The sweep described under "Filtering" above
surfaced three Phase 1 (`convert`) divergences; two were fixed with the
oracle as justification and one is documented.

- **Fixed:** unrecognised tags were emitted in each game's source order.
  pgn-extract's lexer assigns an unknown tag name an index the first time
  it is seen anywhere in the run (any game, matched or not, or a `-t`
  file), and `output.c` emits leftover tags by index — i.e. in run-wide
  first-seen order. On a Chess.com export where some games list
  `Tournament` before `CurrentPosition` and others after, the two tools
  disagreed. `output.TagRegistry` now records first-seen order; `convert`
  and `filter` share one registry per run, fed every parsed game (and the
  tag names in criteria files) before writing. The five tags pgn-extract
  predefines but leaves out of its default order (`BlackFideId`,
  `HashCode`, `MatchLabel`, `TotalPlyCount`, `WhiteFideId`) are emitted
  ahead of unknown tags, in that order, as their fixed indices dictate.
- **Fixed:** `convert` emitted `[Result "1/2"]`, `[Result "?"]` and
  invalid Result tags (e.g. `"1:0"`) unchanged. The C parser's
  `check_result` (`grammar.c`) rewrites `"1/2"` to `"1/2-1/2"` and fills an
  absent, empty or `"?"` tag from the terminating token, and `play_moves`
  (`apply.c`) replaces any remaining non-PGN value with `"*"`. The first
  two rules are `pipeline.Normalise`, which every command runs once per
  game before replay (ADR 0002); the third is the first step of the
  criteria stage (`filter.Evaluate`, which `convert` runs with no
  criteria), after tag criteria have seen the tag as written, as in C.
  The output writer trusts the tags it is given and only supplies the
  roster default `"*"` for an absent tag, so every format now prints the
  same Result: until 2026-11-02 the writer normalised the SAN roster tag
  at render time while the EPD `c1` comment printed the raw tag
  (`[Result "?"]` with a `*` token gave `c1 ?;`, the oracle gives
  `c1 *;`). `TestConvertEPDResultNormalised`,
  `TestConvertRosterResultNormalised`.
- **Open divergence — a game with moves but no result token.** When a
  game's movetext is not terminated by a result token, pgn-extract reports
  "Missing result" and, if the game is the last in the file, emits nothing
  for it; if another game follows, it emits the tag section with
  `[Result "*"]` and a bare `*` with the moves discarded. pgnx emits the
  moves followed by `*` in both cases. The C behaviour loses data and
  looks like a parser-recovery artefact rather than a design choice, so it
  is documented rather than copied. Repro:

  ```sh
  printf '[Event "first"]\n\n1. e4 e5 2. Nf3\n\n[Event "second"]\n\n1. d4 *\n' > noresult.pgn
  pgn-extract --quiet noresult.pgn   # first game: tags + "*" only
  pgnx convert --quiet noresult.pgn  # first game: "1. e4 e5 2. Nf3 *"
  ```

  Narrow exception, matching the oracle: if such a game's moves do **not**
  replay (the C tool never replays them, so it never notices), pgnx drops
  the moves and emits the tag section with the Result tag as the movetext,
  exactly as pgn-extract does, and reports the game as a problem (exit 2).
  A TWIC double forfeit whose whole movetext is `0-0` hits this: `0-0` is
  lexed as kingside castling, there is no result token, and the C tool
  emits a bare `*` game (see the stray-token entry below). Without the
  exception pgnx rejected the game and emitted nothing. `--keep-broken`
  keeps the moves (Source format) instead.

## Stray movetext tokens (beads `pgnx-twic-straytoken`)

About 45 TWIC games carry non-move words in the movetext: a lone `-`,
`+/-` / `-/+` as the whole movetext of a forfeit, a bare piece letter
(`26. N 1/2-1/2`), `-O`, and `0-0` as a double-forfeit "result". pgnx used
to treat each as a move, fail the replay and emit nothing for the game
(exit 2). The decision is to **match the oracle**:

- **Fixed:** the lexer now classifies a word as a move only if it "seems
  valid" (a port of `move_seems_valid`, `decode.c`, used by `lex.c`); any
  other word, and a single `-` that does not begin the null move `--`
  (`lex.c`, DASH case, "Single '-' not allowed"), is a stray token. As in
  the C lexer (`Unknown move text N.`) the parser discards it and keeps the
  game; the movetext simply continues. `+` and `/` were already ignored.
  The token is logged as a warning (`game n: warning: ... skipped
  unrecognised movetext token "N"`; wording is not held to parity) and the
  game is emitted, but it counts as a problem, so the run exits 2 (the C
  tool exits 0). `Game.SkippedTokens` exposes them to library users.
- **Fixed:** a game with no moves is printed with its Result tag (as
  normalised by the pipeline) as the movetext, not the result token and not a default `*`
  (`output.c`, "Take account of a possible zero move game"). So `+/-`
  movetext with `[Result "+/-"]` gives the tag section with `[Result "*"]`
  and a bare `*`; `26. N 1/2-1/2` with `[Result "1-0"]` gives a bare `1-0`.
- **Fixed (narrowly):** `0-0` as the entire movetext, see the exception
  added to the missing-result entry above.
- **Verified:** the stray-token games of `twic943`, `twic1041`, `twic1051`
  and `twic1110` are byte-identical to the oracle; golden test
  `TestStrayTokensConformance` (`cmd/pgnx/testdata/stray`) covers `+/-`,
  a lone `-`, bare piece letters, and `0-0`. `ff` is not a stray token:
  both tools take it as a pawn move and reject the game (C: "Failed to
  make move").
- **Open divergence — `-1` / `-2` and other digit-after-dash tokens.** In
  `1. e4 e5 -1 2. Nf3 1/2-1/2` the C lexer discards `-` and then yields
  the move number `1`; two move numbers in a row end `parse_move_list`
  (`grammar.c`), the game is reduced to "Missing result" (tags only), and
  `skip_to_next_game` restarts at the next move, producing a second,
  tagless game `1. Nf3 1/2-1/2`. pgnx skips the `-` and parses one intact
  game `1. e4 e5 2. Nf3 1/2-1/2`. This is a recovery artefact of the C
  grammar (a phantom game and lost moves), so it is documented, not
  copied. Repro:

  ```sh
  printf '[Event "x"]\n[Result "1/2-1/2"]\n\n1. e4 e5 -1 2. Nf3 1/2-1/2\n' > dash1.pgn
  pgn-extract --quiet dash1.pgn   # tags + "1/2-1/2", then a tagless "1. Nf3 1/2-1/2" game
  pgnx convert --quiet dash1.pgn  # "1. e4 e5 2. Nf3 1/2-1/2"
  ```
- **Fixed (2026-11-02):** when a file's last game is only stray tokens
  (movetext `-`, nothing after), the C tool stops at EOF and emits
  nothing; pgnx used to emit the tag section and `*`. The tags-only skip
  (`SkipTagsOnly`, see the tags-only entry above) now covers any game
  with no moves and no result token that ends at end of input, so pgnx
  emits nothing either, and logs no warning for the discarded token
  (the C tool logs "Single '-' not allowed" but exits 0). Mid-file the
  two agree as before: such a game is emitted as a zero-move game.
  `TestTagsOnlyGameSkipped`.
- **Known minor difference:** the C lexer gathers a move word from its own
  narrower character set, so `Nf3Z` is `Nf3` plus junk there; pgnx gathers
  the whole word and discards it.

## Differential-testing findings (2026-10-30 run, Phase 3)

The sweep described under "Positional matching and ECO" above ran
`scripts/difftest.sh` with fifteen `C_FLAGS`/`PGNX_FLAGS` combinations
over every golden input except `nested-comment.pgn` (which needs the
per-file flag the script does not thread; see the 2026-08-07 note) and
over `twic1500.pgn` (8,005 games). One Phase 3 divergence was fixed; the
remaining diffs are pre-existing classes already documented here.

- **Fixed:** the colour-reversed pattern added by `--fenpatterni` was
  unlabelled, so `--addlabeltag` added no `MatchLabel` tag to a game
  matched in the mirrored orientation. `add_fen_pattern` receives the
  empty string as the label from the `--fenpatterni` flag and labels the
  reversed pattern `label + "I"`, i.e. `"I"`, so the C tool emits
  `[MatchLabel "I"]` for such games. `PatternSet.Add` now always labels
  the inverse `label+"I"`. A `FENPatternI "pattern"` criteria line with
  no label is different: `taglines.c` passes a NULL label and the
  reversed pattern gets `""`, so no tag is added; `PositionCriteria.
  AddCriterion` reproduces that. Both forms were confirmed against the C
  binary on `petrosian.pgn` and the TWIC issue.
- **Fixed (`pgnx-w1j`), surfaced by `-e -7`:** `--seven-tag-roster`
  used to drop the `Variant`/`SetUp`/`FEN` tags of a game that starts
  from a FEN, leaving the movetext unreplayable. Following `output.c`
  `print_algebraic_game`, a game carrying a `FEN` tag now gets `Variant`,
  `SetUp` and `FEN` (each if present, in that order) after the seven
  roster tags and after any ECO extras. `SetUp` without `FEN` is not
  emitted. `test-promotion-in.pgn` and `test-setup-in.pgn` are now
  byte-identical under `-7` (with and without `-e`); `odds.pgn` still
  differs for Latin-1 bytes (null moves have since been ported; see
  "Null moves" below). The
  separate gap that `consistent_FEN_tags` does not add a Chess960
  `Variant` tag is unchanged.
- Also seen, since fixed or documented above: NAG/comment interleaving
  (`test-nagcomments.pgn`), comments across a variation boundary
  (`test-splitvariants.pgn`, now a golden row under `--split-variants`)
  and Latin-1 tag bytes (`odds.pgn`).

## Differential-testing findings (2026-10-31 TWIC corpus run)

`scripts/twicdiff.sh` runs both tools over every file of a directory in
parallel (`convert -f san`, byte comparison, a `.diff` kept per divergent
file) and is the repeatable in-the-wild regression check behind the
beads `pgnx-twic` epic. The corpus is the 749 TWIC issues 920–1668
(about 3.6M games; local only, `twic/` is gitignored). Baseline before
this epic, 2026-10-29: 588/749 issues identical, 161 divergent, 928
games rejected by pgnx. After the five sibling fixes (Latin-1 bytes,
Chess960 castling rights, tag quoting, stray movetext tokens,
black-to-move numbering): 740/749 identical, 9 divergent, 227 rejected,
70 stray-token warnings. Two new classes surfaced and were fixed; the
run then stands at 744/749 identical, 5 divergent, 226 rejected, 70
warnings (663 s wall, 8 workers).

- **Fixed — `convert` did not add `SetUp "1"` to a FEN game.** grammar.c
  `consistent_FEN_tags` runs on every parsed game before `apply_move_list`,
  whether or not criteria are in force, and silently adds the missing
  `SetUp` tag ("such a common problem that it makes more sense just to
  silently correct it"). pgnx did this only inside `filter.Evaluate`, so
  `pgnx filter` matched the oracle and `pgnx convert` did not (TWIC 1267,
  1393, 1426: a Chess960 event, two games tagged with the standard start
  FEN, one adjourned-game fragment). The rule now lives in
  `pipeline.Normalise`, which `convert`, `filter` and `validate` all run
  on every game before replaying it (ADR 0002; at first it was a
  `filter.ConsistentFENTags` call that only `convert` made). Following
  the C tool's main output it also rejects a game with `SetUp "1"` and no
  FEN tag, or an unparsable FEN: pgnx logs it and exits 2, emitting it
  nowhere; the C tool logs "Missing FEN Tag to accompany SetUp Tag",
  exits 0, and would still write the game to a `-n` file (see the
  Filtering section). `TestConvertAddsSetUpToFENGame`/
  `TestConvertDropsSetUpWithoutFEN`/`TestFilterRejectsSetUpWithoutFEN`.
  The separate gap that `consistent_FEN_tags` also adds
  `[Variant "chess 960"]` to an untagged Chess960 start is unchanged.
- **Fixed — a pawn move to the last rank with no promotion piece.**
  `69. Kf5 b1 0-1` (TWIC 970) is accepted by the C tool as `b1=Q+`:
  map.c `determine_move_details` reclassifies a `PAWN_MOVE` whose
  destination is the last rank as a promotion and, "since the move
  string doesn't tell us", assumes a queen. pgnx rejected the game.
  `replay.decodeSAN` now keeps the queen candidate when no promotion
  piece is written, for SAN, captures and bare long-algebraic pawn moves
  alike; `san`, `lalg` and `uci` output of such a move matches the
  oracle (`b8=Q`, `b7b8Q`). `TestDecodeSAN`.
- **Remaining divergences, all one documented class.** The five issues
  still differing (TWIC 1071, 1182, 1196, 1260, 1469) are games whose
  movetext ends in a malformed result — `-` (with `[Result "-"]`),
  `1-O`, `00-1`, `0-2` — or hits two move numbers in a row after stray
  tokens (`34. R R 35.`). The C grammar ends the move list, reports
  "Missing result" and emits the tag section with the Result tag as the
  movetext (plus, for the consecutive-move-number case, a phantom
  tagless game); pgnx keeps the moves and emits them with `*`, or
  rejects the game when the moves do not replay. See the missing-result
  entry under the 2026-10-29 findings and the `-1`/`-2` entry under
  stray tokens; these are recovery artefacts and are documented, not
  copied.
- **Remaining rejections are genuine.** The games pgnx still rejects are
  rejected by the C tool too (the outputs are identical), chiefly `--`
  null moves on the main line, illegal castling and impossible piece
  moves, plus the stray-token games whose skipped word shifts the move
  colours.

## Replay exposes typed facts (2026-11-02, beads `pgnx-deepen.2`)

`replay.Position` now carries the ply number (`PlyNumber`, pgn-extract's
`play_moves` count: the one-based number of the move about to be played)
and `replay.MoveInfo` records en passant; output, filter and eco read
those instead of re-parsing the FEN string. One parity fix fell out:

- **Fixed — a FEN tag with a fullmove field of 0.** apply.c
  `new_fen_board` clamps a move number below 1 to 1, so the oracle
  numbers such a game from `1.` and its `-Wfen` output prints `... 6 1`
  for the start position. pgnx numbered the movetext from 1 already
  (output clamped on its own) but emitted the FEN with `0` and counted
  plies from -1. The clamp now lives where the C tool has it, on the
  replay's starting board, so every consumer agrees.
  `TestFullmoveClampedInFEN`, `TestFullmoveZeroFEN`.

## One pipeline per run (2026-11-02, beads `pgnx-deepen.4`)

`pipeline.New(Config).Process(g)` now runs pgn-extract's `deal_with_game`
sequence (normalise, replay, broken-ness against `--keep-broken`, ECO
classification, criteria) for `convert` and `validate`; `pgnx-deepen.5`
routed `filter` through it as well (see below). No output changed. Two
notes for triage:

- `validate` reports exactly what `convert` would fail on: a game
  Normalise rejects, a replay failure, or a game with no result token
  whose moves were dropped (a warning in `convert`, exit 2 there too).
  Before, `validate` replayed the original moves and reported the illegal
  move itself; now it reports the dropped moves. Both are findings.
- The criteria stage runs in `validate` and `convert` with no criteria,
  so the `apply.c` Result rewrite (an invalid tag becomes `*`) is applied
  before anything is written, exactly as for `filter`; `validate` writes
  nothing, so it is unobservable there.

## One run struct per command (2026-11-02, beads `pgnx-deepen.5`)

`convert`, `filter` and `validate` now share one per-game sequence in
`cmd/pgnx/run.go` (observe tags, `pipeline.Process`, route, write) and
one setup helper; `filter`'s private copies of the replay and ECO stages
are gone, and its route only sends the outcome through
`filter.Selector`, `--suppress-matched` and `--unmatched`. No output
changed: `TestFilterNoCriteriaEqualsConvertOverGoldenInputs` pins
byte-identical output, diagnostics and exit codes for `convert` and
`filter` with no criteria (with and without `--keep-broken`) over every
golden input, the golden suite is unchanged, and a filter-mode
differential (`PGNX_CMD=filter scripts/difftest.sh`, no criteria,
`-TpCarlsen` and `--checkmate`) over 21 TWIC issues showed no
divergence.

## Epic corpus result (2026-11-02, beads `pgnx-deepen`)

On the epic's integration tip, the full TWIC convert differential
(`scripts/twicdiff.sh`, SAN, 749 issues) reproduced the 2026-10-31
baseline exactly: 744/749 identical, the same five divergent issues
(twic1071, twic1182, twic1196, twic1260, twic1469: the documented
"missing result" class), 226 rejected games and 70 warnings with
identical per-file counts; and filter mode (`-TpCarlsen`,
`--checkmate`, and `-n` against `--unmatched`) was byte-identical over
twic1000, twic1250 and twic1500.

## Null moves (2026-11-03, beads `pgnx-nullmoves`)

`--allownullmoves` and `--odds` are ported: `pgnx convert`, `filter`,
`split` and `validate` take `--allow-null-moves`, and `filter` takes
`--odds`. The golden targets `test-allownullmoves` and `test-odds` are
rows in `conformance_test.go`, and the 39 local TWIC issues that contain
a main-line `--` (the "null moves on the main line" rejection class of
the 2026-10-29 baseline) are byte-identical to the C tool under the
flag, in every format and with every generated comment.

- **What a null move does to the board** follows `apply.c` `apply_move`,
  which skips `make_move` for a `NULL_MOVE` and only flips the side to
  move (advancing the move number after Black): the en passant square,
  the halfmove clock and the castling rights are left exactly as they
  were, so `1. e4 --` reaches `... w KQkq e3 0 2`. `chess.NullMove` and
  `Board.Apply` reproduce this; the FEN, EPD, `--fencomments`,
  `--hashcomments`, `--evaluation`, `HashCode`, `PlyCount` and
  `--dropply` outputs were each checked against the C binary.
- **The stale en passant square** that a null move leaves with the
  *other* side to move is where two latent differences hid, both now
  fixed to the C rule: `map.c` `generate_pawn_moves` only generates an
  en passant capture onto the capturing side's sixth (White) or third
  (Black) rank, and `zobrist.c` only hashes the en passant file when a
  pawn of the side to move stands on that same fixed rank beside it.
  pgnx's move generator and `Board.Zobrist` used to derive the
  capturing rank from the square itself, which let White's d2/f2 pawns
  "capture" onto e3 after `1. e4 --` (two extra moves in the
  `--evaluation` mobility term, a different `--hashcomments` value).
- **Every format writes `--`**, UCI included: `output.c` `print_move`
  writes `NULL_MOVE_STRING` in its SAN and long-algebraic cases alike
  and never `0000`. `chess.Move.UCI()` returns `0000` for the null move
  as the UCI protocol spells it, but the `uci` output format does not
  use it. `Z0`, the alternative spelling `lex.c` accepts, replays as a
  null move too and is written `--` in every format but Source, which
  keeps `Z0` as written (the C lexer rewrites it before parsing, a
  source-fidelity difference of the same kind as the others listed
  under "Parser data-model differences").
- **Without the flag** a main-line null move is an illegal move:
  `convert` rejects the game (Broken under `--keep-broken`, emitted in
  Source format as every broken game is) and `validate` reports it. The
  C tool replays the whole game before rejecting it; pgnx stops at the
  null move, which is only observable through `--keep-broken`'s partial
  replay (ECO classification of a broken game's plies). Null moves in
  variations are accepted by both tools without any flag (`grammar.c`
  `parse_move_unit` tests `RAV_level == 0`).
- **`--odds`** is `grammar.c` `check_for_odds`, run after the length
  bounds: a FEN tag whose middle four ranks are empty, White to move at
  move 1 (a fullmove field below 1 counts as 1, as `new_fen_board` reads
  it), and a difference between the sides in their number of pawns,
  knights, bishops, rooks or queens. `odds.pgn` reproduces the C tool's
  56 of 64 games.
- **Known divergence, not held to parity:** the stale en passant
  square can also be "captured" onto by the side that created it in
  the C tool: `decode.c`'s SAN path is looser than its move generator
  and accepts `1. e4 -- 2. dxe3` (emitting it, with a pawn on e3 and
  the e4 pawn still there) and `2... f5 3. -- exf6` (as `e7xf6ep`).
  pgnx resolves SAN against its generated legal moves and rejects both
  as illegal. Neither occurs in a real game record.
- **Known divergence, not held to parity:** a null move can leave a
  king en prise, and both tools then accept its capture (`1. Rh8+ --
  2. Rxa8`). pgnx appends a check glyph computed against the captured
  king's cached square (`Rxa8#`); the C tool writes `Rxa8` and warns
  about an inconsistent result. A position with no king is outside
  what either tool defines, so this is documented rather than matched.

## Ordered annotations (2026-11-03, beads `pgnx-ordered-annotations`)

`pgn.Move` now holds its NAGs, comments and variations as one ordered
list, `Annotations`, filled by the parser in source order; `NAGs()`,
`Comments()`, `LeadingComments()` and `Variations()` are views of it and
`AddComment` is how the rest of pgnx adds a comment. This is the data
model pgn-extract's grammar implies (`move_unit comment* (NAG+ comment*)*
(variant comment*)*`, with each NAG group's comments on the `Nag` and a
comment after `)` as the variation's `suffix_comment`), flattened: in
the C tool every one of those lists is printed in source order anyway.

- **Output order is source order.** `print_items_following_move` prints
  the move's `comment_list`, then each NAG with its comments, then the
  generated comments (`--evaluation`, `--fen-comments`,
  `--hash-comments`), then each variation with the comments that
  followed its closing paren.
  pgnx walks `Annotations` and emits the generated comments before the
  first variation (or after the last annotation when there is none),
  which is the same place. `--no-nags` keeps the comments that followed
  the NAGs and `--no-variations` keeps the comments that followed the
  variations, in position, as the C tool does. Oracle cases are pinned
  in `output/annotations_test.go`; `test-nagcomments` joined the golden
  harness (`TestGoldenConformanceNAGComments`, both the plain and the
  `-N -a` run) and `test-splitvariants.pgn` converts identically
  without the flag (and, since `--split-variants` was ported, with it:
  `TestGoldenConformance/test-splitvariants`), so both left
  `scripts/golden-difftest-known.txt`.
- **Generated match comments go before the NAGs.** `--mark-matches`
  (positional, material, piece-count, repetition and N-move-rule marks)
  reach the game through `append_comments_to_move`, which appends to
  `comment_list`, so the C tool emits `1. e4 { MATCH } $1 { a } (1. d4)`
  for `1. e4 $1 { a } (1. d4)`. `AddComment` inserts after the leading
  comments and before the first NAG or variation to match; before this
  change pgnx rendered the mark after the NAGs.
- **`--commented` counts only leading comments.** `comments_in_move_list`
  tests each move's `comment_list` and recurses into variations' moves;
  a comment that follows a NAG or a variation, and a variation's prefix
  comment, do not make a game commented. pgnx matched any move comment
  before; it now matches the C tool.
- **A result inside a variation is kept.** `parse_variant` accepts a
  result token before the closing paren and prints it after the
  variation's last move (`(1... c5 { x } 1-0)`), honouring
  `--noresults`. pgnx used to end the variation at the result, attach
  what followed to the move outside it and report an unmatched `)`.
  `pgn.Variation.Result` carries the token now, and `output` writes it;
  a result that ends a variation does not touch the game's own result
  or the missing-result rules. Two edges stay different, both outside
  the oracle corpus: a comment between that result and the `)` the C
  tool moves before the last move's NAGs (`append_comment` on
  `comment_list`), where pgnx keeps it in source order (`c5 $1 { x }
  1-0 { y }` is emitted as written, the C tool as `c5 { y } $1 { x }
  1-0`); and a move after the result the C tool reports as a missing
  `)` and reads as the next main-line move, where pgnx keeps it in the
  variation, before the result.
- **A NAG after a variation** stays a leniency; see "Parser data-model
  differences" above.
- **Corpus result.** `scripts/golden-difftest.sh`: 53 golden inputs
  identical, 1 known divergence (`nested-comment.pgn`), 0 unexpected.
  TWIC (`scripts/twicdiff.sh`, 2026-11-03): 744/749 identical, the same
  5 issues as the 2026-10-31 run, all the documented missing-result
  class.

## Duplicate detection (Phase 4: `pgnx dedupe`, 2026-11-05, beads `pgnx-phase4`)

pgn-extract's duplicate family is ported as the `dedupe` subcommand: `-D`
(the default disposition), `-d FILE` (`--duplicates`), `-U`
(`--only-duplicates`), `-c FILE` (`--check-file`), `--fuzzydepth N`
(`--fuzzy-depth`) and `--deletesamesetup` (`--same-setup`), composing with
every `filter` flag as the C flags compose with every criterion. The golden
targets `test-duplicates`, `test-noduplicates`, `test-nounique`, `test-ZZ`,
`test-checkfile`, `test-fuzzydepth` (depths 0, 3, 4, 5) and `test-AA` (the
argsfile target, through a translated argument file) are rows in
`cmd/pgnx/dedupe_conformance_test.go` and byte-match both the unique and the
duplicates oracle files. The seen-set, the game key and the setup set are
the `dedup` package (`hashing.c`); the evaluation order is pinned by CLI
tests: the visit comes after every criterion and before the Selector, so a
game that fails `--player` never registers, `--first-game` and `--stop-after`
count only input games, and a dropped duplicate is unmatched (`--unmatched`
receives it, the summary does not count it).

- **Identity is the placement key, not the weak hash.** The C tool pairs
  `final_hash_value` and `cumulative_hash_value`, both built from
  `weak_hash_value`; pgnx pairs `replay.Position.Placement` (Phase 3's
  placement key) and its sum over the main-line moves. Both are
  placement-only 64-bit keys whose only observable property here is
  equality, and the placement key is computed by every replay anyway.
  `chess.Board.WeakHash` stays what it is, the value behind the emitted
  `HashCode` tag. Variations never contribute in either tool
  (`apply_variations` accumulates into a copy of the game).
- **`-Z` (the on-disk hash table) is not ported.** The seen-set is an
  in-memory map, one entry per registered game, which is a few words per
  game as ADR 0003 allows (the whole-corpus run below records the cost).
  `test-ZZ`'s oracle files are byte-identical to `test-duplicates`'s, so
  the harness runs it as a second row of the same command.
- **The list-file form of `-c` is not ported.** The C tool treats a `-c`
  argument without a `.pgn` suffix as a file naming check files; pgnx's
  `--check-file` takes PGN files only, and a list is an argument file of
  `--check-file` lines (MIGRATION.md). `test-checkfile`'s second run
  (`-cclist.txt`) is therefore the same pgnx command as its first.
- **The `From:` / `First found in:` lines.** Written into the duplicates
  file only, before each diverted duplicate, exactly as `deal_with_game`
  writes them: `{ From: <input> }` when the input differs from the one the
  last duplicate came from, then `{ First found in: <origin> }`; the input
  and origin names are the paths as given on the command line, `stdin`
  and `_stdin_` for standard input (`hashing.c`: "Without a filename,
  suppressing duplicates on stdin does not work"). `--no-comments`
  suppresses both, as `-C` does, which every golden target relies on.
  Three small differences, none reachable by a golden target: under
  `--json` pgnx writes neither line, where the C tool writes them raw
  into the array it is building and produces invalid JSON; a name longer
  than the line width is written on one line by pgnx, where the C tool's
  `print_str` would wrap it; and under `--suppress-matched` with
  `--duplicates` the C tool still writes the two lines for the game it
  then does not write, while pgnx writes nothing.
- **Identity is computed on the game as parsed**, as the C tool hashes
  it inside `apply_move_list` before `rewrite_game`: the route visits
  `pipeline.Outcome.SourceReplay`, the replay the criteria judged, so
  `--drop-ply`/`--drop-before` do not change a game's identity and a game
  is visited once, on its own replay, before `--split-variants` splits it
  (pinned by `TestDedupeIdentityIsTheGameAsParsed`). ECO classification
  and the mark comments change no position.
- **The `From:` line on a repeated input.** pgnx writes it when the
  source *name* changes; the C tool compares `current_input_file`
  pointers, which differ for the same file named twice in a row, so it
  writes the line again where pgnx does not. Not reachable by a golden
  target.
- **Fuzzy identity where the C tool reads uninitialised memory.** Under
  `--fuzzydepth N` with N > 0 the C tool records `fuzzy_duplicate_hash`
  only when a move with ply number N is played (`apply.c:1039`); for a
  game without that ply (fewer than N plies, or a FEN start beyond ply N)
  the field is whatever the stack slot held, in practice the previous
  game's value, and both the bucket the game is stored in and the fuzzy
  comparison use it. pgnx gives such a game no fuzzy key and falls back to
  its exact pair, so identical short games are duplicates and short games
  are never confused with long ones. The two tools therefore differ, by
  design, on inputs with games shorter than the depth:
  `test-nobadresults.pgn` (one-ply games, all `1. e4`) at depth 10 is
  eight duplicates in pgnx and none in the C tool;
  `test-promotion-in.pgn` (one-ply FEN games from move 55) at depth 10 is
  four duplicates in pgnx and three in the C tool, the C tool pairing
  different promotions through the stale value; and TWIC issue 1500
  (8,005 games) at depth 10 is 8,978 duplicates in pgnx against 8,856
  (the 122 are repeated short records). At depths 0, 3, 4 and 5 over
  `test-fuzzydepth.pgn`, and at any depth over inputs whose games all
  reach it, the outputs are identical. A related edge the same way:
  the C tool records the fuzzy hash only from `--startply` on
  (`check_for_match`), pgnx regardless of `--start-ply`.
- **`--same-setup`** (`check_duplicate_setup`) is the one stateful
  criterion inside the C tool's chain, and sits at the same point in
  `filter.Evaluate` (ADR 0002, 2026-11-05 amendment): a game that fails a
  tag criterion never registers its starting position; one that fails a
  length bound does; a seen setup leaves the game unmatched before its
  moves are compared, so it reaches `--unmatched` and never the duplicates
  file even when its moves repeat the first game's. The identity is the
  full Polyglot hash of the FEN (`generate_zobrist_hash_from_fen`), so the
  clocks do not count and the side to move does. Differential run against
  the C binary (`--deletesamesetup -D` vs `dedupe --same-setup`) over
  `cmd/pgnx/testdata/same-setup.pgn` (output and unmatched files) and TWIC
  issue 1500: identical.
- **Differential sweep (2026-11-05)**: `scripts/difftest.sh`'s pairing
  over every golden `.pgn` input and TWIC issue 1500, nine flag
  combinations (`-D`; `-d` with and without `-C`; `-U`; `-c petrosian.pgn
  -D`; `--fuzzydepth 0` and `10` with `-d`; `-D -TpFischer`; `-D -n`),
  comparing the output and, where written, the duplicates or unmatched
  file: 502 identical, 11 divergent, of which 8 are `nested-comment.pgn`
  (the pre-existing parser class above, every combination) and 3 the
  fuzzy-depth-10 class just described. `-D` alone, `-d`, `-U`, `-c`,
  `-D -Tp` and `-D -n` are byte-identical on every input.
- **TWIC corpus, per file (2026-11-05)**: `PGNX_CMD=dedupe C_FLAGS='-D'
  scripts/twicdiff.sh` over the 749 local issues: 745 identical, 4
  divergent (twic1182, 1196, 1260, 1469), all four from the five issues
  of the documented "missing result" grammar-recovery class (the
  2026-10-31 run above), with that class's effect amplified: the C tool
  drops the moves of such a game, so the game it keeps has the start
  position as its only position and the key `(start, 0)`, which every
  later move-less game shares, and under `-D` those are dropped as its
  duplicates; pgnx keeps the moves (as documented) and emits each game.
  The fifth issue of the class, twic1071, is identical under `-D`, its
  move-less game being the first of its kind in the file. No new class.
- **TWIC corpus, one process (2026-11-05)**: both tools over all 749
  issues in a single invocation with `-D`, the one run where the seen-set
  is large (3,562,665 games emitted by the C tool). Compared game by game:
  pgnx emits 8 games the C tool drops and 1 game differently, all in the
  four issues above and all the same move-less class; nothing else
  differs. Cost: pgnx peak RSS 273 MB in 2,122 s against the C tool's
  117 MB in 498 s (the throughput gap is `pgnx-perf`'s; the seen-set's
  share is within ADR 0003's "a few words per game").

## Replay-dependent corpus pass (2026-11-30, beads `pgnx-7my`)

The SAN pass of `scripts/twicdiff.sh` writes a variation from its source
text whether or not pgnx replayed it, so a replay fault confined to
variations (found in review of `pgnx-perf.1.3`: a move's second
variation replayed against the first one's leftover move list) produced
no diff in it and no failing golden row.

- **`REPLAY=1 scripts/twicdiff.sh`** runs both tools with a FEN comment
  after every move (`--fencomments` / `--fen-comments`), which needs the
  position after every move of every variation, and adds the fixtures of
  `cmd/pgnx/testdata/variations` to the inputs. The fixtures matter: the
  749 local TWIC issues hold one variation between them (twic1097), so
  on the corpus the pass checks the board at every main-line ply and
  little else. Over the corpus on 2026-11-30: 744 identical, the same
  five divergent issues as the SAN pass (twic1071, 1182, 1196, 1260,
  1469, the "missing result" class), 226 rejected games and 70 warnings,
  204 s with 8 jobs. A binary that fails every variation after a move's
  first passes the SAN pass, and fails this one on the fixture alone.
- **`TestSiblingVariationsConformance`** pins sibling and nested
  variations, from the standard start and from a FEN, in `lalg` and with
  `--fen-comments` against oracle files generated by the C binary
  (`cmd/pgnx/testdata/variations`).
- **Open: `lalg` is not the corpus pass** because it has its own
  divergences: a `FMT=lalg` run on 2026-11-11 differed on 61 issues,
  in at least some of them on the castling moves of Chess960 games
  (the C tool writes `e8f8` where pgnx writes `e8g8`). Not yet
  classified; beads `pgnx-lalg960`.
