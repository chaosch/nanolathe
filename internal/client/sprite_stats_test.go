package client

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

func spriteLookFixture() *frame.UnitView {
	return &frame.UnitView{
		InstanceID: 7,
		Model:      "ARMBATS",
		Heading:    1024,
		OwnerColor: 2,
		Pieces: []frame.PieceView{
			{Index: 0, RotX: 10, RotY: 20, RotZ: 30},
			{Index: 1, RotX: 40, RotY: 50, RotZ: 60, Tx: numeric.Fixed(3)},
		},
	}
}

// TestSpritePoseHashSeparatesPoses pins that a pose change moves the hash and
// an identical pose does not.
func TestSpritePoseHashSeparatesPoses(t *testing.T) {
	a := spriteLookFixture()
	b := spriteLookFixture()
	if spritePoseHash(a) != spritePoseHash(b) {
		t.Fatalf("identical poses hashed apart")
	}
	b.Pieces[1].RotX++
	if spritePoseHash(a) == spritePoseHash(b) {
		t.Fatalf("a rotated piece kept the same hash")
	}
	b.Pieces[1].Hidden = true
	if spritePoseHash(a) == spritePoseHash(b) {
		t.Fatalf("a hidden piece kept the same hash")
	}
}

// TestSpriteCensusCountsDistinctLooks pins the two dimensions the bake needs:
// repeats inside one frame collapse, and a second frame adds its own units.
func TestSpriteCensusCountsDistinctLooks(t *testing.T) {
	var r spriteCensus
	r.checked, r.on = true, true
	r.init()

	u := spriteLookFixture()
	r.beginFrame(1)
	r.record(u)
	r.record(u) // same instance, same frame: one look, one unit
	r.beginFrame(2)
	v := spriteLookFixture()
	v.InstanceID = 8
	v.Heading = 512 // a different orientation is a different look
	r.record(v)

	if r.frames != 2 {
		t.Fatalf("frames=%d want 2", r.frames)
	}
	if r.units != 2 {
		t.Fatalf("units=%d want 2", r.units)
	}
	if len(r.looks) != 2 {
		t.Fatalf("looks=%d want 2", len(r.looks))
	}
	if got := r.models["ARMBATS"]; len(got) != 2 {
		t.Fatalf("ARMBATS looks=%d want 2", len(got))
	}
	if got := r.poses["ARMBATS"]; len(got) != 1 {
		t.Fatalf("ARMBATS poses=%d want 1 (the heading change is not a pose)", len(got))
	}
}
