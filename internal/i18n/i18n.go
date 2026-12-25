// Package i18n translates the native interface's English text
// (docs/DESIGN_I18N.md). Keys are the English strings the interface already
// draws, as retail's translate.tdf keys its sections: a string with no entry
// is shown as written, so new or reworded text stays readable in English
// until it is translated.
//
// A key containing {} or {#} is a pattern: each {} matches a run of text and
// each {#} a number, and the translation places them at its own {} in order,
// or at {1}, {2}... by number. A captured run is translated too, so a
// sentence assembled from translated parts reads as one. Translation is
// presentation only; nothing the simulation computes reads it.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// English is the source language: no catalog, every string as written.
const English = "english"

// Languages lists the selectable languages, English first, with each one's
// own name for itself.
// Languages lists the selectable languages, English first, with each one's
// own name for itself.
var Languages = []struct {
	Code        string
	Name        string
	Folder      string
	IsCJK       bool
	EnglishName string
}{
	{"english", "English", "", false, "English"},
	//{"german", "Deutsch", "", false, "German"},
	//{"french", "Français", "", false, "French"},
	//{"spanish", "Español", "", false, "Spanish"},
	//{"italian", "Italiano", "", false, "Italian"},
	//{"polish", "Polski", "", false, "Polish"},
	//{"russian", "Русский", "", false, "Russian"},
	{"ukrainian", "Українська", "", false, "Українська"},
	{"chinese", "简体中文", "", true, "Chinese"},
}

//go:embed locales/*.json
var locales embed.FS

type pattern struct {
	re          *regexp.Regexp
	prefix      string
	translation string
}

type catalog struct {
	language string
	exact    map[string]string // lookup only; never ranged
	patterns []pattern

	mu    sync.Mutex
	cache map[string]string // lookup only; never ranged
}

var current atomic.Pointer[catalog]

// overlays extends the shipped catalog with rows authored in loose content
// (the help table). They live outside the catalog because a rebuild on a
// language switch would otherwise drop them; every rebuild replays the set
// that belongs to the language being loaded.
var overlays struct {
	sync.Mutex
	entries map[string]map[string]string
}

// SetOverlays merges runtime rows into a language's catalog. They accumulate
// across the mod passes the way content rows do, so a later mod adds its rows
// instead of replacing the earlier ones. The shipped catalog on disk is never
// touched: these rows live only as long as this load does.
func SetOverlays(code string, entries map[string]string) {
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" || code == English || len(entries) == 0 {
		return
	}
	overlays.Lock()
	if overlays.entries == nil {
		overlays.entries = make(map[string]map[string]string)
	}
	merged := overlays.entries[code]
	if merged == nil {
		merged = make(map[string]string, len(entries))
		overlays.entries[code] = merged
	}
	for k, v := range entries {
		merged[k] = v
	}
	snap := merged
	overlays.Unlock()

	// A language already selected must see the rows at once, without waiting
	// for the next SetLanguage.
	if c := current.Load(); c != nil && c.language == code {
		current.Store(extend(c, snap))
	}
}

// ClearOverlays drops a language's runtime rows and, when that language is
// selected, reloads the shipped catalog so the removed rows stop answering.
func ClearOverlays(code string) {
	code = strings.ToLower(strings.TrimSpace(code))
	overlays.Lock()
	delete(overlays.entries, code)
	overlays.Unlock()

	if c := current.Load(); c != nil && c.language == code {
		if rebuilt, err := load(code); err == nil {
			current.Store(rebuilt)
		}
	}
}

func overlayFor(code string) map[string]string {
	overlays.Lock()
	defer overlays.Unlock()
	return overlays.entries[code]
}

// extend returns a catalog with the overlay rows added. The given catalog is
// left untouched: exact is read without a lock, so it is never written in
// place. Overlay rows are whole sentences, never patterns.
func extend(c *catalog, entries map[string]string) *catalog {
	if len(entries) == 0 {
		return c
	}
	extended := &catalog{
		language: c.language,
		exact:    make(map[string]string, len(c.exact)+len(entries)),
		patterns: c.patterns,
		cache:    make(map[string]string),
	}
	for k, v := range c.exact {
		extended.exact[k] = v
	}
	for k, v := range entries {
		extended.exact[k] = v
	}
	return extended
}

// SetLanguage selects the language T translates into. English, an empty
// code, or a code with no catalog selects no translation; the error reports
// a catalog that would not load.
func SetLanguage(code string) error {
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" || code == English {
		current.Store(nil)
		return nil
	}
	if c := current.Load(); c != nil && c.language == code {
		return nil
	}
	c, err := load(code)
	if err != nil {
		current.Store(nil)
		return err
	}
	current.Store(extend(c, overlayFor(code)))
	return nil
}

// Language is the selected language's code.
func Language() string {
	if c := current.Load(); c != nil {
		return c.language
	}
	return English
}

// Known reports whether code names a selectable language.
func Known(code string) bool {
	code = strings.ToLower(strings.TrimSpace(code))
	for _, l := range Languages {
		if l.Code == code {
			return true
		}
	}
	return false
}

// T is s in the selected language, or s itself when it has no entry.
func T(s string) string {
	c := current.Load()
	if c == nil || s == "" {
		return s
	}
	return c.translate(s, 0)
}
func Tf(s string, args ...interface{}) string {
	translated := T(s)
	return fmt.Sprintf(translated, args...)
}

const cacheLimit = 4096

func (c *catalog) translate(s string, depth int) string {
	if v, ok := c.exact[s]; ok {
		return v
	}
	if depth > 2 {
		return s
	}
	if depth == 0 {
		c.mu.Lock()
		v, ok := c.cache[s]
		c.mu.Unlock()
		if ok {
			return v
		}
	}
	out := s
	for _, p := range c.patterns {
		if !strings.HasPrefix(s, p.prefix) {
			continue
		}
		m := p.re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		parts := make([]string, len(m)-1)
		for i, part := range m[1:] {
			parts[i] = c.translate(part, depth+1)
		}
		out = fill(p.translation, parts)
		break
	}
	// Only whole runs are kept: a part translated inside a longer run stops
	// at the nesting limit, which the same text set alone may not reach.
	if depth > 0 {
		return out
	}
	c.mu.Lock()
	if len(c.cache) >= cacheLimit {
		c.cache = make(map[string]string)
	}
	c.cache[s] = out
	c.mu.Unlock()
	return out
}

var placeholder = regexp.MustCompile(`\{(\d*)\}`)

// hole is a pattern key's placeholder: {} for a run of text, {#} for a number.
var hole = regexp.MustCompile(`\{#?\}`)

// fill places parts at the translation's placeholders: {} takes the next
// part in order, {n} the nth.
func fill(translation string, parts []string) string {
	next := 0
	return placeholder.ReplaceAllStringFunc(translation, func(tag string) string {
		i := next
		if n, err := strconv.Atoi(tag[1 : len(tag)-1]); err == nil {
			i = n - 1
		} else {
			next++
		}
		if i < 0 || i >= len(parts) {
			return tag
		}
		return parts[i]
	})
}

// load reads a language's catalog: the embedded copy, with the locale folder's
// file laid over it entry by entry. The folder therefore never has to repeat a
// shipped translation: it carries only the strings it retranslates, and every
// key it leaves out keeps the embedded one. A malformed external file degrades
// to embedded rather than making the language unusable.
func load(code string) (*catalog, error) {
	dir := selectLocalesFolder(code)

	source := "embedded"
	entries, embeddedErr := readEmbeddedCatalog(code)
	if entries == nil {
		entries = make(map[string]string)
	}
	if dir != "" {
		filename := filepath.Join(dir, code+".json")
		if ext, readErr := os.ReadFile(filename); readErr == nil {
			var over map[string]string
			if perr := json.Unmarshal(ext, &over); perr != nil {
				// The folder's file is broken, so the language keeps what ships:
				// a half-written edit must not blank the catalog.
				note("lang=%s catalog=external %s: %v", code, filename, perr)
			} else {
				if embeddedErr == nil {
					source = "embedded+external"
				} else {
					// No embedded copy at all: the folder is this language's
					// only source, which is how a new code is added.
					source = "external"
				}
				entries = mergeEntries(entries, over)
				embeddedErr = nil
			}
		}
	}
	if embeddedErr != nil {
		return nil, embeddedErr
	}
	note("lang=%s catalog=%s", code, source)
	return build(code, entries), nil
}

// readEmbeddedCatalog reads the shipped catalog of a code. The two errors keep
// the wording the load path has always reported, because a broken embedded
// catalog is a build defect the operator reads verbatim.
func readEmbeddedCatalog(code string) (map[string]string, error) {
	data, err := locales.ReadFile("locales/" + code + ".json")
	if err != nil {
		return nil, fmt.Errorf("nanolathe: language %q: logical path i18n/locales/%s.json, providers searched [embedded], expected a translation catalog", code, code)
	}
	var entries map[string]string
	if perr := json.Unmarshal(data, &entries); perr != nil {
		return nil, fmt.Errorf("nanolathe: language %q catalog: logical path i18n/locales/%s.json, providers searched [embedded], expected a JSON object of strings: %w", code, code, perr)
	}
	return entries, nil
}

// mergeEntries lays an external catalog over the embedded one: the folder wins
// on every key it translates, and an empty value is an unfinished line rather
// than a deletion, so the shipped string stays. Nothing is mutated in place, so
// the same embedded map can seed the next load.
func mergeEntries(embedded, external map[string]string) map[string]string {
	merged := make(map[string]string, len(embedded)+len(external))
	for k, v := range embedded {
		merged[k] = v
	}
	for k, v := range external {
		if v == "" {
			continue
		}
		merged[k] = v
	}
	return merged
}

// build compiles a catalog's entries: exact strings and {} patterns.
func build(code string, entries map[string]string) *catalog {
	c := &catalog{language: code, exact: make(map[string]string, len(entries)), cache: make(map[string]string)}
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	// Longer patterns first, so a specific sentence wins over a general one.
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		v := entries[k]
		if v == "" {
			continue
		}
		holes := hole.FindAllStringIndex(k, -1)
		if holes == nil {
			c.exact[k] = v
			continue
		}
		var re strings.Builder
		re.WriteString("^")
		last := 0
		for _, h := range holes {
			re.WriteString(regexp.QuoteMeta(k[last:h[0]]))
			if k[h[0]:h[1]] == "{#}" {
				re.WriteString(`(-?[0-9][0-9.,]*)`)
			} else {
				re.WriteString(`(.+?)`)
			}
			last = h[1]
		}
		re.WriteString(regexp.QuoteMeta(k[last:]) + "$")
		c.patterns = append(c.patterns, pattern{
			re:          regexp.MustCompile(re.String()),
			prefix:      k[:holes[0][0]],
			translation: v,
		})
	}
	return c
}

func LanguageNeedCJK(language string) bool {
	for _, l := range Languages {
		if l.Code == language {
			if l.IsCJK {
				return true
			}
		}
	}
	return false
}
func I18nLanguageNeedCJK() bool {
	return LanguageNeedCJK(Language())
}

// selectLocalesFolder returns the locale folder serving code, or "" when the
// embedded files are all there is.
func selectLocalesFolder(code string) string {
	for i := range Languages {
		if Languages[i].Code == code {
			return Languages[i].Folder
		}
	}
	return ""
}

// scanNotes carries what the locale scan and catalog load observed. The
// startup report prints them; nothing here prints by itself.
var scanNotes []string

func note(format string, args ...any) {
	scanNotes = append(scanNotes, fmt.Sprintf("nanolathe: i18n: "+format, args...))
}

// Notes returns the lines written since the last reset.
func Notes() []string { return scanNotes }

// Folder returns the locale folder overriding code, or "" when the embedded
// assets are all that language has.
func Folder(code string) string {
	for i := range Languages {
		if Languages[i].Code == code {
			return Languages[i].Folder
		}
	}
	return ""
}
