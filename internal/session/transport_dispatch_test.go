package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// dispatchFixture is the smallest battle a route can run in: a unit pool, an
// empty terrain above sea level, and two definitions — a carrier that can load
// three units and a fair-sized cargo.
func dispatchFixture(t *testing.T) (*Session, *content.UnitDef, *content.UnitDef) {
	t.Helper()
	carrier := &content.UnitDef{
		DefinitionHeader:  content.DefinitionHeader{CanonicalKey: "routetruck"},
		UnitName:          "routetruck",
		MaxDamage:         1000,
		DamageModifier:    65536,
		CanMove:           true,
		CanLoad:           true,
		TransportCapacity: 3,
		TransportSize:     3,
		FootprintX:        3,
		FootprintZ:        3,
	}
	cargo := &content.UnitDef{
		DefinitionHeader: content.DefinitionHeader{CanonicalKey: "routeinf"},
		UnitName:         "routeinf",
		MaxDamage:        100,
		DamageModifier:   65536,
		CanMove:          true,
		FootprintX:       1,
		FootprintZ:       1,
		// Hold volume is footprint area times model height: one of these fills
		// a third of the fixture carrier's hold (capacity 3 x 60).
		ModelTop: 60,
	}
	cat := &content.Catalog{Units: map[string]*content.UnitDef{
		carrier.CanonicalKey: carrier, cargo.CanonicalKey: cargo,
	}}
	w := newSessionFixtureWorld(32, cat)
	ter := &world.Terrain{CellW: 4, CellH: 4, Plot: make([]world.PlotCell, 16), SeaLevel: 20}
	s := &Session{Units: w, Catalog: cat, World: ter}
	return s, carrier, cargo
}

func TestDispatchPicksTheNearestAdmissibleCandidate(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	truck, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
	if err != nil {
		t.Fatal(err)
	}
	near, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(8))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(56)); err != nil {
		t.Fatal(err)
	}
	// Outside the box: admissible everywhere else, but the box is the route.
	if _, err := s.Units.Create(cargoDef, 0, numeric.FixedFromInt(200), numeric.FixedFromInt(40), 0); err != nil {
		t.Fatal(err)
	}

	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: truck, AllocSeq: s.Units.Unit(truck).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.stepTransportRoutes(1)

	q := orders.QueueForUnit(s.Units.Unit(truck))
	if q == nil || q.LenPrimary() != 1 {
		t.Fatalf("carrier queue after dispatch: %v", q)
	}
	n := q.PrimaryAt(0)
	if n.ID != orders.Lookup(routePickupOrder) {
		t.Fatalf("job id = %d, want Ground_Pickup", n.ID)
	}
	if n.Target != near {
		t.Fatalf("job target = %d, want the nearest candidate %d", n.Target, near)
	}
	if got := s.routeCargo[near]; got != id {
		t.Fatalf("claim on the candidate = %d, want route %d", got, id)
	}
}

// A reserved candidate belongs to one route: the second route's carrier must
// take the other one, not walk to the same unit.
func TestDispatchReservationKeepsTwoRoutesApart(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	a, _ := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
	b, _ := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(9))
	first, _ := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(8))
	second, _ := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(16))

	idA, _ := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	idB, _ := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	_ = s.routes.Assign(idA, orders.RouteMember{Handle: a, AllocSeq: s.Units.Unit(a).AllocationSerial})
	_ = s.routes.Assign(idB, orders.RouteMember{Handle: b, AllocSeq: s.Units.Unit(b).AllocationSerial})
	s.stepTransportRoutes(1)

	qa := orders.QueueForUnit(s.Units.Unit(a))
	qb := orders.QueueForUnit(s.Units.Unit(b))
	if qa == nil || qa.LenPrimary() != 1 || qb == nil || qb.LenPrimary() != 1 {
		t.Fatalf("both carriers should hold one job: a=%v b=%v", qa, qb)
	}
	if qa.PrimaryAt(0).Target != first || qb.PrimaryAt(0).Target != second {
		t.Fatalf("targets = %d,%d want %d,%d",
			qa.PrimaryAt(0).Target, qb.PrimaryAt(0).Target, first, second)
	}
}

// An empty box leaves the carrier alone: no job, no claim, no movement. The
// route says nothing this tick and asks again next tick.
func TestDispatchIdlesWhenTheBoxIsEmpty(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	truck, _ := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
	id, _ := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	_ = s.routes.Assign(id, orders.RouteMember{Handle: truck, AllocSeq: s.Units.Unit(truck).AllocationSerial})
	s.stepTransportRoutes(1)
	q := orders.QueueForUnit(s.Units.Unit(truck))
	if q != nil && q.LenPrimary() != 0 {
		t.Fatalf("an empty box produced a job: %v", q.PrimaryAt(0))
	}
	if len(s.routeCargo) != 0 {
		t.Fatalf("an empty box claimed %d units", len(s.routeCargo))
	}
}

// A carrier already carrying is not "full" until its deck is: the count is the
// definition's content.UnitDef.TransportCountLimit, so the fixture's hold of
// three keeps taking what the box still offers at two aboard and stops at
// three. Reading the deck is what keeps a script-only hull from queueing past
// it forever.
func TestDispatchCarrierWithCargoKeepsLoading(t *testing.T) {
	for _, tc := range []struct {
		name   string
		aboard int
		pickup bool
	}{
		{"one short of the deck", 2, true},
		{"at the deck", 3, false},
	} {
		s, carrierDef, cargoDef := dispatchFixture(t)
		truck, _ := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
		one, _ := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(8))
		cargo := make([]pool.Handle, tc.aboard)
		for i := range cargo {
			cargo[i] = one
		}
		s.Units.Unit(truck).Attachment.Cargo = cargo
		id, _ := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
		_ = s.routes.Assign(id, orders.RouteMember{Handle: truck, AllocSeq: s.Units.Unit(truck).AllocationSerial})
		s.stepTransportRoutes(1)
		q := orders.QueueForUnit(s.Units.Unit(truck))
		pickup := q != nil && q.LenPrimary() == 1 && q.PrimaryAt(0).ID == orders.Lookup(routePickupOrder)
		if pickup != tc.pickup {
			t.Fatalf("%s: pickup queued = %v, want %v (queue %v)", tc.name, pickup, tc.pickup, q)
		}
	}
}

// The two legs differ in cadence, not in the queue they leave behind: the
// retail leg asks the script for one pick-up record and lets the arm swing do
// the rest, while the fast leg links the pieces itself and queues nothing.
func TestDispatchLegsDifferInCadenceNotInGates(t *testing.T) {
	for _, fast := range []bool{false, true} {
		s, _, cargoDef := dispatchFixture(t)
		truck, _ := s.Units.Create(nil, 0, 0, numeric.FixedFromInt(40), 0)
		_ = truck
		s, carrierDef, cargoDef := dispatchFixture(t)
		truck, _ = s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
		for i := 0; i < 4; i++ {
			if _, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(int64(8+i*8))); err != nil {
				t.Fatal(err)
			}
		}
		id, _ := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
		_ = s.routes.Assign(id, orders.RouteMember{Handle: truck, AllocSeq: s.Units.Unit(truck).AllocationSerial})
		if fast {
			s.setTransportLeg(TransportLegFast)
		}
		s.stepTransportRoutes(1)

		q := orders.QueueForUnit(s.Units.Unit(truck))
		if fast {
			// No movement system in this fixture, so the link cannot land: the
			// point is that the fast leg queues no script record to try it later.
			if q != nil && q.LenPrimary() != 0 {
				t.Fatalf("fast leg queued %d records, want none", q.LenPrimary())
			}
			continue
		}
		if q == nil || q.LenPrimary() != 1 {
			t.Fatalf("retail leg jobs = %v, want one pick-up record", q)
		}
		if got := q.PrimaryAt(0).ID; got != orders.Lookup(routePickupOrder) {
			t.Fatalf("retail leg job = %d, want Ground_Pickup", got)
		}
		if got := len(s.routeCargo); got != 1 {
			t.Fatalf("retail leg claims = %d, want 1", got)
		}
	}
}

// A fast carrier whose hold is not empty and whose box is dry heads for the
// drop box: there is nothing left to lift, and the engine keeps no count that
// would have sent it looking for more.
func TestDispatchFastLegDropsTheHoldWhenTheBoxIsDry(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	truck, _ := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
	one, _ := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(300), numeric.FixedFromInt(300))
	s.Units.Unit(truck).Attachment.Cargo = []pool.Handle{one, one, one}
	s.setTransportLeg(TransportLegFast)
	id, _ := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	_ = s.routes.Assign(id, orders.RouteMember{Handle: truck, AllocSeq: s.Units.Unit(truck).AllocationSerial})
	s.stepTransportRoutes(1)
	q := orders.QueueForUnit(s.Units.Unit(truck))
	if q == nil || q.LenPrimary() != 1 {
		t.Fatalf("full hold: jobs = %v, want one move to the drop box", q)
	}
	if got := q.PrimaryAt(0).ID; got != orders.Lookup("Move_Ground") {
		t.Fatalf("full hold job = %d, want Move", got)
	}
	// The berth sits just off the rim, not inside the box: a hull that parked on
	// the rim would fight the cargo for the cells it is unloading onto.
	if !routeTestBox(200, 0).Near(q.PrimaryAt(0).GoalX, q.PrimaryAt(0).GoalZ, routeBerthStand) {
		t.Fatalf("move goal %v is not alongside the drop box", q.PrimaryAt(0))
	}
}

// The reach test is what lets a hull that cannot beach itself still work a box
// standing on the shore.
func TestRouteInReachCoversTheBoxAndItsNeighbourhood(t *testing.T) {
	s, _, cargoDef := dispatchFixture(t)
	box := orders.RouteRect{W: numeric.Fixed(16 << 16), H: numeric.Fixed(16 << 16)}
	at := func(x, z int64) *units.Unit {
		h, err := s.Units.Create(cargoDef, 0, 0, numeric.Fixed(x<<16), numeric.Fixed(z<<16))
		if err != nil {
			t.Fatal(err)
		}
		return s.Units.Unit(h)
	}
	if !s.routeInReach(box, at(8, 8)) {
		t.Fatal("a hull standing in the box is out of reach")
	}
	if !s.routeInReach(box, at(4, 30)) {
		t.Fatal("a hull fourteen units off the edge is out of the six-cell reach")
	}
	if s.routeInReach(box, at(4, 150)) {
		t.Fatal("a hull a hundred and fifty units off the edge is in reach")
	}
}
