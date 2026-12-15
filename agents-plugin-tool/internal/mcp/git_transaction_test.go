package mcp

import (
	"context"
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// All six public mutation boundaries must propagate cancellation and take the
// transaction lock before inspecting state, staging, publishing leases, or
// writing ticket bytes. Each case holds the real common-dir lock.
func TestGitTransactionMutationCancellation(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root, base := worktreeFixture(t)
	s := NewServer(root, "test")
	t.Cleanup(s.Close)
	key, err := s.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	ticket := "ai-docs/tickets/todo/260101-feat-lock.md"
	mustWrite(t, root, ticket, ixTicket("Lock"))
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "ticket")
	beforeHead := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	beforeTicket, err := os.ReadFile(filepath.Join(root, ticket))
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := wsgit.LockGitTransaction(context.Background(), s.gitRunner(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"git.commit", map[string]any{"paths": []string{"f.txt"}, "title": "test: cancelled", "ai_context": []string{"cancel before staging"}, "expected_branch": wtBranch(t, root)}},
		{"git.merge", map[string]any{"branch": "source", "target": "develop", "title": "test: cancelled", "ai_context": []string{"cancel before checkout"}}},
		{"tickets.move", map[string]any{"stem": "260101-feat-lock", "to": "ready"}},
		{"tickets.close", map[string]any{"stem": "260101-feat-lock", "status": "done"}},
		{"worktree.acquire", map[string]any{"base": base, "profile": "full"}},
		{"worktree.release", map[string]any{"path": root}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.args["session_key"] = key
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			var resp response
			id := json.RawMessage("1")
			switch tc.name {
			case "git.commit":
				resp = s.handleGitCommit(ctx, id, tc.args, nil)
			case "git.merge":
				resp = s.handleGitMerge(ctx, id, tc.args, nil)
			case "tickets.move":
				resp = s.handleTicketsMove(ctx, id, tc.args, nil)
			case "tickets.close":
				resp = s.handleTicketsClose(ctx, id, tc.args, nil, key)
			case "worktree.acquire":
				resp = s.handleWorktreeAcquire(ctx, id, tc.args)
			case "worktree.release":
				resp = s.handleWorktreeRelease(ctx, id, tc.args)
			}
			raw, err := json.Marshal(resp)
			if err != nil {
				t.Fatal(err)
			}
			if !toolIsError(t, string(raw)) || !strings.Contains(toolText(t, string(raw)), "context canceled") {
				t.Fatalf("cancelled mutation: %s", raw)
			}
		})
	}
	if got := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD"))); got != beforeHead {
		t.Fatalf("HEAD moved: %s", got)
	}
	after, err := os.ReadFile(filepath.Join(root, ticket))
	if err != nil || string(after) != string(beforeTicket) {
		t.Fatalf("ticket changed: %v", err)
	}
	if got := strings.TrimSpace(string(runGitOutput(t, root, "status", "--porcelain"))); got != "" {
		t.Fatalf("cancelled mutation dirtied index/worktree: %s", got)
	}
}

func TestGitTransactionConcurrentMutationTools(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	s, root, base, key := worktreeListServer(t)
	t.Cleanup(s.Close)
	commit := acquireForTest(t, s, 1, key, base, "impl/develop/commit")
	move := acquireForTest(t, s, 2, key, base, "impl/develop/move")
	closeTree := acquireForTest(t, s, 3, key, base, "impl/develop/close")
	release := acquireForTest(t, s, 4, key, base, "impl/develop/release")
	for _, tree := range []worktreeAcquireResult{move, closeTree} {
		mustWrite(t, tree.Path, "ai-docs/tickets/idea/260101-feat-concurrent.md", ixTicket("Concurrent"))
		runGit(t, tree.Path, "add", ".")
		runGit(t, tree.Path, "commit", "-m", "seed ticket")
	}
	mustWrite(t, commit.Path, "own.txt", "commit only this path\n")
	runGit(t, root, "switch", "-c", "develop")
	runGit(t, root, "switch", "-c", "impl/develop/docs")
	mustWrite(t, root, "ai-docs/note.md", "docs\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "docs")
	runGit(t, root, "switch", "develop")
	type outcome struct {
		name string
		resp response
	}
	results := make(chan outcome, 6)
	start := make(chan struct{})
	ctx := context.Background()
	id := json.RawMessage("1")
	calls := []struct {
		name string
		run  func() response
	}{
		{"commit", func() response {
			return s.handleGitCommit(ctx, id, map[string]any{"session_key": commit.WorkerKey, "paths": []any{"own.txt"}, "expected_branch": "impl/develop/commit", "title": "test: concurrent commit", "ai_context": []any{"serialize clone mutations"}}, nil)
		}},
		{"move", func() response {
			return s.handleTicketsMove(ctx, id, map[string]any{"session_key": move.WorkerKey, "stem": "260101-feat-concurrent", "to": "todo"}, nil)
		}},
		{"close", func() response {
			return s.handleTicketsClose(ctx, id, map[string]any{"session_key": closeTree.WorkerKey, "stem": "260101-feat-concurrent", "status": "done"}, nil, closeTree.WorkerKey)
		}},
		{"merge", func() response {
			return s.handleGitMerge(ctx, id, map[string]any{"session_key": key, "branch": "impl/develop/docs", "target": "develop", "title": "test: concurrent merge", "ai_context": []any{"serialize clone mutations"}}, nil)
		}},
		{"acquire", func() response {
			return s.handleWorktreeAcquire(ctx, id, map[string]any{"session_key": key, "base": base, "profile": "full", "target_branch": "impl/develop/acquired"})
		}},
		{"release", func() response {
			return s.handleWorktreeRelease(ctx, id, map[string]any{"session_key": key, "key": release.WorkerKey})
		}},
	}
	var wg sync.WaitGroup
	for _, call := range calls {
		wg.Add(1)
		go func(name string, run func() response) { defer wg.Done(); <-start; results <- outcome{name, run()} }(call.name, call.run)
	}
	close(start)
	done := make(chan struct{})
	go func() { wg.Wait(); close(results); close(done) }()
	wstestutil.WaitSignal(t, "six clone mutation tools complete", done)
	for result := range results {
		raw, err := json.Marshal(result.resp)
		if err != nil {
			t.Fatal(err)
		}
		if toolIsError(t, string(raw)) {
			t.Errorf("%s: %s", result.name, raw)
		}
	}
	if got := strings.TrimSpace(string(runGitOutput(t, commit.Path, "show", "--format=", "--name-only", "HEAD"))); got != "own.txt" {
		t.Fatalf("cross-staged commit: %q", got)
	}
	for _, tc := range []struct{ root, path string }{{move.Path, "ai-docs/tickets/todo/260101-feat-concurrent.md"}, {closeTree.Path, "ai-docs/tickets/.done/260101-feat-concurrent.md"}} {
		if _, err := os.Stat(filepath.Join(tc.root, tc.path)); err != nil {
			t.Fatal(err)
		}
	}
	// The concurrent acquire may already reuse the detached slot. Its old
	// lease generation must be gone regardless of the final checkout.
	lease, err := readWorktreeLease(ctx, s.gitRunner(), release.Path)
	if err != nil || (lease != nil && lease.WorkerKey == release.WorkerKey) {
		t.Fatalf("released lease survived: %+v %v", lease, err)
	}
	if got := strings.TrimSpace(string(runGitOutput(t, root, "show", "--format=", "--name-only", "HEAD"))); got != "" { // merge has no ordinary diff without -m
		t.Fatalf("unexpected merge diff: %q", got)
	}
	if got := strings.Fields(string(runGitOutput(t, root, "show", "-s", "--format=%P", "HEAD"))); len(got) != 2 {
		t.Fatalf("default merge lost parents: %v", got)
	}
}
