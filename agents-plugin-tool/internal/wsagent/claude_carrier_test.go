package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsexec"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	claudeCarrierToken     = "synthetic-claude-carrier-token"
	claudeCarrierURL       = "http://127.0.0.1:1/synthetic-mcp"
	claudeCarrierSupported = "2.1.358 (Claude Code)"
	claudeCarrierInstance  = "runinst1"
)

type claudeProbeCall struct {
	argv, env []string
	dir       string
}

// claudeCarrierFixture launches the holderless ClaudeBackend against the
// stand-in harness with an injected version probe.
type claudeCarrierFixture struct {
	t         *testing.T
	runnerDir string
	root      string
	home      string
	command   string
	versions  *shardVersionCache
	log       *logBuffer

	mu     sync.Mutex
	probes []claudeProbeCall
}

func newClaudeCarrierFixture(t *testing.T, version string) *claudeCarrierFixture {
	t.Helper()
	exe, _, _ := standin(t)
	f := &claudeCarrierFixture{t: t, runnerDir: t.TempDir(), root: t.TempDir(), home: t.TempDir(), command: exe, log: &logBuffer{}}
	f.versions = &shardVersionCache{probe: func(_ context.Context, argv, env []string, dir string) string {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.probes = append(f.probes, claudeProbeCall{slices.Clone(argv), slices.Clone(env), dir})
		return version
	}}
	return f
}

func (f *claudeCarrierFixture) probeCalls() []claudeProbeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.probes)
}

func (f *claudeCarrierFixture) configDir() string { return mcpConfigTempDir(f.runnerDir) }

func (f *claudeCarrierFixture) env() []string {
	return []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + f.home, "USERPROFILE=" + f.home, "CLAUDE_CONFIG_DIR=" + f.home,
		EnvMCPSessionToken + "=" + claudeCarrierToken, EnvMCPSessionURL + "=" + claudeCarrierURL,
		"WS_HOSTED_SESSION_KEY=synthetic-key", "WS_MAILBOX=synthetic@machine", "PWD=/synthetic", "OLDPWD=/synthetic",
	}
}

func (f *claudeCarrierFixture) place(spec StartSpec) StartSpec {
	spec.Root, spec.Dir = f.root, f.t.TempDir()
	spec.MCPSession = &MCPSession{URL: claudeCarrierURL, Token: claudeCarrierToken}
	spec.mcpConfigDir, spec.mcpConfigInstance = f.configDir(), claudeCarrierInstance
	spec.shardVersions, spec.shardLog = f.versions, f.log
	return spec
}

func (f *claudeCarrierFixture) worker() StartSpec {
	spec := claudeSpec(f.t, `{"backend":"claude","mcp_servers":{"extra":{"type":"stdio","command":"extra-mcp"}}}`)
	spec.WSMCP = &MCPCommand{Command: "/bin/ws-mcp"}
	spec.Env = f.env()
	return f.place(spec)
}

func (f *claudeCarrierFixture) lead() StartSpec {
	spec := leadSpec()
	spec.Env = f.env()
	spec.Lead = &LeadSpec{Env: map[string]string{EnvMCPSessionToken: claudeCarrierToken, EnvMCPSessionURL: claudeCarrierURL}}
	return f.place(spec)
}

type claudeCarrierLaunch struct {
	proc claudeProcess
	// argv and env are what the stand-in received.
	argv, env []string
}

func (f *claudeCarrierFixture) launch(spec StartSpec) claudeCarrierLaunch {
	f.t.Helper()
	out := f.t.TempDir()
	spec.Env = append(slices.Clone(spec.Env), standinOutEnv+"="+out)
	ctx, cancel := wstestutil.WaitContext(f.t)
	defer cancel()
	proc, err := (ClaudeBackend{Command: f.command}).Start(ctx, spec)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = proc.Close() })
	wstestutil.Wait(f.t, "the stand-in's records", func() (bool, string) {
		_, err := os.Stat(filepath.Join(out, "ready"))
		return err == nil, f.log.String()
	})
	read := func(name string) string {
		raw, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			f.t.Fatal(err)
		}
		return string(raw)
	}
	return claudeCarrierLaunch{proc: proc.(claudeProcess), argv: strings.Split(read("args"), "\x00"), env: strings.Split(read("env"), "\n")}
}

// claudeConfigServers reads the servers of a --mcp-config value, a file path
// or an inline document.
func claudeConfigServers(t *testing.T, value string) map[string]map[string]any {
	t.Helper()
	raw := []byte(value)
	if !strings.HasPrefix(value, "{") {
		var err error
		if raw, err = os.ReadFile(value); err != nil {
			t.Fatal(err)
		}
	}
	var cfg struct {
		MCPServers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.MCPServers
}

func wantClaudeStaticServer(t *testing.T, server map[string]any, url, token string) {
	t.Helper()
	headers, _ := server["headers"].(map[string]any)
	if server["type"] != "http" || server["url"] != url || headers["Authorization"] != "Bearer "+token {
		t.Fatal("the ws server entry is not the static-header carrier")
	}
}

func claudeEnvHasSession(env []string) bool {
	return slices.ContainsFunc(env, func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return strings.EqualFold(name, EnvMCPSessionToken) || strings.EqualFold(name, EnvMCPSessionURL)
	})
}

// wantToolTimeout checks that either carrier keeps the launch's tool-call
// timeout, which the fixture leaves unset.
func (f *claudeCarrierFixture) wantToolTimeout(got claudeCarrierLaunch) {
	f.t.Helper()
	if !slices.Contains(got.env, claudeMCPToolTimeoutEnv+"="+strconv.Itoa(claudeMCPToolTimeoutDefaultMS)) {
		f.t.Fatalf("child environment lacks the default %s", claudeMCPToolTimeoutEnv)
	}
}

// wantFile checks the file carrier and returns the config file's path.
func (f *claudeCarrierFixture) wantFile(got claudeCarrierLaunch) string {
	f.t.Helper()
	path, ok := flagValue(got.argv, "--mcp-config")
	if !ok || !sameDir(filepath.Dir(path), f.configDir()) || !strings.HasPrefix(filepath.Base(path), mcpConfigFilePrefix+claudeCarrierInstance+"-") {
		f.t.Fatalf("--mcp-config = %q", path)
	}
	info, err := os.Lstat(path)
	if err != nil || !isPrivate(info) {
		f.t.Fatalf("config file is not private: %v", err)
	}
	wantClaudeStaticServer(f.t, claudeConfigServers(f.t, path)["ws"], claudeCarrierURL, claudeCarrierToken)
	if strings.Contains(strings.Join(got.argv, "\x00"), claudeCarrierToken) {
		f.t.Fatal("argv carries the session token")
	}
	if claudeEnvHasSession(got.env) || strings.Contains(strings.Join(got.env, "\n"), claudeCarrierToken) {
		f.t.Fatal("child environment carries the session")
	}
	f.wantToolTimeout(got)
	return path
}

func (f *claudeCarrierFixture) wantFallback(got claudeCarrierLaunch) {
	f.t.Helper()
	value, _ := flagValue(got.argv, "--mcp-config")
	if !strings.HasPrefix(value, "{") {
		f.t.Fatalf("--mcp-config is not inline: %q", value)
	}
	headers, _ := claudeConfigServers(f.t, value)["ws"]["headers"].(map[string]any)
	if headers["Authorization"] != "Bearer ${"+EnvMCPSessionToken+"}" {
		f.t.Fatal("inline config is not the environment carrier")
	}
	if !slices.Contains(got.env, EnvMCPSessionToken+"="+claudeCarrierToken) || !slices.Contains(got.env, EnvMCPSessionURL+"="+claudeCarrierURL) {
		f.t.Fatal("child environment lacks the session")
	}
	if strings.Contains(strings.Join(got.argv, "\x00"), claudeCarrierToken) {
		f.t.Fatal("argv carries the session token")
	}
	if names := mcpConfigNames(f.t, f.configDir()); len(names) != 0 {
		f.t.Fatalf("fallback wrote %v", names)
	}
	f.wantToolTimeout(got)
}

func wantClaudeCleanProbe(t *testing.T, call claudeProbeCall, command, root string) {
	t.Helper()
	if !slices.Equal(call.argv, []string{command}) || !filepath.IsAbs(call.dir) || sameDir(call.dir, root) {
		t.Fatalf("probe argv %q ran in %s", call.argv, call.dir)
	}
	for _, kv := range call.env {
		name, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(name)
		if strings.HasPrefix(upper, "WS_MCP_") || strings.HasPrefix(upper, "WS_HOSTED_") || strings.HasPrefix(upper, "WS_MAILBOX") ||
			upper == "PWD" || upper == "OLDPWD" || strings.Contains(kv, claudeCarrierToken) {
			t.Errorf("probe environment holds %s", name)
		}
	}
}

func TestClaudeCarrierVersionParser(t *testing.T) {
	t.Parallel()
	for out, want := range map[string]bool{
		"2.1.358 (Claude Code)":             true,
		"2.1.358 (Claude Code)\n":           true,
		"2.1.359 (Claude Code)":             true,
		"3.0.0 (Claude Code)":               true,
		"2.1.358":                           true,
		"v2.1.358":                          true,
		"":                                  false,
		"2.1.357 (Claude Code)":             false,
		"2.1.358-beta.1 (Claude Code)":      false,
		"2.1.358 (Other)":                   false,
		"codex-cli 0.177.1":                 false,
		"private-probe-output":              false,
		"2.1.358 (Claude Code)\nextra line": false,
		"unknown":                           false,
	} {
		if got := claudeFileCarrierVersionOK(out); got != want {
			t.Errorf("claudeFileCarrierVersionOK(%q) = %v, want %v", out, got, want)
		}
	}
}

func TestClaudeCarrierWorkerAndLeadSelection(t *testing.T) {
	t.Parallel()
	t.Run("worker", func(t *testing.T) {
		t.Parallel()
		f := newClaudeCarrierFixture(t, claudeCarrierSupported)
		var paths []string
		for range 2 {
			got := f.launch(f.worker())
			path := f.wantFile(got)
			paths = append(paths, path)
			if !slices.Contains(got.argv, "--strict-mcp-config") {
				t.Fatalf("worker argv lacks --strict-mcp-config: %q", got.argv)
			}
			if extra := claudeConfigServers(t, path)["extra"]; extra["command"] != "extra-mcp" {
				t.Fatalf("profile server = %v", extra)
			}
		}
		if paths[0] == paths[1] {
			t.Fatal("two launches shared a config file")
		}
		probes := f.probeCalls()
		if len(probes) != 1 || f.log.String() != "" {
			t.Fatalf("probes = %d, log = %q", len(probes), f.log.String())
		}
		wantClaudeCleanProbe(t, probes[0], f.command, f.root)
	})
	t.Run("real probe", func(t *testing.T) {
		t.Parallel()
		f := newClaudeCarrierFixture(t, "")
		f.versions.probe = nil
		spec := f.worker()
		spec.Env = append(spec.Env, standinVersionEnv+"="+claudeCarrierSupported)
		f.wantFile(f.launch(spec))
	})
	t.Run("direct lead", func(t *testing.T) {
		t.Parallel()
		f := newClaudeCarrierFixture(t, claudeCarrierSupported)
		got := f.launch(f.lead())
		f.wantFile(got)
		if slices.Contains(got.argv, "--strict-mcp-config") {
			t.Fatalf("lead argv is strict: %q", got.argv)
		}
	})
	t.Run("hosted lead initialize success", func(t *testing.T) {
		t.Parallel()
		h, probes := newClaudeCarrierLeadHarness(t, claudeCarrierSupported)
		entered, gate := make(chan struct{}), make(chan struct{})
		var once, released sync.Once
		release := func() { released.Do(func() { close(gate) }) }
		defer release() // Release before harness cleanup drains the stream.
		h.holders.set(func() {
			h.holders.controlReplyHook = func(subtype string) {
				if subtype == "initialize" {
					once.Do(func() { close(entered); <-gate })
				}
			}
		})
		id := h.lead(BackendClaude, LeadOptions{}).ID
		// Not h.send: the loop is held in the start until the gate opens.
		if _, err := h.runner.Send(id, "one"); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "the initialize answer held", entered)
		var holder string
		for _, op := range h.holders.opList() {
			if rest, ok := strings.CutPrefix(op, "spawn "); ok {
				holder = rest
			}
		}
		spawn := h.holders.spawned(holder)
		path, ok := flagValue(spawn.Argv, "--mcp-config")
		if !ok || !sameDir(filepath.Dir(path), mcpConfigTempDir(h.dir)) || !strings.HasPrefix(filepath.Base(path), mcpConfigFilePrefix+h.runner.instance+"-") {
			t.Fatalf("--mcp-config = %q", path)
		}
		if slices.Contains(spawn.Argv, "--strict-mcp-config") {
			t.Fatalf("lead argv is strict: %q", spawn.Argv)
		}
		server := claudeConfigServers(t, path)["ws"]
		for _, name := range []string{EnvMCPSessionToken, EnvMCPSessionURL} {
			if _, ok := spawn.Env[name]; ok {
				t.Fatalf("lead environment carries %s", name)
			}
		}
		release()
		// No init line is ever written: the initialize answer alone unlinks.
		eventually(t, "the unlink on initialize", func() bool { return !mcpConfigExists(t, path) })
		h.holder(id)
		token := h.record(id).MCPToken
		if token == "" || strings.Contains(strings.Join(spawn.Argv, "\x00"), token) {
			t.Fatal("argv carries the session token, or none was minted")
		}
		wantClaudeStaticServer(t, server, codexSyntheticEndpoint+wsdashboard.ProxyHTTPPath, token)
		if n := len(probes()); n != 1 {
			t.Fatalf("probes = %d", n)
		}
		wantClaudeCleanProbe(t, probes()[0], probes()[0].argv[0], h.root)
	})
	t.Run("hosted lead initialize error", func(t *testing.T) {
		t.Parallel()
		h, _ := newClaudeCarrierLeadHarness(t, claudeCarrierSupported)
		h.holders.setControl("initialize", "synthetic refusal", "")
		id := h.lead(BackendClaude, LeadOptions{}).ID
		h.send(id, "one")
		holder := h.holder(id)
		h.sync(id, holder)
		path, _ := flagValue(h.holders.spawned(holder).Argv, "--mcp-config")
		if !mcpConfigExists(t, path) {
			t.Fatal("a refused initialize unlinked the file")
		}
		h.holders.out(holder, initLine("sess-1", "auto"))
		eventually(t, "the unlink on system/init", func() bool { return !mcpConfigExists(t, path) })
	})
}

// newClaudeCarrierLeadHarness is a started lead harness whose claude command
// is a real file, so the version probe runs, injected to answer version.
func newClaudeCarrierLeadHarness(t *testing.T, version string) (*leadHarness, func() []claudeProbeCall) {
	t.Helper()
	exe, _, _ := standin(t)
	h := newLeadHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Backend = ClaudeBackend{Command: exe}
	h.opts.Backends[BackendClaude] = reg
	daemon := append(slices.Clone(leadDaemonEnv), EnvMCPSessionToken+"="+claudeCarrierToken, EnvMCPSessionURL+"="+claudeCarrierURL)
	h.opts.environ = func() []string { return slices.Clone(daemon) }
	h.startAt(codexSyntheticEndpoint)
	var mu sync.Mutex
	var calls []claudeProbeCall
	h.runner.shardVersions.probe = func(_ context.Context, argv, env []string, dir string) string {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, claudeProbeCall{slices.Clone(argv), slices.Clone(env), dir})
		return version
	}
	t.Cleanup(h.holders.drain)
	return h, func() []claudeProbeCall {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(calls)
	}
}

func TestClaudeCarrierVersionFallbackAndCancellation(t *testing.T) {
	t.Parallel()
	for name, version := range map[string]string{
		"older":       "2.1.357 (Claude Code)",
		"unknown":     "unknown",
		"unparseable": "private-probe-output",
		"failing":     "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newClaudeCarrierFixture(t, version)
			for range 2 {
				f.wantFallback(f.launch(f.worker()))
			}
			log := f.log.String()
			if n := len(f.probeCalls()); n != 1 || strings.Count(log, "falling back to env bearer") != 1 {
				t.Fatalf("probes = %d, log = %q", n, log)
			}
			if strings.Contains(log, "private-probe-output") || strings.Contains(log, claudeCarrierToken) {
				t.Fatal("the warning disclosed probe output or the token")
			}
		})
	}
	t.Run("relative command", func(t *testing.T) {
		t.Parallel()
		f := newClaudeCarrierFixture(t, claudeCarrierSupported)
		spec := f.worker()
		command := filepath.Join("relative", "claude")
		for range 2 {
			ok, err := claudeSupportsMCPConfigFile(context.Background(), spec, command, nil, wsexec.ResolveResult{Source: wsexec.BinarySourcePath}, spec.Env)
			if ok || err != nil {
				t.Fatalf("supported = %v, err = %v", ok, err)
			}
		}
		if len(f.probeCalls()) != 0 || len(f.versions.entries) != 0 || strings.Count(f.log.String(), "falling back to env bearer") != 2 {
			t.Fatalf("cached = %d, log = %q", len(f.versions.entries), f.log.String())
		}
	})
	t.Run("canceled probe", func(t *testing.T) {
		t.Parallel()
		f := newClaudeCarrierFixture(t, claudeCarrierSupported)
		supported := f.versions.probe
		entered := make(chan struct{})
		var probes int
		f.versions.probe = func(ctx context.Context, argv, env []string, dir string) string {
			if probes++; probes == 1 {
				close(entered)
				<-ctx.Done()
				return ""
			}
			return supported(ctx, argv, env, dir)
		}
		bound, stop := wstestutil.WaitContext(t)
		defer stop()
		ctx, cancel := context.WithCancel(bound)
		defer cancel()
		spec := f.worker()
		launched := false
		spec.MCPSession.Started = func([]string, int) { launched = true }
		done := make(chan struct{})
		var proc Process
		var err error
		go func() {
			defer close(done)
			proc, err = (ClaudeBackend{Command: f.command}).Start(ctx, spec)
		}()
		t.Cleanup(func() { cancel(); <-done })
		wstestutil.WaitSignal(t, "the version probe entered", entered)
		cancel()
		wstestutil.WaitSignal(t, "the canceled start returned", done)
		if proc != nil || launched || !errors.Is(err, context.Canceled) {
			t.Fatalf("Start = %v, %v (launched %v)", proc, err, launched)
		}
		if len(f.versions.entries) != 0 || f.log.String() != "" || len(mcpConfigNames(t, f.configDir())) != 0 {
			t.Fatalf("canceled start cached, warned or wrote: %q", f.log.String())
		}
		f.wantFile(f.launch(f.worker()))
		if probes != 2 {
			t.Fatalf("probes = %d", probes)
		}
	})
}

func TestClaudeCarrierSkipsProbeOnReattachEphemeralWebResearch(t *testing.T) {
	t.Parallel()
	t.Run("reattach", func(t *testing.T) {
		t.Parallel()
		h, probes := newClaudeCarrierLeadHarness(t, claudeCarrierSupported)
		id, holder := h.runLead("one")
		token := h.record(id).MCPToken
		h.sync(id, holder)
		eventually(t, "the unlink on initialize", func() bool { return len(mcpConfigNames(t, mcpConfigTempDir(h.dir))) == 0 })
		h.runner.Close()
		h.holders.restart()
		h.startAt(codexSyntheticEndpoint)
		eventually(t, "the reattached process", func() bool {
			return h.state(id).Process && h.record(id).MCPToken == token
		})
		h.sync(id, holder)
		// A probe would have left an entry in the new runner's cache.
		h.runner.shardVersions.mu.Lock()
		cached := len(h.runner.shardVersions.entries)
		h.runner.shardVersions.mu.Unlock()
		if cached != 0 || len(probes()) != 1 || h.holders.opCount("spawn") != 1 {
			t.Fatalf("reattach probed or relaunched: cached=%d ops=%v", cached, h.holders.opList())
		}
		if names := mcpConfigNames(t, mcpConfigTempDir(h.dir)); len(names) != 0 {
			t.Fatalf("reattach wrote %v", names)
		}
		if _, _, ok := h.runner.ResolveMCPToken(token); !ok {
			t.Fatal("the reattached session's token no longer resolves")
		}
	})
	for name, change := range map[string]func(*testing.T, *StartSpec){
		"ephemeral":    func(t *testing.T, s *StartSpec) { s.Ephemeral, s.ephemeralStateDir = true, t.TempDir() },
		"web research": func(_ *testing.T, s *StartSpec) { s.WebResearchOnly = true },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newClaudeCarrierFixture(t, claudeCarrierSupported)
			spec := f.worker()
			spec.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + f.home, "USERPROFILE=" + f.home}
			change(t, &spec)
			got := f.launch(spec)
			if strings.Contains(strings.Join(got.argv, "\x00")+strings.Join(got.env, "\n"), claudeCarrierToken) {
				t.Fatal("an isolated helper received the token")
			}
			if len(f.probeCalls()) != 0 || f.log.String() != "" || mcpConfigExists(t, f.configDir()) {
				t.Fatalf("probes = %d, log = %q", len(f.probeCalls()), f.log.String())
			}
		})
	}
}

func TestClaudeCarrierFailClosedOnTempDirError(t *testing.T) {
	t.Parallel()
	for name, block := range map[string]func(*testing.T, string){
		"regular file": mustWriteTestFile,
		"symlink": func(t *testing.T, dir string) {
			if err := os.Symlink(t.TempDir(), dir); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("symlink needs privilege: %v", err)
				}
				t.Fatal(err)
			}
		},
		"permissive directory": func(t *testing.T, dir string) {
			if runtime.GOOS == "windows" {
				t.Skip("POSIX permission bits; the DACL form is in the windows test")
			}
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newClaudeCarrierFixture(t, claudeCarrierSupported)
			block(t, f.configDir())
			spec := f.worker()
			launched := false
			spec.MCPSession.Started = func([]string, int) { launched = true }
			proc, err := (ClaudeBackend{Command: f.command}).Start(context.Background(), spec)
			if proc != nil {
				_ = proc.Close()
			}
			if err == nil || proc != nil || launched {
				t.Fatalf("start did not fail closed: %v (launched %v)", err, launched)
			}
			if strings.Contains(err.Error()+f.log.String(), claudeCarrierToken) {
				t.Fatal("the failure carries the token")
			}
		})
	}
}

func claudeInitializeAnswer() []byte {
	return []byte(jsonLine(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": claudeCommandsAsk}}))
}

func TestClaudeCarrierLifecycleUnlink(t *testing.T) {
	t.Parallel()
	t.Run("worker system/init", func(t *testing.T) {
		t.Parallel()
		f := newClaudeCarrierFixture(t, claudeCarrierSupported)
		got := f.launch(f.worker())
		path := f.wantFile(got)
		// The stand-in writes no output, so the mapper is the test's alone.
		m := got.proc.mapper.(*claudeMapper)
		m.mapClaudeLine([]byte(initLine("sess-1", "default")), nopReplies{}, false, true)
		if !mcpConfigExists(t, path) {
			t.Fatal("a replayed init touched the file")
		}
		m.mapLine([]byte(initLine("sess-1", "default")), nopReplies{})
		if mcpConfigExists(t, path) {
			t.Fatal("system/init left the file")
		}
	})
	t.Run("start error", func(t *testing.T) {
		t.Parallel()
		f := newClaudeCarrierFixture(t, claudeCarrierSupported)
		spec := f.worker()
		spec.Cwd = filepath.Join(f.root, "missing")
		proc, err := (ClaudeBackend{Command: f.command}).Start(context.Background(), spec)
		if err == nil {
			_ = proc.Close()
			t.Fatal("a start in a missing directory succeeded")
		}
		// The directory shows the file was written before the spawn failed.
		if !mcpConfigExists(t, f.configDir()) || len(mcpConfigNames(t, f.configDir())) != 0 {
			t.Fatalf("after a failed start: %v (%v)", mcpConfigNames(t, f.configDir()), err)
		}
	})
	t.Run("close before init", func(t *testing.T) {
		t.Parallel()
		f := newClaudeCarrierFixture(t, claudeCarrierSupported)
		got := f.launch(f.worker())
		path := f.wantFile(got)
		if err := got.proc.Close(); err != nil {
			t.Fatal(err)
		}
		if mcpConfigExists(t, path) {
			t.Fatal("Close left the file")
		}
	})
	t.Run("child exit before init", func(t *testing.T) {
		t.Parallel()
		f := newClaudeCarrierFixture(t, claudeCarrierSupported)
		got := f.launch(f.worker())
		path := f.wantFile(got)
		_ = got.proc.child.(*execChild).stdin.Close()
		wstestutil.WaitSignal(t, "stand-in exit", got.proc.exited)
		// exited closes before the unlink; the closed event stream follows it.
		for range got.proc.Events() {
		}
		if mcpConfigExists(t, path) {
			t.Fatal("the child's exit left the file")
		}
	})
	t.Run("unlink error", func(t *testing.T) {
		t.Parallel()
		f := newClaudeCarrierFixture(t, claudeCarrierSupported)
		got := f.launch(f.lead())
		path := f.wantFile(got)
		handle := got.proc.mapper.(*claudeMapper).mcpConfig
		calls := 0
		handle.mu.Lock()
		handle.remove = func(path string) error {
			if calls++; calls <= 2 {
				return errors.New("synthetic transient error")
			}
			return os.Remove(path)
		}
		handle.mu.Unlock()
		got.proc.feed(claudeInitializeAnswer(), 0, false)
		got.proc.feed([]byte(initLine("sess-1", "auto")), 0, false)
		for len(got.proc.Events()) > 0 {
			if ev := <-got.proc.Events(); ev.Fatal != nil {
				t.Fatalf("an unlink error was fatal: %v", ev.Fatal)
			}
		}
		got.proc.feed([]byte(replyLine("u1", "still here")), 0, false)
		if len(got.proc.Events()) == 0 || isClosed(got.proc.exited) || !mcpConfigExists(t, path) {
			t.Fatal("the session did not keep running with its file")
		}
		log := f.log.String()
		if !strings.Contains(log, "(initialize)") || !strings.Contains(log, "(system_init)") ||
			!strings.Contains(log, filepath.Base(path)) || strings.Contains(log, claudeCarrierToken) {
			t.Fatalf("diagnostics = %q", log)
		}
		if err := got.proc.Close(); err != nil {
			t.Fatal(err)
		}
		if mcpConfigExists(t, path) {
			t.Fatal("Close did not retry the unlink")
		}
	})
	t.Run("detach before init", func(t *testing.T) {
		t.Parallel()
		h, _ := newClaudeCarrierLeadHarness(t, claudeCarrierSupported)
		h.holders.setControl("initialize", "synthetic refusal", "")
		id := h.lead(BackendClaude, LeadOptions{}).ID
		h.send(id, "one")
		holder := h.holder(id)
		path, _ := flagValue(h.holders.spawned(holder).Argv, "--mcp-config")
		h.runner.Close()
		if !mcpConfigExists(t, path) {
			t.Fatal("Detach removed the file")
		}
		h.holders.restart()
		h.startAt(codexSyntheticEndpoint)
		eventually(t, "the next runner's sweep", func() bool { return !mcpConfigExists(t, path) })
	})
}

func TestClaudeCarrierStartupOrphanSweepNoHolderAndConcurrentLaunch(t *testing.T) {
	t.Parallel()
	staleFile := func(t *testing.T, runnerDir string) string {
		t.Helper()
		dir := mcpConfigTempDir(runnerDir)
		if _, err := ensurePrivateMCPConfigDir(dir); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "mcp-cfg-stale001-aaaa.json")
		mustWriteTestFile(t, path)
		return path
	}
	t.Run("no holders", func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		h.opts.Holders = nil
		stale := staleFile(t, h.dir)
		h.start()
		if mcpConfigExists(t, stale) {
			t.Fatal("the no-holder start left a stale file")
		}
	})
	t.Run("launch during holder scan", func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		stale := staleFile(t, h.dir)
		entered, release := h.gateScan()
		defer release()
		h.start()
		wstestutil.WaitSignal(t, "the holder scan", entered)
		fresh, err := writePrivateMCPConfigFile(mcpConfigTempDir(h.dir), h.runner.instance, []byte("{}"), h.log)
		if err != nil {
			t.Fatal(err)
		}
		release()
		eventually(t, "the sweep after the scan", func() bool { return !mcpConfigExists(t, stale) })
		// Close joins the startup goroutine, so the sweep is complete.
		h.runner.Close()
		if !mcpConfigExists(t, fresh.path) {
			t.Fatal("the sweep removed the current instance's file")
		}
	})
}
