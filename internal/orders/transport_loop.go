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
	"sort"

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

// transportLoopWideRect returns the box a carrier falls back to when every
// mark inside it has been refused: the same area plus a margin of open ground
// around it. The route's own earlier drops fill the reachable band first, and
// a hull that can only answer "no cell" from inside would sail around with the
// cargo for ever. Widening is a second attempt, never the first: the box the
// player drew is where the cargo belongs.
func transportLoopWideRect(r transportLoopRect) transportLoopRect {
	// Eight tiles, in the rectangle's own 16.16 world units.
	const pad = numeric.Fixed(8 * 16 << 16)
	return transportLoopRect{X: r.X - pad, Z: r.Z - pad, W: r.W + 2*pad, H: r.H + 2*pad}
}

// inside reports whether a position falls inside the rectangle.
func (r transportLoopRect) inside(x, z numeric.Fixed) bool {
	return x >= r.X && x <= r.X+r.W && z >= r.Z && z <= r.Z+r.H
}

// near reports whether a point is inside the box or within pad of it. A hull
// whose drop box sits inland can never satisfy an exact inside test, and
// waiting for one parked the approach arm until the timeout expired.
func (r transportLoopRect) near(x, z, pad numeric.Fixed) bool {
	return x >= r.X-pad && x <= r.X+r.W+pad && z >= r.Z-pad && z <= r.Z+r.H+pad
}

// center is the drop anchor the unload executor receives.
func (r transportLoopRect) center() (numeric.Fixed, numeric.Fixed) {
	return r.X + r.W/2, r.Z + r.H/2
}

func (r transportLoopRect) nearest(x, z numeric.Fixed) (numeric.Fixed, numeric.Fixed) {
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
			return scanNext
		}
		q := QueueOfUnit(other)
		if q == nil {
			return scanNext
		}
		for i := range q.primary {
			rec := q.primary[i]
			if rec.ID == loopID && rec.RetailSubtypeUnitA != 0 {
				out[rec.RetailSubtypeUnitA] = struct{}{}
			}
		}
		return scanNext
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
	list := transportLoopScanList(u, rect)
	if len(list) == 0 {
		return nil
	}
	return list[0]
}

// transportLoopScanList is the same walk, nearest first, keeping every
// candidate instead of only the winner. The loop hands them over one at a time
// and steps down the list when the ground refuses one, so it needs the order and
// not just the head.
func transportLoopScanList(u *units.Unit, rect transportLoopRect) []*units.Unit {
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
	admit := transportLoopAdmit
	cx, cz := rect.center()
	radius := rect.W + rect.H
	claims := transportLoopClaims(qb, u)
	var out []*units.Unit
	walk(cx, cz, radius, func(_ pool.Handle, candidate *units.Unit) bool {
		if candidate == nil || candidate.Handle == u.Handle || candidate.Dying {
			return scanNext
		}
		if candidate.Attachment.Carrier != 0 {
			return scanNext
		}
		if !transportLoopCarryable(candidate) {
			return scanNext
		}
		if !rect.inside(candidate.X, candidate.Z) || !admit(u, candidate) {
			return scanNext
		}
		if _, taken := claims[candidate.Handle]; taken {
			return scanNext
		}
		// Size is the one thing the engine will always refuse, and it refuses
		// it silently, so a hull the hold can never take is kept out of the list
		// rather than handed over for a guaranteed failure. Distance is NOT
		// filtered: reach is the carrier's own business, and each hull answers
		// it differently (a boom script, a flight, a script with no arm at all).
		if !transportLoopFits(u, candidate) {
			return scanNext
		}
		out = append(out, candidate)
		return scanNext
	})
	transportLoopSortByRange(u, out)
	return out
}

// transportLoopSortByRange orders a candidate list nearest-first from the hull.
// The handle breaks ties so the order is the same on every pass: the loop walks
// this list by index, and an unstable order would make it skip and repeat
// entries at random. Nothing here is stored on the record; the list is rebuilt
// from the ground on the tick it is used.
func transportLoopSortByRange(u *units.Unit, list []*units.Unit) {
	if u == nil || len(list) < 2 {
		return
	}
	rangeSq := func(c *units.Unit) int64 {
		dx := int64(c.X - u.X)
		dz := int64(c.Z - u.Z)
		return dx*dx + dz*dz
	}
	sort.SliceStable(list, func(i, j int) bool {
		di, dj := rangeSq(list[i]), rangeSq(list[j])
		if di != dj {
			return di < dj
		}
		return list[i].Handle < list[j].Handle
	})
}

// transportLoopAdmit is the loop's own cargo gate. It deliberately keeps only
// the structural requirements a loop cannot work without: a live unit that is
// not the carrier, is not already aboard something, and is not flagged
// untransportable. The retail admission matrix (cargo footprint against the
// carrier's transportsize, and the water/land split for a non-flying carrier)
// is NOT consulted here: a player who owns a carrier with canload expects that
// carrier to service whatever the box covers, and the exact cargo mix is the
// player's call, not the loop's.
func transportLoopAdmit(carrier, candidate *units.Unit) bool {
	if carrier == nil || candidate == nil || carrier.Def == nil || candidate.Def == nil {
		return false
	}
	if candidate.Handle == carrier.Handle || candidate.Dying || candidate.Def.CantBeTransported {
		return false
	}
	if candidate.Attachment.Carrier != 0 {
		return false
	}
	// Size alone. Reach is not a property of the carrier the engine can answer
	// for: a hull with a boom, a VTOL with none, and a modified script with any
	// limit it likes all disagree, so the loop leaves that judgement to the
	// pickup executor and reacts to what comes back.
	if !transportLoopFits(carrier, candidate) {
		return false
	}
	return true
}

// transportLoopCarryable is the structural half of the cargo gate: a unit that
// can never come aboard is not a candidate at all. A building declares
// canmove=0 and cantbetransported is routinely left unset on structures, so a
// load box drawn across a base offered its factories to the pickup, which
// refused them silently on every pass and left the carrier standing still while
// it retried the same nearest building. Feature wreckage is the same story from
// the other side: no movement, nothing to stow.
func transportLoopCarryable(candidate *units.Unit) bool {
	if candidate == nil || candidate.Def == nil {
		return false
	}
	if candidate.Def.CantBeTransported || !candidate.Def.CanMove {
		return false
	}
	return true
}

// transportLoopFits the hold can take this specific candidate.
// The engine refuses a unit whose FootprintX exceeds the carrier's
// `transportsize`, and it refuses it silently: a scan that ignores the bound
// keeps handing over the one hull in the box that can never be loaded, the
// pickup fails, the loop rescans, picks the same nearest unit again, and the
// carrier reports a failure every couple of ticks without ever moving. Skipping
// the candidates that do not fit is what lets the loop fall through to a
// smaller one in the same box.
func transportLoopFits(carrier, candidate *units.Unit) bool {
	if carrier == nil || candidate == nil || carrier.Def == nil || candidate.Def == nil {
		return false
	}
	limit := int(carrier.Def.TransportSize)
	if limit <= 0 {
		return true // no declared limit: the hold takes anything admissible
	}
	return int(candidate.Def.FootprintX) <= limit
}

// transportLoopHasRoom reports whether the carrier can take one more unit.
//
// The hold is measured in the cargo's own transport size against the carrier's
// capacity, exactly as the units themselves declare it — not in a count. A hull
// with capacity 24 and cargo that occupies 4 each is full at six, and a count
// test said "still room for eighteen", so the loop kept firing pickups at a
// hold that was already packed. The unit that the script then grabbed and
// could not stow hung on the arm for the rest of the trip: not in the cargo
// list, so nothing could drop it, and the hull kept trying to put it down
// wherever it stood.
//
// A missing or zero capacity reads as a single slot: the loop must still work
// for the smallest hull. A cargo entry that cannot be resolved falls back to
// the count test for that pass, because guessing a size is worse than counting.
func transportLoopHasRoom(u *units.Unit) bool {
	if u == nil || u.Def == nil {
		return false
	}
	capacity := int(u.Def.TransportCapacity)
	if capacity <= 0 {
		capacity = 1
	}
	used := 0
	resolved := true
	var lookup func(pool.Handle) *units.Unit
	if b := bindingOfUnit(u); b != nil {
		lookup = b.LookupHook()
		if lookup == nil && b.World != nil {
			lookup = b.World.LookupUnitHook()
		}
	}
	for _, h := range u.Attachment.Cargo {
		var c *units.Unit
		if lookup != nil {
			c = lookup(h)
		}
		if c == nil || c.Def == nil {
			resolved = false
			continue
		}
		size := int(c.Def.TransportSize)
		if size <= 0 {
			size = 1 // a unit that declares no size still takes a slot
		}
		used += size
	}
	if !resolved {
		return len(u.Attachment.Cargo) < capacity
	}
	return used < capacity
}

// installTransportGoal installs one travel leg for the carrier on the arm that
// matches its mover. A flying hull refuses a ground point goal outright — the
// movement system returns false for every CanFly owner — so a flight leg routed
// through the ground installer silently installs nothing, the carrier never
// moves, and the pass only ends when the approach window times out. That
// timeout is exactly the several-second pause on the pickup pad and again on
// the drop pad.
func installTransportGoal(u *units.Unit, n *Node, x, y, z numeric.Fixed, radius int32) {
	b := bindingOfUnit(u)
	if b == nil || b.Movement == nil {
		return
	}
	if u != nil && u.Def != nil && u.Def.CanFly {
		if hook := b.Movement.InstallAirHook(); hook != nil {
			hook(AirGoalRequest{Owner: u.Handle, Node: n, X: x, Y: y, Z: z, Radius: radius})
		}
		return
	}
	if hook := b.Movement.InstallPointHook(); hook != nil {
		hook(PointGoalRequest{Owner: u.Handle, Node: n, X: x, Y: y, Z: z, Radius: radius})
	}
}

func transportLoopScanWideList(u *units.Unit, rect transportLoopRect) []*units.Unit {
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
	cx, cz := rect.center()
	radius := rect.W + rect.H
	claims := transportLoopClaims(qb, u)
	var out []*units.Unit
	walk(cx, cz, radius, func(_ pool.Handle, candidate *units.Unit) bool {
		if candidate == nil || candidate.Handle == u.Handle || candidate.Dying {
			return scanNext
		}
		if candidate.Attachment.Carrier != 0 {
			return scanNext
		}
		if !transportLoopCarryable(candidate) {
			return scanNext
		}
		if !rect.inside(candidate.X, candidate.Z) {
			return scanNext
		}
		if _, taken := claims[candidate.Handle]; taken {
			return scanNext
		}
		if !transportLoopFits(u, candidate) {
			return scanNext
		}
		out = append(out, candidate)
		return scanNext
	})
	transportLoopSortByRange(u, out)
	return out
}

func transportLoopScanFullList(u *units.Unit, rect transportLoopRect) []*units.Unit {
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
	walk := qb.World.ForEachUnitHook()
	if walk == nil {
		return nil
	}
	claims := transportLoopClaims(qb, u)
	var out []*units.Unit
	walk(func(_ pool.Handle, candidate *units.Unit) bool {
		if candidate == nil || candidate.Handle == u.Handle || candidate.Dying {
			return scanNext
		}
		if candidate.Attachment.Carrier != 0 {
			return scanNext
		}
		if !transportLoopCarryable(candidate) {
			return scanNext
		}
		if !rect.inside(candidate.X, candidate.Z) {
			return scanNext
		}
		if _, taken := claims[candidate.Handle]; taken {
			return scanNext
		}
		if !transportLoopFits(u, candidate) {
			return scanNext
		}
		out = append(out, candidate)
		return scanNext
	})
	transportLoopSortByRange(u, out)
	return out
}

// transportLoopAllTried parks the load cursor when every unit in the box has
// been handed to the pickup executor once and none of them came aboard. It is
// stored in RetailSubtypeUnitB, a handle word this record does not otherwise
// use.
const transportLoopAllTried = ^pool.Handle(0)

// transportLoopCandidates answers with every unit in the box, nearest first:
// strict walk, then the property-free walk, then the whole map, each uniques by
// handle. The three passes overlap, so a unit found by the first is not offered
// again by the second.
//
// This is the list the loop counts down. It never stores the list: it is rebuilt
// from the ground on every pass and the record only remembers how far down it
// has got, so a unit that walks into the box, dies, or is picked up by somebody
// else is simply there or not there on the next tick.
func transportLoopCandidates(u *units.Unit, rect transportLoopRect) []*units.Unit {
	var out []*units.Unit
	seen := make(map[pool.Handle]struct{}, 8)
	add := func(list []*units.Unit) {
		for _, c := range list {
			if c == nil {
				continue
			}
			if _, dup := seen[c.Handle]; dup {
				continue
			}
			seen[c.Handle] = struct{}{}
			out = append(out, c)
		}
	}
	add(transportLoopScanList(u, rect))
	add(transportLoopScanWideList(u, rect))
	add(transportLoopScanFullList(u, rect))
	return out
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
	// A live world always answers from a fresh walk. The captured list is a
	// headless fixture only: keeping it in the live path is what made the scan
	// read as a stored sequence instead of the ground as it stands.
	if binding != nil && binding.World != nil && binding.World.ForEachUnitHook() != nil {
		return nil
	}
	admit := transportLoopAdmit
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
// Two ticks is the shortest window that still lets the detach land, which is
// what keeps a multi-slot hold dropping one unit after another instead of
// pausing a fifth of a second between pieces.
const transportLoopUnloadSettleTicks = 2

// transportLoopFlagLoadApproachDone marks a load leg whose approach window has
// run out. A ship's box is often drawn on land it can never enter, so the leg
// re-opened the window on every pass and the hull spent its life driving at a
// shoreline it could not cross instead of loading from where it floats. One
// timeout per load leg is enough: the leg loads from where it stands, and the
// next leg after a delivery gets a fresh window.
const transportLoopFlagLoadApproachDone = uint32(1) << 20

// transportLoopUnloadCooldown is how long a drop leg that has run out of every
// mark waits before trying the drawn box again. Unlinking the record instead
// left a loaded hull standing still with no route at all — dead until the
// player redrew the boxes — so the leg parks itself and retries.
const transportLoopUnloadCooldown = 300

// transportLoopUnloadRetries caps consecutive re-arms of the drop box. A
// carrier whose cargo cannot legally reach any cell of the rectangle (a ground
// unit over water, say) would otherwise re-queue unload forever; after this
// many tries the loop releases the cargo decision and rescans instead.
const transportLoopUnloadRetries = 16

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

// transportLoopEmptyAreaText is shown on the carrier when the pickup rectangle
// holds nothing it can carry. A loop drawn over buildings or wrecks would
// otherwise sit silent and look broken.
const transportLoopEmptyAreaText = "No transportable unit in the area"

// transportLoopNoDropCellText is the drop-box counterpart of the empty-area
// text: the box exists but offers no cell the cargo can legally occupy.
const transportLoopNoDropCellText = "No unload cell in the area"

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

// transportLoopLoadGiveUp is how many refusals in a row end the loading leg.
// The engine's own capacity field is not the carrier's real limit: a script
// caps its own hold, and a unit it grabbed but could not stow is not in
// Attachment.Cargo at all, so the loop keeps believing there is room and keeps
// grabbing. Two refusals is the point where "this particular unit is out of
// reach" stops being the better explanation than "the hold is full".
const transportLoopLoadGiveUp = 2

// transportLoopPickupBudgetTicks bounds one hand-off. The pickup executor
// re-arms its own record instead of dropping it when the ground gives it
// nothing to attach — it treats that as "try the approach again" — so a unit
// this hull can never take keeps one record queued for ever and the loop waits
// on it for ever. Eight seconds is long enough for a genuine approach plus the
// attach wake, and short enough that a refused unit costs one step of the list
// rather than the rest of the order.
const transportLoopPickupBudgetTicks = 240

// transportLoopCoarse buckets a coordinate to 64 world units so a 16-bit field
// can remember "where the hull was" across a whole map. It only has to answer
// "did it move", never "where exactly".
func transportLoopCoarse(v numeric.Fixed) int16 {
	return int16(int32(v.Raw()>>16) >> 6)
}

// transportLoopCancelPickup drops the executor the loop spawned. The retail
// pickup re-arms itself on failure instead of completing, so nothing else will
// ever remove it and the loop would read "still working" into a record that has
// already given up.
func transportLoopCancelPickup(u *units.Unit) bool {
	q := QueueOfUnit(u)
	if q == nil {
		return false
	}
	ground := Lookup("Ground_Pickup")
	vtol := Lookup("VTOL_Pickup")
	for i := range q.primary {
		id := q.primary[i].ID
		if id == ground || id == vtol {
			q.unlinkPrimary(q.primary[i])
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

// transportLoopClearDropBox sends every mobile unit standing inside the drop box
// a Move that takes it out, the way a factory pushes its product out of the
// yard.
//
// This is what keeps the loop alive in a tight box. The drop cell has to be
// empty for the cargo's whole footprint and the boom only reaches about 130
// world units, so a box that keeps its cargo parked where it landed runs out of
// legal cells after a few drops and then deadlocks: the script retries
// `drop-unit` on the occupied spot and nothing on this side ever sees a change.
// Walking the cargo away frees the ground for the next drop.
func transportLoopClearDropBox(carrier *units.Unit, qb *QueueBinding, rect, keep transportLoopRect, tick uint32) int {
	if qb == nil || qb.World == nil || carrier == nil {
		return 0
	}
	walk := qb.World.ForEachUnitHook()
	// The descriptor is named `Move_Ground`, not `Move`. The bare name is not
	// in the table and `Lookup` answers zero for it, so the guard below used to
	// return before the walk ever ran: the walk-out leg shipped as dead code
	// and every unit stayed in the box. Fall back to the bare name only in case
	// a later row is ever added.
	moveID := Lookup("Move_Ground")
	if moveID == 0 {
		moveID = Lookup("Move")
	}
	if walk == nil || moveID == 0 {
		return 0
	}
	// Just outside the rim, on the side away from the hull, and on ground the
	// piece can actually stand on. The old leg aimed four cells past the rim on
	// the bearing away from the hull and never asked what was there; with the
	// box on a coast that bearing is open water, so every land unit was handed a
	// goal it could not reach and stood in the box for ever, eating the marks
	// the next drop needed.
	moved := 0
	walk(func(_ pool.Handle, other *units.Unit) bool {
		if other == nil || other.Dying || other == carrier || other.Def == nil {
			return scanNext
		}
		// Only units that can walk themselves out, and only those actually on
		// the ground: a unit still attached somewhere is not standing here.
		if !other.Def.CanMove || other.Attachment.Carrier != 0 {
			return scanNext
		}
		// Four cells of slack around the rim: a drop that went to the widened
		// box lands outside the drawn rectangle, and an exact inside test left
		// exactly those pieces standing where they were put.
		if !rect.near(other.X, other.Z, transportLoopExitSlack) {
			return scanNext
		}
		// A unit standing in the load box is waiting to be taken, not left over
		// from a drop. The rectangle test alone cannot tell the two roles apart
		// when the boxes overlap, and skipping the guard on overlap was wrong:
		// a strip that serves as both boxes then evicted the very column the
		// load box exists to feed. The cargo gate decides instead — a piece this
		// hull could load is cargo and stays where it stands, whatever the two
		// rectangles do.
		// Only a hull with a free slot has anything to guard. A full carrier is
		// on its way to the drop box, and a piece standing in the shared strip
		// between the two boxes is exactly what it has to push out of the way:
		// keeping the guard unconditional deadlocked every route whose boxes
		// overlap, because the strip stayed full of cargo the hull could no
		// longer take.
		if keep.W > 0 && keep.H > 0 && keep.near(other.X, other.Z, 0) && transportLoopHasRoom(carrier) && transportLoopAdmit(carrier, other) {
			return scanNext
		}
		// Only a piece already walking out is left alone. Everything else gets
		// an order, including a piece whose queue is not empty: a dropped unit
		// still holding the stand-by record the load left behind sat in the box
		// for ever because a non-empty queue was read as "it is doing something
		// about it".
		if q := QueueOfUnit(other); q != nil {
			if h := q.Head(); h != nil && h.ID == moveID {
				if h.GoalX != 0 || h.GoalZ != 0 {
					if !rect.near(h.GoalX, h.GoalZ, 0) {
						return scanNext
					}
				}
			}
		}
		tx, tz, ok := transportLoopExitPoint(qb, carrier, rect, other)
		if !ok {
			// Every side of the box is water or unmapped from here. Nothing
			// this leg can order would take the piece anywhere it could stand,
			// so leave it alone rather than install a goal that never arrives.
			return scanNext
		}
		// A lazily-created queue carries no binding, and `bindingOfUnit` reads
		// exactly that field: the move record would be pumped with no session
		// context, its point goal would install nowhere, and the unit would sit
		// still with a perfectly good order at the head of its queue. Bind the
		// carrier's binding — same session, same services — before queueing.
		q := BindQueueBinding(other, qb)
		if q == nil {
			return scanNext
		}
		q.PushHead(moveID, NewNodeForOrder(moveID, 0, tx, other.Y, tz, tick, other.Handle, false))
		moved++
		return scanNext
	})
	return moved
}

// transportLoopSlotLattice is the grid transportLoopStops builds with the
// occupancy test left out: every point inside the box the ground can hold cargo
// on. transportLoopStops wants the free marks (a mark under a piece is not a
// mark); the back-fill wants the whole ladder, because a piece standing a cell
// off the grid has to be told where the grid is.
func transportLoopSlotLattice(rect transportLoopRect, qb *QueueBinding, cargo *units.Unit, ox, oz numeric.Fixed) [][2]numeric.Fixed {
	if rect.W <= 0 || rect.H <= 0 {
		return nil
	}
	const pxPerTile = int32(16)
	step := numeric.Fixed(int64(transportLoopStopSpacing*pxPerTile) << 16)
	if step <= 0 {
		return nil
	}
	nearX := ox - rect.X
	nearZ := oz - rect.Z
	if nearX > 0 {
		nearX = nearX % step
	}
	if nearZ > 0 {
		nearZ = nearZ % step
	}
	var out [][2]numeric.Fixed
	for z := rect.Z + nearZ; z <= rect.Z+rect.H; z += step {
		for x := rect.X + nearX; x <= rect.X+rect.W; x += step {
			if !transportLoopGroundFits(qb, cargo, x, z) {
				continue
			}
			out = append(out, [2]numeric.Fixed{x, z})
		}
	}
	return out
}

// transportLoopFillBox closes the column up inside a load box: a piece taken
// out leaves a hole, and every later piece has to move up on it, or the hull
// works the front of a box that empties as it goes.
//
// The box is cut into the same lattice transportLoopStops uses, and every
// piece of the owner's that stands off its own lattice point is sent to the
// nearest free one — inside the box or queued just outside it, six cells of
// slack past the rim. A piece already standing on a point is left alone, which
// is what stops the leg from shuffling a settled box: with nothing out of
// place, the pass finds no mover at all.
//
// Only an idle piece is moved. A unit that already has an order — building,
// fighting, walking where the player sent it — is somebody's work and not this
// box's cargo: a box drawn across a base must not empty a factory queue or drag
// a constructor off its job. Four pieces per pass, so a full column closes up
// in a couple of seconds instead of one piece per tick.
func transportLoopFillBox(carrier *units.Unit, qb *QueueBinding, rect transportLoopRect, tick uint32) int {
	if qb == nil || qb.World == nil || carrier == nil || rect.W <= 0 || rect.H <= 0 {
		return 0
	}
	walk := qb.World.ForEachUnitInRadiusHook()
	moveID := Lookup("Move_Ground")
	if moveID == 0 {
		moveID = Lookup("Move")
	}
	if walk == nil || moveID == 0 {
		return 0
	}
	cx, cz := rect.center()
	slots := transportLoopSlotLattice(rect, qb, nil, cx, cz)
	if len(slots) == 0 {
		return 0
	}
	// One cell is sixteen world units; half of one is how far off its own point
	// a piece may stand and still count as being on it.
	const halfSlot = numeric.Fixed(8 << 16)
	halfSq := int64(halfSlot) * int64(halfSlot)
	// The box's own half-diagonal is the walk radius; six cells of slack past
	// the rim is how far a column is read as waiting for this box.
	radius := rect.W + rect.H
	const pullSlack = numeric.Fixed(6 * 16 << 16)
	type mover struct {
		u    *units.Unit
		d    int64
		slot int
	}
	occupied := make([]bool, len(slots))
	var movers []mover
	walk(cx, cz, radius, func(_ pool.Handle, other *units.Unit) bool {
		if other == nil || other.Dying || other.Def == nil {
			return scanNext
		}
		if other.Attachment.Carrier != 0 {
			return scanNext
		}
		// A point under any piece is filled, whoever owns it and whatever it is
		// doing: an enemy parked on a mark blocks it exactly as one of the
		// column does, and sending a piece under it would only collide.
		slot, d := -1, int64(0)
		for i := range slots {
			dx := int64(slots[i][0] - other.X)
			dz := int64(slots[i][1] - other.Z)
			dd := dx*dx + dz*dz
			if slot < 0 || dd < d {
				slot, d = i, dd
			}
		}
		if slot < 0 {
			return scanNext
		}
		if d <= halfSq {
			occupied[slot] = true
			return scanNext
		}
		if other.Owner != carrier.Owner {
			return scanNext
		}
		if other == carrier || !transportLoopCarryable(other) || !transportLoopAdmit(carrier, other) {
			return scanNext
		}
		if !rect.near(other.X, other.Z, pullSlack) {
			return scanNext
		}
		// An idle piece only: a unit with an order of its own is not cargo.
		if q := QueueOfUnit(other); q != nil && q.Head() != nil {
			return scanNext
		}
		movers = append(movers, mover{u: other, d: d, slot: slot})
		return scanNext
	})
	if len(movers) == 0 {
		return 0
	}
	// Sorted, not in walk order: the sector walk has no order contract of its
	// own, and a different pair on every pass would read as the column milling
	// about. Distance first, handle breaks ties.
	sort.SliceStable(movers, func(i, j int) bool {
		if movers[i].d != movers[j].d {
			return movers[i].d < movers[j].d
		}
		return movers[i].u.Handle < movers[j].u.Handle
	})
	const perPass = 4
	used := make([]bool, len(slots))
	moved := 0
	for _, m := range movers {
		if moved >= perPass {
			break
		}
		if occupied[m.slot] || used[m.slot] {
			continue
		}
		q := BindQueueBinding(m.u, qb)
		if q == nil {
			continue
		}
		used[m.slot] = true
		q.PushHead(moveID, NewNodeForOrder(moveID, 0, slots[m.slot][0], m.u.Y, slots[m.slot][1], tick, m.u.Handle, false))
		moved++
	}
	return moved
}

// transportLoopParkSlack is how close to a box the carrier counts as arrived.
// A carrier that drives to the exact centre of every box spends its life
// shuffling two or three cells to reach a point the arm already covers from
// the rim; two cells of slack lets it start work where it stopped.
const transportLoopParkSlack = numeric.Fixed(2 * 16 << 16)

// transportLoopExitSlack is how far outside the drawn rim a piece is still
// treated as standing in the box: a widened drop lands four cells out, and
// those pieces have to be walked away with the rest.
const transportLoopExitSlack = numeric.Fixed(4 * 16 << 16)

// overlaps reports whether two boxes share ground.
func (r transportLoopRect) overlaps(o transportLoopRect) bool {
	if o.W <= 0 || o.H <= 0 || r.W <= 0 || r.H <= 0 {
		return false
	}
	return r.X <= o.X+o.W && o.X <= r.X+r.W && r.Z <= o.Z+o.H && o.Z <= r.Z+r.H
}

// transportLoopExitPoint is where a released piece should walk to leave the
// drop box: just past a rim, on the side away from the hull, and on ground it
// can stand on. The walk-out leg used to add four cells to the bearing away
// from the hull without looking: on a box drawn along a coast that bearing is
// open water, so every land piece was ordered to a goal it could never reach
// and stood still in the box, which is the same as never being walked out.
// Eight rim and corner points are tried in order; the first that clears the box
// and passes the terrain test wins. Nothing passable means no order at all.
func transportLoopExitPoint(qb *QueueBinding, carrier *units.Unit, rect transportLoopRect, u *units.Unit) (numeric.Fixed, numeric.Fixed, bool) {
	if u == nil || rect.W <= 0 || rect.H <= 0 {
		return 0, 0, false
	}
	// Two cells: one to clear the rim, one to clear the piece's own footprint.
	const over = numeric.Fixed(2 * 16 << 16)
	left, right := rect.X-over, rect.X+rect.W+over
	top, bottom := rect.Z-over, rect.Z+rect.H+over
	cands := [8][2]numeric.Fixed{
		{left, u.Z}, {right, u.Z}, {u.X, top}, {u.X, bottom},
		{left, top}, {right, top}, {left, bottom}, {right, bottom},
	}
	// Bearing away from the hull picks the rim to leave by; the rims either
	// side come next, the opposite rim last.
	order := [8]int{2, 3, 6, 7, 4, 5, 0, 1}
	if carrier != nil {
		dx, dz := u.X-carrier.X, u.Z-carrier.Z
		ax, az := dx, dz
		if ax < 0 {
			ax = -ax
		}
		if az < 0 {
			az = -az
		}
		switch {
		case ax >= az && dx >= 0:
			order = [8]int{1, 7, 5, 3, 2, 6, 4, 0}
		case ax >= az:
			order = [8]int{0, 6, 4, 3, 2, 7, 5, 1}
		case dz >= 0:
			order = [8]int{3, 7, 6, 1, 0, 5, 4, 2}
		default:
			order = [8]int{2, 5, 4, 1, 0, 7, 6, 3}
		}
	}
	for _, i := range order {
		c := cands[i]
		if rect.inside(c[0], c[1]) {
			continue
		}
		if !transportLoopGroundFits(qb, u, c[0], c[1]) {
			continue
		}
		return c[0], c[1], true
	}
	return 0, 0, false
}

// transportLoopBerthClear is how close two carriers' berths may be, in world
// units: two cells.
const transportLoopBerthClear = numeric.Fixed(2 * 16 << 16)

// transportLoopBerth picks the mark this carrier should stand on. Every
// carrier on one route ranked the same nearest mark and drove at it, so two
// ships ended up jostling over a single tile while the rest of the box stood
// empty. A mark another carrier already holds — where it stands, or where its
// head order is taking it — is passed over; when all of them are held, the
// carrier takes the one it asked for rather than nothing.
// transportLoopIdleRescan is how many ticks an empty load box is left alone
// before it is scanned again. A route of transports that re-reads an empty box
// every tick spends the whole battle asking the same question; one pass every
// quarter second still answers a piece that walks in promptly.
const transportLoopIdleRescan = 15

// transportLoopBerthStart spreads the carriers of one route over the marks of
// a box. Every carrier used to start its walk at the first mark, so four
// transports on a route all worked the nearest one and the rest of the box
// stood empty: the first arrival lifted the near piece, the others orbited it.
// The start is derived from the unit's own handle — stable for the whole
// battle, no pass over the world, and different for two hulls of the same
// route in almost every case. A collision still falls through to the berth
// walk, which steps to the next free mark.
func transportLoopBerthStart(u *units.Unit, stops int) int {
	if u == nil || stops <= 1 {
		return 0
	}
	return int(u.Handle*7) % stops
}

// transportLoopUnloadStart is the same spread for the drop box, offset by the
// leg's retry counter so a refused mark walks forward instead of being asked
// again.
func transportLoopUnloadStart(u *units.Unit, retries uint32, stops int) int {
	if stops <= 1 {
		return 0
	}
	return (transportLoopBerthStart(u, stops) + transportLoopPick(retries, stops)) % stops
}

func transportLoopBerth(u *units.Unit, qb *QueueBinding, stops [][2]numeric.Fixed, start int) (numeric.Fixed, numeric.Fixed, bool) {
	if len(stops) == 0 {
		return 0, 0, false
	}
	if start < 0 {
		start = 0
	}
	type point struct{ x, z numeric.Fixed }
	var held []point
	if u != nil && qb != nil && qb.World != nil {
		if walk := qb.World.ForEachUnitHook(); walk != nil {
			walk(func(_ pool.Handle, other *units.Unit) bool {
				if other == nil || other.Dying || other.Handle == u.Handle || other.Def == nil || !other.Def.CanLoad {
					return scanNext
				}
				x, z := other.X, other.Z
				if q := QueueOfUnit(other); q != nil {
					if h := q.Head(); h != nil && (h.GoalX != 0 || h.GoalZ != 0) {
						x, z = h.GoalX, h.GoalZ
					}
				}
				held = append(held, point{x: x, z: z})
				return scanNext
			})
		}
	}
	for i := 0; i < len(stops); i++ {
		s := stops[(start+i)%len(stops)]
		free := true
		for _, t := range held {
			dx, dz := s[0]-t.x, s[1]-t.z
			if dx < 0 {
				dx = -dx
			}
			if dz < 0 {
				dz = -dz
			}
			if dx < transportLoopBerthClear && dz < transportLoopBerthClear {
				free = false
				break
			}
		}
		if free {
			return s[0], s[1], true
		}
	}
	s := stops[start%len(stops)]
	return s[0], s[1], true
}

// transportLoopPick maps the retry counter onto the live candidate list. The
// list is rebuilt from the world every time it is asked for, so its length
// changes as units move in and out; a plain modulo keeps the walk inside it
// while still stepping forward after a refusal.
func transportLoopPick(retries uint32, n int) int {
	if n <= 1 {
		return 0
	}
	i := int(retries) % n
	if i < 0 {
		i = 0
	}
	return i
}

// otherFootprintSpan is the cells another unit occupies, in whole cells.
// A structure is anchored at its lower-left corner and grows up-right; a mobile
// unit is anchored at its centre. Treating a structure as centre-anchored
// shifted every obstacle by half its footprint, which left cells that looked
// free but sat on top of the building.
func otherFootprintSpan(u *units.Unit, cx, cz, fx, fz int32) (int32, int32, int32, int32) {
	mobile := true
	if u != nil && u.Def != nil {
		mobile = u.Def.CanMove
	}
	if mobile {
		return cx - fx/2, cx + (fx - fx/2) - 1, cz - fz/2, cz + (fz - fz/2) - 1
	}
	return cx, cx + fx - 1, cz, cz + fz - 1
}

// footprintCells is the unit's ground footprint in whole cells. A definition
// that declares nothing occupies one cell.
func footprintCells(u *units.Unit) (int32, int32) {
	if u == nil || u.Def == nil {
		return 1, 1
	}
	fx, fz := int32(u.Def.FootprintX), int32(u.Def.FootprintZ)
	if fx < 1 {
		fx = 1
	}
	if fz < 1 {
		fz = 1
	}
	return fx, fz
}

// transportLoopStopSpacing is the gap between drop stops, in cells. Three cells
// leaves a whole footprint plus a cell of clearance between neighbours.
const transportLoopStopSpacing = 3

// transportLoopStops lists the drop stops inside the box, farthest from the box
// centre first.
//
// This is the manual gesture the loop imitates: hold the unload key, click a row
// of spots across the ground, and the carrier works the row one click at a time.
// Each stop gets its own unload record, so a stop the carrier cannot use hands
// over to the next one and the approach leg drives the hull there.
//
// The ladder is anchored on the box, never on the hull. A fan computed around
// the hull and then clamped into the box collapses onto the near edge whenever
// the carrier stands outside it — which is the normal case for a ship and an
// inland drop box — so every mark landed on the same strip of sand.
// transportLoopGroundFits reports whether the cargo can stand at this point.
// A load/drop box drawn across a coastline contains open sea, and a drop that
// hands a ground unit a water cell is answered by the script retrying the same
// tile forever: the hull then looks like it "keeps trying to unload" at every
// stop while nothing ever comes off. Flying, floating and amphibious cargo has
// no such constraint and passes everywhere.
func transportLoopGroundFits(qb *QueueBinding, cargo *units.Unit, x, z numeric.Fixed) bool {
	if cargo == nil || cargo.Def == nil {
		// Nothing to check against: the caller is walking the box for a hull
		// whose cargo list cannot be resolved, and refusing every mark there
		// would park a working loop.
		return true
	}
	if cargo.Def.CanFly || cargo.Def.Floater || cargo.Def.Amphibious || cargo.Def.CanHover {
		return true
	}
	if qb == nil || qb.World == nil || qb.World.TerrainHeightHook() == nil || qb.World.SeaLevelHook() == nil {
		return true
	}
	y, ok := qb.World.TerrainHeightHook()(x, z)
	if !ok {
		return true
	}
	// Terrain heights and the header's sea level are both whole world units.
	return int32(y.Floor()) >= int32(qb.World.SeaLevelHook()())
}

// transportLoopTopCargo is the piece the next drop hands over: the retail
// executor drops one per record and the cargo list is LIFO.
func transportLoopTopCargo(u *units.Unit, qb *QueueBinding) *units.Unit {
	if u == nil || len(u.Attachment.Cargo) == 0 || qb == nil {
		return nil
	}
	lookup := qb.LookupHook()
	if lookup == nil {
		return nil
	}
	return lookup(u.Attachment.Cargo[len(u.Attachment.Cargo)-1])
}

func transportLoopStops(rect transportLoopRect, qb *QueueBinding, cargo *units.Unit, ox, oz numeric.Fixed) [][2]numeric.Fixed {
	if rect.W <= 0 || rect.H <= 0 {
		return nil
	}
	const pxPerTile = int32(16)
	step := numeric.Fixed(int64(transportLoopStopSpacing*pxPerTile) << 16)
	if step <= 0 {
		return nil
	}
	// A mark with a unit already standing on it is not a mark: the drop script
	// retries the same tile forever, so handing it over parks the order there.
	// The carriers' own footprints are included on purpose — a mark under the
	// hull is never where the cargo goes.
	const pxPerTile32 = int32(16)
	type box struct{ x0, x1, z0, z1 int32 }
	var taken []box
	if qb != nil && qb.World != nil {
		if walk := qb.World.ForEachUnitHook(); walk != nil {
			walk(func(_ pool.Handle, other *units.Unit) bool {
				if other == nil || other.Dying {
					return scanNext
				}
				fx, fz := footprintCells(other)
				cx := int32(other.X.Raw() >> 16)
				cz := int32(other.Z.Raw() >> 16)
				x0, x1, z0, z1 := otherFootprintSpan(other, cx, cz, fx*pxPerTile32, fz*pxPerTile32)
				const margin = pxPerTile32
				taken = append(taken, box{x0: x0 - margin, x1: x1 + margin, z0: z0 - margin, z1: z1 + margin})
				return scanNext
			})
		}
	}
	blocked := func(x, z numeric.Fixed) bool {
		cx := int32(x.Raw() >> 16)
		cz := int32(z.Raw() >> 16)
		for _, t := range taken {
			if cx >= t.x0 && cx <= t.x1 && cz >= t.z0 && cz <= t.z1 {
				return true
			}
		}
		return false
	}
	// Ranked outwards from the hull itself, not from the box centre: the
	// carrier has already driven here, and the whole point of a drop box is to
	// unload where it stands. Ranking from the centre sent it across the box
	// for the first piece of every load, which reads as "it ignores the near
	// ground and goes for the far".
	//
	// The lattice is phased on the hull for the same reason. Anchored on the
	// box corner, the nearest lattice point could sit a whole spacing away from
	// the carrier and the closest free ground beside it was never a candidate
	// at all.
	nearX := ox - rect.X
	nearZ := oz - rect.Z
	if nearX > 0 && step > 0 {
		nearX = nearX % step
	}
	if nearZ > 0 && step > 0 {
		nearZ = nearZ % step
	}
	type stop struct {
		x, z numeric.Fixed
		d    int64
		tie  int64
	}
	var ranked []stop
	for z := rect.Z + nearZ; z <= rect.Z+rect.H; z += step {
		for x := rect.X + nearX; x <= rect.X+rect.W; x += step {
			if blocked(x, z) || !transportLoopGroundFits(qb, cargo, x, z) {
				continue
			}
			dx := int64(x - ox)
			dz := int64(z - oz)
			// A fixed tie-break keeps the order identical on every pass, so the
			// nearest mark a carrier just refused is the same one it refuses
			// next tick instead of a different one with the same distance.
			ranked = append(ranked, stop{x: x, z: z, d: dx*dx + dz*dz, tie: int64(z)<<32 ^ int64(x)})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].d != ranked[j].d {
			return ranked[i].d < ranked[j].d
		}
		return ranked[i].tie < ranked[j].tie
	})
	out := make([][2]numeric.Fixed, len(ranked))
	for i, st := range ranked {
		out[i] = [2]numeric.Fixed{st.x, st.z}
	}
	return out
}

// transportLoopApproachTimeout is how long the approach phase insists on
// reaching the drop box before it hands the drop over anyway. A carrier that
// cannot path in can still be unloaded by the retail executor's own approach
// logic; giving up the wait keeps a blocked loop from parking forever.
// transportLoopApproachSlack is how close to the drop box counts as arrival.
// Eight cells covers a hull's own radius, so a ship that beaches against an
// inland box is already there.
const transportLoopApproachSlack = numeric.Fixed(8 << 16)

const transportLoopApproachTimeout = 90

// transportLoopAirApproachTimeout is the same window for a flying hull. A
// flight leg covers ground at cruise speed and has no path failure to report,
// so the ground window (three seconds) expires mid-flight and the drop is
// armed from far outside the arm's reach — the script then answers by doing
// nothing at all, which reads as the aircraft idling over the pad.
const transportLoopAirApproachTimeout = 360

// transportLoopApproachBudget is the travel window the carrier's own mover
// gets, in ticks.
func transportLoopApproachBudget(u *units.Unit) uint32 {
	if u != nil && u.Def != nil && u.Def.CanFly {
		return transportLoopAirApproachTimeout
	}
	return transportLoopApproachTimeout
}

// transportLoopDropFan is how many drop marks one unload leg spreads over the
// box. Ten is the most a retail transport arm carries before its own counter
// caps, and a wider fan than that only piles marks on the same few cells.
const transportLoopDropFan = 8

// transportLoopApproachRefresh re-installs the approach goal this often. The
// goal is a point payload, and re-issuing it resets the path, so a carrier
// drifting around a cluttered coastline does not keep a stale path.
const transportLoopApproachRefresh = 24

// CancelTransportLoopMatching drops this carrier's transport loop records whose
// two rectangles match words' first eight words exactly. The shared zone layer
// calls it when a seat deletes an area: a loop whose box no longer exists keeps
// driving a route nobody marked, so deleting the area has to stop the traffic on
// it in the same command.
func CancelTransportLoopMatching(u *units.Unit, words []uint32) int {
	if u == nil || len(words) < transportLoopWords {
		return 0
	}
	q := QueueForUnit(u)
	if q == nil {
		return 0
	}
	id := Lookup("Transport_Loop")
	if id == 0 {
		return 0
	}
	removed := 0
	for i := len(q.primary) - 1; i >= 0; i-- {
		n := q.primary[i]
		if n == nil || n.ID != id || len(n.RetailSubtypeWords32) < transportLoopWords {
			continue
		}
		same := true
		for k := 0; k < transportLoopWords; k++ {
			if n.RetailSubtypeWords32[k] != words[k] {
				same = false
				break
			}
		}
		if !same {
			continue
		}
		q.unlinkPrimary(n)
		removed++
	}
	return removed
}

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
		// The drop box is walked clear while the hull is away collecting, the way
	// it always was: the cell a piece lands on is wanted back for the next
	// drop, and a box that keeps its cargo parked fills up after a few runs.
	// The walk itself skips anything already under a move order, so the cadence
	// only decides how promptly a new landing is dealt with.
		if tick%15 == 0 {
			transportLoopClearDropBox(u, q.Binding(), drop, pickup, tick)
		}
		// Top the load box up: a piece already taken leaves a hole behind, and
		// the column has to close on it, or the hull works a box that empties
		// from the front. Polled every thirty ticks so the pull is not re-issued
		// on every pass.
		if tick%30 == 0 {
			transportLoopFillBox(u, q.Binding(), pickup, tick)
		}
		// Load in two beats: get inside the box, then fire the pickup. The pickup
		// executor loads units the hull is already standing beside, so firing it
		// from across the map burns one cycle and changes nothing. "Inside" and
		// not "close to": two cells of slack let a hull park on the rim and then
		// creep from piece to piece, one short move per pickup, which reads as
		// the transport never quite arriving. One goal at the berth, and the
		// hull is done moving until the box itself is empty.
		// A load box the hull cannot enter (an inland box and a ship) times out
		// and loads from where it stands, so a bad box cannot park the loop.
		if !pickup.inside(u.X, u.Z) && n.Flags&transportLoopFlagLoadApproachDone == 0 {
			if n.Param1 == 0 {
				n.Param1 = tick
			}
			if tick-n.Param1 <= transportLoopApproachBudget(u) {
				// Head for the centre of the load box: that is where a manual
				// order parks the hull, and it puts the hold within reach of the
				// most cargo. A box the hull cannot enter still falls through on
				// the approach budget and loads from where it stands.
				// A berth clear of the other carriers, not the centre: every
				// ship on the route drove at the centre and they jostled for
				// one tile while the rest of the box stood empty.
				x, z := pickup.center()
				if stops := transportLoopStops(pickup, q.Binding(), nil, u.X, u.Z); len(stops) != 0 {
					if bx, bz, ok := transportLoopBerth(u, q.Binding(), stops, transportLoopBerthStart(u, len(stops))); ok {
						x, z = bx, bz
					}
				}
				if n.Param3 == 0 || tick-n.Param3 > transportLoopApproachRefresh || x != n.GoalX || z != n.GoalZ {
					installTransportGoal(u, n, x, u.Y, z, 0)
					n.GoalX, n.GoalZ = x, z
					n.Param3 = tick
				}
				// One pass per tick. The leg is re-read every pass, so an
				// arrival is noticed on the tick it happens.
				n.Deadline = int32(tick + 1)
				n.DynamicGate |= gateDeadline
				return 2
			}
			// The window is spent: load from where the hull floats and stop
			// driving at a box it cannot enter.
			n.Flags |= transportLoopFlagLoadApproachDone
		}
		// Load first, unload second: a carrier that already holds something
		// still tops up from the box while a slot is free. Jumping straight to
		// the drop on a non-empty cargo list was a silent dead end — a hull
		// whose drop box has no legal cell for the cargo sat on the approach
		// arm forever, which reads as "the order did nothing".
		// One fresh list per pass, nearest first, rebuilt from the ground every
		// tick. The record only remembers how far down the list it has got
		// (RetailSubtypeUnitB), so nothing about the contents is ever cached.
		cands := transportLoopCandidates(u, pickup)
		if len(cands) == 0 {
			// An unbound queue (headless tests) keeps the captured snapshot.
			if c := transportLoopNextCandidate(u, n); c != nil {
				cands = []*units.Unit{c}
			}
		}
		cursor := n.RetailSubtypeUnitB
		if cursor == transportLoopAllTried || int(cursor) >= len(cands) {
			cursor = transportLoopAllTried
		}
		var target *units.Unit
		if cursor != transportLoopAllTried {
			target = cands[int(cursor)]
		}
		// A refusal count at the cap ends the leg even when the capacity field
		// still claims room: the real limit is the carrier's own, and the field
		// is the engine's.
		if target == nil || !transportLoopHasRoom(u) || n.GuardY >= transportLoopLoadGiveUp {
			if len(u.Attachment.Cargo) != 0 {
				n.Param1, n.Param3 = 0, 0 // a fresh approach window
				n.RetailSubtypeUnitB = 0  // the next visit starts at the near end
				n.Phase = 2
				n.Deadline = int32(tick + 1)
				n.DynamicGate |= gateDeadline
				return 2
			}
			target = nil
		}
		if target != nil {
			// One pickup at a time. The arm now runs every tick, so queueing a
			// fresh record while the previous one is still ahead of the loop
			// would stack copies of the same order.
			if transportLoopPendingPickup(u) {
				n.Deadline = int32(tick + 1)
				n.DynamicGate |= gateDeadline
				return 2
			}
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
			n.RetailSubtypeUnitB = cursor // where this attempt sits in the list
			// The cargo count at hand-off is the only honest success test. A
			// multi-slot hull that already holds something would otherwise read
			// a refused pickup as "loaded", and a one-slot hull would read a
			// successful one as "nothing happened".
			n.GuardX = int16(len(u.Attachment.Cargo))
			n.Param3 = 0 // the hand-off window starts on the next pass
			q.PushHead(id, NewNodeForOrder(id, target.Handle, target.X, target.Y, target.Z, tick, u.Handle, false))
			n.Phase = 1
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		// Nothing in the box and nothing aboard: stand by where the hull is.
		// A carrier that drove at an empty box on spec is what made a route of
		// four transports look like transports wandering about — each arrival
		// parked on a berth the next one then had to drive around, and none of
		// them had anything to lift. The scan is remote (the radius covers the
		// whole box), so standing by loses no information: the moment a piece
		// walks in or finishes building, the next pass sees it and the line
		// answers together.
		// The status is reported on a one-second beat, not every tick, and the
		// same beat re-opens the list so a box that fills up is answered
		// without a manual nudge.
		if n.Param1 == 0 || tick-n.Param1 > 30 {
			workStatus(u, statusCant, transportLoopEmptyAreaText)
			n.Param1 = tick
			n.RetailSubtypeUnitB = 0
		}
		n.Deadline = int32(tick + transportLoopIdleRescan)
		n.DynamicGate |= gateDeadline
		return 2
		// Every pass re-arms one tick ahead. The scan reads the ground fresh on
		// each pass, and a box that someone fills a second from now has to be
		// answered on the next tick, not after the generic backoff.
		n.Deadline = int32(tick + 1)
		n.DynamicGate |= gateDeadline
		return 2
	case 1:
		if len(u.Attachment.Cargo) > int(n.GuardX) {
			n.RetailSubtypeUnitA = 0 // the reservation is spent
			n.GuardY = 0             // this hull can still take cargo
			// The list cursor is kept, not rewound: a unit the ground already
			// refused stays refused, and re-trying it before every later load
			// is what would make a multi-slot hold crawl. A fresh visit from
			// the drop box rewinds it.
			// Hold full: leave at once. A one-slot carrier — every VTOL — has
			// nothing left to do here, and making it walk back through the load
			// scan before leaving is what made it sit on the pickup spot for
			// seconds after the unit was already aboard. The scan only exists to
			// top up a hull that still has a free slot.
			if !transportLoopHasRoom(u) {
				n.Param1, n.Param2, n.Param3 = 0, 0, 0
				n.Phase = 2
				n.Deadline = int32(tick + 1)
				n.DynamicGate |= gateDeadline
				return 2
			}
			// A free slot remains: go back to the load scan, which keeps taking
			// units until the hold is full the way a manual load does.
			n.Param1, n.Param3 = 0, 0 // a fresh load approach window
			n.Phase = 0
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		if transportLoopPendingPickup(u) {
			// The pickup executor is running: look again next tick instead of
			// taking the generic 30-45 tick backoff, which read as "it moves
			// once every few seconds".
			if n.Param3 == 0 {
				n.Param3 = tick // the hand-off window starts here
			}
			if tick-n.Param3 > transportLoopPickupBudgetTicks {
				// Nothing came aboard and the executor is still queued: it has
				// given up on this unit and re-armed itself. Cut it loose and
				// step down the list instead of waiting on it for ever.
				transportLoopCancelPickup(u)
				n.Param3 = 0
				n.Param1 = 0
				n.RetailSubtypeUnitA = 0
				if n.GuardY < transportLoopLoadGiveUp {
					n.GuardY++
				}
				if n.RetailSubtypeUnitB != transportLoopAllTried {
					n.RetailSubtypeUnitB++
				}
				n.Phase = 0
				n.Deadline = int32(tick + 1)
				n.DynamicGate |= gateDeadline
				return 2
			}
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		// The pickup ended with the cargo list exactly as it was: the ground
		// refused this one. Which reason it was does not matter and is not
		// guessed at — out of reach for this hull's own arm, a script with no
		// arm at all, an unloadable mix, a blocked tile. The list is walked down
		// one entry at a time and the loop never picks the same unit twice in a
		// row, so a box that holds one bad neighbour no longer parks the carrier
		// on it for ever.
		n.RetailSubtypeUnitA = 0 // the reservation is spent
		if n.GuardY < transportLoopLoadGiveUp {
			n.GuardY++
		}
		if n.RetailSubtypeUnitB != transportLoopAllTried {
			n.RetailSubtypeUnitB++
		}
		n.Param1, n.Param3 = 0, 0
		n.Phase = 0
		n.Deadline = int32(tick + 1)
		n.DynamicGate |= gateDeadline
		return 2
	case 2:
		// A second pass after the box refused every mark looks just outside it.
		if n.GuardX != 0 {
			drop = transportLoopWideRect(drop)
		}
		// The retail unload drops the cargo the tick it runs, so the carrier has
		// to be inside the drop box first. A carrier that cannot path there in
		// time still gets the drop: the unload executor owns its own approach.
		if n.Param3 == 0 {
			n.Param3 = tick // the approach window starts here
			n.CachedX, n.CachedY = transportLoopCoarse(u.X), transportLoopCoarse(u.Z)
		} else if px, pz := transportLoopCoarse(u.X), transportLoopCoarse(u.Z); px != n.CachedX || pz != n.CachedY {
			// Still covering ground, so the window restarts. A fixed budget
			// counted from the load box expired in mid-journey on every long
			// leg, the drop was armed over open water, and the hull spent the
			// whole trip failing to put a ground unit down at sea — the case
			// where it "tries to unload out on the water and never reaches the
			// drop box". The window now measures standing still, not distance.
			n.CachedX, n.CachedY = px, pz
			n.Param3 = tick
		}
		// Walk the previous cargo out while this leg is still travelling. Doing
		// it only on arrival left every unit that had not finished its carrier
		// hand-off at that one moment standing in the box for ever, and each one
		// pushed a mark out of the landing band.
		// Polled every fifteen ticks, not every pass: the walk is a full sweep
		// of the world and every carrier on the route runs one, so a route of
		// twenty transports was paying twenty world sweeps per tick for a box
		// that changes once every few seconds. The drop path still clears on
		// demand when the marks run out.
		if tick%15 == 0 {
			transportLoopClearDropBox(u, q.Binding(), drop, pickup, tick)
		}
		// One fresh walk per pass. The marks are read off the ground as it
		// stands this very tick — nothing about them is stored on the record or
		// on the queue.
		stops := transportLoopStops(drop, q.Binding(), transportLoopTopCargo(u, q.Binding()), u.X, u.Z)
		// The berth this carrier works the box from. It walks the marks from
		// its own retry index and passes over the ones another carrier holds,
		// so two ships no longer fight over the same tile.
		var stopX, stopZ numeric.Fixed
		haveStop := false
		if len(stops) != 0 {
			if bx, bz, ok := transportLoopBerth(u, q.Binding(), stops, transportLoopUnloadStart(u, n.Param2, len(stops))); ok {
				stopX, stopZ, haveStop = bx, bz, true
			}
		}
		// In the box, or close enough to the mark that the arm can reach it.
		// Standing eight cells outside the rim is neither: the drop script only
		// touches a point it can reach from where the hull actually sits.
		// Inside the box is arrival. Not "close enough by some number": how far
		// a hull can reach is the carrier's own business — a boom script, a
		// flight, a modified script with no arm at all — and any constant picked
		// here would be wrong for every hull that does not match it. A box the
		// hull cannot enter still gets its drop when the approach window runs
		// out, from where it stands, and the executor decides what it can touch.
		arrived := drop.near(u.X, u.Z, transportLoopParkSlack)
		// Only a hull that has reached the box may run its window out and drop
		// from where it stands. A carrier still crossing open water has not
		// arrived at anything: counting its window down there is what made a
		// loaded hull stop in mid-sea and "try" to put cargo down on water it
		// can never land on.
		near := drop.near(u.X, u.Z, transportLoopApproachSlack)
		overdue := near && tick-n.Param3 > transportLoopApproachBudget(u)
		if arrived || overdue {
			n.Param1 = 0
			n.Param3 = tick
			n.Phase = 3
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		// Outside the box the goal is the box, not the nearest free mark: the
		// marks are ranked from the hull and re-ranked as it moves, so chasing
		// one made the carrier stop and start on the way there.
		x, z := drop.nearest(u.X, u.Z)
		if arrived && haveStop {
			x, z = stopX, stopZ
		}
		// Re-install only when the mark actually changes. The ladder is rebuilt
		// from the ground every tick, so a tile that just filled with somebody
		// else's unit drops out of it and the next nearest mark takes over on
		// that same tick.
		if n.Param1 == 0 || x != n.GoalX || z != n.GoalZ {
			installTransportGoal(u, n, x, u.Y, z, groundUnloadRadius(u))
			n.GoalX, n.GoalZ = x, z
			n.Param1 = tick
		}
		// Same as the load leg, and the same cadence: one pass per tick. The
		// marks are re-read every pass, so the moment the carrier's own cargo
		// is walked off a tile that tile is usable again on the next tick.
		n.Deadline = int32(tick + 1)
		n.DynamicGate |= gateDeadline
		return 2
	case 3:
		if n.GuardX != 0 {
			drop = transportLoopWideRect(drop)
		}
		id := transportLoopUnloadID(u)
		if id == 0 {
			return 7
		}
		// Drop the approach goal before the retail executor installs its own,
		// otherwise the loop's point payload keeps pulling the carrier back
		// into the box during the return leg.
		releaseGoal(u, n)
		// The point handed to the drop is the box point nearest the hull.
		// Whatever answers it — the retail executor, a plain arm script, or a
		// modified script with a reach limit of its own — reaches from the
		// hull, so the nearest box point is the one every carrier can actually
		// touch. Preferring the emptiest cell first handed out points the arm
		// could not reach, and such a script answers by doing nothing at all,
		// which is indistinguishable from a dead order.
		// One record at the current stop, taken from the ladder of marks spread
		// across the box. A carrier that cannot use a stop moves down the ladder
		// and drives to the next one; several records in flight would all bind
		// the same head cargo and answer with the same aim.
		x, z := drop.nearest(u.X, u.Z)
		stops := transportLoopStops(drop, q.Binding(), transportLoopTopCargo(u, q.Binding()), u.X, u.Z)
		if len(stops) != 0 {
			// Nearest free ground, re-read on this tick, walked from this
			// carrier's retry index: a mark that refused the last piece is
			// stepped over instead of being asked again and again.
			if bx, bz, ok := transportLoopBerth(u, q.Binding(), stops, transportLoopUnloadStart(u, n.Param2, len(stops))); ok {
				x, z = bx, bz
			}
		} else {
			// Every mark is covered, usually by this loop's own earlier drops.
			// Walk them out instead of aiming at a covered tile: a covered tile
			// is exactly the case the drop script answers by retrying it forever.
			transportLoopClearDropBox(u, q.Binding(), drop, pickup, tick)
		}
		q.PushHead(id, NewNodeForOrder(id, 0, x, u.Y, z, tick, u.Handle, false))
		n.Param3 = tick // heartbeat: when the drop record was armed
		n.Phase = 4
		n.Deadline = int32(tick + 1)
		n.DynamicGate |= gateDeadline
		return 2
	case 4:
		if len(u.Attachment.Cargo) == 0 {
			// The drop landed: walk the cargo out of the box so the next drop has
			// ground to use. Leaving it parked is what filled the reachable band
			// with the loop's own cargo and turned the box into a deadlock once
			// the arm could no longer find a free cell.
			// No throttle: the walk-out skips anything already walking, so a
			// repeated call only picks up the units the previous one could not
			// move yet.
			transportLoopClearDropBox(u, q.Binding(), drop, pickup, tick)
			// Re-read the ground from the hull on the next pass instead of
			// stepping down a ladder: the cell just used is occupied now, so the
			// walk drops it by itself and the next nearest becomes the head.
			n.Param2 = 0
			n.Param1, n.Param3 = 0, 0                     // a fresh load leg
			n.RetailSubtypeUnitB = 0                      // and a fresh load list, from the near end
			n.GuardY = 0                                  // and a clean refusal count
			n.Flags &^= transportLoopFlagLoadApproachDone // a fresh approach window
			n.Phase = 0
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		if transportLoopPendingUnload(u) {
			n.Param3 = tick
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		// The drop record is gone while cargo is still aboard: either another
		// item is waiting in the cargo list (the retail executor drops one per
		// record, and the list is LIFO) or the executor gave up after its own
		// attempts. Re-arm the same box once the settle window passes, with a
		// bounded budget so an unreachable box cannot hold the loop forever.
		// The settle window is measured in ticks but polled every tick: a
		// one-slot hull whose cargo landed has nothing to wait for, and the
		// generic backoff here is what parked it on the drop pad.
		if tick-n.Param3 < transportLoopUnloadSettleTicks {
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		// Step down the ladder. A stop this carrier cannot use hands over to the
		// next mark, and the approach leg drives the hull there before the drop
		// is re-armed.
		n.Param2++
		if int(n.Param2) >= int(transportLoopUnloadRetries) {
			n.Param2 = 0
			if n.GuardX == 0 {
				// Every mark in the player's box was refused. Try the ground
				// just outside it once before giving up: the box is often full
				// of this route's own earlier drops, and the cargo does land
				// two cells further out.
				n.GuardX = 1
				n.Param1, n.Param3 = 0, 0
				n.Phase = 2
				n.Deadline = int32(tick + 1)
				n.DynamicGate |= gateDeadline
				return 2
			}
			// Both the box and its surroundings refused every mark. Do not
			// unlink the record: a record that disappears leaves a loaded hull
			// standing still with no route, which reads as a dead order and
			// cannot be revived without redrawing both boxes. Park the leg on a
			// cooldown and try the drawn box again from the near end.
			workStatus(u, statusCant, transportLoopNoDropCellText)
			n.GuardX = 0
			n.Param2 = 0
			n.Param1, n.Param3 = 0, 0
			n.Phase = 2
			n.Deadline = int32(tick + transportLoopUnloadCooldown)
			n.DynamicGate |= gateDeadline
			return 2
		}
		n.Param1, n.Param3 = 0, 0 // re-open the approach window
		n.Phase = 2
		n.Deadline = int32(tick + 1)
		n.DynamicGate |= gateDeadline
		return 2
	}
	return 7
}
