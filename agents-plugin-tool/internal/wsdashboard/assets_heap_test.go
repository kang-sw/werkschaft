package wsdashboard

import (
	"errors"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// BenchmarkDashboardAssetsHeap is an opt-in, one-shot heap probe for the
// embedded dashboard build and five same-root live-source generations:
//
//	go test -run '^$' -bench '^BenchmarkDashboardAssetsHeap$' -benchtime=1x -count=1 ./internal/wsdashboard
//
// It reports HeapAlloc (absolute, plus signed deltas) after a double GC at
// four points: start, after the embedded build, after the fifth live build,
// and after Revert with the watcher drained. There are deliberately no heap
// thresholds: the numbers are before/after evidence for whoever runs it.
// Loaded asset pointers never escape their load helper, so no local in this
// frame pins a build across a measurement point once a cache drops it.
func BenchmarkDashboardAssetsHeap(b *testing.B) {
	start := assetsHeapAllocAfterDoubleGC()

	embeddedID, err := assetsHeapLoadID(wsdevassets.Embedded())
	if err != nil {
		b.Fatalf("embedded load: %v", err)
	}
	if embeddedID == "" {
		b.Fatal("embedded load: empty asset ID")
	}
	embeddedHeap := assetsHeapAllocAfterDoubleGC()

	root, err := wsdevassets.Open("../..")
	if err != nil {
		b.Fatalf("open live source root: %v", err)
	}
	owner := wsdevassets.OwnWatcher()
	// Deferred so a failed check still unmounts the read-only source root;
	// after the explicit revert/drain below both calls are no-ops.
	defer func() {
		wsdevassets.Revert()
		owner.Close()
	}()

	var reads atomic.Int64
	restore := wsdevassets.ObserveReads(func(string) { reads.Add(1) })
	defer restore()

	var liveID string
	var snap *wsdevassets.Snapshot
	for gen := 1; gen <= 5; gen++ {
		snap = wsdevassets.Swap(root)
		id, err := assetsHeapLoadID(snap)
		if err != nil {
			b.Fatalf("live generation %d: %v", gen, err)
		}
		if err := snap.BuildError(); err != nil {
			b.Fatalf("live generation %d diagnostic: %v", gen, err)
		}
		if id == "" {
			b.Fatalf("live generation %d: empty asset ID", gen)
		}
		if gen == 1 {
			liveID = id
		} else if id != liveID {
			b.Fatalf("live generation %d asset ID %q, want unchanged-source ID %q", gen, id, liveID)
		}
	}
	readsAfterLive := reads.Load()
	if readsAfterLive == 0 {
		b.Fatal("live generations performed no Root.ReadFile calls")
	}

	// Warm same-snapshot reload: a cache hit must not read the source again.
	warmID, err := assetsHeapLoadID(snap)
	if err != nil {
		b.Fatalf("warm reload: %v", err)
	}
	if warmID != liveID {
		b.Fatalf("warm reload asset ID %q, want %q", warmID, liveID)
	}
	if got := reads.Load(); got != readsAfterLive {
		b.Fatalf("warm reload performed %d extra Root.ReadFile calls, want 0", got-readsAfterLive)
	}
	liveHeap := assetsHeapAllocAfterDoubleGC()

	wsdevassets.Revert()
	owner.Close()
	if wsdevassets.Current().Active() {
		b.Fatal("source still active after Revert and watcher drain")
	}
	postRevertHeap := assetsHeapAllocAfterDoubleGC()

	b.Logf("dashboard assets heap bytes: start=%d embedded=%d (%+d) live5=%d (%+d vs start, %+d vs embedded) "+
		"post_revert=%d (%+d vs start, %+d vs embedded, %+d vs live5) reads_live=%d warm_extra_reads=0 "+
		"asset_id=%q live_asset_id=%q",
		start, embeddedHeap, embeddedHeap-start,
		liveHeap, liveHeap-start, liveHeap-embeddedHeap,
		postRevertHeap, postRevertHeap-start, postRevertHeap-embeddedHeap, postRevertHeap-liveHeap,
		readsAfterLive, embeddedID, liveID)
}

// assetsHeapLoadID loads snap's assets and returns only the asset ID, so the
// built assets are not reachable from the caller's frame after it returns.
func assetsHeapLoadID(snap *wsdevassets.Snapshot) (string, error) {
	a, err := loadDashboardAssetsFor(snap)
	if err != nil {
		return "", err
	}
	if a == nil {
		return "", errors.New("nil dashboard assets")
	}
	return a.data.ID, nil
}

func assetsHeapAllocAfterDoubleGC() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}
