package session

// Which of the numbered sheet's lanes run on ground a wheel can take. The sheet
// is the crossing's rule for which lamp answers which; this reading is only for
// the picture, which colours a leg by it (battle_transport_route.go).

import (
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// NumberedLaneDry reports, lane by lane in the sheet's order, whether the
// straight run between that lane's two lamps stays on ground a wheel can take:
// no water under it and no cliff across it. The painter colours a lane by this,
// so a leg the sheet sends over the water is told apart from one that runs on
// the beach. A leg that leaves the map counts as not on land.
func (s *Session) NumberedLaneDry(load, drop orders.RouteRect) []bool {
	lanes, _ := s.routeNumberedLanes(load, drop)
	out := make([]bool, len(lanes))
	for i, lane := range lanes {
		out[i] = s.laneOnLand(lane[0][0], lane[0][1], lane[1][0], lane[1][1])
	}
	return out
}

// laneOnLand walks one straight run in half-cell steps and stops at the first
// sample that is off the map, under the sea line, or more than a wheel's climb
// above the sample before it. Two height units a half cell is a 1:4 slope, about
// what retail's ground movers take; the sample that asks for more is a cliff.
func (s *Session) laneOnLand(ax, az, bx, bz numeric.Fixed) bool {
	if s == nil || s.World == nil {
		return true
	}
	const step = 8 << 16
	const climb = 2 << 16
	sea := numeric.Fixed(int64(s.World.SeaLevel) << 16)
	prev := s.World.HeightAt(ax, az)
	if prev <= sea {
		return false
	}
	dx := int64(bx) - int64(ax)
	dz := int64(bz) - int64(az)
	span := dx
	if span < 0 {
		span = -span
	}
	if dz < 0 {
		if -dz > span {
			span = -dz
		}
	} else if dz > span {
		span = dz
	}
	steps := span / step
	if steps < 1 {
		steps = 1
	}
	for i := int64(1); i <= steps; i++ {
		h := s.World.HeightAt(
			numeric.Fixed(int64(ax)+dx*i/steps),
			numeric.Fixed(int64(az)+dz*i/steps))
		if h < 0 || h <= sea {
			return false
		}
		d := int64(h) - int64(prev)
		if d < 0 {
			d = -d
		}
		if d > climb {
			return false
		}
		prev = h
	}
	return true
}
