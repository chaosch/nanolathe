package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TestTransportLoopWordsRoundTrip locks the record layout the session folds a
// gesture into: two rectangles as vertex plus size, read back unchanged.
func TestTransportLoopWordsRoundTrip(t *testing.T) {
	words := PackTransportLoopWords(
		numeric.Fixed(10<<16), numeric.Fixed(20<<16), numeric.Fixed(5<<16), numeric.Fixed(6<<16),
		numeric.Fixed(100<<16), numeric.Fixed(200<<16), numeric.Fixed(7<<16), numeric.Fixed(8<<16),
		nil,
	)
	n := &Node{RetailSubtypeWords32: words}
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("rects did not decode")
	}
	if pickup.X != numeric.Fixed(10<<16) || pickup.Z != numeric.Fixed(20<<16) || pickup.W != numeric.Fixed(5<<16) || pickup.H != numeric.Fixed(6<<16) {
		t.Fatalf("pickup %+v", pickup)
	}
	if drop.X != numeric.Fixed(100<<16) || drop.Z != numeric.Fixed(200<<16) || drop.W != numeric.Fixed(7<<16) || drop.H != numeric.Fixed(8<<16) {
		t.Fatalf("drop %+v", drop)
	}
}

// TestTransportLoopRectInside keeps the pickup test on the rectangle's own
// half-open edges, so a unit standing exactly on the far corner is inside.
func TestTransportLoopRectInside(t *testing.T) {
	r := transportLoopRect{X: numeric.Fixed(0), Z: numeric.Fixed(0), W: numeric.Fixed(4 << 16), H: numeric.Fixed(4 << 16)}
	if !r.inside(numeric.Fixed(4<<16), numeric.Fixed(4<<16)) {
		t.Fatal("far corner is outside")
	}
	if r.inside(numeric.Fixed(4<<16)+1, numeric.Fixed(0)) {
		t.Fatal("a point past the far edge is inside")
	}
}
