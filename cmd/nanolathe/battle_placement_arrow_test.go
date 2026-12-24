package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// The turn arrow is a mark, not a second edge: it reaches at most a fifth of
// the footprint's short side in from the tip, so a 9x9 site (the Hercules'
// 144-pixel box) no longer carries a shaft half as long as the whole box.
func TestFacingArrowStaysShort(t *testing.T) {
	const foot = int32(9 * 16)
	l, top, r, btm := int32(0), int32(0), foot, foot
	for _, facing := range []units.StructureFacing{units.FacingSouth, units.FacingEast, units.FacingNorth, units.FacingWest} {
		blocks := placementArrowBlocks(l, top, r, btm, facing)
		if len(blocks) == 0 {
			t.Fatalf("%v: no arrow blocks", facing)
		}
		cx, cy := l+(r-l)/2, top+(btm-top)/2
		const margin int32 = 2
		var tipsX, tipsY int32
		switch facing {
		case units.FacingEast:
			tipsX, tipsY = cx+(r-l)/2-margin, cy
		case units.FacingWest:
			tipsX, tipsY = cx-(r-l)/2+margin, cy
		case units.FacingNorth:
			tipsX, tipsY = cx, cy-(btm-top)/2+margin
		default:
			tipsX, tipsY = cx, cy+(btm-top)/2-margin
		}
		limit := foot*20/100 + 4
		for _, blk := range blocks {
			bx, by := blk.X+blk.W/2, blk.Y+blk.H/2
			dx, dy := bx-tipsX, by-tipsY
			if dx < 0 {
				dx = -dx
			}
			if dy < 0 {
				dy = -dy
			}
			reach := dx + dy
			if reach > limit {
				t.Fatalf("%v: block %+v reaches %d px back from the tip, limit %d", facing, blk, reach, limit)
			}
			if blk.X < l || blk.Y < top || blk.X+blk.W > r || blk.Y+blk.H > btm {
				t.Fatalf("%v: block %+v leaves the footprint", facing, blk)
			}
		}
	}
}
