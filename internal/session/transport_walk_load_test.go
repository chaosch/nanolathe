package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// The walk leg works its load end the way the lifting branch does: standing on
// its mark, it lifts, it waves the box in, and it stays there until the hold is
// full or its wait runs out. Turning round on arrival turned the hull on the
// first tick it stood still -- with the box empty it took nothing and with the
// box full it left half a load behind.
//
//	set NANOLATHE_RETAIL_ASSETS=<install root>
//	go test ./internal/session -run TestWalkLoadEndWaitsOutItsWindow -v
func TestWalkLoadEndWaitsOutItsWindow(t *testing.T) {
	s, truck := fastFixture(t)
	s.SetRouteWalkOnly(true)
	r := s.routes.Route(1)
	if r == nil {
		t.Fatal("route missing")
	}
	u := s.Units.Unit(truck.handle)
	x, z, ok := s.routeEdgeBerth(r, u, r.Load, s.routeSlotOf(r, r.Members[0]))
	if !ok {
		t.Fatal("no load berth")
	}
	u.X, u.Z = x, z
	u.Move.Speed = 0
	// Nothing to lift anywhere near the box: the pieces of the fixture are put
	// out of arm range so the window is the only thing that can turn the hull.
	s.Units.ForEachPlayerSliceLive(0, func(c *units.Unit) {
		if c == nil || c.Handle == truck.handle {
			return
		}
		c.X, c.Z = numeric.FixedFromInt(600), numeric.FixedFromInt(600)
	})

	tick := uint32(0)
	step := func(n int) {
		for i := 0; i < n; i++ {
			tick++
			s.stepTransportRoutes(tick)
		}
	}
	step(1)
	if s.routeWalkSide[truck.handle] {
		t.Fatal("turned round on arrival with an empty box")
	}
	step(int(routeHoldTimeout) - 2)
	if s.routeWalkSide[truck.handle] {
		t.Fatal("turned round before its wait ran out")
	}
	step(4)
	if !s.routeWalkSide[truck.handle] {
		t.Fatal("never turned round after the wait ran out")
	}
}

// A piece lifted inside the window keeps the hull loading: the clock is stamped
// again per piece, so a box that keeps handing freight keeps the hull at the load
// end instead of sending it off with what it happened to have.
//
//	set NANOLATHE_RETAIL_ASSETS=<install root>
//	go test ./internal/session -run TestWalkLoadEndRestampsItsWindow -v
func TestWalkLoadEndRestampsItsWindow(t *testing.T) {
	s, truck := fastFixture(t)
	s.SetRouteWalkOnly(true)
	r := s.routes.Route(1)
	if r == nil {
		t.Fatal("route missing")
	}
	u := s.Units.Unit(truck.handle)
	x, z, ok := s.routeEdgeBerth(r, u, r.Load, s.routeSlotOf(r, r.Members[0]))
	if !ok {
		t.Fatal("no load berth")
	}
	u.X, u.Z = x, z
	u.Move.Speed = 0
	if len(u.Attachment.Cargo) != 0 {
		t.Fatalf("fixture starts loaded: %d", len(u.Attachment.Cargo))
	}

	tick := uint32(0)
	step := func(n int) {
		for i := 0; i < n; i++ {
			tick++
			s.stepTransportRoutes(tick)
		}
	}
	step(1)
	if s.routeWalkSide[truck.handle] {
		t.Fatal("turned round on arrival")
	}
	if len(u.Attachment.Cargo) == 0 {
		t.Fatal("lifted nothing from a box the fixture filled")
	}
	// The lift restamped the clock: just short of the window from the lift, and
	// the hull is still at the load end rather than on its way to the drop.
	start, ok := s.routeHoldAt[truck.handle]
	if !ok {
		t.Fatal("no window stamped by the lift")
	}
	step(int(routeHoldTimeout) - 2)
	if s.routeWalkSide[truck.handle] {
		t.Fatal("turned round inside the window the lift opened")
	}
	if at, _ := s.routeHoldAt[truck.handle]; at != start {
		t.Fatalf("window moved on its own: %d -> %d", start, at)
	}
}
