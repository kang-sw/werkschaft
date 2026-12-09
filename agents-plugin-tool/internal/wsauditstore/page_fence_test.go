package wsauditstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestReadPageFenceBeforeSnapshotRetriesAppendAndUnloadWithoutPoison(t *testing.T) {
	ctx := context.Background()

	t.Run("resident_append_and_unload_in_gap", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
		mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
		flush(t, s)

		info := s.sessions["sess"]
		preGapFence := s.pageFence(info, s.InventoryRevision())
		if preGapFence.ring == nil {
			t.Fatal("expected resident ring before gap")
		}

		origGap := pageSnapshotGap
		entered, release := make(chan struct{}), make(chan struct{})
		var once, free sync.Once
		pageSnapshotGap = func() {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
		type result struct {
			p   EventPage
			err error
		}
		done := make(chan result, 1)
		joined := make(chan struct{})
		go func() {
			defer close(joined)
			p, err := s.ReadPage(ctx, "sess", EventReadQuery{MaxRecords: 10})
			done <- result{p, err}
		}()
		t.Cleanup(func() {
			free.Do(func() { close(release) })
			wstestutil.WaitSignal(t, "pageSnapshotGap reader joined", joined)
			pageSnapshotGap = origGap
		})

		wstestutil.WaitSignal(t, "ReadPage paused after fence before snapshot", entered)

		// Mutate and unload the ring while ReadPage holds the pre-gap fence.
		mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
		flush(t, s)
		windowUnload(t, s)

		free.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "ReadPage retried and completed", joined)
		res := <-done
		wantIDs := []string{"ev-1", "ev-2", "ev-3"}
		if res.err != nil || !reflect.DeepEqual(windowIDs(res.p.Events), wantIDs) {
			t.Fatalf("raced ReadPage=%+v err=%v want %v", res.p, res.err, wantIDs)
		}

		// Verify no stale pre-gap page was cached and the published entry is fresh.
		curFence := s.pageFence(info, s.InventoryRevision())
		if curFence.ring != nil {
			t.Fatalf("expected unloaded cold fence, got ring=%p", curFence.ring)
		}
		s.reads.mu.Lock()
		if len(s.reads.pages) != 1 {
			s.reads.mu.Unlock()
			t.Fatalf("expected 1 fresh cached page, got %d", len(s.reads.pages))
		}
		for k, v := range s.reads.pages {
			if k.pageFence == preGapFence || k.pageFence != curFence {
				s.reads.mu.Unlock()
				t.Fatalf("poisoned page cache fence: got=%+v preGap=%+v want=%+v", k.pageFence, preGapFence, curFence)
			}
			if !reflect.DeepEqual(windowIDs(v.page.Events), wantIDs) {
				s.reads.mu.Unlock()
				t.Fatalf("cached page events=%v want %v", windowIDs(v.page.Events), wantIDs)
			}
		}
		s.reads.mu.Unlock()
		assertPageCacheAccounting(t, s)

		// Subsequent read hits the fresh cold cache with 0 readRecord calls.
		origRead := readRecord
		var reads atomic.Int64
		readRecord = func(f *os.File, p []byte, off int64) (int, error) {
			reads.Add(1)
			return origRead(f, p, off)
		}
		t.Cleanup(func() { readRecord = origRead })
		cached, err := s.ReadPage(ctx, "sess", EventReadQuery{MaxRecords: 10})
		if err != nil || !reflect.DeepEqual(windowIDs(cached.Events), wantIDs) || reads.Load() != 0 {
			t.Fatalf("post-gap warm read=%+v reads=%d err=%v", cached, reads.Load(), err)
		}
	})

	t.Run("cold_to_resident_append_in_gap", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
		mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
		flush(t, s)
		windowUnload(t, s)

		info := s.sessions["sess"]
		preGapFence := s.pageFence(info, s.InventoryRevision())
		if preGapFence.ring != nil {
			t.Fatal("expected unloaded ring before gap")
		}

		origGap := pageSnapshotGap
		entered, release := make(chan struct{}), make(chan struct{})
		var once, free sync.Once
		pageSnapshotGap = func() {
			once.Do(func() {
				close(entered)
				<-release
			})
		}
		type result struct {
			p   EventPage
			err error
		}
		done := make(chan result, 1)
		joined := make(chan struct{})
		go func() {
			defer close(joined)
			p, err := s.ReadPage(ctx, "sess", EventReadQuery{MaxRecords: 10})
			done <- result{p, err}
		}()
		t.Cleanup(func() {
			free.Do(func() { close(release) })
			wstestutil.WaitSignal(t, "cold gap reader joined", joined)
			pageSnapshotGap = origGap
		})

		wstestutil.WaitSignal(t, "cold ReadPage paused before snapshot", entered)
		mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
		flush(t, s)

		free.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "cold ReadPage retried to resident", joined)
		res := <-done
		wantIDs := []string{"ev-1", "ev-2", "ev-3"}
		if res.err != nil || !reflect.DeepEqual(windowIDs(res.p.Events), wantIDs) {
			t.Fatalf("cold->resident raced ReadPage=%+v err=%v", res.p, res.err)
		}

		// Neither a stale cold page nor a raw cold segment entry may exist while resident.
		s.reads.mu.Lock()
		for k := range s.reads.pages {
			if k.pageFence == preGapFence || k.ring == nil {
				s.reads.mu.Unlock()
				t.Fatalf("stale cold page fence published while resident: %+v", k.pageFence)
			}
		}
		for k := range s.reads.segments {
			if k.raw {
				s.reads.mu.Unlock()
				t.Fatalf("cold raw segment published while resident: %+v", k)
			}
		}
		s.reads.mu.Unlock()
		assertPageCacheAccounting(t, s)
	})
}

func TestCacheSegmentRejectsRawWhenResidentAndUsesAttemptGen(t *testing.T) {
	ctx := context.Background()
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
	flush(t, s)

	info := s.sessions["sess"]
	if info.view.Load() == nil {
		t.Fatal("expected resident ring")
	}
	gen := info.gen.Load()
	entries, _ := s.segments.snapshot("sess")
	if len(entries) != 1 || !entries[0].raw {
		t.Fatalf("unexpected entries=%+v", entries)
	}
	rawSeg := entries[0]

	// 1) Resident ring (info.view != nil) must reject raw cacheSegment even at exact current gen.
	rawKey := segmentPageKey(info, rawSeg, gen)
	if !rawKey.raw || rawKey.tailGeneration != gen {
		t.Fatalf("unexpected raw key=%+v want raw=true tailGen=%d", rawKey, gen)
	}
	s.cacheSegment(rawKey, &pageSegment{bytes: 1024}, gen)
	if s.cachedSegment(rawKey) != nil {
		t.Fatal("cacheSegment accepted raw segment while info.view != nil")
	}

	// Immutable archive metadata is still cacheable while the ring is resident.
	archKey := pageSegmentKey{
		info: info,
		id:   segmentIdentity{dir: "sess", seq: 1, seal: 1},
		name: "archive-1.jsonl.gz",
		size: 512,
		raw:  false,
	}
	s.cacheSegment(archKey, &pageSegment{bytes: 1024}, gen)
	if s.cachedSegment(archKey) == nil {
		t.Fatal("cacheSegment rejected immutable archive while resident")
	}
	s.clearPageReads(nil, true)

	// 2) Explicit attempt gen binds segmentPageKey and inspectPageSegment publication
	// without double-sampling info.gen.
	windowUnload(t, s)
	if info.view.Load() != nil {
		t.Fatal("expected unloaded ring")
	}
	coldGen := info.gen.Load()
	staleAttemptGen := coldGen - 1
	if got := segmentPageKey(info, rawSeg, staleAttemptGen).tailGeneration; got != staleAttemptGen {
		t.Fatalf("segmentPageKey ignored explicit gen: got=%d want=%d", got, staleAttemptGen)
	}

	var visited int
	err := s.inspectPageSegment(ctx, info, rawSeg, func(m readMetadata, ref recordRef) (bool, error) {
		if m.T == lineEvent && m.Event != nil {
			visited++
		}
		return true, nil
	}, staleAttemptGen)
	if err != nil || visited != 2 {
		t.Fatalf("inspectPageSegment(staleAttemptGen) visited=%d err=%v", visited, err)
	}
	if _, _, nSegs, _ := assertPageCacheAccounting(t, s); nSegs != 0 {
		t.Fatalf("inspectPageSegment with stale attempt gen published %d segments, want 0", nSegs)
	}

	// Matching attempt gen while unloaded publishes cleanly under coldGen.
	visited = 0
	err = s.inspectPageSegment(ctx, info, rawSeg, func(m readMetadata, ref recordRef) (bool, error) {
		if m.T == lineEvent && m.Event != nil {
			visited++
		}
		return true, nil
	}, coldGen)
	if err != nil || visited != 2 {
		t.Fatalf("inspectPageSegment(coldGen) visited=%d err=%v", visited, err)
	}
	if s.cachedSegment(segmentPageKey(info, rawSeg, coldGen)) == nil {
		t.Fatal("inspectPageSegment(coldGen) did not cache unloaded cold raw segment")
	}
	assertPageCacheAccounting(t, s)
}

func TestInspectPageSegmentStopsOnErrorAndNeverCachesMultiHeader(t *testing.T) {
	ctx := context.Background()

	// 1) Visitor error stops scan immediately and never publishes metadata.
	t.Run("stops_on_visitor_error", func(t *testing.T) {
		s := windowStore(t)
		for i := uint64(1); i <= 10; i++ {
			mustAppend(t, s, sourced("sess", i, wsaudit.KindToolResult))
		}
		flush(t, s)
		windowUnload(t, s)

		info := s.sessions["sess"]
		entries, _ := s.segments.snapshot("sess")
		seg := entries[0]
		sentinel := errors.New("stop-now")
		eventsSeen := 0
		err := s.inspectPageSegment(ctx, info, seg, func(m readMetadata, ref recordRef) (bool, error) {
			if m.T == lineEvent && m.Event != nil {
				eventsSeen++
				return false, sentinel
			}
			return true, nil
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("err=%v want %v", err, sentinel)
		}
		if eventsSeen != 1 {
			t.Fatalf("visitor called %d times, want immediate stop at 1", eventsSeen)
		}
		if s.cachedSegment(segmentPageKey(info, seg)) != nil {
			t.Fatal("errored scan published metadata into segment cache")
		}
	})

	// 2) Segment containing multiple headers is never cached.
	t.Run("multi_header_never_cached", func(t *testing.T) {
		root := tempRoot(t)
		dir := filepath.Join(root, "sess")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		r := newRing("sess", dir)
		hdr, err := r.headerLine()
		if err != nil {
			t.Fatal(err)
		}
		ev1 := sourced("sess", 1, wsaudit.KindToolResult)
		ln1, err := encodeLine(line{T: lineEvent, Event: &ev1.Envelope, ID: &ev1.id})
		if err != nil {
			t.Fatal(err)
		}
		ev2 := sourced("sess", 2, wsaudit.KindToolResult)
		ln2, err := encodeLine(line{T: lineEvent, Event: &ev2.Envelope, ID: &ev2.id})
		if err != nil {
			t.Fatal(err)
		}
		var raw []byte
		raw = append(raw, hdr...)
		raw = append(raw, ln1...)
		raw = append(raw, hdr...)
		raw = append(raw, ln2...)
		if err := os.WriteFile(filepath.Join(dir, segmentName(1)), raw, 0o600); err != nil {
			t.Fatal(err)
		}

		s, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
		info := s.sessions["sess"]
		entries, _ := s.segments.snapshot("sess")
		if len(entries) != 1 {
			t.Fatalf("entries=%+v want 1", entries)
		}
		seg := entries[0]
		eventsSeen := 0
		err = s.inspectPageSegment(ctx, info, seg, func(m readMetadata, ref recordRef) (bool, error) {
			if m.T == lineEvent && m.Event != nil {
				eventsSeen++
			}
			return true, nil
		})
		if err != nil || eventsSeen != 2 {
			t.Fatalf("multi-header inspect events=%d err=%v", eventsSeen, err)
		}
		if s.cachedSegment(segmentPageKey(info, seg)) != nil {
			t.Fatal("multi-header segment was unexpectedly cached")
		}
	})
}

func TestPageCacheLifecycleDeleteAndEvictClearAllMetadata(t *testing.T) {
	ctx := context.Background()

	t.Run("delete_session_clears_pages_raw_and_archives", func(t *testing.T) {
		s, first, _ := archiveSeed(t, nil)
		archiveFreeze(t, s, first.id)
		mustAppend(t, s, sourced("other", 1, wsaudit.KindToolResult))
		flush(t, s)
		windowUnload(t, s)

		if _, err := s.ReadPage(ctx, "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 10}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ReadPage(ctx, "other", EventReadQuery{MaxRecords: 10}); err != nil {
			t.Fatal(err)
		}
		nPages, _, nSegs, _ := assertPageCacheAccounting(t, s)
		if nPages != 2 || nSegs < 2 {
			t.Fatalf("expected warmed pages & segments before delete: pages=%d segs=%d", nPages, nSegs)
		}

		if err := s.DeleteSession(ctx, "sess"); err != nil {
			t.Fatal(err)
		}
		s.reads.mu.Lock()
		for k := range s.reads.pages {
			if k.info.dir == "sess" {
				s.reads.mu.Unlock()
				t.Fatalf("deleted session retained cached page: %+v", k)
			}
		}
		for k := range s.reads.segments {
			if k.id.dir == "sess" || k.info.dir == "sess" {
				s.reads.mu.Unlock()
				t.Fatalf("deleted session retained cached segment (raw=%v): %+v", k.raw, k)
			}
		}
		s.reads.mu.Unlock()
		remPages, _, _, _ := assertPageCacheAccounting(t, s)
		if remPages != 1 {
			t.Fatalf("expected unrelated session page retained, got %d pages", remPages)
		}
	})

	t.Run("delete_archive_only_session_clears_all", func(t *testing.T) {
		s, first, _ := archiveSeed(t, nil)
		archiveFreeze(t, s, first.id)
		root := s.opts.Root
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(root, "sess")); err != nil {
			t.Fatal(err)
		}

		reopened, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
		p, err := reopened.ReadPage(ctx, "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 10})
		if err != nil || len(p.Events) != 1 || !p.Origins[0].Archived {
			t.Fatalf("archive-only ReadPage=%+v err=%v", p, err)
		}
		nPages, _, nSegs, _ := assertPageCacheAccounting(t, reopened)
		if nPages != 1 || nSegs != 1 {
			t.Fatalf("expected 1 page and 1 archive segment cached, got %d/%d", nPages, nSegs)
		}

		if err := reopened.DeleteSession(ctx, "sess"); err != nil {
			t.Fatal(err)
		}
		nPages, pBytes, nSegs, sBytes := assertPageCacheAccounting(t, reopened)
		if nPages != 0 || pBytes != 0 || nSegs != 0 || sBytes != 0 {
			t.Fatalf("archive-only delete left cached reads: pages=%d/%d segs=%d/%d", nPages, pBytes, nSegs, sBytes)
		}
	})

	t.Run("cold_freeze_and_evict_drop_obsolete_reads", func(t *testing.T) {
		s, first, _ := archiveSeed(t, nil)
		windowUnload(t, s)

		if _, err := s.ReadPage(ctx, "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 10}); err != nil {
			t.Fatal(err)
		}
		info := s.sessions["sess"]
		rawKey1 := segmentPageKey(info, first)
		if s.cachedSegment(rawKey1) == nil {
			t.Fatal("expected cold raw seg 1 cached before freeze")
		}
		nPages, _, nSegs, _ := assertPageCacheAccounting(t, s)
		if nPages != 1 || nSegs != 2 {
			t.Fatalf("before cold freeze: pages=%d segs=%d want 1/2", nPages, nSegs)
		}

		// Cold freeze drops obsolete pages and seg 1's raw metadata.
		archiveFreeze(t, s, first.id)
		if s.cachedSegment(rawKey1) != nil {
			t.Fatal("cold freeze retained obsolete raw segment metadata")
		}
		nPages, _, _, _ = assertPageCacheAccounting(t, s)
		if nPages != 0 {
			t.Fatalf("cold freeze retained %d cached pages, want 0", nPages)
		}

		// Re-warm with archived seg 1, then evict archived seg 1.
		if _, err := s.ReadPage(ctx, "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 10}); err != nil {
			t.Fatal(err)
		}
		archSeg := archiveEntry(t, s, first.id)
		archKey := segmentPageKey(info, archSeg)
		if s.cachedSegment(archKey) == nil {
			t.Fatal("expected archive seg 1 cached before eviction")
		}

		windowWriter(t, s, func() error { return s.evictRetainedSegment(info, archSeg) })
		if s.cachedSegment(archKey) != nil {
			t.Fatal("archive eviction retained obsolete archive segment metadata")
		}
		nPages, _, _, _ = assertPageCacheAccounting(t, s)
		if nPages != 0 {
			t.Fatalf("archive eviction retained %d cached pages, want 0", nPages)
		}
	})
}

func TestPageFootprintSkipsOversizeBodyAndMetadata(t *testing.T) {
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, s)

	info := s.sessions["sess"]
	fence := s.pageFence(info, s.InventoryRevision())

	// Baseline small page caches normally and must remain undisturbed.
	keepKey := pageKey{pageFence: fence, query: "keep"}
	s.cachePage(keepKey, EventPage{
		View:        View{Events: []wsaudit.Envelope{{ID: "keep", Out: "ok"}}},
		End:         true,
		CursorFound: true,
	})
	if _, ok := s.cachedPage(keepKey); !ok {
		t.Fatal("expected small baseline page cached")
	}

	// Oversized body (> pageCacheBytes) is skipped without evicting keepKey.
	bigBodyKey := pageKey{pageFence: fence, query: "oversize-body"}
	s.cachePage(bigBodyKey, EventPage{
		View:        View{Events: []wsaudit.Envelope{{ID: "big-body", Out: string(make([]byte, pageCacheBytes+1024))}}},
		End:         true,
		CursorFound: true,
	})
	if _, ok := s.cachedPage(bigBodyKey); ok {
		t.Fatal("oversize body page was cached")
	}

	// Oversized Meta container tree (small strings, huge map/slice footprint) is skipped.
	bigMeta := make(map[string]any, 400)
	for i := 0; i < 400; i++ {
		arr := make([]any, 512)
		for j := range arr {
			arr[j] = j
		}
		bigMeta[string(rune('a'+i%26))+string(rune('A'+(i/26)%26))+string(rune('0'+(i/676)%10))] = arr
	}
	bigMetaKey := pageKey{pageFence: fence, query: "oversize-meta"}
	s.cachePage(bigMetaKey, EventPage{
		View:        View{Events: []wsaudit.Envelope{{ID: "big-meta", Meta: bigMeta}}},
		End:         true,
		CursorFound: true,
	})
	if _, ok := s.cachedPage(bigMetaKey); ok {
		t.Fatal("oversize metadata page was cached")
	}

	if _, ok := s.cachedPage(keepKey); !ok {
		t.Fatal("oversize skips evicted existing cached entry")
	}
	nPages, _, _, _ := assertPageCacheAccounting(t, s)
	if nPages != 1 {
		t.Fatalf("expected only keepKey cached, got %d pages", nPages)
	}
}
