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
