package session

import (
	"sync"
	"testing"
)

// resetScriptCaches clears the env-cached decisions so a test can drive both
// stream modes in one process.
func resetScriptCaches() {
	scriptStreamOnce = sync.Once{}
	scriptStreamDerived = false
	onlineParallelOnce = sync.Once{}
	onlineParallelAllowed = true
}

// TestParseDrainSetting pins the NANOLATHE_COB_PARALLEL contract: unset takes
// the machine's width, "auto" does the same, an explicit count is pinned but
// never widened past GOMAXPROCS, and pinning retail's one worker is explicit.
func TestParseDrainSetting(t *testing.T) {
	cases := []struct {
		name         string
		raw          string
		limit        int
		want         int
		wantExplicit bool
	}{
		{"unset follows the machine", "", 16, 16, false},
		{"unset two cores", "", 2, 2, false},
		{"unset thirty-two cores", "", 32, 32, false},
		{"zero pins retail", "0", 16, 1, true},
		{"off pins retail", "off", 8, 1, true},
		{"false pins retail", "false", 8, 1, true},
		{"eight on sixteen cores", "8", 16, 8, true},
		{"thirty-two on thirty-two cores", "32", 32, 32, true},
		{"sixteen capped to eight cores", "16", 8, 8, true},
		{"count above machine capped", "64", 12, 12, true},
		{"auto follows machine", "auto", 12, 12, true},
		{"blank falls back to the machine", "  ", 4, 4, false},
		{"unrecognised falls back to the machine", "wide", 4, 4, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, explicit := parseDrainSetting(tc.raw, tc.limit)
			if got != tc.want || explicit != tc.wantExplicit {
				t.Fatalf("parseDrainSetting(%q, %d) = (%d, %v), want (%d, %v)",
					tc.raw, tc.limit, got, explicit, tc.want, tc.wantExplicit)
			}
		})
	}
}

// TestStreamModeDefaultsToDerived pins the determinism policy: unless the
// operator asks for retail's stream, drains draw from the derived per-unit
// stream that makes the worker count irrelevant.
func TestStreamModeDefaultsToDerived(t *testing.T) {
	for _, raw := range []string{"", " ", "per-vm", "derived", "auto"} {
		t.Run("raw="+raw, func(t *testing.T) {
			t.Setenv("NANOLATHE_COB_STREAM", raw)
			resetScriptCaches()
			if !scriptStreamPerVM() {
				t.Fatalf("NANOLATHE_COB_STREAM=%q chose the shared stream, want derived", raw)
			}
		})
	}
	for _, raw := range []string{"shared", "retail", "off", "0"} {
		t.Run("raw="+raw, func(t *testing.T) {
			t.Setenv("NANOLATHE_COB_STREAM", raw)
			resetScriptCaches()
			if scriptStreamPerVM() {
				t.Fatalf("NANOLATHE_COB_STREAM=%q chose the derived stream, want shared", raw)
			}
		})
	}
}

// TestDrainWorkersForFollowsStreamMode is the core contract of the determinism
// rework:
//
//   - derived stream: the width cannot change the result, so a lockstep battle
//     and a playback keep the machine's width;
//   - shared retail stream: any run that must reproduce another run falls back
//     to retail's single worker, because the lock fixes the race but not the
//     draw order;
//   - an explicit count always wins.
func TestDrainWorkersForFollowsStreamMode(t *testing.T) {
	t.Run("derived", func(t *testing.T) {
		t.Setenv("NANOLATHE_COB_STREAM", "per-vm")
		resetScriptCaches()
		cases := []struct {
			name                    string
			setting                 int
			explicit, deterministic bool
			want                    int
		}{
			{"lockstep automatic keeps width", 16, false, true, 16},
			{"lockstep explicit", 8, true, true, 8},
			{"offline automatic", 32, false, false, 32},
			{"offline one", 1, true, false, 1},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := drainWorkersFor(tc.setting, tc.explicit, tc.deterministic); got != tc.want {
					t.Fatalf("drainWorkersFor(%d, %v, %v) = %d, want %d",
						tc.setting, tc.explicit, tc.deterministic, got, tc.want)
				}
			})
		}
	})

	t.Run("shared", func(t *testing.T) {
		t.Setenv("NANOLATHE_COB_STREAM", "shared")
		resetScriptCaches()
		cases := []struct {
			name                    string
			setting                 int
			explicit, deterministic bool
			want                    int
		}{
			{"lockstep automatic is serial", 16, false, true, 1},
			{"lockstep explicit stays parallel", 8, true, true, 8},
			{"lockstep explicit one", 1, true, true, 1},
			{"offline automatic keeps width", 16, false, false, 16},
			{"offline expanded", 32, false, false, 32},
			{"offline serial", 1, true, false, 1},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := drainWorkersFor(tc.setting, tc.explicit, tc.deterministic); got != tc.want {
					t.Fatalf("drainWorkersFor(%d, %v, %v) = %d, want %d",
						tc.setting, tc.explicit, tc.deterministic, got, tc.want)
				}
			})
		}
	})
}

// TestOnlineParallelIsDefaultOn pins the gate: a lockstep battle drains on
// every admitted worker by default, and NANOLATHE_COB_ONLINE_PARALLEL=0 is the
// field fallback that restores one worker.
func TestOnlineParallelIsDefaultOn(t *testing.T) {
	resetScriptCaches()
	if !onlineDrainMayRunParallel() {
		t.Fatal("online parallel drain must default to on")
	}
	t.Setenv("NANOLATHE_COB_ONLINE_PARALLEL", "0")
	resetScriptCaches()
	if onlineDrainMayRunParallel() {
		t.Fatal("NANOLATHE_COB_ONLINE_PARALLEL=0 must restore the single-worker drain")
	}
}

// TestScriptDrainBlockScalesWithWorkers keeps about 32 VMs per worker, so the
// per-block join latency stays amortised on wide machines instead of splitting
// a fixed 256-slot window into ever thinner grains.
func TestScriptDrainBlockScalesWithWorkers(t *testing.T) {
	if got := scriptDrainBlockEnv; got != 0 {
		t.Skip("NANOLATHE_COB_BLOCK is set; the default scaling is not under test")
	}
	cases := []struct{ workers, want int }{
		{1, 256},
		{2, 256},
		{8, 256},
		{16, 512},
		{32, 1024},
		{64, 2048},
		{256, 4096},
	}
	for _, tc := range cases {
		if got := scriptDrainBlock(tc.workers); got != tc.want {
			t.Fatalf("scriptDrainBlock(%d) = %d, want %d", tc.workers, got, tc.want)
		}
	}
}
