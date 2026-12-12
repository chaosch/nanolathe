package main

// The factory mouth a placement turns with itself (community patch engine
// CP-CON-5). A structure's facing already turns its footprint, its yard and the
// script's exit piece — the product leaves through the turned mouth — but the
// player cannot see which way that mouth points until the factory is built.
// This pass paints the closed-only yard corridor and an arrow out of it, so
// the rotation key is a decision instead of a guess.

import (
	"math"

	"github.com/nanolathe-gg/nanolathe/internal/client"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/hud"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// drawCommunityExitHint paints the armed site's exit corridor. It runs inside
// the world-overlay region that drawBuildGhost's caller opens, after the ghost
// itself, and adds nothing when the definition has no corridor.
func (b *battleSession) drawCommunityExitHint(c *client.Client) {
	if b == nil || c == nil || b.cam == nil || b.sess == nil || b.sess.Build == nil || b.cat == nil {
		return
	}
	if b.modernDrag != nil || !b.battleState().PlacementArmed() {
		return
	}
	if !b.overWorld(b.battleState().Input.PointerX, b.battleState().Input.PointerY) {
		return
	}
	input := &b.battleState().Input
	def, ok := b.cat.Unit(input.BuildDef)
	// The hint exists for the factory mouth a turn moves; other buildings have
	// no corridor to show and no reason to turn.
	if !ok || def == nil || def.BMCode != 0 || !def.Builder {
		return
	}
	b.drawExitHintAt(c, def, input.BuildCellX, input.BuildCellZ, input.BuildSiteH, b.communityPlacementFacing(def))
}

// drawExitHintAt paints one site's corridor and mouth arrow.
func (b *battleSession) drawExitHintAt(c *client.Client, def *content.UnitDef, cellX, cellZ, height int32, facing units.StructureFacing) {
	geometry, err := b.sess.Build.StructureGeometry(def, facing)
	if err != nil {
		return
	}
	cells, centreX, centreZ, ok := geometry.ExitCorridor()
	if !ok {
		return
	}
	colour := uint8(hud.GhostColorIllegal)
	if b.battleState().Input.BuildOK {
		colour = hud.GhostColorLegal
	}
	dim := uint8(hud.GhostColorIllegal)
	// One thin frame per corridor cell, drawn on the ground plane the ghost
	// sits on so it stays flat while the camera turns.
	thickness := int(viewScaleOf(b).Px(1))
	for _, cell := range cells {
		// siteRectToScreen takes world pixels, not cells: the neighbours in
		// this file all multiply by 16. Passing cells put the corridor at the
		// world origin, which is the cluster of boxes the play-test saw on the
		// corner of the UI.
		l, t, r, btm := b.siteRectToScreen(
			(cellX+cell[0])*16, (cellZ+cell[1])*16, (cellX+cell[0]+1)*16, (cellZ+cell[1]+1)*16, height)
		for inset := 0; inset < thickness; inset++ {
			if r-l <= int32(2*inset) || btm-t <= int32(2*inset) {
				break
			}
			c.UIFrameRect(int(l)+inset, int(t)+inset, int(r-l)-2*inset, int(btm-t)-2*inset, dim)
		}
	}
	// The mouth arrow leaves the corridor centroid along its outward normal:
	// both endpoints project from world cells, so the mirror between yard rows
	// and the world's Z axis needs no separate answer here.
	cx := float64(cellX) + float64(geometry.FootprintX)/2 + centreX
	cz := float64(cellZ) + float64(geometry.FootprintZ)/2 + centreZ
	// Normalise the centroid offset to one cell, then extend the arrow one
	// more cell outward: the tip stands clear of the building.
	dx, dz := centreX, centreZ
	length := max(absf(dx), absf(dz))
	if length == 0 {
		return
	}
	dx, dz = dx/length, dz/length
	fromX, fromY := b.worldCellToScreen(cx, cz, height)
	toX, toY := b.worldCellToScreen(cx+dx*2, cz+dz*2, height)
	drawMouthArrow(c, fromX, fromY, toX, toY, colour)
}

// worldCellToScreen projects a fractional world cell to viewport-relative
// screen pixels on the ground plane at the given height.
func (b *battleSession) worldCellToScreen(cellX, cellZ float64, height int32) (int32, int32) {
	fx := int32(cellX * 16)
	fz := int32(cellZ * 16)
	l, t, _, _ := b.siteRectToScreen(fx, fz, fx, fz, height)
	return l, t
}

// drawMouthArrow paints a shaft and a triangular head from (x0,y0) to (x1,y1)
// with the UI's rectangle primitive: no path API, so the head is three
// shrinking bands across the shaft's end.
func drawMouthArrow(c *client.Client, x0, y0, x1, y1 int32, colour uint8) {
	if c == nil {
		return
	}
	const width = 2
	dx, dy := float64(x1-x0), float64(y1-y0)
	length := dx*dx + dy*dy
	if length == 0 {
		return
	}
	steps := int(math.Sqrt(length))
	if steps < 1 {
		steps = 1
	}
	shaftEnd := steps * 3 / 4
	for i := 0; i < shaftEnd; i++ {
		px := float64(x0) + dx*float64(i)/float64(steps)
		py := float64(y0) + dy*float64(i)/float64(steps)
		c.UIFillRect(int(px)-width/2, int(py)-width/2, width, width, colour)
	}
	// Head: bands perpendicular to the shaft, narrowing toward the tip.
	perX, perY := -dy/float64(steps), dx/float64(steps)
	for i := shaftEnd; i <= steps; i++ {
		t := float64(i-shaftEnd) / float64(max(1, steps-shaftEnd))
		half := float64(max(1, int(3*(1-t))))
		px := float64(x0) + dx*float64(i)/float64(steps)
		py := float64(y0) + dy*float64(i)/float64(steps)
		ax := int32(px + perX*half)
		ay := int32(py + perY*half)
		bx := int32(px - perX*half)
		by := int32(py - perY*half)
		rectBetween(c, ax, ay, bx, by, colour)
	}
}

// rectBetween fills the axis-aligned rectangle spanning two points, one pixel
// wide on the shorter axis.
func rectBetween(c *client.Client, x0, y0, x1, y1 int32, colour uint8) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if x1 == x0 {
		x1++
	}
	if y1 == y0 {
		y1++
	}
	c.UIFillRect(int(x0), int(y0), int(x1-x0), int(y1-y0), colour)
}

func absf(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
