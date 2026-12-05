package cob

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/model"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// The authored (file-space) mounting point the three locator tests share, one
// per consuming package. [03 §2.4] C20's load-time half-turn negates the first
// and third coordinate of every parent translation, so an authored
// `(ax, ay, az)` is stored as `(−ax, ay, −az)`; the locator then negates the
// composed Z once on output, and the world offset is `(−ax, ay, +az)`
// [03 R-RAST-01 §8].
const (
	locatorAuthoredX = 2
	locatorAuthoredY = 1
	locatorAuthoredZ = 30
)

// locatorFixture is a two-piece model whose leaf carries the authored mount
// above, plus a binding whose COB index 0 maps to that leaf. The COB and model
// piece orders deliberately differ so the test cannot pass by reading the
// wrong index.
func locatorFixture() *Binding {
	mdl := &model.Model{
		Root: 0,
		Pieces: []model.Piece{
			{Name: "base", Parent: -1, Children: []int{1}},
			{Name: "flare", Parent: 0, Translate: [3]numeric.Fixed{
				numeric.FixedFromInt(-locatorAuthoredX),
				numeric.FixedFromInt(locatorAuthoredY),
				numeric.FixedFromInt(-locatorAuthoredZ),
			}},
		},
	}
	vm := &VM{Pieces: make([]model.PieceState, 2)}
	return &Binding{Model: mdl, VM: vm, PieceMap: []int{1, 0}}
}

// TestComposePieceReturnsTheLocatorWorldOffset locks [03 R-RAST-01 §8]:
// ComposePiece is retail's piece locator, and what it returns is the WORLD
// offset — the model-space composition with Z negated once, on output. A piece
// authored at `(ax, ay, az)` on a unit at heading 0 — which faces world −Z
// [04 R-MOV-01 §4] — is `unit + (−ax, ay, +az)`: the authored X mirrored, the
// authored Z kept.
//
// The negation belongs here and nowhere else. Every consumer that forms a
// world point adds this triple with no further sign change, so a second
// negation at a call site would cancel this one and put a forward-mounted
// muzzle, spray source or build plate the same distance BEHIND the unit.
func TestComposePieceReturnsTheLocatorWorldOffset(t *testing.T) {
	b := locatorFixture()

	got, ok := b.ComposePiece(0, 0, 0, 0)
	if !ok {
		t.Fatal("locator declined a mapped piece")
	}
	want := [3]numeric.Fixed{
		numeric.FixedFromInt(-locatorAuthoredX),
		numeric.FixedFromInt(locatorAuthoredY),
		numeric.FixedFromInt(locatorAuthoredZ),
	}
	if got != want {
		t.Fatalf("locator offset at heading 0 = %v, want %v: authored (%d,%d,%d) is world (−ax, ay, +az) [03 R-RAST-01 §8]",
			got, want, locatorAuthoredX, locatorAuthoredY, locatorAuthoredZ)
	}

	// The mirror is applied AFTER the whole chain, the unit's own heading
	// included — never inside the composition. A half turn reverses the
	// composition's X and Z, so both the world X and the world Z reverse with
	// it [03 R-RAST-01 §8] step 2.
	half, ok := b.ComposePiece(0, 0x8000, 0, 0)
	if !ok {
		t.Fatal("locator declined a mapped piece at heading 0x8000")
	}
	if half[0] != numeric.FixedFromInt(locatorAuthoredX) || half[1] != numeric.FixedFromInt(locatorAuthoredY) || half[2] != numeric.FixedFromInt(-locatorAuthoredZ) {
		t.Fatalf("locator offset at heading 0x8000 = %v, want [%d %d %d]: the fold rotates, the mirror follows it",
			half, numeric.FixedFromInt(locatorAuthoredX), numeric.FixedFromInt(locatorAuthoredY), numeric.FixedFromInt(-locatorAuthoredZ))
	}
}

// referenceComposePiece is the pre-memo composition: every piece of the unit
// copied into model order, the root folded, then a fresh chain walk. It exists
// so the locator's reuse can be held to the value the full composition gives,
// not to the value the last answer happened to hold.
func referenceComposePiece(b *Binding, cobPiece int, heading, pitch, bank uint16) [3]numeric.Fixed {
	modelPiece := b.PieceMap[cobPiece]
	states := make([]model.PieceState, len(b.Model.Pieces))
	for cobIndex, modelIndex := range b.PieceMap {
		if cobIndex < len(b.VM.Pieces) && modelIndex >= 0 && modelIndex < len(states) {
			states[modelIndex] = b.VM.Pieces[cobIndex]
		}
	}
	model.FoldRootAngles(states, b.Model.Root, heading, pitch, bank)
	var scratch model.ComposeScratch
	return model.ComposeInto(b.Model, states, modelPiece, model.Transform{}, &scratch).WorldOffset()
}

// TestComposePieceReuseStaysExact holds the locator's one-entry reuse to the
// full composition across repeated queries and across writes that happen
// between them. A piece word written by anything other than the script
// setters must still reach the answer: the reuse compares the words it read,
// it does not trust a counter to have seen the write.
func TestComposePieceReuseStaysExact(t *testing.T) {
	mdl := &model.Model{
		Root: 0,
		Pieces: []model.Piece{
			{Name: "base", Parent: -1, Children: []int{1}},
			{Name: "arm", Parent: 0, Children: []int{2}, Translate: [3]numeric.Fixed{numeric.FixedFromInt(-1), numeric.FixedFromInt(2), numeric.FixedFromInt(-3)}},
			{Name: "tip", Parent: 1, Translate: [3]numeric.Fixed{numeric.FixedFromInt(-4), numeric.FixedFromInt(5), numeric.FixedFromInt(-6)}},
		},
	}
	vm := &VM{Pieces: make([]model.PieceState, 3)}
	// COB order deliberately disagrees with model order.
	b := &Binding{Model: mdl, VM: vm, PieceMap: []int{2, 1, 0}}

	check := func(label string, heading, pitch, bank uint16) {
		t.Helper()
		got, ok := b.ComposePiece(0, heading, pitch, bank)
		if !ok {
			t.Fatalf("%s: locator declined a mapped piece", label)
		}
		if want := referenceComposePiece(b, 0, heading, pitch, bank); got != want {
			t.Fatalf("%s: reused offset = %v, want the composed offset %v", label, got, want)
		}
	}

	check("first query", 0, 0, 0)
	check("repeat query", 0, 0, 0) // the memo answers this one
	vm.Pieces[1].RotY = 0x2000     // direct write: the setters never see it
	check("after an arm turn", 0, 0, 0)
	vm.Pieces[2].Trans[0] = numeric.FixedFromInt(9)
	check("after a tip slide", 0, 0, 0)
	check("after the unit turns", 0x4000, 0x1000, 0)
	vm.Pieces[0].RotZ = 0x0800 // the root's own contribution, not the fold's
	check("after a root turn", 0x4000, 0x1000, 0)
}
