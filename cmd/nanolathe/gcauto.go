package main

// Automatic GOGC policy. A fixed turner percentage is wrong on both ends of
// the hardware range the engine ships to: 100 on a 16 GB box collects far too
// often on a 3 GB live heap, while 300 on an 8 GB box buys frame time with the
// page file. The controller below picks the percentage from physical memory and
// the live heap instead, and leaves the value alone when the operator pinned it
// with NANOLATHE_GC_PERCENT.

import (
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"time"

	"github.com/nanolathe-gg/nanolathe/internal/sysinfo"
)

const (
	// gcAutoInterval is how often the controller revisits the percentage. The
	// live heap moves by fractions of a gigabyte over tens of seconds, so a
	// five-second cadence is enough and costs one metrics read.
	gcAutoInterval = 5 * time.Second
	// gcAutoHeadroomBytes is the resident budget the collector aims below: the
	// heap target is this share of physical memory.
	gcAutoMemoryShare = 0.55
	// gcAutoMinMultiple and gcAutoMaxMultiple bound the target to the live
	// heap, so a small box still collects and a huge one still bounds growth.
	gcAutoMinMultiple = 2.0
	gcAutoMaxMultiple = 4.0
	// gcAutoMinPercent and gcAutoMaxPercent are the percentages the controller
	// will ever install.
	gcAutoMinPercent = 100
	gcAutoMaxPercent = 400
	// gcAutoStep is the change worth a collector retune; smaller moves would
	// rewrite the target every sample for no gain.
	gcAutoStep = 25
)

var gcAutoOnce sync.Once

// applyAutoHeapTuning starts the controller unless NANOLATHE_GC_PERCENT pinned
// the percentage. It runs before any battle is composed.
func applyAutoHeapTuning(out io.Writer) {
	gcAutoOnce.Do(func() {
		if os.Getenv(gcPercentEnv) != "" {
			return
		}
		total := sysinfo.TotalMemoryBytes()
		if total <= 0 {
			return
		}
		go runGCAutoTuner(out, total)
	})
}

// runGCAutoTuner samples the live heap and installs the percentage that puts the
// next collection at the memory target.
func runGCAutoTuner(out io.Writer, total int64) {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	current := 0 // the runtime default; applyHeapTuning never ran
	for {
		time.Sleep(gcAutoInterval)
		metrics.Read(sample)
		if sample[0].Value.Kind() != metrics.KindUint64 {
			continue
		}
		live := int64(sample[0].Value.Uint64())
		if live <= 0 {
			continue
		}
		percent, changed := autoGCPercent(live, total, current)
		if !changed {
			continue
		}
		debug.SetGCPercent(percent)
		current = percent
		fmt.Fprintf(out, "nanolathe: gc: auto percent=%d live=%.2fGB target=%.2fGB\n",
			percent, float64(live)/(1<<30), float64(gcAutoTarget(live, total))/(1<<30))
	}
}

// gcAutoTarget is the heap size the next collection should wait for.
func gcAutoTarget(live, total int64) int64 {
	target := int64(float64(total) * gcAutoMemoryShare)
	if min := int64(float64(live) * gcAutoMinMultiple); target < min {
		target = min
	}
	if max := int64(float64(live) * gcAutoMaxMultiple); target > max {
		target = max
	}
	return target
}

// autoGCPercent turns a live heap and a memory target into a turner percentage
// and reports whether it differs from the installed one by more than the step.
func autoGCPercent(live, total int64, current int) (int, bool) {
	if live <= 0 || total <= 0 {
		return current, false
	}
	target := gcAutoTarget(live, total)
	percent := int(float64(target)/float64(live)*100) - 100
	if percent < gcAutoMinPercent {
		percent = gcAutoMinPercent
	}
	if percent > gcAutoMaxPercent {
		percent = gcAutoMaxPercent
	}
	diff := percent - current
	if diff < 0 {
		diff = -diff
	}
	if diff < gcAutoStep {
		return current, false
	}
	return percent, true
}
