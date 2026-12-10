package client

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/drawlist"
)

// TestStructureSpriteSettle pins the three gates a structure must pass before
// it is offered: it is a completed structure rather than a unit or a nanoframe,
// and its geometry has held for the settle window.
func TestStructureSpriteSettle(t *testing.T) {
	c := &Client{modelFrameSerial: 100, cam: &camera.Camera{}}
	g := &drawlist.ModelGeometry{Cache: drawlist.ModelCacheKey{Body: 1}}

	settled := &cachedModelBody{structure: true, lastGeometryFrame: 100 - structureSpriteSettle}
	if ok, level := c.structureSprite(settled, g); !ok || level != 0 {
		t.Fatalf("settled structure offer = %v/%d want true/0", ok, level)
	}

	fresh := &cachedModelBody{structure: true, lastGeometryFrame: 100 - structureSpriteSettle + 1}
	if ok, _ := c.structureSprite(fresh, g); ok {
		t.Fatalf("structure inside the settle window was offered")
	}

	constructing := &cachedModelBody{structure: true, construction: 0.5,
		lastGeometryFrame: 100 - structureSpriteSettle}
	if ok, _ := c.structureSprite(constructing, g); ok {
		t.Fatalf("nanoframe was offered")
	}

	unit := &cachedModelBody{structure: false, lastGeometryFrame: 100 - structureSpriteSettle}
	if ok, _ := c.structureSprite(unit, g); ok {
		t.Fatalf("mobile unit was offered")
	}
}

// TestStructureSpriteSwitch pins the environment switch.
func TestStructureSpriteSwitch(t *testing.T) {
	t.Setenv("NANOLATHE_STRUCTURE_SPRITE", "0")
	structureSpriteEnv.checked, structureSpriteEnv.on = false, false
	if structureSpriteEnabled() {
		t.Fatalf("switch off still enabled")
	}
	t.Setenv("NANOLATHE_STRUCTURE_SPRITE", "")
	structureSpriteEnv.checked, structureSpriteEnv.on = false, false
	if !structureSpriteEnabled() {
		t.Fatalf("unset switch disabled the offer")
	}
}
