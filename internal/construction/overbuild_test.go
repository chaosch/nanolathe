package construction

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// mexDef is a metal-extracting building of the given footprint. YardMap is
// left nil: the overbuild rule reads Footprint and ExtractsMetal only, while
// the retail yard-mark gate is exercised by the world package.
func mexDef(foot int32, extracts float64) *content.UnitDef {
	return &content.UnitDef{
		Name:          "testmex",
		FootprintX:    foot,
		FootprintZ:    foot,
		ExtractsMetal: extracts,
	}
}

func coveredMex(def *content.UnitDef, owner uint8) *units.Unit {
	return &units.Unit{Def: def, Owner: owner, Alive: true}
}

// coverQuery is the shape every case builds: a covering definition of owner 1
// over a completed covered extractor.
func coverQuery(covering, covered *content.UnitDef, coveredOwner uint8) ExtractorOverbuild {
	return ExtractorOverbuild{
		CoveringDef:   covering,
		CoveringOwner: 1,
		Covered:       coveredMex(covered, coveredOwner),
		// The player-facing switch gates the Modern geometry; the table case
		// exercises the decision itself, so it stands in as switched on.
		Enabled: true,
	}
}

// TestModernOverbuildExtractorsRules pins the Modern overbuild decision table:
// a strictly larger own extractor covers a completed smaller one that sits on
// metal, and every other combination keeps the retail refusal.
func TestModernOverbuildExtractorsRules(t *testing.T) {
	small := mexDef(3, 0.001)
	large := mexDef(5, 0.003)
	wide := &content.UnitDef{Name: "wide", FootprintX: 9, FootprintZ: 3, ExtractsMetal: 0.003}
	rules := &ModernRules{}

	cases := []struct {
		name    string
		q       ExtractorOverbuild
		admit   bool
		comment string
	}{
		{
			name:  "larger covers smaller on metal",
			q:     coverQuery(large, small, 1),
			admit: true,
		},
		{
			name:  "smaller cannot cover larger",
			q:     coverQuery(small, large, 1),
			admit: false,
		},
		{
			name:    "equal size replaces in place",
			q:       coverQuery(mexDef(5, 0.003), large, 1),
			admit:   true,
			comment: "the same footprint rebuilt on its own deposit is a replacement, not a downgrade",
		},
		{
			name:    "one axis narrower rejected",
			q:       coverQuery(large, wide, 1),
			admit:   false,
			comment: "5x5 over 9x3 is larger in area but narrower in X, so it refuses",
		},
		{
			name:  "other player's extractor rejected",
			q:     coverQuery(large, small, 2),
			admit: false,
		},
		{
			name:  "non extractor covering rejected",
			q:     coverQuery(mexDef(9, 0), small, 1),
			admit: false,
		},
		{
			name:  "non extractor covered rejected",
			q:     coverQuery(large, mexDef(3, 0), 1),
			admit: false,
		},
		{
			name: "dying covered rejected",
			q: ExtractorOverbuild{
				CoveringDef: large, CoveringOwner: 1,
				Covered: &units.Unit{Def: small, Owner: 1, Alive: true, Dying: true},
			},
			admit: false,
		},
		{
			name: "mobile covered rejected",
			q: ExtractorOverbuild{
				CoveringDef: large, CoveringOwner: 1,
				Covered: &units.Unit{Def: &content.UnitDef{
					FootprintX: 3, FootprintZ: 3, ExtractsMetal: 0.001, BMCode: 1,
				}, Owner: 1, Alive: true},
			},
			admit: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := rules.OverbuildExtractors(c.q); got != c.admit {
				t.Fatalf("OverbuildExtractors = %v, want %v (%s)", got, c.admit, c.comment)
			}
			// Strict and Community keep the retail answer for the same query.
			if (StrictRules{}).OverbuildExtractors(c.q) {
				t.Fatalf("StrictRules admitted the cover, retail behaviour is refusal")
			}
			if (CommunityRules{}).OverbuildExtractors(c.q) {
				t.Fatalf("CommunityRules admitted the cover, retail behaviour is refusal")
			}
		})
	}
}
