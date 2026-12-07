package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type sqliteGateStore struct {
	inner     *SQLiteHostedStore
	mu        sync.Mutex
	puts      int
	beforePut func(HostedJobRow)
	failPut   func(HostedJobRow) bool
}

func openSQLiteGateStore(t *testing.T, dbPath string) *sqliteGateStore {
	t.Helper()
	inner, err := OpenHostedStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	return &sqliteGateStore{inner: inner}
}

func (s *sqliteGateStore) Load() ([]HostedJobRow, error) {
	return s.inner.Load()
}

func (s *sqliteGateStore) Put(row HostedJobRow) error {
	s.mu.Lock()
	s.puts++
	before := s.beforePut
	fail := s.failPut
	s.mu.Unlock()
	if before != nil {
		before(row)
	}
	if fail != nil && fail(row) {
		return errors.New("injected sqlite put failure")
	}
	return s.inner.Put(row)
}

func (s *sqliteGateStore) Delete(ids ...string) error {
	return s.inner.Delete(ids...)
}

func (s *sqliteGateStore) Close() error {
	return s.inner.Close()
}

func (s *sqliteGateStore) putCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.puts
}

func (s *sqliteGateStore) setHooks(before func(HostedJobRow), fail func(HostedJobRow) bool) {
	s.mu.Lock()
	s.beforePut = before
	s.failPut = fail
	s.mu.Unlock()
}

type cleanupGateProjector struct {
	testLockProjector
	mu        sync.Mutex
	byDomain  map[string]HostedJobRow
	transient map[string][2]string
}

func (p *cleanupGateProjector) recordTransientEarlyAck(domain, profile, lane string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.transient == nil {
		p.transient = map[string][2]string{}
	}
	p.transient[domain] = [2]string{profile, lane}
}

func (p *cleanupGateProjector) SetRemoteCleanupProofs(rows []HostedJobRow) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.byDomain = make(map[string]HostedJobRow, len(rows))
	for _, row := range rows {
		if row.LockProfile != "" && row.LockDomain != "" {
			p.byDomain[row.LockDomain] = row
		}
	}
}

func (p *cleanupGateProjector) DomainEmptyProfile(profile, lane, domain string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if row, ok := p.byDomain[domain]; ok {
		if row.RemoteCleanupProven() && row.LockProfile == profile && row.LockLane == lane {
			return true, nil
		}
		return false, fmt.Errorf("remote profile %q cleanup is not durably recorded", profile)
	}
	if id, ok := p.transient[domain]; ok && id == [2]string{profile, lane} {
		return true, nil
	}
	return false, fmt.Errorf("remote profile %q cleanup has not been acknowledged", profile)
}

func (p *cleanupGateProjector) rowFor(domain string) (HostedJobRow, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	row, ok := p.byDomain[domain]
	return row, ok
}

func newSQLiteGateHosted(t *testing.T, dbPath, exitDir string, sink *cleanupGateProjector) (*Hosted, *sqliteGateStore, *fakeExecHolders, func() error) {
	t.Helper()
	store := openSQLiteGateStore(t, dbPath)
	holders := newFakeExecHolders()
	h, err := NewHosted(HostedOptions{
		Holders:    holders,
		Store:      store,
		Sessions:   newFakeExecSessions(),
		ExitDir:    exitDir,
		Window:     time.Hour,
		Locks:      sink,
		LockBinary: "/native/ws-mcp",
	})
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	var closeOnce sync.Once
	var closeErr error
	closeHost := func() error {
		closeOnce.Do(func() { closeErr = h.Close() })
		return closeErr
	}
	t.Cleanup(func() { _ = closeHost() })
	holders.mu.Lock()
	holders.sink = h
	holders.mu.Unlock()
	h.Start()
	return h, store, holders, closeHost
}

func newRemoteLaunchReq(t *testing.T) HostedLaunch {
	t.Helper()
	payload, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	return HostedLaunch{
		Owner:   "lead",
		Tool:    "exec.locked",
		Root:    root,
		Cwd:     root,
		Argv:    []string{payload, "arg"},
		Environ: os.Environ(),
		Async:   true,
		Lock:    &LockSpec{Profile: "builder", Lane: "build"},
	}
}

func assertPublishedUnproven(t *testing.T, sink *cleanupGateProjector, domain, label string) {
	t.Helper()
	row, ok := sink.rowFor(domain)
	if !ok {
		t.Fatalf("%s: domain %s omitted from SetRemoteCleanupProofs", label, domain)
	}
	if row.RemoteCleanupProven() || row.RemoteCleanupState != "" {
		t.Fatalf("%s: expected unproven blanked proof in sink, got %+v", label, row)
	}
}

func assertPublishedProven(t *testing.T, sink *cleanupGateProjector, domain, wantState, label string) {
	t.Helper()
	row, ok := sink.rowFor(domain)
	if !ok {
		t.Fatalf("%s: domain %s omitted from SetRemoteCleanupProofs", label, domain)
	}
	if !row.RemoteCleanupProven() || row.RemoteCleanupState != wantState {
		t.Fatalf("%s: expected proven=%q in sink, got %+v", label, wantState, row)
	}
}

func TestHostedEarlyRemoteCleanupAckTerminalPutGate(t *testing.T) {
	rawAck := json.RawMessage(`{"cleanup_acknowledged":true}`)

	runSetup := func(t *testing.T) (dbPath, exitDir, domain string, h *Hosted, store *sqliteGateStore, sink *cleanupGateProjector, closeHost func() error) {
		t.Helper()
		dir := t.TempDir()
		dbPath = filepath.Join(dir, "jobs.db")
		exitDir = filepath.Join(dir, "exits")
		sink = &cleanupGateProjector{}
		var holders *fakeExecHolders
		h, store, holders, closeHost = newSQLiteGateHosted(t, dbPath, exitDir, sink)

		v, err := h.Launch(context.Background(), nil, newRemoteLaunchReq(t))
		if err != nil {
			t.Fatal(err)
		}
		domain = v.LockDomain
		// Seed the projector's transient early-ack cache alongside RecordRemoteCleanup.
		sink.recordTransientEarlyAck(domain, "builder", "build")
		putsBefore := store.putCount()
		if err = h.RecordRemoteCleanup("builder", "build", domain, rawAck); err != nil {
			t.Fatal(err)
		}
		if store.putCount() != putsBefore {
			t.Fatalf("running early ack performed extra Put: before=%d after=%d", putsBefore, store.putCount())
		}
		assertPublishedUnproven(t, sink, domain, "running early ack")

		entered := make(chan struct{})
		release := make(chan struct{})
		releaseGate := sync.OnceFunc(func() { close(release) })
		t.Cleanup(releaseGate)
		var once sync.Once
		store.setHooks(
			func(row HostedJobRow) {
				if row.Terminal() && row.LockDomain == domain {
					once.Do(func() { close(entered) })
					<-release
				}
			},
			func(row HostedJobRow) bool {
				return row.Terminal() && row.LockDomain == domain
			},
		)

		exitDone := make(chan struct{})
		t.Cleanup(func() {
			releaseGate()
			<-exitDone
		})
		go func() {
			defer close(exitDone)
			holders.exit(v.HolderID, 0)
		}()
		wstestutil.WaitSignal(t, "terminal Put entered", entered)

		if got := h.LockSurvivors(); len(got) != 1 || got[0].LockDomain != domain {
			t.Fatalf("blocked terminal Put leaked census pass: %+v", got)
		}
		assertPublishedUnproven(t, sink, domain, "blocked terminal Put")

		releaseGate()
		wstestutil.WaitSignal(t, "holder exit handler finished", exitDone)

		if got := h.LockSurvivors(); len(got) != 1 || got[0].LockDomain != domain {
			t.Fatalf("failed terminal Put cleared survivor: %+v", got)
		}
		assertPublishedUnproven(t, sink, domain, "failed terminal Put")
		diskRows, loadErr := store.Load()
		if loadErr != nil || len(diskRows) != 1 || diskRows[0].RemoteCleanupProven() {
			t.Fatalf("failed terminal Put persisted proof on disk: rows=%+v err=%v", diskRows, loadErr)
		}
		return dbPath, exitDir, domain, h, store, sink, closeHost
	}

	t.Run("reload_after_failed_terminal_put_restores_unproven", func(t *testing.T) {
		dbPath, exitDir, domain, _, _, _, closeHost := runSetup(t)
		if err := closeHost(); err != nil {
			t.Fatal(err)
		}
		reloadedSink := &cleanupGateProjector{}
		reloadedSink.recordTransientEarlyAck(domain, "builder", "build")
		h2, _, _, _ := newSQLiteGateHosted(t, dbPath, exitDir, reloadedSink)

		assertPublishedUnproven(t, reloadedSink, domain, "reloaded unproven row")
		if got := h2.LockSurvivors(); len(got) != 1 || got[0].LockDomain != domain {
			t.Fatalf("reloaded host dropped unproven survivor: %+v", got)
		}
	})

	t.Run("retry_after_failed_terminal_put_persists_and_reloads_proven", func(t *testing.T) {
		dbPath, exitDir, domain, h, store, sink, closeHost := runSetup(t)
		store.setHooks(nil, nil)

		if err := h.RecordRemoteCleanup("builder", "build", domain, rawAck); err != nil {
			t.Fatal(err)
		}
		if got := h.LockSurvivors(); len(got) != 0 {
			t.Fatalf("retried ack left survivor: %+v", got)
		}
		assertPublishedProven(t, sink, domain, RemoteCleanupAcked, "retried early ack")
		if err := closeHost(); err != nil {
			t.Fatal(err)
		}

		reloadedSink := &cleanupGateProjector{}
		h2, _, _, _ := newSQLiteGateHosted(t, dbPath, exitDir, reloadedSink)

		assertPublishedProven(t, reloadedSink, domain, RemoteCleanupAcked, "reloaded proven row")
		if got := h2.LockSurvivors(); len(got) != 0 {
			t.Fatalf("reloaded proven row reported survivor: %+v", got)
		}
	})
}

func TestHostedPreSpawnRejectionTerminalPutGate(t *testing.T) {
	rawNeverStarted := json.RawMessage(`{"cleanup_state":"never_started"}`)

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "jobs.db")
	exitDir := filepath.Join(dir, "exits")
	sink := &cleanupGateProjector{}
	h, store, _, closeHost := newSQLiteGateHosted(t, dbPath, exitDir, sink)

	entered := make(chan struct{})
	release := make(chan struct{})
	releaseGate := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseGate)
	var domainMu sync.Mutex
	var domain string
	var once sync.Once
	store.setHooks(
		func(row HostedJobRow) {
			if row.Terminal() && row.LockProfile == "builder" {
				domainMu.Lock()
				domain = row.LockDomain
				domainMu.Unlock()
				once.Do(func() { close(entered) })
				<-release
			}
		},
		func(row HostedJobRow) bool {
			return row.Terminal() && row.LockProfile == "builder"
		},
	)

	req := newRemoteLaunchReq(t)
	req.BindJob = func(string) error { return errors.New("reject before holder launch") }

	var launchErr error
	launchDone := make(chan struct{})
	t.Cleanup(func() {
		releaseGate()
		<-launchDone
	})
	go func() {
		defer close(launchDone)
		_, launchErr = h.Launch(context.Background(), nil, req)
	}()
	wstestutil.WaitSignal(t, "pre-spawn terminal Put entered", entered)

	domainMu.Lock()
	dom := domain
	domainMu.Unlock()
	sink.recordTransientEarlyAck(dom, "builder", "build")

	if got := h.LockSurvivors(); len(got) != 1 || got[0].LockDomain != dom {
		t.Fatalf("blocked pre-spawn Put leaked census pass: %+v", got)
	}
	assertPublishedUnproven(t, sink, dom, "blocked pre-spawn Put")

	releaseGate()
	wstestutil.WaitSignal(t, "pre-spawn rejected Launch returned", launchDone)
	if launchErr == nil {
		t.Fatal("expected pre-spawn BindJob failure")
	}

	if got := h.LockSurvivors(); len(got) != 1 || got[0].LockDomain != dom {
		t.Fatalf("failed pre-spawn Put cleared survivor: %+v", got)
	}
	assertPublishedUnproven(t, sink, dom, "failed pre-spawn Put")
	diskRows, loadErr := store.Load()
	if loadErr != nil || len(diskRows) != 0 {
		t.Fatalf("failed pre-spawn Put wrote unexpected rows: rows=%+v err=%v", diskRows, loadErr)
	}

	// Clear fault injection and retry with the same never_started payload.
	store.setHooks(nil, nil)
	if err := h.RecordRemoteCleanup("builder", "build", dom, rawNeverStarted); err != nil {
		t.Fatal(err)
	}
	if got := h.LockSurvivors(); len(got) != 0 {
		t.Fatalf("retried never_started left survivor: %+v", got)
	}
	assertPublishedProven(t, sink, dom, RemoteCleanupNeverStarted, "retried never_started")
	if err := closeHost(); err != nil {
		t.Fatal(err)
	}

	reloadedSink := &cleanupGateProjector{}
	h2, _, _, _ := newSQLiteGateHosted(t, dbPath, exitDir, reloadedSink)

	assertPublishedProven(t, reloadedSink, dom, RemoteCleanupNeverStarted, "reloaded never_started")
	if got := h2.LockSurvivors(); len(got) != 0 {
		t.Fatalf("reloaded never_started reported survivor: %+v", got)
	}
}
