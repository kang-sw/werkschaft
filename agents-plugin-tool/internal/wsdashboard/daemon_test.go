package wsdashboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Cold page renders and archive/asset routes can exceed 500ms on loaded CI runners, while dead-daemon probes fail fast on ECONNREFUSED.
func testClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Second, Transport: localhostTestHTTPTransport()}
}

var (
	testDaemonsMu    sync.Mutex
	testDaemonsByDir = map[string][]*Daemon{}
)

func registerTestDaemon(t *testing.T, dir string, d *Daemon) {
	t.Helper()
	if d == nil {
		return
	}
	testDaemonsMu.Lock()
	testDaemonsByDir[dir] = append(testDaemonsByDir[dir], d)
	testDaemonsMu.Unlock()
	t.Cleanup(func() {
		d.Close()
		waitDone(t, d)
		testDaemonsMu.Lock()
		defer testDaemonsMu.Unlock()
		list := testDaemonsByDir[dir]
		for i, item := range list {
			if item == d {
				list = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(list) == 0 {
			delete(testDaemonsByDir, dir)
		} else {
			testDaemonsByDir[dir] = list
		}
	})
}

func closeRegisteredTestDaemons(dir string) {
	testDaemonsMu.Lock()
	list := append([]*Daemon(nil), testDaemonsByDir[dir]...)
	testDaemonsMu.Unlock()
	for _, d := range list {
		d.Close()
	}
}

func startTestDaemon(t *testing.T, dir, version string) *Daemon {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with a real listener")
	}
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Port: 0, Version: version, LockWait: 200 * time.Millisecond, Harnesses: testHarnessTraits()})
	if err != nil {
		t.Fatalf("StartDaemon(%s): %v", version, err)
	}
	registerTestDaemon(t, dir, d)
	return d
}

func waitDone(t *testing.T, d *Daemon) {
	t.Helper()
	wstestutil.WaitSignal(t, "daemon stopped and released its lock", d.Done())
}

func TestSecondDaemonIsRefusedByTheLock(t *testing.T) {
	dir := t.TempDir()
	first := startTestDaemon(t, dir, "1.0.0")
	if _, err := StartDaemon(DaemonOptions{Dir: dir, Version: "1.0.0", LockWait: 100 * time.Millisecond}); !errors.Is(err, ErrLocked) {
		t.Fatalf("second StartDaemon err = %v, want ErrLocked", err)
	}
	// The refused start left the first daemon's endpoint file alone.
	if ep, err := ReadEndpoint(dir); err != nil || ep.Token != first.Endpoint().Token {
		t.Fatalf("endpoint after refused start = %+v, %v", ep, err)
	}
	first.Close()
	waitDone(t, first)
	second := startTestDaemon(t, dir, "1.0.0")
	if second.Endpoint().Token == first.Endpoint().Token {
		t.Fatal("second daemon reused the first daemon's token")
	}
}

func TestEndpointFileRoundTripIgnoresUnknownFields(t *testing.T) {
	t.Run("daemon round trip", func(t *testing.T) {
		dir := t.TempDir()
		d := startTestDaemon(t, dir, "1.2.3")
		got, err := ReadEndpoint(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got != d.Endpoint() || got.Port == 0 || got.PID != os.Getpid() || got.Version != "1.2.3" || len(got.Token) != 64 {
			t.Fatalf("endpoint = %+v, daemon wrote %+v", got, d.Endpoint())
		}
	})

	other := t.TempDir()
	body := `{"schema_version": 9, "port": 4242, "future_field": {"nested": true}, "token": "abc"}`
	if err := os.WriteFile(filepath.Join(other, endpointFileName), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadEndpoint(other)
	if err != nil {
		t.Fatalf("ReadEndpoint with unknown fields: %v", err)
	}
	if want := (Endpoint{SchemaVersion: 9, Port: 4242, Token: "abc"}); got != want {
		t.Fatalf("endpoint = %+v, want %+v (absent fields empty)", got, want)
	}
}

func TestHealthAnswersFromTheRecordedDaemonOnly(t *testing.T) {
	dir := t.TempDir()
	d := startTestDaemon(t, dir, "2.0.0")
	info, err := Health(context.Background(), testClient(), d.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	if info.Version != "2.0.0" || info.PID != os.Getpid() || info.Port != d.Endpoint().Port || info.Service != healthService {
		t.Fatalf("health = %+v", info)
	}
	stale := d.Endpoint()
	stale.PID++
	if _, err := Health(context.Background(), testClient(), stale); err == nil {
		t.Fatal("Health accepted an answer whose pid does not match the endpoint file")
	}
}

func TestShutdownRequiresTheEndpointToken(t *testing.T) {
	dir := t.TempDir()
	d := startTestDaemon(t, dir, "1.0.0")
	ep := d.Endpoint()
	url := "http://127.0.0.1:" + strconv.Itoa(ep.Port) + "/shutdown"
	// The wrong token differs in its last hex digit whatever that digit is.
	last := "0"
	if strings.HasSuffix(ep.Token, "0") {
		last = "1"
	}
	for name, header := range map[string]string{
		"missing":   "",
		"wrong":     "Bearer " + ep.Token[:63] + last,
		"no scheme": ep.Token,
	} {
		req, _ := http.NewRequest(http.MethodPost, url, nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		resp, err := testClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s token: status %d, want 401", name, resp.StatusCode)
		}
	}
	select {
	case <-d.Done():
		t.Fatal("daemon stopped on an unauthenticated shutdown")
	default:
	}
	if err := RequestShutdown(context.Background(), testClient(), ep, ShutdownMetadata{CallerVersion: "0.0.0", Intent: ShutdownIntentManual}); err != nil {
		t.Fatal(err)
	}
	waitDone(t, d)
	if _, err := os.Stat(filepath.Join(dir, endpointFileName)); !os.IsNotExist(err) {
		t.Fatalf("endpoint file after shutdown: %v", err)
	}
	// The lock is free again.
	startTestDaemon(t, dir, "1.0.0")
}

func TestNonLoopbackHostIsRefused(t *testing.T) {
	d := startTestDaemon(t, t.TempDir(), "1.0.0")
	handler := d.Handler()
	for host, want := range map[string]int{
		"127.0.0.1:29417":        http.StatusOK,
		"localhost:29417":        http.StatusOK,
		"LOCALHOST":              http.StatusOK,
		"[::1]:29417":            http.StatusOK,
		"evil.example:29417":     http.StatusForbidden,
		"127.0.0.1.nip.io":       http.StatusForbidden,
		"192.168.0.10:29417":     http.StatusForbidden,
		"localhost.evil.example": http.StatusForbidden,
		"":                       http.StatusForbidden,
	} {
		for _, path := range []string{"/health", "/shutdown", FullStopPath} {
			method := http.MethodGet
			if path != "/health" {
				method = http.MethodPost
			}
			req := httptest.NewRequest(method, path, nil)
			req.RemoteAddr = "127.0.0.1:50000"
			req.Host = host
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			wantPath := want
			if path != "/health" && want == http.StatusOK {
				wantPath = http.StatusUnauthorized // passed the guard, no token
			}
			if rec.Code != wantPath {
				t.Errorf("%s %s Host %q: status %d, want %d", method, path, host, rec.Code, wantPath)
			}
			if rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Errorf("%s Host %q sent a CORS header", path, host)
			}
		}
	}
}

// Close releases the port before it returns, even when it runs before the
// serve goroutine has been scheduled, so a restart can rebind the port.
func TestCloseReleasesThePort(t *testing.T) {
	if testing.Short() {
		t.Skip("starts and closes twenty dashboard daemons")
	}

	// With one P, Close usually runs before the serve goroutine is
	// scheduled, the order a loaded CI runner hits; no test in this package
	// runs in parallel.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	for i := 0; i < 20; i++ {
		d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Version: "1.0.0", LockWait: 100 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		port := d.Endpoint().Port
		d.Close()
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			t.Fatalf("port %d still bound after Close: %v", port, err)
		}
		_ = l.Close()
	}
}

// BeforeUnlock (the mailbox export for a previous version) runs while the
// lock is still held, so no successor serves during it; the lock is free
// once Close returns.
func TestCloseRunsBeforeUnlockWhileTheLockIsHeld(t *testing.T) {
	dir := t.TempDir()
	var ran bool
	var lockedErr error
	d, err := StartDaemon(DaemonOptions{Dir: dir, Version: "1.0.0", LockWait: 100 * time.Millisecond, BeforeUnlock: func() {
		ran = true
		_, lockedErr = StartDaemon(DaemonOptions{Dir: dir, Version: "1.0.0", LockWait: 50 * time.Millisecond})
	}})
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	waitDone(t, d)
	if !ran {
		t.Fatal("BeforeUnlock did not run")
	}
	if !errors.Is(lockedErr, ErrLocked) {
		t.Fatalf("a start inside BeforeUnlock err = %v, want ErrLocked", lockedErr)
	}
	startTestDaemon(t, dir, "1.0.0")
}

func TestTakenPortFallsBackToAnOSAssignedPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	taken := busy.Addr().(*net.TCPAddr).Port
	dir := t.TempDir()
	d, err := StartDaemon(DaemonOptions{Dir: dir, Port: taken, Version: "1.0.0", LockWait: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if got := d.Endpoint().Port; got == taken || got == 0 {
		t.Fatalf("port = %d with %d taken", got, taken)
	}
	if ep, _ := ReadEndpoint(dir); ep.Port != d.Endpoint().Port {
		t.Fatalf("endpoint file port = %d, daemon port %d", ep.Port, d.Endpoint().Port)
	}

	// A free preferred port is used as given.
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	freePort := free.Addr().(*net.TCPAddr).Port
	free.Close()
	d.Close()
	waitDone(t, d)
	d2, err := StartDaemon(DaemonOptions{Dir: dir, Port: freePort, Version: "1.0.0", LockWait: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	if d2.Endpoint().Port != freePort {
		t.Fatalf("port = %d, want the free preferred port %d", d2.Endpoint().Port, freePort)
	}
}

// inProcessSpawner starts daemons in this process the way a detached
// `ws-mcp dashboard --port N [--lan]` would, recording each call's
// arguments. A LAN daemon binds loopback here, so a test opens no port to
// the network.
type inProcessSpawner struct {
	t        *testing.T
	dir      string
	versions []string // version per call; the last repeats
	lockWait time.Duration

	cleanupOnce sync.Once
	wg          sync.WaitGroup

	mu       sync.Mutex
	calls    [][]string
	daemons  []*Daemon
	errs     []error
	inFlight int
	closed   bool
}

func (s *inProcessSpawner) spawn(args []string) error {
	s.cleanupOnce.Do(func() {
		if s.t != nil {
			s.t.Cleanup(s.closeAll)
		}
	})
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("spawner closed")
	}
	n := len(s.calls)
	s.calls = append(s.calls, append([]string(nil), args...))
	port, lan, buildTime, intent, belowFloor, ok := parseSpawnArgs(args)
	if !ok {
		s.mu.Unlock()
		if s.t != nil {
			s.t.Errorf("spawn args = %v", args)
		}
		return errors.New("bad args")
	}
	s.inFlight++
	s.wg.Add(1)
	s.mu.Unlock()
	version := s.versions[min(n, len(s.versions)-1)]
	wait := s.lockWait
	if wait == 0 {
		wait = 2 * time.Second
	}
	go func() {
		defer s.wg.Done()
		d, err := StartDaemon(DaemonOptions{Dir: s.dir, Port: port, Version: version, StartIntent: intent, BelowFloor: belowFloor, LockWait: wait, LAN: lan, BuildTime: buildTime, bindHost: "127.0.0.1"})
		s.mu.Lock()
		s.inFlight--
		if err != nil {
			s.errs = append(s.errs, err)
		} else {
			s.daemons = append(s.daemons, d)
		}
		closing := s.closed
		s.mu.Unlock()
		if d != nil && closing {
			d.Close()
		}
	}()
	return nil
}

// parseSpawnArgs reads the `dashboard --port N [--lan] [--build-time MS]
// [--start-intent INTENT] [--below-floor]` argument list ensureDaemonArgs builds.
func parseSpawnArgs(args []string) (port int, lan bool, buildTime int64, intent StartIntent, belowFloor bool, ok bool) {
	if len(args) < 3 || args[0] != "dashboard" || args[1] != "--port" {
		return 0, false, 0, "", false, false
	}
	port, err := strconv.Atoi(args[2])
	if err != nil {
		return 0, false, 0, "", false, false
	}
	rest := args[3:]
	for len(rest) > 0 {
		switch rest[0] {
		case "--lan":
			lan, rest = true, rest[1:]
		case "--build-time":
			if len(rest) < 2 {
				return 0, false, 0, "", false, false
			}
			if buildTime, err = strconv.ParseInt(rest[1], 10, 64); err != nil {
				return 0, false, 0, "", false, false
			}
			rest = rest[2:]
		case "--start-intent":
			if len(rest) < 2 {
				return 0, false, 0, "", false, false
			}
			intent, err = ParseStartIntent(rest[1])
			if err != nil {
				return 0, false, 0, "", false, false
			}
			rest = rest[2:]
		case "--below-floor":
			belowFloor, rest = true, rest[1:]
		default:
			return 0, false, 0, "", false, false
		}
	}
	return port, lan, buildTime, intent, belowFloor, true
}

func (s *inProcessSpawner) closeAll() {
	s.mu.Lock()
	s.closed = true
	inFlight := s.inFlight
	daemons := append([]*Daemon(nil), s.daemons...)
	s.mu.Unlock()
	for _, d := range daemons {
		d.Close()
	}
	if inFlight > 0 {
		closeRegisteredTestDaemons(s.dir)
	}
	s.wg.Wait()
	s.mu.Lock()
	daemons = append([]*Daemon(nil), s.daemons...)
	s.mu.Unlock()
	for _, d := range daemons {
		d.Close()
	}
	for _, d := range daemons {
		if s.t != nil {
			waitDone(s.t, d)
		} else {
			<-d.Done()
		}
	}
}

func ensureOpts(dir, version string, spawn func([]string) error) EnsureOptions {
	return EnsureOptions{Dir: dir, Version: version, Port: 0, Spawn: spawn, HTTP: testClient(), StartWait: 3 * time.Second, PollInterval: 10 * time.Millisecond}
}

func positiveEnsureBudget() time.Duration {
	if ci := strings.TrimSpace(os.Getenv("CI")); ci != "" && !strings.EqualFold(ci, "false") && ci != "0" {
		return 90 * time.Second
	}
	return 30 * time.Second
}

func (s *inProcessSpawner) spawnErrs() []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]error(nil), s.errs...)
}

// positiveEnsureOpts configures generous lock/startup budgets and captures
// Ensure diagnostics so loaded CI runners do not hit 2s/3s false timeouts.
func positiveEnsureOpts(dir, version string, sp *inProcessSpawner) (EnsureOptions, *bytes.Buffer) {
	wait := positiveEnsureBudget()
	if sp.lockWait == 0 {
		sp.lockWait = wait
	}
	logBuf := &bytes.Buffer{}
	opts := ensureOpts(dir, version, sp.spawn)
	opts.StartWait = wait
	opts.Log = logBuf
	return opts, logBuf
}

func ensureFailureDetails(sp *inProcessSpawner, logBuf *bytes.Buffer) string {
	return fmt.Sprintf("spawn_errs=%v log=%q", sp.spawnErrs(), strings.TrimSpace(logBuf.String()))
}

func TestInProcessSpawnerCloseAllJoinsAndUnblocksPredecessor(t *testing.T) {
	t.Run("joins in-flight spawn and closes successor", func(t *testing.T) {
		dir := t.TempDir()
		sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}}
		if err := sp.spawn(ensureDaemonArgs(0, false, 0, StartIntentAbsence, false)); err != nil {
			t.Fatalf("spawn: %v", err)
		}
		sp.closeAll()
		sp.mu.Lock()
		closed := sp.closed
		inFlight := sp.inFlight
		daemons := append([]*Daemon(nil), sp.daemons...)
		errs := append([]error(nil), sp.errs...)
		sp.mu.Unlock()
		if !closed || inFlight != 0 || len(errs) != 0 || len(daemons) != 1 {
			t.Fatalf("after closeAll: closed=%v inFlight=%d daemons=%d errs=%v", closed, inFlight, len(daemons), errs)
		}
		for _, d := range daemons {
			select {
			case <-d.Done():
			default:
				t.Fatal("successor daemon Done() not closed after closeAll")
			}
		}
		if err := sp.spawn(ensureDaemonArgs(0, false, 0, StartIntentAbsence, false)); err == nil {
			t.Fatal("spawn after closeAll succeeded, want error")
		}
		lock := flock.New(filepath.Join(dir, lockFileName))
		ok, err := lock.TryLock()
		if err != nil || !ok {
			t.Fatalf("dashboard lock still held after closeAll: ok=%v err=%v", ok, err)
		}
		_ = lock.Unlock()
	})

	var capturedDir string
	t.Run("unblocks registered predecessor before t.Cleanup", func(t *testing.T) {
		dir := t.TempDir()
		capturedDir = dir
		old := startTestDaemon(t, dir, "0.48.0")
		sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}, lockWait: time.Until(wstestutil.WaitDeadline(t))}
		if err := sp.spawn(ensureDaemonArgs(0, false, 0, StartIntentReplace, false)); err != nil {
			t.Fatalf("spawn: %v", err)
		}
		sp.closeAll()
		select {
		case <-old.Done():
		default:
			t.Fatal("registered predecessor was not closed by closeAll")
		}
		sp.mu.Lock()
		inFlight := sp.inFlight
		daemons := append([]*Daemon(nil), sp.daemons...)
		errs := append([]error(nil), sp.errs...)
		sp.mu.Unlock()
		if inFlight != 0 || len(errs) != 0 {
			t.Fatalf("after closeAll: inFlight=%d daemons=%d errs=%v", inFlight, len(daemons), errs)
		}
		for _, d := range daemons {
			select {
			case <-d.Done():
			default:
				t.Fatal("successor daemon Done() not closed after closeAll")
			}
		}
		lock := flock.New(filepath.Join(dir, lockFileName))
		ok, err := lock.TryLock()
		if err != nil || !ok {
			t.Fatalf("dashboard lock still held after closeAll: ok=%v err=%v", ok, err)
		}
		_ = lock.Unlock()
	})
	testDaemonsMu.Lock()
	remaining := len(testDaemonsByDir[capturedDir])
	testDaemonsMu.Unlock()
	if remaining != 0 {
		t.Fatalf("registered daemons remaining after cleanup = %d, want 0", remaining)
	}
}

func TestEnsureStartsADaemonWithTheConfiguredPort(t *testing.T) {
	dir := t.TempDir()
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	port := free.Addr().(*net.TCPAddr).Port
	free.Close()
	sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"1.0.0"}}
	defer sp.closeAll()
	opts, logBuf := positiveEnsureOpts(dir, "1.0.0", sp)
	opts.Port = port
	outcome, err := Ensure(context.Background(), opts)
	if err != nil || outcome != OutcomeStarted {
		t.Fatalf("Ensure = %s, %v (%s)", outcome, err, ensureFailureDetails(sp, logBuf))
	}
	if len(sp.calls) != 1 || sp.calls[0][2] != strconv.Itoa(port) {
		t.Fatalf("spawn calls = %v, want one with --port %d", sp.calls, port)
	}
	if ep, _ := ReadEndpoint(dir); ep.Port != port {
		t.Fatalf("daemon port = %d, want %d", ep.Port, port)
	}
	// A second Ensure finds it running and starts nothing.
	if outcome, err := Ensure(context.Background(), opts); err != nil || outcome != OutcomeRunning || len(sp.calls) != 1 {
		t.Fatalf("second Ensure = %s, %v, %d spawns (%s)", outcome, err, len(sp.calls), ensureFailureDetails(sp, logBuf))
	}
}

func TestEnsureHandoffReplacesAnOlderDaemon(t *testing.T) {
	dir := t.TempDir()
	old := startTestDaemon(t, dir, "0.47.0")
	sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}}
	defer sp.closeAll()
	opts, logBuf := positiveEnsureOpts(dir, "0.48.0", sp)
	outcome, err := Ensure(context.Background(), opts)
	if err != nil || outcome != OutcomeReplaced {
		t.Fatalf("Ensure = %s, %v (%s)", outcome, err, ensureFailureDetails(sp, logBuf))
	}
	waitDone(t, old) // the older daemon exited and released the lock
	ep, err := ReadEndpoint(dir)
	if err != nil || ep.Version != "0.48.0" || ep.Token == old.Endpoint().Token {
		t.Fatalf("endpoint after handoff = %+v, %v", ep, err)
	}
	if info, err := Health(context.Background(), testClient(), ep); err != nil || info.Version != "0.48.0" {
		t.Fatalf("new daemon health = %+v, %v", info, err)
	}
}

func TestEnsureKeepsAReleaseDaemonForAnEqualCoreDevBuild(t *testing.T) {
	dir := t.TempDir()
	old := startTestDaemon(t, dir, "0.48.0")
	sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0-dev"}}
	defer sp.closeAll()
	outcome, err := Ensure(context.Background(), ensureOpts(dir, "0.48.0-dev", sp.spawn))
	if err != nil || outcome != OutcomeRunning || len(sp.calls) != 0 {
		t.Fatalf("Ensure = %s, %v, %d spawns", outcome, err, len(sp.calls))
	}
	if _, err := Health(context.Background(), testClient(), old.Endpoint()); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureFromAnOlderWsMcpLeavesANewerDaemonRunning(t *testing.T) {
	for _, tc := range []struct{ daemon, client string }{
		{"0.49.0", "0.48.0"},
		{"0.48.0", "0.48.0"},
		{"0.48.0", "0.48.0-dev"},
		{"0.54.0", "0.54.0-canary.1"},
		{"0.54.0-alpha.10", "0.54.0-alpha.2"},
		{"0.48.0-dev", "0.48.0-dev"},
	} {
		dir := t.TempDir()
		d := startTestDaemon(t, dir, tc.daemon)
		spawned := 0
		outcome, err := Ensure(context.Background(), ensureOpts(dir, tc.client, func([]string) error { spawned++; return nil }))
		if err != nil || outcome != OutcomeRunning || spawned != 0 {
			t.Fatalf("daemon %s, ws-mcp %s: Ensure = %s, %v, %d spawns", tc.daemon, tc.client, outcome, err, spawned)
		}
		select {
		case <-d.Done():
			t.Fatalf("daemon %s stopped for ws-mcp %s", tc.daemon, tc.client)
		default:
		}
	}
}

func TestEnsureUpgradesPrereleaseToReleaseAndHigherPrerelease(t *testing.T) {
	for _, tc := range []struct{ from, to string }{
		{"0.54.0-canary.1", "0.54.0"},
		{"0.54.0-alpha.2", "0.54.0-alpha.10"},
	} {
		t.Run(tc.from+"->"+tc.to, func(t *testing.T) {
			dir := t.TempDir()
			old := startTestDaemon(t, dir, tc.from)
			sp := &inProcessSpawner{t: t, dir: dir, versions: []string{tc.to}}
			defer sp.closeAll()
			opts, logBuf := positiveEnsureOpts(dir, tc.to, sp)
			outcome, err := Ensure(context.Background(), opts)
			if err != nil || outcome != OutcomeReplaced || len(sp.calls) != 1 {
				t.Fatalf("Ensure = %s, %v, %d spawns (%s)", outcome, err, len(sp.calls), ensureFailureDetails(sp, logBuf))
			}
			waitDone(t, old)
			if ep, err := ReadEndpoint(dir); err != nil || ep.Version != tc.to {
				t.Fatalf("endpoint = %+v, %v; want %s", ep, err, tc.to)
			}
		})
	}
}

// TestEnsureHandoffAppliesAChangedLANMode: a daemon as new as the ws-mcp
// but in the other LAN mode is replaced through the normal handoff, so a
// changed LAN value applies at the next ws-mcp start; the replacement
// reports the asked-for mode in /health and is then left alone.
func TestEnsureHandoffAppliesAChangedLANMode(t *testing.T) {
	for _, lan := range []bool{true, false} {
		dir := t.TempDir()
		old, err := StartDaemon(DaemonOptions{Dir: dir, Version: "0.48.0", LockWait: 200 * time.Millisecond, LAN: !lan, bindHost: "127.0.0.1"})
		if err != nil {
			t.Fatal(err)
		}
		registerTestDaemon(t, dir, old)
		sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}}
		opts, logBuf := positiveEnsureOpts(dir, "0.48.0", sp)
		opts.LAN = lan
		outcome, err := Ensure(context.Background(), opts)
		if err != nil || outcome != OutcomeReplaced {
			t.Fatalf("lan %v: Ensure = %s, %v (%s)", lan, outcome, err, ensureFailureDetails(sp, logBuf))
		}
		waitDone(t, old)
		if want := ensureDaemonArgs(0, lan, 0, StartIntentReplace, false); len(sp.calls) != 1 || strings.Join(sp.calls[0], " ") != strings.Join(want, " ") {
			t.Fatalf("lan %v: spawn calls = %v, want one %v", lan, sp.calls, want)
		}
		ep, _ := ReadEndpoint(dir)
		if info, err := Health(context.Background(), testClient(), ep); err != nil || info.LAN != lan {
			t.Fatalf("lan %v: new daemon health = %+v, %v", lan, info, err)
		}
		if outcome, err := Ensure(context.Background(), opts); err != nil || outcome != OutcomeRunning || len(sp.calls) != 1 {
			t.Fatalf("lan %v: second Ensure = %s, %v, %d spawns (%s)", lan, outcome, err, len(sp.calls), ensureFailureDetails(sp, logBuf))
		}
		sp.closeAll()
	}
}

// TestEnsureFromAnOlderWsMcpLeavesANewerDaemonInTheOtherLANMode: the mode
// never makes an older ws-mcp replace a newer daemon.
func TestEnsureFromAnOlderWsMcpLeavesANewerDaemonInTheOtherLANMode(t *testing.T) {
	dir := t.TempDir()
	d := startTestDaemon(t, dir, "0.49.0")
	spawned := 0
	opts := ensureOpts(dir, "0.48.0", func([]string) error { spawned++; return nil })
	opts.LAN = true
	if outcome, err := Ensure(context.Background(), opts); err != nil || outcome != OutcomeRunning || spawned != 0 {
		t.Fatalf("Ensure = %s, %v, %d spawns", outcome, err, spawned)
	}
	select {
	case <-d.Done():
		t.Fatal("the newer daemon stopped")
	default:
	}
}

// startBuiltDaemon starts a daemon reporting buildTime and, when given,
// a content hash.
func startBuiltDaemon(t *testing.T, dir, version string, buildTime int64, contentHash ...string) *Daemon {
	t.Helper()
	if testing.Short() {
		t.Skip("starts a disk-backed dashboard daemon with a real listener")
	}
	hash := ""
	if len(contentHash) > 0 {
		hash = contentHash[0]
	}
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Port: 0, Version: version, BuildTime: buildTime, ContentHash: hash, LockWait: 200 * time.Millisecond})
	if err != nil {
		t.Fatalf("StartDaemon(%s): %v", version, err)
	}
	registerTestDaemon(t, dir, d)
	return d
}

// Equal-version builds replace only when both build times are positive and the
// candidate is strictly newer; equal, older, or unknown build times stay.
func TestEnsureEqualVersionBuildTimePolicy(t *testing.T) {
	t.Run("strictly newer positive build replaces once without ping-pong", func(t *testing.T) {
		dir := t.TempDir()
		old := startBuiltDaemon(t, dir, "0.48.0", 1000)
		sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}}
		defer sp.closeAll()
		opts, logBuf := positiveEnsureOpts(dir, "0.48.0", sp)
		opts.BuildTime = 2000
		outcome, err := Ensure(context.Background(), opts)
		if err != nil || outcome != OutcomeReplaced || len(sp.calls) != 1 {
			t.Fatalf("Ensure = %s, %v, %d spawns; want replaced (%s)", outcome, err, len(sp.calls), ensureFailureDetails(sp, logBuf))
		}
		waitDone(t, old)
		// Neither the same build time nor the older build replaces the successor.
		for _, bt := range []int64{2000, 1000, 0} {
			opts.BuildTime = bt
			if outcome, err := Ensure(context.Background(), opts); err != nil || outcome != OutcomeRunning || len(sp.calls) != 1 {
				t.Fatalf("follow-up build_time=%d: Ensure = %s, %v, %d spawns (%s)", bt, outcome, err, len(sp.calls), ensureFailureDetails(sp, logBuf))
			}
		}
	})
	for _, tc := range []struct {
		name   string
		daemon int64 // 0 = a daemon that omits the field
		client int64
	}{
		{"daemon without the field is kept", 0, 2000},
		{"newer daemon build is left", 3000, 2000},
		{"equal build time is left", 2000, 2000},
		{"unknown client build time is left", 1000, 0},
		{"unknown on both sides is left", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			old := startBuiltDaemon(t, dir, "0.48.0", tc.daemon)
			sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}}
			defer sp.closeAll()
			opts := ensureOpts(dir, "0.48.0", sp.spawn)
			opts.BuildTime = tc.client
			outcome, err := Ensure(context.Background(), opts)
			if err != nil {
				t.Fatal(err)
			}
			if outcome != OutcomeRunning || len(sp.calls) != 0 {
				t.Fatalf("Ensure = %s, %d spawns; want the daemon left running", outcome, len(sp.calls))
			}
			select {
			case <-old.Done():
				t.Fatal("the daemon stopped")
			default:
			}
		})
	}
}

// TestEnsureHashMismatchAloneNeverSwaps: at an equal version and equal or
// unknown build time, differing content hashes never authorize a swap (no
// ping-pong between two equal-version binaries).
func TestEnsureHashMismatchAloneNeverSwaps(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a real daemon for every version and content combination")
	}

	const same = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const other = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	for _, tc := range []struct {
		name       string
		daemonHash string
		clientHash string
		daemonBT   int64
		clientBT   int64
	}{
		{"same content, equal build: kept", same, same, 2000, 2000},
		{"same content, strictly newer build: kept", same, same, 1000, 2000},
		{"other content, equal build: kept", other, same, 2000, 2000},
		{"other content, older candidate: kept", other, same, 3000, 2000},
		{"other content, unknown daemon build: kept", other, same, 0, 2000},
		{"daemon reports no hash, equal build: kept", "", same, 2000, 2000},
		{"client knows no hash, equal build: kept", same, "", 2000, 2000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			old := startBuiltDaemon(t, dir, "0.48.0", tc.daemonBT, tc.daemonHash)
			sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}}
			defer sp.closeAll()
			opts := ensureOpts(dir, "0.48.0", sp.spawn)
			opts.BuildTime = tc.clientBT
			opts.ContentHash = tc.clientHash
			outcome, err := Ensure(context.Background(), opts)
			if err != nil {
				t.Fatal(err)
			}
			if outcome != OutcomeRunning || len(sp.calls) != 0 {
				t.Fatalf("Ensure = %s, %d spawns; want the daemon left running", outcome, len(sp.calls))
			}
			select {
			case <-old.Done():
				t.Fatal("the daemon stopped")
			default:
			}
			if info, err := Health(context.Background(), testClient(), old.Endpoint()); err != nil || info.ContentHash != tc.daemonHash {
				t.Fatalf("health = %+v, %v; want content_hash reported", info, err)
			}
		})
	}
	// The hash never overrides a LAN mode change or a version order.
	if keepRunning(HealthInfo{Version: "0.48.0", BuildTime: 2000, ContentHash: same}, EnsureOptions{Version: "0.48.0", BuildTime: 2000, ContentHash: same, LAN: true}) {
		t.Fatal("the same content in the other LAN mode must still be replaced")
	}
	if keepRunning(HealthInfo{Version: "0.47.0", BuildTime: 9000, ContentHash: same}, EnsureOptions{Version: "0.48.0", BuildTime: 1000, ContentHash: same}) {
		t.Fatal("an older version must still be replaced whatever the hash")
	}
}

func TestKeepRunningSemVerAndBuildTimePolicy(t *testing.T) {
	for _, tc := range []struct {
		name               string
		running, candidate string
		runBT, candBT      int64
		lan, replace, want bool
	}{
		{"release to dev keeps release", "0.48.0", "0.48.0-dev", 1000, 9000, false, false, true},
		{"release to canary keeps release", "0.54.0", "0.54.0-canary.1", 1000, 9000, false, false, true},
		{"release to canary explicit replace refuses downgrade", "0.54.0", "0.54.0-canary.1", 1000, 9000, false, true, true},
		{"canary to release upgrades", "0.54.0-canary.1", "0.54.0", 9000, 1000, false, false, false},
		{"dev to release upgrades", "0.48.0-dev", "0.48.0", 9000, 1000, false, false, false},
		{"prerelease numeric order upgrades", "0.54.0-alpha.2", "0.54.0-alpha.10", 9000, 1000, false, false, false},
		{"prerelease numeric order never downgrades", "0.54.0-alpha.10", "0.54.0-alpha.2", 1000, 9000, false, true, true},
		{"older core upgrades", "0.47.9-dev", "0.48.0", 9000, 1000, false, false, false},
		{"newer core stays even with LAN/replace/newer build", "0.48.1", "0.48.0", 1000, 9000, true, true, true},
		{"newer minor stays even with LAN/replace/newer build", "0.55.0", "0.54.9", 1000, 9000, true, true, true},
		{"equal version strictly newer build replaces", "0.54.0", "0.54.0", 1000, 2000, false, false, false},
		{"equal version equal build stays", "0.54.0", "0.54.0", 2000, 2000, false, false, true},
		{"equal version older build stays", "0.54.0", "0.54.0", 3000, 2000, false, false, true},
		{"equal version unknown daemon build stays", "0.54.0", "0.54.0", 0, 2000, false, false, true},
		{"equal version unknown candidate build stays", "0.54.0", "0.54.0", 1000, 0, false, false, true},
		{"equal version LAN change replaces", "0.54.0", "0.54.0", 2000, 2000, true, false, false},
		{"equal version explicit replace swaps older build", "0.54.0", "0.54.0", 9000, 1000, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, hash := range []string{"", "same", "different"} {
				want := tc.want
				// Identical binary bytes stay on ordinary connect regardless of mtime.
				if hash == "same" && tc.running == tc.candidate && !tc.lan && !tc.replace {
					want = true
				}
				info := HealthInfo{Version: tc.running, BuildTime: tc.runBT, ContentHash: hash}
				opts := EnsureOptions{Version: tc.candidate, BuildTime: tc.candBT, ContentHash: "same", LAN: tc.lan, Replace: tc.replace}
				if got := keepRunning(info, opts); got != want {
					t.Fatalf("keepRunning(%+v, %+v) = %v, want %v", info, opts, got, want)
				}
			}
		})
	}
}

func TestEnsureExplicitReplacementIsOneShot(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated real daemon replacement and shutdown")
	}

	for _, hash := range []string{"same", "different", ""} {
		t.Run(hash, func(t *testing.T) {
			dir := t.TempDir()
			old := startBuiltDaemon(t, dir, "0.48.0-dev", 2000, hash)
			sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}}
			defer sp.closeAll()
			opts, logBuf := positiveEnsureOpts(dir, "0.48.0", sp)
			opts.Replace, opts.ContentHash, opts.BuildTime = true, "same", 1000
			outcome, err := Ensure(context.Background(), opts)
			if err != nil || outcome != OutcomeReplaced || len(sp.calls) != 1 {
				t.Fatalf("explicit Ensure = %s, %v, %d spawns (%s)", outcome, err, len(sp.calls), ensureFailureDetails(sp, logBuf))
			}
			waitDone(t, old)
			opts.Replace = false
			if outcome, err := Ensure(context.Background(), opts); err != nil || outcome != OutcomeRunning || len(sp.calls) != 1 {
				t.Fatalf("ordinary successor Ensure = %s, %v, %d spawns (%s)", outcome, err, len(sp.calls), ensureFailureDetails(sp, logBuf))
			}
		})
	}
	t.Run("absent", func(t *testing.T) {
		dir := t.TempDir()
		sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}}
		defer sp.closeAll()
		opts, logBuf := positiveEnsureOpts(dir, "0.48.0", sp)
		opts.Replace = true
		if outcome, err := Ensure(context.Background(), opts); err != nil || outcome != OutcomeStarted || len(sp.calls) != 1 {
			t.Fatalf("absent explicit Ensure = %s, %v, %d spawns (%s)", outcome, err, len(sp.calls), ensureFailureDetails(sp, logBuf))
		}
	})
	t.Run("newer core", func(t *testing.T) {
		dir := t.TempDir()
		startTestDaemon(t, dir, "0.48.1")
		opts := ensureOpts(dir, "0.48.0", func([]string) error { t.Fatal("downgrade spawned"); return nil })
		opts.Replace = true
		if outcome, err := Ensure(context.Background(), opts); err != nil || outcome != OutcomeRunning {
			t.Fatalf("newer explicit Ensure = %s, %v", outcome, err)
		}
	})
}

// Build time never outranks numeric version: an older build of a newer core
// still replaces an older core, and a newer build cannot downgrade it.
func TestBuildTimeNeverOutranksVersion(t *testing.T) {
	dir := t.TempDir()
	d := startBuiltDaemon(t, dir, "0.49.0", 1000)
	spawned := 0
	opts := ensureOpts(dir, "0.48.0", func([]string) error { spawned++; return nil })
	opts.BuildTime = 9000
	if outcome, err := Ensure(context.Background(), opts); err != nil || outcome != OutcomeRunning || spawned != 0 {
		t.Fatalf("Ensure = %s, %v, %d spawns", outcome, err, spawned)
	}
	select {
	case <-d.Done():
		t.Fatal("the newer-version daemon stopped")
	default:
	}
	if keepRunning(HealthInfo{Version: "0.47.0", BuildTime: 9000}, EnsureOptions{Version: "0.48.0", BuildTime: 1000}) {
		t.Fatal("an older version with a newer build time must still be replaced")
	}
}

func TestExecutableBuildTimeReadsTheFileModificationTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ws-mcp")
	if err := os.WriteFile(path, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	when := time.UnixMilli(1700000000123)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	if got := ExecutableBuildTime(path); got != 1700000000123 {
		t.Fatalf("ExecutableBuildTime = %d", got)
	}
	if got := ExecutableBuildTime(filepath.Join(t.TempDir(), "absent")); got != 0 {
		t.Fatalf("ExecutableBuildTime of a missing file = %d, want 0 (unknown)", got)
	}
}

func TestDaemonArgsCarryTheLANFlag(t *testing.T) {
	if got := strings.Join(DaemonArgs(29417, false, 0), " "); got != "dashboard --port 29417" {
		t.Fatalf("DaemonArgs off = %q", got)
	}
	if got := strings.Join(DaemonArgs(29417, true, 0), " "); got != "dashboard --port 29417 --lan" {
		t.Fatalf("DaemonArgs on = %q", got)
	}
	if got := strings.Join(DaemonArgs(29417, true, 1700000000000), " "); got != "dashboard --port 29417 --lan --build-time 1700000000000" {
		t.Fatalf("DaemonArgs with a build time = %q", got)
	}
}

// TestLANModeBindsBeyondLoopback: localhost mode binds loopback only and LAN
// mode every interface.
func TestLANModeBindsBeyondLoopback(t *testing.T) {
	if got := bindHostFor(DaemonOptions{}); got != "127.0.0.1" {
		t.Fatalf("localhost mode binds %q", got)
	}
	if got := bindHostFor(DaemonOptions{LAN: true}); got != "" {
		t.Fatalf("LAN mode binds %q, want every interface", got)
	}
}

func TestEnsureReplacesAConcurrentlyStartedOlderDaemon(t *testing.T) {
	dir := t.TempDir()
	// The first start loses the race to an older ws-mcp's daemon.
	sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.47.0", "0.48.0"}}
	defer sp.closeAll()
	opts, logBuf := positiveEnsureOpts(dir, "0.48.0", sp)
	outcome, err := Ensure(context.Background(), opts)
	if err != nil || outcome != OutcomeReplaced || len(sp.calls) != 2 {
		t.Fatalf("Ensure = %s, %v, %d spawns (%s)", outcome, err, len(sp.calls), ensureFailureDetails(sp, logBuf))
	}
	if ep, _ := ReadEndpoint(dir); ep.Version != "0.48.0" {
		t.Fatalf("running daemon = %s, want 0.48.0", ep.Version)
	}
}

// TestHungDaemonIsLeftAlone: a holder that keeps the lock and accepts
// connections without answering /health is not treated as gone. Ensure starts
// a daemon, which cannot take the lock and exits; the holder keeps its lock
// and its connection, and Ensure reports the dashboard unavailable.
func TestHungDaemonIsLeftAlone(t *testing.T) {
	dir := t.TempDir()
	holder := flock.New(filepath.Join(dir, lockFileName))
	if ok, err := holder.TryLock(); !ok || err != nil {
		t.Fatalf("hold lock: %v, %v", ok, err)
	}
	defer holder.Unlock()
	hung, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer hung.Close()
	accepted := make(chan net.Conn, 4)
	go func() {
		for {
			c, err := hung.Accept()
			if err != nil {
				return
			}
			accepted <- c // read nothing, answer nothing
		}
	}()
	stale := Endpoint{SchemaVersion: 1, Port: hung.Addr().(*net.TCPAddr).Port, PID: os.Getpid(), Version: "0.1.0", Token: "hung-token"}
	if err := writeEndpoint(dir, stale); err != nil {
		t.Fatal(err)
	}

	sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}, lockWait: 200 * time.Millisecond}
	defer sp.closeAll()
	opts := ensureOpts(dir, "0.48.0", sp.spawn)
	opts.HTTP = &http.Client{Timeout: 200 * time.Millisecond, Transport: &http.Transport{Proxy: nil}}
	opts.StartWait = time.Second
	outcome, err := Ensure(context.Background(), opts)
	if err != nil || outcome != OutcomeUnavailable {
		t.Fatalf("Ensure = %s, %v, want unavailable", outcome, err)
	}
	if len(sp.calls) != 1 {
		t.Fatalf("spawn calls = %d, want 1", len(sp.calls))
	}
	sp.mu.Lock()
	errs := append([]error(nil), sp.errs...)
	daemons := len(sp.daemons)
	sp.mu.Unlock()
	if daemons != 0 || len(errs) != 1 || !errors.Is(errs[0], ErrLocked) {
		t.Fatalf("started daemon: %d running, errs %v; want one ErrLocked", daemons, errs)
	}
	if !holder.Locked() {
		t.Fatal("holder lost its lock")
	}
	if ep, _ := ReadEndpoint(dir); ep.Token != "hung-token" {
		t.Fatalf("endpoint file rewritten while the holder lives: %+v", ep)
	}
	select {
	case c := <-accepted:
		c.Close()
	default:
		t.Fatal("hung holder never saw the health connection")
	}
}

func TestEnsureStartsOneWhenTheRecordedDaemonIsGone(t *testing.T) {
	dir := t.TempDir()
	// A crashed daemon leaves its endpoint file; the kernel freed its lock.
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	stalePort := closed.Addr().(*net.TCPAddr).Port
	closed.Close()
	if err := writeEndpoint(dir, Endpoint{Port: stalePort, PID: 999999, Version: "0.48.0", Token: "stale"}); err != nil {
		t.Fatal(err)
	}
	sp := &inProcessSpawner{t: t, dir: dir, versions: []string{"0.48.0"}}
	defer sp.closeAll()
	opts, logBuf := positiveEnsureOpts(dir, "0.48.0", sp)
	outcome, err := Ensure(context.Background(), opts)
	if err != nil || outcome != OutcomeStarted {
		t.Fatalf("Ensure = %s, %v (%s)", outcome, err, ensureFailureDetails(sp, logBuf))
	}
	if ep, _ := ReadEndpoint(dir); ep.Token == "stale" || ep.PID != os.Getpid() {
		t.Fatalf("endpoint = %+v", ep)
	}
}

func TestEnsureReportsASpawnFailure(t *testing.T) {
	outcome, err := Ensure(context.Background(), ensureOpts(t.TempDir(), "1.0.0", func([]string) error { return errors.New("no exec") }))
	if err == nil || outcome != OutcomeUnavailable {
		t.Fatalf("Ensure = %s, %v", outcome, err)
	}
}

// startOrderAgents records the daemon state when agent recovery starts.
type startOrderAgents struct {
	dir         string
	reachable   bool
	started     bool
	sink        wsaudit.Sink
	sinkAtStart wsaudit.Sink
}

func (a *startOrderAgents) Handler() http.Handler { return http.NotFoundHandler() }
func (a *startOrderAgents) SetAuditSink(sink wsaudit.Sink) {
	a.sink = sink
}
func (a *startOrderAgents) Start(func(replyID, project string)) {
	_, err := ReadEndpoint(a.dir)
	a.started, a.reachable = true, err == nil
	a.sinkAtStart = a.sink
}
func (a *startOrderAgents) InboxChanged(string) {}
func (a *startOrderAgents) Close()              {}

// TestAgentHostStartsBeforeTheDaemonIsReachable: the agent host takes its
// change hook before the endpoint file advertises the daemon, so no agent
// request can arrive at a host that has not started.
func TestAgentHostStartsBeforeTheDaemonIsReachable(t *testing.T) {
	dir := t.TempDir()
	agents := &startOrderAgents{dir: dir}
	d, err := StartDaemon(DaemonOptions{Dir: dir, Port: 0, Version: "1.0.0", LockWait: 200 * time.Millisecond, Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if !agents.started || agents.reachable {
		t.Fatalf("agent host start: started %v, endpoint already written %v", agents.started, agents.reachable)
	}
	if d.AuditSink() == nil || agents.sinkAtStart != d.AuditSink() {
		t.Fatal("agent host started recovery without the daemon's audit sink")
	}
}

// startupReloadAgents is an agent host that keeps global configuration in
// memory; it records whether the endpoint was published at each reread.
type startupReloadAgents struct {
	startOrderAgents
	mu        sync.Mutex
	published []bool
}

func (a *startupReloadAgents) ReloadGlobalConfig() {
	_, err := ReadEndpoint(a.dir)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.published = append(a.published, err == nil)
}

func (a *startupReloadAgents) reloads() []bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]bool(nil), a.published...)
}

// TestDaemonStartupRereadsAgentGlobalConfig: the daemon rereads the agent
// host's global settings once the endpoint is published, and once more when
// Serve starts accepting, so a writer whose single notification attempt
// could not be served in between is still observed; nothing rereads after
// that without a notification.
func TestDaemonStartupRereadsAgentGlobalConfig(t *testing.T) {
	dir := t.TempDir()
	agents := &startupReloadAgents{startOrderAgents: startOrderAgents{dir: dir}}
	d, err := StartDaemon(DaemonOptions{Dir: dir, Port: 0, Version: "1.0.0", LockWait: 200 * time.Millisecond, Agents: agents})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if got := agents.reloads(); len(got) == 0 || !got[0] {
		t.Fatalf("startup reread before the endpoint was published: %v", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(agents.reloads()) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	if got := agents.reloads(); len(got) != 2 || !got[1] {
		t.Fatalf("startup rereads = %v, want two after the endpoint was published", got)
	}
}

// TestSupportHandlerMountedUnderItsPrefix: the support handler serves
// /support and everything under it, behind the access guard; without one
// the prefix falls through to the index.
func TestSupportHandlerMountedUnderItsPrefix(t *testing.T) {
	var got []string
	support := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	})
	d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Port: 0, Version: "1.0.0", LockWait: 200 * time.Millisecond, Support: support})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	serve := func(method, path, host string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Host = host
		req.RemoteAddr = "127.0.0.1:50000"
		rec := httptest.NewRecorder()
		localhostTestHandler(t, d).ServeHTTP(rec, req)
		return rec.Code
	}
	for _, path := range []string{"/support", "/support/choices", "/support/stores/a/send"} {
		if code := serve(http.MethodGet, path, "127.0.0.1"); code != http.StatusTeapot {
			t.Fatalf("%s answered %d, want the support handler", path, code)
		}
	}
	if code := serve(http.MethodGet, "/support/choices", "evil.example"); code != http.StatusForbidden {
		t.Fatalf("a foreign Host reached the support handler: %d", code)
	}
	if want := []string{"GET /support", "GET /support/choices", "GET /support/stores/a/send"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("support handler saw %v, want %v", got, want)
	}

	plain := startTestDaemon(t, t.TempDir(), "1.0.0")
	req := httptest.NewRequest(http.MethodGet, "/support/choices", nil)
	req.Host = "127.0.0.1"
	req.RemoteAddr = "127.0.0.1:50000"
	rec := httptest.NewRecorder()
	localhostTestHandler(t, plain).ServeHTTP(rec, req)
	if rec.Code == http.StatusTeapot {
		t.Fatal("a daemon without a support handler served /support")
	}
}
