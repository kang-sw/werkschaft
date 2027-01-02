package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func devenvRepoRootForTest() string {
	return filepath.Clean(filepath.Join("..", "..", ".."))
}

// resolveDevenvRepoConfig distinguishes a partial remote sync (missing config
// and absent .git) from a broken full checkout (missing config with .git present).
func resolveDevenvRepoConfig(repoRoot string) (path string, skipReason string, err error) {
	cfgPath := filepath.Join(repoRoot, ".ws-workflow", "config.json")
	info, statErr := os.Stat(cfgPath)
	if statErr == nil {
		if info.IsDir() {
			return "", "", fmt.Errorf("expected repo config file at %s, found directory", cfgPath)
		}
		return cfgPath, "", nil
	}
	if !os.IsNotExist(statErr) {
		return "", "", fmt.Errorf("stat repo config %s: %w", cfgPath, statErr)
	}

	gitPath := filepath.Join(repoRoot, ".git")
	_, gitErr := os.Stat(gitPath)
	if os.IsNotExist(gitErr) {
		return "", fmt.Sprintf("skipping devenv repo config dogfood test: %s is absent and %s is missing (partial remote sync, e.g. wsl-build without .ws-workflow in sync_dirs)", cfgPath, gitPath), nil
	}
	if gitErr != nil {
		return "", "", fmt.Errorf("missing %s and failed to stat %s: %w", cfgPath, gitPath, gitErr)
	}
	return "", "", fmt.Errorf("missing %s in full git checkout (%s exists)", cfgPath, gitPath)
}

func requireDevenvRepoConfig(t *testing.T, repoRoot string) string {
	t.Helper()
	path, skipReason, err := resolveDevenvRepoConfig(repoRoot)
	if skipReason != "" {
		t.Skipf("%s", skipReason)
	}
	if err != nil {
		t.Fatalf("%v", err)
	}
	return path
}

func TestDevenvReviewRulesDogfoodRequireConfigHelper(t *testing.T) {
	t.Parallel()

	t.Run("missing-config-without-git-skips", func(t *testing.T) {
		root := t.TempDir()
		path, skipReason, err := resolveDevenvRepoConfig(root)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if path != "" {
			t.Fatalf("path = %q, want empty", path)
		}
		if !strings.Contains(skipReason, "partial remote sync") || !strings.Contains(skipReason, ".ws-workflow") {
			t.Fatalf("skipReason = %q, expected partial remote sync diagnostic", skipReason)
		}
	})

	t.Run("missing-config-with-git-dir-fails", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		path, skipReason, err := resolveDevenvRepoConfig(root)
		if skipReason != "" {
			t.Fatalf("unexpected skip on full checkout: %q", skipReason)
		}
		if path != "" || err == nil {
			t.Fatalf("got path=%q err=%v, want error", path, err)
		}
		if !strings.Contains(err.Error(), ".ws-workflow") || !strings.Contains(err.Error(), ".git") {
			t.Fatalf("error = %v, expected .ws-workflow and .git references", err)
		}
	})

	t.Run("missing-config-with-git-file-fails", func(t *testing.T) {
		root := t.TempDir()
		mustWrite(t, root, ".git", "gitdir: /nonexistent/worktree\n")
		_, skipReason, err := resolveDevenvRepoConfig(root)
		if skipReason != "" {
			t.Fatalf("unexpected skip on worktree checkout with .git file: %q", skipReason)
		}
		if err == nil {
			t.Fatal("expected error when .ws-workflow/config.json is missing in a worktree checkout")
		}
	})

	t.Run("present-config-returns-path", func(t *testing.T) {
		root := t.TempDir()
		mustWrite(t, root, ".ws-workflow/config.json", "{}\n")
		want := filepath.Join(root, ".ws-workflow", "config.json")
		got, skipReason, err := resolveDevenvRepoConfig(root)
		if err != nil || skipReason != "" {
			t.Fatalf("got skip=%q err=%v, want path %q", skipReason, err, want)
		}
		if got != want {
			t.Fatalf("got path %q, want %q", got, want)
		}
	})
}

func TestDevenvReviewRulesDogfood(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)

	repoRoot := devenvRepoRootForTest()
	cfgPath := requireDevenvRepoConfig(t, repoRoot)
	rawCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read %s: %v", cfgPath, err)
	}
	var parsed struct {
		Overrides map[string]string `json:"overrides"`
	}
	if err := json.Unmarshal(rawCfg, &parsed); err != nil {
		t.Fatalf("parse %s: %v", cfgPath, err)
	}

	repoRuleSlots := []string{"default_posture", "high_risk", "sage", "sweep"}
	for _, slot := range repoRuleSlots {
		key := wsconfig.ReviewRulePrefix + slot
		if strings.TrimSpace(parsed.Overrides[key]) == "" {
			t.Fatalf("%s missing non-empty override %q", cfgPath, key)
		}
	}
	if parsed.Overrides[wsconfig.ItemGitCommitProvenance] != "commit" {
		t.Fatalf("%s %s = %q, want commit", cfgPath, wsconfig.ItemGitCommitProvenance, parsed.Overrides[wsconfig.ItemGitCommitProvenance])
	}
	if _, redundant := parsed.Overrides[wsconfig.ItemSageReviewDesign]; redundant {
		t.Fatalf("%s still carries redundant %s override (now builtin auto)", cfgPath, wsconfig.ItemSageReviewDesign)
	}
	if !strings.Contains(parsed.Overrides[wsconfig.ReviewRulePrefix+"sweep"], "Pre-Review: skip") {
		t.Fatalf("review.rules.sweep missing Pre-Review: skip alignment: %q", parsed.Overrides[wsconfig.ReviewRulePrefix+"sweep"])
	}
	if !strings.Contains(strings.ToLower(parsed.Overrides[wsconfig.ReviewRulePrefix+"sweep"]), "suite-only") {
		t.Fatalf("review.rules.sweep missing suite-only alignment: %q", parsed.Overrides[wsconfig.ReviewRulePrefix+"sweep"])
	}

	t.Run("real-repo-config-resolution", func(t *testing.T) {
		cacheHome, configHome := closeReviewEnv(t)
		env := parallelTestEnv(t, "WS_CACHE_HOME="+cacheHome, "WS_CONFIG_HOME="+configHome)
		opts := wsconfig.Options{
			CacheHome:   cacheHome,
			ConfigHome:  configHome,
			RepoRoot:    repoRoot,
			ProjectRoot: repoRoot,
			Env:         env,
		}
		resolver := wsconfig.NewResolver(opts, builtinConfigDefaults(), nil, nil)

		listed, err := resolver.ListScalars("", wsconfig.ReviewRulePrefix)
		if err != nil {
			t.Fatalf("ListScalars(review.rules.): %v", err)
		}
		byKey := make(map[string]wsconfig.ScalarValue, len(listed))
		for _, item := range listed {
			byKey[item.Key] = item
		}
		for _, slot := range repoRuleSlots {
			k := wsconfig.ReviewRulePrefix + slot
			got, ok := byKey[k]
			if !ok {
				t.Fatalf("ListScalars missing %s", k)
			}
			if got.Scope != wsconfig.ScopeRepo {
				t.Errorf("%s scope = %s, want %s", k, got.Scope, wsconfig.ScopeRepo)
			}
			if got.Value != parsed.Overrides[k] {
				t.Errorf("%s value mismatch:\ngot:  %q\nwant: %q", k, got.Value, parsed.Overrides[k])
			}
		}

		lensesKey := wsconfig.ReviewRulePrefix + "lenses"
		lensesVal, ok := byKey[lensesKey]
		if !ok {
			t.Fatalf("ListScalars missing %s", lensesKey)
		}
		if lensesVal.Scope != wsconfig.ScopeBuiltin || strings.TrimSpace(lensesVal.Value) == "" {
			t.Errorf("%s = %+v, want non-empty builtin default", lensesKey, lensesVal)
		}

		sageDesign, err := resolver.Get("", wsconfig.ItemSageReviewDesign)
		if err != nil {
			t.Fatalf("Get(%s): %v", wsconfig.ItemSageReviewDesign, err)
		}
		if sageDesign.Scope != wsconfig.ScopeBuiltin || sageDesign.Value != "auto" {
			t.Errorf("%s = %+v, want auto [builtin]", wsconfig.ItemSageReviewDesign, sageDesign)
		}

		prov, err := resolver.Get("", wsconfig.ItemGitCommitProvenance)
		if err != nil {
			t.Fatalf("Get(%s): %v", wsconfig.ItemGitCommitProvenance, err)
		}
		if prov.Scope != wsconfig.ScopeRepo || prov.Value != "commit" {
			t.Errorf("%s = %+v, want commit [repo]", wsconfig.ItemGitCommitProvenance, prov)
		}
	})

	t.Run("session-override-tombstone-reset-and-render-boundary", func(t *testing.T) {
		root := t.TempDir()
		initGit(t, root)
		mustWrite(t, root, ".ws-workflow/config.json", string(rawCfg))
		cacheHome, configHome := closeReviewEnv(t)
		env := parallelTestEnv(t, "WS_CACHE_HOME="+cacheHome, "WS_CONFIG_HOME="+configHome)

		s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
		t.Cleanup(s.Close)
		key, _ := parseLoginResponse(t, callLogin(t, s, 951100, root, nil))
		s.observeHarness("test", "claude")

		rsrcFS := os.DirFS(shippedRsrcRootForTest())
		opts := s.sessionConfigOptions(key)
		resolver := s.sessionResolver(key, builtinConfigDefaults())

		// Initial render of shipped review-router carries all 4 repo slots + builtin lenses.
		body, tier, err := renderPlaybookBodyForCaller(
			s, key, "", rsrcFS, "review-router", nil, opts, "", "", "", nil, "", false,
		)
		if err != nil {
			t.Fatalf("render review-router: %v", err)
		}
		if tier != "small" {
			t.Fatalf("review-router tier = %q, want small", tier)
		}
		if strings.Contains(body, "{{.") {
			t.Fatalf("review-router retained unsubstituted placeholder:\n%s", body)
		}
		for _, slot := range repoRuleSlots {
			k := wsconfig.ReviewRulePrefix + slot
			wantLine := fmt.Sprintf("- %s [scope:repo]: %s", slot, parsed.Overrides[k])
			if !strings.Contains(body, wantLine) {
				t.Errorf("review-router missing repo slot %q:\n%s", wantLine, body)
			}
		}
		if !strings.Contains(body, "- lenses [scope:builtin]:") {
			t.Errorf("review-router missing builtin lenses slot:\n%s", body)
		}

		// Non-router playbooks do not declare ReviewRules and leak none of the repo rule text.
		for _, name := range []string{"lead-workflow-manual", "ticket-worker-elevated", "delegate-implementer"} {
			pb, err := wsrsrc.LoadFS(rsrcFS, name, "", "", nil)
			if err != nil {
				t.Fatalf("LoadFS(%s): %v", name, err)
			}
			if slices.Contains(pb.Meta.Variables, "ReviewRules") {
				t.Fatalf("%s unexpectedly declares ReviewRules variable", name)
			}
			var rendered string
			if name == "lead-workflow-manual" {
				rendered, _, err = printPlaybook(s, rsrcFS, name, nil, opts, "", nil)
			} else {
				rendered, _, err = renderPlaybookBodyForCaller(s, key, "", rsrcFS, name, nil, opts, "", "", "", nil, "", false)
			}
			if err != nil {
				t.Fatalf("render %s: %v", name, err)
			}
			if strings.Contains(rendered, "{{.") {
				t.Fatalf("%s retained unsubstituted placeholder", name)
			}
			for _, slot := range repoRuleSlots {
				val := parsed.Overrides[wsconfig.ReviewRulePrefix+slot]
				if strings.Contains(rendered, val) {
					t.Fatalf("%s leaked repo override review.rules.%s", name, slot)
				}
			}
		}

		// Session override, "" tombstone, and reset:true restore for default_posture and high_risk.
		for i, slot := range []string{"default_posture", "high_risk"} {
			ruleKey := wsconfig.ReviewRulePrefix + slot
			overrideVal := "SESSION_OVERRIDE_" + strings.ToUpper(slot)

			resp := keyedCall(t, s, 951110+i*10, key, "config.tune", map[string]any{
				"key":   ruleKey,
				"value": overrideVal,
				"scope": "session",
			})
			if toolIsError(t, resp) {
				t.Fatalf("config.tune override %s failed: %s", ruleKey, resp)
			}
			if rv, err := resolver.Get(key, ruleKey); err != nil || rv.Scope != wsconfig.ScopeSession || rv.Value != overrideVal {
				t.Fatalf("after override %s = %+v, err=%v", ruleKey, rv, err)
			}
			overriddenBody, _, err := renderPlaybookBodyForCaller(s, key, "", rsrcFS, "review-router", nil, opts, "", "", "", nil, "", false)
			if err != nil {
				t.Fatalf("render review-router with override %s: %v", ruleKey, err)
			}
			wantOverride := fmt.Sprintf("- %s [scope:session]: %s", slot, overrideVal)
			if !strings.Contains(overriddenBody, wantOverride) {
				t.Fatalf("review-router missing session override %q:\n%s", wantOverride, overriddenBody)
			}

			// Tombstone hides repo slot in rendered output while ListScalars preserves empty session winner.
			resp = keyedCall(t, s, 951111+i*10, key, "config.tune", map[string]any{
				"key":   ruleKey,
				"value": "",
				"scope": "session",
			})
			if toolIsError(t, resp) {
				t.Fatalf("config.tune tombstone %s failed: %s", ruleKey, resp)
			}
			listed, err := resolver.ListScalars(key, wsconfig.ReviewRulePrefix)
			if err != nil {
				t.Fatalf("ListScalars after tombstone %s: %v", ruleKey, err)
			}
			foundEmpty := false
			for _, item := range listed {
				if item.Key == ruleKey {
					foundEmpty = item.Scope == wsconfig.ScopeSession && item.Value == ""
				}
			}
			if !foundEmpty {
				t.Fatalf("ListScalars after tombstone did not report empty session winner for %s: %+v", ruleKey, listed)
			}
			if formatted := formatReviewRulesVar(listed); strings.Contains(formatted, "- "+slot+" [scope:") {
				t.Fatalf("formatReviewRulesVar leaked tombstoned slot %s:\n%s", slot, formatted)
			}
			hiddenBody, _, err := renderPlaybookBodyForCaller(s, key, "", rsrcFS, "review-router", nil, opts, "", "", "", nil, "", false)
			if err != nil {
				t.Fatalf("render review-router with tombstone %s: %v", ruleKey, err)
			}
			if strings.Contains(hiddenBody, "- "+slot+" [scope:") {
				t.Fatalf("review-router rendered tombstoned slot %s:\n%s", slot, hiddenBody)
			}

			// Reset restores the repo value verbatim.
			resp = keyedCall(t, s, 951112+i*10, key, "config.tune", map[string]any{
				"key":   ruleKey,
				"scope": "session",
				"reset": true,
			})
			if toolIsError(t, resp) {
				t.Fatalf("config.tune reset %s failed: %s", ruleKey, resp)
			}
			restored, err := resolver.Get(key, ruleKey)
			if err != nil || restored.Scope != wsconfig.ScopeRepo || restored.Value != parsed.Overrides[ruleKey] {
				t.Fatalf("after reset %s = %+v, err=%v", ruleKey, restored, err)
			}
			restoredBody, _, err := renderPlaybookBodyForCaller(s, key, "", rsrcFS, "review-router", nil, opts, "", "", "", nil, "", false)
			if err != nil {
				t.Fatalf("render review-router after reset %s: %v", ruleKey, err)
			}
			wantRestored := fmt.Sprintf("- %s [scope:repo]: %s", slot, parsed.Overrides[ruleKey])
			if !strings.Contains(restoredBody, wantRestored) {
				t.Fatalf("review-router missing restored repo slot %q:\n%s", wantRestored, restoredBody)
			}
		}
	})

	t.Run("routed-skip-and-sage-skipped-alignment", func(t *testing.T) {
		// 1. routed_skip receipt from a server-verified review-router session allows tickets.close on a code branch.
		repo := newCloseReviewRepo(t, "270102-feat-dogfood-routed-skip", map[string]string{
			".ws-workflow/config.json": string(rawCfg),
			"app/main.go":              "package app\n",
		})
		cacheHome, configHome := closeReviewEnv(t)
		closer := closeReviewKey(t, repo.root, cacheHome, configHome, roleLead, "")
		impl := closeReviewKey(t, repo.root, cacheHome, configHome, roleDelegate, "")
		router, routerKey, routerRec := newReviewReceiptChildServer(t, repo.root, cacheHome, configHome, roleDelegate, "", true, "review-router", "small")
		reader := newTestRecordReader(closeReviewRec(closer, repo.root), closeReviewRec(impl, repo.root), routerRec)
		s := newCloseReviewServer(t, repo.root, cacheHome, configHome, reader)
		closeReviewRecordProvenance(t, s, repo, wsmailbox.ReplyID(impl))
		closeReviewIssueReceipt(t, router, routerKey, map[string]any{
			"ticket_stem":   repo.stem,
			"verdict":       "routed_skip",
			"base":          repo.base,
			"matched_rules": "review.rules.default_posture",
			"rationale":     "bounded single-module change covered by devenv static guards",
		})
		closeResp := closeReviewCall(t, s, closer, map[string]any{"stem": repo.stem, "status": "done"})
		if responseIsError(closeResp) {
			t.Fatalf("routed_skip tickets.close failed: %s", doResponseText(closeResp))
		}
		if text := doResponseText(closeResp); !strings.Contains(text, "verdict routed_skip") {
			t.Fatalf("tickets.close response missing verdict routed_skip:\n%s", text)
		}
		requireCloseReviewTicketMoved(t, repo, ".done")

		// 2. tickets.sage_stamp accepts skipped verdict on a non-epic ticket with grounded Route Facts.
		sageRoot := t.TempDir()
		ticketStem := "270102-bug-dogfood-sage-skip"
		ticketRel := filepath.Join("ai-docs", "tickets", "todo", ticketStem+".md")
		mustWrite(t, sageRoot, ".ws-workflow/config.json", string(rawCfg))
		mustWrite(t, sageRoot, ticketRel,
			"---\ntitle: Dogfood Sage skip\nsage-review-design: required\nsage-review-completeness: required\n---\n\n## Route Facts\n\n| fact | value |\n|---|---|\n| scope.span | single-file |\n\nBody.\n")
		initGit(t, sageRoot)
		runGit(t, sageRoot, "add", "-A")
		runGit(t, sageRoot, "commit", "-m", "initial")

		sageCache, sageConfig := closeReviewEnv(t)
		sageEnv := parallelTestEnv(t, "WS_CACHE_HOME="+sageCache, "WS_CONFIG_HOME="+sageConfig)
		sageServer := NewServerWithOptions(ServerOptions{Root: sageRoot, Version: "test", Env: sageEnv})
		t.Cleanup(sageServer.Close)
		sageKey, _ := parseLoginResponse(t, callLogin(t, sageServer, 951200, sageRoot, nil))

		stampResp := callToolWithKey(t, sageServer, 951201, sageKey, "tickets.sage_stamp", map[string]any{
			"stem":  ticketStem,
			"stage": "design",
			"verdicts": []any{map[string]any{
				"reviewer":      "design",
				"verdict":       "skipped",
				"matched_rules": "review.rules.sage",
				"reason":        "bounded non-epic bugfix with grounded Route Facts (261223 self-audit)",
			}},
		})
		if !strings.Contains(stampResp, "verdict: skipped") || !strings.Contains(stampResp, "sage-review-design: skipped") {
			t.Fatalf("tickets.sage_stamp skipped failed:\n%s", stampResp)
		}
		stampedBody, err := os.ReadFile(filepath.Join(sageRoot, ticketRel))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(stampedBody), "sage-review-design: skipped") || strings.Contains(string(stampedBody), "sage-review-design-reviewed:") {
			t.Fatalf("unexpected stamped ticket frontmatter:\n%s", stampedBody)
		}
	})
}
