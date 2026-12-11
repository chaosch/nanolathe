package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/hud"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
)

// chinesePack installs one Chinese unit name into the shared getunit pack and
// restores both the pack and the UI language when the test ends.
func chinesePack(t *testing.T, unitKey, name string) {
	t.Helper()
	prev := i18n.Language()
	if err := i18n.SetLanguage("chinese"); err != nil {
		t.Fatalf("select chinese: %v", err)
	}
	t.Cleanup(func() { _ = i18n.SetLanguage(prev) })

	packs := content.GlobalTranslations.Packs
	if packs == nil {
		packs = make(map[string]*content.LanguagePack)
		content.GlobalTranslations.Packs = packs
	}
	lp, created := packs["chinese"]
	if lp == nil {
		lp = &content.LanguagePack{Units: make(map[string]content.UnitTranslation)}
		packs["chinese"] = lp
	}
	if lp.Units == nil {
		lp.Units = make(map[string]content.UnitTranslation)
	}
	key := content.CanonicalKey(unitKey)
	old, had := lp.Units[key]
	lp.Units[key] = content.UnitTranslation{Name: name}
	t.Cleanup(func() {
		if had {
			lp.Units[key] = old
			return
		}
		delete(lp.Units, key)
		if created {
			delete(packs, "chinese")
		}
	})
}

// TestRadialCaptionsUseGetUnit locks the radial's labels to the getunit pack:
// the ring and the hub show the authored name in the UI language, never the
// internal key, and the buckets translate.
func TestRadialCaptionsUseGetUnit(t *testing.T) {
	b, _, _, _ := resourceFixture(t, false)
	chinesePack(t, "armsolar", "太阳能板")

	h := &retailBattleHUD{}
	if got := h.radialProductName(b, "armsolar"); got != "太阳能板" {
		t.Fatalf("product name %q, want the getunit name", got)
	}
	if got := radialCategoryLabel(hud.RadialMetal); got != "金属" {
		t.Fatalf("bucket caption %q, want the catalog's 金属", got)
	}

	b.radial.groups = []hud.RadialGroup{{Category: hud.RadialMetal, Products: []string{"armsolar"}}}
	b.radial.lockedCat, b.radial.hoverCat, b.radial.hoverItem, b.radial.page = 0, -1, 0, 0
	if got := h.radialCaptionFor(b).title; got != "太阳能板" {
		t.Fatalf("hub title %q, want the getunit name", got)
	}
}

// TestRadialBucketDetailTranslates covers the hub's counted captions, which
// reach the catalog as whole sentences and take their numbers as holes.
func TestRadialBucketDetailTranslates(t *testing.T) {
	b, _, _, _ := resourceFixture(t, false)
	chinesePack(t, "armsolar", "太阳能板")

	b.radial.groups = []hud.RadialGroup{{Category: hud.RadialMetal, Products: []string{"armsolar", "armsolar"}}}
	b.radial.lockedCat, b.radial.hoverCat, b.radial.hoverItem, b.radial.page = -1, 0, -1, 0
	caption := (&retailBattleHUD{}).radialCaptionFor(b)
	if caption.title != "金属" {
		t.Fatalf("bucket title %q, want 金属", caption.title)
	}
	if caption.detail != "可建 2 座" {
		t.Fatalf("bucket detail %q, want 可建 2 座", caption.detail)
	}
}
