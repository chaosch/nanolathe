package pool

import "testing"

// The published handle ceiling is a monotone high-water mark: it has to cover
// every slot that can go live again, so freeing the top slot must not lower it
// (scripts scan up to the ceiling and would skip a reused slot above it).
func TestHighestUsedHandleIsMonotone(t *testing.T) {
	p := NewUnitsSliced(2)
	if got := p.HighestUsedHandle(); got != 0 {
		t.Fatalf("fresh pool high water %d, want 0", got)
	}
	first, ok := p.AllocForPlayerWithDef(0, 7, false, -1)
	if !ok {
		t.Fatal("first allocation failed")
	}
	second, ok := p.AllocForPlayerWithDef(0, 7, false, -1)
	if !ok {
		t.Fatal("second allocation failed")
	}
	if got, want := p.HighestUsedHandle(), int(second); got != want {
		t.Fatalf("high water %d, want %d", got, want)
	}
	p.Free(second)
	if got, want := p.HighestUsedHandle(), int(second); got != want {
		t.Fatalf("high water after freeing the top slot %d, want it retained at %d", got, want)
	}
	// A forced-slot allocation in a later player slice must raise it too.
	forced, ok := p.AllocForcedWithDef(1, 7, 4, false, -1)
	if !ok {
		t.Fatal("forced allocation failed")
	}
	if got, want := p.HighestUsedHandle(), int(forced); got != want {
		t.Fatalf("high water after forced slot %d, want %d", got, want)
	}
	if int(first) >= int(forced) {
		t.Fatalf("fixture handles %d and %d are not in slice order", first, forced)
	}
}
