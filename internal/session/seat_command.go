package session

import (
	"github.com/nanolathe-gg/nanolathe/internal/economy"
	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// The explicit seat-command value of docs/DESIGN_MULTIPLAYER.md §7.4.4. These
// are Nanolathe protocol types, not retail records: the kind numbers, field
// widths and bounds are the §7.4.1–§7.4.2 tables, and the session applies a
// stamped value at phase 1 through the same payload implementation the local
// adapter (EnqueueHumanCommand) reaches. The wire codec is
// seat_command_codec.go; nothing here encodes or decodes bytes.

// CommandContext is the admitted session's decoding and authorization
// context. The session's admitted kind chooses it; no caller and no payload
// can (§7.4.1, §7.4.4).
type CommandContext uint8

// The two contexts of every command schema version. The numbers are protocol
// constants.
const (
	OnlineCommand      CommandContext = 1
	SinglePlayerReplay CommandContext = 2
)

// SeatCommandKind is a command's kind byte. Every number is written out
// rather than derived from iota or Go layout, because the numbers are a wire
// schema (§7.4.2). Numbers 1..34, 46 and 255 match HumanCommandKind for
// recognition; a test locks that, nothing derives one from the other.
type SeatCommandKind uint8

// The kind numbers of §7.4.2. Every unlisted number is invalid.
const (
	SeatSelectionReplace   SeatCommandKind = 1  // L
	SeatSelectionToggle    SeatCommandKind = 2  // L
	SeatSelectionClear     SeatCommandKind = 3  // L
	SeatOrder              SeatCommandKind = 4  // S
	SeatStop               SeatCommandKind = 5  // S
	SeatActivation         SeatCommandKind = 6  // S
	SeatMobileBuild        SeatCommandKind = 7  // D: known-site admission needs M5
	SeatFactoryBuild       SeatCommandKind = 8  // S
	SeatCancelProduction   SeatCommandKind = 9  // S
	SeatStockpile          SeatCommandKind = 10 // S
	SeatBuildPage          SeatCommandKind = 11 // L
	SeatGroupAssign        SeatCommandKind = 12 // S
	SeatGroupRecall        SeatCommandKind = 13 // L
	SeatStance             SeatCommandKind = 14 // S
	SeatCloak              SeatCommandKind = 15 // S
	SeatSelfDestruct       SeatCommandKind = 16 // S
	SeatNoShake            SeatCommandKind = 17 // R
	SeatATM                SeatCommandKind = 18 // S, cheat
	SeatSetResource        SeatCommandKind = 19 // S, cheat
	SeatSetLogo            SeatCommandKind = 20 // R
	SeatView               SeatCommandKind = 21 // D, cheat
	SeatGive               SeatCommandKind = 22 // S; cheat for any amount but a positive whole one
	SeatMakeSelectable     SeatCommandKind = 23 // S, cheat
	SeatVisibility         SeatCommandKind = 24 // D, cheat
	SeatDoubleShot         SeatCommandKind = 25 // D, cheat
	SeatHalfShot           SeatCommandKind = 26 // D, cheat
	SeatMeteor             SeatCommandKind = 27 // S, cheat
	SeatBigBrother         SeatCommandKind = 28 // L
	SeatShiftState         SeatCommandKind = 29 // L
	SeatCancelQueuedMove   SeatCommandKind = 30 // S
	SeatSpawn              SeatCommandKind = 31 // S, cheat
	SeatBuilderOptions     SeatCommandKind = 32 // S
	SeatCommunityOrderDrag SeatCommandKind = 33 // D: known-site admission needs M5
	SeatCommunityKickout   SeatCommandKind = 34 // S
	SeatShareMetal         SeatCommandKind = 35 // D, online, schema 2
	SeatShareEnergy        SeatCommandKind = 36 // D, online, schema 2
	SeatShareMapping       SeatCommandKind = 37 // D, online, schema 2
	SeatShareRadar         SeatCommandKind = 38 // D, online, schema 2
	SeatShareAll           SeatCommandKind = 39 // D, online, schema 2
	SeatSetShareMetal      SeatCommandKind = 40 // D, online, schema 2
	SeatSetShareEnergy     SeatCommandKind = 41 // D, online, schema 2
	SeatShareGift          SeatCommandKind = 42 // D, online, schema 2
	SeatDeclareAlliance    SeatCommandKind = 43 // D, online, schema 2
	SeatSharedVictory      SeatCommandKind = 44 // D, online, schema 2
	SeatShootAll           SeatCommandKind = 45 // D, cheat, reserved: no payload
	SeatDeveloperSpawn     SeatCommandKind = 46 // R: authorized local developer submission
	SeatEconomyActivity    SeatCommandKind = 47 // S, Modern, schema 3
	SeatInk                SeatCommandKind = 48 // D, online, schema 4
	SeatInkErase           SeatCommandKind = 49 // D, online, schema 4
	SeatInkText            SeatCommandKind = 50 // D, online, schema 4
	// SeatTransportRoute is the transport route command: one operation on the
	// load/drop rectangle pair a seat's carriers shuttle between. 51 is the
	// transport number this build reserved for it.
	SeatTransportRoute SeatCommandKind = 51 // D, online
	// SeatTransportOptions is the live transport leg switch: one seat changes
	// whether load and unload run the retail retail leg or the fast one. It
	// rides the command stream because it changes what a tick does, so every
	// seat applies the same value on the same tick [DESIGN_TRANSPORT_ROUTES §3].
	SeatTransportOptions SeatCommandKind = 52 // D, online
	SeatGameplay         SeatCommandKind = 255
)

// CommandPosition is a captured world click: the point, the Interface Type
// polarity that selects the contextual resolution branch (0 left, 1 right)
// and whether the click named a feature (§7.4.1 `position`). HasFeature is
// captured intent, not a claim that the feature exists or is visible.
type CommandPosition struct {
	X, Y, Z       numeric.Fixed
	InterfaceType uint8
	HasFeature    bool
}

// CommandPoint is a plain world point (§7.4.1 `point`).
type CommandPoint struct {
	X, Y, Z numeric.Fixed
}

// CommandTarget is one area-list entry: a nullable unit target, which may
// belong to any player, and its captured position (§7.4.1).
type CommandTarget struct {
	Target   pool.UnitRef
	Position CommandPosition
}

// OrderPayload is kind 4. Ordinary-order actors are a set in ascending handle
// order; an area order keeps its actors' and its entries' captured order
// (§7.4.3).
type OrderPayload struct {
	Actors           []pool.UnitRef
	Code             uint8
	Target           pool.UnitRef
	Position         CommandPosition
	Queued           bool
	AssignedPosition bool
	TrackQueuedMove  bool
	Targets          []CommandTarget
}

// StopPayload is kind 5.
type StopPayload struct {
	Actors []pool.UnitRef
}

// ActivationPayload is kind 6.
type ActivationPayload struct {
	Unit     pool.UnitRef
	Activate bool
	Queued   bool
}

// MobileBuildPayload is kind 7. Position.Y is the site height the sender
// computed; an online receiver must derive and check it (§7.4.3), which is
// M5's known-site work.
type MobileBuildPayload struct {
	Builder    pool.UnitRef
	Product    string
	Position   CommandPoint
	Facing     uint8
	Queued     bool
	AppendOnly bool
}

// FactoryBuildPayload is kind 8.
type FactoryBuildPayload struct {
	Builder pool.UnitRef
	Product string
	Count   int32
}

// CancelProductionPayload is kind 9.
type CancelProductionPayload struct {
	Unit pool.UnitRef
}

// StockpilePayload is kind 10.
type StockpilePayload struct {
	Unit  pool.UnitRef
	Count int32
}

// GroupAssignPayload is kind 12: the group's complete new membership among
// the issuer's units, the empty set included (§7.1, §7.4.3).
type GroupAssignPayload struct {
	Group   uint8
	Members []pool.UnitRef
}

// StancePayload is kind 14.
type StancePayload struct {
	Actors []pool.UnitRef
	Fire   bool
	Value  uint8
}

// CloakPayload is kind 15.
type CloakPayload struct {
	Actors []pool.UnitRef
	Cloak  bool
}

// SelfDestructPayload is kind 16.
type SelfDestructPayload struct {
	Actors []pool.UnitRef
	Queued bool
}

// SetResourcePayload is kind 19. Player is the single-player replay field;
// online it must be zero and the issuing seat's own stock is written.
type SetResourcePayload struct {
	Player   uint8
	Resource economy.Res
	Amount   float32
}

// SetLogoPayload is kind 20, a single-player replay record.
type SetLogoPayload struct {
	Player uint8
	Logo   uint8
}

// ViewPayload is kind 21.
type ViewPayload struct {
	Player uint8
}

// GivePayload is kind 22. Player is the recipient; the source is the issuing
// seat online and the own/controlling slot at drain time in single-player
// [07 R-CAM-01 §6].
type GivePayload struct {
	Player   uint8
	Resource economy.Res
	Amount   float32
}

// VisibilityPayload is kind 24.
type VisibilityPayload struct {
	ToggleMask uint8
	ClearMask  uint8
}

// MeteorPayload is kind 27.
type MeteorPayload struct {
	ArgumentPresent bool
	Enabled         bool
}

// CancelQueuedMovePayload is kind 30. Sequence is the stream position the
// tracked move's receipt reported, never an unacknowledged local sequence
// (§7.4.4).
type CancelQueuedMovePayload struct {
	Sequence uint64
	Actors   []pool.UnitRef
}

// SpawnPayload is kind 31.
type SpawnPayload struct {
	Unit     string
	Position CommandPoint
	// Facing is the structure facing the producer's placement ghost showed.
	// FacingPresent says whether this payload carries it: command schema
	// versions before 6 have no facing byte, so a payload written there
	// decodes with FacingPresent false and re-encodes to the same bytes.
	Facing        uint8
	FacingPresent bool
}

// BuilderOptionsPayload is kind 32. Owner is the single-player replay field;
// online it must be zero and the issuing seat's options change.
type BuilderOptionsPayload struct {
	Owner  uint8
	Guard  [3]uint8
	Patrol [3]uint8
}

// CommunityOrderDragPayload is kind 33: the committed queue receipt, with an
// allocation reference in place of the publication identity, and the new
// destination.
type CommunityOrderDragPayload struct {
	Unit         pool.UnitRef
	Index        uint16
	DescriptorID int32
	CreationTick uint32
	Target       pool.UnitRef
	Goal         CommandPoint
	BuildProduct string
	BuildFacing  uint8
	Destination  CommandPoint
}

// CommunityKickoutPayload is kind 34.
type CommunityKickoutPayload struct {
	Unit        pool.UnitRef
	Destination CommandPoint
}

// The sharing and alliance payloads, kinds 35..44, exist from command schema
// version 2 and only in the online context: retail's share commands, SHARE
// screen and Allies window act only in a networked session [07 R-CAM-01 §6]
// [05 R-SHARE-01 §5], so they have no single-player replay form (§7.4.2).
// Each acts on the issuing seat. Their admission and application are the
// receiver's (seat_command_apply.go).
//
// Design reading, a Nanolathe wire choice: retail's option commands flip a
// bit [05 R-SHARE-01 §3] and its ally click flips a declaration
// [05 R-SHARE-01 §1]; the wire carries the value the sender's flip produces
// from the state it shows, so a repeated or delayed press sets that value
// again rather than flipping twice. The applied effect is retail's toggle.

// ShareMetalPayload is kind 35, `+ShareMetal`: the issuing seat's
// share-metal option set to On.
type ShareMetalPayload struct {
	On bool
}

// ShareEnergyPayload is kind 36, `+ShareEnergy`.
type ShareEnergyPayload struct {
	On bool
}

// ShareMappingPayload is kind 37, `+ShareMapping`.
type ShareMappingPayload struct {
	On bool
}

// ShareRadarPayload is kind 38, `+ShareRadar`.
type ShareRadarPayload struct {
	On bool
}

// ShareAllPayload is kind 39. Retail's `+ShareAll` is the four toggles in
// sequence, each flipping its own option [07 R-CAM-01 §6], so its explicit
// form carries each option's new value rather than one value for all four.
type ShareAllPayload struct {
	Metal, Energy, Mapping, Radar bool
}

// SetShareMetalPayload is kind 40, `+SetShareMetal n`: the typed integer
// [07 R-CAM-01 §6]. Its conversion and the storage-capacity substitution are
// the applier's.
type SetShareMetalPayload struct {
	Amount int32
}

// SetShareEnergyPayload is kind 41, `+SetShareEnergy n`.
type SetShareEnergyPayload struct {
	Amount int32
}

// ShareGiftPayload is kind 42, one confirmation of the SHARE screen
// [05 R-SHARE-01 §5]: the target seat; the metal and energy amounts its
// sliders read back through truncation to a whole signed 32-bit number, zero
// meaning none; the issuer's units to transfer, empty when the units box is
// unchecked or nothing is selected; and the map-information box. Whether a
// negative amount is admitted is the receiver's question (§15 Q8).
//
// The gift visits the units in ascending unit-identifier order, the order
// retail's gather walks the giver's slice [05 R-SHARE-01 §5]; the capture
// sends the selection in that order (CaptureOnlineCommand), so it decides
// which units transfer when the target's slice fills.
type ShareGiftPayload struct {
	Target  uint8
	Metal   int32
	Energy  int32
	Actors  []pool.UnitRef
	MapInfo bool
}

// DeclareAlliancePayload is kind 43, an Allies-window ally click
// [07 R-FE-01 §7]: the issuing seat's declaration toward Target set to Value
// [05 R-SHARE-01 §1].
type DeclareAlliancePayload struct {
	Target uint8
	Value  bool
}

// SharedVictoryPayload is kind 44, the Allies window's OK writing its
// VICTORY box into the issuing seat's shared-victory bit [07 R-FE-01 §7].
type SharedVictoryPayload struct {
	On bool
}

// DeveloperSpawnPayload is kind 46, a single-player replay record. Pattern
// is a canonical key with '*'/'?' interpreted by the retail default handler.
// Owner is the typed integer's low byte, including values the allocator refuses.
type DeveloperSpawnPayload struct {
	Pattern  string
	Owner    uint8
	Position CommandPoint
}

// EconomyActivityPayload is kind 47: the issuer's activity and pause intent.
// It names no resource, unit or player and needs no cheat permission.
type EconomyActivityPayload struct {
	Activity economy.Activity
	Pause    bool
}

// InkPayload is kind 48: one map annotation an allied seat sees on the world
// and on the radar. Mode picks how the points join (inkStroke, inkLine,
// inkRect, inkDot); the colour and the alliance filter are presentation, so
// neither is a payload field. Points are world positions in drawing order and
// a dot carries exactly one.
type InkPayload struct {
	Mode   uint8
	Points []CommandPoint
}

// InkTextPayload is kind 50: one short UTF-8 label anchored at a single world
// point. It shares the layer, the visibility and the identity space with the
// drawn annotations, so an eraser names it the same way.
type InkTextPayload struct {
	Point CommandPoint
	Text  string
}

// The operations of kind 51. They are wire numbers and never reused: a later
// operation takes the next number, so an old recording cannot be read as a new
// operation.
const (
	// TransportRouteAdd creates a route and answers with the identity the
	// session assigned. Load and Drop are the two rectangles; RouteID, Handle
	// and AllocSeq are zero.
	TransportRouteAdd uint8 = 0
	// TransportRouteRemove deletes the route named by RouteID. Nothing else is
	// read: deleting a route stops its dispatch and touches no cargo.
	TransportRouteRemove uint8 = 1
	// TransportRouteMove replaces both rectangles of the route named by
	// RouteID. Load and Drop are both required: a single-rectangle edit would
	// be a second operation with its own meaning.
	TransportRouteMove uint8 = 2
	// TransportRouteAssign puts one carrier on the route. Handle and AllocSeq
	// name the unit; the allocation sequence is what tells a recycled pool slot
	// apart from the unit that used to hold it.
	TransportRouteAssign uint8 = 3
	// TransportRouteUnassign removes one carrier, matched by Handle and
	// AllocSeq exactly.
	TransportRouteUnassign uint8 = 4
	// TransportRouteHandLoad and TransportRouteHandDrop are the hand-drawn box:
	// the selected carrier travels to the rectangle in Load, lifts what stands
	// in it -- or sets its whole hold down in it -- once, and the job ends
	// there. One carrier, one command: a selection of three hulls is three
	// commands on the same tick, each with its own rectangle and its own
	// carrier. Route is zero, so a hand box never touches the route table and
	// never carries a berth or a lamp.
	TransportRouteHandLoad uint8 = 5
	TransportRouteHandDrop uint8 = 6
)

// TransportRoutePayload is kind 51: one transport route operation. The four
// rectangle slots are x, z, width, height in world units, the same four numbers
// the route table stores. Fields an operation does not read must be zero, so no
// value can be silently discarded.
type TransportRoutePayload struct {
	Op       uint8
	Owner    uint8
	RouteID  uint32
	Load     [4]numeric.Fixed
	Drop     [4]numeric.Fixed
	Handle   uint16
	AllocSeq uint64
}

// TransportOptionsPayload is kind 52: the transport leg branch. Mode is 0 for
// the retail leg and 1 for the fast one; nothing else is carried, because the
// rest of the route layer is already in the table.
type TransportOptionsPayload struct {
	Mode uint8
}

// The two leg branches of kind 52. They are wire numbers, not the settings
// file's strings, so a recording does not depend on a preference file.
const (
	TransportLegRetail uint8 = 0
	TransportLegFast   uint8 = 1
)

// The ink modes of kind 48. They are wire numbers.
const (
	InkStroke uint8 = 1 // freehand polyline
	InkLine   uint8 = 2 // one straight segment between the first and last point
	InkRect   uint8 = 3 // an axis-aligned world rectangle, first point to opposite corner
	InkDot    uint8 = 4 // one filled dot at the single point
	InkCircle uint8 = 5 // a circle: the first point is the centre, the second sets the radius
	InkText   uint8 = 6 // a short label anchored at the single point, carried in Text
)

// InkErasePayload is kind 49: one annotation removed from the shared layer,
// named by its owner and that owner's stroke identity. A seat erases its own
// strokes and its allies'.
type InkErasePayload struct {
	Owner uint8
	ID    uint32
}

// GameplayPayload is kind 255, a single-player replay record; online it is
// lobby-only.
type GameplayPayload struct {
	Mode gameplay.Mode
}

// SeatCommand is the tagged seat-command value. Kind selects one payload
// record; every other record must be zero, so no field can be silently
// discarded (§7.4.4). Fieldless kinds have no record.
type SeatCommand struct {
	Kind               SeatCommandKind
	Order              OrderPayload
	Stop               StopPayload
	Activation         ActivationPayload
	MobileBuild        MobileBuildPayload
	FactoryBuild       FactoryBuildPayload
	CancelProduction   CancelProductionPayload
	Stockpile          StockpilePayload
	GroupAssign        GroupAssignPayload
	Stance             StancePayload
	Cloak              CloakPayload
	SelfDestruct       SelfDestructPayload
	SetResource        SetResourcePayload
	SetLogo            SetLogoPayload
	View               ViewPayload
	Give               GivePayload
	Visibility         VisibilityPayload
	Meteor             MeteorPayload
	CancelQueuedMove   CancelQueuedMovePayload
	Spawn              SpawnPayload
	DeveloperSpawn     DeveloperSpawnPayload
	BuilderOptions     BuilderOptionsPayload
	CommunityOrderDrag CommunityOrderDragPayload
	CommunityKickout   CommunityKickoutPayload
	ShareMetal         ShareMetalPayload
	ShareEnergy        ShareEnergyPayload
	ShareMapping       ShareMappingPayload
	ShareRadar         ShareRadarPayload
	ShareAll           ShareAllPayload
	SetShareMetal      SetShareMetalPayload
	SetShareEnergy     SetShareEnergyPayload
	ShareGift          ShareGiftPayload
	DeclareAlliance    DeclareAlliancePayload
	SharedVictory      SharedVictoryPayload
	Gameplay           GameplayPayload
	EconomyActivity    EconomyActivityPayload
	Ink                InkPayload
	InkErase           InkErasePayload
	InkText            InkTextPayload
	TransportRoute     TransportRoutePayload
	TransportOptions   TransportOptionsPayload
}

// clone deep-copies the variable payload storage, so a caller may reuse its
// slices after EnqueueSeatCommand returns.
func (c SeatCommand) clone() SeatCommand {
	c.Order.Actors = cloneRefs(c.Order.Actors)
	if c.Order.Targets != nil {
		c.Order.Targets = append([]CommandTarget(nil), c.Order.Targets...)
	}
	c.Stop.Actors = cloneRefs(c.Stop.Actors)
	c.GroupAssign.Members = cloneRefs(c.GroupAssign.Members)
	c.Stance.Actors = cloneRefs(c.Stance.Actors)
	c.Cloak.Actors = cloneRefs(c.Cloak.Actors)
	c.SelfDestruct.Actors = cloneRefs(c.SelfDestruct.Actors)
	c.CancelQueuedMove.Actors = cloneRefs(c.CancelQueuedMove.Actors)
	c.ShareGift.Actors = cloneRefs(c.ShareGift.Actors)
	if c.Ink.Points != nil {
		c.Ink.Points = append([]CommandPoint(nil), c.Ink.Points...)
	}
	return c
}

func cloneRefs(in []pool.UnitRef) []pool.UnitRef {
	if in == nil {
		return nil
	}
	return append([]pool.UnitRef(nil), in...)
}

// CommandStamp is the stream metadata the stream driver supplies beside a
// payload: the issuing seat, the tick the entry is bound to and its stream
// position (§4.2, §7.4.4). A payload never carries it.
type CommandStamp struct {
	Seat     uint8
	Tick     uint32
	Position uint64
}

// CommandOutcome is what phase 1 did with an admitted entry.
type CommandOutcome uint8

// The receipt outcomes of §7.4.3. A receipt does not claim that every actor
// achieved the requested order.
const (
	// CommandApplied: the entry was authorized and dispatched to the owning
	// gameplay services, which kept their own partial-work semantics.
	CommandApplied CommandOutcome = 1
	// CommandNoOp: the entry was authorized but its actors or explicit target
	// had gone stale, or its queue receipt had changed, so nothing was done.
	CommandNoOp CommandOutcome = 2
	// CommandRejected: the entry failed schema, role, permission, gameplay
	// availability or actor authorization before any mutation.
	CommandRejected CommandOutcome = 3
)

// CommandReceipt reports one stream entry's outcome. Diagnostic names the
// rejection, in the project's diagnostic shape, and is empty otherwise; it
// is presentation data, drained outside the tick, and is not part of the
// §7.4.4 contract's identity.
type CommandReceipt struct {
	Stamp      CommandStamp
	Outcome    CommandOutcome
	Diagnostic string
}

// seatQueued is one stamped entry riding the session's single input queue
// (pendingHuman), so stamped and local entries share one order and one drain.
// It is immutable once queued.
type seatQueued struct {
	stamp   CommandStamp
	command SeatCommand
	context CommandContext
}

// seatCommandState is the session's seat-command boundary state
// (DESIGN_MULTIPLAYER §7.4.4). lastPosition and receipts are guarded by
// Session.humanMu, because the host enqueues and drains outside the tick.
// online is written once, before the battle's first tick, and only read
// after. removed, issuer and issuing are phase-1 state on the simulation
// goroutine.
type seatCommandState struct {
	// online holds the admitted configuration's command-relevant fields when
	// the session runs the online context; nil is a single-player session,
	// whose context is SinglePlayerReplay.
	online *onlineCommandConfig
	// lastPosition is the highest stream position accepted so far, across
	// every seat. The stream is one append-only sequence (§4.2), so a later
	// entry of any seat must carry a higher position; gaps are legal.
	lastPosition uint64
	// receipts are phase-1 outcomes awaiting DrainCommandReceipts.
	receipts []CommandReceipt
	// removed marks a finally removed seat (§11.1). The relay-authored event
	// that sets it is M6's; until then only the unexported setter does.
	removed [10]bool
	// issuer is the seat the command being applied acts for; issuing is set
	// only while phase 1 applies one. Session.humanUnit admits units of this
	// seat — the entry's seat, never a viewer (§7.2).
	issuer  uint8
	issuing bool
	// replay is the single-player replay recorder that observes this boundary
	// and the presentation perspective of a playback (replay.go).
	replay replayState
}

// onlineCommandConfig is the part of an admitted EffectiveMatchConfig the
// receiver authorizes against (§8.6 fields 4, 6 and 13).
type onlineCommandConfig struct {
	roles         []MatchRole
	unitLimit     uint16
	cheatsAllowed bool
}
