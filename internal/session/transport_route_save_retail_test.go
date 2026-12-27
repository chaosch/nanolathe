//go:build retail

package session

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/save"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
)

// The route table has to survive the retail bank round trip through the
// sidecar: the boxes the player drew and the hulls working them.
func TestTransportRouteTableSurvivesRetailSaveLoad(t *testing.T) {
	f, src := retailRoundTripSource(t)
	load := orders.RouteRect{X: 0, Z: 0, W: 64 << 16, H: 64 << 16}
	drop := orders.RouteRect{X: 512 << 16, Z: 0, W: 64 << 16, H: 64 << 16}
	id, err := src.routes.Create(0, load, drop)
	if err != nil {
		t.Fatalf("create route: %v", err)
	}
	// The first live carrier on the map works the boxes; the record keeps it
	// by its saved slot.
	var chosen *orders.RouteMember
	for slot := 1; slot < src.Units.TotalRecords(); slot++ {
		u := src.Units.Unit(pool.Handle(slot))
		if u == nil || u.Owner != 0 || u.Def == nil {
			continue
		}
		chosen = &orders.RouteMember{Handle: u.Handle, AllocSeq: u.AllocationSerial}
		break
	}
	if chosen != nil {
		if err := src.routes.Assign(id, *chosen); err != nil {
			t.Fatalf("assign carrier: %v", err)
		}
	} else {
		t.Logf("no carrier in the fixture scenario; the route restores empty")
	}

	summary := RetailBattleSummary(src, "routes", "0", SkirmishDefaultUnitLimit)
	in, err := src.RetailBattleSaveInputs(summary, save.Camera{})
	if err != nil {
		t.Fatalf("save inputs: %v", err)
	}
	path := filepath.Join(t.TempDir(), "ROUTES.SAV")
	if err := src.WriteRetailSave(path, in); err != nil {
		t.Fatalf("write save: %v", err)
	}
	side := SaveSidecar(src)
	if len(side.Routes) == 0 {
		t.Fatal("the sidecar carried no routes")
	}
	data, err := json.Marshal(side)
	if err != nil {
		t.Fatalf("marshal sidecar: %v", err)
	}
	var back save.Sidecar
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("unmarshal sidecar: %v", err)
	}
	rec, err := SidecarTransportRoutes(back.Routes)
	if err != nil {
		t.Fatalf("read routes: %v", err)
	}

	res, err := LoadRetailSavePath(path, RetailLoadDeps{
		FS: f.fs, SimSeed: 1, CRTSeed: 1, UnitLimit: src.Skirmish.UnitLimit,
		Gameplay: gameplay.Modern, Routes: rec,
	})
	if err != nil {
		t.Fatalf("load save: %v", err)
	}
	dst := res.Battle.Session
	if dst.routes.Len() != 1 {
		t.Fatalf("restored %d routes, want 1", dst.routes.Len())
	}
	r := dst.routes.RouteAt(0)
	if !routeSameBoxes(r.Load, load) || !routeSameBoxes(r.Drop, drop) {
		t.Fatalf("restored boxes %v/%v", r.Load, r.Drop)
	}
	if chosen != nil {
		if len(r.Members) != 1 || r.Members[0].Handle != chosen.Handle {
			t.Fatalf("restored members %+v, want %v", r.Members, chosen.Handle)
		}
		for _, dropEnd := range []bool{false, true} {
			if _, marked := dst.routeBerths[routeBerthKey{handle: chosen.Handle, drop: dropEnd}]; !marked {
				t.Fatalf("restored carrier has no %v mark", dropEnd)
			}
		}
	}
}
