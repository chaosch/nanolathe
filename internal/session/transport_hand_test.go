package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/movement"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// handFixture is the dispatch fixture with the movement service bound: a hand
// box commits its lift through the same attach the route does, and the attach
// is the movement service's.
func handFixture(t *testing.T) (*Session, *content.UnitDef, *content.UnitDef) {
	t.Helper()
	s, carrier, cargo := dispatchFixture(t)
	// Both sides author BMcode: the attachment gate refuses a piece carrying the
	// building class bit, and the class bit is read off that byte.
	carrier.BMCode, cargo.BMCode = 1, 1
	// A map big enough to hold the fixture's several pieces: the dispatch
	// fixture's own terrain is four cells square, which is fine for a route
	// table test and too small for an attach that asks the occupancy grid.
	attrs := make([]formats.TNTAttribute, 64*64)
	for i := range attrs {
		attrs[i] = formats.TNTAttribute{Height: 10, Feature: world.PlotFeatureNone}
	}
	ter := &world.Terrain{CellW: 64, CellH: 64, Plot: world.ExpandPlot(attrs, 64, 64), SeaLevel: 0, Version: 0x2000}
	_ = ter.ApplySchema(nil, 0)
	s.World = ter
	s.Movement = movement.NewSystem(ter, movement.Template(), movement.NewOccupancyGrid())
	s.Movement.BindWorld(s.Units)
	return s, carrier, cargo
}

// handMember is the reference a command carries: the handle plus the serial the
// hull was created with.
func handMember(t *testing.T, s *Session, h pool.Handle) orders.RouteMember {
	t.Helper()
	u := s.Units.Unit(h)
	if u == nil {
		t.Fatalf("unit %d is gone", h)
	}
	return orders.RouteMember{Handle: h, AllocSeq: u.AllocationSerial}
}

// TestHandTransportLiftsTheBoxInOnePass is the drawn load box: a carrier
// standing inside the rectangle takes every piece that stands there, in the
// tick the box is worked, and the job is gone afterwards.
func TestHandTransportLiftsTheBoxInOnePass(t *testing.T) {
	s, carrierDef, cargoDef := handFixture(t)
	truck, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(40))
	if err != nil {
		t.Fatal(err)
	}
	var cargos []pool.Handle
	for i := 0; i < 3; i++ {
		c, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(int64(40+i*8)), numeric.FixedFromInt(40))
		if err != nil {
			t.Fatal(err)
		}
		cargos = append(cargos, c)
	}
	if !s.StartHandTransport(0, handMember(t, s, truck), routeTestBox(0, 0), true, 1) {
		t.Fatal("the box was refused")
	}
	if s.HandTransportCount() != 1 {
		t.Fatalf("jobs=%d, want 1", s.HandTransportCount())
	}
	s.advanceHandTransport(1)
	if got := s.HandTransportCount(); got != 0 {
		t.Fatalf("jobs after the pass=%d, want 0", got)
	}
	held := s.Units.Unit(truck).Attachment.Cargo
	if len(held) != 3 {
		t.Fatalf("hold=%d, want 3", len(held))
	}
	for _, h := range cargos {
		if c := s.Units.Unit(h); c == nil || c.Attachment.Carrier != truck {
			t.Fatalf("cargo %d was not lifted", h)
		}
	}
}

// TestHandTransportCarrierOutsideTravelsFirst is the carrier that was ordered
// onto a box it does not stand in: the job travels, and nothing is lifted while
// it does.
func TestHandTransportCarrierOutsideTravelsFirst(t *testing.T) {
	s, carrierDef, cargoDef := handFixture(t)
	truck, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(1200), numeric.FixedFromInt(1200))
	if err != nil {
		t.Fatal(err)
	}
	cargo, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(40))
	if err != nil {
		t.Fatal(err)
	}
	if !s.StartHandTransport(0, handMember(t, s, truck), routeTestBox(0, 0), true, 1) {
		t.Fatal("the box was refused")
	}
	s.advanceHandTransport(1)
	if got := s.HandTransportCount(); got != 1 {
		t.Fatalf("jobs=%d, want the job still travelling", got)
	}
	if held := s.Units.Unit(truck).Attachment.Cargo; len(held) != 0 {
		t.Fatalf("hold=%d while still travelling, want 0", len(held))
	}
	if c := s.Units.Unit(cargo); c.Attachment.Carrier != 0 {
		t.Fatal("cargo was lifted from outside the box's reach")
	}
	if q := orders.QueueForUnit(s.Units.Unit(truck)); q == nil || q.LenPrimary() == 0 {
		t.Fatal("the carrier outside the box was given no move")
	}
}

// TestHandTransportDropsTheWholeHoldInsideTheBox is the drawn unload box: the
// hold comes down in one pass, every piece inside the rectangle, and the
// pieces are walked out in the tick they land.
func TestHandTransportDropsTheWholeHoldInsideTheBox(t *testing.T) {
	s, carrierDef, cargoDef := handFixture(t)
	truck, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(40))
	if err != nil {
		t.Fatal(err)
	}
	var cargos []pool.Handle
	for i := 0; i < 3; i++ {
		c, err := s.Units.Create(cargoDef, 0, 0, numeric.FixedFromInt(int64(40+i*8)), numeric.FixedFromInt(40))
		if err != nil {
			t.Fatal(err)
		}
		cargos = append(cargos, c)
	}
	if !s.StartHandTransport(0, handMember(t, s, truck), routeTestBox(0, 0), true, 1) {
		t.Fatal("the load box was refused")
	}
	s.advanceHandTransport(1)
	if len(s.Units.Unit(truck).Attachment.Cargo) != 3 {
		t.Fatalf("hold=%d before the drop, want 3", len(s.Units.Unit(truck).Attachment.Cargo))
	}
	if !s.StartHandTransport(0, handMember(t, s, truck), routeTestBox(0, 0), false, 2) {
		t.Fatal("the drop box was refused")
	}
	s.advanceHandTransport(2)
	if got := s.HandTransportCount(); got != 0 {
		t.Fatalf("jobs after the drop=%d, want 0", got)
	}
	if held := s.Units.Unit(truck).Attachment.Cargo; len(held) != 0 {
		t.Fatalf("hold=%d after the drop, want 0", len(held))
	}
	box := routeTestBox(0, 0)
	for _, h := range cargos {
		c := s.Units.Unit(h)
		if c == nil || c.Attachment.Carrier != 0 {
			t.Fatalf("cargo %d was not set down", h)
		}
		if !box.Contains(c.X, c.Z) {
			t.Fatalf("cargo %d landed at %d,%d, outside the box", h, c.X, c.Z)
		}
	}
}

// fillTruck loads the fixture's carrier inside the test box and answers the
// pieces it took, so a set-down test starts from a full hold.
func fillTruck(t *testing.T, s *Session, carrier, cargo *content.UnitDef, n int) (pool.Handle, []pool.Handle) {
	t.Helper()
	truck, err := s.Units.Create(carrier, 0, numeric.FixedFromInt(40), 0, numeric.FixedFromInt(40))
	if err != nil {
		t.Fatal(err)
	}
	var cargos []pool.Handle
	for i := 0; i < n; i++ {
		c, err := s.Units.Create(cargo, 0, numeric.FixedFromInt(int64(40+i*8)), 0, numeric.FixedFromInt(40))
		if err != nil {
			t.Fatal(err)
		}
		cargos = append(cargos, c)
	}
	if !s.StartHandTransport(0, handMember(t, s, truck), routeTestBox(0, 0), true, 1) {
		t.Fatal("the load box was refused")
	}
	s.advanceHandTransport(1)
	if got := len(s.Units.Unit(truck).Attachment.Cargo); got != n {
		t.Fatalf("hold=%d, want %d", got, n)
	}
	return truck, cargos
}

// onBoxEdge reports whether a point stands on the rectangle's own outline.
// onBoxEdge reports a piece standing in the rim ring of the rectangle: the last
// cell inside each edge, which is where a hull that drives up to the edge sets
// its hold down. The far edge itself is excluded, so a piece one cell outside the
// rectangle is not on it.
func onBoxEdge(box orders.RouteRect, x, z numeric.Fixed) bool {
	cell := world.CellSize()
	innerX := x >= box.X+cell && x <= box.X+box.W-cell
	innerZ := z >= box.Z+cell && z <= box.Z+box.H-cell
	rimX := x == box.X+cell || x == box.X+box.W-cell
	rimZ := z == box.Z+cell || z == box.Z+box.H-cell
	return innerX && innerZ && (rimX || rimZ)
}

// TestHandTransportGroundHullSetsDownOnTheEdge is the ground leg's stand: a hull
// that drives sets its hold down along the box's edge, not in the middle, and
// the pieces are left standing where they land -- a drawn box is a delivery, and
// nothing is driven out of it.
func TestHandTransportGroundHullSetsDownOnTheEdge(t *testing.T) {
	s, carrierDef, cargoDef := handFixture(t)
	truck, cargos := fillTruck(t, s, carrierDef, cargoDef, 2)
	// The hull drives up to the near edge and stops there.
	u := s.Units.Unit(truck)
	u.X, u.Z = numeric.FixedFromInt(72), numeric.FixedFromInt(40)
	if !s.StartHandTransport(0, handMember(t, s, truck), routeTestBox(0, 0), false, 2) {
		t.Fatal("the drop box was refused")
	}
	s.advanceHandTransport(2)
	box := routeTestBox(0, 0)
	for _, h := range cargos {
		c := s.Units.Unit(h)
		if c == nil || c.Attachment.Carrier != 0 {
			t.Fatalf("cargo %d was not set down", h)
		}
		if !onBoxEdge(box, c.X, c.Z) {
			t.Fatalf("cargo %d landed at %d,%d, off the box edge", h, c.X, c.Z)
		}
		if q := orders.QueueForUnit(c); q != nil && q.LenPrimary() != 0 {
			t.Fatalf("cargo %d was given a move; a drawn set-down drives nothing away", h)
		}
	}
}

// TestHandTransportFlyingHullSetsDownAtTheMiddle is the flying leg's stand: an
// aircraft works the middle of the box and its hold comes down around it.
func TestHandTransportFlyingHullSetsDownAtTheMiddle(t *testing.T) {
	s, carrierDef, cargoDef := handFixture(t)
	carrierDef.CanFly = true
	// An aircraft works one piece at a time on the Fast branch, so the fixture
	// fills its deck with one.
	truck, cargos := fillTruck(t, s, carrierDef, cargoDef, 1)
	// The aircraft already holds the middle: it works the box from there.
	u := s.Units.Unit(truck)
	u.X, u.Z = numeric.FixedFromInt(32), numeric.FixedFromInt(32)
	if !s.StartHandTransport(0, handMember(t, s, truck), routeTestBox(0, 0), false, 2) {
		t.Fatal("the drop box was refused")
	}
	s.advanceHandTransport(2)
	box := routeTestBox(0, 0)
	cx, cz := box.X+box.W/2, box.Z+box.H/2
	quarter := box.W / 4
	for _, h := range cargos {
		c := s.Units.Unit(h)
		if c == nil || c.Attachment.Carrier != 0 {
			t.Fatalf("cargo %d was not set down", h)
		}
		if !handNear(c.X, c.Z, cx, cz) {
			t.Fatalf("cargo %d landed at %d,%d, away from the middle %d,%d", h, c.X, c.Z, cx, cz)
		}
		if c.X < cx-quarter || c.X > cx+quarter || c.Z < cz-quarter || c.Z > cz+quarter {
			t.Fatalf("cargo %d landed outside the middle band", h)
		}
	}
}

// TestHandTransportTakesAScriptCarrier is the MOD carrier: canload is commented
// out and the deck is declared instead, so the hull has no retail Load order --
// but it is still a carrier, and a drawn box must take it.
func TestHandTransportTakesAScriptCarrier(t *testing.T) {
	s, carrierDef, cargoDef := handFixture(t)
	carrierDef.CanLoad = false
	carrierDef.TransportCapacity = 255
	if carrierDef.CarriesFreight() != true {
		t.Fatal("a hull with a deck but no canload is still a carrier")
	}
	truck, err := s.Units.Create(carrierDef, 0, numeric.FixedFromInt(40), 0, numeric.FixedFromInt(40))
	if err != nil {
		t.Fatal(err)
	}
	cargo, err := s.Units.Create(cargoDef, 0, numeric.FixedFromInt(48), 0, numeric.FixedFromInt(40))
	if err != nil {
		t.Fatal(err)
	}
	if !s.StartHandTransport(0, handMember(t, s, truck), routeTestBox(0, 0), true, 1) {
		t.Fatal("the drawn box refused a script carrier")
	}
	s.advanceHandTransport(1)
	if c := s.Units.Unit(cargo); c == nil || c.Attachment.Carrier != truck {
		t.Fatal("the script carrier lifted nothing")
	}
}

// TestHandLoadFillsAFlyingDeck pins the deck a flying carrier brings to a hand
// box: the piece count it declares, not one piece because it has wings. The same
// pass then sets the whole hold down under the hull, on a cell of its own for
// each piece, inside the rectangle that was drawn.
func TestHandLoadFillsAFlyingDeck(t *testing.T) {
	s, carrierDef, cargoDef := handFixture(t)
	carrierDef.CanFly = true
	flyer, err := s.Units.Create(carrierDef, 0, numeric.FixedFromInt(32), numeric.Fixed(0), numeric.FixedFromInt(32))
	if err != nil {
		t.Fatal(err)
	}
	var cargos []pool.Handle
	for i := 0; i < 3; i++ {
		c, err := s.Units.Create(cargoDef, 0, numeric.FixedFromInt(int64(30+i*3)), numeric.Fixed(0), numeric.FixedFromInt(32))
		if err != nil {
			t.Fatal(err)
		}
		cargos = append(cargos, c)
	}
	if !s.StartHandTransport(0, handMember(t, s, flyer), routeTestBox(0, 0), true, 1) {
		t.Fatal("the load box was refused")
	}
	s.advanceHandTransport(1)
	if held := len(s.Units.Unit(flyer).Attachment.Cargo); held != 3 {
		t.Fatalf("flying deck took %d pieces, want the 3 the hull declares", held)
	}
	if got := s.HandTransportCount(); got != 0 {
		t.Fatalf("jobs=%d after the deck filled, want 0", got)
	}

	if !s.StartHandTransport(0, handMember(t, s, flyer), routeTestBox(0, 0), false, 2) {
		t.Fatal("the set-down box was refused")
	}
	s.advanceHandTransport(2)
	hull := s.Units.Unit(flyer)
	if len(hull.Attachment.Cargo) != 0 {
		t.Fatalf("hold=%d after the set-down, want 0", len(hull.Attachment.Cargo))
	}
	box := routeTestBox(0, 0)
	seen := map[[2]numeric.Fixed]bool{}
	for _, h := range cargos {
		c := s.Units.Unit(h)
		if c == nil || c.Attachment.Carrier != 0 {
			t.Fatalf("cargo %d was not set down", h)
		}
		if !box.Contains(c.X, c.Z) {
			t.Fatalf("cargo %d landed outside the box at %d,%d", h, c.X, c.Z)
		}
		// Cells, not world units: one cell is 1 << 20 world units, so the shift
		// that turns a difference into cells is that width and not a pixel.
		cellW := int64(world.CellSize())
		dx := (int64(c.X) - int64(hull.X)) / cellW
		dz := (int64(c.Z) - int64(hull.Z)) / cellW
		if dx*dx+dz*dz > 8*8 {
			t.Fatalf("cargo %d landed %d,%d cells from the hull, want it under the hull", h, dx, dz)
		}
		cell := [2]numeric.Fixed{c.X, c.Z}
		if seen[cell] {
			t.Fatalf("two pieces share the cell %d,%d", c.X, c.Z)
		}
		seen[cell] = true
	}
}

// TestHandApproachDrivesToTheRim pins the stand a ground hull takes for a lift:
// the near edge of the rectangle, and its own position when it already stands
// inside, so a hull the player dropped on the freight does not drive out first.
func TestHandApproachDrivesToTheRim(t *testing.T) {
	box := routeTestBox(0, 0)
	outside := numeric.FixedFromInt(100)
	x, z := handApproach(box, outside, outside)
	if x != box.X+box.W && z != box.Z+box.H {
		t.Fatalf("outside hull drove to %d,%d, want a point on the rim", x, z)
	}
	inside := numeric.FixedFromInt(20)
	if x, z := handApproach(box, inside, inside); x != inside || z != inside {
		t.Fatalf("inside hull moved to %d,%d, want it left where it stands", x, z)
	}
}

// TestHandLatticePointStaysInsideTheBox pins the stands a later lift pass may
// take: every one of them is a point the rectangle holds, and the pass after the
// centre starts on the edge midpoints.
func TestHandLatticePointStaysInsideTheBox(t *testing.T) {
	box := routeTestBox(0, 0)
	for i := 0; i < handLoadRounds; i++ {
		x, z := handLatticePoint(box, i)
		if !box.Contains(x, z) {
			t.Fatalf("stand %d at %d,%d is outside the box", i, x, z)
		}
	}
	if x, z := handLatticePoint(box, 0); x != box.X+box.W/2 || z != box.Z {
		t.Fatalf("first stand at %d,%d, want the top edge midpoint", x, z)
	}
}

// TestHandNextRoundTargetPicksAnotherStand pins the second pass: a lift that ran
// out of pieces at its stand walks to another point the rectangle holds, and an
// aircraft does not simply work the centre again.
func TestHandNextRoundTargetPicksAnotherStand(t *testing.T) {
	s, carrierDef, _ := handFixture(t)
	carrierDef.CanFly = true
	flyer, err := s.Units.Create(carrierDef, 0, numeric.FixedFromInt(32), numeric.Fixed(0), numeric.FixedFromInt(32))
	if err != nil {
		t.Fatal(err)
	}
	box := routeTestBox(0, 0)
	job := &handTransportJob{Owner: 0, Load: true, Box: box, Carriers: []pool.Handle{flyer}, Rounds: 1}
	s.handNextRoundTarget(job, 7)
	if !job.HasTarget {
		t.Fatal("the next pass got no stand")
	}
	if !box.Contains(job.TargetX, job.TargetZ) {
		t.Fatalf("the next stand %d,%d is outside the box", job.TargetX, job.TargetZ)
	}
	cx, cz := handBoxCentre(box)
	if job.TargetX == cx && job.TargetZ == cz {
		t.Fatal("the next stand is the centre the first pass already worked")
	}
	if job.LegStarted != 7 {
		t.Fatalf("leg started at %d, want the tick the pass began", job.LegStarted)
	}
}

// TestHandReachIsAtLeastAHullWidth pins the arms' radius: a declared freight size
// twice over, and never less than four cells, so a hull that declares nothing
// still works the ring around its stand.
func TestHandReachIsAtLeastAHullWidth(t *testing.T) {
	cell := int64(world.CellSize())
	if got := handReach(&units.Unit{Def: &content.UnitDef{}}); int64(got) != 8*cell {
		t.Fatalf("undeclared hull reach=%d, want 8 cells", int64(got))
	}
	if got := handReach(&units.Unit{Def: &content.UnitDef{TransportSize: 6}}); int64(got) != 12*cell {
		t.Fatalf("declared size 6 reach=%d, want 12 cells", int64(got))
	}
}

// TestHandLoadReachesAPieceTwoCellsAway is the arm measured in cells. The reach
// came back as a plain count of world units, so it was a fraction of a pixel
// wide: a hull standing in the middle of its box found nothing, and lifting
// nothing was what the player saw.
func TestHandLoadReachesAPieceTwoCellsAway(t *testing.T) {
	s, carrierDef, cargoDef := handFixture(t)
	carrierDef.TransportCapacity = 8
	carrierDef.TransportSize = 8
	cell := int64(world.CellSize())
	hull, err := s.Units.Create(carrierDef, 0, numeric.Fixed(8*cell), 0, numeric.Fixed(8*cell))
	if err != nil {
		t.Fatal(err)
	}
	// Two cells away on the x axis, well inside the box below.
	piece, err := s.Units.Create(cargoDef, 0, numeric.Fixed(10*cell), 0, numeric.Fixed(8*cell))
	if err != nil {
		t.Fatal(err)
	}
	job := &handTransportJob{Owner: 0, Load: true, Box: orders.RouteRect{
		X: numeric.Fixed(6 * cell), Z: numeric.Fixed(6 * cell),
		W: numeric.Fixed(8 * cell), H: numeric.Fixed(8 * cell),
	}}
	got := s.handLoadCandidate(job, s.Units.Unit(hull))
	if got == nil || got.Handle != piece {
		t.Fatalf("candidate = %v, want the piece two cells away", got)
	}
}
