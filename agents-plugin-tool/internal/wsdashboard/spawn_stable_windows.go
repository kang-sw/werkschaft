package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsexecidentity"
	"golang.org/x/sys/windows"
)

const canonicalDaemonName = "ws-mcp-dashboard.exe"
const publisherLockName = "ws-mcp-dashboard.publish.lock"

// AcquirePublisher opens a plain, empty file with share mode zero. Python's
// CreateFileW and Node's UV_FS_O_EXLOCK use the same exclusion domain. Never
// unlink it. Handle close (including process death) releases ownership.
func AcquirePublisher(ctx context.Context, binDir string) (func(), error) {
	return acquirePublisherLock(ctx, binDir, windows.GENERIC_READ|windows.GENERIC_WRITE, 0)
}

// AcquirePublisherReader excludes publishers while allowing simultaneous readers.
// It uses the publisher's persistent lock file, creating it if absent.
func AcquirePublisherReader(ctx context.Context, binDir string) (func(), error) {
	return acquirePublisherLock(ctx, binDir, windows.GENERIC_READ, windows.FILE_SHARE_READ)
}

func acquirePublisherLock(ctx context.Context, binDir string, access, share uint32) (func(), error) {
	if err := os.MkdirAll(binDir, 0755); err != nil {
		return nil, err
	}
	p, err := windows.UTF16PtrFromString(filepath.Join(binDir, publisherLockName))
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(p, access, share, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil {
			return sync.OnceFunc(func() { windows.CloseHandle(h) }), nil
		}
		if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return nil, err
		}
		// This is only contention backoff; the caller's existing context owns the
		// entire launch budget, including child identity verification.
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// LaunchExecutable is for winning Ensure candidates only. Product launchers
// use LaunchCandidate and publish again under the lock held through spawn.
func LaunchExecutable(exe, dir string) (string, error) {
	release, err := AcquirePublisher(context.Background(), filepath.Join(dir, stagedBinDir))
	if err != nil {
		return "", err
	}
	defer release()
	staged, sum, err := stageExecutable(exe, filepath.Join(dir, stagedBinDir))
	if err != nil {
		return "", err
	}
	return publishCanonical(staged, sum, dir, os.Stderr)
}

// LaunchCandidate retains immutable bytes without changing the current owner.
// Ensure invokes the spawn/prepare callbacks only after keepRunning arbitration.
func LaunchCandidate(exe, dir string) (string, error) {
	own, sum := wsexecidentity.Current()
	if sum != "" && wsexecidentity.MatchesPath(own, exe) {
		twin := filepath.Join(dir, stagedBinDir, stagedExecutableName(exe, sum))
		if got, err := fileSHA256(twin); err == nil && got == sum {
			return twin, nil
		}
		if err := os.MkdirAll(filepath.Dir(twin), 0755); err != nil {
			return "", err
		}
		if err := copyExecutableVerified(exe, twin, sum); err != nil {
			return "", err
		}
		return twin, nil
	}
	return DaemonExecutable(exe, dir)
}

func cleanupCanonicalAsides(binDir string, logw io.Writer) {
	entries, err := os.ReadDir(binDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !canonicalAsideName(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		p := filepath.Join(binDir, e.Name())
		if err := os.Remove(p); err != nil && logw != nil {
			// ACCESS_DENIED (mapped image) and SHARING_VIOLATION (e.g. AV) both
			// retain the file for the next startup/publication; never force deletion.
			fmt.Fprintf(logw, "dashboard: retained executable aside %s: %v\n", p, err)
		}
	}
}

func publishCanonical(staged, sum, dir string, logw io.Writer) (string, error) {
	binDir := filepath.Join(dir, stagedBinDir)
	dst := filepath.Join(binDir, canonicalDaemonName)
	cleanupCanonicalAsides(binDir, logw)
	if got, err := fileSHA256(dst); err == nil && got == sum {
		return dst, nil
	}
	name, copied, err := copyExecutableTemp(staged, binDir)
	if err != nil {
		return "", err
	}
	defer os.Remove(name)
	if copied != sum {
		return "", fmt.Errorf("canonical executable source hash mismatch: got %s, want %s", copied, sum)
	}
	if err := renameCanonicalAside(name, dst, os.Rename); err != nil {
		return "", err
	}
	cleanupCanonicalAsides(binDir, logw)
	return dst, nil
}

// The temp name is unique in this directory, so its corresponding .old name
// cannot collide with another publisher's live image. Rollback never removes
// the old image when publishing the verified temp fails.
func renameCanonicalAside(temp, dst string, rename func(string, string) error) error {
	aside := dst + "." + filepath.Base(temp) + ".old"
	moved := false
	if _, err := os.Lstat(dst); err == nil {
		if err = rename(dst, aside); err != nil {
			return err
		}
		moved = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := rename(temp, dst); err != nil {
		if moved {
			return errors.Join(err, rename(aside, dst))
		}
		return err
	}
	return nil
}
