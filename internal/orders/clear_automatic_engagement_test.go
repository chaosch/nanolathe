package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// A hand order ends the fight the unit took up by itself, and keeps the record
// the player wrote: the tagged producer record goes, the hand order stays.
func TestClearAutomaticEngagementDropsTheProducersRecord(t *testing.T) {
	q, u, factory, _, _, _ := automaticTargetFixture(true)
	u.Flags = u.Flags&^(uint32(3)<<units.StandingMoveShift) | 1<<units.StandingMoveShift
	move := q.PushHead(Lookup("Move_Ground"), Node{Owner: u.Handle, GoalX: u.X, GoalY: u.Y, GoalZ: u.Z, GoalSupplied: true})
	if !autoEngage(u, factory, false) {
		t.Fatal("automatic producer refused")
	}
	if !q.Head().automaticAttack {
		t.Fatalf("engagement is not ahead of the hand order: %+v", q.Head())
	}
	ClearAutomaticEngagement(u)
	for _, n := range q.Primary() {
		if n != nil && n.automaticAttack {
			t.Fatal("automatic engagement survived the hand order")
		}
	}
	found := false
	for _, n := range q.Primary() {
		found = found || n == move
	}
	if !found {
		t.Fatal("hand order removed with the engagement")
	}
	if want := q.Head(); want == nil || want.ID != Lookup("Move_Ground") {
		t.Fatalf("head is not the hand order: %+v", want)
	}
}

// The clearing is safe on a unit with no queue, an idle queue, or a queue that
// never took part in a fight.
func TestClearAutomaticEngagementToleratesQuietQueues(t *testing.T) {
	ClearAutomaticEngagement(nil)
	q, u, _, _, _, _ := automaticTargetFixture(true)
	if len(q.Primary()) != 0 {
		t.Fatalf("fixture is not idle: %d records", len(q.Primary()))
	}
	ClearAutomaticEngagement(u)
	if len(q.Primary()) != 0 {
		t.Fatalf("idle queue gained records: %d", len(q.Primary()))
	}
}
