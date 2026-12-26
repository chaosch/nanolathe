// The transport route panel: the HUD's own list of routes, and the only place
// a route is created from [DESIGN_TRANSPORT_ROUTES §3].
//
// A route is a pair of boxes on the ground, not a property of the unit that
// happens to be selected. The panel owns that pair: "+" appends a line and
// arms its load box at once, either box can be drawn first, either box can be
// taken off the ground with a long right press, and the line only disappears
// when both ends are gone. Carriers join a standing pair by pointing at it,
// which leaves the one-carrier-one-route rule of the table untouched: a pair
// with three hulls on it is three routes over the same ground, exactly what
// the berth table already spreads along the edge.
package main

import (
	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/i18n"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// The panel is drawn flush to the rail, one gap below the radar canvas, in the
// rail's own 126-pixel width. Every figure below is a framebuffer pixel at the
// 1x chrome scale, which is what the rail art is authored for.
const (
	// routePanelRows is the list a seat owns: eight routes, the same number the
	// order table grants one seat, so the panel never offers a row the table
	// would refuse.
	routePanelRows    = 8
	routePanelWidth   = 126
	routePanelGap     = 6
	routePanelHead    = 16
	routePanelRowH    = 22
	routePanelFoot    = 18
	routePanelSlotH   = 16
	routePanelHeight  = routePanelHead + routePanelRows*routePanelRowH + routePanelFoot
	routePanelPad     = 3
	routePanelSlotW   = 40
	routePanelSlotGap = 2
	routePanelSlot2X  = routePanelPad + routePanelSlotW + routePanelSlotGap
	routePanelCountX  = routePanelSlot2X + routePanelSlotW + routePanelSlotGap
	routePanelCountW  = 10
	routePanelEyeX    = routePanelCountX + routePanelCountW + 1
	routePanelEyeW    = 10
	routePanelDelX    = routePanelEyeX + routePanelEyeW + 1
	routePanelDelW    = 12
	routePanelNewX    = 108
	routePanelNewW    = 15
	routePanelNewH    = 13
	// routePanelMaxIDs bounds the routes one pair of boxes may carry. The
	// table's roster is 16 carriers, so a pair drawn with more hulls than this
	// simply stops counting them.
	routePanelMaxIDs = 16
)

// The panel's logical palette entries, the same semantic fields the rest of the
// HUD draws its text and state with: white for the plate's hairlines and the
// title, the resource bar's production green for an end that is on the ground,
// the gap's own warning yellow (logical 14, rgb 247,227,103) for the end being
// drawn, white for an end that is not set, and the consumption red for the
// delete cross [07 §6]. Load and drop are told apart by the lamps on the
// ground, not by two colours.
const (
	routePanelInkFill   = 0
	routePanelInkLine   = 15
	routePanelInkTitle  = 15
	routePanelInkSet    = 10
	routePanelInkArmed  = 14
	routePanelInkIdle   = 15
	routePanelInkEmpty  = 2
	routePanelInkCount  = 15
	routePanelInkDelete = 4
	routePanelInkHint   = 2
)

// routePanelInkOf resolves one logical entry the way the rail's own windows do,
// so the list cannot drift into a second palette.
func (b *battleSession) routePanelInkOf(c *client.Client, h *retailBattleHUD, logical uint8) uint8 {
	if h != nil && h.pal != nil {
		return h.guiColor(logical)
	}
	if c != nil {
		return c.GUIColor(logical)
	}
	return logical
}

// routePanelRow is one line of the list: the pair it owns, the routes standing
// on that pair, and the ends the player has taken off the ground.
type routePanelRow struct {
	load, drop       [4]numeric.Fixed
	hasLoad, hasDrop bool
	// eraseLoad and eraseDrop are ends taken off the ground. The route keeps
	// running on the end that is left: a box is only a picture of where the
	// hull works, so one wrong end is no reason to give up the line.
	eraseLoad, eraseDrop bool
	// lookDrop is the end the next press of the eye takes first. A line with
	// both boxes standing is two places to look at, so the eye alternates
	// between them and a second press never lands on what is already on screen.
	lookDrop bool
	ids      [routePanelMaxIDs]uint32
	nids     int
	members  int
}

// empty reports a line that holds nothing at all, which is the line "+" fills
// next.
func (r *routePanelRow) empty() bool {
	return !r.hasLoad && !r.hasDrop && r.nids == 0 && !r.eraseLoad && !r.eraseDrop
}

// reset clears a line completely, for the delete button and for a line whose
// routes have all gone.
func (r *routePanelRow) reset() {
	*r = routePanelRow{}
}

// addID records one published route on this pair.
func (r *routePanelRow) addID(id uint32) {
	if id == 0 || r.nids >= routePanelMaxIDs {
		return
	}
	for i := 0; i < r.nids; i++ {
		if r.ids[i] == id {
			return
		}
	}
	r.ids[r.nids] = id
	r.nids++
}

// holdsID reports whether one published route stands on this pair.
func (r *routePanelRow) holdsID(id uint32) bool {
	for i := 0; i < r.nids; i++ {
		if r.ids[i] == id {
			return true
		}
	}
	return false
}

// adopt takes on the geometry of a route that has landed on a line which has
// none of its own -- a pair restored from a save, or a route handed over by an
// ally. Without it the line counts the route but draws no box and answers no
// right press. A line that already carries geometry keeps it, so an end the
// player has taken off the ground stays off.
func (r *routePanelRow) adopt(v frame.TransportRouteView) {
	if r.nids > 0 {
		return
	}
	r.load = [4]numeric.Fixed{v.LoadX, v.LoadZ, v.LoadW, v.LoadH}
	r.drop = [4]numeric.Fixed{v.DropX, v.DropZ, v.DropW, v.DropH}
	if r.load[2] > 0 && r.load[3] > 0 {
		r.hasLoad = true
	}
	if r.drop[2] > 0 && r.drop[3] > 0 {
		r.hasDrop = true
	}
}

// dropID forgets one published route, by id.
func (r *routePanelRow) dropID(id uint32) {
	for i := 0; i < r.nids; i++ {
		if r.ids[i] != id {
			continue
		}
		copy(r.ids[i:], r.ids[i+1:r.nids])
		r.nids--
		return
	}
}

// panelTop is the panel's first row on this surface: the radar canvas is
// camera.MinimapLongSide tall at every chrome scale, and the list starts one
// gap below it.
func routePanelTop(h *retailBattleHUD) int {
	// The radar's own authored rectangle is where the list starts from, so a
	// rail whose picture is letterboxed or offset still puts the list under it
	// instead of under a guess. The anchor is in chrome coordinates, which is
	// what every other rail control is laid out in.
	if h != nil && h.minimapAnchorOK {
		if _, top, _, bottom := h.minimapAnchor.Ordered(); bottom >= top {
			return int(bottom) + 1 + routePanelGap
		}
	}
	return camera.MinimapLongSide + routePanelGap
}

// routePanelRect is the panel's rectangle in chrome coordinates: the surface the
// rail's own controls are laid out on, which the chrome region magnifies.
func routePanelRect(h *retailBattleHUD) (int, int, int, int) {
	px := 0
	if h != nil && h.minimapAnchorOK {
		if left, _, _, _ := h.minimapAnchor.Ordered(); left > 0 {
			px = int(left)
		}
	}
	return px, routePanelTop(h), routePanelWidth, routePanelHeight
}

// The parts of one line a press can land on.
const (
	routePanelPartNone = iota
	routePanelPartNew
	routePanelPartLoad
	routePanelPartDrop
	routePanelPartLocate
	routePanelPartDelete
)

// routePanelOccluded reports whether the rail is showing something else: the
// selection's command page takes the strip the list would use, so the list is
// only there while the rail is empty.
func (b *battleSession) routePanelOccluded() bool {
	if b == nil {
		return true
	}
	f, ok := b.currentSnapshot()
	if !ok || f == nil {
		return false
	}
	return len(f.Selection.Handles) > 0
}

// routePanelHit resolves a press inside the panel to the line and the part it
// landed on.
func routePanelHit(h *retailBattleHUD, x, y int32) (int, int) {
	px, py, pw, ph := routePanelRect(h)
	if int(x) < px || int(x) >= px+pw || int(y) < py || int(y) >= py+ph {
		return -1, routePanelPartNone
	}
	lx, ly := int(x)-px, int(y)-py
	if ly < routePanelHead {
		if lx >= routePanelNewX && lx < routePanelNewX+routePanelNewW && ly >= 2 && ly < 2+routePanelNewH {
			return -1, routePanelPartNew
		}
		return -1, routePanelPartNone
	}
	body := ly - routePanelHead
	if body >= routePanelRows*routePanelRowH {
		return -1, routePanelPartNone
	}
	row := body / routePanelRowH
	within := body % routePanelRowH
	if within >= routePanelSlotH+(routePanelRowH-routePanelSlotH)/2 || within < (routePanelRowH-routePanelSlotH)/2 {
		// The gaps above and below a slot belong to the line but not to either
		// end: a press there does nothing rather than guessing.
		if lx >= routePanelDelX && lx < routePanelDelX+routePanelDelW {
			return row, routePanelPartDelete
		}
		return row, routePanelPartNone
	}
	switch {
	case lx >= routePanelPad && lx < routePanelPad+routePanelSlotW:
		return row, routePanelPartLoad
	case lx >= routePanelSlot2X && lx < routePanelSlot2X+routePanelSlotW:
		return row, routePanelPartDrop
	case lx >= routePanelEyeX && lx < routePanelEyeX+routePanelEyeW:
		return row, routePanelPartLocate
	case lx >= routePanelDelX && lx < routePanelDelX+routePanelDelW:
		return row, routePanelPartDelete
	}
	return row, routePanelPartNone
}

// drawTransportPanel paints the list: the head with "+", one line per route,
// and the erase hint.
func (h *retailBattleHUD) drawTransportPanel(c *client.Client, b *battleSession) {
	if h == nil || c == nil || b == nil || b.sess == nil {
		return
	}
	// The list is what the empty rail shows. A selection owns the same strip
	// with the unit's own command page, and two pages in one rail is how a
	// player loses the one he was reading, so the list steps aside for it.
	if b.routePanelOccluded() {
		return
	}
	px, py, pw, ph := routePanelRect(h)
	fill := func(x, y, w, hh int, idx uint8) {
		if w <= 0 || hh <= 0 {
			return
		}
		c.UIFillRect(px+x, py+y, w, hh, b.routePanelInkOf(c, h, idx))
	}
	frame := func(x, y, w, hh int, idx uint8) {
		fill(x, y, w, 1, idx)
		fill(x, y+hh-1, w, 1, idx)
		fill(x, y, 1, hh, idx)
		fill(x+w-1, y, 1, hh, idx)
	}

	// The plate: the rail's own black with a hairline above and below, so the
	// list reads as part of the side rail and not as a floating window.
	fill(0, 0, pw, ph, routePanelInkFill)
	fill(0, 0, pw, 1, routePanelInkLine)
	fill(0, ph-1, pw, 1, routePanelInkLine)

	b.routePanelText(c, h, i18n.T("Transport routes"), px+routePanelPad, py+2, routePanelNewX-routePanelPad-2, b.routePanelInkOf(c, h, routePanelInkTitle))
	frame(routePanelNewX, 2, routePanelNewW, routePanelNewH, routePanelInkLine)
	b.routePanelGlyph(c, h, "+", px+routePanelNewX+5, py+2, b.routePanelInkOf(c, h, routePanelInkSet))

	for row := 0; row < routePanelRows; row++ {
		r := &b.routeRows[row]
		y := routePanelHead + row*routePanelRowH
		if row > 0 {
			fill(routePanelPad, y, pw-routePanelPad*2, 1, routePanelInkFill)
		}
		slotY := y + (routePanelRowH-routePanelSlotH)/2
		h.drawRoutePanelSlot(c, b, r, routeBoxLoad, px+routePanelPad, py+slotY)
		h.drawRoutePanelSlot(c, b, r, routeBoxDrop, px+routePanelSlot2X, py+slotY)
		if r.members > 0 {
			b.routePanelGlyph(c, h, itoaSmall(r.members), px+routePanelCountX+4, py+slotY+1, b.routePanelInkOf(c, h, routePanelInkCount))
		}
		var eye uint8 = routePanelInkEmpty
		if r.hasLoad || r.hasDrop {
			eye = routePanelInkLine
		}
		b.routePanelEye(c, h, px+routePanelEyeX+1, py+slotY+(routePanelSlotH-len(routePanelEyeRows))/2, b.routePanelInkOf(c, h, eye))
		b.routePanelGlyph(c, h, "x", px+routePanelDelX+7, py+slotY+1, b.routePanelInkOf(c, h, routePanelInkDelete))
	}

	footY := routePanelHead + routePanelRows*routePanelRowH + 3
	fill(routePanelPad, footY-3, pw-routePanelPad*2, 1, routePanelInkLine)
	hint := i18n.T("Right-drag erases")
	b.routePanelText(c, h, hint, px+routePanelPad, py+footY, pw-routePanelPad*2, b.routePanelInkOf(c, h, routePanelInkHint))
}

// routePanelEyeRows is the locate control as pixels: a lens with a pupil, which
// is the one shape in the row that says "look over there" without a word and
// without borrowing a glyph the tiny face draws narrow.
var routePanelEyeRows = [5]uint16{
	0b011111110,
	0b100000001,
	0b100010001,
	0b100000001,
	0b011111110,
}

// routePanelEye paints that lens with its top-left at (x, y).
func (b *battleSession) routePanelEye(c *client.Client, h *retailBattleHUD, x, y int, ink uint8) {
	if c == nil {
		return
	}
	colour := ink
	const width = 9
	for r := 0; r < len(routePanelEyeRows); r++ {
		bits := routePanelEyeRows[r]
		run, runLen := -1, 0
		for col := 0; col <= width; col++ {
			on := col < width && bits&(1<<uint(width-1-col)) != 0
			if on {
				if run < 0 {
					run = col
				}
				runLen++
				continue
			}
			if run >= 0 {
				c.UIFillRect(x+run, y+r, runLen, 1, colour)
				run, runLen = -1, 0
			}
		}
	}
}

// drawRoutePanelSlot paints one end of one line: white while it is unset, green
// once the box is on the ground, the gap's warning yellow while the player is
// drawing it. Its x and y are framebuffer coordinates, already offset by the
// panel origin.
func (h *retailBattleHUD) drawRoutePanelSlot(c *client.Client, b *battleSession, r *routePanelRow, end int, x, y int) {
	set, armed := false, false
	idx := rowIndexOf(b, r)
	if b.routeArmed && idx == b.routeArmedRow && b.routeArmedEnd == end {
		armed = true
	}
	if end == routeBoxLoad {
		set = r.hasLoad
	} else {
		set = r.hasDrop
	}
	// An end that is not on the ground is lettered plain white: the line is
	// there to be filled in, and the dim entry belongs to the eye, not the label.
	entry := uint8(routePanelInkIdle)
	if set {
		entry = routePanelInkSet
	}
	if armed {
		entry = routePanelInkArmed
	}
	ink := b.routePanelInkOf(c, h, entry)
	c.UIFillRect(x, y, routePanelSlotW, 1, ink)
	c.UIFillRect(x, y+routePanelSlotH-1, routePanelSlotW, 1, ink)
	c.UIFillRect(x, y, 1, routePanelSlotH, ink)
	c.UIFillRect(x+routePanelSlotW-1, y, 1, routePanelSlotH, ink)
	label := i18n.T("Load")
	if end == routeBoxDrop {
		label = i18n.T("Unload")
	}
	w := b.routePanelWidth(h, label)
	b.routePanelText(c, h, label, x+(routePanelSlotW-w)/2, y+2, routePanelSlotW-2, ink)
}

// rowIndexOf is the line a row pointer belongs to, needed because the slot
// painter receives the row and not its index.
func rowIndexOf(b *battleSession, r *routePanelRow) int {
	for i := range b.routeRows {
		if &b.routeRows[i] == r {
			return i
		}
	}
	return -1
}

// routePanelWidth measures a string in the panel's face.
// The list is lettered on the tiny face, the same one the chat line and the
// ground labels use: it is the only in-game face whose texels are a plain
// coverage mask, so it takes the panel's own palette indices, and it is the
// face the 126-pixel rail was measured against.
//
// routePanelGlyph draws one short symbol (the plus, a member count, the cross).
// ink is a palette entry that routePanelInkOf has already resolved: the helpers
// here paint, they do not look colours up, so a caller can never send an entry
// through the palette twice and get a different colour back.
func (b *battleSession) routePanelGlyph(c *client.Client, h *retailBattleHUD, text string, x, y int, ink uint8) {
	if c == nil || text == "" {
		return
	}
	if tinyFace() != nil {
		drawTinyText(c, text, x, y, ink, c.UIFillRect)
		return
	}
	// No textface assets installed: the panel keeps its cells and loses its
	// lettering rather than borrowing a face the rail never uses.
}

// routePanelWidth measures a string in the panel's face.
func (b *battleSession) routePanelWidth(h *retailBattleHUD, text string) int {
	if tinyFace() != nil {
		return tinyTextWidth(text)
	}
	if h != nil && h.primaryFont != nil {
		return client.MeasureText(h.primaryFont, text)
	}
	return len(text) * 6
}

// routePanelFit drops trailing runes until the line fits its cell on the tiny
// face, so an English label never runs into the next column.
func routePanelFit(text string, maxW int) string {
	if maxW <= 0 || tinyFace() == nil {
		return text
	}
	w := 0
	for i, r := range text {
		gw := tinyTextWidth(string(r))
		if w+gw > maxW {
			return text[:i]
		}
		w += gw
	}
	return text
}

// routePanelText draws one string on the tiny face.
func (b *battleSession) routePanelText(c *client.Client, h *retailBattleHUD, text string, x, y, maxW int, ink uint8) {
	if c == nil || text == "" {
		return
	}
	if tinyFace() != nil {
		drawTinyText(c, routePanelFit(text, maxW), x, y, ink, c.UIFillRect)
		return
	}
	if h != nil && h.primaryFont != nil {
		c.UITextWidth(h.primaryFont, routePanelFit(text, maxW), x, y, maxW, ink)
	}
}

// itoaSmall writes the one- and two-digit member counts the panel shows.
func itoaSmall(n int) string {
	if n <= 0 {
		return "0"
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return string([]rune{rune('0' + n/10), rune('0' + n%10)})
}

// serviceTransportPanelPointer takes a left press inside the panel. It runs
// before the world consumers, so a press on the list never also becomes a map
// selection or an order.
func (b *battleSession) serviceTransportPanelPointer(mouse input.MouseState, mx, my int32) bool {
	if b == nil || b.hud == nil || b.sess == nil {
		return false
	}
	if b.routePanelOccluded() {
		return false
	}
	if !mouse.Pressed(input.MouseButtonLeft) {
		return false
	}
	// The panel is laid out on the rail's virtual surface, so the pointer is
	// mapped onto it before the hit test: at a magnified chrome scale the two
	// differ by the scale.
	vx, vy := b.railPointer(mx, my)
	row, part := routePanelHit(b.hud, vx, vy)
	if part == routePanelPartNone {
		// The press is inside the panel but on nothing: swallow it so the map
		// behind the rail does not take a click that was aimed at the list.
		px, py, pw, ph := routePanelRect(b.hud)
		return int(vx) >= px && int(vx) < px+pw && int(vy) >= py && int(vy) < py+ph
	}
	switch part {
	case routePanelPartNew:
		idx := b.firstFreeRouteRow()
		if idx < 0 {
			if ring := b.messageRing(); ring != nil {
				ring.PostSilent(i18n.T("No free route line"), 0, b.currentTick())
			}
			return true
		}
		b.routeRows[idx].reset()
		b.armRouteRow(idx, routeBoxLoad)
		return true
	case routePanelPartLoad:
		b.armRouteRow(row, routeBoxLoad)
		return true
	case routePanelPartDrop:
		b.armRouteRow(row, routeBoxDrop)
		return true
	case routePanelPartLocate:
		b.locateRouteRow(row)
		return true
	case routePanelPartDelete:
		b.deleteRouteRow(row)
		return true
	}
	return false
}

// locateRouteRow brings one line into view. The load box is where the hulls
// work, so that is the point the camera takes; a line whose load end is off the
// ground falls back to the drop end, and a line with neither says so instead of
// jumping to an empty spot.
func (b *battleSession) locateRouteRow(row int) {
	if b == nil || b.cam == nil || row < 0 || row >= len(b.routeRows) {
		return
	}
	r := &b.routeRows[row]
	// The eye alternates: the first press looks at the load box and leaves the
	// drop box for the next one, so pressing twice walks the line instead of
	// standing still. An end that is not on the ground is passed over.
	order := [2]int{routeBoxLoad, routeBoxDrop}
	if r.lookDrop {
		order[0], order[1] = routeBoxDrop, routeBoxLoad
	}
	end, has := 0, false
	for _, candidate := range order {
		if (candidate == routeBoxLoad && r.hasLoad) || (candidate == routeBoxDrop && r.hasDrop) {
			end, has = candidate, true
			break
		}
	}
	if !has {
		if ring := b.messageRing(); ring != nil {
			ring.PostSilent(i18n.T("This route has no box yet"), 0, b.currentTick())
		}
		return
	}
	r.lookDrop = end == routeBoxLoad
	box := r.load
	if end == routeBoxDrop {
		box = r.drop
	}
	x0, z0 := box[0].Floor(), box[1].Floor()
	x1, z1 := (box[0] + box[2]).Floor(), (box[1] + box[3]).Floor()
	ox, oz := b.cam.BattleViewCenterOrigin(int32((x0+x1)/2), int32((z0+z1)/2))
	// A tracked unit would rewrite the desired origin on the next phase-10 pass,
	// so the jump owns the camera before it asks for it.
	b.cam.ClearFollow()
	b.cam.GlideTo(ox, oz)
	if b.deferFollowInput {
		b.pendingFollowInput = func() { b.cam.GlideTo(ox, oz) }
	}
}

// firstStaffedRouteRow is the line a route with no free line of its own can
// still land on: the busiest pair, which is what a save with more routes than
// the list holds looks like. Every route stays counted somewhere instead of
// falling off the list entirely.
func (b *battleSession) firstStaffedRouteRow() int {
	best, bestN := -1, 0
	for i := range b.routeRows {
		if n := b.routeRows[i].nids; n > bestN && n < routePanelMaxIDs {
			best, bestN = i, n
		}
	}
	return best
}

// firstFreeRouteRow is the first line the list has never been used for.
func (b *battleSession) firstFreeRouteRow() int {
	for i := range b.routeRows {
		if b.routeRows[i].empty() {
			return i
		}
	}
	return -1
}

// armRouteRow points the next box gesture at one end of one line and arms the
// matching latch, so the player drags on the map without pressing Load or
// Unload first. Arm and latch move together: the panel is where the gesture is
// chosen now.
func (b *battleSession) armRouteRow(row, end int) {
	if b == nil || row < 0 || row >= len(b.routeRows) {
		return
	}
	b.routeArmed = true
	b.routeArmedRow = row
	b.routeArmedEnd = end
	latch := input.LatchPickup
	if end == routeBoxDrop {
		latch = input.LatchUnload
	}
	b.battleState().SetLatch(latch)
	b.battleState().Input.ShiftLatchSticky = false
}

// clearRouteArm drops the armed line without touching the boxes it holds.
func (b *battleSession) clearRouteArm() {
	b.routeArmed = false
	b.routeArmedRow = -1
	b.routeArmedEnd = -1
}

// deleteRouteRow is the line's own delete: every route on the pair goes, and
// the line is cleared.
func (b *battleSession) deleteRouteRow(row int) {
	if b == nil || row < 0 || row >= len(b.routeRows) {
		return
	}
	r := &b.routeRows[row]
	for i := 0; i < r.nids; i++ {
		b.removeRouteByID(r.ids[i])
	}
	r.reset()
	if b.routeArmed && b.routeArmedRow == row {
		b.clearRouteArm()
	}
	b.resetOrderLatch()
	if ring := b.messageRing(); ring != nil {
		ring.PostSilent(i18n.T("Transport route deleted"), 0, b.currentTick())
	}
}

// syncRouteRows keeps the list and the published routes in step: a new route
// this seat created lands on the line waiting for it, and a route that has gone
// from the frame leaves its line's count.
func (b *battleSession) syncRouteRows(f *frame.Frame) {
	if b == nil || f == nil || b.sess == nil {
		return
	}
	if b.routeKnown == nil {
		b.routeKnown = make(map[uint32]bool, len(f.Routes))
	}
	viewer := b.sess.LocalOwner
	// Routes that left the frame: forget them everywhere.
	for i := range b.routeRows {
		r := &b.routeRows[i]
		kept := r.ids[:0]
		n := r.nids
		for j := 0; j < n; j++ {
			id := r.ids[j]
			alive := false
			for _, v := range f.Routes {
				if v.ID == id {
					alive = true
					break
				}
			}
			if alive {
				kept = append(kept, id)
			}
		}
		for j := len(kept); j < n; j++ {
			r.ids[j] = 0
		}
		if len(kept) != r.nids {
			r.nids = len(kept)
		}
		// Every route on the pair is gone: the line goes with them, so the list
		// never keeps a picture of a route the table no longer has.
		if n > 0 && len(kept) == 0 {
			r.reset()
		}
	}
	// Routes this seat has not seen yet land on the line that issued them.
	for _, v := range f.Routes {
		if b.routeKnown[v.ID] {
			continue
		}
		if v.Owner != viewer {
			b.routeKnown[v.ID] = true
			continue
		}
		row := b.routePendingRow
		if row < 0 || row >= len(b.routeRows) {
			row = b.firstFreeRouteRow()
			if row < 0 {
				row = b.firstStaffedRouteRow()
			}
		}
		if row < 0 {
			// No line to show it on. The route stays unknown, so a line the
			// player frees later can still pick it up.
			continue
		}
		b.routeRows[row].adopt(v)
		b.routeRows[row].addID(v.ID)
		b.routeKnown[v.ID] = true
		if b.routePendingLeft > 0 {
			b.routePendingLeft--
		}
		if b.routePendingLeft <= 0 {
			b.routePendingRow = -1
		}
	}
	// The count on a line is the hulls standing on its pair, which is what the
	// painted route publishes. A pair with no carrier yet is one route and zero
	// hulls, so a route is never counted as a carrier of itself.
	for i := range b.routeRows {
		r := &b.routeRows[i]
		total := 0
		for _, v := range f.Routes {
			if r.holdsID(v.ID) {
				total += int(v.Members)
			}
		}
		r.members = total
	}
}
