"""Regression tests for importing the launcher on Python 3.9."""

import os
from pathlib import Path
import subprocess
import sys
import unittest


LAUNCHER_PATH = Path(__file__).resolve().parents[1] / "bin" / "ws-mcp-launcher.py"


class LauncherPython39CompatibilityTests(unittest.TestCase):
    def python_interpreters(self):
        interpreters = [sys.executable]
        system_python = Path("/usr/bin/python3")
        if system_python.is_file() and os.access(system_python, os.X_OK):
            resolved = system_python.resolve()
            if Path(sys.executable).resolve() != resolved:
                interpreters.append(str(system_python))
        return interpreters

    def test_launcher_compiles_and_imports_without_starting_runtime(self):
        import_code = """
import importlib.util
import sys

path = sys.argv[1]
spec = importlib.util.spec_from_file_location("ws_mcp_launcher_py39", path)
module = importlib.util.module_from_spec(spec)
assert spec.loader is not None
spec.loader.exec_module(module)
print("launcher import ok")
"""
        for interpreter in self.python_interpreters():
            with self.subTest(interpreter=interpreter):
                compiled = subprocess.run(
                    [interpreter, "-m", "py_compile", str(LAUNCHER_PATH)],
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(compiled.returncode, 0, compiled.stderr)

                imported = subprocess.run(
                    [interpreter, "-c", import_code, str(LAUNCHER_PATH)],
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(imported.returncode, 0, imported.stderr)
                self.assertEqual(imported.stdout.strip(), "launcher import ok")

    def test_proxy_cache_root_resolves_existing_and_falls_back_for_missing_paths(self):
        probe_code = """
import importlib.util
import sys
import tempfile
from pathlib import Path

path = sys.argv[1]
spec = importlib.util.spec_from_file_location("ws_mcp_launcher_py39_probe", path)
module = importlib.util.module_from_spec(spec)
assert spec.loader is not None
spec.loader.exec_module(module)
with tempfile.TemporaryDirectory() as temp:
    root = Path(temp)
    existing = root / "existing"
    existing.mkdir()
    missing = root / "missing"
    print(module.proxy_cache_root({"WS_CACHE_HOME": str(existing)}))
    print(module.proxy_cache_root({"WS_CACHE_HOME": str(missing)}))
"""
        for interpreter in self.python_interpreters():
            with self.subTest(interpreter=interpreter):
                probed = subprocess.run(
                    [interpreter, "-c", probe_code, str(LAUNCHER_PATH)],
                    capture_output=True,
                    text=True,
                    check=False,
                )
                self.assertEqual(probed.returncode, 0, probed.stderr)
                lines = probed.stdout.splitlines()
                self.assertEqual(len(lines), 2)
                self.assertEqual(Path(lines[0]).name, "existing")
                self.assertEqual(Path(lines[1]).name, "missing")


if __name__ == "__main__":
    unittest.main()
