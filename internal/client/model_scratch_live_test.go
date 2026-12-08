package client

import (
	"testing"
)

// TestLivePolySlotIsReusedAndReset pins the transient outer slot: a borrow that
// lands outside the composition pass hands back the same *polyScratch, emptied
// of the previous subject's faces and corners, so the live projection lane stops
// growing four slices per subject per frame. The corners must come back zeroed
// as well, because a reused lane buffer still carries the previous subject's
// coordinates until next erases them.
func TestLivePolySlotIsReusedAndReset(t *testing.T) {
	c := &Client{}

	first := c.borrowPolys(2, 4)
	a := first.next(2)
	a.x[0], a.x[1] = 11, 12

	second := c.borrowPolys(3, 5)
	if second != first {
		t.Fatalf("live borrows took different slots: %p and %p", first, second)
	}
	if len(second.polys) != 0 || second.corner != 0 {
		t.Fatalf("reused slot kept %d faces and %d corners", len(second.polys), second.corner)
	}
	b := second.next(3)
	if len(b.x) != 3 {
		t.Fatalf("face corners %d, want 3", len(b.x))
	}
	for i := range b.x {
		if b.x[i] != 0 || b.y[i] != 0 {
			t.Fatalf("reused corner %d is %d,%d, want 0,0", i, b.x[i], b.y[i])
		}
	}
}

// TestCloneModelPolysKeepsDetachedSlot pins the exception: cloned polygons are
// published to a retained body and reread on later frames, so the clone must
// never land in the reuse-on-next-borrow slot.
func TestCloneModelPolysKeepsDetachedSlot(t *testing.T) {
	c := &Client{}
	in := []screenPoly{{x: []int32{1, 2}, y: []int32{3, 4}}}
	cloned := c.cloneModelPolys(in)

	live := c.borrowPolys(1, 2)
	q := live.next(1)
	if len(cloned) != 1 || &cloned[0].x[0] == &q.x[0] {
		t.Fatalf("clone shared the live slot")
	}
	q.x[0] = 99
	if cloned[0].x[0] != 1 {
		t.Fatalf("clone corner became %d after the live slot moved on", cloned[0].x[0])
	}
}

// TestLivePolySlotAllocatesOnce is the point of the reuse: after the first
// borrow has grown the slot, later live borrows hand it back without allocating
// the four slices the profile charged to every subject of the live projection
// lane.
func TestLivePolySlotAllocatesOnce(t *testing.T) {
	c := &Client{}
	c.borrowPolys(9, 18).next(3)

	allocs := testing.AllocsPerRun(20, func() {
		c.borrowPolys(9, 18)
	})
	if allocs != 0 {
		t.Fatalf("%v allocations per warm live borrow, want 0", allocs)
	}
}
