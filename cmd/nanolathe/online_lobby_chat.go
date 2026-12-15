package main

// The online lobby's chat (DESIGN_MULTIPLAYER §12.2, §16.6.2). Players present
// in a room talk to each other before Start: Enter opens a text line under the
// message area, Enter sends it to every other present seat whose client
// carries chat, and Escape or a right click drops it. Sent and received lines
// show as "<name> text" in a small message area at the lower left that keeps
// the last few lines. This is Nanolathe's own lobby, not retail's battleroom,
// whose chat is not researched; only the "<name> text" form follows retail's
// chat line [07 "Chat"]. Chat is host presentation: it never enters the
// command stream, a replay or a checksum.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/gui"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/palette"
	"github.com/nanolathe-gg/nanolathe/internal/relay"
	"github.com/nanolathe-gg/nanolathe/internal/ui"
)

// The message area and its text line, in the lobby window's coordinates: the
// free band under the map field, left of the Ready button, and below it a row
// that runs on under Ready to the Start button's pipe.
const (
	onlineChatX     = 42
	onlineChatY     = 410
	onlineChatW     = 214
	onlineChatRows  = 4
	onlineChatLineY = 460
	onlineChatLineW = 402
	onlineChatLineH = 18
	// onlineChatKeep is how many lines the lobby keeps; only the newest that
	// fit the area are drawn.
	onlineChatKeep = 32
)

// The chat's own words.
const (
	onlineChatHint      = "Press Enter to chat."
	onlineChatLineHelp  = "Type a message for the other players. Enter sends it; Escape or a right click drops it."
	onlineChatOpenHelp  = "Press Enter, or click here, to chat with the other players."
	onlineChatRateText  = "Not sent: too many messages at once. Wait a moment, then press Enter again."
	onlineChatCharsText = "Not sent: messages can use letters, digits, spaces and punctuation only."
	onlineChatAloneText = "Not sent: no one else in the room can read chat."
)

// onlineLobbyChat is the room's chat: the lines shown, and whether the text
// line is open.
type onlineLobbyChat struct {
	// lines are the players' "<name> text" lines and the lobby's own notices,
	// such as why a line was not sent, oldest first.
	lines []string
	// from is the seat each of lines came from, in step with it: the sender's
	// seat for a player's line, and -1 for this seat's own lines and the
	// lobby's notices. A seat is who a line is from, so two players with one
	// name are still told apart.
	from []int
	// log records every line in a file, so a room that disagreed can be read
	// after the fact (§16.7). It is nil when the save directory could not take
	// one, and the room then simply keeps no record.
	log *os.File
	// editing is set while the text line is open: Enter there sends it.
	editing bool
	// swallowRight is set by the right press that dropped the line, until the
	// right button is free again, so that press does nothing else.
	swallowRight bool
}

func (c *onlineLobbyChat) add(line string) {
	c.addFrom(-1, line)
}

// addFrom appends a line and the seat it came from, and records it.
func (c *onlineLobbyChat) addFrom(seat int, line string) {
	c.lines = append(c.lines, line)
	c.from = append(c.from, seat)
	if c.log != nil {
		fmt.Fprintf(c.log, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), line)
	}
	if n := len(c.lines) - onlineChatKeep; n > 0 {
		c.lines = append(c.lines[:0], c.lines[n:]...)
		c.from = append(c.from[:0], c.from[n:]...)
	}
}

// seatDisplayName is how the lobby names a present seat: its display name
// (onlineLobbyName), or "Player n" for its rank among the present seats, the
// name every seat composes for it.
func (r *onlineRoomState) seatDisplayName(seat int) string {
	if seat < 0 || seat >= len(r.state.Seats) {
		return ""
	}
	if name := onlineLobbyName(r.state.Seats[seat]); name != "" {
		return name
	}
	rank := 0
	for i := 0; i < seat; i++ {
		if r.state.Seats[i].Present {
			rank++
		}
	}
	return onlineDefaultName(rank)
}

// chatRecipients names, one bit per seat, every other present seat whose
// client carries chat (protocol version 8). A seat without it is never
// offered chat.
func (r *onlineRoomState) chatRecipients() uint16 {
	var recipients uint16
	if r.lobby == nil {
		return 0
	}
	local := int(r.lobby.Seat())
	for i, seat := range r.state.Seats {
		if i != local && seat.Present && seat.Chat {
			recipients |= 1 << i
		}
	}
	return recipients
}

// chatOffered reports whether the text line is offered: while it is open,
// while it holds text the player has not sent, and whenever someone could
// read it.
func (r *onlineRoomState) chatOffered() bool {
	if r.panel == nil {
		return false
	}
	return r.chat.editing || r.panel.TextOf(lobbyChatLine) != "" || r.chatRecipients() != 0
}

// buildOnlineChatLine adds the text line to the lobby window and makes it the
// window's Enter default, so Enter opens it. It is retail's text box, as the
// address window's field is; it fills its own background.
func buildOnlineChatLine(window *gui.Window) {
	window.Gadgets = append(window.Gadgets, gui.Gadget{
		Kind: gui.KindTextBox, Name: lobbyChatLine, SourceName: lobbyChatLine, Active: 1, ColorF: 15, Attribs: 0x01,
		MaxChars: relay.HostedMaxChatBytes,
		Rect:     gui.Rect{X: onlineChatX, Y: onlineChatLineY, W: onlineChatLineW, H: onlineChatLineH},
	})
	window.Header.CrDefault = lobbyChatLine
}

// refreshOnlineChat writes the text line's state: shown while offered, and
// help that says how it works.
func (g *gameShell) refreshOnlineChat() {
	r := &g.online.room
	p := r.panel
	p.SetActive(lobbyChatLine, r.chatOffered())
	if r.chat.editing {
		p.SetHelp(lobbyChatLine, onlineChatLineHelp)
	} else {
		p.SetHelp(lobbyChatLine, onlineChatOpenHelp)
	}
}

// pollOnlineChat takes the lines received since the last step into the
// message area, named as the lobby names their senders. It runs only before
// Start: lines still waiting when the room starts stay in the shared inbox
// for the battle (relay.HostedLobby.DrainChat).
func (g *gameShell) pollOnlineChat() bool {
	r := &g.online.room
	lines := r.lobby.DrainChat(nil)
	for _, line := range lines {
		seat := int(line.Seat)
		r.chat.addFrom(seat, "<"+r.seatDisplayName(seat)+"> "+line.Text)
		g.noteOnlineReadyReport(seat, line.Text)
	}
	return len(lines) != 0
}

// activateOnlineChatLine is the text line's activation. With the line closed
// it is Enter, the window's Enter default, and opens it. While it is open,
// Escape is the window's escape default: a default key focuses the gadget it
// fires, so the line arrives with its capture held, and that drops it. Enter
// in the line releases the capture and fires it: that sends it.
func (g *gameShell) activateOnlineChatLine() {
	r := &g.online.room
	p := r.panel
	i := p.Index(lobbyChatLine)
	switch {
	case !r.chat.editing:
		g.openOnlineChat()
	case p.EditorCaptured() && p.EditorIndex() == i:
		g.closeOnlineChat(true)
	default:
		g.sendOnlineChat(p.TextOf(lobbyChatLine))
	}
	g.refreshOnlineLobby()
}

// openOnlineChat opens the text line. Escape then drops the line instead of
// leaving the room.
func (g *gameShell) openOnlineChat() {
	r := &g.online.room
	p := r.panel
	if !r.chatOffered() {
		return
	}
	p.SetActive(lobbyChatLine, true)
	if !p.FocusEditor(p.Index(lobbyChatLine)) {
		return
	}
	r.chat.editing = true
	p.Window.Header.EscDefault = lobbyChatLine
}

// closeOnlineChat closes the text line, emptying it when drop is set, and
// gives Escape back to Leave.
func (g *gameShell) closeOnlineChat(drop bool) {
	r := &g.online.room
	p := r.panel
	if drop {
		p.SetText(lobbyChatLine, "")
	}
	if p.EditorCaptured() && p.EditorIndex() == p.Index(lobbyChatLine) {
		p.SetFocus(-1)
	}
	r.chat.editing = false
	p.Window.Header.EscDefault = "PrevMenu"
}

// openOnlineChatLog starts the room's record in the chat directory beside the
// external locales directory (defaultLocalesDir): chat/<room code>.log, one
// file per room, appended to when the same room is entered again so its
// history stays in one place. A directory that cannot take it leaves the room
// without one.
func (g *gameShell) openOnlineChatLog() {
	r := &g.online.room
	if r.chat.log != nil || r.lobby == nil {
		return
	}
	code := r.lobby.Code()
	if code == "" {
		return
	}
	locales, err := defaultLocalesDir()
	if err != nil {
		return
	}
	dir := filepath.Join(filepath.Dir(locales), "chat")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, code+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	// A visit starts a new block, so the file shows where one session ended.
	fmt.Fprintf(f, "--- %s ---\n", time.Now().Format("2006-01-02 15:04:05"))
	r.chat.log = f
}

// closeOnlineChatLog closes the visit's record, if it has one.
func (g *gameShell) closeOnlineChatLog() {
	r := &g.online.room
	if r.chat.log == nil {
		return
	}
	_ = r.chat.log.Close()
	r.chat.log = nil
}

// onlineReadyCheckLine is the lobby chat's report of a seat's Ready check: the
// leading twelve bits each of content, mod, identity, build and rehearsal, in
// that order, so two players can compare them at a glance when the Start door
// stays shut. Three hex digits per field rather than four keep the line inside
// the 214-pixel message area beside a player's name now that the build has
// joined the report; twelve bits still separate two builds, and a collision
// only costs a seat its diagnosis, never its gate.
const onlineReadyCheckLine = "#%03x %03x %03x %03x %03x"

// onlineReadyCheckDigests is the line's five digests in its fixed order.
func onlineReadyCheckDigests(p *onlinePrepared) [5]uint16 {
	return [5]uint16{
		onlineDigest12(p.parts.Content),
		onlineDigest12(p.parts.Mod.Archive),
		onlineDigest12(p.identity),
		onlineDigest12(p.build),
		onlineDigest12(p.rehearsal),
	}
}

// onlineDigest12 is a digest's leading twelve bits, the width one field of a
// report carries.
func onlineDigest12(d [32]byte) uint16 {
	return uint16(d[0])<<4 | uint16(d[1])>>4
}

// postOnlineReadyCheck puts this seat's check in the lobby chat: the player's
// own area always shows it, even alone, and the other seats that carry chat
// receive it. The digests are a diagnostic, not a step of readiness, and a
// refused line never changes whether Ready succeeded.
func (g *gameShell) postOnlineReadyCheck(p *onlinePrepared) {
	r := &g.online.room
	if p == nil || r.lobby == nil {
		return
	}
	d := onlineReadyCheckDigests(p)
	line := fmt.Sprintf(onlineReadyCheckLine, d[0], d[1], d[2], d[3], d[4])
	// The same "<name> text" form as a typed line, so the room reads it as
	// the player's own report rather than a notice from the lobby. The
	// player's own area always shows it, even alone, because it is the
	// check's result first and a message second.
	r.chat.add("<" + r.seatDisplayName(int(r.lobby.Seat())) + "> " + line)
	recipients := r.chatRecipients()
	if recipients == 0 {
		return
	}
	if err := r.lobby.SendChat(recipients, line); err != nil {
		r.chat.add("Not sent: " + onlineRefusalText(err))
	}
	// Reports that arrived before this seat readied are answered now: the host
	// answers, and it may ready last. Each answer is said once (postOnlineReadyDiff).
	if r.isHost() {
		self := int(r.lobby.Seat())
		for i, l := range append([]string(nil), r.chat.lines...) {
			seat := -1
			if i < len(r.chat.from) {
				seat = r.chat.from[i]
			}
			if seat < 0 || seat == self {
				continue
			}
			if _, _, ok := onlineReadyCheckReportLine(l); ok {
				g.noteOnlineReadyReport(seat, l)
			}
		}
	}
}

// onlineDiffFields names the fields on which d differs from mine, in the
// report's own order.
func onlineDiffFields(mine, d [5]uint16) []string {
	var fields []string
	for n := range mine {
		if mine[n] != d[n] {
			fields = append(fields, onlineReadyCheckParts[n])
		}
	}
	return fields
}

// noteOnlineReadyReport compares another seat's report with this seat's the
// moment it arrives and answers it in the chat as the host: one voice tells
// the room who disagrees and where, instead of every seat speaking for itself.
// A seat that readies before the host has nothing to answer until the host
// readies, which then answers the reports already in the chat.
func (g *gameShell) noteOnlineReadyReport(seat int, text string) {
	r := &g.online.room
	if !r.isHost() {
		return
	}
	// This seat's own reports are not other seats: an older one can carry
	// digests of a configuration the host has since changed, and answering it
	// would report a difference with itself. The seat says whose a line is,
	// so a player who shares this seat's name is still answered.
	if seat < 0 || seat == int(r.lobby.Seat()) {
		return
	}
	p := r.prepared
	if p == nil {
		return
	}
	d, ok := onlineReadyCheckReportOf(text)
	if !ok {
		return
	}
	fields := onlineDiffFields(onlineReadyCheckDigests(p), d)
	if len(fields) == 0 {
		return
	}
	name := r.seatDisplayName(seat)
	if name == "" {
		name = "another player"
	}
	g.postOnlineReadyDiff(name, fields)
}

// postOnlineReadyDiff says in the chat, as this seat, that its game differs
// from name's in fields. A line the chat already shows is not said again.
func (g *gameShell) postOnlineReadyDiff(name string, fields []string) {
	r := &g.online.room
	line := "my game differs from " + name + " in " + strings.Join(fields, ", ") + "."
	shown := "<" + r.seatDisplayName(int(r.lobby.Seat())) + "> " + line
	for _, l := range r.chat.lines {
		if l == shown {
			return
		}
	}
	r.chat.add(shown)
	if recipients := r.chatRecipients(); recipients != 0 {
		_ = r.lobby.SendChat(recipients, line)
	}
}

// onlineReadyCheckParts names the five digests a report carries, in its order,
// so a mismatch can say which one differs instead of only that one does. The
// build sits before the test run because it explains it: two different builds
// diverge in the test run far more often than for any other reason.
var onlineReadyCheckParts = [5]string{"content", "mod", "map, rules or settings", "the build", "the test run (different builds)"}

// onlineReadyCheckReportOf reads a chat line's "<name> #xxx xxx xxx xxx xxx"
// back into the five digests it carried. A line that is not a report reads
// false, and so does one whose tail is not five three-digit hex words.
func onlineReadyCheckReportOf(line string) ([5]uint16, bool) {
	var out [5]uint16
	i := strings.LastIndexByte(line, '#')
	if i < 0 {
		return out, false
	}
	fields := strings.Split(line[i+1:], " ")
	if len(fields) != len(out) {
		return out, false
	}
	for n, f := range fields {
		if len(f) != 3 {
			return out, false
		}
		v, err := strconv.ParseUint(f, 16, 12)
		if err != nil {
			return out, false
		}
		out[n] = uint16(v)
	}
	return out, true
}

// onlineReadyCheckReportLine reads a chat line the way a player reads it: the
// name in its angle brackets and the five digests after its "#". A line that
// is not a report reads false.
func onlineReadyCheckReportLine(line string) (string, [5]uint16, bool) {
	d, ok := onlineReadyCheckReportOf(line)
	if !ok {
		return "", d, false
	}
	i := strings.LastIndexByte(line, '#')
	name := strings.TrimSpace(line[:i])
	name = strings.TrimSuffix(strings.TrimPrefix(name, "<"), ">")
	return name, d, true
}

// onlineDiffersText says which seats' reports differ from this seat's and in
// which fields, reading the chat's "<name> #xxxx ..." lines: one entry per
// reporting seat, naming every field on which it differs, so a room of more
// than two says which player to compare with rather than only that the room
// disagrees (DESIGN_MULTIPLAYER §16.7). When no other report is there to
// compare against, or the two bytes shown agree, it falls back to the general
// line.
func (g *gameShell) onlineDiffersText() string {
	r := &g.online.room
	p := r.prepared
	if p == nil {
		return onlineMismatchText
	}
	mine := onlineReadyCheckDigests(p)
	// One entry per reporting seat, in the order their lines first appear.
	// This seat's own reports equal mine and are skipped, and a seat that
	// reports no line is simply not compared.
	type seatDiff struct {
		name   string
		fields []string
		seen   [5]bool
	}
	var diffs []*seatDiff
	bySeat := map[int]*seatDiff{}
	self := int(r.lobby.Seat())
	for i, line := range r.chat.lines {
		seat := -1
		if i < len(r.chat.from) {
			seat = r.chat.from[i]
		}
		// This seat's own older reports and the lobby's notices are not other
		// seats' (§16.7); the seat, not the name, says whose a line is.
		if seat < 0 || seat == self {
			continue
		}
		_, d, ok := onlineReadyCheckReportLine(line)
		if !ok || d == mine {
			continue
		}
		diff := bySeat[seat]
		if diff == nil {
			name := r.seatDisplayName(seat)
			if name == "" {
				name = "another player"
			}
			diff = &seatDiff{name: name}
			bySeat[seat] = diff
			diffs = append(diffs, diff)
		}
		for n := range mine {
			if mine[n] != d[n] && !diff.seen[n] {
				diff.seen[n] = true
				diff.fields = append(diff.fields, onlineReadyCheckParts[n])
			}
		}
	}
	if len(diffs) == 0 {
		return onlineMismatchText
	}
	if len(diffs) == 1 {
		return "Games differ from " + diffs[0].name + ": " + strings.Join(diffs[0].fields, ", ") + "."
	}
	var parts []string
	for _, diff := range diffs {
		parts = append(parts, diff.name+" ("+strings.Join(diff.fields, ", ")+")")
	}
	return "Games differ: " + strings.Join(parts, "; ") + "."
}

// sendOnlineChat sends the typed line to every other present seat that
// carries chat and shows it as this player's. An empty line just closes. A
// line the relay or this client refuses is not shown as sent: the message
// area says why in plain words, and a line refused for its rate or its
// characters stays in the open text line to send again or correct.
func (g *gameShell) sendOnlineChat(typed string) {
	r := &g.online.room
	text := strings.TrimSpace(typed)
	if text == "" {
		g.closeOnlineChat(true)
		return
	}
	recipients := r.chatRecipients()
	if recipients == 0 {
		r.chat.add(onlineChatAloneText)
		g.closeOnlineChat(true)
		return
	}
	if relay.ValidHostedChat(text) != nil {
		r.chat.add(onlineChatCharsText)
		g.reopenOnlineChat()
		return
	}
	err := r.lobby.SendChat(recipients, text)
	switch {
	case err == nil:
		r.chat.add("<" + r.seatDisplayName(int(r.lobby.Seat())) + "> " + text)
		g.closeOnlineChat(true)
	case errors.Is(err, relay.ErrHostedChatRate):
		r.chat.add(onlineChatRateText)
		g.reopenOnlineChat()
	default:
		r.chat.add("Not sent: " + onlineRefusalText(err))
		g.closeOnlineChat(true)
	}
}

// reopenOnlineChat keeps the refused line open with its text.
func (g *gameShell) reopenOnlineChat() {
	r := &g.online.room
	r.chat.editing = false
	g.openOnlineChat()
}

// cancelOnlineChatOnRightPress drops the open text line on a right press
// anywhere, as Escape does, and keeps that press from doing anything else in
// the lobby until the right button is free again.
func (g *gameShell) cancelOnlineChatOnRightPress(in *input.State) {
	r := &g.online.room
	pressed, held := onlineRightPress(in)
	if r.chat.editing && pressed {
		g.closeOnlineChat(true)
		r.chat.swallowRight = true
		g.refreshOnlineLobby()
		return
	}
	if !pressed && !held {
		r.chat.swallowRight = false
	}
}

// syncOnlineChatCapture follows what the widget pass does to the text line's
// capture on its own: a click on the line opens it, a click elsewhere closes
// it with its text kept, and the right press that dropped it does not reopen
// it. It reports a change.
func (g *gameShell) syncOnlineChatCapture() bool {
	r := &g.online.room
	p := r.panel
	captured := p.EditorCaptured() && p.EditorIndex() == p.Index(lobbyChatLine)
	switch {
	case captured && r.chat.swallowRight:
		p.SetFocus(-1)
	case captured && !r.chat.editing:
		r.chat.editing = true
		p.Window.Header.EscDefault = lobbyChatLine
	case !captured && r.chat.editing:
		g.closeOnlineChat(false)
	default:
		return false
	}
	return true
}

// onlineRightPress reports whether this step's pointer record is a right
// press, and whether a right button event or hold is in this step at all.
func onlineRightPress(in *input.State) (pressed, active bool) {
	if in == nil || in.Mouse == nil {
		return false, false
	}
	if event, ok := in.CurrentPointer(); ok {
		switch event.Kind {
		case input.RightDown, input.RightDoubleClick:
			return true, true
		case input.RightUp:
			return false, true
		}
	} else if in.Mouse.Pressed(input.MouseButtonRight) {
		return true, true
	}
	return false, in.Mouse.Held(input.MouseButtonRight) || in.Mouse.Released(input.MouseButtonRight)
}

// onlineChatLayout is the message area's rows, newest last: each line wrapped
// to the area's width in the label face, of which the newest rows that fit
// are kept.
func onlineChatLayout(lines []string, measure func(string) int, width, rows int) []string {
	var out []string
	for i := len(lines) - 1; i >= 0 && len(out) < rows; i-- {
		wrapped := retailWrapLines(lines[i], measure, width)
		for j := len(wrapped) - 1; j >= 0 && len(out) < rows; j-- {
			out = append(out, wrapped[j])
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// drawOnlineChat paints the message area in the lobby's label face, and the
// hint on the closed, empty text line while someone could read a message.
func (g *gameShell) drawOnlineChat(c *client.Client, p *ui.Panel) {
	r := &g.online.room
	measure, metric, ok := g.retailLabelTextMetrics()
	if !ok {
		return
	}
	font := g.retailGAFLabelFont()
	var pal *palette.Tables
	if g.assets != nil {
		pal = g.assets.pal
	}
	draw := func(text string, x, y, width int) {
		if font == nil {
			c.UITextWidth(g.font, text, x, y, width, g.guiColor(15))
			return
		}
		drawRetailGAFTextLit(c, font, text, x, y, width, pal, 0)
	}
	pitch := max(metric, 1)
	for row, line := range onlineChatLayout(r.chat.lines, measure, onlineChatW, onlineChatRows) {
		draw(line, onlineChatX, onlineChatY+row*pitch, onlineChatW)
	}
	i := p.Index(lobbyChatLine)
	if i >= 0 && p.ActiveAt(i) && !r.chat.editing && p.TextAt(i) == "" && r.chatRecipients() != 0 {
		draw(onlineChatHint, onlineChatX, onlineChatLineY+3, onlineChatLineW)
	}
}
