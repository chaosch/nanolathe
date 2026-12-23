package session

import (
	"crypto/sha256"
	"encoding/binary"

	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// UnitStateChecksum is the deliberately small play-test check approved in
// DESIGN_MULTIPLAYER §16.4. Call between ticks. It observes live allocations,
// ownership, positions and health; hidden-state differences are detected only
// if they later affect these fields. It neither captures nor restores a world.
func (s *Session) UnitStateChecksum() [32]byte {
	h := sha256.New()
	h.Write([]byte("nanolathe/playtest-units/v1"))
	var row [40]byte
	if s != nil && s.Clock != nil {
		binary.LittleEndian.PutUint32(row[:4], s.Clock.GlobalTick)
	}
	h.Write(row[:4])
	if s != nil && s.Units != nil {
		for player := 0; player < 10; player++ {
			s.Units.ForEachPlayerSliceLive(player, func(u *units.Unit) {
				binary.LittleEndian.PutUint16(row[:2], uint16(u.Handle))
				binary.LittleEndian.PutUint64(row[2:10], u.AllocationSerial)
				row[10], row[11] = u.Owner, 0
				if u.Dying {
					row[11] = 1
				}
				binary.LittleEndian.PutUint64(row[12:20], uint64(u.X))
				binary.LittleEndian.PutUint64(row[20:28], uint64(u.Y))
				binary.LittleEndian.PutUint64(row[28:36], uint64(u.Z))
				binary.LittleEndian.PutUint32(row[36:40], uint32(u.Health))
				h.Write(row[:])
			})
		}
	}
	// The transport route table is simulation state: its identities, rectangles,
	// members, cursors and branch setting decide which carrier moves next, so a
	// disagreement about any of them is a desync worth catching here rather
	// than three ticks later when two hulls take different pieces
	// [DESIGN_TRANSPORT_ROUTES §10][§11].
	if s != nil && s.routes.Touched() {
		// Walked by index rather than through a slice or a callback: the
		// play-test check has an allocation budget of zero and runs between
		// ticks, so it may not build a temporary word list.
		next, count := s.routes.Header()
		binary.LittleEndian.PutUint32(row[:4], next)
		h.Write(row[:4])
		binary.LittleEndian.PutUint32(row[:4], count)
		h.Write(row[:4])
		for i := 0; i < int(count); i++ {
			r := s.routes.RouteAt(i)
			if r == nil {
				break
			}
			for _, w := range [...]uint32{
				r.ID, uint32(r.Owner), r.Cursor, uint32(len(r.Members)),
				uint32(int32(r.Load.X)), uint32(int32(r.Load.Z)), uint32(int32(r.Load.W)), uint32(int32(r.Load.H)),
				uint32(int32(r.Drop.X)), uint32(int32(r.Drop.Z)), uint32(int32(r.Drop.W)), uint32(int32(r.Drop.H)),
			} {
				binary.LittleEndian.PutUint32(row[:4], w)
				h.Write(row[:4])
			}
			for _, m := range r.Members {
				for _, w := range [...]uint32{uint32(m.Handle), uint32(m.AllocSeq), uint32(m.AllocSeq >> 32)} {
					binary.LittleEndian.PutUint32(row[:4], w)
					h.Write(row[:4])
				}
			}
		}
	}
	// The load/unload branch changes what a tick does, so it belongs here too.
	// Written only when it is not the default: a battle on the retail leg keeps
	// the digest it had before this field existed, which is what every recorded
	// fixture and every replay already on disk carries [DESIGN_TRANSPORT_ROUTES §10].
	if s != nil && s.transportLeg == TransportLegFast {
		row[0] = 1
		h.Write(row[:1])
	}
	var out [32]byte
	h.Sum(out[:0])
	// Inert (a bool test, no call) unless NANOLATHE_CHECKSUM_STREAM is set.
	if checksumStreamActive {
		s.dumpChecksumStream(out)
	}
	return out
}
