package hud

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
)

// TestScriptCarrierHoldsTheTransportRow pins the transport row's membership: a
// MOD hull declares its deck and comments canload out, and it still owns the
// Load/Unload row -- hide that row and the player has neither the latch nor the
// cursor that a drawn box needs.
func TestScriptCarrierHoldsTheTransportRow(t *testing.T) {
	script := &content.UnitDef{UnitName: "armlift", MobileStandOrders: true, TransportCapacity: 255}
	script.CanonicalKey = "armlift"
	deck := &content.UnitDef{UnitName: "armthovr", MobileStandOrders: true, CanLoad: true}
	deck.CanonicalKey = "armthovr"
	plain := &content.UnitDef{UnitName: "armfav", MobileStandOrders: true}
	plain.CanonicalKey = "armfav"
	cat := &content.Catalog{Units: map[string]*content.UnitDef{"armlift": script, "armthovr": deck, "armfav": plain}}
	products := func(string) []string { return nil }
	for _, tc := range []struct {
		name string
		want bool
	}{{"armlift", true}, {"armthovr", true}, {"armfav", false}} {
		f := &frame.Frame{Units: []frame.UnitView{{Slot: 1, AllocationSerial: 1, DefName: tc.name}}}
		l := NewLocalInterface()
		l.ReplaceSelection([]pool.UnitRef{{Handle: 1, Serial: 1}})
		l.ComposeSelection(f)
		ComposeCommandPage(&f.CommandPage, f, cat, products)
		if f.CommandPage.IsTransport != tc.want {
			t.Fatalf("%s: IsTransport=%v, want %v", tc.name, f.CommandPage.IsTransport, tc.want)
		}
	}
}
