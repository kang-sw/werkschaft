package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// This fixture uses the command's actual startup adapter and canonical catalog,
// with in-process durable backends so no installed harness is required.
func startMiniWiringFixture(t *testing.T, dir string) (*wsdashboard.Daemon, *wsagent.Runner, *miniChatWiring) {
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
