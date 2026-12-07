package main

import (
	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
	"github.com/nanolathe-gg/nanolathe/internal/palette"
	"unicode/utf8"
)

// retailGAFTextFont returns the primary frontend GAF-font slot. Frontend text
// prefers this slot and uses the active FNT only when the slot is null
// [07 §4].
func (g *gameShell) retailGAFTextFont() *formats.GAFEntry {
	if g == nil || g.assets == nil || g.assets.gafFont == nil || len(g.assets.gafFont.Entries) == 0 {
		return nil
	}
	return &g.assets.gafFont.Entries[0]
}

// retailGAFLabelFont returns the secondary frontend GAF-font slot, slot 1
// (`hattfont11`). The label painter makes it the window's current font for
// its whole run; nil is the null slot, whose pen falls back to the active FNT
// [03 R-FONT-01 §6].
func (g *gameShell) retailGAFLabelFont() *formats.GAFEntry {
	if g == nil || g.assets == nil || g.assets.gafFontSmall == nil || len(g.assets.gafFontSmall.Entries) == 0 {
		return nil
	}
	return &g.assets.gafFontSmall.Entries[0]
}

// retailLabelTextMetrics is the front end's label face: its slot 1 and its
// common FNT (retailLabelFaceMetrics).
func (g *gameShell) retailLabelTextMetrics() (measure func(string) int, metric int, ok bool) {
	var common *formats.FNT
	if g != nil {
		common = g.font
	}
	return retailLabelFaceMetrics(g.retailGAFLabelFont(), common)
}

// retailLabelFaceMetrics is the family the label painter's GAF branch
// measures and draws with: GAF slot 1's glyph widths and capital-I metric,
// or, with that slot null, the common FNT that the painter's empty font walk
// left active [03 R-FONT-01 §6]. ok is false when neither is loaded.
func retailLabelFaceMetrics(small *formats.GAFEntry, common *formats.FNT) (measure func(string) int, metric int, ok bool) {
	if small != nil {
		return func(text string) int { return retailGAFTextWidth(small, text) }, retailGAFTextHeight(small), true
	}
	if common != nil {
		return func(text string) int { return client.MeasureText(common, text) }, int(common.Height), true
	}
	return nil, 0, false
}

func (g *gameShell) hasRetailTextFont() bool {
	return g.retailGAFTextFont() != nil || (g != nil && g.font != nil)
}

// retailGAFGlyph maps bytes at or above space directly to the font GAF frame
// table; control bytes have no frame [07 §4].
func retailGAFGlyph(font *formats.GAFEntry, code byte) *formats.GAFFrame {
	if font == nil || code < 0x20 || int(code) >= len(font.Frames) {
		return nil
	}
	return font.Frames[int(code)].Frame
}

// retailGAFTextWidth sums each glyph frame's complete width. Space advances
// through its frame but is not blitted [07 §4].
func retailGAFTextWidth(font *formats.GAFEntry, text string) int {
	width := 0
	for _, r := range text {
		if r == 0 {
			break
		}
		if frame := retailGAFGlyphDispatch(font, r); frame != nil {
			width += int(frame.Width)
		}
	}
	return width
}

// retailGAFTextHeight is the widget layout metric: the primary GAF font uses
// the capital-I frame height plus two pixels [07 §4].
func retailGAFTextHeight(font *formats.GAFEntry) int {
	if frame := retailGAFGlyph(font, 'I'); frame != nil {
		return int(frame.Height) + 2
	}
	return 0
}

// retailGAFBaselineHeight is the capital-I height subtracted from every
// loaded GAF-font frame's runtime YOffset. The glyph blitter then subtracts
// that normalized offset from the supplied pen Y [07 §4].
func retailGAFBaselineHeight(font *formats.GAFEntry) int {
	if frame := retailGAFGlyph(font, 'I'); frame != nil {
		return int(frame.Height)
	}
	return 0
}

// retailCJKGlyphTop is where a CJK atlas frame's top edge goes relative to the
// pen. The atlas faces are baked with the body sitting about a pixel below the
// top of the cell, so two pixels down reproduces the retail cap rule without
// asking the caller's font what its capital-I height is. Frontend strings that
// carry CJK are translated wholesale, so there is no mixed Latin baseline to
// line up with.
const retailCJKGlyphTop = 2

// retailGlyphTop resolves the top edge of one glyph frame. CJK frames have no
// authored GAF bearing (YOffset is zero), so they use the fixed rule above;
// every other frame keeps the authored offset normalized by the font's
// capital-I height.
func retailGlyphTop(r rune, frame *formats.GAFFrame, penY, baselineHeight int) int {
	if i18n.HasCJK(string(r)) {
		return penY - retailCJKGlyphTop
	}
	return penY - (int(frame.YOffset) - baselineHeight)
}

func (g *gameShell) retailTextWidth(text string) int {
	if font := g.retailGAFTextFont(); font != nil {
		return retailGAFTextWidth(font, text)
	}
	return client.MeasureText(g.font, text)
}

func (g *gameShell) retailTextHeight() int {
	if font := g.retailGAFTextFont(); font != nil {
		if height := retailGAFTextHeight(font); height != 0 {
			return height
		}
	}
	if g != nil && g.font != nil && g.font.Height != 0 {
		return int(g.font.Height)
	}
	return 11
}

// drawRetailGAFText copies opaque GAF glyph pixels, including face and outline
// colors, directly as PALETTE.PAL indices.
// No GUI semantic-color remap or FNT tint is applied. maxWidth < 0 means no
// width limit; otherwise the next glyph must fit in the remaining width.
func drawRetailGAFText(c *client.Client, font *formats.GAFEntry, text string, x, y, maxWidth int) {
	drawRetailGAFTextLit(c, font, text, x, y, maxWidth, nil, 0)
}

// drawRetailGAFTextClipped draws the same opaque glyphs into the modal
// window's private surface, clipping glyph bearings and text beyond the
// authored window [07 §4].
func drawRetailGAFTextClipped(c *client.Client, font *formats.GAFEntry, text string, x, y, maxWidth, clipX, clipY, clipW, clipH int) {
	//c.PrintDebug(text)
	if c == nil || font == nil {
		return
	}
	baselineHeight := retailGAFBaselineHeight(font)
	text = i18n.T(text)
	remaining := maxWidth
	for _, r := range text {
		if r == 0 {
			return
		}
		frame := retailGAFGlyphDispatch(font, r)
		if frame == nil {
			continue
		}
		advance := int(frame.Width) //int(frame.Width)
		if remaining >= 0 && remaining < advance {
			return
		}
		if r != 0x20 {
			c.UIBlitClipped(frame,
				x-int(frame.XOffset),
				retailGlyphTop(r, frame, y, baselineHeight),
				clipX, clipY, clipW, clipH,
			)
		}
		x += advance
		if remaining >= 0 {
			remaining -= advance
		}
	}
}

// drawRetailGAFTextLit draws each glyph normally at shade level zero; a
// non-zero level remaps it through PALETTE.LHT. Only loading-screen stage
// labels pass a non-zero level [07 §4][03 §4.3.1].

// drawRetailGAFTextLit draws one run of GAF text with the requested shade.
// The authored art stays in charge of Latin and Cyrillic: the run is first
// put into the interface language, then every byte that is not a UTF-8
// lead or continuation is drawn straight from the font's byte frame table,
// so ASCII kerning and the shade remap behave exactly as the original
// frontend. Valid runes go through retailGAFGlyphDispatch; a rune the CJK
// atlases carry is blitted unlit, because its colour is already baked into
// the tier face, while everything else keeps the palette remap.
//
// maxWidth is the pen budget in pixels: negative means unbounded, and the
// loop stops before the glyph that would cross it, so a clipped run never
// draws past its box. A nil client or font draws nothing.

func drawRetailGAFTextLit(c *client.Client, font *formats.GAFEntry, text string, x, y, maxWidth int, pal *palette.Tables, shade int) {
	if c == nil || font == nil {
		return
	}
	baselineHeight := retailGAFBaselineHeight(font)
	text = i18n.T(text)
	remaining := maxWidth

	drawByte := func(b byte) bool {
		frame := retailGAFGlyph(font, b)
		if frame == nil {
			return true
		}
		advance := int(frame.Width)
		if remaining >= 0 && remaining < advance {
			return false
		}
		c.UIBlitLit(frame,
			x-int(frame.XOffset),
			y-(int(frame.YOffset)-baselineHeight),
			pal, shade,
		)
		x += advance
		if remaining >= 0 {
			remaining -= advance
			if remaining < 0 {
				return false
			}
		}
		return true
	}

	for len(text) > 0 {
		b := text[0]

		// 通用规则：不是合法 UTF-8 起始字节，就按 retail 单字节 glyph 画。
		// 覆盖 0x80–0xBF（续字节）以及 0xF5–0xFF（非法起始字节）。
		if b >= 0xF5 || (b >= 0x80 && b < 0xC0) {
			if !drawByte(b) {
				return
			}
			text = text[1:]
			continue
		}

		r, size := utf8.DecodeRuneInString(text)
		if r == utf8.RuneError && size == 1 {
			if !drawByte(b) {
				return
			}
			text = text[1:]
			continue
		}
		text = text[size:]

		if r == 0 {
			return
		}
		frame := retailGAFGlyphDispatch(font, r)
		if frame == nil {
			continue
		}
		advance := int(frame.Width)
		if remaining >= 0 && remaining < advance {
			return
		}
		if r != 0x20 {
			if i18n.HasCJK(string(r)) {
				c.UIBlit(frame,
					x-int(frame.XOffset),
					retailGlyphTop(r, frame, y, baselineHeight),
				)
			} else {
				c.UIBlitLit(frame,
					x-int(frame.XOffset),
					retailGlyphTop(r, frame, y, baselineHeight),
					pal, shade,
				)
			}
		}
		x += advance
		if remaining >= 0 {
			remaining -= advance
			if remaining < 0 {
				return
			}
		}
	}
}

func (g *gameShell) drawRetailString(c *client.Client, text string, x, y, maxWidth int, fntColor byte) {
	g.drawRetailStringLit(c, text, x, y, maxWidth, fntColor, 0)
}

func (g *gameShell) drawRetailStringLit(c *client.Client, text string, x, y, maxWidth int, fntColor byte, shade int) {
	if font := g.retailGAFTextFont(); font != nil {
		var pal *palette.Tables
		if g.assets != nil {
			pal = g.assets.pal
		}
		drawRetailGAFTextLit(c, font, text, x, y, maxWidth, pal, shade)
		return
	}
	if g != nil && g.font != nil {
		c.UITextWidth(g.font, text, x, y, maxWidth, fntColor)
	}

}
