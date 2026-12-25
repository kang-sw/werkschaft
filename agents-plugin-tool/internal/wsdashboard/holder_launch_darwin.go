package wsdashboard

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

// PrepareHolderLaunch restores this daemon's build at the canonical
// <dir>/bin/ws-mcp-dashboard path only when no starter owns the handoff. Lock
// order is starter -> publisher: the reverse probe MUST be nonblocking, and all
// waiting for a starter happens after publisher release. The returned release
// holds the publisher lock until the caller has verified the launched image.
func PrepareHolderLaunch(ctx context.Context, dir, ownPath, ownHash string, logw io.Writer) (string, func(), error) {
	return prepareHolderLaunch(ctx, dir, ownPath, ownHash, logw, func(lock *flock.Flock) (bool, error) { return lock.TryLock() })
}

func prepareHolderLaunch(ctx context.Context, dir, ownPath, ownHash string, logw io.Writer, probe func(*flock.Flock) (bool, error)) (string, func(), error) {
	if len(ownHash) != 64 {
		return "", nil, fmt.Errorf("cannot prepare holder without captured daemon hash")
	}
	binDir := filepath.Join(dir, stagedBinDir)
	canonical := filepath.Join(binDir, stableDaemonName)
	for {
		release, err := AcquirePublisher(ctx, binDir)
		if err != nil {
			return "", nil, err
		}
		// Only a regular, single-link 0755 file counts as the current owner;
		// anything else (symlink, hardlink, wrong mode) is treated as foreign
		// and replaced by rename, which never follows the old entry.
		current := ""
		if _, err := statStableExecutable(canonical); err == nil {
			current, _ = fileSHA256(canonical)
		}

		lock := flock.New(filepath.Join(dir, "launcher-start.lock"))
		restore, deferred, err := holderLaunchDecision(current, ownHash, func() (bool, error) { return probe(lock) })
		if err != nil {
			release()
			return "", nil, err
		}
		if !restore && !deferred {
			return canonical, release, nil
		}
		if restore {
			// The probe held the starter lock only to prove no starter exists.
			lock.Unlock()
			// Retained twins are never executed: verify their bytes (or re-copy
			// from the still-valid running image) and publish a separate inode.
			twin, err := verifiedTwin(ownPath, binDir, ownHash)
			if err != nil {
				release()
				return "", nil, fmt.Errorf("cannot restore daemon executable: retained twin missing/corrupt and running bytes unavailable: %w", err)
			}
			path, err := publishCanonical(twin, ownHash, dir, logw)
			if err != nil {
				release()
				return "", nil, err
			}
			return path, release, nil
		}
		release()
		// The starter may publish a successor; do not downgrade while it owns the
		// handoff, and do not wait on that lock while holding the publisher lock.
		ok, err := lock.TryLockContext(ctx, 10*time.Millisecond)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			return "", nil, ctx.Err()
		}
		lock.Unlock()
	}
}
