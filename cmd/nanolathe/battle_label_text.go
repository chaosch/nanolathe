package main

// The in-game label face draws two things that should look like one another:
// the chat line a player types and the label that line puts on the ground.
//
// The face is tiny, the only in-game face whose texels are a plain coverage
// mask: a texel is either ink or nothing. That is what lets a label carry the
// owner's seat colour, which the pre-rendered faces (small, normal) cannot —
// their texels already hold the grey levels the line was meant to have, so
// tinting them would flatten the whole line to one palette entry.
//
// A tiny label is drawn blown up by a whole number of pixels so it stays
// legible on the ground. The outline is drawn the cheap way: the same mask is
// stamped one pixel up, down, left and right in black before the coloured pass,
// which rings every texel without a second silhouette to build. Both passes run
// over the whole line, so a glyph's ring never eats the ink of the glyph beside
// it.

import (
	"math"
	"sync"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/film"
)

const (
	// inkLabelFace is the index face a typed line and a ground label share.
	inkLabelFace = "tiny"
	// inkLabelScale is how many destination pixels one face pixel covers on the
	// ground. Only whole numbers: a fractional scale blurs a binary mask.
	inkLabelScale = 2
	// inkLabelCacheLimit bounds the tinted masks kept alive. A battle shows a
	// handful of seat colours and a few hundred distinct characters, so the
	// bound is only a guard against a pathological line.
	inkLabelCacheLimit = 1024
)

// labelFace is the shared face lookup. Glyph substitution keeps an unsupported
// character as a space, so a line never loses its place. tiny ships with the
// CJK addition, so a build without it falls back to a Latin face rather than
// losing labels altogether.
func labelFace() *film.AtlasFace {
	for _, name := range [...]string{inkLabelFace, "small", "normal", "display"} {
		if face := film.TextFaceInGame(name); face != nil && len(face.Glyphs) != 0 {
			return face
		}
	}
	return nil
}

// labelGlyph is one character of the label face, already tinted. The cache key
// carries the character, the fill colour and the scale, because the same
// character is stamped at several colours across a match.
type labelGlyph struct {
	frame   *formats.GAFFrame
	advance int
}

type labelGlyphKey struct {
	r      rune
	colour byte
	scale  int
}

var (
	labelGlyphMu    sync.Mutex
	labelGlyphCache = map[labelGlyphKey]labelGlyph{}
)

// labelGlyphAt returns the tinted mask of r, building and caching it on first
// use. The mask keeps exactly the face's texels, so one frame serves both the
// black ring and the coloured pass.
func labelGlyphAt(face *film.AtlasFace, r rune, colour byte, scale int) (labelGlyph, bool) {
	if face == nil {
		return labelGlyph{}, false
	}
	if scale < 1 {
		scale = 1
	}
	key := labelGlyphKey{r: r, colour: colour, scale: scale}
	labelGlyphMu.Lock()
	cached, ok := labelGlyphCache[key]
	labelGlyphMu.Unlock()
	if ok {
		return cached, true
	}
	g, _ := face.Glyph(r)
	if g == nil || g.W <= 0 || g.H <= 0 || len(g.Levels) == 0 {
		return labelGlyph{}, false
	}
	src := g.Levels[0]
	bounds := src.Bounds()
	// The decoded face carries a two-pixel transparent border around every
	// glyph, so the ink starts at (2, 2).
	const pad = 2
	w, h := g.W*scale, g.H*scale
	pixels := make([]byte, w*h)
	transparent := make([]bool, w*h)
	for ty := 0; ty < g.H; ty++ {
		for tx := 0; tx < g.W; tx++ {
			sx, sy := pad+tx, pad+ty
			if sx < bounds.Min.X || sx >= bounds.Max.X || sy < bounds.Min.Y || sy >= bounds.Max.Y {
				continue
			}
			if src.GrayAt(sx, sy).Y == 0 {
				continue // the face's transparent value
			}
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					pixels[(ty*scale+dy)*w+tx*scale+dx] = colour
				}
			}
		}
	}
	for i := range pixels {
		transparent[i] = pixels[i] == 0
	}
	entry := labelGlyph{
		frame: &formats.GAFFrame{
			Width:       uint16(w),
			Height:      uint16(h),
			Pixels:      pixels,
			Transparent: transparent,
		},
		advance: int(math.Round(g.Advance)) * scale,
	}
	if entry.advance <= 0 {
		entry.advance = scale
	}
	labelGlyphMu.Lock()
	if len(labelGlyphCache) >= inkLabelCacheLimit {
		labelGlyphCache = map[labelGlyphKey]labelGlyph{}
	}
	labelGlyphCache[key] = entry
	labelGlyphMu.Unlock()
	return entry, true
}

// labelTextWidthAt is the pen advance of a line at one scale, the measure a
// caret and a scroll position use.
func labelTextWidthAt(text string, scale int) int {
	if scale < 1 {
		scale = 1
	}
	face := labelFace()
	if face == nil {
		return len(text) * scale
	}
	width := 0
	for _, r := range text {
		if r < 0x20 {
			continue
		}
		g, _ := face.Glyph(r)
		if g == nil {
			continue
		}
		width += int(math.Round(g.Advance)) * scale
	}
	return width
}

// labelTextHeightAt is how tall a line is at one scale: the cap height of the
// face, the metric a caret spans and the depth a label centres on its point.
func labelTextHeightAt(scale int) int {
	if scale < 1 {
		scale = 1
	}
	face := labelFace()
	if face == nil {
		return 8 * scale
	}
	for _, r := range [...]rune{'I', 'H', ' '} {
		if g, _ := face.Glyph(r); g != nil && g.H > 0 {
			return g.H * scale
		}
	}
	return 8 * scale
}

// labelTextWidth is the measure of a ground label.
func labelTextWidth(text string) int { return labelTextWidthAt(text, inkLabelScale) }

// labelTextHeight is the height of a ground label.
func labelTextHeight() int { return labelTextHeightAt(inkLabelScale) }

// drawLabelText stamps a ground label in the owner's colour, ringed in black,
// clipped to one destination rectangle.
func drawLabelText(c *client.Client, text string, x, y int, colour byte, clipX, clipY, clipW, clipH int) {
	drawLabelTextAt(c, text, x, y, colour, inkLabelScale, clipX, clipY, clipW, clipH)
}

// drawLabelTextAt stamps a line of the label face at one scale. The black ring
// is the whole line stamped one pixel in each direction before the coloured
// pass, so every glyph keeps its own ink: painting ring and fill per glyph would
// let the next glyph's ring overwrite the previous glyph's last column.
func drawLabelTextAt(c *client.Client, text string, x, y int, colour byte, scale int, clipX, clipY, clipW, clipH int) {
	face := labelFace()
	if c == nil || face == nil {
		return
	}
	if scale < 1 {
		scale = 1
	}
	type placed struct {
		fill, ring *formats.GAFFrame
		x, y       int
	}
	line := make([]placed, 0, len(text))
	pen := x
	for _, r := range text {
		if r < 0x20 {
			continue
		}
		fill, ok := labelGlyphAt(face, r, colour, scale)
		if !ok {
			continue
		}
		ring, _ := labelGlyphAt(face, r, inkOutlineColour, scale)
		line = append(line, placed{fill: fill.frame, ring: ring.frame, x: pen, y: y})
		pen += fill.advance
	}
	for _, p := range line {
		if p.ring == nil {
			continue
		}
		c.UIBlitClipped(p.ring, p.x-1, p.y, clipX, clipY, clipW, clipH)
		c.UIBlitClipped(p.ring, p.x+1, p.y, clipX, clipY, clipW, clipH)
		c.UIBlitClipped(p.ring, p.x, p.y-1, clipX, clipY, clipW, clipH)
		c.UIBlitClipped(p.ring, p.x, p.y+1, clipX, clipY, clipW, clipH)
	}
	for _, p := range line {
		c.UIBlitClipped(p.fill, p.x, p.y, clipX, clipY, clipW, clipH)
	}
}
