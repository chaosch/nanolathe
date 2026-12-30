package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/nanolathe-gg/nanolathe/internal/construction"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/economy"
	"github.com/nanolathe-gg/nanolathe/internal/features"
	"github.com/nanolathe-gg/nanolathe/internal/film"
	"github.com/nanolathe-gg/nanolathe/internal/orders"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/settings"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// The Nanolathe screen's preview scenes: which map, which units and what
// happens in front of the camera behind each card
// (docs/DESIGN_INTERFACE_HUD_INPUT.md §3.17). Like the film fixture these are
// capture compositions, not rules: units are created directly and given
// ordinary orders, and every definition, weapon and movement rule is the
// installed content's. The maps are chosen so units stand out: green, lush,
// crystal or red ground, never metal plating.
//
// A scene is the film fixture's battle (film.Scene) plus an optional stage
// function that composes the rest about the anchor: structures, features,
// kills and fires, and events scheduled on the scene's own tick count.

var nlPresets = map[string]nlPreset{
	"arrival": {
		scene:  film.Scene{Kind: "skirmish", Map: "Greenhaven", Seed: 7, PreTicks: 1},
		camera: still(0, 0, 1.6), loop: 6, shot: 1.45,
	},
	"placement": {
		scene:  film.Scene{Kind: "skirmish", Map: "Greenhaven", Seed: 7, PreTicks: 1},
		camera: still(0, 0, 0.9), loop: 60,
		beforeStep: nlHoldPlacementInput, afterStep: nlRestorePlacementInput,
		install: (*nlPreviewInstance).stagePlacement,
	},
	// placementRadar arms the content's tightest dedicated sensor tower at the
	// middle-right of the play area, where the ring the card switches on fits
	// the picture instead of being pressed into the map's corner.
	"placementRadar": {
		scene:  film.Scene{Kind: "skirmish", Map: "Greenhaven", Seed: 7, PreTicks: 1},
		camera: still(0, 0, 0.9), loop: 60,
		fitRing:    0.74,
		siteFrac:   [2]float64{0.78, 0.55},
		beforeStep: nlHoldPlacementInput, afterStep: nlRestorePlacementInput,
		install: (*nlPreviewInstance).stagePlacement,
		placeUnit: struct {
			name       string
			role       nlUnitRole
			leastRange bool
		}{name: "armrad", role: nlRadar, leastRange: true},
	},
	// armor is a tank battle on open grass, for the Game page and the
	// combat mutators.
	"armor": {
		scene:  film.Scene{Kind: "battle", Map: "Great Divide", Seed: 7, PreTicks: 210, Roster: "armor", PerSide: 40, Air: 8, Columns: 8, Anchor: []int32{1440, 1256}},
		camera: still(0, 10, 1.6),
		loop:   30,
		track:  true,
	},
	// naval is every part of the water at once: a shoreline for the foam,
	// ships and aircraft on and over the surface, submarines, underwater
	// structures and the wrecks of ships sunk at the start below it.
	"naval": {
		scene:  film.Scene{Kind: "battle", Map: "Coast To Coast", Seed: 7, PreTicks: 120, Roster: "naval", Anchor: []int32{2284, 1188}},
		camera: still(0, 0, 1.5),
		loop:   40,
		stage:  nlStageNaval,
	},
	// transport is the route layer's own preview: a load box on the near bank
	// of Canal Crossing's canal, a drop box on the far one, and two hulls
	// working the water between them. The scene stages no battle of its own and
	// carries no anchor: the framing comes from the canal nlStageTransport
	// measures, so the scene never asks the film layer to accept a coordinate
	// guessed from a map's listed size.
	"transport": {
		scene:  film.Scene{Kind: "battle", Map: "Canal Crossing", Seed: 7, PreTicks: 90},
		camera: still(0, 0, 0.9),
		// A crossing is a slow demonstration by nature: load on the west bank,
		// sail, unload piece by piece, come back. The column is fifty pieces and
		// a hull lifts eight, so the loop has to be long enough to show several
		// crossings rather than one and a half.
		loop:  240,
		stage: nlStageTransport,
	},
	// mexoverbuild is the extractor overbuild card's own scene: a small
	// extractor working its patch with constructors beside it, who either
	// raise the larger extractor over it (rule on) or demolish it first (rule
	// off). The loop covers the whole build, so the old extractor is seen
	// working under the nanoframe and leaving when the cover completes.
	"mexoverbuild": {
		scene:  film.Scene{Kind: "battle", Map: "Greenhaven", Seed: 7, PreTicks: 60},
		camera: still(0, 0, 1.5),
		loop:   150,
		topUp:  true,
		stage:  nlStageMexOverbuild,
	},
	// glow is laser towers and lightning holding off waves of attackers
	// while constructors build behind them: beams, bolts, flame and the nano
	// spray, on dark crystal where a halo reads.
	"glow": {
		scene:  film.Scene{Kind: "battle", Map: "Crystal Cracked", Seed: 7, PreTicks: 150, Roster: "glow", Anchor: []int32{3940, 2796}},
		camera: still(90, 5, 1.8),
		loop:   30,
		topUp:  true,
		stage:  func(st *nlStage) { nlStageDefence(st, false) },
	},
	// lighting is the same defence closer in on a forest floor, with trees
	// burning beside it, so light from blasts, fire, beams and the nanolathe
	// pools on the ground and on the units.
	"lighting": {
		scene:  film.Scene{Kind: "battle", Map: "Gasbag Forests", Seed: 7, PreTicks: 150, Roster: "glow", Anchor: []int32{3264, 552}},
		camera: still(85, -15, 2.0),
		loop:   26,
		topUp:  true,
		stage:  func(st *nlStage) { nlStageDefence(st, true) },
	},
	// fireshimmer is a patch of forest burning with nothing else in frame.
	"fireshimmer": {
		scene:  film.Scene{Kind: "battle", Map: "SHERWOOD", Seed: 7, PreTicks: 150, Roster: "armor", Anchor: []int32{2016, 1480}},
		camera: still(0, 4, 1.8),
		loop:   24,
		stage:  nlStageForestFire,
	},
	// hotwrecks is wrecks at every stage of cooling in a quiet frame: a fresh
	// one appears every 40 ticks among the others, glows and shimmers, and
	// cools.
	"hotwrecks": {
		scene:  film.Scene{Kind: "battle", Map: "Crystal Cracked", Seed: 7, PreTicks: 322, Roster: "heavy", Anchor: []int32{4388, 1164}},
		camera: still(0, 3, 2.0),
		loop:   90,
		stage:  nlStageHotWrecks,
	},
	// construct is construction only: constructors raising structures with
	// every site in reach from where they stand, so none walks, framed on the
	// work, for the build mutators. The lead-in includes the stock constructors'
	// opening and aiming before their script-owned readiness write, so the
	// compare appears with work underway [04 R-ORD-01 §5].
	"construct": {
		scene:  film.Scene{Kind: "battle", Map: "Greenhaven", Seed: 7, PreTicks: 120, Roster: "kbots", Anchor: []int32{2230, 4440}},
		camera: still(0, 20, 1.5),
		loop:   40,
		topUp:  true,
		stage:  nlStageWorksite,
	},
	// salvage is constructors reclaiming the wrecks of a fight that has just
	// ended, with the viewer's metal starting empty so the income shows.
	"salvage": {
		scene:  film.Scene{Kind: "battle", Map: "Greenhaven", Seed: 7, PreTicks: 45, Roster: "kbots", Anchor: []int32{2230, 4440}},
		camera: still(0, 20, 1.6),
		loop:   35,
		stage:  nlStageSalvage,
	},
	// blast is a plasma battery out of frame shelling the middle of a block
	// of enemy tanks every three seconds, with each tank's health bar showing
	// what the splash did. The lead-in is sized so the first shell lands 20
	// ticks after the scene appears, and the capture catches the second
	// just after it lands.
	"blast": {
		scene:  film.Scene{Kind: "battle", Map: "Greenhaven", Seed: 7, PreTicks: 187, Roster: "heavy", Anchor: []int32{2308, 4386}},
		camera: still(0, 0, 1.6),
		loop:   36,
		stage:  nlStageBlast,
		shot:   3.8,
	},
	// trails is an armoured march over snow, where footprints and tracks
	// darken the ground behind the columns.
	"trails": {
		scene:  film.Scene{Kind: "battle", Map: "Ice Scream", Seed: 7, PreTicks: 300, Roster: "armor", PerSide: 24, Columns: 6, Gap: 700, Buildings: -1, Anchor: []int32{3744, 552}},
		camera: still(0, 0, 1.6),
		loop:   30,
		track:  true,
	},
	// air is aircraft over open ground, their shadows sliding below them.
	"air": {
		scene:  film.Scene{Kind: "battle", Map: "Greenhaven", Seed: 7, PreTicks: 30, Roster: "air", PerSide: 12, Air: 16, Columns: 4, Gap: 350, Anchor: []int32{832, 4520}},
		camera: still(0, 5, 2.0),
		loop:   20,
	},
	// controls is a march on open ground behind the Controls page. The frame
	// holds the ground the viewer's column crosses in the loop, from where it
	// stands at the end of the lead-in, so the camera never has to follow it.
	"controls": {
		scene:    film.Scene{Kind: "battle", Map: "Luschaven", Seed: 7, PreTicks: 30, Roster: "armor", PerSide: 24, Columns: 6, Gap: 600, Buildings: -1, Anchor: []int32{4504, 5188}},
		camera:   still(250, 0, 1.7),
		loop:     24,
		track:    true,
		trackOwn: true,
	},
	// metal is hovercraft and tanks circling tight loops close up on a
	// hillside that faces the renderer's fixed key light, so their hulls,
	// which lie along the ground, turn their decks into the glint's lobe and
	// the metal finish's brightest step (nlStageMetal).
	"metal": {
		scene:   film.Scene{Kind: "battle", Map: "Great Divide", Seed: 7, PreTicks: 20, Roster: "heavy", Anchor: []int32{1712, 2536}},
		camera:  still(-30, 0, 2.0),
		loop:    40,
		surface: 0.45,
		stage:   nlStageMetal,
	},
	// crater is a heavy battle on red ground: shells throw blast rings and
	// leave scorch marks among the wrecks.
	"crater": {
		scene:  film.Scene{Kind: "battle", Map: "Red Planet", Seed: 7, PreTicks: 380, Roster: "heavy", PerSide: 60, Columns: 8, Gap: 260, Anchor: []int32{1944, 452}},
		camera: still(0, 6, 1.6),
		loop:   30,
		track:  true,
	},
	// march is two long armoured columns closing at a wide view, for the
	// unit-speed mutator and the rule sets. The still frame holds the ground
	// between them where they meet; the lead-in brings the columns to its
	// edges, so at a raised speed they are already closing when the scene
	// appears while at ×1 they are only arriving.
	"march": {
		scene:  film.Scene{Kind: "battle", Map: "Great Divide", Seed: 7, PreTicks: 150, Roster: "armor", PerSide: 40, Columns: 8, Gap: 500, Buildings: -1, Anchor: []int32{1440, 1256}},
		camera: still(0, 0, 0.9),
		loop:   16,
		track:  true,
	},
	// sight is a fogged march for the sight and radar mutators. The frame
	// holds the ground the viewer's column crosses in the loop, from where it
	// stands at the end of the lead-in to where it meets the enemy, so the
	// sight's edge moves with the column while the camera stays still.
	"sight": {
		scene:    film.Scene{Kind: "battle", Map: "Red River", Seed: 7, PreTicks: 60, Roster: "armor", PerSide: 30, Columns: 6, Gap: 600, Buildings: -1, Fog: true, Anchor: []int32{9472, 2216}},
		camera:   still(360, 0, 0.6),
		loop:     25,
		track:    true,
		trackOwn: true,
		// Circular line of sight, whose mask grows to fourteen cells, so the
		// Sight card's edge visibly moves with the factor (see circular).
		circular: true,
	},
	// fogMemory is fogged ground for the Fog memory card: the viewer's scout
	// watches an enemy radar tower, then withdraws past its own sight, so the
	// tower is either kept painted in the explored gray or disappears with the
	// sight (nlStageFogMemory).
	"fogMemory": {
		scene:  film.Scene{Kind: "battle", Map: "Greenhaven", Seed: 7, PreTicks: 30, Roster: "armor", PerSide: 0, Buildings: 0, Fog: true, Anchor: []int32{832, 4520}},
		camera: still(0, 0, 1.4),
		loop:   12,
		stage:  nlStageFogMemory,
	},
	// closeup holds the detail view's own factor, so the Classic executor,
	// which draws only the native and 2x steps, frames it exactly as
	// Enhanced does and the renderer compare lines up (DESIGN_GPU_RENDERER
	// §16.8).
	"closeup": {
		scene:  film.Scene{Kind: "battle", Map: "Greenhaven", Seed: 7, PreTicks: 260, Roster: "armor", PerSide: 40, Air: 6, Columns: 8, Anchor: []int32{832, 4520}},
		camera: still(0, 5, 2.0),
		loop:   30,
		track:  true,
	},
}

// nlStage composes one scene about its anchor: it finds open ground for
// what it places, keeps sites from overlapping, and collects the events the
// preview runs on the scene's tick count.
type nlStage struct {
	s         *session.Session
	cx, cz    int32
	taken     []nlBox
	events    []nlEvent
	roster    *nlRoster
	required  []string
	limits    []string
	placement string
	// fitZoom caps the scene's zoom from its own measurements; zero leaves the
	// preset's camera alone.
	fitZoom float64
	// live is set once staging is done: an event's units walk off, so what
	// it places is checked against the ground alone and reserves nothing.
	live bool
}

type nlBox struct{ x0, z0, x1, z1 int32 }

// nlEvent runs fn at tick at, and every period ticks after it when period is
// positive. Ticks count from the first lead-in tick, which is 1.
type nlEvent struct {
	at, period int
	fn         func(s *session.Session, tick int)
}

func nlFixed(v int32) numeric.Fixed { return numeric.Fixed(int64(v) << 16) }

func (st *nlStage) at(tick int, fn func(s *session.Session, tick int)) {
	st.events = append(st.events, nlEvent{at: tick, fn: fn})
}

func (st *nlStage) every(start, period int, fn func(s *session.Session, tick int)) {
	st.events = append(st.events, nlEvent{at: start, period: period, fn: fn})
}

// run fires the events due at tick.
func nlRunEvents(events []nlEvent, s *session.Session, tick int) {
	for _, e := range events {
		if tick == e.at || e.period > 0 && tick > e.at && (tick-e.at)%e.period == 0 {
			e.fn(s, tick)
		}
	}
}

func (st *nlStage) free(b nlBox) bool {
	for _, t := range st.taken {
		if b.x0 < t.x1 && t.x0 < b.x1 && b.z0 < t.z1 && t.z0 < b.z1 {
			return false
		}
	}
	return true
}

// footBox is the footprint a definition covers centred on (x, z), with a
// margin so neighbours never touch.
func nlFootBox(def *content.UnitDef, x, z, margin int32) nlBox {
	hx, hz := def.FootprintX*8+margin, def.FootprintZ*8+margin
	return nlBox{x - hx, z - hz, x + hx, z + hz}
}

// spot finds open ground for def nearest (x, z): searched in square rings of
// 16-pixel steps out to rings, refused by the unit's own placement rules and
// by anything the stage already placed. It reserves what it returns, and
// reports the height the unit stands at.
func (st *nlStage) spot(def *content.UnitDef, x, z, rings int32) (int32, int32, numeric.Fixed, bool) {
	s := st.s
	for ring := int32(0); ring <= rings; ring++ {
		for dz := -ring; dz <= ring; dz++ {
			for dx := -ring; dx <= ring; dx++ {
				if max(wsAbs(dx), wsAbs(dz)) != ring {
					continue
				}
				px, pz := x+dx*16, z+dz*16
				if px < 64 || pz < 64 || px >= s.World.PlayRight-64 || pz >= s.World.PlayBottom-64 {
					continue
				}
				fx, fz := nlFixed(px), nlFixed(pz)
				if def.BMCode == 0 {
					ax, az := world.PlacementAnchor(fx, fz, def.FootprintX, def.FootprintZ)
					fx, fz = world.PlacementCenter(ax, az, def.FootprintX, def.FootprintZ)
					px, pz = int32(fx.Int()), int32(fz.Int())
				}
				b := nlFootBox(def, px, pz, 4)
				if !st.live && !st.free(b) {
					continue
				}
				y, ok := nlPlacement(s, def, fx, fz)
				if !ok {
					continue
				}
				if !st.live {
					st.taken = append(st.taken, b)
				}
				return px, pz, y, true
			}
		}
	}
	return 0, 0, 0, false
}

// nlPlacement reports whether def may stand at (x, z) and the height it
// stands at: a structure's site height as the placement validator publishes
// it, the ground (or the surface, for a floater) for a mobile unit.
func nlPlacement(s *session.Session, def *content.UnitDef, x, z numeric.Fixed) (numeric.Fixed, bool) {
	y, err := nlPlace(s, def, x, z)
	return y, err == nil
}

// nlPlace is nlPlacement with the validator's refusal, for the diagnostic a
// scene prints when a unit finds no ground.
func nlPlace(s *session.Session, def *content.UnitDef, x, z numeric.Fixed) (numeric.Fixed, error) {
	fx, fz := world.FootprintForUnit(s.Catalog, def)
	extent, err := world.NewFootprintExtent(fx, fz)
	if err != nil {
		return 0, err
	}
	ax, az := world.PlacementAnchor(x, z, fx, fz)
	rect, err := world.NewFootprintRect(world.NewFootprintAnchor(ax, az), extent)
	if err != nil {
		return 0, err
	}
	rules, err := world.PlacementRulesForUnit(s.Catalog, def)
	if err != nil {
		return 0, err
	}
	query := world.PlacementQuery{Rect: rect, Rules: rules, Mobile: def.BMCode != 0}
	if !query.Mobile {
		// A structure takes the building validator's yard walk, and then the
		// mobile walk for anything standing on its open yard cells, as the
		// spawn command checks it.
		if query.Yard, err = world.ParseYardMap(def.YardMap, int(fx), int(fz)); err != nil {
			return 0, err
		}
		res, err := s.World.CheckPlacement(query)
		if err != nil {
			return 0, err
		}
		query.Mobile, query.Yard, query.SkipTerrainAggregates = true, nil, true
		if _, err := s.World.CheckPlacement(query); err != nil {
			return 0, err
		}
		return nlFixed(res.SiteHeight), nil
	}
	if _, err := s.World.CheckPlacement(query); err != nil {
		return 0, err
	}
	y := s.World.HeightAt(x, z)
	if y < s.World.SeaLevelWorld() && def.Floater {
		y = s.World.SeaLevelWorld()
	}
	return y, nil
}

// unit creates name for owner on the open ground nearest (x, z), or nil when
// the content lacks it or no spot within rings accepts it.
func (st *nlStage) unit(name string, owner uint8, x, z, rings int32) *units.Unit {
	s := st.s
	name = st.name(name)
	def, ok := s.Catalog.Unit(name)
	if !ok {
		return nil
	}
	px, pz, y, ok := st.spot(def, x, z, rings)
	if !ok {
		return nil
	}
	h, err := s.Units.Create(def, owner, nlFixed(px), y, nlFixed(pz))
	if err != nil {
		return nil
	}
	u := s.Units.Unit(h)
	if s.Movement != nil {
		s.Movement.EnsureUnit(u)
	}
	s.BindStagedOrderQueue(u)
	return u
}

// hold sets a unit's standing move order to hold position, so being shot
// at from beyond its range never draws it out of the frame.
func nlHold(u *units.Unit) {
	if u != nil {
		u.Flags &^= units.StandingFieldMask << units.StandingMoveShift
	}
}

// nlKill destroys a unit now. A wreck death reads as a light one — the
// prior health sample and the health both at zero — so the unit's own
// Killed script chooses its whole corpse rather than a heap [06 §12.1].
func nlKill(s *session.Session, u *units.Unit, wreck bool) {
	if u == nil || !u.Alive || u.Dying {
		return
	}
	if wreck {
		u.PriorSample, u.CurrentSample = 0, 0
		u.Health = 0
	} else {
		u.Health = -u.MaxHealth
	}
	s.Units.Destroy(u.Handle, units.DeathKilled)
}

// nlKillWith destroys a unit now with an explicit post-hit health and prior
// health sample, the two unit inputs of the death severity [06 §12.1]: the
// unit viewer's field chooses them so its unit's Killed script receives the
// selected severity (unitViewerFieldDeathInputs). The current sample takes
// the same value, so a 30-tick sampling boundary on the death tick, which
// shifts the current sample into the prior one [04 §5.1], leaves the input
// unchanged. Like nlKill it records no damage kind.
func nlKillWith(s *session.Session, u *units.Unit, health int32, prior uint8) {
	if u == nil || !u.Alive || u.Dying {
		return
	}
	u.PriorSample, u.CurrentSample = prior, prior
	u.Health = health
	s.Units.Destroy(u.Handle, units.DeathKilled)
}

// nlPush queues an order record by descriptor name, the way the film
// fixture's filmOrder does for moves.
func nlPush(s *session.Session, u *units.Unit, name string, target pool.Handle, x, y, z numeric.Fixed) {
	q := orders.QueueForUnit(u)
	id := orders.Lookup(name)
	if q == nil || id == 0 {
		return
	}
	q.Push(id, orders.NewNodeForOrder(id, target, x, y, z, s.Clock.GlobalTick, u.Handle, false))
}

// loop gives a unit a patrol round a square of half-side r about (x, z),
// starting at corner k, so it keeps turning in place of arriving.
func nlLoop(s *session.Session, u *units.Unit, x, z, r int32, k int) {
	if u == nil {
		return
	}
	for i := 0; i < 4; i++ {
		c := (i + k) % 4
		dx := [4]int32{-r, r, r, -r}[c]
		dz := [4]int32{-r, -r, r, r}[c]
		filmOrder(s, u, 9, nlFixed(x+dx), nlFixed(z+dz))
	}
}

// nlIgnite sets alight the flammable features whose anchor lies within
// radius of (x, z), at most limit of them, nearest first; a feature already
// burning or burnt is not a candidate.
func nlIgnite(s *session.Session, x, z, radius int32, limit int) int {
	if s.Features == nil {
		return 0
	}
	type cand struct {
		f *features.Instance
		d int64
	}
	var cands []cand
	r2 := int64(radius) * int64(radius)
	for _, f := range s.Features.Instances() {
		if f == nil || f.Def == nil || !f.Def.Flamable || f.Def.Indestructible || f.IsBurning {
			continue
		}
		dx, dz := int64(f.CX)*16+8-int64(x), int64(f.CZ)*16+8-int64(z)
		if d := dx*dx + dz*dz; d <= r2 {
			cands = append(cands, cand{f, d})
		}
	}
	slices.SortStableFunc(cands, func(a, b cand) int {
		switch {
		case a.d < b.d:
			return -1
		case a.d > b.d:
			return 1
		}
		return 0
	})
	lit := 0
	for _, c := range cands {
		if lit >= limit {
			break
		}
		if s.Features.Ignite(c.f.CX, c.f.CZ, 1, 0) {
			lit++
		}
	}
	return lit
}

// nlClear removes every destructible feature whose footprint meets the
// rectangle x0..x1, z0..z1 (world pixels), so nothing staged inside it is
// hidden: a composition choice like the grove planting. A tree's sprite rises
// up the screen from its cell, so a caller reaches further south than
// elsewhere to keep trees below a unit from covering it. Each feature goes
// down its own successor chain — reclaimed, dead or burnt, whichever plays no
// event animation — until its cell is empty [05 "Removal and successor
// replacement"]; deposits and every other indestructible feature stay. It
// reports how many features it removed.
func nlClear(s *session.Session, x0, z0, x1, z1 int32) int {
	if s.Features == nil {
		return 0
	}
	type cell struct{ cx, cz int }
	var cells []cell
	for _, f := range s.Features.Instances() {
		if f == nil || f.Def == nil || f.Def.Indestructible {
			continue
		}
		fx0, fz0 := int32(f.CX)*16, int32(f.CZ)*16
		fx1, fz1 := fx0+max(f.Def.FootprintX, 1)*16, fz0+max(f.Def.FootprintZ, 1)*16
		if fx0 < x1 && x0 < fx1 && fz0 < z1 && z0 < fz1 {
			cells = append(cells, cell{f.CX, f.CZ})
		}
	}
	for _, c := range cells {
		for hop := 0; hop < 6; hop++ {
			f := s.Features.InstanceAt(c.cx, c.cz)
			if f == nil || f.Def == nil || f.Def.Indestructible {
				break
			}
			cause := features.CauseBurnt // a bare stamp of the burnt successor
			switch {
			case f.Def.SeqNameReclamate == "":
				cause = features.CauseReclaim
			case f.Def.SeqNameDie == "":
				cause = features.CauseDead
			}
			s.Features.RemoveFeatureAt(c.cx, c.cz, cause)
		}
	}
	return len(cells)
}

// sentinels keep both sides in the battle: a side with nothing left has
// lost and the battle stops, so a scene that kills or omits a side's units
// keeps one far-off structure for each.
func (st *nlStage) sentinels() {
	st.sentinel()
	s := st.s
	def, ok := s.Catalog.Unit(st.name("armsolar"))
	if !ok {
		return
	}
	// The viewer's own lies across the map from the anchor in x only, so it
	// never shares the enemy's corner.
	tx, tz := s.World.PlayRight-st.cx, st.cz
	if x, z, y, ok := st.spot(def, tx, tz, 40); ok {
		_, _ = s.Units.Create(def, s.LocalOwner, nlFixed(x), y, nlFixed(z))
	}
}

// storage places metal and energy storage out of frame, so a topped-up
// economy holds enough for a plasma cannon's shot or a builder's rate.

// nlTransportPreview is the transport preference the route preview stages
// with: the card's draft, not the saved file, so flipping either switch
// restages the scene instead of leaving the last staged one on screen.
var nlTransportPreview atomic.Value

func nlSetTransportPreview(o settings.TransportOptions) {
	o.Normalize()
	nlTransportPreview.Store(o)
}

func nlTransportOption() settings.TransportOptions {
	if v, ok := nlTransportPreview.Load().(settings.TransportOptions); ok {
		return v
	}
	return settings.DefaultTransportOptions()
}

// nlTransportFingerprint names those two switches in the scene key, so a
// changed preference stages a different scene.
func nlTransportFingerprint(o settings.TransportOptions) string {
	if !o.Routes() {
		return "routes-off"
	}
	if o.Direct() {
		return "routes-fast"
	}
	return "routes-retail"
}

func (st *nlStage) storage() {
	for i, name := range []string{"armmstor", "armestor", "armestor"} {
		st.unit(name, st.s.LocalOwner, st.cx-700-int32(i)*90, st.cz+420, 24)
	}
}

// ------------------------------------------------------------------ naval

// nlStageNaval builds the naval scene at a shoreline — the anchor is deep
// water with land in the frame's corner — where the viewer's underwater
// structures stand about it, submarines and ships of both sides patrol
// across it with aircraft overhead, and a few ships are sunk at the start so
// their wrecks settle on the bottom.
// nlStageTransport stages the route the card is about: a load box on one bank,
// a drop box on the other, and two hulls working the water between them. The
// water is found where the map's own start box sits, which is what the map
// select screen shows for Canal Crossing, and the framing is solved from the
// distance between the two boxes so the panel always holds the whole crossing.
// transportColumn is the freight the transport scene lifts: second-tier land
// units of the staged side, a walker, a tank and a heavy chassis, so the column
// shows more than one silhouette. A data set that renames any of them keeps the
// ones it has; the shipped Core pair stands in when it names none of them.
func (st *nlStage) transportColumn(side string) []string {
	want := []string{"corcan", "correap", "corgol"}
	if strings.EqualFold(side, "ARM") {
		want = []string{"armzeus", "armbull", "armmav"}
	}
	var column []string
	for _, name := range want {
		if _, ok := st.s.Catalog.Unit(st.name(name)); ok {
			column = append(column, name)
		}
	}
	return column
}

// anyFlyingCarrier reports whether one of these catalog keys is a hull that
// flies: the transport scene keeps one on screen even when the staged side has
// none of its own.
func (st *nlStage) anyFlyingCarrier(names []string, cat *content.Catalog) bool {
	if cat == nil {
		return false
	}
	for _, name := range names {
		if def, ok := cat.Unit(name); ok && def != nil && def.CanFly {
			return true
		}
	}
	return false
}

// transportCarriers lists every unit of one side that can carry freight, in key
// order, so a scene stages the same hulls on every run.
func (st *nlStage) transportCarriers(cat *content.Catalog, side string) []string {
	var carriers []string
	for _, name := range cat.SortedUnitKeys() {
		def, ok := cat.Unit(name)
		if !ok || def == nil || !def.CanLoad || def.TransportCapacity <= 0 || def.BMCode == 0 {
			continue
		}
		if side != "" && strings.ToUpper(strings.TrimSpace(def.Side)) != side {
			continue
		}
		carriers = append(carriers, name)
	}
	return carriers
}

func nlStageTransport(st *nlStage) {
	s := st.s
	if s == nil || s.World == nil || st.roster == nil || st.roster.cat == nil {
		return
	}
	w := s.World
	sea := w.SeaLevelWorld()
	water := func(x, z int32) bool { return w.HeightAt(nlFixed(x), nlFixed(z)) < sea }
	const cell = int32(16)
	// Fifty-four pieces sit in the box at once, so the box is wide enough to
	// hold them without piling them on each other: ten columns, seven rows of
	// two cells apiece, plus a row of tanks at the back.
	// The box stands on end: fourteen cells across, twenty-two along the canal, so
	// its long edges are its sides and the lamps of those edges line up two
	// columns of three. The crossing is the same crossing -- the same bank, the
	// same canal, the same water -- with the plate turned a quarter.
	const boxW, boxH = int32(14 * cell), int32(22 * cell)
	rows := func(z int32) [][2]int32 {
		var out [][2]int32
		start := int32(-1)
		for x := int32(0); x <= w.PlayRight; x += cell {
			if x < w.PlayRight && water(x, z) {
				if start < 0 {
					start = x
				}
				continue
			}
			if start >= 0 {
				// Both ends inside the playable area: a band that is water edge to
				// edge is open sea with no far bank to drop on.
				if start > 0 && x < w.PlayRight {
					out = append(out, [2]int32{start, x})
				}
				start = -1
			}
		}
		return out
	}
	// nearest picks the run a point falls in, or the closest run to it, so a
	// start box that straddles a bank still lands on the water beside it.
	nearest := func(runs [][2]int32, x int32) ([2]int32, bool) {
		var best [2]int32
		bestD := int32(1 << 30)
		for _, r := range runs {
			d := int32(0)
			switch {
			case x < r[0]:
				d = r[0] - x
			case x > r[1]:
				d = x - r[1]
			}
			if d < bestD {
				bestD, best = d, r
			}
		}
		return best, bestD < int32(1<<30)
	}
	// The start box on the map select screen sits about 48% across and 33% down,
	// on the canal's north arm. That is where the scene looks first; rows are
	// walked outwards from it so the shot is of the water the player was shown.
	seedX := int32(float64(w.PlayRight) * 0.48)
	seedZ := int32(float64(w.PlayBottom) * 0.33)
	var x0, x1, zc int32
	found := false
	for step := int32(0); step <= 24 && !found; step++ {
		for _, dir := range []int32{1, -1} {
			z := seedZ + dir*step*cell
			if z < 64 || z >= w.PlayBottom-64 {
				continue
			}
			if r, ok := nearest(rows(z), seedX); ok && r[1]-r[0] >= 3*cell {
				x0, x1, zc, found = r[0], r[1], z, true
				break
			}
		}
	}
	if !found {
		// No water near the start box: the widest bounded crossing is the scene.
		for band := int32(1); band <= 15 && !found; band++ {
			z := w.PlayBottom/16*band/cell*cell + 8
			for _, r := range rows(z) {
				if r[1]-r[0] > x1-x0 {
					x0, x1, zc, found = r[0], r[1], z, true
				}
			}
		}
	}
	if !found {
		st.limit("This map has no water for the route preview.")
		return
	}
	// The camera belongs on the water whatever happens below.
	mid := (x0 + x1) / 2
	st.cx, st.cz = mid, zc
	box := func(bx int32) [4]numeric.Fixed {
		return [4]numeric.Fixed{
			nlFixed(bx), nlFixed(zc - boxH/2),
			numeric.Fixed(int64(boxW) << 16), numeric.Fixed(int64(boxH) << 16),
		}
	}
	// A box is only good where all of it stands on the bank.
	held := func(r [4]numeric.Fixed) bool {
		bx, bz := int32(r[0].Floor()), int32(r[1].Floor())
		for i := int32(0); i <= boxW-3*cell; i += 2 * cell {
			for j := int32(0); j <= boxH; j += 2 * cell {
				if water(bx+i, bz+j) {
					return false
				}
			}
		}
		return true
	}
	// The load box is set so its water-side edge stands three cells over the
	// canal: the lamps of that edge sit on the water the hulls come in on, and
	// the rest of the box is still dry ground, which is the part held() checks.
	loadX, dropX := x0+3*cell-boxW, x1+cell
	for i := 0; i < 10 && loadX > cell && !held(box(loadX)); i++ {
		loadX -= 2 * cell
	}
	for i := 0; i < 10 && dropX+boxW < w.PlayRight && !held(box(dropX)); i++ {
		dropX += 2 * cell
	}
	load, drop := box(loadX), box(dropX)
	// Both boxes have to stand on their own bank for the shot to mean anything.
	// Until the route object lands there is nothing to publish them to, so the
	// scene is a still of the crossing and the pair only frames the camera.
	published := loadX > cell && dropX+boxW < w.PlayRight && held(load) && held(drop)
	// The route layer's own switch: turned off, the pieces stand where they are
	// and the hulls are worked by hand, so no route object is published here at
	// all and nothing on screen moves off a box the player did not draw.
	routed := nlTransportOption().Routes()
	// The panel is 64 cells wide at zoom 1 and the hero text covers its left
	// side, so the zoom comes from the width the two boxes actually span.
	if span := float64((dropX+boxW)-loadX) / float64(cell); span > 12 {
		st.fitZoom = clamp(56/span, 0.28, 0.9)
	}
	// placeExact creates one unit by its catalog key, without the roster's
	// faction substitution: the card is about a transport route, and a
	// substituted "compatible" unit is not the transport it describes.
	placeExact := func(name string, x, z, rings int32) *units.Unit {
		def, ok := s.Catalog.Unit(name)
		if !ok || def == nil {
			return nil
		}
		// Preview model textures are prepared only for the units a stage names,
		// so a unit created without this call sits in the session and still
		// draws nothing at all.
		st.requireUnit(name)
		px, pz, y, ok := st.spot(def, x, z, rings)
		if !ok {
			return nil
		}
		h, err := s.Units.Create(def, s.LocalOwner, nlFixed(px), y, nlFixed(pz))
		if err != nil {
			return nil
		}
		u := s.Units.Unit(h)
		if s.Movement != nil {
			s.Movement.EnsureUnit(u)
		}
		s.BindStagedOrderQueue(u)
		return u
	}
	placed, cargo := 0, 0
	var roster []orders.RouteMember
	// Every unit in this content that can carry freight, two of each, and only
	// the side the scene is staged for: a route carries one side's hulls, so an
	// enemy carrier would only fight it for the same water.
	// The scene is staged for one side, taken as the first side this content
	// defines by SIDE ordinal rather than by a unit name: a data set that renames
	// or drops a hull still stages a single side, and every carrier on the water
	// belongs to it.
	wantSide := ""
	if len(s.Catalog.Sides) > 0 && s.Catalog.Sides[0] != nil {
		wantSide = strings.ToUpper(strings.TrimSpace(s.Catalog.Sides[0].Name))
	}
	carriers := st.transportCarriers(st.roster.cat, wantSide)
	if len(carriers) == 0 && wantSide != "" {
		// A data set that files every carrier under another side still gets a
		// demonstration instead of an empty canal.
		carriers = st.transportCarriers(st.roster.cat, "")
	}
	// A side that fields no flying carrier of its own still gets the data set's
	// transport plane: the card demonstrates carrying freight, and a class the
	// staged side happens not to have reads as a mod that has none. Only the
	// missing class is added, and only when nothing of the staged side flies.
	if !st.anyFlyingCarrier(carriers, st.roster.cat) {
		for _, name := range st.transportCarriers(st.roster.cat, "") {
			def, _ := st.roster.cat.Unit(name)
			if def == nil || !def.CanFly {
				continue
			}
			if wantSide != "" && strings.EqualFold(strings.TrimSpace(def.Side), wantSide) {
				continue
			}
			carriers = append(carriers, name)
			break
		}
	}
	// THREE HULLS, AND EVERY AIRCRAFT TYPE THREE TIMES OVER. The crossing is a
	// water crossing: a unit that can beach or hover takes a berth the sheet never
	// gave it, so the only carriers staged here are the ones that stay on the
	// water and the ones that fly. The hulls are taken in content order, one each,
	// up to three.
	var ships, airs []string
	for _, name := range carriers {
		def, _ := s.Catalog.Unit(name)
		if def == nil {
			continue
		}
		switch {
		case def.CanFly:
			airs = append(airs, name)
		case def.MinWaterDepth > 0:
			ships = append(ships, name)
		}
	}
	type planSlot struct {
		name string
		fly  bool
	}
	var plan []planSlot
	// Three hulls of every hull type, like the aircraft: three channels need three
	// ships each, and the sheet hands a class's units out over its three lanes in
	// turn, so a type with three hulls puts one on each channel.
	for _, n := range ships {
		for i := 0; i < 3; i++ {
			plan = append(plan, planSlot{name: n})
		}
	}
	for _, n := range airs {
		for i := 0; i < 3; i++ {
			plan = append(plan, planSlot{name: n, fly: true})
		}
	}
	// Each carrier starts on a mark that suits how it moves, well clear of the
	// load box and of its neighbours: the crossing opens with them taking their
	// own marks, not with the whole group piled on one cell. The hulls stand in
	// the middle of the canal, the aircraft in the air over the water, spread the
	// length of the crossing so the opening frame is not a scrum.
	clear := func(z int32) int32 {
		if z < 64 {
			return 64
		}
		if z > w.PlayBottom-64 {
			return w.PlayBottom - 64
		}
		return z
	}
	si, ai := 0, 0
	nShips, nAirs := len(ships), len(plan)-len(ships)
	for _, p := range plan {
		var u *units.Unit
		if p.fly {
			z := clear(zc + int32(ai-(nAirs-1)/2)*14*cell)
			ai++
			u = st.airOrUnit(p.name, s.LocalOwner, loadX+boxW/2, z, 0)
		} else {
			// Middle of the canal, not the near bank: the run in is the crossing
			// the scene is about.
			z := clear(zc + int32(si-(nShips-1)/2)*12*cell)
			si++
			midX := (x0 + x1) / 2
			for _, dx := range []int32{0, 2 * cell, -2 * cell, 4 * cell, -4 * cell, 8 * cell, -8 * cell} {
				if u = placeExact(p.name, midX+dx, z, 4); u != nil {
					break
				}
			}
		}
		if u == nil {
			continue
		}
		placed++
		if u.AllocationSerial != 0 {
			roster = append(roster, orders.RouteMember{Handle: u.Handle, AllocSeq: u.AllocationSerial})
		}
	}
	if len(carriers) == 0 {
		st.limit("This content has no unit that can carry freight, so the route preview has nothing to run.")
	}
	// Cargo in the load box: second-tier land units of the staged side, three
	// kinds so a walker, a tank and a heavy chassis all ride the same route. A
	// hundred of them stand where the box is when the scene opens, and the rest
	// walk in from the left of the map for as long as it runs.
	column := st.transportColumn(wantSide)
	if len(column) == 0 {
		column = []string{"cormist", "corgol"}
	}
	// Three cells apart: the pieces are two- and three-cell footprints, so a
	// column touches its neighbours and the whole detachment stays a block
	// instead of a scattering. Everything stands inside or just beside the load
	// box -- the owner's rule is that the deployed column sits at the load area,
	// and a set that trails off across the bank reads as cargo nobody can reach.
	const spacing, columnInitial = 3, 100
	// The block is the box plus a margin of ten cells on every side, filled row
	// by row. Positions past the block are refused rather than walked outwards:
	// a piece that cannot stand near the box is simply not deployed.
	const reach = int32(10 * cell)
	gridCols := int32((boxW + 2*reach) / (spacing * cell))
	gridRows := int32((boxH + 2*reach) / (spacing * cell))
	if gridCols < 1 {
		gridCols = 1
	}
	if gridRows < 1 {
		gridRows = 1
	}
	slot := int32(0)
	next := func() (int32, int32, bool) {
		i := slot
		slot++
		if i >= gridCols*gridRows {
			return 0, 0, false
		}
		col, row := i%gridCols, i/gridCols
		bx := loadX - reach + (1+col*spacing)*cell
		bz := zc - boxH/2 - reach + (1+row*spacing)*cell
		if bx < cell || bx > w.PlayRight-cell || bz < cell || bz > w.PlayBottom-cell {
			return 0, 0, false
		}
		return bx, bz, true
	}
	put := func(name string) {
		// Cargo is the infantry the crossing is about. A hovercraft or an
		// amphibious piece is excluded on purpose: it can cross the water by
		// itself, so putting it in the load box shows a ferry carrying things
		// that never needed one, and it also competes for the beach a landing
		// carrier is meant to use.
		if def, ok := s.Catalog.Unit(name); ok && def != nil {
			if def.CanHover || def.Amphibious {
				return
			}
		}
		// A busy cell is not a full box: step to the next slot before giving
		// up on the piece, so trees and the hull's own footprint cost a cell
		// rather than a unit.
		for tries := 0; tries < 6; tries++ {
			bx, bz, ok := next()
			if !ok {
				return
			}
			if placeExact(name, bx, bz, 2) != nil {
				cargo++
				return
			}
		}
	}
	for i := 0; i < columnInitial; i++ {
		put(column[i%len(column)])
	}
	// Reinforcements walk in from the left edge of the map: one piece every
	// second, ordered into the load box, which is exactly the state the loader
	// takes -- a piece on its way in. A hundred and twenty of them over four
	// minutes, so the queue never dries up and the frame never floods.
	const supplyPeriod, supplyTotal = 30, 120
	supplied := 0
	goalX, goalY, goalZ := loadX+boxW/2, numeric.Fixed(0), zc
	st.every(supplyPeriod, supplyPeriod, func(sess *session.Session, tick int) {
		if supplied >= supplyTotal {
			return
		}
		name := column[supplied%len(column)]
		// The playable inset starts 32 map pixels in from the map edge
		// [PlayRight = Wpix-32], and the left one has no field of its own.
		x := 32 + cell
		z := zc + int32(supplied%9-4)*3*cell
		supplied++
		u := st.unit(name, sess.LocalOwner, x, z, 8)
		if u == nil {
			return
		}
		gx := goalX + int32(supplied%5-2)*2*cell
		gz := goalZ + int32(supplied%7-3)*2*cell
		goalY = sess.World.HeightAt(nlFixed(gx), nlFixed(gz))
		id := orders.Lookup("Move_Ground")
		if q := orders.QueueOfUnit(u); q != nil {
			q.Push(id, orders.NewNodeForOrder(id, 0, nlFixed(gx), goalY, nlFixed(gz), sess.Clock.GlobalTick, u.Handle, false))
		}
	})
	// The route object itself. The preview runs the real table and the real
	// dispatcher, so the two boxes on screen are the route the card describes
	// and the hulls work it exactly as they would in a battle -- including the
	// leg branch, which is what the card underneath this preview switches.
	if routed && published && len(roster) > 0 {
		// A scratch battle: drop whatever this stage published last time, so
		// switching cards back and forth does not stack routes on one map.
		var stale []uint32
		s.TransportRoutes().Each(func(r *orders.TransportRoute) bool {
			if r != nil && r.Owner == s.LocalOwner {
				stale = append(stale, r.ID)
			}
			return true
		})
		for _, id := range stale {
			s.TransportRoutes().Remove(id)
		}
		if nlTransportOption().Direct() {
			s.SetTransportLeg(session.TransportLegFast)
		} else {
			s.SetTransportLeg(session.TransportLegRetail)
		}
		id, err := s.TransportRoutes().Create(s.LocalOwner,
			orders.RouteRect{X: load[0], Z: load[1], W: load[2], H: load[3]},
			orders.RouteRect{X: drop[0], Z: drop[1], W: drop[2], H: drop[3]})
		if err == nil {
			// Members join through the session's own command stream, not by
			// writing rows into the table. Assigning straight into the table
			// skipped everything the battle layer does to a hull ordered onto a
			// box -- locking the frame's berths, refusing a carrier that cannot
			// stand on the lamps, clearing the lane a previous route left on it
			// -- so the preview ran a roster no battle would ever produce and
			// its lamps were nobody's. The command reaches the same payload on
			// the next input boundary, so the preview is the battle's own route.
			for _, m := range roster {
				_ = s.EnqueueHumanCommand(session.HumanCommand{
					Kind: session.HumanTransportRoute,
					TransportRoute: session.HumanTransportRouteCommand{
						Op:     session.TransportRouteAssign,
						Route:  id,
						Member: m,
					},
				})
			}
		}
	}
}

func nlStageNaval(st *nlStage) {
	s := st.s
	if st.roster != nil {
		supported := false
		for side := range st.roster.factions {
			for _, role := range []nlUnitRole{nlShip, nlSubmarine, nlAircraft} {
				if st.roster.pick("", side, role, nil) != "" {
					supported = true
				}
			}
		}
		if !supported {
			// The shoreline anchor can be deep water. A dry-only roster needs
			// its own ordinary ground composition and camera anchor (§3.17).
			x, z, _, err := filmBattleCentre(film.Scene{}, s.World)
			if err != nil {
				st.limit("This content has no naval or combat aircraft units, and this map has no ground area for a compatible battle.")
				return
			}
			st.cx, st.cz = x, z
			st.limit("This content has no naval or combat aircraft units; a ground battle is shown.")
			st.compatibleBattle()
			return
		}
	}
	cx, cz := st.cx, st.cz
	own, foe := s.LocalOwner, s.EnemyOwner
	// Underwater structures ring the anchor; each takes the nearest water
	// deep enough for it.
	for _, p := range []struct {
		name   string
		dx, dz int32
	}{
		{"armuwms", -110, -40}, {"armuwes", 20, -90}, {"armuwmex", 130, -20},
		{"armtl", -40, 70}, {"armsonar", 90, 90}, {"armtl", 200, 60},
	} {
		st.unit(p.name, own, cx+p.dx, cz+p.dz, 10)
	}
	// Submarines patrol loops through the structures.
	for i, name := range []string{"armsub", "armsubk", "armsub"} {
		u := st.unit(name, own, cx-60+int32(i)*90, cz+20, 8)
		nlLoop(s, u, cx+int32(i)*40, cz, 150, i)
	}
	for i, name := range []string{"corsub", "corshark", "corsub"} {
		u := st.unit(name, foe, cx+230+int32(i)*40, cz-60+int32(i)*80, 10)
		nlLoop(s, u, cx+160, cz+int32(i)*30-30, 170, i+2)
	}
	// Ships of both sides cross the frame and fight.
	for i, name := range []string{"armroy", "armcrus", "armroy", "armpt"} {
		u := st.unit(name, own, cx-260, cz-140+int32(i)*90, 10)
		nlLoop(s, u, cx+40, cz-20+int32(i%2)*40, 220, i)
	}
	for i, name := range []string{"corroy", "corcrus", "corroy", "corpt"} {
		u := st.unit(name, foe, cx+380, cz-80+int32(i)*80, 10)
		nlLoop(s, u, cx+120, cz+20-int32(i%2)*40, 220, i+2)
	}
	// Aircraft circle over the water.
	for i, preferred := range []string{"armthund", "armfig", "armthund", "corshad", "corveng", "corshad"} {
		name := st.name(preferred)
		side := own
		if i >= 3 {
			side = foe
		}
		x, z := cx-150+int32(i)*90, cz-160+int32(i%2)*280
		// In flight from the first frame, through the airborne creator and the
		// cruise-altitude seam the film fixture uses [04 §10.1].
		u := st.airOrUnit(name, side, x, z, 10)
		nlLoop(s, u, cx+60+int32(i%3)*30, cz, 170, i)
	}
	// The sunk: ships and a submarine placed over the deepest water near the
	// anchor and destroyed on the first ticks, so their wrecks sink.
	var sunk []*units.Unit
	for i, name := range []string{"corcrus", "armroy", "corsub", "armcrus"} {
		owner := foe
		if i%2 == 1 {
			owner = own
		}
		sunk = append(sunk, st.unit(name, owner, cx-150+int32(i)*110, cz+170-int32(i%2)*260, 8))
	}
	st.at(2, func(s *session.Session, _ int) {
		for _, u := range sunk {
			nlKill(s, u, true)
		}
	})
	st.sentinels()
}

// ---------------------------------------------------------------- defence

// nlStageDefence is laser towers and lightning holding the anchor against
// waves of lasers and flame walking in from the east, with constructors
// building behind the towers. With fire, trees nearby are set alight.
func nlStageDefence(st *nlStage, fire bool) {
	s := st.s
	cx, cz := st.cx, st.cz
	own, foe := s.LocalOwner, s.EnemyOwner
	st.storage()
	for _, p := range []struct {
		name   string
		dx, dz int32
	}{{"armllt", 40, -70}, {"armhlt", 70, 10}, {"armllt", 40, 90}} {
		st.unit(p.name, own, cx+p.dx, cz+p.dz, 6)
	}
	// Lightning in front of the towers, where the waves come within reach.
	for i := int32(0); i < 3; i++ {
		u := st.unit("armzeus", own, cx+150, cz-60+i*60, 6)
		nlHold(u)
	}
	// Constructors behind the line, each beside the structure it raises.
	builderName := st.name("armck")
	bd, _ := s.Catalog.Unit(builderName)
	for i, p := range []struct{ product string }{{"armrad"}, {"armsolar"}, {"armllt"}} {
		product := st.buildProduct(bd, p.product)
		pd, ok := s.Catalog.Unit(product)
		if !ok {
			continue
		}
		z := cz - 100 + int32(i)*100
		sx, sz, _, ok := st.spot(pd, cx-120, z, 4)
		if !ok {
			continue
		}
		b := st.unit(builderName, own, sx+pd.FootprintX*8+max(bd.FootprintX*8, 20), sz, 3)
		if b == nil {
			continue
		}
		st.queueBuild(b, product, sx, sz)
	}
	// Waves walk in from the east and on through the towers.
	waveNames := st.names([]string{"corak", "corpyro", "corak", "corpyro", "corak"})
	wave := func(s *session.Session, tick int) {
		k := int32(tick / 30)
		for i, name := range waveNames {
			x := cx + 380 + int32(i%2)*40 + (k*37)%60
			z := cz - 110 + int32(i)*55
			u := st.unit(name, foe, x, z, 4)
			if u != nil {
				filmOrder(s, u, 2, nlFixed(cx-160), nlFixed(z))
			}
		}
	}
	st.at(1, wave)
	st.every(1, 240, func(s *session.Session, tick int) {
		if tick > 1 {
			wave(s, tick)
		}
	})
	if fire {
		// Copses of the map's own plants above and below the fight, each set
		// alight whole, one every five seconds from just before the scene
		// appears, so there is always one burning beside it: a copse burns for
		// five to six seconds.
		for k, c := range nlLightingCopses {
			nlCopse(s, cx+c[0], cz+c[1], k)
			st.at(120+k*150, func(s *session.Session, _ int) {
				nlIgnite(s, cx+c[0], cz+c[1], nlCopseReach*16+24, len(nlCopseTrees[0]))
			})
		}
	}
	st.sentinels()
}

// nlLightingCopses are the lighting scene's copses about the anchor, in the
// order they are lit: a row above the fight and a row below it, clear of the
// towers and the waves' lanes, at least nlCopseSpacing apart.
var nlLightingCopses = [][2]int32{{190, -150}, {260, 140}, {330, -150}, {120, 140}, {50, -150}, {400, 140}}

// queueBuild queues the builder to raise product with its site centred at
// (x, z).
func (st *nlStage) queueBuild(b *units.Unit, product string, x, z int32) {
	s := st.s
	st.requireUnit(product)
	pd, ok := s.Catalog.Unit(product)
	if !ok || b == nil {
		return
	}
	ax, az := world.PlacementAnchor(nlFixed(x), nlFixed(z), pd.FootprintX, pd.FootprintZ)
	sx, sz := world.PlacementCenter(ax, az, pd.FootprintX, pd.FootprintZ)
	if err := construction.QueueMobileBuild(b, product, sx, sz, 1, s.Catalog); err != nil {
		fmt.Fprintf(os.Stderr, "nanolathe: preview: %s cannot queue %s: %v\n", b.Def.UnitName, product, err)
	}
}

// ------------------------------------------------------------ forest fire

// nlFireCopses are the copses of the fire-shimmer scene about the anchor, in
// the order the fire reaches them, spread over the part of the frame right
// of the hero text. Each is nlCopseReach cells across at most and they stand
// at least nlCopseSpacing apart, so no tree lies within the three cells a
// burning tree's spread tests [05 R-FEAT-01 §11] of another copse's: each
// burns only when the scene lights it, and one is always catching.
var nlFireCopses = [][2]int32{
	{-150, -118}, {-4, -100}, {140, -124}, {284, -104},
	{290, 40}, {150, 28}, {2, 46}, {-146, 30},
	{-72, 184}, {72, 176}, {216, 188},
}

// nlFireStart and nlFirePeriod time the fire-shimmer scene's ignitions: one
// tree at the middle of the next copse every period, from a start inside the
// lead-in so the first copses are well alight when the scene appears.
const (
	nlFireStart  = 2
	nlFirePeriod = 75
)

// nlStageForestFire clears the ground right of the hero text of the map's
// own trees and plants copses of them there, then lights the copses one
// after another, so the fire keeps catching somewhere in frame for the whole
// loop, and spreads through each copse from the tree it starts at. No unit
// is placed near it.
func nlStageForestFire(st *nlStage) {
	cx, cz := st.cx, st.cz
	nlClear(st.s, cx-260, cz-220, cx+400, cz+260)
	for k, c := range nlFireCopses {
		nlCopse(st.s, cx+c[0], cz+c[1], k)
	}
	for k, c := range nlFireCopses {
		// The first two catch together, so the scene opens on fire.
		at := nlFireStart + max(k-1, 0)*nlFirePeriod
		st.at(at, func(s *session.Session, _ int) { nlIgnite(s, cx+c[0], cz+c[1], 24, 1) })
	}
	st.sentinels()
}

// nlCopseTrees are the shapes a copse's trees take about its middle, one
// chosen per copse so neighbours differ: small hexagons, upright and on
// their side, and a lopsided one, each seven trees nlCopseReach cells from
// the middle at most, close enough that a fire started at the middle
// spreads to all of them.
var nlCopseTrees = [][][2]int32{
	{{0, 0}, {-2, 0}, {2, 0}, {-1, -2}, {1, -2}, {-1, 2}, {1, 2}},
	{{0, 0}, {0, -2}, {0, 2}, {-2, -1}, {-2, 1}, {2, -1}, {2, 1}},
	{{0, 0}, {-2, 0}, {2, 1}, {-1, -2}, {1, -2}, {0, 2}, {-2, 2}},
}

// nlCopseReach is how many cells from its middle a copse's trees stand, and
// nlCopseSpacing the least distance between two copses' middles, world
// pixels: two reaches and the four cells past the spread's three-cell window.
const (
	nlCopseReach   = 2
	nlCopseSpacing = (2*nlCopseReach + 4) * 16
)

// nlCopse plants a copse of the map's commonest small flammable feature
// (nlTreeDef) about (x, z) in shape k of nlCopseTrees; a cell already
// holding something is skipped.
func nlCopse(s *session.Session, x, z int32, k int) {
	def := nlTreeDef(s)
	if def == nil {
		return
	}
	for _, c := range nlCopseTrees[k%len(nlCopseTrees)] {
		cx, cz := x/16+c[0], z/16+c[1]
		p := s.World.PlotAt(cx, cz)
		if p == nil || !p.IsEmpty() || p.StructureYard() {
			continue
		}
		s.Features.PlaceAt(int(cx), int(cz), def)
	}
}

// nlTreeDef is the map's commonest small flammable feature, the tree a grove
// or copse is planted from, or nil when the map has none.
func nlTreeDef(s *session.Session) *content.FeatureDef {
	var defs []*content.FeatureDef
	var counts []int
	for _, f := range s.Features.Instances() {
		if f == nil || f.Def == nil || !f.Def.Flamable || f.Def.Indestructible || f.Def.FootprintX > 1 || f.Def.FootprintZ > 1 {
			continue
		}
		i := slices.Index(defs, f.Def)
		if i < 0 {
			defs, counts = append(defs, f.Def), append(counts, 0)
			i = len(defs) - 1
		}
		counts[i]++
	}
	if len(defs) == 0 {
		return nil
	}
	best := 0
	for i := range defs {
		if counts[i] > counts[best] {
			best = i
		}
	}
	return defs[best]
}

// ------------------------------------------------------------- hot wrecks

// nlHotWreckUnits are the units whose wrecks the hot-wrecks scene leaves.
var nlHotWreckUnits = []string{"armbull", "corgol", "armzeus", "correap", "armstump", "corcan", "armfido", "corthud"}

// nlHotWreckSpots are where the wrecks lie about the anchor, scattered.
var nlHotWreckSpots = [][2]int32{{-120, -40}, {-30, -85}, {70, -60}, {150, -10}, {-80, 40}, {15, 15}, {105, 60}, {-10, 100}}

// nlHotWreckPeriod is the ticks between wrecks. A spot comes round every
// len(spots) periods, past the 300 ticks a wreck takes to cool fully
// (DESIGN_GPU_RENDERER §28).
const nlHotWreckPeriod = 40

// nlStageHotWrecks leaves a fresh wreck at one of the spots every period: a
// unit is created and destroyed on the same tick, so none is seen alive,
// and the cold wreck lying at that spot from the last round is cleared
// first. The lead-in fills every spot, so the frame always holds wrecks at
// every stage of cooling and nothing else moves.
func nlStageHotWrecks(st *nlStage) {
	cx, cz := st.cx, st.cz
	names := st.names(nlHotWreckUnits)
	if len(names) == 0 {
		st.sentinels()
		return
	}
	round := len(nlHotWreckSpots) * nlHotWreckPeriod
	for k, spot := range nlHotWreckSpots {
		st.every(2+k*nlHotWreckPeriod, round, func(s *session.Session, tick int) {
			x, z := cx+spot[0], cz+spot[1]
			if f := nlWreckNear(s, x, z, 48); f != nil {
				s.Features.RemoveFeatureAt(f.CX, f.CZ, features.CauseReclaim)
			}
			owner := s.LocalOwner
			if k%2 == 1 {
				owner = s.EnemyOwner
			}
			name := names[(k+tick/round)%len(names)]
			nlKill(s, st.unit(name, owner, x, z, 3), true)
		})
	}
	st.sentinels()
}

// ---------------------------------------------------------------- worksite

// nlWorksite is what each constructor raises: three sites round it, each in
// nanolathe reach of where it stands. The lead-in hides the small approach
// to the site's edge and the script's readiness wait before work starts.
var nlWorksite = [][3]string{
	{"armllt", "armrad", "armllt"},
	{"armrad", "armllt", "armrad"},
	{"armllt", "armrad", "armllt"},
}

// nlCrewRows is where the worksite's and the salvage scene's constructors
// stand: one above another, which suits the tall narrow column of a
// mutator compare.
var nlCrewRows = [3][2]int32{{-10, -95}, {10, 5}, {-10, 105}}

// nlStageWorksite stands the viewer's constructors in a column at the
// anchor, each with its three sites west, east and south of it. Every site
// and every constructor is reserved before anything is created, so no
// constructor stands on a site another is to build. Storage out of frame is
// topped up each second, so the build rate is the builders' own and never
// the economy's.
func nlStageWorksite(st *nlStage) {
	s := st.s
	cx, cz := st.cx, st.cz
	nlClearWorksite(st)
	st.storage()
	builder, ok := s.Catalog.Unit(st.name("armck"))
	if !ok {
		st.compatibleBattle()
		return
	}
	productsByRow := make([][3]string, len(nlWorksite))
	var productNames []string
	for i, row := range nlWorksite {
		for k, preferred := range row {
			productsByRow[i][k] = st.buildProduct(builder, preferred)
			productNames = append(productNames, productsByRow[i][k])
		}
	}
	rows := st.crewRows(builder, productNames)
	nlClear(s, cx-180, cz+rows[0][1]-100, cx+180, cz+rows[2][1]+190)
	for i, products := range productsByRow {
		bx, bz, _, ok := st.spot(builder, cx+rows[i][0], cz+rows[i][1], 4)
		if !ok {
			continue
		}
		type site struct {
			name string
			x, z int32
		}
		var sites []site
		// West, east and south of the constructor, a small gap from its own
		// footprint: well inside the nanolathe's reach [05 R-WORK-01 §2].
		for k, product := range products {
			pd, ok := s.Catalog.Unit(product)
			if !ok {
				continue
			}
			gx := builder.FootprintX*8 + pd.FootprintX*8 + 10
			gz := builder.FootprintZ*8 + pd.FootprintZ*8 + 10
			dx := [3]int32{-gx, gx, 0}[k]
			dz := [3]int32{0, 0, gz}[k]
			sx, sz, _, ok := st.spot(pd, bx+dx, bz+dz, 2)
			if !ok {
				fmt.Fprintf(os.Stderr, "nanolathe: preview: worksite has no ground for %s near %d,%d%s\n", product, bx+dx, bz+dz, nlRefusal(s, pd, bx+dx, bz+dz))
				continue
			}
			sites = append(sites, site{product, sx, sz})
		}
		u := st.create(builder, bx, bz)
		nlHold(u)
		for _, site := range sites {
			st.queueBuild(u, site.name, site.x, site.z)
		}
	}
	st.sentinels()
}

// nlClearWorksite clears the ground the worksite and salvage crews use of
// Greenhaven's trees before anything is placed, so every constructor, site
// and wreck stands in the open: the column of crews with their sites or
// wrecks either side, a margin round it, and more to the south, where a
// tree's sprite would rise over the bottom row.
func nlClearWorksite(st *nlStage) {
	nlClear(st.s, st.cx-130, st.cz-190, st.cx+130, st.cz+290)
}

// create makes one of the viewer's units at a spot already reserved.
func (st *nlStage) create(def *content.UnitDef, x, z int32) *units.Unit {
	s := st.s
	st.requireUnit(def.UnitName)
	fx, fz := nlFixed(x), nlFixed(z)
	h, err := s.Units.Create(def, s.LocalOwner, fx, s.World.HeightAt(fx, fz), fz)
	if err != nil {
		return nil
	}
	u := s.Units.Unit(h)
	if s.Movement != nil {
		s.Movement.EnsureUnit(u)
	}
	s.BindStagedOrderQueue(u)
	return u
}

// ----------------------------------------------------------------- salvage

// nlStageSalvage leaves the wrecks of a short fight at the anchor — enemy
// tanks destroyed on the first ticks — and has the viewer's constructors,
// standing in a column each between its own wrecks, reclaim them one after
// another. The viewer's metal starts empty with storage to spare, so the
// income reads.
func nlStageSalvage(st *nlStage) {
	s := st.s
	cx, cz := st.cx, st.cz
	nlClearWorksite(st)
	st.storage()
	builder, ok := s.Catalog.Unit(st.name("armck"))
	if !ok {
		st.compatibleBattle()
		return
	}
	type crew struct {
		b      *units.Unit
		wrecks []*units.Unit
		places [][2]int32
	}
	var crews []*crew
	for i, row := range nlCrewRows {
		bx, bz, _, ok := st.spot(builder, cx+row[0], cz+row[1], 4)
		if !ok {
			continue
		}
		c := &crew{}
		// A wreck either side, in reach of the constructor between them.
		for k, name := range []string{"correap", "corraid"} {
			if i == 1 {
				name = [2]string{"corthud", "corlevlr"}[k]
			}
			u := st.unit(name, s.EnemyOwner, bx+[2]int32{-50, 50}[k], bz, 2)
			if u != nil {
				c.wrecks = append(c.wrecks, u)
				c.places = append(c.places, [2]int32{int32(u.X.Int()), int32(u.Z.Int())})
			}
		}
		c.b = st.create(builder, bx, bz)
		nlHold(c.b)
		crews = append(crews, c)
	}
	st.at(2, func(s *session.Session, _ int) {
		for _, c := range crews {
			for _, u := range c.wrecks {
				nlKill(s, u, true)
			}
		}
		_ = s.EnqueueHumanCommand(session.HumanCommand{Kind: session.HumanSetResource,
			SetResource: session.HumanSetResourceCommand{Player: int(s.LocalOwner), Resource: economy.Metal, Amount: 0}})
	})
	// The wrecks exist once the deaths are resolved; each crew reclaims the
	// wreck at each of its places in turn. The tanks' deaths blast the
	// constructors beside them, so their health is set back to full: the
	// scene is about the salvage, and a hurt constructor would carry a
	// health bar.
	st.at(6, func(s *session.Session, _ int) {
		for _, c := range crews {
			if c.b == nil {
				continue
			}
			if c.b.Alive {
				c.b.Health = c.b.MaxHealth
			}
			for _, p := range c.places {
				f := nlWreckNear(s, p[0], p[1], 40)
				if f == nil {
					continue
				}
				fx, fz := world.CellToWorld(int32(f.CX)), world.CellToWorld(int32(f.CZ))
				nlPush(s, c.b, "Reclaim", 0, fx, s.World.HeightAt(fx, fz), fz)
			}
		}
	})
	st.sentinels()
}

// nlWreckNear is the reclaimable feature with metal whose anchor cell lies
// nearest (x, z) within radius, or nil.
func nlWreckNear(s *session.Session, x, z, radius int32) *features.Instance {
	var best *features.Instance
	bestD := int64(radius) * int64(radius)
	for _, f := range s.Features.Instances() {
		if f == nil || f.Def == nil || !f.Def.Reclaimable || f.Def.Metal <= 0 {
			continue
		}
		fx := int64(f.CX)*16 + int64(f.Def.FootprintX)*8
		fz := int64(f.CZ)*16 + int64(f.Def.FootprintZ)*8
		d := (fx-int64(x))*(fx-int64(x)) + (fz-int64(z))*(fz-int64(z))
		if d <= bestD {
			best, bestD = f, d
		}
	}
	return best
}

// ------------------------------------------------------------------- blast

// nlBlastGuns are the guns the blast scene may shell its block with, first
// that exists: stock plasma batteries whose weapon authors accuracy 0 and no
// spray, so a gun at full health fires exactly on its solved angles
// [06 R-WPN-03 §4], and whose range reaches the steep end of their 350-pixel-
// per-second arc. The Guardian (areaofeffect 64, 360 damage, a 90-tick
// reload) put its shells closest to the aim point.
var nlBlastGuns = []string{"armguard", "corpun"}

// nlBlastTank is what the block is made of: a light tank, so one shell's
// damage reads as a large share of its health bar and none dies of it.
const nlBlastTank = "corlevlr"

// nlBlastPitch is the block's spacing, world pixels: close enough that a
// shell's splash reaches the tanks round the one it lands on, and more of
// them as the blast-size factor grows.
const nlBlastPitch = 44

// nlStageBlast stands a block of five by three enemy tanks on flat, cleared
// ground with the middle one on the anchor, and one gun beyond the frame's
// west edge firing at a ground point just past that middle tank. The gun
// keeps the order, so a shell lands every reload; the lead-in is sized so
// the first lands under a second after the scene appears. After each hit
// the block's health is set back to full, so every shell reads on its own.
func nlStageBlast(st *nlStage) {
	s := st.s
	cx, cz := st.cx, st.cz
	gunNames := st.names(nlBlastGuns)
	if len(gunNames) == 0 {
		st.compatibleBattle()
		return
	}
	gunName := gunNames[0]
	gd, _ := s.Catalog.Unit(gunName)
	weapon := nlBatteryWeapon(gd)
	tankName := st.name(nlBlastTank)
	if st.roster != nil {
		// Choose from the authored health/damage values before any mutator,
		// so compared scenes contain the same block.
		ad, _ := st.roster.cat.Unit(gunName)
		tankName = st.requireUnit(st.roster.blastTarget(nlBlastTank, nlBatteryWeapon(ad)))
	}
	td, ok := s.Catalog.Unit(tankName)
	if !ok || weapon == nil {
		st.limit("This content has no compatible splash-artillery target block; an ordinary battle is shown.")
		st.compatibleBattle()
		return
	}
	half := max(int32(nlBlastPitch), max(td.FootprintX, td.FootprintZ)*16+12)
	rangeToTarget, lead := int32(nlBlastRange), int32(nlBlastLead)
	if gunName != "armguard" && gunName != "corpun" || weapon.Range < rangeToTarget {
		rangeToTarget, lead = min(int32(nlBlastRange), weapon.Range*3/4), 0
	}
	refillDelay := max(1, int(uint16(weapon.ReloadTime))/2)
	nlClear(s, cx-3*half, cz-2*half-40, cx+3*half, cz+2*half+110)
	var block []*units.Unit
	var mid *units.Unit
	for row := int32(-1); row <= 1; row++ {
		for col := int32(-2); col <= 2; col++ {
			u := st.unit(tankName, s.EnemyOwner, cx+col*half, cz+row*half, 1)
			if u == nil {
				continue
			}
			nlHold(u)
			// Hold fire too: their guns cannot reach the gun, and a target
			// they could not reach would still turn them about.
			u.Flags &^= units.StandingFieldMask << units.StandingFireShift
			block = append(block, u)
			if row == 0 && col == 0 {
				mid = u
			}
		}
	}
	if mid == nil {
		st.sentinels()
		return
	}
	// The anchor moves onto the middle tank, so the still camera and a
	// mutator compare's crops centre on it.
	st.cx, st.cz = int32(mid.X.Int()), int32(mid.Z.Int())
	var gun *units.Unit
	for _, name := range gunNames {
		if gun = st.unit(name, s.LocalOwner, st.cx-rangeToTarget+lead, st.cz, 6); gun != nil {
			break
		}
	}
	if gun != nil {
		tx, tz := mid.X+nlFixed(lead), mid.Z
		st.at(1, func(s *session.Session, _ int) {
			nlPush(s, gun, "Suppress", 0, tx, s.World.HeightAt(tx, tz), tz)
		})
	}
	// Refill the block's health a fixed time after a shell's damage shows.
	refill := 0
	st.every(1, 1, func(s *session.Session, tick int) {
		if refill > 0 && tick >= refill {
			refill = 0
			for _, u := range block {
				if u.Alive && !u.Dying {
					u.Health = u.MaxHealth
				}
			}
		}
		if refill == 0 {
			for _, u := range block {
				if u.Alive && u.Health < u.MaxHealth {
					refill = tick + refillDelay
					break
				}
			}
		}
	})
	st.sentinels()
}

// nlBlastLead is how far past the middle tank the gun aims, world pixels. A
// shell falls from the west at a slant and strikes the first thing its arc
// meets, so one aimed at the ground under the tank hits the tank's west side
// and splashes the west neighbour more than the east. Aimed this far past,
// it comes down through the top of the hull: over 25 shells from the stock
// Guardian at this range every one struck the middle tank's top, within 9
// world pixels of its centre across the line of fire and 12 along it (the
// muzzles alternate, so the arcs differ a little), and the middle tank took
// the most damage every time. Aiming 14 or more past sends some shells over
// the hull into the ground beyond.
const nlBlastLead = 9

// nlBlastRange is the gun's distance from its aim point, world pixels: past
// the frame's west edge at the scene's zoom, inside the Guardian's 1250 range
// and near the far end of its arc, where the shell comes down steeply enough
// to clear the tanks west of the middle one. A few pixels further and the
// arc no longer reaches: the gun never fires.
const nlBlastRange = 1080

// ------------------------------------------------------------------- metal

// nlMetalUnits are the metal scene's units, three rows of three: the
// hovercraft and tanks whose decks catch the most of the finish and the glint
// once they lie along a slope facing the key (DESIGN_GPU_RENDERER §29.1,
// §23.7). Tanks and hovercraft conform to the ground where kbots stand
// upright [04 R-MOV-01 §5a], so on a hillside whose normal is near the key's
// half-vector their whole decks face it, where on flat ground a deck is the
// anchored overhead face that neither switch changes.
//
// Measured, not guessed, with --nl-shot's compare measure: the share of the
// stage (right of the hero text, above the cards) whose colour the switch
// changes by eight levels or more, averaged over a second. The six small
// plated units this scene used to circle on flat Greenhaven at 4x changed
// 1.9% (finish) and 2.6% (glint). A census of the stock land units, turning,
// and structures on flat ground put the Anaconda and Swatter hovercraft near
// the top for both switches; six hovercraft there changed 2.5% and 2.8%. On
// this Great Divide hillside, whose average normal lies about ten degrees
// from the key, the same six changed 4.7% and 9.6%; this set of nine, packed
// three by three, 7.8% and 13.2% at 4x, and 10.5% and 18.2% a little closer
// (the surface at 0.45 of the screen, about 4.4x), where the glint's changed
// pixels are a mean 37 levels brighter and the finish's 10.
var nlMetalUnits = []string{"armanac", "armah", "corah", "corgol", "armmh", "armanac", "corah", "armah", "armanac"}

// nlStageMetal packs the metal units three by three about the anchor, on the
// hillside, each patrolling a small loop of its own so every hull keeps
// turning: the decks stay in the key's lobe while the sides sweep through it.
func nlStageMetal(st *nlStage) {
	s := st.s
	cx, cz := st.cx, st.cz
	nlClear(s, cx-160, cz-140, cx+160, cz+200)
	for i, name := range nlMetalUnits {
		x := cx - 70 + int32(i%3)*70
		z := cz - 58 + int32(i/3)*58
		u := st.unit(name, s.LocalOwner, x, z, 2)
		if u != nil {
			nlLoop(s, u, int32(u.X.Int()), int32(u.Z.Int()), 10, i)
		}
	}
	st.sentinels()
}

func wsAbs(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

// nlStageSentinel places one enemy structure far from the anchor, the nearest
// open ground to a point across the map from it.
func (st *nlStage) sentinel() {
	s, cx, cz := st.s, st.cx, st.cz
	def, ok := s.Catalog.Unit(st.name("corsolar"))
	if !ok {
		return
	}
	tx := s.World.PlayRight - cx
	tz := s.World.PlayBottom - cz
	for ring := int32(0); ring < 40; ring++ {
		for _, d := range [][2]int32{{0, 0}, {1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {-1, -1}, {1, -1}, {-1, 1}} {
			x, z := tx+d[0]*ring*48, tz+d[1]*ring*48
			if x < 64 || z < 64 || x >= s.World.PlayRight-64 || z >= s.World.PlayBottom-64 {
				continue
			}
			if filmPlaceable(s, def, nlFixed(x), nlFixed(z)) {
				_, _ = s.Units.Create(def, s.EnemyOwner, nlFixed(x), s.World.HeightAt(nlFixed(x), nlFixed(z)), nlFixed(z))
				return
			}
		}
	}
}

// nlRefusal names why def may not stand at (x, z), for a diagnostic.
func nlRefusal(s *session.Session, def *content.UnitDef, x, z int32) string {
	if _, err := nlPlace(s, def, nlFixed(x), nlFixed(z)); err != nil {
		return ": " + err.Error()
	}
	return ": the spot is taken by the scene"
}

// nlStageFogMemory stages the Fog memory card's subject: an enemy radar tower
// in the open, with the viewer's scout standing at the rim of its own sight,
// so the tower is revealed on the first frame. The scout then withdraws west
// out of the sight, leaving the tower's ground explored but unseen: with fog
// memory on the client keeps painting the tower as a ghost, with it off the
// tower is culled and the gray ground is left bare.
func nlStageFogMemory(st *nlStage) {
	s := st.s
	own, foe := s.LocalOwner, s.EnemyOwner
	towerName := st.roster.pick("armrad", 1, nlRadar, nil)
	if towerName == "" {
		towerName = st.roster.leastRange(nlRadar, 1)
	}
	tdef, ok := s.Catalog.Unit(towerName)
	if !ok {
		st.limit("This content has no radar structure for the fog memory preview.")
		return
	}
	tx, tz, _, placed := st.spot(tdef, st.cx+280, st.cz+30, 8)
	if !placed {
		st.limit("The fog memory preview found no ground for its tower.")
		return
	}
	if st.unit(towerName, foe, tx, tz, 8) == nil {
		st.limit("The fog memory preview could not stage its tower.")
		return
	}
	// A construction kbot is the viewer's scout: small, mobile, unarmed, and
	// its plain sight radius reveals ground rather than a sensor ring.
	watchName := st.roster.pick("armpeep", 0, nlAircraft, nil)
	if watchName == "" {
		watchName = st.roster.pick("corfink", 0, nlAircraft, nil)
	}
	if watchName == "" {
		watchName = st.roster.pick("", 0, nlAircraft, nil)
	}

	wdef, ok := s.Catalog.Unit(watchName)
	if !ok {
		st.limit("This content has no mobile viewer unit for the fog memory preview.")
		return
	}
	sight := wdef.SightDistance
	if sight <= 0 {
		sight = 200
	}
	// The scout stands well inside its sight, so terrain never leaves the
	// tower unseen on the first frame, but close enough to the rim that a
	// short withdrawal empties the tower's ground of sight within the first
	// seconds of the loop.
	wx, wz, _, ok := st.spot(wdef, tx-sight*70/100, tz, 6)
	if !ok {
		st.limit("The fog memory preview found no ground for its scout.")
		return
	}
	scout := st.airOrUnit(watchName, own, wx, wz, 0)
	nlHold(scout)
	rx := wx - sight*90/100
	back := func(s *session.Session, tick int) {
		filmOrder(s, scout, 9, nlFixed(rx), nlFixed(wz))
	}
	st.at(30, back)
}

// ------------------------------------------------------------ mex overbuild

// nlMexOverbuildPreview is the overbuild card's switch as the scene stages
// it: the draft's value, not the saved file, so flipping the card restages
// the scene instead of leaving the last staged one on screen. Nothing stored
// yet means the shipped default, which is on.
var nlMexOverbuildPreview atomic.Value

func nlSetMexOverbuildPreview(v int) { nlMexOverbuildPreview.Store(v != 0) }

func nlMexOverbuildOption() bool {
	on, ok := nlMexOverbuildPreview.Load().(bool)
	return !ok || on
}

// nlMexOverbuildFingerprint names the switch in the scene key: the two values
// tell different stories, so a scene staged under one is not the scene staged
// under the other.
func nlMexOverbuildFingerprint(v int) string {
	if v == 0 {
		return "mex-overbuild-off"
	}
	return "mex-overbuild-on"
}

// The scene's beats, in ticks from the lead-in's first tick, which is 1: the
// picture appears after the preset's lead-in, the small extractor comes down
// a moment later when the rule is off, and the cover is ordered once that
// explosion has cleared. The cover is ordered well inside the loop so the
// viewer sees the nanoframe rise, the old extractor keep turning under it and
// then leave.
const (
	nlMexOverbuildClearAt = 72
	nlMexOverbuildCoverAt = 120
)

// nlExtractorPair is the viewing side's smallest and largest metal extractor,
// in the roles the roster already recognises: the card stages whatever the
// content calls its two extractors rather than a stock pair by name, so a
// pack's own hulls are the ones on screen.
func (st *nlStage) extractorPair() (small, big string) {
	r := st.roster
	if r == nil || r.cat == nil {
		return "", ""
	}
	smallArea, bigArea := 0, 0
	for _, name := range r.keys {
		u, ok := r.cat.Unit(name)
		if !ok || !r.fits(u, nlExtractor) || !r.inFaction(u, 0) {
			continue
		}
		area := int(u.FootprintX) * int(u.FootprintZ)
		if small == "" || area < smallArea {
			small, smallArea = name, area
		}
		if big == "" || area > bigArea {
			big, bigArea = name, area
		}
	}
	return small, big
}

// nlOverbuildBuilders is the viewing side's constructors whose own menu
// offers the larger extractor, smallest footprint first: the scene stages the
// first two, so the cover completes inside the loop, and each of them is a
// builder the content itself lets raise that extractor.
func (st *nlStage) nlOverbuildBuilders(big string) []string {
	r := st.roster
	if r == nil || r.cat == nil || big == "" {
		return nil
	}
	want := content.CanonicalKey(big)
	var out []string
	for _, name := range r.keys {
		u, ok := r.cat.Unit(name)
		if !ok || !r.fits(u, nlConstructor) || !r.inFaction(u, 0) {
			continue
		}
		if !slices.Contains(r.products(u), want) {
			continue
		}
		out = append(out, name)
	}
	slices.SortFunc(out, func(a, b string) int {
		ua, uok := r.cat.Unit(a)
		ub, bok := r.cat.Unit(b)
		if !uok || !bok {
			return 0
		}
		return int(ua.FootprintX)*int(ua.FootprintZ) - int(ub.FootprintX)*int(ub.FootprintZ)
	})
	return out
}

// nlMetalNear is the middle of the metal patch nearest (x, z) among the map's
// own indestructible features, or (x, z) where the map lays none down: the
// card is about a patch, so the extractor stands on one where the map has it.
func nlMetalNear(s *session.Session, x, z, radius int32) (int32, int32) {
	if s.Features == nil {
		return x, z
	}
	var best *features.Instance
	bestD := int64(radius) * int64(radius)
	for _, f := range s.Features.Instances() {
		if f == nil || f.Def == nil || f.Def.Metal <= 0 || f.Def.Reclaimable {
			continue
		}
		fx := int64(f.CX)*16 + int64(max(f.Def.FootprintX, 1))*8
		fz := int64(f.CZ)*16 + int64(max(f.Def.FootprintZ, 1))*8
		d := (fx-int64(x))*(fx-int64(x)) + (fz-int64(z))*(fz-int64(z))
		if d <= bestD {
			best, bestD = f, d
		}
	}
	if best == nil {
		return x, z
	}
	return int32(int64(best.CX)*16 + int64(max(best.Def.FootprintX, 1))*8), int32(int64(best.CZ)*16 + int64(max(best.Def.FootprintZ, 1))*8)
}

// nlStageMexOverbuild stages the card's own rule: an extractor working its
// patch with constructors standing beside it. With the rule on they raise the
// larger extractor straight over it through the ordinary mobile build order,
// so the scene runs the real placement, the real nanoframe and the real
// completion; with the rule off the same patch has to be bare first, so the
// scene demolishes the small extractor and builds on the empty ground.
func nlStageMexOverbuild(st *nlStage) {
	s := st.s
	smallKey, bigKey := st.extractorPair()
	if smallKey == "" || bigKey == "" {
		st.limit("This content has no pair of metal extractors to show.")
		return
	}
	// Every staged unit comes from the battle's own catalogue: the preview
	// runs a clone of the authored one the roster picks from, and a definition
	// from the authored record is refused as not the finalized one the battle
	// owns.
	small, ok := s.Catalog.Unit(smallKey)
	if !ok {
		st.limit("This content has no pair of metal extractors to show.")
		return
	}
	big, ok := s.Catalog.Unit(bigKey)
	if !ok {
		st.limit("This content has no pair of metal extractors to show.")
		return
	}
	builderKeys := st.nlOverbuildBuilders(bigKey)
	if len(builderKeys) == 0 {
		st.limit("This content has no constructor that builds the larger extractor.")
		return
	}
	mx, mz := nlMetalNear(s, st.cx, st.cz, 2000)
	nlClear(s, mx-150, mz-150, mx+150, mz+150)
	st.requireUnit(small.UnitName)
	st.requireUnit(big.UnitName)
	mex := st.unit(smallKey, s.LocalOwner, mx, mz, 3)
	if mex == nil {
		st.limit("The map has no open ground for an extractor in this frame.")
		return
	}
	sx, sz := int32(mex.X.Int()), int32(mex.Z.Int())
	st.cx, st.cz = sx, sz
	// The crew stands west of the patch, inside the nanolathe's reach, so both
	// arms are on the work from the first tick.
	var crew []*units.Unit
	for i, key := range builderKeys {
		if i >= 2 {
			break
		}
		def, ok := s.Catalog.Unit(key)
		if !ok {
			continue
		}
		st.requireUnit(def.UnitName)
		gx := int32(small.FootprintX+def.FootprintX)*8 + 18
		u := st.unit(key, s.LocalOwner, sx-gx, sz+int32(i)*44, 6)
		if u == nil {
			continue
		}
		nlHold(u)
		crew = append(crew, u)
	}
	if len(crew) == 0 {
		st.limit("The constructors could not be staged beside the patch.")
		return
	}
	cover := func(s *session.Session, _ int) {
		for _, b := range crew {
			st.queueBuild(b, bigKey, sx, sz)
		}
	}
	if nlMexOverbuildOption() {
		st.at(nlMexOverbuildCoverAt, cover)
	} else {
		st.at(nlMexOverbuildClearAt, func(s *session.Session, _ int) { nlKill(s, mex, false) })
		st.at(nlMexOverbuildCoverAt, cover)
	}
}
