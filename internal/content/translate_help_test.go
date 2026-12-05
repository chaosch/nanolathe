package content

// The loose help table publishes its rows straight into the in-memory i18n
// catalog, which is where every drawn caption ends up. The table is a
// translation table: the section header is the phrase after the help table's
// `|`, and Translation is its wording here. Nothing is written back to the
// shipped catalog file.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/i18n"
	"github.com/nanolathe-gg/nanolathe/vfs"
)

// Unique sources, so a shipped catalog sentence cannot answer the assertions.
const (
	helpSourceA = "Help probe row alpha"
	helpTextA   = "帮助探针甲"
	helpSourceB = "Help probe row beta"
	helpTextB   = "帮助探针乙"
)

func writeHelp(t *testing.T, dir, mod, body string) {
	t.Helper()
	modDir := filepath.Join(dir, "chinese", "loose", "translation", "mods", mod)
	if err := os.MkdirAll(modDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modDir, "help.tdf"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadHelpTranslationsPublishesToCatalog(t *testing.T) {
	const mod = "helpprobe"
	defer i18n.ClearOverlays("chinese")
	dir := t.TempDir()
	writeHelp(t, dir, mod, "["+helpSourceA+"]\n\t{\n\t\tTranslation = \""+helpTextA+"\";\n\t\t}\n"+
		"["+helpSourceB+"]\n\t{\n\t\tTranslation = \""+helpTextB+"\";\n\t\t}\n"+
		"[Help probe row skipped]\n\t{\n\t\t}\n")

	fs := vfs.New()
	defer fs.Close()
	if err := fs.MountDirectory(dir, 1); err != nil {
		t.Fatal(err)
	}

	GlobalTranslations.Clear()
	defer GlobalTranslations.Clear()
	if err := GlobalTranslations.Init(dir, mod, nil); err != nil {
		t.Fatal(err)
	}
	defer GlobalTranslations.Close()
	GlobalTranslations.loadAllForLang("chinese")

	if err := i18n.SetLanguage("chinese"); err != nil {
		t.Fatalf("SetLanguage: %v", err)
	}
	if got := i18n.T(helpSourceA); got != helpTextA {
		t.Fatalf("i18n.T(%q) = %q, want %q", helpSourceA, got, helpTextA)
	}
	if got := i18n.T(helpSourceB); got != helpTextB {
		t.Fatalf("i18n.T(%q) = %q, want %q", helpSourceB, got, helpTextB)
	}
	// A section without a translation contributes nothing.
	if got := i18n.T("Help probe row skipped"); got != "Help probe row skipped" {
		t.Fatalf("untranslated section leaked a row: %q", got)
	}

	// The rows survive a catalog rebuild, which a later language switch would
	// otherwise undo.
	if err := i18n.SetLanguage("english"); err != nil {
		t.Fatalf("SetLanguage english: %v", err)
	}
	if err := i18n.SetLanguage("chinese"); err != nil {
		t.Fatalf("SetLanguage chinese: %v", err)
	}
	if got := i18n.T(helpSourceA); got != helpTextA {
		t.Fatalf("i18n.T after rebuild = %q, want %q", got, helpTextA)
	}

	// Clearing goes back to the shipped catalog alone.
	i18n.ClearOverlays("chinese")
	if got := i18n.T(helpSourceA); got != helpSourceA {
		t.Fatalf("row survived ClearOverlays: %q", got)
	}
}
