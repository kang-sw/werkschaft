package wsdashboard

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type cutoverSuccessorRun struct {
	done chan struct{}
	d    *Daemon
	err  error
}

func launchCutoverSuccessor(dir, home, version string) *cutoverSuccessorRun {
	r := &cutoverSuccessorRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.d, r.err = StartDaemon(DaemonOptions{
			Dir: dir, Home: home, Port: 0, Version: version, LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		})
	}()
	return r
}

func waitCutoverSuccessor(t *testing.T, r *cutoverSuccessorRun) error {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case <-r.done:
		return r.err
	case <-ctx.Done():
		t.Fatal("successor StartDaemon did not return")
		return nil
	}
}

// launchCutoverSuccessorLockedTrigger starts a successor whose locked
// recheck preflight first runs trigger (creating racing holder work at
// the locked boundary) and then delegates to the real production
// preflight, so the refusal under test is the production check itself.
func launchCutoverSuccessorLockedTrigger(dir, home, version string, trigger func()) *cutoverSuccessorRun {
	r := &cutoverSuccessorRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		hooks := defaultHolderCutoverStartHooks()
		realPreflight := hooks.preflight
		var once sync.Once
		hooks.preflight = func(ctx context.Context, gotDir string) error {
			once.Do(trigger)
			return realPreflight(ctx, gotDir)
		}
		r.d, r.err = startDaemonWithHooks(DaemonOptions{
			Dir: dir, Home: home, Port: 0, Version: version, LockWait: 200 * time.Millisecond,
			Harnesses: testHarnessTraits(),
		}, func(*planUsageStore) {}, hooks)
	}()
	return r
}

func cutoverOldServer(t *testing.T, dir string, shutdownCalled *atomic.Bool) (*httptest.Server, Endpoint) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			writeJSON(w, http.StatusOK, HealthInfo{
				Service: healthService, PID: os.Getpid(), Version: "0.55.8-dev",
				StartedAt: "2026-01-01T00:00:00Z",
			})
		case "/shutdown":
			shutdownCalled.Store(true)
			_ = os.Remove(filepath.Join(dir, endpointFileName))
			writeJSON(w, http.StatusAccepted, map[string]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	ep := Endpoint{
		SchemaVersion: endpointSchemaVersion, Port: srv.Listener.Addr().(*net.TCPAddr).Port,
		PID: os.Getpid(), Version: "0.55.8-dev", Token: "old-token", StartedAt: "2026-01-01T00:00:00Z",
	}
	if err := writeEndpoint(dir, ep); err != nil {
		srv.Close()
		t.Fatal(err)
	}
	return srv, ep
}

// cutoverUnhealthyServer publishes an endpoint whose /health always
// fails, so Ensure takes the unreachable-predecessor spawn path instead
// of draining anyone.
func cutoverUnhealthyServer(t *testing.T, dir string, shutdownCalled *atomic.Bool) (*httptest.Server, Endpoint) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			writeJSON(w, http.StatusInternalServerError, map[string]any{})
		case "/shutdown":
			shutdownCalled.Store(true)
			_ = os.Remove(filepath.Join(dir, endpointFileName))
			writeJSON(w, http.StatusAccepted, map[string]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	ep := Endpoint{
		SchemaVersion: endpointSchemaVersion, Port: srv.Listener.Addr().(*net.TCPAddr).Port,
		PID: os.Getpid(), Version: "0.55.8-dev", Token: "old-token", StartedAt: "2026-01-01T00:00:00Z",
	}
	if err := writeEndpoint(dir, ep); err != nil {
		srv.Close()
		t.Fatal(err)
	}
	return srv, ep
}

func cutoverWriteOldSentinel(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "sessions", "oldreply0001", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("retained old transcript\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEnsureHandoffCutoverPreliminaryRefusesRealHolderWork(t *testing.T) {
	for _, spawnBefore := range []bool{false, true} {
		mode := "direct"
		if spawnBefore {
			mode = "prepared"
		}
		for _, kind := range []string{"reserved", "live", "unacked"} {
			t.Run(mode+"/"+kind, func(t *testing.T) {
				dir := t.TempDir()
				writeTestMinorFloor(t, dir, "0.55\n")
				sentinel := cutoverWriteOldSentinel(t, dir)
				fixture := startCutoverHolderFixture(t, dir)
				fixture.startRacing(kind)
				var shutdownCalled atomic.Bool
				srv, _ := cutoverOldServer(t, dir, &shutdownCalled)
				defer srv.Close()
				before := cutoverOldTreeSnapshot(t, dir)

				opts := ensureOpts(dir, "0.56.0-dev", func([]string) error {
					t.Error("Spawn called despite preliminary preflight refusal")
					return errors.New("spawn must not run")
				})
				opts.HTTP = srv.Client()
				opts.SpawnBeforeShutdown = spawnBefore
				opts.StartWait = time.Millisecond
				opts.SuccessorProgress = zeroSuccessorProgress
				opts.PollInterval = time.Hour
				opts.PrepareSuccessor = func([]string) (func(bool) error, error) {
					t.Error("PrepareSuccessor called despite preliminary preflight refusal")
					return nil, errors.New("prepare must not run")
				}
				outcome, err := Ensure(context.Background(), opts)
				if outcome != OutcomeUnavailable || err == nil ||
					!errors.Is(err, ErrCutoverHoldersActive) || errors.Is(err, ErrCutoverRecordsUnresolved) ||
					strings.Count(err.Error(), cutoverStopHoldersHint) != 1 ||
					!strings.Contains(err.Error(), "holder cutover preflight before predecessor replacement") ||
					!strings.Contains(err.Error(), "finish or complete outstanding old-owner work") {
					t.Fatalf("Ensure = (%s, %v), want typed preliminary preflight refusal with one opt-in hint", outcome, err)
				}
				if shutdownCalled.Load() {
					t.Fatal("predecessor drained despite preliminary preflight refusal")
				}
				if got := readTestMinorFloor(t, dir); got != "0.55\n" {
					t.Fatalf("floor after preliminary refusal = %q, want 0.55\\n", got)
				}
				if after := cutoverOldTreeSnapshot(t, dir); !cutoverSameTree(before, after) {
					t.Fatalf("preliminary refusal changed old data:\nbefore %v\nafter  %v", before, after)
				}
				if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("preliminary refusal created metadata store: %v", statErr)
				}
				if raw, readErr := os.ReadFile(sentinel); readErr != nil || string(raw) != "retained old transcript\n" {
					t.Fatalf("old sentinel changed: %q (%v)", raw, readErr)
				}
			})
		}
	}
}

func TestEnsureHandoffCutoverRacingWorkAndOriginalOwnerRecovery(t *testing.T) {
	// The unconsented healthy-predecessor handoff this test used to race no
	// longer exists: a live predecessor now short-circuits as holders-active
	// before any drain or census. The equivalent locked-boundary evidence
	// uses an unreachable predecessor (the spawn path, so no one is drained)
	// and creates the racing holder work inside the successor's locked
	// recheck, immediately before the real production preflight runs.
	for _, kind := range []string{"reserved", "live", "unacked"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			writeTestMinorFloor(t, dir, "0.55\n")
			sentinel := cutoverWriteOldSentinel(t, dir)
			fixture := startCutoverHolderFixture(t, dir)
			var shutdownCalled atomic.Bool
			srv, ep := cutoverUnhealthyServer(t, dir, &shutdownCalled)
			defer srv.Close()
			before := cutoverOldTreeSnapshot(t, dir)

			home := t.TempDir()
			var racingID string
			var successor *cutoverSuccessorRun
			spawn := func([]string) error {
				successor = launchCutoverSuccessorLockedTrigger(dir, home, "0.56.0-dev", func() {
					racingID = fixture.startRacing(kind)
				})
				return nil
			}
			opts := ensureOpts(dir, "0.56.0-dev", spawn)
			opts.HTTP = srv.Client()
			opts.StartWait = time.Millisecond
			opts.SuccessorProgress = zeroSuccessorProgress
			opts.PollInterval = time.Hour
			opts.PrepareSuccessor = func([]string) (func(bool) error, error) {
				t.Error("PrepareSuccessor called on the unreachable-predecessor spawn path")
				return nil, errors.New("prepare must not run")
			}
			outcome, err := Ensure(context.Background(), opts)
			if outcome != OutcomeUnavailable || err == nil ||
				!strings.Contains(err.Error(), "restart the original owner") ||
				!strings.Contains(err.Error(), "normal durable consumption") {
				t.Fatalf("Ensure = (%s, %v), want original-owner recovery guidance", outcome, err)
			}
			if shutdownCalled.Load() {
				t.Fatal("unreachable predecessor was drained on the unconsented path")
			}
			if successor == nil {
				t.Fatal("successor was not started after handoff")
			}
			startErr := waitCutoverSuccessor(t, successor)
			if successor.d != nil {
				successor.d.Close()
				waitDone(t, successor.d)
			}
			if startErr == nil {
				t.Fatal("locked recheck admitted racing holder work")
			}
			wantState := map[string]string{
				"reserved": "still holds a reservation",
				"live":     "is still running",
				"unacked":  "has an unacknowledged exit",
			}[kind]
			for _, want := range []string{
				"holder cutover recheck under " + lockFileName,
				"restart the original owner",
				wantState,
			} {
				if !strings.Contains(startErr.Error(), want) {
					t.Fatalf("locked recheck error = %v, want %q", startErr, want)
				}
			}
			if got := readTestMinorFloor(t, dir); got != "0.55\n" {
				t.Fatalf("floor after locked recheck refusal = %q, want 0.55\\n", got)
			}
			// Nothing was drained, so the predecessor endpoint file and
			// the rest of the old tree must be byte-identical.
			if after := cutoverOldTreeSnapshot(t, dir); !cutoverSameTree(before, after) {
				t.Fatalf("locked recheck refusal changed old data:\nbefore %v\nafter  %v", before, after)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("locked recheck refusal opened metadata store: %v", statErr)
			}
			if gotEp, epErr := ReadEndpoint(dir); epErr != nil || gotEp.Token != ep.Token || gotEp.Version != ep.Version {
				t.Fatalf("endpoint after locked recheck refusal = (%+v, %v), want unchanged predecessor endpoint %+v", gotEp, epErr, ep)
			}
			if raw, readErr := os.ReadFile(sentinel); readErr != nil || string(raw) != "retained old transcript\n" {
				t.Fatalf("old sentinel changed: %q (%v)", raw, readErr)
			}

			// The original owner completes normal durable consumption and Ack.
			fixture.consumeRacing(kind, racingID)

			// Simulate the predecessor being gone; retry the 0.56 cutover.
			srv.Close()
			if err := os.Remove(filepath.Join(dir, endpointFileName)); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			var retry *cutoverSuccessorRun
			retryOpts := ensureOpts(dir, "0.56.0-dev", func([]string) error {
				retry = launchCutoverSuccessor(dir, t.TempDir(), "0.56.0-dev")
				return nil
			})
			retryOpts.HTTP = srv.Client()
			retryOpts.StartWait = positiveEnsureBudget()
			retryOpts.PollInterval = 10 * time.Millisecond
			outcome, err = Ensure(context.Background(), retryOpts)
			if err != nil || outcome != OutcomeStarted {
				t.Fatalf("retry Ensure = (%s, %v), want started", outcome, err)
			}
			if retry == nil {
				t.Fatal("retry did not start successor")
			}
			if err := waitCutoverSuccessor(t, retry); err != nil || retry.d == nil {
				t.Fatalf("retry StartDaemon = (%v, %v), want running daemon", retry.d, err)
			}
			if got := readTestMinorFloor(t, dir); got != "0.56\n" {
				t.Fatalf("floor after cutover = %q, want 0.56\\n", got)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "metadata.sqlite")); statErr != nil {
				t.Fatalf("metadata store missing after cutover: %v", statErr)
			}
			if ep, readErr := ReadEndpoint(dir); readErr != nil || ep.Version != "0.56.0-dev" {
				t.Fatalf("published endpoint = (%+v, %v), want 0.56.0-dev", ep, readErr)
			}
			if raw, readErr := os.ReadFile(sentinel); readErr != nil || string(raw) != "retained old transcript\n" {
				t.Fatalf("old sentinel changed after cutover: %q (%v)", raw, readErr)
			}

			// A compatible restart skips first-cutover preflight while Core stays live.
			retry.d.Close()
			waitDone(t, retry.d)
			hooks := holderCutoverStartHooks{preflight: func(context.Context, string) error {
				t.Error("preflight called on compatible restart with live Core")
				return errors.New("preflight must be skipped")
			}}
			d2, err := startDaemonWithHooks(DaemonOptions{
				Dir: dir, Home: t.TempDir(), Port: 0, Version: "0.56.1", LockWait: 200 * time.Millisecond,
				Harnesses: testHarnessTraits(),
			}, func(*planUsageStore) {}, hooks)
			if err != nil {
				t.Fatalf("compatible restart with live Core: %v", err)
			}
			if got := readTestMinorFloor(t, dir); got != "0.56\n" {
				t.Fatalf("floor after compatible restart = %q, want 0.56\\n", got)
			}
			children := fixture.children()
			if len(children) != 1 || !children[0].Acked || children[0].State != "exited" {
				t.Fatalf("live Core child after compatible restart = %+v", children)
			}
			d2.Close()
			waitDone(t, d2)
		})
	}
}

func cutoverArgCount(args []string, want string) int {
	n := 0
	for _, arg := range args {
		if arg == want {
			n++
		}
	}
	return n
}

func TestEnsureHandoffCutoverDetachedCensusAndArgv(t *testing.T) {
	t.Run("absence without opt-in classifies live holder from census", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		fixture := startCutoverHolderFixture(t, dir)
		fixture.launch(true)
		var spawned []string
		opts := ensureOpts(dir, "0.56.0-dev", func(args []string) error {
			spawned = append([]string(nil), args...)
			return nil
		})
		opts.StartWait = time.Millisecond
		opts.SuccessorProgress = zeroSuccessorProgress
		opts.PollInterval = time.Hour
		outcome, err := Ensure(context.Background(), opts)
		if outcome != OutcomeUnavailable || !errors.Is(err, ErrCutoverHoldersActive) ||
			errors.Is(err, ErrCutoverRecordsUnresolved) || strings.Count(err.Error(), cutoverStopHoldersHint) != 1 ||
			!strings.Contains(err.Error(), "successor did not become ready") {
			t.Fatalf("Ensure = (%s, %v), want typed detached-census holders-active refusal", outcome, err)
		}
		if got := cutoverArgCount(spawned, "--cutover-stop-holders"); got != 0 {
			t.Fatalf("absence spawn args = %v, want no opt-in flag without consent", spawned)
		}
		if got := readTestMinorFloor(t, dir); got != "0.55\n" {
			t.Fatalf("floor after detached refusal = %q, want 0.55\\n", got)
		}
	})

	t.Run("absence with opt-in passes flag to spawn", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		var spawned []string
		opts := ensureOpts(dir, "0.56.0-dev", func(args []string) error {
			spawned = append([]string(nil), args...)
			return nil
		})
		opts.CutoverStopHolders = true
		opts.StartWait = time.Millisecond
		opts.SuccessorProgress = zeroSuccessorProgress
		opts.PollInterval = time.Hour
		outcome, err := Ensure(context.Background(), opts)
		if outcome != OutcomeUnavailable || err == nil || !strings.Contains(err.Error(), "successor did not become ready") {
			t.Fatalf("Ensure = (%s, %v), want unavailable after clean census", outcome, err)
		}
		if got := cutoverArgCount(spawned, "--cutover-stop-holders"); got != 1 {
			t.Fatalf("absence spawn args = %v, want exactly one opt-in flag", spawned)
		}
	})

	t.Run("alive with opt-in defers preliminary refusal to successor", func(t *testing.T) {
		dir := t.TempDir()
		writeTestMinorFloor(t, dir, "0.55\n")
		fixture := startCutoverHolderFixture(t, dir)
		fixture.launch(true)
		var shutdownCalled atomic.Bool
		srv, _ := cutoverOldServer(t, dir, &shutdownCalled)
		defer srv.Close()
		var prepared []string
		var admitted atomic.Bool
		opts := ensureOpts(dir, "0.56.0-dev", func([]string) error {
			t.Error("Spawn used on the prepared-successor path")
			return errors.New("spawn must not run")
		})
		opts.HTTP = srv.Client()
		opts.SpawnBeforeShutdown = true
		opts.CutoverStopHolders = true
		opts.StartWait = time.Millisecond
		opts.SuccessorProgress = zeroSuccessorProgress
		opts.PollInterval = time.Hour
		opts.PrepareSuccessor = func(args []string) (func(bool) error, error) {
			prepared = append([]string(nil), args...)
			return func(allow bool) error {
				admitted.Store(allow)
				return nil
			}, nil
		}
		outcome, err := Ensure(context.Background(), opts)
		if outcome != OutcomeUnavailable || !errors.Is(err, ErrCutoverRecordsUnresolved) ||
			errors.Is(err, ErrCutoverHoldersActive) || strings.Contains(err.Error(), cutoverStopHoldersHint) ||
			!strings.Contains(err.Error(), "after --cutover-stop-holders was requested") {
			t.Fatalf("Ensure = (%s, %v), want typed detached opt-in records-unresolved refusal", outcome, err)
		}
		if !shutdownCalled.Load() || !admitted.Load() {
			t.Fatalf("predecessor drain/admission = %v/%v, want preliminary refusal deferred to successor", shutdownCalled.Load(), admitted.Load())
		}
		if got := cutoverArgCount(prepared, "--cutover-stop-holders"); got != 1 {
			t.Fatalf("prepared successor args = %v, want exactly one opt-in flag", prepared)
		}
		if got := readTestMinorFloor(t, dir); got != "0.55\n" {
			t.Fatalf("floor after opt-in detached refusal = %q, want 0.55\\n", got)
		}
	})
}
