import hashlib
import importlib.util
import json
import re
import unittest
from pathlib import Path


PLUGIN_DIR = Path(__file__).resolve().parents[1]
SKILLS_DIR = PLUGIN_DIR / "skills"
RSRC_DIR = PLUGIN_DIR / "rsrc"


EXPECTED_SKILLS = {
    "lead-audit-doc",
    "lead-coauthor-paged-document",
    "lead-bootstrap",
    "lead-mockup",
    "lead-proceed",
    "lead-review",
    "lead-run",
    "lead-ship",
    "lead-tune",
    "lead-workflow-manual",
    "lead-ticket",
    "lead-delegate",
    "lead-revive",
}

# Backward-compatible skill aliases mapped to their canonical playbooks.
WSFLOW_ALIAS_TARGET = {"lead-proceed": "lead-run"}

EXPECTED_INLINE_SKILLS = {
    "lead-revive",
}
# Inline skills and aliases carry no own-playbook preload block.
EXPECTED_PRELOAD_EXCLUDED: set = set()

FORBIDDEN_PATTERNS = {
    "retired add-rule skill": re.compile(r"\blead-add-rule\b"),
    "retired discuss skill": re.compile(r"\blead-discuss\b"),
    "retired posture skill": re.compile(r"\blead-prefer-subagent\b"),
    "full ws MCP notation": re.compile(r"\bws/"),
    "full ws skill namespace": re.compile(r"\bws:"),
    "full ws dotted namespace": re.compile(r"\bws\."),
    "full ws query tool": re.compile(r"\bsubquery\b"),
    "full ws agent dotted tool": re.compile(r"\bagents\."),
    "excluded write-code skill": re.compile(r"\blead-write-code\b"),
    "excluded write-skeleton skill": re.compile(r"\blead-write-skeleton\b"),
    "retired sprint skill": re.compile(r"\blead-sprint\b"),
    "retired salvage skill": re.compile(r"\blead-salvage\b"),
    "retired drain skill": re.compile(r"\blead-drain-ready-queue\b"),
    "retired fan-out skill": re.compile(r"\blead-goal-fan-out-step\b"),
    "retired proceed skill": re.compile(r"\blead-proceed\b"),
    "retired implement skill": re.compile(r"\blead-implement\b"),
    "retired verify-discussion skill": re.compile(r"\blead-verify-discussion\b"),
    "retired write-ticket skill": re.compile(r"\blead-write-ticket\b"),
    "excluded authoring skill": re.compile(r"\blead-skill-authoring\b"),
}

# Fresh bootstrap removes scaffold-only comments and retains the migration tag.
_MIGRATION_SETUP_BLOCK = re.compile(r"<!-- MIGRATION:.*?-->\n*", re.DOTALL)
_MIGRATION_CHECKLIST_BLOCK = re.compile(r"<!-- MIGRATION CHECKLIST.*?-->\n*", re.DOTALL)


def _emit_fresh_body(raw_template_text: str) -> str:
    text = _MIGRATION_SETUP_BLOCK.sub("", raw_template_text)
    text = _MIGRATION_CHECKLIST_BLOCK.sub("", text)
    return text


def _declared_modes(text: str) -> list:
    # Block-list `modes:` from the YAML frontmatter (the only supported
    # shape); an untagged playbook declares no modes and is wsflow-only.
    lines = text.splitlines()
    if not lines or lines[0].strip() != "---":
        return []
    modes = []
    in_modes = False
    for line in lines[1:]:
        if line.strip() == "---":
            break
        if re.match(r"^modes:\s*$", line):
            in_modes = True
            continue
        if in_modes:
            item = re.match(r"^\s+-\s+(\S+)\s*$", line)
            if item:
                modes.append(item.group(1))
                continue
            in_modes = False
    return modes


class WsflowSkillBundleTest(unittest.TestCase):
    def test_shipped_skill_inventory_is_curated(self):
        actual = {path.name for path in SKILLS_DIR.iterdir() if path.is_dir()}
        self.assertEqual(actual, EXPECTED_SKILLS)

    def test_skill_inventory_has_canonical_playbooks_or_declared_exceptions(self):
        for skill in sorted(EXPECTED_SKILLS):
            target = WSFLOW_ALIAS_TARGET.get(skill, skill)
            playbook = RSRC_DIR / target / f"{target}.md"
            with self.subTest(skill=skill):
                if skill in EXPECTED_INLINE_SKILLS:
                    self.assertFalse(playbook.exists(), "inline recovery must not need a playbook")
                else:
                    self.assertTrue(playbook.is_file(), target)

    def test_skill_files_do_not_reference_full_ws_agent_surface(self):
        offenders = []
        for path in sorted(SKILLS_DIR.rglob("*")):
            if not path.is_file():
                continue
            # A compatibility alias legitimately names itself; its own directory
            # is exempt from the guard for its own retired name (and only that
            # guard) so the tombstone carve-out does not trip the full-ws sweep.
            # Every other forbidden pattern still applies to it.
            skill_dir = path.relative_to(SKILLS_DIR).parts[0]
            exempt = (
                {f"retired {skill_dir.removeprefix('lead-')} skill"}
                if skill_dir in WSFLOW_ALIAS_TARGET
                else set()
            )
            text = path.read_text(encoding="utf-8")
            for label, pattern in FORBIDDEN_PATTERNS.items():
                if label in exempt:
                    continue
                if pattern.search(text):
                    offenders.append(f"{path.relative_to(PLUGIN_DIR)}: {label}")
        self.assertEqual(offenders, [])

    def test_skill_files_load(self):
        for skill in sorted(EXPECTED_SKILLS):
            text = (SKILLS_DIR / skill / "SKILL.md").read_text(encoding="utf-8")
            self.assertTrue(text.strip(), skill)

    def test_file_editor_and_shared_modes_pin(self):
        # file-editor is the bounded general file-edit worker: delegate
        # role (so direct renders mint a child key), delegates off, small
        # under implement:*. The exact vanilla-tagged set is the 9
        # user-facing shared playbooks plus the 3 internal kinds; every
        # other base playbook stays untagged (wsflow-only by default).
        editor = (RSRC_DIR / "file-editor" / "file-editor.md").read_text(encoding="utf-8")
        for needle in (
            "role: delegate",
            "delegates: false",
            "tier: small",
            "tier-role: file-editor",
            "tier-parent: implement:*",
        ):
            self.assertIn(needle, editor)
        self.assertEqual(_declared_modes(editor), ["vanilla", "wsflow"])

        vanilla = set()
        tier_roles = 0
        for playbook in sorted(RSRC_DIR.glob("*/*.md")):
            if playbook.stem != playbook.parent.name:
                continue
            text = playbook.read_text(encoding="utf-8")
            modes = _declared_modes(text)
            if "vanilla" in modes:
                vanilla.add(playbook.parent.name)
                self.assertEqual(modes, ["vanilla", "wsflow"], playbook.parent.name)
            if re.search(r"^tier-role:", text, re.MULTILINE):
                tier_roles += 1
        self.assertEqual(
            vanilla,
            {
                "explore",
                "file-editor",
                "mockup-writer",
                "ops-runner",
                "prose-writer",
                "web-research",
                "whiteboard-executor",
                "whiteboard-explore",
                "wsflow-guide",
                "compaction-summary",
                "worker-supervisor-alert",
                "worker-supervisor-triage",
            },
        )
        self.assertEqual(tier_roles, 35)

    def test_preload_blocks_name_their_own_playbook(self):
        # The Claude mod expands a block only when its playbook attribute names
        # the skill being expanded, so a block naming another playbook would
        # silently stay a model read. Excluded skills (none today), the inline
        # revive, and the aliases carry no block at all.
        no_block = EXPECTED_PRELOAD_EXCLUDED | EXPECTED_INLINE_SKILLS | set(WSFLOW_ALIAS_TARGET)
        offenders = []
        for skill in sorted(EXPECTED_SKILLS):
            text = (SKILLS_DIR / skill / "SKILL.md").read_text(encoding="utf-8")
            names = re.findall(r'<ws-preload playbook="([^"]+)">', text)
            expected = [] if skill in no_block else [skill]
            if names != expected or text.count("</ws-preload>") != len(expected):
                offenders.append(f"{skill}: blocks {names}, expected {expected}")
        self.assertEqual(offenders, [])

    def test_preload_shim_headings_sit_inside_their_blocks(self):
        # Expansion replaces the shim heading with the playbook heading.
        offenders = []
        for path in sorted(SKILLS_DIR.glob("*/SKILL.md")):
            text = path.read_text(encoding="utf-8")
            block = re.search(r'<ws-preload playbook="([^"]+)">\n(# [^\n]+)\n', text)
            if "<ws-preload" not in text:
                continue
            label = f"{PLUGIN_DIR.name}/{path.parent.name}"
            body = re.sub(r"\A---\n.*?\n---\n\n", "", text, flags=re.DOTALL)
            if block is None or not body.startswith("<ws-preload "):
                offenders.append(f"{label}: the heading does not open the block")
                continue
            playbook = RSRC_DIR / block.group(1) / f"{block.group(1)}.md"
            source = playbook.read_text(encoding="utf-8")
            core = {"lead-ticket", "lead-delegate", "lead-run", "lead-review"}
            if block.group(1) in core:
                section = f"{block.group(1)[5:]}-section"
                self.assertIn(f"  - {section}\n", source)
                source = (RSRC_DIR / f"{section}.md").read_text(encoding="utf-8")
                heading = re.search(r"^## ([^\n]+) \(\{\{\.SkillNamespace\}\}:lead-[^)]+\)$", source, re.M)
                if heading is not None and "# " + heading.group(1) == block.group(2):
                    continue
            else:
                heading = re.search(r"^# .+$", source, re.M)
            if heading is None or heading.group(0) != block.group(2):
                offenders.append(f"{label}: {block.group(2)!r} differs from the playbook heading")
        self.assertEqual(offenders, [])

    def test_skill_shims_point_to_canonical_playbooks(self):
        # Aliases target a different canonical stem, checked separately below.
        missing = []
        for skill in sorted(EXPECTED_SKILLS - EXPECTED_INLINE_SKILLS - set(WSFLOW_ALIAS_TARGET)):
            subdir_playbook = RSRC_DIR / skill / f"{skill}.md"
            flat_playbook = RSRC_DIR / f"{skill}.md"
            if not subdir_playbook.exists() and not flat_playbook.exists():
                missing.append(skill)
        self.assertEqual(missing, [])

    def test_compatibility_aliases_route_to_target(self):
        offenders = []
        for alias, target in sorted(WSFLOW_ALIAS_TARGET.items()):
            path = SKILLS_DIR / alias / "SKILL.md"
            text = path.read_text(encoding="utf-8")
            description = re.search(r"^description: (.+)$", text, re.M)
            self.assertIsNotNone(description, alias)
            self.assertIn(alias, description.group(1))
            self.assertIn(target, description.group(1))
            self.assertFalse((RSRC_DIR / alias).exists(), "aliases must not fork playbook bodies")
            subdir_playbook = RSRC_DIR / target / f"{target}.md"
            flat_playbook = RSRC_DIR / f"{target}.md"
            if not subdir_playbook.exists() and not flat_playbook.exists():
                offenders.append(f"{path.relative_to(PLUGIN_DIR)}: target playbook {target} missing")
                continue
            if f'wsflow/playbook.read(name: "{target}"' not in text:
                offenders.append(f"{path.relative_to(PLUGIN_DIR)}: target playbook read missing")
        self.assertEqual(offenders, [])

    def test_wsflow_escalated_retired(self):
        self.assertFalse((RSRC_DIR / "ticket-worker-escalated").exists())

    def test_inline_revive_restores_primitives_without_a_playbook_read(self):
        text = (SKILLS_DIR / "lead-revive" / "SKILL.md").read_text(encoding="utf-8")
        self.assertIn("wsflow/workflow_manual(session_key: <recovered key>)", text)
        self.assertIn('session_key: "obsidian-latch"', text)
        self.assertNotIn("playbook.read", text)

    def test_bootstrap_scaffold_retains_complete_ordered_migration_lineage(self):
        raw = (SKILLS_DIR / "lead-bootstrap" / "AGENTS.template.md").read_text(encoding="utf-8")
        emitted = _emit_fresh_body(raw)
        tags = re.findall(r"<!-- Template Version: v(\d+) -->", emitted)
        self.assertEqual(len(tags), 1)
        versions = [int(version) for version in re.findall(r"^- v(\d+):", raw, re.M)]
        self.assertEqual(versions, list(range(1, int(tags[0]) + 1)))
        self.assertIn("<!-- MIGRATION:", raw)
        self.assertIn("<!-- MIGRATION CHECKLIST", raw)
        self.assertNotIn("<!-- MIGRATION", emitted)
        self.assertNotRegex(emitted, r"\bws(?:flow)?[/:]")
        self.assertIn("## Project Orientation", emitted)
        self.assertIn("### Binding Anchor", emitted)
        self.assertIn("ai-docs/WORKFLOW.md", emitted)
        workflow = (SKILLS_DIR / "lead-bootstrap" / "WORKFLOW.md").read_text(encoding="utf-8")
        self.assertIn("## Tickets", workflow)
        self.assertIn("## Execution Model", workflow)

    def test_fresh_bootstrap_removes_only_migration_scaffold_comments(self):
        raw = ("# Project\n<!-- MIGRATION: setup -->\n"
               "<!-- Keep this rule -->\nBody\n"
               "<!-- MIGRATION CHECKLIST\n- v0001: migrate\n-->\n"
               "<!-- Template Version: v0001 -->\n")
        self.assertEqual(
            _emit_fresh_body(raw),
            "# Project\n<!-- Keep this rule -->\nBody\n<!-- Template Version: v0001 -->\n",
        )

    def test_desktop_staging_generates_skills_manifest_without_a_source_manifest(self):
        # Desktop assembly owns this generated inventory; the canonical tree
        # carries curated skills and templates without a tracked manifest.
        self.assertFalse((SKILLS_DIR / "manifest.json").exists())
        script = PLUGIN_DIR.parent / "agents-plugin-tool" / "desktop" / "scripts" / "stage-workflow-package.py"
        spec = importlib.util.spec_from_file_location("workflow_package_stage", script)
        stage = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(stage)
        files = stage.package_files(PLUGIN_DIR)
        manifest = json.loads(files["skills/manifest.json"])
        expected = {
            path.relative_to(SKILLS_DIR).as_posix(): hashlib.sha256(
                path.read_bytes().replace(b"\r\n", b"\n")
            ).hexdigest()
            for path in SKILLS_DIR.rglob("*") if path.is_file()
        }
        self.assertEqual(manifest, {"schema_version": 1, "files": expected})
        self.assertIn("lead-bootstrap/AGENTS.template.md", manifest["files"])
        self.assertIn("lead-bootstrap/WORKFLOW.md", manifest["files"])


if __name__ == "__main__":
    unittest.main()
