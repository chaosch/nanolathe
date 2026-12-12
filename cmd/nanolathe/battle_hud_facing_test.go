package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/gui"
)

// A mod that ships four facing units beside the bare factory fills the build
// page with four arrows for one building. The page keeps the shortest code and
// the placement facing replaces the rest.
func TestSidebarFacingLoserKeepsTheShortestCode(t *testing.T) {
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	for _, name := range []string{"ARMWIN", "ARMWIN_E", "ARMWIN_W", "ARMWIN_N", "ARMWIN_S", "ARMSOLAR"} {
		cat.Units[content.CanonicalKey(name)] = &content.UnitDef{UnitName: name, CanonicalKey: content.CanonicalKey(name)}
	}
	window := &gui.Window{Gadgets: []gui.Gadget{
		{Name: "ARMWIN_E", CommonAttribs: 4},
		{Name: "ARMWIN_W", CommonAttribs: 4},
		{Name: "ARMWIN", CommonAttribs: 4},
		{Name: "ARMSOLAR", CommonAttribs: 4},
		{Name: "MOVE"},
	}}
	h := &retailBattleHUD{}
	for _, hidden := range []string{"ARMWIN_E", "ARMWIN_W"} {
		if !h.sidebarFacingLoser(cat, window, hidden) {
			t.Fatalf("%s: want the facing variant hidden", hidden)
		}
	}
	for _, kept := range []string{"ARMWIN", "ARMSOLAR", "MOVE"} {
		if h.sidebarFacingLoser(cat, window, kept) {
			t.Fatalf("%s: want the button kept", kept)
		}
	}
}

// A page of unrelated buttons loses nothing, and a page with a single product
// never hides it.
func TestSidebarFacingLoserKeepsUnrelatedPages(t *testing.T) {
	cat := &content.Catalog{Units: map[string]*content.UnitDef{}}
	for _, name := range []string{"ARMSOLAR", "ARMMEX", "ARMRAD"} {
		cat.Units[content.CanonicalKey(name)] = &content.UnitDef{UnitName: name, CanonicalKey: content.CanonicalKey(name)}
	}
	window := &gui.Window{Gadgets: []gui.Gadget{
		{Name: "ARMSOLAR", CommonAttribs: 4},
		{Name: "ARMMEX", CommonAttribs: 4},
		{Name: "ARMRAD", CommonAttribs: 4},
	}}
	h := &retailBattleHUD{}
	for _, kept := range []string{"ARMSOLAR", "ARMMEX", "ARMRAD"} {
		if h.sidebarFacingLoser(cat, window, kept) {
			t.Fatalf("%s: want every unrelated button kept", kept)
		}
	}
}

// A mod that can no longer fit a building into one 64x64 frame splits the art
// into crops and overlaps the product slots so the crops land side by side.
// Every crop keeps painting; the shortest unit code owns the button.
func TestSidebarTileMembersGroupsOverlappingSlots(t *testing.T) {
	window := &gui.Window{Gadgets: []gui.Gadget{
		{Name: "ARMSYW", CommonAttribs: 4, Rect: gui.Rect{X: 0, Y: 0, W: 64, H: 64}},
		{Name: "ARMSYN", CommonAttribs: 4, Rect: gui.Rect{X: 16, Y: 0, W: 64, H: 64}},
		{Name: "ARMSYE", CommonAttribs: 4, Rect: gui.Rect{X: 48, Y: 0, W: 64, H: 64}},
		{Name: "ARMSY", CommonAttribs: 4, Rect: gui.Rect{X: 16, Y: 32, W: 64, H: 64}},
		{Name: "MOVE"},
	}}
	members := sidebarTileMembers(window)
	if len(members) != 3 {
		t.Fatalf("members = %v, want the three crops", members)
	}
	for _, crop := range []string{"armsyw", "armsyn", "armsye"} {
		if !members[crop] {
			t.Fatalf("%s: want the crop marked", crop)
		}
	}
	if members["armsy"] {
		t.Fatal("ARMSY: want the owner left out of the crops")
	}
	if members["move"] {
		t.Fatal("MOVE: want a command button untouched")
	}
}

// A stock page lays its product slots out on a grid, where nothing overlaps
// and every slot stays its own button.
func TestSidebarTileMembersKeepsGridPages(t *testing.T) {
	window := &gui.Window{Gadgets: []gui.Gadget{
		{Name: "ARMSOLAR", CommonAttribs: 4, Rect: gui.Rect{X: 0, Y: 0, W: 64, H: 64}},
		{Name: "ARMMEX", CommonAttribs: 4, Rect: gui.Rect{X: 64, Y: 0, W: 64, H: 64}},
		{Name: "ARMRAD", CommonAttribs: 4, Rect: gui.Rect{X: 0, Y: 64, W: 64, H: 64}},
	}}
	if members := sidebarTileMembers(window); len(members) != 0 {
		t.Fatalf("members = %v, want none", members)
	}
}

// A crop paints but never answers input, so its verdict carries artOnly.
func TestSidebarGadgetVerdictPaintsSplitCrops(t *testing.T) {
	window := &gui.Window{Gadgets: []gui.Gadget{
		{Name: "ARMSYW", CommonAttribs: 4, Rect: gui.Rect{X: 0, Y: 0, W: 64, H: 64}},
		{Name: "ARMSY", CommonAttribs: 4, Rect: gui.Rect{X: 16, Y: 32, W: 64, H: 64}},
	}}
	h := &retailBattleHUD{}
	verdict, ok := h.sidebarGadgetVerdict(window, window.Gadgets[0], nil, false, nil)
	if !ok || !verdict.artOnly || verdict.hidden {
		t.Fatalf("verdict = %+v ok=%v, want artOnly", verdict, ok)
	}
	owner, ok := h.sidebarGadgetVerdict(window, window.Gadgets[1], nil, false, nil)
	if ok && (owner.artOnly || owner.hidden) {
		t.Fatalf("owner verdict = %+v, want a live button", owner)
	}
}
