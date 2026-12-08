package render

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// overshootTrace answers one question about the retained draw arrays: how much
// of the capacity reuseDrawSlice keeps is stranded. The helper charges a slot's
// capacity to the largest subject that ever landed in it, and there is no
// shrink path, so one high-poly community model can leave every later, smaller
// piece borrowing a buffer sized for its corners. A 3300-unit battle with
// community units retained 1.7GB that way, against 0.2GB in a stock-unit scene.
//
// It is diagnostic only: with the environment unset, every hook returns on a
// package bool and reuseDrawSlice behaves exactly as before.
const overshootEnv = "NANOLATHE_DRAW_OVERSHOOT"

// overshootRatio is the capacity-to-demand factor at which a retained buffer
// counts as stranded. Four means a slot is charged for more than four times the
// elements it needs, which a growing slot reaches after a couple of oversized
// subjects.
const overshootRatioEnv = "NANOLATHE_DRAW_OVERSHOOT_RATIO"

var overshootTrace = os.Getenv(overshootEnv) != ""

var overshootRatio = func() int {
	if raw := os.Getenv(overshootRatioEnv); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 {
			return n
		}
	}
	return 4
}()

// overshootBuckets groups the stranded bytes by element size: the world corners
// of a piece (24 bytes), its shading accumulators (32), the piece and primitive
// records, and the integer row lists. Which bucket dominates decides whether the
// fix belongs in the per-piece world arrays or in the record slices.
const overshootBuckets = 6

var overshootBucketMax = [overshootBuckets]int{16, 24, 32, 48, 128, 1 << 30}

var (
	overshootCalls    atomic.Int64
	overshootStranded atomic.Int64
	overshootBytes    [overshootBuckets]atomic.Int64
	overshootWorst    atomic.Int64
)

// noteOvershoot counts one reuseDrawSlice call. The hot path stays a few atomic
// adds, which is why this can run inside the recording loop for one measured
// run and nowhere else.
func noteOvershoot(capN, n, elem int) {
	overshootCalls.Add(1)
	if n <= 0 || capN <= n {
		return
	}
	ratio := int64(capN / n)
	if ratio < int64(overshootRatio) {
		return
	}
	overshootStranded.Add(1)
	for i, limit := range overshootBucketMax {
		if elem <= limit {
			overshootBytes[i].Add(int64(capN-n) * int64(elem))
			break
		}
	}
	for {
		worst := overshootWorst.Load()
		if ratio <= worst || overshootWorst.CompareAndSwap(worst, ratio) {
			break
		}
	}
}

// ReportOvershoot prints and clears the counters. It is called once per frame
// interval by the client, after the frame's recording, so the line describes the
// frames just recorded.
func ReportOvershoot(frame uint64) {
	if !overshootTrace || frame%64 != 0 {
		return
	}
	calls := overshootCalls.Swap(0)
	stranded := overshootStranded.Swap(0)
	var bytes [overshootBuckets]int64
	for i := range bytes {
		bytes[i] = overshootBytes[i].Swap(0)
	}
	worst := overshootWorst.Swap(0)
	var total int64
	for _, b := range bytes {
		total += b
	}
	label := func(i int) string {
		switch overshootBucketMax[i] {
		case 16:
			return "8B"
		case 24:
			return "24B"
		case 32:
			return "32B"
		case 48:
			return "48B"
		case 128:
			return "128B"
		}
		return "wide"
	}
	var worstBucket int
	for i := range bytes {
		if bytes[i] > bytes[worstBucket] {
			worstBucket = i
		}
	}
	fmt.Fprintf(overshootWriter(), "[overshoot] frame=%d calls=%d stranded=%d waste=%.1fMB worst=%dx top=%s:%.1fMB 8B=%.1f 24B=%.1f 32B=%.1f 48B=%.1f 128B=%.1f wide=%.1f\n",
		frame, calls, stranded, float64(total)/(1<<20), worst,
		label(worstBucket), float64(bytes[worstBucket])/(1<<20),
		float64(bytes[0])/(1<<20), float64(bytes[1])/(1<<20), float64(bytes[2])/(1<<20),
		float64(bytes[3])/(1<<20), float64(bytes[4])/(1<<20), float64(bytes[5])/(1<<20))
}

const overshootFileEnv = "NANOLATHE_DRAW_OVERSHOOT_FILE"

var (
	overshootSinkMu   sync.Mutex
	overshootSinkPath string
	overshootSink     io.Writer = os.Stdout
)

// overshootWriter resolves the report destination. GoLand launches the
// executable directly, so a redirect typed into the program arguments never
// happens; a path here receives the lines.
func overshootWriter() io.Writer {
	path := os.Getenv(overshootFileEnv)
	overshootSinkMu.Lock()
	defer overshootSinkMu.Unlock()
	if path == overshootSinkPath {
		return overshootSink
	}
	overshootSinkPath, overshootSink = path, os.Stdout
	if path == "" {
		return overshootSink
	}
	path = stampTracePath(path, "overshoot")
	if err := ensureTraceDir(path); err != nil {
		fmt.Fprintf(os.Stderr, "overshoot trace: %v; reporting to stdout\n", err)
		return overshootSink
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "overshoot trace: %v; reporting to stdout\n", err)
		return overshootSink
	}
	overshootSink = f
	return overshootSink
}

// stampTracePath gives every run its own file and creates the parent folder,
// so a trace destination never depends on the user pre-building the directory.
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
	return filepath.Join(dir, stem+"-"+ts+filepath.Ext(base))
}

// ensureTraceDir creates the folder holding a stamped destination.
func ensureTraceDir(path string) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		return os.MkdirAll(dir, 0o755)
	}
	return nil
}
