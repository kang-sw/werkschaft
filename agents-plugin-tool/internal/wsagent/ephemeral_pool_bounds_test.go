package wsagent

import (
	"context"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestEphemeralPoolIdleCap(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		p := NewEphemeralPool(EphemeralPoolOptions{ScratchRoot: t.TempDir(), SweepInterval: -1})
		defer p.Close()
		if p.maxIdleWarmSlots != 8 {
			t.Fatalf("default idle cap = %d, want 8", p.maxIdleWarmSlots)
		}
	})
	for _, trigger := range []string{"release", "acquire", "sweep"} {
		t.Run(trigger, func(t *testing.T) {
			fake := &fakeEphemeralBackend{}
			p := NewEphemeralPool(EphemeralPoolOptions{
				Backends:    map[string]Backend{BackendClaude: fake},
				ScratchRoot: t.TempDir(), SweepInterval: -1, MaxIdleWarmSlots: 2,
				Now: func() time.Time { return time.Unix(1, 0) },
			})
			defer p.Close()
			spec := func(model string) AcquireSpec {
				return AcquireSpec{Harness: BackendClaude, Model: model, Mode: BoundedRotation}
			}
			warm := func(model string) {
				t.Helper()
				if _, err := p.Execute(context.Background(), EphemeralRequest{Acquire: spec(model)}); err != nil {
					t.Fatal(err)
				}
			}
			hold := func(model string) func() {
				t.Helper()
				slot, err := p.acquireSlotRef(spec(model))
				if err != nil {
					t.Fatal(err)
				}
				return func() { p.releaseSlotRef(slot); p.wg.Done() }
			}

			warm("busy")
			defer hold("busy")()
			hold("busy")() // Dropping one of two references must leave the slot busy.
			warm("a")
			warm("b")
			warm("a") // Equal timestamps, but b is now the least recently used.
			if p.SlotCount() != 3 || fake.startCount() != 3 {
				t.Fatal("busy slot counted against the two warm slots")
			}
			if trigger != "release" {
				// Seed excess idle slots without going through another release.
				p.mu.Lock()
				p.maxIdleWarmSlots = 1
				p.mu.Unlock()
			}
			want := 3
			switch trigger {
			case "release":
				warm("c")
			case "acquire":
				defer hold("c")()
			case "sweep":
				want = 2
				if n := p.SweepIdle(); n != 1 {
					t.Fatalf("swept %d slots before TTL, want 1", n)
				}
			}
			p.mu.Lock()
			defer p.mu.Unlock()
			if len(p.slots) != want || p.slots[slotKeyFor(spec("busy"))] == nil ||
				p.slots[slotKeyFor(spec("a"))] == nil || p.slots[slotKeyFor(spec("b"))] != nil ||
				(want == 3 && p.slots[slotKeyFor(spec("c"))] == nil) {
				t.Fatalf("unexpected retained slots: %v", p.slots)
			}
		})
	}
}

func TestEphemeralPoolIdleCapDuringReset(t *testing.T) {
	reset, closing := newGate(t, func() {}), newGate(t, func() {})
	fake := &fakeEphemeralBackend{newProc: func(spec StartSpec, id int) *fakeEphemeralProcess {
		proc := newFakeEphemeralProcess(id, true)
		switch spec.Model {
		case "busy":
			proc.onReset = func(*fakeEphemeralProcess) error { reset.wait(); return nil }
		case "victim":
			proc.onClose = func(*fakeEphemeralProcess) { closing.wait() }
		}
		return proc
	}}
	p := NewEphemeralPool(EphemeralPoolOptions{
		Backends:    map[string]Backend{BackendClaude: fake},
		ScratchRoot: t.TempDir(), SweepInterval: -1, MaxIdleWarmSlots: 1,
	})
	defer p.Close()
	defer closing.release()
	defer reset.release()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	warm := func(model string) AcquireSpec {
		t.Helper()
		spec := AcquireSpec{Harness: BackendClaude, Model: model, Mode: BoundedRotation}
		done := make(chan error, 1)
		go func() { _, err := p.Execute(ctx, EphemeralRequest{Acquire: spec}); done <- err }()
		if err := waitValue(t, "warm "+model, done); err != nil {
			t.Fatal(err)
		}
		return spec
	}
	busy := warm("busy")
	done := make(chan error, 1)
	go func() { done <- p.Reset(ctx, busy) }()
	reset.awaitEntered(t)
	warm("victim")
	warm("next")
	closing.awaitEntered(t)
	warm("next") // A stuck Close must not stall other callers or evict the Reset owner.
	if p.SlotCount() != 2 || fake.startCount() != 3 || fake.procs[0].isClosed() {
		t.Fatal("expected one resetting and one reusable slot")
	}
	reset.release()
	if err := waitValue(t, "reset release", done); err != nil {
		t.Fatal(err)
	}
	warm("busy")
	if p.SlotCount() != 1 || fake.startCount() != 3 {
		t.Fatal("reset release failed to retain just the most recently used slot")
	}
}
