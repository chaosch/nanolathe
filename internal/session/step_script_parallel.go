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
	"github.com/nanolathe-gg/nanolathe/internal/platform/crashreport"
)

// scriptDrainSetting resolves the worker count of the COB drain phase and
// whether the operator named it explicitly. One is retail's per-unit order;
// anything higher drains the tick's scripts ahead of the unit sweep on that
// many workers. One is also the default: a wide drain desynced online and closed
// the window offline, while the same battle at one worker ran to the end, so the
// wide sweep is opt-in through NANOLATHE_COB_PARALLEL. An online battle never
// takes it: see stepBattlePhase2Units.
var scriptDrainSettingOnce sync.Once
var scriptDrainWorkersCached int
var scriptDrainExplicitCached bool

// scriptDeterministicOnPlayback reports whether a playback pins the script
// drain to the reproducing mode. It always does. NANOLATHE_SCRIPT_DETERMINISTIC
// exists for one diagnosis: a recording made by a host that ran without the pin
// cannot be checked against a playback that runs with it, so this lets the
// playback take the recording host's shape and settle whether that shape is
// what the recording actually hashed.
func scriptDeterministicOnPlayback() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("NANOLATHE_SCRIPT_DETERMINISTIC"))) {
	case "0", "false", "off", "no":
		fmt.Fprintf(os.Stderr, "nanolathe: sim: playback script drain is NOT deterministic (NANOLATHE_SCRIPT_DETERMINISTIC)\n")
		return false
	}
	return true
}

func scriptDrainSetting() (workers int, explicit bool) {
	scriptDrainSettingOnce.Do(func() {
		raw := strings.TrimSpace(os.Getenv("NANOLATHE_COB_PARALLEL"))
		limit := drainWidthLimit()
		scriptDrainWorkersCached, scriptDrainExplicitCached = parseDrainSetting(raw, limit)
		if scriptDrainWorkersCached <= 1 {
			if !scriptDrainExplicitCached {
				fmt.Fprintf(os.Stderr, "nanolathe: sim: cob drain workers=1 (this machine admits one worker)\n")
			}
			return
		}
		if n, err := strconv.Atoi(raw); err == nil && n > limit {
			fmt.Fprintf(os.Stderr, "nanolathe: sim: cob drain workers=%d capped to %d (GOMAXPROCS)\n", n, limit)
			return
		}
		if scriptDrainExplicitCached {
			fmt.Fprintf(os.Stderr, "nanolathe: sim: cob drain workers=%d (explicit)\n", scriptDrainWorkersCached)
			return
		}
		fmt.Fprintf(os.Stderr, "nanolathe: sim: cob drain workers=%d\n", scriptDrainWorkersCached)
	})
	return scriptDrainWorkersCached, scriptDrainExplicitCached
}

// parseDrainSetting resolves the raw NANOLATHE_COB_PARALLEL value against the
// machine's width. "0"/"off"/"false" pin retail's one worker; "auto" takes the
// machine's width; a positive count pins that many, capped only by what the
// machine can run. An explicit count overrides the online default, so an online
// battle can still be forced parallel for a comparison.
//
// Unset takes the machine's width. A wide drain used to desync because its
// blocks read each other's live positions; the drain now freezes the tick
// picture whenever more than one worker is admitted, and the derived per-unit
// stream keeps every VM's draws independent of the schedule, so the wide
// default is the one that reproduces. "0" still pins retail's single worker,
// which keeps retail's per-unit interleaving for a comparison.
func parseDrainSetting(raw string, limit int) (workers int, explicit bool) {
	if limit < 1 {
		limit = 1
	}
	switch strings.TrimSpace(raw) {
	case "0", "off", "false":
		return 1, true
	case "auto":
		return limit, true
	}
	if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && n >= 1 {
		if n > limit {
			n = limit
		}
		return n, true
	}
	return limit, false
}

// drainWidthLimit is the widest drain the machine can actually run in
// parallel, never below one.
func drainWidthLimit() int {
	n := runtime.GOMAXPROCS(0)
	if n < 1 {
		n = 1
	}
	return n
}

// scriptDrainWorkers keeps the single-value accessor for callers that only
// need the resolved count.
func scriptDrainWorkers() int {
	n, _ := scriptDrainSetting()
	return n
}

// drainWorkersFor resolves the drain width of one session.
//
// Determinism is decided by the stream, not by the worker count. With the
// derived per-unit stream every VM draws from its own sequence, so the width
// cannot change the result and a lockstep battle or a playback may run as wide
// as the machine. With the retail shared stream the draw sequence follows
// execution order, so any run that must reproduce another run has to stay on
// retail's single worker.
//
// An explicit NANOLATHE_COB_PARALLEL always wins: it is the operator's escape
// hatch for a run they are willing to see diverge.
func drainWorkersFor(setting int, explicit, deterministic bool) int {
	if explicit || !deterministic {
		return setting
	}
	// The derived per-unit stream keeps the draws independent of the schedule,
	// so the width cannot change the result.
	if scriptStreamPerVM() {
		return setting
	}
	// Retail's shared stream hands out values in consumption order: any run
	// that must reproduce another run stays on retail's single worker.
	return 1
}

// drainWidthReportOnce keeps the width census to one line per process. The
// width is fixed for a run, and a line per tick would bury the log a replay
// verification is read from.
var drainWidthReportOnce sync.Once

// reportDrainWidth prints the width the drain really used, beside the width
// the environment asked for. Six verifications of one replay are otherwise
// indistinguishable in the log: the per-setting line is silent at one worker
// and says nothing about the width a playback actually chose.
func (s *Session) reportDrainWidth(workers, requested int, explicit, deterministic bool) {
	drainWidthReportOnce.Do(func() {
		stream := "shared"
		if scriptStreamPerVM() {
			stream = "per-vm"
		}
		live := 0
		if s != nil && s.Units != nil {
			live = len(s.Units.IterSliced())
		}
		fmt.Fprintf(os.Stderr, "nanolathe: sim: drain width=%d requested=%d explicit=%t deterministic=%t stream=%s live=%d\n",
			workers, requested, explicit, deterministic, stream, live)
	})
}

// onlineDrainMayRunParallel gates the lockstep drain width. It is on by
// default: a deterministic block freezes the picture that ports 9/10/11 read
// and queues cargo attach/drop to the block end, so the drain no longer depends
// on which worker claimed which unit, and a lockstep match can run on every
// admitted worker. NANOLATHE_COB_ONLINE_PARALLEL=0 falls back to one worker.
//
// A playback never reaches this gate: it is deterministic by construction once
// the stream is derived, and a wrong width there costs a replay, not a match.
var onlineParallelOnce sync.Once
var onlineParallelAllowed = true

func onlineDrainMayRunParallel() bool {
	onlineParallelOnce.Do(func() {
		switch strings.ToLower(strings.TrimSpace(os.Getenv("NANOLATHE_COB_ONLINE_PARALLEL"))) {
		case "0", "false", "off", "no":
			onlineParallelAllowed = false
		}
	})
	return onlineParallelAllowed
}

// scriptStreamPerVM reports whether a drain draws from a stream derived per
// unit and tick instead of from the session's shared Park-Miller stream.
//
// The shared stream is retail-faithful and order-dependent: two workers that
// reach their draws in a different order hand out different values, which is
// exactly how two peers of one battle diverged at tick 35730. A derived stream
// costs retail's exact draw sequence but buys order independence, so an online
// battle, a replay and a single-player run all reproduce at any worker count.
//
// NANOLATHE_COB_STREAM=shared restores the retail stream for parity work; it
// must then run with one drain worker.
var scriptStreamOnce sync.Once
var scriptStreamDerived bool

func scriptStreamPerVM() bool {
	scriptStreamOnce.Do(func() {
		switch strings.ToLower(strings.TrimSpace(os.Getenv("NANOLATHE_COB_STREAM"))) {
		case "shared", "retail", "off", "0":
			scriptStreamDerived = false
		default:
			scriptStreamDerived = true
		}
	})
	return scriptStreamDerived
}

// seedScriptStream installs this tick's stream on one VM. Both the serial and
// the parallel sweep call it before the drain, so the two paths draw the same
// values and a replay of a parallel run matches a serial run.
func (s *Session) seedScriptStream(vm *cob.VM, handle uint32, tick uint32) {
	if vm == nil || !scriptStreamPerVM() {
		return
	}
	seed := uint32(0)
	if s != nil {
		seed = s.RNGSimSeed
	}
	vm.SeedUnitStream(seed, handle, tick)
}

// scriptDrainBlock resolves the slot-block width of the parallel sweep. Inside
// one block the weapon steps run before their drains; the block only bounds how
// many units may see another unit's weapon step before their own drain. The
// default keeps about 32 VMs per worker, so the per-block join latency stays
// amortised at any width: 256 at eight workers, 512 at sixteen, 1024 at
// thirty-two. NANOLATHE_COB_BLOCK overrides it.
var scriptDrainBlockEnvOnce sync.Once
var scriptDrainBlockEnv int

func scriptDrainBlock(workers int) int {
	scriptDrainBlockEnvOnce.Do(func() {
		if raw := strings.TrimSpace(os.Getenv("NANOLATHE_COB_BLOCK")); raw != "" {
			if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= 4096 {
				scriptDrainBlockEnv = n
			}
		}
	})
	if scriptDrainBlockEnv != 0 {
		return scriptDrainBlockEnv
	}
	// Floor the width at the eight-worker default: narrower drain sets keep
	// retail's measured window instead of shrinking it with the machine.
	if workers < 8 {
		workers = 8
	}
	block := workers * 32
	if block > 4096 {
		block = 4096
	}
	return block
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
			p.finish <- p.drainGrains(vms, stats)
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

// drainGrains follows the shared cursor through one handed slice.
//
// A panic here happens on this goroutine, not on the frame body, so the host's
// guard never sees it: Go prints the stack to stderr and the window closes,
// which is the one report a windowed build cannot keep. The work is therefore
// wrapped — the panic is written to the crash report first, then re-raised
// unchanged. A concurrent map access, which no recover can stop, still reaches
// stderr only; every recoverable fault now lands in the file.
func (p *drainPool) drainGrains(vms []*cob.VM, stats bool) (busy int64) {
	defer crashreport.Guard("cob drain worker")
	for {
		lo := int(atomic.AddInt64(&p.next, int64(p.grain))) - p.grain
		if lo >= len(vms) {
			return busy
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
}

// drainScriptsParallel drains one block's VMs on the session's pool. Every
// worker is released and joined once per block, so the call returns only when
// the whole block has drained and the slot sweep keeps its per-block order:
// weapon steps, then their drains, then the acts that read them.
func (s *Session) drainScriptsParallel(vms []*cob.VM, workers int, freeze bool) {
	if s == nil || len(vms) == 0 {
		return
	}
	// A block that shares units across workers freezes every other unit's
	// position before it starts, so ports 9/10/11 answer from the tick's
	// starting state instead of from however far a neighbouring unit's script
	// happens to have run. The recording host and its playback then read the
	// same world whatever width each of them chose.
	if freeze {
		s.beginScriptView()
		defer s.endScriptView()
		if s.scriptDeterministic {
			// The probe runs after the block joins and before the picture
			// drops, so two widths of one replay can be compared tick by tick.
			defer s.dumpScriptProbe()
		}
	}
	if workers < 1 {
		workers = 1
	}
	// Cargo attach/drop rewrite the occupancy tables, so the block collects
	// them and applies them in carrier order once every VM has drained. The
	// queue is closed before the flush, so nothing appends while it applies.
	prevQueue := s.beginCargoQueue()
	defer func() {
		s.endCargoQueue(prevQueue)
		s.flushCargoQueue()
	}()
	if workers == 1 {
		// A deterministic block on one worker drains on this thread but keeps
		// the block's drain-then-cargo order, so a one-worker playback reaches
		// the same state as a wide recording of the same tick.
		for _, vm := range vms {
			if vm != nil {
				vm.Drain(1)
			}
		}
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
