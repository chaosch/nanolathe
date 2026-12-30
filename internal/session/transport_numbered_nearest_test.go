package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// A free lamp is handed to the carrier by where the carrier stands, measured to
// the lamp it walks to first: the load end of the lane. Measuring to the middle
// of the leg instead names a place nobody stands on, and on a sheet whose legs
// are not all the same length the two orders disagree -- the hull beside the
// end of one lane is sent at another and crosses its mate on the way in.
func TestNearestFreeLampReadsTheLoadEnd(t *testing.T) {
	const cell = numeric.Fixed(16 << 16)
	board := &routeLaneBoard{lanes: [][2][2]numeric.Fixed{
		{{0, 0}, {100 * cell, 0}},        // load 0, middle 50
		{{30 * cell, 0}, {70 * cell, 0}}, // load 30, middle 50
		{{60 * cell, 0}, {60 * cell, 0}}, // load 60, middle 60
	}}
	seg := []int{0, 1, 2}
	used := make([]bool, len(board.lanes))

	east := &units.Unit{X: 60 * cell, Z: 0}
	if got := routeNearestFreeLamp(board, seg, used, east); got != 2 {
		t.Fatalf("the hull at the east end was handed lane %d, want 2: the sheet was read by its middle", got)
	}
	west := &units.Unit{X: 0, Z: 0}
	if got := routeNearestFreeLamp(board, seg, used, west); got != 0 {
		t.Fatalf("the hull at the west end was handed lane %d, want 0", got)
	}
	// A lamp already held is passed over even when it is the nearest one.
	used[0] = true
	if got := routeNearestFreeLamp(board, seg, used, west); got != 1 {
		t.Fatalf("the hull at the west end was handed lane %d, want 1: lane 0 is held", got)
	}
}
