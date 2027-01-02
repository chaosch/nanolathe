package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// TestClearBoxFeaturesTearsDownWhatTheBoxCovers is the panel's load rectangle as
// a claim on the ground: every removable feature under it is torn down through
// the ordinary teardown, with one disappearance artwork each, and neither an
// indestructible feature nor the ground outside the rectangle is touched.
//
// routeTestBox(0, 0) spans sixty-four map pixels, which is four cells: cell (1, 1)
// is inside it and cell (10, 10) is sixteen cells further out, so the pair pins
// the world-to-cell conversion. Reading the rectangle as cells instead of pixels
// put the whole scan sixteen times too far out, which cleared nothing under the
// box and everything in a patch of ground sixteen times its size.
func TestClearBoxFeaturesTearsDownWhatTheBoxCovers(t *testing.T) {
	s, _, _ := handFixture(t)
	s.World.FeatureDefs = []*content.FeatureDef{
		nil,
		{FootprintX: 1, FootprintZ: 1},
		{FootprintX: 1, FootprintZ: 1, Indestructible: true},
	}
	inside := [3]int32{1, 1, 1}
	second := [3]int32{2, 2, 1}
	hard := [3]int32{1, 2, 2}
	outside := [3]int32{10, 10, 1}
	for _, c := range [][3]int32{inside, second, hard, outside} {
		s.World.Plot[int(c[1]*s.World.CellW+c[0])].SetFeature(uint16(c[2]))
	}
	s.ensurePublicationState()
	live0, _ := s.publication.effects.Occupancy()
	s.clearBoxFeatures(routeTestBox(0, 0), 5)
	live1, _ := s.publication.effects.Occupancy()
	for _, c := range [][3]int32{inside, second} {
		if got := s.World.Plot[int(c[1]*s.World.CellW+c[0])].Feature(); got != world.PlotFeatureNone {
			t.Fatalf("feature at cell %d,%d still holds %d, want torn down", c[0], c[1], got)
		}
	}
	if got := s.World.Plot[int(hard[1]*s.World.CellW+hard[0])].Feature(); got != 2 {
		t.Fatalf("indestructible feature at cell %d,%d was torn down", hard[0], hard[1])
	}
	if got := s.World.Plot[int(outside[1]*s.World.CellW+outside[0])].Feature(); got != 1 {
		t.Fatalf("feature at cell %d,%d stands outside the box and was torn down", outside[0], outside[1])
	}
	if got := live1 - live0; got != 2 {
		t.Fatalf("artwork admitted %d times for two torn-down features, want 2", got)
	}
}
