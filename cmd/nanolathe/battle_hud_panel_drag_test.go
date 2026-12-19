package main

import (
	"image"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/settings"
)

// The Survival lines are a display with a grip: a press that stays put does
// nothing, and a press that travels carries the panel with the pointer and
// holds it inside the chrome.
func TestSurvivalPanelDragsInsideTheChrome(t *testing.T) {
	b := &battleSession{}
	b.survivalPanelRect = image.Rect(500, 30, 600, 70)
	mouse := &input.MouseState{}
	press := func(x, y float32) bool {
		mouse.SetPosition(x, y)
		mouse.SetButton(input.MouseButtonLeft, true)
		return b.serviceSurvivalPanelPointer(mouse, int32(x), int32(y))
	}
	move := func(x, y float32) bool {
		mouse.SetPosition(x, y)
		return b.serviceSurvivalPanelPointer(mouse, int32(x), int32(y))
	}
	release := func(x, y float32) bool {
		mouse.SetPosition(x, y)
		mouse.SetButton(input.MouseButtonLeft, false)
		return b.serviceSurvivalPanelPointer(mouse, int32(x), int32(y))
	}

	if release(10, 10) {
		t.Fatal("a press outside the panel was taken")
	}
	if !press(510, 36) {
		t.Fatal("a press on the panel was not taken")
	}
	if move(512, 37); b.survivalPanel.placed {
		t.Fatal("a press that did not travel moved the panel")
	}
	if !move(300, 200) {
		t.Fatal("the grip was not taken")
	}
	if !release(300, 200) {
		t.Fatal("the release was not taken")
	}
	if got, want := b.survivalPanel.pos, image.Pt(290, 194); got != want {
		t.Fatalf("corner %v, want %v", got, want)
	}
	if !b.survivalPanel.placed || b.survivalPanel.drag {
		t.Fatalf("placed %v drag %v after the release", b.survivalPanel.placed, b.survivalPanel.drag)
	}
}

// A dragged corner is clamped into the surface rather than carried off it, and
// the allied panel is clamped into the world viewport rather than the whole
// chrome.
func TestHUDPanelCornersStayInsideTheirBounds(t *testing.T) {
	surface := image.Rect(0, 0, 1280, 720)
	p := hudPanelPlacement{pos: image.Pt(-500, 9000), placed: true}
	if at := hudPanelCorner(p, image.Pt(0, 0), image.Pt(120, 40), surface); at != (image.Pt(0, 680)) {
		t.Fatalf("corner %v was not clamped into the surface", at)
	}
	p = hudPanelPlacement{pos: image.Pt(1280, 40), placed: true}
	if at := hudPanelCorner(p, image.Pt(0, 0), image.Pt(120, 40), surface); at.X != 1280-120 {
		t.Fatalf("corner %v was not clamped to the right edge", at)
	}
	mapArea := image.Rect(520, 20, 1280, 440)
	p = hudPanelPlacement{pos: image.Pt(100, 700), placed: true}
	if at := hudPanelCorner(p, image.Pt(0, 0), image.Pt(14, 14), mapArea); at != (image.Pt(520, 426)) {
		t.Fatalf("allied corner %v escaped the world viewport", at)
	}
}

// A click on the allied +/- widget still toggles the panel, and a press that
// travels moves the panel instead of toggling it.
func TestAlliedPanelClickTogglesAndDragMoves(t *testing.T) {
	for _, tc := range []struct {
		name   string
		dragTo image.Point
		toggle bool
	}{
		{"click", image.Point{}, true},
		{"drag", image.Point{600, 300}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &battleSession{}
			b.hostPresentation = &settings.Presentation{AlliedResources: 1}
			x, y := b.incomeWidget()
			mouse := input.MouseState{}
			mouse.SetPosition(float32(x+2), float32(y+2))
			mouse.SetButton(input.MouseButtonLeft, true)
			if !b.serviceCommunityIncome(mouse) {
				t.Fatal("a press on the widget was not taken")
			}
			if tc.dragTo != (image.Point{}) {
				mouse.SetPosition(float32(tc.dragTo.X), float32(tc.dragTo.Y))
				b.serviceCommunityIncome(mouse)
			} else {
				mouse.SetPosition(float32(x+1), float32(y+3))
			}
			mouse.SetButton(input.MouseButtonLeft, false)
			if !b.serviceCommunityIncome(mouse) {
				t.Fatal("the release was not taken")
			}
			if got := b.incomeMinimized; got != tc.toggle {
				t.Fatalf("minimized %v, want %v", got, tc.toggle)
			}
			if dragged := b.alliedPanel.placed; dragged != (tc.dragTo != (image.Point{})) {
				t.Fatalf("placed %v for a %s", dragged, tc.name)
			}
		})
	}
}

// The Survival block is right-aligned, so a dragged corner stores its right
// edge and a line that gains a digit widens the panel to the left: the edge
// the operator parked stays where it was put.
func TestSurvivalPanelKeepsItsRightEdgeWhenTheTextGrows(t *testing.T) {
	surface := image.Rect(0, 0, 1280, 720)
	b := &battleSession{}
	b.survivalPanelRect = image.Rect(500, 30, 600, 70)
	mouse := &input.MouseState{}
	b.survivalPanel.anchorRight = true
	mouse.SetPosition(510, 36)
	mouse.SetButton(input.MouseButtonLeft, true)
	if !b.serviceSurvivalPanelPointer(mouse, 510, 36) {
		t.Fatal("the press was not taken")
	}
	mouse.SetPosition(300, 200)
	b.serviceSurvivalPanelPointer(mouse, 300, 200)
	mouse.SetButton(input.MouseButtonLeft, false)
	b.serviceSurvivalPanelPointer(mouse, 300, 200)
	if got, want := b.survivalPanel.pos, image.Pt(390, 194); got != want {
		t.Fatalf("stored corner %v, want the right edge %v", got, want)
	}
	narrow := hudPanelCorner(b.survivalPanel, image.Pt(surface.Max.X-104, 34), image.Pt(100, 40), surface)
	wide := hudPanelCorner(b.survivalPanel, image.Pt(surface.Max.X-104, 34), image.Pt(140, 40), surface)
	if narrow.X+100 != wide.X+140 {
		t.Fatalf("right edges %d and %d, want the same edge", narrow.X+100, wide.X+140)
	}
	if wide.X != narrow.X-40 {
		t.Fatalf("wider panel starts at %d, want %d: it must grow to the left", wide.X, narrow.X-40)
	}
}
