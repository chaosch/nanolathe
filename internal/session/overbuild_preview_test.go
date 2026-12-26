package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/construction"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// previewMexDef is a completed metal extractor of the given footprint with the
// retail all-`o` yard map, so every cell is both structure-yarded and
// ground-occupied once stamped.
func previewMexDef(name string, foot int32, extracts float64) *content.UnitDef {
	yard := ""
	for i := int32(0); i < foot*foot; i++ {
		yard += "o"
	}
	return &content.UnitDef{
		Name:          name,
		UnitName:      name,
		FootprintX:    foot,
		FootprintZ:    foot,
		YardMap:       yard,
		ExtractsMetal: extracts,
		MaxDamage:     100,
	}
}

// coverableSite builds a terrain with one completed 3x3 extractor and returns
// the session plus the anchor a 5x5 cover would take to sit centred on it.
func coverableSite(t *testing.T, rules construction.Rules, cat *content.Catalog, small *content.UnitDef) (*Session, int32, int32) {
	t.Helper()
	w := newSessionFixtureWorld(4, cat)
	terrain := &world.Terrain{CellW: 20, CellH: 20, Plot: make([]world.PlotCell, 400)}
	for i := range terrain.Plot {
		terrain.Plot[i].SetFeature(world.PlotFeatureNone)
	}
	build := construction.NewService(terrain, cat, w, nil)
	build.Rules = rules
	// The mainline feature table ships the exception on, and a session that
	// resolves no other declaration gets it from there; the fixture states it
	// for the same reason, so Modern exercises the rule it is named for.
	build.Community.MexOverbuild = true
	at := numeric.FixedFromInt(96)
	h, err := w.Create(small, 1, at, 0, at)
	if err != nil {
		t.Fatalf("create covered extractor: %v", err)
	}
	if err := build.RegisterBuildingPlacement(w.Unit(h)); err != nil {
		t.Fatalf("register covered extractor: %v", err)
	}
	rect, ok := build.PlacementForProduct(h)
	if !ok {
		t.Fatal("covered extractor registered no rectangle")
	}
	s := &Session{World: terrain, Units: w, Catalog: cat, LocalOwner: 1, Build: build}
	centreX := rect.MinX() + 1
	centreZ := rect.MinZ() + 1
	return s, centreX - 2, centreZ - 2
}

// TestOverbuildPreviewWithoutBuilderIdentity is the build cursor over a
// completed smaller own extractor. The ghost passes the builder identity of
// the command page, which is zero whenever no unit owns the page; the cover
// must still preview as legal, because the site commit that follows resolves
// its owner from the issuing seat rather than from that handle. Binding the
// waiver to the builder identity alone left the ghost refused and the click
// never reached construction.
func TestOverbuildPreviewWithoutBuilderIdentity(t *testing.T) {
	small := previewMexDef("testmex", 3, 0.001)
	large := previewMexDef("testmoho", 5, 0.003)
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	cat.Units[small.CanonicalKey] = small
	cat.Units[large.CanonicalKey] = large

	s, cx, cz := coverableSite(t, &construction.ModernRules{}, cat, small)
	if _, err := s.previewPlacement(cx, cz, large, 5, 5, 0, nil, units.FacingSouth); err != nil {
		t.Fatalf("Modern preview refused a legal cover with no builder identity: %v", err)
	}

	// Strict keeps the retail answer: the covered extractor's yard mark refuses
	// the ghost exactly as it refuses the commit.
	strict, sx, sz := coverableSite(t, construction.StrictRules{}, cat, small)
	if _, err := strict.previewPlacement(sx, sz, large, 5, 5, 0, nil, units.FacingSouth); err == nil {
		t.Fatal("Strict preview admitted the cover, retail behaviour is refusal")
	}
}

// TestOverbuildPreviewAdmitsSamePlayerMoverWithoutBuilderIdentity is the build
// cursor over a cover whose rectangle reaches a cell a same-player mobile unit
// stands on, with a command page that names no builder. The site commit admits
// that occupant under CP-CON-1 and asks it to move; the cursor used to leave
// the exception unbound in exactly this case, so the ghost stayed illegal and
// the click never queued the order.
func TestOverbuildPreviewAdmitsSamePlayerMoverWithoutBuilderIdentity(t *testing.T) {
	small := previewMexDef("testmex", 3, 0.001)
	large := previewMexDef("testmoho", 5, 0.003)
	mover := &content.UnitDef{Name: "testcv", UnitName: "testcv", FootprintX: 3, FootprintZ: 3, BMCode: 1, MaxDamage: 100}
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	cat.Units[small.CanonicalKey] = small
	cat.Units[large.CanonicalKey] = large
	cat.Units[mover.CanonicalKey] = mover

	s, cx, cz := coverableSite(t, &construction.ModernRules{}, cat, small)
	s.Build.Community.ConstructionKickout = true
	parked, err := s.Units.Create(mover, 1, numeric.FixedFromInt(8), 0, numeric.FixedFromInt(8))
	if err != nil {
		t.Fatalf("create same-player mover: %v", err)
	}
	// The corner of the 5x5 rectangle is outside the covered 3x3, so only the
	// cover reaches it.
	corner := s.World.PlotAt(cx, cz)
	corner.SetOccupantA(int16(parked))

	if _, err := s.previewPlacement(cx, cz, large, 5, 5, 0, previewViewerAllSeen{}, units.FacingSouth); err != nil {
		t.Fatalf("Modern preview refused a cover over a same-player mover with no builder identity: %v", err)
	}

	strict, sx, sz := coverableSite(t, construction.StrictRules{}, cat, small)
	strict.Build.Community.ConstructionKickout = true
	stray, err := strict.Units.Create(mover, 1, numeric.FixedFromInt(8), 0, numeric.FixedFromInt(8))
	if err != nil {
		t.Fatalf("create mover in strict fixture: %v", err)
	}
	strict.World.PlotAt(sx, sz).SetOccupantA(int16(stray))
	if _, err := strict.previewPlacement(sx, sz, large, 5, 5, 0, previewViewerAllSeen{}, units.FacingSouth); err == nil {
		t.Fatal("Strict preview admitted a cover over an occupant, retail behaviour is refusal")
	}
}

// previewViewerAllSeen is the local player's view with every LOS cell explored
// and visible, so the known-site gate cannot be what a preview test measures.
type previewViewerAllSeen struct{}

func (previewViewerAllSeen) ExploredExtent() (int32, int32)   { return 64, 64 }
func (previewViewerAllSeen) LocallyVisible(int32, int32) bool { return true }
func (previewViewerAllSeen) Explored(int32, int32) bool       { return true }
func (previewViewerAllSeen) MappingOption() bool              { return true }
