package wsagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRigStudioClaudeLaunchIsolation(t *testing.T) {
	t.Parallel()
	spec := claudePluginLeadSpec(t)
	spec.Lead.RigStudio = true
	spec.Lead.PermissionMode = "default"
	args, err := claudeLeadArgs(spec)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := flagValue(args, "--allowedTools"); got != "mcp__ws__do,mcp__ws__doc,mcp__ws__convention_read,mcp__ws__studio_std_list,mcp__ws__studio_std_read,mcp__ws__studio_inspect,mcp__ws__studio_capture,mcp__ws__studio_view_attachment,mcp__ws__mailbox_send,mcp__ws__mailbox_recv,mcp__ws__mailbox_history,mcp__ws__mailbox_read,mcp__ws__mailbox_lookup_peers,mcp__ws__mailbox_workspace_peers,mcp__ws__mailbox_recipients,mcp__ws__compact,mcp__ws__agenda_set,mcp__ws__agenda_clear,mcp__ws__agenda_list,mcp__ws__todo_add,mcp__ws__todo_check,mcp__ws__todo_erase,mcp__ws__todo_clear,mcp__ws__todo_list,mcp__ws__todo_read,mcp__ws__todo_reorder,mcp__ws__workflow_state,mcp__ws__session_call_user" {
		t.Fatalf("broad allow: %v", args)
	}
	got, _ := flagValue(args, "--settings")
	var settings, want map[string]json.RawMessage
	if err := json.Unmarshal([]byte(got), &settings); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal([]byte(rigStudioClaudeSettings), &want)
	if string(settings["permissions"]) != string(want["permissions"]) || settings["enabledPlugins"] == nil {
		t.Fatalf("merged policy missing: %s", got)
	}
	count := 0
	for _, arg := range args {
		if arg == "--settings" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("%d settings flags", count)
	}
	if got, ok := flagValue(args, "--setting-sources"); !ok || got != "" {
		t.Fatalf("inherited settings: %v", args)
	}
	tools, _ := flagValue(args, "--tools")
	if strings.Contains(tools, "Bash") || !strings.Contains(tools, "Write") {
		t.Fatal(tools)
	}
}

func TestRigStudioAgyApprovalModeAndRestart(t *testing.T) {
	t.Parallel()
	h, _ := newAgyLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{CompanionRole: companionRoleRigStudio, PermissionMode: "bypass"}).ID
	if rec := h.record(id); rec.PermissionMode != "default" || rec.AgyBypass {
		t.Fatalf("unsafe create %+v", rec)
	}
	h.send(id, "work")
	holder := h.holder(id)
	eventually(t, "Studio prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
	h.quiesce(id)
	if rec := h.record(id); rec.PermissionMode != "default" {
		t.Fatal(rec.PermissionMode)
	}
	if _, err := h.runner.SetPermissionMode(id, "auto"); err == nil {
		t.Fatal("mode update accepted")
	}
	if _, err := h.runner.SetPermissionLevel(id, PermissionFull); err == nil {
		t.Fatal("level update accepted")
	}
	prompts := agyPromptIDs(h, holder)
	h.holders.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"`+prompts[0]+`"}`)
	h.idle(id)
	if _, err := h.runner.Restart(id); err != nil {
		t.Fatal(err)
	}
	next := h.holder(id)
	if next == holder || h.record(id).PermissionMode != "default" {
		t.Fatal("restart lost approval gate")
	}
	h.send(id, "again")
	eventually(t, "restarted prompt", func() bool { return len(agyPromptIDs(h, next)) == 1 })
	h.quiesce(id)

}

func TestRigStudioPiRPCLaunchRefusedAndCodexAdmitted(t *testing.T) {
	t.Parallel()
	r := &Runner{opts: Options{Dir: t.TempDir(), Backends: BuiltinBackendRegistrations()}}
	if _, err := r.RigStudioPermissionMode(BackendPiRPC); err == nil || !strings.Contains(err.Error(), "claude, agy, codex, or werk") {
		t.Fatalf("PiRPC Studio mode was not refused: %v", err)
	}
	h, _ := newCodexLeadHarness(t)
	h.startAt(codexSyntheticEndpoint)
	st := h.lead(BackendCodex, LeadOptions{CompanionRole: companionRoleRigStudio, PermissionMode: "danger-full-access"})
	if st.PermissionMode != "workspace-write" {
		t.Fatalf("Codex Studio mode = %q, want workspace-write", st.PermissionMode)
	}
	h.send(st.ID, "ping")
	eventually(t, "codex studio turn", func() bool {
		return len(h.holders.acpInputs(h.holder(st.ID), "turn/start")) == 1
	})
	turns := h.holders.acpInputs(h.holder(st.ID), "turn/start")
	if got := jsonAt(turns[0], "approvalPolicy"); got != "on-request" {
		t.Fatalf("Codex Studio approvalPolicy = %v, want on-request", got)
	}
	h.quiesce(st.ID)
}

func TestRigStudioRejoinRejectsUnsafeMode(t *testing.T) {
	t.Parallel()
	r := &Runner{opts: Options{Backends: BuiltinBackendRegistrations()}}
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		rec := Record{Lead: true, Backend: backend, CompanionRole: companionRoleRigStudio, PermissionMode: "unsafe"}
		c := &conv{r: r, rec: rec}
		if err := c.startLead(rec, Profile{}, true); err == nil || !strings.Contains(err.Error(), "unsafe permission mode") {
			t.Fatalf("%s rejoined: %v", backend, err)
		}
	}
}

func TestRigStudioCodexIsolatedToolConfig(t *testing.T) {
	t.Parallel()
	spec := StartSpec{Lead: &LeadSpec{RigStudio: true}, MCPSession: &MCPSession{URL: "http://127.0.0.1:1/mcp"}, ExecCutover: true}
	cfg := codexThreadConfigWithDisabledMCP(spec, []string{"other", "wsflow"})
	features := cfg["features"].(map[string]any)
	for _, name := range []string{"shell_tool", "apps", "plugins"} {
		if features[name] != false {
			t.Fatalf("%s remains enabled: %v", name, features)
		}
	}
	if cfg["web_search"] != "disabled" {
		t.Fatal("web search remains enabled")
	}
	servers := cfg["mcp_servers"].(map[string]any)
	if servers["other"].(map[string]any)["enabled"] != false {
		t.Fatal("inherited MCP remains enabled")
	}
	tools := servers["ws"].(map[string]any)["tools"].(map[string]any)
	if len(tools) != len(RigStudioPreapprovedTools) || tools["convention.read"] == nil || tools["studio.inspect"] == nil || tools["do"] == nil || tools["doc"] == nil || tools["studio.file_delete"] != nil || tools["studio.file_rename"] != nil || tools["studio.unpack"] != nil || tools["studio.materialize"] != nil || tools["fs.write"] != nil {
		t.Fatalf("broad native MCP approval: %v", tools)
	}
}

func TestRigStudioLiveHooksHistoryAndSafeRejoin(t *testing.T) {
	t.Parallel()
	h, _ := newAgyLeadHarness(t)
	const endpoint = "http://127.0.0.1:1"
	var writes, ends atomic.Int32
	const block = "<ws-studio-context>selected clip: one</ws-studio-context>"
	h.opts.CompanionStudioContext = func(string) string { return block }
	h.opts.OnCompanionFilesWritten = func(role, reply, key string) {
		if role == companionRoleRigStudio {
			writes.Add(1)
		}
	}
	h.opts.OnCompanionTurnEnd = func(role, reply, key, status, err string) {
		if role == companionRoleRigStudio {
			ends.Add(1)
		}
	}
	h.startAt(endpoint)
	id := h.lead(BackendAgy, LeadOptions{CompanionRole: companionRoleRigStudio}).ID
	h.send(id, "visible")
	holder := h.holder(id)
	eventually(t, "model-only context", func() bool {
		texts := agyPromptTexts(h, holder)
		return len(texts) == 1 && strings.Contains(texts[0], block)
	})
	c := h.runner.conv(id)
	c.do(func() {
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: "ordinary token"}})
	})
	if writes.Load() != 0 {
		t.Fatal("ordinary token scanned")
	}
	c.do(func() {
		c.handle(Event{ToolBoundary: true, Live: &wslive.Event{Kind: wslive.KindAgent, Batches: []json.RawMessage{json.RawMessage(`{"seq":1,"endedAt":4,"callCount":1,"toolNames":["write_to_file"]}`)}}})
	})
	if writes.Load() != 1 {
		t.Fatalf("write completion callbacks=%d", writes.Load())
	}
	for _, text := range ringTexts(h.ring(id), wslive.RingUser) {
		if strings.Contains(text, "ws-studio-context") {
			t.Fatal("ambient entered visible history")
		}
	}
	prompts := agyPromptIDs(h, holder)
	h.holders.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"`+prompts[0]+`"}`)
	h.idle(id)
	if ends.Load() != 1 {
		t.Fatalf("turn-end callbacks=%d", ends.Load())
	}
	h.runner.Close()
	h.holders.restart()
	h.startAt(endpoint)
	h.send(id, "after rejoin")
	eventually(t, "same Studio holder after rejoin", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
	if h.holders.opCount("spawn") != 1 || h.record(id).PermissionMode != "default" {
		t.Fatal("safe rejoin replaced holder or lost approval mode")
	}
	if writes.Load() != 1 {
		t.Fatal("replayed completion triggered filesystem hook")
	}
}

func TestWerkRigStudioLaunchSkillsWebSearchAndApproval(t *testing.T) {
	codex, claude := t.TempDir(), t.TempDir()
	writeWerkSkill(t, filepath.Join(codex, "skills", ".system", "bundled"), "bundled", "studio isolated bundled", "body")
	const writeArgs = `{"path":"clips-v2/new.clip2.json","content":"{}"}`
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		func(context.Context, werk.Request) (*werk.Response, error) {
			return &werk.Response{ID: "r1", Output: []json.RawMessage{json.RawMessage(werkCall("call_w", "fs_write", writeArgs))}}, nil
		},
		werkMessage("studio edit complete"),
	}}
	h, f, _ := werkHarness(t, model)
	f.tools = []werk.MCPTool{{Name: "convention.read"}, {Name: "fs.read"}, {Name: "fs.grep"}, {Name: "fs.list"}}
	var approvedCalls atomic.Int32
	var escapeErr atomic.Value
	f.onCall = func(hello wsdashboard.ProxyHello, name string) string {
		if name != "fs.write" {
			return "ok"
		}
		if err := hello.FileWrites.Approve(context.Background(), wsfs.FileCall{
			ID:        "call_w",
			Tool:      "fs.write",
			Arguments: json.RawMessage(writeArgs),
		}); err != nil {
			escapeErr.Store(err.Error())
			return "error: " + err.Error()
		}
		approvedCalls.Add(1)
		return "wrote clips-v2/new.clip2.json"
	}
	// This test explicitly exercises the package environment override.
	h.opts.environ = nil
	h.runner.opts.environ = nil
	previousEnviron := environ
	t.Cleanup(func() { environ = previousEnviron })
	environ = func() []string {
		return []string{"HOME=" + codex, "USERPROFILE=" + codex, "CODEX_HOME=" + codex, "CLAUDE_CONFIG_DIR=" + claude}
	}
	packRoot := filepath.Join(t.TempDir(), "pack")
	if err := os.MkdirAll(packRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	writeWerkSkill(t, filepath.Join(packRoot, ".agents", "skills", "local"), "local", "studio isolated local", "body")
	st, err := h.runner.CreateLead(BackendWerk, packRoot, LeadOptions{
		Model:         "vendor/some-model",
		CompanionRole: companionRoleRigStudio,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.send(st.ID, "create a clip")
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, st.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "studio edit complete" {
		t.Fatalf("werk studio turn wait = %+v, err=%v", res, err)
	}
	if escapeErr.Load() != nil || approvedCalls.Load() != 1 {
		t.Fatalf("fs.write approval failed: calls=%d err=%v", approvedCalls.Load(), escapeErr.Load())
	}
	hello := f.nextBinding(t)
	if hello.FileWrites.CurrentAuthority() != wsfs.AuthorityWorkdirWrite || hello.FileWrites.Root != packRoot {
		t.Fatalf("studio binding mismatch: auth=%q root=%q wantRoot=%q", hello.FileWrites.CurrentAuthority(), hello.FileWrites.Root, packRoot)
	}
	model.mu.Lock()
	reqs := append([]werk.Request(nil), model.reqs...)
	model.mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("model requests=%d", len(reqs))
	}
	for _, skillMarker := range []string{"studio isolated bundled", "studio isolated local"} {
		if strings.Contains(reqs[0].Instructions, skillMarker) {
			t.Fatalf("rig studio werk leaked skill %q", skillMarker)
		}
	}
	for _, want := range []string{"fs_read", "fs_list", "fs_grep", "fs_edit", "fs_write"} {
		if !strings.Contains(reqs[0].Instructions, want) {
			t.Fatalf("werk instructions missing Rig Studio guidance %q", want)
		}
	}
	for _, tool := range reqs[0].Tools {
		raw, _ := json.Marshal(tool)
		if strings.Contains(string(raw), "web_search") || strings.Contains(string(raw), "exec_") {
			t.Fatalf("rig studio werk exposed forbidden tool %s", raw)
		}
	}
}
