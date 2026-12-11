#!/usr/bin/env python3
"""Exercise the real shard runner with a tiny fake Go tool under system Bash."""
import os
from pathlib import Path
import signal
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("ci-test-shard.sh").resolve()


class ShardBoundaryTest(unittest.TestCase):
    def run_case(self, body, timeout="1s", expected=0):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "internal/wsagent").mkdir(parents=True)
            (root / "scripts").mkdir()
            target = root / "scripts/ci-test-shard.sh"
            target.write_bytes(SCRIPT.read_bytes())
            (root / "binary").write_text("#!/bin/bash\n" + body)
            go = root / "go"
            go.write_text("""#!/bin/bash
case "$*" in
  "env GOEXE") exit 0 ;;
  *"-list ."*) printf 'TestA\nTestB\n'; exit 0 ;;
  "test -c"*) cp "$FIXTURE_ROOT/binary" "$4"; chmod +x "$4"; exit 0 ;;
esac
exit 2
""")
            go.chmod(0o755)
            env = dict(os.environ, PATH=tmp + os.pathsep + os.environ["PATH"],
                       FIXTURE_ROOT=tmp, PYTHON_BIN="/usr/bin/true",
                       CI_TEST_SHARD_PREPARED_ASSETS="",
                       CI_TEST_SHARD_MAX_RUN_BYTES="10")
            try:
                out = subprocess.run(
                    ["/bin/bash", str(target), "wsagent", "0", "1", "-timeout", timeout],
                    env=env, capture_output=True, text=True, timeout=75)
                self.assertEqual(out.returncode, expected, out.stdout + out.stderr)
                self.assertIn("captured-output", out.stdout)
                self.assertIn("elapsed=", out.stderr)
                return out.stdout + out.stderr
            finally:
                pidfile = root / "grandchild"
                if pidfile.exists():
                    try:
                        for pid in pidfile.read_text().split():
                            os.kill(int(pid), signal.SIGKILL)
                    except ProcessLookupError:
                        pass

    def test_grandchild_stdout(self):
        self.run_case('echo captured-output\nsleep 120 &\necho $! >> "$FIXTURE_ROOT/grandchild"\nexit 0\n')

    def test_go_timeout_failfast(self):
        out = self.run_case("echo captured-output\necho 'panic: test timed out after 1s'\nexit 2\n",
                            expected=124)
        self.assertNotIn("batch 2 start", out)

    def test_ordinary_failure_at_timeout_boundary(self):
        out = self.run_case(
            "echo captured-output\nsleep 1\nexit 7\n", expected=7)
        self.assertIn("batch 2 start", out)
        self.assertNotIn("WATCHDOG TIMEOUT", out)

    def test_watchdog(self):
        out = self.run_case("echo captured-output\nwhile :; do :; done\n", expected=124)
        self.assertIn("WATCHDOG TIMEOUT", out)
        self.assertNotIn("batch 2 start", out)


if __name__ == "__main__":
    unittest.main()
