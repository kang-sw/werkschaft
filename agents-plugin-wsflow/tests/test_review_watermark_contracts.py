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
    def test_review_section_immediate_sweep_serial_and_parallel_acquire_and_head_verification(self):
        sweep = section_text("lead-review", "### Immediate sweep", "### Outcome")
        for phrase in (
            "review_watermark_sweep",
            "review.marker",
            "**Mode selection:**",
            "**Parallel**",
            "**Serial**",
            "equals the single checkout's `HEAD`",
            "`Stamp: track`",
            "Sequence later review-track merges",
            'worktree.acquire(base: <range head>, profile: "full", target_branch: <fresh scratch branch naming the SHA>, format: "json")',
            "verify the returned `head` equals `<range head>`",
            "launch-failure stop",
            "`worktree: <path>`",
            "`Stamp: return`",
            "while review-track merges continue",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, sweep)

    def test_review_section_stamp_return_lead_stamp_commit_release_then_delete_and_slot(self):
        sweep = section_text("lead-review", "### Immediate sweep", "### Outcome")
        for phrase in (
            "at most one official immediate sweep per review track",
            "whiteboard.update",
            "status visibility, not an escalation",
            "if `whiteboard.update` is unavailable, keep the in-flight record in the agenda instead",
            "clear that record when the sweep's stamp commits or when the user resolves or abandons its stop",
            "Commit the handler-written ledger before escalating any handler-outcome stop",
            "the ledger on the current track tip before escalating the handler-outcome stop",
            "launch nothing and are not recorded as pending",
            "holds the slot until the user resolves it",
            "**Re-review**",
            "append each returned line in order via `{{.McpNamespace}}/review.stamp`",
            "(pinned full SHAs) in the review-track checkout",
            "`{{.McpNamespace}}/git.commit` the ledger on the current track tip",
            "`review.stamp` or `git.commit` refusal is a stop",
            "Release the pooled checkout (`{{.McpNamespace}}/worktree.release`)",
            "delete the scratch branch only after release",
            "Coverage ends at the snapshot SHA",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, sweep)

        stamp_idx = sweep.index("review.stamp`")
        commit_idx = sweep.index("git.commit` the ledger")
        release_idx = sweep.index("worktree.release")
        delete_idx = sweep.index("delete the scratch branch only after release")
        self.assertLess(stamp_idx, commit_idx)
        self.assertLess(commit_idx, release_idx)
        self.assertLess(release_idx, delete_idx)

    def test_review_section_recheck_and_release_gate_wait(self):
        sweep = section_text("lead-review", "### Immediate sweep", "### Outcome")
        for phrase in (
            "**Re-check:**",
            "after every immediate-sweep stamp commit",
            "after a user-resolved stop with no pending re-review",
            "call `{{.McpNamespace}}/review.marker` once",
            "`<new frontier head>..<track tip>`",
            "only if its `review-watermark:` line reports due",
            "**Release gate:**",
            "`Release gate: yes`",
            "waits for that sweep to stamp or stop",
            "reviews from the resulting frontier",
            "After a stop, the gate proceeds on the user's reply",
            "its range from the unchanged frontier replaces the stopped sweep",
            "clear that sweep's slot and in-flight record and release any pooled checkout it holds",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, sweep)

        ship_gate = section_text("lead-ship", "## Release gate", "## Execute")
        for phrase in (
            "immediate sweep is in flight on the review track",
            "report the wait in your ship reply",
            "(`{{.SkillNamespace}}:lead-review` waits for it)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, ship_gate)

    def test_review_section_stall_timeout_restore_and_capability_miss(self):
        sweep = section_text("lead-review", "### Immediate sweep", "### Outcome")
        for phrase in (
            "agent.spawn_batch(collect: true, timeout_sec: 7200)",
            "Release without the terminal report is a stall stop",
            "alert, not cancellation",
            "later report is still processed",
            "one more 7200 s bound",
            "host restore finding an immediate sweep in flight with a live handler is a stall stop",
            "Without `agent.spawn_batch` (not advertised or a capability miss)",
            "use **Bundled launch**",
            "full stop escalation per `### User alerts and alarms`",
            "this sweep has no stall bound",
            "without holding launch",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, sweep)

    def test_stall_batch_sentences_are_hosted_only(self):
        source = playbook_source("lead-review")
        lines = source.splitlines()
        start_marker = "<!-- ws:hosted-only:start -->"
        end_marker = "<!-- ws:hosted-only:end -->"
        self.assertIn(start_marker, lines)
        self.assertIn(end_marker, lines)
        start = source.index(start_marker)
        end = source.index(end_marker, start)
        block = source[start:end]
        self.assertIn("agent.spawn_batch(collect: true, timeout_sec: 7200)", block)
        self.assertIn("A host restore finding an immediate sweep in flight with a live handler is a stall stop.", block)
        self.assertNotIn("agent.spawn_batch(collect: true, timeout_sec: 7200)", source[:start] + source[end:])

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

    def test_lead_workflow_manual_a3_stops_and_non_stops(self):
        alerts = section_text("lead-workflow-manual", "### User alerts and alarms", "### Peer leads")
        for phrase in (
            "**Stops (immediate sweep or any `git.merge`):**",
            "launch failure (`worktree.acquire` error, pool exhaustion, lease-head mismatch, or refused spawn)",
            "a handler report other than `status: done` with `outcome: clear` (`fix`, `judgment`, `ask-user`, or `blocked`",
            "suite failure, `not-run`, runner timeout/cancellation, or coverage gap",
            "handler loss (turn ended without a well-formed report or child found inactive without a report, including on host restore)",
            "`review.stamp` or `git.commit` refusal",
            "`review_watermark_diverged`",
            "any `git.merge` status other than `merged`",
            "a sweep stall per `{{.SkillNamespace}}:lead-review` (`### Immediate sweep`)",
            "**Not stops:**",
            "handoff arriving while a sweep is in flight",
            "serial merge sequenced after its sweep",
            "release gate waiting on an in-flight sweep",
            "without `session.call_user`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, alerts)

    def test_lead_workflow_manual_escalation_surfaces_fallback_and_workers_never_call_user(self):
        alerts = section_text("lead-workflow-manual", "### User alerts and alarms", "### Peer leads")
        for phrase in (
            "**Mandatory stop escalation (top-level lead only):**",
            "`{{.McpNamespace}}/whiteboard.update` **and**",
            '`{{.McpNamespace}}/session.call_user(urgency: "normal")`',
            "If either surface is absent from discovery or its call fails, still perform the other",
            "state the stop, the reason, and which surface failed with its error in the turn-end message",
            "Agenda or notes never count as escalation",
            "never continue as if escalated",
            "Any other agent reports the stop to its lead.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, alerts)

    def test_lead_workflow_manual_git_watermark_sweep_require_recoveries_and_stops(self):
        git_sec = section_text("lead-workflow-manual", "### Git", "### Worktree-based work mode")
        for phrase in (
            "On `review_watermark_sweep`",
            "`{{.SkillNamespace}}:lead-review` (`### Immediate sweep`)",
            "On an explicit `require` refusal (`review_watermark`)",
            "three recovery routes",
            "review sweep + stamp",
            "approved debt-reset bootstrap stamp",
            "approved single-merge override",
            "never replan around it",
            "Any `git.merge` result other than `merged`",
            "`review_watermark_diverged` diagnostic are stops",
            "escalate per `### User alerts and alarms`",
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
