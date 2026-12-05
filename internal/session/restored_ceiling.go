package session

import "github.com/nanolathe-gg/nanolathe/internal/pool"

// clampRestoredHandleCeiling converges the stale handle ceiling that the
// engine which wrote a save captured through script port 70. Restored threads
// resume at their saved PC, so the script prologue never re-reads the port and
// the stale word keeps driving the cluster scan. Only exact matches change.
func clampRestoredHandleCeiling(s *Session, stale int32) int {
	if s == nil || s.Units == nil || stale <= 0 {
		return 0
	}
	ceiling := scriptHandleCeiling(s)
	if ceiling <= 0 || stale <= ceiling {
		return 0
	}
	clamped := 0
	for h := 1; h <= s.Units.TotalRecords(); h++ {
		u := s.Units.Unit(pool.Handle(h))
		if u == nil {
			continue
		}
		if vm := u.GetScript(); vm != nil {
			clamped += vm.ClampStaleHandleCeiling(stale, ceiling)
		}
	}
	return clamped
}
