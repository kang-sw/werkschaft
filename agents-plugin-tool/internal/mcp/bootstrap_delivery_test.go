package mcp

import (
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

func TestBootstrapTemplateDelivery(t *testing.T) {
	s, root, key := tierManualFixture(t)
	t.Setenv("WS_RSRC_DEV_CHECKOUT", "")
	skills, err := wsrsrc.PackageSkills("ws")
	if err != nil {
		t.Fatal(err)
	}
	resources, err := wsrsrc.PackageResources("ws")
	if err != nil {
		t.Fatal(err)
	}
	read := callToolWithKey(t, s, 10, key, "playbook.read", map[string]any{"name": "lead-bootstrap"})
	bodies := map[string]string{"read": read}
	for _, harness := range []string{"agy", "codex", "claude"} {
		t.Cleanup(func() { drainMCPBackground(t) })
		body, err := RenderLeadPlaybook(os.Environ(), root, HostedRender{Harness: harness, PlaybookCommands: true}, key, "lead-bootstrap")
		if err != nil {
			t.Fatal(err)
		}
		bodies[harness] = body
	}
	rendered, _, err := renderPlaybookBody(s, resources, "lead-bootstrap", nil, wsconfig.Options{}, "", "", "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	bodies["render"] = rendered
	for _, file := range []string{"AGENTS.template.md", "WORKFLOW.md"} {
		source, err := fs.ReadFile(skills, "lead-bootstrap/"+file)
		if err != nil {
			t.Fatal(err)
		}
		for surface, body := range bodies {
			if !strings.Contains(body, string(source)) {
				t.Errorf("%s lacks verbatim %s", surface, file)
			}
		}
	}
	for _, marker := range []string{"<!-- MIGRATION CHECKLIST", "<!-- Template Version:"} {
		if !strings.Contains(read, marker) {
			t.Errorf("missing %s", marker)
		}
	}
	source, err := fs.ReadFile(resources, "lead-bootstrap/lead-bootstrap.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), "in this skill directory") {
		t.Fatal("local-only source guidance")
	}
}
