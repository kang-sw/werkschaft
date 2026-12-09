package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// This fixture uses the command's actual startup adapter and canonical catalog,
// with in-process durable backends so no installed harness is required.
func startMiniWiringFixture(t *testing.T, dir string) (*wsdashboard.Daemon, *wsagent.Runner, *miniChatWiring) {
	t.Helper()
	return startMiniWiringFixtureWithOptions(t, dir, nil)
}

func startMiniWiringFixtureWithOptions(t *testing.T, dir string, configure func(*wsagent.Runner, *miniChatWiring)) (*wsdashboard.Daemon, *wsagent.Runner, *miniChatWiring) {
	t.Helper()
	keys := mcp.NewAgentKeyStore()
	regs := wsagent.BuiltinBackendRegistrations()
	for name, reg := range regs {
		reg.Backend = wsagent.WrapDurableBackend(&companionTestBackend{handler: func(p *companionTestProc, _ string) { p.emitTurn("private wiring answer", "") }})
		reg.ProcessKind = wsagent.ProcessDurable
		regs[name] = reg
	}
	runner := wsagent.NewRunner(wsagent.Options{Dir: dir, Keys: keys, LeadKeys: keys, Backends: regs, Log: io.Discard,
		WSMCP: func(string) (wsagent.MCPCommand, error) {
			return wsagent.MCPCommand{Command: "/unused/ws-mcp", Env: map[string]string{}}, nil
		},
	})
	wiring := &miniChatWiring{runner: runner, host: &proxyHost{}, log: io.Discard}
	if configure != nil {
		configure(runner, wiring)
	}
	daemon, err := wsdashboard.StartDaemon(wsdashboard.DaemonOptions{
		Dir: dir, Port: 0, Log: io.Discard, Agents: runner,
		OnMetaReady: wiring.bind, OnAgentsReady: wiring.start, BeforeUnlock: wiring.close,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(daemon.Close)
	if wiring.catalogServer == nil {
		t.Fatal("catalog server not owned")
	}
	return daemon, runner, wiring
}

func miniWiringHTTP(t *testing.T, d *wsdashboard.Daemon, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	auth := httptest.NewRequest("POST", "http://localhost/auth/cookie", nil)
	auth.RemoteAddr = "127.0.0.1:12345"
	auth.Header.Set("Authorization", "Bearer "+d.Endpoint().Token)
	cookieResponse := httptest.NewRecorder()
	d.Handler().ServeHTTP(cookieResponse, auth)
	var cookie struct {
		Name  string
		Value string
	}
	if cookieResponse.Code != 200 {
		t.Fatalf("auth %d %s", cookieResponse.Code, cookieResponse.Body.String())
	}
	if err := json.Unmarshal(cookieResponse.Body.Bytes(), &cookie); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Origin", "http://localhost")
	rec := httptest.NewRecorder()
	d.Handler().ServeHTTP(rec, req)
	return rec
}

func TestMiniDaemonWiringReopenAndOwnerTeardown(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	for _, h := range []string{"claude", "codex"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(wsconfig.Options{}, "small", h, h+"-small", h, "low"); err != nil {
			t.Fatal(err)
		}
	}
	dir, root := t.TempDir(), t.TempDir()
	d, runner, wiring := startMiniWiringFixture(t, dir)
	lead, err := runner.CreateLead("claude", root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	base := "/s/" + lead.ID + "/mini-chat"
	var first wsdashboard.MiniChatState
	res := miniWiringHTTP(t, d, "POST", base+"/harness", `{"harness":"codex"}`)
	if res.Code != 200 {
		t.Fatalf("harness %d %s", res.Code, res.Body.String())
	}
	res = miniWiringHTTP(t, d, "POST", base+"/ensure", "")
	if res.Code != 200 {
		t.Fatalf("ensure %d %s", res.Code, res.Body.String())
	}
	if err := json.Unmarshal(res.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if first.MiniReplyID == "" || first.Resolved.Harness != "codex" || first.Resolved.Model != "codex-small" {
		t.Fatalf("first %+v", first)
	}
	if owner, ok := wiring.host.mini.MiniOwnerOf(first.MiniReplyID); !ok || owner != lead.ID {
		t.Fatal("trusted MCP lookup was not bound")
	}
	if _, err := d.ConvHistory(context.Background(), wsdashboard.ConvHistoryRequest{SessionID: first.MiniReplyID}); err == nil {
		t.Fatal("ordinary conv read admitted private mini")
	}
	res = miniWiringHTTP(t, d, "POST", base+"/send", `{"prompt":"restart-private"}`)
	if res.Code != 200 {
		t.Fatalf("send %d %s", res.Code, res.Body.String())
	}
	turn, err := runner.Wait(context.Background(), first.MiniReplyID, 10*time.Second)
	if err != nil || turn.Status != wsagent.TurnDone {
		t.Fatalf("mini turn %+v %v", turn, err)
	}
	res = miniWiringHTTP(t, d, "GET", base+"/history", "")
	if res.Code != 200 || !strings.Contains(res.Body.String(), "private wiring answer") {
		t.Fatalf("history %d %s", res.Code, res.Body.String())
	}
	d.Close()
	d, runner, wiring = startMiniWiringFixture(t, dir)
	res = miniWiringHTTP(t, d, "GET", base, "")
	if res.Code != 200 {
		t.Fatalf("reopen %d %s", res.Code, res.Body.String())
	}
	var reopened wsdashboard.MiniChatState
	if err := json.Unmarshal(res.Body.Bytes(), &reopened); err != nil {
		t.Fatal(err)
	}
	if reopened.MiniReplyID != first.MiniReplyID || reopened.Explicit.Harness != "codex" || reopened.Resolved.Model != "codex-small" {
		t.Fatalf("reopen %+v", reopened)
	}
	res = miniWiringHTTP(t, d, "GET", base+"/history", "")
	if res.Code != 200 || !strings.Contains(res.Body.String(), "private wiring answer") || !strings.Contains(res.Body.String(), "restart-private") {
		t.Fatalf("reopened history %d %s", res.Code, res.Body.String())
	}
	if wiring.host.live.Load() != d {
		t.Fatal("proxy host not bound before serving")
	}
	if _, err := runner.CloseConversation(lead.ID); err != nil {
		t.Fatal(err)
	}
	rec, ok := runner.AgentRecord(first.MiniReplyID)
	if !ok || rec.ClosedAt == "" || !wiring.adapter.IsMiniSession(first.MiniReplyID) {
		t.Fatalf("mini not closed privately: %+v", rec)
	}
}

type observedLeadCatalogReader struct {
	inner       miniLeadCatalogReader
	allCalls    atomic.Int64
	mu          sync.Mutex
	inspectedID []string
}

func (o *observedLeadCatalogReader) OpenTopLevelLeads() []wsagent.OpenLeadCatalogTarget {
	o.allCalls.Add(1)
	return o.inner.OpenTopLevelLeads()
}

func (o *observedLeadCatalogReader) OpenTopLevelLead(id string) (wsagent.OpenLeadCatalogTarget, bool) {
	o.mu.Lock()
	o.inspectedID = append(o.inspectedID, id)
	o.mu.Unlock()
	return o.inner.OpenTopLevelLead(id)
}

func (o *observedLeadCatalogReader) inspectedIDs() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.inspectedID)
}

type stubLeadCatalogReader struct {
	mu      sync.Mutex
	open    []wsagent.OpenLeadCatalogTarget
	byID    map[string]wsagent.OpenLeadCatalogTarget
	allHits int
	idHits  map[string]int
}

func (s *stubLeadCatalogReader) OpenTopLevelLeads() []wsagent.OpenLeadCatalogTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.allHits++
	return append([]wsagent.OpenLeadCatalogTarget(nil), s.open...)
}

func (s *stubLeadCatalogReader) OpenTopLevelLead(id string) (wsagent.OpenLeadCatalogTarget, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idHits == nil {
		s.idHits = map[string]int{}
	}
	s.idHits[id]++
	t, ok := s.byID[id]
	return t, ok
}

func seedMiniTestClosedAgents(t *testing.T, dir, root string, total int) {
	t.Helper()
	store, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Commit(context.Background(), wsmeta.CommitOptions{}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	for i := range total {
		id := fmt.Sprintf("closedagent%04d", i)
		rec := wsagent.Record{
			SchemaVersion: 1,
			ReplyID:       id,
			Profile:       "claude",
			Backend:       wsagent.BackendClaude,
			Root:          root,
			WSKey:         "ws-" + id,
			CreatedAt:     "2026-12-01T00:00:00Z",
			ClosedAt:      "2026-12-02T00:00:00Z",
			Lead:          i%2 == 0,
		}
		switch {
		case i%10 == 0:
			rec.Lead = true
			rec.ClosedAt = ""
			rec.HandedOffAt = "2026-12-02T00:00:00Z"
		case i%11 == 0:
			rec.Lead = true
			rec.CompanionRole = mcp.CompanionRoleBody
		case i%3 == 0:
			rec.Lead = false
			rec.Parent = &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: "closedagent0002"}
		}
		raw, err := json.Marshal(rec)
		if err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
		if err := store.PutRecord(context.Background(), id, "", raw); err != nil {
			_ = store.Close()
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMiniCatalog500ClosedAgentsWarmingAndPeriodicDedup(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	for _, h := range []string{"claude", "codex"} {
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(wsconfig.Options{}, "small", h, h+"-small", h, "low"); err != nil {
			t.Fatal(err)
		}
	}
	dir, root := t.TempDir(), t.TempDir()
	seedMiniTestClosedAgents(t, dir, root, 560)

	probesPerRefresh := len(wsagent.BuiltinBackendRegistrations())
	var probeCalls atomic.Int64
	tickC := make(chan time.Time, 1)
	var observed *observedLeadCatalogReader
	_, runner, wiring := startMiniWiringFixtureWithOptions(t, dir, func(r *wsagent.Runner, w *miniChatWiring) {
		w.probeAvailability = func(h string) string {
			probeCalls.Add(1)
			return r.MiniHarnessAvailability(h)
		}
		w.newTicker = func(time.Duration) (<-chan time.Time, func()) {
			return tickC, func() {}
		}
		w.wrapLeadReader = func(inner miniLeadCatalogReader) miniLeadCatalogReader {
			observed = &observedLeadCatalogReader{inner: inner}
			return observed
		}
	})

	if listed := len(runner.List()); listed < 500 {
		t.Fatalf("expected >=500 closed non-companion agents loaded, got %d", listed)
	}
	if got := probeCalls.Load(); got != 0 {
		t.Fatalf("startup refresh with 560 closed agents and 0 open leads probed %d times, want 0", got)
	}
	if got := observed.allCalls.Load(); got != 1 {
		t.Fatalf("startup OpenTopLevelLeads calls = %d, want 1", got)
	}

	leadA, err := runner.CreateLead("claude", root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	leadB, err := runner.CreateLead("codex", root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.CreateLead("claude", root, wsagent.LeadOptions{CompanionRole: mcp.CompanionRoleBody}); err != nil {
		t.Fatal(err)
	}
	worker, err := runner.Spawn(wsagent.SpawnSpec{
		Profile:         wsagent.SearchAnswerProfileClaude,
		Root:            root,
		Prompt:          "worker watch check",
		Parent:          &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: leadA.ID},
		PermissionLevel: wsagent.PermissionReadOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	if turn, err := runner.Wait(context.Background(), worker.ID, 10*time.Second); err != nil || turn.Status != wsagent.TurnDone {
		t.Fatalf("worker turn %+v %v", turn, err)
	}
	// The ticker remains held: only actual Runner child lifecycle events can
	// warm this newly created lead. State is a RAM-only read, with no HTTP.
	wantWakeProbes := int64(probesPerRefresh)
	wstestutil.Wait(t, "changed open lead wake warms leadA", func() (bool, string) {
		st, err := wiring.adapter.State(context.Background(), leadA.ID)
		return err == nil && st.Resolved.Harness == "claude" && st.Resolved.Model == "claude-small", fmt.Sprintf("resolved=%+v err=%v", st.Resolved, err)
	})
	if got := probeCalls.Load(); got != wantWakeProbes {
		t.Fatalf("changed lead wake probed %d times, want %d", got, wantWakeProbes)
	}
	if got := observed.allCalls.Load(); got != 1 {
		t.Fatalf("changed lead wake triggered OpenTopLevelLeads (%d total calls, want 1 from startup)", got)
	}
	if ids := observed.inspectedIDs(); len(ids) == 0 || slices.ContainsFunc(ids, func(id string) bool { return id != leadA.ID }) {
		t.Fatalf("changed lead wake inspected IDs = %v, want [%s]", ids, leadA.ID)
	}

	// Periodic refresh warms only the 2 open top-level leads (not the 560 closed agents, companion, or worker).
	tickC <- time.Now()
	wantProbes := int64(3 * probesPerRefresh)
	wstestutil.Wait(t, "periodic refresh warms 2 open top-level leads", func() (bool, string) {
		got := probeCalls.Load()
		// Probe admission precedes publishing the resolved catalog. Wait for
		// both leads to observe publication before asserting their RAM state.
		a, aErr := wiring.adapter.State(context.Background(), leadA.ID)
		b, bErr := wiring.adapter.State(context.Background(), leadB.ID)
		ready := aErr == nil && bErr == nil && a.Resolved.Model == "claude-small" && b.Resolved.Model == "codex-small"
		return got == wantProbes && observed.allCalls.Load() == 2 && ready, fmt.Sprintf("probes=%d want=%d allCalls=%d ready=%v", got, wantProbes, observed.allCalls.Load(), ready)
	})
	if ids := observed.inspectedIDs(); len(ids) == 0 || slices.ContainsFunc(ids, func(id string) bool { return id != leadA.ID }) {
		t.Fatalf("periodic refresh inspected per-ID records %v, want only prior [%s]", ids, leadA.ID)
	}
	for _, tc := range []struct {
		id, harness, model string
	}{
		{leadA.ID, "claude", "claude-small"},
		{leadB.ID, "codex", "codex-small"},
	} {
		st, err := wiring.adapter.State(context.Background(), tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if st.Resolved.Harness != tc.harness || st.Resolved.Model != tc.model {
			t.Fatalf("state %s: %+v", tc.id, st)
		}
	}
	if got := probeCalls.Load(); got != wantProbes {
		t.Fatalf("State GET triggered extra probes: got %d want %d", got, wantProbes)
	}

	// Verify (WSKey, Backend) deduplication on both refreshAll and refreshIDs.
	var dedupProbes atomic.Int64
	dedupServer := mcp.NewServerWithOptions(mcp.ServerOptions{AgentBackends: runner, RecordReader: runner})
	t.Cleanup(dedupServer.Close)
	dedupCatalog := dedupServer.NewMiniTierCatalog(func(h string) string {
		dedupProbes.Add(1)
		return runner.MiniHarnessAvailability(h)
	})
	stub := &stubLeadCatalogReader{
		open: []wsagent.OpenLeadCatalogTarget{
			{ID: "lead-1", WSKey: "shared-key", Backend: "claude"},
			{ID: "lead-2", WSKey: "shared-key", Backend: "claude"},
			{ID: "lead-3", WSKey: "other-key", Backend: "codex"},
		},
		byID: map[string]wsagent.OpenLeadCatalogTarget{
			"lead-1": {ID: "lead-1", WSKey: "shared-key", Backend: "claude"},
			"lead-2": {ID: "lead-2", WSKey: "shared-key", Backend: "claude"},
			"lead-3": {ID: "lead-3", WSKey: "other-key", Backend: "codex"},
		},
	}
	adapter := &miniChatAdapter{leads: stub, catalog: dedupCatalog}
	adapter.refreshAll()
	if got := dedupProbes.Load(); got != int64(2*probesPerRefresh) {
		t.Fatalf("refreshAll did not dedup (WSKey, Backend) pairs: got %d probes, want %d", got, 2*probesPerRefresh)
	}
	adapter.warmed = nil
	adapter.refreshIDs([]string{"lead-1", "lead-2", "lead-3", "closedagent0000"})
	if got := dedupProbes.Load(); got != int64(4*probesPerRefresh) {
		t.Fatalf("refreshIDs did not dedup (WSKey, Backend) pairs: got %d probes, want %d", got, 4*probesPerRefresh)
	}
	adapter.refreshIDs([]string{"lead-1", "lead-2", "lead-3"})
	if got := dedupProbes.Load(); got != int64(4*probesPerRefresh) {
		t.Fatalf("warmed refreshIDs re-probed: got %d probes, want %d", got, 4*probesPerRefresh)
	}
}

func TestMiniCatalogChildLifecycleWarmsLeadWithTickerHeld(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(wsconfig.Options{}, "small", "claude", "claude-small", "claude", "low"); err != nil {
		t.Fatal(err)
	}
	tickC := make(chan time.Time)
	entered, release := make(chan struct{}), make(chan struct{})
	var gateOnce, releaseOnce sync.Once
	releaseGate := func() { releaseOnce.Do(func() { close(release) }) }
	_, runner, wiring := startMiniWiringFixtureWithOptions(t, t.TempDir(), func(r *wsagent.Runner, w *miniChatWiring) {
		w.probeAvailability = func(h string) string {
			gateOnce.Do(func() { close(entered); <-release })
			return r.MiniHarnessAvailability(h)
		}
		w.newTicker = func(time.Duration) (<-chan time.Time, func()) { return tickC, func() {} }
	})
	t.Cleanup(releaseGate)
	root := t.TempDir()
	lead, err := runner.CreateLead("claude", root, wsagent.LeadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cold, _ := wiring.adapter.State(context.Background(), lead.ID)
	if cold.Resolved.Model != "" {
		t.Fatalf("new lead unexpectedly warm: %+v", cold)
	}
	child, err := runner.Spawn(wsagent.SpawnSpec{
		Profile: wsagent.SearchAnswerProfileClaude, Root: root, Prompt: "warm owner catalog",
		Parent:          &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: lead.ID},
		PermissionLevel: wsagent.PermissionReadOnly,
	})
	if err != nil {
		t.Fatal(err)
	}
	if turn, err := runner.Wait(context.Background(), child.ID, 10*time.Second); err != nil || turn.Status != wsagent.TurnDone {
		t.Fatalf("child turn %+v %v", turn, err)
	}
	wstestutil.WaitSignal(t, "watcher refresh enters catalog probe", entered)
	// Closure is a real lifecycle edge too. While refresh is held, its wake
	// coalesces with any queued start/settle edges for this same owning lead.
	if _, err := runner.CloseConversation(child.ID); err != nil {
		t.Fatal(err)
	}
	wiring.watchMu.Lock()
	_, pendingLead := wiring.watchPending[lead.ID]
	pendingCount := len(wiring.watchPending)
	wiring.watchMu.Unlock()
	if !pendingLead || pendingCount != 1 {
		t.Fatalf("pending owner=%v count=%d, want one coalesced owning lead", pendingLead, pendingCount)
	}
	releaseGate()
	wstestutil.Wait(t, "Runner child lifecycle warms owning lead without ticker", func() (bool, string) {
		st, err := wiring.adapter.State(context.Background(), lead.ID)
		return err == nil && st.Resolved.Harness == "claude" && st.Resolved.Model == "claude-small", fmt.Sprintf("state=%+v err=%v", st, err)
	})
}

func TestMiniWiringReleasesStartupSnapshot(t *testing.T) {
	_, runner, wiring := startMiniWiringFixture(t, t.TempDir())
	if wiring.snap != nil {
		t.Fatal("miniChatWiring retained startup metadata snapshot after start")
	}
	store, err := wsmeta.Open(t.TempDir(), wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	aborted := &miniChatWiring{runner: runner, host: &proxyHost{}, log: io.Discard}
	aborted.bind(nil, store, &wsmeta.Snapshot{})
	if aborted.snap == nil {
		t.Fatal("expected bind to stage startup snapshot before start")
	}
	aborted.close()
	if aborted.snap != nil {
		t.Fatal("miniChatWiring retained startup metadata snapshot after close")
	}
}
