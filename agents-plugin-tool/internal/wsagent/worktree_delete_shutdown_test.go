package wsagent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Keep the checkout present without a release marker. Restart must see the
// persisted closure, with no missing checkout to trigger a fresh close.
func newDeleteLead(t *testing.T, beforeNotify *gate) (*leadHarness, *conv, chan time.Time) {
	t.Helper()
	h := newLeadHarness(t)
	initGitRepo(t, h.root)
	deadline := make(chan time.Time, 1)
	h.opts.Timer = func(time.Duration) (<-chan time.Time, func()) {
		return deadline, func() {}
	}
	if beforeNotify != nil {
		h.opts.parkRace = func(point string, _ *conv) {
			if point == "deleteClose" {
				beforeNotify.wait()
			}
		}
	}
	h.start()
	id := h.lead(BackendClaude, LeadOptions{}).ID
	c := h.runner.resident(id)
	if c == nil {
		t.Fatal("missing idle lead")
	}
	return h, c, deadline
}

// Each caller has a completion barrier even if an earlier assertion fails.
func startDeleteRaceCall(t *testing.T, what string, call func(), gates ...*gate) func() {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		call()
	}()
	join := func() { wstestutil.WaitSignal(t, what, done) }
	t.Cleanup(func() {
		for _, g := range gates {
			g.release()
		}
		join()
	})
	return join
}

func startLeadDeletion(t *testing.T, h *leadHarness, gates ...*gate) func(error) {
	t.Helper()
	var busy bool
	var err error
	join := startDeleteRaceCall(t, "delete caller returned", func() {
		busy, err = h.runner.DeleteIdleWorktree(h.root, func() error { return nil })
	}, gates...)
	return func(want error) {
		t.Helper()
		join()
		if busy || !errors.Is(err, want) {
			t.Fatalf("delete busy=%v err=%v, want idle and err=%v", busy, err, want)
		}
	}
}

// Occupy the unbuffered request receiver until the admission timeout has
// returned to the caller and the loop has a queued notification.
func queueLeadDeletion(t *testing.T, h *leadHarness, c *conv, deadline chan time.Time) *gate {
	t.Helper()
	loop := newGate(t, func() {})
	startDeleteRaceCall(t, "lead callback returned", func() { c.do(loop.wait) }, loop)
	loop.awaitEntered(t)
	deadline <- time.Time{}
	finish := startLeadDeletion(t, h, loop)
	finish(context.DeadlineExceeded)
	if n := len(c.worktreeCloseC); n != 1 {
		t.Fatalf("queued close notifications=%d, want 1", n)
	}
	return loop
}

func verifyDeletedLeadRestart(t *testing.T, h *leadHarness, c *conv) {
	t.Helper()
	if !c.closedMirror.Load() || h.runner.OwnsLive(c.id) {
		t.Fatal("shutdown left the deleted lead open")
	}
	h.restart()
	rec := h.record(c.id)
	if rec.ClosedAt == "" || rec.DeadBindingClosure == nil || !sameWorktreePath(rec.DeadBindingClosure.Checkout, canonicalWorktreePath(h.root)) {
		t.Fatalf("after restart ClosedAt=%q closure=%+v", rec.ClosedAt, rec.DeadBindingClosure)
	}
	if st := h.state(c.id); st.Status != StatusClosed || h.runner.OwnsLive(c.id) {
		t.Fatalf("restarted deleted lead status=%v live=%v", st.Status, h.runner.OwnsLive(c.id))
	}
}

func TestDeleteIdleWorktreeShutdownQueuedLead(t *testing.T) {
	h, c, deadline := newDeleteLead(t, nil)
	loop := queueLeadDeletion(t, h, c, deadline)
	join := startDeleteRaceCall(t, "runner closed", h.runner.Close, loop)
	wstestutil.WaitSignal(t, "shutdown before lead resumes", h.runner.quit)
	loop.release()
	join()
	verifyDeletedLeadRestart(t, h, c)
}

func TestDeleteIdleWorktreeShutdownBeforeNotification(t *testing.T) {
	notify := newGate(t, func() {})
	h, c, _ := newDeleteLead(t, notify)
	finish := startLeadDeletion(t, h, notify)
	notify.awaitEntered(t)
	if c.released() == "" || c.closedMirror.Load() || len(c.worktreeCloseC) != 0 {
		t.Fatal("expected committed removal before close notification")
	}
	joinClose := startDeleteRaceCall(t, "runner closed", h.runner.Close, notify)
	wstestutil.WaitSignal(t, "lead exited before notification", c.done)
	notify.release()
	finish(nil)
	joinClose()
	verifyDeletedLeadRestart(t, h, c)
}

func TestDeleteIdleWorktreeShutdownAfterWriteExhaustion(t *testing.T) {
	h, c, deadline := newDeleteLead(t, nil)
	var writes atomic.Int32
	if !c.do(func() {
		c.onPersistRecord = func(rec Record) error {
			if rec.DeadBindingClosure != nil {
				writes.Add(1)
				return errors.New("injected closure write failure")
			}
			return nil
		}
	}) {
		t.Fatal("lead exited before installing write failure")
	}
	// Synchronous deletion returns only after the whole batch has failed.
	finish := startLeadDeletion(t, h)
	defer close(deadline)
	finish(nil)
	if writes.Load() != worktreeClosePersistAttempts || !h.runner.OwnsLive(c.id) {
		t.Fatalf("before shutdown writes=%d live=%v", writes.Load(), h.runner.OwnsLive(c.id))
	}
	h.runner.Close()
	if got := writes.Load(); got != worktreeClosePersistAttempts {
		t.Fatalf("shutdown retried exhausted closure: writes=%d, want %d", got, worktreeClosePersistAttempts)
	}
}
