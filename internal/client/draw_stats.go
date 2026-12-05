package client

// Temporary draw-side instrumentation, enabled by NL_DRAWSTATS=1.
//
// It answers one question with numbers instead of guesses: of the time a
// recorded frame spends, how much is CPU recording (the whole command list,
// not only the unit stages) and how much geometry that frame asked for.
// When the interval between frames is far larger than the recorded CPU time,
// the frame is waiting on the executor (fill/raster), not on this goroutine.
//
// It also reports how many units exist at all, how many fall inside the
// frame's row window, and how many are actually on screen, so a number in a
// log can never again be mistaken for "units on the field".
//
// Nothing here changes a draw decision: every counter is read after the
// decision it counts has been made, and the whole file compiles to no-ops
// when the variable is off.

import (
	"fmt"
	"os"
	"time"
)

// drawStatsEnabled is read once: the switch is an environment variable so a
// plain `go build` produces the same binary and the run configuration decides.
var drawStatsEnabled = os.Getenv("NL_DRAWSTATS") != ""

// drawStatsSample is one frame's accumulation. The draw pass runs on one
// goroutine, so no synchronization is needed; the parallel stage-one workers
// never touch these counters.
type drawStatsSample struct {
	record, stage1, passA, passB time.Duration

	bucketed     int64 // drawables (units and features) in the frame's bucket order
	totalUnits   int64 // units the committed frame published, both sides
	windowUnits  int64 // units inside the frame's world-Z row window
	presented    int64 // units that reached presentUnit
	culledMargin int64 // dropped by the fixed margin box in the unit loops
	culledOff    int64 // dropped by the model-reach cull / carried / occupant
	modeled      int64 // units whose model geometry this frame recorded
	strategic    int64 // units skipped because the view is strategic
	pieces       int64 // script pieces carried by the modeled units
	maxPieces    int64 // the heaviest single modeled unit
}

// drawStatsTotals is one reporting window.
type drawStatsTotals struct {
	sample    drawStatsSample
	recordMax time.Duration
	frames    int64
	intervals int64
	intervalN int64 // summed inter-frame nanoseconds
}

var drawStatsCur drawStatsSample
var drawStatsAcc drawStatsTotals
var drawStatsWindowStart = time.Now()
var drawStatsLastFrame time.Time

func drawStatsBeginFrame() {
	drawStatsCur = drawStatsSample{}
}

// drawStatsEndFrame folds one finished frame into the window and prints it when
// a full second has passed. It is the last thing a recorded frame does.
func drawStatsEndFrame(record time.Duration) {
	drawStatsCur.record = record
	acc := &drawStatsAcc
	acc.sample.totalUnits += drawStatsCur.totalUnits
	acc.sample.windowUnits += drawStatsCur.windowUnits
	acc.sample.presented += drawStatsCur.presented
	acc.sample.bucketed += drawStatsCur.bucketed
	acc.sample.culledMargin += drawStatsCur.culledMargin
	acc.sample.culledOff += drawStatsCur.culledOff
	acc.sample.modeled += drawStatsCur.modeled
	acc.sample.strategic += drawStatsCur.strategic
	acc.sample.pieces += drawStatsCur.pieces
	if drawStatsCur.maxPieces > acc.sample.maxPieces {
		acc.sample.maxPieces = drawStatsCur.maxPieces
	}
	acc.sample.record += drawStatsCur.record
	acc.sample.stage1 += drawStatsCur.stage1
	acc.sample.passA += drawStatsCur.passA
	acc.sample.passB += drawStatsCur.passB
	if record > acc.recordMax {
		acc.recordMax = record
	}
	acc.frames++
	now := time.Now()
	if !drawStatsLastFrame.IsZero() {
		acc.intervalN += int64(now.Sub(drawStatsLastFrame))
		acc.intervals++
	}
	drawStatsLastFrame = now
	if now.Sub(drawStatsWindowStart) < time.Second {
		return
	}
	drawStatsReport(now)
	drawStatsAcc = drawStatsTotals{}
	drawStatsWindowStart = now
}

// drawStatsReport prints one window. Times are per-frame averages; the
// interval is the wall gap between two finished frames, so interval minus
// record is the executor's share.
func drawStatsReport(now time.Time) {
	acc := &drawStatsAcc
	if acc.frames == 0 {
		return
	}
	frames := float64(acc.frames)
	avg := func(d time.Duration) float64 { return float64(d) / frames / 1e6 }
	avgInterval := 0.0
	if acc.intervals != 0 {
		avgInterval = float64(acc.intervalN) / float64(acc.intervals) / 1e6
	}
	avgFPS := 0.0
	if avgInterval > 0 {
		avgFPS = 1000 / avgInterval
	}
	piecesPerUnit := 0.0
	if acc.sample.modeled > 0 {
		piecesPerUnit = float64(acc.sample.pieces) / float64(acc.sample.modeled)
	}
	// onScreen is every unit that reached a present minus the ones the model
	// cull then dropped: the units whose models or markers the executor sees.
	onScreen := float64(acc.sample.presented-acc.sample.culledOff) / frames
	fmt.Printf("[drawstats] window=%.2fs frames=%d fps=%.1f interval=%.1fms | record avg=%.2fms max=%.2fms (stage1=%.2f passA=%.2f passB=%.2f) executor=%.1fms | units total=%.0f window=%.0f onscreen=%.0f modeled=%.0f strategic=%.0f | culls margin=%.0f reach=%.0f | buckets=%.1f pieces/frame=%.0f pieces/unit=%.1f max-pieces=%d\n",
		now.Sub(drawStatsWindowStart).Seconds(), acc.frames, avgFPS, avgInterval,
		avg(acc.sample.record), float64(acc.recordMax)/1e6,
		avg(acc.sample.stage1), avg(acc.sample.passA), avg(acc.sample.passB),
		avgInterval-avg(acc.sample.record),
		float64(acc.sample.totalUnits)/frames, float64(acc.sample.windowUnits)/frames,
		onScreen, float64(acc.sample.modeled)/frames, float64(acc.sample.strategic)/frames,
		float64(acc.sample.culledMargin)/frames, float64(acc.sample.culledOff)/frames,
		float64(acc.sample.bucketed)/frames,
		float64(acc.sample.pieces)/frames, piecesPerUnit, acc.sample.maxPieces)
}
