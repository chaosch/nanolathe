package construction

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/economy"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// overbuildMexDef is a completed metal extractor of the given footprint. The
// all-`o` yard map is the retail extractor layout, so every covered cell is
// both structure-yarded and ground-occupied once stamped.
func overbuildMexDef(name string, foot int32, extracts float64) *content.UnitDef {
	yard := ""
	for i := int32(0); i < foot*foot; i++ {
		yard += "o"
	}
	return &content.UnitDef{
		UnitName:      name,
		CanonicalKey:  name,
		BMCode:        0,
		FootprintX:    foot,
		FootprintZ:    foot,
		YardMap:       yard,
		ExtractsMetal: extracts,
		// Land placement envelope: the fixture map has no water at all.
		MaxSlope:      255,
		MaxWaterSlope: 255,
		MaxWaterDepth: 10000,
		MinWaterDepth: -10000,
	}
}

// TestModernOverbuildEvictsCoveredExtractor drives the whole Modern overbuild
// through RegisterBuildingPlacement: a completed 3x3 extractor loses its cells
// to a 5x5 extractor of the same player, and the covered unit is released
// without a death. Under Strict the cover is not admitted, so the smaller
// extractor survives and keeps the cells.
func TestModernOverbuildEvictsCoveredExtractor(t *testing.T) {
	small := overbuildMexDef("testmex", 3, 0.001)
	large := overbuildMexDef("testmoho", 5, 0.003)
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	cat.Units[small.CanonicalKey] = small
	cat.Units[large.CanonicalKey] = large
	w := newConstructionFixtureWorld(8, cat)

	terrain := completedOccupancyTerrain(16, 16)
	svc := NewService(terrain, cat, w, nil)
	svc.Rules = &ModernRules{}
	// The player-facing switch gates the Modern geometry, and the mainline
	// table ships it on.
	svc.Community.MexOverbuild = true

	at := numeric.FixedFromInt(96)
	smallH, err := w.Create(small, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covered extractor: %v", err)
	}
	covered := w.Unit(smallH)
	if covered == nil {
		t.Fatal("covered extractor missing after create")
	}
	if err := svc.RegisterBuildingPlacement(covered); err != nil {
		t.Fatalf("register covered extractor: %v", err)
	}
	smallRect, ok := svc.PlacementForProduct(smallH)
	if !ok {
		t.Fatal("covered extractor registered no rectangle")
	}
	if cell := terrain.PlotAt(smallRect.MinX(), smallRect.MinZ()); cell.OccupantA() != int16(smallH) || !cell.StructureYard() {
		t.Fatalf("covered extractor did not stamp its yard: occupant=%d yard=%v",
			cell.OccupantA(), cell.StructureYard())
	}

	largeH, err := w.Create(large, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covering extractor: %v", err)
	}
	covering := w.Unit(largeH)
	if err := svc.RegisterBuildingPlacement(covering); err != nil {
		t.Fatalf("register covering extractor: %v", err)
	}
	if w.Unit(smallH) != nil {
		t.Fatal("covered extractor survived the Modern cover")
	}
	largeRect, ok := svc.PlacementForProduct(largeH)
	if !ok {
		t.Fatal("covering extractor registered no rectangle")
	}
	for z := largeRect.MinZ(); z < largeRect.MaxZ(); z++ {
		for x := largeRect.MinX(); x < largeRect.MaxX(); x++ {
			if got := terrain.PlotAt(x, z).OccupantA(); got != int16(largeH) {
				t.Fatalf("cell %d,%d occupant=%d after cover, want %d", x, z, got, largeH)
			}
		}
	}

	// Strict keeps retail: the covered extractor is not admitted, so nothing
	// is evicted and both keep their own cells.
	svc.Rules = StrictRules{}
	strictSmallH, err := w.Create(small, 1, numeric.FixedFromInt(160), 0, numeric.FixedFromInt(160))
	if err != nil {
		t.Fatalf("create strict covered extractor: %v", err)
	}
	if err := svc.RegisterBuildingPlacement(w.Unit(strictSmallH)); err != nil {
		t.Fatalf("register strict covered extractor: %v", err)
	}
	strictLargeH, err := w.Create(large, 1, numeric.FixedFromInt(160), 0, numeric.FixedFromInt(160))
	if err != nil {
		t.Fatalf("create strict covering extractor: %v", err)
	}
	if err := svc.RegisterBuildingPlacement(w.Unit(strictLargeH)); err != nil {
		t.Fatalf("register strict covering extractor: %v", err)
	}
	if w.Unit(strictSmallH) == nil {
		t.Fatal("Strict evicted the covered extractor; retail has no overbuild")
	}
}

// TestModernOverbuildPlacementGate is the order-level half: with a completed
// small extractor stamped on the map, the Modern placement query admits a
// larger extractor over it and Strict keeps the retail refusal. This is the
// gate a human build order and the build cursor both run.
func TestModernOverbuildPlacementGate(t *testing.T) {
	small := overbuildMexDef("testmex", 3, 0.001)
	large := overbuildMexDef("testmoho", 5, 0.003)
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	cat.Units[small.CanonicalKey] = small
	cat.Units[large.CanonicalKey] = large
	w := newConstructionFixtureWorld(8, cat)
	terrain := completedOccupancyTerrain(16, 16)
	svc := NewService(terrain, cat, w, nil)
	svc.Rules = &ModernRules{}
	// The player-facing switch gates the Modern geometry, and the mainline
	// table ships it on.
	svc.Community.MexOverbuild = true

	at := numeric.FixedFromInt(96)
	smallH, err := w.Create(small, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covered extractor: %v", err)
	}
	if err := svc.RegisterBuildingPlacement(w.Unit(smallH)); err != nil {
		t.Fatalf("register covered extractor: %v", err)
	}
	smallRect, ok := svc.PlacementForProduct(smallH)
	if !ok {
		t.Fatal("covered extractor registered no rectangle")
	}

	extent, err := world.NewFootprintExtent(large.FootprintX, large.FootprintZ)
	if err != nil {
		t.Fatal(err)
	}
	bigRect, err := world.NewFootprintRect(world.NewFootprintAnchor(smallRect.MinX()-1, smallRect.MinZ()-1), extent)
	if err != nil {
		t.Fatal(err)
	}
	largeYard, err := world.ParseYardMap(large.YardMap, int(large.FootprintX), int(large.FootprintZ))
	if err != nil {
		t.Fatal(err)
	}
	// self is the producer identity: the Modern hook reads the owning player
	// from it, exactly as a factory exit and a builder site pass it.
	if _, err := svc.validatePlacement(smallH, bigRect, large, largeYard, false); err != nil {
		t.Fatalf("Modern refused a larger extractor over the smaller one: %v", err)
	}

	svc.Rules = StrictRules{}
	if _, err := svc.validatePlacement(smallH, bigRect, large, largeYard, false); err == nil {
		t.Fatal("Strict admitted the cover; retail has no overbuild")
	}
}

// TestModernOverbuildKeepsCoveredExtractorUntilCompletion drives the build
// lifecycle: the covering nanoframe reserves its cells without taking the
// covered extractor's ground words, the covered extractor keeps producing
// through the build, and completion frees it and restamps the whole footprint.
func TestModernOverbuildKeepsCoveredExtractorUntilCompletion(t *testing.T) {
	small := overbuildMexDef("testmex", 3, 0.001)
	large := overbuildMexDef("testmoho", 5, 0.003)
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	cat.Units[small.CanonicalKey] = small
	cat.Units[large.CanonicalKey] = large
	w := newConstructionFixtureWorld(8, cat)
	terrain := completedOccupancyTerrain(16, 16)
	svc := NewService(terrain, cat, w, nil)
	svc.Rules = &ModernRules{}
	// The player-facing switch gates the Modern geometry, and the mainline
	// table ships it on.
	svc.Community.MexOverbuild = true

	at := numeric.FixedFromInt(96)
	smallH, err := w.Create(small, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covered extractor: %v", err)
	}
	if err := svc.RegisterBuildingPlacement(w.Unit(smallH)); err != nil {
		t.Fatalf("register covered extractor: %v", err)
	}
	smallRect, ok := svc.PlacementForProduct(smallH)
	if !ok {
		t.Fatal("covered extractor registered no rectangle")
	}

	extent, err := world.NewFootprintExtent(large.FootprintX, large.FootprintZ)
	if err != nil {
		t.Fatal(err)
	}
	bigRect, err := world.NewFootprintRect(world.NewFootprintAnchor(smallRect.MinX()-1, smallRect.MinZ()-1), extent)
	if err != nil {
		t.Fatal(err)
	}
	largeYard, err := world.ParseYardMap(large.YardMap, int(large.FootprintX), int(large.FootprintZ))
	if err != nil {
		t.Fatal(err)
	}
	largeH, err := w.Create(large, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covering nanoframe: %v", err)
	}
	if err := svc.reservePlacementOriented(largeH, large, bigRect, largeYard); err != nil {
		t.Fatalf("covering nanoframe reservation refused: %v", err)
	}

	// The build period: the covered extractor keeps its cells and stays alive,
	// and the nanoframe holds only the ring outside them.
	if w.Unit(smallH) == nil {
		t.Fatal("covered extractor left the map during the build")
	}
	for z := smallRect.MinZ(); z < smallRect.MaxZ(); z++ {
		for x := smallRect.MinX(); x < smallRect.MaxX(); x++ {
			cell := terrain.PlotAt(x, z)
			if cell.OccupantA() != int16(smallH) || !cell.StructureYard() {
				t.Fatalf("covered cell %d,%d lost its extractor during the build: occupant=%d yard=%v",
					x, z, cell.OccupantA(), cell.StructureYard())
			}
		}
	}
	if got := terrain.PlotAt(bigRect.MinX(), bigRect.MinZ()).OccupantA(); got != int16(largeH) {
		t.Fatalf("nanoframe did not stamp its own ring cell: occupant=%d", got)
	}

	svc.applyCompletionPosture(w.Unit(largeH))
	if w.Unit(smallH) != nil {
		t.Fatal("covered extractor survived completion")
	}
	for z := bigRect.MinZ(); z < bigRect.MaxZ(); z++ {
		for x := bigRect.MinX(); x < bigRect.MaxX(); x++ {
			if got := terrain.PlotAt(x, z).OccupantA(); got != int16(largeH) {
				t.Fatalf("cell %d,%d occupant=%d after completion, want %d", x, z, got, largeH)
			}
		}
	}
}

// TestModernOverbuildThroughFactoryAllocation is the real build path: the
// factory allocates the covering nanoframe with the shared placement
// reservation, which is where a cover used to die with "placement cell
// occupied" before the covered extractor's cells were held back.
func TestModernOverbuildThroughFactoryAllocation(t *testing.T) {
	small := overbuildMexDef("testmex", 3, 0.001)
	large := overbuildMexDef("testmoho", 5, 0.003)
	facDef := newFactoryDef("testfac", 3, 3, 200)
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	for _, def := range []*content.UnitDef{small, large, facDef} {
		cat.Units[def.CanonicalKey] = def
	}
	w := newConstructionFixtureWorld(8, cat)
	terrain := completedOccupancyTerrain(20, 20)
	svc := NewService(terrain, cat, w, nil)
	svc.Rules = &ModernRules{}
	// The player-facing switch gates the Modern geometry, and the mainline
	// table ships it on.
	svc.Community.MexOverbuild = true

	at := numeric.FixedFromInt(96)
	smallH, err := w.Create(small, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covered extractor: %v", err)
	}
	if err := svc.RegisterBuildingPlacement(w.Unit(smallH)); err != nil {
		t.Fatalf("register covered extractor: %v", err)
	}
	smallRect, ok := svc.PlacementForProduct(smallH)
	if !ok {
		t.Fatal("covered extractor registered no rectangle")
	}
	extent, err := world.NewFootprintExtent(large.FootprintX, large.FootprintZ)
	if err != nil {
		t.Fatal(err)
	}
	bigRect, err := world.NewFootprintRect(world.NewFootprintAnchor(smallRect.MinX()-1, smallRect.MinZ()-1), extent)
	if err != nil {
		t.Fatal(err)
	}
	position := world.NewModelWorldPosition(at, 0, at)
	facH, err := w.Create(facDef, 1, numeric.FixedFromInt(240), 0, numeric.FixedFromInt(240))
	if err != nil {
		t.Fatalf("create factory: %v", err)
	}
	factory := w.Unit(facH)
	if factory == nil {
		t.Fatal("factory missing after create")
	}

	product, err := svc.allocateNanoframe(factory, large, bigRect, position)
	if err != nil {
		t.Fatalf("factory allocation refused the cover: %v", err)
	}
	if product == nil {
		t.Fatal("factory allocation returned no product")
	}
	if w.Unit(smallH) == nil {
		t.Fatal("covered extractor left the map at the first build step")
	}
	if got := terrain.PlotAt(smallRect.MinX(), smallRect.MinZ()).OccupantA(); got != int16(smallH) {
		t.Fatalf("covered cell taken by the nanoframe: occupant=%d want %d", got, smallH)
	}
	if got := terrain.PlotAt(bigRect.MinX(), bigRect.MinZ()).OccupantA(); got != int16(product.Handle) {
		t.Fatalf("nanoframe ring cell not stamped: occupant=%d want %d", got, product.Handle)
	}

	svc.applyCompletionPosture(product)
	if w.Unit(smallH) != nil {
		t.Fatal("covered extractor survived the completed cover")
	}
}

// TestModernOverbuildEqualFootprintReplacesInPlace is the equal-size case: the
// same extractor footprint rebuilt on its own deposit replaces the one already
// there. The covered unit holds every cell of the new rectangle for the whole
// build — there is no ring — and completion frees it and stamps the cover.
func TestModernOverbuildEqualFootprintReplacesInPlace(t *testing.T) {
	old := overbuildMexDef("testmex", 5, 0.001)
	next := overbuildMexDef("testmoho", 5, 0.003)
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	cat.Units[old.CanonicalKey] = old
	cat.Units[next.CanonicalKey] = next
	w := newConstructionFixtureWorld(8, cat)
	terrain := completedOccupancyTerrain(20, 20)
	svc := NewService(terrain, cat, w, nil)
	svc.Rules = &ModernRules{}
	// The player-facing switch gates the Modern geometry, and the mainline
	// table ships it on.
	svc.Community.MexOverbuild = true

	at := numeric.FixedFromInt(96)
	oldH, err := w.Create(old, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covered extractor: %v", err)
	}
	if err := svc.RegisterBuildingPlacement(w.Unit(oldH)); err != nil {
		t.Fatalf("register covered extractor: %v", err)
	}
	oldRect, ok := svc.PlacementForProduct(oldH)
	if !ok {
		t.Fatal("covered extractor registered no rectangle")
	}

	extent, err := world.NewFootprintExtent(next.FootprintX, next.FootprintZ)
	if err != nil {
		t.Fatal(err)
	}
	rect, err := world.NewFootprintRect(world.NewFootprintAnchor(oldRect.MinX(), oldRect.MinZ()), extent)
	if err != nil {
		t.Fatal(err)
	}
	yard, err := world.ParseYardMap(next.YardMap, int(next.FootprintX), int(next.FootprintZ))
	if err != nil {
		t.Fatal(err)
	}
	newH, err := w.Create(next, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covering nanoframe: %v", err)
	}
	if err := svc.reservePlacementOriented(newH, next, rect, yard); err != nil {
		t.Fatalf("equal-size cover reservation refused: %v", err)
	}
	// Every cell still belongs to the covered unit while the cover builds.
	for z := rect.MinZ(); z < rect.MaxZ(); z++ {
		for x := rect.MinX(); x < rect.MaxX(); x++ {
			if got := terrain.PlotAt(x, z).OccupantA(); got != int16(oldH) {
				t.Fatalf("cell %d,%d moved to %d during the build, want the covered extractor %d", x, z, got, oldH)
			}
		}
	}
	svc.applyCompletionPosture(w.Unit(newH))
	if w.Unit(oldH) != nil {
		t.Fatal("covered extractor survived completion")
	}
	for z := rect.MinZ(); z < rect.MaxZ(); z++ {
		for x := rect.MinX(); x < rect.MaxX(); x++ {
			if got := terrain.PlotAt(x, z).OccupantA(); got != int16(newH) {
				t.Fatalf("cell %d,%d occupant=%d after completion, want %d", x, z, got, newH)
			}
		}
	}
}

// TestModernOverbuildThroughMobileBuilderSite is the path a player actually
// uses: a walking builder ordered to place the larger extractor over the
// completed smaller one. It is the site twin of
// TestModernOverbuildThroughFactoryAllocation and the only arm that sees the
// yard bits of the covered unit through the builder's own identity.
func TestModernOverbuildThroughMobileBuilderSite(t *testing.T) {
	small := overbuildMexDef("testmex", 3, 0.001)
	large := overbuildMexDef("testmoho", 5, 0.003)
	builderDef := &content.UnitDef{Name: "armck", FootprintX: 2, FootprintZ: 2,
		YardMap: "oooo", Builder: true, MaxDamage: 100, WorkerTime: 30, CanMove: true}
	builderDef.CanonicalKey = content.CanonicalKey("armck")
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	cat.Units[small.CanonicalKey] = small
	cat.Units[large.CanonicalKey] = large
	cat.Units[builderDef.CanonicalKey] = builderDef
	w := newConstructionFixtureWorld(9, cat)
	terrain := completedOccupancyTerrain(20, 20)
	svc := NewService(terrain, cat, w, &economy.Service{})
	svc.Rules = &ModernRules{}
	// The player-facing switch gates the Modern geometry, and the mainline
	// table ships it on.
	svc.Community.MexOverbuild = true

	at := numeric.FixedFromInt(96)
	smallH, err := w.Create(small, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covered extractor: %v", err)
	}
	if err := svc.RegisterBuildingPlacement(w.Unit(smallH)); err != nil {
		t.Fatalf("register covered extractor: %v", err)
	}
	smallRect, ok := svc.PlacementForProduct(smallH)
	if !ok {
		t.Fatal("covered extractor registered no rectangle")
	}

	bh, err := w.Create(builderDef, 1, numeric.Fixed(0), 0, numeric.Fixed(0))
	if err != nil {
		t.Fatalf("create builder: %v", err)
	}
	builder := w.Unit(bh)
	builder.Def = builderDef

	// The 5x5 cover anchors one cell out from the 3x3, so the small extractor
	// sits in its middle and the new ring lands on open ground.
	centreX := smallRect.MinX() + 1
	centreZ := smallRect.MinZ() + 1
	siteX := world.CellToWorld(centreX - 2)
	siteZ := world.CellToWorld(centreZ - 2)
	if err := QueueMobileBuild(builder, large.CanonicalKey, siteX, siteZ, 1, cat); err != nil {
		t.Fatalf("QueueMobileBuild: %v", err)
	}
	node := orders.QueueForUnit(builder).Primary()[0]
	node.Phase = uint8(State2)
	var blocked []string
	svc.StatusText = func(text string) { blocked = append(blocked, text) }
	svc.Pump(builder, 40)
	if node.Target == 0 {
		t.Fatalf("site placement refused over a smaller own extractor: %v", blocked)
	}
	if w.Unit(node.Target) == nil {
		t.Fatal("site placement allocated no nanoframe")
	}
	if w.Unit(smallH) == nil {
		t.Fatal("covered extractor left the map when the frame was placed")
	}
}

// TestModernOverbuildNanoframeRegistrationKeepsCoveredExtractor locks the
// creation stamp of a nanoframe: every unit creation runs the session's COB
// binder, which registers the building placement before the construction
// service ever reserves it. The covered extractor therefore has to survive
// that registration — it used to be freed there, so the smaller extractor
// disappeared the moment the frame landed, long before completion.
func TestModernOverbuildNanoframeRegistrationKeepsCoveredExtractor(t *testing.T) {
	small := overbuildMexDef("testmex", 3, 0.001)
	large := overbuildMexDef("testmoho", 5, 0.003)
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	cat.Units[small.CanonicalKey] = small
	cat.Units[large.CanonicalKey] = large
	w := newConstructionFixtureWorld(8, cat)
	terrain := completedOccupancyTerrain(20, 20)
	svc := NewService(terrain, cat, w, nil)
	svc.Rules = &ModernRules{}
	// The player-facing switch gates the Modern geometry, and the mainline
	// table ships it on.
	svc.Community.MexOverbuild = true

	at := numeric.FixedFromInt(96)
	smallH, err := w.Create(small, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covered extractor: %v", err)
	}
	if err := svc.RegisterBuildingPlacement(w.Unit(smallH)); err != nil {
		t.Fatalf("register covered extractor: %v", err)
	}
	smallRect, ok := svc.PlacementForProduct(smallH)
	if !ok {
		t.Fatal("covered extractor registered no rectangle")
	}

	frameH, err := w.Create(large, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covering nanoframe: %v", err)
	}
	frame := w.Unit(frameH)
	// A nanoframe is the unfinished form: one whole construction fraction left.
	frame.Remaining = 1
	frame.Health = 0
	if err := svc.RegisterBuildingPlacement(frame); err != nil {
		t.Fatalf("register covering nanoframe: %v", err)
	}

	if w.Unit(smallH) == nil {
		t.Fatal("covered extractor was freed at nanoframe registration")
	}
	for z := smallRect.MinZ(); z < smallRect.MaxZ(); z++ {
		for x := smallRect.MinX(); x < smallRect.MaxX(); x++ {
			cell := terrain.PlotAt(x, z)
			if cell.OccupantA() != int16(smallH) || !cell.StructureYard() {
				t.Fatalf("covered cell %d,%d lost its extractor at registration: occupant=%d yard=%v",
					x, z, cell.OccupantA(), cell.StructureYard())
			}
		}
	}
	if got := terrain.PlotAt(0, 0); got != nil && got.OccupantA() == int16(frameH) {
		t.Fatal("nanoframe stamped outside its footprint")
	}

	// Completion is the pass that frees it and takes the whole footprint.
	svc.applyCompletionPosture(frame)
	if w.Unit(smallH) != nil {
		t.Fatal("covered extractor survived completion")
	}
	frameRect, ok := svc.PlacementForProduct(frameH)
	if !ok {
		t.Fatal("covering extractor registered no rectangle")
	}
	for z := frameRect.MinZ(); z < frameRect.MaxZ(); z++ {
		for x := frameRect.MinX(); x < frameRect.MaxX(); x++ {
			if got := terrain.PlotAt(x, z).OccupantA(); got != int16(frameH) {
				t.Fatalf("cell %d,%d occupant=%d after completion, want %d", x, z, got, frameH)
			}
		}
	}
}
