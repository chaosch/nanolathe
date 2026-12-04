package i18n

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

func defaultLocalesDir() (string, bool) {
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "nanolathe", "locales"), true
}

func CreateLocalesDir() (string, bool) {
	if localesDir, r := defaultLocalesDir(); r {
		if exist, _ := DirExists(localesDir); exist {
			//createExampleLocale(localesDir)
			return localesDir, true
		}
		if err := os.MkdirAll(localesDir, 0755); err != nil {
			return localesDir, false
		}
		// 【新增】：順便建立範例目錄
		//createExampleLocale(localesDir)
		return localesDir, true
	}
	return "", false
}

func DirExists(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return info.IsDir(), nil
}

// ScanExternalLocales scans the locales root and updates Languages: an
// external folder overrides the embedded entry of the same code, and a code
// with no embedded entry becomes a new language. The embedded data stays as
// the per-file fallback, so a folder without every file is still usable.
// ScanExternalLocales scans the locales root and updates Languages: a folder
// of the same code overrides the embedded entry, an unknown code becomes a new
// language. cjk is a build capability, so external metadata never sets it.
func ScanExternalLocales() error {
	scanNotes = nil

	localesDir, ok := CreateLocalesDir()
	if !ok {
		return nil
	}

	entries, err := os.ReadDir(localesDir)
	if err != nil {
		note("locales=%q: read dir: %v", localesDir, err)
		return nil
	}

	var overridden, added, skipped []string

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		code := entry.Name()
		folderPath := filepath.Join(localesDir, code)

		if _, err := os.Stat(filepath.Join(folderPath, code+".json")); os.IsNotExist(err) {
			skipped = append(skipped, code)
			continue
		}

		langName := code
		englishName := code
		isCJK := LanguageNeedCJK(code)
		var metaCJK *bool

		if data, err := os.ReadFile(filepath.Join(folderPath, "language.json")); err == nil {
			var meta struct {
				Name        string `json:"name"`
				EnglishName string `json:"englishName"`
				CJK         *bool  `json:"cjk"`
			}
			if err := json.Unmarshal(data, &meta); err != nil {
				note("%s: language.json: %v", code, err)
			} else {
				if meta.Name != "" {
					langName = meta.Name
				}
				if meta.EnglishName != "" {
					englishName = meta.EnglishName
				}
				metaCJK = meta.CJK
			}
		}

		idx := -1
		for i, l := range Languages {
			if l.Code == code {
				idx = i
				break
			}
		}

		if idx == -1 && metaCJK != nil && *metaCJK {
			// A new language may declare CJK only with the atlases it needs.
			if hasCJKAssets(folderPath) {
				isCJK = true
			} else {
				note("%s: cjk=true ignored: no *-cjk assets", code)
			}
		}

		scaned := struct {
			Code, Name, Folder string
			IsCJK              bool
			EnglishName        string
		}{
			Code:        code,
			Name:        langName,
			Folder:      folderPath,
			IsCJK:       isCJK,
			EnglishName: englishName,
		}

		if idx == -1 {
			Languages = append(Languages, scaned)
			added = append(added, code)
			continue
		}

		if metaCJK != nil && *metaCJK != Languages[idx].IsCJK {
			note("%s: cjk ignored: build says %t", code, Languages[idx].IsCJK)
		}
		Languages[idx].Folder = folderPath
		overridden = append(overridden, code)
	}

	note("locales=%q overridden=%v added=%v skipped=%v", localesDir, overridden, added, skipped)
	return nil
}

// hasCJKAssets reports whether the folder carries any of the atlas files a CJK
// language draws with; without them the declaration would fail at first draw.
func hasCJKAssets(folderPath string) bool {
	for _, name := range []string{"display-cjk.json", "body-cjk.json", "tiny-cjk.json", "normal-cjk.json", "small-cjk.json"} {
		if _, err := os.Stat(filepath.Join(folderPath, name)); err == nil {
			return true
		}
	}
	return false
}
