package chess

import (
	"testing"
	"unsafe"
)

// A replay stores one Move per ply of every game it processes, so Move's
// XX// packs into 8 bytes (pgnx-perf.10); a wider field here is a regression.
func TestMovePacksIntoSevenBytes(t *testing.T) {
	if got := unsafe.Sizeof(Square{}); got != 2 {
		t.Errorf("Sizeof(Square) = %d, want 2", got)
	}
	if got := unsafe.Sizeof(Move{}); got != 7 {
		t.Errorf("Sizeof(Move) = %d, want 7", got)
	}
}
