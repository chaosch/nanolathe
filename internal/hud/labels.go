package hud

import (
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
	"strings"
)

// UnitName is the selected language's name for one definition. A pack without
// the entry, or an entry with an empty name, leaves the authored English in
// place, so a missing translation never blanks a label.
func UnitName(def *content.UnitDef) string {
	if def == nil {
		return ""
	}
	if t, ok := content.GlobalTranslations.GetUnit(i18n.Language(), def.UnitName); ok && t.Name != "" {
		return t.Name
	}
	return def.Name
}

// UnitDesc is the same fallback for the description.
func UnitDesc(def *content.UnitDef) string {
	if def == nil {
		return ""
	}
	if t, ok := content.GlobalTranslations.GetUnit(i18n.Language(), def.UnitName); ok && t.Description != "" {
		return t.Description
	}
	return def.Description
}

// WeaponName is the same fallback for a weapon card or a range label.
func WeaponName(w *content.WeaponDef) string {
	if w == nil {
		return ""
	}
	if t, ok := content.GlobalTranslations.GetWeapon(i18n.Language(), w.CanonicalKey); ok && t.Name != "" {
		return t.Name
	}
	if w.Name != "" {
		return w.Name
	}
	return w.CanonicalKey
}

// FeatureText is the same fallback for a feature description. The key is the
// authored description string, which is what features.tdf indexes.
func FeatureText(desc string) string {
	if desc == "" {
		return ""
	}
	if t, ok := content.GlobalTranslations.GetFeature(i18n.Language(), desc); ok && t.Text != "" {
		return t.Text
	}
	return desc
}

// UnitNameByKey resolves a unit display name from an authored key alone. Damage
// lists and range overlays carry only the key, never a definition pointer, so
// this is their entry: it canonicalizes through GetUnit and falls back to the
// authored string when the language has no record for it. The caller decides
// whether to uppercase the fallback (retail writes unit codes in caps).
func UnitNameByKey(key string) string {
	if strings.TrimSpace(key) == "" {
		return ""
	}
	if t, ok := content.GlobalTranslations.GetUnit(i18n.Language(), key); ok {
		if name := strings.TrimSpace(t.Name); name != "" {
			return name
		}
	}
	return key
}
