package main

// The in-game label face draws two things that should look like one another:
// the chat line a player types and the label that line puts on the ground.
// Both stamp the same atlas glyphs; only the colour differs, because an atlas
// frame carries palette indices and a label must take its seat's colour rather
// than the frame's own.

import (
	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/film"
)

// inkLabelFace is the face a typed line and a ground label share. It is the
// readable middle tier: the tiny face was too small to read at the zoom a
// label is written at.
const inkLabelFace = "normal"

// labelFace is the shared face lookup. Glyph substitution keeps an unsupported
// character as a space, so a line never loses its place.
func labelFace() *film.AtlasFace { return film.TextFaceInGame(inkLabelFace) }

// labelTextWidth is the pen advance of a line on the label face, the measure a
// caret and a scroll position use.
func labelTextWidth(text string) int {
	face := labelFace()
	if face == nil {
		return len(text)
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
		width += int(g.Advance)
	}
	return width
}

// labelTextHeight is the face's glyph height, the metric a caret spans and the
// depth a label centres on its point.
func labelTextHeight() int {
	face := labelFace()
	if face == nil {
		return 8
	}
	if g, _ := face.Glyph('I'); g != nil && g.H > 0 {
		return g.H
	}
	if g, _ := face.Glyph(' '); g != nil && g.H > 0 {
		return g.H
	}
	return 8
}

// drawLabelText stamps a line on the label face with its top-left at (x, y),
// painting every opaque texel with colour. fill receives one rectangle per run
// of opaque pixels in a row: a blit would keep the atlas's own colours, and a
// fill per pixel would cost the HUD stage a sprite for every texel.
func drawLabelText(c *client.Client, text string, x, y int, colour byte, fill func(x, y, w, h int, colour byte)) {
	face := labelFace()
	if c == nil || face == nil || fill == nil {
		return
	}
	for _, r := range text {
		if r < 0x20 {
			continue
		}
		g, _ := face.Glyph(r)
		if g == nil {
			continue
		}
		drawLabelGlyph(c, g.Frame(), x, y, colour, fill)
		x += int(g.Advance)
	}
}

// drawLabelGlyph converts one glyph's opaque texels into row runs.
func drawLabelGlyph(c *client.Client, f *formats.GAFFrame, x, y int, colour byte, fill func(x, y, w, h int, colour byte)) {
	if f == nil || fill == nil {
		return
	}
	width, height := int(f.Width), int(f.Height)
	avail := len(f.Pixels)
	if len(f.Transparent) < avail {
		avail = len(f.Transparent)
	}
	for row := 0; row < height; row++ {
		base := row * width
		if base >= avail {
			return
		}
		limit := min(width, avail-base)
		run := -1
		for col := 0; col < limit; col++ {
			opaque := !f.Transparent[base+col]
			switch {
			case opaque && run < 0:
				run = col
			case !opaque && run >= 0:
				fill(x+run, y+row, col-run, 1, colour)
				run = -1
			}
		}
		if run >= 0 {
			fill(x+run, y+row, limit-run, 1, colour)
		}
	}
}
