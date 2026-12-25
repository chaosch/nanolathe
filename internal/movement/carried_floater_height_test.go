package movement

import (
	"strconv"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// A carried `floater` sits on the surface line, `seaLevel - waterline`, and
// never on a deck `waterline` world units ABOVE it. Retail reaches that value
// with `(waterline*65535 + seaLevel) << 16` and a 32-bit shift that drops the
// high half; read in 64-bit arithmetic the same text lifts the deck by 65535
// world units per point of authored draft. This test pins the value rather
// than the expression, so the width of the arithmetic cannot change it again
// [04 R-FAC-02 §2][04 R-MOV-01 §5].
//
// The carrier is a factory and the cargo carries its `BMcode`: that is the pair
// a factory pad holds while a product is under construction, which is the case
// the defect was reported on (a `floater` capital ship whose nanolathe beam
// went straight up out of the map).
func TestCarriedFloaterSitsOnSurfaceNotAboveIt(t *testing.T) {
	const sea int32 = 40
	for _, waterline := range []int32{0, 1, 10} {
		waterline := waterline
		t.Run("waterline="+strconv.Itoa(int(waterline)), func(t *testing.T) {
			terrain := syntheticTerrainFlat()
			terrain.SeaLevel = uint8(sea)
			system := NewSystem(terrain, Profile{FootPrintX: 1, FootPrintZ: 1}, NewOccupancyGrid())
			w := newMovementFixtureWorld(8)
			factoryDef := &content.UnitDef{UnitName: "armxsy", FootprintX: 2, FootprintZ: 2, MaxDamage: 100}
			productDef := &content.UnitDef{
				UnitName: "armcaps", FootprintX: 2, FootprintZ: 2, MaxDamage: 100,
				BMCode: 1, Floater: true, Waterline: waterline,
			}
			// The carrier hovers one world unit above the sea so the clamp, not
			// the hang point, has to be what writes the cargo's Y.
			fh, _ := w.Create(factoryDef, 0, world.CellToWorld(6), numeric.FixedFromInt(1), world.CellToWorld(7))
			ph, _ := w.Create(productDef, 0, world.CellToWorld(1), 0, world.CellToWorld(1))
			system.BindWorld(w)
			system.EnsureUnit(w.Unit(fh))
			system.EnsureUnit(w.Unit(ph))
			if !AttachCargo(w, fh, ph, -1) {
				t.Fatal("factory product attach failed")
			}
			w.Unit(ph).Move.Mode = 1
			system.SyncCarriedMotion(w)
			got := w.Unit(ph).Y
			want := numeric.Fixed((int64(sea) - int64(waterline)) << 16)
			if got != want {
				t.Fatalf("carried floater Y=%d (%.1f world units), want %d (%.1f): sea %d minus draft %d",
					got.Raw(), float64(got.Raw())/65536, want.Raw(), float64(want.Raw())/65536, sea, waterline)
			}
		})
	}
}
