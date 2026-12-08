package wsdashboard

import (
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func setupSnapshotFixture(t *testing.T, dir, id string, updatedAt time.Time) string {
	t.Helper()
	sessionDir := SessionDir(dir, id)
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, dir, id, &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     updatedAt.UnixMilli(),
		HeartbeatMs:   30_000,
	})
	path := wslive.SnapshotPath(sessionDir)
	ageFile(t, path, time.Hour)
	return path
}

func TestSnapshotCacheClosedDefaults(t *testing.T) {
	if snapshotClosedIdleTTL != 15*time.Minute {
		t.Fatalf("snapshotClosedIdleTTL = %v, want 15m", snapshotClosedIdleTTL)
	}
	if snapshotClosedMaxEntries != 128 {
		t.Fatalf("snapshotClosedMaxEntries = %d, want 128", snapshotClosedMaxEntries)
	}
}

func TestSnapshotCacheClosedIdleTTLEvictionMemoryOnly(t *testing.T) {
	dir := t.TempDir()
	clock := time.Now()
	staleAt := clock.Add(-time.Hour)
	setupSnapshotFixture(t, dir, "closed1", staleAt)
	setupSnapshotFixture(t, dir, "closed2", staleAt)

	var loads, stats atomic.Int64
	cache := SnapshotCache{
		closedIdleTTL: 5 * time.Minute,
		load: func(path string) (parsedSnapshot, error) {
			loads.Add(1)
			return loadSnapshot(path)
		},
	}
	cache.files.now = func() time.Time { return clock }
	cache.files.stat = func(path string) (os.FileInfo, error) {
		stats.Add(1)
		return os.Stat(path)
	}

	if cache.Snapshot(dir, "closed1") == nil || cache.Snapshot(dir, "closed2") == nil {
		t.Fatal("failed to warm closed snapshots")
	}
	if loads.Load() != 2 || stats.Load() != 2 {
		t.Fatalf("warmup loads=%d stats=%d, want 2 and 2", loads.Load(), stats.Load())
	}

	// Just before TTL, Sweep retains both with zero disk I/O.
	clock = clock.Add(5*time.Minute - time.Second)
	if evicted := cache.Sweep(); evicted != 0 {
		t.Fatalf("pre-TTL Sweep evicted %d, want 0", evicted)
	}
	if loads.Load() != 2 || stats.Load() != 2 {
		t.Fatalf("Sweep touched disk: loads=%d stats=%d", loads.Load(), stats.Load())
	}

	// Refresh closed1 via Snapshot (stat-validated hit), leaving closed2 idle.
	if cache.Snapshot(dir, "closed1") == nil {
		t.Fatal("closed1 missing on refresh")
	}
	if loads.Load() != 2 || stats.Load() != 3 {
		t.Fatalf("stat-validated hit: loads=%d stats=%d, want 2 and 3", loads.Load(), stats.Load())
	}

	// Advance 2s: closed2 crosses 5m idle TTL, closed1 is only 2s idle.
	clock = clock.Add(2 * time.Second)
	if evicted := cache.Sweep(); evicted != 1 {
		t.Fatalf("Sweep evicted %d, want 1", evicted)
	}
	if loads.Load() != 2 || stats.Load() != 3 {
		t.Fatalf("Sweep touched disk: loads=%d stats=%d", loads.Load(), stats.Load())
	}
	if cache.lastKnown(dir, "closed2") != nil {
		t.Fatal("closed2 survived idle TTL")
	}
	if cache.lastKnown(dir, "closed1") == nil {
		t.Fatal("refreshed closed1 was evicted prematurely")
	}

	// lastKnown must not renew closed1's idle TTL.
	clock = clock.Add(5 * time.Minute)
	if cache.lastKnown(dir, "closed1") == nil {
		t.Fatal("closed1 missing before Sweep")
	}
	if evicted := cache.Sweep(); evicted != 1 {
		t.Fatalf("post-lastKnown Sweep evicted %d, want 1", evicted)
	}
	if cache.lastKnown(dir, "closed1") != nil || len(cache.files.cachedPaths()) != 0 {
		t.Fatalf("closed1 survived idle TTL after lastKnown: paths=%v", cache.files.cachedPaths())
	}
	if loads.Load() != 2 || stats.Load() != 3 {
		t.Fatalf("memory-only cleanup touched disk: loads=%d stats=%d", loads.Load(), stats.Load())
	}

	// Reloading an evicted snapshot reads from disk cleanly.
	if snap := cache.Snapshot(dir, "closed2"); snap == nil || snap.Adapter != "pi" {
		t.Fatal("reload after eviction failed")
	}
	if loads.Load() != 3 || stats.Load() != 4 {
		t.Fatalf("reload loads=%d stats=%d, want 3 and 4", loads.Load(), stats.Load())
	}
}

func TestSnapshotCacheClosedLRUCapAndOrder(t *testing.T) {
	dir := t.TempDir()
	clock := time.Now()
	staleAt := clock.Add(-time.Hour)
	for i := 1; i <= 5; i++ {
		setupSnapshotFixture(t, dir, fmt.Sprintf("c%d", i), staleAt)
	}

	var loads, stats atomic.Int64
	cache := SnapshotCache{
		closedMaxEntries: 3,
		closedIdleTTL:    time.Hour,
		load: func(path string) (parsedSnapshot, error) {
			loads.Add(1)
			return loadSnapshot(path)
		},
	}
	cache.files.now = func() time.Time { return clock }
	cache.files.stat = func(path string) (os.FileInfo, error) {
		stats.Add(1)
		return os.Stat(path)
	}

	for _, id := range []string{"c1", "c2", "c3"} {
		if cache.Snapshot(dir, id) == nil {
			t.Fatalf("load %s failed", id)
		}
	}
	// Promote c1 within the 5s window at the same fake timestamp; order becomes c2, c3, c1.
	if cache.Snapshot(dir, "c1") == nil {
		t.Fatal("hit c1 failed")
	}
	if cache.Snapshot(dir, "c4") == nil {
		t.Fatal("load c4 failed")
	}
	if cache.lastKnown(dir, "c2") != nil {
		t.Fatal("LRU entry c2 was not evicted")
	}
	for _, id := range []string{"c1", "c3", "c4"} {
		if cache.lastKnown(dir, id) == nil {
			t.Fatalf("expected %s to remain cached", id)
		}
	}

	// lastKnown on c3 must not promote it ahead of c1/c4.
	if cache.lastKnown(dir, "c3") == nil {
		t.Fatal("c3 missing before c5")
	}
	if cache.Snapshot(dir, "c5") == nil {
		t.Fatal("load c5 failed")
	}
	if cache.lastKnown(dir, "c3") != nil {
		t.Fatal("lastKnown promoted c3 in LRU order")
	}
	got := []string{}
	for _, id := range []string{"c1", "c2", "c3", "c4", "c5"} {
		if cache.lastKnown(dir, id) != nil {
			got = append(got, id)
		}
	}
	if !slices.Equal(got, []string{"c1", "c4", "c5"}) {
		t.Fatalf("cached closed set = %v, want [c1 c4 c5]", got)
	}
	if cache.Evictions() != 2 {
		t.Fatalf("Evictions() = %d, want 2", cache.Evictions())
	}

	beforeLoads, beforeStats := loads.Load(), stats.Load()
	if evicted := cache.Sweep(); evicted != 0 {
		t.Fatalf("steady Sweep evicted %d, want 0", evicted)
	}
	if loads.Load() != beforeLoads || stats.Load() != beforeStats {
		t.Fatal("Sweep performed extra I/O")
	}
}

func TestSnapshotCacheProtectsActiveAndViewedEntries(t *testing.T) {
	dir := t.TempDir()
	clock := time.Now()
	staleAt := clock.Add(-time.Hour)

	setupSnapshotFixture(t, dir, "activebeat", clock)
	activeLivePath := setupSnapshotFixture(t, dir, "activelive", staleAt)
	protectedActivePath := setupSnapshotFixture(t, dir, "protactive", staleAt)
	protectedViewedPath := setupSnapshotFixture(t, dir, "protviewed", staleAt)
	for i := 1; i <= 4; i++ {
		setupSnapshotFixture(t, dir, fmt.Sprintf("closed%d", i), staleAt)
	}

	var loads, stats atomic.Int64
	viewedPath := setupSnapshotFixture(t, dir, "viewedhook", staleAt)
	viewedSet := map[string]bool{viewedPath: true}
	var viewedMu sync.Mutex
	cache := SnapshotCache{
		closedMaxEntries: 2,
		closedIdleTTL:    5 * time.Minute,
		viewedPaths: func() map[string]bool {
			viewedMu.Lock()
			defer viewedMu.Unlock()
			out := make(map[string]bool, len(viewedSet))
			for p, on := range viewedSet {
				out[p] = on
			}
			return out
		},
		load: func(path string) (parsedSnapshot, error) {
			loads.Add(1)
			return loadSnapshot(path)
		},
	}
	cache.files.now = func() time.Time { return clock }
	cache.files.stat = func(path string) (os.FileInfo, error) {
		stats.Add(1)
		return os.Stat(path)
	}

	// Establish protections before loading stale entries under the tiny cap.
	cache.SetProtected(map[string]bool{activeLivePath: true, protectedActivePath: true, protectedViewedPath: true})
	for _, id := range []string{"activebeat", "activelive", "protactive", "protviewed", "viewedhook"} {
		if cache.Snapshot(dir, id) == nil {
			t.Fatalf("load %s failed", id)
		}
	}
	cache.SetLive(dir, "activelive", wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     clock.UnixMilli(),
		HeartbeatMs:   30_000,
	})
	cache.SetProtected(map[string]bool{
		protectedActivePath: true,
		protectedViewedPath: true,
	})

	// Loading 4 closed sessions must not evict any active/viewed entry and
	// must bound only the unprotected closed sessions to 2.
	for i := 1; i <= 4; i++ {
		if cache.Snapshot(dir, fmt.Sprintf("closed%d", i)) == nil {
			t.Fatalf("load closed%d failed", i)
		}
	}
	for _, id := range []string{"activebeat", "activelive", "protactive", "protviewed", "viewedhook"} {
		if cache.lastKnown(dir, id) == nil {
			t.Fatalf("protected entry %s was evicted by closed LRU cap", id)
		}
	}
	// Active steady-state reads within validation interval incur zero extra I/O.
	steadyLoads, steadyStats := loads.Load(), stats.Load()
	for range 10 {
		if snap := cache.Snapshot(dir, "activebeat"); snap == nil {
			t.Fatal("activebeat missing")
		}
	}
	if loads.Load() != steadyLoads || stats.Load() != steadyStats {
		t.Fatalf("active steady-state triggered extra I/O: loads %d->%d stats %d->%d", steadyLoads, loads.Load(), steadyStats, stats.Load())
	}

	// Advance past closedIdleTTL (activebeat's disk snapshot also becomes stale
	// if unrefreshed; keep activebeat fresh as a heartbeating active session).
	clock = clock.Add(6 * time.Minute)
	writeSnapshot(t, dir, "activebeat", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "pi",
		UpdatedAt:     clock.UnixMilli(),
		HeartbeatMs:   30_000,
	})
	ageFile(t, wslive.SnapshotPath(SessionDir(dir, "activebeat")), time.Hour)
	if snap := cache.Snapshot(dir, "activebeat"); snap == nil {
		t.Fatal("activebeat refresh failed")
	}

	cache.Sweep()
	for _, id := range []string{"activebeat", "activelive", "protactive", "protviewed", "viewedhook"} {
		if cache.lastKnown(dir, id) == nil {
			t.Fatalf("protected entry %s was evicted by Sweep", id)
		}
	}
	// The file entry under activeLivePath stays protected while in c.live.
	if !slices.Contains(cache.files.cachedPaths(), activeLivePath) {
		t.Fatal("activelive file entry was evicted while live copy was held")
	}
	for i := 1; i <= 4; i++ {
		if cache.lastKnown(dir, fmt.Sprintf("closed%d", i)) != nil {
			t.Fatalf("closed%d survived Sweep past idle TTL", i)
		}
	}

	// Unprotecting viewed/active entries lets subsequent Sweep evict them.
	cache.SetProtected(nil)
	viewedMu.Lock()
	viewedSet[viewedPath] = false
	viewedMu.Unlock()
	if evicted := cache.Sweep(); evicted != 3 {
		t.Fatalf("Sweep after clearing protections evicted %d, want 3", evicted)
	}
	if cache.lastKnown(dir, "protactive") != nil || cache.lastKnown(dir, "protviewed") != nil || cache.lastKnown(dir, "viewedhook") != nil {
		t.Fatal("unprotected stale entries were not evicted")
	}
}

func TestSnapshotCacheMissingChecksPrunedAndBoundedOnSweep(t *testing.T) {
	dir := t.TempDir()
	clock := time.Now()
	var stats atomic.Int64
	cache := SnapshotCache{
		closedMaxEntries: 2,
		closedIdleTTL:    2 * time.Minute,
	}
	cache.files.now = func() time.Time { return clock }
	cache.files.stat = func(path string) (os.FileInfo, error) {
		stats.Add(1)
		return os.Stat(path)
	}

	for i := 0; i < 4; i++ {
		if snap := cache.Snapshot(dir, fmt.Sprintf("missing%d", i)); snap != nil {
			t.Fatalf("unexpected snapshot for missing%d", i)
		}
	}
	cache.files.mu.Lock()
	checksBefore := len(cache.files.checks)
	slotsBefore := len(cache.files.slots)
	cache.files.mu.Unlock()
	if checksBefore != 2 || slotsBefore != 2 {
		t.Fatalf("bounded missing checks=%d slots=%d, want 2 and 2", checksBefore, slotsBefore)
	}

	clock = clock.Add(2 * time.Minute)
	statsBefore := stats.Load()
	cache.Sweep()
	if stats.Load() != statsBefore {
		t.Fatal("Sweep stat'ed missing entries")
	}
	cache.files.mu.Lock()
	checksAfter := len(cache.files.checks)
	slotsAfter := len(cache.files.slots)
	cache.files.mu.Unlock()
	if checksAfter != 0 || slotsAfter != 0 {
		t.Fatalf("after Sweep checks=%d slots=%d, want 0 and 0", checksAfter, slotsAfter)
	}
}

func TestSnapshotCacheConcurrentSweepAndAccess(t *testing.T) {
	dir := t.TempDir()
	base := time.Now()
	staleAt := base.Add(-time.Hour)
	ids := make([]string, 12)
	paths := make([]string, 12)
	for i := range ids {
		ids[i] = fmt.Sprintf("conc%d", i)
		paths[i] = setupSnapshotFixture(t, dir, ids[i], staleAt)
	}

	var tick atomic.Int64
	cache := SnapshotCache{
		closedMaxEntries: 3,
		closedIdleTTL:    2 * time.Minute,
	}
	cache.files.now = func() time.Time {
		return base.Add(time.Duration(tick.Load()) * time.Second)
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for step := 0; step < 30; step++ {
				id := ids[(worker+step)%len(ids)]
				switch step % 5 {
				case 0:
					_ = cache.Snapshot(dir, id)
				case 1:
					_ = cache.lastKnown(dir, id)
				case 2:
					cache.SetProtected(map[string]bool{paths[0]: true})
				case 3:
					cache.SetLive(dir, ids[1], wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: base.UnixMilli()})
					cache.ClearLive(dir, ids[1])
				case 4:
					tick.Add(30)
					cache.Sweep()
				}
			}
		}(g)
	}
	wg.Wait()

	cache.SetProtected(nil)
	cache.Sweep()
	if got := len(cache.files.cachedPaths()); got > 3 {
		t.Fatalf("cached closed entries after final Sweep = %d, want <= 3", got)
	}
}
