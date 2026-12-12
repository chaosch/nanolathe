package construction

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/community"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// TestCommunityAllowedFacingsAutoFallback covers the three answers of CP-CON-5's
// rotations key: an authored mask is obeyed, a present-but-empty key pins the
// structure south, and an absent key lets the engine decide from geometry.
func TestCommunityAllowedFacingsAutoFallback(t *testing.T) {
	service := &Service{Rules: CommunityRules{}, Community: community.Features{StructureRotation: true}}
	all := content.FacingSouth | content.FacingEast | content.FacingNorth | content.FacingWest
	for _, tc := range []struct {
		name string
		def  content.UnitDef
		want content.FacingMask
	}{
		{
			name: "no key turns a factory yard",
			def:  content.UnitDef{UnitName: "lab", BMCode: 0, FootprintX: 2, FootprintZ: 3, YardMap: "cooooo", Builder: true},
			want: all,
		},
		{
			name: "no key leaves a non-factory building south",
			def:  content.UnitDef{UnitName: "solar", BMCode: 0, FootprintX: 1, FootprintZ: 1, YardMap: "o"},
			want: content.FacingSouth,
		},
		{
			name: "authored mask is obeyed",
			def: content.UnitDef{
				UnitName: "kbotlab", BMCode: 0, FootprintX: 2, FootprintZ: 3, YardMap: "cooooo",
				Rotations:         content.FacingSouth | content.FacingEast | content.FacingNorth | content.FacingWest,
				RotationsAuthored: true,
			},
			want: all,
		},
		{
			name: "south-only mask pins the structure",
			def: content.UnitDef{
				UnitName: "pinned", BMCode: 0, FootprintX: 2, FootprintZ: 3, YardMap: "cooooo",
				Rotations: content.FacingSouth, RotationsAuthored: true,
			},
			want: content.FacingSouth,
		},
		{
			// The retail CORE vehicle plant: 7x7 with two rows of water/slope
			// cells, which is the definition a terrain-bound exclusion used to
			// pin south.
			name: "CORVP turns despite its water cells",
			def: content.UnitDef{
				UnitName: "CORVP", BMCode: 0, FootprintX: 7, FootprintZ: 7, Builder: true,
				YardMap: "yyoooyy yyoooyy ooooooo oocccoo oocccoo oocccoo oocccoo",
			},
			want: all,
		},
		{
			name: "a water yard still turns",
			def:  content.UnitDef{UnitName: "shipyard", BMCode: 0, FootprintX: 4, FootprintZ: 4, YardMap: "wwwwyyyywwwwyyyycccco", Builder: true},
			want: all,
		},
		{
			name: "a geothermal yard still turns",
			def:  content.UnitDef{UnitName: "geo", BMCode: 0, FootprintX: 3, FootprintZ: 3, YardMap: "ooooGooooo", Builder: true},
			want: all,
		},
		{
			name: "footprint beyond the authored bound stays south",
			def:  content.UnitDef{UnitName: "huge", BMCode: 0, FootprintX: 33, FootprintZ: 2, YardMap: "oo", Builder: true},
			want: content.FacingSouth,
		},
		{
			name: "mobile definitions never turn",
			def:  content.UnitDef{UnitName: "tank", BMCode: 1, FootprintX: 2, FootprintZ: 2},
			want: content.FacingSouth,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			def := tc.def
			if got := service.AllowedFacings(&def); got != tc.want {
				t.Fatalf("AllowedFacings = %04b, want %04b", got, tc.want)
			}
		})
	}
}

// TestCommunityAllowedFacingsFallbackTurnsTheFootprint proves the fallback is
// usable end to end: the geometry, not just the mask, follows the facing.
func TestCommunityAllowedFacingsFallbackTurnsTheFootprint(t *testing.T) {
	service := &Service{Rules: CommunityRules{}, Community: community.Features{StructureRotation: true}}
	def := content.UnitDef{UnitName: "lab", BMCode: 0, FootprintX: 2, FootprintZ: 3, YardMap: "cooooo", Builder: true}
	for _, facing := range []units.StructureFacing{units.FacingEast, units.FacingNorth, units.FacingWest} {
		geometry, err := service.StructureGeometry(&def, facing)
		if err != nil {
			t.Fatal(err)
		}
		if geometry.Facing != facing {
			t.Fatalf("facing=%d, want %d", geometry.Facing, facing)
		}
		wantX, wantZ := int32(2), int32(3)
		if facing&1 != 0 { // east and west transpose the extents
			wantX, wantZ = 3, 2
		}
		if geometry.FootprintX != wantX || geometry.FootprintZ != wantZ {
			t.Fatalf("footprint=%dx%d, want %dx%d", geometry.FootprintX, geometry.FootprintZ, wantX, wantZ)
		}
		if cells, _, _, ok := geometry.ExitCorridor(); !ok || len(cells) == 0 {
			t.Fatalf("facing %d lost its exit corridor", facing)
		}
	}
}

// TestCommunityAllowedFacingsStrictIgnoresTheFallback keeps retail 3.1 pinned
// to south whatever the definition asks for.
func TestCommunityAllowedFacingsStrictIgnoresTheFallback(t *testing.T) {
	service := &Service{Rules: StrictRules{}, Community: community.Features{StructureRotation: true}}
	def := content.UnitDef{UnitName: "lab", BMCode: 0, FootprintX: 2, FootprintZ: 3, YardMap: "cooooo", Builder: true}
	if got := service.AllowedFacings(&def); got != content.FacingSouth {
		t.Fatalf("AllowedFacings = %04b, want south", got)
	}
}