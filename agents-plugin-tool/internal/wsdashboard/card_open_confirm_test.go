package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// These requests exercise the handler gate directly; the route matrix below
// also goes through the authenticated dashboard mux.
func cardConfirmRequest(d *Daemon, action, id string) *httptest.ResponseRecorder {
	method, target, body := http.MethodPost, cardConfirmRoute+"/"+action, ""
	if action == "metadata" {
		method, target = http.MethodGet, cardConfirmRoute+"?request_id="+url.QueryEscape(id)
	} else {
		raw, _ := json.Marshal(map[string]string{"request_id": id})
		body = string(raw)
	}
	r := httptest.NewRequest(method, "http://127.0.0.1:23456"+target, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:50000"
	r.Header.Set("Origin", "http://127.0.0.1:23456")
	w := httptest.NewRecorder()
	d.handleCardOpenConfirm(w, r)
	return w
}

func cardConfirmOpen(t *testing.T, d *Daemon, kind CardOpenKind, path string, line int) CardOpenResult {
	t.Helper()
	res, err := d.OpenSessionCard(context.Background(), CardOpenRequest{ReplyID: "livesession", Kind: kind, Path: path, Line: line})
	if err != nil || res.Status != CardOpenPendingConfirmation || res.Path != "" || res.RequestID == "" || res.Kind != kind {
		t.Fatalf("outside open = %+v, %v; want path-free pending confirmation", res, err)
	}
	return res
}

func cardConfirmPage(t *testing.T, d *Daemon, owner bool) (*cardOpenStream, *cardSink) {
	t.Helper()
	s := &cardOpenStream{d: d, replyID: "livesession", pageID: "confirm-assets", owner: owner}
	t.Cleanup(s.close)
	sink := &cardSink{}
	if !s.assets(sink, wsdevassets.Current(), "confirm-assets") {
		t.Fatal("stream ended")
	}
	return s, sink
}

func assertCardConfirmEvent(t *testing.T, sink *cardSink, id string) {
	t.Helper()
	if len(sink.events) != 1 {
		t.Fatalf("events = %+v; want one confirmation", sink.events)
	}
	ev := sink.events[0]
	want := fmt.Sprintf(`{"request_id":%q,"kind":"confirm","focus":false}`, id)
	if ev.name != cardOpenEvent || ev.data != want {
		t.Fatalf("event = %+v, want %s %s", ev, cardOpenEvent, want)
	}
}

func TestCardOpenConfirmDeliveryReplayAndPrivacy(t *testing.T) {
	f := startCardOpenFixture(t)
	shared, sharedSink := cardConfirmPage(t, f.d, false)
	res := cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(f.away, "secret.txt"), 17)
	if res.ActiveSubscribers != 0 {
		t.Fatalf("shared subscriber counted: %+v", res)
	}
	if !shared.send(sharedSink) || len(sharedSink.events) != 0 {
		t.Fatal("shared stream received confirmation")
	}
	owner, sink := cardConfirmPage(t, f.d, true)
	assertCardConfirmEvent(t, sink, res.RequestID)
	for _, action := range []string{"metadata", "metadata", "approve"} {
		w := cardConfirmRequest(f.d, action, res.RequestID)
		var target cardOpenConfirmation
		if err := json.Unmarshal(w.Body.Bytes(), &target); err != nil || w.Code != 200 || target.RequestID != res.RequestID || target.ResolvedPath != filepath.Join(f.away, "secret.txt") || target.TargetKind != "file" || target.Line != 17 {
			t.Fatalf("%s = %d %+v (%v)", action, w.Code, target, err)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("private response may be cached")
		}
		if _, err := time.Parse(time.RFC3339, target.ExpiresAt); err != nil {
			t.Fatal(err)
		}
		if action == "metadata" {
			owner.close()
			owner, sink = cardConfirmPage(t, f.d, true)
			assertCardConfirmEvent(t, sink, res.RequestID)
		}
	}
	for i, s := range []*cardOpenStream{owner, shared} {
		if !s.send([]*cardSink{sink, sharedSink}[i]) {
			t.Fatal("stream ended")
		}
	}
	if len(sink.events) != 1 || len(sharedSink.events) != 0 {
		t.Fatal("approval broadcast a second event")
	}
	_, replay := cardConfirmPage(t, f.d, true)
	if len(replay.events) != 0 {
		t.Fatal("approved request replayed")
	}
	for _, action := range []string{"metadata", "approve", "dismiss"} {
		if w := cardConfirmRequest(f.d, action, res.RequestID); w.Code != 410 {
			t.Errorf("consumed %s = %d", action, w.Code)
		}
	}
	for _, line := range strings.Split(f.log.String(), "\n") {
		if strings.HasPrefix(line, "dashboard: card open ") && (strings.Contains(line, f.away) || strings.Contains(line, f.root)) {
			t.Fatalf("card-open log disclosed a path: %s", line)
		}
	}
}

func TestCardOpenConfirmDirectoryAndDismiss(t *testing.T) {
	f := startCardOpenFixture(t)
	for _, action := range []string{"approve", "dismiss"} {
		res := cardConfirmOpen(t, f.d, CardOpenExplorer, f.away, 0)
		w := cardConfirmRequest(f.d, action, res.RequestID)
		if action == "dismiss" {
			if w.Code != 204 || w.Body.Len() != 0 {
				t.Fatalf("dismiss = %d %s", w.Code, w.Body.String())
			}
		} else {
			var target cardOpenConfirmation
			if err := json.Unmarshal(w.Body.Bytes(), &target); err != nil || w.Code != 200 || target.ResolvedPath != f.away || target.TargetKind != "dir" || target.Line != 0 {
				t.Fatalf("directory approve = %d %+v (%v)", w.Code, target, err)
			}
			var fields map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &fields); err != nil {
				t.Fatal(err)
			}
			if _, ok := fields["line"]; ok {
				t.Fatal("directory response contains a line")
			}
		}
		if w := cardConfirmRequest(f.d, "metadata", res.RequestID); w.Code != 410 {
			t.Fatal("decision was not one-shot")
		}
	}
}

func TestCardOpenConfirmStreamViewerMatrix(t *testing.T) {
	f := startCardOpenFixture(t)
	res := cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(f.away, "secret.txt"), 0)
	for _, tc := range []struct {
		name          string
		mutate        func(*http.Request) *http.Request
		owner, absent bool
	}{
		{name: "owner", owner: true},
		{name: "LAN peer", mutate: func(r *http.Request) *http.Request { r.RemoteAddr = "192.0.2.10:50000"; return r }},
		{name: "PWA host", mutate: func(r *http.Request) *http.Request {
			r.Host = "dashboard.example"
			r.Header.Set("Origin", "http://dashboard.example")
			return r
		}},
		{name: "agent", mutate: agentCurl},
		{name: "no Origin", mutate: func(r *http.Request) *http.Request { r.Header.Del("Origin"); return r }},
		{name: "foreign Origin", mutate: func(r *http.Request) *http.Request { r.Header.Set("Origin", "http://foreign.example"); return r }},
		{name: "cross site", mutate: func(r *http.Request) *http.Request { r.Header.Set("Sec-Fetch-Site", "cross-site"); return r }},
		{name: "screenshot header", absent: true, mutate: func(r *http.Request) *http.Request { r.Header.Set(screenshotRenderHeader, "1"); return r }},
		{name: "screenshot cookie", absent: true, mutate: func(r *http.Request) *http.Request {
			r.AddCookie(&http.Cookie{Name: daemonScreenshotCookieName, Value: "fixture"})
			return r
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "http://127.0.0.1:23456/s/livesession/events?cardopen=confirm-assets", nil)
			r.RemoteAddr = "127.0.0.1:50000"
			r.Header.Set("Origin", "http://127.0.0.1:23456")
			r.Header.Set("Upgrade", "websocket")
			if tc.mutate != nil {
				r = tc.mutate(r)
			}
			s := f.d.newCardOpenStream(r, "livesession", nil)
			if tc.absent {
				if s != nil {
					t.Fatal("screenshot subscribed")
				}
				return
			}
			if s == nil || s.owner != tc.owner {
				t.Fatalf("stream = %+v", s)
			}
			defer s.close()
			sink := &cardSink{}
			if !s.assets(sink, wsdevassets.Current(), "confirm-assets") {
				t.Fatal("stream ended")
			}
			if tc.owner {
				assertCardConfirmEvent(t, sink, res.RequestID)
			} else if len(sink.events) != 0 {
				t.Fatal("ineligible viewer received confirmation")
			}
			if item, _ := f.d.cardOpens.confirmation(res.RequestID, false); item == nil {
				t.Fatal("stream consumed pending decision")
			}
		})
	}
}

func TestCardOpenConfirmLiveOwnerStream(t *testing.T) {
	f := startCardOpenFixture(t, quietStreams)
	res := cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(f.away, "secret.txt"), 0)
	tab := openWS(t, f.base, cardStreamPath(t, "&cardboot="+f.d.bootID), f.base, true)
	ev := waitForWSEvent(t, tab.events, cardOpenEvent)
	assertCardConfirmEvent(t, &cardSink{events: []sseEvent{ev}}, res.RequestID)
	tab.conn.Close()
	// Delivery is distinct from consumption: a fresh owner connection replays it.
	again := openWS(t, f.base, cardStreamPath(t, ""), f.base, true)
	ev = waitForWSEvent(t, again.events, cardOpenEvent)
	assertCardConfirmEvent(t, &cardSink{events: []sseEvent{ev}}, res.RequestID)
}

func TestCardOpenConfirmAssetsAndFailedDeliveryReplay(t *testing.T) {
	f := startCardOpenFixture(t)
	res := cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(f.away, "secret.txt"), 0)
	stale, _ := f.d.cardOpens.attach("livesession", &wsdevassets.Snapshot{}, true)
	defer f.d.cardOpens.detach(stale)
	if len(stale.box) != 0 {
		t.Fatal("stale assets took confirmation")
	}
	f.d.cardOpens.refresh(stale, wsdevassets.Current())
	if len(stale.box) != 1 || stale.box[0].id != res.RequestID {
		t.Fatal("asset refresh did not replay")
	}
	s := &cardOpenStream{d: f.d, replyID: "livesession", pageID: "confirm-assets", owner: true}
	defer s.close()
	failed := &cardSink{onEvent: func(sseEvent) error { return errors.New("fixture disconnect") }}
	if s.assets(failed, wsdevassets.Current(), "confirm-assets") {
		t.Fatal("failed write reported success")
	}
	s.close()
	s, sink := cardConfirmPage(t, f.d, true)
	assertCardConfirmEvent(t, sink, res.RequestID)
	if !s.assets(sink, wsdevassets.Current(), "different-assets") || !s.ended || s.sub != nil {
		t.Fatal("asset change retained subscription")
	}
	if !s.assets(sink, wsdevassets.Current(), "confirm-assets") || len(sink.events) != 1 {
		t.Fatal("ended stream replayed")
	}
	_, reloaded := cardConfirmPage(t, f.d, true)
	assertCardConfirmEvent(t, reloaded, res.RequestID)
}

func TestCardOpenConfirmRetentionAndTTL(t *testing.T) {
	f := startCardOpenFixture(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	f.d.cardOpens.now = func() time.Time { return now }
	ids := make([]string, 17)
	for i := range ids {
		ids[i] = cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(f.away, "secret.txt"), 0).RequestID
	}
	if w := cardConfirmRequest(f.d, "metadata", ids[0]); w.Code != 410 {
		t.Fatal("oldest item survived 16-item bound")
	}
	_, sink := cardConfirmPage(t, f.d, true)
	if len(sink.events) != 16 {
		t.Fatalf("replayed %d, want 16 independent decisions for same target", len(sink.events))
	}
	for i, ev := range sink.events {
		if cardPayload(t, ev).RequestID != ids[i+1] {
			t.Fatal("retention order changed")
		}
	}
	// An unrelated lead's close must not invalidate this lead's decisions.
	f.d.CardOpenLeadClosed("boardsession")
	now = now.Add(cardOpenQueueTTL - time.Nanosecond)
	if w := cardConfirmRequest(f.d, "metadata", ids[1]); w.Code != 200 {
		t.Fatalf("not yet expired = %d", w.Code)
	}
	now = now.Add(time.Nanosecond)
	for _, id := range ids[1:] {
		if w := cardConfirmRequest(f.d, "metadata", id); w.Code != 410 {
			t.Errorf("expired = %d", w.Code)
		}
	}
	_, expired := cardConfirmPage(t, f.d, true)
	if len(expired.events) != 0 {
		t.Fatal("expired decision replayed")
	}
	if !strings.Contains(f.log.String(), cardOpenOverflow) {
		t.Fatalf("missing discard reasons: %s", f.log.String())
	}
	if strings.Contains(f.log.String(), f.away) {
		t.Fatal("discard log leaked path")
	}
}

func TestCardOpenConfirmConcurrentDecisions(t *testing.T) {
	f := startCardOpenFixture(t)
	for _, actions := range [][]string{{"approve", "approve"}, {"approve", "dismiss"}, {"dismiss", "dismiss"}} {
		res := cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(f.away, "secret.txt"), 0)
		start, done := make(chan struct{}), make(chan struct{})
		var group sync.WaitGroup
		results := make([]*httptest.ResponseRecorder, len(actions))
		for i, action := range actions {
			group.Add(1)
			go func(i int, action string) {
				defer group.Done()
				<-start
				results[i] = cardConfirmRequest(f.d, action, res.RequestID)
			}(i, action)
		}
		go func() { group.Wait(); close(done) }()
		close(start)
		wstestutil.WaitSignal(t, "concurrent confirmation decisions complete", done)
		successes := 0
		for i, w := range results {
			want := 200
			if actions[i] == "dismiss" {
				want = 204
			}
			if w.Code == want {
				successes++
			} else if w.Code != 410 {
				t.Fatalf("decision = %d %s", w.Code, w.Body.String())
			}
		}
		if successes != 1 {
			t.Fatalf("single-use decision had %d winners", successes)
		}
		if w := cardConfirmRequest(f.d, "metadata", res.RequestID); w.Code != 410 {
			t.Fatal("decision resurrected")
		}
	}
}

func TestCardOpenConfirmLeadLifecycle(t *testing.T) {
	for _, action := range []string{"metadata", "approve", "dismiss"} {
		for _, state := range []string{"handoff", "closed", "worker", "removed", "unrelated close"} {
			t.Run(action+"/"+state, func(t *testing.T) {
				f := startCardOpenFixture(t)
				res := cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(f.away, "secret.txt"), 0)
				rec := AgentRecordSnapshot{ReplyID: "livesession", Lead: true}
				switch state {
				case "handoff":
					rec.HandedOffAt = "2026-01-02T03:04:05Z"
				case "closed":
					rec.ClosedAt = "2026-01-02T03:04:05Z"
					f.d.CardOpenLeadClosed("livesession")
				case "worker":
					rec.Parent = &AgentRecordParent{Kind: "agent", ReplyID: "boardsession"}
				case "unrelated close":
					f.d.CardOpenLeadClosed("boardsession")
				}
				f.setRecord(rec)
				if state == "removed" {
					f.host.mu.Lock()
					delete(f.host.records, "livesession")
					f.host.mu.Unlock()
				}
				want := 410
				if state == "unrelated close" {
					want = 200
					if action == "dismiss" {
						want = 204
					}
				}
				if w := cardConfirmRequest(f.d, action, res.RequestID); w.Code != want {
					t.Fatalf("decision = %d, want %d", w.Code, want)
				}
				if state != "unrelated close" {
					f.setRecord(AgentRecordSnapshot{ReplyID: "livesession", Lead: true})
					if w := cardConfirmRequest(f.d, "approve", res.RequestID); w.Code != 410 {
						t.Fatal("reopened lead resurrected stale confirmation")
					}
				}
			})
		}
	}
}

func TestCardOpenConfirmHTTPGates(t *testing.T) {
	f := startCardOpenFixture(t, lanMode)
	local, lan := fsViewers(t, f.pageFixture)
	local.browser = true
	lan.browser = true
	res := cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(f.away, "secret.txt"), 0)
	for _, route := range []string{cardConfirmRoute, cardConfirmRoute + "/approve", cardConfirmRoute + "/dismiss"} {
		for _, method := range []string{"GET", "POST", "HEAD", "PUT", "DELETE", "OPTIONS"} {
			target := route + "?request_id=" + res.RequestID
			body := fmt.Sprintf(`{"request_id":%q}`, res.RequestID)
			for _, v := range []viewer{lan, asAgent(local), {name: "PWA", peer: local.peer, host: lan.host, cookie: lan.cookie, browser: true}} {
				if w := serve(f.d, v, method, target, body); w.Code != 404 {
					t.Errorf("%s %s %s = %d, want 404", v.name, method, route, w.Code)
				}
			}
			if !isDaemonCurlForbiddenPath(route) || !isDaemonCurlForbiddenPath(strings.ToUpper(route)) {
				t.Errorf("daemon.curl permits %s", route)
			}
			want := 405
			if route == cardConfirmRoute && method == "GET" {
				want = 200
			} else if route != cardConfirmRoute && method == "POST" {
				continue
			}
			if w := serve(f.d, local, method, target, body); w.Code != want {
				t.Errorf("owner %s %s = %d, want %d", method, route, w.Code, want)
			}
		}
		method := "POST"
		if route == cardConfirmRoute {
			method = "GET"
		}
		for _, headers := range []map[string]string{{}, {"Origin": "null"}, {"Origin": "http://foreign.example"}, {"Origin": "http://" + local.host, "Sec-Fetch-Site": "cross-site"}, {"Origin": "http://" + local.host, "Sec-Fetch-Site": "same-site"}, {"Origin": "http://" + local.host, screenshotRenderHeader: "1"}} {
			w := termRequest(f.d, local.peer, local.host, method, route+"?request_id="+res.RequestID, fmt.Sprintf(`{"request_id":%q}`, res.RequestID), headers)
			if w.Code != 404 {
				t.Errorf("%s headers %v = %d", route, headers, w.Code)
			}
		}
	}
	// Browser GETs may omit Origin only with an explicit same-origin fetch mark.
	w := termRequest(f.d, local.peer, local.host, "GET", cardConfirmRoute+"?request_id="+res.RequestID, "", map[string]string{"Sec-Fetch-Site": "same-origin"})
	if w.Code != 200 {
		t.Fatalf("same-origin GET = %d", w.Code)
	}
	for _, action := range []string{"approve", "dismiss"} {
		for _, body := range []string{`null`, `[]`, `{}`, `{"request_id":1}`, `{"request_id":"x","path":"/private"}`, `{"request_id":`, strings.Repeat("x", 4097)} {
			r := httptest.NewRequest("POST", "http://127.0.0.1:23456"+cardConfirmRoute+"/"+action, strings.NewReader(body))
			r.RemoteAddr = "127.0.0.1:50000"
			r.Header.Set("Origin", "http://127.0.0.1:23456")
			w := httptest.NewRecorder()
			f.d.handleCardOpenConfirm(w, r)
			if w.Code != 400 && !(body == `{}` && w.Code == 410) {
				t.Errorf("%s body %q = %d", action, body, w.Code)
			}
		}
	}
	if w := cardConfirmRequest(f.d, "metadata", res.RequestID); w.Code != 200 {
		t.Fatal("refused request consumed pending decision")
	}
}

func TestCardOpenConfirmDOMExclusion(t *testing.T) {
	d := &Daemon{dir: t.TempDir()}
	nodes := []DaemonDOMNode{{Ref: "g1-r1", Tag: "div", Text: "/private/target", DataWS: map[string]string{"data-ws-dom-exclude": "1"}}, {Ref: "g1-r2", Tag: "button", DataWS: map[string]string{"data-ws-dom-exclude": "1"}}, {Ref: "g1-r3", Tag: "button", DataWS: map[string]string{"data-ws-dom-exclude": "1"}}, {Ref: "g1-r4", Tag: "button", Name: "ordinary"}}
	snapshot, refs := d.sanitizeAndCapDOMSnapshot(DaemonDOMSnapshot{Nodes: nodes}, "fixture-tab", 1, 100)
	if len(snapshot.Nodes) != 1 || snapshot.Nodes[0].Name != "ordinary" || len(refs) != 1 {
		t.Fatalf("excluded nodes reached snapshot/ref table: %+v %+v", snapshot, refs)
	}
	d.daemonBridge.tabs = map[string]*daemonBridgeStream{"fixture-tab": {
		tabID: "fixture-tab", registered: true, visible: true,
		snapshot: &daemonSnapshotState{generation: 1, refs: refs},
	}}
	for _, n := range nodes[:3] {
		if _, ok := refs[n.Ref]; ok {
			t.Fatalf("excluded control has a ref: %s", n.Ref)
		}
		_, uiErr := d.DaemonUI(context.Background(), DaemonUIRequest{Action: "click_ref", TabID: "fixture-tab", Generation: 1, Ref: n.Ref})
		_, _, _, guideErr := d.highlightTarget("fixture-tab", &DaemonHighlightTarget{Ref: n.Ref, Generation: 1})
		for _, err := range []error{uiErr, guideErr} {
			control, ok := IsDaemonControlError(err)
			if !ok || control.Code != "ref_not_found" {
				t.Fatalf("excluded ref reached UI/guide: %v", err)
			}
		}
	}
}

func TestCardOpenConfirmPerLeadBoundAndDefaultSharedSubscription(t *testing.T) {
	h := &cardOpenHub{}
	shared, _ := h.attach("livesession", wsdevassets.Current())
	defer h.detach(shared)
	var otherID string
	for _, lead := range []string{"boardsession", "livesession"} {
		count := 1
		if lead == "livesession" {
			count = 17
		}
		for n := 0; n < count; n++ {
			item := &cardOpenItem{kind: CardOpenPreview, path: "/private/target", outside: &cardOpenOutside{replyID: lead}}
			live, _, ok := h.publish(lead, "fixture", h.closeCount(), item)
			if !ok || live != 0 {
				t.Fatalf("publish = %v %d", ok, live)
			}
			if lead == "boardsession" {
				otherID = item.id
			}
		}
	}
	if len(shared.box) != 0 {
		t.Fatal("two-argument attach exposed a confirmation")
	}
	if item, _ := h.confirmation(otherID, false); item == nil {
		t.Fatal("one lead's overflow evicted another's confirmation")
	}
	sub, _ := h.attach("livesession", wsdevassets.Current(), true)
	defer h.detach(sub)
	if len(sub.box) != 16 {
		t.Fatalf("owner mailbox = %d, want 16", len(sub.box))
	}
	h.clear("livesession")
	if len(sub.box) != 0 {
		t.Fatal("close left deliveries behind")
	}
	if item, _ := h.confirmation(otherID, true); item == nil {
		t.Fatal("one lead's close discarded another's confirmation")
	}
}

func TestCardOpenConfirmDecisionInvalidatesInflightRequest(t *testing.T) {
	for _, action := range []string{"metadata", "approve", "dismiss"} {
		for _, change := range []string{"consume", "close"} {
			t.Run(action+"/"+change, func(t *testing.T) {
				f := startCardOpenFixture(t)
				armed := false
				var d *Daemon
				var id string
				d = f.quiet(func(*stubAgentMetaHost) {
					if !armed {
						return
					}
					armed = false
					if change == "consume" {
						if w := cardConfirmRequest(d, "approve", id); w.Code != http.StatusOK {
							t.Fatalf("winning approval = %d", w.Code)
						}
					} else {
						d.CardOpenLeadClosed("livesession")
					}
				})
				d.dir = f.dir
				path := filepath.Join(f.away, "secret.txt")
				id = cardConfirmOpen(t, d, CardOpenPreview, path, 0).RequestID
				armed = true
				if w := cardConfirmRequest(d, action, id); w.Code != http.StatusGone || strings.Contains(w.Body.String(), path) {
					t.Fatalf("%s after %s = %d %s", action, change, w.Code, w.Body.String())
				}
				for _, retry := range []string{"metadata", "approve", "dismiss"} {
					if w := cardConfirmRequest(d, retry, id); w.Code != http.StatusGone {
						t.Fatalf("consumed %s = %d", retry, w.Code)
					}
				}
			})
		}
	}
}

func TestCardOpenConfirmStreamRechecksBeforeDelivery(t *testing.T) {
	for _, change := range []string{"handoff", "missing target", "closed"} {
		t.Run(change, func(t *testing.T) {
			f := startCardOpenFixture(t)
			res := cardConfirmOpen(t, f.d, CardOpenPreview, filepath.Join(f.away, "secret.txt"), 0)
			switch change {
			case "handoff":
				f.setRecord(AgentRecordSnapshot{ReplyID: "livesession", Lead: true, HandedOffAt: "2026-01-02T03:04:05Z"})
			case "missing target":
				if err := os.Remove(filepath.Join(f.away, "secret.txt")); err != nil {
					t.Fatal(err)
				}
			case "closed":
				f.d.CardOpenLeadClosed("livesession")
			}
			_, sink := cardConfirmPage(t, f.d, true)
			if len(sink.events) != 0 {
				t.Fatal("invalid target or lead was delivered")
			}
			if w := cardConfirmRequest(f.d, "approve", res.RequestID); w.Code != 410 {
				t.Fatal("invalid confirmation survived delivery recheck")
			}
			for _, line := range strings.Split(f.log.String(), "\n") {
				if strings.HasPrefix(line, "dashboard: card open ") && strings.Contains(line, f.away) {
					t.Fatal("discard leaked target path")
				}
			}
		})
	}
}

func TestCardOpenConfirmCloseDuringRecheck(t *testing.T) {
	for _, action := range []string{"metadata", "approve", "dismiss"} {
		for _, closedLead := range []string{"boardsession", "livesession"} {
			for _, atLookup := range []int{1, 2} {
				t.Run(fmt.Sprintf("%s/%s/lookup%d", action, closedLead, atLookup), func(t *testing.T) {
					f := startCardOpenFixture(t)
					armed, lookups := false, 0
					var d *Daemon
					d = f.quiet(func(host *stubAgentMetaHost) {
						if !armed {
							return
						}
						lookups++
						if lookups != atLookup {
							return
						}
						armed = false
						host.mu.Lock()
						host.records[closedLead] = AgentRecordSnapshot{ReplyID: closedLead, Lead: true, ClosedAt: "2026-01-02T03:04:05Z"}
						host.mu.Unlock()
						d.CardOpenLeadClosed(closedLead)
						// Reopen before the recheck returns: the current record
						// alone cannot distinguish the old pending decision.
						host.mu.Lock()
						host.records[closedLead] = AgentRecordSnapshot{ReplyID: closedLead, Lead: true}
						host.mu.Unlock()
					})
					d.dir = f.dir
					path := filepath.Join(f.away, "secret.txt")
					res := cardConfirmOpen(t, d, CardOpenPreview, path, 17)
					armed = true // Only interrupt the recheck, never queuing.
					w := cardConfirmRequest(d, action, res.RequestID)
					if armed {
						t.Fatal("recheck did not reach the close hook")
					}
					rec, ok := d.agentRecord("livesession")
					if !ok || !rec.Lead || rec.ClosedAt != "" {
						t.Fatal("requesting lead is not currently open")
					}
					want := http.StatusOK
					if closedLead == "livesession" {
						want = http.StatusGone
					} else if action == "dismiss" {
						want = http.StatusNoContent
					}
					if w.Code != want {
						t.Fatalf("decision = %d %s, want %d", w.Code, w.Body.String(), want)
					}
					if want == http.StatusOK {
						var target cardOpenConfirmation
						if err := json.Unmarshal(w.Body.Bytes(), &target); err != nil || target.RequestID != res.RequestID || target.ResolvedPath != path || target.TargetKind != "file" || target.Line != 17 {
							t.Fatalf("confirmation = %+v (%v)", target, err)
						}
					} else if strings.Contains(w.Body.String(), path) || strings.Contains(w.Body.String(), f.root) {
						t.Fatal("decision response disclosed a path")
					}
					if closedLead == "boardsession" && action == "metadata" {
						if item, _ := d.cardOpens.confirmation(res.RequestID, false); item == nil {
							t.Fatal("metadata consumed the pending decision")
						}
						if w := cardConfirmRequest(d, "approve", res.RequestID); w.Code != http.StatusOK {
							t.Fatalf("approval after metadata = %d", w.Code)
						}
					}
					for _, retry := range []string{"metadata", "approve", "dismiss"} {
						w := cardConfirmRequest(d, retry, res.RequestID)
						if w.Code != http.StatusGone || strings.Contains(w.Body.String(), path) || strings.Contains(w.Body.String(), f.root) {
							t.Fatalf("stale %s = %d %s", retry, w.Code, w.Body.String())
						}
					}
					if closedLead == "livesession" {
						fresh := cardConfirmOpen(t, d, CardOpenPreview, path, 0)
						if w := cardConfirmRequest(d, "approve", fresh.RequestID); w.Code != http.StatusOK {
							t.Fatalf("new request after reopen = %d", w.Code)
						}
					}
				})
			}
		}
	}
}
