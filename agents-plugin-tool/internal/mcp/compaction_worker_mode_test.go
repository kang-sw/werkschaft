package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
)

func TestCompactionWorkerModeConfigResolutionAndWerkFixedWS(t *testing.T) {
	s, _, key := manifestServer(t)
	s.observeHarness("test", wsagent.BackendClaude)

	rv, err := s.resolveConfigGet(key, wsconfig.ItemCompactionWorkerMode)
	if err != nil || rv.Value != wsconfig.CompactionModeWS {
		t.Fatalf("default compaction.worker_mode = (%+v, %v), want ws", rv, err)
	}
	r := keyedCall(t, s, 1, key, "config.tune", map[string]any{
		"key": wsconfig.ItemCompactionWorkerMode, "value": wsconfig.CompactionModeNative, "harness": wsagent.BackendWerk, "scope": "global",
	})
	if !toolIsError(t, r) {
		t.Fatalf("expected config.tune to reject compaction.worker_mode.werk=native, got: %s", r)
	}
	r = keyedCall(t, s, 2, key, "config.tune", map[string]any{
		"key": wsconfig.ItemCompactionWorkerMode, "value": wsconfig.CompactionModeNative, "harness": "*", "scope": "global",
	})
	if toolIsError(t, r) {
		t.Fatalf("expected wildcard native accepted, got: %s", r)
	}
	rv, err = s.resolveConfigGet(key, wsconfig.ItemCompactionWorkerMode)
	if err != nil || rv.Value != wsconfig.CompactionModeNative || rv.Scope != string(wsconfig.ScopeGlobal) {
		t.Fatalf("after wildcard native = (%+v, %v)", rv, err)
	}
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	werk, _, err := resolveCompactionValue(&resolver, key, wsconfig.ItemCompactionWorkerMode, wsagent.BackendWerk)
	if err != nil || werk.Value != wsconfig.CompactionModeWS {
		t.Fatalf("werk effective worker mode = (%+v, %v), want ws", werk, err)
	}
	// The lead key is untouched by the worker write.
	lead, err := s.resolveConfigGet(key, wsconfig.ItemCompactionLeadMode)
	if err != nil || lead.Value != wsconfig.CompactionModeWS {
		t.Fatalf("lead mode = (%+v, %v), want ws", lead, err)
	}

	cat, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cat.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{
		Key: wsconfig.ItemCompactionWorkerMode, Action: "set", Value: wsconfig.CompactionModeNative,
		Selectors: map[string]string{"harness": wsagent.BackendWerk},
	}); err == nil {
		t.Fatal("expected wsconfigservice.Validate to reject compaction.worker_mode.werk=native")
	}
	if _, err := cat.Validate(wsconfig.ScopeGlobal, wsconfigservice.Operation{
		Key: wsconfig.ItemCompactionWorkerMode, Action: "set", Value: wsconfig.CompactionModeNative,
		Selectors: map[string]string{"harness": wsagent.BackendClaude},
	}); err != nil {
		t.Fatalf("claude native must validate: %v", err)
	}
}

func TestDashboardCompactionWorkerModeProjectsHarnessPolicy(t *testing.T) {
	catalog, err := DashboardConfigCatalog("ws")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range catalog.KeyEntries(wsconfig.ItemCompactionWorkerMode, wsconfig.ScopeGlobal, wsconfigservice.Layers{}) {
		switch entry.Selectors["harness"] {
		case wsagent.BackendWerk:
			found = true
			if entry.Value != wsconfig.CompactionModeWS || len(entry.Enum) != 1 || entry.Enum[0] != wsconfig.CompactionModeWS {
				t.Fatalf("werk worker mode entry = %+v", entry)
			}
		case wsagent.BackendClaude, "*":
			if entry.Default != wsconfig.CompactionModeWS || len(entry.Enum) != 2 {
				t.Fatalf("claude worker mode entry = %+v", entry)
			}
		}
	}
	if !found {
		t.Fatal("missing werk worker mode entry")
	}
}

// The compact tool serves lead_summary to ws-mode leads; agy drops tools over
// 1,500 B including its 39 B description prefix, so the widest variant must
// stay under the cap. Worker mode adds no schema.
func TestCompactToolSchemaStaysUnderAgyLimit(t *testing.T) {
	raw, err := json.Marshal(compactTool())
	if err != nil {
		t.Fatal(err)
	}
	if len(raw)+39 > 1500 || len(raw) > toolSchemaByteCap {
		t.Fatalf("compact tool is %d B (cap %d, agy 1500 incl. 39 B prefix)", len(raw), toolSchemaByteCap)
	}
	props := compactTool()["inputSchema"].(map[string]any)["properties"].(map[string]any)
	if len(props) != 1 || props["session_key"] == nil {
		t.Fatalf("compact properties = %v, want only session_key", props)
	}
}

func TestWorkerCompactWithSummaryRereadAndAgendaHint(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	runner := &compactSchemaRunner{state: wsagent.State{ID: "w-agy", Lead: false, Backend: wsagent.BackendAgy}}
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: runner})
	t.Cleanup(s.Close)
	s.conversation = "w-agy"
	key, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}

	// Malformed agenda_updates still fails without caching any summary draft.
	badResp := keyedCall(t, s, 1, key, "compact", map[string]any{
		"summary": map[string]any{
			"current_work": "editing compaction.go",
			"next_step":    "run tests",
			"reread":       []any{"internal/wsagent/compaction.go"},
		},
		"agenda_updates": map[string]any{"findings": map[string]any{"merge": true}},
	})
	if !toolIsError(t, badResp) {
		t.Fatalf("expected error on malformed agenda_updates wrapper: %s", badResp)
	}
	errText := toolText(t, badResp)
	if !strings.Contains(errText, `["findings"].value is required`) || strings.Contains(errText, "cached in server memory") {
		t.Fatalf("unexpected error text: %s", errText)
	}

	// Valid agenda_updates + ignored summary invokes plain Compact and updates agenda.
	okResp := keyedCall(t, s, 2, key, "compact", map[string]any{
		"summary":        map[string]any{"current_work": "ignored"},
		"agenda_updates": map[string]any{"findings": map[string]any{"value": "wrapped string"}},
	})
	if toolIsError(t, okResp) || !runner.calledNoArg {
		t.Fatalf("worker compact failed: %s calledNoArg=%v", okResp, runner.calledNoArg)
	}
	if rec, ok := s.sessions.readState(key, partAgenda); !ok || string(rec.Agenda["findings"]) != `"wrapped string"` {
		t.Fatalf("agenda not updated: ok=%v agenda=%+v", ok, rec.Agenda)
	}

	// Legacy lead_summary + native mode also invokes plain Compact.
	runner.mode = wsconfig.CompactionModeNative
	runner.calledNoArg = false
	bareResp := keyedCall(t, s, 3, key, "compact", map[string]any{"lead_summary": map[string]any{"next_step": "ignored"}})
	if toolIsError(t, bareResp) || !runner.calledNoArg {
		t.Fatalf("native worker compact failed: %s calledNoArg=%v", bareResp, runner.calledNoArg)
	}
}
