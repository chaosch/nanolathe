package world

import "testing"

// cellMovers is a MobileOccupancy over a fixed cell map: the shape a building
// stamp leaves in the movement ground plane, which is the identity the mover
// gate reads back.
type cellMovers map[[2]int32]uint16

func (m cellMovers) CellOccupant(cellX, cellZ int32) uint16 {
	return m[[2]int32{cellX, cellZ}]
}

// TestPlacementMoverGateOverbuildExemption pins the third overbuild gate. A
// completed building's stamp writes its identity into the movement ground
// plane as well as into the plot word [04 R-COLL-01 §4], so covering such a
// building passes the yard-mark and occupancy-word gates through
// AdmitStructureYard and then meets the very same identity again as a "mover"
// on the mover grid. The hook has to waive that gate too, otherwise a legal
// extractor cover reads back as "occupied by a mover" on every covered cell.
func TestPlacementMoverGateOverbuildExemption(t *testing.T) {
	ter := legalityTerrain(t, 9, 9, 100)
	extent, _ := NewFootprintExtent(3, 3)
	rect, _ := NewFootprintRect(NewFootprintAnchor(3, 3), extent)
	yard := []YardCell{0x2f, 0x2f, 0x2f, 0x2f, 0x2f, 0x2f, 0x2f, 0x2f, 0x2f}

	const covered uint16 = 7
	movers := cellMovers{}
	for z := rect.MinZ(); z < rect.MaxZ(); z++ {
		for x := rect.MinX(); x < rect.MaxX(); x++ {
			cell := ter.PlotAt(x, z)
			cell.SetOccupantA(int16(covered))
			cell.SetStructureYard(true)
			movers[[2]int32{x, z}] = covered
		}
	}
	ter.SetMovers(movers)

	// Retail: the hook is absent, so the yard mark refuses first.
	if _, err := ter.CheckPlacement(PlacementQuery{Rect: rect, Yard: yard}); err == nil {
		t.Fatal("structure-yard mark did not reject the overlapping footprint with no exemption")
	}

	admit := func(occupant uint16) bool { return occupant == covered }

	// Modern: every gate consults the hook, the mover grid included.
	if _, err := ter.CheckPlacement(PlacementQuery{Rect: rect, Yard: yard, AdmitStructureYard: admit}); err != nil {
		t.Fatalf("admitted extractor cover still rejected at the mover gate: %v", err)
	}

	// A live mover standing inside the rectangle is still a refusal: the hook
	// only knows the covered building's identity.
	live := [2]int32{rect.MinX(), rect.MinZ()}
	movers[live] = 11
	if _, err := ter.CheckPlacement(PlacementQuery{Rect: rect, Yard: yard, AdmitStructureYard: admit}); err == nil {
		t.Fatal("a mobile unit inside the rectangle was admitted by the overbuild hook")
	}

	// Same refusal when the mover grid is the only witness and the plot word
	// is clean: the mover gate is not a duplicate of the occupancy-word gate.
	delete(movers, live)
	ter.PlotAt(live[0], live[1]).SetOccupantA(0)
	empty := cellMovers{}
	for k := range movers {
		if k != live {
			empty[k] = movers[k]
		}
	}
	empty[live] = 11
	ter.SetMovers(empty)
	if _, err := ter.CheckPlacement(PlacementQuery{Rect: rect, Yard: yard, AdmitStructureYard: func(uint16) bool { return false }}); err == nil {
		t.Fatal("refusing hook still admitted the cover through the mover grid")
	}
}