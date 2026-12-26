package wsdoc

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// VerifyFinding is a single guardrail result (hard failure or soft warning)
// against one ticket path.
type VerifyFinding struct {
	Path      string `json:"path"`
	Guardrail string `json:"guardrail"`
	Message   string `json:"message"`
}

// Advisory kinds carried by VerifyAdvisory.Kind. They separate the advisory's
// contract from its rendered text: the commit path appends the amend recipe to
// AdvisoryKindFix entries only, and must not have to re-parse the "FIX:"
// prefix to decide, which would make the settled output format load-bearing
// for behavior.
const (
	// AdvisoryKindFix marks an unambiguous defect with a mechanical remedy.
	AdvisoryKindFix = "fix"
	// AdvisoryKindCheck marks an observation whose resolution needs judgment.
	AdvisoryKindCheck = "check"
	// AdvisoryKindBoard marks the multi-line "## Parent Board" block, which is
	// informational and attributable to no single verified path.
	AdvisoryKindBoard = "board"
)

// VerifyAdvisory is a pre-formatted, non-blocking advisory produced by the
// cross-file ticket-graph pass. Unlike VerifyFinding it is not a per-path
// tuple: the "## Parent Board" block is multi-line, deduplicated per verify
// call, and belongs to no single path. Advisories never affect OK and never
// feed formatTicketVerify's "should be addressed or explicitly accepted"
// next_instruction — an ancestor note is explicitly no-action-needed.
type VerifyAdvisory struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// VerifyResult aggregates every guardrail outcome across the paths passed to
// TicketVerify. OK is true only when Findings is empty; Warnings never affect
// OK (they report suspicions and open loops, not guardrail violations), and
// neither do Advisories.
type VerifyResult struct {
	OK         bool             `json:"ok"`
	Findings   []VerifyFinding  `json:"findings"`
	Warnings   []VerifyFinding  `json:"warnings"`
	Advisories []VerifyAdvisory `json:"advisories"`
}

var (
	ticketPhaseHeadingRE   = regexp.MustCompile(`^### Phase \d+: .+$`)
	ticketResultHeadingRE  = regexp.MustCompile(`^### Result \(\S+\) - \d{4}-\d{2}-\d{2}$`)
	ticketEditionHeadingRE = regexp.MustCompile(`^#### Edition \(\S+\) - \d{4}-\d{2}-\d{2}$`)
)

// TicketVerify runs the deterministic ticket-write guardrails against every
// ticket-shaped path in paths (ai-docs/tickets/<status>/<stem>.md; other
// paths are silently skipped — non-ticket paths are not verify's concern).
// It never mutates a file. A non-nil error return is reserved for
// caller-input problems (e.g. empty paths); guardrail failures are always
// reported through VerifyResult.Findings, never as a Go error, so a
// commit-gate caller is responsible for turning a non-OK VerifyResult into
// its own blocking error.
func TicketVerify(root string, paths []string) (VerifyResult, error) {
	return TicketVerifyEnv(root, paths, nil)
}

// TicketVerifyEnv is TicketVerify with git run on env (see gitCommand).
func TicketVerifyEnv(root string, paths []string, env []string) (VerifyResult, error) {
	if len(paths) == 0 {
		return VerifyResult{}, fmt.Errorf("paths requires at least one path")
	}
	result := VerifyResult{}
	var verified []verifiedTicket
	for _, path := range paths {
		status, stem, ok := ticketVerifyPathShape(path)
		if !ok {
			continue
		}
		// Canonical board-relative form, matching TicketInfo.Path, so the graph
		// pass can identify the exact verified file rather than only its stem.
		verified = append(verified, verifiedTicket{
			Path:   "ai-docs/tickets/" + status + "/" + stem + ".md",
			Status: status,
			Stem:   stem,
		})
		verifyTicketFile(env, root, path, status, stem, &result)
	}
	// A whole-board graph load can fail on a malformed file unrelated to this
	// commit. Such a failure drops the advisories and lets the
	// commit proceed; it must never become an error return, or the non-blocking
	// invariant would be violated by the very code meant to honor it.
	if advisories, err := ticketGraphAdvisories(env, root, verified); err == nil {
		result.Advisories = advisories
	}
	result.OK = len(result.Findings) == 0
	return result, nil
}

// ticketVerifyPathShape recognizes ai-docs/tickets/<status>/<stem>.md shaped
// paths without validating status or stem — those are guardrails in their
// own right (see verifyTicketFile) so a malformed status dir or stem still
// reaches the rest of the checks instead of being silently skipped.
func ticketVerifyPathShape(path string) (status, stem string, ok bool) {
	normalized := filepath.ToSlash(filepath.Clean(path))
	const prefix = "ai-docs/tickets/"
	if !strings.HasPrefix(normalized, prefix) || !strings.HasSuffix(normalized, ".md") {
		return "", "", false
	}
	rest := strings.TrimPrefix(normalized, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		return "", "", false
	}
	stem = strings.TrimSuffix(parts[1], ".md")
	if stem == "" {
		return "", "", false
	}
	return parts[0], stem, true
}

func verifyTicketFile(env []string, root, path, status, stem string, result *VerifyResult) {
	addFinding := func(guardrail, message string) {
		result.Findings = append(result.Findings, VerifyFinding{Path: path, Guardrail: guardrail, Message: message})
	}
	addWarning := func(guardrail, message string) {
		result.Warnings = append(result.Warnings, VerifyFinding{Path: path, Guardrail: guardrail, Message: message})
	}

	if !ticketStemRE.MatchString(stem) {
		addFinding("stem", fmt.Sprintf("stem %q does not match the ticket stem pattern (\\d{6}-[\\w-]+)", stem))
	}
	// statusDirs (tickets_mutate.go) is the canonical five-directory set
	// (idea/todo/ready/.done/.dropped); deliberately not wsgit's looser,
	// "wip"-inclusive ticketStatusStem set (see
	// {#260720-wsdoc-commit-boundary} plan survey notes).
	if _, ok := statusDirs[status]; !ok {
		addFinding("status-dir", fmt.Sprintf("status directory %q is not one of idea, todo, ready, .done, .dropped", status))
	}

	absPath := filepath.Join(root, filepath.FromSlash(path))
	raw, err := os.ReadFile(absPath)
	if err != nil {
		addFinding("file-exists", fmt.Sprintf("cannot read ticket file: %v", err))
		return
	}
	text := string(raw)

	if problem := ticketFrontmatterFenceProblem(text); problem != "" {
		addFinding("frontmatter-fence", problem)
	}
	fm := frontmatterFromText(text)
	for _, spec := range blockedByEntries(fm["blocked-by"]) {
		if _, ok := parseBlockedByEdge(spec); !ok {
			addFinding("blocked-by", fmt.Sprintf("malformed blocked-by entry %q; expected <stem> or <stem>#<phaseN>", spec))
		}
	}

	if status == "ready" {
		// Soft: tickets.move and sage_gate cover the normal promotion, but a
		// git mv or a ticket written straight into ready/ reaches a worker
		// with no facts, and the worker can only stop.
		if missingRouteFacts(absPath, stem) {
			addWarning("route-facts", routeFactsMissingWarning)
		}
		if err := invalidRouteFactValues(absPath, stem); err != nil {
			addFinding("route-facts", err.Error())
		}
		designRequired, completenessRequired := sageReviewStageRequirement(stem)
		design, completeness := effectiveSageReviewPostures(fm)
		for _, problem := range readyPostureProblems(designRequired, design, completenessRequired, completeness) {
			var err error
			if problem.Blocked {
				err = sageReviewBlockedError(problem.Field)
			} else {
				err = sageReviewStageError(problem.Field, problem.Posture)
			}
			addFinding("ready-sage-posture", err.Error())
		}
		var completed []string
		if designRequired && design == "completed" {
			completed = append(completed, "design")
		}
		if completenessRequired && completeness == "completed" {
			completed = append(completed, "completeness")
		}
		if freshness, err := sageReviewFreshnessCheck(env, root, "ai-docs/tickets/"+status+"/"+stem+".md", completed); err == nil && len(freshness.Stages) > 0 {
			addWarning("sage-review-freshness", sageReviewFreshnessWarningMessage(freshness))
		}
	}

	if status == "todo" || status == "idea" {
		if err := invalidRouteFactValues(absPath, stem); err != nil {
			addWarning("route-facts", err.Error())
		}
	}

	if status == ".done" || status == ".dropped" {
		if problem := ticketCloseDateFieldProblem(fm, status); problem != "" {
			addFinding("close-date-field", problem)
		}
		if warning := ticketUnresolvedPhaseWarning(text, false); warning != "" {
			addWarning("unresolved-phases", warning)
		}
	}

	for _, problem := range ticketPhaseHeadingProblems(text) {
		addFinding("phase-result-heading", problem)
	}
}

const routeFactsMissingWarning = "ready ticket has no ## Route Facts section; the implementation route reads its facts from it and a worker stops without them. Run ticket-handler populate-facts on it, passing the explicit commit branch, before dispatching."

func sageReviewFreshnessWarningMessage(freshness sageReviewFreshness) string {
	return fmt.Sprintf("completed sage review may be stale for stage(s): %s; review baseline: %s; %s", strings.Join(freshness.Stages, ", "), freshness.Baseline, freshness.Instruction)
}

// ticketFrontmatterFenceProblem scans raw ticket text directly for a well
// formed leading frontmatter fence pair, rather than inferring malformity
// from frontmatter()'s nil return — frontmatter() returns nil both for "no
// frontmatter" and "malformed frontmatter", which would misreport a
// legitimately fenced-but-empty-body ticket as malformed.
func ticketFrontmatterFenceProblem(raw string) string {
	if strings.TrimSpace(raw) == "" {
		// An empty file has no fence to be malformed; the stem/status-dir and
		// file-exists guardrails already surface a structural problem here.
		return ""
	}
	lines := strings.Split(raw, "\n")
	if strings.TrimRight(lines[0], "\r") != "---" {
		return "missing opening frontmatter fence (first line must be exactly ---)"
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], "\r") == "---" {
			return ""
		}
	}
	return "missing closing frontmatter fence"
}

// ticketUnresolvedPhaseWarning reports a soft, non-blocking warning listing
// any "### Phase N: <title>" heading (not marked [dropped] anywhere in the
// heading line) that has no "### Result" heading before the next Phase
// heading or EOF. This is the SOFT seed of the must-not-forget filter
// (ticket 260723 Phase 2): a closed ticket with an unresolved phase is very
// likely a mistake, but it is a close/verify-time advisory, never a hard
// block — unlike the ready-landing sage-posture guardrail, which stays HARD.
// Uses scanTicketPhases (shared with ticketPhases; fence/quote aware) so
// tickets.close's own tip (tickets_mutate.go) and tickets.verify's .done/
// .dropped branch never re-scatter this logic.
func ticketUnresolvedPhaseWarning(raw string, repairHint bool) string {
	scanned, _ := scanTicketPhases(raw)
	var plain, nested []string
	for _, ph := range scanned {
		if ph.Dropped || ph.Resolved {
			continue
		}
		if len(ph.Nested) == 0 {
			plain = append(plain, ph.Heading)
			continue
		}
		lines := make([]string, len(ph.Nested))
		for i, n := range ph.Nested {
			lines[i] = strconv.Itoa(n)
		}
		nested = append(nested, fmt.Sprintf("%s (nested `#### Result` at line %s is not a canonical `### Result`)", ph.Heading, strings.Join(lines, ", ")))
	}
	if len(plain) == 0 && len(nested) == 0 {
		return ""
	}
	var parts []string
	if len(plain) > 0 {
		parts = append(parts, fmt.Sprintf("closed with unresolved phase heading(s) (no ### Result before close): %s", strings.Join(plain, "; ")))
	}
	if len(nested) > 0 {
		msg := fmt.Sprintf("closed with unresolved phase heading(s) carrying a nested #### Result: %s", strings.Join(nested, "; "))
		if repairHint {
			msg += "; promote it to `### Result (<short-hash>) - YYYY-MM-DD` before committing the close"
		}
		parts = append(parts, msg)
	}
	return strings.Join(parts, " | ")
}

// ticketCloseDateFieldProblem checks the dated close field (completed for
// .done, dropped for .dropped) is present and non-empty.
func ticketCloseDateFieldProblem(fm map[string]any, status string) string {
	var field string
	switch status {
	case ".done":
		field = "completed"
	case ".dropped":
		field = "dropped"
	default:
		return ""
	}
	value, _ := fm[field].(string)
	if strings.TrimSpace(value) == "" {
		return fmt.Sprintf("%s: missing or empty date field required for a ticket in %s/", field, status)
	}
	return ""
}

// ticketPhaseHeadingProblems runs a stricter well-formedness pass over
// "### Phase ", "### Result", and "#### Edition" heading lines than
// scanTicketPhases' lenient prefix-only match: any line with one of these
// prefixes outside fenced code and quoted lines must fully match the
// AGENTS.md commit-rule heading format.
// Completion detection lives in scanTicketPhases (same fence/quote rules); append-only ordering of phase/Result
// content is a diff-level property and out of scope here.
func ticketPhaseHeadingProblems(raw string) []string {
	var problems []string
	var fenceChar byte
	fenceLen := 0
	for i, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, ">") {
			continue
		}
		if char, n, info := markdownFence(line); n > 0 {
			if fenceLen == 0 {
				fenceChar, fenceLen = char, n
			} else if char == fenceChar && n >= fenceLen && info == "" {
				fenceLen = 0
			}
			continue
		}
		if fenceLen > 0 {
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "### Phase "):
			if !ticketPhaseHeadingRE.MatchString(trimmed) {
				problems = append(problems, fmt.Sprintf("line %d: malformed Phase heading (want \"### Phase <n>: <title>\"): %q", i+1, trimmed))
			}
		case strings.HasPrefix(trimmed, "### Result"):
			if !ticketResultHeadingRE.MatchString(trimmed) {
				problems = append(problems, fmt.Sprintf("line %d: malformed Result heading (want \"### Result (<hash>) - YYYY-MM-DD\"): %q", i+1, trimmed))
			}
		case strings.HasPrefix(trimmed, "#### Edition"):
			if !ticketEditionHeadingRE.MatchString(trimmed) {
				problems = append(problems, fmt.Sprintf("line %d: malformed Edition heading (want \"#### Edition (<hash>) - YYYY-MM-DD\"): %q", i+1, trimmed))
			}
		}
	}
	return problems
}
