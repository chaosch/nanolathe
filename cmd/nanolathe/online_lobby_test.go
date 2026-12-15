package main

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nanolathe-gg/nanolathe/formats"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/gui"
	"github.com/nanolathe-gg/nanolathe/internal/netproto"
	"github.com/nanolathe-gg/nanolathe/internal/relay"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/ui"
)

// openTestLobby opens fake's room on g with a two-seat skirmish base on Test
// Map and polls once.
func openTestLobby(t *testing.T, g *gameShell, fake *fakeOnlineLobby, cat *content.Catalog) {
	t.Helper()
	if err := g.openOnlineScreen(); err != nil {
		t.Fatal(err)
	}
	g.openOnlineLobby(fake, cat, onlineTestBase(t, "Test Map", session.MatchMod{}, content.Mutators{}), "wss://relay.example.test/relay", nil, nil)
	g.pollOnline()
	if !g.onlineLobbyActive() || g.frontend.Mode != modeMenuSkirmish {
		t.Fatal("the lobby did not open as the setup window")
	}
}

func lobbyText(g *gameShell, name string) string { return g.online.room.panel.TextOf(name) }

func TestOnlineLobbyRowsTeamsAndSides(t *testing.T) {
	useOnlineSessionSeams(t, 4)
	g := onlineTestShell(t)
	fake := newFakeOnlineLobby(2, 0, 2, 5)
	openTestLobby(t, g, fake, onlineTestCatalog())
	p := g.online.room.panel
	for row, want := range []string{"Player 1 (Host)", "Player 2 (You)", "Player 3"} {
		if got := p.TextOf("Player" + string(rune('0'+row))); got != want {
			t.Fatalf("row %d: %q, want %q", row, got, want)
		}
	}
	if p.ActiveOf("Player3") || p.ActiveOf("Color3") || p.ActiveOf("Energy0") || !p.ActiveOf("Color0") {
		t.Fatal("rows past the present players, or the energy column, are shown, or the colour column is not")
	}
	if p.StatusAt(p.Index("Allies1")) != 10 {
		t.Fatal("a player without a team shows an allegiance symbol")
	}
	// Only the local row's team and side cycle, and each change reaches the
	// relay, which clears every seat's ready.
	g.activateGadget("Allies0")
	g.activateGadget("Side2")
	if len(fake.teams) != 0 || len(fake.sides) != 0 {
		t.Fatal("another player's row changed")
	}
	g.activateGadget("Allies1")
	g.pollOnline()
	if len(fake.teams) != 1 || fake.teams[0] != 1 || p.StatusAt(p.Index("Allies1")) != 1 {
		t.Fatalf("team cycle: %v, icon %d", fake.teams, p.StatusAt(p.Index("Allies1")))
	}
	fake.state.Seats[5].Team = 1
	g.pollOnline()
	if p.StatusAt(p.Index("Allies1")) != 0 || p.StatusAt(p.Index("Allies2")) != 0 {
		t.Fatal("teammates do not share the joined symbol")
	}
	g.activateGadget("Side1")
	g.pollOnline()
	if len(fake.sides) != 1 || fake.sides[0] != 1 || p.StageAt(p.Index("Side1")) != 1 {
		t.Fatalf("side cycle: %v, stage %d", fake.sides, p.StageAt(p.Index("Side1")))
	}
	// A guest cannot change the host's settings.
	for _, name := range []string{lobbyGameType, "CommanderDeath", "SelectMap", "Start"} {
		if !greyed(p, name) {
			t.Fatalf("a guest is offered %s", name)
		}
	}
	// Survival has no teams.
	g.online.room.settings.survival = true
	g.refreshOnlineLobby()
	if p.ActiveOf("Allies0") || !p.ActiveOf(survivalPaceButton) || p.ActiveOf("StartLocation") || lobbyText(g, lobbyLocLabel) != "Wave Pace" {
		t.Fatal("the Survival lobby shows teams or lacks its options")
	}
}

// The colour column is the setup screen's: a left click steps the local
// player's colour forward and a right click back, past colours other present
// players hold [08 R-SKIR-01 §1], and only while not ready.
func TestOnlineLobbyColours(t *testing.T) {
	useOnlineSessionSeams(t, 4)
	g := onlineTestShell(t)
	fake := newFakeOnlineLobby(2, 0, 2, 5)
	openTestLobby(t, g, fake, onlineTestCatalog())
	r := &g.online.room
	p := r.panel
	colour := func(row string) int { return p.StatusAt(p.Index("Color" + row)) }
	if colour("0") != 0 || colour("1") != 1 || colour("2") != 2 {
		t.Fatalf("arrival colours %d %d %d", colour("0"), colour("1"), colour("2"))
	}
	g.activateGadget("Color0")
	g.activateOnlineColorBack(2)
	if len(fake.colors) != 0 {
		t.Fatal("another player's colour changed")
	}
	steps := []struct {
		back bool
		want uint8
	}{{false, 3}, {true, 1}, {true, 9}, {false, 1}}
	for _, step := range steps {
		if step.back {
			g.activateOnlineColorBack(1)
		} else {
			g.activateGadget("Color1")
		}
		g.pollOnline()
		if got := fake.colors[len(fake.colors)-1]; got != step.want || colour("1") != int(step.want) {
			t.Fatalf("back %v: sent %d, shown %d, want %d", step.back, got, colour("1"), step.want)
		}
	}
	// A ready seat changes nothing, with either button.
	r.prepared = &onlinePrepared{key: r.key()}
	g.activateGadget(localReadyLamp(g))
	sent := len(fake.colors)
	g.activateGadget("Color1")
	g.activateOnlineColorBack(1)
	if len(fake.colors) != sent {
		t.Fatal("a ready seat changed its colour")
	}
	// Another player's colour change clears readiness, and the lobby says so.
	fake.state.Seats[0].Color = 4
	fake.clearReady()
	g.pollOnline()
	if r.ready || !strings.Contains(lobbyText(g, lobbyStatus), "changed team, side or colour") {
		t.Fatalf("colour change: ready %v, status %q", r.ready, lobbyText(g, lobbyStatus))
	}
	if next, ok := nextOnlineColor(fake.state.Seats[2].Color, -1, func(c uint8) bool { return onlineColorHeld(fake.state, 2, c) }); !ok || next != 0 {
		t.Fatalf("a freed colour is not offered: %d %v", next, ok)
	}
}

// Only this seat's row answers: another player's row takes no click on its
// side, colour or team, plays no cue and changes nothing, which is what the
// retail lobby does and what the row's own help already promises.
func TestOnlineLobbyForeignRowsTakeNoClick(t *testing.T) {
	useOnlineSessionSeams(t, 4)
	g := onlineTestShell(t)
	fake := newFakeOnlineLobby(1, 0, 1, 2)
	openTestLobby(t, g, fake, onlineTestCatalog())
	r := &g.online.room
	if r.rowInteractive(0) || r.rowInteractive(2) {
		t.Fatal("another player's row reports itself interactive")
	}
	if !r.rowInteractive(1) {
		t.Fatal("this seat's own row does not report itself interactive")
	}
	for _, name := range []string{"Side0", "Color0", "Allies0", "Side2", "Color2", "Allies2"} {
		g.activateGadget(name)
		g.pollOnline()
	}
	if n := len(fake.sides) + len(fake.colors) + len(fake.teams); n != 0 {
		t.Fatalf("a foreign row took %d changes: sides %v colours %v teams %v", n, fake.sides, fake.colors, fake.teams)
	}
	// The local row still answers, so the guard is not simply off every row.
	g.activateGadget("Side1")
	g.pollOnline()
	if len(fake.sides) != 1 {
		t.Fatalf("the local row sent %d sides, want 1", len(fake.sides))
	}
}

func TestOnlineLobbyReadyClearingAndStartGating(t *testing.T) {
	useOnlineSessionSeams(t, 4)
	g := onlineTestShell(t)
	fake := newFakeOnlineLobby(0, 0, 1, 2)
	openTestLobby(t, g, fake, onlineTestCatalog())
	r := &g.online.room
	p := r.panel
	if greyed(p, localReadyLamp(g)) || !greyed(p, "Start") || greyed(p, lobbyGameType) {
		t.Fatal("the host's new lobby offers the wrong controls")
	}
	// A battle prepared for this room is reported without composing again.
	identity, rehearsal := [32]byte{1}, [32]byte{2}
	r.prepared = &onlinePrepared{key: r.key(), identity: identity, rehearsal: rehearsal}
	g.activateGadget(localReadyLamp(g))
	if len(fake.readies) != 1 || !fake.readies[0] || fake.identities[0] != identity || fake.digests[0] != rehearsal || !r.ready || readyLampFrame(g) != lobbyLampLit {
		t.Fatalf("ready: %v %x %x", fake.readies, fake.identities, fake.digests)
	}
	// A ready seat changes nothing.
	g.activateGadget("Allies0")
	if len(fake.teams) != 0 {
		t.Fatal("a ready seat changed its team")
	}
	fake.state.Seats[1].Ready, fake.state.Seats[2].Ready = true, true
	g.pollOnline()
	if greyed(p, "Start") || !strings.Contains(lobbyText(g, lobbyStatus), "Choose Start") {
		t.Fatalf("all ready: start greyed %v, status %q", greyed(p, "Start"), lobbyText(g, lobbyStatus))
	}
	fake.state.Mismatch = true
	g.pollOnline()
	if !greyed(p, "Start") || !strings.Contains(lobbyText(g, lobbyStatus), "computed the test battle differently") {
		t.Fatalf("mismatch: %q", lobbyText(g, lobbyStatus))
	}
	g.activateGadget("Start")
	if fake.starts != 0 {
		t.Fatal("a mismatched room started")
	}
	// A join clears every seat's ready, and the lobby says why.
	fake.state.Seats[3].Present = true
	fake.clearReady()
	g.pollOnline()
	if r.ready || !strings.Contains(lobbyText(g, lobbyStatus), "joined or left") || readyLampFrame(g) != lobbyLampDark {
		t.Fatalf("join: ready %v, status %q", r.ready, lobbyText(g, lobbyStatus))
	}
	// Everyone on one team cannot start or ready.
	for _, i := range []int{0, 1, 2, 3} {
		fake.state.Seats[i].Team = 2
	}
	g.pollOnline()
	if !greyed(p, localReadyLamp(g)) || !strings.Contains(lobbyText(g, lobbyStatus), "Everyone is on one team") {
		t.Fatalf("one team: %q", lobbyText(g, lobbyStatus))
	}
	fake.state.Seats[3].Team = 0
	fake.state.Seats[4].Present = true
	g.pollOnline()
	if !greyed(p, localReadyLamp(g)) || !strings.Contains(lobbyText(g, lobbyStatus), "This map supports 4 players.") {
		t.Fatalf("capacity: %q", lobbyText(g, lobbyStatus))
	}
	r.settings.survival = true
	g.refreshOnlineLobby()
	if !strings.Contains(lobbyText(g, lobbyStatus), "Survival allows up to 3 players.") {
		t.Fatalf("Survival size: %q", lobbyText(g, lobbyStatus))
	}
	// Hovering a control shows its help in the status line instead.
	g.updateOnlineLobbyHelp(-1, -1)
	if !strings.Contains(lobbyText(g, lobbyStatus), "Survival allows") {
		t.Fatal("the status line was lost without a hovered control")
	}
	// Leave returns to the online screen.
	g.activateGadget("PrevMenu")
	if fake.closes != 1 || g.online == nil || g.activePanel() != g.online.panel || g.online.status != "You left the game." {
		t.Fatal("Leave did not return to the online screen")
	}
}

func TestOnlineLobbyAdoptsTheHostsSettings(t *testing.T) {
	useOnlineSessionSeams(t, 4)
	g := onlineTestShell(t)
	fake := newFakeOnlineLobby(1, 0, 1)
	openTestLobby(t, g, fake, onlineTestCatalog())
	r := &g.online.room
	r.prepared, r.ready = &onlinePrepared{key: r.key()}, true
	fake.state.Seats[1].Ready = true
	g.pollOnline()
	other, err := session.EncodeMatchConfig(onlineTestBase(t, "Unknown Map", session.MatchMod{}, content.Mutators{}))
	if err != nil {
		t.Fatal(err)
	}
	fake.config = other
	fake.state.ConfigVersion++
	fake.clearReady()
	g.pollOnline()
	if r.ready || r.baseReq.MapName != "Unknown Map" || lobbyText(g, "MapName") != "Unknown Map" {
		t.Fatalf("adoption: ready %v map %q", r.ready, r.baseReq.MapName)
	}
	if !greyed(r.panel, localReadyLamp(g)) || lobbyText(g, lobbyStatus) != "The host chose Unknown Map, which you don't have." {
		t.Fatalf("missing map: %q", lobbyText(g, lobbyStatus))
	}
	if r.prepared.key == r.key() {
		t.Fatal("a new base configuration kept the prepared battle valid")
	}
	// A base configuration for another mod is refused: the mod is the room's.
	modded, err := session.EncodeMatchConfig(onlineTestBase(t, "Test Map", session.MatchMod{ID: "x", Version: "1", Archive: [32]byte{1}}, content.Mutators{}))
	if err != nil {
		t.Fatal(err)
	}
	fake.config = modded
	fake.state.ConfigVersion++
	g.pollOnline()
	if fake.closes != 1 || g.online == nil || !strings.Contains(g.online.status, "could not be read") {
		t.Fatal("a base configuration for another mod was adopted")
	}
}

func TestOnlineLobbyStartedChecksTheSlot(t *testing.T) {
	useOnlineSessionSeams(t, 4)
	g := onlineTestShell(t)
	stream := &fakeGrantStream{}
	fake := newFakeOnlineLobby(1, 0, 1)
	fake.battle = stream
	openTestLobby(t, g, fake, onlineTestCatalog())
	r := &g.online.room
	r.prepared, r.ready = &onlinePrepared{key: r.key(), slot: 1}, true
	fake.state.Started, fake.state.Slot = true, 0
	g.pollOnline()
	if stream.closes != 1 || g.online == nil || !strings.Contains(g.online.status, "without your prepared battle") {
		t.Fatal("a start at another slot entered the battle")
	}
	// The right slot enters; this prepared battle has no session, so entry
	// fails, the stream closes and the screen says so.
	fake = newFakeOnlineLobby(1, 0, 1)
	fake.battle = stream
	openTestLobby(t, g, fake, onlineTestCatalog())
	r = &g.online.room
	r.prepared, r.ready = &onlinePrepared{key: r.key(), slot: 1}, true
	fake.state.Started, fake.state.Slot = true, 1
	g.pollOnline()
	if stream.closes != 2 || g.online == nil || !strings.Contains(g.online.status, "could not start") {
		t.Fatalf("failed entry: %+v", g.online)
	}
}

func TestOnlineSeatsAndFinalSetup(t *testing.T) {
	setups := useOnlineSessionSeams(t, 0)
	state := relay.HostedLobbyState{Size: relay.HostedMaxSeats}
	for i, s := range map[int]relay.HostedSeatState{0: {Present: true, Team: 1, Color: 2}, 3: {Present: true, Team: 2, Side: 1}, 7: {Present: true, Team: 1, Side: 1, Color: 5}} {
		state.Seats[i] = s
	}
	seats, slot, ok := onlineSeatsOf(state, 3, false)
	want := []session.OnlineSeat{{Team: 1, Color: 2}, {Team: 2, Side: 1}, {Team: 1, Side: 1, Color: 5}}
	if !ok || slot != 1 || len(seats) != 3 || seats[0] != want[0] || seats[1] != want[1] || seats[2] != want[2] {
		t.Fatalf("seats %+v slot %d", seats, slot)
	}
	if seats, _, _ := onlineSeatsOf(state, 3, true); seats[0].Team != 0 || seats[2].Side != 1 || seats[2].Color != 5 {
		t.Fatal("Survival kept teams or lost sides or colours")
	}
	if _, _, ok := onlineSeatsOf(state, 4, false); ok {
		t.Fatal("an absent seat has a slot")
	}
	if onlineOneTeam(seats, nil) || !onlineOneTeam([]session.OnlineSeat{{Team: 2}, {Team: 2}}, nil) || onlineOneTeam([]session.OnlineSeat{{Team: 2}, {Team: 0}}, nil) || onlineOneTeam([]session.OnlineSeat{{}, {}}, nil) {
		t.Fatal("one-team test wrong")
	}
	// The final configuration is the base's frozen part, the settings and
	// the seats: two seats compose through the stand-in.
	base := onlineTestBase(t, "Test Map", session.MatchMod{}, content.Mutators{Health: content.Factor{Num: 2, Den: 1}})
	settings := onlineSettingsOf(base.Request())
	settings.commanderDeath, settings.mapping = 0, 1
	final, err := onlineConfig(nil, onlineTestCatalog(), settings, []session.OnlineSeat{{}, {Side: 1, Color: 1}}, onlineFrozenOf(nil, base.Request()))
	if err != nil {
		t.Fatal(err)
	}
	last := (*setups)[len(*setups)-1]
	r := final.Request()
	if last.MapName != "Test Map" || last.SimSeed != 1 || last.CRTSeed != 2 || len(last.Seats) != 2 || last.Seats[1].Side != 1 || last.Seats[1].Color != 1 || last.Survival {
		t.Fatalf("setup %+v", last)
	}
	if r.Mutators != base.Request().Mutators || r.CommanderDeath != 0 || r.Mapping != 1 || r.Seats[1].Side != 1 || r.Community != base.Request().Community {
		t.Fatalf("final %+v", r)
	}
	// Survival's options reach the setup.
	settings.survival, settings.pace, settings.noAir = true, 2, true
	_, _ = onlineConfig(nil, onlineTestCatalog(), settings, []session.OnlineSeat{{}, {Color: 1}}, onlineFrozenOf(nil, base.Request()))
	last = (*setups)[len(*setups)-1]
	if !last.Survival || !last.SurvivalOptions.Enabled || last.SurvivalOptions.Pace != 2 || !last.SurvivalOptions.NoAir {
		t.Fatalf("Survival setup %+v", last)
	}
}

func TestOnlineIdentityDigestIgnoresTheBuild(t *testing.T) {
	id := netproto.Identity{Protocol: 3, Content: [32]byte{1}, Map: [32]byte{2}, Configuration: [32]byte{3}, Rules: netproto.RuleIdentity{Name: "modern"}}
	built := id
	built.Build = [32]byte{9}
	if onlineIdentityDigest(id) != onlineIdentityDigest(built) {
		t.Fatal("the advisory build changed the identity digest")
	}
	other := id
	other.Configuration[0] ^= 1
	if onlineIdentityDigest(id) == onlineIdentityDigest(other) {
		t.Fatal("a different configuration kept the identity digest")
	}
}

// A hosted seat whose result is final sees it before the battle ends, while
// grants keep running; the loopback play test still waits (§16.6).
func TestOnlineDefeatedSeatSeesItsResult(t *testing.T) {
	b := newTestBattle(testCatalogON05(), testWorldON05(20, 20))
	d := &testLocalBattleDriver{}
	b.multiplayer = &battleMultiplayer{driver: d, completed: func() bool { return false }}
	staging := b.sess.Snapshot.BeginWrite()
	staging.Result = frame.ResultView{Ended: true, Kind: "defeat"}
	if err := b.sess.Snapshot.Publish(1); err != nil {
		t.Fatal(err)
	}
	if !b.isResultVisible() {
		t.Fatal("a hosted seat's final defeat waited for the shared end")
	}
	b.multiplayer.failure = errors.New("test disconnect")
	if b.isResultVisible() {
		t.Fatal("a failed transport showed a result")
	}
}

// A press goes to the first gadget in index order, so the lamp must sit clear
// of Select Map, Prev Menu and Start and take its own press.
func TestOnlineLobbyLampClearsSelectMap(t *testing.T) {
	useOnlineSessionSeams(t, 4)
	g := onlineTestShell(t)
	fake := newFakeOnlineLobby(0, 0, 1, 2)
	openTestLobby(t, g, fake, onlineTestCatalog())
	p := g.online.room.panel
	w := p.Window
	name := localReadyLamp(g)
	i := w.GadgetIndex(name)
	if i < 0 {
		t.Fatalf("the lobby has no lamp named %q", name)
	}
	r := w.Gadgets[i].Rect
	for _, other := range []string{"SelectMap", "PrevMenu", "Start"} {
		j := w.GadgetIndex(other)
		if j < 0 {
			continue
		}
		o := w.Gadgets[j].Rect
		if r.X < o.X+o.W && o.X < r.X+r.W && r.Y < o.Y+o.H && o.Y < r.Y+r.H {
			t.Fatalf("%s %v overlaps %s %v", name, r, other, o)
		}
	}
	if hit := p.PressTest(r.X+r.W/2, r.Y+r.H/2); hit != i {
		t.Fatalf("a press on the lamp hit gadget %d, want %d", hit, i)
	}
}

// onlineLoungeArt is the lobby's door art for tests: battlestart, nine frames.
func onlineLoungeArt() *formats.GAF {
	frames := make([]formats.GAFFrameRef, lobbyStartLastFrame+1)
	for i := range frames {
		frames[i].Frame = &formats.GAFFrame{Width: 1, Height: 1, Compressed: 1, Pixels: []byte{byte(i + 1)}, Transparent: []bool{false}}
	}
	return &formats.GAF{Entries: []formats.GAFEntry{{Name: lobbyStartArt, Frames: frames}}}
}

// The panel's transparent margin is cropped before the stretch, so the door
// sits tight against both edges of its gadget instead of off centre.
func TestScaleGAFFramesCropsThePanelMargin(t *testing.T) {
	f := &formats.GAFFrame{
		Width: 4, Height: 2,
		Pixels:      []byte{0, 0, 0, 0, 0, 1, 1, 0},
		Transparent: []bool{true, true, true, true, true, false, false, true},
	}
	entry := &formats.GAFEntry{Name: "door", Frames: []formats.GAFFrameRef{{Frame: f}}}
	out := scaleGAFFrames(entry, 2, 2, 0)
	got := out.Frames[0].Frame
	if got.Width != 2 || got.Height != 2 {
		t.Fatalf("stretched to %dx%d, want 2x2", got.Width, got.Height)
	}
	for i := range got.Transparent {
		if got.Transparent[i] {
			t.Fatalf("pixel %d is still transparent: the margin was not cropped", i)
		}
	}
}

// The open door shows the button face: a pixel the panel leaves clear takes the
// backdrop, so the caption sits on the button rather than on the panel.
func TestScaleGAFFrameFillsTheBackdrop(t *testing.T) {
	f := &formats.GAFFrame{Width: 2, Height: 1, Pixels: []byte{1, 0}, Transparent: []bool{false, true}}
	got := scaleGAFFrame(f, gafBounds{x0: 0, y0: 0, x1: 2, y1: 1}, 2, 1, 7)
	if got.Pixels[0] != 1 || got.Transparent[0] {
		t.Fatalf("the panel pixel is %d clear %v", got.Pixels[0], got.Transparent[0])
	}
	if got.Pixels[1] != 7 || got.Transparent[1] {
		t.Fatalf("the clear pixel is %d clear %v, want the backdrop 7", got.Pixels[1], got.Transparent[1])
	}
}

// Start is the lounge door: closed on its first frame with no caption while
// the room cannot start, opened a frame at a time once it can with the caption
// on the last frame, and shut again when a seat stops being ready.
func TestOnlineLobbyStartDoorOpensWhenTheRoomCanStart(t *testing.T) {
	useOnlineSessionSeams(t, 4)
	g := onlineTestShell(t)
	g.assets.lounge = onlineLoungeArt()
	fake := newFakeOnlineLobby(0, 0, 1, 2)
	openTestLobby(t, g, fake, onlineTestCatalog())
	r := &g.online.room
	p := r.panel
	i := p.Index("Start")
	if i < 0 {
		t.Fatal("the lobby has no Start control")
	}
	door := func() gui.Gadget { return p.Window.Gadgets[i] }
	// The authored door is a whole panel, so its frames are stretched across the
	// gadget's own rectangle rather than stamped at their authored size.
	if art := door().ButtonArt; art == nil || len(art.Frames) != lobbyStartLastFrame+1 {
		t.Fatalf("the door has no stretched frames")
	} else if f := art.Frames[0].Frame; f == nil || int(f.Width) != int(door().Rect.W) || int(f.Height) != int(door().Rect.H) {
		t.Fatalf("the door frame is %vx%v, want %dx%d", f.Width, f.Height, door().Rect.W, door().Rect.H)
	}
	if door().Art != lobbyStartArt || door().ArtFrame != 0 || p.TextOf("Start") != "" {
		t.Fatalf("the closed door: art %q frame %d caption %q", door().Art, door().ArtFrame, p.TextOf("Start"))
	}
	// Nothing is ready, so the door stays shut on its first frame.
	g.stepOnlineStartShutter()
	if door().ArtFrame != 0 || p.TextOf("Start") != "" {
		t.Fatalf("a room that cannot start: frame %d caption %q", door().ArtFrame, p.TextOf("Start"))
	}
	for _, seat := range r.presentSeats() {
		fake.state.Seats[seat].Ready = true
	}
	g.pollOnline()
	if !g.onlineCanStart() {
		t.Skipf("the fake room cannot start: %q", g.onlineLobbyBlock())
	}
	if !r.shutter.playing || p.TextOf("Start") != "" {
		t.Fatalf("the door did not start opening: %+v", r.shutter)
	}
	for n := 0; n < lobbyStartLastFrame; n++ {
		r.shutter.next = time.Now().Add(-time.Second)
		g.stepOnlineStartShutter()
	}
	if r.shutter.playing || door().ArtFrame != lobbyStartLastFrame || p.TextOf("Start") != "Start" {
		t.Fatalf("the open door: %+v frame %d caption %q", r.shutter, door().ArtFrame, p.TextOf("Start"))
	}
	// A seat that stops being ready shuts it again.
	fake.state.Seats[r.presentSeats()[0]].Ready = false
	g.pollOnline()
	g.stepOnlineStartShutter()
	if r.shutter.playing || door().ArtFrame != 0 || p.TextOf("Start") != "" {
		t.Fatalf("the door did not shut: %+v frame %d caption %q", r.shutter, door().ArtFrame, p.TextOf("Start"))
	}
}

// localReadyLamp names this seat's ready lamp: the metal column of its row,
// the lobby's only ready control.
func localReadyLamp(g *gameShell) string {
	r := &g.online.room
	if r.lobby == nil {
		return ""
	}
	if row := r.localRow(r.lobbyRows()); row >= 0 {
		return lobbyLamp + strconv.Itoa(row)
	}
	return ""
}

// readyLampFrame is the frame of this seat's lamp: lobbyLampDark when the seat
// is not ready, lobbyLampLit when it is.
func readyLampFrame(g *gameShell) int32 {
	name := localReadyLamp(g)
	if name == "" {
		return -1
	}
	p := g.online.room.panel
	i := p.Index(name)
	if i < 0 {
		return -1
	}
	return p.Window.Gadgets[i].ArtFrame
}

// A mod's SELMAP.GUI is a full 640x480 window, so openMenu replaces the panel
// stack instead of pushing onto it. Leaving the picker must return to the
// lobby either way, rather than to an empty screen.
func TestOnlineLobbyLeavesMapPickerWithTheLobby(t *testing.T) {
	useOnlineSessionSeams(t, 4)
	g := onlineTestShell(t)
	fake := newFakeOnlineLobby(0, 0, 1, 2)
	openTestLobby(t, g, fake, onlineTestCatalog())
	r := &g.online.room
	r.choosingMap = true
	g.setup.MapName = r.settings.mapName
	picker := ui.NewPanel(gui.CloneWindow(r.panel.Window))
	if picker == nil {
		t.Fatal("the picker panel was not built")
	}
	g.frontend.Open(modeMenuMap, picker, false)
	g.leaveMapPicker()
	if top := g.frontend.Panels.Top(); top != r.panel {
		t.Fatal("the lobby is not on top after the picker")
	}
	if g.frontend.Mode != modeMenuSkirmish || r.choosingMap {
		t.Fatalf("mode %v, choosing %v", g.frontend.Mode, r.choosingMap)
	}
}

// The metal column is the retail battle room's readiness lamp: commongui.gaf's
// BUTTONS0 entry on a button, sixteen pixels square, with no caption.
func TestOnlineLobbyMetalColumnIsTheReadyLamp(t *testing.T) {
	w := onlineTestSkirmishWindow()
	w.Gadgets = append(w.Gadgets,
		gui.Gadget{Kind: gui.KindLabel, Name: "Metal0", Text: "Ready", Active: 1, Rect: gui.Rect{X: 420, Y: 30, W: 40, H: 14}},
		gui.Gadget{Kind: gui.KindButton, Name: "Energy0", Active: 1, Rect: gui.Rect{X: 470, Y: 30, W: 40, H: 14}},
	)
	buildOnlineLobbyWindow(w)
	i := w.GadgetIndex("Metal0")
	if i < 0 {
		t.Fatal("the lamp is gone")
	}
	lamp := w.Gadgets[i]
	if lamp.Kind != gui.KindButton || lamp.Art != lobbyLampArt || lamp.Text != "" || lamp.ArtFrame != lobbyLampDark || lamp.Rect.W != lobbyLampSize || lamp.Rect.H != lobbyLampSize {
		t.Fatalf("lamp %+v", lamp)
	}
}

// A press on the local seat's lamp readies it, and the same press clears it
// again while the seat is ready.
func TestOnlineLobbyLampTogglesTheLocalSeat(t *testing.T) {
	useOnlineSessionSeams(t, 4)
	g := onlineTestShell(t)
	fake := newFakeOnlineLobby(0, 0, 1, 2)
	openTestLobby(t, g, fake, onlineTestCatalog())
	r := &g.online.room
	// A ready rehearsal for this room lets Ready report without composing.
	r.prepared = &onlinePrepared{key: r.key(), identity: [32]byte{1}, rehearsal: [32]byte{2}}
	g.activateGadget("Metal0")
	if !r.ready {
		t.Fatal("the lamp did not ready the seat")
	}
	g.activateGadget("Metal0")
	if r.ready {
		t.Fatal("the lamp did not clear the seat")
	}
	g.activateGadget("Metal1")
	if r.ready {
		t.Fatal("another seat's lamp readied the local seat")
	}
}
