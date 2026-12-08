package render

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOvershootCountsOnlyStrandedSlots pins the counting rule: a slot counts
// only when its capacity exceeds four times the elements demanded, the wasted
// elements are charged to the bucket of the element size, and the worst ratio
// survives until the report.
func TestOvershootCountsOnlyStrandedSlots(t *testing.T) {
	if !overshootTrace {
		t.Skip("NANOLATHE_DRAW_OVERSHOOT was unset when the package loaded")
	}
	resetOvershoot()
	// 12 demanded of 100 retained, 24-byte elements: stranded, 88 wasted.
	noteOvershoot(100, 12, 24)
	// 20 demanded of 40 retained: ratio 2, below the four-times threshold.
	noteOvershoot(40, 20, 24)
	// 2 demanded of 40 retained, 32-byte elements: stranded, 38 wasted.
	noteOvershoot(40, 2, 32)
	// An unbounded demand never counts; the helper grows instead.
	noteOvershoot(0, 5, 24)

	if got := overshootCalls.Load(); got != 4 {
		t.Fatalf("calls %d, want 4", got)
	}
	if got := overshootStranded.Load(); got != 2 {
		t.Fatalf("stranded %d, want 2", got)
	}
	if got := overshootBytes[1].Load(); got != 88*24 {
		t.Fatalf("24B bucket %d, want %d", got, 88*24)
	}
	if got := overshootBytes[2].Load(); got != 38*32 {
		t.Fatalf("32B bucket %d, want %d", got, 38*32)
	}
	if got := overshootWorst.Load(); got != 20 {
		t.Fatalf("worst %d, want 20", got)
	}
}

// TestOvershootReportWritesFile pins the delivery: the line names the worst
// element bucket, and a path in NANOLATHE_DRAW_OVERSHOOT_FILE receives it
// because GoLand launches the executable without a shell.
func TestOvershootReportWritesFile(t *testing.T) {
	if !overshootTrace {
		t.Skip("NANOLATHE_DRAW_OVERSHOOT was unset when the package loaded")
	}
	// A destination that does not exist yet: the sink has to create every parent
	// folder itself and give the run its own timestamped file.
	dir := filepath.Join(t.TempDir(), "traces", "wave")
	path := filepath.Join(dir, "overshoot.log")
	t.Setenv(overshootFileEnv, path)
	resetOvershoot()
	noteOvershoot(100, 10, 24)
	ReportOvershoot(0)

	matches, err := filepath.Glob(filepath.Join(dir, "overshoot-*.log"))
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
	for _, want := range []string{"[overshoot] frame=0", "calls=1", "stranded=1", "24B="} {
		if !strings.Contains(line, want) {
			t.Fatalf("report %q lacks %q", line, want)
		}
	}
}

// resetOvershoot clears the counters between tests, which share the package
// state the recording loop accumulates into.
func resetOvershoot() {
	overshootCalls.Store(0)
	overshootStranded.Store(0)
	overshootWorst.Store(0)
	for i := range overshootBytes {
		overshootBytes[i].Store(0)
	}
}

// TestStampTracePath pins the per-run naming: a directory form, a plain file
// path, and a value with stray spaces all resolve to a stamped file under a
// folder the caller never had to build.
func TestStampTracePath(t *testing.T) {
	root := t.TempDir()
	fromDir := stampTracePath(filepath.Join(root, "a")+string(os.PathSeparator), "overshoot")
	if !strings.HasPrefix(filepath.Base(fromDir), "overshoot-") || !strings.HasSuffix(fromDir, ".log") {
		t.Fatalf("directory form produced %q", fromDir)
	}
	fromFile := stampTracePath("  "+filepath.Join(root, "b", "run.log")+"  ", "overshoot")
	if filepath.Dir(fromFile) != filepath.Join(root, "b") {
		t.Fatalf("file form produced %q", fromFile)
	}
	if base := filepath.Base(fromFile); !strings.HasPrefix(base, "run-") || !strings.HasSuffix(base, ".log") {
		t.Fatalf("file form base %q", base)
	}
	if err := ensureTraceDir(fromFile); err != nil {
		t.Fatalf("ensure dir: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(root, "b")); err != nil || !fi.IsDir() {
		t.Fatalf("parent not created: %v", err)
	}
}
