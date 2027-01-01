package session

import (
	"os"
	"strings"
	"testing"

	"github.com/nanolathe-gg/nanolathe/internal/cob"
	"github.com/nanolathe-gg/nanolathe/internal/content"
	"github.com/nanolathe-gg/nanolathe/internal/units"
	"github.com/nanolathe-gg/nanolathe/vfs"
)

// TestCarrierDemoStartsAuthoredScript drives the real authored artefact: the
// CORMAT script keeps its arm in BeginTransport and answers no pickup callback,
// so the Fast branch never runs it. The demo has to enter that script. The
// corpus path is the caller's (NANOLATHE_MOD_ARCHIVE); without it the test is
// skipped rather than passing on an invented script.
func TestCarrierDemoStartsAuthoredScript(t *testing.T) {
	path := strings.TrimSpace(os.Getenv("NANOLATHE_MOD_ARCHIVE"))
	if path == "" {
		t.Skip("set NANOLATHE_MOD_ARCHIVE to an archive holding cormat.cob")
	}
	fs := vfs.New()
	defer fs.Close()
	if _, err := fs.MountArchive(path, 0); err != nil {
		t.Fatalf("mount %s: %v", path, err)
	}
	var data []byte
	for _, e := range fs.Entries() {
		if strings.EqualFold(e.Name, "cormat.cob") {
			data, _ = fs.ReadFile(e.Path)
			break
		}
	}
	if data == nil {
		t.Skip("archive holds no cormat.cob")
	}
	prog, err := cob.Load(data)
	if err != nil {
		t.Fatalf("load cormat.cob: %v", err)
	}
	if _, ok := prog.Scripts["BeginTransport"]; !ok {
		t.Skip("this cormat.cob keeps no BeginTransport")
	}
	vm := cob.NewVM(prog)
	u := &units.Unit{
		Def:         &content.UnitDef{UnitName: "CORMAT"},
		Script:      vm,
		ScriptState: &units.ScriptState{Binding: &cob.Binding{Program: prog, VM: vm}},
	}
	u.ScriptState.Binding.Callbacks = cob.NewCallbackBridge(vm)
	s := &Session{}
	s.playCarrierDemo(u, true, 10)
	if at, ok := s.carrierDemoAt[u.Handle]; !ok || at != 10 {
		t.Fatalf("demo recorded %v/%v, want 10", at, ok)
	}
	// BeginTransport hands its arm to LoadedAnim through start-script and
	// returns, so the thread that matters is queued rather than live here.
	// The recorded tick is the proof the callback was entered: it is stored
	// only when the bridge reports Started.
	// The gap: a second ask on the next tick must not restart the artwork.
	s.playCarrierDemo(u, true, 11)
	if at := s.carrierDemoAt[u.Handle]; at != 10 {
		t.Fatalf("throttled ask recorded %d, want 10", at)
	}
}
