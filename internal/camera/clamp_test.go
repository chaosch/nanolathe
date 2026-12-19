package camera

import "testing"

// A viewport wider than the map inverts clampAxis's interval. Clamping an
// origin into an inverted interval returns a different end of it on alternate
// frames, which is what made the picture shake; the fitted clamp holds the map
// on the centred origin instead. A narrow strip map — tall and thin, wide and
// flat, or narrow on both axes — is the same case on whichever axis does not
// fit.
func TestClampOriginForFitHoldsACentredMapWhenTheViewportIsWider(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		origin, mapSize, span, leading int32
	}{
		{"wide map, wide viewport", 0, 1024, 1792, 128},
		{"narrow strip, wide viewport", -64, 512, 1792, 128},
		{"narrow on both axes", 300, 700, 1400, 128},
		{"one pixel too wide", 0, 1024, 1025, 128},
	} {
		want := (tc.mapSize-tc.span)/2 - tc.leading
		got := clampOriginForFit(tc.origin, tc.mapSize, tc.span, tc.leading)
		if got != want {
			t.Fatalf("%s: origin %d, want the centred %d", tc.name, got, want)
		}
		// A fit that moves the origin has to leave it alone on the next frame:
		// that is the whole difference from the alternating pair.
		if again := clampOriginForFit(got, tc.mapSize, tc.span, tc.leading); again != got {
			t.Fatalf("%s: second clamp moved the origin from %d to %d", tc.name, got, again)
		}
	}
}

// Every interval the map can actually reach keeps clampAxis's own floor and
// ceiling, so no reachable camera position moves.
func TestClampOriginForFitKeepsTheEstablishedInterval(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		origin, mapSize, span, leading int32
	}{
		{"in range", 1000, 4096, 1792, 128},
		{"below the floor", -5000, 4096, 1792, 128},
		{"above the ceiling", 9000, 4096, 1792, 128},
		{"exactly filled", 0, 1792 + 128, 1792, 128},
		{"native 640x480 on a full map", 500, 4096, 512, 128},
	} {
		want := clampAxis(tc.origin, tc.mapSize, tc.span, tc.leading)
		if got := clampOriginForFit(tc.origin, tc.mapSize, tc.span, tc.leading); got != want {
			t.Fatalf("%s: origin %d, want clampAxis's %d", tc.name, got, want)
		}
	}
}
