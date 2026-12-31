// The two scripted takes of the manual air transport executors.
//
// A carrier whose own script answers a transport callback pair lifts and sets
// down its own pieces through the COB transport opcodes; the executor asks with
// the piece's identity and reads the hold instead of linking behind the script's
// back. A carrier that answers no pair -- every stock aircraft -- keeps the
// engine's own attach and release, which is retail's behaviour.
package movement

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/cob"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// bindTransportScript gives a unit a script name table and nothing else: the
// table is all the executor reads to decide who lifts the piece, and the absent
// bridge is what a script that answers a name but never reaches its opcode looks
// like to the executor.
func bindTransportScript(u *units.Unit, names ...string) {
	scripts := make(map[string]int, len(names))
	for _, name := range names {
		scripts[name] = 0
	}
	u.ScriptState = &units.ScriptState{
		Binding: &cob.Binding{Program: &cob.Program{Scripts: scripts}},
	}
}

// TestScriptedCarrierAsksItsScriptToLoad pins the load executor's scripted take:
// the ask goes out with the piece's identity, the phase stays put, and the
// executor does not attach anything itself. Three asks later it falls back to
// its own attach rather than retrying a script forever.
func TestScriptedCarrierAsksItsScriptToLoad(t *testing.T) {
	sys, _, carrier, cargo, _, _ := transportFixture(t)
	bindTransportScript(carrier, "Create", "TransportPickup", "TransportDrop")
	n := &orders.Node{Owner: carrier.Handle, Target: cargo.Handle, Phase: 4, Deadline: -1}

	if code := sys.legVTOLPickup(carrier, n, 0, 100); code != 2 {
		t.Fatalf("scripted pickup gave result %d, want 2 *continue unchanged*", code)
	}
	if n.Param2 != 1 || n.Deadline != 115 {
		t.Fatalf("first ask = attempt %d deadline %d, want 1 and 115", n.Param2, n.Deadline)
	}
	if n.DynamicGate&transportDeadlineGate == 0 {
		t.Fatalf("gate = %#x, want the deadline bit set so the record visits again", n.DynamicGate)
	}
	if len(carrier.Attachment.Cargo) != 0 {
		t.Fatal("the executor attached the piece itself instead of asking the script")
	}
	for _, tick := range []uint32{115, 130} {
		if code := sys.legVTOLPickup(carrier, n, 0, tick); code != 2 {
			t.Fatalf("tick %d gave result %d, want another wait", tick, code)
		}
	}
	if n.Param2 != 3 {
		t.Fatalf("asks = %d after three waits, want 3", n.Param2)
	}
	if code := sys.legVTOLPickup(carrier, n, 0, 145); code != 1 {
		t.Fatalf("exhausted asks gave result %d, want 1 — the engine takes the piece", code)
	}
	if len(carrier.Attachment.Cargo) != 1 || cargo.Attachment.Carrier != carrier.Handle {
		t.Fatal("the fallback did not attach the piece")
	}
}

// TestScriptedCarrierAsksItsScriptToUnload pins the unload twin: `TransportDrop`
// goes out with the cargo's identity, the phase stays put, and the executor
// leaves the link alone. Three asks later it releases by engine.
func TestScriptedCarrierAsksItsScriptToUnload(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, -1, 0) {
		t.Fatal("fixture attach failed")
	}
	carrier.Move.Mode = 2
	if fl := handleRow(sys.Flights, carrier.Handle); fl != nil {
		fl.Mode = 2
	}
	bindTransportScript(carrier, "Create", "TransportPickup", "TransportDrop")
	dropX, dropZ := world.CellToWorld(44), world.CellToWorld(20)
	n := &orders.Node{
		Owner: carrier.Handle, Target: cargo.Handle, Phase: 2,
		GoalX: dropX, GoalY: carrier.Y, GoalZ: dropZ, GoalSupplied: true, Deadline: -1,
	}

	if code := sys.legVTOLUnload(carrier, n, 0, 100); code != 2 {
		t.Fatalf("scripted unload gave result %d, want 2 *continue unchanged*", code)
	}
	if n.Param2 != 1 || n.Deadline != 115 {
		t.Fatalf("first ask = attempt %d deadline %d, want 1 and 115", n.Param2, n.Deadline)
	}
	if cargo.Attachment.Carrier != carrier.Handle {
		t.Fatal("the executor released the piece itself instead of asking the script")
	}
	for _, tick := range []uint32{115, 130} {
		if code := sys.legVTOLUnload(carrier, n, 0, tick); code != 2 {
			t.Fatalf("tick %d gave result %d, want another wait", tick, code)
		}
	}
	if code := sys.legVTOLUnload(carrier, n, 0, 145); code != 1 {
		t.Fatalf("exhausted asks gave result %d, want 1 — the engine releases the piece", code)
	}
	if cargo.Attachment.Carrier != 0 {
		t.Fatal("the fallback did not release the piece")
	}
}

// TestHalfPairKeepsTheEngineAttach pins the pair rule: a script answering only
// `TransportPickup` is not a scripted carrier, so the load links at once.
func TestHalfPairKeepsTheEngineAttach(t *testing.T) {
	sys, _, carrier, cargo, _, _ := transportFixture(t)
	bindTransportScript(carrier, "Create", "TransportPickup")
	n := &orders.Node{Owner: carrier.Handle, Target: cargo.Handle, Phase: 4, Deadline: -1}
	if code := sys.legVTOLPickup(carrier, n, 0, 100); code != 1 {
		t.Fatalf("half a pair gave result %d, want 1 — the engine attaches at once", code)
	}
	if cargo.Attachment.Carrier != carrier.Handle {
		t.Fatal("half a pair was treated as a scripted carrier")
	}
}

// TestScriptedUnloadAsksTheBoundPieceNotTheHead pins the record's cargo
// reference: a carrier holding two pieces keeps a released piece's successor at
// the list head, and the unload record must still name the piece it bound in
// phase 0 -- asking the head would drop a second piece on the first one's
// record.
func TestScriptedUnloadAsksTheBoundPieceNotTheHead(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	ox, oz := world.CellToWorld(12), world.CellToWorld(12)
	other, err := w.Create(cargo.Def, 0, ox, sys.Terrain.HeightAt(ox, oz), oz)
	if err != nil {
		t.Fatalf("create second cargo: %v", err)
	}
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, -1, 0) {
		t.Fatal("fixture attach failed")
	}
	if !AttachCargoMode(w, carrier.Handle, other, -1, 0) {
		t.Fatal("second fixture attach failed")
	}
	if carrier.Attachment.Cargo[0] != other {
		t.Fatalf("head = %v, want the most recently attached piece %v", carrier.Attachment.Cargo[0], other)
	}
	carrier.Move.Mode = 2
	if fl := handleRow(sys.Flights, carrier.Handle); fl != nil {
		fl.Mode = 2
	}
	bindTransportScript(carrier, "Create", "TransportPickup", "TransportDrop")
	dropX, dropZ := world.CellToWorld(44), world.CellToWorld(20)
	n := &orders.Node{
		Owner: carrier.Handle, Target: cargo.Handle, Phase: 2,
		GoalX: dropX, GoalY: carrier.Y, GoalZ: dropZ, GoalSupplied: true, Deadline: -1,
	}

	if code := sys.legVTOLUnload(carrier, n, 0, 100); code != 2 {
		t.Fatalf("scripted unload gave result %d, want a wait", code)
	}
	// The script drops the bound piece while the ask is still out.
	DetachCargoMode(w, cargo.Handle, 1)
	if code := sys.legVTOLUnload(carrier, n, 0, 101); code != 1 {
		t.Fatalf("a released piece gave result %d, want 1 — the record closes", code)
	}
	if w.Unit(other).Attachment.Carrier != carrier.Handle {
		t.Fatal("the record released the piece behind the one it bound")
	}
}

// TestFlyingCarrierCountsAgainstItsDeck pins the deck gate as a separate rule
// from the load executor's empty-hold gate: a flying carrier still refuses a
// piece once its hold already holds `transportcapacity`, and a wider deck
// admits one more. Dropping the empty hold must not turn a stock aircraft,
// which declares a deck, into an unbounded one.
func TestFlyingCarrierCountsAgainstItsDeck(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	if !carrier.Def.CanFly {
		t.Fatal("fixture carrier is expected to fly")
	}
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, -1, 0) {
		t.Fatal("fixture attach failed")
	}
	ox, oz := world.CellToWorld(12), world.CellToWorld(12)
	other, err := w.Create(cargo.Def, 0, ox, sys.Terrain.HeightAt(ox, oz), oz)
	if err != nil {
		t.Fatalf("create second cargo: %v", err)
	}
	second := w.Unit(other)
	second.Remaining = 0
	sys.EnsureUnit(second)

	if deck := int(carrier.Def.TransportCapacity); deck != 1 {
		t.Fatalf("fixture deck = %d, want 1 so one piece reads full", deck)
	}
	if res := sys.CanTransport(carrier.Handle, other, w); res.Allowed || res.Reason != "transportcapacity" {
		t.Fatalf("a flying deck of one gave %v/%q, want the deck gate", res.Allowed, res.Reason)
	}
	carrier.Def.TransportCapacity = 3
	if res := sys.CanTransport(carrier.Handle, other, w); !res.Allowed {
		t.Fatalf("a flying deck of three refused a second piece: %s", res.Reason)
	}
	carrier.Def.TransportCapacity = 0
	if res := sys.CanTransport(carrier.Handle, other, w); !res.Allowed {
		t.Fatalf("a definition that authors no count refused a piece: %s", res.Reason)
	}
}

// TestAFullDeckRefusesThePieceAtTheCommit pins the deck check at the commit:
// two Load orders resolved on one tick both saw an empty hold, so the second
// piece reaches phase 4 with the deck already full. A deck of one (the fixture
// carrier authors `transportcapacity=1`) must refuse it there rather than take
// a second piece -- a CORVALK carries exactly one.
func TestAFullDeckRefusesThePieceAtTheCommit(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	ox, oz := world.CellToWorld(12), world.CellToWorld(12)
	first, err := w.Create(cargo.Def, 0, ox, sys.Terrain.HeightAt(ox, oz), oz)
	if err != nil {
		t.Fatalf("create first cargo: %v", err)
	}
	if !AttachCargoMode(w, carrier.Handle, first, -1, 0) {
		t.Fatal("fixture attach failed")
	}
	n := &orders.Node{Owner: carrier.Handle, Target: cargo.Handle, Phase: 4, Deadline: -1}

	if code := sys.legVTOLPickup(carrier, n, 0, 1); code != 8 {
		t.Fatalf("a full deck gave result %d, want 8 *abandon*", code)
	}
	if len(carrier.Attachment.Cargo) != 1 || carrier.Attachment.Cargo[0] != first {
		t.Fatalf("the hold reads %v, want only the piece already aboard %v", carrier.Attachment.Cargo, first)
	}
	if cargo.Attachment.Carrier != 0 {
		t.Fatalf("the refused piece was linked to the carrier %d", cargo.Attachment.Carrier)
	}
}

// TestTheRecordsOwnPieceIsNotAFullDeck pins the re-visit: after the record's own
// attach the phase is visited again, and its own piece must not read as one that
// filled the deck.
func TestTheRecordsOwnPieceIsNotAFullDeck(t *testing.T) {
	_, w, carrier, cargo, _, _ := transportFixture(t)
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, -1, 0) {
		t.Fatal("fixture attach failed")
	}
	n := &orders.Node{Owner: carrier.Handle, Target: cargo.Handle, Phase: 4, Deadline: -1}
	if !transportHoldHas(carrier, n.Target) {
		t.Fatal("the hold does not list the record's own piece")
	}
}
