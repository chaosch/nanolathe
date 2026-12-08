package poseblend

import (
	"math/rand"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TestHeldCacheMatchesAxisWalk pins the cached answer Blend now reads: after
// every record the cached flag must equal a fresh six-axis walk, including the
// transitions where a hold starts, a hold ages out past Delay and membership
// restarts the piece.
func TestHeldCacheMatchesAxisWalk(t *testing.T) {
	rng := rand.New(rand.NewSource(23))
	h := new(History)
	pose := make([]frame.PieceView, 6)
	for i := range pose {
		pose[i] = frame.PieceView{Index: i, Name: "p"}
	}
	for tick := uint32(0); tick < 400; tick++ {
		for i := range pose {
			p := &pose[i]
			switch rng.Intn(4) {
			case 0:
				// Hold the translation so the axis becomes stepped.
				p.Tx += numeric.Fixed(rng.Intn(2))
			case 1:
				p.Ty += numeric.Fixed(rng.Intn(9))
			case 2:
				p.RotY += uint16(rng.Intn(5))
			case 3:
				p.Tz -= numeric.Fixed(rng.Intn(3))
			}
		}
		h.Record(tick, pose)
		for i := range h.pieces {
			want := false
			for j := range h.pieces[i].axes {
				if a := &h.pieces[i].axes[j]; a.stepped && a.n > 1 {
					want = true
				}
			}
			if h.pieces[i].held != want || h.holdsAt(i) != want {
				t.Fatalf("tick %d piece %d: held %v, holdsAt %v, axes say %v",
					tick, i, h.pieces[i].held, h.holdsAt(i), want)
			}
		}
	}
}
