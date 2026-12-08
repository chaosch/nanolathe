package visibility

import (
	"reflect"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// batchState is everything a publication run may change: the two grids, the
// saturation row, the removed/kept footprints and the presentation revision.
type batchState struct {
	mode       Mode
	wordMask   []uint16
	byteGrids  [10][]uint8
	wide       [10][]uint64
	footprints map[ObserverID]footprint
	records    map[ObserverID]*removalRecord
	mappingVer uint64
	fogTracked bool
	fogDirty   []uint64
}

func snapshot(s *Service) batchState {
	st := batchState{mode: s.mode, wordMask: append([]uint16(nil), s.wordMask...),
		mappingVer: s.mappingVersion, fogTracked: s.fogTracked,
		fogDirty: append([]uint64(nil), s.fogDirty...)}
	for p := range s.byteGrids {
		st.byteGrids[p] = append([]uint8(nil), s.byteGrids[p]...)
		st.wide[p] = append([]uint64(nil), s.wide[p]...)
	}
	if s.footprints != nil {
		st.footprints = make(map[ObserverID]footprint, len(s.footprints))
		for id, f := range s.footprints {
			st.footprints[id] = f
		}
	}
	if s.removalRecords != nil {
		st.records = make(map[ObserverID]*removalRecord, len(s.removalRecords))
		for id, r := range s.removalRecords {
			cells := append([]int32(nil), r.cells...)
			cp := *r
			cp.cells = cells
			st.records[id] = &cp
		}
	}
	return st
}

// TestRefreshBatchMatchesSerialRefresh pins the contract of the batch
// publisher: walking the rasters on worker goroutines and applying the lists in
// the caller's order must leave exactly the state a serial Refresh run leaves,
// throttle included (internal/visibility/publish.go RefreshBatch).
func TestRefreshBatchMatchesSerialRefresh(t *testing.T) {
	const observers = 48
	build := func() *Service {
		s := newTestService(&world.Terrain{CellW: 128, CellH: 128}, ModeHistoryEnabled|ModeCurrentEnabled)
		s.SetLocal(0)
		return s
	}
	serial, batch := build(), build()
	ids := make([]ObserverID, observers)
	list := make([]Observer, observers)
	for i := range ids {
		ids[i] = ObserverID(uint16(100 + i))
		list[i] = Observer{
			Owner: PlayerID(i % 3), CX: int32(2 + (i*3)%28), CZ: int32(2 + (i*5)%28),
			HeightByte: uint8(10 + i%30), Radius: 320,
		}
	}
	for i := range ids {
		serial.Refresh(ids[i], list[i])
	}
	batch.RefreshBatch(ids, list)
	if a, b := snapshot(serial), snapshot(batch); !reflect.DeepEqual(a, b) {
		t.Fatalf("first publication differs:\nserial %+v\nbatch  %+v", a, b)
	}

	// Move two thirds of the observers: the old footprints must be removed
	// with the recorded cells before the new ones publish.
	for i := 0; i < observers; i += 3 {
		list[i].CX += 2
		list[i].CZ++
	}
	for i := range ids {
		serial.Refresh(ids[i], list[i])
	}
	batch.RefreshBatch(ids, list)
	if a, b := snapshot(serial), snapshot(batch); !reflect.DeepEqual(a, b) {
		t.Fatalf("republished publication differs")
	}

	// A second run with unchanged inputs exercises the throttle: the batch must
	// not walk them and must leave the state untouched.
	batch.RefreshBatch(ids, list)
	serial.Refresh(ids[0], list[0])
	if a, b := snapshot(serial), snapshot(batch); !reflect.DeepEqual(a, b) {
		t.Fatalf("throttled publication differs")
	}
}

// The terrain-ray raster is the shipped default, and it reads the ray table's
// spoke cache, which is filled lazily. The batch publisher must warm it before
// any worker reads it; this run drives that path through both publishers.
func TestRefreshBatchMatchesSerialRefreshOnRays(t *testing.T) {
	table := content.LOSTable{TableNum: 1, NumLines: 4}
	for range 4 {
		table.Lines = append(table.Lines, []int32{1, 1, 1})
	}
	build := func() *Service {
		terrain := flatTerrain(32, 0)
		s := New(terrain, ModeHistoryEnabled|ModeCurrentEnabled|ModeTerrainRay)
		s.SetRayTables(&content.LOSTables{NumTables: 2, Tables: []content.LOSTable{{}, table}})
		s.SetLocal(0)
		return s
	}
	serial, batch := build(), build()
	const observers = 24
	ids := make([]ObserverID, observers)
	list := make([]Observer, observers)
	for i := range ids {
		ids[i] = ObserverID(uint16(200 + i))
		list[i] = Observer{Owner: PlayerID(i % 2), CX: int32(6 + i%20), CZ: int32(6 + (i*2)%20),
			HeightByte: uint8(20 + i%10), Radius: 32}
	}
	for i := range ids {
		serial.Refresh(ids[i], list[i])
	}
	batch.RefreshBatch(ids, list)
	if a, b := snapshot(serial), snapshot(batch); !reflect.DeepEqual(a, b) {
		t.Fatalf("ray publication differs:\nserial %+v\nbatch  %+v", a, b)
	}
}

// A batch stamp sweep runs every tick on a live session, so its steady state
// must not allocate per observer: the cell lists alternate between the removal
// record and the observer's idle buffer (walkScratch), and the batch vector is
// reused. The wait group is the only object left, and it is one per run.
func TestRefreshBatchReusesWalkBuffers(t *testing.T) {
	s := newTestService(&world.Terrain{CellW: 128, CellH: 128}, ModeHistoryEnabled|ModeCurrentEnabled)
	s.SetLocal(0)
	const observers = 40
	ids := make([]ObserverID, observers)
	list := make([]Observer, observers)
	for i := range ids {
		ids[i] = ObserverID(uint16(300 + i))
		list[i] = Observer{Owner: PlayerID(i % 2), CX: int32(4 + (i*3)%24), CZ: int32(4 + (i*5)%24),
			HeightByte: uint8(12 + i%20), Radius: 320}
	}
	s.RefreshBatch(ids, list)
	flip := int32(1)
	allocs := testing.AllocsPerRun(20, func() {
		for i := range list {
			if (i+int(flip))%2 == 0 {
				list[i].CX += flip
			} else {
				list[i].CX -= flip
			}
		}
		flip = -flip
		s.RefreshBatch(ids, list)
	})
	if allocs > 1 {
		t.Fatalf("steady-state batch allocates %v objects per run, want at most the wait group", allocs)
	}
}
