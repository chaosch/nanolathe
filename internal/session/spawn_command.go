package session

import (
	"fmt"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
	"github.com/nanolathe-gg/nanolathe/internal/mission"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// applySpawnCommand is Nanolathe Modern policy, not a retail cheat:
// DESIGN_INTERFACE_HUD_INPUT "Modern spawn command". Its placement is the
// retail developer spawn handler's (spawnCommandPlacement); its gate, owner
// and single exact name are the policy's. Rejections precede the ordinary
// allocator so they cannot consume creation RNG draws. owner is the issuing
// seat: the stamped seat online, the own/controlling slot in single-player
// (DESIGN_MULTIPLAYER §7.1).
func (s *Session) applySpawnCommand(c HumanSpawnCommand, owner uint8, tick uint32) {
	if s.Gameplay.Normalize() != gameplay.Modern {
		return
	}
	say := func(text string) {
		if s.publication != nil && s.publication.events != nil {
			s.publication.events.EmitAnnounce(frame.Event{Tick: tick, StatusText: text, StatusClass: 4, AnnounceSlot: 10})
		}
	}
	if s.Catalog == nil || s.World == nil || s.Units == nil || s.Econ == nil || int(owner) >= len(s.Econ.Players) || !s.Econ.Players[owner].Exists {
		say("Cannot spawn without an active local player")
		return
	}
	def, ok := s.Catalog.Unit(c.Unit)
	if !ok || def == nil {
		say(fmt.Sprintf("Unknown unit: %s", c.Unit))
		return
	}
	x, y, z, reason := s.spawnCommandPlacement(def, c.X, c.Y, c.Z)
	if reason != "" {
		say(reason)
		return
	}
	facing := units.StructureFacing(c.Facing)
	if facing > units.FacingWest {
		facing = units.FacingSouth
	}
	h, err := s.Units.CreateFacing(def, owner, x, y, z, facing)
	if err != nil {
		say("Cannot spawn: unit limit reached or unit assets unavailable")
		return
	}
	// CreateFacing selects structure geometry only; a mobile unit keeps the
	// allocator's heading, so the turn the ghost's arrow showed would never
	// reach a ship or a tank. Heading 32768 is south, so the cardinal is the
	// whole heading, not an offset added to whatever the allocator seeded.
	// This runs before movement seeds its steering records from the record, or
	// the first step would commit the allocator's facing back over this one.
	if u := s.Units.Unit(h); u != nil {
		u.Move.Heading = units.HeadingWithFacing(32768, facing)
	}
	if s.Movement != nil {
		s.Movement.EnsureUnit(s.Units.Unit(h))
	}
	// The ordinary phase-5 observer pass and tick-end publication expose the
	// new unit. No early visibility publication and no resource grant belong here.
	say(fmt.Sprintf("Spawned %s", def.UnitName))
}

// spawnCommandPlacement places a spawn request where retail's developer
// unit-spawn handler places each unit: through the mission spawner's position
// fixup — a structure snaps to its footprint grid and takes the spawner's
// height probe, a mobile keeps the captured point — and through nothing else.
// That handler runs no placement validator, so a unit may be spawned on top
// of units, structures, features or ground it could not be built on; the
// creator's own refusals (unit limit, no free slot) remain [07 R-CAM-01 §6]
// [08 R-ENTRY-01 §6]. The one refusal here is Nanolathe's: a captured point
// off the map, which retail's pointer, confined to the clamped view, could
// not supply. It draws nothing.
func (s *Session) spawnCommandPlacement(def *content.UnitDef, px, py, pz numeric.Fixed) (x, y, z numeric.Fixed, reason string) {
	// Cells are sixteen world units: the 16.16 point shifted right by 20.
	cx, cz := int64(px>>20), int64(pz>>20)
	if cx < 0 || cz < 0 || cx >= int64(s.World.CellW) || cz >= int64(s.World.CellH) {
		return 0, 0, 0, "Cannot spawn: point outside the map"
	}
	x, y, z = missionPlacementPosition(s.World, def, mission.UnitPlacement{X: int32(px), Y: int32(py), Z: int32(pz)})
	return x, y, z, ""
}

// PreviewSpawnPlacement is the single-player +<unit> ghost's site predicate:
// the same spawn-site checks checkSpawnPlacement applies, exposed so the
// presentation can colour the ghost before the player commits. It runs no
// visibility gate, because the cheat places the player's own unit rather than
// a construction order the local slot has to be able to see. An empty reason
// admits the returned position.
func (s *Session) PreviewSpawnPlacement(def *content.UnitDef, px, py, pz numeric.Fixed, facing units.StructureFacing) (x, y, z numeric.Fixed, reason string) {
	if def == nil {
		return 0, 0, 0, "Cannot spawn: unknown unit"
	}
	if _, err := world.PlacementRulesForUnit(s.Catalog, def); err != nil {
		// A definition the movement table does not classify still has to be
		// placeable, so the ghost keeps the bounds, occupancy, feature and yard
		// gates and drops only the slope, height and water aggregates that
		// profile would have supplied. Without this a MOD unit missing its
		// movement class could never be aimed anywhere.
		return s.spawnSite(def, px, py, pz, facing, true)
	}
	return s.spawnSite(def, px, py, pz, facing, false)
}

// orientedFootprint is the definition's footprint as the requested facing
// leaves it: a turned structure occupies its swapped cells, a square or a
// mobile is unchanged. The fallback keeps the plain footprint when the
// catalog cannot be consulted.
func orientedFootprint(cat *content.Catalog, def *content.UnitDef, facing units.StructureFacing) (int32, int32) {
	if def != nil {
		if footX, footZ := units.OrientedFootprint(def, facing); footX > 0 && footZ > 0 {
			return footX, footZ
		}
	}
	return world.FootprintForUnit(cat, def)
}

// checkSpawnPlacement is the Survival director's site validation
// (DESIGN_SURVIVAL §6.5): mission placement's structure snapping and height,
// then bounds, terrain, features, occupancy and building yards. The `+spawn`
// command no longer uses it; it places as retail's spawn handler does. It
// draws nothing. An empty reason admits the returned position.
func (s *Session) checkSpawnPlacement(def *content.UnitDef, px, py, pz numeric.Fixed) (x, y, z numeric.Fixed, reason string) {
	return s.spawnSite(def, px, py, pz, units.FacingSouth, false)
}

// spawnSite holds the site predicate both callers share. loose drops the
// movement-profile aggregates and keeps every other gate, for definitions the
// movement table does not classify.
func (s *Session) spawnSite(def *content.UnitDef, px, py, pz numeric.Fixed, facing units.StructureFacing, loose bool) (x, y, z numeric.Fixed, reason string) {
	// Reuse mission placement for structure snapping and authored waterline
	// height; mobiles retain the captured terrain point [08 R-ENTRY-01 §6].
	x, y, z = missionPlacementPosition(s.World, def, mission.UnitPlacement{X: int32(px), Y: int32(py), Z: int32(pz)})
	fx, fz := orientedFootprint(s.Catalog, def, facing)
	extent, err := world.NewFootprintExtent(fx, fz)
	if err != nil {
		return 0, 0, 0, "Cannot spawn: invalid unit footprint"
	}
	cx, cz := world.PlacementAnchor(x, z, fx, fz)
	rect, err := world.NewFootprintRect(world.NewFootprintAnchor(cx, cz), extent)
	if err != nil {
		return 0, 0, 0, "Cannot spawn: point outside the map"
	}
	rules, err := world.PlacementRulesForUnit(s.Catalog, def)
	if err != nil {
		if !loose {
			return 0, 0, 0, "Cannot spawn: missing movement profile"
		}
		rules = world.PlacementRules{Domain: content.MobilityGround, Waterline: def.Waterline, ProfileResolved: true}
	}
	query := world.PlacementQuery{Rect: rect, Rules: rules, Mobile: def.BMCode != 0, SkipTerrainAggregates: loose}
	if !query.Mobile {
		query.Yard, err = world.ParseYardMap(def.YardMap, int(fx), int(fz))
		if err != nil {
			return 0, 0, 0, "Cannot spawn: invalid building yard"
		}
	}
	if _, err = s.World.CheckPlacement(query); err != nil {
		return 0, 0, 0, "Cannot spawn: location blocked or unsuitable for this unit"
	}
	// The testing command conservatively excludes all existing building yards,
	// and tests occupancy/features over the whole footprint, including open
	// yard cells. This is policy, not a change to ordinary construction.
	for cz := rect.MinZ(); cz < rect.MaxZ(); cz++ {
		for cx := rect.MinX(); cx < rect.MaxX(); cx++ {
			if s.World.PlotAt(cx, cz).StructureYard() {
				return 0, 0, 0, "Cannot spawn: location overlaps a building yard"
			}
		}
	}
	if !query.Mobile {
		query.Mobile, query.Yard = true, nil
		query.SkipTerrainAggregates = true
		if _, err = s.World.CheckPlacement(query); err != nil {
			return 0, 0, 0, "Cannot spawn: location blocked"
		}
	}
	return x, y, z, ""
}
