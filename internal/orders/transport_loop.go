// The two-rectangle transport loop [04 R-AIR-01 §9, Nanolathe extension].
//
// Transport_Loop is not a retail order. It lets a carrier shuttle between a
// pickup rectangle and a drop rectangle until the command is cancelled: scan
// the pickup area for a loadable unit, hand the pickup to the retail
// Ground_Pickup/VTOL_Pickup executor, wait for the attach, fly to the drop
// area, hand the unload to Ground_Unload/VTOL_Unload, and start over.
//
// The record carries both rectangles and its candidate list in
// RetailSubtypeWords32, which the checkpoint codec already preserves:
//
//	[0..3]  pickup rect: vertex X, vertex Z, width, height   (numeric.Fixed bits)
//	[4..7]  drop rect:   vertex X, vertex Z, width, height   (numeric.Fixed bits)
//	[8..]   candidate unit handles, one per word (low 16 bits)
//
// The pickup area is rescanned from the simulation side through the queue
// binding's unit-in-radius walk, so a unit that walks into the rectangle after
// the gesture is picked up like any other. The stored candidate list is the
// fallback for a queue with no world adapter bound (headless tests).
//
// An empty rectangle is not an error: the record parks and rescans every
// transportLoopRescanMin..Max ticks, which is what lets a loop outlive the
// units it was drawn around.

package orders

import (
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// transportLoopRect is one axis-aligned rectangle in world cells.
type transportLoopRect struct {
	X, Z, W, H numeric.Fixed
}

// transportLoopWords is the fixed prologue of RetailSubtypeWords32.
const transportLoopWords = 8

// transportLoopRects decodes the two rectangles the record carries.
func transportLoopRects(n *Node) (pickup, drop transportLoopRect, ok bool) {
	if n == nil || len(n.RetailSubtypeWords32) < transportLoopWords {
		return transportLoopRect{}, transportLoopRect{}, false
	}
	w := n.RetailSubtypeWords32
	read := func(base int) transportLoopRect {
		return transportLoopRect{
			X: numeric.Fixed(int32(w[base+0])),
			Z: numeric.Fixed(int32(w[base+1])),
			W: numeric.Fixed(int32(w[base+2])),
			H: numeric.Fixed(int32(w[base+3])),
		}
	}
	return read(0), read(4), true
}

// PackTransportLoopWords is the issuing side's encoder: two rectangles plus
// the candidate handles, in the layout transportLoopRects reads.
func PackTransportLoopWords(pickupX, pickupZ, pickupW, pickupH, dropX, dropZ, dropW, dropH numeric.Fixed, candidates []pool.Handle) []uint32 {
	out := make([]uint32, transportLoopWords, transportLoopWords+len(candidates))
	out[0] = uint32(int32(pickupX))
	out[1] = uint32(int32(pickupZ))
	out[2] = uint32(int32(pickupW))
	out[3] = uint32(int32(pickupH))
	out[4] = uint32(int32(dropX))
	out[5] = uint32(int32(dropZ))
	out[6] = uint32(int32(dropW))
	out[7] = uint32(int32(dropH))
	for _, h := range candidates {
		out = append(out, uint32(h))
	}
	return out
}

// inside reports whether a position falls inside the rectangle.
func (r transportLoopRect) inside(x, z numeric.Fixed) bool {
	return x >= r.X && x <= r.X+r.W && z >= r.Z && z <= r.Z+r.H
}

// center is the drop anchor the unload executor receives.
func (r transportLoopRect) center() (numeric.Fixed, numeric.Fixed) {
	return r.X + r.W/2, r.Z + r.H/2
}

// transportLoopClaims collects the cargo handles other loops of the same
// player have already reserved. Reservation is the loop record's
// RetailSubtypeUnitA: it is checkpointed with the record, and unlike Node.
// Target it is not an observed reference, so the target-removed walk does not
// disturb the loop when a candidate dies.
func transportLoopClaims(qb *QueueBinding, self *units.Unit) map[pool.Handle]struct{} {
	out := make(map[pool.Handle]struct{})
	if qb == nil || qb.World == nil || self == nil {
		return out
	}
	walk := qb.World.ForEachUnitHook()
	if walk == nil {
		return out
	}
	loopID := Lookup("Transport_Loop")
	if loopID == 0 {
		return out
	}
	walk(func(_ pool.Handle, other *units.Unit) bool {
		if other == nil || other == self || other.Owner != self.Owner {
			return true
		}
		q := QueueOfUnit(other)
		if q == nil {
			return true
		}
		for i := range q.primary {
			rec := q.primary[i]
			if rec.ID == loopID && rec.RetailSubtypeUnitA != 0 {
				out[rec.RetailSubtypeUnitA] = struct{}{}
			}
		}
		return true
	})
	return out
}

// transportLoopScan walks the live world inside the pickup rectangle and
// returns the nearest admissible candidate. The walk is the spatial-sector
// adapter's unit-in-radius callback with the rectangle's circumscribed
// circle, then the exact rectangle test; it runs once per rescan, not per
// tick, so a full walk here costs nothing the economy does not already pay.
//
// When no world adapter is installed (headless order tests, or a queue that
// was never bound) the record's captured candidate snapshot is the fallback,
// which is also what a gesture with no live world would have produced.
func transportLoopScan(u *units.Unit, rect transportLoopRect) *units.Unit {
	if u == nil || u.Def == nil {
		return nil
	}
	q := QueueOfUnit(u)
	if q == nil {
		return nil
	}
	qb := q.Binding()
	if qb == nil || qb.World == nil {
		return nil
	}
	walk := qb.World.ForEachUnitInRadiusHook()
	if walk == nil {
		return nil
	}
	admit := func(carrier, candidate *units.Unit) bool { return true }
	if qb.TransportAdmissionHook() != nil {
		admit = qb.TransportAdmissionHook()
	}
	cx, cz := rect.center()
	radius := rect.W + rect.H
	claims := transportLoopClaims(qb, u)
	var best *units.Unit
	bestDist := int64(-1)
	walk(cx, cz, radius, func(_ pool.Handle, candidate *units.Unit) bool {
		if candidate == nil || candidate.Handle == u.Handle || candidate.Dying {
			return true
		}
		if candidate.Attachment.Carrier != 0 {
			return true
		}
		if !rect.inside(candidate.X, candidate.Z) || !admit(u, candidate) {
			return true
		}
		if _, taken := claims[candidate.Handle]; taken {
			return true
		}
		dx := int64(candidate.X - u.X)
		dz := int64(candidate.Z - u.Z)
		dist := dx*dx + dz*dz
		if bestDist < 0 || dist < bestDist {
			best, bestDist = candidate, dist
		}
		return true
	})
	return best
}

// transportLoopNextCandidate picks the nearest candidate that is still alive,
// still unattached and still admissible for this carrier. The transport
// admission hook is the same gate Ground_Pickup applies at entry, so a unit
// that would be refused there is skipped here instead of costing a failed
// pickup.
func transportLoopNextCandidate(u *units.Unit, n *Node) *units.Unit {
	if u == nil || n == nil || len(n.RetailSubtypeWords32) <= transportLoopWords {
		return nil
	}
	q := QueueOfUnit(u)
	if q == nil {
		return nil
	}
	binding := q.Binding()
	admit := func(carrier, candidate *units.Unit) bool { return true }
	if binding != nil && binding.TransportAdmissionHook() != nil {
		admit = binding.TransportAdmissionHook()
	}
	var best *units.Unit
	bestDist := int64(-1)
	for _, w := range n.RetailSubtypeWords32[transportLoopWords:] {
		handle := pool.Handle(uint16(w))
		if handle == 0 {
			continue
		}
		var candidate *units.Unit
		if binding != nil && binding.LookupHook() != nil {
			candidate = binding.LookupHook()(handle)
		}
		if candidate == nil || candidate.Dying || candidate.Attachment.Carrier != 0 || !candidate.Def.CanMove {
			continue
		}
		if !admit(u, candidate) {
			continue
		}
		dx := int64(candidate.X - u.X)
		dz := int64(candidate.Z - u.Z)
		dist := dx*dx + dz*dz
		if bestDist < 0 || dist < bestDist {
			best, bestDist = candidate, dist
		}
	}
	return best
}

// transportLoopPendingPickup reports whether a pickup the loop spawned is
// still queued ahead of the loop record. Once it is gone the attach either
// succeeded or failed, and the loop decides which from the cargo list.
// transportLoopUnloadSettleTicks is how long the drop phase waits, with no
// unload record queued, before it decides the executor is gone. The script's
// TransportDrop detach is asynchronous, so a cargo list that is still non-empty
// one tick after the executor finished is normal; a permanent absence is not.
const transportLoopUnloadSettleTicks = 60

// transportLoopUnloadRetries caps consecutive re-arms of the drop box. A
// carrier whose cargo cannot legally reach any cell of the rectangle (a ground
// unit over water, say) would otherwise re-queue unload forever; after this
// many tries the loop releases the cargo decision and rescans instead.
const transportLoopUnloadRetries = 4

// transportLoopPendingUnload reports whether an unload executor is still queued
// on the carrier. The loop uses it to tell "the drop is in flight" from "the
// drop record was consumed or abandoned".
func transportLoopPendingUnload(u *units.Unit) bool {
	q := QueueOfUnit(u)
	if q == nil {
		return false
	}
	ground := Lookup("Ground_Unload")
	vtol := Lookup("VTOL_Unload")
	for i := range q.primary {
		id := q.primary[i].ID
		if id == ground || id == vtol {
			return true
		}
	}
	return false
}

// transportLoopRescanMin/Max bound the idle rescan interval. A loop parked on
// an empty rectangle is doing no work, so it resamples a few times a second
// instead of every tick.
const (
	transportLoopRescanMin = 30
	transportLoopRescanMax = 44
)

// transportLoopPendingPickup reports whether a pickup executor is still queued.
func transportLoopPendingPickup(u *units.Unit) bool {
	q := QueueOfUnit(u)
	if q == nil {
		return false
	}
	pickup := Lookup("Ground_Pickup")
	vtolPickup := Lookup("VTOL_Pickup")
	for i := range q.primary {
		id := q.primary[i].ID
		if id == pickup || id == vtolPickup {
			return true
		}
	}
	return false
}

// transportLoopUnloadID is the unload executor the carrier's movement class
// selects.
func transportLoopUnloadID(u *units.Unit) ID {
	if u != nil && u.Def != nil && u.Def.CanFly {
		return Lookup("VTOL_Unload")
	}
	return Lookup("Ground_Unload")
}

// transportLoopDropPoint finds a legal drop cell inside the rectangle for the
// cargo currently aboard. The step-feasibility callback is the same gate the
// movement planner uses, so a ship is only offered water and a ground unit
// only offered walkable land; without an installed callback the rectangle's
// centre is the answer the retail executor would have received anyway.
func transportLoopDropPoint(u *units.Unit, rect transportLoopRect) (numeric.Fixed, numeric.Fixed, bool) {
	cx, cz := rect.center()
	if u == nil || len(u.Attachment.Cargo) == 0 {
		return cx, cz, false
	}
	q := QueueOfUnit(u)
	if q == nil {
		return cx, cz, false
	}
	qb := q.Binding()
	if qb == nil {
		return cx, cz, false
	}
	var cargo *units.Unit
	if qb.LookupHook() != nil {
		cargo = qb.LookupHook()(u.Attachment.Cargo[0])
	}
	if cargo == nil {
		return cx, cz, false
	}
	feasible := qb.DangerStepFeasibleHook()
	if feasible == nil {
		return cx, cz, true
	}
	step := numeric.Fixed(2 << 16)
	for z := rect.Z; z <= rect.Z+rect.H; z += step {
		for x := rect.X; x <= rect.X+rect.W; x += step {
			if feasible(cargo, x, z) {
				return x, z, true
			}
		}
	}
	return cx, cz, false
}

// transportLoopApproachTimeout is how long the approach phase insists on
// reaching the drop box before it hands the drop over anyway. A carrier that
// cannot path in can still be unloaded by the retail executor's own approach
// logic; giving up the wait keeps a blocked loop from parking forever.
const transportLoopApproachTimeout = 900

// transportLoopApproachRefresh re-installs the approach goal this often. The
// goal is a point payload, and re-issuing it resets the path, so a carrier
// drifting around a cluttered coastline does not keep a stale path.
const transportLoopApproachRefresh = 120

// transportLoopHandler is the record machine.
//
//	0 scan the pickup area: loaded already -> 2; candidate found -> spawn the
//	  retail pickup at the head and wait; empty -> wait 30..44 ticks.
//	1 waiting on the spawned pickup: cargo attached -> 2; pickup gone with an
//	  empty cargo list -> back to 0.
//	2 approach the drop box. The retail unload fires TransportDrop as soon as
//	  it runs, so the carrier must already be inside the rectangle when the
//	  drop is handed over; otherwise the cargo lands where it was picked up.
//	  -> 3 on arrival or on the approach timeout.
//	3 spawn the retail unload at the drop box's legal cell. -> 4
//	4 waiting on the spawned unload: cargo released -> back to 0; drop record
//	  gone with cargo still aboard -> re-arm (bounded) or rescan.
func transportLoopHandler(u *units.Unit, n *Node, satisfied uint32, tick uint32) Code {
	if u == nil || u.Def == nil || !u.Def.CanLoad {
		return 7
	}
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		return 8
	}
	q := QueueOfUnit(u)
	if q == nil {
		return 7
	}
	// Every arm below assigns n.Phase itself and returns 2 ("continue
	// unchanged"). Returning 1 would increment the phase the arm just wrote and
	// skip a step: the approach arm's 2 -> 3 advance became 2 -> 4, so the loop
	// never spawned its unload record and the carrier sat still while the record
	// re-armed forever. Code 1 is only for an arm that lets the pump advance the
	// phase for it.
	switch n.Phase {
	case 0:
		if len(u.Attachment.Cargo) != 0 {
			n.Param1, n.Param3 = 0, 0 // a fresh approach window
			n.Phase = 2
			return 2
		}
		target := transportLoopScan(u, pickup)
		if target == nil {
			// An unbound queue (headless tests) keeps the captured snapshot.
			target = transportLoopNextCandidate(u, n)
		}
		if target != nil {
			id := Lookup("Ground_Pickup")
			if u.Def.CanFly {
				id = Lookup("VTOL_Pickup")
			}
			if id == 0 {
				return 7
			}
			// Reserve the cargo on the loop record before the pickup is
			// queued, so two carriers scanning in the same tick cannot both
			// pick the same target.
			n.RetailSubtypeUnitA = target.Handle
			q.PushHead(id, NewNodeForOrder(id, target.Handle, target.X, target.Y, target.Z, tick, u.Handle, false))
			n.Phase = 1
			return 2
		}
		return 3
	case 1:
		if len(u.Attachment.Cargo) != 0 {
			n.RetailSubtypeUnitA = 0  // the reservation is spent
			n.Param1, n.Param3 = 0, 0 // a fresh approach window
			n.Phase = 2
			return 2
		}
		if transportLoopPendingPickup(u) {
			return 3
		}
		n.RetailSubtypeUnitA = 0 // the pickup failed; release and rescan
		n.Phase = 0
		return 2
	case 2:
		// The retail unload drops the cargo the tick it runs, so the carrier has
		// to be inside the drop box first. A carrier that cannot path there in
		// time still gets the drop: the unload executor owns its own approach.
		if n.Param3 == 0 {
			n.Param3 = tick // the approach window starts here
		}
		arrived := drop.inside(u.X, u.Z)
		overdue := tick-n.Param3 > transportLoopApproachTimeout
		if arrived || overdue {
			n.Param1 = 0
			n.Param3 = tick
			n.Phase = 3
			return 2
		}
		x, z, ok := transportLoopDropPoint(u, drop)
		if !ok {
			// No legal cell for this cargo yet; hold the box and retry on the
			// next rescan instead of stranding the cargo ashore.
			return 3
		}
		if n.Param1 == 0 || tick-n.Param1 > transportLoopApproachRefresh {
			installGroundGoal(u, n, x, u.Y, z, groundUnloadRadius(u))
			n.Param1 = tick
		}
		return 3
	case 3:
		id := transportLoopUnloadID(u)
		if id == 0 {
			return 7
		}
		// Drop the approach goal before the retail executor installs its own,
		// otherwise the loop's point payload keeps pulling the carrier back
		// into the box during the return leg.
		releaseGoal(u, n)
		x, z, ok := transportLoopDropPoint(u, drop)
		if !ok {
			return 3
		}
		q.PushHead(id, NewNodeForOrder(id, 0, x, u.Y, z, tick, u.Handle, false))
		n.Param3 = tick // heartbeat: when the drop record was armed
		n.Phase = 4
		return 2
	case 4:
		if len(u.Attachment.Cargo) == 0 {
			n.Param2 = 0 // a clean drop clears the retry budget
			n.Phase = 0
			return 2
		}
		if transportLoopPendingUnload(u) {
			n.Param3 = tick
			return 3
		}
		// The drop record is gone while cargo is still aboard: either another
		// item is waiting in the cargo list (the retail executor drops one per
		// record, and the list is LIFO) or the executor gave up after its own
		// attempts. Re-arm the same box once the settle window passes, with a
		// bounded budget so an unreachable box cannot hold the loop forever.
		if tick-n.Param3 < transportLoopUnloadSettleTicks {
			return 3
		}
		n.Param2++
		if n.Param2 > transportLoopUnloadRetries {
			n.Param2 = 0
			n.Phase = 0
			return 2
		}
		n.Param1, n.Param3 = 0, 0 // re-open the approach window
		n.Phase = 2
		return 2
	}
	return 7
}
