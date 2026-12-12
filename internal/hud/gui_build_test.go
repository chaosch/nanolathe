package hud

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
)

// guiBuildFixture is a builder whose GUI draws buttons for the first six
// CANBUILD entries while the list keeps going, the shape a mod uses to feed
// AI-only and cheat products to a menu retail never draws.
func guiBuildFixture(pages int32) *content.Catalog {
	def := func(name string, mut func(*content.UnitDef)) *content.UnitDef {
		d := &content.UnitDef{UnitName: name, CanonicalKey: content.CanonicalKey(name)}
		if mut != nil {
			mut(d)
		}
		return d
	}
	units := map[string]*content.UnitDef{}
	for _, d := range []*content.UnitDef{
		def("ARMCOM", func(d *content.UnitDef) { d.Builder = true; d.BuildPageCount = pages }),
		def("ARMSOLAR", func(d *content.UnitDef) { d.EnergyUse = -20 }),
		def("ARMMEX", func(d *content.UnitDef) { d.ExtractsMetal = 0.001 }),
		def("ARMLAB", func(d *content.UnitDef) { d.Builder = true }),
		def("ARMLLT", func(d *content.UnitDef) { d.Weapon1 = "laser" }),
		def("ARMRAD", func(d *content.UnitDef) { d.RadarDistance = 900 }),
		def("ARMESTOR", func(d *content.UnitDef) { d.EnergyStorage = 1000 }),
		// Past the page window: a cheat structure and an AI-only plant.
		def("ARMCHEAT", nil),
		def("ARMAI", func(d *content.UnitDef) { d.Builder = true }),
	} {
		units[d.CanonicalKey] = d
	}
	return &content.Catalog{
		Units: units,
		BuildMenus: map[string]*content.BuildMenuPage{
			"armcom": {
				Builder: "armcom",
				Buttons: []string{"ARMSOLAR", "ARMMEX", "ARMLAB", "ARMLLT", "ARMRAD", "ARMESTOR", "ARMCHEAT", "ARMAI"},
				AuthoredButtons: []string{"ARMSOLAR", "ARMMEX", "ARMLAB", "ARMLLT", "ARMRAD", "ARMESTOR",
					"ARMCHEAT", "ARMAI"},
				BaseButtonCount: 8,
				// The page gadgets the builder's numbered GUI files carry. The
				// cheat and AI-only tail has no gadget, so it is not a button.
				InstalledProducts: []string{"ARMSOLAR", "ARMMEX", "ARMLAB", "ARMLLT", "ARMRAD", "ARMESTOR"},
			},
		},
	}
}

// The ring offers the buttons the GUI draws and nothing the menu merely
// resolves: a mod's cheat and AI-only tail stays off it.
func TestGuiBuildProductsOffersOnlyInstalledButtons(t *testing.T) {
	cat := guiBuildFixture(2) // page 0 orders plus one build page of six
	got := GuiBuildProducts(cat, "ARMCOM")
	want := []string{"ARMSOLAR", "ARMMEX", "ARMLAB", "ARMLLT", "ARMRAD", "ARMESTOR"}
	if len(got) != len(want) {
		t.Fatalf("products = %v, want the %d GUI buttons %v", got, len(want), want)
	}
	for i := range want {
		if content.CanonicalKey(got[i]) != content.CanonicalKey(want[i]) {
			t.Fatalf("products = %v, want %v", got, want)
		}
	}
}

// A wider page count makes the menu resolve more CANBUILD entries but draws no
// new button, so the ring does not grow with it.
func TestGuiBuildProductsIgnoresTheCanBuildTail(t *testing.T) {
	cat := guiBuildFixture(3) // page 0 orders plus two build pages
	got := GuiBuildProducts(cat, "ARMCOM")
	if len(got) != 6 {
		t.Fatalf("products = %v, want only the six GUI buttons", got)
	}
}

// A page may install a product its CANBUILD omits, and a download record may
// place one on a page: both are buttons the GUI draws, so both belong.
func TestGuiBuildProductsAddsInstalledAndPlacedProducts(t *testing.T) {
	cat := guiBuildFixture(2)
	cat.BuildMenus["armcom"].InstalledProducts = append(cat.BuildMenus["armcom"].InstalledProducts, "ARMSHIPYARD")
	cat.Units["armshipyard"] = &content.UnitDef{UnitName: "ARMSHIPYARD", CanonicalKey: "armshipyard"}
	cat.DownloadPlacements = []content.DownloadMenuPlacement{
		{Builder: "ARMCOM", Menu: 2, Button: 7, Product: "ARMEXTRAD", BuilderResolved: true, ProductResolved: true},
		// Placed on a page the builder does not author, so retail draws no
		// button for it and neither does the ring.
		{Builder: "ARMCOM", Menu: 9, Button: 1, Product: "ARMBEYOND", BuilderResolved: true, ProductResolved: true},
	}
	got := GuiBuildProducts(cat, "ARMCOM")
	for _, want := range []string{"ARMSHIPYARD", "ARMEXTRAD"} {
		found := false
		for _, product := range got {
			if content.CanonicalKey(product) == content.CanonicalKey(want) {
				found = true
			}
			if content.CanonicalKey(product) == "armbeyond" {
				t.Fatalf("products = %v, want the beyond-page placement left out", got)
			}
		}
		if !found {
			t.Fatalf("products = %v, want %q", got, want)
		}
	}
}

// Without any GUI button there is nothing to read, so the authored membership
// stands rather than the menu emptying.
func TestGuiBuildProductsWithoutPagesKeepsAuthoredMembership(t *testing.T) {
	cat := guiBuildFixture(0)
	cat.BuildMenus["armcom"].InstalledProducts = nil
	got := GuiBuildProducts(cat, "ARMCOM")
	if len(got) != 8 {
		t.Fatalf("products = %v, want the whole authored list when the GUI installs nothing", got)
	}
}

// A builder the catalog does not know offers nothing.
func TestGuiBuildProductsUnknownBuilder(t *testing.T) {
	cat := guiBuildFixture(2)
	if got := GuiBuildProducts(cat, "CORCOM"); len(got) != 0 {
		t.Fatalf("products = %v, want none for an unknown builder", got)
	}
	if got := GuiBuildProducts(nil, "ARMCOM"); len(got) != 0 {
		t.Fatalf("products = %v, want none without a catalog", got)
	}
}
