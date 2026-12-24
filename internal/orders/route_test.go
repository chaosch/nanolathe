package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

func routeTestRect(x, z, w, h int32) RouteRect {
	return RouteRect{
		X: numeric.Fixed(int64(x) << 16), Z: numeric.Fixed(int64(z) << 16),
		W: numeric.Fixed(int64(w) << 16), H: numeric.Fixed(int64(h) << 16),
	}
}

// The identity counter is the contract a save and a recording lean on: an ID is
// never handed out twice, so a stale reference cannot be read as a new route.
func TestRouteIDsAreNeverReused(t *testing.T) {
	var tbl RouteTable
	first, err := tbl.Create(0, routeTestRect(0, 0, 64, 64), routeTestRect(128, 0, 64, 64))
	if err != nil || first == 0 {
		t.Fatalf("create: %d %v", first, err)
	}
	if !tbl.Remove(first) {
		t.Fatal("remove refused its own route")
	}
	second, err := tbl.Create(0, routeTestRect(0, 0, 64, 64), routeTestRect(128, 0, 64, 64))
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatalf("the counter reused %d after a delete", first)
	}
	// A restored counter below a live route is lifted past it rather than
	// trusted: a hand-edited save must not make the next create collide.
	tbl.RestoreIDCounter(1)
	if got := tbl.NextID(); got <= second {
		t.Fatalf("counter reads %d after restore, want past %d", got, second)
	}
}

// Deleting keeps the ascent: dispatch order is ID order, so a delete must never
// move an unrelated route in front of another.
func TestDeleteKeepsAscendingOrder(t *testing.T) {
	var tbl RouteTable
	load, drop := routeTestRect(0, 0, 64, 64), routeTestRect(128, 0, 64, 64)
	var ids []uint32
	for i := 0; i < 4; i++ {
		id, err := tbl.Create(uint8(i), load, drop)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if !tbl.Remove(ids[1]) {
		t.Fatal("remove refused")
	}
	var seen []uint32
	tbl.Each(func(r *TransportRoute) bool {
		seen = append(seen, r.ID)
		return true
	})
	want := []uint32{ids[0], ids[2], ids[3]}
	if len(seen) != len(want) {
		t.Fatalf("walk saw %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("walk order %v, want %v", seen, want)
		}
	}
}

// A pool slot handed to a new unit is a different member: the assignment
// sequence is what tells them apart, and the stale entry is replaced in place
// rather than joined by a second one.
func TestAssignDistinguishesAllocationSequence(t *testing.T) {
	var tbl RouteTable
	id, err := tbl.Create(1, routeTestRect(0, 0, 64, 64), routeTestRect(128, 0, 64, 64))
	if err != nil {
		t.Fatal(err)
	}
	old := RouteMember{Handle: pool.Handle(7), AllocSeq: 100}
	if err := tbl.Assign(id, old); err != nil {
		t.Fatal(err)
	}
	fresh := RouteMember{Handle: pool.Handle(7), AllocSeq: 101}
	if err := tbl.Assign(id, fresh); err != nil {
		t.Fatal(err)
	}
	r := tbl.Route(id)
	if len(r.Members) != 1 || r.Members[0] != fresh {
		t.Fatalf("members %+v, want the new sequence only", r.Members)
	}
	if tbl.HasMember(id, old.Handle, old.AllocSeq) {
		t.Fatal("the stale sequence still reads as a member")
	}
	// Unassigning the old sequence leaves the live one alone.
	if tbl.Unassign(id, old.Handle, old.AllocSeq) {
		t.Fatal("unassign matched a stale sequence")
	}
	if !tbl.HasMember(id, fresh.Handle, fresh.AllocSeq) {
		t.Fatal("unassign of the stale sequence removed the live member")
	}
}

// Death, capture and a recycled slot all arrive as a predicate; the survivors
// keep their relative order so the round-robin only shifts by what left.
func TestDropMembersKeepsSurvivorOrder(t *testing.T) {
	var tbl RouteTable
	id, err := tbl.Create(1, routeTestRect(0, 0, 64, 64), routeTestRect(128, 0, 64, 64))
	if err != nil {
		t.Fatal(err)
	}
	for seq := uint64(1); seq <= 4; seq++ {
		if err := tbl.Assign(id, RouteMember{Handle: pool.Handle(seq), AllocSeq: seq * 10}); err != nil {
			t.Fatal(err)
		}
	}
	dropped := tbl.DropMembers(func(m RouteMember) bool { return m.AllocSeq != 20 })
	if dropped != 1 {
		t.Fatalf("dropped %d, want 1", dropped)
	}
	r := tbl.Route(id)
	want := []uint64{10, 30, 40}
	if len(r.Members) != len(want) {
		t.Fatalf("members %+v", r.Members)
	}
	for i, seq := range want {
		if r.Members[i].AllocSeq != seq {
			t.Fatalf("member %d is %d, want %d", i, r.Members[i].AllocSeq, seq)
		}
	}
}

// The round-robin visits every slot in order and comes back around: that is
// what keeps two overlapping load rectangles from starving each other.
func TestNextMemberRotatesInSlotOrder(t *testing.T) {
	var tbl RouteTable
	id, err := tbl.Create(1, routeTestRect(0, 0, 64, 64), routeTestRect(128, 0, 64, 64))
	if err != nil {
		t.Fatal(err)
	}
	for seq := uint64(1); seq <= 3; seq++ {
		if err := tbl.Assign(id, RouteMember{Handle: pool.Handle(seq), AllocSeq: seq}); err != nil {
			t.Fatal(err)
		}
	}
	var seen []uint64
	for i := 0; i < 5; i++ {
		m, ok := tbl.NextMember(id)
		if !ok {
			t.Fatal("no member")
		}
		seen = append(seen, m.AllocSeq)
	}
	want := []uint64{1, 2, 3, 1, 2}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("rotation %v, want %v", seen, want)
		}
	}
	// A member leaving shrinks the ring under a cursor that is now out of range.
	if !tbl.Unassign(id, pool.Handle(2), 2) {
		t.Fatal("unassign refused")
	}
	if r := tbl.Route(id); r.Cursor >= uint32(len(r.Members)) {
		t.Fatalf("cursor %d out of range for %d members", r.Cursor, len(r.Members))
	}
}

// The checksum words must be a function of the table alone, in one order, and
// must move when anything the dispatcher reads moves.
func TestRouteWordsAreStableAndComplete(t *testing.T) {
	build := func() *RouteTable {
		var tbl RouteTable
		id, err := tbl.Create(2, routeTestRect(0, 0, 64, 64), routeTestRect(128, 0, 64, 64))
		if err != nil {
			t.Fatal(err)
		}
		if err := tbl.Assign(id, RouteMember{Handle: pool.Handle(3), AllocSeq: 9}); err != nil {
			t.Fatal(err)
		}
		return &tbl
	}
	a, b := build(), build()
	if got, want := a.Words(nil), b.Words(nil); len(got) != len(want) {
		t.Fatalf("word counts %d and %d", len(got), len(want))
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("word %d is %d, want %d", i, got[i], want[i])
			}
		}
	}
	// The cursor is dispatched state, so it has to be visible to the checksum.
	c := build()
	c.routes[0].Cursor = 1
	if stringOf(c.Words(nil)) == stringOf(b.Words(nil)) {
		t.Fatal("the cursor does not reach the checksum words")
	}
}

func stringOf(words []uint32) string {
	buf := make([]byte, 0, len(words)*4)
	for _, w := range words {
		buf = append(buf, byte(w), byte(w>>8), byte(w>>16), byte(w>>24))
	}
	return string(buf)
}

// The table refuses what it cannot run: an empty rectangle, an unknown ID, and
// a member list past its bound.
func TestRouteRefusals(t *testing.T) {
	var tbl RouteTable
	if _, err := tbl.Create(0, RouteRect{}, routeTestRect(0, 0, 8, 8)); err != ErrRouteRect {
		t.Fatalf("empty load answered %v", err)
	}
	if err := tbl.SetRectangles(99, routeTestRect(0, 0, 8, 8), routeTestRect(0, 0, 8, 8)); err != ErrRouteUnknown {
		t.Fatalf("unknown route answered %v", err)
	}
	id, err := tbl.Create(0, routeTestRect(0, 0, 8, 8), routeTestRect(16, 0, 8, 8))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < RouteMembersMax; i++ {
		if err := tbl.Assign(id, RouteMember{Handle: pool.Handle(i + 1), AllocSeq: uint64(i + 1)}); err != nil {
			t.Fatalf("member %d: %v", i, err)
		}
	}
	if err := tbl.Assign(id, RouteMember{Handle: pool.Handle(200), AllocSeq: 200}); err != ErrRouteMemberFull {
		t.Fatalf("overflow answered %v", err)
	}
}

// A rectangle is half-open, so two boxes that share an edge share no cell.
func TestRouteRectMembershipIsHalfOpen(t *testing.T) {
	r := routeTestRect(10, 10, 20, 20)
	if !r.Contains(numeric.Fixed(10<<16), numeric.Fixed(10<<16)) {
		t.Fatal("the vertex is outside its own rectangle")
	}
	if r.Contains(numeric.Fixed(30<<16), numeric.Fixed(20<<16)) {
		t.Fatal("the far edge is inside the rectangle")
	}
	if r.Empty() {
		t.Fatal("a sized rectangle reads empty")
	}
}
