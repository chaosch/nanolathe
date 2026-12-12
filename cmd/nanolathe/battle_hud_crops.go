package main

import (
	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/gui"
	"strings"
)

// splitButtonStates is the button frame count retail GUI art carries: normal,
// pressed and disabled, in that order.
const splitButtonStates = 3

// mergeSplitButtons folds the product slots of a split building into one
// 64x64 button. A mod that can no longer fit the building into one frame
// authors the art as crops and overlays the slots so the crops land side by
// side; the page, the hit test and the product list then each count four
// buttons for one building. The host merges the slots at window build time and
// hands the surviving button composed art, so everything downstream sees one
// button while the drawn pixels stay the author's own.
func (h *retailBattleHUD) mergeSplitButtons(w *gui.Window, art *formats.GAF) bool {
	if w == nil {
		return false
	}
	var tiles []sidebarButtonTile
	for i, g := range w.Gadgets {
		if i == 0 || g.Active == 0 || g.Kind != gui.KindButton || g.CommonAttribs&4 == 0 || sidebarEmptySlot(g.Name) {
			continue
		}
		r := w.PlacedRect(i)
		// Measure the drawn frame, not the click box: a button install rewrites
		// the rectangle to the frame size, and a crop only tiles the cell when
		// its pixels do.
		if _, sourceArt := h.sidebarSource(w, i, art); true {
			if f := h.gadgetButtonFrame(g, sourceArt, 0, 0, false); f != nil && f.Width > 0 && f.Height > 0 {
				r.W, r.H = int32(f.Width), int32(f.Height)
			}
		}
		tiles = append(tiles, sidebarButtonTile{index: i, name: g.Name, rect: r})
	}
	if len(tiles) < 2 {
		return false
	}
	// Only the compass family folds. A page may legitimately show four child
	// buttons inside one cell for four different products, and that tiling must
	// survive; a split building is the case where the slots name one unit.
	return h.mergeSplitFamilies(w, art, tiles)
}

// sidebarButtonTile is one product slot measured by the frame it draws.
type sidebarButtonTile struct {
	index int
	name  string
	rect  gui.Rect
}

// mergeSplitFamilies folds every slot whose unit code is a longer spelling of
// another slot on the same page. A mod that runs out of room for one building
// ships its art as crops named after the unit with a compass suffix (ARMSY plus
// ARMSYN/ARMSYE/ARMSYW), and the page then paints four buttons for one
// building. The shortest code owns the merged button.
func (h *retailBattleHUD) mergeSplitFamilies(w *gui.Window, art *formats.GAF, tiles []sidebarButtonTile) bool {
	present := make(map[string]bool, len(tiles))
	for _, t := range tiles {
		present[strings.ToLower(t.name)] = true
	}
	families := make(map[string][]int)
	for _, t := range tiles {
		code := strings.ToLower(t.name)
		// The nearest shorter code wins: ARMSYN belongs to ARMSY, not to ARMS.
		for cut := 1; cut <= 2; cut++ {
			if len(code) <= cut {
				break
			}
			if parent := code[:len(code)-cut]; present[parent] {
				families[parent] = append(families[parent], t.index)
				break
			}
		}
	}
	for parent := range families {
		// The owner names the family but carries no suffix, so nothing above
		// filed it; it belongs to its own family.
		for _, t := range tiles {
			if strings.ToLower(t.name) == parent {
				families[parent] = append([]int{t.index}, families[parent]...)
				break
			}
		}
	}
	merged := false
	for parent, members := range families {
		if len(members) < 2 {
			continue
		}
		// The owner is the family's own name; the crops leave the page.
		owner := -1
		for _, i := range members {
			if strings.EqualFold(w.Gadgets[i].Name, parent) {
				owner = i
				break
			}
		}
		if owner < 0 {
			owner = members[0]
		}
		bounds := splitClusterBounds(tiles, members)
		if bounds.W <= 0 || bounds.W > 64 || bounds.H <= 0 || bounds.H > 64 {
			continue
		}
		cluster := append([]int{owner}, members...)
		if h.mergeSplitClusterAt(w, art, dedupeInts(cluster), gui.Rect{X: bounds.X, Y: bounds.Y, W: 64, H: 64}) {
			merged = true
		}
	}
	return merged
}

// splitClusterBounds is the union of the slots' measured rectangles.
func splitClusterBounds(tiles []sidebarButtonTile, members []int) gui.Rect {
	rects := make(map[int]gui.Rect, len(tiles))
	for _, t := range tiles {
		rects[t.index] = t.rect
	}
	var out gui.Rect
	for n, i := range members {
		r := rects[i]
		if n == 0 {
			out = r
			continue
		}
		if r.X < out.X {
			out.W += out.X - r.X
			out.X = r.X
		}
		if r.Y < out.Y {
			out.H += out.Y - r.Y
			out.Y = r.Y
		}
		if r.X+r.W > out.X+out.W {
			out.W = r.X + r.W - out.X
		}
		if r.Y+r.H > out.Y+out.H {
			out.H = r.Y + r.H - out.Y
		}
	}
	return out
}

func dedupeInts(values []int) []int {
	seen := make(map[int]bool, len(values))
	out := values[:0]
	for _, v := range values {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// mergeSplitCluster composes one cluster's crops and keeps its shortest unit
// code, the same owner the facing and radial rules pick.
func (h *retailBattleHUD) mergeSplitClusterAt(w *gui.Window, art *formats.GAF, cluster []int, bounds gui.Rect) bool {
	owner := cluster[0]
	for _, i := range cluster {
		if len(w.Gadgets[i].Name) < len(w.Gadgets[owner].Name) {
			owner = i
		}
	}
	entry, ok := h.composeSplitButton(w, art, cluster)
	if !ok {
		return false
	}
	g := &w.Gadgets[owner]
	entry.Name = g.Name
	g.ButtonArt, g.ButtonArtResolved, g.ExternalArtResolved = entry, true, false
	// The merged button owns the whole cell, so it sits at the cell's origin:
	// the authored xpos/ypos of the crops collapses to 0,0 the way a single-slot
	// building is authored.
	g.Rect = gui.Rect{X: bounds.X - w.OriginX, Y: bounds.Y - w.OriginY, W: bounds.W, H: bounds.H, RawX: 0, RawY: 0}
	for _, i := range cluster {
		if i != owner {
			// An inactive gadget paints nothing, takes no click and enters no
			// product list, so the three crops leave every path at once.
			w.Gadgets[i].Active = 0
		}
	}
	return true
}

// composeSplitButton tiles the crops into one 64x64 entry, one frame per
// button state, and returns the rectangle the merged button occupies. Each
// crop is read through the same frame resolution the painter uses, so the
// composed button shows exactly the pixels the page drew before the merge.
func (h *retailBattleHUD) composeSplitButton(w *gui.Window, art *formats.GAF, cluster []int) (*formats.GAFEntry, bool) {
	type crop struct {
		gadget gui.Gadget
		art    *formats.GAF
		x, y   int32
		w, h   int32
	}
	var crops []crop
	var minX, minY, maxX, maxY int32
	for n, i := range cluster {
		g := w.Gadgets[i]
		_, sourceArt := h.sidebarSource(w, i, art)
		f := h.gadgetButtonFrame(g, sourceArt, 0, 0, false)
		if f == nil || f.Width == 0 || f.Height == 0 {
			return nil, false
		}
		r := w.PlacedRect(i)
		cw, ch := int32(f.Width), int32(f.Height)
		crops = append(crops, crop{g, sourceArt, r.X, r.Y, cw, ch})
		if n == 0 {
			minX, minY, maxX, maxY = r.X, r.Y, r.X+cw, r.Y+ch
			continue
		}
		minX, minY = min(minX, r.X), min(minY, r.Y)
		maxX, maxY = max(maxX, r.X+cw), max(maxY, r.Y+ch)
	}
	width, height := maxX-minX, maxY-minY
	if width <= 0 || height <= 0 || width > 64 || height > 64 {
		return nil, false
	}
	frames := make([]formats.GAFFrameRef, 0, splitButtonStates)
	for state := 0; state < splitButtonStates; state++ {
		canvas := &formats.GAFFrame{
			Width:       uint16(width),
			Height:      uint16(height),
			ColorKey:    9,
			Pixels:      make([]byte, int(width)*int(height)),
			Transparent: make([]bool, int(width)*int(height)),
		}
		for i := range canvas.Transparent {
			canvas.Transparent[i] = true
		}
		for _, c := range crops {
			f := h.gadgetButtonFrame(c.gadget, c.art, splitButtonDown(state), 0, splitButtonGrey(state))
			if f == nil {
				continue
			}
			tileCrop(canvas, f, int(c.x-minX), int(c.y-minY))
		}
		frames = append(frames, formats.GAFFrameRef{Frame: canvas})
	}
	return &formats.GAFEntry{Name: w.Gadgets[cluster[0]].Name, Frames: frames}, true
}

// splitButtonDown and splitButtonGrey map a button state onto the painter's
// press and grey inputs: normal, pressed, disabled.
func splitButtonDown(state int) int {
	if state == 1 {
		return 1
	}
	return 0
}

func splitButtonGrey(state int) bool {
	return state == 2
}

// tileCrop copies one crop's pixels into the button canvas, skipping the
// source's transparent pixels so the crops compose without seams.
func tileCrop(canvas, src *formats.GAFFrame, ox, oy int) {
	if canvas == nil || src == nil || len(src.Pixels) == 0 {
		return
	}
	sw, sh := int(src.Width), int(src.Height)
	cw, ch := int(canvas.Width), int(canvas.Height)
	for y := 0; y < sh; y++ {
		dy := oy + y
		if dy < 0 || dy >= ch {
			continue
		}
		for x := 0; x < sw; x++ {
			dx := ox + x
			if dx < 0 || dx >= cw {
				continue
			}
			si, di := y*sw+x, dy*cw+dx
			if si >= len(src.Pixels) {
				continue
			}
			if cropTransparent(src, si) {
				continue
			}
			canvas.Pixels[di] = src.Pixels[si]
			canvas.Transparent[di] = false
		}
	}
}

// cropTransparent reports whether one source pixel is a hole. Decoded frames
// carry an explicit mask; raw frames fall back to the colour key.
func cropTransparent(f *formats.GAFFrame, index int) bool {
	if index < len(f.Transparent) {
		return f.Transparent[index]
	}
	return f.Pixels[index] == f.ColorKey
}
