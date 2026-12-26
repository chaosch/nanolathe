package main

// The transport box skin: a flat deck plate, a lamp run on the edges and the
// owner's side crest in the middle. The box used to be a four-pixel rim with
// arrows; the arrows are gone (the panel already says which end is which) and
// the rim is gone too, because a raised rim reads as a step in the ground.
//
// Every asset is retail art: armbldg.gaf's Arm07c hex deck and corbldg.gaf's
// CorCL02 slab are flattened once at load (see flattenDeckFrame), commongui.gaf
// BUTTONS0 supplies the live-green lamp, armbldg.gaf ArmPlat02b supplies the
// red one, and logos.gaf's Arm32Lt/Core32Lt carry the team colour, one frame
// per lobby colour.

import (
	"math"
	"strings"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/hud"
	"github.com/nanolathe-gg/nanolathe/internal/palette"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/world"
	"github.com/nanolathe-gg/nanolathe/vfs"
)

// Berth and lamp geometry, in world units. A Hulk (ARMTSHIP) and a Millenium
// (CORTSHIP) both declare footprintx=z=6, i.e. six cells of sixteen world units
// each, so one berth is 96 world units long. A lamp marks a berth edge, so the
// lamp pitch is one berth: the run is the berth scale, not a decoration.
const (
	routeBerthWorld = 96
	// routeLampPitch is the world pitch between two lamps. It is two berths, not
	// one: the hull parked on a berth needs the berth beside it to swing around,
	// so a lamp on every berth edge reads as a fence the ships cannot pass.
	routeLampPitch = 2 * routeBerthWorld
	// routeDeckShoreDepth is how far under the sea a deck cell may still be
	// painted, in world units. It is one height step, which absorbs the lattice's
	// own half-cell wobble along a shore without letting the plate cross into
	// open water.
	routeDeckShoreDepth = numeric.Fixed(4 << 16)
	// routeDeckDeepDepth is where the second water step takes over, in world
	// units below the sea. It is one berth's worth of depth, past which the
	// water colour is what the eye should read first.
	routeDeckDeepDepth = numeric.Fixed(20 << 16)
	// routeWadeShore is the depth, in world units below the sea, where a plate
	// starts taking water colour at all. Above it the deck is dry.
	routeWadeShore = numeric.Fixed(4 << 16)
	// routeWadeDeep is the depth at which the plate has taken the full deep
	// colour. Between the two the tint follows the depth in even steps, so the
	// shoreline reads as a contour ramp instead of a two-tone patch.
	routeWadeDeep = numeric.Fixed(40 << 16)
	// routeWadeMinK/MaxK are how much of the deep colour the first and last step
	// take. The deep step has to reach the sea's own colour: below about seven
	// tenths the plate's own navy still dominates and a plate under a green sea
	// reads as grey-blue stone rather than as ground seen through water.
	routeWadeMinK = 0.20
	routeWadeMaxK = 0.92
	// routeWadeSteps is how many flooded plates a deck carries. Six steps across
	// the shore-to-deep span is fine enough to read as a gradient along a
	// contour and still cheap to bake once at load.
	routeWadeSteps = 6
	// routeWadeContrast expands a plate's own brightness spread before it is
	// folded onto the water colour, so the bevelled pattern survives quantisation
	// instead of collapsing to one palette entry. It rises with routeWadeMaxK:
	// the more of the plate the water takes, the more of its contrast has to be
	// pushed back for the pattern to still read.
	routeWadeContrast = 3.6

	// routeLampWorld is one lamp's side. The lamps sit wholly inside the plate,
	// so they read as inlays in the deck rather than studs sticking out of it.
	routeLampWorld = 16
	// routeDeckTile is the retail deck frame's own size; the deck is tiled, not
	// scaled, because a scaled plate would break the pattern. The plate is
	// logos.gaf's 32XGouraud silver step, which is 32 px square.
	routeDeckTile = 32
	// routeLampInsetWorld is the gap between the box edge and the lamp's own
	// side. Together with routeLampWorld/2 it puts the lamp's outer edge inside
	// the plate, in world units, so it holds at every view scale.
	routeLampInsetWorld = 4
	// routeLampDarkRow is the PALETTE.SHD row a dark lamp is drawn through. SHD
	// runs from black at row 0 to identity at row 15 and stays at identity all
	// the way to 31 [03 §4.3.2], so only the low rows darken anything: row 7
	// lands a white pixel on mid grey. A row above 15 is a no-op, which is why a
	// lit red lamp never went out.
	routeLampDarkRow = 7
	// routeLampStepTicks is how long a lamp holds one brightness step. Six steps
	// of thirty ticks is a six-second breath at the simulation's 30 ticks per
	// second: slow enough to read as alive, quick enough to notice.
	routeLampStepTicks = 30
	// routeLampSubmergedStep is how many steps a lamp drops when it stands over
	// water. A lamp is surface art and keeps its colour, but a full-brightness
	// light sitting on the sea reads as a light on the sea's own surface rather
	// than on the deck below it.
	routeLampSubmergedStep = 1
	// routeCrestSize is the crest's on-screen size, matching the 32x32 logo
	// frames the score panel already reads.
	routeCrestSize = 64
	// routeDeckFloor is the flattest base tone each deck is pulled onto. The
	// frames carry their own shading; flattenDeckFrame removes it, and these
	// two tones keep ARM navy and CORE stone apart without any team colour.
	routeArmFloorR, routeArmFloorG, routeArmFloorB = 34, 48, 78
	routeCorFloorR, routeCorFloorG, routeCorFloorB = 104, 104, 104
)

// routeWaterR/G/B is the colour a flooded plate is folded onto when the map
// cannot say what its own sea bed looks like, on the 0..255 scale the palette is
// quantised to. A real map replaces it with its own deepest sea bed colour
// (routeWaterDeepColour); every flood step then blends the plate towards that
// one colour by depth, so the plate never takes a colour the sea does not.
var routeWaterR, routeWaterG, routeWaterB = 38.0, 72.0, 122.0

// routeDeckPal is the palette the deck was baked against, kept so the draw path
// can fold the plate's own outline through PALETTE.SHD without carrying a
// palette through every signature. It is nil outside a loaded battle HUD.
var routeDeckPal *palette.Tables

// routeDeck is one side's ground plate and crest.
type routeDeck struct {
	floor *formats.GAFFrame
	// contrast is how much the plate's own brightness spread is expanded before
	// it is folded onto the water. A flattened plate needs it to survive the
	// fold at all; the retail silver plate already carries its bevels and takes
	// the fold as it is.
	contrast float64
	// wade holds the same plate tinted toward the water pass's own colour, in a
	// shallow and a deep step. A plate that runs on under the sea keeps its
	// pattern and picks up the water's colour instead of vanishing or lying on
	// the surface as a dry slab.
	wade [routeWadeSteps]*formats.GAFFrame
	// crest holds, per flood step, one frame per lobby colour exactly as
	// logos.gaf numbers them. The badge is laid on the plate and drowns with it:
	// it takes the same water colour at the plate's own depth instead of
	// floating above the sea as surface art.
	crest [routeWadeSteps + 1][]*formats.GAFFrame
}

// routeLampSet carries both lamp colours. The colour names what a box does, not
// who owns it: a load box is lit green and a drop box red on every side, which
// is the one cue that reads the same on an ally's route as on the player's own.
//
// Each side's ladder runs from the lit step to the dimmest one, so a lamp
// breathes through the brightness the art already has instead of hard-switching
// between two frames.
type routeLampSet struct {
	green []*formats.GAFFrame
	red   []*formats.GAFFrame
}

// routeLampArt is the baked lamp art for the current battle HUD.
var routeLampArt routeLampSet

// routeDecks is bound once per battle HUD load, keyed by the side byte a player
// row carries. It is read-only afterwards, so the draw path stays free of
// session access and the preview film paints the same boxes as a battle.
var routeDecks = map[uint8]*routeDeck{}

// buildRouteDecks decodes and bakes the box art for every side in the catalog.
// A missing archive, entry or frame leaves that side without a deck, and the
// draw path then keeps the old rim so a stripped install still shows the boxes.
func buildRouteDecks(fs vfs.FSOps, cat *content.Catalog, pal *palette.Tables, t *world.Terrain) {
	if fs == nil || cat == nil || pal == nil {
		return
	}
	routeDeckPal = pal
	water := routeWaterDeepFallback()
	if got, ok := routeWaterDeepColour(t, pal); ok {
		water = got
	}
	armbldg, err := formats.LoadGAFFile(fs, "textures/armbldg.gaf")
	if err != nil {
		return
	}
	corbldg, err := formats.LoadGAFFile(fs, "textures/corbldg.gaf")
	if err != nil {
		return
	}
	common, err := formats.LoadGAFFile(fs, "anims/commongui.gaf")
	if err != nil {
		return
	}
	logos, err := formats.LoadGAFFile(fs, "textures/logos.gaf")
	if err != nil {
		return
	}

	// BUTTONS0 authors a four-step brightness ladder in its first four frames,
	// but measured they sit within 13% of one another (mean luma 122.9, 106.9,
	// 93.8, 76.5), which at deck scale reads as one steady lamp. The lamp
	// breathes through the brightest frame folded through PALETTE.SHD instead:
	// the same art spread over 122..59 by rows 15/12/9/7, so the pulse is
	// visible at the size the lamp is actually drawn.
	var green []*formats.GAFFrame
	if bright := gafFrame(common, "BUTTONS0", 1); bright != nil {
		for _, row := range routeLampGreenRows {
			f := bright
			if shaded := shadeFrame(pal, bright, row); shaded != nil {
				f = shaded
			}
			green = append(green, f)
		}
	}
	if len(green) == 0 {
		return
	}
	red := cropFrame(gafFrame(armbldg, "ArmPlat02b", 0), 24, 8, 16, 16)
	if red == nil {
		return
	}
	// The red lamp is one frame, so its ladder is that frame folded through
	// PALETTE.SHD: row 15 and above are near identity and the rows below darken,
	// which gives the same four descending steps the green art already carries.
	var redLadder []*formats.GAFFrame
	for _, row := range routeLampRedRows {
		f := red
		if shaded := shadeFrame(pal, red, row); shaded != nil {
			f = shaded
		}
		redLadder = append(redLadder, f)
	}
	routeLampArt = routeLampSet{green: green, red: redLadder}

	for i, side := range cat.Sides {
		if side == nil {
			continue
		}
		if _, ok := sideDeckNames(side.Name); !ok {
			continue
		}
		// Both sides lay the same floor: the silver step of logos.gaf's
		// 32XGouraud, the one frame of its ten that carries no team colour. It is
		// already a flat, evenly lit plate, so it goes on the deck as authored —
		// no flattening, and no contrast push when it is folded onto the water:
		// the plate's own bevels are the only contrast it needs.
		floor := gafFrame(logos, routeDeckEntry, routeDeckNeutralFrame)
		// The silver step is authored one row taller than it is wide (32x33), and
		// the deck steps by the plate's own size, so it is cropped square: a 33-row
		// plate stepped every 32 world units would overlap its neighbour by a row.
		if floor != nil && (int(floor.Width) != routeDeckTile || int(floor.Height) != routeDeckTile) {
			if c := cropFrame(floor, 0, 0, routeDeckTile, routeDeckTile); c != nil {
				floor = c
			}
		}
		contrast := 0.0
		if floor == nil {
			// An install without that frame keeps the side's own masonry, which
			// does need the flatten and the contrast push the plate gets.
			_, src, base, ok := sideDeckSource(side.Name, armbldg, corbldg)
			if !ok || src == nil {
				continue
			}
			floor = flattenDeckFrame(pal, src, 10, 1.0, base)
			contrast = routeWadeContrast
		}
		if floor == nil {
			continue
		}
		deck := &routeDeck{floor: floor, contrast: contrast}
		for i := 0; i < routeWadeSteps; i++ {
			deck.wade[i] = wadeDeckFrame(pal, floor, routeWadeK(i), water, contrast)
		}
		if crest := crestFrames(pal, crestEntry(logos, side.Name)); len(crest) > 0 {
			// Step zero is the dry deck, so a box on land stamps the badge as
			// authored; steps one and up are the water ladder.
			deck.crest[0] = crest
			for i := 0; i < routeWadeSteps; i++ {
				tinted := make([]*formats.GAFFrame, len(crest))
				for j, f := range crest {
					tinted[j] = wadeTintFrame(pal, f, routeWadeK(i), water)
				}
				deck.crest[i+1] = tinted
			}
		}
		routeDecks[uint8(i)] = deck
	}
}

// clearRouteDecks drops the baked art, so a second battle on a different
// palette does not paint the first one's decks.
func clearRouteDecks() {
	for k := range routeDecks {
		delete(routeDecks, k)
	}
	routeLampArt = routeLampSet{}
	routeDeckPal = nil
}

// routeDeckEntry and routeDeckNeutralFrame name the deck plate: logos.gaf's
// 32XGouraud entry, silver step. The ten steps are the ten lobby colours, so the
// silver one is the only neutral plate in the set.
const (
	routeDeckEntry        = "32XGouraud"
	routeDeckNeutralFrame = 2
)

// sideDeckNames reports whether a side has a plate of its own, which is what
// makes it a side the deck is built for at all.
func sideDeckNames(name string) (string, bool) {
	switch {
	case strings.EqualFold(strings.TrimSpace(name), "ARM"):
		return "Arm07c", true
	case strings.EqualFold(strings.TrimSpace(name), "CORE"):
		return "CorCL02", true
	}
	return "", false
}

// sideDeckSource is the plate a side falls back to when the shared neutral frame
// is missing from the install's logos.gaf.
func sideDeckSource(name string, armbldg, corbldg *formats.GAF) (string, *formats.GAFFrame, [3]float64, bool) {
	switch {
	case strings.EqualFold(strings.TrimSpace(name), "ARM"):
		return "Arm07c", gafFrame(armbldg, "Arm07c", 0), [3]float64{routeArmFloorR, routeArmFloorG, routeArmFloorB}, true
	case strings.EqualFold(strings.TrimSpace(name), "CORE"):
		return "CorCL02", gafFrame(corbldg, "CorCL02", 0), [3]float64{routeCorFloorR, routeCorFloorG, routeCorFloorB}, true
	}
	return "", nil, [3]float64{}, false
}

// gafEntry finds one named entry.
func gafEntry(g *formats.GAF, name string) *formats.GAFEntry {
	if g == nil {
		return nil
	}
	entry, ok := g.Find(name)
	if !ok {
		return nil
	}
	return entry
}

// gafFrame finds one frame of one entry by index.
func gafFrame(g *formats.GAF, name string, index int) *formats.GAFFrame {
	entry := gafEntry(g, name)
	if entry == nil || index < 0 || index >= len(entry.Frames) {
		return nil
	}
	return entry.Frames[index].Frame
}

// crestEntry is the GAF entry that carries a side's own badge in the player's
// lobby colour. Retail authors one per side in logos.gaf — Arm32Lt, Core32Lt —
// with ten frames indexed by colour. An install that ships its own logos.gaf
// without that entry still has the shared team-colour logo the score panel
// addresses, and that one is framed the same way, so it is the next choice. A
// missing entry of both kinds leaves the box without a crest rather than
// substituting invented art.
func crestEntry(logos *formats.GAF, sideName string) *formats.GAFEntry {
	if logos == nil {
		return nil
	}
	name := strings.TrimSpace(sideName)
	candidates := make([]string, 0, 3)
	if name != "" {
		title := strings.ToUpper(name[:1]) + strings.ToLower(name[1:])
		// The Gouraud frame is the badge as retail stamps it: the team colour laid
		// on the side's own masonry plate. Its 64x64 art is twice the 32Lt size,
		// which is why the deck draws the crest one plate wide.
		candidates = append(candidates, title+"LogoGouraud", title+"32Lt")
	}
	candidates = append(candidates, sideLogoEntry)
	for _, candidate := range candidates {
		if entry := gafEntry(logos, candidate); entry != nil && len(entry.Frames) > 0 {
			return entry
		}
	}
	// An install that repacks logos.gaf keeps framing a lobby colour the same
	// way: one 32x32 frame per colour. Take that shape as the last choice rather
	// than leaving the box bare, preferring a named logo entry and a ten-colour
	// sequence.
	var byName, byColours, byShape *formats.GAFEntry
	for i := range logos.Entries {
		entry := &logos.Entries[i]
		if len(entry.Frames) == 0 || entry.Frames[0].Frame == nil {
			continue
		}
		if f := entry.Frames[0].Frame; f.Width != 32 || f.Height != 32 {
			continue
		}
		lower := strings.ToLower(entry.Name)
		if strings.Contains(lower, "logo") && byName == nil {
			byName = entry
		}
		if len(entry.Frames) == 10 && byColours == nil {
			byColours = entry
		}
		if byShape == nil {
			byShape = entry
		}
	}
	for _, entry := range []*formats.GAFEntry{byName, byColours, byShape} {
		if entry != nil {
			return entry
		}
	}
	return nil
}

// crestFrames returns each lobby colour's glyph with the plate it is drawn on
// taken off, so the badge sits on the deck rather than on a plate of its own.
func crestFrames(pal *palette.Tables, entry *formats.GAFEntry) []*formats.GAFFrame {
	if entry == nil || pal == nil {
		return nil
	}
	out := make([]*formats.GAFFrame, 0, len(entry.Frames))
	for _, f := range entry.Frames {
		if f.Frame == nil {
			continue
		}
		// The crest is the glyph alone. The retail logo is drawn on the side's own
		// masonry and ships with no transparent background to cut along, so the
		// plate is separated by colour and connectivity rather than by alpha:
		// flood in from the frame border through pixels the size of the border
		// colour, then keep only the islands that belong to the glyph.
		frame := cutCrestPlate(pal, f.Frame)
		if frame == nil || countOpaque(frame) < len(frame.Pixels)/20 {
			frame = f.Frame
		}
		out = append(out, frame)
	}
	return out
}

// cropFrame returns the w x h window at x,y as its own frame, or nil when the
// window falls outside the source.
func cropFrame(f *formats.GAFFrame, x, y, w, h int) *formats.GAFFrame {
	if f == nil || w <= 0 || h <= 0 {
		return nil
	}
	sw, sh := int(f.Width), int(f.Height)
	if x < 0 || y < 0 || x+w > sw || y+h > sh {
		return nil
	}
	out := &formats.GAFFrame{
		Width:       uint16(w),
		Height:      uint16(h),
		ColorKey:    f.ColorKey,
		Pixels:      make([]byte, w*h),
		Transparent: make([]bool, w*h),
	}
	for row := 0; row < h; row++ {
		src := (y+row)*sw + x
		dst := row * w
		copy(out.Pixels[dst:dst+w], f.Pixels[src:src+w])
		copy(out.Transparent[dst:dst+w], f.Transparent[src:src+w])
	}
	return out
}

// flattenDeckFrame removes a deck frame's own light-to-dark ramp, which is what
// makes a tiled plate read as raised masonry: every pixel keeps its deviation
// from the frame's local average and is re-based on one flat tone. The pattern
// survives, the step does not. It runs once per side at load.
func flattenDeckFrame(pal *palette.Tables, f *formats.GAFFrame, radius int, gain float64, base [3]float64) *formats.GAFFrame {
	if pal == nil || f == nil || radius < 1 {
		return nil
	}
	w, h := int(f.Width), int(f.Height)
	if w <= 0 || h <= 0 || len(f.Pixels) < w*h {
		return nil
	}
	rgb := make([]float64, w*h*3)
	opaque := make([]bool, w*h)
	for i := 0; i < w*h; i++ {
		if i < len(f.Transparent) && f.Transparent[i] {
			continue
		}
		c := pal.Base[f.Pixels[i]]
		if c[3] == 0 {
			continue
		}
		opaque[i] = true
		rgb[i*3], rgb[i*3+1], rgb[i*3+2] = float64(c[0]), float64(c[1]), float64(c[2])
	}
	// A separable box blur over the opaque pixels, run twice: close enough to a
	// Gaussian for a 64-pixel plate and far cheaper to get right.
	low := make([]float64, len(rgb))
	copy(low, rgb)
	wsum := make([]float64, w*h)
	for i := range opaque {
		if opaque[i] {
			wsum[i] = 1
		}
	}
	for pass := 0; pass < 2; pass++ {
		low, wsum = boxBlur(low, wsum, w, h, radius)
	}
	out := &formats.GAFFrame{
		Width:       f.Width,
		Height:      f.Height,
		ColorKey:    f.ColorKey,
		Pixels:      make([]byte, w*h),
		Transparent: make([]bool, w*h),
	}
	for i := 0; i < w*h; i++ {
		if !opaque[i] || wsum[i] <= 0 {
			out.Transparent[i] = true
			continue
		}
		var want [3]float64
		for k := 0; k < 3; k++ {
			want[k] = base[k] + (rgb[i*3+k]-low[i*3+k])*gain
		}
		out.Pixels[i] = nearestPalette(pal, want[0], want[1], want[2])
	}
	return out
}

// nearestPalette is the index whose palette entry is closest to one RGB triple,
// skipping the unused entries a retail PALETTE.PAL leaves transparent.
func nearestPalette(pal *palette.Tables, r, g, b float64) byte {
	best, bestDist := byte(0), math.MaxFloat64
	for i := 0; i < 256; i++ {
		c := pal.Base[i]
		if c[3] == 0 {
			continue
		}
		dr := float64(c[0]) - r
		dg := float64(c[1]) - g
		db := float64(c[2]) - b
		d := dr*dr + dg*dg + db*db
		if d < bestDist {
			bestDist, best = d, byte(i)
		}
	}
	return best
}

// boxBlur is one separable blur pass over premultiplied opaque channels.
func boxBlur(src, wsum []float64, w, h, radius int) ([]float64, []float64) {
	tmp := make([]float64, len(src))
	tmpW := make([]float64, w*h)
	// Horizontal.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var acc [3]float64
			var n float64
			for dx := -radius; dx <= radius; dx++ {
				sx := x + dx
				if sx < 0 || sx >= w {
					continue
				}
				i := y*w + sx
				acc[0] += src[i*3]
				acc[1] += src[i*3+1]
				acc[2] += src[i*3+2]
				n += wsum[i]
			}
			i := y*w + x
			if n > 0 {
				tmp[i*3], tmp[i*3+1], tmp[i*3+2] = acc[0]/n, acc[1]/n, acc[2]/n
				tmpW[i] = wsum[i]
			}
		}
	}
	// Vertical.
	out := make([]float64, len(src))
	outW := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var acc [3]float64
			var n float64
			for dy := -radius; dy <= radius; dy++ {
				sy := y + dy
				if sy < 0 || sy >= h {
					continue
				}
				i := sy*w + x
				acc[0] += tmp[i*3]
				acc[1] += tmp[i*3+1]
				acc[2] += tmp[i*3+2]
				n += tmpW[i]
			}
			i := y*w + x
			if n > 0 {
				out[i*3], out[i*3+1], out[i*3+2] = acc[0]/n, acc[1]/n, acc[2]/n
				outW[i] = wsum[i]
			}
		}
	}
	return out, outW
}

// shadeFrame darkens a lamp frame through the retail shade table, so the "off"
// state is the same art one step down rather than a second authored frame.
func shadeFrame(pal *palette.Tables, f *formats.GAFFrame, level int) *formats.GAFFrame {
	if pal == nil || f == nil {
		return nil
	}
	if level < 0 {
		level = 0
	}
	if level > 31 {
		level = 31
	}
	out := &formats.GAFFrame{
		Width:       f.Width,
		Height:      f.Height,
		XOffset:     f.XOffset,
		YOffset:     f.YOffset,
		ColorKey:    f.ColorKey,
		Pixels:      make([]byte, len(f.Pixels)),
		Transparent: append([]bool(nil), f.Transparent...),
	}
	row := pal.Shade[level]
	for i, px := range f.Pixels {
		out.Pixels[i] = row[px]
	}
	return out
}

// drawRouteSkin paints one box's deck, lamp run and crest on the ground. It
// returns false when no deck is bound for the owner's side, which leaves the
// caller free to keep the plain rim on installs whose art is missing.
//
// The deck is laid out in world space and projected per row band, not stamped
// as a screen rectangle. The projection is orthographic with a half-height
// shear, so screen x is a pure translation of world x — a deck column keeps its
// width across the whole box — while screen y moves with the ground height under
// the row. Bands of dragGroundStep world units follow that height, exactly the
// way the drag edge does (routeLineWeight), which is what keeps the plate lying
// on the terrain instead of floating over it on a hillside.
func drawRouteSkin(cl *client.Client, cur *frame.Frame, r frame.TransportRouteView, load bool) bool {
	if cl == nil {
		return false
	}
	x, z, w, h := r.DropX, r.DropZ, r.DropW, r.DropH
	if load {
		x, z, w, h = r.LoadX, r.LoadZ, r.LoadW, r.LoadH
	}
	if w <= 0 || h <= 0 {
		return true
	}
	deck := routeDecks[sideOfOwner(cur, r.Owner)]
	if deck == nil || deck.floor == nil {
		return false
	}
	x0, z0 := int64(x.Floor()), int64(z.Floor())
	x1, z1 := int64((x + w).Floor()), int64((z + h).Floor())
	if x1 <= x0 || z1 <= z0 {
		return true
	}
	// The hook runs inside the frame's world region, where a recorded command
	// must survive until the executor shrinks it, so the bound here is the
	// record extent rather than the framebuffer (§16.3).
	viewW, viewH := cl.RecordSize()
	if viewW <= 0 || viewH <= 0 {
		return true
	}
	// Two ground points on the box's top edge give the box's screen width; the
	// projection's x is independent of height, so this is exact everywhere.
	left := routeProjectGround(cl, dragPoint{int32(x0), int32(z0)})
	right := routeProjectGround(cl, dragPoint{int32(x1), int32(z0)})
	boxWorldW, boxScreenW := x1-x0, int64(right.X-left.X)
	if boxScreenW <= 0 {
		return true
	}
	if right.X < 0 || left.X >= int32(viewW) {
		return true
	}
	// One world unit in screen pixels on this box, used to keep the lamps and
	// the crest at the world size they are laid out at.
	unit := boxScreenW / boxWorldW
	if unit < 1 {
		unit = 1
	}

	// Deck: tiled on the frame's own grid from the box's corner. Each row band is
	// cut wherever the ground under it changes height, because a band painted at
	// one corner's height would bridge a shoreline as a flat slab: the plate has
	// to step down with the ground it lies on, cell by cell. A band that is flat
	// across stays a single blit, so open ground costs what it did before.
	bandWorld := int64(dragGroundStep)
	cellWorld := int64(16) // one map cell is the height lattice's own step
	for tz := z0; tz < z1; tz += routeDeckTile {
		tzEnd := min(tz+routeDeckTile, z1)
		for ty := tz; ty < tzEnd; ty += bandWorld {
			tyEnd := min(ty+bandWorld, tzEnd)
			midZ := (ty + tyEnd) / 2
			srcY, srcH := int(ty-tz), int(tyEnd-ty)
			for tx := x0; tx < x1; tx += routeDeckTile {
				txEnd := min(tx+routeDeckTile, x1)
				flush := func(a, b int64, wade int) {
					if b <= a {
						return
					}
					// Sample at the segment's own middle: a segment is by
					// construction one height, so one sample speaks for it.
					midX := (a + b) / 2
					top := routeProjectGround(cl, dragPoint{int32(midX), int32(ty)})
					bottom := routeProjectGround(cl, dragPoint{int32(midX), int32(tyEnd)})
					destY, destH := int(top.Y), int(bottom.Y-top.Y)
					if destH < 1 {
						destH = 1
					}
					if destY >= viewH || destY+destH <= 0 {
						return
					}
					sxL := left.X + int32((a-x0)*boxScreenW/boxWorldW)
					sxR := left.X + int32((b-x0)*boxScreenW/boxWorldW)
					destW := int(sxR - sxL)
					if destW <= 0 || sxR < 0 || sxL >= int32(viewW) {
						return
					}
					// The plate itself carries only the depth tint. Its movement
					// is the water pass's: the ground blit is handed to the
					// surface as terrain input, so the same shader that warps
					// the seabed warps the deck, at the sea's own amplitude.
					floor := deck.floor
					if wade > 0 {
						if f := deck.wade[wade-1]; f != nil {
							floor = f
						}
					}
					// Bleed one pixel across every interior seam. Two runs of
					// the same frame agree on the seam itself, but each run's
					// integer projection is taken at its own middle, so the next
					// run can land one pixel further out and leave that pixel
					// showing the terrain the plate is supposed to cover.
					srcX0, spanW := int(a-tx), int(b-a)
					dstX, dstW2 := int(sxL), destW
					if a > x0 && srcX0 > 0 {
						srcX0--
						dstX--
						dstW2++
					}
					if b < x1 && srcX0+spanW < int(floor.Width) {
						spanW++
						dstW2++
					}
					srcY0, spanH := srcY, srcH
					dstY, dstH2 := destY, destH
					if ty > tz && srcY0 > 0 {
						srcY0--
						dstY--
						dstH2++
					}
					if tyEnd < tzEnd && srcY0+spanH < int(floor.Height) {
						spanH++
						dstH2++
					}
					cl.UIBlitFrameSourceRectScaledClipped(floor,
						srcX0, srcY0, spanW, spanH,
						dstX, dstY, dstW2, dstH2,
						0, 0, viewW, viewH)
				}
				segStart := tx
				var segY int32
				segWade := 0
				first := true
				for cx := tx; cx < txEnd; cx += cellWorld {
					cxEnd := min(cx+cellWorld, txEnd)
					mx := (cx + cxEnd) / 2
					p := routeProjectGround(cl, dragPoint{int32(mx), int32(midZ)})
					wade := routeDeckWade(cl, mx, midZ)
					if first {
						segY, segWade, first = p.Y, wade, false
						continue
					}
					if p.Y != segY || wade != segWade {
						flush(segStart, cx, segWade)
						segStart, segY, segWade = cx, p.Y, wade
					}
				}
				flush(segStart, txEnd, segWade)
			}
		}
	}

	// Outline shade: one pixel of darkened ground along the plate's own edge. A
	// plate that ends on a hard cut reads as art pasted over the terrain; a pixel
	// of shadow where the two meet reads as a slab set into it. It is a shade
	// strip, not a rim: nothing is added outside the plate, so the box keeps the
	// size of the area it marks.
	if routeDeckPal != nil {
		drawRouteDeckEdge(cl, left, x0, z0, x1, z1, boxScreenW, boxWorldW, viewW, viewH)
	}

	// Lamps float: the deck and the crest above are handed to the water pass as
	// seabed and drown with it, but a berth lamp held under the surface would be
	// tinted and warped by the water it marks, and the run stops reading as the
	// berth scale.
	cl.SetGroundFloat(true)

	// Lamp run: one lamp per berth edge, so the pitch is exactly one berth and
	// the run reads as the berth scale along that side. Green lights a load box,
	// red a drop box; the ladder breathes on the route's own tick, which a replay
	// carries too, so a recording breathes in step with the live battle.
	steps := routeLampArt.green
	if !load {
		steps = routeLampArt.red
	}
	if len(steps) > 0 {
		lampW := int(int64(steps[0].Width) * unit)
		if lampW < 6 {
			lampW = 6
		}
		// Inset by the lamp's own half plus the gap, so every lamp lies wholly
		// inside the plate instead of straddling its edge.
		inset := int64(routeLampWorld/2 + routeLampInsetWorld)
		// The top and bottom runs carry the corners: their first and last lamps
		// are the box's own four corners.
		for _, px := range routeLampRun(x0+inset, x1-inset, routeLampPitch) {
			top, topDepth := routeProjectSurfaceDepth(cl, dragPoint{int32(px), int32(z0 + inset)})
			bottom, bottomDepth := routeProjectSurfaceDepth(cl, dragPoint{int32(px), int32(z1 - inset)})
			center := left.X + int32((px-x0)*boxScreenW/boxWorldW)
			blitRouteLamp(cl, routeLampFrame(steps, r.Tick, topDepth), int(center)-lampW/2, int(top.Y)-lampW/2, lampW, viewW, viewH)
			blitRouteLamp(cl, routeLampFrame(steps, r.Tick, bottomDepth), int(center)-lampW/2, int(bottom.Y)-lampW/2, lampW, viewW, viewH)
		}
		// The side runs leave their ends alone: those two positions are the same
		// two corner points the runs above already lit, and a lamp painted twice
		// in the same place is a lamp that flickers against the water pass.
		for _, pz := range routeLampRunSides(z0+inset, z1-inset, routeLampPitch) {
			leftEdge, leftDepth := routeProjectSurfaceDepth(cl, dragPoint{int32(x0 + inset), int32(pz)})
			rightEdge, rightDepth := routeProjectSurfaceDepth(cl, dragPoint{int32(x1 - inset), int32(pz)})
			lx := left.X + int32(inset*boxScreenW/boxWorldW)
			rx := left.X + int32((x1-x0-inset)*boxScreenW/boxWorldW)
			blitRouteLamp(cl, routeLampFrame(steps, r.Tick, leftDepth), int(lx)-lampW/2, int(leftEdge.Y)-lampW/2, lampW, viewW, viewH)
			blitRouteLamp(cl, routeLampFrame(steps, r.Tick, rightDepth), int(rx)-lampW/2, int(rightEdge.Y)-lampW/2, lampW, viewW, viewH)
		}
	}

	// Crest: the owner's team colour, dead centre of the plate. It is part of the
	// plate, so it is projected onto the ground the plate lies on and takes the
	// same water colour at the same depth; only the lamps ride the surface.
	if wade := routeDeckWade(cl, (x0+x1)/2, (z0+z1)/2); wade >= 0 && wade <= routeWadeSteps {
		if ladder := deck.crest[wade]; len(ladder) > 0 {
			crest := ladder[int(r.Owner)%len(ladder)]
			if cur != nil && int(r.Owner) < len(cur.Players) {
				if row := cur.Players[r.Owner]; row.Present && int(row.Logo) < len(ladder) {
					crest = ladder[row.Logo]
				}
			}
			if crest != nil {
				mid := routeProjectGround(cl, dragPoint{int32((x0 + x1) / 2), int32((z0 + z1) / 2)})
				cw := routeCrestSize * int(unit)
				cl.UIBlitFrameScaledClipped(crest, int(mid.X)-cw/2, int(mid.Y)-cw/2, cw, cw, 0, 0, viewW, viewH)
			}
		}
	}
	cl.SetGroundFloat(false)
	return true
}

// routeEdgeShade is the signed level the plate's outline is folded through:
// level -25 addresses PALETTE.SHD row 7, which lands mid grey at 123 [03 §4.3.2].
const routeEdgeShade = -25

// drawRouteDeckEdge darkens the first pixel of the plate along its four sides,
// band by band, so the strip follows the ground the plate lies on instead of
// being a screen rectangle around it.
func drawRouteDeckEdge(cl *client.Client, left hud.QueuePoint, x0, z0, x1, z1, boxScreenW, boxWorldW int64, viewW, viewH int) {
	if cl == nil || boxWorldW <= 0 {
		return
	}
	step := int64(dragGroundStep)
	if step < 1 {
		step = 1
	}
	clip := func(x, y, w, h int) {
		if w <= 0 || h <= 0 || x >= viewW || y >= viewH || x+w <= 0 || y+h <= 0 {
			return
		}
		cl.UIShadeRect(routeDeckPal, x, y, w, h, routeEdgeShade)
	}
	for x := x0; x < x1; x += step {
		xe := min(x+step, x1)
		mid := (x + xe) / 2
		sx0 := int(left.X + int32((x-x0)*boxScreenW/boxWorldW))
		sx1 := int(left.X + int32((xe-x0)*boxScreenW/boxWorldW))
		if sx1 <= sx0 {
			continue
		}
		top := routeProjectGround(cl, dragPoint{int32(mid), int32(z0)})
		bottom := routeProjectGround(cl, dragPoint{int32(mid), int32(z1 - 1)})
		clip(sx0, int(top.Y), sx1-sx0, 1)
		clip(sx0, int(bottom.Y)+1, sx1-sx0, 1)
	}
	for z := z0; z < z1; z += step {
		ze := min(z+step, z1)
		mid := (z + ze) / 2
		t0 := routeProjectGround(cl, dragPoint{int32(x0), int32(z)})
		t1 := routeProjectGround(cl, dragPoint{int32(x0), int32(ze)})
		edgeLeft := routeProjectGround(cl, dragPoint{int32(x0), int32(mid)})
		edgeRight := routeProjectGround(cl, dragPoint{int32(x1 - 1), int32(mid)})
		h := int(t1.Y - t0.Y)
		if h < 1 {
			h = 1
		}
		clip(int(edgeLeft.X), int(t0.Y), 1, h)
		clip(int(edgeRight.X)+1, int(t0.Y), 1, h)
	}
}

// routeLampBreath is the breathing order over the lamp's brightness ladder:
// up, hold, down, hold. Six steps of routeLampStepTicks make the cycle.
var routeLampBreath = [6]int{0, 1, 2, 3, 2, 1}

// routeLampRedRows is the red lamp's ladder, one PALETTE.SHD row per step,
// brightest first. Rows 15 and above are near identity and the low rows darken
// [03 §4.3.2], so the red step it down the table exactly as the green art's own
// four frames step down.
var routeLampRedRows = []int{31, 12, 9, 7}

// routeLampGreenRows folds the bright green frame down the same way: row 15 and
// above are identity, so the first step is the frame itself.
var routeLampGreenRows = []int{15, 12, 9, 7}

// routeLampFrame picks the step one lamp shows now: the breathing step, dropped
// by routeLampSubmergedStep where the lamp stands over water.
func routeLampFrame(steps []*formats.GAFFrame, tick uint32, depth numeric.Fixed) *formats.GAFFrame {
	if len(steps) == 0 {
		return nil
	}
	i := int((tick / routeLampStepTicks) % uint32(len(routeLampBreath)))
	idx := routeLampBreath[i]
	if depth > 0 {
		idx += routeLampSubmergedStep
	}
	if idx >= len(steps) {
		idx = len(steps) - 1
	}
	return steps[idx]
}

// blitRouteLamp stamps one lamp at a screen size, clipped to the view.
func blitRouteLamp(cl *client.Client, lamp *formats.GAFFrame, x, y, size, viewW, viewH int) {
	if lamp == nil || x+size < 0 || y+size < 0 || x >= viewW || y >= viewH {
		return
	}
	cl.UIBlitFrameScaledClipped(lamp, x, y, size, size, 0, 0, viewW, viewH)
}

// sideOfOwner is the side byte a player slot plays, which selects the deck.
func sideOfOwner(cur *frame.Frame, owner uint8) uint8 {
	if cur == nil || int(owner) >= len(cur.Players) {
		return 0
	}
	return cur.Players[owner].Side
}

// routeLampRun returns the lamp positions along one axis. Both ends always get
// one — that is what puts a lamp in each corner of the box — and the rest is
// spread evenly between them at the old pitch, so the run still reads as the
// berth scale. A span too short to hold a second step carries only its two end
// lamps rather than bunching a third one in the middle.
func routeLampRun(lo, hi, step int64) []int64 {
	if hi < lo || step <= 0 {
		return nil
	}
	span := hi - lo
	if span == 0 {
		return []int64{lo}
	}
	// Round to the nearest whole number of steps, then drop a step while the
	// even spacing would crowd the lamps noticeably closer than the pitch: a span
	// that only just fits a second step keeps its two end lamps instead.
	n := int((span + step/2) / step)
	if n < 1 {
		n = 1
	}
	for n > 1 && span/int64(n) < step*4/5 {
		n--
	}
	if n > 256 {
		n = 256
	}
	out := make([]int64, 0, n+1)
	for i := 0; i <= n; i++ {
		// The last position is pinned to hi so the two ends are exact and the
		// corners land on the corners.
		if i == n {
			out = append(out, hi)
			break
		}
		out = append(out, lo+int64(i)*span/int64(n))
	}
	return out
}

// routeLampRunSides is routeLampRun without the two end lamps, for the pair of
// runs whose ends coincide with another pair's.
func routeLampRunSides(lo, hi, step int64) []int64 {
	run := routeLampRun(lo, hi, step)
	if len(run) < 3 {
		return nil
	}
	return run[1 : len(run)-1]
}

// routeDeckWade classifies the ground under a world point for the deck: zero is
// dry, one to routeWadeSteps is the water step, growing with depth so the tint
// follows the contour.
func routeDeckWade(cl *client.Client, x, z int64) int {
	depth := cl.WaterDepthAt(numeric.FixedFromInt(x), numeric.FixedFromInt(z))
	if depth <= routeWadeShore {
		return 0
	}
	span := float64(routeWadeDeep - routeWadeShore)
	frac := float64(depth-routeWadeShore) / span
	if frac > 1 {
		frac = 1
	}
	step := 1 + int(frac*float64(routeWadeSteps-1)+0.5)
	if step > routeWadeSteps {
		step = routeWadeSteps
	}
	return step
}

// routeWadeK is the tint strength of step i, zero-based.
func routeWadeK(i int) float64 {
	if routeWadeSteps <= 1 {
		return routeWadeMaxK
	}
	frac := float64(i) / float64(routeWadeSteps-1)
	return routeWadeMinK + (routeWadeMaxK-routeWadeMinK)*frac
}

// wadeDeckFrame returns a copy of a flattened plate tinted toward the water
// colour by k, quantised back onto the installed palette.
//
// The tint is multiplicative against the plate's own mean luminance rather than
// a straight blend toward one flat colour. A blend collapses a plate that spans
// only a few percent of brightness: every pixel lands on the same palette entry
// and the bevelled pattern disappears, which reads as a solid blue slab with the
// wrong index rather than as a plate under water. Scaling the water colour by
// each pixel's brightness relative to the plate keeps the pattern on the
// palette's own blue ramp. Alpha and the transparent mask are carried
// unchanged, so the plate keeps the exact shape it had on dry ground.
func wadeDeckFrame(pal *palette.Tables, f *formats.GAFFrame, k float64, water [3]float64, contrast float64) *formats.GAFFrame {
	if pal == nil || f == nil || len(f.Pixels) == 0 {
		return nil
	}
	sum, count := 0.0, 0
	for i, index := range f.Pixels {
		if f.Transparent != nil && i < len(f.Transparent) && f.Transparent[i] {
			continue
		}
		c := pal.Base[index]
		if c[3] == 0 {
			continue
		}
		sum += luma255(c[0], c[1], c[2])
		count++
	}
	if count == 0 {
		return nil
	}
	mean := sum / float64(count)
	// A plate repeats a few dozen palette entries, so the nearest-entry search
	// runs once per distinct entry instead of once per pixel.
	cache := make(map[byte]byte, 96)
	out := *f
	out.Pixels = make([]byte, len(f.Pixels))
	if f.Transparent != nil {
		out.Transparent = make([]bool, len(f.Transparent))
		copy(out.Transparent, f.Transparent)
	}
	for i, index := range f.Pixels {
		if f.Transparent != nil && i < len(f.Transparent) && f.Transparent[i] {
			continue
		}
		if mapped, ok := cache[index]; ok {
			out.Pixels[i] = mapped
			continue
		}
		c := pal.Base[index]
		if c[3] == 0 {
			continue
		}
		rel := 1.0
		if mean > 1 && contrast > 0 {
			// The plate's own contrast is a few percent after flattening, so the
			// relative brightness is expanded before it rides the water colour;
			// at its original scale every pixel quantises to one palette entry.
			rel = clampFloat(1+(luma255(c[0], c[1], c[2])/mean-1)*contrast, 0.55, 1.5)
		}
		r := float64(c[0])*(1-k) + water[0]*rel*k
		g := float64(c[1])*(1-k) + water[1]*rel*k
		b := float64(c[2])*(1-k) + water[2]*rel*k
		out.Pixels[i] = nearestPalette(pal, r, g, b)
		cache[index] = out.Pixels[i]
	}
	return &out
}

// routeCrestPlateSlack is how far a pixel may sit from the frame's border colour
// and still count as plate: retail draws the badge on shaded masonry, so an
// exact match would leave the plate's own edges behind.
const routeCrestPlateSlack = 52

// routeCrestEdgeBand, routeCrestEdgeSat and routeCrestEdgeLift describe the
// plate's lit edge: within this many pixels of the frame border, a pixel this
// colourless and this much brighter than the plate is the plate's own highlight
// running along the frame, not badge. It only applies to a badge that carries
// colour of its own — a badge in a grey lobby colour cannot be told apart from
// the plate by colour at all, and is left as it comes.
const (
	routeCrestEdgeBand = 7
	routeCrestEdgeSat  = 20
	routeCrestEdgeLift = 10
)

// routeCrestIslandShare is how big a leftover island has to be, as a fraction of
// the badge itself, to be part of the badge. The plate's shading leaves islands
// of its own that the border flood cannot reach — a lit corner here, a shadowed
// step there — and they are a few percent of the glyph, so they go.
const routeCrestIslandShare = 0.25

// cutCrestPlate separates the glyph from the masonry plate it is drawn on. The
// plate is the region of border-coloured pixels connected to the frame border;
// the glyph, its outline and anything the glyph encloses are not reachable from
// the border through plate-coloured pixels, so they stay. Whatever is left is
// then held to routeCrestIslandShare, so the plate's own shaded leftovers go.
func cutCrestPlate(pal *palette.Tables, f *formats.GAFFrame) *formats.GAFFrame {
	if pal == nil || f == nil || len(f.Pixels) == 0 {
		return nil
	}
	w, h := int(f.Width), int(f.Height)
	if w <= 0 || h <= 0 || len(f.Pixels) < w*h {
		return nil
	}
	opaque := func(i int) bool {
		if f.Transparent != nil && i < len(f.Transparent) && f.Transparent[i] {
			return false
		}
		return pal.Base[f.Pixels[i]][3] != 0
	}
	var ref [3]int
	n := 0
	for x := 0; x < w; x++ {
		for _, i := range [2]int{x, (h-1)*w + x} {
			if !opaque(i) {
				continue
			}
			c := pal.Base[f.Pixels[i]]
			ref[0] += int(c[0])
			ref[1] += int(c[1])
			ref[2] += int(c[2])
			n++
		}
	}
	for y := 0; y < h; y++ {
		for _, i := range [2]int{y * w, y*w + w - 1} {
			if !opaque(i) {
				continue
			}
			c := pal.Base[f.Pixels[i]]
			ref[0] += int(c[0])
			ref[1] += int(c[1])
			ref[2] += int(c[2])
			n++
		}
	}
	if n == 0 {
		return nil
	}
	for k := range ref {
		ref[k] /= n
	}
	plate := make([]bool, w*h)
	for i := range plate {
		if !opaque(i) {
			continue
		}
		c := pal.Base[f.Pixels[i]]
		d := 0
		for k := 0; k < 3; k++ {
			v := int(c[k]) - ref[k]
			if v < 0 {
				v = -v
			}
			if v > d {
				d = v
			}
		}
		plate[i] = d <= routeCrestPlateSlack
	}
	cut := make([]bool, w*h)
	queue := make([]int, 0, w*h)
	push := func(i int) {
		if plate[i] && !cut[i] {
			cut[i] = true
			queue = append(queue, i)
		}
	}
	for x := 0; x < w; x++ {
		push(x)
		push((h-1)*w + x)
	}
	for y := 0; y < h; y++ {
		push(y * w)
		push(y*w + w - 1)
	}
	for head := 0; head < len(queue); head++ {
		i := queue[head]
		x, y := i%w, i/w
		if x > 0 {
			push(i - 1)
		}
		if x+1 < w {
			push(i + 1)
		}
		if y > 0 {
			push(i - w)
		}
		if y+1 < h {
			push(i + w)
		}
	}
	keep := make([]bool, w*h)
	for i := range keep {
		keep[i] = opaque(i) && !cut[i]
	}
	keepBadgeIslands(keep, w, h, routeCrestIslandShare)
	stripCrestLitEdge(keep, pal, f, w, h, ref)
	keepBadgeIslands(keep, w, h, routeCrestIslandShare)
	out := *f
	out.Pixels = make([]byte, len(f.Pixels))
	copy(out.Pixels, f.Pixels)
	out.Transparent = make([]bool, len(f.Pixels))
	for i := range out.Transparent {
		out.Transparent[i] = !keep[i]
	}
	return &out
}

// stripCrestLitEdge takes the plate's lit edge off the border of the frame. The
// flood cannot reach it: retail draws it brighter than the plate it bounds, so
// it sits outside the border colour, and it touches the glyph, so holding to the
// badge's own islands keeps it. It is bounded, though — a colourless band within
// routeCrestEdgeBand of the frame border, brighter than the plate — and that is
// what this drops, but only when the badge has colour to spare. In a grey lobby
// colour the glyph is the same colour as the edge it sits near, so nothing here
// can separate them and the frame is left alone.
func stripCrestLitEdge(keep []bool, pal *palette.Tables, f *formats.GAFFrame, w, h int, ref [3]int) {
	if pal == nil || f == nil || len(keep) < w*h {
		return
	}
	colour, lift := 0, 0
	for i := 0; i < w*h; i++ {
		if !keep[i] {
			continue
		}
		c := pal.Base[f.Pixels[i]]
		colour += routeCrestSaturation(c)
		lift++
	}
	if lift == 0 || colour/lift < routeCrestEdgeSat {
		return
	}
	refLum := (ref[0] + ref[1] + ref[2]) / 3
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			if !keep[i] {
				continue
			}
			if minInt(minInt(x, w-1-x), minInt(y, h-1-y)) >= routeCrestEdgeBand {
				continue
			}
			c := pal.Base[f.Pixels[i]]
			if routeCrestSaturation(c) >= routeCrestEdgeSat {
				continue
			}
			if (int(c[0])+int(c[1])+int(c[2]))/3 <= refLum+routeCrestEdgeLift {
				continue
			}
			keep[i] = false
		}
	}
}

// routeCrestSaturation is the distance between a colour's brightest and dimmest
// channel: zero for anything on the grey axis, and the plate and its lit edge
// are both on it.
func routeCrestSaturation(c [4]uint8) int {
	hi, lo := int(c[0]), int(c[0])
	for _, v := range []int{int(c[1]), int(c[2])} {
		if v > hi {
			hi = v
		}
		if v < lo {
			lo = v
		}
	}
	return hi - lo
}

// minInt is the smaller of two ints.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// keepBadgeIslands keeps only the islands that belong to the badge: the largest
// one and anything at least share of it. A glyph split into separate strokes
// keeps its pieces; the plate's leftovers, a few percent of the glyph, go.
func keepBadgeIslands(keep []bool, w, h int, share float64) {
	if share <= 0 {
		return
	}
	seen := make([]bool, w*h)
	var sizes []int
	var members [][]int
	island := make([]int, 0, 64)
	queue := make([]int, 0, 64)
	for start := range keep {
		if !keep[start] || seen[start] {
			continue
		}
		island = island[:0]
		queue = queue[:0]
		seen[start] = true
		queue = append(queue, start)
		for head := 0; head < len(queue); head++ {
			i := queue[head]
			island = append(island, i)
			x, y := i%w, i/w
			if x > 0 && keep[i-1] && !seen[i-1] {
				seen[i-1] = true
				queue = append(queue, i-1)
			}
			if x+1 < w && keep[i+1] && !seen[i+1] {
				seen[i+1] = true
				queue = append(queue, i+1)
			}
			if y > 0 && keep[i-w] && !seen[i-w] {
				seen[i-w] = true
				queue = append(queue, i-w)
			}
			if y+1 < h && keep[i+w] && !seen[i+w] {
				seen[i+w] = true
				queue = append(queue, i+w)
			}
		}
		members = append(members, append([]int(nil), island...))
		sizes = append(sizes, len(island))
	}
	largest := 0
	for _, n := range sizes {
		if n > largest {
			largest = n
		}
	}
	if largest == 0 {
		return
	}
	floor := int(float64(largest) * share)
	for i, n := range sizes {
		if n >= floor {
			continue
		}
		for _, px := range members[i] {
			keep[px] = false
		}
	}
}

// countOpaque counts the pixels a frame would actually stamp.
func countOpaque(f *formats.GAFFrame) int {
	if f == nil {
		return 0
	}
	n := 0
	for i := range f.Pixels {
		if f.Transparent != nil && i < len(f.Transparent) && f.Transparent[i] {
			continue
		}
		n++
	}
	return n
}

// wadeTintFrame folds a frame onto the water colour with no contrast push: the
// plate's flat masonry needs its texture expanded to survive the fold at all,
// while a badge already carries its own drawn contrast and only has to take the
// water's colour at the depth it stands.
func wadeTintFrame(pal *palette.Tables, f *formats.GAFFrame, k float64, water [3]float64) *formats.GAFFrame {
	if pal == nil || f == nil || len(f.Pixels) == 0 {
		return nil
	}
	out := *f
	out.Pixels = make([]byte, len(f.Pixels))
	if f.Transparent != nil {
		out.Transparent = make([]bool, len(f.Transparent))
		copy(out.Transparent, f.Transparent)
	}
	cache := make(map[byte]byte, 96)
	for i, index := range f.Pixels {
		if f.Transparent != nil && i < len(f.Transparent) && f.Transparent[i] {
			continue
		}
		if mapped, ok := cache[index]; ok {
			out.Pixels[i] = mapped
			continue
		}
		c := pal.Base[index]
		if c[3] == 0 {
			continue
		}
		r := float64(c[0])*(1-k) + water[0]*k
		g := float64(c[1])*(1-k) + water[1]*k
		b := float64(c[2])*(1-k) + water[2]*k
		out.Pixels[i] = nearestPalette(pal, r, g, b)
		cache[index] = out.Pixels[i]
	}
	return &out
}

func luma255(r, g, b byte) float64 {
	return 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// routeWaterDeepFallback is the colour a map with no sea gets: the navy the
// plate took before any of this existed.
func routeWaterDeepFallback() [3]float64 {
	return [3]float64{routeWaterR, routeWaterG, routeWaterB}
}

// routeWaterDeepColour measures the one colour a flooded plate fades into: the
// mean of the painted sea bed over the deepest cells of the map. Every step
// blends the plate towards this single colour by how deep it stands, so a plate
// on a shelf keeps most of its own tone and one over a trench takes the trench's
// — the water colour is the far end of one line, never a per-band palette that
// could land on a blue tile somewhere in the middle.
//
// The measured colour is greened if it comes out blue-dominant (b above g): a
// sea bed can be painted anything, but a deck that turns blue reads as a hole,
// and grey blended into green cannot produce blue, so the target itself is held
// to that.
func routeWaterDeepColour(t *world.Terrain, pal *palette.Tables) ([3]float64, bool) {
	var out [3]float64
	if t == nil || pal == nil || t.SeaLevel == 0 || len(t.TileSet) == 0 || len(t.TileIndices) == 0 || len(t.Plot) == 0 {
		return out, false
	}
	cellW, cellH := int(t.CellW), int(t.CellH)
	if cellW <= 0 || cellH <= 0 || len(t.Plot) < cellW*cellH {
		return out, false
	}
	tileW, tileH := cellW/2, cellH/2
	if tileW <= 0 || tileH <= 0 || len(t.TileIndices) < tileW*tileH {
		return out, false
	}
	sea := int(t.SeaLevel)
	shore := int(routeWadeShore >> 16)
	deep := int(routeWadeDeep >> 16)
	if deep <= shore {
		deep = shore + 1
	}
	// Only the deepest third of the flooded range is sampled, so a shelf's own
	// colour cannot pull the far end of the blend towards the shore.
	cut := shore + (deep-shore)*2/3
	var sum [3]float64
	var n int
	for cz := 0; cz < cellH; cz++ {
		for cx := 0; cx < cellW; cx++ {
			if sea-int(t.Plot[cz*cellW+cx].Height()) < cut {
				continue
			}
			wx, wz := cx*16+8, cz*16+8
			tx, tz := wx>>5, wz>>5
			if tx < 0 || tz < 0 || tx >= tileW || tz >= tileH {
				continue
			}
			tileIdx := t.TileIndices[tz*tileW+tx]
			if int(tileIdx) >= len(t.TileSet) {
				continue
			}
			tile := &t.TileSet[tileIdx]
			c := pal.Base[tile[(wz&31)*32+(wx&31)]]
			if c[3] == 0 {
				continue
			}
			sum[0] += float64(c[0])
			sum[1] += float64(c[1])
			sum[2] += float64(c[2])
			n++
		}
	}
	if n == 0 {
		return out, false
	}
	out = [3]float64{sum[0] / float64(n), sum[1] / float64(n), sum[2] / float64(n)}
	if out[2] > out[1] {
		out[2] = out[1]
	}
	return out, true
}
