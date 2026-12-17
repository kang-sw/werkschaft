package mcp

import (
	"bytes"
	"strings"
	"testing"
)

// TestTicketsVerifyGitCommitCallSiteParityBlocksInvalidTicket is the ticket's
// explicit acceptance check: the standalone tickets.verify call and the
// git.commit commit-gate must return the same verdict (same guardrail, same
// path) for an identical invalid ticket fixture, and the blocked commit must
// never land.
func TestTicketsVerifyGitCommitCallSiteParityBlocksInvalidTicket(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	mustWrite(t, root, "keep.txt", "placeholder\n")
	runGit(t, root, "add", "keep.txt")
	runGit(t, root, "commit", "-m", "initial")
	initialHead := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	branch := headBranch(t, root)

	badPath := "ai-docs/tickets/todo/not-a-valid-stem.md"
	mustWrite(t, root, badPath, "---\ntitle: Bad stem\n---\n\nBody.\n")

	server := NewServer(root, "test")
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tickets.verify","arguments":{"paths":["` + badPath + `"]}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"git.commit","arguments":{"paths":["` + badPath + `"],"title":"test: blocked commit","updated_tickets":[],"ai_context":["User intent: prove the commit gate matches tickets.verify."],"expected_branch":"` + branch + `"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))

	verifyText := toolText(t, byID["1"])
	if !strings.Contains(verifyText, "verify: FAIL") {
		t.Fatalf("tickets.verify text = %q, want a FAIL summary", verifyText)
	}
	if !strings.Contains(verifyText, "[stem]") || !strings.Contains(verifyText, badPath) {
		t.Fatalf("tickets.verify text = %q, want a stem guardrail finding for %s", verifyText, badPath)
	}
	if !strings.Contains(verifyText, "next_instruction: Fix every FAIL finding above") {
		t.Fatalf("tickets.verify text = %q, want the FAIL-branch next_instruction", verifyText)
	}

	if !toolIsError(t, byID["2"]) {
		t.Fatalf("git.commit was not blocked by the same invalid ticket: %s", byID["2"])
	}
	commitText := toolText(t, byID["2"])
	if !strings.Contains(commitText, "[stem]") || !strings.Contains(commitText, badPath) {
		t.Fatalf("git.commit blocked text = %q, want the same stem finding tickets.verify reported", commitText)
	}

	// The blocked commit must never have landed.
	headAfter := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	if headAfter != initialHead {
		t.Fatalf("HEAD moved to %s despite a blocked commit (want unchanged %s)", headAfter, initialHead)
	}
}

// TestTicketsVerifyGitCommitCallSiteParityAllowsValidTicket is the passing
// mirror of the parity check above: a ticket that tickets.verify reports as
// PASS must also commit cleanly through git.commit, and a ready ticket
// missing only spec addressing must warn (not block) in both.
func TestTicketsVerifyGitCommitCallSiteParityAllowsValidTicket(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)

	goodPath := "ai-docs/tickets/todo/260723-feat-valid-parity.md"
	mustWrite(t, root, goodPath, "---\ntitle: Valid ticket\n---\n\nBody.\n")
	branch := headBranch(t, root)

	server := NewServer(root, "test")
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tickets.verify","arguments":{"paths":["` + goodPath + `"]}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"git.commit","arguments":{"paths":["` + goodPath + `"],"title":"test: parity pass","ai_context":["User intent: prove a passing verify never blocks the commit."],"expected_branch":"` + branch + `"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))

	verifyText := toolText(t, byID["1"])
	if !strings.Contains(verifyText, "verify: PASS") {
		t.Fatalf("tickets.verify text = %q, want PASS", verifyText)
	}

	if toolIsError(t, byID["2"]) {
		t.Fatalf("git.commit unexpectedly blocked a passing-verify ticket: %s", byID["2"])
	}
	commitText := toolText(t, byID["2"])
	if !strings.Contains(commitText, "commit: ") {
		t.Fatalf("git.commit text = %q, want a successful commit summary", commitText)
	}
}

// TestTicketsVerifyNoSpecAddressingIsClean confirms the retired spec-address
// gate end to end: a ready/ ticket with a terminal sage-review posture and no
// spec addressing at all verifies clean — no finding and no warning — and
// git.commit still succeeds.
func TestTicketsVerifyNoSpecAddressingIsClean(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)

	path := "ai-docs/tickets/ready/260723-feat-no-spec-parity.md"
	body := "---\n" +
		"title: No spec addressing\n" +
		"sage-review-design: completed\n" +
		"sage-review-completeness: completed\n" +
		"---\n\nBody.\n"
	mustWrite(t, root, path, body)
	branch := headBranch(t, root)

	server := NewServer(root, "test")
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tickets.verify","arguments":{"paths":["` + path + `"]}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"git.commit","arguments":{"paths":["` + path + `"],"title":"test: no spec addressing verifies clean","ai_context":["User intent: prove the retired spec-address gate never blocks a commit."],"expected_branch":"` + branch + `"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))

	verifyText := toolText(t, byID["1"])
	if !strings.Contains(verifyText, "verify: PASS") {
		t.Fatalf("tickets.verify text = %q, want PASS", verifyText)
	}
	if strings.Contains(verifyText, "spec-address") {
		t.Fatalf("tickets.verify text = %q, the spec-address gate is retired", verifyText)
	}

	if toolIsError(t, byID["2"]) {
		t.Fatalf("git.commit blocked a ready ticket that only lacks spec addressing: %s", byID["2"])
	}
}

func TestTicketsVerifySageFreshnessWarningDoesNotBlockCommit(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)

	path := "ai-docs/tickets/ready/260723-feat-stale-review.md"
	body := "---\n" +
		"title: Stale review\n" +
		"sage-review-design: completed\n" +
		"sage-review-completeness: completed\n" +
		"---\n\nBody.\n"
	mustWrite(t, root, path, body)
	runGit(t, root, "add", "ai-docs")
	runGit(t, root, "commit", "-m", "stamp review")
	mustWrite(t, root, path, strings.Replace(body, "Body.\n", "Body changed after review.\n", 1))
	branch := headBranch(t, root)

	server := NewServer(root, "test")
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tickets.verify","arguments":{"paths":["` + path + `"]}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"git.commit","arguments":{"paths":["` + path + `"],"title":"docs(ticket): edit stale review ticket","ai_context":["User intent: prove sage freshness warnings stay non-blocking."],"expected_branch":"` + branch + `"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))

	verifyText := toolText(t, byID["1"])
	if !strings.Contains(verifyText, "verify: PASS") {
		t.Fatalf("tickets.verify text = %q, want PASS", verifyText)
	}
	if !strings.Contains(verifyText, "WARN [sage-review-freshness]") || !strings.Contains(verifyText, "review baseline:") {
		t.Fatalf("tickets.verify text = %q, want sage freshness warning", verifyText)
	}
	// Sage freshness is the surviving warning producer, so it is what keeps the
	// PASS-with-warnings next_instruction branch pinned now that the
	// spec-address warning is gone.
	if !strings.Contains(verifyText, "next_instruction: PASS with warnings above") {
		t.Fatalf("tickets.verify text = %q, want the PASS-with-warnings next_instruction", verifyText)
	}

	if toolIsError(t, byID["2"]) {
		t.Fatalf("git.commit blocked a sage freshness soft warning: %s", byID["2"])
	}
	commitText := toolText(t, byID["2"])
	if !strings.Contains(commitText, "commit: ") || !strings.Contains(commitText, "advisories:\n") || !strings.Contains(commitText, "WARN [sage-review-freshness]") {
		t.Fatalf("git.commit text response missing freshness advisory: %q", commitText)
	}
}

func TestTicketsVerifyResultAppendKeepsSageReviewFresh(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)

	path := "ai-docs/tickets/ready/260723-feat-result-append.md"
	body := "---\n" +
		"title: Result append\n" +
		"sage-review-design: completed\n" +
		"sage-review-completeness: completed\n" +
		"---\n\n## Phases\n\n### Phase 1: One\n\nBody.\n"
	mustWrite(t, root, path, body)
	runGit(t, root, "add", "ai-docs")
	runGit(t, root, "commit", "-m", "stamp review")
	mustWrite(t, root, path, body+"\n### Result (abc1234) - 2026-11-22\n\nLanded.\n")

	server := NewServer(root, "test")
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tickets.verify","arguments":{"paths":["` + path + `"]}}}` + "\n"
	var out bytes.Buffer
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))
	if text := toolText(t, byID["1"]); strings.Contains(text, "sage-review-freshness") {
		t.Fatalf("appending a Result produced a freshness warning: %q", text)
	}

	// A body edit outside the Result still warns.
	mustWrite(t, root, path, strings.Replace(body, "Body.", "Body edited.", 1)+"\n### Result (abc1234) - 2026-11-22\n\nLanded.\n")
	out.Reset()
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID = responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))
	if text := toolText(t, byID["1"]); !strings.Contains(text, "WARN [sage-review-freshness]") {
		t.Fatalf("body edit outside Result lost its freshness warning: %q", text)
	}
}

func TestTicketsVerifyResultAndBlockedAppendKeepsSageReviewFresh(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)

	path := "ai-docs/tickets/ready/260723-feat-result-blocked-append.md"
	body := "---\n" +
		"title: Result and blocked append\n" +
		"sage-review-design: completed\n" +
		"sage-review-completeness: completed\n" +
		"---\n\n## Phases\n\n### Phase 1: One\n\nBody.\n"
	mustWrite(t, root, path, body)
	runGit(t, root, "add", "ai-docs")
	runGit(t, root, "commit", "-m", "stamp review")
	mustWrite(t, root, path, body+
		"\n### Result (abc1234) - 2026-12-12\n\nLanded.\n"+
		"\n## Blocked - pending Windows Edition (2026-12-12)\n\nWaiting.\n\n### Stop detail\n\nStill waiting.\n")

	server := NewServer(root, "test")
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tickets.verify","arguments":{"paths":["` + path + `"]}}}` + "\n"
	var out bytes.Buffer
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))
	text := toolText(t, byID["1"])
	if strings.Contains(text, "sage-review-freshness") {
		t.Fatalf("Result and operational Blocked appends produced a freshness warning: %q", text)
	}
}

func TestGitCommitIgnoresStaleSageReviewOnUntouchedTicket(t *testing.T) {
	t.Parallel()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)

	path := "ai-docs/tickets/ready/260723-feat-stale-review.md"
	body := "---\n" +
		"title: Stale review\n" +
		"sage-review-design: completed\n" +
		"sage-review-completeness: completed\n" +
		"---\n\nBody.\n"
	mustWrite(t, root, path, body)
	runGit(t, root, "add", "ai-docs")
	runGit(t, root, "commit", "-m", "stamp review")
	mustWrite(t, root, path, strings.Replace(body, "Body.\n", "Body changed after review.\n", 1))
	runGit(t, root, "add", path)
	runGit(t, root, "commit", "-m", "make ticket stale")

	mustWrite(t, root, "notes.txt", "unrelated\n")
	branch := headBranch(t, root)
	server := NewServer(root, "test")
	input := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"git.commit","arguments":{"paths":["notes.txt"],"title":"docs: unrelated note","ai_context":["User intent: prove stale review warnings do not over-scan untouched tickets."],"expected_branch":"` + branch + `"}}}` + "\n"

	var out bytes.Buffer
	if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
		t.Fatalf("ServeStdio returned error: %v", err)
	}
	byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))
	if toolIsError(t, byID["1"]) {
		t.Fatalf("git.commit unexpectedly failed for non-ticket path: %s", byID["1"])
	}
	commitText := toolText(t, byID["1"])
	if !strings.Contains(commitText, "commit: ") {
		t.Fatalf("git.commit text response missing commit hash: %q", commitText)
	}
	if strings.Contains(commitText, "sage-review-freshness") || strings.Contains(commitText, "advisories:") {
		t.Fatalf("git.commit over-scanned untouched stale ticket: %q", commitText)
	}
}

// TestTicketsVerifyGitCommitCallSiteParityBlocksMalformedBlockedBy confirms
// that tickets.verify and git.commit's commit gate emit identical hard
// [blocked-by] findings for malformed blocked-by entries and prevent the
// blocked commit from landing.
func TestTicketsVerifyGitCommitCallSiteParityBlocksMalformedBlockedBy(t *testing.T) {
	for _, tc := range []struct {
		name      string
		blockedBy string
	}{
		{name: "unclosed flow", blockedBy: "[260101-feat-a"},
		{name: "invalid phase", blockedBy: "260101-feat-a#0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useLeadProfile(t)
			root := t.TempDir()
			initGit(t, root)
			mustWrite(t, root, "keep.txt", "placeholder\n")
			runGit(t, root, "add", "keep.txt")
			runGit(t, root, "commit", "-m", "initial")
			initialHead := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
			branch := headBranch(t, root)

			badPath := "ai-docs/tickets/todo/260723-feat-bad-blocked-by.md"
			mustWrite(t, root, badPath, "---\ntitle: Bad blocked-by\nblocked-by: "+tc.blockedBy+"\n---\n\nBody.\n")

			server := NewServer(root, "test")
			input := strings.Join([]string{
				`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tickets.verify","arguments":{"paths":["` + badPath + `"]}}}`,
				`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"git.commit","arguments":{"paths":["` + badPath + `"],"title":"test: blocked commit","updated_tickets":[],"ai_context":["User intent: prove malformed blocked-by blocks git.commit identically to tickets.verify."],"expected_branch":"` + branch + `"}}}`,
			}, "\n") + "\n"

			var out bytes.Buffer
			if err := serveStdioWithSession(t, server, root, input, &out); err != nil {
				t.Fatalf("ServeStdio returned error: %v", err)
			}
			byID := responseLinesByID(t, strings.Split(strings.TrimSpace(out.String()), "\n"))

			verifyText := toolText(t, byID["1"])
			if !strings.Contains(verifyText, "verify: FAIL") {
				t.Fatalf("tickets.verify text = %q, want a FAIL summary", verifyText)
			}
			if !strings.Contains(verifyText, "[blocked-by]") || !strings.Contains(verifyText, badPath) || !strings.Contains(verifyText, "malformed blocked-by entry") {
				t.Fatalf("tickets.verify text = %q, want a blocked-by guardrail finding for %s", verifyText, badPath)
			}
			if !strings.Contains(verifyText, "next_instruction: Fix every FAIL finding above") {
				t.Fatalf("tickets.verify text = %q, want the FAIL-branch next_instruction", verifyText)
			}

			if !toolIsError(t, byID["2"]) {
				t.Fatalf("git.commit was not blocked by malformed blocked-by: %s", byID["2"])
			}
			commitText := toolText(t, byID["2"])
			if !strings.Contains(commitText, "[blocked-by]") || !strings.Contains(commitText, badPath) || !strings.Contains(commitText, "malformed blocked-by entry") {
				t.Fatalf("git.commit blocked text = %q, want the same blocked-by finding tickets.verify reported", commitText)
			}

			headAfter := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
			if headAfter != initialHead {
				t.Fatalf("HEAD moved to %s despite a blocked commit (want unchanged %s)", headAfter, initialHead)
			}
		})
	}
}
