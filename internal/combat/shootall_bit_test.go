package combat

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/sim/rng"
)

// The `+ShootAll` wiring, end to end on the acquisition side: the typed command
// reaches combat.Service.ToggleShootAll (session.applyHumanCommand), and
// slotAcquisition copies that battle-local bit into Acquisition.ShootAll, which
// is check 2's third disjunct [06 §3.2 "The option bit of check 2"].
//
// The stock consequence: with the bit clear a human player's units ignore an
// enemy candidate whose definition omits `shootme` (the non-combat buildings);
// with it set they acquire it; a second line restores the restriction.
func TestShootAllToggleFeedsSlotAcquisition(t *testing.T) {
	s, w, terrain, shooter, _, _ := modernCombatFixture(t)
	random := rng.NewSimulation(7)
	acquire := func() Acquisition {
		return slotAcquisition(s, shooter, shooter.SlotAt(0), 0, w, nil, terrain, &random, nil, 0, -1)
	}
	candidate := unmarkedCandidate()

	// A fresh service starts clear, which is retail's zero-filled word.
	if acq := acquire(); acq.ShootAll {
		t.Fatal("a fresh battle reported the +ShootAll bit set [06 §3.2]")
	}
	if _, ok := AcquireTarget([]Candidate{candidate}, acquire()); ok {
		t.Fatal("an unmarked candidate was acquired with the bit clear [04 R-SPEC-01 §5]")
	}

	if !s.ToggleShootAll() {
		t.Fatal("the first +ShootAll line did not set the bit")
	}
	acq := acquire()
	if !acq.ShootAll {
		t.Fatal("slotAcquisition did not carry the set bit [06 §3.2]")
	}
	if _, ok := AcquireTarget([]Candidate{candidate}, acq); !ok {
		t.Fatal("the set bit did not admit the unmarked candidate [06 §3.2]")
	}

	if s.ToggleShootAll() {
		t.Fatal("the second +ShootAll line did not clear the bit")
	}
	if _, ok := AcquireTarget([]Candidate{candidate}, acquire()); ok {
		t.Fatal("the cleared bit did not restore the stock restriction")
	}
}
