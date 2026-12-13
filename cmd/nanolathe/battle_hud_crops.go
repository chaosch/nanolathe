package main

import (
	"strings"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/gui"
)

// Split-button recovery.
//
// A mod can run out of room for one building's 64x64 button and ship the art as
// pieces: several buttons on one page, each holding one piece, laid out so the
// pieces land side by side. The retail window then shows one building as two,
// three or four buttons, and the host has to fold them back.
//
// Two signals decide that a set of slots is one button, because a mod may get
// either of them wrong:
//
//   - the unit code: one slot names the unit and the others add a compass
//     suffix (ARMSY with ARMSYN/ARMSYE/ARMSYW). This survives a cleared product
//     word on the middle piece.
//   - the tiling: the drawn frames' areas add up to one 64x64 cell, no two
//     overlap, and all of them sit inside that cell. This survives codes that
//     do not spell the same unit.
//
// Only a compass family is folded. Four different products inside one cell are
// a legitimate composite the page may author, and that layout has to survive.
//
// The tiling then grades the family, and the grade picks the repair:
//
//   - exact: the pieces cover the cell, so their pixels tile into one
//     three-state button and the rest leave the page.
//   - gap or overlap: the shipped pieces are broken. The host prefers the
//     unit's whole art when it exists, and otherwise still folds the pieces
//     into one button rather than showing one building as several.
//   - anything that does not fit one cell is not one button, and the page is
//     left alone.

// splitButtonStates is the button frame count retail GUI art carries: normal,
// pressed and disabled, in that order.
const splitButtonStates = 3

// splitMaxCell bounds how large one cropped button may be authored. A building
// icon is 64x64; a mod that draws a bigger icon for a big building splits it
// across at most three cells a side, and anything larger is not one button.
const splitMaxCell = 192

// splitFit grades a family's pieces against the 64x64 cell they claim.
type splitFit int

const (
	// splitFitRejected means the pieces do not describe one cell.
	splitFitRejected splitFit = iota
	// splitFitExact means the pieces cover the cell exactly.
	splitFitExact
	// splitFitGap means the pieces leave a hole in the cell.
	splitFitGap
	// splitFitOverlap means two pieces claim the same pixels.
	splitFitOverlap
)

// sidebarButtonTile is one product slot measured by the frame it draws.
type sidebarButtonTile struct {
	index int
	name  string
	rect  gui.Rect
}

// mergeSplitButtons folds the slots of a split building into one 64x64 button.
// It runs after the window's button art is installed, so the slot rectangles it
// measures are the frames the page would paint, not the authored click boxes.
func (h *retailBattleHUD) mergeSplitButtons(w *gui.Window, art *formats.GAF) bool {
	tiles := h.splitButtonTiles(w, art)
	if len(tiles) < 2 {
		return false
	}
	return h.mergeSplitFamilies(w, art, tiles)
}

// splitButtonTiles measures every product slot by the frame it draws.
func (h *retailBattleHUD) splitButtonTiles(w *gui.Window, art *formats.GAF) []sidebarButtonTile {
	if w == nil {
		return nil
	}
	names := make(map[string]bool, len(w.Gadgets))
	for i, g := range w.Gadgets {
		if i == 0 || g.Active == 0 || g.Kind != gui.KindButton || sidebarEmptySlot(g.Name) {
			continue
		}
		names[strings.ToLower(g.Name)] = true
	}
	var tiles []sidebarButtonTile
	for i, g := range w.Gadgets {
		if i == 0 || g.Active == 0 || g.Kind != gui.KindButton || sidebarEmptySlot(g.Name) {
			continue
		}
		// The product word is the usual marker, but one shipped page leaves it
		// clear on the middle piece. A slot that names a real unit, or that the
		// page's own compass variants build on, is a product slot either way.
		if g.CommonAttribs&4 == 0 && !h.pageProductName(g.Name) && !variantBaseOnPage(strings.ToLower(g.Name), names) {
			continue
		}
		r := w.PlacedRect(i)
		// Measure the drawn frame, not the click box: a button install rewrites
		// the rectangle to the frame size, and a piece only tiles the cell when
		// its pixels do.
		_, sourceArt := h.sidebarSource(w, i, art)
		if f := h.gadgetButtonFrame(g, sourceArt, 0, 0, false); f != nil && f.Width > 0 && f.Height > 0 {
			r.W, r.H = int32(f.Width), int32(f.Height)
		}
		tiles = append(tiles, sidebarButtonTile{index: i, name: g.Name, rect: r})
	}
	return tiles
}

// mergeSplitFamilies groups the page's slots by unit code and folds each family
// that describes one button.
func (h *retailBattleHUD) mergeSplitFamilies(w *gui.Window, art *formats.GAF, tiles []sidebarButtonTile) bool {
	present := make(map[string]bool, len(tiles))
	for _, t := range tiles {
		present[strings.ToLower(t.name)] = true
	}
	known := func(key string) bool {
		if present[key] {
			return true
		}
		// A page may list a variant without its base; the catalog still knows
		// the base is a real unit, and that is enough to pair them.
		return h.pageProductName(key)
	}
	families := make(map[string][]int)
	for _, t := range tiles {
		code := strings.ToLower(t.name)
		family, direction := splitFacingCode(code, known)
		if direction == 0 {
			// The base names its own family.
			family = code
		}
		families[family] = append(families[family], t.index)
	}
	merged := false
	for parent, members := range families {
		// Two records may carry the same unit code on purpose; a repeated name
		// is a duplicated slot, never a crop of another spelling.
		distinct := make(map[string]bool, len(members))
		for _, i := range members {
			distinct[strings.ToLower(w.Gadgets[i].Name)] = true
		}
		if len(distinct) < 2 {
			continue
		}
		owner := h.splitFamilyOwner(w, parent, members)
		cluster := dedupeInts(append([]int{owner}, members...))
		if allWholeButtons(tiles, members) {
			// Every slot already draws a whole 64x64 button: the family is one
			// button per exit, not one cropped button.
			if h.foldSplitVariants(w, owner, cluster) {
				merged = true
			}
			continue
		}
		fit, bounds := classifySplitCluster(tiles, members)
		if fit == splitFitRejected {
			continue
		}
		if fit != splitFitExact {
			// Broken pieces: the unit's whole button is the honest repair.
			if h.replaceSplitCluster(w, owner, cluster, bounds) {
				merged = true
				continue
			}
		}
		if h.mergeSplitClusterAt(w, art, owner, cluster, bounds) {
			merged = true
		}
	}
	return merged
}

// allWholeButtons reports whether every member already draws a complete 64x64
// button, which makes the family a set of exits rather than one cropped button.
func allWholeButtons(tiles []sidebarButtonTile, members []int) bool {
	rects := make(map[int]gui.Rect, len(tiles))
	for _, t := range tiles {
		rects[t.index] = t.rect
	}
	for _, i := range members {
		r := rects[i]
		if r.W != 64 || r.H != 64 {
			return false
		}
	}
	return true
}

// foldSplitVariants keeps the base slot and takes the other exits off the page.
// Each exit owns a complete button, so the survivor keeps its own art.
func (h *retailBattleHUD) foldSplitVariants(w *gui.Window, owner int, cluster []int) bool {
	if owner < 0 || owner >= len(w.Gadgets) {
		return false
	}
	g := &w.Gadgets[owner]
	g.Active = 1
	g.CommonAttribs |= 4
	if g.Rect.W != 64 || g.Rect.H != 64 {
		g.Rect = gui.Rect{X: g.Rect.X, Y: g.Rect.Y, W: 64, H: 64, RawX: 0, RawY: 0}
	}
	h.retireSplitPieces(w, owner, cluster)
	return true
}

// splitFamilyOwner picks the slot that names the family, falling back to the
// shortest code. A cleared product word on the middle piece must not cost the
// family its own name.
func (h *retailBattleHUD) splitFamilyOwner(w *gui.Window, parent string, members []int) int {
	owner := members[0]
	for _, i := range members {
		if strings.EqualFold(w.Gadgets[i].Name, parent) {
			return i
		}
		if len(w.Gadgets[i].Name) < len(w.Gadgets[owner].Name) {
			owner = i
		}
	}
	return owner
}

// classifySplitCluster grades a family's measured pieces against the 64x64 cell
// they claim and returns the cell's rectangle.
func classifySplitCluster(tiles []sidebarButtonTile, members []int) (splitFit, gui.Rect) {
	rects := make(map[int]gui.Rect, len(tiles))
	for _, t := range tiles {
		rects[t.index] = t.rect
	}
	bounds := splitClusterBounds(tiles, members)
	if bounds.W <= 0 || bounds.H <= 0 || bounds.W > splitMaxCell || bounds.H > splitMaxCell {
		return splitFitRejected, gui.Rect{}
	}
	area := int64(0)
	for _, i := range members {
		r := rects[i]
		if r.W <= 0 || r.H <= 0 {
			return splitFitRejected, gui.Rect{}
		}
		area += int64(r.W) * int64(r.H)
	}
	for a := 0; a < len(members); a++ {
		for b := a + 1; b < len(members); b++ {
			if sidebarRectsOverlap(rects[members[a]], rects[members[b]]) {
				return splitFitOverlap, bounds
			}
		}
	}
	if cover := int64(bounds.W) * int64(bounds.H); area < cover {
		return splitFitGap, bounds
	}
	return splitFitExact, bounds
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

// variantBaseOnPage reports whether the page ships a compass variant of name,
// which makes name the family's own base even without a product word.
func variantBaseOnPage(name string, names map[string]bool) bool {
	for other := range names {
		if other == name {
			continue
		}
		if len(other) == len(name)+1 && strings.HasPrefix(other, name) && facingDirection(other[len(other)-1]) {
			return true
		}
		if len(other) == len(name)+2 && strings.HasPrefix(other, name+"_") && facingDirection(other[len(other)-1]) {
			return true
		}
	}
	return false
}

// pageProductName reports whether a slot names a real unit even when its
// product word is clear.
func (h *retailBattleHUD) pageProductName(name string) bool {
	if h == nil || h.cat == nil || name == "" {
		return false
	}
	def, ok := h.cat.Unit(name)
	return ok && def != nil
}

// mergeSplitClusterAt composes one family's pieces into a single button on the
// owner slot and lets the other pieces leave the page.
func (h *retailBattleHUD) mergeSplitClusterAt(w *gui.Window, art *formats.GAF, owner int, cluster []int, bounds gui.Rect) bool {
	entry, ok := h.composeSplitButton(w, art, cluster, bounds)
	if !ok {
		return false
	}
	g := &w.Gadgets[owner]
	// The merged button is the page's product slot, whatever word the mod left
	// on the piece that holds the shortest code.
	g.CommonAttribs |= 4
	entry.Name = g.Name
	g.ButtonArt, g.ButtonArtResolved, g.ExternalArtResolved = entry, true, false
	// The merged button owns the whole cell, so it sits at the cell's origin:
	// the authored xpos/ypos of the pieces collapses to 0,0 the way a
	// single-slot building is authored.
	g.Rect = gui.Rect{X: bounds.X - w.OriginX, Y: bounds.Y - w.OriginY, W: 64, H: 64, RawX: 0, RawY: 0}
	h.retireSplitPieces(w, owner, cluster)
	return true
}

// replaceSplitCluster repairs broken pieces with the unit's whole button art.
// When the mod ships no whole art the caller falls back to folding the pieces.
func (h *retailBattleHUD) replaceSplitCluster(w *gui.Window, owner int, cluster []int, bounds gui.Rect) bool {
	whole := h.splitWholeArt(w.Gadgets[owner].Name)
	if whole == nil {
		return false
	}
	g := &w.Gadgets[owner]
	g.CommonAttribs |= 4
	g.ButtonArt, g.ButtonArtResolved, g.ExternalArtResolved = whole, true, false
	g.ArtFrame = 0
	g.Rect = gui.Rect{X: bounds.X - w.OriginX, Y: bounds.Y - w.OriginY, W: 64, H: 64, RawX: 0, RawY: 0}
	h.retireSplitPieces(w, owner, cluster)
	return true
}

// retireSplitPieces takes the non-owner pieces off the page. An inactive gadget
// paints nothing, takes no click and enters no product list, so the pieces
// leave every path at once.
func (h *retailBattleHUD) retireSplitPieces(w *gui.Window, owner int, cluster []int) {
	for _, i := range cluster {
		if i != owner {
			w.Gadgets[i].Active = 0
		}
	}
}

// splitWholeArt is the unit's own button bank: anims/<unit>_gadget.gaf, the
// entry the builder uses for a product that fits one frame.
func (h *retailBattleHUD) splitWholeArt(unit string) *formats.GAFEntry {
	bank := h.generatedProductGAF(unit)
	if bank == nil {
		return nil
	}
	entry, ok := bank.Find(unit)
	if !ok || entry == nil || len(entry.Frames) == 0 {
		return nil
	}
	return entry
}

// composeSplitButton tiles the pieces into one 64x64 entry, one frame per
// button state. Each piece is read through the same frame resolution the
// painter uses, so the composed button shows exactly the pixels the page drew
// before the merge.
func (h *retailBattleHUD) composeSplitButton(w *gui.Window, art *formats.GAF, cluster []int, bounds gui.Rect) (*formats.GAFEntry, bool) {
	var pieces []splitPiece
	for _, i := range cluster {
		g := w.Gadgets[i]
		_, sourceArt := h.sidebarSource(w, i, art)
		f := h.gadgetButtonFrame(g, sourceArt, 0, 0, false)
		if f == nil || f.Width == 0 || f.Height == 0 {
			return nil, false
		}
		r := w.PlacedRect(i)
		pieces = append(pieces, splitPiece{g, sourceArt, r.X - bounds.X, r.Y - bounds.Y})
	}
	frames := make([]formats.GAFFrameRef, 0, splitButtonStates)
	for state := 0; state < splitButtonStates; state++ {
		canvas, ok := h.splitButtonCanvas(pieces, bounds, state)
		if !ok {
			return nil, false
		}
		frames = append(frames, formats.GAFFrameRef{Frame: canvas})
	}
	return &formats.GAFEntry{Name: w.Gadgets[cluster[0]].Name, Frames: frames}, true
}

// splitPiece is one crop placed in the button cell.
type splitPiece struct {
	gadget gui.Gadget
	art    *formats.GAF
	x, y   int32
}

// splitButtonCanvas paints one button state: every piece at its offset in the
// 64x64 cell, so the result matches what the page drew before the merge.
func (h *retailBattleHUD) splitButtonCanvas(pieces []splitPiece, bounds gui.Rect, state int) (*formats.GAFFrame, bool) {
	width, height := bounds.W, bounds.H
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
	for _, p := range pieces {
		f := h.gadgetButtonFrame(p.gadget, p.art, splitButtonDown(state), 0, splitButtonGrey(state))
		if f == nil {
			continue
		}
		tileCrop(canvas, f, int(p.x), int(p.y))
	}
	return canvas, true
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

// tileCrop copies one piece's pixels into the button canvas, skipping the
// source's transparent pixels so the pieces compose without seams.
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
