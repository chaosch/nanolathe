// The fast leg: the dispatcher links and releases the cargo itself instead of
// asking the hull's script for one hand-off per arm swing
// [DESIGN_TRANSPORT_ROUTES §3].
//
// It is the same work a player does by hand at a faster cadence. The hull sails
// to a berth alongside the box, everything inside the load radius is linked in
// one pass through the same commit the COB pickup opcode reaches, the pieces
// behind the waterline are waved at the hull so they walk, and at the drop box
// the hold is set down one legal cell at a time. No gate is skipped: the fit
// test and the placement rule are the engine's own.

package session

import (
	"sort"

	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

const (
	// routeFetchAir, routeFetchHover and routeFetchHull are the reach each hull
	// class works within: the hold takes what the carrier already touches on its
	// way past instead of waiting for pieces to walk to a berth. The number
	// stands for that hull's transport arm, which its own COB script authors and
	// which therefore differs by class -- the aircraft reaches furthest, a
	// hovercraft sweeps a wide beach, a keel hull the shortest of the three.
	routeFetchAir   = numeric.Fixed(12 * 16 << 16)
	routeFetchHover = numeric.Fixed(10 * 16 << 16)
	routeFetchHull  = numeric.Fixed(8 * 16 << 16)

	// routeBerthStand is how far off the rim a hull parks: a berth on the rim
	// puts half the hull over the box, where it fights the load for cells.
	routeBerthStand = numeric.Fixed(3 * 16 << 16)

	// routeGatherSlack widens the box for the gather: units idling just outside
	// the drawn rectangle are exactly the ones a fast load hoovers up.
	routeGatherSlack = numeric.Fixed(8 * 16 << 16)

	// routeGatherReach is how far past the box the gather still calls pieces in
	// once everything near the rim has been taken: the owner's "the nearby ones
	// are done, now pull the idle ones in -- not to yourself, to the near side".
	routeGatherReach = numeric.Fixed(32 * 16 << 16)

	// routeBerthGap is one hull's lane offset along a box edge: eight cells,
	// wider than a transport's own beam, so neighbouring berths do not overlap
	// and two hulls on one route never fight for the same spot.
	routeBerthGap = numeric.Fixed(8 * 16 << 16)

	// routeGatherBatch is how many pieces one pass waves at the hull. Each is
	// one short move order; the whole box walking at once would flood the queue.
	routeGatherBatch = 24

	// routeHoldTimeout is how long a carrier with a partial hold keeps working
	// the load box before it takes what it has to the drop: thirty seconds of
	// simulation. A column walks in over seconds, so a hull that left the moment
	// the box was momentarily empty would carry two pieces across the map while a
	// hundred stood waiting in the box; a hull that waited for a full hold beside
	// a box holding two pieces would wait for the rest of the battle.
	routeHoldTimeout uint32 = 30 * 30
)

// routeHoldOpen reports whether a hull's hold can take another piece at all,
// as the two gates that decide it: gate 3 of admission counts cargo entries
// against the holder's capacity, and the air load executor refuses any carrier
// that already has a cargo head [04 §10.2]. The stock Atlas is the extreme
// case -- capacity 1, so the count gate alone would do -- but every flying
// carrier is capped at one piece per trip by the empty-list gate whatever its
// capacity reads.
func routeHoldOpen(w *units.World, u *units.Unit) bool {
	if u == nil || u.Def == nil || !u.Def.CanLoad {
		return false
	}
	if u.Def.CanFly && len(u.Attachment.Cargo) > 0 {
		return false
	}
	hold := u.Def.TransportHold()
	if hold <= 0 {
		return false
	}
	used := int64(0)
	for _, h := range u.Attachment.Cargo {
		c := w.Unit(h)
		if c == nil || c.Def == nil {
			continue
		}
		used += c.Def.TransportCost()
	}
	return used < hold
}

// routeFastJob is one fast-leg step for one carrier. The rule it implements is
// the owner's: park at the berth, take what is under the arm, wave in what is
// near, take again -- and leave for the drop only when the hold is full, or when
// the box has had its time, nobody is walking in, and the hull is carrying
// something. An empty hull never goes to the drop.
func (s *Session) routeFastJob(u *units.Unit, r *orders.TransportRoute, tick uint32, slot routeSlot) bool {
	if routeHoldOpen(s.Units, u) && !s.routeReadyToDrop(u, r, tick) {
		// Anything under the arm is taken where the hull stands, berth or not.
		// Insisting on the berth first made a hull sail past a bank full of idle
		// pieces because its mark had been placed on the far side of the box:
		// the owner's rule is "close, then take what is beside you", and "close"
		// is the transport arm's own reach, not a point on a rim.
		if s.routeAttachBatch(u, r, tick) {
			return true
		}
		if !s.routeAtBerth(u, r.Load) {
			// Nothing beside it: close on the berth. A gather issued from across
			// the map sends pieces chasing a mark that travels with the hull.
			s.routeHullTo(r, u, r.Load, tick, slot)
			return false
		}
		// Alongside with nothing in the arm: wave in what stands near, take
		// again: the second pass is what lifts a gathered piece on the tick it
		// arrives rather than a tick later.
		s.routeGather(u, r, tick)
		if s.routeAttachBatch(u, r, tick) {
			return true
		}
		if len(u.Attachment.Cargo) == 0 {
			// An empty carrier holds its berth and waits for the next piece.
			s.noteRouteState(r.ID, frame.TransportRouteNoCargo)
		}
		return false
	}
	loaded := len(u.Attachment.Cargo)
	if loaded > 0 {
		if !s.routeInReach(r.Drop, u) {
			s.routeHullTo(r, u, r.Drop, tick, slot)
			return false
		}
		if s.routeDropBatch(u, r, tick) {
			return true
		}
		s.noteRouteState(r.ID, frame.TransportRouteNoDrop)
		return false
	}
	return false
}

// routeReadyToDrop reports whether a carrier with a partial hold should stop
// loading and take what it has: the box has had its time and nobody is walking
// in. A hold that is full never reaches this test.
func (s *Session) routeReadyToDrop(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	if u == nil || len(u.Attachment.Cargo) == 0 {
		return false
	}
	if s.routeGathering(r) {
		return false
	}
	at, ok := s.routeHoldAt[u.Handle]
	if !ok {
		return false
	}
	return tick-at >= routeHoldTimeout
}

// routeFetchRange is the reach of one carrier's own transport arm, in world
// units: the aircraft class reaches furthest, a hovercraft next, a keel hull
// last. It is what decides whether a piece can be lifted from where it stands,
// so a column on the march is taken without stopping at a berth.
func routeFetchRange(u *units.Unit) numeric.Fixed {
	if u == nil || u.Def == nil {
		return routeFetchHull
	}
	if u.Def.CanFly {
		return routeFetchAir
	}
	if u.Def.CanHover || u.Def.Amphibious {
		return routeFetchHover
	}
	return routeFetchHull
}

// routeAtBerth reports whether the hull has arrived where it can work the box:
// close enough that its own arm covers the rim, which is the only moment a
// gather is worth issuing.
func (s *Session) routeAtBerth(u *units.Unit, box orders.RouteRect) bool {
	if u == nil {
		return false
	}
	return box.Near(u.X, u.Z, routeFetchRange(u)+routeBerthStand)
}

// routeInReach reports whether the carrier stands within its own reach of the
// box, measured per axis on the rim.
func (s *Session) routeInReach(box orders.RouteRect, u *units.Unit) bool {
	return box.Near(u.X, u.Z, routeFetchRange(u))
}

// routeHullTo brings a hull alongside a box. The goal is the closest point on
// the rim pushed off by the berth stand: a bank box is never inside a hull's
// footprint, so the hull sails to the edge it can reach instead of at a centre
// it can never occupy. A hull already on its berth is left where it floats.
func (s *Session) routeHullTo(r *orders.TransportRoute, u *units.Unit, box orders.RouteRect, tick uint32, slot routeSlot) bool {
	if u == nil {
		return false
	}
	if u.Def != nil && u.Def.CanFly {
		// An air carrier needs no berth: it hovers over the box and must not hold
		// water or ground a hull would otherwise use, so it aims at the middle.
		cx, cz := box.Center()
		return s.routeMoveTo(u, cx, cz, u.Y, tick)
	}
	// Already alongside: a loading hull stays where it is. The one exception is
	// a hull sharing its berth with another carrier of the route, which is a
	// collision waiting to happen on the turn.
	if box.Near(u.X, u.Z, routeBerthStand) && !slot.shared() {
		return false
	}
	// Every carrier of one class on a route shares one side of the box and takes
	// its own even fraction of that side, so two hulls stand a berth apart on one
	// line instead of ringing the box and fouling each other on the turn.
	if gx, gz, ok := s.routeEdgeBerth(r, u, box, slot); ok {
		if needsWater, _ := routeCarrierClass(u); needsWater {
			return s.routeMoveTo(u, gx, gz, u.Y, tick)
		}
		return s.routeMoveTo(u, gx, gz, s.routeGroundY(gx, gz), tick)
	}
	// A keel hull has no dry berth to fall back to. Handing it the nearest rim
	// cell of a box drawn inland is how a loaded ship ends up ordered onto the
	// beach: the move never completes, the order sits at the head of its queue
	// and the dispatcher skips that hull every tick, which reads as a ship that
	// loaded and then went idle. Ask for water instead.
	if needsWater, _ := routeCarrierClass(u); needsWater {
		if wx, wz, ok := s.routeWaterGoal(u, box); ok {
			return s.routeMoveTo(u, wx, wz, u.Y, tick)
		}
		// No water berth anywhere around the box: still ask for the box. The
		// path layer answers with the nearest water it can reach, which is a
		// hull under way; returning nothing leaves it standing at the load box
		// with a full hold, which reads as a ship that loaded and died.
		cx, cz := box.Center()
		return s.routeMoveTo(u, cx, cz, u.Y, tick)
	}
	gx, gz := box.Nearest(u.X, u.Z)
	// Park on the box's own edge and stand off it by half a hull: a berth on the
	// rim puts half the hull over the cargo area, where it fights the load for
	// cells.
	switch {
	case gx == box.X:
		gx -= routeBerthStand
	case gx == box.X+box.W:
		gx += routeBerthStand
	case gz == box.Z:
		gz -= routeBerthStand
	case gz == box.Z+box.H:
		gz += routeBerthStand
	}
	// The lane runs along the edge, spaced from the box centre rather than from
	// this hull's own drift: measured from where a hull happens to float, two
	// hulls that arrived a few cells apart would still berth a few cells apart
	// and foul each other on the turn.
	if slot.total > 1 {
		offset := numeric.Fixed(int64(routeBerthGap/2) * int64(2*slot.index-(slot.total-1)))
		if gz >= box.Z && gz <= box.Z+box.H {
			gz = clampTo(box.Z+box.H/2+offset, box.Z, box.Z+box.H)
		} else if gx >= box.X && gx <= box.X+box.W {
			gx = clampTo(box.X+box.W/2+offset, box.X, box.X+box.W)
		}
	}
	return s.routeMoveTo(u, gx, gz, s.routeGroundY(gx, gz), tick)
}

// routeCarrierClass says how a hull waits for its turn at a box. A ship needs
// water and is the only carrier that may not leave it; a hull with hover or
// amphibious gear drives up the beach and must not take a water berth a ship
// needs. Everything else waits on the ground like the cargo it carries.
func routeCarrierClass(u *units.Unit) (needsWater, beach bool) {
	if u == nil || u.Def == nil {
		return false, false
	}
	if u.Def.MinWaterDepth > 0 {
		return true, false
	}
	return false, u.Def.CanHover || u.Def.Amphibious
}

// routeDry reports whether a point stands above the sea line. It is what tells
// a hovercraft from a ship when choosing where to wait, and what keeps a
// dropped piece from being walked into the water.
func (s *Session) routeDry(x, z numeric.Fixed) bool {
	if s.World == nil {
		return true
	}
	h := s.World.HeightAt(x, z)
	if h < 0 {
		return false // off the map: retail's raw -1 sentinel
	}
	return h > numeric.Fixed(int64(s.World.SeaLevel)<<16)
}

// routeGroundY is the height a ground or shore hull stands on, never below the
// sea line, so a goal on water is not lowered under the map.
func (s *Session) routeGroundY(x, z numeric.Fixed) numeric.Fixed {
	if s.World == nil {
		return 0
	}
	if h := s.World.HeightAt(x, z); h > 0 {
		return h
	}
	return 0
}

// boxCorner is one of a box's four corners, in the order (X,Z), (X+W,Z),
// (X+W,Z+H), (X,Z+H) -- clockwise from the top-left in the shipped axes.
func boxCorner(box orders.RouteRect, i int) (numeric.Fixed, numeric.Fixed) {
	switch i & 3 {
	case 0:
		return box.X, box.Z
	case 1:
		return box.X + box.W, box.Z
	case 2:
		return box.X + box.W, box.Z + box.H
	}
	return box.X, box.Z + box.H
}

// routeEdgeBerth hands one carrier its own point on a side of the box.
//
// The owner's rule: a keel hull waits on the water side (or sides) of the box,
// in water, spread evenly along that side; a hover or amphibious hull waits just
// outside a dry side, of which three are open to it; an aircraft needs no edge
// and aims at the middle, which routeHullTo answers before this is reached.
// Carriers of one class line up on the same side and each takes an even fraction
// of it, which is what keeps two hulls out of one cell and their lanes apart.
func (s *Session) routeEdgeBerth(r *orders.TransportRoute, u *units.Unit, box orders.RouteRect, slot routeSlot) (numeric.Fixed, numeric.Fixed, bool) {
	if s == nil || u == nil || u.Def == nil {
		return 0, 0, false
	}
	_ = slot
	needsWater, _ := routeCarrierClass(u)
	sides := s.routeMatchingSides(r, box, needsWater, u)
	if len(sides) == 0 {
		return 0, 0, false
	}
	n, index := s.routeClassSlot(r, u, needsWater)
	if n <= 0 {
		n = 1
	}
	// One side is filled before the next one is opened: a hull takes the water
	// side nearest to it, and only the hulls past that side's share move round
	// to the second side. Spreading by index%len sent the second hull round the
	// corner to the far side of the box while the near side still had room,
	// which is the "it sailed all the way round the bottom" report.
	perSide := (n + len(sides) - 1) / len(sides)
	if perSide < 1 {
		perSide = 1
	}
	side := sides[(index/perSide)%len(sides)]
	rank := index % perSide
	// Even split: the k-th of m hulls on one side stands at (k+1)/(m+1), so a
	// single hull takes the middle and two take the thirds.
	x, z := pointOnSide(box, side, int64(rank+1), int64(perSide+1))
	nx, nz := sideNormal(side)
	x += numeric.Fixed(int64(nx) * int64(routeBerthStand))
	z += numeric.Fixed(int64(nz) * int64(routeBerthStand))
	if needsWater {
		if gx, gz, ok := s.routeWaterNear(u, x, z, routeFetchRange(u)); ok {
			return gx, gz, true
		}
		return 0, 0, false
	}
	if gx, gz, ok := s.routeGroundNear(x, z, routeFetchRange(u)); ok {
		return gx, gz, true
	}
	return 0, 0, false
}

// Side indices: 0 is the Z-min edge, 1 the X-max, 2 the Z-max, 3 the X-min, so
// the four sides are walked clockwise in the shipped axes.
const (
	routeSideZMin = 0
	routeSideXMax = 1
	routeSideZMax = 2
	routeSideXMin = 3
)

// pointOnSide is the num/den point along one side of a box.
func pointOnSide(box orders.RouteRect, side int, num, den int64) (numeric.Fixed, numeric.Fixed) {
	if den <= 0 {
		den = 1
	}
	switch side & 3 {
	case routeSideXMax:
		return box.X + box.W, box.Z + numeric.Fixed(int64(box.H)*num/den)
	case routeSideZMax:
		return box.X + numeric.Fixed(int64(box.W)*num/den), box.Z + box.H
	case routeSideXMin:
		return box.X, box.Z + numeric.Fixed(int64(box.H)*num/den)
	}
	return box.X + numeric.Fixed(int64(box.W)*num/den), box.Z
}

// sideNormal is the outward direction of a side.
func sideNormal(side int) (int64, int64) {
	switch side & 3 {
	case routeSideXMax:
		return 1, 0
	case routeSideZMax:
		return 0, 1
	case routeSideXMin:
		return -1, 0
	}
	return 0, -1
}

// routeMatchingSides lists the sides whose outside is the medium this class
// waits in, nearest to the class's lead carrier first. A box on a coast has one
// water side; a box drawn round a headland has two, and both are worked.
func (s *Session) routeMatchingSides(r *orders.TransportRoute, box orders.RouteRect, needsWater bool, from *units.Unit) []int {
	lead := from
	if lead == nil {
		lead = s.routeClassLead(r, needsWater)
	}
	var match []int
	for i := 0; i < 4; i++ {
		x, z := pointOnSide(box, i, 1, 2)
		nx, nz := sideNormal(i)
		px := x + numeric.Fixed(int64(nx)*int64(2*routeBerthStand))
		pz := z + numeric.Fixed(int64(nz)*int64(2*routeBerthStand))
		if (!s.routeDry(px, pz)) == needsWater {
			match = append(match, i)
		}
	}
	if lead != nil && len(match) > 1 {
		// The side the hulls are already beside is the one they work; ties keep
		// the lower index so the choice is a function of the world alone.
		sort.SliceStable(match, func(a, b int) bool {
			ax, az := pointOnSide(box, match[a], 1, 2)
			bx, bz := pointOnSide(box, match[b], 1, 2)
			da := int64(lead.X-ax)*int64(lead.X-ax) + int64(lead.Z-az)*int64(lead.Z-az)
			db := int64(lead.X-bx)*int64(lead.X-bx) + int64(lead.Z-bz)*int64(lead.Z-bz)
			return da < db
		})
	}
	return match
}

// routeClassLead is the first carrier of this class in the roster: it fixes the
// side the whole class works.
func (s *Session) routeClassLead(r *orders.TransportRoute, needsWater bool) *units.Unit {
	if r == nil || s.Units == nil {
		return nil
	}
	for _, m := range r.Members {
		u := s.Units.Unit(m.Handle)
		if u == nil || u.Dying {
			continue
		}
		if w, _ := routeCarrierClass(u); w == needsWater {
			return u
		}
	}
	return nil
}

// routeClassSlot is this carrier's index among the carriers of its own class on
// the route, and that class's size.
func (s *Session) routeClassSlot(r *orders.TransportRoute, u *units.Unit, needsWater bool) (n, index int) {
	if r == nil || s.Units == nil || u == nil {
		return 1, 0
	}
	for _, m := range r.Members {
		other := s.Units.Unit(m.Handle)
		if other == nil || other.Dying {
			continue
		}
		if w, _ := routeCarrierClass(other); w != needsWater {
			continue
		}
		if other.Handle == u.Handle {
			index = n
		}
		n++
	}
	if n == 0 {
		return 1, 0
	}
	return n, index
}

// routeDraft is how deep the water must be to float a hull. MinWaterDepth is
// read off the unit's movement class (moveinfo.tdf, the BOATS6 row), whose
// signed-16 depth is compared against terrain height directly -- it is NOT in
// cells. Scaling it by a cell here multiplied a three-unit draft into three
// cells and put every berth on a shore out of reach: the search then walked its
// rings to the nearest genuinely deep water and the hull sailed off down the
// coast with cargo standing beside it.
func routeDraft(u *units.Unit) numeric.Fixed {
	if u == nil || u.Def == nil || u.Def.MinWaterDepth <= 0 {
		return numeric.Fixed(1 << 16)
	}
	return numeric.Fixed(int64(u.Def.MinWaterDepth) << 16)
}

// routeWaterNear is the nearest water deep enough to float this hull within a
// radius of a point.
func (s *Session) routeWaterNear(u *units.Unit, x, z, radius numeric.Fixed) (numeric.Fixed, numeric.Fixed, bool) {
	if s == nil || s.World == nil {
		return 0, 0, false
	}
	const step = numeric.Fixed(2 << 16)
	sea := numeric.Fixed(int64(s.World.SeaLevel) << 16)
	draft := routeDraft(u)
	var cands [][2]numeric.Fixed
	for dz := -radius; dz <= radius; dz += step {
		for dx := -radius; dx <= radius; dx += step {
			px, pz := x+dx, z+dz
			if h := s.World.HeightAt(px, pz); h < 0 || sea-h < draft {
				continue
			}
			cands = append(cands, [2]numeric.Fixed{px, pz})
		}
	}
	return nearestTo(cands, x, z)
}

// routeGroundNear is the nearest dry cell within a radius of a point.
func (s *Session) routeGroundNear(x, z, radius numeric.Fixed) (numeric.Fixed, numeric.Fixed, bool) {
	if s == nil {
		return 0, 0, false
	}
	const step = numeric.Fixed(2 << 16)
	var cands [][2]numeric.Fixed
	for dz := -radius; dz <= radius; dz += step {
		for dx := -radius; dx <= radius; dx += step {
			px, pz := x+dx, z+dz
			if !s.routeDry(px, pz) {
				continue
			}
			cands = append(cands, [2]numeric.Fixed{px, pz})
		}
	}
	return nearestTo(cands, x, z)
}

// routeWaterGoal is where a keel hull waits: the first ring around the box that
// holds water deep enough for the hull's own draft. Rings are walked outwards
// from the box and the pick is a function of the box and the hull's handle, so
// the mark does not travel with the hull and two hulls of one route float apart.
func (s *Session) routeWaterGoal(u *units.Unit, box orders.RouteRect) (numeric.Fixed, numeric.Fixed, bool) {
	if s == nil || s.World == nil || u == nil || u.Def == nil {
		return 0, 0, false
	}
	draft := routeDraft(u)
	sea := numeric.Fixed(int64(s.World.SeaLevel) << 16)
	const step = numeric.Fixed(4 << 16)
	for ring := numeric.Fixed(0); ring <= numeric.Fixed(96<<16); ring += step {
		left, right := box.X-ring, box.X+box.W+ring
		top, bottom := box.Z-ring, box.Z+box.H+ring
		var cands [][2]numeric.Fixed
		add := func(x, z numeric.Fixed) {
			h := s.World.HeightAt(x, z)
			if h < 0 || sea-h < draft {
				return
			}
			cands = append(cands, [2]numeric.Fixed{x, z})
		}
		for x := left; x <= right; x += step {
			add(x, top)
			add(x, bottom)
		}
		for z := top; z <= bottom; z += step {
			add(left, z)
			add(right, z)
		}
		if len(cands) == 0 {
			continue
		}
		// The nearest water of this ring, not a cell picked by the handle: a hull
		// sent to a cell on the far side of the box crosses the whole map to
		// reach it, and on the way it passes marks of its own that look exactly
		// like wandering. Rings are walked outwards, so the nearest ring still
		// wins over a closer cell two rings out.
		return nearestTo(cands, u.X, u.Z)
	}
	return 0, 0, false
}

// nearestTo is the closest candidate to a point, ties keeping the earlier one.
func nearestTo(cands [][2]numeric.Fixed, x, z numeric.Fixed) (numeric.Fixed, numeric.Fixed, bool) {
	if len(cands) == 0 {
		return 0, 0, false
	}
	best := 0
	bd := int64(1) << 62
	for i, p := range cands {
		dx, dz := int64(p[0])-int64(x), int64(p[1])-int64(z)
		d := dx*dx + dz*dz
		if d < bd {
			bd, best = d, i
		}
	}
	return cands[best][0], cands[best][1], true
}

// routeShoreGoal is where a hull that can leave the water waits: the box itself
// when it stands on dry ground, otherwise the nearest dry point on a ring just
// outside the rim. The ring is walked in the box's own coordinate order, so the
// same world always answers the same spot.
func (s *Session) routeShoreGoal(u *units.Unit, box orders.RouteRect) (numeric.Fixed, numeric.Fixed, bool) {
	if u == nil {
		return 0, 0, false
	}
	const (
		outward = numeric.Fixed(4 << 16)
		step    = numeric.Fixed(4 << 16)
	)
	var cands [][2]numeric.Fixed
	left, right := box.X-outward, box.X+box.W+outward
	top, bottom := box.Z-outward, box.Z+box.H+outward
	add := func(x, z numeric.Fixed) {
		if s.routeDry(x, z) {
			cands = append(cands, [2]numeric.Fixed{x, z})
		}
	}
	for x := left; x <= right; x += step {
		add(x, top)
		add(x, bottom)
	}
	for z := top; z <= bottom; z += step {
		add(left, z)
		add(right, z)
	}
	if len(cands) == 0 {
		return 0, 0, false
	}
	// The nearest dry cell of this ring: the hull drives to the shore it is
	// already beside instead of to a cell chosen by its handle on the far side of
	// the box, which it would circle on the way to.
	return nearestTo(cands, u.X, u.Z)
}

// routeFleeGoal is where a piece the drop just set down is sent: away from the
// carrier that set it down, onto dry ground clear of the box. The bearing is
// the owner's rule -- straight away from the hull -- because a piece that steps
// aside along the rim still stands in the next drop's cell, and a box that keeps
// its cargo parked where it landed runs out of legal cells and the route then
// looks dead with a full hold.
//
// Eight bearings are tried, the piece's own away-bearing first: a piece dropped
// against a cliff, the map edge or another piece still has somewhere to go, and
// every candidate is outside the rectangle and on dry ground.
func (s *Session) routeFleeGoal(c *units.Unit, box orders.RouteRect, from *units.Unit, taken map[[2]int64]bool) (numeric.Fixed, numeric.Fixed, bool) {
	if c == nil {
		return 0, 0, false
	}
	dx, dz := int64(0), int64(0)
	if from != nil {
		dx, dz = int64(c.X)-int64(from.X), int64(c.Z)-int64(from.Z)
	}
	if dx == 0 && dz == 0 {
		// A piece standing on the hull has no bearing of its own; the box centre
		// is on the far side of it, which is the direction "away" means here.
		cx, cz := box.Center()
		dx, dz = int64(cx), int64(cz)
		if from != nil {
			dx -= int64(from.X)
			dz -= int64(from.Z)
		}
	}
	ux, uz := bearing8(dx, dz)
	dirs := [][2]int64{
		{ux, uz}, // straight away from the hull first
		{uz, -ux}, {-uz, ux}, {-ux, -uz},
		{ux, 0}, {0, uz}, {-ux, 0}, {0, -uz},
	}
	const step = numeric.Fixed(4 << 16)
	for _, d := range dirs {
		// A drop box can be wide, and the piece has to clear it: walk far enough
		// out that a whole box width is covered before giving up on a bearing.
		for k := 1; k <= 24; k++ {
			gx := c.X + numeric.Fixed(int64(d[0])*int64(step)*int64(k))
			gz := c.Z + numeric.Fixed(int64(d[1])*int64(step)*int64(k))
			if box.Contains(gx, gz) || !s.routeDry(gx, gz) {
				continue
			}
			if s.routeStandingAtFor(int(c.Owner), gx, gz) {
				continue
			}
			key := [2]int64{int64(gx), int64(gz)}
			if taken != nil && taken[key] {
				continue
			}
			if taken != nil {
				taken[key] = true
			}
			return gx, gz, true
		}
	}
	return 0, 0, false
}

// bearing8 quantises a world offset to one of eight unit bearings, keeping the
// dominant axis and the sign of the other, so a direction taken straight from
// two unit positions never degenerates into a diagonal step of the wrong length.
func bearing8(dx, dz int64) (int64, int64) {
	ax, az := dx, dz
	if ax < 0 {
		ax = -ax
	}
	if az < 0 {
		az = -az
	}
	switch {
	case ax == 0 && az == 0:
		return 1, 0
	case ax > az*2:
		if dx > 0 {
			return 1, 0
		}
		return -1, 0
	case az > ax*2:
		if dz > 0 {
			return 0, 1
		}
		return 0, -1
	}
	sx, sz := int64(1), int64(1)
	if dx < 0 {
		sx = -1
	}
	if dz < 0 {
		sz = -1
	}
	return sx, sz
}

// routeStandingAtFor reports whether a piece of this owner already stands on
// this cell, so a walk-out or a drop does not send two pieces to the same spot
// and leave them shuffling.
func (s *Session) routeStandingAtFor(owner int, x, z numeric.Fixed) bool {
	if s.Units == nil {
		return false
	}
	const near = numeric.Fixed(1 << 16)
	standing := false
	s.Units.ForEachPlayerSliceLive(owner, func(c *units.Unit) {
		if standing || c == nil || c.Dying {
			return
		}
		dx, dz := int64(c.X)-int64(x), int64(c.Z)-int64(z)
		if dx < 0 {
			dx = -dx
		}
		if dz < 0 {
			dz = -dz
		}
		if dx <= int64(near) && dz <= int64(near) {
			standing = true
		}
	})
	return standing
}

// routeNearestCarrier is the hull a swept piece should walk away from: the
// closest member of the route, which is the one whose berth the piece is
// standing in.
func (s *Session) routeNearestCarrier(r *orders.TransportRoute, c *units.Unit) *units.Unit {
	if r == nil || c == nil || s.Units == nil {
		return nil
	}
	var best *units.Unit
	bd := int64(1) << 62
	for _, m := range r.Members {
		u := s.Units.Unit(m.Handle)
		if u == nil || u.Dying {
			continue
		}
		dx, dz := int64(u.X)-int64(c.X), int64(u.Z)-int64(c.Z)
		d := dx*dx + dz*dz
		if d < bd {
			bd, best = d, u
		}
	}
	return best
}

// routeSweepDropBox walks every own piece standing in the drop box out of it.
// It runs once per route per tick rather than only on the tick a drop ran,
// because a piece that could not be moved the moment it landed -- its
// neighbours were still there -- would otherwise never be moved at all.
func (s *Session) routeSweepDropBox(r *orders.TransportRoute, tick uint32) {
	if s.Units == nil || r == nil {
		return
	}
	s.Units.ForEachPlayerSliceLive(int(r.Owner), func(c *units.Unit) {
		if c == nil || c.Dying || c.Def == nil || !c.Def.CanMove || c.Owner != r.Owner {
			return
		}
		// A carrier of this route is never swept. It stands in its own drop box
		// while it unloads, and a sweep that walked it out would fight the job
		// that is trying to put it on its berth -- the hull would hold a move
		// away from the box and a move into it on the same queue and go nowhere.
		if s.routeHasMember(r, c.Handle) {
			return
		}
		if c.Attachment.Carrier != 0 || !r.Drop.Contains(c.X, c.Z) {
			return
		}
		// A piece that the load box also covers and that some carrier of this
		// route can still take is the next lift, not litter: it stays.
		if r.Load.Contains(c.X, c.Z) && !sameRouteBox(r) {
			return
		}
		if gx, gz, ok := s.routeFleeGoal(c, r.Drop, s.routeNearestCarrier(r, c), nil); ok {
			s.routeMoveTo(c, gx, gz, s.routeGroundY(gx, gz), tick)
		}
	})
}

// routeHasMember reports whether a handle is one of this route's carriers.
func (s *Session) routeHasMember(r *orders.TransportRoute, h pool.Handle) bool {
	if r == nil {
		return false
	}
	for _, m := range r.Members {
		if m.Handle == h {
			return true
		}
	}
	return false
}

// sameRouteBox reports whether the load and drop rectangles are the same place,
// in which case a piece inside it is both cargo and litter and the load wins.
func sameRouteBox(r *orders.TransportRoute) bool {
	if r == nil {
		return false
	}
	const tol = numeric.Fixed(1 << 16)
	d := func(a, b numeric.Fixed) bool {
		v := a - b
		if v < 0 {
			v = -v
		}
		return v <= tol
	}
	return d(r.Load.X, r.Drop.X) && d(r.Load.Z, r.Drop.Z) &&
		d(r.Load.W, r.Drop.W) && d(r.Load.H, r.Drop.H)
}

// routeSendAway starts the pieces this hull has just set down walking away from
// it. It works from the handles that landed rather than from the rectangle:
// a drop box drawn on a crowded bank pushes the pieces outside the rectangle,
// and the scan over the box never saw them, which left a whole hold standing at
// the rail with nothing moving.
func (s *Session) routeSendAway(handles []pool.Handle, u *units.Unit, r *orders.TransportRoute, tick uint32) {
	if s.Units == nil || u == nil || r == nil || len(handles) == 0 {
		return
	}
	taken := make(map[[2]int64]bool, len(handles))
	for _, h := range handles {
		c := s.Units.Unit(h)
		if c == nil || c.Dying || c.Def == nil || !c.Def.CanMove {
			continue
		}
		gx, gz, ok := s.routeFleeGoal(c, r.Drop, u, taken)
		if !ok {
			continue
		}
		// The same rewrite a factory uses to get a finished product off its
		// yard: the piece is put on a move of its own, whatever it was carrying,
		// so "walk out of the drop box" is not a suggestion the queue can bury.
		if orders.KickoutRewrite(c, gx, s.routeGroundY(gx, gz), gz, tick, false) {
			taken[[2]int64{int64(gx), int64(gz)}] = true
		}
	}
}

// routeClearDropBox walks the pieces a drop just set down out of the box, the
// way a factory pushes its product out of the yard [04 R-AIR-01 §10]. A piece
// that is still cargo for this hull — it stands in the load box too and the
// hull has room for it — stays where it is: that is the next lift.
func (s *Session) routeClearDropBox(u *units.Unit, r *orders.TransportRoute, tick uint32) int {
	if s.Units == nil || r == nil || u == nil {
		return 0
	}
	room := 0
	if routeHoldOpen(s.Units, u) {
		room = 1
	}
	moved := 0
	// One cell per piece in this pass: two pieces set down together have to walk
	// to different cells, or they stand on one another and both block the next
	// drop.
	fled := make(map[[2]int64]bool, 4)
	s.Units.ForEachPlayerSliceLive(int(r.Owner), func(c *units.Unit) {
		if c == nil || c == u || c.Dying || c.Def == nil || !c.Def.CanMove || c.Owner != r.Owner {
			return
		}
		if c.Attachment.Carrier != 0 || !r.Drop.Contains(c.X, c.Z) {
			return
		}
		if room > 0 && r.Load.Contains(c.X, c.Z) && orders.TransportCandidateFits(s.Units, u, c) {
			return
		}
		if gx, gz, ok := s.routeFleeGoal(c, r.Drop, u, fled); ok {
			if s.routeMoveTo(c, gx, gz, s.routeGroundY(gx, gz), tick) {
				moved++
			}
		}
	})
	return moved
}

// routeAttachBatch links everything the hold can still take, in one pass. The
// loop re-reads the hold after each link, so the capacity rule stays the
// engine's own count and not a number kept here.
func (s *Session) routeAttachBatch(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	if s.Units == nil || u.Def == nil || u.Def.TransportCapacity <= 0 {
		return false
	}
	commit := sessionTransportCommit{s: s}
	attached := 0
	for len(u.Attachment.Cargo) < int(u.Def.TransportCapacity) {
		candidate := s.routeNextLoad(r, u)
		if candidate == nil {
			break
		}
		// No reach test here. routeNextLoad already answers the only two
		// candidates a hull may take -- one standing in the load box, or one
		// standing inside its own arm -- and a second distance check here broke
		// the box case: a hull berthed beside the box lifts what is in the box,
		// which is the whole point of stopping at a berth. Checking the arm again
		// pinned the lift to the eight cells around the hull and left a box full
		// of idle pieces standing while the hull sat at the rim doing nothing.
		s.claimRouteCargo(candidate.Handle, r.ID)
		if !commit.AttachCargo(u.Handle, candidate.Handle) {
			s.releaseRouteCargo(candidate.Handle)
			break
		}
		attached++
	}
	if attached == 0 {
		return false
	}
	// The hold clock starts with the first piece of this visit: the wait before
	// the drop is measured from when the carrier actually had something to carry,
	// not from when it berthed.
	if s.routeHoldAt == nil {
		s.routeHoldAt = make(map[pool.Handle]uint32, 4)
	}
	if _, ok := s.routeHoldAt[u.Handle]; !ok {
		s.routeHoldAt[u.Handle] = tick
	}
	s.noteRouteState(r.ID, frame.TransportRouteLoading)
	return true
}

// routeDropBatch sets the whole hold down in one pass, one piece at a time,
// each on its own legal cell. The first piece with no cell ends the pass: the
// rest stay aboard and the route reports why.
func (s *Session) routeDropBatch(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	if s.Units == nil {
		return false
	}
	commit := sessionTransportCommit{s: s}
	// Clear the box before setting anything down: a drop box drawn over a yard
	// is already full of units, and a piece with nowhere to stand blocks the
	// whole hold. The pieces this hull can still lift stay where they are.
	s.routeClearDropBox(u, r, tick)
	dropped := 0
	var landed []pool.Handle
	for len(u.Attachment.Cargo) > 0 {
		cargo := s.Units.Unit(u.Attachment.Cargo[0])
		if cargo == nil || cargo.Dying {
			break
		}
		x, z, ok := s.routeUnloadSite(u, r)
		if !ok {
			break
		}
		if !commit.DetachCargo(u.Handle, cargo.Handle, x, z) {
			break
		}
		landed = append(landed, cargo.Handle)
		dropped++
	}
	if dropped == 0 {
		return false
	}
	// This visit's hold is delivered: the wait clock restarts at the next lift.
	delete(s.routeHoldAt, u.Handle)
	// Walk the pieces straight out, away from the hull, in the same tick they
	// land: the drop box never fills with its own deliveries, and no piece is
	// left standing where the next hold has to go.
	s.routeSendAway(landed, u, r, tick)
	s.routeClearDropBox(u, r, tick)
	s.noteRouteState(r.ID, frame.TransportRouteUnloading)
	return true
}

// routeGathering reports whether anything this route can still lift is already
// walking into the load box. A carrier that leaves for the drop while pieces are
// on their way abandons them at the rim, and the box then looks like it never
// drains: the pieces arrive at a berth nobody works.
func (s *Session) routeGathering(r *orders.TransportRoute) bool {
	if s.Units == nil || r == nil {
		return false
	}
	moveGround := orders.Lookup("Move_Ground")
	moveAir := orders.Lookup("VTOL_Move")
	walking := false
	s.Units.ForEachPlayerSliceLive(int(r.Owner), func(c *units.Unit) {
		if walking || c == nil || c.Dying || c.Owner != r.Owner || c.Attachment.Carrier != 0 {
			return
		}
		if c.Def != nil && c.Def.CanLoad && c.Def.TransportCapacity > 0 {
			return
		}
		q := orders.QueueOfUnit(c)
		if q == nil || q.LenPrimary() == 0 {
			return
		}
		n := q.PrimaryAt(0)
		if n == nil || (n.ID != moveGround && n.ID != moveAir) {
			return
		}
		// The gather mark is a cell of the box, so a move aimed at the box is a
		// piece on its way in.
		if r.Load.Contains(n.GoalX, n.GoalZ) {
			walking = true
		}
	})
	return walking
}

// routeGather waves the box at the hull: one short move each, capped per pass.
// A piece that already walks at the hull is left alone -- re-issuing every tick
// would replace its own approach record and it would never arrive.
func (s *Session) routeGather(u *units.Unit, r *orders.TransportRoute, tick uint32) {
	if s.Units == nil || u == nil {
		return
	}
	// A hull still crossing the water has no business waving at the box: the
	// pieces would walk to a mark that travels with the hull, and the whole box
	// ends up milling around one cell that keeps moving. Nothing is asked of
	// them until the hull is at its mark.
	if !r.Load.Near(u.X, u.Z, routeFetchRange(u)) {
		return
	}
	sent := 0
	s.Units.ForEachPlayerSliceLive(int(r.Owner), func(c *units.Unit) {
		if sent >= routeGatherBatch || c == nil || c == u || c.Dying {
			return
		}
		if c.Owner != r.Owner || c.Attachment.Carrier != 0 {
			return
		}
		// A carrier is never waved in: it is the hull the box is being walked to,
		// and a gather order on it fights the berth order it already holds.
		if s.routeHasMember(r, c.Handle) {
			return
		}
		if !orders.TransportCandidateFits(s.Units, u, c) {
			return
		}
		// Only a piece with nothing of its own to do is waved in. A builder
		// mid-construction, a repair, a reclaim, a capture: those are the
		// owner's exclusions, and walking them to the box would pull them off
		// the job the player gave them.
		if !s.routeCargoIdle(c, r, u) {
			return
		}
		// The piece is waved in from as far as the gather reaches. That reach
		// is wide on purpose: once the box and the rim beside it are empty the
		// route has to ask the idle pieces further out to walk in, or the hull
		// stands beside an empty box while a column waits out of arm's length
		// and nobody ever asks it to move.
		// The same rule the lift uses: the drop side is never asked to walk in,
		// so a piece standing beside the unload rectangle is not dragged back
		// across the water the hull just brought it over.
		if !routeIsCargoHere(r, c.X, c.Z) {
			return
		}
		if _, claimed := s.routeCargo[c.Handle]; claimed {
			return
		}
		if s.routeWalkingTo(c, u, r.Load) {
			return
		}
		gx, gz := gatherGoal(c, u, r.Load)
		if s.routeMoveTo(c, gx, gz, s.routeGroundY(gx, gz), tick) {
			sent++
		}
	})
	if sent > 0 {
		s.noteRouteState(r.ID, frame.TransportRouteLoading)
	}
}

// routeWalkingTo reports whether a piece already carries a move aimed at the
// hull. It is state, not a timer: the same world always answers the same, so a
// replay waves at the same pieces on the same ticks.
func (s *Session) routeWalkingTo(c, u *units.Unit, box orders.RouteRect) bool {
	q := orders.QueueForUnit(c)
	if q == nil || q.LenPrimary() == 0 {
		return false
	}
	n := q.PrimaryAt(0)
	if n == nil {
		return false
	}
	if n.ID != orders.Lookup("Move_Ground") && n.ID != orders.Lookup("VTOL_Move") {
		return false
	}
	gx, gz := gatherGoal(c, u, box)
	dx, dz := n.GoalX-gx, n.GoalZ-gz
	if dx < 0 {
		dx = -dx
	}
	if dz < 0 {
		dz = -dz
	}
	return dx <= routeBerthStand && dz <= routeBerthStand
}

// gatherGoal is where a piece waiting in the box is asked to walk: the point of
// the box nearest the hull. Aiming at the hull itself is a goal under water or
// inside a footprint the piece can never reach, and a goal it never arrives at
// is a piece that circles for ever.
func gatherGoal(c, u *units.Unit, box orders.RouteRect) (numeric.Fixed, numeric.Fixed) {
	_ = u
	// The mark is a cell of the load box, by the piece's own handle: nine places
	// around the middle, so a whole box of pieces spreads instead of piling on
	// one cell. It deliberately does NOT follow the hull. A mark that travels
	// with the hull is a mark the piece can never arrive at, and the field ends
	// up walking in circles behind a carrier that is itself still moving.
	cx, cz := box.Center()
	const spread = numeric.Fixed(3 << 16)
	i := int(c.Handle % 9)
	gx := cx + numeric.Fixed(int64(i%3)-1)*spread
	gz := cz + numeric.Fixed(int64(i/3)-1)*spread
	return clampTo(gx, box.X, box.X+box.W), clampTo(gz, box.Z, box.Z+box.H)
}

// routeMoveTo drives one unit to a point, as a plain move order: the route does
// not own a path planner and the movement layer already has one.
func (s *Session) routeMoveTo(u *units.Unit, x, z, y numeric.Fixed, tick uint32) bool {
	name := "Move_Ground"
	if u.Def != nil && u.Def.CanFly {
		// A VTOL keeps the altitude it already holds: the goal's ground height
		// would otherwise pull it down to the waterline it is flying over.
		name = "VTOL_Move"
		y = u.Y
	}
	id := orders.Lookup(name)
	if id == 0 {
		return false
	}
	q := orders.QueueForUnit(u)
	if q == nil {
		return false
	}
	// Already walking there: re-issuing the same goal every tick replaces the
	// approach record, and the unit twitches on the spot instead of closing.
	// Two cells of slack is inside one hull's beam, so a real move still lands.
	const sameGoal = numeric.Fixed(2 << 16)
	if q.LenPrimary() > 0 {
		if n := q.PrimaryAt(0); n != nil && n.ID == id {
			dx, dz := n.GoalX-x, n.GoalZ-z
			if dx < 0 {
				dx = -dx
			}
			if dz < 0 {
				dz = -dz
			}
			if dx <= sameGoal && dz <= sameGoal {
				return false
			}
		}
	}
	// Flagged as an auto op: this move belongs to the route, not to a player
	// hand order. The dispatcher skips a carrier whose queue head is a hand
	// order, so an unflagged leg that can never complete parks that hull for
	// good; flagged, the head stays replaceable and the next pass may re-plan.
	q.Push(id, orders.Node{Owner: u.Handle, GoalX: x, GoalY: y, GoalZ: z, CreationTick: tick, Flags: orders.FlagAutoOp})
	return true
}

// routeSlot is where one carrier stands among the carriers working the same
// box: its index in the roster and how many there are. A single carrier has no
// lane to keep and berths on the nearest point of the rim.
type routeSlot struct {
	index int
	total int
}

// shared reports whether the box is worked by more than one carrier, which is
// when berths must be spaced rather than shared.
func (v routeSlot) shared() bool { return v.total > 1 }

func clampTo(v, lo, hi numeric.Fixed) numeric.Fixed {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
