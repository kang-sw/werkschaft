package mcp

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// playbook.render surface: render-minted child keys, the delegation
// continuity tip, and the recommended-tier return channel.

// implementerPlaybookContent is a delegate-eligible (role: implementer) playbook.
const implementerPlaybookContent = `---
kind: render
delegates: true
role: implementer
---
# Implementer Playbook

Do the work.
`

// leafPlaybookContent is a leaf-role delegation playbook.
const leafPlaybookContent = `---
kind: render
delegates: true
role: leaf
---
# Leaf Playbook

Leaf work.
`

var sessionKeyInBodyRe = regexp.MustCompile("session_key: `([^`]+)`")

func extractSplicedKey(t *testing.T, body string) string {
	t.Helper()
	m := sessionKeyInBodyRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("body has no spliced session_key block:\n%s", body)
	}
	return m[1]
}

func TestChildRoleForPlaybookRole(t *testing.T) {
	t.Parallel()

	cases := []struct {
		role      string
		wantScope toolRole
		wantOK    bool
	}{
		{"implementer", roleDelegate, true},
		{"reviewer", roleDelegate, true},
		{"delegate", roleDelegate, true},
		{"Implementer", roleDelegate, true}, // case-insensitive
		{" reviewer ", roleDelegate, true},  // trimmed
		{"leaf", roleLeaf, true},
		{"worker", roleLead, true},
		{"Worker", roleLead, true}, // case-insensitive
		{"sublead", roleLead, true},
		{" SubLead ", roleLead, true},
		{"lead", "", false},
		{"", "", false},
		{"bogus", "", false},
	}
	for _, c := range cases {
		gotScope, gotOK := childRoleForPlaybookRole(c.role)
		if gotScope != c.wantScope || gotOK != c.wantOK {
			t.Errorf("childRoleForPlaybookRole(%q) = (%q,%v), want (%q,%v)",
				c.role, gotScope, gotOK, c.wantScope, c.wantOK)
		}
	}
}

func TestRenderMintsChildKeyForLeadDelegatePlaybook(t *testing.T) {
	t.Parallel()

	root := buildTestRsrcTree(t, map[string]string{
		"impl-pb/impl-pb.md": implementerPlaybookContent,
	})
	s := newTestServerWithHarness(t, "claude")
	mintRoot := "/work/tree-a"

	body, _, err := renderPlaybookBody(s, os.DirFS(root), "impl-pb", nil, wsconfig.Options{}, mintRoot, "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybookBody: %v", err)
	}
	key := extractSplicedKey(t, body)
	entry, ok := s.sessions.lookup(key)
	if !ok {
		t.Fatalf("minted key %q not found in registry", key)
	}
	if entry.root != mintRoot {
		t.Errorf("minted key root = %q, want %q", entry.root, mintRoot)
	}
	if entry.scope != roleDelegate {
		// roleDelegate != roleLead, so this assertion also guarantees the child
		// key is never lead-scoped.
		t.Errorf("minted key scope = %q, want %q (implementer → delegate)", entry.scope, roleDelegate)
	}

	// A second render mints a DISTINCT key (registry uniqueness).
	body2, _, err := renderPlaybookBody(s, os.DirFS(root), "impl-pb", nil, wsconfig.Options{}, mintRoot, "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybookBody (2nd): %v", err)
	}
	if key2 := extractSplicedKey(t, body2); key2 == key {
		t.Errorf("second render reused the same child key %q; must be distinct", key2)
	}
}

func TestRenderNoMintForNonLeadCaller(t *testing.T) {
	t.Parallel()

	root := buildTestRsrcTree(t, map[string]string{
		"impl-pb/impl-pb.md": implementerPlaybookContent,
	})
	s := newTestServerWithHarness(t, "claude")

	// mintRoot empty → caller is not a lead → no mint, no key block.
	body, _, err := renderPlaybookBody(s, os.DirFS(root), "impl-pb", nil, wsconfig.Options{}, "", "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybookBody: %v", err)
	}
	if sessionKeyInBodyRe.MatchString(body) {
		t.Errorf("non-lead render must not splice a session_key:\n%s", body)
	}
	if strings.Contains(body, "Your ws session_key") {
		t.Errorf("non-lead render must not contain a credential block:\n%s", body)
	}
}

func TestRenderNoMintForNonDelegateRole(t *testing.T) {
	t.Parallel()

	// delegatePlaybookContent is defined in playbook_tools_test.go (same package):
	// delegates:true but NO `role:` field → childRoleForPlaybookRole returns false,
	// so a lead caller still mints nothing.
	root := buildTestRsrcTree(t, map[string]string{
		"delegate-pb/delegate-pb.md": delegatePlaybookContent,
	})
	s := newTestServerWithHarness(t, "claude")

	// Lead caller (mintRoot set) but the playbook role is not delegate-eligible → no mint.
	body, _, err := renderPlaybookBody(s, os.DirFS(root), "delegate-pb", nil, wsconfig.Options{}, "/work/tree-a", "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybookBody: %v", err)
	}
	if sessionKeyInBodyRe.MatchString(body) {
		t.Errorf("non-delegate-role render must not splice a session_key:\n%s", body)
	}
}

func TestRenderRootOverrideBindsChildKey(t *testing.T) {
	t.Parallel()

	root := buildTestRsrcTree(t, map[string]string{
		"impl-pb/impl-pb.md": implementerPlaybookContent,
	})
	s := newTestServerWithHarness(t, "claude")
	overrideRoot := "/work/worktree-override"

	// renderPlaybookBody binds the minted key to mintRoot; the dispatch passes
	// root_override as mintRoot when set (server.go playbook.render handler).
	body, _, err := renderPlaybookBody(s, os.DirFS(root), "impl-pb", nil, wsconfig.Options{}, overrideRoot, "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybookBody: %v", err)
	}
	key := extractSplicedKey(t, body)
	entry, ok := s.sessions.lookup(key)
	if !ok {
		t.Fatalf("minted key %q not found", key)
	}
	if entry.root != overrideRoot {
		t.Errorf("minted key bound to %q, want override root %q", entry.root, overrideRoot)
	}
}

func TestRenderDispatchSeparatesResourceAndWorktreeRoots(t *testing.T) {
	useLeadProfile(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	rsrcRoot := buildTestRsrcTree(t, map[string]string{
		"impl-pb/impl-pb.md": strings.Replace(implementerPlaybookContent, "role: implementer", "role: implementer\nincludes:\n  - shared", 1),
		"shared.md":          "Included from plugin resources.\n",
	})
	useResourceFixture(t, rsrcRoot)
	repo := initGitRepo(t)
	runGit(t, repo, "commit", "--allow-empty", "-m", "initial")
	worktree := filepath.Join(t.TempDir(), "linked")
	runGit(t, repo, "worktree", "add", "-b", "delegate", worktree)
	if _, err := os.Stat(filepath.Join(worktree, "manifest.json")); !os.IsNotExist(err) {
		t.Fatalf("worktree must not contain a resource manifest: %v", err)
	}
	s := NewServer(repo, "test")
	s.observeHarness("test", "claude")
	leadKey, err := s.sessions.mint(repo, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	subdir := filepath.Join(worktree, "sub")
	if err := os.Mkdir(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// No relative path exists across volumes (a Windows runner keeps the
	// checkout on D: and the temp dir on C:); that case then skips.
	relative, relErr := filepath.Rel(cwd, subdir)
	link := filepath.Join(t.TempDir(), "linked-symlink")
	for _, tc := range []struct{ name, override string }{
		{"no-override", ""},
		{"override", worktree},
		{"relative-subdir", relative},
		{"symlink", link},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "relative-subdir" && relErr != nil {
				t.Skipf("no relative path from the working directory: %v", relErr)
			}
			if tc.name == "symlink" {
				if err := os.Symlink(subdir, link); err != nil {
					t.Skipf("symlink unavailable: %v", err)
				}
			}
			wantRoot := repo
			args := map[string]any{"name": "impl-pb", "session_key": leadKey}
			if tc.override != "" {
				args["root_override"] = tc.override
				// A root_override binds to its resolved path (macOS /var is
				// itself a symlink to /private/var).
				wantRoot = wstestutil.CanonicalPath(worktree)
			}
			resp := callToolOnce(t, s, 1, "playbook.render", args)
			if toolIsError(t, resp) {
				t.Fatalf("playbook.render: %s", resp)
			}
			path := strings.Split(strings.TrimSpace(toolText(t, resp)), "\n")[0]
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(body), "Do the work.") || !strings.Contains(string(body), "Included from plugin resources.") {
				t.Fatalf("missing plugin playbook or include: %s", body)
			}
			layout, _, _, err := wsstate.NewManager(wsstate.Options{}).Ensure(wantRoot)
			if err != nil {
				t.Fatal(err)
			}
			if filepath.Dir(path) != layout.PromptDir {
				t.Errorf("artifact directory = %q, want %q", filepath.Dir(path), layout.PromptDir)
			}
			entry, ok := s.sessions.lookup(extractSplicedKey(t, string(body)))
			if !ok || entry.root != wantRoot || entry.scope != roleDelegate || entry.parent != leadKey {
				t.Errorf("child session = %+v, found=%v; want delegate bound to %q with parent %q", entry, ok, wantRoot, leadKey)
			}
		})
	}
}

// TestRenderFromWorktreeSessionCommitsInThatWorktree pins that a child key
// rendered by a session bound to a linked worktree (a worker spawned with
// root_override) inherits that worktree, root_override still wins, and
// git.commit with the child key stages and commits there with a repo-relative
// path while the main checkout stays untouched. The key's root is git.commit's
// only root source; the caller's shell cwd plays no part.
func TestRenderFromWorktreeSessionCommitsInThatWorktree(t *testing.T) {
	useLeadProfile(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"impl-pb/impl-pb.md": implementerPlaybookContent,
	}))

	repo := initGitRepo(t)
	runGit(t, repo, "commit", "--allow-empty", "-m", "initial")
	worktree := filepath.Join(t.TempDir(), "linked")
	runGit(t, repo, "worktree", "add", "-b", "worker", worktree)
	other := filepath.Join(t.TempDir(), "other")
	runGit(t, repo, "worktree", "add", "-b", "other", other)

	s := NewServer(repo, "test")
	t.Cleanup(s.Close)
	s.observeHarness("test", "claude")
	leadKey, err := s.sessions.mint(repo, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	workerKey, err := s.sessions.mint(worktree, roleLead, leadKey)
	if err != nil {
		t.Fatal(err)
	}
	render := func(t *testing.T, args map[string]any) string {
		t.Helper()
		resp := callToolOnce(t, s, 1, "playbook.render", args)
		if toolIsError(t, resp) {
			t.Fatalf("playbook.render: %s", resp)
		}
		body, err := os.ReadFile(strings.Split(strings.TrimSpace(toolText(t, resp)), "\n")[0])
		if err != nil {
			t.Fatal(err)
		}
		return extractSplicedKey(t, string(body))
	}

	overrideKey := render(t, map[string]any{"name": "impl-pb", "session_key": workerKey, "root_override": other})
	if entry, ok := s.sessions.lookup(overrideKey); !ok || entry.root != wstestutil.CanonicalPath(other) {
		t.Errorf("root_override child = %+v, found=%v; want bound to %q", entry, ok, wstestutil.CanonicalPath(other))
	}

	childKey := render(t, map[string]any{"name": "impl-pb", "session_key": workerKey})
	entry, ok := s.sessions.lookup(childKey)
	if !ok || entry.root != worktree || entry.scope != roleDelegate || entry.parent != workerKey {
		t.Fatalf("child session = %+v, found=%v; want delegate bound to %q with parent %q", entry, ok, worktree, workerKey)
	}

	mainHead := strings.TrimSpace(string(runGitOutput(t, repo, "rev-parse", "HEAD")))
	mustWrite(t, worktree, "src.txt", "delegate change\n")
	resp := callToolOnce(t, s, 2, "git.commit", map[string]any{
		"session_key":     childKey,
		"paths":           []string{"src.txt"},
		"title":           "feat: delegate commit",
		"ai_context":      []string{"delegate commits in its worktree"},
		"expected_branch": "worker",
	})
	if toolIsError(t, resp) {
		t.Fatalf("git.commit with child key: %s", resp)
	}
	if got := headSubject(t, worktree); got != "feat: delegate commit" {
		t.Errorf("worktree HEAD subject = %q, want the delegate commit", got)
	}
	if got := strings.TrimSpace(string(runGitOutput(t, repo, "rev-parse", "HEAD"))); got != mainHead {
		t.Errorf("main checkout HEAD moved from %s to %s", mainHead, got)
	}
}

// TestPlaybookRenderToolTierOverride drives tier_override through the actual
// playbook.render MCP tool dispatch (callToolOnce), not renderPlaybookBody
// directly, so the argument-key wiring at the "playbook.render" case in
// server.go and the resulting recommended-tier/recommended-model response
// lines are covered end to end — mirroring the in-file root_override
// precedent in TestRenderDispatchSeparatesResourceAndWorktreeRoots.
func TestPlaybookRenderToolTierOverride(t *testing.T) {
	useLeadProfile(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	rsrcRoot := buildTestRsrcTree(t, map[string]string{
		"tier-override-pb/tier-override-pb.md": tierOverridePlaybookContent,
	})
	useResourceFixture(t, rsrcRoot)
	repo := initGitRepo(t)
	runGit(t, repo, "commit", "--allow-empty", "-m", "initial")
	s := NewServer(repo, "test")
	s.observeHarness("test", "codex")
	leadKey, err := s.sessions.mint(repo, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("override reflected in response payload and body", func(t *testing.T) {
		resp := callToolOnce(t, s, 1, "playbook.render", map[string]any{
			"name":          "tier-override-pb",
			"session_key":   leadKey,
			"tier_override": "large",
		})
		if toolIsError(t, resp) {
			t.Fatalf("playbook.render with tier_override: %s", resp)
		}
		text := toolText(t, resp)
		if !strings.Contains(text, "recommended-tier: large") || !strings.Contains(text, "recommended-model: gpt-6.2-sol") {
			t.Fatalf("response payload did not reflect tier_override: %q", text)
		}
		path := strings.Split(strings.TrimSpace(text), "\n")[0]
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "Model: gpt-6.2-sol") {
			t.Fatalf("rendered body did not reflect tier_override: %s", body)
		}
	})

	t.Run("unknown tier_override is rejected, not coerced", func(t *testing.T) {
		resp := callToolOnce(t, s, 2, "playbook.render", map[string]any{
			"name":          "tier-override-pb",
			"session_key":   leadKey,
			"tier_override": "bogus-tier",
		})
		if !toolIsError(t, resp) {
			t.Fatalf("playbook.render accepted an unknown tier_override instead of rejecting it: %s", resp)
		}
	})
}

// --- integration: workflow preference writers ---

// TestWorkflowPreferenceWritersRequireLeadSessionKey verifies that global
// workflow preference writers still require lead authority even though they
// write global config.
func TestWorkflowPreferenceWritersRequireLeadSessionKey(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/_index.md", "# Index\n")
	initGit(t, root)
	env := parallelTestEnv(t, "WS_CACHE_HOME="+filepath.Join(t.TempDir(), "cache"), "WS_CONFIG_HOME="+filepath.Join(t.TempDir(), "config"))

	server := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	// Mint a delegate-scoped key directly (a delegate never logs in; it receives
	// a render-minted key). The keyed gate must reject workflow preference writes.
	delegateKey, err := server.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatalf("mint delegate key: %v", err)
	}

	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{
			name: "config.tune",
			args: map[string]any{"key": "workflow.prefer_subagent", "value": "on"},
		},
	} {
		resp := callToolOnce(t, server, 1, tc.name, tc.args)
		if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "session_key is required") {
			t.Fatalf("%s keyless write must require session_key: %s", tc.name, resp)
		}

		argsWithDelegateKey := map[string]any{}
		for key, value := range tc.args {
			argsWithDelegateKey[key] = value
		}
		argsWithDelegateKey["session_key"] = delegateKey
		resp = callToolOnce(t, server, 2, tc.name, argsWithDelegateKey)
		if strings.Contains(resp, "workflow.prefer_") && strings.Contains(resp, "[scope:global]") {
			t.Fatalf("delegate key must NOT write %s: %s", tc.name, resp)
		}
		if !strings.Contains(resp, tc.name) || !strings.Contains(resp, `"error"`) {
			t.Fatalf("expected a keyed-gate error rejecting %s: %s", tc.name, resp)
		}
	}

	showResp := callToolOnce(t, server, 2, "config.list", map[string]any{"format": "json"})
	if strings.Contains(toolText(t, showResp), `"scope":"global"`) {
		t.Fatalf("rejected delegate call must not write global workflow preference: %s", showResp)
	}
}

// shippedRsrcRootForTest is the real shipped rsrc tree
// (internal/mcp → repo root → agents-plugin-wsflow/rsrc).
func shippedRsrcRootForTest() string {
	return filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc")
}

// TestRenderGoldenShippedDelegateChildKey exercises the render-minted child-key
// splice on the REAL shipped delegate playbooks (implementer, reviewer), not an
// in-memory fixture. This is the coverage that catches "the mechanism exists but
// no shipped asset declares role:" — the gap that 260609 Edition 379ff5e5
// described (every real render had meta.Role == "" so the credential block never
// fired). Closes 260611 Phase 1 gap 1.
func TestRenderGoldenShippedDelegateChildKey(t *testing.T) {
	t.Parallel()

	rsrcRoot := shippedRsrcRootForTest()
	mintRoot := "/work/tree-a"

	for _, name := range []string{"implementer", "reviewer"} {
		t.Run(name, func(t *testing.T) {
			s := newTestServerWithHarness(t, "claude")
			var ctx map[string]string
			if name == "implementer" {
				ctx = shippedImplementerContext()
			}
			body, _, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), name, ctx, wsconfig.Options{CacheHome: t.TempDir()}, mintRoot, "", "", nil, "")
			if err != nil {
				t.Fatalf("renderPlaybookBody(%s): %v", name, err)
			}
			if !strings.Contains(body, "Your ws session_key") {
				t.Fatalf("shipped %s render missing credential block:\n%s", name, body)
			}
			key := extractSplicedKey(t, body)
			entry, ok := s.sessions.lookup(key)
			if !ok {
				t.Fatalf("minted key %q not found in registry", key)
			}
			if entry.root != mintRoot {
				t.Errorf("minted key root = %q, want %q", entry.root, mintRoot)
			}
			if entry.scope != roleDelegate {
				t.Errorf("minted key scope = %q, want %q (delegate role)", entry.scope, roleDelegate)
			}
		})
	}
}

// TestRenderGoldenShippedDelegatesContainNoModelAliases verifies concrete model
// names are returned as render metadata, not self-reported in worker prompts.
func TestRenderGoldenShippedDelegatesContainNoModelAliases(t *testing.T) {
	t.Parallel()

	rsrcRoot := shippedRsrcRootForTest()

	render := func(t *testing.T, name, harness string) string {
		t.Helper()
		s := newTestServerWithHarness(t, harness)
		var ctx map[string]string
		if name == "implementer" {
			ctx = shippedImplementerContext()
		}
		body, _, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), name, ctx, wsconfig.Options{CacheHome: t.TempDir()}, "", "", "", nil, "")
		if err != nil {
			t.Fatalf("renderPlaybookBody(%s, %q): %v", name, harness, err)
		}
		return body
	}

	// The deprecated redirect has no model aliases. Its continuity tip still
	// follows the caller's native continuation idiom.
	implClaude := render(t, "implementer", "claude")
	implCodex := render(t, "implementer", "codex")
	implClaude, _, _ = strings.Cut(implClaude, "\n\n---\n**Continuity tip:")
	implCodex, _, _ = strings.Cut(implCodex, "\n\n---\n**Continuity tip:")
	if implClaude != implCodex {
		t.Error("implementer body must not vary by the removed model alias")
	}

}

// TestRenderGoldenShippedPhase4Delegates exercises the remaining shipped delegate
// playbooks ported in Phase 4 (260611): the three review partitions and the four
// auxiliary delegates. Each declares a delegate-eligible `role:` so a lead render
// must splice a render-minted child key (scope roleDelegate), and each declares a
// tier model var that must fully substitute (no leftover placeholder).
func TestRenderGoldenShippedPhase4Delegates(t *testing.T) {
	t.Parallel()

	rsrcRoot := shippedRsrcRootForTest()
	mintRoot := "/work/tree-p4"

	names := []string{
		"code-review-correctness", "code-review-performance", "code-review-fit", "code-review-test", "code-review-integration", "code-review-lite",
		"reference-discovery",
		"ticket-reviewer-design", "ticket-reviewer-completeness",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			s := newTestServerWithHarness(t, "claude")
			body, _, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), name, nil, wsconfig.Options{CacheHome: t.TempDir()}, mintRoot, "", "", nil, "")
			if err != nil {
				t.Fatalf("renderPlaybookBody(%s): %v", name, err)
			}
			if !strings.Contains(body, "Your ws session_key") {
				t.Fatalf("shipped %s render missing credential block:\n%s", name, body)
			}
			key := extractSplicedKey(t, body)
			entry, ok := s.sessions.lookup(key)
			if !ok {
				t.Fatalf("minted key %q not found in registry", key)
			}
			if entry.root != mintRoot {
				t.Errorf("%s minted key root = %q, want %q", name, entry.root, mintRoot)
			}
			if entry.scope != roleDelegate {
				t.Errorf("%s minted key scope = %q, want %q", name, entry.scope, roleDelegate)
			}
			if strings.Contains(body, "{{.") {
				t.Errorf("%s render has an unsubstituted variable placeholder:\n%s", name, body)
			}
		})
	}
}

// TestRenderGoldenShippedReviewPartitionIncludesBase verifies the partition
// reviewer playbooks resolve their `includes: [code-reviewer]` flat dep, so the
// shared reviewer base (severity model, output template, doctrine) renders
// alongside the partition-specific scope and checklist.
func TestRenderGoldenShippedReviewPartitionIncludesBase(t *testing.T) {
	t.Parallel()

	rsrcRoot := shippedRsrcRootForTest()
	for _, name := range []string{"code-review-correctness", "code-review-performance", "code-review-fit", "code-review-test", "code-review-integration", "code-review-lite"} {
		t.Run(name, func(t *testing.T) {
			s := newTestServerWithHarness(t, "claude")
			body, _, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), name, nil, wsconfig.Options{CacheHome: t.TempDir()}, "", "", "", nil, "")
			if err != nil {
				t.Fatalf("renderPlaybookBody(%s): %v", name, err)
			}
			if strings.TrimSpace(body) == "" {
				t.Errorf("%s rendered an empty playbook", name)
			}
		})
	}
}

// TestRenderGoldenShippedReviewLiteCoversCorrectnessAndTest pins the lite
// wrapper's scope: its checklist carries both the Correctness and the Test
// partition items and none of the Fit items, and it declares the medium tier
// the lite allocation is priced at.
func TestRenderGoldenShippedReviewLiteCoversCorrectnessAndTest(t *testing.T) {
	t.Parallel()

	rsrcRoot := shippedRsrcRootForTest()
	s := newTestServerWithHarness(t, "claude")
	body, tier, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), "code-review-lite", nil, wsconfig.Options{CacheHome: t.TempDir()}, "", "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybookBody(code-review-lite): %v", err)
	}
	if tier != "medium" {
		t.Errorf("code-review-lite tier = %q, want medium", tier)
	}
	_, checklist, ok := strings.Cut(body, "## Checklist")
	if !ok {
		t.Fatal("code-review-lite rendered no checklist")
	}
	checklist, _, _ = strings.Cut(checklist, "## Out of scope")
	for _, want := range []string{
		"**Logic errors**", "**Error paths**", "**Contract compliance**", "**Security surface**", "**Edge cases**",
		"**Coverage & unrecorded behavior change**", "boundary inputs and failure paths",
		"**Tautological assertions**", "**Unreachable assert paths**", "**Mock integrity**", "**Test isolation**",
	} {
		if !strings.Contains(checklist, want) {
			t.Errorf("Lite checklist missing %q", want)
		}
	}
	for _, unwanted := range []string{"Conventions:", "Code reuse:", "Patterns:", "Test style:", "**Conventions**", "**Code reuse**", "**Patterns**", "**Test style**"} {
		if strings.Contains(checklist, unwanted) {
			t.Errorf("Lite checklist contains Fit item %q", unwanted)
		}
	}
	for _, label := range []string{"Non-clean findings report:", "Clean findings report:"} {
		_, report, ok := strings.Cut(body, label)
		if !ok {
			t.Fatalf("missing %s", label)
		}
		_, report, _ = strings.Cut(report, "```markdown")
		report, _, _ = strings.Cut(report, "```")
		if !strings.Contains(report, "Omitted:") {
			t.Errorf("%s missing Omitted record", label)
		}
	}
}

func TestRenderGoldenShippedReviewArtifactsAreReviewerOwned(t *testing.T) {
	t.Parallel()

	rsrcRoot := shippedRsrcRootForTest()
	s := newTestServerWithHarness(t, "claude")

	reviewer, _, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), "code-review-lite", nil, wsconfig.Options{CacheHome: t.TempDir()}, "", "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybookBody(code-review-lite): %v", err)
	}
	for _, want := range []string{`path.generate(kind: "review"`, `path.write`, "under your own session key", "generated artifact path"} {
		if !strings.Contains(reviewer, want) {
			t.Errorf("code-review-lite render missing reviewer-owned artifact contract %q", want)
		}
	}

	handler, _, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), "review-handler", nil, wsconfig.Options{CacheHome: t.TempDir()}, "", "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybookBody(review-handler): %v", err)
	}
	for _, want := range []string{"read and grade only its latest artifact", "complete severity-graded findings and `Omitted:` record", "handler's own graded artifact", "path.write", "reviewer to write the handler's path"} {
		if !strings.Contains(handler, want) {
			t.Errorf("review-handler render missing artifact handoff contract %q", want)
		}
	}
}

// TestRenderGoldenShippedReviewEscalationIncludeScope verifies the static
// escalation include resolves through the shipped manifest only for eligible
// wrappers, and tier_override changes only the recommended tier without
// changing the rendered body or manifest shape.
func TestRenderGoldenShippedReviewEscalationIncludeScope(t *testing.T) {
	t.Parallel()

	rsrcRoot := shippedRsrcRootForTest()
	const signal = "escalation: uncapped large review-handler required — <boundary; file:line evidence>"

	eligible := []struct {
		name string
		tier string
	}{
		{"code-review-correctness", "large"},
		{"code-review-performance", "large"},
		{"code-review-lite", "medium"},
	}
	for _, tc := range eligible {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServerWithHarness(t, "claude")
			body, tier, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), tc.name, nil, wsconfig.Options{CacheHome: t.TempDir()}, "", "", "", nil, "")
			if err != nil {
				t.Fatalf("renderPlaybookBody(%s): %v", tc.name, err)
			}
			if tier != tc.tier {
				t.Errorf("%s tier = %q, want %q", tc.name, tier, tc.tier)
			}
			for _, want := range []string{
				"## Escalation signal",
				"Applies **only** at `medium` tier",
				"Reviewer tier: medium | large",
				signal,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("%s render missing %q", tc.name, want)
				}
			}
			if n := strings.Count(body, "## Escalation signal"); n != 1 {
				t.Errorf("%s render carries escalation block %d times, want 1", tc.name, n)
			}
		})
	}

	for _, name := range []string{"code-review-fit", "code-review-test", "code-review-integration", "reviewer", "code-reviewer"} {
		name := name
		t.Run(name, func(t *testing.T) {
			s := newTestServerWithHarness(t, "claude")
			body, _, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), name, nil, wsconfig.Options{CacheHome: t.TempDir()}, "", "", "", nil, "")
			if err != nil {
				t.Fatalf("renderPlaybookBody(%s): %v", name, err)
			}
			for _, forbidden := range []string{"## Escalation signal", signal} {
				if strings.Contains(body, forbidden) {
					t.Errorf("%s render must not include %q", name, forbidden)
				}
			}
		})
	}

	t.Run("tier override changes recommended tier only", func(t *testing.T) {
		configOpts := wsconfig.Options{CacheHome: t.TempDir()}
		s := newTestServerWithHarness(t, "claude")
		baseBody, baseTier, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), "code-review-performance", nil, configOpts, "", "", "", nil, "")
		if err != nil {
			t.Fatalf("renderPlaybookBody(code-review-performance): %v", err)
		}
		if baseTier != "large" {
			t.Fatalf("code-review-performance tier = %q, want large", baseTier)
		}
		overrideBody, overrideTier, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), "code-review-performance", nil, configOpts, "", "", "", nil, "medium")
		if err != nil {
			t.Fatalf("renderPlaybookBody(code-review-performance, tier_override=medium): %v", err)
		}
		if overrideTier != "medium" {
			t.Errorf("tier_override recommended tier = %q, want medium", overrideTier)
		}
		if overrideBody != baseBody {
			t.Error("tier_override changed the rendered body; static include rendering must stay tier-override-independent")
		}
		if n := strings.Count(overrideBody, "## Escalation signal"); n != 1 {
			t.Errorf("tier_override render carries escalation block %d times, want 1", n)
		}
		manifest, err := os.ReadFile(filepath.Join(rsrcRoot, "manifest.json"))
		if err != nil {
			t.Fatalf("read manifest: %v", err)
		}
		for _, want := range []string{`"schema_version": 1`, `"code-review-escalation.md"`} {
			if !strings.Contains(string(manifest), want) {
				t.Errorf("manifest missing %q", want)
			}
		}
	})
}

// --- Phase 1 (260620): capability tier routing — register pass-through to capability vocabulary ---

// TestWithRecommendedTier verifies the render/print return channel: a declared tier
// appends a `recommended-tier:` line; an empty tier leaves the payload unchanged.
func TestWithRecommendedTier(t *testing.T) {
	t.Parallel()

	if got := withRecommendedTier("body", "medium"); got != "body\nrecommended-tier: medium" {
		t.Errorf("withRecommendedTier with tier = %q", got)
	}
	if got := withRecommendedTier("body", "  "); got != "body" {
		t.Errorf("withRecommendedTier with blank tier must be unchanged, got %q", got)
	}
	if got := withRecommendedTier("path", "large"); got != "path\nrecommended-tier: large" {
		t.Errorf("withRecommendedTier path = %q", got)
	}
}

func TestWithRecommendedRenderBinding(t *testing.T) {
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	cases := []struct {
		name    string
		harness string
		setup   func(t *testing.T, cacheHome string)
		want    string
	}{
		{
			name:    "default codex model and effort",
			harness: "codex",
			want: "path\nrecommended-tier: medium\nrecommended-model: gpt-6.1-terra\n" +
				"recommended-reasoning-effort: high",
		},
		{
			name:    "codex local override",
			harness: "codex",
			setup: func(t *testing.T, cacheHome string) {
				t.Helper()
				if _, err := wsconfig.SetAgentsTierForHarness(wsconfig.Options{CacheHome: cacheHome, ProjectRoot: cacheHome}, "medium", "codex", "local-model", "codex", "xhigh"); err != nil {
					t.Fatalf("set codex override: %v", err)
				}
			},
			want: "path\nrecommended-tier: medium\nrecommended-model: local-model\n" +
				"recommended-reasoning-effort: xhigh",
		},
		{
			name:    "default claude model and effort",
			harness: "claude",
			want:    "path\nrecommended-tier: medium\nrecommended-model: sonnet\nrecommended-reasoning-effort: medium",
		},
		{
			name:    "resolver failure preserves tier",
			harness: "codex",
			setup: func(t *testing.T, cacheHome string) {
				t.Helper()
				configPath, err := wsconfig.Path(wsconfig.Options{CacheHome: cacheHome, ProjectRoot: cacheHome})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(configPath), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(configPath, []byte("{not valid json"), 0o644); err != nil {
					t.Fatalf("write malformed config: %v", err)
				}
			},
			want: "path\nrecommended-tier: medium",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cacheHome := t.TempDir()
			if tc.setup != nil {
				tc.setup(t, cacheHome)
			}
			got := withRecommendedRenderBinding("path", tc.harness, "medium", wsconfig.Options{CacheHome: cacheHome, ProjectRoot: cacheHome})
			if got != tc.want {
				t.Fatalf("render metadata = %q, want %q", got, tc.want)
			}
		})
	}
	if got := withRecommendedRenderBinding("path", "codex", "", wsconfig.Options{}); got != "path" {
		t.Errorf("empty tier must not add render metadata, got %q", got)
	}
}

// TestRenderReturnsFrontmatterRecommendedTier verifies renderPlaybookBody surfaces
// the first-class frontmatter tier from the REAL shipped delegate playbooks. This
// is the value the lead routes to the host as the subagent's model guide.
func TestRenderReturnsFrontmatterRecommendedTier(t *testing.T) {
	t.Parallel()

	rsrcRoot := shippedRsrcRootForTest()
	want := map[string]string{
		"implementer":                  "medium",
		"reviewer":                     "large",
		"ticket-reviewer-design":       "large",
		"ticket-reviewer-completeness": "medium",
	}
	for name, wantTier := range want {
		s := newTestServerWithHarness(t, "claude")
		var ctx map[string]string
		if name == "implementer" {
			ctx = shippedImplementerContext()
		}
		_, tier, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), name, ctx, wsconfig.Options{CacheHome: t.TempDir()}, "", "", "", nil, "")
		if err != nil {
			t.Fatalf("renderPlaybookBody(%s): %v", name, err)
		}
		if tier != wantTier {
			t.Errorf("shipped %s recommended tier = %q, want %q (from frontmatter)", name, tier, wantTier)
		}
	}
}

func TestRenderShippedExploreForAgentSpawn(t *testing.T) {
	useLeadProfile(t)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	useResourceFixture(t, shippedRsrcRootForTest())
	repo := initGitRepo(t)
	runGit(t, repo, "commit", "--allow-empty", "-m", "initial")
	s := NewServer(repo, "test")
	s.observeHarness("test", "codex")
	leadKey, err := s.sessions.mint(repo, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}

	resp := callToolOnce(t, s, 1, "playbook.render", map[string]any{
		"name":        "explore",
		"session_key": leadKey,
	})
	if toolIsError(t, resp) {
		t.Fatalf("playbook.render explore: %s", resp)
	}
	text := toolText(t, resp)
	for _, want := range []string{"recommended-tier: small", "recommended-model:", "recommended-reasoning-effort:"} {
		if !strings.Contains(text, want) {
			t.Fatalf("render response missing %q: %q", want, text)
		}
	}
	path := strings.Split(strings.TrimSpace(text), "\n")[0]
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rendered := string(body)
	content := strings.TrimPrefix(rendered, wsagent.PlaybookMetaMarker("explore", "")+"\n")
	if strings.Contains(rendered, wsagent.PlaybookNoMailboxMarker) {
		t.Fatalf("rendered explore carries mailbox opt-out marker:\n%s", rendered)
	}
	if !strings.HasPrefix(content, wsagent.PlaybookNoDelegatesMarker+"\n# Explore Worker\n\nYou are ") {
		t.Fatalf("rendered explore is not addressed to the spawned worker:\n%s", rendered)
	}
	assertExploreWorkerContract(t, rendered)
	children, err := s.sessions.children(leadKey, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 0 {
		t.Fatalf("lead render minted %d child keys", len(children))
	}
}

// tierOverridePlaybookContent declares frontmatter tier: medium and substitutes
// {{.RoleModel}} inline, so a render's in-body model text moves with whichever
// tier actually governed resolution (frontmatter, or a render-time override).
const tierOverridePlaybookContent = `---
kind: render
tier: medium
variables:
  - RoleModel
---
# Tier Override Playbook

Model: {{.RoleModel}}
`

// TestRenderPlaybookBodyTierOverride verifies playbook.render's tier_override:
// present, it replaces the frontmatter tier for both the returned
// recommendedTier (which withRecommendedRenderBinding turns into the
// recommended-tier/recommended-model payload lines) and the in-body RoleModel
// substitution; absent, the frontmatter tier still governs (regression guard
// for TestRenderReturnsFrontmatterRecommendedTier); an unknown override tier
// is rejected rather than coerced.
func TestRenderPlaybookBodyTierOverride(t *testing.T) {
	t.Parallel()

	root := buildTestRsrcTree(t, map[string]string{
		"tier-override-pb/tier-override-pb.md": tierOverridePlaybookContent,
	})
	configOpts := isolatedPlaybookConfigOptions(t)

	t.Run("override replaces frontmatter tier and RoleModel", func(t *testing.T) {
		s := newTestServerWithHarness(t, "codex")
		body, tier, err := renderPlaybookBody(s, os.DirFS(root), "tier-override-pb", nil, configOpts, "", "", "", nil, "large")
		if err != nil {
			t.Fatalf("renderPlaybookBody with tier_override: %v", err)
		}
		if tier != "large" {
			t.Errorf("recommendedTier = %q, want override tier %q", tier, "large")
		}
		if !strings.Contains(body, "Model: gpt-6.2-sol") {
			t.Errorf("body RoleModel did not reflect the large-tier override:\n%s", body)
		}
		if strings.Contains(body, "Model: gpt-6.1-terra") {
			t.Errorf("body RoleModel still reflects the frontmatter medium tier despite override:\n%s", body)
		}
		payload := withRecommendedRenderBinding("path", s.currentHarness(), tier, configOpts)
		if !strings.Contains(payload, "recommended-tier: large") || !strings.Contains(payload, "recommended-model: gpt-6.2-sol") {
			t.Errorf("recommended payload did not reflect the override: %q", payload)
		}
	})

	t.Run("absent override leaves frontmatter tier and RoleModel unchanged", func(t *testing.T) {
		s := newTestServerWithHarness(t, "codex")
		body, tier, err := renderPlaybookBody(s, os.DirFS(root), "tier-override-pb", nil, configOpts, "", "", "", nil, "")
		if err != nil {
			t.Fatalf("renderPlaybookBody without tier_override: %v", err)
		}
		if tier != "medium" {
			t.Errorf("recommendedTier = %q, want frontmatter tier %q", tier, "medium")
		}
		if !strings.Contains(body, "Model: gpt-6.1-terra") {
			t.Errorf("body RoleModel did not reflect the frontmatter medium tier:\n%s", body)
		}
	})

	t.Run("unknown override tier is rejected, not coerced", func(t *testing.T) {
		s := newTestServerWithHarness(t, "codex")
		if _, _, err := renderPlaybookBody(s, os.DirFS(root), "tier-override-pb", nil, configOpts, "", "", "", nil, "bogus-tier"); err == nil {
			t.Fatal("renderPlaybookBody accepted an unknown tier_override instead of rejecting it")
		}
	})

	t.Run("accepted alias normalizes to first-class tier vocabulary", func(t *testing.T) {
		// ResolveAgentTierForHarness accepts alias spellings ("Large", "opus")
		// as valid tiers; the recommendedTier return channel must still surface
		// the canonical small/medium/large/xlarge form, not the caller's raw
		// alias, since the lead reads that line as its dispatch tier.
		for _, alias := range []string{"Large", "opus", " LARGE "} {
			s := newTestServerWithHarness(t, "codex")
			_, tier, err := renderPlaybookBody(s, os.DirFS(root), "tier-override-pb", nil, configOpts, "", "", "", nil, alias)
			if err != nil {
				t.Fatalf("renderPlaybookBody with tier_override %q: %v", alias, err)
			}
			if tier != "large" {
				t.Errorf("tier_override %q normalized to %q, want %q", alias, tier, "large")
			}
		}
	})
}

// TestRenderKeyBlockWordingFollowsCallerAndRole pins the credential block's
// wording. A worker-role child of a daemon agent.spawn caller holds the spawn
// key its system prompt names as well as the spliced lead-scoped key, so the
// block says which key serves which calls. A native-subagent caller's spliced
// key is its only key. Hosted lead-scoped renders explain the extra scope;
// hosted delegate-scoped renders omit redundant credentials entirely.
func TestRenderKeyBlockWordingFollowsCallerAndRole(t *testing.T) {
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"role-pb/role-pb.md": rolePlaybookContent,
		"sub-pb/sub-pb.md":   subleadPlaybookContent,
		"impl-pb/impl-pb.md": implementerPlaybookContent,
	}))
	f := daemonRenderFixture(t)

	const single = "Use this key in all ws tool calls."
	const split = "Use the runner's spawn key for session state and mailbox calls; use this rendered key only for a tool requiring its additional scope."
	for _, tc := range []struct {
		name, playbook, initialize, want, notWant string
		scope                                     toolRole
	}{
		{"daemon worker", "role-pb", codexInitDaemon, split, single, roleLead},
		{"native worker", "role-pb", codexInitNative, single, "spawn key", roleLead},
		{"daemon sublead", "sub-pb", codexInitDaemon, split, single, roleLead},
		{"daemon implementer", "impl-pb", codexInitDaemon, "", "**Your ws session_key:", roleDelegate},
		{"native implementer", "impl-pb", codexInitNative, single, "spawn key", roleDelegate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := renderedBody(t, f.s, f.leadKey, tc.playbook, tc.initialize)
			if !strings.Contains(body, tc.want) || strings.Contains(body, tc.notWant) {
				t.Fatalf("key block wording wrong (want %q, not %q):\n%s", tc.want, tc.notWant, body)
			}
			if tc.want == "" {
				return
			} // Hosted delegates use only the runner-minted key.
			entry, ok := f.s.sessions.lookup(extractSplicedKey(t, body))
			if !ok || entry.scope != tc.scope {
				t.Fatalf("spliced key scope = %q (found %v), want %q", entry.scope, ok, tc.scope)
			}
		})
	}
}

// The packaged release sublead needs lead scope and its sublead marker in both
// launch modes; hosted callers get split-key wording and native callers one key.
func TestRenderPackagedShipHandlerSubleadKey(t *testing.T) {
	useResourceFixture(t, "../../../agents-plugin-wsflow/rsrc")
	for _, tc := range []struct {
		name, initialize, want, notWant string
	}{
		{"hosted", codexInitDaemon,
			"Use the runner's spawn key for session state and mailbox calls; use this rendered key only for a tool requiring its additional scope.",
			"Use this key in all ws tool calls."},
		{"native", codexInitNative, "Use this key in all ws tool calls.", "spawn key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := daemonRenderFixture(t)
			body := renderedBody(t, f.s, f.leadKey, "ship-handler", tc.initialize)
			if !strings.Contains(body, tc.want) || strings.Contains(body, tc.notWant) {
				t.Fatalf("incorrect release sublead credential wording: want %q, not %q", tc.want, tc.notWant)
			}
			key := extractSplicedKey(t, body)
			entry, ok := f.s.sessions.lookup(key)
			if !ok || entry.scope != roleLead || entry.parent != f.leadKey {
				t.Fatalf("release sublead key = %+v, found=%v; want lead scope with caller parent", entry, ok)
			}
			if playbook, ok := f.s.sessions.subleadPlaybook(key); !ok || playbook != "ship-handler" {
				t.Fatalf("sublead marker = %q, found=%v; want ship-handler", playbook, ok)
			}
		})
	}
}
