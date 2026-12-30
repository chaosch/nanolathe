package session

import (
	"encoding/json"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// The route table travels in the sidecar: a load has to keep the boxes the
// player drew and the hulls working them, or every restored battle starts with
// an empty panel and carriers that carry nothing
// (docs/DESIGN_TRANSPORT_ROUTES.md §11).
func TestTransportRoutesRoundTripThroughTheSidecar(t *testing.T) {
	s, carrierDef, _ := dispatchFixture(t)
	member := func(h pool.Handle) orders.RouteMember {
		u := s.Units.Unit(h)
		if u == nil {
			t.Fatalf("unit %v is not in the pool", h)
		}
		return orders.RouteMember{Handle: h, AllocSeq: u.AllocationSerial}
	}
	first, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), 0)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Units.Create(carrierDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(24))
	if err != nil {
		t.Fatal(err)
	}
	load, drop := smallRouteTestBox(0, 0), smallRouteTestBox(32, 0)
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAdd,
		Load: load, Drop: drop, Member: member(first)}, 0, 1)
	id := s.routes.RouteAt(0).ID
	s.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAssign,
		Route: id, Member: member(second)}, 0, 2)

	rec := RecordTransportRoutes(s)
	if rec == nil {
		t.Fatal("a staffed table recorded nothing")
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("marshal routes: %v", err)
	}
	parsed, err := SidecarTransportRoutes(data)
	if err != nil {
		t.Fatalf("read routes back: %v", err)
	}

	dst, dstDef, _ := dispatchFixture(t)
	// The restored bank reserves each record's own slot, so the handles below
	// are the handles the save names.
	if _, err := dst.Units.Create(dstDef, 0, 0, numeric.FixedFromInt(40), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := dst.Units.Create(dstDef, 0, 0, numeric.FixedFromInt(40), numeric.FixedFromInt(24)); err != nil {
		t.Fatal(err)
	}
	if err := dst.RestoreTransportRoutes(parsed); err != nil {
		t.Fatalf("restore routes: %v", err)
	}

	if got := dst.routes.Len(); got != 1 {
		t.Fatalf("restored %d routes, want 1", got)
	}
	r := dst.routes.RouteAt(0)
	if r.ID != id || r.Owner != 0 {
		t.Fatalf("restored route %d owner %d, want %d/0", r.ID, r.Owner, id)
	}
	if !routeSameBoxes(r.Load, load) || !routeSameBoxes(r.Drop, drop) {
		t.Fatalf("restored boxes %v/%v, want %v/%v", r.Load, r.Drop, load, drop)
	}
	if len(r.Members) != 2 || r.Members[0].Handle != first || r.Members[1].Handle != second {
		t.Fatalf("restored members %+v, want %v and %v", r.Members, first, second)
	}
	for i, h := range []pool.Handle{first, second} {
		u := dst.Units.Unit(h)
		if u == nil {
			t.Fatalf("unit %v did not come back", h)
		}
		if r.Members[i].AllocSeq != u.AllocationSerial {
			t.Fatalf("member %v sequence %d, want %d", h, r.Members[i].AllocSeq, u.AllocationSerial)
		}
	}
	// Both ends are measured on the restored battle, so the hulls park where
	// the save had them rather than searching on the first tick.
	for _, h := range []pool.Handle{first, second} {
		for _, dropEnd := range []bool{false, true} {
			if _, marked := dst.routeBerths[routeBerthKey{handle: h, drop: dropEnd}]; !marked {
				t.Fatalf("unit %v has no %v mark after the restore", h, dropEnd)
			}
		}
	}
}

// A route whose carrier the bank did not bring back keeps its boxes and loses
// only that member: the other hulls can still work them.
func TestRestoreTransportRoutesDropsMembersTheBankDidNotKeep(t *testing.T) {
	var s Session
	rec := &TransportRouteRecord{
		Next: 2,
		Routes: []TransportRouteRecordEntry{{
			ID: 1, Owner: 0,
			Load:    routeRectRecord(smallRouteTestBox(0, 0)),
			Drop:    routeRectRecord(smallRouteTestBox(32, 0)),
			Members: []TransportRouteRecordMember{{Slot: 7, Seq: 3}},
		}},
	}
	if err := s.RestoreTransportRoutes(rec); err != nil {
		t.Fatalf("restore routes on a session with no unit view: %v", err)
	}
	r := s.routes.Route(1)
	if r == nil {
		t.Fatal("the route was dropped with its member")
	}
	if len(r.Members) != 0 {
		t.Fatalf("members %+v, want none without a unit view", r.Members)
	}
	if s.routes.NextID() != 2 {
		t.Fatalf("next id %d, want the saved counter 2", s.routes.NextID())
	}
}

// A sidecar without the record is a save from before routes were persisted.
func TestSidecarTransportRoutesAbsentRecord(t *testing.T) {
	rec, err := SidecarTransportRoutes(nil)
	if err != nil || rec != nil {
		t.Fatalf("absent record read as %v, %v", rec, err)
	}
}
