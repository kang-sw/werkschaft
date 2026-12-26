"""Isolated fixtures for both installers' embedded Python persistence steps."""
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
# Soft-deprecation notice lines both installers print, worded identically.
NOTICE_LINES = (
    "Deprecated: the standalone wsflow plugin for Claude Code and Codex may be removed in a future release.",
    "Existing installs keep working. Werkschaft Desktop and its dashboard are the recommended way to run "
    "wsflow: https://kang-sw.github.io/werkschaft/",
)


class InstallerFixtures(unittest.TestCase):
    def test_marketplaces(self):
        for name in (".claude-plugin/marketplace.json", ".agents/plugins/marketplace.json"):
            data = json.loads((ROOT / name).read_text())
            self.assertEqual([p["name"] for p in data["plugins"]], ["wsflow"])
            source = data["plugins"][0]["source"]
            self.assertEqual(source if isinstance(source, str) else source["path"],
                             "./agents-plugin-wsflow")

    def test_installer_matrix(self):
        for suffix in ("sh", "ps1"):
            text = (ROOT / ("scripts/install-claude-plugin." + suffix)).read_text()
            if suffix == "sh":
                blocks = dict(re.findall(r"<<'([A-Z]+)'\n(.*?)\n\1", text, re.S))
                snapshot = blocks["SNAPSHOTEOF"]
                # PYEOF is reused; select the settings block by its arguments.
                settings = text.split('<<\'PYEOF\'\n', 1)[1].split("\nPYEOF", 1)[0]
                records = blocks["RECORDSEOF"]
            else:
                blocks = dict(re.findall(r"\$(\w+) = @'\n(.*?)\n'@", text, re.S))
                snapshot, settings, records = (blocks[k] for k in
                                                ("snapshotCode", "settingsCode", "recordsCode"))
            self.assertNotIn("claude plugin install ws@", text)
            for line in NOTICE_LINES:
                self.assertEqual(text.count(line), 1, (suffix, line))
            self.assertIn("run manually after install: claude plugin install wsflow@", text)
            self.assertIn("run manually: claude plugin install wsflow@", text)
            for mode in ("fresh", "ws", "wsflow", "mixed"):
                for version in (1, 2):
                    with self.subTest(installer=suffix, mode=mode, version=version):
                        with tempfile.TemporaryDirectory(prefix="wsflow-installer-") as tmp:
                            base = Path(tmp)
                            repo, cache = base / "repo", base / "cache"
                            source = repo / "agents-plugin-wsflow"
                            (source / ".claude-plugin").mkdir(parents=True)
                            marker = '{"source_root":"custom","tool_dir":"custom-tool"}\n'
                            (source / ".local-devenv-runtime").write_text(marker)
                            (source / ".claude-plugin/plugin.json").write_text(
                                json.dumps({"name": "wsflow", "version": "fixture"}))
                            (cache / "ws").mkdir(parents=True)
                            state = base / "settings.json"
                            installed = base / "installed.json"
                            enabled = {"other@other": True}
                            plugins = {"other@other": {"custom": 42}}
                            for identity in ("ws", "wsflow"):
                                if mode in (identity, "mixed"):
                                    key = identity + "@kang-sw-devenv"
                                    enabled[key] = True
                                    rec = {"installPath": "/old/" + identity, "custom": identity}
                                    plugins[key] = [rec] if version == 2 else rec
                            unrelated = {"other": {"source": {"path": "custom"}}}
                            state.write_text(json.dumps({"enabledPlugins": enabled,
                                                         "extraKnownMarketplaces": unrelated,
                                                         "custom": {"keep": 7}}))
                            installed.write_text(json.dumps({"version": version, "plugins": plugins}))
                            for repeat in range(2):
                                def run(code, *args):
                                    result = subprocess.run([sys.executable, "-c", code, *map(str, args)],
                                                            capture_output=True, text=True)
                                    self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                                run(snapshot, repo, cache, *([] if suffix == "sh" else ["custom-go"]))
                                if suffix == "sh":
                                    run(settings, state, base / "claude.json", repo, cache)
                                else:
                                    run(settings, state, cache)
                                run(records, installed, cache / "wsflow")
                                result = json.loads(state.read_text())
                                self.assertEqual(result["enabledPlugins"],
                                                 {"other@other": True, "wsflow@kang-sw-devenv": True})
                                self.assertEqual(result["custom"], {"keep": 7})
                                self.assertEqual(result["extraKnownMarketplaces"]["other"], unrelated["other"])
                                result = json.loads(installed.read_text())["plugins"]
                                self.assertEqual(set(result), {"other@other", "wsflow@kang-sw-devenv"})
                                self.assertEqual(result["other@other"], {"custom": 42})
                                rec = result["wsflow@kang-sw-devenv"]
                                if isinstance(rec, list):
                                    self.assertEqual(len(rec), 1)
                                    rec = rec[0]
                                self.assertEqual(rec["installPath"], str(cache / "wsflow"))
                                if mode in ("wsflow", "mixed"):
                                    self.assertEqual(rec["custom"], "wsflow")
                                self.assertFalse((cache / "ws").exists())
                                self.assertTrue((cache / "wsflow").is_dir())
                                if suffix == "sh":
                                    self.assertEqual((cache / "wsflow/.local-devenv-runtime").read_text(), marker)
                                else:
                                    self.assertEqual((cache / "wsflow/.local-devenv-runtime").read_text(), marker)

    def test_real_entrypoints(self):
        for suffix in ("sh", "ps1"):
            if suffix == "ps1" and not shutil.which("pwsh"):
                self.skipTest("pwsh required for PowerShell entrypoint")
            for mode in ("fresh", "ws", "wsflow", "mixed", "scoped", "project-only",
                         "fail-settings", "fail-known", "fail-records"):
                with self.subTest(installer=suffix, mode=mode):
                    with tempfile.TemporaryDirectory(prefix="wsflow-entrypoint-") as tmp:
                        root = Path(tmp)
                        repo, home = root / "repo", root / "home"
                        (repo / "scripts").mkdir(parents=True)
                        home.mkdir()
                        script = repo / "scripts" / ("install-claude-plugin." + suffix)
                        shutil.copyfile(ROOT / "scripts" / script.name, script)
                        source = repo / "agents-plugin-wsflow"
                        (source / ".claude-plugin").mkdir(parents=True)
                        (source / ".claude-plugin/plugin.json").write_text(json.dumps({
                            "name": "wsflow", "version": "fixture-new", "description": "fixture"}))
                        (repo / "agents-plugin-tool/cmd/ws-mcp").mkdir(parents=True)
                        cache = home / ".claude/plugins/ws-plugin"
                        cache.mkdir(parents=True)
                        (cache / "unrelated").write_text("keep")
                        records, enabled = {"other@other": {"custom": 42}}, {"other@other": True}
                        marker = '{"source_root":"custom-source","tool_dir":"custom-tool","custom":7}\n'
                        for identity in ("ws", "wsflow"):
                            if mode in (identity, "mixed") or (identity == "wsflow" and mode in ("scoped", "project-only")) or (identity == "ws" and mode.startswith("fail-")):
                                old = cache / identity
                                old.mkdir()
                                (old / ".local-devenv-runtime").write_text(marker)
                                records[identity + "@kang-sw-devenv"] = [{
                                    "installPath": str(old), "version": "old", "custom": identity,
                                    "installedAt": "original", "scope": "user"}]
                                enabled[identity + "@kang-sw-devenv"] = True
                        scoped = [{"scope": scope, "projectPath": "/project-a", "custom": scope,
                                   "installPath": "/project-cache/" + scope} for scope in ("project", "local")]
                        if mode in ("scoped", "project-only"):
                            user = records["wsflow@kang-sw-devenv"] if mode == "scoped" else []
                            records["wsflow@kang-sw-devenv"] = scoped + user
                        settings = home / ".claude/settings.json"
                        settings.write_text(json.dumps({"enabledPlugins": enabled, "custom": 17,
                            "extraKnownMarketplaces": {"other": {"custom": 42}}}))
                        installed = home / ".claude/plugins/installed_plugins.json"
                        installed.write_text(json.dumps({"version": 2, "plugins": records}))
                        known = home / ".claude/plugins/known_marketplaces.json"
                        known.write_text(json.dumps({"other": {"custom": 42}}))
                        fakebin = root / "bin"
                        fakebin.mkdir()
                        claude = fakebin / "claude"
                        claude.write_text("#!/usr/bin/env python3\n" + '''import json, os, sys
from pathlib import Path
assert sys.argv[1:] == ["plugin", "install", "wsflow@kang-sw-devenv"], sys.argv
path = Path(os.environ["HOME"]) / ".claude/plugins/installed_plugins.json"
data = json.loads(path.read_text())
rows = data["plugins"].setdefault("wsflow@kang-sw-devenv", [])
if not any(row.get("scope", "user") == "user" for row in rows):
    rows.append({"installPath": "cli-cache", "scope": "user"})
path.write_text(json.dumps(data))
''')
                        claude.chmod(0o755)
                        env = dict(os.environ, HOME=str(home), USERPROFILE=str(home),
                                   PATH=str(fakebin) + os.pathsep + os.environ["PATH"])
                        command = ["bash", str(script)] if suffix == "sh" else [
                            "pwsh", "-NoProfile", "-File", str(script)]
                        if mode.startswith("fail-"):
                            # Inject the actual persistence error in the child interpreter;
                            # unlike chmod this also works when the test host runs as root.
                            (fakebin / "sitecustomize.py").write_text('''import builtins, os
original = builtins.open
def checked(file, mode="r", *args, **kwargs):
    if os.fspath(file) == os.environ.get("INSTALLER_DENY_WRITE") and "w" in mode:
        raise PermissionError("fixture registration write denied")
    return original(file, mode, *args, **kwargs)
builtins.open = checked
''')
                            env["PYTHONPATH"] = str(fakebin)
                            env["INSTALLER_DENY_WRITE"] = str({"fail-settings": settings,
                                "fail-known": known, "fail-records": installed}[mode])
                            failed = subprocess.run(command, env=env, text=True, capture_output=True)
                            self.assertNotEqual(failed.returncode, 0, failed.stdout + failed.stderr)
                            for line in NOTICE_LINES:
                                self.assertIn(line, failed.stdout + failed.stderr)
                            self.assertIn("fixture registration write denied", failed.stderr)
                            before = json.loads(installed.read_text())["plugins"]["ws@kang-sw-devenv"][0]
                            self.assertTrue(Path(before["installPath"]).is_dir())
                            self.assertEqual((Path(before["installPath"]) / ".local-devenv-runtime").read_text(), marker)
                            del env["INSTALLER_DENY_WRITE"]
                        for repeat in range(2):
                            completed = subprocess.run(command, env=env, text=True, capture_output=True)
                            self.assertEqual(completed.returncode, 0, completed.stdout + completed.stderr)
                            # The notice is non-blocking: printed once, install still succeeds.
                            for line in NOTICE_LINES:
                                self.assertEqual((completed.stdout + completed.stderr).count(line), 1,
                                                 completed.stdout + completed.stderr)
                            data = json.loads(settings.read_text())
                            self.assertEqual(data["enabledPlugins"], {"other@other": True,
                                                                     "wsflow@kang-sw-devenv": True})
                            self.assertEqual(data["custom"], 17)
                            self.assertEqual(data["extraKnownMarketplaces"]["other"], {"custom": 42})
                            self.assertEqual(json.loads(known.read_text())["other"], {"custom": 42})
                            installed_data = json.loads(installed.read_text())["plugins"]
                            self.assertEqual(set(installed_data), {"other@other", "wsflow@kang-sw-devenv"})
                            self.assertEqual(installed_data["other@other"], {"custom": 42})
                            rows = installed_data["wsflow@kang-sw-devenv"]
                            self.assertEqual([row for row in rows if row["scope"] != "user"],
                                             scoped if mode in ("scoped", "project-only") else [])
                            users = [row for row in rows if row["scope"] == "user"]
                            self.assertEqual(len(users), 1)
                            rec = users[0]
                            self.assertEqual(rec["installPath"], str(cache / "wsflow"))
                            self.assertEqual(rec["version"], "fixture-new")
                            if mode in ("wsflow", "mixed", "scoped"):
                                self.assertEqual(rec["custom"], "wsflow")
                                self.assertEqual(rec["installedAt"], "original")
                            if mode != "fresh":
                                self.assertEqual((cache / "wsflow/.local-devenv-runtime").read_text(), marker)
                            self.assertEqual((cache / "unrelated").read_text(), "keep")
                            self.assertFalse((cache / "ws").exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
