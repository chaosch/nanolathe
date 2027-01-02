// The transport route dispatcher's session seam [DESIGN_TRANSPORT_ROUTES §7].
//
// The table itself lives in orders/route.go. This file owns the per-tick pass
// that turns a route into work, and the plumbing that keeps the table consistent
// with the unit pool: a member whose slot was recycled is not a member any more,
// and pruning it is the only mutation the pass performs before dispatch.

package session

import (
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// TransportRoutes is the authoritative route table, for publication, the save
// and the checksum. Callers outside the session treat it as read-only.
func (s *Session) TransportRoutes() *orders.RouteTable {
	if s == nil {
		return nil
	}
	return &s.routes
}

// stepTransportRoutes runs once per tick, before the order pump, over routes in
// ascending ID and members in slot order. It is the only place that hands a
// route's work to a carrier.
//
// The pass does two things in this order: it drops members that are no longer
// the units they were assigned as, then dispatches. Dropping first matters
// because a reservation on a recycled slot would otherwise be honoured for a
// stranger.
func (s *Session) stepTransportRoutes(tick uint32) {
	if s == nil || s.routes.Len() == 0 {
		return
	}
	s.pruneRouteMembers()
	s.pruneRouteClaims()
	// A hand order takes its hull off the route, and this scan runs over every
	// member of every route rather than over the dispatch rotation: the rotation
	// answers one member per tick and stops at the first that took a job, so a
	// carrier parked in a load wait could keep its turn away from the scan
	// indefinitely -- which is exactly the hull the player could not order away.
	s.routeReleaseHandOrders(tick)
	for i := 0; i < s.routes.Len(); i++ {
		s.dispatchRoute(s.routes.RouteAt(i), tick)
	}
}

// pruneRouteMembers drops every member whose pool slot no longer holds the unit
// it was assigned as. A dead unit, a captured one, a change of owner and a slot
// handed to a new unit all read the same way here: the allocation sequence does
// not match, so the membership is stale.
func (s *Session) pruneRouteMembers() {
	if s.Units == nil {
		s.routes.DropMembers(func(orders.RouteMember) bool { return false })
		return
	}
	s.routes.DropMembers(func(m orders.RouteMember) bool {
		u := s.Units.Unit(m.Handle)
		if u == nil || u.Dying {
			return false
		}
		return u.AllocationSerial == m.AllocSeq
	})
}

// routeJoinKey names one hull's membership of one route. A hull can leave a
// route and join another, and the same handle can come back to a route later, so
// the join tick is kept per pair rather than per unit.
type routeJoinKey struct {
	handle pool.Handle
	route  uint32
}

// routeJoinOf returns the tick this hull joined this route, recording the first
// time it is seen. Joining is the player handing the hull to the route: whatever
// orders were already on its queue -- the move that walked it to the meeting
// point, a guard it was standing on -- are the player's past, not an order
// against the route, and they are taken over rather than read as "the player
// ordered it away". Left in place they also sit at the head of the queue and the
// route's own leg queues behind them, which is a hull that never works.
func (s *Session) routeJoinOf(r *orders.TransportRoute, m orders.RouteMember, tick uint32) uint32 {
	if s == nil || r == nil {
		return 0
	}
	key := routeJoinKey{handle: m.Handle, route: r.ID}
	if joined, ok := s.routeJoined[key]; ok {
		return joined
	}
	if s.routeJoined == nil {
		s.routeJoined = make(map[routeJoinKey]uint32, 8)
	}
	s.routeJoined[key] = tick
	s.routeTakeOver(m.Handle)
	return tick
}

// routeTakeOver clears what the hull was doing when it joined. Only the primary
// segment is touched, and only through the two operations the player's own Stop
// uses: the purge retail runs on a replacing order, and the leading-auto drop.
// A route that starts by queueing behind an old move never starts at all.
func (s *Session) routeTakeOver(handle pool.Handle) {
	if s == nil || s.Units == nil {
		return
	}
	u := s.Units.Unit(handle)
	if u == nil || u.Dying {
		return
	}
	q := orders.QueueForUnit(u)
	if q == nil {
		return
	}
	q.PurgeUnprotected()
	q.DropLeadingAutoOps()
}

// routeHandOrderOn reports whether the hull is carrying a hand order issued
// after it joined the route. The join tick is what separates "the player wants a
// say in this hull" from "this hull was walking somewhere when the route took
// it": only a record created after joining is a hand order against the route. A
// record with no creation tick is read as a hand order -- every queue in this
// build stamps one, so a zero means a record built by hand and not by the pump.
func (s *Session) routeHandOrderOn(u *units.Unit, joined uint32) bool {
	q := orders.QueueForUnit(u)
	if q == nil || q.LenPrimary() == 0 {
		return false
	}
	n := q.Head()
	if n == nil {
		return false
	}
	if n.Flags&(orders.FlagAutoOp|orders.FlagRouteDriven) != 0 {
		return false
	}
	if n.CreationTick == 0 {
		return true
	}
	return n.CreationTick > joined
}

// routeReleaseHandOrders takes every hull carrying a hand order of its own off
// its route, before the dispatch pass looks at the routes at all.
func (s *Session) routeReleaseHandOrders(tick uint32) {
	if s == nil || s.Units == nil {
		return
	}
	// Fast leg only. On the retail leg the dispatcher puts `Ground_Pickup` and
	// `Ground_Unload` on the carrier's queue as ordinary records, so every
	// carrier would read as hand-ordered and be dropped from its route the tick
	// it was given work.
	if !s.transportLegFast() {
		return
	}
	s.routes.Each(func(r *orders.TransportRoute) bool {
		var handed []orders.RouteMember
		for _, m := range r.Members {
			u := s.Units.Unit(m.Handle)
			if u == nil || u.Dying || u.Owner != r.Owner || u.AllocationSerial != m.AllocSeq {
				continue
			}
			// First sight of a member is its join: the queue is taken over and
			// nothing is read as an order against the route on that tick.
			joined := s.routeJoinOf(r, m, tick)
			if s.routeHandOrderOn(u, joined) {
				handed = append(handed, m)
			}
		}
		for _, m := range handed {
			s.routeLeaveMember(r, m)
		}
		return true
	})
}

// routeLeaveMember takes a hull off a route, with everything the route was
// keeping on its behalf. Nothing inside the route ever does this: a stall, a
// full hold, an unreachable mark, a script that will not lift -- none of them
// drop a member. The one hand that removes a hull is the player's: any hand
// order of its own takes it out of the route and hands it back, which is what
// "I gave it an order and it kept shuttling" has to mean.
func (s *Session) routeLeaveMember(r *orders.TransportRoute, m orders.RouteMember) {
	if s == nil || r == nil {
		return
	}
	// The lamp is given up on the tick the hull leaves, not on the tick something
	// else looks at the roster. The member record is what names a lamp, and it is
	// dropped just below, but the record still holds the index until it goes:
	// clearing it here is what makes "this lamp is free" true for the very next
	// carrier added to the route, on the same tick, instead of one pass later.
	for i := range r.Members {
		if r.Members[i].Handle == m.Handle && r.Members[i].AllocSeq == m.AllocSeq {
			r.Members[i].SetLane(-1)
			break
		}
	}
	if !s.routes.Unassign(r.ID, m.Handle, m.AllocSeq) {
		return
	}
	s.routeForgetCarrier(r, m)
}

// routeForgetCarrier wipes every book the route keeps for one hull and takes the
// route's own legs off its queue. The wipe runs both when a hull leaves by hand
// and when its route is deleted.
//
// The queue half is what makes a hand order work at all. A leg the route issued
// is an auto record, and an auto record that can never be satisfied -- a keel
// sent to a mark on dry land, a hull whose berth moved under it -- re-arms
// itself for ever and stays at the head of the queue. Every later order, the
// player's included, queues behind it and never runs: "I deleted the route and
// the ship still will not move". Dropping the leading auto records puts the
// hull back under the player's hand on the same tick.
func (s *Session) routeForgetCarrier(r *orders.TransportRoute, m orders.RouteMember) {
	if s == nil {
		return
	}
	if r != nil {
		delete(s.routeJoined, routeJoinKey{handle: m.Handle, route: r.ID})
	}
	s.routeClearMemberBerths(m)
	delete(s.routeLeg, m.Handle)
	delete(s.routeStall, m.Handle)
	delete(s.routePickWait, m.Handle)
	delete(s.routeDropWait, m.Handle)
	delete(s.routeHoldAt, m.Handle)
	delete(s.routeAirRun, m.Handle)
	delete(s.routeChase, m.Handle)
	delete(s.routeDropped, m.Handle)
	delete(s.routeAirStops, m.Handle)
	delete(s.routeHoldFull, m.Handle)
	delete(s.routeDropBlocked, m.Handle)
	// Every per-handle mark the dispatcher keeps about this carrier goes with it.
	// The refused marks are keyed by handle and end, and a hull that leaves and is
	// handed back kept them: the route sent it nowhere because it "already knew"
	// the lamp could not be reached, and the hull stood at the box with no leg at
	// all -- which reads exactly like a carrier that never got a lane. A lamp is
	// refused for one visit, not for the life of the unit.
	for k := range s.routeUnreach {
		if k.handle == m.Handle {
			delete(s.routeUnreach, k)
		}
	}
	for k := range s.routeRefusedPoint {
		if k.handle == m.Handle {
			delete(s.routeRefusedPoint, k)
		}
	}
	for k := range s.routeStands {
		if k.handle == m.Handle {
			delete(s.routeStands, k)
		}
	}
	delete(s.routeWalkSide, m.Handle)
	s.routeRefuseClear(m.Handle)
	if s.Units != nil {
		if u := s.Units.Unit(m.Handle); u != nil {
			if q := orders.QueueForUnit(u); q != nil {
				q.DropLeadingAutoOps()
			}
		}
	}
}

// routeReleaseRoute hands every member back before the route is removed from the
// table. Deleting a route is the player saying "stop", and it has to stop the
// hulls as well: a deleted route that leaves its legs on the hulls leaves a
// carrier that cannot be ordered anywhere.
func (s *Session) routeReleaseRoute(r *orders.TransportRoute) {
	if s == nil || r == nil {
		return
	}
	members := append([]orders.RouteMember(nil), r.Members...)
	for _, m := range members {
		s.routeForgetCarrier(r, m)
	}
}

// sameRouteBoxes finds the issuing seat's route that already covers exactly
// these two boxes. A hand-drawn box lands on whole cells, so one cell of slack
// still reads as the same box drawn twice rather than a second route beside it.
func (s *Session) sameRouteBoxes(owner uint8, load, drop orders.RouteRect) (uint32, bool) {
	const tol = numeric.Fixed(1 << 16)
	near := func(a, b numeric.Fixed) bool {
		d := a - b
		if d < 0 {
			d = -d
		}
		return d <= tol
	}
	same := func(a, b orders.RouteRect) bool {
		return near(a.X, b.X) && near(a.Z, b.Z) && near(a.W, b.W) && near(a.H, b.H)
	}
	l, d := load, drop
	for i := 0; i < s.routes.Len(); i++ {
		r := s.routes.RouteAt(i)
		if r == nil || r.Owner != owner {
			continue
		}
		if same(r.Load, l) && same(r.Drop, d) {
			return r.ID, true
		}
	}
	return 0, false
}

// routeRectOf widens the command's four words into the table's rectangle.
// The command carries the same vertex-plus-extent form the table stores, so the
// conversion is a rename and not an arithmetic step.
func routeRectOf(w [4]numeric.Fixed) orders.RouteRect {
	return orders.RouteRect{X: w[0], Z: w[1], W: w[2], H: w[3]}
}

// applyTransportRoute applies one route command. Every arm is the issuing
// seat's own table: a route belongs to the player who created it, so a command
// from anyone else is refused rather than redirected
// [DESIGN_TRANSPORT_ROUTES §9].
//
// The command is a simulation mutation bound to a tick, and it happens before
// the dispatch pass of that tick, so every client reaches the same table from
// the same stream.
// clearBoxFeatures tears down every removable feature the rectangle covers and
// plays the disappearance artwork once per object, at the object's own cell. The
// teardown is the ordinary one, so an indestructible definition is left standing
// and a fringe cell is cleared through its anchor.
func (s *Session) clearBoxFeatures(box orders.RouteRect, tick uint32) {
	if s == nil || s.World == nil || box.Empty() {
		return
	}
	// The rectangle is in world units and the plot is addressed in cells, one
	// cell being sixteen map pixels: WorldToCell is the only conversion allowed
	// here, and an inline shift would look at a patch of ground sixteen times the
	// size of the one the player drew.
	minX, minZ := world.WorldToCell(box.X), world.WorldToCell(box.Z)
	maxX, maxZ := world.WorldToCell(box.X+box.W-1), world.WorldToCell(box.Z+box.H-1)
	for cz := minZ; cz <= maxZ; cz++ {
		for cx := minX; cx <= maxX; cx++ {
			ax, az, ok := s.World.ClearFeatureAt(cx, cz)
			if !ok {
				continue
			}
			// The artwork lands on the anchor cell at its own ground height, so a
			// footprint's fringe rows do not each fire an artwork of their own.
			cell := world.CellSize()
			fx := world.CellToWorld(ax) + cell/2
			fz := world.CellToWorld(az) + cell/2
			y := s.World.HeightAt(fx, fz)
			if y < 0 {
				y = 0
			}
			s.routeTransportBurst(tick, routeTransportLoadBurstArt, fx, y, fz)
		}
	}
}

func (s *Session) applyTransportRoute(c HumanTransportRouteCommand, issuer uint8, tick uint32) {
	// The hand-drawn box rides this command and nothing else: one carrier, one
	// rectangle, one pass. It travels to the box and works it once, so it never
	// enters the route table, takes no berth and leaves the running routes'
	// lamps alone -- which is why it returns before the berth pass below.
	if c.Op == TransportRouteHandLoad || c.Op == TransportRouteHandDrop {
		// The drop box is a claim on the ground under it: what stands there that
		// can be torn down is torn down, so the pieces have ground to stand on.
		// A load box claims nothing -- the freight walks to the hull by itself,
		// and clearing the box a lift was drawn over levelled the scenery for a
		// job that never needed it.
		if c.Op == TransportRouteHandDrop {
			s.clearBoxFeatures(c.Drop, tick)
		}
		s.StartHandTransport(issuer, c.Member, c.Load, c.Op == TransportRouteHandLoad, tick)
		return
	}
	// The berth of every hull on the route is settled here, once, when the route
	// or its roster changes -- never searched for again while it runs.
	defer s.routeLockAllBerths()
	switch c.Op {
	case TransportRouteAdd:
		if c.Route != 0 {
			return
		}
		// Drawing the drop box is the claim, whether or not a route is created on
		// it: the same pair drawn again still clears what has grown back under it,
		// so the clear sits before the duplicate check below.
		s.clearBoxFeatures(c.Drop, tick)
		// The same pair of boxes drawn twice is the same route: the gesture
		// hands its carriers to the route already standing on those cells
		// instead of stacking a second one over it, so two identical boxes can
		// never compete for the same cargo.
		// One carrier, one route. The same pair of boxes drawn with three hulls
		// selected is three routes: they share the ground the player drew, and
		// each hull works its own entries on it.
		if id, ok := s.sameRouteBoxes(issuer, c.Load, c.Drop); ok && c.Member.AllocSeq == 0 {
			// A pair of boxes drawn twice with no carrier named is the same
			// route drawn again; with a carrier named it is that hull's own.
			_ = id
			return
		}
		r, err := s.routes.Create(issuer, c.Load, c.Drop)
		if err != nil {
			return
		}
		// A creation may name its first carrier: the gesture drew the box and
		// still had the unit selected, so the two arrive as one command. The
		// rest of the roster follows as ordinary assignments once the client
		// learns the identity the table just handed out.
		if c.Member.AllocSeq != 0 && s.Units != nil {
			u := s.Units.Unit(c.Member.Handle)
			if u == nil || u.Dying || u.Owner != issuer || u.AllocationSerial != c.Member.AllocSeq {
				break
			}
			_ = s.routes.Assign(r, c.Member)
		}
	case TransportRouteRemove:
		if r := s.routes.Route(c.Route); r == nil || r.Owner != issuer {
			return
		}
		if r := s.routes.Route(c.Route); r != nil {
			s.routeReleaseRoute(r)
		}
		s.routeClearRouteBerths(c.Route)
		s.routes.Remove(c.Route)
	case TransportRouteMove:
		if r := s.routes.Route(c.Route); r == nil || r.Owner != issuer {
			return
		}
		// New boxes, new edge: every mark of this route is measured again, while
		// the other routes keep the lamps they were given.
		s.routeClearRouteBerths(c.Route)
		_ = s.routes.SetRectangles(c.Route, c.Load, c.Drop)
		// The drop rectangle moved, so the ground it now covers is claimed the
		// same way the rectangle that created the route claimed its own.
		s.clearBoxFeatures(c.Drop, tick)
	case TransportRouteAssign:
		r := s.routes.Route(c.Route)
		if r == nil || r.Owner != issuer {
			return
		}
		if s.Units == nil {
			return
		}
		u := s.Units.Unit(c.Member.Handle)
		if u == nil || u.Dying || u.Owner != issuer {
			return
		}
		// The handle is the identity the player pointed at and the body is the
		// authority on its own serial. A client whose view of a hull is one
		// assignment old -- the hull was recycled, or it left the route by hand
		// and the client kept the serial it was shown -- sent a serial this side
		// no longer holds, and the assignment was dropped without a word: the
		// hull could never be put back on a route it had just left. Take the
		// hull at its current serial instead.
		// A carrier has to have somewhere on this route to walk. Every lamp of
		// the boxes is asked, once, here: a route whose lamps all sit on ground
		// this carrier cannot stand on has no berth for it, and a carrier that
		// joins one is handed a leg it can never close and waits on it for the
		// rest of the battle. Refusing the join is the honest answer -- the
		// player sees it did not go on, instead of watching it stall.
		if !s.routeCarrierFitsRoute(r, u) {
			return
		}
		member := c.Member
		member.AllocSeq = u.AllocationSerial
		// The lamp is the route's to hand out, never the caller's to send. A
		// client keeps the roster it was shown, and that roster carries the lamp
		// each hull held -- so handing the hull back sent its old lamp index in
		// with it, and Assign wrote that index straight onto the member. If the
		// lamp had been given to a hull that stayed, the returning hull was now
		// bound to a lamp another carrier was standing on, which is exactly the
		// "it came back on a lamp that was not free" report. Zero means "no lamp
		// yet" and the dispatcher picks one from what is actually free.
		member.Lane = 0
		// A route carries a roster, not one hull. The table owns the membership
		// rules -- a hull already on these boxes is a no-op, one working another
		// route moves here because the newer order is the player's intent, and a
		// full list refuses [orders.RouteTable.Assign] -- so refusing every
		// assignment to a staffed route left the roster stuck at whoever drew
		// the boxes and made RouteMembersMax unreachable.
		_ = s.routes.Assign(c.Route, member)
	case TransportRouteUnassign:
		r := s.routes.Route(c.Route)
		if r == nil || r.Owner != issuer {
			return
		}
		if s.routes.Unassign(c.Route, c.Member.Handle, c.Member.AllocSeq) {
			// The same leave path the hand order takes. This command used to drop
			// the member and the berths and nothing else, so every per-handle mark
			// the dispatcher kept for that hull stayed behind -- its lamp, its
			// refusals, its walk side -- and a hull taken off the card and put
			// back was handed the lamps it had already been refused and sent
			// nowhere at all.
			s.routeForgetCarrier(r, c.Member)
			break
		}
		// Same stale-serial case as the assignment above, and here it is what
		// kept a hull on a route the player had already taken it off: the entry
		// stayed on the roster and every later order worked it again.
		{
			for _, m := range r.Members {
				if m.Handle != c.Member.Handle {
					continue
				}
				if s.routes.Unassign(c.Route, m.Handle, m.AllocSeq) {
					s.routeForgetCarrier(r, m)
				}
				break
			}
		}
	}
}

// transportRouteFrameStatus is the published view of the table: every route the
// viewing seat owns or is allied with. Enemies do not see a route at all, so the
// boxes on the ground are always someone the viewer may watch work
// [DESIGN_TRANSPORT_ROUTES §9].
//
// The scratch slice is reused between ticks: the view is published every tick
// and a battle with routes should not allocate one slice per tick for it.
func (s *Session) transportRouteFrameStatus(tick uint32) []frame.TransportRouteView {
	if s == nil || s.routes.Len() == 0 {
		s.routeViews = s.routeViews[:0]
		return nil
	}
	s.routeViews = s.routeViews[:0]
	for i := 0; i < s.routes.Len(); i++ {
		r := s.routes.RouteAt(i)
		if r == nil {
			continue
		}
		if int(r.Owner) != int(s.LocalOwner) && !s.ownersAllied(int(r.Owner), int(s.LocalOwner)) {
			continue
		}
		s.routeViews = append(s.routeViews, frame.TransportRouteView{
			Owner: r.Owner, ID: r.ID,
			LoadX: r.Load.X, LoadZ: r.Load.Z, LoadW: r.Load.W, LoadH: r.Load.H,
			DropX: r.Drop.X, DropZ: r.Drop.Z, DropW: r.Drop.W, DropH: r.Drop.H,
			Members: uint8(len(r.Members)), Tick: tick,
		})
	}
	return s.routeViews
}

// setTransportLeg switches the load/unload branch. It is battle-wide on
// purpose: the branch changes what a tick does, so two seats running different
// ones would drift. Every seat applies the same command on the same tick, so
// the value is identical everywhere by construction.
func (s *Session) setTransportLeg(mode uint8) {
	if s == nil {
		return
	}
	if mode != TransportLegFast {
		mode = TransportLegRetail
	}
	s.transportLeg = mode
	// The branch is what the movement system composes cargo under: the fast
	// hand-load branch hangs script-lifted pieces into the hull, retail leaves
	// every piece on the hull's plane (internal/movement/cargo.go).
	s.syncTransportBranch()
}

// syncTransportBranch publishes the battle's load/unload branch to the movement
// system. The system holds a copy rather than reaching back into the session
// because the cargo composer runs inside the tick, where the session is not a
// caller. Every step republishes it, so a battle whose movement system was
// rebuilt by a restore is not left on the constructor's default.
func (s *Session) syncTransportBranch() {
	if s == nil || s.Movement == nil {
		return
	}
	s.Movement.TransportFast = s.transportLeg == TransportLegFast
}

// RestoreTransportLeg sets the branch from a save's sidecar and marks it as
// recorded, so the host's preference does not overwrite it at entry.
func (s *Session) RestoreTransportLeg(mode uint8) {
	s.setTransportLeg(mode)
	if s != nil {
		s.transportLegFromSave = true
	}
}

// TransportLegFromSave reports whether the branch came from a save.
func (s *Session) TransportLegFromSave() bool { return s != nil && s.transportLegFromSave }

// SetTransportLeg seeds the branch at battle entry. A live battle changes it by
// command, not by this call, so a recording always carries the switch.
func (s *Session) SetTransportLeg(mode uint8) { s.setTransportLeg(mode) }

// TransportLeg is the branch the battle runs under, for publication.
func (s *Session) TransportLeg() uint8 {
	if s == nil {
		return TransportLegRetail
	}
	return s.transportLeg
}

// transportLegFast reports the branch as the dispatcher consumes it.
func (s *Session) transportLegFast() bool { return s != nil && s.transportLeg == TransportLegFast }
