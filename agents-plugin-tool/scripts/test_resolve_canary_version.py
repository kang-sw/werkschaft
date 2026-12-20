import importlib.util
import io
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


def init_commit_chain(repo: Path, count: int) -> list[str]:
    subprocess.run(["git", "init", "-q", str(repo)], check=True)
    subprocess.run(["git", "-C", str(repo), "config", "user.email", "test@example.com"], check=True)
    subprocess.run(["git", "-C", str(repo), "config", "user.name", "Test"], check=True)
    shas: list[str] = []
    for idx in range(1, count + 1):
        (repo / "a.txt").write_text(f"{idx}\n", encoding="utf-8")
        subprocess.run(["git", "-C", str(repo), "add", "a.txt"], check=True)
        subprocess.run(["git", "-C", str(repo), "commit", "-q", "-m", f"c{idx}"], check=True)
        shas.append(
            subprocess.check_output(["git", "-C", str(repo), "rev-parse", "HEAD"], text=True).strip()
        )
    return shas


def write_ledger(repo: Path, content: str) -> None:
    ledger = repo / "ai-docs" / ".review-ledger.md"
    ledger.parent.mkdir(parents=True, exist_ok=True)
    ledger.write_text(content, encoding="utf-8")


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

    def test_current_canary_uses_same_core_and_next_ordinal(self):
        cases = [
            ([], [], "0.56.0-canary.1"),
            (["refs/tags/v0.56.0-canary.1"], [], "0.56.0-canary.2"),
            ([], ["v0.56.0-canary.1"], "0.56.0-canary.2"),
            (["v0.56.0-canary.1", "v0.56.0-canary.3"], ["v0.56.0-canary.2"], "0.56.0-canary.4"),
            (["v0.56.1-canary.9", "v0.55.0-canary.7"], [], "0.56.0-canary.1"),
        ]
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.56.0")
            manifest = repo / "agents-plugin-wsflow/runtime.json"
            original = manifest.read_bytes()
            for remote, releases, version in cases:
                with self.subTest(remote=remote, releases=releases):
                    plan = MOD.resolve_canary_plan(
                        repo=repo, mode="prerelease", ref="refs/heads/develop",
                        bump="current", remote_tags=remote, release_tags=releases)
                    self.assertEqual(plan["version"], version)
                    self.assertEqual(plan["tag"], f"v{version}")
                    self.assertEqual(plan["bump_core"], "0.56.0")
                    self.assertEqual(plan["current_core"], "0.56.0")
                    self.assertEqual(plan["eval_signing"], "false")
                    self.assertEqual(manifest.read_bytes(), original)
            # Artifact mode is unchanged by bump: still <current>-canary.0.
            artifact = MOD.resolve_canary_plan(
                repo=repo, mode="artifact", ref="refs/heads/develop",
                bump="current", skip_remote=True)
            self.assertEqual(artifact["version"], "0.56.0-canary.0")
            self.assertEqual(artifact["tag"], "")
            self.assertEqual(artifact["bump_core"], "")

    def test_current_canary_refuses_when_same_core_stable_exists(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.56.0")
            for existing in (
                {"remote_tags": ["refs/tags/v0.56.0"], "release_tags": []},
                {"remote_tags": ["refs/tags/v0.56.0^{}"], "release_tags": []},
                {"remote_tags": [], "release_tags": ["v0.56.0"]},
            ):
                with self.subTest(existing=existing):
                    with self.assertRaisesRegex(ValueError, "v0.56.0 already exists"):
                        MOD.resolve_canary_plan(
                            repo=repo, mode="prerelease", ref="refs/heads/develop",
                            bump="current", **existing)

    def test_current_fetches_remote_tags_for_current_core(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.56.0")
            with mock.patch.object(MOD, "fetch_remote_canary_tags", return_value=["v0.56.0-canary.1"]) as fetch:
                plan = MOD.resolve_canary_plan(repo=repo, mode="prerelease",
                    ref="refs/heads/develop", bump="current", release_tags=[])
            fetch.assert_called_once_with(repo, "0.56.0")
            self.assertEqual(plan["tag"], "v0.56.0-canary.2")

    def test_cli_current_bump(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            write_runtime(repo, "0.56.0")
            proc = subprocess.run(
                [sys.executable, str(SCRIPT), "resolve", "--repo", str(repo),
                 "--mode", "prerelease", "--ref", "refs/heads/develop",
                 "--skip-remote", "--format", "json", "--bump", "current"],
                capture_output=True, text=True)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            self.assertEqual(json.loads(proc.stdout)["tag"], "v0.56.0-canary.1")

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

    def test_workflow_defaults_to_build_only_prerelease_and_skipped_ci_publishes(self):
        workflow = (SCRIPT.parents[2] / ".github" / "workflows" / "ws-canary.yml").read_text(encoding="utf-8")

        def input_block(name, following):
            block = workflow.split(f"\n      {name}:\n", 1)[1].split(f"\n      {following}:", 1)[0]
            return block

        self.assertIn('default: "prerelease"', input_block("mode", "bump"))
        bump_block = input_block("bump", "run_ci")
        self.assertIn('default: "current"', bump_block)
        self.assertLess(bump_block.index('- "current"'), bump_block.index('- "patch"'))
        self.assertLess(bump_block.index('- "patch"'), bump_block.index('- "minor"'))
        self.assertIn("default: false", input_block("run_ci", "long_tests"))
        self.assertIn("${{ inputs.bump || 'current' }}", workflow)

        plan_block = workflow.split("\n  plan:\n", 1)[1].split("\n  ci:\n", 1)[0]
        # run_ci is passed through for both modes; prerelease no longer forces it.
        self.assertIn('if [ "$RUN_CI_INPUT" = "true" ]', plan_block)
        self.assertNotIn('"$CANARY_MODE" = "prerelease"', plan_block)

        publish_block = workflow.split("\n  publish:\n", 1)[1].split("\n      - name:", 1)[0]
        self.assertIn("(needs.ci.result == 'success' || needs.ci.result == 'skipped')", publish_block)
        for mandatory in ("plan", "build", "windows-smoke", "tauri-desktop"):
            self.assertIn(f"needs.{mandatory}.result == 'success'", publish_block)
        # No failure/cancelled alternative: a failed or cancelled CI (or any
        # failed mandatory job) cannot satisfy the publish condition.
        condition = publish_block.split("\n    runs-on:", 1)[0]
        self.assertNotIn("needs.ci.result == 'failure'", condition)
        self.assertNotIn("needs.ci.result == 'cancelled'", condition)
        self.assertNotIn("always()", condition)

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


    def test_parser_accepts_claimed_and_fix_witness(self):
        fix_sha = "a" * 40
        content = "\n".join(
            [
                "# review-watermark ledger",
                "",
                "abcdef0..abcdef1: pass",
                "abcdef1..abcdef2: claimed -> sweep-1",
                "abcdef2..abcdef3: claimed",
                f"abcdef1..abcdef2: pass -> fix:{fix_sha}",
            ]
        )
        entries = MOD.parse_ledger_entries(content)
        self.assertEqual(
            entries,
            [
                MOD.LedgerEntry("abcdef0", "abcdef1", "pass", ""),
                MOD.LedgerEntry("abcdef1", "abcdef2", "claimed", "sweep-1"),
                MOD.LedgerEntry("abcdef2", "abcdef3", "claimed", ""),
                MOD.LedgerEntry("abcdef1", "abcdef2", "pass", f"fix:{fix_sha}"),
            ],
        )
        self.assertEqual(MOD.parse_fix_witness(f"fix:{fix_sha}"), fix_sha)
        self.assertIsNone(MOD.parse_fix_witness("fix:abcdef0"))
        self.assertIsNone(MOD.parse_fix_witness("fix:" + ("A" * 40)))
        self.assertIsNone(MOD.parse_fix_witness(f"fix:{fix_sha}-extra"))

        # Legacy parser keeps frontier behind trailing claimed lines.
        frontier, latest = MOD.parse_review_ledger(
            "\n".join(
                [
                    "abcdef0..abcdef1: pass",
                    "abcdef1..abcdef2: claimed",
                ]
            )
        )
        self.assertEqual(frontier, MOD.LedgerEntry("abcdef0", "abcdef1", "pass", ""))
        self.assertEqual(latest, MOD.LedgerEntry("abcdef1", "abcdef2", "claimed", ""))

    def test_claim_free_ledger_matches_legacy_with_zero_git_calls(self):
        a, b, c, d = "abcdef0", "abcdef1", "abcdef2", "abcdef3"
        fix_sha = "e" * 40
        cases = [
            ("", None, False),
            ("# comment only\n\n", None, False),
            (
                f"{a}..{b}: pass\n{b}..{c}: block -> 261214-bug-foo\n",
                MOD.LedgerEntry(a, b, "pass", ""),
                True,
            ),
            (
                f"{a}..{b}: concern -> stem\n{a}..{b}: routed -> stem\n",
                MOD.LedgerEntry(a, b, "concern", "stem"),
                True,
            ),
            (
                f"{a}..{b}: pass -> /Users/x/cache/findings.md\n",
                MOD.LedgerEntry(a, b, "pass", "/Users/x/cache/findings.md"),
                True,
            ),
            (
                f"{a}..{b}: claimed\n{b}..{c}: pass -> fix:{fix_sha}\n{d}..{d}: bootstrap -> debt-reset\n",
                MOD.LedgerEntry(d, d, "bootstrap", "debt-reset"),
                True,
            ),
        ]
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            with mock.patch.object(MOD, "_run_git") as run_git:
                for content, want_frontier, want_found in cases:
                    with self.subTest(content=content):
                        state = MOD.resolve_ledger_state(repo, content, "HEAD")
                        self.assertEqual(state.effective_frontier, want_frontier)
                        self.assertEqual(state.found, want_found)
                        self.assertEqual(state.claimed_head, want_frontier.head if want_frontier else "")
                        self.assertEqual(state.pending_fix_heads, ())
                run_git.assert_not_called()

    def test_out_of_order_pass_folds_only_after_prefix_pass_lands(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            a, b, o1, o2 = init_commit_chain(repo, 4)

            # Without a prefix seed, (2885) anchors at the first eligible entry's Base (b),
            # so an out-of-order O1..O2 pass cannot establish a frontier.
            write_ledger(repo, f"{b}..{o1}: claimed\n{o1}..{o2}: pass\n")
            unseeded = MOD.resolve_ledger_state(repo, (repo / "ai-docs" / ".review-ledger.md").read_text(), "HEAD")
            self.assertFalse(unseeded.found)
            self.assertIsNone(unseeded.effective_frontier)
            self.assertEqual(unseeded.claimed_head, o2)
            warnings = MOD.evaluate_watermark_advisory(repo, "HEAD")
            self.assertEqual(len(warnings), 1)
            self.assertIn("no clearing frontier entry", warnings[0])

            # With prefix seed a..b, out-of-order O1..O2 holds frontier at b until B..O1 lands.
            write_ledger(
                repo,
                f"{a}..{b}: pass\n{b}..{o1}: claimed\n{o1}..{o2}: claimed\n{o1}..{o2}: pass\n",
            )
            held = MOD.resolve_ledger_state(repo, (repo / "ai-docs" / ".review-ledger.md").read_text(), "HEAD")
            self.assertTrue(held.found)
            self.assertEqual(held.effective_frontier, MOD.LedgerEntry(a, b, "pass", ""))
            self.assertEqual(held.open_claims, (MOD.LedgerEntry(b, o1, "claimed", ""),))
            warnings = MOD.evaluate_watermark_advisory(repo, "HEAD")
            self.assertEqual(len(warnings), 1)
            self.assertIn(f"2 commits ahead of the review-watermark frontier ({b[:9]}, pass)", warnings[0])

            # Once B..O1: pass lands, the fixed-point fold advances frontier to O2.
            write_ledger(
                repo,
                f"{a}..{b}: pass\n{b}..{o1}: claimed\n{o1}..{o2}: claimed\n{o1}..{o2}: pass\n{b}..{o1}: pass\n",
            )
            folded = MOD.resolve_ledger_state(repo, (repo / "ai-docs" / ".review-ledger.md").read_text(), "HEAD")
            self.assertTrue(folded.found)
            self.assertEqual(folded.effective_frontier, MOD.LedgerEntry(o1, o2, "pass", ""))
            self.assertEqual(folded.open_claims, ())
            self.assertEqual(MOD.evaluate_watermark_advisory(repo, "HEAD"), [])

            # CLI watermark clear output also reflects the folded frontier O2, not raw last line O1.
            stdout = io.StringIO()
            with mock.patch.object(sys, "argv", ["resolve-canary-version.py", "watermark", "--repo", str(repo)]), \
                 mock.patch("sys.stdout", stdout):
                self.assertEqual(MOD.main(), 0)
            self.assertIn(f"({o2[:9]}, pass) covers HEAD", stdout.getvalue())

    def test_fix_witness_eligibility_and_pending_fix_advisory(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            a, b, o1, m = init_commit_chain(repo, 4)
            write_ledger(
                repo,
                f"{a}..{b}: pass\n{b}..{o1}: pass -> fix:{m}\n",
            )

            # At tip=o1, repair merge m is not an ancestor of tip, so the slice is ineligible.
            before_m = MOD.evaluate_watermark_advisory(repo, o1)
            self.assertEqual(len(before_m), 1)
            self.assertIn(f"1 commit ahead of the review-watermark frontier ({b[:9]}, pass)", before_m[0])

            # At tip=m, the slice is eligible and folds to o1, but m is pending (not yet <= o1).
            at_m = MOD.evaluate_watermark_advisory(repo, m)
            self.assertEqual(len(at_m), 2)
            self.assertIn(f"1 commit ahead of the review-watermark frontier ({o1[:9]}, pass)", at_m[0])
            self.assertIn(m[:9], at_m[1])
            self.assertIn("not a standalone release cut until they are reached", at_m[1])

            # Once a later pass reaches m, pending fix witnesses clear.
            write_ledger(
                repo,
                f"{a}..{b}: pass\n{b}..{o1}: pass -> fix:{m}\n{o1}..{m}: pass\n",
            )
            self.assertEqual(MOD.evaluate_watermark_advisory(repo, m), [])

    def test_bootstrap_epoch_rewritten_history_and_claimed_skip(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            a, b, o1, o2 = init_commit_chain(repo, 4)
            ghost = "ab" * 20

            # Bootstrap drops earlier claimed and fix entries, keeping the active epoch claim-free.
            ledger_after_reset = (
                f"{a}..{b}: claimed\n"
                f"{b}..{o1}: pass -> fix:{o2}\n"
                f"{o1}..{o1}: bootstrap -> debt-reset\n"
                f"{o1}..{o2}: pass\n"
            )
            with mock.patch.object(MOD, "_run_git") as run_git:
                st = MOD.resolve_ledger_state(repo, ledger_after_reset, "HEAD")
                run_git.assert_not_called()
            self.assertTrue(st.found)
            self.assertEqual(st.effective_frontier, MOD.LedgerEntry(o1, o2, "pass", ""))

            # Claimed lines alone never advance the frontier.
            write_ledger(repo, f"{a}..{b}: pass\n{b}..{o1}: claimed\n{o1}..{o2}: claimed\n")
            warnings = MOD.evaluate_watermark_advisory(repo, "HEAD")
            self.assertEqual(len(warnings), 1)
            self.assertIn(f"2 commits ahead of the review-watermark frontier ({b[:9]}, pass)", warnings[0])

            # Rewritten history fallback keeps the last clearing line visible as diverged.
            write_ledger(repo, f"{a}..{ghost}: claimed\n{a}..{ghost}: pass\n")
            fallback = MOD.evaluate_watermark_advisory(repo, "HEAD")
            self.assertEqual(len(fallback), 1)
            self.assertIn(f"Could not verify {o2[:9]} against review-watermark frontier ({ghost[:9]}, pass)", fallback[0])

    def test_ancestry_cache_dedup_and_git_failure_handling(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            a, b, o1, o2 = init_commit_chain(repo, 4)
            content = f"{a}..{b}: pass\n{b}..{o1}: claimed\n{o1}..{o2}: pass\n{b}..{o1}: pass\n"
            write_ledger(repo, content)

            with mock.patch.object(MOD, "_run_git", wraps=MOD._run_git) as run_git:
                st = MOD.resolve_ledger_state(repo, content, "HEAD")
                self.assertTrue(st.found)
                self.assertEqual(st.effective_frontier, MOD.LedgerEntry(o1, o2, "pass", ""))

            rev_parse_refs = [
                call.args[4]
                for call in run_git.call_args_list
                if len(call.args) >= 5 and call.args[1] == "rev-parse"
            ]
            # Each distinct raw ref/SHA is resolved at most once.
            self.assertEqual(len(rev_parse_refs), len(set(rev_parse_refs)))

            ancestry_pairs = [
                (call.args[3], call.args[4])
                for call in run_git.call_args_list
                if len(call.args) >= 5 and call.args[1] == "merge-base"
            ]
            # Each distinct (a, b) pair is queried at most once.
            self.assertEqual(len(ancestry_pairs), len(set(ancestry_pairs)))

            # Inspection failure (exit 128 on merge-base --is-ancestor) emits a non-blocking warning.
            real_run_git = MOD._run_git

            def failing_merge_base(r: Path, *args: str) -> subprocess.CompletedProcess[str]:
                if args[:2] == ("merge-base", "--is-ancestor"):
                    return subprocess.CompletedProcess(["git", *args], 128, "", "fatal: corrupt object")
                return real_run_git(r, *args)

            with mock.patch.object(MOD, "_run_git", side_effect=failing_merge_base):
                warnings = MOD.evaluate_watermark_advisory(repo, "HEAD")
            self.assertEqual(len(warnings), 1)
            self.assertIn(f"Could not verify {o2[:9]} against review-watermark frontier ({b[:9]}, pass)", warnings[0])

    def test_git_failure_uses_conservative_prefix_on_out_of_order_ledger(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            a, b, o1, o2 = init_commit_chain(repo, 4)
            out_of_order = f"{a}..{b}: pass\n{b}..{o1}: claimed\n{o1}..{o2}: pass\n"
            write_ledger(repo, out_of_order)

            real_run_git = MOD._run_git

            def fail_tip(r: Path, *args: str) -> subprocess.CompletedProcess[str]:
                if args[:3] == ("rev-parse", "--verify", "--quiet"):
                    return subprocess.CompletedProcess(["git", *args], 128, "", "fatal: bad HEAD")
                return real_run_git(r, *args)

            with mock.patch.object(MOD, "_run_git", side_effect=fail_tip):
                st = MOD.resolve_ledger_state(repo, out_of_order, "HEAD")
                self.assertIsNotNone(st.error)
                self.assertTrue(st.found)
                self.assertEqual(st.effective_frontier, MOD.LedgerEntry(a, b, "pass", ""))
                self.assertEqual(st.claimed_head, b)
                warnings = MOD.evaluate_watermark_advisory(repo, "HEAD")
            self.assertEqual(len(warnings), 1)
            self.assertIn(f"Could not verify {o2[:9]} against review-watermark frontier ({b[:9]}, pass)", warnings[0])

            no_prefix = f"{b}..{o1}: claimed\n{o1}..{o2}: pass\n"
            with mock.patch.object(MOD, "_run_git", side_effect=fail_tip):
                st_no_prefix = MOD.resolve_ledger_state(repo, no_prefix, "HEAD")
            self.assertIsNotNone(st_no_prefix.error)
            self.assertFalse(st_no_prefix.found)
            self.assertIsNone(st_no_prefix.effective_frontier)

    def test_trailing_block_warning_ignores_following_claimed_lines(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            a, b, o1, o2 = init_commit_chain(repo, 4)
            write_ledger(
                repo,
                f"{a}..{b}: pass\n{b}..{o1}: block -> 261214-bug-bar\n{o1}..{o2}: claimed\n",
            )
            warnings = MOD.evaluate_watermark_advisory(repo, "HEAD")
            self.assertEqual(len(warnings), 2)
            self.assertIn(f"review-watermark frontier ({b[:9]}, pass)", warnings[0])
            self.assertIn(f"trailing block entry ({o1[:9]} -> 261214-bug-bar)", warnings[1])


if __name__ == "__main__":
    unittest.main()
