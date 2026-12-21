package main

// The shared transport zone layer. A zone is one load rectangle plus one drop
// rectangle published on the command stream (session kind 51, command schema
// version 5). It is not client state: the session owns it, every ally sees it,
// it survives a reload because it rides the command stream, and deleting it
// stops the Transport_Loop records that were running on exactly that pair of
// rectangles.
//
// The client's share is the picture (outline plus a stipple fill, the closest
// thing the indexed framebuffer has to a translucent tile), the four ways a
// carrier joins a zone, and press-and-hold-to-delete.

import (
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/hud"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

const (
	// transportZoneHoldTicks is the press-and-hold that deletes a zone: 600 ms
	// at the simulation's 30 ticks per second.
	transportZoneHoldTicks = 18
	// transportZoneHoldSlop is how far the pointer may travel while held
	// before the gesture stops being a hold.
	transportZoneHoldSlop = 6
	// transportZoneTileStep is the world distance between stipple dots: two
	// cells, which reads as one tile at operational zoom.
	transportZoneTileStep = 32
	// transportZoneTileDots bounds one frame's stipple across every zone, so a
	// route drawn over half the map cannot fill the draw list.
	transportZoneTileDots = 2400
	// transportZoneDotPixels is the side of one stipple dot. Square dots read
	// as a tile seam rather than as noise.
	transportZoneDotPixels = 3
)

// transportZoneHold is the press-and-hold delete in flight. It is presentation
// state only: the delete itself is a command, and a dropped frame simply means
// the hold has not reached its threshold yet.
type transportZoneHold struct {
	active bool
	// fired records that this press already deleted its zone, so the release
	// does not also send the retail right-click order.
	fired bool
	owner uint8
	id    uint32
	x, y  int32
	tick  uint32
}

// zoneRect returns one rectangle of a zone, in world units.
func zoneRect(zone frame.TransportZone, load bool) (x, z numeric.Fixed, w, h numeric.Fixed) {
	if load {
		return zone.LoadX, zone.LoadZ, zone.LoadW, zone.LoadH
	}
	return zone.DropX, zone.DropZ, zone.DropW, zone.DropH
}

// zoneHolds reports whether a world position falls inside one rectangle.
func zoneHolds(zone frame.TransportZone, load bool, x, at numeric.Fixed) bool {
	rx, rz, rw, rh := zoneRect(zone, load)
	return x >= rx && x <= rx+rw && at >= rz && at <= rz+rh
}

// transportZoneAt finds the zone under a world position. A position can only be
// inside one zone's own rectangle at a time, but the load and drop rectangles of
// different routes may overlap; the seat's own zones win, then publication
// order.
func (b *battleSession) transportZoneAt(f *frame.Frame, x, at numeric.Fixed) (frame.TransportZone, bool, bool) {
	if b == nil || b.sess == nil || f == nil {
		return frame.TransportZone{}, false, false
	}
	viewer := b.sess.LocalOwner
	for pass := 0; pass < 2; pass++ {
		for _, z := range f.Zones {
			if !b.sess.InkVisibleTo(z.Owner, viewer) {
				continue
			}
			if (z.Owner == viewer) != (pass == 0) {
				continue
			}
			if zoneHolds(z, true, x, at) {
				return z, true, true
			}
			if zoneHolds(z, false, x, at) {
				return z, false, true
			}
		}
	}
	return frame.TransportZone{}, false, false
}

// zoneRectFromDrag turns a gesture's two corners into vertex plus size, the
// same normalization the session applies to the order's corners.
func zoneRectFromDrag(a, z dragPoint) [4]numeric.Fixed {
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

// publishTransportZone adds the zone a fresh gesture just drew, unless the seat
// already published exactly this pair of rectangles. Re-arming Load on an area
// that is already running must not stack a second identical route.
func (b *battleSession) publishTransportZone(cl *client.Client, load, drop [4]numeric.Fixed) {
	if b == nil || b.sess == nil {
		return
	}
	if f, ok := b.presentedSnapshot(cl); ok && f != nil {
		viewer := b.sess.LocalOwner
		for _, z := range f.Zones {
			if z.Owner != viewer {
				continue
			}
			if z.LoadX == load[0] && z.LoadZ == load[1] && z.LoadW == load[2] && z.LoadH == load[3] &&
				z.DropX == drop[0] && z.DropZ == drop[1] && z.DropW == drop[2] && z.DropH == drop[3] {
				return
			}
		}
	}
	_ = b.enqueueHumanCommand(session.HumanCommand{Kind: session.HumanTransportZone,
		TransportZone: session.HumanTransportZoneCommand{Op: session.TransportZoneAdd, Load: load, Drop: drop}})
}

// removeTransportZone deletes a zone and, with it, the loop records running on
// that pair of rectangles: the session matches them by the same eight words.
func (b *battleSession) removeTransportZone(hold transportZoneHold) {
	if b == nil || b.sess == nil {
		return
	}
	if err := b.enqueueHumanCommand(session.HumanCommand{Kind: session.HumanTransportZone,
		TransportZone: session.HumanTransportZoneCommand{Op: session.TransportZoneRemove, Owner: hold.owner, ID: hold.id}}); err != nil {
		if ring := b.messageRing(); ring != nil {
			ring.PostSilent(err.Error(), 0, b.currentTick())
		}
		return
	}
	if ring := b.messageRing(); ring != nil {
		ring.PostSilent("Transport zone deleted", 0, b.currentTick())
	}
}

// submitTransportZoneLoop points the selected carriers at an existing zone.
// The four corner targets are built from the zone's own rectangles, so the
// record the session stores names exactly the area the delete will match.
func (b *battleSession) submitTransportZoneLoop(cl *client.Client, z frame.TransportZone, queued bool) error {
	if cl == nil {
		return nil
	}
	handles := b.selectedHandlesInSlotOrder()
	if len(handles) == 0 {
		return nil
	}
	code := int(orders.Lookup("Transport_Loop"))
	if code == 0 {
		return nil
	}
	at := func(x, at numeric.Fixed) orders.ResolvePos {
		return orders.ResolvePos{X: x, Y: cl.GroundHeightAt(x, at), Z: at}
	}
	targets := []session.HumanOrderTarget{
		{Position: at(z.LoadX, z.LoadZ)},
		{Position: at(z.LoadX+z.LoadW, z.LoadZ+z.LoadH)},
		{Position: at(z.DropX, z.DropZ)},
		{Position: at(z.DropX+z.DropW, z.DropZ+z.DropH)},
	}
	return b.DispatchOrderCommand(session.HumanOrderCommand{Handles: handles, Code: code, Targets: targets, Queued: queued})
}

// joinTransportZoneAt is the click-sized entry into a standing route: the
// pointer is inside a load or drop rectangle, and the selection joins the
// traffic already running there. It reports whether it claimed the click.
func (b *battleSession) joinTransportZoneAt(cl *client.Client, x, y int32, queued bool) bool {
	if b == nil || b.sess == nil || cl == nil {
		return false
	}
	// Same switch as dispatchTransportLoop: a route that cannot be drawn
	// cannot be joined either. Answer true so the click does not fall through
	// into a hand-issued load on whatever stood under the pointer.
	if b.shell != nil && !b.shell.transport.Routes() {
		if ring := b.messageRing(); ring != nil {
			ring.PostSilent("Transport routes are off", 0, b.currentTick())
		}
		return true
	}
	if len(b.selectedHandlesInSlotOrder()) == 0 {
		return false
	}
	f, ok := b.presentedSnapshot(cl)
	if !ok || f == nil {
		return false
	}
	wx, _, wz := b.cursorWorld(x, y)
	z, _, hit := b.transportZoneAt(f, wx, wz)
	if !hit {
		return false
	}
	if err := b.submitTransportZoneLoop(cl, z, queued); err != nil {
		if ring := b.messageRing(); ring != nil {
			ring.PostSilent(err.Error(), 0, b.currentTick())
		}
		return false
	}
	if ring := b.messageRing(); ring != nil {
		ring.PostSilent("Transport zone joined", 0, b.currentTick())
	}
	return true
}

// serviceTransportZoneHold owns the right button while it is held over a zone.
// A press that lands on a zone takes the press away from the idle contextual
// order; a release before the threshold hands it back, so a short right click
// still moves the selection. Nothing here retires on its own: the hold is
// serviced every host sample until it fires or the pointer leaves.
func (b *battleSession) serviceTransportZoneHold(cl *client.Client, mouse input.MouseState, modifiers input.Modifiers, f *frame.Frame) bool {
	if b == nil {
		return false
	}
	hold := &b.zoneHold
	if hold.active {
		dx := int32(mouse.X) - hold.x
		dy := int32(mouse.Y) - hold.y
		if dx*dx+dy*dy > transportZoneHoldSlop*transportZoneHoldSlop {
			hold.active = false
			return false
		}
		if !mouse.Held(input.MouseButtonRight) {
			short := !hold.fired
			hold.active = false
			// The press was the retail contextual order until the hold owned
			// it; a press that never reached the threshold still is one.
			if short && b.interfaceTypeRightClick() && b.hasSelection() {
				b.orderSelected(1, int32(mouse.X), int32(mouse.Y), modifiers.Shift)
			}
			return true
		}
		if !hold.fired {
			if tick := b.currentTick(); tick >= hold.tick+transportZoneHoldTicks {
				hold.fired = true
				b.removeTransportZone(*hold)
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
	if _, _, hit := b.transportZoneAt(f, wx, wz); !hit {
		return false
	}
	z, _, _ := b.transportZoneAt(f, wx, wz)
	*hold = transportZoneHold{active: true, owner: z.Owner, id: z.ID, x: mx, y: my, tick: b.currentTick()}
	return true
}

// drawTransportZones paints every published zone on the terrain: an outline per
// rectangle plus one arrow per side. The stipple fill is gone — the dots covered
// the units standing in the box, which is exactly what the player needs to see —
// and the arrows now carry the whole meaning of the box.
func (b *battleSession) drawTransportZones(cl *client.Client, cur *frame.Frame) {
	if cl == nil || cur == nil || b.cam == nil || b.sess == nil || len(cur.Zones) == 0 {
		return
	}
	viewer := b.sess.LocalOwner
	for _, z := range cur.Zones {
		if !b.sess.InkVisibleTo(z.Owner, viewer) {
			continue
		}
		b.drawTransportZoneRect(cl, cur, z, true)
		b.drawTransportZoneRect(cl, cur, z, false)
	}
}

// transportZoneInk is the colour one rectangle is drawn in: the colour the
// owner picked in the lobby, so an ally's area and an enemy's are told apart at
// a glance and the player recognises his own without a legend.
//
// The colour is NOT the slot number. A slot and a lobby colour are the same
// number only until somebody picks a colour different from his row, which the
// skirmish screen allows; the frame's player rows carry the picked value
// (frame.PlayerRow.Logo) and that is what the units themselves wear. Resolving
// the slot index instead drew every zone in the art of colour #<slot>, so a
// player on slot 2 who picked red got the third logo's colour and the box
// disagreed with the units standing in it.
//
// A slot with no player record, or a client with no logo art, falls back to the
// stock ghost colour the layer shipped with.
func (b *battleSession) transportZoneInk(cl *client.Client, cur *frame.Frame, z frame.TransportZone, load bool) uint8 {
	if cl != nil {
		if cur != nil && int(z.Owner) < len(cur.Players) {
			if row := cur.Players[z.Owner]; row.Present {
				if color, ok := cl.PlayerTeamColour(row.Logo); ok {
					return color
				}
			}
		}
		// No row: the slot number is the last thing left to try, and it is
		// right in every lobby where nobody changed his colour.
		if color, ok := cl.PlayerTeamColour(z.Owner); ok {
			return color
		}
	}
	if load {
		return cl.GUIColor(hud.GhostColorLegal)
	}
	return cl.GUIColor(hud.GhostColorClearance)
}

// transportZoneArrowWing is the half-span of an arrow head in world units, and
// transportZoneArrowInset lifts a head off the rim so the outline stays
// readable underneath it. One cell is 16 world units, so a head is smaller than
// the tile spacing it sits between.
const (
	transportZoneArrowWing  = int32(11)
	transportZoneArrowInset = int32(6)
	// transportZoneArrowRod caps the shaft so a large box does not grow an
	// arrow long enough to be read as an edge of its own.
	transportZoneArrowRod = int32(44)
	// transportZoneArrowHalf is the arrow's half thickness in pixels: two is
	// one step heavier than the rim, which is what makes a head read over the
	// terrain and the units standing on it.
	transportZoneArrowHalf = int32(2)
)

// drawTransportArrow paints one head: an optional rod from sx,sz along dir, and
// the two wings at its tip. direction is a unit step (one of the four axes).
func (b *battleSession) drawTransportArrow(cl *client.Client, sx, sz, dirX, dirZ, length int32, color uint8) {
	ex, ez := sx+dirX*length, sz+dirZ*length
	if length > 0 {
		b.dragLineWeight(cl, dragPoint{sx, sz}, dragPoint{ex, ez}, color, transportZoneArrowHalf)
	}
	w := transportZoneArrowWing
	b.dragLineWeight(cl, dragPoint{ex - dirX*w + dirZ*w/2, ez - dirZ*w - dirX*w/2}, dragPoint{ex, ez}, color, transportZoneArrowHalf)
	b.dragLineWeight(cl, dragPoint{ex - dirX*w - dirZ*w/2, ez - dirZ*w + dirX*w/2}, dragPoint{ex, ez}, color, transportZoneArrowHalf)
}

// drawTransportZoneArrows marks what the rectangle does with four arrows, one
// per side, each with a shaft: inward for a load box (units go in), outward for
// a drop box (units come out). Four heads instead of a scatter — a fan of small
// heads read as noise on a busy box, and the direction is the only thing the
// player has to recognise.
func (b *battleSession) drawTransportZoneArrows(cl *client.Client, load bool, x0, z0, x1, z1 int32, color uint8) {
	w, h := x1-x0, z1-z0
	// A quarter of the short side, capped: a head long enough to read on a big
	// box and short enough to stay inside a narrow one.
	rod := w
	if h < rod {
		rod = h
	}
	rod /= 4
	if rod > transportZoneArrowRod {
		rod = transportZoneArrowRod
	}
	if rod < transportZoneArrowWing+4 {
		rod = transportZoneArrowWing + 4
	}
	midX, midZ := (x0+x1)/2, (z0+z1)/2
	if load {
		// Tipped at the centre: the box takes units in.
		b.drawTransportArrow(cl, midX, z0, 0, 1, rod, color)
		b.drawTransportArrow(cl, midX, z1, 0, -1, rod, color)
		b.drawTransportArrow(cl, x0, midZ, 1, 0, rod, color)
		b.drawTransportArrow(cl, x1, midZ, -1, 0, rod, color)
		return
	}
	// Tipped just past the rim: the box puts units out.
	const inset = transportZoneArrowInset
	b.drawTransportArrow(cl, midX, z0-inset+rod, 0, -1, rod, color)
	b.drawTransportArrow(cl, midX, z1+inset-rod, 0, 1, rod, color)
	b.drawTransportArrow(cl, x0-inset+rod, midZ, -1, 0, rod, color)
	b.drawTransportArrow(cl, x1+inset-rod, midZ, 1, 0, rod, color)
}

// drawTransportZoneRect draws one rectangle of one zone: the rim and its four
// arrows, nothing inside.
func (b *battleSession) drawTransportZoneRect(cl *client.Client, cur *frame.Frame, z frame.TransportZone, load bool) {
	x, at, w, h := zoneRect(z, load)
	if w <= 0 || h <= 0 {
		return
	}
	x0, z0 := int32(x.Floor()), int32(at.Floor())
	x1, z1 := int32((x + w).Floor()), int32((at + h).Floor())
	if x1 <= x0 || z1 <= z0 {
		return
	}
	color := b.transportZoneInk(cl, cur, z, load)
	b.dragBox(cl, dragPoint{x0, z0}, dragPoint{x1, z1}, color)
	b.drawTransportZoneArrows(cl, load, x0, z0, x1, z1, color)
}
