package main

import (
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// bindVoicePositions teaches the audio service where a queued unit voice line
// comes from. The queue callback receives the unit handle [03 §8.3], and the
// service mixes a voice as an interface cue unless the host answers that
// handle with a world position: every acknowledgement, build report and
// reclaim line then plays at one loudness from any camera and stays audible
// through any recorded seat. The binding is idempotent and only reads
// presentation state [I6].
func bindVoicePositions(b *battleSession) {
	if b == nil || b.sess == nil || b.sess.Audio == nil || b.sess.Units == nil {
		return
	}
	world := b.sess.Units
	b.sess.Audio.SetVoicePosition(func(h pool.Handle) ([3]numeric.Fixed, bool) {
		if h == 0 {
			return [3]numeric.Fixed{}, false
		}
		u := world.Unit(h)
		// A freed slot may already carry a later occupant; a stale handle
		// must stay silent rather than answer from the new unit.
		if u == nil || u.Handle != h {
			return [3]numeric.Fixed{}, false
		}
		return [3]numeric.Fixed{u.X, u.Y, u.Z}, true
	})
	// A unit line belongs to its owner's seat. Only the seat the picture is
	// drawn for reports; a playback switched to the other commander stops
	// hearing and printing the recorded seat's lines.
	b.sess.Audio.SetLineFilter(func(h pool.Handle) bool {
		if h == 0 {
			return false
		}
		u := world.Unit(h)
		return u != nil && u.Handle == h && u.Owner == b.sess.AudibleSeat()
	})
}
