package poseblend

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// BenchmarkBlendTwelveHundredRows is the drawn-scene shape the profile blamed:
// many rows per tick, most with identical endpoints, a fraction of them held so
// the keep-test cannot stand down for every row.
func BenchmarkBlendTwelveHundredRows(b *testing.B) {
	const rows = 1200
	h := new(History)
	prev := make([]frame.PieceView, rows)
	cur := make([]frame.PieceView, rows)
	for i := range cur {
		prev[i] = frame.PieceView{Index: i, Name: "p", Tx: numeric.Fixed(i), RotY: uint16(i)}
		cur[i] = prev[i]
	}
	// Four hundred held rows: three equal ticks then a step, so their axes are
	// stepped with more than one key and every row must be sampled.
	pose := make([]frame.PieceView, rows)
	copy(pose, cur)
	for tick := uint32(0); tick < 8; tick++ {
		h.Record(tick, pose)
		if tick == 5 {
			for i := 0; i < rows; i += 3 {
				pose[i].Tx += numeric.Fixed(1)
			}
		}
	}
	h.Record(8, pose)
	dst := make([]frame.PieceView, rows)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.Blend(dst, prev, cur, 8, 9830)
	}
}
