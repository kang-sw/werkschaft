#!/usr/bin/env python3
"""Exercise the real shard runner with a tiny fake Go tool under system Bash."""
import os
import re
import shutil
import sys
from pathlib import Path
import signal
import subprocess
import tempfile
import threading
import time
import unittest

SCRIPT = Path(__file__).with_name("ci-test-shard.sh").resolve()


def fixture_env(root):
    """Do not let the caller's CI budget, artifacts or nested retry state leak in."""
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(("WS_TEST_", "WS_SHARD_", "GITHUB_", "CI_TEST_SHARD_"))
           and k not in ("RUNNER_TEMP", "WS_RUN_STARTED_AT", "WS_JOB_STARTED_AT",
                         "WS_RETRY_INPUT", "WS_ALLOW_PLAYWRIGHT_SKIP", "CI", "PYTHON_BIN",
                         "WS_REQUIRE_FRONTEND_BUILD", "WS_PLAYWRIGHT_MODULE", "NODE_PATH")}
    (root / "tmp").mkdir(exist_ok=True)
    env.update(TMPDIR=str(root / "tmp"), RUNNER_TEMP=str(root), WS_TEST_MAX_RETRIES="0")
    return env


class ShardBoundaryTest(unittest.TestCase):
    def run_case(self, body, timeout="1s", expected=0, extra_env=None, go_prefix="", selector=None, unset_env=None):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "internal/wsagent").mkdir(parents=True)
            (root / "scripts").mkdir()
            target = root / "scripts/ci-test-shard.sh"
            target.write_bytes(SCRIPT.read_bytes())
            (root / "binary").write_text("#!/bin/bash\n" + body)
            go = root / "go"
            go.write_text("#!/bin/bash\n" + go_prefix + """
case "$*" in
  "env GOEXE") exit 0 ;;
  *"-list ."*) printf 'TestA\nTestB\n'; exit 0 ;;
  "test -c"*) cp "$FIXTURE_ROOT/binary" "$4"; chmod +x "$4"; exit 0 ;;
esac
exit 2
""")
            go.chmod(0o755)
            env = dict(fixture_env(root), PATH=tmp + os.pathsep + os.environ["PATH"],
                       FIXTURE_ROOT=tmp, PYTHON_BIN="/usr/bin/true",
                       CI_TEST_SHARD_PREPARED_ASSETS="",
                       CI_TEST_SHARD_MAX_RUN_BYTES="10")
            env.update(WS_SHARD_BATCH_TIMEOUT_SEC="4", WS_SHARD_LOG_DIR=str(root / "logs"))
            for key in unset_env or ():
                env.pop(key, None)
            env.update(extra_env or {})
            try:
                out = subprocess.run(
                    ["/bin/bash", str(target)] + (selector or ["wsagent", "0", "1"]) + ["-timeout", timeout],
                    env=env, capture_output=True, text=True, timeout=75)
                self.assertEqual(out.returncode, expected, out.stdout + out.stderr)
                if not go_prefix and expected != 124:
                    self.assertIn("captured-output", out.stdout)
                logs = root / "logs"
                self.assertTrue((logs / "shard.log").exists())
                if selector is None:
                    self.assertTrue(list(logs.glob("discovery-*.log")))
                self.assertIn("elapsed=", out.stderr)
                if not go_prefix and "compilation" in out.stderr:
                    self.assertTrue(list(logs.glob("compilation-*.log")))
                if "batch 1 start" in out.stderr:
                    self.assertTrue(list(logs.glob("batch-*.log")))

                return out.stdout + out.stderr
            finally:
                pidfile = root / "grandchild"
                if pidfile.exists():
                    try:
                        for pid in pidfile.read_text().split():
                            os.kill(int(pid), signal.SIGKILL)
                    except ProcessLookupError:
                        pass

    def test_package_timeout_deadline_and_logs(self):
        # Freeze epoch reads so timeout arithmetic never depends on runner speed.
        for deadline, expected in [(None, "20m"), ("", "20m"),
                                   ("840", "780s"), ("30", "60s")]:
            with self.subTest(deadline=deadline), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                (root / "scripts").mkdir()
                target = root / "scripts/ci-test-shard.sh"
                target.write_bytes(SCRIPT.read_bytes())
                go = root / "go"
                go.write_text("""#!/bin/bash
case "$1" in
  list) echo example/internal/pkg ;;
  test) printf 'argv:%s\\n' "$@"; echo package-output ;;
  *) exit 2 ;;
esac
""")
                date = root / "date"
                date.write_text("#!/bin/bash\nif [[ $1 == +%s ]]; then echo 1000; else echo fixture-date; fi\n")
                go.chmod(0o755)
                date.chmod(0o755)
                env = dict(fixture_env(root), PATH=tmp + os.pathsep + os.environ["PATH"],
                           PYTHON_BIN="/usr/bin/true", CI_TEST_SHARD_PREPARED_ASSETS="",
                           WS_SHARD_LOG_DIR=str(root / "logs"))
                env.pop("WS_SHARD_DEADLINE_SEC", None)
                if deadline is not None:
                    env["WS_SHARD_DEADLINE_SEC"] = deadline
                out = subprocess.run(["/bin/bash", str(target), "all"],
                                     env=env, capture_output=True, text=True, timeout=75)
                self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
                log = (root / "logs/packages.log").read_text()
                argv = [line.removeprefix("argv:") for line in log.splitlines()
                        if line.startswith("argv:")]
                self.assertEqual(argv.count("-timeout"), 1, argv)
                self.assertEqual(argv[argv.index("-timeout") + 1], expected)
                self.assertIn("package-output", log)
                self.assertTrue((root / "logs/shard.log").exists())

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

    def test_ordinary_exit_124_continues(self):
        out = self.run_case("echo captured-output\nexit 124\n", expected=124)
        self.assertIn("batch 2 start", out)
        self.assertNotIn("WATCHDOG TIMEOUT", out)

    def test_go_env_deadline(self):
        out = self.run_case("", expected=124,
                            extra_env={"WS_SHARD_DEADLINE_SEC": "4"},
                            go_prefix='case "$*" in "env GOEXE") sleep 120 ;; esac\n')
        self.assertIn("SHARD DEADLINE EXCEEDED", out)
        self.assertIn("WATCHDOG TIMEOUT go env GOEXE", out)
        self.assertNotIn("compilation", out)

    def test_go_list_deadline(self):
        out = self.run_case("", expected=124, selector=["all"],
                            extra_env={"WS_SHARD_DEADLINE_SEC": "2"},
                            go_prefix='case "$*" in list*) sleep 120 ;; esac\n')
        self.assertIn("SHARD DEADLINE EXCEEDED", out)
        self.assertIn("WATCHDOG TIMEOUT package discovery", out)

    def test_long_default_budget(self):
        out = self.run_case("", selector=["long"],
                            go_prefix='case "$*" in test*) echo captured-output; exit 0 ;; esac\n')
        self.assertIn("watchdog=1320s", out)

    def test_package_discovery_stderr_is_not_a_package(self):
        out = self.run_case("", selector=["all"], go_prefix='''case "$*" in
list*) echo "go: downloading example.org/mod v1.2.3" >&2; echo example.org/mod/internal/pkg; exit 0 ;;
test*) echo captured-output; printf 'selected:%s\n' "$@"; exit 0 ;;
esac
''')
        self.assertIn("selected:example.org/mod/internal/pkg", out)
        self.assertNotIn("selected:go:", out)
        self.assertNotIn("selected:downloading", out)

    def test_go_env_and_test_discovery_stderr_are_not_parsed(self):
        out = self.run_case("echo captured-output\n", go_prefix='''case "$*" in
"env GOEXE") echo "go: downloading example.org/mod v1.2.3" >&2; echo .exe; exit 0 ;;
*"-list ."*) echo "TestDiagnosticNotARealTest" >&2; printf 'TestA\nTestB\n'; exit 0 ;;
"test -c"*) case "$4" in *shard.test.exe) ;; *) exit 9 ;; esac ;;
esac
''')
        self.assertNotIn("batch 3 start", out)
        self.assertIn("batch 2 start", out)

    def test_timeout_branch_never_waits(self):
        source = SCRIPT.read_text()
        timeout_branch = source.split('shard_log "WATCHDOG TIMEOUT', 1)[1].split('return 124', 1)[0]
        self.assertNotIn('wait ', timeout_branch)

    def test_deadline(self):
        out = self.run_case("echo captured-output\nsleep 120\n", expected=124,
                            extra_env={"WS_SHARD_DEADLINE_SEC": "3"})
        self.assertIn("SHARD DEADLINE EXCEEDED", out)
        self.assertNotIn("batch 2 start", out)

    def test_discovery_timeout(self):
        out = self.run_case("", expected=124,
                            extra_env={"WS_SHARD_DISCOVERY_TIMEOUT_SEC": "2"},
                            go_prefix='case "$*" in *"-list ."*) sleep 120 ;; esac\n')
        self.assertIn("WATCHDOG TIMEOUT discovery", out)
        self.assertNotIn("compilation", out)

    def test_compilation_timeout(self):
        out = self.run_case("", expected=124,
                            extra_env={"WS_SHARD_COMPILATION_TIMEOUT_SEC": "2"},
                            go_prefix='case "$*" in "test -c"*) sleep 120 ;; esac\n')
        self.assertIn("WATCHDOG TIMEOUT compilation", out)
        self.assertNotIn("batch 1 start", out)

    def test_passing_verbose_capture_stays_concise(self):
        out = self.run_case("echo captured-output\necho '=== RUN TestA'\necho '--- PASS: TestA'\n")
        self.assertNotIn("=== RUN", out)

    def test_watchdog(self):
        out = self.run_case('echo captured-output\necho "=== RUN TestHung"\ntrap "" TERM\nsleep 120 &\necho $! >> "$FIXTURE_ROOT/grandchild"\nwhile :; do :; done\n', expected=124)
        self.assertIn("WATCHDOG TIMEOUT", out)
        self.assertIn("=== RUN TestHung", out)
        self.assertNotIn("batch 2 start", out)

    def test_failing_batch_surfaces_fail_and_panic_before_trailing_logs(self):
        body = (
            'echo "=== RUN TestEarlyFail"\n'
            'echo "--- FAIL: TestEarlyFail (0.01s)"\n'
            'echo "    --- FAIL: TestEarlyFail/subtest (0.00s)"\n'
            'echo "panic: early boom"\n'
            'echo "goroutine 1 [running]:"\n'
            'echo "example/pkg.TestEarlyFail()"\n'
            'i=1\n'
            'while [ "$i" -le 170 ]; do\n'
            '  echo "trailing line $i"\n'
            '  i=$((i + 1))\n'
            'done\n'
            'echo captured-output\n'
            'exit 2\n'
        )
        out = self.run_case(body, expected=2)
        self.assertIn("--- FAIL: TestEarlyFail (0.01s)", out)
        self.assertIn("    --- FAIL: TestEarlyFail/subtest (0.00s)", out)
        self.assertIn("panic: early boom", out)
        self.assertIn("goroutine 1 [running]:", out)
        self.assertIn("trailing line 170", out)
        self.assertNotIn("trailing line 10\n", out)
        self.assertLess(out.index("--- FAIL: TestEarlyFail (0.01s)"), out.index("trailing line 170"))
        self.assertLess(out.index("panic: early boom"), out.index("trailing line 170"))

    def test_failure_summary_is_bounded(self):
        body = (
            'i=1\n'
            'while [ "$i" -le 80 ]; do\n'
            '  echo "--- FAIL: TestCap$i (0.00s)"\n'
            '  i=$((i + 1))\n'
            'done\n'
            'j=1\n'
            'while [ "$j" -le 170 ]; do\n'
            '  echo "trailing line $j"\n'
            '  j=$((j + 1))\n'
            'done\n'
            'echo captured-output\n'
            'exit 2\n'
        )
        out = self.run_case(body, expected=2)
        self.assertIn("--- FAIL: TestCap1 (0.00s)", out)
        self.assertIn("--- FAIL: TestCap60 (0.00s)", out)
        self.assertNotIn("--- FAIL: TestCap61 (0.00s)", out)
        self.assertIn("trailing line 170", out)

    def test_watchdog_surfaces_early_fail_before_trailing_logs(self):
        body = (
            'echo captured-output\n'
            'echo "=== RUN TestHungAfterFail"\n'
            'echo "--- FAIL: TestEarlier (0.01s)"\n'
            'echo "panic: earlier panic"\n'
            'i=1\n'
            'while [ "$i" -le 170 ]; do\n'
            '  echo "trailing line $i"\n'
            '  i=$((i + 1))\n'
            'done\n'
            'trap "" TERM\n'
            'sleep 120 &\n'
            'echo $! >> "$FIXTURE_ROOT/grandchild"\n'
            'while :; do :; done\n'
        )
        out = self.run_case(body, expected=124, extra_env={"WS_SHARD_BATCH_TIMEOUT_SEC": "2"})
        self.assertIn("WATCHDOG TIMEOUT", out)
        self.assertIn("--- FAIL: TestEarlier (0.01s)", out)
        self.assertIn("panic: earlier panic", out)
        self.assertIn("=== RUN TestHungAfterFail", out)

    def test_failure_summary_preserves_non_v_assertions_and_subtests(self):
        body = (
            'echo "--- FAIL: TestNonV (0.01s)"\n'
            'echo "    alpha_test.go:42: expected 1"\n'
            'echo "        got 2"\n'
            'echo "    --- FAIL: TestNonV/sub (0.00s)"\n'
            'echo "        sub_test.go:88: sub mismatch"\n'
            'i=1\n'
            'while [ "$i" -le 150 ]; do\n'
            '  echo "trailing line $i"\n'
            '  i=$((i + 1))\n'
            'done\n'
            'echo captured-output\n'
            'exit 2\n'
        )
        out = self.run_case(body, expected=2)
        summary_end = out.index("trailing line 150")
        summary = out[:summary_end]
        self.assertIn("--- FAIL: TestNonV (0.01s)", summary)
        self.assertIn("    alpha_test.go:42: expected 1", summary)
        self.assertIn("        got 2", summary)
        self.assertIn("    --- FAIL: TestNonV/sub (0.00s)", summary)
        self.assertIn("        sub_test.go:88: sub mismatch", summary)

    def test_failure_summary_preserves_verbose_pre_fail_and_drops_passing(self):
        body = (
            'echo "=== RUN   TestPass"\n'
            'echo "    pass_test.go:10: passing log must stay hidden"\n'
            'echo "--- PASS: TestPass (0.00s)"\n'
            'echo "=== RUN   TestParPass"\n'
            'echo "=== PAUSE TestParPass"\n'
            'echo "=== RUN   TestParFail"\n'
            'echo "=== PAUSE TestParFail"\n'
            'echo "=== CONT  TestParPass"\n'
            'echo "    par_test.go:12: parallel pass log hidden"\n'
            'echo "=== CONT  TestParFail"\n'
            'echo "    par_test.go:25: expected ready"\n'
            'echo "        still pending"\n'
            'echo "=== NAME  TestParPass"\n'
            'echo "--- PASS: TestParPass (0.00s)"\n'
            'echo "=== NAME  TestParFail"\n'
            'echo "    par_test.go:28: final fatal"\n'
            'echo "--- FAIL: TestParFail (0.01s)"\n'
            'echo "=== RUN   TestSubWrap"\n'
            'echo "=== RUN   TestSubWrap/ok"\n'
            'echo "    sub_test.go:5: sub ok hidden"\n'
            'echo "=== RUN   TestSubWrap/bad"\n'
            'echo "    sub_test.go:9: sub bad assertion"\n'
            'echo "--- FAIL: TestSubWrap (0.01s)"\n'
            'echo "    --- PASS: TestSubWrap/ok (0.00s)"\n'
            'echo "    --- FAIL: TestSubWrap/bad (0.00s)"\n'
            'i=1\n'
            'while [ "$i" -le 150 ]; do\n'
            '  echo "trailing line $i"\n'
            '  i=$((i + 1))\n'
            'done\n'
            'echo captured-output\n'
            'exit 2\n'
        )
        out = self.run_case(body, expected=2)
        summary = out[:out.index("trailing line 150")]
        self.assertNotIn("passing log must stay hidden", summary)
        self.assertNotIn("parallel pass log hidden", summary)
        self.assertNotIn("sub ok hidden", summary)
        self.assertIn("--- FAIL: TestParFail (0.01s)", summary)
        self.assertIn("    par_test.go:25: expected ready", summary)
        self.assertIn("        still pending", summary)
        self.assertIn("    par_test.go:28: final fatal", summary)
        self.assertIn("    --- FAIL: TestSubWrap/bad (0.00s)", summary)
        self.assertIn("    sub_test.go:9: sub bad assertion", summary)

    def test_failure_summary_bounds_huge_dump_per_test(self):
        body = (
            'echo "=== RUN   TestHuge"\n'
            'echo "    huge_test.go:10: first context line"\n'
            'i=2\n'
            'while [ "$i" -le 35 ]; do\n'
            '  echo "    huge_test.go:20: dump line $i"\n'
            '  i=$((i + 1))\n'
            'done\n'
            'echo "    huge_test.go:99: final assertion message"\n'
            'echo "--- FAIL: TestHuge (0.02s)"\n'
            'echo "=== RUN   TestSecond"\n'
            'echo "    second_test.go:7: second failure preserved"\n'
            'echo "--- FAIL: TestSecond (0.01s)"\n'
            'j=1\n'
            'while [ "$j" -le 150 ]; do\n'
            '  echo "trailing line $j"\n'
            '  j=$((j + 1))\n'
            'done\n'
            'echo captured-output\n'
            'exit 2\n'
        )
        out = self.run_case(body, expected=2)
        summary = out[:out.index("trailing line 150")]
        self.assertIn("--- FAIL: TestHuge (0.02s)", summary)
        self.assertIn("    huge_test.go:10: first context line", summary)
        self.assertIn("indented lines omitted)", summary)
        self.assertIn("    huge_test.go:99: final assertion message", summary)
        self.assertNotIn("dump line 15\n", summary)
        self.assertIn("--- FAIL: TestSecond (0.01s)", summary)
        self.assertIn("    second_test.go:7: second failure preserved", summary)

    def test_failure_summary_preserves_run3_assertion_inside_log_forwarder_burst(self):
        body = (
            'echo "=== RUN   TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: startup phase=wsmeta.Open ms=39"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: startup phase=wsmeta.Cutover ms=40 site[wsmeta/capture_read.go:36:lstat]=18"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: startup phase=wsmeta.Load ms=1"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: startup phase=openAudit ms=0 site[wsauditstore/store.go:335:read_dir]=1"\n'
            'i=1\n'
            'while [ "$i" -le 15 ]; do\n'
            '  echo "    werk_exec_replacement_test.go:35: dashboard: forwarder burst line $i"\n'
            '  i=$((i + 1))\n'
            'done\n'
            'echo "    werk_exec_replacement_test.go:358: timed out waiting for the first job\'s output (model calls 1, exec calls 1)"\n'
            'echo "        detail: expected job state running"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: startup phase=shutdown_agents ms=740"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: startup phase=shutdown_index ms=0"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: MCP HTTP session closed (pid 0)"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: startup phase=shutdown_meta ms=4951"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: shutdown setup_ms=0 close_total_ms=30996"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: stopped (pid 1384)"\n'
            'echo "    werk_exec_replacement_test.go:35: dashboard: startup phase=shutdown_total ms=30996"\n'
            'echo "--- FAIL: TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement (42.95s)"\n'
            'echo "FAIL"\n'
            'j=1\n'
            'while [ "$j" -le 150 ]; do\n'
            '  echo "trailing line $j"\n'
            '  j=$((j + 1))\n'
            'done\n'
            'echo captured-output\n'
            'exit 2\n'
        )
        out = self.run_case(body, expected=2)
        summary = out[:out.index("trailing line 150")]
        self.assertIn("--- FAIL: TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement (42.95s)", summary)
        self.assertIn("dashboard: startup phase=wsmeta.Open ms=39", summary)
        self.assertIn("indented lines omitted)", summary)
        self.assertNotIn("forwarder burst line 8\n", summary)
        self.assertIn("werk_exec_replacement_test.go:358: timed out waiting for the first job's output (model calls 1, exec calls 1)", summary)
        self.assertIn("        detail: expected job state running", summary)
        self.assertIn("dashboard: startup phase=shutdown_total ms=30996", summary)
        self.assertLess(
            summary.index("dashboard: startup phase=wsmeta.Open ms=39"),
            summary.index("werk_exec_replacement_test.go:358: timed out waiting"),
        )
        self.assertLess(
            summary.index("werk_exec_replacement_test.go:358: timed out waiting"),
            summary.index("dashboard: startup phase=shutdown_total ms=30996"),
        )

    def test_failure_summary_preserves_distinct_site_without_cues_and_same_site_cue(self):
        body = (
            'echo "=== RUN   TestPassBurst"\n'
            'p=1\n'
            'while [ "$p" -le 20 ]; do\n'
            '  echo "    werk_exec_replacement_test.go:35: passing burst $p"\n'
            '  p=$((p + 1))\n'
            'done\n'
            'echo "--- PASS: TestPassBurst (0.01s)"\n'
            'echo "=== RUN   TestBurstWithDistinctAndSameSiteCue"\n'
            'i=1\n'
            'while [ "$i" -le 8 ]; do\n'
            '  echo "    werk_exec_replacement_test.go:35: startup $i"\n'
            '  i=$((i + 1))\n'
            'done\n'
            'echo "    werk_exec_replacement_test.go:35: same-site panic: unexpected nil state"\n'
            'k=1\n'
            'while [ "$k" -le 8 ]; do\n'
            '  echo "    helper_test.go:88: secondary helper step $k"\n'
            '  k=$((k + 1))\n'
            'done\n'
            'echo "    werk_exec_replacement_test.go:358: the model continued before a job started: {}"\n'
            'm=1\n'
            'while [ "$m" -le 12 ]; do\n'
            '  echo "    werk_exec_replacement_test.go:35: shutdown $m"\n'
            '  m=$((m + 1))\n'
            'done\n'
            'echo "--- FAIL: TestBurstWithDistinctAndSameSiteCue (1.23s)"\n'
            'echo "FAIL"\n'
            'j=1\n'
            'while [ "$j" -le 150 ]; do\n'
            '  echo "trailing line $j"\n'
            '  j=$((j + 1))\n'
            'done\n'
            'echo captured-output\n'
            'exit 2\n'
        )
        out = self.run_case(body, expected=2)
        summary = out[:out.index("trailing line 150")]
        self.assertNotIn("passing burst", summary)
        self.assertIn("werk_exec_replacement_test.go:35: same-site panic: unexpected nil state", summary)
        self.assertIn("helper_test.go:88: secondary helper step 1", summary)
        self.assertIn("helper_test.go:88: secondary helper step 8", summary)
        self.assertNotIn("secondary helper step 4\n", summary)
        self.assertIn("werk_exec_replacement_test.go:358: the model continued before a job started: {}", summary)
        self.assertIn("werk_exec_replacement_test.go:35: shutdown 12", summary)

    def run_raw(self, args, go_script, extra_env=None, unset_log_dir=False):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "scripts").mkdir()
            target = root / "scripts/ci-test-shard.sh"
            target.write_bytes(SCRIPT.read_bytes())
            go = root / "go"
            go.write_text("#!/bin/bash\n" + go_script)
            go.chmod(0o755)
            env = dict(fixture_env(root), PATH=tmp + os.pathsep + os.environ["PATH"],
                       FIXTURE_ROOT=tmp, PYTHON_BIN="/usr/bin/true",
                       CI_TEST_SHARD_PREPARED_ASSETS="")
            if unset_log_dir:
                env.pop("WS_SHARD_LOG_DIR", None)
            else:
                env["WS_SHARD_LOG_DIR"] = str(root / "logs")
            env.update(extra_env or {})
            return subprocess.run(
                ["/bin/bash", str(target)] + args,
                env=env, capture_output=True, text=True, timeout=75,
            )

    def test_run_go_phase_failure_emits_summary_and_trailing_fails_after_log_and_logs_dir(self):
        go_script = '''case "$*" in
list*) echo example.org/mod/internal/pkg; exit 0 ;;
test*)
  echo "=== RUN   TestEarlyPackageFail"
  echo "    pkg_test.go:17: early assertion failed"
  echo "--- FAIL: TestEarlyPackageFail (0.01s)"
  printf 'FAIL\\texample.org/mod/internal/pkg\\t0.02s\\n'
  i=1
  while [ "$i" -le 460 ]; do
    printf 'ok  \\texample.org/mod/internal/pass%d\\t0.01s\\n' "$i"
    i=$((i + 1))
  done
  exit 3
  ;;
esac
exit 2
'''
        out = self.run_raw(["all"], go_script)
        self.assertEqual(out.returncode, 3, out.stdout + out.stderr)
        self.assertIn("log_dir=", out.stderr)
        self.assertIn("(WS_SHARD_LOG_DIR)", out.stderr)
        self.assertNotIn("log_dir=", out.stdout)

        last_pass_pos = out.stdout.index("example.org/mod/internal/pass460")
        summary_pos = out.stdout.index("[ci-test-shard] failure summary")
        self.assertGreater(summary_pos, last_pass_pos)

        tail_400 = "\n".join(out.stdout.splitlines()[-400:])
        self.assertIn("pkg_test.go:17: early assertion failed", tail_400)
        self.assertIn("--- FAIL: TestEarlyPackageFail (0.01s)", tail_400)
        self.assertIn("FAIL\texample.org/mod/internal/pkg\t0.02s", tail_400)

    def test_ephemeral_log_dir_hint_when_unset(self):
        go_script = '''case "$*" in
list*) echo example.org/mod/internal/pkg; exit 0 ;;
test*) echo "ok example.org/mod/internal/pkg"; exit 0 ;;
esac
exit 2
'''
        out = self.run_raw(["all"], go_script, unset_log_dir=True)
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        self.assertIn("log_dir=", out.stderr)
        self.assertIn("set WS_SHARD_LOG_DIR to retain", out.stderr)
        self.assertNotIn("log_dir=", out.stdout)

    def test_list_and_verify_stdout_stays_clean(self):
        go_script = '''case "$*" in
list*)
  printf '%s\\n' \\
    example/cmd/ws-mcp \\
    example/internal/mcp \\
    example/internal/wsagent \\
    example/internal/wsdashboard \\
    example/internal/wsledger \\
    example/internal/wstrackerhost \\
    example/internal/wsdoc \\
    example/internal/wsfuture \\
    example/internal/wsindex \\
    example/internal/wsreview
  exit 0
  ;;
*"-list ."*)
  printf 'Test1\\nTest2\\nTest3\\nTest4\\nTest5\\nTest6\\nTest7\\nTest8\\nTest9\\nTest10\\nTest11\\nTest12\\n'
  exit 0
  ;;
test*)
  printf 'TestListedOnly\\n'
  exit 0
  ;;
esac
exit 2
'''
        verify_out = self.run_raw(["verify"], go_script)
        self.assertEqual(verify_out.returncode, 0, verify_out.stdout + verify_out.stderr)
        self.assertNotIn("log_dir=", verify_out.stdout)
        self.assertNotIn("log_dir=", verify_out.stderr)
        self.assertNotIn("[ci-test-shard]", verify_out.stdout)
        verify_lines = verify_out.stdout.strip().splitlines()
        self.assertEqual(len(verify_lines), 2)
        self.assertTrue(verify_lines[0].startswith("OK: full:"))
        self.assertTrue(verify_lines[1].startswith("OK: lite:"))
        for line in verify_lines:
            self.assertIn("rest[1,1,1,1]", line)
            self.assertIn("rest/4, rest/3 and legacy rest/2 package partitions", line)
            for shards in ("mcp/2+12", "wsdashboard/3+6", "ws-mcp/3", "wsagent/7"):
                self.assertIn(shards, line)

        list_out = self.run_raw(["all", "-list", "."], go_script)
        self.assertEqual(list_out.returncode, 0, list_out.stdout + list_out.stderr)
        self.assertEqual(list_out.stdout.strip(), "\n".join(f"Test{i}" for i in range(1, 13)))
        self.assertNotIn("log_dir=", list_out.stdout)
        self.assertNotIn("[ci-test-shard]", list_out.stdout)

    def test_rest_pin_maps_preserve_legacy_selectors(self):
        go_script = '''case "$*" in
list*)
  printf '%s\\n' \\
    example/cmd/ws-mcp \\
    example/internal/mcp \\
    example/internal/wsagent \\
    example/internal/wsdashboard \\
    example/internal/wsledger \\
    example/internal/wstrackerhost \\
    example/internal/execjob \\
    example/internal/holderhub \\
    example/internal/wsauditstore \\
    example/internal/wsdoc \\
    example/internal/wsext \\
    example/internal/wsfuture \\
    example/internal/wsgit \\
    example/internal/wsholdergo \\
    example/internal/wsi18n \\
    example/internal/wsindex \\
    example/internal/wsledger/child \\
    example/internal/wslive \\
    example/internal/wslock \\
    example/internal/wslockhistory \\
    example/internal/wsmeta \\
    example/internal/wsrationale \\
    example/internal/wsrationalecache \\
    example/internal/wsremote \\
    example/internal/wsremoterelay \\
    example/internal/wsreview \\
    example/internal/wsrsrc \\
    example/internal/wstracker \\
    example/internal/wswhiteboard
  exit 0
  ;;
test*)
  printf 'arg:%s\\n' "$@"
  exit 0
  ;;
esac
exit 2
'''

        def selected(*args):
            out = self.run_raw(list(args), go_script)
            self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
            return sorted({line[len("arg:"):] for line in out.stdout.splitlines()
                           if line.startswith("arg:example/")})

        # Pinned packages first, then the unpinned ones, which follow the
        # sorted round robin. All 20 pins of the 3-way and 4-way maps appear.
        for buckets in (
            ("wsauditstore wsgit wsindex wslive"
             " execjob wsdoc wsfuture wsledger/child wslockhistory wsrationale wsremoterelay wstracker",
             "wsholdergo wsremote wsreview wswhiteboard"
             " holderhub wsext wsi18n wslock wsmeta wsrationalecache wsrsrc"),
            ("holderhub wsholdergo wsi18n wsmeta wsrationalecache wswhiteboard"
             " wsfuture",
             "wsdoc wsgit wslock wslockhistory wsrationale wsremote wsreview"
             " wsledger/child",
             "execjob wsauditstore wsext wsindex wsremoterelay wsrsrc wstracker"
             " wslive"),
            ("wsext wsholdergo wsmeta wswhiteboard"
             " wsfuture",
             "wslock wsremoterelay wsreview wsrsrc wstracker"
             " wsledger/child",
             "holderhub wsauditstore wsdoc wslockhistory wsrationalecache wsremote"
             " wslive",
             "execjob wsgit wsi18n wsindex wsrationale"),
        ):
            for index, want in enumerate(buckets):
                with self.subTest(count=len(buckets), index=index):
                    self.assertEqual(selected("rest", str(index), str(len(buckets))),
                                     sorted(f"example/internal/{name}" for name in want.split()))

    def test_playwright_skip_ci_opt_in(self):
        body = (
            'echo captured-output\n'
            'echo "playwright_skip=${WS_ALLOW_PLAYWRIGHT_SKIP-<unset>}"\n'
        )
        cases = [
            ("ci_unset", {}, "playwright_skip=<unset>"),
            ("ci_empty", {"CI": ""}, "playwright_skip=<unset>"),
            ("ci_zero", {"CI": "0"}, "playwright_skip=<unset>"),
            ("ci_false_mixed_case", {"CI": "FaLsE"}, "playwright_skip=<unset>"),
            ("ci_true", {"CI": "true"}, "playwright_skip=1"),
            ("ci_true_explicit_override", {"CI": "true", "WS_ALLOW_PLAYWRIGHT_SKIP": "0"}, "playwright_skip=0"),
        ]
        for label, extra_env, expected_line in cases:
            with self.subTest(label):
                out = self.run_case(
                    body,
                    extra_env=extra_env,
                    unset_env=("CI", "WS_ALLOW_PLAYWRIGHT_SKIP"),
                )
                self.assertIn(expected_line, out.splitlines())


class SelectiveRetryTest(unittest.TestCase):
    """Drive the Python helper through the real Bash package entry point."""

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        scripts = self.root / "scripts"
        scripts.mkdir()
        (scripts / "generate-package-assets.py").write_text("# no assets in isolated fixture\n")
        for name in ("ci-test-shard.sh", "ci_go_retry.py"):
            shutil.copyfile(SCRIPT.with_name(name), scripts / name)
        self.env = fixture_env(self.root)
        self.env.pop("WS_TEST_MAX_RETRIES")
        self.env.update(PATH=str(self.root) + os.pathsep + os.environ["PATH"],
                        PYTHON_BIN=sys.executable, CI_TEST_SHARD_PREPARED_ASSETS="",
                        FIXTURE_ROOT=str(self.root), PYTHONDONTWRITEBYTECODE="1",
                        WS_SHARD_LOG_DIR=str(self.root / "logs"))
        self.go = self.root / "go"
        self.go.write_text("#!" + sys.executable + "\n" + FAKE_GO)
        self.go.chmod(0o755)

    def run_fixture(self, scenario, extra=None, args=None):
        import json
        (self.root / "scenario.json").write_text(json.dumps(scenario))
        out = subprocess.run(["/bin/bash", str(self.root / "scripts/ci-test-shard.sh")] +
                             (args or ["all"]), cwd=self.root,
                             env=dict(self.env, **(extra or {})), capture_output=True,
                             text=True, timeout=180)
        self.assertTrue((self.root / "calls").exists(), out.stdout + out.stderr)
        calls = [json.loads(line) for line in (self.root / "calls").read_text().splitlines()]
        return out, calls

    @staticmethod
    def state(action, package="example/pkg", test="TestA"):
        return {"Action": action, "Package": package, **({"Test": test} if test else {})}

    def failed(self):
        return [self.state("run"), self.state("fail"), self.state("fail", test=None)]

    def passed(self, name="TestA"):
        return [self.state("run", test=name), self.state("pass", test=name),
                self.state("pass", test=None)]

    def execution_calls(self, calls):
        return [c for c in calls if c[0] == "test" and not any("-list" in a for a in c)]

    def test_initial_pass_never_retries(self):
        out, calls = self.run_fixture({"initial": self.passed(), "rc": 0})
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        self.assertEqual(len(self.execution_calls(calls)), 1)

    def test_selective_explicit_pass_on_sixth_attempt_and_retained_logs(self):
        out, calls = self.run_fixture({"initial": self.failed(), "recover": 5})
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        tests = self.execution_calls(calls)
        self.assertEqual(len(tests), 6)
        for call in tests[1:]:
            self.assertIn("-run=^TestA$", call)
            self.assertIn("-count=1", call)
            self.assertIn("-json", call)
        self.assertIn("recovered flake example/pkg TestA attempts=6", out.stdout)
        logs = self.root / "logs"
        self.assertIn('"Action": "fail"', (logs / "packages.events.log").read_text())
        self.assertIn("attempts=6", (logs / "retry-summary.log").read_text())
        self.assertEqual(len(list(logs.glob("packages-retry-*.events.log"))), 5)

    def test_persistent_failure_exhausts_default_five_retries(self):
        out, calls = self.run_fixture({"initial": self.failed(), "recover": 99})
        self.assertNotEqual(out.returncode, 0)
        self.assertEqual(len(self.execution_calls(calls)), 6)
        self.assertIn("exhausted example/pkg TestA", out.stdout)

    def test_zero_retries_and_expired_window_preserve_initial_failure(self):
        for extra in ({"WS_TEST_MAX_RETRIES": "0"}, {"WS_TEST_RETRY_DEADLINE": "1"}):
            with self.subTest(extra=extra):
                (self.root / "calls").unlink(missing_ok=True)
                out, calls = self.run_fixture({"initial": self.failed()}, extra)
                self.assertNotEqual(out.returncode, 0)
                self.assertEqual(len(self.execution_calls(calls)), 1)

    def test_timeout_diagnostics_distinguish_retry_window_and_shard_deadline(self):
        import contextlib
        import importlib.util
        import io
        import json
        from unittest import mock

        # 1. Expired WS_TEST_RETRY_DEADLINE during inventory reports retry window expired.
        out, calls = self.run_fixture({"initial": self.failed()}, {"WS_TEST_RETRY_DEADLINE": "1"})
        self.assertEqual(out.returncode, 124, out.stdout + out.stderr)
        self.assertEqual(len(self.execution_calls(calls)), 1)
        summary_log = (self.root / "logs" / "retry-summary.log").read_text()
        for text in (out.stdout, summary_log):
            self.assertIn("retry window expired during inventory example/pkg", text)
            self.assertNotIn("shard deadline exceeded", text)

        # 2. Expired WS_TEST_RETRY_DEADLINE during exact-names retry attempt reports retry window expired.
        retry_logs = self.root / "exact-retry-logs"
        retry_logs.mkdir()
        (self.root / "calls").unlink(missing_ok=True)
        (self.root / "scenario.json").write_text(json.dumps({"initial": self.failed()}))
        exact_out = subprocess.run(
            [sys.executable, str(SCRIPT.with_name("ci_go_retry.py")),
             "--mode", "go", "--log", str(retry_logs / "packages.log"),
             "--deadline", str(time.time() + 120), "--",
             "go", "test", "-run", "^(TestA)$", "example/pkg"],
            cwd=self.root, env=dict(self.env, WS_TEST_RETRY_DEADLINE="1"),
            capture_output=True, text=True, timeout=60)
        self.assertEqual(exact_out.returncode, 124, exact_out.stdout + exact_out.stderr)
        exact_calls = [json.loads(line) for line in (self.root / "calls").read_text().splitlines()]
        self.assertEqual(len(self.execution_calls(exact_calls)), 1)
        exact_summary = (retry_logs / "retry-summary.log").read_text()
        for text in (exact_out.stdout, exact_summary):
            self.assertIn("retry window expired example/pkg TestA attempt=1/5", text)
            self.assertNotIn("shard deadline exceeded", text)

        # 3. Expired shard deadline (without an earlier retry deadline) reports shard deadline exceeded.
        spec = importlib.util.spec_from_file_location("go_retry_diag_test", SCRIPT.with_name("ci_go_retry.py"))
        helper = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(helper)
        for case, test_args, expected in (
            ("inventory", ["go", "test", "example/pkg"],
             "shard deadline exceeded during inventory example/pkg"),
            ("exact_names", ["go", "test", "-run", "^(TestA)$", "example/pkg"],
             "shard deadline exceeded example/pkg TestA attempt=1/5"),
        ):
            with self.subTest(case=case):
                case_logs = self.root / f"shard-deadline-{case}"
                case_logs.mkdir()
                (self.root / "calls").unlink(missing_ok=True)
                (self.root / "scenario.json").write_text(json.dumps({"initial": self.failed()}))
                clock = [100.0]

                def fake_time():
                    return clock[0]

                orig_execute = helper.Runner.run

                def advancing_run(runner_self, command, log, cwd=None, stdin=None):
                    rc = orig_execute(runner_self, command, log, cwd=cwd, stdin=stdin)
                    clock[0] = 200.0
                    return rc

                env_patch = dict(self.env)
                env_patch.pop("WS_TEST_RETRY_DEADLINE", None)
                stdout = io.StringIO()
                argv = ["ci_go_retry.py", "--mode", "go",
                        "--log", str(case_logs / "packages.log"),
                        "--deadline", "150", "--"] + test_args
                with mock.patch.dict(os.environ, env_patch, clear=True), \
                     mock.patch.object(helper.time, "time", side_effect=fake_time), \
                     mock.patch.object(helper.Runner, "run", advancing_run), \
                     mock.patch.object(helper.sys, "argv", argv), \
                     mock.patch.object(helper.signal, "signal"), \
                     contextlib.redirect_stdout(stdout):
                    rc = helper.main()
                self.assertEqual(rc, 124)
                case_calls = [json.loads(line) for line in (self.root / "calls").read_text().splitlines()]
                self.assertEqual(len(self.execution_calls(case_calls)), 1)
                case_summary = (case_logs / "retry-summary.log").read_text()
                for text in (stdout.getvalue(), case_summary):
                    self.assertIn(expected, text)
                    self.assertNotIn("retry window expired", text)

    def test_interrupted_selection_includes_never_started_test(self):
        out, calls = self.run_fixture({
            "initial": [self.state("run"), self.state("fail", test=None)],
            "inventory": ["TestA", "TestB"]})
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        retries = self.execution_calls(calls)[1:]
        self.assertEqual([next(a for a in c if a.startswith("-run=")) for c in retries],
                         ["-run=^TestA$", "-run=^TestB$"])

    def test_missing_inventory_cannot_prove_recovery(self):
        out, calls = self.run_fixture({"initial": self.failed(), "inventory": []})
        self.assertNotEqual(out.returncode, 0)
        self.assertEqual(len(self.execution_calls(calls)), 1)

    def test_unattributed_package_failure_survives_other_recovery(self):
        events = self.failed() + [self.state("pass", "example/other", "TestOK"),
                                  self.state("fail", "example/other", None)]
        out, calls = self.run_fixture({"initial": events})
        self.assertNotEqual(out.returncode, 0)
        self.assertIn("recovered flake example/pkg TestA", out.stdout)
        self.assertEqual(len(self.execution_calls(calls)), 2)

    def test_build_and_race_are_not_retryable(self):
        for diagnostic in ("DATA RACE", "[build failed]"):
            with self.subTest(diagnostic=diagnostic):
                (self.root / "calls").unlink(missing_ok=True)
                out, calls = self.run_fixture({"initial": self.failed(), "diagnostic": diagnostic})
                self.assertNotEqual(out.returncode, 0)
                self.assertEqual(len(self.execution_calls(calls)), 1)

    def test_skip_no_match_and_subtest_pass_do_not_attest_top_level_recovery(self):
        for result in ("skip", "empty", "subtest"):
            with self.subTest(result=result):
                (self.root / "calls").unlink(missing_ok=True)
                out, calls = self.run_fixture({"initial": self.failed(), "retry_result": result})
                self.assertNotEqual(out.returncode, 0)
                self.assertEqual(len(self.execution_calls(calls)), 6)

    def test_independent_package_failure_during_retry_stays_red(self):
        out, calls = self.run_fixture({"initial": self.failed(), "independent": True})
        self.assertNotEqual(out.returncode, 0)
        self.assertEqual(len(self.execution_calls(calls)), 2)
        self.assertNotIn("recovered flake", out.stdout)

    def test_retry_retains_race_tags_short_and_timeout(self):
        out, calls = self.run_fixture({"initial": self.failed()},
                                     args=["lite", "all", "-race",
                                           "-count=1", "-timeout", "7m"])
        self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
        for call in self.execution_calls(calls):
            for arg in ("-race", "-short", "-count=1", "-tags=browser", "7m"):
                self.assertIn(arg, call)

    def test_go_helper_retry_expiry_during_child_with_fake_clock(self):
        import importlib.util
        from unittest import mock
        spec = importlib.util.spec_from_file_location("go_retry_test", SCRIPT.with_name("ci_go_retry.py"))
        helper = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(helper)
        child = mock.Mock(pid=123456789)
        child.wait.side_effect = [subprocess.TimeoutExpired("go", 1), -9]
        with mock.patch.object(helper.signal, "signal"), \
             mock.patch.object(helper.time, "time", return_value=99), \
             mock.patch.object(helper.subprocess, "Popen", return_value=child), \
             mock.patch.object(helper.os, "killpg", create=True) as kill:
            runner = helper.Runner(100)
            self.assertEqual(runner.run(["go"], self.root / "timeout.log"), 124)
            kill.assert_called_once()
            self.assertIsNone(runner.child)
        self.assertIn("RETRY DEADLINE EXCEEDED", (self.root / "timeout.log").read_text())
        with mock.patch.object(helper.signal, "signal"), \
             mock.patch.object(helper.time, "time", return_value=101), \
             mock.patch.object(helper.subprocess, "Popen") as spawn:
            self.assertEqual(helper.Runner(100).run(["go"], self.root / "expired.log"), 124)
            spawn.assert_not_called()

    @unittest.skipUnless(os.name == "posix", "process groups")
    def test_go_helper_keeps_the_status_when_only_a_zombie_is_left(self):
        ready = self.root / "ready"
        # The parent leaves the group and never reaps its exited child, which stays in it.
        command = '''
import os, signal, sys, time
ready = sys.argv[1]
if os.fork() == 0:
    child = os.fork()
    if child == 0:
        os._exit(0)
    os.setpgid(0, 0)
    os.waitid(os.P_PID, child, os.WEXITED | os.WNOWAIT)
    with open(ready + ".tmp", "w") as output:
        output.write(str(os.getpid()))
    os.rename(ready + ".tmp", ready)
    signal.pause()
while not os.path.exists(ready):
    time.sleep(0.01)
sys.exit(7)
'''
        try:
            out = subprocess.run(
                [sys.executable, str(SCRIPT.with_name("ci_go_retry.py")), "--mode", "binary",
                 "--log", str(self.root / "zombie.log"), "--deadline", str(time.time() + 60), "--",
                 sys.executable, "-c", command, str(ready)],
                env=dict(os.environ, WS_TEST_MAX_RETRIES="0"), capture_output=True, text=True, timeout=90)
        finally:
            if ready.exists():
                os.kill(int(ready.read_text()), signal.SIGKILL)
        self.assertEqual((out.returncode, out.stderr), (7, ""))


# Every process appends its argv, making selection and absence of retries observable.
FAKE_GO = r"""
import json, os, pathlib, sys
root = pathlib.Path(os.environ["FIXTURE_ROOT"])
args = sys.argv[1:]
with (root / "calls").open("a") as f:
    f.write(json.dumps(args) + "\n")
scenario = json.loads((root / "scenario.json").read_text())
if args[0] == "list":
    print("example/pkg")
    sys.exit(0)
if any(a.startswith("-list") for a in args):
    print("\n".join(scenario.get("inventory", ["TestA"])))
    sys.exit(0)
state = root / "attempt"
n = int(state.read_text()) + 1 if state.exists() else 1
state.write_text(str(n))
# A new fixture invocation starts with no exact retry selection.
selected = next((a.split("=", 1)[1] for a in args if a.startswith("-run=")), None)
if selected is None:
    state.write_text("1")
    events = scenario.get("initial", [])
    code = scenario.get("rc", 1)
    if scenario.get("diagnostic"):
        print(scenario["diagnostic"])
else:
    name = selected.strip("^$")
    passed = n > scenario.get("recover", 1)
    result = scenario.get("retry_result", "pass" if passed else "fail")
    events = [{"Package": "example/pkg", "Test": name, "Action": "run"}]
    if result == "empty":
        events = [{"Package": "example/pkg", "Action": "output", "Output": "warning: no tests to run\n"}]
    elif result == "subtest":
        events.append({"Package": "example/pkg", "Test": name + "/child", "Action": "pass"})
    else:
        events.append({"Package": "example/pkg", "Test": name, "Action": result})
    events.append({"Package": "example/pkg", "Action": "fail" if result == "fail" else "pass"})
    code = 1 if result == "fail" else 0
    if scenario.get("independent"):
        events.append({"Package": "example/other", "Action": "fail"})
        code = 1
for event in events:
    print(json.dumps(event))
sys.exit(code)
"""


@unittest.skipUnless(shutil.which("go"), "Go toolchain required")
class RealGoShardRetryTest(unittest.TestCase):

    def selection_case(self, flags, expected, batched=False):
        """Run an interrupted selection against isolated real Go tests."""
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "scripts").mkdir()
            (root / "scripts/generate-package-assets.py").write_text("# no fixture assets\n")
            for name in ("ci-test-shard.sh", "ci_go_retry.py"):
                shutil.copyfile(SCRIPT.with_name(name), root / "scripts" / name)
            pkg = root / "internal/wsagent"
            pkg.mkdir(parents=True)
            (root / "go.mod").write_text("module example\n\ngo 1.23\n")
            (pkg / "retry_test.go").write_text("""
package wsagent
import ("os"; "testing")
func TestA(t *testing.T) {
    if _, err := os.Stat("marker"); os.IsNotExist(err) {
        if err := os.WriteFile("marker", []byte("ready"), 0600); err != nil { t.Fatal(err) }
        panic("fixture interrupt")
    }
}
func Test1(t *testing.T) {
    if err := os.WriteFile("first", []byte("covered"), 0600); err != nil { t.Fatal(err) }
    t.Fatal("persistent selected failure")
}
func Test2(t *testing.T) {
    if err := os.WriteFile("second", []byte("covered"), 0600); err != nil { t.Fatal(err) }
}
func TestB(t *testing.T) {}
""")
            env = fixture_env(root)
            env.update(PYTHON_BIN=sys.executable, CI_TEST_SHARD_PREPARED_ASSETS="",
                       WS_TEST_MAX_RETRIES="1", WS_SHARD_LOG_DIR=str(root / "logs"),
                       CI_TEST_SHARD_MAX_RUN_BYTES="17" if batched else "10000")
            selector = ["wsagent", "0", "1"] if batched else ["all"]
            out = subprocess.run(
                ["/bin/bash", str(root / "scripts/ci-test-shard.sh")] + selector + flags,
                cwd=root, env=env, capture_output=True, text=True, timeout=180)
            if expected:
                self.assertNotEqual(out.returncode, 0, out.stdout + out.stderr)
            else:
                self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
            logs = {p.name: p.read_text() for p in (root / "logs").glob("*.log")}
            return {p.name for p in pkg.iterdir()}, logs, out.stdout + out.stderr

    def test_posix_run_interrupted_selection_keeps_unstarted_failure(self):
        files, logs, output = self.selection_case(
            ["-run", "^TestA$|^Test[[:digit:]]$"], expected=1)
        self.assertIn("first", files)
        self.assertIn("exhausted example/internal/wsagent Test1", output)
        self.assertIn("Test1", logs["packages-inventory-1.log"])

    def test_posix_skip_excludes_only_matching_top_level_tests(self):
        for batched in (False, True):
            with self.subTest(batched=batched):
                files, logs, output = self.selection_case(
                    ["-skip", "^Test[[:digit:]]$"], expected=0, batched=batched)
                self.assertNotIn("first", files)
                self.assertNotIn("second", files)
                self.assertIn("recovered flake", output)

    def test_run_and_skip_keep_unstarted_selected_test(self):
        files, logs, output = self.selection_case(
            ["-run=^TestA$|^Test[[:digit:]]$", "-skip=^Test1$"], expected=0)
        self.assertNotIn("first", files)
        self.assertIn("second", files)
        self.assertIn("recovered flake example/internal/wsagent Test2", output)

    def test_ambiguous_selection_flags_and_hierarchies_keep_failure(self):
        cases = [
            ["--run", "^TestA$|^Test[[:digit:]]$"],
            ["-test.run=^TestA$|^Test[[:digit:]]$"],
            ["--skip=^Test1$"],
            ["-test.skip", "^Test1$"],
            ["-run", "^TestA$/child"],
            ["-skip", "^Test1$/child"],
            ["-skip", "^Test1$/child|^Test2$"],
        ]
        for flags in cases:
            with self.subTest(flags=flags):
                files, logs, output = self.selection_case(flags, expected=1)
                self.assertNotIn("recovered flake", output)
                self.assertFalse(any("-retry-" in name for name in logs))

    def test_real_package_and_batched_interrupted_selection_recover(self):
        for batched in (False, True):
            with self.subTest(batched=batched), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                (root / "scripts").mkdir()
                (root / "scripts/generate-package-assets.py").write_text("# no fixture assets\n")
                for name in ("ci-test-shard.sh", "ci_go_retry.py"):
                    shutil.copyfile(SCRIPT.with_name(name), root / "scripts" / name)
                pkg = root / "internal/wsagent"
                pkg.mkdir(parents=True)
                (root / "go.mod").write_text("module example\n\ngo 1.23\n")
                (pkg / "retry_test.go").write_text("""
package wsagent
import ("os"; "testing")
func TestA(t *testing.T) {
    if _, err := os.Stat("marker"); os.IsNotExist(err) {
        if err := os.WriteFile("marker", []byte("ready"), 0600); err != nil { t.Fatal(err) }
        panic("test timed out after fixture interrupt")
    }
}
func TestB(t *testing.T) {
    if err := os.WriteFile("second", []byte("covered"), 0600); err != nil { t.Fatal(err) }
}
func TestC(t *testing.T) {}
""")
                env = fixture_env(root)
                env.pop("WS_TEST_MAX_RETRIES")
                env.update(PYTHON_BIN=sys.executable, CI_TEST_SHARD_PREPARED_ASSETS="",
                           WS_SHARD_LOG_DIR=str(root / "logs"),
                           CI_TEST_SHARD_MAX_RUN_BYTES="17" if batched else "10000")
                args = ["wsagent", "0", "1"] if batched else ["all"]
                out = subprocess.run(["/bin/bash", str(root / "scripts/ci-test-shard.sh")] +
                                     args, cwd=root, env=env, capture_output=True,
                                     text=True, timeout=180)
                self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
                self.assertEqual((pkg / "second").read_text(), "covered")
                self.assertIn("recovered flake", out.stdout)
                logs = root / "logs"
                initial = logs / ("batch-wsagent-1.log" if batched else "packages.log")
                self.assertIn("panic: test timed out", initial.read_text())
                self.assertIn("TestB", (logs / "retry-summary.log").read_text())
                if batched:
                    self.assertIn("batch 1 start", out.stderr)
                    # Exact indexed inventory is authoritative; no rediscovery.
                    self.assertFalse(list(logs.glob("*inventory*")))


BROWSER_SOURCE = '''//go:build browser

package wsagent

import (
	"os"
	"testing"
)

func TestShort(t *testing.T) {
	if testing.Short() { // a stray { in a comment
		_ = "} not a brace"
		t.Skip("heavy fixture") // site:short
	}
}

func TestCompound(t *testing.T) {
	if testing.Short() || func() bool { return os.Getenv("FIXTURE_SAMPLE") == "" }() {
		t.Skip("needs a sample") // site:compound
	}
}

func TestElse(t *testing.T) {
	if testing.Short() {
		t.Log("short")
	} else {
		t.Skip("else branch") // site:else
	}
}

func TestAfter(t *testing.T) {
	if testing.Short() {
		_ = `if testing.Short() {`
	}
	t.Skip("after the guard") // site:after
}

func TestPlaywright(t *testing.T) {
	t.Skip("Playwright unavailable (WS_ALLOW_PLAYWRIGHT_SKIP=1)") // site:playwright
}

func TestHelper(t *testing.T) { helperSkip(t) }

func TestShortHelper(t *testing.T) { shortHelper(t) } // site:shorthelper

func TestSubtest(t *testing.T) {
	t.Run("child", func(t *testing.T) { t.Skip("only the child") })
}

func TestFlaky(t *testing.T) {
	if os.Getenv("FIXTURE_FLAKY") == "" {
		return
	}
	if _, err := os.Stat("marker"); os.IsNotExist(err) {
		_ = os.WriteFile("marker", nil, 0600)
		t.Fatal("first attempt")
	}
}
'''
PLAIN_SOURCE = '''package wsagent

import "testing"

func helperSkip(t *testing.T) {
	t.Skip("helper without t.Helper") // site:helper
}

// With t.Helper the log names the caller's line, on a call without "skip".
func shortHelper(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("short helper")
	}
}

func TestPlain(t *testing.T) {
	if testing.Short() {
		t.Skip("not a browser test") // site:plain
	}
}
'''


def site(source, mark):
    """The 1-based line carrying a `// site:<mark>` comment."""
    return next(number for number, line in enumerate(source.splitlines(), 1)
                if line.endswith("// site:" + mark))


def skip_text(test, file, line, message="skipped"):
    return "=== RUN   %s\n    %s:%d: %s\n--- SKIP: %s (0.00s)\n" % (test, file, line, message, test)


def load_skips():
    import importlib.util
    spec = importlib.util.spec_from_file_location("ci_browser_skips", SCRIPT.with_name("ci_browser_skips.py"))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class BrowserSkipFixture(unittest.TestCase):
    """A small module with one browser-tagged and one plain test file."""

    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        # The module sits beside ai-docs, as agents-plugin-tool does.
        self.root = Path(temp.name).resolve() / "tool"
        self.logs = self.root / "logs"
        scripts = self.root / "scripts"
        scripts.mkdir(parents=True)
        (scripts / "generate-package-assets.py").write_text("# no fixture assets\n")
        for name in ("ci-test-shard.sh", "ci_go_retry.py", "ci_browser_skips.py", "ci_browser_preflight.cjs",
                     "ci_browser_allow_list.py"):
            shutil.copyfile(SCRIPT.with_name(name), scripts / name)
        self.allow = scripts / "browser-allow-list.txt"
        # Not the real list: its tickets and tests do not exist in this module.
        self.allow.write_text("# no entries\n\n")
        self.tickets = self.root.parent / "ai-docs/tickets"
        for state, stem in (("idea", "t-idea"), ("todo", "t-todo"), ("ready", "t-ready"),
                            (".done", "t-done"), (".dropped", "t-dropped")):
            (self.tickets / state).mkdir(parents=True)
            (self.tickets / state / (stem + ".md")).write_text("# fixture\n")
        self.pkg = self.root / "internal/wsagent"
        self.pkg.mkdir(parents=True)
        (self.root / "go.mod").write_text("module example\n\ngo 1.23\n")
        (self.pkg / "page_browser_test.go").write_text(BROWSER_SOURCE)
        (self.pkg / "plain_test.go").write_text(PLAIN_SOURCE)
        self.env = fixture_env(self.root)
        self.env.update(PYTHON_BIN=sys.executable, CI_TEST_SHARD_PREPARED_ASSETS="",
                        PYTHONDONTWRITEBYTECODE="1", FIXTURE_ROOT=str(self.root),
                        WS_SHARD_LOG_DIR=str(self.logs))
        self.env.pop("FIXTURE_FLAKY", None)
        self.env.pop("FIXTURE_SAMPLE", None)

    def fake(self, name, body):
        path = self.root / "bin" / name
        path.parent.mkdir(exist_ok=True)
        path.write_text("#!/bin/bash\n" + body)
        path.chmod(0o755)
        self.env["PATH"] = str(path.parent) + os.pathsep + os.environ["PATH"]

    def shard(self, *args, **extra):
        out = subprocess.run(["/bin/bash", str(self.root / "scripts/ci-test-shard.sh")] + list(args),
                             cwd=self.root, env=dict(self.env, **extra), capture_output=True,
                             text=True, timeout=180)
        self.assertNotIn("browser skips:", out.stdout)
        return out

    def skips(self, out):
        """The one summary line, also retained in shard.log."""
        prefix = "[ci-test-shard] browser skips: "
        lines = [line for line in out.stderr.splitlines() if "browser skips:" in line]
        self.assertEqual(len(lines), 1, out.stdout + out.stderr)
        self.assertTrue(lines[0].startswith(prefix), lines)
        self.assertIn(lines[0], (self.logs / "shard.log").read_text().splitlines())
        return lines[0][len(prefix):]

    def assertCode(self, out, code):
        self.assertEqual(out.returncode, code, out.stdout + out.stderr)


class BrowserSkipCounterTest(BrowserSkipFixture):
    """Classify hand-written logs without running a shard."""

    def setUp(self):
        super().setUp()
        self.counter = load_skips()
        self.logs.mkdir()

    def count(self, text, events=None, **options):
        log = self.logs / "packages.log"
        log.write_text(text)
        if events is not None:
            (self.logs / "packages.events.log").write_text(events)
        return self.counter.summarize([log], root=self.root, **options)

    def test_build_constraints(self):
        for expression, required in {
            "browser": True, "browser && timing": True, "heavy && browser": True,
            "(linux && browser) || (browser && darwin)": True, "browser || heavy": False,
            "!browser": False, "heavy": False, "!(browser || heavy)": False,
        }.items():
            with self.subTest(expression):
                text = "// Copyright\n\n//go:build %s\n\npackage x\n" % expression
                self.assertEqual(self.counter.requires_browser(text), required)
        self.assertFalse(self.counter.requires_browser("package x\n\n//go:build browser\n"))

    def test_interleaved_packages_in_events(self):
        import json
        other = self.root / "internal/wswhiteboard"
        other.mkdir()
        (other / "page_browser_test.go").write_text(BROWSER_SOURCE.replace("wsagent", "wswhiteboard"))
        line = site(BROWSER_SOURCE, "short")
        rows = [("wsagent", "run", "TestShort", None), ("wswhiteboard", "run", "TestShort", None),
                ("wswhiteboard", "output", "TestShort", "    page_browser_test.go:%d: x\n" % line),
                ("wsagent", "output", "TestShort", "    page_browser_test.go:%d: x\n" % line),
                ("wsagent", "skip", "TestShort", None), ("wswhiteboard", "skip", "TestShort", None),
                ("wswhiteboard", "pass", None, None), ("wsagent", "pass", None, None)]
        events = ""
        for package, action, test, output in rows:
            row = {"Action": action, "Package": "example/internal/" + package}
            row.update({"Test": test} if test else {}, **({"Output": output} if output else {}))
            events += json.dumps(row) + "\n"
        self.assertEqual(self.count("", events, short=True), "total=2 short=2 playwright=0 other=0")

    def test_event_stream_without_tests_is_a_real_zero(self):
        done = '{"Action":"skip","Package":"example/internal/wsagent"}\n'
        self.assertEqual(self.count("", done), "total=0 short=0 playwright=0 other=0")
        failed = '{"Action":"fail","Package":"example/internal/wsagent"}\n'
        self.assertTrue(self.count("", failed).startswith("unknown ("))

    def test_text_logs_take_the_package_from_the_closing_line(self):
        line = site(BROWSER_SOURCE, "after")
        text = (skip_text("TestAfter", "page_browser_test.go", line) +
                "PASS\nok  \texample/internal/wsagent\t0.1s\n")
        self.assertEqual(self.count(text), "total=1 short=0 playwright=0 other=1")
        self.assertEqual(self.count(text.replace("\n", "\r\n")), "total=1 short=0 playwright=0 other=1")
        elsewhere = text.replace("internal/wsagent", "internal/absent")
        self.assertTrue(self.count(elsewhere).startswith("unknown ("))

    def test_full_paths_markers_and_parallel_output(self):
        line = site(BROWSER_SOURCE, "short")
        for path in ("/src/internal/wsagent/page_browser_test.go",
                     r"C:\src\internal\wsagent\page_browser_test.go"):
            with self.subTest(path):
                text = ("\x16=== RUN   TestShort\n\x16=== PAUSE TestShort\n"
                        "\x16=== RUN   TestAfter\n\x16=== CONT  TestShort\n"
                        "    %s:%d: x\n\x16--- SKIP: TestShort (0.00s)\n"
                        "\x16=== NAME  TestAfter\n\x16--- PASS: TestAfter (0.00s)\n\x16PASS\n" % (path, line))
                self.assertEqual(self.count(text, package="./internal/wsagent", short=True),
                                 "total=1 short=1 playwright=0 other=0")

    def test_last_skip_call_wins_over_other_logged_sites(self):
        short, after = site(BROWSER_SOURCE, "short"), site(BROWSER_SOURCE, "after")
        text = ("=== RUN   TestShort\n    page_browser_test.go:%d: early\n"
                "    page_browser_test.go:%d: skip\n    page_browser_test.go:%d: cleanup log\n"
                "--- SKIP: TestShort (0.00s)\nPASS\n" % (after, short, short - 1))
        self.assertEqual(self.count(text, package="./internal/wsagent", short=True),
                         "total=1 short=1 playwright=0 other=0")

    def test_skips_outside_a_short_guard_are_other(self):
        for test, mark in (("TestElse", "else"), ("TestShortHelper", "shorthelper")):
            with self.subTest(test):
                text = skip_text(test, "page_browser_test.go", site(BROWSER_SOURCE, mark)) + "PASS\n"
                self.assertEqual(self.count(text, package="./internal/wsagent", short=True),
                                 "total=1 short=0 playwright=0 other=1")

    def test_playwright_text_matches_the_go_helper(self):
        helper = SCRIPT.parent.parent / "internal/wstestutil/playwright.go"
        message = re.search(r't\.Skip\("([^"]*)"', helper.read_text()).group(1)
        self.assertIn(self.counter.UNAVAILABLE, message)

    def test_time_limit_override(self):
        for value, seconds in (("1.5", 1.5), ("7", 7), (None, 30), ("", 30), ("soon", 30),
                               ("0", 30), ("-1", 30), ("nan", 30), ("inf", 30), ("1e300", 30)):
            with self.subTest(value=value):
                self.assertEqual(self.counter.time_limit(value), seconds)

    @unittest.skipUnless(hasattr(os, "mkfifo"), "needs a FIFO")
    def test_blocked_count_times_out(self):
        log = self.logs / "packages.log"
        os.mkfifo(log)
        out = subprocess.run([sys.executable, str(self.root / "scripts/ci_browser_skips.py"), str(log)],
                             env=dict(self.env, WS_SHARD_SKIP_REPORT_TIMEOUT_SEC="0.2"),
                             capture_output=True, text=True, timeout=60)
        self.assertEqual(out.stdout, "unknown (skip counter timed out)\n", out.stderr)

    def test_unfinished_and_recordless_logs_are_partial(self):
        line = site(BROWSER_SOURCE, "after")
        done = skip_text("TestAfter", "page_browser_test.go", line)
        counted = "total=1 short=0 playwright=0 other=1"
        package = "./internal/wsagent"
        self.assertEqual(self.count(done + "PASS\n", package=package), counted)
        self.assertEqual(self.count(done + "=== RUN   TestShort\n", package=package), counted + " partial=true")
        empty = self.logs / "batch-2.log"
        empty.write_text("")
        (self.logs / "packages.log").write_text(done + "PASS\n")
        self.assertEqual(self.counter.summarize([self.logs / "packages.log", empty], package, root=self.root),
                         counted + " partial=true")


class BrowserSkipReportTest(BrowserSkipFixture):
    """Drive the shard's exit paths with a fake Go tool."""

    # Each batch prints the file named after its only test, then may hang.
    BINARY = '''for last; do :; done
name="${last#*^(}"; name="${name%)*}"
cat "$FIXTURE_ROOT/$name.out"
if [[ -e "$FIXTURE_ROOT/$name.hang" ]]; then exec sleep 120; fi
'''

    def setUp(self):
        super().setUp()
        (self.root / "binary").write_text("#!/bin/bash\n" + self.BINARY)
        self.go('exit 9')
        for name, mark in (("TestAfter", "after"), ("TestShort", "short")):
            (self.root / (name + ".out")).write_text(
                skip_text(name, "page_browser_test.go", site(BROWSER_SOURCE, mark)) + "PASS\n")

    def go(self, run):
        self.fake("go", '''case "$*" in
  list*) echo example/internal/wsagent; exit 0 ;;
  "env GOEXE") exit 0 ;;
  *"-list ."*) printf 'TestAfter\\nTestShort\\n'; exit 0 ;;
  "test -c "*)
    if [[ -n "${FAIL_COMPILE:-}" ]]; then echo "FAIL example [build failed]"; exit "$FAIL_COMPILE"; fi
    cp "$FIXTURE_ROOT/binary" "$4"; chmod +x "$4"; exit 0 ;;
esac
''' + run + "\n")

    def batches(self, *args, **extra):
        return self.shard(*(args or ("lite", "wsagent", "0", "1")),
                          **dict({"CI_TEST_SHARD_MAX_RUN_BYTES": "14"}, **extra))

    def test_batches_without_retries_are_counted(self):
        out = self.batches()
        self.assertCode(out, 0)
        self.assertIn("batch 2 start", out.stderr)
        self.assertEqual(self.skips(out), "total=2 short=1 playwright=0 other=1")

    def test_whole_package_without_records_is_unknown(self):
        self.go("printf 'ok  \\texample/internal/wsagent\\t0.1s\\n'")
        out = self.shard("lite", "all")
        self.assertCode(out, 0)
        self.assertTrue(self.skips(out).startswith("unknown ("))

    def test_stale_logs_are_ignored(self):
        self.logs.mkdir()
        stale = ('{"Action":"run","Package":"example/internal/wsagent","Test":"TestAfter"}\n'
                 '{"Action":"skip","Package":"example/internal/wsagent","Test":"TestAfter"}\n'
                 '{"Action":"pass","Package":"example/internal/wsagent"}\n')
        for name in ("packages.events.log", "packages.log", "batch-wsagent-9.log"):
            (self.logs / name).write_text(stale)
        self.go("printf 'ok  \\texample/internal/wsagent\\t0.1s\\n'")
        self.assertTrue(self.skips(self.shard("lite", "all")).startswith("unknown ("))
        (self.logs / "shard.log").unlink()
        self.assertEqual(self.skips(self.batches()), "total=2 short=1 playwright=0 other=1")

    def test_watchdog_keeps_status_and_marks_partial(self):
        (self.root / "TestShort.hang").touch()
        (self.root / "TestShort.out").write_text("=== RUN   TestShort\n")
        out = self.batches(WS_SHARD_BATCH_TIMEOUT_SEC="2")
        self.assertCode(out, 124)
        self.assertEqual(self.skips(out), "total=1 short=0 playwright=0 other=1 partial=true")

    def test_never_started_batch_is_partial(self):
        (self.root / "TestAfter.hang").touch()
        out = self.batches(WS_SHARD_BATCH_TIMEOUT_SEC="2")
        self.assertCode(out, 124)
        self.assertNotIn("batch 2 start", out.stderr)
        self.assertEqual(self.skips(out), "total=1 short=0 playwright=0 other=1 partial=true")

    def test_watchdog_reads_events_of_a_killed_driver(self):
        # The watchdog fires causally: once the events are on disk, the next
        # poll of the runner advances its clock past any budget.
        clock = self.root / "clock.sh"
        clock.write_text('''sleep() {
  if grep -q '"skip"' "$FIXTURE_ROOT/logs/packages.events.log" 2>/dev/null; then
    SECONDS=$((SECONDS + 100000))
  fi
  command sleep "$@"
}
''')
        self.go('''echo '{"Action":"run","Package":"example/internal/wsagent","Test":"TestHelper"}'
echo '{"Action":"skip","Package":"example/internal/wsagent","Test":"TestHelper"}'
exec sleep 120''')
        out = self.shard("lite", "all", WS_TEST_MAX_RETRIES="1", WS_SHARD_DEADLINE_SEC="120",
                         BASH_ENV=str(clock))
        self.assertCode(out, 124)
        self.assertEqual(self.skips(out), "total=1 short=0 playwright=0 other=1 partial=true")

    @unittest.skipUnless(hasattr(os, "mkfifo"), "needs a FIFO")
    def test_counter_over_its_limit_keeps_the_status(self):
        fifo = self.logs / "packages.events.log"
        self.go('mkfifo "$FIXTURE_ROOT/logs/packages.events.log"; exit 7')

        def release():  # Only reached if the limit fails: unblock the reader.
            os.close(os.open(fifo, os.O_WRONLY | os.O_NONBLOCK))

        rescue = threading.Timer(60, release)
        rescue.start()
        self.addCleanup(rescue.cancel)
        out = self.shard("lite", "all", WS_SHARD_SKIP_REPORT_TIMEOUT_SEC="0.2")
        self.assertCode(out, 7)
        self.assertEqual(self.skips(out), "unknown (skip counter timed out)")

    def test_every_go_spelling_of_short(self):
        self.go('cat "$FIXTURE_ROOT/TestShort.out"; printf \'ok  \\texample/internal/wsagent\\t0.1s\\n\'')
        short = "total=1 short=1 playwright=0 other=0"
        full = "total=1 short=0 playwright=0 other=1"
        cases = [([flag], short) for flag in ("-short", "--short", "-test.short", "--test.short",
                                              "--test.short=1")]
        cases += [(["-short=" + value], short) for value in ("1", "t", "T", "TRUE", "true", "True")]
        cases += [(["-short", "-short=" + value], full)
                  for value in ("0", "f", "F", "FALSE", "false", "False")]
        cases += [(["-test.short", "--test.short=false"], full)]
        for flags, counts in cases:
            with self.subTest(flags=flags):
                out = self.shard("all", *flags)
                self.assertCode(out, 0)
                self.assertEqual(self.skips(out), counts)

    def test_failure_before_any_test_is_unknown(self):
        for code in (1, 2):
            with self.subTest(code=code):
                shutil.rmtree(self.logs, ignore_errors=True)
                out = self.batches(FAIL_COMPILE=str(code))
                self.assertCode(out, code)
                self.assertTrue(self.skips(out).startswith("unknown ("))

    def test_broken_counter_never_changes_the_result(self):
        helper = self.root / "scripts/ci_browser_skips.py"
        for label, body in (("crash", "raise SystemExit('leaked')"), ("shape", "print('total=0')"),
                            ("missing", None)):
            with self.subTest(label):
                shutil.rmtree(self.logs, ignore_errors=True)
                helper.write_text(body) if body else helper.unlink()
                out = self.batches()
                self.assertCode(out, 0)
                self.assertTrue(self.skips(out).startswith("unknown ("))
                self.assertNotIn("leaked", out.stderr)

    def test_probes_usage_errors_and_verify_stay_silent(self):
        self.go("echo listed")
        for args, code in ((("all", "-list", "."), 0), (("wsagent", "0", "1", "-list=."), 0),
                           (("wsagent", "3", "2"), 2), (("unknown",), 2)):
            with self.subTest(args):
                out = self.shard(*args)
                self.assertCode(out, code)
                self.assertNotIn("browser skips:", out.stderr)
        self.fake("go", '''case "$*" in
  list*) printf 'example/%s\\n' cmd/ws-mcp internal/{mcp,wsagent,wsdashboard,wsdoc,wsfuture,wsindex,wsledger,wsreview,wstrackerhost} ;;
  *) printf 'Test%s\\n' 1 2 3 4 5 6 7 8 9 10 11 12 ;;
esac
''')
        out = self.shard("verify")
        self.assertCode(out, 0)
        self.assertEqual(len(out.stdout.splitlines()), 2)
        self.assertNotIn("browser skips:", out.stderr)


@unittest.skipIf(os.name == "nt", "needs POSIX signals and process groups")
class BrowserSkipSignalTest(BrowserSkipFixture):
    """Signals end the shard at once, by that signal, leaving nothing behind."""

    # A counter that hangs, and an rm that stops at the path named by HOLD.
    PYTHON = '''case "$*" in
  *ci_browser_skips*) echo $$ >"$FIXTURE_ROOT/counter.new"
    mv "$FIXTURE_ROOT/counter.new" "$FIXTURE_ROOT/counter"; exec sleep 600 ;;
esac
'''
    RM = '''if [[ -n "${HOLD:-}" && "$*" == *"$HOLD" && ! -e "$FIXTURE_ROOT/held" ]]; then
  : >"$FIXTURE_ROOT/held"
  while [[ ! -e "$FIXTURE_ROOT/release" ]]; do /bin/sleep 0.05; done
fi
exec /bin/rm "$@"
'''

    def setUp(self):
        super().setUp()
        self.phase = self.root / "phase"
        self.fake("mktemp", 'mkdir "$FIXTURE_ROOT/phase"; echo "$FIXTURE_ROOT/phase"\n')
        self.fake("rm", self.RM)
        self.fake("python", self.PYTHON + 'exec "%s" "$@"\n' % sys.executable)
        self.fake("go", '''case "$*" in
  list*) echo example/internal/wsagent; exit 0 ;;
esac
if [[ -n "${HANG_TESTS:-}" ]]; then : >"$FIXTURE_ROOT/testing"; exec sleep 600; fi
''')
        self.env["PYTHON_BIN"] = str(self.root / "bin/python")

    def start(self, **extra):
        for name in ("counter", "held", "release", "testing"):
            (self.root / name).unlink(missing_ok=True)
        shutil.rmtree(self.phase, ignore_errors=True)
        shutil.rmtree(self.logs, ignore_errors=True)
        with (self.root / "stderr").open("w") as errors:
            process = subprocess.Popen(
                ["/bin/bash", str(self.root / "scripts/ci-test-shard.sh"), "lite", "all"],
                cwd=self.root, env=dict(self.env, **extra), stdout=subprocess.DEVNULL,
                stderr=errors, start_new_session=True)
        self.addCleanup(self.reap, process)
        return process

    def reap(self, process):
        """Kill what the shard's group still holds, such as an orphaned test."""
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except (ProcessLookupError, PermissionError):
            pass
        process.wait()

    def reached(self, process, marker):
        path = self.root / marker
        end = time.monotonic() + 60
        while not path.exists():
            self.assertIsNone(process.poll(), (self.root / "stderr").read_text())
            self.assertLess(time.monotonic(), end, "no " + marker)
            time.sleep(0.02)
        return path

    def send(self, process, signum):
        # Ctrl-C reaches the whole foreground group.
        (os.killpg if signum == signal.SIGINT else os.kill)(process.pid, signum)

    def assertEnded(self, process, signum):
        self.assertEqual(process.wait(60), -signum, (self.root / "stderr").read_text())
        self.assertFalse(self.phase.exists(), "phase_tmp was left behind")

    def summaries(self):
        return [line.split("browser skips: ")[1]
                for line in (self.root / "stderr").read_text().splitlines()
                if "browser skips:" in line]

    def test_signal_stops_a_hanging_counter(self):
        for signals in ((signal.SIGTERM,), (signal.SIGINT,), (signal.SIGHUP,),
                        (signal.SIGTERM, signal.SIGTERM)):
            with self.subTest(signals=signals):
                process = self.start()
                counter = int(self.reached(process, "counter").read_text())
                for signum in signals:
                    self.send(process, signum)
                self.assertEnded(process, signals[0])
                with self.assertRaises(ProcessLookupError):
                    os.kill(counter, 0)

    def test_signal_during_tests_skips_the_counter(self):
        process = self.start(HANG_TESTS="1")
        self.reached(process, "testing")
        self.send(process, signal.SIGTERM)
        self.assertEnded(process, signal.SIGTERM)
        self.assertEqual(self.summaries(), ["unknown (interrupted)"])
        self.assertFalse((self.root / "counter").exists())

    def test_second_signal_still_removes_phase_tmp(self):
        # Both removals of on_exit, after a signal and after a normal exit.
        real = dict(PYTHON_BIN=sys.executable)
        for first, hold in ((signal.SIGTERM, "/phase/cache"), (signal.SIGTERM, "/phase"),
                            (None, "/phase/cache"), (None, "/phase")):
            for second in (signal.SIGTERM, signal.SIGINT):
                with self.subTest(first=first, hold=hold, second=second):
                    hang = {"HANG_TESTS": "1"} if first else {}
                    process = self.start(HOLD=hold, **real, **hang)
                    if first:
                        self.reached(process, "testing")
                        self.send(process, first)
                    self.reached(process, "held")
                    self.send(process, second)
                    (self.root / "release").touch()
                    self.assertEnded(process, first or second)


@unittest.skipUnless(shutil.which("go"), "Go toolchain required")
class RealGoBrowserSkipTest(BrowserSkipFixture):
    """Count skips in genuine go test output."""

    LITE = "total=6 short=2 playwright=1 other=3"
    FULL = "total=5 short=0 playwright=1 other=4"

    def test_passing_and_failing_lite_runs(self):
        out = self.shard("lite", "all", WS_TEST_MAX_RETRIES="1")
        self.assertCode(out, 0)
        self.assertEqual(self.skips(out), self.LITE)
        shutil.rmtree(self.logs)
        # The retry logs beside the initial events must not count twice.
        out = self.shard("lite", "all", WS_TEST_MAX_RETRIES="1", FIXTURE_FLAKY="1")
        self.assertCode(out, 0)
        self.assertIn("recovered flake", out.stdout)
        self.assertEqual(self.skips(out), self.LITE)
        shutil.rmtree(self.logs)
        (self.pkg / "marker").unlink()
        out = self.shard("lite", "all", "-v", FIXTURE_FLAKY="1")
        self.assertCode(out, 1)
        self.assertEqual(self.skips(out), self.LITE)

    def test_full_lane_never_reports_short(self):
        out = self.shard("all", WS_TEST_MAX_RETRIES="1")
        self.assertCode(out, 0)
        self.assertEqual(self.skips(out), self.FULL)

    def test_batched_runs(self):
        for retries in ("0", "1"):
            with self.subTest(retries=retries):
                shutil.rmtree(self.logs, ignore_errors=True)
                out = self.shard("lite", "wsagent", "0", "1", WS_TEST_MAX_RETRIES=retries,
                                 CI_TEST_SHARD_MAX_RUN_BYTES="40")
                self.assertCode(out, 0)
                self.assertIn("batch 2 start", out.stderr)
                self.assertEqual(self.skips(out), self.LITE)

    def test_build_failure_is_unknown(self):
        (self.pkg / "broken_test.go").write_text("package wsagent\n\nvar _ = undefined\n")
        for retries in ("0", "1"):
            with self.subTest(retries=retries):
                shutil.rmtree(self.logs, ignore_errors=True)
                out = self.shard("lite", "all", WS_TEST_MAX_RETRIES=retries)
                self.assertCode(out, 1)
                self.assertTrue(self.skips(out).startswith("unknown ("))


@unittest.skipUnless(shutil.which("node"), "Node required")
class BrowserLaneTest(BrowserSkipFixture):
    """Preflight and forced environment, with a stand-in Playwright module."""

    def setUp(self):
        super().setUp()
        self.fake("go", '''echo "$*" >>"$FIXTURE_ROOT/calls"
case "$*" in
  "test -tags=heavy,browser -list ."*)
    printf 'Test%s\\n' Browser Plain CompositeAccumulationBudgetBrowser ;;
  "test -tags=heavy -list ."*)
    if [[ -n "${FAIL_HEAVY:-}" ]]; then exit 5; fi
    echo TestPlain ;;
  "env GOEXE") ;;
  "test -c "*) cp "$FIXTURE_ROOT/binary" "$4"; chmod +x "$4" ;;
esac
''')
        (self.root / "binary").write_text('''#!/bin/bash
echo "skip=$WS_ALLOW_PLAYWRIGHT_SKIP build=$WS_REQUIRE_FRONTEND_BUILD module=$WS_PLAYWRIGHT_MODULE"
printf 'arg:%s\\n' "$@"
printf '=== RUN   TestBrowser\\n--- PASS: TestBrowser (0.00s)\\nPASS\\n'
''')
        self.module = self.root / "modules/playwright"
        self.module.mkdir(parents=True)
        self.install("async options => { record(options); return browser; }")

    def install(self, launch):
        (self.module / "index.js").write_text('''const fs = require('node:fs');
const record = options => fs.writeFileSync(process.env.FIXTURE_ROOT + '/launch', JSON.stringify(options));
const browser = { newPage: async () => ({ close: async () => {} }), close: async () => {} };
exports.chromium = { launch: %s };
''' % launch)

    def calls(self):
        path = self.root / "calls"
        return path.read_text().splitlines() if path.exists() else []

    def test_forced_environment_reaches_the_tests(self):
        import json
        out = self.shard("browser", "wsagent", "-timeout", "30m", CI="true", WS_ALLOW_PLAYWRIGHT_SKIP="1",
                         WS_REQUIRE_FRONTEND_BUILD="0", NODE_PATH=str(self.module.parent))
        self.assertCode(out, 0)
        self.assertIn("skip=0 build=1 module=%s" % self.module, out.stdout.splitlines())
        self.assertIn("arg:-test.run=^(TestBrowser)$", out.stdout.splitlines())
        self.assertIn("arg:-test.timeout=30m", out.stdout.splitlines())
        self.assertEqual((self.logs / "selected-tests.log").read_text(), "TestBrowser\n")
        self.assertIn("excludes TestCompositeAccumulationBudgetBrowser", out.stderr)
        launch = json.loads((self.root / "launch").read_text())
        self.assertIs(launch["headless"], True)
        self.assertIn("--use-mock-keychain", launch["args"])

    def test_explicit_module_never_falls_back(self):
        usable = {"NODE_PATH": str(self.module.parent)}
        out = self.shard("browser", "wsagent", WS_PLAYWRIGHT_MODULE=str(self.root / "absent"), **usable)
        self.assertNotEqual(out.returncode, 0)
        self.assertIn("WS_PLAYWRIGHT_MODULE", out.stderr)
        self.assertEqual(self.calls(), [])
        wrapper = self.root / "wrapper.cjs"
        wrapper.write_text("module.exports = require('./modules/playwright');\n")
        out = self.shard("browser", "wsagent", WS_PLAYWRIGHT_MODULE=str(wrapper), **usable)
        self.assertCode(out, 0)
        self.assertIn("module=%s" % wrapper, out.stdout)

    def test_relative_module_reaches_go_as_absolute(self):
        out = self.shard("browser", "wsagent", WS_PLAYWRIGHT_MODULE="modules/playwright")
        self.assertCode(out, 0)
        self.assertIn("skip=0 build=1 module=%s" % self.module, out.stdout.splitlines())

    def test_unusable_playwright_stops_before_go(self):
        out = self.shard("browser", "wsagent")
        self.assertNotEqual(out.returncode, 0)
        self.assertIn("Playwright unavailable", out.stderr)
        self.install("async () => { throw new Error('no chromium here'); }")
        out = self.shard("browser", "wsagent", WS_PLAYWRIGHT_MODULE=str(self.module))
        self.assertNotEqual(out.returncode, 0)
        self.assertIn("no chromium here", out.stderr)
        self.install("() => new Promise(() => setInterval(() => {}, 1000))")
        out = self.shard("browser", "wsagent", WS_PLAYWRIGHT_MODULE=str(self.module),
                         WS_SHARD_PREFLIGHT_TIMEOUT_SEC="2")
        self.assertCode(out, 124)
        self.assertEqual(self.calls(), [])

    def test_missing_node_stops_before_go(self):
        # A PATH of links, because the system directories may hold a node.
        tools = self.root / "bin"
        for name in ("awk", "cat", "comm", "date", "dirname", "grep", "mkdir", "mktemp",
                     "mv", "ps", "rm", "sed", "sleep", "sort", "tail", "tr"):
            (tools / name).symlink_to(shutil.which(name))
        out = self.shard("browser", "wsagent", PATH=str(tools), WS_PLAYWRIGHT_MODULE=str(self.module))
        self.assertNotEqual(out.returncode, 0)
        self.assertIn("node is not installed", out.stderr)
        self.assertEqual(self.calls(), [])

    def test_go_timeout_default_and_caller_override(self):
        for flags, want in (((), "30m"), (("-timeout", "7m"), "7m")):
            with self.subTest(flags=flags):
                out = self.shard("browser", "wsagent", *flags, WS_PLAYWRIGHT_MODULE=str(self.module))
                self.assertCode(out, 0)
                timeouts = [line for line in out.stdout.splitlines() if line.startswith("arg:-test.timeout=")]
                self.assertEqual(timeouts[-1], "arg:-test.timeout=" + want)

    def test_probe_skips_the_preflight(self):
        self.allow.write_text("not an entry\n")
        out = self.shard("browser", "wsagent", "0", "1", "-list", ".")
        self.assertCode(out, 0)
        self.assertFalse((self.root / "launch").exists())
        self.assertNotIn("browser skips:", out.stderr)

    def test_flags_that_bypass_the_lane_are_rejected(self):
        for flags in (("-args", "x"), ("-exec", "env"), ("-exec=env",)):
            with self.subTest(flags=flags):
                out = self.shard("browser", "wsagent", *flags, WS_PLAYWRIGHT_MODULE=str(self.module))
                self.assertCode(out, 2)
                self.assertIn("remove " + flags[0], out.stderr)
        self.assertEqual(self.calls(), [])

    def test_failed_discovery_fails_the_lane(self):
        self.logs.mkdir()
        (self.logs / "selected-tests.log").write_text("TestOfAnEarlierShard\n")
        out = self.shard("browser", "wsagent", WS_PLAYWRIGHT_MODULE=str(self.module), FAIL_HEAVY="1")
        self.assertCode(out, 5)
        self.assertTrue(all("-list" in call for call in self.calls()), self.calls())
        self.assertFalse((self.logs / "selected-tests.log").exists())

# Each test name says how it ends. TestMain stands in for faults that a test
# body cannot cause: a test that never starts and a nonzero exit after PASS.
ALLOW_SOURCE = """//go:build browser

package wsagent

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	flag.Parse()
	selected := flag.Lookup("test.run").Value.String()
	if absent := os.Getenv("FIXTURE_ABSENT"); absent != "" {
		flag.Set("test.skip", "^"+absent+"$")
	}
	code := m.Run()
	if strings.Contains(selected, "TestLeaksExit") {
		code = 3
	}
	os.Exit(code)
}

func TestOk(t *testing.T) {
	switch os.Getenv("FIXTURE_OK") {
	case "fail":
		t.Error("red")
	case "hang":
		time.Sleep(time.Hour)
	}
}

func TestUnended(t *testing.T)   { fmt.Print("no newline") }
func TestFails(t *testing.T)     { t.Error("red") }
func TestHangs(t *testing.T)     { time.Sleep(time.Hour) }
func TestSkips(t *testing.T)     { t.Skip("not here") }
func TestPasses(t *testing.T)    {}
func TestLeaksExit(t *testing.T) {}

// Like a browser test's node process, the child outlives the panic.
func TestPanics(t *testing.T) {
	if path := os.Getenv("FIXTURE_CHILD"); path != "" {
		child := exec.Command("sleep", "3600")
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(path, []byte(strconv.Itoa(child.Process.Pid)), 0600)
	}
	panic("boom")
}
"""


@unittest.skipUnless(shutil.which("go") and shutil.which("node"), "Go and Node required")
class BrowserAllowListTest(BrowserSkipFixture):
    """The allow-list against a real test binary."""

    LISTED = {"TestFails": "t-ready", "TestPanics": "t-todo", "TestHangs": "t-idea",
              "TestSkips": "t-ready", "TestPasses": "t-ready", "TestLeaksExit": "t-ready"}

    def setUp(self):
        super().setUp()
        for name in ("page_browser_test.go", "plain_test.go"):
            (self.pkg / name).unlink()
        (self.pkg / "allow_browser_test.go").write_text(ALLOW_SOURCE)
        # The heavy-tag inventory needs a package that builds without browser.
        (self.pkg / "doc.go").write_text("package wsagent\n")
        module = self.root / "modules/playwright"
        module.mkdir(parents=True)
        (module / "index.js").write_text(
            "exports.chromium = { launch: async () => ({ newPage: async () => ({ close: async () => {} }),"
            " close: async () => {} }) };\n")
        self.env.update(WS_PLAYWRIGHT_MODULE=str(module), WS_SHARD_LISTED_TIMEOUT_SEC="5")

    def list_tests(self, *names):
        self.allow.write_text("# comment\n\n" + "".join(
            "wsagent %s %s\n" % (name, self.LISTED.get(name, "t-ready")) for name in names))

    def lane(self, **extra):
        return self.shard("browser", "wsagent", **extra)

    def notes(self, out, prefix):
        prefix = "[ci-test-shard] " + prefix
        return [line[len(prefix):] for line in out.stderr.splitlines() if line.startswith(prefix)]

    def test_listed_reds_are_excused_and_every_outcome_is_named(self):
        self.list_tests(*self.LISTED)
        child = self.root / "child"
        out = self.lane(FIXTURE_CHILD=str(child))
        if os.name == "posix":
            self.assertGone(int(child.read_text()))
        self.assertCode(out, 0)
        self.assertEqual(sorted(self.notes(out, "listed excused red: ")), [
            "TestFails (ticket t-ready): failed",
            "TestHangs (ticket t-idea): timed out",
            "TestLeaksExit (ticket t-ready): failed",
            "TestPanics (ticket t-todo): panicked"])
        self.assertEqual(self.notes(out, "listed passed: "),
                         ["TestPasses (ticket t-ready): the entry can be dropped"])
        self.assertEqual(self.notes(out, "listed skipped: "), ["TestSkips (ticket t-ready)"])
        self.assertEqual(self.notes(out, "browser lane summary: "),
                         ["unlisted=2 listed passed=1 red=4 skipped=1"])
        batch = (self.logs / "batch-wsagent-1.log").read_text()
        for name in ("TestOk", "TestUnended"):
            self.assertIn("--- PASS: %s (" % name, batch)
        self.assertEqual(self.skips(out).split()[0], "total=1")

    def assertGone(self, pid):
        """A killed orphan stays visible until init reaps it."""
        end = time.monotonic() + 10
        while time.monotonic() < end:
            try:
                os.kill(pid, 0)
            except ProcessLookupError:
                return
            time.sleep(0.02)
        os.kill(pid, signal.SIGKILL)
        self.fail("the listed test's child is still running")

    def test_unlisted_reds_fail_after_the_listed_tests_ran(self):
        self.list_tests(*self.LISTED)
        for label, extra, code in (
                ("fail", {"FIXTURE_OK": "fail"}, 1),
                ("batch watchdog", {"FIXTURE_OK": "hang", "WS_SHARD_BATCH_TIMEOUT_SEC": "3"}, 124),
                # The unlisted run uses up the whole shard budget.
                ("shard deadline", {"FIXTURE_OK": "hang", "WS_SHARD_DEADLINE_SEC": "20"}, 124),
                ("no verdict", {"FIXTURE_ABSENT": "TestUnended"}, 1)):
            with self.subTest(label):
                shutil.rmtree(self.logs, ignore_errors=True)
                out = self.lane(**extra)
                self.assertCode(out, code)
                self.assertEqual(len(self.notes(out, "listed passed: ")), 1)
                self.assertEqual(len(self.notes(out, "listed excused red: ")), 4)
                if label == "no verdict":
                    self.assertEqual(self.notes(out, "no verdict: "), ["TestUnended"])
                    self.assertIn("1 unlisted tests have no verdict", out.stderr)

    def test_listed_test_that_never_starts_fails(self):
        self.list_tests("TestOk", *self.LISTED)
        out = self.lane(FIXTURE_ABSENT="TestPasses")
        self.assertCode(out, 1)
        self.assertEqual(self.notes(out, "listed failure: "),
                         ["TestPasses (ticket t-ready): never started"])
        self.assertEqual(self.notes(out, "browser lane summary: "),
                         ["unlisted=1 listed passed=1 red=4 skipped=1 failed=1"])

    def test_build_failure_fails_when_every_test_is_listed(self):
        self.list_tests("TestOk", "TestUnended", *self.LISTED)
        self.fake("go", 'if [[ "$1 $2" == "test -c" ]]; then echo "[build failed]"; exit 1; fi\n'
                        'exec "%s" "$@"\n' % shutil.which("go"))
        out = self.lane()
        self.assertCode(out, 1)
        self.assertIn("[build failed]", out.stdout)
        self.assertEqual(list(self.logs.glob("listed-*")), [])
        # The same list with a working build has no unlisted run at all.
        (self.root / "bin/go").unlink()
        shutil.rmtree(self.logs)
        out = self.lane()
        self.assertCode(out, 0)
        self.assertEqual(self.notes(out, "browser lane summary: "),
                         ["unlisted=0 listed passed=3 red=4 skipped=1"])
        self.assertEqual(list(self.logs.glob("batch-*")), [])

    def test_retry_default_is_one_in_the_browser_lane_only(self):
        del self.env["WS_TEST_MAX_RETRIES"]
        for args, limit in ((("browser", "wsagent"), 1), (("wsagent", "0", "1"), 5)):
            with self.subTest(args):
                shutil.rmtree(self.logs, ignore_errors=True)
                self.allow.write_text("" if limit == 1 else "not read\n")
                out = self.shard(*args, FIXTURE_OK="fail", FIXTURE_ABSENT="TestHangs|TestPanics|TestFails")
                self.assertNotEqual(out.returncode, 0)
                self.assertIn("TestOk attempt=1/%d" % limit, out.stdout)
                self.assertNotIn("TestOk attempt=%d/" % (limit + 1), out.stdout)

    def test_bad_entries_are_all_reported_and_stop_the_lane(self):
        self.allow.write_text("""wsagent TestOk t-done
wsagent TestUnended t-dropped
mcp TestElsewhere t-absent
wsagent TestAbsent t-ready
wsagent TestPasses t-ready
wsagent TestPasses t-todo
other TestOk t-ready
wsagent TestOk
mcp TestNotCheckedHere t-idea
mcp TestReopened t-both
""")
        for state in ("ready", ".done"):
            (self.tickets / state / "t-both.md").write_text("")
        out = self.lane()
        self.assertCode(out, 1)
        self.assertEqual(self.notes(out, "browser allow-list: "), [
            "line 1: wsagent TestOk: ticket t-done is closed (in .done)",
            "line 2: wsagent TestUnended: ticket t-dropped is dropped (in .dropped)",
            "line 3: mcp TestElsewhere: ticket t-absent does not exist",
            "line 4: TestAbsent is not in the wsagent browser-lane inventory",
            "line 6: duplicate of line 5: wsagent TestPasses",
            "line 7: unknown selector other",
            "line 8: malformed entry (want `<selector> <TestName> <ticket-stem>`): wsagent TestOk",
            "line 10: mcp TestReopened: ticket t-both has a file in more than one of ready, .done"])
        self.assertEqual([p.name for pattern in ("batch-*", "listed-*", "compilation-*")
                          for p in self.logs.glob(pattern)], [])
        self.allow.unlink()
        out = self.lane()
        self.assertCode(out, 1)
        self.assertIn("browser-allow-list.txt is missing", out.stderr)
        self.allow.write_text("")
        shutil.rmtree(self.tickets)
        out = self.lane()
        self.assertCode(out, 1)
        self.assertIn("ticket directory ../ai-docs/tickets is missing", out.stderr)


if __name__ == "__main__":
    unittest.main()
