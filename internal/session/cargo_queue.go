package session

import (
	"sort"
	"sync"
	"sync/atomic"

	"github.com/nanolathe-gg/nanolathe/internal/pool"
)

// Cargo attach/drop arrive on the drain workers and rewrite the occupancy
// tables the mover reads. Applying them inside the callback makes the result
// depend on which worker got there first: a block that attaches two cargos to
// the same carrier in worker order can end with a different occupying unit than
// the same block drained in slot order, and that difference reaches the
// positions, the checksum and the other seat.
//
// During a parallel block the callbacks therefore enqueue, and the block
// applies its queue once, after every VM has drained, sorted by the carrier's
// handle. Same-block scripts no longer observe another unit's attach; retail
// applies it immediately. That is the accepted cost of a deterministic order,
// and it is bounded by the block width.

type cargoKind uint8

const (
	cargoAttach cargoKind = iota + 1
	cargoDrop
	// cargoYard is a port-18 yard open/close. It belongs here for the same
	// reason attach/drop does, and for one more: its admission test reads every
	// cell of the building's own yard in both ground layers, so two factories
	// that open or close a yard in the same tick decide each other's verdict,
	// and the accepted write restamps the occupancy grid every mover collides
	// against. Applied inside the callback, that verdict and that grid depend on
	// which worker arrived first; applied here, in carrier order, they do not.
	cargoYard
)

// cargoOp is one deferred attach or drop. handle is the carrier, which is the
// sort key: within one carrier the queue keeps arrival order, and a carrier's
// operations can only come from the worker that drained it.
type cargoOp struct {
	handle pool.Handle
	kind   cargoKind
	cargo  uint16
	piece  int32
	mode   int32
}

// cargoQueueEnabled gates the queue. It is written once per block by the sim
// goroutine and read by the workers mid-block.
type cargoQueue struct {
	on    atomic.Bool
	mu    sync.Mutex
	items []cargoOp
}

// beginCargoQueue turns the queue on for one parallel block and returns the
// previous state so a nested or serial caller can restore it.
func (s *Session) beginCargoQueue() bool {
	if s == nil {
		return false
	}
	prev := s.cargo.on.Swap(true)
	s.cargo.mu.Lock()
	s.cargo.items = s.cargo.items[:0]
	s.cargo.mu.Unlock()
	return prev
}

func (s *Session) endCargoQueue(prev bool) {
	if s == nil {
		return
	}
	s.cargo.on.Store(prev)
}

// queueCargo defers one operation when a block is collecting. It reports
// whether the caller should stop and let the block apply it later.
func (s *Session) queueCargo(op cargoOp) bool {
	if s == nil || !s.cargo.on.Load() {
		return false
	}
	s.cargo.mu.Lock()
	s.cargo.items = append(s.cargo.items, op)
	s.cargo.mu.Unlock()
	return true
}

// sortCargoOps orders one block's operations by carrier, keeping each carrier's
// own attach/drop sequence intact.
func sortCargoOps(items []cargoOp) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].handle < items[j].handle })
}

// flushCargoQueue applies this block's operations in carrier-slot order. A
// stable sort keeps each carrier's own attach/drop sequence intact, so a
// carrier that drops then attaches within one block still lands in that order.
func (s *Session) flushCargoQueue() {
	if s == nil || s.Movement == nil || s.Units == nil {
		return
	}
	s.cargo.mu.Lock()
	items := s.cargo.items
	s.cargo.items = nil
	s.cargo.mu.Unlock()
	if len(items) == 0 {
		return
	}
	sortCargoOps(items)
	s.scriptMovMu.Lock()
	defer s.scriptMovMu.Unlock()
	var tick uint32
	if s.Clock != nil {
		tick = s.Clock.GlobalTick
	}
	for _, op := range items {
		switch op.kind {
		case cargoAttach:
			// A piece standing in this hull's drop box is delivered freight. The
			// script asks for it by handle, but the rectangle wins: taking it
			// back is the load/drop loop, at one script opcode per tick.
			if s.routeDropOwnsCargo(op.handle, pool.Handle(op.cargo)) {
				continue
			}
			s.Movement.ScriptAttachCargo(s.Units, op.handle, pool.Handle(op.cargo), int(op.piece), int(op.mode))
		case cargoDrop:
			s.Movement.ScriptDropCargo(s.Units, op.handle, pool.Handle(op.cargo))
		case cargoYard:
			// Read the unit here, not in the callback: a factory that this block
			// also freed must not be restamped.
			if building := s.Units.Unit(op.handle); building != nil && s.Build != nil {
				s.Build.YardOpenTransactionAt(building, op.mode&1 != 0, tick)
			}
		}
	}
}
