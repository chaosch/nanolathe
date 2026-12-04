package film

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nanolathe-gg/nanolathe/internal/i18n"
)

//go:embed assets/*.png assets/*.json assets/OFL.txt assets/README.md
var fontAssets embed.FS

func init() {
	// An embedded build always has the CJK atlases at hand, so asking for them
	// is all it takes.
	startCJKFetch = func() { cjkReady.Store(true) }
}

// loadingLangCode is the language being loaded, which can differ from
// i18n.Language() until the atlas finishes.
var loadingLangCode atomic.Value

// EnableCJKForLanguage loads the atlases of the language being switched to.
func EnableCJKForLanguage(code string) {
	loadingLangCode.Store(code)
	EnableCJK()
}

func targetLang() string {
	if code, ok := loadingLangCode.Load().(string); ok && code != "" {
		return code
	}
	return i18n.Language()
}

var (
	filmMu        sync.Mutex
	filmNotes     []string
	assetExternal = map[string]bool{}
	assetEmbedded = map[string]bool{}
	assetMissing  = map[string]string{}
)

func note(format string, args ...any) {
	line := fmt.Sprintf("nanolathe: film: "+format, args...)
	filmMu.Lock()
	filmNotes = append(filmNotes, line)
	filmMu.Unlock()
}

// Notes returns the lines the startup report prints. File-level counts are
// summarised here so a normal start costs one line, not one per asset.
func Notes() []string {
	filmMu.Lock()
	defer filmMu.Unlock()

	out := append([]string(nil), filmNotes...)
	out = append(out, fmt.Sprintf("nanolathe: film: assets external=%d embedded=%d missing=%d",
		len(assetExternal), len(assetEmbedded), len(assetMissing)))
	if len(assetMissing) > 0 {
		names := make([]string, 0, len(assetMissing))
		for name := range assetMissing {
			names = append(names, name)
		}
		sort.Strings(names)
		if len(names) > 8 {
			names = names[:8]
		}
		out = append(out, "nanolathe: film: missing: "+strings.Join(names, ", "))
	}
	return out
}

func recordExternal(name string) {
	filmMu.Lock()
	assetExternal[name] = true
	filmMu.Unlock()
}

func recordEmbedded(name string) {
	filmMu.Lock()
	assetEmbedded[name] = true
	filmMu.Unlock()
}

func recordMissing(name string, err error) {
	filmMu.Lock()
	assetMissing[name] = err.Error()
	filmMu.Unlock()
}

// readAsset prefers the locale folder and falls back to the embedded copy per
// file, so a folder that ships only some faces still works.
func readAsset(name string) ([]byte, error) {
	if folder := i18n.Folder(targetLang()); folder != "" {
		if data, err := os.ReadFile(filepath.Join(folder, name)); err == nil {
			recordExternal(name)
			return data, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			// A permission or decode-hostile file is worth reporting; a plain
			// absence is the expected case for a partial folder.
			recordMissing(name, err)
		}
	}

	data, err := fontAssets.ReadFile("assets/" + name)
	if err != nil {
		recordMissing(name, err)
		return nil, fmt.Errorf("film: asset %q not found: %w", name, err)
	}
	recordEmbedded(name)
	return data, nil
}
