package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsmailbox"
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
	relative := NewServerWithOptions(ServerOptions{Root: ".", Version: "test", Env: env})
	defer relative.Close()
	wantMode(t, relative, wsflowmode.ModeWSFlow)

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

// vanillaBaselineSWTools is the single verified baseline inventory for
// vanilla mode (ticket 261218-feat-vanilla-mode-tool-hiding-slim-manual-and-context,
// decision (5565)): the 30 SW tools verified on the pre-receipt golden.
// It is a required subset, never a frozen count or exact set — names are
// listed only so a baseline tool cannot silently drop out of the gated
// inventory, while tools later added to the gated namespaces (e.g.
// review.receipt, present on the current golden and exercised across
// every surface via the golden-derived gated set) and any future
// non-gated additions must not break these tests. Do not duplicate this
// list in other test files; derive the actual gated inventory from
// tools_golden.json instead (see workflow_mode_tools_test.go).
var vanillaBaselineSWTools = []string{
	"git.status", "git.diff", "git.log", "git.followups", "git.search",
	"git.merge_base", "git.merge_plan", "git.merge", "git.commit", "git.resolve_impl_branch",
	"worktree.acquire", "worktree.release", "worktree.remove", "worktree.list",
	"tickets.query", "tickets.close", "tickets.move", "tickets.create_empty",
	"tickets.template", "tickets.checklist", "tickets.sage_gate", "tickets.sage_stamp",
	"tickets.acquire", "tickets.release", "tickets.index_init", "tickets.verify",
	"review.marker", "review.stamp",
	"rationale.query", "route.resolve_implement",
}

// requireVanillaBaselineSubset fails when any verified baseline tool is
// missing from a derived gated inventory. Extra (future) names in the
// derived set are allowed and expected to grow over time.
func requireVanillaBaselineSubset(t *testing.T, derived map[string]bool) {
	t.Helper()
	for _, name := range vanillaBaselineSWTools {
		if !derived[name] {
			t.Fatalf("verified baseline SW tool %s missing from the derived gated inventory (counts are logged, not pinned): %v", name, derived)
		}
	}
}

// hiddenSWTools returns every actual gated name, derived independently
// from tools_golden.json once per call (vanillaGatedFromGolden, never
// from ModeSpec.HidesTool), so current tools such as review.receipt and
// any future namespace additions are covered automatically while the
// verified baseline above is required as a subset.
func hiddenSWTools(t *testing.T) []string {
	t.Helper()
	return vanillaGatedFromGolden(t)
}

func assertModeRefusal(t *testing.T, text string) {
	t.Helper()
	if !strings.Contains(text, "unavailable in vanilla mode") || !strings.Contains(text, "workflow.mode") || !strings.Contains(text, "Git workspace") {
		t.Fatalf("refusal = %q, want the actionable vanilla-mode message", text)
	}
	if strings.Contains(text, "config.tune") {
		t.Fatalf("refusal = %q, must not direct restricted users at config.tune", text)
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

// TestWorkflowModeCaptureLiveStandaloneVsHosted: Live alone proves
// nothing — the proxy sets it on standalone launcher connections too, so
// they capture the configured/plain-fallback mode through the daemon,
// while a token-bound conversation on the same Live host keeps wsflow.
func TestWorkflowModeCaptureLiveStandaloneVsHosted(t *testing.T) {
	t.Parallel()
	env, configHome, cacheHome := workflowModeTestEnv(t)
	setGlobalWorkflowMode(t, env, configHome, cacheHome, "vanilla")
	live := &fakeLiveHost{serve: true}

	gitRoot := t.TempDir()
	initGit(t, gitRoot)
	plainRoot := t.TempDir()

	standaloneGit := NewServerWithOptions(ServerOptions{Root: gitRoot, Version: "test", Env: env, Live: live})
	defer standaloneGit.Close()
	wantMode(t, standaloneGit, wsflowmode.ModeVanilla) // config captured despite Live

	standalonePlain := NewServerWithOptions(ServerOptions{Root: plainRoot, Version: "test", Env: env, Live: live})
	defer standalonePlain.Close()
	wantMode(t, standalonePlain, wsflowmode.ModeVanilla)

	hosted := NewServerWithOptions(ServerOptions{Root: gitRoot, Version: "test", Env: env, Live: live, Conversation: "conv-hosted"})
	defer hosted.Close()
	wantMode(t, hosted, wsflowmode.ModeWSFlow)

	// A conversation bound after construction (test registration) is
	// honored at the first read, never frozen prematurely.
	late := NewServerWithOptions(ServerOptions{Root: plainRoot, Version: "test", Env: env, Live: live})
	defer late.Close()
	late.conversation = "conv-late"
	wantMode(t, late, wsflowmode.ModeWSFlow)
}

// TestWorkflowModeCaptureLegacyHostedPID: the legacy validated-PID hosted
// path keeps wsflow when its registration lands after construction but
// before the first mode read, and a PID mismatch leaves the connection
// standalone (plain-folder fallback applies).
func TestWorkflowModeCaptureLegacyHostedPID(t *testing.T) {
	t.Parallel()
	env, configHome, cacheHome := workflowModeTestEnv(t)
	setGlobalWorkflowMode(t, env, configHome, cacheHome, "vanilla")
	root := t.TempDir() // plain folder: standalone capture would be vanilla

	hostedEnv := func(row string) []string {
		out := append([]string(nil), env...)
		return append(out,
			envHostedSession+"=1",
			envHostedSessionKey+"=hosted-key",
			envHostedSessionRow+"="+row,
			envHarnessPID+"="+strconv.Itoa(hostedHarnessPID),
		)
	}

	row := filepath.Join(t.TempDir(), "registration.json")
	hosted := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: hostedEnv(row)})
	defer hosted.Close()
	writeHostedRow(t, row, hostedHarnessPID) // lands after construction
	wantMode(t, hosted, wsflowmode.ModeWSFlow)

	foreignRow := filepath.Join(t.TempDir(), "registration.json")
	writeHostedRow(t, foreignRow, hostedHarnessPID+1)
	foreign := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: hostedEnv(foreignRow)})
	defer foreign.Close()
	wantMode(t, foreign, wsflowmode.ModeVanilla) // inherited vars, wrong harness: not hosted
}

// TestWorkflowModeToolAllowedDeniesHiddenDespiteAllowlist: toolAllowed is
// the shared predicate behind listing, dispatch, and search hints, so
// the mode gate there must defeat an explicit allowed-tools list.
func TestWorkflowModeToolAllowedDeniesHiddenDespiteAllowlist(t *testing.T) {
	t.Parallel()
	newAllowed := func(t *testing.T, mode wsflowmode.ModeID) *Server {
		t.Helper()
		env, _, _ := workflowModeTestEnv(t, envAllowedTools+"=git.status,git.search,review.receipt,doc")
		root := t.TempDir()
		initGit(t, root)
		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, WorkflowMode: mode})
		t.Cleanup(s.Close)
		return s
	}
	vanilla := newAllowed(t, wsflowmode.ModeVanilla)
	for _, name := range []string{"git.status", "git.search", "review.receipt"} {
		if vanilla.toolAllowed(name) {
			t.Errorf("vanilla toolAllowed(%s) = true despite explicit allowlist", name)
		}
	}
	if !vanilla.toolAllowed("doc") {
		t.Error("vanilla toolAllowed(doc) = false, want the non-SW surface kept")
	}
	wsflow := newAllowed(t, wsflowmode.ModeWSFlow)
	if !wsflow.toolAllowed("git.status") {
		t.Error("wsflow toolAllowed(git.status) = false despite explicit allowlist")
	}
}

// TestWorkflowModeCaptureNonexistentRootAndScopes: a missing root is not
// a plain folder (the legacy parent-walk misclassified it as one), and
// the scoped resolver anchors project and repo layers on Git and plain
// workspaces alike.
func TestWorkflowModeCaptureNonexistentRootAndScopes(t *testing.T) {
	t.Parallel()
	env, configHome, cacheHome := workflowModeTestEnv(t)

	missing := filepath.Join(t.TempDir(), "no-such-root")
	s := NewServerWithOptions(ServerOptions{Root: missing, Version: "test", Env: env})
	defer s.Close()
	wantMode(t, s, wsflowmode.ModeWSFlow)

	setScoped := func(root string, scope wsconfig.Scope) {
		t.Helper()
		opts := wsconfig.Options{ConfigHome: configHome, CacheHome: cacheHome, Env: env, ProjectRoot: root, RepoRoot: root}
		resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
		if err := resolver.Set(wsconfig.ItemWorkflowMode, "vanilla", wsconfig.SetOptions{ExplicitScope: scope}); err != nil {
			t.Fatal(err)
		}
	}

	gitRoot := t.TempDir()
	initGit(t, gitRoot)
	setScoped(gitRoot, wsconfig.ScopeRepo)
	repoS := NewServerWithOptions(ServerOptions{Root: gitRoot, Version: "test", Env: env})
	defer repoS.Close()
	wantMode(t, repoS, wsflowmode.ModeVanilla)

	projectRoot := t.TempDir()
	initGit(t, projectRoot)
	setScoped(projectRoot, wsconfig.ScopeProject)
	projectS := NewServerWithOptions(ServerOptions{Root: projectRoot, Version: "test", Env: env})
	defer projectS.Close()
	wantMode(t, projectS, wsflowmode.ModeVanilla)

	plainRoot := t.TempDir()
	setScoped(plainRoot, wsconfig.ScopeProject)
	plainS := NewServerWithOptions(ServerOptions{Root: plainRoot, Version: "test", Env: env})
	defer plainS.Close()
	wantMode(t, plainS, wsflowmode.ModeVanilla)
}

// TestWorkflowModeCaptureGitSubdirAnchorsRepoScope: a standalone launch
// from a Git subdirectory resolves the repo layer at the canonical
// worktree top level, where the committed .ws-workflow/config.json lives;
// anchoring RepoRoot at the uncanonicalized subdirectory would miss it.
func TestWorkflowModeCaptureGitSubdirAnchorsRepoScope(t *testing.T) {
	t.Parallel()
	env, configHome, cacheHome := workflowModeTestEnv(t)
	gitRoot := t.TempDir()
	initGit(t, gitRoot)

	opts := wsconfig.Options{ConfigHome: configHome, CacheHome: cacheHome, Env: env, ProjectRoot: gitRoot, RepoRoot: gitRoot}
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	if err := resolver.Set(wsconfig.ItemWorkflowMode, "vanilla", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeRepo}); err != nil {
		t.Fatal(err)
	}

	sub := filepath.Join(gitRoot, "sub", "dir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	s := NewServerWithOptions(ServerOptions{Root: sub, Version: "test", Env: env})
	defer s.Close()
	wantMode(t, s, wsflowmode.ModeVanilla)
}

// TestWorkflowModeCaptureDirectEditsAndMalformedFallback: a direct file
// edit (bypassing the wsconfig writers and their snapshots) is visible to
// the next connection's capture while an already-captured connection never
// moves, and a malformed global file falls back to the builtin default
// (with the plain-folder fallback still applying on a plain root).
func TestWorkflowModeCaptureDirectEditsAndMalformedFallback(t *testing.T) {
	t.Parallel()
	env, configHome, _ := workflowModeTestEnv(t)
	gitRoot := t.TempDir()
	initGit(t, gitRoot)
	writeGlobal := func(body string) {
		t.Helper()
		if err := os.MkdirAll(configHome, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(configHome, "config.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	s := NewServerWithOptions(ServerOptions{Root: gitRoot, Version: "test", Env: env})
	defer s.Close()
	wantMode(t, s, wsflowmode.ModeWSFlow)

	writeGlobal(`{"overrides":{"workflow.mode":"vanilla"}}` + "\n")
	wantMode(t, s, wsflowmode.ModeWSFlow) // captured connections never move

	fresh := NewServerWithOptions(ServerOptions{Root: gitRoot, Version: "test", Env: env})
	defer fresh.Close()
	wantMode(t, fresh, wsflowmode.ModeVanilla)

	writeGlobal("{malformed\n")
	bad := NewServerWithOptions(ServerOptions{Root: gitRoot, Version: "test", Env: env})
	defer bad.Close()
	wantMode(t, bad, wsflowmode.ModeWSFlow)

	badPlain := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", Env: env})
	defer badPlain.Close()
	wantMode(t, badPlain, wsflowmode.ModeVanilla)
}

// stampedRecordReader serves one stamped record by reply id, standing
// in for the runner's in-memory record store.
type stampedRecordReader struct{ rec wsagent.Record }

func (s stampedRecordReader) RecordByReplyID(id string) (wsagent.Record, bool) {
	if id == s.rec.ReplyID {
		return s.rec, true
	}
	return wsagent.Record{}, false
}

func stampedWorkflowRecord(t *testing.T, replyID, applied, bindingReply string) wsagent.Record {
	t.Helper()
	raw := []byte(`{"reply_id":"` + replyID + `","backend":"claude","holder_id":"holder-1",` +
		`"workflow_mode_applied":"` + applied + `",` +
		`"workflow_mode_binding":{"reply_id":"` + bindingReply + `","backend":"claude","holder_id":"holder-1"}}`)
	var rec wsagent.Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

// TestWorkflowModeHostedRenderFallsBackToStampedRecord: an unpinned
// render binds to the rendered conversation's validated launch stamp;
// an untrusted binding falls back to the wsflow baseline, never the
// claimed mode.
func TestWorkflowModeHostedRenderFallsBackToStampedRecord(t *testing.T) {
	t.Parallel()
	env, _, _ := workflowModeTestEnv(t)
	root := t.TempDir()
	base := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	defer base.Close()
	key, err := base.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	replyID := wsmailbox.ReplyID(key)

	renderWith := func(rec wsagent.Record) *Server {
		t.Helper()
		s, release, err := hostedRenderServer(env, root, HostedRender{
			Harness: "claude", Conversation: replyID, Records: stampedRecordReader{rec: rec},
		}, key)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
		return s
	}

	wantMode(t, renderWith(stampedWorkflowRecord(t, replyID, "vanilla", replyID)), wsflowmode.ModeVanilla)
	wantMode(t, renderWith(stampedWorkflowRecord(t, replyID, "vanilla", "someone-else")), wsflowmode.ModeWSFlow)
	wantMode(t, renderWith(stampedWorkflowRecord(t, replyID, "wsflow", replyID)), wsflowmode.ModeWSFlow)
}
