package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// workflowModeTestEnv builds a connection environment with isolated config
// and cache homes and no ambient hosted/worker identity.
func workflowModeTestEnv(t *testing.T, extra ...string) (env []string, configHome, cacheHome string) {
	t.Helper()
	configHome = filepath.Join(t.TempDir(), "config")
	cacheHome = filepath.Join(t.TempDir(), "cache")
	base := []string{
		"WS_CONFIG_HOME=" + configHome,
		"WS_CACHE_HOME=" + cacheHome,
		wsagent.EnvAgentSessionKey + "=",
		envHostedSession + "=",
		envHostedSessionKey + "=",
	}
	return parallelTestEnv(t, append(base, extra...)...), configHome, cacheHome
}

func setGlobalWorkflowMode(t *testing.T, env []string, configHome, cacheHome, mode string) {
	t.Helper()
	resolver := wsconfig.NewResolver(wsconfig.Options{ConfigHome: configHome, CacheHome: cacheHome, Env: env}, builtinConfigDefaults(), nil, nil)
	if err := resolver.Set(wsconfig.ItemWorkflowMode, mode, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
}

func wantMode(t *testing.T, s *Server, want wsflowmode.ModeID) {
	t.Helper()
	if got := s.workflowMode().ID; got != want {
		t.Fatalf("workflowMode() = %q, want %q", got, want)
	}
}

// TestWorkflowModeCaptureStandaloneResolvesOnce: a standalone server
// captures the scoped mode at construction (plain-folder fallback
// included), an explicit pin overrides verbatim, and a later config edit
// never changes a live connection.
func TestWorkflowModeCaptureStandaloneResolvesOnce(t *testing.T) {
	t.Parallel()
	env, configHome, cacheHome := workflowModeTestEnv(t)

	gitRoot := t.TempDir()
	initGit(t, gitRoot)
	plainRoot := t.TempDir()

	s := NewServerWithOptions(ServerOptions{Root: gitRoot, Version: "test", Env: env})
	defer s.Close()
	wantMode(t, s, wsflowmode.ModeWSFlow)

	plain := NewServerWithOptions(ServerOptions{Root: plainRoot, Version: "test", Env: env})
	defer plain.Close()
	wantMode(t, plain, wsflowmode.ModeVanilla)

	// An explicit trusted pin wins verbatim, with no plain-folder fallback.
	pinned := NewServerWithOptions(ServerOptions{Root: plainRoot, Version: "test", Env: env, WorkflowMode: wsflowmode.ModeWSFlow})
	defer pinned.Close()
	wantMode(t, pinned, wsflowmode.ModeWSFlow)

	// A relative root over a snapshot environment cannot be grounded in
	// the caller's cwd, so it never probes this process's directory.
	relative := captureWorkflowMode(ServerOptions{Root: ".", Env: env}, newProcEnv(env).get, env)
	if relative.ID != wsflowmode.ModeWSFlow {
		t.Fatalf("snapshot-env root \".\" captured %q, want wsflow default", relative.ID)
	}

	setGlobalWorkflowMode(t, env, configHome, cacheHome, "vanilla")
	wantMode(t, s, wsflowmode.ModeWSFlow) // immutable per connection

	configured := NewServerWithOptions(ServerOptions{Root: gitRoot, Version: "test", Env: env})
	defer configured.Close()
	wantMode(t, configured, wsflowmode.ModeVanilla)
}

// TestWorkflowModeCaptureHostedWorkerRenderDefaults: unpinned
// authenticated hosted, worker, and synthetic render connections always
// keep the wsflow default despite workspace config; only an explicit pin
// (opts.WorkflowMode / HostedRender.WorkflowMode) overrides.
func TestWorkflowModeCaptureHostedWorkerRenderDefaults(t *testing.T) {
	t.Parallel()
	env, configHome, cacheHome := workflowModeTestEnv(t)
	setGlobalWorkflowMode(t, env, configHome, cacheHome, "vanilla")
	root := t.TempDir() // plain folder: standalone capture would be vanilla

	hosted := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, Conversation: "conv-hosted"})
	defer hosted.Close()
	wantMode(t, hosted, wsflowmode.ModeWSFlow)

	workerEnv, _, _ := workflowModeTestEnv(t, wsagent.EnvAgentSessionKey+"=worker-key")
	worker := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: workerEnv})
	defer worker.Close()
	wantMode(t, worker, wsflowmode.ModeWSFlow)

	base := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	defer base.Close()
	key, err := base.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	rendered, release, err := hostedRenderServer(env, root, HostedRender{Harness: "claude"}, key)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	wantMode(t, rendered, wsflowmode.ModeWSFlow)

	pinnedRender, releasePinned, err := hostedRenderServer(env, root, HostedRender{Harness: "claude", WorkflowMode: wsflowmode.ModeVanilla}, key)
	if err != nil {
		t.Fatal(err)
	}
	defer releasePinned()
	wantMode(t, pinnedRender, wsflowmode.ModeVanilla)
}

// modeTestServer is a git-rooted server pinned to mode with a lead
// session, plus the sanitize alias table and call fallback.
func modeTestServer(t *testing.T, mode wsflowmode.ModeID) (*Server, string, string) {
	t.Helper()
	env, _, _ := workflowModeTestEnv(t)
	root := t.TempDir()
	initGit(t, root)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, WorkflowMode: mode})
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(toolCatalog))
	for _, meta := range toolCatalog {
		names = append(names, meta.Name)
	}
	aliases, err := buildToolAliasTable(wsagent.ToolNameSchemeSanitize, names)
	if err != nil {
		t.Fatal(err)
	}
	s.descriptor = connectionDescriptor{aliases: aliases, callFallback: true}
	s.descriptorResolved = true
	return s, key, root
}

// hiddenSWTools derives the gated inventory from the live tool list: every
// current software-workflow tool (31, review.receipt included) and every
// future namespace addition the predicate covers.
func hiddenSWTools(t *testing.T) []string {
	t.Helper()
	spec, ok := wsflowmode.Get(wsflowmode.ModeVanilla)
	if !ok {
		t.Fatal("vanilla spec missing")
	}
	var hidden []string
	for _, tool := range tools() {
		if name, _ := tool["name"].(string); spec.HidesTool(name) {
			hidden = append(hidden, name)
		}
	}
	if len(hidden) != 31 {
		t.Fatalf("vanilla hides %d current tools, want the verified 31: %v", len(hidden), hidden)
	}
	found := false
	for _, name := range hidden {
		if name == "review.receipt" {
			found = true
		}
	}
	if !found {
		t.Fatal("review.receipt missing from the hidden inventory")
	}
	return hidden
}

func assertModeRefusal(t *testing.T, text string) {
	t.Helper()
	if !strings.Contains(text, "unavailable in vanilla mode") || !strings.Contains(text, "workflow.mode") {
		t.Fatalf("refusal = %q, want the actionable vanilla-mode message", text)
	}
}

// TestWorkflowModeEnforcementAllSurfaces: vanilla hides every SW tool from
// tools/list, the ws/do catalog and ws/doc, and refuses direct, aliased,
// ws/do static/runtime, and ws/call dispatch before any handler runs.
func TestWorkflowModeEnforcementAllSurfaces(t *testing.T) {
	t.Parallel()
	s, key, _ := modeTestServer(t, wsflowmode.ModeVanilla)
	hidden := hiddenSWTools(t)
	entry, found := s.lookupSession(key)
	if !found {
		t.Fatal("lead session not found")
	}

	listed := listedToolNames(t, s)
	catalog := discoveryToolNames(s.codeModeDiscoveryTools(key, entry, true))
	ck, sk := s.codeModeCapabilityKeys(key, entry, true)
	if ck.WorkflowMode != string(wsflowmode.ModeVanilla) || sk.WorkflowMode != string(wsflowmode.ModeVanilla) {
		t.Fatalf("catalog keys carry %q/%q, want canonical vanilla in both", ck.WorkflowMode, sk.WorkflowMode)
	}
	codeVisible := discoveryToolNames(s.codeModeVisibleTools(key, entry, true, ck, sk))
	for _, name := range hidden {
		alias := strings.ReplaceAll(name, ".", "_")
		if listed[name] || listed[alias] {
			t.Errorf("tools/list advertises hidden %s", name)
		}
		if catalog[name] || catalog[alias] || codeVisible[name] || codeVisible[alias] {
			t.Errorf("code catalog advertises hidden %s", name)
		}
	}
	if !codeVisible["doc"] {
		t.Fatal("non-SW ws/do surface lost in vanilla")
	}

	// ws/doc overview and explicit detail stay inside the mode.
	doc := s.handleDoc(nil, map[string]any{"tool": "git.status"}, key, entry, true)
	assertModeRefusal(t, doResponseText(doc))

	// Direct dispatch, canonical and flattened alias spellings.
	for _, name := range []string{"git.status", "git_status", "review.receipt"} {
		raw := keyedCall(t, s, 1, key, name, map[string]any{})
		assertModeRefusal(t, toolText(t, raw))
	}

	// ws/do static preflight refuses the whole script before execution.
	resp := runDo(t, s, key, `ws.git.status({}); return 1;`)
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "static validation failed") {
		t.Fatalf("ws/do static refusal = %q", doResponseText(resp))
	}
	assertModeRefusal(t, doResponseText(resp))

	// ws/do runtime gate (the dispatch invokeDoTool uses), independent of
	// the static pass.
	dynamic := s.callToolInternal(context.Background(), doRequest(json.RawMessage("1"), "git.status", map[string]any{"session_key": key}, nil),
		dispatchOptions{doInner: true, suppressPiggyback: true})
	if !responseIsError(dynamic) {
		t.Fatalf("ws/do runtime admitted a hidden tool: %+v", dynamic)
	}
	assertModeRefusal(t, doResponseText(dynamic))

	// ws/call refuses both the executing target and schema-only inspection.
	for _, args := range []map[string]any{
		{"tool": "git.status", "arguments": map[string]any{}},
		{"tool": "git_status"},
	} {
		raw := callToolOnce(t, s, 2, "call", args)
		assertModeRefusal(t, toolText(t, raw))
	}
}

// TestWorkflowModeWSFlowSurfacesUnchanged: the default mode lists and
// dispatches the SW inventory exactly as before (legacy bytes preserved).
func TestWorkflowModeWSFlowSurfacesUnchanged(t *testing.T) {
	t.Parallel()
	s, key, _ := modeTestServer(t, wsflowmode.ModeWSFlow)
	listed := listedToolNames(t, s)
	for _, name := range hiddenSWTools(t) {
		if name == "git.search" {
			continue // allowlist-hidden outside tracker support, mode or not
		}
		if !listed[strings.ReplaceAll(name, ".", "_")] && !listed[name] {
			t.Errorf("wsflow tools/list lost %s", name)
		}
	}
	raw := keyedCall(t, s, 3, key, "git_status", map[string]any{})
	if strings.Contains(toolText(t, raw), "vanilla mode") {
		t.Fatalf("wsflow dispatch refused by mode gate: %s", toolText(t, raw))
	}
}
