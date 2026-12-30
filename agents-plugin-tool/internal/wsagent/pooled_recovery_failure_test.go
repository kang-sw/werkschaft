package wsagent

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Arm the transport failure after the real backend handshake succeeds, so the
// failure belongs to restored-continuation Send rather than process startup.
type pooledRecoveryFailSendBackend struct {
	Backend
	holders *fakeHolders
	starts  int
}

func (b *pooledRecoveryFailSendBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	p, err := b.Backend.Start(ctx, spec)
	if err == nil {
		b.starts++
		b.holders.failInputs("", 1)
	}
	return p, err
}

func TestPooledRecoveryTerminalReplacementFailure(t *testing.T) {
	for _, failure := range []string{"start", "continuation_send", "released_checkout"} {
		t.Run(failure, func(t *testing.T) {
			pool := newHandoffSummaryPool()
			h, got, id, old := pooledRecoveryWorker(t, pool)
			before := h.record(id)
			c := h.runner.conv(id)
			pending := failPooledRecoveryACP(t, h, id, old, pool)
			if _, err := h.runner.Send(id, "separate queued input remains untouched"); err != nil {
				t.Fatal(err)
			}
			held, err := wsinbox.Held(c.inbox)
			if err != nil || len(held) != 1 {
				t.Fatalf("held queue=%+v err=%v", held, err)
			}
			var sender *pooledRecoveryFailSendBackend
			c.do(func() {
				switch failure {
				case "start":
					h.holders.mu.Lock()
					h.holders.spawnErr = errors.New("fixture replacement launch failed")
					h.holders.mu.Unlock()
				case "continuation_send":
					reg := h.runner.opts.Backends[BackendAgy]
					sender = &pooledRecoveryFailSendBackend{Backend: reg.Backend, holders: h.holders}
					reg.Backend = sender
					h.runner.opts.Backends[BackendAgy] = reg
				case "released_checkout":
					c.mu.Lock()
					c.releasedCheckout = c.rec.Root
					c.mu.Unlock()
				}
			})
			close(pool.release)
			wstestutil.WaitSignal(t, "terminal recovery failure", pending.done)
			if err := awaitRotation(pending); err == nil {
				t.Fatal("replacement failure reported successful recovery")
			}
			c.do(func() {})
			assertPooledRecoveryWorkerResult(t, h, got, id, before, TurnFailed)
			c.do(func() {
				rec := c.record()
				if c.proc != nil || c.turn || rec.TurnOpen || c.summaryPending != nil || sessionRecoveryOf(rec) != nil || !c.sessionRecoveryFailed {
					t.Errorf("terminal recovery did not withdraw and settle: proc=%v turn=%v pending=%v rec=%+v", c.proc, c.turn, c.summaryPending, rec)
				}
				if failure == "released_checkout" && !c.wakeRefused && rec.ClosedAt == "" {
					t.Error("released checkout lost its admission-refusal latch")
				}
			})
			if sender != nil && sender.starts != 1 {
				t.Fatalf("continuation failure did not follow successful real backend Start: starts=%d", sender.starts)
			}
			after, err := wsinbox.Held(c.inbox)
			if err != nil || !reflect.DeepEqual(after, held) {
				t.Fatalf("failure consumed another queued input: before=%+v after=%+v err=%v", held, after, err)
			}
			launches := h.holders.opCount("launch")
			// The completion callback and its automatic kick have both joined.
			// A later explicit kick may admit a distinct queued task; it does
			// not belong to this failed recovery.
			c.do(func() {})
			if h.holders.opCount("launch") != launches || len(got.list()) != 1 {
				t.Errorf("completion retried recovery: ops=%v reports=%+v", h.holders.opList(), got.list())
			}
			want := "fixture replacement launch failed"
			if failure == "continuation_send" {
				want = "broken pipe"
			}
			if failure != "released_checkout" && !strings.Contains(h.state(id).Error, want) {
				t.Errorf("failure diagnostic=%+v want %q", h.state(id), want)
			}
			t.Logf("terminal failure=%s launches=%d parent_reports=%d held=%d", failure, launches, len(got.list()), len(after))
		})
	}
}

func TestPooledRecoveryNativeDaemonShutdownRetainsInput(t *testing.T) {
	pool := newHandoffSummaryPool()
	r, b, _, c := pooledRecoveryNative(t, pool)
	before := c.record()
	b.latest().events <- Event{Fatal: errors.New("No conversation found for session lost-native")}
	awaitSummaryRequest(t, pool)
	r.Close()
	wstestutil.WaitSignal(t, "native shutdown cancels summary", pool.canceled)
	saved, err := readRecord(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	if recovery := sessionRecoveryOf(saved); recovery == nil || !saved.PendingCompaction.Resume || recovery.TurnStartedAt != before.TurnStartedAt || len(recovery.Inputs) != 1 || !strings.Contains(recovery.Inputs[0], "accepted original recovery input") {
		t.Fatalf("native shutdown receipt=%+v pending=%+v before_started=%d", sessionRecoveryOf(saved), saved.PendingCompaction, before.TurnStartedAt)
	}
	starts, _, _ := b.snapshot()
	if len(starts) != 1 {
		t.Fatalf("native shutdown started replacement: %s", fmt.Sprint(starts))
	}
}
