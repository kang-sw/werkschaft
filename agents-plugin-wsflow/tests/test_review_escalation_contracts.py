"""Static and include-rendered contracts for review escalation handoffs."""

import re
import unittest
from pathlib import Path


REPO_ROOT = Path(__file__).resolve().parents[2]
RSRC = REPO_ROOT / "agents-plugin-wsflow" / "rsrc"
SIGNAL = "escalation: uncapped large review-handler required — <boundary; file:line evidence>"


def read_resource(relative: str) -> str:
    return (RSRC / relative).read_text(encoding="utf-8")


def render_with_includes(relative: str) -> str:
    """Resolve the small resource include form used by reviewer playbooks."""
    body = read_resource(relative)
    match = re.search(
        r"^includes:\s*\n((?:\s*-\s*[^\n]+\n)+)", body, re.MULTILINE
    )
    includes = re.findall(r"^\s*-\s*([^\s]+)\s*$", match.group(1), re.MULTILINE) if match else []
    rendered = body
    for name in includes:
        included = name if name.endswith(".md") else name + ".md"
        rendered = read_resource(included) + "\n" + rendered
    return rendered


def assert_order(test: unittest.TestCase, text: str, *clauses: str) -> None:
    positions = [text.find(clause) for clause in clauses]
    test.assertTrue(all(position >= 0 for position in positions), positions)
    test.assertEqual(positions, sorted(positions), clauses)


class ReviewEscalationContractsTest(unittest.TestCase):
    def test_shared_signal_is_inherited_by_reviewer_includes(self):
        base = read_resource("code-reviewer.md")
        self.assertIn(SIGNAL, base)
        self.assertIn("including a clean artifact", base)
        self.assertIn("does not change", base)
        self.assertIn("scope selection", base)

        for relative in (
            "code-review-lite/code-review-lite.md",
            "code-review-correctness/code-review-correctness.md",
            "code-review-fit/code-review-fit.md",
            "code-review-test/code-review-test.md",
            "code-review-performance/code-review-performance.md",
        ):
            source = read_resource(relative)
            self.assertRegex(
                source, re.compile(r"^\s*-\s*code-reviewer\s*$", re.MULTILINE)
            )
            self.assertIn(SIGNAL, render_with_includes(relative))

    def test_reviewer_status_and_artifact_path_shape_is_unchanged(self):
        text = read_resource("code-reviewer.md")
        self.assertIn(
            "Return the final report as only one line with the status and generated artifact path",
            text,
        )
        for status in ("clean", "clean with N minor remaining", "non-clean", "blocked"):
            self.assertIn(f"{status}:", text)
        self.assertIn("<path>", text)
        self.assertIn("status-and-path format", text)

    def test_clean_and_non_clean_artifacts_are_inspected_for_signal(self):
        reviewer = read_resource("code-reviewer.md")
        worker = read_resource("worker-stop-protocol.md")
        impl = read_resource("impl-playbook.md")
        self.assertIn("clean artifact", reviewer)
        self.assertIn("Non-clean findings report", reviewer)
        for text in (worker, impl):
            self.assertIn("every reviewer", text)
            self.assertIn("artifact", text)
            self.assertIn("clean", text)
            self.assertIn("verbatim", text)

    def test_worker_relay_is_verbatim_without_a_new_parser_contract(self):
        for relative in (
            "impl-playbook.md",
            "worker-stop-protocol.md",
            "ticket-worker-elevated/ticket-worker-elevated.md",
            "delegate-implementer/delegate-implementer.md",
        ):
            text = read_resource(relative)
            self.assertIn("verbatim", text, relative)
            self.assertIn("emitted", text, relative)
            self.assertIn("escalation:", text, relative)
        self.assertIn(SIGNAL, read_resource("impl-playbook.md"))
        self.assertNotIn("signal parser", read_resource("impl-playbook.md").lower())

    def test_lead_initial_full_dispatch_clearance_and_existing_outcomes(self):
        lead = read_resource("run-section.md")
        delegate = read_resource("delegate-section.md")
        handler = read_resource("review-handler/review-handler.md")
        for text in (lead, delegate):
            self.assertIn("initial full branch review", text)
            self.assertIn("Mode: full", text)
            self.assertIn("Mandatory full: yes", text)
            self.assertIn("Range: <base>..<head>", text)
            self.assertIn("outcome: clear", text)
            self.assertIn("complete mandatory coverage", text)
        for outcome in ("fix", "judgment", "blocked"):
            self.assertIn(outcome, handler)
        self.assertIn("uncapped single-branch `full` review", handler)
        self.assertIn("all four `:large` reviewers", handler)
        self.assertIn("clearance before merge", read_resource("code-reviewer.md"))

    def test_pre_review_receipts_are_exact_and_conservative(self):
        for relative in ("run-section.md", "delegate-section.md"):
            text = read_resource(relative)
            self.assertIn("pre_review: full | lite | skip", text)
            self.assertIn("only if", text)
            self.assertIn("omit if unexposed, partial, superseded, uncertain, or unknown", text)
        self.assertIn("exact completed scope", read_resource("delegate-section.md"))

    def test_exact_full_clearance_prevents_repeat_dispatch(self):
        for relative in ("run-section.md", "delegate-section.md"):
            text = read_resource(relative)
            assert_order(
                self,
                text,
                "uncapped full `large` clearance",
                "exact final candidate range",
                "do not redispatch once uncapped full `large` clearance covers that exact final candidate",
            )
        self.assertIn("the `:large` full pass already satisfies the escalation, so do not redispatch", read_resource("review-handler/review-handler.md"))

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
