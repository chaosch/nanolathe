package ui

import (
	"image"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/nanolathe-gg/nanolathe/internal/gui"
	"github.com/nanolathe-gg/nanolathe/internal/input"
)

// editorState is the mutable state of the one captured kind-3 gadget in a
// panel. Text remains in the captured gadget state so screen bindings retain
// one source of truth [07 R-WGT-01 §6].
type editorState struct {
	captured int
	caret    int
}

// EditorResult identifies the token prefix a captured editor consumed and the
// action derived from its final token [07 R-WGT-01 §12].
type EditorResult struct {
	Action   Action
	Consumed int
}

// FocusEditor gives an active kind-3 gadget the panel's sole focus and capture.
// Its re-lay puts the caret at the end of text within the authored byte bound,
// or empties an overlong value [07 R-WGT-01 §6].
func (p *Panel) FocusEditor(index int) bool {
	if p == nil || p.Window == nil || index < 0 || index >= len(p.Window.Gadgets) {
		return false
	}
	gadget := p.Window.Gadgets[index]
	if gadget.Kind != gui.KindTextBox || !p.ActiveAt(index) || gadget.GrayedOut != 0 {
		return false
	}
	text := p.TextAt(index)
	if utf8.RuneCountInString(text) > editorCapacity(gadget) {
		text = ""
		p.states[index].text = text
	}
	p.focus = index
	p.editor.captured = index
	p.editor.caret = len(text)
	imeOwner.Store(p)
	return true
}

// imeOwner is the panel that most recently captured an editor. The platform
// text-input layer asks it where the caret is so the IME can place its
// candidate window.
var imeOwner atomic.Pointer[Panel]

// EditorCaptured reports whether any panel currently captures an editor.
func EditorCaptured() bool {
	p := imeOwner.Load()
	return p != nil && p.EditorCaptured()
}

// IMETarget reports the captured editor of the owning panel: its box in
// logical pixels and the text either side of the caret.
func IMETarget() (box image.Rectangle, before, after string, ok bool) {
	if p := imeOwner.Load(); p != nil {
		return p.IMETarget()
	}
	return image.Rectangle{}, "", "", false
}

// IMETarget reports the panel's captured editor box and the text either side
// of the caret; ok is false when no editor is captured.
func (p *Panel) IMETarget() (box image.Rectangle, before, after string, ok bool) {
	if p == nil || p.Window == nil || p.editor.captured < 0 || p.editor.captured >= len(p.Window.Gadgets) {
		return image.Rectangle{}, "", "", false
	}
	g := p.Window.Gadgets[p.editor.captured]
	text := p.TextAt(p.editor.captured)
	caret := p.editor.caret
	if caret > len(text) {
		caret = len(text)
	}
	box = image.Rect(int(g.Rect.X), int(g.Rect.Y), int(g.Rect.X+g.Rect.W), int(g.Rect.Y+g.Rect.H))
	return box, text[:caret], text[caret:], true
}

// EditorCaptured reports whether a kind-3 editor owns the panel capture.
func (p *Panel) EditorCaptured() bool {
	return p != nil && p.editor.captured >= 0
}

// EditorCaret reports the captured editor's byte insertion index, or zero when
// no editor is captured.
func (p *Panel) EditorCaret() int {
	if p == nil || p.editor.captured < 0 {
		return 0
	}
	return p.editor.caret
}

// EditorIndex reports the captured kind-3 gadget index, or -1 when none.
func (p *Panel) EditorIndex() int {
	if p == nil {
		return -1
	}
	return p.editor.captured
}

// ApplyEditorTokens consumes a supplied ordered token prefix into the captured
// kind-3 editor. measure is the selected font's byte-string width. Escape
// stops the loop; the final consumed token determines whether Enter or Escape
// frees capture and fires the input [07 R-WGT-01 §6][07 R-WGT-01 §12].
func (p *Panel) ApplyEditorTokens(tokens []input.Token, measure func(string) int) EditorResult {
	if p == nil || p.Window == nil || p.editor.captured < 0 || p.editor.captured >= len(p.Window.Gadgets) {
		return EditorResult{Action: Action{Kind: ActionNone, Index: -1}}
	}
	index := p.editor.captured
	gadget := p.Window.Gadgets[index]
	if gadget.Kind != gui.KindTextBox {
		p.editor.captured = -1
		return EditorResult{Action: Action{Kind: ActionNone, Index: -1}}
	}
	if measure == nil {
		measure = func(s string) int { return len(s) }
	}
	text := p.TextAt(index)
	p.editor.caret = min(max(p.editor.caret, 0), len(text))
	result := EditorResult{Action: Action{Kind: ActionNone, Index: -1}}
	for i, token := range tokens {
		// Nanolathe safety policy: bound a stale insertion index before the
		// next edit. Retail paste retains the caret even when replacement is
		// shorter [07 §2]; Go strings must never be sliced beyond their length.
		p.editor.caret = min(max(p.editor.caret, 0), len(text))
		result.Consumed = i + 1
		if token.Kind == input.TokenEdit {
			switch token.Key {
			case input.KeyInsert, input.KeyV:
				if (token.Key == input.KeyInsert || token.Ctrl) && token.Clipboard.Available {
					// Paste replaces the buffer, bypasses printable admission, and
					// fits the full control width, unlike typing [07 §2].
					text = token.Clipboard.Text
					if end := strings.IndexByte(text, 0); end >= 0 {
						text = text[:end]
					}
					limit := max(0, min(editorCapacity(gadget), 128)-1)
					if len(text) > limit {
						text = text[:limit]
					}
					for len(text) > 1 && measure(text) > int(gadget.Rect.W) {
						text = text[:len(text)-1]
					}
				}
			case input.KeyEscape:
				text = ""
				p.editor.caret = 0
				p.states[index].text = text
			case input.KeyBackspace:
				if p.editor.caret > 0 {
					_, size := utf8.DecodeLastRuneInString(text[:p.editor.caret])
					text = text[:p.editor.caret-size] + text[p.editor.caret:]
					p.editor.caret -= size
				}
			case input.KeyDelete:
				if p.editor.caret < len(text) {
					_, size := utf8.DecodeRuneInString(text[p.editor.caret:])
					text = text[:p.editor.caret] + text[p.editor.caret+size:]
				}
			case input.KeyHome:
				p.editor.caret = 0
			case input.KeyEnd:
				p.editor.caret = len(text)
			case input.KeyLeft:
				if p.editor.caret > 0 {
					_, size := utf8.DecodeLastRuneInString(text[:p.editor.caret])
					p.editor.caret -= size
				}
			case input.KeyRight:
				if p.editor.caret < len(text) {
					_, size := utf8.DecodeRuneInString(text[p.editor.caret:])
					p.editor.caret += size
				}
			}
		} else if token.Kind == input.TokenText {
			// Ebiten gives locale-translated Unicode, IME composition included.
			// Control characters stay out; printable text enters as UTF-8 so a
			// Chinese IME result is one insertion, not a rejected byte
			// [07 R-WGT-01 §12]. The authored byte filter applies to ASCII only.
			r := token.Rune
			if r < 0x20 || unicode.IsControl(r) || !unicode.IsPrint(r) {
				continue
			}
			add := string(r)
			if r <= 0x7f && !editorAdmits(gadget, byte(r)) {
				continue
			}
			if utf8.RuneCountInString(text) >= editorCapacity(gadget) {
				continue
			}
			next := text[:p.editor.caret] + add + text[p.editor.caret:]
			if measure(next) > int(gadget.Rect.W)-4 {
				continue
			}
			text = next
			p.editor.caret += len(add)
		}
		p.states[index].text = text
		if token.Kind == input.TokenEdit && token.Key == input.KeyEscape {
			break
		}
	}
	if result.Consumed != 0 {
		last := tokens[result.Consumed-1]
		if last.Kind == input.TokenEdit && (last.Key == input.KeyEnter || last.Key == input.KeyEscape) {
			p.editor.captured = -1
			result.Action = Action{Kind: ActionActivate, Gadget: gadget.Name, Index: index}
		}
	}
	return result
}

func editorCapacity(gadget gui.Gadget) int {
	if gadget.MaxChars < 0 {
		return 0
	}
	return int(gadget.MaxChars)
}

func editorAdmits(gadget gui.Gadget, ch byte) bool {
	if gadget.Attribs&0x02 == 0 {
		return true
	}
	return unicode.IsLetter(rune(ch)) || unicode.IsDigit(rune(ch)) || ch == ' ' || ch == '_' || ch == '\''
}
