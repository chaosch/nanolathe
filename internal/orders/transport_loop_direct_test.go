package orders

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// directCommit stands in for the engine commit the loop calls in a direct leg.
// It performs the linkage the way the movement package does: the cargo leaves
// the world walk and joins the carrier's list, and a release writes the site.
type directCommit struct {
	units    map[pool.Handle]*units.Unit
	carrier  *units.Unit
	attached []pool.Handle
	dropped  [][3]numeric.Fixed
	// occupied mirrors the placement blocker: a cell a piece already stands on
	// is refused, exactly as ValidateUnloadSite refuses it against the stamped
	// footprint.
	occupied map[[2]numeric.Fixed]pool.Handle
}

func (d *directCommit) AttachCargo(carrier, cargo pool.Handle) bool {
	c := d.units[cargo]
	if c == nil {
		return false
	}
	d.carrier.Attachment.Cargo = append(d.carrier.Attachment.Cargo, cargo)
	c.Attachment.Carrier = carrier
	d.attached = append(d.attached, cargo)
	return true
}

// CanUnload mirrors the engine's site check: a cell another piece already
// stands on is refused, everything else is offered to the commit.
func (d *directCommit) CanUnload(carrier, cargo pool.Handle, x, z numeric.Fixed) bool {
	if d.units[cargo] == nil {
		return false
	}
	cell := [2]numeric.Fixed{x, z}
	if other, taken := d.occupied[cell]; taken && other != cargo {
		return false
	}
	return true
}

func (d *directCommit) DetachCargo(carrier, cargo pool.Handle, x, z numeric.Fixed) bool {
	c := d.units[cargo]
	if c == nil {
		return false
	}
	cell := [2]numeric.Fixed{x, z}
	if d.occupied == nil {
		d.occupied = map[[2]numeric.Fixed]pool.Handle{}
	}
	if other, taken := d.occupied[cell]; taken && other != cargo {
		return false
	}
	kept := d.carrier.Attachment.Cargo[:0]
	for _, h := range d.carrier.Attachment.Cargo {
		if h != cargo {
			kept = append(kept, h)
		}
	}
	d.carrier.Attachment.Cargo = kept
	c.Attachment.Carrier = 0
	c.X, c.Z = x, z
	d.occupied[cell] = cargo
	d.dropped = append(d.dropped, [3]numeric.Fixed{numeric.Fixed(cargo), x, z})
	return true
}

// directWorld builds a shoreline world: water west of x=100 cells, land east of
// it, and one floating carrier with a hold of two.
func directWorld(pieces ...*units.Unit) (*units.Unit, *directCommit, *QueueBinding) {
	carrier := &units.Unit{
		Handle: 1,
		X:      numeric.Fixed(768 << 16), Z: numeric.Fixed(512 << 16),
		Def: &content.UnitDef{CanLoad: true, TransportCapacity: 2, Floater: true},
	}
	commit := &directCommit{units: map[pool.Handle]*units.Unit{carrier.Handle: carrier}, carrier: carrier}
	for _, p := range pieces {
		commit.units[p.Handle] = p
	}
	b := &QueueBinding{World: NewWorldQueryAdapter(WorldQueryAdapterConfig{
		// The walk callbacks answer scanNext (false) to mean "not this one, keep
		// going", so the visit result never ends this loop: a fixture that
		// stopped on false hid every piece after the first.
		ForEachUnit: func(visit func(pool.Handle, *units.Unit) bool) {
			visit(carrier.Handle, carrier)
			for _, p := range pieces {
				visit(p.Handle, p)
			}
		},
		LookupUnit: func(h pool.Handle) *units.Unit { return commit.units[h] },
		TerrainHeight: func(x, _ numeric.Fixed) (numeric.Fixed, bool) {
			if x < numeric.Fixed(1600<<16) {
				return 0, true
			}
			return numeric.Fixed(50 << 16), true
		},
		SeaLevel:  func() uint8 { return 10 },
		Transport: commit,
	})}
	return carrier, commit, b
}

// TestTransportLoopDirectLinksCargoWithoutSpawningAnOrder: a piece standing at
// the hull goes aboard in the pass, with no pickup record queued at all. The
// retail leg is the one that spawns Ground_Pickup and waits for the arm; a
// direct leg must never leave a record behind, because that wait is what made a
// shore box look like a transport that never loaded.
func TestTransportLoopDirectLinksCargoWithoutSpawningAnOrder(t *testing.T) {
	piece := &units.Unit{
		Handle: 2,
		X:      numeric.Fixed(800 << 16), Z: numeric.Fixed(512 << 16),
		Def: &content.UnitDef{TransportSize: 1, CanMove: true},
	}
	carrier, commit, b := directWorld(piece)
	q := BindQueueBinding(carrier, b)
	n := &Node{ID: Lookup("Transport_Loop"), RetailSubtypeWords32: PackTransportLoopWords(0, 384<<16, 1024<<16, 256<<16, 3200<<16, 384<<16, 1024<<16, 256<<16, nil)}
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	for tick := uint32(1); tick < 10; tick++ {
		if code := transportLoopDirectHandler(carrier, n, pickup, drop, q, tick); code != 2 {
			t.Fatalf("tick %d: handler returned %d, want continue", tick, code)
		}
	}
	if len(commit.attached) != 1 || commit.attached[0] != piece.Handle {
		t.Fatalf("attached %v, want the one piece at the hull", commit.attached)
	}
	if len(q.primary) != 0 {
		t.Fatalf("a direct leg queued %d records; the retail leg is the one that spawns a pickup", len(q.primary))
	}
}

// retailPolicy asks for the hull's own arms.
type retailPolicy struct{}

func (retailPolicy) DirectTransport() bool { return false }

// TestTransportLoopRetailPolicyStillSpawnsThePickup: a player who chose the
// retail handling gets the retail leg, untouched — the direct machine is a
// choice, not a replacement.
func TestTransportLoopRetailPolicyStillSpawnsThePickup(t *testing.T) {
	piece := &units.Unit{
		Handle: 2,
		X:      numeric.Fixed(800 << 16), Z: numeric.Fixed(512 << 16),
		Def: &content.UnitDef{TransportSize: 1, CanMove: true},
	}
	carrier, commit, b := directWorld(piece)
	b.World.TransportPolicy = retailPolicy{}
	q := BindQueueBinding(carrier, b)
	n := &Node{ID: Lookup("Transport_Loop"), RetailSubtypeWords32: PackTransportLoopWords(0, 384<<16, 1024<<16, 256<<16, 3200<<16, 384<<16, 1024<<16, 256<<16, nil)}
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	if transportLoopDirect(b) {
		t.Fatal("the retail policy was read as a direct leg")
	}
	for tick := uint32(1); tick < 4; tick++ {
		if code := transportLoopHandler(carrier, n, 0, tick); code != 2 {
			t.Fatalf("tick %d: handler returned %d", tick, code)
		}
	}
	if len(commit.attached) != 0 {
		t.Fatalf("the direct commit ran under the retail policy: %v", commit.attached)
	}
	if len(q.primary) == 0 {
		t.Fatal("the retail leg spawned no pickup record")
	}
	_ = pickup
	_ = drop
}

// TestTransportLoopDirectDropsEveryPieceInsideTheBox: a loaded hull puts each
// piece on its own cell inside the drop box, and two pieces never share one.
func TestTransportLoopDirectDropsEveryPieceInsideTheBox(t *testing.T) {
	a := &units.Unit{Handle: 2, Def: &content.UnitDef{TransportSize: 1, CanMove: true}}
	c := &units.Unit{Handle: 3, Def: &content.UnitDef{TransportSize: 1, CanMove: true}}
	carrier, commit, b := directWorld(a, c)
	carrier.X, carrier.Z = numeric.Fixed(1640<<16), numeric.Fixed(480<<16) // just offshore
	carrier.Attachment.Cargo = []pool.Handle{a.Handle, c.Handle}
	a.Attachment.Carrier, c.Attachment.Carrier = carrier.Handle, carrier.Handle
	q := BindQueueBinding(carrier, b)
	n := &Node{ID: Lookup("Transport_Loop"), RetailSubtypeWords32: PackTransportLoopWords(0, 384<<16, 1024<<16, 256<<16, 1600<<16, 384<<16, 1024<<16, 256<<16, nil)}
	pickup, drop, ok := transportLoopRects(n)
	if !ok {
		t.Fatal("the record's rectangles did not read back")
	}
	for tick := uint32(1); tick < 80 && len(commit.dropped) < 2; tick++ {
		if code := transportLoopDirectHandler(carrier, n, pickup, drop, q, tick); code != 2 {
			t.Fatalf("tick %d: handler returned %d, want continue", tick, code)
		}
	}
	if len(commit.dropped) != 2 {
		t.Fatalf("dropped %d pieces, want both", len(commit.dropped))
	}
	seen := map[[2]numeric.Fixed]bool{}
	for _, d := range commit.dropped {
		x, z := d[1], d[2]
		if x < drop.X || x > drop.X+drop.W || z < drop.Z || z > drop.Z+drop.H {
			t.Fatalf("piece dropped at (%v,%v), outside the box", x, z)
		}
		if x < numeric.Fixed(1600<<16) {
			t.Fatalf("piece dropped on water at x=%v", x)
		}
		cell := [2]numeric.Fixed{x, z}
		if seen[cell] {
			t.Fatalf("two pieces dropped on the same cell %v", cell)
		}
		seen[cell] = true
	}
	if len(carrier.Attachment.Cargo) != 0 {
		t.Fatalf("the hold still lists %d pieces", len(carrier.Attachment.Cargo))
	}
}
