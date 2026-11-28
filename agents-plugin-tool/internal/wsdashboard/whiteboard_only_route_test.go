package wsdashboard

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

type wbHTTPStatusErr struct {
	status int
	msg    string
}

func (e wbHTTPStatusErr) Error() string   { return e.msg }
func (e wbHTTPStatusErr) HTTPStatus() int { return e.status }

type stubWhiteboardAgentHost struct {
	mu      sync.Mutex
	meta    map[string]AgentSessionMeta
	notify  func(replyID, project string)
	project string
	errs    map[string]error
}

func (h *stubWhiteboardAgentHost) Handler() http.Handler                   { return http.NotFoundHandler() }
func (h *stubWhiteboardAgentHost) Start(notify func(replyID, proj string)) { h.notify = notify }
func (h *stubWhiteboardAgentHost) InboxChanged(string)                     {}
func (h *stubWhiteboardAgentHost) Close()                                  {}

func (h *stubWhiteboardAgentHost) SessionMeta(replyID string) (AgentSessionMeta, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m, ok := h.meta[replyID]
	return m, ok
}

func (h *stubWhiteboardAgentHost) SetWhiteboardOnlyState(replyID string, enabled bool) error {
	h.mu.Lock()
	if err, ok := h.errs[replyID]; ok {
		h.mu.Unlock()
		return err
	}
	m, ok := h.meta[replyID]
	if !ok {
		h.mu.Unlock()
		return wbHTTPStatusErr{status: http.StatusNotFound, msg: "unknown conversation"}
	}
	changed := m.WhiteboardOnly != enabled
	m.WhiteboardOnly = enabled
	h.meta[replyID] = m
	notify := h.notify
	project := h.project
	h.mu.Unlock()
	if changed && notify != nil {
		notify(replyID, project)
	}
	return nil
}

func TestWhiteboardOnlyRouteAndSSEPropagation(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, rid := range []string{"leadwb", "childwb", "closedwb"} {
		writeTestReg(t, dir, Registration{
			ReplyID:      rid,
			Project:      project,
			Harness:      "claude",
			Hosted:       true,
			RegisteredAt: now.UTC().Format(time.RFC3339),
		})
	}

	host := &stubWhiteboardAgentHost{
		project: project,
		meta: map[string]AgentSessionMeta{
			"leadwb": {Hosted: true, Active: true, WhiteboardOnly: false},
		},
		errs: map[string]error{
			"childwb":  wbHTTPStatusErr{status: http.StatusForbidden, msg: "whiteboard_only applies to hosted lead sessions only"},
			"closedwb": wbHTTPStatusErr{status: http.StatusConflict, msg: "conversation closed"},
		},
	}

	pages := newPageFake()
	pages.setPage("leadwb", PageContent{})
	writeSnapshot(t, dir, "leadwb", liveSnap(now, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	d := startIndexedDaemon(t, dir, pages, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Agents = host
	})
	base := endpointURL(d.Endpoint(), "")
	for _, rid := range []string{"leadwb", "childwb", "closedwb"} {
		waitFor(t, "index to load "+rid, func() bool {
			_, ok := d.Index().Session(rid)
			return d.Index().Loaded() && ok
		})
	}

	route := func(rid string) string { return base + "/s/" + rid + "/whiteboard-only" }

	// Method, same-origin, unknown session, and body validation checks.
	if code, _ := get(t, route("leadwb")); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %d, want 405", code)
	}
	if code, _, _ := postJSON(t, route("leadwb"), "http://evil.example", `{"whiteboard_only":true}`); code != http.StatusForbidden {
		t.Fatalf("cross-origin = %d, want 403", code)
	}
	if code, _, _ := postJSON(t, route("missingid"), base, `{"whiteboard_only":true}`); code != http.StatusNotFound {
		t.Fatalf("unknown session = %d, want 404", code)
	}
	for _, bad := range []string{`{}`, `{"whiteboard_only":"yes"}`, `{"whiteboard_only":true,"extra":1}`, `{"whiteboard_only":true} trailing`} {
		if code, _, raw := postJSON(t, route("leadwb"), base, bad); code != http.StatusBadRequest {
			t.Fatalf("body %q = %d %q, want 400", bad, code, raw)
		}
	}
	if code, _, _ := postJSON(t, route("childwb"), base, `{"whiteboard_only":true}`); code != http.StatusForbidden {
		t.Fatalf("child = %d, want 403", code)
	}
	if code, _, _ := postJSON(t, route("closedwb"), base, `{"whiteboard_only":true}`); code != http.StatusConflict {
		t.Fatalf("closed = %d, want 409", code)
	}

	stream := openSSE(t, base+"/s/leadwb/events?frame=1")
	waitConvlive := func(want string) {
		t.Helper()
		deadline := time.After(8 * time.Second)
		for {
			select {
			case ev, ok := <-stream:
				if !ok {
					t.Fatal("SSE stream closed")
				}
				if ev.name != "region" {
					continue
				}
				var r regionEvent
				if json.Unmarshal([]byte(ev.data), &r) != nil || r.Name != regionConvLive {
					continue
				}
				if strings.Contains(string(r.HTML), want) {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for convlive %q", want)
			}
		}
	}
	waitConvlive(`data-wbonly="0"`)

	// Toggle ON -> 200 + Cache-Control: no-store + frame HTML + SSE wake.
	code, hdr, raw := postJSON(t, route("leadwb"), base, `{"whiteboard_only":true}`)
	if code != http.StatusOK || strings.TrimSpace(raw) != `{"whiteboard_only":true}` {
		t.Fatalf("toggle ON = %d %q", code, raw)
	}
	if got := hdr.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	waitConvlive(`data-wbonly="1"`)
	if _, frame := get(t, base+"/s/leadwb?frame=1"); !strings.Contains(frame, `id="wbonly" aria-pressed="true"`) {
		t.Fatalf("frame after ON lacks aria-pressed=true")
	}

	// Toggle OFF -> 200 + SSE wake + frame HTML.
	code, _, raw = postJSON(t, route("leadwb"), base, `{"whiteboard_only":false}`)
	if code != http.StatusOK || strings.TrimSpace(raw) != `{"whiteboard_only":false}` {
		t.Fatalf("toggle OFF = %d %q", code, raw)
	}
	waitConvlive(`data-wbonly="0"`)
	if _, frame := get(t, base+"/s/leadwb?frame=1"); !strings.Contains(frame, `id="wbonly" aria-pressed="false"`) {
		t.Fatalf("frame after OFF lacks aria-pressed=false")
	}
}
