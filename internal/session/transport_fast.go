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

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/path"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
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

	// routeOnLampReach is how close to its own load lamp a hull has to stand to
	// count as "on the mark" while the box still holds freight it cannot reach.
	// A mover stops on the nearest cell it may occupy, which is a cell or two
	// short of a lamp drawn on the rim, so the test is a few cells wide and not
	// exact.
	routeOnLampReach = numeric.Fixed(3 * 16 << 16)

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

	// routeFleeClear is how far outside its drop box a delivered piece walks
	// before it stands: a factory yard clears its product, and a drop box that
	// keeps its own deliveries beside the hull has to be cleared again.
	//
	// The walk-out distance itself is computed from the box width now
	// [routeFleeGoal]; this number is only the rim a placed piece is pushed
	// past when the yard is tidied.
	routeFleeClear = numeric.Fixed(8 * 16 << 16)

	// routeGatherBatch is how many pieces one pass waves at the hull. Each is
	// one short move order; the whole box walking at once would flood the queue.
	routeGatherBatch = 24

	// routeHoldTimeout is how long a carrier keeps working the load box before it
	// takes what it has to the drop: three seconds of simulation, counted from
	// the moment the hull stops on its load lamp and restarted by every piece it
	// lifts. The owner's rule is the walk-in: a piece the box waves in takes a
	// couple of seconds to reach the arm, so a hull that has taken nothing for
	// three seconds has nothing coming, and one that is still being fed never
	// runs out of window. Thirty seconds was the older wait, and it held a hull
	// at the box long after the box had given it everything it was going to get.
	routeHoldTimeout uint32 = 3 * 30
	// routeStallFloor is the shortest gap between two orders for the same mark,
	// however far the hull has drifted from it. A re-ask is audible, and a mark
	// that moves a cell per tick turned that into one acknowledgement a tick.
	routeStallFloor uint32 = 10 * 30
	// routeLegTries is how many times one mark is asked for in a carrier's whole
	// life on the route. Two: the order, and one retry for a leg the mover let go
	// of without an answer. After that the mark stays silent until the boxes are
	// redrawn, because a third ask is the metronome the owner called out.
	routeLegTries = 2
)

// routeHoldOpen reports whether a hull's hold can take another piece at all.
//
// Two gates, and they answer different questions.
//   - A flying carrier must present an EMPTY hold, the air load executor's
//     fourth entry gate [04 §10.2]: an aircraft lifts one piece a trip. This is
//     what caps ARMATLAS, which declares a capacity of 5 and a maxunits of 1.
//   - Every carrier's declared deck caps it: content.UnitDef.TransportCountLimit,
//     the larger of `transportmaxunits` and `transportcapacity`. It is asked
//     here as well as in the candidate scan because the scan is not the only way
//     a piece can come aboard: a carrier whose script answers the pickup
//     callback puts the piece on the deck itself, and a hold that keeps asking
//     past its deck is what filled a five-capacity hull with eighteen pieces and
//     then never left the lamp. CORTSHIP declares 24 and the hull really holds
//     24; a definition that declares no deck keeps its script's own.
func routeHoldOpen(u *units.Unit) bool {
	if u == nil || u.Def == nil || !u.Def.CanLoad {
		return false
	}
	if u.Def.CanFly && len(u.Attachment.Cargo) > 0 {
		return false
	}
	if deck := u.Def.TransportCountLimit(); deck > 0 && len(u.Attachment.Cargo) >= deck {
		return false
	}
	return true
}

// routeFastJob is one fast-leg step for one carrier. The rule it implements is
// the owner's: park at the berth, take what is under the arm, wave in what is
// near, take again -- and leave for the drop only when the hold is full, or when
// the box has had its time, nobody is walking in, and the hull is carrying
// something. An empty hull never goes to the drop.
func (s *Session) routeFastJob(u *units.Unit, r *orders.TransportRoute, tick uint32, slot routeSlot) bool {
	// The diagnosis leg comes first, aircraft included. It is the route with both
	// lifting ends taken out, so it has to be the same shape for every class: an
	// aircraft that fell through to the air job still carried its load, still
	// waited on a hold, and the walk run said nothing about whether it moves.
	if s.routeWalkOnly {
		return s.routeWalkOnlyJob(u, r, tick, slot)
	}
	// A flying carrier works its two lamps and nothing else, on every route. The
	// sheet decides which lamp that is; the cycle does not change with it.
	if u != nil && u.Def != nil && u.Def.CanFly {
		return s.routeAirJob(u, r, tick, slot)
	}
	loaded := len(u.Attachment.Cargo)
	if loaded == 0 {
		// An empty hold begins a fresh visit. Whatever a script would not lift
		// on the last pass says nothing about this one, and a hull that came back
		// empty must not be locked out of loading for the rest of the battle by
		// a mark left on it then.
		delete(s.routeHoldFull, u.Handle)
	}
	if routeHoldOpen(u) && !s.routeReadyToDrop(u, r, tick) && !s.routeHoldFullBy(u.Handle) {
		// Stopped on the load lamp is where the wait starts. The window used to
		// open on the first piece lifted, so a hull that was given nothing stood
		// at the box for the rest of the battle with its clock never running --
		// the load side was never told the box had had its time. Opening it on
		// arrival makes the three seconds mean what the owner asked for: no piece
		// for three seconds, and the hull takes what it has to the drop.
		if s.routeOnLoadMark(u, r, slot) {
			s.routeHoldBegin(u, tick)
		}
		// The hull goes to its own load lamp and stays on that course until it
		// stands there. What it passes under its arm is lifted on the way -- the
		// owner's "take what is beside you" -- but a piece in reach is not a
		// reason to stop short of the mark: that is what left carriers waiting a
		// hull's length off the box, close enough to wave the freight in and too
		// far to take it, with no gather issued from a spot the route never
		// chose.
		// The lamp is the goal only while the load side still has something for
		// this hold: a hull that already carries freight and finds no candidate
		// has no business turning back to the lamp, it belongs at the drop.
		// A hull with nothing to take and nothing aboard stays put: the box is
		// the load side's business, and a route that sends an empty hull at a
		// lamp for an empty box only makes noise in the queue.
		if s.routeNextLoad(r, u, true) == nil && loaded == 0 {
			// Nothing in the box and nothing aboard: the hull still walks to its
			// own lamp and waits there, so the next piece that arrives is taken
			// from the mark rather than from wherever the hull happened to stop.
			if s.routeOnLoadMark(u, r, slot) {
				s.noteRouteState(r.ID, frame.TransportRouteNoCargo)
				return false
			}
			if s.routeHullTo(r, u, r.Load, tick, slot) {
				return true
			}
			s.noteRouteState(r.ID, frame.TransportRouteNoCargo)
			return false
		}
		{
			lifted := s.routeAttachBatch(u, r, tick)
			// Freight in reach is work, not a detour: a hull that has just taken
			// something stands where it is, and only one that has taken nothing
			// keeps closing on its lamp.
			// Only a hull that already carries something keeps closing on its lamp
			// after a dry sweep; an empty one says nothing this tick, which is the
			// cadence the retail leg has always had.
			// A hull that carries something keeps closing on its lamp after a dry
			// sweep, and so does a hull that is nowhere near the box yet: a carrier
			// put back on a route from across the map has to walk to the load side
			// on its own, and with only the loaded case asking for a leg it stood
			// where the player left it until something was loaded onto it by hand.
			// A hull already inside its arm is the case that must stay quiet --
			// that is the retail leg's cadence, and it is what keeps a sweep that
			// found nothing from becoming an order every tick.
			if !lifted && !s.routeOnLoadMark(u, r, slot) && (loaded > 0 || !s.routeAtBerth(u, r.Load)) {
				if s.routeHullTo(r, u, r.Load, tick, slot) {
					return true
				}
				// The mover will not take another order for this end and the box
				// is already inside the arm: work it from here rather than stand
				// off a lamp that cannot be reached.
				if !s.routeAtBerth(u, r.Load) {
					return false
				}
			}
			if !lifted {
				// On the mark: wave in what stands near, take again. The second
				// pass is what lifts a gathered piece on the tick it arrives
				// rather than a tick later.
				s.routeGatherOrSeek(u, r, tick)
				if !s.routeAttachBatch(u, r, tick) {
					s.noteRouteState(r.ID, frame.TransportRouteNoCargo)
					return false
				}
			}
			return true
		}
	}
	if loaded > 0 {
		// Leaving the load side with freight: this hull's refusals are done.
		// The next visit starts clean, and a script that was full may have room
		// by the time the hull comes back.
		s.routeRefuseClear(u.Handle)
		delete(s.routeHoldFull, u.Handle)
		if !s.routeAtDrop(u, r) {
			if s.routeHullTo(r, u, r.Drop, tick, slot) {
				return true
			}
			if !s.routeAtBerth(u, r.Drop) {
				return false
			}
		}
		if s.routeDropBatch(u, r, tick) {
			return true
		}
		// Nothing in the hold can be set down at this box. A hull with room left
		// goes back to the load side and keeps working -- carrying the one piece
		// the yard will not fit is not a reason to stand here for the rest of the
		// battle -- and a full hold waits out the refusal window, which expires
		// on its own [routeDropBlockedWindow].
		if !s.routeDropHoldsAnything(u, tick) && !routeDeckFull(u) {
			s.routeHullTo(r, u, r.Load, tick, slot)
			return true
		}
		s.noteRouteState(r.ID, frame.TransportRouteNoDrop)
		return false
	}
	return false
}

// routeGatherOrSeek is the load pass's one call for a carrier that works from
// the ground: a hull calls the pieces in, and a ship that arrives with a hold not
// yet full is exactly the case the call is for. A flying carrier never reaches
// here -- it goes to the piece itself [routeAirJob], because a piece called to a
// point under an aircraft walks to a mark that then flies away.
func (s *Session) routeGatherOrSeek(u *units.Unit, r *orders.TransportRoute, tick uint32) {
	s.routeGather(u, r, tick)
}

// routeReadyToDrop reports whether a carrier with a partial hold should stop
// loading and take what it has: the box has had its time and nobody is walking
// in. A hold that is full never reaches this test.
func (s *Session) routeReadyToDrop(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	if u == nil || len(u.Attachment.Cargo) == 0 {
		return false
	}
	// The wait is the hold's own clock and nothing else. It used to be vetoed
	// while any piece of the route was still walking into the load box, and a
	// loaded hull therefore never left: the box always holds one more piece on
	// its way in, the gather keeps refilling that queue, and the veto never
	// lifted -- a hull standing at its load lamp with a full deck for the rest
	// of the battle, taking a pickup ask (and its acknowledgement) every tick.
	// The clock is restarted by each piece lifted [routeHoldClock], so a hull
	// that is still filling keeps waiting, and a hull that can take nothing more
	// leaves when the pause runs out.
	// Nothing left to take: there is nothing to wait for either.
	if s.routeHoldFullBy(u.Handle) {
		return true
	}
	at, ok := s.routeHoldAt[u.Handle]
	if !ok {
		return false
	}
	return tick-at >= routeHoldTimeout
}

// SetRouteWalkOnly turns the diagnosis leg on or off and answers the state it
// was left in. Nothing is simulated differently on disk: it is a live switch on
// the session the player is looking at, and the side each hull is walking
// towards is forgotten when it flips.
func (s *Session) SetRouteWalkOnly(on bool) bool {
	if s == nil {
		return false
	}
	s.routeWalkOnly = on
	s.routeWalkSide = nil
	return on
}

// RouteWalkOnly reports whether the diagnosis leg is on.
func (s *Session) RouteWalkOnly() bool {
	return s != nil && s.routeWalkOnly
}

// routeWalkOnlyJob is the route with its two lifting ends taken out: the hull
// walks to its own load lamp, turns round, walks to its own drop lamp, turns
// round. It lifts nothing and sets nothing down. This is a diagnosis of the
// mover and the dispatcher only -- if a carrier will not travel between the two
// lamps with no loading state machine in the way, then the fault is in the leg
// it is given or in the path it is asked for, and not in what it is carrying.
//
// A leg that cannot be issued any more is read as arrival: that is the same
// answer the lifting ends give a mark the mover has refused, and on this mode
// the only thing a hull does at an end is turn round.
func (s *Session) routeWalkOnlyJob(u *units.Unit, r *orders.TransportRoute, tick uint32, slot routeSlot) bool {
	if u == nil || r == nil {
		return false
	}
	if s.routeWalkSide == nil {
		s.routeWalkSide = make(map[pool.Handle]bool, 4)
	}
	drop := s.routeWalkSide[u.Handle]
	target := r.Load
	if drop {
		target = r.Drop
	}
	x, z, ok := s.routeEdgeBerth(r, u, target, slot)
	if !ok {
		return false
	}
	// Turning round is standing on the mark, not failing to ask for it. Asking
	// the leg and reading a refusal as arrival was the whole of what this mode
	// was missing: a hull that could not be given the leg turned round on the
	// spot, and the turn was a new goal, which is an order -- and its
	// acknowledgement -- on every tick of the pass.
	//
	// Stopped counts too, within the reach the end reads at: the mover leaves a
	// hull where it can stand, not on the lamp, and a walk that waited for three
	// cells of the lamp never turned round at all.
	onMark := routeWithin(u.X, u.Z, x, z, routeBerthStand) ||
		(routeStopped(u) && routeWithin(u.X, u.Z, x, z, routeRefuseReach))
	if onMark {
		// Work the end before turning round, with the same calls the lifting
		// branches use. Nothing here is a second implementation: the pickup is
		// routeAttachBatch, the wave-in is routeGather, the set-down is
		// routeDropBatch -- what changes is only when the turn is taken.
		//
		// A call that reports work in flight holds the hull where it stands: a
		// script's pickup and its set-down both finish over several ticks, and a
		// hull that turned round mid-callback drove off with the arm still
		// holding a piece.
		//
		// The turn is the guard against doing this twice. The side flips here,
		// and the next arrival at this end is the next visit -- a hull that is
		// stopped on its mark for a while keeps flipping nothing, because the
		// flip has already happened and the leg it is given is the other end.
		if drop {
			// Set down first, turn afterwards: the hold is emptied at this end
			// before the hull is sent back to the load side. A set-down that
			// reports work in flight keeps the hull here, and the turn waits for
			// it -- driving off mid-callback left the script's arm holding a piece
			// over nothing.
			if s.routeDropBatch(u, r, tick) {
				return false
			}
			s.routeWalkSide[u.Handle] = !drop
			return false
		}
		// The load end holds the hull until it is full or its wait runs out.
		// Taking a piece keeps it here: the clock is stamped again by the lift
		// [routeHoldClock], so every piece bought the hull another window. With
		// nothing lifted, the box is waved in -- idle pieces, pieces walking into
		// the box, pieces walking to this hull -- and the window is what the next
		// piece has to arrive inside. Out of time with room left, the hull takes
		// what it has to the drop side; standing there any longer is a hull
		// holding a route open for freight nobody is sending.
		if s.routeAttachBatch(u, r, tick) {
			return false
		}
		if routeDeckFull(u) {
			s.routeWalkSide[u.Handle] = !drop
			return false
		}
		s.routeGather(u, r, tick)
		s.routeHoldBegin(u, tick)
		if !s.routeHoldExpired(u, tick) {
			return false
		}
		s.routeWalkSide[u.Handle] = !drop
		return false
	}
	y := s.routeGroundY(x, z)
	if u.Def != nil && u.Def.CanFly {
		// A flight mover keeps its own altitude; the ground under the lamp is not
		// where it flies.
		y = u.Y
	}
	return s.routeMoveTo(u, x, z, y, tick)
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

// routeOnMark reports whether the hull stands on the mark this route gave it at
// one end. Being inside its own arm of the box is not standing on the mark: an
// arm that can reach the freight says the hull could work from where it floats,
// not that it has arrived.
//
// The two were one test, and the settings preview could not tell them apart: a
// staged carrier always starts twenty-odd cells out, so its move order is
// issued long before it closes to arm range and the order itself carries it to
// the lamp. A hull that joins a route while it already floats beside the box
// never had such an order, and reading "in arm range" as "arrived" parked it
// there for good -- the mark was drawn and never visited.
// routeStopped reports whether the carrier is standing still. Speed is the mover's
// own answer: it is zero before a leg starts and zero after one ends, and the
// route only asks whether the hull is still walking at its mark.
func routeStopped(u *units.Unit) bool {
	return u == nil || u.Move.Speed == 0
}

// routeRefuseReach is how close a carrier has to stand to a lamp before a refusal
// may be read as an arrival at that end of the lane. It is the movement layer's
// own frontier [internal/movement modernUnreachableFrontierCells]: a goal the
// search cannot stand on is finished at the nearest cell inside six cells, so a
// hull refused from further out is nowhere near the lamp and has arrived at
// nothing. Reading the refusal without this distance turned a hull stopped on
// the load side into a hull that had "arrived" at the drop lamp, and the hold was
// opened from there: freight left the box it was standing in and appeared at the
// far yard, one transport serving as a doorway.
// Twelve cells, not six. Six is how far the search itself moves a goal it cannot
// stand on, but that is not how far a hull can end up from the lamp: a hull
// carries a footprint, stops a beam off the rim, and can be pushed aside by
// traffic on the way in, so it settles eight or ten cells off a corner lamp while
// the mover has already finished the order. With six, that hull was neither on the
// lamp nor far enough refusals recorded to read as arrived, and the leg was never
// closed -- which is a carrier standing still at a lamp it has already given up
// on. The guard still does its job at twelve: the two lamps of one lane are on
// opposite ends of a pair of boxes, so a refusal read at the wrong end would need
// the boxes to be within twelve cells of each other, and a box that small has one
// lamp, not a lane.
// A cell is 16 world units, so a distance in cells is that many shifted by
// sixteen: 12<<20. The earlier 12<<16 read as twelve world units, three
// quarters of a cell, and at that span almost no stopped hull was ever inside
// it -- the refusal was recorded and then never read back, so the leg was
// re-asked once a second at a mark the hull had already given up on.
// A distance given in cells is that many shifted by twenty: twelve cells is
// 12<<20. Written as 12<<16 the constant is twelve world units, three quarters
// of one cell, and a hull stopped clear of its lamp is never inside it -- the
// refusal was recorded and then never read back, so the leg kept being asked
// for once a second at a mark the carrier had already given up on.
const routeRefuseReach = numeric.Fixed(12 << 20)

// routeArrivedOrRefused is the arrival test at one end of a lane. Standing on the
// lamp is arriving. So is the other answer the owner gave: a lamp the mover said
// it cannot get there, on a hull that has stopped -- cannot get there and stopped
// is arrived. A lamp no hull will ever stand on is not a reason to hold it at the
// box; it works from where it stopped, which is what a player does by hand when a
// transport ends up one cell short of its stop. The stopped half matters: while
// the hull is still walking the mark is still the goal, and calling it arrived
// would open the hold mid-run. The distance half matters more: the refusal is
// only ever about the last few cells, and a hull refused a lamp from the other
// side of the route has not arrived at it [routeRefuseReach].
func (s *Session) routeArrivedOrRefused(u *units.Unit, x, z numeric.Fixed) bool {
	if !s.routeMarkRefused(u, x, z) || !routeStopped(u) {
		return false
	}
	return routeWithin(u.X, u.Z, x, z, routeRefuseReach)
}

// routeOnLoadMark reports whether the hull has taken its place at the load box,
// which is the condition for gathering the box in and for stopping the approach.
//
// Two ways to hold it: the arm already reaches freight, which is the "take what
// you pass" rule and needs no lamp at all; or the hull stands on the load lamp
// this route gave it. Standing merely within reach of the box is not enough --
// that is the state a hull parks in, one arm short of the freight behind the rim,
// taking a pickup ask every tick and never loading. The lamp is a fixed point of
// the sheet [routeNumberedBerth] and the sheet has already refused lamps this
// carrier cannot stand on, so walking to it terminates.
func (s *Session) routeOnLoadMark(u *units.Unit, r *orders.TransportRoute, slot routeSlot) bool {
	if u == nil || r == nil {
		return false
	}
	// A hull works the load box from the load box. A hold that opens at the far
	// end is the same doorway as the drop end [routeAtDrop]: the marks are a book,
	// and a stale one read from across the yard turned "arrived at my load lamp"
	// into a hull that never left the drop side.
	if !s.routeInReach(r.Load, u) {
		return false
	}
	// The mark first. A piece inside the arm no longer counts as being there:
	// reaching freight is not standing on the edge the sheet gave this hull, and
	// a hold that stopped for it never closed the distance it still had to run.
	x, z, ok := s.routeNumberedBerth(r, u, r.Load, slot)
	if !ok {
		return s.routeInBerthBand(u, r.Load)
	}
	dx, dz := u.X-x, u.Z-z
	if dx < 0 {
		dx = -dx
	}
	if dz < 0 {
		dz = -dz
	}
	if dx <= routeOnLampReach && dz <= routeOnLampReach {
		return true
	}
	// The mover has already answered "cannot get there" for this lamp: it is not
	// going to be stood on, and the owner's rule is that a lamp that cannot be
	// reached counts as reached. The hull is therefore at its berth where it
	// floats and works the box from there -- the same place a player-unloaded
	// transport works from. Waiting for the lamp instead is a carrier that holds
	// a pickup ask and a state line forever while the box stays full.
	if s.routeArrivedOrRefused(u, x, z) {
		return true
	}
	// The lamp is taken by another member of this route: the hull will never
	// stand there, and waiting for it is what parked a loaded carrier offshore
	// for the rest of the battle. Working the box from arm range is how a player
	// unloads by hand, so that is the answer here as well.
	if s.routeBerthTaken(r, u, x, z) {
		return s.routeAtBerth(u, r.Load)
	}
	// Stopped with the box inside the arm: this is where the hull works from.
	// The same answer the walk leg turns round on, and the one the mover gives --
	// it leaves a hull on the nearest cell it can stand in, not on the lamp, so a
	// carrier that settles short of the mark and can already reach the box was
	// neither on the mark nor refused, and the load pass never ended. The arm is
	// the gate, not the lamp: a box the arm cannot touch is not work done from
	// here.
	if routeStopped(u) && s.routeInReach(r.Load, u) {
		return true
	}
	// Not there yet: the caller keeps the hull walking at the lamp. Whether the
	// mover will end up holding the lamp is not answered here and not remembered
	// against it either -- the owner's rule is that the lamp is the goal, so a
	// refusal is worked out where the refusal lands [routeRefuseMark], not by
	// handing the hull a different point for the rest of the battle.
	return false
}

// routeInBerthBand is the older, wider test: the whole box within the arm plus
// one hull length. It is the fallback for a lamp the mover cannot occupy, and it
// is only reachable once the approach to the lamp has been made.
func (s *Session) routeInBerthBand(u *units.Unit, box orders.RouteRect) bool {
	if u == nil {
		return false
	}
	return box.Near(u.X, u.Z, routeFetchRange(u)/3)
}

func (s *Session) routeOnMark(u *units.Unit, r *orders.TransportRoute, box orders.RouteRect) bool {
	if u == nil {
		return false
	}
	// What decides is the arm, not the mark [routeAtBerth]: a carrier that floats
	// within its own reach of the box works it, exactly as a hand-driven
	// transport does. The berth is where the hull is *sent* -- it is not a cell
	// the hull has to land on to the world unit. A mover stops at the nearest
	// cell it will stand in, and on a box drawn against a shore that cell is
	// often a hull's length short of the lamp, so waiting for the lamp itself
	// parked carriers beside boxes full of cargo: they neither loaded nor left,
	// which is what "the hull does nothing" looked like. The settings preview
	// never showed it because its box stands in open water, where every lamp can
	// be stood on and the two tests agree.
	//
	return s.routeAtBerth(u, box)
}

// routeInReach reports whether the carrier stands within its own reach of the
// box, measured per axis on the rim.
func (s *Session) routeInReach(box orders.RouteRect, u *units.Unit) bool {
	return box.Near(u.X, u.Z, routeFetchRange(u))
}

// routeAtDrop reports whether a carrier may release its hold here. The box has
// to be inside the arm first -- a hull that is still over its load box is not
// delivering anything. Past that the two classes differ: a hull sets a piece
// down beside itself, while an aircraft lets go of it straight down, so what
// matters is whether there is a legal cell under it as it flies at the dry stop.
// Any legal cell it passes over is a delivery: waiting for the stop itself made
// the hull carry a full hold across the whole yard.
func (s *Session) routeAtDrop(u *units.Unit, r *orders.TransportRoute) bool {
	if u != nil && u.Def != nil && u.Def.CanFly {
		// Being over the box is not being at the stop. A hull that lets go as
		// soon as it is over any legal cell unloads out ahead of itself, which is
		// what the owner kept seeing: it has to have arrived at the dry stop
		// before the hold opens [routeOverAirStop].
		return s.routeOverAirStop(u, r)
	}
	// A hull sets its pieces down at its own drop berth, and that berth is on the
	// drop box. Nothing else is a delivery: a hull still standing at the load box
	// has not brought anything anywhere. This is asked before any mark is read,
	// because the marks are the route's book and the book can be stale -- a
	// refusal carried over, a lamp the box no longer has -- and a hull that read
	// one of those as "arrived at the far end" opened its hold where it stood and
	// the freight appeared on the other box with the transport never moving.
	if !s.routeInReach(r.Drop, u) {
		return false
	}
	// A hull sets its pieces down from the mark, the same way it takes them up
	// at the load mark: reach alone said it was already delivering while it was
	// still closing, and the hold opened over the first legal cell it passed.
	// The drop lamp is on the box, and on a box drawn against a shore that cell
	// is dry, so the stop is the lamp projected to a cell this hull can stand in
	// [routeLampStand] -- the same stop its move is aimed at. Closing on the
	// box's rim instead let a hull open the hold eleven cells short of its own
	// lamp, which is what "it never gets to U" was.
	x, z, ok := s.routeNumberedBerth(r, u, r.Drop, routeSlot{index: -1})
	if !ok {
		return s.routeInBerthBand(u, r.Drop)
	}
	dx, dz := u.X-x, u.Z-z
	if dx < 0 {
		dx = -dx
	}
	if dz < 0 {
		dz = -dz
	}
	if dx <= routeOnLampReach && dz <= routeOnLampReach {
		return true
	}
	// Same answer as the load end, and the owner's: a lamp the mover has already
	// said it cannot reach, on a hull that has stopped, counts as reached, so the
	// hold opens where the hull stands instead of the hull circling a point it
	// will never occupy.
	if s.routeArrivedOrRefused(u, x, z) {
		return true
	}
	// Same answer as the load end, for the same reason: stopped with the drop box
	// inside the arm is standing at it, and the hold opens from there. Without
	// this a loaded carrier that had reached the yard, and could already set its
	// piece down, held it and never turned round.
	if routeStopped(u) && s.routeInReach(r.Drop, u) {
		return true
	}
	// Same answer as the load end: the caller keeps closing on the lamp.
	return false
}

// routeAirStopWorld is how close an aircraft has to be to the lamp it unloads
// at before the hold opens. One cell: the piece is set down on the stop itself.
// Retail's 0x30 is the ring a pass lifts a *moving* piece from; a lamp run is
// pitched at two berths, so that ring covers every lamp on an edge and the hull
// would release in whichever cell it crossed first.
const routeAirStopWorld = numeric.Fixed(int64(16) << 16)

// routeOverAirStop reports whether an aircraft is at the stop it unloads at: in
// the drop box, over ground, and within the arrival radius of the dry lamp it
// was sent to. All three are needed. "In the box" alone lets a hull crossing the
// yard open its hold over the first legal cell it meets, and the piece lands
// ahead of the aircraft instead of under it -- the hull unloads before it has
// arrived.
func (s *Session) routeOverAirStop(u *units.Unit, r *orders.TransportRoute) bool {
	if u == nil || r == nil {
		return false
	}
	// The stop is the carrier's own U lamp, the one point it was sent to. What
	// stands under the lamp does not decide the release: the hold opens on
	// arrival, not on the ground having a free cell or a piece already there.
	// The shore-clearest ramp is only a fallback for a carrier whose lane gave no
	// lamp, so the point it flies to and the point it releases at stay one point.
	if !r.Drop.Contains(u.X, u.Z) {
		return false
	}
	// The box decides what is a release at all; this radius decides arrival.
	reach := func(x, z numeric.Fixed, stand numeric.Fixed) bool {
		dx := int64(u.X - x)
		dz := int64(u.Z - z)
		lim := int64(stand)
		return dx*dx+dz*dz <= lim*lim
	}
	// The lamp is a point in the air and the ramp is ground the fuselage can sit
	// exactly over; both are judged by the one-cell radius, so "over the stop"
	// keeps meaning the same thing on every route.
	if x, z, ok := s.routeEdgeBerth(r, u, r.Drop, routeSlot{}); ok && reach(x, z, routeAirStopWorld) {
		return true
	}
	// A carrier that took the shore-clearest ramp instead of a lane lamp still
	// releases on arrival: both stops are its own, and which one it reached is
	// the difference between a lane lamp and a ramp, not between arriving and
	// not arriving.
	if x, z, ok := s.routeAirDropRamp(r, u); ok && reach(x, z, routeAirStopWorld) {
		return true
	}
	return false
}

// routeShoreWindow is how far the shore scan looks, in cells: the box's longer
// side plus a margin, so a lamp in the middle of the box can see the sea on
// either hand rather than only the edge nearest it.
func (s *Session) routeShoreWindow(box orders.RouteRect) int {
	long, short := box.W, box.H
	if short > long {
		long, short = short, long
	}
	_ = short
	cells := int(int64(long) / int64(16<<16))
	cells += 16
	if cells < 8 {
		cells = 8
	}
	if cells > 128 {
		cells = 128
	}
	return cells
}

// routeShoreDistance is how many cells lie between a point and the nearest water
// cell, scanned in rings and capped at window. Water is a plot cell at or below
// the sea line, the same test the release uses [routeWetCell], so a lamp on a
// beach reads as a couple of cells from the sea rather than as dry land.
func (s *Session) routeShoreDistance(x, z numeric.Fixed, window int) int {
	if s == nil || s.World == nil || s.World.Plot == nil || s.World.CellW <= 0 || s.World.CellH <= 0 {
		return window
	}
	cx := int(world.WorldToCell(x))
	cz := int(world.WorldToCell(z))
	wet := func(px, pz int) bool {
		// Off the plot is not water: the map edge is not a sea wall, and counting
		// it as one would push every stop in an inland box to the middle of the
		// map.
		if px < 0 || pz < 0 || px >= int(s.World.CellW) || pz >= int(s.World.CellH) {
			return false
		}
		return s.World.Plot[pz*int(s.World.CellW)+px].Height() <= s.World.SeaLevel
	}
	for r := 1; r <= window; r++ {
		for px := cx - r; px <= cx+r; px++ {
			if wet(px, cz-r) || wet(px, cz+r) {
				return r
			}
		}
		for pz := cz - r + 1; pz <= cz+r-1; pz++ {
			if wet(cx-r, pz) || wet(cx+r, pz) {
				return r
			}
		}
	}
	return window + 1
}

// routeWetCell reports whether the plot cell under a point sits at or below the
// sea line. It reads the cell's own height rather than the interpolated one: on
// a beach the interpolation dips below the waterline a cell or two inland, and
// judging by it refused sand a piece could stand on. The cell height is the
// ground the piece would occupy.
func (s *Session) routeWetCell(x, z numeric.Fixed) bool {
	if s == nil || s.World == nil || s.World.Plot == nil || s.World.CellW <= 0 || s.World.CellH <= 0 {
		return false
	}
	cx := world.WorldToCell(x)
	cz := world.WorldToCell(z)
	if cx < 0 || cz < 0 || cx >= s.World.CellW || cz >= s.World.CellH {
		return true
	}
	h := s.World.Plot[int(cz)*int(s.World.CellW)+int(cx)].Height()
	return h <= s.World.SeaLevel
}

// routeHullTo sends a hull at its own lamp on one end of its route, and at
// nothing else. Every end of every route has a lamp: the sheet hands lanes out
// when the route is drawn and when a hull joins one [routeNumberedBerth], and
// whether that lamp can be held was settled there. A second point chosen here --
// the box centre, a rim cell pushed off by a hull, the nearest water, a cell
// beside a lamp -- is a goal that is not the lamp, and every one of them that
// lived in this function was a carrier the owner watched walk somewhere that was
// not its stop. The mover answers water, slope and footprint on the way; a hull
// that cannot stand exactly on the lamp works its box from arm range, which is
// what a hand-driven transport does [routeAtBerth].
//
// A hull already on its lamp is left alone: standing on the mark is standing on
// the mark, and an order on every pass is what made a player's own order
// unreachable behind the route's.
func (s *Session) routeHullTo(r *orders.TransportRoute, u *units.Unit, box orders.RouteRect, tick uint32, slot routeSlot) bool {
	if u == nil || r == nil {
		return false
	}
	x, z, ok := s.routeEdgeBerth(r, u, box, slot)
	if !ok {
		return false
	}
	// A mark the mover has already refused is not sent again. The first order
	// went out, the movement layer answered that it cannot get there, and that
	// answer is the end of it: a carrier that keeps re-pointing at a point it
	// will never stand on is one acknowledgement per pass and no movement, and
	// the whole load side hears it.
	if s.routeMarkRefused(u, x, z) {
		return false
	}
	if routeWithin(u.X, u.Z, x, z, routeBerthStand) {
		return false
	}
	if needsWater, _ := routeCarrierClass(u); needsWater || (u.Def != nil && u.Def.CanFly) {
		return s.routeMoveTo(u, x, z, u.Y, tick)
	}
	return s.routeMoveTo(u, x, z, s.routeGroundY(x, z), tick)
}

// routeMarkRefused reports whether this carrier has already been answered
// "cannot get there" for this mark. The mark is compared as a cell, not as a
// point: the berth is a lamp and the lamp does not move, so a carrier that was
// refused it stays refused until the boxes are redrawn.
func (s *Session) routeMarkRefused(u *units.Unit, x, z numeric.Fixed) bool {
	if s == nil || u == nil || s.routeUnreach == nil {
		return false
	}
	for _, drop := range [2]bool{false, true} {
		if !s.routeUnreach[routeBerthKey{handle: u.Handle, drop: drop}] {
			continue
		}
		if p, ok := s.routeRefusedPoint[routeBerthKey{handle: u.Handle, drop: drop}]; ok {
			if routeWithin(p[0], p[1], x, z, routeBerthStand) {
				return true
			}
		}
	}
	return false
}

// noteRouteRefusedMark records the mover's "cannot get there" against the mark
// it was given, on the end that mark belongs to.
func (s *Session) noteRouteRefusedMark(u *units.Unit, x, z numeric.Fixed) {
	if s == nil || u == nil || u.Def != nil && u.Def.CanFly {
		return
	}
	drop := false
	for i := 0; i < s.routes.Len(); i++ {
		r := s.routes.RouteAt(i)
		if r == nil || !s.routeHasMember(r, u.Handle) {
			continue
		}
		drop = routeRectDistanceTo(r.Drop, x, z) < routeRectDistanceTo(r.Load, x, z)
		break
	}
	key := routeBerthKey{handle: u.Handle, drop: drop}
	if s.routeUnreach == nil {
		s.routeUnreach = make(map[routeBerthKey]bool, 4)
	}
	s.routeUnreach[key] = true
	if s.routeRefusedPoint == nil {
		s.routeRefusedPoint = make(map[routeBerthKey][2]numeric.Fixed, 4)
	}
	s.routeRefusedPoint[key] = [2]numeric.Fixed{x, z}
}

// routeBerthTaken reports whether another carrier of this route already stands
// at (x, z), give or take a berth.
func (s *Session) routeBerthTaken(r *orders.TransportRoute, u *units.Unit, x, z numeric.Fixed) bool {
	if s.Units == nil || r == nil {
		return false
	}
	pad := numeric.Fixed(int64(routeBerthStand) * 2)
	for _, m := range r.Members {
		o := s.Units.Unit(m.Handle)
		if o == nil || o == u || o.Dying || o.Def == nil {
			continue
		}
		if !o.Def.CanLoad {
			continue
		}
		if routeWithin(x, z, o.X, o.Z, pad) {
			return true
		}
	}
	return false
}

// routeHasKeelHull reports whether any carrier on the route needs water. It is
// the one thing a beach hull looks at before taking a berth: the water side of a
// shared route belongs to the ship, and a hovercraft parked there is a ship with
// nowhere to wait.
func (s *Session) routeHasKeelHull(r *orders.TransportRoute) bool {
	if s.Units == nil || r == nil {
		return false
	}
	for _, m := range r.Members {
		u := s.Units.Unit(m.Handle)
		if u == nil || u.Def == nil {
			continue
		}
		if needsWater, _ := routeCarrierClass(u); needsWater {
			return true
		}
	}
	return false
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

// routeBerthKey names one carrier's berth on one end of a route.
type routeBerthKey struct {
	handle pool.Handle
	drop   bool
}

// routeEdgeBerth is the spot this carrier works one box from. It is written
// down when the route is drawn or a hull joins it [routeLockAllBerths] and read
// back from there; only a carrier the table has no entry for is measured here.
// routeLockAllBerths fixes where every carrier of every route stands, on both
// ends. It runs when a route is drawn, when a hull joins or leaves one, and
// when its boxes move, so the berth is a property of the route and not a search
// repeated every tick: searching on the fly let the spot follow the hull and the
// waterline, and what looked like a berth placed in the wrong place was the same
// berth being recomputed into a different one.
//
// A mark already on the edge stays where it is. The roster grows by one hull at
// a time and a carrier that has been waiting on its lamp must not walk to a new
// one because a mate joined behind it, so only a carrier the table has no mark
// for is measured; a box move clears the marks first and measures them all
// again [routeClearRouteBerths].
func (s *Session) routeLockAllBerths() {
	if s == nil || s.Units == nil {
		return
	}
	if s.routeBerths == nil {
		s.routeBerths = make(map[routeBerthKey][2]numeric.Fixed, 8)
	}
	for i := 0; i < s.routes.Len(); i++ {
		r := s.routes.RouteAt(i)
		if r == nil {
			continue
		}
		for _, m := range r.Members {
			u := s.Units.Unit(m.Handle)
			if u == nil || u.Dying || u.Owner != r.Owner || u.AllocationSerial != m.AllocSeq {
				continue
			}
			key := routeBerthKey{handle: u.Handle, drop: false}
			if _, marked := s.routeBerths[key]; !marked {
				if x, z, ok := s.routeEdgeBerthRaw(r, u, r.Load, routeSlot{}); ok {
					s.routeBerths[key] = [2]numeric.Fixed{x, z}
				}
			}
			key = routeBerthKey{handle: u.Handle, drop: true}
			if _, marked := s.routeBerths[key]; !marked {
				if x, z, ok := s.routeEdgeBerthRaw(r, u, r.Drop, routeSlot{}); ok {
					s.routeBerths[key] = [2]numeric.Fixed{x, z}
				}
			}
		}
	}
}

// routeClearRouteBerths drops every mark one route's members hold on both
// ends, so the next lock measures them again. A box move asks for this: the
// lamps of the old edge are not the lamps of the new one.
func (s *Session) routeClearRouteBerths(id uint32) {
	if s == nil || s.routeBerths == nil {
		return
	}
	r := s.routes.Route(id)
	if r == nil {
		return
	}
	for _, m := range r.Members {
		delete(s.routeBerths, routeBerthKey{handle: m.Handle, drop: false})
		delete(s.routeBerths, routeBerthKey{handle: m.Handle, drop: true})
		if s.routeStands != nil {
			delete(s.routeStands, routeBerthKey{handle: m.Handle, drop: false})
			delete(s.routeStands, routeBerthKey{handle: m.Handle, drop: true})
		}
		if s.routeStallBreaks != nil {
			delete(s.routeStallBreaks, routeBerthKey{handle: m.Handle, drop: false})
			delete(s.routeStallBreaks, routeBerthKey{handle: m.Handle, drop: true})
		}
	}
}

// routeClearMemberBerths drops one carrier's marks, both ends. The hull that
// left a route keeps no reservation, and its mates keep theirs.
func (s *Session) routeClearMemberBerths(m orders.RouteMember) {
	if s == nil || s.routeBerths == nil {
		return
	}
	delete(s.routeBerths, routeBerthKey{handle: m.Handle, drop: false})
	delete(s.routeBerths, routeBerthKey{handle: m.Handle, drop: true})
	if s.routeStands != nil {
		delete(s.routeStands, routeBerthKey{handle: m.Handle, drop: false})
		delete(s.routeStands, routeBerthKey{handle: m.Handle, drop: true})
	}
	if s.routeStallBreaks != nil {
		delete(s.routeStallBreaks, routeBerthKey{handle: m.Handle, drop: false})
		delete(s.routeStallBreaks, routeBerthKey{handle: m.Handle, drop: true})
	}
	delete(s.routeStall, m.Handle)
}

// routeDropDeadMove clears a leading auto move the mover has already answered
// with "cannot get there" and remembers which end of the route the mark was on.
//
// `0x40` is the mover's own verdict, published when the search returns an empty
// route without the goal being satisfied [04 R-PATH-01 §7][04 R-PATH-01 §9]; it
// is not a guess made here. The record is dropped so the queue head is clean,
// and the end is remembered so the dispatcher stops walking at a mark it cannot
// stand on. A mark that is refused is still a mark: the lamp stays where the
// player sees it.
func (s *Session) routeDropDeadMove(u *units.Unit, r *orders.TransportRoute, tick uint32) {
	if s == nil || u == nil || r == nil {
		return
	}
	q := orders.QueueForUnit(u)
	if q == nil || q.LenPrimary() == 0 || !q.HeadIsAuto() {
		return
	}
	n := q.Head()
	if n == nil {
		return
	}
	// Only a movement record can be a dead leg. An idle carrier sits on the
	// pump's own Standby refill, and dropping that every tick only made the
	// pump push it again: the head never became a move, the carrier never asked
	// for a goal, and the roster read it as a hull that had been given an order
	// every tick and never left. Standby is idleness, not a leg.
	if id := n.ID; id != orders.Lookup("Move_Ground") && id != orders.Lookup("VTOL_Move") {
		return
	}
	// An air leg is never judged by the grounded-goal test. The flight model
	// carries the leg inside the aircraft and holds no path request and no bound
	// ground goal, so every air record reads as dead on the second tick after it
	// was pushed: the mark was refused, rewritten to the nearest water, refused
	// again, and what the player saw was an aircraft taking off, settling and
	// taking off again over a mark that kept moving under it. A refusal that
	// quick is also what put an order on the aircraft every other tick. The air
	// leg is timed instead: the stall watch measures whether the aircraft is
	// closing on the goal and only refuses a leg that has moved it nowhere for
	// the whole window [routeWatchStall].
	if u.Def != nil && u.Def.CanFly {
		return
	}
	// Two shapes of a dead leg. The mover's own "cannot get there" is the first
	// [04 R-PATH-01 §7]. The second is a route search that published a leg the
	// follower then dropped without reaching the goal: no bound goal, no
	// pending request. A record in that state is never going to finish, and
	// holding it at the head is what made a carrier stand between its berth and
	// its box for the rest of the battle. The two ticks of grace keep a leg that
	// was pushed this pass out of the verdict -- it has not been activated yet.
	if n.Satisfied&0x40 != 0 {
		// The mover has already answered this leg with "cannot get there". The
		// leg is NOT dead, and dropping it here is what made every carrier --
		// keel, beach and plain ground alike -- stand still and snap its order
		// again and again:
		//
		// the movement layer closes exactly this leg by itself. An empty
		// publication is the one place it certifies a sealed goal, then counts
		// its dwell on that same order record and, when the dwell runs out,
		// finishes the order through the ordinary arrival -- the carrier ends up
		// at the nearest cell it can stand in and the dispatcher carries on with
		// the box from there [internal/movement unreachableCert, modern
		// dwell 90]. That certificate is per order record. Refusing the mark
		// unlinks the record, pushes a fresh copy and clears the leg book, so the
		// dwell restarts from zero on every single pass and the one mechanism
		// that would have ended the leg can never reach its 90th tick. What is
		// left is a leg re-issued forever and a carrier acknowledged aloud
		// forever, which is the "it keeps beeping and never moves" report.
		//
		// So the leg is left alone for the stall cap and given the time it asks
		// for. Only a leg that has been sitting on that answer for the whole cap
		// without moving the hull a cell is dropped and re-measured, which keeps
		// a genuinely stuck record from parking a carrier for the battle.
		// The answer is written down the moment it arrives, whether or not the
		// leg is dropped: the record is the mover's to finish, but the refusal
		// belongs to the route. Held here, it is what lets the arrival test read
		// "cannot get there and stopped" as arrived [routeArrivedOrRefused] -- and
		// what keeps routeHullTo from ordering the same lamp again while the
		// mover is still working the leg off.
		// The answer is written down the moment it arrives, whether or not the
		// leg is dropped: the record is the mover's to finish, but the refusal
		// belongs to the route. Held here, it is what lets the arrival test read
		// "cannot get there and stopped" as arrived [routeArrivedOrRefused] -- and
		// what keeps routeHullTo from ordering the same lamp again while the
		// mover is still working the leg off.
		if routeWithin(u.X, u.Z, n.GoalX, n.GoalZ, routeRefuseReach) {
			s.noteRouteRefusedMark(u, n.GoalX, n.GoalZ)
		}
		if int64(tick)-int64(n.CreationTick) < int64(routeStallMax) {
			return
		}
	} else {
		if int64(tick)-int64(n.CreationTick) < 2 {
			return
		}
		if s.Movement.HasGroundGoal(u.Handle, n) || s.Movement.HasBoundGroundGoal(u.Handle) || s.Movement.HasPathRequest(u.Handle) {
			return
		}
	}
	s.routeRefuseMark(u, r, n, tick)
}

// routeStallMark is where a carrier last stood, and when.
type routeStallMark struct {
	x, z numeric.Fixed
	tick uint32
}

// routeDropBlock is one carrier's list of pieces its drop box refused, with the
// tick the refusal stops counting. Thirty retail seconds is the same pause the
// hold clock uses, so a yard that clears keeps working and a yard that cannot
// fit the piece is not re-scanned cell by cell every tick.
type routeDropBlock map[pool.Handle]uint32

// routeDropBlockedWindow is how long one refusal stands before the piece is
// offered to the yard again.
const routeDropBlockedWindow = uint32(30 * 30)

// routeBlockDrop records that this carrier's box would not take this piece.
func (s *Session) routeBlockDrop(u *units.Unit, cargo pool.Handle, tick uint32) {
	if s == nil || u == nil || cargo == 0 {
		return
	}
	if s.routeDropBlocked == nil {
		s.routeDropBlocked = make(map[pool.Handle]routeDropBlock, 4)
	}
	b := s.routeDropBlocked[u.Handle]
	if b == nil {
		b = make(routeDropBlock, 4)
		s.routeDropBlocked[u.Handle] = b
	}
	b[cargo] = tick + routeDropBlockedWindow
}

// routeDropHeld reports whether this piece is inside a refusal window.
func (s *Session) routeDropHeld(u *units.Unit, cargo pool.Handle, tick uint32) bool {
	if s == nil || u == nil {
		return false
	}
	b := s.routeDropBlocked[u.Handle]
	if b == nil {
		return false
	}
	until, ok := b[cargo]
	if !ok {
		return false
	}
	if tick >= until {
		delete(b, cargo)
		if len(b) == 0 {
			delete(s.routeDropBlocked, u.Handle)
		}
		return false
	}
	return true
}

// routeDropHoldsAnything reports whether the hold still carries a piece this
// drop box has not been refusing: a hold of nothing but refused pieces has no
// reason to travel to the drop at all.
func (s *Session) routeDropHoldsAnything(u *units.Unit, tick uint32) bool {
	if s == nil || u == nil {
		return false
	}
	for _, h := range u.Attachment.Cargo {
		if !s.routeDropHeld(u, h, tick) {
			return true
		}
	}
	return len(u.Attachment.Cargo) == 0
}

// routeStallWindow is how long a carrier may hold a move without moving a cell
// before the route stops trusting that leg. One retail second is thirty ticks.
const routeStallWindow = uint32(30)

// routeWatchStall used to be the route's own answer to a leg the mover never
// finished: each window it saw a carrier standing still it pulled that carrier's
// leading auto move so the leg would be planned again. That pull is the bug, and
// it is not replaced by a smarter version of itself.
//
// Removing the leading auto record cancels the path request the mover owns. The
// fresh copy the route pushes in its place does not re-request one, so what the
// world is left with is a carrier that holds a bound goal, owns no path request
// and has speed zero -- the hull stands still for the rest of the battle while
// the route keeps talking to it. Measured on the two-hull case: pos 295,103,
// goal 524,460, bound=true, hasPath=false, speed=0.
//
// The owner's rule is one order per leg. The leg goes out once [routeMoveTo], the
// mover walks it and stops where it stops, and the mover itself answers "cannot
// get there" when the mark cannot be stood on. That answer is the only thing the
// route acts on, and it is read where it arrives [routeDropDeadMove] and turned
// into an arrival for a hull that has stopped at the lamp [routeArrivedOrRefused].
//
// The watch is kept as a no-op rather than deleted because its call site is the
// per-tick dispatch: what it must do from now on is nothing at all.
func (s *Session) routeWatchStall(u *units.Unit, r *orders.TransportRoute, tick uint32) {
	_, _, _ = u, r, tick
}

// routeRefuseMark handles one refused mark, once: the leg book forgets the order
// the mover would not take, so the next look measures a fresh leg at the same
// lamp instead of holding the hull in a backoff that belonged to a leg which is
// gone. The lamp itself is never rewritten from here. Whether a lamp can be held
// is settled when the LRU lanes are handed out, and a route that moves its own
// goal is exactly the "it never walked to the lamp, the mark was off" report:
// the rewritten point was in open water no lamp ever drew.
func (s *Session) routeRefuseMark(u *units.Unit, r *orders.TransportRoute, n *orders.Node, tick uint32) {
	if s == nil || u == nil || r == nil || n == nil {
		return
	}
	drop := routeRectDistanceTo(r.Drop, n.GoalX, n.GoalZ) < routeRectDistanceTo(r.Load, n.GoalX, n.GoalZ)
	key := routeBerthKey{handle: u.Handle, drop: drop}
	q := orders.QueueForUnit(u)
	// No stand-off point is kept for a refused lamp: there is only the lamp.
	if s.routeStands != nil {
		delete(s.routeStands, key)
	}
	// A new point is a new leg: the stall count and the backoff belong to the
	// point that was refused, and carrying them over holds the fresh order back
	// for up to [routeStallMax] ticks, which is a hull that creeps instead of
	// walking. The same point is the same leg, and its count is kept: dropping
	// it here handed the hull a fresh pair of attempts every time the stall watch
	// spoke, so a mark the hull never moved on was asked for again and again
	// while its own attempt cap said it was done.
	if s.routeLeg != nil {
		if last, ok := s.routeLeg[u.Handle]; ok {
			if !routeWithin(last.x, last.z, n.GoalX, n.GoalZ, numeric.Fixed(2<<20)) {
				delete(s.routeLeg, u.Handle)
			}
		}
	}
	if q != nil {
		q.DropLeadingAutoOps()
	}
}

// routeMarkMoved reports whether a candidate mark is somewhere else than the one
// the route holds: two marks inside a hull's stand-off are the same berth.
func routeMarkMoved(cur [2]numeric.Fixed, x, z numeric.Fixed) bool {
	dx, dz := cur[0]-x, cur[1]-z
	if dx < 0 {
		dx = -dx
	}
	if dz < 0 {
		dz = -dz
	}
	return dx+dz >= numeric.Fixed(routeLampPitch<<16)
}

// routeRectDistanceTo is the box's distance to a point, in world units, zero
// inside it. It only decides which end of a route a refused goal belonged to.
func routeRectDistanceTo(box orders.RouteRect, x, z numeric.Fixed) int64 {
	dx, dz := int64(0), int64(0)
	if x < box.X {
		dx = int64(box.X) - int64(x)
	} else if x > box.X+box.W {
		dx = int64(x) - int64(box.X+box.W)
	}
	if z < box.Z {
		dz = int64(box.Z) - int64(z)
	} else if z > box.Z+box.H {
		dz = int64(z) - int64(box.Z+box.H)
	}
	return dx + dz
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
	// The numbered sheet is the plan of every route, drawn by hand or staged: a
	// carrier works the lamp its lane names. There is no second plan behind it --
	// the edge berth below is the fallback for a box that yields no lamps at all.
	// The rest of the dispatcher -- reach, load, gather, drop -- reads the point
	// and is not told where it came from.
	if s != nil && r != nil && u != nil {
		if x, z, ok := s.routeNumberedBerth(r, u, box, slot); ok {
			return x, z, true
		}
	}
	if s != nil && r != nil && u != nil && s.routeBerths != nil {
		drop := routeSameBoxes(box, r.Drop) && !routeSameBoxes(box, r.Load)
		key := routeBerthKey{handle: u.Handle, drop: drop}
		// A mark the mover refused is still this carrier's mark. The refusal is
		// answered once, against the point it was refused at [routeMarkRefused];
		// withdrawing the berth instead leaves the hull with no destination at
		// all -- no order, no request, zero speed -- which is a hull parked for
		// the rest of the battle rather than one that has to be aimed again.
		if p, ok := s.routeBerths[key]; ok {
			return p[0], p[1], true
		}
	}
	return s.routeEdgeBerthRaw(r, u, box, slot)
}

func (s *Session) routeEdgeBerthRaw(r *orders.TransportRoute, u *units.Unit, box orders.RouteRect, slot routeSlot) (numeric.Fixed, numeric.Fixed, bool) {
	if s == nil || u == nil || u.Def == nil {
		return 0, 0, false
	}
	_ = slot
	needsWater, beach := routeCarrierClass(u)
	const cell = numeric.Fixed(1 << 20)
	near := routeFetchRange(u)
	// A station the box cannot reach is not a berth: the answer has to sit by
	// the rim, so a hull is never sent off down the coast to the water it could
	// find there.
	close := func(x, z numeric.Fixed) bool { return box.Near(x, z, routeBerthStand+near) }
	// A lamp a mate already stands on is taken. The roster grows one hull at a
	// time and marks already on the edge do not move [routeLockAllBerths], so a
	// newcomer has to look for a free lamp of its own instead of walking onto
	// the one its rank arithmetic would have handed it in a full roster.
	drop := r != nil && routeSameBoxes(box, r.Drop) && !routeSameBoxes(box, r.Load)
	spacedAt := func(limit numeric.Fixed) func(p [2]numeric.Fixed) bool {
		return func(p [2]numeric.Fixed) bool {
			if s.routeBerths == nil || r == nil {
				return false
			}
			for _, m := range r.Members {
				if m.Handle == u.Handle {
					continue
				}
				q, ok := s.routeBerths[routeBerthKey{handle: m.Handle, drop: drop}]
				if !ok {
					continue
				}
				dx, dz := q[0]-p[0], q[1]-p[1]
				if dx < 0 {
					dx = -dx
				}
				if dz < 0 {
					dz = -dz
				}
				if dx+dz < limit {
					return true
				}
			}
			return false
		}
	}
	// Half a pitch apart: the two marks are the same lamp.
	taken := spacedAt(numeric.Fixed(routeLampPitch << 15))
	// freeLamp walks out from the mark the roster arithmetic asked for until it
	// finds one nobody stands on, so the newcomer lands beside its mates rather
	// than on top of one. A side whose lamps are all held keeps the asked mark.
	freeLamp := func(spots [][2]numeric.Fixed, want int) int {
		if want < 0 || want >= len(spots) || !taken(spots[want]) {
			return want
		}
		for step := 1; step < len(spots); step++ {
			for _, i := range [2]int{want - step, want + step} {
				if i >= 0 && i < len(spots) && !taken(spots[i]) {
					return i
				}
			}
		}
		return want
	}
	place := func(side, rank, count int, freeOnly bool) (numeric.Fixed, numeric.Fixed, bool) {
		// THE BERTH IS A LAMP. The spots along this edge are the skin's own lamp
		// run -- same lo/hi inset, same pitch -- and a carrier parks on the lamp
		// its rank falls on. There is no second spacing rule: what the player
		// sees as a lamp is what the dispatcher hands out as a stop.
		spots := routeSideLampSpots(box, side)
		x, z := routeSideLampAt(box, side, 0)
		switch {
		case len(spots) == 0:
			// No lamp fits inside this edge: the run along it is the only mark
			// left, spaced like the lamps would have been.
			if freeOnly {
				return 0, 0, false
			}
			x, z = routeRunSpot(box, side, rank, count)
		case count <= 1:
			// One carrier takes the lamp nearest the middle of its edge. A short
			// edge carries only the two corner lamps, and of those the nearer to
			// the centre is the one a lone hull reads as "parked on this side".
			cx, cz := box.Center()
			best, bestD := 0, int64(-1)
			for i, p := range spots {
				dx, dz := int64(p[0]-cx), int64(p[1]-cz)
				if dx < 0 {
					dx = -dx
				}
				if dz < 0 {
					dz = -dz
				}
				if d := dx + dz; bestD < 0 || d < bestD {
					best, bestD = i, d
				}
			}
			best = freeLamp(spots, best)
			if freeOnly && taken(spots[best]) {
				return 0, 0, false
			}
			x, z = spots[best][0], spots[best][1]
		case count > 1 && routeSpotGap(spots) < numeric.Fixed(routeCarrierSpan(u, side))*cell:
			// The lamps on this edge are closer together than one hull is wide
			// (a short box, or a run rounded down to its two end lamps). Handing
			// neighbouring lamps to neighbouring carriers would put their hulls
			// inside each other, and the pair then spends the battle pushing
			// each other off the marks [routeRunSpot].
			if freeOnly {
				return 0, 0, false
			}
			x, z = routeRunSpot(box, side, rank, count)
		case len(spots) < count:
			// Fewer lamps than hulls: the arithmetic below would hand two
			// carriers neighbouring lamps, and their hulls are wider than the
			// gap between them -- the pair then spends the battle pushing each
			// other off the marks and neither ever stands still [routeRunSpot].
			// Keep the hull's own length as the spacing and let the run go on
			// past the corner, the way a queue of carriers lines up beside a
			// short box.
			if freeOnly {
				return 0, 0, false
			}
			x, z = routeRunSpot(box, side, rank, count)
		default:
			// A carrier is handed the free lamp of its edge nearest to where it
			// already stands, not the one its rank falls on. Rank is the order the
			// roster grew, and that order says nothing about where a hull is: three
			// hulls that join from below were handed the lamps from the top down, so
			// the last one in walked the whole edge to its mark and crossed its
			// mates on the way in. The gap is read on the edge's own axis -- z for
			// a side that runs north and south, x for one that runs east and west --
			// and rank still breaks a tie, so the sheet stays the sheet.
			i := rank * (len(spots) - 1) / (count - 1)
			tx, _ := sideTangent(side)
			best, bestD := -1, int64(0)
			for k, p := range spots {
				if taken(p) {
					continue
				}
				var d int64
				if tx == 0 {
					d = int64(p[1] - u.Z)
				} else {
					d = int64(p[0] - u.X)
				}
				if d < 0 {
					d = -d
				}
				if best < 0 || d < bestD || (d == bestD && k == i) {
					best, bestD = k, d
				}
			}
			if best < 0 {
				if freeOnly {
					return 0, 0, false
				}
				best = freeLamp(spots, i)
			}
			x, z = spots[best][0], spots[best][1]
		}
		// A mark is a berth, and a berth has to hold the hull itself: the
		// nearest water to a lamp is often the same patch of water its mate was
		// already pulled onto, and two hulls with overlapping marks spend the
		// battle pushing each other off them instead of working the box. Water
		// that leaves one hull's length clear of every mark already handed out
		// therefore wins over water that is merely nearest.
		spaced := spacedAt(numeric.Fixed(routeCarrierSpan(u, side)) * cell)
		apart := func(px, pz numeric.Fixed) bool { return spaced([2]numeric.Fixed{px, pz}) }
		if needsWater {
			if gx, gz, ok := s.routeWaterNearAvoiding(u, x, z, near, apart); ok && close(gx, gz) {
				return gx, gz, true
			}
			return 0, 0, false
		}
		// The rim itself is the mark. Pulling it onto the nearest dry cell moved
		// every berth of a class onto whichever patch of sand came first, which
		// on a shore box stacks the whole class on one spot instead of spacing it
		// along the edge the plan gave each hull. Ground, water and beach are all
		// the same to a hull that drives and floats, so only a point off the map
		// is refused.
		if s.World == nil || s.World.HeightAt(x, z) >= 0 {
			return x, z, true
		}
		if gx, gz, ok := s.routeGroundNear(x, z, near); ok && close(gx, gz) {
			return gx, gz, true
		}
		// An amphibious hull with no dry edge left waits on the water edge: a box
		// drawn over open sea has four water sides and nothing dry to stand on.
		if beach {
			if gx, gz, ok := s.routeWaterNearAvoiding(u, x, z, near, apart); ok && close(gx, gz) {
				return gx, gz, true
			}
		}
		return 0, 0, false
	}
	spread := func(index, count int, sides []int) (numeric.Fixed, numeric.Fixed, bool) {
		return s.routeSpreadBerths(box, u, sides, index, count, place)
	}
	if needsWater {
		// A keel hull works the water sides of the box, whatever their number:
		// one coast takes the whole class, two or three coasts share it in
		// proportion to their length, and a box drawn wholly inland has no berth
		// for a hull that cannot leave the sea.
		sides := s.routeMatchingSides(r, box, true, u)
		if len(sides) == 0 {
			return 0, 0, false
		}
		n, index := s.routeClassSlot(r, u, true)
		if n < 1 {
			n = 1
		}
		return spread(index, n, sides)
	}
	n, index := s.routeClassSlot(r, u, false)
	if n < 1 {
		n = 1
	}
	// A hull that swims and drives takes the box's own top and bottom edges, one
	// hull centred on each, whatever the ground under them happens to be: it
	// stands on sand and floats on sea alike, so the medium is not what picks
	// the edge. Reading the edge off the terrain is what piled a pair of them
	// onto one coast -- a box whose top edge happens to touch the water lost
	// that edge, both hulls went to the bottom one, and their marks were then
	// pulled onto the same patch of sand by the nearest-dry search. The water
	// sides a keel hull of the same route works come last, so the two classes
	// never queue for one berth.
	return spread(index, n, s.routeBeachSides(r, box))
}

// routeLampInset and routeLampPitch are the skin's lamp geometry, in world
// coordinates: the run is inset from the rim by half a lamp plus the gap, and
// two lamps stand two berths apart (one berth is 96 world units, the footprint
// of a Hulk at sixteen units a cell).
const (
	routeLampInset int64 = 12
	routeLampPitch int64 = 192
)

// routeSideLampSpots is every lamp standing along one side of a box, in world
// coordinates. It is frame.RouteLampRun asked with the skin's own inset and
// pitch, which is what makes a berth a lamp: one geometry, read by the drawing
// and by the dispatcher alike.
func routeSideLampSpots(box orders.RouteRect, side int) [][2]numeric.Fixed {
	// The lamps are the plate's own run: the skin draws them with this pitch and
	// the dispatcher takes them from the same list, so the number of lamps is a
	// property of the box's size, not of a constant here. A fourteen-cell side
	// carries its two corners, a twenty-two-cell one its corners and a midpoint;
	// a box big enough for four or five steps a side carries ten or twelve lamps
	// and the sheet's six pairs name the first six of them.
	inset, pitch := numeric.Fixed(routeLampInset<<16), numeric.Fixed(routeLampPitch<<16)
	var lo, hi numeric.Fixed
	if tx, _ := sideTangent(side); tx != 0 {
		lo, hi = box.X+inset, box.X+box.W-inset
	} else {
		lo, hi = box.Z+inset, box.Z+box.H-inset
	}
	run := frame.RouteLampRun(int64(lo), int64(hi), int64(pitch))
	out := make([][2]numeric.Fixed, 0, len(run))
	for _, v := range run {
		x, z := routeSideLampAt(box, side, numeric.Fixed(v))
		out = append(out, [2]numeric.Fixed{x, z})
	}
	return out
}

// routeSideLampAt is the world point of one lamp on a side: the position along
// the edge the run gives, and the inset from the rim the skin paints it at.
func routeSideLampAt(box orders.RouteRect, side int, along numeric.Fixed) (numeric.Fixed, numeric.Fixed) {
	inset := numeric.Fixed(routeLampInset << 16)
	switch side & 3 {
	case routeSideXMax:
		return box.X + box.W - inset, clampTo(along, box.Z, box.Z+box.H)
	case routeSideZMax:
		return clampTo(along, box.X, box.X+box.W), box.Z + box.H - inset
	case routeSideXMin:
		return box.X + inset, clampTo(along, box.Z, box.Z+box.H)
	}
	return clampTo(along, box.X, box.X+box.W), box.Z + inset
}

// routeSideLength is how many cells a side is long, the measure its share of a
// class is weighted by.
func routeSideLength(box orders.RouteRect, side int) int64 {
	const cell = numeric.Fixed(1 << 20)
	length := int64(box.W) / int64(cell)
	if side == routeSideXMax || side == routeSideXMin {
		length = int64(box.H) / int64(cell)
	}
	if length < 1 {
		length = 1
	}
	return length
}

// routeSidePlan hands each usable side its share of a class. Every usable side
// gets one hull before any side gets a second, so a box with two or three wet
// coasts puts a hull on each of them instead of stacking the whole class on the
// longest; whatever is left over is shared by side length, and its remainder
// goes to the longest side, which keeps the split a function of the box rather
// than of the order the hulls were selected in.
func routeSidePlan(count int, sides []int, box orders.RouteRect) []int {
	plan := make([]int, len(sides))
	n := len(sides)
	if count <= 0 || n == 0 {
		return plan
	}
	lengths := make([]int64, n)
	for i, side := range sides {
		lengths[i] = routeSideLength(box, side)
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return lengths[order[a]] > lengths[order[b]] })
	base := count
	if base > n {
		base = n
	}
	for i := 0; i < base; i++ {
		plan[order[i]] = 1
	}
	rest := count - base
	if rest <= 0 {
		return plan
	}
	total := int64(0)
	for i := 0; i < base; i++ {
		total += lengths[order[i]]
	}
	given := 0
	for i := 0; i < base; i++ {
		add := int(int64(rest) * lengths[order[i]] / total)
		plan[order[i]] += add
		given += add
	}
	for given < rest {
		plan[order[0]]++
		given++
	}
	return plan
}

// routeSpreadBerths places carrier index of count on the side its plan gives it,
// centred on that side. A side that cannot take its share at that spot gives the
// hull back to the other sides rather than leaving it berthed nowhere.
func (s *Session) routeSpreadBerths(box orders.RouteRect, u *units.Unit, sides []int, index, count int, place func(side, rank, count int, freeOnly bool) (numeric.Fixed, numeric.Fixed, bool)) (numeric.Fixed, numeric.Fixed, bool) {
	if len(sides) == 0 {
		return 0, 0, false
	}
	// The side a carrier works is the side it already stands beside. The plan
	// below hands a side out by rank -- the order the roster grew -- and rank says
	// nothing about where a hull is: with more than one side to work, the hull
	// standing at the bottom of the box was sent to the top side as soon as it
	// happened to be the first one in, and crossed the box to get there. The
	// offset is read on each side's own axis -- how far the carrier stands off the
	// line that side lies on -- and the nearest side takes it. The plan stays as
	// the fallback for a side that hands nothing back, and a route with one side
	// never enters here at all.
	if u != nil && len(sides) > 1 {
		ordered := make([]int, 0, len(sides))
		gaps := make(map[int]int64, len(sides))
		for _, side := range sides {
			spots := routeSideLampSpots(box, side)
			if len(spots) == 0 {
				continue
			}
			tx, _ := sideTangent(side)
			var d int64
			if tx == 0 {
				d = int64(spots[0][1] - u.Z)
			} else {
				d = int64(spots[0][0] - u.X)
			}
			if d < 0 {
				d = -d
			}
			gaps[side] = d
			ordered = append(ordered, side)
		}
		sort.SliceStable(ordered, func(a, b int) bool { return gaps[ordered[a]] < gaps[ordered[b]] })
		// A free lamp anywhere beats a mark invented on the side beside the
		// carrier: a full edge is not where a newcomer belongs while another edge
		// still has lamps nobody stands on. The sides are tried from the nearest
		// outwards, so a carrier only leaves its own edge when that edge has no
		// free lamp left.
		for _, side := range ordered {
			if x, z, ok := place(side, index, count, true); ok {
				return x, z, true
			}
		}
		if len(ordered) > 0 {
			if x, z, ok := place(ordered[0], index, count, false); ok {
				return x, z, true
			}
		}
	}
	plan := routeSidePlan(count, sides, box)
	start := 0
	for i, side := range sides {
		share := plan[i]
		if index < start+share {
			if x, z, ok := place(side, index-start, share, false); ok {
				return x, z, true
			}
			break
		}
		start += share
	}
	for _, side := range sides {
		if x, z, ok := place(side, index, count, false); ok {
			return x, z, true
		}
	}
	return 0, 0, false
}

// routeSpotGap is the smallest step between neighbouring lamps of one edge, in
// world units. One lamp is "no gap" -- nothing to crowd against.
func routeSpotGap(spots [][2]numeric.Fixed) numeric.Fixed {
	gap := numeric.Fixed(0)
	for i := 1; i < len(spots); i++ {
		dx := spots[i][0] - spots[i-1][0]
		if dx < 0 {
			dx = -dx
		}
		dz := spots[i][1] - spots[i-1][1]
		if dz < 0 {
			dz = -dz
		}
		if i == 1 || dx+dz < gap {
			gap = dx + dz
		}
	}
	return gap
}

// routeRunSpot is the rank-th mark of a run of carriers along one side, spaced
// one lamp pitch apart and centred on the side. It is what a side hands out when
// it cannot seat the whole roster on its own lamps: the spacing rule is the
// lamp's, only the run continues past the corner instead of closing up.
func routeRunSpot(box orders.RouteRect, side, rank, count int) (numeric.Fixed, numeric.Fixed) {
	cx, cz := pointOnSide(box, side, 1, 2)
	if count < 1 {
		count = 1
	}
	if rank < 0 {
		rank = 0
	}
	step := int64(routeLampPitch)
	off := int64(rank)*step - int64(count-1)*step/2
	tx, tz := sideTangent(side)
	return cx + numeric.Fixed(tx*off), cz + numeric.Fixed(tz*off)
}

// routeCarrierSpan is how much room one hull of this class takes along an edge,
// in cells.
func routeCarrierSpan(u *units.Unit, side int) int64 {
	if u == nil || u.Def == nil {
		return 8
	}
	alongX := true
	if tx, _ := sideTangent(side); tx == 0 {
		alongX = false
	}
	span := int64(u.Def.FootprintX)
	if !alongX {
		span = int64(u.Def.FootprintZ)
	}
	if span < 1 {
		span = 1
	}
	return span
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

// sideTangent is the direction a side is walked in for lane offsets. Both Z
// sides run along +X and both X sides along +Z, so two boxes that share an axis
// hand out their lanes in the same order and lanes do not mirror across the
// route.
func sideTangent(side int) (int64, int64) {
	switch side & 3 {
	case routeSideXMax, routeSideXMin:
		return 0, 1
	}
	return 1, 0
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

// routeAirDropRamp is where an aircraft sets a piece down: a lamp on the dry
// side of the drop box. A keel hull is berthed on the water side because that is
// where it can float; an aircraft has no such constraint and its cargo has the
// opposite one -- the piece has to stand up. The owner's rule is therefore the
// far side from the water, and the spot itself is the skin's lamp, exactly as a
// hull's berth is, so the pass that drops is the pass over dry land.
func (s *Session) routeAirDropRamp(r *orders.TransportRoute, u *units.Unit) (numeric.Fixed, numeric.Fixed, bool) {
	if s == nil || r == nil || u == nil {
		return 0, 0, false
	}
	// The stop is fixed the first time it is asked for and then kept, like a
	// berth: asking for "the nearest dry lamp" every tick answered with a
	// different lamp as the hull crossed the box, and a lamp at two berths pitch
	// means every cell in the box is within the arrival radius of one of them --
	// so the hold opened wherever the hull happened to be.
	if s.routeAirStops != nil {
		if p, ok := s.routeAirStops[u.Handle]; ok {
			if r.Drop.Contains(p[0], p[1]) && !s.routeWetCell(p[0], p[1]) {
				return p[0], p[1], true
			}
			delete(s.routeAirStops, u.Handle)
		}
	}
	box := r.Drop
	var bestX, bestZ numeric.Fixed
	bestShore, bestD := -1, int64(-1)
	near := routeFetchRange(u)
	window := s.routeShoreWindow(box)
	for _, side := range s.routeMatchingSides(r, box, false, u) {
		for _, p := range routeSideLampSpots(box, side) {
			// The lamp itself has to stand on land: a box drawn across the
			// waterline can hide a wet lamp on an otherwise dry edge, and the
			// piece would be released into the sea it is meant to avoid.
			if s.routeWetCell(p[0], p[1]) {
				continue
			}
			// The spot has to sit by the rim, like a berth: a lamp that fell off
			// the side it belongs to is not a stop.
			if !box.Near(p[0], p[1], routeBerthStand+near) {
				continue
			}
			// THE STOP IS THE FARTHEST LAMP FROM THE WATER, not the nearest one to
			// the hull. A box drawn on a coast has lamps within a cell or two of
			// the sea, and parking the aircraft on one of those is parking it on
			// the beach: the piece goes down in the surf. Shore distance decides;
			// the hull only breaks a tie.
			shore := s.routeShoreDistance(p[0], p[1], window)
			d := int64(p[0]-u.X)*int64(p[0]-u.X) + int64(p[1]-u.Z)*int64(p[1]-u.Z)
			if shore < bestShore || (shore == bestShore && bestD >= 0 && d >= bestD) {
				continue
			}
			bestX, bestZ, bestShore, bestD = p[0], p[1], shore, d
		}
	}
	if bestShore < 0 {
		return 0, 0, false
	}
	if s.routeAirStops == nil {
		s.routeAirStops = make(map[pool.Handle][2]numeric.Fixed, 4)
	}
	s.routeAirStops[u.Handle] = [2]numeric.Fixed{bestX, bestZ}
	return bestX, bestZ, true
}

// routeDropSpot is the cell a piece is released at. An aircraft lets its hold go
// straight down, so the cell under the hull is the answer whenever it is legal
// ground inside the drop box or within two cells of its rim: that is the piece
// appearing under the hull the player is watching. A hull over the water inside
// that box, or short of it, falls back to the dry stop it is flying at -- the
// lamp run on the far side from the water [routeAirDropRamp] -- and anything
// this refuses (a dock standing on the lamp, a box with no dry side at all)
// falls through to the box search, which ranks legal cells from the hull.
func (s *Session) routeDropSpot(u *units.Unit, r *orders.TransportRoute) (numeric.Fixed, numeric.Fixed, bool) {
	if u == nil || len(u.Attachment.Cargo) == 0 {
		return 0, 0, false
	}
	return s.routeDropSpotFor(u, r, u.Attachment.Cargo[0])
}

// routeDropSpotFor is the same question asked of one named piece, so a hold can
// set down the ones the yard fits and keep the ones it does not [routeDropEngine].
func (s *Session) routeDropSpotFor(u *units.Unit, r *orders.TransportRoute, handle pool.Handle) (numeric.Fixed, numeric.Fixed, bool) {
	if u != nil && u.Def != nil && u.Def.CanFly && len(u.Attachment.Cargo) > 0 {
		// The cell under the hull, and only that cell, and only once the hull has
		// arrived at its dry stop: the piece appears where the player is watching
		// the aircraft, so it never travels sideways, and it never appears before
		// the aircraft is there. It is not footprint-tested -- the hull is
		// standing on it, and its own footprint would refuse every one of them.
		if s.routeOverAirStop(u, r) {
			// The stop itself when the cell under the hull is wet: the lamps sit
			// inset from the rim, so a hull hovering over a stop can have a corner
			// of a wet cell beneath its centre. One cell of offset is still the
			// piece going straight down at the aircraft.
			if !s.routeWetCell(u.X, u.Z) {
				return u.X, u.Z, true
			}
			if x, z, ok := s.routeAirDropRamp(r, u); ok {
				return x, z, true
			}
			return 0, 0, false
		}
		// Nothing legal under the hull: hold the piece and keep flying at the dry
		// stop. Releasing it on the stop instead would put it down away from the
		// hull, which on screen is the hold being flung out of the plane before
		// the plane has arrived -- the one thing a vertical release may not do.
		return 0, 0, false
	}
	return s.routeUnloadSiteFor(u, r, handle)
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

// routeBeachSides is the edge pool a hull that both drives and floats works: the
// box's top and bottom edges first, so two of them stand one above and one below
// the yard rather than side by side on the coast, then the two remaining edges.
// Any edge a keel hull of the same route already works on water is dropped to
// the back, so the two classes never queue for one berth.
func (s *Session) routeBeachSides(r *orders.TransportRoute, box orders.RouteRect) []int {
	taken := map[int]bool{}
	if s.routeHasKeelHull(r) {
		for _, side := range s.routeMatchingSides(r, box, true, nil) {
			taken[side] = true
		}
	}
	pool := make([]int, 0, 4)
	for _, side := range [...]int{routeSideZMin, routeSideZMax, routeSideXMin, routeSideXMax} {
		if !taken[side] {
			pool = append(pool, side)
		}
	}
	if len(pool) == 0 {
		// Every edge is a ship's: a box drawn round open sea. Sharing is better
		// than no berth at all, and the hull's own class still spaces them.
		pool = []int{routeSideZMin, routeSideZMax, routeSideXMin, routeSideXMax}
	}
	return pool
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
	// The berth belongs to the ground the player drew, not to the table entry.
	// One carrier per route means three hulls sent on one pair of boxes are
	// three routes over the same cells: they still take three berths along its
	// edge, so their lines run side by side instead of on top of one another.
	//
	// The numbering is canonical: every route over these two boxes is walked in
	// route order, with the carrier's own route wherever its id falls -- not
	// first. Starting from the carrier's own route gave the first hull of every
	// route slot zero, which put all of them on the same mark: two hovercraft,
	// two routes over one pair of boxes, both on the top edge.
	groups := make([]*orders.TransportRoute, 0, 4)
	for i := 0; i < s.routes.Len(); i++ {
		o := s.routes.RouteAt(i)
		if o == nil || o.Owner != r.Owner {
			continue
		}
		if o == r || (routeSameBoxes(o.Load, r.Load) && routeSameBoxes(o.Drop, r.Drop)) {
			groups = append(groups, o)
		}
	}
	if len(groups) == 0 {
		groups = append(groups, r)
	}
	sort.SliceStable(groups, func(a, b int) bool { return groups[a].ID < groups[b].ID })
	// Each medium is numbered on its own, because each works a different edge: a
	// keel hull lines up along the water side of the box and a hover hull takes
	// the top and the bottom of it, so counting them together would put a hover
	// hull in a lane the water side does not have.
	for _, g := range groups {
		for _, m := range g.Members {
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
	}
	if n == 0 {
		return 1, 0
	}
	return n, index
}

// routeLaneHolds reports whether a point lies in the strip of the box the hull's
// own lane covers. The lane is the berth offset it parks on, so the pieces it
// lifts are the ones lying along its own line rather than a neighbour's.
func (s *Session) routeLaneHolds(r *orders.TransportRoute, u *units.Unit, box orders.RouteRect, x, z numeric.Fixed) bool {
	if s == nil || r == nil || u == nil {
		return true
	}
	if s.routeBerths == nil {
		return true
	}
	drop := routeSameBoxes(box, r.Drop) && !routeSameBoxes(box, r.Load)
	p, ok := s.routeBerths[routeBerthKey{handle: u.Handle, drop: drop}]
	if !ok {
		return true
	}
	// The lane is measured across the edge the hull waits on: a berth standing
	// off the left or right of the box divides the box in Z, one above or below
	// divides it in X. Lifting only from that strip is what keeps two lines from
	// reaching for the same pile from the same side.
	alongZ := p[0] < box.X || p[0] > box.X+box.W
	pos, centre := z, p[1]
	if !alongZ {
		pos, centre = x, p[0]
	}
	span := numeric.Fixed(routeCarrierSpan(u, routeSideZMin) * int64(1<<20))
	if !alongZ {
		span = numeric.Fixed(routeCarrierSpan(u, routeSideXMin) * int64(1<<20))
	}
	d := pos - centre
	if d < 0 {
		d = -d
	}
	return d <= span/2+numeric.Fixed(1<<20)
}

// routeSameBoxes reports whether two rectangles are the same patch of ground,
// within the table's one-map-pixel tolerance.
func routeSameBoxes(a, b orders.RouteRect) bool {
	const tol = numeric.Fixed(1 << 16)
	near := func(x, y numeric.Fixed) bool {
		d := x - y
		if d < 0 {
			d = -d
		}
		return d <= tol
	}
	return near(a.X, b.X) && near(a.Z, b.Z) && near(a.W, b.W) && near(a.H, b.H)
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
	return s.routeWaterNearAvoiding(u, x, z, radius, nil)
}

// routeWaterNearAvoiding is routeWaterNear with the roster in the scale: taken
// is asked of candidates that already float the hull, and only water that keeps
// clear of every mark already handed out is considered. When nothing stays
// clear it reports no berth at all, which is the caller's cue to try another
// edge rather than to stack two hulls on one patch.
func (s *Session) routeWaterNearAvoiding(u *units.Unit, x, z, radius numeric.Fixed, taken func(numeric.Fixed, numeric.Fixed) bool) (numeric.Fixed, numeric.Fixed, bool) {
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
	if taken != nil && len(cands) > 0 {
		clear := make([][2]numeric.Fixed, 0, len(cands))
		for _, p := range cands {
			if !taken(p[0], p[1]) {
				clear = append(clear, p)
			}
		}
		if len(clear) == 0 {
			// Every drop of water within reach of this edge already belongs to a
			// mate's berth, so this edge cannot seat another hull. Say no and let
			// the spread hand it to another edge: a hull squeezed in beside its
			// mate would stand in that mate's footprint forever [routeRunSpot],
			// which is worse than working the next coast.
			return 0, 0, false
		}
		cands = clear
	}
	return s.nearestBerthWater(u, cands, x, z)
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

// nearestBerthWater is nearestTo with the hull's own footprint in the scale.
//
// A cell whose centre floats in water deep enough for the hull is not yet a
// berth. The hull is a box several cells wide, and the mover tests the whole
// box: the search answers for the anchor cell only if every cell under the
// footprint is ground the hull may occupy [04 R-PATH-01 §4]. A lamp drawn on
// the rim of a shore box floats half over the bank, so the centre passes the
// water test while the cell the hull has to stand on is refused -- the search
// then stops the hull a few cells short of its mark, and the route either
// waves pieces in from where the hull stands or waits for an arrival that
// never comes. The settings preview never showed it: a staged box stands in
// open water, so every lamp it hands out is a cell the hull can occupy.
//
// Candidates the footprint test accepts are preferred, in distance order. When
// it refuses the whole set the nearest candidate is still returned: a mark the
// hull may not stand on is not a good plan, but it is a plan the dispatcher can
// react to -- its move comes back refused and the route then works from where
// the hull floats instead of waiting forever [routeDropDeadMove], while an
// empty answer here would take the lamps off the map entirely on the thin-water
// fixtures and small maps this leg is tested on.
func (s *Session) nearestBerthWater(u *units.Unit, cands [][2]numeric.Fixed, x, z numeric.Fixed) (numeric.Fixed, numeric.Fixed, bool) {
	if len(cands) == 0 {
		return 0, 0, false
	}
	best, bd := -1, int64(1)<<62
	fallback, fd := -1, int64(1)<<62
	for i, p := range cands {
		dx, dz := int64(p[0])-int64(x), int64(p[1])-int64(z)
		d := dx*dx + dz*dz
		if d < fd {
			fd, fallback = d, i
		}
		if !s.routeBerthFits(u, p[0], p[1]) {
			continue
		}
		if d < bd {
			bd, best = d, i
		}
	}
	if best >= 0 {
		return cands[best][0], cands[best][1], true
	}
	// Every candidate is too shallow or too steep for the footprint, which a sea
	// a hull's own length wide can be without the berth being wrong: the water
	// the box sits in has already been measured against the hull's draft above,
	// so the nearest of it still stands. Whether the mover can actually hold the
	// mark is answered where it matters -- a leg that does not move a cell is
	// refused there and the mark is re-asked [routeWatchStall].
	return cands[fallback][0], cands[fallback][1], true
}

// routeBerthFits reports whether the mover would accept the anchor cell at
// (x, z) for this hull: the same footprint test the path search applies to a
// goal cell, asked of the berth before it is handed out.
func (s *Session) routeBerthFits(u *units.Unit, x, z numeric.Fixed) bool {
	if s == nil || s.Movement == nil || u == nil {
		return true
	}
	return s.Movement.IsGoalCellPassable(u.Handle, path.Cell{X: world.WorldToCell(x), Z: world.WorldToCell(z)})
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
	const cell = int64(1 << 20)
	// The drop box is a yard, and a piece leaving it clears it the way a factory
	// pushes a finished product off its own: the walk starts at twenty-four of
	// the yard's widths and keeps going out to twice that
	// [construction findKickoutDestination], measured from the middle of the
	// box. That function counts in eighths of a cell, so twenty-four widths is
	// three cell-widths per width of the box here.
	cx, cz := box.Center()
	// The yard here is the carrier, not the rectangle: a delivery is cleared the
	// way a factory clears a finished product, three of the carrier's own widths
	// out [construction findKickoutDestination]. Measured off the drop box it
	// walked three box-widths, which on a wide yard is off the screen.
	width := int64(4)
	if from != nil && from.Def != nil {
		width = int64(from.Def.FootprintX)
		if w := int64(from.Def.FootprintZ); w > width {
			width = w
		}
	}
	nominal := 3 * width
	if nominal > 20 {
		nominal = 20
	}
	if nominal < 8 {
		nominal = 8
	}
	// Away from the hull first, then round the circle either way: the piece
	// leaves the side it was set down on instead of walking back through the
	// box to the far rim.
	dx, dz := int64(0), int64(0)
	if from != nil {
		dx, dz = int64(c.X)-int64(from.X), int64(c.Z)-int64(from.Z)
	}
	if dx == 0 && dz == 0 {
		dx, dz = int64(c.X)-int64(cx), int64(c.Z)-int64(cz)
	}
	base := numeric.Atan2Radians(float64(dz), float64(dx))
	// A box too hemmed in for the factory distance steps down rather than
	// parking on the rim: half, a quarter, then the plain outside-the-box walk.
	radii := []int64{nominal, nominal / 2, nominal / 4, 12, 6}
	for _, r0 := range radii {
		if r0 < 4 {
			continue
		}
		clear := numeric.Fixed(r0 * cell)
		for r := r0; r <= 2*r0; r++ {
			rf := float64(r)
			step := 1.0 / rf
			if step < 0.02 {
				step = 0.02
			}
			for off := 0.0; off <= routeFleePi; off += step {
				for _, sign := range [...]float64{-1, 1} {
					ang := base + sign*off
					ox := numeric.TruncateFloat64ToInt64(rf * float64(numeric.CosRadians(ang)))
					oz := numeric.TruncateFloat64ToInt64(rf * float64(numeric.SinRadians(ang)))
					gx := cx + numeric.Fixed(ox*cell)
					gz := cz + numeric.Fixed(oz*cell)
					if box.Near(gx, gz, clear) {
						continue
					}
					if !s.routeDry(gx, gz) {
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
		}
	}
	return 0, 0, false
}

// routeFleePi is a half turn: the walk-out searches one side of a ray at a time.
const routeFleePi = 3.14159265358979323846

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

// routeDroppedPiece is one piece a route set down and has not yet seen leave the
// drop box: the route it belongs to and the tick it landed on.
type routeDroppedPiece struct {
	route uint32
	tick  uint32
}

// routeFleeRetryTicks bounds how long a landed piece is swept for. Thirty
// seconds is the same window a partial hold waits before it sails: a piece that
// has not cleared the box by then has no ground to clear it onto, and asking
// again every other second forever would only churn its order queue.
const routeFleeRetryTicks = 900

// routeSweepYard re-asks the walk-out for every piece this route set down that
// is still standing in the drop box. The first ask happens on the landing tick,
// when the box is at its emptiest and the answer is cheapest; a piece that had
// no legal cell then stays inside the yard for good, and the next crossing sets
// its hold down on top of it. The sweep is what turns "walk out" into something
// that actually happened, without touching anything the route did not drop.
func (s *Session) routeSweepYard(r *orders.TransportRoute, tick uint32) {
	if r == nil || s.Units == nil || len(s.routeDropped) == 0 {
		return
	}
	for h, rec := range s.routeDropped {
		if rec.route != r.ID {
			continue
		}
		c := s.Units.Unit(h)
		if c == nil || c.Dying || c.Attachment.Carrier != 0 {
			delete(s.routeDropped, h)
			continue
		}
		// Out of the box is done; so is a piece that has had its window. Neither
		// one is this route's business any more.
		if !r.Drop.Contains(c.X, c.Z) || tick-rec.tick > routeFleeRetryTicks {
			delete(s.routeDropped, h)
			continue
		}
		if !c.Def.CanMove {
			delete(s.routeDropped, h)
			continue
		}
		// Still walking to the mark it was given: leave it alone. Re-issuing every
		// few seconds would replace its own approach record and it would never
		// arrive.
		//
		// The mark this sweep hands out is itself an automatic record
		// [orders.KickoutRewrite flags it], so reading HeadIsAuto as "nobody is
		// walking" made the exception swallow its own order: the piece was
		// rewritten on the very next tick, and the one after that, and the sweep
		// meant to clear the box re-issued a move forever while every piece stood
		// still. What matters is whether a move is in front of the piece and has
		// not finished, not who wrote it.
		if q := orders.QueueOfUnit(c); q != nil {
			if head := q.Head(); head != nil && head.MoveState != orders.MoveArrived {
				continue
			}
		}
		gx, gz, ok := s.routeFleeGoal(c, r.Drop, s.routeNearestCarrier(r, c), nil)
		if !ok {
			continue
		}
		if orders.KickoutRewrite(c, gx, s.routeGroundY(gx, gz), gz, tick, false) {
			s.routeDropped[h] = routeDroppedPiece{route: r.ID, tick: rec.tick}
		}
	}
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

// routePickDeadline is how long the dispatcher waits for a script to perform
// the attach it was asked for, and routePickTries how many times the ask is
// repeated before the piece is released. Retail's Ground_Pickup carries the
// same shape: it fires the callback, stamps a deadline and retries a bounded
// number of times before the order fails [04 R-AIR-01 §9].
const (
	routePickDeadline uint32 = 15
	routePickTries    uint8  = 3
)

// routePickWait is one script hand-off in flight: the callback name, the piece
// that was offered, and the hold size when the offer was made -- the size is
// what proves the attach happened, since the callback's own return value says
// nothing about the deck.
type routePickWait struct {
	pickup string
	cargo  pool.Handle
	base   int
	until  uint32
	tries  uint8
}

// routeScriptPair returns the pickup and unload callback names a carrier's
// script answers, taken as a pair. A TA:ESC carrier answers
// TransportPickup2/TransportDrop2 -- its own fast pair, called by the ESC
// engine patch, not by retail's 40-name table -- and a stock one answers
// TransportPickup on the way in and TransportDrop on the way out. A script with
// only one of a pair is not treated as a fast carrier: half a pair cannot lift
// and set down without falling back to the other pair mid-trip
// [04 R-AIR-01 §9].
//
// The set-down name is read as `TransportUnload` and nothing else. Pairing on
// `TransportDrop` was tried and reverted: retail and Mayhem transports do
// register `TransportDrop`, and pairing on it did put every transport on the
// script's deck -- and with it the script's own attach, which this build has
// never driven in production. Pieces lifted that way exploded on the way in and
// transports across the board stopped behaving, so the pair stays as it was. The
// runaway deck that started all this is answered by reject 3 of the nine
// [movement.CanTransport] instead, which the engine path honours on its own
// [routeDeckFull].
func routeScriptPair(u *units.Unit) (pickup, unload string, ok bool) {
	b := u.COBBinding()
	if b == nil || b.Program == nil {
		return "", "", false
	}
	_, fastPick := b.Program.Scripts["TransportPickup2"]
	_, fastDrop := b.Program.Scripts["TransportDrop2"]
	if fastPick && fastDrop {
		return "TransportPickup2", "TransportDrop2", true
	}
	_, pick := b.Program.Scripts["TransportPickup"]
	_, drop := b.Program.Scripts["TransportUnload"]
	if pick && drop {
		return "TransportPickup", "TransportUnload", true
	}
	return "", "", false
}

// routeAttachBatch moves one piece onto the carrier's deck.
//
// The deck is one number, content.UnitDef.TransportCountLimit -- the larger of
// `transportmaxunits` and `transportcapacity` -- and it bounds both kinds of
// carrier:
//   - A FLYING carrier takes its piece by engine and one piece a trip, because
//     the load executor refuses a second piece onto a hold that is not empty
//     [04 §10.2]. No stock single-piece aircraft script answers a pickup
//     callback at all -- ARMATLAS and CORVALK carry zero attach-unit opcodes.
//   - A GROUND or WATER carrier's deck belongs to its script: retail fires
//     `TransportPickup` and waits for the COB attach opcode, whose shared
//     commit tests only liveness and ownership, never a count or a size
//     [04 R-AIR-01 §9][04 R-COB-03 §5]. A script with no count of its own
//     therefore never fills, which is why the limit is asked here as well.
//     CORTSHIP declares 24 through `transportmaxunits` and the hull really
//     holds 24.
func (s *Session) routeAttachBatch(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	if s.Units == nil || u.Def == nil || !u.Def.CanLoad {
		return false
	}
	// The hold's own ceiling, on both paths: a script asked for one piece too
	// many is the same runaway as the engine linking one too many.
	if !routeHoldOpen(u) {
		return false
	}
	if u.Def.CanFly {
		return s.routeAttachFly(u, r, tick)
	}
	if wait, ok := s.routePickWait[u.Handle]; ok {
		return s.routePickupWait(u, r, tick, wait)
	}
	pickup, _, ok := routeScriptPair(u)
	if !ok {
		// No script answers a pickup callback. Retail's ground path could not
		// lift such a carrier at all -- `Ground_Pickup` only fires the callback
		// and waits -- so the Fast branch takes the deck by engine rather than
		// leave the box unserved, and the hold is whatever the engine can link
		// in one pass.
		return s.routeAttachEngine(u, r, tick)
	}
	candidate := s.routeNextLoad(r, u, true)
	if candidate == nil {
		if len(u.Attachment.Cargo) > 0 && routeDeckFull(u) {
			s.routeHoldFullMark(u.Handle)
		}
		return false
	}
	// No reach test here. routeNextLoad already answers the only two
	// candidates a hull may take -- one standing in the load box, or one
	// standing inside its own arm -- and a second distance check here broke
	// the box case: a hull berthed beside the box lifts what is in the box,
	// which is the whole point of stopping at a berth.
	s.claimRouteCargo(candidate.Handle, r.ID)
	if s.routePickWait == nil {
		s.routePickWait = make(map[pool.Handle]routePickWait, 4)
	}
	s.routePickWait[u.Handle] = routePickWait{
		pickup: pickup,
		cargo:  candidate.Handle,
		base:   len(u.Attachment.Cargo),
		until:  tick + routePickDeadline,
		tries:  1,
	}
	s.fireRoutePickup(u, pickup, candidate.Handle)
	return true
}

// fireRoutePickup asks a carrier's script to attach cargo. The identity rides
// the callback's stack as its one argument; the script then performs the attach
// itself, with the piece and mode it authored [04 R-AIR-01 §9].
func (s *Session) fireRoutePickup(u *units.Unit, name string, cargo pool.Handle) {
	b := u.COBBinding()
	if b == nil || b.Callbacks == nil {
		return
	}
	b.Callbacks.DeferredWake(name, []int32{int32(cargo)}, nil)
}

// routePickupWait advances a hand-off already in flight. It reports whether the
// carrier is still busy with this lift, which is what keeps it at the box: a
// hull that walked away mid-attach would leave the script's arm attached to
// nothing.
func (s *Session) routePickupWait(u *units.Unit, r *orders.TransportRoute, tick uint32, wait routePickWait) bool {
	// The hold grew: the script attached, and the visit clock starts here -- it
	// is measured from the first piece of the visit, not from the berth.
	if len(u.Attachment.Cargo) > wait.base {
		delete(s.routePickWait, u.Handle)
		// The script lifted it, so the reservation has done its job: the piece is
		// aboard, and the carrier it rides is what stops a second route from
		// scanning it. A claim kept past the lift is a piece the whole route stops
		// seeing the moment the owner sets it down by hand.
		s.releaseRouteCargo(wait.cargo)
		s.routeHoldClock(u, tick)
		s.noteRouteState(r.ID, frame.TransportRouteLoading)
		return true
	}
	// The piece left the world or was taken by another carrier: the ask has no
	// answer left to wait for.
	if c := s.Units.Unit(wait.cargo); c == nil || c.Dying || c.Attachment.Carrier != 0 {
		s.releaseRouteCargo(wait.cargo)
		delete(s.routePickWait, u.Handle)
		return false
	}
	if tick < wait.until {
		return true
	}
	if wait.tries >= routePickTries {
		// The script never attached it. Retail's deadline runs out the same way:
		// the pickup fails and the carrier moves on rather than holding the box
		// for a piece nothing will lift [04 R-AIR-01 §9]. The piece is refused
		// for this hull as well: a full deck answers every ask the same way, and
		// without the note the hull asks again the next tick and the box fills
		// with pieces nothing lifts.
		s.routeRefuse(u.Handle, wait.cargo, tick)
		// A script that will not take one more piece while the hold already
		// carries freight is full. On an empty hold the refusal is about that
		// piece, and only that piece is written off: locking an empty hull out
		// of loading is how a route stopped working altogether.
		if len(u.Attachment.Cargo) > 0 {
			s.routeHoldFullMark(u.Handle)
		}
		s.releaseRouteCargo(wait.cargo)
		delete(s.routePickWait, u.Handle)
		return false
	}
	wait.tries++
	wait.until = tick + routePickDeadline
	s.routePickWait[u.Handle] = wait
	s.fireRoutePickup(u, wait.pickup, wait.cargo)
	return true
}

// routeOverheadWorld is how near an aircraft has to be over a piece before the
// hold closes on it: retail's horizontal arrival radius for the pickup's follow
// leg, `0x30` world units -- three cells -- which is where the carrier's own
// follow command stops [04 §10.2 VTOL_Pickup phase 1, "full cruisealt altitude
// offset and horizontal arrival radius 0x30"]. A tighter ring than the radius
// the flight model itself stops at is a ring a cruising hull overshoots between
// two ticks, and a hull that overshoots has to turn back for another run.
const routeOverheadWorld = numeric.Fixed(0x30 << 16)

// routeChaseRec is one aircraft's locked mark.
type routeChaseRec struct {
	cargo pool.Handle
	dist2 int64 // squared distance last tick, 0 before the first tick
}

// routeAttachFly lifts pieces from an aircraft. Retail's VTOL pickup follows the
// piece and links it only there [04 §10.2 VTOL_Pickup phase 1]; the Fast branch
// keeps the pass and drops the retail deadlines, so the hull flies at the piece,
// takes it as it goes over, and carries on.
//
// Two things make the pass finish. The ring is the radius the flight model
// itself stops at, not a tighter one the hull would overshoot. And an aircraft
// that finds itself past the piece -- inside twice the ring and opening the
// range again -- takes it instead of turning back, which is what "flew over it"
// means. The mark is locked while the run is on, so a box full of drifting
// pieces cannot make the hull pick a new target every tick.
func (s *Session) routeAttachFly(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	if !routeHoldOpen(u) {
		delete(s.routeChase, u.Handle)
		return false
	}
	rec, tracked := s.routeChase[u.Handle]
	var candidate *units.Unit
	if tracked {
		if c := s.Units.Unit(rec.cargo); c != nil && !c.Dying && c.Attachment.Carrier == 0 {
			candidate = c
		}
	}
	if candidate == nil {
		if candidate = s.routeNextLoad(r, u, true); candidate == nil {
			delete(s.routeChase, u.Handle)
			return false
		}
		rec = routeChaseRec{cargo: candidate.Handle}
		tracked = false
	}
	dx := int64(candidate.X) - int64(u.X)
	dz := int64(candidate.Z) - int64(u.Z)
	d2 := dx*dx + dz*dz
	over := int64(routeOverheadWorld)
	ring := 2 * over
	if d2 > over*over {
		if tracked && rec.dist2 > 0 && d2 <= ring*ring && d2 > rec.dist2 {
			// Through the pass: close it here rather than fly back for a
			// second run.
			delete(s.routeChase, u.Handle)
			return s.routeAttachEngine(u, r, tick)
		}
		rec.dist2 = d2
		if s.routeChase == nil {
			s.routeChase = make(map[pool.Handle]routeChaseRec, 4)
		}
		s.routeChase[u.Handle] = rec
		s.noteRouteState(r.ID, frame.TransportRouteLoading)
		return s.routeMoveTo(u, candidate.X, candidate.Z, u.Y, tick)
	}
	delete(s.routeChase, u.Handle)
	return s.routeAttachEngine(u, r, tick)
}

// The fast leg hands a piece over in a single tick and has no arm swing to show
// for it, so the hand-over is marked with a retail effect entry played at the
// piece's feet: the burst it disappears into when it is lifted, and the one it
// appears out of when it is set down. The attach/detach opcodes author no
// explosion of their own, so the two names live here, once, and every hull and
// both directions read them from this table [DESIGN_TRANSPORT_ROUTES §5].
//
// The defaults are the small entries on purpose. Measured in anims/fx.gaf the
// candidates span: Explode5 19x19 px, Explode4 31x18, smoke 1 21x19, smoke 2
// 25x23, alfboom1 123x49, alfboom2 126x53, Explosion/Explode3 51x34. The last
// four are hull-death sized and would cover the piece they are supposed to
// reveal; the artifact the hull leaves on screen has to stay smaller than the
// piece leaving or arriving in it.
const (
	routeTransportLoadBurstArt = "Explode5"
	routeTransportDropBurstArt = "Explode5"
)

// routeTransportBurst admits one authored burst at a point. It goes through the
// same fixed-pool admission debris impacts already use, so the entry's own frame
// holds are read from compiled content and no duration is invented here: a host
// without the bank draws nothing rather than holding a static first frame.
func (s *Session) routeTransportBurst(tick uint32, art string, x, y, z numeric.Fixed) {
	if s == nil || art == "" || s.ensurePublicationState() == nil || s.publication.effects == nil {
		return
	}
	s.publication.effects.Admit(tick, frame.Event{
		Kind:    frame.KindExplosion,
		Tick:    tick,
		Graphic: art,
		AssetID: content.DefaultEffectBank,
		X:       x, Y: y, Z: z,
	})
}

func (s *Session) routeAttachEngine(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	commit := sessionTransportCommit{s: s}
	attached := 0
	for routeHoldOpen(u) {
		candidate := s.routeNextLoad(r, u, true)
		if candidate == nil {
			// The deck is why the scan came back empty: nothing more fits, so
			// this visit is done and the hold leaves rather than stand on the
			// lamp with a full deck [routeDeckFull]. An empty deck with no
			// candidate is the box being empty, which is not a reason to go.
			if len(u.Attachment.Cargo) > 0 && routeDeckFull(u) {
				s.routeHoldFullMark(u.Handle)
			}
			break
		}
		s.claimRouteCargo(candidate.Handle, r.ID)
		// The attach rewrites the piece's position onto the carrier in place, so
		// the burst is aimed at the cell it was lifted from before the call, not
		// at the hull it rides after it.
		liftX, liftY, liftZ := candidate.X, candidate.Y, candidate.Z
		if !commit.AttachCargo(u.Handle, candidate.Handle) {
			// The deck is full (or the piece is not this script's freight):
			// remember it so neither the scan nor the gather asks for it again
			// on this visit.
			s.routeRefuse(u.Handle, candidate.Handle, tick)
			if len(u.Attachment.Cargo) > 0 {
				s.routeHoldFullMark(u.Handle)
			}
			s.releaseRouteCargo(candidate.Handle)
			break
		}
		s.routeTransportBurst(tick, routeTransportLoadBurstArt, liftX, liftY, liftZ)
		// The reservation is spent the moment the piece is aboard: what keeps it
		// from being scanned again is the carrier it now rides, not a claim in the
		// route table. A claim left behind outlives the ride -- the owner unloads
		// the piece by hand, it stands on the ground, and every route still reads
		// it as promised to a job that ended, so no hull will lift it again. That
		// is what a commander put down out of a carrier looked like: one unit the
		// whole route had stopped seeing.
		s.releaseRouteCargo(candidate.Handle)
		attached++
	}
	if attached == 0 {
		return false
	}
	// The engine made the linkage, so a hull whose script owns the arm has not
	// moved yet. Ask it once for this visit; a hull that performs its own attach
	// is not asked twice (transport_anim.go).
	s.playCarrierDemo(u, true, tick)
	s.routeHoldClock(u, tick)
	s.noteRouteState(r.ID, frame.TransportRouteLoading)
	return true
}

// routeHoldExpired reports whether the load end's wait has run out. The wait
// starts when the hull takes its place and is stamped again by every piece it
// lifts, so the question is only whether anything arrived inside the window --
// an empty hold that was given nothing times out the same as a half hold, which
// is what keeps a hull from standing beside an empty box for the rest of the
// battle.
func (s *Session) routeHoldExpired(u *units.Unit, tick uint32) bool {
	if s == nil || u == nil {
		return true
	}
	at, ok := s.routeHoldAt[u.Handle]
	if !ok {
		return false
	}
	return tick-at >= routeHoldTimeout
}

// routeHoldBegin opens a visit's wait the moment a hull stands on its load lamp.
// Only the first call of a visit counts: the clock is restarted by each piece
// lifted [routeHoldClock], and a hull that keeps standing here does not restart
// its own window by standing.
func (s *Session) routeHoldBegin(u *units.Unit, tick uint32) {
	if s == nil || u == nil {
		return
	}
	if s.routeHoldAt == nil {
		s.routeHoldAt = make(map[pool.Handle]uint32, 4)
	}
	if _, ok := s.routeHoldAt[u.Handle]; ok {
		return
	}
	s.routeHoldAt[u.Handle] = tick
}

// routeHoldClock stamps the first piece of a visit, which is what the wait
// before the drop is measured from.
func (s *Session) routeHoldClock(u *units.Unit, tick uint32) {
	if s.routeHoldAt == nil {
		s.routeHoldAt = make(map[pool.Handle]uint32, 4)
	}
	// Restarted by every piece lifted, not stamped once per visit: the pause is
	// how long the hull waits for the NEXT piece, so a box that keeps handing it
	// freight keeps it loading, and the wait begins again the moment a lift
	// succeeds.
	s.routeHoldAt[u.Handle] = tick
}

// routeDropWait is one unload hand-off in flight: the callback name and the
// hold as it stood when the ask was made. What lands is read off the list that
// shrank, and where it lands is the script's own choice -- retail's
// `Ground_Unload` fires the callback and the script detaches; it never walks the
// cargo out itself [04 R-AIR-01 §9].
type routeDropWait struct {
	unload string
	base   []pool.Handle
	until  uint32
	tries  uint8
}

// routeDropBatch sets a piece down.
//
// A flying carrier's cargo is released by engine, one piece per trip because
// its empty-hold gate never let it take a second [04 §10.2]. A ground or water
// carrier hands each piece to its own unload callback and waits for the script
// to detach it; the spot is whatever the script picks, which is what makes the
// carrier's own flash-and-smoke read on screen.
func (s *Session) routeDropBatch(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	if s.Units == nil || u.Def == nil {
		return false
	}
	if u.Def.CanFly {
		return s.routeDropEngine(u, r, tick)
	}
	if wait, ok := s.routeDropWait[u.Handle]; ok {
		return s.routeUnloadWait(u, r, tick, wait)
	}
	_, unload, ok := routeScriptPair(u)
	if !ok {
		// No script answers an unload callback: retail's ground path could not
		// set this carrier's cargo down at all, so the Fast branch releases it by
		// engine rather than leave a full hold at sea.
		return s.routeDropEngine(u, r, tick)
	}
	if len(u.Attachment.Cargo) == 0 {
		return false
	}
	if s.routeDropWait == nil {
		s.routeDropWait = make(map[pool.Handle]routeDropWait, 4)
	}
	s.routeDropWait[u.Handle] = routeDropWait{
		unload: unload,
		base:   append([]pool.Handle(nil), u.Attachment.Cargo...),
		until:  tick + routePickDeadline,
		tries:  1,
	}
	s.fireRoutePickup(u, unload, u.Attachment.Cargo[0])
	s.noteRouteState(r.ID, frame.TransportRouteUnloading)
	return true
}

// routeUnloadWait advances a set-down in flight. It reports whether the carrier
// is still busy with it: a hull that drove off mid-drop would leave the script's
// arm holding a piece over open water.
func (s *Session) routeUnloadWait(u *units.Unit, r *orders.TransportRoute, tick uint32, wait routeDropWait) bool {
	if len(u.Attachment.Cargo) < len(wait.base) {
		landed := routeShrank(wait.base, u.Attachment.Cargo)
		delete(s.routeDropWait, u.Handle)
		// Walk the pieces straight out, away from the hull, in the tick they
		// land: the drop box never fills with its own deliveries.
		s.routeSendAway(landed, u, r, tick)
		if s.routeDropped == nil {
			s.routeDropped = make(map[pool.Handle]routeDroppedPiece, 8)
		}
		for _, h := range landed {
			s.routeDropped[h] = routeDroppedPiece{route: r.ID, tick: tick}
		}
		if len(u.Attachment.Cargo) == 0 {
			// This visit's hold is delivered: the wait clock restarts at the next
			// lift.
			delete(s.routeHoldAt, u.Handle)
		}
		s.noteRouteState(r.ID, frame.TransportRouteUnloading)
		return true
	}
	if tick < wait.until {
		return true
	}
	if wait.tries >= routePickTries {
		// The script never detached it. Rather than hold the route on a piece
		// nothing will set down, the engine releases what is left the way it
		// releases a scriptless carrier [04 R-AIR-01 §9].
		delete(s.routeDropWait, u.Handle)
		return s.routeDropEngine(u, r, tick)
	}
	wait.tries++
	wait.until = tick + routePickDeadline
	s.routeDropWait[u.Handle] = wait
	if len(u.Attachment.Cargo) > 0 {
		s.fireRoutePickup(u, wait.unload, u.Attachment.Cargo[0])
	}
	return true
}

// routeShrank lists the pieces of before that the hold no longer carries.
func routeShrank(before, after []pool.Handle) []pool.Handle {
	if len(before) == 0 {
		return nil
	}
	seen := make(map[pool.Handle]struct{}, len(after))
	for _, h := range after {
		seen[h] = struct{}{}
	}
	out := make([]pool.Handle, 0, len(before))
	for _, h := range before {
		if _, ok := seen[h]; !ok {
			out = append(out, h)
		}
	}
	return out
}

// routeDropEngine sets the hold down in one pass, one piece at a time, each on
// its own legal cell. The first piece with no cell ends the pass: the rest stay
// aboard and the route reports why.
func (s *Session) routeDropEngine(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	commit := sessionTransportCommit{s: s}
	dropped := 0
	var landed []pool.Handle
	// Every piece in the hold is offered to the yard, not just the head of the
	// list: one piece the box cannot fit -- a commander's footprint against a
	// yard already filled by its own deliveries -- used to stop the whole hold
	// where it stood, and the hull then sat at the drop for the rest of the
	// battle with cargo it would never put down.
	for _, handle := range append([]pool.Handle(nil), u.Attachment.Cargo...) {
		if s.routeDropHeld(u, handle, tick) {
			continue
		}
		cargo := s.Units.Unit(handle)
		if cargo == nil || cargo.Dying {
			continue
		}
		if cargo.Attachment.Carrier != u.Handle {
			// No longer aboard: the script or the player took it. Not this
			// visit's freight and not a refusal either.
			continue
		}
		x, z, ok := s.routeDropSpotFor(u, r, cargo.Handle)
		if !ok {
			s.routeBlockDrop(u, cargo.Handle, tick)
			continue
		}
		if !commit.DetachCargo(u.Handle, cargo.Handle, x, z) {
			s.routeBlockDrop(u, cargo.Handle, tick)
			continue
		}
		// The piece is already standing on the cell it was set down on, so its own
		// position is the feet the burst belongs at.
		s.routeTransportBurst(tick, routeTransportDropBurstArt, cargo.X, cargo.Y, cargo.Z)
		landed = append(landed, cargo.Handle)
		dropped++
	}
	if dropped == 0 {
		return false
	}
	// The pieces that did land are no longer refused anywhere: a yard that took
	// one of them has room to take the next.
	for _, h := range landed {
		if b := s.routeDropBlocked[u.Handle]; b != nil {
			delete(b, h)
		}
	}
	// This visit's hold is delivered: the wait clock restarts at the next lift,
	// and the aircraft picks its stop afresh on the way back.
	delete(s.routeHoldAt, u.Handle)
	delete(s.routeAirStops, u.Handle)
	// Walk the pieces straight out, away from the hull, in the same tick they
	// land: the drop box never fills with its own deliveries, and no piece is
	// left standing where the next hold has to go.
	s.routeSendAway(landed, u, r, tick)
	// Book the ones that landed so the yard can be swept again: a piece with no
	// legal cell at this tick had nowhere to go and simply stayed where it was
	// put, which reads from outside as two pieces the route never drove off.
	if s.routeDropped == nil {
		s.routeDropped = make(map[pool.Handle]routeDroppedPiece, 8)
	}
	for _, h := range landed {
		s.routeDropped[h] = routeDroppedPiece{route: r.ID, tick: tick}
	}
	// The pieces are off the hull and the yard walk starts here; a hull whose
	// script owns the set-down artwork has still not moved, so ask it once for
	// this visit (transport_anim.go).
	s.playCarrierDemo(u, false, tick)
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
		if c.Def != nil && c.Def.CanLoad {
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
		// Nothing is waved in that this hull already failed to lift: a full deck
		// refuses every piece the same way, and calling them in only walks the
		// box full of cargo that will never move.
		if s.routeRefusedBy(u.Handle, c.Handle) {
			return
		}
		gx, gz := gatherGoal(c, u, r.Load)
		// A piece already standing on its own mark is not waved at again. It
		// arrives, its move record retires, the queue goes empty -- and without
		// this test the next pass handed it the same walk it had just finished,
		// every tick, for as long as the box stayed open. That is one order and
		// one acknowledgement per piece per tick under a hull that is still
		// loading: the whole load side chattered and not one piece moved.
		if routeWithin(c.X, c.Z, gx, gz, routeBerthStand) {
			return
		}
		if s.routeWalkingTo(c, u, r.Load) {
			return
		}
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

// routeLeg is one order the route gave a carrier: where it was sent, when, and
// where the carrier stood at that moment.
type routeLeg struct {
	x, z   numeric.Fixed
	tick   uint32
	dist   int64 // squared distance to the goal when this leg was last fed
	stalls int   // times this leg was re-asked without closing on it
	fromX  numeric.Fixed
	fromZ  numeric.Fixed
}

// routeRetryLeg is the shortest gap between two copies of one leg. It is a guard
// against stacking copies on a mover that has not yet taken the last one up, not
// a wait: whether the leg is re-issued is decided by the mover's own path
// request [routeMoveTo], and a carrier with a live request is never re-asked.
const routeRetryLeg uint32 = 2

// routeStallMax bounds the backoff below.
const routeStallMax uint32 = 120

// routeStallBackoff is how long a leg that is not closing on its goal is left
// alone before it is asked for again: the stall window the first time, then
// doubling to a cap. The first re-ask is what recovers a leg the mover let go
// of; the doubling is what keeps a mark nothing can reach -- a hull refused its
// berth, a piece walled off from the box -- from putting an order, and the
// carrier's acknowledgement with it, on the field once a second for the rest of
// the battle. A leg that closes, or a goal that changes, still goes out at once.
func routeStallBackoff(stalls int) uint32 {
	w := routeStallWindow
	for i := 0; i < stalls && w < routeStallMax; i++ {
		w <<= 1
	}
	if w > routeStallMax {
		w = routeStallMax
	}
	return w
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
	// Already walking there: re-issuing the same goal replaces the approach
	// record, and the unit twitches on the spot instead of closing. Two cells of
	// slack is inside one hull's beam, so a real move still lands.
	//
	// The whole primary queue is read, not just its head. A second copy of the
	// same leg behind the head is not a re-plan: it is the same walk asked for
	// twice, and the push below drops the leading auto record on its way in,
	// which cancels the path request the first copy already owns. A hull that
	// kept re-asking while it closed never finished the first step, and what the
	// player saw was a carrier issued an order every tick and never leaving.
	// Six cells, not two. A lamp is a fixed point of the sheet, but the point a
	// hull is sent at is read back through the berth book and the lane, and a
	// one-cell wobble in that read is not a new destination: treating it as one
	// dropped the record the mover was walking on and pushed another, every tick,
	// which cancelled the path request each time and left the hull holding a bound
	// goal with no path and zero speed. The two-cell test only covered reads that
	// agreed to the cell; six cells is the mover's own frontier
	// [routeRefuseReach], the distance at which two marks are the same berth.
	// Six cells, in world units: 6<<20, not 6<<16. The short value was three
	// eighths of a cell, so the book's own mark never matched the point the
	// berth read produced and every pass counted as a new destination.
	// Six cells, in world units: 6<<20. At 6<<16 the book never matched the
	// point the berth read produced, so every pass counted as a new destination
	// and the carrier was re-ordered onto the spot it already stood on.
	const sameGoal = numeric.Fixed(6 << 20)
	for i := 0; i < q.LenPrimary(); i++ {
		n := q.PrimaryAt(i)
		if n == nil || n.ID != id {
			continue
		}
		// A record already in the queue IS the leg, whether or not the mover
		// still holds a goal for it. Pushing a second copy replaces the first,
		// and replacing it every tick is what a carrier that could not walk to
		// its mark looked like: one order per tick, never a step. A record the
		// mover has let go of is judged by the route instead, which drops it
		// once and re-plans from a clean queue [routeDropDeadMove].
		dx, dz := n.GoalX-x, n.GoalZ-z
		if dx < 0 {
			dx = -dx
		}
		if dz < 0 {
			dz = -dz
		}
		if dx <= sameGoal && dz <= sameGoal {
			// The mover's own answer to this very leg was "cannot get there".
			// The leg is not asked for again, ever: the mark is written down as
			// refused for this carrier and this end, and routeHullTo stops
			// sending it. A refused mark is not a destination -- asking again
			// only replaces the record, which cancels the request, which is how
			// one carrier came to put an order on the field every tick while it
			// stood still.
			if n.Satisfied&0x40 != 0 {
				// The answer belongs to this mark only if the hull is standing at
				// it: the mover finishes a sealed goal inside its frontier
				// [routeRefuseReach], and a refusal recorded from further out
				// would read the far end of the lane as arrived.
				if routeWithin(u.X, u.Z, x, z, routeRefuseReach) {
					s.noteRouteRefusedMark(u, x, z)
				}
			}
			return false
		}
	}
	// One leg, one order, and the leg is judged by the book this pass keeps, not
	// by the mover's own bookkeeping. The two mover families answer differently
	// -- a ground mover holds a path request while it walks, a flight mover holds
	// nothing at all and its record retires on the first outcome bit, including
	// the replaced bit that every re-install raises -- so neither "has a
	// request" nor "the record is still queued" is a liveness test that covers
	// both. Two facts are common to both, and they are the ones read here: the
	// goal, and whether the carrier is getting closer to it.
	//
	// Same goal and closing on it: the leg is being flown, say nothing. Same
	// goal and standing still: the carrier was refused, or it stopped short, and
	// the leg is asked for again only once the stall window has run out, which
	// is the same window the stall watch uses to call a leg dead
	// [routeWatchStall]. Re-asking sooner is what put an order on a carrier every
	// tick or two while it closed, and the order replaced its own approach
	// record each time.
	dist := int64(x-u.X)*int64(x-u.X) + int64(z-u.Z)*int64(z-u.Z)
	stalls := 0
	if last, ok := s.routeLeg[u.Handle]; ok {
		dx, dz := last.x-x, last.z-z
		if dx < 0 {
			dx = -dx
		}
		if dz < 0 {
			dz = -dz
		}
		if dx <= sameGoal*3 && dz <= sameGoal*3 {
			// One mark, one order. The mark is a lamp and a lamp does not move, so
			// a second order at the same mark is not a re-plan: it replaces the
			// move the hull is already walking on, cancels the path request that
			// move owns, and is the "it puts an order on the field every tick and
			// never moves" the owner heard. The owner's rule is the mover's own
			// answer: the order goes out once, the hull walks and stops, and an
			// order it cannot reach comes back as "cannot get there"
			// [noteRouteRefusedMark], which ends the mark for good.
			//
			// A mark is asked for again on a widening wait, never on every tick:
			// the first re-ask is the stall floor, then doubling to the cap
			// [routeStallBackoff]. A hull that will not close on its lamp is
			// therefore re-pointed at it a few times a minute, not a few times a
			// second, and never abandoned -- a mark that was given up for good is
			// a carrier that stands where it was left for the rest of the battle,
			// which is the state the owner kept reporting. The wait is not a
			// retry limit: a goal that changes still goes out at once, and a hull
			// that closes resets the count.
			if uint32(tick)-last.tick < routeStallBackoff(last.stalls) {
				return false
			}
			stalls = last.stalls + 1
			if dist < last.dist {
				// Closing: the leg is alive. The attempt is not spent and the
				// window restarts here.
				last.tick, last.dist = tick, dist
				s.routeLeg[u.Handle] = last
				return false
			}
		}
	}
	// The queue is the whole test, because the record IS the leg for both mover
	// families. An air move completes on any of the three outcome bits and never
	// re-arms, so an aircraft's record can retire while the aircraft is still
	// short of its mark. Holding the re-issue back on "it has moved since the
	// order" therefore left it hanging in mid-air: the record was gone, no new
	// one came until the aircraft had come to rest, and what the player saw was
	// an aircraft that took off, stalled, settled, took off again. Reading the
	// queue re-issues exactly when the leg has ended and not one tick before: a
	// leg still listed is the leg being flown, a leg that has retired is asked
	// for again at once.
	// Flagged as an auto op: this move belongs to the route, not to a player
	// hand order. The dispatcher skips a carrier whose queue head is a hand
	// order, so an unflagged leg that can never complete parks that hull for
	// good; flagged, the head stays replaceable and the next pass may re-plan.
	// The leg is the only order the hull holds while the route drives it. Two
	// reasons, and both are the movement layer's own semantics reused rather
	// than re-implemented here: a ground mover only certifies a goal it cannot
	// reach -- and then finishes the order at the nearest cell it can stand --
	// when the move record is the whole of the queue's primary segment
	// [orders.plainTerminalGroundMove], so a leg queued behind anything else can
	// never be closed and the carrier waits on it for the rest of the battle;
	// and a second copy of the same walk on the queue is what cancelled the path
	// request the first copy owned. Hand orders are untouched: only leading auto
	// records are dropped, and a hand order at the head still wins, which is the
	// "any hand order takes the hull off the route" rule.
	q.DropLeadingAutoOps()
	q.Push(id, orders.Node{Owner: u.Handle, GoalX: x, GoalY: y, GoalZ: z, CreationTick: tick, Flags: orders.FlagAutoOp | orders.FlagRouteDriven})
	if s.routeLeg == nil {
		s.routeLeg = make(map[pool.Handle]routeLeg, 8)
	}
	s.routeLeg[u.Handle] = routeLeg{x: x, z: z, tick: tick, dist: dist, stalls: stalls, fromX: u.X, fromZ: u.Z}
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
