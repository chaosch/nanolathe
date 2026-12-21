package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// goalSpy records the point goals a leg installs on its carrier.
type goalSpy struct {
	goals []PointGoalRequest
}

func (g *goalSpy) adapter() *MovementGoalAdapter {
	return NewMovementGoalAdapter(MovementGoalAdapterConfig{
		InstallPoint: func(r PointGoalRequest) bool {
			g.goals = append(g.goals, r)
			return true
		},
	})
}

// sailoutWorld is the shoreline world of the direct tests with one floating
// carrier far west of a box that sits inland, plus the destination spy.
func sailoutWorld(t *testing.T, carrierX, carrierZ int64) (*units.Unit, *directCommit, *QueueBinding, *goalSpy) {
	t.Helper()
	piece := &units.Unit{
		Handle: 2,
		X:      numeric.Fixed(2400 << 16), Z: numeric.Fixed(520 << 16),
		Def: &content.UnitDef{TransportSize: 1, CanMove: true},
	}
	carrier, commit, b := directWorld(piece)
	carrier.X, carrier.Z = numeric.Fixed(carrierX<<16), numeric.Fixed(carrierZ<<16)
	spy := &goalSpy{}
	b.Movement = spy.adapter()
	return carrier, commit, b, spy
}

func sailoutRecord() *Node {
	// Pickup box from x=2000 to x=2600, drop box far east.
	return &Node{
		ID:                   Lookup("Transport_Loop"),
		RetailSubtypeWords32: PackTransportLoopWords(2000<<16, 384<<16, 600<<16, 256<<16, 4000<<16, 384<<16, 600<<16, 256<<16, nil),
	}
}

// TestTransportLoopLoadSailsTheHullToItsBox: with the cargo out of reach the
// load leg must move the carrier itself. It used to hand the piece a walk order
// and leave the hull where it unloaded, so a box on the bank looked like a route
// that had simply stopped.
func TestTransportLoopLoadSailsTheHullToItsBox(t *testing.T) {
	carrier, _, b, spy := sailoutWorld(t, 768, 512)
	q := BindQueueBinding(carrier, b)
	n := sailoutRecord()
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	for tick := uint32(1); tick < 4; tick++ {
		if code := transportLoopDirectHandler(carrier, n, pickup, drop, q, tick); code != 2 {
			t.Fatalf("tick %d: handler returned %d, want continue", tick, code)
		}
	}
	if len(spy.goals) == 0 {
		t.Fatal("the load leg never moved the hull")
	}
	first := spy.goals[0]
	// X is the box's near edge; Z is on the carrier's own berth lane along that
	// edge, so it only has to fall inside the edge span.
	// The berth stands three cells off the rim so the hull does not overhang the
	// cargo area.
	stand := numeric.Fixed(3 * 16 << 16)
	if first.X != numeric.Fixed(2000<<16)-stand {
		t.Fatalf("goal x=%v, want the box's near edge minus a stand-off %v", first.X, numeric.Fixed(2000<<16)-stand)
	}
	if first.Z < numeric.Fixed(384<<16) || first.Z > numeric.Fixed(640<<16) {
		t.Fatalf("goal z=%v, outside the box edge 384..640", first.Z)
	}
	if first.Owner != carrier.Handle {
		t.Fatalf("goal owner %d, want the carrier %d", first.Owner, carrier.Handle)
	}
}

// TestTransportLoopLoadDoesNotRestartItsGoalEveryTick: a point goal replaced on
// every pass restarts the mover's path, so the hull would shake in place instead
// of sailing. The second and third passes must reuse the record's goal.
func TestTransportLoopLoadDoesNotRestartItsGoalEveryTick(t *testing.T) {
	carrier, _, b, spy := sailoutWorld(t, 768, 512)
	q := BindQueueBinding(carrier, b)
	n := sailoutRecord()
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	for tick := uint32(1); tick < 40; tick++ {
		transportLoopDirectHandler(carrier, n, pickup, drop, q, tick)
	}
	if len(spy.goals) != 1 {
		t.Fatalf("installed %d goals in 40 ticks, want one", len(spy.goals))
	}
}

// TestTransportLoopLoadLeavesAHullThatIsAlreadyAtTheBox: a hull floating at the
// rim must not be pushed around by the load leg, or it would never sit still
// long enough to be loaded.
func TestTransportLoopLoadLeavesAHullThatIsAlreadyAtTheBox(t *testing.T) {
	carrier, _, b, spy := sailoutWorld(t, 1980, 512) // two cells off the rim
	q := BindQueueBinding(carrier, b)
	n := sailoutRecord()
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	for tick := uint32(1); tick < 10; tick++ {
		transportLoopDirectHandler(carrier, n, pickup, drop, q, tick)
	}
	if len(spy.goals) != 0 {
		t.Fatalf("the hull at the rim was moved: %v", spy.goals)
	}
}

// TestTransportLoopSettleSailsBackToTheLoadBox: after a delivery the record
// returns to the load leg, and that leg is what carries the hull back across the
// water. Without it the carrier finished each drop and stayed there for ever.
func TestTransportLoopSettleSailsBackToTheLoadBox(t *testing.T) {
	carrier, _, b, spy := sailoutWorld(t, 4300, 512) // parked past the drop box
	q := BindQueueBinding(carrier, b)
	n := sailoutRecord()
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	n.Phase = transportLoopPhaseDirectSettle
	n.Param3 = 0
	tick := uint32(transportLoopUnloadSettleTicks + 1)
	if code := transportLoopDirectHandler(carrier, n, pickup, drop, q, tick); code != 2 {
		t.Fatalf("settle returned %d, want continue", code)
	}
	if n.Phase != transportLoopPhaseDirectLoad {
		t.Fatalf("phase %d, want the load leg", n.Phase)
	}
	if code := transportLoopDirectHandler(carrier, n, pickup, drop, q, tick+1); code != 2 {
		t.Fatalf("load returned %d, want continue", code)
	}
	if len(spy.goals) == 0 {
		t.Fatal("nothing carried the hull back to the load box")
	}
	stand := numeric.Fixed(3 * 16 << 16)
	if got := spy.goals[0].X; got != numeric.Fixed(2600<<16)+stand {
		t.Fatalf("return goal x=%v, want the load box's near edge plus a stand-off %v",
			got, numeric.Fixed(2600<<16)+stand)
	}
}

// TestTransportLoopLoadSailsWithAnEmptyBox: the box may be drawn before the
// cargo reaches it. The hull still belongs on station beside it, not parked
// wherever the last delivery left it.
func TestTransportLoopLoadSailsWithAnEmptyBox(t *testing.T) {
	carrier, _, b := directWorld()
	carrier.X, carrier.Z = numeric.Fixed(768<<16), numeric.Fixed(512<<16)
	spy := &goalSpy{}
	b.Movement = spy.adapter()
	q := BindQueueBinding(carrier, b)
	n := sailoutRecord()
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	for tick := uint32(1); tick < 4; tick++ {
		if code := transportLoopDirectHandler(carrier, n, pickup, drop, q, tick); code != 2 {
			t.Fatalf("tick %d: handler returned %d, want continue", tick, code)
		}
	}
	if len(spy.goals) == 0 {
		t.Fatal("an empty box left the hull parked")
	}
}

// TestTransportLoopLoadGathersTheWholeBoxAtOnce: every piece in the box gets
// its walk order in the same pass. One piece per refresh window meant a box of
// two dozen units took half a minute of standing still before the hull could
// start loading.
func TestTransportLoopLoadGathersTheWholeBoxAtOnce(t *testing.T) {
	pieces := make([]*units.Unit, 0, 24)
	for i := 0; i < 24; i++ {
		pieces = append(pieces, &units.Unit{
			Handle: pool.Handle(10 + i),
			X:      numeric.Fixed((2050 + (i%6)*32) << 16),
			Z:      numeric.Fixed((400 + (i/6)*32) << 16),
			Def:    &content.UnitDef{TransportSize: 1, CanMove: true},
		})
	}
	carrier, _, b := directWorld(pieces...)
	carrier.X, carrier.Z = numeric.Fixed(768<<16), numeric.Fixed(512<<16)
	for _, p := range pieces {
		BindQueueBinding(p, b)
	}
	q := BindQueueBinding(carrier, b)
	n := sailoutRecord()
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	transportLoopDirectHandler(carrier, n, pickup, drop, q, 1)
	walking := 0
	for _, p := range pieces {
		if pq := QueueOfUnit(p); pq != nil && len(pq.primary) != 0 {
			walking++
		}
	}
	if walking < 12 {
		t.Fatalf("%d of %d pieces were waved at the hull in one pass", walking, len(pieces))
	}
}

// TestTransportLoopLoadedHullLeavesAnEmptyBox: a half-loaded hull must not wait
// on a box that has nothing left for it. Two hulls sharing one box left one of
// them standing on station with a full hold and no trip.
func TestTransportLoopLoadedHullLeavesAnEmptyBox(t *testing.T) {
	carrier, _, b := directWorld()
	carrier.X, carrier.Z = numeric.Fixed(768<<16), numeric.Fixed(512<<16)
	carrier.Attachment.Cargo = []pool.Handle{99}
	q := BindQueueBinding(carrier, b)
	n := sailoutRecord()
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	transportLoopDirectHandler(carrier, n, pickup, drop, q, 1)
	if n.Param1 != 1 {
		t.Fatalf("wait window started at %d, want 1", n.Param1)
	}
	transportLoopDirectHandler(carrier, n, pickup, drop, q, 1+transportLoopLoadWait+1)
	if n.Phase != transportLoopPhaseDirectApproach {
		t.Fatalf("phase %d, want the drop leg", n.Phase)
	}
}

// TestTransportLoopLoadedHullLeavesWithAFullHold: a hold that reads as loaded
// leaves, whatever the content claims its capacity is. A sentinel capacity
// never reports itself full, so the count is the stop.
func TestTransportLoopLoadedHullLeavesWithAFullHold(t *testing.T) {
	carrier, _, b := directWorld()
	carrier.X, carrier.Z = numeric.Fixed(1980<<16), numeric.Fixed(512<<16)
	carrier.Def.TransportCapacity = 255 // a -1 wrapped: never full on its own
	q := BindQueueBinding(carrier, b)
	for i := 0; i < transportLoopHoldCap; i++ {
		carrier.Attachment.Cargo = append(carrier.Attachment.Cargo, pool.Handle(100+i))
	}
	n := sailoutRecord()
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	if code := transportLoopDirectHandler(carrier, n, pickup, drop, q, 1); code != 2 {
		t.Fatalf("handler returned %d, want continue", code)
	}
	if n.Phase != transportLoopPhaseDirectApproach {
		t.Fatalf("phase %d, want the drop leg with %d pieces aboard", n.Phase, len(carrier.Attachment.Cargo))
	}
}

// TestTransportLoopHullsBerthInTheirOwnLanes: two carriers on one box must not
// aim at the same point on its edge, or they drive into each other and neither
// can be loaded.
func TestTransportLoopHullsBerthInTheirOwnLanes(t *testing.T) {
	carrier, _, _ := directWorld()
	second := &units.Unit{
		Handle: carrier.Handle + 1,
		X:      carrier.X, Z: carrier.Z,
		Def: &content.UnitDef{CanLoad: true, TransportCapacity: 2, Floater: true},
	}
	// Both hulls have to be visible to the world walk: the lane is this hull's
	// slot among the carriers running the route, so a world that shows only one
	// of them cannot answer the question.
	adapter := NewWorldQueryAdapter(WorldQueryAdapterConfig{
		ForEachUnit: func(visit func(pool.Handle, *units.Unit) bool) {
			visit(carrier.Handle, carrier)
			visit(second.Handle, second)
		},
		LookupUnit: func(h pool.Handle) *units.Unit {
			if h == second.Handle {
				return second
			}
			return carrier
		},
	})
	b := &QueueBinding{World: adapter}
	id := Lookup("Transport_Loop")
	for _, u := range []*units.Unit{carrier, second} {
		q := BindQueueBinding(u, b)
		q.PushHead(id, Node{ID: id})
	}
	rect := transportLoopRect{X: 2000 << 16, Z: 384 << 16, W: 600 << 16, H: 256 << 16}
	first := &Node{}
	other := &Node{}
	transportLoopHullToBox(carrier, first, rect, 1)
	transportLoopHullToBox(second, other, rect, 1)
	if first.GoalZ == other.GoalZ {
		t.Fatalf("both hulls aimed at z=%v", first.GoalZ)
	}
	if d := first.GoalZ - other.GoalZ; d != transportLoopBerthGap && d != -transportLoopBerthGap {
		t.Fatalf("lane gap %v, want one full berth gap %v", d, transportLoopBerthGap)
	}
}

// TestTransportLoopDoesNotDropWhileCrossing: a hull on its way to the drop is
// not a hull that has stalled. The old clock released after a second and a half
// of any crossing, which set pieces down inside the far box while the ship was
// still at the load side — the cargo appeared to teleport.
func TestTransportLoopDoesNotDropWhileCrossing(t *testing.T) {
	piece := &units.Unit{
		Handle: 2,
		X:      numeric.Fixed(800 << 16), Z: numeric.Fixed(512 << 16),
		Def: &content.UnitDef{TransportSize: 1, CanMove: true},
	}
	carrier, commit, b := directWorld(piece)
	carrier.X, carrier.Z = numeric.Fixed(768<<16), numeric.Fixed(512<<16)
	carrier.Attachment.Cargo = []pool.Handle{piece.Handle}
	piece.Attachment.Carrier = carrier.Handle
	q := BindQueueBinding(carrier, b)
	n := sailoutRecord()
	n.Phase = transportLoopPhaseDirectApproach
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	for tick := uint32(1); tick < 200; tick++ {
		carrier.X += numeric.Fixed(1 << 16) // one cell per tick, still far from the drop
		if code := transportLoopDirectHandler(carrier, n, pickup, drop, q, tick); code != 2 {
			t.Fatalf("tick %d: handler returned %d", tick, code)
		}
		if len(commit.dropped) != 0 {
			t.Fatalf("tick %d: released at x=%v, still crossing", tick, carrier.X)
		}
	}
}

// TestTransportLoopDenseStopsFillANarrowBox: the spaced lattice can leave a
// box with fewer marks than it has room for pieces, which is how a load stopped
// after its first piece. The dense list must cover the box.
func TestTransportLoopDenseStopsFillANarrowBox(t *testing.T) {
	carrier, _, b := directWorld()
	cargo := &units.Unit{Handle: 2, Def: &content.UnitDef{TransportSize: 1, CanMove: true}}
	rect := transportLoopRect{
		X: numeric.Fixed(2000 << 16), Z: numeric.Fixed(512 << 16),
		W: numeric.Fixed(6 * 16 << 16), H: numeric.Fixed(4 * 16 << 16),
	}
	spaced := transportLoopStops(rect, b, cargo, carrier.X, carrier.Z)
	dense := transportLoopStopsDense(rect, b, cargo, carrier.X, carrier.Z)
	if len(dense) <= len(spaced) {
		t.Fatalf("dense marks %d, spaced marks %d: the fallback has to offer more", len(dense), len(spaced))
	}
	seen := map[[2]int64]bool{}
	for _, s := range dense {
		key := [2]int64{int64(s[0]), int64(s[1])}
		if seen[key] {
			t.Fatalf("dense marks repeat %v", s)
		}
		seen[key] = true
		if !transportLoopGroundFits(b, cargo, s[0], s[1]) {
			t.Fatalf("dense mark %v does not fit the ground", s)
		}
	}
}

// TestTransportLoopFastLoadTakesTheWholeRadiusInOnePass: fast load means the
// units standing at the waterline all go aboard on the pass that sees them, not
// one per tick.
func TestTransportLoopFastLoadTakesTheWholeRadiusInOnePass(t *testing.T) {
	var pieces []*units.Unit
	for i := 0; i < 4; i++ {
		pieces = append(pieces, &units.Unit{
			Handle: pool.Handle(2 + i),
			X:      numeric.Fixed((768 + i) << 16), Z: numeric.Fixed(512 << 16),
			Def: &content.UnitDef{TransportSize: 1, CanMove: true, Floater: true},
		})
	}
	carrier, commit, b := directWorld(pieces...)
	carrier.Def.TransportCapacity = 8
	q := BindQueueBinding(carrier, b)
	n := &Node{ID: Lookup("Transport_Loop"), RetailSubtypeWords32: PackTransportLoopWords(
		0, 384<<16, 1024<<16, 256<<16, 3200<<16, 384<<16, 1024<<16, 256<<16, nil)}
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	transportLoopDirectHandler(carrier, n, pickup, drop, q, 1)
	if len(commit.attached) != len(pieces) {
		t.Fatalf("lifted %v in one pass, want all %d pieces", commit.attached, len(pieces))
	}
}

// TestTransportLoopFastUnloadEmptiesTheHoldInOnePass: one pass puts the whole
// hold down, again not one piece per settle.
func TestTransportLoopFastUnloadEmptiesTheHoldInOnePass(t *testing.T) {
	var pieces []*units.Unit
	for i := 0; i < 3; i++ {
		pieces = append(pieces, &units.Unit{
			Handle: pool.Handle(2 + i),
			X:      numeric.Fixed(800 << 16), Z: numeric.Fixed(512 << 16),
			Def: &content.UnitDef{TransportSize: 1, CanMove: true, Floater: true},
		})
	}
	carrier, commit, b := directWorld(pieces...)
	carrier.Def.TransportCapacity = 8
	for _, p := range pieces {
		commit.AttachCargo(carrier.Handle, p.Handle)
	}
	q := BindQueueBinding(carrier, b)
	n := &Node{ID: Lookup("Transport_Loop"), RetailSubtypeWords32: PackTransportLoopWords(
		700<<16, 400<<16, 400<<16, 400<<16, 700<<16, 400<<16, 400<<16, 400<<16, nil)}
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	n.Phase = transportLoopPhaseDirectApproach
	for tick := uint32(1); tick < 8 && len(carrier.Attachment.Cargo) != 0; tick++ {
		transportLoopDirectHandler(carrier, n, pickup, drop, q, tick)
	}
	if len(carrier.Attachment.Cargo) != 0 {
		t.Fatalf("%d pieces still aboard after the unload pass", len(carrier.Attachment.Cargo))
	}
	if len(commit.dropped) != len(pieces) {
		t.Fatalf("dropped %d of %d pieces", len(commit.dropped), len(pieces))
	}
	seen := map[[2]numeric.Fixed]bool{}
	for _, d := range commit.dropped {
		cell := [2]numeric.Fixed{d[1], d[2]}
		if seen[cell] {
			t.Fatalf("two pieces landed on the same cell %v", cell)
		}
		seen[cell] = true
	}
}
