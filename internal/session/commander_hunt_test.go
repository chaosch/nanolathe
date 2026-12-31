package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// commanderHuntSession is the two-seat fixture with a marching armed unit for
// seat 0 and one CORE commander for seat 1 standing in the marcher's sight.
func commanderHuntSession(t *testing.T) (*Session, *units.Unit, *units.Unit) {
	t.Helper()
	return commanderHuntSessionAt(t, 6, 128)
}

// commanderHuntSessionAt places the CORE commander at commanderCell cells east
// of the marcher, and adds a far-seeing friendly spotter beside it so the owner
// can see it even when the marching unit cannot.
func commanderHuntSessionAt(t *testing.T, commanderCell, marcherSight int32) (*Session, *units.Unit, *units.Unit) {
	t.Helper()
	s := captureSeamSession(t)
	marcher := &content.UnitDef{
		UnitName: "huntmarcher", ObjectName: "huntmarcher", MaxDamage: 100, Limit: -1,
		SightDistance: marcherSight, MovementClass: "testmove",
		FootprintX: 1, FootprintZ: 1, BMCode: 1, CanMove: true, CanAttack: true,
		MaxVelocity: 1 << 16, TurnRate: 100, Acceleration: 1 << 10, BrakeRate: 1 << 10,
	}
	marcher.CanonicalKey = content.CanonicalKey("huntmarcher")
	s.Catalog.Units[marcher.CanonicalKey] = marcher
	installFixtureCOB(s.Catalog)
	// Seat 1 is the CORE side, whose commander name is corcom [08 R-SKIR-01 §3].
	s.Econ.Players[1].Side = 1
	// The local seat is the one the hunt answers to; every player is a human in
	// the shared seam fixture, so name seat 0 as this machine's.
	for i := range s.Econ.Players {
		s.Econ.Players[i].ControllerState = 0
	}
	s.Econ.Players[0].ControllerState = 1

	hm, err := s.Units.Create(marcher, 0, 3<<20, 0, 3<<20)
	if err != nil {
		t.Fatalf("create marcher: %v", err)
	}
	m := s.Units.Unit(hm)
	m.Flags |= units.ArmedStatus
	orderID := orders.Lookup("Move_Ground")
	if orderID == 0 {
		t.Fatal("no Move_Ground descriptor")
	}
	s.bindOrderQueue(m)
	q := orders.QueueForUnit(m)
	// The march is a drag's own point, which is what the hunt answers: the
	// command path records it when AssignedPosition is set (commands.go), and
	// a hand-issued move is never recorded.
	q.Push(orderID, orders.NewNodeForOrder(orderID, 0, 9<<20, 0, 9<<20, 1, m.Handle, false))
	s.formationMarches = map[pool.Handle]uint32{m.Handle: q.Head().CreationTick}
	spotter := *marcher
	spotter.UnitName, spotter.ObjectName = "huntspotter", "huntspotter"
	spotter.SightDistance = 128
	spotter.CanonicalKey = content.CanonicalKey("huntspotter")
	s.Catalog.Units[spotter.CanonicalKey] = &spotter
	installFixtureCOB(s.Catalog)
	hs, err := s.Units.Create(&spotter, 0, numeric.Fixed(commanderCell)<<20, 0, 4<<20)
	if err != nil {
		t.Fatalf("create spotter: %v", err)
	}
	hc, err := s.Units.Create(s.Catalog.Units["corcom"], 1, numeric.Fixed(commanderCell)<<20, 0, 3<<20)
	if err != nil {
		t.Fatalf("create commander: %v", err)
	}
	c := s.Units.Unit(hc)
	publishOne(s, m)
	publishOne(s, s.Units.Unit(hs))
	publishOne(s, c)
	return s, m, c
}

// The Modern commander rule: a unit the local player is marching takes the
// commander it can see at the head of its queue, ahead of the formation move
// (DESIGN_WEAPONS_PROJECTILES "Modern focus fire and the commander rule").
func TestCommanderHuntPutsTheVisibleCommanderAheadOfTheMarch(t *testing.T) {
	s, marcher, commander := commanderHuntSession(t)
	s.Rules = RuleSet{Base: gameplay.Modern}
	if !s.IsUnitVisible(0, commander) {
		t.Fatal("fixture does not see the commander")
	}
	s.stepCommanderHunt(1)
	q := orders.QueueOfUnit(marcher)
	head := q.Head()
	if head == nil || head.Target != commander.Handle {
		t.Fatalf("head is not the commander attack: %+v", head)
	}
	if got := orders.QueueOfUnit(marcher).LenPrimary(); got != 2 {
		t.Fatalf("primary orders %d, want the attack ahead of the march", got)
	}
	// The march is still behind the attack, so the formation resumes when the
	// commander is gone.
	if tail := q.PrimaryAt(1); tail.ID != orders.Lookup("Move_Ground") {
		t.Fatalf("march was dropped: %+v", tail)
	}
	// A second tick does not stack another attack on the same head.
	s.stepCommanderHunt(2)
	if got := q.LenPrimary(); got != 2 {
		t.Fatalf("repeat tick stacked orders: %d", got)
	}
}

// A command the player gives by hand ends the hunt: the automatic attack is a
// leading auto op, so the order drops it, and the new move is not a drag point,
// so the next tick does not take the unit again.
func TestCommanderHuntYieldsToAHandIssuedOrder(t *testing.T) {
	s, marcher, commander := commanderHuntSession(t)
	s.Rules = RuleSet{Base: gameplay.Modern}
	s.stepCommanderHunt(1)
	q := orders.QueueOfUnit(marcher)
	if head := q.Head(); head == nil || head.Target != commander.Handle {
		t.Fatalf("no hunt to interrupt: %+v", head)
	}
	// What the non-queued order path does before it pushes: purge what does not
	// survive, then drop the leading auto op the hunt installed.
	q.PurgeUnprotected()
	q.DropLeadingAutoOps()
	orderID := orders.Lookup("Move_Ground")
	q.Push(orderID, orders.NewNodeForOrder(orderID, 0, 12<<20, 0, 2<<20, 2, marcher.Handle, false))
	if head := q.Head(); head.Target != 0 || head.CreationTick != 2 {
		t.Fatalf("hand order did not take the head: %+v", head)
	}
	s.stepCommanderHunt(3)
	if head := orders.QueueOfUnit(marcher).Head(); head.Target != 0 || head.CreationTick != 2 {
		t.Fatalf("hunt re-took a hand-issued move: %+v", head)
	}
}

// A commander the owner can see but the marching unit cannot (a spotter's eyes,
// or radar) does not turn the formation off the line the player drew.
func TestCommanderHuntIgnoresACommanderOutOfTheUnitsOwnSight(t *testing.T) {
	s, marcher, commander := commanderHuntSessionAt(t, 6, 2)
	s.Rules = RuleSet{Base: gameplay.Modern}
	if !s.IsUnitVisible(0, commander) {
		t.Fatal("fixture does not put the commander on the owner's picture")
	}
	s.stepCommanderHunt(1)
	if head := orders.QueueOfUnit(marcher).Head(); head.ID != orders.Lookup("Move_Ground") {
		t.Fatalf("a commander out of the unit's own sight was hunted: %+v", head)
	}
}

// An invisible commander is not hunted, and a session outside Modern runs no
// hunt at all.
func TestCommanderHuntNeedsSightAndModern(t *testing.T) {
	s, marcher, commander := commanderHuntSession(t)
	s.Rules = RuleSet{Base: gameplay.Modern}
	s.Vis = nil
	publishOne(s, marcher)
	if s.IsUnitVisible(0, commander) {
		t.Fatal("fixture without a visibility service still sees the commander")
	}
	s.stepCommanderHunt(1)
	if head := orders.QueueOfUnit(marcher).Head(); head.ID != orders.Lookup("Move_Ground") {
		t.Fatalf("unseen commander was hunted: %+v", head)
	}
	s, marcher, _ = commanderHuntSession(t)
	s.Rules = RuleSet{Base: gameplay.Strict31}
	s.stepCommanderHunt(1)
	if head := orders.QueueOfUnit(marcher).Head(); head.ID != orders.Lookup("Move_Ground") {
		t.Fatalf("Strict ran the Modern hunt: %+v", head)
	}
}

// Membership in the drawn command is the move record itself: an automatic
// attack the unit takes up on the way sits ahead of it and leaves the unit on
// the line, while the order that removes the drawn move takes the unit out.
func TestFormationMarchMembershipFollowsTheDrawnMove(t *testing.T) {
	s, marcher, commander := commanderHuntSession(t)
	s.Rules = RuleSet{Base: gameplay.Modern}
	if !s.FormationMarchActive(marcher.Handle) {
		t.Fatal("the drawn march is not a member of its own line")
	}
	s.stepCommanderHunt(1)
	q := orders.QueueOfUnit(marcher)
	if head := q.Head(); head == nil || head.Target != commander.Handle {
		t.Fatalf("no engagement to sit ahead of the march: %+v", head)
	}
	if !s.FormationMarchActive(marcher.Handle) {
		t.Fatal("an engagement taken up on the way dropped the unit from the line")
	}
	// A hand stop purges the drawn move: the unit leaves the line, and the last
	// one leaving is what takes the shape off the map (battle_command_drag.go).
	q.PurgeUnprotected()
	stop := orders.Lookup("Stop")
	q.Push(stop, orders.NewNodeForOrder(stop, 0, 0, 0, 0, 2, marcher.Handle, false))
	if s.FormationMarchActive(marcher.Handle) {
		t.Fatal("a hand stop kept the unit on the drawn line")
	}
	// A dead unit is not a member either, even while its record is still there.
	s, marcher, _ = commanderHuntSession(t)
	s.Rules = RuleSet{Base: gameplay.Modern}
	marcher.Alive = false
	if s.FormationMarchActive(marcher.Handle) {
		t.Fatal("a dead unit stayed on the drawn line")
	}
}
