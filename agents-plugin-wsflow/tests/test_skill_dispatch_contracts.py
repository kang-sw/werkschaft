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

CORE_SECTIONS = {"lead-ticket", "lead-delegate", "lead-run", "lead-review"}
HOSTED_BLOCK = re.compile(r"<!-- ws:hosted-only:start -->(.*?)<!-- ws:hosted-only:end -->", re.S)
AUTHORITY = re.compile(r'authority: "([a-z-]+)"')
SPAWN_PLAYBOOK_CALL = re.compile(r'agent\.spawn_playbook\(\s*playbook: "([^"]+)"([^)]*)\)')
LIST_ITEM = re.compile(r"^\s*(?:[-*]|\d+\.)\s")


def playbook_source(name):
    if name == "lead-workflow-manual":
        return assemble_lead_workflow_manual(RSRC_DIR)
    if name in CORE_SECTIONS:
        return (RSRC_DIR / f"{name[5:]}-section.md").read_text(encoding="utf-8")
    return (RSRC_DIR / name / f"{name}.md").read_text(encoding="utf-8")


def frontmatter(text):
    return text.split("---", 2)[1].splitlines()


def collapsed(text):
    return " ".join(text.split())


def blocks(text):
    """Split markdown into whitespace-collapsed paragraphs and list items."""
    out, current = [], []
    for line in text.splitlines():
        if not line.strip() or LIST_ITEM.match(line):
            if current:
                out.append(collapsed(" ".join(current)))
            current = [line] if line.strip() else []
        else:
            current.append(line)
    if current:
        out.append(collapsed(" ".join(current)))
    return out


def blocks_naming(text, token):
    return [block for block in blocks(text) if token in block]


def level2_sections(text):
    """Map each `## ` heading to its body, by markdown level only."""
    parts = re.split(r"^## (.+)$", text, flags=re.M)
    return dict(zip(parts[1::2], parts[2::2]))


def bold_bullets(text):
    """Map `- **Label:**` bullet labels to their collapsed bullet text."""
    return {match.group(1): block for block in blocks(text)
            for match in [re.match(r"- \*\*([^*]+):\*\*", block)] if match}


class SkillDispatchContractsTest(unittest.TestCase):
    def assertDispatchAuthority(self, body, role_token, authority):
        found = [AUTHORITY.findall(block) for block in blocks_naming(body, role_token)]
        self.assertTrue(found, f"{role_token} is never dispatched")
        self.assertTrue(any(authority in values for values in found),
                        f"{role_token} is not dispatched with authority {authority!r}: {found}")

    def test_core_flows_share_flat_manual_sections(self):
        raw_manual = (RSRC_DIR / "lead-workflow-manual" / "lead-workflow-manual.md").read_text(encoding="utf-8")
        includes = raw_manual.split("includes:\n", 1)[1].split("variables:", 1)[0]
        self.assertEqual(includes.splitlines(), [
            "  - wsflow-on-invoke", "  - user-preferences", "  - wsflow-asking-and-discussion",
            "  - explanations", "  - spawning-helpers", "  - wsflow-tiers", "  - tier-table",
            "  - wsflow-lookups-and-artifacts", "  - guide-lookups", "  - notes-and-agenda",
            "  - alerts-and-peers", "  - wsflow-git-and-worktree", "  - native-spawn-binding",
            "  - ticket-section", "  - delegate-section", "  - run-section", "  - risk-rubric",
            "  - review-section",
        ])
        for name in ("ticket", "delegate", "run", "review"):
            source = (RSRC_DIR / f"lead-{name}" / f"lead-{name}.md").read_text(encoding="utf-8")
            expected = f"---\nkind: print\nincludes:\n  - {name}-section\n"
            if name == "run":
                expected += "  - risk-rubric\n"
            self.assertEqual(source, expected + "---\n")
        # The rubric nests under the run section, so it opens one level deeper.
        self.assertRegex((RSRC_DIR / "risk-rubric.md").read_text(encoding="utf-8"), r"\A### \S")

    def test_document_audit_preserves_dispatch_boundary(self):
        shim = (SKILLS_DIR / "lead-audit-doc" / "SKILL.md").read_text(encoding="utf-8")
        self.assertNotIn("allow_implicit_invocation: false", shim)
        for root in (SKILLS_DIR, RSRC_DIR):
            self.assertFalse((root / "lead-add-rule").exists())
        self.assertFalse((SKILLS_DIR / "fresh-read-doc-auditor").exists())

    def test_worker_selection_and_retry_use_tier_and_scale(self):
        classifier = (RSRC_DIR / "ticket-classifier" / "ticket-classifier.md").read_text(encoding="utf-8")
        self.assertIn("tier: medium | large | xlarge\nscale: bounded | large", classifier)
        lead = playbook_source("lead-run")
        rows = [[cell.strip() for cell in line.strip().split("|")[1:-1]]
                for line in lead.splitlines() if line.strip().startswith("|")]
        self.assertEqual(len(rows[0]), 3)
        self.assertIn("`next: retry`", rows[0][2])

        def workers(cell):
            return re.findall(r"`(ticket-worker[^`]*)`", cell)

        self.assertEqual([(row[0], workers(row[1]), workers(row[2])) for row in rows[2:]], [
            ("medium · bounded", ["ticket-worker"], ["ticket-worker:large", "ticket-worker-elevated"]),
            ("large · bounded", ["ticket-worker:large"], ["ticket-worker-elevated:xlarge"]),
            ("medium/large · large", ["ticket-worker-elevated"], ["ticket-worker-elevated:xlarge"]),
            ("xlarge · any", ["ticket-worker-elevated:xlarge"], []),
        ])
        self.assertIn("ticket-worker:design:<size>", lead)
        self.assertNotIn("tier_override", lead)

    def test_elevated_worker_delegates_implementation_with_routed_render(self):
        elevated = playbook_source("ticket-worker-elevated")
        for token in ("`delegate-implementer:<size>`", "`delegate-implementer:design:<size>`",
                      '{{.McpNamespace}}/playbook.render(name: "<playbook>"'):
            self.assertIn(token, elevated)
        self.assertNotIn("config.resolve_agent", elevated)
        self.assertNotIn('playbook: "delegate-implementer', elevated)

    def test_bounded_prose_dispatch_preserves_write_and_return_boundaries(self):
        for name, token in (
            ("lead-workflow-manual", "`prose-writer[:<size>]`"),
            ("lead-delegate", "`prose-writer[:<size>]`"),
            ("ticket-worker", "`prose-writer:<size>`"),
            ("ticket-worker-elevated", "`prose-writer:<size>`"),
            ("ship-handler", "`prose-writer:<size>`"),
        ):
            with self.subTest(name=name):
                self.assertDispatchAuthority(playbook_source(name), token, "workdir-write")
        # Every field of the lead's task block is an input the handler reads.
        task_block = playbook_source("lead-ship").split("```text", 1)[1].split("```", 1)[0]
        fields = re.findall(r"([A-Z][A-Za-z ]*?): <", task_block)
        self.assertTrue(fields)
        handler = playbook_source("ship-handler")
        for field in fields:
            with self.subTest(field=field):
                self.assertIn(f"`{field}:`", handler)
        head = frontmatter(handler)
        for field in ("delegates: true", "role: sublead", "  - delegate-report"):
            self.assertIn(field, head)

    def test_lead_ship_renders_and_continues_release_sublead(self):
        ship = collapsed(playbook_source("lead-ship"))
        for token in ('{{.McpNamespace}}/playbook.render(name: "ship-handler"',
                      "system_prompt_path: <rendered-path>", "{{.McpNamespace}}/mailbox.send",
                      "root_override", "worktree", "Resume:", "resume:"):
            self.assertIn(token, ship)
        self.assertNotIn('agent.spawn_playbook(playbook: "ship-handler"', ship)
        approval = "Approved: <release-head SHA>; scope: <publish sequence>"
        self.assertIn(approval, ship)
        self.assertIn(approval, collapsed(playbook_source("ship-handler")))

    def test_ship_config_keeps_optional_lifecycle_sections_and_step_ownership(self):
        config = playbook_source("ship-config")
        handler = playbook_source("ship-handler")
        for body in (config, handler, playbook_source("lead-ship")):
            self.assertIn("`**Lead:**`", body)
        # Every config section or step label the handler consumes exists in the template.
        template = config.split("```markdown", 1)[1].split("```", 1)[0]
        keys = set(re.findall(r"^## (.+)$", template, re.M))
        keys |= set(re.findall(r"^(?:- )?([A-Z][\w -]*?):\s", template, re.M))
        inputs = blocks_naming(handler, "`Config:`")
        self.assertEqual(len(inputs), 1)
        consumed = set(re.findall(r"`([^`]+)`", inputs[0])) - {"Config:"}
        self.assertTrue(consumed)
        self.assertEqual(consumed - keys, set())

    def test_command_delegation_routes_before_hand_edits_with_write_authority(self):
        lead = playbook_source("lead-delegate")
        for token in ("`ops-runner[:<size>]`", "`delegate-implementer[:design]:<size>`"):
            with self.subTest(token=token):
                self.assertDispatchAuthority(lead, token, "workdir-write")
        self.assertDispatchAuthority(playbook_source("lead-workflow-manual"),
                                     "`ops-runner[:<size>]`", "workdir-write")

    def test_hosted_playbook_dispatch_is_discovery_guarded(self):
        stems = (
            "lead-audit-doc", "lead-coauthor-paged-document", "lead-delegate", "lead-mockup", "lead-review",
            "lead-run", "lead-ticket", "review-handler", "ticket-handler",
        )
        for stem in stems:
            with self.subTest(stem=stem):
                # Core sections share the manual's hosted dispatch idiom.
                body = playbook_source("lead-workflow-manual" if stem in CORE_SECTIONS else stem)
                hosted = body.split("<!-- ws:hosted-only:start -->", 1)[1]
                hosted, explicit = hosted.split("<!-- ws:hosted-only:end -->", 1)
                self.assertIn("{{.McpNamespace}}/agent.spawn_playbook(", hosted)
                self.assertIn("{{.McpNamespace}}/playbook.render", explicit)
                self.assertNotIn('playbook: "delegate-implementer', hosted)

    def test_every_explore_hosted_block_is_discovery_guarded(self):
        for rel in ("code-reviewer.md",):
            with self.subTest(path=rel):
                body = (RSRC_DIR / rel).read_text(encoding="utf-8")
                hosted = HOSTED_BLOCK.findall(body)
                self.assertTrue(hosted)
                self.assertEqual(body.count("ws:hosted-only:start"), len(hosted))
                for block in hosted:
                    self.assertIn("{{.McpNamespace}}/agent.spawn_playbook(", block)
                # Stripped prose must not open a clause with a stray separator.
                self.assertNotRegex(HOSTED_BLOCK.sub("", body), r"\n\s*[;,.]")

    def test_hosted_lead_run_delegates_queue_preparation_inline(self):
        lead = playbook_source("lead-run")
        for role, authority in {
            "`ticket-selector`": "read-only",
            "`ticket-handler`": "workdir-write",
            "`ticket-classifier`": "read-only",
        }.items():
            with self.subTest(role=role):
                self.assertDispatchAuthority(lead, role, authority)
        # Missing Route Facts ground via the handler's populate-facts operation.
        populate = [block for block in blocks_naming(lead, "`populate-facts`") if "`ticket-handler`" in block]
        self.assertTrue(populate)
        self.assertTrue(any('authority: "workdir-write"' in block for block in populate))
        self.assertNotIn("ticket-fact-populator", lead)

    def test_ticket_handler_unification_preserves_safety_contracts(self):
        alias = playbook_source("ticket-fact-populator")
        handler = playbook_source("ticket-handler")
        # The alias leaf runs the handler body inline: it reads, never spawns.
        for field in ("kind: render", "delegates: false", "role: delegate"):
            self.assertIn(field, frontmatter(alias))
        for token in ('{{.McpNamespace}}/playbook.read(name: "ticket-handler"', "`populate-facts`",
                      "{{.McpNamespace}}/git.commit", "expected_branch"):
            with self.subTest(alias=token):
                self.assertIn(token, alias)
        for banned in ("agent.spawn", "{{.SpawnIdiom}}"):
            self.assertNotIn(banned, alias)
        self.assertIn("`ticket-fact-populator`", handler)
        for token in ("`status: decisions | done | blocked`", "`tickets:`", "`items:`",
                      "`auto_confirmed:`", "`settled:`", "`commit:`", "`blocker:`", "`omitted:`",
                      "edited:", "corrections:", "decision_gaps:", "unverified:",
                      "prior_contradictions:", "relations:", "Evidence:"):
            with self.subTest(report_token=token):
                self.assertIn(token, handler)
        for token in ("sage-review-design: skipped", "{{.McpNamespace}}/tickets.sage_stamp",
                      'stage: "completeness"', 'stage: "combined"',
                      "`ticket-reviewer-design`", "`ticket-reviewer-completeness`"):
            with self.subTest(stamp_token=token):
                self.assertIn(token, handler)

    def test_inline_implementer_dispatch_and_report_uses_size(self):
        lead = playbook_source("lead-delegate")
        self.assertIn("`delegate-report:<size>`", lead)
        self.assertNotIn("plan_stem", lead)
        self.assertNotIn("plan-path", lead)

    def test_live_prototype_dispatches_inline_implementer(self):
        mockup = playbook_source("lead-mockup")
        token = "`delegate-implementer:design[:<size>]`"
        self.assertDispatchAuthority(mockup, token, "workdir-write")
        self.assertTrue(any("`worktree: <same acquired path>`" in block
                            for block in blocks_naming(mockup, token)))
        self.assertNotIn("plan-path", mockup)

    def test_implementation_playbooks_share_verification_tempo(self):
        # The implementation playbook's verification bullets are mirrored in
        # the delegate implementer, label for label and word for word.
        impl = (RSRC_DIR / "impl-playbook.md").read_text(encoding="utf-8")
        shared = bold_bullets(next(iter(level2_sections(impl).values())))
        self.assertTrue(shared)
        implementer = bold_bullets(playbook_source("delegate-implementer"))
        for label, bullet in shared.items():
            with self.subTest(label=label):
                self.assertEqual(implementer.get(label), bullet)

    def test_inline_implementer_retains_review_contract_and_optional_plan(self):
        implementer = playbook_source("delegate-implementer")
        self.assertIn("`## AI Context`", implementer)
        self.assertIn("`plan-path:`", implementer)

    def test_range_routing_table_reviewer_sets(self):
        # Read the shipped table, rather than duplicating the classifier in Python.
        handler = playbook_source("review-handler")
        lenses = {f"code-review-{name}:large" for name in ("correctness", "fit", "test", "performance")}
        integration = "code-review-integration:large"
        self.assertEqual(set(re.findall(r"`(code-review-[a-z]+:large)`", handler)), lenses | {integration})
        rows = [[cell.strip() for cell in line.strip().split("|")[1:-1]]
                for line in handler.splitlines() if line.startswith("| ")]
        self.assertEqual(len(rows[0]), 4)
        fixed_routed = set()
        saw_router_row = False
        for row in rows[1:]:
            with self.subTest(row=row[0]):
                named = re.findall(r"`(code-review-[a-z]+:large)`", row[2])
                self.assertLessEqual(set(named), {integration})
                if row[3].startswith("routed"):
                    saw_router_row = True
                    self.assertIn("router-selected", row[1])
                    self.assertIn("`suite-only`", row[1])
                    continue
                code = 0 if row[1].startswith("none") else int(re.match(r"(\d+) `:large`", row[1]).group(1))
                self.assertIn(code, (0, len(lenses)))
                if row[0].startswith("Mandatory full"):
                    self.assertEqual(code, len(lenses))
                self.assertEqual(int(row[3]), code + len(named))
                fixed_routed.add(int(row[3]))
        self.assertEqual(fixed_routed, {0, len(lenses), len(lenses) + 1})
        self.assertTrue(saw_router_row, "range coverage table must include a review-router-triaged row")

    def test_review_router_and_tuning_guide_structural_contracts(self):
        router = playbook_source("review-router")
        head = frontmatter(router)
        for field in (
            "kind: render",
            "delegates: false",
            "role: delegate",
            "tier: small",
            "tier-role: review-router",
            "tier-parent: triage:*",
            "  - ReviewRules",
        ):
            with self.subTest(router_frontmatter=field):
                self.assertIn(field, head)
        for token in (
            "{{.ReviewRules}}",
            "{{.McpNamespace}}/review.receipt",
            'verdict: "routed_skip"',
            "decision:",
            "lenses:",
            "tier:",
            "matched_rules:",
            "rationale:",
            "escalate:",
            "omitted:",
        ):
            with self.subTest(router_token=token):
                self.assertIn(token, router)
        guide = (RSRC_DIR / "wsflow-guide-config-tuning.md").read_text(encoding="utf-8")
        self.assertNotIn("{{.", guide)
        for token in (
            "review.rules.<slot>",
            "default_posture",
            "high_risk",
            "lenses",
            "sage",
            "sweep",
            "preference.<slot>",
            "review.watermark_merges",
            "review.watermark_lines",
            "review.watermark_mode",
            ".ws-workflow/config.json",
            "ai-docs/_review.local.md",
        ):
            with self.subTest(guide_token=token):
                self.assertIn(token, guide)

    def test_range_classification_matrix_guards(self):
        handler = collapsed(playbook_source("review-handler"))
        for token in ("Mandatory full: yes", "`Pre-Review:`", "`exclude:`",
                      '%(trailers:key=Pre-Review,valueonly=true)',
                      "git rev-list --first-parent <base>..<head>",
                      "git diff --name-status -M <U>^1 <U>",
                      "git merge-base --all M^1 M^2"):
            with self.subTest(token=token):
                self.assertIn(token, handler)

    def test_integration_inputs_cover_both_parent_sides_before_base(self):
        integration = playbook_source("code-review-integration")
        for token in ("M^k..M", "B..M^1", "B..M^2", "git merge-base --all M^1 M^2",
                      "`## AI Context`", "`## Ticket Updates`"):
            with self.subTest(token=token):
                self.assertIn(token, integration)

    def test_merge_callers_only_receipt_completed_coverage(self):
        for name, modes in (("lead-run", "full | lite | skip"),
                            ("lead-delegate", "full | lite | skip"),
                            ("lead-review", "full | lite")):
            body = playbook_source(name)
            receipt = [line for line in body.splitlines() if "pre_review:" in line]
            with self.subTest(caller=name):
                self.assertEqual(len(receipt), 1)
                self.assertIn("git.merge", receipt[0])
                self.assertIn(f"`pre_review: {modes}`", receipt[0])
                if name == "lead-review":
                    for token in ("`clear`", "`<repair-base>..<fix-head>`"):
                        self.assertIn(token, receipt[0])
                else:
                    self.assertIn("`review-scope`", receipt[0])

    def test_range_suite_reads_head_policy_and_dispatches_parallel_runner(self):
        handler = collapsed(playbook_source("review-handler"))
        for token in ("`full-suite:`", "`### Review Policy`",
                      "`git show <pinned head>:AGENTS.md`", "`suite: none`"):
            with self.subTest(token=token):
                self.assertIn(token, handler)
        calls = {playbook: AUTHORITY.findall(args)
                 for block in HOSTED_BLOCK.findall(handler)
                 for playbook, args in SPAWN_PLAYBOOK_CALL.findall(block)}
        self.assertEqual(calls.get("ops-runner"), ["workdir-write"])
        self.assertEqual(calls.get("<wrapper>"), ["read-only"])

    def test_range_suite_proves_sha_and_records_not_run(self):
        handler = playbook_source("review-handler")
        self.assertIn("`git rev-parse HEAD`", handler)
        self.assertIn("`not-run`", handler)

    def test_range_suite_caller_precondition_and_relay(self):
        lead = collapsed(playbook_source("lead-review"))
        for token in ("`full-suite:`", "`git rev-parse HEAD`", "`not-run`", "`suite:`"):
            with self.subTest(token=token):
                self.assertIn(token, lead)
        # The head's AGENTS.md is the only suite source: no task-block field or
        # review-config key may override it.
        task_block = playbook_source("lead-review").split("```text", 1)[1].split("```", 1)[0]
        self.assertNotIn("suite", task_block.lower())
        self.assertNotIn("full-suite", playbook_source("review-config"))

    def test_lead_shims_wrap_their_own_playbook_read_in_a_preload_block(self):
        # The bundle contract pins which skills carry a block naming their own
        # playbook; the block must also wrap that playbook's read so expansion
        # replaces the read rather than leaving a stray model call.
        offenders = []
        for path in sorted(SKILLS_DIR.glob("*/SKILL.md")):
            text = path.read_text(encoding="utf-8")
            for name, block in re.findall(r'<ws-preload playbook="([^"]+)">(.*?)</ws-preload>', text, re.S):
                if f'wsflow/playbook.read(name: "{name}"' not in block:
                    offenders.append(f"{path.parent.name}: the block does not wrap its own playbook read")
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

    def test_ticket_workers_declare_worker_role(self):
        for name in ("ticket-worker", "ticket-worker-elevated"):
            self.assertIn("role: worker", frontmatter(playbook_source(name)))


if __name__ == "__main__":
    unittest.main()
