package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/codexshard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsholdertest"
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

// The opt-in live regression check of the dedicated static header carrier.
// The installed CLI talks only to loopback stand-ins: an MCP server and a
// Responses API provider, under an isolated CODEX_HOME with invented
// credentials. No login, account or provider spend.
func TestCodexDedicatedStaticHeadersLiveProbe(t *testing.T) {
	if testing.Short() || os.Getenv("CODEX_SHARD_LIVE") != "1" {
		t.Skip("requires owner supervision and CODEX_SHARD_LIVE=1")
	}
	if runtime.GOOS == "windows" {
		t.Skip("the capture wrapper is a POSIX shell script")
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	command, pre, err := harnessCommand("", "codex")
	if err != nil || !filepath.IsAbs(command) || len(pre) != 0 {
		t.Fatal("installed Codex CLI unavailable")
	}
	probeHome := wstestutil.CanonicalTempDir(t)
	versionEnv := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + probeHome, "CODEX_HOME=" + probeHome}
	version := strings.TrimSpace(probeCodexShardVersion(ctx, []string{command}, versionEnv, probeHome))
	if !codexShardVersionOK(version) {
		t.Fatalf("probe requires verifiable codex-cli >= %s, got %q", codexShardMinimum, version)
	}
	t.Logf("installed CLI: %q at %s", version, command)

	var tokens []string
	for _, level := range []string{"", "debug", "trace"} {
		t.Run("RUST_LOG="+level, func(t *testing.T) {
			probe := newCodexHeaderProbe(t, command, level, &tokens)
			thread := probe.run("start", "")
			if got := probe.run("resume", thread); got != thread {
				t.Fatal("thread/resume did not keep the thread identity")
			}
		})
		if t.Failed() {
			t.FailNow()
		}
	}
}

// codexHeaderProbe is one log level's isolated home and loopback stand-ins.
type codexHeaderProbe struct {
	t                                    *testing.T
	command, level                       string
	home, userHome, cwd, capture, holder string
	tokens                               *[]string

	mu          sync.Mutex
	token       string
	authorized  int
	rejected    int
	modelCalls  int
	modelBodies bytes.Buffer
	mcpURL      string
}

const codexHeaderProbeReply = "synthetic-probe-reply"

func newCodexHeaderProbe(t *testing.T, command, level string, tokens *[]string) *codexHeaderProbe {
	t.Helper()
	p := &codexHeaderProbe{
		t: t, command: command, level: level, tokens: tokens,
		home: wstestutil.CanonicalTempDir(t), userHome: wstestutil.CanonicalTempDir(t),
		cwd: wstestutil.CanonicalTempDir(t), capture: wstestutil.CanonicalTempDir(t),
		holder: wstestutil.CanonicalTempDir(t),
	}
	mcp := httptest.NewServer(http.HandlerFunc(p.serveMCP))
	t.Cleanup(mcp.Close)
	p.mcpURL = mcp.URL + "/mcp"
	model := httptest.NewServer(http.HandlerFunc(p.serveModel))
	t.Cleanup(model.Close)
	config := fmt.Sprintf(`model = "synthetic-model"
model_provider = "probe"
check_for_update_on_startup = false

[model_providers.probe]
name = "probe"
base_url = "%s/v1"
env_key = "PROBE_API_KEY"
wire_api = "responses"
request_max_retries = 0
stream_max_retries = 0

[features]
apps = false
plugins = false

[analytics]
enabled = false
`, model.URL)
	if err := os.WriteFile(filepath.Join(p.home, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *codexHeaderProbe) serveMCP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	ok := len(r.Header.Values("Authorization")) == 1 && r.Header.Get("Authorization") == "Bearer "+p.token
	if ok {
		p.authorized++
	} else {
		p.rejected++
	}
	p.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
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
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": codexProbeMCPResult(m)})
}

// serveModel answers every Responses request with one assistant message.
func (p *codexHeaderProbe) serveModel(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	responses := r.Method == http.MethodPost && r.URL.Path == "/v1/responses"
	p.mu.Lock()
	_ = r.Header.Write(&p.modelBodies)
	p.modelBodies.Write(body)
	if responses {
		p.modelCalls++
	}
	p.mu.Unlock()
	if !responses {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": "resp-probe"}},
		{"type": "response.output_item.done", "item": map[string]any{
			"type": "message", "role": "assistant", "id": "msg-probe",
			"content": []map[string]string{{"type": "output_text", "text": codexHeaderProbeReply}},
		}},
		{"type": "response.completed", "response": map[string]any{"id": "resp-probe", "usage": map[string]any{
			"input_tokens": 1, "output_tokens": 1, "total_tokens": 2,
		}}},
	} {
		raw, _ := json.Marshal(event)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
	}
}

// run launches one dedicated process with a fresh token, completes a turn on
// a new or resumed thread, closes it and searches everything it left.
func (p *codexHeaderProbe) run(name, session string) string {
	t := p.t
	t.Helper()
	token := newMCPToken()
	if token == "" || slices.Contains(*p.tokens, token) {
		t.Fatal("could not create a distinct probe token")
	}
	*p.tokens = append(*p.tokens, token)
	p.mu.Lock()
	p.token, p.authorized, p.modelCalls = token, 0, 0
	p.mu.Unlock()

	// The wrapper is the launched child: it records the environment it was
	// given and copies the CLI's complete stdout and stderr.
	stdout := filepath.Join(p.capture, name+".stdout")
	stderr := filepath.Join(p.capture, name+".stderr")
	childEnv := filepath.Join(p.capture, name+".env")
	wrapper := filepath.Join(p.capture, name+".sh")
	script := fmt.Sprintf("#!/bin/sh\n"+
		"if [ \"$1\" = --version ]; then exec '%[1]s' --version; fi\n"+
		"env > '%[2]s'\n"+
		"'%[1]s' \"$@\" 2>'%[3]s' | tee '%[4]s'\n", p.command, childEnv, stderr, stdout)
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	manager := wsholdertest.New(wsholder.Options{Dir: filepath.Join(p.holder, name), Log: io.Discard})
	defer manager.Close()
	table := &holderTable{}
	manager.AddSink(table)
	var diagnostics bytes.Buffer
	env := []string{"PATH=" + os.Getenv("PATH"), "PROBE_API_KEY=synthetic-dummy-key"}
	for _, key := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "TMPDIR"} {
		env = append(env, key+"="+p.userHome)
	}
	if p.level != "" {
		env = append(env, "RUST_LOG="+p.level)
	}
	var launched []string
	spec := StartSpec{
		Root: p.cwd, Cwd: p.cwd, Dir: t.TempDir(), Env: env, AccountConfigDir: p.home,
		SessionID: session, Model: "synthetic-model", PermissionLevel: PermissionReadOnly,
		Holder: &holderChild{
			host: manager, table: table,
			shardVersions: &shardVersionCache{}, shardLog: &diagnostics,
		},
		MCPSession: &MCPSession{URL: p.mcpURL, Token: token, Started: func(env []string, _ int) {
			launched = slices.Clone(env)
		}},
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	process, err := (CodexBackend{Command: wrapper}).Start(ctx, spec)
	if err != nil {
		t.Fatalf("%s: start: %s; MCP %s", name, p.redact(err.Error()), p.counts())
	}
	closed := false
	defer func() {
		if !closed {
			_ = process.Close()
		}
	}()
	codex := process.(*codexProcess)
	if !codex.staticMCPHeaders {
		t.Fatalf("%s: launch did not select static headers: %s", name, p.redact(diagnostics.String()))
	}
	thread := codex.m.session()
	if thread == "" {
		t.Fatalf("%s: no thread opened", name)
	}
	if err := process.Send("Reply with one short line."); err != nil {
		t.Fatalf("%s: turn/start: %s", name, p.redact(err.Error()))
	}
	var notices []string
	for done := false; !done; {
		select {
		case event, ok := <-process.Events():
			if !ok {
				t.Fatalf("%s: process ended before the turn: %q", name, notices)
			}
			if event.Fatal != nil {
				t.Fatalf("%s: fatal: %s", name, p.redact(event.Fatal.Error()))
			}
			if event.Alert != nil {
				t.Fatalf("%s: turn failed: %s", name, p.redact(fmt.Sprintf("%+v", *event.Alert)))
			}
			if event.CommandError != "" || event.Notice != "" {
				notices = append(notices, p.redact(event.CommandError+event.Notice))
			}
			done = event.TurnEnd
		case <-ctx.Done():
			t.Fatalf("%s: no turn end: %q", name, notices)
		}
	}
	closed = true
	if err := process.Close(); err != nil {
		t.Fatalf("%s: close: %s", name, p.redact(err.Error()))
	}

	p.mu.Lock()
	authorized, rejected, modelCalls := p.authorized, p.rejected, p.modelCalls
	modelBodies := bytes.Clone(p.modelBodies.Bytes())
	p.mu.Unlock()
	if authorized == 0 || rejected != 0 || modelCalls == 0 {
		t.Fatalf("%s: MCP authorized=%d rejected=%d, model calls=%d", name, authorized, rejected, modelCalls)
	}

	read := func(path string) []byte {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	output, errorOutput, osEnv := read(stdout), read(stderr), read(childEnv)
	t.Logf("%s RUST_LOG=%q: stdout=%d bytes, stderr=%d bytes, MCP requests=%d, model calls=%d",
		name, p.level, len(output), len(errorOutput), authorized, modelCalls)
	for what, data := range map[string][]byte{"OS environment": osEnv, "spawn environment": []byte(strings.Join(launched, "\n"))} {
		if len(data) == 0 || bytes.Contains(data, []byte(EnvMCPSessionToken)) {
			t.Fatalf("%s: child %s is empty or names %s", name, what, EnvMCPSessionToken)
		}
		p.assertNoToken(name+" "+what, data)
	}
	if len(output) == 0 || p.level != "" && len(errorOutput) == 0 {
		t.Fatalf("%s: no captured output to search", name)
	}
	p.assertNoToken(name+" stdout", output)
	p.assertNoToken(name+" stderr", errorOutput)
	p.assertNoToken(name+" daemon diagnostics", diagnostics.Bytes())
	p.assertNoToken(name+" model requests", modelBodies)

	files, size, rollouts := 0, 0, 0
	for _, root := range []string{p.home, p.userHome, p.cwd} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files++
			size += len(data)
			if strings.HasSuffix(path, ".jsonl") && strings.Contains(path, thread) && bytes.Contains(data, []byte(codexHeaderProbeReply)) {
				rollouts++
			}
			p.assertNoToken(path, data)
			p.assertNoToken("a file name", []byte(path))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if rollouts == 0 {
		t.Fatalf("%s: no rollout holds the turn's reply", name)
	}
	t.Logf("%s RUST_LOG=%q: searched %d files, %d bytes, %d rollout(s); 0 token matches", name, p.level, files, size, rollouts)
	return thread
}

func (p *codexHeaderProbe) counts() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return fmt.Sprintf("authorized=%d rejected=%d model=%d", p.authorized, p.rejected, p.modelCalls)
}

func (p *codexHeaderProbe) redact(text string) string {
	for _, token := range *p.tokens {
		text = strings.ReplaceAll(text, token, "<token>")
	}
	return text
}

// assertNoToken stops the probe on any token of this run, or any 16-character
// piece of one. It never prints what it found.
func (p *codexHeaderProbe) assertNoToken(where string, data []byte) {
	p.t.Helper()
	const piece = 16
	for i, token := range *p.tokens {
		for start := 0; start+piece <= len(token); start++ {
			if bytes.Contains(data, []byte(token[start:start+piece])) {
				p.t.Fatalf("session token %d found in %s", i, p.redact(where))
			}
		}
	}
}
