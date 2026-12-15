package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/palette"
)

// radialTestPalette answers every lookup with a mid grey and has the shade and
// light tables the disc's tone paths read.
func radialTestPalette() *palette.Tables {
	pal := &palette.Tables{}
	for i := range pal.Base {
		pal.Base[i] = [4]byte{byte(i), byte(i), byte(i), 255}
	}
	for i := 0; i < 32; i++ {
		for j := 0; j < 256; j++ {
			pal.Shade[i][j] = byte((j * (16 + i)) / 32)
			pal.Light[i*256+j] = byte(min(255, j+(16-i)*4))
		}
	}
	return pal
}

func radialTestLeaf(w, h int, fill byte) *formats.GAFFrame {
	f := &formats.GAFFrame{Width: uint16(w), Height: uint16(h)}
	f.Pixels = make([]byte, w*h)
	f.Transparent = make([]bool, w*h)
	for i := range f.Pixels {
		f.Pixels[i] = fill
	}
	f.PlainPixels, f.PlainTransparent = f.Pixels, f.Transparent
	return f
}

// A mod that splits one build cell into four facings hands the radial a
// composed frame. The disc shows one facing whole rather than the composite:
// four quarter pictures inside one small disc is not a button.
func TestRadialDiscTakesOneFacingFromAComposite(t *testing.T) {
	h := &retailBattleHUD{pal: radialTestPalette()}
	facing := radialTestLeaf(16, 16, 200)
	// The composite's own pixel plane stays empty here on purpose: if the disc
	// read the composite it would come out blank, which is exactly the failure
	// a wrong crop produces. The loader composes ordinary children into that
	// plane, so a real install would also carry them; the facing must win
	// either way.
	composite := &formats.GAFFrame{Width: 32, Height: 32, SubframeCount: 4}
	composite.Pixels = make([]byte, 32*32)
	composite.Transparent = make([]bool, 32*32)
	for i := range composite.Transparent {
		composite.Transparent[i] = true
	}
	composite.PlainPixels, composite.PlainTransparent = composite.Pixels, composite.Transparent
	composite.Subframes = []*formats.GAFFrame{facing,
		radialTestLeaf(16, 16, 201), radialTestLeaf(16, 16, 202), radialTestLeaf(16, 16, 203)}

	disc := h.radialDisc(composite, 16, 0)
	if disc == nil {
		t.Fatal("disc = nil, want the facing cropped")
	}
	if int(disc.Width) != 16 || int(disc.Height) != 16 {
		t.Fatalf("disc = %dx%d, want 16x16", disc.Width, disc.Height)
	}
	opaque := 0
	for i, empty := range disc.Transparent {
		if empty {
			continue
		}
		opaque++
		if disc.Pixels[i] != 200 {
			t.Fatalf("disc pixel %d = %d, want the first facing's 200", i, disc.Pixels[i])
		}
	}
	if opaque == 0 {
		t.Fatal("disc is fully transparent, want the facing's pixels")
	}
}

// A leaf picture is itself: nothing about the facing pick may alter a menu
// picture that never splits.
func TestRadialDiscKeepsALeafPicture(t *testing.T) {
	h := &retailBattleHUD{pal: radialTestPalette()}
	disc := h.radialDisc(radialTestLeaf(16, 16, 120), 16, 0)
	if disc == nil {
		t.Fatal("disc = nil, want the leaf cropped")
	}
	// The disc is circumscribed, so the corner is cropped away and the
	// picture shows at its centre.
	centre := 8*int(disc.Width) + 8
	if disc.Pixels[centre] != 120 || disc.Transparent[centre] {
		t.Fatalf("disc centre = %d transparent=%v, want 120 opaque", disc.Pixels[centre], disc.Transparent[centre])
	}
}

// A composite whose children are all alternate-blitter highlights has no
// facing to show, so the caller's text fallback stands.
func TestRadialDiscRejectsACompositeWithoutAFacing(t *testing.T) {
	h := &retailBattleHUD{pal: radialTestPalette()}
	highlight := radialTestLeaf(16, 16, 40)
	highlight.AlternateBlitter = 1
	composite := &formats.GAFFrame{Width: 16, Height: 16, SubframeCount: 1}
	composite.Pixels = make([]byte, 16*16)
	composite.Transparent = make([]bool, 16*16)
	for i := range composite.Transparent {
		composite.Transparent[i] = true
	}
	composite.Subframes = []*formats.GAFFrame{highlight}
	if disc := h.radialDisc(composite, 16, 0); disc != nil {
		t.Fatalf("disc = %dx%d, want nil when every child is a highlight", disc.Width, disc.Height)
	}
}

// The authored unit picture wins over the page GAF: a mod that splits one
// build cell into four facings leaves `unitpics` holding the building drawn
// once, so the ring shows that picture and never the split composite.
func TestRadialProductFramePrefersTheUnitPicture(t *testing.T) {
	fs := &nlPicFS{t: t, files: map[string][]byte{"unitpics/armllt.pcx": nlTestPCX(64, 64)}}
	h := &retailBattleHUD{fs: fs, pal: radialTestPalette()}
	front := h.radialProductFrame("ARMLLT", "ARMCOM", 2)
	if front == nil {
		t.Fatal("picture = nil, want the 64x64 unit picture")
	}
	if int(front.Width) != 64 || int(front.Height) != 64 {
		t.Fatalf("picture = %dx%d, want the authored 64x64 unit picture", front.Width, front.Height)
	}
	if len(front.Pixels) != 64*64 || len(front.Transparent) != 64*64 {
		t.Fatalf("picture planes = %d/%d bytes, want one opaque pixel per cell",
			len(front.Pixels), len(front.Transparent))
	}
}
