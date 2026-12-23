import sys
import unittest
from pathlib import Path

TESTS_DIR = Path(__file__).resolve().parent
RSRC_DIR = TESTS_DIR.parent / "rsrc"
REPO_ROOT = TESTS_DIR.parent.parent

if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

import test_shipped_surfaces_downstream_neutral as downstream_neutral  # noqa: E402
from lead_workflow_manual_support import assemble_lead_workflow_manual  # noqa: E402


def playbook_source(name: str) -> str:
    if name == "lead-workflow-manual":
        return assemble_lead_workflow_manual(RSRC_DIR)
    if name in {"lead-ticket", "lead-delegate", "lead-run", "lead-review"}:
        return (RSRC_DIR / f"{name[5:]}-section.md").read_text(encoding="utf-8")
    root_file = RSRC_DIR / f"{name}.md"
    if root_file.is_file():
        return root_file.read_text(encoding="utf-8")
    return (RSRC_DIR / name / f"{name}.md").read_text(encoding="utf-8")


def section_text(name: str, heading: str, next_heading: str = "") -> str:
    body = playbook_source(name)
    start = body.index(heading)
    if next_heading:
        end = body.index(next_heading, start + len(heading))
        body = body[start:end]
    else:
        body = body[start:]
    return " ".join(body.split())


CHANGED_WATERMARK_RSRC_FILES = (
    "agents-plugin-wsflow/rsrc/code-reviewer.md",
    "agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md",
    "agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md",
    "agents-plugin-wsflow/rsrc/review-config/review-config.md",
    "agents-plugin-wsflow/rsrc/review-handler/review-handler.md",
    "agents-plugin-wsflow/rsrc/review-section.md",
    "agents-plugin-wsflow/rsrc/run-section.md",
)


class ReviewWatermarkPlaybookContractsTest(unittest.TestCase):
    def test_review_section_immediate_sweep_core_is_compressed(self):
        review_sec = section_text("lead-review", "### Review", "### Immediate sweep")
        for phrase in (
            "Only immediate sweeps stamp `claimed`",
            "ordinary and release-gate range reviews stamp clearing verdicts only",
        ):
            with self.subTest(section="Review", phrase=phrase):
                self.assertIn(phrase, review_sec)

        sweep = section_text("lead-review", "### Immediate sweep", "### Outcome")
        # Pin intent and safety contracts without fixing formatting or tool micro-steps.
        for phrase in (
            "review_watermark_sweep", "review.marker", "review-handler",
            "<claimed_head>..<head>",
            "including while earlier claimed sweeps still run",
            'verdict: "claimed"', "commit the ledger",
            "pooled `full`", "pinned to `<orig>`", "`Stamp: return`",
            "while review-track merges continue", "review.stamp",
            "release the worktree and scratch branch", "`Stamp: track`",
            "before the next review-track merge",
            "impl/<track>/*",
            "targeted repair-diff re-review over `<repair-base>..<fix-head>`",
            "prior findings artifact",
            "stamp `<base>..<M>: pass` if `M`'s first parent is `<orig>`",
            'else `<base>..<orig>: pass` with `ref: "fix:<M>"`',
            "without asking first",
            "one autonomous round", "out-of-envelope", "followups",
            "design/policy", "spec/resilience",
            "open_claims", "no live `review-handler` covering it",
            "never by elapsed time",
            "Re-dispatch `review-handler` once",
            "escalate to the user",
            "wait for or resolve any `open_claims`",
        ):
            with self.subTest(section="Immediate sweep", phrase=phrase):
                self.assertIn(phrase, sweep)

        raw = playbook_source("lead-review")
        start = raw.index("### Immediate sweep")
        end = raw.index("### Outcome", start)
        non_empty_lines = [ln for ln in raw[start:end].splitlines()[1:] if ln.strip()]
        self.assertLessEqual(len(non_empty_lines), 6)

        outcome = section_text("lead-review", "### Outcome", "### Stops and output")
        for phrase in (
            "*Ordinary review:*",
            "ask whether to fix locally",
            "*Immediate sweep:*",
            "in-envelope", "autonomously", "one autonomous round",
            "targeted repair-diff re-review over only `<repair-base>..<fix-head>`",
            "never swallowing unrelated review-track merges",
            "release-gate",
            "only when `pending_fix_heads` is empty, else `none`",
        ):
            with self.subTest(section="Outcome", phrase=phrase):
                self.assertIn(phrase, outcome)

        ship_gate = section_text("lead-ship", "## Release gate", "## Execute")
        for phrase in (
            "`open_claims`, and `pending_fix_heads`",
            "wait for active claimed sweeps to finish",
            "resolve stalled claims",
            "stamping clearing verdicts only, never `claimed`",
            "standalone eligible cut **only when `pending_fix_heads` is empty**",
            "only when `pending_fix_heads` is empty (else `none`)",
        ):
            with self.subTest(section="Release gate", phrase=phrase):
                self.assertIn(phrase, ship_gate)

    def test_targeted_repair_rereview_and_parallel_sweep_handoff_contracts(self):
        code_reviewer = section_text("code-reviewer", "### Re-review Scope", "## Output")
        for phrase in (
            "Repair-branch re-review",
            "<repair-base>..<fix-head>",
            "without pulling unrelated review-track commits",
        ):
            with self.subTest(file="code-reviewer", phrase=phrase):
                self.assertIn(phrase, code_reviewer)

        handler_inputs = section_text("review-handler", "## Inputs", "## Reviewers")
        self.assertIn("<repair-base>..<fix-head>", handler_inputs)

        handler_reviewers = section_text("review-handler", "## Reviewers", "## Range suite")
        for phrase in (
            "repair-branch range (`<repair-base>..<fix-head>`)",
            "without expanding over unrelated review-track merges",
        ):
            with self.subTest(file="review-handler", phrase=phrase):
                self.assertIn(phrase, handler_reviewers)

        run_parallel = section_text("lead-run", "### Parallel route", "### End the turn")
        for phrase in (
            "claim and commit the reported range on the review track",
            "including while earlier claimed sweeps run",
        ):
            with self.subTest(file="run-section", phrase=phrase):
                self.assertIn(phrase, run_parallel)

    def test_no_cleared_prefix_or_bisection_wording_remains(self):
        for name in ("lead-review", "review-handler", "lead-ship", "code-reviewer"):
            text = playbook_source(name).lower()
            with self.subTest(playbook=name):
                self.assertNotIn("cleared-prefix", text)
                self.assertNotIn("bisect", text)

    def test_review_handler_block_ticket_none_fix_and_ref_rules(self):
        ledger = section_text("review-handler", "## Ledger", "## Report")
        for phrase in (
            "`clear` → `pass`, or `concern` **only** when `Accepted dispositions:` explicitly lists accepted unfixed findings",
            "`fix` → **never `concern`**",
            "Stamp/emit `block` with `ref: <stem>` when `Block ticket: <stem>` is provided",
            "emit no clearing stamp and no `block` stamp",
            "claimed slice stays open",
            "`judgment` → never `concern` (no clearing stamp)",
            "`ref` rules:",
            "fix:<40-hex-sha>",
            "Never pass a local filesystem or cache path",
            "`/` or `\\`, `..`, leading `~`, or a drive prefix",
            "When `Block ticket: none` (or missing/empty), never return `status: ask-user`",
            "skip the `block` stamp",
            "return `status: done` (`outcome: fix` or `judgment`) or `status: blocked`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, ledger)
        self.assertNotIn("if missing, report `status: ask-user` immediately", ledger)
        self.assertNotIn("`fix` → `concern`", ledger)
        self.assertNotIn("`judgment` → `concern`", ledger)

    def test_review_handler_stamp_return_no_stamp_and_ordered_lines(self):
        intro = section_text("review-handler", "# Review Handler", "## Inputs")
        ledger = section_text("review-handler", "## Ledger", "## Report")
        report = section_text("review-handler", "## Report")

        for phrase in (
            "return ordered stamp lines (`Stamp: return`)",
            "never call `{{.McpNamespace}}/session.call_user`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, intro)

        for phrase in (
            "**`Stamp: return`:**",
            "pooled checkout whose `HEAD` equals the pinned range head",
            "call neither `review.stamp` nor `review.marker(bootstrap: true)`",
            "emit the exact ordered stamp lines under `stamps:`",
            "pinned full lowercase hex commit SHAs",
            "never stamp or emit `pass` or `concern`",
            "mandatory coverage is incomplete",
            "declared suite has not passed at that stamp's end SHA",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, ledger)

        self.assertIn(
            "stamps: <base>..<head> <pass|concern|block> [<ref>] (full SHAs, ordered, one per line",
            report,
        )

    def test_review_handler_suite_failures_and_blocked_grading(self):
        grading = section_text("review-handler", "## Grading", "## Ledger")
        ledger = section_text("review-handler", "## Ledger", "## Report")
        report = section_text("review-handler", "## Report")

        for phrase in (
            "passing suite at that stamp's end SHA",
            "reproducible suite failure is a Critical finding",
            "`fix` → `block`",
            "never demote it as baseline-only",
            "single labelled rerun failing then passing counts as suite `passed`",
            "`minor` follow-up naming the flaky test",
            "Head suite inability to execute",
            "`status: blocked` with no clearing stamp",
            "Still write the full-range `block`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, grading)

        self.assertIn("`eligible cut: none`", ledger)

        for phrase in (
            "Include one `suite:` line for the pinned head tested or skipped (or `none`).",
            "suite: passed <sha> | failed <sha> <summary> | not-run <sha> <reason> | none",
            "eligible cut: <cleared head SHA> | none",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, report)

    def test_lead_workflow_manual_alerts_and_git_trimmed(self):
        alerts = section_text("lead-workflow-manual", "### User alerts and alarms", "### Peer leads")
        self.assertNotIn("Mandatory stop escalation", alerts)
        self.assertNotIn("Stops (immediate sweep or any `git.merge`)", alerts)

        git_sec = section_text("lead-workflow-manual", "### Git", "### Worktree-based work mode")
        for phrase in (
            "On `review_watermark_sweep`",
            "claim the reported range and run the immediate sweep",
            "`{{.SkillNamespace}}:lead-review` (`### Immediate sweep`)",
            "including while earlier claimed sweeps run",
            "review_watermark_diverged", "review_watermark",
            "whiteboard.update", "session.call_user", "merge/tool/ledger failures",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, git_sec)

    def test_changed_rsrc_files_are_downstream_neutral(self):
        downstream_neutral.require_git_checkout(REPO_ROOT)
        tracked = downstream_neutral.git_tracked_files(REPO_ROOT)
        ticket_stems = downstream_neutral.iter_ticket_stems(tracked)
        ticket_date_prefixes = {
            s[:6] for s in ticket_stems if len(s) >= 6 and s[:6].isdigit()
        }
        spec_anchors = downstream_neutral.iter_spec_anchors(tracked, REPO_ROOT)
        installed_files = downstream_neutral.bootstrap_installed_ai_docs_files(REPO_ROOT)

        offenders = []
        for rel_path in CHANGED_WATERMARK_RSRC_FILES:
            full_path = REPO_ROOT / rel_path
            self.assertTrue(full_path.is_file(), f"missing changed rsrc file: {rel_path}")
            self.assertIn(rel_path, tracked, f"untracked changed rsrc file: {rel_path}")
            for lineno, line in enumerate(
                full_path.read_text(encoding="utf-8").splitlines(),
                start=1,
            ):
                reason = downstream_neutral.classify_line(
                    line,
                    ticket_stems,
                    spec_anchors,
                    tracked,
                    installed_files,
                    ticket_date_prefixes,
                )
                if reason is not None:
                    offenders.append(f"{rel_path}:{lineno}: {reason}")
        self.assertEqual(offenders, [])


if __name__ == "__main__":
    unittest.main()
