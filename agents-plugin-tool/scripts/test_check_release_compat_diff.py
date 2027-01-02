import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SCRIPT_PATH = Path(__file__).resolve().parent / "check-release-compat-diff.py"


def run_git(repo: Path, *args: str) -> str:
    proc = subprocess.run(
        ["git", *args],
        cwd=str(repo),
        capture_output=True,
        text=True,
        check=True,
    )
    return proc.stdout.strip()


def init_repo(repo: Path) -> None:
    run_git(repo, "init", "-b", "main")
    run_git(repo, "config", "user.name", "Test User")
    run_git(repo, "config", "user.email", "test@example.com")
    write_and_commit(
        repo,
        {
            "agents-plugin-tool/internal/app/helper.go": "package app\n\nfunc Hello() string { return \"hi\" }\n",
            "agents-plugin-tool/internal/wsmeta/store.go": "package wsmeta\n\nconst SchemaVersion = 1\n",
            "agents-plugin-tool/internal/mcp/toolsot/01_sample.d.ts": "declare namespace ws { function ping(): string; }\n",
            "agents-plugin-tool/internal/wsdashboard/proxy.go": "package wsdashboard\n\nconst ProtocolVersion = 1\n",
            "agents-plugin-wsflow/config-manifest.json": '{"version": 1}\n',
        },
        "chore: baseline release",
    )
    run_git(repo, "tag", "v0.1.0")
    run_git(repo, "checkout", "-b", "feature")


def write_and_commit(repo: Path, files: dict, message: str) -> str:
    for rel, content in files.items():
        path = repo / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")
        run_git(repo, "add", rel)
    run_git(repo, "commit", "-m", message)
    return run_git(repo, "rev-parse", "--short", "HEAD")


def run_guard(repo: Path, *extra_args: str) -> subprocess.CompletedProcess:
    return subprocess.run(
        [sys.executable, str(SCRIPT_PATH), "--repo", str(repo), *extra_args],
        capture_output=True,
        text=True,
        check=False,
    )


class CheckReleaseCompatDiffTest(unittest.TestCase):
    def test_ordinary_code_edit_produces_zero_hits_and_fail_on_hit_passes(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            init_repo(repo)
            write_and_commit(
                repo,
                {"agents-plugin-tool/internal/app/helper.go": "package app\n\nfunc Hello() string { return \"hello\" }\n"},
                "refactor(app): tweak greeting",
            )
            proc = run_guard(repo, "--json", "--fail-on-hit")
            self.assertEqual(proc.returncode, 0, msg=proc.stderr + proc.stdout)
            data = json.loads(proc.stdout)
            self.assertEqual(data["base"], "v0.1.0")
            self.assertEqual(data["summary"], {"total": 0, "reviewed": 0, "unreviewed": 0})
            self.assertEqual(data["findings"], [])

    def test_detects_ddl_manifest_mcp_schema_and_protocol_surfaces(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            init_repo(repo)
            write_and_commit(
                repo,
                {
                    "agents-plugin-tool/internal/wsmeta/store.go": (
                        "package wsmeta\n\nconst SchemaVersion = 2\n"
                        "const ddl = `CREATE TABLE items (id TEXT PRIMARY KEY);`\n"
                    ),
                    "agents-plugin-tool/internal/wsmeta/store_test.go": (
                        "package wsmeta\n\nconst testSQL = `CREATE TABLE ignored (id TEXT);`\n"
                    ),
                    "agents-plugin-wsflow/config-manifest.json": '{"version": 1, "extra": true}\n',
                    "agents-plugin-tool/internal/mcp/toolsot/01_sample.d.ts": (
                        "declare namespace ws { function ping(v?: number): string; }\n"
                    ),
                    "agents-plugin-tool/internal/wsdashboard/proxy.go": (
                        "package wsdashboard\n\nconst ProtocolVersion = 2\n"
                    ),
                },
                "feat(compat): unreviewed surface updates",
            )

            # Default advisory mode exits 0 even with unreviewed hits.
            adv = run_guard(repo, "--json")
            self.assertEqual(adv.returncode, 0, msg=adv.stderr)
            data = json.loads(adv.stdout)
            pairs = {(f["path"], f["category"]) for f in data["findings"]}
            self.assertIn(("agents-plugin-tool/internal/wsmeta/store.go", "sqlite-ddl"), pairs)
            self.assertIn(("agents-plugin-tool/internal/wsmeta/store.go", "store-wire-schema"), pairs)
            self.assertIn(("agents-plugin-wsflow/config-manifest.json", "config-manifest"), pairs)
            self.assertIn(("agents-plugin-tool/internal/mcp/toolsot/01_sample.d.ts", "mcp-schema"), pairs)
            self.assertIn(("agents-plugin-tool/internal/wsdashboard/proxy.go", "mcp-hello-protocol"), pairs)
            self.assertNotIn(
                ("agents-plugin-tool/internal/wsmeta/store_test.go", "sqlite-ddl"),
                pairs,
            )
            self.assertEqual(data["summary"]["reviewed"], 0)
            self.assertEqual(data["summary"]["unreviewed"], len(data["findings"]))

            # --fail-on-unreviewed exits non-zero.
            gated = run_guard(repo, "--fail-on-unreviewed")
            self.assertNotEqual(gated.returncode, 0)
            self.assertIn("[UNREVIEWED]", gated.stdout)

    def test_reviewed_via_commit_message_tier_marker(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            init_repo(repo)
            write_and_commit(
                repo,
                {"agents-plugin-tool/internal/mcp/toolsot/01_sample.d.ts": "declare namespace ws { function ping(a?: string): string; }\n"},
                "feat(mcp): add optional ping arg\n\n## AI Context\n- Compatibility tier: T0 transparent (old callers ignore optional arg).",
            )
            proc = run_guard(repo, "--json", "--fail-on-unreviewed")
            self.assertEqual(proc.returncode, 0, msg=proc.stderr + proc.stdout)
            data = json.loads(proc.stdout)
            self.assertEqual(data["summary"], {"total": 1, "reviewed": 1, "unreviewed": 0})
            finding = data["findings"][0]
            self.assertEqual(finding["status"], "reviewed")
            self.assertEqual(finding["tiers"], ["T0"])
            self.assertEqual(finding["evidence"][0]["source"], "commit")

            # --fail-on-hit still exits non-zero on reviewed hits.
            hit_proc = run_guard(repo, "--fail-on-hit")
            self.assertNotEqual(hit_proc.returncode, 0)

    def test_reviewed_via_linked_ticket_decisions_in_done_and_ready(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            init_repo(repo)
            write_and_commit(
                repo,
                {
                    "ai-docs/tickets/.done/270101-feat-done-example.md": (
                        "# Done ticket\n\n## Decisions\n\n"
                        "- **(100)=a — T1 display-degraded:** old binary shows defaults and writes nothing.\n"
                    ),
                    "ai-docs/tickets/ready/270102-feat-ready-example.md": (
                        "# Ready ticket\n\n## Decisions\n\n"
                        "- **(101)=a — T3 boundary:** minor bump with owner approval.\n"
                    ),
                    "agents-plugin-wsflow/config-manifest.json": '{"version": 1, "flag": true}\n',
                    "agents-plugin-tool/internal/wsdashboard/proxy.go": "package wsdashboard\n\nconst ProtocolVersion = 2\n",
                },
                "feat(compat): land ticketed changes\n\n## Ticket Updates\n- 270101-feat-done-example\n- 270102-feat-ready-example",
            )
            proc = run_guard(repo, "--json", "--fail-on-unreviewed")
            self.assertEqual(proc.returncode, 0, msg=proc.stderr + proc.stdout)
            data = json.loads(proc.stdout)
            self.assertEqual(data["summary"]["unreviewed"], 0)
            self.assertGreaterEqual(data["summary"]["reviewed"], 2)
            for finding in data["findings"]:
                self.assertEqual(finding["status"], "reviewed")
                sources = {e["ref"] for e in finding["evidence"]}
                self.assertIn("270101-feat-done-example##Decisions", sources)
                self.assertIn("270102-feat-ready-example##Decisions", sources)
                self.assertEqual(finding["tiers"], ["T1", "T3"])

    def test_hex_hashes_and_generic_range_text_do_not_falsely_mark_reviewed(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            init_repo(repo)
            write_and_commit(
                repo,
                {
                    "ai-docs/tickets/ready/270103-feat-no-tier.md": (
                        "# Ticket\n\n## Decisions\n\n"
                        "- Follow T0–T4 policy guidelines in future work.\n"
                        "- Reference commit a1b2c3t0deadbeef and 9999t300.\n"
                    ),
                    "agents-plugin-wsflow/config-manifest.json": '{"version": 1, "note": "x"}\n',
                },
                "chore(manifest): update refs deadbeeft0 0123t3abcd T0DEAD\n\n"
                "## Ticket Updates\n- 270103-feat-no-tier",
            )
            proc = run_guard(repo, "--json", "--fail-on-unreviewed")
            self.assertEqual(proc.returncode, 1, msg=proc.stderr + proc.stdout)
            data = json.loads(proc.stdout)
            self.assertEqual(data["summary"], {"total": 1, "reviewed": 0, "unreviewed": 1})
            self.assertEqual(data["findings"][0]["status"], "unreviewed")

    def test_reviewed_compat_then_unreviewed_compat_on_same_file_is_unreviewed(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            init_repo(repo)
            reviewed_sha = write_and_commit(
                repo,
                {
                    "agents-plugin-tool/internal/wsmeta/store.go": (
                        "package wsmeta\n\nconst SchemaVersion = 1\n"
                        "const ddl1 = `CREATE TABLE alpha (id TEXT PRIMARY KEY);`\n"
                    ),
                },
                "feat(wsmeta): add alpha table\n\n## AI Context\n- Compatibility tier: T0 transparent (additive table).",
            )
            unreviewed_sha = write_and_commit(
                repo,
                {
                    "agents-plugin-tool/internal/wsmeta/store.go": (
                        "package wsmeta\n\nconst SchemaVersion = 1\n"
                        "const ddl1 = `CREATE TABLE alpha (id TEXT PRIMARY KEY);`\n"
                        "const ddl2 = `ALTER TABLE alpha ADD COLUMN note TEXT;`\n"
                    ),
                },
                "feat(wsmeta): add note column to alpha",
            )
            proc = run_guard(repo, "--json", "--fail-on-unreviewed")
            self.assertEqual(proc.returncode, 1, msg=proc.stderr + proc.stdout)
            data = json.loads(proc.stdout)
            ddl_findings = [f for f in data["findings"] if f["category"] == "sqlite-ddl"]
            self.assertEqual(len(ddl_findings), 1)
            finding = ddl_findings[0]
            self.assertEqual(finding["status"], "unreviewed")
            self.assertEqual(finding["unreviewed_commits"], [unreviewed_sha])
            self.assertNotIn(reviewed_sha, finding["unreviewed_commits"])

    def test_reviewed_non_compat_refactor_then_unreviewed_alter_table_is_unreviewed(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            init_repo(repo)
            write_and_commit(
                repo,
                {
                    "agents-plugin-tool/internal/wsmeta/store.go": (
                        "package wsmeta\n\nconst SchemaVersion = 1\n"
                        "func helper() string { return \"ok\" }\n"
                    ),
                },
                "refactor(wsmeta): add helper\n\n## AI Context\n- Compatibility tier: T0 transparent (internal helper).",
            )
            unreviewed_sha = write_and_commit(
                repo,
                {
                    "agents-plugin-tool/internal/wsmeta/store.go": (
                        "package wsmeta\n\nconst SchemaVersion = 1\n"
                        "func helper() string { return \"ok\" }\n"
                        "const mig = `ALTER TABLE items ADD COLUMN extra TEXT;`\n"
                    ),
                },
                "feat(wsmeta): add extra column",
            )
            proc = run_guard(repo, "--json", "--fail-on-unreviewed")
            self.assertEqual(proc.returncode, 1, msg=proc.stderr + proc.stdout)
            data = json.loads(proc.stdout)
            ddl_findings = [f for f in data["findings"] if f["category"] == "sqlite-ddl"]
            self.assertEqual(len(ddl_findings), 1)
            finding = ddl_findings[0]
            self.assertEqual(finding["status"], "unreviewed")
            self.assertEqual(finding["unreviewed_commits"], [unreviewed_sha])

    def test_reviewed_compat_then_unrelated_non_compat_edit_stays_reviewed(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            init_repo(repo)
            write_and_commit(
                repo,
                {
                    "agents-plugin-tool/internal/wsmeta/store.go": (
                        "package wsmeta\n\nconst SchemaVersion = 1\n"
                        "const ddl = `CREATE TABLE alpha (id TEXT PRIMARY KEY);`\n"
                    ),
                },
                "feat(wsmeta): add alpha table\n\n## AI Context\n- Compatibility tier: T0 transparent (additive table).",
            )
            write_and_commit(
                repo,
                {
                    "agents-plugin-tool/internal/wsmeta/store.go": (
                        "package wsmeta\n\nconst SchemaVersion = 1\n"
                        "const ddl = `CREATE TABLE alpha (id TEXT PRIMARY KEY);`\n"
                        "// unrelated comment and helper\n"
                        "func helper() int { return 42 }\n"
                    ),
                },
                "refactor(wsmeta): add comment and helper",
            )
            proc = run_guard(repo, "--json", "--fail-on-unreviewed")
            self.assertEqual(proc.returncode, 0, msg=proc.stderr + proc.stdout)
            data = json.loads(proc.stdout)
            ddl_findings = [f for f in data["findings"] if f["category"] == "sqlite-ddl"]
            self.assertEqual(len(ddl_findings), 1)
            finding = ddl_findings[0]
            self.assertEqual(finding["status"], "reviewed")
            self.assertEqual(finding["unreviewed_commits"], [])

    def test_two_reviewed_compat_commits_on_same_file_stay_reviewed(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            init_repo(repo)
            write_and_commit(
                repo,
                {
                    "agents-plugin-tool/internal/wsmeta/store.go": (
                        "package wsmeta\n\nconst SchemaVersion = 1\n"
                        "const ddl1 = `CREATE TABLE alpha (id TEXT PRIMARY KEY);`\n"
                    ),
                },
                "feat(wsmeta): add alpha table\n\n## AI Context\n- Compatibility tier: T0 transparent (additive table).",
            )
            write_and_commit(
                repo,
                {
                    "ai-docs/tickets/ready/270104-feat-beta-table.md": (
                        "# Beta table\n\n## Decisions\n\n"
                        "- **(102)=a — T1 display-degraded:** old binary ignores beta table.\n"
                    ),
                    "agents-plugin-tool/internal/wsmeta/store.go": (
                        "package wsmeta\n\nconst SchemaVersion = 1\n"
                        "const ddl1 = `CREATE TABLE alpha (id TEXT PRIMARY KEY);`\n"
                        "const ddl2 = `CREATE TABLE beta (id TEXT PRIMARY KEY);`\n"
                    ),
                },
                "feat(wsmeta): add beta table\n\n## Ticket Updates\n- 270104-feat-beta-table",
            )
            proc = run_guard(repo, "--json", "--fail-on-unreviewed")
            self.assertEqual(proc.returncode, 0, msg=proc.stderr + proc.stdout)
            data = json.loads(proc.stdout)
            ddl_findings = [f for f in data["findings"] if f["category"] == "sqlite-ddl"]
            self.assertEqual(len(ddl_findings), 1)
            finding = ddl_findings[0]
            self.assertEqual(finding["status"], "reviewed")
            self.assertEqual(finding["unreviewed_commits"], [])
            self.assertEqual(finding["tiers"], ["T0", "T1"])

    def test_git_absent_skips_gracefully_exit_zero(self):
        with tempfile.TemporaryDirectory() as tmp:
            non_git = Path(tmp).resolve()
            proc = run_guard(non_git, "--fail-on-unreviewed", "--fail-on-hit")
            self.assertEqual(proc.returncode, 0, msg=proc.stderr)
            self.assertIn("SKIP:", proc.stderr)


if __name__ == "__main__":
    unittest.main()
