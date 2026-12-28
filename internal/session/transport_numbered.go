package session

// The numbered lane sheet, and the one cycle a flying carrier works on every
// route. The sheet itself is the crossing's own rule for which berth of one box
// answers which berth of the other: the preview scene sets that switch, and a
// battle keeps the edge plan. The aircraft cycle below is not behind that switch
// -- a lift over the piece and a release over the stop are how a flying carrier
// works on any route, and the sheet only decides which lamps are its stops.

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

// UseNumberedLanes puts this session on the crossing's numbered lane sheet. The
// preview scene calls it before it publishes its route; a battle never does.
func (s *Session) UseNumberedLanes() {
	if s != nil {
		s.routeNumberedLanes = true
	}
}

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

// NumberedLanes is the six lanes of a box pair, each as (load point, unload
// point). The box with the smaller X is the left one, whatever order the two
// boxes were published in: the sheet is written left box against right box.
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
	for _, p := range routeNumberedPairs {
		if p[0] >= len(lLamps) || p[1] >= len(rLamps) {
			continue
		}
		rl := rLamps[p[1]]
		if !swapped {
			out = append(out, [2][2]numeric.Fixed{lLamps[p[0]], rl})
			continue
		}
		// The route's own load end is the right box here, so the sheet's right
		// lamp is this lane's load stop.
		out = append(out, [2][2]numeric.Fixed{rl, lLamps[p[0]]})
	}
	return out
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
	var best *units.Unit
	var bestDist int64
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
		if !r.Load.Contains(c.X, c.Z) {
			return
		}
		if r.Drop.Near(c.X, c.Z, routeGatherSlack) {
			return
		}
		if !s.routeCargoIdle(c, r, u) {
			return
		}
		dx := int64(c.X) - int64(u.X)
		dz := int64(c.Z) - int64(u.Z)
		d2 := dx*dx + dz*dz
		if best == nil || d2 < bestDist {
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
