package ebitenapp

import (
	"github.com/hajimehoshi/ebiten/v2/exp/textinput"
	"github.com/nanolathe-gg/nanolathe/internal/ui"
)

// platformIME drives the platform input method while a panel editor holds the
// caret. Ebitengine unbinds the Windows IMM context by default (#2918), so a
// window that only polls AppendInputChars never receives an IME commit; a
// textinput Composer session is what rebinds it. The session exists only while
// an editor is captured, so composing never swallows ordinary game keys.
type platformIME struct {
	composer textinput.Composer
	pending  []rune
	active   bool
}

// platformIMEState is the one process-level session, read by readInput on the
// game goroutine.
var platformIMEState platformIME

// update runs one Composer frame and reports whether the IME consumed this
// frame's keys, in which case the caller publishes no key tokens.
func (m *platformIME) update() bool {
	focused := ui.EditorCaptured()
	if !focused && m.active {
		// The editor lost its caret: end the composition so no preedit is left
		// dangling over the game.
		m.composer.Cancel()
		m.active = false
	}
	handled, err := m.composer.Update()
	if err != nil {
		// No usable IME on this host: fall back to plain character polling.
		m.active = false
		return false
	}
	if focused {
		m.active = true
	}
	return handled
}

// take returns the committed text since the last call.
func (m *platformIME) take() []rune {
	if len(m.pending) == 0 {
		return nil
	}
	out := m.pending
	m.pending = nil
	return out
}

func init() {
	platformIMEState.composer = textinput.Composer{
		OnNewSession: func() *textinput.SessionOptions {
			box, before, after, ok := ui.IMETarget()
			if !ok {
				return nil
			}
			return &textinput.SessionOptions{CaretBounds: box, TextBeforeCaret: before, TextAfterCaret: after}
		},
		OnCommit: func(c *textinput.Commit) {
			platformIMEState.pending = append(platformIMEState.pending, []rune(c.Text())...)
		},
	}
}
