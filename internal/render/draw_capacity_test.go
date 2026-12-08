package render

import (
	"testing"
	"unsafe"

	"github.com/nanolathe-gg/nanolathe/internal/model"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TestDrawScratchCapacityChargesCapacity pins the report's accounting: it
// charges cap, not len, because a slot shortened by a smaller subject still owns
// the buffers past its length, and it splits the total into the two arrays that
// dominate a piece slot.
func TestDrawScratchCapacityChargesCapacity(t *testing.T) {
	var s DrawScratch
	s.storage = make([]pieceScratch, 2)
	s.storage[0].world = make([][3]numeric.Fixed, 3, 7)
	s.storage[0].prims = make([]PrimitiveDraw, 2, 5)
	s.storage[1].world = make([][3]numeric.Fixed, 1, 1)
	s.storage[1].rows = make([]int, 4, 4)

	total, world, prims := s.Capacity()
	wantWorld := (7 + 1) * int(unsafe.Sizeof([3]numeric.Fixed{}))
	wantPrims := 5 * int(unsafe.Sizeof(PrimitiveDraw{}))
	wantTotal := wantWorld + wantPrims + 4*8
	if world != wantWorld {
		t.Fatalf("world %d, want %d", world, wantWorld)
	}
	if prims != wantPrims {
		t.Fatalf("prims %d, want %d", prims, wantPrims)
	}
	if total != wantTotal {
		t.Fatalf("total %d, want %d", total, wantTotal)
	}
	if s.PieceSlots() != 2 {
		t.Fatalf("piece slots %d, want 2", s.PieceSlots())
	}
	_ = model.PieceState{}
}
