package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsgit"
)

// A release reserves its target outside the pool-wide lock, including while
// it is detached and unleased. The lock file is shared with agent.spawn's
// worktree reservation via wsgit.WorktreeReleaseLock so a spawn cannot slip in
// between release's bound-child check and its reset/clean. Acquisition takes
// it exclusively, without waiting, on each reuse candidate it checks and
// holds it on the claimed one until its lease is published: a held lock (a
// release, or a spawn registering a child) makes the candidate busy.
func worktreeReleaseLock(ctx context.Context, runner wsgit.Runner, target string) (*flock.Flock, error) {
	return wsgit.WorktreeReleaseLock(ctx, runner, target)
}

func reserveWorktreeRelease(ctx context.Context, runner wsgit.Runner, path, pool string, caller *worktreeReleaseCaller) (string, worktreeEntry, func(), error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", worktreeEntry{}, nil, fmt.Errorf("worktree.release requires a path")
	}
	// Global lock order is acyclic: ws-repo-git-tx.lock ->
	// ws-worktree-acquire.lock -> exclusive release flock -> worktreeExecFence.
	// Hooks and daemon checks run after the pool lock is released; never re-enter
	// a global lock while holding only a per-worktree reservation.
	waitCtx, cancel := context.WithTimeout(ctx, worktreeAcquireLockTimeout)
	defer cancel()
	unlockPool, err := lockWorktreePoolWithMeta(waitCtx, runner, path, "worktree.release", wsgit.LockHolderMeta{Operation: "worktree.release", Worktree: path})
	if err != nil {
		return "", worktreeEntry{}, nil, fmt.Errorf("%w; nothing was changed, release again", err)
	}
	lock, err := worktreeReleaseLock(waitCtx, runner, path)
	if err != nil {
		unlockPool()
		return "", worktreeEntry{}, nil, fmt.Errorf("worktree.release: %w", err)
	}
	locked, err := lock.TryLockContext(waitCtx, 50*time.Millisecond)
	if !locked || err != nil {
		unlockPool()
		if err == nil {
			err = context.DeadlineExceeded
		}
		return "", worktreeEntry{}, nil, fmt.Errorf("worktree.release: contention waiting for target release lock: %w; nothing was changed, release again", err)
	}
	unlock := func() { _ = lock.Unlock() }
	// Validate ownership and read checkout facts only after admission and
	// after any preceding acquire has published its holder and branch.
	target, entry, _, err := ownedPoolWorktree(ctx, runner, path, pool, "worktree.release")
	if err == nil && caller != nil && !caller.Force {
		err = releaseHolderCheck(ctx, runner, target, *caller)
	}
	unlockPool()
	// Check daemon-wide bound children while still holding the exclusive
	// per-worktree lock (and after releasing the pool lock so a forwarded
	// query never stalls unrelated pool operations). Because agent.spawn takes
	// a shared lock on this same file while registering its child, no spawn
	// can slip in between this check and release hygiene.
	if err == nil && caller != nil && !caller.Force && caller.CheckChildren != nil {
		err = caller.CheckChildren(ctx, target)
	}
	// Running hosted exec jobs live outside the conversations CheckChildren
	// sees; one whose cwd is in the tree is wiped by hygiene just the same.
	// A non-forced release names them here.
	if err == nil && caller != nil && !caller.Force && caller.CheckExecJobs != nil {
		err = caller.CheckExecJobs(target)
	}
	// The fence refuses any release (force included) while a job runs in
	// the tree, and holds new launches off until the release is over.
	if err == nil && caller != nil && caller.FenceExec != nil {
		var unfence func()
		if unfence, err = caller.FenceExec(target); err == nil {
			lockOnly := unlock
			unlock = func() {
				unfence()
				lockOnly()
			}
		} else {
			err = fmt.Errorf("worktree.release refuses %s: %w. Nothing was changed", target, err)
		}
	}
	// Learn what is bound before the release, so a notice a daemon cannot take
	// (one that predates release notices) warns naming the agents it leaves
	// running.
	if err == nil && caller != nil && caller.CheckNotice != nil {
		caller.bindings = caller.CheckNotice(ctx, target)
	}
	if err != nil {
		unlock()
		return "", worktreeEntry{}, nil, err
	}
	return target, entry, unlock, nil
}
