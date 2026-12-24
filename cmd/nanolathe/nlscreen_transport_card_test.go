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
	// The defaults: routes on, and the fast leg selected. A route exists to move
	// a column, and the retail leg moves one piece per arm swing, so the fast
	// leg is what a fresh settings file means; retail stays one click away.
	if card.parts[0].get(&s.draft) != 1 || card.parts[1].get(&s.draft) != 1 {
		t.Fatalf("defaults read routes %d fast %d", card.parts[0].get(&s.draft), card.parts[1].get(&s.draft))
	}
	if reason := s.partUnavailable(card, card.parts[1]); reason != "" {
		t.Fatalf("the fast leg is unavailable with the routes on: %q", reason)
	}

	// Fast under the routes, then routes off: the choice stays and the fast
	// leg turns unavailable, refusing an edit.
	// Off first: Fast is already the default, and a part that is clicked to the
	// value it already holds is not an edit.
	s.setPart(card, 1, 0)
	if s.draft.transport.Direct() || !s.touched["transport"] {
		t.Fatalf("choosing Retail left %+v (touched %v)", s.draft.transport, s.touched["transport"])
	}
	s.setPart(card, 1, 1)
	if !s.draft.transport.Direct() {
		t.Fatalf("choosing Fast left %+v", s.draft.transport)
	}
	s.setPart(card, 0, 0)
	if s.draft.transport.Routes() {
		t.Fatal("routes stayed on")
	}
	if reason := s.partUnavailable(card, card.parts[1]); reason != "Enable Transport routes first." {
		t.Fatalf("the fast leg's refusal reads %q", reason)
	}
	s.setPart(card, 1, 0)
	if !s.draft.transport.Direct() {
		t.Fatal("the fast leg took an edit while the routes were off")
	}

	// Apply writes the pair; the fast leg's stored choice is still Fast.
	if s.apply(); s.dirty() != 0 {
		t.Fatalf("%d cards still changed after Apply", s.changed)
	}
	if g.transport.Routes() || !g.transport.Direct() {
		t.Fatalf("the shell reads %+v", g.transport)
	}
	saved, err := settings.Load()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Transport.Routes() || !saved.Transport.Direct() {
		t.Fatalf("the file holds %+v", saved.Transport)
	}

	// Routes back on: the fast leg is available again and still Fast.
	s.setPart(card, 0, 1)
	if reason := s.partUnavailable(card, card.parts[1]); reason != "" {
		t.Fatalf("the fast leg is still unavailable: %q", reason)
	}
	if !s.draft.transport.Direct() {
		t.Fatal("switching the routes back on changed the fast leg")
	}
}
