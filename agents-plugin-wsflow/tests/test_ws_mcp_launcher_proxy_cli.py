"""CLI proxy, mailbox wait, parent-watch, and Go-parity launcher tests."""

import io
import json
import os
from pathlib import Path
import re
import sys
import threading
import unittest
from unittest import mock

TESTS_DIR = Path(__file__).resolve().parent
if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

from launcher_proxy_test_support import LauncherProxyBase
from launcher_test_support import load_launcher, patch_thread_clock


class LauncherProxyCliTest(LauncherProxyBase):
    # --- CLI & mailbox wait -------------------------------------------------------

    def test_cli_retries_missing_and_stale_endpoints_with_one_deadline(self):
        self.launcher.DAEMON_RETRY_SECONDS = 10.0
        self.launcher.DAEMON_RETRY_POLL_SECONDS = 1.0
        for stale in (False, True):
            with self.subTest(stale=stale):
                now = [0.0]
                reads = []
                daemon = self.daemon(cli_exit_code=0)
                link = self.link(allow_start=False)
                def discover(directory):
                    reads.append(directory)
                    if len(reads) >= 3:
                        return daemon.endpoint()
                    return {"port": 1, "token": "stale"} if stale else None
                stdout = io.BytesIO()
                with patch_thread_clock(
                         self.launcher.time,
                         monotonic_fn=lambda: now[0],
                         sleep_fn=lambda seconds: now.__setitem__(0, now[0] + seconds),
                     ), \
                     mock.patch.object(self.launcher, "read_daemon_endpoint", side_effect=discover):
                    code = self.launcher.proxy_cli(link, ["tools"], stdout, io.BytesIO())
                self.assertEqual(code, 0)
                self.assertEqual(json.loads(stdout.getvalue())["served_by"], "daemon")
                self.assertEqual(len(reads), 3)
                self.assertEqual(len(daemon.hellos), 1)

    def test_cli_never_appears_exhausts_budget(self):
        now = [0.0]
        stderr = io.BytesIO()
        with patch_thread_clock(
            self.launcher.time,
            monotonic_fn=lambda: now[0],
            sleep_fn=lambda seconds: now.__setitem__(0, now[0] + seconds),
        ):
            code = self.launcher.proxy_cli(self.link(allow_start=False), ["tools"], io.BytesIO(), stderr)
        self.assertEqual(code, 1)
        self.assertEqual(now[0], 0.3)
        self.assertIn(b"(waited 0.3s for the dashboard daemon)", stderr.getvalue())

    def test_cli_against_a_newer_minor_daemon_fails_without_waiting(self):
        daemon = self.daemon(version="0.49.0")
        daemon.write_endpoint(self.daemon_dir)
        now = [0.0]
        stderr = io.BytesIO()
        with patch_thread_clock(
            self.launcher.time,
            monotonic_fn=lambda: now[0],
            sleep_fn=lambda seconds: now.__setitem__(0, now[0] + seconds),
        ):
            code = self.launcher.proxy_cli(self.link(allow_start=False), ["tools"], io.BytesIO(), stderr)
        self.assertEqual(code, 1)
        self.assertEqual(now[0], 0.0, "a newer-minor daemon must not spend the retry budget")
        self.assertIn(b"a newer minor than this plugin (0.48.16); update this plugin and restart this session", stderr.getvalue())
        self.assertEqual(daemon.hellos, [])

    def test_cli_failure_after_hello_is_not_retried(self):
        for refuse in (False, True):
            with self.subTest(refuse=refuse):
                daemon = self.daemon(refuse_reason="closing after hello" if refuse else "")
                daemon.write_endpoint(self.daemon_dir)
                # Close after acceptance without a final frame.
                daemon.serve_cli = lambda conn, hello: None
                stderr = io.BytesIO()
                self.assertEqual(self.launcher.proxy_cli(self.link(), ["tools"], io.BytesIO(), stderr), 1)
                self.assertEqual(len(daemon.hellos), 1)
                self.assertNotIn(b"waited", stderr.getvalue())

    def test_mailbox_wait_runs_in_the_daemon_with_its_frames_unpacked(self):
        daemon = self.daemon()
        daemon.write_endpoint(self.daemon_dir)
        stdout, stderr = io.BytesIO(), io.BytesIO()
        code = self.launcher.proxy_cli(self.link(), ["mailbox", "wait", "--session-key", "k", "--format", "json"], stdout, stderr)
        self.assertEqual(code, 7)
        self.assertEqual(json.loads(stdout.getvalue()), {"served_by": "daemon", "args": ["--session-key", "k", "--format", "json"], "owner_pid": os.getpid()})
        # Bytes, UTF-8, the daemon's newlines as sent: no console code page
        # and no newline translation on any platform.
        self.assertEqual(stderr.getvalue(), b"fake: waiting\n")
        self.assertEqual(daemon.hellos[0]["mode"], "cli")
        self.assertEqual(daemon.hellos[0]["argv"], ["mailbox", "wait", "--session-key", "k", "--format", "json"])
        self.assertEqual(self.runtime_log(), [])

    def test_mailbox_stream_flushes_each_arrival_before_the_next_frame(self):
        stdout, stderr = io.BytesIO(), io.BytesIO()
        arrivals = ['{"kinds":["mail"],"unread":1}\n', '{"kinds":["board"],"board":1}\n']
        stream = mock.Mock()

        def frames():
            yield json.dumps({"stream": "stdout", "data": arrivals[0]}).encode() + b"\n"
            self.assertEqual(stdout.getvalue(), arrivals[0].encode())
            yield json.dumps({"stream": "stderr", "data": "diagnostic\n"}).encode() + b"\n"
            yield json.dumps({"stream": "stdout", "data": arrivals[1]}).encode() + b"\n"
            self.assertEqual(stdout.getvalue(), "".join(arrivals).encode())
            yield json.dumps({"final": True, "exit_code": 130, "data": ""}).encode() + b"\n"

        stream.read_line.side_effect = frames()
        link = mock.Mock(env=self.env, runtime_version="0.48.16")
        link.connect.return_value = stream
        argv = ["mailbox", "wait", "--session-key", "k", "--stream", "--timeout", "10m"]
        with mock.patch.object(self.launcher, "watch_parent_exit") as watch:
            code = self.launcher.proxy_cli(link, argv, stdout, stderr)
        self.assertEqual(code, 130)
        self.assertEqual(stderr.getvalue(), b"diagnostic\n")
        self.assertEqual(link.connect.call_count, 1, "a stream must not relaunch per arrival")
        self.assertEqual(link.connect.call_args.args[0]["argv"], argv)
        watch.assert_called_once_with(stream.close, os.getppid())
        stream.close.assert_called_once()

    def test_mailbox_wait_success_reaches_the_caller_as_exit_zero(self):
        # A wait that a mail wakes exits 0; the mod treats
        # any code but 0 and 3 as an error and never push the mail. A final
        # frame with the code written out, and one from a daemon that
        # omitted the zero, both read as success.
        for daemon in (self.daemon(cli_exit_code=0), self.daemon(cli_exit_code=None)):
            daemon.write_endpoint(self.daemon_dir)
            stdout = io.BytesIO()
            code = self.launcher.proxy_cli(self.link(), ["mailbox", "wait", "--session-key", "k", "--format", "json"], stdout, io.BytesIO())
            self.assertEqual(code, 0, f"exit code with cli_exit_code={daemon.cli_exit_code}")
            self.assertEqual(json.loads(stdout.getvalue())["served_by"], "daemon")

    def test_mailbox_wait_errors_without_direct_execution(self):
        self.point_start_at(fail=True)
        stderr = io.BytesIO()
        argv = ["mailbox", "wait", "--session-key", "k"]
        self.assertEqual(self.launcher.proxy_cli(self.link(), argv, io.BytesIO(), stderr), 1)
        self.assertIn(b"dashboard daemon not reachable", stderr.getvalue())
        self.assertEqual(self.runtime_log(), [], "CLI failure must not invoke even a daemon starter")

    def test_proxy_mode_has_no_catch_all_executable_escape(self):
        self.assertEqual(self.launcher.proxy_mode(["serve", "--stdio"]), "mcp")
        self.assertEqual(self.launcher.proxy_mode(["serve", "--stdio", "--root", "project"]), "mcp")
        for argv in (["mailbox", "wait"], ["mailbox", "codex-stop-hook"], ["version"], ["tools"], ["call", "runtime.read", "{}"], ["unknown"], []):
            self.assertEqual(self.launcher.proxy_mode(argv), "cli")
        self.assertEqual(self.launcher.proxy_mode(["daemon-start"]), "lifecycle")
        self.assertFalse(hasattr(self.launcher, "ProcessStream"))
        self.assertFalse(hasattr(self.launcher, "proxy_disabled"))

    # --- parity with Go -----------------------------------------------------------

    def test_versions_compare_as_the_daemon_compares_them(self):
        cmp = self.launcher.compare_daemon_versions
        self.assertEqual(cmp("0.48.16", "0.48.16"), 0)
        self.assertEqual(cmp("0.48.16", "0.48.17"), -1)
        self.assertEqual(cmp("0.48.16-dev", "0.48.16"), 1)
        self.assertEqual(cmp("0.48.16", "0.48.16-dev"), -1)
        self.assertEqual(cmp("v0.49.0", "0.48.99"), 1)
        self.assertEqual(cmp("junk", "0.48.16"), -1)
        self.assertEqual(cmp("junk", "more junk"), 0)
        self.assertTrue(self.launcher.same_minor("0.48.16", "0.48.99-dev"))
        self.assertFalse(self.launcher.same_minor("0.48.16", "0.49.0"))
        self.assertFalse(self.launcher.same_minor("", "0.49.0"))

    def test_cache_root_and_staged_name_follow_the_go_rules(self):
        link_root = self.root / "link"
        try:
            os.symlink(self.cache, link_root)
        except OSError as exc:
            if getattr(exc, "winerror", None) != 1314:
                raise
        else:
            self.assertEqual(self.launcher.proxy_cache_root({"WS_CACHE_HOME": str(link_root)}), Path(os.path.realpath(self.cache)))
        self.assertEqual(self.launcher.proxy_cache_root({"WS_CACHE_HOME": str(self.root / "missing")}), self.root / "missing")
        self.assertEqual(self.launcher.proxy_cache_root({"HOME": "/nowhere"}).name, "ws@kang-sw-devenv")
        self.assertEqual(self.launcher.proxy_daemon_dir(self.env), Path(os.path.realpath(self.cache)) / "dashboard")
        digest = self.launcher.sha256_file(self.binary)
        self.assertEqual(self.launcher.staged_daemon_name(self.binary), f"ws-mcp-dashboard-{digest[:16]}.16-abcdef123456")
        self.assertEqual(self.launcher.staged_daemon_name(Path("ws-mcp-0.48.16-abc.EXE"), "a" * 64), "ws-mcp-dashboard-aaaaaaaaaaaaaaaa.exe")
        # filepath.Ext, not Path.suffix: a trailing dot is ".", a dot-file is
        # its whole name, and the directory never takes part.
        go_ext = self.launcher.go_ext
        self.assertEqual(go_ext("ws-mcp."), ".")
        self.assertEqual(go_ext(".bashrc"), ".bashrc")
        self.assertEqual(go_ext("noext"), "")
        self.assertEqual(go_ext(os.path.join("dir.d", "noext")), "")
        self.assertEqual(self.launcher.staged_daemon_name(Path("ws-mcp."), "b" * 64), "ws-mcp-dashboard-bbbbbbbbbbbbbbbb.")

    def test_ensure_healthy_keeps_lifecycle_budget_after_coordination(self):
        self.launcher.DAEMON_RETRY_SECONDS = 75.0
        for fails in (False, True):
            with self.subTest(starter_times_out=fails):
                now = [0.0]
                link = self.link(start_budget=90.0)
                probes = []
                def probe(timeout):
                    probes.append(timeout)
                    if len(probes) == 1:
                        now[0] += 60.0  # Most of the coordination window is spent.
                    if len(probes) <= 2:
                        return {"port": 1}, {"version": "0.48.15"}
                    self.assertGreater(timeout, 0.5, "confirmation needs its own fresh budget")
                    return {"port": 2}, {"version": "0.48.16"}
                def run(argv, **kwargs):
                    self.assertEqual(kwargs["timeout"], 1095.0)
                    if fails:
                        now[0] += kwargs["timeout"]
                        raise self.launcher.subprocess.TimeoutExpired(argv, kwargs["timeout"])
                    now[0] += 132.0  # Delayed drain plus startup exceeds retry window.
                    return self.launcher.subprocess.CompletedProcess(argv, 0, "", "")
                with mock.patch.object(self.launcher.time, "monotonic", side_effect=lambda: now[0]),                      mock.patch.object(link, "probe", side_effect=probe),                      mock.patch.object(self.launcher.subprocess, "run", side_effect=run):
                    if fails:
                        with self.assertRaises(self.launcher.DaemonUnavailable):
                            link.ensure_healthy()
                    else:
                        endpoint, health = link.ensure_healthy()
                        self.assertEqual(endpoint["port"], 2)
                        self.assertEqual(health["version"], "0.48.16")
                        self.assertEqual(now[0], 192.0)

    def test_the_default_start_wait_matches_the_go_constant(self):
        tool = Path(__file__).resolve().parents[2] / "agents-plugin-tool" / "internal" / "wsdashboard"
        daemon_src = (tool / "daemon.go").read_text(encoding="utf-8")
        ensure_src = (tool / "ensure.go").read_text(encoding="utf-8")

        lock = re.search(r"SuccessorLockWait = (\d+) \* time\.Second", daemon_src)
        extra = re.search(r"DefaultStartWait = SuccessorLockWait \+ (\d+)\*time\.Second", ensure_src)
        self.assertIsNotNone(lock, "SuccessorLockWait not found in daemon.go")
        self.assertIsNotNone(extra, "DefaultStartWait not found in ensure.go")
        self.assertRegex(ensure_src, r"const CutoverPhaseWait = SuccessorLockWait\b")
        self.assertEqual(self.launcher.DAEMON_CUTOVER_PHASE_WAIT, self.launcher.DAEMON_SUCCESSOR_LOCK_WAIT)
        self.assertEqual(self.launcher.DAEMON_SUCCESSOR_LOCK_WAIT, float(lock.group(1)))
        self.assertEqual(self.launcher.DAEMON_DEFAULT_START_WAIT, float(int(lock.group(1)) + int(extra.group(1))))

    def test_daemon_start_gets_the_launcher_interpreter_for_session_holders(self):
        daemon = self.daemon()
        self.point_start_at(daemon)
        before = dict(self.env)
        self.assertTrue(self.link().start_daemon())
        [entry] = self.daemon_start_entries()
        self.assertEqual(entry["holder_python"], sys.executable)
        self.assertEqual(entry["env_marker"], "from-launcher")
        self.assertEqual(self.env, before, "only the daemon-start environment carries the interpreter")

    def test_daemon_start_keeps_an_interpreter_already_chosen(self):
        daemon = self.daemon()
        self.point_start_at(daemon)
        self.env["WS_MCP_HOLDER_PYTHON"] = "/opt/chosen/python3"
        self.assertTrue(self.link().start_daemon())
        [entry] = self.daemon_start_entries()
        self.assertEqual(entry["holder_python"], "/opt/chosen/python3")

    def test_staging_writes_the_copy_once_and_leaves_other_entries_alone(self):
        # The other entry may be the running daemon's own executable, which
        # it respawns itself from on a LAN change; only the daemon that holds
        # the lock prunes the directory.
        bin_dir = self.daemon_dir / "bin"
        bin_dir.mkdir(parents=True)
        (bin_dir / "ws-mcp-dashboard-running").write_text("old", encoding="utf-8")
        with mock.patch.object(self.launcher.shutil, "copyfile", wraps=self.launcher.shutil.copyfile) as copy:
            staged = self.launcher.stage_daemon_binary(self.binary, bin_dir)
        temp = Path(copy.call_args.args[1])
        self.assertEqual(temp.parent, bin_dir)
        # Staging must fit wherever the short Windows metadata temp fits.
        self.assertLessEqual(len(temp.name), len(self.launcher.unique_runtime_temp_path(bin_dir, "metadata").name))
        self.assertEqual(staged.read_bytes(), self.binary.read_bytes())
        self.assertTrue(os.access(staged, os.X_OK))
        self.assertEqual(sorted(p.name for p in bin_dir.iterdir()), sorted([staged.name, staged.name + ".metadata.json", "ws-mcp-dashboard-running"]))
        self.assertEqual(self.launcher.read_runtime_metadata(staged)["binary_sha256"], self.launcher.sha256_file(self.binary))
        first = staged.stat().st_mtime_ns
        self.assertEqual(self.launcher.stage_daemon_binary(self.binary, bin_dir), staged)
        self.assertEqual(staged.stat().st_mtime_ns, first, "an up-to-date staged copy is left alone")


class ParentWatchTest(unittest.TestCase):
    """Direct watch_parent_exit tests verifying clean thread termination."""

    def setUp(self):
        self.launcher = load_launcher()

    def _run_parent_watch(self, api):
        ended = threading.Event()
        spawned = []
        real_thread = threading.Thread

        def track_thread(*args, **kwargs):
            thread = real_thread(*args, **kwargs)
            spawned.append(thread)
            return thread

        with mock.patch.object(self.launcher.os, "name", "nt"), \
             mock.patch.object(self.launcher.threading, "Thread", side_effect=track_thread), \
             mock.patch.dict(sys.modules, {"_winapi": api}):
            self.launcher.watch_parent_exit(ended.set)
            self.assertTrue(ended.wait(2), "already-dead parent left the wait attached")
        self.assertEqual([t.name for t in spawned], ["ws-mcp-launcher-parent-watch"])
        for thread in spawned:
            thread.join(2)
            self.assertFalse(thread.is_alive(), f"parent-watch thread remained alive: {thread.name}")

    def test_parent_watch_closes_an_already_exited_windows_parent(self):
        api = mock.Mock(WAIT_OBJECT_0=0, INFINITE=0xFFFFFFFF, SYNCHRONIZE=0x00100000)
        api.WaitForSingleObject.return_value = 0
        self._run_parent_watch(api)
        api.WaitForSingleObject.assert_called_once_with(api.OpenProcess.return_value, api.INFINITE)

    def test_parent_watch_closes_when_parent_disappeared_before_open(self):
        api = mock.Mock()
        gone = OSError("parent gone")
        gone.winerror = 87
        api.OpenProcess.side_effect = gone
        self._run_parent_watch(api)


if __name__ == "__main__":
    unittest.main()
