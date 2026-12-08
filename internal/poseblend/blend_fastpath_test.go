package poseblend

import (
	"math/rand"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// blendReference is the Blend loop without the equal-endpoint shortcut, kept
// as the oracle for the shortcut: same clamping, same sampling, same write.
func blendReference(h *History, dst, prev, cur []frame.PieceView, tick uint32, fraction16 int64) []frame.PieceView {
	dst = append(dst[:0], cur...)
	if len(prev) != len(cur) {
		return dst
	}
	fraction16 = max(int64(0), min(one-1, fraction16))
	at := (int64(tick)-Delay)*one + fraction16
	for i, p := range cur {
		q := prev[i]
		if p.Hidden || q.Hidden || !continuous(p, q) {
			continue
		}
		pv := vecFromPiece(p)
		qv := vecFromPiece(q)
		tracked := h.valid && h.tick == tick && len(h.pieces) == len(cur) && continuous(h.pieces[i].identity, p)
		for j := range pv {
			isRot := j >= 3
			value := mix(qv[j], pv[j], fraction16, isRot)
			if tracked {
				a := &h.pieces[i].axes[j]
				if a.stepped && a.n > 1 {
					value = a.sample(at, isRot)
				}
			}
			pv[j] = value
		}
		pv.writeToPiece(&dst[i])
	}
	return dst
}

// TestBlendEqualEndpointsMatchTheReference drives a long randomized pose
// sequence, holds included, through both Blend and the unshortcut oracle. Every
// row must agree: a held axis can rewind into an earlier segment, so the
// shortcut has to stand down whenever one is sampling.
func TestBlendEqualEndpointsMatchTheReference(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	short := new(History)
	full := new(History)
	const pieces = 8
	seq := make([][]frame.PieceView, 0, 240)
	cur := make([]frame.PieceView, pieces)
	for i := range cur {
		cur[i] = frame.PieceView{Index: i, Name: "p", Tx: numeric.Fixed(10), Ty: 0, Tz: numeric.Fixed(20), RotX: 3, RotY: 4, RotZ: 5}
	}
	for tick := 0; tick < 240; tick++ {
		if tick%7 == 0 {
			// A three-tick hold on a moving row makes an axis stepped.
			for i := range cur {
				cur[i].Tx += numeric.Fixed(4)
				cur[i].RotZ += 2
			}
		}
		if tick%11 == 0 {
			// Rotation only, to vary which axes change.
			cur[0].RotY += uint16(rng.Intn(3) + 1)
		}
		cur[pieces-1].Hidden = tick%13 == 0
		seq = append(seq, append([]frame.PieceView(nil), cur...))
	}
	var shortDst, fullDst []frame.PieceView
	for tick := 1; tick < len(seq); tick++ {
		prev, now := seq[tick-1], seq[tick]
		fraction := int64(rng.Intn(int(one)))
		short.Record(uint32(tick), prev)
		full.Record(uint32(tick), prev)
		shortDst = short.Blend(shortDst[:0], prev, now, uint32(tick), fraction)
		fullDst = blendReference(full, fullDst[:0], prev, now, uint32(tick), fraction)
		if len(shortDst) != len(fullDst) {
			t.Fatalf("tick %d: %d rows, reference %d", tick, len(shortDst), len(fullDst))
		}
		for i := range shortDst {
			if shortDst[i] != fullDst[i] {
				t.Fatalf("tick %d piece %d: %+v, reference %+v", tick, i, shortDst[i], fullDst[i])
			}
		}
	}
}
