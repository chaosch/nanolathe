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
	"sort"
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

// nearest clamps a point into the box. The approach leg steers for this instead
// of for a drop cell: the drop cell is derived from the hull's own position and
// bounded by the arm, so chasing it made the carrier follow a point that moved
// with every step. The nearest box point is fixed, parks the hull against the
// box, and leaves the placement search the widest reachable area.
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
	var best *units.Unit
	bestDist := int64(-1)
	walk(cx, cz, radius, func(_ pool.Handle, candidate *units.Unit) bool {
		if candidate == nil || candidate.Handle == u.Handle || candidate.Dying {
			return scanNext
		}
		if candidate.Attachment.Carrier != 0 {
			return scanNext
		}
		if !rect.inside(candidate.X, candidate.Z) || !admit(u, candidate) {
			return scanNext
		}
		if _, taken := claims[candidate.Handle]; taken {
			return scanNext
		}
		dx := int64(candidate.X - u.X)
		dz := int64(candidate.Z - u.Z)
		dist := dx*dx + dz*dz
		if bestDist < 0 || dist < bestDist {
			best, bestDist = candidate, dist
		}
		return scanNext
	})
	return best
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
	return true
}

// transportLoopHasRoom reports whether the carrier can take one more unit.
// A missing/zero transportcapacity reads as a single slot: the loop must still
// work for the smallest hull, which is exactly the case a zero capacity used
// to refuse outright.
func transportLoopHasRoom(u *units.Unit) bool {
	if u == nil || u.Def == nil {
		return false
	}
	capacity := int(u.Def.TransportCapacity)
	if capacity <= 0 {
		capacity = 1
	}
	return len(u.Attachment.Cargo) < capacity
}

// transportLoopScanWide is the last-resort pass. It repeats the rectangle walk
// with every content-level property removed except the three the loop cannot
// function without: live, not the carrier, not already aboard something. When
// the strict pass comes back empty because a definition disagrees about what
// may be carried, this pass still hands the box's contents to the pickup
// executor, which owns the real attach decision.
func transportLoopScanWide(u *units.Unit, rect transportLoopRect) *units.Unit {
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
	var best *units.Unit
	bestDist := int64(-1)
	walk(cx, cz, radius, func(_ pool.Handle, candidate *units.Unit) bool {
		if candidate == nil || candidate.Handle == u.Handle || candidate.Dying {
			return scanNext
		}
		if candidate.Attachment.Carrier != 0 {
			return scanNext
		}
		if !rect.inside(candidate.X, candidate.Z) {
			return scanNext
		}
		if _, taken := claims[candidate.Handle]; taken {
			return scanNext
		}
		dx := int64(candidate.X - u.X)
		dz := int64(candidate.Z - u.Z)
		dist := dx*dx + dz*dz
		if bestDist < 0 || dist < bestDist {
			best, bestDist = candidate, dist
		}
		return scanNext
	})
	return best
}

// transportLoopScanFull repeats the rectangle test over every live unit
// through the whole-map walk. The radius walk is a sector-index query: when a
// binding's spatial grid disagrees about the carrier's own coordinates the
// sector window can come back empty even though the box is full of units. This
// pass has no window at all, so it is the answer when the other two return nil.
func transportLoopScanFull(u *units.Unit, rect transportLoopRect) *units.Unit {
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
	var best *units.Unit
	bestDist := int64(-1)
	walk(func(_ pool.Handle, candidate *units.Unit) bool {
		if candidate == nil || candidate.Handle == u.Handle || candidate.Dying {
			return scanNext
		}
		if candidate.Attachment.Carrier != 0 {
			return scanNext
		}
		if !rect.inside(candidate.X, candidate.Z) {
			return scanNext
		}
		if _, taken := claims[candidate.Handle]; taken {
			return scanNext
		}
		dx := int64(candidate.X - u.X)
		dz := int64(candidate.Z - u.Z)
		dist := dx*dx + dz*dz
		if bestDist < 0 || dist < bestDist {
			best, bestDist = candidate, dist
		}
		return scanNext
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
const transportLoopUnloadSettleTicks = 6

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

// transportLoopRescanMin/Max bound the idle rescan interval. A loop parked on
// an empty rectangle is doing no work, so it resamples a few times a second
// instead of every tick.
const (
	transportLoopRescanMin = 6
	transportLoopRescanMax = 10
)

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

// transportLoopUnloadID is the unload executor the carrier's movement class
// selects.
func transportLoopUnloadID(u *units.Unit) ID {
	if u != nil && u.Def != nil && u.Def.CanFly {
		return Lookup("VTOL_Unload")
	}
	return Lookup("Ground_Unload")
}

// transportLoopOpenCell returns an anchor inside the box where the cargo fits
// whole, clear of everything already standing there, and within the carrier's
// boom reach.
//
// Two facts in CORTSHIP.bos decide this function.
//
// The arm is short and its limit is hard. TransportDrop opens with
// boomcalcunload(position, groundHeight + unitHeight), which sets
// `Static_Var_4 = Static_Var_1 < [150]` on the boom length in world units, and
// the entire drop sits inside `if(Static_Var_4)`. A target beyond that limit is
// not refused with an error: the script does nothing, the cargo stays aboard,
// and the carrier asks again for the same far cell forever. Checking every
// corner of the box instead of the arm's own reach is what made the loop look
// dead while it was in fact aiming out of range.
//
// A dropped unit is left where the arm ends, so the cell has to be free for the
// cargo's whole footprint. The script retries `drop-unit` in a
// `while(get UNIT_XZ(cargo) == get PIECE_XZ(link))` loop, and aiming at an
// occupied cell parks it in that loop with nothing left to observe.
//
// World units and tiles differ by 16: one world unit is one numeric.Fixed, one
// tile is 16 world units, and FootprintX/Z is authored in tiles. Reading the
// footprint as world units made every obstacle six units wide instead of six
// tiles, so nearly every cell tested free and the same spot won every time.
func transportLoopOpenCell(carrier *units.Unit, qb *QueueBinding, rect transportLoopRect, cargo *units.Unit, skip int) (numeric.Fixed, numeric.Fixed, bool) {
	if qb == nil || qb.World == nil {
		return 0, 0, false
	}
	walk := qb.World.ForEachUnitHook()
	if walk == nil {
		return 0, 0, false
	}
	// A map tile is 16 world units.
	const pxPerTile = int32(16)
	// The script refuses a target past 150 world units, and the boom has to
	// cover the height difference between hull and ground as well, so the
	// horizontal budget stops short of the limit.
	const reach = int64(130)
	type cellBox struct {
		x0, x1, z0, z1 int32
	}
	var taken []cellBox
	// Only the cargo still in this carrier's hold is not an obstacle. Testing
	// Attachment.Carrier instead was wrong: a unit dropped a moment ago keeps
	// its carrier reference until the script's detach lands, so it was skipped
	// while it was in fact standing in the box — and the next drop went straight
	// back onto it.
	aboard := make(map[pool.Handle]bool, 4)
	if carrier != nil {
		for _, h := range carrier.Attachment.Cargo {
			aboard[h] = true
		}
	}
	walk(func(_ pool.Handle, other *units.Unit) bool {
		if other == nil || other.Dying {
			return scanNext
		}
		if other == cargo || aboard[other.Handle] {
			return scanNext
		}
		fx, fz := footprintCells(other)
		cx := int32(other.X.Raw() >> 16)
		cz := int32(other.Z.Raw() >> 16)
		const margin = pxPerTile // one tile of clearance around every obstacle
		x0, x1, z0, z1 := otherFootprintSpan(other, cx, cz, fx*pxPerTile, fz*pxPerTile)
		taken = append(taken, cellBox{x0: x0 - margin, x1: x1 + margin, z0: z0 - margin, z1: z1 + margin})
		return scanNext
	})
	fw, fh := footprintCells(cargo)
	fw *= pxPerTile
	fh *= pxPerTile
	step := pxPerTile // search on the tile grid
	overlaps := func(b cellBox) bool {
		for _, t := range taken {
			if b.x0 <= t.x1 && b.x1 >= t.x0 && b.z0 <= t.z1 && b.z1 >= t.z0 {
				return true
			}
		}
		return false
	}
	// Ground kind: a cargo that sits below the water line needs a wet cell, one
	// above it needs dry land.
	terrain := qb.World.TerrainHeightHook()
	seaLevel := qb.World.SeaLevelHook()
	var cargoY numeric.Fixed
	if cargo != nil {
		cargoY = cargo.Y
	} else {
		cargoY = rect.Z
	}
	wantsWater := false
	matchGround := cargo != nil && seaLevel != nil
	if matchGround {
		wantsWater = int32(cargoY.Raw()>>16) < int32(seaLevel())
	}
	midX := int32((rect.X + rect.W/2).Raw() >> 16)
	midZ := int32((rect.Z + rect.H/2).Raw() >> 16)
	// Hull centre, the pole of the arm.
	var ccx, ccz int32
	bounded := carrier != nil
	if bounded {
		ccx = int32(carrier.X.Raw() >> 16)
		ccz = int32(carrier.Z.Raw() >> 16)
	}
	// Rank: farthest from the hull first, within the reach bound, then most room
	// around the spot. The player's rule is "as far as the arm goes, inside the
	// box" — spreading the cargo away from the hull before it stacks up against
	// it. Room only breaks ties between cells the arm can already touch.
	type pick struct {
		clear, hull, centre int64
		x, z                numeric.Fixed
	}
	var picks []pick
	pad := numeric.Fixed(int64(step) << 16)
	const far = int64(1) << 40
	for z := rect.Z; z <= rect.Z+rect.H; z += pad {
		for x := rect.X; x <= rect.X+rect.W; x += pad {
			cx := int32(x.Raw() >> 16)
			cz := int32(z.Raw() >> 16)
			if bounded {
				dx := int64(cx - ccx)
				dz := int64(cz - ccz)
				if dx*dx+dz*dz > reach*reach {
					continue
				}
			}
			if matchGround && terrain != nil && seaLevel != nil {
				if h, ok := terrain(x, z); ok {
					wet := int32(h.Raw()>>16) < int32(seaLevel())
					if wet != wantsWater {
						continue
					}
				}
			}
			candidate := cellBox{
				x0: cx - fw/2,
				x1: cx + (fw - fw/2) - 1,
				z0: cz - fh/2,
				z1: cz + (fh - fh/2) - 1,
			}
			if overlaps(candidate) {
				continue
			}
			clear := far
			for _, t := range taken {
				// Gap between this cell's box and the obstacle's box, in world
				// units along each axis.
				dx := int64(0)
				if candidate.x1 < t.x0 {
					dx = int64(t.x0 - candidate.x1)
				} else if t.x1 < candidate.x0 {
					dx = int64(candidate.x0 - t.x1)
				}
				dz := int64(0)
				if candidate.z1 < t.z0 {
					dz = int64(t.z0 - candidate.z1)
				} else if t.z1 < candidate.z0 {
					dz = int64(candidate.z0 - t.z1)
				}
				if d := dx*dx + dz*dz; d < clear {
					clear = d
				}
			}
			hull := int64(0)
			if bounded {
				dx := int64(cx - ccx)
				dz := int64(cz - ccz)
				hull = dx*dx + dz*dz
			}
			dxc := int64(cx - midX)
			dzc := int64(cz - midZ)
			picks = append(picks, pick{clear: clear, hull: hull, centre: dxc*dxc + dzc*dzc, x: x, z: z})
		}
	}
	if len(picks) == 0 {
		return 0, 0, false
	}
	sort.SliceStable(picks, func(i, j int) bool {
		if picks[i].hull != picks[j].hull {
			return picks[i].hull > picks[j].hull
		}
		if picks[i].clear != picks[j].clear {
			return picks[i].clear > picks[j].clear
		}
		return picks[i].centre < picks[j].centre
	})
	if skip < 0 {
		skip = 0
	}
	chosen := picks[skip%len(picks)]
	return chosen.x, chosen.z, true
}

// transportLoopClearTicks spaces out the walk-out push. The drop itself takes
// several ticks to detach, so the sweep runs a beat after the hold empties
// instead of every tick.
const transportLoopClearTicks = 30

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
func transportLoopClearDropBox(carrier *units.Unit, qb *QueueBinding, rect transportLoopRect, tick uint32) int {
	if qb == nil || qb.World == nil || carrier == nil {
		return 0
	}
	walk := qb.World.ForEachUnitHook()
	moveID := Lookup("Move")
	if walk == nil || moveID == 0 {
		return 0
	}
	midX, midZ := rect.center()
	span := rect.W
	if rect.H > span {
		span = rect.H
	}
	// Half a box past the centre puts the target outside on every bearing.
	push := span/2 + numeric.Fixed(6<<16)
	moved := 0
	walk(func(_ pool.Handle, other *units.Unit) bool {
		if other == nil || other.Dying || other == carrier || other.Def == nil {
			return scanNext
		}
		// Only units that can walk themselves out, and only those actually on
		// the ground: a unit still attached somewhere is not standing here.
		if !other.Def.CanMove || other.Def.BMCode != 1 || other.Attachment.Carrier != 0 {
			return scanNext
		}
		if !rect.inside(other.X, other.Z) {
			return scanNext
		}
		if q := QueueOfUnit(other); q != nil && q.LenPrimary() != 0 {
			return scanNext // already busy with something the player gave it
		}
		dx := other.X - midX
		dz := other.Z - midZ
		var tx, tz numeric.Fixed
		ax, az := dx, dz
		if ax < 0 {
			ax = -ax
		}
		if az < 0 {
			az = -az
		}
		switch {
		case ax == 0 && az == 0:
			tx, tz = midX+push, other.Z // dead centre: pick a bearing
		case ax >= az:
			tx, tz = midX+push, other.Z
			if dx < 0 {
				tx = midX - push
			}
		default:
			tx, tz = other.X, midZ+push
			if dz < 0 {
				tz = midZ - push
			}
		}
		q := QueueForUnit(other)
		if q == nil {
			return scanNext
		}
		q.PushHead(moveID, NewNodeForOrder(moveID, 0, tx, other.Y, tz, tick, other.Handle, false))
		moved++
		return scanNext
	})
	return moved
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

// transportLoopDropPoint finds a legal drop cell inside the rectangle for the
// cargo currently aboard. The step-feasibility callback is the same gate the
// movement planner uses, so a ship is only offered water and a ground unit
// only offered walkable land; without an installed callback the rectangle's
// centre is the answer the retail executor would have received anyway.
func transportLoopDropPoint(u *units.Unit, rect transportLoopRect, skip int) (numeric.Fixed, numeric.Fixed, bool) {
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
	// Occupancy decides the answer, terrain only filters it. The step predicate
	// reads terrain alone, so trusting it first is what put units on top of the
	// units already standing in the box: it accepted the first walkable cell
	// with no regard for what was on it.
	if x, z, ok := transportLoopOpenCell(u, qb, rect, cargo, skip); ok {
		return x, z, true
	}
	// The box is full. Hand the executor its centre and let its own placement
	// answer rule; refusing here parked the loop with the cargo aboard.
	return cx, cz, true
}

// transportLoopApproachTimeout is how long the approach phase insists on
// reaching the drop box before it hands the drop over anyway. A carrier that
// cannot path in can still be unloaded by the retail executor's own approach
// logic; giving up the wait keeps a blocked loop from parking forever.
// transportLoopApproachSlack is how close to the drop box counts as arrival.
// Eight cells covers a hull's own radius, so a ship that beaches against an
// inland box is already there.
const transportLoopApproachSlack = numeric.Fixed(8 << 16)

const transportLoopApproachTimeout = 300

// transportLoopApproachRefresh re-installs the approach goal this often. The
// goal is a point payload, and re-issuing it resets the path, so a carrier
// drifting around a cluttered coastline does not keep a stale path.
const transportLoopApproachRefresh = 24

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
		// Load in two beats: get next to the box, then fire the pickup. The
		// pickup executor loads units the hull is already standing beside, so
		// firing it from across the map burns one cycle and changes nothing.
		// A load box the hull cannot enter (an inland box and a ship) times out
		// and loads from where it stands, so a bad box cannot park the loop.
		if !pickup.inside(u.X, u.Z) && !pickup.near(u.X, u.Z, transportLoopApproachSlack) {
			if n.Param1 == 0 {
				n.Param1 = tick
			}
			if tick-n.Param1 <= transportLoopApproachTimeout {
				if n.Param3 == 0 || tick-n.Param3 > transportLoopApproachRefresh {
					x, z := pickup.nearest(u.X, u.Z)
					installGroundGoal(u, n, x, u.Y, z, 0)
					n.Param3 = tick
				}
				return 3
			}
		}
		// Load first, unload second: a carrier that already holds something
		// still tops up from the box while a slot is free. Jumping straight to
		// the drop on a non-empty cargo list was a silent dead end — a hull
		// whose drop box has no legal cell for the cargo sat on the approach
		// arm forever, which reads as "the order did nothing".
		target := transportLoopScan(u, pickup)
		if target == nil {
			// An unbound queue (headless tests) keeps the captured snapshot.
			target = transportLoopNextCandidate(u, n)
		}
		if target == nil {
			target = transportLoopScanWide(u, pickup)
		}
		if target == nil {
			target = transportLoopScanFull(u, pickup)
		}
		if target == nil || !transportLoopHasRoom(u) {
			if len(u.Attachment.Cargo) != 0 {
				n.Param1, n.Param3 = 0, 0 // a fresh approach window
				n.Phase = 2
				return 2
			}
			target = nil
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
		// Nothing in the box: move to the box anyway. A carrier that visibly
		// drives into its own load area has answered the order; standing still
		// while the record retries reads as "the order did nothing".
		cx, cz := pickup.center()
		if !pickup.inside(u.X, u.Z) {
			installGroundGoal(u, n, cx, u.Y, cz, 0)
			n.Deadline = int32(tick + 30)
			n.DynamicGate |= gateDeadline
			return 3
		}
		workStatus(u, statusCant, transportLoopEmptyAreaText)
		// A box drawn a moment ago must answer at once: retry nearly every
		// tick for the opening window, then fall back to the idle cadence so a
		// parked loop still costs almost nothing.
		if tick < n.CreationTick+40 {
			n.Deadline = int32(tick + 2)
			n.DynamicGate |= gateDeadline
			return 2
		}
		return 3
	case 1:
		if len(u.Attachment.Cargo) != 0 {
			// One unit is aboard. Go back to the load scan instead of leaving
			// for the drop: a manual load keeps taking units until the hold is
			// full, and the loop has to match it. Case 0 decides from the free
			// slot count and the box contents whether another unit is coming,
			// and only then moves to the drop leg.
			n.RetailSubtypeUnitA = 0  // the reservation is spent
			n.Param1, n.Param3 = 0, 0 // a fresh load approach window
			n.Phase = 0
			return 2
		}
		if transportLoopPendingPickup(u) {
			// The pickup executor is running: look again next tick instead of
			// taking the generic 30-45 tick backoff, which read as "it moves
			// once every few seconds".
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		n.RetailSubtypeUnitA = 0 // the pickup failed; release and rescan
		n.Param1, n.Param3 = 0, 0
		n.Phase = 0
		return 2
	case 2:
		// The retail unload drops the cargo the tick it runs, so the carrier has
		// to be inside the drop box first. A carrier that cannot path there in
		// time still gets the drop: the unload executor owns its own approach.
		if n.Param3 == 0 {
			n.Param3 = tick // the approach window starts here
		}
		arrived := drop.inside(u.X, u.Z) || drop.near(u.X, u.Z, transportLoopApproachSlack)
		overdue := tick-n.Param3 > transportLoopApproachTimeout
		if arrived || overdue {
			n.Param1 = 0
			n.Param3 = tick
			n.Phase = 3
			return 2
		}
		x, z := drop.nearest(u.X, u.Z)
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
		// The point handed to the drop is the box point nearest the hull.
		// Whatever answers it — the retail executor, a plain arm script, or a
		// modified script with a reach limit of its own — reaches from the
		// hull, so the nearest box point is the one every carrier can actually
		// touch. Preferring the emptiest cell first handed out points the arm
		// could not reach, and such a script answers by doing nothing at all,
		// which is indistinguishable from a dead order.
		x, z := drop.nearest(u.X, u.Z)
		q.PushHead(id, NewNodeForOrder(id, 0, x, u.Y, z, tick, u.Handle, false))
		n.Param3 = tick // heartbeat: when the drop record was armed
		n.Phase = 4
		return 2
	case 4:
		if len(u.Attachment.Cargo) == 0 {
			// The drop landed: walk the cargo out of the box so the next drop
			// has ground to use. Leaving it parked is what filled the reachable
			// band with the loop's own cargo and turned the box into a
			// deadlock once the arm could no longer find a free cell.
			if tick-n.Param1 > transportLoopClearTicks {
				transportLoopClearDropBox(u, q.Binding(), drop, tick)
				n.Param1 = tick
			}
			n.Param1, n.Param2, n.Param3 = 0, 0, 0 // a fresh load leg
			n.Phase = 0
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
