import importlib.util
import io
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock


SCRIPT_PATH = Path(__file__).resolve().parent / "select-affected-tests.py"


def load_module():
    spec = importlib.util.spec_from_file_location("select_affected_tests", SCRIPT_PATH)
    module = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(module)
    return module


SEL = load_module()


class SelectAffectedTestsUnitTest(unittest.TestCase):
    def _sample_packages(self, mod_dir: Path):
        return [
            {
                "ImportPath": "example.com/mod/internal/base",
                "Dir": str(mod_dir / "internal/base"),
                "Imports": ["fmt"],
                "TestImports": [],
                "XTestImports": [],
            },
            {
                "ImportPath": "example.com/mod/internal/imp",
                "Dir": str(mod_dir / "internal/imp"),
                "Imports": ["example.com/mod/internal/base"],
                "TestImports": [],
                "XTestImports": [],
            },
            {
                "ImportPath": "example.com/mod/internal/testimp",
                "Dir": str(mod_dir / "internal/testimp"),
                "Imports": [],
                "TestImports": ["example.com/mod/internal/base"],
                "XTestImports": [],
            },
            {
                "ImportPath": "example.com/mod/internal/xtestimp",
                "Dir": str(mod_dir / "internal/xtestimp"),
                "Imports": [],
                "TestImports": [],
                "XTestImports": ["example.com/mod/internal/base"],
            },
            {
                "ImportPath": "example.com/mod/internal/twohop",
                "Dir": str(mod_dir / "internal/twohop"),
                "Imports": ["example.com/mod/internal/imp"],
                "TestImports": [],
                "XTestImports": [],
            },
            {
                "ImportPath": "example.com/mod/cmd/app",
                "Dir": str(mod_dir / "cmd/app"),
                "Imports": ["example.com/mod/internal/twohop"],
                "TestImports": [],
                "XTestImports": [],
            },
        ]

    def test_direct_importer_expansion_and_non_transitive(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            mod_dir = repo / "agents-plugin-tool"
            pkgs = self._sample_packages(mod_dir)

            result = SEL.select_packages(
                [
                    "agents-plugin-tool/internal/base/base.go",
                    "docs/readme.md",
                    "agents-plugin-wsflow/runtime.json",
                ],
                pkgs,
                mod_dir,
                repo_root=repo,
            )

            self.assertEqual(result["changed_packages"], ["./internal/base"])
            self.assertEqual(
                result["direct_importers"],
                ["./internal/imp", "./internal/testimp", "./internal/xtestimp"],
            )
            self.assertEqual(
                result["selected_packages"],
                [
                    "./internal/base",
                    "./internal/imp",
                    "./internal/testimp",
                    "./internal/xtestimp",
                ],
            )
            self.assertNotIn("./internal/twohop", result["selected_packages"])
            self.assertNotIn("./cmd/app", result["selected_packages"])

    def test_embed_and_package_local_files_map_to_enclosing_package(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            mod_dir = repo / "agents-plugin-tool"
            pkgs = [
                {
                    "ImportPath": "example.com/mod/internal/ui",
                    "Dir": str(mod_dir / "internal/ui"),
                    "Imports": [],
                },
                {
                    "ImportPath": "example.com/mod/internal/ui/sub",
                    "Dir": str(mod_dir / "internal/ui/sub"),
                    "Imports": [],
                },
            ]

            result = SEL.select_packages(
                [
                    "internal/ui/assets/style.css",
                    "internal/ui/testdata/fixture.json",
                    "internal/ui/sub/data.txt",
                    "scripts/helper.py",
                ],
                pkgs,
                mod_dir,
                repo_root=repo,
            )
            self.assertEqual(result["changed_packages"], ["./internal/ui", "./internal/ui/sub"])
            self.assertEqual(result["direct_importers"], [])

    def test_self_xtest_import_not_duplicated_in_direct_importers(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            mod_dir = repo / "agents-plugin-tool"
            pkgs = [
                {
                    "ImportPath": "example.com/mod/internal/alpha",
                    "Dir": str(mod_dir / "internal/alpha"),
                    "XTestImports": ["example.com/mod/internal/alpha"],
                }
            ]
            result = SEL.select_packages(
                ["internal/alpha/alpha.go"],
                pkgs,
                mod_dir,
                repo_root=repo,
            )
            self.assertEqual(result["changed_packages"], ["./internal/alpha"])
            self.assertEqual(result["direct_importers"], [])
            self.assertEqual(result["selected_packages"], ["./internal/alpha"])

    def test_files_mode_json_and_empty_selection(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            mod_dir = repo / "agents-plugin-tool"
            mod_dir.mkdir(parents=True)
            pkgs = self._sample_packages(mod_dir)

            stdout = io.StringIO()
            with (
                mock.patch.object(SEL, "load_go_packages", return_value=pkgs),
                mock.patch.object(sys, "stdout", stdout),
            ):
                rc = SEL.main([
                    "--module-dir", str(mod_dir),
                    "--repo", str(repo),
                    "--files", "agents-plugin-tool/internal/imp/imp.go",
                    "--json",
                ])
            self.assertEqual(rc, 0)
            data = json.loads(stdout.getvalue())
            self.assertEqual(data["changed_packages"], ["./internal/imp"])
            self.assertEqual(data["direct_importers"], ["./internal/twohop"])
            self.assertEqual(data["selected_packages"], ["./internal/imp", "./internal/twohop"])

            empty_out = io.StringIO()
            with (
                mock.patch.object(SEL, "load_go_packages", return_value=pkgs),
                mock.patch.object(sys, "stdout", empty_out),
            ):
                rc_empty = SEL.main([
                    "--module-dir", str(mod_dir),
                    "--files", "ai-docs/manuals/testing.md",
                    "--run",
                ])
            self.assertEqual(rc_empty, 0)
            self.assertEqual(empty_out.getvalue(), "")

    def test_run_dry_run_and_exec_with_test_args(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            mod_dir = repo / "agents-plugin-tool"
            mod_dir.mkdir(parents=True)
            pkgs = self._sample_packages(mod_dir)

            dry_out = io.StringIO()
            with (
                mock.patch.object(SEL, "load_go_packages", return_value=pkgs),
                mock.patch.object(sys, "stdout", dry_out),
            ):
                rc = SEL.main([
                    "--module-dir", str(mod_dir),
                    "--files", "internal/imp/imp.go",
                    "--run",
                    "--dry-run",
                    "--test-args", "-short -count=1",
                ])
            self.assertEqual(rc, 0)
            self.assertEqual(
                dry_out.getvalue().strip(),
                "go test -short -count=1 ./internal/imp ./internal/twohop",
            )

            captured = {}

            def fake_run(cmd, cwd=None, env=None, check=False):
                captured["cmd"] = cmd
                captured["cwd"] = cwd
                captured["env"] = env
                return subprocess.CompletedProcess(cmd, 0)

            with (
                mock.patch.object(SEL, "load_go_packages", return_value=pkgs),
                mock.patch.object(SEL.subprocess, "run", side_effect=fake_run),
            ):
                rc_exec = SEL.main([
                    "--module-dir", str(mod_dir),
                    "--files", "internal/imp/imp.go",
                    "--run",
                    "--",
                    "-short",
                    "-run",
                    "^TestAlpha$",
                ])
            self.assertEqual(rc_exec, 0)
            self.assertEqual(
                captured["cmd"],
                ["go", "test", "-short", "-run", "^TestAlpha$", "./internal/imp", "./internal/twohop"],
            )
            self.assertEqual(Path(captured["cwd"]).resolve(), mod_dir)
            self.assertNotIn("WS_MCP_NAMESPACE", captured["env"])

    def test_git_absent_skips_gracefully_exit_zero(self):
        with tempfile.TemporaryDirectory() as tmp:
            non_git = Path(tmp).resolve()
            mod_dir = non_git / "agents-plugin-tool"
            mod_dir.mkdir(parents=True)

            proc = subprocess.run(
                [sys.executable, str(SCRIPT_PATH), "--module-dir", str(mod_dir), "--base", "main"],
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(proc.returncode, 0, msg=proc.stderr)
            self.assertIn("SKIP:", proc.stderr)
            self.assertEqual(proc.stdout.strip(), "")

    def test_real_tiny_go_module_and_files_from(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp).resolve()
            mod_dir = repo / "agents-plugin-tool"
            (mod_dir / "internal/base").mkdir(parents=True)
            (mod_dir / "internal/direct").mkdir(parents=True)
            (mod_dir / "internal/xtestpkg").mkdir(parents=True)
            (mod_dir / "internal/twohop").mkdir(parents=True)

            (mod_dir / "go.mod").write_text("module example.com/tiny\n\ngo 1.23\n", encoding="utf-8")
            (mod_dir / "internal/base/base.go").write_text("package base\n\nfunc Value() int { return 1 }\n", encoding="utf-8")
            (mod_dir / "internal/direct/direct.go").write_text(
                'package direct\n\nimport "example.com/tiny/internal/base"\n\nfunc Use() int { return base.Value() }\n',
                encoding="utf-8",
            )
            (mod_dir / "internal/xtestpkg/xtestpkg.go").write_text("package xtestpkg\n", encoding="utf-8")
            (mod_dir / "internal/xtestpkg/xtestpkg_test.go").write_text(
                'package xtestpkg_test\n\nimport (\n\t"testing"\n\t"example.com/tiny/internal/base"\n)\n\nfunc TestUse(t *testing.T) { _ = base.Value() }\n',
                encoding="utf-8",
            )
            (mod_dir / "internal/twohop/twohop.go").write_text(
                'package twohop\n\nimport "example.com/tiny/internal/direct"\n\nfunc Deep() int { return direct.Use() }\n',
                encoding="utf-8",
            )
            files_list = repo / "changed.txt"
            files_list.write_text("# comment\nagents-plugin-tool/internal/base/base.go\n", encoding="utf-8")

            proc = subprocess.run(
                [
                    sys.executable,
                    str(SCRIPT_PATH),
                    "--module-dir", str(mod_dir),
                    "--repo", str(repo),
                    "--files-from", str(files_list),
                ],
                capture_output=True,
                text=True,
                check=False,
            )
            self.assertEqual(proc.returncode, 0, msg=proc.stderr)
            self.assertEqual(
                proc.stdout.splitlines(),
                ["./internal/base", "./internal/direct", "./internal/xtestpkg"],
            )


if __name__ == "__main__":
    unittest.main()
