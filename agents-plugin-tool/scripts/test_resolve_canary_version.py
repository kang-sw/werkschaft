import importlib.util
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

SCRIPT = Path(__file__).resolve().parent / "resolve-canary-version.py"
SPEC = importlib.util.spec_from_file_location("resolve_canary_version", SCRIPT)
MOD = importlib.util.module_from_spec(SPEC)
sys.modules["resolve_canary_version"] = MOD
assert SPEC.loader is not None
SPEC.loader.exec_module(MOD)


def write_runtime(root: Path, version: str, release_tag: str | None = None) -> None:
    tag = release_tag or f"v{version}"
    pkg_dir = root / "agents-plugin-wsflow"
    pkg_dir.mkdir(parents=True, exist_ok=True)
    (pkg_dir / "runtime.json").write_text(
        json.dumps({"plugin_version": version, "release_tag": tag}),
        encoding="utf-8",
    )


class ResolveCanaryVersionTest(unittest.TestCase):
    def test_artifact_mode_uses_current_core_canary_zero_and_eval_by_default(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.53.2")
            plan = MOD.resolve_canary_plan(
                repo=repo,
                mode="artifact",
                ref="refs/heads/feature-branch",
                signing="eval",
                skip_remote=True,
            )
            self.assertEqual(
                plan,
                {
                    "mode": "artifact",
                    "current_core": "0.53.2",
                    "version": "0.53.2-canary.0",
                    "tag": "",
                    "bump_core": "",
                    "eval_signing": "true",
                },
            )

    def test_artifact_mode_refuses_production_signing_off_develop(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.53.2")
            with self.assertRaises(PermissionError):
                MOD.resolve_canary_plan(
                    repo=repo,
                    mode="artifact",
                    ref="refs/heads/feature-branch",
                    signing="production",
                    skip_remote=True,
                )
            plan = MOD.resolve_canary_plan(
                repo=repo,
                mode="artifact",
                ref="refs/heads/develop",
                signing="production",
                skip_remote=True,
            )
            self.assertEqual(plan["eval_signing"], "false")
            self.assertEqual(plan["version"], "0.53.2-canary.0")

    def test_prerelease_mode_requires_develop_and_picks_monotonic_patch_canary(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.53.2")
            with self.assertRaises(PermissionError):
                MOD.resolve_canary_plan(
                    repo=repo,
                    mode="prerelease",
                    ref="refs/heads/main",
                    remote_tags=[],
                    release_tags=[],
                )

            plan = MOD.resolve_canary_plan(
                repo=repo,
                mode="prerelease",
                ref="refs/heads/develop",
                remote_tags=[
                    "refs/tags/v0.53.3-canary.0",
                    "refs/tags/v0.53.3-canary.1",
                    "refs/tags/v0.53.3-canary.1^{}",
                    "refs/tags/v0.53.3-canary.3",
                    "refs/tags/v0.53.3-canary.02",
                    "refs/tags/v0.53.4-canary.2",
                ],
                release_tags=[
                    "v0.53.3-canary.2",  # e.g. draft release without remote tag yet
                    "v0.53.2",
                ],
            )
            self.assertEqual(
                plan,
                {
                    "mode": "prerelease",
                    "current_core": "0.53.2",
                    "version": "0.53.3-canary.4",
                    "tag": "v0.53.3-canary.4",
                    "bump_core": "0.53.3",
                    "eval_signing": "false",
                },
            )

    def test_prerelease_mode_is_strictly_monotonic_across_deleted_gaps(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.53.2")
            plan = MOD.resolve_canary_plan(
                repo=repo,
                mode="prerelease",
                ref="refs/heads/develop",
                remote_tags=[
                    "refs/tags/v0.53.3-canary.1",
                    "refs/tags/v0.53.3-canary.4",
                ],
                release_tags=[],
            )
            self.assertEqual(plan["version"], "0.53.3-canary.5")
            self.assertEqual(plan["tag"], "v0.53.3-canary.5")

    def test_prerelease_mode_refuses_when_next_patch_stable_tag_already_exists(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.53.2")
            for existing in (
                {"remote_tags": ["refs/tags/v0.53.3"], "release_tags": []},
                {"remote_tags": ["refs/tags/v0.53.3^{}"], "release_tags": []},
                {"remote_tags": [], "release_tags": ["v0.53.3"]},
            ):
                with self.assertRaisesRegex(ValueError, "v0.53.3 already exists"):
                    MOD.resolve_canary_plan(
                        repo=repo,
                        mode="prerelease",
                        ref="refs/heads/develop",
                        **existing,
                    )

    def test_prerelease_mode_starts_at_counter_one_when_unclaimed(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.53.2")
            plan = MOD.resolve_canary_plan(
                repo=repo,
                mode="prerelease",
                ref="refs/heads/develop",
                remote_tags=["refs/tags/v0.53.3-canary.0"],
                release_tags=[],
            )
            self.assertEqual(plan["version"], "0.53.3-canary.1")
            self.assertEqual(plan["tag"], "v0.53.3-canary.1")
            self.assertEqual(plan["bump_core"], "0.53.3")

    def test_patch_explicit_matches_default(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.54.1")
            kwargs = dict(repo=repo, mode="prerelease", ref="refs/heads/develop",
                          remote_tags=["v0.54.2-canary.3"], release_tags=[])
            self.assertEqual(MOD.resolve_canary_plan(**kwargs),
                             MOD.resolve_canary_plan(**kwargs, bump="patch"))

    def test_minor_canary_uses_stable_baseline_and_preserves_manifest(self):
        cases = [
            ([], [], "0.55.0-canary.1"),
            (["v0.54.99", "v0.54.2-canary.90"], [], "0.55.0-canary.1"),
            (["refs/tags/v0.55.0-canary.1^{}"], [], "0.55.0-canary.2"),
            ([], ["v0.55.0-canary.1"], "0.55.0-canary.2"),
            (["v0.55.0-canary.3"], ["v0.55.0-canary.5"], "0.55.0-canary.6"),
            (["v0.56.2", "v0.99.0-canary.8"], [], "0.57.0-canary.1"),
            ([], ["v1.2.3"], "1.3.0-canary.1"),
        ]
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.54.1")
            manifest = repo / "agents-plugin-wsflow/runtime.json"
            original = manifest.read_bytes()
            for remote, releases, version in cases:
                with self.subTest(remote=remote, releases=releases):
                    plan = MOD.resolve_canary_plan(
                        repo=repo, mode="prerelease", ref="refs/heads/develop",
                        bump="minor", remote_tags=remote, release_tags=releases)
                    self.assertEqual(plan["version"], version)
                    self.assertEqual(plan["tag"], f"v{version}")
                    self.assertEqual(plan["bump_core"], version.split("-")[0])
                    self.assertEqual(plan["eval_signing"], "false")
                    self.assertEqual(manifest.read_bytes(), original)

    def test_minor_fetches_all_remote_lines(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.54.1")
            with mock.patch.object(MOD, "fetch_remote_canary_tags", return_value=["v0.55.1"]) as fetch:
                plan = MOD.resolve_canary_plan(repo=repo, mode="prerelease",
                    ref="refs/heads/develop", bump="minor", release_tags=[])
            fetch.assert_called_once_with(repo, None)
            self.assertEqual(plan["tag"], "v0.56.0-canary.1")

    def test_cli_minor_and_invalid_bump(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.54.1")
            argv = [sys.executable, str(SCRIPT), "resolve", "--repo", str(repo),
                    "--mode", "prerelease", "--ref", "refs/heads/develop",
                    "--skip-remote", "--format", "json", "--bump"]
            proc = subprocess.run([*argv, "minor"], capture_output=True, text=True)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(json.loads(proc.stdout)["tag"], "v0.55.0-canary.1")
            proc = subprocess.run([*argv, "major"], capture_output=True, text=True)
            self.assertEqual(proc.returncode, 2)
            self.assertIn("invalid choice", proc.stderr)
            with self.assertRaisesRegex(ValueError, "unsupported bump"):
                MOD.resolve_canary_plan(repo=repo, mode="prerelease",
                    ref="refs/heads/develop", bump="major", skip_remote=True)

    def test_parse_release_tag_list_accepts_whitespace_and_commas(self):
        self.assertEqual(MOD.parse_release_tag_list(""), [])
        self.assertEqual(MOD.parse_release_tag_list("  \n"), [])
        self.assertEqual(
            MOD.parse_release_tag_list("v0.53.3-canary.1 v0.53.3-canary.2\nv0.53.2,v0.53.1 "),
            ["v0.53.3-canary.1", "v0.53.3-canary.2", "v0.53.2", "v0.53.1"],
        )

    def test_prerelease_skips_orphaned_draft_release_tag_from_prescanned_list(self):
        # A failed publish leaves a draft release (no git tag yet). A read-only
        # token cannot list it, so the write-scoped scan hands it to the planner.
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.53.2")
            draft_tags = MOD.parse_release_tag_list("v0.53.3-canary.1 v0.53.3-canary.2")
            plan = MOD.resolve_canary_plan(
                repo=repo,
                mode="prerelease",
                ref="refs/heads/develop",
                remote_tags=["refs/tags/v0.53.3-canary.1"],
                release_tags=draft_tags,
            )
            self.assertEqual(plan["tag"], "v0.53.3-canary.3")

            # Without draft visibility the planner would collide on canary.2.
            blind = MOD.resolve_canary_plan(
                repo=repo,
                mode="prerelease",
                ref="refs/heads/develop",
                remote_tags=["refs/tags/v0.53.3-canary.1"],
                release_tags=[],
            )
            self.assertEqual(blind["tag"], "v0.53.3-canary.2")

    def test_cli_release_tags_flag_skips_gh_and_avoids_draft_collision(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.53.2")
            out_file = repo / "gh_output.txt"
            argv = [
                "resolve-canary-version.py",
                "resolve",
                "--repo", str(repo),
                "--mode", "prerelease",
                "--ref", "refs/heads/develop",
                "--github-repository", "example/repo",
                "--release-tags=v0.53.3-canary.1 v0.53.3-canary.2 ",
                "--github-output", str(out_file),
            ]
            with mock.patch.object(sys, "argv", argv), \
                 mock.patch.object(MOD, "fetch_remote_canary_tags", return_value=[]), \
                 mock.patch.object(MOD, "fetch_github_release_tags") as gh_fetch, \
                 mock.patch("builtins.print"):
                self.assertEqual(MOD.main(), 0)
            gh_fetch.assert_not_called()
            text = out_file.read_text(encoding="utf-8")
            self.assertIn("tag=v0.53.3-canary.3\n", text)

            # An explicitly empty pre-scan (no releases) is honored, not treated as missing.
            out_empty = repo / "gh_output_empty.txt"
            argv_empty = [*argv[:-1], str(out_empty)]
            argv_empty[argv_empty.index("--release-tags=v0.53.3-canary.1 v0.53.3-canary.2 ")] = "--release-tags="
            with mock.patch.object(sys, "argv", argv_empty), \
                 mock.patch.object(MOD, "fetch_remote_canary_tags", return_value=[]), \
                 mock.patch.object(MOD, "fetch_github_release_tags") as gh_fetch, \
                 mock.patch("builtins.print"):
                self.assertEqual(MOD.main(), 0)
            gh_fetch.assert_not_called()
            self.assertIn("tag=v0.53.3-canary.1\n", out_empty.read_text(encoding="utf-8"))

    def test_workflow_isolates_write_scope_to_checkout_free_release_scan(self):
        workflow = (SCRIPT.parents[2] / ".github" / "workflows" / "ws-canary.yml").read_text(encoding="utf-8")
        head, _, rest = workflow.partition("\n  release-scan:\n")
        self.assertTrue(rest, "release-scan job missing")
        scan_block, _, plan_block = rest.partition("\n  plan:\n")
        plan_block = plan_block.split("\n  ci:\n", 1)[0]
        self.assertIn("contents: write", scan_block)
        self.assertNotIn("actions/checkout", scan_block)
        self.assertNotIn("uses:", scan_block)
        self.assertIn("github.ref == 'refs/heads/develop'", scan_block)
        self.assertIn("contents: read", plan_block)
        self.assertNotIn("contents: write", plan_block)
        self.assertIn("needs: release-scan", plan_block)
        self.assertIn("--release-tags=", plan_block)

    def test_runtime_contract_invalid_version_or_tag_fails(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            for version, tag in (("0.53.2", "v0.53.1"), ("0.53.2-dev", "v0.53.2-dev")):
                with self.subTest(version=version, tag=tag):
                    write_runtime(repo, version, tag)
                    with self.assertRaises(ValueError):
                        MOD.read_runtime_core(repo)

    def test_stale_or_malformed_legacy_metadata_does_not_select_canary_version(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.53.2")
            legacy = repo / "agents-plugin" / "runtime.json"
            legacy.parent.mkdir()
            for content in (
                json.dumps({"plugin_version": "0.52.9", "release_tag": "v0.52.9"}),
                "obsolete metadata",
            ):
                with self.subTest(content=content):
                    legacy.write_text(content, encoding="utf-8")
                    plan = MOD.resolve_canary_plan(
                        repo=repo,
                        mode="prerelease",
                        ref="refs/heads/develop",
                        remote_tags=[],
                        release_tags=[],
                    )
                    self.assertEqual(plan["version"], "0.53.3-canary.1")
                    self.assertEqual(legacy.read_text(encoding="utf-8"), content)

    def test_legacy_runtime_does_not_replace_missing_wsflow_authority(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            legacy = repo / "agents-plugin" / "runtime.json"
            legacy.parent.mkdir()
            legacy.write_text(
                json.dumps({"plugin_version": "0.53.2", "release_tag": "v0.53.2"}),
                encoding="utf-8",
            )
            with self.assertRaises(FileNotFoundError):
                MOD.read_runtime_core(repo)

    def test_watermark_advisory_detects_ahead_and_clean_states(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            subprocess.run(["git", "init", "-q", str(repo)], check=True)
            subprocess.run(["git", "-C", str(repo), "config", "user.email", "test@example.com"], check=True)
            subprocess.run(["git", "-C", str(repo), "config", "user.name", "Test"], check=True)

            (repo / "a.txt").write_text("1\n", encoding="utf-8")
            subprocess.run(["git", "-C", str(repo), "add", "a.txt"], check=True)
            subprocess.run(["git", "-C", str(repo), "commit", "-q", "-m", "c1"], check=True)
            c1 = subprocess.check_output(["git", "-C", str(repo), "rev-parse", "HEAD"], text=True).strip()

            (repo / "a.txt").write_text("2\n", encoding="utf-8")
            subprocess.run(["git", "-C", str(repo), "add", "a.txt"], check=True)
            subprocess.run(["git", "-C", str(repo), "commit", "-q", "-m", "c2"], check=True)
            c2 = subprocess.check_output(["git", "-C", str(repo), "rev-parse", "HEAD"], text=True).strip()

            ledger = repo / "ai-docs" / ".review-ledger.md"
            ledger.parent.mkdir(parents=True, exist_ok=True)
            ledger.write_text(f"# header\n{c1}..{c2}: pass\n", encoding="utf-8")
            self.assertEqual(MOD.evaluate_watermark_advisory(repo, "HEAD"), [])

            # Advance HEAD by 1 commit after frontier, and add a block entry that shouldn't move frontier
            (repo / "a.txt").write_text("3\n", encoding="utf-8")
            subprocess.run(["git", "-C", str(repo), "add", "a.txt"], check=True)
            subprocess.run(["git", "-C", str(repo), "commit", "-q", "-m", "c3"], check=True)
            ledger.write_text(
                f"# header\n{c1}..{c2}: concern\n{c2}..{c2}: block -> 261128-bug-foo\n",
                encoding="utf-8",
            )
            warnings = MOD.evaluate_watermark_advisory(repo, "HEAD")
            self.assertEqual(len(warnings), 2)
            self.assertTrue(warnings[0].startswith("::warning::develop ("))
            self.assertIn("1 commit ahead", warnings[0])
            self.assertIn("trailing block entry", warnings[1])

    def test_cli_offline_smoke_and_github_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.53.2")
            out_file = repo / "gh_output.txt"
            with mock.patch.object(MOD, "fetch_remote_canary_tags", return_value=[]), \
                 mock.patch.object(MOD, "fetch_github_release_tags", return_value=["v0.53.3-canary.1"]):
                plan = MOD.resolve_canary_plan(
                    repo=repo,
                    mode="prerelease",
                    ref="refs/heads/develop",
                    github_repository="kang-sw/werkschaft",
                )
            MOD.write_github_outputs(out_file, plan)
            text = out_file.read_text(encoding="utf-8")
            self.assertIn("version=0.53.3-canary.2\n", text)
            self.assertIn("tag=v0.53.3-canary.2\n", text)
            self.assertIn("bump_core=0.53.3\n", text)


if __name__ == "__main__":
    unittest.main()
