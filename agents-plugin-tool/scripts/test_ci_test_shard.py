#!/usr/bin/env python3
"""Exercise the real shard runner with a tiny fake Go tool under system Bash."""
import os
import shutil
import sys
from pathlib import Path
import signal
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("ci-test-shard.sh").resolve()


def fixture_env(root):
    """Do not let the caller's CI budget, artifacts or nested retry state leak in."""
    env = {k: v for k, v in os.environ.items()
           if not k.startswith(("WS_TEST_", "WS_SHARD_", "GITHUB_", "CI_TEST_SHARD_"))
           and k not in ("RUNNER_TEMP", "WS_RUN_STARTED_AT", "WS_JOB_STARTED_AT",
                         "WS_RETRY_INPUT", "WS_ALLOW_PLAYWRIGHT_SKIP", "CI", "PYTHON_BIN")}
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
    example/internal/wsindex
  exit 0
  ;;
*"-list ."*)
  printf 'Test1\\nTest2\\nTest3\\nTest4\\nTest5\\nTest6\\n'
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
            self.assertIn("rest[1,1,1]", line)
            self.assertIn("rest/3 and legacy rest/2 package partitions", line)
            self.assertIn("wsagent/5", line)

        list_out = self.run_raw(["all", "-list", "."], go_script)
        self.assertEqual(list_out.returncode, 0, list_out.stdout + list_out.stderr)
        self.assertEqual(list_out.stdout.strip(), "Test1\nTest2\nTest3\nTest4\nTest5\nTest6")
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
    example/internal/wsauditstore \\
    example/internal/wsdoc \\
    example/internal/wsfuture \\
    example/internal/wsgit \\
    example/internal/wsholdergo \\
    example/internal/wsindex \\
    example/internal/wsledger/child \\
    example/internal/wslive \\
    example/internal/wsremote \\
    example/internal/wsreview \\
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

        for bucket, want in {
            0: ["example/internal/wsholdergo", "example/internal/wswhiteboard",
                "example/internal/wsfuture"],
            1: ["example/internal/wsdoc", "example/internal/wsgit",
                "example/internal/wsremote", "example/internal/wsreview",
                "example/internal/wsledger/child"],
            2: ["example/internal/wsauditstore", "example/internal/wsindex",
                "example/internal/wstracker", "example/internal/wslive"],
        }.items():
            self.assertEqual(selected("rest", str(bucket), "3"), sorted(want))

        for bucket, want in {
            0: ["example/internal/wsauditstore", "example/internal/wsindex",
                "example/internal/wsgit", "example/internal/wslive",
                "example/internal/wsdoc", "example/internal/wsledger/child"],
            1: ["example/internal/wswhiteboard", "example/internal/wsremote",
                "example/internal/wsreview", "example/internal/wsholdergo",
                "example/internal/wsfuture", "example/internal/wstracker"],
        }.items():
            self.assertEqual(selected("rest", str(bucket), "2"), sorted(want))
        self.assertEqual(selected("rest", "2", "4"), ["example/internal/wsledger/child"])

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


if __name__ == "__main__":
    unittest.main()
