import re
import sys
import unittest
from pathlib import Path

TESTS_DIR = Path(__file__).resolve().parent
if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

from lead_workflow_manual_support import assemble_lead_workflow_manual  # noqa: E402


SKILLS_DIR = Path(__file__).resolve().parents[1] / "skills"
RSRC_DIR = Path(__file__).resolve().parents[1] / "rsrc"

# The lead surface is a working set plus housekeeping; everything else is a
# worker playbook or retired. A skill added or removed without updating this
# set is inventory drift, not a passing change.
EXPECTED_LEAD_SKILLS = {
    # working
    "lead-delegate",
    "lead-ticket",
    "lead-run",
    "lead-review",
    "lead-ship",
    "lead-mockup",
    # housekeeping
    "lead-bootstrap",
    "lead-tune",
    "lead-revive",
    "lead-audit-doc",
    "lead-coauthor-paged-document",
    "lead-workflow-manual",
    "lead-proceed",
}

# Retired names stay absent from canonical skills and playbooks. The retained
# lead-proceed compatibility alias is checked by the wsflow bundle contract.
RETIRED_SKILL_NAMES = (
    "lead-use-mailbox",
    "lead-check-blockers",
    "lead-discuss",
    "lead-add-rule",
    "lead-prefer-subagent",
    "lead-implement",
    "lead-verify-discussion",
    "lead-write-ticket",
    # retired with the spec and mental-model document layers
    "lead-backfill-docs",
    "lead-write-spec",
    "lead-update-spec",
    "lead-forge-spec",
    "lead-forge-mental-model",
    "mental-model-updater",
    "doc-gap-discovery",
)


def playbook_source(name):
    if name == "lead-workflow-manual":
        return assemble_lead_workflow_manual(RSRC_DIR)
    if name in {"lead-ticket", "lead-delegate", "lead-run", "lead-review"}:
        return (RSRC_DIR / f"{name[5:]}-section.md").read_text(encoding="utf-8")
    return (RSRC_DIR / name / f"{name}.md").read_text(encoding="utf-8")


class SkillDispatchContractsTest(unittest.TestCase):
    def test_core_flows_share_flat_manual_sections(self):
        raw_manual = (RSRC_DIR / "lead-workflow-manual" / "lead-workflow-manual.md").read_text(encoding="utf-8")
        includes = raw_manual.split("includes:\n", 1)[1].split("variables:", 1)[0]
        self.assertEqual(includes.splitlines(), [
            "  - wsflow-on-invoke", "  - user-preferences", "  - wsflow-asking-and-discussion",
            "  - explanations", "  - spawning-helpers", "  - wsflow-tiers", "  - tier-table",
            "  - wsflow-lookups-and-artifacts", "  - notes-and-agenda", "  - alerts-and-peers",
            "  - wsflow-git-and-worktree", "  - native-spawn-binding", "  - ticket-section",
            "  - delegate-section", "  - run-section", "  - risk-rubric", "  - review-section",
        ])
        manual = playbook_source("lead-workflow-manual")
        for name in ("ticket", "delegate", "run", "review"):
            source = (RSRC_DIR / f"lead-{name}" / f"lead-{name}.md").read_text(encoding="utf-8")
            expected = f"---\nkind: print\nincludes:\n  - {name}-section\n"
            if name == "run":
                expected += "  - risk-rubric\n"
            self.assertEqual(source, expected + "---\n")
            self.assertTrue(playbook_source(f"lead-{name}").startswith(
                f"## {name.title()} ({{{{.SkillNamespace}}}}:lead-{name})\n"))
        for anchor in (
            "{{.ExploreAgent}} at the tier the question needs (`### Choosing a tier`).",
            "give the subagent the returned path and spawn it with the\n  tier and bindings the render returns.",
            "- A rendered playbook → the tier its render recommends, passed as returned;\n  a role tier such as `ticket-worker:large` is valid there.\n",
            "- Discussion keeps no counter. After compaction, continue from the highest ID\n  the summary shows; a collision with an ID the summary dropped is accepted.",
            "<!-- ws:override:UserPreferenceSection desc=\"user standing preferences for communication, terminology, and workflow behavior\" -->\nUse the project's terminology and communication style.\n<!-- ws:/override:UserPreferenceSection -->",
            "### Discussion\n",
        ):
            self.assertIn(anchor, manual)
        ticket = playbook_source("lead-ticket")
        seed = ticket.split("<!-- ws:override:TicketQueueWhiteboard -->", 1)[1].split(
            "<!-- ws:/override:TicketQueueWhiteboard -->", 1)[0]
        self.assertIn("#### Response format", seed)
        self.assertIn("# Open Decision Queue", seed)
        self.assertTrue((RSRC_DIR / "risk-rubric.md").read_text(encoding="utf-8").startswith("### Risk Rubric\n"))

    def test_document_audit_preserves_dispatch_boundary(self):
        shim = (SKILLS_DIR / "lead-audit-doc" / "SKILL.md").read_text(encoding="utf-8")
        self.assertNotIn("allow_implicit_invocation: false", shim)
        for root in (SKILLS_DIR, RSRC_DIR):
            self.assertFalse((root / "lead-add-rule").exists())
            for path in root.rglob("*.md"):
                self.assertNotIn("lead-add-rule", path.read_text(encoding="utf-8"), str(path))
        self.assertFalse((SKILLS_DIR / "fresh-read-doc-auditor").exists())

    def test_delegate_implementer_routes_under_implement(self):
        body = (RSRC_DIR / "delegate-implementer" / "delegate-implementer.md").read_text(encoding="utf-8")
        head = body.split("---", 2)[1]
        for field in ("tier: medium", "tier-role: delegate-implementer", "tier-parent: implement:*"):
            self.assertIn(field, head.splitlines())
        self.assertFalse((SKILLS_DIR / "delegate-implementer").exists())

    def test_worker_selection_and_retry_use_tier_and_scale(self):
        classifier = (RSRC_DIR / "ticket-classifier" / "ticket-classifier.md").read_text(encoding="utf-8")
        self.assertIn("tier: medium | large | xlarge\nscale: bounded | large", classifier)
        lead = playbook_source("lead-run")
        rows = [line.strip().split("|")[1:-1] for line in lead.splitlines()
                if line.strip().startswith("|")]
        rows = [[cell.strip() for cell in row] for row in rows]
        self.assertEqual(rows[0], ["Tier · scale", "Worker playbook", "Retry on `next: retry`"])
        self.assertEqual(rows[2:], [
            ["medium · bounded", "`ticket-worker`",
             "`ticket-worker:large`; context/scope overload in `blocker` / `retry_context` → `ticket-worker-elevated`"],
            ["large · bounded", "`ticket-worker:large`",
             "`ticket-worker-elevated:xlarge`"],
            ["medium/large · large", "`ticket-worker-elevated`",
             "`ticket-worker-elevated:xlarge`"],
            ["xlarge · any", "`ticket-worker-elevated:xlarge`",
             "none (goes to user)"],
        ])
        self.assertIn("**once total per run**", lead)
        self.assertIn("ticket-worker:design:<size>", lead)
        self.assertNotIn("tier_override", lead)
        rubric = (RSRC_DIR / "risk-rubric.md").read_text(encoding="utf-8")
        for anchor in ("Correctness", "Fit", "Test", "Security or contract", "multiple Highs or one costly, irreversible",
                       "2+ phases without Result", "independent verification seams", "`bounded` fits one worker context"):
            self.assertIn(anchor, " ".join(rubric.split()))

    def test_elevated_worker_delegates_implementation_with_routed_render(self):
        elevated = (RSRC_DIR / "ticket-worker-elevated" / "ticket-worker-elevated.md").read_text(encoding="utf-8")
        for anchor in ("Limit direct edits to small spine definitions",
                       "tiny integration-glue fixes", "one at a time",
                       "delegate-implementer:<size>", "delegate-implementer:design:<size>",
                       "using the returned path and tier", "Delegate implementation, tests, and",
                       "use `large` for hard or non-decomposable slices"):
            self.assertIn(anchor, " ".join(elevated.split()))
        for banned in ("config.resolve_agent", "hard core", "runs direct", "work stays with you"):
            self.assertNotIn(banned, elevated)
        lead = playbook_source("lead-delegate")
        mutation = " ".join(lead.split("### Assignment", 1)[1].split("### Continuity", 1)[0].split())
        for anchor in ("**Bundled launch** `delegate-implementer[:design]:<size>`",
                       "with the brief inline in `prompt`", '`authority: "workdir-write"`'):
            self.assertIn(anchor, mutation)

    def test_bounded_prose_dispatch_preserves_write_and_return_boundaries(self):
        def body(name):
            return playbook_source(name)

        contracts = {
            'lead-workflow-manual': (
                '`prose-writer[:<size>]` for reader prose, passing `authority: "workdir-write"` explicitly',
                'keep code on implementation playbooks.',
            ),
            'lead-delegate': (
                '**Bundled launch** `prose-writer[:<size>]`, authority: "workdir-write"',
                'split mixed tasks so code lands first and prose follows.',
            ),
            "ticket-worker": (
                'and spawn `prose-writer:<size>` via {{.SpawnIdiom}} with `authority: "workdir-write"`',
                "code, tests, verification, commit, and `### Result` with you.",
                "Never send mixed code-and-prose work to `prose-writer`.",
            ),
            "ticket-worker-elevated": (
                "`prose-writer:<size>` (split mixed code-and-prose into separate leaves;",
                "never send code to `prose-writer`).",
                'Prefer `{{.McpNamespace}}/agent.spawn_playbook` when advertised, with `authority: "workdir-write"`',
            ),
            "lead-ship": (
                "Config: <path>. Pinned gate SHA: <sha> | none. Cut point: <sha> | none.",
                "Resolves: <follow-up ids> | none. Lead steps: <step names> | none.",
                "Lead results: <step>: <result> | none.",
            ),
            "ship-handler": (
                'release checkout with `authority: "workdir-write"`',
                'release prose → `prose-writer:<size>`',
                "Children never push, tag, promote, or publish; you run those.",
            ),
        }
        for name, phrases in contracts.items():
            for phrase in phrases:
                with self.subTest(name=name, phrase=phrase):
                    self.assertIn(" ".join(phrase.split()), " ".join(body(name).split()))
        handler = body("ship-handler")
        self.assertIn("Lead steps:", handler)
        self.assertIn("stop `blocked`", handler)
        head = handler.split("---", 2)[1].splitlines()
        for field in ("delegates: true", "role: sublead", "tier: large",
                      "tier-role: ship-handler", "tier-parent: orchestrate:*",
                      "  - delegate-report"):
            self.assertIn(field, head)

    def test_lead_ship_renders_and_continues_release_sublead(self):
        ship = playbook_source("lead-ship")
        normalized = " ".join(ship.split())
        for anchor in (
            '{{.McpNamespace}}/playbook.render(name: "ship-handler"',
            'system_prompt_path: <rendered-path>',
            'Read <rendered-path> as your system prompt.',
            'Continue the same handler on every return',
            '{{.McpNamespace}}/mailbox.send',
            'Approved: <release-head SHA>; scope: <publish sequence>',
            'integration conflict resolutions',
            'Lead-only publish fallback',
            'release source tip equals the approved SHA',
            'root_override', 'worktree', 'Resume:', 'resume:',
            'An approval never carries over',
        ):
            self.assertIn(anchor, normalized)
        self.assertNotIn('agent.spawn_playbook(playbook: "ship-handler"', normalized)
        stops = " ".join(ship.split("## Stops", 1)[1].split("## Output", 1)[0].split())
        for anchor in ("Final Gate approval for the exact release head",
                       "except the non-target staging pushes",
                       "before its Final Gate", "`ship-handler` runs"):
            self.assertIn(anchor, stops)

    def test_ship_config_keeps_optional_lifecycle_sections_and_step_ownership(self):
        config = playbook_source("ship-config")
        normalized = " ".join(config.split())
        for anchor in ("lead or release sublead", "`**Lead:**`",
                       "dedicated checkout", "files and languages",
                       "non-target staging branch", "exact release head",
                       "order the config states", "Omit sections that do not apply."):
            self.assertIn(anchor, normalized)
        template = config.split("```markdown", 1)[1].split("```", 1)[0]
        self.assertLess(template.index("## Build"), template.index("## Tag"))
        self.assertIn("## Release Notes", template)
        self.assertIn("approved release head", template)

    def test_command_delegation_routes_before_hand_edits_with_write_authority(self):
        lead = playbook_source("lead-delegate")
        assignment = " ".join(lead.split("### Assignment", 1)[1].split("### Continuity", 1)[0].split())
        self.assertIn('**Bundled launch** `ops-runner[:<size>]`, authority: "workdir-write"', assignment)
        self.assertIn("commit or non-force push only if assigned", assignment)
        self.assertIn("Flow-owned `git.*` stays lead-owned", assignment)
        self.assertIn("delegate-implementer[:design]:<size>", assignment)
        self.assertIn('`authority: "workdir-write"`', assignment)
        manual = " ".join(playbook_source("lead-workflow-manual").split())
        self.assertIn("including fallback and native host permissions", manual)

    def test_hosted_playbook_dispatch_is_discovery_guarded(self):
        stems = (
            "lead-audit-doc", "lead-coauthor-paged-document", "lead-delegate", "lead-mockup", "lead-review",
            "lead-run", "lead-ticket", "review-handler", "ticket-handler",
        )
        paths = [RSRC_DIR / stem / f"{stem}.md" for stem in stems]
        for path in paths:
            with self.subTest(path=path.name):
                body = playbook_source(path.stem) if path.stem.startswith("lead-") else path.read_text(encoding="utf-8")
                if path.stem in {"lead-ticket", "lead-delegate", "lead-run", "lead-review"}:
                    self.assertIn("**Bundled launch**", body)
                    body = playbook_source("lead-workflow-manual")
                hosted = body.split("<!-- ws:hosted-only:start -->", 1)[1]
                hosted, explicit = hosted.split("<!-- ws:hosted-only:end -->", 1)
                self.assertIn("advertised" if path.stem in {"lead-ticket", "lead-delegate", "lead-run", "lead-review"} else "current discovery advertises", hosted)
                self.assertIn("{{.McpNamespace}}/agent.spawn_playbook(", hosted)
                if path.stem in {"lead-ticket", "lead-delegate", "lead-run", "lead-review"}:
                    self.assertIn("discovery omission", hosted)
                else:
                    self.assertRegex(hosted, r"capability\s+miss")
                self.assertIn("{{.McpNamespace}}/playbook.render", explicit)
                self.assertNotIn('playbook: "delegate-implementer', hosted)

    def test_every_explore_hosted_block_is_discovery_guarded(self):
        for rel in ("code-reviewer.md",):
            with self.subTest(path=rel):
                body = (RSRC_DIR / rel).read_text(encoding="utf-8")
                blocks = re.findall(
                    r"<!-- ws:hosted-only:start -->(.*?)<!-- ws:hosted-only:end -->", body, re.S)
                self.assertTrue(blocks)
                self.assertEqual(body.count("ws:hosted-only:start"), len(blocks))
                for block in blocks:
                    self.assertIn("current discovery advertises", block)
                    self.assertIn("{{.McpNamespace}}/agent.spawn_playbook(", block)
                    self.assertRegex(block, r"capability\s+miss")
                    self.assertNotRegex(block, r"configured explore route")
                # Stripped prose must not open a clause with a stray separator.
                stripped = re.sub(r"<!-- ws:hosted-only:start -->.*?<!-- ws:hosted-only:end -->",
                                  "", body, flags=re.S)
                self.assertNotRegex(stripped, r"\n\s*[;,.]")

    def test_hosted_lead_run_delegates_queue_preparation_inline(self):
        lead = playbook_source("lead-run")
        for stem, authority in {
            "ticket-selector": "read-only",
            "ticket-handler": "workdir-write",
            "ticket-classifier": "read-only",
        }.items():
            with self.subTest(stem=stem):
                self.assertIn(f'**Bundled launch** `{stem}`, authority: "{authority}"', " ".join(lead.split()))
        self.assertIn("bundled and fallback", lead)
        # Missing Route Facts ground via ticket-handler populate-facts; the
        # lead captures the branch and the handler owns the grounding commit.
        normalized = " ".join(lead.split())
        self.assertIn(
            "Missing/incomplete Route Facts \u2192 capture the current Git branch before dispatch "
            "and pass it as the explicit commit branch to **Bundled launch** `ticket-handler`, "
            'authority: "workdir-write", operation `populate-facts` '
            "(handler owns the grounding commit on that named branch \u2014 do not infer a worker `impl` branch;",
            normalized)
        self.assertNotIn("**Bundled launch** `ticket-fact-populator`", normalized)

    def test_ticket_handler_unification_preserves_safety_contracts(self):
        def normalized(path):
            return " ".join(path.read_text(encoding="utf-8").split())

        alias_path = RSRC_DIR / "ticket-fact-populator" / "ticket-fact-populator.md"
        alias_raw = alias_path.read_text(encoding="utf-8")
        alias = " ".join(alias_raw.split())
        handler = normalized(RSRC_DIR / "ticket-handler" / "ticket-handler.md")
        # Alias leaf authority: legacy identity stays, but execution is inline
        # with zero spawns and only an explicit commit branch authorizes a commit.
        head = alias_raw.split("---", 2)[1]
        for field in ("kind: render", "delegates: false", "role: delegate", "tier: medium",
                      "tier-role: ticket-fact-populator", "tier-parent: review:*"):
            self.assertIn(field, head.splitlines())
        for phrase in (
            "Deprecated alias for `ticket-handler` (`populate-facts`)",
            '{{.McpNamespace}}/playbook.read(name: "ticket-handler"',
            "**Zero child spawns:** ignore delegation in `ticket-handler`",
            "**only** on an explicit commit branch (caller-supplied named Git branch; "
            "never infer authorization from current branch alone), else leave uncommitted",
            "return `ticket-handler`'s exact `populate-facts` report",
        ):
            with self.subTest(alias=phrase):
                self.assertIn(phrase, alias)
        self.assertIn(
            "**Leaf alias (`ticket-fact-populator`):** run Ground inline with **zero child spawns**",
            handler)
        # Shared populate-facts report for handler and leaf alias entry paths.
        report = handler.split("For `populate-facts`", 1)[1].split("## Stops", 1)[0] \
            if "## Stops" in handler else handler.split("For `populate-facts`", 1)[1]
        self.assertIn(
            "keep `status: decisions | done | blocked`, `tickets:`, `items:` (`decisions`), "
            "`auto_confirmed:` (when any), `settled:` (when any), `commit:` (only if committed), "
            "`blocker:`, `omitted:`, and add per ticket:",
            handler)
        for token in ("edited:", "corrections:", "decision_gaps:", "unverified:",
                      "prior_contradictions:", "relations:", "Evidence:"):
            with self.subTest(report_token=token):
                self.assertIn(token, report)
        # Skipped design stamps completeness only; revise is the exception.
        for phrase in (
            "keep `sage-review-design: skipped`",
            "Never stamp `skipped` or unreviewed body.",
            'Non-`revise` design `skipped` \u2192 `stage: "completeness"` only '
            "(never pass retained design to `combined`)",
            "**`revise`:** design only regardless of posture",
            "If gate resolves `skipped`, skip the self-check and completeness-only stamp path "
            "and stamp nothing, else stamp design.",
        ):
            with self.subTest(skipped=phrase):
                self.assertIn(phrase, handler)
        # Retained verdicts stay clean-only and slim re-review stays selective.
        for phrase in (
            "Retain a prior verdict **only** when clean or all issues resolved AND cited surfaces unchanged.",
            'Both active with current/retained clean verdicts \u2192 `stage: "combined"` with `[design, completeness]`',
            "rerun `ticket-reviewer-design` (prior findings / batch `delta`) **only** if architecture, "
            "scope, phase contracts, deps, or a flagged design premise changed",
            "Rerun `ticket-reviewer-completeness` **only** if cited sections/relations or phase "
            "structure/verification changed",
        ):
            with self.subTest(retained=phrase):
                self.assertIn(phrase, handler)
        # Superseding results invalidate both confirmation paths before move/commit.
        for phrase in (
            "**Superseding-result invalidation:** immediately before step 6 \u2014 on **both** explicit "
            "`confirm` AND auto-proceed \u2014 check for any superseding complete reviewer result.",
            "Changed outcome invalidates earlier stamps and pending confirmation/auto-proceed "
            "\u2192 resume step 4 verdict processing",
            "`confirm` \u2192 step 6 unless invalidated in step 4.",
            "**Move & Commit** (valid only after step 4 superseding check)",
        ):
            with self.subTest(superseding=phrase):
                self.assertIn(phrase, handler)

    def test_inline_implementer_dispatch_and_report_uses_size(self):
        lead = playbook_source("lead-delegate")
        self.assertIn("**Bundled launch** `delegate-implementer[:design]:<size>`", lead)
        self.assertIn("with the brief inline in `prompt`", lead)
        self.assertNotIn("plan_stem", lead)
        self.assertNotIn("plan-path", lead)
        self.assertIn("**Bundled launch** `delegate-report:<size>` with explicit assignment authority", lead)
        elevated = (RSRC_DIR / "ticket-worker-elevated" / "ticket-worker-elevated.md").read_text(encoding="utf-8")
        self.assertIn('playbook.render(name: "<playbook>"', elevated)
        self.assertIn("`delegate-implementer:<size>`", elevated)
        self.assertNotIn('playbook: "delegate-implementer', elevated)

    def test_live_prototype_dispatches_inline_implementer(self):
        mockup = playbook_source("lead-mockup")
        live = " ".join(mockup.split("   - **For `live-prototype`", 1)[1].split(
            "   - Wait for completion", 1)[0].split())
        self.assertIn("**Bundled launch** `delegate-implementer:design[:<size>]`", live)
        self.assertIn('`authority: "workdir-write"`, `worktree: <same acquired path>`', live)
        self.assertIn("with the settled prototype brief inline in `prompt`", live)
        self.assertNotIn("plan-path", mockup)
        manual = playbook_source("lead-workflow-manual")
        self.assertIn("**Bundled launch** means", manual)

    def test_implementation_playbooks_share_verification_tempo(self):
        rules = (
            "**Iterate narrow:** During edit-debug loops, run only the tightest target "
            "covering the change (single test/filter, single file, or typecheck).",
            '**Verify once before handoff:** Run a fast compile/typecheck when available plus '
            'focused or short tests covering changed behavior and its contracts. On a bounded '
            'leaf, record an explicit reason before running an unfiltered, non-short full package '
            'race suite (concurrency or cross-package invariant changes, or an explicit caller '
            'request). Leave broader regression checks to integration, review sweeps, or CI.',
            '**Match the surface:** For pure frontend/UI/style/locale/doc changes, run applicable '
            'frontend/asset or document checks and only directly affected backend contract tests, '
            'if any; do not run unfiltered backend race suites.',
            "**Keep tests independently runnable:** Every new or edited test must run "
            "in isolation (single test/file filter) with self-contained setup and no "
            "order or shared-state dependence.",
        )
        for path in (RSRC_DIR / "delegate-implementer" / "delegate-implementer.md",
                     RSRC_DIR / "impl-playbook.md"):
            body = " ".join(path.read_text(encoding="utf-8").split())
            for rule in rules:
                with self.subTest(path=path.name, rule=rule):
                    self.assertIn(rule, body)

    def test_elevated_worker_batches_broad_verification_by_default(self):
        body = " ".join(playbook_source("ticket-worker-elevated").split())
        for rule in (
            "explicit affected-behavior test selectors",
            "By default, leaves run fast compile/typecheck and focused or short tests",
            "defer broad package/integration/race suites to one integrated run at phase/ticket end",
            "Each leaf records deferred commands under `omitted:`",
            "run the deferred checks once against the integrated result",
        ):
            with self.subTest(rule=rule):
                self.assertIn(rule, body)

    def test_inline_implementer_retains_review_contract_and_optional_plan(self):
        implementer = playbook_source("delegate-implementer")
        commit = " ".join(implementer.split("## Commit\n", 1)[1].split())
        for phrase in ("`## AI Context`", "the assignment's governing constraints",
                       "why the approach was chosen", "alternatives rejected"):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, commit)
        plan = " ".join(implementer.split("## Plan\n", 1)[1].split("## Verify", 1)[0].split())
        self.assertIn("Applies only when this prompt ends with a `plan-path:` line.", plan)

    def test_range_routing_table_reviewer_sets(self):
        # Read the shipped table, rather than duplicating the classifier in Python.
        handler = playbook_source("review-handler")
        rows = [[cell.strip() for cell in line.strip().split("|")[1:-1]]
                for line in handler.splitlines() if line.startswith("| ")]
        self.assertEqual(rows[0], ["Condition", "Code lenses", "Integration", "Routed"])
        branch = next(line for line in handler.splitlines()
                      if line.startswith("- Single-branch full"))
        lenses = set(re.findall(r"`(code-review-[a-z]+:large)`", branch))
        self.assertEqual(lenses, {f"code-review-{name}:large"
                                 for name in ("correctness", "fit", "test", "performance")})
        integration = {"code-review-integration:large"}
        cases = [
            ("Mandatory full, no concurrent", lenses),
            ("Mandatory full, with concurrent", lenses | integration),
            ("Normal: 0 remaining code-bearing", set()),
            ("Normal: all remaining code units receipted clean-forward", set()),
            ("Normal: all remaining code units receipted 2-parent", integration),
            ("Normal: >=1 fallback unit", lenses),
            ("Normal: >=1 fallback unit", lenses | integration),
        ]
        self.assertEqual(len(rows[1:]), len(cases))
        for row, (condition, expected) in zip(rows[1:], cases):
            with self.subTest(condition=row[0]):
                self.assertTrue(row[0].startswith(condition))
                code = set() if row[1].startswith("none") else lenses
                if code:
                    self.assertIn('4 `:large`', row[1])
                actual = code | set(re.findall(r"`(code-review-[a-z]+:large)`", row[2]))
                self.assertEqual(actual, expected)
                self.assertEqual(int(row[3]), len(expected))

    def test_range_classification_matrix_guards(self):
        handler = " ".join(playbook_source("review-handler").split())
        mandatory = handler.split("**Explicit mandatory full", 1)[1].split(
            "**Normal range classification", 1)[0]
        for token in ("Mandatory full: yes", "Authority:", "Pre-Review:",
                      "internal-document exclusions", "<base>..<head>",
                      "<U>^1..<U>", "--root", "net diff is empty",
                      "code-review-integration:large", "even without concurrent merges"):
            self.assertIn(token, mandatory)
        classification = handler.split("**Normal range classification", 1)[1].split(
            "| Condition", 1)[0]
        positions = [classification.index(label) for label in
                     ("1. **Internal-document", "2. **Receipt", "3. **Ancestry")]
        self.assertEqual(positions, sorted(positions))
        # Pin input/safety tokens independently of the routing table outputs.
        for case, tokens in {
            "receipt-free documents": ("no receipt required", "linear_docs",
                "ticket housekeeping", "ledger commits", "ai-docs/", "exclude:"),
            "shipped surfaces despite excludes": ("never shipped skills",
                "playbooks", "templates", "tooling", "runtime code", "generated assets"),
            "mixed units and renames": ("git rev-list --first-parent <base>..<head>",
                "each unit", "both old and new rename paths",
                "git diff --name-status -M <U>^1 <U>"),
            "receipt validation": ('%(trailers:key=Pre-Review,valueonly=true)',
                "ignoring body text", "exactly one", "full", "lite", "skip",
                "missing, invalid, or multiple", "unreceipted"),
            "supported clean-forward and concurrent": ("git merge-base --all M^1 M^2",
                "B == M^1", "B != M^1", "clean-forward", "concurrent",
                "merge-only edits outside the receipt", "fallback"),
            "one-parent with or without receipt": ("1-parent code commits",
                "always **fallback** even if receipted"),
            "unsupported ancestry": ("0-parent root commits", ">2", "octopus",
                "missing/ambiguous", "concurrent"),
        }.items():
            with self.subTest(case=case):
                for token in tokens:
                    self.assertIn(token, classification)

    def test_range_barrier_and_pinned_sha_gates(self):
        handler = " ".join(playbook_source("review-handler").split())
        suite = handler.split("## Range suite", 2)[-1].split("## Grading", 1)[0]
        for token in ("full-suite:", "git show <pinned head>:AGENTS.md",
                      "Absent/`none`", "no runner", "suite: none",
                      "concurrently with every routed read-only reviewer",
                      "alone when 0 code reviewers", "terminal results",
                      "every actually dispatched reviewer (0, 1, 4, or 5)",
                      "plus the declared `ops-runner`", "before grading or stamping",
                      "git rev-parse HEAD", "no tracked modifications",
                      "re-check both after", "not-run"):
            self.assertIn(token, suite)
        for token in ("for every routed reviewer count including 0",
                      "complete mandatory reviewer coverage AND a passing suite",
                      "at that stamp's end SHA", "status: blocked",
                      "no clearing stamp", "missing parent/base diffs"):
            self.assertIn(token, handler)
        self.assertNotIn("all five terminal results", handler)

    def test_integration_inputs_cover_both_parent_sides_before_base(self):
        integration = " ".join(playbook_source("code-review-integration").split())
        for token in ("merge result vs every parent", "M^k..M",
                      ">2", "B..M^1", "B..M^2",
                      "git merge-base --all M^1 M^2", "each parent pair",
                      "both rename paths", "target-side changes before `<base>`",
                      "parent-side histories", "## AI Context", "## Ticket Updates",
                      "--stat", "collision context only", "blocked",
                      "incomplete coverage", "callers/callees", "schemas"):
            self.assertIn(token, integration)

    def test_merge_callers_only_receipt_completed_coverage(self):
        for name in ("lead-run", "lead-delegate", "lead-review"):
            body = " ".join(playbook_source(name).split())
            receipt = next(line for line in playbook_source(name).splitlines()
                           if "pre_review:" in line)
            with self.subTest(caller=name):
                for token in ("git.merge", "pre_review:", "full | lite",
                              "exposes", "all merged", "omit", "unexposed",
                              "partial", "superseded", "unknown"):
                    self.assertIn(token, receipt)
                if name == "lead-review":
                    for token in ("clear", "complete mandatory coverage",
                                  "<repair-base>..<fix-head>", "exact stamp end SHA"):
                        self.assertIn(token, body)
                else:
                    for token in ("skip", "review-scope", "multi-stage"):
                        self.assertIn(token, receipt)

    def test_range_suite_reads_head_policy_and_dispatches_parallel_runner(self):
        handler = " ".join(playbook_source("review-handler").split())
        for phrase in (
            "Range scenario only; branch reviews are unchanged.",
            "After pinning SHAs, read `full-suite:` from `### Review Policy` in "
            "`git show <pinned head>:AGENTS.md`",
            "A missing file, section, or key means `none`",
            "That head declaration governs every SHA tested",
            "no task-block field or caller override",
            'playbook: "ops-runner", session_key: <your key>, authority: "workdir-write"',
            "Launch `ops-runner` concurrently with every routed read-only reviewer",
            'authority: "read-only" for reviewers, "workdir-write" for `ops-runner` on hosted fallback',
            "render `ops-runner` for native/fallback launches",
            "Absent/`none` → no runner, `suite: none`",
            "Wait for terminal results from every actually dispatched reviewer (0, 1, 4, or 5) plus the declared `ops-runner`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, handler)

    def test_range_suite_proves_sha_without_checkout_mutation(self):
        handler = " ".join(playbook_source("review-handler").split())
        for phrase in (
            "assignment names the pinned SHA and declared value and gives the runner these rules",
            "run the full suite that manual declares, including its prep steps, "
            "not every command it lists",
            "checkout's `git rev-parse HEAD` equals that SHA",
            "no tracked modifications",
            "re-check both after the run and report the tested SHA",
            "A mismatch before or after → `not-run`",
            "Never check out, reset, or commit",
            "cleanup of command outputs follows the declared contract",
            "arbitrary SHA (such as a remote runner) instead proves the tested SHA in its output",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, handler)

    def test_range_suite_requires_per_sha_evidence_for_retry(self):
        handler = " ".join(playbook_source("review-handler").split())
        for phrase in (
            "On retry with a new pinned head, run the suite again at the new pinned head",
            "reuse a prior suite pass only when the pinned head SHA is identical",
            "passing suite at that stamp's end SHA",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, handler)
        self.assertNotIn("cleared-prefix", handler.lower())

    def test_range_suite_failure_grading_and_report(self):
        handler = " ".join(playbook_source("review-handler").split())
        for phrase in (
            "Critical finding with its own finding ID and no path",
            "requiring `fix` → `block` under the ledger rules",
            "never demote it as baseline-only",
            "single labelled rerun failing then passing counts as suite `passed` "
            "plus a `minor` follow-up naming the flaky test",
            "failing both runs is reproducible failure",
            "Head suite inability to execute (runner error, timeout, refusal, or `not-run`) → "
            "`status: blocked` with no clearing stamp",
            "Still write the full-range `block` when reviewer Critical/Important findings "
            "already earn it and a valid block-ticket `ref` is present",
            "one `suite:` line for the pinned head tested or skipped (or `none`)",
            "suite: passed <sha> | failed <sha> <summary> | not-run <sha> <reason> | none",
            "eligible cut: <cleared head SHA> | none",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, handler)

    def test_range_suite_caller_precondition_and_relay(self):
        lead = " ".join(playbook_source("lead-review").split())
        for phrase in (
            "For a range, when `AGENTS.md` `### Review Policy` declares a non-`none` `full-suite:`",
            "commit or finish tracked edits so there are no tracked modifications before dispatch",
            "set the range head to the review-track checkout's `git rev-parse HEAD`",
            "an older explicit head would prove `not-run`",
            "make no review-track commit until the handler reports",
            "Relay findings, outcome, and the handler's `suite:` line(s)",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, lead)
        task_block = lead.split("```text", 1)[1].split("```", 1)[0]
        self.assertNotIn("suite", task_block.lower())
        self.assertNotIn("full-suite", playbook_source("review-config"))

    def test_lead_skill_surface_is_collapsed(self):
        actual = {path.name for path in SKILLS_DIR.iterdir() if path.is_dir()}
        self.assertEqual(actual, EXPECTED_LEAD_SKILLS)

    def test_lead_shims_wrap_their_own_playbook_read_in_a_preload_block(self):
        # The Claude mod replaces a `<ws-preload playbook="...">` block with the
        # playbook body only when the attribute names the skill being expanded,
        # so a block naming another playbook would silently stay a model read.
        # lead-revive is inline and lead-proceed aliases lead-run, so neither
        # has an own-playbook block. Other shims inline their matching body.
        no_block = {"lead-revive", "lead-proceed"}
        offenders = []
        for skill in sorted(EXPECTED_LEAD_SKILLS):
            text = (SKILLS_DIR / skill / "SKILL.md").read_text(encoding="utf-8")
            names = re.findall(r'<ws-preload playbook="([^"]+)">', text)
            expected = [] if skill in no_block else [skill]
            if names != expected or text.count("</ws-preload>") != len(expected):
                offenders.append(f"{skill}: blocks {names}, expected {expected}")
                continue
            if expected:
                block = text.split(f'<ws-preload playbook="{skill}">', 1)[1].split("</ws-preload>", 1)[0]
                if f'wsflow/playbook.read(name: "{skill}"' not in block:
                    offenders.append(f"{skill}: the block does not wrap its own playbook read")
        self.assertEqual(offenders, [])

    def test_retired_skill_names_are_gone_from_shipped_surfaces(self):
        offenders = []
        for root in (SKILLS_DIR, RSRC_DIR):
            for path in sorted(root.rglob("*")):
                if not path.is_file() or path.suffix not in {".md", ".json"}:
                    continue
                text = path.read_text(encoding="utf-8")
                for name in RETIRED_SKILL_NAMES:
                    if re.search(rf"\b{re.escape(name)}\b", text):
                        offenders.append(f"{path.relative_to(SKILLS_DIR.parent)}: {name}")
        self.assertEqual(offenders, [])

    def test_placed_lead_bodies_carry_no_unresolved_review_marker(self):
        for skill in ("lead-workflow-manual", "lead-ticket", "lead-review", "lead-ship"):
            if skill == "lead-workflow-manual":
                text = playbook_source(skill)
            else:
                text = (RSRC_DIR / skill / f"{skill}.md").read_text(encoding="utf-8")
            self.assertNotIn("[design-review:", text, msg=skill)

    def test_worker_roles_and_retired_surface(self):
        self.assertFalse((RSRC_DIR / "ticket-worker-escalated").exists())
        for name in ("ticket-worker", "ticket-worker-elevated"):
            text = (RSRC_DIR / name / f"{name}.md").read_text(encoding="utf-8")
            head = text.split("---", 2)[1]
            self.assertIn("role: worker", head)


if __name__ == "__main__":
    unittest.main()
