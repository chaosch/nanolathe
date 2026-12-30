package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// Two carriers joining one route while already beside the box work the pair of
// boxes: nothing parks between its berth and the box for the rest of the battle.
//
// This is the shore case the settings preview never shows. The preview stands a
// box in open water, where every lamp is floatable and reachable, so a berth the
// mover cannot hold never surfaces there; a box drawn against a coast hands out
// marks on a rim that runs through two waters. The carrier has to keep working
// from wherever it can actually float -- and above all it must not sit still with
// an empty hold, which is what a berth it cannot reach produced.
func TestFastRouteShoreBoxKeepsCarriersWorking(t *testing.T) {
	sess := aiE2ESkirmish(t, "coast to coast", aiE2ESeed)
	scaled := sess.Clock.ScaledAnchor
	for i := 0; i < 40 && sess.State != StateBattle; i++ {
		scaled += 5
		sess.Step(scaled)
	}
	if sess.State != StateBattle {
		t.Fatalf("no battle")
	}
	carrierDef, ok := sess.Catalog.Units["armtship"]
	if !ok {
		t.Skip("no armtship")
	}
	cargoDef, ok := sess.Catalog.Units["armaca"]
	if !ok {
		t.Skip("no armaca")
	}
	const cell = numeric.Fixed(16 << 16)
	sea := numeric.Fixed(int64(sess.World.SeaLevel) << 16)
	wet := func(x, z numeric.Fixed) bool {
		h := sess.World.HeightAt(x, z)
		return h >= 0 && sea-h >= 3*cell
	}
	dry := func(x, z numeric.Fixed) bool {
		h := sess.World.HeightAt(x, z)
		return h >= 0 && h > sea
	}
	wetNear := func(x, z, radius numeric.Fixed) bool {
		for dz := -radius; dz <= radius; dz += 2 * cell {
			for dx := -radius; dx <= radius; dx += 2 * cell {
				if wet(x+dx, z+dz) {
					return true
				}
			}
		}
		return false
	}
	var wx, wz, bx, bz, dropX, dropZ numeric.Fixed
	found := false
	for gz := numeric.Fixed(64 << 16); gz < numeric.Fixed(3900<<16) && !found; gz += 16 * cell {
		for gx := numeric.Fixed(64 << 16); gx < numeric.Fixed(3900<<16); gx += 16 * cell {
			if !wet(gx, gz) {
				continue
			}
			for d := 3 * cell; d <= 14*cell; d += cell {
				for _, off := range [][2]numeric.Fixed{{d, 0}, {-d, 0}, {0, d}, {0, -d}} {
					px, pz := gx+off[0], gz+off[1]
					if !dry(px, pz) || !dry(px+2*cell, pz) || !dry(px, pz+2*cell) {
						continue
					}
					dx, dz, dok := dropAlong(px, pz, dry, wetNear, cell)
					if !dok {
						continue
					}
					wx, wz, bx, bz = gx, gz, px, pz
					dropX, dropZ = dx, dz
					found = true
					break
				}
				if found {
					break
				}
			}
			if found {
				break
			}
		}
	}
	if !found {
		t.Skip("no beach")
	}
	load := orders.RouteRect{X: bx - 4*cell, Z: bz - 4*cell, W: 8 * cell, H: 8 * cell}
	drop := orders.RouteRect{X: dropX - 4*cell, Z: dropZ - 4*cell, W: 8 * cell, H: 8 * cell}
	bankY := sess.World.HeightAt(bx, bz)
	for i := 0; i < 8; i++ {
		px := bx + numeric.Fixed(int64(i%4-1)*int64(2*cell))
		pz := bz + numeric.Fixed(int64(i/4)*int64(2*cell))
		if !dry(px, pz) {
			continue
		}
		if _, err := sess.Units.Create(cargoDef, 0, px, bankY, pz); err != nil {
			t.Logf("cargo %d: %v", i, err)
		}
	}
	var hulls []pool.Handle
	for i := 0; i < 2; i++ {
		hx := wx + numeric.Fixed(int64(i)*int64(10*cell))
		if !wet(hx, wz) {
			continue
		}
		h, err := sess.Units.Create(carrierDef, 0, hx, sess.World.HeightAt(hx, wz), wz)
		if err != nil {
			continue
		}
		sess.Movement.EnsureUnit(sess.Units.Unit(h))
		hulls = append(hulls, h)
	}
	if len(hulls) < 2 {
		t.Skip("need two hulls")
	}
	sess.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAdd, Load: load, Drop: drop}, 0, 0)
	var id uint32
	sess.routes.Each(func(r *orders.TransportRoute) bool { id = r.ID; return true })
	for _, h := range hulls {
		u := sess.Units.Unit(h)
		sess.applyTransportRoute(HumanTransportRouteCommand{Op: TransportRouteAssign, Route: id,
			Member: orders.RouteMember{Handle: h, AllocSeq: u.AllocationSerial}}, 0, 0)
	}
	sess.SetTransportLeg(TransportLegFast)

	peak := make([]int, len(hulls))
	lifted := make([]bool, len(hulls))
	tail := make([][2]numeric.Fixed, len(hulls))
	for i, h := range hulls {
		if u := sess.Units.Unit(h); u != nil {
			tail[i] = [2]numeric.Fixed{u.X, u.Z}
		}
	}
	for tick := 0; tick < 3000; tick++ {
		scaled += 5
		sess.Step(scaled)
		for i, h := range hulls {
			u := sess.Units.Unit(h)
			if u == nil {
				continue
			}
			if n := len(u.Attachment.Cargo); n > peak[i] {
				peak[i] = n
				lifted[i] = true
			}
			if tick >= 2800 {
				tail[i] = [2]numeric.Fixed{u.X, u.Z}
			}
		}
	}
	stuck := make([]bool, len(hulls))
	for i, h := range hulls {
		if u := sess.Units.Unit(h); u != nil {
			stuck[i] = u.X == tail[i][0] && u.Z == tail[i][1]
		}
	}
	r := sess.routes.Route(id)
	any := false
	for i, h := range hulls {
		u := sess.Units.Unit(h)
		if u == nil || u.Dying {
			// A skirmish map shoots back: a hull sunk during the run is a battle
			// outcome, not a route jam, and it has no mark left to judge.
			t.Logf("hull=%d gone from the field", h)
			continue
		}
		onLoad := sess.routeOnMark(u, r, load)
		onDrop := sess.routeOnMark(u, r, drop)
		unreach := sess.routeUnreach[routeBerthKey{handle: h, drop: false}] ||
			sess.routeUnreach[routeBerthKey{handle: h, drop: true}]
		gx, gz := numeric.Fixed(0), numeric.Fixed(0)
		if q := orders.QueueOfUnit(u); q != nil && q.LenPrimary() > 0 {
			if n := q.Head(); n != nil {
				gx, gz = n.GoalX, n.GoalZ
			}
		}
		lm := sess.routeBerths[routeBerthKey{handle: h}]
		t.Logf("hull=%d peak=%d now=%d pos=%d,%d goal=%d,%d mark=%d,%d onLoad=%v onDrop=%v unreach=%v head=%s bound=%v hasPath=%v speed=%d state=%s",
			h, peak[i], len(u.Attachment.Cargo), int(u.X)>>16, int(u.Z)>>16, int(gx)>>16, int(gz)>>16,
			int(lm[0])>>16, int(lm[1])>>16, onLoad, onDrop, unreach,
			queueHeadName(u), sess.Movement.HasBoundGroundGoal(h), sess.Movement.HasPathRequest(h),
			int(u.Move.Speed)>>16, frameStateText(sess, id))
		if lifted[i] {
			any = true
		}
		// A hull is live when it works: it holds a piece, it stands on its
		// mark, or the mover refused its mark and the route works from where it
		// floats. Standing between the two with an empty hold is the jam.
		if stuck[i] && len(u.Attachment.Cargo) == 0 && !onLoad && !onDrop && !unreach {
			t.Errorf("hull %d parked off its mark with an empty hold: pos=%d,%d head=%s",
				h, int(u.X)>>16, int(u.Z)>>16, queueHeadName(u))
		}
	}
	if !any {
		t.Fatalf("no hull ever took a piece in 3000 ticks: state=%s", frameStateText(sess, id))
	}
}

func queueHeadName(u *units.Unit) string {
	q := orders.QueueOfUnit(u)
	if q == nil || q.LenPrimary() == 0 {
		return "none"
	}
	if n := q.Head(); n != nil {
		return orders.DescriptorFor(n.ID).Name
	}
	return "?"
}
