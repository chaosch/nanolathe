package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/input"
)

// The ghost has to sit under the pointer at every zoom. A wheel step pivots the
// camera about the pointer, so the pointer's world point — and with it the
// ghost's cell — must come out at the same screen place after the step. A ghost
// projected with a height or an origin the cursor path does not share drifts
// away exactly when the scale changes, which is what the play test reports.
func TestCheatGhostStaysUnderPointerAcrossZoom(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.b.cl.Input().Mouse.SetPosition(420, 260)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+armfav"))
	d.step(historyKey(input.KeyEnter))
	if !d.b.cheatPlacementArmed() {
		t.Fatal("the line did not arm the ghost")
	}
	const mx, my = 420, 260
	for _, z := range []camera.Zoom{camera.ZoomUnit / 4, camera.ZoomUnit, camera.ZoomMax} {
		d.b.cam.SetZoomAbout(mx, my, z)
		d.b.updateCheatPlacement(mx, my)
		p := d.b.cheatPlace
		if p == nil || !p.visible {
			t.Fatalf("zoom %v: the ghost is not visible", z.Float())
		}
		l, top, r, btm := d.b.placementRect()
		// The marker is recorded in world-relative pixels and the executor
		// scales a world region by the live factor over its record step, so the
		// projected centre reaches the pointer only after that factor is
		// applied.
		k := float64(z) / float64(camera.ZoomOf(z.Step()))
		cx, cy := float64(l+r)/2*k, float64(top+btm)/2*k
		// PlacementAnchor snaps to whole cells, so half a footprint is allowed
		// in presented pixels.
		tol := 24*k + 10
		if float64(diff32(cx, float64(mx))) > tol || float64(diff32(cy, float64(my))) > tol {
			t.Fatalf("zoom %v: ghost centre (%.1f,%.1f) vs pointer (%d,%d), tol %.1f",
				z.Float(), cx, cy, mx, my, tol)
		}
	}
}

func diff32(a, b float64) float64 {
	if a > b {
		return a - b
	}
	return b - a
}
