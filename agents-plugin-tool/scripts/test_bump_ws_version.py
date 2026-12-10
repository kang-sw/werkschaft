import json
import shutil
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path


REPO = Path(__file__).resolve().parents[2]
BUMP = "agents-plugin-tool/scripts/bump-ws-version.sh"


def copy_fixture(fixture: Path) -> None:
    paths = [
        BUMP,
        "AGENTS.md",
        "ai-docs/manuals/ws-mcp.md",
        ".github/workflows/ws-mcp-release.yml",
        "agents-plugin-tool/cmd/ws-mcp/main.go",
        "agents-plugin-tool/scripts/build-release-assets.sh",
        "agents-plugin-tool/scripts/resolve-release-version.cjs",
    ]
    for package in ("agents-plugin-wsflow",):
        paths.extend(f"{package}/{path}" for path in (
            ".codex-plugin/plugin.json", ".claude-plugin/plugin.json", ".mcp.json", "runtime.json",
        ))
    for path in paths:
        target = fixture / path
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(REPO / path, target)


def release_contract(workflow: str) -> str:
    text = (REPO / ".github/workflows" / workflow).read_text(encoding="utf-8")
    step = text.split("      - name: Validate plugin release contract\n", 1)[1]
    return textwrap.dedent(step.split("\n      - name:", 1)[0].split("run: |\n", 1)[1])


class BumpVersionTest(unittest.TestCase):
    def test_updates_current_examples_without_rewriting_history(self):
        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            copy_fixture(fixture)
            manual = fixture / "ai-docs/manuals/ws-mcp.md"
            with manual.open("a", encoding="utf-8") as out:
                out.write("\nHistorical range: v0.51.2, 0.51.2-dev and 0.51.x.\n")
            subprocess.run(["sh", fixture / BUMP, "9.8.7"], check=True, capture_output=True)
            for path, expected in (
                ("agents-plugin-tool/cmd/ws-mcp/main.go", 'var version = "9.8.8-dev"'),
                ("AGENTS.md", "wsflow@9.8.7"),
            ):
                self.assertIn(expected, (fixture / path).read_text(encoding="utf-8"))
            # Release scripts derive their fallback from wsflow at runtime;
            # version bumps change the authority, not those script literals.
            build = fixture / "agents-plugin-tool/scripts/build-release-assets.sh"
            prefix = build.read_text().split("source_commit=", 1)[0]
            build.write_text(prefix + "printf '%s\\n' \"$version\"\n", encoding="utf-8", newline="\n")
            selected = subprocess.run(["sh", build], capture_output=True, text=True, check=True)
            self.assertEqual(selected.stdout.strip(), "9.8.7-dev")
            workflow = (fixture / ".github/workflows/ws-mcp-release.yml").read_text()
            self.assertIn('scripts/build-release-assets.sh "$DISPATCH_VERSION"', workflow)
            # Windows smoke runs the built asset; only the build script resolves versions.
            self.assertNotIn("resolve-release-version.cjs", workflow)
            for package in ("agents-plugin-wsflow",):
                for manifest in (".codex-plugin/plugin.json", ".claude-plugin/plugin.json"):
                    self.assertEqual(json.loads((fixture / package / manifest).read_text())["version"], "9.8.7")
                runtime = json.loads((fixture / package / "runtime.json").read_text())
                self.assertEqual(runtime["plugin_version"], "9.8.7")
                self.assertEqual(runtime["release_tag"], "v9.8.7")
                self.assertEqual(runtime["required_mcp"], ">=9.8.7-dev <9.9.0")
                for section in ("tools", "commands"):
                    self.assertTrue(all(v == runtime["required_mcp"] for v in runtime.get(section, {}).values()))
            text = manual.read_text(encoding="utf-8")
            self.assertIn("Historical range: v0.51.2, 0.51.2-dev and 0.51.x.", text)
            self.assertIn("for example `v9.8.7`", text)
            self.assertIn("Development binaries such as `9.8.8-dev`", text)
            self.assertIn("scripts/build-release-assets.sh 9.8.8-dev", text)

    def test_bump_ignores_absent_or_stale_legacy_metadata(self):
        for partial in (False, True):
            with self.subTest(partial=partial), tempfile.TemporaryDirectory() as directory:
                fixture = Path(directory)
                copy_fixture(fixture)
                legacy = fixture / "agents-plugin/runtime.json"
                if partial:
                    legacy.parent.mkdir()
                    legacy.write_text('{"plugin_version":"0.1.0","release_tag":"v0.1.0"}', encoding="utf-8")
                    original = (legacy.read_bytes(), legacy.stat().st_mtime_ns)
                result = subprocess.run(
                    ["sh", fixture / BUMP, "v9.8.7"], capture_output=True, text=True,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertIn("wsflow version set to 9.8.7", result.stdout)
                for manifest in (".codex-plugin/plugin.json", ".claude-plugin/plugin.json"):
                    data = json.loads((fixture / "agents-plugin-wsflow" / manifest).read_text())
                    self.assertEqual(data["version"], "9.8.7")
                runtime = json.loads((fixture / "agents-plugin-wsflow/runtime.json").read_text())
                self.assertEqual(runtime["plugin_version"], "9.8.7")
                self.assertEqual(runtime["release_tag"], "v9.8.7")
                self.assertEqual(runtime["required_mcp"], ">=9.8.7-dev <9.9.0")
                if partial:
                    self.assertEqual((legacy.read_bytes(), legacy.stat().st_mtime_ns), original)
                    self.assertFalse((legacy.parent / ".codex-plugin").exists())
                else:
                    self.assertFalse(legacy.parent.exists())


class WorkflowPackageTest(unittest.TestCase):
    def test_release_and_canary_contracts_use_wsflow_only(self):
        for workflow in ("ws-mcp-release.yml", "ws-canary.yml"):
            for stale in (False, True):
                with self.subTest(workflow=workflow, stale=stale), tempfile.TemporaryDirectory() as directory:
                    fixture = Path(directory)
                    copy_fixture(fixture)
                    for path in (".agents/plugins/marketplace.json", ".claude-plugin/marketplace.json"):
                        target = fixture / path
                        target.parent.mkdir(parents=True, exist_ok=True)
                        shutil.copyfile(REPO / path, target)
                    if stale:
                        legacy = fixture / "agents-plugin/runtime.json"
                        legacy.parent.mkdir()
                        legacy.write_text('{"plugin_version":"0.1.0","release_tag":"v0.1.0"}', encoding="utf-8")

                    def validate():
                        return subprocess.run(
                            ["bash", "-eu", "-c", release_contract(workflow)],
                            cwd=fixture / "agents-plugin-tool", capture_output=True, text=True,
                        )

                    result = validate()
                    self.assertEqual(result.returncode, 0, result.stderr)
                    for path in (".agents/plugins/marketplace.json", ".claude-plugin/marketplace.json"):
                        marketplace = fixture / path
                        original = marketplace.read_text(encoding="utf-8")
                        data = json.loads(original)
                        data["plugins"].append({"name": "ws"})
                        marketplace.write_text(json.dumps(data), encoding="utf-8")
                        self.assertNotEqual(validate().returncode, 0, path)
                        marketplace.write_text(original, encoding="utf-8")
                    runtime = fixture / "agents-plugin-wsflow/runtime.json"
                    data = json.loads(runtime.read_text(encoding="utf-8"))
                    data["release_tag"] = "v0.1.0"
                    runtime.write_text(json.dumps(data), encoding="utf-8")
                    self.assertNotEqual(validate().returncode, 0)

    def test_ci_runs_retained_package_and_version_tests(self):
        ci = (REPO / ".github/workflows/ws-mcp-ci.yml").read_text(encoding="utf-8")
        lite = ci.split("\n  lite:\n", 1)[1].split("\n  desktop-changes:\n", 1)[0]
        self.assertIn("python -m unittest discover -s ../agents-plugin-wsflow/tests -v", lite)
        self.assertIn("python -m unittest discover -s scripts -p 'test_*version.py' -v", lite)
        for workflow in ("ws-mcp-ci.yml", "ws-mcp-release.yml"):
            text = (REPO / ".github/workflows" / workflow).read_text(encoding="utf-8")
            self.assertIn('"agents-plugin-wsflow/**"', text)
            self.assertNotIn('"agents-plugin/**"', text)
        for workflow in ("ws-mcp-ci.yml", "ws-mcp-release.yml", "ws-canary.yml", "werkschaft-tauri-build.yml"):
            text = (REPO / ".github/workflows" / workflow).read_text(encoding="utf-8")
            self.assertNotIn("agents-plugin/tests", text)
            self.assertNotIn("../agents-plugin/", text)

    def test_tauri_selects_wsflow_and_preserves_native_asset_names(self):
        tauri = (REPO / ".github/workflows/werkschaft-tauri-build.yml").read_text(encoding="utf-8")
        self.assertIn('--platform "${{ matrix.platform }}" --package wsflow', tauri)
        self.assertIn("binary: ws-mcp-darwin-arm64", tauri)
        self.assertIn("binary: ws-mcp-windows-amd64.exe", tauri)
        self.assertIn("name: ws-mcp-assets", tauri)


if __name__ == "__main__":
    unittest.main()
