package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/palette"
)

// crestTestPalette builds a palette with one saturated colour per side, the
// seat colours the lobby ladder offers, and a dark tone for the panel hatchwork
// the bank draws under a crest.
func crestTestPalette() *palette.Tables {
	pal := &palette.Tables{}
	pal.Base[1] = [4]byte{27, 158, 19, 255}   // ARM green, the ink the bank drew
	pal.Base[2] = [4]byte{176, 32, 24, 255}   // CORE red, the ink the bank drew
	pal.Base[3] = [4]byte{18, 52, 14, 255}    // dim hatchwork, same hue as ARM
	pal.Base[4] = [4]byte{96, 96, 96, 255}    // neutral plate
	pal.Base[9] = [4]byte{0, 0, 0, 0}         // transparent index
	pal.Base[10] = [4]byte{20, 120, 16, 255}  // mid stroke
	pal.Base[11] = [4]byte{48, 96, 232, 255}  // seat colour: blue
	pal.Base[12] = [4]byte{236, 196, 44, 255} // seat colour: gold
	return pal
}

// crestTestFrame draws a hollow square stroke in ink, a dim hatchwork fill
// inside it, and marks everything outside the square transparent.
func crestTestFrame(size int, ink, hatch byte) *formats.GAFFrame {
	f := &formats.GAFFrame{
		Width:       uint16(size),
		Height:      uint16(size),
		Pixels:      make([]byte, size*size),
		Transparent: make([]bool, size*size),
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			i := y*size + x
			switch {
			case x == 0 || y == 0 || x == size-1 || y == size-1:
				f.Pixels[i] = ink
			case x >= size/4 && x < size-size/4 && y >= size/4 && y < size-size/4:
				f.Pixels[i] = hatch
			default:
				f.Transparent[i] = true
			}
		}
	}
	return f
}

// crestTestSeatFrame draws what a lobby colour badge looks like: a plate with
// the colour itself painted on it, so the dominant shade left once the plate is
// cut away is the seat's colour.
func crestTestSeatFrame(size int, colour byte) *formats.GAFFrame {
	f := &formats.GAFFrame{
		Width:       uint16(size),
		Height:      uint16(size),
		Pixels:      make([]byte, size*size),
		Transparent: make([]bool, size*size),
	}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			f.Pixels[y*size+x] = 4
			if x >= size/4 && x < size-size/4 && y >= size/4 && y < size-size/4 {
				f.Pixels[y*size+x] = colour
			}
		}
	}
	return f
}

// crestTestEntry builds one named bank entry out of whole frames.
func crestTestEntry(name string, frames ...*formats.GAFFrame) formats.GAFEntry {
	entry := formats.GAFEntry{Name: name, FrameCount: uint16(len(frames))}
	for _, f := range frames {
		entry.Frames = append(entry.Frames, formats.GAFFrameRef{Frame: f})
	}
	return entry
}

// crestTestGAF mirrors the retail bank: one slot entry per side, four frames
// each, both at a badge's size.
func crestTestGAF() *formats.GAF {
	g := &formats.GAF{}
	g.Entries = append(g.Entries,
		crestTestEntry("Side0",
			crestTestFrame(32, 1, 3), crestTestFrame(32, 1, 3),
			crestTestFrame(32, 1, 3), crestTestFrame(32, 1, 3)),
		crestTestEntry("Side1",
			crestTestFrame(32, 2, 3), crestTestFrame(32, 2, 3),
			crestTestFrame(32, 2, 3), crestTestFrame(32, 2, 3)),
		// A screen-sized backdrop entry: never a crest.
		crestTestEntry("Backdrop", crestTestFrame(320, 4, 4)),
	)
	return g
}

// crestTestSeats is the lobby ladder: two seat colours, one frame each.
func crestTestSeats() *formats.GAFEntry {
	entry := crestTestEntry("Arm32Lt",
		crestTestSeatFrame(32, 11), crestTestSeatFrame(32, 12))
	return &entry
}

func crestCountInk(pal *palette.Tables, f *formats.GAFFrame, index byte) int {
	n := 0
	for i := range f.Pixels {
		if f.Transparent[i] {
			continue
		}
		if pal.Base[f.Pixels[i]] == pal.Base[index] {
			n++
		}
	}
	return n
}

func crestOpaqueCount(f *formats.GAFFrame) int {
	n := 0
	for i := range f.Pixels {
		if !f.Transparent[i] {
			n++
		}
	}
	return n
}

// TestFactionCrestStampsEverySeatColour covers the colour a crest is drawn in:
// each seat's own colour inks one frame of the ladder, so a box wears the colour
// its player picked rather than the colour the bank happened to paint the art in.
func TestFactionCrestStampsEverySeatColour(t *testing.T) {
	pal := crestTestPalette()
	seatInks := seatInks(pal, crestTestSeats())
	if len(seatInks) != 2 {
		t.Fatalf("seat inks = %d, want 2", len(seatInks))
	}
	crest := factionCrest(pal, crestTestGAF(), crestTestSeats(), "ARM", 0, 0)
	if len(crest) != 2 {
		t.Fatalf("ladder = %d frames, want 2 (one per seat colour)", len(crest))
	}
	for i, ink := range seatInks {
		f := crest[i]
		if f.Width != 32 || f.Height != 32 {
			t.Fatalf("frame %d = %dx%d, want 32x32", i, f.Width, f.Height)
		}
		fill := nearestPalette(pal, ink[0]*routeCrestFactionFillK, ink[1]*routeCrestFactionFillK, ink[2]*routeCrestFactionFillK)
		rim := nearestPalette(pal, ink[0], ink[1], ink[2])
		if !crestOnlyInks(pal, f, fill, rim) {
			t.Fatalf("frame %d carries a colour outside its seat fill/rim", i)
		}
		if crestOpaqueCount(f) == 0 {
			t.Fatalf("frame %d is empty", i)
		}
		if crestCountInk(pal, f, fill) == 0 {
			t.Fatalf("frame %d has no filled body", i)
		}
		if crestCountInk(pal, f, rim) == 0 {
			t.Fatalf("frame %d has no rim in the seat colour", i)
		}
	}
}

// crestShadeCount counts the distinct opaque shades in a frame.
func crestShadeCount(f *formats.GAFFrame) int {
	seen := make(map[byte]bool, 8)
	for i := range f.Pixels {
		if f.Transparent[i] {
			continue
		}
		seen[f.Pixels[i]] = true
	}
	return len(seen)
}

// crestOnlyInks reports whether every opaque pixel is one of the two given ink
// indices.
func crestOnlyInks(pal *palette.Tables, f *formats.GAFFrame, allowed ...byte) bool {
	for i := range f.Pixels {
		if f.Transparent[i] {
			continue
		}
		ok := false
		for _, a := range allowed {
			if pal.Base[f.Pixels[i]] == pal.Base[a] {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

// TestFactionCrestThirdPartyWearsARMAsAuthored covers the third-party grade: no
// crest of its own, so it wears ARM's exactly as the bank drew it — hatchwork
// included — and still in the seat's colour.
func TestFactionCrestThirdPartyWearsARMAsAuthored(t *testing.T) {
	pal := crestTestPalette()
	g := crestTestGAF()
	crisp := factionCrest(pal, g, crestTestSeats(), "ARM", 0, 0)
	faithful := factionCrest(pal, g, crestTestSeats(), "TALC", 2, 0)
	if len(faithful) != 2 || len(crisp) != 2 {
		t.Fatalf("ladders = %d/%d, want 2/2", len(crisp), len(faithful))
	}
	if faithful[0].Width != crisp[0].Width {
		t.Fatalf("third-party crest took another entry: %d wide vs %d", faithful[0].Width, crisp[0].Width)
	}
	if crestOpaqueCount(faithful[0]) == 0 {
		t.Fatal("third-party crest came out empty")
	}
	// The faithful grade keeps the bank's line art as a shaded stroke, so it spans
	// more than one shade; the crisp grade is a flat body with a single rim.
	if crestShadeCount(faithful[0]) < 2 {
		t.Fatal("third-party crest lost the shaded stroke")
	}
	if crestShadeCount(crisp[0]) > 2 {
		t.Fatalf("crisp crest spans %d shades, want body plus rim", crestShadeCount(crisp[0]))
	}
}

// TestFactionCrestWithoutSeatLadderKeepsBankInk leaves a deck one frame when the
// battle offers no seat ladder: the crest keeps the colour the bank drew it in
// rather than taking a colour nobody named.
func TestFactionCrestWithoutSeatLadderKeepsBankInk(t *testing.T) {
	pal := crestTestPalette()
	crest := factionCrest(pal, crestTestGAF(), nil, "ARM", 0, 0)
	if len(crest) != 1 {
		t.Fatalf("ladder = %d frames without a seat ladder, want 1", len(crest))
	}
	if crestOpaqueCount(crest[0]) == 0 {
		t.Fatal("crest without a seat ladder came out empty")
	}
}

// TestFactionCrestTallBackdropIsNotACrest keeps a screen-sized entry out of the
// badge slot.
func TestFactionCrestTallBackdropIsNotACrest(t *testing.T) {
	pal := crestTestPalette()
	g := &formats.GAF{}
	g.Entries = append(g.Entries, crestTestEntry("Side0", crestTestFrame(400, 1, 3)))
	if crest := factionCrest(pal, g, crestTestSeats(), "ARM", 0, 0); len(crest) != 0 {
		t.Fatalf("crest = %d frames from a screen-sized entry, want none", len(crest))
	}
}

// TestFactionCrestWithoutBankStaysEmpty leaves the deck to the lobby badge when
// the NEWGAME bank is absent.
func TestFactionCrestWithoutBankStaysEmpty(t *testing.T) {
	if crest := factionCrest(crestTestPalette(), nil, crestTestSeats(), "ARM", 0, 0); len(crest) != 0 {
		t.Fatalf("crest = %d frames with no bank, want none", len(crest))
	}
}
