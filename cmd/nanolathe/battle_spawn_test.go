package main

import (
	"path/filepath"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/economy"
	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/settings"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/visibility"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// A +<unit> line raises the placement ghost instead of creating the unit on
// the submission point: the left click commits it, at the site the spawn
// predicate admits, and tracking the ghost is what names that site.
func TestSpawnChatArmsPlacementAtSubmissionPointer(t *testing.T) {
	b := newTestBattle(testCatalogON05(), testWorldON05(100, 100))
	b.sess.Econ = &economy.Service{}
	b.sess.Econ.Players[0].Exists = true
	b.hud = &retailBattleHUD{talkWin: testTalkWindow()}
	in := b.cl.Input()
	in.Mouse.SetPosition(200, 100)
	if !b.openTalk(in, b.cl) {
		t.Fatal("TALK did not open")
	}
	in.Mouse.SetPosition(500, 350)
	enqueueText(in, "+SpAwN ArmFav")
	in.EnqueueToken(input.Token{Kind: input.TokenEdit, Key: input.KeyEnter})
	b.serviceTalk(in)
	if len(b.sess.PendingHumanCommands()) != 0 {
		t.Fatal("the line created the unit instead of arming its placement")
	}
	if !b.cheatPlacementArmed() || b.cheatPlace.key != "ArmFav" {
		t.Fatalf("placement ghost = %+v", b.cheatPlace)
	}
	if !b.cheatPlace.ok {
		t.Fatalf("fixture site rejected: %+v", b.cheatPlace)
	}
	armed := *b.cheatPlace
	// Re-tracking the same pointer is idempotent; a different pointer names a
	// different site, and the commit uses whatever the ghost is showing.
	b.updateCheatPlacement(500, 350)
	if *b.cheatPlace != armed {
		t.Fatalf("re-tracking the same pointer moved the site: %+v", b.cheatPlace)
	}
	b.updateCheatPlacement(400, 300)
	site := *b.cheatPlace
	if site.cellX == armed.cellX && site.cellZ == armed.cellZ {
		t.Fatal("pointer movement did not move the ghost site")
	}
	if !site.ok {
		t.Fatalf("second site rejected: %s", site.reason)
	}
	x, z := world.PlacementCenter(site.cellX, site.cellZ, site.footX, site.footZ)
	y := numeric.Fixed(int64(site.siteH) << 16)
	if !b.commitCheatPlacement() {
		t.Fatal("admitted site refused")
	}
	pending := b.sess.PendingHumanCommands()
	if len(pending) != 1 || pending[0].Kind != session.HumanSpawn || pending[0].Spawn.Unit != "ArmFav" || pending[0].Spawn.X != x || pending[0].Spawn.Y != y || pending[0].Spawn.Z != z {
		t.Fatalf("spawn request = %+v", pending)
	}
	// One click places one unit; the ghost does not stay armed for a second.
	b.disarmCheatPlacement()
	if b.cheatPlacementArmed() {
		t.Fatal("ghost survived its commit")
	}
}

func TestSpawnChatRejectsUsageChromeAndStrict(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		x, y       float32
		mode       gameplay.Mode
	}{
		{"missing", "+spawn", 300, 200, gameplay.Modern},
		{"extra", "+spawn armck extra", 300, 200, gameplay.Modern},
		{"chrome", "+spawn armck", 10, 450, gameplay.Modern},
		{"strict", "+spawn armck", 300, 200, gameplay.Strict31},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newTestBattle(testCatalogON05(), testWorldON05(100, 100))
			b.sess.Gameplay = tc.mode
			b.cl.Input().Mouse.SetPosition(tc.x, tc.y)
			b.dispatchLocalCommand(tc.text)
			if len(b.sess.PendingHumanCommands()) != 0 {
				t.Fatal("invalid spawn was queued")
			}
			if len(b.messageRing().Visible()) == 0 {
				t.Fatal("missing chat feedback")
			}
		})
	}
}

// The Modern `+<unit>` shorthand raises the same placement ghost `+spawn
// <unit>` raises; everything else stays plain chat without feedback.
func TestUnitNameChatShorthandParse(t *testing.T) {
	b := newTestBattle(testCatalogON05(), testWorldON05(100, 100))
	b.cl.Input().Mouse.SetPosition(300, 200)
	b.dispatchLocalCommand("  +ArmFav")
	if len(b.sess.PendingHumanCommands()) != 0 {
		t.Fatal("shorthand created the unit instead of arming its placement")
	}
	if !b.cheatPlacementArmed() || b.cheatPlace.key != "ArmFav" {
		t.Fatalf("shorthand ghost = %+v", b.cheatPlace)
	}
	for _, tc := range []struct {
		name, text string
		mode       gameplay.Mode
	}{
		{"unknown name", "+hello", gameplay.Modern},
		{"arguments", "+armfav extra", gameplay.Modern},
		{"no plus", "armfav", gameplay.Modern},
		{"strict", "+armfav", gameplay.Strict31},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newTestBattle(testCatalogON05(), testWorldON05(100, 100))
			b.sess.Gameplay = tc.mode
			b.cl.Input().Mouse.SetPosition(300, 200)
			b.dispatchLocalCommand(tc.text)
			if len(b.sess.PendingHumanCommands()) != 0 {
				t.Fatal("non-spawn text was queued")
			}
			if len(b.messageRing().Visible()) != 0 {
				t.Fatal("plain chat produced spawn feedback")
			}
		})
	}
	// Off the battlefield the ghost still arms, so moving the pointer back over
	// the world shows it, and the line reports its own state.
	b = newTestBattle(testCatalogON05(), testWorldON05(100, 100))
	b.cl.Input().Mouse.SetPosition(10, 450)
	b.dispatchLocalCommand("+armfav")
	if len(b.sess.PendingHumanCommands()) != 0 || len(b.messageRing().Visible()) == 0 {
		t.Fatal("off-world shorthand queued or stayed silent")
	}
	if !b.cheatPlacementArmed() || b.cheatPlace.visible {
		t.Fatalf("off-world shorthand ghost = %+v", b.cheatPlace)
	}
	b.cl.Input().Mouse.SetPosition(300, 200)
	b.updateCheatPlacement(300, 200)
	if !b.cheatPlace.visible || !b.cheatPlace.ok {
		t.Fatalf("ghost did not return over the world: %+v", b.cheatPlace)
	}
}

// +LOS toggles current-sight enforcement (mode bit 1) and nothing else; it is
// not a one-way reveal. From a Permanent start the first press turns
// enforcement ON, from a True/Circular start it turns it OFF [07 R-CAM-01 §6]
// [03 R-VIS-01 §1].
func TestLOSChatCommandTogglesCurrentSightBit(t *testing.T) {
	t.Setenv(settings.EnvPath, filepath.Join(t.TempDir(), "settings.json"))
	b := newTestBattle(testCatalogON05(), testWorldON05(100, 100))
	b.dispatchLocalCommand("+los")
	pending := b.sess.PendingHumanCommands()
	if len(pending) != 1 || pending[0].Kind != session.HumanVisibility || pending[0].Visibility.ToggleMask != visibility.ModeCurrentEnabled || pending[0].Visibility.ClearMask != 0 {
		t.Fatalf("+LOS request = %+v", pending)
	}
}

func TestDeveloperSpawnChatAccessOwnerAndPointerCapture(t *testing.T) {
	for _, mode := range []gameplay.Mode{gameplay.Modern, gameplay.Strict31} {
		b := newTestBattle(testCatalogON05(), testWorldON05(100, 100))
		b.sess.Gameplay = mode
		b.cl.Input().Mouse.SetPosition(300, 200)
		x, y, z := b.cursorWorld(300, 200)
		b.dispatchLocalCommand("+arm*")
		if len(b.sess.PendingHumanCommands()) != 0 {
			t.Fatal("wildcard bypassed developer access")
		}
		b.dispatchLocalCommand("+now Film Chris Include Reload Assert")
		b.dispatchLocalCommand("+ArM* 258junk ignored # comment")
		b.dispatchLocalCommand("+armfav")
		// A single exact name is the player's own aimed unit, so it raises the
		// placement ghost instead of the developer payload.
		if !b.cheatPlacementArmed() || b.cheatPlace.key != "armfav" {
			t.Fatalf("exact name did not arm the ghost: %+v", b.cheatPlace)
		}
		pending := b.sess.PendingHumanCommands()
		if len(pending) != 1 {
			t.Fatalf("queued = %+v", pending)
		}
		want := session.HumanDeveloperSpawnCommand{Pattern: "arm*", Owner: 2, X: x, Y: y, Z: z}
		if pending[0].Kind != session.HumanDeveloperSpawn || pending[0].DeveloperSpawn != want {
			t.Fatalf("developer requests = %+v", pending)
		}
		b.cl.Input().Mouse.SetPosition(500, 350)
		b.cam.X += 50 << 16
		b.dispatchLocalCommand("+now wrong")
		if b.sess.PendingHumanCommands()[0].DeveloperSpawn != want {
			t.Fatal("pointer or access changes retargeted an accepted submission")
		}
		b.dispatchLocalCommand("+arm*")
		if len(b.sess.PendingHumanCommands()) != 1 {
			t.Fatal("revoked developer access admitted a pattern")
		}
	}
}
