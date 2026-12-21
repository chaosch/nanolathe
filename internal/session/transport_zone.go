package session

import (
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/save"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// The shared transport zone layer (kind 51, command schema version 5). A seat
// draws a load rectangle and a drop rectangle once; the pair stays on the
// ground, visible to every ally, and any carrier can be pointed at it. Unlike
// the map annotations of version 4 a zone is not freehand: it is a named pair
// of areas, and deleting it also stops the traffic running on it.
//
// Nothing here is simulation state: no phase reads it, no checksum covers it,
// and a replayed stream reproduces it exactly because the zones ride the
// command stream.
const (
	// transportZoneMax bounds the layer. One zone is one working route, and a
	// match that carries more than this many live routes is not a match any
	// player can reason about. The bound is a refusal, never an eviction:
	// dropping the oldest zone would stop somebody else's traffic.
	transportZoneMax = 32
)

// transportZoneLayer holds the published zones in publication order.
type transportZoneLayer struct {
	zones []frame.TransportZone
	// next is the identity the next zone receives. Identities are per layer
	// because a delete names (owner, id).
	next uint32
	// restoreZones and restoreRoutes are a load's saved transport record,
	// applied while the restored units come back. They live on the layer rather
	// than on Session so no other file's struct has to change, and they are
	// empty in a battle that was not loaded from a sidecar.
	restoreZones  []save.SidecarTransportZone
	restoreRoutes []save.SidecarTransportRoute
}

// PublishTransportZone registers one route's rectangles from outside the
// command stream, for a session that stages its own actors. A preview shows the
// same pair of areas a player would have drawn with L and U, and the HUD reads
// its boxes from this list, so a scene with a route has its boxes on screen
// from the first frame instead of waiting for a command to be drained.
func (s *Session) PublishTransportZone(load, drop [4]numeric.Fixed) bool {
	if s == nil {
		return false
	}
	before := len(s.zones.zones)
	s.applyTransportZone(HumanTransportZoneCommand{Op: TransportZoneAdd, Load: load, Drop: drop}, s.LocalOwner, s.Clock.GlobalTick)
	return len(s.zones.zones) > before
}

// StartTransportRoute puts one carrier on a route without a command round
// trip. A staged scene has no player to submit the gesture, and its hulls have
// to be working the boxes from the first visible tick; the record pushed here
// is the one the gesture pushes, so both paths run the same handler.
func (s *Session) StartTransportRoute(u *units.Unit, load, drop [4]numeric.Fixed) bool {
	if s == nil || u == nil || u.Dying || u.Def == nil || !u.Def.CanLoad {
		return false
	}
	id := orders.Lookup("Transport_Loop")
	if id == 0 {
		return false
	}
	q := orders.QueueForUnit(u)
	if q == nil {
		s.bindOrderQueue(u)
		q = orders.QueueForUnit(u)
	}
	if q == nil {
		return false
	}
	words := orders.PackTransportLoopWords(load[0], load[1], load[2], load[3],
		drop[0], drop[1], drop[2], drop[3], nil)
	n := orders.NewNodeForOrder(id, 0, load[0], u.Y, load[1], s.Clock.GlobalTick, u.Handle, false)
	n.RetailSubtypeWords32 = words
	q.Push(id, n)
	return true
}

// applyTransportZone adds or removes one zone. It is called from the command
// phase, so tick is the command's settlement tick.
func (s *Session) applyTransportZone(c HumanTransportZoneCommand, issuer uint8, tick uint32) {
	if s == nil {
		return
	}
	switch c.Op {
	case TransportZoneAdd:
		if !transportZoneRectOK(c.Load) || !transportZoneRectOK(c.Drop) {
			return
		}
		if len(s.zones.zones) >= transportZoneMax {
			return
		}
		s.zones.next++
		s.zones.zones = append(s.zones.zones, frame.TransportZone{
			Owner: issuer,
			ID:    s.zones.next,
			LoadX: c.Load[0], LoadZ: c.Load[1], LoadW: c.Load[2], LoadH: c.Load[3],
			DropX: c.Drop[0], DropZ: c.Drop[1], DropW: c.Drop[2], DropH: c.Drop[3],
			Tick: tick,
		})
	case TransportZoneRemove:
		for i := range s.zones.zones {
			z := &s.zones.zones[i]
			if z.ID != c.ID || z.Owner != c.Owner {
				continue
			}
			if !s.InkVisibleTo(z.Owner, issuer) {
				return
			}
			words := orders.PackTransportLoopWords(z.LoadX, z.LoadZ, z.LoadW, z.LoadH,
				z.DropX, z.DropZ, z.DropW, z.DropH, nil)
			s.cancelTransportLoopsOnZone(words)
			s.zones.zones = append(s.zones.zones[:i], s.zones.zones[i+1:]...)
			return
		}
	}
}

// transportZoneRectOK reports whether a rectangle is usable: a positive extent
// in both directions and a far corner that stays inside the fixed-point domain.
// A degenerate box would be a zone no carrier can ever stand in.
//
// The bound is on the corner, never on the absolute position. The world spans
// roughly 32k units in 16.16, so any position limit near the origin would
// refuse every zone drawn anywhere else on the map — which is exactly what a
// limit of one map cell did: the command was accepted, published, and dropped,
// and the route ran with no area drawn around it.
func transportZoneRectOK(r [4]numeric.Fixed) bool {
	if r[2] <= 0 || r[3] <= 0 {
		return false
	}
	const maxFixed = int64(1<<31 - 1)
	if int64(r[0])+int64(r[2]) > maxFixed || int64(r[1])+int64(r[3]) > maxFixed {
		return false
	}
	return true
}

// cancelTransportLoopsOnZone stops the traffic on a zone that is about to be
// deleted. The carrier records carry the same eight rectangle words the zone
// does, so the match needs no bookkeeping on the record and no second command
// from the client: deleting the area stops the routes on it.
func (s *Session) cancelTransportLoopsOnZone(words []uint32) int {
	if s == nil || s.Units == nil {
		return 0
	}
	removed := 0
	for player := 0; player < pool.PlayerCount; player++ {
		start, end, ok := s.Units.SliceForPlayer(player)
		if !ok {
			continue
		}
		for h := start; h <= end; h++ {
			u := s.Units.Unit(pool.Handle(h))
			if u == nil || u.Dying {
				continue
			}
			removed += orders.CancelTransportLoopMatching(u, words)
		}
	}
	return removed
}

// transportZoneFrameStatus publishes the layer. Every zone is published, the
// way the map annotation layer publishes every stroke; a client draws the ones
// its seat is allied with, which is what keeps the rule in one place.
func (s *Session) transportZoneFrameStatus() []frame.TransportZone {
	if s == nil || len(s.zones.zones) == 0 {
		return nil
	}
	return s.zones.zones
}

// transportZoneRecord is the save projection of the layer and of the routes
// running on it. The retail bank cannot carry either: a zone is not a unit and
// a route's rectangle pair lives in the order's subtype words, which the
// writer only fills from a movement goal. Without this record a load came back
// with no area drawn and every carrier stopped on the first arm of its loop.
//
// A route is recorded once per carrier from the first loop record in its
// queue: two records on one carrier are the player queueing the gesture twice,
// and the saved route is the same pair either way.
func (s *Session) transportZoneRecord() ([]save.SidecarTransportZone, []save.SidecarTransportRoute) {
	if s == nil {
		return nil, nil
	}
	var zones []save.SidecarTransportZone
	for _, z := range s.zones.zones {
		zones = append(zones, save.SidecarTransportZone{
			Owner: z.Owner,
			Load:  [4]int32{int32(z.LoadX), int32(z.LoadZ), int32(z.LoadW), int32(z.LoadH)},
			Drop:  [4]int32{int32(z.DropX), int32(z.DropZ), int32(z.DropW), int32(z.DropH)},
		})
	}
	if s.Units == nil {
		return zones, nil
	}
	id := orders.Lookup("Transport_Loop")
	if id == 0 {
		return zones, nil
	}
	var routes []save.SidecarTransportRoute
	for player := 0; player < pool.PlayerCount; player++ {
		start, end, ok := s.Units.SliceForPlayer(player)
		if !ok {
			continue
		}
		for h := start; h <= end; h++ {
			u := s.Units.Unit(pool.Handle(h))
			if u == nil || u.Dying {
				continue
			}
			q := orders.QueueForUnit(u)
			if q == nil {
				continue
			}
			for _, n := range q.Primary() {
				if n == nil || n.ID != id || len(n.RetailSubtypeWords32) < 8 {
					continue
				}
				w := n.RetailSubtypeWords32
				routes = append(routes, save.SidecarTransportRoute{
					Carrier: uint16(u.Handle),
					Owner:   u.Owner,
					Load:    [4]int32{int32(w[0]), int32(w[1]), int32(w[2]), int32(w[3])},
					Drop:    [4]int32{int32(w[4]), int32(w[5]), int32(w[6]), int32(w[7])},
				})
				break
			}
		}
	}
	return zones, routes
}

// restoreTransportZones rebuilds the layer after a load. Identities are handed
// out again from one, in recorded order: a delete names (owner, id), and the
// ids a save carried belonged to the previous session's layer, not this one.
// Rectangles the record cannot use are dropped instead of cancelling the
// whole load: the battle is playable without a route, never with a zone no
// carrier can stand in.
func (s *Session) restoreTransportZones(zones []save.SidecarTransportZone) {
	if s == nil {
		return
	}
	s.zones.zones = nil
	s.zones.next = 0
	for _, z := range zones {
		if len(s.zones.zones) >= transportZoneMax {
			return
		}
		load := [4]numeric.Fixed{numeric.Fixed(z.Load[0]), numeric.Fixed(z.Load[1]), numeric.Fixed(z.Load[2]), numeric.Fixed(z.Load[3])}
		drop := [4]numeric.Fixed{numeric.Fixed(z.Drop[0]), numeric.Fixed(z.Drop[1]), numeric.Fixed(z.Drop[2]), numeric.Fixed(z.Drop[3])}
		if !transportZoneRectOK(load) || !transportZoneRectOK(drop) {
			continue
		}
		s.zones.next++
		s.zones.zones = append(s.zones.zones, frame.TransportZone{
			Owner: z.Owner,
			ID:    s.zones.next,
			LoadX: load[0], LoadZ: load[1], LoadW: load[2], LoadH: load[3],
			DropX: drop[0], DropZ: drop[1], DropW: drop[2], DropH: drop[3],
		})
	}
}

// applyRestoredTransportRoute gives a restored carrier its loop back. The
// retail bank keeps the order id and its phase but not the rectangle pair, so
// the record is either repaired in place or, when the order itself did not
// survive the bank, issued again from the record. Phase, deadline and the
// cached progress are reset either way: the load restarts the leg rather than
// resuming a hand-off whose executor no longer exists.
func (s *Session) applyRestoredTransportRoute(u *units.Unit, stable uint16) bool {
	if s == nil || u == nil || u.Def == nil || !u.Def.CanLoad || len(s.zones.restoreRoutes) == 0 {
		return false
	}
	id := orders.Lookup("Transport_Loop")
	if id == 0 {
		return false
	}
	for _, r := range s.zones.restoreRoutes {
		if r.Carrier != stable {
			continue
		}
		words := orders.PackTransportLoopWords(
			numeric.Fixed(r.Load[0]), numeric.Fixed(r.Load[1]), numeric.Fixed(r.Load[2]), numeric.Fixed(r.Load[3]),
			numeric.Fixed(r.Drop[0]), numeric.Fixed(r.Drop[1]), numeric.Fixed(r.Drop[2]), numeric.Fixed(r.Drop[3]), nil)
		q := orders.QueueForUnit(u)
		if q == nil {
			s.bindOrderQueue(u)
			q = orders.QueueForUnit(u)
		}
		if q == nil {
			return false
		}
		for _, n := range q.Primary() {
			if n == nil || n.ID != id {
				continue
			}
			n.RetailSubtypeWords32 = words
			n.Phase, n.Deadline = 0, 0
			n.CachedX, n.CachedY = 0, 0
			n.GuardX, n.GuardY = 0, 0
			return true
		}
		n := orders.NewNodeForOrder(id, 0, numeric.Fixed(r.Load[0]), u.Y, numeric.Fixed(r.Load[1]), s.Clock.GlobalTick, u.Handle, false)
		n.RetailSubtypeWords32 = words
		if len(u.Attachment.Cargo) != 0 {
			n.Phase = 2 // a saved carrier with a full hold resumes at the drop
		}
		q.Push(id, n)
		return true
	}
	return false
}
