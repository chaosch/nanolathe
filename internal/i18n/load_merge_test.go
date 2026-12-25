package i18n

import (
	"os"
	"path/filepath"
	"testing"
)

// An external catalog is laid over the embedded one key by key: what it
// translates wins, what it leaves out keeps the shipped string, and an empty
// value is an unfinished line rather than a deletion.
func TestMergeEntriesKeepsShippedRows(t *testing.T) {
	merged := mergeEntries(
		map[string]string{"Build": "建造", "Stop": "停止", "Move": "移动"},
		map[string]string{"Build": "修筑", "Move": ""},
	)
	if got := merged["Build"]; got != "修筑" {
		t.Fatalf("external row did not win: %q", got)
	}
	if got := merged["Stop"]; got != "停止" {
		t.Fatalf("shipped row was dropped: %q", got)
	}
	if got := merged["Move"]; got != "移动" {
		t.Fatalf("an empty external value deleted the shipped row: %q", got)
	}
	if len(merged) != 3 {
		t.Fatalf("merged rows = %d, want 3", len(merged))
	}
}

// load reads the embedded catalog first and merges the folder's file over it,
// so a folder may carry only the strings it retranslates.
func TestLoadMergesExternalCatalogOverEmbedded(t *testing.T) {
	embedded, err := readEmbeddedCatalog("chinese")
	if err != nil {
		t.Fatalf("embedded chinese catalog: %v", err)
	}
	// Two plain keys, neither a {} pattern: the first is retranslated by the
	// folder, the second is not written there at all.
	var overlaidKey, keptKey string
	for key, value := range embedded {
		if value == "" || containsHole(key) {
			continue
		}
		if overlaidKey == "" {
			overlaidKey = key
			continue
		}
		keptKey = key
		break
	}
	if overlaidKey == "" || keptKey == "" {
		t.Fatal("embedded catalog has no two plain keys to test with")
	}
	keptValue := embedded[keptKey]

	dir := t.TempDir()
	body := `{"` + overlaidKey + `": "本地译文"}`
	if err := os.WriteFile(filepath.Join(dir, "chinese.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	restore := pointLanguageAt("chinese", dir)
	t.Cleanup(restore)

	c, err := load("chinese")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := c.exact[overlaidKey]; got != "本地译文" {
		t.Fatalf("external row = %q, want the folder's", got)
	}
	if got := c.exact[keptKey]; got != keptValue {
		t.Fatalf("key the folder omitted = %q, want the embedded %q", got, keptValue)
	}
}

// A folder with no embedded counterpart is still the language's only source,
// which is how a new code is added without a rebuild.
func TestLoadAcceptsExternalOnlyLanguage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "klingon.json"), []byte(`{"Build": "vut"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	Languages = append(Languages, struct {
		Code, Name, Folder string
		IsCJK              bool
		EnglishName        string
	}{"klingon", "Klingon", dir, false, "Klingon"})
	t.Cleanup(func() { Languages = Languages[:len(Languages)-1] })

	c, err := load("klingon")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := c.exact["Build"]; got != "vut" {
		t.Fatalf("external-only catalog row = %q", got)
	}
}

// pointLanguageAt points a shipped language at a folder for one test and
// returns the restore.
func pointLanguageAt(code, dir string) func() {
	for i := range Languages {
		if Languages[i].Code != code {
			continue
		}
		saved := Languages[i].Folder
		Languages[i].Folder = dir
		return func() { Languages[i].Folder = saved }
	}
	return func() {}
}

func containsHole(key string) bool {
	return hole.MatchString(key)
}
