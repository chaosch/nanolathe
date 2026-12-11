package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/ui"
)

// inkFixtureWithTalk is the resource fixture with the chat line the label
// editor borrows already built, so the chord opens it instead of falling back
// to the plain dot.
func inkFixtureWithTalk(t *testing.T) (*battleSession, *ui.Panel) {
	t.Helper()
	b, _, _, _ := resourceFixture(t, false)
	window := testTalkWindow()
	panel := ui.NewPanel(window)
	b.hud.talkWin, b.hud.talkPanel, b.hud.talkBuilt = window, panel, true
	return b, panel
}

// inkDoubleClick feeds the chord's record to the frame and returns the pointer.
func inkDoubleClick(b *battleSession, in *input.State, x, y int32) {
	in.Mouse.SetPosition(float32(x), float32(y))
	in.Kbd.SetKey(input.KeyCtrl, true)
	in.Kbd.ResetEdges()
	in.EnqueuePointer(input.PointerEvent{
		Kind: input.LeftDoubleClick, X: x, Y: y,
		Modifiers: input.Modifiers{Ctrl: true}, Buttons: input.MouseButtons{Left: true}, Timestamp: 7,
	})
	in.PublishPointer()
}

// TestInkTextOpensTheChatLine: Ctrl+double-click no longer drops the dot
// straight away; it asks for a label on the chat line, keeping the point the
// text will land on and sending nothing yet.
func TestInkTextOpensTheChatLine(t *testing.T) {
	b, _ := inkFixtureWithTalk(t)
	in := input.NewState()
	inkDoubleClick(b, in, 320, 260)
	b.serviceInk(in, b.cl, *in.Mouse)
	if !b.chat.active || !b.chat.inkText {
		t.Fatalf("chord left chat active %v, label %v", b.chat.active, b.chat.inkText)
	}
	if got := pendingInk(b.sess); len(got) != 0 {
		t.Fatalf("queued %+v before the line was confirmed", got)
	}
	want, ok := b.inkWorldPoint(320, 260)
	if !ok || b.chat.inkPoint != want {
		t.Fatalf("label point %+v, want the pointer's ground point %+v", b.chat.inkPoint, want)
	}
}

// TestInkTextEnterPutsTheLineOnTheGround: Enter commits what was typed as one
// label at the recorded point and closes the line.
func TestInkTextEnterPutsTheLineOnTheGround(t *testing.T) {
	b, panel := inkFixtureWithTalk(t)
	in := input.NewState()
	inkDoubleClick(b, in, 320, 260)
	b.serviceInk(in, b.cl, *in.Mouse)
	point := b.chat.inkPoint
	panel.SetTextAt(panel.Index("TALK"), "开工")
	in.EnqueueToken(input.Token{Kind: input.TokenEdit, Key: input.KeyEnter})
	b.serviceTalk(in)
	if b.chat.active || b.chat.inkText {
		t.Fatal("the line stayed open after Enter")
	}
	labels := 0
	for _, c := range b.sess.PendingHumanCommands() {
		if c.Kind != session.HumanInkText {
			continue
		}
		labels++
		if c.InkText.Text != "开工" || c.InkText.Point != point {
			t.Fatalf("label %+v, want %q at %+v", c.InkText, "开工", point)
		}
	}
	if labels != 1 {
		t.Fatalf("queued %d labels, want one", labels)
	}
}

// TestInkTextEmptyEnterKeepsTheDot: an empty line is the chord's older
// meaning, a solid dot at the same point, and Escape puts nothing anywhere.
func TestInkTextEmptyEnterKeepsTheDot(t *testing.T) {
	b, _ := inkFixtureWithTalk(t)
	in := input.NewState()
	inkDoubleClick(b, in, 320, 260)
	b.serviceInk(in, b.cl, *in.Mouse)
	in.EnqueueToken(input.Token{Kind: input.TokenEdit, Key: input.KeyEnter})
	b.serviceTalk(in)
	got := pendingInk(b.sess)
	if len(got) != 1 || got[0].Mode != session.InkDot {
		t.Fatalf("empty line queued %+v, want one solid dot", got)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)

	in = input.NewState()
	inkDoubleClick(b, in, 320, 260)
	b.serviceInk(in, b.cl, *in.Mouse)
	in.EnqueueToken(input.Token{Kind: input.TokenEdit, Key: input.KeyEscape})
	b.serviceTalk(in)
	for _, c := range b.sess.PendingHumanCommands() {
		if c.Kind == session.HumanInk || c.Kind == session.HumanInkText {
			t.Fatalf("Escape queued %+v", c)
		}
	}
	if b.chat.active || b.chat.inkText {
		t.Fatal("Escape left the line open")
	}
}

// TestInkTextClampKeepsWholeRunes: the wire's limit is bytes, and a line cut
// on a rune boundary is still valid UTF-8.
func TestInkTextClampKeepsWholeRunes(t *testing.T) {
	long := ""
	for i := 0; i < 200; i++ {
		long += "汉"
	}
	got := inkTextClamp(long)
	if len(got) > inkTextBytes || len(got) == 0 {
		t.Fatalf("clamped to %d bytes", len(got))
	}
	if len(got)%3 != 0 {
		t.Fatalf("clamped line %q split a three-byte rune", got)
	}
	if inkTextClamp("a\nb") != "" {
		t.Fatal("a control byte reached a label")
	}
}

// TestInkEraseWorksAtEveryZoom: the eraser picks in the space the marks are
// projected in. It used to compare a presented pixel against record pixels, so
// a click only ever hit at the largest zoom.
func TestInkEraseWorksAtEveryZoom(t *testing.T) {
	b, _, _, _ := resourceFixture(t, false)
	b.cam.SetZoomAbout(320, 260, camera.ZoomUnit)
	start, ok := b.inkWorldPoint(300, 250)
	if !ok {
		t.Fatal("no start point")
	}
	end, ok := b.inkWorldPoint(360, 300)
	if !ok {
		t.Fatal("no end point")
	}
	b.submitInk(session.InkLine, []session.CommandPoint{start, end})
	if got := pendingInk(b.sess); len(got) != 1 {
		t.Fatalf("queued %d strokes, want one", len(got))
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	// The three factors the wheel offers: the record step, twice it, and half
	// it. A factor between them is not a zoom a player can hold.
	for _, z := range []camera.Zoom{camera.ZoomUnit, camera.ZoomUnit * 2, camera.ZoomUnit / 2} {
		b.cam.SetZoomAbout(320, 260, z)
		// The record step follows the zoom, so where the line lands is asked
		// again per factor: the eraser is expected to keep up with it.
		rx, ry := b.inkScreen(start.X, start.Y, start.Z)
		// The presented pixel whose record projection is the stroke's own
		// pixel: exactly where the player sees the line and clicks it.
		px, py := int32(-1), int32(-1)
		for y := int32(0); y < 900 && px < 0; y++ {
			for x := int32(0); x < 1200; x++ {
				if cx, cy := b.inkPointerRecord(x, y); cx == rx && cy == ry {
					px, py = x, y
					break
				}
			}
		}
		if px < 0 {
			t.Fatalf("zoom %d: no presented pixel names the stroke", z)
		}
		if !b.eraseInkAt(px, py) {
			t.Fatalf("zoom %d: the eraser missed the line under (%d,%d)", z, px, py)
		}
	}
}
