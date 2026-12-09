package main

import "testing"

// TestAutoGCPercentKeepsSmallBoxesCollecting pins the two clamps: a live heap
// near physical memory still collects, and a tiny heap on a huge box stops the
// collector from running every few megabytes.
func TestAutoGCPercentKeepsSmallBoxesCollecting(t *testing.T) {
	const gib = int64(1) << 30
	cases := []struct {
		name        string
		live, total int64
		current     int
		want        int
		changed     bool
	}{
		{"weak-16g-3g", 3 * gib, 16 * gib, 0, 193, true},
		{"weak-16g-3g-near", 3 * gib, 16 * gib, 200, 193, false},
		{"small-8g-3g", 3 * gib, 8 * gib, 0, 100, true},
		{"big-64g-3g", 3 * gib, 64 * gib, 0, 300, true}, // capped at 4x live, not at 55% of RAM
	}
	for _, tc := range cases {
		got, changed := autoGCPercent(tc.live, tc.total, tc.current)
		if changed != tc.changed || (changed && got != tc.want) {
			t.Fatalf("%s: got (%d,%v) want (%d,%v)", tc.name, got, changed, tc.want, tc.changed)
		}
	}
}
