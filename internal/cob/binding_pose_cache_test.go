package cob

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/model"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// poseFixture is a four-piece model with a three-node chain (root 0 → turret 1
// → barrel 2), a sibling under the root (3) and a model node no script piece
// owns (4, hanging off the barrel). The COB map crosses the model order and
// claims model piece 0 twice, so the inverse map's "last owner wins" rule and
// the chain-only remap both have to match the full remap.
func poseFixture() *Binding {
	mdl := &model.Model{
		Root: 0,
		Pieces: []model.Piece{
			{Name: "base", Parent: -1, Children: []int{1, 3}},
			{Name: "turret", Parent: 0, Children: []int{2}},
			{Name: "barrel", Parent: 1, Children: []int{4}, Translate: [3]numeric.Fixed{
				numeric.FixedFromInt(-3), numeric.FixedFromInt(2), numeric.FixedFromInt(-14),
			}},
			{Name: "sleeve", Parent: 0, Translate: [3]numeric.Fixed{
				numeric.FixedFromInt(5), numeric.FixedFromInt(1), numeric.FixedFromInt(-2),
			}},
			{Name: "flash", Parent: 2, Translate: [3]numeric.Fixed{
				numeric.FixedFromInt(0), numeric.FixedFromInt(0), numeric.FixedFromInt(-6),
			}},
		},
	}
	vm := &VM{Pieces: make([]model.PieceState, 5)}
	return &Binding{Model: mdl, VM: vm, PieceMap: []int{2, 1, 3, 0, 0}}
}

// referenceOffset is the pre-memo composition: clear the buffer, remap every
// COB piece by index order, fold the root angles and compose. ComposePiece must
// agree with it on every piece, pose and orientation [03 §2.4] C21.
func referenceOffset(b *Binding, modelPiece int, heading, pitch, bank uint16) [3]numeric.Fixed {
	states := make([]model.PieceState, len(b.Model.Pieces))
	for cobIndex, modelIndex := range b.PieceMap {
		if cobIndex < len(b.VM.Pieces) && modelIndex >= 0 && modelIndex < len(states) {
			states[modelIndex] = b.VM.Pieces[cobIndex]
		}
	}
	model.FoldRootAngles(states, b.Model.Root, heading, pitch, bank)
	var xform model.Transform
	var scratch model.ComposeScratch
	xform = model.ComposeInto(b.Model, states, modelPiece, xform, &scratch)
	return xform.WorldOffset()
}

// TestComposePieceMatchesTheFullRemap locks the chain-only rewrite against the
// composition it replaced. Pieces outside the queried chain carry stale words in
// the reused buffer, so a read of a different chain — longer, shorter, or one
// that branches — is where an over-eager assumption would show up.
func TestComposePieceMatchesTheFullRemap(t *testing.T) {
	b := poseFixture()
	b.VM.setPieceAngle(1, model.AxisY, 0x1200)
	b.VM.setPieceAngle(2, model.AxisX, 0x0400)
	b.VM.setPieceTrans(3, model.AxisZ, numeric.FixedFromInt(-7))
	b.VM.setPieceTrans(0, model.AxisY, numeric.FixedFromInt(3))

	orientations := [][3]uint16{{0, 0, 0}, {0x4000, 0, 0}, {0x8000, 0x0100, 0x2000}, {0x1234, 0xf000, 0x0800}}
	// Query order deliberately walks the model backwards: the last read fills
	// the buffer for the next one.
	for _, o := range orientations {
		for piece := len(b.Model.Pieces) - 1; piece >= 0; piece-- {
			got, ok := b.ComposePiece(piece, o[0], o[1], o[2])
			if !ok {
				t.Fatalf("piece %d declined", piece)
			}
			want := referenceOffset(b, b.PieceMap[piece], o[0], o[1], o[2])
			if got != want {
				t.Fatalf("piece %d at %v = %v, want %v", piece, o, got, want)
			}
		}
	}

	// Model node 4 is owned by COB piece 0 through the duplicate claim, so its
	// chain must read that word rather than a zero state.
	if _, ok := b.ComposePiece(0, 0, 0, 0); !ok {
		t.Fatal("duplicate owner declined")
	}
}

// TestComposePieceMemoFollowsTheChainWords pins the memo wiring: a read fills
// the slot with the chain words it read, a repetition answers from it, and any
// piece-word change — including a direct write to the exported VM.Pieces, which
// the C27.1 admission test performs — recomposes at the new state.
func TestComposePieceMemoFollowsTheChainWords(t *testing.T) {
	b := poseFixture()
	b.VM.setPieceAngle(1, model.AxisY, 0x1000)

	first, ok := b.ComposePiece(0, 0, 0, 0)
	if !ok {
		t.Fatal("piece declined")
	}
	if memo := b.poseCache[0]; !memo.stored || len(memo.chain) == 0 {
		t.Fatalf("read left no memo: %+v", memo)
	}
	if again, ok := b.ComposePiece(0, 0, 0, 0); !ok || again != first {
		t.Fatalf("second read = %v, want %v", again, first)
	}

	// A direct word write is not observable through any revision counter, so
	// the memo has to compare the words it stored against the live chain.
	b.VM.Pieces[1].Trans = [3]numeric.Fixed{numeric.FixedFromInt(4), 0, numeric.FixedFromInt(-9)}
	want := referenceOffset(b, b.PieceMap[0], 0, 0, 0)
	if got, ok := b.ComposePiece(0, 0, 0, 0); !ok || got != want {
		t.Fatalf("after a direct translation = %v, want %v", got, want)
	}

	// Orientation is part of the key even at an unchanged pose.
	for _, o := range [][3]uint16{{0x4000, 0, 0}, {0, 0x0200, 0}, {0, 0, 0x1000}} {
		want := referenceOffset(b, b.PieceMap[0], o[0], o[1], o[2])
		if got, ok := b.ComposePiece(0, o[0], o[1], o[2]); !ok || got != want {
			t.Fatalf("at orientation %v = %v, want %v", o, got, want)
		}
	}
}
