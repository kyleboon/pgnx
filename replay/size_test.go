package replay

import (
	"testing"
	"unsafe"
)

// A Result's two slices are a replay's whole per-game allocation
// (TestGameAllocatesOnlyItsResult), so the element sizes bound the
// pipeline's allocation per ply: 32 bytes for a MoveInfo and 32 for a
// Position (pgnx-perf.10). A field widened here is a regression.
func TestResultElementsPackInto32Bytes(t *testing.T) {
	if got := unsafe.Sizeof(MoveInfo{}); got > 32 {
		t.Errorf("Sizeof(MoveInfo) = %d, want at most 32", got)
	}
	if got := unsafe.Sizeof(Position{}); got > 32 {
		t.Errorf("Sizeof(Position) = %d, want at most 32", got)
	}
}

// Position's clocks are narrower than the board's; a FEN game whose
// clocks are well beyond any real game still carries them through the
// replay unchanged.
func TestPositionCarriesLargeClocks(t *testing.T) {
	g := parseOne(t, "[FEN \"8/8/8/8/8/8/k7/4K2R b K - 99 100000\"]\n\n100000... Kb2 *\n")
	r, err := Game(g, Options{})
	if err != nil {
		t.Fatal(err)
	}
	p := r.Positions[1]
	if p.HalfmoveClock != 100 || p.FullmoveNumber != 100001 {
		t.Errorf("clocks after Kb2 = %d %d, want 100 100001", p.HalfmoveClock, p.FullmoveNumber)
	}
	if got := r.FinalBoard().FEN(); got != "8/8/8/8/8/8/1k6/4K2R w K - 100 100001" {
		t.Errorf("final FEN = %s", got)
	}
}
