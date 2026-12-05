package content

// Translation data lives beside the player's language, never inside the
// catalog: catalog entries keep the authored English strings, so the catalog
// hash and save hashes stay language independent. Draw-time call sites query
// this pack with i18n.Language() through the helpers in internal/hud/labels.go.
//
// Two channels are deliberately absent here:
//   - retail gamedata/translate.tdf: UI strings come from internal/i18n alone,
//     so this pack carries content names and briefings only.
//   - in-place catalog rewriting: nothing mutates the catalog after load.

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
	"github.com/nanolathe-gg/nanolathe/vfs"
)

type WeaponTranslation struct {
	Name     string
	NameFrom string
}

type UnitTranslation struct {
	Name            string
	Description     string
	NameFrom        string
	DescriptionFrom string
}

type CampaignTranslation struct {
	Code string
	Name string
}

type MissionTranslation struct {
	Code         string
	Name         string
	File         string
	CampaignCode string
	Briefing     []byte
}

type BriefTranslation struct {
	Name string
	Text []byte
}

// FeatureTranslation is the feature translation shape: Code is the authored
// description the entry was written for, Text is the displayed description.
type FeatureTranslation struct {
	Code string
	Text string
}

type LanguagePack struct {
	Briefs    map[string]BriefTranslation
	Units     map[string]UnitTranslation
	Missions  map[string]MissionTranslation
	Campaigns map[string]CampaignTranslation
	Weapons   map[string]WeaponTranslation
	Features  map[string]FeatureTranslation
	Full      bool
}

type TranslationPack struct {
	mu sync.RWMutex

	looseDir string
	modeName string

	transFS *vfs.FS
	gameFS  vfs.FSOps

	Packs map[string]*LanguagePack
	Order []string

	// notes are load diagnostics: one entry per translation file that was
	// attempted and did not load, plus parse failures. Success stays silent, so
	// a skipped pack shows up in the startup report instead of disappearing.
	notes []string
}

var GlobalTranslations = &TranslationPack{
	Packs: make(map[string]*LanguagePack),
}

func newLanguagePack() *LanguagePack {
	return &LanguagePack{
		Briefs:    make(map[string]BriefTranslation),
		Units:     make(map[string]UnitTranslation),
		Missions:  make(map[string]MissionTranslation),
		Campaigns: make(map[string]CampaignTranslation),
		Weapons:   make(map[string]WeaponTranslation),
		Features:  make(map[string]FeatureTranslation),
	}
}

func normalizeLang(lang string) string {
	return strings.ToLower(strings.TrimSpace(lang))
}

// packLocked returns the pack for lang, creating it when absent. Callers must
// hold p.mu for writing.
func (p *TranslationPack) packLocked(lang string) *LanguagePack {
	if p.Packs == nil {
		p.Packs = make(map[string]*LanguagePack)
	}
	lang = normalizeLang(lang)
	if lp, ok := p.Packs[lang]; ok {
		return lp
	}
	lp := newLanguagePack()
	p.Packs[lang] = lp
	return lp
}

// notef records one load diagnostic. Callers hold the write lock.
func (p *TranslationPack) notef(format string, args ...any) {
	p.notes = append(p.notes, fmt.Sprintf(format, args...))
}

// Diagnostics returns the load notes, oldest first.
func (p *TranslationPack) Diagnostics() []string {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]string(nil), p.notes...)
}

// ============================================================================
// Lookups (content names fall back to English, campaigns and briefs do not)
// ============================================================================

func (p *TranslationPack) GetUnit(lang, unitKey string) (UnitTranslation, bool) {
	if p == nil {
		return UnitTranslation{}, false
	}
	key := CanonicalKey(unitKey)
	if key == "" {
		return UnitTranslation{}, false
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	if lp, ok := p.Packs[normalizeLang(lang)]; ok {
		if t, found := lp.Units[key]; found {
			return t, true
		}
	}
	if !strings.EqualFold(normalizeLang(lang), "english") {
		if lp, ok := p.Packs["english"]; ok {
			if t, found := lp.Units[key]; found {
				return t, true
			}
		}
	}
	return UnitTranslation{}, false
}

func (p *TranslationPack) GetWeapon(lang, weaponKey string) (WeaponTranslation, bool) {
	if p == nil {
		return WeaponTranslation{}, false
	}
	key := CanonicalKey(weaponKey)
	if key == "" {
		return WeaponTranslation{}, false
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	if lp, ok := p.Packs[normalizeLang(lang)]; ok {
		if t, found := lp.Weapons[key]; found {
			return t, true
		}
	}
	if !strings.EqualFold(normalizeLang(lang), "english") {
		if lp, ok := p.Packs["english"]; ok {
			if t, found := lp.Weapons[key]; found {
				return t, true
			}
		}
	}
	return WeaponTranslation{}, false
}

// GetFeature looks up a feature description by the authored description; the
// store is keyed by CanonicalKey, so casing and spacing differences between
// the catalog and the translation file still match.
func (p *TranslationPack) GetFeature(lang, featureKey string) (FeatureTranslation, bool) {
	if p == nil {
		return FeatureTranslation{}, false
	}
	key := CanonicalKey(featureKey)
	if key == "" {
		return FeatureTranslation{}, false
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	if lp, ok := p.Packs[normalizeLang(lang)]; ok {
		if t, found := lp.Features[key]; found {
			return t, true
		}
	}
	if !strings.EqualFold(normalizeLang(lang), "english") {
		if lp, ok := p.Packs["english"]; ok {
			if t, found := lp.Features[key]; found {
				return t, true
			}
		}
	}
	return FeatureTranslation{}, false
}

// GetCampaign never falls back: a campaign name either has a translation in
// the selected language or the caller keeps the authored name.
func (p *TranslationPack) GetCampaign(lang, code string) (CampaignTranslation, bool) {
	if p == nil || code == "" {
		return CampaignTranslation{}, false
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	lp, ok := p.Packs[normalizeLang(lang)]
	if !ok {
		return CampaignTranslation{}, false
	}
	key := strings.TrimSuffix(strings.TrimSpace(code), ".tdf")
	c, ok := lp.Campaigns[key]
	return c, ok
}

// GetMission never falls back.
func (p *TranslationPack) GetMission(lang, otaFile string) (MissionTranslation, bool) {
	if p == nil || otaFile == "" {
		return MissionTranslation{}, false
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	lp, ok := p.Packs[normalizeLang(lang)]
	if !ok {
		return MissionTranslation{}, false
	}
	key := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(otaFile)), ".ota")
	m, ok := lp.Missions[key]
	return m, ok
}

// GetBrief never falls back.
func (p *TranslationPack) GetBrief(lang, briefName string) (BriefTranslation, bool) {
	if p == nil || briefName == "" {
		return BriefTranslation{}, false
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	lp, ok := p.Packs[normalizeLang(lang)]
	if !ok {
		return BriefTranslation{}, false
	}
	key := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(briefName)), ".txt")
	b, ok := lp.Briefs[key]
	return b, ok
}

// Languages is the load order, English first, for the language picker.
func (p *TranslationPack) Languages() []string {
	if p == nil {
		return nil
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	return append([]string(nil), p.Order...)
}

// GetPack exposes a pack for startup diagnostics. Callers must not mutate it.
func (p *TranslationPack) GetPack(lang string) (*LanguagePack, bool) {
	if p == nil {
		return nil, false
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	lp, ok := p.Packs[normalizeLang(lang)]
	return lp, ok
}

// ============================================================================
// Load environment
// ============================================================================

func (p *TranslationPack) Clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clearLocked()
}

func (p *TranslationPack) clearLocked() {
	p.Packs = make(map[string]*LanguagePack)
	p.Order = nil
	p.notes = nil
}

// Init mounts the loose locale directory. A previous mount is closed first so
// a reload never leaks the old vfs handle.
func (p *TranslationPack) Init(looseDir string, sel string, gameFS vfs.FSOps) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.initLocked(looseDir, sel, gameFS)
}

func (p *TranslationPack) initLocked(looseDir string, sel string, gameFS vfs.FSOps) error {
	p.clearLocked()
	p.closeLocked()

	p.looseDir = looseDir
	p.modeName = sel
	p.gameFS = gameFS

	tmp := vfs.New()
	if err := tmp.MountDirectory(looseDir, 5000); err != nil {
		tmp.Close()
		return fmt.Errorf("i18n: mounting locale directory: %w", err)
	}
	p.transFS = tmp
	return nil
}

func (p *TranslationPack) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closeLocked()
}

func (p *TranslationPack) closeLocked() {
	if p.transFS != nil {
		p.transFS.Close()
		p.transFS = nil
	}
	p.gameFS = nil
}

// ============================================================================
// Load entry point
// ============================================================================

// LoadAll reads the whole language tree and publishes it in one step: the write
// lock is held for the entire load, so a concurrent lookup sees either the old
// tables or the complete new ones, never a half filled pack.
func (p *TranslationPack) LoadAll(looseDir string, sel string, gameFS vfs.FSOps) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := p.initLocked(looseDir, sel, gameFS); err != nil {
		fmt.Fprintf(os.Stderr, "nanolathe: i18n: %v\n", err)
		return
	}
	defer p.closeLocked()

	p.loadAllLocked()
}

func (p *TranslationPack) loadAllLocked() {
	// 1. Authored data from the game itself (FBI Name/Description fields).
	p.loadGameNativeUnits()

	// 2. Locale directories actually present under locales/.
	entries, err := p.transFS.ReadDir(".")
	if err != nil {
		p.notef("reading locale directories: %v", err)
		return
	}

	local := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !e.IsDir {
			continue
		}
		if lang := normalizeLang(e.Path); lang != "" {
			local[lang] = true
		}
	}

	// 3. Known languages in i18n.Languages order, then any unknown directory.
	order := make([]string, 0, len(p.Packs)+len(local))
	for _, def := range i18n.Languages {
		code := normalizeLang(def.Code)
		if local[code] {
			p.loadAllForLang(code)
			delete(local, code)
		}
		if _, ok := p.Packs[code]; ok {
			order = append(order, code)
		}
	}

	rest := make([]string, 0, len(local))
	for lang := range local {
		rest = append(rest, lang)
	}
	sort.Strings(rest)
	for _, lang := range rest {
		p.loadAllForLang(lang)
		order = append(order, lang)
	}

	// 4. Packs that only the native extraction filled still need an order slot.
	seen := make(map[string]bool, len(order))
	for _, lang := range order {
		seen[lang] = true
	}
	stray := make([]string, 0)
	for lang := range p.Packs {
		if !seen[lang] {
			stray = append(stray, lang)
		}
	}
	sort.Strings(stray)
	p.Order = append(order, stray...)
}

// ============================================================================
// Loading internals. Every function below requires p.mu held for writing.
// ============================================================================

func (p *TranslationPack) loadAllForLang(lang string) {
	lp := p.packLocked(lang)

	// English briefing base first, so a locale that only ships a few briefs
	// still has the original text underneath.
	p.fillNativeBriefs(lp)

	p.loadUnits(lang, "ota")
	p.loadCampaignsAndMissions(lang, "ota")
	p.loadWeapons(lang, "ota")
	p.loadFeatureTranslations(lang, "ota")
	p.loadHelpTranslations(lang, "ota")

	if p.modeName != "" && p.modeName != "ota" {
		p.loadUnits(lang, p.modeName)
		p.loadCampaignsAndMissions(lang, p.modeName)
		p.loadWeapons(lang, p.modeName)
		p.loadFeatureTranslations(lang, p.modeName)
		p.loadHelpTranslations(lang, p.modeName)
	}
	lp.Full = true
}

// noteMissing records a translation file that could not be read. Only the base
// tree reports absence: a mod that ships no locale files is expected, and
// logging every mod would bury the one line that matters.
func (p *TranslationPack) noteMissing(kind, path, modName string, err error) {
	if modName != "ota" {
		return
	}
	p.notef("%s %s: %v", kind, path, err)
}

func (p *TranslationPack) loadUnits(lang, modName string) {
	path := filepath.Join(lang, "loose", "translation/mods", modName, "units.tdf")
	data, err := p.transFS.ReadFileLimit(path, 4<<20)
	if err != nil {
		p.noteMissing("units", path, modName, err)
		return
	}
	doc, err := formats.ParseTDF(data)
	if err != nil || doc.Root == nil {
		p.notef("units %s: parse: %v", path, err)
		return
	}

	lp := p.packLocked(lang)
	for _, section := range doc.Root.Sections() {
		unitKey := CanonicalKey(section.OriginalName)
		if unitKey == "" {
			continue
		}

		name, _ := section.StringValue("name", "")
		description, _ := section.StringValue("description", "")
		nameFrom, _ := section.StringValue("name-from", "")
		descriptionFrom, _ := section.StringValue("description-from", "")

		lp.Units[unitKey] = UnitTranslation{
			Name:            strings.TrimSpace(name),
			Description:     strings.TrimSpace(description),
			NameFrom:        strings.TrimSpace(nameFrom),
			DescriptionFrom: strings.TrimSpace(descriptionFrom),
		}
	}
}

// loadGameNativeUnits seeds the English pack from FBI Name/Description and any
// localised <Language>Name fields the retail data ships. Locale files loaded
// afterwards overwrite these entries.
func (p *TranslationPack) loadGameNativeUnits() {
	if p.gameFS == nil {
		return
	}

	entries, err := p.gameFS.ReadDir("units")
	if err != nil {
		return
	}

	for _, e := range entries {
		if e.IsDir || !strings.HasSuffix(strings.ToLower(e.Path), ".fbi") {
			continue
		}

		data, err := p.gameFS.ReadFileLimit(e.Path, 2<<20)
		if err != nil {
			continue
		}

		doc, err := formats.ParseTDF(data)
		if err != nil || doc.Root == nil {
			continue
		}

		sec := doc.Root.Section("UNITINFO")
		if sec == nil {
			sec = doc.Root.Section("unitinfo")
		}
		if sec == nil && len(doc.Root.Sections()) > 0 {
			sec = doc.Root.Sections()[0]
		}
		if sec == nil {
			continue
		}

		unitName, _ := sec.StringValue("UnitName", "")
		unitKey := CanonicalKey(unitName)
		if unitKey == "" {
			unitKey = CanonicalKey(strings.TrimSuffix(filepath.Base(e.Path), ".fbi"))
		}
		if unitKey == "" {
			continue
		}

		name, _ := sec.StringValue("Name", "")
		desc, _ := sec.StringValue("Description", "")
		if name != "" || desc != "" {
			p.packLocked("english").Units[unitKey] = UnitTranslation{
				Name:        strings.TrimSpace(name),
				Description: strings.TrimSpace(desc),
			}
		}

		for _, langDef := range i18n.Languages {
			if langDef.Code == "english" {
				continue
			}
			field := titleField(langDef.Code)
			name, _ := sec.StringValue(field+"Name", "")
			desc, _ := sec.StringValue(field+"Description", "")
			if name != "" || desc != "" {
				p.packLocked(langDef.Code).Units[unitKey] = UnitTranslation{
					Name:        strings.TrimSpace(name),
					Description: strings.TrimSpace(desc),
				}
			}
		}
	}
}

// titleField upper-cases the first ASCII byte, so "chinese" becomes the
// "ChineseName" field name the retail FBI files use.
func titleField(code string) string {
	if code == "" {
		return ""
	}
	b := []byte(code)
	if b[0] >= 'a' && b[0] <= 'z' {
		b[0] -= 'a' - 'A'
	}
	return string(b)
}

func (p *TranslationPack) loadCampaignsAndMissions(lang, modName string) {
	lp := p.packLocked(lang)

	campsRoot := filepath.Join(lang, "loose", "translation/mods", modName, "camps")
	campaignsDir := filepath.Join(campsRoot, "camps")
	briefsDir := filepath.Join(campsRoot, "briefs")

	if entries, err := p.transFS.ReadDir(briefsDir); err == nil {
		for _, e := range entries {
			if e.IsDir || !strings.HasSuffix(strings.ToLower(e.Path), ".txt") {
				continue
			}
			if data, err := p.transFS.ReadFileLimit(e.Path, 4<<20); err == nil {
				key := strings.ToLower(strings.TrimSuffix(filepath.Base(e.Path), filepath.Ext(e.Path)))
				lp.Briefs[key] = BriefTranslation{Name: key, Text: data}
			}
		}
	}

	missionNames := make(map[string]string)
	missionsPath := filepath.Join(campsRoot, "missions.tdf")
	if data, err := p.transFS.ReadFileLimit(missionsPath, 1<<20); err == nil {
		if doc, err := formats.ParseTDF(data); err == nil && doc.Root != nil {
			for _, sec := range doc.Root.Sections() {
				key := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(sec.Name), ".ota"))
				if name, ok := sec.StringValue("missionname", ""); ok && name != "" {
					missionNames[key] = strings.TrimSpace(name)
				}
			}
		}
	}

	camplistPath := filepath.Join(campaignsDir, "camplist.tdf")
	if data, err := p.transFS.ReadFileLimit(camplistPath, 1<<20); err == nil {
		if doc, err := formats.ParseTDF(data); err == nil && doc.Root != nil {
			for _, sec := range doc.Root.Sections() {
				campCode := strings.TrimSpace(sec.Name)
				if name, ok := sec.StringValue("campaignname", ""); ok && name != "" {
					lp.Campaigns[campCode] = CampaignTranslation{
						Code: campCode,
						Name: strings.TrimSpace(name),
					}
				}
			}
		}
	}

	entries, err := p.transFS.ReadDir(campaignsDir)
	if err != nil {
		return
	}

	processTDF := func(data []byte, fileName string) {
		doc, err := formats.ParseTDF(data)
		if err != nil || doc.Root == nil {
			return
		}

		for _, sec := range doc.Root.Sections() {
			var mFile, mName string
			if strings.HasPrefix(strings.ToUpper(sec.Name), "MISSION") {
				mName, _ = sec.StringValue("missionname", "")
				mFile, _ = sec.StringValue("missionfile", "")
			} else if strings.HasSuffix(strings.ToLower(sec.Name), ".ota") {
				mFile = sec.Name
				mName, _ = sec.StringValue("missionname", "")
			}

			mFile = strings.TrimSpace(mFile)
			if mFile == "" {
				continue
			}

			otaKey := strings.ToLower(strings.TrimSuffix(mFile, ".ota"))

			translatedName := mName
			if overrideName, ok := missionNames[otaKey]; ok {
				translatedName = overrideName
			}

			var briefing []byte
			briefName := p.extractBriefName(mFile)
			if briefName == "" {
				briefName = otaKey
			}
			briefKey := strings.ToLower(strings.TrimSuffix(filepath.Base(briefName), filepath.Ext(briefName)))
			if b, ok := lp.Briefs[briefKey]; ok {
				briefing = b.Text
			}

			lp.Missions[otaKey] = MissionTranslation{
				Code:         mFile,
				Name:         strings.TrimSpace(translatedName),
				CampaignCode: fileName,
				Briefing:     briefing,
			}
		}
	}

	for _, e := range entries {
		if e.IsDir || !strings.HasSuffix(strings.ToLower(e.Path), ".tdf") {
			continue
		}
		baseName := filepath.Base(e.Path)
		if strings.EqualFold(baseName, "camplist.tdf") {
			continue
		}

		data, err := p.transFS.ReadFileLimit(e.Path, 4<<20)
		if err != nil {
			continue
		}
		fileName := strings.TrimSuffix(baseName, filepath.Ext(baseName))
		processTDF(data, fileName)
	}
}

func (p *TranslationPack) extractBriefName(otaFile string) string {
	if otaFile == "" || p.gameFS == nil {
		return ""
	}

	otaPath := filepath.Join("maps", otaFile)
	data, err := p.gameFS.ReadFileLimit(otaPath, 4<<20)
	if err != nil {
		return ""
	}

	doc, err := formats.ParseTDF(data)
	if err != nil || doc.Root == nil {
		return ""
	}

	header := doc.Root.Section("GlobalHeader")
	if header == nil {
		header = doc.Root.Section("HEADER")
	}
	if header != nil {
		if brief, ok := header.StringValue("brief", ""); ok && brief != "" {
			return strings.TrimSpace(brief)
		}
	}

	return ""
}

// fillNativeBriefs copies the authored briefings from camps/briefs into the
// pack as a base layer; an existing key is never overwritten, so locale files
// loaded later win.
func (p *TranslationPack) fillNativeBriefs(lp *LanguagePack) {
	if p.gameFS == nil || lp == nil {
		return
	}
	briefsDir := filepath.Join("camps", "briefs")
	entries, err := p.gameFS.ReadDir(briefsDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir || !strings.HasSuffix(strings.ToLower(e.Path), ".txt") {
			continue
		}
		key := strings.ToLower(strings.TrimSuffix(filepath.Base(e.Path), filepath.Ext(e.Path)))
		if key == "" {
			continue
		}
		if _, exists := lp.Briefs[key]; exists {
			continue
		}
		data, err := p.gameFS.ReadFileLimit(e.Path, 4<<20)
		if err != nil {
			continue
		}
		lp.Briefs[key] = BriefTranslation{Name: key, Text: data}
	}
}

func (p *TranslationPack) loadWeapons(lang, modName string) {
	path := filepath.Join(lang, "loose", "translation/mods", modName, "weapons.tdf")
	data, err := p.transFS.ReadFileLimit(path, 4<<20)
	if err != nil {
		p.noteMissing("weapons", path, modName, err)
		return
	}
	doc, err := formats.ParseTDF(data)
	if err != nil || doc.Root == nil {
		p.notef("weapons %s: parse: %v", path, err)
		return
	}

	lp := p.packLocked(lang)
	for _, section := range doc.Root.Sections() {
		weaponKey := CanonicalKey(section.OriginalName)
		if weaponKey == "" {
			continue
		}

		name, _ := section.StringValue("name", "")
		nameFrom, _ := section.StringValue("name-from", "")

		lp.Weapons[weaponKey] = WeaponTranslation{
			Name:     strings.TrimSpace(name),
			NameFrom: strings.TrimSpace(nameFrom),
		}
	}
}

// loadFeatureTranslations reads features.tdf. Sections are named by the
// authored description and only carry the translation, for example:
//
//	[Exp ConsKbot Wreck]
//	{
//	    translation=实验建造机甲残骸;
//	}
//
// The map is keyed by CanonicalKey so GetFeature matches the catalog string;
// features that share an authored description collapse into one entry, which
// is the intended behaviour (the retail file does the same).
// loadHelpTranslations hands one mod's loose help table to the i18n package,
// which owns the in-memory catalog the painter looks captions up in. The rows
// are merged there only; no catalog file is rewritten, and the key column of
// the authored table never reaches a lookup because the table this reads is
// already the translated one (section = source phrase, Translation = wording).
func (p *TranslationPack) loadHelpTranslations(lang, modName string) {
	path := filepath.Join(lang, "loose", "translation", "mods", modName, "help.tdf")
	count, err := i18n.LoadHelpTable(p.transFS, path, lang)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[Translation] %v\n", err)
		return
	}
	if count > 0 {
		fmt.Printf("[Translation]   - [%s] 载入 Help 翻译 %d 项 (%s)\n", lang, count, path)
	}
}

func (p *TranslationPack) loadFeatureTranslations(lang, modName string) {
	path := filepath.Join(lang, "loose", "translation/mods", modName, "features.tdf")
	data, err := p.transFS.ReadFileLimit(path, 4<<20)
	if err != nil {
		p.noteMissing("features", path, modName, err)
		return
	}
	doc, err := formats.ParseTDF(data)
	if err != nil || doc.Root == nil {
		p.notef("features %s: parse: %v", path, err)
		return
	}

	lp := p.packLocked(lang)
	for _, section := range doc.Root.Sections() {
		authored := strings.TrimSpace(section.OriginalName)
		text, ok := section.StringValue("translation", "")
		text = strings.TrimSpace(text)
		if authored == "" || !ok || text == "" {
			continue
		}

		// Code keeps the authored description so a later re-translation can
		// trace the entry back to what it was written for.
		lp.Features[CanonicalKey(authored)] = FeatureTranslation{
			Code: authored,
			Text: text,
		}
	}
}

// captureEnglishBase registers a freshly compiled English catalog as the
// english pack's authored base. It runs once per compile, never per frame, and
// takes the write lock because draw paths may already be reading.
//
// It must be called after LoadAll: LoadAll replaces the pack map wholesale, so
// a base captured before it would be discarded.
func captureEnglishBase(c *Catalog) {
	if c == nil {
		return
	}
	p := GlobalTranslations
	p.mu.Lock()
	defer p.mu.Unlock()
	en := p.packLocked("english")

	for _, r := range c.unitRecords {
		key := CanonicalKey(r.UnitName)
		if key == "" {
			continue
		}
		en.Units[key] = UnitTranslation{
			Name: r.Name, Description: r.Description,
			NameFrom: r.Name, DescriptionFrom: r.Description,
		}
	}

	for _, w := range c.Weapons {
		key := w.DefinitionHeader.CanonicalKey
		if key == "" {
			continue
		}
		en.Weapons[key] = WeaponTranslation{Name: w.Name, NameFrom: w.Name}
	}

	for _, f := range c.Features {
		desc := f.Description
		key := CanonicalKey(desc)
		if key == "" {
			continue
		}
		// Code keeps the authored description; Text is the same string here
		// because this is the English base, not a translation.
		en.Features[key] = FeatureTranslation{Code: desc, Text: desc}
	}
}

// LocaleDir is the loose locale root this pack was mounted from.
func (p *TranslationPack) LocaleDir() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.looseDir
}

// DumpPendingTranslations writes the translation work list beside the language
// tree it belongs to: <locales>/<lang>/pending.tsv. It overwrites on every
// compile, so the file always describes the catalog that was just built.
//
// The list reads the pack directly rather than through GetUnit/GetWeapon/
// GetFeature: those fall back to the english base, which captureEnglishBase
// fills with the whole catalog, so every lookup would report a hit.
func DumpPendingTranslations(cat *Catalog) (path string, missing, stale int, err error) {
	if cat == nil {
		return "", 0, 0, fmt.Errorf("i18n: pending list needs a catalog")
	}

	lang := normalizeLang(i18n.Language())
	if lang == i18n.English {
		// A CJK catalog is applied only after its glyph atlases finish loading,
		// which is after catalog compile, so i18n.Language() is still english
		// here. Fall back to the first loaded non-English pack: that is the
		// language the player actually selected, and the one the list is for.
		for _, l := range GlobalTranslations.Languages() {
			if l != i18n.English {
				lang = l
				break
			}
		}
	}

	root := GlobalTranslations.LocaleDir()
	if root == "" {
		return "", 0, 0, fmt.Errorf("i18n: locale directory is not mounted")
	}
	if lang == "" {
		return "", 0, 0, fmt.Errorf("i18n: no language selected")
	}

	// The list belongs to the mod tree it describes, so it lands beside the
	// units.tdf and weapons.tdf it is diffed against. Retail has no mod id and
	// reads the base tree, which is stored under "ota".
	mod := normalizeLang(GlobalTranslations.modeName)
	if mod == "" || mod == "none" {
		mod = "ota"
	}

	dir := filepath.Join(root, lang, "loose", "translation", "mods", mod)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, 0, err
	}
	path = filepath.Join(dir, "pending.tsv")

	path = filepath.Join(dir, "pending.tsv")

	f, err := os.Create(path)
	if err != nil {
		return path, 0, 0, err
	}
	defer f.Close()

	lp, _ := GlobalTranslations.GetPack(lang)
	bw := bufio.NewWriter(f)
	row := func(kind, key, name, desc, status string) {
		fmt.Fprintf(bw, "%s\t%s\t%s\t%s\t%s\n",
			quoteField(kind), quoteField(key), quoteField(name), quoteField(desc), quoteField(status))
	}

	row("kind", "key", "name", "description", "status")

	// Units. The section key is the internal unit id, the same string GetUnit
	// receives at draw time.
	for _, r := range cat.unitRecords {
		if r == nil {
			continue
		}
		key := CanonicalKey(r.UnitName)
		if key == "" {
			continue
		}
		var e UnitTranslation
		found := false
		if lp != nil {
			e, found = lp.Units[key]
		}
		switch {
		case !found || strings.TrimSpace(e.Name) == "":
			missing++
			row("unit", r.UnitName, r.Name, r.Description, "missing")
		case strings.TrimSpace(e.NameFrom) != strings.TrimSpace(r.Name),
			strings.TrimSpace(e.DescriptionFrom) != strings.TrimSpace(r.Description):
			stale++
			row("unit", r.UnitName, r.Name, r.Description, "stale")
		}
	}

	// Weapons. The key is the definition section name, not the display name.
	for i := range cat.Weapons {
		w := cat.Weapons[i]
		key := w.DefinitionHeader.CanonicalKey
		if key == "" {
			continue
		}
		var e WeaponTranslation
		found := false
		if lp != nil {
			e, found = lp.Weapons[CanonicalKey(key)]
		}
		switch {
		case !found || strings.TrimSpace(e.Name) == "":
			missing++
			row("weapon", key, w.Name, "", "missing")
		case strings.TrimSpace(e.NameFrom) != strings.TrimSpace(w.Name):
			stale++
			row("weapon", key, w.Name, "", "stale")
		}
	}

	// Features are keyed by the authored description and carry no from field,
	// so only absence counts here.
	descs := make([]string, 0, len(cat.Features))
	for _, fd := range cat.Features {
		if fd == nil {
			continue
		}
		if desc := strings.TrimSpace(fd.Description); desc != "" {
			descs = append(descs, desc)
		}
	}
	sort.Strings(descs)
	for _, desc := range descs {
		key := CanonicalKey(desc)
		if key == "" {
			continue
		}
		if lp != nil {
			if _, ok := lp.Features[key]; ok {
				continue
			}
		}
		missing++
		row("feature", desc, "", desc, "missing")
	}

	if err := bw.Flush(); err != nil {
		return path, missing, stale, err
	}
	return path, missing, stale, f.Close()
}

// quoteField keeps one value inside one quoted column: tabs, carriage returns
// and newlines flatten to spaces, an embedded double quote is doubled, and the
// whole field is wrapped in quotes so column boundaries stay readable even
// when the text contains spaces.
func quoteField(s string) string {
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, `"`, `""`)
	return `"` + s + `"`
}
