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
	filmMu       sync.Mutex
	filmNotes    []string
	assetMissing = map[string]string{}
)

func note(format string, args ...any) {
	line := fmt.Sprintf("nanolathe: film: "+format, args...)
	filmMu.Lock()
	filmNotes = append(filmNotes, line)
	filmMu.Unlock()
}

// Notes returns the lines the startup report prints. The per-asset counts are
// no use here: the faces load lazily on the first draw, so a report written at
// window ready has not read a single file yet. Only a missing asset, which is
// an actual problem, gets a line.
func Notes() []string {
	filmMu.Lock()
	defer filmMu.Unlock()

	out := append([]string(nil), filmNotes...)
	if len(assetMissing) > 0 {
		names := make([]string, 0, len(assetMissing))
		for name := range assetMissing {
			names = append(names, name)
		}
		sort.Strings(names)
		out = append(out, "nanolathe: film: missing: "+strings.Join(names, ", "))
	}
	return out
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
		data, err := os.ReadFile(filepath.Join(folder, name))
		if err == nil {
			return data, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			// A permission problem or a broken file is worth reporting; a plain
			// absence is the expected case for a partial folder.
			recordMissing(name, err)
		}
	}

	data, err := fontAssets.ReadFile("assets/" + name)
	if err != nil {
		recordMissing(name, err)
		return nil, fmt.Errorf("film: asset %q not found: %w", name, err)
	}
	return data, nil
}
