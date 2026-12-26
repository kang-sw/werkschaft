package wsauditstore

import (
	"bytes"
	"compress/gzip"
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// indexOnly keeps every segment's metadata out of the metadata cache, as for a
// session whose archives are too large or too many for it.
func indexOnly(o *Options) { o.pageSegmentAdmission = 1 }

func callMiss() EventReadQuery {
	return EventReadQuery{IncludeArchived: true, WithContext: true, CallID: "missing", Scan: ScanWholeHistory}
}

func callQuery(id string) EventReadQuery {
	q := callMiss()
	q.CallID = id
	return q
}

func callEvent(seg int, id, call string) scanEvent {
	return scanEvent{seg: seg, id: id, kind: wsaudit.KindToolCall, edit: scanCall(call)}
}

func resultEvent(seg int, id, call string) scanEvent {
	return scanEvent{seg: seg, id: id, kind: wsaudit.KindToolResult, edit: scanCall(call)}
}

// inRequest adds the request an event belongs to and the one before it.
func inRequest(e scanEvent, id, prev string) scanEvent {
	base := e.edit
	e.edit = func(ev *wsaudit.Envelope) {
		if base != nil {
			base(ev)
		}
		ev.Meta = map[string]any{wsaudit.MetaRequest: map[string]any{"id": id, "prev_id": prev, "ctx": 7}}
	}
	return e
}

// dropPages forgets decoded pages, so that the next read scans again over the
// metadata and call index it finds.
func dropPages(s *Store) { s.clearPageReads(s.sessions["sess"], false) }

func indexedSegments(s *Store) int {
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	if ses := s.reads.calls.sessions["sess"]; ses != nil {
		return len(ses.segments)
	}
	return 0
}

func dropIndexed(s *Store, seq uint64) {
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	s.reads.calls.dropSegments("sess", func(k pageSegmentKey) bool { return k.id.seq == seq })
}

// readUnindexed answers q from a cold store that neither uses nor builds the
// call index, and leaves the store cold.
func readUnindexed(t *testing.T, s *Store, q EventReadQuery) EventPage {
	t.Helper()
	scanCold(s)
	exclude := func(off bool) {
		s.reads.mu.Lock()
		defer s.reads.mu.Unlock()
		s.sessions["sess"].callIndexOff = off
	}
	exclude(true)
	p, _ := readCounted(t, s, q)
	exclude(false)
	if indexedSegments(s) != 0 {
		t.Fatal("excluded session was indexed")
	}
	scanCold(s)
	return p
}

func TestCallIndexOpensOnlyArchivesWithMatches(t *testing.T) {
	s := scanStore(t, 6, func(o *Options) { indexOnly(o); o.scanArchives = 1 },
		callEvent(2, "call", "deep"), resultEvent(3, "result", "deep"),
		callEvent(1, "c1", "one"), callEvent(4, "c4", "four"), callEvent(5, "c5", "five"), callEvent(7, "c7", "seven"))
	if _, got := readCounted(t, s, callMiss()); got.ArchivesOpened != 6 || indexedSegments(s) != 6 {
		t.Fatalf("indexing read stats=%+v indexed=%d", got, indexedSegments(s))
	}
	if _, _, segs, _ := assertPageCacheAccounting(t, s); segs != 0 {
		t.Fatalf("metadata cache holds %d segments", segs)
	}

	// One archive is the whole scan budget here, and an index skip takes none.
	miss := callMiss()
	miss.CallID, miss.Scan = "also missing", ScanBudgeted
	p, got := readCounted(t, s, miss)
	if got.ArchivesOpened != 0 || got.SegmentsVisited != 7 || p.Incomplete || !p.End || !p.CursorFound || p.Resume != "" || len(p.Events) != 0 {
		t.Fatalf("unknown call page=%+v stats=%+v", p, got)
	}

	p, got = readCounted(t, s, callQuery("deep"))
	if !reflect.DeepEqual(windowIDs(p.Events), []string{"call", "result"}) || got.ArchivesOpened != 2 || got.SegmentsVisited != 6 {
		t.Fatalf("deep call page=%+v stats=%+v", p, got)
	}
	if want := readUnindexed(t, s, callQuery("deep")); !reflect.DeepEqual(p, want) {
		t.Fatalf("page=%+v want %+v", p, want)
	}
}

func TestCallIndexMissingEntryIsScanned(t *testing.T) {
	s := scanStore(t, 4, indexOnly, callEvent(2, "call", "deep"))
	readCounted(t, s, callMiss())
	dropPages(s)
	dropIndexed(s, 2)
	p, got := readCounted(t, s, callQuery("deep"))
	if !reflect.DeepEqual(windowIDs(p.Events), []string{"call"}) || got.ArchivesOpened != 1 {
		t.Fatalf("page=%+v stats=%+v", p, got)
	}
	if indexedSegments(s) != 4 {
		t.Fatal("the scan did not index the segment again")
	}
}

// A child call names the looked-up call only as its parent.
func TestCallIndexFindsAttachedChildren(t *testing.T) {
	s := scanStore(t, 4, indexOnly, callEvent(1, "call", "deep"),
		scanEvent{seg: 3, id: "child", kind: wsaudit.KindToolCall, edit: func(e *wsaudit.Envelope) { e.CallID, e.ParentID = "other", "deep" }})
	readCounted(t, s, callMiss())
	dropPages(s)
	if p, _ := readCounted(t, s, callQuery("deep")); !reflect.DeepEqual(windowIDs(p.Events), []string{"call", "child"}) {
		t.Fatalf("events=%v", windowIDs(p.Events))
	}
}

// The index knows only the first and last address of a segment, so it must not
// answer for one the cursor may be in.
func TestCallIndexLeavesTheCursorSeekAlone(t *testing.T) {
	s := scanStore(t, 4, indexOnly, callEvent(2, "call", "deep"),
		scanEvent{seg: 3, id: "cursor", kind: wsaudit.KindHook}, scanEvent{seg: 3, id: "last", kind: wsaudit.KindHook})
	readCounted(t, s, callMiss())
	dropPages(s)
	q := callQuery("deep")
	q.Before = "cursor"
	if p, _ := readCounted(t, s, q); !p.CursorFound || !reflect.DeepEqual(windowIDs(p.Events), []string{"call"}) {
		t.Fatalf("page=%+v", p)
	}
}

func TestCallIndexMatchesTheWholeKey(t *testing.T) {
	s := scanStore(t, 1, indexOnly)
	readCounted(t, s, callMiss())
	info := s.sessions["sess"]
	entries, _ := s.segments.snapshot("sess")
	var key pageSegmentKey
	for _, seg := range entries {
		if seg.archiveName != "" {
			key = segmentPageKey(info, seg)
		}
	}
	if key.name == "" || s.indexedCalls(key, nil) == nil {
		t.Fatalf("archive is not indexed: %+v", key)
	}
	for name, edit := range map[string]func(*pageSegmentKey){
		"incarnation":     func(k *pageSegmentKey) { k.info = &sessionInfo{dir: info.dir} },
		"name":            func(k *pageSegmentKey) { k.name += "x" },
		"size":            func(k *pageSegmentKey) { k.size++ },
		"tail generation": func(k *pageSegmentKey) { k.tailGeneration++ },
	} {
		other := key
		edit(&other)
		if s.indexedCalls(other, nil) != nil {
			t.Errorf("entry matches another %s", name)
		}
	}
}

func TestCallIndexCollisionOnlyCostsAnOpen(t *testing.T) {
	s := scanStore(t, 4, func(o *Options) { indexOnly(o); o.callIndexHash = func(string) uint64 { return 1 } },
		callEvent(1, "c1", "one"), callEvent(3, "c3", "three"))
	readCounted(t, s, callMiss())
	dropPages(s)
	// Segments 2 and 4 hold no ID at all.
	p, got := readCounted(t, s, callQuery("also missing"))
	if got.ArchivesOpened != 2 || !p.End || p.Incomplete || len(p.Events) != 0 {
		t.Fatalf("page=%+v stats=%+v", p, got)
	}
	if p, _ := readCounted(t, s, callQuery("one")); !reflect.DeepEqual(windowIDs(p.Events), []string{"c1"}) {
		t.Fatalf("page=%+v", p)
	}
}

// A call deeper than one scan budget is reached by repeating the lookup, even
// when no metadata stays cached between the reads.
func TestCallIndexRepeatedLookupProgresses(t *testing.T) {
	s := scanStore(t, 5, func(o *Options) { indexOnly(o); o.scanArchives = 2 }, callEvent(1, "deep", "deep-call"))
	q := callQuery("deep-call")
	q.Scan = ScanBudgeted
	for _, resume := range []string{"s4-0", "s2-0"} {
		p, got := readCounted(t, s, q)
		if !p.Incomplete || p.Resume != resume || got.ArchivesOpened != 2 {
			t.Fatalf("want resume %s, page=%+v stats=%+v", resume, p, got)
		}
	}
	p, _ := readCounted(t, s, q)
	if p.Incomplete || !p.End || !reflect.DeepEqual(windowIDs(p.Events), []string{"deep"}) {
		t.Fatalf("page=%+v", p)
	}
}

func TestCallIndexResumeAdvancesAcrossSkips(t *testing.T) {
	s := scanStore(t, 6, func(o *Options) { indexOnly(o); o.scanArchives = 1 })
	// Only segments 2 and 5 are left to scan, so either direction passes over
	// indexed segments before and after an open one.
	readCounted(t, s, callMiss())
	ids := positionIDs(t, s)
	for name, tc := range map[string]struct {
		q       EventReadQuery
		resumes []string
	}{
		"newest first": {EventReadQuery{}, []string{"s3-0", ""}},
		"oldest first": {EventReadQuery{After: "s1-0"}, []string{"s4-0", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			dropPages(s)
			dropIndexed(s, 2)
			dropIndexed(s, 5)
			tc.q.IncludeArchived, tc.q.CallID = true, "missing"
			for _, resume := range tc.resumes {
				p, _ := readCounted(t, s, tc.q)
				if p.Resume != resume || p.Incomplete != (resume != "") || ids[p.ResumePosition] != resume {
					t.Fatalf("page=%+v want resume %q", p, resume)
				}
			}
		})
	}
}

// ctx_after comes from the request that follows the selected call's own, which
// may lie in a segment the selection passed over.
func TestCallIndexContextOpensOnlyWhatItNeeds(t *testing.T) {
	s := scanStore(t, 6, indexOnly,
		inRequest(callEvent(2, "call", "deep"), "r1", "r0"),
		callEvent(3, "other", "other"),
		inRequest(callEvent(5, "next", "next-call"), "r2", "r1"))
	readCounted(t, s, callMiss())
	dropPages(s)
	p, got := readCounted(t, s, callQuery("deep"))
	if !reflect.DeepEqual(windowIDs(p.Events), []string{"call"}) || !reflect.DeepEqual(windowIDs(p.Context), []string{"call", "next"}) {
		t.Fatalf("events=%v context=%v", windowIDs(p.Events), windowIDs(p.Context))
	}
	if got.ArchivesOpened != 2 {
		t.Fatalf("stats=%+v", got)
	}
	if want := readUnindexed(t, s, callQuery("deep")); !reflect.DeepEqual(p, want) {
		t.Fatalf("page=%+v want %+v", p, want)
	}
}

// The context pass must not open the segments the selection passed over when
// the session leaves the index between the two.
func TestCallIndexAttemptKeepsItsEntries(t *testing.T) {
	s := scanStore(t, 5, indexOnly, callEvent(1, "call", "deep"))
	readCounted(t, s, callMiss())
	dropPages(s)
	orig := openGzip
	swapOpenGzip(t, s, func(r io.Reader) (*gzip.Reader, error) {
		s.reads.mu.Lock()
		s.reads.calls.dropAll()
		s.reads.mu.Unlock()
		return orig(r)
	})
	p, got := readCounted(t, s, callQuery("deep"))
	if len(p.Events) != 1 || len(p.Context) != 1 || got.ArchivesOpened != 1 {
		t.Fatalf("page=%+v stats=%+v", p, got)
	}
}

// nextGeneration restarts the session of s after its RAW directory was lost. The
// new generation holds events, all in RAW; a compaction starts a new segment.
func nextGeneration(t *testing.T, s *Store, mutate func(*Options), events ...scanEvent) *Store {
	t.Helper()
	root := s.opts.Root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, "sess")); err != nil {
		t.Fatal(err)
	}
	fresh, _ := openTest(t, root, func(o *Options) {
		o.IdleCheckInterval = -1
		if mutate != nil {
			mutate(o)
		}
	})
	for i, e := range events {
		ev := sourced("sess", uint64(i+1), e.kind)
		ev.ID = e.id
		if e.edit != nil {
			e.edit(&ev.Envelope)
		}
		mustAppend(t, fresh, ev)
	}
	flush(t, fresh)
	return fresh
}

// generationsStore holds two generations of one session that reuse a call ID.
// Each ends in RAW, the first of which was lost with its directory.
func generationsStore(t *testing.T, mutate func(*Options)) *Store {
	t.Helper()
	old := scanStore(t, 3, mutate,
		inRequest(callEvent(1, "old-call", "shared"), "r1", "r0"), resultEvent(2, "old-result", "shared"),
		inRequest(callEvent(3, "old-next", "old-only"), "r2", "r1"))
	fresh := nextGeneration(t, old, mutate,
		inRequest(callEvent(0, "new-call", "shared"), "r1", "r0"),
		scanEvent{id: "child", kind: wsaudit.KindToolCall, edit: func(e *wsaudit.Envelope) { e.CallID, e.ParentID = "child-call", "shared" }},
		scanEvent{id: "cut-1", kind: wsaudit.KindCompaction},
		resultEvent(0, "new-result", "shared"),
		scanEvent{id: "cut-2", kind: wsaudit.KindCompaction},
		inRequest(callEvent(0, "new-next", "raw-only"), "r2", "r1"))
	entries, _ := fresh.segments.snapshot("sess")
	raw := rawSegments(entries)
	if len(raw) != 3 {
		t.Fatalf("raw segments=%d want 3", len(raw))
	}
	archiveFreeze(t, fresh, raw[0].id)
	return fresh
}

func TestCallIndexDoesNotChangeResults(t *testing.T) {
	for _, unloaded := range []bool{false, true} {
		t.Run(fmt.Sprintf("unloaded=%v", unloaded), func(t *testing.T) {
			s := generationsStore(t, indexOnly)
			if unloaded {
				windowUnload(t, s)
			}
			// The first archive-inclusive read may learn coverage.
			readCounted(t, s, callMiss())
			var queries []EventReadQuery
			for _, call := range []string{"shared", "old-only", "child-call", "raw-only", "missing"} {
				for _, records := range []int{0, 1, 2} {
					for _, cursor := range []EventReadQuery{{}, {Before: "cut-2"}, {Before: "new-call"}, {After: "old-call"}, {After: "cut-1"}, {Before: "gone"}} {
						cursor.IncludeArchived, cursor.WithContext, cursor.Scan = true, true, ScanWholeHistory
						cursor.CallID, cursor.MaxRecords = call, records
						queries = append(queries, cursor)
					}
				}
				queries = append(queries, EventReadQuery{CallID: call, WithContext: true},
					EventReadQuery{CallID: call, IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindToolResult}, Scan: ScanWholeHistory})
			}
			skipped := 0
			for _, q := range queries {
				want := readUnindexed(t, s, q)
				_, cold := readCounted(t, s, callMiss())
				dropPages(s)
				got, stats := readCounted(t, s, q)
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("query=%+v\n got %+v\nwant %+v", q, got, want)
				}
				if q.IncludeArchived && stats.ArchivesOpened < cold.ArchivesOpened {
					skipped++
				}
			}
			if skipped == 0 {
				t.Fatal("no query used the index")
			}
		})
	}
}

func TestCallIndexNeverHidesNewEvents(t *testing.T) {
	const id = "late"
	find := func(t *testing.T, s *Store, want ...string) {
		t.Helper()
		dropPages(s)
		p, _ := readCounted(t, s, callQuery(id))
		if len(p.Events)+len(want) > 0 && !reflect.DeepEqual(windowIDs(p.Events), want) {
			t.Fatalf("events=%v want %v", windowIDs(p.Events), want)
		}
		assertPageCacheAccounting(t, s)
	}
	appendCall := func(t *testing.T, s *Store, seq uint64, event string, kind wsaudit.Kind) {
		t.Helper()
		ev := sourced("sess", seq, kind)
		ev.ID, ev.CallID = event, id
		mustAppend(t, s, ev)
		flush(t, s)
	}
	s := scanStore(t, 2, indexOnly)
	windowUnload(t, s)
	find(t, s)
	if indexedSegments(s) != 3 {
		t.Fatalf("indexed=%d want both archives and the cold tail", indexedSegments(s))
	}

	// Append to the indexed cold tail, then read it resident and cold.
	appendCall(t, s, 100, "first", wsaudit.KindToolCall)
	if indexedSegments(s) != 2 {
		t.Fatalf("indexed=%d want the archives only", indexedSegments(s))
	}
	find(t, s, "first")
	windowUnload(t, s)
	find(t, s, "first")
	windowWriter(t, s, func() error { s.clearPageReads(s.sessions["sess"], true); return nil })
	if indexedSegments(s) != 2 {
		t.Fatal("RAW clearing kept a RAW entry or dropped an archive entry")
	}
	find(t, s, "first")

	// Seal the tail by rotation, then freeze it: neither representation may
	// answer for the other.
	appendCall(t, s, 101, "second", wsaudit.KindCompaction)
	appendCall(t, s, 102, "third", wsaudit.KindToolResult)
	windowUnload(t, s)
	find(t, s, "first", "second", "third")
	entries, _ := s.segments.snapshot("sess")
	sealed := rawSegments(entries)[0].id
	archiveFreeze(t, s, sealed)
	find(t, s, "first", "second", "third")

	// Prune the archive that holds the call.
	windowWriter(t, s, func() error { return s.evictRetainedSegment(s.sessions["sess"], archiveEntry(t, s, sealed)) })
	s.reads.mu.Lock()
	for key := range s.reads.calls.sessions["sess"].segments {
		if key.id == sealed {
			t.Error("pruned segment is still indexed")
		}
	}
	s.reads.mu.Unlock()
	find(t, s, "second", "third")

	// Delete the session, and reuse its name and the call ID.
	if err := s.DeleteSession(context.Background(), "sess"); err != nil {
		t.Fatal(err)
	}
	if indexedSegments(s) != 0 {
		t.Fatal("deleted session is still indexed")
	}
	appendCall(t, s, 1, "reborn", wsaudit.KindToolCall)
	find(t, s, "reborn")
	windowUnload(t, s)
	find(t, s, "reborn")
}

func TestCallIndexIgnoresUnfinishedScans(t *testing.T) {
	s := scanStore(t, 1, indexOnly, callEvent(1, "call", "deep"))
	info := s.sessions["sess"]
	seg := func() retainedSegment {
		entries, _ := s.segments.snapshot("sess")
		for _, seg := range entries {
			if seg.archiveName != "" {
				return seg
			}
		}
		t.Fatal("missing archive")
		return retainedSegment{}
	}()
	all := func(readMetadata, recordRef) (bool, error) { return true, nil }
	// With no room for metadata, a selection that stops ends the scan too.
	stop := func(m readMetadata, _ recordRef) (bool, error) { return m.T != lineEvent, nil }
	fail := errors.New("selection failed")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for name, scan := range map[string]func() error{
		"partial": func() error { return s.inspectPageSegment(context.Background(), info, seg, stop) },
		"failed": func() error {
			err := s.inspectPageSegment(context.Background(), info, seg, func(readMetadata, recordRef) (bool, error) { return true, fail })
			if errors.Is(err, fail) {
				return nil
			}
			return fmt.Errorf("err=%v", err)
		},
		"cancelled": func() error {
			err := s.inspectPageSegment(ctx, info, seg, func(readMetadata, recordRef) (bool, error) { cancel(); return true, nil })
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return fmt.Errorf("err=%v", err)
		},
	} {
		if err := scan(); err != nil || indexedSegments(s) != 0 {
			t.Fatalf("%s scan: err=%v indexed=%d", name, err, indexedSegments(s))
		}
	}

	path := filepath.Join(s.opts.ArchiveRoot, seg.id.dir, seg.archiveName)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var bad bytes.Buffer
	gz := gzip.NewWriter(&bad)
	_, _ = gz.Write(append(archiveBody(t, s, seg), "malformed\n"...))
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bad.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	s.opts.pageSegmentAdmission = 0 // room for metadata: the scan reads on after the selection stops
	if err := s.inspectPageSegment(context.Background(), info, seg, stop); err != nil || indexedSegments(s) != 0 {
		t.Fatalf("malformed suffix after a stop: err=%v indexed=%d", err, indexedSegments(s))
	}
	if err := s.inspectPageSegment(context.Background(), info, seg, all); err == nil || indexedSegments(s) != 0 {
		t.Fatalf("malformed suffix: err=%v indexed=%d", err, indexedSegments(s))
	}
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.inspectPageSegment(context.Background(), info, seg, all); err != nil || indexedSegments(s) != 1 {
		t.Fatalf("complete scan: err=%v indexed=%d", err, indexedSegments(s))
	}
}

// A RAW header indexed before the coverage was learned must not bring the
// unknown history back.
func TestCallIndexKeepsLearnedCoverage(t *testing.T) {
	s := coverageStore(t)
	s.opts.pageSegmentAdmission = 1
	rawOnly := EventReadQuery{CallID: "missing"}
	if p, _ := readCounted(t, s, rawOnly); !p.HistoryUnknown || indexedSegments(s) == 0 {
		t.Fatalf("page=%+v indexed=%d", p, indexedSegments(s))
	}
	if p, got := readCounted(t, s, callMiss()); p.HistoryUnknown || got.Attempts != 1 {
		t.Fatalf("learning page=%+v stats=%+v", p, got)
	}
	for _, q := range []EventReadQuery{rawOnly, callMiss()} {
		readCounted(t, s, q)
		dropPages(s)
		p, got := readCounted(t, s, q)
		if p.HistoryUnknown || p.Cut || got.ArchivesOpened != 0 {
			t.Fatalf("indexed page=%+v stats=%+v", p, got)
		}
		if want := readUnindexed(t, s, q); !reflect.DeepEqual(p, want) {
			t.Fatalf("page=%+v want %+v", p, want)
		}
	}
}

func TestCallIndexEvictsSessionsByLastUse(t *testing.T) {
	const limit = 64 << 10
	s, _ := openTest(t, tempRoot(t), func(o *Options) { o.callIndexBytes = limit })
	key := func(ses *sessionInfo, seq int) pageSegmentKey {
		return pageSegmentKey{info: ses, id: segmentIdentity{dir: ses.dir, seq: uint64(seq), seal: int64(seq)}, name: "archive"}
	}
	put := func(ses *sessionInfo, seq, ids int) {
		b := s.startCallIndex(key(ses, seq))
		for i := range ids {
			b.add(eventIndex{ID: "e", CallID: fmt.Sprintf("%d-%d", seq, i)})
		}
		s.publishCallIndex(key(ses, seq), b, readMetadata{}, 0)
		assertPageCacheAccounting(t, s)
	}
	held := func(ses *sessionInfo) bool {
		s.reads.mu.Lock()
		defer s.reads.mu.Unlock()
		return s.reads.calls.sessions[ses.dir] != nil
	}
	a, b, c, big := &sessionInfo{dir: "a"}, &sessionInfo{dir: "b"}, &sessionInfo{dir: "c"}, &sessionInfo{dir: "big"}
	const third = limit / 8 / 4 // hashes; with the fixed charges, three sessions exceed the limit
	put(a, 1, third)
	put(a, 2, 1)
	put(b, 1, third)
	if s.indexedCalls(key(a, 1), nil) == nil {
		t.Fatal("entry evicted below the cap")
	}
	put(c, 1, 2*third)
	if !held(a) || held(b) || !held(c) {
		t.Fatalf("held a=%v b=%v c=%v, want the least recently used session evicted", held(a), held(b), held(c))
	}
	if s.indexedCalls(key(a, 2), nil) == nil {
		t.Fatal("eviction split a session")
	}

	// Whether one segment or the sum outgrows the cap, only that session goes.
	put(big, 1, 5*third)
	if !big.callIndexOff || held(big) || !held(a) || !held(c) {
		t.Fatal("an oversized segment displaced other sessions")
	}
	if s.startCallIndex(key(big, 2)) != nil {
		t.Fatal("excluded session is rebuilt")
	}
	big.callIndexOff = false
	put(big, 1, 3*third)
	put(big, 2, 3*third)
	if !big.callIndexOff || held(big) {
		t.Fatal("oversized session is still indexed")
	}
	s.clearPageReads(nil, true)
	assertReadCachesEmpty(t, s)
}

func TestCallIndexOversizedSessionStillReads(t *testing.T) {
	s := scanStore(t, 3, func(o *Options) { indexOnly(o); o.callIndexBytes = 1 }, callEvent(1, "call", "deep"))
	for range 2 {
		dropPages(s)
		p, got := readCounted(t, s, callQuery("deep"))
		if !reflect.DeepEqual(windowIDs(p.Events), []string{"call"}) || got.ArchivesOpened != 3 || indexedSegments(s) != 0 {
			t.Fatalf("page=%+v stats=%+v indexed=%d", p, got, indexedSegments(s))
		}
	}
}

// Map slots are charged twice: a map may be half empty after it grows.
func TestCallIndexChargesCoverItsStructs(t *testing.T) {
	segment := unsafe.Sizeof(indexedCalls{}) + unsafe.Sizeof(pageSegment{}) + 2*unsafe.Sizeof(eventIndex{}) +
		2*(unsafe.Sizeof(callIndexID{})+unsafe.Sizeof(&indexedCalls{})+1)
	if segment > callIndexSegmentBytes {
		t.Errorf("segment structs take %d bytes, charged %d", segment, callIndexSegmentBytes)
	}
	session := unsafe.Sizeof(callIndexSession{}) + unsafe.Sizeof(list.Element{}) + 48 +
		2*(unsafe.Sizeof("")+unsafe.Sizeof(&callIndexSession{})+1)
	if session > callIndexSessionBytes {
		t.Errorf("session structs take %d bytes, charged %d", session, callIndexSessionBytes)
	}
}
