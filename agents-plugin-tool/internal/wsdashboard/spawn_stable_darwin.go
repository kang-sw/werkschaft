package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsexecidentity"
)

// stableDaemonName is the fixed executable path launched on macOS so TCC
// permissions attach to one path across rebuilds (combined with a stable code
// signing identity). Content-addressed ws-mcp-dashboard-<sum16> copies stay
// alongside it for last-running-executable.json and rollback/old-launcher
// compatibility.
const stableDaemonName = "ws-mcp-dashboard"

// publisherLockName serializes writers of <bin>/ws-mcp-dashboard. Go
// internal/wsdashboard is its only writer on macOS.
const publisherLockName = "ws-mcp-dashboard.publish.lock"

// AcquirePublisher takes an exclusive flock on a persistent, empty file in
// binDir. Never unlink it. The descriptor is close-on-exec, so spawned
// children never inherit ownership; closing it (including process death)
// releases ownership. The returned release is idempotent.
func AcquirePublisher(ctx context.Context, binDir string) (func(), error) {
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(binDir, publisherLockName))
	// The interval is only contention backoff; the caller's context owns the
	// whole launch budget, including child identity verification.
	ok, err := lock.TryLockContext(ctx, 10*time.Millisecond)
	if err == nil && !ok {
		err = ctx.Err()
		if err == nil {
			err = errors.New("publisher lock not acquired")
		}
	}
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return sync.OnceFunc(func() { _ = lock.Close() }), nil
}

// LaunchExecutable is for winning Ensure candidates only. It retains exe in
// <dir>/bin and publishes a separate single-link copy at
// <dir>/bin/ws-mcp-dashboard under the publisher lock. Product launchers use
// LaunchCandidate and publish again under the lock held through spawn.
func LaunchExecutable(exe, dir string) (string, error) {
	binDir := filepath.Join(dir, stagedBinDir)
	release, err := AcquirePublisher(context.Background(), binDir)
	if err != nil {
		return "", err
	}
	defer release()
	staged, sum, err := stageExecutable(exe, binDir)
	if err != nil {
		return "", err
	}
	return publishCanonical(staged, sum, dir, os.Stderr)
}

// LaunchCandidate retains immutable bytes without changing the current owner
// and without taking the publisher lock. Ensure invokes the spawn/prepare
// callbacks only after keepRunning arbitration.
func LaunchCandidate(exe, dir string) (string, error) {
	own, sum := wsexecidentity.Current()
	if sum != "" && wsexecidentity.MatchesPath(own, exe) {
		// The running image's canonical path may already hold other bytes; the
		// captured identity, never the mutable path, names the twin.
		return verifiedTwin(exe, filepath.Join(dir, stagedBinDir), sum)
	}
	return DaemonExecutable(exe, dir)
}

// verifiedTwin returns the retained ws-mcp-dashboard-<sum16> copy whose bytes
// hash to sum, copying src only when that twin is missing, corrupt or not a
// regular file (never hash a symlink target or special file). The copy fails
// closed if src no longer holds sum.
func verifiedTwin(src, binDir, sum string) (string, error) {
	twin := filepath.Join(binDir, stagedExecutableName(src, sum))
	if info, err := os.Lstat(twin); err == nil && info.Mode().IsRegular() {
		if got, err := fileSHA256(twin); err == nil && got == sum {
			return twin, nil
		}
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	if err := copyExecutableVerified(src, twin, sum); err != nil {
		return "", err
	}
	return twin, nil
}

// publishCanonical atomically installs staged, whose bytes must hash to sum,
// at <dir>/bin/ws-mcp-dashboard. The caller holds the publisher lock. A
// separate single-link inode avoids exposing the retained build name as
// another path to the executable when macOS identifies the daemon for privacy
// permissions; rename leaves running images of the old inode intact.
func publishCanonical(staged, sum, dir string, _ io.Writer) (string, error) {
	binDir := filepath.Join(dir, stagedBinDir)
	dst := filepath.Join(binDir, stableDaemonName)
	if dstInfo, err := statStableExecutable(dst); err == nil {
		if srcInfo, err := os.Stat(staged); err == nil && srcInfo.Size() == dstInfo.Size() {
			if got, err := fileSHA256(dst); err == nil && got == sum {
				return dst, nil
			}
		}
	}
	name, copied, err := copyExecutableTemp(staged, binDir)
	if err != nil {
		return "", err
	}
	defer os.Remove(name)
	if copied != sum {
		return "", fmt.Errorf("canonical executable source hash mismatch: got %s, want %s", copied, sum)
	}
	if err := os.Chmod(name, 0o755); err != nil {
		return "", err
	}
	if err := os.Rename(name, dst); err != nil {
		return "", err
	}
	if _, err := statStableExecutable(dst); err != nil {
		return "", err
	}
	return dst, nil
}

// statStableExecutable accepts only a regular file with mode exactly 0755 and
// one link, never a symlink or hardlink to a retained build.
func statStableExecutable(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode() != 0o755 || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, fmt.Errorf("stable daemon executable must be a mode 0755 regular file with one link: %s", path)
	}
	return info, nil
}
