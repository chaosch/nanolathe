package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TestTransportZonesDrawTheirRectangles is the client half of the bug the first
// build shipped with: a published zone has to reach the ground pass, and the
// pass has to emit fills for it. The session half — a zone far from the map
// origin being accepted at all — is TestTransportZoneAddAcceptsAFarCorner.
func TestTransportZonesDrawTheirRectangles(t *testing.T) {
	cl, err := client.New(client.Options{Width: 640, Height: 480})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	cam := &camera.Camera{X: 620, Z: 380, ViewW: 640, ViewH: 480, MapW: 16384, MapH: 16384}
	cam.Zoom, cam.Scale = camera.ZoomUnit, camera.ViewScaleNative
	cl.SetCamera(cam)

	b := &battleSession{cam: cam, sess: &session.Session{LocalOwner: 1}}
	cur := &frame.Frame{Zones: []frame.TransportZone{{
		Owner: 1, ID: 1,
		LoadX: numeric.FixedFromInt(540), LoadZ: numeric.FixedFromInt(400),
		LoadW: numeric.FixedFromInt(320), LoadH: numeric.FixedFromInt(320),
		DropX: numeric.FixedFromInt(1000), DropZ: numeric.FixedFromInt(400),
		DropW: numeric.FixedFromInt(320), DropH: numeric.FixedFromInt(320),
	}}}

	// RecordFrame starts a fresh recording and returns the list the emit calls
	// append to, so the draw must come after it.
	list := cl.RecordFrame()
	// The hook runs inside the client's world region; the test opens the same
	// one so the fills carry the ground transform with them.
	cl.BeginWorldOverlay()
	b.drawTransportZones(cl, cur)
	cl.EndWorldOverlay()
	trace := &overlayTrace{}
	list.Replay(trace)

	if len(trace.fills) < 8 {
		t.Fatalf("the zone emitted %d fills, want the two outlines and their stipple", len(trace.fills))
	}
	inWorld := 0
	for _, f := range trace.fills {
		if f.inWorld {
			inWorld++
		}
	}
	if inWorld == 0 {
		t.Fatal("every zone fill was recorded outside the world region")
	}
}

// TestTransportZoneSkipsAnAllyTheSeatCannotSee keeps the alliance filter in one
// place: the session publishes every zone, the client draws the ones its seat is
// allied with.
func TestTransportZoneSkipsAnAllyTheSeatCannotSee(t *testing.T) {
	cl, err := client.New(client.Options{Width: 640, Height: 480})
	if err != nil {
		t.Fatalf("client.New: %v", err)
	}
	cam := &camera.Camera{X: 620, Z: 380, ViewW: 640, ViewH: 480, MapW: 16384, MapH: 16384}
	cam.Zoom, cam.Scale = camera.ZoomUnit, camera.ViewScaleNative
	cl.SetCamera(cam)

	b := &battleSession{cam: cam, sess: &session.Session{LocalOwner: 1}}
	foreign := frame.TransportZone{Owner: 2, ID: 1,
		LoadX: numeric.FixedFromInt(540), LoadZ: numeric.FixedFromInt(400),
		LoadW: numeric.FixedFromInt(320), LoadH: numeric.FixedFromInt(320),
		DropX: numeric.FixedFromInt(1000), DropZ: numeric.FixedFromInt(400),
		DropW: numeric.FixedFromInt(320), DropH: numeric.FixedFromInt(320)}

	list := cl.RecordFrame()
	b.drawTransportZones(cl, &frame.Frame{Zones: []frame.TransportZone{foreign}})
	trace := &overlayTrace{}
	list.Replay(trace)
	if len(trace.fills) != 0 {
		t.Fatalf("an enemy zone drew %d fills, want none", len(trace.fills))
	}
}

// TestTransportLoopJoinsAStandingZoneByClick runs the whole join path the way
// the input handler does: a published zone in the committed frame, a carrier
// selected, the pointer inside the load rectangle. A carrier that walks into a
// standing route is what the "pick the unit standing in the load area" entry
// means, and it has to end in a Transport_Loop order rather than in a one-off
// pickup that leaves the carrier parked.
func TestTransportLoopJoinsAStandingZoneByClick(t *testing.T) {
	b, cl, _, _ := resourceFixture(t, false)
	cl.SetSnapshot(b.sess.Snapshot)

	// A carrier is any CanLoad unit; the fixture's builder is the only
	// definition on hand.
	carrierDef := *b.cat.Units["armcons"]
	carrierDef.CanLoad = true
	carrierHandle, err := b.sess.Units.Create(&carrierDef, 0, numeric.FixedFromInt(500), 0, numeric.FixedFromInt(500))
	if err != nil {
		t.Fatalf("create carrier: %v", err)
	}
	carrier := b.sess.Units.Unit(carrierHandle)
	if carrier == nil {
		t.Fatal("the carrier was not registered")
	}
	b.local = testSelection(carrier)

	zone := frame.TransportZone{Owner: 0, ID: 1,
		LoadX: numeric.FixedFromInt(400), LoadZ: numeric.FixedFromInt(400),
		LoadW: numeric.FixedFromInt(320), LoadH: numeric.FixedFromInt(320),
		DropX: numeric.FixedFromInt(1200), DropZ: numeric.FixedFromInt(400),
		DropW: numeric.FixedFromInt(320), DropH: numeric.FixedFromInt(320)}
	tick := uint32(1)
	if last, ok := b.sess.Snapshot.PublishedTick(); ok {
		tick = last + 1
	}
	f := b.sess.Snapshot.BeginWrite()
	f.Units = append(f.Units, frame.UnitView{Slot: carrier.Handle, Owner: 0, AllocationSerial: carrier.AllocationSerial})
	f.Zones = append(f.Zones, zone)
	if err := b.sess.Snapshot.Publish(tick); err != nil {
		t.Fatalf("publish: %v", err)
	}

	p := b.dragProject(cl, orders.ResolvePos{X: numeric.FixedFromInt(560), Z: numeric.FixedFromInt(560)})
	if !b.joinTransportZoneAt(cl, p.X, p.Y, false) {
		t.Fatal("a click inside the load rectangle did not join the zone")
	}
	// The join ends in one order on the carrier's behalf: a Transport_Loop with
	// the zone's own four corners. Reading the submitted commands stops short of
	// a step, which the hand-published fixture frame cannot survive.
	loopID := orders.Lookup("Transport_Loop")
	submitted := 0
	for _, c := range b.sess.PendingHumanCommands() {
		if c.Kind == session.HumanOrder && c.Order.Code == int(loopID) && len(c.Order.Targets) == 4 {
			submitted++
		}
	}
	if submitted == 0 {
		t.Fatalf("no Transport_Loop order was submitted: %+v", b.sess.PendingHumanCommands())
	}
}
