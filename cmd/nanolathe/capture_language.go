package main

import (
	"fmt"
	"os"

	"github.com/nanolathe-gg/nanolathe/internal/film"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
)

// activateCaptureLanguage makes the run's interface language live before a
// capture composes its battle. The windowed path reaches that state through
// applySettings, but a capture route never loads the settings block, so every
// caption such as a command button would otherwise stay authored, and
// `--shot --language chinese` would still produce an English picture.
//
// Only the language is touched: display and effects stay the capture's own so
// two captures of the same script keep matching.
func activateCaptureLanguage(opts Options) {
	code := opts.Language
	if code == "" || code == i18n.English {
		return
	}
	// The CJK faces have to exist before anything asks them for a glyph; an
	// embedded build merges them on this call, while a host that fetches them
	// over the network composes in the authored language as before.
	film.EnableCJKForLanguage(code)
	// A capture is still worth producing when the catalog is missing; the
	// windowed path degrades the same way, to English and a notice.
	if err := i18n.SetLanguage(code); err != nil {
		fmt.Fprintf(os.Stderr, "nanolathe: %v (capturing in English)\n", err)
	}
}
