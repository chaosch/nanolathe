package main

import (
	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/film"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
)

func retailGAFGlyphDispatch(font *formats.GAFEntry, r rune) *formats.GAFFrame {
	//fmt.Println(string(r))
	if i18n.HasCJK(string(r)) {
		return retailGAFGlyphCJK(font, r)
	}
	return retailGAFGlyph(font, byte(r))
}

func retailGAFGlyphCJK(font *formats.GAFEntry, r rune) *formats.GAFFrame {
	const (
		padLeft   = 0
		padRight  = 0
		padTop    = 0
		padBottom = 0
	)

	availHeight := retailGAFTextHeight(font) - padTop - padBottom
	tier := client.PickTier(availHeight)
	face := film.TextFaceInGame(tier.Name)
	if face == nil {
		return nil
	}
	g := face.Glyphs[string(r)]
	if g == nil {
		// A translated name can carry a rune outside the baked set. Fall back
		// to the font's own '?' frame so the character stays visible and keeps
		// an authored advance instead of vanishing from the line.
		return retailGAFGlyph(font, '?')
	}
	return g.FrameFor(tier.Name, uint16(g.Advance), int16(retailGAFBaselineHeight(font))+2)
}
