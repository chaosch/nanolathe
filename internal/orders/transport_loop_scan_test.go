package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// TestTransportLoopScanVisitsEverySlot pins the radius walk's continue/stop
// contract. The walk ends as soon as a visitor returns true, so a scanner that
// answers true from a reject branch sees only its first slot — and that slot is
// usually the carrier itself, which makes the scan return nil on every tick.
func TestTransportLoopScanVisitsEverySlot(t *testing.T) {
	fixed := func(v int64) numeric.Fixed { return numeric.Fixed(v << 16) }

	// The carrier declares no transportsize: the loop must still admit cargo,
	// which is exactly the "smallest hull cannot carry anything" complaint.
	carrier := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true, TransportCapacity: 4}}
	far := &units.Unit{Handle: 3, Def: &content.UnitDef{CanMove: true, FootprintX: 24}}
	near := &units.Unit{Handle: 2, Def: &content.UnitDef{CanMove: true, FootprintX: 12}}
	carrier.X, carrier.Z = fixed(0), fixed(0)
	near.X, near.Z = fixed(10), fixed(0)
	far.X, far.Z = fixed(150), fixed(0)

	adapter := &WorldQueryAdapter{}
	adapter.SetForEachUnitInRadius(func(_, _, _ numeric.Fixed, visit func(pool.Handle, *units.Unit) bool) {
		for _, u := range []*units.Unit{carrier, far, near} {
			if visit(u.Handle, u) {
				return
			}
		}
	})
	q := &Queue{binding: &QueueBinding{World: adapter}}
	BindQueue(carrier, q)

	rect := transportLoopRect{X: fixed(-200), Z: fixed(-200), W: fixed(400), H: fixed(400)}
	got := transportLoopScan(carrier, rect)
	if got == nil {
		t.Fatal("scan returned nil although two admissible candidates sit inside the rectangle")
	}
	if got.Handle != near.Handle {
		t.Fatalf("scan picked handle %d, want the nearest candidate %d", got.Handle, near.Handle)
	}
}
