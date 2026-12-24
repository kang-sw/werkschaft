package wsdoc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	workflowTemplateRel = "agents-plugin-wsflow/skills/lead-bootstrap/WORKFLOW.md"
	workflowRepoRel     = "ai-docs/WORKFLOW.md"
)

// readWorkflowSource reads from the repository source tree, not the embedded
// package, so a stale generated copy cannot mask drift.
func readWorkflowSource(t *testing.T, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(raw)
}

func TestWorkflowRepoCopyMatchesShippedTemplate(t *testing.T) {
	tmpl := readWorkflowSource(t, workflowTemplateRel)
	repo := readWorkflowSource(t, workflowRepoRel)
	if tmpl != repo {
		t.Fatalf("%s drifted from %s; copy the template over the repo file", workflowRepoRel, workflowTemplateRel)
	}
}

func TestWorkflowGuideContractMarkers(t *testing.T) {
	guide := readWorkflowSource(t, workflowTemplateRel)

	// Concrete heading examples must satisfy the live verify regexes and
	// appear in the guide in the documented placeholder form.
	if !ticketResultHeadingRE.MatchString("### Result (abc1234) - 2026-01-02") {
		t.Fatalf("live Result heading regex no longer matches the documented form")
	}
	if !ticketEditionHeadingRE.MatchString("#### Edition (abc1234) - 2026-01-02") {
		t.Fatalf("live Edition heading regex no longer matches the documented form")
	}
	markers := []string{
		"### Result (<short-hash>) - YYYY-MM-DD",
		"#### Edition (<short-hash>) - YYYY-MM-DD",
		"`idea/`", "`todo/`", "`ready/`", "`.done/`", "`.dropped/`",
		"## Route Facts",
		"## Open Decision Queue",
		"## Outcome Ledger",
		"## Tickets",
		"## Execution Model",
	}
	for _, m := range markers {
		if !strings.Contains(guide, m) {
			t.Errorf("%s is missing contract marker %q", workflowTemplateRel, m)
		}
	}

	// The same section names must still exist in the bundled conventions.
	conv, err := os.ReadFile(filepath.Join("conventions", "ticket-conventions.md"))
	if err != nil {
		t.Fatalf("read ticket-conventions.md: %v", err)
	}
	for _, m := range []string{"### Result (<short-hash>) - YYYY-MM-DD", "#### Edition (<short-hash>) - YYYY-MM-DD", "## Outcome Ledger"} {
		want := strings.TrimLeft(m, "# ")
		if !strings.Contains(string(conv), want) {
			t.Errorf("ticket-conventions.md no longer contains %q; update %s", want, workflowTemplateRel)
		}
	}
}
