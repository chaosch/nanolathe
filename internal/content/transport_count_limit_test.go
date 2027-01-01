package content

import (
	"strings"
	"testing"
)

// TestTransportMaxUnitsSpellings locks the key the deck's limit is read from.
// FBI keys are matched case-insensitively, so the spellings the stock data and
// the mods use are one read; `transmaxunits` (without the `port`) is the one
// spelling that is a different string rather than a case variant and it is
// accepted as an alias.
func TestTransportMaxUnitsSpellings(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want int32
	}{
		{"stock CORTSHIP spelling", "TransportMaxUnits=24;", 24},
		{"lower case", "transportmaxunits=24;", 24},
		{"upper case", "TRANSPORTMAXUNITS=24;", 24},
		{"community alias", "TransMaxUnits=24;", 24},
		{"alias without the port", "transmaxunits=24;", 24},
		{"absent", "TransportCapacity=5;", 0},
	} {
		if got := compileOneUnit(t, tc.body).TransportMaxUnits; got != tc.want {
			t.Fatalf("%s: transportmaxunits = %d, want %d", tc.name, got, tc.want)
		}
	}
}

// TestTransportCountLimit locks the single count rule every gate asks: the
// larger of the two counts the definition declares. Each case is a real deck
// from the shipped or the Mayhem data.
func TestTransportCountLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		def  UnitDef
		want int
	}{
		{"stock CORTSHIP: capacity 5 beside maxunits 24 carries 24", UnitDef{TransportCapacity: 5, TransportMaxUnits: 24}, 24},
		{"stock ARMTSHIP: capacity only", UnitDef{TransportCapacity: 20}, 20},
		// The deck is 5 but the air executor's empty-hold gate is what really
		// caps it at one; the deck number itself is not 1.
		{"stock ARMATLAS: capacity 5 beside maxunits 1", UnitDef{TransportCapacity: 5, TransportMaxUnits: 1}, 5},
		// Mayhem writes the stock Atlas line onto its Raven by accident: its own
		// LoadAllUnits script counts to 15, which is the capacity it declares.
		{"mayhem CORMAT: capacity 15 beside a copied maxunits 1", UnitDef{TransportCapacity: 15, TransportMaxUnits: 1}, 15},
		{"mayhem ARMHERC: capacity 12 beside maxunits 12", UnitDef{TransportCapacity: 12, TransportMaxUnits: 12}, 12},
		{"mayhem CORTSHIP: capacity only", UnitDef{TransportCapacity: 24}, 24},
		{"mayhem CORTHOVR: capacity only", UnitDef{TransportCapacity: 16}, 16},
		{"a definition that declares no deck", UnitDef{}, 0},
	} {
		if got := tc.def.TransportCountLimit(); got != tc.want {
			t.Fatalf("%s: limit = %d, want %d", tc.name, got, tc.want)
		}
	}
	var nilDef *UnitDef
	if got := nilDef.TransportCountLimit(); got != 0 {
		t.Fatalf("nil definition limit = %d, want 0", got)
	}
}

// TestTransportMaxUnitsEntersIdentityOnlyWhenAuthored locks the digest side of
// the new field: a definition that leaves the key out writes the same canonical
// bytes it wrote before, and one that authors it does not, because the limit is
// a simulation input and two packs that disagree about it must not share an
// identity [DESIGN_COMMUNITY_PATCH §5].
func TestTransportMaxUnitsEntersIdentityOnlyWhenAuthored(t *testing.T) {
	plain := &UnitDef{TransportCapacity: 5}
	authored := &UnitDef{TransportCapacity: 5, TransportMaxUnits: 24}
	if got := string(writeUnitCanonical(plain)); strings.Contains(got, "transportmaxunits") {
		t.Fatalf("canonical without the key mentions it: %s", got)
	}
	if got := string(writeUnitCanonical(authored)); !strings.Contains(got, "transportmaxunits=24|") {
		t.Fatalf("canonical with the key drops it: %s", got)
	}
	if string(writeUnitCanonical(plain)) == string(writeUnitCanonical(authored)) {
		t.Fatal("canonical bytes ignore transportmaxunits")
	}
}
