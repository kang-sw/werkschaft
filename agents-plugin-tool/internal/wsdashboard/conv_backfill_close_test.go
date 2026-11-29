package wsdashboard

import (
	"sync"
	"testing"
)

// TestConvBackfillRejectedAfterClose pins that once closeConvIndex has begun,
// no backfill entry point can register with convBackfillWG (Add concurrent
// with/after Wait is a WaitGroup misuse and a -race report).
func TestConvBackfillRejectedAfterClose(t *testing.T) {
	d := &Daemon{dir: t.TempDir(), stop: make(chan struct{})}
	d.openConvIndex(nil)
	if d.convIdx == nil {
		t.Fatal("conversation index did not open")
	}
	d.closeConvIndex()

	d.reconcileNonHostedOnRead("abc123")
	d.triggerAsyncBackfill([]convSessionSnapshot{{id: "abc123"}})
	d.scheduleConvBackfill()

	d.convBackfillMu.Lock()
	closed, inflight := d.convBackfillClosed, len(d.convBackfillInFlight)
	d.convBackfillMu.Unlock()
	if !closed {
		t.Fatal("convBackfillClosed not set by closeConvIndex")
	}
	if inflight != 0 {
		t.Fatalf("backfill registered after close: %d in flight", inflight)
	}
	d.convBackfillWG.Wait() // must be zero; would hang if a goroutine leaked
}

// TestConvBackfillConcurrentClose races reconcile callers against close under
// -race; Add must never overlap Wait.
func TestConvBackfillConcurrentClose(t *testing.T) {
	for i := 0; i < 20; i++ {
		d := &Daemon{dir: t.TempDir(), stop: make(chan struct{})}
		d.openConvIndex(nil)
		if d.convIdx == nil {
			t.Fatal("conversation index did not open")
		}
		var wg sync.WaitGroup
		for j := 0; j < 4; j++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for k := 0; k < 50; k++ {
					d.reconcileNonHostedOnRead("abc123")
					d.triggerAsyncBackfill([]convSessionSnapshot{{id: "abc123"}})
				}
			}()
		}
		close(d.stop)
		d.closeConvIndex()
		wg.Wait()
	}
}
