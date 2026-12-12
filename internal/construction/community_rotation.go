package construction

import (
	"fmt"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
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

// turnedExitPosition moves a factory exit point to the side the plant faces.
//
// The point QueryBuildInfo returns is model-local, so a quarter turn already
// rotates it around the plant origin; what a turn cannot fix is a point that
// sits on that origin to begin with. The stock vehicle plant, kbot lab and
// shipyard all do, which is why their products kept appearing under the south
// edge at every facing.
//
// The move is measured against the plant's exit corridor, never its bounding
// box, and it keeps the product inside that corridor instead of pushing it
// further out. The corridor is the only part of the yard that releases its
// cells while the yard is closed, so it is both the surface a product may leave
// through and the surface the placement gate accepts — and it is not centred on
// its footprint: the vehicle plant's mouth is the band rows 3..6 of a 7x7
// square, so a tank snapped to the plant centre covers a column the turned yard
// still keeps, the gate rejects every product, and the plant sits in its silent
// fifteen-tick retry armed but never spraying.
//
// South is untouched: it is the authored answer the other three derive from.
func (s *Service) turnedExitPosition(factory *units.Unit, plant StructureGeometry, def *content.UnitDef, position world.ModelWorldPosition) world.ModelWorldPosition {
	if s == nil || factory == nil {
		return position
	}
	localX, localZ, ok := exitAnchor(plant, def)
	if !ok {
		return position
	}
	rect, ok := s.PlacementForProduct(factory.Handle)
	if !ok {
		return position
	}
	// Both halves are world units: the rectangle corner through CellToWorld and
	// the local offset in cells through CellSize. Mixing the two — a cell count
	// passed straight in as world units — put the exit point a sixteenth of the
	// plant's distance from the map origin instead of on the plant, which is how
	// a turned plant came to release from nowhere.
	cell := world.CellSize()
	x := world.CellToWorld(rect.MinX()) + numeric.Fixed(int64(localX*float64(cell)))
	z := world.CellToWorld(rect.MinZ()) + numeric.Fixed(int64(localZ*float64(cell)))
	return world.NewModelWorldPosition(x, position.Y(), z)
}

// exitAnchor is the footprint-local point, measured in cells from the
// rectangle's top-left corner, where a turned plant hands its product out, and
// false when the plant reports no corridor at all.
//
// The point QueryBuildInfo returns is model-local, so a quarter turn swings it
// around the model origin; what a turn cannot fix is a point sitting on that
// origin, and the stock vehicle plant, kbot lab and shipyard all sit there. Even
// a moved point was not enough: the corridors are not centred on their
// footprints. The vehicle plant's mouth is rows 3..6 of a 7x7 square, so a 3x3
// tank snapped to the plant centre covers column 2, which the turned yard still
// holds while closed; the gate rejected every product and the plant waited in
// its silent fifteen-tick retry — armed, powered, queue intact, never spraying.
//
// The answer is the corridor itself: search it for the position nearest its
// centroid whose whole product footprint lands on cells the yard releases while
// closed, and hand the product out there. A product too large for the mouth
// cannot be released from inside it, so it is stood immediately outside the edge
// the plant faces, which is what a plant narrower than its product has to do.
func exitAnchor(plant StructureGeometry, def *content.UnitDef) (localX, localZ float64, ok bool) {
	if def == nil || plant.Facing == units.FacingSouth {
		return 0, 0, false
	}
	cells, centreX, centreZ, ok := plant.ExitCorridor()
	if !ok {
		return 0, 0, false
	}
	width, depth := plant.FootprintX, plant.FootprintZ
	productX, productZ := def.FootprintX, def.FootprintZ
	if productX <= 0 || productZ <= 0 {
		return 0, 0, false
	}
	centroidX := centreX + float64(width)/2
	centroidZ := centreZ + float64(depth)/2
	var loX, hiX, loZ, hiZ int32 = 1 << 30, -1 << 30, 1 << 30, -1 << 30
	for _, cell := range cells {
		if cell[0] < loX {
			loX = cell[0]
		}
		if cell[0] > hiX {
			hiX = cell[0]
		}
		if cell[1] < loZ {
			loZ = cell[1]
		}
		if cell[1] > hiZ {
			hiZ = cell[1]
		}
	}
	// A corridor cell is released exactly while the yard is shut [04 R-COLL-01 §4].
	released := func(x, z int32) bool {
		if x < 0 || z < 0 || x >= width || z >= depth {
			return false
		}
		cell := plant.Yard[int(z)*int(width)+int(x)]
		return cell.Selects(false) && !cell.Selects(true)
	}
	bestX, bestZ := int32(-1), int32(-1)
	bestDistance := 0.0
	for z := loZ; z+productZ-1 <= hiZ; z++ {
		for x := loX; x+productX-1 <= hiX; x++ {
			fits := true
			for cz := z; cz < z+productZ && fits; cz++ {
				for cx := x; cx < x+productX; cx++ {
					if !released(cx, cz) {
						fits = false
						break
					}
				}
			}
			if !fits {
				continue
			}
			dx := float64(x) + float64(productX)/2 - centroidX
			dz := float64(z) + float64(productZ)/2 - centroidZ
			distance := dx*dx + dz*dz
			if bestX < 0 || distance < bestDistance {
				bestX, bestZ, bestDistance = x, z, distance
			}
		}
	}
	if bestX >= 0 {
		// The anchor is the rectangle's centre because SnapFootprintAnchor biases
		// each coordinate by half the extent before flooring [04 §3.8].
		return float64(bestX) + float64(productX)/2, float64(bestZ) + float64(productZ)/2, true
	}
	switch plant.Facing {
	case units.FacingEast:
		return float64(width) + float64(productX)/2, centroidZ, true
	case units.FacingWest:
		return -float64(productX) / 2, centroidZ, true
	case units.FacingNorth:
		return centroidX, -float64(productZ) / 2, true
	}
	return centroidX, centroidZ, true
}

// reportTurnedExitBlocked names why a turned plant stopped handing products out.
//
// Retail's blocked exit is silent by contract [05 C17] and a south plant keeps
// exactly that: this speaks only for a plant whose facing the community layer
// chose, and only once every fifteen consecutive rejections, so a pad that is
// merely busy does not stream status text. The line carries the rectangle the
// gate refused and the gate's own reason — the one fact the silent retry never
// exposes, and the difference between "waiting for a hull to clear the pad" and
// "this exit point can never be legal".
func (s *Service) reportTurnedExitBlocked(factory *units.Unit, def *content.UnitDef, rect world.FootprintRect, err error) {
	if s == nil || factory == nil || def == nil || err == nil {
		return
	}
	if factory.StructureFacing&3 == units.FacingSouth {
		return
	}
	if s.blockedExits == nil {
		s.blockedExits = make(map[pool.Handle]uint32)
	}
	s.blockedExits[factory.Handle]++
	if s.blockedExits[factory.Handle]%15 != 0 {
		return
	}
	s.notifyStatus(fmt.Sprintf("%s: exit blocked at %d,%d (%v)", def.UnitName, rect.MinX(), rect.MinZ(), err))
}
