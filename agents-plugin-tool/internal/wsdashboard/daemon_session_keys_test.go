package wsdashboard

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type sessionKeysFixture struct {
	bindFn   func(cacheRoot string) error
	importFn func(ctx context.Context) error
	closeFn  func() error

	bindCalls   atomic.Int32
	importCalls atomic.Int32
	closeCalls  atomic.Int32
}

func (f *sessionKeysFixture) BindSessions(cacheRoot string) error {
	f.bindCalls.Add(1)
	if f.bindFn != nil {
		return f.bindFn(cacheRoot)
	}
	return nil
}

func (f *sessionKeysFixture) ImportSessions(ctx context.Context) error {
	f.importCalls.Add(1)
	if f.importFn != nil {
		return f.importFn(ctx)
	}
	return nil
}

func (f *sessionKeysFixture) Close() error {
	f.closeCalls.Add(1)
	if f.closeFn != nil {
		return f.closeFn()
	}
	return nil
}

type sessionRefreshNudgeFixture struct {
	startFn   func()
	closeFn   func()
	refreshFn func()

	startCalls   atomic.Int32
	closeCalls   atomic.Int32
	refreshCalls atomic.Int32
}

func (f *sessionRefreshNudgeFixture) Start() {
	f.startCalls.Add(1)
	if f.startFn != nil {
		f.startFn()
	}
}

func (f *sessionRefreshNudgeFixture) Close() {
	f.closeCalls.Add(1)
	if f.closeFn != nil {
		f.closeFn()
	}
}

func (f *sessionRefreshNudgeFixture) RefreshSessions() {
	f.refreshCalls.Add(1)
	if f.refreshFn != nil {
		f.refreshFn()
	}
}

type sessionKeysAcceptingAgents struct {
	stubAgentHost
	onStart func(accepting <-chan struct{})
}

func (a *sessionKeysAcceptingAgents) StartForPublication(_ func(replyID, project string), accepting <-chan struct{}) {
	if a.onStart != nil {
		a.onStart(accepting)
	}
}

func assertDashboardLockHeld(t testing.TB, dir string) {
	t.Helper()
	probe := flock.New(filepath.Join(dir, lockFileName))
	ok, err := probe.TryLock()
	if err != nil {
		t.Fatalf("probe dashboard.lock: %v", err)
	}
	if ok {
		_ = probe.Unlock()
		t.Fatal("expected dashboard.lock to be held")
	}
}

func assertDashboardLockFree(t testing.TB, dir string) {
	t.Helper()
	probe := flock.New(filepath.Join(dir, lockFileName))
	ok, err := probe.TryLock()
	if err != nil {
		t.Fatalf("probe dashboard.lock: %v", err)
	}
	if !ok {
		t.Fatal("expected dashboard.lock to be released")
	}
	_ = probe.Unlock()
}

func TestDaemonSessionKeysBindUnderLockAndErrors(t *testing.T) {
	t.Run("binds_under_lock_and_closes_on_shutdown", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		home := wstestutil.CanonicalTempDir(t)
		dir := filepath.Join(cacheRoot, "dashboard")
		imported := make(chan struct{})
		var importOnce sync.Once

		keys := &sessionKeysFixture{}
		keys.bindFn = func(gotRoot string) error {
			if gotRoot != cacheRoot {
				t.Errorf("BindSessions root = %q, want %q", gotRoot, cacheRoot)
			}
			assertDashboardLockHeld(t, dir)
			if keys.importCalls.Load() != 0 {
				t.Errorf("ImportSessions called before BindSessions finished")
			}
			return nil
		}
		keys.importFn = func(context.Context) error {
			importOnce.Do(func() { close(imported) })
			return nil
		}
		keys.closeFn = func() error {
			assertDashboardLockHeld(t, dir)
			return nil
		}

		d, err := StartDaemon(DaemonOptions{
			Dir:         dir,
			Home:        home,
			Port:        0,
			Version:     "test",
			SessionKeys: keys,
		})
		if err != nil {
			t.Fatalf("StartDaemon: %v", err)
		}
		wstestutil.CloseBeforeTempDir(t, func() error {
			d.Close()
			return nil
		})

		wstestutil.WaitSignal(t, "initial session import completed", imported)
		d.Close()
		waitDone(t, d)

		if keys.bindCalls.Load() != 1 || keys.closeCalls.Load() != 1 {
			t.Fatalf("unexpected lifecycle calls: bind=%d close=%d", keys.bindCalls.Load(), keys.closeCalls.Load())
		}
		assertDashboardLockFree(t, dir)
	})

	t.Run("refuses_bind_when_lock_held", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		home := wstestutil.CanonicalTempDir(t)
		dir := filepath.Join(cacheRoot, "dashboard")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		holder := flock.New(filepath.Join(dir, lockFileName))
		locked, err := holder.TryLock()
		if err != nil || !locked {
			t.Fatalf("acquire holder lock: locked=%v err=%v", locked, err)
		}
		defer func() { _ = holder.Unlock() }()

		keys := &sessionKeysFixture{}
		_, err = StartDaemon(DaemonOptions{
			Dir:         dir,
			Home:        home,
			Port:        0,
			Version:     "test",
			SessionKeys: keys,
			LockWait:    20 * time.Millisecond,
		})
		if !errors.Is(err, ErrLocked) {
			t.Fatalf("StartDaemon err = %v, want ErrLocked", err)
		}
		if keys.bindCalls.Load() != 0 || keys.importCalls.Load() != 0 || keys.closeCalls.Load() != 0 {
			t.Fatalf("SessionKeys touched on ErrLocked: bind=%d import=%d close=%d", keys.bindCalls.Load(), keys.importCalls.Load(), keys.closeCalls.Load())
		}
	})

	t.Run("bind_failure_surfaces_and_unlocks", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		home := wstestutil.CanonicalTempDir(t)
		dir := filepath.Join(cacheRoot, "dashboard")
		bindErr := errors.New("boom bind sessions")

		keys := &sessionKeysFixture{
			bindFn: func(string) error {
				assertDashboardLockHeld(t, dir)
				return bindErr
			},
		}
		_, err := StartDaemon(DaemonOptions{
			Dir:         dir,
			Home:        home,
			Port:        0,
			Version:     "test",
			SessionKeys: keys,
		})
		if !errors.Is(err, bindErr) {
			t.Fatalf("StartDaemon err = %v, want wrapped %v", err, bindErr)
		}
		if keys.bindCalls.Load() != 1 || keys.importCalls.Load() != 0 || keys.closeCalls.Load() != 0 {
			t.Fatalf("unexpected calls after bind failure: bind=%d import=%d close=%d", keys.bindCalls.Load(), keys.importCalls.Load(), keys.closeCalls.Load())
		}
		if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, fs.ErrNotExist) {
			t.Fatalf("endpoint file after bind failure: %v", statErr)
		}
		assertDashboardLockFree(t, dir)
	})
}

func TestDaemonSessionKeysImportStartsOnlyAfterAcceptingAndHealthUnblocked(t *testing.T) {
	cacheRoot := wstestutil.CanonicalTempDir(t)
	home := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(cacheRoot, "dashboard")

	importEntered := make(chan struct{})
	importRelease := make(chan struct{})
	refreshed := make(chan struct{})
	var releaseOnce, refreshOnce sync.Once
	releaseImport := func() { releaseOnce.Do(func() { close(importRelease) }) }
	defer releaseImport()

	var acceptingCh <-chan struct{}
	var preAcceptChecks atomic.Int32
	agents := &sessionKeysAcceptingAgents{
		onStart: func(accepting <-chan struct{}) {
			acceptingCh = accepting
			select {
			case <-accepting:
				t.Error("accepting channel already closed during StartForPublication")
			default:
			}
			if keys := preAcceptChecks.Load(); keys != 0 {
				t.Errorf("unexpected pre-accept check count %d", keys)
			}
			preAcceptChecks.Add(1)
		},
	}

	keys := &sessionKeysFixture{}
	keys.importFn = func(ctx context.Context) error {
		if acceptingCh == nil {
			t.Error("ImportSessions ran before StartForPublication captured accepting channel")
		} else {
			select {
			case <-acceptingCh:
			default:
				t.Error("ImportSessions started before Serve entered accepting state")
			}
		}
		close(importEntered)
		select {
		case <-importRelease:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	nudges := &sessionRefreshNudgeFixture{
		refreshFn: func() {
			refreshOnce.Do(func() { close(refreshed) })
		},
	}

	d, err := StartDaemon(DaemonOptions{
		Dir:         dir,
		Home:        home,
		Port:        0,
		Version:     "test",
		Agents:      agents,
		SessionKeys: keys,
		LeadNudges:  nudges,
		OnAgentsReady: func(*Daemon) {
			if keys.importCalls.Load() != 0 {
				t.Error("ImportSessions started before OnAgentsReady / Serve")
			}
		},
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	wstestutil.CloseBeforeTempDir(t, func() error {
		releaseImport()
		d.Close()
		waitDone(t, d)
		return nil
	})

	wstestutil.WaitSignal(t, "ImportSessions entered barrier", importEntered)
	if nudges.refreshCalls.Load() != 0 {
		t.Fatalf("RefreshSessions called before import completed: %d", nudges.refreshCalls.Load())
	}

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	client := &http.Client{Transport: localhostTestHTTPTransport()}
	info, err := Health(ctx, client, d.Endpoint())
	if err != nil {
		t.Fatalf("/health stalled or failed while import held at barrier: %v", err)
	}
	if info.Service != healthService || info.PID != os.Getpid() {
		t.Fatalf("unexpected /health payload: %+v", info)
	}

	releaseImport()
	wstestutil.WaitSignal(t, "LeadNudges.RefreshSessions called after import", refreshed)
	if keys.importCalls.Load() != 1 || nudges.refreshCalls.Load() != 1 {
		t.Fatalf("unexpected counts: import=%d refresh=%d", keys.importCalls.Load(), nudges.refreshCalls.Load())
	}

	d.Close()
	waitDone(t, d)
	if keys.closeCalls.Load() != 1 || nudges.closeCalls.Load() != 1 {
		t.Fatalf("unexpected close counts: keys=%d nudges=%d", keys.closeCalls.Load(), nudges.closeCalls.Load())
	}
}

func TestDaemonSessionKeysRefreshRetryAndNudgeAdapterSafety(t *testing.T) {
	t.Run("retries_failed_import_then_refreshes", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		home := wstestutil.CanonicalTempDir(t)
		dir := filepath.Join(cacheRoot, "dashboard")
		refreshed := make(chan struct{})
		var refreshOnce sync.Once
		var attempt atomic.Int32

		keys := &sessionKeysFixture{
			importFn: func(context.Context) error {
				if attempt.Add(1) == 1 {
					return errors.New("transient import failure")
				}
				return nil
			},
		}
		nudges := &sessionRefreshNudgeFixture{
			refreshFn: func() {
				refreshOnce.Do(func() { close(refreshed) })
			},
		}

		d, err := StartDaemon(DaemonOptions{
			Dir:         dir,
			Home:        home,
			Port:        0,
			Version:     "test",
			SessionKeys: keys,
			LeadNudges:  nudges,
		})
		if err != nil {
			t.Fatalf("StartDaemon: %v", err)
		}
		wstestutil.CloseBeforeTempDir(t, func() error {
			d.Close()
			waitDone(t, d)
			return nil
		})

		wstestutil.WaitSignal(t, "LeadNudges.RefreshSessions called after retry", refreshed)
		if got := attempt.Load(); got != 2 {
			t.Fatalf("ImportSessions attempts = %d, want 2", got)
		}
		if nudges.refreshCalls.Load() != 1 {
			t.Fatalf("RefreshSessions calls = %d, want 1", nudges.refreshCalls.Load())
		}
	})

	t.Run("non_refresh_nudges_and_close_fence", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		home := wstestutil.CanonicalTempDir(t)
		dir := filepath.Join(cacheRoot, "dashboard")
		imported := make(chan struct{})
		var importOnce sync.Once
		var starts, stops atomic.Int32

		keys := &sessionKeysFixture{
			importFn: func(context.Context) error {
				importOnce.Do(func() { close(imported) })
				return nil
			},
		}
		plainNudges := daemonNudgeFixture{
			start: func() { starts.Add(1) },
			stop:  func() { stops.Add(1) },
		}

		d, err := StartDaemon(DaemonOptions{
			Dir:         dir,
			Home:        home,
			Port:        0,
			Version:     "test",
			SessionKeys: keys,
			LeadNudges:  plainNudges,
		})
		if err != nil {
			t.Fatalf("StartDaemon: %v", err)
		}
		wstestutil.CloseBeforeTempDir(t, func() error {
			d.Close()
			waitDone(t, d)
			return nil
		})
		wstestutil.WaitSignal(t, "import completed with plain nudges", imported)
		d.Close()
		waitDone(t, d)
		if starts.Load() != 1 || stops.Load() != 1 {
			t.Fatalf("plain nudge lifecycle: start=%d stop=%d", starts.Load(), stops.Load())
		}

		refNudges := &sessionRefreshNudgeFixture{}
		wrapped, adapter := wrapSessionNudgeAdapter(refNudges)
		if adapter == nil {
			t.Fatal("expected sessionNudgeAdapter for RefreshSessions-capable LeadNudges")
		}
		wrapped.Start()
		wrapped.Close()
		adapter.refresh()
		if refNudges.startCalls.Load() != 1 || refNudges.closeCalls.Load() != 1 || refNudges.refreshCalls.Load() != 0 {
			t.Fatalf("adapter failed to fence RefreshSessions after Close: start=%d close=%d refresh=%d", refNudges.startCalls.Load(), refNudges.closeCalls.Load(), refNudges.refreshCalls.Load())
		}
	})
}

func TestDaemonSessionKeysFailedStartAndCloseJoinBeforeUnlock(t *testing.T) {
	t.Run("pre_publish_failure_closes_bound_keys_before_unlock", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		home := wstestutil.CanonicalTempDir(t)
		dir := filepath.Join(cacheRoot, "dashboard")
		if err := os.MkdirAll(filepath.Join(dir, "metadata.sqlite"), 0o755); err != nil {
			t.Fatal(err)
		}

		keys := &sessionKeysFixture{
			closeFn: func() error {
				assertDashboardLockHeld(t, dir)
				return nil
			},
		}
		_, err := StartDaemon(DaemonOptions{
			Dir:         dir,
			Home:        home,
			Port:        0,
			Version:     "test",
			SessionKeys: keys,
		})
		if err == nil {
			t.Fatal("expected StartDaemon to fail when metadata.sqlite is a directory")
		}
		if keys.bindCalls.Load() != 1 || keys.importCalls.Load() != 0 || keys.closeCalls.Load() != 1 {
			t.Fatalf("unexpected calls after pre-publish failure: bind=%d import=%d close=%d", keys.bindCalls.Load(), keys.importCalls.Load(), keys.closeCalls.Load())
		}
		assertDashboardLockFree(t, dir)
	})

	t.Run("publish_failure_runs_before_unlock_and_closes_once", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		home := wstestutil.CanonicalTempDir(t)
		dir := filepath.Join(cacheRoot, "dashboard")
		if err := os.MkdirAll(filepath.Join(dir, endpointFileName), 0o755); err != nil {
			t.Fatal(err)
		}

		var beforeUnlockCalls atomic.Int32
		keys := &sessionKeysFixture{
			closeFn: func() error {
				assertDashboardLockHeld(t, dir)
				if beforeUnlockCalls.Load() != 1 {
					t.Errorf("SessionKeys.Close ran before BeforeUnlock (beforeUnlockCalls=%d)", beforeUnlockCalls.Load())
				}
				return nil
			},
		}
		_, err := StartDaemon(DaemonOptions{
			Dir:         dir,
			Home:        home,
			Port:        0,
			Version:     "test",
			SessionKeys: keys,
			BeforeUnlock: func() {
				assertDashboardLockHeld(t, dir)
				if keys.closeCalls.Load() != 0 {
					t.Errorf("SessionKeys.Close ran before BeforeUnlock finished")
				}
				beforeUnlockCalls.Add(1)
			},
		})
		if err == nil || !strings.Contains(err.Error(), "write endpoint file") {
			t.Fatalf("StartDaemon err = %v, want write endpoint file error", err)
		}
		if beforeUnlockCalls.Load() != 1 || keys.bindCalls.Load() != 1 || keys.importCalls.Load() != 0 || keys.closeCalls.Load() != 1 {
			t.Fatalf("unexpected counts after publish failure: beforeUnlock=%d bind=%d import=%d close=%d", beforeUnlockCalls.Load(), keys.bindCalls.Load(), keys.importCalls.Load(), keys.closeCalls.Load())
		}
		assertDashboardLockFree(t, dir)
	})

	t.Run("close_cancels_and_joins_import_before_unlock", func(t *testing.T) {
		cacheRoot := wstestutil.CanonicalTempDir(t)
		home := wstestutil.CanonicalTempDir(t)
		dir := filepath.Join(cacheRoot, "dashboard")

		importEntered := make(chan struct{})
		importSawCancel := make(chan struct{})
		allowImportExit := make(chan struct{})
		var releaseOnce sync.Once
		releaseImport := func() { releaseOnce.Do(func() { close(allowImportExit) }) }
		defer releaseImport()

		var importExited, beforeUnlockDone atomic.Bool
		var eventsMu sync.Mutex
		var events []string
		record := func(ev string) {
			eventsMu.Lock()
			events = append(events, ev)
			eventsMu.Unlock()
		}

		keys := &sessionKeysFixture{
			importFn: func(ctx context.Context) error {
				close(importEntered)
				<-ctx.Done()
				close(importSawCancel)
				<-allowImportExit
				importExited.Store(true)
				record("import_exit")
				return ctx.Err()
			},
			closeFn: func() error {
				assertDashboardLockHeld(t, dir)
				if !importExited.Load() {
					t.Error("SessionKeys.Close ran before ImportSessions exited")
				}
				if !beforeUnlockDone.Load() {
					t.Error("SessionKeys.Close ran before BeforeUnlock finished")
				}
				record("keys_close")
				return nil
			},
		}
		nudges := &sessionRefreshNudgeFixture{}

		d, err := StartDaemon(DaemonOptions{
			Dir:         dir,
			Home:        home,
			Port:        0,
			Version:     "test",
			SessionKeys: keys,
			LeadNudges:  nudges,
			BeforeUnlock: func() {
				assertDashboardLockHeld(t, dir)
				if !importExited.Load() {
					t.Error("BeforeUnlock ran before ImportSessions exited")
				}
				if keys.closeCalls.Load() != 0 {
					t.Error("SessionKeys.Close ran before BeforeUnlock")
				}
				beforeUnlockDone.Store(true)
				record("before_unlock")
			},
		})
		if err != nil {
			t.Fatalf("StartDaemon: %v", err)
		}
		wstestutil.CloseBeforeTempDir(t, func() error {
			releaseImport()
			d.Close()
			waitDone(t, d)
			return nil
		})

		wstestutil.WaitSignal(t, "ImportSessions entered", importEntered)
		closeDone := make(chan struct{})
		go func() {
			defer close(closeDone)
			d.Close()
		}()

		wstestutil.WaitSignal(t, "ImportSessions observed cancellation", importSawCancel)
		assertDashboardLockHeld(t, dir)
		if beforeUnlockDone.Load() || keys.closeCalls.Load() != 0 {
			t.Fatalf("Close progressed while ImportSessions was still running: beforeUnlock=%v keysClose=%d", beforeUnlockDone.Load(), keys.closeCalls.Load())
		}

		releaseImport()
		wstestutil.WaitSignal(t, "Daemon.Close returned", closeDone)
		waitDone(t, d)

		if keys.closeCalls.Load() != 1 || nudges.refreshCalls.Load() != 0 {
			t.Fatalf("unexpected final counts: close=%d refresh=%d", keys.closeCalls.Load(), nudges.refreshCalls.Load())
		}
		eventsMu.Lock()
		gotEvents := strings.Join(events, ",")
		eventsMu.Unlock()
		if want := "import_exit,before_unlock,keys_close"; gotEvents != want {
			t.Fatalf("teardown order = %q, want %q", gotEvents, want)
		}
		assertDashboardLockFree(t, dir)
	})
}

type rosterNudgeFixture struct {
	sessionRefreshNudgeFixture
	ready   <-chan struct{}
	members func() []string
}

func (f *rosterNudgeFixture) SetSessionRoster(ready <-chan struct{}, members func() []string) {
	f.ready, f.members = ready, members
}

func TestDaemonRosterPassedToWrappedNudges(t *testing.T) {
	cacheRoot := wstestutil.CanonicalTempDir(t)
	home := wstestutil.CanonicalTempDir(t)
	project := wstestutil.CanonicalTempDir(t)
	dir := filepath.Join(cacheRoot, "dashboard")
	register(t, dir, "alphabravo", project, time.Now())
	n := &rosterNudgeFixture{}
	started := make(chan struct{})
	n.startFn = func() { close(started) }
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: home, Port: 0, Version: "test", Sessions: newFakeSource(), SessionKeys: &sessionKeysFixture{}, LeadNudges: n})
	if err != nil {
		t.Fatal(err)
	}
	wstestutil.CloseBeforeTempDir(t, func() error { d.Close(); waitDone(t, d); return nil })
	wstestutil.WaitSignal(t, "wrapped nudges started", started)
	if n.ready == nil || n.members == nil {
		t.Fatal("daemon did not pass roster to original wrapped nudges")
	}
	if n.ready != d.InitialRefreshDone() {
		t.Fatal("wrong readiness barrier")
	}
	wstestutil.WaitSignal(t, "real Index initial refresh", n.ready)
	if got := n.members(); len(got) != 1 || got[0] != "alphabravo" {
		t.Fatalf("Index roster=%v", got)
	}
	if _, ok := d.leadNudges.(*sessionNudgeAdapter); !ok {
		t.Fatalf("nudges were not wrapped: %T", d.leadNudges)
	}
}
