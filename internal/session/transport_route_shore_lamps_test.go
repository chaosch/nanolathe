package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// Every hull of a route keeps a lamp of its own, even when the box stands on a
// shore. A lane is a pair of lamps -- one on the load box, one on the drop box --
// and a box drawn on a beach puts its drop lamps on the beach, where a keel hull
// can never stand. Judging a lane as one test over both ends therefore threw away
// the whole ship row but the one lamp with water at both ends: every ship was
// handed that single lamp, packed onto it, and the line stood still at the load
// box. Only the end being walked to decides [routeLaneEndFits].
//
//	set NANOLATHE_RETAIL_ASSETS=<install root>
//	go test ./internal/session -run TestTransportRouteShipsOnAShoreBankKeepTheirOwnLamps -v
func TestTransportRouteShipsOnAShoreBankKeepTheirOwnLamps(t *testing.T) {
	sess := aiE2ESkirmish(t, "coast to coast", aiE2ESeed)
	scaled := sess.Clock.ScaledAnchor
	for i := 0; i < 40 && sess.State != StateBattle; i++ {
		scaled += 5
		sess.Step(scaled)
	}
	if sess.State != StateBattle {
		t.Skip("session did not reach battle")
	}
	carrierDef, ok := sess.Catalog.Units["armtship"]
	if !ok {
		t.Skip("armtship not in the catalog")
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
		t.Skip("no beach on this map")
	}
	var ships []pool.Handle
	for i := 0; i < 3; i++ {
		px := wx
		pz := wz + numeric.Fixed(int64(i)*int64(4*cell))
		if !wet(px, pz) {
			continue
		}
		h, err := sess.Units.Create(carrierDef, 0, px, sess.World.HeightAt(px, pz), pz)
		if err != nil {
			t.Fatalf("create ship: %v", err)
		}
		ships = append(ships, h)
	}
	if len(ships) < 2 {
		t.Skip("not enough water to place two hulls")
	}
	load := orders.RouteRect{X: bx - 4*cell, Z: bz - 4*cell, W: 8 * cell, H: 8 * cell}
	drop := orders.RouteRect{X: dropX - 4*cell, Z: dropZ - 4*cell, W: 8 * cell, H: 8 * cell}
	id, err := sess.routes.Create(0, load, drop)
	if err != nil {
		t.Fatalf("create the route: %v", err)
	}
	for _, h := range ships {
		if err := sess.routes.Assign(id, orders.RouteMember{
			Handle: h, AllocSeq: sess.Units.Unit(h).AllocationSerial,
		}); err != nil {
			t.Fatalf("assign: %v", err)
		}
	}
	sess.SetTransportLeg(TransportLegFast)
	r := sess.routes.Route(id)
	seen := map[int]pool.Handle{}
	for tick := uint32(1); tick <= 40; tick++ {
		sess.stepTransportRoutes(tick)
		if tick != 40 {
			continue
		}
		for i := range r.Members {
			u := sess.Units.Unit(r.Members[i].Handle)
			if u == nil {
				continue
			}
			k := sess.routeNumberedLaneOf(r, u, i)
			if k < 0 {
				continue
			}
			if other, dup := seen[k]; dup && other != u.Handle {
				t.Fatalf("hulls %d and %d share lamp %d: the ship row collapsed onto one mark",
					other, u.Handle, k)
			}
			seen[k] = u.Handle
		}
	}
	if len(seen) < 2 {
		t.Fatalf("the ships settled on %d lamp(s), want one each: %v", len(seen), seen)
	}
}
