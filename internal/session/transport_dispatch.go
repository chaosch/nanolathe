// The route dispatcher: the only thing that hands a route's work to a carrier
// [DESIGN_TRANSPORT_ROUTES §5, §6].
//
// A route does not own a loop and a carrier does not own a route. The dispatcher
// runs once per tick, before the order pump, walks the routes in ascending ID
// and each roster in rotation, and pushes ONE short job onto a carrier that has
// nothing to do: go load that one unit, or go drop what you carry. Both jobs
// are the retail executors the repository already runs (`Ground_Pickup`,
// `Ground_Unload`), so every gate the player's transport obeys — size,
// capacity, terrain, attachment, the waterline — is answered by the rule that
// already owns it and not by a second copy here.
//
// Nothing here waits. A carrier with no legal job is left idle, and the route
// simply has nothing to say this tick; the next tick asks again because the
// world may have changed. Idle cost is one walk of the roster, not a scan of
// the map.

package session

import (
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"

	"sort"
)

// The two order names the dispatcher issues. Both are existing handlers, found
// by name so a catalog that renumbers its table cannot silently point the
// dispatcher at another executor.
const (
	routePickupOrder = "Ground_Pickup"
	routeUnloadOrder = "Ground_Unload"
)

// dispatchRoute gives one route at most one new job. The roster is walked in
// rotation from the cursor, so a route with several idle carriers spreads the
// work instead of always waking the first slot, and the walk stops at the first
// carrier that took a job.
func (s *Session) dispatchRoute(r *orders.TransportRoute, tick uint32) {
	if r == nil || len(r.Members) == 0 || s.Units == nil {
		return
	}
	// The diagnostics line reads the tick the dispatcher is running on; it is
	// presentation only and never enters a checkpoint.
	s.routeLogTick = tick
	if len(r.Members) == 0 {
		s.noteRouteState(r.ID, frame.TransportRouteNoCarrier)
		return
	}
	// Sweep the yard once a second: pieces this route set down and left standing
	// in the drop box are walked out again, so a hold with no legal cell at the
	// landing tick does not stay there for the rest of the battle.
	if tick%30 == 0 {
		s.routeSweepYard(r, tick)
	}
	for i := 0; i < len(r.Members); i++ {
		m, ok := s.routes.NextMember(r.ID)
		if !ok {
			return
		}
		u := s.Units.Unit(m.Handle)
		if u == nil || u.Dying || u.AllocationSerial != m.AllocSeq || u.Owner != r.Owner {
			continue
		}
		q := orders.QueueForUnit(u)
		// A carrier standing on a guard or standby node is idle for this purpose:
		// those records carry the auto flag, so the job's own push replaces them
		// exactly the way it replaces any other auto record. Real work -- and any
		// hand order at all, move, attack, patrol or guard -- is never
		// interrupted: the hull leaves the route instead, with its berth, its
		// lamp and every book the route kept for it handed back. A carrier that
		// the player ordered away and that then resumed shuttling is the bug this
		// fixes; a carrier is never removed by the route itself -- not for a
		// stall, not for a full hold, not for a mark it cannot reach.
		if q == nil {
			continue
		}
		// Joining is the player handing the hull over: its queue is taken over
		// once, and only an order issued afterwards counts against the route.
		joined := s.routeJoinOf(r, m, tick)
		if s.routeHandOrderOn(u, joined) {
			s.routeLeaveMember(r, m)
			continue
		}
		// A move the mover already refused is not a move in progress: drop the
		// dead record before the route asks for work, so the next decision sees
		// a clean queue instead of a head nobody will ever finish.
		s.routeDropDeadMove(u, r, tick)
		// A leg the mover ended without an arrival is not a dead record on the
		// queue's terms, so the route measures the ground itself
		// [routeWatchStall].
		s.routeWatchStall(u, r, tick)
		if s.routeJob(u, r, tick, s.routeSlotOf(r, m)) {
			return
		}
	}
	// Nothing took a job: say why, so the route is readable instead of silent.
	s.noteRouteState(r.ID, s.routeBlockedState(r))
}

// noteRouteState records what this tick did with the route. The map is
// presentation only: it is rebuilt every tick, never saved and never hashed.
func (s *Session) noteRouteState(id uint32, state uint8) {
	if s.routeStates == nil {
		s.routeStates = make(map[uint32]uint8, 4)
	}
	// The state is read back by the frame status and by the route's own HUD, so
	// it is kept per tick and never printed: a line per state change filled the
	// log with the same two sentences while a hold was stuck, and the log is not
	// where a player looks.
	s.routeStates[id] = state
}

// routeBlockedState explains an idle route: cargo waiting but no cell to land
// it on, or nothing to carry at all.
func (s *Session) routeBlockedState(r *orders.TransportRoute) uint8 {
	if s.routeHasCargoWaiting(r) {
		return frame.TransportRouteNoDrop
	}
	return frame.TransportRouteNoCargo
}

// routeHasCargoWaiting reports whether the load box holds anything this
// route's carriers could still take.
func (s *Session) routeHasCargoWaiting(r *orders.TransportRoute) bool {
	if s.Units == nil {
		return false
	}
	found := false
	s.Units.ForEachPlayerSliceLive(int(r.Owner), func(c *units.Unit) {
		if found || c == nil || c.Dying || c.Owner != r.Owner || c.Attachment.Carrier != 0 {
			return
		}
		// A piece nobody may lift is not "cargo waiting": counting one kept a
		// hull at the lamp for the rest of the battle, waiting for a piece that
		// would never be taken.
		if c.Def != nil && c.Def.CantBeTransported {
			return
		}
		if r.Load.Contains(c.X, c.Z) {
			found = true
		}
	})
	return found
}

// routeJob picks the one job this carrier should do now. A carrier holding
// cargo has nothing to load and a carrier holding none has nothing to drop, so
// the two arms are mutually exclusive and neither falls back to the other.
func (s *Session) routeJob(u *units.Unit, r *orders.TransportRoute, tick uint32, slot routeSlot) bool {
	// A carrier keeps loading while the box still holds something it can take.
	// It never waits for a full hold: the moment nothing left in the box fits,
	// what it already has is the load and it leaves.
	if s.transportLegFast() {
		return s.routeFastJob(u, r, tick, slot)
	}
	if s.routePickupJob(u, r, tick) {
		s.noteRouteState(r.ID, frame.TransportRouteLoading)
		return true
	}
	if len(u.Attachment.Cargo) > 0 {
		if s.routeUnloadJob(u, r, tick) {
			s.noteRouteState(r.ID, frame.TransportRouteUnloading)
			return true
		}
	}
	return false
}

// routePickupJob commits the nearest admissible candidate in the load box.
// "Admissible" is the area, the owner, not already carried, not already
// working, not reserved by another route, and the size/capacity gate the load
// executor will test again; the executor still has the last word.
func (s *Session) routePickupJob(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	id := orders.Lookup(routePickupOrder)
	if id == 0 {
		return false
	}
	candidate := s.routeNextLoad(r, u, false)
	if candidate == nil {
		return false
	}
	s.claimRouteCargo(candidate.Handle, r.ID)
	q := orders.QueueForUnit(u)
	if q == nil {
		return false
	}
	q.Push(id, orders.Node{Owner: u.Handle, Target: candidate.Handle, CreationTick: tick})
	return true
}

// routeUnloadJob sends a loaded carrier to the drop box. The goal is the box's
// centre at the ground under it; where the cargo actually lands is the drop
// executor's business, and it re-reads the world when it fires.
func (s *Session) routeUnloadJob(u *units.Unit, r *orders.TransportRoute, tick uint32) bool {
	id := orders.Lookup(routeUnloadOrder)
	if id == 0 {
		return false
	}
	// The goal is the box's centre at the ground under it, exactly as the retail
	// unload order has always been issued. Where the piece actually lands is the
	// drop executor's business: it re-asks the placement rule when it fires, and
	// pre-empting that answer here would only leave a loaded hull refusing to
	// move toward a box it could have worked.
	cx, cz := r.Drop.Center()
	gy := numeric.Fixed(0)
	if s.World != nil {
		gy = s.World.HeightAt(cx, cz)
	}
	q := orders.QueueForUnit(u)
	if q == nil {
		return false
	}
	q.Push(id, orders.Node{Owner: u.Handle, GoalX: cx, GoalY: gy, GoalZ: cz, CreationTick: tick})
	return true
}

// routeCargoIdle reports whether a piece is free to be lifted: it stands with
// nothing to do, or its own order already points into the load box. Everything
// else is working and is left alone.
func (s *Session) routeCargoIdle(c *units.Unit, r *orders.TransportRoute, carrier *units.Unit) bool {
	if c == nil || r == nil {
		return false
	}
	q := orders.QueueOfUnit(c)
	if q == nil || q.LenPrimary() == 0 {
		return true
	}
	// An auto node is a standby or guard the pump keeps under an idle piece, not
	// work of its own: every unit in the field carries one. Reading the head as
	// "busy" would make a box of idle units look like a box of workers and the
	// hold would never open -- which is a route that does not move at all.
	if q.HeadIsAuto() {
		return true
	}
	head := q.Head()
	if head == nil {
		return true
	}
	// A move that already finished is a piece standing still under a record it
	// never dropped: that is idleness too, and the field is full of it. Reading
	// it as work keeps a whole box of finished movers out of the hold. This test
	// comes before the gather test below, because a gathered piece that has
	// arrived still carries the move record its gather issued.
	if head.MoveState == orders.MoveArrived && head.PathStatus == 0 {
		return true
	}
	// Anything walking is liftable, and that includes the two walks the route
	// itself asked for: a piece on its way into the load box and a piece walking
	// to the hull. The owner's list is exactly "idle, walking into the box,
	// walking to me" -- holding a gathered piece out of the pick until it
	// arrives is what left a box full of walking units that the hold refused
	// while the hull sat beside them.
	if head.ID == orders.Lookup("Move_Ground") || head.ID == orders.Lookup("VTOL_Move") {
		// Walking in is liftable; walking out is not. The goal is the whole
		// difference: a piece on its way into the box, or one the gather sent
		// toward this hull, is exactly the walk the route asked for, while a
		// piece the drop has just pushed off the rail is delivered freight on
		// its way out -- lifting that one again is the load/drop loop.
		if r.Load.Near(head.GoalX, head.GoalZ, routeGatherSlack) {
			return true
		}
		if carrier != nil && routeWithin(head.GoalX, head.GoalZ, carrier.X, carrier.Z, routeGatherSlack) {
			return true
		}
		return false
	}
	// A build, repair, reclaim or capture job is the piece's own work and is the
	// one thing the owner keeps out of the pick.
	return !routeBusyOrder(head.ID)
}

// routeWithin reports whether two points are no further apart than pad on each
// axis, which is how the route measures reach everywhere else.
func routeWithin(ax, az, bx, bz, pad numeric.Fixed) bool {
	dx := int64(ax) - int64(bx)
	if dx < 0 {
		dx = -dx
	}
	dz := int64(az) - int64(bz)
	if dz < 0 {
		dz = -dz
	}
	return dx <= int64(pad) && dz <= int64(pad)
}

// routeBusyOrder reports whether an order is the piece's own construction or
// salvage work, the only work the owner's rule keeps out of a fast load.
func routeBusyOrder(id orders.ID) bool {
	switch orders.DescriptorFor(id).Name {
	case "Build", "MobileBuild", "VTOL_MobileBuild", "HelpBuild",
		"Repair", "VTOL_Repair", "RepairPatrol", "VTOL_RepairPatrol",
		"ReclaimUnit", "VTOL_ReclaimUnit", "ReclaimFeature",
		"Restore", "VTOL_Restore", "Capture", "VTOL_Capture":
		return true
	}
	return false
}

// routeIsCargoHere reports whether a piece standing at (x, z) belongs to the
// load box rather than to the drop box. The drop side wins outright, and it
// wins by its own reach rather than by whether the point is strictly inside
// the rectangle: on the unload side nothing is ever lifted, however long the
// hull's arm is and however close the two boxes were drawn.
func routeIsCargoHere(r *orders.TransportRoute, x, z numeric.Fixed) bool {
	if r == nil {
		return false
	}
	// The drop side wins over the slack the gather widens the load side by, not
	// over the whole gather reach: two boxes can be drawn a dozen cells apart,
	// and a reach-wide veto would swallow the load box with them.
	if r.Drop.Near(x, z, routeGatherSlack) {
		return false
	}
	return r.Load.Near(x, z, routeGatherReach)
}

// routeNextLoad is the load box's nearest candidate, in the owner's pool slice
// order so two runs of the same world pick the same unit. Distance is compared
// in world units squared; ties keep the earlier slot, which is the pool's own
// ascending order and the same tie-break every other settlement walk uses.
func (s *Session) routeNextLoad(r *orders.TransportRoute, carrier *units.Unit, deck bool) *units.Unit {
	// Own lane first: a group of three hulls on one pair of boxes runs three
	// lines, and a hull that reached across a neighbouring lane would cut the
	// line of the hull working there. The whole box is the fallback, so a lane
	// with nothing left in it does not stall the route.
	if got := s.routeLoadScan(r, carrier, true, deck); got != nil {
		return got
	}
	return s.routeLoadScan(r, carrier, false, deck)
}

// routeDeckFull is reject 3 of the nine [movement.CanTransport] as the fast leg
// applies it: the carried count against the deck the definition declares, asked
// through content.UnitDef.TransportCountLimit -- the authored
// `transportmaxunits` when there is one, else `transportcapacity`.
//
// It is applied here and not inside orders.TransportCandidateFits because the
// two legs answer to different masters. On the retail leg the piece reaches the
// deck through the carrier's own script, so the count that stops it belongs to
// the load order's resolution; on the fast leg the engine links the pieces
// itself and nothing else can stop it: a Mayhem CORTSHIP with no count in its
// script filled thirty-five cormist and never left the lamp.
func routeDeckFull(carrier *units.Unit) bool {
	if carrier == nil || carrier.Def == nil {
		return false
	}
	deck := carrier.Def.TransportCountLimit()
	return deck > 0 && len(carrier.Attachment.Cargo) >= deck
}

// routeLoadScan is one pass of the load search. With lane set, only pieces in
// the hull's own strip of the box are candidates.
func (s *Session) routeLoadScan(r *orders.TransportRoute, carrier *units.Unit, lane, deck bool) *units.Unit {
	// A full deck has no candidates at all, and saying so here is what lets the
	// loader stop and leave on the same tick instead of working the box one
	// refusal at a time.
	if deck && routeDeckFull(carrier) {
		return nil
	}
	var best *units.Unit
	var bestDist int64
	bestCrowded := true
	s.Units.ForEachPlayerSliceLive(int(r.Owner), func(c *units.Unit) {
		if c == nil || c == carrier || c.Dying || c.Owner != r.Owner {
			return
		}
		if c.Attachment.Carrier != 0 {
			return
		}
		// A transport is not cargo. The hold serves the pieces the route was
		// drawn for; a carrier picked up here would then fight the hull that
		// holds it for the same berth, which is what "the aircraft chases the
		// ship" looks like from outside.
		if c.Def != nil && c.Def.CanLoad {
			return
		}
		// Two tests, and both have to pass. The arm decides what the hull can
		// physically reach -- its own arm plus the gather margin, which is what
		// "close enough to lift" means. The box decides what is freight at all,
		// and the drop box vetoes outright. Distance alone is what made a hull
		// stopped at the drop lift its own deliveries back; the box alone would
		// let a hull pick up a piece it cannot reach.
		dx := int64(c.X) - int64(carrier.X)
		dz := int64(c.Z) - int64(carrier.Z)
		if dx < 0 {
			dx = -dx
		}
		if dz < 0 {
			dz = -dz
		}
		reach := int64(routeFetchRange(carrier) + routeGatherSlack)
		if dx > reach || dz > reach {
			return
		}
		// The arm is the reach, and the hull takes what it passes. The load box
		// used to bound this scan as well, and a hull was therefore blind to the
		// pieces it drove right past: an amphibian that could have collected a
		// whole column on its way to the mark arrived empty and waited there.
		// The box still decides what freight is at all -- the drop box vetoes,
		// so a hull never lifts its own deliveries back -- but "inside the load
		// box" is not a condition on a piece standing under the arm.
		if r.Drop.Near(c.X, c.Z, routeGatherSlack) {
			return
		}
		if lane && !s.routeLaneHolds(r, carrier, r.Load, c.X, c.Z) {
			return
		}
		// Only a piece with nothing to do is lifted, or one already walking into
		// the load box. A builder mid-construction, a unit fighting, a hull on a
		// move order of its own: those keep their work. Retail never lifts a busy
		// piece, and a route that does empties the base it was drawn to feed.
		if !s.routeCargoIdle(c, r, carrier) {
			return
		}
		if !orders.TransportCandidateFits(s.Units, carrier, c) {
			return
		}
		// A candidate already promised to any route, this one included, is not
		// a candidate: the job that promised it is still in the queue.
		if _, claimed := s.routeCargo[c.Handle]; claimed {
			return
		}
		// A piece this hull already asked for and the script would not lift is
		// not a candidate again until the hull has been round: asking again is
		// what turned a full hold into one ask per tick.
		if s.routeRefusedBy(carrier.Handle, c.Handle) {
			return
		}
		d := dx*dx + dz*dz
		// A piece standing among other carriers is the one the hold takes last:
		// lifting it means reaching into the space another hull works in, and
		// the piece is usually that hull's own cargo.
		crowded := s.routeCrowdedByCarrier(c, carrier)
		if best == nil || (bestCrowded && !crowded) ||
			(bestCrowded == crowded && routePickBetter(c, best, d, bestDist)) {
			best, bestDist, bestCrowded = c, d, crowded
		}
	})
	return best
}

// routePieceSize is a piece's size in the two words every load gate reads: the
// footprint's width and depth, signed, exactly as the admission gate compares
// width against the carrier's transportsize. Nothing here invents a volume.
func routePieceSize(u *units.Unit) (int32, int32) {
	if u == nil || u.Def == nil {
		return 0, 0
	}
	return int32(int16(u.Def.FootprintX)), int32(int16(u.Def.FootprintZ))
}

// routePickBetter reports whether candidate c displaces best under the load
// order: the largest piece the gates already admitted goes first, so a trip
// takes the freight that is hardest to fit while the room is there, and only a
// tie in both footprint words is settled by the shorter walk. The gates decide
// what may be lifted at all [orders.TransportCandidateFits]; this decides which
// of the pieces that pass goes first.
func routePickBetter(c, best *units.Unit, d, bestDist int64) bool {
	cx, cz := routePieceSize(c)
	bx, bz := routePieceSize(best)
	if cx != bx {
		return cx > bx
	}
	if cz != bz {
		return cz > bz
	}
	return d < bestDist
}

// routeCrowdedByCarrier reports whether a piece stands within a couple of hull
// lengths of a carrier that is not the one asking. Such a piece is held back to
// the end of the box instead of being lifted out from under another transport.
func (s *Session) routeCrowdedByCarrier(c, carrier *units.Unit) bool {
	if s.Units == nil || c == nil {
		return false
	}
	const near = numeric.Fixed(10 * 16 << 16)
	crowded := false
	s.Units.ForEachPlayerSliceLive(int(c.Owner), func(other *units.Unit) {
		if crowded || other == nil || other == carrier || other == c || other.Dying || other.Def == nil {
			return
		}
		if !other.Def.CanLoad {
			return
		}
		dx := int64(other.X) - int64(c.X)
		dz := int64(other.Z) - int64(c.Z)
		if dx < 0 {
			dx = -dx
		}
		if dz < 0 {
			dz = -dz
		}
		if dx <= int64(near) && dz <= int64(near) {
			crowded = true
		}
	})
	return crowded
}

// claimRouteCargo reserves one unit for one route. The table is the single
// place a reservation exists: two routes whose boxes overlap see the same map
// and the first to claim a candidate keeps it, which is what stops two carriers
// from walking to the same scout.
func (s *Session) claimRouteCargo(h pool.Handle, route uint32) {
	if s.routeCargo == nil {
		s.routeCargo = make(map[pool.Handle]uint32)
	}
	s.routeCargo[h] = route
}

// releaseRouteCargo drops the reservation on one unit once it is carried, dead
// or gone. Called by the prune pass, not by a timer: a claim lives exactly as
// long as its candidate is a candidate.
func (s *Session) releaseRouteCargo(h pool.Handle) {
	delete(s.routeCargo, h)
}

// routeRefuseKey is one carrier and one piece: a script that would not lift a
// piece says nothing about the next hull in the box.
type routeRefuseKey struct {
	carrier pool.Handle
	cargo   pool.Handle
}

// routeRefuse notes that this carrier may stop asking for this piece.
func (s *Session) routeRefuse(carrier, cargo pool.Handle, tick uint32) {
	if carrier == 0 || cargo == 0 {
		return
	}
	if s.routeRefused == nil {
		s.routeRefused = make(map[routeRefuseKey]uint32, 8)
	}
	s.routeRefused[routeRefuseKey{carrier: carrier, cargo: cargo}] = tick
}

// routeRefusedBy reports whether this carrier already found out that this piece
// is not for it.
func (s *Session) routeRefusedBy(carrier, cargo pool.Handle) bool {
	if len(s.routeRefused) == 0 {
		return false
	}
	_, ok := s.routeRefused[routeRefuseKey{carrier: carrier, cargo: cargo}]
	return ok
}

// routeHoldFullMark records that this carrier has nothing left to take.
func (s *Session) routeHoldFullMark(h pool.Handle) {
	if s.routeHoldFull == nil {
		s.routeHoldFull = make(map[pool.Handle]bool, 4)
	}
	s.routeHoldFull[h] = true
}

// routeHoldFullBy reports whether this carrier is done loading on this visit.
func (s *Session) routeHoldFullBy(h pool.Handle) bool {
	return s.routeHoldFull[h]
}

// routeRefuseClear drops every refusal this carrier holds. Called where the hull
// leaves the load side with freight aboard: the next visit starts from nothing,
// and a script that was full may have room by then.
func (s *Session) routeRefuseClear(carrier pool.Handle) {
	if len(s.routeRefused) == 0 {
		return
	}
	for k := range s.routeRefused {
		if k.carrier == carrier {
			delete(s.routeRefused, k)
		}
	}
}

// pruneRouteClaims drops every claim whose unit can no longer be picked up: it
// is gone, it is dying, it is attached to a carrier, or the route that claimed
// it no longer exists. The pass walks the claim map, which is bounded by the
// number of routes times the candidates they hold — not by the map's units.
func (s *Session) pruneRouteClaims() {
	if len(s.routeCargo) == 0 {
		return
	}
	for h, route := range s.routeCargo {
		if s.routes.Route(route) == nil {
			delete(s.routeCargo, h)
			continue
		}
		u := s.Units.Unit(h)
		if u == nil || u.Dying || u.Attachment.Carrier != 0 {
			delete(s.routeCargo, h)
		}
	}
}

// routeUnloadSite is the first cell in the drop box the placement rule accepts
// for the cargo at the head of the hold. The search is a two-cell lattice over
// the box, in the box's own coordinate order, so the same world always offers
// the same cell first; a hull that finds none waits instead of sailing over to
// discover it cannot drop.
//
// The answer is an offer, not a promise: the drop executor re-asks the rule
// when it fires, which is what keeps the box honest when the world moved while
// the hull was crossing.
func (s *Session) routeUnloadSite(u *units.Unit, r *orders.TransportRoute) (numeric.Fixed, numeric.Fixed, bool) {
	if s == nil || u == nil || len(u.Attachment.Cargo) == 0 {
		return 0, 0, false
	}
	return s.routeUnloadSiteFor(u, r, u.Attachment.Cargo[0])
}

// routeUnloadSiteFor asks the same question of one named piece. The box is
// searched for that piece's own footprint: a yard full of three-cell cargo has
// no cell left for a four-cell one, and asking for the head of the list only
// meant a hold queued behind it could not be set down either.
func (s *Session) routeUnloadSiteFor(u *units.Unit, r *orders.TransportRoute, cargo pool.Handle) (numeric.Fixed, numeric.Fixed, bool) {
	if s.Movement == nil || s.Units == nil || cargo == 0 {
		return 0, 0, false
	}
	// The box first, filled from its middle outwards: a box scanned row by row
	// puts every piece on the same edge and the drop lands as a line instead of
	// a cluster. Cells are ranked by distance from the centre and the first legal
	// one wins, so a crowded middle pushes the next piece to the next ring rather
	// than to the next row.
	// Ranked from the hull, not from the box centre: the hull is stopped beside
	// the rectangle, so the nearest legal cell is the one at its own rail. The
	// centre put the first piece wherever the middle happened to be free, which
	// on a wide box is twenty cells from the hull and reads as a teleport.
	cx, cz := u.X, u.Z
	type cell struct {
		x, z numeric.Fixed
		d    int64
	}
	var cells []cell
	// One cell per step, the grid the world is drawn on: a step of one map
	// pixel walked sixteen samples through every cell and still only reached
	// the first ring outside the box.
	for z := r.Drop.Z; z < r.Drop.Z+r.Drop.H; z += numeric.Fixed(1 << 20) {
		for x := r.Drop.X; x < r.Drop.X+r.Drop.W; x += numeric.Fixed(1 << 20) {
			dx, dz := int64(x)-int64(cx), int64(z)-int64(cz)
			cells = append(cells, cell{x, z, dx*dx + dz*dz})
		}
	}
	sort.Slice(cells, func(i, j int) bool {
		if cells[i].d != cells[j].d {
			return cells[i].d < cells[j].d
		}
		if cells[i].z != cells[j].z {
			return cells[i].z < cells[j].z
		}
		return cells[i].x < cells[j].x
	})
	for _, c := range cells {
		if s.routeSiteOK(cargo, c.x, c.z) {
			return c.x, c.z, true
		}
	}
	// Then widening rings around it, two cells per ring out to twenty-four: a
	// drop box drawn over a yard is full of its own units, and a hull has always
	// set cargo down standing off the rectangle once the rectangle itself was
	// taken. The rings are walked on the one-cell grid so a gap between two
	// occupied cells is found rather than stepped over.
	for ring := numeric.Fixed(2 << 20); ring <= numeric.Fixed(24<<20); ring += numeric.Fixed(2 << 20) {
		for z := r.Drop.Z - ring; z <= r.Drop.Z+r.Drop.H+ring; z += numeric.Fixed(1 << 20) {
			for x := r.Drop.X - ring; x <= r.Drop.X+r.Drop.W+ring; x += numeric.Fixed(1 << 20) {
				if r.Drop.Contains(x, z) {
					continue
				}
				if s.routeSiteOK(cargo, x, z) {
					return x, z, true
				}
			}
		}
	}
	return 0, 0, false
}

// routeSiteOK asks the placement rule whether this cell can take the piece.
func (s *Session) routeSiteOK(cargo pool.Handle, x, z numeric.Fixed) bool {
	s.scriptMovMu.Lock()
	defer s.scriptMovMu.Unlock()
	// The route's own answer, not the builder's: a route lays the piece down
	// itself, so its site is judged by what the release applies and by nothing
	// else [movement.ValidateRouteDropSite].
	return s.Movement.ValidateRouteDropSite(s.Units, cargo, x, z, s.World) == nil
}

// routeDropOwnsCargo reports whether the piece stands inside the drop box of a
// route this carrier works. The drop box is delivery space: a piece standing in
// it is freight the route has already set down, and nothing may take it back --
// not the route's own scan, not the hull's own script, whatever the arm happens
// to reach. This is the gate the load/drop loop was missing.
func (s *Session) routeDropOwnsCargo(carrier, cargo pool.Handle) bool {
	if s == nil || s.Units == nil {
		return false
	}
	c := s.Units.Unit(cargo)
	if c == nil {
		return false
	}
	owned := false
	s.routes.Each(func(r *orders.TransportRoute) bool {
		if r == nil {
			return true
		}
		member := false
		for _, m := range r.Members {
			if m.Handle == carrier {
				member = true
				break
			}
		}
		if !member {
			return true
		}
		if r.Drop.Contains(c.X, c.Z) {
			owned = true
			return false
		}
		return true
	})
	return owned
}

// routeSlotOf is one member's place in the roster, which is what decides its
// berth: two carriers of one route stand a lane apart instead of on top of each
// other.
func (s *Session) routeSlotOf(r *orders.TransportRoute, m orders.RouteMember) routeSlot {
	if r == nil {
		return routeSlot{}
	}
	slot := routeSlot{total: len(r.Members)}
	for i := range r.Members {
		if r.Members[i].Handle == m.Handle && r.Members[i].AllocSeq == m.AllocSeq {
			slot.index = i
			return slot
		}
	}
	return slot
}
