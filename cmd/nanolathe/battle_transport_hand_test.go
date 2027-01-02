package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/render"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TestHandTransportModeIsTheFastLeg pins the reading that decides who owns a
// Load or Unload drag: the transport branch, and only the branch.
//
// An armed row in the route list must not take the press back. Pressing L with a
// carrier selected is what the player means by "load these from that rectangle",
// and handing it to the panel painted a route plate under the pointer instead.
func TestHandTransportModeIsTheFastLeg(t *testing.T) {
	b := &battleSession{}
	if b.handTransportMode() {
		t.Fatal("a battle with no session has no branch, so it has no hand box")
	}
	b, _ = handDragBattle(t)
	if !b.handTransportMode() {
		t.Fatal("fast branch: a Load drag should be a hand box")
	}
	b.routeArmed = true
	if !b.handTransportMode() {
		t.Fatal("an armed row in the list took the press back from the fast branch's hand box")
	}
	b.sess.SetTransportLeg(session.TransportLegRetail)
	if b.handTransportMode() {
		t.Fatal("retail branch: the hand box must not take the press")
	}
}

// handDragBattle is a battle holding one carrier the viewer owns, published so
// the selection resolves through the frame, with a focused client and its
// camera bound.
func handDragBattle(t *testing.T) (*battleSession, *client.Client) {
	t.Helper()
	cat := testCatalogON05()
	carry := &content.UnitDef{UnitName: "armcarry", ObjectName: "armcarry", BMCode: 1, CanMove: true, CanLoad: true, TransportCapacity: 8, FootprintX: 2, FootprintZ: 2, MaxDamage: 100}
	carry.CanonicalKey = content.CanonicalKey(carry.UnitName)
	carry.DefinitionHeader.CanonicalKey = carry.CanonicalKey
	cat.Units[carry.CanonicalKey] = carry
	b := newTestBattle(cat, testWorldON05(64, 64))
	// The hand box is the fast leg's gesture; the fixture starts a battle on it
	// so every press below is read the way a fast battle reads it.
	b.sess.SetTransportLeg(session.TransportLegFast)
	cl := b.cl
	if cl == nil {
		t.Fatal("the fixture client is missing")
	}
	cl.SetFocused(true)
	cl.SetCamera(b.cam)
	f := b.sess.Snapshot.BeginWrite()
	f.Units = []frame.UnitView{{Slot: 1, AllocationSerial: 11, Owner: 0, DefName: "armcarry",
		X: numeric.FixedFromInt(300), Z: numeric.FixedFromInt(300)}}
	if err := b.sess.Snapshot.Publish(1); err != nil {
		t.Fatal(err)
	}
	b.localState().ReplaceSelection([]pool.UnitRef{{Handle: 1, Serial: 11}})
	return b, cl
}

// TestHandBoxDragUnloadStartsAsAnUnload is the unload half of the map gesture: a
// press with Unload armed starts this file's own record, and the record says it
// is a set-down -- the colour the frame is painted in is read off that field, so
// a record that came back as a load is the red frame that never shows.
func TestHandBoxDragUnloadStartsAsAnUnload(t *testing.T) {
	b, cl := handDragBattle(t)
	b.battleState().SetLatch(input.LatchUnload)
	mouse := &input.MouseState{X: 320, Y: 240}
	mouse.SetButton(input.MouseButtonLeft, true)
	if !b.beginHandBoxDrag(cl, *mouse, input.Modifiers{}) {
		t.Fatal("an Unload press over the map with a carrier selected did not start a hand box")
	}
	if b.handBoxDrag.load {
		t.Fatal("the set-down box came back recorded as a load")
	}
	// The load half still reads as a load.
	b.handBoxDrag = nil
	b.battleState().SetLatch(input.LatchPickup)
	if !b.beginHandBoxDrag(cl, *mouse, input.Modifiers{}) {
		t.Fatal("a Load press did not start a hand box")
	}
	if !b.handBoxDrag.load {
		t.Fatal("the load box came back recorded as a set-down")
	}
}

// TestHandBoxDragNeedsACarrier pins the one press the panel keeps: a selection
// with nothing that carries freight leaves the Load/Unload press to the route
// panel, which is the only consumer that can use it.
func TestHandBoxDragNeedsACarrier(t *testing.T) {
	b, cl := handDragBattle(t)
	b.localState().ReplaceSelection(nil)
	b.battleState().SetLatch(input.LatchUnload)
	mouse := &input.MouseState{X: 320, Y: 240}
	mouse.SetButton(input.MouseButtonLeft, true)
	if b.beginHandBoxDrag(cl, *mouse, input.Modifiers{}) {
		t.Fatal("a press with no carrier selected was taken as a hand box")
	}
}

// TestHandTransportCursorWearsTheBoxColour pins the pointer the gesture owns.
// A rectangle in flight wears the shape of its own colour, and an armed
// LOAD/UNLOAD over a carrying selection wears it before the first press, so the
// player sees the tool before drawing with it. The idle latch leaves the shape
// to the chooser.
func TestHandTransportCursorWearsTheBoxColour(t *testing.T) {
	b, _ := handDragBattle(t)
	b.handBoxDrag = &handBoxDrag{load: true}
	if shape, ok := b.handTransportCursor(); !ok || shape != render.CursorLoad {
		t.Fatalf("load box: shape=%d ok=%v, want the load cursor", shape, ok)
	}
	b.handBoxDrag = &handBoxDrag{load: false}
	if shape, ok := b.handTransportCursor(); !ok || shape != render.CursorUnload {
		t.Fatalf("set-down box: shape=%d ok=%v, want the unload cursor", shape, ok)
	}
	b.handBoxDrag = nil
	b.battleState().SetLatch(input.LatchUnload)
	if shape, ok := b.handTransportCursor(); !ok || shape != render.CursorUnload {
		t.Fatalf("armed unload: shape=%d ok=%v, want the unload cursor", shape, ok)
	}
	b.battleState().SetLatch(input.LatchPickup)
	if shape, ok := b.handTransportCursor(); !ok || shape != render.CursorLoad {
		t.Fatalf("armed load: shape=%d ok=%v, want the load cursor", shape, ok)
	}
	b.battleState().SetLatch(input.LatchNormal)
	if shape, ok := b.handTransportCursor(); ok {
		t.Fatalf("idle latch: shape=%d taken, want the chooser to own it", shape)
	}
}
