package wsindex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// packedRefsLockName is Git's lock on the clone-shared packed-refs file. It
// lives in the common dir, so every linked worktree contends on one file.
const packedRefsLockName = "packed-refs.lock"

// packedRefsLockBackoff is the wait before each retry of a local git command
// that failed on packed-refs.lock; its length+1 is the attempt bound. Git
// already waits core.packedRefsTimeout (1s by default) per attempt, so the
// schedule stays short.
var packedRefsLockBackoff = []time.Duration{
	50 * time.Millisecond,
	100 * time.Millisecond,
	200 * time.Millisecond,
}

// isPackedRefsLock reports whether a git failure was contention on
// packed-refs.lock. It is checked before isRefLockMiss: Git words this
// failure with ref-lock phrases, yet it says nothing about the ref's tip.
func isPackedRefsLock(err error) bool {
	var gitErr *GitError
	return errors.As(err, &gitErr) && strings.Contains(strings.ToLower(gitErr.Stderr), packedRefsLockName)
}

// waitCtx blocks for d or until ctx ends.
func waitCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// retryPackedRefsLock runs op, retrying with bounded backoff only while it
// fails on packed-refs.lock. Success and every other failure return on the
// first attempt with no extra I/O. Exhausted contention returns the last
// failure with the stale-lock diagnostic; a ctx end during backoff returns the
// last failure joined with ctx.Err().
func (c *Client) retryPackedRefsLock(ctx context.Context, op func() error) error {
	for attempt := 0; ; attempt++ {
		err := op()
		if err == nil || !isPackedRefsLock(err) {
			return err
		}
		if attempt >= len(packedRefsLockBackoff) {
			return c.diagnosePackedRefsLock(err, attempt+1)
		}
		wait := c.wait
		if wait == nil {
			wait = waitCtx
		}
		if werr := wait(ctx, packedRefsLockBackoff[attempt]); werr != nil {
			return fmt.Errorf("%w; packed-refs.lock retry interrupted: %w", err, werr)
		}
	}
}

// diagnosePackedRefsLock adds recovery guidance once packed-refs.lock
// contention outlasted every retry. The lock stays Git-owned: it is only
// stat'ed, never removed, and age alone never proves staleness.
func (c *Client) diagnosePackedRefsLock(cause error, attempts int) error {
	path := filepath.Join(c.commonDir, packedRefsLockName)
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%w; Git packed-refs lock %q stayed contended across %d attempts and is now absent; retry the operation", cause, path, attempts)
	}
	age := c.now().Sub(info.ModTime())
	if age < 0 {
		age = 0
	}
	return fmt.Errorf("%w; Git packed-refs lock %q persisted across %d attempts (age=%s). Verify no live Git process is using this repository, then remove this lock file only if stale and retry; it was not removed automatically", cause, path, attempts, age.Round(time.Second))
}
