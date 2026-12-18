package session

// The checksum stream probe writes the exact rows UnitStateChecksum hashes, in
// hash order, at every recorded checkpoint. A replay comparison only ever looks
// at those rows, so diffing two drain widths' files names the first unit and the
// first field that disagree, without having to guess a tick window.
//
// Set NANOLATHE_CHECKSUM_STREAM to a file path to enable it; the file is created
// (truncated) when the probe opens it. Lines:
//
//	R <tick> <player> <index> <handle> <serial> <owner> <dying> <x> <y> <z> <health>
//	H <tick> <sumFirst8> <sumSecond8>
//
// A width pair that agrees on every R line of a tick but not on its H line has a
// pool slice or ordering difference, not a value difference: player and index
// are on the R line for exactly that reason.
//
// The walk is a second pass, deliberately kept out of UnitStateChecksum's own
// loop: that function must stay allocation free, and passing its stack row to a
// printer would make it escape.

import (
	"fmt"
	"os"

	"github.com/nanolathe-gg/nanolathe/internal/units"
)

var (
	checksumStreamActive bool
	checksumStreamOut    *os.File
)

func init() {
	path := os.Getenv("NANOLATHE_CHECKSUM_STREAM")
	if path == "" {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nanolathe: checksum stream probe: %v\n", err)
		return
	}
	checksumStreamOut = f
	checksumStreamActive = true
}

// dumpChecksumStream re-walks the checksum's own order and prints it.
func (s *Session) dumpChecksumStream(sum [32]byte) {
	if checksumStreamOut == nil || s == nil || s.Units == nil {
		return
	}
	var tick uint32
	if s.Clock != nil {
		tick = s.Clock.GlobalTick
	}
	for player := 0; player < 10; player++ {
		index := 0
		s.Units.ForEachPlayerSliceLive(player, func(u *units.Unit) {
			dying := 0
			if u.Dying {
				dying = 1
			}
			fmt.Fprintf(checksumStreamOut, "R %d %d %d %d %d %d %d %d %d %d %d\n",
				tick, player, index,
				uint16(u.Handle), u.AllocationSerial, u.Owner, dying,
				int64(u.X), int64(u.Y), int64(u.Z), uint32(u.Health))
			index++
		})
	}
	fmt.Fprintf(checksumStreamOut, "H %d %x %x\n", tick, sum[:8], sum[8:16])
}
