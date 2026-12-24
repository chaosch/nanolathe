package main

import (
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
	"github.com/nanolathe-gg/nanolathe/internal/session"
)

// spawnChatCommand captures the submission frame's pointer, before TALK's
// input ownership or a later camera movement can change the requested point.
// Nanolathe Modern policy: DESIGN_INTERFACE_HUD_INPUT "Modern spawn command".
func (b *battleSession) spawnChatCommand(words []string) {
	say := func(text string) {
		if ring := b.messageRing(); ring != nil {
			ring.Append(text, 4, 0, 10, b.currentTick())
		}
	}
	if b.sess == nil {
		return
	}
	if b.sess.Gameplay.Normalize() != gameplay.Modern {
		say("+spawn requires Modern gameplay")
		return
	}
	if len(words) != 2 {
		say("Usage: +spawn <unit>, for example +spawn armck")
		return
	}
	b.armUnitPlacement(words[1])
}

// unitNameChatCommand keeps the Modern exact-name shorthand when developer
// access is off (DESIGN_INTERFACE_HUD_INPUT "Modern spawn command"). With
// access, the retail default handler owns patterns and optional player slots
// in both gameplay modes [07 R-CAM-01 §6][07 R-CAM-01 §9].
func (b *battleSession) unitNameChatCommand(words []string) bool {
	if b == nil || b.sess == nil || b.sess.Catalog == nil || len(words) == 0 {
		return false
	}
	if b.developer.authorized {
		return b.developerSpawnChatCommand(words)
	}
	if len(words) != 1 {
		return false
	}
	if b.sess.Gameplay.Normalize() != gameplay.Modern {
		return false
	}
	if def, ok := b.sess.Catalog.Unit(words[0]); !ok || def == nil {
		return false
	}
	b.armUnitPlacement(words[0])
	return true
}

// armUnitPlacement raises the cheat placement ghost at the submission frame's
// pointer. The unit is not created here: it follows the cursor until the left
// click commits it through the retail placement validator, so a spawn lands on
// ground that unit could actually stand on (battle_cheat_place.go).
func (b *battleSession) armUnitPlacement(unit string) {
	if b.cl == nil || b.cam == nil || b.cl.Input() == nil || b.cl.Input().Mouse == nil {
		return
	}
	if !b.armCheatPlacement(unit) {
		if ring := b.messageRing(); ring != nil {
			ring.Append("Unknown unit: "+unit, 4, 0, 10, b.currentTick())
		}
		return
	}
	mouse := b.cl.Input().Mouse
	b.updateCheatPlacement(int32(mouse.X), int32(mouse.Y))
	b.lastPlaceUnit = b.cheatPlace.key
	if ring := b.messageRing(); ring != nil {
		ring.Append("Click to place "+unit+", right-click to cancel", 2, 0, 10, b.currentTick())
	}
}

// repeatLastPlacement is the Insert key: it raises the ghost for the unit the
// last +<unit> line named, at the pointer the player is holding now. It is
// silent when nothing has been aimed yet or the name no longer resolves, since
// Insert is not a command line and has nowhere to report to.
func (b *battleSession) repeatLastPlacement() {
	if b == nil || b.sess == nil || b.cat == nil || b.lastPlaceUnit == "" {
		return
	}
	if _, ok := b.cat.Unit(b.lastPlaceUnit); !ok {
		return
	}
	b.armUnitPlacement(b.lastPlaceUnit)
}

// Capture access and the submission point before TALK closes. Only accepted
// local submissions become commands; online has no developer-spawn payload
// (DESIGN_DEVELOPER_TOOLS §8, DESIGN_MULTIPLAYER §7.4.2).
//
// A single exact catalog name raises the placement ghost the shorthand raises,
// because the developer payload's pattern and optional owner slot generate a
// unit outright for a named seat, which is not the player's own aim.
func (b *battleSession) developerSpawnChatCommand(words []string) bool {
	if b.sess.OnlineCommandContext() || b.cl == nil || b.cam == nil || b.cl.Input() == nil || b.cl.Input().Mouse == nil {
		return true
	}
	if len(words) == 1 && b.armCheatPlacement(words[0]) {
		mouse := b.cl.Input().Mouse
		b.updateCheatPlacement(int32(mouse.X), int32(mouse.Y))
		b.lastPlaceUnit = b.cheatPlace.key
		if ring := b.messageRing(); ring != nil {
			ring.Append("Click to place "+words[0]+", right-click to cancel", 2, 0, 10, b.currentTick())
		}
		return true
	}
	mouse := b.cl.Input().Mouse
	x, y := int32(mouse.X), int32(mouse.Y)
	if !b.overWorld(x, y) {
		return true
	}
	wx, wy, wz := b.cursorWorld(x, y)
	_ = b.enqueueLocalBattleCommand(session.HumanCommand{
		Kind: session.HumanDeveloperSpawn,
		DeveloperSpawn: session.HumanDeveloperSpawnCommand{
			Pattern: content.CanonicalKey(words[0]), Owner: uint8(localCommandInt(words, 1)),
			X: wx, Y: wy, Z: wz,
		},
	})
	return true
}