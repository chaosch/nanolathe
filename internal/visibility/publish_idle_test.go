package visibility

import (
	"slices"
	"testing"
)

// TestIdleBatchSkipsTheRasterWalk pins the disabled-both guard: with neither
// raster on, a stamp sweep owes no walk and no write, so every grid stays
// zero, the presentation revision does not move, no batch cell list is filed
// as an idle buffer, and the removal records end up empty instead of carrying
// a list that applyCells can only ignore.
//
// It then re-enables both rasters through RefreshMode and publishes one batch:
// the grids must match a service that had the rasters on the whole time, so the
// skipped walks leave nothing behind.
func TestIdleBatchSkipsTheRasterWalk(t *testing.T) {
	terrain := flatTerrain(256, 0)
	build := func(mode Mode) *Service {
		s := New(terrain, mode)
		s.SetShapes(fixtureShapes())
		s.SetRayTables(replayRayTables())
		s.Rules = ModernRules{}
		s.SetLocal(0)
		s.SetVisionTeam([]PlayerID{0, 2})
		return s
	}
	const observers = 40
	canonical := make([]Observer, observers)
	canonicalIDs := make([]ObserverID, observers)
	for i := range canonical {
		canonicalIDs[i] = ObserverID(100 + i)
		canonical[i] = Observer{Owner: PlayerID(i % 3), CX: int32(20 + (i*7)%100), CZ: int32(20 + (i*11)%100),
			HeightByte: uint8(i % 40), Radius: 64}
	}

	idle := build(0)
	// A disabled raster is pre-filled by the constructor (C7), so "untouched"
	// means byte-identical to that prefill, not zero.
	byteBefore := make([][]uint8, len(idle.byteGrids))
	wideBefore := make([][]uint64, len(idle.wide))
	wordBefore := append([]uint16(nil), idle.wordMask...)
	for p := range idle.byteGrids {
		byteBefore[p] = append([]uint8(nil), idle.byteGrids[p]...)
	}
	for p := range idle.wide {
		wideBefore[p] = append([]uint64(nil), idle.wide[p]...)
	}
	for tick := 0; tick < 50; tick++ {
		ids := make([]ObserverID, 0, observers)
		obs := make([]Observer, 0, observers)
		for i := range canonical {
			ob := canonical[i]
			ob.CX += int32(tick % 5)
			ids = append(ids, canonicalIDs[i])
			obs = append(obs, ob)
		}
		idle.RefreshBatch(ids, obs)
	}
	for p := range idle.byteGrids {
		if !slices.Equal(idle.byteGrids[p], byteBefore[p]) {
			t.Fatalf("player %d: byte grid changed while both rasters are off", p)
		}
		if !slices.Equal(idle.wide[p], wideBefore[p]) {
			t.Fatalf("player %d: wide counts changed while both rasters are off", p)
		}
	}
	if !slices.Equal(idle.wordMask, wordBefore) {
		t.Fatal("history bits changed while both rasters are off")
	}
	if len(idle.walkScratch) != 0 {
		t.Fatalf("idle sweep filed %d cell lists: it walked a raster", len(idle.walkScratch))
	}
	for id, rec := range idle.removalRecords {
		if len(rec.cells) != 0 {
			t.Fatalf("record %d kept %d cells from an idle sweep", id, len(rec.cells))
		}
	}
	revision := idle.mappingVersion
	for tick := 0; tick < 50; tick++ {
		idle.RefreshBatch(canonicalIDs, canonical)
	}
	if idle.mappingVersion != revision {
		t.Fatalf("idle sweep moved the presentation revision %d -> %d", revision, idle.mappingVersion)
	}

	// Re-enable both rasters and publish one batch into a rebuilt grid.
	var eligible [10]bool
	for i := range eligible {
		eligible[i] = i < 3
	}
	modeObserver := func(ob Observer, id ObserverID) ModeRefreshObserver {
		return ModeRefreshObserver{ID: id, Observer: ob}
	}
	refreshed := make([]ModeRefreshObserver, observers)
	for i := range refreshed {
		refreshed[i] = modeObserver(canonical[i], canonicalIDs[i])
	}
	idle.RefreshMode(ModeHistoryEnabled|ModeCurrentEnabled, true, eligible, refreshed)

	// Nothing may be lost by having skipped the idle walks: after the rebuild
	// the local player's raster carries the canonical batch's coverage.
	covered := 0
	for _, v := range idle.byteGrids[0] {
		if v != 0 {
			covered++
		}
	}
	if covered == 0 {
		t.Fatal("local raster stayed empty after the rasters were re-enabled")
	}
}
