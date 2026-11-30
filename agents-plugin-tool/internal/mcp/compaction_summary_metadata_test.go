package mcp

import (
	"maps"
	"reflect"
	"strings"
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
				if has, _ := compactToolHasSummary(t, s); has != (mode == wsconfig.CompactionModeWS) {
					t.Fatalf("summary advertised=%v for mode %s", has, mode)
				}

				for i, tc := range []struct {
					name      string
					args      map[string]any
					wantWork  string
					wantError bool
				}{
					{
						name: "string with legacy object",
						args: map[string]any{
							"summary": "Describe this tool call", "toolSummary": "lower priority description",
							"lead_summary": map[string]any{"current_work": "legacy work", "next_step": "verify"},
						},
						wantWork: "legacy work",
					},
					{name: "bare string", args: map[string]any{"summary": "Describe this tool call"}},
					{name: "blank string", args: map[string]any{"summary": " \n "}},
					{
						name: "canonical object wins over alias",
						args: map[string]any{
							"summary":      map[string]any{"current_work": "canonical work"},
							"lead_summary": map[string]any{"current_work": "legacy work"},
							"toolSummary":  "Describe this tool call",
						},
						wantWork: "canonical work",
					},
					{name: "number", args: map[string]any{"summary": 123}, wantError: true},
					{name: "boolean", args: map[string]any{"summary": true}, wantError: true},
					{name: "empty array", args: map[string]any{"summary": []any{}}, wantError: true},
					{name: "array", args: map[string]any{"summary": []any{"work"}}, wantError: true},
					{
						name: "invalid canonical cannot fall back to alias",
						args: map[string]any{
							"summary":      42,
							"lead_summary": map[string]any{"current_work": "legacy work"},
						},
						wantError: true,
					},
				} {
					t.Run(tc.name, func(t *testing.T) {
						runner.calledNoArg, runner.calledWith = false, nil
						var resp string
						if route == "call" {
							resp = keyedCall(t, s, i+1, key, "call", map[string]any{
								"tool": "compact", "arguments": tc.args,
							})
						} else {
							resp = keyedCall(t, s, i+1, key, "compact", tc.args)
						}
						if got := toolIsError(t, resp); got != tc.wantError {
							t.Fatalf("isError=%v, want %v: %s", got, tc.wantError, resp)
						}
						if tc.wantError {
							if runner.calledNoArg || runner.calledWith != nil || !strings.Contains(toolText(t, resp), "must be a JSON object") {
								t.Fatalf("invalid summary must be refused before either runner method: %s", resp)
							}
							return
						}
						if tc.wantWork == "" {
							if !runner.calledNoArg || runner.calledWith != nil {
								t.Fatalf("metadata-only compact must call Compact: %s summary=%+v", resp, runner.calledWith)
							}
						} else if runner.calledNoArg || runner.calledWith == nil || runner.calledWith.Prose[3] != tc.wantWork {
							t.Fatalf("carry-forward summary mismatch: %s summary=%+v", resp, runner.calledWith)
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
	// strips it. The carry-forward object must still reach the handler.
	if got := wslive.ToolInputSummary(args, nil); got != "Describe this tool call" {
		t.Fatalf("legacy tool description=%q", got)
	}
	want := maps.Clone(args)
	delete(want, "summary")
	if refusal, ok := s.precheckToolArguments("compact", args); !ok || !reflect.DeepEqual(args, want) {
		t.Fatalf("legacy metadata was not consumed independently: args=%v refusal=%s", args, refusal)
	}
	if _, present := properties["summary"]; !present {
		t.Fatal("harvesting mutated the canonical schema")
	}
	canonical := map[string]any{"current_work": "canonical work"}
	args["summary"], args["toolSummary"] = canonical, "Describe this tool call"
	if refusal, ok := s.precheckToolArguments("compact", args); !ok || !reflect.DeepEqual(args["summary"], canonical) {
		t.Fatalf("canonical object was consumed: args=%v refusal=%s", args, refusal)
	}
	if _, present := args["toolSummary"]; present {
		t.Fatal("hidden metadata alias was not consumed alongside canonical object")
	}
}
