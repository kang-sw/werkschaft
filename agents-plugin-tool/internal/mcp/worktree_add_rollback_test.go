package mcp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

func TestWorktreeAddErrorRollsBackPartialRegistration(t *testing.T) {
	for _, failure := range []string{"completion_error", "caller_cancelled", "missing_gitfile", "incomplete_admin", "no_registration", "cleanup_error"} {
		t.Run(failure, func(t *testing.T) {
			root := profileWorktreeFixture(t)
			pool := acquireTempDir(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			injected := errors.New("injected add completion failure")
			cleanupFailure := errors.New("injected unregister failure")
			var path, admin string
			globalReleased, removedUnderLocks := false, false
			runner := wsgit.ExecRunner{Output: func(commandCtx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
				if slices.Contains(args, "worktree") && slices.Contains(args, "remove") {
					removedUnderLocks = !globalReleased
					if commandCtx.Err() != nil {
						t.Errorf("rollback inherited failed caller context: %v", commandCtx.Err())
					}
					if failure == "cleanup_error" {
						return nil, cleanupFailure
					}
				}
				if !slices.Contains(args, "worktree") || !slices.Contains(args, "add") {
					return cmd.CombinedOutput()
				}
				path = args[len(args)-2]
				admin = filepath.Join(wsgit.WorktreeCommonDirNoSpawn(root), "worktrees", filepath.Base(path))
				if failure == "no_registration" {
					return nil, injected
				}
				if failure == "incomplete_admin" {
					// Model termination between admin creation and Git's backlink
					// writes; cleanup must not depend on a valid checkout .git.
					if err := os.MkdirAll(admin, 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(admin, "locked"), []byte("added with --lock\n"), 0o600); err != nil {
						t.Fatal(err)
					}
					return nil, injected
				}
				// Match a real add that completed before its Output wrapper
				// reported failure, rather than a failure after add returned.
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("real worktree add: %s: %v", out, err)
				}
				if got := wsgit.WorktreeAdminDirNoSpawn(path); !pathsEqual(got, admin) {
					t.Fatalf("unexpected admin directory %q, want %q", got, admin)
				}
				switch failure {
				case "caller_cancelled":
					cancel()
					return nil, commandCtx.Err()
				case "missing_gitfile":
					if err := os.Remove(filepath.Join(path, ".git")); err != nil {
						t.Fatal(err)
					}
				case "cleanup_error":
					if err := os.WriteFile(filepath.Join(admin, "locked"), []byte("user maintenance\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				return nil, injected
			}}
			unlockTx, err := wsgit.LockGitTransaction(ctx, runner, root)
			if err != nil {
				t.Fatal(err)
			}
			defer unlockTx()
			res, err := acquireWorktreeWithOptions(ctx, runner, nil, root, "develop", "partial-add",
				builtinProfile(t, worktreeProfileFull), pool, "parent",
				func(string) (string, error) { t.Error("failed add reached mint"); return "", nil },
				worktreeAcquireOptions{ReleaseRepoTx: func() { globalReleased = true; unlockTx() }})
			if failure == "caller_cancelled" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("acquire error = %v, want cancellation", err)
				}
			} else if !errors.Is(err, injected) {
				t.Fatalf("acquire error = %v, want injected failure; result %+v", err, res)
			}
			if path == "" || admin == "" || !removedUnderLocks || !globalReleased {
				t.Fatalf("rollback missed add or lock boundary: path=%q admin=%q removedUnderLocks=%v released=%v",
					path, admin, removedUnderLocks, globalReleased)
			}
			if failure == "cleanup_error" {
				if !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), cleanupFailure.Error()) {
					t.Fatalf("cleanup failure omitted path or cause: %v", err)
				}
				data, readErr := os.ReadFile(filepath.Join(admin, "locked"))
				if readErr != nil || string(data) != "user maintenance\n" {
					t.Fatalf("rollback altered a foreign lock: %q %v", data, readErr)
				}
				runGit(t, root, "worktree", "remove", "--force", "--force", path)
				return
			}
			for _, p := range []string{path, admin} {
				if _, e := os.Lstat(p); !errors.Is(e, os.ErrNotExist) {
					t.Errorf("failed add stranded %s: %v (acquire error %v)", p, e, err)
				}
			}
			entries, listErr := listWorktrees(context.Background(), wsgit.ExecRunner{}, root)
			if listErr != nil || len(entries) != 1 {
				t.Errorf("failed add retained registration: %+v %v", entries, listErr)
			}
			if _, branchErr := (wsgit.ExecRunner{}).RunGit(context.Background(), root, "show-ref", "--verify", "--quiet", "refs/heads/partial-add"); branchErr == nil {
				t.Error("failed add created target branch")
			}
		})
	}
}
