package wsdoc

import (
	"fmt"
	"strings"
	"testing"
)

// validReadyTicketBody is a ready/ ticket that satisfies every hard
// guardrail and produces no soft warning.
const validReadyTicketBody = "---\n" +
	"title: Valid ready ticket\n" +
	"sage-review-design: completed\n" +
	"sage-review-completeness: completed\n" +
	"---\n\n" +
	"# Valid ready ticket\n\n" +
	sageRouteFactsSection +
	"## Phases\n\n" +
	"### Phase 1: First\n\n" +
	"### Result (abc123) - 2026-07-23\n\n" +
	"Done.\n"

func findingGuardrails(t *testing.T, findings []VerifyFinding) []string {
	t.Helper()
	out := make([]string, 0, len(findings))
	for _, f := range findings {
		out = append(out, f.Guardrail)
	}
	return out
}

func containsGuardrail(guardrails []string, want string) bool {
	for _, g := range guardrails {
		if g == want {
			return true
		}
	}
	return false
}

func TestTicketVerifyPassingFixtureIsOK(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/tickets/ready/260723-feat-valid.md", validReadyTicketBody)

	result, err := TicketVerify(root, []string{"ai-docs/tickets/ready/260723-feat-valid.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if !result.OK || len(result.Findings) != 0 {
		t.Fatalf("result = %#v, want OK with no findings", result)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("result.Warnings = %#v, want none", result.Warnings)
	}
}

func TestTicketVerifyRequiresAtLeastOnePath(t *testing.T) {
	if _, err := TicketVerify(t.TempDir(), nil); err == nil {
		t.Fatal("TicketVerify accepted empty paths")
	}
}

func TestTicketVerifySkipsNonTicketPaths(t *testing.T) {
	root := t.TempDir()
	result, err := TicketVerify(root, []string{"src/main.go", "ai-docs/manuals/demo.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if !result.OK || len(result.Findings) != 0 || len(result.Warnings) != 0 {
		t.Fatalf("result = %#v, want a clean no-op for non-ticket paths", result)
	}
}

func TestTicketVerifyBadStemIsHardFinding(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/tickets/todo/not-a-valid-stem.md", "---\ntitle: Bad stem\n---\n\nBody.\n")

	result, err := TicketVerify(root, []string{"ai-docs/tickets/todo/not-a-valid-stem.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if result.OK {
		t.Fatalf("result.OK = true, want false for a malformed stem")
	}
	if guardrails := findingGuardrails(t, result.Findings); !containsGuardrail(guardrails, "stem") {
		t.Fatalf("findings = %#v, want a stem guardrail finding", result.Findings)
	}
}

func TestTicketVerifyWrongStatusDirIsHardFinding(t *testing.T) {
	root := t.TempDir()
	// "wip" is accepted by wsgit's legacy ticketStatusStem set but is not one
	// of wsdoc.statusDirs' canonical five directories; verify must follow the
	// canonical set (see {#260720-wsdoc-commit-boundary} plan survey notes).
	mustWrite(t, root, "ai-docs/tickets/wip/260723-feat-demo.md", "---\ntitle: Demo\n---\n\nBody.\n")

	result, err := TicketVerify(root, []string{"ai-docs/tickets/wip/260723-feat-demo.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if result.OK {
		t.Fatalf("result.OK = true, want false for a wip status directory")
	}
	if guardrails := findingGuardrails(t, result.Findings); !containsGuardrail(guardrails, "status-dir") {
		t.Fatalf("findings = %#v, want a status-dir guardrail finding", result.Findings)
	}
}

func TestTicketVerifyReadySagePostureGuardrail(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
	}{
		{
			name: "missing",
			body: "---\ntitle: Missing posture\n---\n\nBody.\n",
		},
		{
			name: "blocked",
			body: "---\ntitle: Blocked posture\nsage-review-design: blocked\nsage-review-completeness: completed\n---\n\nBody.\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := "ai-docs/tickets/ready/260723-feat-" + tc.name + ".md"
			mustWrite(t, root, path, tc.body)

			result, err := TicketVerify(root, []string{path})
			if err != nil {
				t.Fatalf("TicketVerify returned error: %v", err)
			}
			if result.OK {
				t.Fatalf("result.OK = true, want false for %s ready sage-review posture", tc.name)
			}
			if guardrails := findingGuardrails(t, result.Findings); !containsGuardrail(guardrails, "ready-sage-posture") {
				t.Fatalf("findings = %#v, want a ready-sage-posture guardrail finding", result.Findings)
			}
		})
	}
}

func TestTicketVerifyMalformedFrontmatterFenceIsHardFinding(t *testing.T) {
	root := t.TempDir()
	// Opening fence present, closing fence missing.
	mustWrite(t, root, "ai-docs/tickets/todo/260723-feat-fence.md", "---\ntitle: No closing fence\n\n# Body\n")

	result, err := TicketVerify(root, []string{"ai-docs/tickets/todo/260723-feat-fence.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if result.OK {
		t.Fatalf("result.OK = true, want false for a missing closing frontmatter fence")
	}
	if guardrails := findingGuardrails(t, result.Findings); !containsGuardrail(guardrails, "frontmatter-fence") {
		t.Fatalf("findings = %#v, want a frontmatter-fence guardrail finding", result.Findings)
	}
}

func TestTicketVerifyFencedEmptyBodyIsNotFlagged(t *testing.T) {
	root := t.TempDir()
	// A legitimately fenced-but-empty-body ticket must not be flagged by the
	// frontmatter-fence guardrail (Codebase Findings, frontmatter.go note).
	mustWrite(t, root, "ai-docs/tickets/todo/260723-feat-empty-body.md", "---\ntitle: Empty body\n---\n")

	result, err := TicketVerify(root, []string{"ai-docs/tickets/todo/260723-feat-empty-body.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if guardrails := findingGuardrails(t, result.Findings); containsGuardrail(guardrails, "frontmatter-fence") {
		t.Fatalf("findings = %#v, frontmatter-fence guardrail must not fire on a fenced empty body", result.Findings)
	}
}

func TestTicketVerifyMalformedPhaseAndResultHeadingsAreHardFindings(t *testing.T) {
	root := t.TempDir()
	body := "---\ntitle: Malformed headings\n---\n\n" +
		"## Phases\n\n" +
		"### Phase First\n\n" + // missing "<n>: "
		"### Result 2026-07-23\n\n" + // missing "(<hash>) - "
		"Body.\n"
	mustWrite(t, root, "ai-docs/tickets/todo/260723-feat-headings.md", body)

	result, err := TicketVerify(root, []string{"ai-docs/tickets/todo/260723-feat-headings.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if result.OK {
		t.Fatalf("result.OK = true, want false for malformed Phase/Result headings")
	}
	guardrails := findingGuardrails(t, result.Findings)
	count := 0
	for _, g := range guardrails {
		if g == "phase-result-heading" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("phase-result-heading findings = %d, want 2 (one per malformed heading); findings=%#v", count, result.Findings)
	}
}

func TestTicketPhaseHeadingProblemsExamplesAndLineNumbers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
	}{
		{
			name:  "backticks",
			lines: []string{"```markdown", "### Result", "### Phase First", "#### Edition", "```"},
		},
		{
			name:  "indented tildes and longer close",
			lines: []string{"   ~~~markdown", "### Result", "### Phase First", "#### Edition", "  ~~~~  "},
		},
		{
			name:  "short mismatched and info-bearing fences do not close",
			lines: []string{" ````markdown", "```", "### Result", "~~~~", "#### Edition", "````text", "### Phase First", "   `````\t"},
		},
		{
			name:  "quotes and quoted fences",
			lines: []string{"> ### Result", "  > ### Phase First", "\t> > #### Edition", "> ```"},
		},
		{
			name:  "unclosed fence",
			lines: []string{"~~~", "### Result", "#### Edition", "### Phase First"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ticketPhaseHeadingProblems(strings.Join(tc.lines, "\n")); len(got) != 0 {
				t.Fatalf("example headings produced problems: %v", got)
			}
			if tc.name == "unclosed fence" {
				return
			}
			lines := append(append([]string{}, tc.lines...),
				"### Phase 1: Valid", "### Result (abc123) - 2026-07-23", "#### Edition (def456) - 2026-07-24",
				"### Phase First", "### Result", "#### Edition")
			got := ticketPhaseHeadingProblems(strings.Join(lines, "\n"))
			if len(got) != 3 {
				t.Fatalf("problems = %v, want only three real malformed headings", got)
			}
			for i, kind := range []string{"Phase", "Result", "Edition"} {
				want := fmt.Sprintf("line %d: malformed %s heading", len(tc.lines)+4+i, kind)
				if !strings.HasPrefix(got[i], want) {
					t.Errorf("problem = %q, want prefix %q", got[i], want)
				}
			}
		})
	}
}

func TestTicketPhaseHeadingProblemsInvalidFenceDoesNotHideHeadings(t *testing.T) {
	for _, opener := range []string{"    ```", "``", "```bad`info"} {
		t.Run(opener, func(t *testing.T) {
			got := ticketPhaseHeadingProblems(opener + "\n### Result\n")
			if len(got) != 1 || !strings.HasPrefix(got[0], "line 2: malformed Result heading") {
				t.Fatalf("problems = %v, want malformed Result at line 2", got)
			}
		})
	}
}

func TestTicketVerifyHeadingExamplesPass(t *testing.T) {
	root := t.TempDir()
	path := "ai-docs/tickets/ready/260723-feat-examples.md"
	body := validReadyTicketBody + "\n```markdown\n### Result\n### Phase First\n#### Edition\n```\n" +
		"\n~~~markdown\n### Result\n~~~\n> ### Result\n> #### Edition\n"
	mustWrite(t, root, path, body)
	result, err := TicketVerify(root, []string{path})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if !result.OK || len(result.Findings) != 0 || len(result.Warnings) != 0 {
		t.Fatalf("result = %#v, want OK with no findings or warnings", result)
	}
}

func TestTicketVerifyWellFormedPhaseAndResultHeadingsPass(t *testing.T) {
	root := t.TempDir()
	body := "---\ntitle: Well-formed headings\n---\n\n" +
		"## Phases\n\n" +
		"### Phase 1: First\n\n" +
		"### Result (abc123) - 2026-07-23\n\n" +
		"Done.\n\n" +
		"#### Edition (def456) - 2026-07-24\n\n" +
		"Tweak.\n"
	mustWrite(t, root, "ai-docs/tickets/todo/260723-feat-good-headings.md", body)

	result, err := TicketVerify(root, []string{"ai-docs/tickets/todo/260723-feat-good-headings.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if !result.OK {
		t.Fatalf("result = %#v, want OK for well-formed Phase/Result/Edition headings", result)
	}
}

func TestTicketVerifyCloseDateFieldGuardrail(t *testing.T) {
	for _, tc := range []struct {
		status string
		path   string
	}{
		{status: ".done", path: "ai-docs/tickets/.done/260723-feat-done.md"},
		{status: ".dropped", path: "ai-docs/tickets/.dropped/260723-feat-dropped.md"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			root := t.TempDir()
			mustWrite(t, root, tc.path, "---\ntitle: Closed without date\n---\n\nBody.\n")

			result, err := TicketVerify(root, []string{tc.path})
			if err != nil {
				t.Fatalf("TicketVerify returned error: %v", err)
			}
			if result.OK {
				t.Fatalf("result.OK = true, want false for a missing close date field in %s", tc.status)
			}
			if guardrails := findingGuardrails(t, result.Findings); !containsGuardrail(guardrails, "close-date-field") {
				t.Fatalf("findings = %#v, want a close-date-field guardrail finding", result.Findings)
			}
		})
	}
}

func TestTicketVerifyCloseDateFieldPresentPasses(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/tickets/.done/260723-feat-done.md", "---\ntitle: Closed\ncompleted: 2026-07-23\n---\n\nBody.\n")

	result, err := TicketVerify(root, []string{"ai-docs/tickets/.done/260723-feat-done.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if guardrails := findingGuardrails(t, result.Findings); containsGuardrail(guardrails, "close-date-field") {
		t.Fatalf("findings = %#v, close-date-field guardrail must not fire when completed: is set", result.Findings)
	}
}

// TestTicketVerifyReadyEmitsNoSpecAddressWarning pins the retired ready
// spec-address gate from tickets.verify's side: a ready/ ticket that names no
// spec passes clean, with neither a hard finding nor a warning about spec
// addressing.
func TestTicketVerifyReadyEmitsNoSpecAddressWarning(t *testing.T) {
	root := t.TempDir()
	body := "---\n" +
		"title: No spec addressing\n" +
		"sage-review-design: completed\n" +
		"sage-review-completeness: completed\n" +
		"---\n\nBody.\n"
	mustWrite(t, root, "ai-docs/tickets/ready/260723-feat-nospec.md", body)

	result, err := TicketVerify(root, []string{"ai-docs/tickets/ready/260723-feat-nospec.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if !result.OK {
		t.Fatalf("result.OK = false, want true for a ready ticket with no spec addressing; findings=%#v", result.Findings)
	}
	if guardrails := findingGuardrails(t, result.Findings); containsGuardrail(guardrails, "spec-address") {
		t.Fatalf("findings = %#v, the spec-address gate is retired", result.Findings)
	}
	for _, w := range result.Warnings {
		if w.Guardrail == "spec-address" {
			t.Fatalf("warnings = %#v, the spec-address gate is retired", result.Warnings)
		}
	}
}

// TestTicketVerifyReadySageGateStillRefusesUnstampedTicket is the other half of
// the same removal: unpicking the spec-address gate from the shared
// category-keyed mechanism must leave the sage gate exactly as it was, so an
// actionable ready/ ticket with no sage-review stamp is still a hard finding.
func TestTicketVerifyReadySageGateStillRefusesUnstampedTicket(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "ai-docs/tickets/ready/260723-feat-unstamped.md",
		"---\ntitle: Unstamped\n---\n\nBody.\n")

	result, err := TicketVerify(root, []string{"ai-docs/tickets/ready/260723-feat-unstamped.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if result.OK {
		t.Fatalf("result = %#v, want a hard finding: the sage gate still refuses an unstamped ready ticket", result)
	}
	if guardrails := findingGuardrails(t, result.Findings); !containsGuardrail(guardrails, "ready-sage-posture") {
		t.Fatalf("findings = %#v, want the ready-sage-posture guardrail", result.Findings)
	}
}

// A ready/ implementation ticket with no ## Route Facts section reaches a
// worker that can only stop; git mv and direct creation bypass tickets.move's
// tip, so verify warns. The warning is soft and skips non-implementation
// categories.
func TestTicketVerifyWarnsForReadyTicketWithoutRouteFacts(t *testing.T) {
	root := t.TempDir()
	path := "ai-docs/tickets/ready/260723-feat-nofacts.md"
	body := "---\ntitle: No facts\nsage-review-design: completed\nsage-review-completeness: completed\n---\n\nBody.\n"
	mustWrite(t, root, path, body)

	result, err := TicketVerify(root, []string{path})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if !result.OK {
		t.Fatalf("result = %#v, the route-facts warning must not block", result)
	}
	var found bool
	for _, w := range result.Warnings {
		if w.Guardrail == "route-facts" && strings.Contains(w.Message, "ticket-handler") && strings.Contains(w.Message, "populate-facts") && strings.Contains(w.Message, "explicit commit branch") && !strings.Contains(w.Message, "ticket-fact-populator") {
			found = true
		}
	}
	if !found {
		t.Fatalf("warnings = %#v, want a route-facts warning naming ticket-handler populate-facts with the explicit commit branch", result.Warnings)
	}

	mustWrite(t, root, path, strings.Replace(body, "Body.", sageRouteFactsSection+"Body.", 1))
	result, err = TicketVerify(root, []string{path})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range result.Warnings {
		if w.Guardrail == "route-facts" {
			t.Fatalf("warnings = %#v, a ticket with the section must not warn", result.Warnings)
		}
	}
}

func TestTicketVerifyReadyExemptCategoryIsClean(t *testing.T) {
	root := t.TempDir()
	// research is exempt from both sage-review stages
	// (sageReviewStageRequirement), so this fixture is a clean pass with no
	// findings and no warnings.
	body := "---\ntitle: Research ticket\n---\n\nBody.\n"
	mustWrite(t, root, "ai-docs/tickets/ready/260723-research-nospec.md", body)

	result, err := TicketVerify(root, []string{"ai-docs/tickets/ready/260723-research-nospec.md"})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if !result.OK {
		t.Fatalf("result = %#v, want OK for an exempt-category ready ticket", result)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("warnings = %#v, want none for an exempt category", result.Warnings)
	}
}

func TestTicketVerifyReportsPathOnEveryFinding(t *testing.T) {
	root := t.TempDir()
	path := "ai-docs/tickets/todo/bad-stem.md"
	mustWrite(t, root, path, "---\ntitle: Bad\n---\n\nBody.\n")

	result, err := TicketVerify(root, []string{path})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	for _, finding := range result.Findings {
		if finding.Path != path {
			t.Fatalf("finding.Path = %q, want %q; finding=%#v", finding.Path, path, finding)
		}
	}
}

func TestTicketVerifyFileNotFoundIsHardFinding(t *testing.T) {
	root := t.TempDir()
	path := "ai-docs/tickets/todo/260723-feat-missing.md"

	result, err := TicketVerify(root, []string{path})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if result.OK {
		t.Fatalf("result.OK = true, want false for a ticket path that does not exist on disk")
	}
	if guardrails := findingGuardrails(t, result.Findings); !containsGuardrail(guardrails, "file-exists") {
		t.Fatalf("findings = %#v, want a file-exists guardrail finding", result.Findings)
	}
}

func TestTicketVerifyUnresolvedPhaseIsSoftWarnOnly(t *testing.T) {
	root := t.TempDir()
	body := "---\ntitle: Closed with open phase\ncompleted: 2026-07-23\n---\n\n" +
		"## Phases\n\n" +
		"### Phase 1: First\n\n" +
		"### Result (abc123) - 2026-07-23\n\n" +
		"Done.\n\n" +
		"### Phase 2: Second\n\n" +
		"Never resolved.\n"
	path := "ai-docs/tickets/.done/260723-feat-openphase.md"
	mustWrite(t, root, path, body)

	result, err := TicketVerify(root, []string{path})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if !result.OK {
		t.Fatalf("result.OK = false, want true: unresolved-phases must warn, not block; findings=%#v", result.Findings)
	}
	if guardrails := findingGuardrails(t, result.Findings); containsGuardrail(guardrails, "unresolved-phases") {
		t.Fatalf("findings = %#v, unresolved-phases must never be a hard finding", result.Findings)
	}
	warningGuardrails := make([]string, 0, len(result.Warnings))
	for _, w := range result.Warnings {
		warningGuardrails = append(warningGuardrails, w.Guardrail)
	}
	if !containsGuardrail(warningGuardrails, "unresolved-phases") {
		t.Fatalf("warnings = %#v, want an unresolved-phases warning", result.Warnings)
	}
}

func TestTicketVerifyUnresolvedPhaseSkipsDroppedPhases(t *testing.T) {
	root := t.TempDir()
	body := "---\ntitle: Closed with dropped phase\ndropped: 2026-07-23\n---\n\n" +
		"## Phases\n\n" +
		"### Phase 1: First [dropped]\n\n" +
		"Never run.\n"
	path := "ai-docs/tickets/.dropped/260723-feat-droppedphase.md"
	mustWrite(t, root, path, body)

	result, err := TicketVerify(root, []string{path})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	if guardrails := findingGuardrails(t, result.Findings); containsGuardrail(guardrails, "unresolved-phases") {
		t.Fatalf("findings = %#v, a [dropped] phase must not be flagged", result.Findings)
	}
	warningGuardrails := make([]string, 0, len(result.Warnings))
	for _, w := range result.Warnings {
		warningGuardrails = append(warningGuardrails, w.Guardrail)
	}
	if containsGuardrail(warningGuardrails, "unresolved-phases") {
		t.Fatalf("warnings = %#v, a [dropped] phase must not be flagged", result.Warnings)
	}
}

// TestTicketVerifyMessagesAreActionable is a light smoke check that finding
// messages carry enough text to act on, not just a bare guardrail label.
func TestTicketVerifyMessagesAreActionable(t *testing.T) {
	root := t.TempDir()
	path := "ai-docs/tickets/ready/260723-feat-blocked.md"
	mustWrite(t, root, path, "---\ntitle: Blocked\nsage-review-design: blocked\nsage-review-completeness: completed\n---\n\nBody.\n")

	result, err := TicketVerify(root, []string{path})
	if err != nil {
		t.Fatalf("TicketVerify returned error: %v", err)
	}
	found := false
	for _, finding := range result.Findings {
		if finding.Guardrail == "ready-sage-posture" {
			found = true
			if !strings.Contains(finding.Message, "blocked") {
				t.Fatalf("message = %q, want it to mention the blocked posture", finding.Message)
			}
		}
	}
	if !found {
		t.Fatalf("findings = %#v, want a ready-sage-posture finding", result.Findings)
	}
}

func TestTicketVerifyRouteFactValueValidation(t *testing.T) {
	invalidFacts := "## Route Facts\n\n| fact | value |\n|---|---|\n| scope.test_surface | existing + new |\n\n"
	validFacts := "## Route Facts\n\n| fact | value |\n|---|---|\n| scope.span | single-file |\n| scope.test_surface | existing |\n\n"

	t.Run("ready invalid value is hard finding", func(t *testing.T) {
		root := t.TempDir()
		path := "ai-docs/tickets/ready/260723-feat-invalid-facts.md"
		body := "---\ntitle: Invalid facts\nsage-review-design: completed\nsage-review-completeness: completed\n---\n\n" +
			invalidFacts + "Body.\n"
		mustWrite(t, root, path, body)

		result, err := TicketVerify(root, []string{path})
		if err != nil {
			t.Fatalf("TicketVerify returned error: %v", err)
		}
		if result.OK {
			t.Fatalf("result.OK = true, want false for invalid ## Route Facts in ready/")
		}
		var found bool
		for _, f := range result.Findings {
			if f.Guardrail == "route-facts" && strings.Contains(f.Message, "invalid ## Route Facts") {
				found = true
			}
		}
		if !found {
			t.Fatalf("findings = %#v, want route-facts finding containing %q", result.Findings, "invalid ## Route Facts")
		}
	})

	t.Run("ready valid route facts passes clean", func(t *testing.T) {
		root := t.TempDir()
		path := "ai-docs/tickets/ready/260723-feat-valid-facts.md"
		body := "---\ntitle: Valid facts\nsage-review-design: completed\nsage-review-completeness: completed\n---\n\n" +
			validFacts + "Body.\n"
		mustWrite(t, root, path, body)

		result, err := TicketVerify(root, []string{path})
		if err != nil {
			t.Fatalf("TicketVerify returned error: %v", err)
		}
		if !result.OK || len(result.Findings) != 0 || len(result.Warnings) != 0 {
			t.Fatalf("result = %#v, want OK with zero findings and zero warnings", result)
		}
	})

	t.Run("ready exempt category skips invalid value", func(t *testing.T) {
		for _, stem := range []string{"260723-epic-exempt", "260723-research-exempt"} {
			t.Run(stem, func(t *testing.T) {
				root := t.TempDir()
				path := "ai-docs/tickets/ready/" + stem + ".md"
				body := "---\ntitle: Exempt\nsage-review-design: completed\nsage-review-completeness: completed\n---\n\n" + invalidFacts + "Body.\n"
				mustWrite(t, root, path, body)

				result, err := TicketVerify(root, []string{path})
				if err != nil {
					t.Fatalf("TicketVerify returned error: %v", err)
				}
				if !result.OK || len(result.Findings) != 0 || len(result.Warnings) != 0 {
					t.Fatalf("result = %#v, want OK with zero findings and zero warnings for exempt category", result)
				}
			})
		}
	})

	t.Run("todo invalid value is soft warning only", func(t *testing.T) {
		root := t.TempDir()
		path := "ai-docs/tickets/todo/260723-feat-todo-invalid-facts.md"
		body := "---\ntitle: Todo invalid facts\n---\n\n" + invalidFacts + "Body.\n"
		mustWrite(t, root, path, body)

		result, err := TicketVerify(root, []string{path})
		if err != nil {
			t.Fatalf("TicketVerify returned error: %v", err)
		}
		if !result.OK || len(result.Findings) != 0 {
			t.Fatalf("result = %#v, want OK with zero findings for todo/ invalid route facts", result)
		}
		var found bool
		for _, w := range result.Warnings {
			if w.Guardrail == "route-facts" && strings.Contains(w.Message, "invalid ## Route Facts") {
				found = true
			}
		}
		if !found {
			t.Fatalf("warnings = %#v, want route-facts warning containing %q", result.Warnings, "invalid ## Route Facts")
		}
	})

	t.Run("done invalid value is not validated", func(t *testing.T) {
		root := t.TempDir()
		path := "ai-docs/tickets/.done/260723-feat-done-invalid-facts.md"
		body := "---\ntitle: Done invalid facts\ncompleted: 2026-07-23\n---\n\n" + invalidFacts + "Body.\n"
		mustWrite(t, root, path, body)

		result, err := TicketVerify(root, []string{path})
		if err != nil {
			t.Fatalf("TicketVerify returned error: %v", err)
		}
		for _, f := range result.Findings {
			if f.Guardrail == "route-facts" {
				t.Fatalf("findings = %#v, want zero route-facts findings on .done/", result.Findings)
			}
		}
		for _, w := range result.Warnings {
			if w.Guardrail == "route-facts" {
				t.Fatalf("warnings = %#v, want zero route-facts warnings on .done/", result.Warnings)
			}
		}
	})
}

func TestTicketVerifyBlockedByValidation(t *testing.T) {
	cases := []struct {
		name        string
		status      string
		frontmatter string
		body        string
		wantFinding bool
		wantSpec    string
	}{
		{
			name:        "valid scalar",
			status:      "todo",
			frontmatter: "blocked-by: 260101-feat-a\n",
		},
		{
			name:        "valid block sequence",
			status:      "todo",
			frontmatter: "blocked-by:\n  - 260101-feat-a\n  - 260101-feat-b#phase2\n",
		},
		{
			name:        "valid flow single",
			status:      "todo",
			frontmatter: "blocked-by: [260101-feat-a]\n",
		},
		{
			name:        "valid flow multi with phase",
			status:      "todo",
			frontmatter: "blocked-by: [260101-feat-a, 260101-feat-b#phase2]\n",
		},
		{
			name:        "valid ready flow sequence",
			status:      "ready",
			frontmatter: "sage-review-design: completed\nsage-review-completeness: completed\nblocked-by: [260101-feat-a]\n",
			body:        sageRouteFactsSection + "Body.\n",
		},
		{
			name:        "valid empty value",
			status:      "todo",
			frontmatter: "blocked-by:\n",
		},
		{
			name:        "valid empty flow sequence",
			status:      "todo",
			frontmatter: "blocked-by: []\n",
		},
		{
			name:        "invalid stem",
			status:      "todo",
			frontmatter: "blocked-by: not-a-stem\n",
			wantFinding: true,
			wantSpec:    "not-a-stem",
		},
		{
			name:        "phase zero",
			status:      "todo",
			frontmatter: "blocked-by: 260101-feat-a#0\n",
			wantFinding: true,
			wantSpec:    "260101-feat-a#0",
		},
		{
			name:        "negative phase",
			status:      "todo",
			frontmatter: "blocked-by: 260101-feat-a#-1\n",
			wantFinding: true,
			wantSpec:    "260101-feat-a#-1",
		},
		{
			name:        "non-numeric phase",
			status:      "todo",
			frontmatter: "blocked-by: 260101-feat-a#x\n",
			wantFinding: true,
			wantSpec:    "260101-feat-a#x",
		},
		{
			name:        "unclosed flow sequence",
			status:      "todo",
			frontmatter: "blocked-by: [260101-feat-a\n",
			wantFinding: true,
			wantSpec:    "[260101-feat-a",
		},
		{
			name:        "nested flow sequence",
			status:      "todo",
			frontmatter: "blocked-by: [[260101-feat-a]]\n",
			wantFinding: true,
			wantSpec:    "[[260101-feat-a]]",
		},
		{
			name:        "malformed in done status",
			status:      ".done",
			frontmatter: "completed: 2026-07-23\nblocked-by: not-a-stem\n",
			wantFinding: true,
			wantSpec:    "not-a-stem",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := "ai-docs/tickets/" + tc.status + "/260723-feat-blocked-by.md"
			body := tc.body
			if body == "" {
				body = "Body.\n"
			}
			doc := "---\ntitle: Blocked-by check\n" + tc.frontmatter + "---\n\n" + body
			mustWrite(t, root, path, doc)

			result, err := TicketVerify(root, []string{path})
			if err != nil {
				t.Fatalf("TicketVerify returned error: %v", err)
			}
			if !tc.wantFinding {
				if !result.OK || len(result.Findings) != 0 || len(result.Warnings) != 0 {
					t.Fatalf("result = %#v, want OK with zero findings and zero warnings", result)
				}
				return
			}
			if result.OK {
				t.Fatalf("result.OK = true, want false for malformed blocked-by")
			}
			var matched bool
			wantMsg := fmt.Sprintf("malformed blocked-by entry %q; expected <stem> or <stem>#<phaseN>", tc.wantSpec)
			for _, f := range result.Findings {
				if f.Guardrail == "blocked-by" && f.Message == wantMsg {
					matched = true
				}
			}
			if !matched {
				t.Fatalf("findings = %#v, want blocked-by finding %q", result.Findings, wantMsg)
			}
		})
	}
}
