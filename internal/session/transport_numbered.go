package session

// The numbered lane sheet, and the one cycle a flying carrier works on every
// route. The sheet is the crossing's own rule for which berth of one box answers
// which berth of the other, and every route reads it: a battle and a preview
// differ only in who drew the boxes. The lamp count follows the box, so the sheet
// is written as "these six pairs first, then every lamp still unpaired faces its
// mirror" rather than as six fixed lamps.

import (
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// The lamp inset the sheet works with is the box's own lamp inset, declared with
// the berth geometry in transport_fast.go, so a lamp named here and a lamp drawn
// on the plate are one point.

// FrameLamps is the lamps of one box in ring order, walked clockwise from the
// top-left corner: the box's own lamp run, the same lamps the plate paints, so
// a lamp the sheet names and a lamp on screen are one point. A box whose run
// gives fewer than six has fewer lamps to number, and the sheet's pairs that
// name one of the missing lamps are simply not cut.
func FrameLamps(box orders.RouteRect) [][2]numeric.Fixed {
	var ring [][2]numeric.Fixed
	for k, side := range [...]int{routeSideZMin, routeSideXMax, routeSideZMax, routeSideXMin} {
		spots := routeSideLampSpots(box, side)
		if k >= 2 {
			// the bottom and the left are walked against their own run so the ring
			// keeps going the same way round the box
			for i := len(spots) - 1; i >= 0; i-- {
				ring = append(ring, spots[i])
			}
			continue
		}
		ring = append(ring, spots...)
	}
	out := make([][2]numeric.Fixed, 0, len(ring))
	for _, p := range ring {
		if n := len(out); n > 0 && out[n-1][0] == p[0] && out[n-1][1] == p[1] {
			continue // the corner the next edge starts from
		}
		out = append(out, p)
	}
	for len(out) > 1 && out[0][0] == out[len(out)-1][0] && out[0][1] == out[len(out)-1][1] {
		out = out[:len(out)-1] // the closing lamp is the first one again
	}
	return out
}

// routeNumberedPairs is the sheet: LRU 0 to 5, each a (left lamp, right lamp)
// pair.
//
//	LRU 0 = (1, 0)   LRU 1 = (2, 5)   LRU 2 = (3, 4)
//	LRU 3 = (4, 3)   LRU 4 = (0, 1)   LRU 5 = (5, 2)
var routeNumberedPairs = [6][2]int{{1, 0}, {2, 5}, {3, 4}, {4, 3}, {0, 1}, {5, 2}}

// NumberedLanes is the lanes of a box pair, each as (load point, unload point).
// The box with the smaller X is the left one, whatever order the two boxes were
// published in: the sheet is written left box against right box.
//
// The six pairs of routeNumberedPairs are the whole sheet for a six-lamp box, and
// they are the first six lanes of a bigger one: a box that carries eight or ten
// lamps has its remaining lamps paired the same way the six are, each lamp facing
// the lamp of the other box it looks at. So the sheet is exhaustive whatever the
// boxes' size -- no lamp is left without a lane, and no lamp is used twice.
func NumberedLanes(load, drop orders.RouteRect) [][2][2]numeric.Fixed {
	var out [][2][2]numeric.Fixed
	left, right := load, drop
	swapped := false
	if drop.X*2+drop.W < load.X*2+load.W ||
		(drop.X*2+drop.W == load.X*2+load.W && drop.Z*2+drop.H < load.Z*2+load.H) {
		left, right = drop, load
		swapped = true
	}
	lLamps := FrameLamps(left)
	rLamps := FrameLamps(right)
	if len(lLamps) == 0 || len(rLamps) == 0 {
		return nil
	}
	usedL := make([]bool, len(lLamps))
	usedR := make([]bool, len(rLamps))
	cut := func(li, ri int) {
		usedL[li], usedR[ri] = true, true
		rl := rLamps[ri]
		if !swapped {
			out = append(out, [2][2]numeric.Fixed{lLamps[li], rl})
			return
		}
		// The route's own load end is the right box here, so the sheet's right
		// lamp is this lane's load stop.
		out = append(out, [2][2]numeric.Fixed{rl, lLamps[li]})
	}
	for _, p := range routeNumberedPairs {
		if p[0] >= len(lLamps) || p[1] >= len(rLamps) {
			continue
		}
		if usedL[p[0]] || usedR[p[1]] {
			continue
		}
		cut(p[0], p[1])
	}
	for li := range lLamps {
		if usedL[li] {
			continue
		}
		if ri := routeLampFacing(left, right, lLamps[li], rLamps, usedR); ri >= 0 {
			cut(li, ri)
		}
	}
	return out
}

// routeLampFacing is the lamp of the other box that one lamp looks at: the lamp
// reflected across the line between the two boxes, taking the nearest lamp of the
// other box that no lane has taken yet. Boxes side by side mirror across a
// vertical line and boxes one above the other across a horizontal one.
func routeLampFacing(left, right orders.RouteRect, p [2]numeric.Fixed, lamps [][2]numeric.Fixed, used []bool) int {
	lcx, lcz := int64(left.X+left.W/2), int64(left.Z+left.H/2)
	rcx, rcz := int64(right.X+right.W/2), int64(right.Z+right.H/2)
	dx, dz := lcx-rcx, lcz-rcz
	if dx < 0 {
		dx = -dx
	}
	if dz < 0 {
		dz = -dz
	}
	tx, tz := int64(p[0]), int64(p[1])
	if dx >= dz {
		tx = (lcx+rcx)/2*2 - int64(p[0])
	} else {
		tz = (lcz+rcz)/2*2 - int64(p[1])
	}
	best, bestD := -1, int64(0)
	for i, q := range lamps {
		if used[i] {
			continue
		}
		ex, ez := int64(q[0])-tx, int64(q[1])-tz
		if d := ex*ex + ez*ez; best < 0 || d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

// routeNumberedLaneOf is which lane of the sheet one carrier works: the ships
// take 0,1,2 and the aircraft 3,4,5, each in the order the route lists them.
func (s *Session) routeNumberedLaneOf(r *orders.TransportRoute, u *units.Unit) int {
	if s == nil || s.Units == nil || r == nil || u == nil {
		return -1
	}
	var keels, airs, others []uint32
	for _, m := range r.Members {
		o := s.Units.Unit(m.Handle)
		if o == nil || o.Dying || o.Owner != r.Owner {
			continue
		}
		if o.Def != nil && o.Def.CanFly {
			airs = append(airs, uint32(m.Handle))
			continue
		}
		if needsWater, _ := routeCarrierClass(o); needsWater {
			keels = append(keels, uint32(m.Handle))
			continue
		}
		others = append(others, uint32(m.Handle))
	}
	// The lane is the carrier's place within its own class, wrapped at three: the
	// ships work 0,1,2 and the aircraft 3,4,5, so a class with six units puts two
	// on every lane instead of three of them pushing into the other half of the
	// sheet.
	h := uint32(u.Handle)
	if at := routeIndexIn(keels, h); at >= 0 {
		return at % 3
	}
	if at := routeIndexIn(airs, h); at >= 0 {
		return 3 + at%3
	}
	if at := routeIndexIn(others, h); at >= 0 {
		// Amphibians work the front row while it is not full: the ships hold the
		// front slots 0..2 in class order, so the slots they left are the front
		// ones an amphibian may take. With the front row taken it moves to the
		// middle row -- the lanes a bigger sheet has beyond the six-lane one, and
		// skipped when the sheet has none -- and only then to the back row the
		// aircraft work.
		if front := 3; len(keels) < front {
			return len(keels) + at%(front-len(keels))
		}
		if mid := len(NumberedLanes(r.Load, r.Drop)) - 6; mid > 0 {
			return 6 + at%mid
		}
		return 3 + at%3
	}
	return -1
}

// routeIndexIn is where a handle sits in one class list, or -1.
func routeIndexIn(list []uint32, h uint32) int {
	for i, v := range list {
		if v == h {
			return i
		}
	}
	return -1
}

// routeNumberedBerth is the berth of one end for one carrier: its own lane's lamp
// on that end. It is the whole of this sheet's effect on the dispatcher -- the
// dispatcher then walks the carrier to that point and works it exactly as it
// works any other berth.
func (s *Session) routeNumberedBerth(r *orders.TransportRoute, u *units.Unit, box orders.RouteRect) (numeric.Fixed, numeric.Fixed, bool) {
	k := s.routeNumberedLaneOf(r, u)
	if k < 0 {
		return 0, 0, false
	}
	lanes := NumberedLanes(r.Load, r.Drop)
	if len(lanes) == 0 {
		// A box too small to carry lamps has no sheet: the caller falls back to
		// the edge plan.
		return 0, 0, false
	}
	if k >= len(lanes) {
		k %= len(lanes)
	}
	lane := lanes[k]
	if routeSameBoxes(box, r.Drop) && !routeSameBoxes(box, r.Load) {
		return lane[1][0], lane[1][1], true
	}
	return lane[0][0], lane[0][1], true
}

// routeAirMarkWorld is how close an aircraft has to be to the lamp of its own
// lane before it counts as standing on it. Three cells: the mover stops in the
// nearest cell it will stand in, and a lamp can sit a piece's width off the spot
// the hull settles on.
const routeAirMarkWorld = numeric.Fixed(int64(48) << 16)

// routeOnAirMark reports whether an aircraft stands on the lamp of one end of
// its own lane.
func (s *Session) routeOnAirMark(u *units.Unit, r *orders.TransportRoute, box orders.RouteRect) bool {
	if u == nil || r == nil {
		return false
	}
	x, z, ok := s.routeEdgeBerth(r, u, box, routeSlot{})
	if !ok {
		return false
	}
	dx := int64(u.X - x)
	dz := int64(u.Z - z)
	lim := int64(routeAirMarkWorld)
	return dx*dx+dz*dz <= lim*lim
}

// routeAirCargo is the piece an aircraft flies to: the nearest idle piece standing
// in the load box. The arm is not the net here. An aircraft waits on a lamp at
// the rim of the box, and the box is longer than any arm, so an arm-wide search
// finds nothing at all while a hundred pieces stand inside the very box the lane
// was drawn on.
func (s *Session) routeAirCargo(r *orders.TransportRoute, u *units.Unit) *units.Unit {
	if s == nil || s.Units == nil || r == nil || u == nil {
		return nil
	}
	// Outside the box first: a piece standing beside the load lamp, within the
	// arm plus the gather margin, is the nearest lift there is -- it is already
	// where the aircraft is, and asking it in would move it away from the arm.
	// The owner's order is exactly this precedence. Only then the box itself.
	if got := s.routeAirPick(r, u, false); got != nil {
		return got
	}
	return s.routeAirPick(r, u, true)
}

// routeAirPick is one pass of the aircraft's load search: inBox selects the
// pieces inside the load rectangle, and its complement the ones just outside it
// that are still within the carrier's own reach and still on the load side.
func (s *Session) routeAirPick(r *orders.TransportRoute, u *units.Unit, inBox bool) *units.Unit {
	var best *units.Unit
	var bestDist int64
	reach := int64(routeFetchRange(u) + routeGatherSlack)
	s.Units.ForEachPlayerSliceLive(int(r.Owner), func(c *units.Unit) {
		if c == nil || c == u || c.Dying || c.Owner != r.Owner {
			return
		}
		if c.Attachment.Carrier != 0 {
			return
		}
		// A transport is not cargo -- the same veto the load scan makes, for the
		// same reason: the hold serves the pieces the route was drawn for.
		if c.Def != nil && c.Def.CanLoad {
			return
		}
		if r.Load.Contains(c.X, c.Z) != inBox {
			return
		}
		if r.Drop.Near(c.X, c.Z, routeGatherSlack) {
			return
		}
		dx := int64(c.X) - int64(u.X)
		dz := int64(c.Z) - int64(u.Z)
		// Outside the box the arm decides, in both axes, exactly as the hull's
		// own load search does: a piece out of arm's length is not lifted however
		// idle it stands, it is walked in instead [routeAirJob].
		if !inBox {
			if dx < 0 {
				dx = -dx
			}
			if dz < 0 {
				dz = -dz
			}
			if dx > reach || dz > reach {
				return
			}
			// The rim, not the whole gather reach: a piece one ring outside the
			// box is beside the lamp and is lifted first, but a piece two dozen
			// cells out is one the gather walks in, not one the aircraft flies
			// to. Reaching that far let a fuselage pick up whatever idled near
			// the far end of the route and never touch the box it was drawn for.
			if !r.Load.Near(c.X, c.Z, routeGatherSlack) {
				return
			}
			if !routeIsCargoHere(r, c.X, c.Z) {
				return
			}
			dx = int64(c.X) - int64(u.X)
			dz = int64(c.Z) - int64(u.Z)
		}
		// The same gates the load executor applies, asked before the aircraft
		// flies: cantbetransported, canload, an empty hold and the size byte. The
		// hull's own scan has always asked them; the air pass did not, and a piece
		// the executor would refuse was flown to and then declined on every tick.
		if !orders.TransportCandidateFits(s.Units, u, c) {
			return
		}
		if !s.routeCargoIdle(c, r, u) {
			return
		}
		d2 := dx*dx + dz*dz
		if best == nil || routePickBetter(c, best, d2, bestDist) {
			best, bestDist = c, d2
		}
	})
	return best
}

// routeAirLift takes one named piece while the aircraft is over it. The lift is
// vertical: the caller has already refused every piece the aircraft is not above,
// so this is the commit itself, not a search.
func (s *Session) routeAirLift(u *units.Unit, r *orders.TransportRoute, c *units.Unit, tick uint32) bool {
	if u == nil || c == nil || r == nil || !routeHoldOpen(u) {
		return false
	}
	s.claimRouteCargo(c.Handle, r.ID)
	liftX, liftY, liftZ := c.X, c.Y, c.Z
	commit := sessionTransportCommit{s: s}
	if !commit.AttachCargo(u.Handle, c.Handle) {
		s.releaseRouteCargo(c.Handle)
		return false
	}
	s.routeTransportBurst(tick, routeTransportLoadBurstArt, liftX, liftY, liftZ)
	s.routeHoldClock(u, tick)
	s.noteRouteState(r.ID, frame.TransportRouteLoading)
	return true
}

// routeAirJob is one step of a flying carrier: the load lamp, then the piece,
// then the drop lamp. Neither end is skipped -- a lift happens over the piece and
// nowhere else, and a release happens over the aircraft's own drop stop and
// nowhere else. An aircraft carries one piece a trip, so the cycle is short:
// lamp, piece, lamp. This is the one path every route uses; only the lamps
// themselves differ between a battle and a preview.
func (s *Session) routeAirJob(u *units.Unit, r *orders.TransportRoute, tick uint32, slot routeSlot) bool {
	if u == nil || u.Def == nil || r == nil {
		return false
	}
	if len(u.Attachment.Cargo) > 0 {
		if !s.routeAtDrop(u, r) {
			s.routeHullTo(r, u, r.Drop, tick, slot)
			return false
		}
		if s.routeDropBatch(u, r, tick) {
			// Delivered: the next trip starts at the load lamp again.
			delete(s.routeAirRun, u.Handle)
			return true
		}
		s.noteRouteState(r.ID, frame.TransportRouteNoDrop)
		return false
	}
	// Empty and not on a run, so back to the load lamp first. Starting a pass
	// from wherever the aircraft was left is a lane with no load end. Once it has
	// set off from the lamp the run is the aircraft's own: it flies to the piece,
	// and only the piece it is over leaves the ground.
	if !s.routeAirRun[u.Handle] {
		if !s.routeOnAirMark(u, r, r.Load) {
			s.routeHullTo(r, u, r.Load, tick, slot)
			return false
		}
		if s.routeAirRun == nil {
			s.routeAirRun = make(map[pool.Handle]bool, 4)
		}
		s.routeAirRun[u.Handle] = true
	}
	c := s.routeAirCargo(r, u)
	if c == nil {
		// Nothing to lift and nothing beside the arm: wave the idle pieces in,
		// the same call a hull makes from its berth. The mark is near the
		// aircraft, not on it -- a piece walked onto the spot an aircraft holds
		// has nothing under it to be lifted from.
		s.routeGather(u, r, tick)
		s.noteRouteState(r.ID, frame.TransportRouteNoCargo)
		return false
	}
	dx := int64(c.X) - int64(u.X)
	dz := int64(c.Z) - int64(u.Z)
	over := int64(routeOverheadWorld)
	if dx*dx+dz*dz > over*over {
		s.noteRouteState(r.ID, frame.TransportRouteLoading)
		return s.routeMoveTo(u, c.X, c.Z, u.Y, tick)
	}
	return s.routeAirLift(u, r, c, tick)
}
