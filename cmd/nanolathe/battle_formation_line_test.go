package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

func TestFormationLineClickReselectsTheGroup(t *testing.T) {
	b, cl, _, builder := resourceFixture(t, false)
	def := b.cat.Units["armcons"]
	handles := []pool.Handle{builder}
	for i := 0; i < 2; i++ {
		h, err := b.sess.Units.Create(def, 0, numeric.FixedFromInt(int64(180+i*40)), 0, 160<<16)
		if err != nil {
			t.Fatal(err)
		}
		handles = append(handles, h)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionReplace, Selection: session.HumanSelectionCommand{Handles: handles}}); err != nil {
		t.Fatal(err)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	b.battleState().SetLatch(input.LatchAttack)
	dragInput(b, cl, 300, 200, input.MouseButtonLeft, "press", input.Modifiers{})
	dragInput(b, cl, 300, 300, input.MouseButtonLeft, "held", input.Modifiers{})
	dragInput(b, cl, 400, 300, input.MouseButtonLeft, "release", input.Modifiers{})
	if len(b.formations) != 1 {
		t.Fatalf("kept %d lines, want the one just drawn", len(b.formations))
	}
	// Click a point that lies exactly on the kept line.
	// Let the march actually start, the way a player who drew the line and then
	// clicked it would see the world.
	for i := 0; i < 4; i++ {
		b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	}
	mid := b.dragProject(cl, dragGroundPosition(cl, b.formations[0].path[len(b.formations[0].path)/2]))
	x, y := int32(mid.X), int32(mid.Y)
	// Clear the selection so the assertion cannot pass on the old one.
	_ = b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionClear})
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	// A hand that wobbles off the press point must still be the line's click,
	// not an empty selection box: the press already took the gesture.
	dragInput(b, cl, x, y, input.MouseButtonLeft, "press", input.Modifiers{})
	dragInput(b, cl, x+40, y+40, input.MouseButtonLeft, "held", input.Modifiers{})
	dragInput(b, cl, x+40, y+40, input.MouseButtonLeft, "release", input.Modifiers{})
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	f, ok := b.currentSnapshot()
	if !ok {
		t.Fatal("no snapshot")
	}
	if len(f.Selection.Handles) != len(handles) {
		t.Fatalf("selection %v, want the line's own group %v", f.Selection.Handles, handles)
	}
}

// The kept line is a ground decal: it no longer arms the world overlay, which
// exists for gesture-time marks, so a frame that only has a line to show pays
// nothing for the overlay and the line is painted by the terrain pass.
func TestFormationLineIsAGroundDecal(t *testing.T) {
	b, cl, _, builder := resourceFixture(t, false)
	def := b.cat.Units["armcons"]
	if _, err := b.sess.Units.Create(def, 0, 200<<16, 0, 160<<16); err != nil {
		t.Fatal(err)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionReplace, Selection: session.HumanSelectionCommand{Handles: []pool.Handle{builder}}}); err != nil {
		t.Fatal(err)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	b.battleState().SetLatch(input.LatchAttack)
	dragInput(b, cl, 300, 200, input.MouseButtonLeft, "press", input.Modifiers{})
	dragInput(b, cl, 300, 300, input.MouseButtonLeft, "held", input.Modifiers{})
	dragInput(b, cl, 400, 300, input.MouseButtonLeft, "release", input.Modifiers{})
	if len(b.formations) != 1 {
		t.Fatalf("kept %d lines, want the one just drawn", len(b.formations))
	}
	if b.worldOverlayArmed(nil) {
		t.Fatal("the kept line still arms the world overlay")
	}
	// Painting it is the terrain pass's job and must not depend on the overlay
	// being open.
	b.drawFormationLine(cl)
}

// The click that takes a drawn command back takes its line too: the line glows
// while the committed selection is its own units, and any other selection —
// here a clear, then one unit — puts the glow out.
func TestFormationLineClickHighlightsTheCommand(t *testing.T) {
	b, cl, _, builder := resourceFixture(t, false)
	def := b.cat.Units["armcons"]
	handles := []pool.Handle{builder}
	other, err := b.sess.Units.Create(def, b.sess.LocalOwner, 220<<16, 0, 170<<16)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.sess.Units.Create(def, 0, 240<<16, 0, 170<<16); err != nil {
		t.Fatal(err)
	}
	handles = append(handles, other)
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionReplace, Selection: session.HumanSelectionCommand{Handles: handles}}); err != nil {
		t.Fatal(err)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	b.battleState().SetLatch(input.LatchAttack)
	dragInput(b, cl, 300, 200, input.MouseButtonLeft, "press", input.Modifiers{})
	dragInput(b, cl, 300, 300, input.MouseButtonLeft, "held", input.Modifiers{})
	dragInput(b, cl, 400, 300, input.MouseButtonLeft, "release", input.Modifiers{})
	if len(b.formations) != 1 {
		t.Fatalf("kept %d lines, want the one just drawn", len(b.formations))
	}
	mid := b.dragProject(cl, dragGroundPosition(cl, b.formations[0].path[len(b.formations[0].path)/2]))
	x, y := int32(mid.X), int32(mid.Y)
	_ = b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionClear})
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	dragInput(b, cl, x, y, input.MouseButtonLeft, "press", input.Modifiers{})
	dragInput(b, cl, x, y, input.MouseButtonLeft, "release", input.Modifiers{})
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	b.pruneFormationLine()
	if len(b.formations) != 1 {
		t.Fatal("the click kept no line")
	}
	if !b.formations[0].hot {
		t.Fatal("the line did not glow under its own selection")
	}
	if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionReplace, Selection: session.HumanSelectionCommand{Handles: []pool.Handle{other}}}); err != nil {
		t.Fatal(err)
	}
	b.sess.Step(b.sess.Clock.ScaledAnchor + 1)
	b.pruneFormationLine()
	if len(b.formations) != 0 && b.formations[0].hot {
		t.Fatal("another selection left the line glowing")
	}
}

// Every drawn command keeps its own line: a second attack drag is a second
// command, and the first one's shape stays on the map with the units still
// marching it.
func TestFormationLinesAreIndependentCommands(t *testing.T) {
	b, cl, _, builder := resourceFixture(t, false)
	def := b.cat.Units["armcons"]
	other, err := b.sess.Units.Create(def, b.sess.LocalOwner, 220<<16, 0, 170<<16)
	if err != nil {
		t.Fatal(err)
	}
	tick := b.sess.Clock.ScaledAnchor
	advance := func() {
		tick++
		b.sess.Step(tick)
	}
	draw := func(handles []pool.Handle, y0, y1 int32) {
		if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionReplace, Selection: session.HumanSelectionCommand{Handles: handles}}); err != nil {
			t.Fatal(err)
		}
		advance()
		advance()
		if f, ok := b.currentSnapshot(); !ok || len(f.Selection.Handles) != len(handles) {
			t.Fatalf("selection %v, want %v", f.Selection.Handles, handles)
		}
		b.battleState().SetLatch(input.LatchAttack)
		dragInput(b, cl, 300, y0, input.MouseButtonLeft, "press", input.Modifiers{})
		dragInput(b, cl, 300, y1, input.MouseButtonLeft, "held", input.Modifiers{})
		dragInput(b, cl, 400, y1, input.MouseButtonLeft, "release", input.Modifiers{})
		advance()
	}
	draw([]pool.Handle{builder}, 200, 300)
	if len(b.formations) != 1 {
		t.Fatalf("first command kept %d lines", len(b.formations))
	}
	first := b.formations[0]
	draw([]pool.Handle{other}, 300, 400)
	if len(b.formations) != 2 {
		t.Fatalf("second command kept %d lines, want the first one untouched", len(b.formations))
	}
	if b.formations[0] != first {
		t.Fatal("the second command replaced the first line")
	}
	if len(first.actors) != 1 || first.actors[0] != builder {
		t.Fatalf("first line's units changed: %v", first.actors)
	}
	if !b.sess.FormationMarchActive(builder) || !b.sess.FormationMarchActive(other) {
		t.Fatalf("both units should still be marching: builder=%v other=%v",
			b.sess.FormationMarchActive(builder), b.sess.FormationMarchActive(other))
	}
	b.pruneFormationLine()
	if len(b.formations) != 2 {
		t.Fatalf("pruning dropped a line that is still running: %d", len(b.formations))
	}
	// An empty line leaves on its own; the other two are not its business.
	b.formations = append(b.formations, &formationLine{path: []dragPoint{{x: 0, z: 0}, {x: 8, z: 8}}, actors: []pool.Handle{pool.Handle(0xFFFF)}})
	b.pruneFormationLine()
	if len(b.formations) != 2 {
		t.Fatalf("a dead line took live ones with it: %d", len(b.formations))
	}
}

// A line belongs to the group it was drawn for, so drawing again for the same
// group replaces its own line instead of stacking a second one: the group has
// one command on the map, the latest.
func TestFormationLineFollowsItsGroupNotTheGesture(t *testing.T) {
	b, cl, _, builder := resourceFixture(t, false)
	tick := b.sess.Clock.ScaledAnchor
	advance := func() {
		tick++
		b.sess.Step(tick)
	}
	draw := func(y0, y1 int32) {
		b.battleState().SetLatch(input.LatchAttack)
		dragInput(b, cl, 300, y0, input.MouseButtonLeft, "press", input.Modifiers{})
		dragInput(b, cl, 300, y1, input.MouseButtonLeft, "held", input.Modifiers{})
		dragInput(b, cl, 400, y1, input.MouseButtonLeft, "release", input.Modifiers{})
		advance()
	}
	if err := b.enqueueSelectionCommand(session.HumanCommand{Kind: session.HumanSelectionReplace, Selection: session.HumanSelectionCommand{Handles: []pool.Handle{builder}}}); err != nil {
		t.Fatal(err)
	}
	advance()
	advance()
	draw(200, 250)
	if len(b.formations) != 1 {
		t.Fatalf("first drawing kept %d lines", len(b.formations))
	}
	firstPath := b.formations[0].path[len(b.formations[0].path)-1]
	draw(300, 380)
	if len(b.formations) != 1 {
		t.Fatalf("the same group's second drawing stacked %d lines", len(b.formations))
	}
	lastPath := b.formations[0].path[len(b.formations[0].path)-1]
	if lastPath == firstPath {
		t.Fatal("the group kept the old line instead of the one just drawn")
	}
	if len(b.formations[0].actors) != 1 || b.formations[0].actors[0] != builder {
		t.Fatalf("line belongs to %v, want the group", b.formations[0].actors)
	}
}
