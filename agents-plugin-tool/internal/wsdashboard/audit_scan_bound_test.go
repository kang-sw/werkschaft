package wsdashboard

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
)

// auditSegmentStore is a cold store holding one archive per element of
// archives, oldest first, then raw as the live segment.
func auditSegmentStore(t *testing.T, archives [][]wsaudit.Envelope, raw ...wsaudit.Envelope) *wsauditstore.Store {
	t.Helper()
	root := filepath.Join(t.TempDir(), "audit")
	dir := filepath.Join(root+"-archive", "sess")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i, evs := range archives {
		seq := i + 1
		seal := auditBase.Add(time.Hour).UnixNano() + int64(seq)
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("seg-%016d-%d-%032x.jsonl.gz", seq, seal, seq)))
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(f)
		enc := json.NewEncoder(gz)
		if err := enc.Encode(map[string]any{"t": "h", "v": 1, "session": "sess", "state": map[string]any{"history": map[string]any{"generation": "old"}}}); err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if err := enc.Encode(map[string]any{"t": "e", "e": ev}); err != nil {
				t.Fatal(err)
			}
		}
		if err := errors.Join(gz.Close(), f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	s, err := wsauditstore.Open(wsauditstore.Options{Root: root, DeferFirstSweep: true, SweepInterval: -1, IdleCheckInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, ev := range raw {
		if err := s.Append(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

// auditOnePerArchive is n archives holding one tool result each, e1 to en.
func auditOnePerArchive(n int) [][]wsaudit.Envelope {
	out := make([][]wsaudit.Envelope, n)
	for i := range out {
		ev := auditEv(i+1, wsaudit.KindToolResult, auditBase.Add(time.Duration(i)*time.Second))
		ev.Out = "needle"
		out[i] = []wsaudit.Envelope{ev}
	}
	return out
}

func auditIDRange(from, to int) []string {
	step := 1
	if to < from {
		step = -1
	}
	var ids []string
	for i := from; i != to+step; i += step {
		ids = append(ids, fmt.Sprintf("e%d", i))
	}
	return ids
}

type boundedOut struct {
	pageOut
	Call       map[string]any `json:"call"`
	Error      string         `json:"error"`
	Incomplete bool           `json:"incomplete"`
	Truncated  bool           `json:"truncated"`
	Position   string         `json:"cursor_position"`
}

func TestAuditCallScanArchivesOpenedIndependentOfDepth(t *testing.T) {
	opened := func(n int) int {
		archives := auditOnePerArchive(n)
		call := auditEv(n+1, wsaudit.KindToolCall, auditBase.Add(time.Hour))
		call.CallID = "call1"
		archives[n-1] = append(archives[n-1], call)
		d := auditDaemon(auditSegmentStore(t, archives))
		var reads wsauditstore.ReadCollector
		req := httptest.NewRequest(http.MethodGet, "/s/sess/audit/events?call=call1", nil)
		req = req.WithContext(wsauditstore.WithReadCollector(req.Context(), &reads))
		rec := httptest.NewRecorder()
		d.handleSessionRoutes(rec, req)
		var ans boundedOut
		if err := json.Unmarshal(rec.Body.Bytes(), &ans); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || ans.Call == nil || strings.Contains(rec.Body.String(), "incomplete") {
			t.Fatal(rec.Code, rec.Body.String())
		}
		return reads.Snapshot().ArchivesOpened
	}
	if few, many := opened(3), opened(30); few == 0 || few != many {
		t.Fatalf("archives opened: %d with 3 archives, %d with 30", few, many)
	}
}

func TestAuditCallArchivedWithRawResult(t *testing.T) {
	call := auditEv(1, wsaudit.KindToolCall, auditBase)
	call.CallID = "call1"
	result := auditEv(2, wsaudit.KindToolResult, auditBase.Add(time.Second))
	result.CallID = call.CallID
	d := auditDaemon(auditSegmentStore(t, [][]wsaudit.Envelope{{call}}, result))
	raw := auditJSON[boundedOut](t, d, "/s/sess/audit/events?call=call1&include_archived=0", 200)
	if raw.Call != nil {
		t.Fatal(raw)
	}
	sameIDs(t, "RAW events", raw.ids(), []string{"e2"})
	both := auditJSON[boundedOut](t, d, "/s/sess/audit/events?call=call1&include_archived=1", 200)
	if both.Call == nil || both.Call["id"] != "e1" || both.Incomplete {
		t.Fatal(both)
	}
	sameIDs(t, "events", both.ids(), []string{"e2"})
}

func TestAuditScanBudgetReportsIncomplete(t *testing.T) {
	d := auditDaemon(auditSegmentStore(t, auditOnePerArchive(20)))
	call := auditJSON[boundedOut](t, d, "/s/sess/audit/events?call=unknown", 200)
	if !call.Incomplete || call.Call != nil {
		t.Fatal(call)
	}
	// A fresh store each time: a scan warms the metadata the next one gets free.
	d = auditDaemon(auditSegmentStore(t, auditOnePerArchive(20)))
	missing := auditJSON[boundedOut](t, d, "/s/sess/audit/event/missing", 404)
	if !missing.Incomplete || missing.Error != errAuditNotFound.Error() {
		t.Fatal(missing)
	}
	d = auditDaemon(auditSegmentStore(t, auditOnePerArchive(20)))
	rare := auditJSON[boundedOut](t, d, "/s/sess/audit/events?kinds=compaction", 200)
	if !rare.Incomplete || rare.End || len(rare.Events) != 0 || rare.Before != "e13" || rare.After != "" {
		t.Fatal(rare)
	}
	// Within the budget the field is absent.
	d = auditDaemon(auditSegmentStore(t, auditOnePerArchive(2)))
	for _, target := range []string{"events?call=unknown", "events?kinds=compaction"} {
		rec := auditGet(t, d, http.MethodGet, "/s/sess/audit/"+target)
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "incomplete") {
			t.Fatal(target, rec.Code, rec.Body.String())
		}
	}
	rec := auditGet(t, d, http.MethodGet, "/s/sess/audit/event/missing")
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "incomplete") {
		t.Fatal(rec.Code, rec.Body.String())
	}
}

// stubPageAudit answers every read with one page.
type stubPageAudit struct {
	*fixtureAudit
	page wsauditstore.EventPage
}

func (f *stubPageAudit) ReadPage(context.Context, string, wsauditstore.EventReadQuery) (wsauditstore.EventPage, error) {
	return f.page, nil
}

// A client asks again after incomplete alone, and never after truncated.
func TestAuditCallAnswerMarks(t *testing.T) {
	for _, tc := range []struct {
		incomplete, truncated bool
		want                  string
	}{
		{false, false, `{"call":null,"events":[]}`},
		{true, false, `{"call":null,"events":[],"incomplete":true}`},
		{false, true, `{"call":null,"events":[],"incomplete":true,"truncated":true}`},
		{true, true, `{"call":null,"events":[],"incomplete":true}`},
	} {
		fx := &stubPageAudit{&fixtureAudit{}, wsauditstore.EventPage{CursorFound: true, Incomplete: tc.incomplete, Truncated: tc.truncated}}
		rec := auditGet(t, &Daemon{log: io.Discard, auditRead: fx}, http.MethodGet, "/s/sess/audit/events?call=c")
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != tc.want {
			t.Errorf("incomplete=%t truncated=%t: %d %s", tc.incomplete, tc.truncated, rec.Code, got)
		}
	}
}

func TestAuditCallLargerThanItsLimit(t *testing.T) {
	body := strings.Repeat("x", 1<<20) // the longest an append stores whole
	event := func(i int, kind wsaudit.Kind) wsaudit.Envelope {
		ev := auditEv(i, kind, auditBase.Add(time.Duration(i)*time.Second))
		ev.CallID, ev.Out = "big", body
		return ev
	}
	var results []wsaudit.Envelope
	for i := 2; i <= 21; i++ {
		results = append(results, event(i, wsaudit.KindToolResult))
	}
	// 16 MiB holds 15 such records, the call among them.
	d := auditDaemon(auditSegmentStore(t, [][]wsaudit.Envelope{{event(1, wsaudit.KindToolCall)}, results}))
	ans := auditJSON[boundedOut](t, d, "/s/sess/audit/events?call=big", 200)
	if !ans.Incomplete || !ans.Truncated || ans.Call == nil || ans.Call["id"] != "e1" {
		t.Fatal(ans.Incomplete, ans.Truncated, ans.Call)
	}
	sameIDs(t, "events", ans.ids(), auditIDRange(8, 21))

	d = auditDaemon(auditSegmentStore(t, nil, append([]wsaudit.Envelope{event(1, wsaudit.KindToolCall)}, results...)...))
	ans = auditJSON[boundedOut](t, d, "/s/sess/audit/events?call=big&include_archived=0", 200)
	if !ans.Incomplete || !ans.Truncated || ans.Call == nil || ans.Call["id"] != "e1" {
		t.Fatal(ans.Incomplete, ans.Truncated, ans.Call)
	}
	sameIDs(t, "RAW events", ans.ids(), auditIDRange(8, 21))
}

func TestAuditCallRepeatReachesPastBudget(t *testing.T) {
	archives := auditOnePerArchive(20)
	call := auditEv(21, wsaudit.KindToolCall, auditBase)
	call.CallID = "deep"
	archives[0] = append(archives[0], call)
	d := auditDaemon(auditSegmentStore(t, archives))
	for request := 1; request <= 3; request++ {
		ans := auditJSON[boundedOut](t, d, "/s/sess/audit/events?call=deep", 200)
		if ans.Call != nil {
			if request == 1 || ans.Call["id"] != "e21" || ans.Incomplete {
				t.Fatal(request, ans)
			}
			return
		}
		if !ans.Incomplete {
			t.Fatal(request, ans)
		}
	}
	t.Fatal("repeated requests never reached the call")
}

func TestAuditIncompletePagesWalkBothWays(t *testing.T) {
	archives := auditOnePerArchive(40)
	var want []string
	for _, i := range []int{1, 2, 19, 39} {
		archives[i-1][0].Kind = wsaudit.KindCompaction
		want = append(want, fmt.Sprintf("e%d", i))
	}
	walk := func(start string, after bool) []string {
		d := auditDaemon(auditSegmentStore(t, archives))
		target := "/s/sess/audit/events?kinds=compaction&n=2"
		param := "before"
		if after {
			param = "after"
		}
		var got []string
		cursor, incompletePages := start, 0
		for range 40 {
			next := target
			if cursor != "" {
				next += "&" + param + "=" + url.QueryEscape(cursor)
			}
			p := auditJSON[boundedOut](t, d, next, 200)
			if after {
				got = append(got, p.ids()...)
			} else {
				got = append(p.ids(), got...)
			}
			if p.Incomplete {
				incompletePages++
				if !after && p.End {
					t.Fatal("incomplete page claims end", p)
				}
			}
			done := !p.Incomplete && (p.End && !after || after && len(p.Events) < 2)
			if done {
				if incompletePages == 0 {
					t.Fatal("the walk never crossed the budget")
				}
				return got
			}
			prev := cursor
			if after {
				cursor = p.After
			} else {
				cursor = p.Before
			}
			if cursor == "" || cursor == prev {
				t.Fatal("walk made no progress", p)
			}
		}
		t.Fatal("walk did not terminate", got)
		return nil
	}
	sameIDs(t, "before walk", walk("", false), want)
	sameIDs(t, "after walk", walk("e1", true), want[1:])
}

// The live segment reuses the IDs at which the scan budget stops either walk.
func TestAuditIncompleteWalkKeepsItsPlace(t *testing.T) {
	archives := auditOnePerArchive(20)
	archives[1][0].Kind, archives[18][0].Kind = wsaudit.KindCompaction, wsaudit.KindCompaction
	var raw []wsaudit.Envelope
	for _, id := range []string{"e9", "e13", "live"} {
		ev := auditEv(30+len(raw), wsaudit.KindHook, auditBase.Add(time.Hour))
		ev.ID = id
		raw = append(raw, ev)
	}
	raw[2].Kind = wsaudit.KindCompaction
	walk := func(param, cursor string, position func(string) string) []string {
		d := auditDaemon(auditSegmentStore(t, archives, raw...))
		var got []string
		pos := ""
		for range 8 {
			q := url.Values{"kinds": {"compaction"}}
			if cursor != "" {
				q.Set(param, cursor)
			}
			if pos != "" {
				q.Set("cursor_position", pos)
			}
			p := auditJSON[boundedOut](t, d, "/s/sess/audit/events?"+q.Encode(), 200)
			if (p.Position != "") != p.Incomplete {
				t.Fatal(p)
			}
			pos = position(p.Position)
			if param == "after" {
				got, cursor = append(got, p.ids()...), p.After
			} else {
				got, cursor = append(p.ids(), got...), p.Before
			}
			if !p.Incomplete {
				break
			}
		}
		return got
	}
	same := func(p string) string { return p }
	want := []string{"e2", "e19", "live"}
	sameIDs(t, "before walk", walk("before", "", same), want)
	sameIDs(t, "after walk", walk("after", "e1", same), want)

	// A position of another inventory counts as none, so the ID alone decides:
	// forwards it finds the live occurrence and passes over the archives between.
	none := func(string) string { return "" }
	for _, tc := range []struct{ param, start, stale string }{
		{"before", "", "a:1:1:1"}, {"before", "", "r:99:1"}, {"after", "e1", "r:99:1"},
	} {
		bare := walk(tc.param, tc.start, none)
		if slices.Equal(bare, want) {
			t.Fatal(tc.param, "the walk meets no repeated ID")
		}
		stale := func(p string) string {
			if p == "" {
				return ""
			}
			return tc.stale
		}
		sameIDs(t, tc.param+" with the stale position "+tc.stale, walk(tc.param, tc.start, stale), bare)
	}
	// A deleted archive proves that the live occurrence is another event, so a
	// forward walk has to start over.
	d := auditDaemon(auditSegmentStore(t, archives, raw...))
	p := auditJSON[boundedOut](t, d, "/s/sess/audit/events?kinds=compaction&after=e1", 200)
	if !p.Incomplete || !wsauditstore.ArchivedPosition(p.Position) {
		t.Fatal(p)
	}
	gone := auditJSON[map[string]string](t, d, "/s/sess/audit/events?kinds=compaction&after="+p.After+"&cursor_position=a:1:1:1", 410)
	if gone["error"] != "stale_cursor" {
		t.Fatal(gone)
	}
}

func TestAuditWholeHistoryReadersPastBudget(t *testing.T) {
	const n = 20
	fresh := func() (*Daemon, transcriptScope) {
		s := auditSegmentStore(t, auditOnePerArchive(n))
		return auditDaemon(s), transcriptScope{id: "sess", audit: s}
	}
	ctx := context.Background()

	d, _ := fresh()
	search := auditJSON[auditSearchAnswer](t, d, "/s/sess/audit/search?q=needle&include_archived=1&n=500", 200)
	var hits []string
	for _, hit := range search.Hits {
		hits = append(hits, hit.EventID)
	}
	sameIDs(t, "archived search", hits, auditIDRange(n, 1))

	_, sc := fresh()
	oldest, found, _, err := auditOldest(ctx, sc.audit, sc.id, transcriptAuditQuery(1))
	if err != nil || !found || oldest.id() != "e1" {
		t.Fatal(oldest.id(), found, err)
	}
	_, sc = fresh()
	ref, found, err := auditFind(ctx, sc.audit, sc.id, "e1")
	if err != nil || !found || ref.id() != "e1" {
		t.Fatal(ref.id(), found, err)
	}

	ids := func(recs []tsRec) []string {
		var out []string
		for _, r := range recs {
			out = append(out, r.rec.ID)
		}
		return out
	}
	d, sc = fresh()
	pg, err := d.transcriptAuditPage(ctx, sc, nil, "", 0, 0, 3)
	if err != nil || pg.evicted {
		t.Fatal(pg, err)
	}
	sameIDs(t, "read from the start", ids(pg.recs), auditIDRange(1, 3))
	d, sc = fresh()
	pg, err = d.transcriptAuditPage(ctx, sc, nil, "e2", 1, 1, 3)
	if err != nil || pg.evicted {
		t.Fatal(pg, err)
	}
	sameIDs(t, "read around", ids(pg.recs), auditIDRange(1, 3))

	for _, newest := range []bool{true, false} {
		d, sc = fresh()
		res, err := d.transcriptAuditScan(ctx, sc, transcriptAuditQuery(transcriptAuditPage), "", "", newest, []string{"needle"}, n+1)
		if err != nil || !res.end {
			t.Fatal(newest, res.end, err)
		}
		var got []string
		for _, c := range res.hits {
			got = append(got, c.hit.ID)
		}
		want := auditIDRange(1, n)
		if newest {
			slices.Reverse(want)
		}
		sameIDs(t, fmt.Sprintf("transcript search newest=%t", newest), got, want)
	}
}

// incompleteAudit answers every read as a scan stopped by its budget.
type incompleteAudit struct {
	*fixtureAudit
	bounds []wsauditstore.ScanBound
}

func (f *incompleteAudit) ReadPage(_ context.Context, _ string, q wsauditstore.EventReadQuery) (wsauditstore.EventPage, error) {
	f.bounds = append(f.bounds, q.Scan)
	return wsauditstore.EventPage{CursorFound: true, Incomplete: true}, nil
}

func TestAuditWholeHistoryReadersRejectIncompletePages(t *testing.T) {
	fx := &incompleteAudit{fixtureAudit: &fixtureAudit{}}
	d := &Daemon{log: io.Discard, auditRead: fx}
	sc := transcriptScope{id: "sess", audit: fx}
	ctx := context.Background()
	fails := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, errAuditScanIncomplete) || !errors.Is(err, wsauditstore.ErrUnavailable) {
			t.Fatalf("%s: %v", what, err)
		}
	}

	auditJSON[map[string]string](t, d, "/s/sess/audit/search?q=needle&include_archived=1", 503)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	stream := auditPageStream{reader: fx, session: "sess", cursor: &searchPos{ID: "e1"}}
	_, _, err := stream.next(req)
	fails("search cursor", err)
	if stream.end {
		t.Fatal("incomplete search claims end")
	}

	_, found, err := readAuditCursor(ctx, fx, "sess", transcriptAuditQuery(1), "e1", "", true)
	fails("readAuditCursor", err)
	_, oldestFound, _, err := auditOldest(ctx, fx, "sess", transcriptAuditQuery(1))
	fails("auditOldest", err)
	_, findFound, err := auditFind(ctx, fx, "sess", "e1")
	fails("auditFind", err)
	if found || oldestFound || findFound {
		t.Fatal(found, oldestFound, findFound)
	}

	for what, run := range map[string]func() (readPage, error){
		"read cursor": func() (readPage, error) {
			return d.transcriptAuditPage(ctx, sc, &transcriptCursor{ID: "e1"}, "", 0, 0, 3)
		},
		"read id":    func() (readPage, error) { return d.transcriptAuditPage(ctx, sc, nil, "e1", 1, 1, 3) },
		"read start": func() (readPage, error) { return d.transcriptAuditPage(ctx, sc, nil, "", 0, 0, 3) },
	} {
		pg, err := run()
		fails(what, err)
		if pg.evicted {
			t.Fatal(what, "claims eviction")
		}
	}
	for _, from := range []struct {
		id     string
		newest bool
	}{{"", true}, {"", false}, {"e1", true}} {
		res, err := d.transcriptAuditScan(ctx, sc, transcriptAuditQuery(1), from.id, "", from.newest, nil, 1)
		fails("transcript search", err)
		if res.end {
			t.Fatal("incomplete scan claims end")
		}
	}
	if d.transcriptExpired(ctx, sc) {
		t.Fatal("incomplete page read as expiry")
	}
	if cuts := d.transcriptCuts(ctx, sc); len(cuts) != 0 {
		t.Fatal(cuts)
	}
	for i, bound := range fx.bounds {
		if bound != wsauditstore.ScanWholeHistory {
			t.Fatalf("read %d used bound %d", i, bound)
		}
	}
}
