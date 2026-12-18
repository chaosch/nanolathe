package session

import (
	"sync"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/pool"
)

// TestSortCargoOpsOrdersByCarrier pins the merge order the parallel block
// applies: carriers ascending, and each carrier keeps the order its own worker
// produced.
func TestSortCargoOpsOrdersByCarrier(t *testing.T) {
	items := []cargoOp{
		{handle: pool.Handle(9), kind: cargoAttach, cargo: 1},
		{handle: pool.Handle(2), kind: cargoDrop, cargo: 2},
		{handle: pool.Handle(9), kind: cargoDrop, cargo: 3},
		{handle: pool.Handle(2), kind: cargoAttach, cargo: 4},
		{handle: pool.Handle(5), kind: cargoAttach, cargo: 5},
	}
	sortCargoOps(items)
	want := []pool.Handle{2, 2, 5, 9, 9}
	for i, w := range want {
		if items[i].handle != w {
			t.Fatalf("position %d: handle %d want %d (full order %v)", i, items[i].handle, w, items)
		}
	}
	// Per-carrier sequence preserved: carrier 2 drops then attaches, carrier 9
	// attaches then drops, exactly as they were queued.
	if items[0].kind != cargoDrop || items[1].kind != cargoAttach {
		t.Fatalf("carrier 2 lost its order: %v", items[:2])
	}
	if items[3].kind != cargoAttach || items[4].kind != cargoDrop {
		t.Fatalf("carrier 9 lost its order: %v", items[3:])
	}
}

// TestCargoQueueDefersOnlyInsideABlock keeps the serial path untouched: outside
// a block a callback applies immediately, so a single-worker run behaves like
// retail.
func TestCargoQueueDefersOnlyInsideABlock(t *testing.T) {
	s := &Session{}
	if s.queueCargo(cargoOp{handle: 1, kind: cargoAttach}) {
		t.Fatal("queueCargo accepted an operation outside a block")
	}
	prev := s.beginCargoQueue()
	if prev {
		t.Fatal("beginCargoQueue reported a queue that was not on")
	}
	if !s.queueCargo(cargoOp{handle: 1, kind: cargoAttach}) {
		t.Fatal("queueCargo refused an operation inside a block")
	}
	s.endCargoQueue(prev)
	if s.queueCargo(cargoOp{handle: 1, kind: cargoDrop}) {
		t.Fatal("queueCargo accepted an operation after the block closed")
	}
}

// TestCargoQueueCollectsFromWorkers runs appends from several goroutines, the
// shape of a real block, and checks every operation survives the merge.
func TestCargoQueueCollectsFromWorkers(t *testing.T) {
	s := &Session{}
	s.beginCargoQueue()
	var wg sync.WaitGroup
	const workers, each = 8, 16
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				s.queueCargo(cargoOp{handle: pool.Handle(w), kind: cargoAttach, cargo: uint16(i)})
			}
		}(w)
	}
	wg.Wait()
	s.cargo.mu.Lock()
	got := len(s.cargo.items)
	s.cargo.mu.Unlock()
	if got != workers*each {
		t.Fatalf("queued %d operations want %d", got, workers*each)
	}
}

// TestYardQueueMergesWithCargoByCarrier pins that one block applies a factory's
// port-18 yard write in the same handle-ordered pass as cargo attach/drop. The
// yard verdict reads the plot and occupancy cell of every other unit and then
// restamps both planes, so applying it from the worker that produced it would
// let the worker that arrived first decide what every mover collides against.
func TestYardQueueMergesWithCargoByCarrier(t *testing.T) {
	items := []cargoOp{
		{handle: pool.Handle(7), kind: cargoYard, mode: 1},
		{handle: pool.Handle(3), kind: cargoAttach, cargo: 1},
		{handle: pool.Handle(7), kind: cargoYard, mode: 0},
		{handle: pool.Handle(3), kind: cargoDrop, cargo: 1},
	}
	sortCargoOps(items)
	want := []pool.Handle{3, 3, 7, 7}
	for i, w := range want {
		if items[i].handle != w {
			t.Fatalf("position %d: handle %d want %d (full order %v)", i, items[i].handle, w, items)
		}
	}
	// A factory that closes what it opened within one block keeps that order.
	if items[2].kind != cargoYard || items[2].mode != 1 || items[3].kind != cargoYard || items[3].mode != 0 {
		t.Fatalf("carrier 7 lost its open-then-close order: %v", items[2:])
	}
}

// TestYardQueueDefersOnlyInsideABlock mirrors the cargo gate: outside a block
// the write commits immediately, so a one-worker run keeps retail's timing.
func TestYardQueueDefersOnlyInsideABlock(t *testing.T) {
	s := &Session{}
	if s.queueCargo(cargoOp{handle: 1, kind: cargoYard, mode: 1}) {
		t.Fatal("queueCargo accepted a yard write outside a block")
	}
	prev := s.beginCargoQueue()
	if !s.queueCargo(cargoOp{handle: 1, kind: cargoYard, mode: 1}) {
		t.Fatal("queueCargo refused a yard write inside a block")
	}
	s.cargo.mu.Lock()
	kind, n := s.cargo.items[0].kind, len(s.cargo.items)
	s.cargo.mu.Unlock()
	if kind != cargoYard || n != 1 {
		t.Fatalf("queued %d operations, first kind %d; want one cargoYard", n, kind)
	}
	s.endCargoQueue(prev)
}
