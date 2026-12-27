package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/settings"
)

// newSeededBattle composes a fresh skirmish battle from the retail content and
// hands back the session alone. It is the production composition path with the
// seed pair and the map the tests above use.
func newSeededBattle(t *testing.T) *session.Session {
	t.Helper()
	root := probeRetail(t)
	opts := Options{Root: root, Map: "ashap plateau", Seed: 1}
	cs, err := openContent(opts)
	if err != nil {
		t.Skipf("retail assets unavailable: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	sess, _, err := newBattleSession(opts, cs)
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

// pendingTransportModes reports every transport-branch switch waiting for its
// boundary, in submission order.
func pendingTransportModes(sess *session.Session) []uint8 {
	var modes []uint8
	for _, c := range sess.PendingHumanCommands() {
		if c.Kind == session.HumanTransportOptions {
			modes = append(modes, c.TransportMode)
		}
	}
	return modes
}

// A battle started from the menu runs the branch the player picked in the
// settings. Every fresh battle used to compose on the retail branch and stay
// there: the preference reached the settings preview and nothing else, so a
// player who chose fast load/unload still got one piece per arm swing.
func TestFreshBattleSeedsTheTransportPreference(t *testing.T) {
	sess := newSeededBattle(t)
	if got := sess.TransportLeg(); got != session.TransportLegRetail {
		t.Fatalf("fresh battle composed on branch %d, want retail before the seed", got)
	}
	b := &battleSession{sess: sess, shell: &gameShell{transport: settings.DefaultTransportOptions()}}
	b.seedTransportPreference(b.shell.transport)
	modes := pendingTransportModes(sess)
	if len(modes) != 1 || modes[0] != session.TransportLegFast {
		t.Fatalf("pending switches = %v, want one fast switch", modes)
	}
	// The branch is simulation state and part of the checksum, so the seed goes
	// through the command stream: the field itself must not move until the
	// command reaches its boundary, or playback would start on a branch its
	// recording never applied.
	if got := sess.TransportLeg(); got != session.TransportLegRetail {
		t.Fatalf("branch = %d after submission, want retail until the boundary", got)
	}
}

// The retail preference is already the composed branch, so there is nothing to
// submit: a battle that changed nothing must not carry a stray switch in its
// recording.
func TestRetailPreferenceSubmitsNoSwitch(t *testing.T) {
	sess := newSeededBattle(t)
	b := &battleSession{sess: sess, shell: &gameShell{transport: settings.TransportOptions{Mode: settings.TransportRetail}}}
	b.seedTransportPreference(b.shell.transport)
	if modes := pendingTransportModes(sess); len(modes) != 0 {
		t.Fatalf("pending switches = %v, want none", modes)
	}
}

// A restored battle keeps the branch it was saved under, whatever the player
// has chosen since [DESIGN_TRANSPORT_ROUTES §11].
func TestRestoredBattleKeepsItsRecordedBranch(t *testing.T) {
	sess := newSeededBattle(t)
	sess.RestoreTransportLeg(session.TransportLegRetail)
	b := &battleSession{sess: sess, shell: &gameShell{transport: settings.DefaultTransportOptions()}}
	b.seedTransportPreference(b.shell.transport)
	if modes := pendingTransportModes(sess); len(modes) != 0 {
		t.Fatalf("pending switches = %v, want none for a restored battle", modes)
	}
}
