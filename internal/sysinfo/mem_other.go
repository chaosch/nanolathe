//go:build !linux && !windows

package sysinfo

func totalMemoryBytes() int64 { return 0 }
