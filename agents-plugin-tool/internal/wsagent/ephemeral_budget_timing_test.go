//go:build timing

package wsagent

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Real elapsed-time evidence: readiness spends 75% of the inference budget,
// then inference spends another 75%. A shared budget cannot complete the turn.
// Default tests retain startup bounds, queue cancellation, reset and warm reuse.
func TestEphemeralPoolReadyBudgetDoesNotConsumeInference(t *testing.T) {
	for _, phase := range []string{"startup", "queue", "reset"} {
		t.Run(phase, func(t *testing.T) {
			const budget = time.Second
			const delay = 3 * budget / 4
			held, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			backend := &fakeEphemeralBackend{newProc: func(_ StartSpec, idx int) *fakeEphemeralProcess {
				if phase == "startup" {
					time.Sleep(delay)
				}
				p := newFakeEphemeralProcess(idx, true)
				normal := p.onSend
				p.onSend = func(fp *fakeEphemeralProcess, text string) {
					if text == "holder" {
						close(held)
						<-release
					} else if text == "inference" {
						time.Sleep(delay)
					}
					normal(fp, text)
				}
				p.onResetCtx = func(context.Context) error {
					if phase == "reset" {
						time.Sleep(delay)
					}
					return nil
				}
				return p
			}}
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{BackendClaude: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1, StartupTimeout: 5 * time.Second})
			defer pool.Close()
			defer releaseOnce.Do(func() { close(release) })
			spec := AcquireSpec{Harness: BackendClaude}
			holderDone := make(chan struct{})
			if phase == "reset" {
				if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "prime"}); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "queue" {
				go func() {
					defer close(holderDone)
					_, _ = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "holder"})
				}()
				wstestutil.WaitSignal(t, "holder sent", held)
			}
			done := make(chan struct{})
			var reply string
			var err error
			started := time.Now()
			go func() {
				defer close(done)
				reply, err = pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "inference", Timeout: budget})
			}()
			if phase == "queue" {
				wstestutil.Wait(t, "inference queued behind holder", func() (bool, string) {
					pool.mu.Lock()
					slot := pool.slots[slotKeyFor(spec)]
					pool.mu.Unlock()
					slot.gate.mu.Lock()
					defer slot.gate.mu.Unlock()
					return len(slot.gate.waiters) == 1, "waiting for gate enrollment"
				})
				time.Sleep(delay)
				releaseOnce.Do(func() { close(release) })
				wstestutil.WaitSignal(t, "holder completed", holderDone)
			}
			wstestutil.WaitSignal(t, "inference completed with full budget", done)
			if err != nil || reply != "p1:inference" {
				t.Fatalf("reply=%q err=%v after %v", reply, err, time.Since(started))
			}
			t.Logf("%s + inference completed in %v with inference budget %v", phase, time.Since(started), budget)
		})
	}
}
