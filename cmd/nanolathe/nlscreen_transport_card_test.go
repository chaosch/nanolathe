package main

import (
	"path/filepath"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/settings"
)

// The Transport card on its own top-level page: one card holding the route
// layer's switch and the fast leg under it. The fast leg waits, greyed, while
// the routes are off, and its value survives being switched off and on again;
// Apply writes the pair to the settings file.
// The Transport card on its own top-level page: one card holding the route
// layer's switch and the fast leg under it. A route is worked by the fast leg,
// so the leg is the routes' to set -- Fast and greyed while they are on, the
// player's to pick while they are off, and the stored choice survives the
// switch either way; Apply writes the pair to the settings file.
func TestNLTransportCardGatesFastLegOnRoutes(t *testing.T) {
	t.Setenv(settings.EnvPath, filepath.Join(t.TempDir(), "settings.json"))
	g := &gameShell{cs: restrictionTestContent(nil)}
	g.applySettings(settings.Defaults())
	g.settingsWritable = true
	s := newNLScreen(func() *gameShell { return g })
	s.draft = s.freshDraft(g)

	var card nlCard
	for _, page := range s.pages() {
		for _, c := range page.cards {
			if c.key == "transport" {
				card = c
			}
		}
	}
	if card.key != "transport" || card.kind != nlGroup || len(card.parts) != 2 {
		t.Fatalf("the Transport card is %q kind %v with %d parts", card.key, card.kind, len(card.parts))
	}
	if routes, fast := card.parts[0], card.parts[1]; routes.key != "transportroutes" || fast.key != "transportfast" {
		t.Fatalf("parts are %q and %q", routes.key, fast.key)
	}
	// The defaults: routes on, and a route moves a column, so the leg is Fast
	// from the start -- set by the parent switch, not by the file.
	if card.parts[0].get(&s.draft) != 1 || card.parts[1].get(&s.draft) != 1 {
		t.Fatalf("defaults read routes %d fast %d", card.parts[0].get(&s.draft), card.parts[1].get(&s.draft))
	}
	if reason := s.partUnavailable(card, card.parts[1]); reason != "Transport routes use the fast leg." {
		t.Fatalf("the fast leg under the routes reads %q", reason)
	}
	// A click on the greyed leg is not an edit and does not leave the leg.
	s.setPart(card, 1, 0)
	if !s.draft.transport.Direct() || s.touched["transport"] {
		t.Fatalf("the routes let the leg be chosen: %+v (touched %v)", s.draft.transport, s.touched["transport"])
	}

	// Routes off: the leg is the player's again, and both choices hold.
	s.setPart(card, 0, 0)
	if s.draft.transport.Routes() {
		t.Fatal("routes stayed on")
	}
	if reason := s.partUnavailable(card, card.parts[1]); reason != "" {
		t.Fatalf("the fast leg is unavailable with the routes off: %q", reason)
	}
	s.setPart(card, 1, 0)
	if s.draft.transport.Direct() {
		t.Fatalf("choosing Retail left %+v", s.draft.transport)
	}
	s.setPart(card, 1, 1)
	if !s.draft.transport.Direct() {
		t.Fatalf("choosing Fast left %+v", s.draft.transport)
	}
	s.setPart(card, 1, 0)

	// Apply writes the pair: the routes off with Retail stored under them.
	if s.apply(); s.dirty() != 0 {
		t.Fatalf("%d cards still changed after Apply", s.changed)
	}
	if g.transport.Routes() || g.transport.Direct() {
		t.Fatalf("the shell reads %+v", g.transport)
	}
	saved, err := settings.Load()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Transport.Routes() || saved.Transport.Direct() {
		t.Fatalf("the file holds %+v", saved.Transport)
	}

	// Routes back on: the leg is Fast again whatever the file says, and the
	// switch says why.
	s.setPart(card, 0, 1)
	if reason := s.partUnavailable(card, card.parts[1]); reason != "Transport routes use the fast leg." {
		t.Fatalf("the fast leg under the routes reads %q", reason)
	}
	if !s.draft.transport.Direct() {
		t.Fatal("switching the routes back on left the leg retail")
	}
}
