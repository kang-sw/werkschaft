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
    "lead-use-mailbox",
    "lead-coauthor-paged-document",
    "lead-workflow-manual",
    "lead-check-blockers",
    "lead-proceed",
}

# Retired names stay absent from canonical skills and playbooks. The retained
# lead-proceed compatibility alias is checked by the wsflow bundle contract.
RETIRED_SKILL_NAMES = (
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


class SkillDispatchContractsTest(unittest.TestCase):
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
        lead = (RSRC_DIR / "lead-run" / "lead-run.md").read_text(encoding="utf-8")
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
        self.assertIn("once per ticket run across all retries", lead)
        self.assertIn("`ticket-worker:design:<size>`", lead)
        self.assertNotIn("tier_override", lead)
        rubric = (RSRC_DIR / "risk-rubric.md").read_text(encoding="utf-8")
        for anchor in ("Scale (independent of tier)", "2+ remaining phases",
                       "without a `### Result`", "multiple independently verifiable seams",
                       "one direct worker context"):
            self.assertIn(anchor, rubric)

    def test_elevated_worker_delegates_implementation_with_routed_render(self):
        elevated = (RSRC_DIR / "ticket-worker-elevated" / "ticket-worker-elevated.md").read_text(encoding="utf-8")
        normalized = " ".join(elevated.split())
        for anchor in ("Direct edits are limited", "interface/type", "integration fixes",
                       "one at a time", "never in parallel", "shared branch",
                       "delegate-implementer:<size>", "delegate-implementer:design:<size>",
                       "returned path, tier, and bindings", "large` leaf"):
            self.assertIn(anchor, normalized)
        self.assertNotIn("Multi-file implementation", elevated)
        for banned in ("config.resolve_agent", "hard core", "runs direct", "work stays with you"):
            self.assertNotIn(banned, elevated)
        lead = (RSRC_DIR / "lead-delegate" / "lead-delegate.md").read_text(encoding="utf-8")
        mutation = lead.split("- Hand edits of source, tests, mechanical docs, or configuration", 1)[1].split("- Anything else", 1)[0]
        for anchor in ("delegate-implementer:<size>", "delegate-implementer:design:<size>", "`recommended-tier:` passed as returned",
                       "`recommended-model:` / `recommended-reasoning-effort:`"):
            self.assertIn(anchor, mutation)

    def test_mockup_reports_without_ticket_lifecycle_or_commit(self):
        body = (RSRC_DIR / "mockup-writer" / "mockup-writer.md").read_text(encoding="utf-8")
        head, text = body.split("---", 2)[1:]
        self.assertIn("  - delegate-report", head)
        self.assertNotIn("worker-stop-protocol", head)
        for contract in ("uncommitted", "lead commits", "`result:`", "entry path",
                         "verification commands/results", "`ask-user`"):
            self.assertIn(contract, text)

    def test_bounded_prose_dispatch_preserves_write_and_return_boundaries(self):
        def body(name):
            return (RSRC_DIR / name / f"{name}.md").read_text(encoding="utf-8")

        contracts = {
            "lead-workflow-manual": (
                "`prose-writer[:<size>]` via the same bundled launch and write authority",
                "Keep code, tests, and mechanical edits on implementation playbooks.",
            ),
            "lead-delegate": (
                "`prose-writer[:<size>]` via the manual's",
                "bundled launch with write authority. Split mixed code-and-prose tasks:",
                "code first (`delegate-implementer`), then prose against the landed change.",
            ),
            "ticket-worker": (
                "and spawn `prose-writer:<size>` by {{.SpawnIdiom}} with write access",
                "code, tests, integration, verification, commit, and `### Result` with you.",
                "Never send mixed code-and-prose work to `prose-writer`.",
            ),
            "ticket-worker-elevated": (
                "`prose-writer:<size>` (split mixed code-and-prose work into separate code",
                "and prose leaves; never assign a code phase to `prose-writer`). Spawn by",
            ),
            "lead-ship": (
                "Resolves: <follow-up ids> | none. Lead steps: <step names> | none.",
                'there, run `prose-writer` in the release checkout (`authority: "workdir-write"`)',
                "and return the result to resume the handler.",
            ),
        }
        for name, phrases in contracts.items():
            for phrase in phrases:
                with self.subTest(name=name, phrase=phrase):
                    self.assertIn(phrase, body(name))
        ship = body("lead-ship")
        self.assertLess(ship.index("Lead steps: <step names> | none."),
                        ship.index("and return the result to resume the handler."))
        self.assertNotIn("Lead steps", body("ship-handler"))
        self.assertIn("delegates: false", body("ship-handler").split("---", 2)[1])

    def test_command_delegation_routes_before_hand_edits_with_write_authority(self):
        lead = (RSRC_DIR / "lead-delegate" / "lead-delegate.md").read_text(encoding="utf-8")
        commands, edits = lead.split("- Command execution", 1)[1].split("- Hand edits", 1)
        self.assertIn('playbook: "ops-runner[:<size>]"', commands)
        self.assertIn('name: "ops-runner[:<size>]"', commands)
        self.assertEqual(commands.count('authority: "workdir-write"'), 2)
        self.assertIn("host's write-capable permissions", commands)
        self.assertIn("non-force pushing command-produced output", commands)
        self.assertNotIn("delegate-implementer", commands)
        self.assertIn("delegate-implementer:<size>", edits)

    def test_hosted_playbook_dispatch_is_discovery_guarded(self):
        stems = (
            "lead-audit-doc", "lead-delegate", "lead-mockup", "lead-review",
            "lead-run", "lead-ship", "lead-ticket", "review-handler", "ticket-handler",
        )
        paths = [RSRC_DIR / stem / f"{stem}.md" for stem in stems]
        paths.append(RSRC_DIR / "worker-stop-protocol.md")
        for path in paths:
            with self.subTest(path=path.name):
                body = path.read_text(encoding="utf-8")
                hosted = body.split("<!-- ws:hosted-only:start -->", 1)[1]
                hosted, explicit = hosted.split("<!-- ws:hosted-only:end -->", 1)
                self.assertIn("current discovery advertises", hosted)
                self.assertIn("{{.McpNamespace}}/agent.spawn_playbook(", hosted)
                self.assertRegex(hosted, r"capability\s+miss")
                self.assertIn("{{.McpNamespace}}/playbook.render", explicit)
                self.assertNotIn('playbook: "delegate-implementer', hosted)

    def test_every_explore_hosted_block_is_discovery_guarded(self):
        for rel in ("worker-stop-protocol.md", "code-reviewer.md",
                    "delegate-implementer/delegate-implementer.md"):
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
        lead = (RSRC_DIR / "lead-run" / "lead-run.md").read_text(encoding="utf-8")
        blocks = re.findall(r"<!-- ws:hosted-only:start -->(.*?)<!-- ws:hosted-only:end -->", lead, re.S)
        for stem, authority in {
            "ticket-selector": "read-only",
            "ticket-fact-populator": "workdir-write",
            "ticket-classifier": "read-only",
        }.items():
            with self.subTest(stem=stem):
                block, = [block for block in blocks if f'agent.spawn_playbook(playbook: "{stem}"' in block]
                self.assertIn("current discovery advertises", block)
                self.assertIn(f'authority: "{authority}"', block)
                self.assertIn("capability miss", block)

    def test_explicit_plan_flows_keep_render_and_report_uses_size(self):
        lead = (RSRC_DIR / "lead-delegate" / "lead-delegate.md").read_text(encoding="utf-8")
        self.assertIn("context: {plan_stem:", lead)
        self.assertIn("write the brief into that file\n  before spawning", lead)
        self.assertIn('playbook: "delegate-report:<size>"', lead)
        self.assertIn('playbook.render(name: "delegate-report:<size>"', lead)
        elevated = (RSRC_DIR / "ticket-worker-elevated" / "ticket-worker-elevated.md").read_text(encoding="utf-8")
        self.assertIn('playbook.render(name: "delegate-implementer:<size>"', elevated)
        self.assertNotIn('playbook: "delegate-implementer', elevated)

    def test_lead_skill_surface_is_collapsed(self):
        actual = {path.name for path in SKILLS_DIR.iterdir() if path.is_dir()}
        self.assertEqual(actual, EXPECTED_LEAD_SKILLS)

    def test_lead_shims_wrap_their_own_playbook_read_in_a_preload_block(self):
        # The Claude mod replaces a `<ws-preload playbook="...">` block with the
        # playbook body only when the attribute names the skill being expanded,
        # so a block naming another playbook would silently stay a model read.
        # lead-revive is inline and lead-proceed aliases lead-run, so neither
        # has an own-playbook block. lead-use-mailbox
        # has one like every other shim: the mod replaces the key in its
        # key-specific wait command with a placeholder before inlining it.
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
