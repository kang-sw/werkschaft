package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func TestCompactionLeadModeConfigResolutionAndWSOnlyGuard(t *testing.T) {
	s, _, key := manifestServer(t)
	s.observeHarness("test", wsagent.BackendClaude)

	// Default is ws for external harnesses.
	rv, err := s.resolveConfigGet(key, wsconfig.ItemCompactionLeadMode)
	if err != nil || rv.Value != wsconfig.CompactionModeWS {
		t.Fatalf("default claude compaction.lead_mode = (%+v, %v), want ws", rv, err)
	}

	// Explicit werk=native is rejected by config.tune.
	r := keyedCall(t, s, 1, key, "config.tune", map[string]any{
		"key": wsconfig.ItemCompactionLeadMode, "value": wsconfig.CompactionModeNative, "harness": wsagent.BackendWerk, "scope": "global",
	})
	if !toolIsError(t, r) {
		t.Fatalf("expected config.tune to reject compaction.lead_mode.werk=native, got: %s", r)
	}

	// Wildcard *=native opt-out is accepted, resolving to native for claude while staying ws for werk.
	r = keyedCall(t, s, 2, key, "config.tune", map[string]any{
		"key": wsconfig.ItemCompactionLeadMode, "value": wsconfig.CompactionModeNative, "harness": "*", "scope": "global",
	})
	if toolIsError(t, r) {
		t.Fatalf("expected wildcard *=native accepted, got: %s", r)
	}
	rv, err = s.resolveConfigGet(key, wsconfig.ItemCompactionLeadMode)
	if err != nil || rv.Value != wsconfig.CompactionModeNative || rv.Scope != string(wsconfig.ScopeGlobal) {
		t.Fatalf("claude compaction.lead_mode after wildcard native opt-out = (%+v, %v), want native/global", rv, err)
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	werkVal, _, err := resolveCompactionValue(&resolver, key, wsconfig.ItemCompactionLeadMode, wsagent.BackendWerk)
	if err != nil || werkVal.Value != wsconfig.CompactionModeWS {
		t.Fatalf("werk effective compaction.lead_mode = (%+v, %v), want ws", werkVal, err)
	}

	// Explicit ws at project scope shadows global native opt-out for claude.
	r = keyedCall(t, s, 3, key, "config.tune", map[string]any{
		"key": wsconfig.ItemCompactionLeadMode, "value": wsconfig.CompactionModeWS, "harness": wsagent.BackendClaude, "scope": "project",
	})
	if toolIsError(t, r) {
		t.Fatalf("config.tune claude=ws failed: %s", r)
	}
	rv, err = s.resolveConfigGet(key, wsconfig.ItemCompactionLeadMode)
	if err != nil || rv.Value != wsconfig.CompactionModeWS || rv.Scope != string(wsconfig.ScopeProject) {
		t.Fatalf("claude compaction.lead_mode after project tune = (%+v, %v), want ws/project", rv, err)
	}

	// wsconfigservice also rejects explicit werk=native.
	cat, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cat.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{
		Key: wsconfig.ItemCompactionLeadMode, Action: "set", Value: wsconfig.CompactionModeNative,
		Selectors: map[string]string{"harness": wsagent.BackendWerk},
	}); err == nil {
		t.Fatal("expected wsconfigservice.Validate to reject compaction.lead_mode.werk=native")
	}
}

func TestDashboardCompactionModeProjectsHarnessPolicy(t *testing.T) {
	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name          string
		layers        wsconfigservice.Layers
		werkSource    wsconfig.Scope
		unlockedValue string
	}{
		{name: "builtin", werkSource: wsconfig.ScopeBuiltin, unlockedValue: wsconfig.CompactionModeWS},
		{name: "wildcard native", layers: wsconfigservice.Layers{
			Files: map[wsconfig.Scope]wsconfig.Config{
				wsconfig.ScopeGlobal: {Overrides: map[string]string{wsconfig.ItemCompactionLeadMode: wsconfig.CompactionModeNative}},
			},
		}, werkSource: wsconfig.ScopeGlobal, unlockedValue: wsconfig.CompactionModeNative},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries := catalog.KeyEntries(wsconfig.ItemCompactionLeadMode, wsconfig.ScopeGlobal, tc.layers)
			found := false
			for _, entry := range entries {
				switch entry.Selectors["harness"] {
				case wsagent.BackendWerk:
					found = true
					if entry.Default != wsconfig.CompactionModeWS || entry.Value != wsconfig.CompactionModeWS ||
						len(entry.Enum) != 1 || entry.Enum[0] != wsconfig.CompactionModeWS || entry.SourceScope != tc.werkSource {
						t.Fatalf("Werk compaction setting = %+v", entry)
					}
				case wsagent.BackendClaude, "*":
					if entry.Default != wsconfig.CompactionModeWS || entry.Value != tc.unlockedValue || len(entry.Enum) != 2 {
						t.Fatalf("unlocked compaction setting = %+v", entry)
					}
				}
			}
			if !found {
				t.Fatal("missing Werk compaction setting")
			}
		})
	}
}

type compactSchemaRunner struct {
	AgentHost
	state       wsagent.State
	mode        string
	calledWith  *wscompact.LeadSummary
	calledNoArg bool
}

func (*compactSchemaRunner) Watch(func(wsagent.State)) func() { return func() {} }
func (r *compactSchemaRunner) LeadCompactionMode(conversation string) string {
	if r.state.ID != conversation || !r.state.Lead {
		return ""
	}
	return wsagent.EffectiveLeadCompactionMode(r.state.Backend, r.mode)
}
func (r *compactSchemaRunner) WorkerCompactionMode(conversation string) string {
	if r.state.ID != conversation || r.state.Lead {
		return ""
	}
	return wsagent.EffectiveWorkerCompactionMode(r.state.Backend, r.mode)
}
func (r *compactSchemaRunner) Compact(string, string, *bool) wsagent.CompactResult {
	r.calledNoArg = true
	return wsagent.CompactResult{Status: "queued", Reason: "native"}
}
func (r *compactSchemaRunner) CompactWithSummary(_ string, _ string, _ *bool, lead *wscompact.LeadDraft) wsagent.CompactResult {
	r.calledWith = lead.Summary()
	return wsagent.CompactResult{Status: "queued", Reason: "ws"}
}

func compactToolHasSummary(t *testing.T, s *Server) (bool, int) {
	t.Helper()
	for _, tool := range s.filteredTools() {
		if tool["name"] == "compact" {
			raw, err := json.Marshal(tool)
			if err != nil {
				t.Fatal(err)
			}
			schema, _ := tool["inputSchema"].(map[string]any)
			props, _ := schema["properties"].(map[string]any)
			if _, hasLegacy := props["lead_summary"]; hasLegacy {
				t.Fatal("compact tools/list must never advertise legacy lead_summary")
			}
			_, has := props["summary"]
			return has, len(raw)
		}
	}
	t.Fatal("compact tool missing from filteredTools()")
	return false, 0
}

func TestCompactToolListConditionalLeadSummaryAndAgyWSCall(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()

	// 1. Non-hosted CLI session: stripped.
	cli := NewServerWithOptions(ServerOptions{Root: root, Version: "test"})
	t.Cleanup(cli.Close)
	if has, size := compactToolHasSummary(t, cli); has || size > toolSchemaByteCap {
		t.Fatalf("CLI compact: hasSummary=%v size=%d", has, size)
	}

	// 2a. Hosted worker with default ws mode: exposes summary and stays under cap.
	workerRunner := &compactSchemaRunner{state: wsagent.State{ID: "w1", Lead: false, Backend: wsagent.BackendClaude}}
	ws := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: workerRunner})
	t.Cleanup(ws.Close)
	ws.conversation = "w1"
	if has, size := compactToolHasSummary(t, ws); !has || size > toolSchemaByteCap {
		t.Fatalf("default ws-mode hosted worker compact: hasSummary=%v size=%d (cap %d)", has, size, toolSchemaByteCap)
	}

	// 2b. Hosted worker with native mode: stripped.
	workerRunner.mode = wsconfig.CompactionModeNative
	if has, _ := compactToolHasSummary(t, ws); has {
		t.Fatal("native-mode hosted worker should not see summary in tools/list")
	}

	// 3. Hosted external lead with default ws mode: tools/list and ws_call schema discovery expose summary (not lead_summary).
	leadRunner := &compactSchemaRunner{state: wsagent.State{ID: "lead1", Lead: true, Backend: wsagent.BackendAgy}}
	ls := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: leadRunner})
	t.Cleanup(ls.Close)
	ls.conversation = "lead1"
	ls.observeHarness("test", wsagent.BackendAgy)
	ls.descriptor = connectionDescriptor{callFallback: true}
	ls.descriptorResolved = true
	leadKey, err := ls.sessions.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	has, size := compactToolHasSummary(t, ls)
	if !has {
		t.Fatal("default ws-mode hosted lead should see summary in tools/list")
	}
	if size > toolSchemaByteCap {
		t.Fatalf("compact schema with summary = %d bytes, exceeds cap %d", size, toolSchemaByteCap)
	}

	// agy ws_call schema discovery reflects summary and hides lead_summary under default ws mode.
	schemaResp := callToolOnce(t, ls, 1, "call", map[string]any{
		"tool": "compact",
	})
	schemaText := toolText(t, schemaResp)
	if toolIsError(t, schemaResp) || !strings.Contains(schemaText, `"summary"`) || strings.Contains(schemaText, `"lead_summary"`) {
		t.Fatalf("agy ws_call schema discovery unexpected: %s", schemaText)
	}

	// 4. Opt-out compaction.lead_mode=native for agy -> summary stripped from tools/list.
	tuneResp := keyedCall(t, ls, 2, leadKey, "config.tune", map[string]any{
		"key": wsconfig.ItemCompactionLeadMode, "value": wsconfig.CompactionModeNative, "harness": wsagent.BackendAgy, "scope": "project",
	})
	if toolIsError(t, tuneResp) {
		t.Fatalf("config.tune agy=native failed: %s", tuneResp)
	}
	leadRunner.mode = wsconfig.CompactionModeNative
	if has, _ := compactToolHasSummary(t, ls); has {
		t.Fatal("native-mode hosted lead should not see summary in tools/list")
	}

	// Single server acceptance contract: even while native-mode (summary stripped
	// from tools/list), calling compact with summary OR legacy lead_summary via call succeeds.
	summaryArg := map[string]any{
		"user_preferences": "concise", "working_practices": "", "unrecorded_decisions": "",
		"current_work": "phase 1", "next_step": "test", "mood_rapport": "", "residual_details": "",
	}
	callResp := callToolOnce(t, ls, 3, "call", map[string]any{
		"tool":      "compact",
		"arguments": map[string]any{"session_key": leadKey, "summary": summaryArg},
	})
	if toolIsError(t, callResp) || leadRunner.calledWith == nil {
		t.Fatalf("ws_call compact(summary) should succeed under single acceptance contract: %+v", callResp)
	}
	leadRunner.calledWith = nil
	legacyResp := callToolOnce(t, ls, 4, "call", map[string]any{
		"tool":      "compact",
		"arguments": map[string]any{"session_key": leadKey, "lead_summary": summaryArg},
	})
	if toolIsError(t, legacyResp) || leadRunner.calledWith == nil {
		t.Fatalf("ws_call compact(lead_summary) T0 alias should succeed: %+v", legacyResp)
	}

	// 5. Hosted werk lead always sees summary even when native mode is requested.
	werkRunner := &compactSchemaRunner{state: wsagent.State{ID: "werk1", Lead: true, Backend: wsagent.BackendWerk}, mode: wsconfig.CompactionModeNative}
	werks := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: werkRunner})
	t.Cleanup(werks.Close)
	werks.conversation = "werk1"
	if has, _ := compactToolHasSummary(t, werks); !has {
		t.Fatal("werk hosted lead should always see summary in tools/list")
	}
}

func TestCompactSummaryPrecedenceAndLegacyLeadSummaryT0Alias(t *testing.T) {
	s, runner, key := newCompactDraftFixture(t)

	// 1. Canonical summary accepted directly.
	resp := keyedCall(t, s, 1, key, "compact", map[string]any{
		"summary": map[string]any{"current_work": "canonical", "next_step": "verify", "reread": []any{"a.go"}},
	})
	if toolIsError(t, resp) || runner.calledWith == nil || runner.calledWith.Prose[3] != "canonical" || len(runner.calledWith.Paths) != 1 {
		t.Fatalf("canonical summary failed: %s calledWith=%+v", resp, runner.calledWith)
	}

	// 2. Legacy lead_summary accepted silently through precheck + handler.
	runner.calledWith = nil
	resp = keyedCall(t, s, 2, key, "compact", map[string]any{
		"lead_summary": map[string]any{"current_work": "legacy", "next_step": "compat"},
	})
	if toolIsError(t, resp) || runner.calledWith == nil || runner.calledWith.Prose[3] != "legacy" || runner.calledWith.Prose[4] != "compat" {
		t.Fatalf("legacy lead_summary alias failed: %s calledWith=%+v", resp, runner.calledWith)
	}

	// 3. When both summary and lead_summary are supplied, non-empty summary wins.
	runner.calledWith = nil
	resp = keyedCall(t, s, 3, key, "compact", map[string]any{
		"summary":      map[string]any{"current_work": "from-summary"},
		"lead_summary": map[string]any{"current_work": "from-legacy"},
	})
	if toolIsError(t, resp) || runner.calledWith == nil || runner.calledWith.Prose[3] != "from-summary" {
		t.Fatalf("summary must win over lead_summary: %s calledWith=%+v", resp, runner.calledWith)
	}

	// 4. Empty summary object falls back to legacy lead_summary when supplied.
	runner.calledWith = nil
	resp = keyedCall(t, s, 4, key, "compact", map[string]any{
		"summary":      map[string]any{},
		"lead_summary": map[string]any{"current_work": "fallback-legacy"},
	})
	if toolIsError(t, resp) || runner.calledWith == nil || runner.calledWith.Prose[3] != "fallback-legacy" {
		t.Fatalf("empty summary should fall back to lead_summary: %s calledWith=%+v", resp, runner.calledWith)
	}

	// 5. Unknown top-level arguments on compact are still refused by precheck even with lead_summary.
	resp = keyedCall(t, s, 5, key, "compact", map[string]any{
		"lead_summary": map[string]any{"current_work": "legacy"},
		"bogus_arg":    true,
	})
	if !toolIsError(t, resp) || !strings.Contains(toolText(t, resp), "unknown arguments: bogus_arg") {
		t.Fatalf("expected precheck refusal for unknown arg alongside lead_summary: %s", resp)
	}

	// 6. compactDrafts caches and overlays identically across summary and lead_summary retries.
	runner.calledWith = nil
	bad := keyedCall(t, s, 6, key, "compact", map[string]any{
		"summary":        map[string]any{"user_preferences": "kept-pref", "current_work": "draft-work"},
		"agenda_updates": "not-an-object",
	})
	if !toolIsError(t, bad) || !strings.Contains(toolText(t, bad), "Valid summary fields were cached") {
		t.Fatalf("expected draft cache hint naming summary: %s", bad)
	}
	retry := keyedCall(t, s, 7, key, "compact", map[string]any{
		"lead_summary": map[string]any{"next_step": "retry-via-legacy"},
	})
	if toolIsError(t, retry) || runner.calledWith == nil ||
		runner.calledWith.Prose[0] != "kept-pref" || runner.calledWith.Prose[3] != "draft-work" || runner.calledWith.Prose[4] != "retry-via-legacy" {
		t.Fatalf("draft overlay across summary -> lead_summary failed: %s calledWith=%+v", retry, runner.calledWith)
	}
}
