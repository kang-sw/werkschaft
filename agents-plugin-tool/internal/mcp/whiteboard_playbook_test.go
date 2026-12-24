package mcp

import (
	"strings"
	"testing"
)

func TestWhiteboardPlaybookStreamGuidanceProductModes(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			t.Setenv(envNamespace, namespace)
			if namespace == "wsflow" {
				t.Setenv(envNoAgent, "1")
			} else {
				t.Setenv(envNoAgent, "")
			}
			f := newWhiteboardFixture(t)
			body := toolText(t, f.call(t, "playbook.read", map[string]any{"name": "whiteboard"}))
			if strings.TrimSpace(body) == "" {
				t.Fatal("whiteboard playbook is empty")
			}
			for _, want := range []string{"by default for structured explanations", "absent", "<wb:raw>", namespace + "/whiteboard.query", namespace + ":lead-ticket", "# Interactive views", namespace + `/convention.read(name: "ws-view")`} {
				if !strings.Contains(body, want) {
					t.Fatalf("%s render missing namespace token %q", namespace, want)
				}
			}
			for _, want := range []string{
				`wb:reply`, "single trimmed UTF-8 line", "1024 B", "duplicate `about`",
				"non-empty valid UTF-8", "65,536 B", "before/after `<` escaping", "U+FDD0",
				"headings, tables, raw/block HTML, images", "nested `<wb:*>`",
				"non-`<ws:wref>`", "inert tag examples", "Markdown code spans",
				"fenced code", "escaped/`<wb:raw>`/CDATA literals stay allowed",
			} {
				if !strings.Contains(body, want) {
					t.Errorf("render missing reply constraint %q", want)
				}
			}
			for _, recipe := range []string{"xml recipe", "# View recipes"} {
				if strings.Contains(body, recipe) {
					t.Fatalf("lead whiteboard render leaked recipe text %q", recipe)
				}
			}
			for _, unresolved := range []string{"{{.McpNamespace}}", "{{.SkillNamespace}}"} {
				if strings.Contains(body, unresolved) {
					t.Fatalf("unresolved namespace token %q", unresolved)
				}
			}
			if namespace == "wsflow" && (strings.Contains(body, "`ws/") || strings.Contains(body, "`ws:")) {
				t.Fatal("wsflow guidance leaked the ws namespace")
			}
		})
	}
}
