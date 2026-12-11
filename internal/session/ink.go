package session

import "github.com/nanolathe-gg/nanolathe/internal/frame"

// The allied map annotation layer (kind 48, command schema version 4). A seat
// draws on the world; every other seat stores the stroke and its client draws
// it in the owner's side colour. Nothing here is simulation state: no phase
// reads it, no checksum covers it, and a replayed stream reproduces it exactly
// because the strokes ride the command stream.
const (
	// inkMaxStrokes bounds the layer, so one seat cannot grow it without
	// bound. An annotation stays until the eraser removes it or the bound
	// pushes the oldest one out.
	inkMaxStrokes = 512
)

// inkLayer holds the strokes in drawing order. A published stroke is never
// mutated, so publication hands the frame one slice header and no points are
// copied per tick; expiry only drops whole strokes from the front.
type inkLayer struct {
	strokes []frame.InkStroke
	// next is the identity the next stroke receives. Identities are per
	// layer because the eraser names (owner, id).
	next uint32
}

// applyInk appends one admitted annotation. It is called from the command
// phase, so tick is the command's settlement tick.
func (s *Session) applyInk(c HumanInkCommand, issuer uint8, tick uint32) {
	if s == nil || len(c.Points) == 0 || len(c.Points) > seatMaxInkPoints {
		return
	}
	points := make([]frame.InkPoint, len(c.Points))
	for i, p := range c.Points {
		points[i] = frame.InkPoint{X: p.X, Y: p.Y, Z: p.Z}
	}
	s.pushInk(frame.InkStroke{Owner: issuer, Mode: c.Mode, Points: points, Tick: tick})
}

// applyInkText appends one admitted label. It shares the layer, the identity
// space and the bound with the drawn strokes, so an eraser names a label the
// same way it names a stroke.
func (s *Session) applyInkText(c HumanInkTextCommand, issuer uint8, tick uint32) {
	if s == nil || c.Text == "" || len(c.Text) > seatMaxInkTextBytes {
		return
	}
	s.pushInk(frame.InkStroke{Owner: issuer, Mode: InkText, Points: []frame.InkPoint{
		{X: c.Point.X, Y: c.Point.Y, Z: c.Point.Z},
	}, Text: c.Text, Tick: tick})
}

// pushInk gives one annotation its identity and appends it, dropping the oldest
// whole annotation once the layer is full.
func (s *Session) pushInk(stroke frame.InkStroke) {
	l := &s.ink
	l.next++
	stroke.ID = l.next
	l.strokes = append(l.strokes, stroke)
	if len(l.strokes) > inkMaxStrokes {
		l.strokes = append(l.strokes[:0], l.strokes[len(l.strokes)-inkMaxStrokes:]...)
	}
}

// eraseInk removes one annotation by (owner, id). A seat erases its own
// strokes and its allies': the layer is shared within an alliance.
func (s *Session) eraseInk(c HumanInkEraseCommand, issuer uint8, tick uint32) {
	if s == nil || !s.InkVisibleTo(c.Owner, issuer) {
		return
	}
	l := &s.ink
	for i := range l.strokes {
		if l.strokes[i].Owner == c.Owner && l.strokes[i].ID == c.ID {
			l.strokes = append(l.strokes[:i], l.strokes[i+1:]...)
			return
		}
	}
}

// InkVisibleTo reports whether an annotation by owner is shown to viewer: the
// owner's own row must declare the viewer an ally, the rule the sensor phase
// uses for units [05 R-SHARE-01 §1]. A slot always sees its own strokes; a
// camera outside the seat table — a campaign film, a replay watched by a
// spectator — has no alliance row to filter through and sees every stroke,
// which is what makes a recording show the annotations the match carried.
func (s *Session) InkVisibleTo(owner, viewer uint8) bool {
	if owner == viewer {
		return true
	}
	if s == nil || s.Econ == nil {
		return false
	}
	if int(viewer) >= len(s.Econ.Players) {
		return true
	}
	if int(owner) >= len(s.Econ.Players) {
		return false
	}
	allies := s.Econ.Players[owner].Allies
	return int(viewer) < len(allies) && allies[viewer]
}

// inkFrameStatus is the committed annotation layer.
func (s *Session) inkFrameStatus(tick uint32) []frame.InkStroke {
	if s == nil || len(s.ink.strokes) == 0 {
		return nil
	}
	return s.ink.strokes
}
