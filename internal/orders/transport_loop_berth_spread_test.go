package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// TestTransportLoopBerthStartSpreadsCarriers pins the spread: one route's
// carriers must not all start their berth walk at the same mark, or the first
// arrival works the near piece and the rest orbit it while the box stands
// empty. Six hulls over four marks have to land on more than one of them.
func TestTransportLoopBerthStartSpreadsCarriers(t *testing.T) {
	seen := make(map[int]bool)
	for h := pool.Handle(1); h <= 6; h++ {
		seen[transportLoopBerthStart(&units.Unit{Handle: h}, 4)] = true
	}
	if len(seen) < 2 {
		t.Fatalf("six hulls start on %d of four marks, want a spread", len(seen))
	}
	// A one-mark box has nothing to spread over.
	if got := transportLoopBerthStart(&units.Unit{Handle: 9}, 1); got != 0 {
		t.Fatalf("single mark start %d, want 0", got)
	}
}

// TestTransportLoopUnloadStartWalksOnRetry pins the retry walk: a refused drop
// mark must hand over to the next one instead of being asked again.
func TestTransportLoopUnloadStartWalksOnRetry(t *testing.T) {
	u := &units.Unit{Handle: 3}
	if transportLoopUnloadStart(u, 0, 5) == transportLoopUnloadStart(u, 1, 5) {
		t.Fatal("the retry counter does not move the start mark")
	}
}

// TestTransportLoopFullCarrierClearsSharedStrip pins the deadlock fix: a hull
// with no free slot guards nothing in the load box, so the pieces standing in
// the strip the two boxes share are walked out. Keeping the guard regardless
// left every overlapping route with a full carrier that could never unload,
// because the strip stayed occupied by cargo it could no longer take.
func TestTransportLoopFullCarrierClearsSharedStrip(t *testing.T) {
	fixed := func(v int64) numeric.Fixed { return numeric.Fixed(v << 16) }

	carrier := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true, CanMove: true, TransportCapacity: 1, BMCode: 1}}
	carrier.X, carrier.Z = fixed(0), fixed(0)
	carrier.Attachment.Cargo = []pool.Handle{2}

	cargo := &units.Unit{Handle: 2, Def: &content.UnitDef{CanMove: true, BMCode: 1}}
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
	if moved := transportLoopClearDropBox(carrier, qb, drop, load, 10); moved != 1 {
		t.Fatalf("walk-out pushed %d units, want the one piece the full hull cannot take", moved)
	}
}