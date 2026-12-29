// The transport route table: the authoritative set of load/drop rectangle pairs
// a player's carriers are shuttling between [DESIGN_TRANSPORT_ROUTES §1].
//
// The table is simulation state. It lives beside the unit pool in the session,
// is covered by the authoritative checksum, and is written by the checkpoint
// and the save. Nothing here scans the world and nothing here depends on a
// clock: the dispatcher asks the table for its routes in ID order and the table
// answers in that same order every time.

package orders

import (
	"errors"

	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// RouteRect is one world-space rectangle in 16.16 fixed point: vertex plus
// extent, the four words a transport record has carried since the first
// implementation and the same four a save stores.
//
// A rectangle is a rectangle, not a list of corners: the dispatcher tests
// membership and the placement owner decides what may stand inside it.
type RouteRect struct {
	X, Z, W, H numeric.Fixed
}

// Empty reports a rectangle with no area. A route refuses one: the pair is what
// makes the route meaningful, so an empty half is a command error rather than a
// degenerate route.
func (r RouteRect) Empty() bool {
	return r.W <= 0 || r.H <= 0
}

// Contains reports whether a world position falls inside the rectangle. The
// vertex is inclusive and the far edge exclusive, so two rectangles that share
// an edge share no cell.
func (r RouteRect) Contains(x, z numeric.Fixed) bool {
	return x >= r.X && x < r.X+r.W && z >= r.Z && z < r.Z+r.H
}

// Near reports whether a point stands within pad of the rectangle, measured
// per axis: a hull six cells across works a box from six cells out, and a
// diagonal corner is no further away than that in either direction.
func (r RouteRect) Near(x, z, pad numeric.Fixed) bool {
	return x >= r.X-pad && x <= r.X+r.W+pad && z >= r.Z-pad && z <= r.Z+r.H+pad
}

// Nearest clamps a point onto the rectangle: the closest spot on the rim to
// where the caller stands, and the caller's own coordinates when it is already
// inside.
func (r RouteRect) Nearest(x, z numeric.Fixed) (numeric.Fixed, numeric.Fixed) {
	if x < r.X {
		x = r.X
	} else if x > r.X+r.W {
		x = r.X + r.W
	}
	if z < r.Z {
		z = r.Z
	} else if z > r.Z+r.H {
		z = r.Z + r.H
	}
	return x, z
}

// Center is the anchor the landing-cell order measures from.
func (r RouteRect) Center() (x, z numeric.Fixed) {
	return r.X + numeric.Fixed(int64(r.W)/2), r.Z + numeric.Fixed(int64(r.H)/2)
}

// RouteMember names one carrier. The pool handle alone is not an identity: a
// freed slot handed to a new unit would otherwise inherit the old reservation
// and the old place in the round-robin, so the allocation sequence the unit was
// created with travels with the handle [DESIGN_TRANSPORT_ROUTES §1].
//
// AllocSeq is 64-bit because units.World's AllocationSerial is: narrowing it
// here would let two units that differ only above bit 31 read as the same
// member, which is precisely the confusion the sequence exists to prevent.
type RouteMember struct {
	Handle   pool.Handle
	AllocSeq uint64
	// Lane is the lamp the dispatcher settled this carrier on when it joined the
	// route, stored as k+1 so the zero value means "no lamp yet" and a member
	// built by any older caller still reads as one the dispatcher must place.
	//
	// It is assigned once and then read back, never recomputed: the lamps of a
	// box pair are fixed points [session.NumberedLanes], and a carrier that is
	// already working one of them does not move when a mate joins, dies or is
	// taken off the route. Recomputing the lane from the roster on every tick is
	// what made a hull switch lamps mid-approach -- and every switch is a fresh
	// order on a carrier that was already on its way.
	Lane int16
}

// LaneIndex is the lamp this carrier was assigned, or -1 when it has none yet.
func (m RouteMember) LaneIndex() int {
	if m.Lane <= 0 {
		return -1
	}
	return int(m.Lane) - 1
}

// SetLane stores a lamp assignment; a negative index clears it.
func (m *RouteMember) SetLane(k int) {
	if k < 0 {
		m.Lane = 0
		return
	}
	m.Lane = int16(k + 1)
}

// TransportRoute is one route. ID never repeats within a battle, so a stale
// command or a stale save reference cannot be read as a new route. Cursor is
// the round-robin position among Members: the next dispatch pass starts there
// and moves forward, which is what keeps a low-ID route from starving a
// neighbour whose load rectangle overlaps it.
type TransportRoute struct {
	ID      uint32
	Owner   uint8
	Load    RouteRect
	Drop    RouteRect
	Members []RouteMember
	Cursor  uint32
}

// Limits. A battle cannot be made to allocate an unbounded table by a command
// stream, and a corrupt save cannot make a load allocate one either.
const (
	// RouteMaxRoutes bounds the table: eight seats times the eight routes one
	// seat may hold, so a full house can never take another seat's room. The
	// per-seat bound below is what actually stops a player; this one only
	// caps the allocation a command stream or a save can ask for.
	RouteMaxRoutes = 64
	// RouteMaxPerOwner bounds one seat's routes. One pair of boxes is one
	// route, and the panel lists eight of them, so a seat uses its whole list
	// without touching another seat's share.
	RouteMaxPerOwner = 8
	// RouteMembersMax bounds one route's member list. A hull list longer than
	// this is not a route, it is a second army.
	RouteMembersMax = 16
	// routeFirstID is the first identity the table hands out. Zero is the
	// absent route in every command and every save record.
	routeFirstID uint32 = 1
)

// Route errors. The dispatcher treats every one of them as "the command did
// nothing", and the command layer surfaces the text where the player is
// looking.
var (
	ErrRouteLimit      = errors.New("orders: the route table is full")
	ErrRouteUnknown    = errors.New("orders: no such route")
	ErrRouteRect       = errors.New("orders: a route needs two rectangles with area")
	ErrRouteMemberFull = errors.New("orders: the route has no free member slot")
)

// RouteTable is the authoritative route set, ordered by ascending ID. The order
// is the dispatch order and it is also the save order: neither may depend on
// allocation address, map iteration or insertion accident.
type RouteTable struct {
	routes []TransportRoute
	nextID uint32
}

// Len is the number of routes.
func (t *RouteTable) Len() int { return len(t.routes) }

// NextID is the identity the next Create will hand out. It is saved, because a
// restored battle must not reuse an ID a recording still refers to.
func (t *RouteTable) NextID() uint32 {
	if t.nextID < routeFirstID {
		return routeFirstID
	}
	return t.nextID
}

// RestoreIDCounter puts the counter back from a save. Identities already in the
// table are kept as they are; a counter at or below them is lifted past the
// highest one, so a hand-edited save cannot make the next Create collide.
func (t *RouteTable) RestoreIDCounter(next uint32) {
	if next < routeFirstID {
		next = routeFirstID
	}
	for i := range t.routes {
		if t.routes[i].ID >= next {
			next = t.routes[i].ID + 1
		}
	}
	t.nextID = next
}

// Create adds a route and returns its identity. The rectangles are validated
// here rather than at dispatch: a route with an empty half would spin forever
// looking for a candidate or a cell that cannot exist.
func (t *RouteTable) Create(owner uint8, load, drop RouteRect) (uint32, error) {
	if load.Empty() || drop.Empty() {
		return 0, ErrRouteRect
	}
	if len(t.routes) >= RouteMaxRoutes || t.countOwned(owner) >= RouteMaxPerOwner {
		return 0, ErrRouteLimit
	}
	if t.nextID < routeFirstID {
		t.nextID = routeFirstID
	}
	r := TransportRoute{ID: t.nextID, Owner: owner, Load: load, Drop: drop}
	t.nextID++
	t.routes = append(t.routes, r)
	return r.ID, nil
}

// Remove deletes a route and stops its dispatch. Cargo already aboard stays
// aboard: the table owns no cargo, so there is nothing here to drop
// [DESIGN_TRANSPORT_ROUTES §9].
func (t *RouteTable) Remove(id uint32) bool {
	for i := range t.routes {
		if t.routes[i].ID != id {
			continue
		}
		// Copy down instead of swapping the last route into the hole: the
		// slice order is the dispatch order, and a swap would reorder two
		// unrelated routes on a delete.
		copy(t.routes[i:], t.routes[i+1:])
		t.routes = t.routes[:len(t.routes)-1]
		return true
	}
	return false
}

// Route is the route with this identity, or nil. The returned pointer is only
// valid until the next mutation of the table.
func (t *RouteTable) Route(id uint32) *TransportRoute {
	for i := range t.routes {
		if t.routes[i].ID == id {
			return &t.routes[i]
		}
	}
	return nil
}

// RouteAt is the route at index i of the dispatch order, or nil past the end.
// It exists alongside Each so a caller on an allocation budget (the checksum)
// can walk the table without a callback.
func (t *RouteTable) RouteAt(i int) *TransportRoute {
	if i < 0 || i >= len(t.routes) {
		return nil
	}
	return &t.routes[i]
}

// Touched reports whether the table has ever held a route. The checksum uses
// it so a battle that never draws a route keeps the checksum it had: the
// transport columns are covered only once transport is actually in play, and
// from then on the counter keeps covering it even after every route is deleted.
func (t *RouteTable) Touched() bool {
	return len(t.routes) > 0 || t.nextID > routeFirstID
}

// Header is the counter and the route count, the first two words of Words.
func (t *RouteTable) Header() (nextID, count uint32) {
	return t.NextID(), uint32(len(t.routes))
}

// Each visits routes in ascending ID. A false return stops the walk. The
// dispatcher uses this and nothing else, so "visit order" has one definition.
func (t *RouteTable) Each(fn func(*TransportRoute) bool) {
	for i := range t.routes {
		if !fn(&t.routes[i]) {
			return
		}
	}
}

// SetRectangles replaces both rectangles of a route. A move wakes the route:
// the dispatcher recomputes its candidates and its cells from the new pair.
func (t *RouteTable) SetRectangles(id uint32, load, drop RouteRect) error {
	if load.Empty() || drop.Empty() {
		return ErrRouteRect
	}
	r := t.Route(id)
	if r == nil {
		return ErrRouteUnknown
	}
	r.Load, r.Drop = load, drop
	return nil
}

// Assign puts a carrier on a route. A member already on the route is a no-op; a
// member whose handle is present under a different allocation sequence replaces
// the stale entry, because that is exactly the case of a pool slot handed to a
// new unit.
func (t *RouteTable) Assign(id uint32, m RouteMember) error {
	r := t.Route(id)
	if r == nil {
		return ErrRouteUnknown
	}
	for i := range r.Members {
		if r.Members[i].Handle != m.Handle {
			continue
		}
		if r.Members[i].AllocSeq == m.AllocSeq {
			return nil
		}
		r.Members[i].AllocSeq = m.AllocSeq
		// A recycled slot is a new body: the lamp is handed out again.
		r.Members[i].Lane = m.Lane
		return nil
	}
	if len(r.Members) >= RouteMembersMax {
		return ErrRouteMemberFull
	}
	// A unit belongs to one route at a time. A new assignment takes it away from
	// whatever route held it, so two routes never pull one carrier in opposite
	// directions -- the newer order is the player's latest intent.
	for j := 0; j < len(t.routes); j++ {
		other := &t.routes[j]
		if other.ID == r.ID {
			continue
		}
		for i := range other.Members {
			if other.Members[i].Handle != m.Handle || other.Members[i].AllocSeq != m.AllocSeq {
				continue
			}
			copy(other.Members[i:], other.Members[i+1:])
			other.Members = other.Members[:len(other.Members)-1]
			if len(other.Members) == 0 {
				other.Cursor = 0
			} else {
				other.Cursor %= uint32(len(other.Members))
			}
			break
		}
	}
	r.Members = append(r.Members, m)
	return nil
}

// Unassign removes one member, matched by handle and allocation sequence. A
// handle whose sequence differs is left alone: that slot now holds a different
// unit and the command was about the old one.
func (t *RouteTable) Unassign(id uint32, h pool.Handle, allocSeq uint64) bool {
	r := t.Route(id)
	if r == nil {
		return false
	}
	for i := range r.Members {
		if r.Members[i].Handle != h || r.Members[i].AllocSeq != allocSeq {
			continue
		}
		copy(r.Members[i:], r.Members[i+1:])
		r.Members = r.Members[:len(r.Members)-1]
		if len(r.Members) == 0 {
			r.Cursor = 0
		} else {
			r.Cursor %= uint32(len(r.Members))
		}
		return true
	}
	return false
}

// HasMember reports whether the carrier is on the route under that sequence.
func (t *RouteTable) HasMember(id uint32, h pool.Handle, allocSeq uint64) bool {
	r := t.Route(id)
	if r == nil {
		return false
	}
	for i := range r.Members {
		if r.Members[i].Handle == h && r.Members[i].AllocSeq == allocSeq {
			return true
		}
	}
	return false
}

// DropMembers removes every member the predicate rejects and reports how many
// went. Death, capture, a change of owner and a recycled pool slot all reach
// here: the route keeps no reservation for a unit that is no longer the unit it
// was assigned.
func (t *RouteTable) DropMembers(keep func(RouteMember) bool) int {
	dropped := 0
	for i := range t.routes {
		r := &t.routes[i]
		out := r.Members[:0]
		for _, m := range r.Members {
			if keep(m) {
				out = append(out, m)
			} else {
				dropped++
			}
		}
		// The reslice keeps the relative order of the survivors, so the
		// round-robin slots shift only by the members that actually left.
		r.Members = out
		if len(r.Members) == 0 {
			r.Cursor = 0
		} else {
			r.Cursor %= uint32(len(r.Members))
		}
	}
	return dropped
}

// NextMember returns the member the round-robin should try now and advances the
// cursor past it. It answers false only for a route with no members.
//
// The cursor advances even when the caller cannot use the member: every member
// gets its turn in slot order, which is what makes the schedule independent of
// how many loop passes happened to be cheap.
func (t *RouteTable) NextMember(id uint32) (RouteMember, bool) {
	r := t.Route(id)
	if r == nil || len(r.Members) == 0 {
		return RouteMember{}, false
	}
	slot := int(r.Cursor % uint32(len(r.Members)))
	m := r.Members[slot]
	r.Cursor = uint32((slot + 1) % len(r.Members))
	return m, true
}

// countOwned is how many routes one seat holds. The per-seat bound is checked
// against this rather than against the table length, so a seat that fills its
// list cannot be pushed out by the others filling theirs.
func (t *RouteTable) countOwned(owner uint8) int {
	count := 0
	for i := range t.routes {
		if t.routes[i].Owner == owner {
			count++
		}
	}
	return count
}

// Words appends the table to dst in a fixed order, for the authoritative
// checksum and for the save: the identity counter, the route count, and then
// per route the identity, owner, both rectangles, the cursor and the member
// list with its sequences. Everything the dispatcher reads is here, so two
// clients that disagree about a cursor disagree about the checksum.
func (t *RouteTable) Words(dst []uint32) []uint32 {
	dst = append(dst, t.NextID(), uint32(len(t.routes)))
	for i := range t.routes {
		r := &t.routes[i]
		dst = append(dst, r.ID, uint32(r.Owner), r.Cursor, uint32(len(r.Members)))
		dst = append(dst, routeRectWords(r.Load)...)
		dst = append(dst, routeRectWords(r.Drop)...)
		for _, m := range r.Members {
			dst = append(dst, uint32(m.Handle), uint32(m.AllocSeq), uint32(m.AllocSeq>>32), uint32(m.Lane))
		}
	}
	return dst
}

// RestoreCursor puts a route's round-robin position back from a save. The
// reader keeps the word the writer had, clamped to the member list the restore
// actually kept, so a hand-edited file cannot index past it.
func (t *RouteTable) RestoreCursor(id, cursor uint32) bool {
	r := t.Route(id)
	if r == nil {
		return false
	}
	if len(r.Members) == 0 {
		r.Cursor = 0
		return true
	}
	r.Cursor = cursor % uint32(len(r.Members))
	return true
}

// RestoreRoute appends a route read back from a save, keeping the identity it
// was saved with. Members arrive separately through Assign, so a save whose
// member list names a unit the bank did not restore simply has fewer members.
func (t *RouteTable) RestoreRoute(r TransportRoute) error {
	if len(t.routes) >= RouteMaxRoutes || t.countOwned(r.Owner) >= RouteMaxPerOwner {
		return ErrRouteLimit
	}
	if r.ID == 0 {
		return ErrRouteUnknown
	}
	if r.Load.Empty() || r.Drop.Empty() {
		return ErrRouteRect
	}
	if t.Route(r.ID) != nil {
		return ErrRouteUnknown
	}
	r.Members = nil
	r.Cursor = 0
	t.routes = append(t.routes, r)
	// Keep ascending order without trusting the order the file listed them in.
	for i := len(t.routes) - 1; i > 0 && t.routes[i].ID < t.routes[i-1].ID; i-- {
		t.routes[i], t.routes[i-1] = t.routes[i-1], t.routes[i]
	}
	if r.ID >= t.nextID {
		t.nextID = r.ID + 1
	}
	return nil
}

// routeRectWords splits a rectangle into the four 32-bit words a checksum and a
// save both consume. The conversion is a reinterpretation, not an arithmetic
// step: a checksum must see the same bits the dispatcher compares.
func routeRectWords(r RouteRect) []uint32 {
	return []uint32{
		uint32(int32(r.X)), uint32(int32(r.Z)),
		uint32(int32(r.W)), uint32(int32(r.H)),
	}
}
