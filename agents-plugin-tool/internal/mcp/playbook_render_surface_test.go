package mcp

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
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

	// The deprecated redirect has no model aliases. Its continuity tip, the
	// last rule-delimited block, still follows the caller's native
	// continuation idiom, so it is cut before comparing.
	withoutTip := func(body string) string {
		if i := strings.LastIndex(body, "\n\n---\n"); i >= 0 {
			return body[:i]
		}
		return body
	}
	implClaude := withoutTip(render(t, "implementer", "claude"))
	implCodex := withoutTip(render(t, "implementer", "codex"))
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
// reviewer playbooks declare the `code-reviewer` flat dep in their frontmatter
// `includes:` and render with it resolved, so the shared reviewer base
// (severity model, output template, doctrine) renders alongside the
// partition-specific scope and checklist.
func TestRenderGoldenShippedReviewPartitionIncludesBase(t *testing.T) {
	t.Parallel()

	rsrcRoot := shippedRsrcRootForTest()
	for _, name := range []string{"code-review-correctness", "code-review-performance", "code-review-fit", "code-review-test", "code-review-integration", "code-review-lite"} {
		t.Run(name, func(t *testing.T) {
			loaded, err := wsrsrc.LoadFS(os.DirFS(rsrcRoot), name, "", "", nil)
			if err != nil {
				t.Fatalf("wsrsrc.LoadFS(%s): %v", name, err)
			}
			if !slices.Contains(loaded.Meta.Includes, "code-reviewer") {
				t.Errorf("%s frontmatter includes = %v, want code-reviewer", name, loaded.Meta.Includes)
			}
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

// TestRenderGoldenShippedReviewLiteStructure checks the lite wrapper's render
// shape: the medium tier the lite allocation is priced at, exactly one
// non-empty Checklist and Out of scope section, no unsubstituted placeholder,
// and an `Omitted:` record (the field review-handler grades) in every report
// template. Its `review:*` tier parent is covered by
// wsrsrc.TestShippedPlaybooksDeclareTierRoles and its code-reviewer include by
// TestRenderGoldenShippedReviewPartitionIncludesBase.
func TestRenderGoldenShippedReviewLiteStructure(t *testing.T) {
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
	if strings.Contains(body, "{{.") {
		t.Errorf("code-review-lite render has an unsubstituted variable placeholder:\n%s", body)
	}
	for _, heading := range []string{"## Checklist", "## Out of scope"} {
		sections := markdownSections(body, heading)
		if len(sections) != 1 {
			t.Errorf("code-review-lite renders %d %q sections, want 1", len(sections), heading)
			continue
		}
		if strings.TrimSpace(sections[0]) == "" {
			t.Errorf("code-review-lite %q section is empty", heading)
		}
	}
	// The clean and non-clean findings templates are the render's fenced
	// markdown blocks; each must carry the Omitted: field.
	templates := fencedBlocks(body, "markdown")
	if len(templates) < 2 {
		t.Fatalf("code-review-lite renders %d findings report templates, want clean and non-clean", len(templates))
	}
	for i, report := range templates {
		if !strings.Contains(report, "Omitted:") {
			t.Errorf("findings report template %d lacks the Omitted: field:\n%s", i, report)
		}
	}
}

// markdownSections returns the content of every top-level (outside code
// fences) occurrence of the exact heading line, each running to the next
// heading of the same or a higher level.
func markdownSections(body, heading string) []string {
	level := len(heading) - len(strings.TrimLeft(heading, "#"))
	var sections []string
	var current *strings.Builder
	inFence := false
	flush := func() {
		if current != nil {
			sections = append(sections, current.String())
			current = nil
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "```") {
			inFence = !inFence
		}
		if !inFence && strings.HasPrefix(line, "#") {
			if n := len(line) - len(strings.TrimLeft(line, "#")); n <= level && strings.HasPrefix(line[n:], " ") {
				flush()
				if strings.TrimRight(line, " ") == heading {
					current = &strings.Builder{}
				}
				continue
			}
		}
		if current != nil {
			current.WriteString(line + "\n")
		}
	}
	flush()
	return sections
}

// fencedBlocks returns the contents of every code fence opened with the given
// info string.
func fencedBlocks(body, info string) []string {
	var blocks []string
	var current *strings.Builder
	for _, line := range strings.Split(body, "\n") {
		switch {
		case current == nil && strings.TrimSpace(line) == "```"+info:
			current = &strings.Builder{}
		case current != nil && strings.TrimSpace(line) == "```":
			blocks = append(blocks, current.String())
			current = nil
		case current != nil:
			current.WriteString(line + "\n")
		}
	}
	return blocks
}

func TestRenderGoldenShippedReviewArtifactsAreReviewerOwned(t *testing.T) {
	t.Parallel()

	rsrcRoot := shippedRsrcRootForTest()
	s := newTestServerWithHarness(t, "claude")

	reviewer, _, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), "code-review-lite", nil, wsconfig.Options{CacheHome: t.TempDir()}, "", "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybookBody(code-review-lite): %v", err)
	}
	for _, want := range []string{`path.generate(kind: "review"`, `path.write`} {
		if !strings.Contains(reviewer, want) {
			t.Errorf("code-review-lite render missing reviewer-owned artifact contract %q", want)
		}
	}

	handler, _, err := renderPlaybookBody(s, os.DirFS(rsrcRoot), "review-handler", nil, wsconfig.Options{CacheHome: t.TempDir()}, "", "", "", nil, "")
	if err != nil {
		t.Fatalf("renderPlaybookBody(review-handler): %v", err)
	}
	for _, want := range []string{"`Omitted:`", "path.write"} {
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
			if !strings.Contains(body, "Reviewer tier:") {
				t.Errorf("%s render lacks the Reviewer tier: dispatch token", tc.name)
			}
			if n := strings.Count(body, signal); n != 1 {
				t.Errorf("%s render carries the escalation signal %d times, want 1", tc.name, n)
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
			if strings.Contains(body, signal) {
				t.Errorf("%s render must not include the escalation signal", name)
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
		if n := strings.Count(overrideBody, signal); n != 1 {
			t.Errorf("tier_override render carries the escalation signal %d times, want 1", n)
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
	// The worker's own playbook heading follows the markers directly: no
	// lead-facing preamble or credential block precedes it.
	if !strings.HasPrefix(content, wsagent.PlaybookNoDelegatesMarker+"\n# ") {
		t.Fatalf("rendered explore does not open with the worker playbook:\n%s", rendered)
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

// credentialKeyUseRe captures the key-use line that follows the spliced
// session_key in a render's credential block.
var credentialKeyUseRe = regexp.MustCompile("session_key: `[^`]+`\\**\n([^\n]*)")

// spawnKeyCredential reports whether the render's credential block selects the
// split-key variant, which names the runner's spawn key.
func spawnKeyCredential(t *testing.T, body string) bool {
	t.Helper()
	m := credentialKeyUseRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("body has no credential key-use line:\n%s", body)
	}
	return strings.Contains(m[1], "spawn key")
}

// TestRenderKeyBlockFollowsCallerAndRole checks the credential block's
// caller/role branching. A worker-role child of a daemon agent.spawn caller
// holds the spawn key its system prompt names as well as the spliced
// lead-scoped key, so its block selects the split-key variant. A
// native-subagent caller's spliced key is its only key. Hosted
// delegate-scoped renders omit redundant credentials entirely.
func TestRenderKeyBlockFollowsCallerAndRole(t *testing.T) {
	useResourceFixture(t, buildTestRsrcTree(t, map[string]string{
		"role-pb/role-pb.md": rolePlaybookContent,
		"sub-pb/sub-pb.md":   subleadPlaybookContent,
		"impl-pb/impl-pb.md": implementerPlaybookContent,
	}))
	f := daemonRenderFixture(t)

	for _, tc := range []struct {
		name, playbook, initialize string
		credential, split          bool
		scope                      toolRole
	}{
		{"daemon worker", "role-pb", codexInitDaemon, true, true, roleLead},
		{"native worker", "role-pb", codexInitNative, true, false, roleLead},
		{"daemon sublead", "sub-pb", codexInitDaemon, true, true, roleLead},
		{"daemon implementer", "impl-pb", codexInitDaemon, false, false, roleDelegate},
		{"native implementer", "impl-pb", codexInitNative, true, false, roleDelegate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := renderedBody(t, f.s, f.leadKey, tc.playbook, tc.initialize)
			if !tc.credential {
				// Hosted delegates use only the runner-minted key.
				if sessionKeyInBodyRe.MatchString(body) {
					t.Fatalf("hosted delegate render splices a credential block:\n%s", body)
				}
				return
			}
			if got := spawnKeyCredential(t, body); got != tc.split {
				t.Fatalf("credential block split-key variant = %v, want %v:\n%s", got, tc.split, body)
			}
			entry, ok := f.s.sessions.lookup(extractSplicedKey(t, body))
			if !ok || entry.scope != tc.scope {
				t.Fatalf("spliced key scope = %q (found %v), want %q", entry.scope, ok, tc.scope)
			}
		})
	}
}

// The packaged release sublead needs lead scope and its sublead marker in both
// launch modes; hosted callers get the split-key credential and native callers
// one key.
func TestRenderPackagedShipHandlerSubleadKey(t *testing.T) {
	useResourceFixture(t, "../../../agents-plugin-wsflow/rsrc")
	for _, tc := range []struct {
		name, initialize string
		split            bool
	}{
		{"hosted", codexInitDaemon, true},
		{"native", codexInitNative, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := daemonRenderFixture(t)
			body := renderedBody(t, f.s, f.leadKey, "ship-handler", tc.initialize)
			if got := spawnKeyCredential(t, body); got != tc.split {
				t.Fatalf("release sublead credential split-key variant = %v, want %v", got, tc.split)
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
