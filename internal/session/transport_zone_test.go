package session

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

func testZoneCommand(loadX, dropX numeric.Fixed) HumanTransportZoneCommand {
	return HumanTransportZoneCommand{
		Op:   TransportZoneAdd,
		Load: [4]numeric.Fixed{loadX, 0, 320, 320},
		Drop: [4]numeric.Fixed{dropX, 0, 320, 320},
	}
}

// TestTransportZoneAddKeepsRectangles locks the layer's storage contract: a
// published zone keeps both rectangles bit for bit and receives the layer's
// next identity, which is what a delete names.
func TestTransportZoneAddKeepsRectangles(t *testing.T) {
	s := &Session{}
	s.applyTransportZone(testZoneCommand(0, 640), 1, 40)
	s.applyTransportZone(testZoneCommand(960, 1600), 1, 41)
	got := s.transportZoneFrameStatus()
	if len(got) != 2 {
		t.Fatalf("published %d zones, want 2", len(got))
	}
	first := got[0]
	if first.Owner != 1 || first.ID == 0 || first.Tick != 40 {
		t.Fatalf("zone %+v, want owner 1 and a settled identity", first)
	}
	if first.LoadX != 0 || first.LoadW != 320 || first.DropX != 640 || first.DropH != 320 {
		t.Fatalf("zone %+v, want the two rectangles as drawn", first)
	}
	if got[1].ID <= first.ID {
		t.Fatalf("second identity %d after %d, want the layer's next", got[1].ID, first.ID)
	}
}

// TestTransportZoneAddRejectsDegenerateAndOverBound: a zero-width box is a zone
// no carrier can stand in, and the layer refuses rather than evicting, because
// an eviction would stop somebody else's traffic.
func TestTransportZoneAddRejectsDegenerateAndOverBound(t *testing.T) {
	s := &Session{}
	flat := testZoneCommand(0, 640)
	flat.Load[2] = 0
	s.applyTransportZone(flat, 1, 1)
	if got := s.transportZoneFrameStatus(); len(got) != 0 {
		t.Fatalf("a zero-width box became %+v", got)
	}
	for i := 0; i < transportZoneMax; i++ {
		s.applyTransportZone(testZoneCommand(numeric.Fixed(i), numeric.Fixed(i+1)), 1, 2)
	}
	if got := len(s.transportZoneFrameStatus()); got != transportZoneMax {
		t.Fatalf("layer holds %d zones, want %d", got, transportZoneMax)
	}
	s.applyTransportZone(testZoneCommand(9000, 9100), 1, 3)
	if got := len(s.transportZoneFrameStatus()); got != transportZoneMax {
		t.Fatalf("a zone past the bound was accepted: %d", got)
	}
}

// TestTransportZoneAddAcceptsAFarCorner is the regression this layer shipped
// with: a position bound of one map cell accepted only zones drawn around the
// origin, so every real zone was dropped while its route kept running. A box
// anywhere on the map must publish.
func TestTransportZoneAddAcceptsAFarCorner(t *testing.T) {
	s := &Session{}
	far := [4]numeric.Fixed{numeric.FixedFromInt(1900), numeric.FixedFromInt(1400), numeric.FixedFromInt(320), numeric.FixedFromInt(320)}
	s.applyTransportZone(HumanTransportZoneCommand{Op: TransportZoneAdd, Load: far,
		Drop: [4]numeric.Fixed{far[0] + numeric.FixedFromInt(400), far[1], far[2], far[3]}}, 1, 5)
	if got := len(s.transportZoneFrameStatus()); got != 1 {
		t.Fatalf("a zone at (1900,1400) published %d zones, want 1", got)
	}
	// A corner that leaves the fixed-point domain is still refused.
	overflow := [4]numeric.Fixed{numeric.Fixed(1<<31 - 4096), 0, numeric.FixedFromInt(320), numeric.FixedFromInt(320)}
	s.applyTransportZone(HumanTransportZoneCommand{Op: TransportZoneAdd, Load: overflow,
		Drop: [4]numeric.Fixed{0, 0, 320, 320}}, 1, 6)
	if got := len(s.transportZoneFrameStatus()); got != 1 {
		t.Fatalf("an overflowing corner published: %d zones", got)
	}
}

// TestTransportZoneRemoveNamesOwnerAndID: a delete must name the zone it means.
// Another seat's identity deletes nothing, and a missing identity is a no-op.
func TestTransportZoneRemoveNamesOwnerAndID(t *testing.T) {
	s := &Session{}
	s.applyTransportZone(testZoneCommand(0, 640), 1, 10)
	zone := s.transportZoneFrameStatus()[0]

	s.applyTransportZone(HumanTransportZoneCommand{Op: TransportZoneRemove, Owner: 2, ID: zone.ID}, 2, 11)
	if got := len(s.transportZoneFrameStatus()); got != 1 {
		t.Fatalf("another seat deleted the zone: %d left", got)
	}
	s.applyTransportZone(HumanTransportZoneCommand{Op: TransportZoneRemove, Owner: 1, ID: zone.ID + 7}, 1, 12)
	if got := len(s.transportZoneFrameStatus()); got != 1 {
		t.Fatalf("a wrong identity deleted the zone: %d left", got)
	}
	s.applyTransportZone(HumanTransportZoneCommand{Op: TransportZoneRemove, Owner: 1, ID: zone.ID}, 1, 13)
	if got := s.transportZoneFrameStatus(); len(got) != 0 {
		t.Fatalf("the named zone survived its delete: %+v", got)
	}
}
