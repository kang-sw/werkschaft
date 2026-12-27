package wsdashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// latencyLiveRequest is latencyRequest without the canceled context, so an
// audit read runs to completion.
func latencyLiveRequest(t *testing.T, d *Daemon, target string) (serverLatencyEntry, int) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://localhost"+target, nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Host = "localhost"
	value, err := d.localhostCookieValue()
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: localhostCookieName, Value: value})
	rec := httptest.NewRecorder()
	d.Handler().ServeHTTP(rec, req)
	entries := d.latencyLog.Snapshot()
	if len(entries) == 0 {
		t.Fatalf("GET %s recorded nothing (%d %s)", target, rec.Code, rec.Body.String())
	}
	return entries[0], rec.Code
}

func auditCounters(e serverLatencyEntry) []int64 {
	return []int64{e.QueueWaitMS, int64(e.Attempts), int64(e.SegmentsVisited), int64(e.ArchivesOpened), e.BytesInflated}
}

func TestLatencyAuditRequestRecordsScanCounters(t *testing.T) {
	store, _ := auditArchiveFixture(t, 1, false)
	f := startPageFixture(t, func(o *DaemonOptions) { o.auditRead = store })
	f.d.latencyLog.now = newLatencyClock(time.Second).now

	e, code := latencyLiveRequest(t, f.d, "/s/sess/audit/events?include_archived=1")
	if code != http.StatusOK || e.Route != "/s/{session}/audit/events" {
		t.Fatalf("code=%d entry=%#v", code, e)
	}
	// One archive and the RAW tail; the cold archive is opened once for both
	// metadata and bodies.
	if e.Attempts != 1 || e.SegmentsVisited != 2 || e.ArchivesOpened != 1 || e.BytesInflated <= 0 || e.Phases != nil {
		t.Fatalf("counters=%#v", e)
	}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"attempts":1`, `"segments_visited":2`, `"archives_opened":1`, `"bytes_inflated":`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("entry JSON misses %s: %s", key, raw)
		}
	}

	next, _ := latencyLiveRequest(t, f.d, "/api/alerts/history")
	if next.Route != "/api/alerts/history" || !reflect.DeepEqual(auditCounters(next), make([]int64, 5)) {
		t.Fatalf("non-audit entry=%#v", next)
	}
	raw, err = json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"queue_wait_ms", "attempts", "segments_visited", "archives_opened", "bytes_inflated", "phases"} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("non-audit entry JSON holds %s: %s", key, raw)
		}
	}
}

func TestLatencyFragmentRecordsPhases(t *testing.T) {
	f := startPageFixture(t)
	f.d.latencyLog.now = newLatencyClock(time.Second).now

	e, code := latencyLiveRequest(t, f.d, "/s/livesession/fragment")
	if code != http.StatusOK || e.Route != "/s/{session}/fragment" {
		t.Fatalf("code=%d entry=%#v", code, e)
	}
	declared := strings.Fields(fragmentServerTimingNames)
	if _, ok := e.Phases["total"]; !ok || len(e.Phases) != len(declared) {
		t.Fatalf("phases=%v", e.Phases)
	}
	for name, ms := range e.Phases {
		if !slices.Contains(declared, name) || ms < 0 {
			t.Fatalf("phase %q=%v", name, ms)
		}
	}
	if !reflect.DeepEqual(auditCounters(e), make([]int64, 5)) {
		t.Fatalf("non-audit counters=%#v", e)
	}
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "desc") {
		t.Fatalf("entry JSON holds a description: %s", raw)
	}
}

// The collector handed to the pooled writer is gone before the writer can
// serve another request, and a request without that writer is not counted.
func TestLatencyReadCollectorDoesNotOutliveRequest(t *testing.T) {
	d := &Daemon{}
	d.latencyLog.now = newLatencyClock(time.Second).now
	req := httptest.NewRequest(http.MethodGet, "/s/livesession/audit/events", nil)
	req.Pattern = "/s/"
	var writer *latencyWriter
	d.serveTimed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writer = w.(*latencyWriter)
		if withReadCollector(&webTrackWriter{ResponseWriter: w}, r) == r || writer.reads == nil {
			t.Error("collector did not reach the latency writer through Unwrap")
		}
	}), httptest.NewRecorder(), req)
	if writer == nil || writer.reads != nil {
		t.Fatal("pooled writer kept a collector")
	}
	if withReadCollector(httptest.NewRecorder(), req) != req {
		t.Fatal("an untimed request was instrumented")
	}
}

func TestServerTimingPhases(t *testing.T) {
	long := strings.Repeat("n", latencyPhaseNameMax+1)
	edge := strings.Repeat("e", latencyPhaseNameMax)
	for _, tc := range []struct {
		name   string
		values []string
		want   map[string]float64
	}{
		{"none", nil, nil},
		{"empty", []string{""}, nil},
		{"durations", []string{"a;dur=1.50, b ; dur = 0", "c;DUR=2"}, map[string]float64{"a": 1.5, "b": 0, "c": 2}},
		{"quoted desc", []string{`a;desc="x, y;dur=9 \"q\", z;dur=8";dur=3, b;dur=4;desc="\\"`}, map[string]float64{"a": 3, "b": 4}},
		{"unterminated quote", []string{`a;dur=1, b;desc="open, c;dur=2`}, map[string]float64{"a": 1}},
		{"rejected", []string{`no-dur, neg;dur=-1, nan;dur=NaN, inf;dur=+Inf, huge;dur=1e999, word;dur=x, bad name;dur=1, "q";dur=1, ` + long + `;dur=1`}, nil},
		{"name bound", []string{edge + ";dur=1"}, map[string]float64{edge: 1}},
		{"first wins", []string{"a;dur=1;dur=2, a;dur=3"}, map[string]float64{"a": 1}},
	} {
		if got := serverTimingPhases(tc.values); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: phases=%v want %v", tc.name, got, tc.want)
		}
	}
	var many []string
	for i := range latencyPhaseMax + 5 {
		many = append(many, fmt.Sprintf("p%d;dur=1", i))
	}
	if got := serverTimingPhases([]string{strings.Join(many, ",")}); len(got) != latencyPhaseMax {
		t.Fatalf("phase count=%d", len(got))
	}
}
