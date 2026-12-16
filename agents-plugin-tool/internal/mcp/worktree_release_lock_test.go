package mcp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWorktreeReleaseTakesPoolLockBeforeTargetFlock(t *testing.T) {
	root := profileWorktreeFixture(t)
	wt := removableWorktree(t, root)
	runner := wsgit.ExecRunner{}
	poolUnlock, err := lockWorktreeAcquire(context.Background(), runner, root)
	if err != nil {
		t.Fatal(err)
	}
	poolUnlocked := false
	defer func() {
		if !poolUnlocked {
			poolUnlock()
		}
	}()

	entered := make(chan struct{})
	continueAttempt := make(chan struct{})
	worktreeReleaseBeforePoolLockAttempt = func(string) {
		close(entered)
		<-continueAttempt
	}
	t.Cleanup(func() { worktreeReleaseBeforePoolLockAttempt = nil })

	type result struct {
		unlock func()
		err    error
	}
	done := make(chan result, 1)
	completed := make(chan struct{})
	go func() {
		_, _, unlock, err := reserveWorktreeRelease(context.Background(), runner, wt.Path, wt.Pool, nil)
		done <- result{unlock: unlock, err: err}
		close(completed)
	}()
	wstestutil.WaitSignal(t, "release reaches pool lock attempt", entered)

	targetLock, err := worktreeReleaseLock(context.Background(), runner, wt.Path)
	if err != nil {
		t.Fatal(err)
	}
	targetFree, err := targetLock.TryLock()
	if err != nil {
		targetLock.Close()
		t.Fatal(err)
	}
	if !targetFree {
		targetLock.Close()
		t.Fatal("release acquired the target flock before waiting for the pool lock")
	}
	if err := targetLock.Unlock(); err != nil {
		targetLock.Close()
		t.Fatal(err)
	}
	if err := targetLock.Close(); err != nil {
		t.Fatal(err)
	}

	close(continueAttempt)
	poolUnlock()
	poolUnlocked = true
	wstestutil.WaitSignal(t, "release completes after pool lock is released", completed)
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	if got.unlock == nil {
		t.Fatal("release did not return a target unlock function")
	}
	got.unlock()
}

// No Git discovery may precede an already-held target guard. In particular,
// Windows process startup can exhaust a short caller deadline before Git's
// --absolute-git-dir returns, hiding contention behind a discovery error.
func TestWorktreeReleaseContentionBeforeGitDiscovery(t *testing.T) {
	t.Parallel()

	for _, relative := range []bool{false, true} {
		t.Run(map[bool]string{false: "absolute-gitfile", true: "relative-gitfile"}[relative], func(t *testing.T) {
			root := t.TempDir()
			target := filepath.Join(root, "worktree")
			admin := filepath.Join(root, "admin")
			for _, dir := range []string{target, admin} {
				if err := os.Mkdir(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			pointer := admin
			if relative {
				var err error
				pointer, err = filepath.Rel(target, admin)
				if err != nil {
					t.Fatal(err)
				}
			}
			// Git on Windows writes slash-separated paths; the resolver must
			// reach the same lock as native filepath spelling, with CRLF too.
			if err := os.WriteFile(filepath.Join(target, ".git"), []byte("gitdir: "+filepath.ToSlash(pointer)+"\r\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(admin, "commondir"), []byte("..\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, lockPath := range []string{filepath.Join(root, "ws-worktree-acquire.lock"), filepath.Join(admin, "ws-worktree-release.lock")} {
				lock := flock.New(lockPath)
				if err := lock.Lock(); err != nil {
					t.Fatal(err)
				}
				defer lock.Unlock()
				ctx, cancel := context.WithTimeout(context.Background(), wstestutil.Deadline(t, time.Second).Sub(time.Now()))
				defer cancel()
				_, _, unlock, err := reserveWorktreeRelease(ctx, releaseDiscoveryForbiddenRunner{t}, "  "+target+string(os.PathSeparator)+".  ", "", nil)
				if unlock != nil {
					unlock()
				}
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "worktree.release: contention") {
					t.Fatalf("expected target contention before any Git discovery, got %v", err)
				}
				lock.Unlock()
			}
		})
	}
}

type releaseDiscoveryForbiddenRunner struct{ t *testing.T }

func (r releaseDiscoveryForbiddenRunner) RunGit(_ context.Context, _ string, args ...string) ([]byte, error) {
	r.t.Errorf("Git discovery before release guard: %v", args)
	return nil, errors.New("Git must not run before release admission")
}
