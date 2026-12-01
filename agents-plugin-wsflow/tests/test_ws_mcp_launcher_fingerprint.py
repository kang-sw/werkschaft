import importlib.util
import json
import os
import tempfile
import unittest
from pathlib import Path


LAUNCHER_PATH = Path(__file__).resolve().parents[1] / "bin" / "ws-mcp-launcher.py"


def load_launcher():
    spec = importlib.util.spec_from_file_location("ws_mcp_launcher", LAUNCHER_PATH)
    module = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(module)
    return module


class SourceFingerprintDependencyDirsTest(unittest.TestCase):
    def test_node_modules_anywhere_under_tool_dir_is_not_fingerprinted(self):
        launcher = load_launcher()
        with tempfile.TemporaryDirectory() as temp_dir:
            root = Path(temp_dir)
            plugin_dir = root / "devenv" / "agents-plugin-wsflow"
            plugin_dir.mkdir(parents=True)
            source_root = root / "devenv"
            tool_dir = source_root / "agents-plugin-tool"
            (tool_dir / "cmd" / "ws-mcp").mkdir(parents=True)
            go_binary = source_root / "bin" / "go"
            go_binary.parent.mkdir(parents=True)
            go_binary.write_text("#!/bin/sh\n", encoding="utf-8")
            go_binary.chmod(0o755)
            (plugin_dir / ".local-devenv-runtime").write_text(json.dumps({
                "schema_version": 1, "source_root": str(source_root),
                "tool_dir": str(tool_dir), "go": str(go_binary),
            }) + "\n", encoding="utf-8")
            source = tool_dir / "frontend" / "src" / "mod.ts"
            source.parent.mkdir(parents=True)
            source.write_text("export {};\n", encoding="utf-8")

            def fingerprint():
                value = launcher.local_devenv_source_fingerprint(plugin_dir, "linux")
                self.assertIsNotNone(value)
                return value

            def touch(path, content):
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(content, encoding="utf-8")
                os.utime(path, ns=(1_000_000_000, 1_000_000_000 + len(content)))

            baseline = fingerprint()
            dependency = tool_dir / "frontend" / "node_modules" / "pkg" / "index.js"
            touch(dependency, "one")
            self.assertEqual(fingerprint(), baseline)
            touch(dependency, "one changed")
            self.assertEqual(fingerprint(), baseline)
            dependency.unlink()
            self.assertEqual(fingerprint(), baseline)
            # Source edits count; regenerated outputs do not create source drift.
            touch(source, "export const changed = 1;\n")
            changed = fingerprint()
            self.assertNotEqual(changed, baseline)
            touch(tool_dir / "internal" / "wsdashboard" / "assets" / "generated" / "m.mjs", "export {};")
            self.assertEqual(fingerprint(), changed)


if __name__ == "__main__":
    unittest.main()
