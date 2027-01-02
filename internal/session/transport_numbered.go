package session

// The numbered lane sheet, and the one cycle a flying carrier works on every
// route. The sheet is the crossing's own rule for which berth of one box answers
// which berth of the other, and every route reads it: a battle and a preview
// differ only in who drew the boxes. The lamp count follows the box, so the sheet
// is written as "these six pairs first, then every lamp still unpaired faces its
// mirror" rather than as six fixed lamps.

import (
	"sort"

	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// The lamp inset the sheet works with is the box's own lamp inset, declared with
// the berth geometry in transport_fast.go, so a lamp named here and a lamp drawn
// on the plate are one point.

// frameLamp is one lamp of a box together with the edge it stands on. The edge
// is what ranks the lamp: the sheet's rows are the box's own edges, sorted by
// whether the ground outside them is water or shore.
type frameLamp struct {
	x, z numeric.Fixed
	side int
}

// frameLampRing is the box's lamp run in ring order, walked clockwise from the
// top-left corner, each lamp carrying the edge it belongs to. The plate paints
// the same run, so a lamp the sheet names and a lamp on screen are one point.
func frameLampRing(box orders.RouteRect) []frameLamp {
	var ring []frameLamp
	for k, side := range [...]int{routeSideZMin, routeSideXMax, routeSideZMax, routeSideXMin} {
		spots := routeSideLampSpots(box, side)
		if k >= 2 {
			// the bottom and the left are walked against their own run so the ring
			// keeps going the same way round the box
			for i := len(spots) - 1; i >= 0; i-- {
				ring = append(ring, frameLamp{spots[i][0], spots[i][1], side})
			}
			continue
		}
		for _, p := range spots {
			ring = append(ring, frameLamp{p[0], p[1], side})
		}
	}
	out := make([]frameLamp, 0, len(ring))
	for _, p := range ring {
		if n := len(out); n > 0 && out[n-1].x == p.x && out[n-1].z == p.z {
			continue // the corner the next edge starts from
		}
		out = append(out, p)
	}
	for len(out) > 1 && out[0].x == out[len(out)-1].x && out[0].z == out[len(out)-1].z {
		out = out[:len(out)-1] // the closing lamp is the first one again
	}
	return out
}

// cornerSibling is the other edge a corner lamp stands on. A lamp at the end of
// its side's run stands on the corner the next edge starts from, and the ring
// hands that corner to whichever edge walked it first [frameLampRing], so the
// label the lamp carries says nothing about which two edges it is really on.
func cornerSibling(box orders.RouteRect, l frameLamp) (int, bool) {
	const tol = numeric.Fixed(1 << 19) // half a cell
	inset := numeric.Fixed(routeLampInset << 16)
	switch l.side & 3 {
	case routeSideXMax, routeSideXMin:
		if l.z <= box.Z+inset+tol {
			return routeSideZMin, true
		}
		if l.z >= box.Z+box.H-inset-tol {
			return routeSideZMax, true
		}
	case routeSideZMin, routeSideZMax:
		if l.x <= box.X+inset+tol {
			return routeSideXMin, true
		}
		if l.x >= box.X+box.W-inset-tol {
			return routeSideXMax, true
		}
	}
	return 0, false
}

// FrameLamps is the lamps of one box in ring order, walked clockwise from the
// top-left corner: the box's own lamp run, the same lamps the plate paints, so
// a lamp the sheet names and a lamp on screen are one point.
func FrameLamps(box orders.RouteRect) [][2]numeric.Fixed {
	ring := frameLampRing(box)
	out := make([][2]numeric.Fixed, 0, len(ring))
	for _, p := range ring {
		out = append(out, [2]numeric.Fixed{p.x, p.z})
	}
	return out
}

// routeNumberedPairs is gone: the sheet is no longer six fixed index pairs. The
// owner's rule is the one the demonstration drawn on a coast shows -- the lamps
// that face the water pair with the lamps that face the water, the lamps against
// the shore pair with the shore, and what is left between them pairs together.
// An index table cannot know which edge of a box is the wet one, so the rows are
// read from the terrain outside each edge instead [routeLampRank].

// The sheet's rows. A box drawn along a coast has one, two or three wet edges, so
// the row a lamp belongs to is read from the ground outside its own edge: the
// front row faces the water, the back row faces the shore, and an edge the coast
// splits is the middle row.
const (
	routeLampFront = iota
	routeLampMid
	routeLampBack
)

// routeLampRank is the row the edge under a lamp belongs to: every sample outside
// the edge is water, the edge is the front row; every sample is dry, it is the
// back row; a coast that splits the edge puts it in the middle. Nothing here knows
// about a box being "left" or "right" -- the row is a property of the coast the
// player drew along.
func (s *Session) routeLampRank(box orders.RouteRect, side int) int {
	if s == nil || s.World == nil {
		return routeLampBack
	}
	const samples = 4
	wet := 0
	nx, nz := sideNormal(side)
	for i := 0; i < samples; i++ {
		x, z := pointOnSide(box, side, int64(2*i+1), int64(2*samples))
		px := x + numeric.Fixed(int64(nx)*int64(2*routeBerthStand))
		pz := z + numeric.Fixed(int64(nz)*int64(2*routeBerthStand))
		if !s.routeDry(px, pz) {
			wet++
		}
	}
	switch wet {
	case 0:
		return routeLampBack
	case samples:
		return routeLampFront
	}
	return routeLampMid
}

// routeLampRankAt is the row one lamp belongs to, read from that lamp and not
// from the edge it happens to be labelled with: how far water is from the lamp
// itself. A lamp standing in water, or one cell off it, is the front row; two to
// three cells off is the middle row; further than that is the back row.
//
// The label on a corner lamp is arbitrary -- the ring hands a corner to whichever
// edge walked it first [frameLampRing] -- and on a box whose wet edge is a long
// side the two corner lamps of that edge carry the label of the short edge
// instead. Read by distance, a corner is simply the lamp nearest the water and
// lands in the front row without a rule about corners at all.
func (s *Session) routeLampRankAt(l frameLamp) int {
	if s == nil || s.World == nil {
		return routeLampBack
	}
	const cell = numeric.Fixed(1 << 20)
	if !s.routeDry(l.x, l.z) {
		return routeLampFront
	}
	for d := int64(1); d <= 3; d++ {
		step := numeric.Fixed(d * int64(cell))
		wet := false
		for _, dir := range [4][2]int64{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			if !s.routeDry(l.x+numeric.Fixed(dir[0]*int64(step)), l.z+numeric.Fixed(dir[1]*int64(step))) {
				wet = true
				break
			}
		}
		if !wet {
			continue
		}
		if d <= 1 {
			return routeLampFront
		}
		return routeLampMid
	}
	return routeLampBack
}

// NumberedLanes is the lanes of a box pair with no terrain to read: every lamp is
// ranked as shore, so the sheet is the plain mirror of one box onto the other. The
// dispatcher never uses it -- a living route reads its rows from the world
// [routeNumberedLanes] -- but the picture and the tools still want a sheet for two
// rectangles alone, and this is that sheet.
func NumberedLanes(load, drop orders.RouteRect) [][2][2]numeric.Fixed {
	lanes, _ := numberedLanes(load, drop, func(orders.RouteRect, int) int { return routeLampBack }, nil)
	return lanes
}

// RouteNumberedLanes is the sheet a living route cuts, for the picture. The
// dispatcher's lanes and the lanes drawn on screen have to be one sheet: the
// no-terrain form [NumberedLanes] puts every lamp in one row, so a picture drawn
// from it shows pairs the route never works -- the drawing was reading the plain
// mirror while the hulls were reading the rows.
func (s *Session) RouteNumberedLanes(load, drop orders.RouteRect) [][2][2]numeric.Fixed {
	lanes, _ := s.routeNumberedLanes(load, drop)
	return lanes
}

// routeNumberedLanes is the sheet of a living route: the same pairing, with each
// lamp ranked by the water outside its own edge.
func (s *Session) routeNumberedLanes(load, drop orders.RouteRect) ([][2][2]numeric.Fixed, []int) {
	return numberedLanes(load, drop, s.routeLampRank, s.routeLampRankAt)
}

// numberedLanes cuts one lane -- one LRU -- per pair of lamps, each as (load
// point, unload point), and reports the row each lane belongs to.
//
// The two boxes are paired row by row, never lamp by index: the front lamps of the
// one box pair with the front lamps of the other, the back row with the back row,
// and the middle row with the middle row. A keel hull then works a front lane and
// stands in the water at both ends, an aircraft works a back lane and never leaves
// the shore, and a hull that swims and drives takes the row between them. The box
// with the smaller X is the left one, whatever order the two boxes were published
// in: the sheet is written left box against right box.
//
// Inside a row both sides are ordered along the same world axis, the one across the
// line between the boxes [boxCrossAxis], so the i-th lamp of one box faces the i-th
// lamp of the other. Two legs of one row therefore run parallel and never cross --
// overlapping legs are allowed, a crossing pair is not: a box drawn askew pairs its
// own row on the diagonal it was drawn on. Where one box has more lamps in a row
// than the other -- a coast that wets two edges here and three there -- the longer
// side is sampled evenly, so every lamp of the row is used once and none is left
// without a lane, and no lamp is used twice.
func numberedLanes(load, drop orders.RouteRect, rank func(orders.RouteRect, int) int, rankAt func(frameLamp) int) ([][2][2]numeric.Fixed, []int) {
	left, right := load, drop
	swapped := false
	if drop.X*2+drop.W < load.X*2+load.W ||
		(drop.X*2+drop.W == load.X*2+load.W && drop.Z*2+drop.H < load.Z*2+load.H) {
		left, right = drop, load
		swapped = true
	}
	lRing, rRing := frameLampRing(left), frameLampRing(right)
	if len(lRing) == 0 || len(rRing) == 0 {
		return nil, nil
	}
	ax, az := boxCrossAxis(left, right)
	cx := int64(left.X+left.W/2+right.X+right.W/2) / 2
	cz := int64(left.Z+left.H/2+right.Z+right.H/2) / 2
	along := func(l frameLamp) int64 {
		return (int64(l.x)-cx)*ax + (int64(l.z)-cz)*az
	}
	byRow := func(ring []frameLamp, box orders.RouteRect) [3][]frameLamp {
		// The row belongs to the edge, not to the lamp. Every lamp of one side
		// stands on the same coast, so the side decides where its whole run
		// goes: read lamp by lamp, the two corner lamps of a wet long side are a
		// couple of cells further off the water than the lamp between them and
		// fell into the middle row while that one stayed in front. One edge was
		// then split across two rows, the two boxes of a symmetric crossing came
		// out with different front runs -- three lamps on one, one on the other
		// -- and the sampled pairing sent all three lanes of the row at that one
		// lamp.
		//
		// A corner stands on two edges at once, and the ring hands it to
		// whichever edge walked it first [frameLampRing], so its label is
		// arbitrary: the corner takes the row of the edge that faces the water,
		// which keeps a wet side's run whole on both boxes. A sheet built from
		// two rectangles with no terrain in hand ranks every lamp the same and
		// puts them all in the back row, which is the plain mirror it has always
		// drawn.
		rowOf := func(l frameLamp) int {
			if rank == nil {
				if rankAt == nil {
					return routeLampBack
				}
				return rankAt(l)
			}
			r := rank(box, l.side)
			if other, ok := cornerSibling(box, l); ok {
				if q := rank(box, other); q < r {
					r = q
				}
			}
			if r < 0 || r > 2 {
				r = routeLampBack
			}
			return r
		}
		var rows [3][]frameLamp
		for _, l := range ring {
			rows[rowOf(l)] = append(rows[rowOf(l)], l)
		}
		for i := range rows {
			rows[i] = sortLampsAlong(rows[i], along)
		}
		return rows
	}
	lRows, rRows := byRow(lRing, left), byRow(rRing, right)
	var lanes [][2][2]numeric.Fixed
	var rows []int
	for r := 0; r < 3; r++ {
		a, b := lRows[r], rRows[r]
		// One row of the sheet, cut end to end. Both runs are already ordered
		// along the same world axis, so the two ends of one run are the two
		// lamps nearest the same end of the other and they go together: a corner
		// pairs with a corner, the middle lamp with the middle lamp, and nothing
		// between them is crossed. The step through each run is monotone, which
		// is the part that keeps two legs of one row from crossing when the two
		// edges carry different numbers of lamps -- the long edge is walked in
		// as many steps as the short one needs, and both ends are always used.
		// A row one box does not have is not a row of the sheet: a lane needs a
		// lamp on both boxes, and pairing an empty run would put a leg on a box
		// that has no edge there.
		if len(a) == 0 || len(b) == 0 {
			continue
		}
		// One row pairs with the same row of the other box and with nothing
		// else: the front row -- the lamps on the water side -- goes to the front
		// row, the back row to the back row. Reading a row along one world axis
		// gives both runs an order, but not necessarily the same one: the axis is
		// fixed in the world while the two boxes face each other from different
		// corners, so the two runs can come out running opposite ways and the
		// ends then pair across the row. The ends are therefore compared as
		// points, and a run whose ends are the other way round is turned round
		// before the step: a corner pairs with the corner nearest it and the
		// middle lamp with the middle lamp, which is what keeps the legs of one
		// row parallel instead of crossed.
		if len(a) >= 2 && len(b) >= 2 {
			direct := lampGap(a[0], b[0]) + lampGap(a[len(a)-1], b[len(b)-1])
			crossed := lampGap(a[0], b[len(b)-1]) + lampGap(a[len(a)-1], b[0])
			if crossed < direct {
				for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
					b[i], b[j] = b[j], b[i]
				}
			}
		}
		n := len(a)
		if len(b) > n {
			n = len(b)
		}
		at := func(run []frameLamp, i int) frameLamp {
			if n == 1 || len(run) == 1 {
				return run[0]
			}
			return run[i*(len(run)-1)/(n-1)]
		}
		for i := 0; i < n; i++ {
			l, rr := at(a, i), at(b, i)
			lp := [2]numeric.Fixed{l.x, l.z}
			rp := [2]numeric.Fixed{rr.x, rr.z}
			if !swapped {
				lanes = append(lanes, [2][2]numeric.Fixed{lp, rp})
			} else {
				// The route's own load end is the right box here, so the sheet's
				// right lamp is this lane's load stop.
				lanes = append(lanes, [2][2]numeric.Fixed{rp, lp})
			}
			rows = append(rows, r)
		}
	}
	return lanes, rows
}

// lampGap is the squared distance between two lamps, so the end comparison above
// measures the pairings it is choosing between and nothing else.
func lampGap(a, b frameLamp) int64 {
	dx := int64(a.x) - int64(b.x)
	dz := int64(a.z) - int64(b.z)
	return dx*dx + dz*dz
}

// boxCrossAxis is the direction the two boxes stand side by side along, turned a
// quarter: lamps ordered along it run from one end of the crossing to the other, so
// pairing them in that order keeps the legs parallel instead of crossed.
func boxCrossAxis(a, b orders.RouteRect) (int64, int64) {
	dx := (int64(b.X)*2 + int64(b.W)) - (int64(a.X)*2 + int64(a.W))
	dz := (int64(b.Z)*2 + int64(b.H)) - (int64(a.Z)*2 + int64(a.H))
	if dx == 0 && dz == 0 {
		return 0, 1
	}
	return -dz, dx
}

// sortLampsAlong orders lamps by their place along one world axis, stable so two
// lamps on the same line keep the ring's own order.
func sortLampsAlong(in []frameLamp, key func(frameLamp) int64) []frameLamp {
	out := make([]frameLamp, len(in))
	copy(out, in)
	sort.SliceStable(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	return out
}

// routeNumberedLaneOf is the lane this carrier works, settled once and read
// back afterwards. A carrier keeps the lamp it joined on for as long as it
// stands on the route: a mate joining, dying or leaving never moves it, because
// nothing here re-reads the roster to decide an assignment that already exists.
//
// The carrier's own record holds the answer [orders.RouteMember.Lane], so the
// per-tick cost is one index into the members the caller has already walked
// [routeSlot] instead of a class sweep of the roster. The sweep runs once, when
// the carrier joins.
func (s *Session) routeNumberedLaneOf(r *orders.TransportRoute, u *units.Unit, at int) int {
	if s == nil || s.Units == nil || r == nil || u == nil {
		return -1
	}
	if at < 0 || at >= len(r.Members) || r.Members[at].Handle != u.Handle {
		at = -1
		for i := range r.Members {
			if r.Members[i].Handle != u.Handle || r.Members[i].AllocSeq != u.AllocationSerial {
				continue
			}
			at = i
			break
		}
		if at < 0 {
			return -1
		}
	}
	board := s.routeLaneBoardOf(r)
	if board == nil {
		return -1
	}
	if k := r.Members[at].LaneIndex(); k >= 0 {
		// A handed-out lane is this carrier's lamp and it stays that: the lamp is
		// the goal on every route, and the hand-out happens once. Re-testing it
		// here against the ground profile is what emptied the lane -- a lamp the
		// profile refused was given up, the row below had nothing left to hand
		// out, and the hull was left with no destination at all: no order, no
		// request, zero speed. A lamp the mover cannot reach is answered where
		// the refusal lands, not by taking the goal away [routeArrivedOrRefused].
		// Only a lane the box no longer has is given up and handed out again.
		if k < len(board.lanes) {
			return k
		}
		r.Members[at].SetLane(-1)
	}
	// First assignment: the first lamp of this carrier's own row that no other
	// member holds. A newcomer fills a free lamp rather than re-rolling the
	// roster, which is the owner's rule -- the lamps already handed out never
	// move, the roster only grows into what is free.
	used := make([]bool, len(board.lanes))
	for i := range r.Members {
		if i == at {
			continue
		}
		if k := r.Members[i].LaneIndex(); k >= 0 && k < len(used) {
			used[k] = true
		}
	}
	class, rank := s.routeLaneClassRank(r, u)
	row := routeLaneRow(class, board)
	// Only a lane this carrier can actually stand on is handed out. Reachability is
	// settled here, once, at assignment, and never re-decided while the hull walks:
	// a lamp the profile refuses is not a destination, and giving it to a hull only
	// parks it. The owner's rule is that this is decided when the LRU is handed out.
	fits := make([]int, 0, len(row))
	for _, k := range row {
		if s.routeLaneFits(u, board.lanes[k]) {
			fits = append(fits, k)
		}
	}
	// An empty lamp of this carrier's own row, and of those the one nearest to
	// where the carrier already stands: the first run of a route sends every hull
	// to the lamp that is closest to it rather than to the lowest numbered one, so
	// two carriers that join side by side take the two nearest lamps and do not
	// cross. A free lamp is always taken before any is shared -- the ground
	// profile orders the row, it does not shrink it.
	pick := -1
	for _, seg := range routeLaneRowSegments(class, board) {
		if k := routeNearestFreeLamp(board, seg, used, u); k >= 0 {
			pick = k
			break
		}
	}
	if pick < 0 && len(fits) > 0 {
		// Every lamp of the row is held: share one, the way a fourth hull of a
		// three-lamp front row always has.
		pick = fits[rank%len(fits)]
	}
	if pick < 0 {
		// Not one lamp of this carrier's row passed the ground profile. The lamp
		// is still the goal -- the owner's rule, and the reason this function
		// exists is to name one -- so the row is handed out anyway, free lamps
		// first. Refusing to name a lamp here left the hull with no destination,
		// which is not a berth the mover can argue with: it is a hull that never
		// gets an order at all. What the mover answers about the lamp it was
		// given is read where that answer lands [routeRefuseMark].
		if len(row) == 0 {
			return -1
		}
		for _, k := range row {
			if !used[k] {
				pick = k
				break
			}
		}
		if pick < 0 {
			pick = row[rank%len(row)]
		}
	}
	r.Members[at].SetLane(pick)
	return pick
}

// RouteLaneOf answers which line a carrier stands on and which lamp of the sheet
// it was given, for the interface: clicking a hull highlights its own lane. The
// lane is the one the route handed out, never a fresh assignment -- reading it
// here must not move a mark.
// RouteLanesInUse answers which lanes of one route a carrier actually holds, in
// lamp order. The sheet has a lamp pair for every lamp the two boxes carry, but
// only the pairs a carrier was given are lanes anyone runs on: the rest are lamps
// with no carrier behind them, and drawing them puts lines on the field that no
// hull will ever follow.
func (s *Session) RouteLanesInUse(routeID uint32) []int {
	if s == nil {
		return nil
	}
	var r *orders.TransportRoute
	for i := 0; i < s.routes.Len(); i++ {
		if c := s.routes.RouteAt(i); c != nil && c.ID == routeID {
			r = c
			break
		}
	}
	if r == nil {
		return nil
	}
	seen := make(map[int]bool, len(r.Members))
	var out []int
	for at, m := range r.Members {
		if m.Handle == 0 {
			continue
		}
		// A member with no lane yet is asked for the lane the route would hand
		// it, read only -- the picture has to name the same lamp the dispatch
		// pass names, and a member added this tick may not have been through that
		// pass. Nothing is written back: reading a lane must not move a mark.
		var u *units.Unit
		if s.Units != nil {
			u = s.Units.Unit(m.Handle)
		}
		k := m.LaneIndex()
		if k < 0 && u != nil {
			k = s.routeNumberedLaneOf(r, u, at)
		}
		if k < 0 || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	return out
}

func (s *Session) RouteLaneOf(h pool.Handle) (uint32, int, bool) {
	if s == nil || s.Units == nil {
		return 0, 0, false
	}
	u := s.Units.Unit(h)
	if u == nil {
		return 0, 0, false
	}
	for i := 0; i < s.routes.Len(); i++ {
		r := s.routes.RouteAt(i)
		if r == nil {
			continue
		}
		for at, m := range r.Members {
			if m.Handle != h || m.AllocSeq != u.AllocationSerial {
				continue
			}
			if k := m.LaneIndex(); k >= 0 {
				return r.ID, k, true
			}
			if k := s.routeNumberedLaneOf(r, u, at); k >= 0 {
				return r.ID, k, true
			}
			return r.ID, -1, true
		}
	}
	return 0, 0, false
}

// The three rows of the sheet. Ships work the front row, aircraft the back row,
// and a beach hull (amphibious, hover or plain ground) takes a front-row slot
// that is still free, then the middle row of a bigger sheet, then the back row.
const (
	routeLaneKeel = iota
	routeLaneAir
	routeLaneBeach
)

func (s *Session) routeLaneClassOf(u *units.Unit) int {
	if u == nil || u.Def == nil {
		return routeLaneBeach
	}
	if u.Def.CanFly {
		return routeLaneAir
	}
	if needsWater, _ := routeCarrierClass(u); needsWater {
		return routeLaneKeel
	}
	return routeLaneBeach
}

// routeLaneClassRank is a carrier's class and its place among that class in the
// roster, used only to pick the lamp a carrier shares when its row is full.
func (s *Session) routeLaneClassRank(r *orders.TransportRoute, u *units.Unit) (int, int) {
	class := s.routeLaneClassOf(u)
	rank := 0
	for _, m := range r.Members {
		o := s.Units.Unit(m.Handle)
		if o == nil || o.Dying || o.Owner != r.Owner {
			continue
		}
		if s.routeLaneClassOf(o) != class {
			continue
		}
		if o.Handle == u.Handle {
			return class, rank
		}
		rank++
	}
	return class, rank
}

// routeLaneRowSegments is routeLaneRow with the sheet rows kept apart: one
// segment per row, in the order that class fills them. A carrier looks inside
// one row before it looks at the next, so a front lamp is never passed over for
// a middle one while it is still free.
func routeLaneRowSegments(class int, board *routeLaneBoard) [][]int {
	if board == nil {
		return nil
	}
	rows := board.rows
	all := func() []int {
		var out []int
		for _, r := range rows {
			out = append(out, r...)
		}
		return out
	}
	switch class {
	case routeLaneKeel:
		if len(rows[routeLampFront]) > 0 {
			return [][]int{rows[routeLampFront]}
		}
	case routeLaneAir:
		if len(rows[routeLampBack]) > 0 {
			return [][]int{rows[routeLampBack]}
		}
	case routeLaneBeach:
		if len(rows[routeLampFront])+len(rows[routeLampMid])+len(rows[routeLampBack]) > 0 {
			return [][]int{rows[routeLampFront], rows[routeLampMid], rows[routeLampBack]}
		}
	}
	return [][]int{all()}
}

// routeNearestFreeLamp is the free lamp of one row closest to where the carrier
// already stands. Lamps are handed out in the order of the row, which is the
// order of the sheet, and where a carrier joins decides nothing about where it
// is: two hulls that join on the same side took the two lamps of a row from the
// same end, crossed on the way out and crossed again on the way back, and the
// first run of a route looked like half the carriers walking into each other.
// Ties break on the lower lane index so the sheet stays the sheet.
func routeNearestFreeLamp(board *routeLaneBoard, seg []int, used []bool, u *units.Unit) int {
	if board == nil || u == nil {
		return -1
	}
	best, bestD := -1, int64(0)
	for _, k := range seg {
		if k < 0 || k >= len(board.lanes) || (k < len(used) && used[k]) {
			continue
		}
		l := board.lanes[k]
		// Measured to the lane's load lamp, which is the point the carrier walks
		// to when it joins; the middle of the leg is not a place anyone stands.
		// A hull beside one load lamp is handed its own lane, not the lane whose
		// midpoint happens to be nearer: on a row of parallel legs the two are the
		// same order, but once the row is not square -- a lane drawn on the
		// diagonal, boxes of different widths -- the midpoint order sends the hull
		// across its mate on the way in, which is the crossing this rule is here
		// to stop.
		dx := int64(l[0][0]) - int64(u.X)
		dz := int64(l[0][1]) - int64(u.Z)
		d := dx*dx + dz*dz
		if best < 0 || d < bestD {
			best, bestD = k, d
		}
	}
	return best
}

// routeLaneRow is the lanes a class takes, in order: the rows the sheet cut, not
// an index span. A ship works the front row -- the lamps whose edge has water
// outside it -- an aircraft the back row, and a hull that swims and drives the
// middle row first and then whatever front and back slots are left. Reading the
// rows the sheet actually cut is what keeps a ship off a lamp drawn inland: the
// old spans assumed the first three lanes of the sheet were the water side, and on
// a box whose wet edge was not the one the ring started from they were not.
func routeLaneRow(class int, board *routeLaneBoard) []int {
	if board == nil {
		return nil
	}
	rows := board.rows
	all := func() []int {
		var out []int
		for _, r := range rows {
			out = append(out, r...)
		}
		return out
	}
	switch class {
	case routeLaneKeel:
		if len(rows[routeLampFront]) > 0 {
			return rows[routeLampFront]
		}
	case routeLaneAir:
		if len(rows[routeLampBack]) > 0 {
			return rows[routeLampBack]
		}
	case routeLaneBeach:
		// Front first, then the middle row, then the shore row. A hull that swims
		// and drives takes a wet-side lamp whenever one is still free: the front
		// row is the water edge, which is the row it can actually stand on, and
		// handing it the middle row while a front lamp stood empty put it inland
		// on a lamp drawn for a ship. It only falls through to the middle and
		// back rows once every front lamp is taken.
		var out []int
		out = append(out, rows[routeLampFront]...)
		out = append(out, rows[routeLampMid]...)
		out = append(out, rows[routeLampBack]...)
		if len(out) > 0 {
			return out
		}
	}
	return all()
}

// routeLaneBoard is a box pair's lamp sheet, derived once and read back every
// tick. The two rectangles are drawn once and do not move, so the sheet is a
// property of the boxes, not of the frame: re-deriving it per carrier per tick
// only spent work.
type routeLaneBoard struct {
	load, drop orders.RouteRect
	lanes      [][2][2]numeric.Fixed
	// rows holds the lane indices of each sheet row: front lamps first, the
	// middle row, then the shore row. A class is handed a row, not a span
	// [routeLaneRow].
	rows [3][]int
}

// routeLaneBoardOf returns the sheet for the route's current boxes, rebuilding
// it only when a rectangle was redrawn.
func (s *Session) routeLaneBoardOf(r *orders.TransportRoute) *routeLaneBoard {
	if s == nil || r == nil {
		return nil
	}
	if b := s.routeBoards[r.ID]; b != nil && b.load == r.Load && b.drop == r.Drop {
		return b
	}
	lanes, ranks := s.routeNumberedLanes(r.Load, r.Drop)
	if len(lanes) == 0 {
		return nil
	}
	// The boxes were redrawn, so every lamp the carriers were sent at is a
	// different point: a refusal held against the old lamp, and the leg count
	// kept for it, say nothing about the new one. Both are dropped here or a
	// hull that was refused a lamp keeps standing still for the rest of the
	// battle after the player moved the box onto reachable ground.
	for _, m := range r.Members {
		for _, drop := range [2]bool{false, true} {
			key := routeBerthKey{handle: m.Handle, drop: drop}
			delete(s.routeUnreach, key)
			delete(s.routeRefusedPoint, key)
			delete(s.routeStallBreaks, key)
		}
		delete(s.routeLeg, m.Handle)
	}
	if s.routeBoards == nil {
		s.routeBoards = make(map[uint32]*routeLaneBoard, 4)
	}
	b := &routeLaneBoard{load: r.Load, drop: r.Drop, lanes: lanes}
	for i, r := range ranks {
		if r < 0 || r > 2 {
			r = routeLampBack
		}
		b.rows[r] = append(b.rows[r], i)
	}
	s.routeBoards[r.ID] = b
	return b
}

// routeLaneFits reports whether this carrier can stand on both ends of a lane.
func (s *Session) routeLaneFits(u *units.Unit, lane [2][2]numeric.Fixed) bool {
	return s.routeLaneEndFits(u, lane, 0) && s.routeLaneEndFits(u, lane, 1)
}

// routeLaneEndFits reports whether this carrier can stand on one end of a lane.
//
// Only the end the carrier is being handed decides. A lane is a pair of lamps --
// one on the load box, one on the drop box -- and a box drawn on a shore puts its
// own lamps on the shore: a keel hull can reach a load lamp in the water and can
// never stand on a drop lamp drawn on the beach. Judging the pair as one test
// threw away every lamp of its row, and with them the whole row: every hull of
// the route was handed the one lamp that happened to have both ends wet, packed
// itself onto that single point, and the route stopped. What the player saw was
// every ship of the line stalled on the same spot at the load box. The end that
// is not being walked to does not need to be stood on: the hull works it from
// its own arm [routeAtDrop], which is exactly how a hand-driven transport sets a
// piece down on a beach.
func (s *Session) routeLaneEndFits(u *units.Unit, lane [2][2]numeric.Fixed, end int) bool {
	if s == nil || u == nil || u.Def == nil || s.Movement == nil || s.World == nil {
		return true
	}
	if u.Def.CanFly {
		return true
	}
	if end < 0 || end > 1 {
		return true
	}
	p := s.Movement.ProfileFor(u.Handle)
	// One cell is 16 world units, and the sheet keeps its points in 16.16 world
	// units. The whole footprint has to fit, not just the centre cell: a hull
	// whose centre is on the last wet cell still hangs over the beach.
	cx := int32(int64(lane[end][0]) >> 20)
	cz := int32(int64(lane[end][1]) >> 20)
	return p.CanOccupyCentered(s.World, cx, cz)
}

// routeJoinFrontier is how far from a lamp a hull may settle and still count as
// having worked it. Six cells is the movement layer's own frontier for a goal it
// cannot stand on: the route search is re-run over static terrain, and when the
// goal is sealed the order still completes at the nearest cell inside that
// radius [internal/movement modernUnreachableFrontierCells]. It is read here,
// not invented: a lamp with no water inside this radius is a lamp this hull can
// never reach.
const routeJoinFrontier = numeric.Fixed(6 << 20)

// routeCarrierFitsRoute reports whether a carrier has at least one lamp of this
// route it could work. This is asked of every carrier that walks, not only of
// ships: the lamps of a box are its corners and midpoints, taken from the drawn
// rectangle and never from the ground under it, so a box drawn inland hangs
// every lamp on dry ground and a box drawn on water hangs every lamp on water.
// A carrier handed only lamps it cannot stand on has nothing to walk to: it
// joins, is given a leg it can never close, and waits on that leg for the rest
// of the battle. The same hull stalls for the same reason whether it swims,
// crawls or hovers, which is why this is not a water question.
//
// The radius is the movement layer's own: six cells is the frontier at which a
// sealed goal is finished at the nearest cell the unit can stand in
// [internal/movement modernUnreachableFrontierCells], so a lamp with no ground
// of this carrier's kind inside that radius is a lamp the mover would never
// close either.
func (s *Session) routeCarrierFitsRoute(r *orders.TransportRoute, u *units.Unit) bool {
	if s == nil || r == nil || u == nil || u.Def == nil || s.Movement == nil || s.World == nil {
		return true
	}
	if u.Def.CanFly {
		return true
	}
	lanes, _ := s.routeNumberedLanes(r.Load, r.Drop)
	if len(lanes) == 0 {
		return true
	}
	p := s.Movement.ProfileFor(u.Handle)
	reach := int64(routeJoinFrontier) >> 20
	for _, lane := range lanes {
		for end := 0; end < 2; end++ {
			cx := int32(int64(lane[end][0]) >> 20)
			cz := int32(int64(lane[end][1]) >> 20)
			for dz := int32(-reach); dz <= int32(reach); dz++ {
				for dx := int32(-reach); dx <= int32(reach); dx++ {
					if p.CanOccupyCentered(s.World, cx+dx, cz+dz) {
						return true
					}
				}
			}
		}
	}
	return false
}

// routeNumberedBerth is the berth of one end for one carrier: its own lane's lamp
// on that end. It is the whole of this sheet's effect on the dispatcher -- the
// dispatcher then walks the carrier to that point and works it exactly as it
// works any other berth.
func (s *Session) routeNumberedBerth(r *orders.TransportRoute, u *units.Unit, box orders.RouteRect, slot routeSlot) (numeric.Fixed, numeric.Fixed, bool) {
	k := s.routeNumberedLaneOf(r, u, slot.index)
	if k < 0 {
		return 0, 0, false
	}
	board := s.routeLaneBoardOf(r)
	if board == nil || len(board.lanes) == 0 {
		return 0, 0, false
	}
	if k >= len(board.lanes) {
		k %= len(board.lanes)
	}
	lane := board.lanes[k]
	// The lamp is the goal. It is the point the sheet numbered and the point the
	// player sees on the frame, so a hull is sent at the lamp and nowhere else:
	// moving the goal to a "standable" cell beside it set the carrier walking at a
	// point that was not its lamp, which is a goal that drifts and a hull that
	// never arrives. Water, slope and footprint are answered by the mover on the
	// way, and a hull that cannot stand on the lamp works the box from arm range
	// [routeAtBerth] -- the same thing a hand-driven transport does.
	end := 0
	if routeSameBoxes(box, r.Drop) && !routeSameBoxes(box, r.Load) {
		end = 1
	}
	// The lamp is the goal, and nothing is read from the mover to pick it. LRU
	// numbering decides which lamp, the lamp is where the move goes, and the
	// mover answers the rest on the way: a goal it will not stand on is walked
	// to the nearest cell of its own class and the order completes there
	// [movement.unreachableArrival], which is the same answer a hand-driven
	// transport gets. Re-deriving a "standable" berth here meant the route was
	// running a second path search of its own before it would issue a move, and
	// a berth that drifted off its lamp is a goal that moves -- the hull was
	// walked at a point no lamp named.
	return lane[end][0], lane[end][1], true
}

// routeAirMarkWorld is how close an aircraft has to be to the lamp of its own
// lane before it counts as standing on it. Three cells: the mover stops in the
// nearest cell it will stand in, and a lamp can sit a piece's width off the spot
// the hull settles on.
const routeAirMarkWorld = numeric.Fixed(int64(48) << 16)

// routeOnAirMark reports whether an aircraft stands on the lamp of one end of
// its own lane.
func (s *Session) routeOnAirMark(u *units.Unit, r *orders.TransportRoute, box orders.RouteRect) bool {
	if u == nil || r == nil {
		return false
	}
	x, z, ok := s.routeEdgeBerth(r, u, box, routeSlot{})
	if !ok {
		return false
	}
	dx := int64(u.X - x)
	dz := int64(u.Z - z)
	lim := int64(routeAirMarkWorld)
	return dx*dx+dz*dz <= lim*lim
}

// routeAirCargo is the piece an aircraft flies to: the nearest idle piece standing
// in the load box. The arm is not the net here. An aircraft waits on a lamp at
// the rim of the box, and the box is longer than any arm, so an arm-wide search
// finds nothing at all while a hundred pieces stand inside the very box the lane
// was drawn on.
func (s *Session) routeAirCargo(r *orders.TransportRoute, u *units.Unit) *units.Unit {
	if s == nil || s.Units == nil || r == nil || u == nil {
		return nil
	}
	// Outside the box first: a piece standing beside the load lamp, within the
	// arm plus the gather margin, is the nearest lift there is -- it is already
	// where the aircraft is, and asking it in would move it away from the arm.
	// The owner's order is exactly this precedence. Only then the box itself.
	if got := s.routeAirPick(r, u, false); got != nil {
		return got
	}
	return s.routeAirPick(r, u, true)
}

// routeAirPick is one pass of the aircraft's load search: inBox selects the
// pieces inside the load rectangle, and its complement the ones just outside it
// that are still within the carrier's own reach and still on the load side.
func (s *Session) routeAirPick(r *orders.TransportRoute, u *units.Unit, inBox bool) *units.Unit {
	var best *units.Unit
	var bestDist int64
	reach := int64(routeFetchRange(u) + routeGatherSlack)
	s.Units.ForEachPlayerSliceLive(int(r.Owner), func(c *units.Unit) {
		if c == nil || c == u || c.Dying || c.Owner != r.Owner {
			return
		}
		if c.Attachment.Carrier != 0 {
			return
		}
		// A transport is not cargo -- the same veto the load scan makes, for the
		// same reason: the hold serves the pieces the route was drawn for.
		if c.Def != nil && c.Def.CanLoad {
			return
		}
		if r.Load.Contains(c.X, c.Z) != inBox {
			return
		}
		if r.Drop.Near(c.X, c.Z, routeGatherSlack) {
			return
		}
		dx := int64(c.X) - int64(u.X)
		dz := int64(c.Z) - int64(u.Z)
		// Outside the box the arm decides, in both axes, exactly as the hull's
		// own load search does: a piece out of arm's length is not lifted however
		// idle it stands, it is walked in instead [routeAirJob].
		if !inBox {
			if dx < 0 {
				dx = -dx
			}
			if dz < 0 {
				dz = -dz
			}
			if dx > reach || dz > reach {
				return
			}
			// The rim, not the whole gather reach: a piece one ring outside the
			// box is beside the lamp and is lifted first, but a piece two dozen
			// cells out is one the gather walks in, not one the aircraft flies
			// to. Reaching that far let a fuselage pick up whatever idled near
			// the far end of the route and never touch the box it was drawn for.
			if !r.Load.Near(c.X, c.Z, routeGatherSlack) {
				return
			}
			if !routeIsCargoHere(r, c.X, c.Z) {
				return
			}
			dx = int64(c.X) - int64(u.X)
			dz = int64(c.Z) - int64(u.Z)
		}
		// The same gates the load executor applies, asked before the aircraft
		// flies: cantbetransported, canload, the deck's count limit and the size
		// byte. The
		// hull's own scan has always asked them; the air pass did not, and a piece
		// the executor would refuse was flown to and then declined on every tick.
		if !orders.TransportCandidateFits(s.Units, u, c) {
			return
		}
		if !s.routeCargoIdle(c, r, u) {
			return
		}
		d2 := dx*dx + dz*dz
		if best == nil || routePickBetter(c, best, d2, bestDist) {
			best, bestDist = c, d2
		}
	})
	return best
}

// routeAirLift takes one named piece while the aircraft is over it. The lift is
// vertical: the caller has already refused every piece the aircraft is not above,
// so this is the commit itself, not a search.
func (s *Session) routeAirLift(u *units.Unit, r *orders.TransportRoute, c *units.Unit, tick uint32) bool {
	if u == nil || c == nil || r == nil || !routeHoldOpen(u) {
		return false
	}
	s.claimRouteCargo(c.Handle, r.ID)
	liftX, liftY, liftZ := c.X, c.Y, c.Z
	commit := sessionTransportCommit{s: s}
	if !commit.AttachCargo(u.Handle, c.Handle) {
		s.releaseRouteCargo(c.Handle)
		return false
	}
	s.routeTransportBurst(tick, routeTransportLoadBurstArt, liftX, liftY, liftZ)
	s.routeHoldClock(u, tick)
	s.noteRouteState(r.ID, frame.TransportRouteLoading)
	return true
}

// routeAirJob is one step of a flying carrier: the load lamp, then the piece,
// then the drop lamp. Neither end is skipped -- a lift happens under the arm and
// nowhere else, and a release happens over the aircraft's own drop stop and
// nowhere else. On the fast leg the hold takes everything the arm covers in one
// pass, so the cycle is lamp, the whole row, drop; retail keeps its one piece a
// trip. This is the one path every route uses; only the lamps themselves differ
// between a battle and a preview.
func (s *Session) routeAirJob(u *units.Unit, r *orders.TransportRoute, tick uint32, slot routeSlot) bool {
	if u == nil || u.Def == nil || r == nil {
		return false
	}
	if len(u.Attachment.Cargo) > 0 {
		if !s.routeAtDrop(u, r) {
			s.routeHullTo(r, u, r.Drop, tick, slot)
			return false
		}
		if s.routeDropBatch(u, r, tick) {
			// Delivered: the next trip starts at the load lamp again.
			delete(s.routeAirRun, u.Handle)
			return true
		}
		s.noteRouteState(r.ID, frame.TransportRouteNoDrop)
		return false
	}
	// Empty and not on a run, so back to the load lamp first. Starting a pass
	// from wherever the aircraft was left is a lane with no load end. Once it has
	// set off from the lamp the run is the aircraft's own: it flies to the piece,
	// and only the piece it is over leaves the ground.
	if !s.routeAirRun[u.Handle] {
		if !s.routeOnAirMark(u, r, r.Load) {
			s.routeHullTo(r, u, r.Load, tick, slot)
			return false
		}
		if s.routeAirRun == nil {
			s.routeAirRun = make(map[pool.Handle]bool, 4)
		}
		s.routeAirRun[u.Handle] = true
	}
	// Fast leg: everything the arm covers goes aboard in this one pass, not one
	// piece a trip. The loop asks the aircraft's own pick again after each lift,
	// so a row of pieces standing at the lamp all leave the ground on the tick
	// the hull arrives and the whole lift plays as one animation (the demo is
	// sampled from the hold's count). The declared deck is what ends the sweep.
	//
	// It deliberately does not go through the ground leg's batch loader: that
	// one marks a candidate refused when its attach fails, and a refusal recorded
	// on this path took every piece of the route out of the scan, which is what
	// an aircraft that stopped loading altogether looked like.
	lifted := 0
	var c *units.Unit
	for routeHoldOpen(u) {
		c = s.routeAirCargo(r, u)
		if c == nil {
			break
		}
		dx := int64(c.X) - int64(u.X)
		dz := int64(c.Z) - int64(u.Z)
		over := int64(routeOverheadWorld)
		if dx*dx+dz*dz > over*over {
			// Out of the hover footprint: fly to it and lift on arrival, which is
			// the same cycle one piece at a time.
			break
		}
		if !s.routeAirLift(u, r, c, tick) {
			// The attach was refused; the piece keeps its place and the hull is
			// done for this tick rather than spinning on it.
			c = nil
			break
		}
		lifted++
	}
	if lifted > 0 {
		return true
	}
	if c == nil {
		// Nothing to lift and nothing beside the arm: wave the idle pieces in,
		// the same call a hull makes from its berth. The mark is near the
		// aircraft, not on it -- a piece walked onto the spot an aircraft holds
		// has nothing under it to be lifted from.
		s.routeGather(u, r, tick)
		s.noteRouteState(r.ID, frame.TransportRouteNoCargo)
		return false
	}
	dx := int64(c.X) - int64(u.X)
	dz := int64(c.Z) - int64(u.Z)
	over := int64(routeOverheadWorld)
	if dx*dx+dz*dz > over*over {
		s.noteRouteState(r.ID, frame.TransportRouteLoading)
		return s.routeMoveTo(u, c.X, c.Z, u.Y, tick)
	}
	return s.routeAirLift(u, r, c, tick)
}
