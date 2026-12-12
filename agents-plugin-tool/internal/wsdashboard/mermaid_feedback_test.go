package wsdashboard

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func TestMermaidFeedbackRoute(t *testing.T) {
	const rid = "mermaid-route-test"
	d := &Daemon{index: &Index{opts: IndexOptions{Now: time.Now}, sessions: map[string]*indexEntry{rid: {session: Session{Registration: Registration{ReplyID: rid}}}}}}
	d.index.publishRowsForTest()
	for _, tc := range []struct {
		method, origin, remote, body string
		want                         int
	}{
		{"GET", "http://localhost", "127.0.0.1:1", "", 405},
		{"POST", "http://evil.example", "127.0.0.1:1", "{}", 403},
		{"POST", "http://localhost", "192.0.2.1:1", "{}", 404},
		{"POST", "http://localhost", "127.0.0.1:1", "{}", 400},
		{"POST", "http://localhost", "127.0.0.1:1", strings.Repeat("x", 3000), 400},
		{"POST", "http://localhost", "127.0.0.1:1", "{\"panel\":\"p1\",\"entry\":\"e2\",\"error\":\"syntax error\"}", 204},
	} {
		req := httptest.NewRequest(tc.method, "http://localhost/s/"+rid+"/board/mermaid-error", strings.NewReader(tc.body))
		req.RemoteAddr = tc.remote
		req.Header.Set("Origin", tc.origin)
		rec := httptest.NewRecorder()
		d.handleSessionRoutes(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%+v: %d %s", tc, rec.Code, rec.Body.String())
		}
	}
	got := wswhiteboard.TakeMermaidErrors(rid)
	if len(got) != 1 || !strings.Contains(got[0], "p1 (e2)") {
		t.Fatal(got)
	}
}
