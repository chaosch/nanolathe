package main

import (
	"testing"
	"time"
)

// A slow batch is reported by phase, summed by name across its ticks, with
// the time after the last boundary as the tail; the phases account for the
// whole batch (battle_sim_timing.go).
func TestSimPhaseTimerAccountsForTheWholeBatch(t *testing.T) {
	var timer simPhaseTimer
	start := time.Now()
	timer.begin(start)
	for range 2 {
		timer.observe("movement")
		timer.observe("combat")
	}
	end := time.Now().Add(time.Millisecond)
	timer.end(end)
	rec := timer.record(90, 2, end.Sub(start))
	var sum float64
	names := []string{}
	for _, p := range rec.Phases {
		names = append(names, p.Phase)
		sum += p.Millis
	}
	if len(names) != 3 || names[0] != "movement" || names[1] != "combat" || names[2] != simTailPhase {
		t.Fatalf("phases %v", names)
	}
	if d := sum - rec.Millis; d < -0.01 || d > 0.01 {
		t.Fatalf("phases sum to %.3f ms of a %.3f ms batch", sum, rec.Millis)
	}
	var idle simPhaseTimer
	idle.observe("movement")
	if idle.used != 0 {
		t.Fatal("an inactive timer recorded a phase")
	}
}

// A phase that reports its bands is listed by band, not beside them: the
// parent's own bucket becomes "<phase>/other", so the reported phases still
// account for the whole batch (battle_sim_timing.go).
func TestSimPhaseTimerSplitsAPhaseIntoItsBands(t *testing.T) {
	var timer simPhaseTimer
	start := time.Now()
	timer.begin(start)
	timer.observe("phase1-network")
	timer.observe("phase2-units/weapons-cob")
	timer.observe("phase2-units/slot-walk")
	timer.observe("phase2-units")
	end := start.Add(10 * time.Millisecond)
	timer.end(end)
	rec := timer.record(7, 1, 10*time.Millisecond)
	names := []string{}
	var sum float64
	for _, p := range rec.Phases {
		names = append(names, p.Phase)
		sum += p.Millis
	}
	want := []string{"phase1-network", "phase2-units/weapons-cob", "phase2-units/slot-walk", "phase2-units/other", simTailPhase}
	if len(names) != len(want) {
		t.Fatalf("phases %v", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("phases %v, want %v", names, want)
		}
	}
	if d := sum - rec.Millis; d < -0.01 || d > 0.01 {
		t.Fatalf("phases sum to %.3f ms of a %.3f ms batch", sum, rec.Millis)
	}
}
