package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// TestTransportLoopFillBoxPullsQueueIntoBox pins the back-fill leg: a piece
// taken out of a load box leaves a hole, and the units waiting outside the rim
// are pulled into it. Without this the hull works the front of the box while
// the column it exists to drain stands outside, which reads as "it lifts a few
// units and then idles".
func TestTransportLoopFillBoxPullsQueueIntoBox(t *testing.T) {
	fixed := func(v int64) numeric.Fixed { return numeric.Fixed(v << 16) }

	carrier := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true, CanMove: true, BMCode: 1}}
	queue := &units.Unit{Handle: 2, Def: &content.UnitDef{CanMove: true, BMCode: 1}}
	carrier.X, carrier.Z = fixed(0), fixed(0)
	// One row outside the rim, on the left: two pieces waiting to come in.
	queue.X, queue.Z = fixed(-64), fixed(32)
	waiting := &units.Unit{Handle: 3, Def: &content.UnitDef{CanMove: true, BMCode: 1}}
	waiting.X, waiting.Z = fixed(-64), fixed(96)

	list := []*units.Unit{carrier, queue, waiting}
	adapter := &WorldQueryAdapter{}
	adapter.SetForEachUnit(func(visit func(pool.Handle, *units.Unit) bool) {
		for _, u := range list {
			if visit(u.Handle, u) {
				return
			}
		}
	})
	adapter.SetForEachUnitInRadius(func(_ numeric.Fixed, _ numeric.Fixed, _ numeric.Fixed, visit func(pool.Handle, *units.Unit) bool) {
		for _, u := range list {
			if visit(u.Handle, u) {
				return
			}
		}
	})
	qb := &QueueBinding{World: adapter}
	BindQueue(queue, &Queue{})
	BindQueue(waiting, &Queue{})

	rect := transportLoopRect{X: fixed(0), Z: fixed(0), W: fixed(128), H: fixed(128)}
	if moved := transportLoopFillBox(carrier, qb, rect, 10); moved == 0 {
		t.Fatalf("fill pulled %d units, want at least one", moved)
	}
	for _, u := range []*units.Unit{queue, waiting} {
		q := QueueOfUnit(u)
		if q == nil || q.Head() == nil {
			continue
		}
		h := q.Head()
		if h.ID != Lookup("Move_Ground") {
			t.Fatalf("fill queued %q, want Move_Ground", DescriptorFor(h.ID).Name)
		}
		if !rect.inside(h.GoalX, h.GoalZ) {
			t.Fatalf("fill sent unit %d to (%d,%d), outside the load box", u.Handle, h.GoalX>>16, h.GoalZ>>16)
		}
	}
}

// TestTransportLoopFillBoxLeavesBusyUnits pins the other half: a piece with an
// order of its own is somebody's work, not cargo, and a box drawn across a base
// must not drag a constructor off its job.
func TestTransportLoopFillBoxLeavesBusyUnits(t *testing.T) {
	fixed := func(v int64) numeric.Fixed { return numeric.Fixed(v << 16) }

	carrier := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true, CanMove: true, BMCode: 1}}
	busy := &units.Unit{Handle: 2, Def: &content.UnitDef{CanMove: true, BMCode: 1}}
	carrier.X, carrier.Z = fixed(0), fixed(0)
	busy.X, busy.Z = fixed(-64), fixed(32)

	adapter := &WorldQueryAdapter{}
	list := []*units.Unit{carrier, busy}
	adapter.SetForEachUnit(func(visit func(pool.Handle, *units.Unit) bool) {
		for _, u := range list {
			if visit(u.Handle, u) {
				return
			}
		}
	})
	adapter.SetForEachUnitInRadius(func(_ numeric.Fixed, _ numeric.Fixed, _ numeric.Fixed, visit func(pool.Handle, *units.Unit) bool) {
		for _, u := range list {
			if visit(u.Handle, u) {
				return
			}
		}
	})
	qb := &QueueBinding{World: adapter}
	BindQueue(busy, &Queue{})
	bq := QueueOfUnit(busy)
	if bq == nil {
		t.Fatal("no queue for the busy unit")
	}
	bq.PushHead(Lookup("Move_Ground"), NewNodeForOrder(Lookup("Move_Ground"), 0, fixed(-512), 0, fixed(32), 1, busy.Handle, false))

	rect := transportLoopRect{X: fixed(0), Z: fixed(0), W: fixed(128), H: fixed(128)}
	if moved := transportLoopFillBox(carrier, qb, rect, 10); moved != 0 {
		t.Fatalf("fill pulled %d units, want none: the unit already has an order", moved)
	}
}
// TestTransportLoopFillBoxClosesUpInsideTheBox pins the back-fill inside the
// box: a piece that has drifted off the lattice is sent to the nearest free
// point, and a piece already on its point is left where it stands. Without the
// first half a box that loses its front row stops feeding the hull; without the
// second half a settled box is shuffled on every pass.
func TestTransportLoopFillBoxClosesUpInsideTheBox(t *testing.T) {
	fixed := func(v int64) numeric.Fixed { return numeric.Fixed(v << 16) }

	carrier := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true, CanMove: true, BMCode: 1}}
	drifted := &units.Unit{Handle: 2, Def: &content.UnitDef{CanMove: true, BMCode: 1}}
	settled := &units.Unit{Handle: 3, Def: &content.UnitDef{CanMove: true, BMCode: 1}}
	carrier.X, carrier.Z = fixed(0), fixed(0)
	// One cell off the row, inside the box.
	drifted.X, drifted.Z = fixed(40), fixed(8)
	// Four world units off the lattice point at (16,64): counted as standing
	// on it, because a piece this close is already where it belongs.
	settled.X, settled.Z = fixed(20), fixed(64)

	list := []*units.Unit{carrier, drifted, settled}
	adapter := &WorldQueryAdapter{}
	adapter.SetForEachUnit(func(visit func(pool.Handle, *units.Unit) bool) {
		for _, u := range list {
			if visit(u.Handle, u) {
				return
			}
		}
	})
	adapter.SetForEachUnitInRadius(func(_ numeric.Fixed, _ numeric.Fixed, _ numeric.Fixed, visit func(pool.Handle, *units.Unit) bool) {
		for _, u := range list {
			if visit(u.Handle, u) {
				return
			}
		}
	})
	qb := &QueueBinding{World: adapter}
	BindQueue(drifted, &Queue{})
	BindQueue(settled, &Queue{})

	rect := transportLoopRect{X: fixed(0), Z: fixed(0), W: fixed(128), H: fixed(128)}
	if moved := transportLoopFillBox(carrier, qb, rect, 10); moved != 1 {
		t.Fatalf("fill pulled %d units, want one: only the drifted piece has to move", moved)
	}
	q := QueueOfUnit(drifted)
	if q == nil || q.Head() == nil {
		t.Fatal("the drifted piece was not given a move")
	}
	if h := q.Head(); !rect.inside(h.GoalX, h.GoalZ) {
		t.Fatalf("drifted piece sent outside the box to (%d,%d)", h.GoalX>>16, h.GoalZ>>16)
	}
	if q := QueueOfUnit(settled); q != nil && q.Head() != nil {
		t.Fatal("the settled piece was moved: a piece on its point must be left alone")
	}
}
