package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wssplash"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The pause points besides the reported startup stages.
const (
	pauseEarly    = "early"    // the startup handler serves; the cutover ladder has not run
	pauseEndpoint = "endpoint" // the full handler serves; endpoint.json is not written
)

// startupTestListener taps a real listener. A tracked connection reports its
// first received bytes and its close; peer replaces every later peer address.
type startupTestListener struct {
	net.Listener
	peer      atomic.Pointer[net.TCPAddr]
	track     atomic.Bool
	received  chan struct{}
	connGone  chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
	fail      chan struct{}
	failOnce  sync.Once
	openConns atomic.Int32
}

type startupTestConn struct {
	net.Conn
	l         *startupTestListener
	tracked   bool
	readOnce  sync.Once
	closeOnce sync.Once
}

var errStartupTestAccept = errors.New("fixture accept failure")

func newStartupTestListener() *startupTestListener {
	return &startupTestListener{received: make(chan struct{}, 8), connGone: make(chan struct{}, 8),
		closed: make(chan struct{}), fail: make(chan struct{})}
}

func (l *startupTestListener) listen(host string, ports []int) (net.Listener, error) {
	inner, err := listen(host, ports)
	if err != nil {
		return nil, err
	}
	l.Listener = inner
	return l, nil
}

// failAccept makes Accept return a fatal error, as a broken listener would.
func (l *startupTestListener) failAccept() {
	l.failOnce.Do(func() {
		close(l.fail)
		_ = l.Listener.Close()
	})
}

func (l *startupTestListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		select {
		case <-l.fail:
			return nil, errStartupTestAccept
		default:
			return nil, err
		}
	}
	l.openConns.Add(1)
	return &startupTestConn{Conn: c, l: l, tracked: l.track.Load()}, nil
}

func (l *startupTestListener) Close() error {
	l.closeOnce.Do(func() { close(l.closed) })
	return l.Listener.Close()
}

func (l *startupTestListener) isClosed() bool {
	select {
	case <-l.closed:
		return true
	default:
		return false
	}
}

func (c *startupTestConn) RemoteAddr() net.Addr {
	if peer := c.l.peer.Load(); peer != nil {
		return peer
	}
	return c.Conn.RemoteAddr()
}

func (c *startupTestConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.tracked {
		c.readOnce.Do(func() { c.l.received <- struct{}{} })
	}
	return n, err
}

func (c *startupTestConn) Close() error {
	err := c.Conn.Close()
	c.closeOnce.Do(func() {
		c.l.openConns.Add(-1)
		if c.tracked {
			c.l.connGone <- struct{}{}
		}
	})
	return err
}

type startupResult struct {
	d   *Daemon
	err error
}

// startupRun is one StartDaemon on its own goroutine, stopped at the pause
// points it was launched with.
type startupRun struct {
	t        *testing.T
	dir      string
	listener *startupTestListener
	client   *http.Client

	points   map[string]bool
	at       chan string
	resume   chan struct{}
	free     chan struct{}
	freeOnce sync.Once
	result   chan startupResult
	res      startupResult
	resOnce  sync.Once
	port     atomic.Int32
}

func (r *startupRun) hit(point string) {
	if !r.points[point] {
		return
	}
	select {
	case r.at <- point:
	case <-r.free:
		return
	}
	select {
	case <-r.resume:
	case <-r.free:
	}
}

// launchStartup starts a daemon that stops at each of points, in order. The
// caller's own hooks run before the pause.
func launchStartup(t *testing.T, opts DaemonOptions, points ...string) *startupRun {
	t.Helper()
	r := &startupRun{t: t, listener: newStartupTestListener(), points: map[string]bool{},
		at: make(chan string), resume: make(chan struct{}), free: make(chan struct{}), result: make(chan startupResult, 1),
		client: &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	for _, point := range points {
		r.points[point] = true
	}
	if opts.Dir == "" {
		opts.Dir = filepath.Join(wstestutil.CanonicalTempDir(t), "dashboard")
	}
	if opts.Home == "" {
		opts.Home = wstestutil.CanonicalTempDir(t)
	}
	if opts.Version == "" {
		opts.Version = "0.56.0-dev"
	}
	opts.noGitBadge = true
	r.dir = opts.Dir
	if opts.listenFn == nil {
		opts.listenFn = r.listener.listen
	}
	progress := opts.OnStartupProgress
	opts.OnStartupProgress = func(stage string) {
		if progress != nil {
			progress(stage)
		}
		r.hit(stage)
	}
	opts.onEarlyHTTPServing = func(port int) {
		r.port.Store(int32(port))
		r.hit(pauseEarly)
	}
	publish := opts.writeEndpointFn
	if publish == nil {
		publish = writeEndpoint
	}
	opts.writeEndpointFn = func(dir string, ep Endpoint) error {
		r.hit(pauseEndpoint)
		return publish(dir, ep)
	}
	go func() {
		d, err := startDaemonWithPricing(opts, func(*planUsageStore) {})
		r.result <- startupResult{d, err}
	}()
	wstestutil.CloseBeforeTempDir(t, func() error {
		r.releaseAll()
		r.client.CloseIdleConnections()
		r.collect()
		if r.res.d != nil {
			r.res.d.Close()
			waitDone(t, r.res.d)
		}
		return nil
	})
	return r
}

func (r *startupRun) releaseAll() { r.freeOnce.Do(func() { close(r.free) }) }

func (r *startupRun) collect() {
	r.resOnce.Do(func() { r.res = <-r.result })
}

// waitAt waits until startup stops at point.
func (r *startupRun) waitAt(point string) {
	r.t.Helper()
	ctx, cancel := wstestutil.WaitContext(r.t)
	defer cancel()
	select {
	case got := <-r.at:
		if got != point {
			r.t.Fatalf("startup paused at %q, want %q", got, point)
		}
	case res := <-r.result:
		r.result <- res
		r.t.Fatalf("startup finished before pausing at %q: %v", point, res.err)
	case <-ctx.Done():
		r.t.Fatalf("startup never paused at %q", point)
	}
}

// step lets startup continue to its next pause point.
func (r *startupRun) step() {
	r.t.Helper()
	ctx, cancel := wstestutil.WaitContext(r.t)
	defer cancel()
	select {
	case r.resume <- struct{}{}:
	case <-ctx.Done():
		r.t.Fatal("startup was not paused")
	}
}

func (r *startupRun) finish() (*Daemon, error) {
	r.t.Helper()
	r.releaseAll()
	ctx, cancel := wstestutil.WaitContext(r.t)
	defer cancel()
	select {
	case res := <-r.result:
		r.resOnce.Do(func() { r.res = res })
	case <-ctx.Done():
		r.t.Fatal("StartDaemon never returned")
	}
	return r.res.d, r.res.err
}

func (r *startupRun) mustFinish() *Daemon {
	r.t.Helper()
	d, err := r.finish()
	if err != nil {
		r.t.Fatalf("StartDaemon: %v", err)
	}
	return d
}

type startupAnswer struct {
	code   int
	header http.Header
	body   string
	err    error
}

func (a startupAnswer) status(t *testing.T) StartupStatus {
	t.Helper()
	var st StartupStatus
	if err := json.Unmarshal([]byte(a.body), &st); err != nil {
		t.Fatalf("startup status body %q: %v", a.body, err)
	}
	return st
}

func (r *startupRun) do(ctx context.Context, method, path, host, token, body string) startupAnswer {
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:"+strconv.Itoa(int(r.port.Load()))+path, strings.NewReader(body))
	if err != nil {
		return startupAnswer{err: err}
	}
	if host != "" {
		req.Host = host
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return startupAnswer{err: err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return startupAnswer{resp.StatusCode, resp.Header, string(raw), err}
}

// request answers without the hold: a route that waits for startup fails it.
func (r *startupRun) request(method, path, host string) startupAnswer {
	r.t.Helper()
	ctx, cancel := wstestutil.WaitContext(r.t)
	defer cancel()
	got := r.do(ctx, method, path, host, "", "")
	if got.err != nil {
		r.t.Fatalf("%s %s: %v", method, path, got.err)
	}
	return got
}

func (r *startupRun) get(path string) startupAnswer {
	r.t.Helper()
	return r.request(http.MethodGet, path, "")
}

// hold posts an MCP initialize on a fresh connection and returns once the
// server has received it; the answer arrives on the channel.
func (r *startupRun) hold(ctx context.Context, token string) <-chan startupAnswer {
	r.t.Helper()
	r.client.CloseIdleConnections()
	r.listener.track.Store(true)
	answer := make(chan startupAnswer, 1)
	go func() { answer <- r.do(ctx, http.MethodPost, ProxyHTTPPath, "", token, initializeBody) }()
	wstestutil.WaitSignal(r.t, "server received the /mcp/session request", r.listener.received)
	r.listener.track.Store(false)
	return answer
}

func waitAnswer(t *testing.T, condition string, answer <-chan startupAnswer) startupAnswer {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case got := <-answer:
		return got
	case <-ctx.Done():
		t.Fatalf("waiting for %s", condition)
		return startupAnswer{}
	}
}

func assertUnanswered(t *testing.T, answer <-chan startupAnswer) {
	t.Helper()
	select {
	case got := <-answer:
		t.Fatalf("held /mcp/session was answered during startup: %d %q %v", got.code, got.body, got.err)
	default:
	}
}

func assertStartupFile(t *testing.T, dir, name string, want bool) {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, name))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if got := err == nil; got != want {
		t.Fatalf("%s present = %v, want %v", name, got, want)
	}
}

func assertStartupRolledBack(t *testing.T, dir string) {
	t.Helper()
	assertStartupFile(t, dir, startupFileName, false)
	assertStartupFile(t, dir, endpointFileName, false)
	assertDashboardLockFree(t, dir)
}

// startupAgents records the publication barrier and resolves MCP tokens as the
// runner does: a pending token waits up to rejoinWait for its session.
type startupAgents struct {
	stubAgentHost
	rejoinWait time.Duration
	timer      func(time.Duration) <-chan time.Time
	handler    http.Handler
	onClose    func()

	mu        sync.Mutex
	accepting <-chan struct{}
	live      map[string]chan struct{}
	resolving chan struct{}
	resolved  sync.Once
	stopping  chan struct{}
	stopOnce  sync.Once
	missed    atomic.Bool
}

func newStartupAgents() *startupAgents {
	return &startupAgents{live: map[string]chan struct{}{}, resolving: make(chan struct{}), stopping: make(chan struct{})}
}

func (a *startupAgents) Handler() http.Handler {
	if a.handler != nil {
		return a.handler
	}
	return http.NotFoundHandler()
}

func (a *startupAgents) StartForPublication(_ func(replyID, project string), accepting <-chan struct{}) {
	a.mu.Lock()
	a.accepting = accepting
	a.mu.Unlock()
}

func (a *startupAgents) BeginShutdown() { a.stopOnce.Do(func() { close(a.stopping) }) }

func (a *startupAgents) Close() {
	if a.onClose != nil {
		a.onClose()
	}
}

func (a *startupAgents) restore(token string) {
	a.mu.Lock()
	a.live[token] = make(chan struct{})
	a.mu.Unlock()
}

func (a *startupAgents) open(t *testing.T) bool {
	t.Helper()
	a.mu.Lock()
	accepting := a.accepting
	a.mu.Unlock()
	if accepting == nil {
		t.Fatal("the agent host never got the accepting barrier")
	}
	select {
	case <-accepting:
		return true
	default:
		return false
	}
}

func (a *startupAgents) reachedFullHandler() bool {
	select {
	case <-a.resolving:
		return true
	default:
		return false
	}
}

func (a *startupAgents) ResolveMCPToken(token string) (ProxyHello, <-chan struct{}, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	void, ok := a.live[token]
	return httpTestHello("claude"), void, ok
}

func (a *startupAgents) ResolveMCPTokenContext(ctx context.Context, token string) (ProxyHello, <-chan struct{}, string, string, bool) {
	a.resolved.Do(func() { close(a.resolving) })
	if hello, void, ok := a.ResolveMCPToken(token); ok {
		return hello, void, "", "", false
	}
	var expired <-chan time.Time
	if a.timer != nil {
		expired = a.timer(a.rejoinWait)
	}
	select {
	case <-ctx.Done():
		return ProxyHello{}, nil, "request canceled", "rec-startup", true
	case <-a.stopping:
		return ProxyHello{}, nil, "daemon stopping", "rec-startup", true
	case <-expired:
		a.missed.Store(true)
		return ProxyHello{}, nil, "rejoin wait expired", "rec-startup", true
	}
}

func startupStatusFor(stage string, ready bool, bootID string) StartupStatus {
	st := StartupStatus{Ready: ready, Stage: stage, Label: wssplash.LabelForStage(stage), PID: os.Getpid(), BootID: bootID}
	if ev, ok := wssplash.EventForStage(stage); ok {
		st.Seq, st.Total = ev.Seq, ev.Total
	}
	return st
}

func TestStartupBindsOnlyUnderLockAndFloor(t *testing.T) {
	refused := func(t *testing.T, dir string, opts DaemonOptions) error {
		t.Helper()
		opts.Dir, opts.Home = dir, wstestutil.CanonicalTempDir(t)
		opts.listenFn = func(string, []int) (net.Listener, error) {
			t.Error("listener bound by a refused start")
			return nil, errors.New("unexpected bind")
		}
		opts.writeStartupHintFn = func(string, StartupHint) error {
			t.Error("startup hint written by a refused start")
			return nil
		}
		d, err := StartDaemon(opts)
		if err == nil {
			d.Close()
			t.Fatal("start was admitted")
		}
		assertStartupFile(t, dir, startupFileName, false)
		assertStartupFile(t, dir, endpointFileName, false)
		return err
	}
	t.Run("lock_held", func(t *testing.T) {
		dir := wstestutil.CanonicalTempDir(t)
		holder := flock.New(filepath.Join(dir, lockFileName))
		if ok, err := holder.TryLock(); err != nil || !ok {
			t.Fatalf("hold the lock: %v %v", ok, err)
		}
		t.Cleanup(func() { _ = holder.Unlock() })
		if err := refused(t, dir, DaemonOptions{Version: "0.56.0-dev", LockWait: 20 * time.Millisecond}); !errors.Is(err, ErrLocked) {
			t.Fatalf("err = %v, want ErrLocked", err)
		}
	})
	t.Run("minor_floor", func(t *testing.T) {
		dir := wstestutil.CanonicalTempDir(t)
		writeTestMinorFloor(t, dir, "0.57\n")
		var floorErr *MinorFloorError
		if err := refused(t, dir, DaemonOptions{Version: "0.56.0-dev"}); !errors.As(err, &floorErr) {
			t.Fatalf("err = %v, want MinorFloorError", err)
		}
		assertDashboardLockFree(t, dir)
	})
	t.Run("bind_happens_under_the_lock", func(t *testing.T) {
		dir := filepath.Join(wstestutil.CanonicalTempDir(t), "dashboard")
		tap := newStartupTestListener()
		var binds atomic.Int32
		run := launchStartup(t, DaemonOptions{Dir: dir, listenFn: func(host string, ports []int) (net.Listener, error) {
			binds.Add(1)
			if held := flock.New(filepath.Join(dir, lockFileName)); held != nil {
				if ok, err := held.TryLock(); err != nil || ok {
					t.Errorf("dashboard.lock was free at bind: %v %v", ok, err)
					_ = held.Unlock()
				}
			}
			if _, err := os.Stat(filepath.Join(dir, startupFileName)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("startup hint before the bind: %v", err)
			}
			return tap.listen(host, ports)
		}})
		run.mustFinish()
		if binds.Load() != 1 {
			t.Fatalf("binds = %d, want 1", binds.Load())
		}
	})
}

func TestStartupHealthReportsStagesThenSwaps(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	writeTestMinorFloor(t, dir, "0.55\n")
	stages := []string{successorStageCutover, wssplash.StageMetadata, wssplash.StageSubsystems, wssplash.StageAgents, successorStageCutoverRecovered, wssplash.StageServer}
	run := launchStartup(t, DaemonOptions{Dir: dir}, append(append([]string{pauseEarly}, stages...), pauseEndpoint)...)

	var bootID string
	check := func(stage string) {
		t.Helper()
		for _, tc := range []struct {
			path string
			code int
		}{{"/health", http.StatusServiceUnavailable}, {StartupStatusPath, http.StatusOK}} {
			got := run.get(tc.path)
			if got.code != tc.code || got.header.Get("Cache-Control") != "no-store" {
				t.Fatalf("%s at %s = %d (Cache-Control %q) %s", tc.path, stage, got.code, got.header.Get("Cache-Control"), got.body)
			}
			st := got.status(t)
			if bootID == "" {
				bootID = st.BootID
			}
			if want := startupStatusFor(stage, false, bootID); bootID == "" || !reflect.DeepEqual(st, want) {
				t.Fatalf("%s at %s = %+v, want %+v", tc.path, stage, st, want)
			}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal([]byte(got.body), &raw); err != nil {
				t.Fatal(err)
			}
			_, seq := raw["seq"]
			_, total := raw["total"]
			if canonical := !strings.HasPrefix(stage, "cutover"); seq != canonical || total != canonical {
				t.Fatalf("%s at %s: seq present %v, total present %v: %s", tc.path, stage, seq, total, got.body)
			}
		}
		assertStartupFile(t, dir, endpointFileName, false)
		assertStartupFile(t, dir, startupFileName, true)
	}
	run.waitAt(pauseEarly)
	check(wssplash.StageLock)
	if st := run.get("/health").status(t); st.Seq != 1 || st.Total != 7 {
		t.Fatalf("lock stage = %d of %d, want 1 of 7", st.Seq, st.Total)
	}
	for _, stage := range stages {
		run.step()
		run.waitAt(stage)
		check(stage)
	}
	run.step()
	run.waitAt(pauseEndpoint)
	health := run.get("/health")
	var info HealthInfo
	if err := json.Unmarshal([]byte(health.body), &info); err != nil || health.code != http.StatusOK || info.Service != healthService || info.PID != os.Getpid() || info.Port != int(run.port.Load()) {
		t.Fatalf("swapped /health = %d %s (%v)", health.code, health.body, err)
	}
	if st := run.get(StartupStatusPath).status(t); !st.Ready || st.BootID != bootID {
		t.Fatalf("swapped startup status = %+v", st)
	}
	assertStartupFile(t, dir, endpointFileName, false)
	assertStartupFile(t, dir, startupFileName, true)

	d := run.mustFinish()
	assertStartupFile(t, dir, startupFileName, false)
	if ep, err := ReadEndpoint(dir); err != nil || ep != d.Endpoint() {
		t.Fatalf("published endpoint = %+v, %v", ep, err)
	}
}

func TestStartupStatusRefusesNonLoopback(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts func(*DaemonOptions)
	}{{"loopback", func(*DaemonOptions) {}}, {"lan", lanMode}} {
		t.Run(tc.name, func(t *testing.T) {
			opts := DaemonOptions{}
			tc.opts(&opts)
			run := launchStartup(t, opts, pauseEarly)
			run.waitAt(pauseEarly)
			refuse := func(phase string, paths ...string) {
				t.Helper()
				for _, path := range paths {
					for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
						if got := run.request(method, path, "dashboard.example:80"); got.code != http.StatusForbidden {
							t.Errorf("%s: %s %s with a foreign Host = %d, want 403", phase, method, path, got.code)
						}
						run.client.CloseIdleConnections()
						run.listener.peer.Store(&net.TCPAddr{IP: net.IPv4(192, 168, 1, 20), Port: 5000})
						got := run.request(method, path, "")
						run.listener.peer.Store(nil)
						run.client.CloseIdleConnections()
						if got.code != http.StatusForbidden {
							t.Errorf("%s: %s %s from a remote peer = %d, want 403", phase, method, path, got.code)
						}
					}
				}
			}
			refuse("startup", "/health", StartupStatusPath, ProxyHTTPPath, "/", "/api/sessions")
			for _, path := range []string{"/health", StartupStatusPath} {
				for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
					if got := run.request(method, path, ""); got.code != http.StatusMethodNotAllowed || got.header.Get("Allow") != "GET, HEAD" {
						t.Errorf("startup: %s %s = %d (Allow %q), want 405 with GET, HEAD", method, path, got.code, got.header.Get("Allow"))
					}
				}
			}
			if got := run.request(http.MethodHead, "/health", ""); got.code != http.StatusServiceUnavailable || got.body != "" {
				t.Errorf("startup: HEAD /health = %d %q", got.code, got.body)
			}
			if got := run.request(http.MethodHead, StartupStatusPath, "localhost"); got.code != http.StatusOK || got.body != "" {
				t.Errorf("startup: HEAD %s = %d %q", StartupStatusPath, got.code, got.body)
			}

			d := run.mustFinish()
			refuse("ready", StartupStatusPath)
			local := viewer{peer: "127.0.0.1:5000", host: "127.0.0.1:" + strconv.Itoa(d.Endpoint().Port), localCookie: true}
			if w := serve(d, local, http.MethodPost, StartupStatusPath, ""); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET, HEAD" {
				t.Errorf("ready: POST %s = %d (Allow %q), want 405 with GET, HEAD", StartupStatusPath, w.Code, w.Header().Get("Allow"))
			}
			if d.lan {
				// The LAN token opens the dashboard, never this route.
				remote := viewer{peer: "192.168.1.20:5000", host: "192.168.1.10:80", cookie: readLANToken(t, run.dir)}
				if w := serve(d, remote, http.MethodGet, StartupStatusPath, ""); w.Code != http.StatusForbidden {
					t.Errorf("ready: LAN token GET %s = %d, want 403", StartupStatusPath, w.Code)
				}
			}
		})
	}
}

func TestStartupStatusAdvancesToReadyWithoutLogin(t *testing.T) {
	run := launchStartup(t, DaemonOptions{}, pauseEarly)
	run.waitAt(pauseEarly)
	probe := func(stage string, ready bool, bootID string) string {
		t.Helper()
		got := run.get(StartupStatusPath)
		if got.code != http.StatusOK || len(got.header.Values("Set-Cookie")) != 0 {
			t.Fatalf("%s at %s = %d, cookies %v", StartupStatusPath, stage, got.code, got.header.Values("Set-Cookie"))
		}
		st := got.status(t)
		if bootID == "" {
			bootID = st.BootID
		}
		if want := startupStatusFor(stage, ready, bootID); !reflect.DeepEqual(st, want) {
			t.Fatalf("status = %+v, want %+v", st, want)
		}
		return bootID
	}
	boot := probe(wssplash.StageLock, false, "")
	d := run.mustFinish()
	if boot != d.bootID {
		t.Fatalf("startup boot_id %q, daemon %q", boot, d.bootID)
	}
	probe(wssplash.StageServer, true, boot)
	for _, stage := range []string{wssplash.StageIndex, wssplash.StageReady} {
		d.ReportStartupProgress(stage)
		probe(stage, true, boot)
	}
}

func TestStartupHoldsMCPSessionUntilSwap(t *testing.T) {
	const rejoinWait = 20 * time.Millisecond
	const token = "held-token"
	agents := newStartupAgents()
	agents.rejoinWait = rejoinWait
	agents.timer = func(d time.Duration) <-chan time.Time { return wstestutil.ShortTimeoutTimer(t, d).C }
	// The version shares its minor with testHello.
	run := launchStartup(t, DaemonOptions{Version: "1.2.3", Agents: agents, Proxy: &rpcHandler{}}, pauseEarly)
	run.waitAt(pauseEarly)
	held := run.hold(context.Background(), token)

	for _, req := range [][2]string{{"GET", "/"}, {"GET", "/api/sessions"}, {"POST", "/shutdown"}, {"GET", AgentRoutePrefix}, {"GET", "/favicon.ico"}} {
		got := run.request(req[0], req[1], "")
		if got.code != http.StatusServiceUnavailable || got.status(t).Ready || got.header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s during startup = %d %s", req[0], req[1], got.code, got.body)
		}
	}
	// Startup outlasts the runner's own wait several times over.
	<-wstestutil.ShortTimeoutTimer(t, 5*rejoinWait).C
	assertUnanswered(t, held)
	if agents.reachedFullHandler() {
		t.Fatal("held request reached the runner before the swap")
	}
	agents.restore(token)
	run.mustFinish()
	got := waitAnswer(t, "held request forwarded after the swap", held)
	if got.err != nil || got.code != http.StatusOK || !strings.Contains(got.body, `"method":"initialize"`) {
		t.Fatalf("held request = %d %q %v", got.code, got.body, got.err)
	}
	if agents.missed.Load() {
		t.Fatal("a slow startup counted as a missed rejoin wait")
	}
}

func TestStartupAbortReleasesHeldMCPSession(t *testing.T) {
	bindErr := errors.New("fixture bind failure")
	keys := &sessionKeysFixture{bindFn: func(string) error { return bindErr }}
	agents := newStartupAgents()
	run := launchStartup(t, DaemonOptions{Agents: agents, SessionKeys: keys, Proxy: &rpcHandler{}}, pauseEarly)
	run.waitAt(pauseEarly)
	held := run.hold(context.Background(), "held-token")
	d, err := run.finish()
	if d != nil || !errors.Is(err, bindErr) {
		t.Fatalf("StartDaemon = %v, %v", d, err)
	}
	got := waitAnswer(t, "held request released by the rollback", held)
	if got.err != nil || got.code != http.StatusServiceUnavailable || got.status(t).Ready || got.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("held request after abort = %d %q %v", got.code, got.body, got.err)
	}
	if agents.reachedFullHandler() {
		t.Fatal("aborted startup forwarded a held request")
	}
	if !run.listener.isClosed() || run.listener.openConns.Load() != 0 {
		t.Fatalf("rollback left the server running: closed=%v conns=%d", run.listener.isClosed(), run.listener.openConns.Load())
	}
	assertStartupRolledBack(t, run.dir)
}

func TestStartupHeldMCPSessionEndsWithItsClient(t *testing.T) {
	for _, abort := range []bool{false, true} {
		t.Run("abort="+strconv.FormatBool(abort), func(t *testing.T) {
			keys := &sessionKeysFixture{}
			if abort {
				keys.bindFn = func(string) error { return errors.New("fixture bind failure") }
			}
			agents := newStartupAgents()
			run := launchStartup(t, DaemonOptions{Agents: agents, SessionKeys: keys, Proxy: &rpcHandler{}}, pauseEarly)
			run.waitAt(pauseEarly)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			held := run.hold(ctx, "held-token")
			cancel()
			if got := waitAnswer(t, "canceled client", held); !errors.Is(got.err, context.Canceled) {
				t.Fatalf("canceled request = %d %v", got.code, got.err)
			}
			// Startup is still paused: only the client's disconnect ends the hold.
			wstestutil.WaitSignal(t, "server dropped the disconnected request", run.listener.connGone)
			d, err := run.finish()
			if (err != nil) != abort || (d == nil) != abort {
				t.Fatalf("StartDaemon = %v, %v", d, err)
			}
			if agents.reachedFullHandler() {
				t.Fatal("a gone client's request reached the full handler")
			}
		})
	}
}

// signalContext reports the first Done call, which the hold makes on entry.
type signalContext struct {
	context.Context
	once    sync.Once
	entered chan struct{}
}

func (c *signalContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestStartupSwitcherHeldBody(t *testing.T) {
	serveHeld := func(t *testing.T, body io.Reader) (*daemonHandlerSwitcher, <-chan struct{}, <-chan *httptest.ResponseRecorder) {
		t.Helper()
		s := newDaemonHandlerSwitcher(newStartupStatusState(os.Getpid(), "boot", false))
		ctx := &signalContext{Context: context.Background(), entered: make(chan struct{})}
		req := httptest.NewRequest(http.MethodPost, ProxyHTTPPath, body).WithContext(ctx)
		req.RemoteAddr, req.Host = "127.0.0.1:5000", "127.0.0.1:80"
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w := httptest.NewRecorder()
			s.ServeHTTP(w, req)
			done <- w
		}()
		return s, ctx.entered, done
	}
	echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(w, r.Body) })
	t.Run("forwarded_whole", func(t *testing.T) {
		// Larger than the hold reads ahead.
		body := strings.Repeat("0123456789abcdef", (heldBodyReadAhead+4096)/16)
		s, entered, done := serveHeld(t, strings.NewReader(body))
		wstestutil.WaitSignal(t, "request held", entered)
		if !s.swap(echo) || s.swap(echo) {
			t.Fatal("swap did not take effect exactly once")
		}
		if w := <-done; w.Code != http.StatusOK || w.Body.String() != body {
			t.Fatalf("forwarded body = %d, %d bytes, want %d", w.Code, w.Body.Len(), len(body))
		}
	})
	t.Run("abort_is_final", func(t *testing.T) {
		s, entered, done := serveHeld(t, strings.NewReader("{}"))
		wstestutil.WaitSignal(t, "request held", entered)
		s.abort()
		if w := <-done; w.Code != http.StatusServiceUnavailable {
			t.Fatalf("aborted hold = %d", w.Code)
		}
		if s.swap(echo) {
			t.Fatal("swapped after abort")
		}
	})
	t.Run("broken_body", func(t *testing.T) {
		_, _, done := serveHeld(t, io.MultiReader(strings.NewReader("{"), errorReader{io.ErrUnexpectedEOF}))
		if w := <-done; w.Code != http.StatusBadRequest {
			t.Fatalf("broken body = %d, want 400", w.Code)
		}
	})
}

type errorReader struct{ err error }

func (r errorReader) Read([]byte) (int, error) { return 0, r.err }

func TestStartupPublishesEndpointBeforeAccepting(t *testing.T) {
	dir := filepath.Join(wstestutil.CanonicalTempDir(t), "dashboard")
	register(t, dir, "alphabravo", wstestutil.CanonicalTempDir(t), time.Now())
	agents := newStartupAgents()
	imported, started := make(chan struct{}), make(chan struct{})
	keys := &sessionKeysFixture{importFn: func(context.Context) error {
		if !agents.open(t) {
			t.Error("session import ran before accepting opened")
		}
		close(imported)
		return nil
	}}
	nudges := &rosterNudgeFixture{}
	nudges.startFn = func() {
		if _, err := ReadEndpoint(dir); err != nil {
			t.Errorf("lead nudges started before the endpoint was published: %v", err)
		}
		close(started)
	}
	run := launchStartup(t, DaemonOptions{Dir: dir, Agents: agents, Sessions: newFakeSource(), SessionKeys: keys, LeadNudges: nudges},
		pauseEarly, wssplash.StageServer, pauseEndpoint)
	unpublished := func() {
		t.Helper()
		if keys.importCalls.Load() != 0 || nudges.startCalls.Load() != 0 {
			t.Fatalf("before publication: imports=%d nudge starts=%d", keys.importCalls.Load(), nudges.startCalls.Load())
		}
		assertStartupFile(t, dir, endpointFileName, false)
		assertStartupFile(t, dir, startupFileName, true)
	}
	run.waitAt(pauseEarly)
	run.get("/health")
	run.get(StartupStatusPath)
	unpublished()
	run.step()
	run.waitAt(wssplash.StageServer)
	// Accepted connections alone must not release the runner.
	run.get("/health")
	run.get(StartupStatusPath)
	unpublished()
	if agents.open(t) {
		t.Fatal("an early probe opened accepting")
	}
	run.step()
	run.waitAt(pauseEndpoint)
	if got := run.get("/health"); got.code != http.StatusOK {
		t.Fatalf("/health while publishing = %d, want the full handler", got.code)
	}
	unpublished()
	if agents.open(t) {
		t.Fatal("accepting opened before the endpoint was published")
	}
	if nudges.ready == nil || nudges.members == nil {
		t.Fatal("session roster was not wired before the swap")
	}
	d := run.mustFinish()
	if !agents.open(t) {
		t.Fatal("accepting stayed closed after publication")
	}
	wstestutil.WaitSignal(t, "lead nudges started", started)
	wstestutil.WaitSignal(t, "session import started", imported)
	if ep, err := ReadEndpoint(dir); err != nil || ep != d.Endpoint() {
		t.Fatalf("endpoint = %+v, %v", ep, err)
	}
	assertStartupFile(t, dir, startupFileName, false)
}

type startupWarmer struct{ closes atomic.Int32 }

func (*startupWarmer) Warm(context.Context, wsgit.StdinStreamRunner, string) error { return nil }
func (*startupWarmer) EnableLazyBackfill()                                         {}
func (w *startupWarmer) Close() error                                              { w.closes.Add(1); return nil }

func TestStartupEndpointWriteFailureRollsBack(t *testing.T) {
	dir := filepath.Join(wstestutil.CanonicalTempDir(t), "dashboard")
	home := wstestutil.CanonicalTempDir(t)
	register(t, dir, "alphabravo", wstestutil.CanonicalTempDir(t), time.Now())
	publishErr := errors.New("fixture endpoint write failure")
	agents, warmer := newStartupAgents(), &startupWarmer{}
	keys, nudges := &sessionKeysFixture{}, &rosterNudgeFixture{}
	var (
		run   *startupRun
		d     *Daemon
		store *wsmeta.Store
		ready = make(chan struct{})
	)
	serverStopped := func(who string) {
		<-ready
		if !run.listener.isClosed() || run.listener.openConns.Load() != 0 {
			t.Errorf("%s closed while HTTP still served: listener closed=%v conns=%d", who, run.listener.isClosed(), run.listener.openConns.Load())
		}
	}
	agents.onClose = func() { serverStopped("agents") }
	var drains atomic.Int32
	run = launchStartup(t, DaemonOptions{
		Dir: dir, Home: home, Agents: agents, Sessions: newFakeSource(), SessionKeys: keys, LeadNudges: nudges, Proxy: &rpcHandler{},
		rationaleWarmer:    warmer,
		rationaleWarmAfter: func(time.Duration) <-chan time.Time { return nil },
		OnMetaReady:        func(got *Daemon, s *wsmeta.Store, _ *wsmeta.Snapshot) { d, store = got, s },
		BeforeUnlock: func() {
			drains.Add(1)
			serverStopped("BeforeUnlock stores")
			if _, err := store.LoadForDashboard(context.Background()); err != nil {
				t.Errorf("metadata store closed before BeforeUnlock: %v", err)
			}
			if d.AuditStore() == nil {
				t.Error("audit store closed before BeforeUnlock")
			}
		},
		writeEndpointFn: func(string, Endpoint) error { return publishErr },
	}, pauseEarly, pauseEndpoint)
	close(ready)
	run.waitAt(pauseEarly)
	held := run.hold(context.Background(), "never-restored")
	run.step()
	run.waitAt(pauseEndpoint)
	wstestutil.WaitSignal(t, "held request reached the full handler", agents.resolving)
	assertStartupFile(t, dir, startupFileName, true)

	got, err := run.finish()
	if got != nil || !errors.Is(err, publishErr) {
		t.Fatalf("StartDaemon = %v, %v", got, err)
	}
	if answer := waitAnswer(t, "in-flight request released", held); answer.err != nil || answer.code != http.StatusServiceUnavailable {
		t.Fatalf("in-flight request = %d %q %v, want 503", answer.code, answer.body, answer.err)
	}
	if agents.open(t) {
		t.Error("accepting opened although nothing was published")
	}
	if keys.importCalls.Load() != 0 || keys.closeCalls.Load() != 1 {
		t.Errorf("session keys: imports=%d closes=%d", keys.importCalls.Load(), keys.closeCalls.Load())
	}
	if nudges.startCalls.Load() != 0 || nudges.closeCalls.Load() != 1 {
		t.Errorf("lead nudges: starts=%d closes=%d", nudges.startCalls.Load(), nudges.closeCalls.Load())
	}
	if drains.Load() != 1 {
		t.Errorf("BeforeUnlock ran %d times", drains.Load())
	}
	select {
	case <-d.rationaleWarmDone:
	default:
		t.Error("rationale warm-up was not joined")
	}
	if warmer.closes.Load() != 0 {
		t.Error("rollback closed the caller's rationale cache")
	}
	d.lockMetrics.mu.Lock()
	lockClosed := d.lockMetrics.closed
	d.lockMetrics.mu.Unlock()
	d.selfMetrics.mu.Lock()
	selfClosed := d.selfMetrics.closed
	d.selfMetrics.mu.Unlock()
	if !lockClosed || !selfClosed {
		t.Errorf("samplers closed: lock=%v self=%v", lockClosed, selfClosed)
	}
	assertStartupRolledBack(t, dir)

	next := launchStartup(t, DaemonOptions{Dir: dir, Home: home})
	next.mustFinish()
	if got := next.get("/health"); got.code != http.StatusOK {
		t.Fatalf("restarted /health = %d", got.code)
	}
}

func TestStartupHintLifecycle(t *testing.T) {
	put := func(t *testing.T, dir string, hint StartupHint) {
		t.Helper()
		if err := writeStartupHint(dir, hint); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("written_after_bind", func(t *testing.T) {
		run := launchStartup(t, DaemonOptions{}, pauseEarly)
		run.waitAt(pauseEarly)
		hint, err := ReadStartupHint(run.dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := time.Parse(time.RFC3339, hint.StartedAt); err != nil || hint.PID != os.Getpid() || hint.Port != int(run.port.Load()) || hint.BootID != run.get("/health").status(t).BootID {
			t.Fatalf("startup hint = %+v (%v)", hint, err)
		}
		raw, err := os.ReadFile(filepath.Join(run.dir, startupFileName))
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 4 {
			t.Fatalf("startup hint fields = %v (%v), want pid, port, boot_id, started_at only", fields, err)
		}
		assertStartupFile(t, run.dir, endpointFileName, false)
	})
	t.Run("write_failure_is_not_fatal", func(t *testing.T) {
		var log syncBuffer
		run := launchStartup(t, DaemonOptions{Log: &log, writeStartupHintFn: func(string, StartupHint) error { return errors.New("fixture hint failure") }}, pauseEarly)
		run.waitAt(pauseEarly)
		if got := run.get("/health"); got.code != http.StatusServiceUnavailable {
			t.Fatalf("/health without a hint = %d", got.code)
		}
		run.mustFinish()
		if !strings.Contains(log.String(), "fixture hint failure") {
			t.Fatalf("hint failure was not logged: %s", log.String())
		}
	})
	t.Run("removed_only_by_its_owner", func(t *testing.T) {
		dir := t.TempDir()
		put(t, dir, StartupHint{PID: os.Getpid(), Port: 1, BootID: "successor"})
		removeStartupHintIfOwned(dir, "predecessor")
		removeStartupHintIfOwned(dir, "")
		assertStartupFile(t, dir, startupFileName, true)
		removeStartupHintIfOwned(dir, "successor")
		assertStartupFile(t, dir, startupFileName, false)
	})
	t.Run("stale_cleanup", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, startupFileName)
		if CleanStaleStartupHint(dir) {
			t.Fatal("removed an absent hint")
		}
		put(t, dir, StartupHint{PID: os.Getpid(), Port: 1, BootID: "live"})
		if CleanStaleStartupHint(dir) {
			t.Fatal("removed a live process's hint")
		}
		assertStartupFile(t, dir, startupFileName, true)
		if !cleanStaleStartupHint(dir, func(pid int) bool { return pid != os.Getpid() }) {
			t.Fatal("kept a dead process's hint")
		}
		assertStartupFile(t, dir, startupFileName, false)
		for _, body := range []string{"{torn", "", `{"port":1}`, `{"pid":-4}`} {
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if !CleanStaleStartupHint(dir) {
				t.Fatalf("kept the invalid hint %q", body)
			}
			assertStartupFile(t, dir, startupFileName, false)
		}
	})
	t.Run("start_clears_a_dead_predecessor", func(t *testing.T) {
		dir := filepath.Join(wstestutil.CanonicalTempDir(t), "dashboard")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		put(t, dir, StartupHint{PID: 4242, Port: 1, BootID: "dead"})
		// The failing writer leaves the cleanup as the only change to the file.
		run := launchStartup(t, DaemonOptions{Dir: dir, startupPIDAlive: func(int) bool { return false },
			writeStartupHintFn: func(string, StartupHint) error { return errors.New("fixture hint failure") }}, pauseEarly)
		run.waitAt(pauseEarly)
		assertStartupFile(t, dir, startupFileName, false)
	})
	t.Run("close_removes_only_its_own", func(t *testing.T) {
		for _, own := range []bool{true, false} {
			run := launchStartup(t, DaemonOptions{})
			d := run.mustFinish()
			boot := "successor"
			if own {
				boot = d.bootID
			}
			put(t, run.dir, StartupHint{PID: os.Getpid(), Port: 1, BootID: boot})
			d.Close()
			waitDone(t, d)
			assertStartupFile(t, run.dir, startupFileName, !own)
		}
	})
}

// bridgeState reads remote_bridge.state from both unauthenticated routes and
// requires that they agree; "" means the field is absent from both.
func (r *startupRun) bridgeState() string {
	r.t.Helper()
	var states [2]string
	for i, path := range []string{"/health", StartupStatusPath} {
		var body struct {
			RemoteBridge map[string]string `json:"remote_bridge"`
		}
		answer := r.get(path)
		if err := json.Unmarshal([]byte(answer.body), &body); err != nil {
			r.t.Fatalf("%s: %v: %s", path, err, answer.body)
		}
		if body.RemoteBridge == nil {
			if strings.Contains(answer.body, "remote_bridge") {
				r.t.Fatalf("%s carries an empty remote_bridge: %s", path, answer.body)
			}
			continue
		}
		if len(body.RemoteBridge) != 1 || body.RemoteBridge["state"] == "" {
			r.t.Fatalf("%s remote_bridge = %v, want only state", path, body.RemoteBridge)
		}
		states[i] = body.RemoteBridge["state"]
	}
	if states[0] != states[1] {
		r.t.Fatalf("/health reports %q, startup status %q", states[0], states[1])
	}
	return states[0]
}

func (r *startupRun) wantBridgeState(want RemoteBridgeState) {
	r.t.Helper()
	if got := r.bridgeState(); got != string(want) {
		r.t.Fatalf("remote_bridge.state = %q, want %q", got, want)
	}
}

func TestStartupRemoteBridgeState(t *testing.T) {
	t.Run("omitted_without_a_bridge_lifecycle", func(t *testing.T) {
		run := launchStartup(t, DaemonOptions{}, pauseEarly)
		run.waitAt(pauseEarly)
		run.wantBridgeState("")
		run.mustFinish()
		run.wantBridgeState("")
	})
	t.Run("unattached_becomes_unavailable", func(t *testing.T) {
		run := launchStartup(t, DaemonOptions{RemoteBridgeEnabled: true}, pauseEarly, wssplash.StageSubsystems, wssplash.StageAgents)
		run.waitAt(pauseEarly)
		run.wantBridgeState(RemoteBridgeStatePending)
		run.step()
		run.waitAt(wssplash.StageSubsystems)
		run.wantBridgeState(RemoteBridgeStatePending)
		run.step()
		run.waitAt(wssplash.StageAgents)
		run.wantBridgeState(RemoteBridgeStateUnavailable)
		run.mustFinish()
		run.wantBridgeState(RemoteBridgeStateUnavailable)
	})
	t.Run("secrets_blocked", func(t *testing.T) {
		run := launchStartup(t, DaemonOptions{RemoteBridgeEnabled: true, OnMetaReady: func(d *Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
			d.SetRemoteBridgeSecretsBlocked(true)
		}}, wssplash.StageAgents)
		run.waitAt(wssplash.StageAgents)
		run.wantBridgeState(RemoteBridgeStateSecretsBlocked)
		d := run.mustFinish()
		run.wantBridgeState(RemoteBridgeStateSecretsBlocked)
		// The operator's repair hint outranks a later generic failure.
		d.SetRemoteBridgeUnavailable()
		run.wantBridgeState(RemoteBridgeStateSecretsBlocked)
		d.SetRemoteBridgeSecretsBlocked(false)
		run.wantBridgeState(RemoteBridgeStateUnavailable)
	})
	t.Run("open_failure", func(t *testing.T) {
		run := launchStartup(t, DaemonOptions{RemoteBridgeEnabled: true, OnMetaReady: func(d *Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) {
			d.SetRemoteBridgeUnavailable()
		}}, wssplash.StageAgents)
		run.waitAt(wssplash.StageAgents)
		run.wantBridgeState(RemoteBridgeStateUnavailable)
	})
	t.Run("legacy_fallback_finalizes_pending", func(t *testing.T) {
		// Without a metadata store OnMetaReady never runs; only this remains.
		s := newStartupStatusState(os.Getpid(), "boot", true)
		s.finalizePendingRemoteBridge()
		if got := s.remoteBridgeHealth(); got == nil || got.State != RemoteBridgeStateUnavailable {
			t.Fatalf("finalized state = %+v", got)
		}
	})
}

func TestStartupRemoteBridgeMirrorsTransportWithoutLeaks(t *testing.T) {
	opts := DaemonOptions{RemoteBridgeEnabled: true, Sessions: newFakeSource()}
	lanMode(&opts)
	run := launchStartup(t, opts, pauseEarly)
	run.waitAt(pauseEarly)
	early := run.get("/health").body + run.get(StartupStatusPath).body
	d := run.mustFinish()

	var notify func(wsremote.ConnectionState)
	transport := &remoteDirectoryTransport{events: make(chan wsremote.TransportEvent, 8), sent: make(chan wsremote.TransportEnvelope, 64)}
	f := remoteFixture(t, d, func(o *wsremote.BridgeOptions) {
		o.RemoteFactory = func(o wsremote.RelayWSTransportOptions) (wsremote.RemoteTransport, error) {
			notify = o.OnStateChange
			return transport, nil
		}
	})
	run.wantBridgeState(RemoteBridgeStateDisconnected)
	const relayURL, hostToken = "http://127.0.0.1:12345", "bridge-host-token-canary"
	config, err := json.Marshal(wsremote.ServeConfigUpdate{TransportKind: wsremote.TransportDirectRelayWS, RelayURL: relayURL, HostToken: hostToken})
	if err != nil {
		t.Fatal(err)
	}
	remoteObject(t, remoteRequest(t, d, http.MethodPut, "serve/config", string(config)), http.StatusOK, "transport_kind")
	if notify == nil {
		t.Fatal("the bridge opened no relay transport")
	}
	bodies := early
	for state, want := range map[wsremote.ConnectionState]RemoteBridgeState{
		wsremote.ConnDisconnected: RemoteBridgeStateDisconnected,
		wsremote.ConnConnecting:   RemoteBridgeStateConnecting,
		wsremote.ConnConnected:    RemoteBridgeStateConnected,
		wsremote.ConnError:        RemoteBridgeStateError,
	} {
		notify(state)
		run.wantBridgeState(want)
		bodies += run.get("/health").body + run.get(StartupStatusPath).body
	}
	for name, secret := range map[string]string{
		"host ID": f.store.HostIdentity().HostID, "relay URL": relayURL, "relay address": "12345", "host token": hostToken,
		"endpoint token": d.Endpoint().Token, "LAN token": readLANToken(t, run.dir),
	} {
		if secret == "" {
			t.Fatalf("fixture has no %s", name)
		}
		if strings.Contains(bodies, secret) {
			t.Errorf("an unauthenticated status body leaks the %s: %s", name, bodies)
		}
	}
	d.SetRemoteBridge(nil)
	run.wantBridgeState(RemoteBridgeStateUnavailable)
}

func TestStartupServeFailureBeforePublicationRollsBack(t *testing.T) {
	var d *Daemon
	run := launchStartup(t, DaemonOptions{Agents: newStartupAgents(), Proxy: &rpcHandler{},
		OnMetaReady: func(got *Daemon, _ *wsmeta.Store, _ *wsmeta.Snapshot) { d = got }}, pauseEarly)
	run.waitAt(pauseEarly)
	held := run.hold(context.Background(), "held-token")
	run.listener.failAccept()
	// Startup is still paused: the Serve failure itself releases the hold.
	got := waitAnswer(t, "held request released by the Serve failure", held)
	if got.err != nil || got.code != http.StatusServiceUnavailable || got.status(t).Ready {
		t.Fatalf("held request = %d %q %v, want 503", got.code, got.body, got.err)
	}
	started, err := run.finish()
	if started != nil || !errors.Is(err, errStartupTestAccept) {
		t.Fatalf("StartDaemon = %v, %v", started, err)
	}
	assertStartupRolledBack(t, run.dir)
	if d == nil {
		t.Fatal("startup never built the daemon")
	}
	closed := true
	d.closeOnce.Do(func() { closed = false })
	if closed {
		t.Fatal("rollback ran Close on a daemon whose loops never started")
	}
}

func TestStartupServeFailureWhilePublishingClosesDaemon(t *testing.T) {
	run := launchStartup(t, DaemonOptions{}, pauseEndpoint)
	run.waitAt(pauseEndpoint)
	run.listener.failAccept()
	d := run.mustFinish()
	waitDone(t, d)
	assertStartupRolledBack(t, run.dir)
}

func TestDaemonCloseDrainsInFlightRequest(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	inFlight := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		if err := r.Context().Err(); err != nil {
			t.Errorf("request canceled while the server drained: %v", err)
		}
		_, _ = io.WriteString(w, "drained")
	})
	t.Run("server", func(t *testing.T) {
		dir := t.TempDir()
		listener, err := listen("127.0.0.1", nil)
		if err != nil {
			t.Fatal(err)
		}
		e := startEarlyHTTPServer(dir, "boot", listener, newStartupStatusState(os.Getpid(), "boot", false), nil)
		if !e.switcher.swap(inFlight) {
			t.Fatal("swap refused")
		}
		e.handoff(func(err error) { t.Errorf("clean shutdown reported a Serve failure: %v", err) })
		answer := make(chan startupAnswer, 1)
		run := &startupRun{client: &http.Client{Transport: &http.Transport{Proxy: nil}}}
		run.port.Store(int32(listener.Addr().(*net.TCPAddr).Port))
		go func() { answer <- run.do(context.Background(), http.MethodGet, "/slow", "", "", "") }()
		wstestutil.WaitSignal(t, "request in flight", entered)
		shutdown := make(chan error, 1)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		go func() { shutdown <- e.server.Shutdown(ctx) }()
		// Serve returned, so anything it cancels on exit is canceled by now.
		wstestutil.WaitSignal(t, "Serve returned", e.serveDone)
		close(release)
		if got := waitAnswer(t, "drained answer", answer); got.err != nil || got.code != http.StatusOK || got.body != "drained" {
			t.Fatalf("in-flight request = %d %q %v", got.code, got.body, got.err)
		}
		if err := <-shutdown; err != nil {
			t.Fatal(err)
		}
	})
	t.Run("daemon", func(t *testing.T) {
		entered, release = make(chan struct{}), make(chan struct{})
		agents := newStartupAgents()
		agents.handler = inFlight
		run := launchStartup(t, DaemonOptions{Agents: agents})
		d := run.mustFinish()
		req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(d.Endpoint().Port)+AgentRoutePrefix+"/slow", nil)
		if err != nil {
			t.Fatal(err)
		}
		addLocalhostTestCookie(t, d, req)
		answer := make(chan startupAnswer, 1)
		go func() {
			resp, err := run.client.Do(req)
			if err != nil {
				answer <- startupAnswer{err: err}
				return
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			answer <- startupAnswer{code: resp.StatusCode, body: string(body), err: err}
		}()
		wstestutil.WaitSignal(t, "request in flight", entered)
		go d.Close()
		wstestutil.WaitSignal(t, "Close began the HTTP drain", run.listener.closed)
		close(release)
		if got := waitAnswer(t, "drained answer", answer); got.err != nil || got.code != http.StatusOK || got.body != "drained" {
			t.Fatalf("in-flight request = %d %q %v", got.code, got.body, got.err)
		}
		waitDone(t, d)
	})
}
