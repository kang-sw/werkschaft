package wsdashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// latencyFakeClock is the serverLatencyRing.now seam: every read advances by
// step, and a handler may advance it further, so durations need no sleep.
type latencyFakeClock struct {
	mu    sync.Mutex
	t     time.Time
	step  time.Duration
	calls int
}

func newLatencyClock(step time.Duration) *latencyFakeClock {
	return &latencyFakeClock{t: time.Date(2026, 12, 14, 7, 0, 0, 0, time.UTC), step: step}
}

func (c *latencyFakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	c.t = c.t.Add(c.step)
	return c.t
}

func (c *latencyFakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func (c *latencyFakeClock) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// latencyRequest runs one request through d.Handler() from a local viewer
// carrying the localhost cookie (when cookie is set) and extra headers.
func latencyRequest(t *testing.T, d *Daemon, method, target string, cookie bool, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://localhost"+target, strings.NewReader("{}"))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Host = "localhost"
	if cookie {
		value, err := d.localhostCookieValue()
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: localhostCookieName, Value: value})
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	ctx, cancel := context.WithCancel(req.Context())
	cancel() // a stream route returns after its first render
	rec := httptest.NewRecorder()
	d.Handler().ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

func TestLatencyRingWrapNewestFirstAndClear(t *testing.T) {
	var ring serverLatencyRing // zero value is usable
	if got := ring.Snapshot(); got == nil || len(got) != 0 {
		t.Fatalf("empty snapshot=%#v", got)
	}
	for i := 0; i < serverLatencyCapacity+3; i++ {
		ring.record(serverLatencyEntry{Route: fmt.Sprintf("r%d", i)})
	}
	got := ring.Snapshot()
	if len(got) != serverLatencyCapacity {
		t.Fatalf("len=%d", len(got))
	}
	for i, e := range got {
		if want := fmt.Sprintf("r%d", serverLatencyCapacity+2-i); e.Route != want {
			t.Fatalf("entry %d=%q want %q", i, e.Route, want)
		}
	}
	if removed := ring.Clear(); removed != serverLatencyCapacity {
		t.Fatalf("removed=%d", removed)
	}
	if got := ring.Snapshot(); got == nil || len(got) != 0 {
		t.Fatalf("cleared snapshot=%#v", got)
	}
	if removed := ring.Clear(); removed != 0 {
		t.Fatalf("second clear removed=%d", removed)
	}
	ring.record(serverLatencyEntry{Route: "after"})
	if got := ring.Snapshot(); len(got) != 1 || got[0].Route != "after" {
		t.Fatalf("after clear=%#v", got)
	}
}

func TestLatencyThresholdBoundary(t *testing.T) {
	d := &Daemon{}
	for _, tc := range []struct {
		took   time.Duration
		record bool
	}{{399 * time.Millisecond, false}, {400 * time.Millisecond, true}} {
		clock := newLatencyClock(0)
		d.latencyLog.now = clock.now
		req := httptest.NewRequest(http.MethodGet, "/api/alerts/history", nil)
		req.Pattern = "/api/alerts/history"
		rec := httptest.NewRecorder()
		d.serveTimed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			clock.advance(tc.took)
			w.WriteHeader(http.StatusAccepted)
		}), rec, req)
		got := d.latencyLog.Snapshot()
		if (len(got) == 1) != tc.record {
			t.Fatalf("took=%v entries=%#v", tc.took, got)
		}
		if !tc.record {
			continue
		}
		e := got[0]
		end := time.Date(2026, 12, 14, 7, 0, 0, int(400*time.Millisecond), time.UTC)
		want := serverLatencyEntry{Route: "/api/alerts/history", Method: "GET", Status: http.StatusAccepted,
			DurationMS: 400, CompletedAt: "2026-12-14T07:00:00.400Z", CompletedMS: end.UnixMilli()}
		if !reflect.DeepEqual(e, want) {
			t.Fatalf("entry=%#v want %#v", e, want)
		}
	}
}

func TestLatencyStatusAndMethodCapture(t *testing.T) {
	d := &Daemon{}
	d.latencyLog.now = newLatencyClock(time.Second).now
	for _, tc := range []struct {
		name    string
		method  string
		handler func(http.ResponseWriter)
		status  int
		wantM   string
	}{
		{"implicit", http.MethodGet, func(http.ResponseWriter) {}, 200, "GET"},
		{"write", http.MethodPost, func(w http.ResponseWriter) { _, _ = w.Write([]byte("x")) }, 200, "POST"},
		{"explicit", http.MethodDelete, func(w http.ResponseWriter) { w.WriteHeader(503); w.WriteHeader(200) }, 503, "DELETE"},
		{"informational", http.MethodGet, func(w http.ResponseWriter) { w.WriteHeader(103); w.WriteHeader(201) }, 201, "GET"},
		{"odd method", "PROPFIND", func(http.ResponseWriter) {}, 200, "OTHER"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d.latencyLog.Clear()
			req := httptest.NewRequest(tc.method, "/rail/usage", nil)
			d.serveTimed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { tc.handler(w) }), httptest.NewRecorder(), req)
			got := d.latencyLog.Snapshot()
			if len(got) != 1 || got[0].Status != tc.status || got[0].Method != tc.wantM || got[0].Route != "(unmatched)" {
				t.Fatalf("entries=%#v", got)
			}
		})
	}
}

func TestLatencySkipsEventStreamAndHijack(t *testing.T) {
	d := &Daemon{}
	d.latencyLog.now = newLatencyClock(time.Second).now
	req := httptest.NewRequest(http.MethodGet, "/companion/studio/watch", nil)
	d.serveTimed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "Text/Event-Stream; charset=utf-8")
		w.WriteHeader(200)
	}), httptest.NewRecorder(), req)
	if got := d.latencyLog.Snapshot(); len(got) != 0 {
		t.Fatalf("event stream recorded %#v", got)
	}

	server, client := net.Pipe()
	t.Cleanup(func() { _ = server.Close(); _ = client.Close() })
	under := &latencyHijackWriter{ResponseRecorder: httptest.NewRecorder(), conn: server}
	var wrapper *latencyWriter
	d.serveTimed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wrapper = w.(*latencyWriter)
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Error("wrapper lost http.Hijacker")
			return
		}
		conn, _, err := hj.Hijack()
		if err != nil || conn != server {
			t.Errorf("hijack conn=%v err=%v", conn, err)
		}
	}), under, req)
	if got := d.latencyLog.Snapshot(); len(got) != 0 {
		t.Fatalf("hijacked request recorded %#v", got)
	}
	// The pool path clears ResponseWriter before Put; a hijacked wrapper is
	// abandoned with it intact.
	if wrapper == nil || !wrapper.hijacked || wrapper.ResponseWriter != under {
		t.Fatalf("hijacked wrapper was re-pooled: %#v", wrapper)
	}
}

type latencyHijackWriter struct {
	*httptest.ResponseRecorder
	conn net.Conn
}

func (w *latencyHijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, bufio.NewReadWriter(bufio.NewReader(w.conn), bufio.NewWriter(w.conn)), nil
}

type latencyReaderFromWriter struct {
	*httptest.ResponseRecorder
	readFrom int
}

func (w *latencyReaderFromWriter) ReadFrom(src io.Reader) (int64, error) {
	w.readFrom++
	return io.Copy(w.ResponseRecorder, src)
}

type latencyFlushErrorWriter struct {
	*httptest.ResponseRecorder
	err error
}

func (w *latencyFlushErrorWriter) FlushError() error { return w.err }

func TestLatencyWriterPreservesOptionalInterfaces(t *testing.T) {
	d := &Daemon{}
	req := httptest.NewRequest(http.MethodGet, "/rail/usage", nil)
	serve := func(under http.ResponseWriter, h func(http.ResponseWriter)) {
		d.serveTimed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := w.(*latencyWriter); !ok {
				t.Fatalf("eligible request not wrapped: %T", w)
			}
			h(w)
		}), under, req)
	}

	rec := httptest.NewRecorder()
	serve(rec, func(w http.ResponseWriter) {
		if u, ok := w.(interface{ Unwrap() http.ResponseWriter }); !ok || u.Unwrap() != rec {
			t.Error("Unwrap lost")
		}
		f, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("http.Flusher lost")
		}
		f.Flush()
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("controller flush: %v", err)
		}
		// ResponseRecorder cannot hijack: the wrapper reports ErrNotSupported.
		if _, _, err := w.(http.Hijacker).Hijack(); !errors.Is(err, http.ErrNotSupported) {
			t.Errorf("hijack err=%v", err)
		}
		if _, err := io.WriteString(w, "s|"); err != nil {
			t.Error(err)
		}
		// The recorder has no ReaderFrom: the fallback copies without recursion.
		if n, err := w.(io.ReaderFrom).ReadFrom(strings.NewReader("copied")); n != 6 || err != nil {
			t.Errorf("fallback ReadFrom n=%d err=%v", n, err)
		}
	})
	if !rec.Flushed || rec.Body.String() != "s|copied" {
		t.Fatalf("flushed=%v body=%q", rec.Flushed, rec.Body.String())
	}

	rf := &latencyReaderFromWriter{ResponseRecorder: httptest.NewRecorder()}
	serve(rf, func(w http.ResponseWriter) {
		if n, err := w.(io.ReaderFrom).ReadFrom(strings.NewReader("abc")); n != 3 || err != nil {
			t.Errorf("ReadFrom n=%d err=%v", n, err)
		}
	})
	if rf.readFrom != 1 || rf.Body.String() != "abc" {
		t.Fatalf("underlying ReadFrom calls=%d body=%q", rf.readFrom, rf.Body.String())
	}

	sentinel := errors.New("flush boom")
	fe := &latencyFlushErrorWriter{ResponseRecorder: httptest.NewRecorder(), err: sentinel}
	serve(fe, func(w http.ResponseWriter) {
		if err := http.NewResponseController(w).Flush(); !errors.Is(err, sentinel) {
			t.Fatalf("controller Flush() err=%v want %v", err, sentinel)
		}
	})
}

// latencyNopWriter is a preallocated ResponseWriter that allocates nothing.
type latencyNopWriter struct{ h http.Header }

func (w *latencyNopWriter) Header() http.Header         { return w.h }
func (w *latencyNopWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *latencyNopWriter) WriteHeader(int)             {}
func (w *latencyNopWriter) Flush()                      {}

type latencyNonFlusherWriter struct{ h http.Header }

func (w *latencyNonFlusherWriter) Header() http.Header         { return w.h }
func (w *latencyNonFlusherWriter) Write(p []byte) (int, error) { return len(p), nil }
func (w *latencyNonFlusherWriter) WriteHeader(int)             {}

func TestLatencyNonFlusherWriterNotWrappedAndDaemonCurlFailsFast(t *testing.T) {
	d := &Daemon{}
	clock := newLatencyClock(time.Second)
	d.latencyLog.now = clock.now
	req := httptest.NewRequest(http.MethodGet, "/api/alerts/history", nil)
	nonFlusher := &latencyNonFlusherWriter{h: http.Header{}}
	d.serveTimed(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := w.(http.Flusher); ok {
			t.Fatalf("non-Flusher writer was wrapped: %T", w)
		}
		if w != nonFlusher {
			t.Fatalf("expected original writer, got %T", w)
		}
		w.WriteHeader(http.StatusOK)
	}), nonFlusher, req)
	if n := clock.count(); n != 0 {
		t.Fatalf("non-Flusher writer was timed (clock reads=%d)", n)
	}
	if got := d.latencyLog.Snapshot(); len(got) != 0 {
		t.Fatalf("non-Flusher writer recorded %#v", got)
	}

	f := startPageFixture(t)
	f.d.latencyLog.now = newLatencyClock(time.Second).now
	resp, err := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{
		Method: http.MethodGet,
		Path:   sceneryPacksRoute + "/events",
	})
	if err != nil {
		t.Fatalf("DaemonCurl error: %v", err)
	}
	if resp.Status != http.StatusInternalServerError {
		t.Fatalf("DaemonCurl streaming route status=%d body=%q want 500", resp.Status, resp.Body)
	}
	if got := f.d.latencyLog.Snapshot(); len(got) != 0 {
		t.Fatalf("DaemonCurl streaming route recorded %#v", got)
	}
}

func TestLatencyFastPathZeroAllocs(t *testing.T) {
	d := &Daemon{}
	body := []byte("ok")
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	})
	w := &latencyNopWriter{h: http.Header{}}
	eligible := httptest.NewRequest(http.MethodGet, "/s/livesession/fragment", nil)
	bypassed := httptest.NewRequest(http.MethodGet, "/events", nil)
	if !latencyEligible(eligible) || latencyEligible(bypassed) {
		t.Fatal("classifier fixture mismatch")
	}
	for _, req := range []*http.Request{eligible, bypassed} {
		d.serveTimed(next, w, req) // warm the pool
		allocs := testing.AllocsPerRun(200, func() { d.serveTimed(next, w, req) })
		if latencyRaceEnabled {
			t.Logf("%s allocs=%v (not asserted: race sync.Pool drops items)", req.URL.Path, allocs)
			continue
		}
		if allocs != 0 {
			t.Fatalf("%s allocs=%v", req.URL.Path, allocs)
		}
	}
	if got := d.latencyLog.Snapshot(); len(got) != 0 {
		t.Fatalf("fast requests recorded %#v", got)
	}
}

func TestLatencyRouteNormalization(t *testing.T) {
	for _, tc := range []struct{ pattern, path, want string }{
		{"", "/nowhere", "(unmatched)"},
		{"/api/alerts/history", "/api/alerts/history", "/api/alerts/history"},
		{"GET /api/x/{id}", "/api/x/secretid", "/api/x/{id}"},
		{"POST example.com/api/y", "/api/y", "/api/y"},
		{"/", "/", "/"},
		{"/", "/secret.txt", "/*"},
		{"/s/", "/s/livesession", "/s/{session}"},
		{"/s/", "/s/dashboard-abc123.js", "/s/{asset}"},
		{"/s/", "/s/livesession/fragment", "/s/{session}/fragment"},
		{"/s/", "/s/livesession/board/topics", "/s/{session}/board/topics"},
		{"/s/", "/s/livesession/board/secretpanel", "/s/{session}/board/*"},
		{"/s/", "/s/livesession/file", "/s/{session}/file"},
		{"/s/", "/s/livesession/fs/stat", "/s/{session}/fs/stat"},
		{"/s/", "/s/livesession/fs/cap/secretcapability", "/s/{session}/fs/cap/*"},
		{"/s/", "/s/livesession/fs/secretop", "/s/{session}/fs/*"},
		{"/s/", "/s/livesession/git", "/s/{session}/git"},
		{"/s/", "/s/livesession/git/push", "/s/{session}/git/push"},
		{"/s/", "/s/livesession/git/commit/0123abcd/diff", "/s/{session}/git/commit/{commit}/diff"},
		{"/s/", "/s/livesession/git/secretaction", "/s/{session}/git/*"},
		{"/s/", "/s/livesession/attachment/secret.png", "/s/{session}/attachment/*"},
		{"/s/", "/s/livesession/mini-chat/send", "/s/{session}/mini-chat/send"},
		{"/s/", "/s/livesession/mini-chat/secretop", "/s/{session}/mini-chat/*"},
		{"/s/", "/s/livesession/audit/events", "/s/{session}/audit/events"},
		{"/s/", "/s/livesession/audit/search", "/s/{session}/audit/search"},
		{"/s/", "/s/livesession/audit/event/secretevent", "/s/{session}/audit/event/{id}"},
		{"/s/", "/s/livesession/audit/event/secret/tail", "/s/{session}/audit/event/{id}"},
		{"/s/", "/s/livesession/audit/event/", "/s/{session}/audit/*"},
		{"/s/", "/s/livesession/audit/events/secrettail", "/s/{session}/audit/*"},
		{"/s/", "/s/livesession/audit/secrettail", "/s/{session}/audit/*"},
		{"/s/", "/s/livesession/secret/tail", "/s/{session}/*"},
		{"/s/", "/s/livesession/secrettail", "/s/{session}/*"},
		{"/w/", "/w/secretworktree", "/w/{worktree}"},
		{"/w/", "/w/secretworktree/more", "/w/{worktree}/*"},
		{"/api/alerts/", "/api/alerts/secretid/dismiss", "/api/alerts/{id}/dismiss"},
		{"/api/alerts/", "/api/alerts/secretid/run", "/api/alerts/{id}/run"},
		{"/api/alerts/", "/api/alerts/secretid/secretaction", "/api/alerts/*"},
		{"/api/insights/jobs/", "/api/insights/jobs/secretid", "/api/insights/jobs/{id}"},
		{"/api/insights/reports/", "/api/insights/reports/secretid", "/api/insights/reports/{id}"},
		{"/api/config/transfer/", "/api/config/transfer/secret", "/api/config/transfer/*"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path+"?token=querysecret", nil)
		req.Pattern = tc.pattern
		if got := latencyRoute(req); got != tc.want {
			t.Errorf("pattern=%q path=%q route=%q want %q", tc.pattern, tc.path, got, tc.want)
		}
		if got := latencyRoute(req); strings.Contains(got, "secret") {
			t.Errorf("route %q leaks a raw segment", got)
		}
	}
	// Only the presence of call splits the events label, and only there.
	for _, tc := range []struct{ target, want string }{
		{"/s/livesession/audit/events?call=secretcall", "/s/{session}/audit/events?call"},
		{"/s/livesession/audit/events?include_archived=0&call=", "/s/{session}/audit/events?call"},
		{"/s/livesession/audit/events?recall=secretcall&before=call", "/s/{session}/audit/events"},
		{"/s/livesession/audit/search?call=secretcall", "/s/{session}/audit/search"},
		{"/s/livesession/audit/event/secretevent?call=secretcall", "/s/{session}/audit/event/{id}"},
		{"/s/livesession/audit/secrettail?call=secretcall", "/s/{session}/audit/*"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.target, nil)
		req.Pattern = "/s/"
		if got := latencyRoute(req); got != tc.want {
			t.Errorf("target=%q route=%q want %q", tc.target, got, tc.want)
		}
	}
}

// TestLatencyExclusionsThroughHandler drives the daemon's real handler with a
// clock that makes every timed request slow: a bypassed request reads the
// clock zero times and records nothing, while a dashboard route records.
func TestLatencyExclusionsThroughHandler(t *testing.T) {
	f := startPageFixture(t, func(o *DaemonOptions) { o.Pprof = true })
	clock := newLatencyClock(time.Second)
	f.d.latencyLog.now = clock.now
	sse := map[string]string{"Accept": "text/event-stream"}
	for _, tc := range []struct {
		name, method, target string
		cookie               bool
		headers              map[string]string
	}{
		{"runtime fetch (exempt)", http.MethodPost, RuntimeFetchPath, false, nil},
		{"nudge (exempt)", http.MethodPost, "/nudge", false, nil},
		{"extension webhook (exempt)", http.MethodPost, "/api/ext/extid/webhook/hooksecret/x", false, nil},
		{"holders", http.MethodGet, "/holders", true, nil},
		{"holder stop", http.MethodPost, "/holders/guardtest/stop", true, map[string]string{"Origin": "http://localhost"}},
		{"pprof", http.MethodGet, "/debug/pprof/", true, nil},
		{"bearer", http.MethodGet, "/api/alerts/history", true, map[string]string{"Authorization": "Bearer endpointsecret"}},
		{"bearer lowercase", http.MethodGet, "/api/alerts/history", true, map[string]string{"Authorization": "bearer endpointsecret"}},
		{"index events", http.MethodGet, "/events", true, nil},
		{"rail events", http.MethodGet, railEventsRoute, true, nil},
		{"session events", http.MethodGet, "/s/livesession/events", true, nil},
		{"scenery pack events", http.MethodGet, sceneryPacksRoute + "/events", true, nil},
		{"companion studio events", http.MethodGet, companionStudioRoute + "/events", true, nil},
		{"ext chat events", http.MethodGet, "/api/ext/chat/events", true, nil},
		{"pi native login events", http.MethodGet, accountPrefix + "pi/native-login/events", true, nil},
		{"pi login ws", http.MethodGet, accountPrefix + "pi/login/ws", true, nil},
		{"other account events", http.MethodGet, accountPrefix + "other/events", true, nil},
		{"other account ws", http.MethodGet, accountPrefix + "other/ws", true, nil},
		{"remote local ws", http.MethodGet, remoteChatPrefix + "local/ws", true, nil},
		{"eventsource accept", http.MethodGet, "/api/alerts/history", true, sse},
		{"websocket upgrade", http.MethodGet, "/api/alerts/history", true, map[string]string{"Upgrade": "websocket", "Connection": "Upgrade"}},
		{"terminals", http.MethodGet, "/s/livesession/terminals", true, nil},
		{"terminal ws", http.MethodGet, "/s/livesession/terminals/hguardtest/ws", true, nil},
		{"fs watch", http.MethodGet, "/s/livesession/fs/watch", true, nil},
		{"proxy", http.MethodGet, ProxyPath, true, nil},
		{"latency log itself", http.MethodGet, ServerLatencyLogPath, true, nil},
		{"latency log clear", http.MethodDelete, ServerLatencyLogPath, true, map[string]string{"Origin": "http://localhost"}},
	} {
		latencyRequest(t, f.d, tc.method, tc.target, tc.cookie, tc.headers)
		if n := clock.count(); n != 0 {
			t.Fatalf("%s: timed (clock reads=%d)", tc.name, n)
		}
		if got := f.d.latencyLog.Snapshot(); len(got) != 0 {
			t.Fatalf("%s: recorded %#v", tc.name, got)
		}
	}
	latencyRequest(t, f.d, http.MethodGet, "/api/alerts/history", true, nil)
	if got := f.d.latencyLog.Snapshot(); clock.count() != 2 || len(got) != 1 || got[0].Route != "/api/alerts/history" {
		t.Fatalf("positive control reads=%d entries=%#v", clock.count(), got)
	}
	t.Run("account non-stream positive control", func(t *testing.T) {
		af := startPageFixture(t)
		aclock := newLatencyClock(time.Second)
		af.d.latencyLog.now = aclock.now
		latencyRequest(t, af.d, http.MethodGet, accountPrefix+"status", true, nil)
		if got := af.d.latencyLog.Snapshot(); aclock.count() != 2 || len(got) != 1 || got[0].Route != accountPrefix+"*" {
			t.Fatalf("account positive control reads=%d entries=%#v", aclock.count(), got)
		}
	})
}

// TestLatencyEntriesCarryNoSecrets records slow requests carrying secrets in
// path, query, and headers, and checks the serialized ring never holds them.
func TestLatencyEntriesCarryNoSecrets(t *testing.T) {
	f := startPageFixture(t)
	f.d.latencyLog.now = newLatencyClock(time.Second).now
	f.d.labelMu.Lock()
	if f.d.labels == nil {
		f.d.labels = map[string]string{}
	}
	f.d.labels["livesession"] = "Live Label"
	f.d.labelMu.Unlock()
	cookie, err := f.d.localhostCookieValue()
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Basic YXV0aHNlY3JldA==", "X-Secret": "headersecret"}
	for _, target := range []string{
		"/s/livesession/file?path=/secret/file.txt",
		"/s/livesession/fs/stat?path=/secret/stat.txt",
		"/s/livesession/unknownsecret/tail?token=querysecret",
		"/w/secretworktree?x=querysecret",
		"/api/alerts/secretalert/run",
		"/s/livesession/audit/events?call=secretcall",
		"/s/livesession/audit/events?before=secretevent",
		"/s/livesession/audit/event/secretevent",
		"/s/livesession/audit/search?q=secretsearchtext",
	} {
		latencyRequest(t, f.d, http.MethodGet, target, true, headers)
	}
	latencyRequest(t, f.d, http.MethodPost, "/api/ext/extid/webhook/hooksecret/x", false, nil)
	entries := f.d.latencyLog.Snapshot()
	routes := make([]string, 0, len(entries))
	for _, e := range entries {
		routes = append(routes, e.Route)
	}
	want := []string{"/s/{session}/audit/search", "/s/{session}/audit/event/{id}", "/s/{session}/audit/events", "/s/{session}/audit/events?call", "/api/alerts/{id}/run", "/w/{worktree}", "/s/{session}/*", "/s/{session}/fs/stat", "/s/{session}/file"}
	if strings.Join(routes, ",") != strings.Join(want, ",") {
		t.Fatalf("routes=%v want %v", routes, want)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Route, "/s/") != (e.SessionLabel == "Live Label") {
			t.Fatalf("label for %s=%q", e.Route, e.SessionLabel)
		}
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	// The constant call label is the one place a "?" may appear.
	scanned := strings.ReplaceAll(string(raw), `"/s/{session}/audit/events?call"`, `""`)
	for _, leak := range []string{"secret", "livesession", "?", "token", "Basic", "YXV0aHNlY3JldA", cookie, "file.txt", "extid"} {
		if strings.Contains(scanned, leak) {
			t.Fatalf("entry JSON leaks %q: %s", leak, raw)
		}
	}
}

func TestLatencyLogEndpointContract(t *testing.T) {
	for _, lan := range []bool{false, true} {
		t.Run(fmt.Sprintf("lan=%v", lan), func(t *testing.T) {
			var options []func(*DaemonOptions)
			if lan {
				options = append(options, lanMode)
			}
			f := startPageFixture(t, options...)
			clock := newLatencyClock(time.Second)
			f.d.latencyLog.now = clock.now
			for _, v := range []viewer{{peer: "192.0.2.1:1234", host: "localhost"}} {
				for _, method := range []string{"GET", "HEAD", "DELETE"} {
					rec := serve(f.d, v, method, ServerLatencyLogPath, "")
					if rec.Code != 403 || rec.Header().Get("Cache-Control") != "no-store" {
						t.Fatalf("non-local %s=%d %v", method, rec.Code, rec.Header())
					}
				}
			}
			if rec := latencyRequest(t, f.d, "GET", ServerLatencyLogPath, false, nil); rec.Code == 200 {
				t.Fatalf("anonymous local GET passed the guard")
			}

			f.d.latencyLog.record(serverLatencyEntry{Route: "/a", Method: "GET", Status: 200, DurationMS: 401})
			f.d.latencyLog.record(serverLatencyEntry{Route: "/b", Method: "POST", Status: 500, DurationMS: 900})
			rec := latencyRequest(t, f.d, "GET", ServerLatencyLogPath, true, map[string]string{"Origin": "http://localhost", "Sec-Fetch-Site": "same-origin"})
			latencyEndpointHeaders(t, rec, 200)
			var snap map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
				t.Fatal(err)
			}
			var entries []map[string]any
			_ = json.Unmarshal(snap["entries"], &entries)
			if string(snap["threshold_ms"]) != "400" || string(snap["capacity"]) != "10" || len(entries) != 2 ||
				entries[0]["route"] != "/b" || entries[0]["duration_ms"] != float64(900) {
				t.Fatalf("snapshot=%s", rec.Body.String())
			}
			for _, key := range []string{"route", "method", "status", "duration_ms", "completed_at", "completed_at_ms"} {
				if _, ok := entries[0][key]; !ok {
					t.Fatalf("entry lacks %q: %s", key, rec.Body.String())
				}
			}

			rec = latencyRequest(t, f.d, "HEAD", ServerLatencyLogPath, true, nil)
			latencyEndpointHeaders(t, rec, 200)
			if rec.Body.Len() != 0 {
				t.Fatalf("HEAD body=%q", rec.Body.String())
			}

			for _, h := range []map[string]string{{"Sec-Fetch-Site": "cross-site"}, {"Origin": "https://foreign.invalid"}} {
				rec = latencyRequest(t, f.d, "GET", ServerLatencyLogPath, true, h)
				if rec.Code != 403 {
					t.Fatalf("cross-site GET %v=%d", h, rec.Code)
				}
			}
			for _, h := range []map[string]string{nil, {"Origin": "https://foreign.invalid"}, {"Origin": "http://localhost", "Sec-Fetch-Site": "cross-site"}} {
				rec = latencyRequest(t, f.d, "DELETE", ServerLatencyLogPath, true, h)
				if rec.Code != 403 {
					t.Fatalf("untrusted DELETE %v=%d", h, rec.Code)
				}
			}
			if got := f.d.latencyLog.Snapshot(); len(got) != 2 {
				t.Fatalf("refused DELETE cleared the ring: %#v", got)
			}

			rec = latencyRequest(t, f.d, "DELETE", ServerLatencyLogPath, true, map[string]string{"Origin": "http://localhost"})
			latencyEndpointHeaders(t, rec, 200)
			if body := strings.TrimSpace(rec.Body.String()); body != `{"ok":true,"removed":2}` {
				t.Fatalf("clear body=%s", body)
			}
			rec = latencyRequest(t, f.d, "GET", ServerLatencyLogPath, true, nil)
			if !strings.Contains(rec.Body.String(), `"entries":[]`) {
				t.Fatalf("empty snapshot=%s", rec.Body.String())
			}

			rec = latencyRequest(t, f.d, "POST", ServerLatencyLogPath, true, map[string]string{"Origin": "http://localhost"})
			if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD, DELETE" {
				t.Fatalf("POST=%d %v", rec.Code, rec.Header())
			}
			if n := clock.count(); n != 0 {
				t.Fatalf("latency route was timed (clock reads=%d)", n)
			}
			if got := f.d.latencyLog.Snapshot(); len(got) != 0 {
				t.Fatalf("latency route recorded itself: %#v", got)
			}
		})
	}
}

func latencyEndpointHeaders(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	h := rec.Header()
	if rec.Code != status || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Type") != "application/json" {
		t.Fatalf("status=%d headers=%v body=%s", rec.Code, h, rec.Body.String())
	}
}
