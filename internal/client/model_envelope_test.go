package client

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/drawlist"
)

// TestEnvelopeMatchesRetainedWalk pins the corner-by-corner envelope the
// retained-lane fill keeps to retainedEnvelope's walk of the finished faces.
func TestEnvelopeMatchesRetainedWalk(t *testing.T) {
	polys := []screenPoly{
		envelopePoly([]int32{-7, 3, 11, 11}, []int32{-5, 9, 9, -5}),
		envelopePoly([]int32{20, 40, 40, 20}, []int32{0, 0, 30, 30}),
	}
	for _, originX := range []int32{0, 13, -9} {
		for _, originY := range []int32{0, 7, -4} {
			var s cachedGeometryStore
			g := fillModelPacketLane(&s.g, s.vertices, polys, 64, 48, originX, originY, 5, 6, 1, false, drawlist.ModelFallbackNone, nil, &s.env)
			if want := retainedEnvelope(g); s.env != want {
				t.Fatalf("origin (%d,%d): fill env %+v, walk %+v", originX, originY, s.env, want)
			}
		}
	}
}

func envelopePoly(x, y []int32) screenPoly {
	n := len(x)
	var p screenPoly
	for k := 0; k < spanAttrs; k++ {
		p.attr[k] = make([]int32, n)
	}
	p.x, p.y = x, y
	p.x2, p.y2 = make([]int32, n), make([]int32, n)
	p.oddHeight = make([]bool, n)
	p.heights = make([]float32, n)
	return p
}

// TestEnvelopeSurvivesTheStoreRetain pins the other half of the inlined
// envelope: replaceCachedGeometry hands fill's own packet back through
// retain, which must not drop the envelope the fill just took.
func TestEnvelopeSurvivesTheStoreRetain(t *testing.T) {
	polys := []screenPoly{envelopePoly([]int32{2, 30, 30, 2}, []int32{4, 4, 26, 26})}
	var s cachedGeometryStore
	g := fillModelPacketLane(&s.g, s.vertices, polys, 64, 48, 7, 9, 0, 0, 1, false, drawlist.ModelFallbackNone, nil, &s.env)
	s.envelopeValid = true
	if kept := s.retain(g, 1); kept != g {
		t.Fatalf("retain of the store's own packet returned another packet")
	}
	if !s.envelopeValid {
		t.Fatalf("retain of the store's own packet dropped its envelope")
	}
	if want := retainedEnvelope(g); s.env != want {
		t.Fatalf("env %+v, walk %+v", s.env, want)
	}
	// A packet copied in from outside invalidates the envelope, since the
	// walk it replaced no longer describes these faces.
	s.envelopeValid = true
	other := g.Clone()
	s.retain(other, 2)
	if s.envelopeValid {
		t.Fatalf("retain of a foreign packet kept the old envelope")
	}
}
