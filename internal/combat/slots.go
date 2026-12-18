// Weapon slots and targeting per [06].
//
// WU-09-1 owns slots.go (C1, C9) and target.go ([06 §3]).
// Other combat work units own pool.go, fire.go, aim.go, motion.go, etc.
// Do not import or mutate pool.Projectiles allocation state here; pool.go owns it.

package combat

import (
	"github.com/nanolathe-gg/nanolathe/internal/cob"
	"github.com/nanolathe-gg/nanolathe/internal/content"
)

// NumSlots is the fixed retail slot count [06 §1.2].
const NumSlots = 3 // [06 §1.2] primary, secondary, tertiary

// Slot flags are logical state; visits use numeric slot order [06 §1.2].
const FlagAimLatch uint8 = 0x01 // Aim-request latch [06 §3.3]

// Slot is one weapon slot per unit [06 §1.2] C1 (I13).
//
// Go stores named logical fields [I13].
// Determinism: slots visited numeric order 0..2 [06 §1.2] C1 (I1).
type Slot struct {
	// Weapon is the resolved weapon definition for this slot [06 §1.2] C1 (I13).
	Weapon *content.WeaponDef // [06 §1.2] P0-10

	// Reload is the countdown ticks until the slot can fire again [06 §1.2] [06 §4.1] C1.
	// Retail's field is a signed 16-bit tick counter [06 §1.2] P0-10.
	Reload int32 // s16 logical, int32 for Go

	// Flags is the slot flags byte: 0x02 armed, 0x01 Aim latch, 0x10 tracking [06 §1.2] P0-10.
	Flags uint8

	// DesiredYaw uses retail numbering: relative at turret Aim, absolute after
	// its muzzle query. Failed attempts retain the rewritten value plus spread
	// [06 R-WPN-05 §4][06 R-WPN-03 §4].
	DesiredYaw uint16

	// DesiredPitch is the desired pitch, TA angle units [06 §1.2] P0-10.
	DesiredPitch uint16

	// Aim is the asynchronous Aim handshake for this slot [GAP T15] C9/C16 [06 §3.3] (I13).
	// Aim.IssueBit mirrors Flags & 0x01 latch; Aim.Ready granted only on nonzero return [GAP T15] C9/C16.
	Aim cob.AimSlot // [GAP T15] C9 [06 §3.3] (I13)

	// Target is the current encoded target state for this slot [06 §1.2] (I13).
	// Encoding: a unit slot index when the sentinel value -0x8000 is present
	// for the target mode, otherwise a ground point whose world x/z words
	// resolve to height via the terrain query [06 §1.2] P0-10.
	Target Target // [06 §1.2] (I13)

	// Ammo is the stockpile remainder, an unsigned byte in retail [06 §1.2] P0-10 [06 §11.1].
	Ammo int32 // u8 logical, int32 for Go

	// MuzzlePiece is the muzzle piece identity queried synchronously before initialization so burst clones can re-query [06 §4.1] C3 (I13).
	MuzzlePiece int32 // [06 §4.1] (I13)

	// DistanceWord is initialized at unit construction and restored from saves
	// [08 R-SAVE-WEAPON-01]. The ballistic creator divides it by weapon velocity to form
	// `T0` [06 §6.4] (RWU-19-39); it is a per-unit constant, not a flight
	// distance to the current target.
	DistanceWord int32 // [06 §6.4] [06 R-WPN-05 §3]

	// PendingReload is the reload value computed after a successful spawner return
	// but before it is committed to Reload [06 §4.2] C6/C7 (I13).
	PendingReload int32 // [06 §4.2] (I13)
}

// DecrementReload decrements a nonzero signed-16 reload countdown before target resolve [06 §4.1] C1.
// Returns true if a decrement occurred.
// Order: this is the first step of the per-slot pipeline per [06 §4.1] (I10).
func (s *Slot) DecrementReload() bool {
	if s == nil || s.Reload == 0 {
		return false
	}
	s.Reload = int32(int16(s.Reload - 1)) // [06 §4.1] signed-16 decrement, including negative values
	return true
}

// IsPopulated reports whether the slot has a resolved weapon definition [06 §1.2] C1.
func (s *Slot) IsPopulated() bool { return s != nil && s.Weapon != nil }

// IsAimReady reports whether the slot is aim-ready per [GAP T15] C9 [06 §3.3].
// Aim-ready is granted only on a nonzero Aim* script return via cob.AimSlot [GAP T15] C16/C9.
// IssueBit alone authorizes nothing [GAP T15] [06 §3.3].
func (s *Slot) IsAimReady() bool {
	if s == nil {
		return false
	}
	return s.Aim.CanFire() // [GAP T15] C9/C16: Ready only on nonzero return, no timeout P0-10
}

// CompleteAim is the Aim* completion receiver for this slot [GAP T15] C16/C9 [06 §3.3].
// It forwards the popped script return value to the cob handshake: a zero delivery has no effect
// while any nonzero delivery marks the weapon aim-ready [GAP T15] C16. Returns current aim-ready state.
// Absent script, exhausted pool (delivery 0), or zero return leave weapon permanently unable to fire [GAP T15] C16.
// No timeout writer exists P0-10 (NEGATIVE-BOUNDED).
func (s *Slot) CompleteAim(returnValue int32) bool {
	if s == nil {
		return false
	}
	got := s.Aim.CompleteAim(returnValue) // [GAP T15] C16/C9, 0 vs nonzero P0-10
	if returnValue != 0 {
		s.Flags |= FlagAimLatch // keep latch on nonzero? Actually latch already set; Ready set.
	}
	return got
}

// aimRequirement reports the per-executor readiness rule [06 §3.3]: turret
// needs the Aim issue latch AND a nonzero result; vertical-launch needs only
// the result; line-of-sight/self-propelled and dropped need neither.
//
// The ladder below is complete, and there is nothing to compose it with. Which
// executor a weapon uses "is decided once, at catalog compile time, by the first
// matching flag in this order: `turret`; else `vlaunch`; else `lineofsight` or
// `selfprop`; else `dropped`; else none" [06 §3.3], and §3.3 then enumerates the
// readiness rule for each of those four executors and for none. `guidance`,
// `tracks` and `cruise` are not executor selectors at all — they are motion-
// phase flags, read by the family dispatch and guidance of [06 §6.2] and
// [06 §6.6], which §3.3 says explicitly "is not the same as" this ordering and
// must be reproduced independently. So a weapon's guidance flags cannot change
// what its aim gate demands, at any combination.
//
// Correction (WU-19-154): an open-question marker here said "guidance/tracks/cruise
// composability beyond turret/vlaunch gating remains open per [06 §3.3]
// missing/unknown". §3.3's missing list carries no such item, and the
// composability it asked about does not exist — the two ladders never meet.
func aimRequirement(w *content.WeaponDef) (needLatch, needResult bool) {
	if w == nil {
		return false, false
	}
	if w.Turret {
		return true, true // [06 §3.3] turret: latch + nonzero result, then the drift gate
	}
	if w.VLaunch {
		return false, true // [06 §3.3] vertical-launch: the result only, latch not tested
	}
	// Line-of-sight/self-propelled and dropped "gate on neither field"
	// [06 §3.3]. The fifth rung — a weapon matching no executor flag, which
	// "can never fire" — is not a readiness question and is not decided here.
	return false, false
}

// computeStoredReloadAtLevel implements the integer-truncated reload
// computation after the bound rule resolves the consumer's level
// [06 §4.2] C7 (I3) [01 §8].
//
// `authoredReload` is the weapon record's reload word, which every reader in
// retail reads zero-extended — this recomputation, the maximum-reload
// notification, the stockpile production visit and the interface percentage —
// so it arrives in 0..65535 and is never negative [06 §4.2][06 §11.1]. The
// signed 16-bit word in this path is the caller's store of the RESULT into the
// slot, which is a different field.
//
// Order is exact per [06 §4.2]:
//
//	tier           = selected bounded level (Strict is min(unsigned kills/5, 5))
//	veteranReload  = ((100-6*tier)*authoredReload)/100
//	healthQuotient = uint32(20*int32(int16(health)))/uint32(maxHealth)
//	healthFactor   = int32(120-healthQuotient)
//	storedReload   = (healthFactor*veteranReload)/100
//
// Products wrap at 32 bits; signed divisions truncate toward zero. The caller
// narrows the result to the slot's signed-16 countdown. Stockpile launches skip
// this computation [06 §4.2].
func computeStoredReloadAtLevel(health, maxHealth, tier, authoredReload int32) int32 {
	veteranReload := (100 - 6*tier) * authoredReload / 100
	// Retail raises #DE here; a high-bit maximum is instead a valid large
	// unsigned divisor [06 §4.2]. Nanolathe does not carry the fault to the
	// process: a zero maxdamage definition falls back to the full-health
	// quotient (20), which is the reload a full-health shooter stores.
	if maxHealth == 0 {
		return veteranReload
	}
	healthQuotient := uint32(20*int32(int16(health))) / uint32(maxHealth)
	healthFactor := int32(120 - healthQuotient)
	return (healthFactor * veteranReload) / 100
}
