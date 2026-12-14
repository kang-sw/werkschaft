package mcp

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

func TestPreferDiagramScopesAndRendering(t *testing.T) {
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
	rv, err := resolver.Get(f.key, wsconfig.ItemWorkflowPreferDiagram)
	if err != nil || rv.Value != "off" || string(rv.Scope) != "builtin" {
		t.Fatalf("builtin: %+v %v", rv, err)
	}
	baseline := read("whiteboard")
	for _, want := range []string{"<ws:view>", "<v:mermaid>", `convention.read(name: "ws-view")`} {
		if !strings.Contains(preferDiagramRule, want) {
			t.Fatalf("diagram recommendation missing %q", want)
		}
	}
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

func TestPreferDiagramCustomRules(t *testing.T) {
	t.Parallel()

	for _, example := range []string{
		"```text\n## Rules\nexample\n```\n",
		"~~~text\n## Rules\nexample\n~~~\n",
		"````text\n```\n## Rules\nexample\n````\n",
		"### Rules\nsubsection\n",
		"No rules heading.\n",
	} {
		for _, realRules := range []bool{false, true} {
			body := "# Whiteboard\n\n## Examples\n" + example
			if realRules {
				body += "\n## Rules\n\n- Existing rule.\n"
			}
			got := injectDiagramRule(body)
			if !strings.Contains(got, example) {
				t.Fatalf("example changed: %q", got)
			}
			if strings.Count(got, preferDiagramRule) != 1 || !strings.Contains(got, "\n## Rules\n\n"+preferDiagramRule) {
				t.Fatalf("missing actual rules: %q", got)
			}
			if realRules && !strings.Contains(got, preferDiagramRule+"\n\n- Existing rule.") {
				t.Fatalf("insertion missed actual heading: %q", got)
			}
		}
	}
}

func TestPreferDiagramEmbeddedSectionIgnoresEarlierExamples(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	earlier := "# Manual\n\n```text\n### Whiteboard\n#### Rules\nexample\n```\n\n### Whiteboard\n\n#### Rules\nEarlier override.\n"
	for _, realRules := range []bool{false, true} {
		example := "~~~text\n## Rules\nexample\n~~~\n"
		custom := "---\nkind: print\n---\n# Whiteboard\n\n" + example + "\n### Rules\nDeeper heading.\n"
		if realRules {
			custom += "\n## Rules\n\n- Existing rule.\n"
		}
		manifest := fmt.Sprintf(`{"schema_version":1,"files":{"whiteboard/whiteboard.md":"%x"}}`, sha256.Sum256([]byte(custom)))
		rsrc := fstest.MapFS{
			"whiteboard/whiteboard.md": &fstest.MapFile{Data: []byte(custom)},
			"manifest.json":            &fstest.MapFile{Data: []byte(manifest)},
		}
		got, err := applyWhiteboardVariants(f.s, rsrc, workflowManualPlaybookName, earlier, true, true, false, f.s.sessionConfigOptions(f.key))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(got, earlier) {
			t.Fatalf("earlier override changed: %q", got)
		}
		appended := strings.TrimPrefix(got, earlier)
		if !strings.Contains(appended, example) {
			t.Fatalf("embedded example changed: %q", appended)
		}
		if strings.Count(got, preferDiagramRule) != 1 || !strings.Contains(appended, "\n#### Rules\n\n"+preferDiagramRule) {
			t.Fatalf("missing embedded rules: %q", got)
		}
	}
}
