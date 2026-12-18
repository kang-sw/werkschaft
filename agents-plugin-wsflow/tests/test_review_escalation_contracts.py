"""Static and include-rendered contracts for review escalation handoffs."""

import re
import unittest
from pathlib import Path


REPO_ROOT = Path(__file__).resolve().parents[2]
RSRC = REPO_ROOT / "agents-plugin-wsflow" / "rsrc"
SIGNAL = "escalation: uncapped large review-handler required — <boundary; file:line evidence>"


def read_resource(relative: str) -> str:
    return (RSRC / relative).read_text(encoding="utf-8")


def declared_includes(relative: str) -> list[str]:
    body = read_resource(relative)
    match = re.search(
        r"^includes:\s*\n((?:[ \t]+-[ \t]+[^\n]+\n)+)", body, re.MULTILINE
    )
    if not match:
        return []
    return re.findall(
        r"^[ \t]+-[ \t]+([^\s]+)[ \t]*$", match.group(1), re.MULTILINE
    )


def render_with_includes(relative: str) -> str:
    """Resolve the small resource include form used by reviewer playbooks."""
    body = read_resource(relative)
    rendered = body
    for name in declared_includes(relative):
        included = name if name.endswith(".md") else name + ".md"
        rendered = read_resource(included) + "\n" + rendered
    return rendered


def collapsed(text: str) -> str:
    return " ".join(text.split())


def assert_order(test: unittest.TestCase, text: str, *clauses: str) -> None:
    positions = [text.find(clause) for clause in clauses]
    test.assertTrue(all(position >= 0 for position in positions), positions)
    test.assertEqual(positions, sorted(positions), clauses)


class ReviewEscalationContractsTest(unittest.TestCase):
    def test_signal_is_scoped_to_eligible_medium_wrappers(self):
        base = read_resource("code-reviewer.md")
        self.assertNotIn(SIGNAL, base)
        self.assertNotIn("## Escalation signal", base)
        self.assertNotIn("clearance before merge", base)

        include = read_resource("code-review-escalation.md")
        for token in (
            "## Escalation signal",
            "Applies **only** at `medium` tier",
            "`code-review-lite`",
            "`code-review-correctness`",
            "`code-review-performance`",
            "nominal `large` tier",
            "Reviewer tier: medium | large",
            "ineligible",
            "no larger code-review tier",
            "including a clean artifact",
            SIGNAL,
            "clearance before merge",
            "final status-and-path format",
            "scope selection",
        ):
            with self.subTest(token=token):
                self.assertIn(token, include)

        eligible = (
            "code-review-correctness/code-review-correctness.md",
            "code-review-performance/code-review-performance.md",
            "code-review-lite/code-review-lite.md",
        )
        for relative in eligible:
            with self.subTest(relative=relative):
                self.assertIn("code-review-escalation", declared_includes(relative))
                rendered = render_with_includes(relative)
                self.assertIn("## Escalation signal", rendered)
                self.assertIn("Applies **only** at `medium` tier", rendered)
                self.assertIn(SIGNAL, rendered)

        ineligible = (
            "code-review-fit/code-review-fit.md",
            "code-review-test/code-review-test.md",
            "code-review-integration/code-review-integration.md",
            "reviewer/reviewer.md",
        )
        for relative in ineligible:
            with self.subTest(relative=relative):
                self.assertNotIn("code-review-escalation", declared_includes(relative))
                rendered = render_with_includes(relative)
                self.assertNotIn("## Escalation signal", rendered)
                self.assertNotIn(SIGNAL, rendered)

    def test_reviewer_status_and_artifact_path_shape_is_unchanged(self):
        base = read_resource("code-reviewer.md")
        include = read_resource("code-review-escalation.md")
        self.assertIn(
            "Return the final report as only one line with the status and generated artifact path",
            base,
        )
        for status in ("clean", "clean with N minor remaining", "non-clean", "blocked"):
            self.assertIn(f"{status}:", base)
        self.assertIn("<path>", base)
        self.assertIn("Non-clean findings report", base)
        self.assertIn("Clean findings report", base)
        self.assertIn("final status-and-path format", include)
        self.assertIn("does not change severity", include)

    def test_clean_and_non_clean_artifacts_are_inspected_for_signal(self):
        include = read_resource("code-review-escalation.md")
        worker = collapsed(read_resource("worker-stop-protocol.md"))
        impl = collapsed(read_resource("impl-playbook.md"))
        self.assertIn("including a clean artifact", include)
        self.assertIn("including clean reports", impl)
        for text in (worker, impl):
            self.assertIn("every reviewer", text)
            self.assertIn("artifact", text)
            self.assertIn("clean", text)
            self.assertIn("verbatim", text)

    def test_worker_relay_is_verbatim_with_escalated_lenses_provenance(self):
        for relative in (
            "impl-playbook.md",
            "worker-stop-protocol.md",
            "ticket-worker-elevated/ticket-worker-elevated.md",
            "delegate-implementer/delegate-implementer.md",
        ):
            with self.subTest(relative=relative):
                text = collapsed(render_with_includes(relative))
                self.assertIn("verbatim", text)
                self.assertIn("emitted", text)
                self.assertIn("escalation:", text)
                self.assertIn("escalated_lenses:", text)
                self.assertIn("all", text)
                self.assertIn("correctness", text)
                self.assertIn("performance", text)
                self.assertIn("Reviewer tier: <size>", text)
        self.assertIn(SIGNAL, read_resource("impl-playbook.md"))
        self.assertNotIn("signal parser", read_resource("impl-playbook.md").lower())
        stop = collapsed(read_resource("worker-stop-protocol.md"))
        self.assertIn("escalated_lenses: all | correctness | performance | correctness, performance", stop)
        self.assertIn("omit when no escalation", stop)

    def test_lead_initial_full_dispatch_clearance_and_existing_outcomes(self):
        lead = read_resource("run-section.md")
        delegate = read_resource("delegate-section.md")
        handler = read_resource("review-handler/review-handler.md")
        include = read_resource("code-review-escalation.md")
        for text in (lead, delegate):
            for token in (
                "initial branch review",
                "Mode: full",
                "Mandatory full: yes",
                "Escalated lenses:",
                "Range: <base>..<head>",
                "Retry: none",
                "outcome: clear",
                "complete mandatory coverage",
                "exact final candidate range",
                "`Escalated lenses: all`",
                "escalated_lenses:",
                "flagged lens",
                "`code-review-correctness:large`",
                "`code-review-performance:large`",
                "not clearance",
                "repair retries",
                "do not redispatch",
                "four-`:large`",
                "flagged-`:large`",
            ):
                with self.subTest(token=token):
                    self.assertIn(token, text)
            self.assertIn("fix", text)
            self.assertIn("judgment", text)
            self.assertIn("blocked", text)
        self.assertIn("existing `## Review` flow", lead)
        self.assertIn("existing `## Review` flow", delegate)
        self.assertNotIn("lead-review", delegate)

        for outcome in ("fix", "judgment", "blocked"):
            self.assertIn(outcome, handler)
        self.assertIn("uncapped single-branch review", handler)
        self.assertIn("all four `:large` reviewers", handler)
        self.assertIn("clearance before merge", include)

        for token in (
            "Escalated lenses: all | correctness | performance | correctness, performance | none",
            "default `none`, branch escalation runs only",
            "Reviewer tier: <size>",
            "When `Escalated lenses` is non-`none`",
            "`all` runs all four `:large` reviewers in parallel",
            "`correctness`, `performance`, or `correctness, performance` runs only the listed `code-review-<lens>:large` reviewer(s)",
            "no `fit`, `test`, or `lite` additions",
            "`Mandatory full: yes` with `Escalated lenses: none`",
            "keeps the normal four `:large` dispatch",
            "including clean artifacts",
            "in `Mode: lite`, any signal triggers one uncapped four-lens `:large` full pass",
            "selective `:large` rerun of the flagged lens(es)",
            "that `:large` pass already satisfies the escalation, so do not redispatch",
            "no larger code-review tier",
            "medium-clamped `full` review",
            "flagged `:large` rerun has not cleared",
            "do **not** report `clear` or stamp/emit `pass`/`concern`",
            "In a selective branch escalation rerun limited by `Escalated lenses`",
            "unlisted lenses are intentionally out of scope for that rerun and do not block",
        ):
            with self.subTest(token=token):
                self.assertIn(token, handler)

        branch_full = next(line for line in handler.splitlines() if line.startswith("- Single-branch full"))
        self.assertEqual(
            set(re.findall(r"`(code-review-[a-z]+:large)`", branch_full)),
            {f"code-review-{name}:large" for name in ("correctness", "fit", "test", "performance")},
        )
        branch_lite = next(line for line in handler.splitlines() if line.startswith("- Single-branch lite"))
        self.assertIn("`code-review-lite`", branch_lite)
        self.assertIn("`code-review-performance:medium`", branch_lite)

    def test_review_section_task_block_and_retry_preserve_escalated_lenses(self):
        review_section = read_resource("review-section.md")
        task_block = review_section.split("```text", 1)[1].split("```", 1)[0]
        for token in (
            "Scenario: branch | range",
            "Mode: full | lite",
            "range always full",
            "Mandatory full: yes | no",
            "Escalated lenses: all | correctness | performance | correctness, performance | none",
            "default none; branch escalation only",
            "Range: <base>..<head>",
            "Retry:",
            "none",
        ):
            with self.subTest(token=token):
                self.assertIn(token, task_block)

        for token in (
            "targeted repair-diff re-review over only `<repair-base>..<fix-head>`",
            "`Escalated lenses:`",
            "branch escalation",
            "selected lens set",
            "uncapped `:large` clearance",
            "exact final candidate range `<base>..<head>`",
            "including after repairs",
        ):
            with self.subTest(token=token):
                self.assertIn(token, review_section)

    def test_pre_review_receipts_are_exact_and_conservative(self):
        for relative in ("run-section.md", "delegate-section.md"):
            text = read_resource(relative)
            self.assertIn("pre_review: full | lite | skip", text)
            self.assertIn("only if", text)
            self.assertIn("omit if unexposed, partial, superseded, uncertain, or unknown", text)
        self.assertIn("exact completed scope", read_resource("delegate-section.md"))

    def test_exact_final_candidate_clearance_prevents_repeat_dispatch(self):
        for relative in ("run-section.md", "delegate-section.md"):
            text = read_resource(relative)
            self.assertIn("uncapped `:large` clearance", text)
            assert_order(
                self,
                text,
                "uncapped `:large` clearance",
                "exact final candidate range",
                "do not redispatch once the required uncapped `:large` clearance",
            )
            for token in (
                "four-`:large`",
                "flagged-`:large`",
                "exact final candidate range",
            ):
                with self.subTest(relative=relative, token=token):
                    self.assertIn(token, text)
        handler = collapsed(read_resource("review-handler/review-handler.md"))
        for token in (
            "that `:large` pass already satisfies the escalation, so do not redispatch",
            "selective `:large` rerun of the flagged lens(es)",
            "exact final candidate range",
            "with complete mandatory coverage",
            "do not redispatch or block on an echoed signal",
        ):
            with self.subTest(token=token):
                self.assertIn(token, handler)

    def test_range_routing_remains_unchanged(self):
        handler = collapsed(read_resource("review-handler/review-handler.md"))
        for token in (
            "Range (`Scenario: range`, sweeps & release gate)",
            "always launch `## Range suite`",
            "Explicit mandatory full",
            "Mandatory full: yes",
            "Normal range classification",
            "internal-document exclusions",
            "code-review-integration:large",
            "4 `:large`",
            "Condition | Code lenses | Integration | Routed",
        ):
            with self.subTest(token=token):
                self.assertIn(token, handler)
        self.assertIn("Range scenario only; branch reviews are unchanged.", handler)

    def test_leaf_compile_before_commit_and_failure_basis_are_explicit(self):
        for relative in (
            "impl-playbook.md",
            "delegate-implementer/delegate-implementer.md",
            "ticket-worker-elevated/ticket-worker-elevated.md",
        ):
            text = read_resource(relative)
            self.assertIn("compile", text.lower(), relative)
            self.assertIn("before committing", text, relative)
        for relative in ("impl-playbook.md", "delegate-implementer/delegate-implementer.md"):
            text = read_resource(relative)
            self.assertIn("pre-existing or unrelated", text)
            self.assertIn("verifiable basis", text)
            self.assertIn("reviewer can cross-check", text)


if __name__ == "__main__":
    unittest.main()
