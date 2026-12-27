package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeEphemeralCallSource struct {
	mu            sync.Mutex
	rev           uint64
	capacity      int
	totalRecorded uint64
	evictedCount  uint64
	calls         []EphemeralCallDetail
	preExecute    *RouterPreExecuteSummary
	wake          chan struct{}
}

func newFakeEphemeralCallSource() *fakeEphemeralCallSource {
	return &fakeEphemeralCallSource{
		capacity: 50,
		wake:     make(chan struct{}),
	}
}

func (s *fakeEphemeralCallSource) add(d EphemeralCallDetail) {
	s.mu.Lock()
	s.rev++
	s.totalRecorded++
	s.calls = append([]EphemeralCallDetail{d}, s.calls...)
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.Unlock()
}

func (s *fakeEphemeralCallSource) reset(calls []EphemeralCallDetail, totalRecorded, evictedCount uint64) {
	s.mu.Lock()
	s.rev++
	s.calls = append([]EphemeralCallDetail(nil), calls...)
	s.totalRecorded = totalRecorded
	s.evictedCount = evictedCount
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.Unlock()
}

func (s *fakeEphemeralCallSource) update(id string, mutate func(*EphemeralCallDetail)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.calls {
		if s.calls[i].ID == id {
			mutate(&s.calls[i])
			s.rev++
			close(s.wake)
			s.wake = make(chan struct{})
			return true
		}
	}
	return false
}

func (s *fakeEphemeralCallSource) evict(id string) {
	s.mu.Lock()
	s.rev++
	out := s.calls[:0]
	for _, c := range s.calls {
		if c.ID == id {
			s.evictedCount++
			continue
		}
		out = append(out, c)
	}
	s.calls = out
	close(s.wake)
	s.wake = make(chan struct{})
	s.mu.Unlock()
}

func (s *fakeEphemeralCallSource) countsLocked() (on, errCount int) {
	for _, c := range s.calls {
		switch c.Status {
		case "queued", "starting", "resetting", "running":
			on++
		case "failed", "timed_out":
			errCount++
		}
	}
	return on, errCount
}

func (s *fakeEphemeralCallSource) List(session string) EphemeralCallList {
	s.mu.Lock()
	defer s.mu.Unlock()
	on, errCount := s.countsLocked()
	out := make([]EphemeralCallSummary, 0, len(s.calls))
	for _, c := range s.calls {
		if session == "" || c.Session == session {
			out = append(out, c.EphemeralCallSummary)
		}
	}
	return EphemeralCallList{
		Rev:              s.rev,
		Capacity:         s.capacity,
		OnCount:          on,
		ErrCount:         errCount,
		TotalRecorded:    s.totalRecorded,
		EvictedCount:     s.evictedCount,
		Calls:            out,
		RouterPreExecute: s.preExecute,
	}
}

func (s *fakeEphemeralCallSource) Get(id string) (EphemeralCallDetail, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.calls {
		if c.ID == id {
			return c, true
		}
	}
	return EphemeralCallDetail{}, false
}

func (s *fakeEphemeralCallSource) Status() (uint64, int, int, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	on, errCount := s.countsLocked()
	return s.rev, on, errCount, s.wake
}

func TestEphemeralCallsRoutesListFilterDetailEvictionAndLocalGuard(t *testing.T) {
	src := newFakeEphemeralCallSource()
	nowMs := int64(1764572400000)
	startedMs := nowMs + 100
	endedMs := nowMs + 850
	errCode := "timeout"

	src.add(EphemeralCallDetail{
		EphemeralCallSummary: EphemeralCallSummary{
			ID: "ep_done1", Seq: 1, Status: "failed", Role: "tier-router", Tier: "classifier",
			Session: "sess-a", Harness: "codex", Model: "gpt-5.4-mini", Effort: "low", Mode: "pure_one_shot",
			CreatedAt: nowMs, StartedAt: &startedMs, EndedAt: &endedMs, ErrorCode: &errCode,
			Usage: &EphemeralCallUsage{Input: 100, Output: 25},
			Flags: EphemeralCallFlags{Redacted: true},
		},
		SystemPrompt: &EphemeralCallBody{Text: "sys", OriginalBytes: 3},
		Prompt:       &EphemeralCallBody{Text: "prompt", OriginalBytes: 6, Redactions: 1},
		Output:       &EphemeralCallBody{Text: "", OriginalBytes: 0},
		Error:        &EphemeralCallBody{Text: "timed out", OriginalBytes: 9},
	})
	src.add(EphemeralCallDetail{
		EphemeralCallSummary: EphemeralCallSummary{
			ID: "ep_live2", Seq: 2, Status: "running", Role: "companion-director", Tier: "director",
			Session: "sess-b", Harness: "claude", Model: "haiku", Effort: "low", Mode: "bounded_rotation",
			CreatedAt: nowMs + 1000, StartedAt: &startedMs,
		},
		SystemPrompt: &EphemeralCallBody{Text: "sys2", OriginalBytes: 4},
		Prompt:       &EphemeralCallBody{Text: "prompt2", OriginalBytes: 7},
	})

	d := authFixture(t)
	d.lan = true
	d.ephemeralCalls = src
	lanToken, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}

	// Non-local viewers (LAN token) receive 404 on both routes.
	localPeer := authRequest(http.MethodGet, "/", "").RemoteAddr
	lanPeer := net.JoinHostPort(net.IPv4(192, 0, 2, 8).String(), "8888")
	for _, path := range []string{"/api/ephemeral/calls", "/api/ephemeral/calls/ep_done1"} {
		for _, v := range []viewer{
			{peer: lanPeer, host: "dashboard.example", cookie: lanToken},
			{peer: lanPeer, host: "localhost:43210", cookie: lanToken},
			{peer: localPeer, host: "dashboard.example", cookie: lanToken},
		} {
			if w := serve(d, v, http.MethodGet, path, ""); w.Code != http.StatusNotFound {
				t.Fatalf("LAN viewer on %s = %d, want 404", path, w.Code)
			}
		}
	}

	// Local viewer gets full list with contract shape.
	req := authRequest(http.MethodGet, "/api/ephemeral/calls", "")
	req.AddCookie(authCookie(t, d))
	w := authServe(d, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/ephemeral/calls = %d %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	var list EphemeralCallList
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Rev != 2 || list.Capacity != 50 || list.OnCount != 1 || list.ErrCount != 1 || list.TotalRecorded != 2 || len(list.Calls) != 2 {
		t.Fatalf("list = %+v", list)
	}

	// ?session= filters calls while counts remain global.
	reqSess := authRequest(http.MethodGet, "/api/ephemeral/calls?session=sess-a", "")
	reqSess.AddCookie(authCookie(t, d))
	wSess := authServe(d, reqSess)
	if wSess.Code != http.StatusOK {
		t.Fatalf("GET /api/ephemeral/calls?session=sess-a = %d", wSess.Code)
	}
	var filtered EphemeralCallList
	if err := json.Unmarshal(wSess.Body.Bytes(), &filtered); err != nil {
		t.Fatal(err)
	}
	if len(filtered.Calls) != 1 || filtered.Calls[0].ID != "ep_done1" || filtered.OnCount != 1 || filtered.ErrCount != 1 {
		t.Fatalf("filtered list = %+v", filtered)
	}

	// Detail route returns full payload and 404 after eviction.
	reqDet := authRequest(http.MethodGet, "/api/ephemeral/calls/ep_done1", "")
	reqDet.AddCookie(authCookie(t, d))
	wDet := authServe(d, reqDet)
	if wDet.Code != http.StatusOK {
		t.Fatalf("GET detail = %d %s", wDet.Code, wDet.Body.String())
	}
	var det EphemeralCallDetail
	if err := json.Unmarshal(wDet.Body.Bytes(), &det); err != nil {
		t.Fatal(err)
	}
	if det.ID != "ep_done1" || det.Prompt == nil || det.Prompt.Redactions != 1 || det.Error == nil || det.Error.Text != "timed out" {
		t.Fatalf("detail = %+v", det)
	}

	src.evict("ep_done1")
	reqEvicted := authRequest(http.MethodGet, "/api/ephemeral/calls/ep_done1", "")
	reqEvicted.AddCookie(authCookie(t, d))
	if wEv := authServe(d, reqEvicted); wEv.Code != http.StatusNotFound {
		t.Fatalf("evicted detail = %d, want 404", wEv.Code)
	}
}

func TestEphemeralCallsRailEventConnectTransitionAndNonLocalSuppression(t *testing.T) {
	src := newFakeEphemeralCallSource()
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.EphemeralCalls = src
	})

	// Local rail stream gets initial ephemeral-calls event on connect (even at rev=0)
	// and another event on transition.
	rail := openSSE(t, f.base+"/rail/events")
	waitEvent := func(wantSubstr string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case ev := <-rail:
				if ev.name == ephemeralCallsEvent && strings.Contains(ev.data, wantSubstr) {
					return
				}
			case <-time.After(20 * time.Millisecond):
			}
		}
		t.Fatalf("did not receive %s containing %q", ephemeralCallsEvent, wantSubstr)
	}

	waitEvent(`"rev":0,"on":0,"err":0`)

	src.add(EphemeralCallDetail{
		EphemeralCallSummary: EphemeralCallSummary{
			ID: "ep_run1", Seq: 1, Status: "running", Role: "tier-router",
		},
	})
	waitEvent(`"rev":1,"on":1,"err":0`)

	// Non-local (LAN-token) rail stream must NEVER receive ephemeral-calls.
	fLan := startPageFixture(t, func(o *DaemonOptions) {
		o.LAN = true
		o.bindHost = "127.0.0.1"
		o.EphemeralCalls = src
	})
	lanToken, err := fLan.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	req := authRequest(http.MethodGet, "/rail/events", "").WithContext(ctx)
	req.RemoteAddr = net.JoinHostPort(net.IPv4(192, 0, 2, 8).String(), "9999")
	req.Host = "dashboard.example"
	req.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: lanToken})
	rec := &syncFlushRecorder{header: make(http.Header)}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fLan.d.Handler().ServeHTTP(rec, req)
	}()

	// Trigger a state change while the LAN stream is open.
	time.Sleep(80 * time.Millisecond)
	src.add(EphemeralCallDetail{
		EphemeralCallSummary: EphemeralCallSummary{
			ID: "ep_fail2", Seq: 2, Status: "failed", Role: "tier-router",
		},
	})
	time.Sleep(80 * time.Millisecond)
	cancel()
	<-done
	body := rec.snapshot()
	if strings.Contains(body, "event: "+ephemeralCallsEvent) {
		t.Fatalf("non-local rail stream emitted %s:\n%s", ephemeralCallsEvent, body)
	}
}

func TestEphemeralTriggerInTheShellBarAndLocalGate(t *testing.T) {
	src := newFakeEphemeralCallSource()
	f := startPageFixture(t,
		func(o *DaemonOptions) { o.EphemeralCalls = src },
		withHolders(newFakeHolders()),
	)
	_, shell := get(t, f.base+"/s/livesession")
	right := strings.Index(shell, `<div class="bot-right" id="slot-bot-right">`)
	usage := strings.Index(shell, `class="usage-toggle"`)
	ep := strings.Index(shell, `<button type="button" class="ep-trigger" id="ephemeral-trigger" data-state="idle" data-has-err="false"`)
	hd := strings.Index(shell, `<button type="button" class="hd-trigger" id="holders-trigger" data-state="zero"`)
	footerRel := -1
	if right >= 0 {
		footerRel = strings.Index(shell[right:], `</footer>`)
	}
	if right < 0 || usage < right || ep < usage || hd < ep || footerRel < 0 || hd > right+footerRel {
		t.Fatalf("bottom bar order: right=%d usage=%d ep=%d hd=%d footerEnd=%d", right, usage, ep, hd, right+footerRel)
	}
	wants := []string{
		`aria-haspopup="dialog" aria-controls="ep-pop" aria-expanded="false"`,
		`<span class="ep-count" id="ep-count">0</span>`,
	}
	if name, _ := ephemeralAuditAsset(); name != "" {
		wants = append(wants, `window.wsEphemeralAuditModule = "/s/ephemeral-audit-`)
	} else if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
		t.Fatal("ephemeral audit module missing; build the frontend before testing")
	} else {
		t.Log("module hook assertion not run: frontend build has not emitted the ephemeral audit module")
	}
	for _, want := range wants {
		if !strings.Contains(shell, want) {
			t.Errorf("shell HTML lacks %q", want)
		}
	}

	// Framed session page never carries the shell-level trigger or module hook.
	_, frame := get(t, f.base+"/s/livesession?frame=1")
	for _, gone := range []string{`id="ephemeral-trigger"`, `wsEphemeralAuditModule`} {
		if strings.Contains(frame, gone) {
			t.Errorf("framed page unexpectedly contains %s", gone)
		}
	}

	// Unconfigured daemon renders no trigger.
	bare := startPageFixture(t)
	if _, bareShell := get(t, bare.base+"/s/livesession"); strings.Contains(bareShell, `id="ephemeral-trigger"`) {
		t.Errorf("unconfigured daemon rendered ephemeral trigger")
	}

	// Non-local (LAN-token) viewer does not receive the trigger in shell HTML.
	fLan := startPageFixture(t, func(o *DaemonOptions) {
		o.LAN = true
		o.bindHost = "127.0.0.1"
		o.EphemeralCalls = src
	})
	lanToken, err := fLan.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	lanPeer := net.JoinHostPort(net.IPv4(192, 0, 2, 8).String(), "7777")
	wLan := serve(fLan.d, viewer{peer: lanPeer, host: "dashboard.example", cookie: lanToken}, http.MethodGet, "/s/livesession", "")
	if wLan.Code != http.StatusOK {
		t.Fatalf("LAN shell status = %d, want 200", wLan.Code)
	}
	if strings.Contains(wLan.Body.String(), `id="ephemeral-trigger"`) {
		t.Errorf("non-local viewer shell HTML rendered ephemeral trigger")
	}
}

type syncFlushRecorder struct {
	mu     sync.Mutex
	header http.Header
	code   int
	buf    bytes.Buffer
}

func (r *syncFlushRecorder) Header() http.Header { return r.header }
func (r *syncFlushRecorder) WriteHeader(code int) {
	r.mu.Lock()
	if r.code == 0 {
		r.code = code
	}
	r.mu.Unlock()
}
func (r *syncFlushRecorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.buf.Write(p)
}
func (r *syncFlushRecorder) Flush() {}
func (r *syncFlushRecorder) snapshot() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

func TestEphemeralCallsFoldJSON(t *testing.T) {
	src := newFakeEphemeralCallSource()
	thought, visible := int64(7), int64(0)
	src.add(EphemeralCallDetail{EphemeralCallSummary: EphemeralCallSummary{
		ID: "ep_fold", Status: "failed", Flags: EphemeralCallFlags{Rejected: true},
		Usage: &EphemeralCallUsage{Output: 7, ThoughtTokens: &thought, VisibleOutputTokens: &visible},
		Fold: &EphemeralFoldDiagnostics{
			ObservedWindow: 1048576, EffectiveWindow: 500000, Source: "overflow", FixedBytes: 42,
			DeltaBytes: 100, DeltaBudget: 120, Pass: 2, Attempt: 1, Validation: "rejected",
		},
	}})
	src.add(EphemeralCallDetail{EphemeralCallSummary: EphemeralCallSummary{
		ID: "ep_plain", Status: "succeeded", Usage: &EphemeralCallUsage{Output: 7},
	}})
	d := authFixture(t)
	d.ephemeralCalls = src
	getJSON := func(path string, dst any) {
		t.Helper()
		req := authRequest(http.MethodGet, ephemeralCallsRoute+path, "")
		req.AddCookie(authCookie(t, d))
		w := authServe(d, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
	var list struct {
		Calls []map[string]any `json:"calls"`
	}
	getJSON("", &list)
	if len(list.Calls) != 2 {
		t.Fatalf("calls = %d", len(list.Calls))
	}
	wantFold := map[string]any{
		"observed_window": 1048576.0, "effective_window": 500000.0, "source": "overflow",
		"fixed_bytes": 42.0, "delta_bytes": 100.0, "delta_budget": 120.0,
		"pass": 2.0, "attempt": 1.0, "validation": "rejected",
	}
	for _, row := range list.Calls {
		id, _ := row["id"].(string)
		var detail map[string]any
		getJSON("/"+id, &detail)
		for _, fields := range []map[string]any{row, detail} {
			fold, present := fields["fold"]
			usage := map[string]any{"output": 7.0}
			if id == "ep_fold" {
				usage["thought_tokens"] = 7.0
				usage["visible_output_tokens"] = 0.0
				if !reflect.DeepEqual(fold, wantFold) {
					t.Fatalf("fold = %v, want %v", fold, wantFold)
				}
			} else if present {
				t.Fatalf("unexpected fold for plain call: %v", fold)
			}
			if !reflect.DeepEqual(fields["usage"], usage) {
				t.Fatalf("usage for %s = %v, want %v", id, fields["usage"], usage)
			}
		}
	}
}

func TestEphemeralCallsRouterPreExecuteGET(t *testing.T) {
	src := newFakeEphemeralCallSource()
	src.preExecute = &RouterPreExecuteSummary{
		Counts: map[string]uint64{"http_input_ineligible": 2},
		Recent: []RouterSkip{
			{At: 7, Session: "sess-a", Stage: "http", Reason: "http_input_ineligible"},
			{At: 8, Session: "sess-a", Stage: "explore", Reason: "explore_spec_failed", SubReason: "tier_resolution"},
			{At: 9, Session: "sess-a", Stage: "classify", Reason: "classifier_execute_failed"},
		},
	}
	d := authFixture(t)
	d.ephemeralCalls = src
	req := authRequest(http.MethodGet, "/api/ephemeral/calls?session=sess-a", "")
	req.AddCookie(authCookie(t, d))
	w := authServe(d, req)
	var list EphemeralCallList
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || list.RouterPreExecute == nil ||
		list.RouterPreExecute.Counts["http_input_ineligible"] != 2 || len(list.RouterPreExecute.Recent) != 3 ||
		list.RouterPreExecute.Recent[0].Session != "sess-a" {
		t.Fatalf("GET with pre-execute = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"router_pre_execute"`) {
		t.Fatalf("GET omitted router_pre_execute: %s", w.Body.String())
	}
	// sub_reason is additive and per-row: the classified spec failure
	// carries its closed-enum code, unclassified rows omit the key.
	if list.RouterPreExecute.Recent[1].SubReason != "tier_resolution" || list.RouterPreExecute.Recent[2].SubReason != "" {
		t.Fatalf("recent sub_reasons = %+v", list.RouterPreExecute.Recent)
	}
	if !strings.Contains(w.Body.String(), `"sub_reason":"tier_resolution"`) {
		t.Fatalf("GET omitted classified sub_reason: %s", w.Body.String())
	}
	var rawList map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &rawList); err != nil {
		t.Fatal(err)
	}
	preExecute, _ := rawList["router_pre_execute"].(map[string]any)
	recent, _ := preExecute["recent"].([]any)
	if len(recent) != 3 {
		t.Fatalf("raw recent = %v", preExecute["recent"])
	}
	for i, row := range recent {
		entry, _ := row.(map[string]any)
		_, present := entry["sub_reason"]
		switch i {
		case 1:
			if !present || entry["sub_reason"] != "tier_resolution" {
				t.Fatalf("classified row sub_reason = %v present=%v", entry["sub_reason"], present)
			}
		default:
			if present {
				t.Fatalf("unclassified row %d leaked sub_reason: %v", i, entry)
			}
		}
	}

	d.ephemeralCalls = newFakeEphemeralCallSource()
	req = authRequest(http.MethodGet, "/api/ephemeral/calls", "")
	req.AddCookie(authCookie(t, d))
	w = authServe(d, req)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "router_pre_execute") {
		t.Fatalf("GET without pre-execute = %d %s", w.Code, w.Body.String())
	}

	// A summary whose rows are all unclassified omits sub_reason entirely
	// while still carrying router_pre_execute.
	omitted := newFakeEphemeralCallSource()
	omitted.preExecute = &RouterPreExecuteSummary{
		Counts: map[string]uint64{"classifier_execute_failed": 1},
		Recent: []RouterSkip{{At: 11, Session: "sess-a", Stage: "classify", Reason: "classifier_execute_failed"}},
	}
	d.ephemeralCalls = omitted
	req = authRequest(http.MethodGet, "/api/ephemeral/calls", "")
	req.AddCookie(authCookie(t, d))
	w = authServe(d, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"router_pre_execute"`) || strings.Contains(w.Body.String(), "sub_reason") {
		t.Fatalf("GET with only unclassified rows = %d %s", w.Code, w.Body.String())
	}
}

// A parsed verdict is served in the local detail only. Calls and payloads
// without one, as from an older daemon, stay valid.
func TestRouterEphemeralVerdictDetailOnlyAndLocalGuard(t *testing.T) {
	src := newFakeEphemeralCallSource()
	src.add(EphemeralCallDetail{
		EphemeralCallSummary: EphemeralCallSummary{ID: "ep_router", Status: "succeeded", Role: "user-message-router"},
		Output:               &EphemeralCallBody{Text: "{}", OriginalBytes: 2},
		RouterVerdict: &RouterVerdict{
			Route: "lead", Confidence: "medium", Mixed: true,
			OverrideReason: []string{"mixed", "non_high_confidence"}, RouteReason: "rationale-text",
		},
	})
	src.add(EphemeralCallDetail{
		EphemeralCallSummary: EphemeralCallSummary{ID: "ep_bare", Status: "succeeded", Role: "user-message-router"},
		RouterVerdict:        &RouterVerdict{Route: "explore_new", Confidence: "high"},
	})
	src.add(EphemeralCallDetail{EphemeralCallSummary: EphemeralCallSummary{ID: "ep_older", Status: "succeeded", Role: "user-message-router"}})
	d := authFixture(t)
	d.lan = true
	d.ephemeralCalls = src
	lanToken, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	lan := viewer{peer: net.JoinHostPort(net.IPv4(192, 0, 2, 8).String(), "8888"), host: "dashboard.example", cookie: lanToken}
	if w := serve(d, lan, http.MethodGet, ephemeralCallsRoute+"/ep_router", ""); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "rationale-text") {
		t.Fatalf("LAN detail = %d", w.Code)
	}
	get := func(path string) []byte {
		t.Helper()
		req := authRequest(http.MethodGet, ephemeralCallsRoute+path, "")
		req.AddCookie(authCookie(t, d))
		w := authServe(d, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	if list := string(get("")); strings.Contains(list, "router_verdict") || strings.Contains(list, "rationale-text") {
		t.Fatalf("list holds verdict data: %s", list)
	}
	for id, want := range map[string]any{
		"ep_router": map[string]any{
			"route": "lead", "confidence": "medium", "mixed": true,
			"override_reason": []any{"mixed", "non_high_confidence"}, "route_reason": "rationale-text",
		},
		"ep_bare":  map[string]any{"route": "explore_new", "confidence": "high", "mixed": false},
		"ep_older": nil,
	} {
		raw := get("/" + id)
		var fields map[string]any
		var detail EphemeralCallDetail
		if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(raw, &detail) != nil {
			t.Fatalf("%s: detail does not decode: %s", id, raw)
		}
		got, present := fields["router_verdict"]
		if present != (want != nil) || !reflect.DeepEqual(got, want) || (detail.RouterVerdict != nil) != present {
			t.Fatalf("%s: router_verdict = %v, want %v", id, got, want)
		}
	}
}
