package settings

import (
	"path/filepath"
	"testing"
)

// The panels' dragged corners are part of the saved presentation, so each
// opens where the operator parked it after a restart.
func TestHUDPanelCornersRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s := Defaults()
	s.Presentation.SurvivalPanelX, s.Presentation.SurvivalPanelY, s.Presentation.SurvivalPanelPlaced = 100, 200, 1
	s.Presentation.AlliedPanelX, s.Presentation.AlliedPanelY, s.Presentation.AlliedPanelPlaced = 300, 400, 1
	s.Presentation.ReplayPanelX, s.Presentation.ReplayPanelY, s.Presentation.ReplayPanelPlaced = 640, 360, 1
	if err := s.SaveTo(path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}
	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	got := loaded.Presentation
	if got.SurvivalPanelX != 100 || got.SurvivalPanelY != 200 || got.SurvivalPanelPlaced != 1 {
		t.Fatalf("survival corner round-trip: (%d,%d) placed %d", got.SurvivalPanelX, got.SurvivalPanelY, got.SurvivalPanelPlaced)
	}
	if got.AlliedPanelX != 300 || got.AlliedPanelY != 400 || got.AlliedPanelPlaced != 1 {
		t.Fatalf("allied corner round-trip: (%d,%d) placed %d", got.AlliedPanelX, got.AlliedPanelY, got.AlliedPanelPlaced)
	}
	if got.ReplayPanelX != 640 || got.ReplayPanelY != 360 || got.ReplayPanelPlaced != 1 {
		t.Fatalf("replay corner round-trip: (%d,%d) placed %d", got.ReplayPanelX, got.ReplayPanelY, got.ReplayPanelPlaced)
	}
	def := Defaults().Presentation
	if def.SurvivalPanelPlaced != 0 || def.AlliedPanelPlaced != 0 || def.ReplayPanelPlaced != 0 {
		t.Fatal("the default presentation claims a dragged corner")
	}
}
