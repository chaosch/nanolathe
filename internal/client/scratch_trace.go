package client

import (
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// scratchTrace answers one question on a real battle: which callers reach
// borrowPolys while the draw-geometry arena is inactive, and are therefore
// handed a brand-new slot — four fresh slices — on every call. The arena is
// only active for the composition pass, so a caller outside it pays a slot per
// subject per frame, and only a stack sample can name that caller: the arena
// flag carries no history.
//
// It is diagnostic only. With NANOLATHE_SCRATCH_TRACE unset every hook returns
// on a package bool, so the recording path is unchanged; with it set the hooks
// take a stack walk per borrow and print an aggregated table, which is far too
// slow to play with and is meant for one measured run.
var scratchTrace = os.Getenv("NANOLATHE_SCRATCH_TRACE") != ""

// scratchTraceEvery prints one report per this many inactive borrows, so a run
// shows the sites in the order they warm up rather than one line at exit.
const scratchTraceEvery = 4096

// scratchTraceSites bounds the printed table; the long tail is counted but not
// named, because a table longer than a screen hides the answer.
const scratchTraceSites = 8

type scratchSite struct {
	inactive int64
	active   int64
	faces    int64
	corners  int64
}

var (
	scratchMu    sync.Mutex
	scratchSites = map[string]*scratchSite{}
	scratchCount atomic.Int64
)

// notePolyBorrow records one borrowPolys call against the frames that reached
// it. The table keeps the innermost three, because an inlined borrowPolys
// collapses into its caller and the frame that names the pass is the second or
// third one.
func notePolyBorrow(inactive bool, faces, corners int) {
	if !scratchTrace {
		return
	}
	site := scratchCaller(3)
	scratchMu.Lock()
	s := scratchSites[site]
	if s == nil {
		s = &scratchSite{}
		scratchSites[site] = s
	}
	if inactive {
		s.inactive++
		scratchCount.Add(1)
	} else {
		s.active++
	}
	s.faces += int64(faces)
	s.corners += int64(corners)
	due := inactive && scratchCount.Load()%scratchTraceEvery == 0
	if due {
		scratchReport(scratchSites)
	}
	scratchMu.Unlock()
	if due {
		fmt.Fprintf(os.Stdout, "[scratch] inactive poly borrows so far: %d\n", scratchCount.Load())
	}
}

// scratchCaller renders the innermost frames of the stack as "func (file:line)
// <- func (file:line)". Three frames are enough to name the pass: borrowPolys,
// the geometry helper that owns it, and the pass that asked for the geometry.
func scratchCaller(depth int) string {
	pcs := make([]uintptr, depth+2)
	n := runtime.Callers(2, pcs)
	if n == 0 {
		return "?"
	}
	frames := runtime.CallersFrames(pcs[:n])
	var parts []string
	for len(parts) < depth {
		f, more := frames.Next()
		name := f.Function
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		if i := strings.LastIndex(name, "."); i >= 0 {
			name = name[i+1:]
		}
		file := f.File
		if i := strings.LastIndexAny(file, `/\`); i >= 0 {
			file = file[i+1:]
		}
		parts = append(parts, fmt.Sprintf("%s (%s:%d)", name, file, f.Line))
		if !more {
			break
		}
	}
	return strings.Join(parts, " <- ")
}

func scratchReport(sites map[string]*scratchSite) {
	type row struct {
		site string
		s    scratchSite
	}
	rows := make([]row, 0, len(sites))
	for site, s := range sites {
		rows = append(rows, row{site: site, s: *s})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].s.inactive > rows[j].s.inactive })
	if len(rows) > scratchTraceSites {
		rows = rows[:scratchTraceSites]
	}
	for _, r := range rows {
		fmt.Fprintf(os.Stdout, "[scratch]   inactive=%d active=%d faces=%d corners=%d  %s\n",
			r.s.inactive, r.s.active, r.s.faces, r.s.corners, r.site)
	}
}
