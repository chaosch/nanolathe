package main

import (
	"math"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

func pendingInk(s *session.Session) []session.HumanInkCommand {
	var out []session.HumanInkCommand
	for _, c := range s.PendingHumanCommands() {
		if c.Kind == session.HumanInk {
			out = append(out, c.Ink)
		}
	}
	return out
}

// TestInkGestureNeedsAnEmptySelection: with a selection the Ctrl chord keeps
// its selection meaning and draws nothing; with none it draws.
func TestInkGestureNeedsAnEmptySelection(t *testing.T) {
	// The fixture arrives with the builder selected: the chord keeps its
	// selection meaning and draws nothing.
	b, cl, _, _ := resourceFixture(t, false)
	dragInput(b, cl, 300, 250, input.MouseButtonLeft, "press", input.Modifiers{Ctrl: true})
	dragInput(b, cl, 360, 300, input.MouseButtonLeft, "held", input.Modifiers{Ctrl: true})
	dragInput(b, cl, 360, 300, input.MouseButtonLeft, "release", input.Modifiers{Ctrl: true})
	if got := pendingInk(b.sess); len(got) != 0 {
		t.Fatalf("drew %d strokes with a selection, want none", len(got))
	}

	b, cl, _, _ = resourceFixture(t, false)
	if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionClear}); err != nil {
		t.Fatal(err)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	dragInput(b, cl, 300, 250, input.MouseButtonLeft, "press", input.Modifiers{Ctrl: true})
	dragInput(b, cl, 360, 300, input.MouseButtonLeft, "held", input.Modifiers{Ctrl: true})
	dragInput(b, cl, 360, 300, input.MouseButtonLeft, "release", input.Modifiers{Ctrl: true})
	got := pendingInk(b.sess)
	if len(got) != 1 {
		t.Fatalf("drew %d strokes, want one", len(got))
	}
	if got[0].Mode != session.InkStroke || len(got[0].Points) < 2 {
		t.Fatalf("stroke %+v, want a freehand stroke with two or more points", got[0])
	}
}

// TestInkGestureShapes: Alt draws a rectangle, Shift a straight line and
// Ctrl+Alt a circle, each carrying its two defining points.
func TestInkGestureShapes(t *testing.T) {
	for _, tc := range []struct {
		name string
		mods input.Modifiers
		mode uint8
	}{
		{"rectangle", input.Modifiers{Alt: true}, session.InkRect},
		{"line", input.Modifiers{Shift: true}, session.InkLine},
		{"circle", input.Modifiers{Ctrl: true, Alt: true}, session.InkCircle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, cl, _, _ := resourceFixture(t, false)
			if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionClear}); err != nil {
				t.Fatal(err)
			}
			b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
			dragInput(b, cl, 300, 250, input.MouseButtonLeft, "press", tc.mods)
			dragInput(b, cl, 360, 300, input.MouseButtonLeft, "held", tc.mods)
			dragInput(b, cl, 360, 300, input.MouseButtonLeft, "release", tc.mods)
			got := pendingInk(b.sess)
			if len(got) != 1 {
				t.Fatalf("drew %d shapes, want one", len(got))
			}
			if got[0].Mode != tc.mode || len(got[0].Points) != 2 {
				t.Fatalf("shape %+v, want mode %d from two opposite points", got[0], tc.mode)
			}
		})
	}
}

// TestInkSegmentsClosesTheRectangle: the picture of a rectangle is its four
// corners joined, in world coordinates, and a line is its one segment.
func TestInkSegmentsClosesTheRectangle(t *testing.T) {
	seg := frame.InkStroke{Mode: session.InkRect, Points: []frame.InkPoint{
		{X: 1, Z: 1}, {X: 4, Z: 3},
	}}
	got := inkSegments(seg)
	if len(got) != 4 {
		t.Fatalf("rectangle drew %d segments, want 4", len(got))
	}
	// Every side is axis-aligned and the ring closes on the first corner.
	for i, s := range got {
		next := got[(i+1)%4]
		if s[1] != next[0] {
			t.Fatalf("segment %d ends at %+v, next starts at %+v", i, s[1], next[0])
		}
	}
	if got[3][1] != got[0][0] {
		t.Fatalf("the ring does not close: %+v", got)
	}
	seg.Mode = session.InkLine
	if got := inkSegments(seg); len(got) != 1 {
		t.Fatalf("line drew %d segments, want 1", len(got))
	}
	// A circle is its chords, each starting where the last ended.
	circle := frame.InkStroke{Mode: session.InkCircle, Points: []frame.InkPoint{
		{X: 10 << 16, Z: 10 << 16}, {X: 20 << 16, Z: 10 << 16},
	}}
	chords := inkSegments(circle)
	if len(chords) != inkCircleChords {
		t.Fatalf("circle drew %d chords, want %d", len(chords), inkCircleChords)
	}
	for i := 1; i < len(chords); i++ {
		if chords[i-1][1] != chords[i][0] {
			t.Fatalf("chord %d starts at %+v, previous ended at %+v", i, chords[i][0], chords[i-1][1])
		}
	}
}

// TestInkStrokeReachesTheFrame: the drawn annotation settles on the next tick
// and publishes in the committed frame, which is what both pictures read.
func TestInkStrokeReachesTheFrame(t *testing.T) {
	b, cl, _, _ := resourceFixture(t, false)
	if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionClear}); err != nil {
		t.Fatal(err)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	dragInput(b, cl, 300, 250, input.MouseButtonLeft, "press", input.Modifiers{Ctrl: true})
	dragInput(b, cl, 360, 300, input.MouseButtonLeft, "held", input.Modifiers{Ctrl: true})
	dragInput(b, cl, 360, 300, input.MouseButtonLeft, "release", input.Modifiers{Ctrl: true})
	if len(pendingInk(b.sess)) != 1 {
		t.Fatal("the stroke was not queued")
	}

	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	f, ok := b.currentSnapshot()
	if !ok {
		t.Fatal("no committed frame")
	}
	if len(f.Ink) == 0 {
		t.Fatal("the committed frame carries no ink")
	}
	stroke := f.Ink[0]
	if stroke.Mode != session.InkStroke || stroke.Owner != b.sess.LocalOwner || len(stroke.Points) < 2 {
		t.Fatalf("published stroke %+v", stroke)
	}
}

func pendingInkErase(s *session.Session) []session.HumanInkEraseCommand {
	var out []session.HumanInkEraseCommand
	for _, c := range s.PendingHumanCommands() {
		if c.Kind == session.HumanInkErase {
			out = append(out, c.InkErase)
		}
	}
	return out
}

// TestEraseGestureRemovesTheStroke: a right click on a drawn stroke names it
// in an erase command, and the next tick's frame no longer carries it.
func TestEraseGestureRemovesTheStroke(t *testing.T) {
	b, cl, _, _ := resourceFixture(t, false)
	if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionClear}); err != nil {
		t.Fatal(err)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	dragInput(b, cl, 300, 250, input.MouseButtonLeft, "press", input.Modifiers{Ctrl: true})
	dragInput(b, cl, 360, 300, input.MouseButtonLeft, "held", input.Modifiers{Ctrl: true})
	dragInput(b, cl, 360, 300, input.MouseButtonLeft, "release", input.Modifiers{Ctrl: true})
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	f, ok := b.currentSnapshot()
	if !ok || len(f.Ink) == 0 {
		t.Fatal("the stroke did not reach the frame")
	}
	want := f.Ink[0]

	dragInput(b, cl, 330, 275, input.MouseButtonRight, "press", input.Modifiers{})
	got := pendingInkErase(b.sess)
	if len(got) != 1 {
		t.Fatalf("queued %d erases, want one", len(got))
	}
	if got[0].Owner != want.Owner || got[0].ID != want.ID {
		t.Fatalf("erase names (%d,%d), want the stroke (%d,%d)", got[0].Owner, got[0].ID, want.Owner, want.ID)
	}
	dragInput(b, cl, 330, 275, input.MouseButtonRight, "release", input.Modifiers{})

	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	f, _ = b.currentSnapshot()
	for _, s := range f.Ink {
		if s.ID == want.ID && s.Owner == want.Owner {
			t.Fatalf("stroke %+v survived the erase", s)
		}
	}
}

// TestInkPicksTheSameGroundAsTheGhost: the stroke's world point is the very
// point the build ghost would stand on, at every live zoom. The two used to
// disagree by one view origin, and the gap widened with the zoom.
func TestInkPicksTheSameGroundAsTheGhost(t *testing.T) {
	b, cl, _, _ := resourceFixture(t, false)
	_ = cl
	for _, z := range []camera.Zoom{camera.ZoomUnit, camera.ZoomUnit * 2, camera.ZoomUnit / 2} {
		b.cam.SetZoomAbout(320, 260, z)
		wx, _, wz := b.cursorWorld(320, 260)
		point, ok := b.inkWorldPoint(320, 260)
		if !ok {
			t.Fatalf("zoom %d: no world point", z)
		}
		tolerance := numeric.Fixed(2 << 16)
		if inkAbs(int32(point.X-wx)) > int32(tolerance) || inkAbs(int32(point.Z-wz)) > int32(tolerance) {
			t.Fatalf("zoom %d: stroke point (%d,%d), ghost (%d,%d)", z, point.X, point.Z, wx, wz)
		}
	}
	// At rest zoom the projected stroke lands on the pointer pixel itself, not
	// one view origin away from it. Only the horizontal axis is checked,
	// because the camera inverse assumes ground height zero while the stroke
	// carries the terrain's own height.
	b.cam.SetZoomAbout(320, 260, camera.ZoomUnit)
	point, ok := b.inkWorldPoint(320, 260)
	if !ok {
		t.Fatal("no world point at rest zoom")
	}
	sx, sy := b.inkScreen(point.X, point.Y, point.Z)
	if inkAbs(sx-320) > 2 || inkAbs(sy-260) > 2 {
		t.Fatalf("stroke projects to (%d,%d), want (320,260) under the pointer", sx, sy)
	}
}

// inkUnitPixel is a viewport pixel the picker resolves to a unit when the
// fixture can offer one; the dot test aims there so "a dot lands on a unit
// too" is exercised rather than assumed.
func inkUnitPixel(b *battleSession) (int32, int32, bool) {
	for y := int32(20); y < 460; y += 3 {
		for x := int32(20); x < 620; x += 3 {
			if target, _, _ := b.pickTarget(x, y); target != 0 {
				return x, y, true
			}
		}
	}
	return 0, 0, false
}

// TestInkDotDropsAnywhere: Ctrl+double-click drops the solid dot under the
// pointer — over a unit and with a selection up, both of which used to stop
// it. A dot is an annotation, not a pick.
func TestInkDotDropsAnywhere(t *testing.T) {
	b, cl, _, _ := resourceFixture(t, false)
	if !b.hasSelection() {
		t.Fatal("fixture no longer starts with a selection; the test covers that case")
	}
	x, y := int32(320), int32(260)
	if ux, uy, ok := inkUnitPixel(b); ok {
		x, y = ux, uy
	}
	in := input.NewState()
	in.Mouse.SetPosition(float32(x), float32(y))
	in.Kbd.SetKey(input.KeyCtrl, true)
	in.Kbd.ResetEdges()
	if !in.EnqueuePointer(input.PointerEvent{
		Kind: input.LeftDoubleClick, X: x, Y: y,
		Modifiers: input.Modifiers{Ctrl: true}, Buttons: input.MouseButtons{Left: true}, Timestamp: 7,
	}) || !in.PublishPointer() {
		t.Fatal("publish the double-click record")
	}
	b.handleInput(in, cl)
	got := pendingInk(b.sess)
	if len(got) != 1 || got[0].Mode != session.InkDot || len(got[0].Points) != 1 {
		t.Fatalf("queued %+v, want one solid dot", got)
	}
	want, _ := b.inkWorldPoint(x, y)
	if got[0].Points[0] != want {
		t.Fatalf("dot at %+v, want the pointer's own ground point %+v", got[0].Points[0], want)
	}
}

// TestInkSettingTurnsTheGestureOff: the Controls page switch owns the whole
// chord set; off, Ctrl-drag draws nothing.
func TestInkSettingTurnsTheGestureOff(t *testing.T) {
	b, cl, _, _ := resourceFixture(t, false)
	prefs := b.hostPreferences()
	prefs.MapInk = 0
	b.hostPresentation = &prefs
	b.shell = nil
	if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionClear}); err != nil {
		t.Fatal(err)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	dragInput(b, cl, 300, 250, input.MouseButtonLeft, "press", input.Modifiers{Ctrl: true})
	dragInput(b, cl, 360, 300, input.MouseButtonLeft, "held", input.Modifiers{Ctrl: true})
	dragInput(b, cl, 360, 300, input.MouseButtonLeft, "release", input.Modifiers{Ctrl: true})
	if got := pendingInk(b.sess); len(got) != 0 {
		t.Fatalf("drew %d strokes with map ink off", len(got))
	}
}

// TestInkScreenIgnoresStoredHeight: the picture is projected on the ground
// plane, so a point that carries terrain height lands exactly where the same
// point without it does. The height used to shear it up the screen by half.
func TestInkScreenIgnoresStoredHeight(t *testing.T) {
	b, _, _, _ := resourceFixture(t, false)
	flatX, flatY := b.inkScreen(20<<16, 0, 10<<16)
	highX, highY := b.inkScreen(20<<16, 8<<16, 10<<16)
	if flatX != highX || flatY != highY {
		t.Fatalf("height moved the mark: flat (%d,%d), high (%d,%d)", flatX, flatY, highX, highY)
	}
}

// TestInkGatherCrossesTheBattlefield: the warning trains start at the edge of
// the play area, so a spot in a radar corner still gets trains from far across
// the game view, while the bearings that leave the corner at once are dropped.
func TestInkGatherCrossesTheBattlefield(t *testing.T) {
	const w, h = int32(1280), int32(720)
	// A spot in the bottom-right corner, where the radar sits.
	x, y := 1180.0, 640.0
	if got := inkScreenReach(x, y, -1, 0, w, h); got != x {
		t.Fatalf("bearing to the left reached %v, want %v", got, x)
	}
	if got := inkScreenReach(x, y, 0, -1, w, h); got != y {
		t.Fatalf("bearing up reached %v, want %v", got, y)
	}
	// A diagonal bearing stops at whichever wall it meets first: the bottom
	// wall here, 800 pixels out, not the right one at 1966.
	if got := inkScreenReach(x, y, -0.6, -0.8, w, h); math.Abs(got-800) > 1 {
		t.Fatalf("diagonal reached %v, want 800", got)
	}
	// Hard against the corner the outward bearings leave at once, and
	// inkGatherMinReach drops them.
	if got := inkScreenReach(1270, 700, 1, 0, w, h); got >= inkGatherMinReach {
		t.Fatalf("bearing out of the corner reached %v, want under %v", got, inkGatherMinReach)
	}
}

// TestShiftRightClickErases: Shift+right-click is the eraser that works while a
// selection is held, where a bare right-click is still the selection's own
// gesture (interface §3.19).
func TestShiftRightClickErases(t *testing.T) {
	// A bare right-click with a selection is the selection's, not the eraser's.
	b, cl, _, _ := resourceFixture(t, false)
	if !b.hasSelection() {
		t.Fatal("fixture no longer starts with a selection; the test covers that case")
	}
	x, y := int32(320), int32(260)
	dropDot := func(b *battleSession, cl *client.Client) {
		in := input.NewState()
		in.Mouse.SetPosition(float32(x), float32(y))
		in.Kbd.SetKey(input.KeyCtrl, true)
		in.Kbd.ResetEdges()
		if !in.EnqueuePointer(input.PointerEvent{
			Kind: input.LeftDoubleClick, X: x, Y: y,
			Modifiers: input.Modifiers{Ctrl: true}, Buttons: input.MouseButtons{Left: true}, Timestamp: 7,
		}) || !in.PublishPointer() {
			t.Fatal("publish the double-click record")
		}
		b.handleInput(in, cl)
		b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	}
	dropDot(b, cl)
	f, ok := b.currentSnapshot()
	if !ok || len(f.Ink) == 0 {
		t.Fatal("the dot did not reach the frame")
	}
	dragInput(b, cl, x, y, input.MouseButtonRight, "press", input.Modifiers{})
	if got := pendingInkErase(b.sess); len(got) != 0 {
		t.Fatalf("bare right-click queued %d erases, want none", len(got))
	}

	// Shift+right-click erases it even though the selection is still held.
	want := f.Ink[0]
	dragInput(b, cl, x, y, input.MouseButtonRight, "press", input.Modifiers{Shift: true})
	got := pendingInkErase(b.sess)
	if len(got) != 1 {
		t.Fatalf("queued %d erases, want one", len(got))
	}
	if got[0].Owner != want.Owner || got[0].ID != want.ID {
		t.Fatalf("erase names (%d,%d), want the dot (%d,%d)", got[0].Owner, got[0].ID, want.Owner, want.ID)
	}
	dragInput(b, cl, x, y, input.MouseButtonRight, "release", input.Modifiers{Shift: true})
	// A click that misses every stroke draws nothing and erases nothing.
	dragInput(b, cl, 5, 5, input.MouseButtonRight, "press", input.Modifiers{Shift: true})
	if got := pendingInkErase(b.sess); len(got) != 1 {
		t.Fatalf("a missing click queued %d erases, want the one already made", len(got))
	}
}
