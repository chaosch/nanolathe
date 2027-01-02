package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// carrierWith builds a bare carrier whose deck is described the way a
// definition describes it, with `aboard` pieces already linked.
func carrierWith(capacity, maxUnits int32, aboard int) *units.Unit {
	cargo := make([]pool.Handle, aboard)
	for i := range cargo {
		cargo[i] = pool.Handle(i + 1)
	}
	return &units.Unit{
		Def: &content.UnitDef{
			CanLoad:           true,
			TransportSize:     3,
			TransportCapacity: capacity,
			TransportMaxUnits: maxUnits,
		},
		Attachment: units.AttachmentState{Cargo: cargo},
	}
}

// TestRouteDeckFullAsksTheCountLimit locks the fast leg's leave test to the
// deck the definition declares -- the larger of `transportmaxunits` and
// `transportcapacity`. The cases are the decks the stock and the Mayhem data
// actually author; the last ship one is the number this rule was written for.
func TestRouteDeckFullAskstheCountLimit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		capacity int32
		maxUnits int32
		aboard   int
		full     bool
	}{
		{"stock CORTSHIP under the deck", 5, 24, 18, false},
		{"stock CORTSHIP at the deck", 5, 24, 24, true},
		{"stock ARMTSHIP at its twenty", 20, 0, 20, true},
		{"mayhem CORMAT under its fifteen", 15, 1, 14, false},
		{"mayhem CORMAT at its fifteen", 15, 1, 15, true},
		{"mayhem ARMHERC at its twelve", 12, 12, 12, true},
		{"mayhem CORTHOVR at its sixteen", 16, 0, 16, true},
		{"a definition that declares no deck is never full", 0, 0, 9, false},
	} {
		if got := routeDeckFull(carrierWith(tc.capacity, tc.maxUnits, tc.aboard)); got != tc.full {
			t.Fatalf("%s: deck full = %v, want %v", tc.name, got, tc.full)
		}
	}
	if routeDeckFull(nil) || routeDeckFull(&units.Unit{}) {
		t.Fatal("a carrier with no definition is full")
	}
}

// TestRouteHoldOpenAsksTheCountLimit is the same deck asked by the hold, plus
// the two gates the fast branch keeps there: `canload`, and the air load
// executor's empty hold, which is what caps a stock Atlas at one piece a trip
// whatever its declared five.
func TestRouteHoldOpenAsksTheCountLimit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		capacity int32
		maxUnits int32
		aboard   int
		flying   bool
		open     bool
	}{
		{"stock CORTSHIP five short of its deck", 5, 24, 18, false, true},
		{"stock CORTSHIP at its deck", 5, 24, 24, false, false},
		{"mayhem CORMAT with fourteen", 15, 1, 14, false, true},
		{"mayhem CORMAT with fifteen", 15, 1, 15, false, false},
		// The fast leg reads the declared deck whatever the hull does with it: an
		// aircraft that declares 5 keeps working its hold past the first piece.
		// The retail leg's air gate, which caps a stock ARMATLAS at one piece a
		// trip, is not this function and is untouched.
		{"stock ARMATLAS with its one piece", 5, 1, 1, true, true},
		{"stock ARMATLAS empty", 5, 1, 0, true, true},
		{"stock ARMATLAS at its deck", 5, 1, 5, true, false},
		{"mayhem CORMAT flying with one aboard", 15, 1, 1, true, true},
	} {
		carrier := carrierWith(tc.capacity, tc.maxUnits, tc.aboard)
		carrier.Def.CanFly = tc.flying
		if got := routeHoldOpen(carrier); got != tc.open {
			t.Fatalf("%s: hold open = %v, want %v", tc.name, got, tc.open)
		}
	}
	notACarrier := carrierWith(5, 0, 0)
	notACarrier.Def.CanLoad = false
	if routeHoldOpen(notACarrier) {
		t.Fatal("a definition without canload opened its hold")
	}
	if routeHoldOpen(nil) || routeHoldOpen(&units.Unit{}) {
		t.Fatal("a carrier with no definition opened its hold")
	}
}
