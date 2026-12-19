package main

// The two optional right-side overlays — the Survival wave and score lines and
// the allied resource panel — used to sit on fixed corners in the top right,
// where they covered the Space-held score panel. Each is now a panel the
// operator can drag, and whose corner survives a restart
// (settings.Presentation's SurvivalPanel* and AlliedPanel* fields).

import (
	"fmt"
	"image"
	"os"

	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/settings"
)

// hudPanelKind names one draggable overlay.
type hudPanelKind int

const (
	hudPanelSurvival hudPanelKind = iota
	hudPanelAllied
)

// hudPanelPlacement is a draggable panel's corner: where it was dragged to,
// whether that survives a restart, and the live grip.
type hudPanelPlacement struct {
	pos      image.Point
	placed   bool
	restored bool // the saved corner has been consulted once
	// anchorRight stores the right edge as pos.X instead of the left one, so a
	// right-aligned block grows towards the map when its text gets longer
	// instead of towards the screen edge.
	anchorRight bool
	drag        bool
	moved       bool
	start       image.Point
	grab        image.Point
}

// hudPanelDragThreshold is how far a grip travels before it counts as a drag,
// so a click on the panel stays a click.
const hudPanelDragThreshold = 4

// hudPanelClamp holds a corner inside bounds.
func hudPanelClamp(p image.Point, size image.Point, bounds image.Rectangle) image.Point {
	return image.Pt(
		min(max(p.X, bounds.Min.X), max(bounds.Max.X-size.X, bounds.Min.X)),
		min(max(p.Y, bounds.Min.Y), max(bounds.Max.Y-size.Y, bounds.Min.Y)),
	)
}

// hudPanelCorner resolves a panel's top-left: the dragged corner once the
// operator moved it, the caller's default otherwise.
func hudPanelCorner(p hudPanelPlacement, def, size image.Point, bounds image.Rectangle) image.Point {
	if !p.placed {
		return hudPanelClamp(def, size, bounds)
	}
	if p.anchorRight {
		return hudPanelClamp(image.Pt(p.pos.X-size.X, p.pos.Y), size, bounds)
	}
	return hudPanelClamp(p.pos, size, bounds)
}

// restoreHUDPanel reads a panel's saved corner once, so the first frame draws
// it where the operator left it.
func restoreHUDPanel(p *hudPanelPlacement, x, y int, placed bool) {
	if p == nil || p.restored {
		return
	}
	p.restored = true
	if placed {
		p.pos, p.placed = image.Pt(x, y), true
	}
}

// worldPanelBounds is the world viewport in chrome virtual pixels: the area a
// panel that belongs over the map is held inside. The Survival lines are not
// one — they may be parked anywhere on the chrome — but the allied resource
// panel is too large to be dumped over the strip's readouts.
func (b *battleSession) worldPanelBounds() image.Rectangle {
	w, h := b.surfaceSize()
	sw, sh := b.railRegion().VirtualSize(int(w), int(h))
	if b == nil || b.cam == nil {
		return image.Rect(0, 0, sw, sh)
	}
	left, top, bottom := b.cam.ChromeInset()
	k := int(b.chromeScale())
	return image.Rect(int(left)/k, int(top)/k, sw, max(int(h-bottom)/k, 0))
}

// gripHUDPanel runs one frame of a panel's drag from a press that already took
// hold at grab. It reports whether the pointer stayed taken, whether the grip
// has ended, and whether it moved the panel.
func gripHUDPanel(p *hudPanelPlacement, mouse *input.MouseState, at, size image.Point, bounds image.Rectangle) (taken, ended, moved bool) {
	if !mouse.Held(input.MouseButtonLeft) {
		p.drag = false
		return true, true, p.moved
	}
	if d := at.Sub(p.start); d.X > -hudPanelDragThreshold && d.X < hudPanelDragThreshold && d.Y > -hudPanelDragThreshold && d.Y < hudPanelDragThreshold {
		return true, false, false
	}
	p.pos = hudPanelClamp(at.Sub(p.grab), size, bounds)
	if p.anchorRight {
		p.pos.X += size.X
	}
	p.placed, p.moved = true, true
	return true, false, false
}

// rememberHUDPanelCorner writes a dragged panel's corner into the saved
// presentation. Only the windowed entry point that owns the settings file
// writes it (settingsWritable); every other path keeps the live shell value.
func (b *battleSession) rememberHUDPanelCorner(kind hudPanelKind, pos image.Point) {
	if b == nil || b.shell == nil {
		return
	}
	apply := func(p *settings.Presentation) {
		switch kind {
		case hudPanelSurvival:
			p.SurvivalPanelX, p.SurvivalPanelY, p.SurvivalPanelPlaced = pos.X, pos.Y, 1
		case hudPanelAllied:
			p.AlliedPanelX, p.AlliedPanelY, p.AlliedPanelPlaced = pos.X, pos.Y, 1
		}
	}
	apply(&b.shell.presentation)
	if !b.shell.settingsWritable {
		return
	}
	current, err := settings.Load()
	if err != nil {
		return
	}
	apply(&current.Presentation)
	if err := current.Save(); err != nil {
		fmt.Fprintf(os.Stderr, "nanolathe: %v\n", err)
	}
}
