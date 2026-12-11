"""Regression tests for importing the launcher on Python 3.9."""

import json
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
import json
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
    symlinked = root / "symlinked"
    broken = root / "broken"
    loop_a = root / "loop-a"
    loop_b = root / "loop-b"
    try:
        symlinked.symlink_to(existing, target_is_directory=True)
        broken.symlink_to(root / "missing-target")
        loop_a.symlink_to(loop_b)
        loop_b.symlink_to(loop_a)
    except (OSError, NotImplementedError):
        print("SYMLINKS_UNAVAILABLE")
        raise SystemExit(0)
    print(json.dumps({
        "expected_resolved": str(existing.resolve()),
        "resolved": str(module.proxy_cache_root({"WS_CACHE_HOME": str(symlinked)})),
        "missing": str(module.proxy_cache_root({"WS_CACHE_HOME": str(missing)})),
        "expected_missing": str(missing),
        "broken": str(module.proxy_cache_root({"WS_CACHE_HOME": str(broken)})),
        "expected_broken": str(broken),
        "loop": str(module.proxy_cache_root({"WS_CACHE_HOME": str(loop_a)})),
        "expected_loop": str(loop_a),
    }))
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
                if probed.stdout.strip() == "SYMLINKS_UNAVAILABLE":
                    self.skipTest(f"{interpreter} cannot create symlinks")
                result = json.loads(probed.stdout)
                self.assertEqual(result["resolved"], result["expected_resolved"])
                self.assertEqual(result["missing"], result["expected_missing"])
                self.assertEqual(result["broken"], result["expected_broken"])
                self.assertEqual(result["loop"], result["expected_loop"])


if __name__ == "__main__":
    unittest.main()
