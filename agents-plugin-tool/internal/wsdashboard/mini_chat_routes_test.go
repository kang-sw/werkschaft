package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const miniLeadA = "minileadowner01"
const miniLeadB = "minileadowner02"
const miniA = "miniprivate0001"
const miniB = "miniprivate0002"

type miniRouteManager struct {
	mu       sync.Mutex
	states   map[string]MiniChatState
	creates  map[string]int
	closeErr error
}

func newMiniRouteManager() *miniRouteManager {
	return &miniRouteManager{states: map[string]MiniChatState{}, creates: map[string]int{}}
}
func (m *miniRouteManager) AvailableHarnesses() []string { return []string{"claude", "codex"} }
func (m *miniRouteManager) State(_ context.Context, id string) (MiniChatState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.states[id]
	st.LeadReplyID = id
	st.AvailableHarnesses = m.AvailableHarnesses()
	if st.Resolved.Harness == "" {
		st.Resolved = MiniChatSelection{Harness: "claude", Model: "small"}
	}
	return st, nil
}
func (m *miniRouteManager) Ensure(ctx context.Context, id string) (MiniChatState, error) {
	m.mu.Lock()
	st := m.states[id]
	if st.MiniReplyID == "" {
		st.MiniReplyID = miniA
		if id == miniLeadB {
			st.MiniReplyID = miniB
		}
		m.creates[id]++
	}
	st.Active = true
	m.states[id] = st
	m.mu.Unlock()
	return m.State(ctx, id)
}
func (m *miniRouteManager) Send(ctx context.Context, id, prompt string) (MiniChatState, error) {
	if _, err := m.Ensure(ctx, id); err != nil {
		return MiniChatState{}, err
	}
	m.mu.Lock()
	st := m.states[id]
	st.Running = true
	m.states[id] = st
	m.mu.Unlock()
	return m.State(ctx, id)
}
func (m *miniRouteManager) Stop(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.states[id]
	st.Running = false
	m.states[id] = st
	return nil
}
func (m *miniRouteManager) SetHarness(ctx context.Context, id, h, p, model, e string) (MiniChatState, error) {
	if h == "missing" {
		return MiniChatState{}, &MiniChatUnavailable{Code: "mini_harness_unavailable", Harness: h, Message: "install harness"}
	}
	m.mu.Lock()
	st := m.states[id]
	st.Explicit = MiniChatSelection{h, p, model, e}
	st.Resolved = st.Explicit
	m.states[id] = st
	m.mu.Unlock()
	return m.State(ctx, id)
}
func (m *miniRouteManager) CloseForLead(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closeErr != nil {
		return m.closeErr
	}
	delete(m.states, id)
	return nil
}
func (m *miniRouteManager) IsMiniSession(id string) bool { return id == miniA || id == miniB }
func (m *miniRouteManager) MiniOwnerOf(id string) (string, bool) {
	if id == miniA {
		return miniLeadA, true
	}
	if id == miniB {
		return miniLeadB, true
	}
	return "", false
}
func (m *miniRouteManager) VerifyMiniOwnership(owner, id string) error {
	actual, ok := m.MiniOwnerOf(id)
	if !ok || actual != owner {
		return errors.New("ownership mismatch")
	}
	return nil
}

func miniRouteFixture(t *testing.T) (*Daemon, *miniRouteManager) {
	t.Helper()
	dir := t.TempDir()
	records := map[string]AgentRecordSnapshot{}
	for _, id := range []string{miniLeadA, miniLeadB, miniA, miniB, "miniworker0001"} {
		rec := AgentRecordSnapshot{ReplyID: id, Root: dir, Lead: true, Backend: "claude"}
		if id == miniA || id == miniB {
			rec.CompanionRole = miniAssistantRole
		}
		if id == "miniworker0001" {
			rec.Lead = false
			rec.Parent = &AgentRecordParent{ReplyID: miniLeadA}
		}
		records[id] = rec
		// Deliberately leave minis listed: the trusted role must still hide them.
		writeTestReg(t, dir, Registration{ReplyID: id, Project: dir, Hosted: true, Harness: "claude", RegisteredAt: time.Now().UTC().Format(time.RFC3339)})
	}
	host := &fakeConvAgentHost{records: records}
	mini := newMiniRouteManager()
	d, err := StartDaemon(DaemonOptions{
		Dir: dir, Home: t.TempDir(), Port: 0, Version: "test", Sessions: fakeConvSessionSource{}, Agents: host,
		OnAgentsReady: func(d *Daemon) { d.SetMiniAssistant(mini, nil) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	wstestutil.WaitSignal(t, "mini fixture initial refresh", d.InitialRefreshDone())
	for _, id := range []string{miniLeadA, miniLeadB, miniA, miniB} {
		if err := wslive.AppendRing(wslive.RingDir(SessionDir(dir, id)), []wslive.RingEntry{{Kind: "user", Text: "needle " + id}}); err != nil {
			t.Fatal(err)
		}
		if err := d.ensureConvSessionIndexed(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	d.FlushConvIndexDeltas()
	return d, mini
}
func miniRequest(t *testing.T, d *Daemon, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := authRequest(method, path, body)
	r.AddCookie(authCookie(t, d))
	if method == http.MethodPost {
		r.Header.Set("Origin", "http://"+r.Host)
	}
	out := httptest.NewRecorder()
	d.Handler().ServeHTTP(out, r)
	return out
}
func miniStateResponse(t *testing.T, r *httptest.ResponseRecorder) MiniChatState {
	t.Helper()
	if r.Code != 200 {
		t.Fatalf("status %d: %s", r.Code, r.Body.String())
	}
	var st MiniChatState
	if err := json.Unmarshal(r.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestMiniChatRoutesIsolationConcurrentEnsureAndControls(t *testing.T) {
	d, m := miniRouteFixture(t)
	base := "/s/" + miniLeadA + "/mini-chat"
	st := miniStateResponse(t, miniRequest(t, d, "GET", base, ""))
	if st.MiniReplyID != "" || m.creates[miniLeadA] != 0 {
		t.Fatalf("State created mini: %+v", st)
	}
	if r := miniRequest(t, d, "GET", base+"/history", ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"messages":[]`) {
		t.Fatalf("empty history %d %s", r.Code, r.Body.String())
	}
	var wg sync.WaitGroup
	results := make(chan *httptest.ResponseRecorder, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- miniRequest(t, d, "POST", base+"/ensure", "") }()
	}
	wg.Wait()
	close(results)
	for r := range results {
		st = miniStateResponse(t, r)
		if st.MiniReplyID != miniA || st.IframeURL != "/s/"+miniA+"?frame=1&compact=1&hide_composer=1" {
			t.Fatalf("ensure %+v", st)
		}
	}
	if m.creates[miniLeadA] != 1 {
		t.Fatalf("created %d minis", m.creates[miniLeadA])
	}
	other := miniStateResponse(t, miniRequest(t, d, "POST", "/s/"+miniLeadB+"/mini-chat/ensure", ""))
	if other.MiniReplyID == st.MiniReplyID {
		t.Fatal("lead histories mixed")
	}
	st = miniStateResponse(t, miniRequest(t, d, "POST", base+"/harness", `{"harness":"codex","model":"codex-small","effort":"low"}`))
	if st.Explicit.Harness != "codex" || st.MiniReplyID != miniA {
		t.Fatalf("switch %+v", st)
	}
	bad := miniRequest(t, d, "POST", base+"/harness", `{"harness":"missing"}`)
	if bad.Code != 503 || !strings.Contains(bad.Body.String(), "mini_harness_unavailable") {
		t.Fatalf("unavailable %d %s", bad.Code, bad.Body.String())
	}
	st = miniStateResponse(t, miniRequest(t, d, "GET", base, ""))
	if st.Explicit.Harness != "codex" {
		t.Fatal("failed switch clobbered selection")
	}
	st = miniStateResponse(t, miniRequest(t, d, "POST", base+"/send", `{"prompt":"lookup"}`))
	if !st.Running {
		t.Fatal("send not running")
	}
	st = miniStateResponse(t, miniRequest(t, d, "POST", base+"/stop", ""))
	if st.Running {
		t.Fatal("stop did not cancel")
	}
	for owner, want := range map[string]string{miniLeadA: miniA, miniLeadB: miniB} {
		r := miniRequest(t, d, "GET", "/s/"+owner+"/mini-chat/history", "")
		if r.Code != 200 || !strings.Contains(r.Body.String(), "needle "+want) {
			t.Fatalf("owner history %s %d %s", owner, r.Code, r.Body.String())
		}
		foreign := miniA
		if want == miniA {
			foreign = miniB
		}
		if strings.Contains(r.Body.String(), "needle "+foreign) {
			t.Fatal("foreign history leaked")
		}
	}
}

func TestMiniChatPrivacyUniversalAcrossReadersListingsAndSearch(t *testing.T) {
	d, m := miniRouteFixture(t)
	ctx := context.Background()
	// Metadata alone must protect minis, including when the manager is absent.
	for _, manager := range []MiniAssistant{m, nil} {
		probe := &Daemon{index: d.index, agents: d.agents, convIdx: d.convIdx, mini: manager}
		for _, id := range []string{miniA, miniB} {
			if _, err := probe.ConvHistory(ctx, ConvHistoryRequest{SessionID: id}); err == nil {
				t.Fatal("history leaked mini")
			}
			if _, err := probe.ConvHistory(ctx, ConvHistoryRequest{SessionID: id, AllowMiniOwner: miniLeadB}); id == miniA && err == nil {
				t.Fatal("foreign owner read")
			}
			if _, err := probe.ConvRead(ctx, ConvReadRequest{SessionID: id, EntryID: "0"}); err == nil {
				t.Fatal("read leaked mini")
			}
			if _, err := probe.ConvPeekTarget(ctx, id); err == nil {
				t.Fatal("peek leaked mini")
			}
			if _, err := probe.ConvBoard(ctx, ConvBoardRequest{SessionID: id}); err == nil {
				t.Fatal("board leaked mini")
			}
			if _, err := probe.ConvRevealSession(ctx, ConvRevealRequest{SessionID: id}); err == nil {
				t.Fatal("reveal leaked mini")
			}
			if probe.PublishConvReveal(ConvReveal{ReplyID: id}) {
				t.Fatal("reveal broadcast leaked mini")
			}
			for _, companion := range []bool{false, true} {
				res, err := probe.ConvSearch(ctx, ConvSearchRequest{Query: "needle", SessionID: id, CallerCompanion: companion})
				if err != nil || len(res.Hits) != 0 {
					t.Fatalf("direct search leaked %+v %v", res, err)
				}
			}
		}
	}
	res, err := d.ConvSessions(ctx, ConvSessionsRequest{Workspace: "all", IncludeChildren: true})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(res)
	if strings.Contains(string(data), miniA) || strings.Contains(string(data), miniB) {
		t.Fatalf("sessions leaked %s", data)
	}
	for _, view := range []any{d.pages().indexView(), d.railBaseView(d.pages())} {
		data, _ := json.Marshal(view)
		if strings.Contains(string(data), miniA) || strings.Contains(string(data), miniB) {
			t.Fatal("rail/index leaked mini")
		}
	}
	for _, path := range []string{"/api/conv/search?q=needle", "/api/conv/search?q=needle&session=" + miniA} {
		r := miniRequest(t, d, "GET", path, "")
		if r.Code != 200 || strings.Contains(r.Body.String(), miniA) || strings.Contains(r.Body.String(), miniB) {
			t.Fatalf("HTTP search leaked %d %s", r.Code, r.Body.String())
		}
	}
	all, err := d.ConvSearch(ctx, ConvSearchRequest{Query: "needle", Workspace: "all"})
	if err != nil || len(all.Hits) != 2 {
		t.Fatalf("ordinary search changed %+v %v", all, err)
	}
	// Empty-query fast path works without an index or disk.
	empty := httptest.NewRecorder()
	(&Daemon{}).handleConvSearchHTTP(empty, authRequest("GET", "/api/conv/search?q=", ""))
	if empty.Code != 200 || !strings.Contains(empty.Body.String(), `"hits":[]`) {
		t.Fatalf("empty search %s", empty.Body.String())
	}
}

func TestMiniChatRoutesAuthorizationDigestAndUnavailable(t *testing.T) {
	d, m := miniRouteFixture(t)
	base := "/s/" + miniLeadA + "/mini-chat"
	for _, op := range []string{"ensure", "send", "stop", "reset", "harness", "digest"} {
		r := authRequest("POST", base+"/"+op, `{}`)
		r.AddCookie(authCookie(t, d))
		r.Header.Set("Origin", "https://attacker.example")
		out := authServe(d, r)
		if out.Code != 403 {
			t.Fatalf("CSRF %s: %d", op, out.Code)
		}
	}
	for _, owner := range []string{miniA, "miniworker0001", "unknownowner01"} {
		for _, op := range []string{"", "/history", "/ensure", "/send", "/stop", "/reset", "/harness", "/digest"} {
			method := "POST"
			if op == "" || op == "/history" {
				method = "GET"
			}
			out := miniRequest(t, d, method, "/s/"+owner+"/mini-chat"+op, `{}`)
			if out.Code != 403 && out.Code != 404 {
				t.Fatalf("invalid owner %s%s: %d %s", owner, op, out.Code, out.Body.String())
			}
		}
	}
	for _, body := range []string{`{"prompt":""}`, `{"prompt":"lookup","owner":"other"}`} {
		if r := miniRequest(t, d, "POST", base+"/send", body); r.Code != 400 {
			t.Fatal("invalid prompt/forged owner accepted")
		}
	}
	var delivered []string
	d.miniDigest = func(_ context.Context, to, body string) (string, error) {
		delivered = append(delivered, to+":"+body)
		return "sent-time", nil
	}
	r := miniRequest(t, d, "POST", base+"/digest", `{"content":"digest"}`)
	if r.Code != 200 || !strings.Contains(r.Body.String(), `"to":"id:`+miniLeadA+`"`) || len(delivered) != 1 || delivered[0] != miniLeadA+":digest" {
		t.Fatalf("digest %d %s %v", r.Code, r.Body.String(), delivered)
	}
	r = miniRequest(t, d, "POST", base+"/digest", `{"content":"digest","to":"id:other"}`)
	if r.Code != 400 || len(delivered) != 1 {
		t.Fatal("forged digest target delivered")
	}
	d.miniDigest = func(context.Context, string, string) (string, error) { return "", errors.New("queue failed") }
	r = miniRequest(t, d, "POST", base+"/digest", `{"content":"digest"}`)
	if r.Code != 502 || strings.Contains(r.Body.String(), `"ok":true`) {
		t.Fatal("failed delivery faked success")
	}
	m.closeErr = errors.New("holder still alive")
	if d.closeMiniBeforePrune(miniLeadA) {
		t.Fatal("pruned owner despite failed mini close")
	}
	m.closeErr = nil
	if !d.closeMiniBeforePrune(miniLeadA) {
		t.Fatal("mini close did not recover")
	}
	unavailable := &Daemon{}
	for _, op := range []string{"", "/history", "/ensure", "/send", "/stop", "/reset", "/harness", "/digest"} {
		method := "POST"
		if op == "" || op == "/history" {
			method = "GET"
		}
		out := httptest.NewRecorder()
		r := authRequest(method, base+op, `{}`)
		if method == "POST" {
			r.Header.Set("Origin", "http://"+r.Host)
		}
		unavailable.handleMiniChat(out, r, miniLeadA, op)
		if out.Code != 503 || !strings.Contains(out.Body.String(), "mini_unavailable") {
			t.Fatalf("nil mini %s %d %s", op, out.Code, out.Body.String())
		}
	}
}

func TestMiniColdSnapshotPrivacyWithoutHostedRunner(t *testing.T) {
	d, _ := miniRouteFixture(t)
	probe := &Daemon{index: d.index, convIdx: d.convIdx,
		convBackfillInFlight: map[string]struct{}{}, convNonHostedReconciled: map[string]bool{}}
	// Join probe work before the fixture closes the shared indexes.
	t.Cleanup(func() {
		probe.convBackfillMu.Lock()
		probe.convBackfillClosed = true
		probe.convBackfillMu.Unlock()
		probe.convBackfillWG.Wait()
	})
	probe.seedMiniPrivacy(&wsmeta.Snapshot{
		MiniAssistants: map[string]wsmeta.MiniAssistantRecord{miniLeadA: {LeadReplyID: miniLeadA, MiniReplyID: miniA}},
		Records:        map[string]wsmeta.AgentRecord{miniB: {JSON: json.RawMessage(`{"companion_role":"mini-assistant","closed_at":"2026-12-01T00:00:00Z"}`)}},
	})
	for _, id := range []string{miniA, miniB} {
		if !probe.isMiniSession(id) {
			t.Fatal("cold mini lost privacy")
		}
		if _, err := probe.ConvHistory(context.Background(), ConvHistoryRequest{SessionID: id}); err == nil {
			t.Fatal("cold mini history leaked")
		}
		if _, err := probe.ConvRead(context.Background(), ConvReadRequest{SessionID: id, EntryID: "0"}); err == nil {
			t.Fatal("cold mini read leaked")
		}
		found, err := probe.ConvSearch(context.Background(), ConvSearchRequest{SessionID: id, Query: "needle"})
		if err != nil || len(found.Hits) != 0 {
			t.Fatalf("cold mini search leaked %+v %v", found, err)
		}
	}
	sessions, err := probe.ConvSessions(context.Background(), ConvSessionsRequest{Workspace: "all", IncludeChildren: true})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(sessions)
	if strings.Contains(string(data), miniA) || strings.Contains(string(data), miniB) {
		t.Fatal("cold mini listing leaked")
	}
	for _, row := range d.CompanionLiveSnapshot().Roster {
		if row.ReplyID == miniA || row.ReplyID == miniB {
			t.Fatal("companion roster leaked mini")
		}
	}
}
