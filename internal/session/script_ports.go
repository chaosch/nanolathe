package session

import (
	"github.com/nanolathe-gg/nanolathe/internal/cob"
	"github.com/nanolathe-gg/nanolathe/internal/combat"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// ScriptPortRules owns the adopted recorder port table. The session and
// reading unit are operands rather than retained state: rule implementations
// are shared, zero-size values, and a VM handler asks the currently bound seam
// on every read so a command-boundary switch reaches units already created
// (DESIGN_COMMUNITY_PATCH §4.5, §9).
type ScriptPortRules interface {
	ReadScriptPort(session *Session, unit *units.Unit, port cob.Port, args [4]int32) int32
}

// StrictScriptPorts preserves retail's closed twenty-port table: every
// extension identifier reads zero without inspecting session state
// [04 R-COB-03 §1].
type StrictScriptPorts struct{}

func (StrictScriptPorts) ReadScriptPort(*Session, *units.Unit, cob.Port, [4]int32) int32 {
	return 0
}

// CommunityScriptPorts implements only the eight source-established ports
// adopted by DESIGN_COMMUNITY_PATCH §4.5. The recorder's wider extension
// table remains outside this seam until its individual contracts are recorded
// [research/extensions/script-ports.md "Port table", "Unknown"].
type CommunityScriptPorts struct{}

func (CommunityScriptPorts) ReadScriptPort(s *Session, reading *units.Unit, port cob.Port, args [4]int32) int32 {
	if s == nil || reading == nil || !s.Community.ScriptPorts {
		return 0
	}
	switch port {
	case 32:
		return reading.Kills * 100
	case 69:
		return 1
	case 70:
		return scriptHandleCeiling(s)
	case 71:
		return int32(uint16(reading.Handle))
	case 72:
		// A deterministic drain answers from the tick-start picture, so the
		// neighbour's build progress in this block cannot decide this read.
		if frozen, ok := s.scriptViewLookup(pool.Handle(uint16(args[0]))); ok {
			return int32(frozen.owner)
		}
		target := rawScriptPortUnit(s, args[0])
		if target == nil {
			return 0
		}
		return int32(target.Owner)
	case 73:
		id := uint16(args[0])
		if id == 0 {
			id = uint16(reading.Handle)
		}
		if frozen, ok := s.scriptViewLookup(pool.Handle(id)); ok {
			if frozen.remaining == 0 {
				return 0
			}
			return 1 + numeric.TruncateFloat32ToLow32(float32(99)*frozen.remaining)
		}
		target := reading
		if uint16(args[0]) != 0 {
			target = rawScriptPortUnit(s, args[0])
		}
		if target == nil || target.Remaining == 0 {
			return 0
		}
		return 1 + numeric.TruncateFloat32ToLow32(float32(99)*target.Remaining)
	case 74:
		if reading.Owner >= 10 || uint16(args[0]) == 0 {
			return 0
		}
		targetOwner := uint8(0)
		if frozen, ok := s.scriptViewLookup(pool.Handle(uint16(args[0]))); ok {
			targetOwner = frozen.owner
		} else if target := rawScriptPortUnit(s, args[0]); target != nil {
			targetOwner = target.Owner
		}
		if s.ownersAllied(int(reading.Owner), int(targetOwner)) {
			return 1
		}
		return 0
	case 75:
		id := uint16(args[0])
		if id == 0 {
			id = uint16(reading.Handle)
		}
		owner := reading.Owner
		if frozen, ok := s.scriptViewLookup(pool.Handle(id)); ok {
			owner = frozen.owner
		} else {
			target := reading
			if uint16(args[0]) != 0 {
				target = rawScriptPortUnit(s, args[0])
			}
			if target == nil {
				return 0
			}
			owner = target.Owner
		}
		player := s.playerRecord(int(owner))
		if player == nil {
			return 0
		}
		controller := player.ControllerState
		if controller == combat.ControlByteHuman || controller == combat.ControlByteComputer {
			return 1
		}
		return 0
	default:
		return 0
	}
}

// ModernScriptPorts carries the Community table unchanged. Modern has no
// separate script-port policy (DESIGN_COMMUNITY_PATCH §4.5).
type ModernScriptPorts struct{ CommunityScriptPorts }

func rawScriptPortUnit(s *Session, id int32) *units.Unit {
	if s == nil || s.Units == nil {
		return nil
	}
	return s.Units.RawUnitRecord(pool.Handle(uint16(id)))
}

func (s *Session) scriptPortRules() ScriptPortRules {
	if s == nil || s.Rules.ScriptPorts == nil {
		return StrictScriptPorts{}
	}
	return s.Rules.ScriptPorts
}

// scriptHandleCeiling is port 70's answer: the highest handle a script has to
// consider. Retail publishes the whole addressable pool (ten player slices of
// the configured unit limit), and the shipped scripts use it only as the upper
// bound of a per-handle scan inside Detect/StackCheck style scripts. Walking
// every reserved slot costs O(10*limit) reads per scan even when the battle
// holds a few hundred units, and that scan repeats on the script's own sleep
// period for every engineer on the map. Publishing the highest slot ever
// allocated keeps every live handle below the bound while dropping the empty
// tail, so the observable script behaviour is unchanged and the scan shrinks
// with the battle instead of with the configured limit.
func scriptHandleCeiling(s *Session) int32 {
	fallback := sessionUnitLimit(s) * 10
	if s == nil || s.Units == nil {
		return fallback
	}
	if h := s.Units.HighestUsedHandle(); h > 0 {
		return int32(h)
	}
	return fallback
}

var adoptedScriptPorts = [...]cob.Port{32, 69, 70, 71, 72, 73, 74, 75}

func (s *Session) bindScriptPorts(vm *cob.VM, u *units.Unit) {
	if s == nil || vm == nil || u == nil {
		return
	}
	for _, id := range adoptedScriptPorts {
		port := id
		u.RetainCheckpointPortInstallation(vm.BindPortBindingWithPendingCheckpointBinding(port, cob.PortBinding{Read: func(args [4]int32) int32 {
			return s.scriptPortRules().ReadScriptPort(s, u, port, args)
		}}, s.checkpointBindingAuthority()))
	}
}
