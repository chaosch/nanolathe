package client

// FNT text rendering for authored UI surfaces.
//
// Retail contracts implemented here [02 §7][03 §7.1][07 §7][GAP T22] C8:
//
//   - FNT file: four one-byte header fields, then an offset table from its
//     first character code through 255. Offset 0 means absent glyph, skipped
//     in both measurement and drawing.
//     Space (code 32) has non-zero offset, width 7, all-zero bitmap — advances
//     without drawing.
//   - Baseline descender: glyph rows are drawn at y - the signed baseline byte.
//     LoadFNT applies the first-character table bias once when it stores each
//     glyph under its character code [fmt fnt][03 R-FONT-01 §1].
//   - 0x0A (newline) terminates advance: both measurement and drawing stop at
//     the first 0x0A or NUL [02 §7]. Bytes after the terminator are ignored for
//     width and are not drawn.
//   - Text truncation to max width happens before clipping: when a maximum width
//     is supplied and the total glyph advance exceeds it, the string is copied
//     through a bounded 300-byte buffer and trailing bytes are removed until the
//     measured advance fits [07 §7][GAP T22]. Clipping to the indexed framebuffer
//     happens only after truncation.
//   - Glyph bits are 1-bit, most-significant-bit first, packed continuously
//     across rows (not byte-aligned) [fmt fnt]. Set bits write the current text
//     color; clear bits are transparent.
//
// This file writes physical palette indices into the indexed framebuffer that
// client.Frame composes at logical size. GUI semantic colors are resolved
// through the logical map before recording the command; presentation later
// expands these physical indices to RGBA (C7).
//
// No simulation state is read or written here (I6). RNG draw counts shown in
// the overlay are passed in by the caller.

import (
	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/film"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
)

// baselineDescender returns the signed FNT baseline adjustment. Glyph rows are
// drawn at y - descender [03 R-FONT-01 §1].
func baselineDescender(fnt *formats.FNT) int { // [02 §7]
	if fnt == nil {
		return 0
	}
	return int(fnt.Baseline)
}

// glyphFor returns the glyph that retail would use for byte code. LoadFNT
// applies the first-code table bias while constructing Glyphs, so this lookup
// uses the text byte directly [fmt fnt]. Offset 0 (nil entry) means absent.
func glyphFor(fnt *formats.FNT, code int) *formats.FNTGlyph { // [02 §7]
	if fnt == nil || code < 0 || code > 255 {
		return nil
	}
	return fnt.Glyphs[code]
}

// MeasureText returns the pixel advance of one line of FNT text [02 §7][03 §7.1] C8.
//
// It sums glyph Width for each present glyph until the first 0x0A (newline) or
// NUL, skipping absent glyphs (offset 0). Space advances 7 via its glyph
// width; no extra kerning is added.
func MeasureText(fnt *formats.FNT, text string) int { // [02 §7][03 §7.1]
	if fnt == nil || len(text) == 0 {
		return 0
	}
	width := 0
	for i := 0; i < len(text); i++ {
		b := text[i]
		if b == 0x0A || b == 0x00 { // 0x0A terminates advance; NUL also terminates [02 §7]
			break
		}
		g := glyphFor(fnt, int(b))
		if g == nil { // offset 0 means absent glyph [02 §7][03 §7.1]
			continue
		}
		width += int(g.Width)
	}
	return width
}

// MeasureTextLocalized returns the advance of one line of UI text in the face
// the renderer actually draws it with: the CJK atlas while the UI language
// needs CJK, the bitmap FNT otherwise. MeasureText walks bytes and looks each
// byte up in the FNT, so it cannot size a CJK string; callers that centre or
// fit localized text must use this instead.
func MeasureTextLocalized(fnt *formats.FNT, text string) int {
	if fnt == nil || len(text) == 0 {
		return 0
	}
	if !i18n.I18nLanguageNeedCJK() || !hasNonASCII(text) {
		return MeasureText(fnt, text)
	}
	face := cjkMeasureFace(fnt)
	if face == nil {
		// The atlas is not loaded, so nothing will be drawn; keep a rune-
		// based width anyway so the surrounding layout does not collapse.
		width := 0
		for _, r := range text {
			if r == 0x0A || r == 0x00 {
				break
			}
			if r < 0x80 {
				width += MeasureText(fnt, string(r))
			} else {
				width += int(fnt.Height)
			}
		}
		return width
	}
	width := 0.0
	for _, r := range text {
		if r == 0x0A || r == 0x00 {
			break
		}
		if g, ok := face.Glyphs[string(r)]; ok {
			width += g.Advance
		} else {
			width += 8 // the GPU pass advances 8 for a glyph the atlas lacks
		}
	}
	return int(width + 0.5)
}

// hasNonASCII reports whether text needs the CJK atlas at all; a pure ASCII
// caption keeps the bitmap FNT the rest of the interface draws with.
func hasNonASCII(text string) bool {
	for _, r := range text {
		if r >= 0x80 {
			return true
		}
	}
	return false
}

// cjkMeasureFace is the face the GPU text pass draws with: it picks the tier
// from the same 40% top padding gpurender's CJKGlyphs uses, so a measured
// width matches the drawn run. The CPU blit keeps its own 20% layout below.
func cjkMeasureFace(fnt *formats.FNT) *film.AtlasFace {
	if fnt == nil {
		return nil
	}
	const gpuPaddingTopRatio = 0.40
	availH := int(float64(fnt.Height) * (1 - gpuPaddingTopRatio))
	if availH < 1 {
		availH = 1
	}
	return film.TextFaceInGame(PickTier(availH).Name)
}

// cjkTextLayout returns the atlas face and the vertical padding the CJK
// renderer uses for one FNT line. Measurement and drawing share it, so a
// centred CJK caption keeps the metrics the draw pass uses.
func cjkTextLayout(fnt *formats.FNT) (face *film.AtlasFace, padTop, padBottom, availH int) {
	if fnt == nil {
		return nil, 0, 0, 0
	}
	const paddingTopRatio = 0.20
	const paddingBottomRatio = 0.0
	baseH := float64(fnt.Height)
	padTop = int(baseH * paddingTopRatio)
	padBottom = int(baseH * paddingBottomRatio)
	availH = int(baseH) - padTop - padBottom
	if availH < 1 {
		availH = 1
	}
	return film.TextFaceInGame(PickTier(availH).Name), padTop, padBottom, availH
}

// TextBufferBytes is the most bytes the retail truncate-to-width step keeps:
// the 300-byte stack buffer is filled by a bounded copy of at most 299 bytes,
// and a longer string is cut to 299 before the width loop begins [03
// R-FONT-01 §3]. gpurender mirrors the value; the packages do not import one
// another, and text_test.go there cross-checks the two truncators agree.
const TextBufferBytes = 299

// TruncateToWidth implements the retail truncate-to-width contract [07 §7][03
// R-FONT-01 §3][GAP T22] C8.
//
// When maxWidth <= 0 the input is returned unchanged (no limit). Otherwise the
// string is copied through a bounded copy of at most TextBufferBytes bytes and
// trailing bytes are removed until MeasureText fits within maxWidth. This
// happens before any clipping test [07 §7][03 R-FONT-01 §3].
//
// The input is treated as bytes (Windows-1252), not runes; byte 0x0A or NUL
// terminates the measured prefix [02 §7].
func TruncateToWidth(fnt *formats.FNT, text string, maxWidth int) string { // [07 §7][GAP T22]
	if maxWidth <= 0 || fnt == nil || len(text) == 0 {
		return text
	}
	// Bounded copy into the 300-byte stack buffer, which is filled by a copy of
	// at most 299 bytes: a longer string is cut to 299 before the width loop
	// begins [03 R-FONT-01 §3]. The measured prefix ends at the first
	// newline/NUL, but the bytes after that terminator remain harmless data in
	// the bounded text buffer when no width truncation is needed; the draw and
	// measure loops stop at the terminator [02 §7].
	src := text
	if len(src) > TextBufferBytes {
		src = src[:TextBufferBytes]
	}
	// If it already fits, return the bounded copy unchanged; drawing and
	// measurement still stop at the first terminator.
	if MeasureText(fnt, src) <= maxWidth {
		return src
	}
	// Remove trailing bytes one at a time until it fits. Each iteration
	// re-measures exactly as retail does [07 §7].
	for len(src) > 0 && MeasureText(fnt, src) > maxWidth {
		src = src[:len(src)-1]
	}
	return src
}

// drawTextClipped is the FNT rasterizer [02 §7][03 §7.1] C8. It admits the
// entire unadjusted string rectangle against the private clip before applying
// the baseline [03 R-FONT-01 §3].
//
//   - frame is row-major width×height indexed pixels (physical palette indices).
//   - fnt is the bitmap font (*formats.FNT); nil is a no-op.
//   - text is treated as bytes; 0x0A or NUL terminates the advance [02 §7].
//   - x,y is the baseline origin: glyph rows are drawn at y - the signed FNT
//     baseline byte [03 R-FONT-01 §1]. curX advances by glyph Width per present
//     glyph; absent glyphs (offset 0) are skipped [03 §7.1].
//   - maxWidth > 0 enables truncate-to-width before clipping: the string is
//     truncated via TruncateToWidth until its advance fits [07 §7][GAP T22].
//   - color is the indexed color written where glyph bits are set (1-bit,
//     MSB first, packed continuously [fmt fnt]); clear bits are transparent.
//   - The unadjusted whole-string rectangle must fit the inclusive clip bounds.
//     Baseline overrun is bounded only by framebuffer storage [03 R-FONT-01 §3].
//
// The caller has already resolved semantic colors through the logical map
// (C7). No simulation state is touched (I6).
func drawTextClipped(frame []uint8, width, height int, fnt *formats.FNT, text string, x, y, maxWidth int, color byte, clipX, clipY, clipW, clipH int) {
	if len(frame) < width*height || fnt == nil || width <= 0 || height <= 0 || len(text) == 0 {
		return
	}
	if clipW <= 0 || clipH <= 0 {
		return
	}
	clipRight, clipBottom := clipX+clipW, clipY+clipH
	if maxWidth > 0 {
		text = TruncateToWidth(fnt, text, maxWidth)
		if len(text) == 0 {
			return
		}
	}
	// The text rectangle's one-past edge is tested against the clip's last
	// pixel: one column/row of slack is required [03 R-FONT-01 §3]. The
	// baseline is deliberately absent from this test.
	if x < clipX || y < clipY || x+MeasureText(fnt, text) >= clipRight || y+int(fnt.Height) >= clipBottom {
		return
	}
	desc := baselineDescender(fnt) // signed baseline [03 R-FONT-01 §1]
	top := y - desc
	curX := x
	for i := 0; i < len(text); i++ {
		b := text[i]
		if b == 0x0A || b == 0x00 { // 0x0A terminates advance [02 §7][03 §7.1]
			break
		}
		g := glyphFor(fnt, int(b))
		if g == nil { // offset 0 means absent glyph [02 §7][03 §7.1]
			continue
		}
		// Blit 1bpp glyph, MSB first, packed continuously [fmt fnt].
		// Retail allows baseline rows outside the private clip. Bound only
		// host storage here, preserving the documented overrun when in range.
		for gy := 0; gy < int(g.Height); gy++ {
			dy := top + gy
			if dy < 0 || dy >= height {
				continue
			}
			rowBase := dy * width
			for gx := 0; gx < int(g.Width); gx++ {
				if !g.On(gx, gy) {
					continue
				}
				dx := curX + gx
				if dx < 0 || dx >= width {
					continue
				}
				frame[rowBase+dx] = color
			}
		}
		curX += int(g.Width) // advance; space advances 7 via its glyph [03 §7.1]
	}
}

// drawTextClippedCJK 是经典渲染器原生支持中文的实现版本
// drawTextClippedCJK 是经典渲染器原生支持中文的实现版本
// 经典渲染器原生的中文渲染版本
func drawTextClippedCJK(frame []uint8, width, height int, fnt *formats.FNT, text string, x, y, maxWidth int, color byte, clipX, clipY, clipW, clipH int) {
	if len(frame) < width*height || fnt == nil || width <= 0 || height <= 0 || len(text) == 0 {
		return
	}
	if clipW <= 0 || clipH <= 0 {
		return
	}

	// The face and vertical padding come from the same layout the measuring
	// pass uses (cjkTextLayout), so centred and fitted text agrees.
	face, padTop, _, availH := cjkTextLayout(fnt)
	if face == nil {
		return
	}
	tier := PickTier(availH)

	// 2.宽度截断
	if maxWidth > 0 {
		var currentW int
		runes := []rune(text)
		for i, r := range runes {
			g, ok := face.Glyphs[string(r)]
			if ok {
				currentW += int(g.Advance)
			} else {
				currentW += 6
			}
			if currentW > maxWidth {
				text = string(runes[:i])
				break
			}
		}
		if len(text) == 0 {
			return
		}
	}

	curX := x
	boxTop := y + padTop

	// ★ 核心修改：读取图块的真实全高，进行纯几何居中，抛弃面.Cap
	var cellH int
	if ag, ok := face.Glyphs["A"]; ok {
		cellH = int(ag.H)
	} else {
		cellH = availH
	}

	// 计算居中偏移
	vertOffset := (availH - cellH) / 2
	if vertOffset < 0 {
		vertOffset = 0
	}

	// 图块该绘制的最顶端 Y 坐标
	logicBlockTopY := boxTop + vertOffset

	for _, r := range text {
		if r == 0x0A || r == 0x00 {
			break
		}

		glyph, ok := face.Glyphs[string(r)]
		if !ok || glyph.W == 0 || glyph.H == 0 {
			curX += 6
			continue
		}

		chFrame := glyph.Frame()
		if chFrame == nil || chFrame.Width == 0 || chFrame.Height == 0 {
			curX += int(glyph.Advance)
			continue
		}

		// ★ 修改点：完全信任 JSON 里的 Left 和 Top
		// 如果是零留白图块，且 top 为 0，这里就是纯点对点贴图
		drawX := curX + int(glyph.Left)
		drawY := logicBlockTopY + int(glyph.Top) - 3

		for gy := 0; gy < int(chFrame.Height); gy++ {
			dy := drawY + gy
			if dy < 0 || dy >= height {
				continue
			}
			rowBase := dy * width

			for gx := 0; gx < int(chFrame.Width); gx++ {
				idx := gy*int(chFrame.Width) + gx
				if !chFrame.Transparent[idx] {
					dx := drawX + gx
					if dx < 0 || dx >= width {
						continue
					}
					// 区域裁剪
					if dx >= clipX && dx < clipX+clipW && dy >= clipY && dy < clipY+clipH {
						if tier.Name == "tiny" {
							frame[rowBase+dx] = color
						}
					}
				}
			}
		}
		curX += int(glyph.Advance)
	}
}

// drawTextDispatch 是经典渲染器画字的统一入口。
// 它负责判断当前语言，并将渲染任务分发给英文渲染器或中文渲染器。
func drawTextDispatch(frame []uint8, width, height int, fnt *formats.FNT, text string, x, y, maxWidth int, color byte, clipX, clipY, clipW, clipH int) {
	// 如果是中文环境，走中文渲染分支
	if i18n.I18nLanguageNeedCJK() {
		drawTextClippedCJK(frame, width, height, fnt, text, x, y, maxWidth, color, clipX, clipY, clipW, clipH)
		return
	}

	// 否则，走原版纯英文经典渲染
	drawTextClipped(frame, width, height, fnt, text, x, y, maxWidth, color, clipX, clipY, clipW, clipH)
}
