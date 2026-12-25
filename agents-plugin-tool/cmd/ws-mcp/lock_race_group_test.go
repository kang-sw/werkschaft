package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsracegroup"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const raceGroupTestToken = "0123456789abcdef0123456789abcdef"

// raceGroupServer is a real loopback grant server answering every request
// for raceGroupTestToken with decision; it counts the requests it resolved.
type raceGroupServer struct {
	*wsracegroup.Server
	mu    sync.Mutex
	calls int
	// trace, when set, records "grant" as each request is resolved.
	trace *raceGroupRemoteTrace
}

func startRaceGroupServer(t *testing.T, decision wsracegroup.Decision) *raceGroupServer {
	t.Helper()
	s := &raceGroupServer{}
	srv, err := wsracegroup.Listen(func(_ context.Context, token string) (wsracegroup.Decision, error) {
		if token != raceGroupTestToken {
			return wsracegroup.Decision{}, errors.New("unknown token")
		}
		s.mu.Lock()
		s.calls++
		trace := s.trace
		s.mu.Unlock()
		if trace != nil {
			trace.add("grant")
		}
		return decision, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	s.Server = srv
	return s
}

func (s *raceGroupServer) setTrace(trace *raceGroupRemoteTrace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trace = trace
}

// grantListener is a loopback endpoint that stays bound for the whole test
// (no freed port another process could take) but never answers a grant:
// hold=false closes each connection at once, hold=true keeps it open and
// silent until cleanup.
func grantListener(t *testing.T, hold bool) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var held []net.Conn
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			if !hold {
				conn.Close()
				continue
			}
			mu.Lock()
			held = append(held, conn)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		wstestutil.WaitSignal(t, "grant listener exit", done)
		mu.Lock()
		defer mu.Unlock()
		for _, c := range held {
			c.Close()
		}
	})
	return ln.Addr().String()
}

func (s *raceGroupServer) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// raceGroupLocalRun runs one local controller through the CLI entry point (so
// the race flags and runLockController wiring are both exercised). The
// payload writes marker only if it is ever admitted.
type raceGroupLocalRun struct {
	domain, root, marker string
	stdout, stderr       *controllerCapture
	code                 int
}

func runRaceGroupLocal(t *testing.T, address string) *raceGroupLocalRun {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := wstestutil.CanonicalTempDir(t)
	r := &raceGroupLocalRun{domain: uuid.NewString(), root: filepath.Join(dir, "locks"), marker: filepath.Join(dir, "payload-ran"),
		stdout: newControllerCapture(), stderr: newControllerCapture()}
	env := append(lockTestEnv(t, os.Environ()), "REMOTE_FIXTURE_FILE="+r.marker)
	rt := lockRuntime{Dir: dir, Env: env, Executable: self, Stdin: strings.NewReader(""), Stdout: r.stdout, Stderr: r.stderr, Stops: make(chan os.Signal, 1)}
	args := []string{"--domain", r.domain, "--lock-root", r.root, "--profile-file", filepath.Join(dir, "absent"), "--lane", "p1",
		"--race-address", address, "--race-token", raceGroupTestToken, "--", self, "remote-fixture", "hold-env", "0"}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	done := make(chan struct{})
	go func() { r.code = runLockCommand(ctx, args, rt); close(done) }()
	wstestutil.WaitSignal(t, "local race_group controller completed", done)
	return r
}

// assertCancelledWithoutPayload checks the completed controller's result
// trailer, notice and that the payload was never admitted. The controller
// joined its supervisor domain before returning, so the marker check is a
// post-completion read, not a negative wait.
func (r *raceGroupLocalRun) assertCancelledWithoutPayload(t *testing.T, notice string) {
	t.Helper()
	stderr := r.stderr.String()
	if r.code != 1 || !strings.HasSuffix(stderr, wslock.FormatResult(r.domain, wslock.OutcomeCancelled, 1, nil)) {
		t.Fatalf("exit=%d want 1 cancelled; stderr=%q", r.code, stderr)
	}
	if !strings.Contains(stderr, "ws-mcp lock: notice: "+notice) {
		t.Fatalf("missing notice %q: %q", notice, stderr)
	}
	if _, err := os.Stat(r.marker); !os.IsNotExist(err) {
		t.Fatalf("payload ran: %v", err)
	}
	if out := r.stdout.String(); out != "" {
		t.Fatalf("payload output %q", out)
	}
	remoteEmpty(t, r.root, "p1", r.domain)
}

func TestRaceGroupLocalLostNeverRunsPayload(t *testing.T) {
	srv := startRaceGroupServer(t, wsracegroup.Decision{Winner: "exec-winner"})
	r := runRaceGroupLocal(t, srv.Address())
	r.assertCancelledWithoutPayload(t, wsracegroup.LostNotice("exec-winner"))
	if n := srv.requests(); n != 1 {
		t.Fatalf("grant requests=%d want 1", n)
	}
}

func TestRaceGroupLocalWinRunsPayload(t *testing.T) {
	srv := startRaceGroupServer(t, wsracegroup.Decision{Win: true, Winner: "exec-self"})
	r := runRaceGroupLocal(t, srv.Address())
	stderr := r.stderr.String()
	if r.code != 0 || !strings.HasSuffix(stderr, wslock.FormatResult(r.domain, wslock.OutcomePass, 0, nil)) {
		t.Fatalf("exit=%d want 0 pass; stderr=%q", r.code, stderr)
	}
	if raw, err := os.ReadFile(r.marker); err != nil || string(raw) != "ran" {
		t.Fatalf("payload marker=%q err=%v", raw, err)
	}
	if strings.Contains(stderr, "race_") {
		t.Fatalf("winner carries a race notice: %q", stderr)
	}
	if n := srv.requests(); n != 1 {
		t.Fatalf("grant requests=%d want 1", n)
	}
	remoteEmpty(t, r.root, "p1", r.domain)
}

func TestRaceGroupLocalFailClosedWithoutGrantServer(t *testing.T) {
	// The endpoint stays bound but drops every request unanswered, as a
	// coordinator without state would: no freed port is ever re-dialed.
	r := runRaceGroupLocal(t, grantListener(t, false))
	r.assertCancelledWithoutPayload(t, "race_group: winner grant unavailable (race_group: grant exchange:")
	if !strings.Contains(r.stderr.String(), "); cancelled without running") {
		t.Fatalf("fail-closed notice incomplete: %q", r.stderr.String())
	}
}

// TestRaceGroupLocalGrantTimeoutFailsClosed: a grant server that accepts the
// request and never replies ends at the grant bound as a fail-closed cancel
// (decision (8089)), not as a caller stop: exit 1, lock_outcome cancelled,
// no payload.
func TestRaceGroupLocalGrantTimeoutFailsClosed(t *testing.T) {
	address := grantListener(t, true)
	// Intentional timeout path: the shortened bound stands in for
	// wsracegroup.GrantTimeout (within the 2s short-timeout cap).
	t.Cleanup(wsracegroup.SetGrantTimeoutForTest(100 * time.Millisecond))
	r := runRaceGroupLocal(t, address)
	r.assertCancelledWithoutPayload(t, "race_group: winner grant unavailable (race_group: grant exchange:")
	if !strings.Contains(r.stderr.String(), "); cancelled without running") {
		t.Fatalf("fail-closed notice incomplete: %q", r.stderr.String())
	}
}

func TestRaceGroupLockFlagValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"address-only", []string{"--race-address", "127.0.0.1:1", "--", "x"}, "race_group gate requires both --race-address and --race-token"},
		{"token-only", []string{"--race-token", raceGroupTestToken, "--", "x"}, "race_group gate requires both --race-address and --race-token"},
		{"empty-token", []string{"--race-address", "127.0.0.1:1", "--race-token", "", "--", "x"}, "race_group gate requires both --race-address and --race-token"},
		{"hold", []string{"--profile", "build", "--hold", "--race-address", "127.0.0.1:1", "--race-token", raceGroupTestToken, "--", "x"}, "--hold rejects --race-"},
		{"probe", []string{"probe", "--profile", "build", "--race-address", "127.0.0.1:1", "--race-token", raceGroupTestToken, "--", "x"}, "lock probe rejects --race-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stderr bytes.Buffer
			rt := lockRuntime{Dir: wstestutil.CanonicalTempDir(t), Env: lockTestEnv(t, nil), Stderr: &stderr}
			if code := runLockCommand(context.Background(), tc.args, rt); code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit=%d stderr=%q want %q", code, stderr.String(), tc.want)
			}
		})
	}
	t.Run("hidden-from-help", func(t *testing.T) {
		var stderr bytes.Buffer
		if code := lockMain([]string{"--help"}, strings.NewReader(""), &bytes.Buffer{}, &stderr); code != 2 || strings.Contains(stderr.String(), "race-") {
			t.Fatalf("exit=%d help lists race flags: %s", code, &stderr)
		}
	})
}

// raceGroupRemoteTrace records the sync push and control frames of one remote
// attempt; both hooks run on controller goroutines.
type raceGroupRemoteTrace struct {
	mu     sync.Mutex
	events []string
}

func (r *raceGroupRemoteTrace) add(event string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, event)
}

func (r *raceGroupRemoteTrace) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.events...)
}

func (r *raceGroupRemoteTrace) index(event string) int {
	for i, e := range r.snapshot() {
		if e == event {
			return i
		}
	}
	return -1
}

func startRaceGroupRemote(t *testing.T, address string, trace *raceGroupRemoteTrace) (*controllerFixture, *controllerAttempt) {
	t.Helper()
	f := newControllerFixture(t)
	controllerPut(t, filepath.Join(f.work, "tree", "source"), "source contents")
	opts := f.opts
	opts.Remote.Sync = []string{"tree"}
	opts.Remote.Fetch = []string{"tree"}
	opts.Cwd = "tree"
	opts.Payload = []string{f.self, "remote-fixture", "normal", "0"}
	opts.RaceAddress, opts.RaceToken = address, raceGroupTestToken
	a := f.start(t, opts, lockRemoteControllerDeps{
		LookRsync: func() string { return "" },
		PushSyncDrivers: func(ctx context.Context, drivers []wslockremote.SyncDriver, plan wslockremote.SyncPlan) error {
			trace.add("push")
			return wslockremote.PushSyncDrivers(ctx, drivers, plan)
		},
		SendControl: func(c *wslockremote.Conn, m wslockremote.Control) error {
			trace.add(m.Type)
			return c.SendControl(m)
		},
	})
	return f, a
}

func TestRaceGroupRemoteLostSkipsSyncRunAndFetch(t *testing.T) {
	srv := startRaceGroupServer(t, wsracegroup.Decision{Winner: "exec-winner"})
	trace := &raceGroupRemoteTrace{}
	f, a := startRaceGroupRemote(t, srv.Address(), trace)
	a.wait(t, 1)
	stderr := a.stderr.String()
	outcome, fetch, ok := wslock.ParseResult([]byte(stderr), a.opts.Domain, 1)
	if !ok || outcome != wslock.OutcomeCancelled || fetch == nil || fetch.State != wslock.FetchSkipped {
		t.Fatalf("outcome=%q fetch=%+v ok=%v stderr=%s", outcome, fetch, ok, stderr)
	}
	if !strings.Contains(stderr, "ws-mcp lock: notice: "+wsracegroup.LostNotice("exec-winner")) {
		t.Fatalf("missing race_lost notice: %s", stderr)
	}
	// The controller joined its writer and transfer goroutines before
	// returning, so the trace is final.
	if trace.index("push") >= 0 || trace.index(wslockremote.ControlRun) >= 0 || trace.index(wslockremote.ControlCancel) < 0 {
		t.Fatalf("trace=%v: want no push, no run, one cancel", trace.snapshot())
	}
	if n := srv.requests(); n != 1 {
		t.Fatalf("grant requests=%d want 1", n)
	}
	if _, err := os.Stat(filepath.Join(f.work, "tree", "result")); !os.IsNotExist(err) {
		t.Fatalf("payload artifact fetched: %v", err)
	}
	remoteEmpty(t, f.root, a.opts.Lane, a.opts.Domain)
}

// TestRaceGroupRemoteFailClosedSkipsSyncRunAndFetch: a remote sibling whose
// grant endpoint never answers fails closed at its gate (decision (8089)):
// no sync push, no run, no fetch, a cancel to the worker, exit 1 cancelled.
func TestRaceGroupRemoteFailClosedSkipsSyncRunAndFetch(t *testing.T) {
	trace := &raceGroupRemoteTrace{}
	f, a := startRaceGroupRemote(t, grantListener(t, false), trace)
	a.wait(t, 1)
	stderr := a.stderr.String()
	outcome, fetch, ok := wslock.ParseResult([]byte(stderr), a.opts.Domain, 1)
	if !ok || outcome != wslock.OutcomeCancelled || fetch == nil || fetch.State != wslock.FetchSkipped {
		t.Fatalf("outcome=%q fetch=%+v ok=%v stderr=%s", outcome, fetch, ok, stderr)
	}
	if !strings.Contains(stderr, "ws-mcp lock: notice: race_group: winner grant unavailable (race_group: grant exchange:") ||
		!strings.Contains(stderr, "); cancelled without running") {
		t.Fatalf("missing fail-closed notice: %s", stderr)
	}
	// The controller joined its writer and transfer goroutines before
	// returning, so the trace is final.
	if trace.index("push") >= 0 || trace.index(wslockremote.ControlRun) >= 0 || trace.index(wslockremote.ControlCancel) < 0 {
		t.Fatalf("trace=%v: want no push, no run, one cancel", trace.snapshot())
	}
	if _, err := os.Stat(filepath.Join(f.work, "tree", "result")); !os.IsNotExist(err) {
		t.Fatalf("payload artifact fetched: %v", err)
	}
	remoteEmpty(t, f.root, a.opts.Lane, a.opts.Domain)
}

func TestRaceGroupRemoteWinSyncsThenRuns(t *testing.T) {
	srv := startRaceGroupServer(t, wsracegroup.Decision{Win: true, Winner: "exec-self"})
	trace := &raceGroupRemoteTrace{}
	srv.setTrace(trace)
	f, a := startRaceGroupRemote(t, srv.Address(), trace)
	a.wait(t, 0)
	stderr := a.stderr.String()
	outcome, _, ok := wslock.ParseResult([]byte(stderr), a.opts.Domain, 0)
	if !ok || outcome != wslock.OutcomePass || strings.Contains(stderr, "race_") {
		t.Fatalf("outcome=%q ok=%v stderr=%s", outcome, ok, stderr)
	}
	// The grant is resolved before its reply reaches the gate, so a
	// "grant" entry before "push" proves the gate ran ahead of any sync.
	grant, push, run := trace.index("grant"), trace.index("push"), trace.index(wslockremote.ControlRun)
	if grant < 0 || push < 0 || run < 0 || grant > push || push > run || trace.index(wslockremote.ControlCancel) >= 0 {
		t.Fatalf("trace=%v: want grant before push before run and no cancel", trace.snapshot())
	}
	if n := srv.requests(); n != 1 {
		t.Fatalf("grant requests=%d want 1", n)
	}
	if raw, err := os.ReadFile(filepath.Join(f.work, "tree", "result")); err != nil || string(raw) != "artifact" {
		t.Fatalf("fetched artifact=%q err=%v", raw, err)
	}
	remoteEmpty(t, f.root, a.opts.Lane, a.opts.Domain)
}
