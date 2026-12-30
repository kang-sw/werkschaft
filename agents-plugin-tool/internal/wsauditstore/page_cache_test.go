package wsauditstore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func assertPageCacheAccounting(t *testing.T, s *Store) (pages, pageBytes, segs, segBytes int) {
	t.Helper()
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	sumPages := 0
	for _, v := range s.reads.pages {
		sumPages += v.bytes
	}
	if sumPages != s.reads.pageBytes {
		t.Fatalf("pageBytes accounting drift: tracked=%d actual=%d", s.reads.pageBytes, sumPages)
	}
	if s.reads.pageBytes < 0 || s.reads.pageBytes > pageCacheBytes {
		t.Fatalf("pageBytes out of bounds: %d (cap %d)", s.reads.pageBytes, pageCacheBytes)
	}
	if len(s.reads.pages) > pageCacheEntries {
		t.Fatalf("page entries over cap: %d > %d", len(s.reads.pages), pageCacheEntries)
	}
	sumSegs := 0
	for _, v := range s.reads.segments {
		sumSegs += v.bytes
	}
	if sumSegs != s.reads.segmentBytes {
		t.Fatalf("segmentBytes accounting drift: tracked=%d actual=%d", s.reads.segmentBytes, sumSegs)
	}
	if s.reads.segmentBytes < 0 || s.reads.segmentBytes > segmentCacheBytes {
		t.Fatalf("segmentBytes out of bounds: %d (cap %d)", s.reads.segmentBytes, segmentCacheBytes)
	}
	if len(s.reads.segments) > segmentCacheEntries {
		t.Fatalf("segment entries over cap: %d > %d", len(s.reads.segments), segmentCacheEntries)
	}
	calls := &s.reads.calls
	sumCalls := 0
	for _, ses := range calls.sessions {
		sum := callIndexSessionBytes + len(ses.dir)
		for _, c := range ses.segments {
			sum += c.bytes
		}
		if sum != ses.bytes || len(ses.segments) == 0 {
			t.Fatalf("call index session accounting drift: tracked=%d actual=%d segments=%d", ses.bytes, sum, len(ses.segments))
		}
		sumCalls += sum
	}
	if sumCalls != calls.bytes || calls.bytes > s.callIndexLimit() || calls.use.Len() != len(calls.sessions) {
		t.Fatalf("call index accounting drift: tracked=%d actual=%d limit=%d uses=%d sessions=%d", calls.bytes, sumCalls, s.callIndexLimit(), calls.use.Len(), len(calls.sessions))
	}
	return len(s.reads.pages), s.reads.pageBytes, len(s.reads.segments), s.reads.segmentBytes
}

func TestPageCacheCapsEntriesBytesAndOversizeSkip(t *testing.T) {
	ctx := context.Background()

	// 1) Entry cap (pageCacheEntries = 32) via real ReadPage queries.
	s := windowStore(t)
	for i := uint64(1); i <= 40; i++ {
		mustAppend(t, s, sourced("sess", i, wsaudit.KindToolResult))
	}
	flush(t, s)

	for i := 1; i <= 40; i++ {
		p, err := s.ReadPage(ctx, "sess", EventReadQuery{EventID: fmt.Sprintf("ev-%d", i), MaxRecords: 1})
		if err != nil || len(p.Events) != 1 || p.Events[0].ID != fmt.Sprintf("ev-%d", i) {
			t.Fatalf("ev-%d page=%+v err=%v", i, p, err)
		}
	}
	nPages, _, _, _ := assertPageCacheAccounting(t, s)
	if nPages != pageCacheEntries {
		t.Fatalf("cached pages=%d want %d", nPages, pageCacheEntries)
	}

	// Oldest 8 queries were evicted; newest 32 remain cached.
	info := s.sessions["sess"]
	fence := s.pageFence(info, s.InventoryRevision())
	for i := 1; i <= 40; i++ {
		encoded, _ := json.Marshal(EventReadQuery{EventID: fmt.Sprintf("ev-%d", i), MaxRecords: 1})
		_, ok := s.cachedPage(pageKey{pageFence: fence, query: string(encoded)})
		want := i > 40-pageCacheEntries
		if ok != want {
			t.Fatalf("ev-%d cached=%v want %v", i, ok, want)
		}
	}

	// Unmarshalable query (Year 10000) never inserts an empty-key entry.
	y10k := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := s.ReadPage(ctx, "sess", EventReadQuery{Since: &y10k, MaxRecords: 1}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.cachedPage(pageKey{pageFence: fence, query: ""}); ok {
		t.Fatal("unmarshalable query polluted empty cache key")
	}

	// 2) Refined byte budget allows an ordinary ~1 MiB body-heavy page to cache.
	sBody := windowStore(t)
	chunk := strings.Repeat("b", 48<<10)
	for i := uint64(1); i <= 20; i++ {
		it := sourced("sess", i, wsaudit.KindToolResult)
		it.Out = chunk
		mustAppend(t, sBody, it)
	}
	flush(t, sBody)
	bigPage, err := sBody.ReadPage(ctx, "sess", EventReadQuery{MaxRecords: 20})
	if err != nil || len(bigPage.Events) != 20 {
		t.Fatalf("body-heavy page len=%d err=%v", len(bigPage.Events), err)
	}
	nBig, bytesBig, _, _ := assertPageCacheAccounting(t, sBody)
	if nBig != 1 || bytesBig <= 900<<10 || bytesBig > pageCacheBytes {
		t.Fatalf("expected ~1MiB body-heavy page cached: entries=%d bytes=%d", nBig, bytesBig)
	}

	// 3) Byte cap eviction (pageCacheBytes = 8 MiB) and oversize page skip.
	sCap := windowStore(t)
	mustAppend(t, sCap, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, sCap)
	capInfo := sCap.sessions["sess"]
	capFence := sCap.pageFence(capInfo, sCap.InventoryRevision())

	makeSyntheticPage := func(bodyBytes int, tag string) EventPage {
		return EventPage{
			View: View{
				Events: []wsaudit.Envelope{{
					ID:  tag,
					Out: strings.Repeat("p", bodyBytes),
				}},
			},
			End:         true,
			CursorFound: true,
		}
	}

	// 5 pages of ~2.2 MiB each exceed 8 MiB -> only the newest 3 fit.
	for i := 1; i <= 5; i++ {
		key := pageKey{pageFence: capFence, query: fmt.Sprintf("q-%d", i)}
		sCap.cachePage(key, makeSyntheticPage(2200<<10, fmt.Sprintf("tag-%d", i)))
		assertPageCacheAccounting(t, sCap)
	}
	nCap, bytesCap, _, _ := assertPageCacheAccounting(t, sCap)
	if nCap != 3 || bytesCap > pageCacheBytes {
		t.Fatalf("after 5x 2.2MiB inserts: entries=%d bytes=%d want 3 entries <= %d", nCap, bytesCap, pageCacheBytes)
	}
	for i := 1; i <= 5; i++ {
		_, ok := sCap.cachedPage(pageKey{pageFence: capFence, query: fmt.Sprintf("q-%d", i)})
		want := i >= 3
		if ok != want {
			t.Fatalf("q-%d cached=%v want %v", i, ok, want)
		}
	}

	// Oversize page (> 8 MiB) must be skipped without evicting existing entries.
	overKey := pageKey{pageFence: capFence, query: "q-oversize"}
	sCap.cachePage(overKey, makeSyntheticPage(pageCacheBytes+4096, "oversize"))
	if _, ok := sCap.cachedPage(overKey); ok {
		t.Fatal("oversize page was cached")
	}
	nAfterOver, _, _, _ := assertPageCacheAccounting(t, sCap)
	if nAfterOver != 3 {
		t.Fatalf("oversize page evicted existing entries: entries=%d want 3", nAfterOver)
	}

	// Deeply nested Meta containers contribute conservative container bytes.
	nested := map[string]any{}
	cur := nested
	for i := 0; i < 12; i++ {
		next := map[string]any{"a": 1, "b": []any{1, 2, 3, 4}}
		cur["next"] = next
		cur = next
	}
	if got := jsonContainerBytes(nested); got <= 4096 {
		t.Fatalf("jsonContainerBytes(nested)=%d want conservative container accounting > 4096", got)
	}

	// Close clears every cached page and segment and zeroes byte accounting.
	if err := sCap.Close(); err != nil {
		t.Fatal(err)
	}
	nClose, bClose, sClose, sbClose := assertPageCacheAccounting(t, sCap)
	if nClose != 0 || bClose != 0 || sClose != 0 || sbClose != 0 {
		t.Fatalf("Close left cache state: pages=%d/%d segs=%d/%d", nClose, bClose, sClose, sbClose)
	}
}

func TestSegmentCacheCapsAndLifecycle(t *testing.T) {
	ctx := context.Background()
	s := windowStore(t)
	mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
	flush(t, s)
	info := s.sessions["sess"]
	gen := info.gen.Load()

	// 1) Entry cap (segmentCacheEntries).
	const segInsertCount = segmentCacheEntries + 12
	for i := uint64(1); i <= segInsertCount; i++ {
		key := pageSegmentKey{
			info: info,
			id:   segmentIdentity{dir: "sess", seq: i, seal: int64(i)},
			name: fmt.Sprintf("seg-%03d.jsonl.gz", i),
			size: 1024,
		}
		s.cacheSegment(key, &pageSegment{bytes: 2048}, gen)
		assertPageCacheAccounting(t, s)
	}
	_, _, nSegs, _ := assertPageCacheAccounting(t, s)
	if nSegs != segmentCacheEntries {
		t.Fatalf("segment entries=%d want %d", nSegs, segmentCacheEntries)
	}
	for i := uint64(1); i <= segInsertCount; i++ {
		key := pageSegmentKey{
			info: info,
			id:   segmentIdentity{dir: "sess", seq: i, seal: int64(i)},
			name: fmt.Sprintf("seg-%03d.jsonl.gz", i),
			size: 1024,
		}
		got := s.cachedSegment(key) != nil
		want := i > segInsertCount-segmentCacheEntries
		if got != want {
			t.Fatalf("seg %d cached=%v want %v", i, got, want)
		}
	}

	// 2) Total byte cap (64 MiB), with a distinct 16 MiB admission cap.
	s.clearPageReads(nil, true)
	for i := uint64(1); i <= 6; i++ {
		key := pageSegmentKey{
			info: info,
			id:   segmentIdentity{dir: "sess", seq: i, seal: int64(i)},
			name: fmt.Sprintf("big-%03d.jsonl.gz", i),
			size: segmentCacheBytes / 4,
		}
		s.cacheSegment(key, &pageSegment{bytes: segmentCacheBytes / 4}, gen)
		assertPageCacheAccounting(t, s)
	}
	_, _, nBigSegs, bBigSegs := assertPageCacheAccounting(t, s)
	if nBigSegs != 4 || bBigSegs != segmentCacheBytes {
		t.Fatalf("after 6x 16MiB segments: entries=%d bytes=%d want 4/%d", nBigSegs, bBigSegs, segmentCacheBytes)
	}
	overSeg := pageSegmentKey{
		info: info,
		id:   segmentIdentity{dir: "sess", seq: 999, seal: 999},
		name: "oversize.jsonl.gz",
	}
	s.cacheSegment(overSeg, &pageSegment{bytes: segmentCacheBytes/4 + 1}, gen)
	if s.cachedSegment(overSeg) != nil {
		t.Fatal("oversize segment was cached")
	}
	_, _, nAfterOver, _ := assertPageCacheAccounting(t, s)
	if nAfterOver != 4 {
		t.Fatalf("oversize segment evicted existing entries: %d want 4", nAfterOver)
	}

	// 3) Lifecycle: synchronous page invalidation on append, idle unload keeps
	// immutable archive metadata while clearing pages, reload clears cold RAW
	// metadata while keeping immutable archives.
	s2, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s2, first.id)
	if _, err := s2.ReadPage(ctx, "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 10}); err != nil {
		t.Fatal(err)
	}
	nPages, _, nSeg, _ := assertPageCacheAccounting(t, s2)
	if nPages != 1 || nSeg != 1 {
		t.Fatalf("after warm archive+resident read: pages=%d segs=%d want 1/1", nPages, nSeg)
	}

	// Appending to the resident ring synchronously clears pages via invalidateView.
	mustAppend(t, s2, sourced("sess", 3, wsaudit.KindToolResult))
	flush(t, s2)
	nPages, _, nSeg, _ = assertPageCacheAccounting(t, s2)
	if nPages != 0 || nSeg != 1 {
		t.Fatalf("after resident append: pages=%d segs=%d want 0/1 (archive metadata kept)", nPages, nSeg)
	}

	// Unload + cold read caches both the cold page and the cold RAW segment.
	windowUnload(t, s2)
	if _, err := s2.ReadPage(ctx, "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 10}); err != nil {
		t.Fatal(err)
	}
	nPages, _, nSeg, _ = assertPageCacheAccounting(t, s2)
	if nPages != 1 || nSeg != 2 {
		t.Fatalf("after cold read (1 archive + 1 raw): pages=%d segs=%d want 1/2", nPages, nSeg)
	}

	// Reloading the ring clears pages and cold RAW metadata, keeping archive metadata.
	loaded(t, s2, "sess")
	nPages, _, nSeg, _ = assertPageCacheAccounting(t, s2)
	if nPages != 0 || nSeg != 1 {
		t.Fatalf("after reload: pages=%d segs=%d want 0/1 (cold raw cleared, archive kept)", nPages, nSeg)
	}
}

func TestPageCacheDelayedReaderAfterInvalidationCannotRepublish(t *testing.T) {
	ctx := context.Background()

	// 1) Live concurrent ReadPage paused mid-decode while an Append lands:
	// the reader retries cleanly and the stale fence is never published.
	t.Run("concurrent_readpage_raced_by_append", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
		mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
		flush(t, s)

		info := s.sessions["sess"]
		staleFence := s.pageFence(info, s.InventoryRevision())

		origRead := readRecord
		entered, release := make(chan struct{}), make(chan struct{})
		var once, free sync.Once
		readRecord = func(f *os.File, p []byte, off int64) (int, error) {
			once.Do(func() { close(entered); <-release })
			return origRead(f, p, off)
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
			wstestutil.WaitSignal(t, "delayed ReadPage reader joined", joined)
			readRecord = origRead
		})

		wstestutil.WaitSignal(t, "delayed ReadPage entered decode", entered)

		mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
		flush(t, s)

		free.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "delayed ReadPage completed", joined)
		res := <-done
		if res.err != nil || !reflect.DeepEqual(windowIDs(res.p.Events), []string{"ev-1", "ev-2", "ev-3"}) {
			t.Fatalf("raced ReadPage=%+v err=%v", res.p, res.err)
		}

		// Verify no stale fence exists in s.reads.pages and the cached page is fresh.
		s.reads.mu.Lock()
		for k, v := range s.reads.pages {
			if k.pageFence == staleFence {
				s.reads.mu.Unlock()
				t.Fatalf("stale fence published into page cache: key=%+v", k)
			}
			if !reflect.DeepEqual(windowIDs(v.page.Events), []string{"ev-1", "ev-2", "ev-3"}) {
				s.reads.mu.Unlock()
				t.Fatalf("cached page has stale events: %v", windowIDs(v.page.Events))
			}
		}
		s.reads.mu.Unlock()
		assertPageCacheAccounting(t, s)
	})

	// 2) Direct delayed cachePage calls after each invalidation trigger are rejected.
	for _, trigger := range []string{"append", "freeze", "unload", "delete", "busy", "closed"} {
		t.Run("stale_cachePage_"+trigger, func(t *testing.T) {
			s, first, _ := archiveSeed(t, nil)
			info := s.sessions["sess"]
			rev := s.InventoryRevision()
			fence := s.pageFence(info, rev)
			q := EventReadQuery{IncludeArchived: true, MaxRecords: 10}
			encoded, _ := json.Marshal(q)
			key := pageKey{pageFence: fence, query: string(encoded)}
			stalePage := EventPage{
				View: View{
					Events:            []wsaudit.Envelope{{ID: "stale-ev"}},
					InventoryRevision: rev,
				},
				End:         true,
				CursorFound: true,
			}

			var cleanup func()
			switch trigger {
			case "append":
				mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
				flush(t, s)
			case "freeze":
				archiveFreeze(t, s, first.id)
			case "unload":
				windowUnload(t, s)
			case "delete":
				if err := s.DeleteSession(ctx, "sess"); err != nil {
					t.Fatal(err)
				}
			case "busy":
				cleanup = info.changing()
			case "closed":
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if cleanup != nil {
				defer cleanup()
			}

			s.cachePage(key, stalePage)
			if _, ok := s.cachedPage(key); ok {
				t.Fatalf("delayed cachePage published after %s", trigger)
			}
			nPages, _, _, _ := assertPageCacheAccounting(t, s)
			if nPages != 0 {
				t.Fatalf("expected 0 cached pages after rejected publish (%s), got %d", trigger, nPages)
			}
		})
	}

	// 3) Live delayed cold RAW inspectPageSegment raced by Append/reload cannot
	// republish stale cold RAW metadata into s.reads.segments.
	t.Run("concurrent_cold_segment_raced_by_append", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
		mustAppend(t, s, sourced("sess", 2, wsaudit.KindToolResult))
		flush(t, s)
		windowUnload(t, s)

		info := s.sessions["sess"]
		entries, _ := s.segments.snapshot("sess")
		if len(entries) != 1 || !entries[0].raw {
			t.Fatalf("unexpected entries=%+v", entries)
		}
		seg := entries[0]
		staleKey := segmentPageKey(info, seg)

		entered, release := make(chan struct{}), make(chan struct{})
		var once, free sync.Once
		joined := make(chan struct{})
		var inspectErr error
		go func() {
			defer close(joined)
			inspectErr = s.inspectPageSegment(ctx, info, seg, func(m readMetadata, ref recordRef) (bool, error) {
				if m.T == lineEvent {
					once.Do(func() { close(entered); <-release })
				}
				return true, nil
			})
		}()
		t.Cleanup(func() {
			free.Do(func() { close(release) })
			wstestutil.WaitSignal(t, "cold segment inspector joined", joined)
		})

		wstestutil.WaitSignal(t, "cold segment inspector paused mid-scan", entered)
		mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
		flush(t, s)

		free.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "cold segment inspector completed", joined)
		if inspectErr != nil {
			t.Fatalf("inspectPageSegment err=%v", inspectErr)
		}
		if s.cachedSegment(staleKey) != nil {
			t.Fatal("delayed cold RAW scan republished stale segment metadata")
		}
		_, _, nSegs, _ := assertPageCacheAccounting(t, s)
		if nSegs != 0 {
			t.Fatalf("expected 0 cached segments after stale cold scan, got %d", nSegs)
		}
	})

	// 4) RAW publication fences reject stale/busy readers; immutable archives
	// remain cacheable across live writer changes. Close rejects both.
	t.Run("stale_cacheSegment_fences", func(t *testing.T) {
		s := windowStore(t)
		mustAppend(t, s, sourced("sess", 1, wsaudit.KindToolResult))
		flush(t, s)
		windowUnload(t, s)
		info := s.sessions["sess"]
		gen := info.gen.Load()
		key := pageSegmentKey{info: info, id: segmentIdentity{dir: "sess", seq: 1, seal: 1}, raw: true}

		s.cacheSegment(key, &pageSegment{bytes: 1024}, gen-1)
		if s.cachedSegment(key) != nil {
			t.Fatal("cacheSegment accepted stale gen")
		}

		end := info.changing()
		s.cacheSegment(key, &pageSegment{bytes: 1024}, info.gen.Load())
		end()
		if s.cachedSegment(key) != nil {
			t.Fatal("cacheSegment published while busy")
		}

		archiveKey := key
		archiveKey.raw, archiveKey.name = false, "a.jsonl.gz"
		end = info.changing()
		s.cacheSegment(archiveKey, &pageSegment{bytes: 1024}, gen-1)
		end()
		if s.cachedSegment(archiveKey) == nil {
			t.Fatal("cacheSegment rejected immutable archive across live writer changes")
		}

		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s.cacheSegment(key, &pageSegment{bytes: 1024}, info.gen.Load())
		s.cacheSegment(archiveKey, &pageSegment{bytes: 1024}, info.gen.Load())
		if s.cachedSegment(key) != nil || s.cachedSegment(archiveKey) != nil {
			t.Fatal("cacheSegment published after Close")
		}
	})
}

func TestRecordSpanCoalescingBoundariesAndDecodeRawSpans(t *testing.T) {
	// 1) Exact gap boundary: 4096 coalesces, 4097 splits.
	gapEntries := []eventIndex{
		{segment: 1, offset: 0, size: 100},
		{segment: 1, offset: 100, size: 100},                     // gap 0
		{segment: 1, offset: 200 + 4096, size: 100},              // gap 4096 -> coalesce
		{segment: 1, offset: 200 + 4096 + 100 + 4097, size: 100}, // gap 4097 -> split
	}
	end, limit := recordSpan(gapEntries, 0)
	if end != 3 || limit != 200+4096+100 {
		t.Fatalf("gap boundary span=(%d,%d) want (3,%d)", end, limit, 200+4096+100)
	}
	end2, limit2 := recordSpan(gapEntries, end)
	if end2 != 4 || limit2 != gapEntries[3].offset+100 {
		t.Fatalf("post-gap span=(%d,%d) want (4,%d)", end2, limit2, gapEntries[3].offset+100)
	}

	// 2) Exact 2 MiB span cap: exactly 2<<20 coalesces, 2<<20 + 1 splits.
	exactSpan := []eventIndex{
		{segment: 1, offset: 0, size: 1 << 20},
		{segment: 1, offset: 1 << 20, size: 1 << 20}, // total == 2 MiB -> coalesce
		{segment: 1, offset: 2 << 20, size: 1},       // total == 2 MiB + 1 -> split
	}
	end, limit = recordSpan(exactSpan, 0)
	if end != 2 || limit != 2<<20 {
		t.Fatalf("2MiB boundary span=(%d,%d) want (2,%d)", end, limit, 2<<20)
	}
	end, limit = recordSpan(exactSpan, 2)
	if end != 3 || limit != (2<<20)+1 {
		t.Fatalf("2MiB+1 tail span=(%d,%d) want (3,%d)", end, limit, (2<<20)+1)
	}

	// 3) Segment change, non-monotonic offset, and single >2MiB record.
	splitCases := []eventIndex{
		{segment: 1, offset: 0, size: 100},
		{segment: 2, offset: 100, size: 100},            // different segment -> split
		{segment: 2, offset: 150, size: 50},             // overlapping/non-monotonic -> split
		{segment: 2, offset: 200, size: (2 << 20) + 64}, // single record > 2 MiB
		{segment: 2, offset: 200 + (2 << 20) + 64, size: 50},
	}
	for i, wantEnd := range []int{1, 2, 3, 4, 5} {
		gotEnd, _ := recordSpan(splitCases, i)
		if gotEnd != wantEnd {
			t.Fatalf("split case start=%d got end=%d want %d", i, gotEnd, wantEnd)
		}
	}

	// 4) Large contiguous run: 5 MiB of 4 KiB records splits into 3 spans each <= 2 MiB.
	const recsPer2MiB = (2 << 20) / 4096
	const totalRecs = recsPer2MiB*2 + 100
	many := make([]eventIndex, totalRecs)
	for i := range many {
		many[i] = eventIndex{segment: 1, offset: int64(i * 4096), size: 4096}
	}
	spans := 0
	for start := 0; start < len(many); {
		next, lim := recordSpan(many, start)
		if next <= start || lim-many[start].offset > 2<<20 {
			t.Fatalf("invalid span start=%d next=%d bytes=%d", start, next, lim-many[start].offset)
		}
		spans++
		start = next
	}
	if spans != 3 {
		t.Fatalf("5MiB run produced %d spans, want 3", spans)
	}

	// 5) decodeRawSpans with unsorted caller indexes coalesces into 1 ReadAt
	// and places every decoded envelope at its original caller slot.
	s := windowStore(t)
	const n = 64
	for i := uint64(1); i <= n; i++ {
		it := sourced("sess", i, wsaudit.KindToolResult)
		it.Out = fmt.Sprintf("span-body-%03d", i)
		mustAppend(t, s, it)
	}
	flush(t, s)

	info := s.sessions["sess"]
	r := info.view.Load()
	r.view.RLock()
	refs := make([]recordRef, len(r.events))
	readers, err := r.borrowReaders(r.events)
	if err != nil {
		r.view.RUnlock()
		t.Fatal(err)
	}
	rd := readers[r.events[0].segment]
	for i, e := range r.events {
		refs[i] = recordRef{entry: e, reader: rd}
	}
	r.view.RUnlock()
	defer rd.release()
	if err := rd.ensure(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Supply indexes in reverse order to test offset sorting + slot preservation.
	indexes := make([]int, n)
	for i := 0; i < n; i++ {
		indexes[i] = n - 1 - i
	}
	origRead := readRecord
	var reads atomic.Int64
	readRecord = func(f *os.File, p []byte, off int64) (int, error) {
		reads.Add(1)
		return origRead(f, p, off)
	}
	t.Cleanup(func() { readRecord = origRead })

	out := make([]wsaudit.Envelope, n)
	if err := decodeRawSpans(context.Background(), refs, indexes, rd, out); err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 1 {
		t.Fatalf("decodeRawSpans readRecord=%d want 1 for %d contiguous records", reads.Load(), n)
	}
	for i := 0; i < n; i++ {
		wantID := fmt.Sprintf("ev-%d", i+1)
		wantOut := fmt.Sprintf("span-body-%03d", i+1)
		if out[i].ID != wantID || out[i].Out != wantOut {
			t.Fatalf("slot %d got (%q,%q) want (%q,%q)", i, out[i].ID, out[i].Out, wantID, wantOut)
		}
	}
}

func TestPagePruneKnownSources(t *testing.T) {
	ctx := context.Background()
	s, first, _ := archiveSeed(t, nil)
	archiveFreeze(t, s, first.id)
	info := s.sessions["sess"]
	seg := archiveEntry(t, s, first.id)

	// Uncached segment is conservatively never pruned.
	if empty, hasEvents := s.knownPageSource(info, seg, EventReadQuery{EventID: "none"}, ""); empty || hasEvents {
		t.Fatalf("uncached knownPageSource=(%v,%v) want (false,false)", empty, hasEvents)
	}
	if !s.knownContextSource(info, seg, map[string]bool{"g:other/call-x": true}, nil) {
		t.Fatal("uncached knownContextSource should conservatively return true")
	}

	// Warm segment metadata via ReadPage.
	p, err := s.ReadPage(ctx, "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 10})
	if err != nil || len(p.Events) != 2 {
		t.Fatalf("warm page=%+v err=%v", p, err)
	}
	archPos := p.Origins[0].Position
	archGen := p.Origins[0].Generation

	// Non-matching query prunes cached segment while still reporting hasEvents=true.
	if empty, hasEvents := s.knownPageSource(info, seg, EventReadQuery{EventID: "does-not-exist"}, ""); !empty || !hasEvents {
		t.Fatalf("non-matching knownPageSource=(%v,%v) want (true,true)", empty, hasEvents)
	}
	// Matching event ID does not prune.
	if empty, hasEvents := s.knownPageSource(info, seg, EventReadQuery{EventID: "ev-1"}, ""); empty || !hasEvents {
		t.Fatalf("matching event knownPageSource=(%v,%v) want (false,true)", empty, hasEvents)
	}
	// Cursor with mismatched CursorPosition prunes; matching CursorPosition does not.
	if empty, _ := s.knownPageSource(info, seg, EventReadQuery{CursorPosition: "a:999:999:0", EventID: "other"}, "ev-1"); !empty {
		t.Fatal("mismatched CursorPosition should allow pruning")
	}
	if empty, _ := s.knownPageSource(info, seg, EventReadQuery{CursorPosition: archPos, EventID: "other"}, "ev-1"); empty {
		t.Fatal("matching CursorPosition must not prune")
	}
	// Context pruning respects scope + call/request membership.
	if s.knownContextSource(info, seg, map[string]bool{"g:" + archGen + "/missing-call": true}, nil) {
		t.Fatal("unrelated call in cached archive should prune")
	}
	// Also verify segment path on disk was not modified.
	if _, err := os.Stat(filepath.Join(s.opts.ArchiveRoot, "sess", seg.archiveName)); err != nil {
		t.Fatal(err)
	}
}
