package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// TestParkApronIsTheSameAboutTheProductForEveryFacing locks the symmetry the
// four directions need. Park's arrival is the apron's border, so the walk a
// product makes is the distance from its own cell to that border; the only way
// a turned plant can park its output as far from itself as a stock one is for
// the apron to sit the same way about the product. East and west used to push
// the rectangle out by an extra 3s, which put its near border 6s away instead
// of 3s: the product stopped a third of the way out, on the mouth, and the next
// one was released onto it.
func TestParkApronIsTheSameAboutTheProductForEveryFacing(t *testing.T) {
	ensureParkHandler()
	const s = int32(2) // land product, MinWaterDepth -10000, so no +3
	for _, facing := range []units.StructureFacing{
		units.FacingSouth, units.FacingEast, units.FacingNorth, units.FacingWest,
	} {
		_, u := parkTestUnit(t, s, -10000, false)
		n := &Node{ID: Lookup("Park"), Deadline: -1, BuildFacing: facing}
		if code := parkHandler(u, n, 0, 100); code != 1 {
			t.Fatalf("facing %d: phase 0 code=%d, want advance", facing, code)
		}
		minX, minZ, maxX, maxZ, ok := ParkGoalRect(n)
		if !ok {
			t.Fatalf("facing %d: no rectangle installed", facing)
		}
		// The product sits at whole cell (10, 20) [04 R-FAC-02 §4].
		width, depth := maxX-minX+1, maxZ-minZ+1
		if gotX := minX + width/2; gotX != 10 {
			t.Fatalf("facing %d: apron centre X = %d, want the product's cell 10", facing, gotX)
		}
		if gotZ := minZ + depth/2; gotZ != 20 {
			t.Fatalf("facing %d: apron centre Z = %d, want the product's cell 20", facing, gotZ)
		}
		// 6s along the facing axis and 8s across it, always.
		if facing&1 != 0 {
			if width != 6*s || depth != 8*s {
				t.Fatalf("facing %d: apron %dx%d, want %dx%d", facing, width, depth, 6*s, 8*s)
			}
		} else if width != 8*s || depth != 6*s {
			t.Fatalf("facing %d: apron %dx%d, want %dx%d", facing, width, depth, 8*s, 6*s)
		}
		// The nearest border — the walk the product actually makes — is 3s on
		// every facing, exactly as the stock south apron gives.
		walk := int32(1 << 30)
		for _, d := range []int32{10 - minX, maxX - 10, 20 - minZ, maxZ - 20} {
			if d < walk {
				walk = d
			}
		}
		if want := 3*s - 1; walk != want {
			t.Fatalf("facing %d: nearest border %d cells, want %d (3s with the inclusive edge)",
				facing, walk, want)
		}
	}
}