package replay

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/kyleboon/pgnx/chess"
	"github.com/kyleboon/pgnx/pgn"
)

func parseOne(t *testing.T, src string) *pgn.Game {
	t.Helper()
	s := pgn.NewScanner(strings.NewReader(src), pgn.ParserOptions{})
	if !s.Next() {
		t.Fatalf("no game parsed: %v", s.Err())
	}
	return s.Game()
}

func TestReplayFoolsMate(t *testing.T) {
	g := parseOne(t, "1. f3 e5 2. g4 Qh4# 0-1\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Moves) != 4 || len(r.Positions) != 5 {
		t.Fatalf("lengths: %d moves, %d positions", len(r.Moves), len(r.Positions))
	}
	last := r.Moves[3]
	if last.SAN != "Qh4#" || !last.IsMate || !last.IsCheck {
		t.Errorf("last move: %+v", last)
	}
	if r.Positions[0].Zobrist != 0x463b96181691fc9c {
		t.Errorf("initial hash wrong")
	}
	wantFinal := "rnb1kbnr/pppp1ppp/8/4p3/6Pq/5P2/PPPPP2P/RNBQKBNR w KQkq - 1 3"
	if got := r.FinalBoard().FEN(); got != wantFinal {
		t.Errorf("final FEN = %s", got)
	}
}

func TestReplayFENTagStart(t *testing.T) {
	g := parseOne(t, "[FEN \"8/P6k/8/8/8/8/8/K7 w - - 0 1\"]\n\n1. a8=Q *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Moves[0].SAN != "a8=Q" {
		t.Errorf("move = %+v", r.Moves[0])
	}
}

func TestReplayVariations(t *testing.T) {
	g := parseOne(t, "1. e4 e5 (1... c5 2. Nf3) 2. Nf3 *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	vs := r.Variations(1)
	if len(vs) != 1 || vs[0] == nil || len(vs[0].Moves) != 2 || vs[0].Moves[0].SAN != "c5" {
		t.Fatalf("variation replay wrong: %+v", vs)
	}
	// A move without variations, an index past the line and a nil or
	// empty Result have none.
	if r.Variations(0) != nil || r.Variations(2) != nil || r.Variations(3) != nil || r.Variations(-1) != nil {
		t.Errorf("variations where there are none: %v %v %v %v", r.Variations(0), r.Variations(2), r.Variations(3), r.Variations(-1))
	}
	if (*Result)(nil).Variations(0) != nil || (&Result{}).Variations(0) != nil {
		t.Error("nil or empty Result should have no variations")
	}
	// A variation's own Result answers for its moves the same way.
	if vs[0].Variations(0) != nil || vs[0].Variations(1) != nil {
		t.Error("the variation has no nested variations")
	}
}

func TestReplayIllegalMove(t *testing.T) {
	g := parseOne(t, "1. e4 e4 *\n") // black cannot play e4
	_, err := Game(g, Options{})
	var ime *IllegalMoveError
	if !errors.As(err, &ime) {
		t.Fatalf("want IllegalMoveError, got %v", err)
	}
	if ime.Ply != 2 || ime.SAN != "e4" {
		t.Errorf("error detail: %+v", ime)
	}
}

func TestPlyCount(t *testing.T) {
	cases := []struct {
		src  string
		want int
	}{
		{"1. e4 e5 2. Nf3 *\n", 3},
		{"1. f3 e5 2. g4 Qh4# 0-1\n", 4},
		{"*\n", 0},
		{"[FEN \"8/8/8/8/8/8/k7/4K2R b K - 0 40\"]\n\n40... Kb2 *\n", 80},
		{"[FEN \"8/8/8/8/8/8/k7/4K2R w K - 0 40\"]\n\n40. O-O *\n", 79},
	}
	for _, c := range cases {
		g := parseOne(t, c.src)
		r, err := Game(g, Options{})
		if err != nil {
			t.Fatalf("%q: %v", c.src, err)
		}
		if got := r.PlyCount(); got != c.want {
			t.Errorf("%q: PlyCount = %d, want %d", c.src, got, c.want)
		}
	}
}

func TestPositionClocks(t *testing.T) {
	g := parseOne(t, "1. Nf3 Nf6 2. Ng1 *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	last := r.Positions[3]
	if last.HalfmoveClock != 3 || last.FullmoveNumber != 2 || last.SideToMove != chess.Black {
		t.Errorf("final position clocks: %+v", last)
	}
}

func TestBoardsOnDemand(t *testing.T) {
	g := parseOne(t, "1. f3 e5 2. g4 Qh4# 0-1\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	const startFEN = "rnbqkbnr/pppppppp/8/8/8/8/PPPPPPPP/RNBQKBNR w KQkq - 0 1"
	start, final := r.StartBoard(), r.FinalBoard()
	if start.FEN() != startFEN {
		t.Errorf("StartBoard FEN = %s", start.FEN())
	}
	if final.FEN() != "rnb1kbnr/pppp1ppp/8/4p3/6Pq/5P2/PPPPP2P/RNBQKBNR w KQkq - 1 3" || !final.IsCheckmate() {
		t.Errorf("FinalBoard FEN = %s", final.FEN())
	}
	// The boards are the caller's to mutate: applying the game's typed
	// moves to StartBoard walks the positions, and a later call still
	// returns the start position.
	for i, mi := range r.Moves {
		start.Apply(mi.Move)
		if start.Zobrist() != r.Positions[i+1].Zobrist {
			t.Errorf("after move %d: %s, hash %#x want %#x", i, start.FEN(), start.Zobrist(), r.Positions[i+1].Zobrist)
		}
	}
	if r.StartBoard().FEN() != startFEN {
		t.Error("StartBoard was mutated through the returned board")
	}
	if (&Result{}).StartBoard() != nil || (&Result{}).FinalBoard() != nil || (*Result)(nil).FinalBoard() != nil {
		t.Error("empty result should have no boards")
	}
}

// TestBoardsOfPartialReplay pins that a replay stopped by an illegal move
// still offers the boards of its partial result: the final board is the
// position the failing move was attempted from.
func TestBoardsOfPartialReplay(t *testing.T) {
	g := parseOne(t, "1. e4 e5 2. Nf3 Nf3 *\n") // no black knight reaches f3
	r, err := Game(g, Options{})
	if err == nil {
		t.Fatal("expected replay failure")
	}
	if len(r.Positions) != 4 || r.FinalBoard().FEN() != "rnbqkbnr/pppp1ppp/8/4p3/4P3/5N2/PPPP1PPP/RNBQKB1R b KQkq - 1 2" {
		t.Errorf("partial FinalBoard = %s, positions %d", r.FinalBoard().FEN(), len(r.Positions))
	}
	if r.StartBoard().FEN() != chess.NewBoard().FEN() {
		t.Errorf("partial StartBoard = %s", r.StartBoard().FEN())
	}
}

// TestVariationBoards pins that a variation's Result carries boards of
// its own: its start is the position before the move it branches from.
func TestVariationBoards(t *testing.T) {
	g := parseOne(t, "1. e4 e5 (1... c5 2. Nf3) 2. Nf3 *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	v := r.Variations(1)[0]
	if v.StartBoard().FEN() != r.BoardAt(1).FEN() || v.FinalBoard().Zobrist() != v.Positions[2].Zobrist {
		t.Errorf("variation boards: start %s final %s", v.StartBoard().FEN(), v.FinalBoard().FEN())
	}
}

func TestUnderpromotionRecorded(t *testing.T) {
	g := parseOne(t, "[FEN \"8/P6k/8/8/8/8/8/K7 w - - 0 1\"]\n\n1. a8=N *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Moves[0].Move.Promotion != chess.Knight {
		t.Errorf("promotion = %v, want Knight", r.Moves[0].Move.Promotion)
	}
}

func TestReplayPlacementKeyPerPly(t *testing.T) {
	g := parseOne(t, "1. f3 e5 2. g4 Qh4# 0-1\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range r.Positions {
		b, err := chess.FromFEN(r.BoardAt(i).FEN())
		if err != nil {
			t.Fatalf("ply %d: %v", i, err)
		}
		if p.Placement != b.PlacementKey() {
			t.Errorf("ply %d: Placement = %#x, PlacementKey(FEN) = %#x", i, p.Placement, b.PlacementKey())
		}
		if p.Placement == 0 {
			t.Errorf("ply %d: Placement is zero", i)
		}
	}
	if r.Positions[0].Placement == r.Positions[1].Placement {
		t.Error("Placement unchanged after 1.f3")
	}
}

// TestEnPassantRecorded pins that replay marks an en passant capture on
// the MoveInfo, so that renderers need not infer it from the previous
// position's FEN, and that an ordinary pawn-takes-pawn is not marked.
func TestEnPassantRecorded(t *testing.T) {
	g := parseOne(t, "1. e4 a6 2. e5 f5 3. exf6 *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	ep := r.Moves[4]
	if !ep.EnPassant || ep.Captured != chess.Pawn || ep.Move.To.String() != "f6" {
		t.Errorf("exf6: %+v, want EnPassant with a captured pawn", ep)
	}
	for i := 0; i < 4; i++ {
		if r.Moves[i].EnPassant {
			t.Errorf("move %d marked en passant", i)
		}
	}

	g = parseOne(t, "1. e4 d5 2. exd5 *\n")
	r, err = Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if r.Moves[2].EnPassant || r.Moves[2].Captured != chess.Pawn {
		t.Errorf("exd5: %+v, want a plain pawn capture", r.Moves[2])
	}
}

// TestPlyNumber pins Position.PlyNumber to pgn-extract's play_moves
// convention (apply.c: plies = move_number*2 - (to_move == WHITE ? 1 : 0)):
// the absolute, one-based number of the move about to be played, so the
// standard start is ply 1 and a FEN start derives from the FEN's move
// number and side to move. A fullmove field below 1 is clamped to 1 as
// new_fen_board does.
func TestPlyNumber(t *testing.T) {
	cases := []struct {
		src  string
		want []int // per position, in order
	}{
		{"1. e4 e5 2. Nf3 *\n", []int{1, 2, 3, 4}},
		{"[FEN \"8/8/8/8/8/8/k7/4K2R w K - 0 40\"]\n\n40. O-O *\n", []int{79, 80}},
		{"[FEN \"8/8/8/8/8/8/k7/4K2R b K - 0 40\"]\n\n40... Kb2 41. Ke2 *\n", []int{80, 81, 82}},
		{"[FEN \"7k/3P4/7K/8/8/8/8/8 w - - 6 0\"]\n\nd8=Q *\n", []int{1, 2}},
		{"[FEN \"7k/3P4/7K/8/8/8/8/8 b - - 6 0\"]\n\nKg8 *\n", []int{2, 3}},
	}
	for _, c := range cases {
		g := parseOne(t, c.src)
		r, err := Game(g, Options{})
		if err != nil {
			t.Fatalf("%q: %v", c.src, err)
		}
		if len(r.Positions) != len(c.want) {
			t.Fatalf("%q: %d positions, want %d", c.src, len(r.Positions), len(c.want))
		}
		for i, want := range c.want {
			if got := r.Positions[i].PlyNumber(); got != want {
				t.Errorf("%q: Positions[%d].PlyNumber() = %d, want %d", c.src, i, got, want)
			}
		}
		// PlyCount is the number of plies completed: one less than the
		// ply number of the final position (apply.c half_moves_played).
		if got, want := r.PlyCount(), c.want[len(c.want)-1]-1; got != want {
			t.Errorf("%q: PlyCount() = %d, want %d", c.src, got, want)
		}
	}
}

// TestFullmoveClampedInFEN pins that a FEN tag whose fullmove field is 0
// starts at move 1 in every typed field and in the FEN replay emits, as
// the C tool's new_fen_board clamps it (oracle: -Wfen prints "... 6 1").
func TestFullmoveClampedInFEN(t *testing.T) {
	g := parseOne(t, "[FEN \"7k/3P4/7K/8/8/8/8/8 w - - 6 0\"]\n\nd8=Q *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := r.Positions[0]
	if p.FullmoveNumber != 1 || r.StartBoard().FEN() != "7k/3P4/7K/8/8/8/8/8 w - - 6 1" {
		t.Errorf("start position: %+v, FEN %s", p, r.StartBoard().FEN())
	}
}

// A null move ("--", or the "Z0" spelling pgn-extract's lexer also takes)
// in the main line is rejected unless AllowNullMoves, and is always
// accepted inside a variation (grammar.c parse_move_unit, apply.c
// play_moves: "Null moves (--) only allowed in variations").
func TestReplayNullMoveMainLineNeedsOption(t *testing.T) {
	g := parseOne(t, "1. e4 -- 2. d4 *\n")
	_, err := Game(g, Options{})
	var ill *IllegalMoveError
	if !errors.As(err, &ill) || ill.Ply != 2 || ill.SAN != "--" {
		t.Fatalf("want IllegalMoveError at ply 2 for --, got %v", err)
	}
}

func TestReplayNullMoveMainLineAllowed(t *testing.T) {
	for _, spelling := range []string{"--", "Z0"} {
		g := parseOne(t, "1. e4 "+spelling+" 2. d4 *\n")
		r, err := Game(g, Options{AllowNullMoves: true})
		if err != nil {
			t.Fatalf("%s: %v", spelling, err)
		}
		null := r.Moves[1]
		if !null.Move.IsNull() || null.SAN != "--" || null.IsCheck || null.Captured != chess.NoPiece {
			t.Errorf("%s: null MoveInfo = %+v", spelling, null)
		}
		// apply.c leaves the board as it was: e3 stays, the clock does
		// not advance, only the side to move and move number change.
		if got := r.BoardAt(2).FEN(); got != "rnbqkbnr/pppppppp/8/8/4P3/8/PPPP1PPP/RNBQKBNR w KQkq e3 0 2" {
			t.Errorf("%s: FEN after null = %s", spelling, got)
		}
		if got := r.BoardAt(3).FEN(); got != "rnbqkbnr/pppppppp/8/8/3PP3/8/PPP2PPP/RNBQKBNR b KQkq d3 0 2" {
			t.Errorf("%s: FEN after 2. d4 = %s", spelling, got)
		}
		if r.PlyCount() != 3 {
			t.Errorf("%s: PlyCount = %d, want 3", spelling, r.PlyCount())
		}
	}
}

func TestReplayNullMoveInVariationAlwaysAllowed(t *testing.T) {
	g := parseOne(t, "1. e4 (1. d4 --) e5 *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	v := r.Variations(0)[0]
	if v == nil || len(v.Moves) != 2 || !v.Moves[1].Move.IsNull() {
		t.Fatalf("variation replay = %+v", v)
	}
	if got := v.BoardAt(2).FEN(); got != "rnbqkbnr/pppppppp/8/8/3P4/8/PPP1PPPP/RNBQKBNR w KQkq d3 0 2" {
		t.Errorf("FEN after variation null = %s", got)
	}
}

// Generating legal moves is the cost of a ply, so a replay generates each
// position's legal moves at most once: a quiet ply once, before the move,
// which decoding and SAN rendering share; a checking ply a second time
// after it, for mate detection, and the next ply of the line then reuses
// that list rather than generating again. A variation starts from its
// parent's position, so its first ply reuses the parent's list too.
func TestReplayGeneratesLegalMovesOncePerPosition(t *testing.T) {
	// full counts generations of every legal move of a position, which
	// only bare long-algebraic notation needs; targeted counts
	// generations of the candidates a SAN move names, one per ply.
	// Neither the mate test after a check (which stops at the first
	// legal reply) nor castling text (which probes the one move it
	// names) generates a list.
	cases := []struct {
		name           string
		moves          string
		plies          int
		full, targeted int
	}{
		{"quiet plies", "1. e4 e5 2. Nf3 Nc6", 4, 0, 4},
		{"check, then the checked side's reply", "1. e4 d5 2. Bb5+ c6", 4, 0, 4},
		{"mate", "1. e4 e5 2. Qh5 Nc6 3. Bc4 Nf6 4. Qxf7#", 7, 0, 7},
		{"castling text", "1. e4 e5 2. Nf3 Nc6 3. Bc4 Nf6 4. O-O", 7, 0, 6},
		{"bare long-algebraic notation", "1. e2e4 e7e5 2. Nf3", 3, 2, 1},
		{"variation from the parent's position", "1. e4 (1. d4 d5) 1... e5", 4, 0, 4},
		{"sibling variations", "1. e4 (1. d4 d5) (1. e3 d5 2. Bb5+ c6) 1... e5", 8, 0, 8},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g := parseOne(t, c.moves+" *")
			var full, targeted int
			testHookGenerate = func(isFull bool) {
				if isFull {
					full++
				} else {
					targeted++
				}
			}
			defer func() { testHookGenerate = nil }()
			r, err := Game(g, Options{})
			if err != nil {
				t.Fatal(err)
			}
			if n, ok := countPlies(r); !ok || n != c.plies {
				t.Fatalf("replayed %d plies (every variation ok: %v), want %d", n, ok, c.plies)
			}
			if full != c.full || targeted != c.targeted {
				t.Errorf("generations = %d full, %d targeted; want %d full, %d targeted",
					full, targeted, c.full, c.targeted)
			}
		})
	}
}

// TestBoardAtMidGame pins the FEN of mid-game positions produced on demand
// from the typed moves rather than stored per ply: a FEN-start game with
// Black to move and an en passant square, a double pawn push that sets a
// new one, and the capture en passant that uses it.
func TestBoardAtMidGame(t *testing.T) {
	start := "rnbqkbnr/pppp1ppp/8/4p3/3PP3/8/PPP2PPP/RNBQKBNR b KQkq d3 0 2"
	g := parseOne(t, "[FEN \""+start+"\"]\n[SetUp \"1\"]\n\n2... exd4 3. c4 dxc3 4. Nxc3 *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		start,
		"rnbqkbnr/pppp1ppp/8/8/3pP3/8/PPP2PPP/RNBQKBNR w KQkq - 0 3",
		"rnbqkbnr/pppp1ppp/8/8/2PpP3/8/PP3PPP/RNBQKBNR b KQkq c3 0 3",
		"rnbqkbnr/pppp1ppp/8/8/4P3/2p5/PP3PPP/RNBQKBNR w KQkq - 0 4",
		"rnbqkbnr/pppp1ppp/8/8/4P3/2N5/PP3PPP/R1BQKBNR b KQkq - 0 4",
	}
	if len(r.Positions) != len(want) {
		t.Fatalf("%d positions, want %d", len(r.Positions), len(want))
	}
	for i, w := range want {
		if got := r.BoardAt(i).FEN(); got != w {
			t.Errorf("BoardAt(%d).FEN() = %s, want %s", i, got, w)
		}
	}
	// The board is the caller's to mutate; a later call is unaffected.
	r.BoardAt(2).Apply(r.Moves[2].Move)
	if got := r.BoardAt(2).FEN(); got != want[2] {
		t.Errorf("BoardAt(2) after mutating an earlier copy = %s", got)
	}
	if r.BoardAt(len(want)) != nil || r.BoardAt(-1) != nil || (*Result)(nil).BoardAt(0) != nil {
		t.Error("BoardAt out of range should be nil")
	}
}

// Replaying a game allocates what its Result holds (the Result, its two
// slices, its start and final boards and one text holding every ply's
// SAN) and nothing else, however long the game: the buffer the moves of
// each position are generated into outlives the game, shared across
// replays rather than made and dropped per game, and the standard
// starting position is copied, not parsed.
func TestGameAllocatesOnlyItsResult(t *testing.T) {
	for _, moves := range []string{
		"1. e4 e5 2. Nf3 Nc6 *",
		"1. e4 e5 2. Nf3 Nc6 3. Bb5 a6 4. Ba4 Nf6 5. O-O Be7 6. Re1 b5 7. Bb3 d6 8. c3 O-O 9. h3 Nb8 10. d4 Nbd7 *",
	} {
		g := parseOne(t, moves+"\n")
		got := testing.AllocsPerRun(100, func() {
			if _, err := Game(g, Options{}); err != nil {
				t.Fatal(err)
			}
		})
		if want := 6.0; got > want {
			t.Errorf("Game allocated %v objects for %d plies, want at most %v", got, len(g.Moves), want)
		}
	}
}

// Game may be called from several goroutines at once (pipeline.Process
// is); concurrent replays must agree with sequential ones.
func TestGameConcurrent(t *testing.T) {
	games := loadBenchGames(t)
	want := make([]*Result, len(games))
	for i, g := range games {
		r, err := Game(g, Options{})
		if err != nil {
			t.Fatal(err)
		}
		want[i] = r
	}
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i, g := range games {
				r, err := Game(g, Options{})
				if err != nil {
					t.Error(err)
					return
				}
				if !sameReplay(r, want[i]) {
					t.Errorf("game %d: concurrent replay differs", i+1)
					return
				}
			}
		}()
	}
	wg.Wait()
}

// sameReplay reports whether a and b replayed the same moves to the same
// positions, variations included.
func sameReplay(a, b *Result) bool {
	if len(a.Moves) != len(b.Moves) || len(a.Positions) != len(b.Positions) {
		return false
	}
	for i := range a.Moves {
		if a.Moves[i] != b.Moves[i] || a.Positions[i+1] != b.Positions[i+1] {
			return false
		}
		av, bv := a.Variations(i), b.Variations(i)
		if len(av) != len(bv) {
			return false
		}
		for vi := range av {
			if (av[vi] == nil) != (bv[vi] == nil) || (av[vi] != nil && !sameReplay(av[vi], bv[vi])) {
				return false
			}
		}
	}
	return true
}

// TestWalkBoards pins the cursor over a line's boards for a consumer that
// needs the board at every ply: Board is the board of the current
// position, the start at first, and each Next applies the next typed
// move and returns the board reached, agreeing with BoardAt, until the
// moves run out, when Next returns nil and Board stays at the last
// position. A walk that does not escape allocates nothing, where a
// BoardAt per ply copies and replays the line each time. A nil or
// empty Result, and a zero BoardWalk, walk nothing.
func TestWalkBoards(t *testing.T) {
	g := parseOne(t, "[FEN \"rnbqkbnr/pppp1ppp/8/4p3/3PP3/8/PPP2PPP/RNBQKBNR b KQkq d3 0 2\"]\n[SetUp \"1\"]\n\n2... exd4 3. c4 dxc3 4. Nxc3 *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	w := r.WalkBoards()
	for i := range r.Positions {
		b := w.Board()
		if b == nil || b.FEN() != r.BoardAt(i).FEN() {
			t.Fatalf("position %d: Board = %v, want %s", i, b, r.BoardAt(i).FEN())
		}
		next := w.Next()
		if i+1 < len(r.Positions) {
			if next == nil || next.FEN() != r.BoardAt(i+1).FEN() {
				t.Fatalf("position %d: Next = %v, want %s", i, next, r.BoardAt(i+1).FEN())
			}
		} else if next != nil {
			t.Errorf("Next past the last position = %s, want nil", next.FEN())
		}
	}
	if b := w.Board(); b == nil || b.FEN() != r.FinalBoard().FEN() {
		t.Errorf("Board after the walk = %v, want the final board", b)
	}
	if r.StartBoard().FEN() != "rnbqkbnr/pppp1ppp/8/4p3/3PP3/8/PPP2PPP/RNBQKBNR b KQkq d3 0 2" {
		t.Error("the walk mutated the Result's own start board")
	}

	if got := testing.AllocsPerRun(20, func() {
		w := r.WalkBoards()
		for b := w.Board(); b != nil; b = w.Next() {
		}
	}); got != 0 { // the walk's board copy stays on the stack with the walk
		t.Errorf("a walk allocated %v times, want 0", got)
	}

	var zero BoardWalk
	if zero.Board() != nil || zero.Next() != nil || zero.Board() != nil {
		t.Error("a zero BoardWalk should have no boards")
	}
	for _, r := range []*Result{nil, {}} {
		w := r.WalkBoards()
		if w.Board() != nil || w.Next() != nil {
			t.Errorf("WalkBoards of %v should have no boards", r)
		}
	}
}
