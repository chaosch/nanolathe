package session

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// A script probe prints every live unit's script-visible state once per tick
// inside a small window, so two runs of one replay at two drain widths can be
// diffed and the first unit that disagrees named. NANOLATHE_STATE_DUMP=from-to
// enables it and NANOLATHE_STATE_DUMP_FILE names the sink (stderr by default).
//
// The rows are written in handle order rather than slot-walk order, because the
// slot walk is what differs between widths and the diff has to be about the
// state, not about the visit order.
var scriptProbeOnce sync.Once
var scriptProbeFrom, scriptProbeTo uint32
var scriptProbeOn bool
var scriptProbeOut *os.File

func scriptProbeRange() bool {
	scriptProbeOnce.Do(func() {
		raw := strings.TrimSpace(os.Getenv("NANOLATHE_STATE_DUMP"))
		if raw == "" {
			return
		}
		lo, hi, ok := strings.Cut(raw, "-")
		if !ok {
			return
		}
		from, errFrom := strconv.ParseUint(strings.TrimSpace(lo), 10, 32)
		to, errTo := strconv.ParseUint(strings.TrimSpace(hi), 10, 32)
		if errFrom != nil || errTo != nil || from > to {
			return
		}
		scriptProbeFrom, scriptProbeTo, scriptProbeOn = uint32(from), uint32(to), true
		scriptProbeOut = os.Stderr
		if path := strings.TrimSpace(os.Getenv("NANOLATHE_STATE_DUMP_FILE")); path != "" {
			if f, err := os.Create(path); err == nil {
				scriptProbeOut = f
			}
		}
	})
	return scriptProbeOn
}

type scriptProbeRow struct {
	handle    uint32
	serial    uint64
	x, y, z   int64
	health    int32
	owner     uint8
	dying     bool
	remaining uint32 // float32 bits, so the diff compares the stored word
}

// dumpScriptProbe writes the tick's live units after the block has drained.
// Build progress goes out as raw float bits: the value is a float32 remainder
// and printing it through %f would round two different words into one line.
//
// Serial and Dying are here because the unit checksum hashes exactly
// handle, AllocationSerial, owner, Dying, X, Y, Z and health. A width pair can
// agree on every position while disagreeing on one of those two, which shows up
// as two identical probes and two different checksums.
func (s *Session) dumpScriptProbe() {
	if s == nil || s.Units == nil {
		return
	}
	if !scriptProbeRange() {
		return
	}
	tick := s.Clock.GlobalTick
	if tick < scriptProbeFrom || tick > scriptProbeTo {
		return
	}
	rows := make([]scriptProbeRow, 0, 1024)
	for _, u := range s.Units.IterSliced() {
		if u == nil || !u.Alive {
			continue
		}
		rows = append(rows, scriptProbeRow{
			handle:    uint32(u.Handle),
			serial:    u.AllocationSerial,
			x:         int64(u.X),
			y:         int64(u.Y),
			z:         int64(u.Z),
			health:    u.Health,
			owner:     u.Owner,
			dying:     u.Dying,
			remaining: math.Float32bits(u.Remaining),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].handle < rows[j].handle })
	fmt.Fprintf(scriptProbeOut, "S %d %d\n", tick, len(rows))
	for _, r := range rows {
		dying := 0
		if r.dying {
			dying = 1
		}
		fmt.Fprintf(scriptProbeOut, "U %d %d %d %d %d %d %d %d %d %08x\n",
			tick, r.handle, r.serial, r.x, r.y, r.z, r.health, r.owner, dying, r.remaining)
	}
}
