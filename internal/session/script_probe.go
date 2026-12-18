package session

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/nanolathe-gg/nanolathe/internal/orders"
)

// A script probe prints every live unit's script-visible state once per tick
// inside a small window, so two runs of one replay at two drain widths can be
// diffed and the first unit that disagrees named. NANOLATHE_STATE_DUMP=from-to
// enables it and NANOLATHE_STATE_DUMP_FILE names the sink (stderr by default).
//
// The rows are written in handle order rather than slot-walk order, because the
// slot walk is what differs between widths and the diff has to be about the
// state, not about the visit order.
//
// Values are unquoted before parsing. Windows cmd keeps the quotes of
// `set NANOLATHE_STATE_DUMP="10-20"`, which makes the range unparseable and
// turns the probe off without a word; that has already cost one run.
var scriptProbeOnce sync.Once
var scriptProbeFrom, scriptProbeTo uint32
var scriptProbeOn bool
var scriptProbeOut *os.File

// probeUnquote trims the whitespace and the quotes a shell may have kept.
func probeUnquote(s string) string {
	return strings.Trim(strings.TrimSpace(s), `"`)
}

// StateDumpOnMismatch reports whether a failed checksum compare should dump the
// tick it failed on. Reading NANOLATHE_STATE_DUMP alone cannot find a
// divergence whose tick moves between runs, which is exactly what a width pair
// does.
func StateDumpOnMismatch() bool {
	switch strings.ToLower(probeUnquote(os.Getenv("NANOLATHE_STATE_DUMP_ON_MISMATCH"))) {
	case "1", "on", "true", "yes":
		return true
	}
	return false
}

func scriptProbeRange() bool {
	scriptProbeOnce.Do(func() {
		raw := strings.ToLower(probeUnquote(os.Getenv("NANOLATHE_STATE_DUMP")))
		if raw == "" {
			return
		}
		open := func() {
			scriptProbeOut = os.Stderr
			if path := probeUnquote(os.Getenv("NANOLATHE_STATE_DUMP_FILE")); path != "" {
				if f, err := os.Create(path); err == nil {
					scriptProbeOut = f
				}
			}
		}
		// "all" records every tick. A diverging tick moves between runs, so a
		// range is a guess; the whole recording is small once the field is thin.
		if raw == "all" || raw == "*" {
			scriptProbeFrom, scriptProbeTo, scriptProbeOn = 0, ^uint32(0), true
			open()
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
		open()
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
	// The movement half of the record, and the reason it is here: a unit that
	// starts moving one tick late looks like a one-point health gap two ticks
	// later, because arriving is what heals it. Move.Mode says whether the
	// mover is live at all, Speed and the velocity triple say whether it will
	// displace next tick, and PendingHeading/PendingSpeed are the script's
	// request still queued for the movement window. A width pair that agrees
	// on X/Y/Z but not on the pending pair has lost the request in the handoff
	// rather than in the walk.
	mode       uint8
	speed      int32
	velX, velZ int32
	pendSpeed  int32
	pendHdg    uint16
	// The steering inputs. Two widths can agree on position, speed and both
	// pending words and still take different headings next tick, because the
	// turning target is not the pending heading: it is routeTargets(route) over
	// the published waypoints, gated by whether an order head still holds a
	// goal. Heading and Pitch are the integrator's own state and never appeared
	// in the checksum, so they are the pair a same-position divergence hides
	// in. Route and order columns are what the reachability test reads.
	heading uint16
	pitch   uint16
	rActive int
	rCount  int
	rWant   int
	rStatus int32
	rTick   uint32
	rP0x    int32
	rP0z    int32
	rP1x    int32
	rP1z    int32
	oID     int64 // -1 for no head
	oGX     int64
	oGZ     int64
}

// DumpScriptProbeAt writes one tick's rows on demand, for a caller that knows
// the interesting tick only at the moment it has already gone wrong.
func (s *Session) DumpScriptProbeAt(tick uint32) {
	if s == nil || s.Units == nil {
		return
	}
	scriptProbeRange()
	if scriptProbeOut == nil {
		scriptProbeOut = os.Stderr
	}
	s.dumpScriptProbeRows(tick, true)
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
	s.dumpScriptProbeRows(s.Clock.GlobalTick, false)
}

// dumpScriptProbeRows prints one tick. force writes outside the window on
// purpose: an on-demand caller already knows this is the tick that matters.
func (s *Session) dumpScriptProbeRows(tick uint32, force bool) {
	if !force && (tick < scriptProbeFrom || tick > scriptProbeTo) {
		return
	}
	rows := make([]scriptProbeRow, 0, 1024)
	for _, u := range s.Units.IterSliced() {
		if u == nil || !u.Alive {
			continue
		}
		r := scriptProbeRow{
			handle:    uint32(u.Handle),
			serial:    u.AllocationSerial,
			x:         int64(u.X),
			y:         int64(u.Y),
			z:         int64(u.Z),
			health:    u.Health,
			owner:     u.Owner,
			dying:     u.Dying,
			remaining: math.Float32bits(u.Remaining),
			mode:      u.Move.Mode,
			speed:     int32(u.Move.Speed),
			velX:      int32(u.Move.VelX),
			velZ:      int32(u.Move.VelZ),
			pendSpeed: u.Move.PendingSpeed,
			pendHdg:   uint16(u.Move.PendingHeading),
			heading:   u.Move.Heading,
			pitch:     u.Move.Pitch,
			oID:       -1,
		}
		if s.Movement != nil {
			if rt := s.Movement.Routes[u.Handle]; rt != nil {
				if rt.Active {
					r.rActive = 1
				}
				if rt.WantsRepath {
					r.rWant = 1
				}
				r.rCount = int(rt.Count)
				r.rStatus = int32(rt.Status)
				r.rTick = rt.LastRequestTick
				if rt.Count > 0 {
					r.rP0x, r.rP0z = rt.Points[0].X, rt.Points[0].Z
				}
				if rt.Count > 1 {
					r.rP1x, r.rP1z = rt.Points[1].X, rt.Points[1].Z
				}
			}
		}
		if q := orders.QueueForUnit(u); q != nil {
			if h := q.Head(); h != nil {
				r.oID = int64(uint32(h.ID))
				r.oGX = int64(h.GoalX)
				r.oGZ = int64(h.GoalZ)
			}
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].handle < rows[j].handle })
	fmt.Fprintf(scriptProbeOut, "S %d %d\n", tick, len(rows))
	for _, r := range rows {
		dying := 0
		if r.dying {
			dying = 1
		}
		fmt.Fprintf(scriptProbeOut,
			"U %d %d %d %d %d %d %d %d %d %08x %d %d %d %d %d %d %d %d %d %d %d %d %d %d %d %d %d %d %d %d\n",
			tick, r.handle, r.serial, r.x, r.y, r.z, r.health, r.owner, dying, r.remaining,
			r.mode, r.speed, r.velX, r.velZ, r.pendSpeed, r.pendHdg,
			r.heading, r.pitch,
			r.rActive, r.rCount, r.rWant, r.rStatus, r.rTick, r.rP0x, r.rP0z, r.rP1x, r.rP1z,
			r.oID, r.oGX, r.oGZ)
	}
}
