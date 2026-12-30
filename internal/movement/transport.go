// The two air transport executors, `VTOL_Pickup` and
// `VTOL_Unload` [04 §10.2][04 R-AIR-01 §9][04 R-UNIT-06 §3].
//
// Both are pump-driven legs in the sense of airorders.go's "pump-driven air
// executors" note: internal/orders owns the descriptor handler and the record
// entry sequence, and this file owns the legs, because every command the two
// phase tables queue is one of the air path markers of [04 R-AIR-01 §4] and
// that family lives here.
//
// This file previously held `TransportState`/`TransportUnloadState`, a pair of
// isolated phase counters with no world, no marker and no callbacks: every
// phase advanced and its side effects were left under an open-question marker
// reading "not simulated beyond phase advance". Nothing outside their own test
// constructed one, so a transport order reached a machine that could not fly,
// attach or release. They are replaced here rather than kept beside the real
// executors, because two machines for one order is exactly what I11 forbids.
//
// What §10.2 left open — the unload gate words, the unload interrupt bit, the
// drop point's storage, the released cargo's height, the two climb-aways and
// the `becarried` re-arm's purge — is closed by [04 R-AIR-01 §10], which also
// corrects §10.2's load phase-4 row: that climb-away marker is built and never
// installed.

package movement

import (
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// Verbatim retail diagnostics [04 §10.2][04 R-AIR-01 §9]. Every one of these
// is quoted by the spec and is reproduced exactly, trailing spelling included.
const (
	TransportFailedMessage = "Transport mission failed"       // load entry gates 1–3, result 8 [04 §10.2]
	HeavyTransportMessage  = "Unit is too heavy to transport" // the air load's phase-0 size gate [04 §10.2]
	UnableUnloadMessage    = "Unable to unload unit"          // both unload validator failures, result 9 [04 §10.2]
)

// Status kinds this family raises, from [04 R-ORD-01 §1]'s twenty-three-kind
// table. Kind 5 (`ok`) is the one-shot caption setter every transport caption
// goes through — [04 R-AIR-01 §9] states that `Loading unit` and `Loading`
// "go through the same one-shot caption setter on status slot 5" — and kind 7
// (`cant`) is the rejection cue the ground twin's identical
// `Transport mission failed` uses.
//
// Kinds 12 (`load`) and 13 (`unload`) are the two event codes §10.2 names: the
// load table's phase 4 "emit event code 12" and the unload table's phase 3
// "emits event code 13 with no text payload". Both kinds carry no default text
// in that table, so passing no text is what "no text payload" means — the kind
// still reaches presentation, which owns the sound side.
const (
	transportStatusCaption uint8 = 5
	transportStatusCant    uint8 = 7
	TransportEventAttach   uint8 = 12 // successful load attach [04 §10.2]
	TransportEventDetach   uint8 = 13 // successful unload release [04 §10.2]
)

// The load executor's gate words, exactly the values §10.2's phase table
// writes. [04 R-UNIT-06 §3] establishes that these are writes to the ORDER
// RECORD's dynamic gate, not to a unit status word: the executor re-arms its
// own record with the movement-service satisfied bits so the record
// re-dispatches when the queued movement reports arrival, release or rebind.
const (
	transportGateApproach uint32 = 0x100E8 // load phases 1 and 2 [04 §10.2]
	transportGateHang     uint32 = 0x100EA // load phase 3 [04 §10.2]
)

// transportLoadEntryMask is the load executor's per-phase entry gate 2: "the
// executor flags word must hold none of mask 0x10048" [04 §10.2]. The mask
// decomposes exactly into pending-word bits of [04 R-ORD-01 §0] — 0x10000 the
// slot-clear/interrupt bit, 0x40 the empty-route "cannot get there" bit, and
// 0x8 the target-removed interrupt. [04 R-AIR-01 §10] item 4 confirms the
// argument: "the load executor tests its `0x10048` entry mask and its `0x42`
// phase-4 mask on the same argument" as the unload's interrupt bit, which is
// the satisfied set the pump hands the handler (§3.3 step 2).
const transportLoadEntryMask uint32 = 0x10048

// transportLoadInterruptMask is phase 4's "interrupt-flag combination present
// (`flags & 0x42`)" [04 §10.2]: 0x40 the empty-route bit and 0x2 the
// cancel-current notification [04 R-ORD-01 §0].
const transportLoadInterruptMask uint32 = 0x42

// transportUnloadInterruptMask is the unload phase-2 "unload interrupt flag"
// that returns 9 before the second validation [04 §10.2]. [04 R-AIR-01 §10]
// item 4 names it: bit `0x40` of the satisfied set — the "cannot get there"
// outcome of [04 R-ORD-01 §0] and [04 R-COLL-01 §6], i.e. an empty route
// published while the carrier is not at its goal. An unload the carrier cannot
// fly to abandons before it revalidates, rather than dropping the cargo short.
const transportUnloadInterruptMask uint32 = 0x40

// The unload executor's gate words, written by ASSIGNMENT, not OR
// [04 R-AIR-01 §10] item 4: phase 0 `= 0xE8`, phase 1 `= 0xE8`, phase 2
// `= 0xE0`. The `0xE0` half is the three movement outcomes of
// [04 R-ORD-01 §0]; the extra `0x8` on the two approach legs is the
// interrupt/abandon bit, which the climb-away leg drops because there is no
// longer anything to abandon.
const transportUnloadApproachGate uint32 = 0xE8

// The scripted hand-off's wait, the same three-asks-fifteen-ticks-apart tail the
// ground pair runs [04 R-AIR-01 §9]: the pickup ask is safe to repeat because a
// script that already linked the piece answers the second ask by relinking it,
// and the wait itself is only a deadline -- the proof of an attach is always the
// hold, never the callback's return.
const (
	transportScriptWaitTicks uint32 = 15
	transportScriptAttempts  uint32 = 3
	transportDeadlineGate    uint32 = 1 // the shared deadline setter always ORs bit 0 [04 R-ORD-01 §1]
)

// transportScriptPair returns the load and unload callback names the carrier's
// own script answers, taken as a pair, and whether it answers one at all.
//
// The names are the engine's, not a unit's: retail starts forty script names by
// name and `TransportPickup` / `TransportDrop` are two of them
// [04 R-CB-01 §1][internal/cob/build_animation.go]. TA:ESC's carriers answer the
// patched `TransportPickup2` / `TransportDrop2` pair instead, called by its own
// engine build. A script answering only half a pair is not a scripted carrier:
// it cannot both lift and set down, so the executor keeps its own attach
// [04 R-AIR-01 §9].
func transportScriptPair(u *units.Unit) (pickup, drop string, ok bool) {
	if u == nil {
		return "", "", false
	}
	binding := u.COBBinding()
	if binding == nil || binding.Program == nil {
		return "", "", false
	}
	if _, has := binding.Program.Scripts["TransportPickup2"]; has {
		if _, hasDrop := binding.Program.Scripts["TransportDrop2"]; hasDrop {
			return "TransportPickup2", "TransportDrop2", true
		}
	}
	if _, has := binding.Program.Scripts["TransportPickup"]; has {
		if _, hasDrop := binding.Program.Scripts["TransportDrop"]; hasDrop {
			return "TransportPickup", "TransportDrop", true
		}
	}
	return "", "", false
}

// packedTransportDropPoint is `TransportDrop`'s second argument: the drop point
// packed into one word, the high half of the goal X plus the integer Z
// [04 R-AIR-01 §9]. It repeats the ground unload executor's own packing
// byte for byte.
func packedTransportDropPoint(x, z numeric.Fixed) int32 {
	high := uint32(int32(x)) & 0xFFFF0000
	low := uint32(int32(z) >> 16)
	return int32(high + low)
}

// legVTOLPickup is `VTOL_Pickup`, the canonical air load executor of
// [04 §10.2].
//
// Every phase first re-checks the three surviving entry gates, in order. Gate
// failures one and two share the `Transport mission failed` terminal with
// result 8; gate three emits that same message directly, also 8. Retail's
// fourth gate, the empty-hold requirement, is not applied: the deck is the
// carrier's script's [04 R-AIR-01 §9][04 R-AIR-01 §13].
//
// The phase table, verbatim from §10.2:
//
//	0  live carrier mover and `canfly` (else 7); the size gate; caption
//	   `Loading`; the shared takeoff preamble (self-detach, `Activate`, mode 2,
//	   a point marker on the carrier's own X/Z at `cruisealt/2` with no arrival
//	   radius, gate |= 0xE0).                                              -> 1
//	1  a follow command toward the target at the full `cruisealt` offset with
//	   horizontal arrival radius 0x30; gate = 0x100E8.                     -> 1
//	2  caption `Preparing for transport`; the synchronous four-output
//	   `QueryTransport` with cell 0 seeded −1; retain output 0 as the attach
//	   piece; gate = 0x100E8.                                              -> 1
//	3  asynchronous one-argument `BeginTransport` carrying the cargo
//	   definition's model total-height dword; a follow marker on the cargo,
//	   installed as the CARRIER's goal, whose altitude offset is the negated
//	   integer part of the attach piece's model-frame Y; gate = 0x100EA.   -> 1
//	4  interrupted (`flags & 0x42`): deferred `EndTransport`, no attach.    -> 8
//	   success: attach on the queried piece with request mode 0; event 12;
//	   gate |= 0xE0. The climb-away marker §10.2's row describes is built and
//	   NEVER installed [04 R-AIR-01 §10] item 3, so the record's payload stays
//	   the phase-3 follow marker.                                          -> 1
//	5  no work.                                                            -> 5
//	   other.                                                              -> 7
//
// Successful-load callback order is exactly `QueryTransport` (synchronous) →
// `BeginTransport` (asynchronous) → attachment → event 12, and no successful
// load runs `EndTransport` [04 §10.2].
func (s *System) legVTOLPickup(u *units.Unit, n *orders.Node, satisfied uint32, tick uint32) orders.Code {
	if code, ok := s.transportLoadGates(u, n, satisfied); ok {
		return code
	}
	target := s.unitFor(n.Target)
	switch n.Phase {
	case 0:
		if !s.airMoverReady(u) {
			return 7 // *cancel-all*: no live mover, or not `canfly` [04 §10.2]
		}
		// The size gate compares the TARGET's cached footprint-X word, signed,
		// against the CARRIER definition's `transportsize` byte zero-extended.
		// [04 R-AIR-01 §9] re-verifies both operands against the ground twin
		// and records that the earlier "byte of the target against a word of
		// the carrier" reading was inverted.
		if int32(s.transportFootprintX(target)) > int32(uint8(u.Def.TransportSize)) {
			orders.NotifyStatus(u, transportStatusCant, HeavyTransportMessage)
			return 8 // *abandon* [04 §10.2]
		}
		orders.NotifyCaptionClear(u, n, "Loading") // the one-shot caption clear [04 R-ORD-01 §1]
		// The row's remaining clauses — detach the carrier from its own parent
		// when carried, raise `Activate`, force mover mode 2 from mode 1, and
		// the `cruisealt/2` point marker with no arrival radius and gate
		// |= 0xE0 — are steps 2 through 4 of the one shared takeoff preamble
		// [04 R-AIR-01 §6], which every air executor that must leave the ground
		// inlines verbatim. An airborne carrier builds no marker and the phase
		// still advances, so a mid-air load does not reset the climb goal.
		s.takeoffPreamble(u, n)
		return 1
	case 1:
		m := s.newFollowUnitMarker(u, n.Target)
		m.setAltitudeOffset(int16(u.Def.CruiseAlt))
		m.setArrivalRadius(0x30)
		s.installAirGoal(u, n, m)
		n.DynamicGate = transportGateApproach
		return 1
	case 2:
		orders.NotifyCaptionClear(u, n, "Preparing for transport") // the one-shot caption clear [04 R-ORD-01 §1]
		// The query runs on the CARRIER's script — every transport callback
		// does, and the cargo's script receives nothing on these paths
		// [04 R-UNIT-06 §3]. Cell 0 is seeded −1 by the bridge's
		// `QueryTransport` seed, so a carrier with no script leaves −1, the
		// root-piece fallback.
		piece := int32(-1)
		if bridge := u.ScriptBridge(); bridge != nil {
			piece = bridge.QueryTransport().Values[0]
		}
		n.Param1 = uint32(piece)
		n.DynamicGate = transportGateApproach
		return 1
	case 3:
		if bridge := u.ScriptBridge(); bridge != nil && target != nil && target.Def != nil {
			// Arity 1, cell 0 = the cargo definition's model total-height
			// dword — the 16.16 word the engine derives from the 3DO bounds at
			// definition load, not an authored FBI key — with the wake flag set
			// [04 R-UNIT-06 §3]. `ModelTopFixed` is that dword; `ModelTop` is
			// its high half.
			bridge.DeferredWake("BeginTransport", []int32{target.Def.ModelTopFixed}, nil)
		}
		// The no-piece index follows the cargo origin while retaining exact
		// heading matching for lowering [04 R-AIR-01 §9].
		m := s.newFollowPieceMarker(u, n.Target, airNoPiece)
		m.setAltitudeOffset(s.transportHangOffset(u, int32(n.Param1)))
		s.installAirGoal(u, n, m)
		n.DynamicGate = transportGateHang
		return 1
	case 4:
		if satisfied&transportLoadInterruptMask != 0 {
			// The one edge on which a load runs `EndTransport`: deferred,
			// zero-argument, and no attachment happens [04 §10.2].
			if bridge := u.ScriptBridge(); bridge != nil {
				bridge.Deferred("EndTransport", nil, nil)
			}
			return 8 // *abandon* [04 §10.2]
		}
		// The declared deck is re-read AT THE COMMIT, not only when the order
		// was resolved. The resolvers judge the hold as it stood when the order
		// was issued, so two Load orders resolved on one tick both pass an empty
		// hold and the second piece reaches this phase with the deck already
		// full: a CORVALK, which authors `transportcapacity=1`, then carries
		// two. A piece this record already put aboard is not a second piece --
		// the phase is visited again after the attach -- so the check looks for
		// pieces other than the record's own.
		if deck := int(u.Def.TransportCapacity); deck > 0 && !transportHoldHas(u, n.Target) && len(u.Attachment.Cargo) >= deck {
			return 8 // *abandon*: the deck filled while this record flew
		}
		// A carrier whose own script answers a pickup pair takes the piece
		// itself, through the same `attach-unit` opcode the ground pair waits on
		// [04 R-COB-03 §5]: the executor asks and watches the hold instead of
		// linking behind the script's back. Every stock aircraft answers no
		// pickup callback -- ARMATLAS and CORVALK carry zero attach-unit opcodes
		// -- so those hulls keep the engine attach below byte for byte.
		if pickup, _, scripted := transportScriptPair(u); scripted {
			return s.transportScriptPickup(u, n, target, pickup, tick)
		}
		// Request mode 0 — the attached/parked mode — written straight into the
		// committed mover-mode pair, so the attach never zeroes velocity, never
		// levels bank and pitch, and never raises `Deactivate`
		// [04 R-AIR-01 §9][04 R-AIR-01 §3]. Mode 0 writes no occupancy word
		// [04 R-COLL-01 §4], which is what makes the cargo vanish from the
		// ground plane for the whole carry.
		if AttachCargoMode(s.world, u.Handle, n.Target, int(int32(n.Param1)), 0) {
			s.armBeCarried(target, u.Handle)
		}
		orders.NotifyStatus(u, TransportEventAttach, "")
		// No climb-away is installed here. [04 R-AIR-01 §10] item 3 corrects
		// §10.2's phase-4 row: the phase allocates the climb-away marker, sets
		// its altitude, ORs 0xE0 into the record's gate and returns advance —
		// but "there is no payload install between the attach and the return,
		// so the marker leaks and the record's payload stays the phase-3 follow
		// marker on the cargo". A loaded transport climbs only when its NEXT
		// order's takeoff or cruise leg commands it. Nanolathe does not build
		// the leaked marker: nothing reads it, and allocating garbage to mimic
		// a leak would be the retail expression rather than its behavior.
		n.DynamicGate |= airLegGate
		return 1
	case 5:
		return 5 // *complete* [04 §10.2]
	default:
		return 7 // *cancel-all* [04 §10.2]
	}
}

// transportHoldHas reports whether the carrier's hold already lists the piece.
// The load's phase 4 is visited again after its own attach, and that visit must
// not read its own piece as one that filled the deck.
func transportHoldHas(carrier *units.Unit, handle pool.Handle) bool {
	if carrier == nil || handle == 0 {
		return false
	}
	for _, h := range carrier.Attachment.Cargo {
		if h == handle {
			return true
		}
	}
	return false
}

// transportScriptPickup is the scripted take of the load executor's phase 4.
//
// A scripted carrier attaches the piece itself in answer to `TransportPickup`
// (alone, or `TransportPickup2` on a TA:ESC build) with the piece's identity as
// the one argument, exactly as the ground pair does [04 R-AIR-01 §9]
// [04 R-UNIT-06 §3]. The return value of the callback proves nothing about the
// deck, so the executor stays in phase 4 (result 2, "continue unchanged")
// and reads the hold: an attach shows as the piece naming this carrier.
//
// Three asks, fifteen ticks apart, then the engine takes the piece as it always
// did. The fallback is deliberate: a script can answer the name without ever
// reaching an attach opcode, and an order that retried forever would strand the
// player's Load with no way out. Retail has no scripted air load at all, so
// there is no retail behaviour to contradict here -- the engine attach IS the
// retail path.
func (s *System) transportScriptPickup(u *units.Unit, n *orders.Node, target *units.Unit, pickup string, tick uint32) orders.Code {
	if target.Attachment.Carrier == u.Handle {
		// The script performed the attach. The piece index, the request mode and
		// the re-arm that follow it are the script's own: the COB commit shares
		// `AttachCargoMode`'s admission and re-arms `BeCarried` on the same path
		// [04 R-COB-03 §5].
		orders.NotifyStatus(u, TransportEventAttach, "")
		n.Param2 = 0
		n.DynamicGate |= airLegGate
		return 1
	}
	waiting := n.Param2 != 0 && tick < uint32(n.Deadline)
	if !waiting {
		if n.Param2 >= transportScriptAttempts {
			if AttachCargoMode(s.world, u.Handle, target.Handle, int(int32(n.Param1)), 0) {
				s.armBeCarried(target, u.Handle)
			}
			orders.NotifyStatus(u, TransportEventAttach, "")
			n.Param2 = 0
			n.DynamicGate |= airLegGate
			return 1
		}
		if bridge := u.ScriptBridge(); bridge != nil {
			bridge.DeferredWake(pickup, []int32{int32(target.Handle)}, nil)
		}
		n.Param2++
		n.Deadline = int32(tick + transportScriptWaitTicks)
		n.DynamicGate |= transportDeadlineGate
	}
	return 2 // *continue unchanged*: the same phase visits again on the deadline [04 §3.3]
}

// transportLoadGates is the three re-checks every phase of the load executor
// runs before doing work, in this order [04 §10.2]:
//
//  1. the order's target reference must be non-null;
//  2. the executor flags word must hold none of mask 0x10048;
//  3. the target's Y plus its definition's model total-height value must be
//     SIGNED greater than sea level shifted into 16.16;
//
// Gate failures one and two share the `Transport mission failed` terminal with
// result 8; gate three emits that same message directly, also 8.
//
// Retail's fourth gate -- "the carrier's cargo-list head must be null" -- is
// gone; the note at the end of the function carries the reasoning.
func (s *System) transportLoadGates(u *units.Unit, n *orders.Node, satisfied uint32) (orders.Code, bool) {
	target := s.unitFor(n.Target)
	if n.Target == 0 || target == nil {
		orders.NotifyStatus(u, transportStatusCant, TransportFailedMessage)
		return 8, true
	}
	if satisfied&transportLoadEntryMask != 0 {
		orders.NotifyStatus(u, transportStatusCant, TransportFailedMessage)
		return 8, true
	}
	// Gate 3 is written in 16.16 on both sides: the sea-level byte is shifted
	// into 16.16 and the model total-height operand is the definition's dword,
	// whose high half is the height in whole world units [04 R-AIR-01 §9]. The
	// compare is signed and strict, so a submerged candidate is rejected.
	if target.Def != nil && s.Terrain != nil {
		if int64(target.Y)+int64(target.Def.ModelTopFixed) <= int64(s.Terrain.SeaLevelWorld()) {
			orders.NotifyStatus(u, transportStatusCant, TransportFailedMessage)
			return 8, true
		}
	}
	// Gate 4, "the carrier's cargo-list head must be null" [04 §10.2], is NOT
	// applied here. It is the one gate that made a flying carrier take a single
	// piece per trip whatever its deck, and the deck belongs to the carrier's
	// own script: retail's own unload table acknowledges a carrier holding two
	// or more units [04 R-AIR-01 §13], and a ground carrier of the same body
	// count carries seven or eight with a `transportcapacity` of five
	// [04 R-AIR-01 §9]. The hold is therefore never capped by this executor --
	// neither a count nor a size. Removing the gate is what lets a second Load
	// order put a second piece aboard.
	return 0, false
}

// transportFootprintX is the target's cached footprint-X word the size gates of
// both load executors read [04 §10.2][04 R-AIR-01 §9]. The unit keeps a copy of
// the definition's footprint-size pair [04 R-ORD-01 §1]; the movement profile
// carries the resolved class width when one is bound.
func (s *System) transportFootprintX(target *units.Unit) int16 {
	if target == nil {
		return 0
	}
	if prof := s.ProfileFor(target.Handle); prof.FootPrintX > 0 {
		return prof.FootPrintX
	}
	if target.Def != nil {
		return int16(target.Def.FootprintX)
	}
	return 0
}

// transportHangOffset samples the carrier-relative piece Y once for pickup's
// lowering marker [04 R-AIR-01 §9]. The locator omits the carrier origin but
// retains its bank, heading and pitch; the marker stores the negated signed
// integer part. Subsequent pose changes do not resample this offset.
func (s *System) transportHangOffset(u *units.Unit, piece int32) int16 {
	if piece < 0 {
		return 0
	}
	binding := u.COBBinding()
	if binding == nil {
		return 0
	}
	origin, ok := binding.ComposePiece(int(piece), u.Move.Heading, u.Move.Pitch, u.Move.Bank)
	if !ok {
		return 0
	}
	return -int16(int64(origin[1]) >> 16)
}

// legVTOLUnload is `VTOL_Unload`, the canonical air unload executor of
// [04 §10.2]. Its first statement, on EVERY visit and ahead of the phase
// switch, returns done when the carrier's cargo-list head is null
// [04 R-AIR-01 §13]; otherwise it dispatches on the phase byte:
//
//	0  live `canfly` carrier mover (else 7); caption `Unloading`; record the
//	   cargo reference; a point command toward the stored drop point with
//	   altitude `cruisealt` AND horizontal arrival radius 0x140.           -> 1
//	1  convert the drop point to a footprint anchor from the cargo's packed
//	   footprint dimensions and validate the cargo definition through the
//	   standard placement validator in mode 1; failure emits
//	   `Unable to unload unit` and returns 9; success queues the lowering
//	   command at the same X/Z with the signed altitude offset the cargo
//	   definition's model total-height integer gives, and no radius.       -> 1
//	2  an unload interrupt returns 9 BEFORE the second validation; a second
//	   anchor recompute plus validator call follows, and a failed
//	   revalidation emits the same message and returns 9; success starts the
//	   deferred zero-argument `EndTransport` FIRST, then detaches the cargo
//	   (reserved no-piece index), then constructs the climb-away point command
//	   at the CARRIER's current X/Z with altitude `cruisealt` — release order
//	   is exactly callback → detach → climb-away.                          -> 1
//	3  emit event code 13 with no text payload and finish.                 -> 5
//	   Reached only when the list is STILL non-empty after phase 2's release,
//	   i.e. on a carrier that was holding two or more units [04 R-AIR-01 §13].
//
// The placement validator therefore runs once before the final lowering
// command and again immediately before the detach: double validation.
func (s *System) legVTOLUnload(u *units.Unit, n *orders.Node, satisfied uint32, tick uint32) orders.Code {
	// The executor's FIRST statement, ahead of the phase switch: it tests the
	// carrier's cargo-list HEAD — not a phase, not the record's target
	// reference, not a scratch "started" word — and completes when the head is
	// null [04 R-AIR-01 §13].
	//
	// The marker that stood here read §10.2's phase-3 row and [R-AIR-01 §10]
	// item 4 as contradicting each other for a single-cargo carrier, and
	// guarded the exit with "the record's cargo reference is unset" so phase 3
	// stayed reachable. §13 re-read the executor: both texts are right, and the
	// consequence is retail's behaviour rather than a contradiction to resolve.
	// Phase 2 detaches the list head and advances; on the next visit a
	// single-cargo carrier's list is empty, this exit fires, and the record
	// completes WITHOUT event 13. Phase 3 runs only when the list is still
	// non-empty after the release — a carrier that was holding two or more
	// units. One `VTOL_Unload` record therefore releases exactly one cargo, the
	// list head (the most recently loaded unit, [04 R-UNIT-06 §3] LIFO), and
	// ends; further cargo needs further unload records, and event 13 on the air
	// path is observable only on a multi-cargo carrier.
	//
	// The ground pair is different and unchanged: `Ground_Unload` phase 2 emits
	// event 13 as soon as the cargo's carrier reference is no longer this
	// carrier [04 R-AIR-01 §9], so a single-cargo ground unload does fire it.
	if len(u.Attachment.Cargo) == 0 {
		// A scripted release that emptied the hold before the executor visited
		// again still owes the carry its `EndTransport` [04 R-AIR-01 §10] item 2.
		// Retail's exit here never had to send one: its release sends the
		// callback itself, before the detach that empties the list.
		if n.Param2 != 0 {
			if bridge := u.ScriptBridge(); bridge != nil {
				bridge.Deferred("EndTransport", nil, nil)
			}
			n.Param2 = 0
		}
		return 5 // *complete*: the cargo-list head is null [04 R-AIR-01 §13]
	}
	// The drop point is the record's GOAL TRIPLE, filled when the record was
	// constructed and never rewritten. [04 R-AIR-01 §10] item 1: both unload
	// executors read the order record's goal position and "neither writes it";
	// the issuer constructs the record from the resolved command's position
	// [04 R-ORD-02 §1] and the `u x,y` mission verb of [04 §3.6] queues the
	// same record. No phase, no validator and no marker constructor stores a
	// drop point anywhere else — every phase re-derives what it needs from the
	// raw goal.
	dropX, dropZ := n.GoalX, n.GoalZ
	cargoHandle := u.Attachment.Cargo[0]
	cargo := s.unitFor(cargoHandle)
	switch n.Phase {
	case 0:
		if !s.airMoverReady(u) {
			return 7 // *cancel-all* [04 §10.2]
		}
		orders.NotifyCaptionClear(u, n, "Unloading") // the one-shot caption clear [04 R-ORD-01 §1]
		n.BindTarget(cargoHandle)
		// Phase 0 copies ALL THREE goal values into the point marker; the
		// marker's altitude setter then recomputes the goal Y from the terrain
		// under goal X/Z, so the record's own Y never reaches the flight
		// [04 R-AIR-01 §10] item 1.
		m := s.newPointMarker(u, Vec3{X: dropX, Y: n.GoalY, Z: dropZ})
		m.setAltitudeOffset(int16(u.Def.CruiseAlt))
		m.setArrivalRadius(0x140)
		s.installAirGoal(u, n, m)
		n.DynamicGate = transportUnloadApproachGate
		return 1
	case 1:
		if cargo == nil || !s.ValidateUnloadSite(s.world, n.Target, dropX, dropZ, s.Terrain) {
			orders.NotifyStatus(u, transportStatusCant, UnableUnloadMessage)
			return 9 // *retry* [04 §10.2]
		}
		// The lowering offset is the high half of the cargo definition's model
		// total-height dword — the model's height in whole world units, and it
		// is positive. Composed with the marker's terrain-derived altitude rule
		// this places the carrier at
		// `max(seaLevel, terrainHeightAtDropPoint) + cargoModelHeight`, which is
		// exactly the height at which cargo suspended below the carrier touches
		// the ground [04 R-AIR-01 §9]. §10.2's earlier "model-bottom value"
		// wording is superseded there: there is no authored model-bottom key.
		// The lowering marker copies the goal triple again — a second
		// re-derivation from the record, not a stored snapped point
		// [04 R-AIR-01 §10] item 1.
		//
		// The operand is ModelTopFixed's high word, as at the sibling
		// VTOL_Landing phase-5 site that takes "the same word, on the same
		// definition" [04 R-AIR-01 §9]. UnitDef.ModelTop is that word masked to
		// its low byte for the LOS height, so it is NOT interchangeable here: a
		// model 256 world units or taller would lower the carrier to
		// terrain + (height & 0xFF).
		m := s.newPointMarker(u, Vec3{X: dropX, Y: n.GoalY, Z: dropZ})
		m.setAltitudeOffset(int16(cargo.Def.ModelTopFixed >> 16))
		s.installAirGoal(u, n, m)
		n.DynamicGate = transportUnloadApproachGate
		return 1
	case 2:
		if satisfied&transportUnloadInterruptMask != 0 {
			return 9 // BEFORE the second validation [04 §10.2]
		}
		if cargo == nil || !s.ValidateUnloadSite(s.world, n.Target, dropX, dropZ, s.Terrain) {
			orders.NotifyStatus(u, transportStatusCant, UnableUnloadMessage)
			return 9 // *retry* [04 §10.2]
		}
		// The release belongs to the carrier's script when it answers an unload
		// pair: `TransportDrop` (or the ESC `TransportDrop2`) carries the cargo's
		// identity and the packed drop point, and the script's own `detach-unit`
		// performs the unlink [04 R-COB-03 §5][04 R-AIR-01 §9]. A carrier that
		// answers no pair -- every stock aircraft -- releases by engine exactly
		// as before.
		if _, drop, scripted := transportScriptPair(u); scripted {
			// The script is asked about the piece THIS record bound in phase 0,
			// never about whatever heads the list now: a carrier holding two
			// pieces keeps a script-released piece's successor at the head, and
			// asking the head would drop a second piece on the first one's
			// record.
			asked := s.unitFor(n.Target)
			if asked == nil {
				s.releaseUnloadCargo(s.world, u, cargo)
			} else if code, released := s.transportScriptDrop(u, n, asked, drop, dropX, dropZ, tick); !released {
				return code
			}
		} else {
			s.releaseUnloadCargo(s.world, u, cargo)
		}
		// The climb-away is a point marker on the CARRIER's own current X/Y/Z —
		// not the goal, which phase 2 does not use at all — with altitude
		// offset the carrier definition's `cruisealt` as the full signed 16-bit
		// word, undivided, and NO arrival radius. This one IS installed as the
		// record's payload, and its gate is the assignment `= 0xE0`
		// [04 R-AIR-01 §10] items 3 and 4.
		m := s.newPointMarker(u, Vec3{X: u.X, Y: u.Y, Z: u.Z})
		m.setAltitudeOffset(int16(u.Def.CruiseAlt))
		s.installAirGoal(u, n, m)
		n.DynamicGate = airLegGate
		return 1
	case 3:
		orders.NotifyStatus(u, TransportEventDetach, "")
		return 5 // *complete* [04 §10.2]
	default:
		return 7 // *cancel-all* [04 §10.2]
	}
}

// transportScriptDrop is the scripted take of the unload executor's phase 2.
//
// The carry ends where retail's does -- one callback, one detach, one
// climb-away -- but the callback is the script's to answer: `TransportDrop`
// hands it the cargo's identity and the packed drop point, and the script's own
// `detach-unit` unlinks the piece [04 R-COB-03 §5][04 R-AIR-01 §9]. The release
// shows as the cargo no longer naming this carrier.
//
// The carrier still runs the executor's own `EndTransport` once the script has
// released, because that callback is the air unload's, sent from the executor
// and not from the script [04 §10.2]. Three asks, fifteen ticks apart, then the
// engine's own release -- which repeats `EndTransport` and does the detach --
// so a script that answers the name but never reaches its detach opcode cannot
// strand the order.
func (s *System) transportScriptDrop(u *units.Unit, n *orders.Node, cargo *units.Unit, drop string, dropX, dropZ numeric.Fixed, tick uint32) (orders.Code, bool) {
	if cargo.Attachment.Carrier != u.Handle {
		// The script released the piece. The carriage-side callback order is
		// release then `EndTransport` [04 R-AIR-01 §10] item 2.
		if bridge := u.ScriptBridge(); bridge != nil {
			bridge.Deferred("EndTransport", nil, nil)
		}
		n.Param2 = 0
		return 0, true
	}
	waiting := n.Param2 != 0 && tick < uint32(n.Deadline)
	if !waiting {
		if n.Param2 >= transportScriptAttempts {
			s.releaseUnloadCargo(s.world, u, cargo)
			n.Param2 = 0
			return 0, true
		}
		if bridge := u.ScriptBridge(); bridge != nil {
			// Cell 0 is the cargo's identity and cell 1 the packed drop point;
			// the position cell is physically present even though the arity byte
			// says one argument [04 R-UNIT-06 §3].
			bridge.DeferredWakeArgs(drop, 1, [4]int32{int32(cargo.Handle), packedTransportDropPoint(dropX, dropZ), 0, 0}, nil)
		}
		n.Param2++
		n.Deadline = int32(tick + transportScriptWaitTicks)
		n.DynamicGate |= transportDeadlineGate
	}
	return 2, false // *continue unchanged*: the same phase visits again on the deadline
}

// armBeCarried shares the attachment-side queue transition with COB pickup.
// Factory allocation owns its separately ordered BeCarried/GetBuilt insertion
// [04 R-FAC-02 §1]; the live transport callers enter this helper only after a
// successful attach [04 R-AIR-01 §9][04 R-AIR-01 §10 item 6].
func (s *System) armBeCarried(cargo *units.Unit, carrier pool.Handle) {
	orders.RearmBeCarried(cargo, s.unitFor(carrier))
}
