package wsagent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fsPipeKeys struct {
	*fakeKeys
	root, key, value, lastKey string
}

func (k *fsPipeKeys) Root(string) (string, bool) { return k.root, k.root != "" }
func (k *fsPipeKeys) GetOverride(key, item string) (string, bool) {
	if item != wsconfig.ItemFSPipeEnabled {
		return "", false
	}
	k.lastKey = key
	return k.value, key == k.key && k.value != ""
}

func setFSPipe(t *testing.T, cfg wsconfig.Options, scope wsconfig.Scope, value string) {
	t.Helper()
	r := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := r.Set(wsconfig.ItemFSPipeEnabled, value, wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
		t.Fatal(err)
	}
}

func TestFSPipeLiveConfig(t *testing.T) {
	cfg := testConfig(t)
	cfg.RepoRoot = wstestutil.CanonicalTempDir(t)
	keys := &fsPipeKeys{key: "trusted"}
	check := func(key string, enabled, failed bool) {
		t.Helper()
		got, err := ResolveFSPipeEnabled(cfg, keys, key)
		if got != enabled || (err != nil) != failed {
			t.Fatalf("enabled=%v error=%v, want %v/%v", got, err, enabled, failed)
		}
	}
	check("trusted", false, false)
	setFSPipe(t, cfg, wsconfig.ScopeGlobal, "true")
	check("trusted", true, false)
	setFSPipe(t, cfg, wsconfig.ScopeProject, "false")
	check("trusted", false, false)
	keys.value = "true"
	check("trusted", true, false)
	check("substituted", false, false)
	for _, value := range []string{"TRUE", "1", " true", "true ", "malformed"} {
		keys.value = value
		check("trusted", false, true)
	}
	keys.value = "false"
	check("trusted", false, false)
	keys.value = ""
	setFSPipe(t, cfg, wsconfig.ScopeProject, "true")
	check("trusted", true, false)
	setFSPipe(t, cfg, wsconfig.ScopeProject, "false")
	check("trusted", false, false)
	if err := os.WriteFile(filepath.Join(cfg.ConfigHome, "config.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(filepath.Join(cfg.ConfigHome, "config.json"))
	// Remove the higher-precedence project value so the broken global is read.
	r := wsconfig.NewResolver(cfg, nil, nil, nil)
	if err := r.Unset(wsconfig.ItemFSPipeEnabled, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeProject}); err != nil {
		t.Fatal(err)
	}
	check("trusted", false, true)
}

func TestFSPipeTrustedSessionConfig(t *testing.T) {
	cfg := testConfig(t)
	trustedRoot := wstestutil.CanonicalTempDir(t)
	cfg.RepoRoot, cfg.ProjectRoot = trustedRoot, trustedRoot
	setFSPipe(t, cfg, wsconfig.ScopeProject, "true")
	keys := &fsPipeKeys{fakeKeys: &fakeKeys{}, root: trustedRoot, key: "trusted"}
	cfg.ProjectRoot = wstestutil.CanonicalTempDir(t)
	c := &conv{r: &Runner{opts: Options{Config: cfg, Keys: keys}}, rec: Record{Root: cfg.ProjectRoot, WSKey: "trusted"}}
	if on, err := c.fsPipeEnabled(); err != nil || !on || keys.lastKey != "trusted" {
		t.Fatalf("trusted root/key not used: on=%v err=%v key=%q", on, err, keys.lastKey)
	}
	c.r.fixedProfile = &ResolvedProfile{}
	if on, err := c.fsPipeEnabled(); err != nil || on {
		t.Fatalf("fixed profile used ambient config: %v %v", on, err)
	}
}

func TestFSPipeProfileAndApprovals(t *testing.T) {
	agentBefore, safeBefore := slices.Clone(AgentWSTools), slices.Clone(ChildSafeWSTools)
	for _, tc := range []struct {
		name  string
		tools []string
		want  bool
	}{
		{"ordinary", AgentWSTools, true},
		{"explicit", []string{"do", FSPipeTool}, true},
		{"narrow", []string{"do", "fs.read"}, false},
		{"empty", nil, false},
		{"router", routerExploreTools, false},
		{"board", BoardExplorerWSTools, false},
		{"sidecar", BoardSidecarWSTools, false},
		{"private-board", boardSidecarPrivateWSTools, false},
		{"rig", RigStudioPreapprovedTools, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, enabled := range []bool{false, true} {
				p := Profile{WSTools: fsPipeWorkerTools(tc.tools, enabled, AgentWSTools)}
				want := enabled && tc.want
				if slices.Contains(p.WSTools, FSPipeTool) != want {
					t.Fatal("profile admission mismatch")
				}
				for _, cutover := range []bool{false, true} {
					for _, mode := range []wsflowmode.ModeID{wsflowmode.ModeWSFlow, wsflowmode.ModeVanilla} {
						spec := StartSpec{Profile: p, WSMCP: &MCPCommand{}, PermissionLevel: PermissionReadOnly, fsPipeEnabled: enabled, ExecCutover: cutover, FSCutover: cutover, parentWorkflowMode: mode}
						claude := slices.Contains(claudeAllowedRules(spec), claudeMCPToolName(ReservedMCPServer, FSPipeTool))
						codex := codexChildSafeTools(spec)[FSPipeTool] != nil
						if claude != want || codex != want {
							t.Fatalf("approval mismatch: Claude=%v Codex=%v want=%v", claude, codex, want)
						}
						if mode == wsflowmode.ModeVanilla {
							assertNoHiddenTools(t, childSafeWSToolsForStart(spec))
						}
					}
				}
			}
		})
	}
	if !slices.Equal(AgentWSTools, agentBefore) || !slices.Equal(ChildSafeWSTools, safeBefore) {
		t.Fatal("shared allowlists mutated")
	}
}

func TestFSPipeDisabledLaunchEquality(t *testing.T) {
	for _, tools := range [][]string{nil, AgentWSTools, BoardSidecarWSTools, routerExploreTools, {"do", "fs.read"}} {
		spec := StartSpec{Profile: Profile{Tools: []string{"Read"}, WSTools: tools}, WSMCP: &MCPCommand{}, PermissionLevel: PermissionReadOnly, MCPSession: &MCPSession{URL: "http://127.0.0.1:1/mcp"}}
		before, err := json.Marshal([]any{spec.Profile, workerAllowedToolsEnv(tools, ""), claudeAllowedRules(spec), codexThreadConfig(spec)})
		if err != nil {
			t.Fatal(err)
		}
		spec.Profile.WSTools = fsPipeWorkerTools(tools, false, AgentWSTools)
		after, err := json.Marshal([]any{spec.Profile, workerAllowedToolsEnv(spec.Profile.WSTools, ""), claudeAllowedRules(spec), codexThreadConfig(spec)})
		if err != nil || string(before) != string(after) {
			t.Fatalf("disabled bytes changed: %v", err)
		}
		if !slices.Equal(childSafeWSToolsForStart(spec), childSafeWSToolsForMode(spec.Profile, "")) {
			t.Fatal("disabled approvals changed")
		}
	}
}

func TestFSPipeCrossHarnessLaunch(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, BackendPiRPC, BackendAgy, BackendWerk} {
		t.Run(backend, func(t *testing.T) {
			h := newHarness(t, nil)
			h.runner.Close()
			reg := builtinRegistration(backend)
			reg.Backend, reg.ProcessKind, reg.crossHarnessRefusal = h.backend, ProcessExternal, ""
			h.config.Backends[backend] = reg
			h.endpoint = "http://127.0.0.1:1"
			h.config.lookPath = func(name string) (string, error) { return name, nil }
			var projected, catalog []string
			h.config.WorkerToolProjection = func(_, _, _ string, allowed []string, _ PermissionLevel, _ bool, _ WorkerToolExposure) (WorkerToolProjection, error) {
				projected = slices.Clone(allowed)
				return WorkerToolProjection{DirectTools: slices.Clone(allowed)}, nil
			}
			h.config.WorkerToolCatalog = func(_, _, _ string, allowed []string, _ PermissionLevel, _ bool) (string, error) {
				catalog = slices.Clone(allowed)
				return "", nil
			}
			h.start()
			st, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(backend), Root: h.root, Prompt: "probe", Parent: &leadParent, PermissionLevel: PermissionReadOnly, delegatedAuthority: true, Model: "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			spec := h.backend.waitProcStart(t, 0)
			baseline := fsPipeDefaultTools(backend)
			if !slices.Equal(spec.Profile.WSTools, baseline) {
				t.Fatal("disabled built-in launch changed")
			}
			c := h.runner.conv(st.ID)
			cfg := h.config.Config
			cfg.RepoRoot = h.root
			for i, enabled := range []bool{true, false, true} {
				setFSPipe(t, cfg, wsconfig.ScopeProject, map[bool]string{true: "true", false: "false"}[enabled])
				c.do(func() {
					c.stopProcess("")
					err = c.startWorker(c.record(), spec.Profile, false)
				})
				if err != nil {
					t.Fatal(err)
				}
				spec = h.backend.waitProcStart(t, i+1)
				want := fsPipeWorkerTools(baseline, enabled, baseline)
				if !slices.Equal(spec.Profile.WSTools, want) || !slices.Equal(projected, want) || !slices.Equal(catalog, want) || spec.WSMCP.Env[EnvAllowedTools] != strings.Join(want, ",") {
					t.Fatal("launch/projection/catalog/env disagree")
				}
				c.doT(t, func(failf func(string, ...any)) {
					if !reflect.DeepEqual(c.workerAllowedTools, want) || spec.fsPipeEnabled != enabled {
						failf("launch snapshot mismatch")
					}
				})
			}
			// A malformed live value must not block the next unrelated launch.
			keys := &fsPipeKeys{fakeKeys: h.keys, key: c.record().WSKey, value: "invalid"}
			c.do(func() {
				h.runner.opts.Keys = keys
				c.stopProcess("")
				err = c.startWorker(c.record(), spec.Profile, false)
			})
			if err != nil {
				t.Fatal(err)
			}
			spec = h.backend.waitProcStart(t, 4)
			if slices.Contains(spec.Profile.WSTools, FSPipeTool) || spec.fsPipeEnabled {
				t.Fatal("config failure widened admission")
			}
		})
	}
}

func TestFSPipeBuiltinLaunchBoundary(t *testing.T) {
	base := Record{Profile: AgentWorkerProfile(BackendClaude), Backend: BackendClaude, Parent: &leadParent, Root: wstestutil.CanonicalTempDir(t)}
	cfg := testConfig(t)
	c := &conv{r: &Runner{opts: Options{Config: cfg, Backends: map[string]BackendRegistration{BackendClaude: builtinRegistration(BackendClaude)}}}}
	before := slices.Clone(AgentWSTools)
	if got := c.fsPipeLaunchTools(base, AgentWSTools, true); !slices.Contains(got, FSPipeTool) {
		t.Fatal("builtin worker did not gain pipe")
	}
	for _, tools := range [][]string{nil, routerExploreTools, BoardExplorerWSTools, BoardSidecarWSTools, boardSidecarPrivateWSTools, RigStudioPreapprovedTools, {"do", "fs.read"}} {
		if got := c.fsPipeLaunchTools(base, tools, true); !slices.Equal(got, tools) {
			t.Fatal("restricted launch was widened")
		}
	}
	custom := base
	custom.Profile = "custom"
	if got := c.fsPipeLaunchTools(custom, AgentWSTools, true); !slices.Equal(got, AgentWSTools) {
		t.Fatal("custom profile copying default tools was widened")
	}
	for _, marker := range []string{PlaybookBoardExplorerMarker, PlaybookBoardSidecarMarker} {
		p := playbookProfile(Profile{WSTools: c.fsPipeLaunchTools(base, AgentWSTools, true)}, marker)
		if slices.Contains(p.WSTools, FSPipeTool) {
			t.Fatal("playbook narrowing was widened")
		}
	}
	// Even an override of the canonical builtin name with identical tools
	// remains a custom profile. Scope, identity and ceiling must all match.
	raw, err := json.Marshal(Profile{Backend: BackendClaude, WSTools: slices.Clone(AgentWSTools)})
	if err != nil {
		t.Fatal(err)
	}
	writeStructured(t, filepath.Join(cfg.ConfigHome, "config.json"), map[string]string{ProfilePrefix + base.Profile: string(raw)})
	if got := c.fsPipeLaunchTools(base, AgentWSTools, true); !slices.Equal(got, AgentWSTools) {
		t.Fatal("overridden builtin profile was widened")
	}
	if !slices.Equal(before, AgentWSTools) {
		t.Fatal("shared profile was mutated")
	}
}
