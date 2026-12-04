package wsledger

import (
	"context"
	"errors"
	"github.com/kang-sw/devenv/internal/wsgit"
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
