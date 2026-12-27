//go:build timing

package wsrationalecache

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestMeasureCachedQuery reports cold build, warm cached, and uncached
// rationale.query latency plus the cache DB size for the repository at
// WS_RATIONALE_MEASURE_ROOT, using a throwaway cache home. It never asserts a
// duration.
func TestMeasureCachedQuery(t *testing.T) {
	root := os.Getenv("WS_RATIONALE_MEASURE_ROOT")
	if root == "" {
		t.Skip("set WS_RATIONALE_MEASURE_ROOT to a repository root")
	}
	cacheHome := t.TempDir()
	m := newTestManager(t, cacheHome, Options{})
	runner := wsgit.ExecRunner{}
	ctx := context.Background()

	start := time.Now()
	if err := m.Warm(ctx, runner, root); err != nil {
		t.Fatal(err)
	}
	t.Logf("cold Warm (full backfill): %s", time.Since(start))

	dir, err := wsstate.CloneProjectDir(wsstate.Options{CacheHome: cacheHome}, root)
	if err != nil {
		t.Fatal(err)
	}
	var size int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if fi, err := os.Stat(filepath.Join(dir, DBName+suffix)); err == nil {
			size += fi.Size()
			t.Logf("db file %s%s: %d bytes", DBName, suffix, fi.Size())
		}
	}
	t.Logf("db total: %.1f MiB", float64(size)/(1<<20))

	cases := []struct {
		name string
		opts wsrationale.Options
	}{
		{"default", wsrationale.Options{}},
		{"text-query", wsrationale.Options{Query: "cache sqlite rationale"}},
		{"since-only", wsrationale.Options{Since: "2026-12-01"}},
	}
	for _, c := range cases {
		for run := 1; run <= 3; run++ {
			cached := c.opts
			cached.CommitSource = m.Source(runner)
			start := time.Now()
			res, err := wsrationale.Query(ctx, runner, root, cached)
			if err != nil {
				t.Fatal(err)
			}
			cachedDur := time.Since(start)

			start = time.Now()
			set, ok, err := m.Source(runner).Commits(ctx, root, wsrationale.CommitQuery{})
			if err != nil || !ok {
				t.Fatalf("source not served: ok=%v err=%v", ok, err)
			}
			sourceDur := time.Since(start)

			start = time.Now()
			uncachedRes, uncachedErr := wsrationale.Query(ctx, runner, root, c.opts)
			uncachedDur := time.Since(start)
			uncachedNote := ""
			if uncachedErr != nil {
				uncachedNote = " err=" + uncachedErr.Error()
			}
			t.Logf("%s run %d: cached_query=%s (scanned=%d truncated=%v) source_commits_full=%s (%d truncatedAt=%d) uncached_query=%s (scanned=%d truncated=%v)%s",
				c.name, run, cachedDur, res.ScannedCommits, res.Truncated, sourceDur, len(set.Commits), set.TruncatedAt, uncachedDur, uncachedRes.ScannedCommits, uncachedRes.Truncated, uncachedNote)
		}
	}
}

type heapSample struct {
	wall               time.Duration
	allocBytes         uint64
	idleHeapBytes      uint64
	peakHeapAboveIdle  uint64
	peakLiveAboveIdle  uint64
	retainedAfterGC    int64
}

func readRuntimeHeap() (heapObjects, gcLive, totalAllocs uint64) {
	samples := [3]metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/gc/heap/live:bytes"},
		{Name: "/gc/heap/allocs:bytes"},
	}
	metrics.Read(samples[:])
	return samples[0].Value.Uint64(), samples[1].Value.Uint64(), samples[2].Value.Uint64()
}

func settleHeap() (heapObjects, gcLive, totalAllocs uint64) {
	runtime.GC()
	runtime.GC()
	return readRuntimeHeap()
}

func measureHeapScenario(fn func()) heapSample {
	idleObj, _, startAlloc := settleHeap()
	peakObj := idleObj
	peakLive := idleObj

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				obj, live, _ := readRuntimeHeap()
				if obj > peakObj {
					peakObj = obj
				}
				if live > peakLive {
					peakLive = live
				}
			}
		}
	}()

	start := time.Now()
	fn()
	wall := time.Since(start)

	close(stop)
	<-done

	endObj, endLive, endAlloc := readRuntimeHeap()
	if endObj > peakObj {
		peakObj = endObj
	}
	if endLive > peakLive {
		peakLive = endLive
	}
	postObj, _, _ := settleHeap()
	if postObj > peakLive {
		peakLive = postObj
	}

	var peakHeapAbove, peakLiveAbove uint64
	if peakObj > idleObj {
		peakHeapAbove = peakObj - idleObj
	}
	if peakLive > idleObj {
		peakLiveAbove = peakLive - idleObj
	}
	return heapSample{
		wall:              wall,
		allocBytes:        endAlloc - startAlloc,
		idleHeapBytes:     idleObj,
		peakHeapAboveIdle: peakHeapAbove,
		peakLiveAboveIdle: peakLiveAbove,
		retainedAfterGC:   int64(postObj) - int64(idleObj),
	}
}

func fmtMiB(b int64) float64 { return float64(b) / (1 << 20) }

// TestMeasureRationaleHeapScenarios measures allocated bytes, peak live heap
// above idle, post-GC retained bytes per cache entry (cross-checked against
// CorpusCache accounted bytes), and wall latency on a real repository with the
// SQLite CommitSource and in-memory CorpusCache active.
func TestMeasureRationaleHeapScenarios(t *testing.T) {
	root := os.Getenv("WS_RATIONALE_MEASURE_ROOT")
	if root == "" {
		t.Skip("set WS_RATIONALE_MEASURE_ROOT to a repository root")
	}
	cacheHome := wstestutil.CanonicalTempDir(t)
	m := newTestManager(t, cacheHome, Options{})
	runner := wsgit.ExecRunner{}
	ctx := context.Background()

	warmStart := time.Now()
	if err := m.Warm(ctx, runner, root); err != nil {
		t.Fatal(err)
	}
	t.Logf("setup: sqlite Warm=%s", time.Since(warmStart))
	src := m.Source(runner)

	// Breakout: pre-cache SQLite commit acquisition alone.
	var commitCount int
	var commitSet wsrationale.CommitSet
	sqlSample := measureHeapScenario(func() {
		var ok bool
		var err error
		commitSet, ok, err = src.Commits(ctx, root, wsrationale.CommitQuery{})
		if err != nil || !ok {
			t.Fatalf("source Commits: ok=%v err=%v", ok, err)
		}
		commitCount = len(commitSet.Commits)
	})
	t.Logf("breakout_sqlite_load: commits=%d wall=%s alloc=%.2fMiB peak_heap=%.2fMiB peak_live=%.2fMiB retained_set=%.2fMiB",
		commitCount, sqlSample.wall, fmtMiB(int64(sqlSample.allocBytes)), fmtMiB(int64(sqlSample.peakHeapAboveIdle)),
		fmtMiB(int64(sqlSample.peakLiveAboveIdle)), fmtMiB(sqlSample.retainedAfterGC))
	runtime.KeepAlive(commitSet)
	commitSet = wsrationale.CommitSet{}

	// 1. Cold search (no BM25) + retained bytes cross-check.
	{
		cache := wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
		s := measureHeapScenario(func() {
			if _, err := wsrationale.Query(ctx, runner, root, wsrationale.Options{
				CommitSource: src,
				CorpusCache:  cache,
			}); err != nil {
				t.Fatal(err)
			}
		})
		counts := cache.Counters()
		t.Logf("cold_default_1entry: wall=%s alloc=%.2fMiB peak_heap=%.2fMiB peak_live=%.2fMiB retained_after_gc=%.2fMiB (%dB) corpusEntrySize=%.2fMiB (%dB) ratio=%.2f counts=%v",
			s.wall, fmtMiB(int64(s.allocBytes)), fmtMiB(int64(s.peakHeapAboveIdle)), fmtMiB(int64(s.peakLiveAboveIdle)),
			fmtMiB(s.retainedAfterGC), s.retainedAfterGC, fmtMiB(counts["bytes"]), counts["bytes"],
			float64(counts["bytes"])/max(1.0, float64(s.retainedAfterGC)), counts)
		cache.Clear()
		runtime.KeepAlive(cache)
	}

	// 2. Cold text search (with BM25) + retained bytes cross-check + warm same-key search.
	{
		cache := wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
		coldOpts := wsrationale.Options{
			Query:        "cache sqlite rationale",
			CommitSource: src,
			CorpusCache:  cache,
		}
		cold := measureHeapScenario(func() {
			if _, err := wsrationale.Query(ctx, runner, root, coldOpts); err != nil {
				t.Fatal(err)
			}
		})
		counts := cache.Counters()
		t.Logf("cold_text_1entry: wall=%s alloc=%.2fMiB peak_heap=%.2fMiB peak_live=%.2fMiB retained_after_gc=%.2fMiB (%dB) corpusEntrySize=%.2fMiB (%dB) ratio=%.2f counts=%v",
			cold.wall, fmtMiB(int64(cold.allocBytes)), fmtMiB(int64(cold.peakHeapAboveIdle)), fmtMiB(int64(cold.peakLiveAboveIdle)),
			fmtMiB(cold.retainedAfterGC), cold.retainedAfterGC, fmtMiB(counts["bytes"]), counts["bytes"],
			float64(counts["bytes"])/max(1.0, float64(cold.retainedAfterGC)), counts)

		warm := measureHeapScenario(func() {
			if _, err := wsrationale.Query(ctx, runner, root, coldOpts); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("warm_same_key: wall=%s alloc=%.2fMiB peak_heap=%.2fMiB peak_live=%.2fMiB retained_delta=%.2fMiB counts=%v",
			warm.wall, fmtMiB(int64(warm.allocBytes)), fmtMiB(int64(warm.peakHeapAboveIdle)), fmtMiB(int64(warm.peakLiveAboveIdle)),
			fmtMiB(warm.retainedAfterGC), cache.Counters())
		cache.Clear()
		runtime.KeepAlive(cache)
	}

	distinctPaths := [][]string{
		{"agents-plugin-tool/internal/wsrationale"},
		{"agents-plugin-tool/internal/wsdashboard"},
		{"agents-plugin-tool/internal/mcp"},
		{"agents-plugin-tool/internal/wsagent"},
		{"agents-plugin-tool/internal/wswhiteboard"},
		{"agents-plugin-tool/internal/wsconfig"},
	}

	// 3. Sequential distinct-paths searches (reproducing miss/eviction churn).
	{
		cache := wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
		seq := measureHeapScenario(func() {
			for _, paths := range distinctPaths {
				if _, err := wsrationale.Query(ctx, runner, root, wsrationale.Options{
					Paths:        paths,
					CommitSource: src,
					CorpusCache:  cache,
				}); err != nil {
					t.Fatal(err)
				}
			}
		})
		counts := cache.Counters()
		t.Logf("seq_distinct_paths_6: wall=%s alloc=%.2fMiB peak_heap=%.2fMiB peak_live=%.2fMiB retained_after_gc=%.2fMiB (%dB) corpusEntrySize=%.2fMiB counts=%v",
			seq.wall, fmtMiB(int64(seq.allocBytes)), fmtMiB(int64(seq.peakHeapAboveIdle)), fmtMiB(int64(seq.peakLiveAboveIdle)),
			fmtMiB(seq.retainedAfterGC), seq.retainedAfterGC, fmtMiB(counts["bytes"]), counts)
		cache.Clear()
		runtime.KeepAlive(cache)
	}

	// 4a. Four concurrent same-key searches.
	{
		cache := wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
		concSame := measureHeapScenario(func() {
			startCh := make(chan struct{})
			var wg sync.WaitGroup
			errs := make([]error, 4)
			for i := 0; i < 4; i++ {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					<-startCh
					_, errs[idx] = wsrationale.Query(ctx, runner, root, wsrationale.Options{
						Query:        "cache sqlite rationale",
						CommitSource: src,
						CorpusCache:  cache,
					})
				}(i)
			}
			close(startCh)
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					t.Fatalf("concurrent same-key %d: %v", i, err)
				}
			}
		})
		counts := cache.Counters()
		t.Logf("concurrent_4_same_key: wall=%s alloc=%.2fMiB peak_heap=%.2fMiB peak_live=%.2fMiB retained_after_gc=%.2fMiB corpusEntrySize=%.2fMiB counts=%v",
			concSame.wall, fmtMiB(int64(concSame.allocBytes)), fmtMiB(int64(concSame.peakHeapAboveIdle)), fmtMiB(int64(concSame.peakLiveAboveIdle)),
			fmtMiB(concSame.retainedAfterGC), fmtMiB(counts["bytes"]), counts)
		cache.Clear()
		runtime.KeepAlive(cache)
	}

	// 4b. Four concurrent distinct-paths searches (primary pass-criteria scenario).
	{
		cache := wsrationale.NewCorpusCache(wsrationale.CorpusCacheLimits{})
		concDiff := measureHeapScenario(func() {
			startCh := make(chan struct{})
			var wg sync.WaitGroup
			errs := make([]error, 4)
			for i := 0; i < 4; i++ {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					<-startCh
					_, errs[idx] = wsrationale.Query(ctx, runner, root, wsrationale.Options{
						Paths:        distinctPaths[idx],
						CommitSource: src,
						CorpusCache:  cache,
					})
				}(i)
			}
			close(startCh)
			wg.Wait()
			for i, err := range errs {
				if err != nil {
					t.Fatalf("concurrent distinct-paths %d: %v", i, err)
				}
			}
		})
		counts := cache.Counters()
		t.Logf("concurrent_4_distinct_paths: wall=%s alloc=%.2fMiB peak_heap=%.2fMiB peak_live=%.2fMiB retained_after_gc=%.2fMiB corpusEntrySize=%.2fMiB counts=%v",
			concDiff.wall, fmtMiB(int64(concDiff.allocBytes)), fmtMiB(int64(concDiff.peakHeapAboveIdle)), fmtMiB(int64(concDiff.peakLiveAboveIdle)),
			fmtMiB(concDiff.retainedAfterGC), fmtMiB(counts["bytes"]), counts)
		cache.Clear()
		runtime.KeepAlive(cache)
	}
}
