package wsagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestRecordInjectedPromptBytesT0RoundTrip(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(Record{
		SchemaVersion:       recordSchemaVersion,
		ReplyID:             "lead-a",
		WSKey:               "ws-key",
		Root:                "/repo",
		InjectedPromptBytes: 1536,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"injected_prompt_bytes":1536`) {
		t.Fatalf("expected injected_prompt_bytes in JSON, got %s", raw)
	}

	// Zero value omits the field cleanly (T0).
	zeroRaw, err := json.Marshal(Record{SchemaVersion: recordSchemaVersion, ReplyID: "lead-z", WSKey: "ws-key", Root: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(zeroRaw), "injected_prompt_bytes") {
		t.Fatalf("expected zero InjectedPromptBytes to be omitted, got %s", zeroRaw)
	}

	// Unmarshaling with unknown fields preserves both InjectedPromptBytes and unknown members.
	withFuture := []byte(`{"schema_version":1,"reply_id":"lead-a","ws_session_key":"ws-key","root":"/repo","injected_prompt_bytes":2048,"future_field":"keep-me"}`)
	var decoded Record
	if err := json.Unmarshal(withFuture, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.InjectedPromptBytes != 2048 {
		t.Fatalf("InjectedPromptBytes = %d, want 2048", decoded.InjectedPromptBytes)
	}
	reencoded, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reencoded), `"injected_prompt_bytes":2048`) || !strings.Contains(string(reencoded), `"future_field":"keep-me"`) {
		t.Fatalf("round-trip lost fields: %s", reencoded)
	}
}

func TestInjectedPromptBytesClaudeLaunchAndResume(t *testing.T) {
	t.Parallel()
	manualText := "# Workflow Manual v1"
	h := newLeadHarness(t)
	h.opts.WSMCP = func(root string) (MCPCommand, error) {
		return MCPCommand{Command: "ws-mcp", Env: map[string]string{"WS_MCP_PROJECT_ROOT": root}}, nil
	}
	h.opts.LeadManual = func(_, _, _ string) (string, error) {
		return manualText, nil
	}
	h.start()

	id, holder := h.runLead("turn one")
	instrPath := filepath.Join(wsdashboard.SessionDir(h.dir, id), "instructions.md")
	rawV1, err := os.ReadFile(instrPath)
	if err != nil {
		t.Fatalf("read v1 instructions.md: %v", err)
	}
	if got := h.record(id).InjectedPromptBytes; got != len(rawV1) || got == 0 {
		t.Fatalf("launch InjectedPromptBytes = %d, want %d", got, len(rawV1))
	}

	h.holders.out(holder, turnLines("claude-sess-1", "u1", "first")...)
	h.idle(id)

	// Exit process, update manual, and resume on the same session ID.
	h.holders.exit(holder, 0)
	eventually(t, "claude process exit", func() bool { return !h.state(id).Process })

	manualText = "# Workflow Manual v2 — updated with additional guidance"
	h.send(id, "turn two")
	holder2 := h.holder(id)
	if holder2 == holder {
		t.Fatalf("expected new holder on resume")
	}
	rawV2, err := os.ReadFile(instrPath)
	if err != nil {
		t.Fatalf("read v2 instructions.md: %v", err)
	}
	if !strings.Contains(string(rawV2), manualText) {
		t.Fatalf("expected updated manual in instructions.md: v1=%d v2=%d", len(rawV1), len(rawV2))
	}
	if got := h.record(id).InjectedPromptBytes; got != len(rawV2) {
		t.Fatalf("resume InjectedPromptBytes = %d, want %d", got, len(rawV2))
	}

	// Verify web-research helper combines instructions.md + SystemPrompt.
	tmpFile := filepath.Join(t.TempDir(), "instructions.md")
	if err := os.WriteFile(tmpFile, []byte("file prompt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gotWeb := claudeInjectedPromptBytes(StartSpec{
		WebResearchOnly: true,
		Instructions:    tmpFile,
		SystemPrompt:    "  ephemeral web addition  ",
	})
	wantWeb := len("file prompt\n") + len("ephemeral web addition")
	if gotWeb != wantWeb {
		t.Fatalf("claudeInjectedPromptBytes(WebResearchOnly) = %d, want %d", gotWeb, wantWeb)
	}
}

func TestInjectedPromptBytesCodexLaunchAndResume(t *testing.T) {
	t.Parallel()
	manualText := "Codex manual v1"
	h, f := newCodexLeadHarness(t)
	h.opts.LeadManual = func(_, _, _ string) (string, error) {
		return manualText, nil
	}
	var mu sync.Mutex
	var captured []string
	baseAnswer := h.holders.acp
	h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
		if method == "thread/start" || method == "thread/resume" {
			var p struct {
				DeveloperInstructions string `json:"developerInstructions"`
			}
			_ = json.Unmarshal(params, &p)
			mu.Lock()
			captured = append(captured, p.DeveloperInstructions)
			mu.Unlock()
		}
		return baseAnswer(holder, method, params)
	}
	h.startAt(codexSyntheticEndpoint)

	st := h.lead(BackendCodex, LeadOptions{})
	id := st.ID
	f.replyID = id
	h.send(id, "hello codex")
	holder1 := h.holder(id)

	mu.Lock()
	if len(captured) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 thread/start capture, got %d", len(captured))
	}
	wantV1 := len(captured[0])
	first := captured[0]
	mu.Unlock()
	seed := *wsconfig.DefaultHarnessInstructions(BackendCodex).Text
	if strings.Count(first, seed) != 1 || !strings.Contains(first, manualText) {
		t.Fatalf("expected the manual and one harness default on thread/start: %q", first)
	}
	before := h.record(id).AppliedInstructions
	if before == nil || before.HolderID != holder1 {
		t.Fatalf("fresh launch evidence = %+v", before)
	}
	editInstructions(t, h.opts.Config, BackendCodex, `{"text":"pending edit"}`)
	h.runner.ReloadGlobalConfig()
	checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsPendingHarness)
	if got := h.record(id).InjectedPromptBytes; got != wantV1 {
		t.Fatalf("codex launch InjectedPromptBytes = %d, want %d", got, wantV1)
	}

	h.holders.out(holder1, codexSyntheticEnd("t1", "done", "completed"))
	h.idle(id)
	h.holders.exit(holder1, 0)
	eventually(t, "codex process exit", func() bool { return !h.state(id).Process })

	manualText = "Codex manual v2 — expanded instructions for resume"
	h.send(id, "resume codex")
	_ = h.holder(id)

	mu.Lock()
	if len(captured) != 2 {
		mu.Unlock()
		t.Fatalf("expected 2 developerInstructions captures, got %d", len(captured))
	}
	wantV2 := len(captured[1])
	hasUpdatedManual := strings.Contains(captured[1], manualText)
	resumed := captured[1]
	mu.Unlock()
	if strings.Contains(resumed, seed) || strings.Contains(resumed, "pending edit") {
		t.Fatalf("thread/resume resent harness instructions: %q", resumed)
	}
	after := h.record(id)
	if after.HolderID == holder1 || after.AppliedInstructions == nil || *after.AppliedInstructions != *h.runner.bindInstructions(before, after.HolderID) {
		t.Fatalf("resume lost the original evidence: %+v", after.AppliedInstructions)
	}
	checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsPendingHarness)
	if !hasUpdatedManual {
		t.Fatalf("expected updated manual in resumed developerInstructions: v1=%d v2=%d", wantV1, wantV2)
	}
	if got := h.record(id).InjectedPromptBytes; got != wantV2 {
		t.Fatalf("codex resume InjectedPromptBytes = %d, want %d", got, wantV2)
	}
}

func TestInjectedPromptBytesAgyLaunchResumeAndExecCutover(t *testing.T) {
	t.Parallel()
	manualText := "Agy manual v1"
	h, f := newAgyCutoverHarness(t)
	h.opts.LeadManual = func(_, _, _ string) (string, error) {
		return manualText, nil
	}
	h.startAt("http://127.0.0.1:1")

	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	h.send(id, "hello agy")
	holder1 := h.holder(id)
	eventually(t, "agy first prompt", func() bool { return len(agyPromptIDs(h, holder1)) == 1 })

	news := h.holders.acpInputs(holder1, "session/new")
	if len(news) != 1 {
		t.Fatalf("expected 1 session/new, got %d", len(news))
	}
	appendV1, _ := acpField(t, news[0], "_meta", "antigravity", "systemPrompt", "append").(string)
	if !strings.Contains(appendV1, agyExecCutoverInstruction) {
		t.Fatalf("expected exec-cutover text in agy append prompt: %q", appendV1)
	}
	rawInstrV1, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, id), "instructions.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(appendV1) <= len(rawInstrV1) {
		t.Fatalf("expected agy appendText (%d) to include dialect cutover beyond instructions.md (%d)", len(appendV1), len(rawInstrV1))
	}
	if got := h.record(id).InjectedPromptBytes; got != len(appendV1) {
		t.Fatalf("agy launch InjectedPromptBytes = %d, want %d", got, len(appendV1))
	}

	h.holders.out(holder1, `{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"`+agyPromptIDs(h, holder1)[0]+`"}`)
	h.idle(id)
	h.holders.exit(holder1, 0)
	eventually(t, "agy process exit", func() bool { return !h.state(id).Process })

	manualText = "Agy manual v2 — updated persona and workflow manual"
	h.send(id, "resume agy")
	holder2 := h.holder(id)
	eventually(t, "agy resume prompt", func() bool { return len(agyPromptIDs(h, holder2)) == 1 })

	resumes := h.holders.acpInputs(holder2, "session/resume")
	if len(resumes) != 1 {
		t.Fatalf("expected 1 session/resume, got %d", len(resumes))
	}
	appendV2, _ := acpField(t, resumes[0], "_meta", "antigravity", "systemPrompt", "append").(string)
	if !strings.Contains(appendV2, manualText) {
		t.Fatalf("expected updated manual in resumed agy append prompt: v1=%d v2=%d", len(appendV1), len(appendV2))
	}
	if got := h.record(id).InjectedPromptBytes; got != len(appendV2) {
		t.Fatalf("agy resume InjectedPromptBytes = %d, want %d", got, len(appendV2))
	}
}

func newInstructionPiHarness(t *testing.T) *leadHarness {
	t.Helper()
	sharedMgr := wspiruntime.NewManager(wspiruntime.Options{CacheRoot: t.TempDir()})
	h := newLeadHarness(t)
	h.opts.PiRuntime = sharedMgr
	piReg := BuiltinBackendRegistrations()[BackendPiRPC]
	piReg.Backend = PiRPCBackend{Runtime: sharedMgr, Command: fakeHarness("pi")}
	h.opts.Backends[BackendPiRPC] = piReg
	h.opts.WSMCP = func(root string) (MCPCommand, error) {
		return MCPCommand{Command: "ws-mcp", Env: map[string]string{"WS_MCP_PROJECT_ROOT": root}}, nil
	}
	h.holders.onInput = func(id string, data []byte, _ bool) {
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
				h.holders.out(id, jsonLine(map[string]any{
					"id": req.ID, "type": "response", "command": "get_state", "success": true,
					"data": map[string]any{"sessionId": "pi-sess-1", "isStreaming": false, "isCompacting": false},
				}))
			case "get_available_models":
				h.holders.out(id, jsonLine(map[string]any{
					"id": req.ID, "type": "response", "command": "get_available_models", "success": true,
					"data": map[string]any{"models": []any{}},
				}))
			case "get_available_thinking_levels":
				h.holders.out(id, jsonLine(map[string]any{
					"id": req.ID, "type": "response", "command": "get_available_thinking_levels", "success": true,
					"data": map[string]any{"levels": []string{"low", "medium", "high"}},
				}))
			case "prompt":
				h.holders.out(id,
					jsonLine(map[string]any{"id": req.ID, "type": "response", "command": "prompt", "success": true}),
					`{"type":"agent_start"}`,
					`{"type":"turn_start"}`,
					`{"type":"message_start","message":{"role":"assistant"}}`,
					jsonLine(map[string]any{"type": "message_end", "message": map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "done"}}}}),
					`{"type":"agent_settled","aborted":false}`,
				)
			}
		}
	}
	return h
}

func TestInjectedPromptBytesPiRPCLaunchAndResume(t *testing.T) {
	t.Parallel()
	manualText := "PiRPC manual v1"
	h := newInstructionPiHarness(t)
	h.opts.LeadManual = func(_, _, _ string) (string, error) {
		return manualText, nil
	}
	h.startAt("http://127.0.0.1:1")

	id := h.lead(BackendPiRPC, LeadOptions{}).ID
	h.send(id, "hello pi")
	holder1 := h.holder(id)
	h.idle(id)
	instrPath := filepath.Join(wsdashboard.SessionDir(h.dir, id), "instructions.md")
	rawV1, err := os.ReadFile(instrPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := h.record(id).InjectedPromptBytes; got != len(rawV1) || got == 0 {
		t.Fatalf("pi-rpc launch InjectedPromptBytes = %d, want %d", got, len(rawV1))
	}

	h.holders.exit(holder1, 0)
	eventually(t, "pi-rpc process exit", func() bool { return !h.state(id).Process })

	manualText = "PiRPC manual v2 — expanded for resumed session"
	h.send(id, "resume pi")
	_ = h.holder(id)
	h.idle(id)
	rawV2, err := os.ReadFile(instrPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawV2), manualText) {
		t.Fatalf("expected updated manual in instructions.md: v1=%d v2=%d", len(rawV1), len(rawV2))
	}
	if got := h.record(id).InjectedPromptBytes; got != len(rawV2) {
		t.Fatalf("pi-rpc resume InjectedPromptBytes = %d, want %d", got, len(rawV2))
	}

	// Verify ephemeral/inline SystemPrompt addition.
	tmpFile := filepath.Join(t.TempDir(), "instructions.md")
	if err := os.WriteFile(tmpFile, []byte("pi file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gotInline := pirpcInjectedPromptBytes(StartSpec{Instructions: tmpFile, SystemPrompt: "  inline pi addition  "})
	if wantInline := len("pi file\n") + len("inline pi addition"); gotInline != wantInline {
		t.Fatalf("pirpcInjectedPromptBytes = %d, want %d", gotInline, wantInline)
	}
}

func TestInjectedPromptBytesWerkLaunchWorkerAndPermissionChange(t *testing.T) {
	t.Parallel()
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		werkMessage("lead turn"),
		werkMessage("lead turn read-only"),
		werkMessage("worker turn"),
	}}
	h, _, reports := werkHarness(t, model)
	writeWerkSkill(t, filepath.Join(h.root, ".agents", "skills", "local"), "local", "local skill summary", "body")

	// Lead launch + first turn: Record.InjectedPromptBytes must match exact req.Instructions bytes (including skill prompt).
	leadID := h.lead(BackendWerk, LeadOptions{Model: "vendor/some-model", PermissionLevel: PermissionFull, PermissionFullAck: true, permissionUser: true}).ID
	h.send(leadID, "hello werk lead")
	h.idle(leadID)

	model.mu.Lock()
	if len(model.reqs) < 1 {
		model.mu.Unlock()
		t.Fatal("expected werk lead model request")
	}
	leadReqInstructions := model.reqs[0].Instructions
	leadReqBytes := len(leadReqInstructions)
	model.mu.Unlock()
	if !strings.Contains(leadReqInstructions, "local skill summary") {
		t.Fatalf("expected werk skill index in req.Instructions: %q", leadReqInstructions)
	}
	if got := werkRecord(t, h, leadID).InjectedPromptBytes; got != leadReqBytes || got == 0 {
		t.Fatalf("werk lead InjectedPromptBytes = %d, want exact req.Instructions len %d", got, leadReqBytes)
	}

	// In-stream permission mode change updates werkLoop.injectedPromptBytes() to match the next turn's req.Instructions.
	c := h.runner.conv(leadID)
	var updatedBytes int
	var modeErr error
	c.do(func() {
		modeErr = controlsFor(c.proc).setPermissionMode(werkModeReadOnly)
		if modeErr == nil {
			updatedBytes = c.proc.(injectedPromptSizer).injectedPromptBytes()
		}
	})
	if modeErr != nil {
		t.Fatalf("SetPermissionMode: %v", modeErr)
	}
	h.send(leadID, "hello read-only")
	h.idle(leadID)

	model.mu.Lock()
	if len(model.reqs) < 2 {
		model.mu.Unlock()
		t.Fatal("expected second werk lead model request")
	}
	readOnlyReqBytes := len(model.reqs[1].Instructions)
	model.mu.Unlock()
	if updatedBytes != readOnlyReqBytes {
		t.Fatalf("werkLoop.injectedPromptBytes() after authority change = %d, want %d", updatedBytes, readOnlyReqBytes)
	}
	if updatedBytes == leadReqBytes {
		t.Fatalf("expected read-only authority preamble byte count (%d) to differ from full (%d)", updatedBytes, leadReqBytes)
	}

	// Worker launch: Record.InjectedPromptBytes must match exact worker req.Instructions bytes.
	workerID := spawnWerk(t, h, string(PermissionWorkdirWrite))
	eventually(t, "werk worker report", func() bool { return len(reports.list()) >= 1 && model.requestCount() >= 3 })

	model.mu.Lock()
	workerReqBytes := len(model.reqs[2].Instructions)
	model.mu.Unlock()
	if got := werkRecord(t, h, workerID).InjectedPromptBytes; got != workerReqBytes || got == 0 {
		t.Fatalf("werk worker InjectedPromptBytes = %d, want exact req.Instructions len %d", got, workerReqBytes)
	}
}

func TestInjectedPromptBytesRotationAndFailedSwitchRollback(t *testing.T) {
	h, codexF := newCodexLeadHarness(t)
	agyF := &agyFake{h: h}
	agyReg := BuiltinBackendRegistrations()[BackendAgy]
	agyReg.Backend = AgyBackend{Command: fakeHarness("agy")}
	agyReg.ExecCutover = nil
	h.opts.Backends[BackendAgy] = agyReg
	h.opts.AgyLogDir = t.TempDir()

	codexAnswer := codexF.answer
	var failAgyOpen bool
	var mu sync.Mutex
	var codexDevInstr, agyAppendText string
	h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
		switch method {
		case "thread/start", "thread/resume":
			var p struct {
				DeveloperInstructions string `json:"developerInstructions"`
			}
			_ = json.Unmarshal(params, &p)
			mu.Lock()
			codexDevInstr = p.DeveloperInstructions
			mu.Unlock()
			return codexAnswer(holder, method, params)
		case "model/list", "turn/start", "turn/steer", "turn/interrupt", "thread/compact/start", "thread/read":
			return codexAnswer(holder, method, params)
		case "initialize":
			spawn := h.holders.spawned(holder)
			if len(spawn.Argv) > 0 && strings.Contains(spawn.Argv[0], "codex") {
				return codexAnswer(holder, method, params)
			}
			return agyF.answer(holder, method, params)
		case "session/new", "session/resume":
			mu.Lock()
			fail := failAgyOpen
			mu.Unlock()
			if fail {
				return "", "simulated agy open failure", true
			}
			var p struct {
				Meta struct {
					Antigravity struct {
						SystemPrompt struct {
							Append string `json:"append"`
						} `json:"systemPrompt"`
					} `json:"antigravity"`
				} `json:"_meta"`
			}
			_ = json.Unmarshal(params, &p)
			mu.Lock()
			agyAppendText = p.Meta.Antigravity.SystemPrompt.Append
			mu.Unlock()
			return agyF.answer(holder, method, params)
		default:
			return agyF.answer(holder, method, params)
		}
	}
	h.opts.LeadManual = func(backend, _, _ string) (string, error) {
		if backend == BackendAgy {
			return "Agy-specific manual with much longer instructions for rotation test", nil
		}
		return "Codex short manual", nil
	}
	// Use the same model ID on both harnesses to catch cross-harness reuse.
	const model = "gemini-3.8-flash"
	editInstructions(t, h.opts.Config, BackendCodex, `{"text":"source-base","models":{"gemini-3.8-flash":{"text":"source-model"}}}`)
	editInstructions(t, h.opts.Config, BackendAgy, `{"text":"target-base","models":{"gemini-3.8-flash":{"text":"target-model"}}}`)
	h.startAt(codexSyntheticEndpoint)

	id := h.lead(BackendCodex, LeadOptions{Model: model}).ID
	codexF.replyID = id
	agyF.replyID = id
	h.send(id, "first turn on codex")
	holder1 := h.holder(id)
	h.holders.out(holder1, codexSyntheticEnd("t1", "done", "completed"))
	h.idle(id)

	mu.Lock()
	source := codexDevInstr
	wantCodexBytes := len(source)
	mu.Unlock()
	checkInstructionLaunch(t, h, id, BackendCodex, model, source, "source-base", "source-model")
	beforeSwitch := h.record(id)
	if strings.Contains(source, "target-") {
		t.Fatalf("target instructions on source: %q", source)
	}
	if got := h.record(id).InjectedPromptBytes; got != wantCodexBytes || got == 0 {
		t.Fatalf("initial codex InjectedPromptBytes = %d, want %d", got, wantCodexBytes)
	}

	// Failed switch rotation must roll back InjectedPromptBytes to codex's value.
	mu.Lock()
	failAgyOpen = true
	mu.Unlock()
	target := HarnessSwitchSpec{Backend: BackendAgy, Model: model}
	if err := h.runner.SwitchHarness(context.Background(), id, target); err == nil {
		t.Fatal("expected SwitchHarness to fail when agy session/new errors")
	}
	if got := h.record(id).InjectedPromptBytes; got != wantCodexBytes {
		t.Fatalf("failed switch did not roll back InjectedPromptBytes: got %d, want %d", got, wantCodexBytes)
	}

	if rec := h.record(id); rec.Backend != BackendCodex || rec.HolderID != "" || rec.AppliedInstructions == nil || *rec.AppliedInstructions != *beforeSwitch.AppliedInstructions {
		t.Fatalf("failed switch changed the source evidence: %+v", rec.AppliedInstructions)
	}
	// Successful switch rotation updates InjectedPromptBytes to agy's exact append length.
	mu.Lock()
	failAgyOpen = false
	mu.Unlock()
	if err := h.runner.SwitchHarness(context.Background(), id, target); err != nil {
		t.Fatalf("SwitchHarness(codex -> agy): %v", err)
	}
	mu.Lock()
	destination := agyAppendText
	wantAgyBytes := len(destination)
	mu.Unlock()
	checkInstructionLaunch(t, h, id, BackendAgy, model, destination, "target-base", "target-model")
	if strings.Contains(destination, "source-") || strings.Contains(destination, "Codex short manual") {
		t.Fatalf("source instructions on target: %q", destination)
	}
	if wantAgyBytes == 0 || wantAgyBytes == wantCodexBytes {
		t.Fatalf("expected distinct agy prompt bytes: codex=%d agy=%d", wantCodexBytes, wantAgyBytes)
	}
	if got := h.record(id).InjectedPromptBytes; got != wantAgyBytes {
		t.Fatalf("rotated agy InjectedPromptBytes = %d, want %d", got, wantAgyBytes)
	}
	h.send(id, "follow up on agy")
	restored := agyPromptTexts(h, h.record(id).HolderID)
	if len(restored) != 1 || !strings.Contains(restored[0], "first turn on codex") ||
		strings.Contains(restored[0], "source-") || strings.Contains(restored[0], "target-") {
		t.Fatalf("expected restored dialog without launch instructions: %q", restored)
	}
	// Stop background persistence before measuring the resident projection.
	h.runner.Close()
	// Verify AgentRecord projection carries the rotated value with zero file I/O.
	before := wsstate.FileIOCounters()["file_io_total"]
	snap, ok := h.runner.AgentRecord(id)
	if !ok || snap.InjectedPromptBytes != wantAgyBytes {
		t.Fatalf("AgentRecord().InjectedPromptBytes = %d (ok=%v), want %d", snap.InjectedPromptBytes, ok, wantAgyBytes)
	}
	if delta := wsstate.FileIOCounters()["file_io_total"] - before; delta != 0 {
		t.Fatalf("AgentRecord performed %d file operations", delta)
	}
}

// A daemon restart reattaches without measuring a new launch prompt.
func TestInjectedPromptBytesClaudeReattachPermissionChange(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t).start()
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	before := h.record(id)
	want := before.InjectedPromptBytes
	editInstructions(t, h.opts.Config, BackendClaude, `{"text":"next launch only"}`)
	if want <= 0 {
		t.Fatal("expected nonempty launch prompt")
	}
	h.restart()
	eventually(t, "holder replay complete", func() bool {
		c := h.runner.conv(id)
		ready := false
		c.do(func() { ready = c.proc != nil && !c.replaying && !c.turn })
		return ready
	})
	if got := h.record(id).AppliedInstructions; got == nil || before.AppliedInstructions == nil || *got != *before.AppliedInstructions {
		t.Fatalf("reattach changed launch evidence: %+v, want %+v", got, before.AppliedInstructions)
	}
	checkInstructionStatus(t, h.runner, id, wsdashboard.InstructionsPendingHarness)
	if _, err := h.runner.SetPermissionMode(id, "plan"); err != nil {
		t.Fatal(err)
	}
	h.quiesce(id)
	if h.record(id).HolderID != holder {
		t.Fatal("permission change replaced live holder")
	}
	controls := h.controls(holder)
	raw, _ := json.Marshal(controls)
	if !strings.Contains(string(raw), "set_permission_mode") {
		t.Fatalf("missing permission control: %s", raw)
	}
	if got := h.record(id).InjectedPromptBytes; got != want {
		t.Fatalf("record bytes = %d, want %d", got, want)
	}
	snap, ok := h.runner.AgentRecord(id)
	if !ok || snap.InjectedPromptBytes != want {
		t.Fatalf("projection = %+v, ok=%v; want %d bytes", snap, ok, want)
	}
}
