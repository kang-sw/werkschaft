package execjob

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func retentionBudgetJob(h *Hosted, id, owner string, ended int64) *hostedJob {
	j := &hostedJob{row: HostedJobRow{ID: id, Owner: owner, State: HostedExited, EndedAt: ended}, out: h.rings.NewJob(id), done: make(chan struct{})}
	close(j.done)
	h.jobs[id] = j
	h.retentionRefreshLocked(j)
	return j
}

func assertRetentionIndex(t *testing.T, h *Hosted) {
	t.Helper()
	var bytes int64
	finished := 0
	shares := map[string]int{}
	for _, j := range h.jobs {
		bytes += residentJobMetadataBytes(j)
		if j.row.Terminal() {
			finished++
			shares[j.row.Owner]++
		}
	}
	if h.retention.bytes != bytes || h.retention.finished != finished {
		t.Fatalf("index bytes/count=%d/%d, want %d/%d", h.retention.bytes, h.retention.finished, bytes, finished)
	}
	count := 0
	for n := h.retention.jobs.head; n != nil; n = n.next {
		count++
	}
	if count != finished {
		t.Fatalf("global list length %d, want %d", count, finished)
	}
	for id, share := range h.retention.owners {
		count = 0
		for n := share.jobs.head; n != nil; n = n.next {
			count++
		}
		if count != shares[id] || share.count != count {
			t.Fatalf("owner %s count=%d/%d, want %d", id, share.count, count, shares[id])
		}
	}
}

func TestHostedRetentionTTLClockAndGuards(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	h := fx.h
	now := time.Unix(2000000, 0)
	h.opts.Now = func() time.Time { return now }
	h.opts.HistoryTTL = time.Hour
	cutoff := now.Add(-time.Hour).UnixMilli()
	h.mu.Lock()
	old := retentionBudgetJob(h, "old", "quiet", cutoff-1)
	boundary := retentionBudgetJob(h, "boundary", "quiet", cutoff)
	guards := []func(*hostedJob){
		func(j *hostedJob) { j.holderPinned = true },
		func(j *hostedJob) { h.retiring[j.row.ID] = 1 },
		func(j *hostedJob) { j.row.Notice = NoticePending },
		func(j *hostedJob) { j.delivering = true },
		func(j *hostedJob) { j.userStopped = true; j.stopOwed = true },
		func(j *hostedJob) {
			// A nonempty directory cannot be unlinked by the script retry loop.
			j.scriptPath = t.TempDir()
			if err := os.WriteFile(filepath.Join(j.scriptPath, "child"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		},
	}
	for i, guard := range guards {
		j := retentionBudgetJob(h, fmt.Sprint(i), "quiet", cutoff-2)
		guard(j)
		h.retentionRefreshLocked(j)
	}
	dropped, ids, claim := h.pruneHistoryLocked()
	if len(ids) != 1 || ids[0] != old.row.ID || h.jobs[boundary.row.ID] == nil {
		t.Fatalf("TTL victims %v", ids)
	}
	assertRetentionIndex(t, h)
	// Advancing only the injected clock expires the boundary row.
	now = now.Add(time.Millisecond)
	more, moreIDs, moreClaim := h.pruneHistoryLocked()
	if !slices.Equal(moreIDs, []string{"boundary"}) {
		t.Fatalf("clock advance victims %v", moreIDs)
	}
	assertRetentionIndex(t, h)
	h.mu.Unlock()
	h.forget(dropped, ids, claim)
	h.forget(more, moreIDs, moreClaim)
}

func TestHostedRetentionBudgetFastPathAndFairCap(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	h := fx.h
	now := h.opts.Now().UnixMilli()
	h.mu.Lock()
	retentionBudgetJob(h, "quiet", "quiet", now)
	for i := 0; i < HostedMaxHistoryJobs-1; i++ {
		retentionBudgetJob(h, fmt.Sprintf("busy-%05d", i), "busy", now)
	}
	assertRetentionIndex(t, h)
	before := h.retention.visits
	// The within-budget path must work even while output storage is locked.
	h.rings.mu.Lock()
	dropped, ids, claim := h.pruneHistoryLocked()
	h.rings.mu.Unlock()
	if len(ids) != 0 || h.retention.visits != before {
		t.Fatal("within-budget retention examined candidates")
	}
	h.mu.Unlock()
	h.forget(dropped, ids, claim)
	// Admission crosses the actual 10,000-row ceiling, preserving the quiet owner.
	j := &hostedJob{row: HostedJobRow{ID: "new", Owner: "new", State: HostedExited, EndedAt: now}, out: h.rings.NewJob("new"), done: make(chan struct{})}
	close(j.done)
	if err := h.admit(j); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.jobs) != 10000 || h.jobs["quiet"] == nil || h.jobs["busy-00000"] != nil {
		t.Fatal("row cap did not preserve fairness/age")
	}
	j.row.Command = "metadata grew"
	h.retentionRefreshLocked(j)
	assertRetentionIndex(t, h)
}

func TestHostedRetentionRestoredOrder(t *testing.T) {
	store := newMemHostedStore()
	for _, row := range []HostedJobRow{
		{ID: "z", Owner: "one", State: HostedExited, EndedAt: 3, StartedAt: 1},
		{ID: "b", Owner: "two", State: HostedExited, EndedAt: 2, StartedAt: 1},
		{ID: "a", Owner: "one", State: HostedExited, EndedAt: 2, StartedAt: 1},
		{ID: "c", Owner: "one", State: HostedExited, EndedAt: 2, StartedAt: 0},
	} {
		if err := store.Put(row); err != nil {
			t.Fatal(err)
		}
	}
	h, err := NewHosted(HostedOptions{Store: store, Holders: newFakeExecHolders(), Sessions: newFakeExecSessions(), Now: func() time.Time { return time.UnixMilli(10) }})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	var ids []string
	for n := h.retention.jobs.head; n != nil; n = n.next {
		ids = append(ids, n.job.row.ID)
	}
	if !slices.Equal(ids, []string{"c", "a", "b", "z"}) {
		t.Fatalf("restore order %v", ids)
	}
	var ownerIDs []string
	for n := h.retention.owners["one"].jobs.head; n != nil; n = n.next {
		ownerIDs = append(ownerIDs, n.job.row.ID)
	}
	if !slices.Equal(ownerIDs, []string{"c", "a", "z"}) {
		t.Fatalf("owner restore order %v", ownerIDs)
	}
	assertRetentionIndex(t, h)
	if h.opts.HistoryTTL != hostedHistoryTTL || h.coldPolicyLocked(false).TTL != h.opts.HistoryTTL {
		t.Fatal("metadata/cold TTL defaults differ")
	}
}
