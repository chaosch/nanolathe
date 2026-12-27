# Transport routes

A route is a simulation object that owns a load rectangle, a drop rectangle and
a fixed list of carriers. One scheduler per player decides which carrier takes
which piece next; carriers only ever execute one short job at a time.

This design is a Modern rule. Strict 3.1 never creates a route: the command is
refused at admission and no scheduler runs. Community inherits Modern's answer
or refuses it, by the ordinary derivation chain of
[DESIGN_GAMEPLAY_RULES §9](DESIGN_GAMEPLAY_RULES.md#9-extending-the-existing-mechanism).

## 1. What a route is

```
Route {
    ID       uint32                  // never reused within a battle
    Owner    uint8
    Load     Rect                    // 16.16 world units, vertex + size
    Drop     Rect
    Members  []Member                // Member{ Pool.Handle, AllocSeq }
    Cursor   uint32                  // round-robin position among members
}
```

The rectangles live on the route, not in an order's subtype words and not as a
separate decal that a carrier has to match by eight coordinates. Deleting a
route stops dispatch atomically.

`AllocSeq` is the unit allocation sequence number. A pool slot alone is not a
member identity: a freed slot handed to a new unit would otherwise inherit the
old reservation and the old slot in the round-robin.

Not in the first version: multiple stops, arbitrary paths, cargo filters,
per-route priority. The structure leaves room for more stops; none is built.

## 2. Admission is retail, in both branches

Every candidate passes the nine retail gates of
[04 §10.2](../research/retail-executable-spec/04-units-orders-scripts-and-movement.md)
before any branch runs: `cantbetransported`, carrier `canload`, candidate mover
present, `transportsize` against the movement class footprint width, not
airborne, the ground-carrier water gate, the submerged gate and the landed-float
gate.

Retail's third gate -- the carried count against `transportcapacity` -- is not
asked, in either branch, because the count has no meaning on the path either
branch takes. Retail tests it only where the ENGINE performs the attach. A
ground or water carrier never goes that way: `Ground_Pickup` fires the carrier's
`TransportPickup` callback and waits for the SCRIPT to attach through the COB
transport opcode, and that opcode's shared commit tests liveness and ownership
but never a count or a size. The deck is the script's, which is why stock
CORTSHIP authors `transportcapacity=5` and carries seven or eight cormist, and
ARMTSHIP authors 20 and carries seven. `transportmaxunits` / `TransMaxUnits` do
not enter it at all: they have no recovered parser read
([research/formats/fbi.md](../research/formats/fbi.md)).

The one count that does survive is the AIR executor's empty-hold gate: a flying
carrier must present an empty cargo list, so every aircraft is one piece per
trip whatever its record says. That is a gate of the executor, and the Fast
branch keeps it.

The route layer adds no gate of its own and no relaxation. It asks the same
`orders.TransportAdmit`, and the load commit still asks the mover, terrain and
placement owners. A candidate the retail engine refuses is refused here.

The boarding distance is the retail one: the range of the first enabled weapon
slot, falling back to the unarmed 16, plus half the carrier's footprint width,
because the distance is measured from the carrier's origin.

## 3. The two transfer branches

One session setting selects the branch: **Retail is the default**, because the
route layer defers to the hull's own script. The setting is the `Transport` card
on the Gameplay page and the `NROUTES` / `NTRANSPORT` pair in the retail options
menu; both write the same `settings.TransportOptions`. It may be switched
between jobs but never inside a job.

| Branch | Load | Unload |
|---|---|---|
| Retail (default) | one piece at a time through `VTOL_Pickup` / `Ground_Pickup` | one piece at a time through `VTOL_Unload` / `Ground_Unload`, one landing decision per piece |
| Fast | every admitted candidate inside the boarding radius attaches in the same tick | every carried piece detaches in the same tick, one landing decision for the whole batch |

Retail is the path the carriers already have. Fast does not bypass placement:
the drop anchor of every piece is validated by the same anchored placement check
the retail phase 1 uses, and a piece with no legal anchor stays aboard and the
route reports the blockage.

Fast plays the attach/drop animation once per batch as an acknowledgement. A
batch that is still playing never delays the next batch: the animation is
presentation, the transfer already happened.

A battle takes its branch at entry. A freshly started one asks the shell's
`Transport` preference and submits the matching branch command at its first
authoritative boundary, so the card a player set in the menu is the branch the
battle actually runs. The switch travels the command stream rather than the
session field, because the field is simulation state under the unit checksum
(§10): a recording carries the command and playback applies it on the same
tick, where a field written at entry would leave playback on the retail branch
and diverge from the first piece a route moves. A restored battle keeps the
branch its save recorded and never asks the preference (§11). A networked
battle has no agreed carrier for the choice yet, so it composes on the retail
branch until the room configuration carries the branch itself.

## 4. Load: gather

Retail gather is the carrier's own `follow` leg: the piece walks to the carrier,
stopping at the retail arrival radius (0x30 world units) and waiting while the
carrier is still lowering itself to the attach height. Nothing in the route
layer moves the piece.

Fast gather is direct: the candidate is attached where it stands, provided the
carrier is inside the load rectangle. A carrier outside it is given one move
job into the rectangle first, and no candidate is taken while it drives.

Candidate order is nearest-first from the carrier's position, ties broken by
allocation sequence. The promise is a deterministic order, not an optimal one.

A carrier takes as many pieces as its own deck allows in this visit -- a water
or ground carrier one script hand-off at a time, a flying carrier one piece --
then leaves. It does not wait for a full hold: if the rectangle has nothing else
it can take right now, it goes.

A lift is a hand-off, not a write. The dispatcher offers one piece to the
carrier's script, which answers `TransportPickup` (or TA:ESC's
`TransportPickup2` when the script carries both members of that pair) and
performs the attach itself; the dispatcher stamps a deadline, watches the hold
grow, and repeats the offer a bounded number of times before releasing the
piece. Nothing in the dispatcher counts cargo entries -- the deck is the
script's.

An aircraft does not lift from a distance. Retail's VTOL pickup follows the
piece to its position and links it only there [04 §10.2 VTOL_Pickup phase 1],
and the Fast branch keeps that pass while dropping the retail deadlines: the
hull is steered over the piece, and the lift happens once the piece is inside
the arrival radius the flight model itself stops at -- retail's `0x30` world
units, three cells. A cruising hull covers more than a cell between two ticks, so
a tighter ring is a ring it overshoots and has to turn back for; an aircraft that
is already through the pass, inside twice that radius and opening the range
again, takes the piece instead. The mark is locked for the run, so a box of
drifting pieces cannot make the hull pick a new target every tick.

A bank beside the aircraft is freight it has to fly over, not freight it takes in
passing.

## 5. Unload: disperse

Every piece that leaves a carrier is dispersed, in both branches, but the two
branches decide landing cells on different rhythms:

- **Retail**: one piece at a time. The piece is detached, its landing cell is
  chosen from the drop rectangle at that moment, and the next piece is only
  considered after this one has landed. A piece with no cell stays aboard and
  the route reports `No landing cell`.
- **Fast**: a ground or water carrier hands the set-down to its own script, one
  piece at a time, exactly as the retail branch does -- `TransportUnload`, or
  TA:ESC's `TransportDrop2` when the script carries the pair -- and the spot the
  piece appears on is the script's choice, not the dispatcher's. What the
  dispatcher does afterwards is the walk-out: every piece the hold no longer
  carries is sent away from the hull in the tick it lands, so the drop box never
  fills with its own deliveries. A scriptless carrier releases its hold by engine
  instead, one legal cell at a time.

  The dispatch side therefore reads "did the hold shrink", not "did it accept
  my cell": the hold's snapshot is taken at the ask, and the difference between
  the snapshot and the hold is what landed. A script that never detaches is
  retried a bounded number of times; after that the engine releases the rest the
  way it releases a scriptless carrier, rather than leave a full hold at sea.

  A flying carrier still releases by engine: its empty-hold gate means it carries
  one piece per trip, and no stock aircraft script answers an unload callback.

An aircraft releases on the far side from the water, and it releases straight
down. A keel hull is berthed on the water side because that is where it floats;
cargo needs the opposite, so the hull is steered at the lamp run on the drop
box's dry edge rather than at the middle it happens to pass over, and that lamp
must itself stand on land, so a box drawn across the waterline cannot aim the
hull at a wet stop [routeAirDropRamp].

The release happens at the stop, and then straight down. Three things gate it:

- the aircraft is inside the drop rectangle -- a ring around the box is not the
  box, and opening the hold as the hull comes near is the fling this rule exists
  to stop;
- it has arrived at its stop, one cell from the lamp, not merely somewhere over
  the box. The stop is the lamp farthest from the water, not the one nearest the
  hull: a box drawn on a coast has lamps a cell or two from the sea, and parking
  there is parking in the surf. Shore distance is scanned on the plot grid -- the
  same wet-cell test the release uses -- and the hull only breaks a tie. Off the
  plot is not water, or every stop in an inland box would drift to the middle of
  the map [routeShoreDistance, routeShoreWindow]. The stop is then fixed on the
  first ask and kept, like a berth: asking for "the nearest dry lamp" every tick
  answered with a different lamp as the hull crossed, and a lamp run pitched at
  two berths puts one inside the arrival radius of every cell in a small box
  [routeAirStops];
- the piece goes down under the fuselage, in the cell the hull is over, so it
  appears exactly where the player is watching the aircraft. That cell is not
  footprint-tested -- the hull is standing on it and its own footprint would
  refuse every one -- and when it is wet (a lamp sits inset from the rim, so a
  corner of a wet cell can be under a hovering hull) the piece is set down on the
  stop itself, one cell away at most [routeDropSpot, routeOverAirStop,
  routeWetCell].

There is no fallback that reaches for a cell away from the hull: a hull that has
not arrived holds its cargo and flies on.


The hand-over is marked at the piece's feet. The fast leg links and releases in
a single tick with no arm swing to show for it, so every lift and every set-down
admits one retail effect entry: the burst a piece disappears into, and the one
it appears out of. The attach rewrites the piece's position onto the hull in
place, so the lift burst is aimed at the cell the piece stood on before the
call rather than under the hull it now rides; the release burst stands on the
cell the piece was set down on. Both go through the same fixed-pool admission
debris impacts use, so their frame holds are read from compiled content and no
duration is authored here [routeTransportBurst, routeTransportLoadBurstArt,
routeTransportDropBurstArt].

The entry names are the small ones on purpose. In `anims/fx.gaf` the
death-sized candidates dwarf a piece: `alfboom2` spans 126x53 pixels and
`alfboom1` 123x49, against 19x19 for `Explode5` and 31x18 for `Explode4`. An
artifact wider than the piece it is meant to reveal hides the hand-over instead
of showing it, so both directions default to `Explode5`, and the two constants
are the only place a mod or a player-side trial changes them.


### Stops are lamps

A berth is not a second set of coordinates computed from the box: it is a lamp.

The skin paints a run along each edge, inset from the rim by half a lamp plus the
gap: both ends always get a lamp -- that is what puts one in each corner -- and
the rest is spread evenly between them at a pitch of two berths. That run lives
in `frame.RouteLampRun`, and the dispatcher asks the same function with the same
inset and pitch (`routeSideLampSpots`), so the spot a carrier parks on is the lamp
a player sees. A lone carrier takes the lamp nearest the middle of its edge; an
edge too short for a second step offers only its two corners.

The rail, the classification by medium and the even share of a side between
classes still decide *which* edge a hull works; they no longer decide where along
it the hull stands.

Disperse means the route issues exactly one `Move_Ground` (or the matching
water order) per piece, to a free cell inside the drop rectangle:

1. The cell set is every cell of the drop rectangle that the anchored placement
   check accepts for a footprint of this size, ordered by distance from the drop
   anchor, then by cell index.
2. Each piece takes the first cell in that order that is still free, and the
   route marks it taken for the rest of the batch.
3. The move carries a normal arrival radius. The route does not track the piece
   afterwards, does not re-order it, and does not own it again.
4. No free cell in the rectangle means the piece stays where it landed and the
   route reports `No landing cell`. The route never widens the rectangle and
   never drops a piece outside it.

This is the one place where the route gives a piece an order. The order is a
single move inside the drop rectangle, and it is what makes unload mean
something: a hold that empties into a clump is not an unload.

## 6. Route states

`Idle`, `Loading`, `Hauling`, `Unloading`, `Dispersing`, and the blocked states
`No cargo`, `No landing cell`, `No carrier`, `No path`. A blocked route keeps
its members and its reservations' identities, retries on the next wakeup and
shows the reason to the player. There is no timeout that turns a blockage into
success and no timer that decides a leg is finished.

Timers may only decide when to look again. A unit arriving is an event, not a
deadline.

## 7. Scheduling

Each player runs one dispatch pass per tick, before the order pump, over routes
in ascending ID and members in slot order. A pass for a live route performs at
most one spatial query per question: the nearest admitted candidate in the load
rectangle, the nearest free landing cell in the drop rectangle, the nearest idle
member. No carrier scans the world.

Reservations are one table owned by the dispatcher: which candidate is claimed
by which route, which landing cell is taken by which job. Overlapping load
rectangles share candidates by round-robin across routes, not by ID order
starvation.

A route sleeps unless something that can change its answer happens: a command
changes its members or rectangles, a job ends, a member dies or changes owner, a
piece is attached or detached, or the round-robin probe interval elapses. The
work per tick grows with awake routes and working carriers, not with the number
of units in the battle.

## 8. Jobs

A job is `{ route ID, job ID, kind, subject }`. Kinds are `Load one`,
`Unload one`, `Gather batch`, `Drop batch`, `Disperse batch`. The job carries no
rectangle, no candidate list and no per-leg timer; the carrier reads those from
the route.

A player order given to a member directly removes it from the route; cargo
already aboard stays aboard. Automatic combat orders do not: the member is
skipped until it is idle again.

## 9. Multiplayer and alliance visibility

Creating, deleting a route, moving its rectangles and assigning members are
commands in the command stream. Every client computes the same dispatch from the
same tick and the same rules, so the same carrier takes the same piece.

Routes are **visible to the owner's alliance**: the published frame carries a
read-only view of every route an ally can see, derived from the route table. The
view is presentation state: no checksum addresses it and no phase reads it back.

Routes are **not shared for use** in the first version. Only the owner assigns
members, and only the owner moves or deletes a route; an ally sees the boxes and
the state of the traffic but cannot put its own carrier on them. Handing a route
to an ally is a later rule, not a flag to be guessed at now.

Deleting a route stops dispatch only. It does not drop cargo and does not issue
orders to unrelated units.

## 10. Determinism

The four properties below are a hard requirement, not a tuning target.

**Simulation state.** The route table lives in the session, beside the unit
pool. A client holds a copy only as the published read-only view. Every mutation
enters through a command bound to a tick, applied before the dispatch pass.

**Order.** Routes are visited by ascending ID, members by ascending slot. No
`map` iteration decides who is dispatched, no allocation order leaks into a
comparison, and no tie is broken by a pointer or an address. Ties are broken by
`AllocSeq` or by cell index.

**Arithmetic.** Positions, extents and distance comparisons are 16.16 fixed
point and integers. Nearest-candidate and nearest-cell comparisons use squared
fixed-point distance, never `float64` and never a fused multiply-add: the
authoritative-arithmetic guard of `internal/architecture` covers this path.

**Time and entropy.** Ticks only. No wall clock, no frame delta, no random draw:
the scheduler is deterministic by construction, and a probe interval is counted
in ticks, never in milliseconds.

## 11. Persistence and recordings

A route table is simulation state and `RouteTable.Words` already serialises
everything the dispatcher reads: the ID counter, each route's ID, owner, both
rectangles, the member list with allocation sequences and the round-robin
cursor. The branch setting is saved and restored through the existing
`transportLeg` field.

A retail bank has nowhere to put a record the shipping game does not know, so
the table travels in the save's sidecar as `routes`, raw JSON the save package
does not interpret (`session.RecordTransportRoutes`,
`session.SidecarTransportRoutes`). The record is the identity counter and, per
route, its identity, owner, both rectangles as the four 16.16 words, the
round-robin cursor and the member list with pool slot and allocation sequence.
Like `transportLeg` it leaves the sidecar schema alone: a build that does not
know the record restores the battle without its boxes, which is exactly what a
save written before routes were persisted does, and every carrier waits for the
player to draw them again.

A restored member is the handle the restore handed back: the retail reader
reserves each saved record's own slot and allocates the body into it, so the
slot a route names is the slot the bank restores. A member whose slot did not
come back, whose owner changed or whose allocation sequence no longer matches is
dropped, and the route keeps its boxes for the hulls that did come back. The
berths are locked right after the table is rebuilt and before the first dispatch
tick, so every hull parks on the lamp it stood on when the save was written.

The checkpoint writer and the authoritative checksum still do not call `Words`.
The table is built only from the deterministic command stream, so two clients
agree on it and a replay still reaches the same assignment; what the checksum
does not cover is a restored battle's table, which both seats of a continued
session rebuild from the same sidecar.

In-flight jobs and reservations are not saved. A load rebuilds them from the
actual cargo, the queues and the ground, so a restored battle never resumes on a
stale deadline.

A recording stores the command stream and the seed, and the branch setting in
its header. Playback re-runs the dispatch and reaches the same assignment; it
never replays a recorded result. A restored or replayed battle reads the branch
from its own save or recording, never from the device's current preference. A
file written before the field existed reads as Retail, which is the default.

## 12. Open decisions

- Settled: the Fast branch keeps the aerial empty-hold gate. A flying carrier is
  one piece per trip in both branches; the count gate it used to answer was the
  retail executor's, not a capacity rule, and is gone from both.