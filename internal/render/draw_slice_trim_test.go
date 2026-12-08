package render

import "testing"

// enableTrim lets the threshold tests exercise the opt-in shrink path.
func enableTrim(t *testing.T) {
	t.Helper()
	drawTrimEnabled = true
	t.Cleanup(func() { drawTrimEnabled = false })
}

// TestTrimDropOversizedCapacity pins the shrink path: a slot borrowed by a
// community high-poly piece and then by a small one must not keep the corners
// and primitives of the large piece for the rest of the run.
func TestTrimDropOversizedCapacity(t *testing.T) {
	enableTrim(t)
	BeginDrawFrame(0)
	TakeDrawTrimStats()
	v := make([][3]int64, 40000)
	for i := range v {
		v[i] = [3]int64{int64(i), 1, 2}
	}
	got := reuseDrawSlice(v, 40)
	if cap(got) != 40 {
		t.Fatalf("trim kept cap %d, want 40", cap(got))
	}
	for i := 0; i < 40; i++ {
		if got[i][0] != int64(i) {
			t.Fatalf("trim lost element %d: %v", i, got[i])
		}
	}
	calls, bytes := TakeDrawTrimStats()
	if calls != 1 {
		t.Fatalf("trim counted %d calls, want 1", calls)
	}
	if want := int64((40000 - 40) * 24); bytes != want {
		t.Fatalf("trim counted %d bytes, want %d", bytes, want)
	}
}

// TestTrimKeepsNearSizedSlot pins the coarse threshold: a slot that only drifts
// a few multiples above demand keeps its slack, because rebuilding it each
// frame would cost more than the capacity it holds.
func TestTrimKeepsNearSizedSlot(t *testing.T) {
	enableTrim(t)
	BeginDrawFrame(1)
	v := make([][3]int64, 400)
	for i := range v {
		v[i] = [3]int64{int64(i), 0, 0}
	}
	got := reuseDrawSlice(v, 100)
	if cap(got) != 400 {
		t.Fatalf("near-sized slot reallocated to cap %d", cap(got))
	}
	if len(got) != 100 {
		t.Fatalf("length %d, want 100", len(got))
	}
}

// TestTrimSkipsSmallExcess pins the byte floor: a small array with a large
// ratio still keeps its capacity, since the rebuild would cost more than the
// bytes it frees.
func TestTrimSkipsSmallExcess(t *testing.T) {
	enableTrim(t)
	BeginDrawFrame(2)
	v := make([]int, 1000)
	got := reuseDrawSlice(v, 10)
	if cap(got) != 1000 {
		t.Fatalf("small excess reallocated to cap %d", cap(got))
	}
}

// TestGrowKeepsExactLength pins the grow path: callers still see exactly n
// elements, whatever capacity the slot keeps.
func TestTrimOffByDefault(t *testing.T) {
	BeginDrawFrame(30)
	v := make([][3]int64, 40000)
	if got := reuseDrawSlice(v, 40); cap(got) != 40000 {
		t.Fatalf("shrink ran while disabled, cap %d", cap(got))
	}
}

func TestGrowKeepsExactLength(t *testing.T) {
	got := reuseDrawSlice([][3]int64{}, 300)
	if len(got) != 300 || cap(got) < 300 {
		t.Fatalf("grew to len=%d cap=%d", len(got), cap(got))
	}
}

// BenchmarkReuseAlternatingSizes measures the worst case for trimming: one slot
// that alternates a small and a large subject every frame, the pattern a moving
// camera over mixed community units can produce.
func BenchmarkReuseAlternatingSizes(b *testing.B) {
	var v []PrimitiveDraw
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			BeginDrawFrame(uint64(i / 2))
			v = reuseDrawSlice(v, 8)
			continue
		}
		v = reuseDrawSlice(v, 4000)
	}
}

// TestTrimBudgetDefersRebuild pins the per-frame ceiling: once a frame has
// spent its budget the next oversized slot keeps its capacity until the next
// frame, so a camera that keeps swapping sizes cannot allocate every frame.
func TestTrimBudgetDefersRebuild(t *testing.T) {
	enableTrim(t)
	BeginDrawFrame(10)
	TakeDrawTrimStats()
	first := make([][3]int64, 120000) // 2.9MB of excess, inside the 4MiB budget
	if got := reuseDrawSlice(first, 40); cap(got) != 40 {
		t.Fatalf("first rebuild kept cap %d", cap(got))
	}
	second := make([][3]int64, 120000)
	if got := reuseDrawSlice(second, 40); cap(got) != 120000 {
		t.Fatalf("second rebuild overran the frame budget, cap %d", cap(got))
	}
	BeginDrawFrame(11)
	if got := reuseDrawSlice(second, 40); cap(got) != 40 {
		t.Fatalf("next frame did not refill the budget, cap %d", cap(got))
	}
}

// TestTrimPrimitiveSlot pins the case the byte floor used to miss: a slot
// sized for a high-poly community piece's primitives and then asked for one
// primitive strands only 80KiB, which is under any comfortable byte floor but
// thousands of elements above the demand.
func TestPrimitiveSlotTrim(t *testing.T) {
	enableTrim(t)
	BeginDrawFrame(20)
	v := make([]PrimitiveDraw, 909)
	got := reuseDrawSlice(v, 1)
	if cap(got) != 1 {
		t.Fatalf("909x primitive slot kept cap %d", cap(got))
	}
}

// TestTrimElemFloor pins the element floor: a slot only a few hundred elements
// over its demand keeps its capacity even when the ratio is high, so tiny
// arrays never rebuild every frame.
func TestTrimElemFloor(t *testing.T) {
	enableTrim(t)
	BeginDrawFrame(21)
	v := make([]PrimitiveDraw, 300)
	got := reuseDrawSlice(v, 2)
	if cap(got) != 300 {
		t.Fatalf("small primitive slot rebuilt to cap %d", cap(got))
	}
}
