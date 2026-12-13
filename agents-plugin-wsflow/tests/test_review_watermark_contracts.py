import sys
import unittest
from pathlib import Path

TESTS_DIR = Path(__file__).resolve().parent
RSRC_DIR = TESTS_DIR.parent / "rsrc"
REPO_ROOT = TESTS_DIR.parent.parent

if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

import test_shipped_surfaces_downstream_neutral as downstream_neutral  # noqa: E402


def playbook_source(name: str) -> str:
    if name in {"lead-ticket", "lead-delegate", "lead-run", "lead-review"}:
        return (RSRC_DIR / f"{name[5:]}-section.md").read_text(encoding="utf-8")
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
    "agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md",
    "agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md",
    "agents-plugin-wsflow/rsrc/review-config/review-config.md",
    "agents-plugin-wsflow/rsrc/review-handler/review-handler.md",
    "agents-plugin-wsflow/rsrc/review-section.md",
    "agents-plugin-wsflow/rsrc/run-section.md",
)


class ReviewWatermarkPlaybookContractsTest(unittest.TestCase):
    def test_review_section_immediate_sweep_core_is_compressed(self):
        sweep = section_text("lead-review", "### Immediate sweep", "### Outcome")
        for phrase in (
            "review_watermark_sweep",
            "review.marker",
            "at most one sweep in flight per review track",
            "**Serial:**",
            "`Stamp: track`",
            "before the next review-track merge",
            "commit the ledger",
            "**Parallel**",
            "worktree.acquire",
            "`Stamp: return`",
            "while merges continue",
            "review.stamp",
            "git.commit",
            "worktree.release",
            "`Block ticket: none`",
            "**Release gate:**",
            "`Release gate: yes`",
            "wait for it to finish or stop",
            "resulting frontier",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, sweep)

        stamp_idx = sweep.index("review.stamp`")
        commit_idx = sweep.index("git.commit`")
        release_idx = sweep.index("worktree.release`")
        self.assertLess(stamp_idx, commit_idx)
        self.assertLess(commit_idx, release_idx)

        raw = playbook_source("lead-review")
        start = raw.index("### Immediate sweep")
        end = raw.index("### Outcome", start)
        non_empty_lines = [ln for ln in raw[start:end].splitlines()[1:] if ln.strip()]
        self.assertLessEqual(len(non_empty_lines), 6)

        ship_gate = section_text("lead-ship", "## Release gate", "## Execute")
        self.assertIn("waiting for any in-flight immediate sweep to finish first", ship_gate)

    def test_review_handler_block_ticket_none_fix_rule(self):
        ledger = section_text("review-handler", "## Ledger", "## Report")
        for phrase in (
            "When `Block ticket: none` (or missing/empty), never return `status: ask-user`",
            "skip the `block` stamp",
            "still run cleared-prefix bisection if applicable",
            "return `status: done` (`outcome: fix`) or `status: blocked`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, ledger)
        self.assertNotIn("if missing, report `status: ask-user` immediately", ledger)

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

        for phrase in (
            "failed or `not-run` cut suite",
            "`eligible cut: none`",
            "stamp only the full range `block`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, ledger)

        for phrase in (
            "one `suite:` line per SHA tested or skipped",
            "suite: passed <sha> | failed <sha> <summary> | not-run <sha> <reason> | none",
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
            "`{{.SkillNamespace}}:lead-review` (`### Immediate sweep`)",
            "`review_watermark` refusal or `review_watermark_diverged`",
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
