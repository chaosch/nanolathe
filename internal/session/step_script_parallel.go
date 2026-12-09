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
// many units may see another unit's weapon step before their own drain, so the
// default stays small. NANOLATHE_COB_BLOCK overrides it.
var scriptDrainBlockOnce sync.Once
var scriptDrainBlockCached int

func scriptDrainBlock() int {
	scriptDrainBlockOnce.Do(func() {
		scriptDrainBlockCached = 64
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
}

type drainSample struct {
	calls int64
	vms   int64
	wall  int64
	busy  int64
	max   int64
}

// drainPools maps a session to its pool. The sim goroutine is the only caller
// of the phase-2 drain, so the map only guards against two sessions in one
// process (tests), not against concurrent blocks of one session.
var drainPools = struct {
	sync.Mutex
	m map[*Session]*drainPool
}{m: make(map[*Session]*drainPool)}

func (s *Session) drainPoolFor(workers int) *drainPool {
	drainPools.Lock()
	p := drainPools.m[s]
	if p == nil {
		p = &drainPool{
			start:   make(chan []*cob.VM),
			finish:  make(chan int64, workers),
			grain:   scriptDrainGrain(),
			workers: workers,
		}
		for i := 0; i < workers; i++ {
			go p.worker()
		}
		drainPools.m[s] = p
	}
	drainPools.Unlock()
	return p
}

// worker claims grains of the slice it was handed until the slice is spent.
func (p *drainPool) worker() {
	stats := scriptDrainStatsOn()
	for vms := range p.start {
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
