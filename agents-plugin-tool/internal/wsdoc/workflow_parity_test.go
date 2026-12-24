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
	// Placeholder forms, with sample values substituted, must satisfy the live
	// regexes; this ties the guide text itself to tickets_verify.go.
	sub := strings.NewReplacer("<short-hash>", "abc1234", "YYYY-MM-DD", "2026-01-02")
	for _, p := range []struct {
		placeholder string
		ok          func(string) bool
	}{
		{"### Result (<short-hash>) - YYYY-MM-DD", ticketResultHeadingRE.MatchString},
		{"#### Edition (<short-hash>) - YYYY-MM-DD", ticketEditionHeadingRE.MatchString},
	} {
		if !strings.Contains(guide, p.placeholder) {
			t.Errorf("%s is missing heading form %q", workflowTemplateRel, p.placeholder)
		} else if !p.ok(sub.Replace(p.placeholder)) {
			t.Errorf("heading form %q no longer matches the live verify regex", p.placeholder)
		}
	}
	for _, m := range []string{"`idea/`", "`todo/`", "`ready/`", "`.done/`", "`.dropped/`"} {
		if !strings.Contains(guide, m) {
			t.Errorf("%s is missing status directory %q", workflowTemplateRel, m)
		}
	}
	lines := map[string]bool{}
	for _, l := range strings.Split(guide, "\n") {
		lines[l] = true
	}
	for _, h := range []string{"## Tickets", "## Execution Model"} {
		if !lines[h] {
			t.Errorf("%s is missing section heading line %q", workflowTemplateRel, h)
		}
	}
	for _, tok := range []string{"## Route Facts", "## Open Decision Queue", "## Outcome Ledger"} {
		if !strings.Contains(guide, "`"+tok+"`") {
			t.Errorf("%s is missing section name %q", workflowTemplateRel, tok)
		}
	}

	// The same section names must still exist in the bundled conventions.
	conv, err := os.ReadFile(filepath.Join("conventions", "ticket-conventions.md"))
	if err != nil {
		t.Fatalf("read ticket-conventions.md: %v", err)
	}
	for _, want := range []string{"### Result (<short-hash>) - YYYY-MM-DD", "#### Edition (<short-hash>) - YYYY-MM-DD", "## Outcome Ledger"} {
		if !strings.Contains(string(conv), want) {
			t.Errorf("ticket-conventions.md no longer contains %q; update %s", want, workflowTemplateRel)
		}
	}
}
