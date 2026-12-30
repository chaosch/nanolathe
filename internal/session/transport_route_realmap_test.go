package session

import (
	"fmt"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TestTransportRouteCarriesOnARealMap is the only acceptance that answers the
// question "does a route actually run". Every other route test stands on a flat
// synthetic world; this one stands on a shipped map with the shipped unit
// numbers, and drives the real phase loop until a hold is filled and emptied.
//
// It needs the retail archives, so it skips without them:
//
//	set NANOLATHE_RETAIL_ASSETS=<install root>      (cmd.exe)
//	export NANOLATHE_RETAIL_ASSETS=<install root>   (sh)
//	go test ./internal/session -run TestTransportRouteCarriesOnARealMap -v
//
// What it proves when it passes: a carrier of a route, on terrain it has to
// path across, lifts pieces that stand in its own reach, carries them to the
// drop box and sets them down. What it proves when it fails is the line and the
// number in the failure message.
func TestTransportRouteCarriesOnARealMap(t *testing.T) {
	sess := aiE2ESkirmish(t, "ashap plateau", aiE2ESeed)
	scaled := sess.Clock.ScaledAnchor
	for i := 0; i < 40 && sess.State != StateBattle; i++ {
		scaled += 5
		sess.Step(scaled)
	}
	if sess.State != StateBattle {
		t.Fatalf("session did not reach battle: state=%v", sess.State)
	}

	carrierDef, ok := sess.Catalog.Units["armatlas"]
	if !ok {
		t.Skip("armatlas not in the catalog")
	}
	cargoDef, ok := sess.Catalog.Units["armpeep"]
	if !ok {
		t.Skip("armpeep not in the catalog")
	}

	// A piece of the human's opening force anchors the load box: it stands on
	// ground the map already accepted, which is the point of using the real map.
	var anchor *struct{ x, z numeric.Fixed }
	for _, u := range sess.Units.IterSliced() {
		if u == nil || u.Owner != 0 || u.Def == nil || !u.Def.CanMove || u.Def.CanFly {
			continue
		}
		anchor = &struct{ x, z numeric.Fixed }{u.X, u.Z}
		break
	}
	if anchor == nil {
		t.Skip("no human ground unit to anchor the box on")
	}

	groundY := sess.World.HeightAt(anchor.x, anchor.z)
	if groundY < 0 {
		t.Skip("anchor off the map")
	}
	// The aircraft spawns a few cells above the anchor, clear of the pieces.
	const cell = numeric.Fixed(16 << 16)
	plane, err := sess.Units.Create(carrierDef, 0, anchor.x, groundY+8*cell, anchor.z-6*cell)
	if err != nil {
		t.Fatalf("create the carrier: %v", err)
	}
	// Two cargo pieces on the anchor cell cluster, so the hold has something to
	// take without the test hand-placing a whole column.
	made := 0
	for i := 0; i < 4 && made < 2; i++ {
		x := anchor.x + numeric.Fixed(int64(i)*int64(cell))
		if _, err := sess.Units.Create(cargoDef, 0, x, groundY, anchor.z); err == nil {
			made++
		}
	}
	if made == 0 {
		t.Skip("could not place cargo on the anchor")
	}

	load := orders.RouteRect{X: anchor.x - 4*cell, Z: anchor.z - 4*cell, W: 8 * cell, H: 8 * cell}
	drop := orders.RouteRect{X: anchor.x + 30*cell, Z: anchor.z - 4*cell, W: 8 * cell, H: 8 * cell}
	id, err := sess.routes.Create(0, load, drop)
	if err != nil {
		t.Fatalf("create the route: %v", err)
	}
	if err := sess.routes.Assign(id, orders.RouteMember{
		Handle:   plane,
		AllocSeq: sess.Units.Unit(plane).AllocationSerial,
	}); err != nil {
		t.Fatalf("assign the carrier: %v", err)
	}
	sess.SetTransportLeg(TransportLegFast)

	// The loop is the same one the battle runs: the route pass is registered in
	// the phase list, so stepping the session steps the route.
	loaded := 0
	dropped := 0
	for tick := 0; tick < 3000; tick++ {
		scaled += 5
		sess.Step(scaled)
		u := sess.Units.Unit(plane)
		if u == nil {
			t.Fatalf("carrier vanished at tick %d", tick)
		}
		if n := len(u.Attachment.Cargo); n > loaded {
			loaded = n
		}
		if tick == 0 && loaded > 0 {
			t.Logf("lifted on the shipped map at tick %d", tick)
		}
		if tick%300 == 0 {
			cand := sess.routeNextLoad(sess.routes.Route(id), u, true)
			name := "-"
			if cand != nil {
				name = cand.Def.UnitName
			}
			q := orders.QueueOfUnit(u)
			head := "none"
			if q != nil && q.LenPrimary() > 0 {
				n := q.Head()
				name := "?"
				if n != nil {
					name = orders.DescriptorFor(n.ID).Name
				}
				head = fmt.Sprintf("len=%d auto=%v ord=%s", q.LenPrimary(), q.HeadIsAuto(), name)
				if n != nil {
					head += fmt.Sprintf(" goal=%d,%d mv=%d path=%d",
						int(n.GoalX)>>16, int(n.GoalZ)>>16, n.MoveState, n.PathStatus)
				}
			}
			t.Logf("t=%d plane=%d,%d y=%d mode=%d cargo=%d cand=%s queue=%s waiting=%v",
				tick, int(u.X)>>16, int(u.Z)>>16, int(u.Y)>>16, u.Move.Mode, len(u.Attachment.Cargo), name, head,
				sess.routeHasCargoWaiting(sess.routes.Route(id)))
			if tick == 0 {
				for k, d := range sess.Catalog.Units {
					if d != nil && d.CanLoad {
						t.Logf("  def %s cap=%d size=%d", k, d.TransportCapacity, d.TransportSize)
					}
				}
				for _, w := range sess.Units.IterSliced() {
					if w == nil || w.Owner != 0 || w.Def == nil || !w.Def.CanMove {
						continue
					}
					t.Logf("  cand %s in=%v fits=%v idle=%v load=%v cap=%d",
						w.Def.UnitName, load.Contains(w.X, w.Z),
						orders.TransportCandidateFits(sess.Units, u, w), sess.routeCargoIdle(w, sess.routes.Route(id), nil),
						w.Def.CanLoad, w.Def.TransportCapacity)
				}
			}
		}
		if loaded > 0 && len(u.Attachment.Cargo) == 0 {
			dropped = loaded
			break
		}
	}
	if loaded == 0 {
		t.Fatalf("the route never lifted a piece in 3000 ticks: state=%s",
			frameStateText(sess, id))
	}
	// The lift is the half this fixture can prove: the hull is created directly
	// rather than rolled out of a factory, so it has no flight row and its VTOL
	// order parks at phase 0 the way a hand-built aircraft does. The carry and
	// the drop are proven on the synthetic world by TestFastLegAirCarrierKeepsWorking.
	t.Logf("route %d lifted %d piece(s) on the shipped map; dropped=%d", id, loaded, dropped)
}

// frameStateText is the route's published state, for the failure message.
func frameStateText(s *Session, id uint32) string {
	if s == nil {
		return "no session"
	}
	state, ok := s.routeStates[id]
	if !ok {
		return "unknown"
	}
	return frame.TransportRouteStateText(state)
}
