package wsagent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const (
	pirpcStandinLogEnv       = "WSAGENT_PIRPC_STANDIN_LOG"
	pirpcStandinHoldEnv      = "WSAGENT_PIRPC_HOLD_TURN"
	pirpcStandinModelsErrEnv = "WSAGENT_PIRPC_MODELS_ERR"
	pirpcStandinHangProbeEnv = "WSAGENT_PIRPC_HANG_PROBE"
	// pirpcStandinProbeGateEnv blocks get_available_models until the test
	// acknowledges the entered handshake on this TCP address.
	pirpcStandinProbeGateEnv = "WSAGENT_PIRPC_PROBE_GATE"
	// pirpcStandinProbeReturnEnv reports that both probe responses were sent,
	// then holds the process alive until the probe kills it after reading them.
	pirpcStandinProbeReturnEnv = "WSAGENT_PIRPC_PROBE_RETURN"
	// pirpcStandinNewSessionEnv picks how the stand-in answers new_session:
	// "" succeeds, "fail" answers success:false, "cancel" answers
	// cancelled:true, "exit" dies, "hang" never answers.
	pirpcStandinNewSessionEnv = "WSAGENT_PIRPC_NEW_SESSION"
)

// pirpcStandin serves strict JSONL without an external Pi.
func pirpcStandin(logPath string) {
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(2)
	}
	defer f.Close()
	logEnc := json.NewEncoder(f)
	outEnc := json.NewEncoder(os.Stdout)

	args := piFixtureArgs("--stdio")
	cwd, err := os.Getwd()
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 16<<20+1)
	var open piFixtureOpen
	if err != nil || len(args) != 1 || !sc.Scan() || json.Unmarshal(sc.Bytes(), &open) != nil ||
		!open.valid(os.Getenv("PI_CODING_AGENT_DIR")) ||
		wstestutil.CanonicalPath(open.Cwd) != wstestutil.CanonicalPath(cwd) {
		os.Exit(2)
	}
	_ = logEnc.Encode(pirpcLogRecord{Kind: "boot", Argv: args, Flags: open.flags(), Env: piFixtureEnv(), Cwd: cwd})

	var (
		streaming  bool
		compacting bool
		modelID    = "claude-3.7-sonnet"
		provider   = "openrouter/anthropic"
		thinking   = "medium"
		sessionID  = "pi-sess-001"
	)
	holdTurn := os.Getenv(pirpcStandinHoldEnv) == "1"
	probeGate := strings.TrimSpace(os.Getenv(pirpcStandinProbeGateEnv))
	probeReturn := strings.TrimSpace(os.Getenv(pirpcStandinProbeReturnEnv))
	repliedModels, repliedThinking := false, false
	holdProbeReturn := func() {
		if probeReturn == "" || !repliedModels || !repliedThinking {
			return
		}
		conn, err := net.Dial("tcp", probeReturn)
		if err != nil {
			os.Exit(2)
		}
		if _, err := conn.Write([]byte("returned\n")); err != nil {
			conn.Close()
			os.Exit(2)
		}
		var buf [1]byte
		_, _ = conn.Read(buf[:])
		conn.Close()
		os.Exit(0)
	}

	replyOK := func(id, cmd string, data any) {
		_ = outEnc.Encode(map[string]any{
			"id":      id,
			"type":    "response",
			"command": cmd,
			"success": true,
			"data":    data,
		})
	}
	emit := func(v any) {
		_ = outEnc.Encode(v)
	}

	for sc.Scan() {
		raw := sc.Bytes()
		var req struct {
			ID                 string `json:"id"`
			Type               string `json:"type"`
			Message            string `json:"message"`
			Provider           string `json:"provider"`
			ModelID            string `json:"modelId"`
			Level              string `json:"level"`
			CustomInstructions string `json:"customInstructions"`
			Cancelled          bool   `json:"cancelled"`
		}
		if json.Unmarshal(raw, &req) != nil || req.Type == "open" || req.Type == "" {
			os.Exit(2)
		}
		_ = logEnc.Encode(map[string]any{"kind": "in", "raw": json.RawMessage(raw)})
		switch req.Type {
		case "get_state":
			replyOK(req.ID, "get_state", map[string]any{
				"sessionId":             sessionID,
				"wsManagedCompaction":   open.WSManagedCompaction,
				"autoCompactionEnabled": !open.WSManagedCompaction,
				"sessionFile":           "/tmp/pi-sess-001.jsonl",
				"isStreaming":           streaming,
				"isCompacting":          compacting,
				"thinkingLevel":         thinking,
				"model": map[string]any{
					"provider":      provider,
					"id":            modelID,
					"contextWindow": 200000,
				},
			})
		case "get_available_models":
			if probeGate != "" {
				conn, err := net.Dial("tcp", probeGate)
				if err != nil {
					os.Exit(2)
				}
				if _, err := conn.Write([]byte("entered\n")); err != nil {
					conn.Close()
					os.Exit(2)
				}
				var buf [1]byte
				if _, err := conn.Read(buf[:]); err != nil {
					conn.Close()
					os.Exit(2)
				}
				conn.Close()
			}
			if os.Getenv(pirpcStandinHangProbeEnv) == "1" {
				if err := os.WriteFile(logPath+".waiting", nil, 0o600); err != nil {
					os.Exit(2)
				}
				piFixtureHang()
				continue
			}
			if failMode := os.Getenv(pirpcStandinModelsErrEnv); failMode != "" {
				errMsg := failMode
				if failMode == "EMPTY" {
					errMsg = ""
				}
				_ = outEnc.Encode(map[string]any{
					"id":      req.ID,
					"type":    "response",
					"command": "get_available_models",
					"success": false,
					"error":   errMsg,
				})
				continue
			}
			replyOK(req.ID, "get_available_models", map[string]any{
				"models": []map[string]any{
					{"provider": "openrouter", "id": "anthropic/claude-3.7-sonnet", "name": "Claude 3.7 Sonnet", "reasoning": true, "contextWindow": 200000},
					{"provider": "openai", "id": "gpt-5", "name": "GPT-5", "reasoning": true, "contextWindow": 256000},
				},
			})
			repliedModels = true
			holdProbeReturn()
		case "get_available_thinking_levels":
			replyOK(req.ID, "get_available_thinking_levels", map[string]any{
				"levels": []string{"off", "low", "medium", "high", "xhigh"},
			})
			repliedThinking = true
			holdProbeReturn()
		case "get_session_stats":
			replyOK(req.ID, "get_session_stats", map[string]any{
				"sessionId": sessionID,
				"tokens": map[string]any{
					"input": 1000, "output": 250, "cacheRead": 400, "cacheWrite": 100, "total": 1750,
				},
				"cost": 0.042,
				"contextUsage": map[string]any{
					"tokens": 1750, "contextWindow": 200000, "percent": 0.875,
				},
			})
		case "set_model":
			provider, modelID = req.Provider, req.ModelID
			replyOK(req.ID, "set_model", map[string]any{"provider": provider, "id": modelID})
		case "set_thinking_level":
			thinking = req.Level
			replyOK(req.ID, "set_thinking_level", map[string]any{"level": thinking})
		case "prompt":
			streaming = true
			replyOK(req.ID, "prompt", nil)
			emit(map[string]any{"type": "agent_start"})
			emit(map[string]any{"type": "turn_start"})
			emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "user", "content": req.Message}})
			emit(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "content": []any{}}})
			emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "delta": "Hello "}})
			emit(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "delta": "world"}})
			emit(map[string]any{"type": "tool_execution_start", "toolCallId": "tc-1", "toolName": "mcp__ws__git_status", "args": map[string]any{"format": "text"}})
			emit(map[string]any{"type": "tool_execution_end", "toolCallId": "tc-1", "toolName": "mcp__ws__git_status", "result": map[string]any{"content": []map[string]any{{"type": "text", "text": "clean"}}}, "isError": false})
			// Emit 429 and 529 provider_response bridge notifications plus a dialog prompt.
			emit(map[string]any{
				"type":       "extension_ui_request",
				"id":         "ui-notify-429",
				"method":     "notify",
				"notifyType": "warning",
				"message":    `{"ws_pi_event":"provider_response","status":429,"retry_after":"12","provider":"openrouter","model":"anthropic/claude-3.7-sonnet"}`,
			})
			emit(map[string]any{
				"type":       "extension_ui_request",
				"id":         "ui-notify-529",
				"method":     "notify",
				"notifyType": "warning",
				"message":    `{"ws_pi_event":"provider_response","status":529,"provider":"anthropic","model":"claude-sonnet-4-6"}`,
			})
			emit(map[string]any{
				"type":   "extension_ui_request",
				"id":     "ui-confirm-1",
				"method": "confirm",
				"title":  "Proceed?",
			})
			if !holdTurn {
				emit(map[string]any{
					"type": "message_end",
					"message": map[string]any{
						"role":    "assistant",
						"content": []map[string]any{{"type": "text", "text": "Hello world"}},
						"usage": map[string]any{
							"input": 1000, "output": 250, "cacheRead": 400, "cacheWrite": 100, "totalTokens": 1750,
							"cost": map[string]any{"total": 0.042},
						},
					},
				})
				emit(map[string]any{"type": "turn_end"})
				emit(map[string]any{"type": "agent_end", "messages": []any{}})
				streaming = false
				emit(map[string]any{"type": "agent_settled", "aborted": false})
			}
		case "follow_up":
			replyOK(req.ID, "follow_up", nil)
		case "steer":
			replyOK(req.ID, "steer", nil)
		case "clear_queue":
			replyOK(req.ID, "clear_queue", nil)
		case "abort":
			replyOK(req.ID, "abort", nil)
			if streaming {
				streaming = false
				emit(map[string]any{"type": "agent_settled", "aborted": true})
			}
		case "compact":
			compacting = true
			emit(map[string]any{"type": "compaction_start", "reason": "manual"})
			compacting = false
			emit(map[string]any{"type": "compaction_end", "reason": "manual", "aborted": false})
			replyOK(req.ID, "compact", map[string]any{"tokensBefore": 1750})
		case "new_session":
			switch os.Getenv(pirpcStandinNewSessionEnv) {
			case "fail":
				_ = outEnc.Encode(map[string]any{
					"id": req.ID, "type": "response", "command": "new_session",
					"success": false, "error": "new_session refused",
				})
			case "cancel":
				replyOK(req.ID, "new_session", map[string]any{"cancelled": true})
			case "exit":
				os.Exit(0)
			case "hang":
				continue // No response. Keep reading until the parent closes stdin.
			default:
				sessionID += "+"
				replyOK(req.ID, "new_session", map[string]any{"cancelled": false})
			}
		case "extension_ui_response":
			// Logged above; no reply needed.
		}
	}
}

func TestPiRPCLaunchArgsEnvAndPrivateOpen(t *testing.T) {
	t.Parallel()
	const bridgePath = "builtin:ws-bridge"
	wwArgs := pirpcArgs(StartSpec{
		Dir:             "/tmp/sess",
		Model:           "openrouter/anthropic/claude-3.7-sonnet",
		Effort:          "high",
		ExecCutover:     true,
		PermissionLevel: PermissionWorkdirWrite,
		Instructions:    "lead-instructions.md",
		SystemPrompt:    "extra prompt",
	}, bridgePath)
	for _, want := range []string{"--mode", "rpc", "-ne", "-e", "builtin:mcp", bridgePath, "-ns", "-np", "--no-themes", "-na", "-nc", "--exclude-tools", "bash", "--model", "openrouter/anthropic/claude-3.7-sonnet", "--thinking", "high"} {
		if !slices.Contains(wwArgs, want) {
			t.Errorf("workspace-write args missing %q: %v", want, wwArgs)
		}
	}
	if slices.Contains(wwArgs, "-nt") || slices.Contains(wwArgs, "--no-tools") || slices.Contains(wwArgs, "-nbt") {
		t.Errorf("workspace-write args must not pass -nt or -nbt: %v", wwArgs)
	}
	// Verify `-e builtin:mcp` precedes `-e <bridgePath>`.
	idxBuiltin, idxBridge := slices.Index(wwArgs, "builtin:mcp"), slices.Index(wwArgs, bridgePath)
	if idxBuiltin < 0 || idxBridge < 0 || idxBuiltin >= idxBridge {
		t.Errorf("builtin:mcp must precede bridgePath in argv: %v", wwArgs)
	}

	roArgs := pirpcArgs(StartSpec{
		Dir:             "/tmp/sess",
		ExecCutover:     true,
		PermissionLevel: PermissionReadOnly,
	}, bridgePath)
	if !slices.Contains(roArgs, "-nbt") {
		t.Errorf("read-only cutover args missing -nbt: %v", roArgs)
	}
	if slices.Contains(roArgs, "--exclude-tools") || slices.Contains(roArgs, "-nt") {
		t.Errorf("read-only cutover args must not pass --exclude-tools or -nt: %v", roArgs)
	}

	// Non-cutover read-only sessions must still pass -nbt so Pi builtin write/bash tools stay disabled.
	roNoCutoverArgs := pirpcArgs(StartSpec{
		Dir:             "/tmp/sess",
		ExecCutover:     false,
		PermissionLevel: PermissionReadOnly,
	}, bridgePath)
	if !slices.Contains(roNoCutoverArgs, "-nbt") || slices.Contains(roNoCutoverArgs, "--exclude-tools") || slices.Contains(roNoCutoverArgs, "-nt") {
		t.Errorf("read-only non-cutover args must pass -nbt without --exclude-tools/-nt: %v", roNoCutoverArgs)
	}

	// Non-cutover workdir-write sessions do not disable builtins.
	wwNoCutoverArgs := pirpcArgs(StartSpec{
		Dir:             "/tmp/sess",
		ExecCutover:     false,
		PermissionLevel: PermissionWorkdirWrite,
	}, bridgePath)
	if slices.Contains(wwNoCutoverArgs, "-nbt") || slices.Contains(wwNoCutoverArgs, "--exclude-tools") || slices.Contains(wwNoCutoverArgs, "-nt") {
		t.Errorf("workdir-write non-cutover args must not pass -nbt/--exclude-tools/-nt: %v", wwNoCutoverArgs)
	}

	// Ephemeral sessions always pass -nbt regardless of ExecCutover or PermissionLevel.
	for _, tc := range []struct {
		name string
		spec StartSpec
	}{
		{"ro-cutover", StartSpec{Ephemeral: true, ExecCutover: true, PermissionLevel: PermissionReadOnly}},
		{"ro-non-cutover", StartSpec{Ephemeral: true, ExecCutover: false, PermissionLevel: PermissionReadOnly}},
		{"ww-non-cutover", StartSpec{Ephemeral: true, ExecCutover: false, PermissionLevel: PermissionWorkdirWrite}},
	} {
		ephArgs := pirpcArgs(tc.spec, bridgePath)
		if !slices.Contains(ephArgs, "--no-session") || !slices.Contains(ephArgs, "-nbt") ||
			slices.Contains(ephArgs, bridgePath) || slices.Contains(ephArgs, "builtin:mcp") ||
			slices.Contains(ephArgs, "--exclude-tools") || slices.Contains(ephArgs, "-nt") {
			t.Errorf("ephemeral (%s) args = %v, want --no-session and -nbt without extensions/--exclude-tools/-nt", tc.name, ephArgs)
		}
	}

	// The SDK receives authenticated credentials only through private stdin.
	slotDir := filepath.Join(t.TempDir(), "pi-slot-work")
	spec := StartSpec{
		AccountConfigDir: slotDir,
		MCPSession:       &MCPSession{URL: "http://127.0.0.1:4321/mcp/session", Token: "tok-secret-123"},
		Env: []string{
			"PATH=/usr/bin",
			"CLAUDECODE=1",
			"CODEX_HOME=/old/codex",
			"PI_OFFLINE=1",
			"PI_CODING_AGENT_DIR=/old/pi",
			"ORCA_FOO=1",
			"WS_PI_BAR=1",
			"WS_MAILBOX=leaked",
			"WS_HOSTED_SESSION=leaked",
			"WS_HOSTED_SESSION_KEY=leaked", "WS_HOSTED_SESSION_ROW=leaked",
			"WS_MCP_SESSION_URL=leaked", "ws_mcp_session_token=leaked",
			"NODE_OPTIONS=leaked", "ELECTRON_RUN_AS_NODE=1",
		},
	}
	cwd := t.TempDir()
	data, err := pirpcOpenLine(spec, cwd)
	var open piFixtureOpen
	if err != nil || json.Unmarshal(data, &open) != nil || !open.valid(slotDir) ||
		open.Cwd != cwd || open.MCP == nil || open.MCP.URL != spec.MCPSession.URL ||
		open.MCP.Token != spec.MCPSession.Token || !slices.Equal(open.Args, pirpcArgs(spec, bridgePath)) {
		t.Fatal("authenticated private open did not match the session")
	}
	env := (wspiruntime.RuntimeStatus{}).Env(pirpcEnv(spec))
	envMap := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		envMap[strings.ToUpper(k)] = v
	}
	if envMap["PI_SKIP_VERSION_CHECK"] != "1" || envMap["PI_TELEMETRY"] != "0" {
		t.Error("missing Pi hygiene env")
	}
	if envMap["PI_CODING_AGENT_DIR"] != filepath.Clean(slotDir) {
		t.Errorf("PI_CODING_AGENT_DIR = %q, want %q", envMap["PI_CODING_AGENT_DIR"], filepath.Clean(slotDir))
	}
	for _, forbidden := range []string{EnvMCPSessionURL, EnvMCPSessionToken, "PI_OFFLINE", "CLAUDECODE", "CODEX_HOME", "ORCA_FOO", "WS_PI_BAR", "WS_MAILBOX", EnvHostedSession, EnvHostedSessionKey, EnvHostedSessionRow, "NODE_OPTIONS", "ELECTRON_RUN_AS_NODE"} {
		if _, ok := envMap[forbidden]; ok {
			t.Errorf("forbidden env var leaked into child env: %s", forbidden)
		}
	}
}

func TestPiRPCProtocolRoundTripAndControls(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "standin.jsonl")
	slotDir := filepath.Join(t.TempDir(), "pi-slot")
	cacheDir := t.TempDir()
	mgr := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: cacheDir})

	b := PiRPCBackend{
		Runtime: mgr,
		Command: exe,
	}
	proc, err := b.Start(context.Background(), StartSpec{
		Root:             t.TempDir(),
		Dir:              t.TempDir(),
		AccountConfigDir: slotDir,
		ExecCutover:      true,
		PermissionLevel:  PermissionWorkdirWrite,
		MCPSession:       &MCPSession{URL: "http://127.0.0.1:4567/mcp", Token: "tok-roundtrip"},
		Env:              append(os.Environ(), pirpcStandinLogEnv+"="+logPath),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer proc.Close()

	pp := proc.(*pirpcProcess)
	controls := pp.processControls()
	if controls.steer == nil || controls.reports == nil || controls.commands == nil || controls.turns == nil {
		t.Fatalf("worker controls missing expected capabilities: %+v", controls)
	}
	if controls.mode != nil {
		t.Fatal("pi-rpc must not expose modeSetter (lead permission switches restart process)")
	}

	var (
		mu       sync.Mutex
		events   []Event
		settled  = make(chan struct{}, 4)
		gotStats = make(chan struct{}, 4)
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range proc.Events() {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
			if ev.TurnEnd {
				select {
				case settled <- struct{}{}:
				default:
				}
			}
			if ev.FinalUsage {
				select {
				case gotStats <- struct{}{}:
				default:
				}
			}
		}
	}()

	// Prompt -> streaming deltas -> tool call -> 429/529 warnings -> agent_settled -> auto get_session_stats.
	if err := proc.Send("say hello"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	wstestutil.WaitSignal(t, "agent_settled", settled)
	wstestutil.WaitSignal(t, "post-settlement get_session_stats", gotStats)

	// Control RPC round-trips.
	if err := pp.SetModel("openrouter/anthropic/claude-3.7-sonnet"); err != nil {
		t.Fatalf("SetModel nested: %v", err)
	}
	if err := pp.SetModel("no-slash-invalid"); err == nil {
		t.Fatal("SetModel without provider/modelId slash should fail")
	}
	if err := pp.SetEffort("xhigh"); err != nil {
		t.Fatalf("SetEffort: %v", err)
	}
	if err := pp.Steer("stay focused"); err != nil {
		t.Fatalf("Steer: %v", err)
	}
	if err := pp.ClearSteered(); err != nil {
		t.Fatalf("ClearSteered: %v", err)
	}
	if err := pp.RunCommand(wsinbox.Command{Name: "compact", Args: "preserve decisions"}); err != nil {
		t.Fatalf("RunCommand compact: %v", err)
	}
	running, err := pp.TurnRunning()
	if err != nil || running {
		t.Fatalf("TurnRunning = (%v, %v), want (false, nil)", running, err)
	}
	if _, err := pp.SessionStats(context.Background()); err != nil {
		t.Fatalf("SessionStats: %v", err)
	}
	models, err := pp.AvailableModels(context.Background())
	if err != nil || len(models) != 2 || models[0].ID != "openrouter/anthropic/claude-3.7-sonnet" {
		t.Fatalf("AvailableModels = (%+v, %v)", models, err)
	}
	levels, err := pp.AvailableThinkingLevels(context.Background())
	if err != nil || !slices.Equal(levels, []string{"off", "low", "medium", "high", "xhigh"}) {
		t.Fatalf("AvailableThinkingLevels = (%v, %v)", levels, err)
	}

	_ = proc.Close()
	wstestutil.WaitSignal(t, "Pi event drain", done)

	mu.Lock()
	evCopy := slices.Clone(events)
	mu.Unlock()

	var sawHarness, sawSession, sawReply, sawStatus, saw429, saw529, sawCompactStart, sawCompactEnd bool
	for _, ev := range evCopy {
		if ev.Harness != nil && ev.Harness.Version == wspiruntime.PinnedVersion {
			sawHarness = true
		}
		if ev.SessionID == "pi-sess-001" {
			sawSession = true
		}
		if ev.Live != nil && ev.Live.Kind == wslive.KindReply && ev.Live.Final && ev.Live.Text == "Hello world" {
			sawReply = true
		}
		if ev.Live != nil && ev.Live.Kind == wslive.KindStatus && ev.Live.Context != nil && ev.Live.Context.Window == 200000 {
			sawStatus = true
		}
		if ev.Retry != nil && ev.Retry.Status == 429 && strings.Contains(ev.Retry.Error, "retry_after=12") {
			saw429 = true
		}
		if ev.Retry != nil && ev.Retry.Status == 529 {
			saw529 = true
		}
		if strings.Contains(ev.Notice, `"ws_pi_event"`) {
			t.Errorf("raw ws_pi_event JSON leaked into Event.Notice: %q", ev.Notice)
		}
		if ev.Live != nil && ev.Live.Kind == wslive.KindCompact {
			if ev.Live.Phase == wslive.CompactStart {
				sawCompactStart = true
			}
			if ev.Live.Phase == wslive.CompactEnd {
				sawCompactEnd = true
			}
		}
	}
	if !sawHarness || !sawSession || !sawReply || !sawStatus || !saw429 || !saw529 || !sawCompactStart || !sawCompactEnd {
		t.Fatalf("missing expected events: harness=%v session=%v reply=%v status=%v 429=%v 529=%v compactStart=%v compactEnd=%v",
			sawHarness, sawSession, sawReply, sawStatus, saw429, saw529, sawCompactStart, sawCompactEnd)
	}

	// The stand-in accepts exactly one private open before the first RPC.
	records := readPirpcLog(t, logPath)
	if len(records) < 2 || records[0].Kind != "boot" || !slices.Equal(records[0].Argv, []string{"--stdio"}) ||
		!slices.Contains(records[0].Flags, "bash") || records[1].reqType() != "get_state" {
		t.Fatal("expected isolated SDK launch, exec cutover and initial get_state")
	}
	var sawSetModel, sawCompact, sawDialogCancel bool
	for _, rec := range records {
		if rec.Kind == "in" {
			var m map[string]any
			if json.Unmarshal(rec.Raw, &m) != nil {
				continue
			}
			switch m["type"] {
			case "set_model":
				if m["provider"] == "openrouter" && m["modelId"] == "anthropic/claude-3.7-sonnet" {
					sawSetModel = true
				}
			case "compact":
				if m["customInstructions"] == "preserve decisions" {
					sawCompact = true
				}
			case "extension_ui_response":
				if m["id"] == "ui-confirm-1" && m["cancelled"] == true {
					sawDialogCancel = true
				}
			}
		}
	}
	if !sawSetModel || !sawCompact || !sawDialogCancel {
		t.Fatalf("wire log missing expected RPCs: setModel=%v compact=%v dialogCancel=%v", sawSetModel, sawCompact, sawDialogCancel)
	}
}

func TestPiRPCFollowUpAndAbortDuringActiveTurn(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "hold.jsonl")
	mgr := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()})
	b := PiRPCBackend{Runtime: mgr, Command: exe}
	proc, err := b.Start(context.Background(), StartSpec{
		Root:             t.TempDir(),
		Dir:              t.TempDir(),
		AccountConfigDir: t.TempDir(),
		MCPSession:       &MCPSession{URL: "http://127.0.0.1:4568/mcp", Token: "tok-hold"},
		Env:              append(os.Environ(), pirpcStandinLogEnv+"="+logPath, pirpcStandinHoldEnv+"=1"),
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer proc.Close()

	turnStarted := make(chan struct{}, 1)
	aborted := make(chan bool, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ev := range proc.Events() {
			if ev.TurnStart {
				select {
				case turnStarted <- struct{}{}:
				default:
				}
			}
			if ev.TurnEnd {
				select {
				case aborted <- (ev.TurnReason == wslive.TurnAborted):
				default:
				}
			}
		}
	}()

	if err := proc.Send("first turn"); err != nil {
		t.Fatalf("Send prompt: %v", err)
	}
	wstestutil.WaitSignal(t, "Pi TurnStart", turnStarted)

	pp := proc.(*pirpcProcess)
	running, err := pp.TurnRunning()
	if err != nil || !running {
		t.Fatalf("TurnRunning while held = (%v, %v), want (true, nil)", running, err)
	}
	// Second Send while turn is active must use `follow_up`.
	if err := proc.Send("queued follow up"); err != nil {
		t.Fatalf("Send follow_up: %v", err)
	}
	if err := proc.Interrupt(); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	if wasAborted, _ := wstestutil.WaitSignalOr(t, "aborted agent_settled", nil, aborted); !wasAborted {
		t.Fatal("TurnEnd reason was not aborted")
	}
	_ = proc.Close()
	wstestutil.WaitSignal(t, "Pi event drain", done)
	records := readPirpcLog(t, logPath)
	if pirpcLogCount(records, "in", "follow_up") != 1 || pirpcLogCount(records, "in", "abort") != 1 {
		t.Fatal("expected one follow_up and one abort")
	}
}

func TestPiRPCChoicesCacheAndColdProbe(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	pirpcChoices.Lock()
	saved := pirpcChoices.byHome
	pirpcChoices.byHome = nil
	pirpcChoices.Unlock()
	t.Cleanup(func() {
		pirpcChoices.Lock()
		pirpcChoices.byHome = saved
		pirpcChoices.Unlock()
	})

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	slotDir := filepath.Join(t.TempDir(), "pi-slot-choices")
	logPath := filepath.Join(t.TempDir(), "probe.jsonl")
	t.Setenv(pirpcStandinLogEnv, logPath)

	b := PiRPCBackend{
		Runtime:     wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()}),
		Command:     exe,
		ResolveHome: func() string { return slotDir },
	}
	models, levels, err := b.Choices(context.Background())
	if err != nil {
		t.Fatalf("cold Choices probe: %v", err)
	}
	if len(models) != 2 || models[0].ID != "openrouter/anthropic/claude-3.7-sonnet" {
		t.Fatalf("probed models = %+v", models)
	}
	if !slices.Equal(levels, []string{"off", "low", "medium", "high", "xhigh"}) {
		t.Fatalf("probed levels = %v", levels)
	}

	// Mutating returned slices must not corrupt cache; second call must hit cache
	// without spawning again (verify via removed log file).
	models[0].ID = "mutated"
	levels[0] = "mutated"
	_ = os.Remove(logPath)
	againModels, againLevels, err := b.Choices(context.Background())
	if err != nil || againModels[0].ID != "openrouter/anthropic/claude-3.7-sonnet" || againLevels[0] != "off" {
		t.Fatalf("warm Choices = (%+v, %v, %v)", againModels, againLevels, err)
	}
	if _, statErr := os.Stat(logPath); !os.IsNotExist(statErr) {
		t.Fatal("warm Choices unexpectedly spawned a probe subprocess")
	}

	// workerSetup behavior: tier gap reported when empty, cleared when configured;
	// credential and provider gaps always empty (CLI-owned unfiltered auth).
	if gap := b.workerTierGap(nil); gap == "" {
		t.Fatal("workerTierGap(nil) must report unconfigured tiers")
	}
	if gap := b.workerTierGap(map[string]wsconfig.AgentTier{"medium": {Backend: BackendPiRPC, Model: "openai/gpt-5"}}); gap != "" {
		t.Fatalf("workerTierGap(configured) = %q, want empty", gap)
	}
	if b.workerCredentialGap() != "" || b.workerProviderGap("openrouter") != "" {
		t.Fatal("pi-rpc credential/provider gaps must remain empty")
	}
}

func TestPiRuntimeReadinessGatesWarmChoicesAndLaunch(t *testing.T) {
	t.Setenv("WS_DESKTOP_ELECTRON_BINARY", "")
	t.Setenv(pirpcStandinLogEnv, filepath.Join(t.TempDir(), "unexpected-probe.jsonl"))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, home := t.TempDir(), t.TempDir()
	available := true
	opts := wspiruntime.Options{
		CacheRoot: root,
		LookPath: func(name string) (string, error) {
			if name != "node" || !available {
				return "", os.ErrNotExist
			}
			return exe, nil
		},
		Probe: func(_ context.Context, path string, electron bool) (string, error) {
			if path != exe || electron {
				return "", errors.New("unexpected host")
			}
			return "v22.19.0", nil
		},
	}
	mgr := wspiruntime.NewManager(opts)
	catalogSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(catalogSrv.Close)
	b := PiRPCBackend{Runtime: mgr, ResolveHome: func() string { return home },
		catalog: &openRouterCatalog{url: catalogSrv.URL + "/models", client: catalogSrv.Client()}}
	_, reg := b.registration()
	runner := NewRunner(Options{Dir: t.TempDir(), Backends: map[string]BackendRegistration{BackendPiRPC: reg}})
	t.Cleanup(runner.Close)
	support := NewSupport(SupportOptions{Runner: runner, Dir: t.TempDir()})
	ctx := context.Background()
	recordPiRPCChoices(home, []ModelChoice{{ID: "test/model"}}, []string{"low"})
	t.Cleanup(func() { ClearPiRPCChoices(home) })
	choices := func() SupportHarness { return harnessByName(t, support.Choices(ctx), BackendPiRPC) }
	st := mgr.Status()
	if !st.Installed || b.Executable() != exe || !filepath.IsAbs(st.EntryPath) ||
		st.EntryPath != filepath.Join(st.InstallDir, "pi-mux-host.mjs") {
		t.Fatalf("fresh SDK readiness failed: %s", st.Error)
	}
	if h := choices(); !h.Available || h.Error != "" || len(h.Models) != 1 || h.Models[0].ID != "test/model" {
		t.Fatal("ready SDK did not publish cached choices")
	}

	// Launch revalidation preempts even a warm status and choices cache.
	spec := StartSpec{Root: t.TempDir(), AccountConfigDir: home, Ephemeral: true}
	checkUnavailable := func(reason string) {
		t.Helper()
		if models, efforts, err := b.Choices(ctx); err == nil || !strings.Contains(err.Error(), reason) || len(models)+len(efforts) != 0 {
			t.Fatalf("stale choices survived %s failure: %v", reason, err)
		}
		if h := choices(); h.Available || !strings.Contains(h.Error, reason) || len(h.Models)+len(h.Efforts) != 0 || b.Executable() != "" {
			t.Fatalf("support reused cached choices after %s failure", reason)
		}
		if proc, err := b.Start(ctx, spec); err == nil || !strings.Contains(err.Error(), reason) {
			if proc != nil {
				_ = proc.Close()
			}
			t.Fatalf("start did not reject %s failure: %v", reason, err)
		}
		if _, err := b.oneShotCommand(ctx, nil, []string{"PI_CODING_AGENT_DIR=" + home}); err == nil || !strings.Contains(err.Error(), reason) {
			t.Fatalf("print did not reject %s failure: %v", reason, err)
		}
		if restarted := wspiruntime.NewManager(opts).Status(); restarted.Installed || !strings.Contains(restarted.Error, reason) {
			t.Fatalf("restart overlooked %s failure", reason)
		}
	}
	available = false
	checkUnavailable("Node")
	available = true
	mgr.Invalidate()
	if !choices().Available {
		t.Fatal("support missed restored host")
	}
	// A regular file obstructing the content-addressed directory cannot
	// be repaired as a missing asset. The executable alone is insufficient.
	if err := os.Rename(st.InstallDir, st.InstallDir+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.InstallDir, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkUnavailable("SDK")
	if err := os.Remove(st.InstallDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(st.InstallDir+".saved", st.InstallDir); err != nil {
		t.Fatal(err)
	}
	mgr.Invalidate()
	if !choices().Available || !wspiruntime.NewManager(opts).Status().Installed {
		t.Fatal("restored SDK did not recover after invalidation and restart")
	}

	// Check the actual resolved entry and argv, without executing the host.
	for _, mode := range []string{"--stdio", "--mux"} {
		launch := spec
		if mode == "--mux" {
			launch.Ephemeral = false
			launch.Holder = &holderChild{host: newShardFakeHolders(t)}
		}
		cmd, err := b.launchCommand(ctx, launch, launch.Root)
		if err != nil || !slices.Equal(cmd.Args, []string{exe, st.EntryPath, mode}) {
			t.Fatalf("wrong SDK entry for %s: %v", mode, err)
		}
	}
	args := pirpcOneShotArgs("test/model", "low")
	cmd, err := b.oneShotCommand(ctx, args, []string{"PI_CODING_AGENT_DIR=" + home})
	if err != nil || !slices.Equal(cmd.Args, append([]string{exe, st.EntryPath, "--print"}, args...)) {
		t.Fatalf("wrong SDK print launch: %v", err)
	}
}

func TestPiRPCRequiresHeldHostedSessions(t *testing.T) {
	t.Parallel()
	b := PiRPCBackend{Command: fakeHarness("pi")}
	spec := StartSpec{Root: t.TempDir(), AccountConfigDir: t.TempDir(), MCPSession: &MCPSession{URL: "http://127.0.0.1:1/mcp", Token: "fixture-token"}}
	for _, lead := range []*LeadSpec{nil, {}} {
		spec.Lead = lead
		spec.DaemonVersion = hostedPluginTestVersion
		spec.Holder = nil
		if _, err := b.Start(context.Background(), spec); err == nil || !strings.Contains(err.Error(), "session holder") {
			t.Fatalf("holderless hosted start: %v", err)
		}
		spec.Holder = &holderChild{host: newFakeHolders(t)}
		if _, err := b.Start(context.Background(), spec); err == nil || !strings.Contains(err.Error(), "shard holder") {
			t.Fatalf("standard start on an unsupported holder: %v", err)
		}
	}
	spec.Lead = &LeadSpec{Env: map[string]string{"CUSTOM_LEAD": "local", EnvMCPSessionToken: "override", EnvHostedSession: "override", "PI_OFFLINE": "1"}}
	cmd, err := b.launchCommand(context.Background(), spec, spec.Root)
	if err != nil || !slices.Equal(cmd.Args, []string{b.Command, "--stdio"}) || cmd.Dir != spec.Root || !slices.Contains(cmd.Env, "CUSTOM_LEAD=local") {
		t.Fatalf("custom lead did not get an isolated SDK process: %v", err)
	}
	for _, pair := range cmd.Env {
		if strings.Contains(pair, "override") || strings.HasPrefix(pair, "PI_OFFLINE=") || strings.Contains(pair, spec.MCPSession.Token) {
			t.Fatal("custom lead injected a reserved setting")
		}
	}
}

func TestPiRPCSharedRuntimeBinderAndLeadPermissionRestart(t *testing.T) {
	// Registration alone cannot enable an unverified host.
	if path := BuiltinBackendRegistrations()[BackendPiRPC].Backend.(ChoiceLister).Executable(); path != "" {
		t.Fatal("unbound Pi registration reported a host")
	}
	sharedMgr := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()})
	regs := WithPiRuntime(BuiltinBackendRegistrations(), sharedMgr)
	if bound, ok := regs[BackendPiRPC].Backend.(PiRPCBackend); !ok || bound.Runtime != sharedMgr {
		t.Fatalf("WithPiRuntime did not bind shared manager: %+v", regs[BackendPiRPC].Backend)
	}

	runnerWithOpt := NewRunner(Options{
		Dir:       t.TempDir(),
		Backends:  BuiltinBackendRegistrations(),
		PiRuntime: sharedMgr,
	})
	t.Cleanup(runnerWithOpt.Close)
	if bound, ok := runnerWithOpt.opts.Backends[BackendPiRPC].Backend.(PiRPCBackend); !ok || bound.Runtime != sharedMgr {
		t.Fatalf("Options.PiRuntime did not bind shared manager: %+v", runnerWithOpt.opts.Backends[BackendPiRPC].Backend)
	}

	h, holders := newPiRPCFixture(t, sharedMgr)
	// Enable exec cutover for pi-rpc via global override + fake exec jobs so
	// launch flags flip between --exclude-tools bash and -nbt deterministically.
	h.execJobs = newFakeExecJobs()
	writeClaudeCutoverConfig(t, h, map[string]string{
		wsconfig.ItemExecNativeToolRemoval + ".pi-rpc": "on",
	})

	h.holders.onInput = func(id string, data []byte, eof bool) {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var req struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			}
			if json.Unmarshal([]byte(line), &req) != nil {
				continue
			}
			switch req.Type {
			case "get_state":
				h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-lead-1","wsManagedCompaction":true,"autoCompactionEnabled":false,"isStreaming":false,"isCompacting":false}}`)
			case "get_available_models":
				h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"get_available_models","success":true,"data":{"models":[]}}`)
			case "get_available_thinking_levels":
				h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"get_available_thinking_levels","success":true,"data":{"levels":["low","high"]}}`)
			case "prompt":
				h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"prompt","success":true}`)
				h.holders.out(id, `{"type":"agent_start"}`)
				h.holders.out(id, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"ack"}]}}`)
				h.holders.out(id, `{"type":"agent_settled","aborted":false}`)
			case "get_session_stats":
				h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"get_session_stats","success":true,"data":{"sessionId":"pi-lead-1","tokens":{"total":100},"cost":0.001}}`)
			}
		}
	}

	h.start()
	st := h.lead(BackendPiRPC, LeadOptions{})
	if st.PermissionLevel != PermissionWorkdirWrite || st.PermissionEnforcement != "advisory" {
		t.Fatalf("default pi-rpc lead permission = (%q, %q), want (workdir-write, advisory)", st.PermissionLevel, st.PermissionEnforcement)
	}

	// Send first turn -> spawns with --exclude-tools bash (workdir-write cutover).
	h.send(st.ID, "turn 1")
	h.idle(st.ID)
	firstHolder := h.holder(st.ID)
	firstRecord := h.record(st.ID)
	if hello, _, ok := h.runner.ResolveMCPToken(firstRecord.MCPToken); !ok || hello.NativeReadsRemoved || firstRecord.NativeReadsRemovedHolder != "" {
		t.Fatal("workdir-write launch incorrectly removed native reads")
	}
	first := holders.sessionFlags(t, firstHolder, firstRecord)
	if !slices.Contains(first, "--exclude-tools") || !slices.Contains(first, "bash") || slices.Contains(first, "-nbt") {
		t.Fatalf("first private launch flags = %v, want --exclude-tools bash", first)
	}

	// Lower permission to read-only -> stops current process cleanly (no HTTP 400).
	if _, err := h.runner.SetPermissionLevel(st.ID, PermissionReadOnly); err != nil {
		t.Fatalf("SetPermissionLevel(read-only): %v", err)
	}
	eventually(t, "process stops on permission change", func() bool {
		return !h.state(st.ID).Process
	})

	// Next turn relaunches a fresh holder with `-nbt`.
	h.send(st.ID, "turn 2")
	h.idle(st.ID)
	secondHolder := h.holder(st.ID)
	if secondHolder == "" || secondHolder == firstHolder {
		t.Fatalf("expected fresh holder after permission change: first=%q second=%q", firstHolder, secondHolder)
	}
	readOnlyRecord := h.record(st.ID)
	if hello, _, ok := h.runner.ResolveMCPToken(readOnlyRecord.MCPToken); !ok || !hello.NativeReadsRemoved || readOnlyRecord.NativeReadsRemovedHolder != secondHolder {
		t.Fatal("read-only launch did not persist and bind native read removal")
	}
	second := holders.sessionFlags(t, secondHolder, readOnlyRecord)
	if !slices.Contains(second, "-nbt") || slices.Contains(second, "--exclude-tools") {
		t.Fatalf("read-only private launch flags = %v, want -nbt", second)
	}
	if len(holders.launches()) != 2 || firstRecord.MCPToken == readOnlyRecord.MCPToken {
		t.Fatal("permission restart must open a new shard child with a fresh token")
	}

	// Verify permission state stays truthful ("advisory", no fabricated native mode).
	stRO := h.state(st.ID)
	if stRO.PermissionLevel != PermissionReadOnly || stRO.PermissionEnforcement != "advisory" || stRO.ActiveMode != "" {
		t.Fatalf("read-only state = (%q, %q, mode=%q), want (read-only, advisory, '')", stRO.PermissionLevel, stRO.PermissionEnforcement, stRO.ActiveMode)
	}

	// Holder reattach (daemon restart) must keep the holder alive and emit no
	// failed permission reconciliation diagnostic.
	h.restart()
	reattached := h.state(st.ID)
	if !reattached.Process || h.holder(st.ID) != secondHolder {
		t.Fatalf("expected holder %q to survive reattach; state=%+v holder=%q", secondHolder, reattached, h.holder(st.ID))
	}
	if reattached.Error != "" || strings.Contains(h.log.String(), "permission reconciliation") {
		t.Fatal("unexpected permission reconciliation error on reattach")
	}
	if hello, _, ok := h.runner.ResolveMCPToken(readOnlyRecord.MCPToken); !ok || !hello.NativeReadsRemoved {
		t.Fatal("lead rejoin lost native read removal")
	}

	// Confirm defensive clone on BuiltinBackendRegistrations includes PiRPCBackend.
	if !reflect.DeepEqual(BuiltinBackendRegistrations()[BackendPiRPC].Permission, PermissionPolicy{LegacyDefault: PermissionWorkdirWrite}) {
		t.Fatal("BuiltinBackendRegistrations()[BackendPiRPC].Permission mismatch")
	}
}

type captureLineReplies struct {
	sent []map[string]any
}

func (c *captureLineReplies) answer(string, controlAnswer) {}
func (c *captureLineReplies) send(v any) {
	if msg, ok := v.(map[string]any); ok {
		c.sent = append(c.sent, msg)
	}
}

func TestPiRPCMapperFinalUsageCorrelatedToSettlementID(t *testing.T) {
	t.Parallel()
	m := newPiRPCMapper("sess-1", "", false)
	replies := &captureLineReplies{}

	// 1. agent_settled queues a final stats request (auto-1).
	m.mapLine([]byte(`{"type":"agent_settled","aborted":false}`), replies)
	// 2. compaction_end queues a non-final stats request (auto-2).
	m.mapLine([]byte(`{"type":"compaction_end","reason":"manual"}`), replies)
	if len(replies.sent) != 2 {
		t.Fatalf("sent stats requests = %d, want 2: %+v", len(replies.sent), replies.sent)
	}
	settledID, _ := replies.sent[0]["id"].(string)
	compactID, _ := replies.sent[1]["id"].(string)

	// Overlapping compaction stats arrives first: must NOT steal FinalUsage.
	evs := m.mapLine([]byte(`{"id":"`+compactID+`","type":"response","command":"get_session_stats","success":true,"data":{"tokens":{"total":100},"cost":0.01}}`), replies)
	if len(evs) != 1 || evs[0].FinalUsage {
		t.Fatalf("compaction stats events = %+v, want single event with FinalUsage=false", evs)
	}

	// Ad-hoc SessionStats response must NOT steal FinalUsage either.
	evs = m.mapLine([]byte(`{"id":"wspi/stats/99","type":"response","command":"get_session_stats","success":true,"data":{"tokens":{"total":120},"cost":0.02}}`), replies)
	if len(evs) != 1 || evs[0].FinalUsage {
		t.Fatalf("ad-hoc stats events = %+v, want single event with FinalUsage=false", evs)
	}

	// Settlement stats response returns empty usage/cost -> emits no event and
	// MUST clear its pending final ID so later responses never inherit FinalUsage.
	evs = m.mapLine([]byte(`{"id":"`+settledID+`","type":"response","command":"get_session_stats","success":true,"data":{}}`), replies)
	if len(evs) != 0 {
		t.Fatalf("empty settlement stats events = %+v, want none", evs)
	}
	evs = m.mapLine([]byte(`{"id":"wspi/stats/100","type":"response","command":"get_session_stats","success":true,"data":{"tokens":{"total":140},"cost":0.03}}`), replies)
	if len(evs) != 1 || evs[0].FinalUsage {
		t.Fatalf("post-empty ad-hoc stats events = %+v, want FinalUsage=false (no stale armed flag)", evs)
	}

	// Subsequent settlement response with real usage DOES set FinalUsage=true.
	m.mapLine([]byte(`{"type":"agent_settled","aborted":false}`), replies)
	settledID2, _ := replies.sent[2]["id"].(string)
	evs = m.mapLine([]byte(`{"id":"`+settledID2+`","type":"response","command":"get_session_stats","success":true,"data":{"tokens":{"total":200},"cost":0.04}}`), replies)
	if len(evs) != 1 || !evs[0].FinalUsage {
		t.Fatalf("second settlement stats events = %+v, want single event with FinalUsage=true", evs)
	}
}

func TestPiRPCChoicesErrorPropagationFailTTLAndInvalidation(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	pirpcChoices.Lock()
	saved := pirpcChoices.byHome
	pirpcChoices.byHome = nil
	pirpcChoices.Unlock()
	t.Cleanup(func() {
		pirpcChoices.Lock()
		pirpcChoices.byHome = saved
		pirpcChoices.Unlock()
	})

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	homeA := filepath.Join(t.TempDir(), "pi-a")
	homeB := filepath.Join(t.TempDir(), "pi-b")
	logPath := filepath.Join(t.TempDir(), "probe-err.jsonl")
	t.Setenv(pirpcStandinLogEnv, logPath)

	// 1. Explicit resp.Error propagates as a non-nil error.
	t.Setenv(pirpcStandinModelsErrEnv, "no credentials configured")
	bA := PiRPCBackend{
		Runtime:     wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()}),
		Command:     exe,
		ResolveHome: func() string { return homeA },
	}
	models, _, err := bA.Choices(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no credentials configured") {
		t.Fatalf("Choices with resp.Error = (%+v, %v), want error containing 'no credentials configured'", models, err)
	}

	// 2. Empty resp.Error falls back to default message.
	t.Setenv(pirpcStandinModelsErrEnv, "EMPTY")
	models, _, err = bA.Choices(context.Background())
	if err == nil || !strings.Contains(err.Error(), "pi rpc get_available_models failed") {
		t.Fatalf("Choices with empty resp.Error = (%+v, %v), want fallback error", models, err)
	}

	// 3. Support.listChoices caches failed pi-rpc probe under choicesFailTTL (30s),
	// not choicesTTL (5m), and InvalidateChoices + ClearPiRPCChoices force immediate refresh.
	now := time.Date(2026, 11, 29, 2, 0, 0, 0, time.UTC)
	var bWrap = PiRPCBackend{
		Runtime:     wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()}),
		Command:     exe,
		ResolveHome: func() string { return homeA },
	}
	piReg := builtinRegistration(BackendPiRPC)
	piReg.Backend = bWrap
	regs := map[string]BackendRegistration{BackendPiRPC: piReg}
	runner := NewRunner(Options{
		Dir:      t.TempDir(),
		Backends: regs,
	})
	t.Cleanup(runner.Close)
	s := NewSupport(SupportOptions{
		Runner: runner,
		Dir:    t.TempDir(),
		Now:    func() time.Time { return now },
	})

	t.Setenv(pirpcStandinModelsErrEnv, "auth required")
	_ = os.Remove(logPath)
	first := s.Choices(context.Background())
	h1 := harnessByName(t, first, BackendPiRPC)
	if h1.Error == "" || len(h1.Models) != 0 {
		t.Fatalf("failed pi-rpc Support.Choices = %+v, want error and empty models", h1)
	}
	if _, statErr := os.Stat(logPath); statErr != nil {
		t.Fatalf("expected initial probe invocation: %v", statErr)
	}

	// Within choicesFailTTL: cached failure reused without spawning.
	_ = os.Remove(logPath)
	now = now.Add(choicesFailTTL - time.Second)
	t.Setenv(pirpcStandinModelsErrEnv, "")
	cachedFail := harnessByName(t, s.Choices(context.Background()), BackendPiRPC)
	if cachedFail.Error == "" {
		t.Fatalf("expected cached failure before choicesFailTTL, got %+v", cachedFail)
	}
	if _, statErr := os.Stat(logPath); !os.IsNotExist(statErr) {
		t.Fatal("probe unexpectedly re-ran before choicesFailTTL")
	}

	// Past choicesFailTTL (still well below choicesTTL): re-probes and succeeds.
	now = now.Add(2 * time.Second)
	recovered := harnessByName(t, s.Choices(context.Background()), BackendPiRPC)
	if recovered.Error != "" || len(recovered.Models) != 2 {
		t.Fatalf("recovered pi-rpc Support.Choices = %+v, want 2 models without error", recovered)
	}

	// 4. ClearPiRPCChoices(homeA) drops only homeA; ClearPiRPCChoices("") drops all.
	bB := PiRPCBackend{
		Runtime:     bA.Runtime,
		Command:     exe,
		ResolveHome: func() string { return homeB },
	}
	if _, _, err := bB.Choices(context.Background()); err != nil {
		t.Fatalf("populate homeB choices: %v", err)
	}
	ClearPiRPCChoices(homeA)
	if _, _, ok := cachedPiRPCChoices(homeA); ok {
		t.Fatal("ClearPiRPCChoices(homeA) did not clear homeA")
	}
	if _, _, ok := cachedPiRPCChoices(homeB); !ok {
		t.Fatal("ClearPiRPCChoices(homeA) unexpectedly cleared homeB")
	}
	ClearPiRPCChoices("")
	if _, _, ok := cachedPiRPCChoices(homeB); ok {
		t.Fatal("ClearPiRPCChoices('') did not clear all entries")
	}

	// 5. Support.InvalidateChoices forces immediate re-probe even within choicesTTL.
	_ = os.Remove(logPath)
	if h := harnessByName(t, s.Choices(context.Background()), BackendPiRPC); len(h.Models) != 2 {
		t.Fatalf("warm Support.Choices = %+v", h)
	}
	if _, statErr := os.Stat(logPath); !os.IsNotExist(statErr) {
		t.Fatal("warm Support.Choices unexpectedly spawned before InvalidateChoices")
	}
	s.InvalidateChoices(BackendPiRPC)
	if h := harnessByName(t, s.Choices(context.Background()), BackendPiRPC); len(h.Models) != 2 {
		t.Fatalf("post-InvalidateChoices Support.Choices = %+v", h)
	}
	if _, statErr := os.Stat(logPath); statErr != nil {
		t.Fatalf("InvalidateChoices(pi-rpc) did not trigger re-probe: %v", statErr)
	}

	// InvalidateChoices("") clears every harness cache entry.
	ClearPiRPCChoices("")
	_ = os.Remove(logPath)
	s.InvalidateChoices("")
	if h := harnessByName(t, s.Choices(context.Background()), BackendPiRPC); len(h.Models) != 2 {
		t.Fatalf("post-InvalidateChoices('') Support.Choices = %+v", h)
	}
	if _, statErr := os.Stat(logPath); statErr != nil {
		t.Fatalf("InvalidateChoices('') did not trigger re-probe: %v", statErr)
	}
}

func TestPiRPCChoicesProbeUsesNoBuiltinToolsAndCancelsCleanly(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess or external harness")
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(t.TempDir(), "probe-cancel.jsonl")
	t.Setenv(pirpcStandinLogEnv, logPath)
	home := filepath.Join(t.TempDir(), "pi-probe-home")

	st := wspiruntime.RuntimeStatus{BinaryPath: exe}
	if _, _, err := probePiRPCChoices(context.Background(), st, home); err != nil {
		t.Fatalf("probePiRPCChoices: %v", err)
	}
	recs := readPirpcLog(t, logPath)
	if len(recs) != 3 || !slices.Equal(recs[0].Argv, []string{"--stdio"}) ||
		!slices.Contains(recs[0].Flags, "-nbt") || !slices.Contains(recs[0].Flags, "--no-session") ||
		!slices.Contains(recs[0].Env, "PI_CODING_AGENT_DIR="+home) ||
		recs[1].reqType() != "get_available_models" || recs[2].reqType() != "get_available_thinking_levels" {
		t.Fatal("expected isolated, tool-free private open followed by the two probe requests")
	}

	// Cancel only once the child is handling the requested probe.
	t.Setenv(pirpcStandinHangProbeEnv, "1")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, _, err := probePiRPCChoices(ctx, st, home)
		result <- err
	}()
	wstestutil.Wait(t, "stand-in received hanging probe", func() (bool, string) {
		_, err := os.Stat(logPath + ".waiting")
		return err == nil, "waiting for second models request"
	})
	cancel()
	err, _ = wstestutil.WaitSignalOr(t, "cancelled Pi probe exit", nil, result)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled probe: %v", err)
	}
}

func TestPiRPCReattachLeadStateReplayDedupAndWorkerRecovery(t *testing.T) {
	t.Parallel()
	// 1. Mapper unit checks: get_state syncs m.inTurn + emits initEvents once;
	//    unwrapped vs wrapped replay preserves reply deduplication and avoids Source collisions.
	m := newPiRPCMapper("pi-s1", "", false)
	replies := &captureLineReplies{}
	evs := m.mapLine([]byte(`{"id":"wspi/getState/1","type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-s1","isStreaming":true}}`), replies)
	if !m.running() {
		t.Fatal("get_state with isStreaming=true must set m.inTurn=true")
	}
	var sawHarness, sawBg, sawCompact bool
	for _, ev := range evs {
		if ev.Harness != nil && ev.Harness.Version == wspiruntime.PinnedVersion {
			sawHarness = true
		}
		if ev.BackgroundTasks != nil && *ev.BackgroundTasks == -1 {
			sawBg = true
		}
		if ev.Live != nil && ev.Live.Kind == wslive.KindCommands && len(ev.Live.Commands) == 1 && ev.Live.Commands[0].Name == "compact" {
			sawCompact = true
		}
	}
	if !sawHarness || !sawBg || !sawCompact {
		t.Fatalf("get_state initEvents missing fields: harness=%v bg=%v compact=%v", sawHarness, sawBg, sawCompact)
	}
	evs2 := m.mapLine([]byte(`{"id":"wspi/getState/2","type":"response","command":"get_state","success":true,"data":{"sessionId":"pi-s1","isStreaming":false}}`), replies)
	if m.running() {
		t.Fatal("get_state with isStreaming=false must set m.inTurn=false")
	}
	for _, ev := range evs2 {
		if ev.Harness != nil || ev.BackgroundTasks != nil {
			t.Fatalf("second get_state must not re-emit initEvents: %+v", evs2)
		}
	}

	// Wrapped replay seeding: persisted pi-rpc/pi-s1/2/5 -> after ReplayGap,
	// new message_end gets a strictly newer Source and ReplayDone emits initEvents when get_state was lost.
	mWrap := newPiRPCMapper("pi-s1", "", false)
	mWrap.seedPersistedReplies([]wslive.RingRecord{
		{RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Source: "pi-rpc/pi-s1/2/5", Text: "old"}},
	})
	if gapEvs := mWrap.replayState(Event{ReplayGap: true}); len(gapEvs) != 0 {
		t.Fatalf("ReplayGap emitted unexpected events: %+v", gapEvs)
	}
	wrapReplyEvs := mWrap.mapLine([]byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"after gap"}]}}`), replies)
	var gotSource string
	for _, ev := range wrapReplyEvs {
		if ev.Live != nil && ev.Live.Kind == wslive.KindReply {
			gotSource = ev.Live.Source
		}
	}
	if gotSource == "" || gotSource == "pi-rpc/pi-s1/2/5" {
		t.Fatalf("wrapped replay reply Source = %q, must be fresh and not collide with persisted pi-rpc/pi-s1/2/5", gotSource)
	}
	doneEvs := mWrap.replayState(Event{ReplayDone: true, ReplayLost: true})
	if len(doneEvs) != 3 {
		t.Fatalf("wrapped ReplayDone must emit Harness/BackgroundTasks/Commands init events, got %+v", doneEvs)
	}

	// Unwrapped replay seeding where seq=1 is stderr/non-JSON so the first JSON line arrives at seq=2,
	// and skipTo < message_end.seq (so message_end arrives as live delivery):
	// must NOT treat seq=2 as a ring wrap, must deduplicate persisted pi-rpc/pi-s1/1/2,
	// and must advance turn 2 cleanly to pi-rpc/pi-s1/2/4.
	mUnwrap := newPiRPCMapper("pi-s1", "", false)
	mUnwrap.seedPersistedReplies([]wslive.RingRecord{
		{RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Source: "pi-rpc/pi-s1/1/2", Text: "turn 1"}},
	})
	sp := newStreamProcess(mUnwrap, pirpcProtocol{})
	sp.feed([]byte("stderr warning before first json line"), 1, true)
	sp.feed([]byte(`{"type":"agent_start"}`), 2, true)
	sp.feed([]byte(`{"type":"turn_start"}`), 3, true)
	sp.feed([]byte(`{"type":"message_start","message":{"role":"assistant"}}`), 4, true)
	// Drain replayed events before feeding live message_end at seq=5 (skipTo=4 < 5).
	for len(sp.events) > 0 {
		<-sp.events
	}
	sp.feed([]byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"turn 1"}]}}`), 5, false)
	for len(sp.events) > 0 {
		ev := <-sp.events
		if ev.Live != nil && ev.Live.Kind == wslive.KindReply {
			t.Fatalf("unwrapped replay with non-JSON seq=1 must deduplicate persisted reply instead of re-emitting under bumped Source: %+v", ev.Live)
		}
	}
	// Quiet replay still emits deterministic Source for worker c.reply.
	mQuiet := newPiRPCMapper("pi-s1", "", true)
	mQuiet.seedPersistedReplies([]wslive.RingRecord{
		{RingEntry: wslive.RingEntry{Kind: wslive.RingReply, Source: "pi-rpc/pi-s1/1/2", Text: "turn 1"}},
	})
	mQuiet.mapLine([]byte(`{"type":"agent_start"}`), silentReplies{})
	mQuiet.mapLine([]byte(`{"type":"turn_start"}`), silentReplies{})
	mQuiet.mapLine([]byte(`{"type":"message_start","message":{"role":"assistant"}}`), silentReplies{})
	replayedEvs := mQuiet.mapLine([]byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"turn 1"}]}}`), silentReplies{})
	if len(replayedEvs) == 0 || replayedEvs[0].Live == nil || replayedEvs[0].Live.Source != "pi-rpc/pi-s1/1/2" {
		t.Fatalf("unwrapped quiet replay must emit deterministic Source for c.reply: %+v", replayedEvs)
	}
	// Next live turn advances to 2/4.
	sp.deliver(Event{ReplayDone: true})
	for len(sp.events) > 0 {
		<-sp.events
	}
	sp.feed([]byte(`{"type":"agent_start"}`), 6, false)
	sp.feed([]byte(`{"type":"turn_start"}`), 7, false)
	sp.feed([]byte(`{"type":"message_start","message":{"role":"assistant"}}`), 8, false)
	sp.feed([]byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"turn 2"}]}}`), 9, false)
	var nextSource string
	for len(sp.events) > 0 {
		ev := <-sp.events
		if ev.Live != nil && ev.Live.Kind == wslive.KindReply {
			nextSource = ev.Live.Source
		}
	}
	if nextSource != "pi-rpc/pi-s1/2/4" {
		t.Fatalf("post-replay live turn Source = %q, want pi-rpc/pi-s1/2/4", nextSource)
	}

	// 2. End-to-end lead wrapped-ring reattach preserves Harness, BackgroundTasks=-1, and /compact,
	//    and avoids Source collision on the next turn.
	h, holders := newPiRPCFixture(t, nil)
	got := &reports{}
	h.opts.ChildMail = h.recordChildMail(got)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "openai/gpt-5", BackendPiRPC, "low"); err != nil {
		t.Fatal(err)
	}

	var (
		mu              sync.Mutex
		workerStreaming = false
		workerMessages  []map[string]any
		leadReplyText   = "lead turn 1"
	)
	h.holders.onInput = func(id string, data []byte, eof bool) {
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var req struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			}
			if json.Unmarshal([]byte(line), &req) != nil {
				continue
			}
			h.holders.mu.Lock()
			var sessRaw []byte
			if fh := h.holders.holders[id]; fh != nil {
				sessRaw = fh.session
			}
			h.holders.mu.Unlock()
			mu.Lock()
			isWorkerHolder := strings.Contains(string(sessRaw), `"kind":"agent-worker"`)
			wStreaming := workerStreaming
			wMsgs := slices.Clone(workerMessages)
			lText := leadReplyText
			mu.Unlock()

			switch req.Type {
			case "get_state":
				managed := holders.managedCompaction(id)
				streaming := false
				sid := "pi-lead-reattach"
				if isWorkerHolder {
					streaming = wStreaming
					sid = "pi-worker-reattach"
				}
				h.holders.out(id, jsonLine(map[string]any{
					"id": req.ID, "type": "response", "command": "get_state", "success": true,
					"data": map[string]any{"sessionId": sid, "isStreaming": streaming, "isCompacting": false, "wsManagedCompaction": managed, "autoCompactionEnabled": !managed},
				}))
			case "get_available_models":
				h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"get_available_models","success":true,"data":{"models":[]}}`)
			case "get_available_thinking_levels":
				h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"get_available_thinking_levels","success":true,"data":{"levels":["low"]}}`)
			case "set_model", "set_thinking_level":
				h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"`+req.Type+`","success":true}`)
			case "get_messages":
				h.holders.out(id, jsonLine(map[string]any{
					"id": req.ID, "type": "response", "command": "get_messages", "success": true,
					"data": map[string]any{"messages": wMsgs},
				}))
			case "prompt", "follow_up":
				h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"`+req.Type+`","success":true}`)
				if isWorkerHolder {
					mu.Lock()
					workerStreaming = true
					mu.Unlock()
					h.holders.out(id, `{"type":"agent_start"}`, `{"type":"turn_start"}`)
				} else {
					h.holders.out(id,
						`{"type":"agent_start"}`,
						`{"type":"turn_start"}`,
						`{"type":"message_start","message":{"role":"assistant"}}`,
						jsonLine(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": lText}}}}),
						`{"type":"agent_settled","aborted":false}`,
					)
				}
			case "get_session_stats":
				h.holders.out(id, `{"id":"`+req.ID+`","type":"response","command":"get_session_stats","success":true,"data":{"tokens":{"total":10},"cost":0.001}}`)
			}
		}
	}

	h.start()
	leadSt := h.lead(BackendPiRPC, LeadOptions{})
	h.send(leadSt.ID, "hello lead")
	h.idle(leadSt.ID)
	leadHolder := h.holder(leadSt.ID)
	holders.sessionFlags(t, leadHolder, h.record(leadSt.ID))

	// Wrap lead's holder ring so initial get_state and turn 1 records are dropped before restart,
	// retaining only the final record so replay reports a gap and completes.
	recsBefore := h.holders.records(leadHolder)
	h.holders.trim(leadHolder, recsBefore-1)
	h.restart()

	wstestutil.Wait(t, "reattached lead restores bgTasks=-1 and /compact command", func() (bool, string) {
		st := h.state(leadSt.ID)
		if !st.Process || st.Status != StatusIdle || st.BackgroundTasks != -1 {
			return false, fmt.Sprintf("process=%v status=%s bg=%d", st.Process, st.Status, st.BackgroundTasks)
		}
		snap := h.snapshot(leadSt.ID)
		hasCompact := slices.ContainsFunc(snap.Commands, func(c wslive.SlashCommand) bool { return c.Name == "compact" })
		return hasCompact, fmt.Sprintf("commands=%d", len(snap.Commands))
	})

	// Send another turn after wrapped reattach and verify ring gets a distinct non-colliding Source.
	mu.Lock()
	leadReplyText = "lead turn 2"
	mu.Unlock()
	h.send(leadSt.ID, "second lead turn")
	h.idle(leadSt.ID)
	var replySources []string
	wstestutil.Wait(t, "2 distinct reply Sources across wrapped reattach", func() (bool, string) {
		replySources = replySources[:0]
		for _, r := range h.ring(leadSt.ID) {
			if r.Kind == wslive.RingReply {
				replySources = append(replySources, r.Source)
			}
		}
		return len(replySources) >= 2 && replySources[0] != replySources[1], fmt.Sprintf("sources=%v", replySources)
	})

	// 3. End-to-end worker wrapped-ring reattach with TurnOpen recovers saved reply via get_messages.
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	spawnRes, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "worker task", Tier: BackendPiRPC + ".small", Authority: "workdir-write"})
	if err != nil {
		t.Fatalf("AgentSpawn pi-rpc worker: %v", err)
	}
	workerID := agentID(spawnRes.Address)
	workerHolder := h.holder(workerID)
	wstestutil.Wait(t, "pi-rpc worker has open turn", func() (bool, string) {
		rec := h.record(workerID)
		return rec.TurnOpen && rec.HolderSeq > 0, fmt.Sprintf("open=%v seq=%d", rec.TurnOpen, rec.HolderSeq)
	})
	holders.sessionFlags(t, workerHolder, h.record(workerID))
	startedAt := h.record(workerID).TurnStartedAt
	if startedAt == 0 {
		startedAt = time.Now().UnixMilli()
	}

	// Simulate worker finishing while daemon is down and holder ring wrapping past earlier turn records.
	mu.Lock()
	workerStreaming = false
	workerMessages = []map[string]any{
		{"role": "user", "timestamp": startedAt + 10, "content": "steered note"},
		{"role": "assistant", "timestamp": startedAt + 20, "stopReason": "stop", "content": []map[string]any{{"type": "text", "text": "recovered pi-rpc answer"}}},
	}
	mu.Unlock()
	h.holders.trim(workerHolder, h.holders.records(workerHolder)-1)
	h.restart()

	wstestutil.Wait(t, "pi-rpc worker recovers final answer after wrapped-ring reattach", func() (bool, string) {
		mails := got.lead()
		rec := h.record(workerID)
		return len(mails) == 1 && !rec.TurnOpen, fmt.Sprintf("mails=%+v open=%v", mails, rec.TurnOpen)
	})
	if m := got.lead()[0]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+workerID || m.env.Content != "recovered pi-rpc answer" || m.hold != nil {
		t.Fatalf("pi-rpc recovered child mail = %+v", m)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, workerID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "recovered pi-rpc answer" || strings.Contains(res.Error, "cannot reconcile RPC messages") {
		t.Fatalf("pi-rpc recovered Wait = %+v, err=%v", res, err)
	}
	if rec, st := h.record(workerID), h.state(workerID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || st.Holding {
		t.Fatalf("pi-rpc recovered state: open=%v holding=%v", rec.TurnOpen, st.Holding)
	}

	// 4. Direct unit checks: TurnRunning() aligns with m.inTurn (ignores standalone isCompacting)
	//    and recoveryReply preserves ErrorMessage when stopReason == "aborted".
	var directMu sync.Mutex
	var directState map[string]any
	var directMsgs []map[string]any
	directMapper := newPiRPCMapper("pi-direct", "", true)
	directStream := newStreamProcess(directMapper, pirpcProtocol{})
	directStream.child = &pirpcStubChild{
		onWrite: func(raw []byte) {
			var req struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			}
			if json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &req) != nil {
				return
			}
			directMu.Lock()
			st := directState
			msgs := slices.Clone(directMsgs)
			directMu.Unlock()
			var resp map[string]any
			switch req.Type {
			case "get_state":
				resp = map[string]any{"id": req.ID, "type": "response", "command": "get_state", "success": true, "data": st}
			case "get_messages":
				resp = map[string]any{"id": req.ID, "type": "response", "command": "get_messages", "success": true, "data": map[string]any{"messages": msgs}}
			}
			if resp != nil {
				line := jsonLine(resp)
				go directStream.feed([]byte(line), 0, false)
			}
		},
	}
	directProc := &pirpcProcess{streamProcess: directStream, m: directMapper, epoch: "e1", worker: true}

	directMu.Lock()
	directState = map[string]any{"sessionId": "pi-direct", "isStreaming": false, "isCompacting": true}
	directMu.Unlock()
	if running, err := directProc.TurnRunning(); err != nil || running {
		t.Fatalf("TurnRunning during standalone compaction (isStreaming=false, isCompacting=true) = (%v, %v), want (false, nil)", running, err)
	}

	directMu.Lock()
	directMsgs = []map[string]any{
		{"role": "assistant", "timestamp": int64(1500), "stopReason": "aborted", "errorMessage": "interrupted by user", "content": []map[string]any{{"type": "text", "text": "partial"}}},
	}
	directMu.Unlock()
	if msg, turnErr, _, err := directProc.recoveryReply(1000); err != nil || msg != "partial" || turnErr != "interrupted by user" {
		t.Fatalf("recoveryReply(aborted with errorMessage) = (%q, %q, %v), want (%q, %q, nil)", msg, turnErr, err, "partial", "interrupted by user")
	}

	directMu.Lock()
	directMsgs = []map[string]any{
		{"role": "assistant", "timestamp": int64(1500), "stopReason": "aborted", "content": []map[string]any{{"type": "text", "text": "quiet abort"}}},
	}
	directMu.Unlock()
	if msg, turnErr, _, err := directProc.recoveryReply(1000); err != nil || msg != "quiet abort" || turnErr != "" {
		t.Fatalf("recoveryReply(aborted without errorMessage) = (%q, %q, %v), want (%q, %q, nil)", msg, turnErr, err, "quiet abort", "")
	}

	directMu.Lock()
	directMsgs = []map[string]any{
		{"role": "assistant", "timestamp": int64(1500), "stopReason": "error", "content": []map[string]any{{"type": "text", "text": ""}}},
	}
	directMu.Unlock()
	if _, turnErr, _, err := directProc.recoveryReply(1000); err != nil || turnErr != "turn failed" {
		t.Fatalf("recoveryReply(error without errorMessage) = (%q, %v), want (%q, nil)", turnErr, err, "turn failed")
	}
}

type pirpcStubChild struct {
	onWrite func([]byte)
}

func (c *pirpcStubChild) name() string { return "pi-stub" }
func (c *pirpcStubChild) write(line []byte) error {
	if c.onWrite != nil {
		c.onWrite(line)
	}
	return nil
}
func (c *pirpcStubChild) kill()                {}
func (c *pirpcStubChild) stop(<-chan struct{}) {}
