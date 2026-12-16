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
            env = dict(os.environ, PATH=tmp + os.pathsep + os.environ["PATH"],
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
                env = dict(os.environ, PATH=tmp + os.pathsep + os.environ["PATH"],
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
            env = dict(os.environ, PATH=tmp + os.pathsep + os.environ["PATH"],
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
    example/internal/wsfuture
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

        list_out = self.run_raw(["all", "-list", "."], go_script)
        self.assertEqual(list_out.returncode, 0, list_out.stdout + list_out.stderr)
        self.assertEqual(list_out.stdout.strip(), "Test1\nTest2\nTest3\nTest4\nTest5\nTest6")
        self.assertNotIn("log_dir=", list_out.stdout)
        self.assertNotIn("[ci-test-shard]", list_out.stdout)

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


if __name__ == "__main__":
    unittest.main()
