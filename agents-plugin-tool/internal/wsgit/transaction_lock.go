package wsgit

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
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
	return LockGitTransactionWithMeta(ctx, runner, root, LockHolderMeta{Operation: "git.transaction", Worktree: root})
}

// LockGitTransactionWithMeta serializes mutations and publishes optional diagnostics.
func LockGitTransactionWithMeta(ctx context.Context, runner Runner, root string, meta LockHolderMeta) (func(), error) {
	return lockGitTransaction(ctx, runner, root, GitTransactionLockTimeout, meta)
}

func lockGitTransaction(ctx context.Context, runner Runner, root string, wait time.Duration, metadata ...LockHolderMeta) (func(), error) {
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
		holder := FormatLockHolderMeta(lockPath)
		if holder != "" {
			holder = "; " + holder
		}
		return nil, fmt.Errorf("repo Git transaction: contention waiting for lock %s (wait bounded by %s)%s: %w", lockPath, wait, holder, err)
	}
	if err := waitCtx.Err(); err != nil {
		_ = lock.Unlock()
		return nil, err
	}
	var meta LockHolderMeta
	if len(metadata) > 0 {
		meta = metadata[0]
	}
	if meta.Operation == "" {
		meta.Operation = "git.transaction"
	}
	if meta.Worktree == "" {
		meta.Worktree = root
	}
	token := WriteLockHolderMeta(lockPath, meta)
	var once sync.Once
	return func() { once.Do(func() { ClearLockHolderMeta(lockPath, token); _ = lock.Unlock() }) }, nil
}
