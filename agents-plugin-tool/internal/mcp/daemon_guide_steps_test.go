package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func highlightArgs(key string, extra map[string]any) map[string]any {
	args := map[string]any{"session_key": key, "action": "show"}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

// A legacy single-step call parses to exactly the request it always did.
func TestDaemonHighlightLegacyArgsUnchanged(t *testing.T) {
	s, key, _, host := bodyGuideConnection(t, wsagent.BackendClaude)
	res := callToolOnce(t, s, 1, daemonHighlightTool, highlightArgs(key, map[string]any{
		"id": "a", "style": "ring", "comment": "Here", "target": map[string]any{"selector": "#a"},
	}))
	if toolIsError(t, res) {
		t.Fatalf("legacy call = %s", res)
	}
	r := host.lastHighlight
	if r.Action != "show" || r.ID != "a" || r.Style != "ring" || r.Comment != "Here" || r.Target == nil || r.Target.Selector != "#a" {
		t.Fatalf("legacy request = %+v", r)
	}
	if r.Interaction != "" || r.NextLabel != "" || r.AfterClickMessage != "" || r.OffTargetMessage != "" || r.NextPrepMessage != "" || r.FinishLabel != "" || r.IsFinal || len(r.Steps) != 0 {
		t.Fatalf("legacy call picked up hybrid fields: %+v", r)
	}
}

func TestDaemonHighlightHybridArgsReachTheHost(t *testing.T) {
	s, key, _, host := bodyGuideConnection(t, wsagent.BackendClaude)
	res := callToolOnce(t, s, 1, daemonHighlightTool, highlightArgs(key, map[string]any{
		"target": map[string]any{"selector": "#a"}, "interaction": "click", "next_label": "Go",
		"after_click_message": "Nice", "off_target_message": "Nope", "next_prep_message": "Wait", "finish_label": "Done", "is_final": true,
	}))
	if toolIsError(t, res) {
		t.Fatalf("hybrid call = %s", res)
	}
	r := host.lastHighlight
	if r.Interaction != "click" || r.NextLabel != "Go" || r.AfterClickMessage != "Nice" || r.OffTargetMessage != "Nope" || r.NextPrepMessage != "Wait" || r.FinishLabel != "Done" || !r.IsFinal {
		t.Fatalf("hybrid request = %+v", r)
	}

	host.highlightResp.Steps = 2
	host.highlightResp.TargetKind = "steps"
	res = callToolOnce(t, s, 2, daemonHighlightTool, highlightArgs(key, map[string]any{
		"steps": []any{
			map[string]any{"selector": "#one", "message": "One", "next_label": "Go"},
			map[string]any{"target": map[string]any{"text": "Two"}, "interaction": "click", "style": "ring", "finish_label": "Done", "is_final": true},
		},
	}))
	if toolIsError(t, res) {
		t.Fatalf("steps call = %s", res)
	}
	if !strings.Contains(res, "steps=2") {
		t.Fatalf("compact result lacks steps count: %s", res)
	}
	r = host.lastHighlight
	if len(r.Steps) != 2 || r.Steps[0].Selector != "#one" || r.Steps[0].Message != "One" || r.Steps[0].NextLabel != "Go" ||
		r.Steps[1].Target == nil || r.Steps[1].Target.Text != "Two" || r.Steps[1].Interaction != "click" || r.Steps[1].FinishLabel != "Done" || !r.Steps[1].IsFinal {
		t.Fatalf("steps request = %+v", r.Steps)
	}
}

func TestDaemonHighlightHybridArgsAreValidatedBeforeTheHost(t *testing.T) {
	s, key, _, host := bodyGuideConnection(t, wsagent.BackendClaude)
	before := host.highlightCalls
	for i, extra := range []map[string]any{
		{"after_click_message": 5},
		{"finish_label": []any{"x"}},
		{"is_final": "yes"},
		{"steps": "one"},
		{"steps": []any{"one"}},
		{"steps": []any{map[string]any{"selector": "#a", "bogus": true}}},
		{"steps": []any{map[string]any{"selector": 7}}},
		{"steps": []any{map[string]any{"target": "x"}}},
		{"steps": []any{map[string]any{"target": map[string]any{"xpath": "//a"}}}},
		{"steps": []any{map[string]any{"selector": "#a", "is_final": "no"}}},
	} {
		res := callToolOnce(t, s, 10+i, daemonHighlightTool, highlightArgs(key, extra))
		if !toolIsError(t, res) && !strings.Contains(res, `"error"`) {
			t.Fatalf("invalid hybrid args %v accepted: %s", extra, res)
		}
	}
	if host.highlightCalls != before {
		t.Fatal("invalid hybrid args reached the host")
	}
}

// An explicit empty steps array is rejected up front instead of silently
// falling back to the single-step fields.
func TestDaemonHighlightEmptyStepsRejected(t *testing.T) {
	s, key, _, host := bodyGuideConnection(t, wsagent.BackendClaude)
	before := host.highlightCalls
	res := callToolOnce(t, s, 40, daemonHighlightTool, highlightArgs(key, map[string]any{"steps": []any{}}))
	if !toolIsError(t, res) || !strings.Contains(res, "steps must not be empty") {
		t.Fatalf("empty steps accepted or wrong error: %s", res)
	}
	if host.highlightCalls != before {
		t.Fatal("empty steps reached the host")
	}
}

func TestDaemonHighlightSchemaDeclaresHybridFields(t *testing.T) {
	s, _, _, _ := bodyGuideConnection(t, wsagent.BackendClaude)
	spec := callToolsList(t, s)
	if !strings.Contains(spec, daemonHighlightTool) {
		t.Fatalf("highlight tool not listed: %s", spec)
	}
	for _, field := range []string{"interaction", "next_label", "after_click_message", "off_target_message", "next_prep_message", "finish_label", "is_final", "steps"} {
		if !strings.Contains(spec, `"`+field+`"`) {
			t.Errorf("schema lacks %s", field)
		}
	}
	for _, name := range []string{"guide_step", "guide_finished"} {
		if !strings.Contains(spec, name) {
			t.Errorf("monitor schema lacks %s", name)
		}
	}
}
