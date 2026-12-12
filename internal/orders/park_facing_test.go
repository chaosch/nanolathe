package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// TestParkGoalRectFollowsThePlantFacing locks the quarter turn on the parking
// apron: the authored rectangle is 8s wide and 6s deep, and a plant the player
// turned to its side reads those back swapped, so the border a product walks to
// lies on the side the plant faces.
func TestParkGoalRectFollowsThePlantFacing(t *testing.T) {
	id := Lookup("Park")
	if id == 0 {
		t.Fatal("no Park descriptor")
	}
	const s = int32(2)
	for _, tc := range []struct {
		name   string
		facing units.StructureFacing
		wantW  int32
		wantD  int32
	}{
		{name: "south keeps the authored apron", facing: units.FacingSouth, wantW: 16, wantD: 12},
		{name: "east stands it on its side", facing: units.FacingEast, wantW: 12, wantD: 16},
		{name: "north keeps the width", facing: units.FacingNorth, wantW: 16, wantD: 12},
		{name: "west stands it on its side", facing: units.FacingWest, wantW: 12, wantD: 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := &Node{ID: id, Param1: 10, Param2: 20, Param3: uint32(s), BuildFacing: tc.facing}
			minX, minZ, maxX, maxZ, ok := ParkGoalRect(n)
			if !ok {
				t.Fatal("ParkGoalRect refused a live Park record")
			}
			if got := maxX - minX + 1; got != tc.wantW {
				t.Fatalf("width = %d, want %d", got, tc.wantW)
			}
			if got := maxZ - minZ + 1; got != tc.wantD {
				t.Fatalf("depth = %d, want %d", got, tc.wantD)
			}
		})
	}
}
