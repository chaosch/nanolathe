package ebitenapp

// The crash report. A panic raised inside Update or Draw leaves the process the
// way Go leaves it: the stack goes to stderr and the window closes with it. Run
// from a shortcut or a double click there is no console to read it from, so the
// one thing that would name the fault — the stack — is gone with the window.
// This file writes that stack to a file beside the executable before the panic
// is re-raised, so a crash that lasts a tenth of a second still leaves its
// caller, file and line on disk.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"
)

// crashLogName is the report's file name. It lands beside the executable — the
// directory the operator already looks in for the binary — and falls back to
// the working directory when that directory is not writable (Program Files, a
// read-only share).
const crashLogName = "nanolathe-crash.log"

// crashLogPath is where the next report is appended.
func crashLogPath() string {
	if exe, err := os.Executable(); err == nil {
		if dir := filepath.Dir(exe); dir != "" {
			return filepath.Join(dir, crashLogName)
		}
	}
	return crashLogName
}

// writeCrashLog appends one report: when, what was running, the panic value and
// every goroutine's stack. Appending rather than truncating keeps the first
// crash of a session — usually the interesting one — after a later, unrelated
// one has been written.
func writeCrashLog(where string, value any) {
	entries := [2]string{crashLogPath(), crashLogName}
	report := fmt.Sprintf("=== nanolathe crash %s ===\nwhere: %s\npanic: %v\n\n%s\n",
		time.Now().Format(time.RFC3339), where, value, debug.Stack())
	for _, path := range entries {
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

// guardCrash is the defer that turns a panic into a report. It runs as the
// outermost defer of the frame body, writes the stack and re-raises, so the
// behaviour of the process is unchanged: a crash is still a crash, it just
// leaves a trace.
func guardCrash(where string) {
	if value := recover(); value != nil {
		writeCrashLog(where, value)
		panic(value)
	}
}