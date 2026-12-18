//go:build browser && timing

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/flock"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Capture just these opt-ins before TestMain scrubs inherited WS_* variables.
// Run in an environment with non-loopback egress disabled. Both modes use
// WS_PI_MIXED_CODEX and WS_PI_MIXED_NODE (absolute executable paths).
// WS_PI_MIXED_RELOAD=1 runs the local Codex + SDK cases. "agy" also needs
// WS_ACP_SHARD_LIVE_AGY, WS_ACP_SHARD_LIVE_SLOT (disposable authorized slot)
// and WS_PI_MIXED_AGY_ADDR (loopback host:port of a Cloud Code emulator).
// The emulator must support the CLI's startup calls and return mixedAnswer
// for each mixedPrompt in the main streamGenerateContent request.
var mixedLive = struct{ mode, codex, node, agy, slot, agyAddr string }{
	os.Getenv("WS_PI_MIXED_RELOAD"), os.Getenv("WS_PI_MIXED_CODEX"), os.Getenv("WS_PI_MIXED_NODE"),
	os.Getenv("WS_ACP_SHARD_LIVE_AGY"), os.Getenv("WS_ACP_SHARD_LIVE_SLOT"), os.Getenv("WS_PI_MIXED_AGY_ADDR"),
}

// Exercise the real publication barrier with a recovered Codex lead, but
// no provider, Electron, Node or live holder process.
func TestPiDesktopProbeAllowsLegacyPublication(t *testing.T) {
	home := wstestutil.CanonicalTempDir(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", "")
	dir := filepath.Join(home, "dashboard")
	start := func(m *wspiruntime.Manager) (*wsagent.Runner, *wsdashboard.Daemon) {
		t.Helper()
		keys := mcp.NewAgentKeyStore()
		h := wsholdertest.New(wsholder.Options{Dir: filepath.Join(dir, wsholder.DirName)})
		r := wsagent.NewRunner(wsagent.Options{Dir: dir, ExplicitHome: home, Keys: keys, LeadKeys: keys,
			Holders: h, WSMCP: agentDaemonMCP, Backends: wsagent.BuiltinBackendRegistrations(), PiRuntime: m, Log: io.Discard})
		d, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: dir, Home: home, Port: 0,
			Version: version, Agents: r, Holders: h, Harnesses: r.DashboardHarnesses(), PiRuntime: m, Log: io.Discard})
		if err != nil {
			h.Close()
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return r, d
	}
	first, old := start(nil)
	lead, err := first.CreateLead(wsagent.BackendCodex, t.TempDir(), wsagent.LeadOptions{WhiteboardFirst: new(bool)})
	if err != nil {
		t.Fatal(err)
	}
	old.Close()

	desktop, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", desktop)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	ctx, cancel := wstestutil.WaitContext(t)
	t.Cleanup(cancel)
	opts := wspiruntime.Options{CacheRoot: home, Probe: func(_ context.Context, path string, electron bool) (string, error) {
		if path != desktop || !electron {
			return "", os.ErrInvalid
		}
		close(entered)
		select {
		case <-release:
			return "24.22.2", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}}
	m, stop := wspiruntime.NewDaemonManager(opts)
	t.Cleanup(stop)
	defer unblock()
	wstestutil.WaitSignal(t, "background Desktop probe", entered)
	next, d := start(m)
	if ctx.Err() != nil {
		t.Fatal("daemon publication waited for the Desktop gate to expire")
	}
	if rec, ok := next.RecordByReplyID(lead.ID); !ok || rec.Backend != wsagent.BackendCodex || rec.ClosedAt != "" || d.Endpoint().Port <= 0 {
		t.Fatal("daemon did not publish with the recovered Codex lead")
	}
	unblock()
}

func TestPiMixedReload(t *testing.T) {
	switch mixedLive.mode {
	case "":
		t.Skip("opt in with WS_PI_MIXED_RELOAD=1 or agy")
	case "1":
	case "agy":
		addr, err := netip.ParseAddrPort(mixedLive.agyAddr)
		if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 || !filepath.IsAbs(mixedLive.agy) || !filepath.IsAbs(mixedLive.slot) {
			t.Fatal("AGY requires explicit executable and disposable slot paths and a loopback emulator")
		}
	default:
		t.Fatal("unknown mixed reload mode")
	}
	if !filepath.IsAbs(mixedLive.codex) || !filepath.IsAbs(mixedLive.node) {
		t.Fatal("set WS_PI_MIXED_CODEX and WS_PI_MIXED_NODE to absolute executable paths")
	}
	exe, err := core.HashExecutable(buildDashboardTestBin(t, ""), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"baseline", "crash", "stall", "malformed", "drain"} {
		t.Run(scenario, func(t *testing.T) { runMixedReload(t, exe, scenario) })
	}
}

type mixedRig struct {
	t               *testing.T
	home, dir       string
	core            core.EnsureOptions
	config          wsconfig.Options
	providers       []*mixedProvider
	withPi          bool
	preload, agyURL string
}

func newMixedRig(t *testing.T, exe core.ExecutableIdentity, scenario string) *mixedRig {
	t.Helper()
	home := wstestutil.CanonicalTempDir(t)
	// Do not pass the caller's provider, session, git or loader settings
	// to any process, including probes. The nested Go build already finished.
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(key) {
		case "PATH", "PATHEXT", "SYSTEMROOT", "WINDIR", "COMSPEC", "LANG", "CI", "WS_TEST_WAIT_TIMEOUT", "WS_RSRC_DEV_CHECKOUT":
			continue
		}
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"HOME", "USERPROFILE", "TEMP", "TMP", "TMPDIR", "APPDATA", "LOCALAPPDATA", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "WS_SHARD_LOG_DIR"} {
		t.Setenv(key, home)
	}
	t.Setenv("WS_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("WS_CACHE_HOME", filepath.Join(home, "cache"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("NO_PROXY", "localhost,127.0.0.1,::1")
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(key, "http://127.0.0.1:1")
	}
	f := &mixedRig{t: t, home: home, dir: filepath.Join(home, "dashboard"), config: wsconfig.Options{ConfigHome: os.Getenv("WS_CONFIG_HOME")}}
	f.core = core.EnsureOptions{CacheDir: filepath.Join(f.dir, "live"), Executable: exe}
	resolver := wsconfig.NewResolver(f.config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyACPMultiplexer, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	add := func(backend string) *mixedProvider {
		p := newMixedProvider(t, backend)
		p.configure(t, home)
		f.providers = append(f.providers, p)
		return p
	}
	add(wsagent.BackendCodex)
	if mixedLive.mode == "agy" {
		f.agyURL = add(wsagent.BackendAgy).URL
	}
	f.withPi = scenario != "baseline"
	if f.withPi {
		add(wsagent.BackendPiRPC)
	}
	wstestutil.CloseBeforeTempDir(t, f.cleanup)
	return f
}

func (f *mixedRig) newHub(observe core.Observer) *holderhub.Hub {
	opts := f.core
	opts.Observe = observe
	link := &hostedExecLink{}
	link.unavailable.Store(true)
	return newDashboardHoldersWithCore(f.dir, io.Discard, link, opts)
}

func (f *mixedRig) cleanup() error {
	// Daemon.Close detaches. Use a new authenticated census even on failure.
	h := f.newHub(nil)
	result, release := h.StopAllFenced()
	release()
	h.Close()
	if len(result.Remaining) != 0 {
		return fmt.Errorf("mixed cleanup left %d children", len(result.Remaining))
	}
	lock := flock.New(filepath.Join(f.core.CacheDir, "holders-go", f.core.Executable.Generation()+".owner.lock"))
	defer lock.Close()
	wstestutil.Wait(f.t, "fixture holder generations retired", func() (bool, string) {
		for _, sub := range []string{"", "shards", "pty"} {
			files, err := os.ReadDir(filepath.Join(f.core.CacheDir, "holders-go", sub))
			if err != nil && !os.IsNotExist(err) {
				return false, "cannot inspect fixture holders"
			}
			for _, file := range files {
				if strings.HasSuffix(file.Name(), ".json") || sub == "shards" && strings.HasSuffix(file.Name(), ".owner.lock") {
					return false, "holder still owns fixture directory"
				}
			}
		}
		ok, err := lock.TryLock()
		return ok && err == nil, "core owner lock"
	})
	return nil
}

type mixedHub struct {
	*holderhub.Hub
	rig      *mixedRig
	rejoined sync.Map
}

// Observe the runner's successful replay boundary query, after the new
// connection has claimed the orphan. Merely loading its record is insufficient.
func (h *mixedHub) Status(id string) (wsholder.AttachInfo, error) {
	st, err := h.Hub.Status(id)
	if err == nil && st.Child.State == "running" {
		h.rejoined.LoadOrStore(id, time.Now())
	}
	return st, err
}

func (h *mixedHub) Spawn(id string, s wsholder.SpawnSpec) (wsholder.ChildStatus, error) {
	fail := func() (wsholder.ChildStatus, error) {
		return wsholder.ChildStatus{}, errors.New("unexpected mixed client launch")
	}
	if len(s.Argv) < 2 {
		return fail()
	}
	switch s.Argv[0] {
	case mixedLive.codex:
		if !holderhub.IsCoreID(id) || s.Argv[1] != "app-server" || s.Env["CODEX_HOME"] != filepath.Join(h.rig.home, ".codex") {
			return fail()
		}
	case mixedLive.node:
		if !holderhub.IsShardID(id) || len(s.Argv) != 3 || filepath.Base(s.Argv[1]) != "pi-mux-host.mjs" || s.Argv[2] != "--mux" || s.Env["PI_CODING_AGENT_DIR"] != filepath.Join(h.rig.home, ".pi", "agent") {
			return fail()
		}
		if h.rig.preload != "" {
			s.Argv = append([]string{s.Argv[0], "--import", h.rig.preload}, s.Argv[1:]...)
		}
	case mixedLive.agy:
		if h.rig.agyURL == "" || !holderhub.IsCoreID(id) || len(s.Argv) != 3 || s.Argv[1] != "acp" || s.Argv[2] != "--process-per-session" {
			return fail()
		}
		s.Argv = append(s.Argv, "--gemini-dir", wscred.AgyGeminiDir(mixedLive.slot), "--cloud_code_endpoint", h.rig.agyURL)
		s.Env["AGY_CLI_FORCE_FILE_TOKEN_STORAGE"] = "1"
	default:
		return fail()
	}
	return h.Hub.Spawn(id, s)
}

type mixedOpening struct {
	*wsdashboard.Daemon
	runner   *wsagent.Runner
	hub      *mixedHub
	release  func()
	host     *proxyHost
	port     int
	done     chan struct{}
	startErr error
}

func (o *mixedOpening) waitPublished(t *testing.T) {
	t.Helper()
	wstestutil.WaitSignal(t, "daemon publication", o.done)
	if o.startErr != nil || o.Daemon == nil || o.Endpoint().Port <= 0 || o.port != 0 && o.Endpoint().Port != o.port {
		t.Fatal("isolated daemon failed to publish on the requested port")
	}
	o.host.live.Store(o.Daemon)
}

func (f *mixedRig) open(port int, stall bool) *mixedOpening {
	t := f.t
	t.Helper()
	backends := wsagent.BuiltinBackendRegistrations()
	for key, reg := range backends {
		switch key {
		case wsagent.BackendCodex:
			reg.Backend = wsagent.CodexBackend{Command: mixedLive.codex}
		case wsagent.BackendAgy:
			if f.agyURL == "" {
				delete(backends, key)
				continue
			}
			reg.Backend = wsagent.AgyBackend{Command: mixedLive.agy}
		case wsagent.BackendPiRPC:
			if !f.withPi {
				delete(backends, key)
				continue
			}
		default:
			delete(backends, key)
			continue
		}
		backends[key] = reg
	}
	if _, ok := backends[wsagent.BackendPiRPC]; ok {
		opts := wspiruntime.SystemOptions()
		opts.CacheRoot = filepath.Join(f.home, "sdk")
		opts.LookPath = func(string) (string, error) { return mixedLive.node, nil }
		mgr := wspiruntime.NewManager(opts)
		// Resolve on fresh launch, like the dashboard. Prewarming the SDK
		// here would charge its extraction and Node probe to legacy rejoin.
		wsagent.WithPiRuntime(backends, mgr)
	}
	var observe core.Observer
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	if stall {
		// The production startup scan runs its Core tenant census until
		// entered. Claim one read before waiting so concurrent Core/PTY reads
		// never wait on a shared lock.
		var claimed atomic.Bool
		observe = func(op core.FileOperation) {
			if op.Operation == "read_record" && claimed.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
		}
	}
	h := &mixedHub{Hub: f.newHub(observe), rig: f}
	keys := mcp.NewAgentKeyStore()
	r := wsagent.NewRunner(wsagent.Options{Dir: f.dir, ExplicitHome: f.home, Config: f.config, Keys: keys, LeadKeys: keys, Log: io.Discard,
		Backends: backends, DaemonVersion: version, Holders: h, WSMCP: agentDaemonMCP})
	host := runnerProxyHost(t, r)
	host.dir, host.logw = f.dir, io.Discard
	o := &mixedOpening{runner: r, hub: h, release: unblock, host: host, port: port, done: make(chan struct{})}
	t.Cleanup(func() {
		unblock()
		wstestutil.WaitSignal(t, "joined daemon startup", o.done)
		if o.Daemon != nil {
			o.Close()
		} else {
			h.Close()
		}
	})
	go func() {
		defer close(o.done)
		o.Daemon, o.startErr = wsdashboard.StartDaemon(wsdashboard.DaemonOptions{Dir: f.dir, Home: f.home, Port: port, Version: version,
			ScratchCapture: true, Proxy: host, Agents: r, Holders: h, Harnesses: r.DashboardHarnesses(), Log: io.Discard})
	}()
	if stall {
		// StartDaemon drives the actual startup scan into Core discovery. Hold
		// it here so the main test goroutine can assert the incomplete census
		// and release it before waiting for publication.
		wstestutil.WaitSignal(t, "daemon startup blocked in Core discovery", entered)
		return o
	}
	o.waitPublished(t)
	return o
}

// A temporary Node preload owns no session data and never reads the private
// pipe. After detach it either exits its own process or writes one bad frame.
// The real SDK owns stdin, provider traffic and every other output byte.
func (f *mixedRig) fault(scenario string) func(int) {
	if scenario != "crash" && scenario != "malformed" {
		return func(int) {}
	}
	ready := make(chan struct{})
	var hostPID atomic.Int64
	fire := make(chan struct{})
	trigger := sync.OnceFunc(func() { close(fire) })
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var pid int64
		if _, err := fmt.Sscanf(r.URL.Path, "/%d", &pid); err != nil || pid <= 0 || !hostPID.CompareAndSwap(0, pid) {
			http.NotFound(w, r)
			return
		}
		close(ready)
		select {
		case <-fire:
			fmt.Fprint(w, scenario)
		case <-r.Context().Done():
		}
	}))
	f.t.Cleanup(func() { trigger(); control.Close() })
	path := filepath.Join(f.home, "fault.mjs")
	mixedWrite(f.t, path, fmt.Sprintf(`import { writeSync } from "node:fs";
fetch(%q + "/" + process.pid).then(r => r.text()).then(fault => {
  if (fault === "crash") process.exit(71);
  if (fault === "malformed") writeSync(1, "{bad-json}\n");
});
`, control.URL))
	f.preload = (&url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}).String()
	return func(pid int) {
		wstestutil.WaitSignal(f.t, "SDK fault wrapper ready", ready)
		if hostPID.Load() != int64(pid) {
			f.t.Fatal("fault wrapper is not the held SDK process")
		}
		trigger()
	}
}

type mixedTurn struct {
	*mixedProvider
	id, holder, session string
	pid                 int
}

func (p *mixedProvider) begin(t *testing.T, o *mixedOpening) mixedTurn {
	t.Helper()
	opts := wsagent.LeadOptions{WhiteboardFirst: new(bool)}
	switch p.backend {
	case wsagent.BackendCodex:
		opts.Model = "gpt-5.4"
	case wsagent.BackendPiRPC:
		opts.Model = "mixed/test"
	}
	lead, err := o.runner.CreateLead(p.backend, initGitFixtureForHookTest(t), opts)
	if err != nil {
		t.Fatalf("%s lead creation failed (%T)", p.backend, err)
	}
	if _, err := o.runner.Send(lead.ID, mixedPrompt(p.backend, 1)); err != nil {
		t.Fatalf("%s initial send failed (%T)", p.backend, err)
	}
	var turn mixedTurn
	wstestutil.Wait(t, p.backend+" active provider turn", func() (bool, string) {
		st := mixedState(t, o, lead.ID, p.backend)
		rec, ok := o.runner.RecordByReplyID(lead.ID)
		if ok && st.Process && st.Status == wsagent.StatusRunning && rec.HostPID > 0 && rec.SessionID != "" && p.requests.Load() == 1 {
			turn = mixedTurn{p, lead.ID, rec.HolderID, rec.SessionID, rec.HostPID}
			return true, ""
		}
		return false, fmt.Sprintf("status=%s process=%t requests=%d session=%t", st.Status, st.Process, p.requests.Load(), rec.SessionID != "")
	})
	turn.check(t, o)
	t.Logf("%s active holder=%s pid=%d", p.backend, turn.holder, turn.pid)
	return turn
}

func mixedState(t *testing.T, o *mixedOpening, id, backend string) wsagent.State {
	t.Helper()
	st, err := o.runner.Get(id)
	if err != nil || st.Error != "" || st.Status == wsagent.StatusClosed {
		// Never print process, provider, or MCP error text.
		reason := "runner"
		for _, kind := range []string{"HTTP MCP route", "session key", "registration", "initialize", "thread/start", "unexpected mixed", "authentication", "model", "permission", "launcher", "holder", "unavailable", "session", "MCP", "runtime", "provider", "config", "executable", "timeout", "exit"} {
			if strings.Contains(strings.ToLower(st.Error), strings.ToLower(kind)) {
				reason = kind
				break
			}
		}
		t.Fatalf("%s failed, category=%s status=%s process=%v", backend, reason, st.Status, st.Process)
	}
	return st
}

func (c mixedTurn) checkBinding(t *testing.T, o *mixedOpening) {
	t.Helper()
	rec, ok := o.runner.RecordByReplyID(c.id)
	if !ok || rec.Backend != c.backend || rec.ClosedAt != "" || rec.HolderID != c.holder || rec.HostPID != c.pid || rec.SessionID != c.session || rec.MCPHolder != c.holder || rec.MCPToken == "" {
		t.Fatalf("%s lost original holder, session or MCP binding", c.backend)
	}
}

func (c mixedTurn) check(t *testing.T, o *mixedOpening) {
	t.Helper()
	c.checkBinding(t, o)
	for _, h := range o.hub.Snapshot().Holders {
		if h.ID == c.holder && h.Attached && h.Lost == 0 && h.Child != nil && h.Child.State == "running" && h.Child.PID == c.pid {
			return
		}
	}
	t.Fatalf("%s original holder is no longer attached", c.backend)
}

func (c mixedTurn) pending(t *testing.T, o *mixedOpening) {
	t.Helper()
	c.checkBinding(t, o)
	_, err := o.hub.Hub.Status(c.holder)
	if !errors.Is(err, wsholder.ErrUnknownHolderIncomplete) || !o.hub.ListForStartup(true).Incomplete || c.requests.Load() != 1 {
		t.Fatal("pending Pi child lost incomplete Core tenant census protection")
	}
	select {
	case <-c.disconnected:
		t.Fatal("Pi request disconnected during stall")
	default:
	}
}

func exchangeMixed(t *testing.T, o *mixedOpening, turns []mixedTurn, start time.Time) {
	t.Helper()
	for _, c := range turns {
		wstestutil.Wait(t, c.backend+" reattached active turn", func() (bool, string) {
			st := mixedState(t, o, c.id, c.backend)
			at, ok := o.hub.rejoined.Load(c.holder)
			if st.Process && st.Status == wsagent.StatusRunning && ok {
				c.check(t, o)
				t.Logf("%s reattached holder=%s pid=%d elapsed=%s", c.backend, c.holder, c.pid, at.(time.Time).Sub(start))
				return true, ""
			}
			return false, fmt.Sprintf("status=%s process=%v replay=%v", st.Status, st.Process, ok)
		})
	}
	for n := 1; n <= 2; n++ {
		for _, c := range turns {
			if n == 1 {
				select {
				case <-c.disconnected:
					t.Fatalf("%s lost its active request", c.backend)
				default:
				}
				c.unblock()
			} else if _, err := o.runner.Send(c.id, mixedPrompt(c.backend, n)); err != nil {
				t.Fatalf("%s follow-up failed (%T)", c.backend, err)
			}
		}
		for _, c := range turns {
			wstestutil.Wait(t, c.backend+" reply and turn end", func() (bool, string) {
				st := mixedState(t, o, c.id, c.backend)
				if st.Process && st.Status == wsagent.StatusIdle && c.requests.Load() == int32(n) {
					rows, err := o.runner.Transcript(c.id)
					if err != nil {
						t.Fatal("cannot read fixture transcript")
					}
					for _, row := range rows {
						if row.Kind == wslive.RingReply && strings.TrimSpace(row.Text) == mixedAnswer(c.backend, n) {
							return true, ""
						}
					}
				}
				return false, fmt.Sprintf("status=%s process=%t requests=%d", st.Status, st.Process, c.requests.Load())
			})
			c.check(t, o)
			t.Logf("%s completed turn=%d elapsed=%s", c.backend, n, time.Since(start))
		}
	}
}

func (f *mixedRig) drain(o *mixedOpening, pi mixedTurn) {
	t := f.t
	t.Helper()
	o.hub.DrainShards(wsagent.BackendPiRPC, wscred.DefaultAccountSlotID, 0)
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	// Production shards live as Core tenants; the drain must keep the active
	// Pi child reachable in the one authenticated Core tenant inventory.
	wstestutil.Wait(t, "isolated Core Pi tenant draining with active child", func() (bool, string) {
		found, err := core.Discover(ctx, core.DiscoveryOptions{CacheDir: f.core.CacheDir})
		if err != nil {
			return false, err.Error()
		}
		if len(found) != 1 || !found[0].Authenticated {
			return false, fmt.Sprintf("Core generations=%d", len(found))
		}
		client, err := core.Attach(ctx, found[0].Record)
		if err != nil {
			return false, err.Error()
		}
		defer client.Close()
		inv, err := client.ShardInventory(ctx, core.ShardInventoryOptions{})
		if err != nil {
			return false, err.Error()
		}
		for _, tenant := range inv.Tenants {
			if tenant.Key.Harness != wsagent.BackendPiRPC {
				continue
			}
			for _, child := range tenant.Children {
				if tenant.State == "draining" && child.PID == pi.pid && child.State == "running" {
					return true, ""
				}
			}
		}
		return false, fmt.Sprintf("inventory state=%s tenants=%d", inv.State, len(inv.Tenants))
	})
}

func runMixedReload(t *testing.T, exe core.ExecutableIdentity, scenario string) {
	f := newMixedRig(t, exe, scenario)
	fire := f.fault(scenario)
	old := f.open(0, false)
	var legacy []mixedTurn
	var pi mixedTurn
	for _, provider := range f.providers {
		c := provider.begin(t, old)
		if c.backend == wsagent.BackendPiRPC {
			pi = c
		} else {
			legacy = append(legacy, c)
		}
	}
	for _, c := range legacy {
		c.check(t, old)
	}
	if scenario == "drain" {
		f.drain(old, pi)
	}
	port := old.Endpoint().Port
	old.Close()
	fire(pi.pid)
	start := time.Now()
	next := f.open(port, scenario == "stall")
	turns := legacy
	if scenario == "stall" {
		pi.pending(t, next)
		next.release()
		turns = append(append([]mixedTurn{}, legacy...), pi)
	}
	next.waitPublished(t)
	exchangeMixed(t, next, turns, start)
	switch scenario {
	case "baseline":
		return
	case "crash", "malformed":
		wstestutil.WaitSignal(t, "Pi host failure disconnected the original SDK stream", pi.disconnected)
		wstestutil.Wait(t, "failed Pi holder retired", func() (bool, string) {
			rec, ok := next.runner.RecordByReplyID(pi.id)
			return ok && rec.HolderID != pi.holder, "failed holder still bound"
		})
		t.Logf("Pi %s isolated, original holder retired", scenario)
		return
	case "stall":
		t.Logf("Pi discovery released before publication at %s", time.Since(start))
		return
	}
	exchangeMixed(t, next, []mixedTurn{pi}, start)
}
