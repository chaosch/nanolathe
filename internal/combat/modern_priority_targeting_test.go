package combat

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// The Modern priority ladder: an armed unit outranks one that cannot shoot, and
// the class is decided before the threat score and the retention margin. The
// commander class is suspended (user, 2026-12-31), so a commander is ranked as
// the armed unit it is rather than as a class of its own
// (DESIGN_WEAPONS_PROJECTILES "Modern focus fire and the commander rule").
func TestModernPriorityClassLadder(t *testing.T) {
	s, w, terrain, shooter, plain, weapon := modernCombatFixture(t)
	armedDef := &content.UnitDef{UnitName: "armed", MaxDamage: 100, Limit: -1, ModelTopFixed: 16 << 16, DamageModifier: 65536}
	armedDef.CanonicalKey = content.CanonicalKey(armedDef.UnitName)
	cdef := &content.UnitDef{UnitName: "commander", MaxDamage: 100, Limit: -1, ModelTopFixed: 16 << 16, DamageModifier: 65536, Commander: true}
	cdef.CanonicalKey = content.CanonicalKey(cdef.UnitName)
	mk := func(def *content.UnitDef, cell int32) *units.Unit {
		h, err := w.Create(def, 1, cellCentre(cell), numeric.FixedFromInt(10), cellCentre(1))
		if err != nil {
			t.Fatal(err)
		}
		return w.Unit(h)
	}
	armed := mk(armedDef, 7)
	armed.Flags |= units.ArmedStatus
	armed.SlotAt(0).Weapon = weapon
	commander := mk(cdef, 9)
	commander.Flags |= units.ArmedStatus
	commander.SlotAt(0).Weapon = weapon

	if got := modernTargetClass(commander, true); got != modernClassArmed {
		t.Fatalf("commander ranked as class %d, want the armed class while the rule is suspended", got)
	}
	q := modernTargetQuery(s, w, terrain, shooter, plain, armed, commander)
	for _, candidates := range [][]Candidate{q.Candidates, {q.Candidates[2], q.Candidates[1], q.Candidates[0]}} {
		query := q
		query.Candidates = candidates
		got, _ := s.rules().SelectTarget(s, &query)
		if got == plain.Handle {
			t.Fatalf("the unarmed contact took it from two armed ones: %d", got)
		}
	}
	// Without the commander the armed unit takes it, including against a plain
	// contact the shooter already holds.
	shooter.SlotAt(0).Target = units.Target{Kind: units.TargetUnit, Unit: plain.Handle}
	q = modernTargetQuery(s, w, terrain, shooter, plain, armed)
	if got, _ := s.rules().SelectTarget(s, &q); got != armed.Handle {
		t.Fatalf("armed unit did not outrank the held plain contact: %d", got)
	}
}
