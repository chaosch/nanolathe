package ebitenapp

// The crash report, bound to the frame body. A panic raised inside Update or
// Draw leaves the process the way Go leaves it: the stack goes to stderr and the
// window closes with it. Run from a shortcut or a double click there is no
// console to read it from, so the one thing that would name the fault — the
// stack — is gone with the window.
//
// The format and the on-disk location live in internal/platform/crashreport so
// that a worker outside this package writes the same report.

import "github.com/nanolathe-gg/nanolathe/internal/platform/crashreport"

// crashLogName is the report's file name, kept here because the startup message
// names it.
const crashLogName = crashreport.FileName

// writeCrashLog appends one report beside the executable.
func writeCrashLog(where string, value any) {
	crashreport.Write(where, value)
}

// guardCrash is the defer that turns a panic into a report. It runs as the
// outermost defer of the frame body, writes the stack and re-raises, so the
// behaviour of the process is unchanged: a crash is still a crash, it just
// leaves a trace.
func guardCrash(where string) {
	crashreport.Guard(where)
}
