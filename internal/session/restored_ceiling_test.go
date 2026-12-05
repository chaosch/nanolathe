package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

func newCeilingWorld(t *testing.T) (*units.World, *content.UnitDef) {
	t.Helper()
	def := &content.UnitDef{UnitName: "ceiling-unit", BMCode: 1, MaxDamage: 100}
	def.CanonicalKey = "ceiling-unit"
	cat := &content.Catalog{Units: map[string]*content.UnitDef{"ceiling-unit": def}}
	return newSessionFixtureWorld(3, cat), def
}

// Port 70 publishes the highest allocated handle, not the configured pool
// width: scripts only scan up to it, so the empty tail beyond the battle costs
// O(10*limit) reads per scan for nothing. With no live unit it falls back to
// the retail pool width.
func TestScriptPort70PublishesAllocatedCeiling(t *testing.T) {
	w, def := newCeilingWorld(t)
	s := &Session{Units: w, Skirmish: SkirmishConfig{UnitLimit: 3}}
	if got := scriptHandleCeiling(s); got != 30 {
		t.Fatalf("empty battle ceiling %d, want the pool width 30", got)
	}
	h, err := w.Create(def, 0, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := scriptHandleCeiling(s), int32(h); got != want {
		t.Fatalf("ceiling with one unit %d, want %d", got, want)
	}
	// A second unit raises it; freeing the top one keeps it, because a later
	// allocation may reuse that slot.
	h2, err := w.Create(def, 0, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := scriptHandleCeiling(s), int32(h2); got != want {
		t.Fatalf("ceiling with two units %d, want %d", got, want)
	}
}

// The restore clamp converges on the highest live handle, and a battle that
// holds fewer slots than the writing engine's pool width clamps nothing but
// the stale word.
func TestRestoreClampUsesLiveCeiling(t *testing.T) {
	w, def := newCeilingWorld(t)
	s := &Session{Units: w, Skirmish: SkirmishConfig{UnitLimit: 3}}
	h, err := w.Create(def, 0, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := liveHandleCeiling(s), int32(h); got != want {
		t.Fatalf("live ceiling %d, want %d", got, want)
	}
	// No unit carries a bound script here, so there is nothing to rewrite.
	if got := clampRestoredHandleCeiling(s, 30); got != 0 {
		t.Fatalf("clamped %d words without any script", got)
	}
	// A stale word that is already the live ceiling is left alone.
	if got := clampRestoredHandleCeiling(s, int32(h)); got != 0 {
		t.Fatalf("equal stale word clamped %d words", got)
	}
}
