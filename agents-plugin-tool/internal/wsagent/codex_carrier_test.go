package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const codexCarrierToken = "synthetic-carrier-token"

// codexCarrierFixture launches the dedicated (holderless) CodexBackend
// against the app-server stand-in, so the probe and the launch are real child
// processes.
type codexCarrierFixture struct {
	t        *testing.T
	records  string // the stand-in's launch log; kept outside every searched tree
	root     string
	home     string
	dir      string
	url      string
	version  string
	versions *shardVersionCache
	log      bytes.Buffer
	bearers  chan string
}

func newCodexCarrierFixture(t *testing.T) *codexCarrierFixture {
	t.Helper()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}
	f := &codexCarrierFixture{
		t: t, records: filepath.Join(t.TempDir(), "app-server.jsonl"),
		root: t.TempDir(), home: t.TempDir(), dir: t.TempDir(),
		versions: &shardVersionCache{}, bearers: make(chan string, 64),
	}
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		f.bearers <- req.Header.Get("Authorization")
	}))
	t.Cleanup(server.Close)
	f.url = server.URL
	return f
}

func (f *codexCarrierFixture) spec() StartSpec {
	return StartSpec{
		Root: f.root, Cwd: f.root, Dir: f.dir, AccountConfigDir: f.home,
		PermissionLevel: PermissionReadOnly, Model: "synthetic-model",
		MCPSession: &MCPSession{URL: f.url, Token: codexCarrierToken},
		Env: []string{
			"PATH=" + os.Getenv("PATH"), "HOME=" + f.home, "USERPROFILE=" + f.home,
			codexWorkerTestEnv + "=" + f.records, codexWorkerVersionEnv + "=" + f.version,
			EnvMCPSessionToken + "=" + codexCarrierToken, "WS_MCP_ROOT=/synthetic/parent",
		},
		shardVersions: f.versions, shardLog: &f.log,
	}
}

type codexCarrierLaunch struct {
	argv     []string
	envToken bool
	childEnv []string
	// server is the ws entry of thread/start, if the launch has opened one.
	server map[string]any
}

// launch starts spec, closes the process and returns what this launch gave
// the child.
func (f *codexCarrierFixture) launch(spec StartSpec) codexCarrierLaunch {
	f.t.Helper()
	if err := os.Remove(f.records); err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	var out codexCarrierLaunch
	if spec.MCPSession != nil {
		session := *spec.MCPSession
		session.Started = func(env []string, _ int) { out.childEnv = slices.Clone(env) }
		spec.MCPSession = &session
	}
	ctx, cancel := wstestutil.WaitContext(f.t)
	defer cancel()
	proc, err := (CodexBackend{Command: fakeCodexCommand(f.t)}).Start(ctx, spec)
	if err != nil {
		f.t.Fatal(err)
	}
	defer proc.Close()
	// The stand-in logs a request before answering it, so a returned Start
	// has a complete log. Without a thread yet, wait for the launch line.
	wstestutil.Wait(f.t, "the stand-in's launch record", func() (bool, string) {
		data, _ := os.ReadFile(f.records)
		return bytes.IndexByte(data, '\n') >= 0, string(data)
	})
	first := agyWorkerLog(f.t, f.records)[0]
	_ = json.Unmarshal(first["argv"], &out.argv)
	_ = json.Unmarshal(first["token"], &out.envToken)
	for _, params := range codexWorkerCalls(f.t, f.records, "thread/start") {
		cfg, _ := params["config"].(map[string]any)
		servers, _ := cfg["mcp_servers"].(map[string]any)
		out.server, _ = servers["ws"].(map[string]any)
	}
	return out
}

// wantStatic checks the header carrier: the token is in the thread's
// Authorization header and nowhere in the child's environment or argv.
func (f *codexCarrierFixture) wantStatic(got codexCarrierLaunch) {
	f.t.Helper()
	headers, _ := got.server["http_headers"].(map[string]any)
	if _, env := got.server["bearer_token_env_var"]; env || headers["Authorization"] != "Bearer "+codexCarrierToken {
		f.t.Fatal("thread config is not the static header carrier")
	}
	if got.envToken || strings.Contains(strings.Join(got.childEnv, "\n"), codexCarrierToken) {
		f.t.Fatal("child environment carries the session token")
	}
	if strings.Contains(strings.Join(got.argv, "\x00"), codexCarrierToken) {
		f.t.Fatal("argv carries the session token")
	}
	f.wantBearer()
}

func (f *codexCarrierFixture) wantFallback(got codexCarrierLaunch) {
	f.t.Helper()
	if _, headers := got.server["http_headers"]; headers || got.server["bearer_token_env_var"] != EnvMCPSessionToken {
		f.t.Fatal("thread config is not the environment carrier")
	}
	if !got.envToken || !slices.Contains(got.childEnv, EnvMCPSessionToken+"="+codexCarrierToken) {
		f.t.Fatal("child environment lacks the session token")
	}
	if strings.Contains(strings.Join(got.argv, "\x00"), codexCarrierToken) {
		f.t.Fatal("argv carries the session token")
	}
	f.wantBearer()
}

// wantBearer checks the child's MCP connection presented the token. The
// request completes before thread/start is answered.
func (f *codexCarrierFixture) wantBearer() {
	f.t.Helper()
	select {
	case got := <-f.bearers:
		if got != "Bearer "+codexCarrierToken {
			f.t.Fatal("the MCP connection presented the wrong bearer")
		}
	default:
		f.t.Fatal("the launch made no MCP connection")
	}
}

func (f *codexCarrierFixture) warnings() int {
	return strings.Count(f.log.String(), codexShardMinimum)
}

func assertNoFileHolds(t *testing.T, secret string, roots ...string) {
	t.Helper()
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(path)
			if err == nil && bytes.Contains(data, []byte(secret)) {
				t.Errorf("%s holds the session token", path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// (a), (g), (h): a supported version selects the static header; the binary is
// probed once, by a child that never sees the token or a ws variable.
func TestCodexDedicatedCarrierStaticHeaders(t *testing.T) {
	t.Parallel()
	f := newCodexCarrierFixture(t)
	f.version = "codex-cli 0.177.1"
	for range 2 {
		got := f.launch(f.spec())
		f.wantStatic(got)
		if !slices.Equal(got.argv, []string{"app-server"}) {
			t.Fatalf("launch argv = %q", got.argv)
		}
	}
	assertNoFileHolds(t, codexCarrierToken, f.root, f.home, f.dir)
	probes := codexWorkerProbes(t, f.records)
	if len(probes) != 1 || f.warnings() != 0 {
		t.Fatalf("probes = %d, warnings = %q", len(probes), f.log.String())
	}
	probe := probes[0]
	if !slices.Equal(probe.Argv, []string{"--version"}) || sameDir(probe.Cwd, f.root) {
		t.Fatalf("probe argv %q ran in %s", probe.Argv, probe.Cwd)
	}
	for _, pair := range probe.Env {
		if strings.HasPrefix(strings.ToUpper(pair), "WS_MCP_") || strings.Contains(pair, codexCarrierToken) {
			name, _, _ := strings.Cut(pair, "=")
			t.Errorf("probe environment holds %s", name)
		}
	}
}

// (b), (c), (g): every unsupported or unverifiable answer keeps the
// environment carrier, warns once without the probe's output and stays cached.
func TestCodexDedicatedCarrierFallback(t *testing.T) {
	t.Parallel()
	for name, version := range map[string]string{
		"older":       "codex-cli 0.177.0",
		"unknown":     "codex-cli unknown",
		"unparseable": "private-probe-output",
		"failing":     "fail",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newCodexCarrierFixture(t)
			f.version = version
			for range 2 {
				f.wantFallback(f.launch(f.spec()))
			}
			if probes := codexWorkerProbes(t, f.records); len(probes) != 1 || f.warnings() != 1 {
				t.Fatalf("probes = %d, warnings = %q", len(probes), f.log.String())
			}
			if strings.Contains(f.log.String(), "private-probe-output") || strings.Contains(f.log.String(), codexCarrierToken) {
				t.Fatal("the warning disclosed probe output or the token")
			}
		})
	}
	// A probe that times out returns no output; (9427) keeps that result.
	t.Run("timeout", func(t *testing.T) {
		t.Parallel()
		f := newCodexCarrierFixture(t)
		var probes atomic.Int32
		f.versions.probe = func(context.Context, []string, []string, string) string {
			probes.Add(1)
			return ""
		}
		for range 2 {
			f.wantFallback(f.launch(f.spec()))
		}
		if probes.Load() != 1 || f.warnings() != 1 {
			t.Fatalf("probes = %d, warnings = %q", probes.Load(), f.log.String())
		}
	})
}

// (e): board-explorer launch flags do not reach the probe.
func TestCodexDedicatedCarrierBoardExplorer(t *testing.T) {
	t.Parallel()
	f := newCodexCarrierFixture(t)
	spec := f.spec()
	spec.SystemPrompt = PlaybookBoardExplorerMarker
	spec.Profile.WSTools = slices.Clone(BoardExplorerWSTools)
	got := f.launch(spec)
	f.wantStatic(got)
	if !slices.Contains(got.argv, "-c") || !slices.Contains(got.argv, "app-server") {
		t.Fatalf("board explorer launch argv = %q", got.argv)
	}
	if probes := codexWorkerProbes(t, f.records); len(probes) != 1 || !slices.Equal(probes[0].Argv, []string{"--version"}) {
		t.Fatalf("probes: %+v", probes)
	}
}

// (e): a Rig Studio lead stays dedicated, with static headers and a bare probe.
func TestCodexDedicatedCarrierRigStudio(t *testing.T) {
	t.Parallel()
	h, _ := newCodexLeadHarness(t)
	exe := fakeCodexCommand(t)
	reg := h.opts.Backends[BackendCodex]
	reg.Backend = CodexBackend{Command: exe}
	h.opts.Backends[BackendCodex] = reg
	h.startAt(codexSyntheticEndpoint)
	probed := make(chan []string, 8)
	h.runner.shardVersions.probe = func(_ context.Context, argv, _ []string, _ string) string {
		probed <- slices.Clone(argv)
		return "codex-cli 0.180.0"
	}
	id := h.lead(BackendCodex, LeadOptions{CompanionRole: companionRoleRigStudio}).ID
	h.send(id, "hello")
	holder := h.holder(id)
	eventually(t, "the thread opened", func() bool { return len(h.holders.acpInputs(holder, "thread/start")) == 1 })
	spawn, rec := h.holders.spawned(holder), h.record(id)
	if !slices.Contains(spawn.Argv, "-c") {
		t.Fatalf("Rig Studio launch argv = %q", spawn.Argv)
	}
	if _, ok := spawn.Env[EnvMCPSessionToken]; ok {
		t.Fatal("Rig Studio environment carries the session token")
	}
	open := h.holders.acpInputs(holder, "thread/start")[0]
	if jsonAt(open, "config", "mcp_servers", "ws", "http_headers", "Authorization") != "Bearer "+rec.MCPToken ||
		jsonAt(open, "config", "mcp_servers", "ws", "bearer_token_env_var") != nil {
		t.Fatal("Rig Studio thread config is not the static header carrier")
	}
	if len(probed) != 1 {
		t.Fatalf("probes = %d", len(probed))
	}
	if argv := <-probed; !slices.Equal(argv, []string{exe}) {
		t.Fatalf("probe argv = %q", argv)
	}
}

// (f): isolated helpers have no MCP session and probe nothing.
func TestCodexDedicatedCarrierIsolatedHelpersSkipProbe(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*testing.T, *StartSpec){
		"ephemeral":    func(t *testing.T, s *StartSpec) { s.Ephemeral, s.ephemeralStateDir = true, t.TempDir() },
		"web research": func(_ *testing.T, s *StartSpec) { s.WebResearchOnly = true },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newCodexCarrierFixture(t)
			f.versions.probe = func(context.Context, []string, []string, string) string {
				t.Error("an isolated helper probed the binary")
				return ""
			}
			spec := f.spec()
			spec.MCPSession = nil
			change(t, &spec)
			got := f.launch(spec)
			disabled := got.server == nil || got.server["enabled"] == false &&
				got.server["http_headers"] == nil && got.server["bearer_token_env_var"] == nil
			if got.envToken || !disabled || f.warnings() != 0 {
				t.Fatalf("helper received a ws session: %v %q", got.server, f.log.String())
			}
		})
	}
}

// (f): an unresolved home starts no probe, warns at each launch and is not
// remembered against the binary.
func TestCodexDedicatedCarrierUnresolvedHome(t *testing.T) {
	f := newCodexCarrierFixture(t)
	// A launch environment with no home falls back to the daemon's own, so
	// that has to be missing too.
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	unresolved := func() StartSpec {
		spec := f.spec()
		spec.AccountConfigDir = ""
		spec.Env = slices.DeleteFunc(spec.Env, func(pair string) bool {
			return strings.HasPrefix(pair, "HOME=") || strings.HasPrefix(pair, "USERPROFILE=")
		})
		return spec
	}
	for range 2 {
		f.wantFallback(f.launch(unresolved()))
	}
	if probes := codexWorkerProbes(t, f.records); len(probes) != 0 || f.warnings() != 2 || len(f.versions.entries) != 0 {
		t.Fatalf("probes = %d, cached = %d, warnings = %q", len(probes), len(f.versions.entries), f.log.String())
	}
	f.wantStatic(f.launch(f.spec()))
	if probes := codexWorkerProbes(t, f.records); len(probes) != 1 || f.warnings() != 2 {
		t.Fatalf("probes = %d, warnings = %q", len(probes), f.log.String())
	}
}

// (f): the same for a command path that is not absolute. The helper is called
// directly: such a command cannot be launched portably.
func TestCodexDedicatedCarrierUnresolvedCommand(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	versions := &shardVersionCache{probe: func(context.Context, []string, []string, string) string {
		t.Error("probed an unresolved command")
		return ""
	}}
	home := t.TempDir()
	spec := StartSpec{Root: t.TempDir(), shardVersions: versions, shardLog: &log}
	cmd := exec.Command(filepath.Join("relative", "codex"), "app-server")
	cmd.Env = []string{"CODEX_HOME=" + home}
	for range 2 {
		static, err := codexDedicatedStaticHeaders(context.Background(), spec, cmd, nil, cmd.Path)
		if static || err != nil {
			t.Fatalf("static = %v, err = %v", static, err)
		}
	}
	if strings.Count(log.String(), codexShardMinimum) != 2 || len(versions.entries) != 0 {
		t.Fatalf("cached = %d, warnings = %q", len(versions.entries), log.String())
	}
}

// (f): a reattach probes nothing, and its session still resolves whichever
// carrier it was launched with.
func TestCodexDedicatedCarrierReattach(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		version string
		static  bool
	}{
		"static headers":      {"codex-cli 0.180.0", true},
		"environment carrier": {"codex-cli 0.170.0", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, f := newCodexLeadHarness(t)
			reg := h.opts.Backends[BackendCodex]
			reg.Backend = CodexBackend{Command: fakeCodexCommand(t)}
			h.opts.Backends[BackendCodex] = reg
			h.startAt(codexSyntheticEndpoint)
			h.runner.shardVersions.probe = func(context.Context, []string, []string, string) string { return tc.version }
			id := h.lead(BackendCodex, LeadOptions{}).ID
			f.replyID = id
			h.send(id, "one")
			holder := h.holder(id)
			codexApplied(t, h, id, holder)
			token := h.record(id).MCPToken
			if _, env := h.holders.spawned(holder).Env[EnvMCPSessionToken]; env == tc.static {
				t.Fatalf("environment token present = %v", env)
			}
			inputs := h.holders.inputs(holder, "")
			h.runner.Close()
			h.holders.restart()
			h.startAt(codexSyntheticEndpoint)
			eventually(t, "the reattached process", func() bool {
				return h.state(id).Process && h.record(id).MCPToken == token
			})
			codexApplied(t, h, id, holder)
			if _, _, ok := h.runner.ResolveMCPToken(token); !ok {
				t.Fatal("the reattached session no longer resolves its ws tools")
			}
			// A probe would have left an entry in the new runner's cache.
			h.runner.shardVersions.mu.Lock()
			probes := len(h.runner.shardVersions.entries)
			h.runner.shardVersions.mu.Unlock()
			if probes != 0 || h.holders.opCount("spawn") != 1 || !slices.Equal(h.holders.inputs(holder, ""), inputs) {
				t.Fatalf("reattach probed or relaunched: probes=%d ops=%v", probes, h.holders.opList())
			}
		})
	}
}

// (g): a silent report worker has no holder, yet probes through the runner's
// cache and warns in the runner's log.
func TestCodexSilentReportUsesRunnerVersionCache(t *testing.T) {
	t.Parallel()
	f := newCodexCarrierFixture(t)
	f.version = "codex-cli 0.170.0"
	log := &logBuffer{}
	r := NewRunner(Options{Log: log, Backends: map[string]BackendRegistration{
		BackendCodex: {Backend: CodexBackend{Command: fakeCodexCommand(t)}},
	}})
	t.Cleanup(r.Close)
	var probedViaRunner bool
	r.shardVersions.probe = func(ctx context.Context, argv, env []string, dir string) string {
		probedViaRunner = true
		return probeCodexShardVersion(ctx, argv, env, dir)
	}
	spec := f.spec()
	spec.shardVersions, spec.shardLog = nil, nil
	spec.silentReport = true
	proc, err := (&conv{r: r, rec: Record{Backend: BackendCodex}}).startBackend(spec)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Close()
	if !probedViaRunner || len(codexWorkerProbes(t, f.records)) != 1 || strings.Count(log.String(), codexShardMinimum) != 1 {
		t.Fatalf("probedViaRunner=%v probes=%d runner log = %q", probedViaRunner, len(codexWorkerProbes(t, f.records)), log.String())
	}
	r.shardVersions.mu.Lock()
	defer r.shardVersions.mu.Unlock()
	if len(r.shardVersions.entries) != 1 {
		t.Fatalf("runner cache entries = %d", len(r.shardVersions.entries))
	}
}

// (h): with no environment the real probe starts nothing, rather than letting
// the child inherit the daemon's.
func TestCodexVersionProbeNeedsEnvironment(t *testing.T) {
	records := filepath.Join(t.TempDir(), "app-server.jsonl")
	t.Setenv(codexWorkerTestEnv, records)
	out := probeCodexShardVersion(context.Background(), []string{fakeCodexCommand(t)}, nil, t.TempDir())
	if out != "" || len(codexWorkerProbes(t, records)) != 0 {
		t.Fatalf("probe ran without an environment: %q", out)
	}
}

// (i): cancellation during the probe fails the start without a fallback
// launch, and the next live start probes again.
func TestCodexDedicatedCarrierProbeCancellation(t *testing.T) {
	t.Parallel()
	f := newCodexCarrierFixture(t)
	var probes atomic.Int32
	entered := make(chan struct{})
	f.versions.probe = func(ctx context.Context, _, _ []string, _ string) string {
		if probes.Add(1) == 1 {
			close(entered)
			<-ctx.Done()
			return ""
		}
		return "codex-cli 0.180.0"
	}
	bound, stop := wstestutil.WaitContext(t)
	defer stop()
	ctx, cancel := context.WithCancel(bound)
	defer cancel()
	spec := f.spec()
	done := make(chan struct{})
	var proc Process
	var err error
	go func() {
		defer close(done)
		proc, err = (CodexBackend{Command: fakeCodexCommand(t)}).Start(ctx, spec)
	}()
	t.Cleanup(func() { cancel(); <-done })
	wstestutil.WaitSignal(t, "the version probe entered", entered)
	cancel()
	wstestutil.WaitSignal(t, "the canceled start returned", done)
	if proc != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("Start = %v, %v", proc, err)
	}
	if _, statErr := os.Stat(f.records); !os.IsNotExist(statErr) || len(f.versions.entries) != 0 || f.warnings() != 0 {
		t.Fatalf("canceled start launched, cached or warned: %v %q", statErr, f.log.String())
	}
	f.wantStatic(f.launch(f.spec()))
	if probes.Load() != 2 {
		t.Fatalf("probes = %d", probes.Load())
	}
}

// (b), (d): a shard that falls back to a dedicated process on an old CLI
// probes and warns once; a supported one keeps the shard carrier.
func TestCodexShardToDedicatedCarrierWarnsOnce(t *testing.T) {
	for name, tc := range map[string]struct {
		version string
		shard   bool
	}{
		"old CLI":       {"codex-cli 0.170.0", false},
		"supported CLI": {"codex-cli 0.177.1", true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCodexShardHarness(t)
			var probes atomic.Int32
			f.runner.shardVersions.probe = func(context.Context, []string, []string, string) string {
				probes.Add(1)
				return tc.version
			}
			// The shard stand-in admits by header; present a dedicated
			// holder's environment bearer the same way.
			f.holders.set(func() {
				base := f.holders.acp
				f.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
					if method == "thread/start" && jsonAt(params, "config", "mcp_servers", "ws", "bearer_token_env_var") != nil {
						auth := "Bearer " + f.holders.spawned(holder).Env[EnvMCPSessionToken]
						return base(holder, method, json.RawMessage(jsonLine(map[string]any{"config": map[string]any{"mcp_servers": map[string]any{"ws": map[string]any{"http_headers": map[string]any{"Authorization": auth}}}}})))
					}
					return base(holder, method, params)
				}
			})
			rec := f.startWorker()
			opens := f.holders.acpInputs(rec.HolderID, "thread/start")
			if len(opens) != 1 || strings.HasPrefix(rec.HolderID, "gs-") != tc.shard {
				t.Fatalf("holder %q, thread/start calls %d", rec.HolderID, len(opens))
			}
			env := jsonAt(opens[0], "config", "mcp_servers", "ws", "bearer_token_env_var")
			auth := jsonAt(opens[0], "config", "mcp_servers", "ws", "http_headers", "Authorization")
			token := f.host.spawned(rec.HolderID).Env[EnvMCPSessionToken]
			if tc.shard && (env != nil || auth == nil || token != "") {
				t.Fatal("shard carrier changed")
			}
			if !tc.shard && (env != EnvMCPSessionToken || auth != nil || token == "") {
				t.Fatal("fallback holder is not on the environment carrier")
			}
			want := 1
			if tc.shard {
				want = 0
			}
			if probes.Load() != 1 || strings.Count(f.log.String(), codexShardMinimum) != want {
				t.Fatalf("probes = %d, log = %q", probes.Load(), f.log.String())
			}
		})
	}
}
