package main

// Allied map ink: the modifier-held drawing gesture and its two pictures.
// A seat with nothing selected holds Ctrl to draw freehand, Alt for an
// axis-aligned rectangle, Shift for a straight line and Ctrl+Alt for a
// circle; Ctrl+double-click drops a solid dot anywhere, units included. The
// Controls page owns a switch and the stroke width, so the whole set of
// chords keeps its retail meaning when it is off. The strokes ride the
// command stream as kind 48 and the eraser as kind 49, so every seat stores
// them in the same tick and a replay reproduces them. Each client draws only
// the strokes its economy row declares allied. The colour is the drawing
// seat's player colour from the loaded presentation table, resolved from the
// frame's logo byte; neither the colour nor the alliance filter is a payload
// field. The battlefield picture is a smooth line or a disc over the composed
// world; the radar draws no path at all, only its search and its lock.

import (
	"log"
	"math"
	"unicode/utf8"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/settings"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

const (
	// inkSamplePixels is the freehand sampling step: a pointer that moved
	// less than this since the last point adds nothing.
	inkSamplePixels = 4
	// inkFallbackWidth is the stroke width used before the shell's settings
	// are readable — headless sessions and tests. The Controls page writes the
	// real width, and a solid dot is twice as wide as the stroke.
	inkFallbackWidth = 4
	// inkHitRadius is how close the eraser must click to a stroke.
	inkHitRadius = 6
	// inkSearchTicks is how long the radar searches before it locks: three
	// seconds at the simulation rate, one second a round. A shorter sweep read
	// as a flicker once the triangles had the whole screen to cross.
	inkSearchTicks = 90
	// inkLockBlink is one phase of the locked radar blink, in ticks.
	inkLockBlink = 4
	// inkSearchRounds is how many times the radar gathers before it settles,
	// and inkLockNear is the settled bracket's half-size in pixels.
	inkSearchRounds = 3
	inkLockNear     = 4
	// inkGatherDirs and inkGatherArrows shape the search itself: eight
	// bearings, each carrying a short train of little triangles that fly in on
	// the spot from the edge of the battlefield.
	inkGatherDirs = 8
	// Six triangles per bearing: three left the sweep looking like scattered
	// specks once it crossed the whole screen.
	inkGatherArrows = 6
	// inkGatherMinReach drops the bearings that leave the screen almost at once;
	// they would flash on the spot instead of crossing the view.
	inkGatherMinReach = 96.0
	// inkGatherSpacing is the slice of a round between neighbouring triangles.
	inkGatherSpacing = 0.15
	// inkArrowLength and inkArrowWidth size the wedge: a solid dart 32 pixels
	// long and 16 across its tail, twice as long as it is wide. The earlier
	// six-pixel shapes read as tacks rather than as a dart flying in.
	inkArrowLength = 32
	inkArrowWidth  = 16
	// inkArrowMinScale is how small a wedge shrinks by the time it reaches the
	// spot. A dart the same size all the way in reads flat; shrinking it as it
	// closes makes the trains look like they are coming from far away.
	inkArrowMinScale = 0.3
	// inkLingerTicks is how long the bracket keeps blinking after its cue
	// ends, before the warning leaves the radar altogether: ten seconds at the
	// 30 Hz command clock, long enough to look at after the cue has passed.
	inkLingerTicks = 300
	// inkTextBytes is how many bytes one label may carry: the seat command's
	// own limit (session), mirrored here so the editor stops at the same place
	// the wire does.
	inkTextBytes = 96
	// inkCircleChords is how many chords a drawn circle uses.
	inkCircleChords = 48
	// inkChimeAlias is the interface cue the radar lock plays: the retail
	// radar contact chime, which reads as a lock rather than a button press.
	inkChimeAlias = "RADAR2"
	// inkChimeFallbackTicks keeps the lock blinking for two seconds when the
	// cue's own length cannot be read.
	inkChimeFallbackTicks = 60
	// hudAlertLogicalColour is the warning sweep's logical palette entry: the
	// GUI red the chrome already maps through the loaded palette.
	hudAlertLogicalColour byte = 15
	// inkOutlineColour is the palette entry the face generator writes for black
	// ink, so an outline drawn here matches an authored one. Every annotation —
	// stroke, dot and label — is ringed with it so the seat colour reads on any
	// terrain instead of dissolving into it.
	inkOutlineColour byte = 79
	// inkTextGap is how far a label's first glyph sits from the dot that marks
	// its point. The dot is two stroke widths across, so the gap clears its ring
	// and the glyph's own ring with room to spare.
	inkTextGap = 6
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
func (b *battleSession) serviceInk(in *input.State, cl *client.Client, mouse input.MouseState) bool {
	if b == nil || b.cam == nil || b.sess == nil || in == nil || in.Kbd == nil {
		return false
	}
	// The Controls page owns the whole gesture: off, every chord below keeps
	// its retail meaning.
	if !b.inkEnabled() {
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
	if b.classifyPointer(mx, my) != battlePointerViewport {
		return false
	}
	// Ctrl+double-click drops a solid dot wherever the pointer is, a unit or
	// bare ground alike, so it runs before the selection gate and before the
	// unit gate: a dot is an annotation, not a pick.
	if mods.Ctrl && !mods.Alt {
		if event, ok := in.CurrentPointer(); ok && event.Kind == input.LeftDoubleClick {
			// The first click of the pair opens a freehand gesture like any
			// other Ctrl press, and that gesture is not what the chord means.
			g := &b.ink
			g.active, g.points = false, g.points[:0]
			b.openInkText(mx, my, cl)
			return true
		}
	}
	// Shift+right-click rubs out the annotation under the pointer. It is the
	// one eraser a held selection does not shadow, so it runs before the gate
	// below; a click that misses every stroke is left to the game's own
	// Shift+right command rather than swallowed.
	if mods.Shift && m.Pressed(input.MouseButtonRight) {
		if b.eraseInkAt(mx, my) {
			return true
		}
	}
	// A selection keeps its own drag: Shift box-selects to add to it, and the
	// ink must not eat that gesture (interface §3.19).
	if b.hasSelection() {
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

// openInkText asks for a label at the pointer. The chat line is the only text
// editor the shell already has, so the dot's chord borrows it: the editor
// opens empty with the caret in it, and Enter puts what was typed on the
// ground in the seat's colour. An empty Enter keeps the chord's older meaning
// and drops the plain dot; Escape or a right click puts nothing there.
func (b *battleSession) openInkText(mx, my int32, cl *client.Client) {
	point, ok := b.inkWorldPoint(mx, my)
	if !ok {
		return
	}
	if b.beginInkLine(cl, point) {
		return
	}
	// No line could be opened, so the chord keeps its older meaning. The
	// reason is logged once per attempt: a GUI set without the chat window,
	// or a row that refused the focus, is otherwise invisible in a battle.
	b.submitInk(session.InkDot, []session.CommandPoint{point})
}

// beginInkLine opens the chat line as a label editor and reports whether the
// line is ready for typing. It deliberately does not go through openTalk: a
// label is not a chat message, so the recipient rows, the history recall and
// the watcher rules of a chat line do not apply, and the window is forced open
// here rather than left to whatever state the GUI set authored.
func (b *battleSession) beginInkLine(cl *client.Client, point session.CommandPoint) bool {
	if b == nil || b.hud == nil || b.chat.active || b.localChatWatcher() {
		return false
	}
	b.hud.openTalkWindow()
	p, window := b.hud.talkPanel, b.hud.talkWin
	if p == nil || window == nil {
		log.Printf("nanolathe: map ink: no chat window to type in; guis/talk.gui did not load")
		return false
	}
	index := p.Index("TALK")
	if index < 0 || index >= len(window.Gadgets) {
		log.Printf("nanolathe: map ink: the chat window has no TALK row")
		return false
	}
	// A row authored inactive, or greyed while the window is closed, refuses
	// the focus the editor needs; the label is not a chat message, so the row
	// is opened here rather than inherited.
	window.Gadgets[index].GrayedOut = 0
	p.SetActiveAt(index, true)
	p.SetTextAt(index, "")
	if !p.FocusEditor(index) {
		log.Printf("nanolathe: map ink: TALK row %d refused focus (kind=%d active=%v)", index, window.Gadgets[index].Kind, p.ActiveAt(index))
		return false
	}
	b.chat.active, b.chat.ownsFrame = true, true
	b.chat.inkText, b.chat.inkPoint = true, point
	b.chat.resetHistoryRecall()
	// The line previews in the colour the label will land in: the same seat
	// colour the picture resolves from the frame's logo byte.
	cur, _ := b.currentSnapshot()
	b.hud.inkLabelLine, b.hud.inkLabelColour = true, b.inkColour(b.sess.LocalOwner, cur)
	if b.dragScrollActive {
		b.endDragScroll(cl)
	}
	b.playUICue(cl, "SmallButton")
	return true
}

// submitInkText hands one label to the command queue. Online the capture turns
// it into seat command 50; the text is clamped on a rune boundary to the width
// the wire allows, so a player typing past the limit keeps whole characters.
func (b *battleSession) submitInkText(text string) {
	text = inkTextClamp(text)
	if text == "" {
		return
	}
	point := b.chat.inkPoint
	_ = b.enqueueHumanCommand(session.HumanCommand{Kind: session.HumanInkText, InkText: session.HumanInkTextCommand{
		Point: point, Text: text,
	}})
}

// inkTextClamp trims a line to the wire's limit without splitting a rune.
func inkTextClamp(text string) string {
	for _, r := range text {
		if r < 0x20 || r == 0x7f {
			return text[:0] // control bytes never reach a label
		}
	}
	if len(text) <= inkTextBytes {
		return text
	}
	cut := inkTextBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// eraseInkAt removes the stroke nearest the pointer, if one is within the
// pick radius, and reports whether it erased anything.
func (b *battleSession) eraseInkAt(mx, my int32) bool {
	cur, ok := b.currentSnapshot()
	if !ok || cur == nil || len(cur.Ink) == 0 {
		return false
	}
	// Pick in record space: the strokes are projected at the view step.
	mx, my = b.inkPointerRecord(mx, my)
	viewer := b.sess.LocalOwner
	reach := int32(inkHitRadius)
	if w := int32(b.inkWidth()); w+2 > reach {
		reach = w + 2
	}
	bestDist := reach * reach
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
		if stroke.Mode == session.InkDot || stroke.Mode == session.InkText {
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
		if cur.Tick-stroke.Tick < inkSearchTicks {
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
		b.playUICue(nil, inkChimeAlias)
	}
}

// inkEnabled reports whether the Controls page turned the gesture on.
func (b *battleSession) inkEnabled() bool {
	return b != nil && b.hostPreferences().MapInk != 0
}

// inkOnGround reports whether marks belong to the terrain layer. The Controls
// page picks between a drawing on the map, which the units that walk over it
// cover, and a note above every model that nothing covers; the gesture, the
// playback and the eraser are the same either way.
func (b *battleSession) inkOnGround() bool {
	return b != nil && b.hostPreferences().MapInkGround == settings.MapInkOnGround
}

// inkWidth is the stroke width the Controls page selected, in pixels. A solid
// dot is twice as wide.
// inkLabelScale is how much one face pixel of a label is magnified at the
// current record step: the ground label is inkLabelWorldHeight world pixels
// tall, and the step's own projection turns that into face pixels. Only the two
// record steps exist (1x and 2x), so the multiplier is a whole number and the
// mask never gets resampled.
func (b *battleSession) inkLabelScale() int {
	if b == nil || b.cam == nil {
		return inkLabelScale
	}
	scale := int(b.cam.EffectiveScale().Norm())
	if scale < 1 {
		return 1
	}
	return scale
}

func (b *battleSession) inkWidth() int {
	width := 0
	if b != nil {
		width = b.hostPreferences().MapInkWidth
	}
	if width <= 0 || width > settings.MaxMapInkWidth {
		return inkFallbackWidth
	}
	return width
}

// inkWorldPoint is the world position under the pointer, on the ground plane.
//
// It is deliberately the camera inverse alone: no terrain query, no cell
// snap. The camera inverse assumes height zero, and `inkScreen` projects the
// same way, so the two are exact inverses and the stroke sits under the
// pointer at every zoom. Routing the pick through the cursor query instead
// carried the terrain height into the point, and the height then sheared the
// projection by half its value — the vertical drift the mark showed on
// rising ground. The pointer's own pixel restores the view origin the record
// step removed, exactly as the build ghost does.
func (b *battleSession) inkWorldPoint(mx, my int32) (session.CommandPoint, bool) {
	if b == nil || b.cam == nil {
		return session.CommandPoint{}, false
	}
	rx, ry := b.inkPointerRecord(mx, my)
	wx, wz := b.cam.ScreenToWorldRecord(rx+camera.OriginX, ry+camera.OriginY)
	return session.CommandPoint{X: wx, Y: 0, Z: wz}, true
}

// inkPointerRecord puts a presented pointer into the space the marks are
// recorded in. The pointer names a pixel of the zoomed picture while every
// mark is projected at the view step, so the two only line up at the largest
// zoom unless the pointer is bridged first — which is why erasing used to work
// only there (DESIGN_GPU_RENDERER §16.4).
func (b *battleSession) inkPointerRecord(mx, my int32) (int32, int32) {
	if b == nil || b.cam == nil {
		return mx, my
	}
	sx, sy := b.cam.ScreenToRecord(mx+camera.OriginX, my+camera.OriginY)
	return sx - camera.OriginX, sy - camera.OriginY
}

// inkChimeTicks is how long the radar lock keeps blinking: the length of the
// cue it just played, so the blink ends with the sound. A missing or unreadable
// sample falls back to a fixed window rather than blinking forever.
func (b *battleSession) inkChimeTicks() uint32 {
	if b == nil || b.sess == nil || b.sess.Audio == nil {
		return inkChimeFallbackTicks
	}
	sample, err := b.sess.Audio.Load(inkChimeAlias)
	if err != nil || sample == nil || sample.SampleRate == 0 || sample.BlockAlign == 0 {
		return inkChimeFallbackTicks
	}
	frames := uint64(len(sample.Data) / int(sample.BlockAlign))
	ticks := frames * uint64(clockTicksPerSecond) / uint64(sample.SampleRate)
	if ticks < uint64(inkSearchTicks) {
		return inkSearchTicks
	}
	if ticks > 1<<20 {
		return inkChimeFallbackTicks
	}
	return uint32(ticks)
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
	// The label wears the colour of the units it annotates: the lobby colour
	// selects a team-colour swatch and the community layer paints the same
	// swatch the models keep. The radar dot table read here before is keyed by
	// the side logo and carries the dot colours, so a white army drew pink ink
	// [community patch engine, "Team-coloured nanolathe and nanoframe colours"].
	if b.cl != nil {
		if idx, known := b.cl.PlayerTeamColour(uint8(logo)); known && idx != 0 {
			return idx
		}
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

// drawInk paints the allied annotations on the terrain. It is the client's
// ground pass (SetGroundMarkHook), so it runs inside the world region after the
// ground marks and before every unit: an annotation is painted on the ground,
// which is why a unit walking over it covers it, and why it is projected with
// the terrain instead of floating at framebuffer coordinates over the chrome.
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

// drawStroke paints one annotation in the given colour: the dot as a filled
// disc twice the stroke width, everything else as a thick line of that width.
// Every shape is ringed first and filled second, so the black outline of one
// segment never cuts into the fill of the segment it meets.
func (b *battleSession) drawStroke(c *client.Client, s frame.InkStroke, colour byte) {
	// The recorded world can be larger than the framebuffer once the live factor
	// shrinks it, so a ground pass clips against the record extent (§16.3), not
	// the framebuffer's: a label near the record edge must not lose its tail.
	screenW, screenH := c.RecordSize()
	if s.Mode == session.InkText {
		// A label keeps the dot the chord used to drop: the dot marks the point
		// the line belongs to and the line sits beside it, so a long line never
		// hides what it is pointing at.
		if len(s.Points) == 0 {
			return
		}
		// The label is a ground size, not a screen size: it is drawn at the
		// record step's own magnification, so 24 world pixels of ground stay 24
		// world pixels at every zoom and the line grows with the terrain around
		// it instead of hovering over it. The dot follows the line rather than
		// the brush, or the two would drift apart once the map is magnified.
		scale := b.inkLabelScale()
		lineHeight := labelTextHeightAt(scale)
		x, y := b.inkScreen(s.Points[0].X, s.Points[0].Y, s.Points[0].Z)
		dot := lineHeight / 2
		if brush := b.inkWidth() * 2; dot < brush {
			dot = brush
		}
		b.drawDotSized(c, x, y, dot, colour)
		drawLabelTextAt(c, s.Text, int(x)+dot/2+inkTextGap, int(y)-lineHeight/2, colour, scale, 0, 0, screenW, screenH)
		return
	}
	if s.Mode == session.InkDot {
		for _, p := range s.Points {
			x, y := b.inkScreen(p.X, p.Y, p.Z)
			b.drawDot(c, x, y, colour)
		}
		return
	}
	segments := inkSegments(s)
	for _, seg := range segments {
		x0, y0 := b.inkScreen(seg[0].X, seg[0].Y, seg[0].Z)
		x1, y1 := b.inkScreen(seg[1].X, seg[1].Y, seg[1].Z)
		inkThickLine(c, x0, y0, x1, y1, b.inkWidth()+2, inkOutlineColour)
	}
	for _, seg := range segments {
		x0, y0 := b.inkScreen(seg[0].X, seg[0].Y, seg[0].Z)
		x1, y1 := b.inkScreen(seg[1].X, seg[1].Y, seg[1].Z)
		inkThickLine(c, x0, y0, x1, y1, b.inkWidth(), colour)
	}
}

// drawDot paints a stroke's own dot: the brush twice as wide as the stroke.
func (b *battleSession) drawDot(c *client.Client, x, y int32, colour byte) {
	b.drawDotSized(c, x, y, b.inkWidth()*2, colour)
}

// drawDotSized paints a dot of diameter d in the seat colour over a black disc
// two pixels wider, so the two read as one mark with a one-pixel ring.
func (b *battleSession) drawDotSized(c *client.Client, x, y int32, d int, colour byte) {
	inkDisc(c, x, y, d+2, inkOutlineColour)
	inkDisc(c, x, y, d, colour)
}

// inkDisc fills a circle of diameter d centred on (cx, cy) with one rectangle
// per row: the executor only fills axis-aligned rectangles, and a square brush
// would read as a box, not as a dot.
func inkDisc(c *client.Client, cx, cy int32, d int, colour byte) {
	if d <= 1 {
		c.UIFillRect(int(cx), int(cy), 1, 1, colour)
		return
	}
	r := float64(d) / 2
	for row := 0; row < d; row++ {
		fy := float64(row) + 0.5 - r
		half := math.Sqrt(math.Max(0, r*r-fy*fy))
		w := int(math.Round(half * 2))
		if w <= 0 {
			continue
		}
		c.UIFillRect(int(cx)-w/2, int(cy)-int(r)+row, w, 1, colour)
	}
}

// inkThickLine fills a thick segment with a square brush stepped one pixel
// along the line. A coarser step leaves the brush's corners standing out as a
// row of blocks; one pixel keeps the edge smooth enough to read as a line.
func inkThickLine(c *client.Client, x0, y0, x1, y1 int32, width int, colour byte) {
	if width < 1 {
		width = 1
	}
	half := int32(width / 2)
	dx, dy := x1-x0, y1-y0
	steps := inkAbs(dx)
	if inkAbs(dy) > steps {
		steps = inkAbs(dy)
	}
	if steps == 0 {
		c.UIFillRect(int(x0)-int(half), int(y0)-int(half), width, width, colour)
		return
	}
	for i := int32(0); i <= steps; i++ {
		x := x0 + dx*i/steps
		y := y0 + dy*i/steps
		c.UIFillRect(int(x)-int(half), int(y)-int(half), width, width, colour)
	}
}

// drawInkRadar searches the radar for every ally's fresh annotation and locks
// onto it. The strokes themselves are never drawn on the small map — the
// battlefield already carries them — only the warning: a bracket that gathers
// in from well outside the spot, over and over, settles into the small
// bracket, blinks while the lock cue plays, holds a moment and then goes away.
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
	// The warning crosses the whole game view, so it needs the framebuffer's
	// own size rather than the play area's.
	screenW, screenH := c.Size()
	viewW, viewH := int32(screenW), int32(screenH)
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
	chime := b.inkChimeTicks()
	for _, stroke := range cur.Ink {
		if !b.sess.InkVisibleTo(stroke.Owner, viewer) || len(stroke.Points) == 0 {
			continue
		}
		// The target is the stroke's last point: where the drawing seat let
		// go, which is also the dot's own position.
		last := stroke.Points[len(stroke.Points)-1]
		tx, ty := toScreen(int32(int16(int64(last.X)>>16)), int32(int16(int64(last.Z)>>16)))
		// The warning wears the drawing seat's player colour, the same one the
		// stroke has on the battlefield, so the radar says who is calling.
		colour := b.inkColour(stroke.Owner, cur)
		age := cur.Tick - stroke.Tick
		switch {
		case age < inkSearchTicks:
			// The trains start at the edge of the battlefield, not at the edge
			// of the radar box: the warning has to cross the game view to pull
			// the eye there. The screen, not the play area, gives that edge —
			// the play area is the map's own size in world pixels.
			drawInkGather(c, tx, ty, viewW, viewH, age, colour)
		default:
			// Locked: the bracket blinks through the cue and keeps blinking
			// until the warning leaves, so a mark cannot be missed by looking
			// away for a second.
			if age < inkSearchTicks+chime+inkLingerTicks {
				drawInkLock(c, tx, ty, age-inkSearchTicks, colour)
			}
		}
	}
}

// drawInkGather is the radar looking: eight bearings each send a train of
// little triangles flying in on the spot, blinking as they travel, three
// rounds over. Every train starts where its bearing leaves the screen, so the
// triangles sweep the whole battlefield and not just the radar box; nothing
// traces the bearing itself.
func drawInkGather(c *client.Client, tx, ty int32, screenW, screenH int32, age uint32, colour byte) {
	per := uint32(inkSearchTicks / inkSearchRounds)
	if per == 0 {
		per = 1
	}
	f := float64(age%per) / float64(per)
	for d := 0; d < inkGatherDirs; d++ {
		angle := 2 * math.Pi * float64(d) / float64(inkGatherDirs)
		ux, uy := math.Cos(angle), math.Sin(angle)
		reach := inkScreenReach(float64(tx), float64(ty), ux, uy, screenW, screenH)
		// A bearing the radar corner leaves almost at once would only flash on
		// the spot, which is what the brief is not about.
		if reach < inkGatherMinReach {
			continue
		}
		for j := 0; j < inkGatherArrows; j++ {
			// Each arrow in a train trails the one ahead by a fixed slice of
			// the round, so several are on screen at once and they arrive in
			// file. Six of them need a shorter slice than three did, or the
			// train spreads past the round and thins out again.
			step := f - float64(j)*inkGatherSpacing
			if step <= 0 {
				continue
			}
			if step > 1 {
				step = 1
			}
			// Ease in: slow at the rim, quick onto the spot.
			ease := step * step
			r := reach * (1 - ease)
			if r < 1 {
				continue
			}
			if (age/2+uint32(d)+uint32(j))%2 == 1 {
				continue
			}
			// The apex points at the spot, so the wedge reads as flying in
			// rather than away: the bearing is reversed here, not in inkArrow.
			// It shrinks as it closes, so the far ones are the big ones.
			scale := inkArrowMinScale + (1-inkArrowMinScale)*(r/reach)
			inkArrow(c, float64(tx)+ux*r, float64(ty)+uy*r, -ux, -uy, scale, colour)
		}
	}
}

// inkScreenReach returns how far the ray leaving (x, y) along (ux, uy) runs
// before it leaves a play area of playW by playH. Zero means it starts outside
// or is degenerate.
func inkScreenReach(x, y, ux, uy float64, playW, playH int32) float64 {
	reach := math.Inf(1)
	if ux > 0 {
		reach = math.Min(reach, (float64(playW)-x)/ux)
	} else if ux < 0 {
		reach = math.Min(reach, (0-x)/ux)
	}
	if uy > 0 {
		reach = math.Min(reach, (float64(playH)-y)/uy)
	} else if uy < 0 {
		reach = math.Min(reach, (0-y)/uy)
	}
	if math.IsInf(reach, 1) || reach < 0 {
		return 0
	}
	return reach
}

// inkArrow is a solid wedge: its apex sits at (x, y) and points along (ux, uy),
// the tail widening behind it to inkArrowWidth. Rows run two pixels apart along
// the bearing with the half-width growing linearly, which is the plain isosceles
// dart the brief sketched — long, narrow, and wide enough to be seen crossing a
// whole screen.
func inkArrow(c *client.Client, x, y float64, ux, uy float64, scale float64, colour byte) {
	nx, ny := -uy, ux
	if scale > 1 {
		scale = 1
	} else if scale < inkArrowMinScale {
		scale = inkArrowMinScale
	}
	reach := float64(inkArrowLength) * scale
	half := float64(inkArrowWidth) * scale / 2
	for back := 0.0; back <= reach; back += 2 {
		span := half * back / reach
		bx := x - ux*back
		by := y - uy*back
		if span < 1 {
			c.UIFillRect(int(bx)-1, int(by)-1, 2, 2, colour)
			continue
		}
		for k := -span; k <= span; k += 2 {
			px := bx + nx*k
			py := by + ny*k
			c.UIFillRect(int(px)-1, int(py)-1, 2, 2, colour)
		}
	}
}

// drawInkLock blinks the settled bracket on and off while the cue that
// announced it plays.
func drawInkLock(c *client.Client, tx, ty int32, since uint32, colour byte) {
	if (since/inkLockBlink)%2 == 1 {
		return
	}
	drawInkBracket(c, tx, ty, inkLockNear, colour)
	c.UIFillRect(int(tx), int(ty), 1, 1, colour)
}

// drawInkBracket is the four-corner reticle: a corner block at each corner of
// a square of the given half-size, with arm sized to stay square at every
// distance.
func drawInkBracket(c *client.Client, tx, ty int32, size int32, colour byte) {
	if size < 2 {
		size = 2
	}
	arm := int32(2)
	if size >= inkLockNear*2 {
		arm = 3
	}
	lo := size - arm + 1
	c.UIFillRect(int(tx-size), int(ty-size), int(arm), int(arm), colour)
	c.UIFillRect(int(tx+lo), int(ty-size), int(arm), int(arm), colour)
	c.UIFillRect(int(tx-size), int(ty+lo), int(arm), int(arm), colour)
	c.UIFillRect(int(tx+lo), int(ty+lo), int(arm), int(arm), colour)
}
