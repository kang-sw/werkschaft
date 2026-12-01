package wsagent

import (
	"encoding/json"
	"github.com/kang-sw/devenv/internal/wslive"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRigStudioClaudeLaunchIsolation(t *testing.T) {
	spec := claudePluginLeadSpec(t)
	spec.Lead.RigStudio = true
	spec.Lead.PermissionMode = "default"
	args, err := claudeLeadArgs(spec)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := flagValue(args, "--allowedTools"); got != "mcp__ws__convention_read" {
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

func TestRigStudioCodexLaunchRefused(t *testing.T) {
	h, _ := newCodexLeadHarness(t)
	h.startAt("http://127.0.0.1:1")
	for _, mode := range []string{"", "read-only", "danger-full-access"} {
		if _, err := h.runner.CreateLead(BackendCodex, h.root, LeadOptions{CompanionRole: companionRoleRigStudio, PermissionMode: mode}); err == nil || !strings.Contains(err.Error(), "claude or agy") {
			t.Fatalf("Codex Studio mode %q was not refused: %v", mode, err)
		}
	}
	if h.holders.opCount("spawn") != 0 || len(h.runner.CompanionSessions(companionRoleRigStudio)) != 0 {
		t.Fatal("refused Codex launch left a holder or session")
	}
}

func TestRigStudioRejoinRejectsUnsafeMode(t *testing.T) {
	r := &Runner{opts: Options{Backends: BuiltinBackendRegistrations()}}
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		rec := Record{Lead: true, Backend: backend, CompanionRole: companionRoleRigStudio, PermissionMode: "unsafe"}
		c := &conv{r: r, rec: rec}
		want := "unsafe permission mode"
		if backend == BackendCodex {
			want = "unsupported; choose claude or agy"
		}
		if err := c.startLead(rec, Profile{}, true); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s rejoined: %v", backend, err)
		}
	}
}

func TestRigStudioCodexIsolatedToolConfig(t *testing.T) {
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
	if len(tools) != 1 || tools["convention.read"] == nil {
		t.Fatalf("broad native MCP approval: %v", tools)
	}
}

func TestRigStudioLiveHooksHistoryAndSafeRejoin(t *testing.T) {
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
