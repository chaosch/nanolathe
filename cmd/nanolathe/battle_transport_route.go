// The two-box transport route gesture and its on-map view
// [DESIGN_TRANSPORT_ROUTES §3, §9].
//
// The gesture is two rectangles: Load first, Unload second, in either order.
// Each box is merely recorded when it is drawn; the pair travels to the session
// as one kind 51 creation only once both exist, so a half-drawn route is never
// published and a cancelled box leaves nothing behind.
//
// The carriers are the units selected when the second box lands. The first of
// them rides along on the creation because the table assigns the identity and
// the client cannot name it yet; the rest follow as ordinary assignments on the
// first frame that publishes the new route.

package main

import (
	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/hud"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// The two slots of the pair. The order they are drawn in does not matter; the
// slot does, because Load and Unload are not interchangeable.
const (
	routeBoxLoad = 0
	routeBoxDrop = 1
)

// routeRectFromDrag turns a gesture's two corners into vertex plus size in
// world units, the same normalization the table stores.
func routeRectFromDrag(a, z dragPoint) [4]numeric.Fixed {
	x0, x1 := a.x, z.x
	if x1 < x0 {
		x0, x1 = x1, x0
	}
	z0, z1 := a.z, z.z
	if z1 < z0 {
		z0, z1 = z1, z0
	}
	return [4]numeric.Fixed{
		numeric.FixedFromInt(int64(x0)), numeric.FixedFromInt(int64(z0)),
		numeric.FixedFromInt(int64(x1 - x0)), numeric.FixedFromInt(int64(z1 - z0)),
	}
}

// serviceTransportRouteBox records one box of the pair and, once both are in,
// hands the whole route to the command queue.
func (b *battleSession) serviceTransportRouteBox(f *frame.Frame, latch input.Latch, a, z dragPoint) {
	if b == nil || b.sess == nil {
		return
	}
	slot := routeBoxLoad
	if latch == input.LatchUnload {
		slot = routeBoxDrop
	}
	r := routeRectFromDrag(a, z)
	if r[2] <= 0 || r[3] <= 0 {
		return
	}
	b.routeBox[slot] = r
	b.routeHasBox[slot] = true
	if b.routeHasBox[routeBoxLoad] && b.routeHasBox[routeBoxDrop] {
		b.submitTransportRoute(f)
	}
}

// submitTransportRoute publishes the completed pair. The roster comes from the
// current selection: a route without carriers is legal and simply idles, so an
// empty selection still creates the boxes the player just drew.
func (b *battleSession) submitTransportRoute(f *frame.Frame) {
	if b == nil || b.sess == nil {
		return
	}
	load := b.routeBox[routeBoxLoad]
	drop := b.routeBox[routeBoxDrop]
	b.routeHasBox[routeBoxLoad] = false
	b.routeHasBox[routeBoxDrop] = false

	// One carrier, one route. Three hulls drawn on one pair of boxes get three
	// routes over the same ground: each of them works its own entries, and the
	// berth table spreads the three of them along the edge so the lines they
	// sail do not overlap.
	roster := b.routeRosterFromSelection(f)
	b.routeRoster = b.routeRoster[:0]
	if len(roster) == 0 {
		roster = []orders.RouteMember{{}}
	}
	issued := 0
	var failure error
	for _, m := range roster {
		err := b.enqueueHumanCommand(session.HumanCommand{
			Kind: session.HumanTransportRoute,
			TransportRoute: session.HumanTransportRouteCommand{
				Op:     session.TransportRouteAdd,
				Load:   orders.RouteRect{X: load[0], Z: load[1], W: load[2], H: load[3]},
				Drop:   orders.RouteRect{X: drop[0], Z: drop[1], W: drop[2], H: drop[3]},
				Member: m,
			},
		})
		if err != nil {
			failure = err
			continue
		}
		issued++
	}
	if issued == 0 && failure != nil {
		if ring := b.messageRing(); ring != nil {
			ring.PostSilent(failure.Error(), 0, b.currentTick())
		}
		return
	}
	if ring := b.messageRing(); ring != nil {
		ring.PostSilent("Transport route created", 0, b.currentTick())
	}
}

// routeRosterFromSelection is the carriers the created route starts with: the
// selected units this seat owns, in slot order, capped at the table's roster
// size. Whether a unit may actually carry freight is not decided here — the
// admission rule answers that every time the dispatcher picks it.
func (b *battleSession) routeRosterFromSelection(f *frame.Frame) []orders.RouteMember {
	if f == nil || len(f.Selection.Handles) == 0 {
		return nil
	}
	out := make([]orders.RouteMember, 0, len(f.Selection.Handles))
	viewer := b.sess.LocalOwner
	for _, h := range f.Selection.Handles {
		v, ok := snapshotUnitByHandle(f, h)
		if !ok || v.Owner != viewer || v.AllocationSerial == 0 {
			continue
		}
		out = append(out, orders.RouteMember{Handle: pool.Handle(v.Slot), AllocSeq: v.AllocationSerial})
		if len(out) == orders.RouteMembersMax {
			break
		}
	}
	return out
}

// serviceTransportRouteRoster assigns the carriers a creation could not name.
// The table hands out the identity, so the client learns it from the published
// view: the first route this seat has not seen before and owns is the one the
// pending roster belongs to.
func (b *battleSession) serviceTransportRouteRoster(f *frame.Frame) {
	if b == nil || b.sess == nil || f == nil {
		return
	}
	if len(f.Routes) == 0 {
		return
	}
	if b.routeKnown == nil {
		b.routeKnown = make(map[uint32]bool, len(f.Routes))
	}
	viewer := int(b.sess.LocalOwner)
	for _, v := range f.Routes {
		if b.routeKnown[v.ID] {
			continue
		}
		b.routeKnown[v.ID] = true
		if int(v.Owner) != viewer || len(b.routeRoster) == 0 {
			continue
		}
		for _, m := range b.routeRoster {
			_ = b.enqueueHumanCommand(session.HumanCommand{
				Kind: session.HumanTransportRoute,
				TransportRoute: session.HumanTransportRouteCommand{
					Op: session.TransportRouteAssign, Route: v.ID, Member: m,
				},
			})
		}
		b.routeRoster = b.routeRoster[:0]
	}
}

// drawTransportRoutes draws both boxes of every route the alliance can see: the
// load area in the owner's colour, the drop area in the same colour, so the two
// ends of one route are told apart by the arrows and not by a legend.
//
// The drawing is a free function so the preview film, which has a client and a
// frame but no battle session, paints exactly the same boxes the battle does.
func drawTransportRoutes(cl *client.Client, cur *frame.Frame) {
	if cl == nil || cur == nil || len(cur.Routes) == 0 {
		return
	}
	for _, r := range cur.Routes {
		drawRouteRect(cl, cur, r, true)
		drawRouteRect(cl, cur, r, false)
	}
}

// drawRouteRect draws one rectangle: the rim only. The interior is left clear
// because the units inside it are what the player is watching.
func drawRouteRect(cl *client.Client, cur *frame.Frame, r frame.TransportRouteView, load bool) {
	x, z, w, h := r.DropX, r.DropZ, r.DropW, r.DropH
	if load {
		x, z, w, h = r.LoadX, r.LoadZ, r.LoadW, r.LoadH
	}
	if w <= 0 || h <= 0 {
		return
	}
	x0, z0 := int32(x.Floor()), int32(z.Floor())
	x1, z1 := int32((x + w).Floor()), int32((z + h).Floor())
	if x1 <= x0 || z1 <= z0 {
		return
	}
	color := routeInk(cl, cur, r, load)
	routeLineWeight(cl, dragPoint{x0, z0}, dragPoint{x1, z0}, color, 1)
	routeLineWeight(cl, dragPoint{x1, z0}, dragPoint{x1, z1}, color, 1)
	routeLineWeight(cl, dragPoint{x1, z1}, dragPoint{x0, z1}, color, 1)
	routeLineWeight(cl, dragPoint{x0, z1}, dragPoint{x0, z0}, color, 1)
	routeArrows(cl, load, x0, z0, x1, z1, color)
}

// The arrow geometry is the layer's own: a head small enough to sit between
// tile spacings, lifted off the rim so the outline stays readable under it, and
// a shaft capped so a large box does not grow an arrow that reads as an edge.
const (
	routeArrowWing  = int32(11)
	routeArrowInset = int32(6)
	routeArrowRod   = int32(44)
	routeArrowHalf  = int32(2)
)

// routeArrow paints one head: an optional shaft from sx,sz along dir, and the
// two wings at its tip. dir is a unit step on one of the four axes.
func routeArrow(cl *client.Client, sx, sz, dirX, dirZ, length int32, color uint8) {
	ex, ez := sx+dirX*length, sz+dirZ*length
	if length > 0 {
		routeLineWeight(cl, dragPoint{sx, sz}, dragPoint{ex, ez}, color, routeArrowHalf)
	}
	w := routeArrowWing
	routeLineWeight(cl, dragPoint{ex - dirX*w + dirZ*w/2, ez - dirZ*w - dirX*w/2}, dragPoint{ex, ez}, color, routeArrowHalf)
	routeLineWeight(cl, dragPoint{ex - dirX*w - dirZ*w/2, ez - dirZ*w + dirX*w/2}, dragPoint{ex, ez}, color, routeArrowHalf)
}

// routeArrows marks what the rectangle does: four heads, one per side, each with
// a shaft -- inward for a load box (units go in), outward for a drop box (units
// come out). A fan of small heads read as noise; direction is the only thing the
// player has to recognise.
func routeArrows(cl *client.Client, load bool, x0, z0, x1, z1 int32, color uint8) {
	w, h := x1-x0, z1-z0
	rod := w
	if h < rod {
		rod = h
	}
	rod /= 4
	if rod > routeArrowRod {
		rod = routeArrowRod
	}
	if rod < routeArrowWing+4 {
		rod = routeArrowWing + 4
	}
	midX, midZ := (x0+x1)/2, (z0+z1)/2
	if load {
		routeArrow(cl, midX, z0, 0, 1, rod, color)
		routeArrow(cl, midX, z1, 0, -1, rod, color)
		routeArrow(cl, x0, midZ, 1, 0, rod, color)
		routeArrow(cl, x1, midZ, -1, 0, rod, color)
		return
	}
	const inset = routeArrowInset
	routeArrow(cl, midX, z0-inset+rod, 0, -1, rod, color)
	routeArrow(cl, midX, z1+inset-rod, 0, 1, rod, color)
	routeArrow(cl, x0-inset+rod, midZ, -1, 0, rod, color)
	routeArrow(cl, x1+inset-rod, midZ, 1, 0, rod, color)
}

// routeLineWeight is the battle's drag line drawn without the battle: the edge
// follows the terrain in cell-sized steps and each run is filled at the given
// half thickness.
func routeLineWeight(cl *client.Client, a, z dragPoint, color uint8, half int32) {
	dx, dz := z.x-a.x, z.z-a.z
	span := dx
	if span < 0 {
		span = -span
	}
	if dz < 0 && -dz > span {
		span = -dz
	} else if dz > 0 && dz > span {
		span = dz
	}
	steps := span / dragGroundStep
	if steps < 1 {
		steps = 1
	}
	prev := routeProjectGround(cl, a)
	for i := int32(1); i <= steps; i++ {
		p := dragPoint{a.x + dx*i/steps, a.z + dz*i/steps}
		cur := routeProjectGround(cl, p)
		rasterDragEdgeWeight(cl, prev, cur, color, half)
		prev = cur
	}
}

// routeProjectGround projects one cell corner at the ground under it.
func routeProjectGround(cl *client.Client, p dragPoint) hud.QueuePoint {
	pos := dragGroundPosition(cl, p)
	x, y := cl.WorldToScreenPx(pos.X, pos.Y, pos.Z)
	return hud.QueuePoint{X: x - camera.OriginX, Y: y - camera.OriginY}
}

// routeProject is the world-to-screen step the battle's own drag drawing uses,
// written without the battle so the preview can share it.
func routeProject(cl *client.Client, pos orders.ResolvePos) hud.QueuePoint {
	x, y := cl.WorldToScreenPx(pos.X, pos.Y, pos.Z)
	return hud.QueuePoint{X: x - camera.OriginX, Y: y - camera.OriginY}
}

// routeInk is the colour a box is drawn in: the colour the owner picked in the
// lobby, so an ally's route is recognised as his and the seat's own needs no
// legend. The slot index is only the fallback, because a player may pick a
// colour that is not his row's.
func routeInk(cl *client.Client, cur *frame.Frame, r frame.TransportRouteView, load bool) uint8 {
	if cl != nil {
		if cur != nil && int(r.Owner) < len(cur.Players) {
			if row := cur.Players[r.Owner]; row.Present {
				if color, ok := cl.PlayerTeamColour(row.Logo); ok {
					return color
				}
			}
		}
		if color, ok := cl.PlayerTeamColour(r.Owner); ok {
			return color
		}
	}
	if load {
		return cl.GUIColor(hud.GhostColorLegal)
	}
	return cl.GUIColor(hud.GhostColorClearance)
}

// submitTransportMode switches the live leg branch through the command stream.
func (b *battleSession) submitTransportMode(fast bool) {
	if b == nil || b.sess == nil {
		return
	}
	mode := session.TransportLegRetail
	if fast {
		mode = session.TransportLegFast
	}
	_ = b.enqueueHumanCommand(session.HumanCommand{
		Kind:          session.HumanTransportOptions,
		TransportMode: mode,
	})
}

// The hold that deletes a route: 600 ms at the simulation's 30 ticks per second,
// and a pointer that may drift six pixels before the press stops being a hold.
const (
	routeHoldTicks = 18
	routeHoldSlop  = 6
)

// routeHold is the press-and-hold delete in flight.
type routeHold struct {
	active bool
	// fired records that this press already deleted its route, so the release
	// does not also send the retail right-click order.
	fired bool
	owner uint8
	id    uint32
	x, y  int32
	tick  uint32
}

// routeViewHolds reports whether a world position falls inside one rectangle of
// a published route.
func routeViewHolds(v frame.TransportRouteView, load bool, x, z numeric.Fixed) bool {
	rx, rz, rw, rh := v.DropX, v.DropZ, v.DropW, v.DropH
	if load {
		rx, rz, rw, rh = v.LoadX, v.LoadZ, v.LoadW, v.LoadH
	}
	return x >= rx && x <= rx+rw && z >= rz && z <= rz+rh
}

// transportRouteAt finds the route and the box under a world position. The
// seat's own routes win over an ally's, then publication order decides.
func (b *battleSession) transportRouteAt(f *frame.Frame, x, z numeric.Fixed) (frame.TransportRouteView, bool, bool) {
	if b == nil || b.sess == nil || f == nil {
		return frame.TransportRouteView{}, false, false
	}
	viewer := b.sess.LocalOwner
	for pass := 0; pass < 2; pass++ {
		for _, v := range f.Routes {
			if (v.Owner == viewer) != (pass == 0) {
				continue
			}
			if routeViewHolds(v, true, x, z) {
				return v, true, true
			}
			if routeViewHolds(v, false, x, z) {
				return v, false, true
			}
		}
	}
	return frame.TransportRouteView{}, false, false
}

// transportClickTargetsUnit reports whether an armed Load/Unload click landed
// on a unit. A click on a piece is the retail single-target pickup and must
// reach the load order; only a click on bare ground belongs to the standing
// route's join gesture, because a load box covers the very freight it is meant
// to lift and every hand pickup inside it was being turned into a join.
func (b *battleSession) transportClickTargetsUnit(sx, sy int32) bool {
	if b == nil || b.sess == nil {
		return false
	}
	_, target, _ := b.pickTargetFor(input.LatchPickup, sx, sy)
	return target != nil
}

// joinTransportRouteAt is the click-sized entry into a standing route: the
// selected carriers are pointed at an existing pair of boxes instead of drawing
// a new one. An ally's route answers the click but is not joined: the viewer may
// watch it work and may not operate it.
func (b *battleSession) joinTransportRouteAt(cl *client.Client, x, y int32, queued bool) bool {
	if b == nil || b.sess == nil || cl == nil {
		return false
	}
	if b.shell != nil && !b.shell.transport.Routes() {
		// Routes off is manual mode: the armed Load/Unload click has to fall
		// through to the ordinary order so one hull can still be told to pick
		// a piece up by hand. Reporting the click as handled kept the latch
		// armed with nothing behind it, which reads as "the click only
		// selected the unit".
		return false
	}
	f, ok := b.presentedSnapshot(cl)
	if !ok || f == nil {
		return false
	}
	roster := b.routeRosterFromSelection(f)
	if len(roster) == 0 {
		return false
	}
	wx, _, wz := b.cursorWorld(x, y)
	v, _, hit := b.transportRouteAt(f, wx, wz)
	if !hit {
		return false
	}
	if v.Owner != b.sess.LocalOwner {
		if ring := b.messageRing(); ring != nil {
			ring.PostSilent("That route belongs to an ally", 0, b.currentTick())
		}
		return true
	}
	for _, m := range roster {
		if err := b.enqueueHumanCommand(session.HumanCommand{
			Kind: session.HumanTransportRoute,
			TransportRoute: session.HumanTransportRouteCommand{
				Op:     session.TransportRouteAssign,
				Route:  v.ID,
				Member: m,
			},
		}); err != nil {
			if ring := b.messageRing(); ring != nil {
				ring.PostSilent(err.Error(), 0, b.currentTick())
			}
			return false
		}
	}
	if ring := b.messageRing(); ring != nil {
		ring.PostSilent("Transport route joined", 0, b.currentTick())
	}
	return true
}

// removeTransportRoute deletes a route and, with it, the carriers working it.
func (b *battleSession) removeTransportRoute(hold routeHold) {
	if b == nil || b.sess == nil {
		return
	}
	if err := b.enqueueHumanCommand(session.HumanCommand{
		Kind:           session.HumanTransportRoute,
		TransportRoute: session.HumanTransportRouteCommand{Op: session.TransportRouteRemove, Route: hold.id},
	}); err != nil {
		if ring := b.messageRing(); ring != nil {
			ring.PostSilent(err.Error(), 0, b.currentTick())
		}
		return
	}
	if ring := b.messageRing(); ring != nil {
		ring.PostSilent("Transport route deleted", 0, b.currentTick())
	}
}

// serviceTransportRouteHold owns the right button while it is held over a
// route. A press that lands on a route takes the press away from the idle
// contextual order; a release before the threshold hands it back, so a short
// right click still moves the selection.
func (b *battleSession) serviceTransportRouteHold(cl *client.Client, mouse input.MouseState, modifiers input.Modifiers, f *frame.Frame) bool {
	if b == nil {
		return false
	}
	hold := &b.routeHold
	if hold.active {
		dx := int32(mouse.X) - hold.x
		dy := int32(mouse.Y) - hold.y
		if dx*dx+dy*dy > routeHoldSlop*routeHoldSlop {
			hold.active = false
			return false
		}
		if !mouse.Held(input.MouseButtonRight) {
			short := !hold.fired
			hold.active = false
			if short && b.interfaceTypeRightClick() && b.hasSelection() {
				b.orderSelected(1, int32(mouse.X), int32(mouse.Y), modifiers.Shift)
			}
			return true
		}
		if !hold.fired {
			if tick := b.currentTick(); tick >= hold.tick+routeHoldTicks {
				hold.fired = true
				b.removeTransportRoute(*hold)
				hold.active = false
			}
		}
		return true
	}
	if !mouse.Pressed(input.MouseButtonRight) {
		return false
	}
	if cl == nil || !cl.IsFocused() || b.cam == nil || b.sess == nil || f == nil || b.modernDrag != nil {
		return false
	}
	if modifiers.Ctrl || modifiers.Alt {
		return false
	}
	mx, my := int32(mouse.X), int32(mouse.Y)
	if b.classifyPointer(mx, my) != battlePointerViewport {
		return false
	}
	state := &b.battleState().Input
	if state.Latch != input.LatchNormal || state.BuildDef != "" || b.battleState().PlacementArmed() {
		return false
	}
	wx, _, wz := b.cursorWorld(mx, my)
	v, _, hit := b.transportRouteAt(f, wx, wz)
	if !hit {
		return false
	}
	*hold = routeHold{active: true, owner: v.Owner, id: v.ID, x: mx, y: my, tick: b.currentTick()}
	return true
}
