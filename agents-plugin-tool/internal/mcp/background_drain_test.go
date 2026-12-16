package mcp

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func drainMCPBackground(t testing.TB) {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 10*time.Second))
	defer cancel()
	if sweeps, renders := DrainBackground(ctx); sweeps != 0 || renders != 0 {
		t.Errorf("background drain expired: sweeps=%d renders=%d", sweeps, renders)
	}
}

// Done is evaluated by wait only after it has captured the admitted generation.
type drainObservedContext struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (c *drainObservedContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestInflightDrainOrdering(t *testing.T) {
	t.Parallel()

	var f inflight
	if n := f.wait(context.Background()); n != 0 {
		t.Fatalf("idle = %d", n)
	}
	f.add()
	var finishOnce sync.Once
	finish := func() { finishOnce.Do(f.done) }
	t.Cleanup(finish)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n := f.wait(ctx); n != 1 {
		t.Fatalf("cancelled = %d", n)
	}
	observed := &drainObservedContext{Context: context.Background(), entered: make(chan struct{})}
	completed := make(chan struct{})
	var returned atomic.Bool
	go func() {
		if n := f.wait(observed); n != 0 {
			t.Errorf("joined = %d", n)
		}
		returned.Store(true)
		close(completed)
	}()
	wstestutil.WaitSignal(t, "wait captured admitted work", observed.entered)
	if returned.Load() {
		t.Fatal("wait returned before done")
	}
	finish()
	wstestutil.WaitSignal(t, "wait joined work", completed)
}

func TestHostedRenderReleaseDrainOrdering(t *testing.T) {
	setupWorkflowManualNoteEnv(t)
	root := t.TempDir()
	t.Cleanup(func() { drainMCPBackground(t) })
	key, err := NewAgentKeyStore().MintLead(root)
	if err != nil {
		t.Fatal(err)
	}
	s, release, err := hostedRenderServer(os.Environ(), root, HostedRender{Harness: "claude"}, key)
	if err != nil {
		t.Fatal(err)
	}
	s.tracker.checks.Add(1)
	var unblock sync.Once
	finish := func() { unblock.Do(s.tracker.checks.Done) }
	t.Cleanup(func() { finish(); drainMCPBackground(t) })
	release()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, renders := DrainBackground(ctx); renders < 1 {
		t.Fatalf("pending renders = %d", renders)
	}
	finish()
	drainMCPBackground(t)
	s.dashboard.mu.Lock()
	closed := s.dashboard.nudgesClosed
	s.dashboard.mu.Unlock()
	if !closed {
		t.Fatal("drain returned before server Close")
	}
}
