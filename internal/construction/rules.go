package construction

import (
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/internal/world"
)

// Rules is the construction service's gameplay seam: authored product admission
// and whether a blocked exit, refused yard close or blocked site may ask idle
// units of the same player to walk away. Strict retains retail membership and
// issues no clearance requests [02 R-CAT-01 §8][04 R-FAC-02 §5–§6].
//
// The implementation is chosen once when the session binds a rule set; the
// call sites below never build a closure or select a mode per call. Every
// implementation is therefore a zero-size value or a pointer to one, so
// dispatch allocates nothing; scratch belongs to the service or request.
type Rules interface {
	// PassiveRepairWork owns passive healing's cadence, completion admission
	// and work amount. The session retains the health and owner admission.
	PassiveRepairWork(s *Service, target *units.Unit, tick uint32) (int32, bool)
	// RepairContribution owns an active repair or passive healtime visit.
	RepairContribution(s *Service, builder, target *units.Unit, worker int32, passive bool) bool
	// BuildProducts borrows immutable compiled membership. Strict preserves
	// the retail append cutoff; Modern admits every resolved authored entry
	// (DESIGN_ECONOMY_CONSTRUCTION, "Modern authored build membership").
	BuildProducts(*content.BuildMenuPage) []string
	// AllowedFacings owns CP-CON-5's gameplay decision. Strict returns south;
	// Community and Modern may expose the authored mask when enabled.
	AllowedFacings(*Service, *content.UnitDef) content.FacingMask
	// AdmitSiteOccupants owns CP-CON-1's command/preview placement exception.
	// The allocator still requires the site to be physically clear.
	AdmitSiteOccupants(SiteOccupantRequest) bool
	// OverbuildExtractors owns the Modern metal-extractor overbuild exception:
	// a completed extractor may be covered by a larger extractor of the same
	// player, and the covered unit is removed when the cover is stamped. Retail
	// and Community keep the unconditional yard-mark rejection.
	OverbuildExtractors(ExtractorOverbuild) bool
	// BlockedSiteLimit is the largest counter value which still takes another
	// 30-tick wait at a blocked mobile construction site.
	BlockedSiteLimit(*Service) uint32
	// KickoutEnabled gates the sourced manual order rewrite. Automatic
	// evacuation remains selected by YieldObstruction.
	KickoutEnabled(*Service) bool

	// YieldObstruction is called on each blocked construction attempt with the
	// rectangle that must become clear: the product exit rectangle, the cells
	// a refused close selected, or the snapped build-site footprint.
	// closingYard is the yard-cell window of a refused close and is nil for
	// the other two; urgent marks the build-site caller, whose blocker route
	// is staged for priority. tick is the authoritative tick the resulting
	// order is created on.
	//
	// An implementation may only issue ordinary orders. It must not write
	// transforms, occupancy or resources. Community automatic kickout is the
	// approved exception to the otherwise draw-free seam: it consumes Q3's one
	// CRT draw per admitted occupant before the protected-worker decision;
	// Modern's existing yielding remains draw-free (DESIGN_COMMUNITY_PATCH §11).
	YieldObstruction(s *Service, requester *units.Unit, clear world.FootprintRect, closingYard []world.YardCell, tick uint32, urgent bool)

	// FinalizeResurrection answers whether a failed post-allocation wreck
	// reread may continue through the ordinary resurrection transplant. Retail
	// abandons the allocated unit; Community may recover from the validated
	// pre-allocation snapshot (DESIGN_COMMUNITY_PATCH §4.5; CP-FIX-1).
	FinalizeResurrection(s *Service, f ResurrectionFinalization) bool
}

// StrictRules is the retail baseline: no clearance request is ever made, so
// blocked production keeps the retail allocation retry and the refused close
// unchanged [04 R-ORDER-02 §1]. It is zero-size, so holding it in a Rules
// never allocates.
type StrictRules struct{}

// CommunityRules is the reserved Community 3.9 layer. It embeds StrictRules so
// every unchanged answer remains retail's; Community construction contracts
// override only the questions they own without changing the other layers.
type CommunityRules struct{ StrictRules }

// SiteOccupantRequest is one placement-cell occupancy decision. Rules must not
// retain it; the feature enablement is supplied by the service owner at the
// command/preview boundary [community patch engine behavior §5.6].
type SiteOccupantRequest struct {
	Builder  *units.Unit
	Occupant *units.Unit
	// Owner is the issuing player when the command page names no builder. The
	// build cursor reaches the placement boundary with a null builder handle
	// whenever no unit owns the page, and the same-owner test still needs an
	// owner to compare against; Builder, when present, takes precedence.
	// OwnerSet distinguishes "player 0" from "no owner supplied".
	Owner    int
	OwnerSet bool
	Enabled  bool
}

// ExtractorOverbuild is one cover-or-reject decision for the Modern
// metal-extractor overbuild exception. The covering side is described by its
// compiled definition and owner because the building does not exist yet at the
// placement boundary; the covered side is the completed unit holding the cells.
type ExtractorOverbuild struct {
	CoveringDef   *content.UnitDef
	CoveringOwner int
	Covered       *units.Unit
	// Enabled is the running session's gameplay preference for the exception
	// (community.Features.MexOverbuild). The rule set decides the geometry and
	// the ownership; the player decides whether the exception runs at all.
	Enabled bool
}

// YieldObstruction does nothing under Strict 3.1: retail issues no clearance
// order, writes no state and draws no random number here.
func (StrictRules) YieldObstruction(*Service, *units.Unit, world.FootprintRect, []world.YardCell, uint32, bool) {
}

// FinalizeResurrection preserves retail's failed-reread answer: the newly
// allocated unit remains present, but the resurrection transplant stops
// before its remaining fraction and health are finalized [05 R-WORK-01 §7].
func (StrictRules) FinalizeResurrection(*Service, ResurrectionFinalization) bool { return false }

// AdmitSiteOccupants keeps retail's occupied-site rejection.
func (StrictRules) AdmitSiteOccupants(SiteOccupantRequest) bool { return false }

// OverbuildExtractors keeps retail: a completed building's yard mark always
// rejects a covering footprint, extractor or not.
func (StrictRules) OverbuildExtractors(ExtractorOverbuild) bool { return false }

// BlockedSiteLimit keeps retail's waits while counter <= 10.
func (StrictRules) BlockedSiteLimit(*Service) uint32 { return 10 }

// KickoutEnabled keeps the Community order rewrite unreachable under Strict.
func (StrictRules) KickoutEnabled(*Service) bool { return false }

// AdmitSiteOccupants adopts CP-CON-1's placement half only for a live unit of
// the ordering player whose definition is classified MOBILE. The mobility
// restriction is Nanolathe's settled Q2 policy; the source itself admits own
// buildings too [DESIGN_COMMUNITY_PATCH §4.3, §11].
func (CommunityRules) AdmitSiteOccupants(q SiteOccupantRequest) bool {
	return q.Enabled && siteOccupantAdmitted(q)
}

// siteOccupantAdmitted is the body of the CP-CON-1 placement half, separated
// from the feature gate: the Community rule set applies it only while the
// patch switch is on, and the Modern rule set owns it unconditionally.
func siteOccupantAdmitted(q SiteOccupantRequest) bool {
	owner := 0
	switch {
	case q.Builder != nil:
		owner = int(q.Builder.Owner)
	case q.OwnerSet:
		owner = q.Owner
	default:
		return false
	}
	return q.Occupant != nil && q.Occupant.Alive && !q.Occupant.Dying &&
		q.Occupant.Def != nil && q.Occupant.Def.BMCode != 0 && int(q.Occupant.Owner) == owner
}

// BlockedSiteLimit applies the patch's replacement operand only when the
// resolved feature table enables CP-CON-1.
func (CommunityRules) BlockedSiteLimit(s *Service) uint32 {
	if s != nil && s.Community.ConstructionKickout {
		return 20
	}
	return 10
}

func (CommunityRules) KickoutEnabled(s *Service) bool {
	return s != nil && s.Community.ConstructionKickout
}

// strictRules is the shared Strict value, converted to the interface once at
// package initialisation so the default path cannot allocate.
var strictRules Rules = StrictRules{}

// rules returns the configured rule set. An unset field is the retail
// baseline, which keeps fixtures and headless composition Strict by default.
func (s *Service) rules() Rules {
	if s == nil || s.Rules == nil {
		return strictRules
	}
	return s.Rules
}

// AdmitSiteOccupant is the placement-boundary projection of CP-CON-1. It does
// not waive terrain, feature or later allocation checks.
func (s *Service) AdmitSiteOccupant(builder, occupant *units.Unit) bool {
	return s.rules().AdmitSiteOccupants(SiteOccupantRequest{
		Builder: builder, Occupant: occupant,
		Enabled: s != nil && s.Community.ConstructionKickout,
	})
}

// AdmitSiteOccupantForOwner is AdmitSiteOccupant for a caller that knows the
// issuing player but not a builder unit — the build cursor, whose command page
// carries no builder handle whenever no unit owns the page. Binding the
// exception to the builder identity alone refused every cursor over a cell a
// same-player mover happened to stand on, so a legal site never turned green
// and the click was swallowed with it.
func (s *Service) AdmitSiteOccupantForOwner(owner int, occupant *units.Unit) bool {
	return s.rules().AdmitSiteOccupants(SiteOccupantRequest{
		Owner: owner, OwnerSet: true, Occupant: occupant,
		Enabled: s != nil && s.Community.ConstructionKickout,
	})
}

// OverbuildAdmits is the placement-boundary projection of the Modern
// extractor-overbuild exception. coveringDef and coveringOwner describe the
// building about to be stamped; occupant is the ground-word identity holding
// the cell (the raw uint16 the yard-mark gate reads). It waives the yard mark
// only; terrain, feature and allocation checks still run.
//
// The definition predicate is the engine's own: ExtractsMetal > 0 is what the
// creation sampler and the economy settlement test ([05 R-PROD-01 §1, §6]).
// There is no separate "metal-snapping building" class to consult — the loose
// alternatives in the tree (MakesMetal, the METAL/EXTRACTOR category, the
// unread community mexSnap switch) either include metal makers or are display
// classification. A per-cell terrain test is not usable either: the plot's
// metal byte is written only by SeedFeatureMetalDeposits for indestructible
// metal features, and everywhere else it holds ApplySchema's uniform value, so
// "this footprint sits on metal" would be false on every ordinary map.
func (s *Service) OverbuildAdmits(coveringDef *content.UnitDef, coveringOwner int, occupant uint16) bool {
	if s == nil || s.World == nil || coveringDef == nil || occupant == 0 {
		return false
	}
	return s.rules().OverbuildExtractors(ExtractorOverbuild{
		CoveringDef:   coveringDef,
		CoveringOwner: coveringOwner,
		Covered:       s.World.Unit(pool.Handle(occupant)),
		Enabled:       s.Community.MexOverbuild,
	})
}

// BuildProducts borrows the selected list without allocating or changing state.
// Unbound callers retain the retail baseline [02 R-CAT-01 §8].
func BuildProducts(rules Rules, menu *content.BuildMenuPage) []string {
	if menu == nil {
		return nil
	}
	if rules == nil {
		return menu.Buttons
	}
	return rules.BuildProducts(menu)
}

func (StrictRules) BuildProducts(menu *content.BuildMenuPage) []string {
	if menu == nil {
		return nil
	}
	return menu.Buttons
}

// AllowedFacings retains the retail fixed-building answer.
func (StrictRules) AllowedFacings(*Service, *content.UnitDef) content.FacingMask {
	return content.FacingSouth
}

// AllowedFacings exposes authored facings only for building definitions while
// CP-CON-5 is enabled in this service's projected Community table.
//
// The rotations key, when it names a mask, is the author's complete answer,
// including a south-only mask that pins the structure. When the key is absent
// or empty the engine answers instead, because the turn is oriented geometry
// rather than an authored animation: a factory turns whenever its yard rebuilds
// at 90 degrees, so one definition ships a turned mouth instead of the four
// per-facing copies a mod would otherwise author (community patch engine
// CP-CON-5). A yard cell bound to water or a geothermal vent turns with the
// structure like any other; a site where the turned yard no longer fits the
// ground is refused by ordinary placement validation, not here.
func (CommunityRules) AllowedFacings(s *Service, def *content.UnitDef) content.FacingMask {
	if s == nil || !s.Community.StructureRotation || def == nil || def.BMCode != 0 {
		return content.FacingSouth
	}
	// A non-south bit can only come from an authored mask, so a definition
	// assembled in memory reads the same way as a compiled one.
	if def.RotationsAuthored || def.Rotations&^content.FacingSouth != 0 {
		return def.Rotations | content.FacingSouth
	}
	// Every structure turns, not only a producer. The build menu no longer
	// offers one button per facing, so the placement rotation is the only way a
	// player can pick a direction; restricting it to factories would leave the
	// buildings whose art ships four facings with no way to use them.
	// The authored bound is part of the answer, not only of the request clamp:
	// a definition outside 1..32 never reaches the oriented geometry path.
	if def.FootprintX <= 0 || def.FootprintZ <= 0 || def.FootprintX > 32 || def.FootprintZ > 32 {
		return content.FacingSouth
	}
	if _, err := s.structureGeometryApplied(def, units.FacingEast); err != nil {
		return content.FacingSouth
	}
	return content.FacingSouth | content.FacingEast | content.FacingNorth | content.FacingWest
}

func (*ModernRules) BuildProducts(menu *content.BuildMenuPage) []string {
	if menu == nil {
		return nil
	}
	if menu.AuthoredButtons != nil {
		return menu.AuthoredButtons
	}
	return menu.Buttons
}
