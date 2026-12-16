package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// loopQueue builds a unit whose queue holds one Transport_Loop record over the
// two rectangles the test names.
func loopQueue(t *testing.T, words []uint32) (*units.Unit, *Queue) {
	t.Helper()
	id := Lookup("Transport_Loop")
	if id == 0 {
		t.Fatal("Transport_Loop is not registered")
	}
	u := &units.Unit{Handle: 1}
	q := &Queue{}
	BindQueue(u, q)
	q.primary = append(q.primary, &Node{ID: id, RetailSubtypeWords32: words})
	return u, q
}

// TestCancelTransportLoopMatchingStopsTheZoneTraffic: deleting a zone stops the
// records drawn on exactly that pair of rectangles, and leaves a loop drawn one
// cell away running. The match is the eight rectangle words, not the identity,
// because the records predate the zone's identity.
func TestCancelTransportLoopMatchingStopsTheZoneTraffic(t *testing.T) {
	onZone := PackTransportLoopWords(0, 0, 320, 320, 640, 0, 320, 320, nil)
	neighbour := PackTransportLoopWords(16, 16, 320, 320, 640, 0, 320, 320, nil)

	u, q := loopQueue(t, onZone)
	other, otherQueue := loopQueue(t, neighbour)

	if got := CancelTransportLoopMatching(u, onZone); got != 1 {
		t.Fatalf("removed %d records, want 1", got)
	}
	if len(q.primary) != 0 {
		t.Fatalf("the zone's record survived: %+v", q.primary)
	}
	if got := CancelTransportLoopMatching(u, onZone); got != 0 {
		t.Fatalf("a second delete removed %d records, want none", got)
	}
	// The neighbouring loop is still running: the delete named an area.
	if got := CancelTransportLoopMatching(other, onZone); got != 0 {
		t.Fatalf("a loop one cell away was removed (%d)", got)
	}
	if len(otherQueue.primary) != 1 {
		t.Fatalf("the neighbouring loop left the queue: %+v", otherQueue.primary)
	}
}
