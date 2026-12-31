package session

import (
	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// stepCommanderHunt is the Modern rule that a commander in sight is surrounded
// and fired on by the units the local player is marching
// (DESIGN_WEAPONS_PROJECTILES "Modern focus fire and the commander rule"): a
// unit whose queue leans on a ground move takes an attack on the commander at
// the head of that queue, so it breaks formation and closes while the move
// stays behind it and resumes when the commander dies. The standoff ring of
// Attack_Chase is the surrounding — this seam adds no formation of its own, and
// only the marching units of the local player answer: an AI army keeps its own
// brain.
//
// It runs with the other order producers, before the phase-5 pump, so an attack
// issued on this tick is advanced by this tick's pump.
func (s *Session) stepCommanderHunt(tick uint32) {
	if s == nil || s.Units == nil || s.Econ == nil || s.Catalog == nil {
		return
	}
	if s.Rules.Base != gameplay.Modern {
		return
	}
	local, ok := s.triggerLocalPlayer()
	if !ok {
		return
	}
	var marchers, commanders []*units.Unit
	s.Units.EachLive(func(u *units.Unit) {
		if u == nil || !u.Alive || u.Def == nil {
			return
		}
		// 1 cell == 1 << 20 world units; the comparison below is world space.
		if int(u.Owner) == local {
			if s.commanderHuntMarcher(u) {
				marchers = append(marchers, u)
			}
			return
		}
		if !s.commanderHuntHostile(local, u) || !s.isCommanderForOwner(u) {
			return
		}
		if s.IsUnitVisible(local, u) {
			commanders = append(commanders, u)
		}
	})
	if len(marchers) == 0 || len(commanders) == 0 {
		return
	}
	for _, u := range marchers {
		target := commanderHuntTarget(u, commanders)
		if target == nil {
			continue
		}
		// The bind comes first: code 3's resolution reads the map through the
		// unit's queue binding (water class, sea level), so an unbound actor
		// resolves nothing at all.
		s.bindOrderQueue(u)
		id := orders.Resolve(3, u, target, nil)
		if id == 0 {
			// No record for this actor: an unarmed or non-attacking unit
			// stays on its formation move [04 R-ORD-02 §1].
			continue
		}
		q := orders.QueueForUnit(u)
		if q == nil {
			continue
		}
		if head := q.Head(); head != nil && head.ID == id && head.Target == target.Handle {
			continue
		}
		n := orders.NewNodeForOrder(id, target.Handle, 0, 0, 0, tick, u.Handle, false)
		// The attack is an automatic op, not the player's own order: any
		// primary order the player issues drops it on the way in
		// (Queue.DropLeadingAutoOps), so a right click, a Stop or an attack of
		// their own takes the unit back the moment they give it [05 "Queue
		// insertion"].
		n.Flags |= orders.FlagAutoOp
		// The attack goes in front of the formation move rather than
		// replacing it: the move is what the player drew, and it resumes on
		// its own once the commander is gone.
		q.PushHead(id, n)
	}
}

// commanderHuntMarcher reports whether the unit is one the local player put on
// a ground move by drawing it: the queue's head is Move_Ground and it is the
// very record a drag handed out (formationMarches). An order the player gives
// by hand is a different record — a fresh creation tick — so the hunt stops
// answering that unit instead of re-taking it, and an attack this seam already
// pushed to the head takes the unit out of the group until the move is the head
// again.
func (s *Session) commanderHuntMarcher(u *units.Unit) bool {
	if u == nil || u.Def == nil || u.Flags&units.ArmedStatus == 0 {
		return false
	}
	q := orders.QueueOfUnit(u)
	if q == nil {
		return false
	}
	head := q.Head()
	if head == nil {
		return false
	}
	if head.ID != orders.Lookup("Move_Ground") {
		return false
	}
	if len(s.formationMarches) == 0 {
		return false
	}
	return s.formationMarches[u.Handle] == head.CreationTick
}

// FormationMarchActive reports whether the unit still belongs to the ground
// move a formation drag handed it. Membership is the record, not the head: a
// unit that fights something on the way keeps the drawn move in its queue and
// stays on the line, while a unit that died, stopped, or was given another
// hand order no longer holds that record and leaves it. The kept line drops
// such units and disappears once none is left
// (cmd/nanolathe/battle_command_drag.go).
func (s *Session) FormationMarchActive(h pool.Handle) bool {
	if s == nil || s.Units == nil || h == 0 {
		return false
	}
	created, ok := s.formationMarches[h]
	if !ok {
		return false
	}
	u := s.Units.Unit(h)
	if u == nil || !u.Alive {
		return false
	}
	q := orders.QueueOfUnit(u)
	if q == nil {
		return false
	}
	move := orders.Lookup("Move_Ground")
	for _, n := range q.Primary() {
		if n != nil && n.ID == move && n.CreationTick == created {
			return true
		}
	}
	return false
}

// commanderHuntHostile reports whether the unit is another player's and not an
// ally of the local player — the same alliance test the command paths use.
func (s *Session) commanderHuntHostile(local int, u *units.Unit) bool {
	if s == nil || s.Econ == nil || u == nil || u.Def == nil {
		return false
	}
	owner := int(u.Owner)
	if owner == local || owner < 0 || owner >= len(s.Econ.Players) {
		return false
	}
	allies := s.Econ.Players[local].Allies
	if owner >= len(allies) {
		return false
	}
	return !allies[owner]
}

// commanderHuntTarget picks the commander a marching unit goes for: the nearest
// of those the unit itself can see, the lower handle breaking a tie so the
// choice is a function of the state and not of walk order. The reach is the
// unit's own sight distance and not the owner's vision: the owner's picture
// carries radar and allies' eyes, so a commander known across the map would
// otherwise turn a formation that cannot see it and pull it off the line the
// player drew.
func commanderHuntTarget(u *units.Unit, commanders []*units.Unit) *units.Unit {
	if u == nil || u.Def == nil || u.Def.SightDistance <= 0 {
		return nil
	}
	reach := int64(u.Def.SightDistance) << 20 // cells to world units [world coords]
	limit := reach * reach
	var best *units.Unit
	var bestDistance int64
	for _, c := range commanders {
		if c == nil || !c.Alive {
			continue
		}
		dx := int64(c.X) - int64(u.X)
		dz := int64(c.Z) - int64(u.Z)
		distance := dx*dx + dz*dz
		if distance > limit {
			continue
		}
		if best == nil || distance < bestDistance || (distance == bestDistance && c.Handle < best.Handle) {
			best, bestDistance = c, distance
		}
	}
	return best
}
