package wslive

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type appendIdleTestClock struct{ nanos atomic.Int64 }

func newAppendIdleTestQueue() (*appendIdleQueue, *appendIdleTestClock) {
	clock := &appendIdleTestClock{}
	clock.nanos.Store(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano())
	return &appendIdleQueue{now: clock.now}, clock
}

func (c *appendIdleTestClock) now() time.Time          { return time.Unix(0, c.nanos.Load()) }
func (c *appendIdleTestClock) advance(d time.Duration) { c.nanos.Add(int64(d)) }

type appendIdleTestWriter struct {
	mu    sync.Mutex
	idle  appendIdleHandle
	calls int
	close func() error
}

func newAppendIdleTestWriter(t *testing.T, q *appendIdleQueue) *appendIdleTestWriter {
	t.Helper()
	w := &appendIdleTestWriter{idle: appendIdleHandle{queue: q}}
	w.reopen()
	t.Cleanup(func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.idle.closed()
	})
	return w
}

func (w *appendIdleTestWriter) reopen() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.idle.closed()
	w.idle.opened(&w.mu, func() error {
		w.calls++
		if w.close != nil {
			if err := w.close(); err != nil {
				return err
			}
		}
		w.idle.closed()
		return nil
	})
}

func appendIdleTestQueueLen(q *appendIdleQueue) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.open.Len()
}

func TestAppendIdleTTLAndWriteUse(t *testing.T) {
	q, clock := newAppendIdleTestQueue()
	w := newAppendIdleTestWriter(t, q)
	clock.advance(2*time.Minute - time.Nanosecond)
	if err := q.expire(clock.now()); err != nil {
		t.Fatal(err)
	}
	if w.calls != 0 || w.idle.entry == nil {
		t.Fatal("handle expired before two minutes")
	}
	clock.advance(time.Nanosecond)
	if err := q.expire(clock.now()); err != nil {
		t.Fatal(err)
	}
	if w.calls != 1 || appendIdleTestQueueLen(q) != 0 {
		t.Fatal("handle did not expire at two minutes")
	}
	w.reopen()
	clock.advance(time.Minute)
	w.mu.Lock()
	w.idle.noteUse()
	w.mu.Unlock()
	clock.advance(time.Minute)
	if err := q.expire(clock.now()); err != nil {
		t.Fatal(err)
	}
	if w.calls != 1 || w.idle.entry == nil {
		t.Fatal("write attempt did not refresh last use")
	}
	clock.advance(time.Minute)
	if err := q.expire(clock.now()); err != nil {
		t.Fatal(err)
	}
	if w.calls != 2 || appendIdleTestQueueLen(q) != 0 {
		t.Fatal("refreshed handle did not expire")
	}
}

func TestAppendIdleInspectedBudgetAndCursor(t *testing.T) {
	q, clock := newAppendIdleTestQueue()
	writers := make([]*appendIdleTestWriter, 65)
	for i := range writers {
		writers[i] = newAppendIdleTestWriter(t, q)
	}
	clock.advance(2 * time.Minute)
	writers[1].idle.noteUse()
	skipped := errors.New("capture unavailable")
	writers[2].close = func() error { return skipped }

	// The sweep must complete while the first writer's mutex stays held.
	writers[0].mu.Lock()
	var unlock sync.Once
	done := make(chan struct{})
	var sweepErr error
	t.Cleanup(func() {
		unlock.Do(writers[0].mu.Unlock)
		wstestutil.WaitSignal(t, "busy-writer sweep joined", done)
	})
	go func() { sweepErr = q.expire(clock.now()); close(done) }()
	wstestutil.WaitSignal(t, "sweep skips busy writer", done)
	if !errors.Is(sweepErr, skipped) {
		t.Fatalf("sweep error = %v, want capture error", sweepErr)
	}
	for i, w := range writers {
		want := 0
		if i >= 2 && i < 32 {
			want = 1
		}
		if w.calls != want {
			t.Fatalf("first sweep writer %d: callbacks = %d, want %d", i, w.calls, want)
		}
	}
	if got := appendIdleTestQueueLen(q); got != 36 {
		t.Fatalf("registered after first batch = %d, want 36", got)
	}
	if err := q.expire(clock.now()); err != nil {
		t.Fatal(err)
	}
	for i := 32; i < 65; i++ {
		want := 1
		if i == 64 {
			want = 0
		}
		if writers[i].calls != want {
			t.Fatalf("second sweep writer %d: callbacks = %d, want %d", i, writers[i].calls, want)
		}
	}
	if writers[2].calls != 1 {
		t.Fatal("cursor retried a skipped entry before reaching the next batch")
	}
	unlock.Do(writers[0].mu.Unlock)
	writers[2].close = nil
	clock.advance(2 * time.Minute)
	if err := q.expire(clock.now()); err != nil {
		t.Fatal(err)
	}
	if appendIdleTestQueueLen(q) != 0 || writers[0].calls != 1 || writers[1].calls != 1 || writers[2].calls != 2 || writers[64].calls != 1 {
		t.Fatal("cursor failed to revisit busy, recent, or previously skipped entries")
	}
}

func TestAppendIdleSelectedRegistrationAndLastUseRecheck(t *testing.T) {
	for _, reopen := range []bool{true, false} {
		name := "last-use"
		if reopen {
			name = "registration"
		}
		t.Run(name, func(t *testing.T) {
			q, clock := newAppendIdleTestQueue()
			blocker := newAppendIdleTestWriter(t, q)
			target := newAppendIdleTestWriter(t, q)
			independent := newAppendIdleTestWriter(t, q)
			entered, release := make(chan struct{}), make(chan struct{})
			blocker.close = func() error { close(entered); <-release; return nil }
			sweepDone, progressDone := make(chan struct{}), make(chan struct{})
			var sweepErr error
			var unblock sync.Once
			progressStarted := false
			t.Cleanup(func() {
				unblock.Do(func() { close(release) })
				wstestutil.WaitSignal(t, "selected sweep joined", sweepDone)
				if progressStarted {
					wstestutil.WaitSignal(t, "independent writer joined", progressDone)
				}
			})
			now := clock.now().Add(2 * time.Minute)
			go func() { sweepErr = q.expire(now); close(sweepDone) }()
			wstestutil.WaitSignal(t, "first callback holds writer after batch selection", entered)
			progressStarted = true
			go func() {
				if reopen {
					// Keep the new open equally old: only registration identity
					// can stop the selected stale callback from closing it.
					target.reopen()
				} else {
					clock.advance(2 * time.Minute)
					target.mu.Lock()
					target.idle.noteUse()
					target.mu.Unlock()
				}
				independent.mu.Lock()
				independent.idle.noteUse()
				independent.mu.Unlock()
				independent.reopen()
				close(progressDone)
			}()
			wstestutil.WaitSignal(t, "write and close/reopen progress while callback holds writer", progressDone)
			unblock.Do(func() { close(release) })
			wstestutil.WaitSignal(t, "selected sweep completes", sweepDone)
			if sweepErr != nil {
				t.Fatal(sweepErr)
			}
			if target.calls != 0 || target.idle.entry == nil || independent.calls != 0 || independent.idle.entry == nil {
				t.Fatal("stale selection closed a reopened or recently used handle")
			}
			if err := q.expire(clock.now().Add(2 * time.Minute)); err != nil {
				t.Fatal(err)
			}
			if target.calls != 1 || independent.calls != 1 || appendIdleTestQueueLen(q) != 0 {
				t.Fatal("fresh registrations were lost after stale selection")
			}
		})
	}
}

func TestAppendIdleErrorsDoNotStopBatch(t *testing.T) {
	q, clock := newAppendIdleTestQueue()
	a := newAppendIdleTestWriter(t, q)
	b := newAppendIdleTestWriter(t, q)
	c := newAppendIdleTestWriter(t, q)
	first, second := errors.New("first close failure"), errors.New("second close failure")
	a.close = func() error { a.idle.closed(); return first }
	b.close = func() error { b.idle.closed(); return second }
	clock.advance(2 * time.Minute)
	err := q.expire(clock.now())
	if !errors.Is(err, first) || !errors.Is(err, second) {
		t.Fatalf("sweep lost close errors: %v", err)
	}
	if a.calls != 1 || b.calls != 1 || c.calls != 1 || appendIdleTestQueueLen(q) != 0 {
		t.Fatal("close failure stopped batch progress or retained released handles")
	}
}
