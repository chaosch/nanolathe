package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/economy"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TestApplyInkPublishesTheStroke locks the layer's contract: an admitted
// annotation becomes one published stroke with its owner, mode, points and
// settlement tick, and a point keeps its world position.
func TestApplyInkPublishesTheStroke(t *testing.T) {
	s := &Session{}
	s.applyInk(HumanInkCommand{Mode: InkStroke, Points: []CommandPoint{{X: 1, Y: 2, Z: 3}, {X: 4, Y: 5, Z: 6}}}, 2, 40)

	ink := s.inkFrameStatus(41)
	if len(ink) != 1 {
		t.Fatalf("published %d strokes, want 1", len(ink))
	}
	got := ink[0]
	if got.Owner != 2 || got.Mode != InkStroke || got.Tick != 40 {
		t.Fatalf("stroke %+v, want owner 2, a stroke, tick 40", got)
	}
	if len(got.Points) != 2 || got.Points[1].X != 4 || got.Points[1].Y != 5 || got.Points[1].Z != 6 {
		t.Fatalf("points %+v, want the two captured positions", got.Points)
	}
}

// TestApplyInkTextPublishesTheLabel: an admitted line becomes one annotation
// carrying its text, its point and the drawing seat, and shares the layer's
// identity space with the drawn strokes.
func TestApplyInkTextPublishesTheLabel(t *testing.T) {
	s := &Session{}
	s.applyInk(HumanInkCommand{Mode: InkDot, Points: []CommandPoint{{}}}, 1, 10)
	s.applyInkText(HumanInkTextCommand{Point: CommandPoint{X: 7, Z: -7}, Text: "开工"}, 2, 11)
	got := s.inkFrameStatus(12)
	if len(got) != 2 {
		t.Fatalf("published %d annotations, want 2", len(got))
	}
	label := got[1]
	if label.Mode != InkText || label.Text != "开工" || label.Owner != 2 || label.Tick != 11 {
		t.Fatalf("label %+v, want the seat's text at tick 11", label)
	}
	if len(label.Points) != 1 || label.Points[0].X != 7 || label.Points[0].Z != -7 {
		t.Fatalf("label point %+v, want the recorded one", label.Points)
	}
	if label.ID <= got[0].ID {
		t.Fatalf("label identity %d after %d, want the layer's next", label.ID, got[0].ID)
	}
	// The eraser names a label the same way it names a stroke.
	s.eraseInk(HumanInkEraseCommand{Owner: 2, ID: label.ID}, 2, 13)
	if rest := s.inkFrameStatus(13); len(rest) != 1 || rest[0].Mode != InkDot {
		t.Fatalf("layer %+v after erasing the label", rest)
	}
}

// TestApplyInkTextRejectsEmptyAndOverlong: the layer never takes a blank line
// or one past the wire's limit, so every published label can be encoded.
func TestApplyInkTextRejectsEmptyAndOverlong(t *testing.T) {
	s := &Session{}
	s.applyInkText(HumanInkTextCommand{Text: ""}, 1, 1)
	long := make([]byte, seatMaxInkTextBytes+1)
	for i := range long {
		long[i] = 'a'
	}
	s.applyInkText(HumanInkTextCommand{Text: string(long)}, 1, 1)
	if got := s.inkFrameStatus(1); len(got) != 0 {
		t.Fatalf("layer took %+v", got)
	}
}

// TestInkStrokesStayUntilErased: an annotation has no life of its own; it
// leaves the layer only when the eraser names it or the bound pushes it out.
func TestInkStrokesStayUntilErased(t *testing.T) {
	s := &Session{}
	s.applyInk(HumanInkCommand{Mode: InkDot, Points: []CommandPoint{{}}}, 1, 10)
	if got := s.inkFrameStatus(10 + 60*60*30); len(got) != 1 {
		t.Fatalf("published %d strokes an hour later, want 1", len(got))
	}
}

// TestInkStrokeIdentityIsCounted: every stroke gets the layer's next identity,
// the eraser's other half.
func TestInkStrokeIdentityIsCounted(t *testing.T) {
	s := &Session{}
	s.applyInk(HumanInkCommand{Mode: InkDot, Points: []CommandPoint{{}}}, 1, 10)
	s.applyInk(HumanInkCommand{Mode: InkDot, Points: []CommandPoint{{}}}, 1, 10)
	got := s.inkFrameStatus(10)
	if len(got) != 2 || got[0].ID == 0 || got[1].ID <= got[0].ID {
		t.Fatalf("identities %d then %d, want increasing non-zero", got[0].ID, got[1].ID)
	}
}

// TestEraseInkRemovesTheNamedStroke: a seat erases its own and its allies'
// strokes by (owner, id) and nothing else.
func TestEraseInkRemovesTheNamedStroke(t *testing.T) {
	s := &Session{Econ: &economy.Service{}}
	s.Econ.Players[1].Allies[2] = true
	s.applyInk(HumanInkCommand{Mode: InkDot, Points: []CommandPoint{{}}}, 1, 10)
	s.applyInk(HumanInkCommand{Mode: InkDot, Points: []CommandPoint{{}}}, 1, 10)
	id := s.inkFrameStatus(10)[0].ID

	// A stranger's erase is refused.
	s.eraseInk(HumanInkEraseCommand{Owner: 1, ID: id}, 3, 11)
	if len(s.inkFrameStatus(11)) != 2 {
		t.Fatal("a stranger erased an allied stroke")
	}
	// The owner's own erase removes exactly the named stroke.
	s.eraseInk(HumanInkEraseCommand{Owner: 1, ID: id}, 1, 11)
	if got := s.inkFrameStatus(11); len(got) != 1 || got[0].ID == id {
		t.Fatalf("layer %+v, want the older stroke gone", got)
	}
	// An ally erases the remaining one too.
	rest := s.inkFrameStatus(12)
	s.eraseInk(HumanInkEraseCommand{Owner: 1, ID: rest[0].ID}, 2, 12)
	if got := s.inkFrameStatus(12); len(got) != 0 {
		t.Fatalf("layer %+v after an ally's erase, want empty", got)
	}
}

// TestInkLayerIsBounded: the oldest stroke goes once the layer is full.
func TestInkLayerIsBounded(t *testing.T) {
	s := &Session{}
	for i := 0; i < inkMaxStrokes+8; i++ {
		s.applyInk(HumanInkCommand{Mode: InkDot, Points: []CommandPoint{{X: numeric.Fixed(i)}}}, 1, 1)
	}
	got := s.inkFrameStatus(1)
	if len(got) != inkMaxStrokes {
		t.Fatalf("layer holds %d strokes, want %d", len(got), inkMaxStrokes)
	}
	if got[0].Points[0].X != 8 {
		t.Fatalf("oldest kept stroke starts at %d, want the ninth", got[0].Points[0].X)
	}
}

// TestInkVisibleToFollowsTheAllianceRow: a stroke is shown to its owner and to
// the seats the owner's row declares allied, and to nobody else.
func TestInkVisibleToFollowsTheAllianceRow(t *testing.T) {
	s := &Session{Econ: &economy.Service{}}
	s.Econ.Players[1].Allies[2] = true

	if !s.InkVisibleTo(1, 1) {
		t.Fatal("a slot cannot see its own stroke")
	}
	if !s.InkVisibleTo(1, 2) {
		t.Fatal("an ally cannot see the stroke")
	}
	if s.InkVisibleTo(1, 3) {
		t.Fatal("a stranger sees the stroke")
	}
	// A camera outside the seat table — a film, a replay spectator — sees
	// every stroke; that is how a recording shows allied annotations.
	if !s.InkVisibleTo(1, 255) {
		t.Fatal("an unseated camera cannot see the stroke")
	}
}
