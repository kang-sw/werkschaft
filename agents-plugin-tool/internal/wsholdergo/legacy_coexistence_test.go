package wsholdergo

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	legacy "github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type legacyEvents struct {
	mu     sync.Mutex
	events map[string][]legacy.Event
}

func (s *legacyEvents) HolderEvent(id string, e legacy.Event) {
	// Reader callback only copies bounded fixture events; never calls a client,
	// blocks on a consumer, or performs filesystem/process I/O.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.events == nil {
		s.events = map[string][]legacy.Event{}
	}
	s.events[id] = append(s.events[id], e)
}
func (s *legacyEvents) exitCount(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.events[id] {
		if e.Event == "exit" {
			n++
		}
	}
	return n
}
func (s *legacyEvents) output(id string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b []byte
	for _, e := range s.events[id] {
		if e.Event == "output" && e.Stream == "stdout" {
			b = append(b, e.Data...)
		}
	}
	return b
}
func pythonFixture(t *testing.T) string {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("legacy coexistence requires python3")
	}
	return python
}
func legacyManager(t *testing.T, dir, python string, sink *legacyEvents) *wsholdertest.Host {
	t.Helper()
	m := wsholdertest.New(legacy.Options{Dir: dir, Python: python, Sink: sink})
	t.Cleanup(func() {
		clients := []*legacy.Client{}
		for _, v := range m.List().Holders {
			if c := m.Client(v.ID); c != nil {
				clients = append(clients, c)
			}
		}
		m.Close()
		for _, c := range clients {
			wstestutil.WaitSignal(t, "legacy reader joined", c.Done())
		}
	})
	return m
}
func cleanupLegacy(t *testing.T, dir, python string) {
	t.Helper()
	m := legacy.New(legacy.Options{Dir: dir, Python: python})
	defer m.Close()
	if result := m.StopAll(); len(result.Remaining) != 0 {
		t.Errorf("legacy cleanup remaining=%+v", result.Remaining)
	}
}
func legacyLaunch(t *testing.T, m *wsholdertest.Host) (string, *legacy.Client) {
	t.Helper()
	id, err := m.Launch(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := m.Client(id)
	if c == nil {
		t.Fatal("legacy manager did not attach")
	}
	return id, c
}
func legacySpawn(t *testing.T, c *legacy.Client, mode string) legacy.ChildStatus {
	t.Helper()
	spec := nativeSpec(t, "", "exec", mode)
	s, err := c.Spawn(legacy.SpawnSpec{Argv: spec.Argv, Cwd: spec.Cwd, Env: map[string]string{}, Mode: "pipe"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func waitLegacyExit(t *testing.T, c *legacy.Client) {
	t.Helper()
	wstestutil.Wait(t, "legacy child terminal status", func() (bool, string) {
		s, err := c.Status()
		return err == nil && s.Child.State == "exited", fmt.Sprintf("status=%+v err=%v", s.Child, err)
	})
}
func legacyDescriptorBytes(t *testing.T, dir, id string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, id, "descriptor.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAcceptanceLiveLegacyT0Coexistence(t *testing.T) {
	python := pythonFixture(t)
	root := t.TempDir()
	dir := filepath.Join(root, legacy.DirName)
	// Recovery cleanup is registered before any launch/wait, so even a failure
	// after the launching manager closes finds and stops each surviving holder.
	t.Cleanup(func() { cleanupLegacy(t, dir, python) })
	sink := new(legacyEvents)
	old := legacyManager(t, dir, python, sink)
	id, oldClient := legacyLaunch(t, old)
	child := legacySpawn(t, oldClient, "echo")
	if err := oldClient.Input([]byte("before-reopen\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "legacy output before disconnect", func() (bool, string) {
		b := sink.output(id)
		return bytes.Contains(b, []byte("before-reopen\n")), fmt.Sprintf("%q", b)
	})
	legacyBefore := legacyDescriptorBytes(t, dir, id)

	counts := new(operationCounts)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	identity, err := HashExecutable(exe, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := observedCore(t, root, identity, counts, nil, Hooks{})
	gm := fixtureManager(t, root, identity, counts)
	gc := fixtureEnsure(t, gm)
	gchild := fixtureSpawn(t, gc, "lead", "echo")
	goBefore := namespaceFiles(t, filepath.Join(root, "holders-go"))
	goPath := filepath.Join(root, "holders-go", r.Generation()+".json")
	goBytes, err := os.ReadFile(goPath)
	if err != nil {
		t.Fatal(err)
	}
	futurePath := filepath.Join(root, "holders-go", "future.json")
	futureBytes := []byte("{\"schema\":999,\"unknown_future\":\"preserve\"}\n")
	if err = os.WriteFile(futurePath, futureBytes, 0600); err != nil {
		t.Fatal(err)
	}
	old.Scan()
	old.PruneScripts()
	if list := old.List(); list.Incomplete || len(list.Holders) != 1 || list.Holders[0].ID != id {
		t.Fatalf("old scan crossed namespaces: %+v", list)
	}
	if b, err := os.ReadFile(goPath); err != nil || !bytes.Equal(b, goBytes) {
		t.Fatal("old scan mutated Go record", err)
	}
	if b, err := os.ReadFile(futurePath); err != nil || !bytes.Equal(b, futureBytes) {
		t.Fatal("old scan pruned future record", err)
	}
	if _, err = gm.Discover(integrationContext(t)); err != nil {
		t.Fatal(err)
	}
	if b := legacyDescriptorBytes(t, dir, id); !bytes.Equal(b, legacyBefore) {
		t.Fatal("Go discovery changed legacy descriptor bytes")
	}

	old.Close()
	wstestutil.WaitSignal(t, "old legacy client detached", oldClient.Done())
	gm.Close()
	// Reopen both public managers, recover endpoints, replay old output, and
	// continue writing through the same OS children.
	freshSink := new(legacyEvents)
	reopenedOld := legacyManager(t, dir, python, freshSink)
	reopenedOld.Scan()
	oc := reopenedOld.Client(id)
	if oc == nil {
		t.Fatal("legacy endpoint not recovered")
	}
	info, err := oc.Status()
	if err != nil || info.Child.PID != child.PID {
		t.Fatalf("legacy child lost: %+v %v", info, err)
	}
	wstestutil.Wait(t, "legacy fresh-manager replay", func() (bool, string) {
		b := freshSink.output(id)
		return bytes.Contains(b, []byte("before-reopen\n")), fmt.Sprintf("%q", b)
	})
	if _, _, err = oc.Replay(1); err != nil {
		t.Fatal(err)
	}
	if err = oc.Input([]byte("after-reopen\n"), true); err != nil {
		t.Fatal(err)
	}
	waitLegacyExit(t, oc)
	wstestutil.Wait(t, "legacy final output delivered", func() (bool, string) {
		b := freshSink.output(id)
		return bytes.Contains(b, []byte("after-reopen\n")), fmt.Sprintf("%q", b)
	})
	if err = reopenedOld.Stop(id); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "legacy stop closes reader", oc.Done())

	reopenedGo := fixtureManager(t, root, identity, counts)
	entries, err := reopenedGo.Recover(integrationContext(t))
	if err != nil || len(entries) != 2 {
		t.Fatalf("Go recovery=%+v %v", entries, err)
	}
	gc = fixtureEnsure(t, reopenedGo)
	if gc.Endpoint().ID != r.ID {
		t.Fatal("legacy stop replaced Go endpoint")
	}
	f, err := gc.Attach(integrationContext(t), gchild.ChildID, 0)
	if err != nil || f.Status.PID != gchild.PID || f.Status.InputClosed {
		t.Fatalf("Go sibling lost: %+v %v", f, err)
	}
	if _, err = gc.Stdin(integrationContext(t), gchild.ChildID, f.AttachmentEpoch, []byte("Go survives legacy stop\n"), true); err != nil {
		t.Fatal(err)
	}
	s := waitCoreExit(t, gc, gchild.ChildID)
	if s.Exit == nil || s.Exit.Code != 0 || s.Totals.Stdout != uint64(len("Go survives legacy stop\n")) {
		t.Fatalf("Go child=%+v", s)
	}
	after := namespaceFiles(t, filepath.Join(root, "holders-go"))
	// The only new file is the deliberately planted future record.
	if len(after) != len(goBefore)+1 || !reflect.DeepEqual(goBefore, []string{r.Generation() + ".json", r.Generation() + ".owner.lock", r.Generation() + ".start.lock"}) {
		t.Fatalf("Go per-child footprint changed: %v -> %v", goBefore, after)
	}
	fixtureShutdown(t, gc)
	t.Log("T0 source boundaries: legacy holder.go DirName/ReadDescriptor + manager_scan.go Scan/scanOne stay under holders/; holder.py write_descriptor writes descriptor.json there. Go discovery.go Discover/publishRecord stay under holders-go/. Live old API scan/attach/replay/stdin/stop and both manager reopens preserve records and running siblings; no reconstruction required.")
}
