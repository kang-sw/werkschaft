package wsdashboard

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func auditArchiveFixture(t *testing.T, n int, corrupt bool) (*wsauditstore.Store, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "audit")
	dir := filepath.Join(root+"-archive", "sess")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var path string
	for seq := 1; seq <= n; seq++ {
		path = filepath.Join(dir, fmt.Sprintf("seg-%016d-%d-%032x.jsonl.gz", seq, auditBase.UnixNano()+int64(seq), seq))
		if corrupt {
			if err := os.WriteFile(path, []byte("unopened archive"), 0600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		gz := gzip.NewWriter(f)
		enc := json.NewEncoder(gz)
		if err := enc.Encode(map[string]any{"t": "h", "v": 1, "session": "sess", "state": map[string]any{"history": map[string]any{"generation": "old-generation"}}}); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 3; i++ {
			ev := auditEv(i, wsaudit.KindToolResult, auditBase)
			ev.Out = "needle archived"
			if err := enc.Encode(map[string]any{"t": "e", "e": ev}); err != nil {
				t.Fatal(err)
			}
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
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
	for i := 4; i <= 6; i++ {
		ev := auditEv(i, wsaudit.KindToolResult, auditBase)
		ev.Out = "needle raw"
		if err := s.Append(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, path
}

// The first RAW decode may open one resident segment. A warm query must
// reuse it, and neither query may inspect or decode an archive.
func assertAuditRawQueryIO(t *testing.T, before, after map[string]int64, first bool) {
	t.Helper()
	opens := after["file_io_open_file"] - before["file_io_open_file"]
	var archiveReads int64
	for site, n := range after {
		if strings.HasPrefix(site, "file_io_site:wsauditstore/counted_readers.go:") {
			archiveReads += n - before[site]
		}
	}
	t.Logf("first=%t opens=%d archive reads=%d", first, opens, archiveReads)
	if opens > 1 || (!first && opens != 0) || archiveReads != 0 {
		t.Fatal("unexpected RAW query I/O")
	}
}

func TestAuditSearchRawDefaultNeverOpensThousandsOfArchives(t *testing.T) {
	s, path := auditArchiveFixture(t, 2000, true)
	for _, cold := range []bool{false, true} {
		if cold {
			root := strings.TrimSuffix(filepath.Dir(filepath.Dir(path)), "-archive")
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			var err error
			s, err = wsauditstore.Open(wsauditstore.Options{Root: root, DeferFirstSweep: true, SweepInterval: -1, IdleCheckInterval: -1})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			if err := s.WaitInventory(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		d := auditDaemon(s)
		for query := 0; query < 2; query++ {
			before := wsstate.FileIOCounters()
			ans := auditJSON[auditSearchAnswer](t, d, "/s/sess/audit/search?q=needle", 200)
			if len(ans.Hits) != 3 || ans.ArchivedOmitted != 2000 || ans.IncludeArchived {
				t.Fatal(ans)
			}
			after := wsstate.FileIOCounters()
			assertAuditRawQueryIO(t, before, after, query == 0)
			for _, key := range []string{"file_io_write", "file_io_create_temp", "file_io_mkdir", "file_io_rename"} {
				if after[key] != before[key] {
					t.Fatalf("search wrote %s", key)
				}
			}
		}
	}
}

func TestAuditArchiveSearchPagesAndInspection(t *testing.T) {
	s, path := auditArchiveFixture(t, 1, false)
	d := auditDaemon(s)
	raw := auditJSON[auditSearchAnswer](t, d, "/s/sess/audit/search?q=needle&n=1", 200)
	if len(raw.Hits) != 1 || raw.Hits[0].EventID != "e6" || raw.Next == nil || raw.ArchivedOmitted != 1 {
		t.Fatal(raw)
	}
	auditJSON[map[string]string](t, d, "/s/sess/audit/search?q=needle&n=1&include_archived=1&cursor="+url.QueryEscape(*raw.Next), 400)
	var ids []string
	target := "/s/sess/audit/search?q=needle&n=1&include_archived=1"
	for page := 0; page < 10; page++ {
		ans := auditJSON[auditSearchAnswer](t, d, target, 200)
		if !ans.IncludeArchived || ans.ArchivedOmitted != 0 {
			t.Fatal(ans)
		}
		for _, hit := range ans.Hits {
			ids = append(ids, hit.EventID)
		}
		if ans.Next == nil {
			break
		}
		target = "/s/sess/audit/search?q=needle&n=1&include_archived=1&cursor=" + url.QueryEscape(*ans.Next)
	}
	if !reflect.DeepEqual(ids, []string{"e6", "e5", "e4", "e3", "e2", "e1"}) {
		t.Fatal(ids)
	}
	p := auditJSON[pageOut](t, d, "/s/sess/audit/events?before=e4&n=2", 200)
	sameIDs(t, "archive page", p.ids(), []string{"e2", "e3"})
	if p.End || p.Events[0]["archived"] != true {
		t.Fatal(p)
	}
	before := wsstate.FileIOCounters()
	ev := auditJSON[map[string]any](t, d, "/s/sess/audit/event/e1", 200)
	if ev["archived"] != true || ev["archive_generation"] != "old-generation" || ev["out"] != "needle archived" {
		t.Fatal(ev)
	}
	after := wsstate.FileIOCounters()
	for _, key := range []string{"file_io_write", "file_io_create_temp", "file_io_mkdir", "file_io_rename"} {
		if after[key] != before[key] {
			t.Fatalf("event inspection wrote %s", key)
		}
	}
	cut := auditEv(7, wsaudit.KindCompaction, auditBase)
	if err := s.Append(context.Background(), cut); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	auditJSON[map[string]string](t, d, "/s/sess/audit/search?q=needle&n=1&cursor="+url.QueryEscape(*raw.Next), 410)
	if err := os.WriteFile(path, []byte("corrupt gzip"), 0600); err != nil {
		t.Fatal(err)
	}
	auditJSON[map[string]string](t, d, "/s/sess/audit/event/e1", 503)
	auditJSON[map[string]string](t, d, "/s/sess/audit/search?q=needle&include_archived=1", 503)
	auditJSON[auditSearchAnswer](t, d, "/s/sess/audit/search?q=needle", 200)
}

func TestAuditArchiveSearchUsesSameMatcherAndBudget(t *testing.T) {
	fx := &fixtureAudit{}
	evs := auditSeries(160)
	for i := range evs {
		evs[i].In = "needle first\nneedle second"
		evs[i].Out = "tail NEEDLE\nnone"
	}
	fx.set("sess", wsauditstore.View{Events: evs})
	d := auditDaemon(fx)
	for _, query := range []string{"q=needle&n=7", "q=needle&case=1&n=500", "q=%5Eneedle&regex=1&n=9", "q=needle&kinds=hook&n=5"} {
		raw := auditJSON[auditSearchAnswer](t, d, "/s/sess/audit/search?"+query, 200)
		cold := auditJSON[auditSearchAnswer](t, d, "/s/sess/audit/search?"+query+"&include_archived=1", 200)
		if !reflect.DeepEqual(raw.Hits, cold.Hits) || (raw.Next == nil) != (cold.Next == nil) {
			t.Fatalf("query=%s raw=%+v cold=%+v", query, raw, cold)
		}
		if cold.Next != nil {
			raw2 := auditJSON[auditSearchAnswer](t, d, "/s/sess/audit/search?"+query+"&cursor="+url.QueryEscape(*raw.Next), 200)
			cold2 := auditJSON[auditSearchAnswer](t, d, "/s/sess/audit/search?"+query+"&include_archived=1&cursor="+url.QueryEscape(*cold.Next), 200)
			if !reflect.DeepEqual(raw2.Hits, cold2.Hits) {
				t.Fatal(raw2, cold2)
			}
		}
	}
	for _, q := range []string{"include_archived=yes", "include_archived=1&include_archived=0"} {
		r := auditGet(t, d, http.MethodGet, "/s/sess/audit/search?q=needle&"+q)
		if r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), "include_archived") {
			t.Fatal(r.Code, r.Body.String())
		}
	}
}

func TestAuditArchiveSearchDisambiguatesReusedEventIDs(t *testing.T) {
	s, _ := auditArchiveFixture(t, 2, false)
	d := auditDaemon(s)
	target := "/s/sess/audit/search?q=needle&n=1&include_archived=1"
	var ids []string
	var archived int
	seen := map[string]bool{}
	for page := 0; page < 12; page++ {
		ans := auditJSON[auditSearchAnswer](t, d, target, 200)
		for _, hit := range ans.Hits {
			ids = append(ids, hit.EventID)
			if hit.Archived {
				archived++
				if hit.Generation != "old-generation" {
					t.Fatal(hit)
				}
			}
		}
		if ans.Next == nil {
			break
		}
		if seen[*ans.Next] {
			t.Fatal("search cursor repeated", ans)
		}
		seen[*ans.Next] = true
		target = "/s/sess/audit/search?q=needle&n=1&include_archived=1&cursor=" + url.QueryEscape(*ans.Next)
	}
	if !reflect.DeepEqual(ids, []string{"e6", "e5", "e4", "e3", "e2", "e1", "e3", "e2", "e1"}) || archived != 6 {
		t.Fatal(ids, archived)
	}
}

func TestAuditArchiveSummariesKeepGenerationContext(t *testing.T) {
	call := auditEv(1, wsaudit.KindToolCall, auditBase)
	call.CallID = "same-call"
	result := auditEv(2, wsaudit.KindToolResult, auditBase)
	result.CallID = call.CallID
	page := wsauditstore.EventPage{View: wsauditstore.View{
		Events:  []wsaudit.Envelope{call, call},
		Origins: []wsauditstore.EventOrigin{{Archived: true, Generation: "old"}, {Generation: "new"}},
	}, Context: []wsaudit.Envelope{result}, ContextOrigins: []wsauditstore.EventOrigin{{Archived: true, Generation: "old"}}}
	summaries := pageSummaries(page)
	if len(summaries) != 2 || !reflect.DeepEqual(summaries[0].Attached, []string{result.ID}) || len(summaries[1].Attached) != 0 || summaries[1].DurationMS != nil {
		t.Fatal(summaries)
	}
}

func TestAuditSearchReportsUnknownHistory(t *testing.T) {
	fx := &fixtureAudit{}
	ev := auditEv(1, wsaudit.KindToolResult, auditBase)
	ev.Out = "needle"
	fx.set("sess", wsauditstore.View{Events: []wsaudit.Envelope{ev}, HistoryUnknown: true})
	for _, suffix := range []string{"", "&include_archived=1"} {
		ans := auditJSON[auditSearchAnswer](t, auditDaemon(fx), "/s/sess/audit/search?q=needle"+suffix, 200)
		if !ans.HistoryUnknown || len(ans.Hits) != 1 {
			t.Fatal(ans)
		}
	}
}

func TestAuditEventsArchiveFlagLiveTail(t *testing.T) {
	s, _ := auditArchiveFixture(t, 1, false)
	d := auditDaemon(s)
	for query, flag := range []string{"0", "false"} {
		before := wsstate.FileIOCounters()
		p := auditJSON[pageOut](t, d, "/s/sess/audit/events?after=e4&include_archived="+flag, 200)
		sameIDs(t, "live tail", p.ids(), []string{"e5", "e6"})
		for _, ev := range p.Events {
			if ev["archived"] == true {
				t.Fatal(p)
			}
		}
		assertAuditRawQueryIO(t, before, wsstate.FileIOCounters(), query == 0)
	}
	for _, flag := range []string{"", "&include_archived=1", "&include_archived=true"} {
		p := auditJSON[pageOut](t, d, "/s/sess/audit/events?before=e4"+flag, 200)
		sameIDs(t, "history", p.ids(), []string{"e1", "e2", "e3"})
		if p.Events[0]["archived"] != true {
			t.Fatal(p)
		}
	}
	for _, flag := range []string{"", "invalid"} {
		auditJSON[map[string]string](t, d, "/s/sess/audit/events?include_archived="+flag, 400)
	}
}

func TestAuditEventsCallArchiveFlag(t *testing.T) {
	root := filepath.Join(t.TempDir(), "audit")
	dir := filepath.Join(root+"-archive", "sess")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fmt.Sprintf("seg-%016d-%d-%032x.jsonl.gz", 1, auditBase.UnixNano(), 1))
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	enc := json.NewEncoder(gz)
	if err := enc.Encode(map[string]any{"t": "h", "v": 1, "session": "sess", "state": map[string]any{"history": map[string]any{"generation": "old"}}}); err != nil {
		t.Fatal(err)
	}
	ev := auditEv(1, wsaudit.KindToolCall, auditBase)
	ev.CallID = "call1"
	if err := enc.Encode(map[string]any{"t": "e", "e": ev}); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := wsauditstore.Open(wsauditstore.Options{Root: root, DeferFirstSweep: true, SweepInterval: -1, IdleCheckInterval: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}
	d := auditDaemon(s)
	for _, suffix := range []string{"", "&include_archived=0"} {
		ans := auditJSON[struct {
			Call   map[string]any   `json:"call"`
			Events []map[string]any `json:"events"`
		}](t, d, "/s/sess/audit/events?call=call1"+suffix, 200)
		if suffix == "" && (ans.Call == nil || ans.Call["archived"] != true) {
			t.Fatal("default omitted archived call", ans)
		}
		if suffix != "" && (ans.Call != nil || len(ans.Events) != 0) {
			t.Fatal("RAW-only query included archived call", ans)
		}
	}
	auditJSON[map[string]string](t, d, "/s/sess/audit/events?call=call1&include_archived=invalid", 400)
}
