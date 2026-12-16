package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

func berthBinding(others ...*units.Unit) *QueueBinding {
	return &QueueBinding{World: NewWorldQueryAdapter(WorldQueryAdapterConfig{
		ForEachUnit: func(fn func(pool.Handle, *units.Unit) bool) {
			for _, o := range others {
				fn(o.Handle, o)
			}
		},
	})}
}

// TestTransportLoopBerthSkipsACarrierAlreadyOnTheMark: two carriers on one
// route used to rank the same nearest mark and drive at it, jostling over a
// single tile while the rest of the box stood empty.
func TestTransportLoopBerthSkipsACarrierAlreadyOnTheMark(t *testing.T) {
	other := &units.Unit{Handle: 2, Def: &content.UnitDef{CanLoad: true}, X: 64 << 16}
	u := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true}}
	stops := [][2]numeric.Fixed{{64 << 16, 0}, {160 << 16, 0}}
	x, _, ok := transportLoopBerth(u, berthBinding(other), stops, 0)
	if !ok {
		t.Fatal("no berth")
	}
	if x != 160<<16 {
		t.Fatalf("berth x=%d, want the mark the other carrier is not on", x)
	}
}

// TestTransportLoopClearDropBoxWalksAReleasedUnitOut: a unit that came off the
// hold must leave the box under its own orders, the way a factory's product
// walks off its pad. A hull that keeps the box full has no marks left for the
// next drop.
func TestTransportLoopClearDropBoxWalksAReleasedUnitOut(t *testing.T) {
	moveID := Lookup("Move_Ground")
	if moveID == 0 {
		t.Fatal("Move_Ground is not registered")
	}
	carrier := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true}, X: 0, Z: 0}
	loose := &units.Unit{Handle: 2, Def: &content.UnitDef{CanMove: true}, X: 32 << 16, Z: 32 << 16}
	q := &Queue{}
	BindQueue(loose, q)

	rect := transportLoopRect{X: 0, Z: 0, W: 320 << 16, H: 320 << 16}
	qb := berthBinding(loose)
	if got := transportLoopClearDropBox(carrier, qb, rect, transportLoopRect{}, 10); got != 1 {
		t.Fatalf("walked out %d units, want 1", got)
	}
	if q.LenPrimary() != 1 || q.Primary()[0].ID != moveID {
		t.Fatalf("queue %+v, want one move out of the box", q.Primary())
	}
	head := q.Primary()[0]
	if rect.inside(head.GoalX, head.GoalZ) {
		t.Fatalf("goal %d,%d is still inside the box", head.GoalX, head.GoalZ)
	}
}

// TestTransportLoopClearDropBoxOverridesALeftoverOrder: the load leg leaves a
// record behind on the piece it dropped (retail keeps the stand-by row), and
// reading "queue is not empty" as "it is already on its way out" parked every
// dropped unit in the box for good. A queue whose head does not walk away is
// no reason to leave the piece where the next drop needs the ground.
func TestTransportLoopClearDropBoxOverridesALeftoverOrder(t *testing.T) {
	standby := Lookup("Standby")
	moveID := Lookup("Move_Ground")
	if standby == 0 || moveID == 0 {
		t.Skip("Standby or Move_Ground descriptor unavailable")
	}
	carrier := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true}}
	loose := &units.Unit{Handle: 2, Def: &content.UnitDef{CanMove: true}, X: 32 << 16, Z: 32 << 16}
	q := &Queue{}
	BindQueue(loose, q)
	q.primary = append(q.primary, &Node{ID: standby})

	rect := transportLoopRect{X: 0, Z: 0, W: 320 << 16, H: 320 << 16}
	if got := transportLoopClearDropBox(carrier, berthBinding(loose), rect, transportLoopRect{}, 10); got != 1 {
		t.Fatalf("walked out %d units, want 1", got)
	}
	head := q.Head()
	if head == nil || head.ID != moveID {
		t.Fatalf("head %+v, want a move out of the box in front of the leftover record", head)
	}
}

// TestTransportLoopClearDropBoxReachesPastTheRim: a widened drop lands four
// cells outside the drawn rectangle; those pieces have to be walked away too.
func TestTransportLoopClearDropBoxReachesPastTheRim(t *testing.T) {
	carrier := &units.Unit{Handle: 1, Def: &content.UnitDef{CanLoad: true}}
	outside := &units.Unit{Handle: 2, Def: &content.UnitDef{CanMove: true}, X: 350 << 16, Z: 32 << 16}
	rect := transportLoopRect{X: 0, Z: 0, W: 320 << 16, H: 320 << 16}
	if got := transportLoopClearDropBox(carrier, berthBinding(outside), rect, transportLoopRect{}, 10); got != 1 {
		t.Fatalf("walked out %d units, want the one just past the rim", got)
	}
}
