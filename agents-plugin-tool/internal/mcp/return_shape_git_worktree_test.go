package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Exercise the real handlers in disposable repositories. The supplemental
// reflection samples cover optional fields, while these calls pin the handlers'
// connection to their documented roots and production collection builders.
func returnShapeGitWorktreeHandlers(t *testing.T, samples *returnShapeSamples) {
	t.Helper()
	useLeadProfile(t)
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	s, root, base, key := worktreeListServer(t)
	t.Cleanup(s.Close)
	if err := os.MkdirAll(filepath.Join(root, "ai-docs", "tickets"), 0755); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "switch", "-C", "develop")
	const source = "impl/develop/shape-contract"
	runGit(t, root, "switch", "-c", source)
	mustWrite(t, root, "f.txt", "changed\n")
	id := json.RawMessage("1")
	ctx := context.Background()
	args := func(values map[string]any) map[string]any {
		values["session_key"] = key
		values["format"] = "json"
		return values
	}
	nonempty := func(name, field string, v any) {
		t.Helper()
		row := v.(map[string]any)
		items, ok := row[field].([]any)
		if !ok || len(items) == 0 {
			t.Fatalf("%s: expected populated %s, got %v", name, field, row[field])
		}
	}
	status := samples.response("git.status", s.handleGitStatus(id, args(map[string]any{}), nil))
	nonempty("git.status", "changed_files", status)
	diff := samples.response("git.diff", s.handleGitDiff(context.Background(), id, args(map[string]any{}), nil)).(map[string]any)
	if diff["output"] == "" {
		t.Fatal("git.diff must exercise an actual changed file")
	}
	samples.response("git.commit", s.handleGitCommit(ctx, id, args(map[string]any{
		"paths": []any{"f.txt"}, "title": "test: return-shape contract",
		"ai_context":      []any{"Exercise the production commit result."},
		"expected_branch": source,
		"followups":       []any{map[string]any{"category": "review", "level": "minor", "content": "Contract fixture followup"}},
	}), nil))
	log := samples.response("git.log", s.handleGitLog(context.Background(), id, args(map[string]any{"include_body": true}), nil))
	nonempty("git.log", "commits", log)
	followups := samples.response("git.followups", s.handleGitFollowups(id, args(map[string]any{}), nil))
	nonempty("git.followups", "followups", followups)
	samples.response("git.merge_base", s.handleGitMergeBase(id, args(map[string]any{"base": base, "head": source}), nil))
	runGit(t, root, "switch", "develop")
	plan := samples.response("git.merge_plan", s.handleGitMergePlan(ctx, id, args(map[string]any{
		"branches": []any{source}, "target": "develop",
	}), nil))
	nonempty("git.merge_plan", "branches", plan)

	// A policy-blocked merge is a successful structured result. It populates
	// diagnostics/review evidence without crossing a release boundary.
	mergeRoot, mergeBranch := mergeFixture(t, "main")
	mergeServer := NewServer(mergeRoot, "test")
	t.Cleanup(mergeServer.Close)
	mergeKey, err := mergeServer.sessions.mint(canonicalRootForTest(t, mergeRoot), roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	merged := samples.response("git.merge", mergeServer.handleGitMerge(ctx, id, map[string]any{
		"session_key": mergeKey, "format": "json", "branch": mergeBranch, "target": "main",
		"title": "test: shape merge", "ai_context": []any{"Validate the actual merge response."},
	}, nil))
	nonempty("git.merge", "diagnostics", merged)

	acquired := samples.response("worktree.acquire", s.handleWorktreeAcquire(ctx, id, args(map[string]any{
		"base": "develop", "profile": "full", "target_branch": "impl/develop/shape-lease",
	}))).(map[string]any)
	path, ok := acquired["path"].(string)
	if !ok || !filepath.IsAbs(path) || acquired["worker_key"] == "" {
		t.Fatalf("worktree.acquire missing checkout facts: %v", acquired)
	}
	listed := samples.response("worktree.list", s.handleWorktreeList(ctx, id, args(map[string]any{})))
	nonempty("worktree.list", "worktrees", listed)
	samples.response("worktree.release", s.handleWorktreeRelease(ctx, id, args(map[string]any{"path": path})))
	samples.response("worktree.remove", s.handleWorktreeRemove(id, args(map[string]any{"path": path})))
}
