package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
)

// sensorEmitter is the Ctrl+R narrowing's own predicate: a compiled record has
// to be a sensor emplacement or an airborne platform, must not be a builder,
// and its sensor reach must at least match its own sight
// (DESIGN_INTERFACE_HUD_INPUT §3.9 "Ctrl+R sensor select narrowing").
func TestSensorEmitterPredicate(t *testing.T) {
	cat := &content.Catalog{Units: map[string]*content.UnitDef{
		// A dedicated radar installation: structure, no builder flag, radar
		// well past its sight.
		"radartower": {RadarDistance: 1200, SightDistance: 300},
		// A sonar installation.
		"sonarplatform": {SonarDistance: 900, SightDistance: 200},
		// Long-range jammer: any of the four radii counts.
		"jammer": {RadarDistanceJam: 800, SightDistance: 250},
		// Authored structure whose radar senses no farther than its own sight:
		// excluded, exactly the case the reach test exists for.
		"smallseer": {RadarDistance: 200, SightDistance: 400},
		// Mobile hull with a long radar, fielded in numbers: excluded.
		"submarine": {BMCode: 1, RadarDistance: 1000, SightDistance: 300},
		// Airborne radar platform: mobile but flying, so it joins — the player
		// selects it to read its own sensor reach.
		"airradar": {BMCode: 1, CanFly: true, RadarDistance: 900, SightDistance: 250},
		// A surface hull carrying a long radar is a fighting unit fielded in
		// numbers, not a sensor platform.
		"destroyer": {BMCode: 1, RadarDistance: 800, SightDistance: 200},
		// Construction unit: excluded by its own builder flag.
		"commander": {Builder: true, RadarDistance: 600, SightDistance: 300},
		// No sensor radii at all.
		"tank": {SightDistance: 300},
		// A zero or negative reach never qualifies; signed 16-bit stores can
		// arrive negative from a malformed record.
		"broken": {RadarDistance: -1, SightDistance: 0},
	}}
	b := &battleSession{cat: cat}
	cases := map[string]bool{
		"radartower":    true,
		"sonarplatform": true,
		"jammer":        true,
		"smallseer":     false,
		"submarine":     false,
		"destroyer":     false,
		"airradar":      true,
		"commander":     false,
		"tank":          false,
		"broken":        false,
		"unknown":       false,
	}
	for name, want := range cases {
		if got := b.sensorEmitter(frame.UnitView{DefName: name}); got != want {
			t.Fatalf("%s: sensorEmitter %v, want %v", name, got, want)
		}
	}
	// A session without a catalog never admits anything.
	if (&battleSession{}).sensorEmitter(frame.UnitView{DefName: "radartower"}) {
		t.Fatal("session without a catalog admitted a unit")
	}
}
