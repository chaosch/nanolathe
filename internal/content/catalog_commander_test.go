package content

import "testing"

// The commander identity is the side record's name, so the compiler marks the
// definition it names even though stock fbIs author no `commander` key
// [08 R-SKIR-01 §3].
func TestMarkSideCommandersUsesTheSideRecord(t *testing.T) {
	units := map[string]*UnitDef{
		"armcom":   {UnitName: "ARMCOM"},
		"armpw":    {UnitName: "ARMPW"},
		"authored": {UnitName: "AUTHORED", Commander: true},
	}
	sides := []*SideDef{
		{Name: "ARM", Commander: "ARMCOM"},
		{Name: "CORE", Commander: "CORCOM"}, // named but not shipped: skipped
	}
	markSideCommanders(units, sides)
	if !units["armcom"].Commander {
		t.Fatal("the side's commander was not marked")
	}
	if units["armpw"].Commander {
		t.Fatal("an ordinary unit was marked")
	}
	if !units["authored"].Commander {
		t.Fatal("an authored commander bit was cleared")
	}
}
