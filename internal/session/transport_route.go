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
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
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
func (s *Session) applyTransportRoute(c HumanTransportRouteCommand, issuer uint8, tick uint32) {
	_ = tick
	// The berth of every hull on the route is settled here, once, when the route
	// or its roster changes -- never searched for again while it runs.
	defer s.routeLockAllBerths()
	switch c.Op {
	case TransportRouteAdd:
		if c.Route != 0 {
			return
		}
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
	case TransportRouteAssign:
		r := s.routes.Route(c.Route)
		if r == nil || r.Owner != issuer {
			return
		}
		if s.Units == nil {
			return
		}
		u := s.Units.Unit(c.Member.Handle)
		if u == nil || u.Dying || u.Owner != issuer || u.AllocationSerial != c.Member.AllocSeq {
			return
		}
		// A route carries a roster, not one hull. The table owns the membership
		// rules -- a hull already on these boxes is a no-op, one working another
		// route moves here because the newer order is the player's intent, and a
		// full list refuses [orders.RouteTable.Assign] -- so refusing every
		// assignment to a staffed route left the roster stuck at whoever drew
		// the boxes and made RouteMembersMax unreachable.
		_ = s.routes.Assign(c.Route, c.Member)
	case TransportRouteUnassign:
		if r := s.routes.Route(c.Route); r == nil || r.Owner != issuer {
			return
		}
		if s.routes.Unassign(c.Route, c.Member.Handle, c.Member.AllocSeq) {
			// The hull that left holds no lamp any more; its mates keep theirs.
			s.routeClearMemberBerths(c.Member)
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
			// Numbered tells the painter this route stands on the crossing's
			// numbered sheet, so the plate lights that sheet's six lamps and the
			// six lanes are drawn between them.
			Numbered: s.routeNumberedLanes,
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
