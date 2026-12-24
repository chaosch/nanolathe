package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/construction"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// Insert raises the last +unit's ghost again at the pointer the player holds
// now, so a cheat placement is repeated without retyping the line. It repeats
// the aim only: the unit still lands on the next left click.
func TestInsertRepeatsLastPlacementAtPointer(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.b.cl.Input().Mouse.SetPosition(320, 200)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+armfav"))
	d.step(historyKey(input.KeyEnter))
	if !d.b.cheatPlacementArmed() {
		t.Fatal("the line did not arm the ghost")
	}
	d.step(historyKey(input.KeyEscape))
	if d.b.cheatPlacementArmed() {
		t.Fatal("Escape did not cancel the ghost")
	}
	d.b.cl.Input().Mouse.SetPosition(260, 210)
	d.step(historyKey(input.KeyInsert))
	if !d.b.cheatPlacementArmed() || d.b.cheatPlace.key != "armfav" {
		t.Fatalf("Insert did not repeat the placement: %+v", d.b.cheatPlace)
	}
	if !d.b.cheatPlace.visible {
		t.Fatal("the repeated ghost did not take the pointer's site")
	}
	for _, command := range d.b.sess.PendingHumanCommands() {
		if command.Kind == session.HumanSpawn {
			t.Fatalf("Insert submitted a spawn instead of arming the ghost: %+v", command.Spawn)
		}
	}
	// The repeat is a placement like any other: one click places the unit.
	in := d.b.cl.Input()
	in.Mouse.SetButton(input.MouseButtonLeft, true)
	d.b.viewerStep(0, d.b.cl)
	in.Mouse.SetButton(input.MouseButtonLeft, false)
	d.b.viewerStep(0, d.b.cl)
	spawns := 0
	for _, command := range d.b.sess.PendingHumanCommands() {
		if command.Kind == session.HumanSpawn && command.Spawn.Unit == "armfav" {
			spawns++
		}
	}
	if spawns != 1 {
		t.Fatalf("spawn requests = %d", spawns)
	}
}

// +spawn <unit> feeds the same repeat, and Insert stays silent before anything
// has been aimed.
func TestInsertRepeatsSpawnCommandAndIgnoresEmpty(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.b.cl.Input().Mouse.SetPosition(320, 200)
	d.step(historyKey(input.KeyInsert))
	if d.b.cheatPlacementArmed() {
		t.Fatal("Insert armed a ghost with no earlier placement")
	}
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+spawn armfav"))
	d.step(historyKey(input.KeyEnter))
	d.step(historyKey(input.KeyEscape))
	d.step(historyKey(input.KeyInsert))
	if !d.b.cheatPlacementArmed() || d.b.cheatPlace.key != "armfav" {
		t.Fatalf("Insert did not repeat +spawn: %+v", d.b.cheatPlace)
	}
}

// The ghost rejects a site the spawn predicate refuses, and the same request is
// accepted at a legal one: the check is the placement validator, not a
// coordinate guess.
func TestCheatPlacementRejectsOffMapSite(t *testing.T) {
	b := newTestBattle(testCatalogON05(), testWorldON05(100, 100))
	def, ok := b.cat.Unit("armfav")
	if !ok {
		t.Fatal("fixture unit missing")
	}
	if _, _, _, reason := b.sess.PreviewSpawnPlacement(def, -10<<16, 0, -10<<16, units.FacingSouth); reason == "" {
		t.Fatal("an off-map point was admitted")
	}
	if _, _, _, reason := b.sess.PreviewSpawnPlacement(def, 160<<16, 0, 160<<16, units.FacingSouth); reason != "" {
		t.Fatalf("a legal point was refused: %s", reason)
	}
}

// A left click on an admitted site spawns the unit and retires the ghost; the
// build placement latch and the cheat ghost never own the same press.
func TestCheatPlacementClickSpawnsThroughHandleInput(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.b.cl.Input().Mouse.SetPosition(320, 200)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+armfav"))
	d.step(historyKey(input.KeyEnter))
	if !d.b.cheatPlacementArmed() {
		t.Fatal("the line did not arm the ghost")
	}
	d.step(historyKey(input.KeyEnter))
	d.step(historyKey(input.KeyEscape))
	if !d.b.cheatPlacementArmed() {
		t.Fatal("an unrelated key cancelled the ghost")
	}
	in := d.b.cl.Input()
	in.Mouse.SetButton(input.MouseButtonLeft, true)
	d.b.viewerStep(0, d.b.cl)
	in.Mouse.SetButton(input.MouseButtonLeft, false)
	d.b.viewerStep(0, d.b.cl)
	if d.b.cheatPlacementArmed() {
		t.Fatal("the click did not retire the ghost")
	}
	pending := d.b.sess.PendingHumanCommands()
	spawns := 0
	for _, command := range pending {
		if command.Kind == session.HumanSpawn {
			spawns++
			if command.Spawn.Unit != "armfav" {
				t.Fatalf("spawn request = %+v", command.Spawn)
			}
		}
	}
	if spawns != 1 {
		t.Fatalf("spawn requests = %d, all = %+v", spawns, pending)
	}
}

// Escape cancels the ghost without clearing the selection: the same precedence
// the armed build placement keeps.
func TestCheatPlacementEscapeCancels(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.b.cl.Input().Mouse.SetPosition(320, 200)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+armfav"))
	d.step(historyKey(input.KeyEnter))
	if !d.b.cheatPlacementArmed() {
		t.Fatal("the line did not arm the ghost")
	}
	d.step(historyKey(input.KeyEscape))
	if d.b.cheatPlacementArmed() {
		t.Fatal("Escape did not cancel the ghost")
	}
	for _, command := range d.b.sess.PendingHumanCommands() {
		if command.Kind == session.HumanSpawn {
			t.Fatalf("cancelled ghost still spawned: %+v", command.Spawn)
		}
	}
}

// Arming the ghost drops an armed build placement, and the two never share the
// pointer.
func TestCheatPlacementDropsBuildPlacement(t *testing.T) {
	b := newTestBattle(testCatalogON05(), testWorldON05(100, 100))
	product, ok := b.cat.Unit("armsolar")
	if !ok {
		t.Fatal("fixture product missing")
	}
	b.armPlacement(product)
	if !b.battleState().PlacementArmed() {
		t.Fatal("build placement did not arm")
	}
	if !b.armCheatPlacement("armfav") {
		t.Fatal("cheat placement did not arm")
	}
	if b.battleState().PlacementArmed() {
		t.Fatal("the build ghost survived the cheat ghost")
	}
	b.disarmCheatPlacement()
	if b.armCheatPlacement("nosuchunit") || b.cheatPlacementArmed() {
		t.Fatal("an unknown name armed the ghost")
	}
}

// The ghost's site height comes from the terrain under the pointer, so the
// reported commit point is the one the ghost drew.
func TestCheatPlacementSiteHeightMatchesTerrain(t *testing.T) {
	b := newTestBattle(testCatalogON05(), testWorldON05(100, 100))
	b.cl.Input().Mouse.SetPosition(320, 200)
	if !b.armCheatPlacement("armfav") {
		t.Fatal("ghost did not arm")
	}
	b.updateCheatPlacement(320, 200)
	if !b.cheatPlace.ok {
		t.Fatalf("site rejected: %s", b.cheatPlace.reason)
	}
	_, wy, _ := b.cursorWorld(320, 200)
	if want := int32(wy >> 16); b.cheatPlace.siteH != want {
		t.Fatalf("site height = %d, want %d", b.cheatPlace.siteH, want)
	}
	if !b.commitCheatPlacement() {
		t.Fatal("admitted site refused")
	}
	pending := b.sess.PendingHumanCommands()
	if len(pending) != 1 || pending[0].Spawn.Y != numeric.Fixed(int64(b.cheatPlace.siteH)<<16) {
		t.Fatalf("spawn request = %+v", pending)
	}
}
// The build rotation key turns the cheat ghost too: the arrow, the footprint
// and the landed facing all follow it, so one shortcut serves both ghosts.
func TestCheatPlacementRotationKeyTurnsGhostAndLandsTurned(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.b.sess.Community.StructureRotation = true
	d.b.sess.Build = construction.NewService(d.b.sess.World, d.b.sess.Catalog, d.b.sess.Units, d.b.sess.Econ)
	d.b.sess.Build.Rules = construction.CommunityRules{}
	d.b.sess.Build.Community.StructureRotation = true
	d.b.cl.Input().Mouse.SetPosition(320, 200)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+armsolar"))
	d.step(historyKey(input.KeyEnter))
	if !d.b.cheatPlacementArmed() {
		t.Fatal("the line did not arm the ghost")
	}
	if got := d.b.cheatPlacementFacing(); got != units.FacingSouth {
		t.Fatalf("fresh ghost facing = %d, want south", got)
	}
	if !d.b.cycleCommunityPlacementFacing(1, 320, 200) {
		t.Fatal("the rotation key was refused for the cheat ghost")
	}
	turned := d.b.cheatPlacementFacing()
	if turned == units.FacingSouth {
		t.Fatal("the cheat ghost did not turn")
	}
	in := d.b.cl.Input()
	in.Mouse.SetButton(input.MouseButtonLeft, true)
	d.b.viewerStep(0, d.b.cl)
	in.Mouse.SetButton(input.MouseButtonLeft, false)
	d.b.viewerStep(0, d.b.cl)
	if d.b.cheatPlacementArmed() {
		t.Fatal("the click did not retire the ghost")
	}
	for _, command := range d.b.sess.PendingHumanCommands() {
		if command.Kind == session.HumanSpawn && command.Spawn.Facing != uint8(turned) {
			t.Fatalf("spawn facing = %d, want the ghost's %d", command.Spawn.Facing, turned)
		}
	}
}
