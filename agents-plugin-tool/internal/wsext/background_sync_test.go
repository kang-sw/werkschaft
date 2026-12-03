package wsext

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSupervisorBackgroundSyncStart(t *testing.T) {
	for _, behavior := range []string{"", "sync_unsupported"} {
		t.Run("adapter-"+behavior, func(t *testing.T) {
			sup, _, _, dir, _, _ := makeExecHelperSupervisor(t, behavior, TimingConfig{CrashBackoffInitial: time.Millisecond})
			ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
			defer cancel()
			if _, err := sup.Register(execSpec("sync-test", dir, RunModeBackground), true); err != nil {
				t.Fatal(err)
			}
			r, _ := sup.runner("sync-test")
			waitCount := func(want int) {
				t.Helper()
				wstestutil.Wait(t, "sync/start response completed", func() (bool, string) {
					r.mu.Lock()
					ready := r.transport != nil && r.syncStartTransport == r.transport && !r.syncStartPending
					r.mu.Unlock()
					return ready, "waiting for background sync"
				})
				var result struct {
					Count int `json:"count"`
				}
				if err := sup.Call(ctx, "sync-test", "test/sync_count", nil, &result); err != nil {
					t.Fatal(err)
				}
				if result.Count != want {
					t.Fatalf("sync count = %d, want %d", result.Count, want)
				}
				snap, _ := sup.Snapshot("sync-test")
				if !snap.Running || snap.ManualRestartRequired || snap.Status == StateError {
					t.Fatalf("unhealthy: %+v", snap)
				}
			}
			waitCount(1)
			// All concurrent triggers reach the claim boundary before checking the count.
			done := make(chan struct{}, 20)
			for i := 0; i < cap(done); i++ {
				go func() { r.startBackgroundSync(ctx); done <- struct{}{} }()
			}
			for i := 0; i < cap(done); i++ {
				select {
				case <-done:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			waitCount(1)
			if _, err := sup.SetEnabled(ctx, "sync-test", false); err != nil {
				t.Fatal(err)
			}
			if _, err := sup.SetEnabled(ctx, "sync-test", true); err != nil {
				t.Fatal(err)
			}
			waitCount(1)
			if _, err := sup.SetRunMode(ctx, "sync-test", RunModeOnDemand); err != nil {
				t.Fatal(err)
			}
			if _, err := sup.SetRunMode(ctx, "sync-test", RunModeBackground); err != nil {
				t.Fatal(err)
			}
			waitCount(2)
			r.mu.Lock()
			old := r.transport
			proc := r.proc
			r.mu.Unlock()
			if err := proc.Kill(); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "new process generation", func() (bool, string) {
				r.mu.Lock()
				defer r.mu.Unlock()
				return r.transport != nil && r.transport != old, fmt.Sprintf("generation %d", r.gen)
			})
			waitCount(1)
		})
	}
}
