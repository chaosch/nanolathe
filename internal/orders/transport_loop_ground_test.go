package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// seaAndLandBinding answers with water west of x=100 cells and land east of
// it, so a box drawn across the coastline has both kinds of ground in it.
func seaAndLandBinding() *QueueBinding {
	return &QueueBinding{World: NewWorldQueryAdapter(WorldQueryAdapterConfig{
		TerrainHeight: func(x, _ numeric.Fixed) (numeric.Fixed, bool) {
			if x < numeric.Fixed(100<<16) {
				return 0, true
			}
			return numeric.Fixed(50 << 16), true
		},
		SeaLevel: func() uint8 { return 10 },
	})}
}

// TestTransportLoopDropsGroundCargoOnLandOnly: a drop box across a coastline
// holds open water, and handing a ground unit a water cell is a drop the
// script answers by retrying the same tile forever. The hull then looks like it
// keeps trying to unload while nothing ever comes off.
func TestTransportLoopDropsGroundCargoOnLandOnly(t *testing.T) {
	rect := transportLoopRect{X: 0, Z: 0, W: 200 << 16, H: 32 << 16}
	ground := &units.Unit{Def: &content.UnitDef{}}
	stops := transportLoopStops(rect, seaAndLandBinding(), ground, 0, 0)
	if len(stops) == 0 {
		t.Fatal("no stop on a box that is half land")
	}
	for _, s := range stops {
		if s[0] < numeric.Fixed(100<<16) {
			t.Fatalf("stop %v is on water for a ground unit", s[0])
		}
	}
}

// TestTransportLoopDropsFloatingCargoOnWater: a floater or an aircraft can be
// set down anywhere in the box, water included.
func TestTransportLoopDropsFloatingCargoOnWater(t *testing.T) {
	rect := transportLoopRect{X: 0, Z: 0, W: 200 << 16, H: 32 << 16}
	boat := &units.Unit{Def: &content.UnitDef{Floater: true}}
	stops := transportLoopStops(rect, seaAndLandBinding(), boat, 0, 0)
	water := false
	for _, s := range stops {
		if s[0] < numeric.Fixed(100<<16) {
			water = true
		}
	}
	if !water {
		t.Fatal("a floating cargo was refused every water stop")
	}
}