package movement

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// TestRouteDropSiteJudgesTheGround pins the terrain half of the release site:
// a piece is set down on ground its own class can stand on, not merely inside
// the map. A query that skips the terrain aggregates accepts a cell under the
// sea line exactly as it accepts dry sand, and the route then lays a tracked
// piece down in open water.
func TestRouteDropSiteJudgesTheGround(t *testing.T) {
	ter := syntheticFlat(32, 32)
	grid := NewOccupancyGrid()
	// A tracked piece: no water depth, no floating.
	fallback := Profile{FootPrintX: 1, FootPrintZ: 1, MaxWaterDepth: 0, MinWaterDepth: -10000, MaxSlope: 50, BadSlope: 25, MaxWaterSlope: 255, BadWaterSlope: 127}
	sys := NewSystem(ter, fallback, grid)
	mc := &content.MovementClass{FootprintX: 1, FootprintZ: 1, MaxWaterDepth: 0, MinWaterDepth: -10000, MaxSlope: 50, BadSlope: 25, MaxWaterSlope: 255, BadWaterSlope: 127}
	sys.SetClasses(map[string]*content.MovementClass{content.CanonicalKey("kbot2x2"): mc})
	w := newMovementFixtureWorld(200)
	cargoDef := defForCargo("armflea", 1)
	cargoDef.Waterline = 0
	cx, cz := world.CellToWorld(5), world.CellToWorld(5)
	ch, err := w.Create(cargoDef, 0, cx, ter.HeightAt(cx, cz), cz)
	if err != nil {
		t.Fatal(err)
	}
	sys.EnsureUnit(w.Unit(ch))
	if err := sys.ValidateRouteDropSite(w, ch, world.CellToWorld(6), world.CellToWorld(6), ter); err != nil {
		t.Fatalf("dry cell refused: %v", err)
	}
	// Sink everything from x=16 east: open water five units below the sea line.
	for z := int32(0); z < 32; z++ {
		for x := int32(16); x < 32; x++ {
			c := &ter.Plot[z*32+x]
			c.SetHeight(0)
			c.SetMinHeight(0)
			c.SetMaxHeight(0)
		}
	}
	if err := sys.ValidateRouteDropSite(w, ch, world.CellToWorld(20), world.CellToWorld(6), ter); err == nil {
		t.Fatal("wet cell accepted: the drop site is judged for bounds and occupancy only")
	}
}
