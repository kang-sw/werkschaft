package mcp

import (
	"maps"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestCompactLegacySummaryMetadata(t *testing.T) {
	setupMailboxTestEnv(t)
	for _, mode := range []string{wsconfig.CompactionModeWS, wsconfig.CompactionModeNative} {
		for _, route := range []string{"direct", "call"} {
			t.Run(mode+"/"+route, func(t *testing.T) {
				root := t.TempDir()
				runner := &compactSchemaRunner{
					state: wsagent.State{ID: "lead", Lead: true, Backend: wsagent.BackendAgy},
					mode:  mode,
				}
				s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Agents: runner})
				t.Cleanup(s.Close)
				s.conversation = runner.state.ID
				s.observeHarness("test", wsagent.BackendAgy)
				s.descriptor = connectionDescriptor{callFallback: true}
				s.descriptorResolved = true
				key, err := s.sessions.mint(root, roleLead, "")
				if err != nil {
					t.Fatal(err)
				}
				if has, _ := compactToolHasSummary(t, s); has {
					t.Fatalf("summary advertised=%v for mode %s, want false", has, mode)
				}

				for i, tc := range []struct {
					name string
					args map[string]any
				}{
					{
						name: "string with legacy object",
						args: map[string]any{
							"summary": "Describe this tool call", "toolSummary": "lower priority description",
							"lead_summary": map[string]any{"current_work": "legacy work", "next_step": "verify"},
						},
					},
					{name: "bare string", args: map[string]any{"summary": "Describe this tool call"}},
					{name: "blank string", args: map[string]any{"summary": " \n "}},
					{
						name: "canonical object with alias",
						args: map[string]any{
							"summary":      map[string]any{"current_work": "canonical work"},
							"lead_summary": map[string]any{"current_work": "legacy work"},
							"toolSummary":  "Describe this tool call",
						},
					},
					{name: "legacy string lead_summary", args: map[string]any{"lead_summary": "legacy string"}},
				} {
					t.Run(tc.name, func(t *testing.T) {
						runner.calledNoArg = false
						var resp string
						if route == "call" {
							resp = keyedCall(t, s, i+1, key, "call", map[string]any{
								"tool": "compact", "arguments": tc.args,
							})
						} else {
							resp = keyedCall(t, s, i+1, key, "compact", tc.args)
						}
						if toolIsError(t, resp) {
							t.Fatalf("unexpected error: %s", resp)
						}
						if !runner.calledNoArg {
							t.Fatalf("compact must call plain Compact: %s calledNoArg=%v", resp, runner.calledNoArg)
						}
					})
				}
			})
		}
	}
}

func TestCompactSummaryMetadataHarvestKeepsSchemaAndObjectOwnership(t *testing.T) {
	s, key := newSummaryTestServer(t)
	t.Cleanup(s.Close)
	properties := toolInputSchema("compact")["properties"].(map[string]any)
	args := map[string]any{
		"session_key": key, "summary": " Describe this tool call ",
		"lead_summary": map[string]any{"current_work": "legacy work"},
	}
	// Harness previews harvest the original metadata before the MCP precheck
	// strips it. Legacy lead_summary stays accepted by precheck.
	if got := wslive.ToolInputSummary(args, properties); got != "Describe this tool call" {
		t.Fatalf("legacy tool description=%q", got)
	}
	want := maps.Clone(args)
	delete(want, "summary")
	if refusal, ok := s.precheckToolArguments("compact", args); !ok || !reflect.DeepEqual(args, want) {
		t.Fatalf("legacy metadata was not consumed independently: args=%v refusal=%s", args, refusal)
	}
	canonical := map[string]any{"current_work": "canonical work"}
	args["summary"], args["toolSummary"] = canonical, "Describe this tool call"
	if refusal, ok := s.precheckToolArguments("compact", args); !ok {
		t.Fatalf("precheck refused hidden compact aliases: args=%v refusal=%s", args, refusal)
	}
	if _, present := args["toolSummary"]; present {
		t.Fatal("hidden metadata alias was not consumed")
	}
}
