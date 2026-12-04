package wsledger

import (
	"context"
	"errors"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"slices"
	"strings"
	"testing"
	"time"
)

type fetchRecorder struct {
	inner                          wsgit.Runner
	refs                           int
	networkDeadline, localDeadline time.Time
	cancel                         context.CancelFunc
}

func (r *fetchRecorder) RunGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if args[0] == "for-each-ref" {
		r.refs++
		if r.refs == 2 {
			r.localDeadline, _ = ctx.Deadline()
		}
	}
	for _, a := range args {
		if a == "fetch" {
			r.networkDeadline, _ = ctx.Deadline()
			if r.cancel != nil {
				r.cancel()
			}
		}
	}
	return r.inner.RunGit(ctx, dir, args...)
}
func TestFetchRefSnapshotAndBudgets(t *testing.T) {
	w := newWorld(t)
	url := w.newRemote("r")
	l := w.register(w.remoteOpts("ada", "c1"), url)
	r := &fetchRecorder{inner: l.git.runner}
	l.git.runner = r
	if _, err := l.FetchWithTimeout(context.Background(), time.Minute, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	if r.refs != 2 {
		t.Fatalf("for-each-ref = %d, want 2", r.refs)
	}
	if !r.localDeadline.After(r.networkDeadline.Add(time.Minute)) {
		t.Fatalf("network %v, local %v: local budget was starved", r.networkDeadline, r.localDeadline)
	}
	t.Logf("for-each-ref per Fetch: %d", r.refs)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.cancel = cancel
	if _, err := l.FetchWithTimeout(ctx, time.Minute, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation: %v", err)
	}
}
func TestFetchStageErrorUnwrap(t *testing.T) {
	err := stageError("fetch/absorb", time.Now(), time.Minute, context.DeadlineExceeded)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	for _, want := range []string{"fetch/absorb", "elapsed", "budget 1m0s"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
	}
}

func TestFetchInvocationCount(t *testing.T) {
	w := newWorld(t)
	url := w.newRemote("r")
	l := w.register(w.remoteOpts("ada", "c1"), url)
	r := &fetchRecorder{inner: l.git.runner}
	l.git.runner = r
	if _, err := l.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.refs != 2 {
		t.Fatalf("for-each-ref = %d, want 2", r.refs)
	}
	t.Logf("for-each-ref per Fetch: %d", r.refs)
}

// cleanupDeadlineRunner models a Git process reporting deadline expiry at
// filter cleanup. No scheduler delay is needed to check the supplied budget
// or the caller's error/unlock path.
type cleanupDeadlineRunner struct {
	inner           wsgit.Runner
	cleanupDeadline time.Time
	expired         bool
}

func (r *cleanupDeadlineRunner) RunGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "config" && slices.Contains(args, "--unset") && slices.Contains(args, "remote.origin.partialclonefilter") && !r.expired {
		r.cleanupDeadline, _ = ctx.Deadline()
		r.expired = true
		return nil, context.DeadlineExceeded
	}
	return r.inner.RunGit(ctx, dir, args...)
}
func TestSyncCleanupBudgetAndNetworkLockRelease(t *testing.T) {
	w := newWorld(t)
	url := w.newRemote("r")
	l := w.register(w.remoteOpts("ada", "c1"), url)
	r := &cleanupDeadlineRunner{inner: l.git.runner}
	l.git.runner = r
	started := time.Now()
	const localBudget = time.Minute
	_, err := l.SyncWithTimeout(context.Background(), 3*time.Minute, localBudget)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cleanup expiry: %v", err)
	}
	if r.cleanupDeadline.IsZero() || r.cleanupDeadline.Before(started) || r.cleanupDeadline.After(time.Now().Add(localBudget)) {
		t.Fatalf("cleanup deadline %v is outside local budget", r.cleanupDeadline)
	}
	if !strings.Contains(err.Error(), "sync/local-command") || !strings.Contains(err.Error(), "budget 1m0s") {
		t.Fatalf("missing cleanup stage/budget: %v", err)
	}
	// A subsequent operation must acquire both the in-process and file network
	// locks after the failed cleanup. The helper deadline only guards a leak.
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	defer cancel()
	if _, err := l.FetchWithTimeout(ctx, time.Minute, time.Minute); err != nil {
		t.Fatalf("network lock after cleanup expiry: %v", err)
	}
}
