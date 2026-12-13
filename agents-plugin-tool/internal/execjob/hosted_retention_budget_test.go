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
	assertRetentionHeap(t, h)
}

// assertRetentionHeap checks that the owner heap holds exactly the indexed
// owners at their recorded slots, in heap order, with nothing left parked.
func assertRetentionHeap(t *testing.T, h *Hosted) {
	t.Helper()
	idx := &h.retention
	if len(idx.parked) != 0 {
		t.Fatalf("%d owners left parked", len(idx.parked))
	}
	if len(idx.heap) != len(idx.owners) {
		t.Fatalf("heap holds %d owners, index %d", len(idx.heap), len(idx.owners))
	}
	for i, owner := range idx.heap {
		if owner.at != i || idx.owners[owner.key] != owner || owner.count == 0 {
			t.Fatalf("heap slot %d holds owner %q at %d count %d", i, owner.key, owner.at, owner.count)
		}
		if i > 0 && idx.heap.Less(i, (i-1)/2) {
			t.Fatalf("heap order broken at slot %d (%q)", i, owner.key)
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

// retentionCapAdmission fills the real history cap with owners equal shares,
// interleaved so every owner spans the whole history, then admits one more
// finished row. It returns the selection visits that admission spent.
func retentionCapAdmission(t *testing.T, owners int) uint64 {
	t.Helper()
	if HostedMaxHistoryJobs%owners != 0 {
		t.Fatalf("%d owners do not divide the cap", owners)
	}
	fx := newHostedFixture(t, time.Second)
	h := fx.h
	if h.opts.MaxHistoryJobs != HostedMaxHistoryJobs {
		t.Fatalf("fixture cap %d, want %d", h.opts.MaxHistoryJobs, HostedMaxHistoryJobs)
	}
	now := h.opts.Now().UnixMilli()
	base := now - HostedMaxHistoryJobs
	h.mu.Lock()
	for i := 0; i < HostedMaxHistoryJobs; i++ {
		retentionBudgetJob(h, fmt.Sprintf("row-%05d", i), fmt.Sprintf("owner-%05d", i%owners), base+int64(i))
	}
	assertRetentionIndex(t, h)
	before := h.retention.visits
	h.mu.Unlock()
	j := &hostedJob{row: HostedJobRow{ID: "new", Owner: "new", State: HostedExited, EndedAt: now}, out: h.rings.NewJob("new"), done: make(chan struct{})}
	close(j.done)
	if err := h.admit(j); err != nil {
		t.Fatal(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	// Equal shares tie on count; the oldest retained row breaks the tie.
	if len(h.jobs) != HostedMaxHistoryJobs || h.jobs["row-00000"] != nil || h.jobs["row-00001"] == nil || h.jobs["new"] == nil {
		t.Fatalf("%d owners: cap admission kept %d rows or evicted the wrong row", owners, len(h.jobs))
	}
	assertRetentionIndex(t, h)
	return h.retention.visits - before
}

// TestHostedRetentionVictimCostIndependentOfOwners: at the 10,000-row cap,
// one admission's victim selection examines the same bounded number of owners
// and rows however many owners share the history, both when owners exceed the
// floor and when every owner is at or below it (the hard-limit fallback).
func TestHostedRetentionVictimCostIndependentOfOwners(t *testing.T) {
	floor := uint64(HostedMinOwnerRetained)
	for _, tc := range []struct {
		name   string
		owners []int
		want   uint64
	}{
		// Heap top, then floor+1 eligible rows of that owner.
		{"above floor", []int{20, 400}, 1 + floor + 1},
		// Floor pass ends at the heap top; the fallback reads one owner and row.
		{"at floor", []int{1000, 10000}, 1 + 1 + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, owners := range tc.owners {
				if per := HostedMaxHistoryJobs / owners; (per > HostedMinOwnerRetained) != (tc.name == "above floor") {
					t.Fatalf("%d owners hold %d rows each", owners, per)
				}
				if got := retentionCapAdmission(t, owners); got != tc.want {
					t.Fatalf("%d owners: selection visited %d, want %d", owners, got, tc.want)
				}
			}
		})
	}
}

// TestHostedRetentionGuardedOwnerParksAndRestores: an owner whose guards keep
// it at the floor is passed over for a smaller owner above the floor, small
// owners stay protected, the hard limit then takes the largest share's oldest
// eligible rows, and every passed-over owner returns to the heap.
func TestHostedRetentionGuardedOwnerParksAndRestores(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	h := fx.h
	floor := h.opts.MinOwnerRetained
	now := h.opts.Now().UnixMilli()
	h.mu.Lock()
	seq := 0
	add := func(owner string, n int) []*hostedJob {
		var rows []*hostedJob
		for range n {
			seq++
			rows = append(rows, retentionBudgetJob(h, fmt.Sprintf("%s-%03d", owner, seq), owner, now-100000+int64(seq)))
		}
		return rows
	}
	big := add("big", floor+3)
	for _, j := range big[:4] {
		j.holderPinned = true
	}
	mid := add("mid", floor+1)
	small := add("small", 2)
	total := len(h.jobs)
	h.opts.MaxHistoryJobs = total - 1
	dropped, ids, claim := h.pruneHistoryLocked()
	if !slices.Equal(ids, []string{mid[0].row.ID}) {
		t.Fatalf("floor pass victims %v, want %s", ids, mid[0].row.ID)
	}
	assertRetentionIndex(t, h)
	h.opts.MaxHistoryJobs = total - 4
	more, moreIDs, moreClaim := h.pruneHistoryLocked()
	if !slices.Equal(moreIDs, []string{big[4].row.ID, big[5].row.ID, big[6].row.ID}) {
		t.Fatalf("hard-limit victims %v", moreIDs)
	}
	for _, j := range slices.Concat(big[:4], small) {
		if h.jobs[j.row.ID] != j {
			t.Fatalf("%s was evicted", j.row.ID)
		}
	}
	assertRetentionIndex(t, h)
	h.mu.Unlock()
	h.forget(dropped, ids, claim)
	h.forget(more, moreIDs, moreClaim)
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
