package main

import (
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/camera"
	"github.com/nanolathe-gg/nanolathe/internal/frame"
	"github.com/nanolathe-gg/nanolathe/internal/input"
	"github.com/nanolathe-gg/nanolathe/internal/pool"
	"github.com/nanolathe-gg/nanolathe/internal/session"
	"github.com/nanolathe-gg/nanolathe/internal/sim/numeric"
)

// The panel is the only place a route is created, so its own arithmetic is what
// the gesture reads: "+" opens a line and arms its load end, each end's cell
// arms that end, and the delete cell drops the whole line.
func TestRoutePanelHitResolvesCells(t *testing.T) {
	h := &retailBattleHUD{}
	px, py, _, _ := routePanelRect(h)
	at := func(x, y int) (int, int) {
		return routePanelHit(h, int32(px+x), int32(py+y))
	}
	if row, part := at(routePanelNewX+2, 4); part != routePanelPartNew || row != -1 {
		t.Fatalf(`"+" resolved to row %d part %d, want the new-line part`, row, part)
	}
	slotY := routePanelHead + (routePanelRowH-routePanelSlotH)/2
	if row, part := at(routePanelPad+2, slotY+2); part != routePanelPartLoad || row != 0 {
		t.Fatalf("load cell resolved to row %d part %d, want row 0 load", row, part)
	}
	if row, part := at(routePanelSlot2X+2, slotY+2); part != routePanelPartDrop || row != 0 {
		t.Fatalf("drop cell resolved to row %d part %d, want row 0 drop", row, part)
	}
	if row, part := at(routePanelEyeX+2, slotY+2); part != routePanelPartLocate || row != 0 {
		t.Fatalf("locate cell resolved to row %d part %d, want row 0 locate", row, part)
	}
	if row, part := at(routePanelDelX+2, slotY+2); part != routePanelPartDelete || row != 0 {
		t.Fatalf("delete cell resolved to row %d part %d, want row 0 delete", row, part)
	}
	// Below the list, in the footer hint, nothing is a control.
	if _, part := at(routePanelPad+2, routePanelHeight-4); part != routePanelPartNone {
		t.Fatalf("footer resolved to part %d, want none", part)
	}
}

// One end off the ground leaves the line standing with its other end; only the
// second end takes the line, and with it every route standing on the pair.
func TestEraseKeepsTheLineUntilBothEndsAreGone(t *testing.T) {
	b := &battleSession{sess: &session.Session{}}
	r := [4]numeric.Fixed{0, 0, numeric.FixedFromInt(64), numeric.FixedFromInt(64)}
	b.routeRows[0].hasLoad, b.routeRows[0].load = true, r
	b.routeRows[0].hasDrop, b.routeRows[0].drop = true, r
	b.routeRows[0].addID(7)

	b.eraseRowEnd(0, routeBoxLoad)
	if b.routeRows[0].hasLoad || !b.routeRows[0].eraseLoad {
		t.Fatalf("erased load end still drawn: hasLoad=%v eraseLoad=%v", b.routeRows[0].hasLoad, b.routeRows[0].eraseLoad)
	}
	if b.routeRows[0].empty() || b.routeRows[0].nids != 1 {
		t.Fatalf("one end gone dropped the line: empty=%v nids=%d", b.routeRows[0].empty(), b.routeRows[0].nids)
	}
	if !b.routeRows[0].hasDrop {
		t.Fatal("erasing the load end also took the drop end off the ground")
	}

	b.eraseRowEnd(0, routeBoxDrop)
	if !b.routeRows[0].empty() {
		t.Fatalf("both ends gone left the line standing: %+v", b.routeRows[0])
	}
}

// Either end may be the first one drawn: the line keeps each end the moment its
// own drag ends and hands the gesture to the other one without going back to
// the list.
func TestEitherEndMayBeDrawnFirst(t *testing.T) {
	b := &battleSession{sess: &session.Session{}}
	r := [4]numeric.Fixed{0, 0, numeric.FixedFromInt(32), numeric.FixedFromInt(32)}
	b.setRouteRowEnd(0, routeBoxDrop, r)
	if !b.routeRows[0].hasDrop || b.routeRows[0].hasLoad {
		t.Fatalf("drop-first line = %+v", b.routeRows[0])
	}
	b.armRouteRow(0, routeBoxLoad)
	if !b.routeArmed || b.routeArmedRow != 0 || b.routeArmedEnd != routeBoxLoad {
		t.Fatalf("armed = %v row %d end %d", b.routeArmed, b.routeArmedRow, b.routeArmedEnd)
	}
	if got := b.battleState().Input.Latch; got != input.LatchPickup {
		t.Fatalf("arming the load end set latch %d, want Load", got)
	}
	b.setRouteRowEnd(0, routeBoxLoad, r)
	if !b.routeRows[0].hasLoad || !b.routeRows[0].hasDrop {
		t.Fatalf("both ends drawn = %+v", b.routeRows[0])
	}
}

// A route that arrives without a line of its own — a pair restored from a save,
// or one drawn by an ally — still shows its boxes and answers the right press,
// because the line takes on its geometry.
func TestSyncAdoptsAGeometryTheLineDoesNotHave(t *testing.T) {
	b := &battleSession{sess: &session.Session{}}
	f := &frame.Frame{Routes: []frame.TransportRouteView{{
		ID: 9, Owner: 0,
		LoadX: numeric.FixedFromInt(16), LoadZ: numeric.FixedFromInt(16),
		LoadW: numeric.FixedFromInt(48), LoadH: numeric.FixedFromInt(48),
		DropX: numeric.FixedFromInt(96), DropZ: numeric.FixedFromInt(16),
		DropW: numeric.FixedFromInt(48), DropH: numeric.FixedFromInt(48),
	}}}
	b.syncRouteRows(f)
	if b.routeRows[0].nids != 1 || !b.routeRows[0].hasLoad || !b.routeRows[0].hasDrop {
		t.Fatalf("adopted line = %+v", b.routeRows[0])
	}
	if _, _, ok := b.rowBoxAt(numeric.FixedFromInt(100), numeric.FixedFromInt(20)); !ok {
		t.Fatal("an adopted pair does not answer the right press")
	}
	// The route has left the frame: the line goes with it.
	b.syncRouteRows(&frame.Frame{})
	if !b.routeRows[0].empty() {
		t.Fatalf("a pair whose routes are all gone kept its line: %+v", b.routeRows[0])
	}
}

// The list is the empty rail's page: a selection brings its own command page
// into the same strip, and two pages in one rail is how a player loses the one
// he was reading.
func TestTheListStepsAsideForASelection(t *testing.T) {
	b := &battleSession{sess: &session.Session{}}
	if b.routePanelOccluded() {
		t.Fatal("an empty rail hides the list")
	}
	f := frame.NewBuffer()
	cur := f.BeginWrite()
	cur.Selection.Handles = nil
	cur.Selection.LocalPlayer = 0
	b.sess.Snapshot = f
	if b.routePanelOccluded() {
		t.Fatal("an empty selection hides the list")
	}
	cur.Selection.Handles = []pool.Handle{1}
	if err := f.Publish(1); err != nil {
		t.Fatal(err)
	}
	if !b.routePanelOccluded() {
		t.Fatal("a selection left the list standing over the command page")
	}
}

// A line with no carrier on it is one route and zero hulls: the count is what
// the published route reports, never the number of routes standing on the pair.
func TestTheCountIsHullsNotRoutes(t *testing.T) {
	b := &battleSession{sess: &session.Session{}}
	rect := func(x int) (numeric.Fixed, numeric.Fixed, numeric.Fixed, numeric.Fixed) {
		return numeric.FixedFromInt(int64(x)), numeric.FixedFromInt(16), numeric.FixedFromInt(48), numeric.FixedFromInt(48)
	}
	lx, lz, lw, lh := rect(16)
	dx, dz, dw, dh := rect(96)
	empty := frame.TransportRouteView{ID: 4, Owner: 0, LoadX: lx, LoadZ: lz, LoadW: lw, LoadH: lh, DropX: dx, DropZ: dz, DropW: dw, DropH: dh}
	b.syncRouteRows(&frame.Frame{Routes: []frame.TransportRouteView{empty}})
	if b.routeRows[0].members != 0 {
		t.Fatalf("a carrierless pair counted %d hulls", b.routeRows[0].members)
	}
	staffed := empty
	staffed.Members = 2
	b.syncRouteRows(&frame.Frame{Routes: []frame.TransportRouteView{staffed}})
	if b.routeRows[0].members != 2 {
		t.Fatalf("a pair with two hulls counted %d", b.routeRows[0].members)
	}
}

// The eye takes the camera to the load box, which is where the hulls work, and
// releases a tracked unit first so the next follow pass cannot pull the jump
// back.
func TestLocateTakesTheCameraToTheLoadBox(t *testing.T) {
	b := &battleSession{
		sess: &session.Session{},
		cam:  &camera.Camera{X: 0, Z: 0, ViewW: 640, ViewH: 480, MapW: 8192, MapH: 8192},
	}
	b.routeRows[0].load = [4]numeric.Fixed{
		numeric.FixedFromInt(1024), numeric.FixedFromInt(2048),
		numeric.FixedFromInt(64), numeric.FixedFromInt(64),
	}
	b.routeRows[0].hasLoad = true
	wantX, wantZ := b.cam.BattleViewCenterOrigin(1056, 2080)
	b.locateRouteRow(0)
	if b.cam.Follow.Desired.X != wantX || b.cam.Follow.Desired.Z != wantZ {
		t.Fatalf("locate aimed at %d,%d, want %d,%d", b.cam.Follow.Desired.X, b.cam.Follow.Desired.Z, wantX, wantZ)
	}
	if !b.cam.Follow.Gliding {
		t.Fatal("locate did not arm a glide")
	}
}

// A line with no box on the ground is nothing to look at: the eye leaves the
// camera where it is.
func TestLocateOnAnEmptyLineDoesNotMoveTheCamera(t *testing.T) {
	b := &battleSession{
		sess: &session.Session{},
		cam:  &camera.Camera{X: 128, Z: 256, ViewW: 640, ViewH: 480, MapW: 8192, MapH: 8192},
	}
	b.locateRouteRow(0)
	if b.cam.Follow.Gliding || b.cam.X != 128 || b.cam.Z != 256 {
		t.Fatalf("an empty line moved the camera to %d,%d", b.cam.X, b.cam.Z)
	}
}

// Two presses of the eye visit both boxes: the line has two ends to look at, so
// the second press takes the one the first did not.
func TestTheEyeAlternatesBetweenTheTwoBoxes(t *testing.T) {
	b := &battleSession{
		sess: &session.Session{},
		cam:  &camera.Camera{ViewW: 640, ViewH: 480, MapW: 8192, MapH: 8192},
	}
	b.routeRows[0].load = [4]numeric.Fixed{
		numeric.FixedFromInt(1024), numeric.FixedFromInt(1024),
		numeric.FixedFromInt(64), numeric.FixedFromInt(64),
	}
	b.routeRows[0].hasLoad = true
	b.routeRows[0].drop = [4]numeric.Fixed{
		numeric.FixedFromInt(3072), numeric.FixedFromInt(2048),
		numeric.FixedFromInt(64), numeric.FixedFromInt(64),
	}
	b.routeRows[0].hasDrop = true

	loadX, loadZ := b.cam.BattleViewCenterOrigin(1056, 1056)
	dropX, dropZ := b.cam.BattleViewCenterOrigin(3104, 2080)

	b.locateRouteRow(0)
	if b.cam.Follow.Desired.X != loadX || b.cam.Follow.Desired.Z != loadZ {
		t.Fatalf("first press aimed at %d,%d, want the load box %d,%d", b.cam.Follow.Desired.X, b.cam.Follow.Desired.Z, loadX, loadZ)
	}
	b.locateRouteRow(0)
	if b.cam.Follow.Desired.X != dropX || b.cam.Follow.Desired.Z != dropZ {
		t.Fatalf("second press aimed at %d,%d, want the drop box %d,%d", b.cam.Follow.Desired.X, b.cam.Follow.Desired.Z, dropX, dropZ)
	}
	b.locateRouteRow(0)
	if b.cam.Follow.Desired.X != loadX || b.cam.Follow.Desired.Z != loadZ {
		t.Fatalf("third press aimed at %d,%d, want the load box again", b.cam.Follow.Desired.X, b.cam.Follow.Desired.Z)
	}
}

// A line with one end gone has nowhere to alternate to: every press takes the
// end that is still on the ground.
func TestTheEyeStaysOnTheOnlyBoxLeft(t *testing.T) {
	b := &battleSession{
		sess: &session.Session{},
		cam:  &camera.Camera{ViewW: 640, ViewH: 480, MapW: 8192, MapH: 8192},
	}
	b.routeRows[0].drop = [4]numeric.Fixed{
		numeric.FixedFromInt(3072), numeric.FixedFromInt(2048),
		numeric.FixedFromInt(64), numeric.FixedFromInt(64),
	}
	b.routeRows[0].hasDrop = true
	dropX, dropZ := b.cam.BattleViewCenterOrigin(3104, 2080)
	for i := 0; i < 3; i++ {
		b.locateRouteRow(0)
		if b.cam.Follow.Desired.X != dropX || b.cam.Follow.Desired.Z != dropZ {
			t.Fatalf("press %d aimed at %d,%d, want the drop box %d,%d", i, b.cam.Follow.Desired.X, b.cam.Follow.Desired.Z, dropX, dropZ)
		}
	}
}
