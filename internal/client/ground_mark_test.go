package client

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
)

// The ground mark hook is how a host paints a decal on the terrain — the allied
// map ink is the one in tree. It has to run once per recorded frame, inside the
// world region and therefore in RECORD coordinates, because the pass after it
// is the first unit strip: a mark drawn outside the region would hover at
// framebuffer coordinates over the units instead of lying on the ground beneath
// them.
func TestGroundMarkHookRunsInsideTheWorldRegion(t *testing.T) {
	c := zoomRecorderClient(t)
	c.cam.Scale, c.cam.Zoom = camera.ViewScaleNative, camera.ZoomOf(camera.ViewScaleNative)

	var got []*frame.Frame
	c.SetGroundMarkHook(func(cur *frame.Frame) {
		got = append(got, cur)
		c.UIFillRect(200, 120, 4, 4, 7)
	})

	cur := &frame.Frame{}
	c.drawCommittedFrame(cur, true)
	if len(got) != 1 {
		t.Fatalf("ground pass ran %d times, want once per recorded frame", len(got))
	}
	if got[0] != cur {
		t.Fatalf("ground pass saw %p, want the frame being recorded %p", got[0], cur)
	}

	trace := &regionTrace{}
	c.list.Replay(trace)
	if trace.regions != 2 {
		t.Fatalf("recorded %d world markers, want one open and one close", trace.regions)
	}
	found := false
	for _, f := range trace.fills {
		if f.rect.X != 200 || f.rect.Y != 120 || f.rect.W != 4 || f.rect.H != 4 {
			continue
		}
		found = true
		if !f.inWorld {
			t.Fatalf("the ground mark %+v was recorded outside the world region", f.rect)
		}
	}
	if !found {
		t.Fatalf("no ground mark at record (200,120) in %d fills", len(trace.fills))
	}
}

// A client with no host pass must compose unchanged: the hook is optional, and
// the shells nobody armed it for (frontend, film, map library) record exactly
// the frames they recorded before it existed.
func TestClearingGroundMarkHookRemovesThePass(t *testing.T) {
	c := zoomRecorderClient(t)
	c.cam.Scale, c.cam.Zoom = camera.ViewScaleNative, camera.ZoomOf(camera.ViewScaleNative)
	runs := 0
	c.SetGroundMarkHook(func(*frame.Frame) { runs++ })
	c.drawCommittedFrame(&frame.Frame{}, true)
	if runs != 1 {
		t.Fatalf("ground pass ran %d times, want 1", runs)
	}

	c.SetGroundMarkHook(nil)
	c.drawCommittedFrame(&frame.Frame{}, true)
	if runs != 1 {
		t.Fatalf("a cleared ground pass still ran (%d runs)", runs)
	}
}
