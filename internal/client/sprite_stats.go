package client

// Sprite census: counts the distinct looks a battle presents to the model
// recorder before any sprite bake exists. A look is the tuple a sprite table
// would be keyed on — model, orientation, piece pose and owner colour — so the
// readout answers how many sprites a frame actually asks for, which is what
// sizes the bake pages. NANOLATHE_SPRITE_STATS=1 turns it on; it never changes
// what is recorded or drawn.

import (
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/nanolathe-gg/nanolathe/internal/frame"
)

// spriteCensusEvery is how many composed frames separate two readouts.
const spriteCensusEvery = 300

// spriteLookKey is the identity a sprite table would key a unit look on.
type spriteLookKey struct {
	model                string
	heading, pitch, bank uint16
	pose                 uint64
	color                uint8
}

// spriteCensus is the recorder-side counter behind the readout.
type spriteCensus struct {
	checked   bool
	on        bool
	frames    int
	units     int
	looks     map[spriteLookKey]int64
	models    map[string]map[spriteLookKey]struct{}
	poses     map[string]map[uint64]struct{}
	seen      map[uint64]struct{}
	lastFrame uint64
	reported  int
	started   time.Time
}

func (r *spriteCensus) enabled() bool {
	if !r.checked {
		r.checked = true
		r.on = os.Getenv("NANOLATHE_SPRITE_STATS") != ""
	}
	return r.on
}

// spritePoseHash folds a unit's committed piece poses into one word. Angles are
// quantised already (uint16), so the fold is exact for the poses the recorder
// sees; it only has to separate looks, not to be reversible.
func spritePoseHash(v *frame.UnitView) uint64 {
	h := uint64(1469598103934665603)
	for i := range v.Pieces {
		p := &v.Pieces[i]
		h = (h ^ uint64(uint16(p.Index+1))) * 1099511628211
		h = (h ^ uint64(p.RotX)) * 1099511628211
		h = (h ^ uint64(p.RotY)) * 1099511628211
		h = (h ^ uint64(p.RotZ)) * 1099511628211
		h = (h ^ uint64(p.Tx)) * 1099511628211
		h = (h ^ uint64(p.Ty)) * 1099511628211
		h = (h ^ uint64(p.Tz)) * 1099511628211
		if p.Hidden {
			h = (h ^ 0x8000) * 1099511628211
		}
	}
	return h
}

// init allocates the census maps on first use.
func (r *spriteCensus) init() {
	if r.looks == nil {
		r.looks = make(map[spriteLookKey]int64)
		r.models = make(map[string]map[spriteLookKey]struct{})
		r.poses = make(map[string]map[uint64]struct{})
		r.seen = make(map[uint64]struct{})
		r.started = time.Now()
	}
}

// beginFrame rolls the per-frame duplicate set when the composed frame changes.
func (r *spriteCensus) beginFrame(serial uint64) {
	if r.lastFrame == serial {
		return
	}
	r.lastFrame = serial
	clear(r.seen)
	r.frames++
}

// record counts one presented unit; the same instance inside one frame is one
// presented unit, not two.
func (r *spriteCensus) record(v *frame.UnitView) {
	if _, dup := r.seen[v.InstanceID]; dup {
		return
	}
	r.seen[v.InstanceID] = struct{}{}
	r.units++
	key := spriteLookKey{
		model:   v.Model,
		heading: v.Heading,
		pitch:   v.Pitch,
		bank:    v.Bank,
		pose:    spritePoseHash(v),
		color:   v.OwnerColor,
	}
	r.looks[key]++
	perModel := r.models[key.model]
	if perModel == nil {
		perModel = make(map[spriteLookKey]struct{})
		r.models[key.model] = perModel
	}
	perModel[key] = struct{}{}
	perPose := r.poses[key.model]
	if perPose == nil {
		perPose = make(map[uint64]struct{})
		r.poses[key.model] = perPose
	}
	perPose[key.pose] = struct{}{}
}

// beginSpriteCensusFrame rolls the per-frame duplicate set before the modern
// recorder collects its unit jobs. The classic path calls it through
// noteSpriteLook, which reads the same serial.
func (c *Client) beginSpriteCensusFrame() {
	if c == nil || !c.spriteCensus.enabled() || c.strategicView() {
		return
	}
	c.spriteCensus.init()
	c.spriteCensus.beginFrame(c.modelFrameSerial)
}

// noteSpriteLook counts one presented unit. It runs once per unit per composed
// frame, on the recording goroutine, and does nothing while the census is off
// or the strategic view has replaced the models with markers.
func (c *Client) noteSpriteLook(v *frame.UnitView) {
	if c == nil || v == nil || !c.spriteCensus.enabled() || c.strategicView() {
		return
	}
	r := &c.spriteCensus
	r.init()
	r.beginFrame(c.modelFrameSerial)
	r.record(v)
	if r.frames%spriteCensusEvery == 0 && r.reported != r.frames {
		r.reported = r.frames
		r.report()
	}
}

// report prints one line: frames, units, distinct looks, the per-model top
// list, and the page-room estimate at 64×64 RGBA per look.
func (r *spriteCensus) report() {
	type modelCount struct {
		name  string
		looks int
		poses int
	}
	tops := make([]modelCount, 0, len(r.models))
	for name, set := range r.models {
		tops = append(tops, modelCount{name: name, looks: len(set), poses: len(r.poses[name])})
	}
	sort.Slice(tops, func(i, j int) bool {
		if tops[i].looks != tops[j].looks {
			return tops[i].looks > tops[j].looks
		}
		return tops[i].name < tops[j].name
	})
	shown := tops
	if len(shown) > 8 {
		shown = shown[:8]
	}
	top := ""
	for i, m := range shown {
		if i > 0 {
			top += " "
		}
		top += fmt.Sprintf("%s=%d/%dp", m.name, m.looks, m.poses)
	}
	perUnit := 0.0
	if r.frames > 0 {
		perUnit = float64(r.units) / float64(r.frames)
	}
	// 64×64 RGBA is 16 KiB; the estimate is a lower bound for the models that
	// fit that box and says nothing about the ones that do not.
	const bytes64 = 64 * 64 * 4
	const bytes128 = 128 * 128 * 4
	fmt.Fprintf(os.Stderr,
		"nanolathe: sprite census: frames=%d units=%d looks=%d models=%d looks/unit=%.2f est64=%.1fMiB est128=%.1fMiB elapsed=%.1fs top=[%s] (look/pose)\n",
		r.frames, r.units, len(r.looks), len(r.models), perUnit,
		float64(len(r.looks))*bytes64/(1<<20), float64(len(r.looks))*bytes128/(1<<20),
		time.Since(r.started).Seconds(), top)
}
