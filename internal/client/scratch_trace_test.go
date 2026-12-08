package client

import (
	"strings"
	"testing"
)

// TestPolyBorrowTraceSeparatesArenaStates pins the diagnostic hook: an
// out-of-pass borrow must be counted as inactive and attributed to a caller
// frame, while an in-pass borrow is counted as active against the same table.
// The counters are the whole value of the trace, because the profile can show
// the allocation but never which pass asked for it.
func TestPolyBorrowTraceSeparatesArenaStates(t *testing.T) {
	was := scratchTrace
	scratchTrace = true
	defer func() { scratchTrace = was }()

	scratchMu.Lock()
	scratchSites = map[string]*scratchSite{}
	scratchMu.Unlock()
	scratchCount.Store(0)

	c := &Client{}
	c.borrowPolys(2, 4)
	c.borrowPolys(1, 2)

	scratchMu.Lock()
	total := scratchSite{}
	for site, s := range scratchSites {
		if !strings.Contains(site, "TestPolyBorrowTraceSeparatesArenaStates") {
			t.Fatalf("site %q does not name the calling test", site)
		}
		total.inactive += s.inactive
		total.faces += s.faces
	}
	if total.inactive != 2 || total.faces != 3 {
		t.Fatalf("inactive borrows %d, faces %d, want 2 and 3", total.inactive, total.faces)
	}
	if got := scratchCount.Load(); got != 2 {
		t.Fatalf("trace counted %d inactive borrows, want 2", got)
	}

	scratchMu.Unlock()

	// The composition pass sets the flag; its borrows then reuse a slot and
	// must not be reported as inactive.
	c.modelScratch.active = true
	c.borrowPolys(3, 5)
	scratchMu.Lock()
	defer scratchMu.Unlock()
	active := int64(0)
	for _, s := range scratchSites {
		active += s.active
	}
	if active != 1 {
		t.Fatalf("active borrows %d, want 1", active)
	}
}
