package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// A lane is drawn in one ink when it stays on ground a wheel can take and in
// another when it does not, so the reading has to be about the ground under the
// run and nothing else.
func TestNumberedLaneDryTellsWaterFromBeach(t *testing.T) {
	ter := &world.Terrain{CellW: 16, CellH: 16, Plot: make([]world.PlotCell, 256)}
	for i := range ter.Plot {
		ter.Plot[i].SetHeight(100)
	}
	s := &Session{World: ter}
	ax, az := world.CellToWorld(1), world.CellToWorld(8)
	bx, bz := world.CellToWorld(14), world.CellToWorld(8)
	if !s.laneOnLand(ax, az, bx, bz) {
		t.Fatal("a run across flat land read as not on land")
	}
	for cz := int32(0); cz < 16; cz++ {
		for cx := int32(7); cx <= 8; cx++ {
			ter.PlotAt(cx, cz).SetHeight(0)
		}
	}
	if s.laneOnLand(ax, az, bx, bz) {
		t.Fatal("a run across open water read as land")
	}
}

// A shelf the run has to climb counts the same as water: the leg is not one a
// wheel takes.
func TestNumberedLaneDryTellsCliffFromBeach(t *testing.T) {
	ter := &world.Terrain{CellW: 16, CellH: 16, Plot: make([]world.PlotCell, 256)}
	for i := range ter.Plot {
		ter.Plot[i].SetHeight(100)
	}
	for cz := int32(0); cz < 16; cz++ {
		for cx := int32(7); cx <= 8; cx++ {
			ter.PlotAt(cx, cz).SetHeight(160)
		}
	}
	s := &Session{World: ter}
	if s.laneOnLand(world.CellToWorld(1), world.CellToWorld(8), world.CellToWorld(14), world.CellToWorld(8)) {
		t.Fatal("a run up a cliff read as land")
	}
}
