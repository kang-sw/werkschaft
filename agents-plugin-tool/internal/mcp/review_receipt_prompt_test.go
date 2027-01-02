package mcp

import (
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// renderReviewReceiptPrompt renders a real shipped playbook for the given
// namespace so receipt wiring is asserted against substituted prompt text.
func renderReviewReceiptPrompt(t *testing.T, namespace, name string) string {
	t.Helper()
	t.Setenv(envNamespace, namespace)
	t.Setenv(envNoAgent, map[string]string{"ws": "0", "wsflow": "1"}[namespace])
	s := NewServerWithOptions(ServerOptions{Root: t.TempDir(), Version: "test", WorkflowMode: wsflowmode.ModeWSFlow})
	t.Cleanup(s.Close)
	s.observeHarness("test", "claude")
	rsrcRoot := shippedRsrcRootForTest()
	opts := wsconfig.Options{CacheHome: t.TempDir()}
	var (
		body string
		err  error
	)
	switch name {
	case "lead-ticket", "lead-workflow-manual":
		body, _, err = printPlaybook(s, os.DirFS(rsrcRoot), name, nil, opts, "", nil)
	default:
		body, _, err = renderPlaybookBody(s, os.DirFS(rsrcRoot), name, nil, opts, "", "", "", nil, "")
	}
	if err != nil {
		t.Fatalf("render %s in %s namespace: %v", name, namespace, err)
	}
	if strings.Contains(body, "{{.") {
		t.Fatalf("rendered %s in %s namespace has an unsubstituted variable:\n%s", name, namespace, body)
	}
	return strings.Join(strings.Fields(body), " ")
}

func requireReviewPromptClauses(t *testing.T, label, body string, clauses ...string) {
	t.Helper()
	for _, clause := range clauses {
		if !strings.Contains(body, clause) {
			t.Errorf("%s prompt missing clause %q", label, clause)
		}
	}
}

func TestReviewReceiptPromptReviewerWrappers(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		for _, name := range []string{
			"code-review-lite",
			"code-review-correctness",
			"code-review-fit",
			"code-review-performance",
			"code-review-test",
		} {
			t.Run(namespace+"/"+name, func(t *testing.T) {
				body := renderReviewReceiptPrompt(t, namespace, name)
				ns := namespace
				requireReviewPromptClauses(t, name, body,
					// Receipt call and pinned stem/range arguments.
					"Because `review.receipt` is Tier 2, inspect `"+ns+"/doc` for exact availability and arguments when needed instead of relying only on a brief catalog.",
					"If `"+ns+"/review.receipt` is advertised, call `"+ns+"/review.receipt(session_key: <your key>, ticket_stem: <stem>, verdict: clean|non-clean|blocked, base: <pinned base>, head: <pinned head>)`",
					"When the task names a ticket stem and covers pinned commits, emit the receipt after delegated children return and your verdict is settled, before calling `path.generate` or `path.write`",
					"omit `findings_path` so the findings artifact can record any receipt refusal in a single write",
					"with the real pinned 40-hex commit endpoints",
					"`clean with N minor remaining` maps to `clean`",
					"omit `base` only for a single pinned commit with no base",
					"never default to live `HEAD` or emit a receipt for an unpinned diff or without a ticket stem",
					// Receipt failures never change the review judgment or output contract.
					"Never let a receipt failure alter your review verdict.",
					"Distinguish old-daemon capability absence (absent from discovery or `doc`, unknown tool, or unsupported capability, where you skip the receipt cleanly) from an authority or identity refusal (for instance a native rendered reviewer lacking authenticated daemon read-only or agent bindings).",
					"Never treat an authority or identity refusal as old-daemon absence or weaken authority checks.",
					"Record that refusal and its recovery (rerun an authenticated same-daemon read-only reviewer or request a lead `review_gate_override` on `tickets.close`) inside the findings artifact before writing it",
					"while keeping the final output to the single status-and-path line below.",
					"Return the final report as only one line with the status and generated artifact path:",
				)
			})
		}
	}
}

func TestReviewReceiptPromptReviewHandler(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			body := renderReviewReceiptPrompt(t, namespace, "review-handler")
			ns := namespace
			requireReviewPromptClauses(t, "review-handler", body,
				"Resolve both range endpoints once up front via `git rev-parse` to immutable full lowercase hex commit SHAs",
				"Give each reviewer the pinned range, config path or defaults below, and the ticket or inline contract.",
				"When `Authority:` names a ticket, pass that ticket stem with the pinned `<base>..<head>` commit SHAs to each read-only child reviewer so each child can emit its own `"+ns+"/review.receipt` directly",
				"never supply a ticket stem for an inline-contract review or substitute an unrelated `Block ticket` stem used only for ledger `block` stamps",
				"Keep the handler out of receipt issuance, retaining its `workdir-write` role only for `review.stamp` and `ops-runner`.",
				"An old-daemon capability miss on `review.receipt` falls back without blocking the review.",
			)
		})
	}
}

func TestReviewReceiptPromptWorkerCloseGate(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		for _, name := range []string{"ticket-worker", "ticket-worker-elevated"} {
			t.Run(namespace+"/"+name, func(t *testing.T) {
				body := renderReviewReceiptPrompt(t, namespace, name)
				ns := namespace
				requireReviewPromptClauses(t, name, body,
					"`"+ns+"/tickets.close(stem: <stem>, status: \"done\")`",
					"Closing a code-bearing branch to `done` requires either at least one clean receipt in the clone-local project store from an independent same-daemon `read-only` reviewer (distinct from both the closing caller and the HEAD `commit_provenance` implementer) OR a same-daemon `read-only` `review-router` `routed_skip` receipt covering `HEAD` (or an ancestor of `HEAD` followed only by pure-docs commits such as `### Result`)",
					"`status: \"dropped\"`, plain folders, `review_phase` set to `off`, and deterministic pure-docs or non-code diffs auto-allow.",
					"An unreceipted `skip` on a code-bearing diff is still refused by a receipt-gated server without a receipt unless a top-level lead sets `review_gate_override: true` with a non-blank `reason` when `review_gate_override` is supported.",
					"Never bypass a close refusal with raw `git mv`.",
					"`"+ns+"/git.commit`",
					"review_gate_override: true",
				)
			})
		}
	}
}

func TestReviewReceiptPromptReviewRouter(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		t.Run(namespace, func(t *testing.T) {
			body := renderReviewReceiptPrompt(t, namespace, "review-router")
			ns := namespace
			requireReviewPromptClauses(t, "review-router", body,
				"default_posture [scope:builtin]:",
				"high_risk [scope:builtin]:",
				"lenses [scope:builtin]:",
				"sage [scope:builtin]:",
				"sweep [scope:builtin]:",
				ns+"/review.receipt",
				`verdict: "routed_skip"`,
				"matched_rules:",
				"rationale:",
			)
		})
	}
}

func TestReviewReceiptPromptLeadCloseReference(t *testing.T) {
	for _, namespace := range []string{"ws", "wsflow"} {
		for _, name := range []string{"lead-ticket", "lead-workflow-manual"} {
			t.Run(namespace+"/"+name, func(t *testing.T) {
				body := renderReviewReceiptPrompt(t, namespace, name)
				ns := namespace
				requireReviewPromptClauses(t, name, body,
					"use `git mv` only when those tools are unavailable or fail due to an environment error, never to bypass a review-gate or lease refusal",
					"Drop via `"+ns+"/tickets.close(stem, status: \"dropped\")` (ungated).",
					"Closing to `.done/` stays worker-owned unless requested, while plain folders, `review_phase` set to `off`, and deterministic pure-docs or non-code diffs auto-allow.",
					"Code-bearing `done` closes require an independent same-daemon `read-only` receipt in the clone-local project store, and a refused close must never be bypassed with raw `git mv`.",
					"When `tickets.close` exposes `review_gate_override` (check `"+ns+"/doc` if needed because older servers reject undeclared arguments), only a top-level lead may pass `review_gate_override: true` with a non-blank `reason` for rare exceptions such as a lead-approved `review-scope` `skip` on a code-bearing diff or a cross-machine review lacking a local receipt.",
				)
			})
		}
	}
}
