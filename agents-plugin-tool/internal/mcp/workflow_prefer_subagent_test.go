package mcp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestWorkflowPreferSubagentWriterProductionPath(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	initGit(t, root)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))

	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	key, _ := parseLoginResponse(t, callLogin(t, s, 900005, root, nil))

	onResp := callToolOnce(t, s, 1, "config.tune", map[string]any{
		"session_key": key,
		"key":         "workflow.prefer_subagent",
		"value":       "on",
	})
	if !strings.Contains(toolText(t, onResp), "workflow.prefer_subagent: on [scope:global]") {
		t.Fatalf("subagent on call must succeed: %s", onResp)
	}
	showOn := toolText(t, callToolOnce(t, s, 2, "config.list", map[string]any{}))
	if !strings.Contains(showOn, "workflow.prefer_subagent: on  [scope:global]") {
		t.Fatalf("config.show must report workflow.prefer_subagent on/global: %s", showOn)
	}

	offResp := callToolOnce(t, s, 3, "config.tune", map[string]any{
		"session_key": key,
		"key":         "workflow.prefer_subagent",
		"value":       "off",
	})
	if !strings.Contains(toolText(t, offResp), "workflow.prefer_subagent: off [scope:global]") {
		t.Fatalf("subagent off call must succeed: %s", offResp)
	}
	showOff := toolText(t, callToolOnce(t, s, 4, "config.list", map[string]any{}))
	if !strings.Contains(showOff, "workflow.prefer_subagent: off  [scope:global]") {
		t.Fatalf("config.show must report workflow.prefer_subagent off/global: %s", showOff)
	}
}

// TestWorkflowPreferSubagentResetRestoresBuiltin verifies the reset-to-builtin
// unset path required by ticket 260702-bug-config-unset-asymmetry: reset:true
// removes the global override (rather than writing an explicit "off" value
// that would keep shadowing a future builtin default change), and config.show
// reports the value as builtin-sourced afterward.
func TestWorkflowPreferSubagentResetRestoresBuiltin(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	initGit(t, root)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))

	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	key, _ := parseLoginResponse(t, callLogin(t, s, 900007, root, nil))

	offResp := callToolOnce(t, s, 1, "config.tune", map[string]any{
		"session_key": key,
		"key":         "workflow.prefer_subagent",
		"value":       "off",
	})
	if !strings.Contains(toolText(t, offResp), "workflow.prefer_subagent: off [scope:global]") {
		t.Fatalf("subagent off call must succeed: %s", offResp)
	}

	resetResp := callToolOnce(t, s, 2, "config.tune", map[string]any{
		"session_key": key,
		"key":         "workflow.prefer_subagent",
		"reset":       true,
	})
	resetText := toolText(t, resetResp)
	if !strings.Contains(resetText, "workflow.prefer_subagent: on [scope:builtin]") {
		t.Fatalf("reset must report the builtin-sourced value, not a re-shadowed global write: %s", resetText)
	}

	showAfterReset := toolText(t, callToolOnce(t, s, 3, "config.list", map[string]any{}))
	if !strings.Contains(showAfterReset, "workflow.prefer_subagent: on  [scope:builtin]") {
		t.Fatalf("config.show must report workflow.prefer_subagent as builtin-sourced after reset: %s", showAfterReset)
	}

	// reset and an explicit value are mutually exclusive.
	conflictResp := callToolOnce(t, s, 4, "config.tune", map[string]any{
		"session_key": key,
		"key":         "workflow.prefer_subagent",
		"value":       "on",
		"reset":       true,
	})
	if !strings.Contains(conflictResp, `"isError":true`) {
		t.Fatalf("value+reset together must error: %s", conflictResp)
	}
	if msg := toolText(t, conflictResp); !strings.Contains(msg, "mutually exclusive") {
		t.Fatalf("value+reset error message must explain mutual exclusivity: %s", msg)
	}
}

func TestWorkflowPreferSubagentWorkflowManualPrintProductionPath(t *testing.T) {
	useLeadProfile(t)
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	useResourceFixture(t, rsrcRoot)
	t.Setenv("WS_SKILLS_ROOT", filepath.Join(t.TempDir(), "missing-skills"))
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))

	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	initGit(t, root)

	s := NewServer(root, "test")
	s.observeHarness("test", "codex")
	key, _ := parseLoginResponse(t, callLogin(t, s, 900006, root, nil))

	defaultText := toolText(t, callToolOnce(t, s, 1, "playbook.read", map[string]any{
		"name": "lead-workflow-manual",
	}))
	if !strings.Contains(defaultText, "Use `ws:lead-delegate` for bounded investigation") {
		t.Fatalf("builtin/on workflow.prefer_subagent must append lead-prefer-subagent:\n%s", defaultText)
	}

	onResp := callToolOnce(t, s, 2, "config.tune", map[string]any{
		"session_key": key,
		"key":         "workflow.prefer_subagent",
		"value":       "on",
	})
	if !strings.Contains(toolText(t, onResp), "workflow.prefer_subagent: on [scope:global]") {
		t.Fatalf("subagent on call must succeed: %s", onResp)
	}

	onText := toolText(t, callToolOnce(t, s, 3, "playbook.read", map[string]any{
		"name": "lead-workflow-manual",
	}))
	for _, want := range []string{
		"Use `ws:lead-delegate` for bounded investigation",
		"ws:lead-delegate",
		"low-impact operational work to keep the lead's context lean.",
	} {
		if !strings.Contains(onText, want) {
			t.Fatalf("prefer-subagent manual render missing %q:\n%s", want, onText)
		}
	}
	for _, retired := range []string{"lead-prefer-subagent", "Maximum-delegation posture", "\n# Delegate\n"} {
		if strings.Contains(onText, retired) {
			t.Fatalf("manual must omit the retired delegation posture, found %q", retired)
		}
	}
	if strings.Contains(onText, "ws:override:") || strings.Contains(onText, "ws:/override:") {
		t.Fatalf("prefer-subagent append must render through override marker stripping:\n%s", onText)
	}

	offResp := callToolOnce(t, s, 4, "config.tune", map[string]any{
		"session_key": key,
		"key":         "workflow.prefer_subagent",
		"value":       "off",
	})
	if !strings.Contains(toolText(t, offResp), "workflow.prefer_subagent: off [scope:global]") {
		t.Fatalf("subagent off call must succeed: %s", offResp)
	}
	offAgainText := toolText(t, callToolOnce(t, s, 5, "playbook.read", map[string]any{
		"name": "lead-workflow-manual",
	}))
	if strings.Contains(offAgainText, "Use `ws:lead-delegate` for bounded investigation") {
		t.Fatalf("global off workflow.prefer_subagent must remove appended lead-prefer-subagent:\n%s", offAgainText)
	}
	// The knob adds only its invocation hint; the embedded flows stay intact.
	const hint = "Use `ws:lead-delegate` for bounded investigation, diagnosis, drafting, and low-impact operational work to keep the lead's context lean."
	if strings.Count(onText, hint) != 1 || strings.Replace(onText, "\n\n"+hint, "", 1) != offAgainText {
		t.Fatal("prefer-subagent must change only the invocation hint")
	}
	helper := strings.Index(onText, "### Spawning helpers")
	flow := strings.Index(onText, "## Ticket (ws:lead-ticket)")
	if at := strings.Index(onText, hint); helper < 0 || flow < 0 || at < helper || at > flow {
		t.Fatal("invocation hint must stay in the shared manual before embedded flows")
	}
}

func TestWorkflowPreferSubagentWorkflowManualClaudeGetsInvocationHint(t *testing.T) {
	useLeadProfile(t)
	rsrcRoot := filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
	useResourceFixture(t, rsrcRoot)
	t.Setenv("WS_SKILLS_ROOT", filepath.Join(t.TempDir(), "missing-skills"))
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))

	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	initGit(t, root)

	s := NewServer(root, "test")
	s.observeHarness("test", "claude")
	key, _ := parseLoginResponse(t, callLogin(t, s, 900007, root, nil))

	onResp := callToolOnce(t, s, 1, "config.tune", map[string]any{
		"session_key": key,
		"key":         "workflow.prefer_subagent",
		"value":       "on",
	})
	if !strings.Contains(toolText(t, onResp), "workflow.prefer_subagent: on [scope:global]") {
		t.Fatalf("subagent on call must succeed: %s", onResp)
	}

	text := toolText(t, callToolOnce(t, s, 2, "playbook.read", map[string]any{
		"name": "lead-workflow-manual",
	}))
	if !strings.Contains(text, "Use `ws:lead-delegate` for bounded investigation") {
		t.Fatalf("prefer-subagent manual render must add invocation hint for Claude:\n%s", text)
	}
	for _, want := range []string{
		"ws:lead-delegate",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("Claude manual must include invocation hint %q:\n%s", want, text)
		}
	}
}

// TestWorkflowPreferSubagentFullScopeCascadeThroughConfigTune drives the
// production config.tune / config.get path across every scope: a scope-less
// write still lands in global, repo, project, and session writes each win
// over the layers below them, a session value stays private to its lead
// session, and each scoped reset peels exactly one layer back to builtin.
func TestWorkflowPreferSubagentFullScopeCascadeThroughConfigTune(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	other, _ := parseLoginResponse(t, callLogin(t, f.s, 920100, f.root, nil))
	const key = wsconfig.ItemWorkflowPreferSubagent
	tune := func(args map[string]any) {
		t.Helper()
		args["key"] = key
		if resp := f.call(t, "config.tune", args); isToolError(resp) {
			t.Fatalf("config.tune(%v): %s", args, resp)
		}
	}
	expect := func(label, sessionKey, want string) {
		t.Helper()
		got := toolText(t, f.call(t, "config.get", map[string]any{"key": key, "session_key": sessionKey}))
		if !strings.Contains(got, key+": "+want) {
			t.Fatalf("%s: config.get = %s, want %q", label, got, want)
		}
	}

	expect("builtin", f.key, "on [scope:builtin]")
	tune(map[string]any{"value": "off"})
	expect("scope-less write lands in global", f.key, "off [scope:global]")
	if v := readStoredOverrideIn(t, f.s.configOptions(), wsconfig.ScopeGlobal, f.root, key); v != "off" {
		t.Fatalf("stored global value = %q, want off", v)
	}
	tune(map[string]any{"value": "on", "scope": "repo"})
	expect("repo over global", f.key, "on [scope:repo]")
	tune(map[string]any{"value": "off", "scope": "project"})
	expect("project over repo", f.key, "off [scope:project]")
	tune(map[string]any{"value": "on", "scope": "session"})
	expect("session over project", f.key, "on [scope:session]")
	expect("session value stays private", other, "off [scope:project]")
	if v, ok := f.s.sessions.getOverride(f.key, key); !ok || v != "on" {
		t.Fatalf("session override = %q, %v; want on", v, ok)
	}
	resolver := f.s.sessionResolver(f.key, builtinConfigDefaults())
	if rv, err := resolver.Get(f.key, key); err != nil || rv.Value != "on" || rv.Scope != wsconfig.ScopeSession {
		t.Fatalf("session resolver = %+v, %v; want on/session", rv, err)
	}

	tune(map[string]any{"reset": true, "scope": "session"})
	expect("session reset falls back to project", f.key, "off [scope:project]")
	tune(map[string]any{"reset": true, "scope": "project"})
	expect("project reset falls back to repo", f.key, "on [scope:repo]")
	tune(map[string]any{"reset": true, "scope": "repo"})
	expect("repo reset falls back to global", f.key, "off [scope:global]")
	tune(map[string]any{"reset": true})
	expect("scope-less reset clears global", f.key, "on [scope:builtin]")
}

// TestWorkflowPreferSubagentWriteRequiresLeadKeyAtEveryScope proves the
// explicit RequiresLeadAuthority survives the move off global-only: a write
// or reset without a session_key, or with a delegate or leaf key, is refused
// at every scope (and with no scope), and nothing is stored.
func TestWorkflowPreferSubagentWriteRequiresLeadKeyAtEveryScope(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	const key = wsconfig.ItemWorkflowPreferSubagent
	if entry := registryEntryByKey(key); !entry.RequiresLeadAuthority || entry.GlobalOnly() || !entry.RepoScoped() {
		t.Fatalf("prefer_subagent entry must be lead-only, full-cascade, and repo-scoped: %+v", entry)
	}
	delegate, err := f.s.sessions.mint(f.root, roleDelegate, f.key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := f.s.sessions.mint(f.root, roleLeaf, f.key)
	if err != nil {
		t.Fatal(err)
	}
	scopes := append([]string{""}, wsconfig.ScopeSchemaEnum()...)
	for _, scope := range scopes {
		for _, sessionKey := range []string{"", delegate, leaf} {
			for _, args := range []map[string]any{{"value": "off"}, {"reset": true}} {
				args["key"] = key
				args["session_key"] = sessionKey
				if scope != "" {
					args["scope"] = scope
				}
				if resp := f.call(t, "config.tune", args); !isToolError(resp) {
					t.Fatalf("config.tune(%v) without a lead session_key must be refused: %s", args, resp)
				}
			}
		}
	}
	if got := toolText(t, f.call(t, "config.get", map[string]any{"key": key})); !strings.Contains(got, key+": on [scope:builtin]") {
		t.Fatalf("refused writes must store nothing: %s", got)
	}
}
