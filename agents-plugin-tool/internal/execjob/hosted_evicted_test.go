package execjob

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestHostedEvictedHistory(t *testing.T) {
	fx := newHostedFixture(t, 5*time.Second)
	fx.h.opts.MaxHistoryJobs = HostedMaxJobs - 1
	fx.quickJobs()
	fx.h.mu.Lock()
	for i := 0; i < HostedMaxJobs; i++ {
		id := fmt.Sprintf("old-%d", i)
		j := &hostedJob{row: HostedJobRow{ID: id, Owner: "lead", State: HostedExited, EndedAt: int64(i + 1)}, out: fx.h.rings.NewJob(), done: make(chan struct{})}
		close(j.done)
		fx.h.jobs[id] = j
	}
	fx.h.mu.Unlock()
	fx.launchFinished()
	for _, tc := range []struct {
		owner, id string
		evicted   bool
	}{
		{"lead", "old-0", true}, {"lead", " old-0 ", true},
		{"other", "old-0", false}, {"", "old-0", false},
		{"lead", "unknown", false},
	} {
		_, _, err := fx.h.Tail(tc.owner, tc.id, 0)
		if !errors.Is(err, ErrExecNotFound) || errors.Is(err, ErrExecEvicted) != tc.evicted {
			t.Errorf("%q/%q: %v (want evicted=%v)", tc.owner, tc.id, err, tc.evicted)
		}
	}
	// Admission of a reused ID must clear the old owner's eviction record.
	j := &hostedJob{row: HostedJobRow{ID: "old-0", Owner: "other", State: HostedExited}, out: fx.h.rings.NewJob(), done: make(chan struct{})}
	close(j.done)
	if err := fx.h.admit(j); err != nil {
		t.Fatal(err)
	}
	fx.h.mu.Lock()
	_, stale := fx.h.evicted["old-0"]
	fx.h.mu.Unlock()
	if stale {
		t.Fatal("admission retained stale eviction record")
	}
}

func TestHostedEvictedBound(t *testing.T) {
	h := &Hosted{}
	for i := 0; i < hostedEvictedCap+10; i++ {
		h.recordEvictedLocked(fmt.Sprint(i), "lead")
	}
	if len(h.evicted) != hostedEvictedCap || len(h.evictedIDs) != hostedEvictedCap {
		t.Fatalf("unbounded eviction records: %d/%d", len(h.evicted), len(h.evictedIDs))
	}
	for i := 0; i < hostedEvictedCap+10; i++ {
		if _, ok := h.evicted[fmt.Sprint(i)]; ok != (i >= 10) {
			t.Fatalf("incorrect retention for %d", i)
		}
	}
	// Reusing an ID and pruning it again must outlive its original slot.
	h.recordEvictedLocked("10", "other")
	for i := 0; i < hostedEvictedCap-1; i++ {
		h.recordEvictedLocked(fmt.Sprintf("new-%d", i), "lead")
	}
	if h.evicted["10"] != "other" {
		t.Fatal("old FIFO slot erased reused ID")
	}
}
