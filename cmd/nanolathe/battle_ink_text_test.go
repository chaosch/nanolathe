package main

import (
	"math"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/film"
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

// TestInkLabelMaskIsTheFaceAtDoubleSize: a ground label is the index face's own
// ink, blown up by the ground scale, filled with the seat colour and nothing
// else. The mask is what makes the seat colour possible at all, so the texels
// must be the face's and not a re-rasterized line.
func TestInkLabelMaskIsTheFaceAtDoubleSize(t *testing.T) {
	film.EnableCJK()
	face := labelFace()
	if face == nil {
		t.Fatal("no label face")
	}
	g, _ := face.Glyph('A')
	if g == nil || g.W <= 0 || len(g.Levels) == 0 {
		t.Fatal("the label face has no A")
	}
	const seat = byte(12)
	entry, ok := labelGlyphAt(face, 'A', seat, inkLabelScale)
	if !ok {
		t.Fatal("no tinted glyph")
	}
	if got, want := int(entry.frame.Width), g.W*inkLabelScale; got != want {
		t.Fatalf("glyph is %d wide, want %d", got, want)
	}
	if got, want := int(entry.frame.Height), g.H*inkLabelScale; got != want {
		t.Fatalf("glyph is %d tall, want %d", got, want)
	}
	if got, want := entry.advance, int(math.Round(g.Advance))*inkLabelScale; got != want {
		t.Fatalf("advance %d, want %d", got, want)
	}
	// One face texel becomes an inkLabelScale square of the seat colour; no
	// other texel carries anything.
	ink := 0
	src := g.Levels[0]
	for ty := 0; ty < g.H; ty++ {
		for tx := 0; tx < g.W; tx++ {
			if src.GrayAt(tx+2, ty+2).Y != 0 {
				ink++
			}
		}
	}
	opaque := 0
	for i, px := range entry.frame.Pixels {
		if entry.frame.Transparent[i] {
			if px != 0 {
				t.Fatalf("texel %d is transparent but carries %d", i, px)
			}
			continue
		}
		opaque++
		if px != seat {
			t.Fatalf("texel %d carries %d, want the seat colour %d", i, px, seat)
		}
	}
	if want := ink * inkLabelScale * inkLabelScale; opaque != want {
		t.Fatalf("%d opaque texels, want %d", opaque, want)
	}
	ring, ok := labelGlyphAt(face, 'A', inkOutlineColour, inkLabelScale)
	if !ok {
		t.Fatal("no outline glyph")
	}
	if ring.frame.Width != entry.frame.Width || ring.frame.Height != entry.frame.Height {
		t.Fatal("the outline glyph is not the same shape as the fill")
	}
	for i := range ring.frame.Pixels {
		if ring.frame.Transparent[i] {
			continue
		}
		if ring.frame.Pixels[i] != inkOutlineColour {
			t.Fatalf("outline texel %d carries %d", i, ring.frame.Pixels[i])
		}
	}
}

// TestInkLabelGroundScaleFollowsTheRecordStep: a label is a ground size, not a
// screen size. The face cell is 12 pixels, so 24 world pixels of ground means
// the mask is doubled at the 1x record step and quadrupled at the 2x step, and
// the presented size then follows the map instead of hovering over it. Only
// whole steps exist, so the mask is never resampled.
func TestInkLabelGroundScaleFollowsTheRecordStep(t *testing.T) {
	film.EnableCJK()
	b, _, _, _ := resourceFixture(t, false)
	for _, tc := range []struct {
		step  camera.ViewScale
		scale int
		world int
	}{
		{camera.ViewScaleNative, 2, 24},
		{camera.ViewScaleDetail, 4, 24},
	} {
		b.cam.Scale = tc.step
		if got := b.inkLabelScale(); got != tc.scale {
			t.Fatalf("step %d: label scale %d, want %d", int(tc.step), got, tc.scale)
		}
		// One face cell is 12 pixels tall. In record pixels that is 12 times the
		// mask scale, and the step turns record pixels back into world pixels, so
		// the same cell must cover the same ground whatever the step.
		if got := 12 * b.inkLabelScale() * 2 / int(tc.step); got != tc.world {
			t.Fatalf("step %d: label covers %d world pixels, want %d", int(tc.step), got, tc.world)
		}
		if got, want := labelTextHeightAt(b.inkLabelScale()), labelTextHeightAt(1)*b.inkLabelScale(); got != want {
			t.Fatalf("step %d: line height %d, want %d", int(tc.step), got, want)
		}
	}
}
