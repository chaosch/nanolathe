package session

import (
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// The Fast branch links cargo with the engine. A hull that keeps its load and
// set-down artwork in a script therefore never runs that artwork, and the
// hand-over is marked only by the burst routeTransportBurst plays at the
// piece's feet. This file plays the authored pieces as well: once on the tick a
// visit actually lifts or sets a piece down, never on every tick of it.
//
// The drive hands the callback the piece that is already aboard. The commit
// reads a piece already in the hold as a re-link rather than a second one
// (sessionTransportCommit.AttachCargo), so the attach the script performs is a
// no-op and only the piece motion it authored is left on screen. A hull whose
// script does not answer the name keeps the burst alone: no drive is invented
// for a hull whose artwork was never authored [04 R-AIR-01 §9].
//
// Everything here is presentation. The tick each hull last played is kept in
// carrierDemoAt, which never enters a checkpoint, a save or the checksum; a
// restored battle plays the next hand-over the same way the original did.

// carrierDemoGap is the shortest interval between two drives on one hull, in
// ticks. A visit that lifts over several ticks would otherwise restart the
// artwork on each of them and never show a whole swing.
const carrierDemoGap = 30

// carrierWantsDemo reports whether a hull's artwork is the engine's to play
// rather than its own. A flying hull's load runs through the VTOL executor,
// which attaches cargo itself and asks its script only for the deck piece, so
// its script never runs. A ground hull with no pickup callback at all was never
// driven by a script in retail either. Every other ground hull performs its own
// attach from its own callback and already shows its artwork.
func carrierWantsDemo(u *units.Unit) bool {
	if u == nil || u.Def == nil || u.Script == nil {
		return false
	}
	if u.Def.CanFly {
		return true
	}
	_, _, ok := routeScriptPair(u)
	return !ok
}

// carrierDemoNames answers the script names a hull keeps its load and set-down
// artwork under, in the order the callback should be asked: the Fast branch's
// pair first, then the retail pickup pair, then the transport begin/end pair.
// A hull that answers none has no artwork to play.
func carrierDemoNames(u *units.Unit, load bool) (string, bool) {
	if u == nil || u.Script == nil {
		return "", false
	}
	if pickup, unload, ok := routeScriptPair(u); ok {
		if load {
			return pickup, true
		}
		return unload, true
	}
	prog := u.Script.Program()
	if prog == nil || prog.Scripts == nil {
		return "", false
	}
	has := func(name string) bool {
		_, ok := prog.Scripts[name]
		return ok
	}
	if load {
		switch {
		case has("TransportPickup"):
			return "TransportPickup", true
		case has("BeginTransport"):
			return "BeginTransport", true
		}
		return "", false
	}
	switch {
	case has("TransportDrop"):
		return "TransportDrop", true
	case has("EndTransport"):
		return "EndTransport", true
	}
	return "", false
}

// carrierDemoArgs is the one argument a callback is asked with. A load drive
// names the piece already aboard, which the commit reads as a re-link. A
// set-down drive names nobody: the hold is the engine's on this branch, and a
// drive that named a real piece would unload outside the route's own cell
// choice. BeginTransport carries the cargo height retail's air executor passes
// it instead of a piece identity.
func carrierDemoArgs(u *units.Unit, name string, load bool) []int32 {
	if name == "BeginTransport" {
		return []int32{u.Def.ModelTopFixed}
	}
	if name == "EndTransport" {
		return nil
	}
	if load && len(u.Attachment.Cargo) > 0 {
		return []int32{int32(u.Attachment.Cargo[0])}
	}
	if load {
		return []int32{0}
	}
	return []int32{0}
}

// playCarrierDemo asks a hull to play its load or set-down artwork once. It is
// called on the tick a Fast visit actually lifts or sets a piece down, and is
// silent for a hull whose script does not answer the name, for one that plays
// its own artwork, and for one that played within the last carrierDemoGap
// ticks.
func (s *Session) playCarrierDemo(u *units.Unit, load bool, tick uint32) {
	if s == nil || !carrierWantsDemo(u) {
		return
	}
	if at, ok := s.carrierDemoAt[u.Handle]; ok && tick-at < carrierDemoGap {
		return
	}
	name, ok := carrierDemoNames(u, load)
	if !ok {
		return
	}
	b := u.COBBinding()
	if b == nil || b.Callbacks == nil {
		return
	}
	if res := b.Callbacks.DeferredWake(name, carrierDemoArgs(u, name, load), nil); !res.Started {
		// The name is in the table but the script could not be entered: a hull
		// mid-death, or one whose thread table is full. Nothing was shown, so
		// the next visit is not throttled by this one.
		return
	}
	if s.carrierDemoAt == nil {
		s.carrierDemoAt = make(map[pool.Handle]uint32, 4)
	}
	s.carrierDemoAt[u.Handle] = tick
}

// observeCarrierCargo plays the drive off the hold's own count: a hull whose
// hold grew since the last tick lifted something and one whose hold shrank set
// something down, whatever path did it -- a route visit, a hand box, a retail
// order, an aircraft's own deck. The count is the one place every path agrees,
// so no commit site has to remember to call here.
//
// The first sight of a hull only records its count: a restored battle or a
// piece that arrives already loaded must not fire artwork for freight it was
// carrying when the sample started.
func (s *Session) observeCarrierCargo(tick uint32) {
	if s == nil || s.Units == nil {
		return
	}
	if s.carrierCargoSeen == nil {
		s.carrierCargoSeen = make(map[pool.Handle]int)
	}
	for p := 0; p < pool.PlayerCount; p++ {
		s.Units.ForEachPlayerSliceLive(p, func(u *units.Unit) {
			if u == nil || u.Dying || u.Def == nil || !u.Def.CanLoad {
				return
			}
			held := len(u.Attachment.Cargo)
			seen, known := s.carrierCargoSeen[u.Handle]
			if !known {
				s.carrierCargoSeen[u.Handle] = held
				return
			}
			if held == seen {
				return
			}
			s.carrierCargoSeen[u.Handle] = held
			s.playCarrierDemo(u, held > seen, tick)
		})
	}
}
