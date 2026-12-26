package wsauditstore

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

var scanBase = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// scanSeal is when the fixture seals segment seg; its events carry that time
// unless a test sets another.
func scanSeal(seg int) time.Time { return scanBase.Add(time.Duration(seg) * time.Hour) }

// scanEvent is one extra event of a fixture segment.
type scanEvent struct {
	seg  int
	id   string
	kind wsaudit.Kind
	edit func(*wsaudit.Envelope)
}

func scanCall(id string) func(*wsaudit.Envelope) {
	return func(e *wsaudit.Envelope) { e.CallID = id }
}

// scanStore holds n archived segments and a resident RAW tail, segment n+1.
// Segment k starts with the event "s<k>-0", followed by its extra events.
func scanStore(t *testing.T, n int, mutate func(*Options), extra ...scanEvent) *Store {
	t.Helper()
	var clock atomic.Int64
	clock.Store(scanBase.UnixNano())
	s, _ := openTest(t, tempRoot(t), func(o *Options) {
		o.IdleCheckInterval = -1
		o.Now = func() time.Time { return time.Unix(0, clock.Load()) }
		if mutate != nil {
			mutate(o)
		}
	})
	var seq uint64
	add := func(seg int, id string, kind wsaudit.Kind, edit func(*wsaudit.Envelope)) {
		seq++
		ev := sourced("sess", seq, kind)
		ev.ID, ev.At = id, scanSeal(seg)
		if edit != nil {
			edit(&ev.Envelope)
		}
		mustAppend(t, s, ev)
	}
	for seg := 1; seg <= n+1; seg++ {
		kind := wsaudit.KindHook
		if seg > 1 {
			// A compaction rotates, which seals the previous segment.
			kind = wsaudit.KindCompaction
			clock.Store(scanSeal(seg - 1).UnixNano())
		}
		add(seg, fmt.Sprintf("s%d-0", seg), kind, nil)
		for _, x := range extra {
			if x.seg == seg {
				add(seg, x.id, x.kind, x.edit)
			}
		}
		flush(t, s)
	}
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range rawSegments(entries) {
		if seg.id.seq <= uint64(n) {
			archiveFreeze(t, s, seg.id)
		}
	}
	scanCold(s)
	if got := len(scanArchivePaths(t, s)); got != n {
		t.Fatalf("archives=%d want %d", got, n)
	}
	return s
}

// scanCold drops cached pages and segment metadata.
func scanCold(s *Store) { s.clearPageReads(nil, true) }

func scanArchivePaths(t *testing.T, s *Store) map[uint64]string {
	t.Helper()
	out := map[uint64]string{}
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range entries {
		if seg.archiveName != "" {
			out[seg.id.seq] = filepath.Join(s.opts.ArchiveRoot, seg.id.dir, seg.archiveName)
		}
	}
	return out
}

func scanLimit(archives int) func(*Options) {
	return func(o *Options) { o.scanArchives = archives }
}

func TestScanBudgetIsDefaultForEveryMiss(t *testing.T) {
	const n = scanBudgetArchives + 2
	s := scanStore(t, n, nil)
	for name, q := range map[string]EventReadQuery{
		"call":  {IncludeArchived: true, CallID: "missing", WithContext: true},
		"event": {IncludeArchived: true, EventID: "missing", MaxRecords: 1},
		"kinds": {IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindUser}, MaxRecords: 10},
	} {
		t.Run(name, func(t *testing.T) {
			scanCold(s)
			p, got := readCounted(t, s, q)
			if !p.Incomplete || p.End || !p.CursorFound || p.Resume != "s3-0" || len(p.Events) != 0 {
				t.Fatalf("page=%+v", p)
			}
			if got.ArchivesOpened != scanBudgetArchives || got.SegmentsVisited != scanBudgetArchives+1 {
				t.Fatalf("stats=%+v", got)
			}
			// The budget does not lean on a collector.
			scanCold(s)
			plain, err := s.ReadPage(context.Background(), "sess", q)
			if err != nil || !reflect.DeepEqual(plain, p) {
				t.Fatalf("uncounted page=%+v err=%v", plain, err)
			}
			scanCold(s)
			q.Scan = ScanWholeHistory
			p, got = readCounted(t, s, q)
			if p.Incomplete || !p.End || p.Resume != "" || got.ArchivesOpened != n {
				t.Fatalf("whole history page=%+v stats=%+v", p, got)
			}
		})
	}
}

func TestScanBudgetArchiveEdge(t *testing.T) {
	s := scanStore(t, 3, nil)
	for _, tc := range []struct {
		limit, opened int
		incomplete    bool
		resume        string
	}{{1, 1, true, "s3-0"}, {2, 2, true, "s2-0"}, {3, 3, false, ""}, {4, 3, false, ""}} {
		scanCold(s)
		s.opts.scanArchives = tc.limit
		p, got := readCounted(t, s, EventReadQuery{IncludeArchived: true, CallID: "missing"})
		if p.Incomplete != tc.incomplete || p.End == tc.incomplete || p.Resume != tc.resume || got.ArchivesOpened != tc.opened {
			t.Fatalf("limit=%d page=%+v stats=%+v", tc.limit, p, got)
		}
	}
}

func TestScanBudgetByteEdge(t *testing.T) {
	s := scanStore(t, 3, nil)
	size := inflatedSize(t, scanArchivePaths(t, s)[3])
	for _, tc := range []struct {
		limit  int64
		opened int
	}{{1, 1}, {size, 1}, {size + 1, 2}} {
		scanCold(s)
		s.opts.scanInflatedBytes = tc.limit
		p, got := readCounted(t, s, EventReadQuery{IncludeArchived: true, CallID: "missing"})
		if !p.Incomplete || got.ArchivesOpened != tc.opened {
			t.Fatalf("limit=%d page=%+v stats=%+v", tc.limit, p, got)
		}
	}
}

func TestScanBudgetStartsAfterCursor(t *testing.T) {
	s := scanStore(t, 6, scanLimit(1), scanEvent{seg: 4, id: "cursor", kind: wsaudit.KindHook})
	users := []wsaudit.Kind{wsaudit.KindUser}
	for _, tc := range []struct {
		name       string
		q          EventReadQuery
		opened     int
		incomplete bool
		resume     string
	}{
		// Segments 6 to 4 are the seek; only segment 3 is charged.
		{"before", EventReadQuery{Before: "cursor"}, 4, true, "s3-0"},
		{"before oldest", EventReadQuery{Before: "s2-0"}, 6, false, ""},
		// The second, ascending pass seeks over segments 1 to 4.
		{"after", EventReadQuery{After: "cursor"}, 5, true, "s5-0"},
		{"after near tail", EventReadQuery{After: "s5-0"}, 6, false, ""},
		{"stale before", EventReadQuery{Before: "gone"}, 6, false, ""},
		{"stale after", EventReadQuery{After: "gone"}, 6, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scanCold(s)
			tc.q.IncludeArchived, tc.q.Kinds = true, users
			p, got := readCounted(t, s, tc.q)
			stale := tc.q.Before == "gone" || tc.q.After == "gone"
			if p.CursorFound == stale || p.Incomplete != tc.incomplete || p.Resume != tc.resume || got.ArchivesOpened != tc.opened {
				t.Fatalf("page=%+v stats=%+v", p, got)
			}
		})
	}
}

func TestScanBudgetFullPageIsOrdinary(t *testing.T) {
	s := scanStore(t, 3, scanLimit(1), scanEvent{seg: 3, id: "user", kind: wsaudit.KindUser})
	p, _ := readCounted(t, s, EventReadQuery{IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindUser}, MaxRecords: 1})
	if p.Incomplete || p.End || p.Resume != "" || !reflect.DeepEqual(windowIDs(p.Events), []string{"user"}) {
		t.Fatalf("page=%+v", p)
	}
}

// Every page runs cold, so progress comes from Resume alone.
func TestScanBudgetResumeWalksReturnEveryMatchOnce(t *testing.T) {
	user := func(seg int, id string) scanEvent { return scanEvent{seg: seg, id: id, kind: wsaudit.KindUser} }
	s := scanStore(t, 9, scanLimit(2), user(1, "u1"), user(2, "u2"), user(2, "u3"), user(6, "u4"), user(10, "u5"))
	want := []string{"u1", "u2", "u3", "u4", "u5"}
	for _, ascending := range []bool{false, true} {
		for _, size := range []int{1, 2, 10} {
			t.Run(fmt.Sprintf("ascending=%v size=%d", ascending, size), func(t *testing.T) {
				q := EventReadQuery{IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindUser}, MaxRecords: size}
				if ascending {
					q.After = "s1-0"
				}
				var got []string
				incomplete := 0
				for pages := 0; ; pages++ {
					if pages > 20 {
						t.Fatalf("walk does not terminate: %v", got)
					}
					scanCold(s)
					p, _ := readCounted(t, s, q)
					ids := windowIDs(p.Events)
					if !p.CursorFound || (p.Incomplete && p.Resume == "") {
						t.Fatalf("query=%+v page=%+v", q, p)
					}
					if p.Incomplete {
						incomplete++
					}
					if ascending {
						got = append(got, ids...)
						if p.Incomplete {
							q.After = p.Resume
						} else if len(ids) == size {
							q.After = ids[len(ids)-1]
						} else {
							break
						}
						continue
					}
					got = append(ids, got...)
					if p.Incomplete {
						q.Before = p.Resume
					} else if !p.End {
						q.Before = ids[0]
					} else {
						break
					}
				}
				if !reflect.DeepEqual(got, want) || incomplete == 0 {
					t.Fatalf("walk=%v want %v, incomplete pages=%d", got, want, incomplete)
				}
			})
		}
	}
}

// positionIDs maps the position of every retained event to its ID.
func positionIDs(t *testing.T, s *Store) map[string]string {
	t.Helper()
	ids := map[string]string{}
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range entries {
		if err := s.inspectPageSegment(context.Background(), s.sessions["sess"], seg, func(m readMetadata, ref recordRef) (bool, error) {
			if m.T == lineEvent {
				ids[recordPosition(seg, ref.entry.offset)] = ref.entry.ID
			}
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

// Two generations number their segments, and so name the first events of them,
// alike. A walk that resumed by those names alone would change generation.
func TestScanBudgetResumeWalksKeepTheirGeneration(t *testing.T) {
	user := func(seg int, id string) scanEvent { return scanEvent{seg: seg, id: id, kind: wsaudit.KindUser} }
	cut := func(id string) scanEvent { return scanEvent{id: id, kind: wsaudit.KindCompaction} }
	s := nextGeneration(t, scanStore(t, 4, nil, user(1, "old-1"), user(2, "old-2")), nil,
		scanEvent{id: "s1-0", kind: wsaudit.KindHook}, user(0, "new-1"), cut("s2-0"), user(0, "new-2"), cut("s3-0"), cut("s4-0"), user(0, "new-3"))
	entries, _ := s.segments.snapshot("sess")
	for _, seg := range rawSegments(entries)[:3] {
		archiveFreeze(t, s, seg.id)
	}
	if got := len(positionIDs(t, s)); got != 13 {
		t.Fatalf("events=%d", got)
	}
	walk := func(ascending, positions bool) (got []string, done bool) {
		q := EventReadQuery{IncludeArchived: true, Kinds: []wsaudit.Kind{wsaudit.KindUser}, MaxRecords: 10}
		if ascending {
			q.After = "old-1"
		}
		for range 10 {
			scanCold(s)
			p, _ := readCounted(t, s, q)
			if !p.CursorFound || p.Incomplete != (p.Resume != "") || p.Incomplete != (p.ResumePosition != "") {
				t.Fatalf("query=%+v page=%+v", q, p)
			}
			if ascending {
				got = append(got, windowIDs(p.Events)...)
				q.After = p.Resume
			} else {
				got = append(windowIDs(p.Events), got...)
				q.Before = p.Resume
			}
			if !p.Incomplete {
				return got, true
			}
			if positions {
				q.CursorPosition = p.ResumePosition
			}
		}
		return got, false
	}
	all := []string{"old-1", "old-2", "new-1", "new-2", "new-3"}
	for _, ascending := range []bool{false, true} {
		want := all
		if ascending {
			want = all[1:]
		}
		strayed := false
		for limit := 1; limit <= 4; limit++ {
			s.opts.scanArchives = limit
			if got, done := walk(ascending, true); !done || !reflect.DeepEqual(got, want) {
				t.Errorf("ascending=%t limit=%d: walk=%v done=%t want %v", ascending, limit, got, done, want)
			}
			got, done := walk(ascending, false)
			strayed = strayed || !done || !reflect.DeepEqual(got, want)
		}
		if !strayed {
			t.Errorf("ascending=%t: no resume event shares its name, so the walks prove nothing", ascending)
		}
	}
}

func TestScanBudgetRepeatProgressesOverWarmMetadata(t *testing.T) {
	s := scanStore(t, 5, scanLimit(2), scanEvent{seg: 1, id: "deep", kind: wsaudit.KindToolCall, edit: scanCall("deep-call")})
	q := EventReadQuery{IncludeArchived: true, CallID: "deep-call"}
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
	// Only the complete answer reaches the page cache.
	if again, got := readCounted(t, s, q); got != (ReadStats{}) || !reflect.DeepEqual(again, p) {
		t.Fatalf("page=%+v stats=%+v", again, got)
	}
}

func TestScanSinceSkipsOlderSeals(t *testing.T) {
	late := func(seg int) func(*wsaudit.Envelope) {
		return func(e *wsaudit.Envelope) { e.At = scanSeal(seg) }
	}
	// "early" is an old event in a newer segment than "late", so event times
	// alone would end the interval too soon.
	s := scanStore(t, 6, scanLimit(2),
		scanEvent{seg: 5, id: "late", kind: wsaudit.KindUser, edit: late(6)},
		scanEvent{seg: 6, id: "early", kind: wsaudit.KindUser, edit: late(1)},
		scanEvent{seg: 7, id: "live", kind: wsaudit.KindUser})
	users := []wsaudit.Kind{wsaudit.KindUser}
	edge := scanSeal(4).Add(sinceSealMargin)
	past := edge.Add(time.Nanosecond)
	for _, tc := range []struct {
		name       string
		q          EventReadQuery
		opened     int
		incomplete bool
	}{
		// Segments 6 and 5. The budget is spent, yet the skipped archives leave
		// the page complete.
		{"past margin", EventReadQuery{Since: &past}, 2, false},
		{"at margin", EventReadQuery{Since: &edge}, 2, true},
		{"whole history", EventReadQuery{Since: &past, Scan: ScanWholeHistory}, 6, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scanCold(s)
			tc.q.IncludeArchived, tc.q.WithContext, tc.q.Kinds = true, true, users
			p, got := readCounted(t, s, tc.q)
			if p.Incomplete != tc.incomplete || p.End == tc.incomplete || got.ArchivesOpened != tc.opened || !reflect.DeepEqual(windowIDs(p.Events), []string{"late", "live"}) {
				t.Fatalf("page=%+v stats=%+v", p, got)
			}
		})
	}

	t.Run("cursor seek", func(t *testing.T) {
		// The cursor's own segment and newer ones are opened whatever their
		// seal; nothing older is.
		scanCold(s)
		since := scanSeal(9)
		p, got := readCounted(t, s, EventReadQuery{IncludeArchived: true, Before: "late", Since: &since})
		if !p.CursorFound || p.Incomplete || !p.End || got.ArchivesOpened != 2 {
			t.Fatalf("page=%+v stats=%+v", p, got)
		}
		scanCold(s)
		p, got = readCounted(t, s, EventReadQuery{IncludeArchived: true, After: "s1-0", Since: &since})
		if !p.CursorFound || p.Incomplete || got.ArchivesOpened != 1 {
			t.Fatalf("page=%+v stats=%+v", p, got)
		}
	})
	t.Run("unknown seal", func(t *testing.T) {
		q := EventReadQuery{Since: &past}
		if sealedBeforeSince(retainedSegment{}, q) || !sealedBeforeSince(retainedSegment{id: segmentIdentity{seal: 1}}, q) {
			t.Fatal("only a known seal may skip an archive")
		}
	})
}

func TestScanCallStopsAtItsCallEvent(t *testing.T) {
	const id = "the-call"
	result := scanEvent{kind: wsaudit.KindToolResult, id: "result", edit: scanCall(id)}
	child := scanEvent{kind: wsaudit.KindToolCall, id: "child", edit: func(e *wsaudit.Envelope) { e.CallID, e.ParentID = "other", id }}
	call := scanEvent{kind: wsaudit.KindToolCall, id: "call", edit: scanCall(id)}
	use := scanEvent{kind: wsaudit.KindSubagent, id: "call", edit: func(e *wsaudit.Envelope) { e.CallID, e.Subkind = id, "tool_use" }}
	at := func(e scanEvent, seg int) scanEvent { e.seg = seg; return e }
	for _, tc := range []struct {
		name     string
		archives int
		events   []scanEvent
		ids      []string
		opened   int
		end      bool
	}{
		{"newest archive", 2, []scanEvent{at(call, 2), at(result, 3)}, []string{"call", "result"}, 1, false},
		{"newest of many", 7, []scanEvent{at(call, 7), at(result, 8)}, []string{"call", "result"}, 1, false},
		{"subagent tool use", 7, []scanEvent{at(use, 7), at(result, 8)}, []string{"call", "result"}, 1, false},
		{"raw", 7, []scanEvent{at(call, 8), at(result, 8)}, []string{"call", "result"}, 0, false},
		// Neither the result nor a child call in RAW stops the scan.
		{"result and child in raw", 7, []scanEvent{at(call, 5), at(child, 8), at(result, 8)}, []string{"call", "child", "result"}, 3, false},
		{"oldest segment", 3, []scanEvent{at(call, 1), at(result, 4)}, []string{"call", "result"}, 3, true},
		{"never recorded", 3, []scanEvent{at(result, 4)}, []string{"result"}, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := scanStore(t, tc.archives, nil, tc.events...)
			p, got := readCounted(t, s, EventReadQuery{IncludeArchived: true, CallID: id, WithContext: true})
			if p.Incomplete || p.End != tc.end || got.ArchivesOpened != tc.opened || !reflect.DeepEqual(windowIDs(p.Events), tc.ids) {
				t.Fatalf("page=%+v stats=%+v", p, got)
			}
		})
	}
}

func TestIsCallEvent(t *testing.T) {
	for _, tc := range []struct {
		call    string
		kind    wsaudit.Kind
		subkind string
		want    bool
	}{
		{"c", wsaudit.KindToolCall, "", true},
		{"", wsaudit.KindToolCall, "", false},
		{"c", wsaudit.KindToolResult, "", false},
		{"c", wsaudit.KindSubagent, "tool_use", true},
		{"c", wsaudit.KindSubagent, "server_tool_use", true},
		{"c", wsaudit.KindSubagent, "mcp_tool_use", true},
		{"c", wsaudit.KindSubagent, "tool_result", false},
		{"", wsaudit.KindSubagent, "tool_use", false},
	} {
		if got := IsCallEvent(tc.call, tc.kind, tc.subkind); got != tc.want {
			t.Errorf("IsCallEvent(%q, %q, %q)=%v", tc.call, tc.kind, tc.subkind, got)
		}
	}
}
