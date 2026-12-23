package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsreview"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// vanillaManualModeEnv builds an isolated parallel-safe connection
// environment (per-test cache/config homes, shipped rsrc tree, an explicit
// worktree mailbox identity, and no ambient hosted/worker identity) for the
// vanilla manual/context integration tests. The returned homes are the ones
// the servers actually use, so direct config edits and wsstate writes in a
// test land where the servers resolve them.
func vanillaManualModeEnv(t *testing.T, extra ...string) (env []string, configHome, cacheHome string) {
	t.Helper()
	useLeadProfile(t)
	configHome = filepath.Join(t.TempDir(), "config")
	cacheHome = filepath.Join(t.TempDir(), "cache")
	base := []string{
		"WS_CACHE_HOME=" + cacheHome,
		"WS_CONFIG_HOME=" + configHome,
		"WS_RSRC_ROOT=" + filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"),
		envMailbox + "=vanilla-manual@worktree",
		envMailboxAuto + "=",
		"WS_AGENT_SESSION_KEY=",
		envHostedSession + "=",
		envHostedSessionKey + "=",
	}
	return parallelTestEnv(t, append(base, extra...)...), configHome, cacheHome
}

func vanillaManualConfigOpts(env []string, configHome, cacheHome string) wsconfig.Options {
	return wsconfig.Options{Env: env, ConfigHome: configHome, CacheHome: cacheHome}
}

// vanillaManualSetGlobal writes one global-scope override and
// invalidates the parsed-config snapshot so the next render, on any server
// sharing these homes, resolves the new value.
func vanillaManualSetGlobal(t *testing.T, env []string, configHome, cacheHome, key, value string) {
	t.Helper()
	opts := vanillaManualConfigOpts(env, configHome, cacheHome)
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	if err := resolver.Set(key, value, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatalf("set %s=%q: %v", key, value, err)
	}
	if path, err := wsconfig.GlobalPath(opts); err == nil {
		wsconfig.InvalidatePath(path)
	}
}

// vanillaManualDirectGlobalMode edits the global config file directly (the
// way a user editing the file by hand would) so workflow.mode reads mode,
// preserving every other override already stored there.
func vanillaManualDirectGlobalMode(t *testing.T, env []string, configHome, cacheHome, mode string) {
	t.Helper()
	opts := vanillaManualConfigOpts(env, configHome, cacheHome)
	path, err := wsconfig.GlobalPath(opts)
	if err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("decode existing global config %s: %v", path, err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	overrides, _ := doc["overrides"].(map[string]any)
	if overrides == nil {
		overrides = map[string]any{}
	}
	overrides[wsconfig.ItemWorkflowMode] = mode
	doc["overrides"] = overrides
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
}

// vanillaManualSnapshot hashes every non-.git file under root so a test can
// prove a render leaves the workspace byte-identical.
func vanillaManualSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if rel == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		out[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func vanillaManualAssertUnchanged(t *testing.T, label string, before, after map[string]string) {
	t.Helper()
	for rel, hash := range before {
		if after[rel] != hash {
			t.Fatalf("%s mutated %s (before %q, after %q)", label, rel, hash, after[rel])
		}
	}
	for rel := range after {
		if _, ok := before[rel]; !ok {
			t.Fatalf("%s created %s", label, rel)
		}
	}
}

func vanillaManualRequire(t *testing.T, label, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Fatalf("%s missing %q:\n%s", label, want, body)
		}
	}
}

func vanillaManualForbid(t *testing.T, label, body string, unwanted ...string) {
	t.Helper()
	for _, bad := range unwanted {
		if strings.Contains(body, bad) {
			t.Fatalf("%s unexpectedly contains %q:\n%s", label, bad, body)
		}
	}
}

// vanillaManualSWMarkers are the SW-only manual headings and skill
// references that no vanilla render may carry. The wsflow control render on
// the same fixture must carry the heading subset (see
// vanillaManualWSFlowHeadings), so absence here is never vacuous.
var vanillaManualSWMarkers = []string{
	"### Git\n",
	"### Worktree-based work mode",
	"## Ticket (",
	"## Run (",
	"## Review (",
	"### Risk Rubric",
	"### Immediate sweep",
	"#### Parallel mode",
	"#### Worktree profiles",
	":lead-ticket",
	":lead-run",
	":lead-review",
	":lead-delegate",
	// `file-editor` is deliberately absent here: Child 3 shipped it as a
	// shared both-modes playbook (epic decision (5555)) whose recommendation
	// lives in the shared Spawning helpers section retained in both modes,
	// so vanilla renders carry it like `ops-runner`/`prose-writer`.
}

var vanillaManualResidueMarkers = []string{
	"<!-- ws:mode=",
	"<!-- ws:full-only",
	"<!-- ws:wsflow-only",
	"<!-- ws:hosted-only",
	"<!-- ws:native-only",
	"<!-- ws:override:",
	"{{",
}

var vanillaManualSWBannerMarkers = []string{
	"Bootstrap template is stale",
	"**Occupied root.**",
	"review watermark is",
	reviewTrackNudgeMarker,
}

// vanillaManualSplitCatalog separates the statically appended
// <tool-catalog> block (when code mode appended one) from the manual prose
// that precedes it, so the size budget measures the rendered manual itself.
func vanillaManualSplitCatalog(static string) (prose, catalog string) {
	idx := strings.LastIndex(static, "\n\n<tool-catalog")
	if idx < 0 {
		return static, ""
	}
	return static[:idx], static[idx:]
}

// TestVanillaWorkflowModeManualAndContext is the dedicated integration
// coverage for the mode-aware lead manual and initial context: the same
// Git fixture (stale bootstrap template, review watermark + review-track
// nudge conditions armed, parallel-worktree mode on, agenda/todos/notes
// recorded, workflow.lang and a user-preference override set, whiteboard /
// tracker / prefer_subagent enabled) renders through every real surface —
// hosted RenderLeadManualParts (explicit vanilla pin vs the default wsflow
// hosted render after a direct global workflow.mode edit), hosted launch
// state, <ws-restore> compaction bundles, and the standalone
// workflow_manual / workflow_state / playbook.read tools. Vanilla must drop
// every SW section and banner while keeping the shared context; the wsflow
// control on the identical root must keep them, and no vanilla render may
// consume a one-shot notice or mutate the workspace.
func TestVanillaWorkflowModeManualAndContext(t *testing.T) {
	t.Parallel()
	env, configHome, cacheHome := vanillaManualModeEnv(t)
	root := t.TempDir()
	reviewNudgeTestRepo(t, root)
	mustWrite(t, root, "AGENTS.md", "<!-- Template Version: v0001 -->\n")
	mustWrite(t, root, "ai-docs/_review.local.md", "## Checkpoint Nudge\nmerges: 1\nlines: 5000\n")
	mustWrite(t, root, "ai-docs/manuals/vanilla-example.md", "---\nsummary: Vanilla fixture manual\n---\n\nManual.\n")
	frontier := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	if err := wsreview.Append(root, wsreview.Entry{Base: frontier, Head: frontier, Verdict: wsreview.VerdictPass}); err != nil {
		t.Fatal(err)
	}
	reviewNudgeMergeCommit(t, root, "main", "cache-feature", "pkg/new.txt", "one\n")

	// Parallel-worktree mode is active for this root: wsflow injects the
	// directive, vanilla must not.
	mgr := wsstate.NewManager(wsstate.Options{CacheHome: cacheHome, Env: env})
	if err := mgr.SetParallelWorktreeMode(root, true); err != nil {
		t.Fatalf("SetParallelWorktreeMode(true): %v", err)
	}

	// Enabled options shared by both modes: language, whiteboard, tracker,
	// and the subagent delegation preference.
	vanillaManualSetGlobal(t, env, configHome, cacheHome, wsconfig.ItemWorkflowLang, "Korean")
	vanillaManualSetGlobal(t, env, configHome, cacheHome, wsconfig.ItemWorkflowWhiteboardEnabled, "on")
	vanillaManualSetGlobal(t, env, configHome, cacheHome, wsconfig.ItemWorkflowTrackerEnabled, "on")
	vanillaManualSetGlobal(t, env, configHome, cacheHome, wsconfig.ItemWorkflowPreferSubagent, "on")

	base := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(base.Close)
	key, _ := parseLoginResponse(t, callLogin(t, base, 1, root, nil))
	if key == "" {
		t.Fatal("login returned no session key")
	}
	callToolWithKey(t, base, 2, key, "agenda.set", map[string]any{
		"key":   "plan",
		"value": map[string]any{"milestone": "vanilla-agenda-marker"},
	})
	if got := callToolWithKey(t, base, 3, key, "todo.add", map[string]any{
		"key": "restore-check", "title": "Vanilla restore check",
	}); !strings.Contains(got, "todo added: restore-check") {
		t.Fatalf("todo.add: %s", got)
	}
	callToolWithKey(t, base, 4, key, "note.write", map[string]any{
		"layer": "worktree",
		"notes": []any{map[string]any{"key": "vanilla.manual.note", "value": "vanilla standing note body"}},
	})
	const preferenceMarker = "Vanilla preference marker: answer in short status lines."
	if got := callToolWithKey(t, base, 5, key, "config.tune", map[string]any{
		"key": wsconfig.ItemWorkflowLang, "value": "Korean",
	}); strings.Contains(got, `"isError":true`) {
		t.Fatalf("config.tune workflow.lang: %s", got)
	}
	if got := callToolWithKey(t, base, 6, key, "config.tune", map[string]any{
		"key": "prompt.UserPreferenceSection", "harness": "*", "value": preferenceMarker, "scope": "session",
	}); !strings.Contains(got, "prompt override set: UserPreferenceSection/all") {
		t.Fatalf("config.tune user preference: %s", got)
	}

	before := vanillaManualSnapshot(t, root)

	renderVanilla := HostedRender{Harness: "claude", PlaybookCommands: true, WorkflowMode: wsflowmode.ModeVanilla}
	renderWSFlow := HostedRender{Harness: "claude", PlaybookCommands: true}

	partsVanilla, err := RenderLeadManualParts(env, root, renderVanilla, key)
	t.Cleanup(func() { drainMCPBackground(t) })
	if err != nil {
		t.Fatal(err)
	}
	proseVanilla, catalogVanilla := vanillaManualSplitCatalog(partsVanilla.Static)
	vanillaManualForbid(t, "vanilla static manual", proseVanilla, vanillaManualSWMarkers...)
	vanillaManualForbid(t, "vanilla static manual", proseVanilla, vanillaManualResidueMarkers...)
	vanillaManualForbid(t, "vanilla catalog", catalogVanilla, "file-editor")
	vanillaManualRequire(t, "vanilla static manual", proseVanilla,
		"## On: invoke",
		"offer to save it as a concise Markdown manual under `ai-docs/manuals/` with one-line `summary:` frontmatter",
		"ai-docs/manuals/",
		"summary:",
		"### User preferences",
		preferenceMarker,
		resolveWorkflowLangVar("Korean"),
		"workflow.lang",
		"### Asking the user",
		"### Discussion",
		"### Explanations and writing",
		"<ws:view>",
		"Evidence posture is active.",
		"Verify claims about names, behavior, and facts against the available evidence.",
		"### Spawning helpers",
		"`ops-runner[:<size>]` for commands, `file-editor[:<size>]` for bounded general file edits, and `prose-writer[:<size>]` for reader prose, passing `authority: \"workdir-write\"` explicitly (including fallback and native host permissions).",
		"### Delegation preference",
		"delegate multi-file searches",
		"Launch via",
		"### Choosing a tier",
		"config.resolve_agent",
		"| large |",
		"### Notes and agenda",
		"### User alerts and alarms",
		"### Peer leads",
		"### Hiring hosted peers",
		"(in your workspace)",
		"### Whiteboard",
		"whiteboard.update",
		"### Tracker",
		"Personal and team tasks and topics.",
		"tracker.query",
	)
	vanillaManualForbid(t, "vanilla static manual", proseVanilla,
		"lead-delegate",
		"Use native subagents",
		"for bounded investigation, diagnosis, drafting",
		"against repository evidence",
		"keep code on implementation playbooks",
		"route code changes through the task's implementation playbook",
		"`worktree`",
		"checkout",
		"(in your worktree)",
	)
	// Volatile context: SW banners suppressed, manuals/notes/mailbox kept.
	vanillaManualForbid(t, "vanilla volatile context", partsVanilla.Volatile, vanillaManualSWBannerMarkers...)
	vanillaManualRequire(t, "vanilla volatile context", partsVanilla.Volatile,
		"# Manuals",
		"Shared team procedures and guides",
		"ai-docs/manuals/vanilla-example.md",
		"vanilla standing note body",
		"Mailbox address:",
	)
	if notesBlockIndex(partsVanilla.Volatile) < 0 {
		t.Fatalf("vanilla volatile context lacks the whole-line # Notes heading:\n%s", partsVanilla.Volatile)
	}

	// Positive control: the default (unpinned) hosted render is wsflow on
	// the same root and fixture — and stays wsflow even after a direct
	// global workflow.mode=vanilla edit, because a synthetic hosted render
	// never resolves workspace config itself.
	partsWSFlow, err := RenderLeadManualParts(env, root, renderWSFlow, key)
	t.Cleanup(func() { drainMCPBackground(t) })
	if err != nil {
		t.Fatal(err)
	}
	proseWSFlow, _ := vanillaManualSplitCatalog(partsWSFlow.Static)
	vanillaManualRequire(t, "wsflow static manual (vanilla config must not leak into the default hosted render)", proseWSFlow,
		"### Git\n",
		"### Worktree-based work mode",
		"## Ticket (",
		"## Run (",
		"## Review (",
		"### Risk Rubric",
		"#### Parallel mode",
		"#### Worktree profiles",
		"for bounded investigation, diagnosis, drafting",
		"against repository evidence",
		"(in your worktree)",
	)
	vanillaManualRequire(t, "wsflow volatile context", partsWSFlow.Volatile,
		"Bootstrap template is stale",
		"review watermark is",
		reviewTrackNudgeMarker,
	)
	vanillaManualForbid(t, "wsflow volatile context", partsWSFlow.Volatile, "Shared team procedures and guides")

	// No-side-effects: neither render consumed the review-track one-shot
	// for this key, and the workspace is byte-identical.
	if rec, ok := base.sessions.readState(key, partKey); !ok || rec.ReviewTrackNudgeShown {
		t.Fatalf("hosted renders consumed the review-track nudge: ok=%v shown=%v", ok, ok && rec.ReviewTrackNudgeShown)
	}
	vanillaManualAssertUnchanged(t, "hosted manual renders", before, vanillaManualSnapshot(t, root))

	// Direct global edit to vanilla: the default hosted render above was
	// already taken; a fresh default render must still be wsflow, while an
	// explicitly pinned vanilla render is unchanged.
	vanillaManualDirectGlobalMode(t, env, configHome, cacheHome, "vanilla")
	t.Cleanup(func() { drainMCPBackground(t) })
	partsAfterEdit, err := RenderLeadManualParts(env, root, renderWSFlow, key)
	if err != nil {
		t.Fatal(err)
	}
	proseAfterEdit, _ := vanillaManualSplitCatalog(partsAfterEdit.Static)
	vanillaManualRequire(t, "default hosted render after direct workflow.mode=vanilla edit", proseAfterEdit, "### Git\n", "## Ticket (")
	vanillaManualForbid(t, "default hosted render after direct edit", proseAfterEdit, "workflow_mode: vanilla")

	// prefer_subagent off: no delegation section and no SW lead-delegate
	// hint may leak into either manual; on again for the surfaces below.
	vanillaManualSetGlobal(t, env, configHome, cacheHome, wsconfig.ItemWorkflowPreferSubagent, "off")
	t.Cleanup(func() { drainMCPBackground(t) })
	partsOff, err := RenderLeadManualParts(env, root, renderVanilla, key)
	if err != nil {
		t.Fatal(err)
	}
	proseOff, _ := vanillaManualSplitCatalog(partsOff.Static)
	vanillaManualForbid(t, "vanilla manual with prefer_subagent off", proseOff,
		"### Delegation preference", "delegate multi-file searches", "lead-delegate")
	t.Cleanup(func() { drainMCPBackground(t) })
	partsWSOff, err := RenderLeadManualParts(env, root, renderWSFlow, key)
	if err != nil {
		t.Fatal(err)
	}
	proseWSOff, _ := vanillaManualSplitCatalog(partsWSOff.Static)
	vanillaManualForbid(t, "wsflow manual with prefer_subagent off", proseWSOff,
		"for bounded investigation, diagnosis, drafting")
	vanillaManualSetGlobal(t, env, configHome, cacheHome, wsconfig.ItemWorkflowPreferSubagent, "on")

	// Hosted launch state and <ws-restore> compaction bundles.
	for _, tc := range []struct {
		label   string
		render  HostedRender
		vanilla bool
	}{
		{"vanilla", renderVanilla, true},
		{"wsflow", renderWSFlow, false},
	} {
		t.Cleanup(func() { drainMCPBackground(t) })
		start, err := RenderHostedLeadStartState(env, root, tc.render, key)
		if err != nil {
			t.Fatalf("%s launch state: %v", tc.label, err)
		}
		vanillaManualRequire(t, tc.label+" launch state", start.Text,
			"## Session State",
			"vanilla-agenda-marker",
			"Vanilla restore check",
			"# Manuals",
			"vanilla standing note body",
		)
		if notesBlockIndex(start.Text) < 0 {
			t.Fatalf("%s launch state lacks the # Notes heading:\n%s", tc.label, start.Text)
		}
		if tc.vanilla {
			if n := strings.Count(start.Text, "workflow_mode: vanilla"); n != 1 {
				t.Fatalf("vanilla launch state workflow_mode count = %d, want 1:\n%s", n, start.Text)
			}
			vanillaManualForbid(t, "vanilla launch state", start.Text, vanillaManualSWBannerMarkers...)
			vanillaManualRequire(t, "vanilla launch state", start.Text, "Shared team procedures and guides", "Mailbox address:")
		} else {
			vanillaManualForbid(t, "wsflow launch state", start.Text, "workflow_mode:")
			vanillaManualRequire(t, "wsflow launch state", start.Text,
				"Bootstrap template is stale", "review watermark is", reviewTrackNudgeMarker)
		}

		t.Cleanup(func() { drainMCPBackground(t) })
		restore, err := RenderHostedRestoreBundle(env, root, tc.render, key, "compaction", nil)
		if err != nil {
			t.Fatalf("%s restore bundle: %v", tc.label, err)
		}
		vanillaManualRequire(t, tc.label+" restore bundle", restore,
			"<ws-restore", "</ws-restore>", "## Session State",
			"vanilla-agenda-marker", "Vanilla restore check",
			"# Manuals", "vanilla standing note body",
		)
		if notesBlockIndex(restore) < 0 || notesBlockIndex(restore) > strings.LastIndex(restore, "</ws-restore>") {
			t.Fatalf("%s restore bundle notes escaped the <ws-restore> framing:\n%s", tc.label, restore)
		}
		vanillaManualForbid(t, tc.label+" restore bundle", restore, vanillaManualResidueMarkers...)
		vanillaManualForbid(t, tc.label+" restore bundle", restore, "file-editor", reviewTrackNudgeMarker)
		if tc.vanilla {
			if n := strings.Count(restore, "workflow_mode: vanilla"); n != 1 {
				t.Fatalf("vanilla restore workflow_mode count = %d, want 1:\n%s", n, restore)
			}
			vanillaManualForbid(t, "vanilla restore bundle", restore, vanillaManualSWBannerMarkers...)
			vanillaManualRequire(t, "vanilla restore bundle", restore, "Mailbox address:")
		} else {
			vanillaManualForbid(t, "wsflow restore bundle", restore, "workflow_mode:")
			// Legacy standing banners stay in the wsflow restore; the
			// one-shot review-track nudge never does.
			vanillaManualRequire(t, "wsflow restore bundle", restore,
				"Bootstrap template is stale", "review watermark is")
		}
	}

	// Size budget under the enabled options above: the actual vanilla
	// static manual prose (excluding the separately measured
	// <tool-catalog> appendage and all dynamic state in Volatile) must fit
	// 16,000 B and shrink versus wsflow on the identical fixture. Both
	// sizes are logged; no nominal total is pinned.
	t.Cleanup(func() { drainMCPBackground(t) })
	sizedVanilla, err := RenderLeadManualParts(env, root, renderVanilla, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { drainMCPBackground(t) })
	sizedWSFlow, err := RenderLeadManualParts(env, root, renderWSFlow, key)
	if err != nil {
		t.Fatal(err)
	}
	vanillaProse, vanillaCatalog := vanillaManualSplitCatalog(sizedVanilla.Static)
	wsflowProse, wsflowCatalog := vanillaManualSplitCatalog(sizedWSFlow.Static)
	t.Logf("lead manual sizes (same fixture, enabled options): vanilla static prose=%d B catalog=%d B volatile=%d B; wsflow static prose=%d B catalog=%d B volatile=%d B",
		len(vanillaProse), len(vanillaCatalog), len(sizedVanilla.Volatile),
		len(wsflowProse), len(wsflowCatalog), len(sizedWSFlow.Volatile))
	if len(vanillaProse) > 16000 {
		t.Fatalf("vanilla static manual prose = %d B, want <= 16000 B (catalog %d B and volatile %d B excluded)", len(vanillaProse), len(vanillaCatalog), len(sizedVanilla.Volatile))
	}
	if len(vanillaProse) >= len(wsflowProse) {
		t.Fatalf("vanilla static prose (%d B) must shrink versus wsflow (%d B) on the same fixture", len(vanillaProse), len(wsflowProse))
	}

	// Standalone tool surfaces on the same root/key: workflow_manual,
	// workflow_state, and playbook.read through an explicitly vanilla
	// connection.
	vanillaSrv := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, WorkflowMode: wsflowmode.ModeVanilla})
	t.Cleanup(vanillaSrv.Close)
	vanillaSrv.sessionHarness = "claude"
	manual := callToolWithKey(t, vanillaSrv, 1, key, "workflow_manual", nil)
	vanillaManualForbid(t, "vanilla workflow_manual", manual, vanillaManualSWMarkers...)
	vanillaManualForbid(t, "vanilla workflow_manual", manual, vanillaManualResidueMarkers...)
	vanillaManualForbid(t, "vanilla workflow_manual", manual,
		"lead-delegate", "for bounded investigation, diagnosis, drafting")
	vanillaManualRequire(t, "vanilla workflow_manual", manual,
		"## On: invoke", preferenceMarker, resolveWorkflowLangVar("Korean"),
		"<ws:view>", "### Delegation preference",
		"Use native subagents",
		"### Whiteboard", "### Tracker",
		"## Session State", "vanilla-agenda-marker", "Vanilla restore check",
		"# Manuals", "Shared team procedures and guides",
		"Mailbox address:",
	)
	if n := strings.Count(manual, "workflow_mode: vanilla"); n != 1 {
		t.Fatalf("vanilla workflow_manual workflow_mode count = %d, want 1:\n%s", n, manual)
	}
	if notesBlockIndex(manual) < strings.Index(manual, "## Session State") {
		t.Fatalf("vanilla workflow_manual # Notes must follow Session State:\n%s", manual)
	}
	// Delivering the vanilla manual itself must not spend the wsflow
	// review-track one-shot recorded for this key.
	if rec, ok := base.sessions.readState(key, partKey); !ok || rec.ReviewTrackNudgeShown {
		t.Fatalf("vanilla workflow_manual delivery consumed the review-track nudge: ok=%v shown=%v", ok, ok && rec.ReviewTrackNudgeShown)
	}

	state := callToolWithKey(t, vanillaSrv, 2, key, "workflow_state", nil)
	vanillaManualRequire(t, "vanilla workflow_state", state,
		"## Session State", "vanilla-agenda-marker", "Vanilla restore check", "vanilla standing note body")
	if n := strings.Count(state, "workflow_mode: vanilla"); n != 1 {
		t.Fatalf("vanilla workflow_state workflow_mode count = %d, want 1:\n%s", n, state)
	}
	vanillaManualForbid(t, "vanilla workflow_state", state, vanillaManualSWMarkers...)
	vanillaManualForbid(t, "vanilla workflow_state", state, vanillaManualSWBannerMarkers...)

	read := callToolWithKey(t, vanillaSrv, 3, key, "playbook.read", map[string]any{"name": "lead-workflow-manual"})
	vanillaManualRequire(t, "vanilla playbook.read", read,
		"## On: invoke", "### Spawning helpers", "<ws:view>", "Use native subagents")
	vanillaManualForbid(t, "vanilla playbook.read", read, vanillaManualSWMarkers...)
	vanillaManualForbid(t, "vanilla playbook.read", read, vanillaManualResidueMarkers...)
	vanillaManualForbid(t, "vanilla playbook.read", read, "Launch via")

	// FRESH-with-root through the vanilla connection: a newly minted lead
	// still gets the slim manual with no SW profiles/parallel injection.
	fresh := callToolWithKey(t, vanillaSrv, 4, freshBootstrapKey, "workflow_manual", map[string]any{"root": root})
	vanillaManualRequire(t, "vanilla FRESH manual", fresh, "## On: invoke", "## Session Key")
	vanillaManualForbid(t, "vanilla FRESH manual", fresh, vanillaManualSWMarkers...)
	vanillaManualForbid(t, "vanilla FRESH manual", fresh, "for bounded investigation, diagnosis, drafting")

	// Standalone wsflow positive control on the same root with its own key:
	// SW sections and the lead-delegate hint return, the vanilla-only
	// state line does not.
	wsflowSrv := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, WorkflowMode: wsflowmode.ModeWSFlow})
	t.Cleanup(wsflowSrv.Close)
	wsflowSrv.sessionHarness = "claude"
	wsKey, _ := parseLoginResponse(t, callLogin(t, wsflowSrv, 1, root, nil))
	wsManual := callToolWithKey(t, wsflowSrv, 2, wsKey, "workflow_manual", nil)
	vanillaManualRequire(t, "wsflow workflow_manual control", wsManual,
		"### Git\n", "## Ticket (", "#### Parallel mode", "#### Worktree profiles",
		"for bounded investigation, diagnosis, drafting", "(in your worktree)")
	vanillaManualForbid(t, "wsflow workflow_manual control", wsManual, "workflow_mode:")

	// The whole sequence — hosted renders, standalone manuals, state,
	// playbook reads, and FRESH — left the workspace byte-identical.
	vanillaManualAssertUnchanged(t, "vanilla manual integration sequence", before, vanillaManualSnapshot(t, root))
}

// TestVanillaWorkflowModePlainFolderManual covers the standalone
// plain-folder fallback: an unpinned standalone connection on a non-Git
// folder resolves to vanilla (short plain-mode line, vanilla manuals
// guidance, slim manual) even when the configured mode is wsflow, while an
// explicit wsflow pin on the same folder keeps the legacy manual and the
// long plain-mode line.
func TestVanillaWorkflowModePlainFolderManual(t *testing.T) {
	t.Parallel()
	env, configHome, cacheHome := vanillaManualModeEnv(t)
	plain := t.TempDir()
	mustWrite(t, plain, "ai-docs/manuals/plain-example.md", "---\nsummary: Plain fixture manual\n---\n")
	vanillaManualSetGlobal(t, env, configHome, cacheHome, wsconfig.ItemWorkflowMode, "wsflow")

	unpinned := NewServerWithOptions(ServerOptions{Root: plain, Version: "test", Env: env})
	t.Cleanup(unpinned.Close)
	key, _ := parseLoginResponse(t, callLogin(t, unpinned, 1, plain, nil))
	manual := callToolWithKey(t, unpinned, 2, key, "workflow_manual", nil)
	vanillaManualRequire(t, "plain-folder fallback manual", manual,
		"## On: invoke", "# Manuals", "Shared team procedures and guides", "ai-docs/manuals/plain-example.md")
	vanillaManualForbid(t, "plain-folder fallback manual", manual, vanillaManualSWMarkers...)
	vanillaManualForbid(t, "plain-folder fallback manual", manual, "(this folder is not a Git repository")
	if n := strings.Count(manual, "workflow_mode: vanilla"); n != 1 {
		t.Fatalf("plain fallback workflow_mode count = %d, want 1:\n%s", n, manual)
	}
	vanillaManualRequire(t, "plain-folder fallback manual", manual, projectModePlainShortLine)

	pinned := NewServerWithOptions(ServerOptions{Root: plain, Version: "test", Env: env, WorkflowMode: wsflowmode.ModeWSFlow})
	t.Cleanup(pinned.Close)
	pinnedKey, _ := parseLoginResponse(t, callLogin(t, pinned, 1, plain, nil))
	pinnedManual := callToolWithKey(t, pinned, 2, pinnedKey, "workflow_manual", nil)
	vanillaManualRequire(t, "plain-folder pinned wsflow manual", pinnedManual,
		"### Git\n", projectModePlainLine, "Shared project procedures (build, deploy, env setup")
	vanillaManualForbid(t, "plain-folder pinned wsflow manual", pinnedManual, "workflow_mode:")
}

// TestVanillaAgentlessWorkflowModeManual proves the product-mode markers
// stay orthogonal to the workflow mode: under WS_MCP_NO_AGENT=1 the vanilla
// manual drops full-only blocks (no <ws:view> explanation sentence, no
// full-only tier guidance), keeps wsflow-only text and the native
// delegation wording, consumes every marker, and keeps the agentless
// exec denial plus SW gating in the same connection.
func TestVanillaAgentlessWorkflowModeManual(t *testing.T) {
	t.Parallel()
	env, configHome, cacheHome := vanillaManualModeEnv(t, envNoAgent+"=1")
	root := t.TempDir()
	initGit(t, root)
	vanillaManualSetGlobal(t, env, configHome, cacheHome, wsconfig.ItemWorkflowPreferSubagent, "on")

	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, WorkflowMode: wsflowmode.ModeVanilla})
	t.Cleanup(s.Close)
	if !s.noAgentMode() {
		t.Fatal("agentless test server does not report noAgentMode")
	}
	key, _ := parseLoginResponse(t, callLogin(t, s, 1, root, nil))
	manual := callToolWithKey(t, s, 2, key, "workflow_manual", nil)
	vanillaManualRequire(t, "agentless vanilla manual", manual,
		"## On: invoke",
		"Lead with conclusions, use crisp bullets",
		"Use native subagents or",
		"### Delegation preference",
	)
	vanillaManualForbid(t, "agentless vanilla manual", manual,
		"use `<ws:view>` by default",
		"For exploration, use the configured `small` route",
		"Launch via",
	)
	vanillaManualForbid(t, "agentless vanilla manual", manual, vanillaManualSWMarkers...)
	vanillaManualForbid(t, "agentless vanilla manual", manual, vanillaManualResidueMarkers...)
	if n := strings.Count(manual, "workflow_mode: vanilla"); n != 1 {
		t.Fatalf("agentless vanilla workflow_mode count = %d, want 1:\n%s", n, manual)
	}

	listed := listedToolNames(t, s)
	for _, name := range hiddenSWTools(t) {
		if listed[name] {
			t.Fatalf("agentless vanilla lists gated SW tool %s", name)
		}
	}
	for _, name := range []string{"exec.shell", "exec.spawn", "exec.run"} {
		if listed[name] || s.toolAllowed(name) {
			t.Fatalf("agentless vanilla re-enabled %s (listed=%v allowed=%v)", name, listed[name], s.toolAllowed(name))
		}
	}
	raw := callToolOnce(t, s, 3, "exec.shell", map[string]any{"cmd": "echo vanilla-sentinel", "session_key": key})
	if !strings.Contains(raw, "agentless mode disables") || strings.Contains(raw, "unavailable in vanilla mode") {
		t.Fatalf("agentless vanilla exec.shell denial changed shape: %s", raw)
	}
}

// TestVanillaWorkflowModeWhiteboardSidecarManual exercises the conditional
// whiteboard section in both forms: a direct lead gets the short vanilla
// whiteboard part, while a board-sidecar lead gets the vanilla execute
// guide instead — never the direct update wording, and never SW sections.
func TestVanillaWorkflowModeWhiteboardSidecarManual(t *testing.T) {
	f := newExecuteFixture(t)
	opts := f.server.configOptions()
	resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)
	for _, key := range []string{wsconfig.ItemWorkflowWhiteboardEnabled, wsconfig.ItemWorkflowTrackerEnabled} {
		if err := resolver.Set(key, "on", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	if path, err := wsconfig.GlobalPath(opts); err == nil {
		wsconfig.InvalidatePath(path)
	}
	render := HostedRender{
		Harness: "claude", PlaybookCommands: true, WorkflowMode: wsflowmode.ModeVanilla,
		Records: f.owner, Boards: f.boards, Conversation: wsmailbox.ReplyID(f.key),
	}
	t.Cleanup(func() { drainMCPBackground(t) })
	sidecar, err := RenderLeadManual(f.server.environ(), f.root, render, f.key)
	if err != nil {
		t.Fatal(err)
	}
	vanillaManualRequire(t, "vanilla sidecar manual", sidecar,
		"### Whiteboard",
		"whiteboard.execute",
		"board_index",
		"Never replay.",
		"### Tracker",
		"Personal and team tasks and topics.",
	)
	vanillaManualForbid(t, "vanilla sidecar manual", sidecar,
		"whiteboard.update` per turn",
		"Send one `",
	)
	vanillaManualForbid(t, "vanilla sidecar manual", sidecar, vanillaManualSWMarkers...)
	vanillaManualForbid(t, "vanilla sidecar manual", sidecar, vanillaManualResidueMarkers...)

	// Direct control: with the sidecar opt-in off, the same vanilla render
	// carries the direct whiteboard part and no execute routing.
	f.owner.mu.Lock()
	f.owner.lead.BoardSidecarEnabled = false
	f.owner.mu.Unlock()
	t.Cleanup(func() { drainMCPBackground(t) })
	direct, err := RenderLeadManual(f.server.environ(), f.root, render, f.key)
	if err != nil {
		t.Fatal(err)
	}
	vanillaManualRequire(t, "vanilla direct manual", direct,
		"### Whiteboard",
		"whiteboard.update` per turn",
		"### Tracker",
	)
	vanillaManualForbid(t, "vanilla direct manual", direct, "Route with `board_index`")
	vanillaManualForbid(t, "vanilla direct manual", direct, vanillaManualSWMarkers...)
}

// TestVanillaOccupiedRootWorkflowModeManual proves the occupied-root and
// stale-bootstrap banners are suppressed in vanilla launch/restore/manual
// surfaces while the wsflow control on the identical impl/* checkout keeps
// both standing banners.
func TestVanillaOccupiedRootWorkflowModeManual(t *testing.T) {
	t.Parallel()
	env, _, _ := vanillaManualModeEnv(t)
	root := t.TempDir()
	initGit(t, root)
	runGit(t, root, "checkout", "-b", "impl/main/standing")
	mustWrite(t, root, "AGENTS.md", "<!-- Template Version: v0001 -->\n")
	mustWrite(t, root, "ai-docs/manuals/standing.md", "---\nsummary: Standing context\n---\n")

	base := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	t.Cleanup(base.Close)
	key, _ := parseLoginResponse(t, callLogin(t, base, 1, root, nil))
	callToolWithKey(t, base, 2, key, "note.write", map[string]any{
		"layer": "worktree",
		"notes": []any{map[string]any{"key": "standing.note", "value": "current standing body"}},
	})

	renderVanilla := HostedRender{Harness: "claude", WorkflowMode: wsflowmode.ModeVanilla}
	renderWSFlow := HostedRender{Harness: "claude"}
	for _, tc := range []struct {
		label   string
		render  HostedRender
		vanilla bool
	}{
		{"vanilla", renderVanilla, true},
		{"wsflow", renderWSFlow, false},
	} {
		t.Cleanup(func() { drainMCPBackground(t) })
		start, err := RenderHostedLeadStartState(env, root, tc.render, key)
		if err != nil {
			t.Fatalf("%s launch state: %v", tc.label, err)
		}
		t.Cleanup(func() { drainMCPBackground(t) })
		restore, err := RenderHostedRestoreBundle(env, root, tc.render, key, "compaction", nil)
		if err != nil {
			t.Fatalf("%s restore bundle: %v", tc.label, err)
		}
		for surface, text := range map[string]string{"launch": start.Text, "restore": restore} {
			label := fmt.Sprintf("%s occupied-root %s", tc.label, surface)
			vanillaManualRequire(t, label, text, "# Manuals", "standing.md", "# Notes", "current standing body")
			if tc.vanilla {
				vanillaManualForbid(t, label, text, "**Occupied root.**", "Bootstrap template is stale")
			} else {
				vanillaManualRequire(t, label, text, "**Occupied root.**", "Bootstrap template is stale")
			}
		}
	}

	vanillaSrv := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env, WorkflowMode: wsflowmode.ModeVanilla})
	t.Cleanup(vanillaSrv.Close)
	manual := callToolWithKey(t, vanillaSrv, 1, key, "workflow_manual", nil)
	vanillaManualForbid(t, "vanilla occupied-root manual", manual, "**Occupied root.**", "Bootstrap template is stale")
	vanillaManualForbid(t, "vanilla occupied-root manual", manual, vanillaManualSWMarkers...)
}
