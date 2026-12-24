package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// Insert recalls the last +command into the open TALK editor so a cheat is
// edited and confirmed instead of retyped. It only fires while the editor holds
// the capture, and repeating it re-recalls rather than appending.
func TestInsertRecallsLastCommandIntoTalk(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("+atm"))
	d.step(historyKey(input.KeyEnter))
	if d.b.chat.lastCommand != "atm" {
		t.Fatalf("last command = %q", d.b.chat.lastCommand)
	}
	d.step(historyKey(input.KeyEnter))
	if !d.b.chat.active {
		t.Fatal("Enter did not reopen TALK")
	}
	d.step(historyKey(input.KeyInsert))
	if got := d.b.hud.talkPanel.TextOf("TALK"); got != "+atm" {
		t.Fatalf("Insert recalled %q, want %q", got, "+atm")
	}
	// Recall replaces the editor's text, so a second press is idempotent
	// rather than doubling the prefix.
	d.step(historyKey(input.KeyInsert))
	if got := d.b.hud.talkPanel.TextOf("TALK"); got != "+atm" {
		t.Fatalf("second Insert produced %q", got)
	}
	// The recalled line stays editable and commits like any typed line.
	d.step(historyKey(input.KeyEnter))
	if d.b.chat.active {
		t.Fatal("Enter did not commit the recalled line")
	}
	if d.b.chat.lastCommand != "atm" {
		t.Fatalf("committed line = %q", d.b.chat.lastCommand)
	}
}

// Insert with no last command keeps the editor's own behaviour: the token
// reaches the widget and nothing is recalled.
func TestInsertWithoutLastCommandLeavesEditorAlone(t *testing.T) {
	d := newTalkHistoryDriver(t)
	d.step(historyKey(input.KeyEnter))
	d.step(historyPaste("draft"))
	d.step(historyKey(input.KeyInsert))
	if got := d.b.hud.talkPanel.TextOf("TALK"); got != "draft" {
		t.Fatalf("the token was consumed: editor holds %q", got)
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
	if _, _, _, reason := b.sess.PreviewSpawnPlacement(def, -10<<16, 0, -10<<16); reason == "" {
		t.Fatal("an off-map point was admitted")
	}
	if _, _, _, reason := b.sess.PreviewSpawnPlacement(def, 160<<16, 0, 160<<16); reason != "" {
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