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
}
