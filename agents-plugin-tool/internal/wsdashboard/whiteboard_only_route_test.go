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
	"github.com/kang-sw/devenv/internal/wstestutil"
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

func (h *stubWhiteboardAgentHost) SetWhiteboardOnlyState(replyID string, enabled bool) (int64, error) {
	h.mu.Lock()
	if err, ok := h.errs[replyID]; ok {
		h.mu.Unlock()
		return 0, err
	}
	m, ok := h.meta[replyID]
	if !ok {
		h.mu.Unlock()
		return 0, wbHTTPStatusErr{status: http.StatusNotFound, msg: "unknown conversation"}
	}
	changed := m.WhiteboardOnly != enabled
	m.WhiteboardOnly = enabled
	if changed {
		m.WhiteboardOnlyRev++
	}
	rev := m.WhiteboardOnlyRev
	h.meta[replyID] = m
	notify := h.notify
	project := h.project
	h.mu.Unlock()
	if changed && notify != nil {
		notify(replyID, project)
	}
	return rev, nil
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
			"leadwb": {Hosted: true, Active: true, WhiteboardOnly: false, WhiteboardOnlyRev: 100},
		},
		errs: map[string]error{
			"childwb":  wbHTTPStatusErr{status: http.StatusForbidden, msg: "whiteboard_only applies to hosted lead sessions only"},
			"closedwb": wbHTTPStatusErr{status: http.StatusConflict, msg: "conversation closed"},
		},
	}

	// These registrations carry only stub metadata (no wsmeta record), so
	// seed the committed 0.56 floor through the production floor writer:
	// the daemon then starts as a post-cutover compatible restart instead
	// of a first-crossing candidate that the fail-closed holder-cutover
	// preflight would refuse.
	if err := updateMinorFloor(dir, "0.56.0", MinorVersion{}, false, false); err != nil {
		t.Fatal(err)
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
		wstestutil.Wait(t, "index to load "+rid, func() (bool, string) {
			_, ok := d.Index().Session(rid)
			return d.Index().Loaded() && ok, rid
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
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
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
			case <-ctx.Done():
				t.Fatalf("timed out waiting for convlive %q", want)
			}
		}
	}
	checkFrame := func(wbonly string) {
		t.Helper()
		code, frame := get(t, base+"/s/leadwb?frame=1")
		want := `id="session-controls-trigger" data-wbonly="` + wbonly + `" aria-expanded="false" aria-haspopup="dialog" title="Session mode" aria-label="Session mode"`
		if code != http.StatusOK || !strings.Contains(frame, want) {
			t.Fatalf("frame status %d, want trigger with %s", code, want)
		}
		if strings.Contains(frame, `id="wbonly"`) {
			t.Fatalf("frame must not render the retired #wbonly toggle")
		}
	}
	waitConvlive(`data-wbonly="0" data-wbonly-rev="100"`)
	checkFrame("0")

	// Toggle ON -> 200 + Cache-Control: no-store + monotonic rev + frame HTML + SSE wake.
	code, hdr, raw := postJSON(t, route("leadwb"), base, `{"whiteboard_only":true}`)
	var respOn whiteboardOnlyResponse
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &respOn) != nil || !respOn.WhiteboardOnly || respOn.WhiteboardOnlyRev != 101 {
		t.Fatalf("toggle ON = %d %q (decoded=%+v)", code, raw, respOn)
	}
	if got := hdr.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	waitConvlive(`data-wbonly="1" data-wbonly-rev="101"`)
	checkFrame("1")

	// Toggle OFF -> 200 + monotonic rev + SSE wake + frame HTML.
	code, _, raw = postJSON(t, route("leadwb"), base, `{"whiteboard_only":false}`)
	var respOff whiteboardOnlyResponse
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &respOff) != nil || respOff.WhiteboardOnly || respOff.WhiteboardOnlyRev != 102 {
		t.Fatalf("toggle OFF = %d %q (decoded=%+v)", code, raw, respOff)
	}
	waitConvlive(`data-wbonly="0" data-wbonly-rev="102"`)
	checkFrame("0")
}

type stubRecordOnlyAgentHost struct {
	records map[string]AgentRecordSnapshot
}

func (h *stubRecordOnlyAgentHost) Handler() http.Handler            { return http.NotFoundHandler() }
func (h *stubRecordOnlyAgentHost) Start(func(replyID, proj string)) {}
func (h *stubRecordOnlyAgentHost) InboxChanged(string)              {}
func (h *stubRecordOnlyAgentHost) Close()                           {}
func (h *stubRecordOnlyAgentHost) AgentRecord(id string) (AgentRecordSnapshot, bool) {
	snap, ok := h.records[id]
	return snap, ok
}

func TestWhiteboardCapableExcludesCompanionSessions(t *testing.T) {
	now := testNow
	leadSnap := liveSnap(now, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}})

	setup := func(t *testing.T, agentFlag bool, agents AgentHost, writeDisk map[string]string) pageReader {
		t.Helper()
		dir := t.TempDir()
		project := filepath.Join(t.TempDir(), "proj")
		if err := os.MkdirAll(project, 0o755); err != nil {
			t.Fatal(err)
		}
		pages := newPageFake()
		for _, rid := range []string{"leadnorm", "leadcomp"} {
			writeTestReg(t, dir, Registration{
				ReplyID:      rid,
				Project:      project,
				Harness:      "claude",
				Hosted:       true,
				Agent:        agentFlag,
				RegisteredAt: now.UTC().Format(time.RFC3339),
			})
			pages.setPage(rid, PageContent{})
			writeSnapshot(t, dir, rid, leadSnap)
			if raw, ok := writeDisk[rid]; ok {
				if err := os.WriteFile(filepath.Join(SessionDir(dir, rid), AgentRecordFileName), []byte(raw), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		idx := NewIndex(IndexOptions{Dir: dir, Source: pages, Now: func() time.Time { return now }})
		idx.Refresh()
		return pageReader{
			dir:       dir,
			index:     idx,
			now:       func() time.Time { return now },
			snapshots: &SnapshotCache{},
			agents:    agents,
		}
	}

	assertViews := func(t *testing.T, label string, r pageReader, wantRev int64) {
		t.Helper()
		norm, ok := r.session("leadnorm")
		if !ok {
			t.Fatalf("%s: normal lead missing", label)
		}
		if !norm.WhiteboardCapable || !norm.WhiteboardOnly || norm.WhiteboardOnlyRev != wantRev {
			t.Fatalf("%s: normal lead = capable:%v only:%v rev:%d, want true/true/%d",
				label, norm.WhiteboardCapable, norm.WhiteboardOnly, norm.WhiteboardOnlyRev, wantRev)
		}
		normRegions := mustRegions(t, norm)
		normPage, err := renderSessionPage(norm, normRegions, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(normPage, `id="session-controls-trigger" data-wbonly="1"`) || !strings.Contains(string(normRegions[regionConvLive].HTML), `data-wbonly="1"`) {
			t.Fatalf("%s: normal lead must render #session-controls-trigger data-wbonly=1 and data-wbonly=1", label)
		}
		if strings.Contains(normPage, `id="wbonly"`) {
			t.Fatalf("%s: normal lead must not render the retired #wbonly toggle", label)
		}

		comp, ok := r.session("leadcomp")
		if !ok {
			t.Fatalf("%s: companion lead missing", label)
		}
		if comp.WhiteboardCapable || comp.WhiteboardOnly || comp.WhiteboardOnlyRev != 0 {
			t.Fatalf("%s: companion lead = capable:%v only:%v rev:%d, want false/false/0",
				label, comp.WhiteboardCapable, comp.WhiteboardOnly, comp.WhiteboardOnlyRev)
		}
		compRegions := mustRegions(t, comp)
		compPage, err := renderSessionPage(comp, compRegions, false, "")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(compPage, `id="session-controls-trigger"`) || strings.Contains(string(compRegions[regionConvLive].HTML), `data-wbonly`) {
			t.Fatalf("%s: companion lead must not render #session-controls-trigger or data-wbonly", label)
		}
	}

	t.Run("live SessionMeta path", func(t *testing.T) {
		host := &stubWhiteboardAgentHost{
			meta: map[string]AgentSessionMeta{
				"leadnorm": {Hosted: true, WhiteboardOnly: true, WhiteboardOnlyRev: 201},
				"leadcomp": {Hosted: true, IsCompanion: true, WhiteboardOnly: true, WhiteboardOnlyRev: 202},
			},
		}
		assertViews(t, "SessionMeta", setup(t, false, host, nil), 201)
	})

	t.Run("AgentRecordSnapshot path", func(t *testing.T) {
		host := &stubRecordOnlyAgentHost{
			records: map[string]AgentRecordSnapshot{
				"leadnorm": {Lead: true, WhiteboardOnly: true},
				"leadcomp": {Lead: true, CompanionRole: "director", WhiteboardOnly: true},
			},
		}
		assertViews(t, "AgentRecord", setup(t, true, host, nil), 0)
	})

	t.Run("disk readAgentRecordEnd fallback path", func(t *testing.T) {
		assertViews(t, "disk fallback", setup(t, true, nil, map[string]string{
			"leadnorm": `{"lead":true,"whiteboard_only":true}`,
			"leadcomp": `{"lead":true,"companion_role":"director","whiteboard_only":true}`,
		}), 0)
	})
}
