"""Isolated fixtures for both installers' embedded Python persistence steps."""
import json
import re
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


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
                                    subprocess.run([sys.executable, "-c", code, *map(str, args)],
                                                   check=True, capture_output=True, text=True)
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
                                    local = json.loads((cache / "wsflow/.local-devenv-runtime").read_text())
                                    self.assertEqual(local["source_root"], str(repo))
                                    self.assertEqual(local["tool_dir"], str(repo / "agents-plugin-tool"))
                                    self.assertEqual(local["go"], "custom-go")


if __name__ == "__main__":
    unittest.main(verbosity=2)
