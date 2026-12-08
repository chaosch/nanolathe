package client

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nanolathe-gg/nanolathe/internal/render"
)

// drawTraceEnv turns on the draw scratch report: how many DrawScratch slots the
// recording pool keeps, how much capacity their per-piece arrays hold, and how
// often the pool had to append one. A 3300-unit battle retains about ten times
// as many world-corner arrays as it has pieces in view, and only the pool's own
// counts say whether the slots or one slot's piece storage is what grows.
const drawTraceEnv = "NANOLATHE_DRAW_TRACE"

// drawTraceEvery prints one line per this many frames, so a run shows the pool
// warming up instead of only once at exit.
const drawTraceEvery = 64

// drawTraceFileEnv redirects the report to a file. GoLand launches the
// executable directly, so a shell redirect typed into the program arguments
// never becomes a redirect and the console text does not travel with a trace
// dump; a path here does.
const drawTraceFileEnv = "NANOLATHE_DRAW_TRACE_FILE"

var drawTrace = os.Getenv(drawTraceEnv) != ""

var (
	drawSinkMu   sync.Mutex
	drawSinkPath string
	drawSink     io.Writer = os.Stdout
)

// drawWriter resolves the report destination, caching one writer per path so a
// run opens its file once.
func drawWriter() io.Writer {
	path := os.Getenv(drawTraceFileEnv)
	drawSinkMu.Lock()
	defer drawSinkMu.Unlock()
	if path == drawSinkPath {
		return drawSink
	}
	drawSinkPath, drawSink = path, os.Stdout
	if path == "" {
		return drawSink
	}
	path = stampTracePath(path, "draw")
	if err := ensureTraceDir(path); err != nil {
		fmt.Fprintf(os.Stderr, "draw trace: %v; reporting to stdout\n", err)
		return drawSink
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "draw trace: %v; reporting to stdout\n", err)
		return drawSink
	}
	drawSink = f
	return drawSink
}

// reportDraws prints the draw pool summary for the frame that just ended. It is
// called before the frame's own reset, while the pool still holds that frame's
// slots.
func (s *modelScratch) reportDraws(frame uint64) {
	if !drawTrace || frame%drawTraceEvery != 0 {
		return
	}
	var total, world, prims, pieces, largest int
	for _, d := range s.draws {
		t, w, p := d.Capacity()
		total += t
		world += w
		prims += p
		pieces += d.PieceSlots()
		largest = max(largest, t)
	}
	trims, trimBytes := render.TakeDrawTrimStats()
	raw, budget, arenas, made := PolyPoolReport()
	polySlots, polyBytes := s.polyPoolBytes()
	fmt.Fprintf(drawWriter(), "[draw] frame=%d slots=%d pieces=%d total=%.1fMB world=%.1fMB prims=%.1fMB max=%.1fMB grows=%d borrows=%d trims=%d trimMB=%.1f polyEnv=%q polyBudget=%d polyArenas=%d polyMade=%d polyMain=%d polyMainMB=%.1f\n",
		frame, len(s.draws), pieces, float64(total)/(1<<20), float64(world)/(1<<20),
		float64(prims)/(1<<20), float64(largest)/(1<<20), s.drawGrows, s.drawBorrows,
		trims, float64(trimBytes)/(1<<20),
		raw, budget, arenas, made, polySlots, float64(polyBytes)/(1<<20))
	s.drawGrows, s.drawBorrows = 0, 0
}

// stampTracePath turns a configured destination into a per-run file: the value
// may be a directory form ("./traces/") or a plain file path ("traces/draw.log"),
// and both get the run's timestamp inserted, with any missing parent created.
// A run therefore never needs the caller to mkdir first, and consecutive runs
// never append into the same file.
func stampTracePath(value, prefix string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	ts := time.Now().Format("20060102-150405")
	if fn, err := os.Stat(value); err == nil && fn.IsDir() {
		return filepath.Join(value, prefix+"-"+ts+".log")
	}
	if strings.HasSuffix(value, string(os.PathSeparator)) || strings.HasSuffix(value, "/") {
		return filepath.Join(value, prefix+"-"+ts+".log")
	}
	dir, base := filepath.Split(value)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	name := stem + "-" + ts + filepath.Ext(base)
	return filepath.Join(dir, name)
}

// ensureTraceDir creates the parent of a stamped destination, so a fresh run
// works without the user pre-building the log folder.
func ensureTraceDir(path string) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		return os.MkdirAll(dir, 0o755)
	}
	return nil
}
