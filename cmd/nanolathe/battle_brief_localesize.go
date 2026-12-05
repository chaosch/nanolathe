package main

import (
	"github.com/nanolathe-gg/nanolathe/internal/film"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
	"strings"
	"unicode/utf8"
)

func briefingSplitBlinkRunsIncludeCJK(text string) string {
	if i18n.I18nLanguageNeedCJK() && i18n.HasCJK(text) {
		return briefingSplitBlinkRunsForCJK(text)
	} else {
		return briefingSplitBlinkRuns(text)
	}
}

func briefingSplitBlinkRunsForCJK(text string) string {
	src := []rune(text)
	out := make([]rune, 0, len(src)+16)
	var blinkStack [][]rune
	for i := 0; i < len(src); i++ {
		r := src[i]
		open := len(blinkStack) > 0
		if r == '&' {
			if !open {
				// 开启标签
				if i+1 >= len(src) {
					out = append(out, r)
					continue
				}
				// 获取 & 后面的那个字符
				letter := []rune{src[i+1]}
				blinkStack = append(blinkStack, letter)
				out = append(out, r)
				out = append(out, letter...)
				i++ // 吞掉下一个字符
			} else {
				// 关闭标签
				blinkStack = blinkStack[:len(blinkStack)-1]
				out = append(out, r)
			}
			continue
		}

		// 处理 CRLF (\r\n) 在闪烁标签内部的情况
		if r == '\r' && i+1 < len(src) && src[i+1] == '\n' && open {
			currentLetter := blinkStack[len(blinkStack)-1]
			out = append(out, '&')
			out = append(out, '\r', '\n')
			out = append(out, '&')
			out = append(out, currentLetter...)
			i++ // 吃掉 \n
			continue
		}

		// 处理 LF (\n) 在闪烁标签内部的情况
		if r == '\n' && open {
			currentLetter := blinkStack[len(blinkStack)-1]
			// 如果是单独的 \n，补齐为 \r\n 或保留原样
			out = append(out, '&')
			out = append(out, '\r', '\n')
			out = append(out, '&')
			out = append(out, currentLetter...)
			continue
		}

		out = append(out, r)
	}
	return string(out)
}
func retailWordWrapIncludeCJK(text string, width int, measure func(string) int) string {
	if i18n.I18nLanguageNeedCJK() && i18n.HasCJK(text) {
		return retailWordWrapForCJK(text, width, measureCJk)
	} else {
		return retailWordWrap(text, width, measure)
	}
}
func retailWordWrapForCJK(text string, width int, measure func(string) int) string {
	if width <= 0 {
		return text
	}

	var out strings.Builder
	currentLineWidth := 0
	runes := []rune(text)

	for i := 0; i < len(runes); i++ {
		r := runes[i]

		// 1. 原有换行符透传
		if r == '\n' || r == '\r' {
			out.WriteRune(r)
			currentLineWidth = 0
			continue
		}

		// 2. 颜色控制符透传
		if r == '&' && i+1 < len(runes) && runes[i+1] < 0x80 {
			out.WriteRune(r)
			i++
			out.WriteRune(runes[i])
			continue
		}

		// 3. 计算字符真实宽度
		charW := measure(string(r)) // 先用原版逻辑（针对英文）

		// 4. 超宽换行
		if currentLineWidth+charW > width && currentLineWidth > 0 {
			// 标点避头尾
			if strings.ContainsRune("。，！？；：、）》”", r) {
				out.WriteRune(r)
				currentLineWidth += charW
				continue
			}
			out.WriteString("\r\n")
			currentLineWidth = 0
		}

		out.WriteRune(r)
		currentLineWidth += charW
	}

	return out.String()
}
func briefingLayLineIncludeCJK(raw string, measure func(string) int, open *bool, budget int) briefingTextLine {
	if i18n.I18nLanguageNeedCJK() && i18n.HasCJK(raw) {
		return briefingLayLineForCJK(raw, measureCJk, open, budget)
	} else {
		return briefingLayLine(raw, measure, open, budget)
	}
}

func measureCJk(text string) int {
	face := film.TextFaceInGame("tiny")
	if len(text) == 0 {
		return 0
	}
	width := 0
	for _, r := range text {
		b := r
		if b == 0x0A || b == 0x00 { // 0x0A terminates advance; NUL also terminates [02 §7]
			break
		}
		g, ok := face.Glyphs[string(b)]
		if !ok {
			width += 6 // matches the rasterizer's missing-glyph advance
			continue
		}
		width += int(g.Advance)
	}
	return width
}

func briefCJKFontHeight() uint8 {
	face := film.TextFaceInGame("tiny")
	g, ok := face.Glyphs["国"]
	if !ok {
		return 12
	}
	return uint8(g.H)
}

func briefingLayLineForCJK(raw string, measure func(string) int, open *bool, budget int) briefingTextLine {
	var out []byte
	var runs []briefingTextRun

	for i := 0; i < len(raw); {
		// 1. 跳过所有换行符，不参与 measure 测量
		if raw[i] == '\r' || raw[i] == '\n' {
			i++
			continue
		}

		// 2. 解析标签
		if raw[i] == '&' {
			if *open {
				letter := byte(0)
				nl := 0
				if i+1 < len(raw) {
					nl = briefingRuneLen(raw, i+1)
					if raw[i+1] < 0x80 {
						letter = raw[i+1]
					}
				}
				if len(runs) < budget {
					start := i + 1 + nl
					if start > len(raw) {
						start = len(raw)
					}
					end := start
					for end < len(raw) && raw[end] != '&' && end-start < 127 {
						end += briefingRuneLen(raw, end)
					}
					if end > len(raw) {
						end = len(raw)
					}

					// ★ 获取当前纯文本的绝对宽度作为 X 坐标
					runs = append(runs, briefingTextRun{
						Text:  raw[start:end],
						X:     measure(string(out)),
						Entry: briefingRunColorEntry(letter),
					})
				}
				*open = false
				i += 1 + nl
			} else {
				*open = true
				i++
			}
			if i >= len(raw) {
				break
			}
			continue
		}

		// 3. 只收集纯文字用于计算宽度
		n := briefingRuneLen(raw, i)
		if n == 0 {
			break
		}
		out = append(out, raw[i:i+n]...)
		i += n
	}

	return briefingTextLine{Text: string(out), Runs: runs}
}

// maxBriefingRunBytes is the retail label buffer: one bracketed run carries at
// most 127 bytes [07 R-FE-02 §7].
const maxBriefingRunBytes = 127

// briefingRuneLen is the byte length of the rune at s[i]. Invalid UTF-8
// advances one byte, the same as DecodeRuneInString reports.
func briefingRuneLen(s string, i int) int {
	if i < 0 || i >= len(s) {
		return 0
	}
	_, n := utf8.DecodeRuneInString(s[i:])
	return n
}
