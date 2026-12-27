package combat

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TestDirectHitFullDamageKeepsTheWholeBlastOnTheDirectTarget locks Modern's
// "Direct hits take full damage": the one unit the projectile contacted takes
// the blast whole even where retail's radius test or edge falloff would have
// dropped or shaved it, and the walk is unchanged when the preference is off.
//
// The blast lands four hundred world units above the target with an area of
// effect of thirty-two, so its sixteen-unit radius does not reach the target's
// bounding box at all: retail's walk loses the unit entirely, the preference
// keeps it at the whole default damage.
func TestDirectHitFullDamageKeepsTheWholeBlastOnTheDirectTarget(t *testing.T) {
	def := &content.UnitDef{UnitName: "directhit", MaxDamage: 100, Limit: -1, FootprintX: 1, FootprintZ: 1}
	weapon := &content.WeaponDef{ID: 1, AreaOfEffect: 32, DamageDefault: 20, EdgeEffectiveness: 0}

	run := func(t *testing.T, full bool) int32 {
		t.Helper()
		svc, w, terrain := splashFixture(t)
		svc.DirectHitFullDamage = full
		u := splashUnit(t, w, def, 1, 1000, 0, 1000)
		stampGroundOccupancy(t, terrain, u)
		impact := Vec3{X: u.X, Y: numeric.FixedFromInt(400), Z: u.Z}
		var handle pool.Handle
		if full {
			handle = u.Handle
		}
		svc.explodeWeaponAt(w, terrain, weapon, impact, 0, NeutralSide, 1, Vec3{}, handle)
		return u.Health
	}

	if left := run(t, true); left != 80 {
		t.Fatalf("the direct target kept %d health, want 80: a Modern direct hit takes the whole blast", left)
	}
	if left := run(t, false); left != 100 {
		t.Fatalf("the same blast with the preference off left %d health, want 100: retail's radius test drops an out-of-radius blast", left)
	}
}

// TestDirectHitFullDamageLeavesTheRestOfTheBlastOnEdge locks the half of the
// rule that must NOT change: only the contacted unit is whole. A neighbour
// inside the radius still takes the edge falloff, so it loses less than the
// direct target and more than nothing.
func TestDirectHitFullDamageLeavesTheRestOfTheBlastOnEdge(t *testing.T) {
	svc, w, terrain := splashFixture(t)
	svc.DirectHitFullDamage = true
	def := &content.UnitDef{UnitName: "directhitneighbour", MaxDamage: 100, Limit: -1, FootprintX: 1, FootprintZ: 1}
	weapon := &content.WeaponDef{ID: 1, AreaOfEffect: 32, DamageDefault: 20, EdgeEffectiveness: 0}

	direct := splashUnit(t, w, def, 1, 1000, 0, 1000)
	neighbour := splashUnit(t, w, def, 1, 1020, 0, 1000)
	stampGroundOccupancy(t, terrain, direct)
	stampGroundOccupancy(t, terrain, neighbour)

	// On the direct target, so both units are inside the sixteen-unit radius and
	// only the preference separates them: the contacted unit is whole, the
	// twenty-unit neighbour sits twelve units out through its footprint edge and
	// keeps the edge falloff.
	impact := Vec3{X: direct.X, Y: direct.Y, Z: direct.Z}
	svc.explodeWeaponAt(w, terrain, weapon, impact, 0, NeutralSide, 1, Vec3{}, direct.Handle)

	if direct.Health != 80 {
		t.Fatalf("the direct target kept %d health, want 80", direct.Health)
	}
	if neighbour.Health >= 100 || neighbour.Health <= 80 {
		t.Fatalf("the neighbour kept %d health, want the edge falloff between 81 and 99: only the contacted unit is whole", neighbour.Health)
	}
}
