package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// canalTerrain is a ten-cell channel between two wide banks: land at height 20,
// water at 0, the sea line at 10.
func canalTerrain(w, h, wetFrom, wetTo int32) *world.Terrain {
	terrain := &world.Terrain{CellW: w, CellH: h, SeaLevel: 10}
	terrain.Plot = make([]world.PlotCell, int(w)*int(h))
	for z := int32(0); z < h; z++ {
		for x := int32(0); x < w; x++ {
			var cell world.PlotCell
			if x >= wetFrom && x <= wetTo {
				cell[4] = 0
			} else {
				cell[4] = 20
			}
			terrain.Plot[int(z*w+x)] = cell
		}
	}
	return terrain
}

// A crossing drawn left to right over a channel puts the same run of lamps on
// both banks, so the front row pairs one to one: three lamps against three. The
// row is the edge's -- every lamp of the wet side stands on the water side of
// its own box, corners included -- so the two banks cannot come out with
// different front runs and three lanes cannot be sent at one lamp.
//
//	set NANOLATHE_RETAIL_ASSETS=<install root>
//	go test ./internal/session -run TestNumberedSheetPairsSymmetricBanksOneToOne -v
func TestNumberedSheetPairsSymmetricBanksOneToOne(t *testing.T) {
	const cell = numeric.Fixed(16 << 16)
	sess := &Session{World: canalTerrain(80, 80, 30, 39)}
	const boxW, boxH = 14 * cell, 22 * cell
	load := orders.RouteRect{X: 26*cell - boxW, Z: 30 * cell, W: boxW, H: boxH}
	drop := orders.RouteRect{X: 40 * cell, Z: 30 * cell, W: boxW, H: boxH}
	lanes, rows := sess.routeNumberedLanes(load, drop)
	if len(lanes) == 0 {
		t.Fatal("the sheet is empty")
	}
	loadEnds := map[[2]int64]int{}
	dropEnds := map[[2]int64]int{}
	front := 0
	for i, lane := range lanes {
		if rows[i] != routeLampFront {
			continue
		}
		front++
		loadEnds[[2]int64{int64(lane[0][0]), int64(lane[0][1])}]++
		dropEnds[[2]int64{int64(lane[1][0]), int64(lane[1][1])}]++
	}
	if front != 3 {
		t.Fatalf("the front row has %d lanes, want 3: %v", front, lanes)
	}
	if len(loadEnds) != 3 || len(dropEnds) != 3 {
		t.Fatalf("the front row uses %d load lamps and %d drop lamps, want three of each", len(loadEnds), len(dropEnds))
	}
	for end, n := range dropEnds {
		if n != 1 {
			t.Fatalf("drop lamp %v carries %d lanes: the row was sampled onto one mark", end, n)
		}
	}
}
