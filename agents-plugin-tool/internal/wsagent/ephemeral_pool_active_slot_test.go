package wsagent

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestEphemeralPoolActiveAccountSlot(t *testing.T) {
	for _, harness := range []string{BackendClaude, BackendCodex, BackendAgy} {
		t.Run(harness, func(t *testing.T) {
			var active atomic.Value
			active.Store("a")
			backend := &fakeEphemeralBackend{}
			pool := NewEphemeralPool(EphemeralPoolOptions{Backends: map[string]Backend{harness: backend}, ScratchRoot: t.TempDir(), SweepInterval: -1,
				ActiveAccountSlotID: func(string) string { return active.Load().(string) },
				ResolveAccountSlot:  func(_, slot string) (string, error) { return "/slots/" + slot, nil }})
			defer pool.Close()
			call := func(slot string) {
				t.Helper()
				_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: harness, AccountSlotID: slot, Mode: BoundedRotation}, Prompt: "test"})
				if err != nil {
					t.Fatal(err)
				}
			}
			call("")
			call(" ")
			call("a")
			if backend.startCount() != 1 {
				t.Fatal("implicit and explicit active slot did not share key")
			}
			if err := pool.Reset(context.Background(), AcquireSpec{Harness: harness, Mode: BoundedRotation}); err != nil {
				t.Fatal(err)
			}
			backend.mu.Lock()
			first := backend.procs[0]
			backend.mu.Unlock()
			first.mu.Lock()
			resets := first.resets
			first.mu.Unlock()
			if resets != 1 {
				t.Fatalf("slot-less reset count = %d", resets)
			}
			call("override")
			backend.mu.Lock()
			specs := append([]StartSpec(nil), backend.specs...)
			backend.mu.Unlock()
			for i, slot := range []string{"a", "override"} {
				spec := specs[i]
				if spec.AccountSlotID != slot || spec.AccountConfigDir != "/slots/"+slot {
					t.Fatalf("wrong slot: %+v", spec)
				}
				var env []string
				switch harness {
				case BackendClaude:
					env = claudeApplyAccountConfigDir(claudeWorkerEnv(spec.Env), spec.AccountConfigDir)
				case BackendCodex:
					env = codexEnv(spec)
				case BackendAgy:
					if agySlotHome(spec) != "" {
						t.Fatal("ephemeral AGY lost isolated state")
					}
					continue
				}
				name := "CLAUDE_CONFIG_DIR="
				if harness == BackendCodex {
					name = "CODEX_HOME="
				}
				if !strings.Contains(strings.Join(env, "\n"), name+"/slots/"+slot) {
					t.Fatalf("slot environment missing: %v", env)
				}
			}
			active.Store("b")
			if pool.InvalidateHarness(harness) != 2 {
				t.Fatal("idle workers not evicted")
			}
			call("")
			entered := make(chan struct{})
			finish := make(chan struct{})
			done := make(chan struct{})
			backend.mu.Lock()
			proc := backend.procs[len(backend.procs)-1]
			backend.mu.Unlock()
			proc.mu.Lock()
			proc.onSend = func(p *fakeEphemeralProcess, _ string) { close(entered); <-finish; p.events <- Event{TurnEnd: true} }
			proc.mu.Unlock()
			go func() {
				defer close(done)
				_, _ = pool.Execute(context.Background(), EphemeralRequest{Acquire: AcquireSpec{Harness: harness, Mode: BoundedRotation}, Prompt: "busy"})
			}()
			wstestutil.WaitSignal(t, "busy turn entered", entered)
			active.Store("c")
			pool.InvalidateHarness(harness)
			close(finish)
			wstestutil.WaitSignal(t, "busy turn finished", done)
			proc.mu.Lock()
			closed := proc.closed
			proc.mu.Unlock()
			if !closed {
				t.Fatal("invalidated busy worker retained")
			}
			call("")
			backend.mu.Lock()
			last := backend.specs[len(backend.specs)-1]
			backend.mu.Unlock()
			if last.AccountSlotID != "c" {
				t.Fatal(last.AccountSlotID)
			}
		})
	}
}
