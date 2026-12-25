package world

import "testing"

// TestPlacementStructureYardOverbuildExemption pins the Modern extractor
// overbuild hook at the yard-mark gate [04 §6.2]: a completed building's
// yard-marked cells reject a new footprint, and AdmitStructureYard is the only
// thing that can waive that rejection. A nil hook is the retail answer, so
// every existing caller keeps today's behaviour without changes.
func TestPlacementStructureYardOverbuildExemption(t *testing.T) {
	ter := legalityTerrain(t, 9, 9, 100)
	extent, _ := NewFootprintExtent(3, 3)
	rect, _ := NewFootprintRect(NewFootprintAnchor(3, 3), extent)
	// YardMap of nine `o` cells: every covered cell asks the gate.
	yard := []YardCell{0x2f, 0x2f, 0x2f, 0x2f, 0x2f, 0x2f, 0x2f, 0x2f, 0x2f}

	const covered int16 = 7
	for z := rect.MinZ(); z < rect.MaxZ(); z++ {
		for x := rect.MinX(); x < rect.MaxX(); x++ {
			cell := ter.PlotAt(x, z)
			cell.SetOccupantA(covered)
			cell.SetStructureYard(true)
		}
	}

	if _, err := ter.CheckPlacement(PlacementQuery{Rect: rect, Yard: yard}); err == nil {
		t.Fatal("structure-yard mark did not reject the overlapping footprint with no exemption")
	}

	var seen []uint16
	admit := func(occupant uint16) bool {
		seen = append(seen, occupant)
		return occupant == uint16(covered)
	}
	if _, err := ter.CheckPlacement(PlacementQuery{Rect: rect, Yard: yard, AdmitStructureYard: admit}); err != nil {
		t.Fatalf("admitted structure yard still rejected: %v", err)
	}
	// Both gates consult the same hook: the yard mark and the ground
	// occupancy word are written by the same stamp.
	if want := 2 * len(yard); len(seen) != want {
		t.Fatalf("gate asked %d times, want twice per yard cell (%d)", len(seen), want)
	}
	for _, occupant := range seen {
		if occupant != uint16(covered) {
			t.Fatalf("gate saw occupant %d, want %d", occupant, covered)
		}
	}

	// A hook that refuses every occupant is exactly the retail answer.
	refuse := func(uint16) bool { return false }
	if _, err := ter.CheckPlacement(PlacementQuery{Rect: rect, Yard: yard, AdmitStructureYard: refuse}); err == nil {
		t.Fatal("refusing hook still admitted the cover")
	}

	// The occupant-identity gate is untouched: a mobile unit standing in the
	// rectangle still rejects, because the overbuild hook waives the yard mark
	// and nothing else.
	ter.PlotAt(rect.MinX(), rect.MinZ()).SetOccupantA(0)
	ter.PlotAt(rect.MinX(), rect.MinZ()).SetStructureYard(false)
	ter.PlotAt(rect.MaxX()-1, rect.MaxZ()-1).SetOccupantA(11)
	ter.PlotAt(rect.MaxX()-1, rect.MaxZ()-1).SetStructureYard(false)
	if _, err := ter.CheckPlacement(PlacementQuery{Rect: rect, Yard: yard, AdmitStructureYard: admit}); err == nil {
		t.Fatal("a bare occupant from another identity was admitted by the overbuild hook")
	}
}
