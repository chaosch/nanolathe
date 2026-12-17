package session

import (
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// scriptViewUnit is one unit's position frozen at the start of a script drain,
// with the definition height port 11 reports beside it.
type scriptViewUnit struct {
	x, y, z   numeric.Fixed
	height    int32
	owner     uint8
	remaining float32
}

// scriptView is the tick-start picture ports 9/10/11 answer from.
//
// Those three ports read ANOTHER unit's position at the moment a script asks.
// Under a parallel drain "the moment" is however far that other unit's own
// script has already run, so the answer depends on which worker claimed which
// unit: a recording host on twenty workers and its playback on one disagree,
// and two recordings of one seed disagree with each other. Freezing the picture
// at the tick boundary takes the schedule out of the answer, which is what lets
// a block drain on any width and still reproduce that width.
//
// Only a deterministic drain needs it. A plain single-player run keeps retail's
// live reads and its own per-unit interleaving, untouched.
type scriptView struct {
	units map[pool.Handle]scriptViewUnit
}

// beginScriptView freezes every active unit's position for the drain this tick
// is about to run.
//
// Ports 72, 73, 74 and 75 (the adopted community table) read another unit's
// owner and build progress through the same picture: a builder's progress in
// this block would otherwise decide what the neighbour reads, which is the same
// schedule dependency the position ports have.
//
// Only units that drain are frozen. A unit that is alive but inactive runs no
// script this tick, so nothing can move it between the freeze and the read, and
// the port's live answer is already the frozen one.
func (s *Session) beginScriptView() {
	if s == nil || s.Units == nil {
		return
	}
	buf := s.scriptViewBuf
	if buf == nil {
		buf = make(map[pool.Handle]scriptViewUnit, 256)
	} else {
		clear(buf)
	}
	// Every live unit, not just the active ones. A unit activated inside this
	// block was not in a VisitActiveSlots picture, so a read of it fell back to
	// the live value and the answer depended on which worker activated it
	// first. That fallback is what made the same width diverge from run to run.
	for _, u := range s.Units.IterSliced() {
		if u == nil || !u.Alive {
			continue
		}
		var height int32
		if u.Def != nil {
			height = u.Def.ModelTopFixed
		}
		buf[u.Handle] = scriptViewUnit{
			x: u.X, y: u.Y, z: u.Z,
			height:    height,
			owner:     u.Owner,
			remaining: u.Remaining,
		}
	}
	s.scriptViewBuf = buf
	s.scriptView.Store(&scriptView{units: buf})
}

// endScriptView drops the picture. Every drain has joined by the time this
// runs, so the buffer is free for the next tick to refill.
func (s *Session) endScriptView() {
	if s == nil {
		return
	}
	s.scriptView.Store(nil)
}

// scriptViewLookup answers ports 9/10/11 from the frozen picture, and reports
// false when the port has no frozen answer and should take its live path.
func (s *Session) scriptViewLookup(handle pool.Handle) (scriptViewUnit, bool) {
	view := s.scriptView.Load()
	if view == nil {
		return scriptViewUnit{}, false
	}
	frozen, ok := view.units[handle]
	return frozen, ok
}