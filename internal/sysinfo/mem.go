// Package sysinfo reads host facts the engine cannot get from the runtime.
package sysinfo

// TotalMemoryBytes returns the machine's physical memory, or 0 when the host
// cannot answer. Callers treat 0 as "no opinion" rather than as a small box.
func TotalMemoryBytes() int64 { return totalMemoryBytes() }
