// The route table's sidecar record: the boxes a battle was saved with and the
// carriers working them (docs/DESIGN_TRANSPORT_ROUTES.md §11).
//
// A route is simulation state and the table already serialises everything the
// dispatcher reads [orders.RouteTable.Words], but a retail bank has nowhere to
// put a record the shipping game does not know. It travels in the sidecar
// beside the branch setting instead, as raw JSON the save package does not
// interpret, the way the Modern AI controllers and the Survival director do.
//
// The saved pool slot is the unit's identity across a load: a restored retail
// battle reserves each record's own slot and allocates the body into it, so the
// handle a route names is the handle the restore hands back. A record whose
// slot the bank did not restore keeps its route but loses that member, which is
// the same rule the command layer applies to a stale assignment.

package session

import (
	"encoding/json"
	"fmt"

	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TransportRouteRecord is the sidecar's `routes` value: the identity counter
// the next route would take, and every route in table order.
type TransportRouteRecord struct {
	Next   uint32                      `json:"next,omitempty"`
	Routes []TransportRouteRecordEntry `json:"routes"`
}

// TransportRouteRecordEntry is one route: its identity, owner, both rectangles,
// the round-robin cursor and the carriers working it. The rectangles are the
// four 16.16 words the table stores, kept as raw bits so a save round-trips
// exactly what the dispatcher compares.
type TransportRouteRecordEntry struct {
	ID      uint32                       `json:"id"`
	Owner   uint8                        `json:"owner"`
	Load    [4]int32                     `json:"load"`
	Drop    [4]int32                     `json:"drop"`
	Cursor  uint32                       `json:"cursor,omitempty"`
	Members []TransportRouteRecordMember `json:"members,omitempty"`
}

// TransportRouteRecordMember is one carrier: the pool slot it stood in and the
// allocation sequence it was created with, so a recycled slot is not read as
// the old reservation.
type TransportRouteRecordMember struct {
	Slot uint16 `json:"slot"`
	Seq  uint64 `json:"seq"`
	// Lane is the lamp the carrier worked when the save was written [orders
	// .RouteMember.Lane]. It travels with the member because it is an assignment,
	// not a derivation: a reloaded battle hands every hull back the lamp it
	// stood on, and a carrier that joins afterwards takes a free lamp without
	// moving anyone. An older save has no lane here, reads as unassigned, and
	// the first dispatch pass places that hull once.
	Lane int16 `json:"lane,omitempty"`
}

// RecordTransportRoutes snapshots the table for a save. A battle with no routes
// writes nothing, which is what keeps every earlier save shape unchanged.
func RecordTransportRoutes(s *Session) *TransportRouteRecord {
	if s == nil || s.routes.Len() == 0 {
		return nil
	}
	rec := &TransportRouteRecord{
		Next:   s.routes.NextID(),
		Routes: make([]TransportRouteRecordEntry, 0, s.routes.Len()),
	}
	for i := 0; i < s.routes.Len(); i++ {
		r := s.routes.RouteAt(i)
		if r == nil {
			continue
		}
		e := TransportRouteRecordEntry{
			ID: r.ID, Owner: r.Owner,
			Load: routeRectRecord(r.Load), Drop: routeRectRecord(r.Drop),
			Cursor: r.Cursor,
		}
		for _, m := range r.Members {
			e.Members = append(e.Members, TransportRouteRecordMember{Slot: uint16(m.Handle), Seq: m.AllocSeq, Lane: m.Lane})
		}
		rec.Routes = append(rec.Routes, e)
	}
	return rec
}

// SidecarTransportRoutes reads the sidecar's recorded routes. An absent record
// restores a battle saved before the table was persisted, which is every
// earlier build's save.
func SidecarTransportRoutes(raw json.RawMessage) (*TransportRouteRecord, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var rec TransportRouteRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, fmt.Errorf("nanolathe: save sidecar: transport routes: %w", err)
	}
	return &rec, nil
}

// RestoreTransportRoutes rebuilds the route table a save recorded. A route that
// breaks the table's own limits is refused rather than half-restored; a member
// whose unit the bank did not bring back is dropped, because the route is
// still the player's boxes and the remaining hulls can work it.
//
// The berths are locked here, before the first dispatch tick, so a restored
// battle hands every hull the lamp it stood on when the save was written.
func (s *Session) RestoreTransportRoutes(rec *TransportRouteRecord) error {
	if s == nil || rec == nil || len(rec.Routes) == 0 {
		return nil
	}
	for _, e := range rec.Routes {
		route := orders.TransportRoute{
			ID: e.ID, Owner: e.Owner,
			Load: routeRectFromRecord(e.Load), Drop: routeRectFromRecord(e.Drop),
		}
		if err := s.routes.RestoreRoute(route); err != nil {
			return fmt.Errorf("session: retail restore: transport route %d: %w", e.ID, err)
		}
		for _, m := range e.Members {
			h := pool.Handle(m.Slot)
			if s.Units == nil {
				continue
			}
			u := s.Units.Unit(h)
			if u == nil || u.Dying || u.Owner != e.Owner {
				continue
			}
			// The slot is the identity a save carries, not the allocation
			// serial: a restore hands every body a fresh serial (the checkpoint
			// allocator counts again from zero), so comparing the recorded one
			// matched nothing and the member was dropped on every load -- the
			// route came back with its boxes and not one hull, and a battle
			// loaded from disk never moved again. The current serial is what the
			// per-tick member test reads, so that is what the member records.
			_ = s.routes.Assign(e.ID, orders.RouteMember{Handle: h, AllocSeq: u.AllocationSerial, Lane: m.Lane})
		}
		s.routes.RestoreCursor(e.ID, e.Cursor)
	}
	s.routes.RestoreIDCounter(rec.Next)
	s.routeLockAllBerths()
	return nil
}

// routeRectRecord splits a rectangle into the four bits a save keeps.
func routeRectRecord(r orders.RouteRect) [4]int32 {
	return [4]int32{int32(r.X), int32(r.Z), int32(r.W), int32(r.H)}
}

// routeRectFromRecord is the reader's half: the bits are reinterpreted, never
// rescaled, so a restored box is the box the dispatcher had.
func routeRectFromRecord(w [4]int32) orders.RouteRect {
	return orders.RouteRect{
		X: numeric.Fixed(w[0]), Z: numeric.Fixed(w[1]),
		W: numeric.Fixed(w[2]), H: numeric.Fixed(w[3]),
	}
}
