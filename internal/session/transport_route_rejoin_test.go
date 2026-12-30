package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

func TestRouteLeaveThenRejoin(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	truck, _ := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
	u := s.Units.Unit(truck)
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAdd,
		Load: routeTestBox(0, 0), Drop: routeTestBox(200, 0)}, 0, 0)
	var id uint32
	s.routes.Each(func(r *orders.TransportRoute) bool { id = r.ID; return true })
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAssign, Route: id,
		Member: orders.RouteMember{Handle: truck, AllocSeq: u.AllocationSerial}}, 0, 0)
	r := s.routes.Route(id)
	t.Logf("after assign members=%v", r.Members)
	if len(r.Members) != 1 {
		t.Fatalf("assign failed")
	}
	// Hand order: the hull leaves the route.
	s.routeLeaveMember(r, r.Members[0])
	t.Logf("after hand order members=%v", s.routes.Route(id).Members)
	if n := len(s.routes.Route(id).Members); n != 0 {
		t.Fatalf("hull still on the roster: %d", n)
	}
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAssign, Route: id,
		Member: orders.RouteMember{Handle: truck, AllocSeq: u.AllocationSerial}}, 0, 0)
	t.Logf("after rejoin members=%v", s.routes.Route(id).Members)
	if len(s.routes.Route(id).Members) != 1 {
		t.Fatalf("rejoin refused")
	}
}

// A hull put back on a route from across the map walks to the load side on its
// own. It used to stand where the player left it until something was loaded onto
// it by hand, because only a hull that already carried freight asked for the leg.
func TestRouteRejoinWalksTheHullToTheLoadSide(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	truck, _ := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(400), numeric.FixedFromInt(400))
	u := s.Units.Unit(truck)
	if _, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(8)); err != nil {
		t.Fatal(err)
	}
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAdd,
		Load: routeTestBox(0, 0), Drop: routeTestBox(200, 0)}, 0, 0)
	var id uint32
	s.routes.Each(func(r *orders.TransportRoute) bool { id = r.ID; return true })
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAssign, Route: id,
		Member: orders.RouteMember{Handle: truck, AllocSeq: u.AllocationSerial}}, 0, 0)
	s.setTransportLeg(TransportLegFast)
	s.stepTransportRoutes(1)
	q := orders.QueueForUnit(s.Units.Unit(truck))
	if q == nil || q.LenPrimary() == 0 {
		t.Fatalf("empty hull rejoined far away queued nothing")
	}
	head := q.PrimaryAt(0)
	if !routeTestBox(0, 0).Near(head.GoalX, head.GoalZ, numeric.FixedFromInt(16)) {
		t.Fatalf("goal %d,%d is not the load side", int64(head.GoalX)>>16, int64(head.GoalZ)>>16)
	}
}

// A stale allocation serial must not make assignment or removal silent. The
// client can hold one it was shown before the hull left the route.
func TestRouteRejoinAcceptsAStaleSerial(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	truck, _ := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
	u := s.Units.Unit(truck)
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAdd,
		Load: routeTestBox(0, 0), Drop: routeTestBox(200, 0)}, 0, 0)
	var id uint32
	s.routes.Each(func(r *orders.TransportRoute) bool { id = r.ID; return true })
	stale := u.AllocationSerial + 7
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAssign, Route: id,
		Member: orders.RouteMember{Handle: truck, AllocSeq: stale}}, 0, 0)
	if n := len(s.routes.Route(id).Members); n != 1 {
		t.Fatalf("stale serial refused the assignment: %d members", n)
	}
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteUnassign, Route: id,
		Member: orders.RouteMember{Handle: truck, AllocSeq: stale}}, 0, 0)
	if n := len(s.routes.Route(id).Members); n != 0 {
		t.Fatalf("stale serial left the hull on the roster: %d members", n)
	}
}
