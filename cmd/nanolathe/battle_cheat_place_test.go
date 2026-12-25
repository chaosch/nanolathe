package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/construction"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/settings"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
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
	// The cancel is driven as the right click a hand makes: the submission frame
	// keeps TALK's ownership, so a key enqueued right behind the closing Enter is
	// consumed by the window instead of reaching the dispatcher.
	cancelIn := d.b.cl.Input()
	cancelIn.Mouse.SetButton(input.MouseButtonRight, true)
	d.b.viewerStep(0, d.b.cl)
	cancelIn.Mouse.SetButton(input.MouseButtonRight, false)
	d.b.viewerStep(0, d.b.cl)
	if d.b.cheatPlacementArmed() {
		t.Fatal("right click did not cancel the ghost")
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

// A left click on an admitted site spawns the unit and leaves the ghost armed,
// so one typed line keeps placing; a right click is what puts the mode down and
// the clicks after it place nothing. The build placement latch and the cheat
// ghost never own the same press.
func TestCheatPlacementClickPlacesRepeatedlyUntilCancel(t *testing.T) {
	d := newTalkHistoryDriver(t)
	// The press that retires the mode is checked under the Type 1 interface, the
	// one whose right press is a contextual order: it answers on the viewport
	// whether or not anything is selected, so a cancel that sat behind it would
	// never run.
	d.b.interfaceType = settings.InterfaceTypeRightClick
	if d.b.shell != nil {
		d.b.shell.interfaceType = settings.InterfaceTypeRightClick
	}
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
	if !d.b.cheatPlacementArmed() {
		t.Fatal("the click retired the ghost instead of leaving the mode armed")
	}
	if armed := d.b.battleState().Input.PlaceCaptured; armed {
		t.Fatal("the placement bit outlived the button")
	}
	// The pointer has not moved, so the second press places a second copy of the
	// same unit at the same site: the mode is still up.
	in.Mouse.SetButton(input.MouseButtonLeft, true)
	d.b.viewerStep(0, d.b.cl)
	in.Mouse.SetButton(input.MouseButtonLeft, false)
	d.b.viewerStep(0, d.b.cl)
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
	if spawns != 2 {
		t.Fatalf("spawn requests = %d, all = %+v", spawns, pending)
	}
	// The right click retires the mode whatever the interface type does with a
	// right press, and the click after it places nothing.
	in.Mouse.SetButton(input.MouseButtonRight, true)
	d.b.viewerStep(0, d.b.cl)
	in.Mouse.SetButton(input.MouseButtonRight, false)
	d.b.viewerStep(0, d.b.cl)
	if d.b.cheatPlacementArmed() {
		t.Fatal("the right click did not retire the ghost")
	}
	in.Mouse.SetButton(input.MouseButtonLeft, true)
	d.b.viewerStep(0, d.b.cl)
	in.Mouse.SetButton(input.MouseButtonLeft, false)
	d.b.viewerStep(0, d.b.cl)
	if got := countCheatSpawns(d.b.sess.PendingHumanCommands()); got != 2 {
		t.Fatalf("spawn requests after the cancel = %d, want 2", got)
	}
}

// countCheatSpawns counts the spawn requests a driver has queued so far.
func countCheatSpawns(pending []session.HumanCommand) int {
	count := 0
	for _, command := range pending {
		if command.Kind == session.HumanSpawn {
			count++
		}
	}
	return count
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
	// The pick clears the standing ghost in the other direction too, so a mode
	// the player left up cannot place a unit over the building they just chose.
	if !b.armCheatPlacement("armfav") {
		t.Fatal("cheat placement did not arm")
	}
	b.armPlacement(product)
	if b.cheatPlacementArmed() {
		t.Fatal("the spawn ghost survived the product pick")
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
	if !d.b.cheatPlacementArmed() {
		t.Fatal("the click retired the ghost instead of leaving the mode armed")
	}
	if got := d.b.cheatPlacementFacing(); got != turned {
		t.Fatalf("the ghost lost its turn after placing: %d, want %d", got, turned)
	}
	for _, command := range d.b.sess.PendingHumanCommands() {
		if command.Kind == session.HumanSpawn && command.Spawn.Facing != uint8(turned) {
			t.Fatalf("spawn facing = %d, want the ghost's %d", command.Spawn.Facing, turned)
		}
	}
}

// The ghost follows the pointer on every frame, not only on the frames that
// reach the dispatcher's own cheat block: the HUD paints the site, the colour
// and the body from that state, so an idle frame that skipped the update drew
// an invisible or stale ghost. This is the regression the play-test reported as
// "only the arrow, no ghost".
func TestCheatGhostFollowsPointerOnIdleFrames(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.b.cl.Input().Mouse.SetPosition(320, 200)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+armfav"))
	d.step(historyKey(input.KeyEnter))
	if !d.b.cheatPlacementArmed() || !d.b.cheatPlace.visible {
		t.Fatal("the ghost did not take the pointer")
	}
	cellX, cellZ := d.b.cheatPlace.cellX, d.b.cheatPlace.cellZ
	d.b.cl.Input().Mouse.SetPosition(440, 280)
	d.b.viewerStep(0, d.b.cl)
	if !d.b.cheatPlacementArmed() {
		t.Fatal("an idle pointer frame retired the ghost")
	}
	if !d.b.cheatPlace.visible {
		t.Fatal("an idle pointer frame dropped the ghost's site")
	}
	if d.b.cheatPlace.cellX == cellX && d.b.cheatPlace.cellZ == cellZ {
		t.Fatal("an idle pointer frame left the ghost on its old cell")
	}
}

// The rotation key turns the spawn ghost even when the named unit's authored
// facings collapse to one cardinal, which is the case for every mobile unit a
// cheat line names; the turn travels with the spawn request.
func TestCheatRotationTurnsGhostAndReachesSpawn(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.b.cl.Input().Mouse.SetPosition(320, 200)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+armfav"))
	d.step(historyKey(input.KeyEnter))
	before := d.b.cheatPlacementFacing()
	if !d.b.rotateCheatPlacement(1, 320, 200) {
		t.Fatal("the rotation key was refused for a cheat ghost")
	}
	turned := d.b.cheatPlacementFacing()
	if turned == before {
		t.Fatalf("the ghost kept facing %v", before)
	}
	in := d.b.cl.Input()
	in.Mouse.SetButton(input.MouseButtonLeft, true)
	d.b.viewerStep(0, d.b.cl)
	in.Mouse.SetButton(input.MouseButtonLeft, false)
	d.b.viewerStep(0, d.b.cl)
	for _, command := range d.b.sess.PendingHumanCommands() {
		if command.Kind == session.HumanSpawn && command.Spawn.Unit == "armfav" {
			if command.Spawn.Facing != uint8(turned) {
				t.Fatalf("spawn facing = %d, ghost faced %v", command.Spawn.Facing, turned)
			}
			return
		}
	}
	t.Fatal("the turned ghost did not spawn")
}

// +place is the ghost switch. Off keeps the shorthand's original behaviour: the
// line creates the unit under the pointer on the submission frame, with no ghost
// and nothing to click twice.
func TestPlaceSwitchOffCreatesUnderPointerAtOnce(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.b.cl.Input().Mouse.SetPosition(320, 200)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+place off"))
	d.step(historyKey(input.KeyEnter))
	if d.b.cheatGhostEnabled() {
		t.Fatal("+place off left the ghost armed")
	}
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+armfav"))
	d.step(historyKey(input.KeyEnter))
	if d.b.cheatPlacementArmed() {
		t.Fatal("the line raised a ghost with the switch off")
	}
	spawns := 0
	for _, command := range d.b.sess.PendingHumanCommands() {
		if command.Kind == session.HumanSpawn && command.Spawn.Unit == "armfav" {
			spawns++
		}
	}
	if spawns != 1 {
		t.Fatalf("spawns = %d, want the line to create the unit at once", spawns)
	}
	// Insert repeats the same unit under the same switch: it creates too.
	d.b.cl.Input().Mouse.SetPosition(360, 240)
	d.step(historyKey(input.KeyInsert))
	if d.b.cheatPlacementArmed() {
		t.Fatal("Insert raised a ghost with the switch off")
	}
	spawns = 0
	for _, command := range d.b.sess.PendingHumanCommands() {
		if command.Kind == session.HumanSpawn && command.Spawn.Unit == "armfav" {
			spawns++
		}
	}
	if spawns != 2 {
		t.Fatalf("spawns after Insert = %d, want 2", spawns)
	}
}

// The marker sits on the pointer on every frame, refused site or not. The spawn
// predicate answers a refusal with the zero point, so a site taken from its
// return values would snap the ghost to the map's north-west corner — the
// play-test report of the ghost starting out displaced from the pointer.
func TestCheatGhostStaysOnPointerWhenSiteRefused(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.b.cl.Input().Mouse.SetPosition(320, 200)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+armfav"))
	d.step(historyKey(input.KeyEnter))
	if !d.b.cheatPlacementArmed() {
		t.Fatal("the line did not arm the ghost")
	}
	// The update is driven directly: the fixture's pointer publisher is a host
	// sample, so SetPosition alone would not reach the frame the ghost reads.
	for _, point := range [][2]int32{{420, 260}, {520, 330}, {640, 210}} {
		d.b.updateCheatPlacement(point[0], point[1])
		p := d.b.cheatPlace
		if p == nil {
			t.Fatal("the ghost vanished")
		}
		wx, _, wz := d.b.cursorWorld(point[0], point[1])
		cellX, cellZ := world.PlacementAnchor(wx, wz, p.footX, p.footZ)
		if p.cellX != cellX || p.cellZ != cellZ {
			t.Fatalf("pointer %v: marker cell = (%d,%d), pointer cell = (%d,%d)",
				point, p.cellX, p.cellZ, cellX, cellZ)
		}
	}
}
