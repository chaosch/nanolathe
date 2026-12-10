package client

// Structure sprites: a completed structure whose committed geometry has held
// unchanged for a settle window is offered to the model sprites, replacing its
// per-frame raster with one quad. Every look-changing event design resets the
// window — a rotating radar or turret rebuilds every frame, an on/off switch or
// a cloak flip rebuilds once — so those structures stay on the lane and only
// the genuinely static ones bake. NANOLATHE_STRUCTURE_SPRITE=0 disables it.

import (
	"os"

	"github.com/nanolathe-gg/nanolathe/internal/drawlist"
)

// structureSpriteSettle is how many composed frames a structure's geometry must
// hold before the bake pays for itself. At 30 fps eight frames is a quarter
// second: long enough that a rotating piece never qualifies, short enough that
// a wall baked on completion is ready before the player looks at it.
const structureSpriteSettle = 8

// structureSpriteEnv caches the switch. Unset or "1" enables the offer; "0"
// disables it without touching the settle rule.
var structureSpriteEnv = struct {
	checked bool
	on      bool
}{}

func structureSpriteEnabled() bool {
	if !structureSpriteEnv.checked {
		structureSpriteEnv.checked = true
		structureSpriteEnv.on = os.Getenv("NANOLATHE_STRUCTURE_SPRITE") != "0"
	}
	return structureSpriteEnv.on
}

// structureSprite offers a completed structure's packet to the model sprites.
// The eligibility beyond the settle window is featureSprite's: the same list of
// look-changing inputs (cloak, reveal, outline, live faces, waterline, wreck
// heat) that would make a retained sprite stale.
func (c *Client) structureSprite(body *cachedModelBody, g *drawlist.ModelGeometry) (bool, uint8) {
	if c == nil || body == nil || g == nil || !structureSpriteEnabled() {
		return false, 0
	}
	if !body.structure || body.construction != 0 {
		return false, 0
	}
	if c.modelFrameSerial-body.lastGeometryFrame < structureSpriteSettle {
		return false, 0
	}
	return c.featureSprite(g)
}
