package movement

import (
	"strings"

	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// transportHoldPiece is the attach piece one carried unit occupies on a deck
// that holds more than one unit.
//
// Retail never carries two units, so its single `QueryTransport` answer is the
// only point a piece is ever placed at. A hull that hangs several pieces has
// them under the belly as a run of LEAF SIBLING pieces of that point, and every
// one of them composes through the same locator [03 R-RAST-01 §8]. The run is
// read off the model at run time -- no unit name and no authored index is
// written here, so a custom hull distributes by whatever its own 3DO declares.
//
// A leaf is the distinction the model actually offers: a hardpoint is a piece
// of its own, while the hull's arms, body and turrets carry children. CORVALK
// draws that line for us -- its root hangs four arms, each owning its
// thrusters, plus the single leaf `link` its script names, so its run is that
// one point and a wider deck stays on it instead of hanging a piece off a wing.
// Leaves sharing the base piece's stem (`pad1`/`pad2` -> `pad`) are preferred
// when at least two of them carry it. The base piece is first in the run, so
// the piece that always took that point still does and only the pieces after it
// spread; the place is the piece's turn in the order the pieces were taken, the
// cargo list being a head insertion, and a deck wider than the run puts the
// extra pieces on the last hardpoint.
//
// A hold of one piece, a base piece without leaf siblings, or a hold whose
// pieces already name different attach pieces keeps its recorded answer -- the
// last is a carrier that places its pieces itself (a landing pad's guests, or a
// script that lifts each piece to its own point).
func (s *System) transportHoldPiece(carrier, cargo *units.Unit, base int) (int, bool) {
	if s == nil || carrier == nil || cargo == nil || base < 0 {
		return 0, false
	}
	list := carrier.Attachment.Cargo
	if len(list) < 2 {
		return 0, false
	}
	// Every piece must still name the same point: a hold already spread over
	// distinct points is the carrier's own arrangement.
	for _, h := range list {
		held := s.unitFor(h)
		if held == nil || held.Attachment.AttachPiece != base {
			return 0, false
		}
	}
	run, ok := s.transportHoldRun(carrier, base)
	if !ok {
		return 0, false
	}
	// The cargo list is a head insertion, so the tail is the oldest piece and
	// the place is the piece's turn in the order the pieces were taken; a deck
	// wider than the run puts the extra pieces on the last hardpoint.
	slot := len(list) - 1
	for i := len(list) - 1; i >= 0; i-- {
		if list[i] == cargo.Handle {
			slot = len(list) - 1 - i
			break
		}
	}
	if slot >= len(run) {
		slot = len(run) - 1
	}
	return run[slot], true
}

// transportHoldRun is the run of hardpoints the hull declares around `base`,
// with `base` itself first, whether or not a deck is aboard. It answers for the
// shape of the model alone, so a caller that needs the hull's own arrangement
// (the load that lowers every piece into the belly) can ask before the second
// piece arrives.
func (s *System) transportHoldRun(carrier *units.Unit, base int) ([]int, bool) {
	if s == nil || carrier == nil || base < 0 {
		return nil, false
	}
	binding := carrier.COBBinding()
	if binding == nil || binding.Model == nil || base >= len(binding.PieceMap) {
		return nil, false
	}
	modelPiece := binding.PieceMap[base]
	if modelPiece < 0 || modelPiece >= len(binding.Model.Pieces) {
		return nil, false
	}
	basePiece := binding.Model.Pieces[modelPiece]
	parent := basePiece.Parent
	if parent < 0 || parent >= len(binding.Model.Pieces) {
		return nil, false
	}
	// A bare answer (`link`) still names the run its hull hangs: the numbered
	// pieces beside it (`link1`..`link15`) carry that very name with trailing
	// digits, which is how CORMAT declares the grid it lifts pieces onto. The
	// bare point itself is NOT in that run -- the hull's script lifts every
	// piece to `link1`..`link15` and never leaves one on the bare `link`
	// (scripts/cormat.bos, LoadInUnit), and those fifteen points are three
	// columns of five, so a deck of fifteen fills the grid evenly instead of
	// crowding the centre line with the bare point.
	stem := transportHoldStem(basePiece.Name)
	bare := stem == ""
	if bare {
		stem = strings.ToLower(basePiece.Name)
	}
	sameStem := make([]int, 0, 4)
	if !bare {
		sameStem = append(sameStem, base)
	}
	for _, child := range binding.Model.Pieces[parent].Children {
		if child == modelPiece {
			continue
		}
		piece := binding.Model.Pieces[child]
		if len(piece.Children) != 0 {
			// Arms, the body and turrets own children; a hardpoint does not.
			continue
		}
		cobPiece, ok := binding.COBPieceOf(child)
		if !ok {
			continue
		}
		if transportHoldStem(piece.Name) == stem {
			sameStem = append(sameStem, cobPiece)
		}
	}
	// A run has to be named as a run. CORMAT makes the case for the strict
	// reading: its root hangs fifteen leaf `link1`..`link15` hardpoints beside
	// eight leaf `r1`..`r8` points that sit above the fuselage and two cargo
	// doors, and a rule that takes every leaf puts the tenth piece on the roof.
	// A hull whose leaves carry no shared name keeps the one point its
	// `QueryTransport` answer names, and a bare answer with no numbered piece
	// beside it (CORVALK's `link`) keeps its one point too.
	if len(sameStem) < 2 {
		return nil, false
	}
	return sameStem, true
}

// transportHoldStem is a piece name without its trailing digits, lower-cased:
// `Pad03` -> `pad`. A name that carries no digits has no stem, so it never
// claims siblings by name.
func transportHoldStem(name string) string {
	lowered := strings.ToLower(name)
	trimmed := strings.TrimRight(lowered, "0123456789")
	if trimmed == lowered || trimmed == "" {
		return ""
	}
	return trimmed
}
