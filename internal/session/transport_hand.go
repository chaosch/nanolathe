package session

import (
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// The hand-drawn box: a player arms Load or Unload, drags a rectangle over the
// map, and the carriers that were selected work that rectangle once. This is
// the Fast branch's manual counterpart to a route -- it has no berths, no
// lamps and no shuttle; it travels to the box, lifts or sets down what it finds
// there, and is done.
//
// Three shapes are deliberate:
//
//   - The box is the destination, not the press. A carrier ordered onto a box
//     walks or flies to the box's centre first and only then works it, so a
//     rectangle drawn across the map does not lift what happens to sit under
//     the hull at the moment of the release.
//   - A carrier already inside the box works it where it stands; one outside
//     moves to the centre. Both are the same rule read on the same tick.
//   - A set-down is the whole hold, in one pass, onto whatever cell inside the
//     rectangle the terrain accepts. Another piece standing there is not a
//     refusal: the box the player drew is delivery space, and the pieces walked
//     out of it in the tick they land so the box does not fill with its own
//     deliveries.
//
// The record is simulation state for the ticks it lives and nothing else: it is
// never saved. The command that created it is in the recording, so a replay
// builds the same record on the same tick; a battle restored mid-travel simply
// has no job left to finish, which is the same thing a dropped order does.

const (
	handPhaseTravel uint8 = iota + 1
	handPhaseWork
	// handPhaseReposition is a lift pass's next stand. The first stand reaches
	// the box's rim (a hull) or its centre (an aircraft); the pieces still inside
	// were out of reach from there, so the carrier moves to another point the
	// rectangle holds and works it again. A set-down never repositions: the whole
	// hold goes down in one pass.
	handPhaseReposition
)

// handTravelTimeout bounds one walk -- the walk to the box and each walk between
// lift passes. A carrier that cannot reach a stand -- blocked terrain, a hull the
// player drove off, an aircraft out of fuel -- must not hold the job open.
const handTravelTimeout uint32 = 30 * 20

// handJobTimeout bounds the whole job, every walk and every pass together. A
// rectangle whose remaining pieces are unreachable from every stand inside it
// fills nothing more, so the cap only ends a job that is already stuck.
const handJobTimeout uint32 = 30 * 60

// handLoadRounds bounds the lift passes one drawn box buys. A rectangle a
// carrier can work from one stand needs one pass; the cap stops a box holding
// freight no stand reaches from buying passes forever.
const handLoadRounds = 6

// handTransportJob is one drawn rectangle and the carriers working it.
type handTransportJob struct {
	Owner    uint8
	Load     bool
	Box      orders.RouteRect
	Carriers []pool.Handle
	Started  uint32
	// LegStarted is when the current walk began, so handTravelTimeout measures
	// one walk rather than the whole job.
	LegStarted uint32
	Phase      uint8
	// Rounds counts the lift passes already worked.
	Rounds int
	// HasTarget says the walk is heading for a pass stand rather than for the
	// stand the leg's own rule picks.
	HasTarget bool
	TargetX   numeric.Fixed
	TargetZ   numeric.Fixed
}

// StartHandTransport creates the job one drawn box asks for: one carrier, one
// rectangle, one pass. The carrier is refused when it is not the issuer's, is
// dying, cannot load at all, or no longer holds the allocation serial the client
// last saw -- the same identity check a route assignment makes.
func (s *Session) StartHandTransport(owner uint8, carrier orders.RouteMember, box orders.RouteRect, load bool, tick uint32) bool {
	if s == nil || s.Units == nil || box.Empty() || carrier.Handle == 0 {
		return false
	}
	u := s.Units.Unit(carrier.Handle)
	if u == nil || u.Dying || u.Def == nil || !u.Def.CarriesFreight() || u.Owner != owner {
		return false
	}
	if carrier.AllocSeq != 0 && u.AllocationSerial != carrier.AllocSeq {
		return false
	}
	s.handTransports = append(s.handTransports, &handTransportJob{
		Owner:    owner,
		Load:     load,
		Box:      box,
		Carriers: []pool.Handle{carrier.Handle},
		Started:    tick,
		LegStarted: tick,
		Phase:      handPhaseTravel,
	})
	return true
}

// HandTransportCount reports how many drawn boxes are still being worked. It is
// for hosts that want to show the work in progress; nothing in the loop reads
// it.
func (s *Session) HandTransportCount() int {
	if s == nil {
		return 0
	}
	return len(s.handTransports)
}

// advanceHandTransport walks every job one tick: travel to the box, lift what
// stands there, and -- when deck is left and the rectangle still holds freight
// the last stand could not reach -- walk to another stand inside it and lift
// again. A set-down is one pass and ends the job.
func (s *Session) advanceHandTransport(tick uint32) {
	if s == nil || len(s.handTransports) == 0 || s.Units == nil {
		return
	}
	live := s.handTransports[:0]
	for _, job := range s.handTransports {
		if tick-job.Started >= handJobTimeout {
			continue
		}
		if job.Phase == handPhaseTravel || job.Phase == handPhaseReposition {
			if !s.handTravel(job, tick) {
				live = append(live, job)
				continue
			}
		}
		if job.Phase != handPhaseWork {
			live = append(live, job)
			continue
		}
		if !job.Load {
			s.handDropBox(job, tick)
			continue
		}
		s.handLoadBox(job, tick)
		if !s.handLoadMore(job) {
			continue
		}
		job.Rounds++
		if job.Rounds >= handLoadRounds {
			continue
		}
		s.handNextRoundTarget(job, tick)
		job.Phase = handPhaseReposition
		live = append(live, job)
	}
	for i := len(live); i < len(s.handTransports); i++ {
		s.handTransports[i] = nil
	}
	s.handTransports = live
}

// handTravel reports whether every carrier stands where it works the box.
//
// Where that is depends on the hull, on the leg, and on the pass. A flying
// carrier works the middle of the rectangle on the first pass: its altitude is
// its own, and the whole rectangle is under its arms from there. A ground hull
// drives up to the near edge for a lift, so the freight it takes is the ring
// around its stand, and to the near edge for a set-down, so the pieces it puts
// down stand in a row along that edge rather than under the hull. A later lift
// pass replaces the stand with the pass's own target, which is another point the
// rectangle holds.
func (s *Session) handTravel(job *handTransportJob, tick uint32) bool {
	cx, cz := handBoxCentre(job.Box)
	if job.HasTarget {
		cx, cz = job.TargetX, job.TargetZ
	}
	arrived := true
	for _, h := range job.Carriers {
		u := s.Units.Unit(h)
		if u == nil || u.Dying || u.Def == nil {
			continue
		}
		if u.Def.CanFly {
			if handNear(u.X, u.Z, cx, cz) {
				continue
			}
			arrived = false
			// An aircraft keeps the altitude it already holds: the box's ground
			// height would pull it down onto whatever it is flying over.
			s.routeMoveTo(u, cx, cz, u.Y, tick)
			continue
		}
		var gx, gz numeric.Fixed
		switch {
		case job.HasTarget:
			gx, gz = cx, cz
		case job.Load:
			gx, gz = handApproach(job.Box, u.X, u.Z)
		default:
			gx, gz = handNearestEdge(job.Box, u.X, u.Z)
		}
		if handNear(u.X, u.Z, gx, gz) {
			continue
		}
		arrived = false
		s.routeMoveTo(u, gx, gz, s.routeGroundY(gx, gz), tick)
	}
	if arrived {
		job.Phase = handPhaseWork
		job.HasTarget = false
		return true
	}
	if tick-job.LegStarted >= handTravelTimeout {
		// The walk ran out: work the box from where the hulls stand rather than
		// leave the job open for the rest of the battle.
		job.Phase = handPhaseWork
		job.HasTarget = false
		return true
	}
	return false
}

// handNear reports a hull standing on its mark. The threshold is about a hull's
// own width: a carrier that has driven up to the edge has arrived even though
// its centre stops short of the point the move was given.
func handNear(x, z, mx, mz numeric.Fixed) bool {
	const reach = int64(24) << 16
	dx := int64(x) - int64(mx)
	dz := int64(z) - int64(mz)
	return dx*dx+dz*dz <= reach*reach
}

// handClampInside answers the point a hull drives to for a load: its own
// position pulled inside the rectangle, so a hull outside drives in and a hull
// already inside is left where it stands.
func handClampInside(box orders.RouteRect, x, z numeric.Fixed) (numeric.Fixed, numeric.Fixed) {
	// The far edge is exclusive, so the last point inside the rectangle is one
	// cell short of it. Clamping onto the edge itself put a piece a fraction
	// outside the box the player drew.
	cell := world.CellSize()
	minX, minZ := box.X, box.Z
	maxX, maxZ := box.X+box.W-cell, box.Z+box.H-cell
	if maxX < minX {
		maxX = minX
	}
	if maxZ < minZ {
		maxZ = minZ
	}
	if x < minX {
		x = minX
	}
	if x > maxX {
		x = maxX
	}
	if z < minZ {
		z = minZ
	}
	if z > maxZ {
		z = maxZ
	}
	return x, z
}

// handApproach answers the stand a ground hull takes for a lift: the nearest
// point of the rectangle's edge when it stands outside, and its own position when
// it already stands inside -- a hull the player dropped in the box does not drive
// out to the rim to come back in.
func handApproach(box orders.RouteRect, x, z numeric.Fixed) (numeric.Fixed, numeric.Fixed) {
	if box.Contains(x, z) {
		return x, z
	}
	return handNearestEdge(box, x, z)
}

// handNearestEdge answers the point on the rectangle's edge nearest this hull:
// the stand a ground hull takes for a set-down. A hull already on the edge keeps
// the point it stands on.
func handNearestEdge(box orders.RouteRect, x, z numeric.Fixed) (numeric.Fixed, numeric.Fixed) {
	minX, minZ := box.X, box.Z
	maxX, maxZ := box.X+box.W, box.Z+box.H
	if maxX < minX {
		maxX = minX
	}
	if maxZ < minZ {
		maxZ = minZ
	}
	inX, inZ := x, z
	if inX < minX {
		inX = minX
	}
	if inX > maxX {
		inX = maxX
	}
	if inZ < minZ {
		inZ = minZ
	}
	if inZ > maxZ {
		inZ = maxZ
	}
	best := int64(0)
	var bx, bz numeric.Fixed
	found := false
	consider := func(px, pz numeric.Fixed) {
		dx := int64(x) - int64(px)
		dz := int64(z) - int64(pz)
		d := dx*dx + dz*dz
		if !found || d < best {
			best, bx, bz, found = d, px, pz, true
		}
	}
	consider(inX, minZ)
	consider(inX, maxZ)
	consider(minX, inZ)
	consider(maxX, inZ)
	return bx, bz
}

// handBoxCentre is the point a carrier travels to. The rectangle is inclusive
// at the vertex and exclusive at the far edge, so the centre is inside it by
// construction.
func handBoxCentre(box orders.RouteRect) (numeric.Fixed, numeric.Fixed) {
	return box.X + box.W/2, box.Z + box.H/2
}

// handLoadBox lifts what the rectangle holds, in one pass per carrier. The
// deck rule is the one the Fast branch already applies: routeHoldOpen is the
// hold's own ceiling and the commit answers every per-piece gate (reach, the
// script's deck, the waterline).
func (s *Session) handLoadBox(job *handTransportJob, tick uint32) {
	commit := sessionTransportCommit{s: s}
	for _, h := range job.Carriers {
		u := s.Units.Unit(h)
		if u == nil || u.Dying || u.Def == nil || !u.Def.CarriesFreight() {
			continue
		}
		lifted := 0
		for handHoldOpen(u) {
			c := s.handLoadCandidate(job, u)
			if c == nil {
				break
			}
			x, y, z := c.X, c.Y, c.Z
			if !commit.AttachCargo(u.Handle, c.Handle) {
				break
			}
			s.routeTransportBurst(tick, routeTransportLoadBurstArt, x, y, z)
			lifted++
		}
		if lifted > 0 {
			// One visit, one swing: the drive throttles itself on the hull.
			s.playCarrierDemo(u, true, tick)
		}
	}
}

// handHoldOpen is the drawn box's own deck rule: the piece count the hull
// declares is the ceiling, and a hull that declares none carries one piece. The
// carrier question is wider than the retail one because a MOD hull declares its
// deck and comments canload out. Nothing here reads the airframe: a carrier that
// flies takes as many pieces as its deck holds, which is what a hand box means by
// "lift everything you can reach".
func handHoldOpen(u *units.Unit) bool {
	if u == nil || u.Def == nil || !u.Def.CarriesFreight() {
		return false
	}
	deck := u.Def.TransportCountLimit()
	if deck <= 0 {
		return len(u.Attachment.Cargo) == 0
	}
	return len(u.Attachment.Cargo) < deck
}

// handLoadMore reports whether another lift pass could take anything: some
// carrier still has deck, and some piece the rectangle holds is that carrier's
// to take. A box whose every piece is already aboard -- or whose remaining
// pieces no carrier of this job may lift -- ends the job after its pass.
func (s *Session) handLoadMore(job *handTransportJob) bool {
	for _, h := range job.Carriers {
		u := s.Units.Unit(h)
		if u == nil || u.Dying || u.Def == nil || !handHoldOpen(u) {
			continue
		}
		if s.handLoadCandidate(job, u) != nil {
			return true
		}
	}
	return false
}

// handNextRoundTarget picks the stand the next lift pass works from. An aircraft
// takes the next lattice point of the rectangle -- the pieces it missed are the
// ones its arms could not reach from the centre. A hull drives at the nearest
// piece still in the box, so its second pass is made from beside the freight
// rather than from the rim.
func (s *Session) handNextRoundTarget(job *handTransportJob, tick uint32) {
	job.LegStarted = tick
	job.HasTarget = false
	flying := false
	for _, h := range job.Carriers {
		if u := s.Units.Unit(h); u != nil && u.Def != nil && u.Def.CanFly {
			flying = true
		}
	}
	if flying {
		job.TargetX, job.TargetZ = handLatticePoint(job.Box, job.Rounds)
		job.HasTarget = true
		return
	}
	for _, h := range job.Carriers {
		u := s.Units.Unit(h)
		if u == nil || u.Dying || u.Def == nil {
			continue
		}
		if c := s.handLoadCandidate(job, u); c != nil {
			job.TargetX, job.TargetZ = handClampInside(job.Box, c.X, c.Z)
			job.HasTarget = true
			return
		}
	}
}

// handLatticePoint is the nth stand inside a rectangle: the edge midpoints first,
// then the corners, of a three-by-three lattice. Index zero is the centre, which
// is where the first pass already worked.
func handLatticePoint(box orders.RouteRect, i int) (numeric.Fixed, numeric.Fixed) {
	steps := [...][2]int{{1, 0}, {0, 1}, {2, 1}, {1, 2}, {0, 0}, {2, 0}, {0, 2}, {2, 2}}
	p := steps[i%len(steps)]
	x := box.X + numeric.Fixed(int64(p[0])*int64(box.W)/2)
	z := box.Z + numeric.Fixed(int64(p[1])*int64(box.H)/2)
	// The far edge is exclusive, so a lattice corner sits one cell outside it.
	// Pull such a corner back onto the last cell the rectangle holds.
	x, z = handClampInside(box, x, z)
	cell := world.CellSize()
	if x >= box.X+box.W {
		x = box.X + box.W - cell
	}
	if z >= box.Z+box.H {
		z = box.Z + box.H - cell
	}
	return x, z
}

// handReach is how far a carrier's arms cover, in world units: twice the size it
// declares for the freight it takes, and never less than four cells, so a hull
// that declares nothing still works the ring around its stand. A piece further
// out is one a later pass walks to.
func handReach(u *units.Unit) numeric.Fixed {
	span := int64(u.Def.TransportSize)
	if span < 4 {
		span = 4
	}
	if int64(u.Def.FootprintX) > span {
		span = int64(u.Def.FootprintX)
	}
	if int64(u.Def.FootprintZ) > span {
		span = int64(u.Def.FootprintZ)
	}
	// Cells, not world units: span is a footprint in cells and every distance it
	// is compared with is in world units, one cell being 1 << 20 of them. Handing
	// back the plain count made the arm a fraction of a pixel wide, and every
	// piece not standing under the hull was out of reach -- the hull that lifted
	// nothing at all.
	return numeric.Fixed(int64(span) * 2 * int64(world.CellSize()))
}

// handLoadCandidate is the nearest piece inside the box that this carrier may
// take from where it stands. A carrier is never its own freight, a transport is
// not lifted by another transport on this path -- the box belongs to the
// carriers working it -- and a piece outside the arms' reach is left for the next
// pass, which walks to it.
func (s *Session) handLoadCandidate(job *handTransportJob, carrier *units.Unit) *units.Unit {
	var best *units.Unit
	var bestDist int64
	reach := handReach(carrier)
	s.Units.ForEachPlayerSliceLive(int(job.Owner), func(c *units.Unit) {
		if c == nil || c.Dying || c.Def == nil || c.Handle == carrier.Handle {
			return
		}
		if c.Owner != job.Owner || c.Attachment.Carrier != 0 || c.Def.CarriesFreight() || !c.Def.CanMove {
			return
		}
		if !job.Box.Contains(c.X, c.Z) {
			return
		}
		dx := int64(c.X) - int64(carrier.X)
		dz := int64(c.Z) - int64(carrier.Z)
		d := dx*dx + dz*dz
		if d > int64(reach)*int64(reach) {
			return
		}
		if best == nil || d < bestDist {
			best, bestDist = c, d
		}
	})
	return best
}

// handDropBox sets the whole hold down in one pass. The terrain is the only
// answer that can refuse a cell: another piece standing there is not this hold's
// business. Nothing is driven away afterwards -- a set-down the player drew by
// hand is a delivery to that ground, and the box the player drew is where the
// pieces are meant to stand. Only a route clears its rectangle, because a route
// lands on the same cells again and again.
func (s *Session) handDropBox(job *handTransportJob, tick uint32) {
	commit := sessionTransportCommit{s: s}
	for _, h := range job.Carriers {
		u := s.Units.Unit(h)
		if u == nil || u.Dying || u.Def == nil || len(u.Attachment.Cargo) == 0 {
			continue
		}
		landed := 0
		// Each piece takes a cell of its own: the hold is spread over the ground
		// under the hull rather than stacked on one cell, which is what "set the
		// whole hold down" means to a player who drew a rectangle for it.
		taken := make(map[[2]numeric.Fixed]bool, len(u.Attachment.Cargo))
		for _, ch := range append([]pool.Handle(nil), u.Attachment.Cargo...) {
			c := s.Units.Unit(ch)
			if c == nil || c.Dying || c.Attachment.Carrier != u.Handle {
				continue
			}
			x, z, ok := s.handDropSpot(job.Box, u, c, taken)
			if !ok {
				continue
			}
			if !commit.DetachCargo(u.Handle, ch, x, z) {
				continue
			}
			landed++
			taken[[2]numeric.Fixed{x, z}] = true
			s.routeTransportBurst(tick, routeTransportDropBurstArt, x, c.Y, z)
		}
		if landed > 0 {
			s.playCarrierDemo(u, false, tick)
		}
	}
}

// handDropSpot answers one legal cell for one piece of freight. A flying
// carrier sets its hold down on the ground under the hull, ring by ring, so the
// pieces stand around it and none lands on a cell already taken by this pass; a
// hull that drives sets it down along the edge it stands on, so the pieces land
// in a row beside the hull rather than under it. Inside that shape the cell
// nearest the piece is taken, and the sea line refuses the cell a land piece
// cannot stand on.
func (s *Session) handDropSpot(box orders.RouteRect, carrier, cargo *units.Unit, taken map[[2]numeric.Fixed]bool) (numeric.Fixed, numeric.Fixed, bool) {
	cx, cz := handBoxCentre(box)
	var cand [][2]numeric.Fixed
	if carrier != nil && carrier.Def != nil && carrier.Def.CanFly {
		// The rings are walked outward from the hull, so the nearest cell under
		// it is preferred; the box clamps a ring cell, because the pieces were
		// asked for inside the rectangle.
		ring := [...][2]int64{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {-1, 1}, {1, -1}, {-1, -1}}
		cell := int64(world.CellSize())
		for _, r := range []int64{2, 4, 6} {
			for _, d := range ring {
				px := carrier.X + numeric.Fixed(r*d[0]*cell)
				pz := carrier.Z + numeric.Fixed(r*d[1]*cell)
				px, pz = handClampInside(box, px, pz)
				cand = append(cand, [2]numeric.Fixed{px, pz})
			}
		}
		cand = append(cand, [2]numeric.Fixed{carrier.X, carrier.Z})
	} else {
		// The ring sits one cell inside the rim: a hull drives up to the edge and
		// sets its hold down inside the rectangle the player drew, not on the
		// line the rectangle stops at.
		cell := world.CellSize()
		const samples = 5
		minX, minZ := box.X+cell, box.Z+cell
		maxX, maxZ := box.X+box.W-cell, box.Z+box.H-cell
		for i := 0; i < samples; i++ {
			fx := numeric.Fixed(int64(2*i+1) * int64(box.W) / int64(2*samples))
			fz := numeric.Fixed(int64(2*i+1) * int64(box.H) / int64(2*samples))
			cand = append(cand,
				[2]numeric.Fixed{minX + fx, minZ},
				[2]numeric.Fixed{minX + fx, maxZ},
				[2]numeric.Fixed{minX, minZ + fz},
				[2]numeric.Fixed{maxX, minZ + fz},
			)
		}
	}
	best := int64(0)
	var bx, bz numeric.Fixed
	found := false
	for _, p := range cand {
		if taken[p] {
			continue
		}
		// A land piece needs dry ground; a hull that swims, hovers or flies does
		// not, and routeDry is the same sea line the Fast branch uses.
		if cargo.Def != nil && !cargo.Def.CanFly && !cargo.Def.CanHover && !cargo.Def.Amphibious {
			if !s.routeDry(p[0], p[1]) {
				continue
			}
		}
		dx := int64(p[0]) - int64(cargo.X)
		dz := int64(p[1]) - int64(cargo.Z)
		d := dx*dx + dz*dz
		if !found || d < best {
			best, bx, bz, found = d, p[0], p[1], true
		}
	}
	if !found {
		return cx, cz, true
	}
	return bx, bz, true
}
