package session

import (
	"github.com/nanolathe-gg/nanolathe/internal/cob"
	"github.com/nanolathe-gg/nanolathe/internal/effects"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/model"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
	"github.com/nanolathe-gg/nanolathe/internal/sim/rng"
)

// SetFragmentMaterialResolver binds the battle-owned texture registry's scalar
// snapshot operation. It reads no drawn geometry or pixels and cannot veto
// physical admission [04 R-COB-04 §3][I6].
func (s *Session) SetFragmentMaterialResolver(resolver func(uint16, int, int, uint8) effects.FrozenFragmentMaterial) {
	s.fragmentMaterialResolver = resolver
}

// shatterDraw seeds one explode's fragment sequence from identity rather than
// from the session stream.
//
// A script explode runs inside the tick's script drain. Its fragment draws came
// from the shared simulation stream, so how far that stream had already been
// advanced was decided by which worker claimed which VM: the same explode
// scattered differently at four workers than at one, and a fragment that
// bounced into a unit carried the difference into authority. The VM's own rand
// opcodes already draw from a per-unit stream for exactly this reason
// (cob.VM.SeedUnitStream); this applies the same rule to the fragment arena,
// keyed by unit, tick and piece so two explodes of one unit in one tick still
// get unrelated sequences. Splitmix32 finalizer, matching cob.mixStream.
func shatterDraw(seed, handle, tick, piece uint32) rng.Simulation {
	h := seed ^ handle*0x9E3779B1 ^ tick*0x85EBCA6B ^ piece*0xC2B2AE35
	h ^= h >> 16
	h *= 0x7FEB352D
	h ^= h >> 15
	h *= 0x846CA68B
	h ^= h >> 16
	return rng.NewSimulation(h)
}

// AdmitShatter samples the current COB pose, including root orientation, at
// the callback. This deliberate departure from retail's retained drawing
// history keeps geometry authoritative and independent of rendering
// [DESIGN_UNITS_ORDERS_COB §3.3 "Shatter core API"][I6].
func (sink *cobExplosionSink) AdmitShatter(request cob.ShatterExplosion) bool {
	if sink.presentation != nil && sink.presentation.session != nil {
		sink.presentation.session.scriptSideMu.Lock()
		defer sink.presentation.session.scriptSideMu.Unlock()
	}

	if sink == nil || sink.presentation == nil || sink.presentation.session == nil {
		return false
	}
	s := sink.presentation.session
	if s.Units == nil || s.World == nil || s.publication == nil || s.publication.effects == nil {
		return false
	}
	u := s.Units.Unit(sink.presentation.source)
	if u == nil {
		return false
	}
	binding := u.COBBinding()
	if binding == nil || binding.Model == nil || binding.VM == nil {
		return false
	}
	cobPiece := request.Source.Identity.COBPiece
	if cobPiece < 0 || cobPiece >= len(binding.PieceMap) {
		return false
	}
	pieceIndex := binding.PieceMap[cobPiece]
	if pieceIndex < 0 || pieceIndex >= len(binding.Model.Pieces) {
		return false
	}
	piece := &binding.Model.Pieces[pieceIndex]
	states := make([]model.PieceState, len(binding.Model.Pieces))
	for cobIndex, modelIndex := range binding.PieceMap {
		if cobIndex < len(binding.VM.Pieces) && modelIndex >= 0 && modelIndex < len(states) {
			states[modelIndex] = binding.VM.Pieces[cobIndex]
		}
	}
	model.FoldRootAngles(states, binding.Model.Root, u.Move.Heading, u.Move.Pitch, u.Move.Bank)
	transform := model.Compose(binding.Model, states, pieceIndex)
	quads := make([]effects.FragmentQuad, 0, len(piece.Primitives))
	for index, primitive := range piece.Primitives {
		// The primitive's flag bit zero is authored IsColored bit zero. The
		// designated ground plate remains at compiled slot zero [03 R-REN-03A §5]
		// [04 R-COB-04 §3].
		if len(primitive.VertexIndices) != 4 || primitive.IsColored&1 != 0 || piece.Selection && index == 0 {
			continue
		}
		quad := effects.FragmentQuad{PrimitiveIndex: index}
		valid := true
		for corner, vertex := range primitive.VertexIndices {
			if int(vertex) >= len(piece.Vertices) {
				valid = false
				break
			}
			quad.Vertices[corner] = transform.Apply(piece.Vertices[vertex])
		}
		if valid {
			quads = append(quads, quad)
		}
	}
	var velocity [3]numeric.Fixed
	if s.Movement != nil && s.Movement.HasMover(u.Handle) {
		velocity = [3]numeric.Fixed{u.Move.VelX, u.Move.VelY, u.Move.VelZ}
	}
	colour, _ := s.colourForOwner(int(u.Owner))
	tick := uint32(0)
	if s.Clock != nil {
		tick = s.Clock.GlobalTick
	}
	draw := shatterDraw(s.RNGSimSeed, uint32(u.Handle), tick, uint32(pieceIndex))
	return s.publication.effects.AdmitShatter(effects.FragmentRequest{
		UnitDefID: s.Units.DefIDForHandle(u.Handle), PieceIndex: pieceIndex,
		Position: effectWorldPoint(u, transform.Position()), MoverVelocity: velocity,
		Gravity: s.World.Gravity, ExplodeOnHit: request.Flags&cob.ExplosionShatterOnHit != 0, Quads: quads,
		Freeze: func(def uint16, piece int, quad effects.FragmentQuad) effects.FrozenFragmentMaterial {
			if s.fragmentMaterialResolver != nil {
				return s.fragmentMaterialResolver(def, piece, quad.PrimitiveIndex, colour)
			}
			return effects.FrozenFragmentMaterial{UnitDefID: def, PieceIndex: piece, PrimitiveIndex: quad.PrimitiveIndex}
		},
	}, draw.Uint32n)
}

func (s *Session) bindFragmentStepContext(tick uint32) {
	context := effects.FragmentStepContext{WaterEffectsWordZero: s.waterEffectsEnabled(), Impact: fragmentImpactSink{debrisImpactSink{s, tick}}}
	if s.World != nil {
		context.TerrainHeight, context.SeaLevel = s.World.HeightAt, s.World.SeaLevelWorld()
		context.Gravity, context.Lava = s.World.Gravity, s.World.LavaWorld
	}
	s.publication.effects.SetFragmentStepContextWithCheckpointBinding(context, s.World, tick, s.checkpointBindingAuthority())
}

type fragmentImpactSink struct{ debrisImpactSink }

func (sink fragmentImpactSink) GroundFragmentImpact(impact effects.GroundFragmentImpact) {
	sink.GroundDebrisImpact(effects.GroundDebrisImpact(impact))
}
func (sink fragmentImpactSink) WaterFragmentImpact(impact effects.WaterFragmentImpact) {
	sink.WaterDebrisImpact(effects.WaterDebrisImpact(impact))
}

func (s *Session) publishFragments(out []frame.FragmentView) []frame.FragmentView {
	if s.publication == nil || s.publication.effects == nil {
		return out[:0]
	}
	p := s.publication
	p.fragments = p.effects.FragmentMetadataInto(p.fragments)
	for _, fragment := range p.fragments {
		material := fragment.Material
		out = append(out, frame.FragmentView{Slot: uint16(fragment.Slot + 1), UnitDefID: material.UnitDefID,
			PieceIndex: material.PieceIndex, PrimitiveIndex: material.PrimitiveIndex, FrameIndex: material.FrameIndex, MaterialValid: material.Valid,
			Position: fragment.Position, Angles: fragment.Angles, Vertices: fragment.Vertices})
	}
	return out
}
