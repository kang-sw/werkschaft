package acpshard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	envACPShardLiveAgy   = "WS_ACP_SHARD_LIVE_AGY"
	envACPShardLiveSlot  = "WS_ACP_SHARD_LIVE_SLOT"
	envACPShardLiveLeads = "WS_ACP_SHARD_LIVE_LEADS"
	agyForceFileEnv      = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"
)

type syntheticMCPEndpoint struct {
	server *httptest.Server
	token  string
	tool   string

	toolDescription string
	onToolsCall     func(name string, args json.RawMessage) (any, int, string)

	mu                  sync.Mutex
	armed               bool
	preflightRejects    int
	liveAuthRejects     int
	discoverCount       int
	initCount           int
	toolsListCount      int
	toolsListAfterInit  bool
	toolsCallCount      int
	unexpectedToolCalls []string
	notifications       []string
	methods             []string
	unexpectedMethodErr []string
}

func newSyntheticMCPEndpoint(t *testing.T, token, toolName string) *syntheticMCPEndpoint {
	t.Helper()
	ep := &syntheticMCPEndpoint{
		token: token,
		tool:  toolName,
	}
	ep.server = httptest.NewServer(http.HandlerFunc(ep.serveHTTP))
	t.Cleanup(ep.server.Close)
	return ep
}

func (ep *syntheticMCPEndpoint) url() string {
	return ep.server.URL + "/mcp"
}

func (ep *syntheticMCPEndpoint) armLiveCheck() {
	ep.mu.Lock()
	ep.armed = true
	ep.mu.Unlock()
}

func (ep *syntheticMCPEndpoint) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+ep.token {
		ep.mu.Lock()
		if ep.armed {
			ep.liveAuthRejects++
		} else {
			ep.preflightRejects++
		}
		ep.mu.Unlock()
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeSyntheticRPCError(w, http.StatusBadRequest, nil, -32700, "parse error")
		return
	}
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &msg); err != nil || msg.Method == "" {
		writeSyntheticRPCError(w, http.StatusBadRequest, nil, -32600, "invalid request")
		return
	}

	compactID := bytes.TrimSpace(msg.ID)
	isNotification := len(compactID) == 0 || bytes.Equal(compactID, []byte("null"))
	if isNotification {
		ep.mu.Lock()
		ep.methods = append(ep.methods, msg.Method)
		ep.notifications = append(ep.notifications, msg.Method)
		ep.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		return
	}

	ep.mu.Lock()
	ep.methods = append(ep.methods, msg.Method)
	switch msg.Method {
	case "server/discover":
		ep.discoverCount++
		ep.mu.Unlock()
		writeSyntheticRPCError(w, http.StatusOK, compactID, -32601, "method not found")
		return
	case "initialize":
		ep.initCount++
		ep.mu.Unlock()
		writeSyntheticRPCResult(w, compactID, map[string]any{
			"protocolVersion": "2025-03-26",
			"serverInfo": map[string]any{
				"name":    "ws-mcp",
				"version": "0.55.8",
			},
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
		})
		return
	case "ping":
		ep.mu.Unlock()
		writeSyntheticRPCResult(w, compactID, map[string]any{})
		return
	case "tools/list":
		ep.toolsListCount++
		if ep.initCount > 0 {
			ep.toolsListAfterInit = true
		}
		desc := ep.toolDescription
		if desc == "" {
			desc = "Synthetic isolation probe tool (not executed)."
		}
		ep.mu.Unlock()
		writeSyntheticRPCResult(w, compactID, map[string]any{
			"tools": []map[string]any{
				{
					"name":        ep.tool,
					"description": desc,
					"inputSchema": map[string]any{
						"type":                 "object",
						"properties":           map[string]any{},
						"additionalProperties": false,
					},
				},
			},
		})
		return
	case "tools/call":
		ep.toolsCallCount++
		handler := ep.onToolsCall
		ep.mu.Unlock()
		if handler == nil {
			writeSyntheticRPCError(w, http.StatusOK, compactID, -32601, "tools/call disabled in isolation probe")
			return
		}
		var callParams struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(msg.Params, &callParams); err != nil || callParams.Name == "" {
			writeSyntheticRPCError(w, http.StatusOK, compactID, -32602, "invalid tools/call params")
			return
		}
		if callParams.Name != ep.tool {
			ep.mu.Lock()
			ep.unexpectedToolCalls = append(ep.unexpectedToolCalls, callParams.Name)
			ep.mu.Unlock()
			writeSyntheticRPCError(w, http.StatusOK, compactID, -32602, "unknown tool: "+callParams.Name)
			return
		}
		result, errCode, errMsg := handler(callParams.Name, callParams.Arguments)
		if errCode != 0 {
			writeSyntheticRPCError(w, http.StatusOK, compactID, errCode, errMsg)
			return
		}
		writeSyntheticRPCResult(w, compactID, result)
		return
	default:
		ep.unexpectedMethodErr = append(ep.unexpectedMethodErr, msg.Method)
		ep.mu.Unlock()
		writeSyntheticRPCError(w, http.StatusOK, compactID, -32601, "method not found: "+msg.Method)
		return
	}
}

func (ep *syntheticMCPEndpoint) initializedAndListed() (bool, string) {
	ep.mu.Lock()
	defer ep.mu.Unlock()
	ok := ep.initCount > 0 && ep.toolsListCount > 0 && ep.toolsListAfterInit
	state := fmt.Sprintf("init=%d tools_list=%d after_init=%v notifs=%v methods=%v",
		ep.initCount, ep.toolsListCount, ep.toolsListAfterInit, ep.notifications, ep.methods)
	return ok, state
}

func writeSyntheticRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func writeSyntheticRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func verifyRejectsMismatchedAuth(t *testing.T, ep *syntheticMCPEndpoint, client *http.Client, badHeaders []string) {
	t.Helper()
	for _, hdr := range badHeaders {
		req, err := http.NewRequest(http.MethodPost, ep.url(), strings.NewReader(`{"jsonrpc":"2.0","id":"auth-check","method":"initialize","params":{}}`))
		if err != nil {
			t.Fatalf("new auth preflight request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("auth preflight request failed: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("endpoint accepted mismatched auth header (got %d, want 401)", resp.StatusCode)
		}
	}
}

func buildLiveSlotEnv(base []string) []string {
	fold := runtime.GOOS == "windows"
	out := make([]string, 0, len(base)+1)
	seen := make(map[string]bool, len(base)+1)
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || k == "" || isScrubbedHostEnvKey(k) {
			continue
		}
		if k == agyForceFileEnv || (fold && strings.EqualFold(k, agyForceFileEnv)) {
			continue
		}
		normKey := k
		if fold {
			normKey = strings.ToUpper(k)
		}
		if seen[normKey] {
			continue
		}
		seen[normKey] = true
		out = append(out, kv)
	}
	return append(out, agyForceFileEnv+"=1")
}

// expectedLiveMCPServerName independently recomputes the deterministic
// per-conversation shard alias from reply_id (never calls router code):
// "ws_" + hex(SHA-256("ws-acp-mcp-alias-v1:"+replyID)[:4]).
func expectedLiveMCPServerName(replyID string) string {
	sum := sha256.Sum256([]byte("ws-acp-mcp-alias-v1:" + replyID))
	return "ws_" + hex.EncodeToString(sum[:4])
}

func liveReplySession(t *testing.T, replyID string) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"reply_id": replyID})
	if err != nil {
		t.Fatalf("marshal live reply session: %v", err)
	}
	return raw
}

// liveWireEvent is a sanitized physical-wire observation: method, session
// id, MCP server names/URLs (loopback port only, never headers), routed
// ServerName fields and tool names. Authorization values are never stored,
// so snapshots are safe to scan for synthetic-secret leakage.
type liveWireEvent struct {
	gen         int
	method      string
	sessionID   string
	mcpServers  []liveMCPServerRef
	serverNames []string
	toolNames   []string
}

type liveMCPServerRef struct {
	name string
	url  string
}

type liveWireObserver struct {
	mu       sync.Mutex
	nextGen  int
	outbound []liveWireEvent
	inbound  []liveWireEvent
}

func (o *liveWireObserver) snapshot() ([]liveWireEvent, []liveWireEvent) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.outbound), slices.Clone(o.inbound)
}

func (o *liveWireObserver) assertNoSecrets(t *testing.T, secrets ...string) {
	t.Helper()
	out, in := o.snapshot()
	text := fmt.Sprintf("%+v %+v", out, in)
	for i, secret := range secrets {
		if secret != "" && strings.Contains(text, secret) {
			t.Fatalf("physical wire observer leaked synthetic secret #%d", i)
		}
	}
}

func liveBlobServerName(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	var blob struct {
		ServerName string `json:"ServerName"`
	}
	if json.Unmarshal(raw, &blob) != nil {
		return ""
	}
	return blob.ServerName
}

func parseLiveWireEvent(gen int, line []byte) (liveWireEvent, bool) {
	var msg struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(line, &msg) != nil || msg.Method == "" {
		return liveWireEvent{}, false
	}
	var params struct {
		SessionID  string `json:"sessionId"`
		MCPServers []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"mcpServers"`
		ToolCall *struct {
			Name     string          `json:"name"`
			Title    string          `json:"title"`
			Args     json.RawMessage `json:"args"`
			RawInput json.RawMessage `json:"rawInput"`
		} `json:"toolCall"`
		Update *struct {
			Name     string          `json:"name"`
			Title    string          `json:"title"`
			Args     json.RawMessage `json:"args"`
			RawInput json.RawMessage `json:"rawInput"`
		} `json:"update"`
	}
	_ = json.Unmarshal(msg.Params, &params)
	ev := liveWireEvent{gen: gen, method: msg.Method, sessionID: params.SessionID}
	for _, s := range params.MCPServers {
		ev.mcpServers = append(ev.mcpServers, liveMCPServerRef{name: s.Name, url: s.URL})
	}
	addBlob := func(raw json.RawMessage) {
		if name := liveBlobServerName(raw); name != "" {
			ev.serverNames = append(ev.serverNames, name)
		}
	}
	addName := func(name, title string) {
		switch {
		case name != "":
			ev.toolNames = append(ev.toolNames, name)
		case strings.HasPrefix(title, "mcp_"):
			ev.toolNames = append(ev.toolNames, title)
		}
	}
	if params.ToolCall != nil {
		addBlob(params.ToolCall.Args)
		addBlob(params.ToolCall.RawInput)
		addName(params.ToolCall.Name, params.ToolCall.Title)
	}
	if params.Update != nil {
		addBlob(params.Update.Args)
		addBlob(params.Update.RawInput)
		addName(params.Update.Name, params.Update.Title)
	}
	return ev, true
}

func (o *liveWireObserver) record(gen int, outbound bool, line []byte) {
	ev, ok := parseLiveWireEvent(gen, line)
	if !ok {
		return
	}
	o.mu.Lock()
	if outbound {
		o.outbound = append(o.outbound, ev)
	} else {
		o.inbound = append(o.inbound, ev)
	}
	o.mu.Unlock()
}

type liveLineSplitter struct {
	buf []byte
}

func (s *liveLineSplitter) feed(p []byte, emit func([]byte)) {
	s.buf = append(s.buf, p...)
	for {
		i := bytes.IndexByte(s.buf, '\n')
		if i < 0 {
			return
		}
		line := bytes.TrimRight(s.buf[:i], "\r")
		s.buf = s.buf[i+1:]
		emit(line)
	}
}

func (s *liveLineSplitter) flush(emit func([]byte)) {
	if len(bytes.TrimSpace(s.buf)) > 0 {
		emit(bytes.TrimRight(s.buf, "\r"))
	}
	s.buf = nil
}

// liveObservedStarter wraps the native starter so tests observe the actual
// physical process stdin/stdout wire of a shard host: outbound lines are
// what agy receives (rewritten mcpServers names), inbound lines are what
// agy emits (permission/update alias usage). One starter per host gives
// each physical process its own generation.
type liveObservedStarter struct {
	inner wsholdergo.Starter
	obs   *liveWireObserver
	gen   int
}

func newLiveObservedStarter(obs *liveWireObserver, inner wsholdergo.Starter) *liveObservedStarter {
	obs.mu.Lock()
	obs.nextGen++
	gen := obs.nextGen
	obs.mu.Unlock()
	return &liveObservedStarter{inner: inner, obs: obs, gen: gen}
}

func (s *liveObservedStarter) Start(ctx context.Context, spec wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
	proc, err := s.inner.Start(ctx, spec)
	if err != nil {
		return nil, err
	}
	return &liveObservedProcess{proc: proc, obs: s.obs, gen: s.gen}, nil
}

type liveObservedProcess struct {
	proc wsholdergo.Process
	obs  *liveWireObserver
	gen  int

	stdinOnce  sync.Once
	stdin      io.WriteCloser
	stdoutOnce sync.Once
	stdout     io.ReadCloser
}

func (p *liveObservedProcess) PID() int { return p.proc.PID() }

func (p *liveObservedProcess) Stdin() io.WriteCloser {
	p.stdinOnce.Do(func() {
		p.stdin = &liveObservedWriter{w: p.proc.Stdin(), obs: p.obs, gen: p.gen}
	})
	return p.stdin
}

func (p *liveObservedProcess) Stdout() io.ReadCloser {
	p.stdoutOnce.Do(func() {
		p.stdout = &liveObservedReader{r: p.proc.Stdout(), obs: p.obs, gen: p.gen}
	})
	return p.stdout
}

func (p *liveObservedProcess) Stderr() io.ReadCloser { return p.proc.Stderr() }
func (p *liveObservedProcess) Wait() wsholdergo.ExitStatus {
	return p.proc.Wait()
}
func (p *liveObservedProcess) SignalTree(signal string) error {
	return p.proc.SignalTree(signal)
}
func (p *liveObservedProcess) Close() error { return p.proc.Close() }

type liveObservedWriter struct {
	w     io.WriteCloser
	obs   *liveWireObserver
	gen   int
	split liveLineSplitter
}

func (w *liveObservedWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if n > 0 {
		w.split.feed(p[:n], func(line []byte) { w.obs.record(w.gen, true, line) })
	}
	return n, err
}

func (w *liveObservedWriter) Close() error {
	w.split.flush(func(line []byte) { w.obs.record(w.gen, true, line) })
	return w.w.Close()
}

type liveObservedReader struct {
	r     io.ReadCloser
	obs   *liveWireObserver
	gen   int
	split liveLineSplitter
}

func (r *liveObservedReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.split.feed(p[:n], func(line []byte) { r.obs.record(r.gen, false, line) })
	}
	return n, err
}

func (r *liveObservedReader) Close() error {
	r.split.flush(func(line []byte) { r.obs.record(r.gen, false, line) })
	return r.r.Close()
}

// assertLiveOutboundAlias proves the physical session/new|resume wire
// registered epURL under exactly wantAlias (never canonical "ws").
func assertLiveOutboundAlias(t *testing.T, obs *liveWireObserver, method, epURL, wantAlias string) {
	t.Helper()
	out, _ := obs.snapshot()
	found := false
	for _, ev := range out {
		if ev.method != method {
			continue
		}
		for _, srv := range ev.mcpServers {
			if srv.url != epURL {
				continue
			}
			if srv.name != wantAlias {
				t.Fatalf("physical %s wire registered endpoint as %q, want exact derived alias %q", method, srv.name, wantAlias)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("no physical %s wire event registered the endpoint (want exact alias %q)", method, wantAlias)
	}
	t.Logf("alias evidence outbound method=%s alias=%s endpoint_match=true", method, wantAlias)
}

// assertLiveInboundAlias proves agy itself used the exact derived alias
// for sid on the physical inbound wire (permission toolCall and/or
// session/update ServerName or mcp_<alias>_* tool name), and never the
// canonical name host-side for that session.
func assertLiveInboundAlias(t *testing.T, obs *liveWireObserver, sid, wantAlias string) {
	t.Helper()
	_, in := obs.snapshot()
	seen := false
	for _, ev := range in {
		if ev.sessionID != sid {
			continue
		}
		for _, name := range ev.serverNames {
			if name == wantAlias {
				seen = true
			}
			if name != wantAlias {
				t.Fatalf("physical inbound ServerName for session = %q, want exact alias %q (method=%s)", name, wantAlias, ev.method)
			}
		}
		for _, name := range ev.toolNames {
			if strings.HasPrefix(name, "mcp_"+wantAlias+"_") {
				seen = true
			}
			if strings.HasPrefix(name, "mcp_") && !strings.HasPrefix(name, "mcp_"+wantAlias+"_") {
				t.Fatalf("physical inbound tool name for session = %q, want mcp_<alias>_* form (method=%s)", name, ev.method)
			}
		}
	}
	if !seen {
		t.Fatalf("no physical inbound alias usage observed for session (want %q in permission/update)", wantAlias)
	}
	t.Logf("alias evidence inbound session_alias_used=true alias=%s", wantAlias)
}

func matchChildResponseEvent(t *testing.T, label string, ev childLineEvent, wantKey string) map[string]any {
	t.Helper()
	if ev.eof || ev.err != nil {
		t.Fatalf("%s unexpected stdout end waiting for response id=%s (eof=%v err=%v)", label, wantKey, ev.eof, ev.err)
	}
	msg := mustUnmarshalMap(t, ev.line)
	rawID, hasID := msg["id"]
	if !hasID || rawID == nil {
		return nil
	}
	if fmt.Sprint(rawID) != wantKey {
		t.Fatalf("%s unexpected response id %v (want %s): %s", label, rawID, wantKey, ev.line)
	}
	return msg
}

func readChildResponseByID(t *testing.T, lr *childLineReader, wantID any) map[string]any {
	t.Helper()
	wantKey := fmt.Sprint(wantID)
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	for {
		select {
		case ev := <-lr.ch:
			if msg := matchChildResponseEvent(t, "child", ev, wantKey); msg != nil {
				return msg
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for response id=%v", wantID)
			return nil
		}
	}
}

func readTwoChildResponsesByID(t *testing.T, lr1, lr2 *childLineReader, wantID any) (map[string]any, map[string]any) {
	t.Helper()
	wantKey := fmt.Sprint(wantID)
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()

	var resp1, resp2 map[string]any
	ch1 := lr1.ch
	ch2 := lr2.ch
	for resp1 == nil || resp2 == nil {
		select {
		case ev := <-ch1:
			if msg := matchChildResponseEvent(t, "w1", ev, wantKey); msg != nil {
				resp1 = msg
				ch1 = nil
			}
		case ev := <-ch2:
			if msg := matchChildResponseEvent(t, "w2", ev, wantKey); msg != nil {
				resp2 = msg
				ch2 = nil
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for responses id=%v (w1=%v w2=%v)", wantID, resp1 != nil, resp2 != nil)
			return nil, nil
		}
	}
	return resp1, resp2
}

func drainChildUntilEOF(t *testing.T, lr *childLineReader) {
	t.Helper()
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	for {
		select {
		case ev := <-lr.ch:
			if ev.eof {
				return
			}
			if ev.err != nil {
				t.Fatalf("unexpected stdout error before EOF: %v", ev.err)
			}
		case <-timer.C:
			t.Fatal("timed out waiting for child stdout EOF")
			return
		}
	}
}

func TestMuxLiveIsolation(t *testing.T) {
	agyBin := strings.TrimSpace(os.Getenv(envACPShardLiveAgy))
	slotHome := strings.TrimSpace(os.Getenv(envACPShardLiveSlot))
	if agyBin == "" || slotHome == "" {
		t.Skipf("set %s and %s to run live agy acp isolation check", envACPShardLiveAgy, envACPShardLiveSlot)
	}
	if !filepath.IsAbs(slotHome) {
		t.Fatalf("%s must be an absolute path, got %q", envACPShardLiveSlot, slotHome)
	}
	geminiDir := filepath.Join(filepath.Clean(slotHome), ".gemini")

	baseDir := wstestutil.CanonicalTempDir(t)
	neutralDir := filepath.Join(baseDir, "neutral")
	cwd1 := filepath.Join(baseDir, "worker-cwd-1")
	cwd2 := filepath.Join(baseDir, "worker-cwd-2")
	for _, dir := range []string{neutralDir, cwd1, cwd2} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	reply1 := "live-isolation-reply-1-" + randomLiveHex(t, 8)
	reply2 := "live-isolation-reply-2-" + randomLiveHex(t, 8)
	alias1 := expectedLiveMCPServerName(reply1)
	alias2 := expectedLiveMCPServerName(reply2)
	obs := &liveWireObserver{}

	// Register HTTP endpoints and host cleanup before starting processes so LIFO
	// cleanup closes children -> host -> HTTP endpoints before TempDir removal.
	ep1 := newSyntheticMCPEndpoint(t, "synthetic-ws-token-1", "probe_worker_one")
	ep2 := newSyntheticMCPEndpoint(t, "synthetic-ws-token-2", "probe_worker_two")

	httpClient := &http.Client{Transport: &http.Transport{Proxy: nil}}
	verifyRejectsMismatchedAuth(t, ep1, httpClient, []string{"", "Bearer wrong-token", "Bearer " + ep2.token})
	verifyRejectsMismatchedAuth(t, ep2, httpClient, []string{"", "Bearer wrong-token", "Bearer " + ep1.token})
	ep1.armLiveCheck()
	ep2.armLiveCheck()

	diag := &syncDiagBuffer{}
	host := New(newLiveObservedStarter(obs, wsholdergo.NativeStarter()), neutralDir, diag).(*Host)
	t.Cleanup(func() {
		if err := host.CloseHost(); err != nil {
			t.Errorf("CloseHost failed: %v", err)
		}
	})

	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()

	argv := []string{agyBin, "acp", "--gemini-dir", geminiDir}
	env := buildLiveSlotEnv(os.Environ())

	type startResult struct {
		vp  wsholdergo.Process
		err error
	}
	startWorker := func(childID, cwd, replyID string) <-chan startResult {
		session := liveReplySession(t, replyID)
		ch := make(chan startResult, 1)
		go func() {
			vp, err := host.Start(ctx, wsholdergo.SpawnSpec{
				ChildID: childID,
				Kind:    "worker",
				Session: session,
				Cwd:     cwd,
				Argv:    argv,
				Env:     slices.Clone(env),
			})
			ch <- startResult{vp: vp, err: err}
		}()
		return ch
	}

	s1Ch := startWorker("live-w1", cwd1, reply1)
	s2Ch := startWorker("live-w2", cwd2, reply2)
	var s1, s2 startResult
	var got1, got2 bool
	startTimer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer startTimer.Stop()
	for !got1 || !got2 {
		select {
		case s1 = <-s1Ch:
			got1 = true
			s1Ch = nil
		case s2 = <-s2Ch:
			got2 = true
			s2Ch = nil
		case <-startTimer.C:
			if got1 && s1.vp != nil {
				_ = s1.vp.Close()
				_ = waitExitWithDeadline(t, s1.vp)
			}
			if got2 && s2.vp != nil {
				_ = s2.vp.Close()
				_ = waitExitWithDeadline(t, s2.vp)
			}
			t.Fatalf("timed out waiting for concurrent host.Start (w1_done=%v w2_done=%v)", got1, got2)
		}
	}
	if s1.err != nil || s2.err != nil {
		if s1.vp != nil {
			_ = s1.vp.Close()
			_ = waitExitWithDeadline(t, s1.vp)
		}
		if s2.vp != nil {
			_ = s2.vp.Close()
			_ = waitExitWithDeadline(t, s2.vp)
		}
		t.Fatalf("host.Start failed: w1=%v w2=%v", s1.err, s2.err)
	}
	vp1, vp2 := s1.vp, s2.vp
	var vp1Waited, vp2Waited bool
	t.Cleanup(func() {
		_ = vp1.Close()
		_ = vp2.Close()
		if !vp1Waited {
			_ = waitExitWithDeadline(t, vp1)
		}
		if !vp2Waited {
			_ = waitExitWithDeadline(t, vp2)
		}
	})

	sharedPID := vp1.PID()
	if sharedPID <= 0 || vp2.PID() != sharedPID {
		t.Fatalf("expected shared positive OS PID across workers, got w1=%d w2=%d", sharedPID, vp2.PID())
	}

	lr1 := newChildLineReader(t, vp1.Stdout())
	lr2 := newChildLineReader(t, vp2.Stdout())

	// Concurrent initialize (protocolVersion: 1) with identical child request IDs.
	initReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": 1,
			"clientCapabilities": map[string]any{
				"fs":       map[string]any{"readTextFile": false, "writeTextFile": false},
				"terminal": false,
			},
			"clientInfo": map[string]any{"name": "ws", "title": "ws", "version": "0.0.0"},
		},
	}
	writeChildJSON(t, vp1, initReq)
	writeChildJSON(t, vp2, initReq)
	initResp1, initResp2 := readTwoChildResponsesByID(t, lr1, lr2, 1)

	for label, resp := range map[string]map[string]any{"w1": initResp1, "w2": initResp2} {
		if resp["error"] != nil {
			t.Fatalf("%s initialize error: %v", label, resp["error"])
		}
		res, _ := resp["result"].(map[string]any)
		if res == nil || res["protocolVersion"] != float64(1) {
			t.Fatalf("%s initialize protocolVersion = %v, want 1", label, res["protocolVersion"])
		}
	}

	// Concurrent session/new with distinct temporary cwd and distinct synthetic HTTP MCP endpoints,
	// both using identical server name "ws".
	newSessionReq := func(cwd string, ep *syntheticMCPEndpoint) map[string]any {
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "session/new",
			"params": map[string]any{
				"cwd": cwd,
				"mcpServers": []any{
					map[string]any{
						"type": "http",
						"name": "ws",
						"url":  ep.url(),
						"headers": []any{
							map[string]any{"name": "Authorization", "value": "Bearer " + ep.token},
						},
					},
				},
			},
		}
	}

	writeChildJSON(t, vp1, newSessionReq(cwd1, ep1))
	writeChildJSON(t, vp2, newSessionReq(cwd2, ep2))
	newResp1, newResp2 := readTwoChildResponsesByID(t, lr1, lr2, 2)

	extractSessionID := func(label string, resp map[string]any) string {
		if resp["error"] != nil {
			t.Fatalf("%s session/new error: %v", label, resp["error"])
		}
		res, _ := resp["result"].(map[string]any)
		sid, _ := res["sessionId"].(string)
		if sid == "" {
			t.Fatalf("%s session/new missing sessionId: %v", label, resp)
		}
		return sid
	}
	sid1 := extractSessionID("w1", newResp1)
	sid2 := extractSessionID("w2", newResp2)
	if sid1 == sid2 {
		t.Fatalf("expected distinct sessionIds for concurrent workers, both got %q", sid1)
	}

	wstestutil.Wait(t, "both synthetic HTTP MCP endpoints initialized and received tools/list", func() (bool, string) {
		ok1, st1 := ep1.initializedAndListed()
		ok2, st2 := ep2.initializedAndListed()
		return ok1 && ok2, fmt.Sprintf("ep1=(%s) ep2=(%s)", st1, st2)
	})

	assertLiveOutboundAlias(t, obs, "session/new", ep1.url(), alias1)
	assertLiveOutboundAlias(t, obs, "session/new", ep2.url(), alias2)
	if alias1 == alias2 {
		t.Fatalf("distinct reply_ids derived colliding aliases %q", alias1)
	}
	t.Logf("alias evidence isolation alias1=%s alias2_distinct=true", alias1)

	// Stop worker 1 cleanly via stdin EOF and verify worker 2 stays alive on the same OS PID.
	if err := vp1.Stdin().Close(); err != nil {
		t.Fatalf("vp1.Stdin().Close failed: %v", err)
	}
	drainChildUntilEOF(t, lr1)
	vp1Waited = true
	if st1 := waitExitWithDeadline(t, vp1); st1.Code != 0 {
		t.Fatalf("vp1 exit status = %+v, want Code 0", st1)
	}

	if vp2.PID() != sharedPID {
		t.Fatalf("vp2 PID changed after stopping vp1: got %d, want %d", vp2.PID(), sharedPID)
	}

	// Exercise preserved session 2 via control RPC without model calls or tool execution.
	writeChildJSON(t, vp2, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "session/set_mode",
		"params": map[string]any{
			"sessionId": sid2,
			"modeId":    "default",
		},
	})
	modeResp := readChildResponseByID(t, lr2, 3)
	if modeResp["error"] != nil {
		t.Fatalf("preserved w2 session/set_mode failed after stopping w1: %v", modeResp["error"])
	}

	if err := vp2.Stdin().Close(); err != nil {
		t.Fatalf("vp2.Stdin().Close failed: %v", err)
	}
	drainChildUntilEOF(t, lr2)
	vp2Waited = true
	if st2 := waitExitWithDeadline(t, vp2); st2.Code != 0 {
		t.Fatalf("vp2 exit status = %+v, want Code 0", st2)
	}

	obs.assertNoSecrets(t, ep1.token, ep2.token)
	for label, ep := range map[string]*syntheticMCPEndpoint{"ep1": ep1, "ep2": ep2} {
		ep.mu.Lock()
		rejects := ep.liveAuthRejects
		toolCalls := ep.toolsCallCount
		ep.mu.Unlock()
		if rejects != 0 {
			t.Fatalf("%s received %d mismatched authorization requests during live run", label, rejects)
		}
		if toolCalls != 0 {
			t.Fatalf("%s received %d unexpected tools/call invocations", label, toolCalls)
		}
	}
}
