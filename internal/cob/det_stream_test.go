package cob

// Order-independence contract for the derived per-unit stream.
//
// The parallel COB drain hands the same VM set to several workers; the retail
// Park-Miller stream is consumed in instruction order, so the value a unit draws
// depends on how far the other workers got first. These tests pin both halves:
// the shared stream really does follow order (which is why a lock cannot fix
// divergence), and the derived stream does not.

import (
	"sync"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/sim/rng"
)

// oneDrawProgram draws random(0, 999) once and leaves it in static 0.
func oneDrawProgram(t *testing.T) *Program {
	t.Helper()
	prog, err := Load(makeCOBWithStatics(1, []uint32{
		0x10021001, 0, // push low
		0x10021001, 999, // push high
		0x10041000,    // random [04 §4.3]
		0x10023004, 0, // store static 0
		0x10065000, // return
	}, []string{"S"}, []uint32{0}, []string{"base"}))
	if err != nil {
		t.Fatalf("Load one-draw fixture: %v", err)
	}
	return prog
}

func newDrawVM(t *testing.T, prog *Program) *VM {
	t.Helper()
	vm := NewVM(prog)
	if !vm.Start(0, nil) {
		t.Fatal("one-draw script start failed")
	}
	return vm
}

// drainInOrder drains the VMs in the given index order and returns what each
// one stored, indexed by VM.
func drainInOrder(t *testing.T, vms []*VM, order []int) []int32 {
	t.Helper()
	for _, idx := range order {
		vms[idx].Drain(1)
	}
	out := make([]int32, len(vms))
	for i, vm := range vms {
		out[i] = vm.getStatic(0)
	}
	return out
}

// newSharedSet builds VMs on one shared stream, the retail shape.
func newSharedSet(t *testing.T, prog *Program, n int) []*VM {
	t.Helper()
	sim := rng.NewSimulation(12345)
	vms := make([]*VM, n)
	for i := range vms {
		vms[i] = newDrawVM(t, prog)
		vms[i].SetSimulationRNG(&sim)
	}
	return vms
}

// newDerivedSet builds VMs on per-unit derived streams, one handle each.
func newDerivedSet(t *testing.T, prog *Program, n int) []*VM {
	t.Helper()
	vms := make([]*VM, n)
	for i := range vms {
		vms[i] = newDrawVM(t, prog)
		vms[i].SeedUnitStream(12345, uint32(i+1), 900)
	}
	return vms
}

// TestSharedStreamFollowsDrainOrder is the defect in one assertion: the same
// four units, the same tick, two drain orders, two different worlds. No mutex
// can repair this — the lock only stops two workers from interleaving a single
// draw, it does not decide which draw is first.
func TestSharedStreamFollowsDrainOrder(t *testing.T) {
	prog := oneDrawProgram(t)
	forward := drainInOrder(t, newSharedSet(t, prog, 4), []int{0, 1, 2, 3})
	backward := drainInOrder(t, newSharedSet(t, prog, 4), []int{3, 2, 1, 0})
	if equalInt32s(forward, backward) {
		t.Fatalf("shared stream produced %v in both orders; the test cannot detect the defect it guards", forward)
	}
}

// TestDerivedStreamIsOrderIndependent is the property the parallel drain needs:
// any drain order, any worker set, the same values per unit.
func TestDerivedStreamIsOrderIndependent(t *testing.T) {
	prog := oneDrawProgram(t)
	forward := drainInOrder(t, newDerivedSet(t, prog, 8), []int{0, 1, 2, 3, 4, 5, 6, 7})
	backward := drainInOrder(t, newDerivedSet(t, prog, 8), []int{7, 6, 5, 4, 3, 2, 1, 0})
	shuffled := drainInOrder(t, newDerivedSet(t, prog, 8), []int{3, 0, 6, 1, 7, 2, 5, 4})
	if !equalInt32s(forward, backward) || !equalInt32s(forward, shuffled) {
		t.Fatalf("derived stream changed with drain order: forward %v, backward %v, shuffled %v", forward, backward, shuffled)
	}
	if len(forward) != 8 {
		t.Fatalf("got %d results want 8", len(forward))
	}
}

// TestDerivedStreamIsStableUnderConcurrency runs the same set on eight
// goroutines. Under -race this also proves the derived path never touches the
// shared stream, so no lock is needed to keep it correct.
func TestDerivedStreamIsStableUnderConcurrency(t *testing.T) {
	prog := oneDrawProgram(t)
	want := drainInOrder(t, newDerivedSet(t, prog, 64), identityOrder(64))
	for round := 0; round < 8; round++ {
		vms := newDerivedSet(t, prog, 64)
		var wg sync.WaitGroup
		for w := 0; w < 8; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				for i := w; i < len(vms); i += 8 {
					vms[i].Drain(1)
				}
			}(w)
		}
		wg.Wait()
		got := make([]int32, len(vms))
		for i, vm := range vms {
			got[i] = vm.getStatic(0)
		}
		if !equalInt32s(want, got) {
			t.Fatalf("round %d: concurrent drain diverged from the serial order", round)
		}
	}
}

// TestDerivedStreamSeparatesNeighbouringUnits guards the mixer: adjacent
// handles and adjacent ticks must not land on the same sequence, or two units
// standing next to each other would explode in the same direction every time.
func TestDerivedStreamSeparatesNeighbouringUnits(t *testing.T) {
	seen := make(map[uint32]bool, 64)
	for handle := uint32(1); handle <= 8; handle++ {
		for tick := uint32(900); tick < 908; tick++ {
			s := mixStream(12345, handle, tick)
			if seen[s] {
				t.Fatalf("mixStream collided at handle %d tick %d", handle, tick)
			}
			seen[s] = true
		}
	}
}

// TestSharedStreamRestoredByUseSharedStream keeps the parity escape hatch
// honest: a VM that drops the derived stream draws from the shared one again.
func TestSharedStreamRestoredByUseSharedStream(t *testing.T) {
	prog := oneDrawProgram(t)
	vm := newDrawVM(t, prog)
	vm.SeedUnitStream(12345, 7, 900)
	sim := rng.NewSimulation(12345)
	vm.SetSimulationRNG(&sim)
	vm.UseSharedStream()
	vm.Drain(1)
	if got := sim.Draws(); got != 1 {
		t.Fatalf("shared stream consumed %d draws want 1 after UseSharedStream", got)
	}
}

func identityOrder(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

func equalInt32s(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
