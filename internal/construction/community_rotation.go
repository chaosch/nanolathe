package construction

import (
	"fmt"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// StructureGeometry is the immutable, per-session projection of one building
// definition at one facing. Yard is derived storage; UnitDef is never changed
// [community patch engine behavior, CP-CON-5].
type StructureGeometry struct {
	Facing                 units.StructureFacing
	FootprintX, FootprintZ int32
	Yard                   []world.YardCell
}

type rotationCacheKey struct {
	def    *content.UnitDef
	facing units.StructureFacing
}

// ExitCorridor reports the factory mouth this structure turns with itself: the
// oriented yard cells the building releases only while its yard is closed —
// the pad a product leaves through — in footprint-local cell offsets, and the
// corridor's centroid in the same local units. Both follow the facing because
// the yard is oriented geometry, which is what lets one definition ship from a
// turned mouth instead of the four per-facing copies a mod would otherwise
// author (community patch engine CP-CON-5).
//
// A structure with no closed-only cell has no corridor to report, and callers
// then draw nothing rather than guess a mouth.
func (g StructureGeometry) ExitCorridor() (cells [][2]int32, centreX, centreZ float64, ok bool) {
	width := int(g.FootprintX)
	if width <= 0 || g.FootprintZ <= 0 || len(g.Yard) != width*int(g.FootprintZ) {
		return nil, 0, 0, false
	}
	var sumX, sumZ int64
	for i, cell := range g.Yard {
		// Closed-only is the authored p'c'/'C' pad: the yard selects it while
		// shut and releases it while open [04 R-COLL-01 §4].
		if !cell.Selects(false) || cell.Selects(true) {
			continue
		}
		x, z := int32(i%width), int32(i/width)
		cells = append(cells, [2]int32{x, z})
		sumX += int64(x)*2 + 1 // cell centres, so the mean lands on half cells
		sumZ += int64(z)*2 + 1
	}
	if len(cells) == 0 {
		return nil, 0, 0, false
	}
	n := float64(len(cells))
	centreX = float64(sumX)/n/2 - float64(width)/2
	centreZ = float64(sumZ)/n/2 - float64(g.FootprintZ)/2
	return cells, centreX, centreZ, true
}

// AllowedFacings returns the selected gameplay answer for a definition.
func (s *Service) AllowedFacings(def *content.UnitDef) content.FacingMask {
	return s.rules().AllowedFacings(s, def)
}

// StructureGeometry returns selected oriented geometry. A disallowed or
// malformed request becomes south, matching the order-issue clamp. CP-CON-5
// refuses rotation when either authored extent is outside 1..32.
func (s *Service) StructureGeometry(def *content.UnitDef, requested units.StructureFacing) (StructureGeometry, error) {
	if def == nil {
		return StructureGeometry{}, fmt.Errorf("construction: nil structure definition")
	}
	facing := s.ResolveStructureFacing(def, requested)
	return s.structureGeometryApplied(def, facing)
}

// ResolveStructureFacing clamps a request without allocating geometry. Creation
// paths preserve their original validation when rotation resolves to south.
func (s *Service) ResolveStructureFacing(def *content.UnitDef, requested units.StructureFacing) units.StructureFacing {
	if def == nil {
		return units.FacingSouth
	}
	facing := requested & 3
	allowed := s.AllowedFacings(def)
	if def.BMCode != 0 || def.FootprintX <= 0 || def.FootprintZ <= 0 || def.FootprintX > 32 || def.FootprintZ > 32 || allowed&units.FacingMask(facing) == 0 {
		facing = units.FacingSouth
	}
	return facing
}

// StructureGeometryFromHeading recovers the persistent facing then applies
// the selected rule. Save, give and resurrection call this before allocation.
func (s *Service) StructureGeometryFromHeading(def *content.UnitDef, heading uint16) (StructureGeometry, error) {
	return s.StructureGeometry(def, units.FacingFromHeading(heading))
}

// StructureGeometryForUnit returns creation-derived geometry for a live unit.
// Rebinding does not reinterpret existing units; new creation uses the newly
// selected answer before it reaches this method.
func (s *Service) StructureGeometryForUnit(u *units.Unit) (StructureGeometry, error) {
	if u == nil {
		return StructureGeometry{}, fmt.Errorf("construction: nil structure unit")
	}
	return s.structureGeometryApplied(u.Def, u.StructureFacing)
}

func (s *Service) structureGeometryApplied(def *content.UnitDef, facing units.StructureFacing) (StructureGeometry, error) {
	if def == nil {
		return StructureGeometry{}, fmt.Errorf("construction: nil structure definition")
	}
	facing &= 3
	key := rotationCacheKey{def: def, facing: facing}
	if s != nil && s.rotationCache != nil {
		if geometry, ok := s.rotationCache[key]; ok {
			return geometry, nil
		}
	}
	footX, footZ := units.OrientedFootprint(def, facing)
	geometry := StructureGeometry{Facing: facing, FootprintX: footX, FootprintZ: footZ}
	if def.BMCode == 0 {
		yard, err := units.OrientedYardMap(def, facing)
		if err != nil {
			return StructureGeometry{}, fmt.Errorf("construction: oriented yard: %w", err)
		}
		geometry.Yard = yard
	}
	if s != nil {
		if s.rotationCache == nil {
			s.rotationCache = make(map[rotationCacheKey]StructureGeometry)
		}
		s.rotationCache[key] = geometry
	}
	return geometry, nil
}
