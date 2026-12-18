package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TestStripProducersLeaveTheAuthoritativeCRTAlone pins DET-01 for the strip
// producers: whatever order the drain hands them to the phase-11 table, the
// authoritative stream keeps its position.
//
// The divergence this covers: strip producers run inside vm.Drain, so the
// order they reach s.strips is the drain workers' arrival order. Their draws
// used to come from the authoritative stream, and the strip-6 emitter's draw
// count is value-dependent — nanoLifetimeTicks can truncate a particle's life
// to zero, the emitter is then retired before its second spawn, and those
// thirty draws are never spent [R-STRIP-01 §3]. The authoritative stream times
// the wind jitter, the meteor scheduler and the victory timer, so that made the
// simulation a function of the worker width [01 §7.5][I4].
func TestStripProducersLeaveTheAuthoritativeCRTAlone(t *testing.T) {
	nanoProducer := func(s *Session, id int64) {
		srcMin := [3]numeric.Fixed{numeric.Fixed(64 * id), 0, 0}
		srcMax := [3]numeric.Fixed{numeric.Fixed(64*id + 96), numeric.Fixed(48), 0}
		dst := [3]numeric.Fixed{numeric.Fixed(64*id + 300), 0, 0}
		if s.appendStripNanoEmitterBoxes(srcMin, srcMax, dst, dst) == nil {
			t.Fatalf("producer %d admitted nothing at tick %d", id, s.Clock.GlobalTick)
		}
	}

	// Each arm starts from the same seeded pair and emits the same three
	// emitters in a different order, which is what two worker widths do.
	run := func(order []int64) (authoritative uint32, authoritativeDraws uint64, presentation uint64) {
		s, presentationStream := newStripTestSession(5, 5)
		s.SetEffectEntryFrameCount(func(bank, entry string) (int, bool) { return 12, true })
		s.Clock.GlobalTick = 640
		authoritative = s.CrtRNG().State
		authoritativeDraws = s.CrtRNG().Draws()
		for _, id := range order {
			nanoProducer(s, id)
		}
		return s.CrtRNG().State, s.CrtRNG().Draws(), presentationStream.Draws()
	}

	stateA, drawsA, presA := run([]int64{0, 1, 2})
	stateB, drawsB, presB := run([]int64{2, 0, 1})
	if stateA != drawsToState(t, 5) || drawsA != 0 {
		t.Fatalf("authoritative stream moved: state=%#x draws=%d, want the seeded state untouched", stateA, drawsA)
	}
	if stateB != stateA || drawsB != drawsA {
		t.Fatalf("order changed the authoritative stream: %#x/%d vs %#x/%d", stateB, drawsB, stateA, drawsA)
	}
	if presA == 0 || presB == 0 {
		t.Fatalf("presentation stream spent no draws: %d and %d — the producers must still draw", presA, presB)
	}
	if presA != presB {
		t.Fatalf("same order-independent emission spent %d and %d presentation draws", presA, presB)
	}
}

// drawsToState is the seeded CRT state the arms above must still be sitting on
// after three emitters: seeding calls no draw, so it is the seed itself.
func drawsToState(t *testing.T, seed uint32) uint32 {
	t.Helper()
	s, _ := newStripTestSession(seed, seed)
	return s.CrtRNG().State
}
