#!/usr/bin/env python3
"""Fast isolated contracts for the command retry CLI and its absolute budgets."""
import contextlib
import datetime
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

SCRIPT = Path(__file__).with_name("ci_retry.py").resolve()
spec = importlib.util.spec_from_file_location("ci_retry_under_test", SCRIPT)
retry = importlib.util.module_from_spec(spec)
spec.loader.exec_module(retry)


def clean_env(root):
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(("WS_TEST_", "WS_SHARD_", "GITHUB_", "CI_TEST_SHARD_"))
           and k not in ("RUNNER_TEMP", "WS_RETRY_INPUT", "WS_RUN_STARTED_AT",
                         "WS_JOB_STARTED_AT", "PYTHON_BIN")}
    (root / "tmp").mkdir(exist_ok=True)
    env.update(RUNNER_TEMP=str(root), TMPDIR=str(root / "tmp"), PYTHONDONTWRITEBYTECODE="1")
    return env


class CommandRetryTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.env = clean_env(self.root)

    def cli(self, args, env=None):
        return subprocess.run([sys.executable, "-B", str(SCRIPT)] + args,
                              env=self.env if env is None else env, cwd=self.root,
                              capture_output=True, text=True, timeout=180)

    def command(self, success):
        child = self.root / "child.py"
        child.write_text("""
import os, pathlib, sys
p = pathlib.Path("attempts")
n = int(p.read_text()) + 1 if p.exists() else 1
p.write_text(str(n))
assert os.environ["WS_TEST_RETRY_ACTIVE"] == "1"
print("stdout-attempt-" + str(n), flush=True)
print("stderr-attempt-" + str(n), file=sys.stderr, flush=True)
sys.exit(0 if n >= int(sys.argv[1]) else 7)
""")
        return [sys.executable, "-B", str(child), str(success)]

    def run_child(self, success, extra=None):
        env = dict(self.env, **(extra or {}))
        return self.cli(["run", "fixture label", "--"] + self.command(success), env)

    def test_unicode_child_output_replays_under_strict_charmap_stdout(self):
        payload = "\u2714 pass \u2139 info\n".encode("utf-8")
        child = self.root / "unicode_child.py"
        child.write_text("""
import sys
sys.stdout.buffer.write(%r)
sys.stdout.buffer.flush()
sys.exit(0)
""" % payload)
        for encoding in ("cp1252:strict", "ascii:strict"):
            with self.subTest(encoding=encoding):
                label = "unicode-" + encoding.replace(":", "-")
                env = dict(self.env, PYTHONIOENCODING=encoding)
                out = subprocess.run(
                    [sys.executable, "-B", str(SCRIPT), "run", label, "--",
                     sys.executable, "-B", str(child)],
                    env=env, cwd=self.root, capture_output=True, timeout=180)
                self.assertEqual(out.returncode, 0, out.stderr.decode("utf-8", "replace"))
                self.assertNotIn(b"UnicodeEncodeError", out.stdout + out.stderr)
                self.assertIn(payload, out.stdout)
                log = next((self.root / "ci-retry-logs").glob(label + "-*-attempt-1.log"))
                self.assertEqual(log.read_bytes(), payload)

    def test_initial_pass(self):
        out = self.run_child(1)
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        self.assertEqual((self.root / "attempts").read_text(), "1")
        self.assertIn("PASS; attempts=1", out.stdout)

    def test_default_five_retries_and_attempt_logs(self):
        out = self.run_child(6)
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        self.assertIn("recovered flake; attempts=6", out.stdout)
        logs = self.root / "ci-retry-logs"
        self.assertEqual(len(list(logs.glob("*-attempt-*.log"))), 6)
        for n in range(1, 7):
            log = next(logs.glob("*-attempt-%d.log" % n)).read_text()
            self.assertIn("stdout-attempt-%d" % n, log)
            self.assertIn("stderr-attempt-%d" % n, log)
            self.assertIn("stdout-attempt-%d" % n, out.stdout)
        self.assertIn("recovered flake", next(logs.glob("*-summary.log")).read_text())

    def test_exhaustion(self):
        out = self.run_child(7)
        self.assertEqual(out.returncode, 7, out.stdout + out.stderr)
        self.assertEqual((self.root / "attempts").read_text(), "6")

    def test_zero_and_expired_window_still_run_initial_command(self):
        for extra in ({"WS_TEST_MAX_RETRIES": "0"}, {"WS_TEST_RETRY_DEADLINE": "1"}):
            with self.subTest(extra=extra):
                (self.root / "attempts").unlink(missing_ok=True)
                out = self.run_child(2, extra)
                self.assertEqual(out.returncode, 7, out.stdout + out.stderr)
                self.assertEqual((self.root / "attempts").read_text(), "1")

    def test_nested_wrapper_does_not_multiply_attempts(self):
        out = self.run_child(2, {"WS_TEST_RETRY_ACTIVE": "1"})
        self.assertEqual(out.returncode, 7)
        self.assertEqual((self.root / "attempts").read_text(), "1")

    def test_invalid_cli_inputs(self):
        for args, extra in [
            (["run", "empty", "--"], {}),
            (["deadline", "--job-minutes", "0"], {}),
            (["run", "bad", "--", "ignored"], {"WS_TEST_MAX_RETRIES": "-1"}),
            (["run", "bad", "--", "ignored"], {"WS_TEST_RETRY_DEADLINE": "nan"}),
            (["run", "go", "--", "go", "test", "./..."], {}),
        ]:
            with self.subTest(args=args, extra=extra):
                self.assertEqual(self.cli(args, dict(self.env, **extra)).returncode, 2)

    def test_deadline_cli_delayed_jobs_and_forwarded_input_never_extend_run(self):
        start = 1700000000
        iso = datetime.datetime.fromtimestamp(start, datetime.timezone.utc).isoformat()
        for delay, minutes, supplied, effective, forwarded in [
            (0, 15, "", 900, 1800),
            (600, 40, "", 1800, 1800),
            (600, 50, str(start + 5000), 1800, 1800),
            (600, 40, str(start + 700), 700, 700),
            (600, 15, "", 1500, 1800),
            (1900, 40, "", 1800, 1800),
        ]:
            with self.subTest(delay=delay, minutes=minutes, supplied=supplied):
                envfile, output = self.root / "env", self.root / "output"
                envfile.write_text("existing=value\n")
                output.write_text("existing=value\n")
                env = dict(self.env, WS_RUN_STARTED_AT=iso,
                           WS_JOB_STARTED_AT=str(start + delay), WS_RETRY_INPUT=supplied,
                           GITHUB_ENV=str(envfile), GITHUB_OUTPUT=str(output))
                out = self.cli(["deadline", "--job-minutes", str(minutes)], env)
                self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
                self.assertEqual(envfile.read_text(),
                                 "existing=value\nWS_TEST_RETRY_DEADLINE=%d\n" % (start + effective))
                self.assertEqual(output.read_text(),
                                 "existing=value\nretry_deadline=%d\n" % (start + forwarded))

    def test_deadline_rejects_invalid_origin_and_input(self):
        base = dict(self.env, WS_RUN_STARTED_AT="2026-12-16T00:00:00Z",
                    WS_JOB_STARTED_AT="1700000000")
        for extra in ({"WS_RUN_STARTED_AT": "2026-12-16T00:00:00"},
                      {"WS_RUN_STARTED_AT": "bad"}, {"WS_RETRY_INPUT": "inf"},
                      {"WS_RETRY_INPUT": "0"}, {"WS_JOB_STARTED_AT": "-1"}):
            with self.subTest(extra=extra):
                self.assertEqual(self.cli(["deadline", "--job-minutes", "25"],
                                          dict(base, **extra)).returncode, 2)

    def test_expiry_between_attempts_uses_fake_clock(self):
        with mock.patch.dict(os.environ, dict(self.env, WS_TEST_RETRY_DEADLINE="100"), clear=True), \
             mock.patch.object(retry.time, "time", return_value=101), \
             mock.patch.object(retry, "attempt", return_value=(9, retry.GoEvidence())) as attempt, \
             contextlib.redirect_stdout(io.StringIO()):
            self.assertEqual(retry.run("expired", ["command"]), 9)
        self.assertEqual(attempt.call_count, 1)
        self.assertIsNone(attempt.call_args.args[2])

    def test_inflight_retry_expiry_kills_and_reaps_without_waiting(self):
        # A fake child advances time at the wait boundary; no scheduler delay needed.
        process = mock.Mock(pid=123456789, returncode=-9)
        process.wait.side_effect = [subprocess.TimeoutExpired("child", 1), -9]
        clock = mock.Mock(side_effect=[99, 101])
        with mock.patch.dict(os.environ, self.env, clear=True), \
             mock.patch.object(retry.subprocess, "Popen", return_value=process), \
             mock.patch.object(retry.time, "time", clock), \
             mock.patch.object(retry, "stop_tree") as stop, \
             mock.patch.object(retry.os, "killpg", create=True):
            code, _ = retry.attempt(["child"], self.root / "attempt.log", 100, False)
        self.assertEqual(code, 124)
        stop.assert_called_once_with(process)

    def test_growing_output_and_blocked_console_cannot_delay_retry_expiry(self):
        path = self.root / "attempt.log"
        payload = b"growing output\n" * 10000
        process = mock.Mock(pid=123456789, returncode=-9)
        stopped = False

        def wait(timeout):
            # A finite growing writer advances the fake clock at a wait
            # boundary, without depending on real process scheduling.
            with path.open("ab") as writer:
                writer.write(payload)
            raise subprocess.TimeoutExpired("child", timeout)

        def stop(child):
            nonlocal stopped
            self.assertIs(child, process)
            stopped = True

        def console_write(chunk):
            self.assertTrue(stopped, "console I/O while the retry is alive")
            return len(chunk)

        process.wait.side_effect = wait
        console = mock.Mock()
        console.write.side_effect = console_write
        console.flush.side_effect = lambda: self.assertTrue(stopped)
        with mock.patch.dict(os.environ, self.env, clear=True), \
             mock.patch.object(retry.subprocess, "Popen", return_value=process), \
             mock.patch.object(retry.time, "time", side_effect=[99, 100]), \
             mock.patch.object(retry, "stop_tree", side_effect=stop) as stop_mock, \
             mock.patch.object(retry.os, "killpg", create=True), \
             mock.patch.object(retry.sys, "stdout", console):
            code, _ = retry.attempt(["child"], path, 100, False)
        self.assertEqual(code, 124)
        stop_mock.assert_called_once_with(process)
        process.wait.assert_called_once_with(timeout=1)
        self.assertEqual(path.read_bytes(), payload)
        self.assertEqual("".join(call.args[0] for call in console.write.call_args_list),
                         payload.decode())

    def test_final_drain_uses_byte_snapshot_and_parses_complete_go_evidence(self):
        for growing, race in ((False, False), (False, True), (True, False), (True, True)):
            with self.subTest(growing=growing, race=race):
                path = self.root / "snapshot.log"
                # Split a multibyte character at the read boundary and leave
                # an optional terminal race diagnostic without a newline.
                payload = (b"x" * 65535 + "\u03bb\n".encode() +
                           json.dumps({"Action": "run", "Package": "example",
                                       "Test": "TestA"}).encode() + b"\n" +
                           json.dumps({"Action": "pass", "Package": "example",
                                       "Test": "TestA"}).encode() + (b"\nDATA RACE" if race else b""))
                appended = b"descendant output\n"
                reads = []
                process = mock.Mock(pid=123456789, returncode=0)

                class GrowingReader:
                    def __init__(self):
                        self.stream = path.open("rb")

                    def __enter__(self):
                        return self

                    def __exit__(self, *args):
                        self.stream.close()

                    def fileno(self):
                        return self.stream.fileno()

                    def tell(self):
                        return self.stream.tell()

                    def read(self, size):
                        reads.append(size)
                        chunk = self.stream.read(size)
                        # Finite simulation: the old EOF drain would chase
                        # these extra writes, while the snapshot ignores them.
                        if growing and len(reads) <= 4:
                            with path.open("ab") as writer:
                                writer.write(appended)
                        return chunk

                def opened(mode):
                    return path.open(mode) if mode == "wb" else GrowingReader()

                def wait(timeout):
                    with path.open("ab") as writer:
                        writer.write(payload)
                    return 0

                process.wait.side_effect = wait
                target = mock.Mock()
                target.open.side_effect = opened
                console = io.StringIO()
                with mock.patch.dict(os.environ, self.env, clear=True), \
                     mock.patch.object(retry.subprocess, "Popen", return_value=process), \
                     mock.patch.object(retry.time, "time", return_value=99), \
                     mock.patch.object(retry.os, "killpg", create=True), \
                     contextlib.redirect_stdout(console):
                    code, evidence = retry.attempt(["child"], target, 100, True)
                self.assertEqual(code, 0)
                self.assertEqual(reads, [65536, len(payload) - 65536])
                self.assertEqual(console.getvalue(), payload.decode())
                self.assertEqual(evidence.started, {("example", "TestA")})
                self.assertEqual(evidence.passed, {("example", "TestA")})
                self.assertEqual(evidence.fatal, growing or race)
                self.assertEqual(path.read_bytes(),
                                 payload + (appended * 2 if growing else b""))

    @unittest.skipUnless(shutil.which("go"), "Go toolchain required")
    def test_targeted_go_race_json_recovery_preserves_flags(self):
        (self.root / "go.mod").write_text("module example\n\ngo 1.23\n")
        (self.root / "retry_test.go").write_text("""
package example
import ("os"; "testing")
func TestFlake(t *testing.T) {
    if _, err := os.Stat("marker"); os.IsNotExist(err) {
        if err := os.WriteFile("marker", []byte("ready"), 0600); err != nil { t.Fatal(err) }
        t.Fatal("first attempt diagnostic")
    }
}
func TestUnselected(t *testing.T) { t.Fatal("selection lost") }
""")
        out = self.cli(["run", "race-json", "--", "go", "test", "-json", "-race",
                        "-short", "-tags=retryfixture", "-count=1", "-run=^TestFlake$", "."])
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        self.assertIn("recovered flake; attempts=2", out.stdout)
        self.assertIn("example/TestFlake", out.stdout)
        self.assertIn("first attempt diagnostic", out.stdout)
        self.assertEqual(len(list((self.root / "ci-retry-logs").glob("*-attempt-*.log"))), 2)

    @staticmethod
    def evidence(test_action, package_action="fail", diagnostic=""):
        evidence = retry.GoEvidence()
        for event in ({"Action": "run", "Package": "example", "Test": "TestA"},
                      {"Action": test_action, "Package": "example", "Test": "TestA"},
                      {"Action": package_action, "Package": "example"}):
            evidence.line(json.dumps(event))
        if diagnostic:
            evidence.line(diagnostic)
        return evidence

    def test_go_build_race_and_unattributed_failure_are_terminal(self):
        for mode in ("race", "build", "unattributed"):
            with self.subTest(mode=mode):
                evidence = self.evidence("fail", diagnostic={
                    "race": "WARNING: DATA RACE", "build": "FAIL example [build failed]",
                    "unattributed": ""}[mode])
                if mode == "unattributed":
                    evidence.line(json.dumps({"Action": "fail", "Package": "other"}))
                with mock.patch.dict(os.environ, self.env, clear=True), \
                     mock.patch.object(retry, "attempt", return_value=(1, evidence)) as attempt, \
                     contextlib.redirect_stdout(io.StringIO()):
                    self.assertEqual(retry.run("go", ["go", "test", "-json", "."]), 1)
                self.assertEqual(attempt.call_count, 1)

    def test_go_retry_requires_top_level_pass_and_independent_failures_stay_red(self):
        for result in ("skip", "empty", "subtest", "independent"):
            with self.subTest(result=result):
                first = self.evidence("fail")
                current = retry.GoEvidence()
                if result == "skip":
                    current = self.evidence("skip", "pass")
                elif result == "subtest":
                    current.line(json.dumps({"Action": "pass", "Package": "example",
                                             "Test": "TestA/child"}))
                elif result == "independent":
                    current = self.evidence("pass", "pass")
                    current.line(json.dumps({"Action": "fail", "Package": "other"}))
                code = 1 if result == "independent" else 0
                with mock.patch.dict(os.environ, dict(self.env, WS_TEST_MAX_RETRIES="1"), clear=True), \
                     mock.patch.object(retry, "attempt",
                                       side_effect=[(1, first), (code, current)]) as attempt, \
                     contextlib.redirect_stdout(io.StringIO()):
                    self.assertNotEqual(retry.run("go", ["go", "test", "-json", "."]), 0)
                self.assertEqual(attempt.call_count, 2)


if __name__ == "__main__":
    unittest.main()
