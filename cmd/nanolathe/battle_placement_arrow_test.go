package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// The arrow has to sit inside the footprint rectangle for every turn and every
// footprint a battle can produce, or it would draw over ground the site check
// never validated.
func TestPlacementArrowBlocksStayInsideFootprint(t *testing.T) {
	facings := []units.StructureFacing{units.FacingSouth, units.FacingEast, units.FacingNorth, units.FacingWest}
	footprints := [][2]int32{{16, 16}, {32, 32}, {32, 64}, {64, 32}, {64, 64}, {96, 96}, {128, 128}}
	for _, facing := range facings {
		for _, fp := range footprints {
			const left, top = 40, 90
			right, bottom := left+fp[0], top+fp[1]
			blocks := placementArrowBlocks(left, top, right, bottom, facing)
			if len(blocks) < 3 {
				t.Fatalf("facing %d footprint %dx%d: got %d blocks, want the shaft plus a three-step tip", facing, fp[0], fp[1], len(blocks))
			}
			for _, blk := range blocks {
				if blk.W < 1 || blk.H < 1 {
					t.Fatalf("facing %d footprint %dx%d: empty block %+v", facing, fp[0], fp[1], blk)
				}
				if blk.X < left || blk.Y < top || blk.X+blk.W > right || blk.Y+blk.H > bottom {
					t.Fatalf("facing %d footprint %dx%d: block %+v outside %d,%d..%d,%d", facing, fp[0], fp[1], blk, left, top, right, bottom)
				}
			}
		}
	}
}

// A site too small to draw into stays empty rather than degenerating into
// single-pixel noise.
func TestPlacementArrowBlocksSkipTinySites(t *testing.T) {
	if got := placementArrowBlocks(0, 0, 4, 4, units.FacingSouth); got != nil {
		t.Fatalf("4x4 site returned %d blocks, want none", len(got))
	}
}

// The tip has to reach the leading edge the turn names: the block closest to
// that edge belongs to the facing, and it sits a hair inside it rather than out
// in the ground the site check never validated.
func TestPlacementArrowBlocksPointAtTheTurn(t *testing.T) {
	const left, top, size = 0, 0, 64
	right, bottom := int32(size), int32(size)
	cases := []struct {
		facing units.StructureFacing
		gap    func([]arrowBlock) int32
	}{
		{units.FacingSouth, func(bs []arrowBlock) int32 {
			deepest := bs[0].Y + bs[0].H
			for _, b := range bs {
				if b.Y+b.H > deepest {
					deepest = b.Y + b.H
				}
			}
			return bottom - deepest
		}},
		{units.FacingNorth, func(bs []arrowBlock) int32 {
			highest := bs[0].Y
			for _, b := range bs {
				if b.Y < highest {
					highest = b.Y
				}
			}
			return highest - top
		}},
		{units.FacingEast, func(bs []arrowBlock) int32 {
			furthest := bs[0].X + bs[0].W
			for _, b := range bs {
				if b.X+b.W > furthest {
					furthest = b.X + b.W
				}
			}
			return right - furthest
		}},
		{units.FacingWest, func(bs []arrowBlock) int32 {
			nearest := bs[0].X
			for _, b := range bs {
				if b.X < nearest {
					nearest = b.X
				}
			}
			return nearest - left
		}},
	}
	for _, c := range cases {
		blocks := placementArrowBlocks(left, top, right, bottom, c.facing)
		if len(blocks) == 0 {
			t.Fatalf("facing %d: no blocks", c.facing)
		}
		if gap := c.gap(blocks); gap < 1 || gap > 3 {
			t.Fatalf("facing %d: tip sits %d px inside the edge, want 1..3", c.facing, gap)
		}
	}
}
