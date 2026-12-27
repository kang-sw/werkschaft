package wsagent

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/codexshard"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
)

func TestCodexShardBypasses(t *testing.T) {
	host := newShardFakeHolders(t)
	t.Cleanup(host.drain)
	exe := fakeCodexCommand(t)
	versions := &shardVersionCache{probe: func(context.Context, []string, []string, string) string {
		t.Fatal("bypassed launch probed the binary")
		return ""
	}}
	for name, change := range map[string]func(*StartSpec){
		"default":       func(s *StartSpec) { s.Holder.shardEnabled = false },
		"attach":        func(s *StartSpec) { s.Holder.id = "gs-existing-1" },
		"direct":        func(s *StartSpec) { s.Holder = nil },
		"legacy":        func(s *StartSpec) { s.Holder.host = host.fakeHolders },
		"ephemeral":     func(s *StartSpec) { s.Ephemeral = true },
		"research":      func(s *StartSpec) { s.WebResearchOnly = true },
		"board":         func(s *StartSpec) { s.SystemPrompt = PlaybookBoardExplorerMarker },
		"board profile": func(s *StartSpec) { s.Profile.WSTools = BoardExplorerWSTools },
		"studio":        func(s *StartSpec) { s.Lead = &LeadSpec{RigStudio: true} },
		"custom":        func(s *StartSpec) { s.Lead = &LeadSpec{Env: map[string]string{"WS_HOSTED_SESSION_OTHER": "private"}} },
		"capture":       func(s *StartSpec) { s.Holder.http2Capture = &wsholder.HTTP2Capture{} },
		"frame trace":   func(s *StartSpec) { s.Lead = &LeadSpec{FrameTrace: "capture"} },
		"http debug":    func(s *StartSpec) { s.Env = []string{"gOdEbUg=x=1,HTTP2DEBUG=2"} },
		"trace":         func(s *StartSpec) { s.Env = []string{"rust_log=codex_core=TRACE"} },
	} {
		t.Run(name, func(t *testing.T) {
			spec := StartSpec{
				Root: t.TempDir(), AccountConfigDir: t.TempDir(),
				Holder:     &holderChild{host: host, shardEnabled: true, shardVersions: versions},
				MCPSession: &MCPSession{Token: "dedicated"},
			}
			change(&spec)
			cmd := exec.Command(exe, "app-server")
			cmd.Dir, cmd.Env = spec.Root, codexEnv(spec)
			release, err := prepareCodexShard(context.Background(), spec, cmd, exe)
			if release != nil {
				release()
			}
			if err != nil || release != nil || cmd.Dir != spec.Root || len(cmd.Args) != 2 || !slices.Contains(cmd.Env, EnvMCPSessionToken+"=dedicated") {
				t.Fatalf("dedicated command changed, error %v", err)
			}
		})
	}
}

// capturingStarter records what a shard adapter would execute and starts nothing.
type capturingStarter struct{ spec *wsholdergo.SpawnSpec }

func (s *capturingStarter) Start(_ context.Context, spec wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
	spec.Env = slices.Clone(spec.Env)
	s.spec = &spec
	return nil, errors.New("capture only")
}

// shardProcessEnv returns the environment of the physical process a real shard
// adapter starts for a virtual child with argv and env.
func shardProcessEnv(t *testing.T, newHost func(wsholdergo.Starter) wsholdergo.ShardStarter, argv, env []string) []string {
	t.Helper()
	native := &capturingStarter{}
	_, err := newHost(native).Start(context.Background(), wsholdergo.SpawnSpec{ChildID: "child", Argv: argv, Env: env, Mode: "pipe"})
	if native.spec == nil {
		t.Fatalf("shard adapter started no process: %v", err)
	}
	return native.spec.Env
}

// checkShardRoleEnv asserts the marker follows the role and that no session or
// capability token reaches the shared process.
func checkShardRoleEnv(t *testing.T, env []string, lead bool) {
	t.Helper()
	var markers []string
	for _, pair := range env {
		name, _, _ := strings.Cut(pair, "=")
		upper := strings.ToUpper(name)
		if upper == wsharnessenv.WorkerMarker {
			markers = append(markers, pair)
		} else if upper == EnvMCPSessionToken || upper == wsharnessenv.WorkerToken || strings.HasPrefix(upper, "WS_HOSTED_") {
			t.Fatalf("shared process inherited %s", name)
		}
	}
	var want []string
	if !lead {
		want = []string{wsharnessenv.WorkerMarker + "=1"}
	}
	if !slices.Equal(markers, want) {
		t.Fatalf("lead=%v worker markers = %q, want %q", lead, markers, want)
	}
}

func TestCodexShardProfileAndThreadAuth(t *testing.T) {
	exe := fakeCodexCommand(t)
	home := t.TempDir()
	host := newShardFakeHolders(t)
	t.Cleanup(host.drain)
	probes := 0
	checkEnv := func(env []string) {
		t.Helper()
		if !slices.Contains(env, "CODEX_HOME="+home) {
			t.Fatal("wrong account home")
		}
		for _, pair := range env {
			if strings.Contains(pair, "=private") {
				t.Fatal("session identity leaked")
			}
		}
	}
	versions := &shardVersionCache{probe: func(_ context.Context, argv, env []string, dir string) string {
		probes++
		if !slices.Equal(argv, []string{exe}) || !filepath.IsAbs(dir) {
			t.Fatal("probe used wrong command or cwd")
		}
		checkEnv(env)
		if slices.ContainsFunc(env, func(pair string) bool {
			return strings.HasPrefix(strings.ToUpper(pair), wsharnessenv.WorkerMarker+"=")
		}) {
			t.Fatal("version probe carries the worker marker")
		}
		return "codex-cli 0.177.1"
	}}
	var worker wsholder.ShardKey
	for _, lead := range []bool{false, true} {
		spec := StartSpec{
			Root: t.TempDir(), Cwd: t.TempDir(), AccountConfigDir: home + string(filepath.Separator) + ".",
			Env:        []string{"ws_mcp_session_token=private", "ws_mcp_agent_session_key=private", "Ws_Hosted_Session_Key=private", "WS_hosted_SESSION_EXTRA=private", "pWd=private", "OldPwd=private", "ws_mcp_pi_token=private", "ws_mailbox=private", "Ws_Mcp_Worker=1", "KEEP=1"},
			Holder:     &holderChild{host: host, shardEnabled: true, shardVersions: versions, credGen: 7},
			MCPSession: &MCPSession{URL: "http://127.0.0.1:1/mcp", Token: "private-worker"},
		}
		if lead {
			spec.Lead = &LeadSpec{Env: map[string]string{EnvHostedSession: "1", EnvHostedSessionKey: "private", EnvHostedSessionRow: "private"}}
			spec.SessionID = "resume"
			spec.MCPSession.Token = "private-lead"
			slices.Reverse(spec.Env)
		}
		cmd := exec.Command(exe, "app-server")
		// Inherited values that bypass codexEnv's own filter.
		cmd.Dir, cmd.Env = spec.workDir(), append(codexEnv(spec), wsharnessenv.WorkerMarker+"=1", wsharnessenv.WorkerToken+"=private")
		release, err := prepareCodexShard(context.Background(), spec, cmd, exe)
		if err != nil || release == nil {
			t.Fatalf("shard preparation failed: %v", err)
		}
		release()
		checkEnv(cmd.Env)
		checkShardRoleEnv(t, cmd.Env, lead)
		checkShardRoleEnv(t, shardProcessEnv(t, func(native wsholdergo.Starter) wsholdergo.ShardStarter {
			return codexshard.New(native, t.TempDir(), io.Discard, "test")
		}, cmd.Args, cmd.Env), lead)
		if !filepath.IsAbs(cmd.Dir) || cmd.Dir == spec.workDir() || !slices.Equal(cmd.Args, []string{exe, "app-server", "-c", "thread_unload_delay_secs=0"}) {
			t.Fatal("wrong shared cwd or argv")
		}
		key := *spec.Holder.shardKey
		if key.Harness != BackendCodex || key.Slot != wscred.DefaultAccountSlotID || key.CredGen != 7 || key.Profile == "" {
			t.Fatal("wrong shard key")
		}
		if !lead {
			worker = key
		} else if key.Profile == worker.Profile {
			t.Fatal("lead and worker share a profile")
		}

		// A shard key, or a verified dedicated launch, selects the static
		// header; neither leaves the environment carrier.
		for _, carrier := range []struct{ shard, verified bool }{{true, false}, {false, true}, {false, false}} {
			if !carrier.shard {
				spec.Holder.shardKey = nil
			}
			shared := carrier.shard || carrier.verified
			params, err := (&codexProcess{staticMCPHeaders: carrier.verified}).threadParams(spec)
			if err != nil || params["cwd"] != spec.Cwd {
				t.Fatalf("thread cwd: %v", err)
			}
			server := params["config"].(map[string]any)["mcp_servers"].(map[string]any)["ws"].(map[string]any)
			headers, hasHeaders := server["http_headers"].(map[string]string)
			bearer, hasBearer := server["bearer_token_env_var"]
			if hasHeaders != shared || hasBearer == shared || shared && headers["Authorization"] != "Bearer "+spec.MCPSession.Token || !shared && bearer != EnvMCPSessionToken {
				t.Fatal("wrong thread authentication")
			}
		}
	}
	if probes != 1 {
		t.Fatalf("probed %d times", probes)
	}
}

type codexProfileHolders struct {
	*shardFakeHolders
	drained []string // guarded by shardMu
}

func (f *codexProfileHolders) DrainShardProfile(harness, slot, profile string) {
	f.shardMu.Lock()
	defer f.shardMu.Unlock()
	f.drained = append(f.drained, profile)
	for k := range f.shardBuckets {
		if k.Harness == harness && k.Slot == slot && k.Profile == profile {
			delete(f.shardBuckets, k)
		}
	}
}

func TestCodexShardReloadSharedRoots(t *testing.T) {
	host := &codexProfileHolders{shardFakeHolders: newShardFakeHolders(t)}
	t.Cleanup(host.drain)
	var profiles shardProfiles
	versions := &shardVersionCache{probe: func(context.Context, []string, []string, string) string {
		return "codex-cli 0.177.1"
	}}
	home, first, second, independent := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	exe, other := filepath.Join(t.TempDir(), "fixture.exe"), fakeCodexCommand(t)
	replace := func(data string) {
		t.Helper()
		if err := os.WriteFile(exe, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	launch := func(root, binary string) int {
		t.Helper()
		h := &holderChild{host: host, shardEnabled: true, shardProfiles: &profiles, shardVersions: versions}
		spec := StartSpec{Root: root, Holder: h, AccountConfigDir: home, MCPSession: &MCPSession{Token: "private"}}
		cmd := exec.Command(binary, "app-server")
		cmd.Env = codexEnv(spec)
		release, err := prepareCodexShard(context.Background(), spec, cmd, binary)
		if err != nil || release == nil {
			t.Fatalf("shard preparation failed: %v", err)
		}
		defer release()
		id, err := host.LaunchShard(wsholder.LaunchSpec{}, *h.shardKey)
		if err != nil {
			t.Fatal(err)
		}
		st, err := host.Spawn(id, wsholder.SpawnSpec{})
		if err != nil {
			t.Fatal(err)
		}
		return st.PID
	}

	replace("v1")
	old := launch(first, exe)
	if launch(second, exe) != old {
		t.Fatal("roots did not share the initial shard")
	}
	separate := launch(independent, other)
	replace("v2 replacement")
	fresh := launch(first, exe)
	if got := launch(second, exe); fresh == old || got != fresh {
		t.Fatalf("reload PIDs: old=%d first=%d second=%d, want one replacement", old, fresh, got)
	}
	if got := launch(independent, other); got != separate {
		t.Fatalf("unrelated binary changed PID from %d to %d", separate, got)
	}
	host.shardMu.Lock()
	defer host.shardMu.Unlock()
	if len(host.shardBuckets) != 2 {
		t.Fatalf("got %d reusable profiles, want replacement and unrelated binary", len(host.shardBuckets))
	}
}

func (f *codexProfileHolders) takeDrained() []string {
	f.shardMu.Lock()
	defer f.shardMu.Unlock()
	out := f.drained
	f.drained = nil
	return out
}

func TestCodexShardRoleObserver(t *testing.T) {
	cfg := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), RepoRoot: t.TempDir()}
	r := &Runner{opts: Options{Config: cfg, Keys: &ambientKeyStore{value: "true"}, Log: io.Discard}}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	set := func(scope wsconfig.Scope, value string) {
		t.Helper()
		if err := resolver.Set(wsconfig.ItemCodexAppServerMultiplexer, value, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
			t.Fatal(err)
		}
	}
	host := &codexProfileHolders{shardFakeHolders: newShardFakeHolders(t)}
	t.Cleanup(host.drain)
	home := t.TempDir()
	exe := filepath.Join(t.TempDir(), "fixture.exe")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(exe, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("v1")
	version := "codex-cli 0.177.1"
	r.shardVersions.probe = func(context.Context, []string, []string, string) string { return version }
	type shard struct {
		profile string
		pid     int
	}
	launch := func(lead, want bool) shard {
		t.Helper()
		c := &conv{r: r, rec: Record{Root: cfg.RepoRoot, WSKey: "session"}}
		h := &holderChild{host: host}
		spec := StartSpec{Root: cfg.RepoRoot, Holder: h, AccountConfigDir: home, MCPSession: &MCPSession{Token: "private"}}
		if lead {
			spec.Lead = &LeadSpec{}
		}
		(CodexBackend{}).configureShard(c, spec)
		cmd := exec.Command(exe, "app-server")
		cmd.Env = codexEnv(spec)
		release, err := prepareCodexShard(context.Background(), spec, cmd, exe)
		if release != nil {
			defer release()
		}
		if err != nil || (h.shardKey != nil) != want {
			t.Fatalf("want shard %v, got key %v, err %v", want, h.shardKey, err)
		}
		if !want {
			return shard{}
		}
		id, err := host.LaunchShard(wsholder.LaunchSpec{}, *h.shardKey)
		if err != nil {
			t.Fatal(err)
		}
		st, err := host.Spawn(id, wsholder.SpawnSpec{})
		if err != nil {
			t.Fatal(err)
		}
		return shard{h.shardKey.Profile, st.PID}
	}
	drained := func(want ...string) {
		t.Helper()
		got := host.takeDrained()
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("drained profiles %q, want %q", got, want)
		}
	}
	both := func() (shard, shard) {
		t.Helper()
		return launch(true, true), launch(false, true)
	}

	set(wsconfig.ScopeRepo, "true")
	lead, worker := both()
	if lead.pid == worker.pid || lead.profile == worker.profile {
		t.Fatal("lead and worker shared a shard")
	}
	if l, w := both(); l != lead || w != worker {
		t.Fatal("alternating roles replaced a shard")
	}
	drained()

	write("v2 replacement")
	newLead := launch(true, true)
	drained(lead.profile)
	newWorker := launch(false, true)
	drained(worker.profile)
	both()
	drained()

	set(wsconfig.ScopeProject, "false")
	launch(false, false)
	drained(newLead.profile, newWorker.profile)
	launch(true, false)
	drained()

	set(wsconfig.ScopeProject, "true")
	lead, worker = both()
	version = "codex-cli 0.177.0"
	write("old")
	launch(true, false)
	drained(lead.profile, worker.profile)
	launch(false, false)
	drained()
	if calls := host.drainCalls(); len(calls) != 0 {
		t.Fatalf("slot-wide drains %+v", calls)
	}
}

func TestCodexShardReloadAndDrain(t *testing.T) {
	cfg := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), RepoRoot: t.TempDir()}
	keys := &ambientKeyStore{value: "true"}
	r := &Runner{opts: Options{Config: cfg, Keys: keys, Log: io.Discard}}
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	set := func(scope wsconfig.Scope, value string) {
		t.Helper()
		if err := resolver.Set(wsconfig.ItemCodexAppServerMultiplexer, value, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
			t.Fatal(err)
		}
	}
	host := newShardFakeHolders(t)
	t.Cleanup(host.drain)
	home, other := t.TempDir(), t.TempDir()
	exe := filepath.Join(t.TempDir(), "fixture.exe")
	write := func(file, data string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(exe, "v1")
	version := "codex-cli 0.177.1"
	probes := 0
	r.shardVersions.probe = func(context.Context, []string, []string, string) string { probes++; return version }
	launch := func(root string, want bool, drains int) string {
		t.Helper()
		c := &conv{r: r, rec: Record{Root: root, WSKey: "session"}}
		h := &holderChild{host: host}
		spec := StartSpec{Root: root, Holder: h, AccountConfigDir: home, MCPSession: &MCPSession{Token: "private"}}
		(CodexBackend{}).configureShard(c, spec)
		cmd := exec.Command(exe, "app-server")
		cmd.Env = codexEnv(spec)
		release, err := prepareCodexShard(context.Background(), spec, cmd, exe)
		if release != nil {
			release()
		}
		if err != nil || (h.shardKey != nil) != want {
			t.Fatalf("want shard %v, enabled %v, err %v", want, h.shardEnabled, err)
		}
		calls := host.drainCalls()
		if len(calls) != drains {
			t.Fatalf("got %d drains, want %d", len(calls), drains)
		}
		for _, call := range calls {
			if call != (shardDrainCall{BackendCodex, wscred.DefaultAccountSlotID, 0}) {
				t.Fatalf("unexpected drain %+v", call)
			}
		}
		if !want {
			return ""
		}
		return h.shardKey.Profile
	}
	set(wsconfig.ScopeGlobal, "false")
	launch(cfg.RepoRoot, false, 0)
	if keys.reads.Load() != 0 || probes != 0 {
		t.Fatal("read session overrides or probed while disabled")
	}
	set(wsconfig.ScopeRepo, "true")
	first := launch(cfg.RepoRoot, true, 0)
	for range 2 {
		launch(other, false, 0)
		if launch(cfg.RepoRoot, true, 0) != first {
			t.Fatal("alternating overrides changed profile")
		}
	}
	write(filepath.Join(home, "config.toml"), "model = 'new'")
	second := launch(cfg.RepoRoot, true, 1)
	if first == second || probes != 1 {
		t.Fatal("account config did not recycle independently")
	}
	write(exe, "v2 replacement")
	if launch(cfg.RepoRoot, true, 2) == second || probes != 2 {
		t.Fatal("replacement did not invalidate profile and version")
	}
	set(wsconfig.ScopeProject, "false")
	launch(cfg.RepoRoot, false, 3)
	launch(cfg.RepoRoot, false, 3)
	set(wsconfig.ScopeProject, "true")
	launch(cfg.RepoRoot, true, 3)
	version = "codex-cli 0.177.0"
	write(exe, "old")
	launch(cfg.RepoRoot, false, 4)
	launch(cfg.RepoRoot, false, 4)
	if probes != 3 {
		t.Fatalf("probed %d times", probes)
	}
}
