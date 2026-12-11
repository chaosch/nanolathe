package replay_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/community"
	"github.com/nanolathe-gg/nanolathe/internal/gameplay"
	"github.com/nanolathe-gg/nanolathe/internal/headless"
	"github.com/nanolathe-gg/nanolathe/internal/replay"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// TestInkAnnotationRecordsAndPlaysBack: a stroke drawn in a battle rides the
// recorded command stream and comes back on the playback frame, which is the
// one source both drawing layers read. The layer is presentation only, so the
// recording's checksums are untouched.
func TestInkAnnotationRecordsAndPlaysBack(t *testing.T) {
	fs := portableFS(t)
	cfg := session.DirectSkirmishConfig(portableMap)
	cfg.Gameplay, cfg.UnitLimit, cfg.Location = gameplay.Modern, 20, 1
	zero := 0
	request := headless.FreshBattleRequest{Kind: headless.ScenarioSkirmish, Map: portableMap, Skirmish: cfg, Gameplay: gameplay.Modern,
		CommunitySources: session.CommunitySources{Player: community.Overrides{UnitLimit: &zero}},
		SimulationSeed:   7, CRTSeed: 11, FS: fs, LocalOwner: -1}
	composed, err := headless.ComposeFreshBattle(request)
	if err != nil {
		t.Fatal(err)
	}
	s := composed.Session
	config, err := headless.MatchConfigForFreshBattle(request, session.MatchRoomInputs{})
	if err != nil {
		t.Fatal(err)
	}
	header, err := replay.SinglePlayerHeader(s, config)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w, err := replay.NewWriter(&buf, header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := replay.NewSessionRecorder(w, s); err != nil {
		skipUntilSessionRecords(t, err)
		t.Fatal(err)
	}
	for range 8 {
		if plan := s.PrepareStep(s.Clock.ScaledAnchor); plan.Runs() {
			s.ExecuteStep(plan)
			break
		}
	}
	owner := s.LocalOwner
	point := func(x, z int32) session.CommandPoint {
		return session.CommandPoint{X: numeric.Fixed(x) << 16, Z: numeric.Fixed(z) << 16}
	}
	draw := session.HumanCommand{Kind: session.HumanInk, Ink: session.HumanInkCommand{Mode: session.InkStroke,
		Points: []session.CommandPoint{point(200, 200), point(240, 200), point(240, 240)}}}
	if err := s.EnqueueHumanCommand(draw); err != nil {
		t.Fatal(err)
	}
	for range 16 {
		s.ExecuteStep(s.PrepareStep(s.Clock.ScaledAnchor + 1))
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := w.Stopped(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(replay.EndLeft); err != nil {
		t.Fatal(err)
	}

	r, err := replay.NewReader(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	ps, err := replay.Compose(r.Header(), replay.Content{FS: fs})
	if err != nil {
		t.Fatal(err)
	}
	p, err := replay.NewPlayer(ps, r)
	if err != nil {
		t.Fatal(err)
	}
	seen, seenOwner := 0, uint8(255)
	for {
		if _, err := p.Step(1); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("playback: %v", err)
		}
		if f := ps.Snapshot.Current(); f != nil && len(f.Ink) > 0 {
			seen, seenOwner = len(f.Ink), f.Ink[0].Owner
		}
	}
	if seen == 0 {
		t.Fatal("the playback carries no annotation")
	}
	if seenOwner != owner {
		t.Fatalf("the playback stroke belongs to seat %d, want %d", seenOwner, owner)
	}
}

// TestInkEraseRecordsAndPlaysBack: the eraser rides the same stream, so a
// recording's playback shows the stroke while it stood and none afterwards.
func TestInkEraseRecordsAndPlaysBack(t *testing.T) {
	fs := portableFS(t)
	cfg := session.DirectSkirmishConfig(portableMap)
	cfg.Gameplay, cfg.UnitLimit, cfg.Location = gameplay.Modern, 20, 1
	zero := 0
	request := headless.FreshBattleRequest{Kind: headless.ScenarioSkirmish, Map: portableMap, Skirmish: cfg, Gameplay: gameplay.Modern,
		CommunitySources: session.CommunitySources{Player: community.Overrides{UnitLimit: &zero}},
		SimulationSeed:   7, CRTSeed: 11, FS: fs, LocalOwner: -1}
	composed, err := headless.ComposeFreshBattle(request)
	if err != nil {
		t.Fatal(err)
	}
	s := composed.Session
	config, err := headless.MatchConfigForFreshBattle(request, session.MatchRoomInputs{})
	if err != nil {
		t.Fatal(err)
	}
	header, err := replay.SinglePlayerHeader(s, config)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w, err := replay.NewWriter(&buf, header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := replay.NewSessionRecorder(w, s); err != nil {
		skipUntilSessionRecords(t, err)
		t.Fatal(err)
	}
	for range 8 {
		if plan := s.PrepareStep(s.Clock.ScaledAnchor); plan.Runs() {
			s.ExecuteStep(plan)
			break
		}
	}
	point := func(x, z int32) session.CommandPoint {
		return session.CommandPoint{X: numeric.Fixed(x) << 16, Z: numeric.Fixed(z) << 16}
	}
	draw := session.HumanCommand{Kind: session.HumanInk, Ink: session.HumanInkCommand{Mode: session.InkLine,
		Points: []session.CommandPoint{point(200, 200), point(240, 240)}}}
	if err := s.EnqueueHumanCommand(draw); err != nil {
		t.Fatal(err)
	}
	s.ExecuteStep(s.PrepareStep(s.Clock.ScaledAnchor + 1))
	layer := s.Snapshot.Current().Ink
	if len(layer) != 1 {
		t.Fatalf("drawn layer holds %d strokes, want 1", len(layer))
	}
	erase := session.HumanCommand{Kind: session.HumanInkErase, InkErase: session.HumanInkEraseCommand{
		Owner: layer[0].Owner, ID: layer[0].ID}}
	if err := s.EnqueueHumanCommand(erase); err != nil {
		t.Fatal(err)
	}
	for range 8 {
		s.ExecuteStep(s.PrepareStep(s.Clock.ScaledAnchor + 1))
	}
	if got := s.Snapshot.Current().Ink; len(got) != 0 {
		t.Fatalf("layer after the erase holds %+v", got)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := w.Stopped(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(replay.EndLeft); err != nil {
		t.Fatal(err)
	}

	r, err := replay.NewReader(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	ps, err := replay.Compose(r.Header(), replay.Content{FS: fs})
	if err != nil {
		t.Fatal(err)
	}
	p, err := replay.NewPlayer(ps, r)
	if err != nil {
		t.Fatal(err)
	}
	sawStroke, last := false, 0
	for {
		if _, err := p.Step(1); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("playback: %v", err)
		}
		if f := ps.Snapshot.Current(); f != nil {
			if len(f.Ink) > 0 {
				sawStroke = true
			}
			last = len(f.Ink)
		}
	}
	if !sawStroke {
		t.Fatal("the playback never showed the stroke")
	}
	if last != 0 {
		t.Fatalf("the playback ends with %d strokes, want none", last)
	}
}
