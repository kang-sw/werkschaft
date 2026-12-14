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

	"github.com/gofrs/flock"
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
	t.Parallel()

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
	// Unblock discovery after starting a competing acquisition; either may win mutation admission.
	release()
	first, second := joinFirst(), joinSecond()
	if first.err != nil || second.err != nil {
		t.Fatalf("first=%v second=%v", first.err, second.err)
	}
	if first.result.Path == second.result.Path ||
		(first.result.Path != candidate && second.result.Path != candidate) ||
		(first.result.Reused == second.result.Reused) {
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
}

func TestWorktreeAcquireRechecksCandidateUnderTransaction(t *testing.T) {
	t.Parallel()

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

func TestWorktreeAcquireFreshRegistrationExcludesOrphanRemoval(t *testing.T) {
	t.Parallel()

	root := profileWorktreeFixture(t)
	pool := acquireTempDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	var path string
	reserved := make(chan struct{})
	proceed := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	runner := wsgit.ExecRunner{Output: func(ctx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
		if slices.Contains(args, "worktree") && slices.Contains(args, "add") {
			path = args[len(args)-2]
			// Mkdir has happened, but Git has not registered the path yet.
			close(reserved)
			select {
			case <-proceed:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return cmd.CombinedOutput()
	}}
	joinAcquire, _ := startProvisioningAcquire(t, func() (worktreeAcquireResult, error) {
		return acquireWorktreeWithOptions(ctx, runner, nil, root, "develop", "fresh", builtinProfile(t, worktreeProfileFull), pool, "parent",
			func(string) (string, error) { return "fresh-worker", nil }, worktreeAcquireOptions{})
	})
	var joinRemove func()
	t.Cleanup(func() {
		release()
		cancel()
		joinAcquire()
		if joinRemove != nil {
			joinRemove()
		}
	})
	wstestutil.WaitSignal(t, "fresh registration reached reserved-directory barrier", reserved)
	if entries, err := listWorktrees(ctx, wsgit.ExecRunner{}, root); err != nil || registeredAtOrAbove(entries, path) {
		t.Fatalf("barrier is not before registration: entries=%+v err=%v", entries, err)
	}
	if offender, err := orphanOffender(path); err != nil || offender != "" {
		t.Fatalf("barrier directory is not orphan-eligible: offender=%q err=%v", offender, err)
	}
	// A nonblocking lock attempt proves exclusion at the vulnerable Mkdir/add
	// boundary without relying on how quickly the competing remover is scheduled.
	competitor := flock.New(filepath.Join(wsgit.WorktreeCommonDirNoSpawn(root), "ws-worktree-acquire.lock"))
	held, err := competitor.TryLock()
	if held {
		_ = competitor.Unlock()
	}
	if err != nil || held {
		t.Fatalf("fresh registration does not exclude orphan removal: held=%v err=%v", held, err)
	}
	started, checked, removed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var removal worktreeRemoveResult
	var removeErr error
	removeRunner := acquireRunnerFunc(func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		out, err := (wsgit.ExecRunner{}).RunGit(ctx, dir, args...)
		if slices.Equal(args, []string{"worktree", "list", "--porcelain"}) {
			close(checked)
		}
		return out, err
	})
	go func() {
		defer close(removed)
		close(started)
		removal, removeErr = removeOrphanPoolDir(ctx, removeRunner, root, orphanPoolDir{target: path, poolRoot: pool})
	}()
	joinRemove = func() { wstestutil.WaitSignal(t, "orphan remover joined", removed) }
	wstestutil.WaitSignal(t, "orphan removal competing with registration", started)
	release()
	acquired := joinAcquire()
	joinRemove()
	wstestutil.WaitSignal(t, "orphan remover final registration check", checked)
	if acquired.err != nil || acquired.result.Path != path {
		t.Fatalf("acquisition failed: %+v err=%v", acquired.result, acquired.err)
	}
	if removeErr == nil || removal.Removed || !strings.Contains(removeErr.Error(), "became a registered git worktree") {
		t.Fatalf("orphan remover retired fresh checkout: %+v err=%v", removal, removeErr)
	}
	if _, err := os.Stat(filepath.Join(path, ".git")); err != nil {
		t.Fatalf("fresh checkout disappeared: %v", err)
	}
}

func TestWorktreeAcquireCandidateLossExhaustionAllocatesFresh(t *testing.T) {
	t.Parallel()

	root := profileWorktreeFixture(t)
	pool := acquireTempDir(t)
	var candidates []string
	for i := 0; i < 4; i++ {
		path := filepath.Join(pool, fmt.Sprintf("candidate-%d", i))
		runGit(t, root, "worktree", "add", "--detach", path, "develop")
		candidates = append(candidates, path)
	}
	type competingClaim struct {
		path, branch string
		lease        worktreeLease
	}
	var claims []competingClaim
	probes := 0
	runner := acquireRunnerFunc(func(ctx context.Context, dir string, args ...string) ([]byte, error) {
		if slices.Contains(args, "status") && slices.Contains(candidates, dir) {
			probes++
			if len(claims) < 3 {
				branch := fmt.Sprintf("competitor-%d", len(claims))
				lease := worktreeLease{WorkerKey: branch, ParentKey: "other-parent", AcquiredAt: "2026-12-12T00:00:00Z"}
				// Invalidate exactly the discovery whose lease/detached checks just passed.
				runGit(t, dir, "checkout", "-b", branch)
				if err := writeWorktreeLease(ctx, wsgit.ExecRunner{}, dir, lease); err != nil {
					return nil, err
				}
				claims = append(claims, competingClaim{dir, branch, lease})
			}
		}
		return (wsgit.ExecRunner{}).RunGit(ctx, dir, args...)
	})
	acquired, err := acquireWorktreeWithOptions(context.Background(), runner, nil, root, "develop", "fresh-after-contention",
		builtinProfile(t, worktreeProfileFull), pool, "parent", func(string) (string, error) { return "fresh-worker", nil }, worktreeAcquireOptions{})
	if err != nil || acquired.Reused || slices.Contains(candidates, acquired.Path) || len(claims) != 3 || probes != 3 {
		t.Fatalf("retry exhaustion did not bypass reuse: acquired=%+v err=%v claims=%+v probes=%d", acquired, err, claims, probes)
	}
	for _, claim := range claims {
		if got := strings.TrimSpace(string(runGitOutput(t, claim.path, "symbolic-ref", "--short", "HEAD"))); got != claim.branch {
			t.Errorf("competitor branch changed: got=%s want=%s", got, claim.branch)
		}
		if provisioningOID(t, root, claim.branch) != provisioningOID(t, root, "develop") {
			t.Errorf("competitor ref changed: %s", claim.branch)
		}
		lease, err := readWorktreeLease(context.Background(), wsgit.ExecRunner{}, claim.path)
		if err != nil || lease == nil || lease.WorkerKey != claim.lease.WorkerKey || lease.ParentKey != claim.lease.ParentKey || lease.AcquiredAt != claim.lease.AcquiredAt {
			t.Errorf("competing lease changed: lease=%+v err=%v", lease, err)
		}
	}
	for _, path := range candidates {
		if !slices.ContainsFunc(claims, func(c competingClaim) bool { return c.path == path }) {
			if got := strings.TrimSpace(string(runGitOutput(t, path, "rev-parse", "--abbrev-ref", "HEAD"))); got != "HEAD" {
				t.Errorf("unused candidate was attached: %s", got)
			}
		}
	}
}

func TestWorktreeAcquirePublishedLeaseDiagnostic(t *testing.T) {
	t.Parallel()

	root := profileWorktreeFixture(t)
	pool := acquireTempDir(t)
	profile := builtinProfile(t, worktreeProfileFull)
	publication, proceed := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(proceed) }) }
	join, _ := startProvisioningAcquire(t, func() (worktreeAcquireResult, error) {
		return acquireWorktreeWithOptions(ctx, wsgit.ExecRunner{}, nil, root, "develop", "published", profile, pool, "parent", func(string) (string, error) {
			close(publication)
			select {
			case <-proceed:
				return "published-worker", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}, worktreeAcquireOptions{})
	})
	t.Cleanup(func() { release(); cancel(); join() })
	wstestutil.WaitSignal(t, "acquisition reached lease publication", publication)
	release()
	first := join() // Completion is the publication barrier; HEAD attachment alone is not.
	if first.err != nil {
		t.Fatal(first.err)
	}
	second, err := acquireWorktreeWithOptions(ctx, wsgit.ExecRunner{}, nil, root, "develop", "next", profile, pool, "parent",
		func(string) (string, error) { return "next-worker", nil }, worktreeAcquireOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(second.SkippedCandidates, func(s worktreeSkippedCandidate) bool { return s.Path == first.result.Path && s.Reason == "leased" }) {
		t.Fatalf("published lease did not determine skip reason: %+v", second.SkippedCandidates)
	}
}
