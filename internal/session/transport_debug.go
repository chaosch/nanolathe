package session

// What each carrier of each route is doing right now, for the "+lrq" line in the
// message column. Read-only on purpose: a route that stands still has to be
// reported, not guessed at, and the guesses cost three rounds of patches.

import (
	"fmt"
	"strings"

	"github.com/nanolathe-gg/nanolathe/internal/orders"
)

// routeDebugMoveName is the queue head's order name, or "-" when the queue is
// empty. Numeric ids are unreadable in a message line.
func routeDebugMoveName(q *orders.Queue, id orders.ID) string {
	switch id {
	case orders.Lookup("Move_Ground"):
		return "Move"
	case orders.Lookup("VTOL_Move"):
		return "VTOLMove"
	case orders.Lookup(routePickupOrder):
		return "Pickup"
	}
	if q != nil && q.LenPrimary() == 0 {
		return "-"
	}
	return fmt.Sprintf("#%d", id)
}

// RouteDebugLines describes every route's members in one line each, in cells:
//
//	R3 #12 @(210,340) ld=2 slot=1/2 mark=(224,352) q=Move(224,352) auto
//	goal=1 path=0 unreach=0 stall=4
//
// "mark" is the berth the route gave the carrier at the end it is working,
// "q" the head of its primary queue with that record's goal, "goal"/"path" what
// the mover itself holds, "unreach" whether the mark was refused once, "stall"
// how many ticks it has stood still on that head. An empty list means no route
// stands in this battle.
func (s *Session) RouteDebugLines() []string {
	if s == nil || s.Units == nil {
		return nil
	}
	cell := func(v int64) int64 { return v >> 20 }
	out := make([]string, 0, 8)
	s.routes.Each(func(r *orders.TransportRoute) bool {
		if r == nil {
			return true
		}
		for i := range r.Members {
			m := r.Members[i]
			u := s.Units.Unit(m.Handle)
			if u == nil {
				continue
			}
			var b strings.Builder
			fmt.Fprintf(&b, "R%d #%d @(%d,%d) ld=%d slot=%d/%d",
				r.ID, uint32(m.Handle), cell(int64(u.X)), cell(int64(u.Z)),
				len(u.Attachment.Cargo), i, len(r.Members))
			q := orders.QueueForUnit(u)
			// One mark decides this line: the end the carrier is heading for. A
			// hull with a hold goes to the drop, an empty one to the load.
			drop := len(u.Attachment.Cargo) > 0
			box := r.Drop
			if !drop {
				box = r.Load
			}
			if x, z, ok := s.routeEdgeBerth(r, u, box, routeSlot{index: i, total: len(r.Members)}); ok {
				fmt.Fprintf(&b, " mark=(%d,%d)", cell(int64(x)), cell(int64(z)))
			} else {
				b.WriteString(" mark=-")
			}
			key := routeBerthKey{handle: u.Handle, drop: drop}
			if s.routeUnreach[key] {
				b.WriteString(" unreach=1")
			}
			if q != nil && q.LenPrimary() > 0 {
				n := q.Head()
				if n != nil {
					fmt.Fprintf(&b, " q=%s(%d,%d)",
						routeDebugMoveName(q, n.ID), cell(int64(n.GoalX)), cell(int64(n.GoalZ)))
					if q.HeadIsAuto() {
						b.WriteString(" auto")
					}
				}
			} else {
				b.WriteString(" q=-")
			}
			goal, path := 0, 0
			if s.Movement != nil {
				if s.Movement.HasBoundGroundGoal(u.Handle) {
					goal = 1
				}
				if s.Movement.HasPathRequest(u.Handle) {
					path = 1
				}
			}
			fmt.Fprintf(&b, " goal=%d path=%d", goal, path)
			if st, ok := s.routeStall[u.Handle]; ok {
				fmt.Fprintf(&b, " stall=%d", s.routeLogTick-st.tick)
			}
			out = append(out, b.String())
			if len(out) >= 12 {
				return false
			}
		}
		return len(out) < 12
	})
	return out
}