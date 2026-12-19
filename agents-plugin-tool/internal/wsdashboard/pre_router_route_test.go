package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type stubPreRouterAgentHost struct {
	*stubWhiteboardAgentHost
	preErrs map[string]error
}

func (h *stubPreRouterAgentHost) SetUserMessagePreRouter(replyID string, enabled bool) (int64, error) {
	h.mu.Lock()
	if err, ok := h.preErrs[replyID]; ok {
		h.mu.Unlock()
		return 0, err
	}
	m, ok := h.meta[replyID]
	if !ok {
		h.mu.Unlock()
		return 0, wbHTTPStatusErr{status: http.StatusNotFound, msg: "unknown conversation"}
	}
	changed := m.UserMessagePreRouter != enabled
	m.UserMessagePreRouter = enabled
	if changed {
		m.UserMessagePreRouterRev++
	}
	rev := m.UserMessagePreRouterRev
	h.meta[replyID] = m
	notify := h.notify
	project := h.project
	h.mu.Unlock()
	if changed && notify != nil {
		notify(replyID, project)
	}
	return rev, nil
}

func TestPreRouterRouteContractAndSSEPropagation(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, rid := range []string{"leadpr", "childpr", "closedpr"} {
		writeTestReg(t, dir, Registration{
			ReplyID:      rid,
			Project:      project,
			Harness:      "claude",
			Hosted:       true,
			RegisteredAt: now.UTC().Format(time.RFC3339),
		})
	}

	host := &stubPreRouterAgentHost{
		stubWhiteboardAgentHost: &stubWhiteboardAgentHost{
			project: project,
			meta: map[string]AgentSessionMeta{
				"leadpr": {Hosted: true, Active: true, WhiteboardOnly: false, WhiteboardOnlyRev: 0, UserMessagePreRouter: false, UserMessagePreRouterRev: 100},
			},
		},
		preErrs: map[string]error{
			"childpr":  wbHTTPStatusErr{status: http.StatusForbidden, msg: "user_message_pre_router requires a top-level lead"},
			"closedpr": wbHTTPStatusErr{status: http.StatusConflict, msg: "conversation closed"},
		},
	}

	// The stub host has no durable agent records. Exercise this route on a
	// post-cutover restart, as in TestWhiteboardOnlyRouteAndSSEPropagation.
	if err := updateMinorFloor(dir, "0.56.0", MinorVersion{}, false, false); err != nil {
		t.Fatal(err)
	}
	pages := newPageFake()
	pages.setPage("leadpr", PageContent{})
	writeSnapshot(t, dir, "leadpr", liveSnap(now, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	d := startIndexedDaemon(t, dir, pages, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Agents = host
	})
	base := endpointURL(d.Endpoint(), "")
	for _, rid := range []string{"leadpr", "childpr", "closedpr"} {
		wstestutil.Wait(t, "index to load "+rid, func() (bool, string) {
			_, ok := d.Index().Session(rid)
			return d.Index().Loaded() && ok, rid
		})
	}

	route := func(rid string) string { return base + "/s/" + rid + "/pre-router" }

	// Method, same-origin, unknown session, strict body, and host error statuses.
	if code, _ := get(t, route("leadpr")); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %d, want 405", code)
	}
	if code, _, _ := postJSON(t, route("leadpr"), "http://evil.example", `{"user_message_pre_router":true}`); code != http.StatusForbidden {
		t.Fatalf("cross-origin = %d, want 403", code)
	}
	if code, _, _ := postJSON(t, route("missingid"), base, `{"user_message_pre_router":true}`); code != http.StatusNotFound {
		t.Fatalf("unknown session = %d, want 404", code)
	}
	for _, bad := range []string{
		``,
		`[]`,
		`{}`,
		`{"user_message_pre_router":null}`,
		`{"user_message_pre_router":"true"}`,
		`{"user_message_pre_router":1}`,
		`{"user_message_pre_router":true,"extra":1}`,
		`{"user_message_pre_router":true,"user_message_pre_router":false}`,
		`{"user_message_pre_router":true} trailing`,
		`{"user_message_pre_router":true}{}`,
	} {
		if code, _, raw := postJSON(t, route("leadpr"), base, bad); code != http.StatusBadRequest {
			t.Fatalf("body %q = %d %q, want 400", bad, code, raw)
		}
	}
	if code, _, raw := postJSON(t, route("leadpr"), base, strings.Repeat("x", preRouterBodyLimit+1)); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize body = %d %q, want 413", code, raw)
	}
	if code, _, _ := postJSON(t, route("childpr"), base, `{"user_message_pre_router":true}`); code != http.StatusForbidden {
		t.Fatalf("child = %d, want 403", code)
	}
	if code, _, _ := postJSON(t, route("closedpr"), base, `{"user_message_pre_router":true}`); code != http.StatusConflict {
		t.Fatalf("closed = %d, want 409", code)
	}

	// Non-local viewers (remote peer or rebound host) are hidden as 404 before any host call.
	for _, tc := range []struct{ name, host, remote string }{
		{"remote peer", "127.0.0.1:43210", "192.0.2.2:1234"},
		{"rebound host", "rebound.example:43210", "127.0.0.1:12345"},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://"+tc.host+"/s/leadpr/pre-router", strings.NewReader(`{"user_message_pre_router":true}`))
		req.Host, req.RemoteAddr = tc.host, tc.remote
		w := httptest.NewRecorder()
		d.handlePreRouter(w, req, "leadpr")
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s = %d %s, want 404", tc.name, w.Code, w.Body.String())
		}
	}
	if m, ok := host.SessionMeta("leadpr"); !ok || m.UserMessagePreRouter || m.UserMessagePreRouterRev != 100 {
		t.Fatalf("rejected requests mutated session: %+v ok=%v", m, ok)
	}

	stream := openSSE(t, base+"/s/leadpr/events?frame=1")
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
	checkFrame := func(state, rev string) {
		t.Helper()
		code, frame := get(t, base+"/s/leadpr?frame=1")
		if code != http.StatusOK {
			t.Fatalf("frame status %d", code)
		}
		for _, want := range []string{
			`id="session-controls-trigger"`,
			`data-wbonly="0"`,
			`data-pre-router="` + state + `"`,
			`data-pre-router-rev="` + rev + `"`,
		} {
			if !strings.Contains(frame, want) {
				t.Fatalf("frame missing %s", want)
			}
		}
	}
	waitConvlive(`data-pre-router="0" data-pre-router-rev="100"`)
	checkFrame("0", "100")

	code, hdr, raw := postJSON(t, route("leadpr"), base, `{"user_message_pre_router":true}`)
	var respOn preRouterResponse
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &respOn) != nil || !respOn.UserMessagePreRouter || respOn.UserMessagePreRouterRev != 101 {
		t.Fatalf("toggle ON = %d %q (decoded=%+v)", code, raw, respOn)
	}
	if got := hdr.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	waitConvlive(`data-pre-router="1" data-pre-router-rev="101"`)
	checkFrame("1", "101")

	code, _, raw = postJSON(t, route("leadpr"), base, `{"user_message_pre_router":false}`)
	var respOff preRouterResponse
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &respOff) != nil || respOff.UserMessagePreRouter || respOff.UserMessagePreRouterRev != 102 {
		t.Fatalf("toggle OFF = %d %q (decoded=%+v)", code, raw, respOff)
	}
	waitConvlive(`data-pre-router="0" data-pre-router-rev="102"`)
	checkFrame("0", "102")

	// Idempotent OFF returns the current revision.
	code, hdr, raw = postJSON(t, route("leadpr"), base, `{"user_message_pre_router":false}`)
	if code != http.StatusOK || hdr.Get("Cache-Control") != "no-store" || json.Unmarshal([]byte(raw), &respOff) != nil || respOff.UserMessagePreRouter || respOff.UserMessagePreRouterRev != 102 {
		t.Fatalf("idempotent OFF = %d %q", code, raw)
	}
}

func TestPreRouterProjectionPathsAndExclusions(t *testing.T) {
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
		for _, rid := range []string{"leadnorm", "leadcomp", "leadlegacy"} {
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

	// The page can include inline JS that names the attributes. Check the
	// rendered trigger separately from the live region and the script.
	triggerSlot := func(t *testing.T, page string) string {
		t.Helper()
		frame, err := splitFramedPage(page)
		if err != nil {
			t.Fatal(err)
		}
		return frame.Slots["session-controls-trigger"]
	}

	assertViews := func(t *testing.T, label string, r pageReader, wantRev, wantLegacyRev int64) {
		t.Helper()
		norm, ok := r.session("leadnorm")
		if !ok {
			t.Fatalf("%s: normal lead missing", label)
		}
		if !norm.PreRouterCapable || !norm.UserMessagePreRouter || norm.UserMessagePreRouterRev != wantRev ||
			!norm.WhiteboardCapable || norm.WhiteboardOnly || norm.WhiteboardOnlyRev != 0 {
			t.Fatalf("%s: normal lead = capable:%v pre:%v rev:%d wb:%v wbRev:%d, want pre true rev %d and whiteboard false",
				label, norm.PreRouterCapable, norm.UserMessagePreRouter, norm.UserMessagePreRouterRev, norm.WhiteboardOnly, norm.WhiteboardOnlyRev, wantRev)
		}
		normRegions := mustRegions(t, norm)
		normPage, err := renderSessionPage(norm, normRegions, false, "")
		if err != nil {
			t.Fatal(err)
		}
		normTrigger := triggerSlot(t, normPage)
		if !strings.Contains(normTrigger, `id="session-controls-trigger"`) || !strings.Contains(normTrigger, `data-pre-router="1"`) ||
			!strings.Contains(normTrigger, `data-wbonly="0"`) || !strings.Contains(string(normRegions[regionConvLive].HTML), `data-pre-router="1"`) {
			t.Fatalf("%s: normal lead page/frame missing pre-router attributes", label)
		}
		if wantRev > 0 {
			wantRevAttr := `data-pre-router-rev="` + strconv.FormatInt(wantRev, 10) + `"`
			if !strings.Contains(normTrigger, wantRevAttr) || !strings.Contains(string(normRegions[regionConvLive].HTML), wantRevAttr) {
				t.Fatalf("%s: normal lead page/frame missing %s", label, wantRevAttr)
			}
		}

		comp, ok := r.session("leadcomp")
		if !ok {
			t.Fatalf("%s: companion lead missing", label)
		}
		if comp.PreRouterCapable || comp.UserMessagePreRouter || comp.UserMessagePreRouterRev != 0 {
			t.Fatalf("%s: companion lead = capable:%v pre:%v rev:%d, want false/false/0",
				label, comp.PreRouterCapable, comp.UserMessagePreRouter, comp.UserMessagePreRouterRev)
		}
		compRegions := mustRegions(t, comp)
		compPage, err := renderSessionPage(comp, compRegions, false, "")
		if err != nil {
			t.Fatal(err)
		}
		compTrigger := triggerSlot(t, compPage)
		if compTrigger != "" ||
			strings.Contains(string(compRegions[regionConvLive].HTML), `data-pre-router`) {
			t.Fatalf("%s: companion lead must not render pre-router controls", label)
		}

		legacy, ok := r.session("leadlegacy")
		if !ok {
			t.Fatalf("%s: legacy lead missing", label)
		}
		if !legacy.PreRouterCapable || legacy.UserMessagePreRouter || legacy.UserMessagePreRouterRev != wantLegacyRev {
			t.Fatalf("%s: legacy lead = capable:%v pre:%v rev:%d, want true/false/%d",
				label, legacy.PreRouterCapable, legacy.UserMessagePreRouter, legacy.UserMessagePreRouterRev, wantLegacyRev)
		}
		legacyRegions := mustRegions(t, legacy)
		legacyPage, err := renderSessionPage(legacy, legacyRegions, false, "")
		if err != nil {
			t.Fatal(err)
		}
		legacyTrigger := triggerSlot(t, legacyPage)
		if !strings.Contains(legacyTrigger, `data-pre-router="0"`) || !strings.Contains(string(legacyRegions[regionConvLive].HTML), `data-pre-router="0"`) {
			t.Fatalf("%s: legacy lead missing data-pre-router=0", label)
		}
		if wantLegacyRev == 0 && strings.Contains(legacyTrigger, `data-pre-router-rev=`) {
			t.Fatalf("%s: legacy lead rendered a zero revision", label)
		}
	}

	t.Run("live SessionMeta path", func(t *testing.T) {
		host := &stubWhiteboardAgentHost{
			meta: map[string]AgentSessionMeta{
				"leadnorm":   {Hosted: true, WhiteboardOnly: false, UserMessagePreRouter: true, UserMessagePreRouterRev: 301},
				"leadcomp":   {Hosted: true, IsCompanion: true, UserMessagePreRouter: true, UserMessagePreRouterRev: 302},
				"leadlegacy": {Hosted: true, WhiteboardOnly: false, UserMessagePreRouter: false, UserMessagePreRouterRev: 303},
			},
		}
		assertViews(t, "SessionMeta", setup(t, false, host, nil), 301, 303)
	})

	t.Run("AgentRecordSnapshot path", func(t *testing.T) {
		host := &stubRecordOnlyAgentHost{
			records: map[string]AgentRecordSnapshot{
				"leadnorm":   {Lead: true, UserMessagePreRouter: true},
				"leadcomp":   {Lead: true, CompanionRole: "director", UserMessagePreRouter: true},
				"leadlegacy": {Lead: true},
			},
		}
		assertViews(t, "AgentRecord", setup(t, true, host, nil), 0, 0)
	})

	t.Run("disk readAgentRecordEnd fallback path", func(t *testing.T) {
		assertViews(t, "disk fallback", setup(t, true, nil, map[string]string{
			"leadnorm":   `{"lead":true,"user_message_pre_router":true}`,
			"leadcomp":   `{"lead":true,"companion_role":"director","user_message_pre_router":true}`,
			"leadlegacy": `{"lead":true}`,
		}), 0, 0)
	})
}
