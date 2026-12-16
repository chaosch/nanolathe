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
	"math"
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
// fanPoint is the i-th drop mark of a fan of n, thrown around the hull towards
// the box centre. This is the shift-click pattern a player draws by hand: one
// unload target per cargo, a few cells apart, all inside the box and all within
// arm reach of where the carrier stands.
//
// One target for the whole hold is what the retail executor asks for, and a
// carrier-facing arm answers it by stacking every piece on the same spot. Marks
// spread over a fan give each cargo its own landing place, so a script that
// refuses an occupied cell has somewhere else to go instead of retrying the
// same one.
func (r transportLoopRect) fanPoint(ox, oz numeric.Fixed, i, n int) (numeric.Fixed, numeric.Fixed) {
	if n <= 1 {
		return r.nearest(ox, oz)
	}
	midX, midZ := r.center()
	base := math.Atan2(float64(midZ-oz), float64(midX-ox))
	// A third of a turn, centred on the box: wide enough to separate the marks,
	// narrow enough that none of them runs off the near edge of the box.
	const spread = math.Pi * 2 / 3
	angle := base - spread/2
	if n > 1 {
		angle += spread * float64(i) / float64(n-1)
	}
	// Inside the arm's reach, with margin for the height difference.
	const radius = 100 << 16
	x := ox + numeric.Fixed(int64(float64(radius)*math.Cos(angle)))
	z := oz + numeric.Fixed(int64(float64(radius)*math.Sin(angle)))
	return r.nearest(x, z)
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
	// Just outside the rim on the far side of the hull. The cargo only has to
	// leave the box: pushing it half a box away made it walk across the rest of
	// the landing band it was supposed to clear, and on a wide box the walk was
	// long enough that the next drop landed before it had gone.
	const overshoot = numeric.Fixed(4 << 16)
	hx, hz := carrier.X, carrier.Z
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
		// A unit standing in the load box is waiting to be taken, not left
		// over from a drop. Two boxes drawn over the same ground must not turn
		// the walk-out leg into a way of evicting the cargo before it loads.
		if keep.W > 0 && keep.H > 0 && keep.inside(other.X, other.Z) {
			return scanNext
		}
		if q := QueueOfUnit(other); q != nil && q.LenPrimary() != 0 {
			// Already walking out under the order this leg just gave it, or
			// still finishing the carrier hand-off, or busy with something the
			// player asked for. Either way it is not standing still here.
			return scanNext
		}
		dx := other.X - hx
		dz := other.Z - hz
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
			tx, tz = rect.X+rect.W+overshoot, other.Z // landed under the hull: pick a bearing
		case ax >= az:
			tx, tz = rect.X+rect.W+overshoot, other.Z
			if dx < 0 {
				tx = rect.X - overshoot
			}
		default:
			tx, tz = other.X, rect.Z+rect.H+overshoot
			if dz < 0 {
				tz = rect.Z - overshoot
			}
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

// transportLoopWithinReach reports whether the carrier can already work a mark.
// The arm only spans about 130 world units, so a hull does not have to enter the
// box at all: standing within reach of the mark is arrival. Requiring the hull
// inside the rectangle parked every ship against an inland box for the whole
// approach timeout.
func transportLoopWithinReach(ux, uz, tx, tz numeric.Fixed) bool {
	const reach = int64(130) << 16
	dx := int64(tx - ux)
	dz := int64(tz - uz)
	return dx*dx+dz*dz <= reach*reach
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
func transportLoopStops(rect transportLoopRect, qb *QueueBinding, ox, oz numeric.Fixed) [][2]numeric.Fixed {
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
	// Ranked from the box centre outwards: the order drives to the mark
	// nearest the centre first and then works its way out, so the reachable
	// band around the centre fills before the rim. Hull distance only breaks
	// ties between two equally central marks.
	midX, midZ := rect.center()
	type stop struct {
		x, z numeric.Fixed
		d    int64
		tie  int64
	}
	var ranked []stop
	for z := rect.Z; z <= rect.Z+rect.H; z += step {
		for x := rect.X; x <= rect.X+rect.W; x += step {
			if blocked(x, z) {
				continue
			}
			dx := int64(x - midX)
			dz := int64(z - midZ)
			hx := int64(x - ox)
			hz := int64(z - oz)
			ranked = append(ranked, stop{x: x, z: z, d: dx*dx + dz*dz, tie: hx*hx + hz*hz})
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

// CancelTransportLoopMatching removes every Transport_Loop record on the given
// unit whose two rectangles are the eight words passed in, and reports how many
// it removed. A shared transport zone is deleted by naming its area, not its
// orders: the records were pushed before the zone had an identity, and a
// carrier that joined the route by hand carries the same eight words, so the
// rectangle pair is the only key both sides share.
//
// The scan walks the queue backwards because unlinkPrimary shortens it, and it
// matches the whole prologue: a rectangle that differs in one word is a
// different area, and deleting this area must leave that one running.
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
		// Load in two beats: get next to the box, then fire the pickup. The
		// pickup executor loads units the hull is already standing beside, so
		// firing it from across the map burns one cycle and changes nothing.
		// A load box the hull cannot enter (an inland box and a ship) times out
		// and loads from where it stands, so a bad box cannot park the loop.
		if !pickup.inside(u.X, u.Z) {
			if n.Param1 == 0 {
				n.Param1 = tick
			}
			if tick-n.Param1 <= transportLoopApproachBudget(u) {
				// Head for the centre of the load box: that is where a manual
				// order parks the hull, and it puts the hold within reach of the
				// most cargo. A box the hull cannot enter still falls through on
				// the approach budget and loads from where it stands.
				x, z := pickup.center()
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
			q.PushHead(id, NewNodeForOrder(id, target.Handle, target.X, target.Y, target.Z, tick, u.Handle, false))
			n.Phase = 1
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		// Nothing in the box: move to the box anyway. A carrier that visibly
		// drives into its own load area has answered the order; standing still
		// while the record retries reads as "the order did nothing".
		cx, cz := pickup.center()
		if !pickup.inside(u.X, u.Z) {
			installTransportGoal(u, n, cx, u.Y, cz, 0)
		} else {
			workStatus(u, statusCant, transportLoopEmptyAreaText)
		}
		// Every pass re-arms one tick ahead. The scan reads the ground fresh on
		// each pass, and a box that someone fills a second from now has to be
		// answered on the next tick, not after the generic backoff.
		n.Deadline = int32(tick + 1)
		n.DynamicGate |= gateDeadline
		return 2
	case 1:
		if len(u.Attachment.Cargo) != 0 {
			n.RetailSubtypeUnitA = 0 // the reservation is spent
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
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		n.RetailSubtypeUnitA = 0 // the pickup failed; release and rescan
		n.Param1, n.Param3 = 0, 0
		n.Phase = 0
		n.Deadline = int32(tick + 1)
		n.DynamicGate |= gateDeadline
		return 2
	case 2:
		// The retail unload drops the cargo the tick it runs, so the carrier has
		// to be inside the drop box first. A carrier that cannot path there in
		// time still gets the drop: the unload executor owns its own approach.
		if n.Param3 == 0 {
			n.Param3 = tick // the approach window starts here
		}
		// Walk the previous cargo out while this leg is still travelling. Doing
		// it only on arrival left every unit that had not finished its carrier
		// hand-off at that one moment standing in the box forever, and each one
		// pushed a mark out of the landing band.
		transportLoopClearDropBox(u, q.Binding(), drop, pickup, tick)
		// One fresh walk per pass. The marks are read off the ground as it
		// stands this very tick — nothing about them is stored on the record or
		// on the queue.
		stops := transportLoopStops(drop, q.Binding(), u.X, u.Z)
		var stopX, stopZ numeric.Fixed
		haveStop := false
		if len(stops) != 0 {
			stop := stops[transportLoopPick(n.Param2, len(stops))]
			stopX, stopZ = stop[0], stop[1]
			haveStop = true
		}
		// In the box, or close enough to the mark that the arm can reach it.
		// Standing eight cells outside the rim is neither: the drop script only
		// touches a point it can reach from where the hull actually sits.
		arrived := drop.inside(u.X, u.Z)
		if !arrived && haveStop {
			arrived = transportLoopWithinReach(u.X, u.Z, stopX, stopZ)
		}
		overdue := tick-n.Param3 > transportLoopApproachBudget(u)
		if arrived || overdue {
			n.Param1 = 0
			n.Param3 = tick
			n.Phase = 3
			n.Deadline = int32(tick + 1)
			n.DynamicGate |= gateDeadline
			return 2
		}
		x, z := drop.nearest(u.X, u.Z)
		if haveStop {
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
		stops := transportLoopStops(drop, q.Binding(), u.X, u.Z)
		if len(stops) != 0 {
			stop := stops[transportLoopPick(n.Param2, len(stops))]
			x, z = stop[0], stop[1]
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
			// The drop landed: walk the cargo out of the box so the next drop
			// has ground to use. Leaving it parked is what filled the reachable
			// band with the loop's own cargo and turned the box into a
			// deadlock once the arm could no longer find a free cell.
			// No throttle: the walk-out skips anything already walking, so a
			// repeated call only picks up the units the previous one could not
			// move yet.
			transportLoopClearDropBox(u, q.Binding(), drop, pickup, tick)
			n.Param2++                // next drop starts at the following mark
			n.Param1, n.Param3 = 0, 0 // a fresh load leg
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
			n.Phase = 0
			n.Deadline = int32(tick + 1)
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
