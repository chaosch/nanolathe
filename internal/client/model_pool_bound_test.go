package client

import "testing"

// TestPolySlotPoolWrapsAfterBudget pins the recording pool bound: a frame that
// borrows more subjects than the pool holds must come back around to an earlier
// slot instead of appending a new one per subject, which retained thousands of
// slots and several gigabytes of capacity on a 3300-unit battle.
func TestPolySlotPoolWrapsAfterBudget(t *testing.T) {
	c := &Client{}
	c.modelScratch.active = true
	c.modelScratch.polySlots = 4

	first := c.borrowPolys(1, 2)
	p := first.next(1)
	p.x[0] = 7

	for i := 0; i < 3; i++ {
		c.borrowPolys(1, 2)
	}
	if len(c.modelScratch.polys) != 4 {
		t.Fatalf("pool grew to %d slots, want 4", len(c.modelScratch.polys))
	}
	// The slot lent first is untouched while the other three are in use.
	if first.polys[0].x[0] != 7 {
		t.Fatalf("first slot was rewritten before its turn came round")
	}

	wrap := c.borrowPolys(2, 3)
	if wrap != first {
		t.Fatalf("fifth borrow took %p, want the first slot %p", wrap, first)
	}
	if c.modelScratch.polyWraps != 1 {
		t.Fatalf("wraps %d, want 1", c.modelScratch.polyWraps)
	}
	if len(wrap.polys) != 0 || wrap.corner != 0 {
		t.Fatalf("wrapped slot kept %d faces and %d corners", len(wrap.polys), wrap.corner)
	}
	if len(c.modelScratch.polys) != 4 {
		t.Fatalf("pool grew past its budget to %d slots", len(c.modelScratch.polys))
	}
}

// TestPolySlotPoolUnboundedKeepsOneSlotPerBorrow is the escape hatch:
// NANOLATHE_POLY_SLOTS=0 restores the old one-slot-per-subject pool so a run can
// be compared against the bounded behaviour.
func TestPolySlotPoolUnboundedKeepsOneSlotPerBorrow(t *testing.T) {
	c := &Client{}
	c.modelScratch.active = true
	c.modelScratch.polySlots = -1

	seen := make(map[*polyScratch]bool)
	for i := 0; i < 70; i++ {
		seen[c.borrowPolys(1, 2)] = true
	}
	if len(seen) != 70 {
		t.Fatalf("%d distinct slots for 70 borrows, want one per borrow", len(seen))
	}
}

// TestPolySlotBudgetDefault checks the default bound and that the environment
// override wins, including the unbounded request.
func TestPolySlotBudgetDefault(t *testing.T) {
	t.Setenv("NANOLATHE_POLY_SLOTS", "")
	if got := polySlotBudget(); got != defaultPolySlots {
		t.Fatalf("default budget %d, want %d", got, defaultPolySlots)
	}
	t.Setenv("NANOLATHE_POLY_SLOTS", "12")
	if got := polySlotBudget(); got != 12 {
		t.Fatalf("budget %d, want 12", got)
	}
	t.Setenv("NANOLATHE_POLY_SLOTS", "0")
	if got := polySlotBudget(); got != -1 {
		t.Fatalf("budget %d, want -1 for unbounded", got)
	}
}
