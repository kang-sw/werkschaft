package wsholder

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestLegacyLaunchBoundaryHasNoSideEffects(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprint(existing), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "holders")
			if existing {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			m := New(Options{Dir: dir, Python: "never-start-this", lookPath: func(string) (string, error) { t.Fatal("resolved Python"); return "", nil }, start: func(string, []string, string, bool) (*exec.Cmd, error) { t.Fatal("started process"); return nil, nil }})
			defer m.Close()
			before := m.List()
			for _, state := range []string{"open", "stopping", "closed"} {
				if state == "stopping" {
					m.mu.Lock()
					m.stopping = true
					m.mu.Unlock()
				}
				if state == "closed" {
					m.Close()
				}
				for _, launch := range []func() (string, error){
					func() (string, error) { return m.Launch(json.RawMessage(`{"kind":"terminal"}`)) },
					func() (string, error) {
						return m.LaunchWith(LaunchSpec{Session: json.RawMessage(`{"kind":"exec"}`), ExitCopy: filepath.Join(dir, "exit-copy")})
					},
					func() (string, error) { return StageScript(dir) },
				} {
					id, err := launch()
					if id != "" || !errors.Is(err, ErrLegacyLaunchDisabled) {
						t.Fatalf("%s admission = %q, %v", state, id, err)
					}
				}
			}
			if !reflect.DeepEqual(before, m.List()) {
				t.Fatalf("refusal changed listing: %+v", m.List())
			}
			entries, err := os.ReadDir(dir)
			if existing {
				if err != nil || len(entries) != 0 {
					t.Fatalf("empty directory changed: %v %v", entries, err)
				}
			} else if !os.IsNotExist(err) {
				t.Fatalf("refusal created directory: %v", err)
			}
		})
	}
}

func TestLegacyWireAdmissionDoesNotFollowAdvertisedVersion(t *testing.T) {
	old := protocolVersion
	defer func() { protocolVersion = old }()
	for _, current := range []int{1, 3, 50, 999} {
		protocolVersion = current
		for _, wire := range []int{-1, 0, 1, 2, 3, 49, 50, 999} {
			if got := supportedProtocol(wire); got != (wire == 1) {
				t.Fatalf("current=%d wire=%d admitted=%v", current, wire, got)
			}
		}
	}
}

// Each callback is a barrier with Run already choosing a parked/active wait.
// The test releases it after arranging the next explicit discovery.
func runBarrier(t *testing.T, m *Manager) (func(bool), func()) {
	t.Helper()
	states, release, done := make(chan bool), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		m.run(func(active bool) {
			select {
			case states <- active:
			case <-m.stop:
				return
			}
			select {
			case <-release:
			case <-m.stop:
			}
		})
	}()
	t.Cleanup(func() { m.Close(); close(release); wstestutil.WaitSignal(t, "drain Run joined", done) })
	next := func(want bool) {
		t.Helper()
		timer := time.NewTimer(time.Until(wstestutil.Deadline(t, 5*time.Second)))
		defer timer.Stop()
		select {
		case got := <-states:
			if got != want {
				t.Fatalf("Run active=%v want=%v listing=%+v", got, want, m.List())
			}
		case <-timer.C:
			t.Fatal("Run did not reach wait barrier")
		}
	}
	return next, func() { release <- struct{}{} }
}

func TestLegacyRunParksAndExplicitScanResumes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "holders")
	m := New(Options{Dir: dir, RescanInterval: time.Hour})
	next, release := runBarrier(t, m)
	next(false)
	// A periodic or wake-triggered rescan would see a file as incomplete.
	// Repeated barriers establish that wake processing itself does no file work.
	if err := os.WriteFile(dir, []byte("must not be scanned"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		m.wakeRun()
		release()
		next(false)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "unparsed"), 0700); err != nil {
		t.Fatal(err)
	}
	m.Scan()
	release()
	next(true)
	if !m.List().Incomplete {
		t.Fatal("unreadable registration did not keep drain active")
	}
	if err := os.RemoveAll(filepath.Join(dir, "unparsed")); err != nil {
		t.Fatal(err)
	}
	m.Scan()
	release()
	next(false)
}

func TestLegacyIncompleteScanRetainsStagedScripts(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "bin", "holder-1111111111111111.py")
	if err := os.MkdirAll(filepath.Dir(stale), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("# potentially in use"), 0600); err != nil {
		t.Fatal(err)
	}
	aged := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stale, aged, aged); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "unparsed"), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(Options{Dir: dir})
	defer m.Close()
	m.Scan()
	m.PruneScripts()
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("incomplete census pruned possibly live script: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "unparsed")); err != nil {
		t.Fatal(err)
	}
	m.Scan()
	m.PruneScripts()
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("complete census did not prune unused script: %v", err)
	}
}

func TestLegacyRunRetriesUnindexedExitPersistenceBeforeParking(t *testing.T) {
	dir := t.TempDir()
	desc := Descriptor{ID: "dead", PID: 42, Port: 1234, Token: "t", Protocol: 1}
	holderDir := filepath.Join(dir, desc.ID)
	if err := os.Mkdir(holderDir, 0700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(desc)
	if err := os.WriteFile(filepath.Join(holderDir, descriptorName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	m := New(Options{Dir: dir, RescanInterval: time.Millisecond, alive: func(int) bool { return false }, OnExit: func(Descriptor, Exit) error {
		if _, err := os.Stat(holderDir); err != nil {
			t.Errorf("deleted before durable exit: %v", err)
		}
		calls++
		if calls == 1 {
			return errors.New("retry persistence")
		}
		return nil
	}})
	next, release := runBarrier(t, m)
	next(true)
	if calls != 1 || !m.List().Incomplete || len(m.List().Holders) != 0 {
		t.Fatalf("failed unindexed cleanup: calls=%d listing=%+v", calls, m.List())
	}
	release()
	next(false)
	if calls != 2 {
		t.Fatalf("persistence calls=%d", calls)
	}
	if _, err := os.Stat(holderDir); !os.IsNotExist(err) {
		t.Fatalf("durable cleanup left directory: %v", err)
	}
}
