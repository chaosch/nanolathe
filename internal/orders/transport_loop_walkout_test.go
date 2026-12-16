package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// TestTransportLoopWalkOutPushesGroundMove pins the descriptor the walk-out leg
// queues. `Lookup("Move")` answers zero — the row is named `Move_Ground` — so a
// walk-out built on the bare name returns before it visits a single unit and
// every dropped cargo stays parked inside the box forever.
func TestTransportLoopWalkOutPushesGroundMove(t *testing.T) {
	fixed := func(v int64) numeric.Fixed { return numeric.Fixed(v << 16) }

	carrier := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true, CanMove: true, BMCode: 1}}
	cargo := &units.Unit{Handle: 2, Def: &content.UnitDef{CanMove: true, BMCode: 1}}
	carrier.X, carrier.Z = fixed(0), fixed(0)
	cargo.X, cargo.Z = fixed(64), fixed(64)

	adapter := &WorldQueryAdapter{}
	adapter.SetForEachUnit(func(visit func(pool.Handle, *units.Unit) bool) {
		for _, u := range []*units.Unit{carrier, cargo} {
			if visit(u.Handle, u) {
				return
			}
		}
	})
	qb := &QueueBinding{World: adapter}
	BindQueue(cargo, &Queue{})

	rect := transportLoopRect{X: fixed(0), Z: fixed(0), W: fixed(256), H: fixed(256)}
	if moved := transportLoopClearDropBox(carrier, qb, rect, transportLoopRect{}, 10); moved != 1 {
		t.Fatalf("walk-out pushed %d units, want exactly the one cargo", moved)
	}
	q := QueueOfUnit(cargo)
	if q == nil || q.LenPrimary() != 1 {
		t.Fatalf("cargo queue holds %v records, want the walk-out move", q)
	}
	if id := q.Head().ID; id != Lookup("Move_Ground") {
		t.Fatalf("walk-out queued %q, want Move_Ground", DescriptorFor(id).Name)
	}
}

// TestTransportLoopWalkOutKeepsLoadBox pins the overlap guard: a unit standing
// in the load box is waiting to be taken, so two boxes drawn over the same
// ground must not turn the walk-out leg into a way of evicting cargo.
func TestTransportLoopWalkOutKeepsLoadBox(t *testing.T) {
	fixed := func(v int64) numeric.Fixed { return numeric.Fixed(v << 16) }

	carrier := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true, CanMove: true, BMCode: 1}}
	cargo := &units.Unit{Handle: 2, Def: &content.UnitDef{CanMove: true, BMCode: 1}}
	carrier.X, carrier.Z = fixed(0), fixed(0)
	cargo.X, cargo.Z = fixed(64), fixed(64)

	adapter := &WorldQueryAdapter{}
	adapter.SetForEachUnit(func(visit func(pool.Handle, *units.Unit) bool) {
		for _, u := range []*units.Unit{carrier, cargo} {
			if visit(u.Handle, u) {
				return
			}
		}
	})
	qb := &QueueBinding{World: adapter}
	BindQueue(cargo, &Queue{})

	drop := transportLoopRect{X: fixed(0), Z: fixed(0), W: fixed(256), H: fixed(256)}
	load := transportLoopRect{X: fixed(32), Z: fixed(32), W: fixed(64), H: fixed(64)}
	if moved := transportLoopClearDropBox(carrier, qb, drop, load, 10); moved != 0 {
		t.Fatalf("walk-out pushed %d units, want none: the cargo stands in the load box", moved)
	}
}