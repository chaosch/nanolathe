// Package crashreport writes a panic report to disk before the process dies.
//
// It exists so that a panic raised outside the frame body — on a drain worker,
// on a visibility worker — leaves the same file as one raised inside Update.
// The windowed build has no console, so without this the only artefact of a
// crash is a disappearing window.
//
// The package deliberately depends on the standard library alone: the drain pool
// lives under internal/session, and anything richer would close an import cycle.
package crashreport

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"
)

// FileName is the report's name in the directory beside the executable.
const FileName = "nanolathe-crash.log"

// Path is where the next report is appended. It lands beside the executable —
// the directory the operator already looks in for the binary — and falls back to
// the working directory when that directory is not writable (Program Files, a
// read-only share).
func Path() string {
	if exe, err := os.Executable(); err == nil {
		if dir := filepath.Dir(exe); dir != "" {
			return filepath.Join(dir, FileName)
		}
	}
	return FileName
}

// Write appends one report: when, what was running, the panic value and every
// goroutine's stack. Appending rather than truncating keeps the first crash of a
// session — usually the interesting one — after a later, unrelated one has been
// written.
func Write(where string, value any) {
	report := fmt.Sprintf("=== nanolathe crash %s ===\nwhere: %s\npanic: %v\n\n%s\n",
		time.Now().Format(time.RFC3339Nano), where, value, debug.Stack())
	for _, path := range [2]string{Path(), FileName} {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			continue
		}
		_, _ = f.WriteString(report)
		_ = f.Close()
		fmt.Fprintf(os.Stderr, "nanolathe: crash report written to %s\n", path)
		return
	}
	// Nothing writable: stderr is still better than losing the stack.
	fmt.Fprint(os.Stderr, report)
}

// Guard is the deferred form for a body the process cannot survive. It reports
// the panic and re-raises it unchanged, so a crash stays a crash.
func Guard(where string) {
	if value := recover(); value != nil {
		Write(where, value)
		panic(value)
	}
}
