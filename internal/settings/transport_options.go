package settings

// TransportMode names how the transport loop performs a load or unload leg.
//
//   - TransportDirect links and releases the cargo itself. The piece goes
//     aboard or comes off at once, with no arm animation. This is the default.
//   - TransportRetail dispatches the retail `Ground_Pickup` / `Ground_Drop`
//     order and lets the hull's own script do the work, one piece at a time.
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
// Mode is a simulation input and is read at battle entry (see
// TransportMode). NoRoutes is a command-side preference and is read the
// moment a gesture is made: it decides whether the L/U transport gestures
// produce a route at all. The route layer is this build's own addition, not a
// retail one, so a player who wants stock transport behaviour -- hand-issued
// load and unload only -- can switch it off without losing the direct leg.
type TransportOptions struct {
	Mode TransportMode `json:"mode"`
	// NoRoutes disables the transport-route gestures. The zero value keeps
	// them on, which is what an older settings file means.
	NoRoutes bool `json:"noRoutes,omitempty"`
}

func DefaultTransportOptions() TransportOptions {
	return TransportOptions{Mode: TransportDirect}
}

// Normalize folds an absent or unknown mode to the default. The default is the
// direct leg: it is what every route wants unless the player asks for the
// retail animation.
func (o *TransportOptions) Normalize() {
	switch o.Mode {
	case TransportDirect, TransportRetail:
	default:
		o.Mode = TransportDirect
	}
}

// Direct reports the preference as the loop consumes it.
func (o TransportOptions) Direct() bool {
	return o.Mode != TransportRetail
}

// Routes reports whether the transport-route gestures are enabled.
func (o TransportOptions) Routes() bool {
	return !o.NoRoutes
}
