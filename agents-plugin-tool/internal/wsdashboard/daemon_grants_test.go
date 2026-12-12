package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"golang.org/x/net/websocket"
)

type fakeGrantClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeGrantClock(start time.Time) *fakeGrantClock {
	return &fakeGrantClock{now: start}
}

func (c *fakeGrantClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeGrantClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type stubAgentLabelHost struct {
	records map[string]AgentRecordSnapshot
}

func (s *stubAgentLabelHost) Handler() http.Handler      { return http.NotFoundHandler() }
func (s *stubAgentLabelHost) Start(func(string, string)) {}
func (s *stubAgentLabelHost) InboxChanged(string)        {}
func (s *stubAgentLabelHost) Close()                     {}
func (s *stubAgentLabelHost) AgentRecord(replyID string) (AgentRecordSnapshot, bool) {
	rec, ok := s.records[replyID]
	return rec, ok
}

func waitDaemonTabsReady(t *testing.T, d *Daemon, cond string, check func([]DaemonTabInfo) bool) []DaemonTabInfo {
	t.Helper()
	var last []DaemonTabInfo
	wstestutil.Wait(t, cond, func() (bool, string) {
		last = d.DaemonTabs()
		if check(last) {
			return true, ""
		}
		return false, fmt.Sprintf("tabs=%+v", last)
	})
	return last
}

func waitWSEventWithBudget(t *testing.T, events <-chan sseEvent, name string) sseEvent {
	t.Helper()
	deadline := wstestutil.Deadline(t, 5*time.Second)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("stream closed while waiting for event %q", name)
			}
			if ev.name == name {
				return ev
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for WS event %q", name)
		}
	}
}

func waitBridgePendingCount(t *testing.T, d *Daemon, want int) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("pending bridge count == %d", want), func() (bool, string) {
		d.daemonBridge.mu.Lock()
		n := len(d.daemonBridge.pending)
		d.daemonBridge.mu.Unlock()
		return n == want, fmt.Sprintf("pending=%d", n)
	})
}

func postGrantsRevoke(t *testing.T, f *pageFixture, body any) *http.Response {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, f.base+DaemonGrantsRevokePath, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", f.base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(localhostTestCookie(t, f.d))
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func getGrants(t *testing.T, f *pageFixture, query string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, f.base+DaemonGrantsPath+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(localhostTestCookie(t, f.d))
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestDaemonGrantsNormalizeScope(t *testing.T) {
	// Valid cases.
	valid := []struct {
		raw      string
		allowMCP bool
		want     DaemonPermissionScope
	}{
		{
			raw:      "daemon.curl:post:/rail/memos",
			allowMCP: false,
			want:     DaemonPermissionScope{Scope: "daemon.curl:POST:/rail/memos", Kind: "curl", Label: "POST /rail/memos"},
		},
		{
			raw:      "daemon.curl:DELETE:/a/./b",
			allowMCP: false,
			want:     DaemonPermissionScope{Scope: "daemon.curl:DELETE:/a/b", Kind: "curl", Label: "DELETE /a/b"},
		},
		{
			raw:      "daemon.ui:click_ref",
			allowMCP: false,
			want:     DaemonPermissionScope{Scope: "daemon.ui:click_ref", Kind: "ui", Label: "daemon.ui · click_ref"},
		},
		{
			raw:      "daemon.ui:fill_ref",
			allowMCP: false,
			want:     DaemonPermissionScope{Scope: "daemon.ui:fill_ref", Kind: "ui", Label: "daemon.ui · fill_ref"},
		},
		{
			raw:      "mcp:config.tune",
			allowMCP: true,
			want:     DaemonPermissionScope{Scope: "mcp:config.tune", Kind: "mcp", Label: "mcp · config.tune"},
		},
		{
			raw:      "mcp:git.commit_v2-beta",
			allowMCP: true,
			want:     DaemonPermissionScope{Scope: "mcp:git.commit_v2-beta", Kind: "mcp", Label: "mcp · git.commit_v2-beta"},
		},
	}
	for _, tc := range valid {
		got, err := NormalizeDaemonScope(tc.raw, tc.allowMCP)
		if err != nil {
			t.Errorf("NormalizeDaemonScope(%q, %v) unexpected err: %v", tc.raw, tc.allowMCP, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeDaemonScope(%q, %v) = %+v, want %+v", tc.raw, tc.allowMCP, got, tc.want)
		}
	}

	// Invalid request rejections.
	invalid := []struct {
		raw      string
		allowMCP bool
	}{
		{"", true},
		{" daemon.ui:click_ref", true},
		{"daemon.ui:click_ref ", true},
		{"daemon.curl:POST:/a b", true},
		{"daemon.ui:click_ref\n", true},
		{"*", true},
		{"daemon.curl:POST:*", true},
		{"daemon.curl:*:/rail/memos", true},
		{"daemon.ui:*", true},
		{"mcp:*", true},
		{"daemon.curl:POST", true},
		{"daemon.curl::/rail/memos", true},
		{"daemon.curl:POST:", true},
		{"daemon.curl:GET:/health", true},
		{"daemon.curl:HEAD:/health", true},
		{"daemon.curl:POST:/rail/memos?x=1", true},
		{"daemon.curl:POST:/rail/memos#frag", true},
		{"daemon.curl:POST:/a/../rail/memos", true},
		{"daemon.ui:navigate", true},
		{"daemon.ui:CLICK_REF", true},
		{"daemon.ui:", true},
		{"mcp:config.tune", false}, // non-companion-work rejected per (164)
		{"mcp:", true},
		{"mcp:daemon", true},
		{"mcp:daemon.curl", true},
		{"mcp:Daemon.ui", true},
		{"mcp:.bad", true},
		{"mcp:bad.", true},
		{"mcp:bad..tool", true},
		{"mcp:-leading", true},
		{"mcp:bad/slash", true},
		{"unknown:foo", true},
	}
	for _, tc := range invalid {
		_, err := NormalizeDaemonScope(tc.raw, tc.allowMCP)
		dce, ok := IsDaemonControlError(err)
		if !ok || dce.Code != "invalid_request" {
			t.Errorf("NormalizeDaemonScope(%q, %v) -> (%v), want invalid_request", tc.raw, tc.allowMCP, err)
		}
	}

	// Forbidden curl paths must return forbidden_path.
	forbidden := []string{
		"daemon.curl:POST:/api/daemon/grants",
		"daemon.curl:POST:/api/daemon/grants/",
		"daemon.curl:POST:/api/daemon/grants/revoke",
		"daemon.curl:POST:/API/Daemon/Grants/revoke",
		"daemon.curl:POST:/api/daemon/bridge-reply",
		"daemon.curl:POST:/api/config/set",
		"daemon.curl:POST:/auth/cookie",
		"daemon.curl:POST:/shutdown",
	}
	for _, raw := range forbidden {
		_, err := NormalizeDaemonScope(raw, true)
		dce, ok := IsDaemonControlError(err)
		if !ok || dce.Code != "forbidden_path" {
			t.Errorf("NormalizeDaemonScope(%q) -> (%v), want forbidden_path", raw, err)
		}
	}
}

func TestDaemonGrantStoreClockExpiryExtendIsolationAndZeroIO(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	clk := newFakeGrantClock(t0)
	store := daemonGrantStore{now: clk.Now}

	scopeUI := DaemonPermissionScope{Scope: "daemon.ui:click_ref", Kind: "ui", Label: "daemon.ui · click_ref"}
	scopeCurl := DaemonPermissionScope{Scope: "daemon.curl:POST:/rail/memos", Kind: "curl", Label: "POST /rail/memos"}

	// Empty callerSessionID fails closed (no read, no write).
	if got, _ := store.Grant("", "No Session", []DaemonPermissionScope{scopeUI}, 5*time.Minute, "reactive_5m"); len(got) != 0 {
		t.Fatalf("empty caller Grant returned %v, want empty", got)
	}
	if store.Check("", scopeUI.Scope) || store.Check("sess-a", "") {
		t.Fatal("empty caller or scope must never pass Check")
	}
	if ok, _ := store.HasAllWithMinTTL("", []string{scopeUI.Scope}, time.Minute); ok {
		t.Fatal("empty caller must never pass HasAllWithMinTTL")
	}

	// Initial 5m grant for sess-a.
	granted, exp := store.Grant("sess-a", "Lead Alpha", []DaemonPermissionScope{scopeUI}, 5*time.Minute, "reactive_5m")
	if !reflect.DeepEqual(granted, []string{scopeUI.Scope}) || exp != t0.Add(5*time.Minute).UnixMilli() {
		t.Fatalf("initial Grant = (%v, %d), want ([%s], %d)", granted, exp, scopeUI.Scope, t0.Add(5*time.Minute).UnixMilli())
	}
	if !store.Check("sess-a", scopeUI.Scope) {
		t.Fatal("sess-a should have active grant")
	}
	// Isolation: sess-b must not see sess-a's grant.
	if store.Check("sess-b", scopeUI.Scope) {
		t.Fatal("sess-b must not inherit sess-a's grant")
	}
	if ok, earliest := store.HasAllWithMinTTL("sess-a", []string{scopeUI.Scope}, 5*time.Minute); !ok || earliest != exp {
		t.Fatalf("HasAllWithMinTTL(5m) = (%v, %d), want (true, %d)", ok, earliest, exp)
	}
	if ok, _ := store.HasAllWithMinTTL("sess-a", []string{scopeUI.Scope}, 6*time.Minute); ok {
		t.Fatal("HasAllWithMinTTL(6m) should be false for 5m grant")
	}

	snap1 := store.List("sess-a")
	if len(snap1) != 1 {
		t.Fatalf("List(sess-a) len = %d, want 1", len(snap1))
	}
	origID := snap1[0].GrantID
	origCreated := snap1[0].CreatedAt
	if !strings.HasPrefix(origID, "grant-") || snap1[0].CallerLabel != "Lead Alpha" || origCreated != t0.UnixMilli() {
		t.Fatalf("unexpected initial snapshot: %+v", snap1[0])
	}

	// Extend at t0+2m with 15m -> expires at t0+17m, keeping original GrantID/CallerLabel/CreatedAt.
	clk.Advance(2 * time.Minute)
	_, exp2 := store.Grant("sess-a", "Renamed Later", []DaemonPermissionScope{scopeUI, scopeCurl}, 15*time.Minute, "bundle_15m")
	wantExp2 := t0.Add(17 * time.Minute).UnixMilli()
	if exp2 != wantExp2 {
		t.Fatalf("extended earliest exp = %d, want %d", exp2, wantExp2)
	}
	snap2 := store.List("sess-a")
	if len(snap2) != 2 {
		t.Fatalf("List(sess-a) after extend len = %d, want 2", len(snap2))
	}
	var gotUI DaemonGrantSnapshot
	for _, g := range snap2 {
		if g.Scope == scopeUI.Scope {
			gotUI = g
		}
	}
	if gotUI.GrantID != origID || gotUI.CallerLabel != "Lead Alpha" || gotUI.CreatedAt != origCreated || gotUI.ExpiresAt != wantExp2 || gotUI.TTLSec != 900 || gotUI.Source != "bundle_15m" {
		t.Fatalf("extended UI grant did not preserve identity or advance expiry: %+v", gotUI)
	}

	// Non-extending shorter grant (5m at t0+3m -> t0+8m < t0+17m) must NOT shrink expiry or overwrite TTLSec/Source.
	clk.Advance(1 * time.Minute)
	_, exp3 := store.Grant("sess-a", "Other", []DaemonPermissionScope{scopeUI}, 5*time.Minute, "reactive_5m")
	if exp3 != wantExp2 {
		t.Fatalf("non-extending grant shrank expiry to %d, want %d", exp3, wantExp2)
	}
	for _, g := range store.List("sess-a") {
		if g.Scope == scopeUI.Scope && (g.ExpiresAt != wantExp2 || g.TTLSec != 900 || g.Source != "bundle_15m") {
			t.Fatalf("non-extending grant mutated existing metadata: %+v", g)
		}
	}

	// Exact expiry boundary: 1ms before expiry is active, exact expiry ms is lazily pruned.
	clk.Advance(14*time.Minute - time.Millisecond)
	if !store.Check("sess-a", scopeUI.Scope) {
		t.Fatal("grant must remain active 1ms before expiry")
	}
	clk.Advance(time.Millisecond)
	if store.Check("sess-a", scopeUI.Scope) {
		t.Fatal("grant must expire at exact expires_at boundary")
	}
	if list := store.List(""); len(list) != 0 {
		t.Fatalf("expired grants were not lazily pruned: %+v", list)
	}

	// Zero disk I/O verification for resolveCallerLabel and store operations:
	// even with d.meta == nil and a label.json present on disk, resolveCallerLabel
	// must NOT read disk, and grant/check/revoke must create zero files.
	stateDir := t.TempDir()
	sessID := "replyzeroio"
	if err := os.MkdirAll(SessionDir(stateDir, sessID), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeSessionLabel(SessionDir(stateDir, sessID), "Disk Only Label"); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{dir: stateDir}
	if got := d.resolveCallerLabel(sessID); got != sessID {
		t.Fatalf("resolveCallerLabel with meta=nil read disk label %q, want replyID fallback %q", got, sessID)
	}

	// In-memory label precedence: agent record -> index -> meta labels.
	d.agents = &stubAgentLabelHost{records: map[string]AgentRecordSnapshot{
		sessID: {ReplyID: sessID, Label: "Agent Record Label"},
	}}
	if got := d.resolveCallerLabel(sessID); got != "Agent Record Label" {
		t.Fatalf("resolveCallerLabel from agentRecord = %q, want Agent Record Label", got)
	}
	d.index = &Index{
		sessions: map[string]*indexEntry{
			sessID: {session: Session{Registration: Registration{ReplyID: sessID}, Label: "Index Label"}},
		},
		opts: IndexOptions{Now: clk.Now},
	}
	d.index.publishRowsForTest()
	if got := d.resolveCallerLabel(sessID); got != "Index Label" {
		t.Fatalf("resolveCallerLabel from index = %q, want Index Label", got)
	}
	d.meta = &wsmeta.Store{}
	d.labels = map[string]string{sessID: "Meta Memory Label"}
	if got := d.resolveCallerLabel(sessID); got != "Meta Memory Label" {
		t.Fatalf("resolveCallerLabel from meta labels = %q, want Meta Memory Label", got)
	}

	// Confirm pure in-memory store operations create zero files under an empty dir.
	emptyDir := t.TempDir()
	d2 := &Daemon{dir: emptyDir}
	d2.daemonBridge.grants.now = clk.Now
	d2.daemonBridge.grants.Grant(sessID, d2.resolveCallerLabel(sessID), []DaemonPermissionScope{scopeUI}, 5*time.Minute, "reactive_5m")
	_ = d2.daemonBridge.grants.Check(sessID, scopeUI.Scope)
	_ = d2.daemonBridge.grants.List("")
	_, _ = d2.daemonBridge.grants.RevokeSession(sessID)
	entries, err := os.ReadDir(emptyDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("in-memory grant store touched disk in %s: %v", filepath.Base(emptyDir), entries)
	}
}

func TestDaemonGrantsBridgeApprovalAutoApproveAndInvalidTTL(t *testing.T) {
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Agents = &stubAgentLabelHost{records: map[string]AgentRecordSnapshot{
			"sessa": {ReplyID: "sessa", Label: "Session Alpha"},
		}}
	})
	t0 := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)
	clk := newFakeGrantClock(t0)
	f.d.daemonBridge.grants.now = clk.Now

	scope := "daemon.curl:POST:/rail/memos"

	// Pre-seed a grant for sessa, then verify NO visible tab STILL fails closed no_active_tab (Decision 159).
	f.d.daemonBridge.grants.Grant("sessa", "Session Alpha", []DaemonPermissionScope{
		{Scope: scope, Kind: "curl", Label: "POST /rail/memos"},
	}, 5*time.Minute, "reactive_5m")
	noTabRes := f.d.RequestDaemonConfirmation(context.Background(), DaemonConfirmRequest{
		CallerSessionID: "sessa",
		Tool:            "daemon.curl",
		Kind:            "curl",
		Method:          "POST",
		Path:            "/rail/memos",
		Scope:           scope,
		ScopeLabel:      "POST /rail/memos",
		Summary:         "POST /rail/memos",
		CompanionPause:  true,
	})
	if noTabRes.Approved || noTabRes.Code != "no_active_tab" {
		t.Fatalf("grant with no visible tab = %+v, want no_active_tab", noTabRes)
	}

	// Connect a visible tab: pre-existing grant approves immediately with NO banner and NO companionPhone pause.
	tab := openWS(t, f.base, "/rail/events?bridge=1&tab_id=tab-grants&display=1", f.base, true)
	waitDaemonTabsReady(t, f.d, "tab-grants visible", func(tabs []DaemonTabInfo) bool { return len(tabs) == 1 })
	// Initial grant state is pushed to the newly connected tab.
	initEv := waitWSEventWithBudget(t, tab.events, DaemonGrantStateEvent)
	if !strings.Contains(initEv.data, scope) {
		t.Fatalf("initial daemon-grant-state = %s, want scope %s", initEv.data, scope)
	}

	fastRes := f.d.RequestDaemonConfirmation(context.Background(), DaemonConfirmRequest{
		CallerSessionID: "sessa",
		Tool:            "daemon.curl",
		Kind:            "curl",
		Method:          "POST",
		Path:            "/rail/memos",
		Scope:           scope,
		ScopeLabel:      "POST /rail/memos",
		Summary:         "POST /rail/memos",
		CompanionPause:  true,
	})
	if !fastRes.Approved || fastRes.TabID != "tab-grants" {
		t.Fatalf("grant-covered confirmation = %+v, want approved on tab-grants", fastRes)
	}
	if pa := f.d.CompanionPhone().Snapshot().PendingApproval; pa != nil {
		t.Fatalf("grant-covered call must not pause companionPhone: %+v", pa)
	}

	// Clear pre-seeded grant so we can test reactive approval, invalid_ttl, auto-approve, dismiss, deny.
	f.d.RevokeDaemonGrantsForSession("sessa")
	revokeEv := waitWSEventWithBudget(t, tab.events, DaemonGrantStateEvent)
	if !strings.Contains(revokeEv.data, `"grants":[]`) {
		t.Fatalf("after session revoke event = %s, want empty grants", revokeEv.data)
	}

	// 1. T0 backward compat: omitted ttl_sec approves 1-shot and creates NO grant.
	resCh := make(chan DaemonConfirmResult, 1)
	go func() {
		resCh <- f.d.RequestDaemonConfirmation(context.Background(), DaemonConfirmRequest{
			CallerSessionID: "sessa",
			Tool:            "daemon.curl",
			Kind:            "curl",
			Method:          "POST",
			Path:            "/rail/memos",
			Scope:           scope,
			ScopeLabel:      "POST /rail/memos",
			Summary:         "POST /rail/memos",
		})
	}()
	ev := waitWSEventWithBudget(t, tab.events, DaemonConfirmRequestEvent)
	var pushed confirmPushPayload
	if err := json.Unmarshal([]byte(ev.data), &pushed); err != nil {
		t.Fatal(err)
	}
	if pushed.Mode != "single" || pushed.CallerSessionID != "sessa" || pushed.CallerLabel != "Session Alpha" || pushed.Scope != scope {
		t.Fatalf("unexpected single confirm push payload: %+v", pushed)
	}
	// Invalid ttl_sec values in single mode return 400 invalid_ttl and keep the request pending (Decision 156).
	for _, badTTL := range []int{-1, 60, 1800} {
		resp := postBridgeReply(t, f, map[string]any{
			"request_id": pushed.RequestID,
			"nonce":      pushed.Nonce,
			"tab_id":     "tab-grants",
			"decision":   "approve",
			"ttl_sec":    badTTL,
		})
		bodyBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(bodyBytes), "invalid_ttl") {
			t.Fatalf("bad single ttl_sec=%d -> %d %s, want 400 invalid_ttl", badTTL, resp.StatusCode, string(bodyBytes))
		}
	}
	// Omitted ttl_sec succeeds as one-shot.
	okResp := postBridgeReply(t, f, map[string]any{
		"request_id": pushed.RequestID,
		"nonce":      pushed.Nonce,
		"tab_id":     "tab-grants",
		"decision":   "approve",
	})
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("1-shot approve status = %d, want 200", okResp.StatusCode)
	}
	if res := <-resCh; !res.Approved || res.GrantedTTLSec != 0 {
		t.Fatalf("1-shot confirm result = %+v, want approved with GrantedTTLSec=0", res)
	}
	if list := f.d.daemonBridge.grants.List(""); len(list) != 0 {
		t.Fatalf("1-shot approve must not create grants: %+v", list)
	}

	// 2. Reactive 5m approve creates grant and auto-approves matching queued request
	// for same (callerSessionID, scope) while leaving another session's request pending.
	resA1 := make(chan DaemonConfirmResult, 1)
	resA2 := make(chan DaemonConfirmResult, 1)
	resB1 := make(chan DaemonConfirmResult, 1)
	startConfirm := func(ch chan DaemonConfirmResult, sess string) {
		go func() {
			ch <- f.d.RequestDaemonConfirmation(context.Background(), DaemonConfirmRequest{
				CallerSessionID: sess,
				Tool:            "daemon.curl",
				Kind:            "curl",
				Method:          "POST",
				Path:            "/rail/memos",
				Scope:           scope,
				ScopeLabel:      "POST /rail/memos",
				Summary:         "POST /rail/memos",
			})
		}()
	}
	startConfirm(resA1, "sessa")
	evA1 := waitWSEventWithBudget(t, tab.events, DaemonConfirmRequestEvent)
	var pA1 confirmPushPayload
	_ = json.Unmarshal([]byte(evA1.data), &pA1)

	startConfirm(resA2, "sessa")
	evA2 := waitWSEventWithBudget(t, tab.events, DaemonConfirmRequestEvent)
	var pA2 confirmPushPayload
	_ = json.Unmarshal([]byte(evA2.data), &pA2)

	startConfirm(resB1, "sessb")
	evB1 := waitWSEventWithBudget(t, tab.events, DaemonConfirmRequestEvent)
	var pB1 confirmPushPayload
	_ = json.Unmarshal([]byte(evB1.data), &pB1)
	if pB1.CallerLabel != "sessb" {
		t.Fatalf("sessb caller_label = %q, want reply-id fallback sessb", pB1.CallerLabel)
	}

	// Approve pA1 with ttl_sec=300 (5m).
	resp5m := postBridgeReply(t, f, map[string]any{
		"request_id": pA1.RequestID,
		"nonce":      pA1.Nonce,
		"tab_id":     "tab-grants",
		"decision":   "approve",
		"ttl_sec":    300,
	})
	var reply5m struct {
		OK              bool     `json:"ok"`
		GrantedScopes   []string `json:"granted_scopes"`
		AutoApprovedIDs []string `json:"auto_approved_ids"`
	}
	if err := json.NewDecoder(resp5m.Body).Decode(&reply5m); err != nil {
		t.Fatal(err)
	}
	resp5m.Body.Close()
	if resp5m.StatusCode != http.StatusOK || !reply5m.OK ||
		!reflect.DeepEqual(reply5m.GrantedScopes, []string{scope}) ||
		!reflect.DeepEqual(reply5m.AutoApprovedIDs, []string{pA2.RequestID}) {
		t.Fatalf("5m reply = (%d, %+v), want granted=[%s] auto_approved=[%s]", resp5m.StatusCode, reply5m, scope, pA2.RequestID)
	}

	gotA1 := <-resA1
	gotA2 := <-resA2
	if !gotA1.Approved || gotA1.GrantedTTLSec != 300 || gotA1.ExpiresAt != t0.Add(5*time.Minute).UnixMilli() {
		t.Fatalf("pA1 result = %+v, want approved 300s", gotA1)
	}
	if !gotA2.Approved {
		t.Fatalf("queued pA2 should have auto-approved, got %+v", gotA2)
	}

	// Confirm daemon-confirm-clear arrived for pA2 and daemon-grant-state arrived for sessa.
	var sawClearA2, sawGrantState bool
	deadline := wstestutil.Deadline(t, 5*time.Second)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for !sawClearA2 || !sawGrantState {
		select {
		case e := <-tab.events:
			if e.name == DaemonConfirmClearEvent && strings.Contains(e.data, pA2.RequestID) {
				sawClearA2 = true
			}
			if e.name == DaemonGrantStateEvent && strings.Contains(e.data, scope) {
				sawGrantState = true
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for clear=%v grantState=%v", sawClearA2, sawGrantState)
		}
	}

	// sessb must still be pending! Dismiss it with a bogus ttl_sec (ignored on dismiss).
	waitBridgePendingCount(t, f.d, 1)
	dismissResp := postBridgeReply(t, f, map[string]any{
		"request_id": pB1.RequestID,
		"nonce":      pB1.Nonce,
		"tab_id":     "tab-grants",
		"decision":   "dismiss",
		"ttl_sec":    99999,
	})
	dismissResp.Body.Close()
	if dismissResp.StatusCode != http.StatusOK {
		t.Fatalf("dismiss with arbitrary ttl_sec status = %d, want 200", dismissResp.StatusCode)
	}
	if gotB1 := <-resB1; gotB1.Approved || gotB1.Reason != "dismissed" {
		t.Fatalf("sessb result = %+v, want dismissed", gotB1)
	}
	// sessa's grant must still be intact.
	if !f.d.daemonBridge.grants.Check("sessa", scope) {
		t.Fatal("dismiss on sessb must not affect sessa's grant")
	}

	// 3. Explicit deny on a scope revokes pre-existing grant for that callerSessionID
	// and ignores ttl_sec. Test via a bundle request targeting that scope (since single
	// mode would auto-approve with an active grant) OR a second single scope.
	// Using a 1-scope bundle for 15m (longer than remaining 5m, so no fast-pass) then denying it:
	denyCh := make(chan error, 1)
	go func() {
		_, err := f.d.DaemonRequestPermission(context.Background(), DaemonPermissionRequest{
			SessionID:       "sessa",
			Scopes:          []string{scope},
			DurationMinutes: 15,
			Reason:          "extend memo posts",
		})
		denyCh <- err
	}()
	evDeny := waitWSEventWithBudget(t, tab.events, DaemonConfirmRequestEvent)
	var pDeny confirmPushPayload
	_ = json.Unmarshal([]byte(evDeny.data), &pDeny)
	denyResp := postBridgeReply(t, f, map[string]any{
		"request_id": pDeny.RequestID,
		"nonce":      pDeny.Nonce,
		"tab_id":     "tab-grants",
		"decision":   "deny",
		"ttl_sec":    12345,
	})
	denyResp.Body.Close()
	if denyResp.StatusCode != http.StatusOK {
		t.Fatalf("deny status = %d, want 200", denyResp.StatusCode)
	}
	errDeny := <-denyCh
	if dce, ok := IsDaemonControlError(errDeny); !ok || dce.Code != "denied" {
		t.Fatalf("denied bundle err = %v, want denied", errDeny)
	}
	if f.d.daemonBridge.grants.Check("sessa", scope) {
		t.Fatal("explicit deny must revoke pre-existing grant on that scope")
	}
	evAfterDeny := waitWSEventWithBudget(t, tab.events, DaemonGrantStateEvent)
	if !strings.Contains(evAfterDeny.data, `"grants":[]`) {
		t.Fatalf("after deny broadcast = %s, want empty grants", evAfterDeny.data)
	}
}

func TestDaemonRequestPermissionBundleFastPassShorterAndErrors(t *testing.T) {
	f := startPageFixture(t)
	t0 := time.Date(2026, 12, 2, 14, 0, 0, 0, time.UTC)
	clk := newFakeGrantClock(t0)
	f.d.daemonBridge.grants.now = clk.Now

	// 1. Validation failures.
	valCases := []struct {
		name string
		req  DaemonPermissionRequest
		code string
	}{
		{"empty session", DaemonPermissionRequest{Scopes: []string{"daemon.ui:click_ref"}, DurationMinutes: 5, Reason: "x"}, "invalid_request"},
		{"duration 0", DaemonPermissionRequest{SessionID: "s1", Scopes: []string{"daemon.ui:click_ref"}, DurationMinutes: 0, Reason: "x"}, "invalid_request"},
		{"duration 31", DaemonPermissionRequest{SessionID: "s1", Scopes: []string{"daemon.ui:click_ref"}, DurationMinutes: 31, Reason: "x"}, "invalid_request"},
		{"whitespace reason", DaemonPermissionRequest{SessionID: "s1", Scopes: []string{"daemon.ui:click_ref"}, DurationMinutes: 5, Reason: "   "}, "invalid_request"},
		{"empty scopes", DaemonPermissionRequest{SessionID: "s1", DurationMinutes: 5, Reason: "x"}, "invalid_request"},
		{"mcp disallowed", DaemonPermissionRequest{SessionID: "s1", Scopes: []string{"mcp:config.tune"}, DurationMinutes: 5, Reason: "x", AllowMCP: false}, "invalid_request"},
		{"forbidden curl path", DaemonPermissionRequest{SessionID: "s1", Scopes: []string{"daemon.curl:POST:/api/daemon/grants/revoke"}, DurationMinutes: 5, Reason: "x"}, "forbidden_path"},
		{"no visible tab", DaemonPermissionRequest{SessionID: "s1", Scopes: []string{"daemon.ui:click_ref"}, DurationMinutes: 5, Reason: "x"}, "no_active_tab"},
	}
	for _, tc := range valCases {
		_, err := f.d.DaemonRequestPermission(context.Background(), tc.req)
		dce, ok := IsDaemonControlError(err)
		if !ok || dce.Code != tc.code {
			t.Errorf("%s: err = %v, want code %s", tc.name, err, tc.code)
		}
	}

	// Connect visible tab.
	tab := openWS(t, f.base, "/rail/events?bridge=1&tab_id=tab-bundle&display=1", f.base, true)
	waitDaemonTabsReady(t, f.d, "tab-bundle visible", func(tabs []DaemonTabInfo) bool { return len(tabs) == 1 })

	// 2. Bundle request (15m > 5m -> shorter_ttl_sec=300), deduplicates scopes, sets CompanionPause,
	// rejects invalid ttl_sec (including omitted/0), then approves with shorter preset (300s).
	type permOutcome struct {
		res DaemonPermissionResult
		err error
	}
	permCh := make(chan permOutcome, 1)
	go func() {
		res, err := f.d.DaemonRequestPermission(context.Background(), DaemonPermissionRequest{
			SessionID:       "brain1",
			Scopes:          []string{"daemon.curl:post:/rail/memos", "daemon.curl:POST:/rail/memos", "daemon.ui:click_ref", "mcp:config.tune"},
			DurationMinutes: 15,
			Reason:          "multi-step memo workflow",
			AllowMCP:        true,
			CompanionPause:  true,
		})
		permCh <- permOutcome{res, err}
	}()

	ev := waitWSEventWithBudget(t, tab.events, DaemonConfirmRequestEvent)
	var pushed confirmPushPayload
	if err := json.Unmarshal([]byte(ev.data), &pushed); err != nil {
		t.Fatal(err)
	}
	if pushed.Mode != "bundle" || pushed.Tool != "daemon.request_permission" ||
		pushed.RequestedTTLSec != 900 || pushed.ShorterTTLSec != 300 ||
		pushed.Reason != "multi-step memo workflow" || len(pushed.Scopes) != 3 {
		t.Fatalf("unexpected bundle confirm payload: %+v", pushed)
	}
	if pa := f.d.CompanionPhone().Snapshot().PendingApproval; pa == nil || pa.RequestID != pushed.RequestID {
		t.Fatalf("expected PendingApproval for companion-work bundle, got %+v", pa)
	}

	// Queue a matching single-mode click_ref while the bundle is pending.
	queuedCh := make(chan DaemonConfirmResult, 1)
	go func() {
		queuedCh <- f.d.RequestDaemonConfirmation(context.Background(), DaemonConfirmRequest{
			CallerSessionID: "brain1",
			Tool:            "daemon.ui",
			Kind:            "ui",
			Action:          "click_ref",
			Scope:           "daemon.ui:click_ref",
			ScopeLabel:      "daemon.ui · click_ref",
			Summary:         "click_ref g1-r1",
		})
	}()
	evQ := waitWSEventWithBudget(t, tab.events, DaemonConfirmRequestEvent)
	var pushedQ confirmPushPayload
	_ = json.Unmarshal([]byte(evQ.data), &pushedQ)

	// Omitted/0 ttl_sec and non-preset ttl_sec on bundle MUST fail 400 invalid_ttl and leave bundle pending (Decision 156).
	for _, badBody := range []map[string]any{
		{"request_id": pushed.RequestID, "nonce": pushed.Nonce, "tab_id": "tab-bundle", "decision": "approve"},
		{"request_id": pushed.RequestID, "nonce": pushed.Nonce, "tab_id": "tab-bundle", "decision": "approve", "ttl_sec": 0},
		{"request_id": pushed.RequestID, "nonce": pushed.Nonce, "tab_id": "tab-bundle", "decision": "approve", "ttl_sec": 600},
	} {
		resp := postBridgeReply(t, f, badBody)
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(b), "invalid_ttl") {
			t.Fatalf("invalid bundle reply %v -> %d %s, want 400 invalid_ttl", badBody, resp.StatusCode, string(b))
		}
	}

	// Approve bundle with shorter preset (300s).
	okResp := postBridgeReply(t, f, map[string]any{
		"request_id": pushed.RequestID,
		"nonce":      pushed.Nonce,
		"tab_id":     "tab-bundle",
		"decision":   "approve",
		"ttl_sec":    300,
	})
	var okBody struct {
		OK              bool     `json:"ok"`
		GrantedScopes   []string `json:"granted_scopes"`
		AutoApprovedIDs []string `json:"auto_approved_ids"`
	}
	_ = json.NewDecoder(okResp.Body).Decode(&okBody)
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK || !okBody.OK || len(okBody.GrantedScopes) != 3 || !reflect.DeepEqual(okBody.AutoApprovedIDs, []string{pushedQ.RequestID}) {
		t.Fatalf("bundle shorter approve = (%d, %+v), want 3 scopes and auto_approved=[%s]", okResp.StatusCode, okBody, pushedQ.RequestID)
	}

	out := <-permCh
	wantScopes := []string{"daemon.curl:POST:/rail/memos", "daemon.ui:click_ref", "mcp:config.tune"}
	wantExp := t0.Add(5 * time.Minute).UnixMilli()
	if out.err != nil || !out.res.Approved || out.res.FastPass || out.res.GrantedTTLSec != 300 ||
		out.res.ExpiresAt != wantExp || !reflect.DeepEqual(out.res.Scopes, wantScopes) {
		t.Fatalf("bundle result = (%+v, %v), want approved 300s exp=%d scopes=%v", out.res, out.err, wantExp, wantScopes)
	}
	if gotQ := <-queuedCh; !gotQ.Approved {
		t.Fatalf("queued click_ref did not auto-approve on bundle grant: %+v", gotQ)
	}
	if pa := f.d.CompanionPhone().Snapshot().PendingApproval; pa != nil {
		t.Fatalf("PendingApproval did not clear after bundle approve: %+v", pa)
	}

	// 3. Fast-pass when all requested scopes already have >= duration_minutes remaining (no banner, no pause).
	fpRes, err := f.d.DaemonRequestPermission(context.Background(), DaemonPermissionRequest{
		SessionID:       "brain1",
		Scopes:          []string{"daemon.ui:click_ref", "mcp:config.tune"},
		DurationMinutes: 5,
		Reason:          "already covered",
		AllowMCP:        true,
		CompanionPause:  true,
	})
	if err != nil || !fpRes.Approved || !fpRes.FastPass || fpRes.GrantedTTLSec != 0 || fpRes.ExpiresAt != wantExp {
		t.Fatalf("fast-pass = (%+v, %v), want approved fast_pass=true granted_ttl_sec=0 exp=%d", fpRes, err, wantExp)
	}
	if pa := f.d.CompanionPhone().Snapshot().PendingApproval; pa != nil {
		t.Fatalf("fast-pass must not set PendingApproval: %+v", pa)
	}

	// 4. Duration <= 5 minutes sets shorter_ttl_sec = 0; timeout returns Code="timeout" (Decision 160).
	f.d.daemonConfirmTimeout = 80 * time.Millisecond
	permShortCh := make(chan permOutcome, 1)
	go func() {
		res, err := f.d.DaemonRequestPermission(context.Background(), DaemonPermissionRequest{
			SessionID:       "brain1",
			Scopes:          []string{"daemon.ui:fill_ref"},
			DurationMinutes: 3,
			Reason:          "fill input",
			CompanionPause:  true,
		})
		permShortCh <- permOutcome{res, err}
	}()
	evShort := waitWSEventWithBudget(t, tab.events, DaemonConfirmRequestEvent)
	var pShort confirmPushPayload
	_ = json.Unmarshal([]byte(evShort.data), &pShort)
	if pShort.RequestedTTLSec != 180 || pShort.ShorterTTLSec != 0 {
		t.Fatalf("3m bundle payload = requested:%d shorter:%d, want 180/0", pShort.RequestedTTLSec, pShort.ShorterTTLSec)
	}
	outShort := <-permShortCh
	if dce, ok := IsDaemonControlError(outShort.err); !ok || dce.Code != "timeout" {
		t.Fatalf("timed-out bundle err = %v, want code=timeout", outShort.err)
	}
}

func TestDaemonGrantsHTTPEndpointsPushAndSessionRevoke(t *testing.T) {
	f := startPageFixture(t)
	t0 := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	clk := newFakeGrantClock(t0)
	f.d.daemonBridge.grants.now = clk.Now
	h := f.d.Handler()

	// 1. Security checks on GET /api/daemon/grants.
	reqNoCookie := httptest.NewRequest(http.MethodGet, DaemonGrantsPath, nil)
	reqNoCookie.Host = "127.0.0.1:12345"
	reqNoCookie.RemoteAddr = "127.0.0.1:54321"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, reqNoCookie)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("GET grants without cookie = %d, want 401", w.Code)
	}

	reqBadMethod := httptest.NewRequest(http.MethodPost, DaemonGrantsPath, nil)
	reqBadMethod.Host = "127.0.0.1:12345"
	reqBadMethod.RemoteAddr = "127.0.0.1:54321"
	addLocalhostTestCookie(t, f.d, reqBadMethod)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqBadMethod)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/daemon/grants = %d, want 405", w.Code)
	}

	// LAN viewer rejected with 404 on both GET and POST revoke.
	lanFix := startPageFixture(t, func(o *DaemonOptions) { o.LAN = true })
	lanTok, err := lanFix.d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, DaemonGrantsPath},
		{http.MethodPost, DaemonGrantsRevokePath},
	} {
		lanReq := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"all":true}`))
		lanReq.Host = "192.168.1.50:12345"
		lanReq.RemoteAddr = "192.168.1.99:54321"
		lanReq.Header.Set("Content-Type", "application/json")
		lanReq.Header.Set("Origin", "http://192.168.1.50:12345")
		lanReq.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: lanTok})
		lw := httptest.NewRecorder()
		lanFix.d.Handler().ServeHTTP(lw, lanReq)
		if lw.Code != http.StatusNotFound {
			t.Fatalf("LAN %s %s = %d, want 404", tc.method, tc.path, lw.Code)
		}
	}

	// 2. Security & validation checks on POST /api/daemon/grants/revoke.
	for name, headers := range map[string]map[string]string{
		"missing origin": {"Content-Type": "application/json"},
		"evil origin":    {"Content-Type": "application/json", "Origin": "http://evil.example"},
		"cross-site":     {"Content-Type": "application/json", "Origin": "http://127.0.0.1:12345", "Sec-Fetch-Site": "cross-site"},
	} {
		r := httptest.NewRequest(http.MethodPost, DaemonGrantsRevokePath, strings.NewReader(`{"all":true}`))
		r.Host = "127.0.0.1:12345"
		r.RemoteAddr = "127.0.0.1:54321"
		addLocalhostTestCookie(t, f.d, r)
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		rw := httptest.NewRecorder()
		h.ServeHTTP(rw, r)
		if rw.Code != http.StatusForbidden {
			t.Fatalf("revoke %s = %d, want 403", name, rw.Code)
		}
	}

	badRevoke := postGrantsRevoke(t, f, map[string]any{})
	badRevoke.Body.Close()
	if badRevoke.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty revoke body status = %d, want 400", badRevoke.StatusCode)
	}

	// Empty GET returns Cache-Control: no-store and JSON array [].
	emptyResp := getGrants(t, f, "")
	emptyRaw, _ := io.ReadAll(emptyResp.Body)
	emptyResp.Body.Close()
	if emptyResp.StatusCode != http.StatusOK || emptyResp.Header.Get("Cache-Control") != "no-store" || !strings.Contains(string(emptyRaw), `"grants":[]`) {
		t.Fatalf("empty GET grants = (%d, cc=%q, %s)", emptyResp.StatusCode, emptyResp.Header.Get("Cache-Control"), string(emptyRaw))
	}

	// 3. Seed grants for sess-a (2 grants) and sess-b (2 grants).
	f.d.daemonBridge.grants.Grant("sess-a", "Lead A", []DaemonPermissionScope{
		{Scope: "daemon.ui:click_ref", Kind: "ui", Label: "daemon.ui · click_ref"},
		{Scope: "daemon.ui:fill_ref", Kind: "ui", Label: "daemon.ui · fill_ref"},
	}, 5*time.Minute, "bundle_5m")
	f.d.daemonBridge.grants.Grant("sess-b", "Lead B", []DaemonPermissionScope{
		{Scope: "daemon.curl:POST:/rail/memos", Kind: "curl", Label: "POST /rail/memos"},
		{Scope: "daemon.ui:click_ref", Kind: "ui", Label: "daemon.ui · click_ref"},
	}, 15*time.Minute, "bundle_15m")

	// Newly registered tab via handleFrame (no ?bridge=1 query) receives initial daemon-grant-state.
	tabFrame := openWS(t, f.base, "/rail/events", f.base, true)
	if err := websocket.Message.Send(tabFrame.conn, `{"event":"tab-heartbeat","tab_id":"tab-late","visible":true,"focused":true}`); err != nil {
		t.Fatal(err)
	}
	waitDaemonTabsReady(t, f.d, "tab-late registered", func(tabs []DaemonTabInfo) bool {
		return len(tabs) == 1 && tabs[0].TabID == "tab-late"
	})
	lateInit := waitWSEventWithBudget(t, tabFrame.events, DaemonGrantStateEvent)
	if !strings.Contains(lateInit.data, "Lead A") || !strings.Contains(lateInit.data, "Lead B") {
		t.Fatalf("handleFrame initial daemon-grant-state = %s, want both sessions", lateInit.data)
	}

	// GET all vs ?session_id=sess-a.
	allResp := getGrants(t, f, "")
	var allPayload struct {
		OK     bool                  `json:"ok"`
		Grants []DaemonGrantSnapshot `json:"grants"`
	}
	_ = json.NewDecoder(allResp.Body).Decode(&allPayload)
	allResp.Body.Close()
	if !allPayload.OK || len(allPayload.Grants) != 4 {
		t.Fatalf("GET all grants = %+v, want 4", allPayload)
	}
	// Verify ordering: 15m (sess-b) before 5m (sess-a).
	if allPayload.Grants[0].CallerSessionID != "sess-b" || allPayload.Grants[2].CallerSessionID != "sess-a" {
		t.Fatalf("grants not sorted by expires_at desc: %+v", allPayload.Grants)
	}

	filtResp := getGrants(t, f, "?session_id=sess-a")
	var filtPayload struct {
		OK     bool                  `json:"ok"`
		Grants []DaemonGrantSnapshot `json:"grants"`
	}
	_ = json.NewDecoder(filtResp.Body).Decode(&filtPayload)
	filtResp.Body.Close()
	if !filtPayload.OK || len(filtPayload.Grants) != 2 {
		t.Fatalf("GET ?session_id=sess-a = %+v, want 2", filtPayload)
	}

	// 4. Revoke single grant by grant_id.
	oneID := filtPayload.Grants[0].GrantID
	revOne := postGrantsRevoke(t, f, map[string]any{"grant_id": oneID})
	var revBody struct {
		OK            bool     `json:"ok"`
		RevokedCount  int      `json:"revoked_count"`
		RevokedScopes []string `json:"revoked_scopes"`
	}
	_ = json.NewDecoder(revOne.Body).Decode(&revBody)
	revOne.Body.Close()
	if revOne.StatusCode != http.StatusOK || !revBody.OK || revBody.RevokedCount != 1 || len(revBody.RevokedScopes) != 1 {
		t.Fatalf("revoke single = (%d, %+v), want count=1", revOne.StatusCode, revBody)
	}
	_ = waitWSEventWithBudget(t, tabFrame.events, DaemonGrantStateEvent)

	// 5. RevokeDaemonGrantsForSession revokes remaining sess-a grant only and broadcasts.
	if n := f.d.RevokeDaemonGrantsForSession("sess-a"); n != 1 {
		t.Fatalf("RevokeDaemonGrantsForSession(sess-a) = %d, want 1", n)
	}
	evSess := waitWSEventWithBudget(t, tabFrame.events, DaemonGrantStateEvent)
	if strings.Contains(evSess.data, "sess-a") || !strings.Contains(evSess.data, "sess-b") {
		t.Fatalf("after sess-a revoke event = %s, want only sess-b", evSess.data)
	}

	// 6. Revoke by {all: true, caller_session_id: "sess-b"} then verify empty.
	// Re-add sess-a first so we verify caller_session_id scoping leaves sess-a intact.
	f.d.daemonBridge.grants.Grant("sess-a", "Lead A", []DaemonPermissionScope{
		{Scope: "daemon.ui:click_ref", Kind: "ui", Label: "daemon.ui · click_ref"},
	}, 5*time.Minute, "reactive_5m")
	revSessB := postGrantsRevoke(t, f, map[string]any{"all": true, "caller_session_id": "sess-b"})
	revBody = struct {
		OK            bool     `json:"ok"`
		RevokedCount  int      `json:"revoked_count"`
		RevokedScopes []string `json:"revoked_scopes"`
	}{}
	_ = json.NewDecoder(revSessB.Body).Decode(&revBody)
	revSessB.Body.Close()
	if revSessB.StatusCode != http.StatusOK || revBody.RevokedCount != 2 {
		t.Fatalf("revoke sess-b = (%d, %+v), want count=2", revSessB.StatusCode, revBody)
	}
	evOnlyA := waitWSEventWithBudget(t, tabFrame.events, DaemonGrantStateEvent)
	if !strings.Contains(evOnlyA.data, "sess-a") || strings.Contains(evOnlyA.data, "sess-b") {
		t.Fatalf("after sess-b revoke event = %s, want only sess-a", evOnlyA.data)
	}

	// 7. Revoke all across every session.
	revAll := postGrantsRevoke(t, f, map[string]any{"all": true})
	revBody = struct {
		OK            bool     `json:"ok"`
		RevokedCount  int      `json:"revoked_count"`
		RevokedScopes []string `json:"revoked_scopes"`
	}{}
	_ = json.NewDecoder(revAll.Body).Decode(&revBody)
	revAll.Body.Close()
	if revAll.StatusCode != http.StatusOK || revBody.RevokedCount != 1 {
		t.Fatalf("revoke all = (%d, %+v), want count=1", revAll.StatusCode, revBody)
	}
	evEmpty := waitWSEventWithBudget(t, tabFrame.events, DaemonGrantStateEvent)
	if !strings.Contains(evEmpty.data, `"grants":[]`) {
		t.Fatalf("after revoke all event = %s, want empty grants", evEmpty.data)
	}
}

func TestDaemonGrantsCurlAndUIEndToEnd(t *testing.T) {
	f := startPageFixture(t)
	t0 := time.Date(2026, 12, 2, 16, 0, 0, 0, time.UTC)
	clk := newFakeGrantClock(t0)
	f.d.daemonBridge.grants.now = clk.Now

	tab := openWS(t, f.base, "/rail/events?bridge=1&tab_id=tab-e2e&display=1", f.base, true)
	waitDaemonTabsReady(t, f.d, "tab-e2e visible", func(tabs []DaemonTabInfo) bool { return len(tabs) == 1 })

	// 1. DaemonCurl POST /nudge with SessionID -> reactive 5m approval -> second POST /nudge auto-approves without banner.
	bodyBytes, _ := json.Marshal(NudgeBody{ReplyID: "livesession", Project: f.project})
	type curlRes struct {
		resp DaemonCurlResponse
		err  error
	}
	resCh := make(chan curlRes, 1)
	go func() {
		r, e := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{
			SessionID: "leadcurl",
			Method:    "POST",
			Path:      "/nudge",
			Headers:   map[string]string{"Content-Type": "application/json"},
			Body:      string(bodyBytes),
		})
		resCh <- curlRes{r, e}
	}()
	ev := waitWSEventWithBudget(t, tab.events, DaemonConfirmRequestEvent)
	var pushed confirmPushPayload
	if err := json.Unmarshal([]byte(ev.data), &pushed); err != nil {
		t.Fatal(err)
	}
	if pushed.CallerSessionID != "leadcurl" || pushed.Kind != "curl" || pushed.Scope != "daemon.curl:POST:/nudge" || pushed.ScopeLabel != "POST /nudge" {
		t.Fatalf("DaemonCurl confirm payload = %+v, want caller/kind/scope/label", pushed)
	}
	resp := postBridgeReply(t, f, map[string]any{
		"request_id": pushed.RequestID,
		"nonce":      pushed.Nonce,
		"tab_id":     "tab-e2e",
		"decision":   "approve",
		"ttl_sec":    300,
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("DaemonCurl 5m reply status = %d, want 200", resp.StatusCode)
	}
	if got := <-resCh; got.err != nil {
		t.Fatalf("first DaemonCurl failed: %v", got.err)
	}
	_ = waitWSEventWithBudget(t, tab.events, DaemonGrantStateEvent)

	// Second DaemonCurl for same session succeeds immediately without confirmation.
	secondResp, err := f.d.DaemonCurl(context.Background(), DaemonCurlRequest{
		SessionID: "leadcurl",
		Method:    "POST",
		Path:      "/nudge",
		Headers:   map[string]string{"Content-Type": "application/json"},
		Body:      string(bodyBytes),
	})
	if err != nil || (secondResp.Status != http.StatusNoContent && secondResp.Status != http.StatusOK) {
		t.Fatalf("auto-approved DaemonCurl = (%+v, %v), want 200/204", secondResp, err)
	}

	// 2. DaemonUI click_ref with SessionID -> populates ui scope and honors active grant.
	f.d.daemonBridge.mu.Lock()
	s := f.d.daemonBridge.tabs["tab-e2e"]
	s.nextSnapGen = 1
	s.snapshot = &daemonSnapshotState{
		generation: 1,
		navVersion: s.navVersion,
		route:      "/",
		refs: map[string]daemonRefInfo{
			"g1-r1": {Ref: "g1-r1", Scope: "shell", Role: "button", Tag: "button", Label: "Send"},
		},
	}
	f.d.daemonBridge.mu.Unlock()

	f.d.daemonBridge.grants.Grant("leadui", "Lead UI", []DaemonPermissionScope{
		{Scope: "daemon.ui:click_ref", Kind: "ui", Label: "daemon.ui · click_ref"},
	}, 5*time.Minute, "bundle_5m")

	type uiRes struct {
		resp DaemonUIResponse
		err  error
	}
	uiCh := make(chan uiRes, 1)
	go func() {
		r, e := f.d.DaemonUI(context.Background(), DaemonUIRequest{
			SessionID:  "leadui",
			TabID:      "tab-e2e",
			Action:     "click_ref",
			Ref:        "g1-r1",
			Generation: 1,
		})
		uiCh <- uiRes{r, e}
	}()

	// Should skip daemon-confirm-request and go straight to daemon-bridge-request (ui.click_ref).
	bridgeEv := waitWSEventWithBudget(t, tab.events, DaemonBridgeRequestEvent)
	var brReq struct {
		RequestID string `json:"request_id"`
		Nonce     string `json:"nonce"`
		Op        string `json:"op"`
	}
	if err := json.Unmarshal([]byte(bridgeEv.data), &brReq); err != nil {
		t.Fatal(err)
	}
	if brReq.Op != "ui.click_ref" {
		t.Fatalf("expected ui.click_ref bridge op, got %+v", brReq)
	}
	brResp := postBridgeReply(t, f, map[string]any{
		"request_id": brReq.RequestID,
		"nonce":      brReq.Nonce,
		"tab_id":     "tab-e2e",
		"payload":    map[string]any{"ok": true},
	})
	brResp.Body.Close()
	if gotUI := <-uiCh; gotUI.err != nil || !gotUI.resp.OK {
		t.Fatalf("auto-approved click_ref = (%+v, %v), want ok", gotUI.resp, gotUI.err)
	}
}

func TestDaemonRevokeSessionCancelsPendingConfirmation(t *testing.T) {
	f := startPageFixture(t)
	tab := openWS(t, f.base, "/rail/events?bridge=1&tab_id=tab-revpend&display=1", f.base, true)
	waitDaemonTabsReady(t, f.d, "tab-revpend visible", func(tabs []DaemonTabInfo) bool { return len(tabs) == 1 })

	resCh := make(chan DaemonConfirmResult, 1)
	go func() {
		resCh <- f.d.RequestDaemonConfirmation(context.Background(), DaemonConfirmRequest{
			TabID:           "tab-revpend",
			CallerSessionID: "dead-sess",
			Tool:            "daemon.ui",
			Kind:            "ui",
			Action:          "click_ref",
			Scope:           "daemon.ui:click_ref",
			ScopeLabel:      "daemon.ui · click_ref",
			Summary:         "click button",
		})
	}()

	ev := waitWSEventWithBudget(t, tab.events, DaemonConfirmRequestEvent)
	var pushed struct {
		RequestID string `json:"request_id"`
		Nonce     string `json:"nonce"`
	}
	if err := json.Unmarshal([]byte(ev.data), &pushed); err != nil {
		t.Fatal(err)
	}

	// Revoking the session cancels its pending confirmation immediately.
	f.d.RevokeDaemonGrantsForSession("dead-sess")

	clearEv := waitWSEventWithBudget(t, tab.events, DaemonConfirmClearEvent)
	if !strings.Contains(clearEv.data, pushed.RequestID) {
		t.Fatalf("clear event = %s, want request_id %s", clearEv.data, pushed.RequestID)
	}
	if res := <-resCh; res.Approved || res.Reason != "dismissed" {
		t.Fatalf("cancelled confirm result = %+v, want dismissed", res)
	}

	// A late approve with ttl_sec=900 must get 409 Conflict and mint zero grants.
	lateResp := postBridgeReply(t, f, map[string]any{
		"request_id": pushed.RequestID,
		"nonce":      pushed.Nonce,
		"tab_id":     "tab-revpend",
		"decision":   "approve",
		"ttl_sec":    900,
	})
	lateResp.Body.Close()
	if lateResp.StatusCode != http.StatusConflict {
		t.Fatalf("late approve status = %d, want 409", lateResp.StatusCode)
	}
	if got := f.d.daemonBridge.grants.List("dead-sess"); len(got) != 0 {
		t.Fatalf("late approve minted %d grants for revoked session, want 0", len(got))
	}
}
