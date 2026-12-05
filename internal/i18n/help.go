package i18n

// Help rows are loose content: a mod ships a help.tdf whose rows reword the
// key-reference panel, and those rows have to answer through T like every
// other caption. They are merged into the selected language's in-memory
// catalog only; the shipped catalog file is never rewritten, so the rows last
// exactly as long as this load does.

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/vfs"
)

// LoadHelpTable reads the mod's loose help table and merges its rows into the
// in-memory catalog for code, returning how many rows it took. The table is a
// translation table: each section header is the phrase after the help table's
// `|` (the source the help window draws), and `Translation` is its wording in
// this language. Sections without a translation contribute nothing, so a
// partially translated table keeps the shipped wording for the rest. A
// missing file is not an error.
func LoadHelpTable(fs vfs.FSOps, path, code string) (int, error) {
	if fs == nil {
		return 0, nil
	}
	data, err := fs.ReadFileLimit(path, 4<<20)
	if err != nil {
		if errors.Is(err, vfs.ErrNotFound) {
			return 0, nil
		}
		return 0, fmt.Errorf("nanolathe: help table %s: %w", path, err)
	}

	doc, err := formats.ParseTDF(data)
	if err != nil {
		return 0, fmt.Errorf("nanolathe: help table %s: %w", filepath.ToSlash(path), err)
	}
	if doc.Root == nil {
		return 0, nil
	}

	rows := make(map[string]string)
	for _, section := range doc.Root.Sections() {
		text, ok := section.StringValue("translation", "")
		if !ok {
			continue
		}
		putHelpRow(rows, section.OriginalName, text)
	}
	if len(rows) == 0 {
		return 0, nil
	}
	// Merge only: a later mod adds its rows and overrides a duplicate key,
	// exactly like weapons and features, instead of replacing the set the
	// earlier pass contributed.
	SetOverlays(code, rows)
	return len(rows), nil
}

func putHelpRow(rows map[string]string, source, text string) {
	source = trimHelpQuotes(source)
	text = trimHelpQuotes(text)
	if source == "" || text == "" {
		return
	}
	rows[source] = text
}

// trimHelpQuotes drops the optional surrounding quotes a TDF value or section
// header may carry.
func trimHelpQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}
