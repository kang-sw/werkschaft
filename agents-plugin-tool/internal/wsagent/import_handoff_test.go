package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsclaudeimport"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wspiruntime"
)

const (
	importRouteNudgeNative     = "Use the harness's own file-read tool with a bounded offset/limit window."
	importRouteNudgeDirectFS   = "Use the ws/fs.read tool with bounded line offset/limit."
	importRouteNudgeCodeModeFS = "Use ws.fs.read({...}) inside the ws/do tool with bounded line offset/limit."
)

func seedTestImportFiles(t *testing.T, sessionDir, workspace string) (wsclaudeimport.ImportHandoff, []byte) {
	t.Helper()
	partName := wsclaudeimport.SnapshotPartName(1)
	snapshotContent := []byte(`{"type":"user","message":{"role":"user","content":"restore auth middleware"}}` + "\n" +
		`{"type":"assistant","message":{"role":"assistant","content":"working on token validation"}}` + "\n")
	if err := os.WriteFile(filepath.Join(sessionDir, partName), snapshotContent, 0o600); err != nil {
		t.Fatalf("write snapshot part: %v", err)
	}
	pre := wsclaudeimport.Preprocessed{
		SessionID:  "claude-src-sess-42",
		Cwd:        workspace,
		SourceSize: int64(len(snapshotContent)),
		Caveats:    []string{"preprocessed caveat"},
	}
	sum := wsclaudeimport.Summary{
		GoalAndContext:           "Migrate auth middleware to JWT verification",
		CurrentWork:              "Updating token expiry checks in auth.go",
		Decisions:                []string{"Use RS256 for service tokens"},
		FilesAndArtifacts:        []string{"internal/auth/verify.go"},
		OpenQuestionsOrNextSteps: []string{"Add clock-skew unit test"},
		Caveats:                  []string{"summary caveat"},
	}
	h := wsclaudeimport.NewHandoff(pre, sum, workspace, []string{partName}, time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC))
	if err := wsclaudeimport.WriteHandoff(sessionDir, h); err != nil {
		t.Fatalf("WriteHandoff: %v", err)
	}
	return h, snapshotContent
}

func assertRenderedHandoff(t *testing.T, got string, h wsclaudeimport.ImportHandoff, sessionDir, wantRouteNudge string) {
	t.Helper()
	absDir, err := filepath.Abs(sessionDir)
	if err != nil {
		absDir = sessionDir
	}
	wantParts := []string{
		"## Imported conversation",
		h.GoalAndContext,
		h.CurrentWork,
		h.Decisions[0],
		h.FilesAndArtifacts[0],
		h.OpenQuestionsOrNextSteps[0],
		h.Caveats[0],
		filepath.Join(absDir, h.SnapshotPaths[0]),
		wantRouteNudge,
	}
	for _, want := range wantParts {
		if !strings.Contains(got, want) {
			t.Fatalf("composed instructions missing %q\ngot:\n%s", want, got)
		}
	}
}

func TestImportHandoffDeliveryClaudeNativeAndFSCutover(t *testing.T) {
	t.Parallel()
	for _, fsCutover := range []bool{false, true} {
		name := "native-reads"
		wantNudge := importRouteNudgeNative
		if fsCutover {
			name = "fs-cutover"
			wantNudge = importRouteNudgeDirectFS
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newLeadHarness(t)
			h.opts.WSMCP = func(root string) (MCPCommand, error) {
				return MCPCommand{Command: "ws-mcp", Env: map[string]string{"WS_MCP_PROJECT_ROOT": root}}, nil
			}
			if fsCutover {
				claude := h.opts.Backends[BackendClaude]
				claude.FSCutover = BuiltinBackendRegistrations()[BackendClaude].FSCutover
				h.opts.Backends[BackendClaude] = claude
				seedHarnessVersions(t, h, map[string]string{BackendClaude: claude.FSCutover.Since})
				writeOverrides(t, filepath.Join(h.opts.Config.ConfigHome, "config.json"), map[string]string{
					wsconfig.ItemFSNativeToolRemoval: "true",
				})
				h.startAt("http://127.0.0.1:1")
			} else {
				h.start()
			}

			st := h.lead(BackendClaude, LeadOptions{})
			sessionDir := wsdashboard.SessionDir(h.dir, st.ID)
			handoff, _ := seedTestImportFiles(t, sessionDir, h.root)

			h.send(st.ID, "continue imported work")
			holder := h.holder(st.ID)
			h.holders.out(holder, turnLines("claude-import-1", "u1", "ok")...)
			h.idle(st.ID)

			rec := h.record(st.ID)
			if fsCutover && rec.NativeReadsRemovedHolder != holder {
				t.Fatalf("expected FS cutover active (NativeReadsRemovedHolder=%q, want %q)", rec.NativeReadsRemovedHolder, holder)
			}
			if !fsCutover && rec.NativeReadsRemovedHolder != "" {
				t.Fatalf("expected native reads kept, got NativeReadsRemovedHolder=%q", rec.NativeReadsRemovedHolder)
			}

			rawInstr, err := os.ReadFile(filepath.Join(sessionDir, "instructions.md"))
			if err != nil {
				t.Fatalf("read instructions.md: %v", err)
			}
			assertRenderedHandoff(t, string(rawInstr), handoff, sessionDir, wantNudge)
		})
	}
}

func TestImportHandoffDeliveryCodex(t *testing.T) {
	t.Parallel()
	h, f := newCodexLeadHarness(t)
	var mu sync.Mutex
	var devInstructions string
	baseAnswer := h.holders.acp
	h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
		if method == "thread/start" {
			var p struct {
				DeveloperInstructions string `json:"developerInstructions"`
			}
			_ = json.Unmarshal(params, &p)
			mu.Lock()
			devInstructions = p.DeveloperInstructions
			mu.Unlock()
		}
		return baseAnswer(holder, method, params)
	}
	h.startAt(codexSyntheticEndpoint)

	st := h.lead(BackendCodex, LeadOptions{})
	f.replyID = st.ID
	sessionDir := wsdashboard.SessionDir(h.dir, st.ID)
	handoff, _ := seedTestImportFiles(t, sessionDir, h.root)

	h.send(st.ID, "hello codex")
	holder := h.holder(st.ID)
	h.holders.out(holder, codexSyntheticEnd("t1", "done", "completed"))
	h.idle(st.ID)

	mu.Lock()
	got := devInstructions
	mu.Unlock()
	assertRenderedHandoff(t, got, handoff, sessionDir, importRouteNudgeDirectFS)
}

func TestImportHandoffDeliveryAgy(t *testing.T) {
	t.Parallel()
	h, f := newAgyCutoverHarness(t)
	h.startAt("http://127.0.0.1:1")

	st := h.lead(BackendAgy, LeadOptions{})
	f.replyID = st.ID
	sessionDir := wsdashboard.SessionDir(h.dir, st.ID)
	handoff, _ := seedTestImportFiles(t, sessionDir, h.root)

	h.send(st.ID, "hello agy")
	holder := h.holder(st.ID)
	eventually(t, "agy first prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })

	news := h.holders.acpInputs(holder, "session/new")
	if len(news) != 1 {
		t.Fatalf("expected 1 session/new, got %d", len(news))
	}
	appendText, _ := acpField(t, news[0], "_meta", "antigravity", "systemPrompt", "append").(string)
	assertRenderedHandoff(t, appendText, handoff, sessionDir, importRouteNudgeCodeModeFS)
}

func TestImportHandoffDeliveryPiRPC(t *testing.T) {
	t.Parallel()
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
					"data": map[string]any{"sessionId": "pi-import-1", "isStreaming": false, "isCompacting": false},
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
	h.startAt("http://127.0.0.1:1")

	st := h.lead(BackendPiRPC, LeadOptions{})
	sessionDir := wsdashboard.SessionDir(h.dir, st.ID)
	handoff, _ := seedTestImportFiles(t, sessionDir, h.root)

	h.send(st.ID, "hello pi")
	_ = h.holder(st.ID)
	h.idle(st.ID)

	rawInstr, err := os.ReadFile(filepath.Join(sessionDir, "instructions.md"))
	if err != nil {
		t.Fatalf("read instructions.md: %v", err)
	}
	assertRenderedHandoff(t, string(rawInstr), handoff, sessionDir, importRouteNudgeDirectFS)
}

func TestImportHandoffDeliveryWerk(t *testing.T) {
	t.Parallel()
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		werkMessage("lead turn"),
	}}
	h, _, _ := werkHarness(t, model)

	leadID := h.lead(BackendWerk, LeadOptions{Model: "vendor/some-model", PermissionLevel: PermissionFull, PermissionFullAck: true, permissionUser: true}).ID
	sessionDir := wsdashboard.SessionDir(h.dir, leadID)
	handoff, _ := seedTestImportFiles(t, sessionDir, h.root)

	h.send(leadID, "hello werk lead")
	h.idle(leadID)

	model.mu.Lock()
	if len(model.reqs) < 1 {
		model.mu.Unlock()
		t.Fatal("expected werk lead model request")
	}
	got := model.reqs[0].Instructions
	model.mu.Unlock()
	assertRenderedHandoff(t, got, handoff, sessionDir, importRouteNudgeDirectFS)
}

func TestImportHandoffCachedOncePerConvAndMalformedSafe(t *testing.T) {
	t.Parallel()
	t.Run("cached once per conv", func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		h.opts.WSMCP = func(root string) (MCPCommand, error) {
			return MCPCommand{Command: "ws-mcp", Env: map[string]string{"WS_MCP_PROJECT_ROOT": root}}, nil
		}
		h.start()

		st := h.lead(BackendClaude, LeadOptions{})
		sessionDir := wsdashboard.SessionDir(h.dir, st.ID)
		handoff, _ := seedTestImportFiles(t, sessionDir, h.root)

		h.send(st.ID, "turn one")
		holder1 := h.holder(st.ID)
		h.holders.out(holder1, turnLines("claude-cache-1", "u1", "ok")...)
		h.idle(st.ID)
		h.holders.exit(holder1, 0)
		eventually(t, "claude process exit", func() bool { return !h.state(st.ID).Process })

		// Remove the on-disk handoff before resume: the conv must serve its cached copy.
		if err := os.Remove(filepath.Join(sessionDir, wsclaudeimport.HandoffFileName)); err != nil {
			t.Fatalf("remove handoff: %v", err)
		}
		h.send(st.ID, "turn two")
		holder2 := h.holder(st.ID)
		h.holders.out(holder2, turnLines("claude-cache-1", "u2", "ok")...)
		h.idle(st.ID)

		rawInstr, err := os.ReadFile(filepath.Join(sessionDir, "instructions.md"))
		if err != nil {
			t.Fatalf("read instructions.md: %v", err)
		}
		assertRenderedHandoff(t, string(rawInstr), handoff, sessionDir, importRouteNudgeNative)
	})

	t.Run("malformed handoff does not break launch", func(t *testing.T) {
		t.Parallel()
		h := newLeadHarness(t)
		h.opts.WSMCP = func(root string) (MCPCommand, error) {
			return MCPCommand{Command: "ws-mcp", Env: map[string]string{"WS_MCP_PROJECT_ROOT": root}}, nil
		}
		h.start()

		st := h.lead(BackendClaude, LeadOptions{})
		sessionDir := wsdashboard.SessionDir(h.dir, st.ID)
		if err := os.WriteFile(filepath.Join(sessionDir, wsclaudeimport.HandoffFileName), []byte("{not-json"), 0o600); err != nil {
			t.Fatalf("write malformed handoff: %v", err)
		}

		h.send(st.ID, "turn one")
		holder := h.holder(st.ID)
		h.holders.out(holder, turnLines("claude-bad-1", "u1", "ok")...)
		h.idle(st.ID)

		rawInstr, err := os.ReadFile(filepath.Join(sessionDir, "instructions.md"))
		if err != nil {
			t.Fatalf("read instructions.md: %v", err)
		}
		if strings.Contains(string(rawInstr), "## Imported conversation") {
			t.Fatalf("malformed handoff should be skipped, got:\n%s", rawInstr)
		}
	})
}

func TestImportHandoffForcedCompactionAndUnknownFileRetention(t *testing.T) {
	root := t.TempDir()
	restoreFn := func(_, _, wsKey string, cause RestoreCause, _ []AgentChild) (string, error) {
		return fmt.Sprintf("## Hosted Session Restore\nkey=%s cause=%s\n", wsKey, cause), nil
	}
	runner, b, id := newWSCompactTestRunner(t, root, BackendClaude, wsconfig.CompactionModeWS, restoreFn)
	daemonDir := runner.opts.Dir
	sessionDir := wsdashboard.SessionDir(daemonDir, id)

	handoff, snapshotBytes := seedTestImportFiles(t, sessionDir, root)
	handoffPath := filepath.Join(sessionDir, wsclaudeimport.HandoffFileName)
	handoffBytes, err := os.ReadFile(handoffPath)
	if err != nil {
		t.Fatalf("read handoff bytes: %v", err)
	}
	snapshotPath := filepath.Join(sessionDir, wsclaudeimport.SnapshotPartName(1))

	unknownPath := filepath.Join(sessionDir, "unrelated-unknown-file.dat")
	unknownBytes := []byte("preserve-me-byte-for-byte\x00\x01\x02\n")
	if err := os.WriteFile(unknownPath, unknownBytes, 0o600); err != nil {
		t.Fatalf("write unknown file: %v", err)
	}

	// 1. Lead start.
	if _, err := runner.Send(id, "hello"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "initial turn sent", func() bool {
		p := b.latest()
		if p == nil {
			return false
		}
		sends, _ := p.sent()
		return len(sends) == 1
	})
	p1 := b.latest()
	p1.events <- Event{SessionID: "native-sid-1"}
	p1.events <- Event{TurnEnd: true}
	eventually(t, "idle after initial turn", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Status == StatusIdle
	})

	// 2. Idle stop + restart (via runner reopen).
	if _, err := runner.Stop(id); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	eventually(t, "stopped after idle stop", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Status == StatusIdle && !st.Process
	})
	if _, err := runner.Send(id, "after idle stop"); err != nil {
		t.Fatalf("Send after stop: %v", err)
	}
	eventually(t, "second turn sent", func() bool {
		_, _, procs := b.snapshot()
		if len(procs) < 2 {
			return false
		}
		sends, _ := procs[1].sent()
		return len(sends) == 1
	})
	p2 := b.latest()
	p2.events <- Event{SessionID: "native-sid-1"}
	p2.events <- Event{TurnEnd: true}
	eventually(t, "idle after restart", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Status == StatusIdle
	})

	// 3. Forced compaction keeps the handoff in the rotated session's composed instructions.
	rec, ok := runner.recordOf(id)
	if !ok {
		t.Fatal("missing record before compaction")
	}
	if res := runner.CompactWithSummary(rec.WSKey, "", nil, testLeadSummary()); res.Status != "queued" {
		t.Fatalf("CompactWithSummary = %+v", res)
	}
	eventually(t, "rotated session continued", func() bool {
		_, _, procs := b.snapshot()
		if len(procs) < 3 {
			return false
		}
		sends, _ := procs[2].sent()
		return len(sends) >= 1
	})
	starts, _, _ := b.snapshot()
	rotatedInstr, err := os.ReadFile(starts[2].Instructions)
	if err != nil {
		t.Fatalf("read rotated instructions.md: %v", err)
	}
	assertRenderedHandoff(t, string(rotatedInstr), handoff, sessionDir, importRouteNudgeNative)

	// Finish turn on rotated process before closing.
	p3 := b.latest()
	p3.events <- Event{SessionID: "native-sid-2"}
	p3.events <- Event{TurnEnd: true}
	eventually(t, "idle after compaction", func() bool {
		st, err := runner.Get(id)
		return err == nil && st.Status == StatusIdle
	})

	// 4. CloseConversation + runner reopen.
	if _, err := runner.CloseConversation(id); err != nil {
		t.Fatalf("CloseConversation: %v", err)
	}
	runner.Close()

	reopened := NewRunner(Options{
		Dir:      daemonDir,
		Config:   wsconfig.Options{RepoRoot: root, CacheHome: t.TempDir(), ConfigHome: t.TempDir()},
		Keys:     &fakeKeys{},
		LeadKeys: &fakeLeadKeys{},
		Holders:  newFakeHolders(t),
		Log:      os.Stderr,
		Backends: map[string]BackendRegistration{BackendClaude: BuiltinBackendRegistrations()[BackendClaude]},
	})
	reopened.Start(nil)
	defer reopened.Close()

	if _, err := reopened.Get(id); err != nil {
		t.Fatalf("Get after reopen: %v", err)
	}

	// 5. Verify import files and unrelated unknown file remain byte-identical.
	for _, tc := range []struct {
		name string
		path string
		want []byte
	}{
		{"handoff", handoffPath, handoffBytes},
		{"snapshot", snapshotPath, snapshotBytes},
		{"unknown", unknownPath, unknownBytes},
	} {
		got, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatalf("read %s (%s): %v", tc.name, tc.path, err)
		}
		if !bytes.Equal(got, tc.want) {
			t.Fatalf("%s file mutated: got %d bytes, want %d bytes", tc.name, len(got), len(tc.want))
		}
	}
}
