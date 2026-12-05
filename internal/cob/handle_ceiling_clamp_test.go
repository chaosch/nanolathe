package cob

import "testing"

// A restored script resumes at its saved PC, so the ceiling word captured by
// the writing engine sits on a live stack and is never re-read. The clamp
// replaces only that exact word, and only inside the logical stack window.
func TestClampStaleHandleCeiling(t *testing.T) {
	v := NewVM(&Program{})
	if len(v.Threads) == 0 {
		t.Fatal("NewVM allocated no threads")
	}
	live := &v.Threads[0]
	live.Status = ThreadSleeping
	live.SP = 3
	live.Stack[0] = 30000
	live.Stack[1] = 4242
	live.Stack[2] = 30000
	live.Stack[3] = 30000 // beyond SP: not part of the logical window
	idle := &v.Threads[1]
	idle.Status = ThreadIdle
	idle.Stack[0] = 30000

	if n := v.ClampStaleHandleCeiling(30000, 474); n != 2 {
		t.Fatalf("clamped %d words, want 2", n)
	}
	if live.Stack[0] != 474 || live.Stack[2] != 474 {
		t.Fatalf("live stack %v, want the two ceiling words at 474", live.Stack[:3])
	}
	if live.Stack[1] != 4242 {
		t.Fatalf("unrelated word changed to %d", live.Stack[1])
	}
	if live.Stack[3] != 30000 {
		t.Fatalf("word above SP changed to %d", live.Stack[3])
	}
	if idle.Stack[0] != 30000 {
		t.Fatalf("idle thread stack changed to %d", idle.Stack[0])
	}
	// A ceiling that is not narrower than the stale word is a no-op.
	if n := v.ClampStaleHandleCeiling(474, 474); n != 0 {
		t.Fatalf("equal ceiling clamped %d words", n)
	}
}
