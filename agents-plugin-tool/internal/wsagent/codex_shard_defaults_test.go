package wsagent

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// codexDefaultsKeyStore is a KeyStore that also answers the two optional
// rolloutResolver lookups: the runner-root mapping for a session key and
// session-scope overrides. It records every consultation so a test can prove
// the per-holder Codex launch decision never reads a session override.
type codexDefaultsKeyStore struct {
	sessionValue string
	sessionReads atomic.Int32

	root      string
	rootFound bool
	rootReads atomic.Int32

	lastRootKey string
}

func (s *codexDefaultsKeyStore) Mint(string) (string, error) { return "key", nil }

func (s *codexDefaultsKeyStore) Ensure(string, string) error { return nil }

func (s *codexDefaultsKeyStore) Root(key string) (string, bool) {
	s.rootReads.Add(1)
	s.lastRootKey = key
	return s.root, s.rootFound
}

func (s *codexDefaultsKeyStore) GetOverride(string, string) (string, bool) {
	s.sessionReads.Add(1)
	if s.sessionValue == "" {
		return "", false
	}
	return s.sessionValue, true
}

// codexDefaultsFixture is one isolated runner/config holder: fresh global,
// project (cache) and repo config homes, a key store that conflicts on every
// optional lookup, and logs captured instead of discarded.
type codexDefaultsFixture struct {
	cfg    wsconfig.Options
	keys   *codexDefaultsKeyStore
	log    *bytes.Buffer
	runner *Runner
	conv   *conv
	rec    Record
}

func newCodexDefaultsFixture(t *testing.T) *codexDefaultsFixture {
	t.Helper()
	repoRoot := t.TempDir()
	cfg := wsconfig.Options{ConfigHome: t.TempDir(), CacheHome: t.TempDir(), RepoRoot: repoRoot}
	keys := &codexDefaultsKeyStore{}
	logBuf := &bytes.Buffer{}
	rec := Record{
		ReplyID: "agent-codex-defaults",
		Backend: BackendCodex,
		Root:    repoRoot,
		WSKey:   "wskey-codex-defaults",
	}
	runner := &Runner{opts: Options{
		Config: cfg,
		Keys:   keys,
		Log:    logBuf,
		Backends: map[string]BackendRegistration{
			BackendCodex: {},
			BackendClaude: {Lifecycle: LifecyclePolicy{ExecOptIn: ExecOptIn{
				Key:   wsconfig.ItemClaudeExecCutoverEnabled,
				Label: "Claude",
			}}},
		},
	}}
	return &codexDefaultsFixture{
		cfg:    cfg,
		keys:   keys,
		log:    logBuf,
		runner: runner,
		conv:   &conv{r: runner, rec: rec},
		rec:    rec,
	}
}

// setAt stores one override at one explicit scope under root's project/repo
// anchor, through a plain resolver (no builtin floor), so the fixture's files
// are the only file-scope input rolloutResolver can resolve.
func (f *codexDefaultsFixture) setAt(t *testing.T, root string, scope wsconfig.Scope, key, value string) {
	t.Helper()
	opts := f.cfg
	opts.RepoRoot = root
	resolver := wsconfig.NewResolver(opts, nil, nil, nil)
	if err := resolver.Set(key, value, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
		t.Fatalf("set %s=%q at %s under %s: %v", key, value, scope, root, err)
	}
}

func (f *codexDefaultsFixture) setCodex(t *testing.T, scope wsconfig.Scope, value string) {
	t.Helper()
	f.setAt(t, f.rec.Root, scope, wsconfig.ItemCodexAppServerMultiplexer, value)
}

func (f *codexDefaultsFixture) setGlobal(t *testing.T, key, value string) {
	t.Helper()
	f.setAt(t, f.rec.Root, wsconfig.ScopeGlobal, key, value)
}

// configure runs the real CodexBackend.configureShard launch decision and
// reports the holder flag it settles.
func (f *codexDefaultsFixture) configureHolder(t *testing.T) *holderChild {
	t.Helper()
	h := &holderChild{}
	(CodexBackend{}).configureShard(f.conv, StartSpec{Holder: h, Root: f.rec.Root})
	return h
}

func (f *codexDefaultsFixture) configure(t *testing.T) bool {
	t.Helper()
	return f.configureHolder(t).shardEnabled
}

// resolve reads the multiplexer switch through the same resolver a launch
// uses, with configureShard's empty session key.
func (f *codexDefaultsFixture) resolve() (bool, wsconfig.Scope, error) {
	resolver := f.conv.rolloutResolver(f.rec)
	return resolver.GetBool("", wsconfig.ItemCodexAppServerMultiplexer)
}

func (f *codexDefaultsFixture) wantResolve(t *testing.T, enabled bool, scope wsconfig.Scope) {
	t.Helper()
	got, gotScope, err := f.resolve()
	if err != nil || got != enabled || gotScope != scope {
		t.Fatalf("resolver = %v/%s/%v, want %v/%s/nil", got, gotScope, err, enabled, scope)
	}
}

func (f *codexDefaultsFixture) wantSessionReadsZero(t *testing.T) {
	t.Helper()
	if n := f.keys.sessionReads.Load(); n != 0 {
		t.Fatalf("session override reads = %d, want 0: the per-holder launch decision excludes session scope", n)
	}
}

func TestCodexShardDefaultsUnsetEnablesRuntimeAndBuiltinScope(t *testing.T) {
	f := newCodexDefaultsFixture(t)
	if !f.configure(t) {
		t.Fatal("unset multiplexer: configureShard left the shard disabled, want enabled by the builtin default")
	}
	f.wantResolve(t, true, wsconfig.ScopeBuiltin)
	if f.log.Len() != 0 {
		t.Fatalf("unset multiplexer logged %q, want silence", f.log.String())
	}
	f.wantSessionReadsZero(t)
}

func TestCodexShardDefaultsExplicitFalseEachScope(t *testing.T) {
	for _, scope := range []wsconfig.Scope{wsconfig.ScopeProject, wsconfig.ScopeRepo, wsconfig.ScopeGlobal} {
		t.Run(string(scope), func(t *testing.T) {
			f := newCodexDefaultsFixture(t)
			f.setCodex(t, scope, "false")
			if f.configure(t) {
				t.Fatalf("explicit false at %s: configureShard enabled the shard", scope)
			}
			f.wantResolve(t, false, scope)
			f.wantSessionReadsZero(t)
		})
	}
}

// Precedence is project > repo > global > builtin, with a conflicting session
// override planted in every row: it must be ignored (and never even read).
func TestCodexShardDefaultsPrecedenceProjectRepoGlobalBuiltin(t *testing.T) {
	for _, tc := range []struct {
		name      string
		project   string
		repo      string
		global    string
		want      bool
		wantScope wsconfig.Scope
	}{
		{name: "builtin only", want: true, wantScope: wsconfig.ScopeBuiltin},
		{name: "global false", global: "false", want: false, wantScope: wsconfig.ScopeGlobal},
		{name: "repo false over global true", repo: "false", global: "true", want: false, wantScope: wsconfig.ScopeRepo},
		{name: "repo true over global false", repo: "true", global: "false", want: true, wantScope: wsconfig.ScopeRepo},
		{name: "project true over repo and global false", project: "true", repo: "false", global: "false", want: true, wantScope: wsconfig.ScopeProject},
		{name: "project false over repo and global true", project: "false", repo: "true", global: "true", want: false, wantScope: wsconfig.ScopeProject},
		{name: "project false over global true", project: "false", global: "true", want: false, wantScope: wsconfig.ScopeProject},
		{name: "repo false over global true with project unset", repo: "false", global: "true", want: false, wantScope: wsconfig.ScopeRepo},
		{name: "project true over global false with repo unset", project: "true", global: "false", want: true, wantScope: wsconfig.ScopeProject},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexDefaultsFixture(t)
			// Plant the losing session value: opposite of the expected winner.
			f.keys.sessionValue = "true"
			if tc.want {
				f.keys.sessionValue = "false"
			}
			if tc.project != "" {
				f.setCodex(t, wsconfig.ScopeProject, tc.project)
			}
			if tc.repo != "" {
				f.setCodex(t, wsconfig.ScopeRepo, tc.repo)
			}
			if tc.global != "" {
				f.setCodex(t, wsconfig.ScopeGlobal, tc.global)
			}
			if got := f.configure(t); got != tc.want {
				t.Fatalf("configureShard = %v, want %v", got, tc.want)
			}
			f.wantResolve(t, tc.want, tc.wantScope)
			f.wantSessionReadsZero(t)
		})
	}
}

func TestCodexShardDefaultsSessionOverrideIgnoredZeroReads(t *testing.T) {
	t.Run("session false with unset files", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.keys.sessionValue = "false"
		if !f.configure(t) {
			t.Fatal("session false overrode the builtin default")
		}
		f.wantResolve(t, true, wsconfig.ScopeBuiltin)
		f.wantSessionReadsZero(t)
	})
	t.Run("session true with global false", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.keys.sessionValue = "true"
		f.setCodex(t, wsconfig.ScopeGlobal, "false")
		if f.configure(t) {
			t.Fatal("session true overrode the explicit global false")
		}
		f.wantResolve(t, false, wsconfig.ScopeGlobal)
		f.wantSessionReadsZero(t)
	})
	t.Run("session false with project true", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.keys.sessionValue = "false"
		f.setCodex(t, wsconfig.ScopeProject, "true")
		if !f.configure(t) {
			t.Fatal("session false overrode the explicit project true")
		}
		f.wantResolve(t, true, wsconfig.ScopeProject)
		f.wantSessionReadsZero(t)
	})
}

// rolloutResolver anchors project/repo scope at the runner root the key store
// maps the session key to, not at Record.Root. Both directions are planted.
func TestCodexShardDefaultsAlternateRootMapping(t *testing.T) {
	t.Run("mapped root disables though record root enables", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		runnerRoot := t.TempDir()
		f.setCodex(t, wsconfig.ScopeProject, "true")
		f.setCodex(t, wsconfig.ScopeRepo, "true")
		f.setAt(t, runnerRoot, wsconfig.ScopeRepo, wsconfig.ItemCodexAppServerMultiplexer, "false")
		f.keys.root, f.keys.rootFound = runnerRoot, true
		if f.configure(t) {
			t.Fatal("launch read the record root instead of the mapped runner root")
		}
		f.wantResolve(t, false, wsconfig.ScopeRepo)
		if f.keys.rootReads.Load() == 0 || f.keys.lastRootKey != f.rec.WSKey {
			t.Fatalf("root mapping not consulted for the record session key (last=%q)", f.keys.lastRootKey)
		}
	})
	t.Run("mapped root enables though record root disables", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		runnerRoot := t.TempDir()
		f.setCodex(t, wsconfig.ScopeProject, "false")
		f.setCodex(t, wsconfig.ScopeRepo, "false")
		f.setAt(t, runnerRoot, wsconfig.ScopeRepo, wsconfig.ItemCodexAppServerMultiplexer, "true")
		f.keys.root, f.keys.rootFound = runnerRoot, true
		if !f.configure(t) {
			t.Fatal("launch read the record root instead of the mapped runner root")
		}
		// ScopeRepo proves the mapped root's repo file won, not the builtin.
		f.wantResolve(t, true, wsconfig.ScopeRepo)
	})
	t.Run("unmapped key falls back to the record root", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.setCodex(t, wsconfig.ScopeRepo, "false")
		if f.configure(t) {
			t.Fatal("unmapped session key did not resolve at the record root")
		}
		f.wantResolve(t, false, wsconfig.ScopeRepo)
		if f.keys.rootReads.Load() == 0 {
			t.Fatal("root mapping was never consulted")
		}
	})
}

func writeCodexDefaultsRaw(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
}

// A malformed file at any layer the walk reaches is a read error: GetBool
// fails closed (false) and configureShard logs the key against the agent.
// Higher layers that carry a value do not rescue a malformed lower walk stop.
func TestCodexShardDefaultsMalformedConfigFailsClosedAndLogs(t *testing.T) {
	wantLog := func(t *testing.T, f *codexDefaultsFixture) {
		t.Helper()
		log := f.log.String()
		if !strings.Contains(log, "agent "+f.rec.ReplyID+":") || !strings.Contains(log, wsconfig.ItemCodexAppServerMultiplexer) {
			t.Fatalf("fail-closed log = %q, want the agent and the multiplexer key", log)
		}
		if enabled, _, err := f.resolve(); enabled || err == nil {
			t.Fatalf("resolver = %v/%v, want false with a read error", enabled, err)
		}
	}
	t.Run("malformed global", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		path, err := wsconfig.GlobalPath(f.cfg)
		if err != nil {
			t.Fatal(err)
		}
		writeCodexDefaultsRaw(t, path, "{")
		probes := 0
		f.runner.shardVersions.probe = func(context.Context, []string, []string, string) string {
			probes++
			return "codex-cli 0.178.0"
		}
		h := f.configureHolder(t)
		if h.shardEnabled {
			t.Fatal("malformed global config enabled the shard")
		}
		cmd := exec.Command(fakeCodexCommand(t), "app-server")
		release, err := prepareCodexShard(context.Background(), StartSpec{Root: f.rec.Root, Holder: h, MCPSession: &MCPSession{Token: "private"}}, cmd, fakeCodexCommand(t))
		if release != nil || err != nil || h.shardKey != nil || probes != 0 {
			t.Fatalf("disabled launch after malformed config: release=%v err=%v shardKey=%v probes=%d, want no shared launch and no version probe", release != nil, err, h.shardKey, probes)
		}
		wantLog(t, f)
	})
	t.Run("malformed project over valid repo and global true", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.setCodex(t, wsconfig.ScopeRepo, "true")
		f.setCodex(t, wsconfig.ScopeGlobal, "true")
		path, err := wsconfig.Path(f.cfg)
		if err != nil {
			t.Fatal(err)
		}
		writeCodexDefaultsRaw(t, path, "{")
		if f.configure(t) {
			t.Fatal("malformed project config enabled the shard")
		}
		wantLog(t, f)
	})
	t.Run("malformed repo over valid global true", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.setCodex(t, wsconfig.ScopeGlobal, "true")
		path, ok := wsconfig.RepoPath(f.cfg)
		if !ok {
			t.Fatal("no repo config path for the fixture root")
		}
		writeCodexDefaultsRaw(t, path, "{")
		if f.configure(t) {
			t.Fatal("malformed repo config enabled the shard")
		}
		wantLog(t, f)
	})
}

// GetBool reads exactly "true" as on; every other stored string, including an
// empty tombstone, resolves off at its own scope with no read error to log.
func TestCodexShardDefaultsInvalidBoolValueFailsClosed(t *testing.T) {
	for _, value := range []string{"yes", "1", "True", "TRUE", "on", ""} {
		t.Run("value="+value, func(t *testing.T) {
			f := newCodexDefaultsFixture(t)
			path, err := wsconfig.Path(f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			writeOverrides(t, path, map[string]string{wsconfig.ItemCodexAppServerMultiplexer: value})
			if f.configure(t) {
				t.Fatalf("stored value %q enabled the shard", value)
			}
			f.wantResolve(t, false, wsconfig.ScopeProject)
			if f.log.Len() != 0 {
				t.Fatalf("invalid value logged %q, want silence (no read error)", f.log.String())
			}
		})
	}
}

// The unset-enabled path still passes through the >= 0.177.1 version gate in
// prepareCodexShard: exactly the minimum admits a shared launch, below it
// stays dedicated, above it admits again. The version probe is stubbed and
// the candidate binary is a written fixture file, so no real codex spawns.
func TestCodexShardDefaultsUnsetPassesVersionGateToSharedLaunch(t *testing.T) {
	f := newCodexDefaultsFixture(t)
	f.keys.sessionValue = "false"
	host := newShardFakeHolders(t)
	t.Cleanup(host.drain)
	home := t.TempDir()
	exe := filepath.Join(t.TempDir(), "fixture.exe")
	if err := os.WriteFile(exe, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	version := "codex-cli 0.177.1"
	probes := 0
	f.runner.shardVersions.probe = func(context.Context, []string, []string, string) string {
		probes++
		return version
	}
	launch := func(wantSharded bool) {
		t.Helper()
		h := &holderChild{host: host}
		spec := StartSpec{Root: f.rec.Root, Holder: h, AccountConfigDir: home, MCPSession: &MCPSession{Token: "private"}}
		(CodexBackend{}).configureShard(f.conv, spec)
		if !h.shardEnabled {
			t.Fatal("unset multiplexer did not enable the shard for the version-gate launch")
		}
		cmd := exec.Command(exe, "app-server")
		cmd.Env = codexEnv(spec)
		release, err := prepareCodexShard(context.Background(), spec, cmd, exe)
		if release != nil {
			release()
		}
		if err != nil {
			t.Fatalf("prepareCodexShard: %v", err)
		}
		if (h.shardKey != nil) != wantSharded {
			t.Fatalf("sharded = %v, want %v (version %q)", h.shardKey != nil, wantSharded, version)
		}
	}
	launch(true)
	if probes != 1 {
		t.Fatalf("probes = %d after the minimum-version launch, want 1", probes)
	}
	if err := os.WriteFile(exe, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	version = "codex-cli 0.177.0"
	launch(false)
	if err := os.WriteFile(exe, []byte("v2 replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	version = "codex-cli 0.178.0"
	launch(true)
	if probes != 3 {
		t.Fatalf("probes = %d, want 3 (one per binary identity)", probes)
	}
	f.wantSessionReadsZero(t)
}

// The additive builtin lives in the shared rolloutResolver, so its blast
// radius is the contract under test here: exec (plain prefix and the gated
// empty-prefix opt-in path), fs, quota and the worker supervisor must keep
// resolving exactly their own keys, unset or explicit, while the Codex
// multiplexer key itself is present only under its own name.
func TestCodexShardDefaultsDoNotAlterOtherRolloutKeys(t *testing.T) {
	defaultPolicy := SupervisorPolicy{
		Enabled:  wsconfig.DefaultWorkerSupervisorEnabled,
		Cooldown: time.Duration(wsconfig.DefaultWorkerSupervisorCooldownMinutes) * time.Minute,
		AlertCap: wsconfig.DefaultWorkerSupervisorAlertCap,
	}
	policy := func(f *codexDefaultsFixture, harness string) SupervisorPolicy {
		resolver := f.conv.rolloutResolver(f.rec)
		return ConfigSupervisorPolicy(&resolver, harness, f.rec)
	}
	wantDefaults := func(t *testing.T, f *codexDefaultsFixture) {
		t.Helper()
		codexRec := f.rec
		claudeRec := f.rec
		claudeRec.Backend = BackendClaude
		if on, why := f.conv.execRolloutOn(codexRec); !on {
			t.Fatalf("exec rollout (codex) off: %s", why)
		}
		if on, why := f.conv.execRolloutOn(claudeRec); !on {
			t.Fatalf("exec rollout (claude, gated) off: %s", why)
		}
		if !f.conv.fsRolloutOn(codexRec) || !f.conv.fsRolloutOn(claudeRec) {
			t.Fatal("fs rollout off by default")
		}
		if got := f.conv.quotaContinuationMode(codexRec); got != "off" {
			t.Fatalf("quota mode = %q, want off", got)
		}
		if got := policy(f, BackendCodex); got != defaultPolicy {
			t.Fatalf("supervisor policy = %+v, want default %+v", got, defaultPolicy)
		}
	}
	wantMuxOn := func(t *testing.T, f *codexDefaultsFixture) {
		t.Helper()
		if !f.configure(t) {
			t.Fatal("multiplexer left the unset-enabled default while another rollout key moved")
		}
	}

	t.Run("unset", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		wantDefaults(t, f)
		wantMuxOn(t, f)
		resolver := f.conv.rolloutResolver(f.rec)
		execScalars, err := resolver.ListScalars("", wsconfig.ItemExecNativeToolRemoval)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range execScalars {
			if s.Key == wsconfig.ItemCodexAppServerMultiplexer {
				t.Fatal("exec-prefixed listing leaked the multiplexer key")
			}
		}
		// The empty-prefix listing (the gated exec path) does carry the
		// builtin multiplexer winner, which is exactly why that caller
		// filters by key; no other rollout family may appear there unset.
		all, err := resolver.ListScalars("", "")
		if err != nil {
			t.Fatal(err)
		}
		foundMux := false
		for _, s := range all {
			if s.Key == wsconfig.ItemCodexAppServerMultiplexer {
				foundMux = true
				if s.Value != "true" || s.Scope != wsconfig.ScopeBuiltin {
					t.Fatalf("empty-prefix multiplexer winner = %+v, want true/builtin", s)
				}
			}
			for _, prefix := range []string{
				wsconfig.ItemExecNativeToolRemoval,
				wsconfig.ItemFSNativeToolRemoval,
				wsconfig.ItemAgentQuotaContinuation,
				wsconfig.ItemAgentWorkerSupervisor,
			} {
				if strings.HasPrefix(s.Key, prefix) {
					t.Fatalf("empty-prefix listing carried unset rollout key %q", s.Key)
				}
			}
		}
		if !foundMux {
			t.Fatal("empty-prefix listing lacked the builtin multiplexer winner; noninterference would be vacuous")
		}
	})
	t.Run("multiplexer explicit false leaves other keys at their defaults", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.setGlobal(t, wsconfig.ItemCodexAppServerMultiplexer, "false")
		if f.configure(t) {
			t.Fatal("explicit global false did not disable the multiplexer")
		}
		wantDefaults(t, f)
		resolver := f.conv.rolloutResolver(f.rec)
		execScalars, err := resolver.ListScalars("", wsconfig.ItemExecNativeToolRemoval)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range execScalars {
			if s.Key == wsconfig.ItemCodexAppServerMultiplexer {
				t.Fatal("exec-prefixed listing leaked the multiplexer key")
			}
		}
	})
	t.Run("exec bucket off", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.setGlobal(t, wsconfig.ItemExecNativeToolRemoval+"."+BackendCodex, "off")
		codexRec := f.rec
		if on, why := f.conv.execRolloutOn(codexRec); on || !strings.Contains(why, wsconfig.ItemExecNativeToolRemoval) {
			t.Fatalf("exec rollout = %v/%q, want off naming the exec key", on, why)
		}
		claudeRec := f.rec
		claudeRec.Backend = BackendClaude
		if on, why := f.conv.execRolloutOn(claudeRec); !on {
			t.Fatalf("codex exec bucket gated claude: %s", why)
		}
		if !f.conv.fsRolloutOn(codexRec) {
			t.Fatal("exec bucket off disabled the fs rollout")
		}
		if got := f.conv.quotaContinuationMode(codexRec); got != "off" {
			t.Fatalf("quota mode = %q, want off", got)
		}
		if got := policy(f, BackendCodex); got != defaultPolicy {
			t.Fatalf("supervisor policy = %+v, want default %+v", got, defaultPolicy)
		}
		wantMuxOn(t, f)
	})
	t.Run("claude opt-in off", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.setGlobal(t, wsconfig.ItemClaudeExecCutoverEnabled, "false")
		claudeRec := f.rec
		claudeRec.Backend = BackendClaude
		if on, why := f.conv.execRolloutOn(claudeRec); on || !strings.Contains(why, wsconfig.ItemClaudeExecCutoverEnabled) {
			t.Fatalf("gated exec rollout = %v/%q, want off naming the opt-in key", on, why)
		}
		if on, why := f.conv.execRolloutOn(f.rec); !on {
			t.Fatalf("claude opt-in gated codex exec: %s", why)
		}
		if !f.conv.fsRolloutOn(f.rec) {
			t.Fatal("claude opt-in off disabled the fs rollout")
		}
		wantMuxOn(t, f)
	})
	t.Run("fs bucket off", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.setGlobal(t, wsconfig.ItemFSNativeToolRemoval+"."+BackendCodex, "off")
		if f.conv.fsRolloutOn(f.rec) {
			t.Fatal("fs bucket off did not disable the fs rollout for codex")
		}
		claudeRec := f.rec
		claudeRec.Backend = BackendClaude
		if !f.conv.fsRolloutOn(claudeRec) {
			t.Fatal("codex fs bucket disabled the claude fs rollout")
		}
		if on, why := f.conv.execRolloutOn(f.rec); !on {
			t.Fatalf("fs bucket off disabled the exec rollout: %s", why)
		}
		if got := policy(f, BackendCodex); got != defaultPolicy {
			t.Fatalf("supervisor policy = %+v, want default %+v", got, defaultPolicy)
		}
		wantMuxOn(t, f)
	})
	t.Run("quota auto", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.setGlobal(t, wsconfig.ItemAgentQuotaContinuation+"."+BackendCodex, "auto")
		if got := f.conv.quotaContinuationMode(f.rec); got != "auto" {
			t.Fatalf("quota mode = %q, want auto", got)
		}
		claudeRec := f.rec
		claudeRec.Backend = BackendClaude
		if got := f.conv.quotaContinuationMode(claudeRec); got != "off" {
			t.Fatalf("codex quota bucket leaked to claude: %q", got)
		}
		if on, why := f.conv.execRolloutOn(f.rec); !on {
			t.Fatalf("quota auto disabled the exec rollout: %s", why)
		}
		if !f.conv.fsRolloutOn(f.rec) {
			t.Fatal("quota auto disabled the fs rollout")
		}
		wantMuxOn(t, f)
	})
	t.Run("supervisor enabled for codex", func(t *testing.T) {
		f := newCodexDefaultsFixture(t)
		f.setGlobal(t, wsconfig.ItemAgentWorkerSupervisor+"."+BackendCodex, "true")
		f.setGlobal(t, wsconfig.ItemAgentWorkerSupervisorCooldownMinutes, "20")
		f.setGlobal(t, wsconfig.ItemAgentWorkerSupervisorAlertCap, "2")
		want := SupervisorPolicy{Enabled: true, Cooldown: 20 * time.Minute, AlertCap: 2}
		if got := policy(f, BackendCodex); got != want {
			t.Fatalf("supervisor policy = %+v, want %+v", got, want)
		}
		// The cooldown and alert-cap guardrails are bare keys, so they apply
		// to every harness; only the enable bucket is per-harness, and the
		// codex bucket must not enable claude.
		wantClaude := SupervisorPolicy{Enabled: false, Cooldown: 20 * time.Minute, AlertCap: 2}
		if got := policy(f, BackendClaude); got != wantClaude {
			t.Fatalf("codex supervisor bucket leaked to claude: %+v, want %+v", got, wantClaude)
		}
		if on, why := f.conv.execRolloutOn(f.rec); !on {
			t.Fatalf("supervisor on disabled the exec rollout: %s", why)
		}
		if !f.conv.fsRolloutOn(f.rec) {
			t.Fatal("supervisor on disabled the fs rollout")
		}
		if got := f.conv.quotaContinuationMode(f.rec); got != "off" {
			t.Fatalf("quota mode = %q, want off", got)
		}
		wantMuxOn(t, f)
	})
}
