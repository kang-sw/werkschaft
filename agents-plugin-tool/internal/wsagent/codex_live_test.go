package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wslive"
)

// This opt-in acceptance uses the installed Codex and its existing login,
// the real Runner and Python holder, and a loopback MCP stand-in. It never
// starts/replaces the shared daemon or edits the user's configuration/auth.
// The ordinary suite uses recorded streams and synthetic holders instead.
func TestCodexInstalledAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_CODEX_LIVE") != "1" {
		t.Skip("set WS_CODEX_LIVE=1 to authorize installed-CLI/provider acceptance")
	}
	command, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	h := newLeadHarness(t)
	// Replace the synthetic harness's daemon environment with this machine's,
	// but keep hook/launcher state away from the owner's shared ws state.
	// This test explicitly exercises the package environment override.
	h.opts.environ = nil
	previousEnviron := environ
	t.Cleanup(func() { environ = previousEnviron })
	environ = func() []string {
		return append(os.Environ(), "WS_CACHE_HOME="+h.opts.Config.CacheHome, "WS_CONFIG_HOME="+h.opts.Config.ConfigHome)
	}
	manager := wsholdertest.New(wsholder.Options{Dir: filepath.Join(h.dir, "holders"), Log: h.log})
	t.Cleanup(manager.Close)
	capture := &codexLiveCapture{Host: manager}
	manager.AddSink(capture)
	h.opts.Holders = capture
	h.opts.Backends[BackendCodex] = BackendRegistration{
		Backend: CodexBackend{Command: command}, Permission: builtinPermission(BackendCodex), Lifecycle: builtinLifecycle(BackendCodex), LeadProfile: LeadProfileCodex,
		PermissionModes: CodexPermissionModes, Catalog: CodexCatalog(),
	}
	h.opts.WSMCP = func(root string) (MCPCommand, error) {
		return MCPCommand{Env: map[string]string{"WS_MCP_PROJECT_ROOT": root}}, nil
	}
	h.opts.LeadManual = func(root, key, backend string) (string, error) {
		return "Adapter acceptance: use only the read-only codex_probe_echo tool when asked. Do not use shell or other tools. Answer plainly.", nil
	}

	var mu sync.Mutex
	calls, stdioChildren := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		token := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
		hello, _, valid := h.runner.ResolveMCPToken(token)
		if !valid {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.NewDecoder(req.Body).Decode(&message) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(message.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any = map[string]any{}
		switch message.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": "2025-03-26", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "ws-adapter-acceptance", "version": "1"},
			}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{
				"name": "codex_probe_echo", "description": "Read-only adapter acceptance echo. No side effects.",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}, "required": []string{"text"}},
				"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false},
			}}}
		case "tools/call":
			var params struct {
				Name      string `json:"name"`
				Arguments struct {
					Text string `json:"text"`
				} `json:"arguments"`
			}
			_ = json.Unmarshal(message.Params, &params)
			if params.Name != "codex_probe_echo" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			children := codexLiveStdioChildren(hello.OwnerPID)
			mu.Lock()
			calls++
			stdioChildren += children
			mu.Unlock()
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "ECHO:" + params.Arguments.Text}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": message.ID, "result": result})
	}))
	defer server.Close()
	codexHome := codexHomeFromEnv(os.Environ())
	if !filepath.IsAbs(codexHome) {
		t.Fatal("unresolved CODEX_HOME")
	}
	started := time.Now()
	h.startAt(server.URL)
	id := h.lead(BackendCodex, LeadOptions{Effort: "low", PermissionMode: "read-only"}).ID
	t.Cleanup(func() { _, _ = h.runner.CloseConversation(id) })

	await := func(what string, done func(State) bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Minute)
		for time.Now().Before(deadline) {
			state := h.state(id)
			if state.Error != "" {
				t.Fatalf("%s: %s\n%s", what, state.Error, h.log.String())
			}
			// The only approval this test may grant is the read-only echo.
			for _, approval := range state.Approvals {
				if approval.Tool != "mcpServer/elicitation/request" || !strings.Contains(string(approval.Input), "codex_probe_echo") {
					t.Fatalf("unexpected live approval: %s", approval.Tool)
				}
				if _, err := h.runner.AnswerApproval(id, approval.ID, true, ""); err != nil {
					t.Fatal(err)
				}
			}
			if done(state) {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s\n%s", what, h.log.String())
	}
	send := func(text string) {
		t.Helper()
		if _, err := h.runner.Send(id, text); err != nil {
			t.Fatal(err)
		}
	}
	finished := func(marker string) func(State) bool {
		return func(state State) bool {
			if !state.Process || state.Status != StatusIdle {
				return false
			}
			return slices.ContainsFunc(ringTexts(h.ring(id), wslive.RingReply), func(text string) bool { return strings.Contains(text, marker) })
		}
	}
	send("Call codex_probe_echo with text CODEX-ADAPTER-OK, then reply with its exact result. No other tool.")
	await("live echo", finished("ECHO:CODEX-ADAPTER-OK"))
	first := h.record(id)
	if first.SessionID == "" || first.HostPID == 0 || first.HolderID == "" {
		t.Fatalf("missing native/holder identity: %+v", h.state(id))
	}
	mu.Lock()
	gotCalls, gotChildren := calls, stdioChildren
	mu.Unlock()
	if gotCalls != 1 || gotChildren != 0 {
		t.Fatalf("echo calls=%d, descendant stdio ws-mcp processes=%d", gotCalls, gotChildren)
	}

	// Exercise the real native compaction lifecycle, not just its schema.
	before := len(h.ring(id))
	h.sendCommand(id, "compact", "")
	await("native compaction", func(state State) bool {
		if state.Status != StatusIdle {
			return false
		}
		for _, entry := range h.ring(id)[before:] {
			if entry.Kind == wslive.RingCompact {
				return true
			}
		}
		return false
	})

	// Verify that the installed paginated thread also supports the full
	// history read used only for a lost-ring reconciliation.
	var process *codexProcess
	h.runner.conv(id).do(func() { process = h.runner.conv(id).proc.(*codexProcess) })
	if _, err := process.TurnRunning(); err != nil {
		t.Fatalf("installed recovery read: %v", err)
	}

	// A stopped process resumes the same persistent thread with a fresh MCP
	// token. Its response and the next turn supply installed-version proof.
	if _, err := h.runner.Stop(id); err != nil {
		t.Fatal(err)
	}
	send("Call codex_probe_echo with text CODEX-RESUME-OK, then reply with its exact result. No other tool.")
	await("live resume", finished("ECHO:CODEX-RESUME-OK"))
	second := h.record(id)
	if second.SessionID != first.SessionID || second.MCPToken == first.MCPToken || second.HolderID == first.HolderID {
		t.Fatal("resume did not preserve thread identity and refresh transport credentials")
	}
	// Neither launch's bearer may show up in what the CLI printed or wrote.
	capture.assertNoTokens(t, codexHome, first.SessionID, started, first.MCPToken, second.MCPToken)
	models, efforts, err := (CodexBackend{}).Choices(context.Background())
	if err != nil || len(models) == 0 || len(efforts) == 0 {
		t.Fatalf("installed model/list choices: %d models %v efforts: %v", len(models), efforts, err)
	}
	t.Logf("installed acceptance: thread retained; create, echo, compact, stop/resume; models=%d efforts=%v; stdio ws-mcp descendants=%d", len(models), efforts, gotChildren)
	if path := os.Getenv("WS_CODEX_LIVE_CAPTURE"); path != "" {
		home, _ := os.UserHomeDir()
		capture.save(t, path, map[string]string{
			home: "/home/user", h.root: "/work/acceptance", h.dir: "/work/ws-state",
			first.WSKey: "fixture-lead-key", first.MCPToken: "fixture-token-1", second.MCPToken: "fixture-token-2",
			server.URL: "http://127.0.0.1:54321",
		})
	}
}

// codexLiveCapture observes the real holder wire, not environment/credentials.
type codexLiveCapture struct {
	*wsholdertest.Host
	mu      sync.Mutex
	lines   []string
	invalid bool
	// raw keeps the unsanitized output of both streams, in memory only, for
	// the credential search. It is never saved or printed.
	raw map[string]*bytes.Buffer
}

func (c *codexLiveCapture) Input(id string, data []byte, eof bool) error {
	c.record(">> ", data)
	return c.Host.Input(id, data, eof)
}

func (c *codexLiveCapture) HolderEvent(_ string, event wsholder.Event) {
	if event.Event != "output" {
		return
	}
	c.mu.Lock()
	if c.raw == nil {
		c.raw = map[string]*bytes.Buffer{}
	}
	if c.raw[event.Stream] == nil {
		c.raw[event.Stream] = &bytes.Buffer{}
	}
	c.raw[event.Stream].Write(event.Data)
	c.mu.Unlock()
	if event.Stream == "stdout" {
		c.record("", event.Data)
	}
}

// assertNoTokens searches the holder's stdout and stderr, and every file under
// home written since the run began, including the thread's rollout.
func (c *codexLiveCapture) assertNoTokens(t *testing.T, home, thread string, since time.Time, tokens ...string) {
	t.Helper()
	search := func(where string, data []byte) {
		for i, token := range tokens {
			if token == "" {
				t.Fatalf("launch %d has no token to search for", i+1)
			}
			if bytes.Contains(data, []byte(token)) {
				t.Errorf("%s holds the session token of launch %d", where, i+1)
			}
		}
	}
	c.mu.Lock()
	for stream, data := range c.raw {
		search(stream, data.Bytes())
	}
	if c.raw["stdout"] == nil {
		t.Error("no captured stdout to search")
	}
	c.mu.Unlock()
	// The home may be a symlink, which WalkDir would not enter.
	root, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	rollouts := 0
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) || err == nil && info.ModTime().Before(since) {
			return nil
		}
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if strings.HasSuffix(path, ".jsonl") && strings.Contains(path, thread) {
			rollouts++
		}
		search(path, data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if rollouts == 0 {
		t.Error("the thread's rollout was not searched")
	}
}

// Strip thread credentials before buffering either direction. Never keep
// an undecodable fragment or include it in a test failure.
func (c *codexLiveCapture) record(prefix string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		clean, err := sanitizeCodexCapture(prefix + line)
		if err != nil {
			c.invalid = true
			continue
		}
		c.lines = append(c.lines, strings.TrimSuffix(clean, "\n"))
	}
}

func (c *codexLiveCapture) save(t *testing.T, path string, replacements map[string]string) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.invalid {
		t.Fatal("invalid Codex frame, refusing to save capture")
	}
	text := strings.Join(c.lines, "\n") + "\n"
	for from, to := range replacements {
		if from != "" {
			text = strings.ReplaceAll(text, from, to)
		}
	}
	// macOS may report the canonical /private spelling of a temp cwd.
	text = strings.ReplaceAll(text, "/private/work/", "/work/")
	text, err := sanitizeCodexCapture(text)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Keep protocol structure and opaque conversation ids, not account state or
// machine identity. The substituted account/limit values are deliberately
// synthetic; they are not evidence of the recording account's subscription.
func sanitizeCodexCapture(text string) (string, error) {
	var out strings.Builder
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		prefix := ""
		if strings.HasPrefix(line, ">> ") {
			prefix, line = ">> ", strings.TrimPrefix(line, ">> ")
		}
		var message map[string]any
		if err := json.Unmarshal([]byte(line), &message); err != nil {
			return "", err
		}
		if message["method"] == "remoteControl/status/changed" {
			if params, ok := message["params"].(map[string]any); ok {
				message["params"] = map[string]any{"status": params["status"]}
			}
		}
		sanitizeCodexCaptureValue(message)
		raw, err := json.Marshal(message)
		if err != nil {
			return "", err
		}
		out.WriteString(prefix)
		out.Write(raw)
		out.WriteByte('\n')
	}
	return out.String(), nil
}

// Account for dotted config overrides and diagnostic strings containing
// serialized headers as well as the ordinary nested JSON representation.
var codexCaptureHeader = regexp.MustCompile(`(?i)(^|\.)(http[_-]?headers|authorization)(\.|$)`)
var codexCaptureCredential = regexp.MustCompile(`(?i)\bbearer\s+|\b(http[_-]?headers|authorization)["']?\s*[:=]`)

func sanitizeCodexCaptureValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		for key, child := range value {
			if codexCaptureHeader.MatchString(key) || codexCaptureCredential.MatchString(key) {
				delete(value, key)
				continue
			}
			normalized := strings.ToLower(strings.ReplaceAll(key, "_", ""))
			switch normalized {
			case "cwd", "hostname", "accountid", "email", "installationid", "environmentid", "projectid",
				"codexhome", "runtimeworkspaceroots", "sourcepath", "path", "gitinfo", "instructionsources",
				"credits", "individuallimit", "spendcontrolreached", "ratelimitreachedtype", "availableaccessprograms":
				delete(value, key)
			case "plantype":
				value[key] = "synthetic-plan"
			case "authmode":
				value[key] = "synthetic-auth"
			case "usedpercent":
				value[key] = float64(42)
			case "resetsat":
				value[key] = float64(2_000_000_000)
			case "balance":
				value[key] = "<redacted>"
			case "useragent":
				value[key] = "synthetic-agent"
			default:
				value[key] = sanitizeCodexCaptureValue(child)
			}
		}
	case []any:
		for i, child := range value {
			value[i] = sanitizeCodexCaptureValue(child)
		}
	case string:
		if codexCaptureCredential.MatchString(value) {
			return "<redacted>"
		}
	}
	return value
}

// Count the actual Codex process's descendant stdio ws-mcp launchers, not
// unrelated shared-daemon sessions. A negative result fails acceptance.
func codexLiveStdioChildren(pid int) int {
	raw, err := exec.Command("ps", "-axo", "pid=,ppid=,command=").Output()
	if err != nil || pid <= 0 {
		return -1
	}
	type process struct {
		pid, parent int
		command     string
	}
	var processes []process
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		child, _ := strconv.Atoi(fields[0])
		parent, _ := strconv.Atoi(fields[1])
		processes = append(processes, process{child, parent, strings.Join(fields[2:], " ")})
	}
	descendants := map[int]bool{pid: true}
	for changed := true; changed; {
		changed = false
		for _, process := range processes {
			if descendants[process.parent] && !descendants[process.pid] {
				descendants[process.pid], changed = true, true
			}
		}
	}
	count := 0
	for _, process := range processes {
		if process.pid != pid && descendants[process.pid] && strings.Contains(process.command, "ws-mcp") && strings.Contains(process.command, "--stdio") {
			count++
		}
	}
	return count
}
