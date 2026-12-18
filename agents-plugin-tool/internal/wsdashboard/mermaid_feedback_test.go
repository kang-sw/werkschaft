package wsdashboard

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

var feedbackRouteTestSeq uint64

func newFeedbackRouteDaemon(t *testing.T) (*Daemon, string) {
	t.Helper()
	rid := fmt.Sprintf("feedback-route-%s-%d", t.Name(), atomic.AddUint64(&feedbackRouteTestSeq, 1))
	d := &Daemon{index: &Index{opts: IndexOptions{Now: time.Now}, sessions: map[string]*indexEntry{rid: {session: Session{Registration: Registration{ReplyID: rid}}}}}}
	d.index.publishRowsForTest()
	return d, rid
}

func postFeedbackRoute(t *testing.T, d *Daemon, replyID, suffix, method, origin, remote, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://localhost/s/"+replyID+"/"+suffix, strings.NewReader(body))
	req.RemoteAddr = remote
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	d.handleSessionRoutes(rec, req)
	return rec
}

func TestMermaidFeedbackRoute(t *testing.T) {
	d, rid := newFeedbackRouteDaemon(t)
	for _, tc := range []struct {
		method, origin, remote, body string
		want                         int
	}{
		{"GET", "http://localhost", "127.0.0.1:1", "", 405},
		{"PUT", "http://localhost", "127.0.0.1:1", "{}", 405},
		{"POST", "http://evil.example", "127.0.0.1:1", "{}", 403},
		{"POST", "", "127.0.0.1:1", "{}", 403},
		{"POST", "http://localhost", "192.0.2.1:1", "{}", 404},
		{"POST", "http://localhost", "127.0.0.1:1", "{}", 400},
		{"POST", "http://localhost", "127.0.0.1:1", strings.Repeat("x", 2049), 400},
		{"POST", "http://localhost", "127.0.0.1:1", "{\"panel\":\"p1\",\"entry\":\"e2\",\"error\":\"syntax error\"}", 204},
	} {
		rec := postFeedbackRoute(t, d, rid, "board/mermaid-error", tc.method, tc.origin, tc.remote, tc.body)
		if rec.Code != tc.want {
			t.Errorf("%+v: %d %s", tc, rec.Code, rec.Body.String())
		}
	}
	if rec := postFeedbackRoute(t, d, "missing-session", "board/mermaid-error", "POST", "http://localhost", "127.0.0.1:1", "{\"panel\":\"p1\",\"entry\":\"e2\",\"error\":\"syntax error\"}"); rec.Code != 404 {
		t.Errorf("unknown session = %d %s", rec.Code, rec.Body.String())
	}
	got := wswhiteboard.TakeMermaidErrors(rid)
	want := `Mermaid p1 (e2) failed in the browser: syntax error; correct the diagram in a new panel version.`
	if len(got) != 1 || got[0] != want {
		t.Fatalf("Mermaid drain = %v, want %q", got, want)
	}
	if rec := postFeedbackRoute(t, d, rid, "board/mermaid-error", "POST", "http://localhost", "127.0.0.1:1", "{\"panel\":\"p1\",\"entry\":\"e2\",\"error\":\"repeat after delivery\"}"); rec.Code != 204 {
		t.Fatalf("repeat POST = %d %s", rec.Code, rec.Body.String())
	}
	if got := wswhiteboard.TakeMermaidErrors(rid); len(got) != 0 {
		t.Fatalf("repeat after drain = %v", got)
	}
}

func TestRenderFeedbackRouteValidation(t *testing.T) {
	d, rid := newFeedbackRouteDaemon(t)
	const remote = "127.0.0.1:1"
	for _, tc := range []struct {
		name, method, origin, remote, body string
		want                               int
	}{
		{"method", "GET", "http://localhost", remote, "", 405},
		{"cross origin", "POST", "http://evil.example", remote, "{}", 403},
		{"missing origin", "POST", "", remote, "{}", 403},
		{"remote peer", "POST", "http://localhost", "192.0.2.1:1", "{}", 404},
		{"empty object", "POST", "http://localhost", remote, "{}", 400},
		{"malformed JSON", "POST", "http://localhost", remote, "{", 400},
		{"streaming fields", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":1,"error":"x","source":"secret"}`, 400},
		{"stack field", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":1,"error":"x","stack":"trace"}`, 400},
		{"bad panel", "POST", "http://localhost", remote, `{"panel":"x","entry":"e2","kind":"view","view":1,"error":"x"}`, 400},
		{"zero panel", "POST", "http://localhost", remote, `{"panel":"p0","entry":"e2","kind":"view","view":1,"error":"x"}`, 400},
		{"bad entry", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e0","kind":"view","view":1,"error":"x"}`, 400},
		{"missing kind", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","view":1,"error":"x"}`, 400},
		{"unknown kind", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"panel","view":1,"error":"x"}`, 400},
		{"view zero", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":0,"error":"x"}`, 400},
		{"view negative", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":-1,"error":"x"}`, 400},
		{"view above maximum", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":1000001,"error":"x"}`, 400},
		{"view with chart", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":1,"chart":1,"error":"x"}`, 400},
		{"view with null chart", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":1,"chart":null,"error":"x"}`, 400},
		{"chart missing ordinals", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"chart","view":1,"error":"x"}`, 400},
		{"chart zero", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":0,"error":"x"}`, 400},
		{"chart negative", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":-1,"error":"x"}`, 400},
		{"chart above maximum", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":1000001,"error":"x"}`, 400},
		{"chart string", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":"1","error":"x"}`, 400},
		{"chart null", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":null,"error":"x"}`, 400},
		{"chart view zero", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"chart","view":0,"chart":1,"error":"x"}`, 400},
		{"missing error", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":1}`, 400},
		{"empty error", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":1,"error":""}`, 400},
		{"blank error", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":1,"error":"   "}`, 400},
		{"trailing JSON", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":1,"error":"x"}{"panel":"p3","entry":"e3","kind":"view","view":2,"error":"y"}`, 400},
		{"body over 2KiB", "POST", "http://localhost", remote, fmt.Sprintf(`{"panel":"p1","entry":"e2","kind":"view","view":1,"error":%q}`, strings.Repeat("x", 2100)), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := postFeedbackRoute(t, d, rid, "board/render-error", tc.method, tc.origin, tc.remote, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("code = %d %s, want %d", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}
	if rec := postFeedbackRoute(t, d, "missing-session", "board/render-error", "POST", "http://localhost", remote, `{"panel":"p1","entry":"e2","kind":"view","view":1,"error":"x"}`); rec.Code != 404 {
		t.Fatalf("unknown session = %d %s", rec.Code, rec.Body.String())
	}
	if got := wswhiteboard.TakeRenderErrors(rid); len(got) != 0 {
		t.Fatalf("invalid requests recorded = %v", got)
	}
	if got := wswhiteboard.TakeMermaidErrors(rid); len(got) != 0 {
		t.Fatalf("invalid requests recorded Mermaid = %v", got)
	}
	for _, body := range []string{
		`{"panel":"p1","entry":"e2","kind":"view","view":1000000,"error":"view boundary"}`,
		`{"panel":"p1","entry":"e2","kind":"chart","view":1000000,"chart":1000000,"error":"chart boundary"}`,
	} {
		rec := postFeedbackRoute(t, d, rid, "board/render-error", "POST", "http://localhost", remote, body)
		if rec.Code != 204 {
			t.Fatalf("boundary POST = %d %s", rec.Code, rec.Body.String())
		}
	}
	if got := wswhiteboard.TakeRenderErrors(rid); len(got) != 2 {
		t.Fatalf("boundary drain = %v", got)
	}
}

func TestRenderFeedbackRouteDrainAndMermaidCompatibility(t *testing.T) {
	d, rid := newFeedbackRouteDaemon(t)
	const remote = "127.0.0.1:1"
	post := func(suffix, body string) {
		t.Helper()
		rec := postFeedbackRoute(t, d, rid, suffix, "POST", "http://localhost", remote, body)
		if rec.Code != 204 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	post("board/render-error", `{"panel":"p1","entry":"e2","kind":"view","view":1,"error":"shared reason"}`)
	post("board/render-error", `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":1,"error":"shared reason"}`)
	post("board/render-error", `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":2,"error":"shared reason"}`)
	post("board/render-error", `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":1,"error":"shared reason"}`)
	if got := wswhiteboard.TakeMermaidErrors(rid); len(got) != 0 {
		t.Fatalf("render diagnostics leaked into Mermaid drain: %v", got)
	}
	post("board/mermaid-error", `{"panel":"p1","entry":"e2","error":"syntax error\nprivate stack"}`)
	mermaid := wswhiteboard.TakeMermaidErrors(rid)
	wantMermaid := `Mermaid p1 (e2) failed in the browser: syntax error; correct the diagram in a new panel version.`
	if len(mermaid) != 1 || mermaid[0] != wantMermaid {
		t.Fatalf("Mermaid drain = %v, want %q", mermaid, wantMermaid)
	}
	render := wswhiteboard.TakeRenderErrors(rid)
	for _, want := range []string{
		`p1 (e2), view 1 failed in the browser: shared reason. Correct the <ws:view> markup in a new panel version.`,
		`p1 (e2), view 1, chart 1 failed in the browser: shared reason. Correct the <v:chart> Vega-Lite specification in a new panel version.`,
		`p1 (e2), view 1, chart 2 failed in the browser: shared reason. Correct the <v:chart> Vega-Lite specification in a new panel version.`,
	} {
		found := false
		for _, got := range render {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("render drain = %v, missing %q", render, want)
		}
	}
	if len(render) != 3 {
		t.Fatalf("render drain count = %d: %v", len(render), render)
	}
	if again := wswhiteboard.TakeRenderErrors(rid); len(again) != 0 {
		t.Fatalf("repeat render drain = %v", again)
	}
	post("board/render-error", `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":1,"error":"shared reason"}`)
	post("board/mermaid-error", `{"panel":"p1","entry":"e2","error":"syntax error"}`)
	if got := wswhiteboard.TakeRenderErrors(rid); len(got) != 0 {
		t.Fatalf("render repeat after drain = %v", got)
	}
	if got := wswhiteboard.TakeMermaidErrors(rid); len(got) != 0 {
		t.Fatalf("Mermaid repeat after drain = %v", got)
	}
	post("board/render-error", `{"panel":"p1","entry":"e2","kind":"chart","view":1,"chart":3,"error":"first line\nstack secret"}`)
	got := wswhiteboard.TakeRenderErrors(rid)
	if len(got) != 1 || !strings.Contains(got[0], "first line") || strings.Contains(got[0], "stack secret") || strings.Contains(got[0], "\n") {
		t.Fatalf("bounded render drain = %v", got)
	}
}
