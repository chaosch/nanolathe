package main

// Allied map ink: the modifier-held drawing gesture and its two pictures.
// A seat with nothing selected holds Ctrl to draw freehand, Alt for an
// axis-aligned rectangle, Shift for a straight line and Ctrl+Alt for a
// circle; Ctrl+double-click drops a solid dot. The strokes ride the command
// stream as kind 48 and the eraser as kind 49, so every seat stores them in
// the same tick and a replay reproduces them. Each client draws only the
// strokes its economy row declares allied. The colour is the drawing seat's
// player colour from the loaded presentation table, resolved from the frame's
// logo byte; neither the colour nor the alliance filter is a payload field.

import (
	"math"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/hud"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

const (
	// inkSamplePixels is the freehand sampling step: a pointer that moved
	// less than this since the last point adds nothing.
	inkSamplePixels = 4
	// inkThick is the stroke width in pixels; inkDotExtent is the solid
	// dot's side, twice the stroke.
	inkThick     = 4
	inkDotExtent = inkThick * 2
	// inkHitRadius is how close the eraser must click to a stroke.
	inkHitRadius = 6
	// inkAlertTicks is the radar warning sweep's length: one and a half
	// seconds at the simulation rate.
	inkAlertTicks = 45
	// inkRadarPoint is the radar block a stroke draws as.
	inkRadarPoint = 3
	// inkCircleChords is how many chords a drawn circle uses.
	inkCircleChords = 48
	// hudAlertLogicalColour is the warning sweep's logical palette entry: the
	// GUI red the chrome already maps through the loaded palette.
	hudAlertLogicalColour byte = 15
)

// battleInk is the open drawing gesture. No other consumer sees a frame of it:
// the gesture takes the pointer before the selection drag and the command
// drag, and it exists only while a shape modifier is held with an empty
// selection.
type battleInk struct {
	active   bool
	mode     uint8
	anchor   session.CommandPoint
	current  session.CommandPoint
	lastX    int32
	lastY    int32
	points   []session.CommandPoint
	hasPoint bool
	// erasedX, erasedY are the pointer's position at the last eraser pick;
	// heldX, heldY gate the eraser's drag so one press removes one stroke.
	erasedX, erasedY int32
	erasing          bool
	// sounded records the strokes whose radar sweep already finished, so the
	// impact chimes once per annotation.
	sounded map[uint32]bool
}

// serviceInk runs the drawing and erasing gestures. It reports whether it
// consumed the pointer sample.
func (b *battleSession) serviceInk(in *input.State, mouse input.MouseState) bool {
	if b == nil || b.cam == nil || b.sess == nil || in == nil || in.Kbd == nil {
		return false
	}
	// The modifiers are the live keyboard state, not the press event's: the
	// shape follows the chord the player is actually holding while dragging.
	kbd := in.Kbd
	mods := input.Modifiers{Shift: kbd.HasShift(), Ctrl: kbd.KeyHeld(input.KeyCtrl), Alt: kbd.KeyHeld(input.KeyAlt)}
	m := &mouse
	mx, my := int32(m.X), int32(m.Y)
	b.soundInkAlerts()
	// An open gesture owns its release even when its modifier came up first,
	// so the stroke is committed where the pointer stopped.
	if b.ink.active {
		switch {
		case m.Released(input.MouseButtonLeft), !m.Held(input.MouseButtonLeft):
			b.commitInk()
		default:
			b.sampleInk(mx, my, mods)
		}
		return true
	}
	if b.hasSelection() {
		return false
	}
	if b.classifyPointer(mx, my) != battlePointerViewport {
		return false
	}
	// The eraser: a right click on a stroke removes it, and holding the
	// button rubs out more as the pointer travels.
	if m.Held(input.MouseButtonRight) {
		// One press removes one stroke; holding the button rubs out more
		// only after the pointer has moved to the next one.
		if b.ink.erasing && inkAbs(mx-b.ink.erasedX) < inkSamplePixels && inkAbs(my-b.ink.erasedY) < inkSamplePixels {
			return true
		}
		if b.eraseInkAt(mx, my) {
			b.ink.erasing = true
			b.ink.erasedX, b.ink.erasedY = mx, my
			return true
		}
		b.ink.erasing = false
		return false
	}
	b.ink.erasing = false
	if !mods.Ctrl && !mods.Alt && !mods.Shift {
		return false
	}
	// Ctrl+double-click drops a dot; the dot is the only gesture that does
	// not open a drag.
	if mods.Ctrl && !mods.Alt {
		if event, ok := in.CurrentPointer(); ok && event.Kind == input.LeftDoubleClick {
			if point, ok := b.inkWorldPoint(mx, my); ok {
				b.submitInk(session.InkDot, []session.CommandPoint{point})
			}
			return true
		}
	}
	if !m.Pressed(input.MouseButtonLeft) {
		return false
	}
	// A press that lands on a unit keeps its own meaning — Shift adds it to
	// the selection, Ctrl selects its kind, Alt attacks it — so only a press
	// on empty ground starts a stroke.
	if target, _, _ := b.pickTarget(mx, my); target != 0 {
		return false
	}
	b.beginInk(mx, my, mods)
	return true
}

// inkModeFor maps the held chord to the shape it draws: Ctrl+Alt a circle,
// Alt a rectangle, Shift a straight line, Ctrl freehand.
func inkModeFor(mods input.Modifiers) uint8 {
	switch {
	case mods.Alt && mods.Ctrl:
		return session.InkCircle
	case mods.Alt:
		return session.InkRect
	case mods.Shift:
		return session.InkLine
	default:
		return session.InkStroke
	}
}

// beginInk opens a gesture in the chord's shape.
func (b *battleSession) beginInk(mx, my int32, mods input.Modifiers) {
	point, ok := b.inkWorldPoint(mx, my)
	if !ok {
		return
	}
	g := &b.ink
	g.active, g.anchor, g.current = true, point, point
	g.lastX, g.lastY, g.hasPoint = mx, my, true
	g.points = append(g.points[:0], point)
	g.mode = inkModeFor(mods)
}

// sampleInk extends the gesture with the pointer's new world point.
func (b *battleSession) sampleInk(mx, my int32, mods input.Modifiers) {
	g := &b.ink
	point, ok := b.inkWorldPoint(mx, my)
	if !ok {
		return
	}
	g.current = point
	// The chord may turn into a shape while the button is down; honour it,
	// so the committed stroke is the one the player sees. A shape never
	// falls back to freehand, whose points it does not carry.
	if want := inkModeFor(mods); want != session.InkStroke {
		g.mode = want
	}
	// A shape stays a shape: the freehand points already collected are not
	// a rectangle's corners.
	if g.mode != session.InkStroke {
		return
	}
	if !g.hasPoint || inkAbs(mx-g.lastX) >= inkSamplePixels || inkAbs(my-g.lastY) >= inkSamplePixels {
		g.points = append(g.points, point)
		g.lastX, g.lastY, g.hasPoint = mx, my, true
	}
}

// commitInk closes the gesture and submits its stroke.
func (b *battleSession) commitInk() {
	g := &b.ink
	if !g.active {
		return
	}
	g.active = false
	switch g.mode {
	case session.InkLine, session.InkRect, session.InkCircle:
		if g.anchor == g.current {
			return
		}
		b.submitInk(g.mode, []session.CommandPoint{g.anchor, g.current})
	default:
		if len(g.points) < 2 {
			return
		}
		b.submitInk(session.InkStroke, g.points)
	}
}

// submitInk hands one annotation to the command queue. Online the capture
// turns it into seat command 48 and every seat applies it in the same tick.
func (b *battleSession) submitInk(mode uint8, points []session.CommandPoint) {
	_ = b.enqueueHumanCommand(session.HumanCommand{Kind: session.HumanInk, Ink: session.HumanInkCommand{
		Mode: mode, Points: append([]session.CommandPoint(nil), points...),
	}})
}

// eraseInkAt removes the stroke nearest the pointer, if one is within the
// pick radius, and reports whether it erased anything.
func (b *battleSession) eraseInkAt(mx, my int32) bool {
	cur, ok := b.currentSnapshot()
	if !ok || cur == nil || len(cur.Ink) == 0 {
		return false
	}
	viewer := b.sess.LocalOwner
	bestDist := int32(inkHitRadius * inkHitRadius)
	var best frame.InkStroke
	found := false
	consider := func(d int32, s frame.InkStroke) {
		if d <= bestDist {
			bestDist, best, found = d, s, true
		}
	}
	for _, stroke := range cur.Ink {
		if !b.sess.InkVisibleTo(stroke.Owner, viewer) {
			continue
		}
		if stroke.Mode == session.InkDot {
			for _, p := range stroke.Points {
				x, y := b.inkScreen(p.X, p.Y, p.Z)
				consider(inkDist2(mx, my, x, y), stroke)
			}
			continue
		}
		for _, seg := range inkSegments(stroke) {
			x0, y0 := b.inkScreen(seg[0].X, seg[0].Y, seg[0].Z)
			x1, y1 := b.inkScreen(seg[1].X, seg[1].Y, seg[1].Z)
			consider(inkSegmentDist2(mx, my, x0, y0, x1, y1), stroke)
		}
	}
	if !found {
		return false
	}
	_ = b.enqueueHumanCommand(session.HumanCommand{Kind: session.HumanInkErase, InkErase: session.HumanInkEraseCommand{
		Owner: best.Owner, ID: best.ID,
	}})
	return true
}

// soundInkAlerts chimes when a radar sweep's two lines meet: the moment the
// annotation's age reaches the sweep's length. The sweep itself is drawn from
// the same tick, so the sound lands on the picture.
func (b *battleSession) soundInkAlerts() {
	cur, ok := b.currentSnapshot()
	if !ok || cur == nil || len(cur.Ink) == 0 {
		return
	}
	if b.ink.sounded == nil {
		b.ink.sounded = map[uint32]bool{}
	}
	viewer := b.sess.LocalOwner
	live := make(map[uint32]bool, len(cur.Ink))
	chime := false
	for _, stroke := range cur.Ink {
		if !b.sess.InkVisibleTo(stroke.Owner, viewer) {
			continue
		}
		live[stroke.ID] = true
		if b.ink.sounded[stroke.ID] {
			continue
		}
		if cur.Tick-stroke.Tick < inkAlertTicks {
			continue
		}
		b.ink.sounded[stroke.ID] = true
		chime = true
	}
	// A stroke that left the layer — erased, or pushed out by the bound —
	// forgets its mark, so a later stroke with that identity chimes again.
	for id := range b.ink.sounded {
		if !live[id] {
			delete(b.ink.sounded, id)
		}
	}
	if chime {
		b.playUICue(nil, "RADAR2")
	}
}

// inkWorldPoint is the world position under the pointer. The terrain height
// comes from the same cursor query the build ghost uses, so a stroke lies on
// the ground it was drawn over.
func (b *battleSession) inkWorldPoint(mx, my int32) (session.CommandPoint, bool) {
	if b == nil || b.cam == nil || b.sess == nil {
		return session.CommandPoint{}, false
	}
	// The renderer stores world points at beam position minus the view origin,
	// and the camera inverse subtracts that origin again, so the pointer's own
	// pixel restores it before the inverse runs — the same call the build
	// ghost makes. Skipping it biases every stroke by one origin, and the bias
	// grows with the live zoom.
	wx, wz := b.cam.ScreenToWorld(mx+camera.OriginX, my+camera.OriginY)
	px, py, pz, ok := b.sess.CursorToWorld(int32(wx>>16), int32(wz>>16))
	if !ok {
		return session.CommandPoint{X: wx, Z: wz}, true
	}
	return session.CommandPoint{X: px, Y: py, Z: pz}, true
}

func inkAbs(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// inkScreen is a world point in the world overlay's own coordinates: the
// record step's projection with the baked-in view origin removed, which is
// what the executor scales into the presented picture. The queue overlay uses
// the same conversion.
func (b *battleSession) inkScreen(x, y, z numeric.Fixed) (int32, int32) {
	// The ground plane is what the pointer maps onto: the camera inverse always
	// assumes height zero, so projecting the stroke at the terrain's own height
	// would slide it up the screen by half that height on rising ground.
	sx, sy := b.cam.WorldToScreen(x, 0, z)
	return sx - camera.OriginX, sy - camera.OriginY
}

// inkDist2 is the squared screen distance between two points.
func inkDist2(ax, ay, bx, by int32) int32 {
	dx, dy := ax-bx, ay-by
	return dx*dx + dy*dy
}

// inkSegmentDist2 is the squared screen distance from a point to a segment.
func inkSegmentDist2(px, py, x0, y0, x1, y1 int32) int32 {
	dx, dy := x1-x0, y1-y0
	if dx == 0 && dy == 0 {
		return inkDist2(px, py, x0, y0)
	}
	t := float64((px-x0)*dx+(py-y0)*dy) / float64(dx*dx+dy*dy)
	t = math.Max(0, math.Min(1, t))
	return inkDist2(px, py, x0+int32(t*float64(dx)), y0+int32(t*float64(dy)))
}

// inkColour is the owner's player colour as a base palette index: the
// `Player1..10DotColors` table indexed by the slot's logo byte, the same
// table the allied bars and the radar dots read.
func (b *battleSession) inkColour(owner uint8, cur *frame.Frame) byte {
	if b == nil || b.hud == nil || b.hud.pal == nil {
		return 0
	}
	logo := 0
	if cur != nil && int(owner) < len(cur.Players) && cur.Players[owner].Present {
		logo = int(cur.Players[owner].Logo)
	}
	if p := b.hostPreferences(); logo < len(p.PlayerDotColors) {
		if idx := uint8(p.PlayerDotColors[logo]); idx != 0 {
			return idx
		}
	}
	return b.hud.paletteIndex(hudAlertLogicalColour)
}

// inkSegments expands one stroke into world-space segments. A dot has none;
// a rectangle is its four corners joined and a circle its chords.
func inkSegments(s frame.InkStroke) [][2]frame.InkPoint {
	pts := s.Points
	switch s.Mode {
	case session.InkRect:
		if len(pts) != 2 {
			return nil
		}
		a, c := pts[0], pts[1]
		corners := [4]frame.InkPoint{
			{X: a.X, Y: a.Y, Z: a.Z},
			{X: c.X, Y: c.Y, Z: a.Z},
			{X: c.X, Y: c.Y, Z: c.Z},
			{X: a.X, Y: a.Y, Z: c.Z},
		}
		out := make([][2]frame.InkPoint, 0, 4)
		for i := range corners {
			out = append(out, [2]frame.InkPoint{corners[i], corners[(i+1)%4]})
		}
		return out
	case session.InkCircle:
		return inkCircleSegments(pts)
	case session.InkLine:
		if len(pts) != 2 {
			return nil
		}
		return [][2]frame.InkPoint{{pts[0], pts[1]}}
	}
	out := make([][2]frame.InkPoint, 0, len(pts))
	for i := 1; i < len(pts); i++ {
		out = append(out, [2]frame.InkPoint{pts[i-1], pts[i]})
	}
	return out
}

// inkCircleSegments turns a centre and a rim point into chords on the ground
// plane.
func inkCircleSegments(pts []frame.InkPoint) [][2]frame.InkPoint {
	if len(pts) != 2 {
		return nil
	}
	a, c := pts[0], pts[1]
	r := math.Hypot(float64(c.X-a.X), float64(c.Z-a.Z))
	if r < 1 {
		return nil
	}
	ring := make([]frame.InkPoint, inkCircleChords+1)
	for i := range ring {
		angle := 2 * math.Pi * float64(i) / inkCircleChords
		ring[i] = frame.InkPoint{X: a.X + numeric.Fixed(r*math.Cos(angle)), Y: a.Y, Z: a.Z + numeric.Fixed(r*math.Sin(angle))}
	}
	out := make([][2]frame.InkPoint, 0, inkCircleChords)
	for i := 1; i < len(ring); i++ {
		out = append(out, [2]frame.InkPoint{ring[i-1], ring[i]})
	}
	return out
}

// drawInk paints the allied annotations over the world, before the chrome.
func (b *battleSession) drawInk(c *client.Client, cur *frame.Frame) {
	if b == nil || c == nil || cur == nil || b.cam == nil || b.sess == nil {
		return
	}
	b.drawInkGesture(c, cur)
	if len(cur.Ink) == 0 {
		return
	}
	viewer := b.sess.LocalOwner
	for _, stroke := range cur.Ink {
		if !b.sess.InkVisibleTo(stroke.Owner, viewer) {
			continue
		}
		b.drawStroke(c, stroke, b.inkColour(stroke.Owner, cur))
	}
}

// drawInkGesture paints the open gesture as it is drawn, so the stroke is on
// the map before its command settles.
func (b *battleSession) drawInkGesture(c *client.Client, cur *frame.Frame) {
	g := &b.ink
	if !g.active {
		return
	}
	colour := b.inkColour(b.sess.LocalOwner, cur)
	switch g.mode {
	case session.InkDot:
		return
	case session.InkLine, session.InkRect, session.InkCircle:
		stroke := frame.InkStroke{Mode: g.mode, Points: []frame.InkPoint{
			{X: g.anchor.X, Y: g.anchor.Y, Z: g.anchor.Z},
			{X: g.current.X, Y: g.current.Y, Z: g.current.Z},
		}}
		b.drawStroke(c, stroke, colour)
	default:
		points := make([]frame.InkPoint, len(g.points))
		for i, p := range g.points {
			points[i] = frame.InkPoint{X: p.X, Y: p.Y, Z: p.Z}
		}
		points = append(points, frame.InkPoint{X: g.current.X, Y: g.current.Y, Z: g.current.Z})
		b.drawStroke(c, frame.InkStroke{Mode: session.InkStroke, Points: points}, colour)
	}
}

// drawStroke paints one annotation in the given colour: the dot filled, the
// rest as a thick line.
func (b *battleSession) drawStroke(c *client.Client, s frame.InkStroke, colour byte) {
	if s.Mode == session.InkDot {
		for _, p := range s.Points {
			x, y := b.inkScreen(p.X, p.Y, p.Z)
			c.UIFillRect(int(x)-inkDotExtent/2, int(y)-inkDotExtent/2, inkDotExtent, inkDotExtent, colour)
		}
		return
	}
	for _, seg := range inkSegments(s) {
		x0, y0 := b.inkScreen(seg[0].X, seg[0].Y, seg[0].Z)
		x1, y1 := b.inkScreen(seg[1].X, seg[1].Y, seg[1].Z)
		inkThickLine(c, x0, y0, x1, y1, inkThick, colour)
	}
}

// inkThickLine fills a thick segment: a square brush stepped along the line at
// half its width, so the seam never opens.
func inkThickLine(c *client.Client, x0, y0, x1, y1 int32, width int, colour byte) {
	half := int32(width / 2)
	dx, dy := x1-x0, y1-y0
	steps := inkAbs(dx)
	if inkAbs(dy) > steps {
		steps = inkAbs(dy)
	}
	step := int32(width / 2)
	if step < 1 {
		step = 1
	}
	if steps <= step {
		c.UIFillRect(int(x0)-int(half), int(y0)-int(half), width, width, colour)
		return
	}
	for i := int32(0); i <= steps; i += step {
		x := x0 + dx*i/steps
		y := y0 + dy*i/steps
		c.UIFillRect(int(x)-int(half), int(y)-int(half), width, width, colour)
	}
}

// drawInkRadar paints the annotations on the radar and sweeps a warning over
// every fresh one: one horizontal and one vertical line race in from the
// nearest radar edges and meet on the stroke, so an ally's call for attention
// reads at a glance on the small map.
func (b *battleSession) drawInkRadar(c *client.Client, cur *frame.Frame) {
	if b == nil || c == nil || cur == nil || b.sess == nil || len(cur.Ink) == 0 {
		return
	}
	layout, dst, ok := b.minimapLayout()
	if !ok {
		return
	}
	playW, playH, ok := b.sess.PlayArea()
	if !ok {
		return
	}
	canvasW := layout.Right() + 1
	canvasH := layout.Bottom() + 1
	dstW, dstH := dst.X2-dst.X1+1, dst.Y2-dst.Y1+1
	if canvasW <= 0 || canvasH <= 0 || dstW <= 0 || dstH <= 0 {
		return
	}
	toScreen := func(wx, wz int32) (int32, int32) {
		rx, ry := layout.WorldToRadar(wx, wz, playW, playH)
		return dst.X1 + rx*dstW/canvasW, dst.Y1 + ry*dstH/canvasH
	}
	viewer := b.sess.LocalOwner
	alert := b.hud.paletteIndex(hudAlertLogicalColour)
	for _, stroke := range cur.Ink {
		if !b.sess.InkVisibleTo(stroke.Owner, viewer) {
			continue
		}
		colour := b.inkColour(stroke.Owner, cur)
		cells := inkRadarCells(stroke)
		for _, cell := range cells {
			sx, sy := toScreen(cell[0], cell[1])
			c.UIFillRect(int(sx), int(sy), inkRadarPoint, inkRadarPoint, colour)
		}
		if len(cells) == 0 {
			continue
		}
		age := cur.Tick - stroke.Tick
		if age >= inkAlertTicks {
			// Settled: a heavier block over the last cell, so the mark still
			// reads once the sweep is over.
			lx, ly := toScreen(cells[len(cells)-1][0], cells[len(cells)-1][1])
			c.UIFillRect(int(lx)-1, int(ly)-1, inkRadarPoint+2, inkRadarPoint+2, colour)
			continue
		}
		lx, ly := toScreen(cells[len(cells)-1][0], cells[len(cells)-1][1])
		b.drawInkSweep(c, dst, [2]int32{lx, ly}, age, alert)
	}
}

// drawInkSweep races the two edge lines onto the target and crosses them
// there; the impact blinks for the rest of the window.
func (b *battleSession) drawInkSweep(c *client.Client, dst hud.Rect, target [2]int32, age uint32, alert byte) {
	if b == nil || c == nil {
		return
	}
	tx, ty := target[0], target[1]
	t := float64(age) / float64(inkAlertTicks)
	if t > 1 {
		t = 1
	}
	// Cubic ease-out: most of the travel happens in the first frames.
	e := 1 - math.Pow(1-t, 3)
	midX := (dst.X1 + dst.X2) / 2
	midY := (dst.Y1 + dst.Y2) / 2
	var x0, y0 int32
	if tx < midX {
		x0 = dst.X1
	} else {
		x0 = dst.X2
	}
	if ty < midY {
		y0 = dst.Y1
	} else {
		y0 = dst.Y2
	}
	hx := x0 + int32(float64(tx-x0)*e)
	vy := y0 + int32(float64(ty-y0)*e)
	// Two-pixel lines so the sweep reads on the small surface.
	loX, hiX := hx, tx
	if loX > hiX {
		loX, hiX = hiX, loX
	}
	c.UIFillRect(int(loX), int(ty), int(hiX-loX)+1, 2, alert)
	loY, hiY := vy, ty
	if loY > hiY {
		loY, hiY = hiY, loY
	}
	c.UIFillRect(int(tx), int(loY), 2, int(hiY-loY)+1, alert)
	if t >= 1 {
		// The impact: a blinking cross where the two lines met.
		if (age/4)%2 == 0 {
			c.UIFillRect(int(tx)-4, int(ty)-1, 9, 3, alert)
			c.UIFillRect(int(tx)-1, int(ty)-4, 3, 9, alert)
		}
	}
}

// inkRadarCells is a stroke's radar cells in map coordinates.
func inkRadarCells(s frame.InkStroke) [][2]int32 {
	cell := func(p frame.InkPoint) [2]int32 {
		return [2]int32{int32(int16(int64(p.X) >> 16)), int32(int16(int64(p.Z) >> 16))}
	}
	switch s.Mode {
	case session.InkDot:
		out := make([][2]int32, 0, 1)
		for _, p := range s.Points {
			out = append(out, cell(p))
		}
		return out
	case session.InkRect:
		if len(s.Points) != 2 {
			return [][2]int32{cell(s.Points[0])}
		}
		a, c := cell(s.Points[0]), cell(s.Points[1])
		return [][2]int32{{a[0], a[1]}, {c[0], a[1]}, {c[0], c[1]}, {a[0], c[1]}, {a[0], a[1]}}
	case session.InkCircle:
		out := make([][2]int32, 0, 24)
		for _, seg := range inkSegments(s) {
			out = append(out, cell(seg[0]))
		}
		return out
	case session.InkLine:
		out := make([][2]int32, 0, len(s.Points))
		for _, p := range s.Points {
			out = append(out, cell(p))
		}
		return out
	}
	out := make([][2]int32, 0, len(s.Points))
	for _, p := range s.Points {
		out = append(out, cell(p))
	}
	return out
}
