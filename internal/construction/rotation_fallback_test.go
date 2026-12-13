package construction

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/community"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// TestCommunityAllowedFacingsAutoFallback covers the three answers of CP-CON-5's
// rotations key: an authored mask is obeyed, a present-but-empty key pins the
// structure south, and an absent key lets the engine decide from geometry.
func TestCommunityAllowedFacingsAutoFallback(t *testing.T) {
	service := &Service{Rules: CommunityRules{}, Community: community.Features{StructureRotation: true}}
	all := content.FacingSouth | content.FacingEast | content.FacingNorth | content.FacingWest
	for _, tc := range []struct {
		name string
		def  content.UnitDef
		want content.FacingMask
	}{
		{
			name: "no key turns a factory yard",
			def:  content.UnitDef{UnitName: "lab", BMCode: 0, FootprintX: 2, FootprintZ: 3, YardMap: "cooooo", Builder: true},
			want: all,
		},
		{
			// The build menu no longer offers one button per facing, so a plain
			// building has to turn here or its turned art is unreachable.
			name: "no key turns a plain building too",
			def:  content.UnitDef{UnitName: "solar", BMCode: 0, FootprintX: 1, FootprintZ: 1, YardMap: "o"},
			want: all,
		},
		{
			name: "authored mask is obeyed",
			def: content.UnitDef{
				UnitName: "kbotlab", BMCode: 0, FootprintX: 2, FootprintZ: 3, YardMap: "cooooo",
				Rotations:         content.FacingSouth | content.FacingEast | content.FacingNorth | content.FacingWest,
				RotationsAuthored: true,
			},
			want: all,
		},
		{
			name: "south-only mask pins the structure",
			def: content.UnitDef{
				UnitName: "pinned", BMCode: 0, FootprintX: 2, FootprintZ: 3, YardMap: "cooooo",
				Rotations: content.FacingSouth, RotationsAuthored: true,
			},
			want: content.FacingSouth,
		},
		{
			// The retail CORE vehicle plant: 7x7 with two rows of water/slope
			// cells, which is the definition a terrain-bound exclusion used to
			// pin south.
			name: "CORVP turns despite its water cells",
			def: content.UnitDef{
				UnitName: "CORVP", BMCode: 0, FootprintX: 7, FootprintZ: 7, Builder: true,
				YardMap: "yyoooyy yyoooyy ooooooo oocccoo oocccoo oocccoo oocccoo",
			},
			want: all,
		},
		{
			name: "a water yard still turns",
			def:  content.UnitDef{UnitName: "shipyard", BMCode: 0, FootprintX: 4, FootprintZ: 4, YardMap: "wwwwyyyywwwwyyyycccco", Builder: true},
			want: all,
		},
		{
			name: "a geothermal yard still turns",
			def:  content.UnitDef{UnitName: "geo", BMCode: 0, FootprintX: 3, FootprintZ: 3, YardMap: "ooooGooooo", Builder: true},
			want: all,
		},
		{
			name: "footprint beyond the authored bound stays south",
			def:  content.UnitDef{UnitName: "huge", BMCode: 0, FootprintX: 33, FootprintZ: 2, YardMap: "oo", Builder: true},
			want: content.FacingSouth,
		},
		{
			name: "mobile definitions never turn",
			def:  content.UnitDef{UnitName: "tank", BMCode: 1, FootprintX: 2, FootprintZ: 2},
			want: content.FacingSouth,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			def := tc.def
			if got := service.AllowedFacings(&def); got != tc.want {
				t.Fatalf("AllowedFacings = %04b, want %04b", got, tc.want)
			}
		})
	}
}

// TestCommunityAllowedFacingsFallbackTurnsTheFootprint proves the fallback is
// usable end to end: the geometry, not just the mask, follows the facing.
func TestCommunityAllowedFacingsFallbackTurnsTheFootprint(t *testing.T) {
	service := &Service{Rules: CommunityRules{}, Community: community.Features{StructureRotation: true}}
	def := content.UnitDef{UnitName: "lab", BMCode: 0, FootprintX: 2, FootprintZ: 3, YardMap: "cooooo", Builder: true}
	for _, facing := range []units.StructureFacing{units.FacingEast, units.FacingNorth, units.FacingWest} {
		geometry, err := service.StructureGeometry(&def, facing)
		if err != nil {
			t.Fatal(err)
		}
		if geometry.Facing != facing {
			t.Fatalf("facing=%d, want %d", geometry.Facing, facing)
		}
		wantX, wantZ := int32(2), int32(3)
		if facing&1 != 0 { // east and west transpose the extents
			wantX, wantZ = 3, 2
		}
		if geometry.FootprintX != wantX || geometry.FootprintZ != wantZ {
			t.Fatalf("footprint=%dx%d, want %dx%d", geometry.FootprintX, geometry.FootprintZ, wantX, wantZ)
		}
		if cells, _, _, ok := geometry.ExitCorridor(); !ok || len(cells) == 0 {
			t.Fatalf("facing %d lost its exit corridor", facing)
		}
	}
}

// TestCommunityAllowedFacingsStrictIgnoresTheFallback keeps retail 3.1 pinned
// to south whatever the definition asks for.
func TestCommunityAllowedFacingsStrictIgnoresTheFallback(t *testing.T) {
	service := &Service{Rules: StrictRules{}, Community: community.Features{StructureRotation: true}}
	def := content.UnitDef{UnitName: "lab", BMCode: 0, FootprintX: 2, FootprintZ: 3, YardMap: "cooooo", Builder: true}
	if got := service.AllowedFacings(&def); got != content.FacingSouth {
		t.Fatalf("AllowedFacings = %04b, want south", got)
	}
}

// TestCommunityAllowedFacingsAirPlantTurnsToo pins the answer for a plant whose
// whole output leaves vertically. It used to be excluded because turning it
// moved no mouth, but the player can still want the pad pointing elsewhere, and
// the build menu no longer carries those separate facing buttons.
func TestCommunityAllowedFacingsAirPlantTurnsToo(t *testing.T) {
	catalog := &content.Catalog{
		Units: map[string]*content.UnitDef{
			content.CanonicalKey("CORA"):     {UnitName: "CORA", BMCode: 1, MobilityDomain: content.MobilityAircraft},
			content.CanonicalKey("CORTRUCK"): {UnitName: "CORTRUCK", BMCode: 1, MobilityDomain: content.MobilityGround},
		},
		BuildMenus: map[string]*content.BuildMenuPage{
			content.CanonicalKey("CORAP"): {Buttons: []string{"CORA"}},
			content.CanonicalKey("CORVP"): {Buttons: []string{"CORTRUCK", "CORA"}},
		},
	}
	service := &Service{
		Rules:     CommunityRules{},
		Community: community.Features{StructureRotation: true},
		Catalog:   catalog,
	}
	all := content.FacingSouth | content.FacingEast | content.FacingNorth | content.FacingWest

	air := content.UnitDef{UnitName: "CORAP", BMCode: 0, FootprintX: 7, FootprintZ: 6, Builder: true,
		YardMap: "ooooooo ooooooo occccco occccco occccco occccco"}
	if got := service.AllowedFacings(&air); got != all {
		t.Fatalf("air plant AllowedFacings = %04b, want %04b", got, all)
	}

	ground := content.UnitDef{UnitName: "CORVP", BMCode: 0, FootprintX: 7, FootprintZ: 7, Builder: true,
		YardMap: "yyoooyy yyoooyy ooooooo oocccoo oocccoo oocccoo oocccoo"}
	if got := service.AllowedFacings(&ground); got != all {
		t.Fatalf("mixed plant AllowedFacings = %04b, want %04b", got, all)
	}
}

// exitBaseX/exitBaseZ place the fixture plant away from the map origin so a
// unit mix-up between cells and world units cannot pass unnoticed: the plant
// corner must be rebuilt through CellToWorld, exactly as a live plant is.
const (
	exitBaseX int32 = 40
	exitBaseZ int32 = 30
)

// TestExitAnchorLandsOnTheReleasedCorridor covers the move a turned plant makes
// on its exit point. The corridor, not the bounding box, is the surface a product
// leaves through, and it is not centred on the footprint: the vehicle plant's
// mouth is rows 3..6 of a 7x7 square, so a tank snapped to the plant centre
// covers a column the turned yard still holds while shut. Every facing must put
// the whole product on cells the shut yard releases, or the gate rejects it and
// the plant waits in its silent retry — armed, powered, never spraying.
func TestExitAnchorLandsOnTheReleasedCorridor(t *testing.T) {
	service := &Service{Rules: CommunityRules{}, Community: community.Features{StructureRotation: true}}
	tank := &content.UnitDef{UnitName: "tank", FootprintX: 3, FootprintZ: 3}
	kbot := &content.UnitDef{UnitName: "kbot", FootprintX: 2, FootprintZ: 2}
	ship := &content.UnitDef{UnitName: "ship", FootprintX: 3, FootprintZ: 3}

	for _, tc := range []struct {
		name    string
		def     *content.UnitDef
		product *content.UnitDef
	}{
		{
			name: "vehicle plant",
			def: &content.UnitDef{UnitName: "CORVP", BMCode: 0, FootprintX: 7, FootprintZ: 7, Builder: true,
				YardMap: "yyoooyy yyoooyy ooooooo oocccoo oocccoo oocccoo oocccoo"},
			product: tank,
		},
		{
			name: "kbot lab",
			def: &content.UnitDef{UnitName: "CORLAB", BMCode: 0, FootprintX: 6, FootprintZ: 6, Builder: true,
				YardMap: "ooccoo occcco occcco occcco occcco occcco"},
			product: kbot,
		},
		{
			name: "shipyard",
			def: &content.UnitDef{UnitName: "CORSY", BMCode: 0, FootprintX: 8, FootprintZ: 8, Builder: true,
				YardMap: "wCCCCCCw CCCCCCCC CCCCCCCC CCCCCCCC CCCCCCCC CCCCCCCC CCCCCCCC wCCCCCCw"},
			product: ship,
		},
	} {
		for _, facing := range []units.StructureFacing{units.FacingEast, units.FacingNorth, units.FacingWest} {
			t.Run(fmt.Sprintf("%s facing %d", tc.name, facing), func(t *testing.T) {
				plant, err := service.structureGeometryApplied(tc.def, facing)
				if err != nil {
					t.Fatalf("geometry: %v", err)
				}
				x, z, ok := exitAnchor(plant, tc.product)
				if !ok {
					t.Fatal("turned plant reported no exit anchor")
				}
				extent, err := world.NewFootprintExtent(tc.product.FootprintX, tc.product.FootprintZ)
				if err != nil {
					t.Fatalf("extent: %v", err)
				}
				position := world.NewModelWorldPosition(
					world.CellToWorld(exitBaseX)+numeric.Fixed(int64(x*float64(world.CellSize()))), 0,
					world.CellToWorld(exitBaseZ)+numeric.Fixed(int64(z*float64(world.CellSize()))))
				placement, err := world.SnapFactoryPlacement(position, extent)
				if err != nil {
					t.Fatalf("snap: %v", err)
				}
				rect := placement.Rect()
				relX, relZ := rect.MinX()-exitBaseX, rect.MinZ()-exitBaseZ
				if relX < 0 || relZ < 0 || relX+tc.product.FootprintX > plant.FootprintX || relZ+tc.product.FootprintZ > plant.FootprintZ {
					t.Fatalf("product %dx%d at %d,%d..%d,%d leaves the %dx%d footprint",
						tc.product.FootprintX, tc.product.FootprintZ,
						rect.MinX(), rect.MinZ(), rect.MaxX(), rect.MaxZ(), plant.FootprintX, plant.FootprintZ)
				}
				for cz := relZ; cz < relZ+tc.product.FootprintZ; cz++ {
					for cx := relX; cx < relX+tc.product.FootprintX; cx++ {
						cell := plant.Yard[int(cz)*int(plant.FootprintX)+int(cx)]
						if !cell.Selects(false) || cell.Selects(true) {
							t.Fatalf("product cell %d,%d is held while the yard is shut", cx, cz)
						}
					}
				}
			})
		}
	}
}

// TestExitAnchorStandsAnOversizedProductOutside covers the plant whose corridor
// is narrower than its product: nothing inside the mouth can hold it, so it is
// stood immediately outside the edge the plant faces rather than on a cell the
// shut yard holds.
func TestExitAnchorStandsAnOversizedProductOutside(t *testing.T) {
	service := &Service{Rules: CommunityRules{}, Community: community.Features{StructureRotation: true}}
	def := &content.UnitDef{UnitName: "narrow", BMCode: 0, FootprintX: 4, FootprintZ: 4, Builder: true,
		YardMap: "cwww cwww cwww cwww"}
	product := &content.UnitDef{UnitName: "wide", FootprintX: 3, FootprintZ: 3}
	plant, err := service.structureGeometryApplied(def, units.FacingEast)
	if err != nil {
		t.Fatalf("geometry: %v", err)
	}
	x, z, ok := exitAnchor(plant, product)
	if !ok {
		t.Fatal("narrow plant reported no exit anchor")
	}
	extent, err := world.NewFootprintExtent(product.FootprintX, product.FootprintZ)
	if err != nil {
		t.Fatalf("extent: %v", err)
	}
	position := world.NewModelWorldPosition(
		world.CellToWorld(exitBaseX)+numeric.Fixed(int64(x*float64(world.CellSize()))), 0,
		world.CellToWorld(exitBaseZ)+numeric.Fixed(int64(z*float64(world.CellSize()))))
	placement, err := world.SnapFactoryPlacement(position, extent)
	if err != nil {
		t.Fatalf("snap: %v", err)
	}
	if rect := placement.Rect(); rect.MinX()-exitBaseX < plant.FootprintX {
		t.Fatalf("oversized product stands at column %d, want wholly outside the %d-cell footprint",
			rect.MinX()-exitBaseX, plant.FootprintX)
	}
}

// TestTurnedPlantAdmitsItsProduct walks the vehicle plant through the sequence
// that stalled in the field: the plant is built facing east, its yard is open,
// and the product stands at the exit point the engine computes. Before the
// corridor anchor a tank snapped to the plant centre covered a column the shut
// yard holds, so the gate rejected every product and the plant waited armed but
// never spraying.
func TestTurnedPlantAdmitsItsProduct(t *testing.T) {
	terrain := completedOccupancyTerrain(40, 40)
	plantDef := &content.UnitDef{UnitName: "CORVP", BMCode: 0, FootprintX: 7, FootprintZ: 7, Builder: true,
		YardMap: "yyoooyy yyoooyy ooooooo oocccoo oocccoo oocccoo oocccoo"}
	tankDef := &content.UnitDef{UnitName: "tank", BMCode: 1, FootprintX: 3, FootprintZ: 3, MovementClass: "TANKDS"}
	catalog := &content.Catalog{
		Units:    map[string]*content.UnitDef{content.CanonicalKey("CORVP"): plantDef, content.CanonicalKey("tank"): tankDef},
		Movement: map[string]*content.MovementClass{content.CanonicalKey("TANKDS"): {MaxSlope: 20, MaxWaterDepth: 0, MinWaterDepth: -10000}},
	}
	svc := NewService(terrain, catalog, nil, nil)
	svc.Rules = CommunityRules{}
	svc.Community = community.Features{StructureRotation: true}
	plant := &units.Unit{
		Handle: pool.Handle(9), Def: plantDef, Alive: true,
		X: world.CellToWorld(10), Z: world.CellToWorld(10),
		StructureFacing: units.FacingEast,
		FootprintSizeX:  7, FootprintSizeZ: 7,
	}
	if err := svc.RegisterBuildingPlacement(plant); err != nil {
		t.Fatalf("register: %v", err)
	}
	if !svc.YardOpenTransactionAt(plant, true, 1) {
		t.Fatal("turned plant refused to open its yard")
	}
	geometry, err := svc.structureGeometryApplied(plantDef, units.FacingEast)
	if err != nil {
		t.Fatalf("geometry: %v", err)
	}
	extent, err := world.NewFootprintExtent(tankDef.FootprintX, tankDef.FootprintZ)
	if err != nil {
		t.Fatalf("extent: %v", err)
	}
	position := svc.turnedExitPosition(plant, geometry, tankDef,
		world.NewModelWorldPosition(plant.X, 0, plant.Z))
	placement, err := world.SnapFactoryPlacement(position, extent)
	if err != nil {
		t.Fatalf("snap: %v", err)
	}
	yard := make([]world.YardCell, tankDef.FootprintX*tankDef.FootprintZ)
	for i := range yard {
		yard[i] = 0x06
	}
	if _, err := svc.validatePlacement(0, placement.Rect(), tankDef, yard, false); err != nil {
		t.Fatalf("turned plant cannot admit its product at %d,%d..%d,%d: %v",
			placement.Rect().MinX(), placement.Rect().MinZ(),
			placement.Rect().MaxX(), placement.Rect().MaxZ(), err)
	}
}

// TestTurnedFactoryProducesThroughItsMouth drives a completed vehicle plant
// turned east through the whole production state: rebuilt yard, opened doors,
// QueryBuildInfo exit point, snapped footprint, placement gate and allocation.
// It is the field case the exit-anchor work exists for, so it fails the moment
// any half of that chain assumes south.
func TestTurnedFactoryProducesThroughItsMouth(t *testing.T) {
	lab := newFactoryDef("turnlab", 7, 7, 300)
	lab.YardMap = "yyoooyy yyoooyy ooooooo oocccoo oocccoo oocccoo oocccoo"
	mob := exitMobileDef("turnmob", 3, 3)
	cat := exitCatalog(lab, mob)
	cat.Movement["exitmove"].MinWaterDepth = -10000
	terrain := exitTerrain(24, 24)
	svc, w := exitService(t, terrain, cat)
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
	labU.StructureFacing = units.FacingEast
	labU.Move.Heading = units.HeadingWithFacing(32768, units.FacingEast)
	labU.FootprintSizeX, labU.FootprintSizeZ = 7, 7
	if err := svc.RegisterBuildingPlacement(labU); err != nil {
		t.Fatalf("register turned plant: %v", err)
	}
	bindConstructionFixture(labU, trivialModel(1, nil), true)
	if !svc.YardOpenTransactionAt(labU, true, 1) {
		t.Fatal("turned plant refused to open its yard")
	}
	if err := QueueFactoryBuild(labU, "turnmob", 1, cat); err != nil {
		t.Fatalf("queue: %v", err)
	}
	stepUntil(t, svc, cat, labU, 8000, "turnmob")
}

// TestTurnedExitBlockedNamesItsReasonOnceEveryFifteen keeps the silent retry
// contract for south plants and gives a turned plant one diagnostic line per
// fifteen consecutive rejections, carrying the gate's own reason.
func TestTurnedExitBlockedNamesItsReasonOnceEveryFifteen(t *testing.T) {
	svc := &Service{}
	var lines []string
	svc.StatusText = func(text string) { lines = append(lines, text) }
	def := &content.UnitDef{UnitName: "CORVP"}
	rect := completedOccupancyRect(t, 4, 4, 7, 7)
	reason := errors.New("world: cell 10,9 water depth exceeds 12")
	east := &units.Unit{Handle: pool.Handle(5), StructureFacing: units.FacingEast}
	south := &units.Unit{Handle: pool.Handle(6), StructureFacing: units.FacingSouth}

	for i := 0; i < 14; i++ {
		svc.reportTurnedExitBlocked(east, def, rect, reason)
	}
	if len(lines) != 0 {
		t.Fatalf("reported before the fifteenth rejection: %v", lines)
	}
	svc.reportTurnedExitBlocked(east, def, rect, reason)
	if len(lines) != 1 {
		t.Fatalf("lines=%v, want one diagnostic", lines)
	}
	if !strings.Contains(lines[0], "CORVP") || !strings.Contains(lines[0], "water depth") {
		t.Fatalf("diagnostic %q lacks the product or the gate reason", lines[0])
	}
	svc.reportTurnedExitBlocked(south, def, rect, reason)
	if len(lines) != 1 {
		t.Fatalf("south plant spoke: %v", lines)
	}
}
