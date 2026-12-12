package wsauditstore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func pageIODelta(before, after map[string]int64) map[string]int64 {
	keys := []string{
		"file_io_open_file",
		"file_io_read",
		"file_io_close",
		"file_io_stat",
		"file_io_write",
		"file_io_create_temp",
		"file_io_rename",
		"file_io_truncate",
		"file_io_mkdir",
		"file_io_remove",
		"file_io_total",
	}
	out := make(map[string]int64, len(keys))
	for _, k := range keys {
		out[k] = after[k] - before[k]
	}
	return out
}

func assertNoPageWrites(t *testing.T, d map[string]int64) {
	t.Helper()
	for _, k := range []string{"file_io_write", "file_io_create_temp", "file_io_rename", "file_io_truncate", "file_io_mkdir", "file_io_remove"} {
		if d[k] != 0 {
			t.Fatalf("read path unexpectedly performed %s=%d", k, d[k])
		}
	}
}

// seedMultiArchiveAndResidentRing builds a realistic session with 3 frozen
// gzip archive segments plus a resident RAW ring, including tool call/result
// pairs and request chains spanning both archived and resident segments.
func seedMultiArchiveAndResidentRing(t *testing.T) (*Store, string, time.Time) {
	t.Helper()
	s := windowStore(t)
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	body := strings.Repeat("realistic-audit-payload-line-", 64)

	var seq uint64
	appendEv := func(kind wsaudit.Kind, callID, parentID, reqID, reqPrev string, ctxTokens int64) string {
		seq++
		it := sourced("sess", seq, kind)
		it.At = base.Add(time.Duration(seq) * time.Second)
		it.CallID = callID
		it.ParentID = parentID
		it.Out = fmt.Sprintf("body-%d %s", seq, body)
		if reqID != "" || reqPrev != "" {
			it.Meta = map[string]any{
				wsaudit.MetaRequest: map[string]any{
					"id":      reqID,
					"prev_id": reqPrev,
					"ctx":     ctxTokens,
				},
			}
		}
		mustAppend(t, s, it)
		return it.ID
	}

	// Segment 1 (will be frozen): 8 events with call-1 pair and req-1->req-2.
	appendEv(wsaudit.KindUser, "", "", "req-1", "", 1000)
	appendEv(wsaudit.KindToolCall, "call-1", "", "", "", 0)
	appendEv(wsaudit.KindToolResult, "call-1", "", "", "", 0)
	appendEv(wsaudit.KindAssistantText, "", "", "req-2", "req-1", 1500)
	for i := 0; i < 4; i++ {
		appendEv(wsaudit.KindHook, "", "", "", "", 0)
	}

	// Segment 2 (will be frozen): starts with compaction cut, 8 events.
	appendEv(wsaudit.KindCompaction, "", "", "", "", 0)
	appendEv(wsaudit.KindToolCall, "call-2", "", "req-3", "req-2", 2000)
	appendEv(wsaudit.KindToolResult, "call-2", "", "", "", 0)
	appendEv(wsaudit.KindToolCall, "call-cross", "", "", "", 0)
	for i := 0; i < 4; i++ {
		appendEv(wsaudit.KindAssistantText, "", "", "", "", 0)
	}

	// Segment 3 (will be frozen): starts with compaction cut, 8 events including
	// result for call-cross and request req-4 chained from req-3.
	appendEv(wsaudit.KindCompaction, "", "", "", "", 0)
	appendEv(wsaudit.KindToolResult, "call-cross", "", "req-4", "req-3", 2500)
	appendEv(wsaudit.KindToolCall, "call-3", "", "", "", 0)
	appendEv(wsaudit.KindToolResult, "call-3", "", "", "", 0)
	for i := 0; i < 4; i++ {
		appendEv(wsaudit.KindHook, "", "", "", "", 0)
	}

	// Segment 4 (stays resident RAW): starts with compaction cut, 10 events
	// including a tool call/result pair and request chain into resident RAW.
	appendEv(wsaudit.KindCompaction, "", "", "", "", 0)
	appendEv(wsaudit.KindUser, "", "", "req-5", "req-4", 3000)
	appendEv(wsaudit.KindToolCall, "call-raw-1", "", "", "", 0)
	appendEv(wsaudit.KindToolResult, "call-raw-1", "", "", "", 0)
	appendEv(wsaudit.KindAssistantText, "", "", "req-6", "req-5", 3400)
	for i := 0; i < 4; i++ {
		appendEv(wsaudit.KindHook, "", "", "", "", 0)
	}
	latestID := appendEv(wsaudit.KindAssistantText, "", "", "", "", 0)
	flush(t, s)

	entries, _ := s.segments.snapshot("sess")
	frozen := 0
	for _, seg := range entries {
		if seg.raw && seg.sealed && seg.id.seq <= 3 {
			archiveFreeze(t, s, seg.id)
			frozen++
		}
	}
	if frozen != 3 {
		t.Fatalf("froze %d segments, want 3 (entries=%+v)", frozen, entries)
	}
	return s, latestID, base
}

func TestReadPageWarmArchiveAndResidentZeroGzipIO(t *testing.T) {
	s, latestID, _ := seedMultiArchiveAndResidentRing(t)
	ctx := context.Background()
	gzCalls := windowGzipCounter(t, s)

	// 1) Repeated After(latest) polling with IncludeArchived+WithContext.
	afterLatest := EventReadQuery{
		IncludeArchived: true,
		WithContext:     true,
		After:           latestID,
		MaxRecords:      50,
	}
	gzCalls.Store(0)
	beforeWarm := wsstate.FileIOCounters()
	warmPage, err := s.ReadPage(ctx, "sess", afterLatest)
	warmIO := pageIODelta(beforeWarm, wsstate.FileIOCounters())
	warmGzip := gzCalls.Load()
	if err != nil || !warmPage.CursorFound || len(warmPage.Events) != 0 {
		t.Fatalf("warm after-latest page=%+v err=%v", warmPage, err)
	}
	assertNoPageWrites(t, warmIO)
	t.Logf("after-latest cold warm: gzip_opens=%d open=%d read=%d close=%d total=%d",
		warmGzip, warmIO["file_io_open_file"], warmIO["file_io_read"], warmIO["file_io_close"], warmIO["file_io_total"])

	const pollRepeats = 10
	gzCalls.Store(0)
	beforePolls := wsstate.FileIOCounters()
	for i := 0; i < pollRepeats; i++ {
		got, err := s.ReadPage(ctx, "sess", afterLatest)
		if err != nil || !got.CursorFound || len(got.Events) != 0 || got.InventoryRevision != warmPage.InventoryRevision {
			t.Fatalf("poll %d page=%+v err=%v", i, got, err)
		}
	}
	pollIO := pageIODelta(beforePolls, wsstate.FileIOCounters())
	pollGzip := gzCalls.Load()
	t.Logf("after-latest %dx warm polls: gzip_opens=%d open=%d read=%d close=%d total=%d",
		pollRepeats, pollGzip, pollIO["file_io_open_file"], pollIO["file_io_read"], pollIO["file_io_close"], pollIO["file_io_total"])
	assertNoPageWrites(t, pollIO)
	if pollGzip != 0 || pollIO["file_io_read"] != 0 || pollIO["file_io_open_file"] != 0 || pollIO["file_io_total"] != 0 {
		t.Errorf("warm after-latest polls touched disk: gzip_opens=%d open=%d read=%d total=%d",
			pollGzip, pollIO["file_io_open_file"], pollIO["file_io_read"], pollIO["file_io_total"])
	}

	// 2) Identical page spanning archived + resident segments.
	spanQuery := EventReadQuery{
		IncludeArchived: true,
		MaxRecords:      16,
	}
	gzCalls.Store(0)
	beforeSpanWarm := wsstate.FileIOCounters()
	spanFirst, err := s.ReadPage(ctx, "sess", spanQuery)
	spanWarmIO := pageIODelta(beforeSpanWarm, wsstate.FileIOCounters())
	spanWarmGzip := gzCalls.Load()
	if err != nil || !spanFirst.CursorFound || len(spanFirst.Events) != 16 || spanFirst.End {
		t.Fatalf("span warm page=%+v err=%v", spanFirst, err)
	}
	if !spanFirst.Origins[0].Archived || spanFirst.Origins[len(spanFirst.Origins)-1].Archived {
		t.Fatalf("expected page to span archive->resident, origins=%+v", spanFirst.Origins)
	}
	t.Logf("identical-page cold fill (archive+raw): gzip_opens=%d open=%d read=%d total=%d",
		spanWarmGzip, spanWarmIO["file_io_open_file"], spanWarmIO["file_io_read"], spanWarmIO["file_io_total"])

	const pageRepeats = 5
	gzCalls.Store(0)
	beforeSpanRep := wsstate.FileIOCounters()
	for i := 0; i < pageRepeats; i++ {
		got, err := s.ReadPage(ctx, "sess", spanQuery)
		if err != nil || !reflect.DeepEqual(got, spanFirst) {
			t.Fatalf("repeat %d mismatch: err=%v", i, err)
		}
	}
	spanRepIO := pageIODelta(beforeSpanRep, wsstate.FileIOCounters())
	spanRepGzip := gzCalls.Load()
	t.Logf("identical-page %dx warm repeats: gzip_opens=%d open=%d read=%d close=%d total=%d",
		pageRepeats, spanRepGzip, spanRepIO["file_io_open_file"], spanRepIO["file_io_read"], spanRepIO["file_io_close"], spanRepIO["file_io_total"])
	assertNoPageWrites(t, spanRepIO)
	if spanRepGzip != 0 || spanRepIO["file_io_read"] != 0 || spanRepIO["file_io_open_file"] != 0 || spanRepIO["file_io_total"] != 0 {
		t.Errorf("warm identical pages touched disk: gzip_opens=%d open=%d read=%d total=%d",
			spanRepGzip, spanRepIO["file_io_open_file"], spanRepIO["file_io_read"], spanRepIO["file_io_total"])
	}

	// 3) Context query (WithContext: true) on archived + resident events.
	ctxQuery := EventReadQuery{
		IncludeArchived: true,
		WithContext:     true,
		CallID:          "call-cross",
		MaxRecords:      10,
	}
	gzCalls.Store(0)
	beforeCtxWarm := wsstate.FileIOCounters()
	ctxFirst, err := s.ReadPage(ctx, "sess", ctxQuery)
	ctxWarmIO := pageIODelta(beforeCtxWarm, wsstate.FileIOCounters())
	ctxWarmGzip := gzCalls.Load()
	if err != nil || len(ctxFirst.Events) != 2 || len(ctxFirst.Context) == 0 || len(ctxFirst.Context) != len(ctxFirst.ContextOrigins) {
		t.Fatalf("context query warm page=%+v err=%v", ctxFirst, err)
	}
	t.Logf("context-query cold fill (archives already warm): gzip_opens=%d open=%d read=%d total=%d",
		ctxWarmGzip, ctxWarmIO["file_io_open_file"], ctxWarmIO["file_io_read"], ctxWarmIO["file_io_total"])

	gzCalls.Store(0)
	beforeCtxRep := wsstate.FileIOCounters()
	for i := 0; i < pageRepeats; i++ {
		got, err := s.ReadPage(ctx, "sess", ctxQuery)
		if err != nil || !reflect.DeepEqual(got, ctxFirst) {
			t.Fatalf("context repeat %d mismatch: err=%v", i, err)
		}
	}
	ctxRepIO := pageIODelta(beforeCtxRep, wsstate.FileIOCounters())
	ctxRepGzip := gzCalls.Load()
	t.Logf("context-query %dx warm repeats: gzip_opens=%d open=%d read=%d total=%d",
		pageRepeats, ctxRepGzip, ctxRepIO["file_io_open_file"], ctxRepIO["file_io_read"], ctxRepIO["file_io_total"])
	if ctxRepGzip != 0 || ctxRepIO["file_io_read"] != 0 || ctxRepIO["file_io_open_file"] != 0 || ctxRepIO["file_io_total"] != 0 {
		t.Errorf("warm context query touched disk: gzip_opens=%d open=%d read=%d total=%d",
			ctxRepGzip, ctxRepIO["file_io_open_file"], ctxRepIO["file_io_read"], ctxRepIO["file_io_total"])
	}

	// Unseen context query selecting only resident RAW events must still open
	// zero archive gzip streams once segment metadata is warm.
	rawCtxQuery := EventReadQuery{
		IncludeArchived: true,
		WithContext:     true,
		CallID:          "call-raw-1",
		MaxRecords:      10,
	}
	gzCalls.Store(0)
	rawCtxPage, err := s.ReadPage(ctx, "sess", rawCtxQuery)
	rawCtxGzip := gzCalls.Load()
	if err != nil || len(rawCtxPage.Events) != 2 || len(rawCtxPage.Context) == 0 {
		t.Fatalf("raw context page=%+v err=%v", rawCtxPage, err)
	}
	t.Logf("unseen raw-only context query after archive warm: gzip_opens=%d", rawCtxGzip)
	if rawCtxGzip != 0 {
		t.Errorf("unseen raw context query opened %d gzip streams, want 0", rawCtxGzip)
	}

	// 4) Appending to the resident ring invalidates the page cache, but
	// advancing After tail polls still open 0 archive gzip streams.
	next := sourced("sess", 100, wsaudit.KindAssistantText)
	next.Out = "live-tail-appended"
	mustAppend(t, s, next)
	flush(t, s)

	gzCalls.Store(0)
	tailPage, err := s.ReadPage(ctx, "sess", afterLatest)
	tailGzip := gzCalls.Load()
	if err != nil || !tailPage.CursorFound || !reflect.DeepEqual(windowIDs(tailPage.Events), []string{next.ID}) {
		t.Fatalf("tail after append page=%+v err=%v", tailPage, err)
	}
	t.Logf("after-append tail catchup (IncludeArchived+WithContext): gzip_opens=%d", tailGzip)
	if tailGzip != 0 {
		t.Errorf("after-append tail poll opened %d gzip streams, want 0", tailGzip)
	}

	afterNewLatest := EventReadQuery{
		IncludeArchived: true,
		WithContext:     true,
		After:           next.ID,
		MaxRecords:      50,
	}
	gzCalls.Store(0)
	emptyFirst, err := s.ReadPage(ctx, "sess", afterNewLatest)
	if err != nil || !emptyFirst.CursorFound || len(emptyFirst.Events) != 0 {
		t.Fatalf("new after-latest first=%+v err=%v", emptyFirst, err)
	}
	if gzCalls.Load() != 0 {
		t.Errorf("new after-latest opened %d gzip streams, want 0", gzCalls.Load())
	}
	beforeEmptyRep := wsstate.FileIOCounters()
	for i := 0; i < 5; i++ {
		got, err := s.ReadPage(ctx, "sess", afterNewLatest)
		if err != nil || !got.CursorFound || len(got.Events) != 0 {
			t.Fatalf("new after-latest repeat %d=%+v err=%v", i, got, err)
		}
	}
	emptyRepIO := pageIODelta(beforeEmptyRep, wsstate.FileIOCounters())
	if gzCalls.Load() != 0 || emptyRepIO["file_io_read"] != 0 || emptyRepIO["file_io_open_file"] != 0 || emptyRepIO["file_io_total"] != 0 {
		t.Errorf("warm new after-latest touched disk: gzip=%d io=%+v", gzCalls.Load(), emptyRepIO)
	}
}

func TestReadPageRawDecodeCoalescesTrackedReads(t *testing.T) {
	s := windowStore(t)
	ctx := context.Background()
	const count = 200
	body := strings.Repeat("x", 300)
	wantIDs := make([]string, 0, count)
	for i := uint64(1); i <= count; i++ {
		it := sourced("sess", i, wsaudit.KindToolResult)
		it.Out = fmt.Sprintf("rec-%d-%s", i, body)
		mustAppend(t, s, it)
		wantIDs = append(wantIDs, it.ID)
	}
	flush(t, s)

	origRead := readRecord
	var readCalls atomic.Int64
	readRecord = func(f *os.File, p []byte, off int64) (int, error) {
		readCalls.Add(1)
		return origRead(f, p, off)
	}
	t.Cleanup(func() { readRecord = origRead })

	// Resident ring: 200 contiguous records (~100 KiB total) coalesce into 1 ReadAt.
	readCalls.Store(0)
	before := wsstate.FileIOCounters()
	p, err := s.ReadPage(ctx, "sess", EventReadQuery{MaxRecords: count})
	ioDelta := pageIODelta(before, wsstate.FileIOCounters())
	reads := readCalls.Load()
	t.Logf("resident ReadPage %d contiguous RAW records: readRecord=%d file_io_read=%d file_io_total=%d (uncoalesced=%d)",
		count, reads, ioDelta["file_io_read"], ioDelta["file_io_total"], count)
	if err != nil || !reflect.DeepEqual(windowIDs(p.Events), wantIDs) {
		t.Fatalf("resident page len=%d err=%v", len(p.Events), err)
	}
	if reads > 2 || ioDelta["file_io_read"] > 2 {
		t.Errorf("resident RAW decode did not coalesce: readRecord=%d file_io_read=%d want <=2", reads, ioDelta["file_io_read"])
	}

	// Unloaded/cold RAW ring: ReadPage decodes 200 contiguous records with coalesced ReadAt.
	windowUnload(t, s)
	readCalls.Store(0)
	beforeCold := wsstate.FileIOCounters()
	coldPage, err := s.ReadPage(ctx, "sess", EventReadQuery{MaxRecords: count})
	coldIO := pageIODelta(beforeCold, wsstate.FileIOCounters())
	coldReads := readCalls.Load()
	t.Logf("cold ReadPage %d contiguous RAW records: decode_readRecord=%d file_io_read=%d file_io_open_file=%d (uncoalesced_decode=%d)",
		count, coldReads, coldIO["file_io_read"], coldIO["file_io_open_file"], count)
	if err != nil || !reflect.DeepEqual(windowIDs(coldPage.Events), wantIDs) {
		t.Fatalf("cold page len=%d err=%v", len(coldPage.Events), err)
	}
	if coldReads > 2 {
		t.Errorf("cold RAW decode did not coalesce: readRecord=%d want <=2", coldReads)
	}

	// Different query on the same unloaded ring still coalesces decode into <=2 ReadAt.
	readCalls.Store(0)
	beforeSub := wsstate.FileIOCounters()
	subPage, err := s.ReadPage(ctx, "sess", EventReadQuery{After: "ev-50", MaxRecords: 100})
	subIO := pageIODelta(beforeSub, wsstate.FileIOCounters())
	subReads := readCalls.Load()
	t.Logf("cold ReadPage 100-record slice after warm metadata: decode_readRecord=%d file_io_read=%d file_io_open_file=%d",
		subReads, subIO["file_io_read"], subIO["file_io_open_file"])
	if err != nil || !reflect.DeepEqual(windowIDs(subPage.Events), wantIDs[50:150]) {
		t.Fatalf("cold slice page len=%d err=%v", len(subPage.Events), err)
	}
	if subReads > 2 {
		t.Errorf("cold slice RAW decode did not coalesce: readRecord=%d want <=2", subReads)
	}

	// Gap > 4 KiB splits spans cleanly while <= 4 KiB gaps coalesce.
	sGap := windowStore(t)
	for i := uint64(1); i <= 10; i++ {
		it := sourced("sess", i, wsaudit.KindToolResult)
		it.Out = fmt.Sprintf("small-%d", i)
		mustAppend(t, sGap, it)
	}
	// Small skipped hook (< 4 KiB) between ev-10 and ev-12 should still coalesce.
	smallSkip := sourced("sess", 11, wsaudit.KindHook)
	smallSkip.Out = strings.Repeat("s", 512)
	mustAppend(t, sGap, smallSkip)
	for i := uint64(12); i <= 20; i++ {
		it := sourced("sess", i, wsaudit.KindToolResult)
		it.Out = fmt.Sprintf("mid-%d", i)
		mustAppend(t, sGap, it)
	}
	// Large skipped hook (> 4 KiB) between ev-20 and ev-22 must split into a second span.
	largeSkip := sourced("sess", 21, wsaudit.KindHook)
	largeSkip.Out = strings.Repeat("L", 8192)
	mustAppend(t, sGap, largeSkip)
	for i := uint64(22); i <= 30; i++ {
		it := sourced("sess", i, wsaudit.KindToolResult)
		it.Out = fmt.Sprintf("tail-%d", i)
		mustAppend(t, sGap, it)
	}
	flush(t, sGap)

	readCalls.Store(0)
	gapPage, err := sGap.ReadPage(ctx, "sess", EventReadQuery{
		Kinds:      []wsaudit.Kind{wsaudit.KindToolResult},
		MaxRecords: 50,
	})
	if err != nil || len(gapPage.Events) != 28 {
		t.Fatalf("gap page len=%d err=%v", len(gapPage.Events), err)
	}
	if got := readCalls.Load(); got != 2 {
		t.Errorf("gap coalescing readRecord=%d want 2 (1 before 8KiB skip + 1 after)", got)
	}
}

func TestReadPageInvalidatesOnAppendFreezeDeleteAndReload(t *testing.T) {
	ctx := context.Background()
	s, first, _ := archiveSeed(t, nil)

	qAll := EventReadQuery{IncludeArchived: true, MaxRecords: 10}
	qRaw := EventReadQuery{IncludeArchived: false, MaxRecords: 10}

	// Warm both queries before mutations.
	p0, err := s.ReadPage(ctx, "sess", qAll)
	if err != nil || !reflect.DeepEqual(windowIDs(p0.Events), []string{"ev-1", "ev-2"}) || p0.Origins[0].Archived {
		t.Fatalf("initial all=%+v err=%v", p0, err)
	}
	r0, err := s.ReadPage(ctx, "sess", qRaw)
	if err != nil || r0.ArchivedOmitted != 0 || !reflect.DeepEqual(windowIDs(r0.Events), []string{"ev-1", "ev-2"}) {
		t.Fatalf("initial raw=%+v err=%v", r0, err)
	}

	// 1) Append invalidates cached pages immediately.
	mustAppend(t, s, sourced("sess", 3, wsaudit.KindToolResult))
	flush(t, s)
	p1, err := s.ReadPage(ctx, "sess", qAll)
	if err != nil || !reflect.DeepEqual(windowIDs(p1.Events), []string{"ev-1", "ev-2", "ev-3"}) {
		t.Fatalf("after append=%+v err=%v", p1, err)
	}

	// 2) Freeze invalidates cached pages and flips provenance/omitted counts.
	archiveFreeze(t, s, first.id)
	p2, err := s.ReadPage(ctx, "sess", qAll)
	if err != nil || !reflect.DeepEqual(windowIDs(p2.Events), []string{"ev-1", "ev-2", "ev-3"}) || !p2.Origins[0].Archived || p2.Origins[1].Archived {
		t.Fatalf("after freeze all=%+v err=%v", p2, err)
	}
	if p2.InventoryRevision == p1.InventoryRevision {
		t.Fatalf("expected InventoryRevision bump on freeze: %d", p2.InventoryRevision)
	}
	r2, err := s.ReadPage(ctx, "sess", qRaw)
	if err != nil || r2.ArchivedOmitted != 1 || !reflect.DeepEqual(windowIDs(r2.Events), []string{"ev-2", "ev-3"}) {
		t.Fatalf("after freeze raw=%+v err=%v", r2, err)
	}

	// 3) Unload + cold read + reload preserves freshness across ring reload.
	windowUnload(t, s)
	pCold, err := s.ReadPage(ctx, "sess", qAll)
	if err != nil || !reflect.DeepEqual(windowIDs(pCold.Events), []string{"ev-1", "ev-2", "ev-3"}) || !pCold.Origins[0].Archived {
		t.Fatalf("after unload=%+v err=%v", pCold, err)
	}
	loaded(t, s, "sess")
	mustAppend(t, s, sourced("sess", 4, wsaudit.KindToolResult))
	flush(t, s)
	pReload, err := s.ReadPage(ctx, "sess", qAll)
	if err != nil || !reflect.DeepEqual(windowIDs(pReload.Events), []string{"ev-1", "ev-2", "ev-3", "ev-4"}) {
		t.Fatalf("after reload+append=%+v err=%v", pReload, err)
	}

	// 4) Close + reopen from disk serves fresh persisted state.
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	pReopen, err := reopened.ReadPage(ctx, "sess", qAll)
	if err != nil || !reflect.DeepEqual(windowIDs(pReopen.Events), []string{"ev-1", "ev-2", "ev-3", "ev-4"}) || !pReopen.Origins[0].Archived {
		t.Fatalf("after reopen=%+v err=%v", pReopen, err)
	}

	// 5) DeleteSession invalidates cached pages; recreating the same session ID
	// never observes stale pre-delete pages.
	if err := reopened.DeleteSession(ctx, "sess"); err != nil {
		t.Fatal(err)
	}
	pDel, err := reopened.ReadPage(ctx, "sess", qAll)
	if err != nil || len(pDel.Events) != 0 || !pDel.End || !pDel.CursorFound || pDel.ArchivedOmitted != 0 {
		t.Fatalf("after delete=%+v err=%v", pDel, err)
	}
	fresh := sourced("sess", 1, wsaudit.KindUser)
	fresh.ID = "fresh-1"
	mustAppend(t, reopened, fresh)
	flush(t, reopened)
	pFresh, err := reopened.ReadPage(ctx, "sess", qAll)
	if err != nil || !reflect.DeepEqual(windowIDs(pFresh.Events), []string{"fresh-1"}) || pFresh.Origins[0].Archived {
		t.Fatalf("after recreate=%+v err=%v", pFresh, err)
	}
}

func TestReadPageCacheKeysAllQueryParameters(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	// Build archived generation 1 with a reusable ID "dup-id", then delete RAW
	// and recreate generation 2 with the same ID "dup-id" so CursorPosition and
	// EventPosition genuinely select different events.
	root := tempRoot(t)
	s1, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	e1 := sourced("sess", 1, wsaudit.KindToolCall)
	e1.ID = "dup-id"
	e1.CallID = "call-arch"
	e1.At = base.Add(1 * time.Minute)
	e1.Out = "archived-dup"
	mustAppend(t, s1, e1)
	e2 := sourced("sess", 2, wsaudit.KindToolResult)
	e2.ID = "arch-res"
	e2.CallID = "call-arch"
	e2.At = base.Add(2 * time.Minute)
	e2.Out = "archived-result"
	mustAppend(t, s1, e2)
	e3 := sourced("sess", 3, wsaudit.KindCompaction)
	e3.ID = "arch-cut"
	e3.At = base.Add(3 * time.Minute)
	mustAppend(t, s1, e3)
	flush(t, s1)
	entries, _ := s1.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.raw && seg.id.seq == 1 {
			archiveFreeze(t, s1, seg.id)
		}
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "sess")); err != nil {
		t.Fatal(err)
	}

	s, _ := openTest(t, root, func(o *Options) { o.IdleCheckInterval = -1 })
	r1 := sourced("sess", 1, wsaudit.KindToolCall)
	r1.ID = "dup-id"
	r1.CallID = "call-raw"
	r1.At = base.Add(10 * time.Minute)
	r1.Out = "raw-dup"
	mustAppend(t, s, r1)
	r2 := sourced("sess", 2, wsaudit.KindToolResult)
	r2.ID = "raw-res"
	r2.CallID = "call-raw"
	r2.At = base.Add(11 * time.Minute)
	r2.Out = "raw-result"
	mustAppend(t, s, r2)
	r3 := sourced("sess", 3, wsaudit.KindHook)
	r3.ID = "raw-hook"
	r3.At = base.Add(12 * time.Minute)
	r3.Out = strings.Repeat("h", 400)
	mustAppend(t, s, r3)
	flush(t, s)

	// Discover exact revision-bound positions for both "dup-id" events.
	full, err := s.ReadPage(ctx, "sess", EventReadQuery{IncludeArchived: true, MaxRecords: 10})
	if err != nil || len(full.Events) != 5 {
		t.Fatalf("full=%+v err=%v", full, err)
	}
	archDupPos := full.Origins[0].Position
	rawDupPos := full.Origins[2].Position
	if archDupPos == "" || rawDupPos == "" || archDupPos == rawDupPos {
		t.Fatalf("positions not distinct: arch=%q raw=%q", archDupPos, rawDupPos)
	}

	t2 := base.Add(2 * time.Minute)
	t10 := base.Add(10 * time.Minute)
	t11 := base.Add(11 * time.Minute)
	t12 := base.Add(12 * time.Minute)
	year10000 := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		name    string
		q       EventReadQuery
		wantIDs []string
		wantCtx int
		check   func(t *testing.T, p EventPage)
	}{
		{
			name:    "IncludeArchived=false",
			q:       EventReadQuery{IncludeArchived: false, MaxRecords: 10},
			wantIDs: []string{"dup-id", "raw-res", "raw-hook"},
		},
		{
			name:    "IncludeArchived=true",
			q:       EventReadQuery{IncludeArchived: true, MaxRecords: 10},
			wantIDs: []string{"dup-id", "arch-res", "dup-id", "raw-res", "raw-hook"},
		},
		{
			name:    "WithContext=false",
			q:       EventReadQuery{IncludeArchived: true, EventID: "dup-id", EventPosition: rawDupPos, WithContext: false, MaxRecords: 10},
			wantIDs: []string{"dup-id"},
			wantCtx: 0,
		},
		{
			name:    "WithContext=true",
			q:       EventReadQuery{IncludeArchived: true, EventID: "dup-id", EventPosition: rawDupPos, WithContext: true, MaxRecords: 10},
			wantIDs: []string{"dup-id"},
			wantCtx: 2, // raw call + raw result in same generation scope
		},
		{
			name:    "EventPosition=archived",
			q:       EventReadQuery{IncludeArchived: true, EventID: "dup-id", EventPosition: archDupPos, MaxRecords: 10},
			wantIDs: []string{"dup-id"},
			check: func(t *testing.T, p EventPage) {
				if p.Events[0].Out != "archived-dup" || !p.Origins[0].Archived {
					t.Fatalf("expected archived dup-id, got %+v", p)
				}
			},
		},
		{
			name:    "EventPosition=raw",
			q:       EventReadQuery{IncludeArchived: true, EventID: "dup-id", EventPosition: rawDupPos, MaxRecords: 10},
			wantIDs: []string{"dup-id"},
			check: func(t *testing.T, p EventPage) {
				if p.Events[0].Out != "raw-dup" || p.Origins[0].Archived {
					t.Fatalf("expected raw dup-id, got %+v", p)
				}
			},
		},
		{
			name:    "After=dup-id prefers RAW",
			q:       EventReadQuery{IncludeArchived: true, After: "dup-id", MaxRecords: 10},
			wantIDs: []string{"raw-res", "raw-hook"},
			check: func(t *testing.T, p EventPage) {
				if p.End {
					t.Fatal("skipped archives must keep ascending End false")
				}
			},
		},
		{
			name:    "CursorPosition=archived with After=dup-id",
			q:       EventReadQuery{IncludeArchived: true, After: "dup-id", CursorPosition: archDupPos, MaxRecords: 2},
			wantIDs: []string{"arch-res", "dup-id"},
		},
		{
			name:    "CursorPosition=raw with After=dup-id",
			q:       EventReadQuery{IncludeArchived: true, After: "dup-id", CursorPosition: rawDupPos, MaxRecords: 2},
			wantIDs: []string{"raw-res", "raw-hook"},
		},
		{
			name:    "CursorPosition=archived with Before=dup-id",
			q:       EventReadQuery{IncludeArchived: true, Before: "dup-id", CursorPosition: archDupPos, MaxRecords: 10},
			wantIDs: []string{},
		},
		{
			name:    "CursorPosition=raw with Before=dup-id",
			q:       EventReadQuery{IncludeArchived: true, Before: "dup-id", CursorPosition: rawDupPos, MaxRecords: 10},
			wantIDs: []string{"dup-id", "arch-res"},
		},
		{
			name:    "Before=raw-hook",
			q:       EventReadQuery{IncludeArchived: true, Before: "raw-hook", MaxRecords: 2},
			wantIDs: []string{"dup-id", "raw-res"},
		},
		{
			name:    "After=arch-res",
			q:       EventReadQuery{IncludeArchived: true, After: "arch-res", MaxRecords: 2},
			wantIDs: []string{"dup-id", "raw-res"},
		},
		{
			name:    "CallID=call-arch",
			q:       EventReadQuery{IncludeArchived: true, CallID: "call-arch", MaxRecords: 10},
			wantIDs: []string{"dup-id", "arch-res"},
		},
		{
			name:    "CallID=call-raw",
			q:       EventReadQuery{IncludeArchived: true, CallID: "call-raw", MaxRecords: 10},
			wantIDs: []string{"dup-id", "raw-res"},
		},
		{
			name:    "Kinds=ToolCall",
			q:       EventReadQuery{IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindToolCall}, MaxRecords: 10},
			wantIDs: []string{"dup-id", "dup-id"},
		},
		{
			name:    "Kinds=ToolResult",
			q:       EventReadQuery{IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindToolResult}, MaxRecords: 10},
			wantIDs: []string{"arch-res", "raw-res"},
		},
		{
			name:    "Kinds=Hook",
			q:       EventReadQuery{IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindHook}, MaxRecords: 10},
			wantIDs: []string{"raw-hook"},
		},
		{
			name:    "Since=t2",
			q:       EventReadQuery{IncludeArchived: true, Since: &t2, MaxRecords: 10},
			wantIDs: []string{"arch-res", "dup-id", "raw-res", "raw-hook"},
		},
		{
			name:    "Since=t10",
			q:       EventReadQuery{IncludeArchived: true, Since: &t10, MaxRecords: 10},
			wantIDs: []string{"dup-id", "raw-res", "raw-hook"},
		},
		{
			name:    "Until=t10",
			q:       EventReadQuery{IncludeArchived: true, Until: &t10, MaxRecords: 10},
			wantIDs: []string{"dup-id", "arch-res"},
		},
		{
			name:    "Since=t10 Until=t12",
			q:       EventReadQuery{IncludeArchived: true, Since: &t10, Until: &t12, MaxRecords: 10},
			wantIDs: []string{"dup-id", "raw-res"},
		},
		{
			name:    "Since=t11 Until=t12",
			q:       EventReadQuery{IncludeArchived: true, Since: &t11, Until: &t12, MaxRecords: 10},
			wantIDs: []string{"raw-res"},
		},
		{
			name:    "Since=Year10000 (unmarshalable key, empty)",
			q:       EventReadQuery{IncludeArchived: true, Since: &year10000, MaxRecords: 10},
			wantIDs: []string{},
		},
		{
			name:    "Until=Year10000 (unmarshalable key, all)",
			q:       EventReadQuery{IncludeArchived: true, Until: &year10000, MaxRecords: 10},
			wantIDs: []string{"dup-id", "arch-res", "dup-id", "raw-res", "raw-hook"},
		},
		{
			name:    "MaxRecords=1",
			q:       EventReadQuery{IncludeArchived: true, MaxRecords: 1},
			wantIDs: []string{"raw-hook"},
		},
		{
			name:    "MaxRecords=2",
			q:       EventReadQuery{IncludeArchived: true, MaxRecords: 2},
			wantIDs: []string{"raw-res", "raw-hook"},
		},
		{
			name:    "MaxBytes=1 (too small for newest)",
			q:       EventReadQuery{IncludeArchived: true, MaxRecords: 10, MaxBytes: 1},
			wantIDs: []string{},
		},
		{
			name:    "MaxBytes=10000 (fits all)",
			q:       EventReadQuery{IncludeArchived: true, MaxRecords: 10, MaxBytes: 10000},
			wantIDs: []string{"dup-id", "arch-res", "dup-id", "raw-res", "raw-hook"},
		},
	}

	// Pass 1 warms every distinct query key; Pass 2 re-reads every key to ensure
	// cached results never alias or overwrite one another.
	for pass := 1; pass <= 2; pass++ {
		for _, tc := range cases {
			p, err := s.ReadPage(ctx, "sess", tc.q)
			if err != nil {
				t.Fatalf("pass %d %s: err=%v", pass, tc.name, err)
			}
			if got := windowIDs(p.Events); !reflect.DeepEqual(got, tc.wantIDs) {
				t.Fatalf("pass %d %s: ids=%v want %v", pass, tc.name, got, tc.wantIDs)
			}
			if tc.wantCtx > 0 && len(p.Context) != tc.wantCtx {
				t.Fatalf("pass %d %s: context len=%d want %d", pass, tc.name, len(p.Context), tc.wantCtx)
			}
			if tc.name == "WithContext=false" && len(p.Context) != 0 {
				t.Fatalf("pass %d %s: unexpected context=%+v", pass, tc.name, p.Context)
			}
			if tc.check != nil {
				tc.check(t, p)
			}
		}
	}
}

func TestReadPageCacheCloneIsolation(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.IdleCheckInterval = -1
		o.Limits = DefaultLimits()
		o.Limits.BodyBytes = 4096
	})

	// Populate nested Meta, request context, redactions, Seen/StoredTrunc, and
	// paired tool call/result so both View and Context/ContextOrigins are filled.
	seenIn := 4
	seenOut := 10
	call := sourced("sess", 1, wsaudit.KindToolCall)
	call.CallID = "call-iso"
	call.In = "input-payload"
	call.Out = "prefix-0123456789 token=sk-1234567890abcdef1234567890abcdef\n" + strings.Repeat("payload line\n", int(s.limits.BodyBytes)/10+16)
	call.Seen = &wsaudit.SeenBounds{In: &seenIn, Out: &seenOut}
	call.Meta = map[string]any{
		"nested": map[string]any{"k": "orig"},
		"list":   []any{"a", map[string]any{"n": float64(7)}},
		wsaudit.MetaRequest: map[string]any{
			"id":  "req-iso-1",
			"ctx": 512,
		},
	}
	mustAppend(t, s, call)

	res := sourced("sess", 2, wsaudit.KindToolResult)
	res.CallID = "call-iso"
	res.Meta = map[string]any{
		wsaudit.MetaRequest: map[string]any{
			"id":      "req-iso-2",
			"prev_id": "req-iso-1",
			"ctx":     768,
		},
	}
	mustAppend(t, s, res)
	flush(t, s)

	q := EventReadQuery{WithContext: true, MaxRecords: 10}
	p1, err := s.ReadPage(ctx, "sess", q)
	if err != nil || len(p1.Events) != 2 || len(p1.Origins) != 2 || len(p1.Context) < 2 || len(p1.ContextOrigins) != len(p1.Context) {
		t.Fatalf("p1=%+v err=%v", p1, err)
	}
	origPos0 := p1.Origins[0].Position
	origCtxOrigin0 := p1.ContextOrigins[0]
	origRedactions := len(p1.Events[0].Redactions)
	if origPos0 == "" || origCtxOrigin0.Generation == "" {
		t.Fatalf("missing origin metadata: origin=%+v ctxOrigin=%+v", p1.Origins[0], origCtxOrigin0)
	}
	if p1.Events[0].Seen == nil || p1.Events[0].Seen.In == nil || p1.Events[0].Seen.Out == nil || p1.Events[0].StoredTrunc == nil || p1.Events[0].StoredTrunc.Out == nil {
		t.Fatalf("expected Seen and StoredTrunc populated: seen=%+v trunc=%+v", p1.Events[0].Seen, p1.Events[0].StoredTrunc)
	}
	origSeenIn := *p1.Events[0].Seen.In
	origSeenOut := *p1.Events[0].Seen.Out
	origTruncBytes := p1.Events[0].StoredTrunc.Out.OriginalBytes

	// Mutate every mutable container, pointer, and slice in p1.
	p1.Events[0].ID = "corrupt-id"
	p1.Events[0].Meta["nested"].(map[string]any)["k"] = "corrupt"
	p1.Events[0].Meta["list"].([]any)[0] = "corrupt"
	p1.Events[0].Meta["list"].([]any)[1].(map[string]any)["n"] = float64(999)
	p1.Events[0].Meta["injected"] = "bad"
	if origRedactions > 0 {
		p1.Events[0].Redactions[0].Rule = "corrupt-rule"
	}
	*p1.Events[0].Seen.In = 77777
	*p1.Events[0].Seen.Out = 99999
	p1.Events[0].StoredTrunc.Out.OriginalBytes = 88888
	p1.Origins[0].Position = "corrupt-pos"
	p1.Origins[0].Generation = "corrupt-gen"
	p1.Context[0].ID = "corrupt-ctx-id"
	if rm, ok := p1.Context[0].Meta[wsaudit.MetaRequest].(map[string]any); ok {
		rm["id"] = "corrupt-req"
	}
	p1.ContextOrigins[0].Position = "corrupt-ctx-pos"
	p1.ContextOrigins[0].Generation = "corrupt-ctx-gen"

	// Re-read from cache and verify complete isolation.
	p2, err := s.ReadPage(ctx, "sess", q)
	if err != nil {
		t.Fatal(err)
	}
	if p2.Events[0].ID != "ev-1" {
		t.Fatalf("cached Event ID mutated: %q", p2.Events[0].ID)
	}
	if got := p2.Events[0].Meta["nested"].(map[string]any)["k"]; got != "orig" {
		t.Fatalf("cached nested Meta mutated: %v", got)
	}
	if got := p2.Events[0].Meta["list"].([]any)[0]; got != "a" {
		t.Fatalf("cached Meta list mutated: %v", got)
	}
	if got := p2.Events[0].Meta["list"].([]any)[1].(map[string]any)["n"]; got != float64(7) {
		t.Fatalf("cached Meta nested map in list mutated: %v", got)
	}
	if _, leaked := p2.Events[0].Meta["injected"]; leaked {
		t.Fatal("cached Meta map leaked injected key")
	}
	if origRedactions > 0 && p2.Events[0].Redactions[0].Rule == "corrupt-rule" {
		t.Fatal("cached Redactions slice mutated")
	}
	if p2.Events[0].Seen == nil || p2.Events[0].Seen.In == nil || *p2.Events[0].Seen.In != origSeenIn || p2.Events[0].Seen.Out == nil || *p2.Events[0].Seen.Out != origSeenOut {
		t.Fatalf("cached Seen pointer mutated: %+v want (%d,%d)", p2.Events[0].Seen, origSeenIn, origSeenOut)
	}
	if p2.Events[0].StoredTrunc == nil || p2.Events[0].StoredTrunc.Out == nil || p2.Events[0].StoredTrunc.Out.OriginalBytes != origTruncBytes {
		t.Fatalf("cached StoredTrunc pointer mutated: %+v want %d", p2.Events[0].StoredTrunc, origTruncBytes)
	}
	if p2.Origins[0].Position != origPos0 || p2.Origins[0].Generation == "corrupt-gen" {
		t.Fatalf("cached Origins mutated: %+v want pos %q", p2.Origins[0], origPos0)
	}
	if p2.Context[0].ID == "corrupt-ctx-id" {
		t.Fatalf("cached Context mutated: %+v", p2.Context[0])
	}
	if rm, ok := p2.Context[0].Meta[wsaudit.MetaRequest].(map[string]any); ok && rm["id"] == "corrupt-req" {
		t.Fatalf("cached Context Meta mutated: %+v", rm)
	}
	if p2.ContextOrigins[0] != origCtxOrigin0 {
		t.Fatalf("cached ContextOrigins mutated: %+v want %+v", p2.ContextOrigins[0], origCtxOrigin0)
	}
}
