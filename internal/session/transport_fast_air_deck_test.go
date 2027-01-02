package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// airDeckFixture is the hand-box fixture with a hull that flies and three idle
// pieces standing under its arm. Both sides author BMcode, so the attachment
// gate sees cargo and not a building.
func airDeckFixture(t *testing.T, deck int32) (*Session, *units.Unit, *orders.TransportRoute) {
	t.Helper()
	s, carrierDef, cargoDef := handFixture(t)
	carrierDef.CanFly = true
	carrierDef.TransportCapacity = deck
	plane, err := s.Units.Create(carrierDef, 0, numeric.FixedFromInt(40), 0, numeric.FixedFromInt(40))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		// Create is (def, owner, x, y, z). The pieces stand half a cell apart
		// under the hull's arm, all of them on the load side of the box.
		if _, err := s.Units.Create(cargoDef, 0, numeric.FixedFromInt(int64(40+8*i)), 0, numeric.FixedFromInt(40)); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	hull := s.Units.Unit(plane)
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: hull.AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	return s, hull, s.routes.Route(id)
}

// TestFastAirCarrierTakesEverythingUnderTheArm is the fast leg's one sweep: an
// aircraft that has reached the load lamp lifts every piece its arm covers in
// that one pass, instead of carrying one piece a trip.
//
// Three pieces of one load are why this is a sweep and not a single lift: the
// candidate test used to refuse the second piece to any flying carrier, and the
// air job left for the drop the moment it held one. Retail keeps its one piece
// (the load executor's empty-hold gate), so this is the fast leg's own rule.
func TestFastAirCarrierTakesEverythingUnderTheArm(t *testing.T) {
	s, hull, r := airDeckFixture(t, 15)
	if !s.routeAttachEngine(hull, r, 1) {
		t.Fatal("the sweep lifted nothing")
	}
	if got := len(hull.Attachment.Cargo); got != 3 {
		t.Fatalf("hold after one sweep = %d pieces, want 3", got)
	}
}

// The sweep stops at the declared deck and leaves the rest standing: the deck is
// what ends a sweep, not the aircraft leaving.
func TestFastAirCarrierSweepStopsAtTheDeck(t *testing.T) {
	s, hull, r := airDeckFixture(t, 2)
	s.routeAttachEngine(hull, r, 1)
	if got := len(hull.Attachment.Cargo); got != 2 {
		t.Fatalf("hold after a sweep with a deck of 2 = %d pieces, want 2", got)
	}
}

// The air job itself is the tick the sweep happens on: an aircraft standing on
// its load lamp takes the whole arm in one pass and reports work, so the next
// tick is already the flight to the drop.
func TestFastAirJobSweepsTheLampInOneTick(t *testing.T) {
	s, hull, r := airDeckFixture(t, 15)
	x, z, ok := s.routeEdgeBerth(r, hull, r.Load, routeSlot{})
	if !ok {
		t.Fatal("the load box gave the aircraft no lamp")
	}
	hull.X, hull.Z = x, z
	if !s.routeAirJob(hull, r, 1, routeSlot{}) {
		t.Fatal("the air job did no work on the tick it stood on the lamp")
	}
	if got := len(hull.Attachment.Cargo); got != 3 {
		t.Fatalf("hold after the air job = %d pieces, want 3", got)
	}
}
