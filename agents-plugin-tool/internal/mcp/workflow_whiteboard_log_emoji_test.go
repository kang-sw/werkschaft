package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestWhiteboardLogEmojiScopesAndRendering(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	tune := func(key, value, scope string) {
		t.Helper()
		args := map[string]any{"key": key, "value": value}
		if scope != "" {
			args["scope"] = scope
		}
		if resp := f.call(t, "config.tune", args); isToolError(resp) {
			t.Fatal(resp)
		}
	}
	read := func(name string) string {
		t.Helper()
		body, err := f.s.readPlaybook(name, f.key, nil)
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	resolver := f.s.sessionResolver(f.key, builtinConfigDefaults())
	rv, err := resolver.Get(f.key, wsconfig.ItemWorkflowWhiteboardLogEmoji)
	if err != nil || rv.Value != "off" || string(rv.Scope) != "builtin" {
		t.Fatalf("builtin: %+v %v", rv, err)
	}
	baseline := read("whiteboard")
	for _, want := range []string{"wb:log only", "single", "🔍", "🔧", "🧪", "✅", "⚠️", "does not apply to regular chat prose or chat bubbles"} {
		if !strings.Contains(whiteboardLogEmojiRule, want) {
			t.Fatalf("missing scope/status %q", want)
		}
	}
	if resp := f.call(t, "config.tune", map[string]any{"key": "workflow.whiteboard_log_emoji", "value": "invalid"}); !isToolError(resp) {
		t.Fatal("invalid enum accepted")
	}
	for _, tool := range []string{"config.list", "config.get"} {
		args := map[string]any{}
		if tool == "config.get" {
			args["key"] = "workflow.whiteboard_log_emoji"
		}
		resp := f.call(t, tool, args)
		if isToolError(resp) || !strings.Contains(toolText(t, resp), "workflow.whiteboard_log_emoji") {
			t.Fatalf("%s: %v", tool, resp)
		}
	}
	for _, scope := range []string{"global", "repo", "project", "session"} {
		for _, value := range []string{"on", "off"} {
			tune("workflow.whiteboard_log_emoji", value, scope)
			rv, err = resolver.Get(f.key, wsconfig.ItemWorkflowWhiteboardLogEmoji)
			if err != nil || rv.Value != value || string(rv.Scope) != scope {
				t.Fatalf("%s/%s: %+v %v", scope, value, rv, err)
			}
			body := read("whiteboard")
			if value == "off" && body != baseline {
				t.Fatal("off changed whiteboard bytes")
			}
			if value == "on" && !strings.Contains(body, "## Rules\n\n"+whiteboardLogEmojiRule) {
				t.Fatal("rule missing from standalone rules")
			}
		}
	}
	tune("workflow.whiteboard_enabled", "on", "session")
	for _, body := range []string{toolText(t, f.call(t, "workflow_manual", map[string]any{})), read(workflowManualPlaybookName)} {
		if strings.Contains(body, whiteboardLogEmojiRule) {
			t.Fatal("off injected emoji rule into manual")
		}
	}
	tune("workflow.whiteboard_log_emoji", "on", "session")
	for _, enabled := range []string{"off", "on"} {
		tune("workflow.whiteboard_enabled", enabled, "session")
		for name, body := range map[string]string{"manual": toolText(t, f.call(t, "workflow_manual", map[string]any{})), "read": read(workflowManualPlaybookName)} {
			if strings.Contains(body, whiteboardLogEmojiRule) != (enabled == "on") {
				t.Fatalf("%s board=%s: rule presence", name, enabled)
			}
			if enabled == "on" && !strings.Contains(body, "#### Rules\n\n"+whiteboardLogEmojiRule) {
				t.Fatal("rule outside embedded rules")
			}
		}
	}
}
