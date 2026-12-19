package main

import (
	"image"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/input"
)

// The playback panel is placed, not chased: it rests in the bottom right of
// the world view and never reads the message column, so a log that grows or
// scrolls cannot carry the controls with it. Its own size changes with a long
// end message, the corner does not.
func TestReplayOverlayRestsInTheCornerWhateverTheLogSays(t *testing.T) {
	measure := func(text string) int { return len(text) * 6 }
	lines := []string{"Replay: shorelines", "0:00 / 10:00   1x", "View: Arm"}
	var labels [replayControlCount]string
	for i := range labels {
		labels[i] = "Take over"
	}
	const width, height = 1280, 720
	insets := camera.ChromeInsets{Left: 400, Top: 12, Bottom: 96}
	for _, tc := range []struct {
		name          string
		message, hint string
	}{
		{"plain", "", ""},
		{"end message and hint", "the replay ended at tick 160470 after 5348 checksums and then diverged", "Pause or resume (Pause key)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := layoutReplayOverlay(measure, 10, lines, labels, tc.message, tc.hint, image.Point{}, false, width, height, insets)
			if l.backdrop.Max.X != width-replayOverlayMargin {
				t.Fatalf("right edge %d, want the view's %d", l.backdrop.Max.X, width-replayOverlayMargin)
			}
			if l.backdrop.Max.Y != height-int(insets.Bottom)-replayOverlayMargin {
				t.Fatalf("bottom edge %d, want the world view's %d", l.backdrop.Max.Y, height-int(insets.Bottom)-replayOverlayMargin)
			}
			if l.backdrop.Min.X < int(insets.Left) || l.backdrop.Min.Y < int(insets.Top) {
				t.Fatalf("panel %v crossed the chrome", l.backdrop)
			}
		})
	}
}

// A grip on the backdrop away from a control moves the panel with the pointer
// and holds it inside the world region; a press that does not travel is a
// click on the panel and moves nothing.
func TestReplayOverlayDragsAndStaysInView(t *testing.T) {
	p := testPlayback()
	b := &battleSession{playback: p, cam: &camera.Camera{ViewW: 800, ViewH: 600}, surfaceW: 800, surfaceH: 600}
	p.overlay.backdrop = image.Rect(600, 460, 780, 500)
	mouse := &input.MouseState{}
	press := func(x, y float32) bool {
		mouse.SetPosition(x, y)
		mouse.SetButton(input.MouseButtonLeft, true)
		return b.serviceReplayOverlayPointer(mouse, int32(x), int32(y))
	}
	move := func(x, y float32) bool {
		mouse.SetPosition(x, y)
		return b.serviceReplayOverlayPointer(mouse, int32(x), int32(y))
	}
	release := func(x, y float32) bool {
		mouse.SetPosition(x, y)
		mouse.SetButton(input.MouseButtonLeft, false)
		return b.serviceReplayOverlayPointer(mouse, int32(x), int32(y))
	}

	if !press(620, 470) {
		t.Fatal("a press on the panel's text was not taken")
	}
	if p.overlay.placed {
		t.Fatal("a press that did not travel moved the panel")
	}
	if !move(300, 200) {
		t.Fatal("the grip was not taken")
	}
	if !p.overlay.placed || !p.overlay.pos.In(image.Rect(0, 0, 800, 600)) {
		t.Fatalf("corner %v after the drag", p.overlay.pos)
	}
	if !release(300, 200) {
		t.Fatal("the release was not taken")
	}
	if p.overlay.drag {
		t.Fatal("the grip stayed open after the release")
	}

	// A corner carried off the view is clamped, not lost.
	if !press(620, 470) {
		t.Fatal("the moved panel could not be gripped again")
	}
	move(-2000, 4000)
	release(-2000, 4000)
	left, top, bottom := b.cam.ChromeInset()
	world := image.Rect(int(left)+replayOverlayMargin, int(top)+replayOverlayMargin, 800-replayOverlayMargin, 600-int(bottom)-replayOverlayMargin)
	if !p.overlay.pos.In(world) {
		t.Fatalf("corner %v escaped the world view %v", p.overlay.pos, world)
	}
}

// The dragged corner is written back to the shell's presentation, so the panel
// opens where it was left.
func TestReplayOverlayDragRemembersTheCorner(t *testing.T) {
	p := testPlayback()
	b := &battleSession{playback: p, cam: &camera.Camera{}, surfaceW: 800, surfaceH: 600, shell: &gameShell{}}
	p.overlay.backdrop = image.Rect(600, 460, 780, 500)
	mouse := &input.MouseState{}
	mouse.SetPosition(620, 470)
	mouse.SetButton(input.MouseButtonLeft, true)
	b.serviceReplayOverlayPointer(mouse, 620, 470)
	mouse.SetPosition(300, 200)
	b.serviceReplayOverlayPointer(mouse, 300, 200)
	mouse.SetButton(input.MouseButtonLeft, false)
	b.serviceReplayOverlayPointer(mouse, 300, 200)
	if got := b.shell.presentation; got.ReplayPanelPlaced != 1 || got.ReplayPanelX != p.overlay.pos.X || got.ReplayPanelY != p.overlay.pos.Y {
		t.Fatalf("saved corner (%d,%d) placed %d, want %v", got.ReplayPanelX, got.ReplayPanelY, got.ReplayPanelPlaced, p.overlay.pos)
	}
}

// A saved corner replaces the default; without one the panel stays in the
// corner and a click that never travelled saves nothing.
func TestReplayOverlayRestoresOnlyASavedCorner(t *testing.T) {
	p := testPlayback()
	p.overlay.restored = true
	l := layoutReplayOverlay(func(string) int { return 6 }, 10, []string{"a"}, [replayControlCount]string{}, "", "", image.Pt(40, 60), true, 800, 600, camera.ChromeInsets{})
	if l.backdrop.Min != (image.Pt(40, 60)) {
		t.Fatalf("saved corner %v was not honoured", l.backdrop.Min)
	}
}
