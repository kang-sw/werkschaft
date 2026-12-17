package acpshard

import (
	"bytes"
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
	host := New(wsholdergo.NativeStarter(), neutralDir, diag).(*Host)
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
	startWorker := func(childID, cwd string) <-chan startResult {
		ch := make(chan startResult, 1)
		go func() {
			vp, err := host.Start(ctx, wsholdergo.SpawnSpec{
				ChildID: childID,
				Kind:    "worker",
				Cwd:     cwd,
				Argv:    argv,
				Env:     slices.Clone(env),
			})
			ch <- startResult{vp: vp, err: err}
		}()
		return ch
	}

	s1Ch := startWorker("live-w1", cwd1)
	s2Ch := startWorker("live-w2", cwd2)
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
