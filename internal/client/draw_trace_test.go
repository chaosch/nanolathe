package client

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDrawTraceFileSinkWritesReport pins the diagnostic's delivery: GoLand
// launches the executable directly, so a redirect typed into the program
// arguments never happens, and the report only reaches the console, which no
// trace dump carries. A path in NANOLATHE_DRAW_TRACE_FILE must receive the line,
// and it must name the pool the run actually kept.
func TestDrawTraceFileSinkWritesReport(t *testing.T) {
	// The destination folder does not exist yet: the sink creates it and stamps
	// the file per run, so consecutive runs never append into one log.
	dir := t.TempDir() + "/traces"
	path := dir + "/draw.log"
	t.Setenv(drawTraceFileEnv, path)
	t.Setenv("NANOLATHE_DRAW_TRACE", "1")
	if !drawTrace {
		t.Skip("NANOLATHE_DRAW_TRACE was unset when the package loaded")
	}

	c := &Client{}
	c.modelScratch.active = true
	for i := 0; i < 3; i++ {
		c.borrowDrawScratch()
	}
	c.modelScratch.reportDraws(0)

	matches, err := filepath.Glob(dir + "/draw-*.log")
	if err != nil || len(matches) != 1 {
		t.Fatalf("stamped report file was not created: %v %v", matches, err)
	}
	f, err := os.Open(matches[0])
	if err != nil {
		t.Fatalf("report file was not created: %v", err)
	}
	defer f.Close()
	body, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	line := string(body)
	for _, want := range []string{"[draw] frame=0", "slots=3", "borrows=3", "grows=3"} {
		if !strings.Contains(line, want) {
			t.Fatalf("report %q lacks %q", line, want)
		}
	}
}

// TestDrawBorrowCountsGrowsOnlyOnAppend keeps the two counters distinct: grows
// counts the appends that make the pool larger, borrows counts every hand-out,
// so a run can tell a pool that is still warming from one that has settled.
func TestDrawBorrowCountsGrowsOnlyOnAppend(t *testing.T) {
	c := &Client{}
	c.modelScratch.active = true
	for i := 0; i < 5; i++ {
		c.borrowDrawScratch()
	}
	if got := c.modelScratch.drawGrows; got != 5 {
		t.Fatalf("grows %d, want 5", got)
	}
	if got := c.modelScratch.drawBorrows; got != 5 {
		t.Fatalf("borrows %d, want 5", got)
	}
	// The pool does not move between frames; only polyNext resets.
	c.modelScratch.reset()
	for i := 0; i < 5; i++ {
		c.borrowDrawScratch()
	}
	if got := c.modelScratch.drawGrows; got != 5 {
		t.Fatalf("grows %d after a reset with the same depth, want the earlier 5 only", got)
	}
	if got := c.modelScratch.drawBorrows; got != 10 {
		t.Fatalf("borrows %d after a reset, want 10", got)
	}
}
