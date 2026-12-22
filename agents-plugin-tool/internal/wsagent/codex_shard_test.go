package wsagent

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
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
		return "codex-cli 0.177.1"
	}}
	var worker wsholder.ShardKey
	for _, lead := range []bool{false, true} {
		spec := StartSpec{
			Root: t.TempDir(), Cwd: t.TempDir(), AccountConfigDir: home + string(filepath.Separator) + ".",
			Env:        []string{"ws_mcp_session_token=private", "ws_mcp_agent_session_key=private", "Ws_Hosted_Session_Key=private", "WS_hosted_SESSION_EXTRA=private", "pWd=private", "OldPwd=private", "KEEP=1"},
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
		cmd.Dir, cmd.Env = spec.workDir(), codexEnv(spec)
		release, err := prepareCodexShard(context.Background(), spec, cmd, exe)
		if err != nil || release == nil {
			t.Fatalf("shard preparation failed: %v", err)
		}
		release()
		checkEnv(cmd.Env)
		if !filepath.IsAbs(cmd.Dir) || cmd.Dir == spec.workDir() || !slices.Equal(cmd.Args, []string{exe, "app-server", "-c", "thread_unload_delay_secs=0"}) {
			t.Fatal("wrong shared cwd or argv")
		}
		key := *spec.Holder.shardKey
		if key.Harness != BackendCodex || key.Slot != wscred.DefaultAccountSlotID || key.CredGen != 7 || key.Profile == "" {
			t.Fatal("wrong shard key")
		}
		if !lead {
			worker = key
		} else if key != worker {
			t.Fatal("identity, worktree or role split the profile")
		}

		for _, shared := range []bool{true, false} {
			if !shared {
				spec.Holder.shardKey = nil
			}
			params, err := (&codexProcess{}).threadParams(spec)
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
}

func (f *codexProfileHolders) DrainShardProfile(harness, slot, profile string) {
	f.shardMu.Lock()
	defer f.shardMu.Unlock()
	for k := range f.shardBuckets {
		if k.Harness == harness && k.Slot == slot && k.Profile == profile {
			delete(f.shardBuckets, k)
		}
	}
}

func TestCodexShardReloadSharedRoots(t *testing.T) {
	host := &codexProfileHolders{newShardFakeHolders(t)}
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
