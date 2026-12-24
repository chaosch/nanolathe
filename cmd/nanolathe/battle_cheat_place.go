package main

import (
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/hud"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// cheatPlacementFacing is the turn the ghost's arrow names: the same retained
// cardinal the build path uses for this product, south when nothing is stored.
func (b *battleSession) cheatPlacementFacing() units.StructureFacing {
	if b == nil || b.cheatPlace == nil || b.cat == nil {
		return units.FacingSouth
	}
	def, found := b.cat.Unit(b.cheatPlace.key)
	if !found || def == nil {
		return units.FacingSouth
	}
	return b.communityPlacementFacing(def)
}

// cheatPlacement is the pending placement ghost a single-player +<unit> line
// raises. The unit follows the cursor instead of landing on the submission
// point, and every position it is offered goes through the retail placement
// validator, so a spawned unit stands where that unit could actually stand
// rather than inside terrain, another footprint, or a building yard.
//
// The ghost keeps its own derived site instead of borrowing the mobile-build
// input words: those are keyed by a live builder (commitBuild resolves one)
// and a cheat spawn has no builder at all.
type cheatPlacement struct {
	// key is the line's unit token exactly as typed; the catalog lookup is
	// case-insensitive, so the request keeps the player's spelling.
	key          string
	footX, footZ int32
	cellX, cellZ int32
	siteH        int32
	ok           bool
	// reason is the predicate's refusal text, empty while the site is legal.
	// It is what the HUD would report if the player asked why the ghost is red.
	reason string
	// visible is false while the pointer leaves the world viewport, so the
	// ghost draws nothing there and keeps no stale site.
	visible bool
}

// cheatPlacementArmed reports whether a cheat placement ghost owns the pointer.
func (b *battleSession) cheatPlacementArmed() bool {
	return b != nil && b.cheatPlace != nil
}

// cheatPlacementOK reports whether the ghost's current site is admitted, so the
// cursor can carry the same legal/illegal shape the build cursor carries.
func (b *battleSession) cheatPlacementOK() bool {
	return b != nil && b.cheatPlace != nil && b.cheatPlace.ok
}

// armCheatPlacement raises the ghost for one unit and drops any armed build
// placement, because the two ghosts compete for the same left click.
func (b *battleSession) armCheatPlacement(key string) bool {
	if b == nil || b.sess == nil || b.cat == nil || key == "" {
		return false
	}
	def, found := b.cat.Unit(key)
	if !found || def == nil {
		return false
	}
	_, footX, footZ := b.communityPlacementGeometry(def)
	b.disarmPlacement()
	b.cheatPlace = &cheatPlacement{key: key, footX: footX, footZ: footZ}
	return true
}

// disarmCheatPlacement retires the ghost; every exit path (click, cancel,
// battle teardown) goes through here so nothing outlives its check.
func (b *battleSession) disarmCheatPlacement() {
	if b == nil {
		return
	}
	b.cheatPlace = nil
}

// updateCheatPlacement tracks the ghost under the cursor and validates it with
// the spawn site predicate: bounds, terrain, features, occupancy and building
// yards, the checks the mission spawner applies to a placed unit [08 R-ENTRY-01
// §6]. It deliberately runs no visibility gate — the cheat places the player's
// own unit, not a construction order the local slot must be able to see.
func (b *battleSession) updateCheatPlacement(mx, my int32) {
	p := b.cheatPlace
	if p == nil {
		return
	}
	if b.cl == nil || b.cam == nil || !b.overWorld(mx, my) {
		p.visible, p.ok = false, false
		return
	}
	def, found := b.cat.Unit(p.key)
	if !found || def == nil {
		b.cheatPlace = nil
		return
	}
	wx, wy, wz := b.cursorWorld(mx, my)
	cellX, cellZ := world.PlacementAnchor(wx, wz, p.footX, p.footZ)
	p.cellX, p.cellZ, p.siteH = cellX, cellZ, int32(wy>>16)
	_, _, _, reason := b.sess.PreviewSpawnPlacement(def, wx, wy, wz)
	p.visible = true
	p.reason = reason
	p.ok = reason == ""
}

// commitCheatPlacement sends the validated site as an ordinary spawn request:
// the footprint's centre and the site height, exactly the pair the build path
// stores, so the unit lands on the box the player aimed with.
func (b *battleSession) commitCheatPlacement() bool {
	p := b.cheatPlace
	if p == nil || !p.ok {
		return false
	}
	x, z := world.PlacementCenter(p.cellX, p.cellZ, p.footX, p.footZ)
	y := numeric.Fixed(int64(p.siteH) << 16)
	_ = b.enqueueLocalBattleCommand(session.HumanCommand{
		Kind:  session.HumanSpawn,
		Spawn: session.HumanSpawnCommand{Unit: p.key, X: x, Y: y, Z: z},
	})
	return true
}

// drawCheatGhost paints the pending site the way the build ghost is painted:
// the footprint lies flat on the site height and takes one legality colour,
// with the facing arrow inside it.
func (b *battleSession) drawCheatGhost(c *client.Client) {
	p := b.cheatPlace
	if p == nil || c == nil || b.cam == nil || !p.visible {
		return
	}
	col := c.GUIColor(hud.GhostColorIllegal)
	if p.ok {
		col = c.GUIColor(hud.GhostColorLegal)
	}
	l := p.cellX * 16
	t := p.cellZ * 16
	r := l + p.footX*16
	btm := t + p.footZ*16
	left, top, right, bottom := b.siteRectToScreen(l, t, r, btm, p.siteH)
	b.drawFacingArrow(c, left, top, right, bottom, b.cheatPlacementFacing(), col)
}