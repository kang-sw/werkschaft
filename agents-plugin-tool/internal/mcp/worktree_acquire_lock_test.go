package mcp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWorktreeInspectSkipsStatusBeforeEligibility(t *testing.T) {
	for _, reason := range []string{"leased", "profile_mismatch", "quarantined", "occupied", "busy", "clean"} {
		t.Run(reason, func(t *testing.T) {
			_, _, entries, _ := worktreeListInventory(t, 1)
			path := entries[0].Path
			admin := filepath.Join(path, ".git")
			if reason != "leased" {
				if err := os.Remove(filepath.Join(admin, worktreeLeaseFileName)); err != nil {
					t.Fatal(err)
				}
			}
			opts := worktreeAcquireOptions{}
			switch reason {
			case "profile_mismatch":
				if err := writeWorktreeMarker(context.Background(), wsgit.ExecRunner{}, path, worktreeMarker{Profile: "other"}); err != nil {
					t.Fatal(err)
				}
			case "quarantined":
				if err := writeWorktreeMarker(context.Background(), wsgit.ExecRunner{}, path, worktreeMarker{Profile: worktreeProfileFull, Quarantine: &worktreeQuarantine{}}); err != nil {
					t.Fatal(err)
				}
			case "occupied":
				opts.InspectOccupancy = func(context.Context, string) ([]string, error) { return []string{"holder"}, nil }
			case "busy":
				opts.Busy = func(context.Context, string) bool { return true }
			}
			calls := 0
			runner := acquireRunnerFunc(func(ctx context.Context, dir string, args ...string) ([]byte, error) {
				calls++
				if !slices.Equal(args, []string{"--no-optional-locks", "status", "--porcelain"}) {
					t.Errorf("unexpected probe: %v", args)
				}
				return nil, nil
			})
			_, skipped := inspectReusableWorktree(context.Background(), runner, nil, path, worktreeProfileFull, opts)
			if reason == "clean" {
				if skipped != nil || calls != 1 {
					t.Fatalf("skip=%+v calls=%d", skipped, calls)
				}
			} else {
				want := reason
				if want == "busy" {
					want = "occupied"
				}
				if skipped == nil || skipped.Reason != want || calls != 0 {
					t.Fatalf("skip=%+v want=%s calls=%d", skipped, want, calls)
				}
			}
		})
	}
}

func TestWorktreeAcquireScanReleasesRepoTransactionAndSerializesClaims(t *testing.T) {
	root := profileWorktreeFixture(t)
	pool := acquireTempDir(t)
	candidate := filepath.Join(pool, "candidate")
	runGit(t, root, "worktree", "add", "--detach", candidate, "develop")
	profile := builtinProfile(t, worktreeProfileFull)
	entered, proceed := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var configured atomic.Int32
	runner := wsgit.ExecRunner{Output: func(ctx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
		if cmd.Cancel == nil || cmd.WaitDelay != 5*time.Second {
			return nil, fmt.Errorf("Phase A command lacks tree cancellation: %v", args)
		}
		configured.Add(1)
		if slices.Contains(args, "status") {
			if !slices.Contains(args, "--no-optional-locks") {
				return nil, fmt.Errorf("optional locks enabled: %v", args)
			}
			once.Do(func() {
				close(entered)
				select {
				case <-proceed:
				case <-ctx.Done():
				}
			})
		}
		return cmd.CombinedOutput()
	}}
	acquire := func(branch string) (worktreeAcquireResult, error) {
		return acquireWorktreeWithOptions(ctx, runner, nil, root, "develop", branch, profile, pool, "parent", func(string) (string, error) { return branch, nil }, worktreeAcquireOptions{})
	}
	joinFirst, _ := startProvisioningAcquire(t, func() (worktreeAcquireResult, error) { return acquire("first") })
	defer joinFirst()
	defer release()
	wstestutil.WaitSignal(t, "candidate status scanning entered", entered)
	lockCtx, lockCancel := context.WithDeadline(ctx, wstestutil.Deadline(t, 5*time.Second))
	unlock, err := wsgit.LockGitTransactionWithMeta(lockCtx, wsgit.ExecRunner{}, root, wsgit.LockHolderMeta{Operation: "scan competitor"})
	lockCancel()
	if err != nil {
		t.Fatalf("candidate scan held repo transaction: %v", err)
	}
	unlock()
	joinSecond, _ := startProvisioningAcquire(t, func() (worktreeAcquireResult, error) { return acquire("second") })
	defer joinSecond()
	// Both calls are active while the first candidate's probe is blocked.
	release()
	first, second := joinFirst(), joinSecond()
	if first.err != nil || second.err != nil {
		t.Fatalf("first=%v second=%v", first.err, second.err)
	}
	if first.result.Path == second.result.Path || !first.result.Reused || first.result.Path != candidate {
		t.Fatalf("double allocation or lost reuse: first=%+v second=%+v", first.result, second.result)
	}
	if configured.Load() == 0 {
		t.Fatal("no concrete subprocesses inspected")
	}
	for _, result := range []worktreeAcquireResult{first.result, second.result} {
		lease, err := readWorktreeLease(ctx, wsgit.ExecRunner{}, result.Path)
		if err != nil || lease == nil || lease.WorkerKey != result.WorkerKey {
			t.Fatalf("lease=%+v result=%+v err=%v", lease, result, err)
		}
	}
	if !slices.ContainsFunc(second.result.SkippedCandidates, func(s worktreeSkippedCandidate) bool { return s.Path == candidate && s.Reason == "leased" }) {
		t.Fatalf("attached leased candidate did not report lease: %+v", second.result.SkippedCandidates)
	}
}

func TestWorktreeAcquireRechecksCandidateUnderTransaction(t *testing.T) {
	root := profileWorktreeFixture(t)
	pool := acquireTempDir(t)
	candidate := filepath.Join(pool, "candidate")
	runGit(t, root, "worktree", "add", "--detach", candidate, "develop")
	var changed bool
	runner := acquireRunnerFunc(func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		if slices.Contains(args, "status") && !changed {
			changed = true
			runGit(t, candidate, "checkout", "-b", "taken")
		}
		return (wsgit.ExecRunner{}).RunGit(ctx, dir, args...)
	})
	res, err := provisionWorktree(context.Background(), runner, nil, root, "develop", "target", builtinProfile(t, worktreeProfileFull), pool)
	if err != nil || res.Reused || res.Path == candidate {
		t.Fatalf("result=%+v error=%v", res, err)
	}
	if got := strings.TrimSpace(string(runGitOutput(t, candidate, "symbolic-ref", "--short", "HEAD"))); got != "taken" {
		t.Fatalf("changed branch mutated: %s", got)
	}
}
