package mcp

import (
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestPreferDiagramScopesAndRendering(t *testing.T) {
	f := newWhiteboardFixture(t)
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
	rv, err := resolver.Get(f.key, wsconfig.ItemWorkflowPreferDiagram)
	if err != nil || rv.Value != "off" || string(rv.Scope) != "builtin" {
		t.Fatalf("builtin: %+v %v", rv, err)
	}
	baseline := read("whiteboard")
	for _, scope := range []string{"global", "project", "session"} {
		for _, value := range []string{"on", "off"} {
			tune("workflow.prefer_diagram", value, scope)
			rv, err = resolver.Get(f.key, wsconfig.ItemWorkflowPreferDiagram)
			if err != nil || rv.Value != value || string(rv.Scope) != scope {
				t.Fatalf("%s/%s: %+v %v", scope, value, rv, err)
			}
			body := read("whiteboard")
			if value == "off" && body != baseline {
				t.Fatal("off changed whiteboard bytes")
			}
			if value == "on" && !strings.Contains(body, "## Rules\n\n"+preferDiagramRule) {
				t.Fatal("rule missing from standalone rules")
			}
		}
	}
	tune("workflow.prefer_diagram", "on", "session")
	for _, enabled := range []string{"off", "on"} {
		tune("workflow.whiteboard_enabled", enabled, "session")
		for name, body := range map[string]string{"manual": toolText(t, f.call(t, "workflow_manual", map[string]any{})), "read": read(workflowManualPlaybookName)} {
			if strings.Contains(body, preferDiagramRule) != (enabled == "on") {
				t.Fatalf("%s board=%s: rule presence", name, enabled)
			}
			if enabled == "on" && !strings.Contains(body, "#### Rules\n\n"+preferDiagramRule) {
				t.Fatal("rule outside embedded rules")
			}
		}
	}
}
