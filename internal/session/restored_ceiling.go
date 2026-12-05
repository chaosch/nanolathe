package session

import (
	"fmt"
	"os"
)

// clampRestoredHandleCeiling converges the handle ceiling that the engine
// which wrote the save captured through script port 70. A restored thread
// resumes at its saved PC, so the script prologue never re-reads the port and
// the stale word keeps driving the cluster scan for as long as the battle
// runs. Only exact matches are replaced, and the ceiling is the highest live
// handle — every handle a restored script must visit is at or below it.
//
// The wide ceiling the writing engine published (ten player slices) is what
// makes the scan expensive: Detect and StackCheck style scripts walk every
// handle up to it on each wake, so a save that captured 30000 keeps paying
// that scan on a battle holding a few hundred units. Converging it to the
// live high-water mark is what removes the cost; the observable script
// behaviour is unchanged because no live handle sits above it.
func clampRestoredHandleCeiling(s *Session, stale int32) int {
	if s == nil || s.Units == nil || stale <= 0 {
		return 0
	}
	ceiling := 0
	for _, u := range s.Units.Iter() {
		if u == nil {
			continue
		}
		if h := int(u.Handle); h > ceiling {
			ceiling = h
		}
	}
	if ceiling <= 0 || int32(ceiling) >= stale {
		return 0
	}
	clamped := 0
	for _, u := range s.Units.Iter() {
		if u == nil {
			continue
		}
		if vm := u.GetScript(); vm != nil {
			clamped += vm.ClampStaleHandleCeiling(stale, int32(ceiling))
		}
	}
	if clamped > 0 && os.Getenv("NL_SIMSTATS") != "" {
		fmt.Printf("[handle-ceiling] stale=%d clamped=%d words ceiling=%d\n", stale, clamped, ceiling)
	}
	return clamped
}

// liveHandleCeiling is the highest live slot, used by tests and by callers
// that need the same bound the restore clamp converges to. It is O(live
// units) and never a per-tick path.
func liveHandleCeiling(s *Session) int32 {
	if s == nil || s.Units == nil {
		return 0
	}
	ceiling := 0
	for _, u := range s.Units.Iter() {
		if u == nil {
			continue
		}
		if h := int(u.Handle); h > ceiling {
			ceiling = h
		}
	}
	return int32(ceiling)
}
