package session

// What the "+hp" line reports for the selected units: which transport
// callbacks a hull's own script answers, which attach piece the hold is on, and
// which sibling pieces under that point a several-piece deck can use. Read-only
// on purpose -- it never queries the script, so pressing it cannot move a hang
// piece.

import (
	"fmt"
	"strings"

	"github.com/nanolathe-gg/nanolathe/internal/cob"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/units"
)

// transportPieceTableMax bounds the piece table so one selected hull cannot
// flood the message ring.
const transportPieceTableMax = 48

// transportCallbackMarks lists the transport callbacks a script may answer, in
// the order the line prints them: "+" answered, "-" not authored.
var transportCallbackMarks = []string{
	"QueryTransport", "BeginTransport", "EndTransport",
	"TransportPickup", "TransportDrop", "TransportPickup2", "TransportDrop2",
}

// HardpointDebugLines describes each selected unit the way the transport
// executors see it:
//
//	#12 cormat fly=true bridge=true marks=--+---- piece=3(body) y=-2 run=[hook1 hook2]
//
// The callback marks are the seven transport names in transportCallbackMarks
// order, the piece is the hold's own attach piece with its model piece name,
// and the run is the sibling pieces under that piece's parent -- the hardpoints
// a several-piece deck spreads over. An empty run means the hull offers no
// sibling points and every piece composes to the one point.
func (s *Session) HardpointDebugLines(handles []pool.Handle) []string {
	if s == nil || s.Units == nil {
		return nil
	}
	out := make([]string, 0, len(handles))
	for _, h := range handles {
		u := s.Units.Unit(h)
		if u == nil || u.Def == nil {
			continue
		}
		var marks strings.Builder
		binding := u.COBBinding()
		for _, name := range transportCallbackMarks {
			answered := false
			if binding != nil && binding.Program != nil {
				_, answered = binding.Program.Scripts[name]
			}
			if answered {
				marks.WriteByte('+')
			} else {
				marks.WriteByte('-')
			}
		}
		piece := int16(-1)
		for _, cargo := range u.Attachment.Cargo {
			if held := s.Units.Unit(cargo); held != nil {
				piece = int16(held.Attachment.AttachPiece)
				break
			}
		}
		pieceName := "-"
		run := "-"
		// hangY is the attach piece's own height above the unit origin, in
		// cells: a belly point reads negative and a point that rests on the
		// fuselage reads positive, which is what tells the two apart without
		// knowing the hull.
		hangY := int64(0)
		if binding != nil && binding.Model != nil && piece >= 0 && int(piece) < len(binding.PieceMap) {
			if m := binding.PieceMap[piece]; m >= 0 && m < len(binding.Model.Pieces) {
				pieceName = binding.Model.Pieces[m].Name
				if origin, ok := binding.ComposePiece(int(piece), u.Move.Heading, u.Move.Pitch, u.Move.Bank); ok {
					hangY = int64(origin[1]) >> 20
				}
				if parent := binding.Model.Pieces[m].Parent; parent >= 0 && parent < len(binding.Model.Pieces) {
					names := make([]string, 0, len(binding.Model.Pieces[parent].Children))
					for _, child := range binding.Model.Pieces[parent].Children {
						names = append(names, binding.Model.Pieces[child].Name)
					}
					if len(names) > 0 {
						run = "[" + strings.Join(names, " ") + "]"
					}
				}
			}
		}
		out = append(out, fmt.Sprintf("#%d %s fly=%v bridge=%v marks=%s piece=%d(%s) y=%+d run=%s",
			uint32(h), u.Def.UnitName, u.Def.CanFly, binding != nil, marks.String(), piece, pieceName, hangY, run))
		out = append(out, transportPieceTable(u, binding)...)
	}
	return out
}

// transportPieceTable lists the pieces that carry geometry, with the height
// each one sits at above the unit origin in cells. A hull that hangs its cargo
// along two rows beside the fuselage shows up here as an even run of small
// pieces at the same negative height; a hull whose only low piece is its own
// body has none.
func transportPieceTable(u *units.Unit, binding *cob.Binding) []string {
	if u == nil || u.Def == nil || !u.Def.CanFly || binding == nil || binding.Model == nil {
		return nil
	}
	model := binding.Model
	out := make([]string, 0, len(model.Pieces))
	for index := range model.Pieces {
		if len(model.Pieces[index].Primitives) == 0 {
			continue
		}
		height := int64(0)
		if cobPiece, ok := binding.COBPieceOf(index); ok {
			if point, placed := binding.ComposePiece(cobPiece, u.Move.Heading, u.Move.Pitch, u.Move.Bank); placed {
				height = int64(point[1]) >> 20
			}
		}
		out = append(out, fmt.Sprintf("  . p%d %s y=%+d verts=%d kids=%d",
			index, model.Pieces[index].Name, height, len(model.Pieces[index].Vertices), len(model.Pieces[index].Children)))
		if len(out) >= transportPieceTableMax {
			out = append(out, "  . (cut)")
			break
		}
	}
	return out
}
