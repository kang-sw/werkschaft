import re
import unittest
from pathlib import Path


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
    if name in {"lead-ticket", "lead-delegate", "lead-run", "lead-review"}:
        return (RSRC_DIR / f"{name[5:]}-section.md").read_text(encoding="utf-8")
    return (RSRC_DIR / name / f"{name}.md").read_text(encoding="utf-8")


class SkillDispatchContractsTest(unittest.TestCase):
    def test_core_flows_share_flat_manual_sections(self):
        manual = playbook_source("lead-workflow-manual")
        includes = manual.split("includes:\n", 1)[1].split("variables:", 1)[0]
        self.assertEqual(includes.splitlines(), [
            "  - native-spawn-binding", "  - ticket-section", "  - delegate-section",
            "  - run-section", "  - risk-rubric", "  - review-section",
        ])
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
            "ticket-fact-populator": "workdir-write",
            "ticket-classifier": "read-only",
        }.items():
            with self.subTest(stem=stem):
                self.assertIn(f'**Bundled launch** `{stem}`, authority: "{authority}"', " ".join(lead.split()))
        self.assertIn("bundled and fallback", lead)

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
            "Launch `ops-runner` concurrently with the four read-only reviewers",
            'authority: "read-only" for reviewers, "workdir-write" for `ops-runner` on hosted fallback',
            "render `ops-runner` for native/fallback launches",
            "Absent/`none` → no runner, `suite: none`",
            "When a suite is declared, wait for all five terminal results before grading or stamping",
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

    def test_range_suite_requires_per_sha_evidence_for_retry_and_prefix(self):
        handler = " ".join(playbook_source("review-handler").split())
        for phrase in (
            "On retry with an extended head, run the suite again at the new pinned head",
            "reuse a prior suite pass only when the pinned head SHA is identical",
            "passing suite at that stamp's end SHA",
            "launch an `ops-runner` at `<cut>` in parallel with the fresh prefix reviewers",
            "using the head's declaration and the same SHA proof",
            "With an in-place contract the cut run is `not-run` by design",
            "complete mandatory reviewer coverage AND a passing `<cut>` suite when declared",
            "including a failed or `not-run` cut suite",
            "report `eligible cut: none`, stamp only the full range `block`",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, handler)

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
            "one `suite:` line per SHA tested or skipped",
            "suite: passed <sha> | failed <sha> <summary> | not-run <sha> <reason> | none",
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
