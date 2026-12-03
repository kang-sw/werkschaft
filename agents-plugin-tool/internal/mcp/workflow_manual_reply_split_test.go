package mcp

import (
	"strings"
	"testing"
)

func TestWorkflowManualOmitsReplySplitGuidance(t *testing.T) {
	s, _, key := tierManualFixture(t)
	manual := callToolWithKey(t, s, 2, key, "workflow_manual", nil)
	if !strings.Contains(manual, "## Session Key") {
		t.Fatalf("workflow_manual did not return the CLI manual: %s", manual)
	}
	if strings.Contains(manual, "<ws:split/>") {
		t.Fatal("hosted Lead reply split guidance leaked into workflow_manual")
	}
	if strings.Contains(manual, "In hosted chat replies, <ws:view>") {
		t.Fatal("hosted Lead article guidance leaked into workflow_manual")
	}
}

func TestWorkflowManualDefaultViewGuidance(t *testing.T) {
	s, _, key := tierManualFixture(t)
	manual := callToolWithKey(t, s, 3, key, "playbook.read", map[string]any{"name": "lead-workflow-manual"})
	for _, want := range []string{"author", "by default", "1–2 line confirmations", "<v:article>", "<v:beat num=", "<v:lead>", "<v:compare>", "<v:deep>", "<v:mermaid>"} {
		if !strings.Contains(manual, want) {
			t.Fatalf("manual missing %q", want)
		}
	}
}
