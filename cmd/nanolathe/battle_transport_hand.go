package main

import (
	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/hud"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/render"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// The hand-drawn transport box. With the route panel off, or with no end of a
// pair armed in the list, Load and Unload stop meaning "the first end of a
// route pair" and mean what a player drawing a rectangle on the map expects:
// the selected carriers go to that rectangle, lift what stands in it -- or set
// their whole hold down in it -- once, and come away. There is no second box,
// no berth, no lamp and no shuttle.
//
// The capture, the drawing and the command are this file's own. The route
// panel keeps its rectangle helper, its plate skin and its pair service
// untouched: a hand box never calls any of them, and its gesture is taken
// before the panel's own capture ever sees the press.
//
// What a hand box does borrow is the two view transforms every gesture uses --
// the pointer-to-world ray and the world-to-screen projection -- because those
// belong to the map, not to the panel.

// handBoxDrag is one drawn rectangle being dragged. It is a separate state
// record from the panel's capture on purpose: the two gestures have different
// rules (this one needs carriers, has no builder page, and ends in a once-only
// pass), and sharing one record is what once made an armed click on freight
// publish a box.
type handBoxDrag struct {
	load       bool
	start, end dragPoint
	pressX     int32
	pressY     int32
	dragged    bool
}

// beginHandBoxDrag starts the gesture before the panel's capture is offered the
// press. It answers false unless the panel is off, Load or Unload is armed, and
// the selection holds at least one hull that can carry: with nothing to carry
// the press belongs to the panel, which is the only consumer that can use it.
func (b *battleSession) beginHandBoxDrag(cl *client.Client, mouse input.MouseState, mods input.Modifiers) bool {
	if b == nil || b.sess == nil || cl == nil || !cl.IsFocused() || b.cam == nil || b.cat == nil {
		return false
	}
	if !b.handTransportMode() || !mouse.Pressed(input.MouseButtonLeft) {
		return false
	}
	state := &b.battleState().Input
	if state.Latch != input.LatchPickup && state.Latch != input.LatchUnload {
		return false
	}
	if state.HUDCaptured || state.PlaceCaptured || state.DragActive || b.palettePointerOwned {
		return false
	}
	mx, my := int32(mouse.X), int32(mouse.Y)
	if b.classifyPointer(mx, my) != battlePointerViewport {
		return false
	}
	f, ok := b.currentSnapshot()
	if !ok || len(b.handTransportCarriers(f)) == 0 {
		return false
	}
	wx, _, wz := b.cursorWorld(mx, my)
	p := dragPoint{int32(wx.Floor()), int32(wz.Floor())}
	b.handBoxDrag = &handBoxDrag{
		load:   state.Latch == input.LatchPickup,
		start:  p,
		end:    p,
		pressX: mx,
		pressY: my,
	}
	return true
}

// serviceHandBoxDrag keeps the gesture alive, and on release either publishes a
// box or issues the plain single-piece order a short press always meant.
func (b *battleSession) serviceHandBoxDrag(in *input.State, cl *client.Client, mouse input.MouseState, mods input.Modifiers) bool {
	d := b.handBoxDrag
	if d == nil {
		return false
	}
	state := &b.battleState().Input
	if battleShortcutKeyboard(in).KeyDown(input.KeyEscape) || mouse.Pressed(input.MouseButtonRight) {
		b.handBoxDrag = nil
		b.resetOrderLatch()
		return true
	}
	if state.Latch != input.LatchPickup && state.Latch != input.LatchUnload {
		// Another command took the latch: this gesture is over.
		b.handBoxDrag = nil
		return true
	}
	if cl == nil || !cl.IsFocused() || b.sess == nil {
		b.handBoxDrag = nil
		return false
	}
	mx, my := int32(mouse.X), int32(mouse.Y)
	dx, dy := int64(mx-d.pressX), int64(my-d.pressY)
	d.dragged = d.dragged || dx*dx+dy*dy >= commandDragPixels*commandDragPixels
	wx, _, wz := b.cursorWorld(mx, my)
	d.end = dragPoint{int32(wx.Floor()), int32(wz.Floor())}
	state.PointerX, state.PointerY = mx, my
	state.ShiftHeld = mods.Shift
	if mouse.Held(input.MouseButtonLeft) {
		return true
	}
	if !mouse.Released(input.MouseButtonLeft) {
		return true
	}
	b.handBoxDrag = nil
	latch := input.LatchPickup
	if !d.load {
		latch = input.LatchUnload
	}
	if !d.dragged {
		// A press is one piece, and every such press plays one hand-over: the
		// retail single-target order, the same one the armed click has always
		// sent.
		if code := hud.LatchToCode(latch); code != 0 && b.orderSelected(code, d.pressX, d.pressY, mods.Shift) {
			if mods.Shift {
				state.ShiftLatchSticky = true
			} else {
				b.resetOrderLatch()
			}
		}
		return true
	}
	if f, ok := b.currentSnapshot(); ok {
		b.submitHandTransportBox(f, latch, d.start, d.end)
	}
	if mods.Shift {
		state.ShiftLatchSticky = true
	} else {
		b.resetOrderLatch()
	}
	return true
}

// handTransportMode reports whether a Load or Unload drag is a hand box rather
// than one end of a route pair.
//
// The whole answer is the leg. The hand box is the fast leg's gesture and retail
// keeps the route panel's box untouched, so the switch is the transport branch
// and nothing else. It is not the panel's on/off toggle -- that one is on by
// default -- and it is not "is a line armed" either: a row armed in the list
// used to take the press back, so a player who pressed L after arming a row got
// a route rectangle instead of a job, and a player who pressed L with a carrier
// selected got the panel's plate painted under the pointer. Pressing L with a
// carrier selected now always draws a job.
func (b *battleSession) handTransportMode() bool {
	if b == nil || b.sess == nil {
		return false
	}
	return b.sess.TransportLeg() == session.TransportLegFast
}

// handTransportCursor is the shape the pointer wears while the hand transport
// gesture owns it. Two arms answer it: a rectangle in flight wears its own
// colour's shape, and an armed LOAD/UNLOAD over a selection that can carry
// freight wears the same shape before the first press. The second arm is the
// one the chooser cannot supply: its per-actor rows judge an armed click on the
// unit under the pointer, and the box is drawn on the ground between units.
func (b *battleSession) handTransportCursor() (int, bool) {
	if b == nil {
		return 0, false
	}
	if d := b.handBoxDrag; d != nil {
		if d.load {
			return render.CursorLoad, true
		}
		return render.CursorUnload, true
	}
	latch := b.battleState().Input.Latch
	if latch != input.LatchPickup && latch != input.LatchUnload {
		return 0, false
	}
	if !b.handTransportMode() {
		return 0, false
	}
	f, ok := b.currentSnapshot()
	if !ok || len(b.handTransportCarriers(f)) == 0 {
		return 0, false
	}
	if latch == input.LatchPickup {
		return render.CursorLoad, true
	}
	return render.CursorUnload, true
}

// handBoxFromDrag turns the gesture's two corners into the rectangle the
// command carries. The corners are world cells; the rectangle is vertex plus
// size, so a drag from right to left or bottom to top is the same box.
func handBoxFromDrag(a, z dragPoint) orders.RouteRect {
	x0, x1 := a.x, z.x
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	z0, z1 := a.z, z.z
	if z1 < z0 {
		z0, z1 = z1, z0
	}
	return orders.RouteRect{
		X: numeric.FixedFromInt(int64(x0)), Z: numeric.FixedFromInt(int64(z0)),
		W: numeric.FixedFromInt(int64(x1 - x0)), H: numeric.FixedFromInt(int64(z1 - z0)),
	}
}

// handTransportCarriers is the part of the selection that can carry freight on
// a hand box: the viewer's own hulls, with the allocation serial the command
// needs to name them.
func (b *battleSession) handTransportCarriers(f *frame.Frame) []orders.RouteMember {
	if b == nil || b.cat == nil || f == nil {
		return nil
	}
	roster := b.routeRosterFromSelection(f)
	out := roster[:0]
	for _, m := range roster {
		v, ok := snapshotUnitByHandle(f, m.Handle)
		if !ok {
			continue
		}
		def, ok := b.cat.Unit(v.DefName)
		if !ok || def == nil || !def.CarriesFreight() {
			continue
		}
		out = append(out, m)
	}
	return out
}

// submitHandTransportBox publishes one command per carrier. One carrier, one
// command: the rectangle and the direction travel with each hull, so a
// selection of three drops its three boxes on the same tick and a refused hull
// does not take the other two with it.
func (b *battleSession) submitHandTransportBox(f *frame.Frame, latch input.Latch, a, z dragPoint) int {
	if b == nil || b.sess == nil {
		return 0
	}
	box := handBoxFromDrag(a, z)
	if box.W <= 0 || box.H <= 0 {
		return 0
	}
	op := session.TransportRouteHandLoad
	if latch == input.LatchUnload {
		op = session.TransportRouteHandDrop
	}
	issued := 0
	for _, m := range b.handTransportCarriers(f) {
		err := b.enqueueHumanCommand(session.HumanCommand{
			Kind: session.HumanTransportRoute,
			TransportRoute: session.HumanTransportRouteCommand{
				Op:     op,
				Load:   box,
				Member: m,
			},
		})
		if err == nil {
			issued++
		}
	}
	return issued
}

// drawHandBoxDrag paints the gesture. It is a screen-space frame -- two rims, a
// corner tick at each vertex and a cross at the middle -- so the shape cannot be
// mistaken for the route panel's ground-following plate, and so none of the
// panel's drawing has to be asked to draw it. Green is the load's colour and
// red the drop's.
func (b *battleSession) drawHandBoxDrag(cl *client.Client) {
	d := b.handBoxDrag
	if d == nil || cl == nil || b.sess == nil || !d.dragged {
		return
	}
	color := cl.GUIColor(hud.GhostColorLegal)
	if !d.load {
		color = cl.GUIColor(hud.GhostColorIllegal)
	}
	ax, az := d.start.x, d.start.z
	bx, bz := d.end.x, d.end.z
	if bx < ax {
		ax, bx = bx, ax
	}
	if bz < az {
		az, bz = bz, az
	}
	l, t := b.handCellScreen(cl, ax, az)
	r, bt := b.handCellScreen(cl, bx, bz)
	if r < l {
		l, r = r, l
	}
	if bt < t {
		t, bt = bt, t
	}
	w, h := int(r-l), int(bt-t)
	cl.UIFrameRect(int(l), int(t), w, h, color)
	if w > 3 && h > 3 {
		cl.UIFrameRect(int(l)+1, int(t)+1, w-2, h-2, color)
	}
	// A tick at each vertex: six pixels along, two across, drawn inside the
	// box so it reads on any ground.
	const tick, thick = 6, 2
	cl.UIFrameRect(int(l), int(t), tick, thick, color)
	cl.UIFrameRect(int(l), int(t), thick, tick, color)
	cl.UIFrameRect(int(r)-tick, int(t), tick, thick, color)
	cl.UIFrameRect(int(r)-thick, int(t), thick, tick, color)
	cl.UIFrameRect(int(l), int(bt)-thick, tick, thick, color)
	cl.UIFrameRect(int(l), int(bt)-tick, thick, tick, color)
	cl.UIFrameRect(int(r)-tick, int(bt)-thick, tick, thick, color)
	cl.UIFrameRect(int(r)-thick, int(bt)-tick, thick, tick, color)
	if w > 9 && h > 9 {
		mx, my := int(l)+w/2, int(t)+h/2
		cl.UIFrameRect(mx-4, my, 9, 1, color)
		cl.UIFrameRect(mx, my-4, 1, 9, color)
	}
}

// handCellScreen is the cell's corner on screen at the terrain height under it.
func (b *battleSession) handCellScreen(cl *client.Client, cx, cz int32) (int32, int32) {
	x, z := numeric.FixedFromInt(int64(cx)), numeric.FixedFromInt(int64(cz))
	y := numeric.Fixed(0)
	if b.sess != nil && b.sess.World != nil {
		if h := b.sess.World.HeightAt(x, z); h >= 0 {
			y = h
		}
	}
	px, py := cl.WorldToScreenPx(x, y, z)
	return px - camera.OriginX, py - camera.OriginY
}
