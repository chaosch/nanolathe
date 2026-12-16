package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/clock"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/save"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// transportCarrierFixture builds a session with one loadable carrier whose
// order queue is bound, which is the least a transport route needs.
func transportCarrierFixture(t *testing.T) (*Session, *units.Unit) {
	t.Helper()
	def := &content.UnitDef{BMCode: 1, MaxDamage: 100, CanLoad: true}
	def.CanonicalKey = "carrier"
	cat := &content.Catalog{Units: map[string]*content.UnitDef{"carrier": def}}
	w := newSessionFixtureWorld(4, cat)
	h, err := w.Create(def, 0, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	u := w.Unit(h)
	if u == nil {
		t.Fatal("fixture carrier missing")
	}
	s := &Session{Units: w, Catalog: cat, LocalOwner: 0, Clock: &clock.State{GlobalTick: 1}}
	s.bindOrderQueue(u)
	return s, u
}

func transportTestWords() []uint32 {
	return orders.PackTransportLoopWords(
		numeric.Fixed(64<<16), numeric.Fixed(96<<16), numeric.Fixed(320<<16), numeric.Fixed(320<<16),
		numeric.Fixed(1600<<16), numeric.Fixed(640<<16), numeric.Fixed(320<<16), numeric.Fixed(320<<16), nil)
}

// TestTransportZoneRecordRoundTrips locks what a save keeps: both rectangles
// bit for bit, per owner, and the layer rebuilt from them. Without this record
// a loaded battle drew no area at all.
func TestTransportZoneRecordRoundTrips(t *testing.T) {
	s, _ := transportCarrierFixture(t)
	s.applyTransportZone(testZoneCommand(0, 640), 1, 10)
	s.applyTransportZone(testZoneCommand(960, 1600), 2, 11)
	zones, _ := s.transportZoneRecord()
	if len(zones) != 2 {
		t.Fatalf("recorded %d zones, want 2", len(zones))
	}
	loaded := &Session{}
	loaded.restoreTransportZones(zones)
	got := loaded.transportZoneFrameStatus()
	if len(got) != 2 {
		t.Fatalf("restored %d zones, want 2", len(got))
	}
	if got[1].Owner != 2 || got[1].LoadX != 960 || got[1].DropX != 1600 || got[1].DropH != 320 {
		t.Fatalf("zone %+v, want the second as drawn", got[1])
	}
	if got[0].ID != 1 || got[1].ID != 2 {
		t.Fatalf("identities %d,%d, want them renumbered from one", got[0].ID, got[1].ID)
	}
}

// TestTransportRouteRecordCarriesTheRectangles: the carrier's loop record is
// what names the route, and the words it holds are the rectangles a load needs.
func TestTransportRouteRecordCarriesTheRectangles(t *testing.T) {
	s, u := transportCarrierFixture(t)
	id := orders.Lookup("Transport_Loop")
	if id == 0 {
		t.Fatal("Transport_Loop is not registered")
	}
	n := orders.NewNodeForOrder(id, 0, 64<<16, u.Y, 96<<16, 1, u.Handle, false)
	n.RetailSubtypeWords32 = transportTestWords()
	orders.QueueForUnit(u).Push(id, n)

	_, routes := s.transportZoneRecord()
	if len(routes) != 1 {
		t.Fatalf("recorded %d routes, want 1", len(routes))
	}
	if routes[0].Carrier != uint16(u.Handle) {
		t.Fatalf("carrier %d, want %d", routes[0].Carrier, u.Handle)
	}
	want := [4]int32{64 << 16, 96 << 16, 320 << 16, 320 << 16}
	if routes[0].Load != want {
		t.Fatalf("load %v, want %v", routes[0].Load, want)
	}
}

// TestRestoredTransportRouteRepairsAStrippedRecord: the retail bank keeps the
// order but not its rectangle pair, so the restored record has no area and the
// handler refuses on its first arm. The save record fills the pair back in and
// restarts the leg.
func TestRestoredTransportRouteRepairsAStrippedRecord(t *testing.T) {
	s, u := transportCarrierFixture(t)
	id := orders.Lookup("Transport_Loop")
	n := orders.NewNodeForOrder(id, 0, 0, u.Y, 0, 1, u.Handle, false)
	n.Phase, n.Deadline = 3, 99
	orders.QueueForUnit(u).Push(id, n)

	s.zones.restoreRoutes = savedTransportRoute(t, u)
	if !s.applyRestoredTransportRoute(u, uint16(u.Handle)) {
		t.Fatal("the route was not repaired")
	}
	head := orders.QueueForUnit(u).Primary()[0]
	if len(head.RetailSubtypeWords32) != 8 {
		t.Fatalf("words %v, want the pair back", head.RetailSubtypeWords32)
	}
	if head.Phase != 0 || head.Deadline != 0 {
		t.Fatalf("phase %d deadline %d, want the leg restarted", head.Phase, head.Deadline)
	}
}

// TestRestoredTransportRouteStartsAtTheDropWhenTheHoldsIsFull: a carrier that
// comes back holding cargo belongs on the drop leg, exactly as one that joins
// a standing route by hand. Sending it to the load box first is what made a
// full hull drive away from its own drop area.
func TestRestoredTransportRouteStartsAtTheDropWhenTheHoldsIsFull(t *testing.T) {
	s, u := transportCarrierFixture(t)
	u.Attachment.Cargo = []pool.Handle{u.Handle + 1}
	s.zones.restoreRoutes = savedTransportRoute(t, u)
	if !s.applyRestoredTransportRoute(u, uint16(u.Handle)) {
		t.Fatal("the route was not issued")
	}
	head := orders.QueueForUnit(u).Primary()[0]
	if head.ID != orders.Lookup("Transport_Loop") {
		t.Fatalf("head %d, want a transport loop", head.ID)
	}
	if head.Phase != 2 {
		t.Fatalf("phase %d, want the drop leg", head.Phase)
	}
}

func savedTransportRoute(t *testing.T, u *units.Unit) []save.SidecarTransportRoute {
	t.Helper()
	return []save.SidecarTransportRoute{{
		Carrier: uint16(u.Handle),
		Owner:   u.Owner,
		Load:    [4]int32{64 << 16, 96 << 16, 320 << 16, 320 << 16},
		Drop:    [4]int32{1600 << 16, 640 << 16, 320 << 16, 320 << 16},
	}}
}
