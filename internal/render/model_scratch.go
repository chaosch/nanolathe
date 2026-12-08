package render

import (
	"os"
	"strconv"
	"sync/atomic"
	"unsafe"

	"github.com/nanolathe-gg/nanolathe/internal/model"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// DrawScratch retains presentation-only arrays for one borrowed UnitDraw.
// Use a different instance for every simultaneously live draw, including children.
type DrawScratch struct {
	draw        UnitDraw
	states      []model.PieceState
	transforms  []model.Transform
	pieces      []PieceDraw
	storage     []pieceScratch
	compose     model.ComposeScratch
	hidden      []bool
	hiddenState []uint8
	hiddenStack []int
	// pending marks the visible pieces a deferred draw has not built yet, and
	// shaded is the shading verdict they are built with (UnitDraw.Materialize).
	pending []bool
	shaded  bool
}

// Capacity reports the bytes this scratch keeps alive, split by the arrays that
// dominate it: the per-piece world corners and the primitive records. Only
// capacity is charged, because a slot shortened by a smaller subject still owns
// the buffers past its length. Diagnostic only; Materialize never calls it.
func (s *DrawScratch) Capacity() (total, world, prims int) {
	for i := range s.storage {
		p := &s.storage[i]
		n := cap(p.world)*int(unsafe.Sizeof([3]numeric.Fixed{})) +
			cap(p.normals)*int(unsafe.Sizeof(vertexNormal{})) +
			cap(p.rows)*8 +
			cap(p.shades)*8 +
			cap(p.prims)*int(unsafe.Sizeof(PrimitiveDraw{}))
		world += cap(p.world) * int(unsafe.Sizeof([3]numeric.Fixed{}))
		prims += cap(p.prims) * int(unsafe.Sizeof(PrimitiveDraw{}))
		total += n
	}
	total += cap(s.pieces)*int(unsafe.Sizeof(PieceDraw{})) +
		cap(s.states)*int(unsafe.Sizeof(model.PieceState{})) +
		cap(s.transforms)*int(unsafe.Sizeof(model.Transform{}))
	return total, world, prims
}

// PieceSlots reports how many pieces this scratch holds storage for, which is
// the subject's authored piece count, not the count it happened to build.
func (s *DrawScratch) PieceSlots() int { return len(s.storage) }

type pieceScratch struct {
	world        [][3]numeric.Fixed
	normals      []vertexNormal
	rows, shades []int
	prims        []PrimitiveDraw
}

// vertexNormal accumulates one vertex's unnormalized face-normal sum and the
// number of faces that contributed to it [03 §2.4.1]. Sum and count share one
// record so the accumulator is a single buffer with a single erase per piece.
// drawSliceTrimRatio and drawSliceTrimBytes bound the capacity a retained
// slice may keep over its current demand. A community high-poly model leaves a
// slot's primitive and world arrays sized for thousands of records; the next
// smaller subject in that slot inherits the whole capacity, and without a
// shrink path the pool settles at the largest subject it ever saw (measured:
// 1.1GB of PrimitiveDraw and 0.45GB of world corners for a 3062-unit save).
//
// The trim is deliberately coarse: only when the retained capacity is four
// times the demand and the excess itself clears a floor does the slice get
// rebuilt at its exact length, so an alternation of nearby sizes never
// reallocates and only the genuine high-poly leftovers pay. The floor counts
// elements as well as bytes: a PrimitiveDraw is 88 bytes, so a 909x slot only
// strands 80KiB, and a byte-only floor left every such slot untouched.
const (
	drawSliceTrimRatio = 4
	drawSliceTrimBytes = 8 << 10
	drawSliceTrimElems = 512
)

var (
	drawTrimCalls atomic.Int64
	drawTrimBytes atomic.Int64
	// drawTrimFrame guards the per-frame rebuild budget against a double begin
	// call, and drawTrimBudget bounds how many bytes one frame may rebuild.
	drawTrimFrame  atomic.Int64
	drawTrimBudget atomic.Int64
)

// init makes the first frame serial refill the budget even when it is zero.
func init() { drawTrimFrame.Store(-1) }

// drawTrimBudgetPerFrame caps the bytes one frame rebuilds, so a camera that
// keeps swapping a large and a small subject through the same slot cannot turn
// trimming into a per-frame allocation every frame. The retained excess drains
// over the following frames instead.
// drawTrimEnv enables the shrink path. It is off by default: the pool slots of
// a high-poly save alternate between a large and a small subject every frame,
// so rebuilding each frame allocated more than it freed (measured: 3.3k trims
// per 64 frames with the per-frame budget saturated, and RSS rose from 10GB to
// 19GB). The shrink answers a retention question, and until the alternation is
// handled without reallocating, it must stay opt-in.
const drawTrimEnv = "NANOLATHE_DRAW_TRIM"

var drawTrimEnabled = os.Getenv(drawTrimEnv) != ""

var drawTrimBudgetPerFrame = func() int64 {
	if raw := os.Getenv(drawTrimBudgetEnv); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
			return v
		}
	}
	return 4 << 20
}()

// drawTrimBudgetEnv overrides the per-frame rebuild budget in bytes.
const drawTrimBudgetEnv = "NANOLATHE_DRAW_TRIM_BUDGET"

// BeginDrawFrame starts the recording of a new frame and refills the rebuild
// budget. Idempotent for the frame serial it is called with.
func BeginDrawFrame(frame uint64) {
	if drawTrimFrame.Swap(int64(frame)) == int64(frame) {
		return
	}
	drawTrimBudget.Store(drawTrimBudgetPerFrame)
}

// TakeDrawTrimStats returns and clears the rebuild counters, which the draw
// report prints so a run shows whether trimming churns or settles.
func TakeDrawTrimStats() (calls, bytes int64) {
	return drawTrimCalls.Swap(0), drawTrimBytes.Swap(0)
}

// trimDrawSlice rebuilds v at exactly n elements when its capacity has drifted
// far above the demand, dropping the excess elements and the inner buffers they
// referenced. It reports whether it replaced the slice.
func trimDrawSlice[T any](v []T, n int) ([]T, bool) {
	if !drawTrimEnabled {
		return nil, false
	}
	if n <= 0 || cap(v) <= n*drawSliceTrimRatio {
		return nil, false
	}
	elem := int(unsafe.Sizeof(*new(T)))
	cost := int64(cap(v)-n) * int64(elem)
	if cost < drawSliceTrimBytes || cap(v)-n < drawSliceTrimElems {
		return nil, false
	}
	if !takeTrimBudget(cost) {
		return nil, false
	}
	trimmed := make([]T, n)
	copy(trimmed, v[:n])
	drawTrimCalls.Add(1)
	drawTrimBytes.Add(cost)
	return trimmed, true
}

type vertexNormal struct {
	sum   [3]float64
	count int
}

// reuseDrawSlice rewinds a retained buffer to exactly n elements, overshooting
// when it has to grow. A slot is reused by whichever subject lands in it, so
// growing to exactly the current need reallocated on every subject one element
// larger than the last; the returned length is still exactly n, so no caller
// can observe the extra capacity.
func reuseDrawSlice[T any](v []T, n int) []T {
	if overshootTrace {
		noteOvershoot(cap(v), n, int(unsafe.Sizeof(*new(T))))
	}
	if cap(v) < n {
		// Retained inner buffers live in these elements, and a slot that a
		// smaller subject shortened still owns the buffers past its length, so
		// the whole capacity moves with the slice, not just the live prefix.
		grown := make([]T, cap(v), n+n/2)
		copy(grown, v[:cap(v)])
		v = grown
	} else if trimmed, ok := trimDrawSlice(v, n); ok {
		return trimmed
	}
	return v[:n]
}

// takeTrimBudget spends cost from the frame's rebuild budget, refusing the
// rebuild when the frame has already spent it.
func takeTrimBudget(cost int64) bool {
	for {
		left := drawTrimBudget.Load()
		if left < cost {
			return false
		}
		if drawTrimBudget.CompareAndSwap(left, left-cost) {
			return true
		}
	}
}
