package main

// The Survival wave and score lines: a Nanolathe HUD overlay, right-aligned
// under the resource strip so it clears the wind and clock overlays at the
// left, that shows the committed director state and the team's score
// (docs/DESIGN_SURVIVAL.md §8, §9).

import (
	"fmt"
	"image"
	"strconv"
	"strings"

	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/input"
)

const (
	survivalStatusY = 36
	// resultRowsTop and resultRowPitch are ENDMSN's authored row geometry,
	// as resultPlayerColorRect places each row.
	resultRowsTop  = 93
	resultRowPitch = 20
)

// survivalStatusText formats one tick's Survival state.
func survivalStatusText(s frame.SurvivalStatus) string {
	clock := fmt.Sprintf("%d:%02d", s.SecondsLeft/60, s.SecondsLeft%60)
	switch s.Phase {
	case frame.SurvivalGrace:
		return "Survival - first wave in " + clock
	case frame.SurvivalWarning:
		return fmt.Sprintf("Wave %d incoming in %s", s.Wave, clock)
	case frame.SurvivalActive:
		return fmt.Sprintf("Wave %d - %d attackers", s.Wave, s.Attackers)
	default:
		return fmt.Sprintf("Wave %d in %s - %d attackers left", s.Wave, clock, s.Attackers)
	}
}

// groupDigits writes n with a comma between each group of three digits.
func groupDigits(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (h *retailBattleHUD) drawSurvivalStatus(c *client.Client, b *battleSession, cur *frame.Frame) {
	if h == nil || c == nil || b == nil || cur == nil || !cur.Survival.Active || h.console == nil {
		if b != nil {
			b.survivalPanelRect = image.Rectangle{}
		}
		return
	}
	prefs := b.hostPreferences()
	// The block is right-aligned: its corner is its right edge, so a wave or a
	// score that gains a digit widens it to the left and leaves the edge put.
	b.survivalPanel.anchorRight = true
	restoreHUDPanel(&b.survivalPanel, prefs.SurvivalPanelX, prefs.SurvivalPanelY, prefs.SurvivalPanelPlaced != 0)
	color := h.guiColor(15)
	if cur.Survival.Phase == frame.SurvivalWarning {
		color = h.guiColor(12)
	}
	lines := []struct {
		text  string
		color uint8
	}{
		{survivalStatusText(cur.Survival), color},
		{"Score " + groupDigits(cur.Survival.Score), h.guiColor(15)},
	}
	width := 0
	for _, l := range lines {
		width = max(width, client.MeasureText(h.console, l.text))
	}
	lineH := int(h.console.Height) + 4
	screenW, screenH := c.ChromeSize()
	// The historical right-aligned spot is the default; a dragged corner wins
	// from then on, so the lines no longer cover the Space-held score panel.
	bw, bh := width+8, len(lines)*lineH
	at := hudPanelCorner(b.survivalPanel, image.Pt(screenW-bw-4, survivalStatusY-2), image.Pt(bw, bh), image.Rect(0, 0, screenW, screenH))
	c.UIFillRect(at.X, at.Y, bw, bh, h.guiColor(0))
	for i, l := range lines {
		c.UIText(h.console, l.text, at.X+4, at.Y+2+i*lineH, l.color)
	}
	b.survivalPanelRect = image.Rect(at.X, at.Y, at.X+bw, at.Y+bh)
}

// serviceSurvivalPanelPointer takes a grip on the Survival lines: the panel is
// a display, so its body is the handle and a press that travels moves it. The
// corner is written back when the grip ends.
func (b *battleSession) serviceSurvivalPanelPointer(mouse *input.MouseState, x, y int32) bool {
	if b == nil || mouse == nil || b.survivalPanelRect.Empty() {
		return false
	}
	vx, vy := b.railPointer(x, y)
	at := image.Pt(int(vx), int(vy))
	p := &b.survivalPanel
	w, h := b.surfaceSize()
	sw, sh := b.railRegion().VirtualSize(int(w), int(h))
	if p.drag {
		taken, ended, moved := gripHUDPanel(p, mouse, at, b.survivalPanelRect.Size(), image.Rect(0, 0, int(sw), int(sh)))
		if ended {
			if moved {
				b.rememberHUDPanelCorner(hudPanelSurvival, p.pos)
			}
			p.moved = false
		}
		return taken
	}
	if !at.In(b.survivalPanelRect) || !mouse.Pressed(input.MouseButtonLeft) {
		return false
	}
	p.drag, p.start, p.grab = true, at, at.Sub(b.survivalPanelRect.Min)
	return true
}

// drawSurvivalLine draws one right-aligned line on its backing and returns
// the next line's top.
func (h *retailBattleHUD) drawSurvivalLine(c *client.Client, text string, y int, color uint8) int {
	width, _ := c.ChromeSize()
	w := client.MeasureText(h.console, text)
	x := width - w - 8
	lineH := int(h.console.Height) + 4
	c.UIFillRect(x-4, y-2, w+8, lineH, h.guiColor(0))
	c.UIText(h.console, text, x, y, color)
	return y + lineH
}

// survivalResultLines are the Nanolathe lines under ENDMSN's authored rows
// (DESIGN_SURVIVAL §8): the team's time, waves and score, then how the score
// divides into each survivor's damage and the waves' points.
func survivalResultLines(view frame.ResultView) []string {
	r := view.Survival
	if r == nil {
		return nil
	}
	secs := r.TicksAlive / 30
	first := fmt.Sprintf("Survived %d:%02d:%02d - waves survived %d - team score %s",
		secs/3600, secs/60%60, secs%60, r.Waves, groupDigits(r.Score))
	var parts []string
	for _, row := range view.Scores {
		if row.Player >= 0 && row.Player < len(r.SlotDamage) && r.SlotDamage[row.Player] > 0 {
			parts = append(parts, fmt.Sprintf("%s %s", row.Name, groupDigits(r.SlotDamage[row.Player])))
		}
	}
	second := "Damage " + groupDigits(r.Damage)
	if len(parts) > 1 {
		second += " (" + strings.Join(parts, ", ") + ")"
	}
	second += " - waves " + groupDigits(r.WavePoints)
	return []string{first, second}
}

func (h *retailBattleHUD) drawSurvivalResultLine(c *client.Client, b *battleSession, view frame.ResultView, rows int) {
	if h == nil || c == nil || h.console == nil {
		return
	}
	width, _ := c.Size()
	y := resultRowsTop + resultRowPitch*rows + 8
	lines := survivalResultLines(view)
	if view.Survival != nil {
		if text := b.survivalBestResultLine(); text != "" {
			lines = append(lines, text)
		}
	}
	for _, text := range lines {
		w := client.MeasureText(h.console, text)
		c.UIText(h.console, text, (width-w)/2, y, h.guiColor(15))
		y += int(h.console.Height) + 4
	}
}
