package mcp

import (
	"context"
	"fmt"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsgit"
)

// A removal reservation is acquired without waiting. Step 1 must never wait
// for a global lock; step 2 must never wait for provisioning to finish.
type worktreeRemovalReservation struct {
	lock              *flock.Flock
	unfence           func()
	staleProvisioning bool
}

func (r *worktreeRemovalReservation) closeFlock() error {
	if r.lock == nil {
		return nil
	}
	err := r.lock.Close()
	if err == nil {
		r.lock = nil
	}
	return err
}

func (r *worktreeRemovalReservation) release() error {
	if r.unfence != nil {
		r.unfence()
		r.unfence = nil
	}
	return r.closeFlock()
}

func reserveWorktreeRemoval(ctx context.Context, runner wsgit.Runner, target, adminDir string, fenceExec func(string) (func(), error), occupancy func(context.Context, string) (worktreeOccupancy, error), recoverStale bool) (_ *worktreeRemovalReservation, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lock, err := worktreeReleaseLock(ctx, runner, target)
	if err != nil {
		return nil, fmt.Errorf("worktree.remove: resolve release reservation for %s: %w", target, err)
	}
	r := &worktreeRemovalReservation{lock: lock}
	defer func() {
		if err != nil {
			r.release()
		}
	}()
	locked, err := lock.TryLock()
	if err != nil {
		return nil, fmt.Errorf("worktree.remove: reserve %s: %w", target, err)
	}
	if !locked {
		return nil, fmt.Errorf("worktree.remove refuses %s: its release reservation is busy (provisioning, releasing, or registering an agent); nothing was removed, remove again", target)
	}
	if fenceExec != nil {
		r.unfence, err = fenceExec(target)
		if err != nil {
			return nil, fmt.Errorf("worktree.remove refuses %s: %w. Nothing was removed", target, err)
		}
	}
	// In particular, a fresh --no-checkout --lock registration must return
	// before any Git discovery/status can delay Phase A's flock retry.
	present, provisioning, _, reason, err := inspectWorktreeGitLock(adminDir)
	if err != nil {
		return nil, fmt.Errorf("worktree.remove: inspect lock of %s: %w", target, err)
	}
	if present {
		if !provisioning {
			return nil, fmt.Errorf("worktree.remove refuses %s: it is locked (%s); unlock it with git worktree unlock, then remove again. Nothing was changed", target, reason)
		}
		if !recoverStale {
			return nil, fmt.Errorf("worktree.remove refuses %s: a provisioning reservation appeared during removal; nothing was removed, remove again", target)
		}
		r.staleProvisioning = true
		// Recovery follows ownership validation in the caller, under this
		// same exclusive flock. The early check itself changes no lock files.
	}
	if _, err := removeOccupancyCheck(ctx, target, nil, occupancy); err != nil {
		return nil, err
	}
	return r, nil
}
