// The two-box transport route gesture and its on-map view
// [DESIGN_TRANSPORT_ROUTES §3, §9].
//
// The gesture is two rectangles, one per end of a route, in either order. Each
// box is recorded on the line that owns it; the line lives in the HUD list
// (battle_route_panel.go) and is what the player creates, so a half-drawn pair
// stays on screen and in the list until the other end arrives or the player
// takes it off the ground.
//
// The carriers are whatever is selected when the pair completes. A creation
// names one carrier per route, because the table hands out the identity and the
// client cannot name it yet: a pair drawn with three hulls selected is three
// routes over the same ground, which is exactly what the berth table spreads
// along the edge.

package main

import (
	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/hud"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/settings"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// The two ends of a pair. The order they are drawn in does not matter; the end
// does, because Load and Unload are not interchangeable.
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

// serviceTransportRouteBox records one end of the pair and moves the gesture on
// to the other end. A pair that comes out complete is published at once.
//
// The line is the one the player armed in the list. A player who presses Load
// or Unload on the map without touching the list lands on the first free line,
// so the old keyboard route still works and still shows up in the list.
func (b *battleSession) serviceTransportRouteBox(f *frame.Frame, latch input.Latch, a, z dragPoint) {
	if b == nil || b.sess == nil {
		return
	}
	end := routeBoxLoad
	if latch == input.LatchUnload {
		end = routeBoxDrop
	}
	r := routeRectFromDrag(a, z)
	if r[2] <= 0 || r[3] <= 0 {
		return
	}
	row := b.routeArmedRow
	if !b.routeArmed || row < 0 || row >= len(b.routeRows) {
		row = b.firstFreeRouteRow()
		if row < 0 {
			// Five lines are the list's whole height. A sixth drawn on the map
			// would have nowhere to show, so it is refused with a reason rather
			// than dropped silently.
			if ring := b.messageRing(); ring != nil {
				ring.PostSilent(i18n.T("No free route line"), 0, b.currentTick())
			}
			return
		}
	}
	b.setRouteRowEnd(row, end, r)
	if b.routeRows[row].hasLoad && b.routeRows[row].hasDrop {
		b.submitRouteRow(f, row)
		b.clearRouteArm()
		b.resetOrderLatch()
		return
	}
	// One end drawn: the gesture hands over to the other end of the same line,
	// so the pair is two drags in a row without going back to the list.
	other := routeBoxDrop
	if end == routeBoxDrop {
		other = routeBoxLoad
	}
	b.armRouteRow(row, other)
}

// setRouteRowEnd writes one end of one line. A line that already carries
// published routes moves them onto the new rectangle instead of creating a
// second pair over the same ground.
func (b *battleSession) setRouteRowEnd(row, end int, r [4]numeric.Fixed) {
	if b == nil || row < 0 || row >= len(b.routeRows) {
		return
	}
	line := &b.routeRows[row]
	if end == routeBoxLoad {
		line.load = r
		line.hasLoad = true
		line.eraseLoad = false
	} else {
		line.drop = r
		line.hasDrop = true
		line.eraseDrop = false
	}
	if line.nids == 0 || !line.hasLoad || !line.hasDrop {
		return
	}
	for i := 0; i < line.nids; i++ {
		_ = b.enqueueHumanCommand(session.HumanCommand{
			Kind: session.HumanTransportRoute,
			TransportRoute: session.HumanTransportRouteCommand{
				Op:    session.TransportRouteMove,
				Route: line.ids[i],
				Load:  orders.RouteRect{X: line.load[0], Z: line.load[1], W: line.load[2], H: line.load[3]},
				Drop:  orders.RouteRect{X: line.drop[0], Z: line.drop[1], W: line.drop[2], H: line.drop[3]},
			},
		})
	}
}

// submitRouteRow publishes a completed pair. One carrier, one route: three
// hulls selected become three routes over the same ground, each with its own
// berth, and the line counts all three.
func (b *battleSession) submitRouteRow(f *frame.Frame, row int) {
	if b == nil || b.sess == nil || row < 0 || row >= len(b.routeRows) {
		return
	}
	line := &b.routeRows[row]
	load, drop := line.load, line.drop
	roster := b.routeRosterFromSelection(f)
	if len(roster) == 0 {
		// A pair with no carrier is legal: it sits in the list, draws on the
		// ground, and a hull can be pointed at it later.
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
	b.routePendingRow = row
	b.routePendingLeft = issued
	if ring := b.messageRing(); ring != nil {
		ring.PostSilent(i18n.T("Transport route created"), 0, b.currentTick())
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

// drawNumberedLanes draws the crossing's six lanes: lamp to lamp, straight, in
// the sheet's order. Nothing is routed, bent or checked here -- the sheet is what
// the dispatcher walks, and the picture is the sheet.
//
// A lane that stays on ground a wheel can take and a lane that does not are
// drawn in two inks, so a leg the sheet sends over the water reads at once
// against one that runs along the beach.
func drawNumberedLanes(cl *client.Client, cur *frame.Frame, sess *session.Session, r frame.TransportRouteView, dry []bool, hot int, showAll bool) {
	// hot is the lane a selected hull works, or -1. It is drawn heavier than the
	// rest and it is the only lane drawn when the sheet is otherwise hidden: a
	// player who clicks a transport should see the line it runs on without
	// switching the whole sheet on.
	// hot is the lane a selected hull works, or -1. It is drawn heavier than the
	// rest and it is the only lane drawn when the sheet is otherwise hidden: a
	// player who clicks a transport should see the line it runs on without
	// switching the whole sheet on.
	// Both ends have to stand: one box alone is a half-drawn line, and the lanes
	// of a pair are the pair.
	if cl == nil || r.LoadW <= 0 || r.LoadH <= 0 || r.DropW <= 0 || r.DropH <= 0 {
		return
	}
	// The route's own sheet, read from the world: the same lamps, the same rows
	// and the same pairs the hulls are given. A sheet built from the rectangles
	// alone ranks every lamp alike and draws pairs the route never works.
	var lanes [][2][2]numeric.Fixed
	if sess != nil {
		lanes = sess.RouteNumberedLanes(
			orders.RouteRect{X: r.LoadX, Z: r.LoadZ, W: r.LoadW, H: r.LoadH},
			orders.RouteRect{X: r.DropX, Z: r.DropZ, W: r.DropW, H: r.DropH})
	} else {
		lanes = session.NumberedLanes(
			orders.RouteRect{X: r.LoadX, Z: r.LoadZ, W: r.LoadW, H: r.LoadH},
			orders.RouteRect{X: r.DropX, Z: r.DropZ, W: r.DropW, H: r.DropH})
	}
	onLand := cl.GUIColor(hud.GhostColorLegal)
	var overWater uint8
	if overWater = cl.GUIColor(hud.GhostColorIllegal); overWater == onLand {
		overWater = routeInk(cl, cur, r, true)
	}
	// With "+lru" on, the whole sheet is drawn: the lamps are the sheet the
	// boxes were drawn to carry, and they are there the moment both rectangles
	// exist -- a lane is not waiting for a hull to be given it, and a route whose
	// carriers have not arrived yet still shows the lines it will work. Without
	// "+lru" only the lane of a selected hull is drawn [selectedLane].
	for i, lane := range lanes {
		if !showAll && i != hot {
			continue
		}
		weight := int32(1)
		if i == hot {
			weight = 2
		}
		color := onLand
		if i < len(dry) && !dry[i] {
			color = overWater
		}
		if i == hot {
			color = routeHotInk(cl, color)
		}
		a := dragPoint{int32(lane[0][0].Floor()), int32(lane[0][1].Floor())}
		z := dragPoint{int32(lane[1][0].Floor()), int32(lane[1][1].Floor())}
		routeLineWeight(cl, a, z, color, weight)
	}
}

// routeHotInk is the ink a selected hull's own lane is drawn in: the palette's
// selected-marker colour, so a highlighted lane is never the colour of a quiet
// one.
func routeHotInk(cl *client.Client, quiet uint8) uint8 {
	if cl == nil {
		return quiet
	}
	return cl.GUIColor(hud.MarkerOuterSelected)
}

// selectedLane answers which lane of this route the player has selected a hull
// on, or -1. A selection of several hulls lights the first lane it finds on this
// route and no more: the sheet is read, not edited.
func selectedLane(sess *session.Session, cur *frame.Frame, id uint32) int {
	if sess == nil || cur == nil || id == 0 {
		return -1
	}
	for _, h := range cur.Selection.Handles {
		if rid, lane, ok := sess.RouteLaneOf(pool.Handle(h)); ok && rid == id && lane >= 0 {
			return lane
		}
	}
	return -1
}

// routeLaneDry asks the session which of the sheet's six lanes run on ground a
// wheel can take. The painter has no session of its own, so the caller that does
// hands this in.
func routeLaneDry(sess *session.Session, r frame.TransportRouteView) []bool {
	if sess == nil {
		return nil
	}
	return sess.NumberedLaneDry(
		orders.RouteRect{X: r.LoadX, Z: r.LoadZ, W: r.LoadW, H: r.LoadH},
		orders.RouteRect{X: r.DropX, Z: r.DropZ, W: r.DropW, H: r.DropH})
}

// drawTransportRoutesVisible paints the pair each line holds: an end the
// player has taken off the ground is left out, and an end drawn a moment ago is
// already on screen, before the command that publishes or moves it has landed.
// The line is the picture; a route with no line (an ally's, or one past the
// list's five) falls back to its published geometry.
//
// The shared painter stays a free function so the preview film, which has no
// battle session, draws every box it is given.
func (b *battleSession) drawTransportRoutesVisible(cl *client.Client, cur *frame.Frame) {
	if b == nil || cl == nil || cur == nil {
		return
	}
	owner := uint8(0)
	if b.sess != nil {
		owner = b.sess.LocalOwner
	}
	// One pair per line, however many hulls stand on it: three carriers on one
	// line are three routes over the same ground and one picture.
	var shown [routePanelRows]bool
	for _, v := range cur.Routes {
		line := b.routeRowForID(v.ID)
		if line == nil {
			drawRouteRect(cl, cur, v, true)
			drawRouteRect(cl, cur, v, false)
			continue
		}
		if row := rowIndexOf(b, line); row >= 0 && shown[row] {
			continue
		} else if row >= 0 {
			shown[row] = true
		}
		if !line.eraseLoad {
			if line.hasLoad {
				v.LoadX, v.LoadZ, v.LoadW, v.LoadH = line.load[0], line.load[1], line.load[2], line.load[3]
			}
			drawRouteRect(cl, cur, v, true)
		}
		if !line.eraseDrop {
			if line.hasDrop {
				v.DropX, v.DropZ, v.DropW, v.DropH = line.drop[0], line.drop[1], line.drop[2], line.drop[3]
			}
			drawRouteRect(cl, cur, v, false)
		}
		// The sheet's lanes are a look at the sheet, off until "+lru" asks for
		// them. They are painted from the ends this pass just drew, so a line
		// whose end is still being dragged shows its lanes where the box is.
		hot := selectedLane(b.sess, cur, v.ID)
		if b.routeLanes || hot >= 0 {
			drawNumberedLanes(cl, cur, b.sess, v, routeLaneDry(b.sess, v), hot, b.routeLanes)
		}
	}
	// Pairs still in the list and not yet published: they are on screen from
	// the moment their own drag ends, so the player sees the first end at once
	// and never has to draw a second one to find out where the first went.
	for i := range b.routeRows {
		line := &b.routeRows[i]
		if line.nids > 0 {
			continue
		}
		if line.hasLoad && !line.eraseLoad {
			drawRouteRect(cl, cur, frame.TransportRouteView{
				Owner: owner,
				LoadX: line.load[0], LoadZ: line.load[1], LoadW: line.load[2], LoadH: line.load[3],
			}, true)
		}
		if line.hasDrop && !line.eraseDrop {
			drawRouteRect(cl, cur, frame.TransportRouteView{
				Owner: owner,
				DropX: line.drop[0], DropZ: line.drop[1], DropW: line.drop[2], DropH: line.drop[3],
			}, false)
		}
	}
}

// routeRowForID finds the list line one published route belongs to.
func (b *battleSession) routeRowForID(id uint32) *routePanelRow {
	if b == nil || id == 0 {
		return nil
	}
	for i := range b.routeRows {
		line := &b.routeRows[i]
		for j := 0; j < line.nids; j++ {
			if line.ids[j] == id {
				return line
			}
		}
	}
	return nil
}

// drawRouteRect draws one rectangle: the side's deck plate, a lamp run on the
// edges and the owner's crest in the middle, so the box reads as prepared
// ground instead of an outline. The interior stays visible because the units on
// it are what the player is watching. A mount without the deck art falls back to
// the plain four-pixel rim.
func drawRouteRect(cl *client.Client, cur *frame.Frame, r frame.TransportRouteView, load bool) {
	if drawRouteSkin(cl, cur, r, load) {
		return
	}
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

// routeProjectSurface is routeProjectGround with the ground lifted to the sea
// surface wherever it lies under water. A sea box's lamps are berth marks on the
// water, not stains on the sea bed, so anything drawn as a point on the box has
// to float; only the deck itself is a dry-ground mark.
func routeProjectSurface(cl *client.Client, p dragPoint) hud.QueuePoint {
	pt, _ := routeProjectSurfaceDepth(cl, p)
	return pt
}

// routeProjectSurfaceDepth is routeProjectSurface that also reports the water
// over the point, so a caller can treat a floating mark differently under the
// surface without projecting twice.
func routeProjectSurfaceDepth(cl *client.Client, p dragPoint) (hud.QueuePoint, numeric.Fixed) {
	pos := dragGroundPosition(cl, p)
	depth := cl.WaterDepthAt(pos.X, pos.Z)
	if depth > 0 {
		pos.Y += depth
	}
	return routeProject(cl, pos), depth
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

// seedTransportPreference puts a freshly composed battle on the branch the
// player chose in the settings, before its first tick. The switch goes through
// the command stream rather than straight into the session field because the
// branch is simulation state covered by the unit checksum
// [DESIGN_TRANSPORT_ROUTES §10-§11]: a recording stores the command and playback
// applies it on the same tick, where a field written at entry would leave
// playback on the retail branch and diverge from the moment the first route
// moves a piece.
//
// The command binds to the next authoritative boundary, so the battle runs its
// first tick on the retail branch; nothing is on the ground to move before then.
//
// A restored battle keeps the branch its save recorded, and an online room has
// no agreed owner for this choice yet, so both keep whatever they composed with.
func (b *battleSession) seedTransportPreference(options settings.TransportOptions) {
	if b == nil || b.sess == nil || b.playback != nil || b.onlineBattle() {
		return
	}
	if b.sess.TransportLegFromSave() {
		return
	}
	want := uint8(session.TransportLegRetail)
	if options.Direct() {
		want = session.TransportLegFast
	}
	if b.sess.TransportLeg() == want {
		return
	}
	b.submitTransportMode(options.Direct())
}

// The hold that takes a box off the ground: 600 ms at the simulation's 30 ticks
// per second, and a pointer that may drift six pixels before the press stops
// being a hold.
const (
	routeHoldTicks = 18
	routeHoldSlop  = 6
)

// routeHold is the press-and-hold erase in flight.
type routeHold struct {
	active bool
	// fired records that this press already erased its box, so the release does
	// not also send the retail right-click order.
	fired bool
	// row is the list line the press landed on, end which of its two boxes.
	row  int
	end  int
	id   uint32
	x, y int32
	tick uint32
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
			ring.PostSilent(i18n.T("That route belongs to an ally"), 0, b.currentTick())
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
		ring.PostSilent(i18n.T("Transport route joined"), 0, b.currentTick())
	}
	return true
}

// removeRouteByID deletes one published route and, with it, the carrier working
// it.
func (b *battleSession) removeRouteByID(id uint32) {
	if b == nil || b.sess == nil || id == 0 {
		return
	}
	if err := b.enqueueHumanCommand(session.HumanCommand{
		Kind:           session.HumanTransportRoute,
		TransportRoute: session.HumanTransportRouteCommand{Op: session.TransportRouteRemove, Route: id},
	}); err != nil {
		if ring := b.messageRing(); ring != nil {
			ring.PostSilent(err.Error(), 0, b.currentTick())
		}
	}
}

// rowBoxAt reports the list line and end whose drawn box covers a world
// position. A box on screen is its own right-press target from the moment its
// drag ends, so it comes off the ground the same way a finished route does.
func (b *battleSession) rowBoxAt(x, z numeric.Fixed) (int, int, bool) {
	if b == nil {
		return -1, -1, false
	}
	for i := range b.routeRows {
		line := &b.routeRows[i]
		if line.hasLoad && !line.eraseLoad && routeRectHolds(line.load, x, z) {
			return i, routeBoxLoad, true
		}
		if line.hasDrop && !line.eraseDrop && routeRectHolds(line.drop, x, z) {
			return i, routeBoxDrop, true
		}
	}
	return -1, -1, false
}

// routeRectHolds is the inclusive hit test for one stored rectangle.
func routeRectHolds(r [4]numeric.Fixed, x, z numeric.Fixed) bool {
	if r[2] <= 0 || r[3] <= 0 {
		return false
	}
	return x >= r[0] && x <= r[0]+r[2] && z >= r[1] && z <= r[1]+r[3]
}

// eraseRowEnd takes one end of one line off the ground. The routes on the pair
// keep running on the end that is left: a box is only a picture of where the
// hull works, and drawing one side wrong is no reason to give up the line. Both
// ends gone is the pair gone, and that is when the routes themselves go.
func (b *battleSession) eraseRowEnd(row, end int) {
	if b == nil || row < 0 || row >= len(b.routeRows) {
		return
	}
	line := &b.routeRows[row]
	if end == routeBoxLoad {
		if !line.hasLoad {
			return
		}
		line.eraseLoad = true
		line.hasLoad = false
	} else {
		if !line.hasDrop {
			return
		}
		line.eraseDrop = true
		line.hasDrop = false
	}
	if line.eraseLoad && line.eraseDrop {
		b.deleteRouteRow(row)
		return
	}
	if b.routeArmed && b.routeArmedRow == row {
		b.clearRouteArm()
	}
	if ring := b.messageRing(); ring != nil {
		ring.PostSilent(i18n.T("Transport box erased"), 0, b.currentTick())
	}
}

// routeClickFallback replays the idle-viewport right click for a press that a
// box or a line had taken and then handed back. It mirrors the contextual-order
// branch of the ordinary right click: Type 1 orders the selection to the cell,
// the other interface type drops the selection, and an armed latch, build
// product, placement or cheat ghost keeps the click it already owns.
func (b *battleSession) routeClickFallback(x, y int32, modifiers input.Modifiers) {
	if b.classifyPointer(x, y) != battlePointerViewport {
		return
	}
	state := &b.battleState().Input
	if state.Latch != input.LatchNormal || state.BuildDef != "" || b.battleState().PlacementArmed() || b.cheatPlacementArmed() {
		return
	}
	if b.interfaceTypeRightClick() {
		if b.hasSelection() {
			b.orderSelected(1, x, y, modifiers.Shift)
		}
		return
	}
	if b.hasSelection() {
		_ = b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionClear})
	}
}

// serviceTransportRouteHold owns the right button while it is held over a box.
// A press that lands on a box or a route takes the press away from the idle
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
			fired := hold.fired
			hold.active = false
			if !fired {
				// The press was already taken off the idle path, so a right-drag
				// that started on a box still owes the order it would have sent;
				// it lands under the pointer because that is where the drag end
				// would have been.
				b.routeClickFallback(int32(mouse.X), int32(mouse.Y), modifiers)
			}
			return false
		}
		if !mouse.Held(input.MouseButtonRight) {
			short := !hold.fired
			px, py := hold.x, hold.y
			hold.active = false
			if short {
				// A press that never became an erase hands the whole click back,
				// in both interface types and with or without a selection, from
				// the cell it was pressed on.
				b.routeClickFallback(px, py, modifiers)
			}
			return true
		}
		if !hold.fired {
			if tick := b.currentTick(); tick >= hold.tick+routeHoldTicks {
				hold.fired = true
				b.eraseRowEnd(hold.row, hold.end)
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
	// A box this list owns answers first, drawn or published: the same long
	// press takes either one off the ground.
	if row, end, ok := b.rowBoxAt(wx, wz); ok {
		*hold = routeHold{active: true, row: row, end: end, x: mx, y: my, tick: b.currentTick()}
		return true
	}
	v, load, hit := b.transportRouteAt(f, wx, wz)
	if !hit {
		return false
	}
	row := -1
	if line := b.routeRowForID(v.ID); line != nil {
		row = rowIndexOf(b, line)
	}
	if row < 0 {
		// An ally's route, or one this list has not adopted: nothing to erase in
		// the list, so the press stays with the ordinary right click.
		return false
	}
	end := routeBoxDrop
	if load {
		end = routeBoxLoad
	}
	*hold = routeHold{active: true, row: row, end: end, id: v.ID, x: mx, y: my, tick: b.currentTick()}
	return true
}
