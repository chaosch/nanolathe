package main

// The expanded sidebar is a modern presentation extension. Authored windows
// still own every control and product identity; the host normalizes product
// cells independently of the authored command scaffold.

import (
	"strings"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/gui"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
)

type expandedSidebarKey struct {
	base                    *gui.Window
	definition              *content.UnitDef
	width, height           int32
	page, count, remembered int
	localPage               int
	lock                    int
	inlineOrders            bool
	flat                    bool
	transport               bool
	builder                 pool.Handle
}

type sidebarGadgetSource struct {
	window *gui.Window
	art    *formats.GAF
	index  int
}

type expandedSidebarLayout struct {
	key       expandedSidebarKey
	window    *gui.Window
	sources   []sidebarGadgetSource
	keyOnly   []bool
	selection []pool.Handle
}

func (h *retailBattleHUD) expandedSidebarWindow(b *battleSession, f *frame.Frame, base *gui.Window, art *formats.GAF) *gui.Window {
	flat := b.expandedSidebarActive()
	if h.sidebarPaging.flat != flat {
		h.retireExpandedSidebar()
		h.sidebarPaging = sidebarRowPaging{flat: flat}
	}
	if flat {
		if window := h.sidebarProductsWindow(b, f, base); window != nil {
			return window
		}
	}
	if window, ok := h.overflowSidebarWindow(b, f, base); ok {
		return window
	}
	h.retireExpandedSidebar()
	h.sidebarPaging = sidebarRowPaging{flat: flat}
	return base
}

func (h *retailBattleHUD) retireExpandedSidebar() {
	if old := h.expandedSidebar.window; old != nil {
		if panel := h.palettePanels[old]; panel != nil {
			panel.ResetPress()
		}
		delete(h.palettePanels, old)
	}
	h.expandedSidebar = expandedSidebarLayout{}
}

// Load exactly the authored/generated numbered page. Download records retain
// their explicit BUTTON slots; CANBUILD membership is never a geometry source.
func (h *retailBattleHUD) sidebarBuildPage(cat *content.Catalog, def *content.UnitDef, page int) (*gui.Window, *formats.GAF) {
	name := commandWindowName(sideNamePrefix(h.side), def.UnitName, true, page)
	if page == 0 {
		name = strings.ToLower(def.UnitName) + "0"
	}
	if window := h.generatedWindows[name]; window != nil {
		return window, h.generatedPageArt[name]
	}
	var placements []frame.GeneratedProductPlacement
	for _, placement := range cat.DownloadPlacementsForPage(def.CanonicalKey, page) {
		placements = append(placements, frame.GeneratedProductPlacement{ProductKey: placement.Product, Button: placement.Button})
	}
	window, art, err := h.numberedPage(name, page, placements)
	if err != nil {
		// Optional extension failure keeps the selected page usable. Selecting
		// the failing page normally still reports its original diagnostic.
		return nil, nil
	}
	return window, art
}

func sidebarNavigation(g gui.Gadget) bool {
	command := commandButtonName(g.Name)
	name := strings.ToUpper(g.Name)
	return command == "BUILD" || command == "ORDERS" || strings.HasSuffix(name, "NEXT") || strings.HasSuffix(name, "PREV") || strings.Contains(name, "NEXTPAGE") || strings.Contains(name, "PREVPAGE") || strings.Contains(name, "PAGEUP") || strings.Contains(name, "PAGEDOWN")
}

// Common command rows stay on every build view; only supplementary Orders
// controls are optional (user-approved host policy, HUD §3.3).
func sidebarCommonCommand(g gui.Gadget) bool {
	switch commandButtonName(g.Name) {
	case "MOVE", "STOP", "DEFEND", "PATROL", "ATTACK", "BLAST":
		return true
	}
	return false
}

type sidebarSpan struct {
	top, end int32
	set      bool
}

func (s sidebarSpan) height() int32 { return s.end - s.top }
func (s *sidebarSpan) include(top, end int32) {
	if !s.set {
		s.top, s.end, s.set = top, end, true
	} else {
		s.top, s.end = min(s.top, top), max(s.end, end)
	}
}

func (h *retailBattleHUD) sidebarSource(window *gui.Window, index int, art *formats.GAF) (*gui.Window, *formats.GAF) {
	if window == h.expandedSidebar.window && index >= 0 && index < len(h.expandedSidebar.sources) {
		source := h.expandedSidebar.sources[index]
		return source.window, source.art
	}
	return window, art
}

// sidebarFacingLoser reports whether a page's product slot is a facing variant
// some other slot of the same page beats. The page's buttons are its product
// slots, and the family keeps the shortest unit code: a mod shipping ARMWIN
// beside ARMWIN_E/_W/_N/_S shows the whole building once.
func (h *retailBattleHUD) sidebarFacingLoser(cat *content.Catalog, window *gui.Window, name string) bool {
	if window == nil || cat == nil || name == "" {
		return false
	}
	losers, cached := h.facingLosers[window]
	if !cached {
		losers = h.buildFacingLosers(cat, window)
		if h.facingLosers == nil {
			h.facingLosers = make(map[*gui.Window]map[string]bool)
		}
		// A battle keeps a bounded set of pages alive; dropping the cache when
		// a long session builds many is cheaper than tracking each retirement.
		if len(h.facingLosers) > 128 {
			h.facingLosers = make(map[*gui.Window]map[string]bool)
		}
		h.facingLosers[window] = losers
	}
	return losers[strings.ToLower(name)]
}

// buildFacingLosers resolves the page's product slots and records which ones a
// facing family leaves out. The family keeps the shortest unit code: a mod
// shipping ARMWIN beside ARMWIN_E/_W/_N/_S shows the whole building once.
func (h *retailBattleHUD) buildFacingLosers(cat *content.Catalog, window *gui.Window) map[string]bool {
	products := make([]string, 0, len(window.Gadgets))
	for _, g := range window.Gadgets {
		if g.CommonAttribs&4 != 0 && g.Name != "" {
			products = append(products, g.Name)
		}
	}
	losers := make(map[string]bool)
	if len(products) < 2 {
		return losers
	}
	kept := collapseFacingFamilies(products, func(key string) bool {
		def, ok := cat.Unit(key)
		return ok && def != nil
	})
	keptSet := make(map[string]bool, len(kept))
	for _, product := range kept {
		keptSet[strings.ToLower(product)] = true
	}
	for _, product := range products {
		if !keptSet[strings.ToLower(product)] {
			losers[strings.ToLower(product)] = true
		}
	}
	return losers
}

// sidebarTileMember reports whether the page paints name as one crop of a
// split button. A mod that can no longer fit a building into a 64x64 frame
// spreads the building over product slots that overlap each other, each slot
// carrying one crop. Every crop has to keep painting or the building loses
// part of its face, so these slots never hide; only the group's owner carries
// the click, the hotkey and the grey state.
func (h *retailBattleHUD) sidebarTileMember(window *gui.Window, name string) bool {
	if window == nil || name == "" {
		return false
	}
	members, cached := h.tileGroups[window]
	if !cached {
		members = sidebarTileMembers(window)
		if h.tileGroups == nil {
			h.tileGroups = make(map[*gui.Window]map[string]bool)
		}
		// A battle keeps a bounded set of pages alive; dropping the cache when
		// a long session builds many is cheaper than tracking each retirement.
		if len(h.tileGroups) > 128 {
			h.tileGroups = make(map[*gui.Window]map[string]bool)
		}
		h.tileGroups[window] = members
	}
	return members[strings.ToLower(name)]
}

// sidebarTileMembers resolves the split buttons of one page. A stock page lays
// its product slots out on a grid, so two product rectangles never overlap; a
// mod that splits one building moves the crops onto each other instead. Every
// overlapping product rectangle therefore belongs to one button, and the
// shortest unit code is its owner - the same choice the facing family makes.
func sidebarTileMembers(window *gui.Window) map[string]bool {
	type slot struct {
		name string
		rect gui.Rect
	}
	var slots []slot
	for i, g := range window.Gadgets {
		if g.CommonAttribs&4 == 0 || g.Name == "" {
			continue
		}
		slots = append(slots, slot{g.Name, window.PlacedRect(i)})
	}
	members := make(map[string]bool)
	if len(slots) < 2 {
		return members
	}
	group := make([]int, len(slots))
	for i := range group {
		group[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for group[i] != i {
			group[i] = group[group[i]]
			i = group[i]
		}
		return i
	}
	for i := range slots {
		for j := i + 1; j < len(slots); j++ {
			if !sidebarRectsOverlap(slots[i].rect, slots[j].rect) {
				continue
			}
			ri, rj := find(i), find(j)
			if ri != rj {
				group[rj] = ri
			}
		}
	}
	buckets := make(map[int][]int)
	for i := range slots {
		root := find(i)
		buckets[root] = append(buckets[root], i)
	}
	owners := make(map[string]bool)
	for _, bucket := range buckets {
		if len(bucket) < 2 {
			continue
		}
		owner := bucket[0]
		for _, i := range bucket {
			if len(slots[i].name) < len(slots[owner].name) {
				owner = i
			}
		}
		owners[strings.ToLower(slots[owner].name)] = true
		for _, i := range bucket {
			if i != owner {
				members[strings.ToLower(slots[i].name)] = true
			}
		}
	}
	// A split button may repeat one unit code across two crops, so a name can
	// be both the owner and a crop. The owner has to stay a live button, which
	// its name decides here.
	for name := range owners {
		delete(members, name)
	}
	return members
}

func (h *retailBattleHUD) sidebarGadgetVerdict(window *gui.Window, gad gui.Gadget, f *frame.Frame, paged bool, cat *content.Catalog) (commandButtonVerdict, bool) {
	// A page that splits one building across overlapping slots paints crops,
	// not buttons. Drawing one crop as a button would drop the rest of the
	// face, so the crops stay on the page and only the group's owner answers
	// input.
	if gad.CommonAttribs&4 != 0 && h.sidebarTileMember(window, gad.Name) {
		return commandButtonVerdict{artOnly: true}, true
	}
	// A mod that splits one factory into four facing buttons fills the page
	// with four 64x64 arrows for one building. The page keeps the family's
	// shortest unit code and hides the rest, the same choice the build radial
	// makes, so both menus name one factory once.
	if gad.CommonAttribs&4 != 0 && h.sidebarFacingLoser(cat, window, gad.Name) {
		return commandButtonVerdict{hidden: true}, true
	}
	if window == h.expandedSidebar.window {
		paged = h.sidebarPaging.state.Page != 0
		name := strings.ToUpper(gad.Name)
		if strings.HasSuffix(name, "NEXT") || strings.HasSuffix(name, "PREV") {
			return commandButtonVerdict{hidden: h.sidebarPaging.state.Count < 2}, true
		}
	}
	// The expanded view resolves each product slot by its installed name.
	// This host policy also applies to the final source child, which the
	// authored-page resolution pass skips [07 R-HUD-03 §6]. CANBUILD
	// membership is not a button-state input: stock CORCS installs CORSY and
	// CORLLT on its first page without listing either, and both stay live
	// [07 §9].
	if window == h.expandedSidebar.window && gad.CommonAttribs&4 != 0 {
		var product *content.UnitDef
		if cat != nil {
			product, _ = cat.Unit(gad.Name)
		}
		return commandButtonVerdict{grey: product == nil}, true
	}
	return paletteGadgetVerdict(gad, f, paged, cat)
}

// Include every runtime art state's extent without changing authored hit
// rectangles. Stock ARMRAD has a 65-pixel disabled frame for a 64-pixel toy;
// its extra column still fits the rail. Reject only art spilling into the world.
func (h *retailBattleHUD) sidebarArtExtent(g gui.Gadget, art *formats.GAF) (width, height int32) {
	width, height = g.Rect.W, g.Rect.H
	include := func(f *formats.GAFFrame) {
		if f != nil {
			width, height = max(width, int32(f.Width)), max(height, int32(f.Height))
		}
	}
	if entry := h.gadgetArtEntry(g, art); entry != nil && !strings.EqualFold(entry.Name, "BUTTONS0") {
		for _, ref := range entry.Frames {
			include(ref.Frame)
		}
	} else {
		// BUTTONS0 contains multiple size families. Only the selected family
		// can paint this gadget; unrelated frames do not constrain its layout.
		for down := 0; down <= 1; down++ {
			for _, grey := range []bool{false, true} {
				include(h.gadgetButtonFrame(g, art, down, 0, grey))
			}
		}
	}
	return
}
