package wslockview

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
)

type terminalProvenFailStore struct {
	inner                execjob.HostedStore
	mu                   sync.Mutex
	rejectTerminalProven bool
}

func (s *terminalProvenFailStore) Load() ([]execjob.HostedJobRow, error) { return s.inner.Load() }
func (s *terminalProvenFailStore) Delete(ids ...string) error            { return s.inner.Delete(ids...) }
func (s *terminalProvenFailStore) Close() error                          { return s.inner.Close() }

func (s *terminalProvenFailStore) setRejectTerminalProven(reject bool) {
	s.mu.Lock()
	s.rejectTerminalProven = reject
	s.mu.Unlock()
}

func (s *terminalProvenFailStore) Put(row execjob.HostedJobRow) error {
	s.mu.Lock()
	reject := s.rejectTerminalProven
	s.mu.Unlock()
	if reject && row.RemoteCleanupProven() {
		return errors.New("injected terminal cleanup store failure")
	}
	return s.inner.Put(row)
}

type cleanupStubHolders struct {
	execjob.HostedHolders
}

func (*cleanupStubHolders) LaunchWith(wsholder.LaunchSpec) (string, error) {
	return "h000000000001", nil
}

func (h *cleanupStubHolders) Spawn(string, wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	return wsholder.ChildStatus{PID: 4242, State: "running"}, nil
}

func (h *cleanupStubHolders) Scan()                            {}
func (h *cleanupStubHolders) Stop(string) error                { return nil }
func (h *cleanupStubHolders) List() wsholder.Listing           { return wsholder.Listing{} }
func (h *cleanupStubHolders) Input(string, []byte, bool) error { return nil }
func (h *cleanupStubHolders) Replay(string) error              { return nil }

type cleanupStubSessions struct {
	execjob.HostedSessions
}

func (cleanupStubSessions) Owner(id string) (execjob.HostedOwner, error) {
	return execjob.HostedOwner{ID: id, Gen: 1, Lead: true}, nil
}

func (cleanupStubSessions) Approve(context.Context, string, execjob.HostedCall) (bool, error) {
	return false, nil
}

func (cleanupStubSessions) Immediate(string) (bool, error)           { return true, nil }
func (cleanupStubSessions) LockExecAuthority(string) (func(), error) { return func() {}, nil }
func (cleanupStubSessions) Notify(string, uint64, string, string) (execjob.NoticeOutcome, error) {
	return execjob.NoticeAccepted, nil
}
func (cleanupStubSessions) StopNote(string) string                    { return "stopped" }
func (cleanupStubSessions) Hand(string, uint64, string, string) error { return nil }

func reloadCleanupCheck(t *testing.T, dbPath, lockRoot, profile, lane, domain string, wantProven bool) {
	t.Helper()
	p, err := New(lockRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	}()
	sqlStore, err := execjob.OpenHostedStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := sqlStore.Close(); err != nil {
			t.Error(err)
		}
	}()
	h, err := execjob.NewHosted(execjob.HostedOptions{
		Holders:  &cleanupStubHolders{},
		Store:    sqlStore,
		Sessions: cleanupStubSessions{},
		ExitDir:  t.TempDir(),
		Locks:    p,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	}()

	survivors := h.LockSurvivors()
	empty, err := p.DomainEmptyProfile(profile, lane, domain)
	if wantProven {
		if len(survivors) != 0 {
			t.Fatalf("reloaded survivors=%+v want none", survivors)
		}
		if !empty || err != nil {
			t.Fatalf("reloaded DomainEmptyProfile=(%v, %v) want (true, nil)", empty, err)
		}
		return
	}
	if len(survivors) != 1 || survivors[0].LockDomain != domain {
		t.Fatalf("reloaded survivors=%+v want domain %q", survivors, domain)
	}
	if empty || err == nil {
		t.Fatalf("reloaded DomainEmptyProfile=(%v, %v) want unproven failure", empty, err)
	}
}

func TestRemoteCleanupCommitPinsProjectorAgainstEarlyWakeAndFailedTerminalPut(t *testing.T) {
	lockRoot := t.TempDir()
	p, err := New(lockRoot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})

	dbPath := filepath.Join(t.TempDir(), "jobs.db")
	sqlStore, err := execjob.OpenHostedStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sqlStore.Close(); err != nil {
			t.Error(err)
		}
	})
	store := &terminalProvenFailStore{inner: sqlStore}

	h, err := execjob.NewHosted(execjob.HostedOptions{
		Holders:    &cleanupStubHolders{},
		Store:      store,
		Sessions:   cleanupStubSessions{},
		ExitDir:    t.TempDir(),
		LockBinary: "/native/ws-mcp",
		Locks:      p,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.Start()
	t.Cleanup(func() {
		if err := h.Close(); err != nil {
			t.Error(err)
		}
	})

	workDir := t.TempDir()
	v, err := h.Launch(context.Background(), nil, execjob.HostedLaunch{
		Owner: "lead",
		Tool:  "exec.locked",
		Root:  workDir,
		Cwd:   workDir,
		Argv:  []string{"remote-tool"},
		Async: true,
		Lock:  &execjob.LockSpec{Profile: "builder", Lane: "build", TimeoutSet: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if v.LockDomain == "" {
		t.Fatal("expected non-empty LockDomain")
	}

	ackPayload := json.RawMessage(`{"cleanup_acknowledged":true}`)
	// Record cleanup acknowledgement while the hosted row is still running.
	if err := h.RecordRemoteCleanup("builder", "build", v.LockDomain, ackPayload); err != nil {
		t.Fatalf("running RecordRemoteCleanup: %v", err)
	}
	// Populate the projector's transient wake cache with the controller's terminal ack.
	if err := p.Wake(WakeMeta{
		Domain:  v.LockDomain,
		Lane:    "build",
		Profile: "builder",
		Event:   "released",
		Remote:  ackPayload,
	}); err != nil {
		t.Fatal(err)
	}

	// Reject the terminal proven Put when the holder exits.
	store.setRejectTerminalProven(true)
	exitCode := 0
	h.HolderEvent(v.HolderID, wsholder.Event{Event: "exit", Seq: 1, ExitCode: &exitCode})

	if survivors := h.LockSurvivors(); len(survivors) != 1 || survivors[0].LockDomain != v.LockDomain {
		t.Fatalf("failed terminal Put cleared survivors=%+v", survivors)
	}
	if empty, err := p.DomainEmptyProfile("builder", "build", v.LockDomain); empty || err == nil {
		t.Fatalf("transient wake cache bypassed failed terminal Put: empty=%v err=%v", empty, err)
	}
	reloadCleanupCheck(t, dbPath, lockRoot, "builder", "build", v.LockDomain, false)

	// Allow durable commit and retry RecordRemoteCleanup.
	store.setRejectTerminalProven(false)
	if err := h.RecordRemoteCleanup("builder", "build", v.LockDomain, ackPayload); err != nil {
		t.Fatalf("retry RecordRemoteCleanup: %v", err)
	}
	if survivors := h.LockSurvivors(); len(survivors) != 0 {
		t.Fatalf("retried commit kept survivors=%+v", survivors)
	}
	if empty, err := p.DomainEmptyProfile("builder", "build", v.LockDomain); !empty || err != nil {
		t.Fatalf("retried commit not reflected in projector: empty=%v err=%v", empty, err)
	}
	reloadCleanupCheck(t, dbPath, lockRoot, "builder", "build", v.LockDomain, true)
}
