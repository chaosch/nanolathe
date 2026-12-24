package main

import (
	"strings"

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
	b.placeUnitAtPointer(words[1], "Point at the battlefield before submitting +spawn")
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
	b.placeUnitAtPointer(words[0], "Point at the battlefield before submitting +"+words[0])
	return true
}

// placeUnitAtPointer is the one entry the cheat lines and the Insert key share,
// and it is the ghost switch's only fork:
//
//   - ghost on (default): the unit is aimed, not created. It follows the cursor,
//     the rotation key turns it, every site it is offered goes through the retail
//     placement validator, and the left click lands it.
//   - ghost off: the line creates the unit under the pointer at once, exactly the
//     behaviour the shorthand had before the ghost existed.
func (b *battleSession) placeUnitAtPointer(unit, offWorld string) {
	if b.cl == nil || b.cam == nil || b.cl.Input() == nil || b.cl.Input().Mouse == nil {
		return
	}
	if b.cat != nil {
		if def, ok := b.cat.Unit(unit); ok && def != nil {
			b.lastPlaceUnit = def.UnitName
		}
	}
	if b.cheatGhostEnabled() {
		b.armUnitPlacement(unit)
		return
	}
	b.spawnAtPointer(unit, offWorld)
}

// spawnAtPointer is the direct placement the ghost switch turns off: the unit is
// created on the submission frame under the pointer, with no preview and no site
// check of its own.
func (b *battleSession) spawnAtPointer(unit, offWorld string) {
	if b.cl == nil || b.cam == nil || b.cl.Input() == nil || b.cl.Input().Mouse == nil {
		return
	}
	mouse := b.cl.Input().Mouse
	x, y := int32(mouse.X), int32(mouse.Y)
	if !b.overWorld(x, y) {
		if ring := b.messageRing(); ring != nil {
			ring.Append(offWorld, 4, 0, 10, b.currentTick())
		}
		return
	}
	wx, wy, wz := b.cursorWorld(x, y)
	_ = b.enqueueLocalBattleCommand(session.HumanCommand{
		Kind:  session.HumanSpawn,
		Spawn: session.HumanSpawnCommand{Unit: unit, X: wx, Y: wy, Z: wz},
	})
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

// repeatLastPlacement is the Insert key: it repeats the unit the last cheat line
// named, at the pointer the player holds now, under whichever placement mode the
// ghost switch is on. It is silent when nothing has been aimed yet or the name no
// longer resolves, since Insert is not a command line and has nowhere to report
// to.
func (b *battleSession) repeatLastPlacement() {
	if b == nil || b.sess == nil || b.cat == nil || b.lastPlaceUnit == "" {
		return
	}
	if _, ok := b.cat.Unit(b.lastPlaceUnit); !ok {
		return
	}
	b.placeUnitAtPointer(b.lastPlaceUnit, "Point at the battlefield before Insert")
}

// placeGhostChatCommand is the ghost switch: +place on|off|toggle. It is local
// interface state of a single-player cheat, so it never travels as a command.
func (b *battleSession) placeGhostChatCommand(words []string) {
	if b == nil {
		return
	}
	mode := ""
	if len(words) > 1 {
		mode = strings.ToLower(words[1])
	}
	switch mode {
	case "on", "1", "yes", "true":
		b.cheatGhostOff = false
	case "off", "0", "no", "false":
		b.cheatGhostOff = true
	default:
		b.cheatGhostOff = !b.cheatGhostOff
	}
	state := "on: the line aims, the left click lands after the site check"
	if b.cheatGhostOff {
		state = "off: the line creates the unit under the pointer at once"
	}
	if ring := b.messageRing(); ring != nil {
		ring.Append("Cheat placement ghost "+state, 2, 0, 10, b.currentTick())
	}
}

// Capture access and the submission point before TALK closes. Only accepted
// local submissions become commands; online has no developer-spawn payload
// (DESIGN_DEVELOPER_TOOLS §8, DESIGN_MULTIPLAYER §7.4.2).
//
// A single exact catalog name goes through the ordinary cheat placement, so the
// developer shorthand obeys the same ghost switch a +<unit> line does. A pattern
// with an owner slot keeps the developer payload, which generates a unit outright
// for a named seat and is not the player's own aim.
func (b *battleSession) developerSpawnChatCommand(words []string) bool {
	if b.sess.OnlineCommandContext() || b.cl == nil || b.cam == nil || b.cl.Input() == nil || b.cl.Input().Mouse == nil {
		return true
	}
	if len(words) == 1 {
		if def, ok := b.sess.Catalog.Unit(words[0]); ok && def != nil {
			b.placeUnitAtPointer(words[0], "Point at the battlefield before submitting +"+words[0])
			return true
		}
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
