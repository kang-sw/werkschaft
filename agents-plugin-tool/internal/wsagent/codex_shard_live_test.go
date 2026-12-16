package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/codexshard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Owner-supervised only. TestMain scrubs inherited WS_* variables, so use
// a dedicated opt-in independent of the existing provider acceptance test.
// No daemon, live settings, login, model turn or transcript capture.
func TestCodexShardLiveProbe(t *testing.T) {
	if testing.Short() || os.Getenv("CODEX_SHARD_LIVE") != "1" {
		t.Skip("requires owner supervision and CODEX_SHARD_LIVE=1")
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	home, neutral := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	env := []string{"PATH=" + os.Getenv("PATH"), "CODEX_HOME=" + home}
	for _, key := range []string{
		"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME",
		"XDG_CACHE_HOME", "XDG_DATA_HOME", "TMPDIR", "TMP", "TEMP",
	} {
		env = append(env, key+"="+home)
	}
	command, pre, err := harnessCommand("", "codex")
	if err != nil || !filepath.IsAbs(command) {
		t.Fatal("installed Codex CLI unavailable")
	}
	argv := append([]string{command}, pre...)
	if !codexShardVersionOK(probeCodexShardVersion(ctx, argv, env, neutral)) {
		t.Fatalf("probe requires verifiable codex-cli >= %s", codexShardMinimum)
	}
	argv = append(argv, "app-server", "-c", "thread_unload_delay_secs=0")

	tokens := [2]string{newMCPToken(), newMCPToken()}
	if tokens[0] == "" || tokens[1] == "" || tokens[0] == tokens[1] {
		t.Fatal("could not create distinct probe tokens")
	}
	server := codexShardProbeMCP(t, tokens)
	defer server.Close()

	var diagnostics bytes.Buffer
	wire := &codexProbeWire{responses: make(chan codexProbeResponse, 5)}
	native := wsholdergo.StartFunc(func(ctx context.Context, spec wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
		if wire.Process != nil || spec.Cwd != neutral {
			return nil, errors.New("expected one shared process in the neutral directory")
		}
		for _, pair := range spec.Env {
			key, _, _ := strings.Cut(pair, "=")
			if strings.HasPrefix(strings.ToUpper(key), "WS_HOSTED_SESSION") || strings.EqualFold(key, EnvMCPSessionToken) {
				return nil, errors.New("shared process inherited a session identity")
			}
		}
		proc, err := wsholdergo.NativeStarter().Start(ctx, spec)
		if err != nil {
			return nil, err
		}
		wire.Process = proc
		return wire, nil
	})
	host := codexshard.New(native, neutral, &diagnostics, "probe")
	host.SetDrain(func() {})
	defer func() {
		if host.CloseHost() != nil {
			t.Error("shared process cleanup failed")
			return
		}
		if wire.Process != nil && wsstate.ProcessAlive(wire.PID()) {
			t.Error("shared process still alive after close")
		}
		if strings.Contains(diagnostics.String(), tokens[0]) || strings.Contains(diagnostics.String(), tokens[1]) || codexCaptureCredential.Match(diagnostics.Bytes()) {
			t.Error("credential in shard diagnostics")
		}
	}()

	var children [2]wsholdergo.Process
	var threads [2]string
	var pids [2]int
	for i, token := range tokens {
		cwd := wstestutil.CanonicalTempDir(t)
		name := "lead-" + strconv.Itoa(i)
		spec := StartSpec{
			Root: cwd, Env: env, AccountConfigDir: home,
			Lead: &LeadSpec{Env: map[string]string{
				EnvHostedSession: "1", EnvHostedSessionKey: name, EnvHostedSessionRow: name,
			}},
			Holder:     &holderChild{shardKey: &wsholder.ShardKey{}},
			MCPSession: &MCPSession{URL: server.URL + "/mcp", Token: token},
		}
		shared, _ := codexShardEnv(codexEnv(spec))
		child, err := host.Start(ctx, wsholdergo.SpawnSpec{Argv: argv, Env: shared, Cwd: cwd, ChildID: name, Kind: "lead"})
		if err != nil || child.PID() <= 0 || child.PID() != wire.PID() {
			t.Fatal("failed to start virtual lead on shared app-server")
		}
		children[i] = child
		threads[i], pids[i] = openCodexProbeThread(t, ctx, child, spec, tokens)
	}
	if threads[0] == threads[1] || pids[0] == pids[1] || !wsstate.ProcessAlive(pids[0]) || !wsstate.ProcessAlive(pids[1]) {
		t.Fatal("expected two concurrent threads with distinct live MCP children")
	}

	// The production mux does not expose mcpServer/tool/call to virtual
	// clients. Issue only this diagnostic RPC on the physical pipe, after
	// both opens. Its IDs are disjoint from the mux's wsmux/ namespace.
	call := func(i int, id string) {
		t.Helper()
		err := json.NewEncoder(wire.Stdin()).Encode(map[string]any{
			"id": id, "method": "mcpServer/tool/call",
			"params": map[string]any{"threadId": threads[i], "server": "ws", "tool": "probe",
				"arguments": map[string]string{"owner": strconv.Itoa(i)}},
		})
		if err != nil {
			t.Fatal("could not send probe tool call")
		}
	}
	call(0, "probe/first")
	call(1, "probe/second")
	pending := map[string]bool{"probe/first": true, "probe/second": true}
	for len(pending) > 0 {
		id := wire.await(t, ctx)
		if !pending[id] {
			t.Fatal("unexpected or duplicate tool response")
		}
		delete(pending, id)
	}

	for i, child := range children {
		if child.Stdin().Close() != nil || child.Wait().Code != 0 || child.Close() != nil {
			t.Fatal("virtual lead failed to close cleanly")
		}
		if !strings.HasPrefix(wire.await(t, ctx), "wsmux/unsubscribe/") {
			t.Fatal("missing successful unsubscribe")
		}
		wstestutil.Wait(t, "unsubscribed MCP child exited", func() (bool, string) {
			return !wsstate.ProcessAlive(pids[i]), "child still running"
		})
		if !wsstate.ProcessAlive(wire.PID()) {
			t.Fatal("shared process exited during thread cleanup")
		}
		if i == 0 {
			call(1, "probe/survivor")
			if wire.await(t, ctx) != "probe/survivor" || !wsstate.ProcessAlive(pids[1]) {
				t.Fatal("unsubscribing first lead disturbed its sibling")
			}
		}
	}
	t.Log("one host, two isolated threads, three authenticated tool calls, two unsubscribes and both MCP children exited")
}

func openCodexProbeThread(t *testing.T, ctx context.Context, p wsholdergo.Process, spec StartSpec, tokens [2]string) (string, int) {
	t.Helper()
	stop := context.AfterFunc(ctx, func() { _ = p.Close() })
	defer stop()
	in, out := json.NewEncoder(p.Stdin()), json.NewDecoder(p.Stdout())
	read := func() codexMsg {
		t.Helper()
		var raw json.RawMessage
		var m codexMsg
		if out.Decode(&raw) != nil || json.Unmarshal(raw, &m) != nil || m.Error != nil {
			t.Fatal("Codex probe RPC failed or timed out")
		}
		if bytes.Contains(raw, []byte(tokens[0])) || bytes.Contains(raw, []byte(tokens[1])) || codexCaptureCredential.Match(raw) {
			t.Fatal("credential in virtual stdout")
		}
		return m
	}
	if in.Encode(map[string]any{"id": "init", "method": "initialize"}) != nil {
		t.Fatal("could not send initialize")
	}
	// Account-global notifications can precede a cached initialize reply.
	for rawString(read().ID) != "init" {
	}
	if in.Encode(map[string]string{"method": "initialized"}) != nil {
		t.Fatal("could not send initialized")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal("probe helper unavailable")
	}
	config := codexThreadConfig(spec)
	config["features"] = map[string]bool{"apps": false, "plugins": false, "shell_tool": false}
	config["mcp_servers"].(map[string]any)["child"] = map[string]any{
		"command": binary, "args": []string{"-test.run=^TestCodexShardLiveMCPHelper$"},
		"required": true, "cwd": spec.Root,
		"env": map[string]string{"WSAGENT_PROBE_MCP": "1", "WS_TEST_INHERITED_ENV_SCRUBBED": "1",
			"TMPDIR": spec.Root, "TMP": spec.Root, "TEMP": spec.Root},
	}
	if in.Encode(map[string]any{"id": "open", "method": "thread/start", "params": map[string]any{
		"cwd": spec.Root, "sandbox": "read-only", "approvalPolicy": "never", "config": config,
	}}) != nil {
		t.Fatal("could not open probe thread")
	}
	var thread string
	ready := map[string]bool{}
	for thread == "" || !ready["child"] || !ready["ws"] {
		m := read()
		if rawString(m.ID) == "open" {
			thread, _ = jsonAt(m.Result, "thread", "id").(string)
			cwd, _ := jsonAt(m.Result, "cwd").(string)
			if thread == "" || wstestutil.CanonicalPath(cwd) != spec.Root {
				t.Fatal("thread opened without matching ID and cwd")
			}
		}
		if m.Method == "mcpServer/startupStatus/updated" {
			if thread == "" || m.str("threadId") != thread || m.str("status") == "failed" {
				t.Fatal("wrong thread or failed MCP startup")
			}
			if m.str("status") == "ready" {
				ready[m.str("name")] = true
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(spec.Root, "child.pid"))
	pid, parseErr := strconv.Atoi(string(data))
	if err != nil || parseErr != nil || pid <= 0 {
		t.Fatal("missing stdio MCP child PID")
	}
	return thread, pid
}

// The mux consumes its unsubscribe replies and ignores unsolicited replies.
// Observe just their IDs and success at the native stdout boundary.
type codexProbeWire struct {
	wsholdergo.Process
	partial   []byte
	responses chan codexProbeResponse
}

type codexProbeResponse struct {
	id string
	ok bool
}

func (p *codexProbeWire) Stdout() io.ReadCloser {
	out := p.Process.Stdout()
	return struct {
		io.Reader
		io.Closer
	}{io.TeeReader(out, p), out}
}

func (p *codexProbeWire) Write(data []byte) (int, error) {
	n := len(data)
	for len(data) > 0 {
		line, rest, complete := bytes.Cut(data, []byte{'\n'})
		p.partial = append(p.partial, line...)
		if !complete {
			break
		}
		var m codexMsg
		err := json.Unmarshal(p.partial, &m)
		p.partial = nil
		data = rest
		if err != nil || m.Method != "" {
			continue
		}
		id := rawString(m.ID)
		var ok bool
		switch {
		case strings.HasPrefix(id, "probe/"):
			var result struct {
				IsError bool
				Content []struct{ Text string }
			}
			ok = json.Unmarshal(m.Result, &result) == nil && !result.IsError && len(result.Content) == 1 && result.Content[0].Text == "authenticated"
		case strings.HasPrefix(id, "wsmux/unsubscribe/"):
			ok = jsonAt(m.Result, "status") == "unsubscribed"
		default:
			continue
		}
		select {
		case p.responses <- codexProbeResponse{id, ok}:
		default:
			return 0, io.ErrShortWrite
		}
	}
	return n, nil
}

func (p *codexProbeWire) await(t *testing.T, ctx context.Context) string {
	t.Helper()
	select {
	case r := <-p.responses:
		if !r.ok {
			t.Fatal("tool call or unsubscribe failed")
		}
		return r.id
	case <-ctx.Done():
		t.Fatal("no probe response before wait budget expired")
		return ""
	}
}

func codexShardProbeMCP(t *testing.T, tokens [2]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/mcp" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		owner := ""
		for i, token := range tokens {
			if r.Header.Get("Authorization") == "Bearer "+token {
				owner = strconv.Itoa(i)
			}
		}
		if owner == "" || len(r.Header.Values("Authorization")) != 1 {
			t.Error("missing or invalid MCP authorization")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var m codexMsg
		if json.NewDecoder(r.Body).Decode(&m) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(m.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		result := codexProbeMCPResult(m)
		switch m.Method {
		case "tools/list":
			result["tools"] = []any{map[string]any{
				"name": "probe", "description": "Check thread identity",
				"inputSchema": map[string]any{
					"type": "object", "required": []string{"owner"},
					"properties": map[string]any{"owner": map[string]string{"type": "string"}},
				},
				"annotations": map[string]bool{"readOnlyHint": true},
			}}
		case "tools/call":
			if m.str("name") != "probe" || m.str("arguments", "owner") != owner {
				t.Error("cross-thread MCP call")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			result["content"] = []map[string]string{{"type": "text", "text": "authenticated"}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
	}))
}

func codexProbeMCPResult(m codexMsg) map[string]any {
	switch m.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": m.str("protocolVersion"), "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]string{"name": "shard-probe", "version": "1"},
		}
	case "tools/list":
		return map[string]any{"tools": []any{}}
	}
	return map[string]any{}
}

// Re-exec this test binary as a thread-owned stdio MCP server. Publish
// the PID before replying to initialize, then live until Codex closes us.
func TestCodexShardLiveMCPHelper(t *testing.T) {
	if os.Getenv("WSAGENT_PROBE_MCP") != "1" || os.Getenv("WS_TEST_INHERITED_ENV_SCRUBBED") != "1" {
		t.Skip("stdio helper for TestCodexShardLiveProbe")
	}
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(strings.ToUpper(key), "WS_HOSTED_SESSION") || strings.EqualFold(key, EnvMCPSessionToken) {
			t.Fatal("stdio child inherited a session identity")
		}
	}
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var m codexMsg
		if in.Decode(&m) != nil {
			return
		}
		if len(m.ID) == 0 {
			continue
		}
		if m.Method == "initialize" && os.WriteFile("child.pid", []byte(strconv.Itoa(os.Getpid())), 0600) != nil {
			t.Fatal("cannot publish child PID")
		}
		if out.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": codexProbeMCPResult(m)}) != nil {
			return
		}
	}
}
