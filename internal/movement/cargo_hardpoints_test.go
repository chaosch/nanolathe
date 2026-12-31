package movement

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/cob"
	"github.com/nanolathe-gg/nanolathe/internal/model"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// hullWithHooks gives a fixture carrier a belly piece with a run of hook
// children, the shape a hull that hangs several pieces declares: root `base`,
// a `body`, and the hooks under it. `gear` is not a hook and must not be
// claimed by name.
func hullWithHooks(u *units.Unit, hooks ...string) {
	pieces := []model.Piece{
		{Name: "base", Parent: -1},
		{Name: "body", Parent: 0},
	}
	children := make([]int, 0, len(hooks)+1)
	for i, name := range hooks {
		pieces = append(pieces, model.Piece{Name: name, Parent: 1})
		children = append(children, 2+i)
	}
	gear := len(pieces)
	pieces = append(pieces, model.Piece{Name: "gear", Parent: 1})
	children = append(children, gear)
	pieces[1].Children = children
	pieces[0].Children = []int{1}
	pieceMap := make([]int, len(pieces))
	for i := range pieceMap {
		pieceMap[i] = i
	}
	u.ScriptState = &units.ScriptState{Binding: &cob.Binding{
		Program:  &cob.Program{Scripts: map[string]int{"Create": 0}},
		Model:    &model.Model{Pieces: pieces, Root: 0},
		PieceMap: pieceMap,
		VM:       &cob.VM{Pieces: make([]model.PieceState, len(pieceMap))},
	}}
}

// TestSeveralPiecesTakeTheHullsOwnHardpoints pins the distribution rule: every
// piece after the first goes to its own sibling hook of the consulted point, in
// model order and in the order the pieces were taken, and a sibling that is not
// a hook (`gear`) is never used. No unit name and no authored index takes part,
// which is what lets a custom hull distribute by its own 3DO.
func TestSeveralPiecesTakeTheHullsOwnHardpoints(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	hullWithHooks(carrier, "hook1", "hook2", "hook3")
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, 2, 0) {
		t.Fatal("fixture attach failed")
	}
	ox, oz := world.CellToWorld(12), world.CellToWorld(12)
	other, err := w.Create(cargo.Def, 0, ox, sys.Terrain.HeightAt(ox, oz), oz)
	if err != nil {
		t.Fatalf("create second cargo: %v", err)
	}
	if !AttachCargoMode(w, carrier.Handle, other, 2, 0) {
		t.Fatal("second fixture attach failed")
	}
	second := w.Unit(other)

	// The list is a head insertion: the second piece sits at the head, so the
	// first piece keeps hook1 and the second takes hook2.
	if got, ok := sys.transportHoldPiece(carrier, cargo, 2); !ok || got != 2 {
		t.Fatalf("first piece landed on hook %d/%v, want cob piece 2", got, ok)
	}
	if got, ok := sys.transportHoldPiece(carrier, second, 2); !ok || got != 3 {
		t.Fatalf("second piece landed on hook %d/%v, want cob piece 3", got, ok)
	}
}

// TestASpreadHoldKeepsItsOwnPoints pins the carriers that place their pieces
// themselves: once the pieces name different attach pieces (a landing pad's
// guests, a script lifting each piece to its own point) nothing is reassigned.
func TestASpreadHoldKeepsItsOwnPoints(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	hullWithHooks(carrier, "hook1", "hook2")
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, 2, 0) {
		t.Fatal("fixture attach failed")
	}
	ox, oz := world.CellToWorld(12), world.CellToWorld(12)
	other, err := w.Create(cargo.Def, 0, ox, sys.Terrain.HeightAt(ox, oz), oz)
	if err != nil {
		t.Fatalf("create second cargo: %v", err)
	}
	if !AttachCargoMode(w, carrier.Handle, other, 3, 0) {
		t.Fatal("second fixture attach failed")
	}
	if _, ok := sys.transportHoldPiece(carrier, cargo, 2); ok {
		t.Fatal("a hold already spread over distinct points was reassigned")
	}
}

// TestASinglePieceKeepsItsPoint pins that a one-piece deck is untouched, so the
// retail single-carry presentation is byte for byte what it was.
func TestASinglePieceKeepsItsPoint(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	hullWithHooks(carrier, "hook1", "hook2")
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, 2, 0) {
		t.Fatal("fixture attach failed")
	}
	if _, ok := sys.transportHoldPiece(carrier, cargo, 2); ok {
		t.Fatal("a one-piece hold was reassigned")
	}
}

// hullWithArms gives a fixture carrier the shape CORVALK's own 3DO draws: the
// root hangs four arms, each of which owns a thruster, plus the single leaf
// `link` its script names as the attach point.
func hullWithArms(u *units.Unit) {
	pieces := []model.Piece{{Name: "base", Parent: -1}}
	children := make([]int, 0, 5)
	for i := 0; i < 4; i++ {
		arm := len(pieces)
		pieces = append(pieces, model.Piece{Name: "arm" + string(rune('1'+i)), Parent: 0})
		thrust := len(pieces)
		pieces = append(pieces, model.Piece{Name: "thrust" + string(rune('1'+i)), Parent: arm})
		pieces[arm].Children = []int{thrust}
		children = append(children, arm)
	}
	link := len(pieces)
	pieces = append(pieces, model.Piece{Name: "link", Parent: 0})
	children = append(children, link)
	pieces[0].Children = children
	pieceMap := make([]int, len(pieces))
	for i := range pieceMap {
		pieceMap[i] = i
	}
	u.ScriptState = &units.ScriptState{Binding: &cob.Binding{
		Program:  &cob.Program{Scripts: map[string]int{"Create": 0}},
		Model:    &model.Model{Pieces: pieces, Root: 0},
		PieceMap: pieceMap,
		VM:       &cob.VM{Pieces: make([]model.PieceState, len(pieceMap))},
	}}
}

// TestArmsAreNotHardpoints pins the leaf rule on the shape CORVALK itself
// declares: its four arms own thrusters, so the only leaf sibling of `link` is
// `link` and a second piece stays on that point rather than hanging off a wing.
func TestArmsAreNotHardpoints(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	hullWithArms(carrier)
	// `link` is the last piece the fixture appends: four arms and their
	// thrusters come first.
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, 9, 0) {
		t.Fatal("fixture attach failed")
	}
	ox, oz := world.CellToWorld(12), world.CellToWorld(12)
	other, err := w.Create(cargo.Def, 0, ox, sys.Terrain.HeightAt(ox, oz), oz)
	if err != nil {
		t.Fatalf("create second cargo: %v", err)
	}
	if !AttachCargoMode(w, carrier.Handle, other, 9, 0) {
		t.Fatal("second fixture attach failed")
	}
	if got, ok := sys.transportHoldPiece(carrier, cargo, 9); ok {
		t.Fatalf("an arm was claimed as a hardpoint: cob piece %d", got)
	}
}

// TestTheBasePointStaysFirst pins that the piece which always took the point
// keeps it: with two leaf hardpoints beside `link`, the first piece stays on
// `link` and the second takes the next leaf.
func TestTheBasePointStaysFirst(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	hullWithHooks(carrier, "hook1", "hook2")
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, 2, 0) {
		t.Fatal("fixture attach failed")
	}
	ox, oz := world.CellToWorld(12), world.CellToWorld(12)
	other, err := w.Create(cargo.Def, 0, ox, sys.Terrain.HeightAt(ox, oz), oz)
	if err != nil {
		t.Fatalf("create second cargo: %v", err)
	}
	if !AttachCargoMode(w, carrier.Handle, other, 2, 0) {
		t.Fatal("second fixture attach failed")
	}
	if got, ok := sys.transportHoldPiece(carrier, cargo, 2); !ok || got != 2 {
		t.Fatalf("first piece moved off its point: %d/%v, want cob piece 2", got, ok)
	}
}

// cormatShape gives a fixture carrier the shape CORMAT's own 3DO draws: the
// root hangs four arms with thrusters, two cargo doors, the numbered `link1`
// hardpoints its script lifts pieces onto, the `r1` points that sit above the
// fuselage, and the bare `link` its `QueryTransport` names.
func cormatShape(u *units.Unit, links int) int {
	pieces := []model.Piece{{Name: "base", Parent: -1}}
	children := make([]int, 0, 16)
	for i := 0; i < links; i++ {
		idx := len(pieces)
		pieces = append(pieces, model.Piece{Name: "link" + string(rune('1'+i)), Parent: 0})
		children = append(children, idx)
	}
	for i := 0; i < 2; i++ {
		idx := len(pieces)
		pieces = append(pieces, model.Piece{Name: "r" + string(rune('1'+i)), Parent: 0})
		children = append(children, idx)
	}
	idx := len(pieces)
	pieces = append(pieces, model.Piece{Name: "door1", Parent: 0})
	children = append(children, idx)
	arm := len(pieces)
	pieces = append(pieces, model.Piece{Name: "arm1", Parent: 0})
	thrust := len(pieces)
	pieces = append(pieces, model.Piece{Name: "thrust1", Parent: arm})
	pieces[arm].Children = []int{thrust}
	children = append(children, arm)
	bare := len(pieces)
	pieces = append(pieces, model.Piece{Name: "link", Parent: 0})
	children = append(children, bare)
	pieces[0].Children = children
	pieceMap := make([]int, len(pieces))
	for i := range pieceMap {
		pieceMap[i] = i
	}
	u.ScriptState = &units.ScriptState{Binding: &cob.Binding{
		Program:  &cob.Program{Scripts: map[string]int{"Create": 0}},
		Model:    &model.Model{Pieces: pieces, Root: 0},
		PieceMap: pieceMap,
		VM:       &cob.VM{Pieces: make([]model.PieceState, len(pieceMap))},
	}}
	return bare
}

// TestABareLinkNamesItsOwnRun pins CORMAT's own answer: `QueryTransport` names
// the bare `link`, and the numbered `link1`..`link3` beside it carry that very
// name, so they are the run -- the bare point itself is not in it, because the
// hull's script lifts every piece to a numbered point and never leaves one on
// the bare `link`. The roof points (`r1`, `r2`) and the cargo door are not part
// of it: `door1` and `r1` do not read as `link<digits>`.
func TestABareLinkNamesItsOwnRun(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	bare := cormatShape(carrier, 3)
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, bare, 0) {
		t.Fatal("fixture attach failed")
	}
	ox, oz := world.CellToWorld(12), world.CellToWorld(12)
	other, err := w.Create(cargo.Def, 0, ox, sys.Terrain.HeightAt(ox, oz), oz)
	if err != nil {
		t.Fatalf("create second cargo: %v", err)
	}
	if !AttachCargoMode(w, carrier.Handle, other, bare, 0) {
		t.Fatal("second fixture attach failed")
	}
	second := w.Unit(other)
	if got, ok := sys.transportHoldPiece(carrier, cargo, bare); !ok || got != 1 {
		t.Fatalf("first piece off the numbered run: %d/%v, want cob piece 1 (link1)", got, ok)
	}
	if got, ok := sys.transportHoldPiece(carrier, second, bare); !ok || got != 2 {
		t.Fatalf("second piece landed outside the numbered run: %d/%v, want cob piece 2 (link2)", got, ok)
	}
}

// TestANamedRunSpreads pins the other side: a carrier whose answer already is
// one of a named run hands the later pieces to that run, in model order.
func TestANamedRunSpreads(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	cormatShape(carrier, 3)
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, 2, 0) {
		t.Fatal("fixture attach failed")
	}
	ox, oz := world.CellToWorld(12), world.CellToWorld(12)
	other, err := w.Create(cargo.Def, 0, ox, sys.Terrain.HeightAt(ox, oz), oz)
	if err != nil {
		t.Fatalf("create second cargo: %v", err)
	}
	if !AttachCargoMode(w, carrier.Handle, other, 2, 0) {
		t.Fatal("second fixture attach failed")
	}
	second := w.Unit(other)
	// slot 0 is the base point itself, so the first piece stays on it.
	if got, ok := sys.transportHoldPiece(carrier, cargo, 2); !ok || got != 2 {
		t.Fatalf("first piece off its point: %d/%v, want cob piece 2", got, ok)
	}
	// The second piece must come from the named run (link1..link3), never from
	// `r1`, `r2` or `door1`.
	if got, ok := sys.transportHoldPiece(carrier, second, 2); !ok || got < 1 || got > 3 {
		t.Fatalf("second piece landed outside the named run: %d/%v", got, ok)
	}
}

// TestARunLowersEachPieceIntoTheBelly pins the half the hull's script used to
// do: CORMAT attaches to `linkN` and then runs `move linkN to y-axis 0 - h`,
// `h = get UNIT_HEIGHT` (scripts/cormat.bos, LoadInUnit). `get UNIT_HEIGHT` is
// the definition's model bounding-box maximum Y [04 R-MOV-03 §5], which the
// engine keeps as `ModelTopFixed`, so every piece on such a run hangs one
// model height BELOW the point instead of standing on the hull's plane.
func TestARunLowersEachPieceIntoTheBelly(t *testing.T) {
	sys, w, carrier, cargo, _, _ := transportFixture(t)
	// The lowering belongs to the fast hand-load branch; retail composes every
	// piece on the hull's plane as upstream always did.
	sys.TransportFast = true
	bare := cormatShape(carrier, 3)
	if cargo.Def == nil {
		t.Skip("fixture cargo has no definition")
	}
	cargo.Def.ModelTopFixed = 32768 // half a world unit of model top
	if !AttachCargoMode(w, carrier.Handle, cargo.Handle, bare, 0) {
		t.Fatal("fixture attach failed")
	}
	sys.syncCarriedUnit(w, cargo)
	want := carrier.Y.Sub(numeric.Fixed(cargo.Def.ModelTopFixed))
	if cargo.Y != want {
		t.Fatalf("piece hangs at y=%d, want %d (one model height below the point)", cargo.Y, want)
	}

	// A hull with no run (CORVALK's single leaf `link`) keeps the recorded
	// point on the hull's plane: no script lowers it there.
	sys2, w2, carrier2, cargo2, _, _ := transportFixture(t)
	sys2.TransportFast = true
	hullWithArms(carrier2)
	if cargo2.Def == nil {
		t.Skip("fixture cargo has no definition")
	}
	cargo2.Def.ModelTopFixed = 32768
	if !AttachCargoMode(w2, carrier2.Handle, cargo2.Handle, 9, 0) {
		t.Fatal("second attach failed")
	}
	sys2.syncCarriedUnit(w2, cargo2)
	if cargo2.Y != carrier2.Y {
		t.Fatalf("a single point lowered its piece to y=%d, want the hull plane %d", cargo2.Y, carrier2.Y)
	}
}
