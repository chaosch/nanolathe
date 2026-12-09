package session

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nanolathe-gg/nanolathe/internal/cob"
)

// scriptDrainWorkers resolves the worker count of the COB drain phase. One is
// retail's per-unit order; anything higher drains the tick's scripts ahead of
// the unit sweep on that many workers. Nanolathe's own builds default to the
// machine's width because the script work is per-unit and VM-local.
var scriptDrainWorkersOnce sync.Once
var scriptDrainWorkersCached int

func scriptDrainWorkers() int {
	scriptDrainWorkersOnce.Do(func() {
		switch strings.TrimSpace(os.Getenv("NANOLATHE_COB_PARALLEL")) {
		case "0", "off", "false":
			scriptDrainWorkersCached = 1
			return
		}
		n := runtime.GOMAXPROCS(0)
		if n < 1 {
			n = 1
		}
		if n > 8 {
			n = 8
		}
		scriptDrainWorkersCached = n
		if n > 1 {
			fmt.Fprintf(os.Stderr, "nanolathe: sim: cob drain workers=%d\n", n)
		}
	})
	return scriptDrainWorkersCached
}

// scriptDrainBlock resolves the slot-block width of the parallel sweep. Inside
// one block the weapon steps run before their drains; the block only bounds how
// many units may see another unit's weapon step before their own drain. The
// default is the widest window the join cost still pays for: one block's
// meeting latency is roughly flat (about 200us at eight workers), so twice the
// block buys half the joins. NANOLATHE_COB_BLOCK overrides it.
var scriptDrainBlockOnce sync.Once
var scriptDrainBlockCached int

func scriptDrainBlock() int {
	scriptDrainBlockOnce.Do(func() {
		scriptDrainBlockCached = 256
		if raw := strings.TrimSpace(os.Getenv("NANOLATHE_COB_BLOCK")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 4096 {
				scriptDrainBlockCached = n
			}
		}
	})
	return scriptDrainBlockCached
}

// drainPool keeps the drain workers parked between slot blocks. The block's
// VM slice travels to the workers through the start channel and their
// completions come back through finish, so every block is a plain
// send/receive rendezvous: the workers are born once per battle instead of
// once per block (48 blocks a tick), which is what made the phase look
// serial no matter how the work was split.
type drainPool struct {
	start   chan []*cob.VM
	finish  chan int64 // worker busy nanoseconds, one per block
	next    int64
	grain   int
	workers int
	series  drainSample
	// handoff guards the block a caller is handing over: it covers the liveness
	// check, the last-use stamp and the send/collect pair, so a worker can only
	// retire between blocks. live counts the workers still parked or running;
	// the sweep recreates the set when it has shrunk.
	handoff sync.Mutex
	live    int
	last    int64 // unix nanoseconds of the last block this pool drained
}

// scriptDrainIdle is how long a pool may go unused before its workers retire.
// Blocks arrive every tick of a running battle, so a pool that has been idle
// this long belongs to a session the sweep no longer drives: a finished battle
// or a test that moved on. Retiring keeps a process that opens many sessions
// from accumulating eight goroutines per session.
const scriptDrainIdle = 20 * time.Second

type drainSample struct {
	calls int64
	vms   int64
	wall  int64
	busy  int64
	max   int64
}

// drainPoolFor returns this session's worker set for one block, starting a
// fresh one when the width or the grain changed, when the previous set is
// short of workers, or when retired workers left it closed. Only the sim
// goroutine calls it, so the session field itself needs no lock.
func (s *Session) drainPoolFor(workers int) *drainPool {
	grain := scriptDrainGrain()
	p := s.drainPool
	if p == nil || p.workers != workers || p.grain != grain {
		return s.startDrainPool(workers, grain)
	}
	return p
}

// startDrainPool builds a set of workers and replaces the session's previous
// one. The previous set is left alone rather than closed here: its workers are
// parked in their own handoff and retire on their own idle tick, so a caller
// that has already handed a block over never loses it.
func (s *Session) startDrainPool(workers, grain int) *drainPool {
	p := &drainPool{
		start:   make(chan []*cob.VM),
		finish:  make(chan int64, workers),
		grain:   grain,
		workers: workers,
		live:    workers,
		last:    time.Now().UnixNano(),
	}
	for i := 0; i < workers; i++ {
		go p.worker()
	}
	s.drainPool = p
	return p
}

// worker claims grains of the slice it was handed until the slice is spent.
func (p *drainPool) worker() {
	stats := scriptDrainStatsOn()
	idle := time.NewTicker(scriptDrainIdle)
	defer idle.Stop()
	for {
		select {
		case vms := <-p.start:
			var busy int64
			for {
				lo := int(atomic.AddInt64(&p.next, int64(p.grain))) - p.grain
				if lo >= len(vms) {
					break
				}
				hi := lo + p.grain
				if hi > len(vms) {
					hi = len(vms)
				}
				for _, vm := range vms[lo:hi] {
					if stats {
						t0 := time.Now()
						vm.Drain(1)
						busy += int64(time.Since(t0))
						continue
					}
					vm.Drain(1)
				}
			}
			p.finish <- busy
		case <-idle.C:
			// Retire only between blocks: the caller holds the handoff for the
			// whole of one, and stamps the last use it makes.
			p.handoff.Lock()
			retire := time.Since(time.Unix(0, p.last)) >= scriptDrainIdle
			if retire {
				p.live--
			}
			p.handoff.Unlock()
			if retire {
				return
			}
		}
	}
}

// drainScriptsParallel drains one block's VMs on the session's pool. Every
// worker is released and joined once per block, so the call returns only when
// the whole block has drained and the slot sweep keeps its per-block order:
// weapon steps, then their drains, then the acts that read them.
func (s *Session) drainScriptsParallel(vms []*cob.VM, workers int) {
	if s == nil || workers <= 1 || len(vms) == 0 {
		return
	}
	p := s.drainPoolFor(workers)
	// The whole block is one handoff: a worker that sees a fresh last use can
	// never retire between the liveness check and its own receive, which is
	// what keeps a short set from stalling the send.
	p.handoff.Lock()
	if p.live < p.workers {
		p.handoff.Unlock()
		p = s.startDrainPool(workers, p.grain)
		p.handoff.Lock()
	}
	p.last = time.Now().UnixNano()
	atomic.StoreInt64(&p.next, 0)
	stats := scriptDrainStatsOn()
	start := time.Now()
	for i := 0; i < p.workers; i++ {
		p.start <- vms
	}
	var busyNS, maxBusyNS int64
	for i := 0; i < p.workers; i++ {
		busy := <-p.finish
		busyNS += busy
		if busy > maxBusyNS {
			maxBusyNS = busy
		}
	}
	p.handoff.Unlock()
	if stats {
		p.report(len(vms), int64(time.Since(start)), busyNS, maxBusyNS)
	}
}

// scriptDrainGrain resolves how many VMs one worker claims at a time. A grain
// of one balances the drain down to the single heaviest script; wider grains
// trade balance for fewer counter rounds. NANOLATHE_COB_GRAIN overrides it.
var scriptDrainGrainOnce sync.Once
var scriptDrainGrainCached int

func scriptDrainGrain() int {
	scriptDrainGrainOnce.Do(func() {
		// One VM per claim: a block's drain is bounded by the heaviest
		// worker's pile, so a coarse grain lets one worker's four VMs decide
		// the whole block's wall time.
		scriptDrainGrainCached = 1
		if raw := strings.TrimSpace(os.Getenv("NANOLATHE_COB_GRAIN")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 1024 {
				scriptDrainGrainCached = n
			}
		}
	})
	return scriptDrainGrainCached
}

// scriptDrainStatsOn reports whether the drain census is enabled. It costs two
// clock reads per VM, so it stays behind NANOLATHE_SIM_STATS=1.
var scriptDrainStatsOnce sync.Once
var scriptDrainStatsEnabled bool

func scriptDrainStatsOn() bool {
	scriptDrainStatsOnce.Do(func() {
		scriptDrainStatsEnabled = strings.TrimSpace(os.Getenv("NANOLATHE_SIM_STATS")) == "1"
	})
	return scriptDrainStatsEnabled
}

// report prints the drain census every 256 blocks: wall is the block's elapsed
// time, busy the summed worker time, max the slowest worker. util =
// busy/(wall*workers) separates "no work" from "serialised work"; tail =
// max/wall shows a straggler.
func (p *drainPool) report(n int, wallNS, busyNS, maxBusyNS int64) {
	p.series.wall += wallNS
	p.series.busy += busyNS
	p.series.max += maxBusyNS
	p.series.vms += int64(n)
	p.series.calls++
	if p.series.calls < 256 {
		return
	}
	calls := float64(p.series.calls)
	wall := float64(p.series.wall) / calls / 1000
	busy := float64(p.series.busy) / calls / 1000
	max := float64(p.series.max) / calls / 1000
	vms := float64(p.series.vms) / calls
	fmt.Fprintf(os.Stderr, "nanolathe: sim: drain wall=%.0fus busy_sum=%.0fus max=%.0fus util=%.2f tail=%.2f vms=%.0f workers=%d\n",
		wall, busy, max, busy/(wall*float64(p.workers)), max/wall, vms, p.workers)
	p.series = drainSample{}
}
