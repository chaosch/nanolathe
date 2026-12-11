package client

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
)

// TestMeasureTextLocalizedSizesCJKText locks the gap the radial hit: the byte
// walk in MeasureText finds no glyph for a CJK string, so a centred caption
// collapsed to zero width. The localized measure follows the face the text is
// drawn with instead.
func TestMeasureTextLocalizedSizesCJKText(t *testing.T) {
	prev := i18n.Language()
	if err := i18n.SetLanguage("chinese"); err != nil {
		t.Fatalf("select chinese: %v", err)
	}
	t.Cleanup(func() { _ = i18n.SetLanguage(prev) })

	fnt := &formats.FNT{Height: 12}
	fnt.Glyphs['A'] = &formats.FNTGlyph{Width: 7, Height: 9}

	if got := MeasureText(fnt, "太阳能"); got != 0 {
		t.Fatalf("byte measure %d, want 0: the FNT has no CJK glyphs", got)
	}
	if got := MeasureTextLocalized(fnt, "太阳能"); got <= 0 {
		t.Fatalf("localized measure %d, want a positive advance", got)
	}
	if got, want := MeasureTextLocalized(fnt, "A"), MeasureText(fnt, "A"); got != want {
		t.Fatalf("ASCII text measured %d, want the FNT width %d", got, want)
	}
}

// TestMeasureTextLocalizedLeavesEnglishAlone keeps English on the retail
// measure, where the bitmap FNT is the face that draws.
func TestMeasureTextLocalizedLeavesEnglishAlone(t *testing.T) {
	prev := i18n.Language()
	if err := i18n.SetLanguage("english"); err != nil {
		t.Fatalf("select english: %v", err)
	}
	t.Cleanup(func() { _ = i18n.SetLanguage(prev) })

	fnt := &formats.FNT{Height: 12}
	fnt.Glyphs['S'] = &formats.FNTGlyph{Width: 6, Height: 9}
	fnt.Glyphs['o'] = &formats.FNTGlyph{Width: 5, Height: 9}

	if got, want := MeasureTextLocalized(fnt, "So"), MeasureText(fnt, "So"); got != want {
		t.Fatalf("English measured %d, want the FNT width %d", got, want)
	}
}
