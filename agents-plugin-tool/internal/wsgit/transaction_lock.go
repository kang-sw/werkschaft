package wsgit

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

// GitTransactionLockTimeout bounds cooperative lock contention, including a
// Git hook calling back into a mutation tool on the same clone.
const GitTransactionLockTimeout = 30 * time.Second

// LockGitTransaction serializes complete Git mutations across linked worktrees
// and processes. Call before pool/release locks and hold through post-mutation
// inspection. Hooks and in-daemon callbacks must not re-enter mutation tools.
// This persistent type-5 Git admin file is never unlinked, preserving its inode.
func LockGitTransaction(ctx context.Context, runner Runner, root string) (func(), error) {
	return lockGitTransaction(ctx, runner, root, GitTransactionLockTimeout)
}

func lockGitTransaction(ctx context.Context, runner Runner, root string, wait time.Duration) (func(), error) {
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if err := waitCtx.Err(); err != nil {
		return nil, err
	}
	out, err := runner.RunGit(waitCtx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, fmt.Errorf("repo Git transaction: resolve common directory: %w", err)
	}
	common, err := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	if err != nil {
		return nil, fmt.Errorf("repo Git transaction: canonicalize common directory: %w", err)
	}
	lockPath := filepath.Join(common, "ws-repo-git-tx.lock")
	if err := waitCtx.Err(); err != nil {
		return nil, err
	}
	lock := flock.New(lockPath)
	locked, err := lock.TryLockContext(waitCtx, 50*time.Millisecond)
	if err != nil || !locked {
		if err == nil {
			err = context.DeadlineExceeded
		}
		return nil, fmt.Errorf("repo Git transaction: contention waiting for lock %s (wait bounded by %s): %w", lockPath, wait, err)
	}
	if err := waitCtx.Err(); err != nil {
		_ = lock.Unlock()
		return nil, err
	}
	return func() { _ = lock.Unlock() }, nil
}
