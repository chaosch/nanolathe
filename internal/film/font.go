package film

import (
	"bytes"
	"encoding/json"
	"github.com/nanolathe-gg/nanolathe/formats"
	"image"
	"image/png"
	"strings"
	"sync"
	"sync/atomic"
)

// tierFrameKey names one in-game frame of a glyph. The tier alone is not
// enough: the caller picks the advance from its own metrics, so the same
// glyph can need a wider frame at one site than at another. Placement is not
// part of the key any more — CJK atlas frames carry no GAF bearing and are
// drawn at a fixed offset below the pen, so the frame no longer stores a
// per-caller YOffset.
type tierFrameKey struct {
	tier    string
	advance uint16
}

type AtlasGlyph struct {
	X, Y, W, H int
	Left, Top  int
	Advance    float64
	// Scale is how many face units one atlas pixel covers; zero means one.
	// tools/film-font-cjk writes it for glyphs it rasterizes below the atlas
	// resolution the Latin faces use.
	Scale       float64
	Levels      []*image.Gray
	cachedFrame *formats.GAFFrame                  // cache
	tierFrames  map[tierFrameKey]*formats.GAFFrame // cache by tier and metrics
}

// Units is how many face Units one atlas texel of the Glyph covers.
func (g *AtlasGlyph) Units() float64 {
	if g.Scale == 0 {
		return 1
	}
	return g.Scale
}

type AtlasFace struct {
	Cap     float64
	Glyphs  map[string]*AtlasGlyph
	Kerning map[string]float64
	// Atlas is the decoded sheet for the faces the GPU text path draws from.
	// film stays displayless: it hands the pixels over and the renderer
	// uploads them, so no Ebitengine type appears in this package.
	Atlas image.Image
}

// HasGPUAtlas reports whether this face carries a sheet the renderer can
// upload. Only the GPU-backed tiers set it; the rest are CPU-blitted as before.
func (f *AtlasFace) HasGPUAtlas() bool { return f != nil && f.Atlas != nil }

// loadAtlasFace decodes one atlas pair into coverage mipmaps. name is the
// asset stem: "display" and "body" for the Latin faces, "display-cjk" and
// "body-cjk" for the optional CJK additions. The bytes come from readAsset,
// which the host supplies: embedded in the executable, fetched in the browser.

var gpuAtlasFaces = map[string]bool{"tiny": true, "small": true, "normal": true}

func loadAtlasFace(name string) *AtlasFace {
	metadata, err := readAsset(name + ".json")
	if err != nil {
		panic(err)
	}
	face := new(AtlasFace)
	if err := json.Unmarshal(metadata, face); err != nil {
		panic(err)
	}

	data, err := readAsset(name + ".png")
	if err != nil {
		panic(err)
	}
	atlas, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		panic(err)
	}

	if gpuAtlasFaces[strings.TrimSuffix(name, "-cjk")] {
		face.Atlas = atlas
	}

	ab := atlas.Bounds()
	for _, g := range face.Glyphs {
		if g.W == 0 || g.H == 0 {
			continue
		}

		// A transparent border keeps neighbouring glyphs from bleeding into
		// the filtered edge, and mips keep small captions readable.
		base := image.NewGray(image.Rect(0, 0, g.W+4, g.H+4))
		for ty := 0; ty < g.H; ty++ {
			for tx := 0; tx < g.W; tx++ {
				sx, sy := g.X+tx, g.Y+ty
				if sx < ab.Min.X || sx >= ab.Max.X || sy < ab.Min.Y || sy >= ab.Max.Y {
					continue
				}
				r, gg, bl, a := atlas.At(sx, sy).RGBA()
				if a == 0 {
					continue // transparent stays 0
				}
				// A near-black pixel is the outline the generator draws, kept
				// distinct from transparent with the value 1.
				if r < 8*257 && gg < 8*257 && bl < 8*257 {
					base.Pix[(ty+2)*base.Stride+(tx+2)] = 1
					continue
				}
				// Colour glyphs become NTSC-weighted grey; 0 means transparent,
				// so black ink is lifted to 1.
				gray := uint8((int(r>>8)*299 + int(gg>>8)*587 + int(bl>>8)*114) / 1000)
				if gray == 0 {
					gray = 1
				}
				base.Pix[(ty+2)*base.Stride+(tx+2)] = gray
			}
		}

		g.Levels = append(g.Levels, base)
		for base.Bounds().Dx() > 8 && base.Bounds().Dy() > 8 {
			next := image.NewGray(image.Rect(0, 0, (base.Bounds().Dx()+1)/2, (base.Bounds().Dy()+1)/2))
			for y := 0; y < next.Bounds().Dy(); y++ {
				for x := 0; x < next.Bounds().Dx(); x++ {
					sum := 0
					for dy := 0; dy < 2; dy++ {
						for dx := 0; dx < 2; dx++ {
							sum += int(base.GrayAt(x*2+dx, y*2+dy).Y)
						}
					}
					next.Pix[y*next.Stride+x] = uint8((sum + 2) / 4)
				}
			}
			g.Levels = append(g.Levels, next)
			base = next
		}
	}
	return face
}

// filmFaces is the base pair every language loads: Latin and Cyrillic only.
var filmFaces = sync.OnceValue(func() map[string]*AtlasFace {
	faces := make(map[string]*AtlasFace, 2)
	for _, name := range []string{"display", "body"} {
		faces[name] = loadAtlasFace(name)
	}
	return faces
})

// cjkEnabled gates the optional Chinese face. It is off until a language that
// needs it is selected, so a battle or a menu in English or Ukrainian never
// decodes the CJK atlases or pays for their mipmaps.
var cjkEnabled atomic.Bool

// cjkReady reports whether the Chinese atlases can be read. An embedded build
// has them the moment they are asked for; a browser build waits for its fetch.
var cjkReady atomic.Bool

// A failed optional download leaves the base faces usable. Another explicit
// language selection clears the failure and asks the host to retry.
var cjkFailure atomic.Pointer[error]

// startCJKFetch asks the host to deliver the Chinese atlases. The executable
// has nothing to do; the browser build replaces it with a fetch request.
var startCJKFetch = func() {}

// EnableCJK asks for the Chinese additions to both faces. An embedded build
// merges them on the next lookup; a browser build starts the fetch and merges
// them once the bytes arrive. Calling it more than once is free.
func EnableCJK() {
	if cjkEnabled.CompareAndSwap(false, true) {
		cjkFailure.Store(nil)
		startCJKFetch()
	}
}

// CJKReady reports whether the Chinese glyphs can be drawn yet. A host that has
// to fetch them is not ready the moment it is asked.
func CJKReady() bool { return cjkEnabled.Load() && cjkReady.Load() }

// CJKError reports an optional download failure, cleared by the next request.
func CJKError() error {
	if err := cjkFailure.Load(); err != nil {
		return *err
	}
	return nil
}

// cjkFaces is the base pair with the Chinese additions merged in, built once
// on first use. The CJK atlas carries every glyph it draws, so a key already
// present in the base face keeps the base entry.
var cjkFaces = sync.OnceValue(func() map[string]*AtlasFace {
	faces := make(map[string]*AtlasFace, 2)
	for _, name := range []string{"display", "body", "tiny", "normal", "small"} {
		base := filmFaces()[name]
		cjk := loadAtlasFace(name + "-cjk")
		if base == nil {
			faces[name] = cjk
			continue
		}
		var tex image.Image
		if name != "display" && name != "body" {
			if cjk != nil {
				tex = cjk.Atlas
			}
		}
		if name == "display" || name == "body" {
			// [EN] The large tiers merge the Latin sheet into the CJK one and
			// upload the CJK sheet, which carries both.
			merged := &AtlasFace{
				Cap:     base.Cap,
				Glyphs:  make(map[string]*AtlasGlyph, len(base.Glyphs)+len(cjk.Glyphs)),
				Kerning: base.Kerning,
				Atlas:   cjk.Atlas,
			}
			for k, g := range base.Glyphs {
				merged.Glyphs[k] = g
			}
			for k, g := range cjk.Glyphs {
				if _, ok := merged.Glyphs[k]; !ok {
					merged.Glyphs[k] = g
				}
			}
			faces[name] = merged
		} else {
			merged := &AtlasFace{
				Cap:     base.Cap,
				Glyphs:  make(map[string]*AtlasGlyph, len(base.Glyphs)+len(cjk.Glyphs)),
				Kerning: base.Kerning,
				Atlas:   tex,
			}
			for k, g := range base.Glyphs {
				merged.Glyphs[k] = g
			}
			for k, g := range cjk.Glyphs {
				if _, ok := merged.Glyphs[k]; !ok {
					merged.Glyphs[k] = g
				}
			}
			faces[name] = merged
		}
	}
	note("cjk display=%d body=%d tiny=%d normal=%d small=%d",
		len(faces["display"].Glyphs), len(faces["body"].Glyphs),
		len(faces["tiny"].Glyphs), len(faces["normal"].Glyphs), len(faces["small"].Glyphs))
	return faces
})

func TextFace(name string) *AtlasFace {
	key := "display"
	if name == "body" {
		key = "body"
	}
	if CJKReady() {
		return cjkFaces()[key]
	}
	return filmFaces()[key]
}

// Unsupported characters retain a space's advance, preserving the existing
// script contract instead of collapsing the rest of the line.
func (f *AtlasFace) Glyph(r rune) (*AtlasGlyph, rune) {
	if g, ok := f.Glyphs[string(r)]; ok {
		return g, r
	}
	return f.Glyphs[" "], ' '
}
