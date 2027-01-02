package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/movement"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// fastFixture is a battle a fast leg can actually work in: a movement system
// bound to the pool, a carrier standing in the box and two pieces beside it.
func fastFixture(t *testing.T) (*Session, *devUnit) {
	t.Helper()
	s, carrierDef, cargoDef := dispatchFixture(t)
	// A definition with no bmcode is a building to the engine, and a building is
	// never cargo: the fixture has to be a real mobile unit.
	carrierDef.BMCode = 1
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	truck, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(30), numeric.FixedFromInt(20))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(30), numeric.FixedFromInt(int64(22+i*2))); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: truck, AllocSeq: s.Units.Unit(truck).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	return s, &devUnit{handle: truck}
}

type devUnit struct{ handle pool.Handle }

// The fast leg must actually link the pieces: a box with carriers beside it is
// the whole point of the branch.
func TestFastLegLinksTheBoxInOnePass(t *testing.T) {
	s, truck := fastFixture(t)
	s.stepTransportRoutes(1)
	u := s.Units.Unit(truck.handle)
	if u == nil {
		t.Fatal("carrier missing")
	}
	if got := len(u.Attachment.Cargo); got != 2 {
		t.Fatalf("linked %d pieces, want 2", got)
	}
}

// An air carrier is not a one-shot: it lifts what fits, flies the hold to the
// drop box, sets it down, and comes back for the next load. This is the run the
// old loop failed — the hull died at the load box after one trip — so the test
// drives two complete trips over the same route and counts them.
func TestFastLegAirCarrierKeepsWorking(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	// Flat land above a sea at zero: the drop box has to accept a real cell, so
	// the fixture terrain is large enough to hold both boxes.
	s.World = &world.Terrain{CellW: 16, CellH: 16, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 32*32)
	for i := range s.World.Plot {
		// Flat land above the sea line with the feature slot empty: a cell with a
		// feature index is occupied and would refuse every drop, and a height at
		// the sea line reads as water, which an aircraft may not release over.
		s.World.Plot[i][4] = 4
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	carrierDef.CanFly = true
	carrierDef.TransportCapacity = 1
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)

	plane, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(30), 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(30), numeric.FixedFromInt(int64(56+i*4))); err != nil {
			t.Fatal(err)
		}
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: s.Units.Unit(plane).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	u := s.Units.Unit(plane)
	// The hull only lifts what is under its fuselage [04 §10.2 VTOL_Pickup
	// phase 1], and this fixture runs no flight model, so every leg is staged by
	// placing the hull where the leg would have flown it.
	toLamp := func() {
		t.Helper()
		x, z, ok := s.routeEdgeBerth(s.routes.Route(id), u, routeTestBox(0, 0), routeSlot{})
		if !ok {
			t.Fatal("no load lamp for the carrier")
		}
		u.X, u.Z = x, z
	}
	flyOver := func() {
		t.Helper()
		// A lamp can stand within the overhead radius of a piece, in which case the
		// step above has already lifted it and there is nothing left on offer. The
		// lift is still the one the leg makes over the piece, not a remote grab.
		if len(u.Attachment.Cargo) > 0 {
			return
		}
		cand := s.routeAirCargo(s.routes.Route(id), u)
		if cand == nil {
			t.Fatal("no piece on offer")
		}
		u.X, u.Z = cand.X, cand.Z
	}

	// Trip one: the hull goes to its load lamp, is sent for a piece, then arrives
	// over it.
	toLamp()
	s.stepTransportRoutes(1)
	flyOver()
	s.stepTransportRoutes(2)
	if got := len(u.Attachment.Cargo); got != 1 {
		t.Fatalf("first load: hold %d, want 1", got)
	}
	// Carry it to the drop stop and let the leg set it down. The hull is placed
	// there instead of flown, because the point of the test is the route's state
	// machine and not the flight model -- and the stop it releases at is its drop
	// lamp, not the middle of the drop box.
	rx, rz, ok := s.routeAirDropRamp(s.routes.Route(id), u)
	if !ok {
		t.Fatal("no drop stop for the carrier")
	}
	u.X, u.Z = rx, rz
	s.stepTransportRoutes(2)
	if got := len(u.Attachment.Cargo); got != 0 {
		t.Fatalf("first drop: hold %d, want 0", got)
	}
	// Trip two: back to its lamp, and it must load again rather than idle.
	toLamp()
	s.stepTransportRoutes(3)
	flyOver()
	s.stepTransportRoutes(4)
	if got := len(u.Attachment.Cargo); got != 1 {
		t.Fatalf("second load: hold %d, want 1 — the carrier stopped after one trip", got)
	}
}
// An aircraft takes what its arm covers from the lamp and nothing beyond it: a
// piece standing outside the reach is not dragged across the map, the hull flies
// out to it instead.
//
// This replaces the rule that a piece was only lifted from directly under the
// fuselage. The fast leg sweeps the arm in one pass now, so the reach is what
// bounds a lift from the lamp, and the fuselage is not the net.
func TestFastLegAirCarrierOnlyLiftsUnderTheFuselage(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	s.World = &world.Terrain{CellW: 16, CellH: 16, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 32*32)
	for i := range s.World.Plot {
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	carrierDef.CanFly = true
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)

	// Twenty-six cells apart, well outside the arm, and inside the map.
	plane, err := s.Units.Create(carrierDef, 0, numeric.FixedFromInt(30), 0, numeric.FixedFromInt(0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Units.Create(cargoDef, 0, numeric.FixedFromInt(30), 0, numeric.FixedFromInt(400)); err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: s.Units.Unit(plane).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	u := s.Units.Unit(plane)

	// On the lamp with the piece beyond the arm: nothing is lifted, and the hull
	// is sent out to the piece instead.
	s.stepTransportRoutes(1)
	if got := len(u.Attachment.Cargo); got != 0 {
		t.Fatalf("lifted from beyond the arm: hold %d, want 0", got)
	}
}

// An aircraft lifts nothing until it stands on its own load lamp: the run is
// lamp, piece, lamp, and a hull left anywhere but the lamp is not on the run. It
// used to search from wherever it hung, which is the "it never used the L point"
// report. Once off the lamp the run is the hull's own, and only the piece it is
// over leaves the ground.
func TestFastLegAirCarrierWaitsAtItsLoadLamp(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	s.World = &world.Terrain{CellW: 16, CellH: 16, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 32*32)
	for i := range s.World.Plot {
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	carrierDef.CanFly = true
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)

	plane, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(30), numeric.FixedFromInt(20))
	if err != nil {
		t.Fatal(err)
	}
	cargo, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(30), numeric.FixedFromInt(36))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: s.Units.Unit(plane).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	u := s.Units.Unit(plane)

	_ = cargo
	// Away from its lamp: the leg it is given is the lamp, and a lift does not
	// happen off the run.
	u.X, u.Z = numeric.FixedFromInt(150), numeric.FixedFromInt(20)
	s.stepTransportRoutes(1)
	if got := len(u.Attachment.Cargo); got != 0 {
		t.Fatalf("lifted away from its lamp: hold %d, want 0", got)
	}
	// On the lamp, then over the piece: taken there and only there.
	x, z, ok := s.routeEdgeBerth(s.routes.Route(id), u, routeTestBox(0, 0), routeSlot{})
	if !ok {
		t.Fatal("no load lamp for the carrier")
	}
	u.X, u.Z = x, z
	s.stepTransportRoutes(2)
	if got := len(u.Attachment.Cargo); got == 0 {
		// The lamp is not over the piece, so the run's next leg is the piece
		// itself. This fixture has no flight model, so that leg is staged.
		cand := s.routeAirCargo(s.routes.Route(id), u)
		if cand == nil {
			t.Fatal("no piece on offer after the lamp")
		}
		u.X, u.Z = cand.X, cand.Z
		s.stepTransportRoutes(3)
	}
	if got := len(u.Attachment.Cargo); got != 1 {
		t.Fatalf("over the piece: hold %d, want 1", got)
	}
}

// The engine keeps no capacity of its own. Retail's count gate lives on the
// path where the engine performs the attach, and a ground carrier's deck is its
// script's instead -- stock CORTSHIP authors `transportcapacity=5` and carries
// seven or eight cormist. So a record that reads 1 must not clip the pass: the
// hold is what the script (or, with no script at all, the linker) makes it.
// The declared deck is the backstop behind the script's own count. A stock
// carrier links fewer pieces than it declares, so the backstop never bites on
// retail; a script with no count at all links the whole box for ever, which is
// the Mayhem CORTSHIP seen carrying thirty-five cormist and never leaving.
func TestFastLegStopsAtTheDeclaredDeck(t *testing.T) {
	s, truck := fastFixture(t)
	def := s.Units.Unit(truck.handle).Def
	def.TransportCapacity = 1
	s.stepTransportRoutes(1)
	if got := len(s.Units.Unit(truck.handle).Attachment.Cargo); got != 1 {
		t.Fatalf("linked %d pieces with transportcapacity=1, want 1", got)
	}
}

// A box of idle pieces is not a box of workers: every unit in the field stands
// on an auto standby node, and reading that node as work leaves the hold shut
// and the carrier motionless.
func TestFastLegTakesPiecesStandingOnAStandby(t *testing.T) {
	s, truck := fastFixture(t)
	// Put every cargo piece on an auto standby node, the way the field does.
	s.Units.ForEachPlayerSliceLive(0, func(c *units.Unit) {
		if c == nil || c.Handle == truck.handle || c.Def == nil || !c.Def.CanMove {
			return
		}
		q := orders.QueueForUnit(c)
		if q == nil {
			return
		}
		q.Push(orders.Lookup("Move_Ground"), orders.Node{
			Owner: c.Handle,
			Flags: orders.FlagAutoOp,
		})
	})
	s.stepTransportRoutes(1)
	if got := len(s.Units.Unit(truck.handle).Attachment.Cargo); got != 2 {
		t.Fatalf("linked %d pieces standing on standby, want 2", got)
	}
}

// A hold that is not full keeps working the box: the owner's rule is that a
// partly loaded carrier waits for more rather than leaving at once, and only
// takes what it has once the box has been given its time.
func TestFastLegPartialHoldWaitsThenLeaves(t *testing.T) {
	s, truck := fastFixture(t)
	u := s.Units.Unit(truck.handle)
	u.Def.TransportCapacity = 20 // room for far more than the box holds
	s.stepTransportRoutes(1)
	if got := len(u.Attachment.Cargo); got != 2 {
		t.Fatalf("linked %d pieces, want 2", got)
	}
	if _, ok := s.routeHoldAt[u.Handle]; !ok {
		t.Fatal("no hold clock started on the first lift")
	}
	// Young clock, nobody walking in: the hull keeps its berth.
	q := orders.QueueOfUnit(u)
	if h := q.Head(); h != nil && h.ID == orders.Lookup(routeUnloadOrder) {
		t.Fatal("a partial hold left for the drop before its time")
	}
	// Past the timeout with a partial hold and nothing on the way: it leaves.
	s.routeHoldAt[u.Handle] = 0
	s.stepTransportRoutes(routeHoldTimeout + 2)
	q = orders.QueueOfUnit(u)
	h := q.Head()
	if h == nil || (h.ID != orders.Lookup(routeUnloadOrder) && h.ID != orders.Lookup("Move_Ground")) {
		t.Fatalf("a timed-out partial hold did not leave: head %v", h)
	}
}

// An empty carrier waits at the load box. Sending it to the drop box is a hull
// sailing back and forth with nothing aboard, which is what "the ships keep
// circling" looks like from outside.
func TestFastLegEmptyHullStaysAtTheBox(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	carrierDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	truck, err := s.Units.Create(carrierDef, 0, numeric.FixedFromInt(30), numeric.FixedFromInt(20), numeric.FixedFromInt(20))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: truck, AllocSeq: s.Units.Unit(truck).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	s.stepTransportRoutes(1)
	u := s.Units.Unit(truck)
	if got := len(u.Attachment.Cargo); got != 0 {
		t.Fatalf("an empty box loaded %d pieces", got)
	}
	q := orders.QueueOfUnit(u)
	if h := q.Head(); h != nil && h.ID == orders.Lookup(routeUnloadOrder) {
		t.Fatal("an empty carrier was sent to the drop box")
	}
}

// A drop walks its pieces away from the hull, not sideways along the rim: the
// owner's rule is the direction away from the carrier, and a piece that steps
// aside still blocks the next drop.
func TestDropWalksPiecesAwayFromTheHull(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	// A flat, dry 64x64-cell board so both boxes stand on real ground and the
	// placement rule can answer.
	s.World = &world.Terrain{CellW: 64, CellH: 64, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 64*64)
	for i := range s.World.Plot {
		s.World.Plot[i].SetHeight(10)                       // dry ground above the sea line
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF // no feature
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	F := numeric.FixedFromInt
	truck, err := s.Units.Create(carrierDef, 0, F(30), F(20), F(20))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := s.Units.Create(cargoDef, 0, F(24), F(20), F(int64(24+i*4))); err != nil {
			t.Fatal(err)
		}
	}
	load := orders.RouteRect{X: F(16), Z: F(16), W: F(64), H: F(64)}
	drop := orders.RouteRect{X: F(200), Z: F(16), W: F(64), H: F(64)}
	id, err := s.routes.Create(0, load, drop)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: truck, AllocSeq: s.Units.Unit(truck).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	u := s.Units.Unit(truck)
	s.stepTransportRoutes(1) // load both pieces
	if got := len(u.Attachment.Cargo); got != 2 {
		t.Fatalf("linked %d pieces, want 2", got)
	}
	// Stand the hull just left of its drop box, the way a shore box has the ship
	// out on the water.
	u.X, u.Z = F(196), F(40)
	// The hold has had its time: the wait is what sends a partial hold on.
	s.routeHoldAt[u.Handle] = 0
	s.stepTransportRoutes(routeHoldTimeout + 2)
	if got := len(u.Attachment.Cargo); got != 0 {
		t.Fatalf("hold %d after the drop, want 0", got)
	}
	seen := 0
	s.Units.ForEachPlayerSliceLive(0, func(c *units.Unit) {
		if c == nil || c.Handle == u.Handle || c.Attachment.Carrier != 0 {
			return
		}
		q := orders.QueueOfUnit(c)
		if q == nil {
			return
		}
		h := q.Head()
		if h == nil || h.ID != orders.Lookup("Move_Ground") {
			return
		}
		seen++
		// Away from the hull means further out on +x here: the hull floats at
		// x=196 and the drop box lies to its right.
		if h.GoalX <= c.X {
			t.Errorf("piece at %d walked to %d: not away from the hull at %d",
				int(c.X)>>16, int(h.GoalX)>>16, int(u.X)>>16)
		}
	})
	if seen == 0 {
		t.Fatal("no dropped piece was walked away")
	}
	_ = seen
}

// A hull stopped beside the drop box never lifts its own deliveries again.
// Taking them measured from the hull instead of from the load box is the
// load/drop loop: two jobs a tick, forever, and the column never moves.
func TestHullBesideTheDropDoesNotLiftItsOwnDeliveries(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	carrierDef.BMCode = 1
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	at := func(c int64) numeric.Fixed { return numeric.Fixed(c << 20) } // whole cells
	hull, err := s.Units.Create(carrierDef, 0, at(60), at(20), at(60))
	if err != nil {
		t.Fatal(err)
	}
	// Freight standing two cells from the hull, inside the drop box: exactly
	// where a drop leaves it.
	delivered, err := s.Units.Create(cargoDef, 0, at(62), at(20), at(60))
	if err != nil {
		t.Fatal(err)
	}
	load := orders.RouteRect{X: at(10), Z: at(10), W: at(16), H: at(16)}
	drop := orders.RouteRect{X: at(56), Z: at(48), W: at(32), H: at(32)}
	id, err := s.routes.Create(0, load, drop)
	if err != nil {
		t.Fatal(err)
	}
	r := s.routes.Route(id)
	u := s.Units.Unit(hull)
	if got := s.routeNextLoad(r, u, true); got != nil {
		t.Fatalf("lifted %v from inside the drop box at %d,%d", got.Def.UnitName, int(got.X)>>20, int(got.Z)>>20)
	}
	// The same piece standing beside the load box is still cargo: the arm
	// reaches it and the drop box does not cover it, so it is lifted.
	c := s.Units.Unit(delivered)
	c.X, c.Z = at(34), at(18)
	u.X, u.Z = at(40), at(20)
	if got := s.routeNextLoad(r, u, true); got == nil {
		t.Fatal("a piece eight cells outside the load box, within the arm, was not taken")
	}
	// The arm still decides reach: the same piece from thirty cells away is not
	// lifted, it is gathered in first.
	u.X, u.Z = at(60), at(60)
	if got := s.routeNextLoad(r, u, true); got != nil {
		t.Fatalf("lifted %v from outside the arm", got.Def.UnitName)
	}
}

// A piece set down outside the rectangle still walks away from the hull. The
// scan over the box never saw these, so a crowded bank left a whole hold
// standing at the rail.
func TestPiecesSetDownOutsideTheBoxStillWalkAway(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	s.World = &world.Terrain{CellW: 64, CellH: 64, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 64*64)
	for i := range s.World.Plot {
		s.World.Plot[i].SetHeight(10)
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	F := numeric.FixedFromInt
	hull, err := s.Units.Create(carrierDef, 0, F(30), F(20), F(20))
	if err != nil {
		t.Fatal(err)
	}
	// Both pieces stand to the right of the hull and outside the box, which is
	// where a drop onto a crowded bank leaves them.
	var landed []pool.Handle
	for i := 0; i < 2; i++ {
		h, err := s.Units.Create(cargoDef, 0, F(60), F(20), F(int64(20+i*4)))
		if err != nil {
			t.Fatal(err)
		}
		landed = append(landed, h)
	}
	load := orders.RouteRect{X: F(16), Z: F(16), W: F(8), H: F(8)}
	drop := orders.RouteRect{X: F(200), Z: F(16), W: F(8), H: F(8)}
	id, err := s.routes.Create(0, load, drop)
	if err != nil {
		t.Fatal(err)
	}
	r := s.routes.Route(id)
	s.routeSendAway(landed, s.Units.Unit(hull), r, 5)
	moved := 0
	for _, h := range landed {
		c := s.Units.Unit(h)
		q := orders.QueueOfUnit(c)
		if q == nil || q.Head() == nil {
			continue
		}
		if q.Head().ID != orders.Lookup("Move_Ground") {
			continue
		}
		moved++
		if q.Head().GoalX <= c.X {
			t.Errorf("piece at %d walked to %d: not away from the hull at %d",
				int(c.X)>>16, int(q.Head().GoalX)>>16, int(s.Units.Unit(hull).X)>>16)
		}
	}
	if moved != 2 {
		t.Fatalf("walked %d of 2 pieces set down outside the box", moved)
	}
}

// Two hulls of one route split the water side between them instead of sharing a
// cell, and both berths lie on that one side.
func TestEdgeBerthsSpreadAlongOneSide(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	carrierDef.BMCode = 1
	// One cell of draft: the fixture's sea is twenty world units deep, so a
	// three-cell draft would leave the box with no water side at all and the
	// test would be measuring the fixture's depth rather than the berth split.
	carrierDef.MinWaterDepth = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	box := routeTestBox(0, 0)
	a, err := s.Units.Create(carrierDef, 0, numeric.FixedFromInt(20), numeric.FixedFromInt(20), numeric.FixedFromInt(20))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Units.Create(carrierDef, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(20), numeric.FixedFromInt(20))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, box, routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []pool.Handle{a, b} {
		if err := s.routes.Assign(id, orders.RouteMember{Handle: h, AllocSeq: s.Units.Unit(h).AllocationSerial}); err != nil {
			t.Fatal(err)
		}
	}
	r := s.routes.Route(id)
	ua, ub := s.Units.Unit(a), s.Units.Unit(b)
	ax, az, okA := s.routeEdgeBerth(r, ua, box, s.routeSlotOf(r, r.Members[0]))
	bx, bz, okB := s.routeEdgeBerth(r, ub, box, s.routeSlotOf(r, r.Members[1]))
	if !okA || !okB {
		t.Fatalf("no water berth: a=%v b=%v", okA, okB)
	}
	if ax == bx && az == bz {
		t.Fatalf("both hulls berthed on the same cell %d,%d", int(ax)>>16, int(az)>>16)
	}
}

// A piece walking somewhere else is still lifted: the owner's rule takes what
// stands under the arm whatever it was doing, and only a gathering piece and a
// piece with a build job stay out of the pick.
func TestFastLoadTakesAWalkingPiece(t *testing.T) {
	s, truck := fastFixture(t)
	r := s.routes.Route(1)
	if r == nil {
		t.Fatal("route missing")
	}
	walker := (*units.Unit)(nil)
	s.Units.ForEachPlayerSliceLive(0, func(c *units.Unit) {
		if walker != nil || c == nil || c.Handle == truck.handle || c.Def == nil || !c.Def.CanMove {
			return
		}
		if !r.Load.Contains(c.X, c.Z) {
			return
		}
		walker = c
	})
	if walker == nil {
		t.Fatal("no cargo standing in the load box")
	}
	q := orders.QueueForUnit(walker)
	q.Push(orders.Lookup("Move_Ground"), orders.Node{
		Owner: walker.Handle,
		// Into the box: this is the walk the route itself asks for.
		GoalX: r.Load.X + r.Load.W/2, GoalZ: r.Load.Z + r.Load.H/2,
		MoveState: orders.MoveEnRoute,
	})
	if !s.routeCargoIdle(walker, r, nil) {
		t.Fatal("a piece walking into the box was read as busy")
	}
	s.stepTransportRoutes(1)
	found := false
	for _, h := range s.Units.Unit(truck.handle).Attachment.Cargo {
		if h == walker.Handle {
			found = true
		}
	}
	if !found {
		t.Fatal("the hold refused a piece that was merely walking")
	}
}

// A piece walking away from the box is not cargo. The owner's list is idle,
// walking in, walking to the hull -- a piece the drop has just pushed off the
// rail is walking out, and lifting it again is the load/drop loop.
func TestFastLoadLeavesAPieceWalkingAway(t *testing.T) {
	s, truck := fastFixture(t)
	r := s.routes.Route(1)
	if r == nil {
		t.Fatal("route missing")
	}
	walker := (*units.Unit)(nil)
	s.Units.ForEachPlayerSliceLive(0, func(c *units.Unit) {
		if walker != nil || c == nil || c.Handle == truck.handle || c.Def == nil || !c.Def.CanMove {
			return
		}
		if !r.Load.Contains(c.X, c.Z) {
			return
		}
		walker = c
	})
	if walker == nil {
		t.Fatal("no cargo standing in the load box")
	}
	q := orders.QueueForUnit(walker)
	q.Push(orders.Lookup("Move_Ground"), orders.Node{
		Owner: walker.Handle,
		// Well outside the box, on the far side of the hull: on its way out.
		GoalX: r.Load.X - r.Load.W*8, GoalZ: r.Load.Z - r.Load.H*8,
		MoveState: orders.MoveEnRoute,
	})
	if s.routeCargoIdle(walker, r, nil) {
		t.Fatal("a piece walking away from the box was read as cargo")
	}
}

// A piece with a build job keeps working: that is the owner's exclusion.
func TestFastLoadLeavesABuildingPiece(t *testing.T) {
	s, truck := fastFixture(t)
	r := s.routes.Route(1)
	if r == nil {
		t.Fatal("route missing")
	}
	builder := (*units.Unit)(nil)
	s.Units.ForEachPlayerSliceLive(0, func(c *units.Unit) {
		if builder != nil || c == nil || c.Handle == truck.handle || c.Def == nil || !c.Def.CanMove {
			return
		}
		if r.Load.Contains(c.X, c.Z) {
			builder = c
		}
	})
	if builder == nil {
		t.Skip("no cargo standing in the load box")
	}
	q := orders.QueueForUnit(builder)
	q.Push(orders.Lookup("MobileBuild"), orders.Node{Owner: builder.Handle})
	if s.routeCargoIdle(builder, r, nil) {
		t.Fatal("a piece with a build job was read as idle")
	}
}

// A drop box holding standing units still takes a delivery: those units are
// walked off on the same tick, which is what keeps a working drop box from
// filling up.
func TestDropSiteIsFreeBesideStandingUnits(t *testing.T) {
	s, truck := fastFixture(t)
	u := s.Units.Unit(truck.handle)
	r := s.routes.Route(1)
	if r == nil {
		t.Fatal("route missing")
	}
	// The fixture's own terrain is sixteen cells of open water, so the placement
	// rule refuses every cell of it. Give the drop box a dry field of its own.
	s.World = &world.Terrain{CellW: 64, CellH: 64, SeaLevel: 0, Plot: make([]world.PlotCell, 64*64)}
	for i := range s.World.Plot {
		s.World.Plot[i].SetHeight(10)
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	cx, cz := r.Drop.Center()
	n := 0
	var carrier pool.Handle
	s.Units.ForEachPlayerSliceLive(0, func(c *units.Unit) {
		if c == nil || c.Handle == u.Handle || c.Def == nil || !c.Def.CanMove {
			return
		}
		// Three by three around the middle: the cells a drop is most likely to
		// pick are the ones with a neighbour on them.
		c.X = cx + numeric.Fixed(int64(n%3-1)*int64(2<<16))
		c.Z = cz + numeric.Fixed(int64(n/3-1)*int64(2<<16))
		if carrier == 0 {
			carrier = c.Handle
		}
		n++
	})
	if n == 0 || carrier == 0 {
		t.Skip("no pieces to stand in the box")
	}
	u.Attachment.Cargo = append(u.Attachment.Cargo, carrier)
	if x, z, ok := s.routeUnloadSite(u, r); !ok {
		t.Fatal("the drop box refused a delivery because its cells were occupied")
	} else if x == 0 && z == 0 {
		t.Fatal("the drop site came back empty")
	}
}

// A full hold leaves the box at once: no wait, no gather, straight to the drop
// box. This is the owner's rule read back -- "full is full, go" -- and the bug
// it catches is a carrier that sat at the load box loading nothing while its
// hold was already full.
func TestFastLegFullHoldLeavesAtOnce(t *testing.T) {
	s, truck := fastFixture(t)
	u := s.Units.Unit(truck.handle)
	// A hold of two, and two pieces beside the hull: this pass fills it.
	u.Def.TransportCapacity = 2
	s.stepTransportRoutes(1)
	if got := len(u.Attachment.Cargo); got != 2 {
		t.Fatalf("hold %d after the load, want 2", got)
	}
	s.stepTransportRoutes(2)
	q := orders.QueueOfUnit(u)
	if q == nil || q.LenPrimary() == 0 {
		t.Fatal("a full hold got no move order at all")
	}
	h := q.Head()
	if h == nil || h.ID != orders.Lookup("Move_Ground") {
		name := "none"
		if h != nil {
			name = orders.DescriptorFor(h.ID).Name
		}
		t.Fatalf("a full hold's head is %s, want Move_Ground toward the drop box", name)
	}
	if int(h.GoalX)>>16 < 150 {
		t.Fatalf("a full hold was sent to %d,%d, not toward the drop box at 200",
			int(h.GoalX)>>16, int(h.GoalZ)>>16)
	}
}

// While pieces still stand near the box the carrier keeps loading and does not
// leave: the owner's "if there is still something near, take it". A carrier
// that left for the drop with room in its hold is the failure this catches.
func TestFastLegKeepsLoadingWhileCargoStandsNear(t *testing.T) {
	s, truck := fastFixture(t)
	u := s.Units.Unit(truck.handle)
	u.Def.TransportCapacity = 4
	// The deck is the smaller of the two declarations: this fixture states the
	// size on the carrier as well, so the count has to be the smaller one.
	u.Def.TransportSize = 8
	s.stepTransportRoutes(1)
	if got := len(u.Attachment.Cargo); got != 2 {
		t.Fatalf("hold %d after the first pass, want 2", got)
	}
	// Two more pieces walk up to the box between passes.
	cargoDef := s.Catalog.Units["routeinf"]
	for i := 0; i < 2; i++ {
		if _, err := s.Units.Create(cargoDef, 0, numeric.FixedFromInt(30), numeric.FixedFromInt(int64(26+i*2)), 0); err != nil {
			t.Fatal(err)
		}
	}
	s.stepTransportRoutes(2)
	if got := len(u.Attachment.Cargo); got != 4 {
		t.Fatalf("hold %d after pieces came up to the box, want 4", got)
	}
	q := orders.QueueForUnit(u)
	if q != nil && q.LenPrimary() > 0 {
		if h := q.Head(); h != nil && h.ID == orders.Lookup("Move_Ground") && int(h.GoalX)>>16 > 150 {
			t.Fatalf("the carrier left for the drop box with %d pieces still standing near", 4-len(u.Attachment.Cargo))
		}
	}
}

// routeSidePlan shares a class over the sides it may use: evenly when the sides
// are the same length, by length when they are not, and wholly onto one side
// when that is all the box offers. It is what keeps two hulls from stacking on
// the first water edge of a box whose corner touches the sea.
func TestRouteSidePlanSharesOverTheWatersides(t *testing.T) {
	const cell = 1 << 20
	box := orders.RouteRect{W: 20 * cell, H: 20 * cell}
	cases := []struct {
		name  string
		count int
		sides []int
		want  []int
	}{
		{"one side takes the class", 2, []int{routeSideXMax}, []int{2}},
		{"two equal coasts", 2, []int{routeSideXMax, routeSideZMax}, []int{1, 1}},
		{"three equal coasts", 3, []int{routeSideXMax, routeSideZMax, routeSideZMin}, []int{1, 1, 1}},
		{"four equal coasts", 4, []int{routeSideZMin, routeSideXMax, routeSideZMax, routeSideXMin}, []int{1, 1, 1, 1}},
		{"remainder to the one side", 3, []int{routeSideXMax}, []int{3}},
	}
	for _, c := range cases {
		got := routeSidePlan(c.count, c.sides, box)
		if len(got) != len(c.want) {
			t.Fatalf("%s: plan %v, want %v", c.name, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: plan %v, want %v", c.name, got, c.want)
			}
		}
	}
	// A wide box shares by length: two hulls over a coast twice as long as the
	// other put both on the long one.
	wide := orders.RouteRect{W: 40 * cell, H: 20 * cell}
	if got := routeSidePlan(2, []int{routeSideZMin, routeSideXMax}, wide); got[0] != 1 || got[1] != 1 {
		t.Fatalf("wide plan %v: a 40 by 20 box should still split one and one", got)
	}
	if got := routeSidePlan(3, []int{routeSideZMin, routeSideXMax}, wide); got[0] != 2 || got[1] != 1 {
		t.Fatalf("wide plan %v: the long coast should take two of three", got)
	}
}

// A pair of hulls that both drive and float takes the load-side lamps of its
// sheet lanes, lane 0 and lane 1, rather than one above the box and one below
// it. The sheet is the only thing that says where a berth sits: the terrain
// under an edge no longer picks it, and neither does the edge's own direction.
func TestBeachHullsTakeTheirSheetLamps(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	carrierDef.BMCode = 1
	// A hull with a draught is a ship, and ships work lanes 0..2 of the sheet.
	carrierDef.MinWaterDepth = 8
	s.World = &world.Terrain{CellW: 64, CellH: 64, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 64*64)
	for i := range s.World.Plot {
		s.World.Plot[i].SetHeight(10)
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	// The top edge of the box runs along the waterline: its outside is sea.
	for z := 0; z < 64; z++ {
		for x := 0; x < 64; x++ {
			if z < 8 {
				s.World.Plot[z*64+x].SetHeight(0)
			}
		}
	}
	_ = s.World.ApplySchema(nil, 0)
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	at := func(c int64) numeric.Fixed { return numeric.Fixed(c << 20) }
	box := orders.RouteRect{X: at(16), Z: at(8), W: at(16), H: at(16)}
	drop := orders.RouteRect{X: at(40), Z: at(8), W: at(16), H: at(16)}
	a, err := s.Units.Create(carrierDef, 0, at(18), at(10), at(10))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Units.Create(carrierDef, 0, at(30), at(10), at(10))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, box, drop)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []pool.Handle{a, b} {
		if err := s.routes.Assign(id, orders.RouteMember{Handle: h, AllocSeq: s.Units.Unit(h).AllocationSerial}); err != nil {
			t.Fatal(err)
		}
	}
	r := s.routes.Route(id)
	ax, az, okA := s.routeEdgeBerth(r, s.Units.Unit(a), box, s.routeSlotOf(r, r.Members[0]))
	bx, bz, okB := s.routeEdgeBerth(r, s.Units.Unit(b), box, s.routeSlotOf(r, r.Members[1]))
	if !okA || !okB {
		t.Fatalf("no beach berth: a=%v b=%v", okA, okB)
	}
	lanes := NumberedLanes(box, drop)
	// One lane per lamp: a box of this size carries four, and every one of them
	// gets a lane.
	if len(lanes) != len(FrameLamps(box)) {
		t.Fatalf("the box carries %d lamps but %d lanes", len(FrameLamps(box)), len(lanes))
	}
	laneA, laneB := s.routeNumberedLaneOf(r, s.Units.Unit(a), 0), s.routeNumberedLaneOf(r, s.Units.Unit(b), 1)
	if laneA < 0 || laneB < 0 || laneA == laneB {
		t.Fatalf("lanes %d and %d: the two hulls must each take one", laneA, laneB)
	}
	if ax != lanes[laneA][0][0] || az != lanes[laneA][0][1] {
		t.Fatalf("hull a berths at (%d,%d), want its lane %d's load lamp (%d,%d)",
			int(ax)>>20, int(az)>>20, laneA, int(lanes[laneA][0][0])>>20, int(lanes[laneA][0][1])>>20)
	}
	if bx != lanes[laneB][0][0] || bz != lanes[laneB][0][1] {
		t.Fatalf("hull b berths at (%d,%d), want its lane %d's load lamp (%d,%d)",
			int(bx)>>20, int(bz)>>20, laneB, int(lanes[laneB][0][0])>>20, int(lanes[laneB][0][1])>>20)
	}
	// Every berth it takes is one of the lamps the plate paints, so the drawing
	// and the dispatcher cannot drift apart.
	lamps := FrameLamps(box)
	onLamp := func(x, z numeric.Fixed) bool {
		for _, p := range lamps {
			if p[0] == x && p[1] == z {
				return true
			}
		}
		return false
	}
	if !onLamp(ax, az) || !onLamp(bx, bz) {
		t.Fatalf("berths (%d,%d) and (%d,%d) are not lamps of the plate",
			int(ax)>>20, int(az)>>20, int(bx)>>20, int(bz)>>20)
	}
	if ax == bx && az == bz {
		t.Fatalf("both hulls berth on the one lamp (%d,%d)", int(ax)>>20, int(az)>>20)
	}
}

// The plate carries six lamps whatever its size: the four corners and the
// midpoint of each long side. Nothing here spreads a lamp run by a pitch, so a
// small box keeps its corners instead of losing them to a spacing rule.
func TestBerthsSitOnTheSkinsLamps(t *testing.T) {
	at := func(c int64) numeric.Fixed { return numeric.Fixed(c << 20) }
	inset := numeric.Fixed(routeLampInset << 16)
	box := orders.RouteRect{X: at(16), Z: at(8), W: at(16), H: at(24)}
	lamps := FrameLamps(box)
	if len(lamps) != 6 {
		t.Fatalf("a tall box carries %d lamps, want six", len(lamps))
	}
	// The corners are the box's own, inset by the skin's own margin; the two
	// extra lamps sit on the long sides' midpoints.
	// A tall box has short top and bottom sides and long left and right ones, so
	// the midpoints land on the sides: the ring runs clockwise from the top-left.
	want := [][2]numeric.Fixed{
		{box.X + inset, box.Z + inset},
		{box.X + box.W - inset, box.Z + inset},
		{box.X + box.W - inset, box.Z + box.H/2},
		{box.X + box.W - inset, box.Z + box.H - inset},
		{box.X + inset, box.Z + box.H - inset},
		{box.X + inset, box.Z + box.H/2},
	}
	for i, p := range want {
		if lamps[i][0] != p[0] || lamps[i][1] != p[1] {
			t.Fatalf("lamp %d at (%d,%d), want (%d,%d)", i, int(lamps[i][0])>>20, int(lamps[i][1])>>20, int(p[0])>>20, int(p[1])>>20)
		}
	}
	// A wide box swaps which pair of sides is the long one, and still carries six.
	wide := orders.RouteRect{X: at(0), Z: at(0), W: at(24), H: at(16)}
	sideLamps := routeSideLampSpots(wide, routeSideZMin)
	if len(sideLamps) != 3 {
		t.Fatalf("a wide box's side carries %d lamps, want its two corners and the middle", len(sideLamps))
	}
	if mid := wide.X + wide.W/2; sideLamps[1][0] != mid {
		t.Fatalf("the side's middle lamp sits at x=%d, want %d", int(sideLamps[1][0])>>20, int(mid)>>20)
	}
}

// A landed piece that had no legal cell on the landing tick is swept again, so
// it does not stand in the drop box for the rest of the battle.
func TestYardSweepWalksAStuckPieceOut(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	carrierDef.BMCode = 1
	cargoDef.BMCode = 1
	s.World = &world.Terrain{CellW: 64, CellH: 64, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 64*64)
	for i := range s.World.Plot {
		s.World.Plot[i].SetHeight(10)
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	at := func(c int64) numeric.Fixed { return numeric.Fixed(c << 20) }
	hull, err := s.Units.Create(carrierDef, 0, at(50), at(10), at(32))
	if err != nil {
		t.Fatal(err)
	}
	load := orders.RouteRect{X: at(52), Z: at(24), W: at(10), H: at(16)}
	drop := orders.RouteRect{X: at(20), Z: at(24), W: at(20), H: at(16)}
	piece, err := s.Units.Create(cargoDef, 0, at(30), at(10), at(32))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, load, drop)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: hull, AllocSeq: s.Units.Unit(hull).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	r := s.routes.Route(id)
	// The piece landed in the box and never walked: this is the state a landing
	// tick with no legal cell leaves behind.
	s.routeDropped = map[pool.Handle]routeDroppedPiece{piece: {route: r.ID, tick: 0}}
	if q := orders.QueueOfUnit(s.Units.Unit(piece)); q != nil {
		q.CancelAll()
	}
	s.routeSweepYard(r, 30)
	q := orders.QueueOfUnit(s.Units.Unit(piece))
	if q == nil || q.Head() == nil {
		t.Fatal("the sweep left the piece standing in the drop box")
	}
	if q.Head().ID != orders.Lookup("Move_Ground") {
		t.Fatalf("sweep issued order %d, want a move", q.Head().ID)
	}
	if drop.Contains(q.Head().GoalX, q.Head().GoalZ) {
		t.Fatal("sweep sent the piece to a cell inside the drop box")
	}
}

// A beach hull sharing a route with a keel hull never takes the water side the
// ship works: the two classes split the rim between them, so neither waits on
// the other's berth.
func TestBeachBerthKeepsOffTheShipWaterSide(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	carrierDef.BMCode = 1
	s.World = &world.Terrain{CellW: 64, CellH: 64, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 64*64)
	for i := range s.World.Plot {
		s.World.Plot[i].SetHeight(10)
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	// Sea along the box's left edge, dry ground everywhere else.
	for z := 0; z < 64; z++ {
		for x := 0; x < 14; x++ {
			s.World.Plot[z*64+x].SetHeight(0)
		}
	}
	_ = s.World.ApplySchema(nil, 0)
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	at := func(c int64) numeric.Fixed { return numeric.Fixed(c << 20) }
	shipDef := *carrierDef
	shipDef.CanonicalKey = "routetruck_boat"
	shipDef.UnitName = "routetruck_boat"
	shipDef.MinWaterDepth = 1
	box := orders.RouteRect{X: at(14), Z: at(16), W: at(16), H: at(16)}
	ship, err := s.Units.Create(&shipDef, 0, at(12), at(10), at(24))
	if err != nil {
		t.Fatal(err)
	}
	hover, err := s.Units.Create(carrierDef, 0, at(18), at(10), at(34))
	if err != nil {
		t.Fatal(err)
	}
	s.Units.Unit(hover).Def.CanHover = true
	id, err := s.routes.Create(0, box, orders.RouteRect{X: at(40), Z: at(16), W: at(16), H: at(16)})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []pool.Handle{ship, hover} {
		if err := s.routes.Assign(id, orders.RouteMember{Handle: h, AllocSeq: s.Units.Unit(h).AllocationSerial}); err != nil {
			t.Fatal(err)
		}
	}
	r := s.routes.Route(id)
	water := s.routeMatchingSides(r, box, true, nil)
	if len(water) == 0 {
		t.Fatal("the fixture has no water side for the ship")
	}
	sx, sz, ok := s.routeEdgeBerth(r, s.Units.Unit(hover), box, routeSlot{})
	if !ok {
		t.Fatal("the beach hull got no berth")
	}
	for _, side := range water {
		wx, wz := pointOnSide(box, side, 1, 2)
		if (side == routeSideXMin || side == routeSideXMax) && sx == wx {
			t.Fatalf("beach berth at %d,%d sits on the ship's water side %d", int(sx)>>20, int(sz)>>20, side)
		}
		if (side == routeSideZMin || side == routeSideZMax) && sz == wz {
			t.Fatalf("beach berth at %d,%d sits on the ship's water side %d", int(sx)>>20, int(sz)>>20, side)
		}
	}
}

// Two carriers on two routes over one pair of boxes still take different marks.
// Numbering each carrier from its own route gave both of them slot zero, so two
// hovercraft went to the same edge, one on top of the other.
func TestTwoRoutesOverOneBoxPairSplitTheEdges(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	carrierDef.BMCode = 1
	carrierDef.CanHover = true
	carrierDef.FootprintX, carrierDef.FootprintZ = 5, 5
	s.World = &world.Terrain{CellW: 96, CellH: 96, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 96*96)
	for i := range s.World.Plot {
		s.World.Plot[i].SetHeight(10)
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	at := func(c int64) numeric.Fixed { return numeric.Fixed(c << 20) }
	box := orders.RouteRect{X: at(30), Z: at(30), W: at(20), H: at(12)}
	drop := orders.RouteRect{X: at(60), Z: at(30), W: at(20), H: at(12)}
	a, err := s.Units.Create(carrierDef, 0, at(20), at(10), at(20))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Units.Create(carrierDef, 0, at(20), at(10), at(40))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []pool.Handle{a, b} {
		id, err := s.routes.Create(0, box, drop)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.routes.Assign(id, orders.RouteMember{Handle: h, AllocSeq: s.Units.Unit(h).AllocationSerial}); err != nil {
			t.Fatal(err)
		}
	}
	s.routeLockAllBerths()
	pa := s.routeBerths[routeBerthKey{handle: a, drop: false}]
	pb := s.routeBerths[routeBerthKey{handle: b, drop: false}]
	if pa == pb {
		t.Fatalf("both hulls berthed on %d,%d", int(pa[0])>>20, int(pa[1])>>20)
	}
	// The pair splits the top and the bottom edge, not two marks on one of them.
	if pa[0] != pb[0] || pa[1] == pb[1] {
		t.Fatalf("marks %d,%d and %d,%d do not straddle the box",
			int(pa[0])>>20, int(pa[1])>>20, int(pb[0])>>20, int(pb[1])>>20)
	}
}

// An aircraft sets its cargo down on the far side from the water, but it sets it
// down *under itself*: the dry lamp run is where it flies and where it will be
// when the ground beneath it is legal, not a cell it can reach out to. A hull
// over the sea band of its own drop box therefore keeps its hold.
func TestFastLegAirCarrierDropsOverTheDrySide(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	// Two cells of sea along the low z edge, land everywhere else: the drop box
	// at (200,0)-(264,64) then touches water on that edge only.
	s.World = &world.Terrain{CellW: 16, CellH: 16, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 32*32)
	for i := range s.World.Plot {
		s.World.Plot[i][4] = 4
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	for cz := 0; cz < 2; cz++ {
		for cx := 0; cx < int(s.World.CellW); cx++ {
			s.World.Plot[cz*int(s.World.CellW)+cx][4] = 0
		}
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	carrierDef.CanFly = true
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)

	plane, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(220), numeric.FixedFromInt(8))
	if err != nil {
		t.Fatal(err)
	}
	cargo, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(220), numeric.FixedFromInt(8))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: s.Units.Unit(plane).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	r := s.routes.Route(id)
	u := s.Units.Unit(plane)
	u.Attachment.Cargo = append(u.Attachment.Cargo, cargo)

	// Over the sea band: no release, however legal the dry stop is.
	if _, _, ok := s.routeDropSpot(u, r); ok {
		t.Fatal("released over water instead of holding the piece")
	}
	// The dry stop is still where the hull is steered: lamps sit routeLampInset
	// inside the rim, so the dry edge's run is at z = 64-12 = 52.
	_, stopZ, stopOK := s.routeAirDropRamp(r, u)
	if !stopOK {
		t.Fatal("no dry lamp: the ramp must exist on a box with three dry edges")
	}
	if want := numeric.Fixed(int64(52) << 16); stopZ != want {
		t.Fatalf("ramp z = %d, want %d (the dry edge, away from the water)", stopZ, want)
	}
	// Over the stop: the piece goes straight down, at the hull, not at the lamp
	// it was aimed at.
	u.X, u.Z = numeric.FixedFromInt(220), stopZ
	x, z, ok := s.routeDropSpot(u, r)
	if !ok {
		t.Fatal("no drop spot over the dry stop")
	}
	if x != u.X || z != u.Z {
		t.Fatalf("drop spot (%d,%d), want the hull's own cell (%d,%d)", x, z, u.X, u.Z)
	}
}

// A box with no dry edge has nowhere to steer to, and an aircraft still may not
// release on water: it holds the piece. Nothing here searches the box for a cell
// the hull can reach out to -- that is the fling this rule exists to stop.
func TestFastLegAirCarrierHoldsTheHoldOverOpenWater(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	s.World = &world.Terrain{CellW: 16, CellH: 16, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 32*32)
	for i := range s.World.Plot {
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	carrierDef.CanFly = true
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)

	plane, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(220), numeric.FixedFromInt(20))
	if err != nil {
		t.Fatal(err)
	}
	cargo, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(220), numeric.FixedFromInt(20))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: s.Units.Unit(plane).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	u := s.Units.Unit(plane)
	u.Attachment.Cargo = append(u.Attachment.Cargo, cargo)
	if _, _, ok := s.routeAirDropRamp(s.routes.Route(id), u); ok {
		t.Fatal("open water has a dry ramp")
	}
	if _, _, ok := s.routeDropSpot(u, s.routes.Route(id)); ok {
		t.Fatal("released over open water")
	}
}

// A release is vertical: an aircraft opens its hold only with legal ground under
// the fuselage and the drop box under it too. This is the run the owner saw as
// the hull flinging its hold out before it had arrived.
func TestFastLegAirCarrierReleasesOnlyUnderItself(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	s.World = &world.Terrain{CellW: 16, CellH: 16, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 32*32)
	for i := range s.World.Plot {
		s.World.Plot[i][4] = 4
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	for cz := 0; cz < 2; cz++ {
		for cx := 0; cx < int(s.World.CellW); cx++ {
			s.World.Plot[cz*int(s.World.CellW)+cx][4] = 0
		}
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	carrierDef.CanFly = true
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)

	plane, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(220), numeric.FixedFromInt(8))
	if err != nil {
		t.Fatal(err)
	}
	cargo, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(220), numeric.FixedFromInt(8))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: s.Units.Unit(plane).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	r := s.routes.Route(id)
	u := s.Units.Unit(plane)
	u.Attachment.Cargo = append(u.Attachment.Cargo, cargo)

	// Over the sea band of its own drop box: the hold stays.
	if s.routeAtDrop(u, r) {
		t.Fatal("released over water inside the drop box")
	}
	// Over land inside the box: it goes, and it goes at the hull.
	u.X, u.Z = numeric.FixedFromInt(220), numeric.FixedFromInt(40)
	if !s.routeAtDrop(u, r) {
		t.Fatal("would not release over dry ground")
	}
	if x, z, ok := s.routeDropSpot(u, r); !ok || x != u.X || z != u.Z {
		t.Fatalf("drop spot (%d,%d), want the hull's own cell (%d,%d)", x, z, u.X, u.Z)
	}
	// One cell outside the rim, on dry ground: still not in the drop area, so
	// still no release. This is the case the owner reported -- the hull opening
	// its hold as it came near the box rather than once it was inside it.
	u.X, u.Z = numeric.FixedFromInt(272), numeric.FixedFromInt(40)
	if s.routeAtDrop(u, r) {
		t.Fatal("released with the hull one cell outside the drop box")
	}
}

// The piece has to appear under the aircraft. The full placement rules push a
// released piece out from under the hull onto a neighbouring cell, which is the
// cargo showing up beside the plane; the aircraft release goes straight down and
// the piece is left standing there for the tick it lands on.
func TestFastLegAirCarrierSetsThePieceDownUnderItself(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	s.World = &world.Terrain{CellW: 16, CellH: 16, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 32*32)
	for i := range s.World.Plot {
		s.World.Plot[i][4] = 4
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	carrierDef.CanFly = true
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)

	plane, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(220), numeric.FixedFromInt(40))
	if err != nil {
		t.Fatal(err)
	}
	cargo, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(220), numeric.FixedFromInt(8))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: s.Units.Unit(plane).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	u := s.Units.Unit(plane)
	// The fixture map clamps a creation point it cannot walk into; the hull is
	// placed by hand so the run starts where the test says it does.
	u.X, u.Z = numeric.FixedFromInt(220), numeric.FixedFromInt(40)
	u.Attachment.Cargo = append(u.Attachment.Cargo, cargo)
	c := s.Units.Unit(cargo)
	c.Attachment.Carrier = plane

	if !s.routeAtDrop(u, s.routes.Route(id)) {
		t.Fatal("the hull is not read as being over the drop area")
	}
	// The release itself, without the route's walk-out: the piece must land on
	// the hull's own coordinates, not on a neighbour cell a footprint test
	// shoved it onto.
	commit := sessionTransportCommit{s: s}
	if !commit.DetachCargo(u.Handle, cargo, u.X, u.Z) {
		t.Fatal("the release was refused over dry ground inside the box")
	}
	if c.X != u.X || c.Z != u.Z {
		t.Fatalf("piece at (%d,%d), want under the hull (%d,%d)", c.X, c.Z, u.X, u.Z)
	}
}

// The hold opens at the stop, not over the first legal cell the hull crosses.
// The stop is fixed on the first ask and then kept, and the arrival is one cell,
// so a hull crossing the middle of a big box has not arrived at anything yet.
func TestFastLegAirCarrierWaitsForItsStop(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	s.World = &world.Terrain{CellW: 16, CellH: 16, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 32*32)
	for i := range s.World.Plot {
		s.World.Plot[i][4] = 4
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	carrierDef.CanFly = true
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)

	plane, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(232), numeric.FixedFromInt(32))
	if err != nil {
		t.Fatal(err)
	}
	cargo, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(232), numeric.FixedFromInt(32))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: s.Units.Unit(plane).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	r := s.routes.Route(id)
	u := s.Units.Unit(plane)
	u.X, u.Z = numeric.FixedFromInt(232), numeric.FixedFromInt(32)
	u.Attachment.Cargo = append(u.Attachment.Cargo, cargo)

	// Mid-box, on dry ground, four lamps three cells away: not arrived.
	if s.routeAtDrop(u, r) {
		t.Fatal("released in the middle of the box, away from its stop")
	}
	// On the stop: it goes.
	x, z, ok := s.routeAirDropRamp(r, u)
	if !ok {
		t.Fatal("no stop")
	}
	u.X, u.Z = x, z
	if !s.routeAtDrop(u, r) {
		t.Fatal("would not release on its stop")
	}
	// And the stop is the same one on the next ask, not the lamp nearest to
	// wherever the hull has drifted to.
	if x2, z2, _ := s.routeAirDropRamp(r, u); x2 != x || z2 != z {
		t.Fatalf("stop moved from (%d,%d) to (%d,%d)", x, z, x2, z2)
	}
}

// The stop is the lamp farthest from the water, not the one nearest the hull.
// A box on a coast has lamps a cell or two from the sea; parking there is
// parking in the surf, so shore distance decides and the hull only breaks a tie.
func TestFastLegAirCarrierStopsAwayFromTheWater(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	// Four cells of sea along the low x edge. The drop box sits well inland, so
	// every lamp is dry -- but the ones on its near edge are ten cells from the
	// water and the ones on its far edge are twelve.
	s.World = &world.Terrain{CellW: 32, CellH: 32, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 32*32)
	for i := range s.World.Plot {
		s.World.Plot[i][4] = 4
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	for cz := 0; cz < 32; cz++ {
		for cx := 0; cx < 4; cx++ {
			s.World.Plot[cz*32+cx][4] = 0
		}
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	carrierDef.CanFly = true
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)

	plane, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(204), numeric.FixedFromInt(32))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: s.Units.Unit(plane).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	u := s.Units.Unit(plane)
	u.X, u.Z = numeric.FixedFromInt(204), numeric.FixedFromInt(32)

	// The near lamps are nine cells from the water, the far ones twelve. The
	// hull is closest to the near lamps; it still parks on the far run.
	x, _, ok := s.routeAirDropRamp(s.routes.Route(id), u)
	if !ok {
		t.Fatal("no stop")
	}
	if want := numeric.Fixed(int64(252) << 16); x != want {
		t.Fatalf("stop x = %d, want %d (the lamp run farthest from the sea)", x, want)
	}
}

// The hand-over has to be visible: a piece the fast leg lifts vanishes where it
// stood, not under the hull it now rides, so the burst is aimed at the cell the
// piece occupied before the attach rewrote it.
func TestFastLegBurstsWhereThePieceWasLiftedFrom(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	carrierDef.BMCode = 1
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	truck, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(30), numeric.FixedFromInt(20))
	if err != nil {
		t.Fatal(err)
	}
	want := make(map[[2]int32]bool, 2)
	for i := 0; i < 2; i++ {
		h, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(30), numeric.FixedFromInt(int64(22+i*2)))
		if err != nil {
			t.Fatal(err)
		}
		// Creation clamps a point it cannot walk into; the pieces stand where the
		// test says they do before the leg touches them.
		piece := s.Units.Unit(h)
		piece.X, piece.Z = numeric.FixedFromInt(30), numeric.FixedFromInt(int64(22+i*2))
		want[[2]int32{int32(piece.X.Raw() >> 16), int32(piece.Z.Raw() >> 16)}] = true
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: truck, AllocSeq: s.Units.Unit(truck).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	s.stepTransportRoutes(1)

	views := s.ensurePublicationState().effects.Snapshot()
	if len(views) != 2 {
		t.Fatalf("bursts = %d, want 2 (one per piece lifted)", len(views))
	}
	seen := make(map[[2]int32]bool, 2)
	for _, v := range views {
		if v.Graphic != routeTransportLoadBurstArt {
			t.Fatalf("burst art = %q, want %q", v.Graphic, routeTransportLoadBurstArt)
		}
		seen[[2]int32{int32(v.X.Raw() >> 16), int32(v.Z.Raw() >> 16)}] = true
	}
	for cell := range want {
		if !seen[cell] {
			t.Fatalf("no burst at the lifted piece's cell %v, bursts at %v", cell, seen)
		}
	}
}

// The other half of the same hand-over: the piece appears out of the burst, so
// the effect stands on the cell it was set down on and not on the hull above it.
func TestFastLegBurstsUnderThePieceItSetsDown(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	s.World = &world.Terrain{CellW: 16, CellH: 16, SeaLevel: 0}
	s.World.Plot = make([]world.PlotCell, 32*32)
	for i := range s.World.Plot {
		s.World.Plot[i][4] = 4
		s.World.Plot[i][8], s.World.Plot[i][9] = 0xFF, 0xFF
	}
	_ = s.World.ApplySchema(nil, 0)
	carrierDef.BMCode = 1
	carrierDef.CanFly = true
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)

	plane, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(220), numeric.FixedFromInt(40))
	if err != nil {
		t.Fatal(err)
	}
	cargo, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(220), numeric.FixedFromInt(8))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: plane, AllocSeq: s.Units.Unit(plane).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	u := s.Units.Unit(plane)
	u.X, u.Z = numeric.FixedFromInt(220), numeric.FixedFromInt(40)
	u.Attachment.Cargo = append(u.Attachment.Cargo, cargo)
	s.Units.Unit(cargo).Attachment.Carrier = plane

	if !s.routeDropEngine(u, s.routes.Route(id), 7) {
		t.Fatal("the hold was not set down over dry ground inside the box")
	}
	piece := s.Units.Unit(cargo)
	views := s.ensurePublicationState().effects.Snapshot()
	if len(views) != 1 {
		t.Fatalf("bursts = %d, want 1", len(views))
	}
	if got := views[0]; got.Graphic != routeTransportDropBurstArt {
		t.Fatalf("burst art = %q, want %q", got.Graphic, routeTransportDropBurstArt)
	}
	if got := views[0]; got.X != piece.X || got.Z != piece.Z {
		t.Fatalf("burst at (%d,%d), want under the piece (%d,%d)", got.X, got.Z, piece.X, piece.Z)
	}
}

// A refused berth keeps ONE stand-off point. Measuring it from the carrier's
// own position every tick moved the goal a cell nearer each time, and the leg
// book read every one of those as a new leg: an order -- and an acknowledgement
// sound -- on every tick of the approach, which is what a route looked like once
// a second aircraft joined it and pushed a hull onto this path.
func TestFastLegRefusedBerthKeepsOneStandOff(t *testing.T) {
	s, carrierDef, cargoDef := dispatchFixture(t)
	carrierDef.BMCode = 1
	cargoDef.BMCode = 1
	s.Movement = movement.NewSystem(s.World, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	hull, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(30), numeric.FixedFromInt(20))
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.routes.Assign(id, orders.RouteMember{Handle: hull, AllocSeq: s.Units.Unit(hull).AllocationSerial}); err != nil {
		t.Fatal(err)
	}
	s.setTransportLeg(TransportLegFast)
	r := s.routes.Route(id)
	if r == nil {
		t.Fatal("route missing")
	}
	s.routeUnreach = map[routeBerthKey]bool{{handle: hull, drop: true}: true}
	u := s.Units.Unit(hull)
	if !s.routeHullTo(r, u, r.Drop, 1, routeSlot{}) {
		t.Fatal("the refused berth issued no leg at all")
	}
	first := s.routeLeg[hull]
	// The hull moves along the leg it was given: the stand-off must not move.
	u.X += numeric.Fixed(8 << 16)
	u.Z += numeric.Fixed(8 << 16)
	if s.routeHullTo(r, u, r.Drop, 2, routeSlot{}) {
		t.Fatal("the stand-off followed the hull into a second leg")
	}
	if again := s.routeLeg[hull]; again.x != first.x || again.z != first.z {
		t.Fatalf("stand-off moved from (%d,%d) to (%d,%d)", first.x, first.z, again.x, again.z)
	}
}

// A leg that does not close is re-asked later and later, so a mark nothing can
// reach stops costing an order -- and an acknowledgement -- every second.
func TestFastStallBackoffDoublesAndCaps(t *testing.T) {
	want := []uint32{30, 60, 120, 240, 480, 480}
	for i, w := range want {
		if got := routeStallBackoff(i); got != w {
			t.Fatalf("stalls=%d: backoff %d, want %d", i, got, w)
		}
	}
}

// A lamp, once handed out, never moves. A newcomer fills what is free; the
// carriers already working lamps keep theirs, including when the roster's class
// counts change -- the old rank arithmetic slid every beach hull one lane along
// the moment a second keel joined, and each slide was a fresh order on a hull
// that was already on its way.
func TestFastLanesSettleOnce(t *testing.T) {
	s, hullDef, _ := dispatchFixture(t)
	hullDef.BMCode = 1
	hullDef.MinWaterDepth = 1
	beachDef := *hullDef
	beachDef.CanonicalKey = "routebeach"
	beachDef.UnitName = "routebeach"
	beachDef.MinWaterDepth = 0
	s.Catalog.Units[beachDef.CanonicalKey] = &beachDef

	id, err := s.routes.Create(0, routeTestBox(0, 0), routeTestBox(200, 0))
	if err != nil {
		t.Fatal(err)
	}
	var n int64
	mk := func(d *content.UnitDef) pool.Handle {
		n++
		h, err := s.Units.Create(d, 0, 0, numeric.FixedFromInt(n*4), numeric.FixedFromInt(20))
		if err != nil {
			t.Fatalf("create: %v", err)
		}
		if err := s.routes.Assign(id, orders.RouteMember{Handle: h, AllocSeq: s.Units.Unit(h).AllocationSerial}); err != nil {
			t.Fatalf("assign: %v", err)
		}
		return h
	}
	lane := func(h pool.Handle) int {
		r := s.routes.Route(id)
		for i := range r.Members {
			if r.Members[i].Handle == h {
				return s.routeNumberedLaneOf(r, s.Units.Unit(h), i)
			}
		}
		return -1
	}
	a := mk(hullDef)
	d := mk(&beachDef)
	e := mk(&beachDef)
	a0, d0, e0 := lane(a), lane(d), lane(e)
	if a0 < 0 || d0 < 0 || e0 < 0 {
		t.Fatalf("no lanes: a=%d d=%d e=%d", a0, d0, e0)
	}
	// A second keel joins: the beach hulls do not move.
	b := mk(hullDef)
	if lane(a) != a0 || lane(d) != d0 || lane(e) != e0 {
		t.Fatalf("adding a keel moved settled lanes: a %d->%d, d %d->%d, e %d->%d",
			a0, lane(a), d0, lane(d), e0, lane(e))
	}
	if lane(b) == a0 {
		t.Fatalf("the newcomer took the keel's lamp %d", a0)
	}
}

// A piece the script would not lift is never asked for again on this visit: a
// full deck answers every ask the same way, and asking once per tick is what
// the player heard as a unit shouting its acknowledgement all battle.
func TestFastRefusedPieceIsNotAskedAgain(t *testing.T) {
	s, truck := fastFixture(t)
	u := s.Units.Unit(truck.handle)
	r := s.routes.RouteAt(0)
	if r == nil {
		t.Fatal("no route")
	}
	var cargo []pool.Handle
	s.Units.ForEachPlayerSliceLive(0, func(c *units.Unit) {
		if c != nil && c.Handle != truck.handle {
			cargo = append(cargo, c.Handle)
		}
	})
	if len(cargo) != 2 {
		t.Fatalf("fixture pieces %d, want 2", len(cargo))
	}
	for _, h := range cargo {
		s.routeRefuse(u.Handle, h, 1)
	}
	if got := s.routeLoadScan(r, u, false, true); got != nil {
		t.Fatalf("a refused piece is still a candidate (%d)", got.Handle)
	}
	s.routeGather(u, r, 1)
	s.Units.ForEachPlayerSliceLive(0, func(c *units.Unit) {
		if c == nil || c.Handle == truck.handle {
			return
		}
		if q := orders.QueueOfUnit(c); q != nil && q.LenPrimary() != 0 {
			t.Fatalf("a refused piece was waved in anyway")
		}
	})
	// Round trip: emptying the hull for the drop clears the refusals, so the
	// next visit starts from nothing.
	s.routeRefuseClear(u.Handle)
	if got := s.routeLoadScan(r, u, false, true); got == nil {
		t.Fatal("the refusal survived the hull's trip to the drop")
	}
}

// A hand order of any kind takes the hull off the route and hands it back. The
// route itself never removes a member.
func TestFastHandOrderTakesTheHullOffTheRoute(t *testing.T) {
	s, truck := fastFixture(t)
	u := s.Units.Unit(truck.handle)
	r := s.routes.RouteAt(0)
	s.stepTransportRoutes(1)
	if len(r.Members) != 1 {
		t.Fatalf("members %d after a quiet tick, want 1", len(r.Members))
	}
	q := orders.QueueOfUnit(u)
	if q == nil {
		t.Fatal("no queue")
	}
	q.Push(orders.Lookup("Move_Ground"), orders.Node{
		Owner: u.Handle,
		GoalX: numeric.FixedFromInt(400), GoalY: 0, GoalZ: numeric.FixedFromInt(400),
	})
	s.stepTransportRoutes(2)
	if len(r.Members) != 0 {
		t.Fatalf("members %d after a hand order, want 0", len(r.Members))
	}
	if _, ok := s.routeLeg[u.Handle]; ok {
		t.Fatal("the leg book outlived the membership")
	}
	if _, ok := s.routeBerths[routeBerthKey{handle: u.Handle}]; ok {
		t.Fatal("the berth outlived the membership")
	}
}

// Deleting a route puts its hulls back under the player's hand: the legs the
// route left on them are gone, including one that can never be satisfied. A
// route that is deleted while its legs stay on the hull leaves a unit that
// cannot be ordered anywhere -- the record at the head re-arms for ever and
// everything the player issues queues behind it.
func TestRouteDeletionFreesTheHull(t *testing.T) {
	s, truck := fastFixture(t)
	u := s.Units.Unit(truck.handle)
	r := s.routes.RouteAt(0)
	s.stepTransportRoutes(1)
	q := orders.QueueOfUnit(u)
	if q == nil {
		t.Fatal("no queue")
	}
	// A leg the route put there that will never be satisfied.
	q.Push(orders.Lookup("Move_Ground"), orders.Node{
		Owner: u.Handle, GoalX: numeric.FixedFromInt(900), GoalZ: numeric.FixedFromInt(900),
		CreationTick: 1, Flags: orders.FlagAutoOp | orders.FlagRouteDriven,
	})
	if q.HeadIsAuto() == false {
		t.Fatal("the route leg is not at the head, the case is not set up")
	}
	id := r.ID
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteRemove, Route: id}, 0, 2)
	if s.routes.Route(id) != nil {
		t.Fatal("the route survived the delete")
	}
	if q.LenPrimary() != 0 {
		t.Fatalf("the hull still carries %d route records after the delete", q.LenPrimary())
	}
	if _, ok := s.routeLeg[u.Handle]; ok {
		t.Fatal("the leg book outlived the route")
	}
}

// A hand order takes the hull off the route even while it is parked in a load
// wait, which is the hull the player could not order away: the dispatch
// rotation answers one member per tick and stops at the first that took a job,
// so the parked hull has to be released by a scan of its own.
func TestHandOrderReleasesAHullParkedInALoadWait(t *testing.T) {
	s, truck := fastFixture(t)
	u := s.Units.Unit(truck.handle)
	r := s.routes.RouteAt(0)
	s.stepTransportRoutes(1)
	// Park it in a load wait the way the script path does.
	if s.routePickWait == nil {
		s.routePickWait = make(map[pool.Handle]routePickWait, 1)
	}
	s.routePickWait[u.Handle] = routePickWait{
		pickup: "TransportPickup",
		cargo:  9999,
		base:   0,
		until:  1000,
		tries:  1,
	}
	q := orders.QueueForUnit(u)
	if q == nil {
		t.Fatal("no queue")
	}
	// The hand order is issued after the hull joined, which is the only order
	// that counts against the route: whatever was on the queue when it joined is
	// taken over instead [routeJoinOf].
	q.Push(orders.Lookup("Move_Ground"), orders.Node{
		Owner: u.Handle, GoalX: numeric.FixedFromInt(400), GoalZ: numeric.FixedFromInt(400),
		CreationTick: 2,
	})
	s.stepTransportRoutes(2)
	if len(r.Members) != 0 {
		t.Fatalf("members %d after a hand order on a parked hull, want 0", len(r.Members))
	}
	if _, ok := s.routePickWait[u.Handle]; ok {
		t.Fatal("the load wait outlived the membership")
	}
}

// A hull that walked to the meeting point on its own move joins the route with
// that move still on its queue. Joining is the player handing it over: the old
// record is taken over, not read as "the player ordered it away", and the route
// keeps the member. Reading it as a hand order dropped the whole roster on the
// first tick -- the player's hulls all left the line, stood still, and the route
// showed one or two members that happened to be mid-leg.
func TestFastJoiningTakesOverAnOldHandOrder(t *testing.T) {
	s, truck := fastFixture(t)
	u := s.Units.Unit(truck.handle)
	r := s.routes.RouteAt(0)
	q := orders.QueueForUnit(u)
	if q == nil {
		t.Fatal("no queue")
	}
	// The move that walked it to the meeting point: a real hand order, issued
	// before the hull was handed to the route.
	q.Push(orders.Lookup("Move_Ground"), orders.Node{
		Owner: u.Handle, GoalX: numeric.FixedFromInt(400), GoalZ: numeric.FixedFromInt(400),
		CreationTick: 0,
	})
	s.stepTransportRoutes(1)
	if len(r.Members) != 1 {
		t.Fatalf("members %d after joining with an old hand order, want 1", len(r.Members))
	}
	if got := q.LenPrimary(); got != 0 {
		t.Fatalf("the queue still carries %d records, want the join to take them over", got)
	}
}
