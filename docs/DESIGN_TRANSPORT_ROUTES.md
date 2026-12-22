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
before any branch runs: `cantbetransported`, carrier `canload`, carried count
against `transportcapacity` (count, not summed size), candidate mover present,
`transportsize` against the movement class footprint width, not airborne, the
ground-carrier water gate, the submerged gate and the landed-float gate.

The route layer adds no gate of its own and no relaxation. It asks the same
`orders.TransportAdmit`, and the load commit still asks the mover, terrain and
placement owners. A candidate the retail engine refuses is refused here.

The boarding distance is the retail one: the range of the first enabled weapon
slot, falling back to the unarmed 16, plus half the carrier's footprint width,
because the distance is measured from the carrier's origin.

## 3. The two transfer branches

One session setting selects the branch. It is presentation-visible, saved with
the battle, and may be switched between jobs but never inside a job:

| Branch | Load | Unload |
|---|---|---|
| Retail (default) | one piece at a time through `VTOL_Pickup` / `Ground_Pickup` | one piece at a time through `VTOL_Unload` / `Ground_Unload` |
| Fast | every admitted candidate inside the boarding radius attaches in the same tick | every carried piece detaches in the same tick |

Retail is the path the carriers already have. Fast does not bypass placement:
the drop anchor of every piece is validated exactly once, by the same anchored
placement check the retail phase-1 uses, and a piece with no legal anchor stays
aboard and the route reports the blockage.

Fast plays the attach/drop animation once per batch as an acknowledgement. A
batch that is still playing never delays the next batch: the animation is
presentation, the transfer already happened.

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

A carrier takes as many pieces as the retail count capacity allows in this
visit, then leaves. It does not wait for a full hold: if the rectangle has
nothing else it can take right now, it goes.

## 5. Unload: disperse

Every piece that leaves a carrier is dispersed, in both branches. Disperse means
the route issues exactly one `Move_Ground` (or the matching water order) per
piece, to a free cell inside the drop rectangle:

1. The route builds one candidate cell set for the batch: every cell of the drop
   rectangle that the anchored placement check accepts for a footprint of this
   size, ordered by distance from the drop anchor, then by cell index.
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

## 9. Lifecycle, persistence, multiplayer

Routes are simulation state. The checkpoint and the save carry the route table,
the member list with allocation sequences, the round-robin cursor and the branch
setting. In-flight jobs and reservations are not saved: a load rebuilds them
from the actual cargo, the queues and the ground.

Creating, deleting a route and assigning members are commands in the command
stream. Every client computes the same dispatch from the same tick and the same
rules, so the same carrier takes the same piece.

Deleting a route stops dispatch only. It does not drop cargo and does not issue
orders to unrelated units.

## 10. Open decisions

- `TODO(question)`: whether the Fast branch relaxes the aerial empty-hold gate
  so one aircraft can take its whole `transportcapacity` in a single batch. The
  accounting gate is a property of the retail load executor, not of admission;
  the Fast branch does not call that executor, so the relaxation is a policy
  choice rather than a rule violation. Retail keeps the gate.
- `TODO(question)`: whether a disperse cell set is computed once per batch or
  refreshed per piece. Per batch is cheaper and deterministic; per piece reacts
  to a unit that drives into the rectangle mid-batch.