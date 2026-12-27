package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
)

// TestDirectHitFullDamageProjectsUnderModernOnly locks the switch's reach: the
// Modern set takes the battle entry's answer, whose default is on, while Strict
// 3.1 and Community 3.9 keep retail's walk whatever the lobby chose.
func TestDirectHitFullDamageProjectsUnderModernOnly(t *testing.T) {
	cases := []struct {
		name   string
		mode   gameplay.Mode
		answer int8
		want   bool
	}{
		{"modern default", gameplay.Modern, DirectHitFullDefault, true},
		{"modern on", gameplay.Modern, DirectHitFullOn, true},
		{"modern off", gameplay.Modern, DirectHitFullOff, false},
		{"strict keeps retail", gameplay.Strict31, DirectHitFullOn, false},
		{"community keeps retail", gameplay.Community39, DirectHitFullOn, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &Session{DirectHitFull: c.answer}
			if got := s.directHitFullDamage(RuleSetForMode(c.mode)); got != c.want {
				t.Fatalf("%s: projected %v, want %v", c.name, got, c.want)
			}
		})
	}
}
