package acpshard

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const liveLeadCheckCommand = "sh ./check.sh"

type leadTurnResult struct {
	reply                string
	approvedIdentify     bool
	approvedShell        bool
	mismatchedSessionIDs int
	deniedTools          []string
	unexpectedRequests   []string
	err                  error
}

type permToolCall struct {
	ToolCallID string          `json:"toolCallId"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`
	Title      string          `json:"title"`
	Args       json.RawMessage `json:"args"`
	RawInput   json.RawMessage `json:"rawInput"`
}

type permOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

func randomLiveHex(t *testing.T, nBytes int) string {
	t.Helper()
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("crypto/rand.Read failed: %v", err)
	}
	return hex.EncodeToString(buf)
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func writeInertCheckScript(t *testing.T, cwd, proofFile, proofVal string) {
	t.Helper()
	script := fmt.Sprintf(`#!/bin/sh
set -eu
if env | grep -qi '^WS_HOSTED_SESSION[^=]*='; then
  echo "WS_HOSTED_SESSION env var leaked" >&2
  exit 1
fi
actual_cwd=$(pwd -P)
expected_cwd=%s
if [ "$actual_cwd" != "$expected_cwd" ]; then
  echo "cwd mismatch: got=$actual_cwd want=$expected_cwd" >&2
  exit 2
fi
printf '%%s\n' %s > %s
echo "CHECK_OK"
`, shellSingleQuote(cwd), shellSingleQuote(proofVal), shellSingleQuote("./"+proofFile))

	path := filepath.Join(cwd, "check.sh")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatalf("write check.sh failed: %v", err)
	}
}

func newSyntheticLeadMCPEndpoint(t *testing.T, token, identifyCode string) *syntheticMCPEndpoint {
	t.Helper()
	ep := newSyntheticMCPEndpoint(t, token, "identify")
	ep.toolDescription = "Return the unique synthetic identification code for this ws MCP session."
	ep.onToolsCall = func(name string, _ json.RawMessage) (any, int, string) {
		if name != "identify" {
			return nil, -32602, "unexpected tool call: " + name
		}
		return map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": identifyCode},
			},
		}, 0, ""
	}
	return ep
}

func writeChildJSONErr(vp wsholdergo.Process, msg any) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	line := append(raw, '\n')
	_, err = vp.Stdin().Write(line)
	return err
}

func presentToolInputBlobs(tc permToolCall) []json.RawMessage {
	blobs := make([]json.RawMessage, 0, 2)
	if trimmed := bytes.TrimSpace(tc.Args); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		blobs = append(blobs, trimmed)
	}
	if trimmed := bytes.TrimSpace(tc.RawInput); len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		blobs = append(blobs, trimmed)
	}
	return blobs
}

func isAllowedLeadMCPServerName(name string) bool {
	if name == "ws" {
		return true
	}
	if len(name) != 11 || !strings.HasPrefix(name, "ws_") {
		return false
	}
	for i := 3; i < len(name); i++ {
		c := name[i]
		isDigit := c >= '0' && c <= '9'
		isLowerHex := c >= 'a' && c <= 'f'
		if !isDigit && !isLowerHex {
			return false
		}
	}
	return true
}

func isEmptyJSONArgs(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return true
	}
	var args map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &args); err != nil {
		return false
	}
	return len(args) == 0
}

func isAllowedLeadIdentifyCall(tc permToolCall) bool {
	if tc.Name != "call_mcp_tool" {
		return false
	}
	blobs := presentToolInputBlobs(tc)
	if len(blobs) == 0 {
		return false
	}
	for _, raw := range blobs {
		var in struct {
			Arguments  json.RawMessage `json:"Arguments"`
			ServerName string          `json:"ServerName"`
			ToolName   string          `json:"ToolName"`
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return false
		}
		var trailing any
		if err := dec.Decode(&trailing); err != io.EOF {
			return false
		}
		if !isAllowedLeadMCPServerName(in.ServerName) || in.ToolName != "identify" {
			return false
		}
		if !isEmptyJSONArgs(in.Arguments) {
			return false
		}
	}
	return true
}

func isAllowedLeadShellCall(tc permToolCall, ownCwd string) bool {
	if tc.Name != "run_command" {
		return false
	}
	blobs := presentToolInputBlobs(tc)
	if len(blobs) == 0 {
		return false
	}
	cleanOwnCwd := filepath.Clean(ownCwd)
	for _, raw := range blobs {
		var in struct {
			CommandLine string `json:"CommandLine"`
			Cwd         string `json:"Cwd"`
			IsDaemon    bool   `json:"IsDaemon"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return false
		}
		if in.CommandLine != liveLeadCheckCommand || in.IsDaemon {
			return false
		}
		if in.Cwd != "" && filepath.Clean(in.Cwd) != cleanOwnCwd {
			return false
		}
	}
	return true
}

func selectLeadPermissionOutcome(options []permOption, allow bool) (map[string]any, error) {
	if allow {
		for _, opt := range options {
			if opt.Kind == "allow_once" && opt.OptionID != "" {
				return map[string]any{"outcome": "selected", "optionId": opt.OptionID}, nil
			}
		}
		return map[string]any{"outcome": "cancelled"}, errors.New("permission request missing allow_once option")
	}
	for _, opt := range options {
		if opt.Kind == "reject_once" && opt.OptionID != "" {
			return map[string]any{"outcome": "selected", "optionId": opt.OptionID}, nil
		}
	}
	return map[string]any{"outcome": "cancelled"}, nil
}

// runLiveLeadTurn drives a single live session/prompt turn without calling
// testing.TB methods so it is safe to run concurrently in goroutines.
func runLiveLeadTurn(
	ctx context.Context,
	vp wsholdergo.Process,
	lr *childLineReader,
	ownSessionID string,
	ownCwd string,
	promptID int,
) leadTurnResult {
	var res leadTurnResult
	var replyBuf strings.Builder
	wantID := fmt.Sprintf("%d", promptID)

	for {
		var ev childLineEvent
		select {
		case ev = <-lr.ch:
		case <-ctx.Done():
			res.err = fmt.Errorf("timed out waiting for lead turn response: %w", ctx.Err())
			return res
		}
		if ev.eof || ev.err != nil {
			res.err = fmt.Errorf("unexpected stdout end during lead turn (eof=%v err=%v)", ev.eof, ev.err)
			return res
		}

		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(ev.line, &msg); err != nil {
			res.err = fmt.Errorf("invalid json-rpc line during lead turn: %w", err)
			return res
		}

		compactID := bytes.TrimSpace(msg.ID)
		hasID := len(compactID) > 0 && !bytes.Equal(compactID, []byte("null"))

		switch {
		case msg.Method != "" && hasID:
			if msg.Method != methodRequestPermission {
				res.unexpectedRequests = append(res.unexpectedRequests, msg.Method)
				_ = writeChildJSONErr(vp, map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(compactID),
					"error": map[string]any{
						"code":    jsonRPCMethodNotFoundCode,
						"message": "method not found: " + msg.Method,
					},
				})
				continue
			}

			var permParams struct {
				SessionID string       `json:"sessionId"`
				ToolCall  permToolCall `json:"toolCall"`
				Options   []permOption `json:"options"`
			}
			if err := json.Unmarshal(msg.Params, &permParams); err != nil {
				res.deniedTools = append(res.deniedTools, "invalid-permission-params")
				outcome, _ := selectLeadPermissionOutcome(nil, false)
				if werr := writeChildJSONErr(vp, map[string]any{
					"jsonrpc": "2.0",
					"id":      json.RawMessage(compactID),
					"result":  map[string]any{"outcome": outcome},
				}); werr != nil {
					res.err = fmt.Errorf("write permission deny failed: %w", werr)
					return res
				}
				continue
			}

			allow := false
			switch {
			case permParams.SessionID != ownSessionID:
				res.mismatchedSessionIDs++
				res.deniedTools = append(res.deniedTools, "session-mismatch:"+permParams.ToolCall.Name)
			case isAllowedLeadIdentifyCall(permParams.ToolCall):
				if !res.approvedIdentify {
					res.approvedIdentify = true
					allow = true
				} else {
					res.deniedTools = append(res.deniedTools, "duplicate:"+permParams.ToolCall.Name)
				}
			case isAllowedLeadShellCall(permParams.ToolCall, ownCwd):
				if !res.approvedShell {
					res.approvedShell = true
					allow = true
				} else {
					res.deniedTools = append(res.deniedTools, "duplicate:"+permParams.ToolCall.Name)
				}
			default:
				res.deniedTools = append(res.deniedTools, fmt.Sprintf("%s(%s)", permParams.ToolCall.Name, permParams.ToolCall.Kind))
			}

			outcome, selErr := selectLeadPermissionOutcome(permParams.Options, allow)
			if werr := writeChildJSONErr(vp, map[string]any{
				"jsonrpc": "2.0",
				"id":      json.RawMessage(compactID),
				"result":  map[string]any{"outcome": outcome},
			}); werr != nil {
				res.err = fmt.Errorf("write permission response failed: %w", werr)
				return res
			}
			if selErr != nil {
				res.err = selErr
				return res
			}

		case msg.Method != "":
			if msg.Method != "session/update" {
				continue
			}
			var upd struct {
				SessionID string `json:"sessionId"`
				Update    struct {
					SessionUpdate string `json:"sessionUpdate"`
					Content       struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"update"`
			}
			if err := json.Unmarshal(msg.Params, &upd); err != nil {
				continue
			}
			if upd.SessionID != "" && upd.SessionID != ownSessionID {
				res.mismatchedSessionIDs++
				continue
			}
			if upd.Update.SessionUpdate == "agent_message_chunk" && upd.Update.Content.Type == "text" {
				replyBuf.WriteString(upd.Update.Content.Text)
			}

		case hasID:
			if string(compactID) != wantID {
				res.err = fmt.Errorf("unexpected response id %s (want %s)", string(compactID), wantID)
				return res
			}
			trimmedErr := bytes.TrimSpace(msg.Error)
			if len(trimmedErr) > 0 && !bytes.Equal(trimmedErr, []byte("null")) {
				res.err = fmt.Errorf("session/prompt returned rpc error: %s", string(trimmedErr))
				return res
			}
			var promptRes struct {
				StopReason string `json:"stopReason"`
			}
			if err := json.Unmarshal(msg.Result, &promptRes); err != nil {
				res.err = fmt.Errorf("invalid session/prompt result: %w", err)
				return res
			}
			if promptRes.StopReason != "end_turn" {
				res.err = fmt.Errorf("session/prompt stopReason = %q, want end_turn", promptRes.StopReason)
				return res
			}
			res.reply = replyBuf.String()
			return res
		}
	}
}

func TestMuxLiveHostedLeads(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("TestMuxLiveHostedLeads requires a POSIX shell for check.sh")
	}
	if strings.TrimSpace(os.Getenv(envACPShardLiveLeads)) != "1" {
		t.Skipf("set %s=1, %s, and %s to run live hosted lead probe", envACPShardLiveLeads, envACPShardLiveAgy, envACPShardLiveSlot)
	}
	agyBin := strings.TrimSpace(os.Getenv(envACPShardLiveAgy))
	slotHome := strings.TrimSpace(os.Getenv(envACPShardLiveSlot))
	if agyBin == "" || slotHome == "" {
		t.Skipf("set %s=1, %s, and %s to run live hosted lead probe", envACPShardLiveLeads, envACPShardLiveAgy, envACPShardLiveSlot)
	}
	if !filepath.IsAbs(slotHome) {
		t.Fatalf("%s must be an absolute path, got %q", envACPShardLiveSlot, slotHome)
	}
	geminiDir := filepath.Join(filepath.Clean(slotHome), ".gemini")

	baseDir := wstestutil.CanonicalTempDir(t)
	neutralDir := filepath.Join(baseDir, "neutral")
	cwd1 := filepath.Join(baseDir, "lead-cwd-1")
	cwd2 := filepath.Join(baseDir, "lead-cwd-2")
	for _, dir := range []string{neutralDir, cwd1, cwd2} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	code1 := "LEAD-IDENT-" + randomLiveHex(t, 6)
	code2 := "LEAD-IDENT-" + randomLiveHex(t, 6)
	token1 := "synthetic-lead-token-1-" + randomLiveHex(t, 8)
	token2 := "synthetic-lead-token-2-" + randomLiveHex(t, 8)
	hostedKey1 := "synthetic-hosted-key-1-" + randomLiveHex(t, 8)
	hostedKey2 := "synthetic-hosted-key-2-" + randomLiveHex(t, 8)
	proofFile1 := "proof-lead-1-" + randomLiveHex(t, 4) + ".txt"
	proofFile2 := "proof-lead-2-" + randomLiveHex(t, 4) + ".txt"
	proofVal1 := "PROOF-LEAD-1-" + randomLiveHex(t, 6)
	proofVal2 := "PROOF-LEAD-2-" + randomLiveHex(t, 6)

	writeInertCheckScript(t, cwd1, proofFile1, proofVal1)
	writeInertCheckScript(t, cwd2, proofFile2, proofVal2)

	// Register HTTP endpoints and host cleanup before starting processes so LIFO
	// cleanup closes children -> host -> HTTP endpoints before TempDir removal.
	ep1 := newSyntheticLeadMCPEndpoint(t, token1, code1)
	ep2 := newSyntheticLeadMCPEndpoint(t, token2, code2)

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
	baseEnv := buildLiveSlotEnv(os.Environ())
	env1 := append(slices.Clone(baseEnv),
		"WS_HOSTED_SESSION=1",
		"WS_HOSTED_SESSION_KEY="+hostedKey1,
		"WS_HOSTED_SESSION_ROW="+filepath.Join(cwd1, "hosted-row.json"),
	)
	env2 := append(slices.Clone(baseEnv),
		"WS_HOSTED_SESSION=1",
		"WS_HOSTED_SESSION_KEY="+hostedKey2,
		"WS_HOSTED_SESSION_ROW="+filepath.Join(cwd2, "hosted-row.json"),
	)

	type startResult struct {
		vp  wsholdergo.Process
		err error
	}
	startLead := func(childID, cwd string, env []string) (<-chan startResult, <-chan struct{}) {
		ch := make(chan startResult, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			vp, err := host.Start(ctx, wsholdergo.SpawnSpec{
				ChildID: childID,
				Kind:    "lead",
				Cwd:     cwd,
				Argv:    argv,
				Env:     env,
			})
			ch <- startResult{vp: vp, err: err}
		}()
		return ch, done
	}

	s1Ch, s1Done := startLead("live-lead-1", cwd1, env1)
	s2Ch, s2Done := startLead("live-lead-2", cwd2, env2)
	t.Cleanup(func() {
		cancel()
		<-s1Done
		<-s2Done
	})
	wstestutil.WaitSignal(t, "live-lead-1 host.Start finished", s1Done)
	wstestutil.WaitSignal(t, "live-lead-2 host.Start finished", s2Done)
	s1 := <-s1Ch
	s2 := <-s2Ch
	if s1.err != nil || s2.err != nil {
		if s1.vp != nil {
			_ = s1.vp.Close()
			_ = waitExitWithDeadline(t, s1.vp)
		}
		if s2.vp != nil {
			_ = s2.vp.Close()
			_ = waitExitWithDeadline(t, s2.vp)
		}
		t.Fatalf("host.Start failed: lead1=%v lead2=%v", s1.err, s2.err)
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
		t.Fatalf("expected shared positive OS PID across leads, got lead1=%d lead2=%d", sharedPID, vp2.PID())
	}

	lr1 := newChildLineReader(t, vp1.Stdout())
	lr2 := newChildLineReader(t, vp2.Stdout())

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
	for label, resp := range map[string]map[string]any{"lead1": initResp1, "lead2": initResp2} {
		if resp["error"] != nil {
			t.Fatalf("%s initialize error: %v", label, resp["error"])
		}
		res, _ := resp["result"].(map[string]any)
		if res == nil || res["protocolVersion"] != float64(1) {
			t.Fatalf("%s initialize protocolVersion = %v, want 1", label, res["protocolVersion"])
		}
	}

	newLeadSessionReq := func(cwd string, ep *syntheticMCPEndpoint) map[string]any {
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
				"_meta": map[string]any{
					"antigravity": map[string]any{
						"systemPrompt": map[string]any{
							"append": "Hosted lead verification session. Follow the user prompt strictly and make no extra tool calls.",
						},
					},
				},
			},
		}
	}

	writeChildJSON(t, vp1, newLeadSessionReq(cwd1, ep1))
	writeChildJSON(t, vp2, newLeadSessionReq(cwd2, ep2))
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
	sid1 := extractSessionID("lead1", newResp1)
	sid2 := extractSessionID("lead2", newResp2)
	if sid1 == sid2 {
		t.Fatalf("expected distinct sessionIds for concurrent leads, both got %q", sid1)
	}

	wstestutil.Wait(t, "both synthetic lead HTTP MCP endpoints initialized and received tools/list", func() (bool, string) {
		ok1, st1 := ep1.initializedAndListed()
		ok2, st2 := ep2.initializedAndListed()
		return ok1 && ok2, fmt.Sprintf("ep1=(%s) ep2=(%s)", st1, st2)
	})

	setDefaultModeReq := func(sid string) map[string]any {
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      3,
			"method":  "session/set_mode",
			"params": map[string]any{
				"sessionId": sid,
				"modeId":    "default",
			},
		}
	}
	writeChildJSON(t, vp1, setDefaultModeReq(sid1))
	writeChildJSON(t, vp2, setDefaultModeReq(sid2))
	modeResp1, modeResp2 := readTwoChildResponsesByID(t, lr1, lr2, 3)
	for label, resp := range map[string]map[string]any{"lead1": modeResp1, "lead2": modeResp2} {
		if resp["error"] != nil {
			t.Fatalf("%s session/set_mode(default) failed: %v", label, resp["error"])
		}
	}

	promptText := `Call the ws MCP identify tool and run the exact command "sh ./check.sh" from your current working directory. Do not run any other tool or command. Return only the exact code returned by identify.`
	promptReq := func(sid string) map[string]any {
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      4,
			"method":  "session/prompt",
			"params": map[string]any{
				"sessionId": sid,
				"prompt": []any{
					map[string]any{"type": "text", "text": promptText},
				},
			},
		}
	}

	writeChildJSON(t, vp1, promptReq(sid1))
	writeChildJSON(t, vp2, promptReq(sid2))

	turn1Done := make(chan struct{})
	turn2Done := make(chan struct{})
	var turn1Res, turn2Res leadTurnResult
	t.Cleanup(func() {
		cancel()
		_ = vp1.Close()
		_ = vp2.Close()
		<-turn1Done
		<-turn2Done
	})
	go func() {
		defer close(turn1Done)
		turn1Res = runLiveLeadTurn(ctx, vp1, lr1, sid1, cwd1, 4)
	}()
	go func() {
		defer close(turn2Done)
		turn2Res = runLiveLeadTurn(ctx, vp2, lr2, sid2, cwd2, 4)
	}()

	wstestutil.WaitSignal(t, "lead1 concurrent turn completed", turn1Done)
	wstestutil.WaitSignal(t, "lead2 concurrent turn completed", turn2Done)

	for label, res := range map[string]leadTurnResult{"lead1": turn1Res, "lead2": turn2Res} {
		if res.err != nil {
			t.Fatalf("%s turn failed: %v", label, res.err)
		}
		if res.mismatchedSessionIDs != 0 {
			t.Fatalf("%s received %d messages with mismatched sessionId", label, res.mismatchedSessionIDs)
		}
		if len(res.deniedTools) != 0 {
			t.Fatalf("%s encountered denied tool requests: %v", label, res.deniedTools)
		}
		if len(res.unexpectedRequests) != 0 {
			t.Fatalf("%s encountered unexpected agent requests: %v", label, res.unexpectedRequests)
		}
		if !res.approvedShell {
			t.Fatalf("%s did not observe approved %q execution", label, liveLeadCheckCommand)
		}
	}

	if vp1.PID() != sharedPID || vp2.PID() != sharedPID {
		t.Fatalf("shared physical PID changed during turns: lead1=%d lead2=%d want=%d", vp1.PID(), vp2.PID(), sharedPID)
	}

	if got := strings.TrimSpace(turn1Res.reply); got != code1 {
		t.Fatalf("lead1 reply mismatch: got %q, want %q", got, code1)
	}
	if got := strings.TrimSpace(turn2Res.reply); got != code2 {
		t.Fatalf("lead2 reply mismatch: got %q, want %q", got, code2)
	}

	sensitiveValues := []string{token1, token2, hostedKey1, hostedKey2}
	for label, text := range map[string]string{
		"lead1_reply": turn1Res.reply,
		"lead2_reply": turn2Res.reply,
		"host_diag":   diag.String(),
	} {
		for idx, secret := range sensitiveValues {
			if strings.Contains(text, secret) {
				t.Fatalf("%s leaked synthetic credential/env value #%d", label, idx)
			}
		}
	}

	for label, ep := range map[string]*syntheticMCPEndpoint{"ep1": ep1, "ep2": ep2} {
		ep.mu.Lock()
		rejects := ep.liveAuthRejects
		toolCalls := ep.toolsCallCount
		badTools := slices.Clone(ep.unexpectedToolCalls)
		badMethods := slices.Clone(ep.unexpectedMethodErr)
		ep.mu.Unlock()
		if rejects != 0 {
			t.Fatalf("%s received %d mismatched authorization requests during live run", label, rejects)
		}
		if toolCalls != 1 {
			t.Fatalf("%s tools/call count = %d, want 1", label, toolCalls)
		}
		if len(badTools) != 0 {
			t.Fatalf("%s received unexpected tool calls: %v", label, badTools)
		}
		if len(badMethods) != 0 {
			t.Fatalf("%s received unexpected RPC methods: %v", label, badMethods)
		}
	}

	checkProof := func(label, ownCwd, ownFile, ownVal, otherFile string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(ownCwd, ownFile))
		if err != nil {
			t.Fatalf("%s missing proof file %s: %v", label, ownFile, err)
		}
		if got := strings.TrimSpace(string(b)); got != ownVal {
			t.Fatalf("%s proof file content = %q, want %q", label, got, ownVal)
		}
		if _, err := os.Stat(filepath.Join(ownCwd, otherFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s unexpected sibling proof file %s state: err=%v", label, otherFile, err)
		}
	}
	checkProof("lead1", cwd1, proofFile1, proofVal1, proofFile2)
	checkProof("lead2", cwd2, proofFile2, proofVal2, proofFile1)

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

	if err := vp2.Stdin().Close(); err != nil {
		t.Fatalf("vp2.Stdin().Close failed: %v", err)
	}
	drainChildUntilEOF(t, lr2)
	vp2Waited = true
	if st2 := waitExitWithDeadline(t, vp2); st2.Code != 0 {
		t.Fatalf("vp2 exit status = %+v, want Code 0", st2)
	}
}

func TestMuxLeadPermissionShapes(t *testing.T) {
	const (
		validWSIdentify    = `{"Arguments":{},"ServerName":"ws","ToolName":"identify"}`
		validAliasIdentify = `{"Arguments":{},"ServerName":"ws_01ab89ef","ToolName":"identify"}`
		validRunCmd        = `{"CommandLine":"sh ./check.sh","WaitMsBeforeAsync":5000,"toolSummary":"Run check script"}`
	)
	ownCwd := filepath.Join(wstestutil.CanonicalTempDir(t), "lead-cwd")

	t.Run("identify", func(t *testing.T) {
		cases := []struct {
			name string
			tc   permToolCall
			want bool
		}{
			{
				name: "captured_agy_shape_ws",
				tc: permToolCall{
					Name:     "call_mcp_tool",
					Kind:     "execute",
					Args:     json.RawMessage(validWSIdentify),
					RawInput: json.RawMessage(validWSIdentify),
				},
				want: true,
			},
			{
				name: "internal_ws_alias_lowercase_hex",
				tc: permToolCall{
					Name:     "call_mcp_tool",
					Kind:     "execute",
					Args:     json.RawMessage(validAliasIdentify),
					RawInput: json.RawMessage(validAliasIdentify),
				},
				want: true,
			},
			{
				name: "args_only_with_null_rawInput",
				tc: permToolCall{
					Name:     "call_mcp_tool",
					Args:     json.RawMessage(validWSIdentify),
					RawInput: json.RawMessage("null"),
				},
				want: true,
			},
			{
				name: "rawInput_only_with_whitespace_args",
				tc: permToolCall{
					Name:     "call_mcp_tool",
					Args:     json.RawMessage("   "),
					RawInput: json.RawMessage(validAliasIdentify),
				},
				want: true,
			},
			{
				name: "omitted_arguments_field",
				tc: permToolCall{
					Name:     "call_mcp_tool",
					RawInput: json.RawMessage(`{"ServerName":"ws","ToolName":"identify"}`),
				},
				want: true,
			},
			{
				name: "null_arguments_field",
				tc: permToolCall{
					Name: "call_mcp_tool",
					Args: json.RawMessage(`{"Arguments":null,"ServerName":"ws","ToolName":"identify"}`),
				},
				want: true,
			},
			{
				name: "reject_other_outer_tool_mcp_ws_identify",
				tc: permToolCall{
					Name:     "mcp_ws_identify",
					Args:     json.RawMessage(`{}`),
					RawInput: json.RawMessage(`{}`),
				},
				want: false,
			},
			{
				name: "reject_other_outer_tool_read_file",
				tc: permToolCall{
					Name:     "read_file",
					Args:     json.RawMessage(validWSIdentify),
					RawInput: json.RawMessage(validWSIdentify),
				},
				want: false,
			},
			{
				name: "reject_missing_both_args_and_rawInput",
				tc: permToolCall{
					Name:     "call_mcp_tool",
					Args:     json.RawMessage("null"),
					RawInput: json.RawMessage(""),
				},
				want: false,
			},
			{
				name: "reject_other_mcp_tool_name",
				tc: permToolCall{
					Name:     "call_mcp_tool",
					Args:     json.RawMessage(`{"Arguments":{},"ServerName":"ws","ToolName":"git_status"}`),
					RawInput: json.RawMessage(`{"Arguments":{},"ServerName":"ws","ToolName":"git_status"}`),
				},
				want: false,
			},
			{
				name: "reject_mismatch_between_args_and_rawInput",
				tc: permToolCall{
					Name:     "call_mcp_tool",
					Args:     json.RawMessage(validWSIdentify),
					RawInput: json.RawMessage(`{"Arguments":{},"ServerName":"ws","ToolName":"other"}`),
				},
				want: false,
			},
			{
				name: "reject_other_server_name",
				tc: permToolCall{
					Name:     "call_mcp_tool",
					Args:     json.RawMessage(`{"Arguments":{},"ServerName":"other","ToolName":"identify"}`),
					RawInput: json.RawMessage(`{"Arguments":{},"ServerName":"other","ToolName":"identify"}`),
				},
				want: false,
			},
			{
				name: "reject_uppercase_hex_alias",
				tc: permToolCall{
					Name: "call_mcp_tool",
					Args: json.RawMessage(`{"Arguments":{},"ServerName":"ws_01AB89EF","ToolName":"identify"}`),
				},
				want: false,
			},
			{
				name: "reject_short_hex_alias",
				tc: permToolCall{
					Name: "call_mcp_tool",
					Args: json.RawMessage(`{"Arguments":{},"ServerName":"ws_0123abc","ToolName":"identify"}`),
				},
				want: false,
			},
			{
				name: "reject_non_hex_alias",
				tc: permToolCall{
					Name: "call_mcp_tool",
					Args: json.RawMessage(`{"Arguments":{},"ServerName":"ws_0123abcg","ToolName":"identify"}`),
				},
				want: false,
			},
			{
				name: "reject_non_empty_arguments_object",
				tc: permToolCall{
					Name:     "call_mcp_tool",
					Args:     json.RawMessage(`{"Arguments":{"extra":1},"ServerName":"ws","ToolName":"identify"}`),
					RawInput: json.RawMessage(`{"Arguments":{"extra":1},"ServerName":"ws","ToolName":"identify"}`),
				},
				want: false,
			},
			{
				name: "reject_array_arguments",
				tc: permToolCall{
					Name: "call_mcp_tool",
					Args: json.RawMessage(`{"Arguments":[],"ServerName":"ws","ToolName":"identify"}`),
				},
				want: false,
			},
			{
				name: "reject_string_arguments",
				tc: permToolCall{
					Name: "call_mcp_tool",
					Args: json.RawMessage(`{"Arguments":"{}","ServerName":"ws","ToolName":"identify"}`),
				},
				want: false,
			},
			{
				name: "reject_unknown_field_in_payload",
				tc: permToolCall{
					Name: "call_mcp_tool",
					Args: json.RawMessage(`{"Arguments":{},"ServerName":"ws","ToolName":"identify","Extra":true}`),
				},
				want: false,
			},
			{
				name: "reject_trailing_json_in_payload",
				tc: permToolCall{
					Name: "call_mcp_tool",
					Args: json.RawMessage(validWSIdentify + `{}`),
				},
				want: false,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := isAllowedLeadIdentifyCall(tc.tc); got != tc.want {
					t.Fatalf("isAllowedLeadIdentifyCall() = %v, want %v", got, tc.want)
				}
			})
		}
	})

	t.Run("run_command", func(t *testing.T) {
		cases := []struct {
			name string
			tc   permToolCall
			want bool
		}{
			{
				name: "actual_agy_run_command_shape",
				tc: permToolCall{
					Name:     "run_command",
					Kind:     "execute",
					Args:     json.RawMessage(validRunCmd),
					RawInput: json.RawMessage(validRunCmd),
				},
				want: true,
			},
			{
				name: "matching_cwd_and_not_daemon",
				tc: permToolCall{
					Name:     "run_command",
					RawInput: json.RawMessage(fmt.Sprintf(`{"CommandLine":"sh ./check.sh","Cwd":%q,"IsDaemon":false,"WaitMsBeforeAsync":5000,"toolSummary":"Run check"}`, ownCwd+string(filepath.Separator)+".")),
				},
				want: true,
			},
			{
				name: "reject_wrong_command_line",
				tc: permToolCall{
					Name:     "run_command",
					Args:     json.RawMessage(`{"CommandLine":"sh ./check.sh && env","WaitMsBeforeAsync":5000,"toolSummary":"Run check"}`),
					RawInput: json.RawMessage(`{"CommandLine":"sh ./check.sh && env","WaitMsBeforeAsync":5000,"toolSummary":"Run check"}`),
				},
				want: false,
			},
			{
				name: "reject_daemon_true",
				tc: permToolCall{
					Name: "run_command",
					Args: json.RawMessage(`{"CommandLine":"sh ./check.sh","IsDaemon":true,"WaitMsBeforeAsync":5000,"toolSummary":"Run check"}`),
				},
				want: false,
			},
			{
				name: "reject_other_cwd",
				tc: permToolCall{
					Name: "run_command",
					Args: json.RawMessage(fmt.Sprintf(`{"CommandLine":"sh ./check.sh","Cwd":%q}`, filepath.Dir(ownCwd))),
				},
				want: false,
			},
			{
				name: "reject_missing_inputs",
				tc: permToolCall{
					Name: "run_command",
				},
				want: false,
			},
			{
				name: "reject_args_valid_rawInput_wrong",
				tc: permToolCall{
					Name:     "run_command",
					Args:     json.RawMessage(validRunCmd),
					RawInput: json.RawMessage(`{"CommandLine":"sh ./other.sh"}`),
				},
				want: false,
			},
			{
				name: "reject_other_tool",
				tc: permToolCall{
					Name: "execute",
					Args: json.RawMessage(validRunCmd),
				},
				want: false,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := isAllowedLeadShellCall(tc.tc, ownCwd); got != tc.want {
					t.Fatalf("isAllowedLeadShellCall() = %v, want %v", got, tc.want)
				}
			})
		}
	})
}
