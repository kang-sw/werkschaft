package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

func linearDocsFixture(t *testing.T) (string, string) {
	t.Helper()
	root := initGitRepo(t)
	runGit(t, root, "switch", "-C", "develop")
	mustWrite(t, root, "ai-docs/base.md", "base\n")
	mustWrite(t, root, "dirty.txt", "original\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	branch := "impl/develop/docs"
	runGit(t, root, "switch", "-c", branch)
	return root, branch
}
func docsCommit(t *testing.T, root, path, body string) {
	t.Helper()
	mustWrite(t, root, path, body)
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "change")
}
func TestLinearDocsLanding(t *testing.T) {
	t.Parallel()

	for _, strategy := range []string{"", "merge", "linear_docs"} {
		t.Run("strategy_"+strategy, func(t *testing.T) {
			root, branch := linearDocsFixture(t)
			target := strings.TrimSpace(string(runGitAllow(t, root, "rev-parse", "develop")))
			docsCommit(t, root, "ai-docs/a.md", "one\n")
			docsCommit(t, root, "ai-docs/a.md", "two\n")
			mustWrite(t, root, "dirty.txt", "dirty\n")
			mustWrite(t, root, "untracked.txt", "keep\n")
			r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, branch, "", linearDocsMessage(), implMergeAcknowledgement{Strategy: strategy}, nil, mergeSizeGuard{})
			if err != nil || r.Status != "merged" || !r.BranchDeleted {
				t.Fatalf("result=%+v err=%v", r, err)
			}
			parents := strings.Fields(string(runGitAllow(t, root, "rev-list", "--parents", "-n", "1", r.Commit)))
			want := 3
			if strategy == "linear_docs" {
				want = 2
			}
			if len(parents) != want || parents[1] != target {
				t.Fatalf("parents=%v", parents)
			}
			message := string(runGitAllow(t, root, "show", "-s", "--format=%B", r.Commit))
			for _, part := range []string{"merge(test): docs", "Details", "## AI Context", "Preserve docs", "## Ticket Updates", "test-ticket"} {
				if !strings.Contains(message, part) {
					t.Fatalf("missing %q in %q", part, message)
				}
			}
			if b, _ := os.ReadFile(filepath.Join(root, "dirty.txt")); string(b) != "dirty\n" {
				t.Fatalf("dirty=%q", b)
			}
			if b, _ := os.ReadFile(filepath.Join(root, "untracked.txt")); string(b) != "keep\n" {
				t.Fatalf("untracked=%q", b)
			}
		})
	}
}
func TestLinearDocsRefusals(t *testing.T) {
	t.Parallel()

	cases := []string{"outside", "prefix", "revert", "rename", "symlink", "gitlink", "merge_commit", "empty", "conflict", "stale_source", "stale_target", "release", "index", "unknown", "held", "outside_delete", "outside_mode"}
	template, source := linearDocsFixture(t)
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, branch := t.TempDir(), source
			copyTestTree(t, template, root)
			refreshCopiedGitIndex(t, root)
			ack := implMergeAcknowledgement{Strategy: "linear_docs"}
			switch name {
			case "outside":
				docsCommit(t, root, "code.go", "x\n")
			case "prefix":
				docsCommit(t, root, "ai-docs-extra/x", "x\n")
			case "revert":
				docsCommit(t, root, "code.go", "x\n")
				runGit(t, root, "revert", "--no-edit", "HEAD")
				docsCommit(t, root, "ai-docs/a", "x")
			case "rename":
				runGit(t, root, "mv", "ai-docs/base.md", "outside.md")
				runGit(t, root, "commit", "-m", "rename")
			case "symlink":
				runGit(t, root, "config", "core.symlinks", "true")
				if err := os.Symlink("base.md", filepath.Join(root, "ai-docs/link")); err != nil {
					t.Skip(err)
				}
				runGit(t, root, "add", ".")
				runGit(t, root, "commit", "-m", "symlink")
			case "gitlink":
				oid := strings.TrimSpace(string(runGitAllow(t, root, "rev-parse", "HEAD")))
				runGit(t, root, "update-index", "--add", "--cacheinfo", "160000,"+oid+",ai-docs/sub")
				runGit(t, root, "commit", "-m", "gitlink")
			case "merge_commit":
				runGit(t, root, "switch", "-c", "side")
				docsCommit(t, root, "ai-docs/side", "side")
				runGit(t, root, "switch", branch)
				docsCommit(t, root, "ai-docs/a", "a")
				runGit(t, root, "merge", "--no-ff", "side", "-m", "merge")
			case "empty":
				docsCommit(t, root, "ai-docs/a", "a")
				runGit(t, root, "revert", "--no-edit", "HEAD")
			case "conflict":
				docsCommit(t, root, "ai-docs/base.md", "source\n")
				runGit(t, root, "switch", "develop")
				docsCommit(t, root, "ai-docs/base.md", "target\n")
				runGit(t, root, "switch", branch)
			default:
				docsCommit(t, root, "ai-docs/a", "a")
			}
			switch name {
			case "stale_source":
				ack.ExpectedSourceOID = strings.Repeat("a", 40)
			case "stale_target":
				ack.ExpectedTargetOID = strings.Repeat("a", 40)
			case "release":
				runGit(t, root, "branch", "main", "develop")
				runGit(t, root, "branch", "-m", branch, "impl/main/docs")
				branch = "impl/main/docs"
				ack.ReleaseTargetOverride = true
				ack.ExpectedSourceOID = strings.TrimSpace(string(runGitAllow(t, root, "rev-parse", branch)))
				ack.ExpectedTargetOID = strings.TrimSpace(string(runGitAllow(t, root, "rev-parse", "main")))
			case "held":
				runGit(t, root, "worktree", "add", t.TempDir(), "develop")
			case "outside_delete", "outside_mode":
				// Existing non-doc file operations must be rejected too.
				if name == "outside_delete" {
					runGit(t, root, "rm", "dirty.txt")
				} else {
					runGit(t, root, "update-index", "--chmod=+x", "dirty.txt")
				}
				runGit(t, root, "commit", "-m", "outside metadata")
			case "index":
				mustWrite(t, root, "staged.txt", "staged")
				runGit(t, root, "add", "staged.txt")
			case "unknown":
				ack.Strategy = "wat"
			}
			before := string(runGitAllow(t, root, "rev-parse", "develop"))
			head := string(runGitAllow(t, root, "rev-parse", "HEAD"))
			status := string(runGitAllow(t, root, "status", "--porcelain"))
			r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, branch, "", linearDocsMessage(), ack, nil, mergeSizeGuard{})
			if err == nil && r.Status != "policy_blocked" {
				t.Fatalf("result=%+v err=%v", r, err)
			}
			if after := string(runGitAllow(t, root, "rev-parse", "develop")); after != before {
				t.Fatal("target moved")
			}
			if after := string(runGitAllow(t, root, "rev-parse", "HEAD")); after != head {
				t.Fatal("HEAD moved")
			}
			if after := string(runGitAllow(t, root, "status", "--porcelain")); after != status {
				t.Fatalf("status changed: %s -> %s", status, after)
			}
			runGit(t, root, "rev-parse", "--verify", branch)
		})
	}
}

func linearDocsMessage() wsgit.CommitOptions {
	return wsgit.CommitOptions{Title: "merge(test): docs", Description: "Details", AIContext: []string{"Preserve docs"}, UpdatedTickets: []string{"test-ticket"}}
}

// Move the source at the final landed-tree verification boundary; cleanup must
// retain it rather than force-deleting the new tip.
type linearDocsMovedSource struct {
	wsgit.ExecRunner
	branch string
	moved  bool
}

func (r *linearDocsMovedSource) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	if len(args) == 2 && args[0] == "rev-parse" && strings.HasSuffix(args[1], "^{tree}") && !r.moved {
		// The first tree read is preflight; only move after target HEAD changed.
		head, _ := r.ExecRunner.RunGit(ctx, root, "symbolic-ref", "--short", "HEAD")
		if strings.TrimSpace(string(head)) == "develop" {
			r.moved = true
			_, err := r.ExecRunner.RunGit(ctx, root, "update-ref", "refs/heads/"+r.branch, "HEAD")
			if err != nil {
				return nil, err
			}
		}
	}
	return r.ExecRunner.RunGit(ctx, root, args...)
}
func TestLinearDocsCleanupMovedSource(t *testing.T) {
	t.Parallel()

	root, branch := linearDocsFixture(t)
	docsCommit(t, root, "ai-docs/a", "a")
	runner := &linearDocsMovedSource{branch: branch}
	r, err := mergeImplBranch(context.Background(), root, runner, branch, "", linearDocsMessage(), implMergeAcknowledgement{Strategy: "linear_docs"}, nil, mergeSizeGuard{})
	if err != nil || r.Status != "merged" || r.BranchDeleted || !runner.moved {
		t.Fatalf("result=%+v err=%v moved=%t", r, err, runner.moved)
	}
	requireMergeDiagnostic(t, r, "cleanup_failed", "advisory")
}
func TestLinearDocsWatermark(t *testing.T) {
	t.Parallel()

	root, branch, _ := watermarkFixture(t, "develop")
	mustWrite(t, root, "ai-docs/_review.local.md", "## Checkpoint Nudge\nmerges: 1\nlines: 5000\n")
	r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, branch, "", linearDocsMessage(), implMergeAcknowledgement{Strategy: "linear_docs"}, nil, mergeSizeGuard{}, watermarkLookup("require"))
	if err != nil {
		t.Fatal(err)
	}
	requireMergeDiagnostic(t, r, "review_watermark", "must_resolve")
}

func TestLinearDocsThreeWay(t *testing.T) {
	t.Parallel()

	root, branch := linearDocsFixture(t)
	docsCommit(t, root, "ai-docs/source", "source")
	runGit(t, root, "switch", "develop")
	docsCommit(t, root, "ai-docs/target", "target")
	target := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	runGit(t, root, "switch", branch)
	r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, branch, "", linearDocsMessage(), implMergeAcknowledgement{Strategy: "linear_docs"}, nil, mergeSizeGuard{})
	if err != nil || r.Status != "merged" {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	if parent := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD^"))); parent != target {
		t.Fatalf("parent=%s want=%s", parent, target)
	}
	for _, path := range []string{"ai-docs/source", "ai-docs/target"} {
		if _, err := os.Stat(filepath.Join(root, path)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLinearDocsCustomReleaseBoundary(t *testing.T) {
	t.Parallel()

	root, branch := linearDocsFixture(t)
	docsCommit(t, root, "ai-docs/a", "a")
	runGit(t, root, "branch", "stable", "develop")
	runGit(t, root, "update-ref", "refs/remotes/origin/stable", "develop")
	runGit(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/stable")
	runGit(t, root, "branch", "-m", branch, "impl/stable/docs")
	mustWrite(t, root, "AGENTS.md", "## Workflow\n\n### Review Policy\nreview-track: develop\nrelease-boundary: present\n")
	r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, "impl/stable/docs", "", linearDocsMessage(), implMergeAcknowledgement{Strategy: "linear_docs"}, nil, mergeSizeGuard{})
	if err == nil && r.Status != "policy_blocked" {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	requireMergeDiagnostic(t, r, "linear_docs_target", "must_resolve")
}

// Branch mergeOptions must not turn a committed landing into a staged squash.
func TestLinearDocsOverridesSquash(t *testing.T) {
	t.Parallel()

	for _, generic := range []bool{false, true} {
		t.Run(fmt.Sprint(generic), func(t *testing.T) {
			root, branch := linearDocsFixture(t)
			if generic {
				runGit(t, root, "branch", "-m", branch, "docs")
				branch = "docs"
			}
			target := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "develop")))
			docsCommit(t, root, "ai-docs/a.md", "one\n")
			docsCommit(t, root, "ai-docs/a.md", "two\n")
			sourceTree := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD^{tree}")))
			runGit(t, root, "config", "branch.develop.mergeOptions", "--squash")
			r, err := mergeImplBranch(context.Background(), root, wsgit.ExecRunner{}, branch, "develop", linearDocsMessage(), implMergeAcknowledgement{Strategy: "linear_docs"}, nil, mergeSizeGuard{})
			if err != nil || r.Status != "merged" || r.Commit == target {
				t.Fatalf("result=%+v err=%v", r, err)
			}
			head := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
			parents := strings.Fields(string(runGitOutput(t, root, "rev-list", "--parents", "-n", "1", head)))
			if head != r.Commit || len(parents) != 2 || parents[1] != target {
				t.Fatalf("head=%s result=%s parents=%v", head, r.Commit, parents)
			}
			if tree := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD^{tree}"))); tree != sourceTree {
				t.Fatalf("tree=%s want=%s", tree, sourceTree)
			}
			if status := string(runGitOutput(t, root, "status", "--porcelain")); status != "" {
				t.Fatalf("landing left staged or dirty files: %s", status)
			}
		})
	}
}

// Simulate a successful Git invocation that does not advance HEAD.
type linearDocsUnmovedHead struct{ wsgit.ExecRunner }

func (r linearDocsUnmovedHead) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	if len(args) > 1 && args[0] == "merge" && args[1] == "--ff-only" {
		return nil, nil
	}
	return r.ExecRunner.RunGit(ctx, root, args...)
}

func TestLinearDocsRejectsUnmovedHead(t *testing.T) {
	t.Parallel()

	root, branch := linearDocsFixture(t)
	docsCommit(t, root, "ai-docs/a.md", "one\n")
	r, err := mergeImplBranch(context.Background(), root, linearDocsUnmovedHead{}, branch, "", linearDocsMessage(), implMergeAcknowledgement{Strategy: "linear_docs"}, nil, mergeSizeGuard{})
	if err == nil || !strings.Contains(err.Error(), "HEAD mismatch") || r.Status == "merged" || r.BranchDeleted {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	runGit(t, root, "rev-parse", "--verify", branch)
}
