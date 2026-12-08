package visibility

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
)

// TestCellCommitBulkMatchesPerCell pins the bulk commit helpers against the
// per-cell forms they replace. The bulk forms hoist the team-bit scan, the grid
// slice and the promoted wide row out of the cell loop, so the two can only
// differ in the lookups; every grid, every count, every fog mark and the dirty
// answer itself must still agree, under Strict's wrapping bytes and Modern's
// saturating counts, with a vision team, duplicated cells and off-grid cells.
func TestCellCommitBulkMatchesPerCell(t *testing.T) {
	for _, rules := range []Rules{StrictRules{}, ModernRules{}} {
		for _, saturates := range []bool{false, true} {
			t.Run(fmt.Sprintf("%T/saturates=%v", rules, saturates), func(t *testing.T) {
				terrain := flatTerrain(256, 0)
				build := func() *Service {
					s := New(terrain, ModeHistoryEnabled|ModeCurrentEnabled)
					s.SetShapes(fixtureShapes())
					s.SetRayTables(replayRayTables())
					s.Rules = rules
					s.SetLocal(0)
					s.SetVisionTeam([]PlayerID{0, 2})
					return s
				}
				bulk, cell := build(), build()
				compare := func(step, what string) {
					t.Helper()
					if !slices.EqualFunc(bulk.byteGrids[:], cell.byteGrids[:], func(a, b []uint8) bool { return slices.Equal(a, b) }) {
						t.Fatalf("%s: byte grids differ", what)
					}
					if !slices.EqualFunc(bulk.wide[:], cell.wide[:], func(a, b []uint64) bool { return slices.Equal(a, b) }) {
						t.Fatalf("%s: wide counts differ", what)
					}
					if !slices.Equal(bulk.wordMask, cell.wordMask) {
						t.Fatalf("%s: word masks differ", what)
					}
					if !slices.Equal(bulk.fogDirty, cell.fogDirty) {
						t.Fatalf("%s: fog marks differ", what)
					}
					if bulk.mappingVersion != cell.mappingVersion {
						t.Fatalf("%s: presentation revision differs", what)
					}
				}
				rng := rand.New(rand.NewSource(7))
				// A stack deep enough to reach Modern's clamp and Strict's wrap,
				// so the two arithmetics take different paths on the way down.
				for k := 0; k < 300; k++ {
					bulk.incByteGrid(60*256+61, 2, saturates)
					cell.incByteGrid(60*256+61, 2, saturates)
				}
				compare("prime", "prime")

				cells := make([]int32, 0, 48)
				for k := 0; k < 40; k++ {
					cells = append(cells, int32(rng.Intn(70*256+70)))
				}
				// Off-grid cells must be skipped by both forms.
				cells = append(cells, -1, 65536, 70000)
				// Duplicates must be applied as often by both forms.
				cells = append(cells, cells[0], cells[1], cells[0])

				for _, row := range []struct {
					owner PlayerID
					what  string
				}{{0, "local+team"}, {2, "team"}, {4, "solo"}, {12, "invalid"}} {
					want := bulk.incCells(row.owner, cells, saturates)
					got := false
					for _, c := range cells {
						got = cell.incByteGrid(int(c), row.owner, saturates) || got
					}
					if want != got {
						t.Fatalf("inc %s: dirty %v, per-cell %v", row.what, want, got)
					}
					compare(row.what+" inc", "inc "+row.what)

					want = bulk.decCells(row.owner, cells, saturates)
					got = false
					for _, c := range cells {
						got = cell.decByteGrid(int(c), row.owner, saturates) || got
					}
					if want != got {
						t.Fatalf("dec %s: dirty %v, per-cell %v", row.what, want, got)
					}
					compare(row.what+" dec", "dec "+row.what)

					if row.owner == 12 {
						continue
					}
					want = bulk.setWordCells(row.owner, cells)
					got = false
					for _, c := range cells {
						got = cell.setWordBit(int(c), row.owner) || got
					}
					if want != got {
						t.Fatalf("word %s: dirty %v, per-cell %v", row.what, want, got)
					}
					compare(row.what+" word", "word "+row.what)
				}
			})
		}
	}
}
