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
	// A turn the player gave the ghost itself wins: a cheat spawn may name a
	// mobile unit, whose definition resolves to a single cardinal and would
	// otherwise swallow every rotation key press.
	if b.cheatPlace.turned {
		return b.cheatPlace.facing
	}
	def, found := b.cat.Unit(b.cheatPlace.key)
	if !found || def == nil {
		return units.FacingSouth
	}
	return b.communityPlacementFacing(def)
}

// cheatGhostArrowColor is the colour the spawn ghost's turn arrow draws with:
// the local player's own logo slot, the colour the body preview already wears,
// so the arrow reads as part of the unit instead of as a second marker. A
// refused site keeps the retail refusal colour, because validity must stay a
// colour change the player can see at a glance.
func (b *battleSession) cheatGhostArrowColor(c *client.Client) uint8 {
	if c == nil {
		return 0
	}
	if b == nil {
		return c.GUIColor(hud.GhostColorLegal)
	}
	cur, ok := b.presentedSnapshot(c)
	if !ok {
		return c.GUIColor(hud.GhostColorLegal)
	}
	owner := cur.Selection.LocalPlayer
	if int(owner) >= len(cur.Players) || !cur.Players[owner].Present {
		return c.GUIColor(hud.GhostColorLegal)
	}
	return cur.Players[owner].Logo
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
//
// A committed click does not retire it. One typed line stays armed until the
// player cancels it with a right click or Escape, so the ghost is a placement
// mode rather than a single shot and every accepted press places another copy
// at the site the pointer holds at that moment.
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
	// facing and turned are the ghost's own cardinal once the player turned it.
	// turned false means nobody has: the facing then comes from the retained
	// build turn, which is what an untouched pick should show.
	facing units.StructureFacing
	turned bool
}

// rotateCheatPlacement turns the ghost one cardinal and re-validates its site,
// carrying the swapped footprint of a turned structure. All four cardinals stay
// available: the cheat places the player's own unit, so the authored facing
// mask of a product the player never queued is not the local host's rule to
// enforce here.
func (b *battleSession) rotateCheatPlacement(direction int, mx, my int32) bool {
	p := b.cheatPlace
	if p == nil || b.cat == nil {
		return false
	}
	def, found := b.cat.Unit(p.key)
	if !found || def == nil {
		return false
	}
	if !p.turned {
		p.facing, p.turned = b.cheatPlacementFacing(), true
	}
	step := 1
	if direction < 0 {
		step = -1
	}
	p.facing = units.StructureFacing((int(p.facing) + step) & 3)
	if footX, footZ := units.OrientedFootprint(def, p.facing); footX > 0 && footZ > 0 {
		p.footX, p.footZ = footX, footZ
	}
	b.updateCheatPlacement(mx, my)
	return true
}

// cheatGhostEnabled reports the +place switch: true aims the unit first, false
// creates it under the pointer at once. The zero value of the field is the ghost,
// so a battle that never touched the switch aims.
func (b *battleSession) cheatGhostEnabled() bool {
	return b != nil && !b.cheatGhostOff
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
	// A fresh pick starts on the turn this product was last left on, exactly as
	// a build pick does, so the ghost opens turned the way the player aims.
	b.beginPlacementFacing(def)
	_, footX, footZ := b.communityPlacementGeometry(def)
	b.disarmPlacement()
	b.cheatPlace = &cheatPlacement{key: key, footX: footX, footZ: footZ}
	return true
}

// disarmCheatPlacement retires the ghost; every exit path (right click, Escape,
// a product pick, a replacement line, battle teardown) goes through here so
// nothing outlives its check. A committed click is not one of them: the mode
// stays up for the next placement.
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
	// The site words are filled exactly as updatePlacement fills them for an
	// armed product — same pointer projection, same anchor snap, same predicate,
	// same site height, same valid bit. The ghost draws, colours and turns
	// through those words, so it cannot drift from an armed placement: the only
	// difference is which predicate answers (battle_placement.go).
	in := &b.battleState().Input
	wx, wy, wz := b.cursorWorld(mx, my)
	in.BuildMX, in.BuildMY = mx, my
	in.BuildFootX, in.BuildFootZ = p.footX, p.footZ
	cellX, cellZ := world.PlacementAnchor(wx, wz, p.footX, p.footZ)
	in.BuildCellX, in.BuildCellZ = cellX, cellZ
	// The predicate answers both the verdict and the height the site stands at:
	// a ghost projected at the pointer's own ground height floats above or sinks
	// below the cell it will land on, and that error grows with the zoom factor,
	// so the height is taken from the accepted site whenever there is one.
	siteX, siteY, siteZ, reason := b.sess.PreviewSpawnPlacement(def, wx, wy, wz, b.cheatPlacementFacing())
	p.visible, p.reason, p.ok = true, reason, reason == ""
	if p.ok {
		p.siteH = int32(siteY >> 16)
	} else {
		p.siteH = int32(wy >> 16)
	}
	// A spawn has no builder handle, so the armed-build predicate cannot answer
	// for it; the words it would have written are written from the spawn site
	// instead, and the valid bit is the spawn verdict. That keeps the marker on
	// the same projection, colour and turn path an armed product uses.
	_ = siteX
	_ = siteZ
	in.BuildSiteH = p.siteH
	in.BuildOK = p.ok
	in.BuildNeedsClear = false
	p.cellX, p.cellZ = cellX, cellZ
}

// commitCheatPlacement sends the validated site as an ordinary spawn request:
// the footprint's centre and the site height, exactly the pair the build path
// stores, so the unit lands on the box the player aimed with. The ghost itself
// is left alone: the caller keeps it armed so the next press places another
// copy, and the site it carries is re-resolved under the pointer every frame.
func (b *battleSession) commitCheatPlacement() bool {
	p := b.cheatPlace
	if p == nil || !p.ok {
		return false
	}
	// The request carries the same cell the marker showed: the footprint centre of
	// that cell and the height the ghost stood at, which is the pair the build
	// path stores. Deriving it from the predicate's answer instead would let the
	// unit land on a cell the marker never covered.
	x, z := world.PlacementCenter(p.cellX, p.cellZ, p.footX, p.footZ)
	y := numeric.Fixed(int64(p.siteH) << 16)
	// The turn travels with the request: the creator faces the new unit the way
	// the ghost's arrow pointed, not always south.
	_ = b.enqueueLocalBattleCommand(session.HumanCommand{
		Kind:  session.HumanSpawn,
		Spawn: session.HumanSpawnCommand{Unit: p.key, X: x, Y: y, Z: z, Facing: uint8(b.cheatPlacementFacing())},
	})
	return true
}
