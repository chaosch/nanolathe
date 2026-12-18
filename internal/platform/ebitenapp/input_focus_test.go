package ebitenapp

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/input"
)

// TestUnfocusedFrameDropsAStuckModifier pins the focus rule: a window that
// loses focus receives no key-up for a modifier that was down at the switch, so
// the unfocused frame must publish no held modifier. Without the clear the held
// bit outlives the focus, the GUI keeps claiming the pointer, and the camera
// wheel reads as "not over the battle".
func TestUnfocusedFrameDropsAStuckModifier(t *testing.T) {
	in := input.NewState()
	sample := sampledInput{}
	sample.modifiers.Alt = true
	sample.heldModifiers.Alt = true
	sample.keys[input.KeyAlt] = true
	sample.heldKeys[input.KeyAlt] = true

	applyInputWith(in, sample, &doubleClickRecognizer{})
	if !in.Kbd.KeyHeld(input.KeyAlt) {
		t.Fatalf("a focused frame must publish the held Alt it sampled")
	}

	unfocused := sample
	unfocused.clearHeld()
	applyInputWith(in, unfocused, &doubleClickRecognizer{})
	if in.Kbd.KeyHeld(input.KeyAlt) {
		t.Fatalf("an unfocused frame still publishes a held Alt")
	}
	if in.Kbd.HasShift() {
		t.Fatalf("an unfocused frame still publishes a held Shift")
	}
	if in.Mouse.Held(input.MouseButtonLeft) {
		t.Fatalf("an unfocused frame still publishes a held button")
	}
}
