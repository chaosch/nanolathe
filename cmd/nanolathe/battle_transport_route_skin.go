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
	// take. The first step only dims the plate; the last leaves a trace of the
	// pattern inside the water colour.
	routeWadeMinK = 0.20
	routeWadeMaxK = 0.88
	// routeWadeSteps is how many flooded plates a deck carries. Six steps across
	// the shore-to-deep span is fine enough to read as a gradient along a
	// contour and still cheap to bake once at load.
	routeWadeSteps = 6
	// routeWadeContrast expands a plate's own brightness spread before it is
	// folded onto the water colour, so the bevelled pattern survives quantisation
	// instead of collapsing to one palette entry.
	routeWadeContrast = 2.5
	// routeLampWorld is one lamp's side. The lamps sit wholly inside the plate,
	// so they read as inlays in the deck rather than studs sticking out of it.
	routeLampWorld = 16
	// routeDeckTile is the retail deck frame's own size; the deck is tiled, not
	// scaled, because a scaled plate would break the pattern.
	routeDeckTile = 64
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
	// routeLampTicks is half the blink period in simulation ticks: 90 ticks is
	// three seconds at the simulation's 30 ticks per second, so the run is lit
	// for three and dark for three.
	routeLampTicks = 90
	// routeCrestSize is the crest's on-screen size, matching the 32x32 logo
	// frames the score panel already reads.
	routeCrestSize = 32
	// routeDeckFloor is the flattest base tone each deck is pulled onto. The
	// frames carry their own shading; flattenDeckFrame removes it, and these
	// two tones keep ARM navy and CORE stone apart without any team colour.
	routeArmFloorR, routeArmFloorG, routeArmFloorB = 34, 48, 78
	routeCorFloorR, routeCorFloorG, routeCorFloorB = 104, 104, 104
)

// routeWaterR/G/B is the water a flooded plate is folded onto, on the 0..255
// scale the palette is quantised to. It is the deep-sea tone the surface reads
// as, not the pale crest highlight the shader mixes in on top: at the bottom of
// the water the painted sea is a dark navy, and a plate under it has to
// disappear into that navy rather than glow pale blue. Every map paints its own
// sea, so buildRouteDecks replaces these with the colour sampled from the map's
// own deepest water; the values here are only what a map with no sea falls back
// to.
var routeWaterR, routeWaterG, routeWaterB = 38.0, 72.0, 122.0

// routeDeck is one side's ground plate and crest.
type routeDeck struct {
	floor *formats.GAFFrame
	// wade holds the same plate tinted toward the water pass's own colour, in a
	// shallow and a deep step. A plate that runs on under the sea keeps its
	// pattern and picks up the water's colour instead of vanishing or lying on
	// the surface as a dry slab.
	wade [routeWadeSteps]*formats.GAFFrame
	// crest holds one frame per lobby colour, exactly as logos.gaf numbers them.
	crest []*formats.GAFFrame
}

// routeLampSet carries both lamp colours. The colour names what a box does, not
// who owns it: a load box is lit green and a drop box red on every side, which
// is the one cue that reads the same on an ally's route as on the player's own.
type routeLampSet struct {
	greenOn, greenOff *formats.GAFFrame
	redOn, redOff     *formats.GAFFrame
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
	if r, g, b, ok := routeWaterColour(t, pal); ok {
		routeWaterR, routeWaterG, routeWaterB = r, g, b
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

	// BUTTONS0 authors a four-step brightness ladder in its first four frames:
	// 2 is the dark step, then 0, 3 and 1 in rising order. A lamp that blinks
	// has to use the ends of that ladder, so the lit frame is 1 and the dark one
	// 2; frame 0 is a dim step and reads as a lamp that never comes on.
	green := gafFrame(common, "BUTTONS0", 1)
	greenDim := gafFrame(common, "BUTTONS0", 2)
	if green == nil {
		green = gafFrame(common, "BUTTONS0", 0)
	}
	if green == nil {
		return
	}
	if greenDim == nil {
		greenDim = shadeFrame(pal, green, routeLampDarkRow)
	}
	red := cropFrame(gafFrame(armbldg, "ArmPlat02b", 0), 24, 8, 16, 16)
	if red == nil {
		return
	}
	// PALETTE.SHD's middle row 15 is near-identity and the rows below it darken,
	// so a dark lamp takes a row near the bottom of the table. Row 16 darkened
	// almost nothing, which is why a lit red lamp never went out.
	redDim := shadeFrame(pal, red, routeLampDarkRow)
	routeLampArt = routeLampSet{greenOn: green, greenOff: greenDim, redOn: red, redOff: redDim}

	for i, side := range cat.Sides {
		if side == nil {
			continue
		}
		var (
			floor *formats.GAFFrame
			src   *formats.GAFFrame
			entry string
			base  [3]float64
		)
		switch {
		case strings.EqualFold(strings.TrimSpace(side.Name), "ARM"):
			entry = "Arm07c"
			src = gafFrame(armbldg, entry, 0)
			base = [3]float64{routeArmFloorR, routeArmFloorG, routeArmFloorB}
		case strings.EqualFold(strings.TrimSpace(side.Name), "CORE"):
			entry = "CorCL02"
			src = gafFrame(corbldg, entry, 0)
			base = [3]float64{routeCorFloorR, routeCorFloorG, routeCorFloorB}
		default:
			continue
		}
		if src == nil {
			continue
		}
		floor = flattenDeckFrame(pal, src, 10, 1.0, base)
		if floor == nil {
			continue
		}
		deck := &routeDeck{floor: floor}
		for i := 0; i < routeWadeSteps; i++ {
			deck.wade[i] = wadeDeckFrame(pal, floor, routeWadeK(i))
		}
		if crest := crestFrames(pal, crestEntry(logos, side.Name)); len(crest) > 0 {
			deck.crest = crest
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
		candidates = append(candidates, title+"32Lt")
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

// crestFrames takes the ordinary raster of each frame and drops the pale plate
// the retail logo frames are drawn on, so the crest stamps as a crest and not as
// a grey square. The plate is desaturated; the crest itself carries the team
// colour, which is what the chroma test keys on.
func crestFrames(pal *palette.Tables, entry *formats.GAFEntry) []*formats.GAFFrame {
	if entry == nil || pal == nil {
		return nil
	}
	out := make([]*formats.GAFFrame, 0, len(entry.Frames))
	for _, f := range entry.Frames {
		if f.Frame == nil {
			continue
		}
		// The crest is the glyph alone: a retail logo is drawn on a flat plate
		// of its own, and on the deck that plate reads as a sticker over the
		// masonry. The plate is cut by flooding in from the frame border.
		frame := cutFramePlate(pal, f.Frame)
		// If the cut ate almost the whole frame the plate was the picture; keep
		// the frame as authored rather than leave an empty square.
		if frame == nil || opaqueFramePixels(frame) < len(frame.Pixels)/20 {
			frame = f.Frame
		}
		out = append(out, frame)
	}
	return out
}

// opaqueFramePixels counts the pixels a frame would actually stamp.
func opaqueFramePixels(f *formats.GAFFrame) int {
	if f == nil {
		return 0
	}
	n := 0
	for i := range f.Pixels {
		if i < len(f.Transparent) && f.Transparent[i] {
			continue
		}
		n++
	}
	return n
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

// chromaFrame drops every pixel whose colour is close to grey: the crest keeps
// its team-coloured body and loses the pale plate it was authored on.
// cutFramePlate removes the flat plate a retail logo is drawn on. The flood
// starts at every border pixel and walks through pixels whose colour matches
// the colour it started from, so the glyph survives together with anything the
// glyph encloses, and a logo authored without a plate is left alone because the
// walk finds nothing flat to eat.
func cutFramePlate(pal *palette.Tables, f *formats.GAFFrame) *formats.GAFFrame {
	if pal == nil || f == nil || len(f.Pixels) == 0 {
		return nil
	}
	w, h := int(f.Width), int(f.Height)
	if w <= 0 || h <= 0 {
		return nil
	}
	out := &formats.GAFFrame{
		Width:       f.Width,
		Height:      f.Height,
		XOffset:     f.XOffset,
		YOffset:     f.YOffset,
		ColorKey:    f.ColorKey,
		Pixels:      append([]byte(nil), f.Pixels...),
		Transparent: make([]bool, len(f.Pixels)),
	}
	for i := range out.Transparent {
		if f.Transparent != nil && i < len(f.Transparent) && f.Transparent[i] {
			out.Transparent[i] = true
		}
	}
	// A plate is one flat colour plus its own shading; the tolerance spans that
	// shading and stops well short of the glyph's own colours.
	const plateTolerance = 60.0
	seen := make([]bool, len(f.Pixels))
	queue := make([]int, 0, len(f.Pixels))
	border := make([]int, 0, 2*(w+h))
	for x := 0; x < w; x++ {
		border = append(border, x, (h-1)*w+x)
	}
	for y := 0; y < h; y++ {
		border = append(border, y*w, y*w+w-1)
	}
	closer := func(a, b [3]float64) float64 {
		dr, dg, db := a[0]-b[0], a[1]-b[1], a[2]-b[2]
		return dr*dr + dg*dg + db*db
	}
	for _, seed := range border {
		if seed < 0 || seed >= len(f.Pixels) || seen[seed] || out.Transparent[seed] {
			continue
		}
		sc := pal.Base[out.Pixels[seed]]
		if sc[3] == 0 {
			out.Transparent[seed] = true
			seen[seed] = true
			continue
		}
		plate := [3]float64{float64(sc[0]), float64(sc[1]), float64(sc[2])}
		queue = queue[:0]
		queue = append(queue, seed)
		seen[seed] = true
		for len(queue) > 0 {
			i := queue[len(queue)-1]
			queue = queue[:len(queue)-1]
			c := pal.Base[out.Pixels[i]]
			col := [3]float64{float64(c[0]), float64(c[1]), float64(c[2])}
			if closer(col, plate) > plateTolerance*plateTolerance {
				continue
			}
			out.Transparent[i] = true
			x, y := i%w, i/w
			next := [4][2]int{{x - 1, y}, {x + 1, y}, {x, y - 1}, {x, y + 1}}
			for _, n := range next {
				if n[0] < 0 || n[1] < 0 || n[0] >= w || n[1] >= h {
					continue
				}
				j := n[1]*w + n[0]
				if j >= len(f.Pixels) || seen[j] {
					continue
				}
				seen[j] = true
				queue = append(queue, j)
			}
		}
	}
	return out
}

func chromaFrame(pal *palette.Tables, f *formats.GAFFrame, threshold int) *formats.GAFFrame {
	if pal == nil || f == nil {
		return nil
	}
	out := &formats.GAFFrame{
		Width:       f.Width,
		Height:      f.Height,
		XOffset:     f.XOffset,
		YOffset:     f.YOffset,
		ColorKey:    f.ColorKey,
		Pixels:      append([]byte(nil), f.Pixels...),
		Transparent: append([]bool(nil), f.Transparent...),
	}
	for i := range out.Pixels {
		if out.Transparent[i] {
			continue
		}
		c := pal.Base[out.Pixels[i]]
		if c[3] == 0 {
			out.Transparent[i] = true
			continue
		}
		hi, lo := int(c[0]), int(c[0])
		for _, v := range c[1:3] {
			if int(v) > hi {
				hi = int(v)
			}
			if int(v) < lo {
				lo = int(v)
			}
		}
		if hi-lo <= threshold {
			out.Transparent[i] = true
		}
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
					cl.UIBlitFrameSourceRectScaledClipped(floor,
						int(a-tx), srcY, int(b-a), srcH,
						int(sxL), destY, destW, destH,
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

	// Lamp run: one lamp per berth edge, so the pitch is exactly one berth and
	// the run reads as the berth scale along that side. Green lights a load box,
	// red a drop box; the lamps blink on the route's own tick, which a replay
	// carries too, so a recording blinks in step with the live battle.
	lamp := routeLampArt.greenOn
	dark := routeLampArt.greenOff
	if !load {
		lamp, dark = routeLampArt.redOn, routeLampArt.redOff
	}
	if (r.Tick/routeLampTicks)%2 == 1 && dark != nil {
		lamp = dark
	}
	if lamp != nil {
		lampW := int(int64(lamp.Width) * unit)
		if lampW < 6 {
			lampW = 6
		}
		// Inset by the lamp's own half plus the gap, so every lamp lies wholly
		// inside the plate instead of straddling its edge.
		inset := int64(routeLampWorld/2 + routeLampInsetWorld)
		for _, px := range routeLampRun(x0+inset, x1-inset, routeLampPitch) {
			top := routeProjectSurface(cl, dragPoint{int32(px), int32(z0 + inset)})
			bottom := routeProjectSurface(cl, dragPoint{int32(px), int32(z1 - inset)})
			center := left.X + int32((px-x0)*boxScreenW/boxWorldW)
			blitRouteLamp(cl, lamp, int(center)-lampW/2, int(top.Y)-lampW/2, lampW, viewW, viewH)
			blitRouteLamp(cl, lamp, int(center)-lampW/2, int(bottom.Y)-lampW/2, lampW, viewW, viewH)
		}
		for _, pz := range routeLampRun(z0+inset, z1-inset, routeLampPitch) {
			leftEdge := routeProjectSurface(cl, dragPoint{int32(x0 + inset), int32(pz)})
			rightEdge := routeProjectSurface(cl, dragPoint{int32(x1 - inset), int32(pz)})
			lx := left.X + int32(inset*boxScreenW/boxWorldW)
			rx := left.X + int32((x1-x0-inset)*boxScreenW/boxWorldW)
			blitRouteLamp(cl, lamp, int(lx)-lampW/2, int(leftEdge.Y)-lampW/2, lampW, viewW, viewH)
			blitRouteLamp(cl, lamp, int(rx)-lampW/2, int(rightEdge.Y)-lampW/2, lampW, viewW, viewH)
		}
	}

	// Crest: the owner's team colour, dead centre of the plate.
	if len(deck.crest) > 0 {
		crest := deck.crest[int(r.Owner)%len(deck.crest)]
		if cur != nil && int(r.Owner) < len(cur.Players) {
			if row := cur.Players[r.Owner]; row.Present && int(row.Logo) < len(deck.crest) {
				crest = deck.crest[row.Logo]
			}
		}
		if crest != nil {
			mid := routeProjectSurface(cl, dragPoint{int32((x0 + x1) / 2), int32((z0 + z1) / 2)})
			cw := routeCrestSize * int(unit)
			cl.UIBlitFrameScaledClipped(crest, int(mid.X)-cw/2, int(mid.Y)-cw/2, cw, cw, 0, 0, viewW, viewH)
		}
	}
	return true
}

// blitRouteLamp stamps one lamp at a screen size, clipped to the view.
func blitRouteLamp(cl *client.Client, lamp *formats.GAFFrame, x, y, size, viewW, viewH int) {
	if x+size < 0 || y+size < 0 || x >= viewW || y >= viewH {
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

// routeLampRun returns the lamp positions along one axis. The run is anchored on
// the middle of [lo,hi) and stepped outwards with an odd count, so the middle
// lamp lands on the box's centre and a box that fits one berth shows three lamps
// while a box that fits three shows seven. It never hangs over either end.
func routeLampRun(lo, hi, step int64) []int64 {
	if hi < lo || step <= 0 {
		return nil
	}
	n := int((hi-lo)/step) + 1
	if n%2 == 0 {
		n--
	}
	if n < 1 {
		n = 1
	}
	if n > 257 {
		n = 257
	}
	first := (lo+hi)/2 - int64(n/2)*step
	if first < lo {
		first = lo
	}
	for n > 1 && first+int64(n-1)*step > hi {
		first -= step
	}
	if first < lo {
		first = lo
	}
	out := make([]int64, 0, n)
	for i := 0; i < n; i++ {
		px := first + int64(i)*step
		if px > hi {
			break
		}
		out = append(out, px)
	}
	return out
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
func wadeDeckFrame(pal *palette.Tables, f *formats.GAFFrame, k float64) *formats.GAFFrame {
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
		if mean > 1 {
			// The plate's own contrast is a few percent after flattening, so the
			// relative brightness is expanded before it rides the water colour;
			// at its original scale every pixel quantises to one palette entry.
			rel = clampFloat(1+(luma255(c[0], c[1], c[2])/mean-1)*routeWadeContrast, 0.55, 1.5)
		}
		r := float64(c[0])*(1-k) + float64(routeWaterR)*rel*k
		g := float64(c[1])*(1-k) + float64(routeWaterG)*rel*k
		b := float64(c[2])*(1-k) + float64(routeWaterB)*rel*k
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

func routeWaterColour(t *world.Terrain, pal *palette.Tables) (float64, float64, float64, bool) {
	if t == nil || pal == nil || t.SeaLevel == 0 || len(t.TileSet) == 0 || len(t.TileIndices) == 0 || len(t.Plot) == 0 {
		return 0, 0, 0, false
	}
	cellW, cellH := int(t.CellW), int(t.CellH)
	if cellW <= 0 || cellH <= 0 || len(t.Plot) < cellW*cellH {
		return 0, 0, 0, false
	}
	tileW, tileH := cellW/2, cellH/2
	if tileW <= 0 || tileH <= 0 || len(t.TileIndices) < tileW*tileH {
		return 0, 0, 0, false
	}
	sea := int(t.SeaLevel)
	var sr, sg, sb, sw float64
	for cz := 0; cz < cellH; cz++ {
		for cx := 0; cx < cellW; cx++ {
			depth := sea - int(t.Plot[cz*cellW+cx].Height())
			if depth <= 0 {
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
			weight := float64(depth) * float64(depth)
			sr += float64(c[0]) * weight
			sg += float64(c[1]) * weight
			sb += float64(c[2]) * weight
			sw += weight
		}
	}
	if sw <= 0 {
		return 0, 0, 0, false
	}
	return sr / sw, sg / sw, sb / sw, true
}
