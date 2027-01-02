package main

// Build placement: the armed product, its footprint check against the world,
// the ghost it draws and the order it commits [04 §6.2] [07 §9].

import (
	"fmt"
	"os"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/hud"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

func (b *battleSession) cursorWorld(sx, sy int32) (wx, wy, wz numeric.Fixed) {
	if b.cam == nil {
		return 0, 0, 0
	}
	// Step 1 of the host frame classifies the pointer before any ground
	// resolution. A pointer inside the minimap rectangle takes the lens
	// conversion, not the view's cursor-to-world projection — the two paths do
	// not share a routine in retail either — and the resulting map pixels then
	// go through the same ground resolver [07 R-CAM-01 §11][03 §3.11].
	// The megamap, while shown, owns the viewport's pointer and resolves its
	// own world point (DESIGN_INTERFACE_HUD_INPUT §3.15).
	if wx, wy, wz, ok := b.megamapCursorWorld(sx, sy); ok {
		return wx, wy, wz
	}
	if mpx, mpz, ok := b.minimapPointerWorld(sx, sy); ok {
		if b.sess != nil {
			if wx, wy, wz, ok := b.sess.CursorToWorld(mpx, mpz); ok {
				return wx, wy, wz
			}
		}
		return numeric.Fixed(mpx) << 16, 0, numeric.Fixed(mpz) << 16
	}
	// Clamp pointer into the battle viewport before ground resolution [07 §8]
	// step 1 [C-2]. The viewport is the drawn-chrome region of the **live**
	// surface, not of the authored 640×480 one: the battle loader rebuilds it
	// as `(128,32)..(W−1,H−33)` at every display mode, because the chrome
	// extends by rule rather than scaling [03 §4.1][07 R-HUD-05]. Fixing the
	// far edges at 639/447 folded every pointer beyond them back onto the
	// 640×480 corner, so at a larger mode a build site could not be picked
	// outside the authored area at all.
	screenW, screenH := b.surfaceSize()
	left, top, bottom := b.cam.ChromeInset()
	clampedX := sx
	clampedY := sy
	if clampedX < left+1 {
		clampedX = left + 1
	} else if clampedX > screenW-1 {
		clampedX = screenW - 1
	}
	if clampedY < top {
		clampedY = top
	} else if clampedY > screenH-bottom-1 {
		clampedY = screenH - bottom - 1
	}
	// The renderer stores world points at beam position minus OriginX/Y. Restore
	// those fixed offsets for the camera inverse [03 §2.5].
	fx, fz := b.cam.ScreenToWorld(clampedX+camera.OriginX, clampedY+camera.OriginY)
	if b.sess == nil {
		return fx, 0, fz
	}
	if wx, wy, wz, ok := b.sess.CursorToWorld(int32(fx>>16), int32(fz>>16)); ok {
		return wx, wy, wz
	}
	return fx, 0, fz
}

// armPlacement enters build-placement mode for a product [07 §9]. Retail arms
// the MOBILEBUILD latch, stores the product's definition id in a pending-build
// word and plays the `addbuild` cue; nothing is queued until the world click.
// The caller sets communityPlacement.facing first: a menu pick starts on the
// turn that product was last placed with (south when never turned), and an
// edge gesture replaces that with the cardinal it chose.
func (b *battleSession) armPlacement(def *content.UnitDef) {
	if def == nil {
		return
	}
	// A product pick puts a standing spawn ghost down: the two compete for the
	// same left click, and a ghost that outlived the pick would place a cheat
	// unit where the player aimed a building.
	b.disarmCheatPlacement()
	_, footX, footZ := b.communityPlacementGeometry(def)
	b.battleState().ArmPlacement(def.CanonicalKey, footX, footZ)
	b.battleState().Input.Latch = input.LatchMobileBuild
}

// disarmPlacement returns the battle screen to the idle latch after a placement
// ends, whether it ended in a click, a cancel, or shift being released [07 §9].
func (b *battleSession) disarmPlacement() {
	if b == nil {
		return
	}
	b.battleState().ClearPlacement()
}

// updatePlacement tracks the ghost under the cursor and validates it against
// the world [04 §6.2][PLAN_08 C17].
func (b *battleSession) updatePlacement(mx, my int32) {
	if !b.battleState().PlacementArmed() {
		return
	}
	b.battleState().Input.BuildMX, b.battleState().Input.BuildMY = mx, my
	wx, _, wz := b.cursorWorld(mx, my)
	self := uint16(0)
	if frame, ok := b.currentSnapshot(); ok {
		self = uint16(frame.CommandPage.Builder)
	}
	footX, footZ := b.battleState().Input.BuildFootX, b.battleState().Input.BuildFootZ
	var def *content.UnitDef
	if b.cat != nil {
		def, _ = b.cat.Unit(b.battleState().Input.BuildDef)
	}
	rawX, rawZ := world.PlacementAnchor(wx, wz, footX, footZ)
	buildX, buildZ, preview := rawX, rawZ, false
	if b.communityClickSnapAllowed(mx) && !b.megamapOwnsPointer(mx, my) { // no click snap from the megamap (§3.15)
		buildX, buildZ, preview = b.communityBuildSnap(def, rawX, rawZ, footX, footZ, self, wx, wz)
	}
	b.battleState().Input.BuildCellX, b.battleState().Input.BuildCellZ = buildX, buildZ
	b.battleState().Input.BuildSnapPreview = preview
	result, err := b.checkProductPlacement(b.battleState().Input.BuildCellX, b.battleState().Input.BuildCellZ, def, footX, footZ, self)
	b.battleState().Input.BuildOK = err == nil
	b.battleState().Input.BuildNeedsClear = err == nil && result.OccupantsAdmitted
	if err == nil {
		b.battleState().Input.BuildSiteH = result.SiteHeight
	} else {
		// PreviewPlacement returns the same derived height on rejection; retaining
		// this value avoids a presentation-side terrain read or fallback rule.
		b.battleState().Input.BuildSiteH = result.SiteHeight
	}
}

// checkProductPlacement is the battle-side adapter to the canonical
// preview/commit predicate. It resolves movement/FBI terrain rules and uses
// the product's compiled footprint, matching construction exactly [R-P0-08]
// [07 §9].
//
// The human build cursor is the one caller in the whole executable that binds
// the blocker's fourth argument to a PLAYER record rather than null
// [04 R-P0-08-B §1], so the ghost goes through PreviewPlacementForCursor: it
// runs the known-site gate — the footprint centre projected onto the
// 32-world-unit LOS grid, a site off that grid or one the local viewing slot
// cannot currently see rejected outright — before the mapping option decides
// whether the occupancy rejections apply. The null-player form this used to
// call accepts a site the local player cannot see.
func (b *battleSession) checkProductPlacement(cx, cz int32, def *content.UnitDef, footX, footZ int32, self uint16) (world.PlacementResult, error) {
	if b == nil || b.sess == nil {
		return world.PlacementResult{}, fmt.Errorf("nanolathe: build placement not previewed: the battle has no session")
	}
	return b.sess.PreviewPlacementForCursor(cx, cz, def, footX, footZ, pool.Handle(self), b.communityPlacementFacing(def))
}

// placementRect returns the armed site's footprint as a screen rectangle
// [07 §9]. Retail projects the two cell-aligned corners with the ordinary
// half-height shear, using the site height for both, so the ghost lies flat on
// the ground the building will stand on rather than following the cursor.
func (b *battleSession) placementRect() (left, top, right, bottom int32) {
	l := b.battleState().Input.BuildCellX * 16
	t := b.battleState().Input.BuildCellZ * 16
	r := l + b.battleState().Input.BuildFootX*16
	btm := t + b.battleState().Input.BuildFootZ*16
	return b.siteRectToScreen(l, t, r, btm, b.battleState().Input.BuildSiteH)
}

// siteRectToScreen projects a map-pixel footprint rectangle standing at height
// h (in map-pixel height units) into viewport-relative screen pixels [03 §2.5].
// Both corners take the same height, which is what flattens the marker onto the
// ground plane instead of tilting it.
func (b *battleSession) siteRectToScreen(l, t, r, btm, h int32) (left, top, right, bottom int32) {
	if b.cam == nil {
		return l, t, r, btm
	}
	px := func(v int32) numeric.Fixed { return numeric.Fixed(int64(v) << 16) }
	x0, y0 := b.cam.WorldToScreen(px(l), px(h), px(t))
	x1, y1 := b.cam.WorldToScreen(px(r), px(h), px(btm))
	return x0 - camera.OriginX, y0 - camera.OriginY, x1 - camera.OriginX, y1 - camera.OriginY
}

// commitBuild queues a mobile-build order through the ordinary construction
// path [PLAN_08 C12/C23][P0-I05]; the session's construction pump drives the lifecycle.
// Site coordinates are passed at queue time and preserved on the queued node as GoalX/Y/Z [P0-I05]:
// the validated footprint center and site height carry the selected site via QueueMobileBuild.
// It uses catalog indices (not FNV hash) [P0-I05] and respects queue modifier (shift=queued) [04 §3.3][P0-I14].
// Every producer goes through one canonical payload constructor [P0-I03]: orders.NewMobileBuildNode / QueueMobileBuild.
// It is data-driven: product must be in builder's BuildMenus list; illegal placement queues nothing [R-P0-03].
func (b *battleSession) commitBuild(queued bool) bool {
	if !b.battleState().PlacementArmed() {
		return false
	}
	frame, ok := b.currentSnapshot()
	if !ok || frame.CommandPage.Builder == 0 {
		return false
	}
	v, found := snapshotUnitByHandle(frame, frame.CommandPage.Builder)
	if !found || b.sess == nil || v.Owner != b.sess.LocalOwner || !b.snapshotBuilder(v) {
		return false
	}
	// Retail's world click issues MOBILEBUILD to every selected builder with no
	// CANBUILD membership test [07 §9], and the order drain adds none
	// [04 R-ORD-02 §1]. The armed product is the installed gadget's resolved name
	// [07 §9], so a page product its builder's CANBUILD
	// omits (stock CORCS: CORSY, CORLLT) is placed like any other.
	var def *content.UnitDef
	if b.cat != nil {
		def, _ = b.cat.Unit(b.battleState().Input.BuildDef)
	}
	if !b.battleState().Input.BuildOK {
		return false // illegal placement queues nothing [R-P0-03]
	}
	// The order carries the footprint's center and the site height, not the raw
	// cursor point: retail recomputes the same cell-aligned anchor the ghost was
	// drawn on and stores `((foot + 2*cell) << 19)` per axis with the validator's
	// site height as Y [07 §9]. Sending the cursor point instead would put the
	// building half a footprint off the box the player aimed with.
	wx, wz := world.PlacementCenter(b.battleState().Input.BuildCellX, b.battleState().Input.BuildCellZ, b.battleState().Input.BuildFootX, b.battleState().Input.BuildFootZ)
	// A queued (Shift) click on a point that already carries a queued order of
	// this kind removes that order and issues nothing — one node, front-most
	// match, goal within one map cell on X and Z, product not part of the match
	// [07 R-P0-11 §6]. That test lives at the authoritative order-insertion
	// boundary, where the builder's live queue is, not here: the presentation
	// sends the same command either way and the session decides whether it adds
	// or removes. The Shift-gated overlay walks the live queues every frame, so
	// a removal stops drawing on the next published tick with no invalidation
	// of its own.
	//
	// Queue the typed command; the session applies it at the authoritative input
	// phase [01 §4.4][07 §9].
	wy := numeric.Fixed(int64(b.battleState().Input.BuildSiteH) << 16)
	if err := b.DispatchMobileBuildFacing(b.battleState().Input.BuildDef, wx, wy, wz, queued, b.communityPlacementFacing(def)); err != nil {
		fmt.Fprintf(os.Stderr, "nanolathe: build %s: %v\n", b.battleState().Input.BuildDef, err)
		return false
	}
	return true
}

// worldOverlayArmed reports whether this frame's UI stage has a world-positioned
// overlay to draw — the armed build ghost, or the Shift-gated order-queue
// overlay — and so has to open a world region for it
// (DESIGN_GPU_RENDERER §16.3). It is a superset of what the two draw: an armed
// placement whose pointer has left the viewport, or a held Shift with nothing
// queued, opens a region that stays empty, which costs the executor two schedule
// submissions and no pixels.
func (b *battleSession) worldOverlayArmed(cur *frame.Frame) bool {
	if b == nil {
		return false
	}
	state := b.battleState()
	if state == nil {
		return false
	}
	// The spawn ghost is a world marker exactly as an armed build is: it stands
	// on map cells and is projected by the record camera, so it must be recorded
	// inside the world region the executor scales. Left outside, its projected
	// rectangle would be laid down in presented pixels and drift from the cell
	// by the live zoom factor.
	return b.modernDrag != nil || b.handBoxDrag != nil || state.PlacementArmed() || b.cheatPlacementArmed() || b.communityReclaimSnapOverlayArmed() || (cur != nil && state.Input.ShiftHeld)
}

// drawBuildGhost draws the armed build site the way retail does [07 §9].
//
// The ghost stands on the footprint's own cell-aligned rectangle — not a box
// centered on the cursor — and takes a single colour chosen by site validity:
// logical palette entry 10 when the site is legal and 4 when it is not. Retail
// draws no text next to it; the product name and its cost live on the build
// button, and the cursor (`cursorfindsite` versus `cursortoofar`) carries the
// validity as well.
//
// The footprint outline retail draws is kept: two adjacent strokes in the same
// validity colour. A short thick arrow is added on the leading edge — same
// colour, same rectangle — because the turn the site will be built on is a word
// the outline never carried; both are part of the ghost, so neither can outlive
// the site check.
//
// Retail suppresses the ghost whenever the pointer leaves the world viewport,
// so it never appears over the side panel or the minimap.
func (b *battleSession) drawBuildGhost(c *client.Client) {
	// The single-player spawn ghost rides this marker rather than a projection
	// of its own: the armed build is the shape the player already knows, and the
	// record camera is what projects it, so both stay pinned under zoom.
	cheat := b.cheatPlacementArmed()
	if b.modernDrag != nil || (!b.battleState().PlacementArmed() && !cheat) || b.cam == nil {
		return
	}
	if cheat {
		if b.cheatPlace == nil {
			return
		}
		// The wheel is a smooth zoom: the camera keeps moving after input
		// dispatch, so a site resolved there would be projected by the next
		// frame's camera and the ghost would trail the pointer for the whole
		// ease. The site is therefore re-resolved here, where the camera the
		// frame draws with is already final, from the pointer this frame's
		// input dispatched with rather than from a word a panel that returned
		// early never wrote.
		if b.cheatPointerKnown {
			b.updateCheatPlacement(b.cheatPointerX, b.cheatPointerY)
		}
		if !b.cheatPlace.visible {
			return
		}
	} else if !b.overWorld(b.battleState().Input.PointerX, b.battleState().Input.PointerY) {
		return
	}
	// The ghost was snapped from the host-step pointer, so the cursor drawn with
	// it stays there too: Modern late positioning would otherwise carry the
	// cursor ahead of the ghost while the mouse sweeps (DESIGN_INTERFACE_HUD_INPUT,
	// placement feedback).
	if !cheat {
		// A build site is snapped from the record pointer, so the drawn cursor
		// stays with it. The spawn ghost tracks the live pointer instead and
		// must not have the cursor pinned behind it.
		c.PinCursorToRecord()
	}
	l, t, r, btm := b.placementRect()
	col := c.GUIColor(hud.GhostColorIllegal)
	if b.battleState().Input.BuildOK {
		col = c.GUIColor(hud.GhostColorLegal)
	}
	if cheat {
		// One colour for the whole ghost: the arrow is part of the body and
		// takes the same player slot the outline is drawn with, so the mark
		// cannot read as a separate red stamp inside a green hull.
		col = b.cheatGhostArrowColor(c)
	}
	if !cheat && b.sess != nil && b.sess.Community.ConstructionKickout {
		col = communityGhostColor(c, b.battleState().Input.BuildOK, b.battleState().Input.BuildNeedsClear, b.battleState().Input.BuildSnapPreview)
	}
	var def *content.UnitDef
	if b.cat != nil {
		key := b.battleState().Input.BuildDef
		if cheat {
			key = b.cheatPlace.key
		}
		def, _ = b.cat.Unit(key)
	}
	facing := b.communityPlacementFacing(def)
	if cheat {
		facing = b.cheatPlacementFacing()
	}
	// The footprint outline is retail's own ghost: two adjacent one-pixel
	// strokes, which read as one solid two-pixel border [07 §9]. Scale the whole
	// border rather than the separation between its strokes: ViewScale stores
	// half steps, so casting it to pixels creates a gap even at native zoom
	// (DESIGN_GPU_RENDERER §14.2).
	thickness := int(viewScaleOf(b).Px(2))
	for inset := 0; inset < thickness; inset++ {
		c.UIFrameRect(int(l)+inset, int(t)+inset, int(r-l)-2*inset, int(btm-t)-2*inset, col)
	}
	// The facing arrow stays on top of the outline: it names the turn the site
	// will be built on, which the outline alone never did.
	b.drawFacingArrow(c, l, t, r, btm, facing, col)
}

// drawFacingArrow marks the site's turn: a short thick arrow laid flat inside
// the footprint, running from the centre out to the leading edge of the turn
// the building will be created with. The drawlist has no polygon primitive, so
// the arrow is a shaft block plus a three-step tip, all axis-aligned — which is
// what the projected footprint is anyway, since the camera keeps its yaw.
func (b *battleSession) drawFacingArrow(c *client.Client, l, t, r, btm int32, facing units.StructureFacing, col uint8) {
	for _, blk := range placementArrowBlocks(l, t, r, btm, facing) {
		c.UIFillRect(int(blk.X), int(blk.Y), int(blk.W), int(blk.H), col)
	}
}

// arrowBlock is one axis-aligned rectangle of the facing arrow, in viewport
// pixels, ready for UIFillRect.
type arrowBlock struct{ X, Y, W, H int32 }

// placementArrowBlocks lays out the facing arrow inside a footprint rectangle
// already projected to viewport pixels. Sizes follow the footprint's short side
// rather than the view scale, so the arrow keeps its proportion from a 2x2
// solar panel to a 6x6 factory and at every zoom. Every block stays inside the
// rectangle, so the arrow never spills past the footprint the site check
// validated.
//
// South is the zero facing and the default for every product that cannot be
// turned; it points down, east right, north up and west left.
func placementArrowBlocks(l, t, r, btm int32, facing units.StructureFacing) []arrowBlock {
	w := r - l
	h := btm - t
	short := w
	if h < w {
		short = h
	}
	// Below a few pixels a filled arrow reads as noise; the validity colour on
	// the cursor already carries the answer at that size.
	if short < 6 {
		return nil
	}
	// A short shaft: the turn mark is read at a glance, not measured, and a
	// long one competes with the outline it sits in.
	length := short * 15 / 100
	thick := short * 13 / 100
	var dx, dy int32
	switch facing {
	case units.FacingEast:
		dx = 1
	case units.FacingNorth:
		dy = -1
	case units.FacingWest:
		dx = -1
	default:
		dy = 1
	}
	const margin int32 = 2
	// Never run past the far edge: on a tall 2x4 site an east-facing arrow
	// would otherwise reach out of the footprint on the short axis.
	span := h
	if dx != 0 {
		span = w
	}
	if length > span/2-margin {
		length = span/2 - margin
	}
	if length < 4 {
		return nil
	}
	if thick < 2 {
		thick = 2
	}
	if thick > length/2 {
		thick = length / 2
	}
	if thick < 1 {
		thick = 1
	}
	cx := l + w/2
	cy := t + h/2
	tipX, tipY := cx, cy
	if dx == 0 {
		tipY = cy + dy*(h/2-margin)
	} else {
		tipX = cx + dx*(w/2-margin)
	}
	blocks := make([]arrowBlock, 0, 4)
	// add places one block whose centre lies `back` pixels behind the tip and
	// whose extent along the arrow is `size`, across it `across`.
	add := func(back, size, across int32) {
		if size < 1 || across < 1 {
			return
		}
		bx := tipX - dx*back
		by := tipY - dy*back
		if dx == 0 {
			blocks = append(blocks, arrowBlock{X: bx - across/2, Y: by - size/2, W: across, H: size})
			return
		}
		blocks = append(blocks, arrowBlock{X: bx - size/2, Y: by - across/2, W: size, H: across})
	}
	tipLen := length * 45 / 100
	shaftLen := length - tipLen
	add(tipLen+shaftLen/2, shaftLen, thick)
	// The tip widens away from the point: 0.6x the shaft width at the very
	// front, then 1.1x and 1.6x where it meets the shaft. The last segment
	// takes the division remainder so the tip butts against the shaft with no
	// one-pixel seam.
	seg := tipLen / 3
	if seg < 1 {
		seg = 1
	}
	var back int32
	for i := int32(0); i < 3; i++ {
		size := seg
		if i == 2 {
			size = tipLen - 2*seg
		}
		add(back+size/2, size, thick*(6+5*i)/10)
		back += size
	}
	return blocks
}

// communityGhostColor is the ghost colour under construction kickout
// (community patch engine CP-CON-1, CP-CON-6). The patch keeps two drawers.
// While its click-snap preview owns the site it draws physical palette
// entries 234 (clear), 240 (own-unit clearance) and 214 (rejected), bypassing
// the GUI map; in the stock palette 240 is black and only a mod palette such
// as ProTA's makes it yellow. Every other site keeps the engine's ghost, which
// forms its colour as the illegal entry 4 plus a legal offset masked in by the
// site-valid bit [07 §9]: retail's offset 6 gives entry 10, and the patch's
// clearance offset 10 gives entry 14, the yellow the patch shows over its own
// units. Drawing physical 240 there instead is what turned that ghost black
// (issue #33).
func communityGhostColor(c *client.Client, ok, needsClear, preview bool) uint8 {
	if preview {
		switch {
		case !ok:
			return 214
		case needsClear:
			return 240
		}
		return 234
	}
	switch {
	case !ok:
		return c.GUIColor(hud.GhostColorIllegal)
	case needsClear:
		return c.GUIColor(hud.GhostColorClearance)
	}
	return c.GUIColor(hud.GhostColorLegal)
}

func footprintCellsForCatalog(cat *content.Catalog, def *content.UnitDef) (footX, footZ int32) {
	// HUD preview must resolve the same compiled movement/FBI footprint as the
	// sim [R-P0-08][07 §9] C-7: prefer the world helper so the two cannot
	// diverge.
	return world.FootprintForUnit(cat, def)
}
