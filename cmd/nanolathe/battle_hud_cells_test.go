package main

import (
	"slices"
	"testing"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/drawlist"
	"github.com/nanolathe-gg/nanolathe/internal/gui"
	"github.com/nanolathe-gg/nanolathe/internal/session"
)

func TestCompositeBuildCellPreservesChildrenAndPaging(t *testing.T) {
	b, cl, sources := expandedSidebarFixture(t)
	source := sources[1]
	// Five ordinary cells precede this composite, placing it in the final
	// available slot of page one: its four children must never be split.
	sources[0].Gadgets[9].Active = 0
	// Deliberately author the south button first, preserving widget precedence
	// independently of the containing cell's spatial reading order.
	rects := []gui.Rect{{X: 16, Y: 32, W: 32, H: 32}, {X: 16, W: 32, H: 32}, {W: 16, H: 64}, {X: 48, W: 16, H: 64}}
	keys := []byte{'s', 'n', 'w', 'e'}
	frames := make([]*formats.GAFFrame, 4)
	for n, r := range rects {
		g := &source.Gadgets[4+n]
		r.Y += 27
		g.Rect, g.QuickKey = r, keys[n]
		frames[n] = &formats.GAFFrame{Width: uint16(r.W), Height: uint16(r.H), Pixels: make([]byte, r.W*r.H)}
		g.ButtonArtResolved = true
		g.ButtonArt = &formats.GAFEntry{Name: g.Name, Frames: []formats.GAFFrameRef{{Frame: frames[n]}}}
	}
	source.Gadgets[8].Rect = gui.Rect{X: 64, Y: 27, W: 64, H: 64}
	source.Gadgets[9].Rect = gui.Rect{Y: 91, W: 64, H: 64}
	cl.Resize(640, 704)
	f, _ := b.currentSnapshot()
	w := expandedWindow(t, b)
	catalog := b.hud.sidebarProductCatalog(b.cat, b.cat.Units["armfav"], 3)
	if len(catalog.cells) != 8 || len(catalog.cells[5].products) != 4 {
		t.Fatalf("composite not counted as one cell: %+v", catalog.cells)
	}
	if b.hud.sidebarPaging.state.Count != 3 {
		t.Fatalf("pages counted child buttons: %+v", b.hud.sidebarPaging.state)
	}
	first := w.PlacedRect(expandedIndex(t, w, "product8"))
	for n, r := range rects {
		name := source.Gadgets[4+n].Name
		i := expandedIndex(t, w, name)
		got := w.PlacedRect(i)
		r.X, r.Y = r.X+first.X, r.Y+first.Y
		if got != r {
			t.Fatalf("child %s geometry=%+v want %+v", name, got, r)
		}
		b.hud.updateHoveredGadget(b, f, got.X+got.W/2, got.Y+got.H/2)
		if index, hover := b.hud.hoveredGadgetSource(); index != i || hover != name {
			t.Fatalf("child %s hover=%s/%d", name, hover, index)
		}
		paletteCallbackClick(t, b, cl, w, i, false, false)
		pending := b.sess.PendingHumanCommands()
		if len(pending) == 0 || pending[len(pending)-1].Kind != session.HumanFactoryBuild || pending[len(pending)-1].FactoryBuild.Product != name {
			t.Fatalf("child click %s dispatched %+v", name, pending)
		}
		before := len(pending)
		paletteCallbackToken(t, b, cl, rune(keys[n]))
		pending = b.sess.PendingHumanCommands()
		if len(pending) != before+1 || pending[len(pending)-1].FactoryBuild.Product != name {
			t.Fatalf("child shortcut %s dispatched %+v", name, pending)
		}
	}
	cl.SetUIStage(sidebarDrawStage{b})
	trace := &sidebarSpriteTrace{}
	cl.RecordFrame().Replay(trace)
	for n, art := range frames {
		found := false
		want := w.PlacedRect(expandedIndex(t, w, source.Gadgets[4+n].Name))
		for _, sprite := range trace.sprites {
			if sprite.Frame == art {
				found = true
				if sprite.Kind != drawlist.BlitScaled || sprite.Dst != (drawlist.Rect{X: want.X, Y: want.Y, W: want.W, H: want.H}) {
					t.Fatalf("child art stretched into parent: %+v", sprite)
				}
			}
		}
		if !found {
			t.Fatalf("child art %d not drawn", n)
		}
	}
	// A composite is indivisible even at a page boundary; resize anchors count
	// cells while all of their original products remain independently reachable.
	b.hud.selectExpandedSidebarPage(b, f, 2)
	old := sidebarVisibleProducts(expandedWindow(t, b))[0]
	cl.Resize(1024, 768)
	if !slices.Contains(sidebarVisibleProducts(expandedWindow(t, b)), old) {
		t.Fatalf("resize lost %s", old)
	}
}

func TestCompositeBuildCellRejectsAmbiguousGeometry(t *testing.T) {
	cases := []struct {
		name  string
		rects []gui.Rect
	}{
		{"gap", []gui.Rect{{W: 16, H: 64}, {X: 32, W: 32, H: 64}}},
		{"overlap", []gui.Rect{{W: 48, H: 64}, {X: 32, W: 32, H: 64}}},
		{"duplicate", []gui.Rect{{W: 32, H: 64}, {W: 32, H: 64}, {X: 32, W: 32, H: 64}}},
		{"crossing product", []gui.Rect{{W: 32, H: 64}, {X: 32, W: 32, H: 64}, {X: 48, Y: 32, W: 32, H: 64}}},
		{"multiple tilings", []gui.Rect{{W: 16, H: 64}, {X: 16, W: 16, H: 64}, {X: 32, W: 16, H: 64}, {X: 48, W: 16, H: 64}, {X: 64, W: 16, H: 64}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := &gui.Window{Rect: gui.Rect{W: 128}, Gadgets: []gui.Gadget{{Kind: gui.KindPanel}}}
			var indices []int
			for _, r := range tc.rects {
				indices = append(indices, len(w.Gadgets))
				w.Gadgets = append(w.Gadgets, gui.Gadget{Kind: gui.KindButton, Active: 1, CommonAttribs: 4, Name: "product", Rect: r})
			}
			cells := (&retailBattleHUD{}).sidebarBuildCells(w, nil, 1, indices)
			if len(cells) != len(tc.rects) {
				t.Fatalf("ambiguous layout collapsed %d buttons into %d cells", len(tc.rects), len(cells))
			}
		})
	}
}

func TestCompositeBuildCellsKeepAdjacentFactoriesOnAuthoredGrid(t *testing.T) {
	// Three vertical pieces beside a four-piece square also admit squares
	// shifted across their boundary. Their complete two-column cover owns the
	// grouping, including when the source has an offset origin and tab row.
	w := &gui.Window{Rect: gui.Rect{W: 128}, OriginX: 9, OriginY: 128, Gadgets: []gui.Gadget{{Kind: gui.KindPanel}}}
	rects := []gui.Rect{
		{X: 16, Y: 27, W: 32, H: 64}, {Y: 27, W: 16, H: 64}, {X: 48, Y: 27, W: 16, H: 64},
		{X: 80, Y: 59, W: 32, H: 32}, {X: 112, Y: 27, W: 16, H: 64}, {X: 80, Y: 27, W: 32, H: 32}, {X: 64, Y: 27, W: 16, H: 64},
	}
	var indices []int
	for _, r := range rects {
		indices = append(indices, len(w.Gadgets))
		w.Gadgets = append(w.Gadgets, gui.Gadget{Kind: gui.KindButton, Active: 1, CommonAttribs: 4, Name: "product", Rect: r})
	}
	cells := (&retailBattleHUD{}).sidebarBuildCells(w, nil, 1, indices)
	if len(cells) != 2 || len(cells[0].products) != 3 || len(cells[1].products) != 4 {
		t.Fatalf("adjacent factories split: %+v", cells)
	}
	for n, cell := range cells {
		if cell.bounds != (gui.Rect{X: 9 + int32(n)*64, Y: 155, W: 64, H: 64}) {
			t.Fatalf("factory %d bounds=%+v", n, cell.bounds)
		}
		for _, product := range cell.products {
			r := w.PlacedRect(product.source.index)
			r.X, r.Y = r.X-cell.bounds.X, r.Y-cell.bounds.Y
			if product.rect != r {
				t.Fatalf("child shape changed: %+v want %+v", product.rect, r)
			}
		}
	}
}

// A mod that cannot fit the building into one 64x64 frame keeps every slot at
// the full click box and overlays the crops. The tiling still has to resolve,
// measured on the frames rather than on the click boxes.
// Four slots carrying the crops of one building tile a single 64x64 cell, so
// they become one button whose art is the composed building.
func TestMergeSplitButtonsComposesOneButton(t *testing.T) {
	w := &gui.Window{Gadgets: []gui.Gadget{
		{Kind: gui.KindButton, Name: "root"},
		{Kind: gui.KindButton, Name: "ARMSYW", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 0, Y: 0, W: 16, H: 64}},
		{Kind: gui.KindButton, Name: "ARMSYN", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 16, Y: 0, W: 32, H: 32}},
		{Kind: gui.KindButton, Name: "ARMSYE", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 48, Y: 0, W: 16, H: 64}},
		{Kind: gui.KindButton, Name: "ARMSY", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 16, Y: 32, W: 32, H: 32}},
	}}
	sizes := []struct{ w, h int }{{16, 64}, {32, 32}, {16, 64}, {32, 32}}
	values := []byte{11, 22, 33, 44}
	for n, s := range sizes {
		g := &w.Gadgets[1+n]
		pixels := make([]byte, s.w*s.h)
		for i := range pixels {
			pixels[i] = values[n]
		}
		g.ButtonArtResolved = true
		g.ButtonArt = &formats.GAFEntry{Name: g.Name, Frames: []formats.GAFFrameRef{{Frame: &formats.GAFFrame{Width: uint16(s.w), Height: uint16(s.h), Pixels: pixels}}}}
	}
	h := &retailBattleHUD{}
	h.mergeSplitButtons(w, nil)
	active := 0
	for _, g := range w.Gadgets {
		if g.Active != 0 {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("active gadgets = %d, want the merged button alone", active)
	}
	owner := w.Gadgets[4]
	if !owner.ButtonArtResolved || owner.ButtonArt == nil || len(owner.ButtonArt.Frames) != splitButtonStates {
		t.Fatalf("owner art = %+v, want a composed three-state entry", owner.ButtonArt)
	}
	if owner.Rect != (gui.Rect{X: 0, Y: 0, W: 64, H: 64}) {
		t.Fatalf("owner rect = %+v, want the merged 64x64 box", owner.Rect)
	}
	f := owner.ButtonArt.Frames[0].Frame
	if f == nil || f.Width != 64 || f.Height != 64 {
		t.Fatalf("composed frame = %+v, want 64x64", f)
	}
	for _, sample := range []struct {
		index int
		want  byte
		name  string
	}{
		{0, 11, "left strip"},
		{32, 22, "middle top"},
		{63, 33, "right strip"},
		{40*64 + 20, 44, "middle bottom"},
	} {
		if f.Pixels[sample.index] != sample.want || f.Transparent[sample.index] {
			t.Fatalf("%s pixel = %d, want %d", sample.name, f.Pixels[sample.index], sample.want)
		}
	}
}

// A north-south factory merges its two middle crops into one 32x64 piece and
// keeps 16x64 strips on either side; the three pieces still fill one cell and
// must merge into one button the same way the four-piece case does.
func TestMergeSplitButtonsHandlesThreePieces(t *testing.T) {
	w := &gui.Window{Gadgets: []gui.Gadget{
		{Kind: gui.KindButton, Name: "root"},
		// Button installs rewrite each slot to its own frame size, so the page
		// carries the crops themselves: 16x64 | 32x64 | 16x64.
		{Kind: gui.KindButton, Name: "ARMSYW", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 0, Y: 0, W: 16, H: 64}},
		{Kind: gui.KindButton, Name: "ARMSY", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 16, Y: 0, W: 32, H: 64}},
		{Kind: gui.KindButton, Name: "ARMSYE", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 48, Y: 0, W: 16, H: 64}},
	}}
	sizes := []struct{ w, h int }{{16, 64}, {32, 64}, {16, 64}}
	values := []byte{7, 8, 9}
	for n, s := range sizes {
		g := &w.Gadgets[1+n]
		pixels := make([]byte, s.w*s.h)
		for i := range pixels {
			pixels[i] = values[n]
		}
		g.ButtonArtResolved = true
		g.ButtonArt = &formats.GAFEntry{Name: g.Name, Frames: []formats.GAFFrameRef{{Frame: &formats.GAFFrame{Width: uint16(s.w), Height: uint16(s.h), Pixels: pixels}}}}
	}
	h := &retailBattleHUD{}
	h.mergeSplitButtons(w, nil)
	owner := w.Gadgets[2]
	if owner.Rect != (gui.Rect{X: 0, Y: 0, W: 64, H: 64}) {
		t.Fatalf("owner rect = %+v, want the merged 64x64 box", owner.Rect)
	}
	f := owner.ButtonArt.Frames[0].Frame
	if f == nil || f.Width != 64 || f.Height != 64 {
		t.Fatalf("composed frame = %+v, want 64x64", f)
	}
	for _, sample := range []struct {
		index int
		want  byte
		name  string
	}{
		{0, 7, "west strip"},
		{32, 8, "middle block"},
		{63, 9, "east strip"},
	} {
		if f.Pixels[sample.index] != sample.want {
			t.Fatalf("%s pixel = %d, want %d", sample.name, f.Pixels[sample.index], sample.want)
		}
	}
	if w.Gadgets[1].Active != 0 || w.Gadgets[3].Active != 0 {
		t.Fatal("the two side strips must leave the page")
	}
}

// Repeating one unit code across the crops must not turn the owner into a crop
// itself, which would leave the page with no live button.
func TestSidebarTileMembersKeepsOwnerWithRepeatedName(t *testing.T) {
	window := &gui.Window{Gadgets: []gui.Gadget{
		{Name: "ARMSYE", CommonAttribs: 4, Rect: gui.Rect{X: 0, Y: 0, W: 64, H: 64}},
		{Name: "ARMSYE", CommonAttribs: 4, Rect: gui.Rect{X: 48, Y: 0, W: 64, H: 64}},
	}}
	if members := sidebarTileMembers(window); members["armsye"] {
		t.Fatalf("members = %v, want the repeated owner kept live", members)
	}
}

// A split whose crops keep their authored 64x64 click boxes is measured by the
// frames they draw, so the compass family still folds into one button even
// though the rectangles overlap.
func TestMergeSplitButtonsFoldsCompassFamily(t *testing.T) {
	w := &gui.Window{Gadgets: []gui.Gadget{
		{Kind: gui.KindButton, Name: "root"},
		{Kind: gui.KindButton, Name: "ARMSYW", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 0, Y: 0, W: 64, H: 64}},
		{Kind: gui.KindButton, Name: "ARMSYN", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 16, Y: 0, W: 64, H: 64}},
		{Kind: gui.KindButton, Name: "ARMSYE", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 48, Y: 0, W: 64, H: 64}},
		{Kind: gui.KindButton, Name: "ARMSY", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 16, Y: 32, W: 64, H: 64}},
	}}
	sizes := []struct{ w, h int }{{16, 64}, {32, 32}, {16, 64}, {32, 32}}
	for n, s := range sizes {
		g := &w.Gadgets[1+n]
		pixels := make([]byte, s.w*s.h)
		for i := range pixels {
			pixels[i] = byte(n + 1)
		}
		g.ButtonArtResolved = true
		g.ButtonArt = &formats.GAFEntry{Name: g.Name, Frames: []formats.GAFFrameRef{{Frame: &formats.GAFFrame{Width: uint16(s.w), Height: uint16(s.h), Pixels: pixels}}}}
	}
	h := &retailBattleHUD{}
	if !h.mergeSplitButtons(w, nil) {
		t.Fatal("compass family not folded")
	}
	active := 0
	for _, g := range w.Gadgets {
		if g.Active != 0 {
			active++
		}
	}
	if active != 1 { // the one building; the test root carries no Active word
		t.Fatalf("active gadgets = %d, want the merged button alone", active)
	}
	if w.Gadgets[4].Name != "ARMSY" || w.Gadgets[4].Active == 0 {
		t.Fatalf("owner = %q active=%d, want ARMSY kept", w.Gadgets[4].Name, w.Gadgets[4].Active)
	}
	if r := w.Gadgets[4].Rect; r != (gui.Rect{X: 0, Y: 0, W: 64, H: 64}) {
		t.Fatalf("owner rect = %+v, want the merged 64x64 box at the cell origin", r)
	}
	f := w.Gadgets[4].ButtonArt.Frames[0].Frame
	if f.Width != 64 || f.Height != 64 {
		t.Fatalf("composed frame = %dx%d, want 64x64", f.Width, f.Height)
	}
	for _, sample := range []struct {
		index int
		want  byte
	}{
		{0, 1},
		{32, 2},
		{63, 3},
		{(32)*64 + 32, 4},
	} {
		if f.Pixels[sample.index] != sample.want {
			t.Fatalf("pixel %d = %d, want %d", sample.index, f.Pixels[sample.index], sample.want)
		}
	}
}

// The middle piece of a three-piece split may carry a cleared product word
// (commonattribs=0) and still be the family's own name. It must join the
// family, own it, and come out as one whole button.
func TestMergeSplitButtonsFoldsClearedProductWord(t *testing.T) {
	w := &gui.Window{Gadgets: []gui.Gadget{
		{Kind: gui.KindButton, Name: "root"},
		{Kind: gui.KindButton, Name: "ARMHPW", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 64, Y: 64, W: 64, H: 64}},
		{Kind: gui.KindButton, Name: "ARMHP", Active: 1, Rect: gui.Rect{X: 80, Y: 64, W: 64, H: 64}},
		{Kind: gui.KindButton, Name: "ARMHPE", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 112, Y: 64, W: 64, H: 64}},
	}}
	sizes := []struct{ w, h int }{{16, 64}, {32, 64}, {16, 64}}
	for n, s := range sizes {
		g := &w.Gadgets[1+n]
		pixels := make([]byte, s.w*s.h)
		for i := range pixels {
			pixels[i] = byte(n + 1)
		}
		g.ButtonArtResolved = true
		g.ButtonArt = &formats.GAFEntry{Name: g.Name, Frames: []formats.GAFFrameRef{{Frame: &formats.GAFFrame{Width: uint16(s.w), Height: uint16(s.h), Pixels: pixels}}}}
	}
	h := &retailBattleHUD{}
	if !h.mergeSplitButtons(w, nil) {
		t.Fatal("three-piece split with a cleared product word not folded")
	}
	owner := w.Gadgets[2]
	if owner.Active == 0 || owner.CommonAttribs&4 == 0 {
		t.Fatalf("owner active=%d attribs=%d, want the one live product slot", owner.Active, owner.CommonAttribs)
	}
	if r := owner.Rect; r != (gui.Rect{X: 64, Y: 64, W: 64, H: 64}) {
		t.Fatalf("owner rect = %+v, want the 64x64 cell", r)
	}
	f := owner.ButtonArt.Frames[0].Frame
	if f.Width != 64 || f.Height != 64 {
		t.Fatalf("composed frame = %dx%d, want 64x64", f.Width, f.Height)
	}
	for _, sample := range []struct {
		index int
		want  byte
	}{
		{0, 1},
		{16, 2},
		{48, 3},
	} {
		if f.Pixels[sample.index] != sample.want {
			t.Fatalf("pixel %d = %d, want %d", sample.index, f.Pixels[sample.index], sample.want)
		}
	}
	if w.Gadgets[1].Active != 0 || w.Gadgets[3].Active != 0 {
		t.Fatal("the outer pieces must leave the page")
	}
}

// Broken pieces - a gap or overlapping crops - still fold into one button when
// the mod ships no whole art, so the page never shows one building twice.
func TestMergeSplitButtonsFoldsBrokenPiecesToOneButton(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rects []gui.Rect
		sizes []struct{ w, h int }
	}{
		{
			// The east piece is shorter than the cell, so the right edge is a hole.
			name:  "gap",
			rects: []gui.Rect{{X: 0, Y: 0, W: 64, H: 64}, {X: 16, Y: 0, W: 64, H: 64}, {X: 48, Y: 0, W: 64, H: 64}},
			sizes: []struct{ w, h int }{{16, 64}, {32, 64}, {16, 32}},
		},
		{
			// The east piece sits on top of the middle one.
			name:  "overlap",
			rects: []gui.Rect{{X: 0, Y: 0, W: 64, H: 64}, {X: 16, Y: 0, W: 64, H: 64}, {X: 32, Y: 0, W: 64, H: 64}},
			sizes: []struct{ w, h int }{{16, 64}, {32, 64}, {16, 64}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &gui.Window{Gadgets: []gui.Gadget{
				{Kind: gui.KindButton, Name: "root"},
				{Kind: gui.KindButton, Name: "ARMSYW", CommonAttribs: 4, Active: 1, Rect: tc.rects[0]},
				{Kind: gui.KindButton, Name: "ARMSY", CommonAttribs: 4, Active: 1, Rect: tc.rects[1]},
				{Kind: gui.KindButton, Name: "ARMSYE", CommonAttribs: 4, Active: 1, Rect: tc.rects[2]},
			}}
			for n, s := range tc.sizes {
				g := &w.Gadgets[1+n]
				pixels := make([]byte, s.w*s.h)
				for i := range pixels {
					pixels[i] = byte(n + 1)
				}
				g.ButtonArtResolved = true
				g.ButtonArt = &formats.GAFEntry{Name: g.Name, Frames: []formats.GAFFrameRef{{Frame: &formats.GAFFrame{Width: uint16(s.w), Height: uint16(s.h), Pixels: pixels}}}}
			}
			h := &retailBattleHUD{}
			if !h.mergeSplitButtons(w, nil) {
				t.Fatal("broken pieces not folded")
			}
			active := 0
			for _, g := range w.Gadgets {
				if g.Active != 0 {
					active++
				}
			}
			if active != 1 {
				t.Fatalf("active gadgets = %d, want one button", active)
			}
			if r := w.Gadgets[2].Rect; r.W != 64 || r.H != 64 {
				t.Fatalf("owner rect = %+v, want the 64x64 cell", r)
			}
		})
	}
}

// A big building may ship its icon across three cells: 32x192 | 64x96 | 32x192
// tiles one 128x192 picture. The merged button still occupies one 64x64 slot
// and its art keeps the authored size.
func TestMergeSplitButtonsComposesTallIcon(t *testing.T) {
	w := &gui.Window{Gadgets: []gui.Gadget{
		{Kind: gui.KindButton, Name: "root"},
		{Kind: gui.KindButton, Name: "ARMULABW", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 0, Y: 0, W: 64, H: 64}},
		{Kind: gui.KindButton, Name: "ARMULABN", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 32, Y: 0, W: 64, H: 64}},
		{Kind: gui.KindButton, Name: "ARMULABE", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 96, Y: 0, W: 64, H: 64}},
		{Kind: gui.KindButton, Name: "ARMULAB", CommonAttribs: 4, Active: 1, Rect: gui.Rect{X: 32, Y: 96, W: 64, H: 64}},
	}}
	sizes := []struct{ w, h int }{{32, 192}, {64, 96}, {32, 192}, {64, 96}}
	for n, s := range sizes {
		g := &w.Gadgets[1+n]
		pixels := make([]byte, s.w*s.h)
		for i := range pixels {
			pixels[i] = byte(n + 1)
		}
		g.ButtonArtResolved = true
		g.ButtonArt = &formats.GAFEntry{Name: g.Name, Frames: []formats.GAFFrameRef{{Frame: &formats.GAFFrame{Width: uint16(s.w), Height: uint16(s.h), Pixels: pixels}}}}
	}
	// The tall pieces sit at y=0..192, so the middle piece is the only one that
	// reaches the lower half.
	w.Gadgets[2].Rect.Y = 0
	h := &retailBattleHUD{}
	if !h.mergeSplitButtons(w, nil) {
		t.Fatal("tall icon not folded")
	}
	owner := w.Gadgets[4]
	if owner.Active == 0 {
		t.Fatal("owner left the page")
	}
	if r := owner.Rect; r.W != 64 || r.H != 64 {
		t.Fatalf("owner rect = %+v, want one 64x64 slot", r)
	}
	f := owner.ButtonArt.Frames[0].Frame
	if f.Width != 128 || f.Height != 192 {
		t.Fatalf("composed frame = %dx%d, want 128x192", f.Width, f.Height)
	}
	if f.Pixels[0] != 1 {
		t.Fatalf("west pixel = %d, want the west piece", f.Pixels[0])
	}
}
