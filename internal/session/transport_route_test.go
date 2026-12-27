package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

func routeTestBox(x, z int32) orders.RouteRect {
	return orders.RouteRect{
		X: numeric.Fixed(int64(x) << 16), Z: numeric.Fixed(int64(z) << 16),
		W: numeric.Fixed(64 << 16), H: numeric.Fixed(64 << 16),
	}
}

// smallRouteTestBox is the same box at half the span, so a pair of them fits
// inside the sixteen-cell fixture map. A full-size box fills the map on its own,
// and a second one lands off it, where there is no legal ground to stand on and
// therefore no berth to check.
func smallRouteTestBox(x, z int32) orders.RouteRect {
	return orders.RouteRect{
		X: numeric.Fixed(int64(x) << 16), Z: numeric.Fixed(int64(z) << 16),
		W: numeric.Fixed(32 << 16), H: numeric.Fixed(32 << 16),
	}
}

// The pass is safe on a battle with no routes and on a session whose unit view
// is not installed: it is called from the phase registry every tick, so it may
// not assume either.
func TestStepTransportRoutesWithoutRoutesOrUnits(t *testing.T) {
	var s Session
	s.stepTransportRoutes(1)
	if s.routes.Len() != 0 {
		t.Fatalf("the empty pass created %d routes", s.routes.Len())
	}
	s.Units = &units.World{}
	id, err := s.routes.Create(1, routeTestBox(0, 0), routeTestBox(128, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: pool.Handle(5), AllocSeq: 7}); err != nil {
		t.Fatal(err)
	}
	s.stepTransportRoutes(2)
	// A slot the unit view cannot resolve is a stale membership, so the pass
	// drops it before it can hand that stranger a job.
	if r := s.routes.Route(id); len(r.Members) != 0 {
		t.Fatalf("members after a pass over a missing unit: %+v", r.Members)
	}
}

// Dead members prune, live ones stay. The sequence is the identity: a handle
// that resolves but carries another sequence belongs to a different unit.
func TestPruneRouteMembersDropsDeadAndRecycled(t *testing.T) {
	var s Session
	s.Units = &units.World{}
	id, err := s.routes.Create(1, routeTestBox(0, 0), routeTestBox(128, 0))
	if err != nil {
		t.Fatal(err)
	}
	live := orders.RouteMember{Handle: pool.Handle(1), AllocSeq: 1}
	stale := orders.RouteMember{Handle: pool.Handle(2), AllocSeq: 2}
	for _, m := range []orders.RouteMember{live, stale} {
		if err := s.routes.Assign(id, m); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing resolves in a bare World, so both go: this asserts the pass does
	// not keep a membership it cannot prove is still the same unit.
	s.pruneRouteMembers()
	if r := s.routes.Route(id); len(r.Members) != 0 {
		t.Fatalf("prune kept %+v", r.Members)
	}
}

// The checksum covers the table: identities, rectangles, members and the
// cursor. Two clients that disagree about who goes next disagree here first.
func TestUnitStateChecksumCoversRoutes(t *testing.T) {
	s := &Session{}
	before := s.UnitStateChecksum()

	id, err := s.routes.Create(1, routeTestBox(0, 0), routeTestBox(128, 0))
	if err != nil {
		t.Fatal(err)
	}
	created := s.UnitStateChecksum()
	if created == before {
		t.Fatal("creating a route did not reach the checksum")
	}

	if err := s.routes.Assign(id, orders.RouteMember{Handle: pool.Handle(3), AllocSeq: 9}); err != nil {
		t.Fatal(err)
	}
	assigned := s.UnitStateChecksum()
	if assigned == created {
		t.Fatal("a member did not reach the checksum")
	}

	// The cursor is dispatched state, so moving it alone must be visible.
	s.routes.Route(id).Cursor = 1
	cursored := s.UnitStateChecksum()
	if cursored == assigned {
		t.Fatal("the round-robin cursor did not reach the checksum")
	}

	// Deleting the route stops dispatch but does not rewind the counter: a
	// replay that still refers to the identity must not see it reused.
	if !s.routes.Remove(id) {
		t.Fatal("remove refused")
	}
	removed := s.UnitStateChecksum()
	if removed == before {
		t.Fatal("the identity counter is not covered by the checksum")
	}
}

// A route belongs to the seat that created it: create stamps the issuer, and
// every later operation on it from another seat is refused.
func TestApplyTransportRouteOwnership(t *testing.T) {
	var s Session
	add := HumanTransportRouteCommand{Op: TransportRouteAdd, Load: routeTestBox(0, 0), Drop: routeTestBox(128, 0)}
	s.applyTransportRoute(add, 1, 1)
	if s.routes.Len() != 1 {
		t.Fatalf("create left %d routes", s.routes.Len())
	}
	id := s.routes.RouteAt(0).ID
	if r := s.routes.Route(id); r.Owner != 1 {
		t.Fatalf("owner %d, want the issuer", r.Owner)
	}

	// Another seat moves it, deletes it and staffs it: all three are no-ops.
	other := HumanTransportRouteCommand{Op: TransportRouteMove, Route: id,
		Load: routeTestBox(0, 0), Drop: routeTestBox(64, 0)}
	s.applyTransportRoute(other, 2, 2)
	if r := s.routes.Route(id); r.Drop.X != routeTestBox(128, 0).X {
		t.Fatal("a foreign seat moved the rectangles")
	}
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteRemove, Route: id}, 2, 3)
	if s.routes.Len() != 1 {
		t.Fatal("a foreign seat deleted the route")
	}

	// The owner's own move and delete land.
	s.applyTransportRoute(other, 1, 4)
	if r := s.routes.Route(id); r.Drop.X != routeTestBox(64, 0).X {
		t.Fatal("the owner's move did not land")
	}
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteRemove, Route: id}, 1, 5)
	if s.routes.Len() != 0 {
		t.Fatal("the owner's delete did not land")
	}
}

// Staffing needs a live unit of the issuer's own, carrying the sequence the
// command names. Without a unit view nothing can satisfy that, so the
// membership is refused rather than trusted.
func TestApplyTransportRouteAssignNeedsTheUnit(t *testing.T) {
	var s Session
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAdd,
		Load: routeTestBox(0, 0), Drop: routeTestBox(128, 0)}, 1, 1)
	id := s.routes.RouteAt(0).ID
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAssign, Route: id,
		Member: orders.RouteMember{Handle: pool.Handle(2), AllocSeq: 3}}, 1, 2)
	if r := s.routes.Route(id); len(r.Members) != 0 {
		t.Fatalf("members %+v without a unit view", r.Members)
	}
}

// A second hull joins a staffed route. The roster is what RouteMembersMax
// bounds, and the table already applies the two membership rules that matter --
// a repeated assignment is a no-op and a hull working another route moves here
// -- so a route that refused everyone after its first carrier could never be
// reinforced.
func TestApplyTransportRouteAssignAddsASecondCarrier(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	member := func(h pool.Handle) orders.RouteMember {
		u := s.Units.Unit(h)
		if u == nil {
			t.Fatalf("unit %v is not in the pool", h)
		}
		return orders.RouteMember{Handle: h, AllocSeq: u.AllocationSerial}
	}
	first, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(24))
	if err != nil {
		t.Fatal(err)
	}
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAdd,
		Load: smallRouteTestBox(0, 0), Drop: smallRouteTestBox(32, 0), Member: member(first)}, 0, 1)
	id := s.routes.RouteAt(0).ID
	if got := len(s.routes.Route(id).Members); got != 1 {
		t.Fatalf("creation staffed %d members, want the carrier that drew the boxes", got)
	}
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAssign,
		Route: id, Member: member(second)}, 0, 2)
	members := s.routes.Route(id).Members
	if len(members) != 2 || members[1].Handle != second || members[1].AllocSeq != member(second).AllocSeq {
		t.Fatalf("members %+v, want the second carrier appended", members)
	}
	// The same assignment again changes nothing: a repeated click must not
	// stack a duplicate entry the dispatcher would hand the same work twice.
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAssign,
		Route: id, Member: member(second)}, 0, 3)
	if got := len(s.routes.Route(id).Members); got != 2 {
		t.Fatalf("members after a repeated assignment = %d, want 2", got)
	}
}

// A mark already on the edge stays put. The roster grows one hull at a time and
// a carrier that has been waiting on its lamp must not walk to a new one because
// a mate joined behind it.
func TestRouteLockKeepsAMarkAlreadyOnTheEdge(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	h, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
	if err != nil {
		t.Fatal(err)
	}
	u := s.Units.Unit(h)
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAdd,
		Load: routeTestBox(0, 0), Drop: routeTestBox(128, 0),
		Member: orders.RouteMember{Handle: h, AllocSeq: u.AllocationSerial}}, 0, 1)
	key := routeBerthKey{handle: h, drop: false}
	if _, marked := s.routeBerths[key]; !marked {
		t.Fatal("drawing the boxes left the carrier without a loading mark")
	}
	// A mark the table already holds is read back, not measured again.
	sentinel := [2]numeric.Fixed{numeric.FixedFromInt(1234), numeric.FixedFromInt(5678)}
	s.routeBerths[key] = sentinel
	s.routeLockAllBerths()
	if got := s.routeBerths[key]; got != sentinel {
		t.Fatalf("mark = %v after a lock, want the one already on the edge %v", got, sentinel)
	}
}

// A second carrier joins the roster and takes a lamp of its own: the berth of
// the hull that drew the boxes does not move, and the two do not share a mark.
func TestAssignGivesTheNewcomerItsOwnLamp(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	member := func(h pool.Handle) orders.RouteMember {
		u := s.Units.Unit(h)
		if u == nil {
			t.Fatalf("unit %v is not in the pool", h)
		}
		return orders.RouteMember{Handle: h, AllocSeq: u.AllocationSerial}
	}
	first, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
	if err != nil {
		t.Fatal(err)
	}
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAdd,
		Load: smallRouteTestBox(0, 0), Drop: smallRouteTestBox(32, 0), Member: member(first)}, 0, 1)
	id := s.routes.RouteAt(0).ID
	loadMark, dropMark := s.routeBerths[routeBerthKey{handle: first, drop: false}], s.routeBerths[routeBerthKey{handle: first, drop: true}]

	second, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(24))
	if err != nil {
		t.Fatal(err)
	}
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAssign,
		Route: id, Member: member(second)}, 0, 2)

	if got := s.routeBerths[routeBerthKey{handle: first, drop: false}]; got != loadMark {
		t.Fatalf("the first hull's loading mark moved to %v, want %v", got, loadMark)
	}
	if got := s.routeBerths[routeBerthKey{handle: first, drop: true}]; got != dropMark {
		t.Fatalf("the first hull's unloading mark moved to %v, want %v", got, dropMark)
	}
	for _, drop := range []bool{false, true} {
		key := routeBerthKey{handle: second, drop: drop}
		mark, marked := s.routeBerths[key]
		if !marked {
			t.Fatalf("the newcomer has no mark on the %v end", drop)
		}
		if mark == loadMark || mark == dropMark {
			t.Fatalf("the newcomer stands on a mate's mark %v", mark)
		}
	}
}
