package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/cob"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// demoCarrier builds a hull whose script table holds exactly the names given.
// The binding is wired the way a compiled unit's is -- Program plus VM on the
// ScriptState -- because routeScriptPair reads the partner names off it.
func demoCarrier(fly bool, scripts ...string) *units.Unit {
	prog := &cob.Program{Scripts: make(map[string]int, len(scripts))}
	for _, n := range scripts {
		prog.Scripts[n] = 0
	}
	vm := cob.NewVM(prog)
	return &units.Unit{
		Def:         &content.UnitDef{UnitName: "demo", CanFly: fly},
		Script:      vm,
		ScriptState: &units.ScriptState{Binding: &cob.Binding{Program: prog, VM: vm}},
	}
}

// TestCarrierDemoNamesAnswersTheHullsOwnArtwork locks the three name tables the
// drive reads, and the rule that decides which hulls the drive speaks for: a
// flying hull never runs its script on this branch, and a ground hull with no
// pickup callback never ran one in retail either.
func TestCarrierDemoNamesAnswersTheHullsOwnArtwork(t *testing.T) {
	cases := []struct {
		name    string
		fly     bool
		scripts []string
		want    bool
		load    string
		drop    string
	}{
		{
			name:    "flying hull with the fast pair",
			fly:     true,
			scripts: []string{"TransportPickup2", "TransportDrop2", "Create"},
			want:    true,
			load:    "TransportPickup2",
			drop:    "TransportDrop2",
		},
		{
			name:    "ground hull with the fast pair plays its own artwork",
			fly:     false,
			scripts: []string{"TransportPickup2", "TransportDrop2"},
			want:    false,
		},
		{
			name:    "ground hull with only the retail callbacks",
			fly:     false,
			scripts: []string{"TransportPickup", "TransportDrop"},
			want:    true,
			load:    "TransportPickup",
			drop:    "TransportDrop",
		},
		{
			name:    "ground hull that keeps its arm in begin/end",
			fly:     false,
			scripts: []string{"BeginTransport", "EndTransport", "Create"},
			want:    true,
			load:    "BeginTransport",
			drop:    "EndTransport",
		},
		{
			name:    "flying hull with nothing to play",
			fly:     true,
			scripts: []string{"Create", "Killed"},
			want:    true,
			load:    "",
			drop:    "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := demoCarrier(tc.fly, tc.scripts...)
			if got := carrierWantsDemo(u); got != tc.want {
				t.Fatalf("carrierWantsDemo = %v, want %v", got, tc.want)
			}
			if !tc.want {
				return
			}
			if got, ok := carrierDemoNames(u, true); got != tc.load || ok != (tc.load != "") {
				t.Fatalf("load name = %q/%v, want %q", got, ok, tc.load)
			}
			if got, ok := carrierDemoNames(u, false); got != tc.drop || ok != (tc.drop != "") {
				t.Fatalf("drop name = %q/%v, want %q", got, ok, tc.drop)
			}
		})
	}
}

// TestCarrierDemoArgsNeverNamesAnUnheldPiece locks what the drive hands the
// callback: a load names the piece already aboard so the commit reads the
// attach as a re-link, and a set-down names nobody so the engine keeps its own
// cell choice.
func TestCarrierDemoArgsNeverNamesAnUnheldPiece(t *testing.T) {
	u := demoCarrier(true, "TransportPickup2", "TransportDrop2")
	if got := carrierDemoArgs(u, "TransportPickup2", true); len(got) != 1 || got[0] != 0 {
		t.Fatalf("empty hold load args = %v, want [0]", got)
	}
	u.Attachment.Cargo = []pool.Handle{7, 9}
	if got := carrierDemoArgs(u, "TransportPickup2", true); len(got) != 1 || got[0] != 7 {
		t.Fatalf("loaded hold args = %v, want [7]", got)
	}
	if got := carrierDemoArgs(u, "TransportDrop2", false); len(got) != 1 || got[0] != 0 {
		t.Fatalf("set-down args = %v, want [0]", got)
	}
	u.Def.ModelTopFixed = 1867775
	if got := carrierDemoArgs(u, "BeginTransport", true); len(got) != 1 || got[0] != 1867775 {
		t.Fatalf("begin args = %v, want [1867775]", got)
	}
	if got := carrierDemoArgs(u, "EndTransport", false); got != nil {
		t.Fatalf("end args = %v, want nil", got)
	}
}
