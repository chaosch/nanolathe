package settings

// TransportMode names how a transport route performs a load or unload leg.
//
//   - TransportRetail dispatches the retail `Ground_Pickup` / `Ground_Drop`
//     order and lets the hull's own script do the work, one piece at a time.
//     Radar contact, one hand-off per arm swing: this is the default, and it
//     is the retail behaviour the whole route layer defers to.
//   - TransportDirect -- "fast load/unload" -- gathers every admitted candidate
//     inside the boarding radius in one go on load and sets the whole hold down
//     in one batch on unload, playing the arm animation once per batch as an
//     acknowledgement. It does not skip placement: every piece still passes the
//     same anchored check the retail phase 1 runs.
//
// A carrier whose script declares neither callback cannot run a retail leg at
// all, so it is linked directly whatever this says. That covers the MOD
// transports that drive loading and unloading from their own engine state.
type TransportMode string

const (
	TransportDirect TransportMode = "direct"
	TransportRetail TransportMode = "retail"
)

// TransportOptions is the stored form of those preferences.
//
// Mode is a simulation input: it changes what a tick does, so a save and a
// recording carry it and a restored battle keeps the one it ran under rather
// than the device's current preference. NoRoutes is a command-side preference
// and is read the moment a gesture is made: it decides whether the L/U
// transport gestures produce a route at all. The route layer is this build's
// own addition, not a retail one, so a player who wants stock transport
// behaviour -- hand-issued load and unload only -- can switch it off.
type TransportOptions struct {
	Mode TransportMode `json:"mode"`
	// NoRoutes disables the transport-route gestures. The zero value keeps
	// them on, which is what an older settings file means.
	NoRoutes bool `json:"noRoutes,omitempty"`
}

func DefaultTransportOptions() TransportOptions {
	// The route layer this build adds is the fast leg: a route that picked up
	// and set down one piece per arm swing would take a whole battle to move a
	// column, and a route is drawn to move a column. Retail remains one switch
	// away for a player who wants the hull's own script.
	return TransportOptions{Mode: TransportDirect}
}

// Normalize folds an absent or unknown mode to the default. The default is the
// retail leg: the route layer defers to the hull's own script unless the player
// asks for the fast one.
func (o *TransportOptions) Normalize() {
	switch o.Mode {
	case TransportDirect, TransportRetail:
	default:
		o.Mode = TransportDirect
	}
}

// Direct reports the preference as the dispatcher consumes it: true means the
// fast branch.
//
// The routes switch decides it: a route is the fast leg. The route layer is
// this build's own dispatch -- boxes drawn with L and U, carriers ordered onto
// them, lamps handed out along the boxes' edges -- and it has no retail arm
// swing to fall back on, so a route run with the retail mode selected would be
// a route whose dispatcher is not the one that drew it. With the routes off the
// mode is the player's own again and the retail leg is what they asked for.
func (o TransportOptions) Direct() bool {
	return o.Routes() || o.Mode != TransportRetail
}

// Routes reports whether the transport-route gestures are enabled.
func (o TransportOptions) Routes() bool {
	return !o.NoRoutes
}
