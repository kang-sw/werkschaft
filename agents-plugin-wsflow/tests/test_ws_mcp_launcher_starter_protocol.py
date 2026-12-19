"""Publisher ownership and the in-process startup protocol, with real children."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock

from launcher_test_support import load_launcher


class StarterProtocolTest(unittest.TestCase):
    def setUp(self):
        self.m = load_launcher()
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.source = self.root / "runtime.exe"
        self.source.write_bytes(b"verified build")
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.digest = self.m.sha256_file(self.source)

    def child(self, code):
        script = self.root / "child.py"
        script.write_text(code, encoding="utf-8")
        return [sys.executable, str(script)]

    def run_child(self, code, release=lambda: None, budget=10):
        env = dict(os.environ, HOME=str(self.root), WS_CACHE_HOME=str(self.root),
                   WS_DASHBOARD_EXPECTED_HASH=self.digest)
        result, child = self.m.run_daemon_starter(self.child(code), env, budget,
                                                 "windows" if os.name == "nt" else "linux", release)
        self.addCleanup(self.stop_child, child)
        return result, child

    @staticmethod
    def stop_child(child):
        if child.poll() is None:
            child.kill()
        child.wait(timeout=10)

    def test_identity_releases_before_outcome_and_serving_child_is_not_waited(self):
        released = self.root / "released"
        code = f"""
import os, time
from pathlib import Path
print("WS_EXECUTABLE_IDENTITY {self.digest}", flush=True)
while not Path({str(released)!r}).exists():
    time.sleep(.01)
print('{{"outcome":"started","port":1,"pid":2,"version":"0.55.6"}}', flush=True)
os.close(1)
os.close(2)
time.sleep(600)  # Deliberately alive until fixture cleanup kills this PID.
"""
        result, child = self.run_child(code, lambda: released.touch())
        self.assertEqual(result.returncode, 0)
        self.assertEqual(json.loads(result.stdout)["outcome"], "started")
        self.assertIsNone(child.poll())
        self.assertTrue(child.stdout.closed)
        self.assertTrue(child.stderr.closed)

    def test_old_starter_exit_and_failure_stderr_remain_observable(self):
        result, child = self.run_child('import sys\nprint("old output")\nprint("failure", file=sys.stderr)\nsys.exit(7)')
        self.assertEqual(result.returncode, 7)
        self.assertEqual(result.stdout, "old output\n")
        self.assertIn("failure", result.stderr)
        self.assertEqual(child.returncode, 7)

    def test_old_starter_outcome_is_accepted_without_identity(self):
        result, _ = self.run_child('print(\'{"outcome":"attached","port":1,"pid":2,"version":"0.54.0"}\')')
        self.assertEqual(result.returncode, 0)
        self.assertEqual(json.loads(result.stdout)["outcome"], "attached")

    def test_unavailable_outcome_fails_before_process_exit(self):
        guidance = ("dashboard: successor did not become ready and daemon-minor-floor is still below minor 0.56; "
                    "restart the original owner to complete normal durable consumption before retrying the upgrade")
        payload = json.dumps({"outcome": "unavailable", "port": 0, "pid": 0,
                              "version": "0.56.0", "error": guidance})
        released = []
        code = f"""
import threading
print({payload!r}, flush=True)
threading.Event().wait()  # Deliberately alive until fixture cleanup kills this PID.
"""
        result, child = self.run_child(code, lambda: released.append(True))
        self.assertEqual(result.returncode, 1)
        self.assertEqual(json.loads(result.stdout), json.loads(payload))
        self.assertIsNone(child.poll())
        self.assertTrue(child.stdout.closed)
        self.assertTrue(child.stderr.closed)
        self.assertTrue(released)

    def test_unavailable_outcome_with_zero_exit_still_fails(self):
        payload = json.dumps({"outcome": "unavailable", "port": 0, "pid": 0,
                              "version": "0.56.0", "error": "restart the original owner"})
        result, child = self.run_child(f"print({payload!r}, flush=True)")
        self.assertEqual(result.returncode, 1)
        self.assertEqual(child.wait(timeout=10), 0)

    def test_start_daemon_surfaces_unavailable_guidance_to_caller(self):
        guidance = ("dashboard: holder cutover recheck failed; restart the original owner to complete normal "
                    "durable consumption, then retry the upgrade")
        payload = json.dumps({"outcome": "unavailable", "port": 0, "pid": 0,
                              "version": "0.56.0", "error": guidance})
        code = f"""
import threading
print({payload!r}, flush=True)
threading.Event().wait()  # Deliberately alive until fixture cleanup kills this PID.
"""
        self.m.write_runtime_metadata(self.source, {"version": "0.56.0"})
        platform = "windows" if os.name == "nt" else "linux"
        env = {"HOME": str(self.root), "WS_CACHE_HOME": str(self.root)}
        link = self.m.DaemonLink(self.source, "0.56.0", platform, env, answer_budget=0.05, start_budget=5)
        real_starter = self.m.run_daemon_starter

        def starter(argv, child_env, budget, os_name, release):
            result, child = real_starter(self.child(code), child_env, budget, os_name, release)
            self.addCleanup(self.stop_child, child)
            return result, child

        with mock.patch.object(self.m, "run_daemon_starter", side_effect=starter), \
             mock.patch.object(self.m, "PublisherLock"), \
             mock.patch.object(link, "probe", return_value=(None, None)):
            with self.assertRaises(self.m.DaemonUnavailable) as err:
                link.ensure_healthy()
        self.assertIn(guidance, str(err.exception))
        self.assertEqual(link.start_returncode, 1)
        self.assertIn(guidance, link.start_error)

    def test_timeout_releases_lock_and_kills_only_its_child(self):
        released = []
        children = []
        popen = subprocess.Popen
        def spawn(*args, **kwargs):
            child = popen(*args, **kwargs)
            children.append(child)
            return child
        with mock.patch.object(self.m.subprocess, "Popen", side_effect=spawn):
            with self.assertRaises(subprocess.TimeoutExpired):
                self.run_child("import time\ntime.sleep(600)  # fixture blocked until timeout kills it", lambda: released.append(True), .15)
        self.assertTrue(released)
        self.assertIsNotNone(children[0].poll())
        self.assertTrue(children[0].stdout.closed)
        self.assertTrue(children[0].stderr.closed)

    def test_exit_before_identity_releases_lock(self):
        released = []
        result, _ = self.run_child("raise SystemExit(3)", lambda: released.append(True))
        self.assertEqual(result.returncode, 3)
        self.assertTrue(released)

    def test_identity_mismatch_fails_closed(self):
        with self.assertRaisesRegex(OSError, "identity mismatch"):
            self.run_child('print("WS_EXECUTABLE_IDENTITY wrong", flush=True)\nimport time\ntime.sleep(600)')

    def test_equal_canonical_does_not_publish(self):
        canonical = self.bin / "ws-mcp-dashboard.exe"
        canonical.write_bytes(self.source.read_bytes())
        with mock.patch.object(self.m.shutil, "copyfile", side_effect=AssertionError("published equal bytes")):
            self.assertEqual(self.m.select_canonical_binary(self.source, self.bin, self.digest, True), canonical)

    def test_missing_corrupt_and_absent_owner_publish_with_recognized_aside(self):
        canonical = self.bin / "ws-mcp-dashboard.exe"
        for previous in (None, b"", b"older build"):
            if previous is not None:
                canonical.write_bytes(previous)
            rename = os.rename
            calls = []
            def move(src, dst):
                calls.append((Path(src), Path(dst)))
                return rename(src, dst)
            with mock.patch.object(self.m.os, "rename", side_effect=move):
                self.assertEqual(self.m.select_canonical_binary(self.source, self.bin, self.digest, False), canonical)
            if previous is not None:
                self.assertRegex(calls[0][1].name, r"^ws-mcp-dashboard\.exe\.ws-mcp-dashboard\..+\.tmp\.old$")
            self.assertEqual(canonical.read_bytes(), self.source.read_bytes())
            canonical.unlink()

    def test_live_different_build_keeps_owner_and_executes_runtime(self):
        canonical = self.bin / "ws-mcp-dashboard.exe"
        canonical.write_bytes(b"live owner")
        with mock.patch.object(self.m.shutil, "copyfile", side_effect=AssertionError("loser published")):
            selected = self.m.select_canonical_binary(self.source, self.bin, self.digest, True)
        self.assertEqual(selected, self.source)
        self.assertEqual(canonical.read_bytes(), b"live owner")

    def test_failed_publish_restores_aside(self):
        canonical = self.bin / "ws-mcp-dashboard.exe"
        canonical.write_bytes(b"previous")
        rename = os.rename
        def move(src, dst):
            if Path(src).suffix == ".tmp":
                raise PermissionError("injected publish failure")
            return rename(src, dst)
        with mock.patch.object(self.m.os, "rename", side_effect=move):
            with self.assertRaises(PermissionError):
                self.m.select_canonical_binary(self.source, self.bin, self.digest, False)
        self.assertEqual(canonical.read_bytes(), b"previous")

    def test_start_selection_and_serve_environment(self):
        for platform in ("windows", "darwin", "linux"):
            for live in (False, True):
                with self.subTest(platform=platform, live=live), tempfile.TemporaryDirectory() as tmp:
                    root = Path(tmp)
                    binary = root / "runtime.exe"
                    binary.write_bytes(b"verified runtime")
                    self.m.write_runtime_metadata(binary, {"version": "0.55.7"})
                    link = self.m.DaemonLink(binary, "0.55.7", platform, {"WS_CACHE_HOME": str(root)})
                    bin_dir = link.daemon_dir / "bin"
                    bin_dir.mkdir(parents=True)
                    stable = bin_dir / ("ws-mcp-dashboard.exe" if platform == "windows" else "ws-mcp-dashboard")
                    if live:
                        stable.write_bytes(b"other live build" if platform == "windows" else binary.read_bytes())
                    child = mock.Mock(poll=lambda: 0)
                    with mock.patch.object(self.m, "PublisherLock") as lock, \
                         mock.patch.object(link, "probe", return_value=({}, {"version": "0.55.7"}) if live else (None, None)), \
                         mock.patch.object(self.m, "run_daemon_starter", return_value=(subprocess.CompletedProcess([], 0, "", ""), child)) as run:
                        self.assertTrue(link.start_daemon())
                    argv, env, _, _, _ = run.call_args.args
                    self.assertEqual(env["WS_MCP_DAEMON_START_SERVE"], "1")
                    self.assertEqual(env["WS_MCP_LAUNCHER_START_LOCK_HELD"], "1")
                    self.assertEqual(env["WS_DASHBOARD_EXPECTED_HASH"], self.m.sha256_file(binary))
                    twin = bin_dir / self.m.staged_daemon_name(binary)
                    self.assertTrue(twin.exists())
                    if platform == "windows":
                        self.assertEqual(Path(argv[0]), binary if live else stable)
                        self.assertNotEqual(Path(argv[0]), twin)
                        lock.return_value.close.assert_called()
                    elif platform == "darwin" and live:
                        self.assertEqual(Path(argv[0]), stable)
                    else:
                        self.assertEqual(Path(argv[0]), twin)

    def pipe_reader(self, data=b""):
        read_fd, write_fd = os.pipe()
        self.addCleanup(os.close, write_fd)
        reader = os.fdopen(read_fd, "rb", buffering=0)
        self.addCleanup(reader.close)
        if data:
            os.write(write_fd, data)
        return reader

    def test_exited_starter_with_inherited_writers_does_not_need_eof(self):
        # Keep both writers open as a descendant would, including a partial line.
        child = mock.Mock(stdout=self.pipe_reader(b"last line"), stderr=self.pipe_reader(b"failure"),
                          poll=lambda: 7, returncode=7)
        with mock.patch.object(self.m.subprocess, "Popen", return_value=child):
            result, _ = self.m.run_daemon_starter(["fixture"], {}, 10, "linux")
        self.assertEqual((result.returncode, result.stdout, result.stderr), (7, "last line", "failure"))
        self.assertTrue(child.stdout.closed)
        self.assertTrue(child.stderr.closed)

    def test_windows_breakaway_retry_and_posix_new_session_flags(self):
        for platform in ("windows", "linux"):
            child = mock.Mock(stdout=self.pipe_reader(), stderr=self.pipe_reader(), poll=lambda: 0, returncode=0)
            calls = []
            def spawn(argv, **kwargs):
                calls.append(kwargs.copy())
                if platform == "windows" and len(calls) == 1:
                    error = PermissionError("job denies breakaway")
                    error.winerror = 5
                    raise error
                return child
            with mock.patch.object(self.m.subprocess, "Popen", side_effect=spawn):
                result, _ = self.m.run_daemon_starter(["fixture"], {}, 10, platform)
            self.assertEqual(result.returncode, 0)
            if platform == "windows":
                self.assertEqual(calls[0]["creationflags"], 0x01000000 | 0x200 | 0x08000000)
                self.assertEqual(calls[1]["creationflags"], 0x200 | 0x08000000)
            else:
                self.assertTrue(calls[0]["start_new_session"])


    @unittest.skipUnless(os.name == "nt", "native Windows share-mode lock")
    def test_native_publisher_excludes_another_handle_and_releases_on_close(self):
        lock = self.m.PublisherLock(self.bin, time.monotonic() + 10)
        self.addCleanup(lock.close)
        with self.assertRaises(TimeoutError):
            self.m.PublisherLock(self.bin, time.monotonic() + .05)
        lock.close()
        other = self.m.PublisherLock(self.bin, time.monotonic() + 10)
        other.close()
        self.assertEqual((self.bin / "ws-mcp-dashboard.publish.lock").stat().st_size, 0)


if __name__ == "__main__":
    unittest.main()
