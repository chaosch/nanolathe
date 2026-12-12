package construction

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/community"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// TestRestoreDerivesTheTurnedFacingFromTheHeading covers what a load hands back
// to a turned plant. The facing is derived creation geometry: a save carries the
// heading, and the zero facing left the plant's yard south while its heading,
// its pieces and its products still pointed east, so every product was released
// onto cells that shut yard holds and stayed inside forever.
func TestRestoreDerivesTheTurnedFacingFromTheHeading(t *testing.T) {
	def := &content.UnitDef{UnitName: "CORVP", BMCode: 0, FootprintX: 7, FootprintZ: 7, Builder: true,
		YardMap: "yyoooyy yyoooyy ooooooo oocccoo oocccoo oocccoo oocccoo"}
	for _, facing := range []units.StructureFacing{units.FacingEast, units.FacingNorth, units.FacingWest} {
		service := NewService(completedOccupancyTerrain(24, 24), nil, nil, nil)
		service.Rules = CommunityRules{}
		service.Community = community.Features{StructureRotation: true}

		// A live plant: the allocator's base heading plus the quarter turn.
		heading := units.HeadingWithFacing(32768, facing)
		u := &units.Unit{
			Handle: pool.Handle(11 + facing), Def: def, Alive: true, YardOpen: true,
			X: world.CellToWorld(exitBaseX), Z: world.CellToWorld(exitBaseZ),
			FootprintSizeX: 7, FootprintSizeZ: 7,
		}
		u.Move.Heading = heading
		// A save keeps the committed footprint-origin pair, not a centre.
		u.CachedOccupancyX = int16(exitBaseX)
		u.CachedOccupancyZ = int16(exitBaseZ)

		// The saved facing word never reached the reader; the heading did.
		u.StructureFacing = units.FacingSouth

		if err := service.RestoreBuildingPlacement(u); err != nil {
			t.Fatalf("facing %d: restore: %v", facing, err)
		}
		if u.StructureFacing != facing {
			t.Fatalf("restored facing = %d, want %d", u.StructureFacing, facing)
		}

		// The reconstructed yard must be the turned one, not the south fallback.
		geometry, err := service.StructureGeometryForUnit(u)
		if err != nil {
			t.Fatal(err)
		}
		cells, centreX, centreZ, ok := geometry.ExitCorridor()
		if !ok || len(cells) == 0 {
			t.Fatalf("facing %d: restored plant lost its exit corridor", facing)
		}
		// South keeps its corridor in the south half (centreZ > 0, centreX ~ 0);
		// each quarter turn must swing that band round to its own mouth.
		switch facing {
		case units.FacingEast:
			if centreX < 1 {
				t.Fatalf("east corridor centreX = %.2f, want the band on the east side", centreX)
			}
		case units.FacingWest:
			if centreX > -1 {
				t.Fatalf("west corridor centreX = %.2f, want the band on the west side", centreX)
			}
		case units.FacingNorth:
			if centreZ > -1 {
				t.Fatalf("north corridor centreZ = %.2f, want the band on the north side", centreZ)
			}
		}
	}
}

// TestRestoreKeepsASouthPlantSouth guards the other direction: a plant that was
// never turned must not be swung by rounding its allocator heading.
func TestRestoreKeepsASouthPlantSouth(t *testing.T) {
	for _, angle := range []int32{0, 1024, 2048} {
		def := &content.UnitDef{UnitName: "CORVP", BMCode: 0, FootprintX: 7, FootprintZ: 7, Builder: true,
			YardMap: "yyoooyy yyoooyy ooooooo oocccoo oocccoo oocccoo oocccoo"}
		def.BuildAngle = angle
		service := NewService(completedOccupancyTerrain(24, 24), nil, nil, nil)
		service.Rules = CommunityRules{}
		service.Community = community.Features{StructureRotation: true}

		u := &units.Unit{
			Handle: pool.Handle(3), Def: def, Alive: true,
			X: world.CellToWorld(exitBaseX), Z: world.CellToWorld(exitBaseZ),
			FootprintSizeX: 7, FootprintSizeZ: 7,
		}
		u.Move.Heading = 32768
		u.CachedOccupancyX = int16(exitBaseX)
		u.CachedOccupancyZ = int16(exitBaseZ)
		if err := service.RestoreBuildingPlacement(u); err != nil {
			t.Fatal(err)
		}
		if u.StructureFacing != units.FacingSouth {
			t.Fatalf("buildangle %d: restored facing = %d, want south", angle, u.StructureFacing)
		}
	}
}

// TestRestoredTurnedFactoryProducesThroughItsMouth is the load-time twin of
// TestTurnedFactoryProducesThroughItsMouth: the plant is handed back the way a
// save hands it back, with the facing word cleared and only the heading kept,
// and it must still rebuild its east yard, admit its product and set it down on
// cells the opened mouth releases.
func TestRestoredTurnedFactoryProducesThroughItsMouth(t *testing.T) {
	lab := newFactoryDef("turnlab", 7, 7, 300)
	lab.YardMap = "yyoooyy yyoooyy ooooooo oocccoo oocccoo oocccoo oocccoo"
	mob := exitMobileDef("turnmob", 3, 3)
	cat := exitCatalog(lab, mob)
	cat.Movement["exitmove"].MinWaterDepth = -10000
	terrain := exitTerrain(24, 24)
	svc, w := exitService(t, terrain, cat)
	svc.Rules = CommunityRules{}
	svc.Community = community.Features{StructureRotation: true}
	for i := range svc.Economy.Players {
		svc.Economy.Players[i].Stock[0] = 1e9
		svc.Economy.Players[i].Stock[1] = 1e9
		svc.Economy.Players[i].Capacity[0] = 2e9
		svc.Economy.Players[i].Capacity[1] = 2e9
	}
	h, err := w.Create(lab, 0, world.CellToWorld(6), 0, world.CellToWorld(6))
	if err != nil {
		t.Fatalf("create plant: %v", err)
	}
	labU := w.Unit(h)
	labU.Move.Heading = units.HeadingWithFacing(32768, units.FacingEast)
	labU.FootprintSizeX, labU.FootprintSizeZ = 7, 7
	labU.CachedOccupancyX, labU.CachedOccupancyZ = 6, 6
	labU.YardOpen = true
	// A save carries the heading; the facing word comes back derived.
	labU.StructureFacing = units.FacingSouth
	if err := svc.RestoreBuildingPlacement(labU); err != nil {
		t.Fatalf("restore plant: %v", err)
	}
	if labU.StructureFacing != units.FacingEast {
		t.Fatalf("restored facing = %d, want east", labU.StructureFacing)
	}
	bindConstructionFixture(labU, trivialModel(1, nil), true)
	if !svc.YardOpenTransactionAt(labU, true, 1) {
		t.Fatal("restored turned plant refused to open its yard")
	}
	if err := QueueFactoryBuild(labU, "turnmob", 1, cat); err != nil {
		t.Fatalf("queue: %v", err)
	}
	stepUntil(t, svc, cat, labU, 8000, "turnmob")
}
