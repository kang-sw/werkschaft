"""Tests for scripts/dev.py seeding and mocked explicit lifecycle coordination."""
from contextlib import ExitStack
import http.server
import io
import json
import os
import sys
import tempfile
import threading
import traceback
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import dev  # noqa: E402

_real_detection = dev._needs_windows_out_of_job_launch

def setUpModule():
    global detection_patch
    detection_patch = mock.patch.object(dev, "_needs_windows_out_of_job_launch", return_value=False)
    detection_patch.start()

def tearDownModule():
    detection_patch.stop()


class DaemonStartDetachmentTest(unittest.TestCase):
    def test_daemon_start_passes_posix_detachment_to_popen(self):
        argv = ["staged", "daemon-start", "--replace", "--build-time", "123"]
        process = mock.MagicMock(args=argv, returncode=0)
        process.__enter__.return_value = process
        process.__exit__.return_value = False
        process.communicate.return_value = ('{"outcome":"started"}', "")
        process.poll.return_value = 0
        with mock.patch.object(dev.subprocess, "Popen", return_value=process) as popen:
            self.assertEqual(dev.run_daemon_start(None, Path("staged"), 123), {"outcome": "started"})
        if os.name == "posix":
            self.assertTrue(popen.call_args.kwargs["start_new_session"])
        else:
            self.assertNotIn("start_new_session", popen.call_args.kwargs)

    def test_daemon_start_omits_posix_detachment_on_windows(self):
        with mock.patch.object(dev.os, "name", "nt"):
            self.assertEqual(dev._daemon_start_process_kwargs(), {})


class OutputBufferingTest(unittest.TestCase):
    def test_redirected_streams_flush_lines_and_unsupported_streams_are_safe(self):
        stdout = io.TextIOWrapper(io.BytesIO(), encoding="utf-8", newline='\n')
        stderr = io.TextIOWrapper(io.BytesIO(), encoding="utf-8", newline='\n')
        self.addCleanup(stdout.close)
        self.addCleanup(stderr.close)

        self.assertFalse(stdout.isatty())
        self.assertFalse(stderr.isatty())
        dev.configure_line_buffering(stdout)
        dev.configure_line_buffering(stderr)
        stdout.write("build complete\n")
        stderr.write("health confirmed\n")
        self.assertEqual(stdout.buffer.getvalue(), b"build complete\n")
        self.assertEqual(stderr.buffer.getvalue(), b"health confirmed\n")

        # StringIO and similar caller-provided streams do not expose
        # reconfigure; configuring output must remain harmless for them.
        dev.configure_line_buffering(io.StringIO())


class SeedPackageTest(unittest.TestCase):
    def setUp(self):
        self.launcher = dev.load_launcher()
        self._tmp = tempfile.TemporaryDirectory(prefix="dev-seed-", dir=os.environ.get("DEV_TEST_TMP"))
        self.addCleanup(self._tmp.cleanup)
        self.root = Path(self._tmp.name).resolve()
        (self.root / "tool" / "cmd" / "ws-mcp").mkdir(parents=True)
        (self.root / "tool" / "cmd" / "ws-mcp" / "main.go").write_text("package main\n")
        self.go = self.root / "go.exe"
        self.go.write_text("")
        self.go.chmod(0o755)
        self.plugin = self.root / "pkg"
        self.plugin.mkdir()
        (self.plugin / "runtime.json").write_text(json.dumps({"plugin_version": "1.2.3"}))
        self.built = self.root / "built.exe"
        self.built.write_bytes(b"binary")
        self.launcher.write_runtime_metadata(self.built, {"version": "1.2.9-dev", "source_commit": "dev"})

    def test_checkout_launcher_contract_and_seeding_use_only_wsflow(self):
        package = dev.REPO / "agents-plugin-wsflow"
        self.assertEqual(dev.LAUNCHER, package / "bin/ws-mcp-launcher.py")
        self.assertEqual(dev.RUNTIME_CONTRACT, package / "runtime.json")
        self.assertEqual(dev.DAEMON_PACKAGE, package)
        self.assertEqual(Path(self.launcher.__file__), dev.LAUNCHER)
        with mock.patch.object(dev, "REPO", self.root), \
             mock.patch.object(dev, "seed_package", return_value="seeded") as seed, \
             mock.patch("builtins.print"):
            dev.seed_packages(self.launcher, self.built)
        seed.assert_called_once_with(self.launcher, self.root / "agents-plugin-wsflow", self.built)
        self.assertFalse((self.root / "agents-plugin").exists())

    def write_marker(self):
        (self.plugin / ".local-devenv-runtime").write_text(json.dumps({
            "schema_version": 1,
            "source_root": str(self.root),
            "tool_dir": str(self.root / "tool"),
            "go": str(self.go),
        }))

    def test_seed_makes_stamp_current(self):
        self.write_marker()
        result = dev.seed_package(self.launcher, self.plugin, self.built)
        self.assertTrue(result.startswith("seeded"), result)
        os_name = self.launcher.host_os()
        contract_path = self.plugin / "runtime.json"
        contract = self.launcher.read_runtime_contract(contract_path)
        runtime_dir = self.plugin / ".runtime" / f"{os_name}-{self.launcher.host_arch()}"
        binary = runtime_dir / self.launcher.runtime_binary_name(contract, contract_path, os_name)
        self.assertEqual(binary.read_bytes(), b"binary")
        self.assertEqual(self.launcher.read_runtime_metadata(binary), self.launcher.read_runtime_metadata(self.built))
        stamp = json.loads(self.launcher.compatibility_stamp_path(runtime_dir).read_text())
        self.assertEqual(stamp["accepted_runtime_version"], "1.2.9-dev")
        self.assertEqual(stamp["binary_sha256"], self.launcher.sha256_file(binary))
        fingerprint = self.launcher.local_devenv_source_fingerprint(self.plugin, os_name)
        self.assertTrue(self.launcher.compatibility_stamp_current(binary, contract, contract_path, runtime_dir, fingerprint))

    def test_dev_check_built_reads_metadata_without_ws_process_spawn(self):
        # Every process API, not only subprocess: the identity comes from metadata alone.
        os_spawns = {name: mock.DEFAULT for name in (
            "system", "popen", "posix_spawn", "posix_spawnp", "execv", "execve", "execvp", "execvpe",
            "spawnv", "spawnve", "spawnvp", "spawnvpe", "startfile") if hasattr(dev.os, name)}
        with mock.patch.object(dev, "RUNTIME_CONTRACT", self.plugin / "runtime.json"), \
             mock.patch.multiple(dev.subprocess, run=mock.DEFAULT, Popen=mock.DEFAULT, call=mock.DEFAULT,
                                 check_call=mock.DEFAULT, check_output=mock.DEFAULT) as processes, \
             mock.patch.multiple(dev.os, **os_spawns) as os_processes, \
             mock.patch("builtins.print") as output:
            dev.check_built(self.launcher, self.built)
        for spy in [*processes.values(), *os_processes.values()]:
            spy.assert_not_called()
        output.assert_any_call("built version: 1.2.9-dev")
        output.assert_any_call("launcher compatibility gate: accepted")

    def test_check_built_rejects_changed_content_without_probe(self):
        self.built.write_bytes(b"changed build")
        with mock.patch.object(dev.subprocess, "run") as run:
            with self.assertRaisesRegex(RuntimeError, "no valid hash-bound metadata"):
                dev.check_built(self.launcher, self.built)
            run.assert_not_called()

    def test_seed_refuses_metadata_free_or_incompatible_build(self):
        self.write_marker()
        self.launcher.runtime_metadata_path(self.built).unlink()
        self.assertIn("metadata missing", dev.seed_package(self.launcher, self.plugin, self.built))
        self.launcher.write_runtime_metadata(self.built, {"version": "1.3.0"})
        self.assertIn("incompatible", dev.seed_package(self.launcher, self.plugin, self.built))
        self.assertFalse((self.plugin / ".runtime").exists())

    def test_seed_same_content_repairs_missing_identity(self):
        self.write_marker()
        self.assertTrue(dev.seed_package(self.launcher, self.plugin, self.built).startswith("seeded"))
        binary = next((self.plugin / ".runtime").glob("*/*metadata.json"))
        binary.unlink()
        with mock.patch.object(dev.shutil, "copyfile") as copy:
            self.assertTrue(dev.seed_package(self.launcher, self.plugin, self.built).startswith("seeded"))
            copy.assert_not_called()
        self.assertTrue(binary.is_file())

    def test_local_build_generates_before_go_compilation(self):
        events = []
        launcher = mock.Mock()
        launcher.host_os.return_value = 'linux'
        launcher.generate_package_assets.side_effect = lambda tool: events.append('generate')
        launcher.source_runtime_metadata.return_value = {'version': '1.2.3'}
        launcher.local_devenv_build_env.return_value = {}
        def fake_build(argv, **kwargs):
            self.assertEqual(events, ['generate'])
            self.assertEqual(argv[1], 'build')
            events.append('build')
            return mock.Mock(returncode=0)
        with mock.patch.object(dev.shutil, 'which', return_value='fake-go'), \
             mock.patch.object(dev.subprocess, 'run', side_effect=fake_build):
            dev.build_local(launcher, self.root)
        self.assertEqual(events, ['generate', 'build'])
        launcher.generate_package_assets.assert_called_once_with(dev.TOOL_DIR)
        launcher.codesign_darwin_binary.assert_called_once()
        launcher.write_runtime_metadata.assert_called_once()

    def test_local_build_codesigns_after_go_build_and_before_metadata(self):
        events = []
        launcher = mock.Mock()
        launcher.host_os.return_value = "darwin"
        launcher.generate_package_assets.side_effect = lambda tool: events.append("generate")
        launcher.source_runtime_metadata.return_value = {"version": "1.2.3"}
        launcher.local_devenv_build_env.return_value = {"WS_CODESIGN_IDENTITY": "TestCert"}
        launcher.codesign_darwin_binary.side_effect = lambda out, os_name, env: events.append(("codesign", os_name, env["WS_CODESIGN_IDENTITY"]))
        launcher.write_runtime_metadata.side_effect = lambda out, identity: events.append("metadata")
        with mock.patch.object(dev.shutil, "which", return_value="fake-go"), \
             mock.patch.object(dev.subprocess, "run", side_effect=lambda argv, **kw: (events.append("build"), mock.Mock(returncode=0))[1]):
            dev.build_local(launcher, self.root)
        self.assertEqual(events, ["generate", "build", ("codesign", "darwin", "TestCert"), "metadata"])

        # Signing failure aborts build_local before metadata is written.
        launcher.write_runtime_metadata.reset_mock()
        launcher.codesign_darwin_binary.side_effect = RuntimeError("codesign failed: no identity")
        with mock.patch.object(dev.shutil, "which", return_value="fake-go"), \
             mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0)):
            with self.assertRaisesRegex(RuntimeError, "codesign failed"):
                dev.build_local(launcher, self.root)
        launcher.write_runtime_metadata.assert_not_called()

    def test_remote_build_fetches_identity_and_never_runs_ws_binary(self):
        def fake_run(argv, **kwargs):
            self.assertIn("--fetch", argv)
            self.assertIn(f"{dev.REMOTE_DIST}/{dev.binary_name(self.launcher)}.metadata.json={self.root.as_posix()}", argv)
            self.assertIn("scripts/write-runtime-metadata.py", argv[-1])
            self.assertLess(argv[-1].index('scripts/generate-package-assets.py'), argv[-1].index('go build'))
            out = self.root / dev.binary_name(self.launcher)
            out.write_bytes(b"cross-build")
            self.launcher.write_runtime_metadata(out, {"version": "1.2.9-dev"})
            return mock.Mock(returncode=0)

        with mock.patch.object(dev.subprocess, "run", side_effect=fake_run) as run:
            out = dev.build_remote(self.launcher, self.root)
        self.assertEqual(run.call_count, 1)
        self.assertEqual(self.launcher.read_runtime_metadata(out)["version"], "1.2.9-dev")

    def test_dev_builds_pass_wsdev_tag_and_shipped_launcher_stays_untagged(self):
        launcher = mock.Mock()
        launcher.host_os.return_value = "linux"
        launcher.source_runtime_metadata.return_value = {"version": "1.2.3"}
        launcher.local_devenv_build_env.return_value = {}
        with mock.patch.object(dev.shutil, "which", return_value="fake-go"), \
             mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0)) as run:
            out = dev.build_local(launcher, self.root)
        self.assertEqual(run.call_args.args[0],
                         ["fake-go", "build", "-trimpath", "-tags", "wsdev", "-o", str(out), "./cmd/ws-mcp"])

        def fake_remote(argv, **kwargs):
            out = self.root / dev.binary_name(self.launcher)
            out.write_bytes(b"cross-build")
            self.launcher.write_runtime_metadata(out, {"version": "1.2.9-dev"})
            return mock.Mock(returncode=0)

        with mock.patch.object(dev.subprocess, "run", side_effect=fake_remote) as run:
            dev.build_remote(self.launcher, self.root)
        remote_cmd = run.call_args.args[0][-1]
        self.assertIn(" go build -tags wsdev -o dist-x/", remote_cmd)
        self.assertEqual(remote_cmd.count("go build"), 1)
        # (7936): the downstream-shipped launcher's source build carries no dev tag.
        self.assertNotIn("wsdev", dev.LAUNCHER.read_text(encoding="utf-8"))

    def test_daemon_start_drops_only_job_owned_gotmpdir(self):
        dropped = (
            "/Users/u/.cache/ws/dashboard/exec-exits/gotmp/exec_a",
            "/x/exec-exits/gotmp",
            "C:\\Users\\u\\ws\\exec-exits\\gotmp\\exec_b",
            "C:/Users/u/ws/exec-exits/gotmp/exec_c",
            "/tmp/ws-gotmp-0123456789ab",
            "/tmp/ws-gotmp-0123456789ab/",
            "/tmp/ws-gotmp-0123456789ab/exec_d",
            "/tmp//ws-gotmp-0123456789ab/./exec_d",
            "/tmp/ws-gotmp-0123456789ab/a/../exec_d",
            "/x/exec-exits/other/../gotmp/exec_a",
            "C:\\Temp\\ws-gotmp-0123456789ab\\exec_e",
        )
        kept = (
            "/tmp/custom-gotmp",
            "/x/exec-exits/scripts/exec_a",
            "/x/exec-exits-old/gotmp/exec_a",
            "/x/gotmp/exec-exits/exec_a",
            "/x/my-exec-exits/gotmp",
            "/x/exec-exits/gotmp/exec_a/deeper",
            "/tmp/ws-gotmp-0123456789ab/exec_a/deeper",
            "/tmp/ws-gotmp-0123456789ab/..",
            "/tmp/ws-gotmp-0123456789a",
            "/tmp/ws-gotmp-0123456789abc",
            "/tmp/ws-gotmp-0123456789ag",
            "/tmp/my-ws-gotmp-0123456789ab",
        )
        for value, expect_drop in [*((v, True) for v in dropped), *((v, False) for v in kept)]:
            with self.subTest(value=value), \
                 mock.patch.dict(dev.os.environ, {"GOTMPDIR": value, "GOFLAGS": "-trimpath"}), \
                 mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0, stdout='{"outcome":"started"}', stderr="")) as run:
                dev.run_daemon_start(self.launcher, self.built, 123)
                self.assertEqual(dev.os.environ["GOTMPDIR"], value)
                env = run.call_args.kwargs["env"]
                self.assertEqual(env["GOFLAGS"], "-trimpath")
                if expect_drop:
                    self.assertNotIn("GOTMPDIR", env)
                else:
                    self.assertEqual(env["GOTMPDIR"], value)

    def test_daemon_start_drops_worker_identity(self):
        worker = {
            "WS_MCP_PI_TOKEN": "worker-exec",
            "WS_MCP_PI_ENDPOINT": "http://127.0.0.1:1",
            "WS_MCP_AGENT_SESSION_KEY": "synthetic",
            "WS_MCP_WORKER": "1",
        }
        with mock.patch.dict(dev.os.environ, {**worker, "GOFLAGS": "-trimpath"}), \
             mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0, stdout='{"outcome":"started"}', stderr="")) as run:
            dev.run_daemon_start(self.launcher, self.built, 123)
            self.assertEqual({name: dev.os.environ.get(name) for name in worker}, worker)
        env = run.call_args.kwargs["env"]
        self.assertEqual([name for name in worker if name in env], [])
        self.assertEqual(env["GOFLAGS"], "-trimpath")

    def test_daemon_start_gotmpdir_match_uses_normcase(self):
        # Windows normcase folds case and separators; simulate it on any host.
        import ntpath
        import posixpath
        values = (
            "C:\\Users\\U\\WS\\Exec-Exits\\GoTmp\\exec_d",
            "C:\\Temp\\WS-GOTMP-0123456789AB\\exec_e",
        )
        for value in values:
            for normcase, expect_drop in ((ntpath.normcase, True), (posixpath.normcase, False)):
                with self.subTest(value=value, expect_drop=expect_drop), \
                     mock.patch.dict(dev.os.environ, {"GOTMPDIR": value}), \
                     mock.patch.object(dev.os.path, "normcase", normcase), \
                     mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0, stdout='{"outcome":"started"}', stderr="")) as run:
                    dev.run_daemon_start(self.launcher, self.built, 123)
                    self.assertEqual(run.call_args.kwargs["env"].get("GOTMPDIR"), None if expect_drop else value)

    def test_explicit_daemon_start_is_still_the_lifecycle_exception(self):
        with mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0, stdout='{"outcome":"started"}', stderr="")) as run:
            self.assertEqual(dev.run_daemon_start(self.launcher, self.built, 123), {"outcome": "started"})
        self.assertEqual(run.call_args.args[0], [str(self.built), "daemon-start", "--replace", "--build-time", "123"])
        if os.name == "posix":
            self.assertTrue(run.call_args.kwargs["start_new_session"])
        else:
            self.assertNotIn("start_new_session", run.call_args.kwargs)

    def test_rerun_identical_or_changed_content_uses_only_daemon_start_for_the_drain(self):
        digest = self.launcher.sha256_file(self.built)
        for old_hash in (digest, "other-content"):
            with self.subTest(old_hash=old_hash), \
                 mock.patch.dict(os.environ, {"WS_CACHE_HOME": str(self.root / "cache"), "WS_CONFIG_HOME": str(self.root / "config")}), \
                 mock.patch.object(dev, "load_launcher", return_value=self.launcher), \
                 mock.patch.object(dev, "build", return_value=self.built), \
                 mock.patch.object(dev, "check_built"), \
                 mock.patch.object(dev, "seed_packages") as seed, \
                 mock.patch.object(self.launcher, "stage_daemon_binary", return_value=self.built) as stage, \
                 mock.patch.object(dev, "current_health", side_effect=[({"token": "fake"}, {"pid": 10, "content_hash": old_hash}), ({"token": "new"}, {"pid": 11, "content_hash": digest})]) as health, \
                 mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0, stdout='{"outcome":"replaced"}', stderr="")) as run, \
                 mock.patch("urllib.request.urlopen", side_effect=AssertionError("no separate HTTP shutdown")):
                self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 0)
                seed.assert_called_once()
                stage.assert_called_once()
                self.assertEqual(health.call_count, 2)
                run.assert_called_once()
                self.assertEqual(run.call_args.args[0][:3], [str(self.built), "daemon-start", "--replace"])
                self.assertIn("--build-time", run.call_args.args[0])

    def test_daemon_start_points_rsrc_root_at_checkout_package(self):
        # The daemon resolves the worker launcher as <dir(WS_RSRC_ROOT)>/bin/ws-mcp-launcher.py.
        marker = "WS_MCP_LAUNCHER_START_LOCK_HELD"
        stale = {"WS_RSRC_ROOT": "/stale/cache/rsrc", "WS_SKILLS_ROOT": "/stale/cache/skills", marker: "0"}
        with mock.patch.dict(dev.os.environ, stale),                 mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0, stdout='{"outcome":"started"}', stderr="")) as run:
            dev.run_daemon_start(self.launcher, self.built, 123)
            self.assertEqual(os.environ[marker], "0")
        self.assertEqual(run.call_args.kwargs["env"][marker], "1")
        env = run.call_args.kwargs["env"]
        self.assertEqual(env["WS_RSRC_ROOT"], str(dev.DAEMON_PACKAGE / "rsrc"))
        self.assertEqual(env["WS_SKILLS_ROOT"], str(dev.DAEMON_PACKAGE / "skills"))
        self.assertTrue((Path(env["WS_RSRC_ROOT"]).parent / "bin" / "ws-mcp-launcher.py").is_file())
        self.assertTrue(Path(env["WS_SKILLS_ROOT"]).is_dir())

    def test_daemon_start_suppresses_standalone_splash_without_leaking_env(self):
        marker = "WS_MCP_DAEMON_NO_SPLASH"
        with mock.patch.dict(dev.os.environ, {}, clear=False):
            dev.os.environ.pop(marker, None)
            with mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0, stdout='{"outcome":"started"}', stderr="")) as run:
                dev.run_daemon_start(self.launcher, self.built, 123)
            self.assertNotIn(marker, dev.os.environ)
        self.assertEqual(run.call_args.kwargs["env"][marker], "1")

        with mock.patch.dict(dev.os.environ, {marker: "0"}, clear=False):
            with mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0, stdout='{"outcome":"started"}', stderr="")) as run:
                dev.run_daemon_start(self.launcher, self.built, 123)
            self.assertEqual(dev.os.environ[marker], "0")
        self.assertEqual(run.call_args.kwargs["env"][marker], "1")

    def test_no_marker_untouched(self):
        result = dev.seed_package(self.launcher, self.plugin, self.built)
        self.assertEqual(result, "not local-devenv")
        self.assertFalse((self.plugin / ".runtime").exists())

    def test_locked_target_is_skipped(self):
        self.write_marker()
        with mock.patch.object(dev.os, "replace", side_effect=PermissionError("in use")):
            result = dev.seed_package(self.launcher, self.plugin, self.built)
        self.assertTrue(result.startswith("skipped"), result)
        runtime_dir = next((self.plugin / ".runtime").iterdir())
        self.assertEqual([p.name for p in runtime_dir.iterdir()], [])


class FastKillTest(unittest.TestCase):
    def setUp(self):
        self.launcher = mock.Mock()
        self.root = Path("daemon")
        self.before = {"pid": 42, "content_hash": "old", "build_time": 123}
        self.endpoint = {"pid": 42, "port": 1234}

    def test_endpoint_only_stale_pid_is_refused_without_capture_or_signal(self):
        with mock.patch.object(dev, "capture_daemon_process") as capture:
            with self.assertRaisesRegex(RuntimeError, "not confirmed"):
                dev.fast_kill_predecessor(self.launcher, self.root, None)
        capture.assert_not_called()

    def test_reused_pid_or_changed_endpoint_is_refused_and_reference_closed(self):
        for endpoint, health in (
            (self.endpoint, None),
            (self.endpoint, dict(self.before, build_time=124)),
            (self.endpoint, dict(self.before, content_hash="other")),
            (self.endpoint, dict(self.before, pid=43)),
            (dict(self.endpoint, pid=43), self.before),
            (None, None),
        ):
            with self.subTest(endpoint=endpoint, health=health):
                stop, close = mock.Mock(), mock.Mock()
                def capture(resources, pid):
                    resources.callback(close)
                    return stop
                with (
                    mock.patch.object(dev, "capture_daemon_process", side_effect=capture),
                    mock.patch.object(dev, "current_health", return_value=(endpoint, health)),
                ):
                    with self.assertRaisesRegex(RuntimeError, "identity changed"):
                        dev.fast_kill_predecessor(self.launcher, self.root, self.before)
                stop.assert_not_called()
                close.assert_called_once()

    def test_valid_daemon_is_rechecked_after_capture_then_stopped(self):
        events = []
        stop = mock.Mock(side_effect=lambda timeout: events.append("stop") or True)
        def capture(resources, pid):
            self.assertEqual(pid, 42)
            events.append("capture")
            resources.callback(events.append, "close")
            return stop
        def health(*args):
            events.append("health")
            return self.endpoint, self.before
        with (
            mock.patch.object(dev, "capture_daemon_process", side_effect=capture),
            mock.patch.object(dev, "current_health", side_effect=health),
        ):
            dev.fast_kill_predecessor(self.launcher, self.root, self.before)
        self.assertEqual(events, ["capture", "health", "stop", "close"])
        stop.assert_called_once_with(5.0)
        self.launcher.daemon_absence_proven.assert_called_once_with(self.root)

    def test_missing_safe_reference_is_refused(self):
        with (
            mock.patch.object(dev, "capture_daemon_process", return_value=None),
            mock.patch.object(dev, "current_health") as health,
        ):
            with self.assertRaisesRegex(RuntimeError, "no safe OS process reference"):
                dev.fast_kill_predecessor(self.launcher, self.root, self.before)
        health.assert_not_called()

    def test_windows_stop_uses_retained_handle(self):
        api = mock.Mock(WAIT_OBJECT_0=0)
        api.OpenProcess.return_value = 987
        api.WaitForSingleObject.side_effect = [258, 0]
        with (
            mock.patch.dict(sys.modules, {"_winapi": api}),
            mock.patch.object(dev.os, "name", "nt"), ExitStack() as resources,
        ):
            stop = dev.capture_daemon_process(resources, 42)
            self.assertTrue(stop(5))
            api.TerminateProcess.assert_called_once_with(987, 1)
            api.CloseHandle.assert_not_called()
        api.CloseHandle.assert_called_once_with(987)

    def test_linux_stop_uses_retained_pidfd(self):
        with (
            mock.patch.object(dev.os, "name", "posix"),
            mock.patch.object(dev.os, "pidfd_open", create=True, return_value=987) as opened,
            mock.patch.object(dev.os, "close") as close,
            mock.patch.object(dev.signal, "SIGKILL", 9, create=True),
            mock.patch.object(dev.signal, "pidfd_send_signal", create=True) as send,
            mock.patch.object(dev.select, "select", return_value=([987], [], [])),
            mock.patch.object(dev.os, "kill") as kill,
        ):
            with ExitStack() as resources:
                stop = dev.capture_daemon_process(resources, 42)
                self.assertTrue(stop(5))
                opened.assert_called_once_with(42)
                send.assert_called_once_with(987, 9)
                kill.assert_not_called()
                close.assert_not_called()
            close.assert_called_once_with(987)


class DevLifecycleTest(unittest.TestCase):
    """No executable fixtures, native PID queries, builds or live endpoints."""

    def setUp(self):
        self.launcher = dev.load_launcher()
        self.tmp = tempfile.TemporaryDirectory(prefix="dev-lifecycle-", dir=os.environ.get("DEV_TEST_TMP"))
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.binary = self.root / "candidate.bin"  # File IO and identity are mocked too.
        self.digest = "expected-content-hash"
        self.endpoint = {"port": 1, "pid": 12345}
        self.expected = {"version": "0.50.1-dev", "content_hash": self.digest, "pid": 12345}
        self.old = dict(self.expected, version="0.50.0-dev", content_hash="old-build", pid=54321)
        self.previous = {"executable": str(self.root / "previous.bin"), "version": self.old["version"],
                         "binary_sha256": self.old["content_hash"], "build_time": 123}
        self.now = 0.0
        self.health = self.old
        self.out, self.err = io.StringIO(), io.StringIO()
        self.stack = ExitStack()
        self.addCleanup(self.stack.close)
        patch = lambda *args, **kwargs: self.stack.enter_context(mock.patch(*args, **kwargs))
        self.stack.enter_context(mock.patch.dict(os.environ, {
            "WS_CACHE_HOME": str(self.root / "cache"), "WS_CONFIG_HOME": str(self.root / "config"),
        }))
        patch("dev.load_launcher", return_value=self.launcher)
        patch("dev.time.monotonic", side_effect=lambda: self.now)
        self.sleep = patch("dev.time.sleep", side_effect=self.advance)
        patch("sys.stdout", self.out)
        patch("sys.stderr", self.err)
        self.Lock = self.launcher.LauncherStartLock
        self.factory = self.stack.enter_context(mock.patch.object(self.launcher, "LauncherStartLock", side_effect=self.Lock))
        self.build = patch("dev.build", side_effect=self.fake_build)
        patch("dev.check_built")
        self.live = patch("dev.live_source_request", return_value={"active": False})
        self.seed = patch("dev.seed_packages")
        self.stack.enter_context(mock.patch.object(self.launcher, "sha256_file", return_value=self.digest))
        self.stage = self.stack.enter_context(mock.patch.object(self.launcher, "stage_daemon_binary", return_value=self.binary))
        self.record = self.stack.enter_context(mock.patch.object(self.launcher, "read_running_executable", return_value=self.previous))
        self.stack.enter_context(mock.patch.object(self.launcher, "read_daemon_endpoint", return_value=self.endpoint))
        self.rest = self.stack.enter_context(mock.patch.object(self.launcher, "daemon_health", side_effect=self.fake_health))
        self.stack.enter_context(mock.patch.object(self.launcher, "daemon_absence_proven", return_value=True))
        self.pid_alive = self.stack.enter_context(mock.patch.object(self.launcher, "endpoint_process_alive", return_value=None))
        for name in ("run", "Popen", "call", "check_call", "check_output"):
            spy = patch(f"subprocess.{name}", side_effect=AssertionError("unexpected executable spawn"))
            if name == "run":
                self.run = spy
        for name in ("kill", "system", "popen", "posix_spawn", "posix_spawnp", "execv", "execve", "execvp",
                     "execvpe", "spawnv", "spawnve", "spawnvp", "spawnvpe", "startfile"):
            if hasattr(os, name):
                patch(f"os.{name}", side_effect=AssertionError("no native PID/process API"))
        if os.name == "nt":
            patch("_winapi.OpenProcess", side_effect=AssertionError("no native PID query"))
        patch("http.client.HTTPConnection", side_effect=AssertionError("no live HTTP"))
        patch("urllib.request.urlopen", side_effect=AssertionError("no live HTTP"))
        self.run.side_effect = self.successful_start
        self.daemon_dir = self.launcher.proxy_daemon_dir(dict(os.environ))

    def test_fast_kill_stale_endpoint_refuses_before_start_with_zero_window(self):
        self.health = None
        with mock.patch.object(dev, "capture_daemon_process") as capture:
            with self.assertRaisesRegex(RuntimeError, "not confirmed"):
                dev.rerun_daemon(local=True, health_window=0, fast_kill=True)
        capture.assert_not_called()
        self.run.assert_not_called()
        self.seed.assert_not_called()
        self.assert_gate_released()

    def test_fast_kill_valid_predecessor_with_zero_window(self):
        self.old["build_time"] = 123
        self.endpoint["pid"] = self.old["pid"]
        stop = mock.Mock(return_value=True)
        with mock.patch.object(dev, "capture_daemon_process", return_value=stop) as capture:
            self.assertEqual(dev.rerun_daemon(local=True, health_window=0, fast_kill=True), 0)
        self.assertEqual(capture.call_args.args[1], self.old["pid"])
        stop.assert_called_once_with(5.0)
        self.run.assert_called_once()
        self.assert_gate_released()

    def test_live_source_restored_after_confirmation(self):
        events = []
        def request(action, path=None):
            events.append(action)
            return {"active": True, "path": str(self.root)} if action == "status" else {"generation": 7}
        self.live.side_effect = request
        def start(*args, **kwargs):
            events.append("start")
            return self.successful_start(*args, **kwargs)
        self.run.side_effect = start
        def health(*args, **kwargs):
            events.append("health")
            return self.fake_health(*args, **kwargs)
        self.rest.side_effect = health
        with mock.patch.object(dev.Path, "is_dir", return_value=True):
            self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 0)
        self.assertEqual(events, ["health", "status", "start", "health", "swap"])
        self.live.assert_called_with("swap", self.root)
        self.assertIn(f"live-source restored: {self.root} (generation=7)", self.out.getvalue())

    def test_embedded_skips_live_source(self):
        self.assertEqual(dev.main(["rerun", "daemon", "--local", "--health-window", "0", "--embedded"]), 0)
        self.live.assert_not_called()

    def test_live_source_probe_failure_is_nonfatal(self):
        self.live.side_effect = RuntimeError("no running daemon endpoint")
        self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 0)
        self.run.assert_called_once()
        self.assertEqual(self.live.call_count, 1)

    def test_live_source_missing_path_is_nonfatal(self):
        self.live.return_value = {"active": True, "path": str(self.root)}
        real_is_dir = dev.Path.is_dir
        with mock.patch.object(dev.Path, "is_dir", autospec=True,
                               side_effect=lambda path: False if path == self.root else real_is_dir(path)):
            self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 0)
        self.assertEqual(self.live.call_count, 1)
        self.assertIn(f"warning: live-source restore skipped (path missing): {self.root}; running on embedded assets", self.err.getvalue())

    def test_live_source_swap_failure_is_nonfatal(self):
        self.live.side_effect = [{"active": True, "path": str(self.root)}, RuntimeError("HTTP 403: denied")]
        with mock.patch.object(dev.Path, "is_dir", return_value=True):
            self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 0)
        self.assertIn("warning: live-source restore failed (HTTP 403: denied); running on embedded assets", self.err.getvalue())

    def test_inactive_live_source_is_not_restored(self):
        self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 0)
        self.live.assert_called_once_with("status")

    def advance(self, seconds):
        self.assertGreater(seconds, 0)
        self.now += seconds

    def fake_build(self, *args):
        self.factory.assert_not_called()  # Builds finish before the gate/deadline.
        return self.binary

    def fake_health(self, port, timeout):
        self.assertEqual(port, 1)
        self.assertGreater(timeout, 0)
        self.assertLessEqual(timeout, 3)
        self.assert_gate_held()
        return self.health

    def result(self, code=0, stdout='{"outcome":"replaced"}', stderr=""):
        return mock.Mock(returncode=code, stdout=stdout, stderr=stderr)

    def successful_start(self, *args, **kwargs):
        self.assert_gate_held()
        self.assertEqual(kwargs["env"]["WS_MCP_LAUNCHER_START_LOCK_HELD"], "1")
        self.health = dict(self.expected, build_time=int(args[0][-1]))
        return self.result()

    def assert_gate_held(self):
        contender = self.Lock(self.daemon_dir)
        try:
            self.assertFalse(contender.acquire())
        finally:
            contender.close()

    def assert_gate_released(self):
        contender = self.Lock(self.daemon_dir)
        try:
            self.assertTrue(contender.acquire())
        finally:
            contender.close()
        self.assertFalse((self.daemon_dir / "dashboard.lock").exists())
        self.assertFalse((self.daemon_dir / "endpoint.json").exists())

    def test_explicit_replace_build_outside_gate_and_one_starter(self):
        self.assertEqual(dev.rerun_daemon(local=False, health_window=0), 0)
        self.run.assert_called_once()
        self.assertEqual(self.run.call_args.args[0][:3], [str(self.binary), "daemon-start", "--replace"])
        self.assertIn("--build-time", self.run.call_args.args[0])
        self.assertEqual(self.run.call_args.kwargs["timeout"], dev.START_TIMEOUT_SECONDS)
        env = self.run.call_args.kwargs["env"]
        self.assertEqual(env["WS_RSRC_ROOT"], str(dev.DAEMON_PACKAGE / "rsrc"))
        self.assertEqual(env["WS_SKILLS_ROOT"], str(dev.DAEMON_PACKAGE / "skills"))
        self.seed.assert_called_once()
        self.assertEqual(self.rest.call_count, 2)
        self.record.assert_not_called()
        self.assertEqual(self.now, 0)
        self.assert_gate_released()

    def test_default_window_confirms_through_five_minutes_before_seeding(self):
        with mock.patch.object(dev, "capture_daemon_process") as capture:
            self.seed.side_effect = lambda *args: self.assertEqual(self.now, 300)
            self.assertEqual(dev.rerun_daemon(local=False), 0)
        self.assertEqual(self.rest.call_count, 17)
        self.assertEqual(capture.call_args.args[1], self.expected["pid"])
        capture.return_value.assert_not_called()
        self.seed.assert_called_once()
        self.assertIn(self.expected["version"], self.out.getvalue())
        self.assert_gate_released()

    def test_wedged_replacement_is_stopped_and_previous_build_confirmed(self):
        def health(port, timeout):
            if self.now >= 20 and self.run.call_count == 1:
                raise self.launcher.DaemonHung("wedged")
            return self.fake_health(port, timeout)

        def start(argv, **kwargs):
            if argv[0] == self.previous["executable"]:
                self.assertEqual(argv[-1], "123")
                self.health = self.old
                return self.result()
            return self.successful_start(argv, **kwargs)

        self.rest.side_effect = health
        self.run.side_effect = start
        with mock.patch.object(dev, "capture_daemon_process") as capture, \
             mock.patch.object(self.launcher, "daemon_absence_proven", side_effect=[False, True]):
            self.assertEqual(dev.rerun_daemon(local=True, health_window=40), 1)
        capture.return_value.assert_called_once_with(15)
        self.assertEqual(self.run.call_count, 2)
        self.seed.assert_not_called()
        self.assertIn(self.binary.name, self.err.getvalue())
        for call in self.run.call_args_list:
            self.assertEqual(call.kwargs["env"]["WS_MCP_LAUNCHER_START_LOCK_HELD"], "1")
            self.assertGreater(call.kwargs["timeout"], 0)
            self.assertLessEqual(call.kwargs["timeout"], dev.START_TIMEOUT_SECONDS)
        self.assertIn(f"restored version={self.old['version']}", self.err.getvalue())
        self.assert_gate_released()

    def test_no_rollback_target_leaves_the_running_daemon_alone(self):
        self.record.side_effect = FileNotFoundError("record absent")
        self.assertEqual(dev.main(["rerun", "daemon"]), 1)
        self.assertIn("rollback target missing", self.err.getvalue())
        self.stage.assert_not_called()
        self.run.assert_not_called()
        self.assert_gate_released()

    def test_failed_window_with_unidentified_process_requires_manual_action(self):
        self.rest.side_effect = lambda port, timeout: self.fake_health(port, timeout) if self.now == 0 else None
        with mock.patch.object(dev, "capture_daemon_process", return_value=None), \
             mock.patch.object(self.launcher, "daemon_absence_proven", return_value=False):
            self.assertEqual(dev.rerun_daemon(local=True, health_window=20), 1)
        self.assertIn("replacement process could not be identified safely", self.err.getvalue())
        self.assertIn("manual action is needed", self.err.getvalue())
        self.run.assert_called_once()
        self.assert_gate_released()

    def test_failed_window_with_lock_still_held_requires_manual_action(self):
        self.rest.side_effect = lambda port, timeout: self.fake_health(port, timeout) if self.now == 0 else None
        with mock.patch.object(dev, "capture_daemon_process", return_value=mock.Mock(return_value=True)), \
             mock.patch.object(self.launcher, "daemon_absence_proven", return_value=False):
            self.assertEqual(dev.rerun_daemon(local=True, health_window=20), 1)
        self.assertEqual(self.now, 35)
        self.assertIn("dashboard lock did not release", self.err.getvalue())
        self.assertIn("manual action is needed", self.err.getvalue())
        self.run.assert_called_once()
        self.assert_gate_released()

    def test_initial_wedge_uses_starter_pid_only_with_matching_running_record(self):
        def start(argv, **kwargs):
            if argv[0] == self.previous["executable"]:
                self.health = self.old
                return self.result()
            self.record.return_value = dict(self.previous, binary_sha256=self.digest, build_time=int(argv[-1]))
            return self.result(1, '{"outcome":"unavailable","pid":12345}')

        self.rest.side_effect = [self.old, self.launcher.DaemonHung("wedged"), self.old]
        self.run.side_effect = start
        with mock.patch.object(dev, "capture_daemon_process", return_value=mock.Mock(return_value=True)) as capture, \
             mock.patch.object(self.launcher, "daemon_absence_proven", return_value=True):
            self.assertEqual(dev.rerun_daemon(local=True), 1)
        self.assertEqual(capture.call_args.args[1], self.expected["pid"])
        capture.return_value.assert_called_once_with(15)
        self.assertEqual(self.run.call_count, 2)
        self.assertIn("restored version=", self.err.getvalue())
        self.assert_gate_released()

    def test_failed_window_with_process_that_does_not_stop_requires_manual_action(self):
        self.rest.side_effect = lambda port, timeout: self.fake_health(port, timeout) if self.now == 0 else None
        with mock.patch.object(dev, "capture_daemon_process", return_value=mock.Mock(return_value=False)):
            self.assertEqual(dev.rerun_daemon(local=True, health_window=20), 1)
        self.assertIn("replacement process did not exit", self.err.getvalue())
        self.assertIn("manual action is needed", self.err.getvalue())
        self.run.assert_called_once()
        self.assert_gate_released()

    def test_unavailable_recovers_only_expected_hash_and_keeps_diagnostic(self):
        def start(*args, **kwargs):
            self.assert_gate_held()
            self.advance(12)
            return self.result(1, 'notice\n{"outcome":"unavailable","pid":0}', "successor not yet ready")
        self.run.side_effect = start
        self.rest.side_effect = lambda port, timeout: self.fake_health(port, timeout) if self.now < 14 else self.expected_while_held()
        self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 0)
        self.assertGreaterEqual(self.now, 14)
        self.assertLessEqual(self.now, 12 + dev.RECOVERY_SETTLE_SECONDS)
        self.run.assert_called_once()
        self.assertIn('daemon-start exited 1: notice\n{"outcome":"unavailable","pid":0}', self.out.getvalue())
        self.assertIn("successor not yet ready", self.out.getvalue())
        self.assertIn("expected build confirmed over REST", self.out.getvalue())
        self.assert_gate_released()

    def expected_while_held(self):
        self.assert_gate_held()
        return self.expected

    def test_unavailable_old_hash_no_health_and_pid_only_fail_after_brief_reconciliation(self):
        for health in (self.old, None, {"pid": 12345}):
            with self.subTest(health=health):
                self.now = 0
                self.health = health
                self.run.reset_mock()
                self.run.side_effect = lambda *a, **kw: self.result(1, '{"outcome":"unavailable"}', "original diagnostic")
                self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 1)
                self.assertEqual(self.now, dev.RECOVERY_SETTLE_SECONDS)
                self.run.assert_called_once()
                self.assertIn("lifecycle deadline", self.err.getvalue())
                self.assertIn("original diagnostic", self.out.getvalue())
                self.assert_gate_released()
                self.factory.reset_mock()

    def test_malformed_or_other_failure_never_reconciles_even_if_expected_build_answers(self):
        cases = ((1, "not-json"), (1, "[]"), (1, "null"), (1, "{}"), (1, '{"outcome":1}'),
                 (1, '{"outcome":"unavailable"}\ntrailing junk'), (1, '{"outcome":"replaced"}'),
                 (2, '{"outcome":"unavailable"}'), (-1, '{"outcome":"unavailable"}'), (0, "not-json"))
        for code, stdout in cases:
            with self.subTest(code=code, stdout=stdout):
                self.run.reset_mock()
                self.rest.reset_mock()
                def start(*args, **kwargs):
                    self.health = self.expected
                    return self.result(code, stdout, "preserved failure")
                self.run.side_effect = start
                with self.assertRaisesRegex(RuntimeError, "daemon-start") as error:
                    dev.rerun_daemon(local=True, health_window=0)
                self.assertIn(stdout, str(error.exception))
                self.assertEqual(self.rest.call_count, 1)  # Only the pre-start observation.
                self.run.assert_called_once()
                self.assert_gate_released()
                self.factory.reset_mock()

    def test_starter_timeout_or_exception_releases_gate_without_retry(self):
        for error in (dev.subprocess.TimeoutExpired("mock starter", dev.START_TIMEOUT_SECONDS), OSError("starter failed")):
            with self.subTest(error=error):
                self.run.reset_mock()
                self.run.side_effect = error
                with self.assertRaises(type(error)):
                    dev.rerun_daemon(local=True, health_window=0)
                self.run.assert_called_once()
                self.assert_gate_released()
                self.factory.reset_mock()

    def test_hung_before_or_after_start_is_not_absence_or_recovery(self):
        for before_start in (True, False):
            with self.subTest(before_start=before_start):
                self.run.reset_mock()
                self.rest.side_effect = [self.launcher.DaemonHung("wedged")] if before_start else [self.old, self.launcher.DaemonHung("wedged")]
                with self.assertRaisesRegex(RuntimeError, "running daemon is wedged"):
                    dev.rerun_daemon(local=True, health_window=0)
                self.assertEqual(self.run.call_count, 0 if before_start else 1)
                self.assert_gate_released()
                self.factory.reset_mock()

    def test_gate_contention_times_out_without_any_starter(self):
        owner = self.Lock(self.daemon_dir)
        self.assertTrue(owner.acquire())
        try:
            with self.assertRaisesRegex(RuntimeError, "deadline expired waiting.*starter lock"):
                dev.rerun_daemon(local=True, health_window=0)
            self.assertEqual(self.now, dev.START_TIMEOUT_SECONDS)
            self.run.assert_not_called()
            self.rest.assert_not_called()
            self.assert_gate_held()  # A loser must not release the owner's lock.
        finally:
            owner.close()
        self.assert_gate_released()

    def test_contention_and_unavailable_confirmation_share_one_deadline(self):
        owner = self.Lock(self.daemon_dir)
        self.assertTrue(owner.acquire())
        def sleep(seconds):
            self.advance(seconds)
            if self.now >= 5 and owner.fd is not None:
                owner.close()
                owner.fd = None
        def start(*args, **kwargs):
            self.assertLessEqual(kwargs["timeout"], dev.START_TIMEOUT_SECONDS - 5)
            self.advance(dev.START_TIMEOUT_SECONDS - 10)
            return self.result(1, '{"outcome":"unavailable"}')
        self.sleep.side_effect = sleep
        self.run.side_effect = start
        try:
            self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 1)
            self.assertEqual(self.now, dev.START_TIMEOUT_SECONDS)  # Not 185 (lock) or 355 (new post-start budget).
            self.run.assert_called_once()
        finally:
            if owner.fd is not None:
                owner.close()
        self.assert_gate_released()

    def test_expired_starter_budget_cannot_accept_even_expected_health(self):
        def start(*args, **kwargs):
            self.health = self.expected
            self.advance(kwargs["timeout"])
            return self.result(1, '{"outcome":"unavailable"}')
        self.run.side_effect = start
        self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 1)
        self.assertEqual(self.now, dev.START_TIMEOUT_SECONDS)
        self.assertEqual(self.rest.call_count, 1)
        self.run.assert_called_once()
        self.assert_gate_released()

    def test_health_returning_at_deadline_is_not_late_success(self):
        def health(port, timeout):
            self.fake_health(port, timeout)
            if self.run.called:
                self.advance(dev.START_TIMEOUT_SECONDS - self.now)
                return self.expected
            return self.old
        self.rest.side_effect = health
        self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 1)
        self.assertEqual(self.now, dev.START_TIMEOUT_SECONDS)
        self.run.assert_called_once()
        self.assert_gate_released()

    def test_slow_pre_start_health_cannot_reset_deadline_or_invoke_starter(self):
        def health(port, timeout):
            self.advance(dev.START_TIMEOUT_SECONDS)
            return self.old
        self.rest.side_effect = health
        with self.assertRaisesRegex(RuntimeError, "deadline expired before daemon-start"):
            dev.rerun_daemon(local=True, health_window=0)
        self.run.assert_not_called()
        self.assert_gate_released()

    def test_dev_held_gate_blocks_mcp_past_full_grace_until_successor_publication(self):
        self.launcher.DAEMON_SWAP_GRACE_SECONDS = 20  # Production grace, not shortened.
        self.launcher.DAEMON_RETRY_SECONDS = 75
        link = self.launcher.DaemonLink(self.binary, "0.50.1", "windows", dict(os.environ))
        observed = []
        def probe(timeout):
            self.assert_gate_held()
            observed.append(self.now)
            if self.now >= 25:
                self.health = self.expected
                return self.endpoint, self.expected
            return None, None
        def start(*args, **kwargs):
            with mock.patch.object(link, "probe", side_effect=probe), \
                 mock.patch.object(link, "start_daemon", side_effect=AssertionError("no contender starter")) as extra:
                self.assertEqual(link.ensure_healthy(grace=20), (self.endpoint, self.expected))
                extra.assert_not_called()
            self.assert_gate_held()  # Dev still owns it at publication and report parsing.
            return self.result(1, '{"outcome":"unavailable"}')
        self.run.side_effect = start
        self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 0)
        self.assertTrue(any(20 < seen < 25 for seen in observed))
        self.assertGreaterEqual(self.now, 25)
        self.run.assert_called_once()
        self.stage.assert_called_once()  # Dev staging only, no contender staging.
        self.assert_gate_released()

    def test_start_timeout_budgets_cover_all_go_and_launcher_mirrors(self):
        import re

        def seconds(pattern, source):
            match = re.search(pattern, source)
            self.assertIsNotNone(match, f"timeout operand not found: {pattern}")
            return int(match.group(1))

        dashboard = dev.REPO / "agents-plugin-tool/internal/wsdashboard"
        ensure = (dashboard / "ensure.go").read_text(encoding="utf-8")
        lock = seconds(r"SuccessorLockWait = (\d+) \* time\.Second",
                       (dashboard / "daemon.go").read_text(encoding="utf-8"))
        extra = seconds(r"DefaultStartWait = SuccessorLockWait \+ (\d+)\*time\.Second", ensure)
        self.assertRegex(ensure, r"const CutoverPhaseWait = SuccessorLockWait\b")
        self.assertEqual(lock, 180)
        cutover = lock
        start = lock + extra
        self.assertEqual(self.launcher.DAEMON_SUCCESSOR_LOCK_WAIT, lock)
        self.assertEqual(self.launcher.DAEMON_CUTOVER_PHASE_WAIT, cutover)
        self.assertEqual(self.launcher.DAEMON_DEFAULT_START_WAIT, start)
        go_budget = start + 2 * (lock + cutover + start)
        self.assertEqual(go_budget, 1305)
        self.assertEqual(dev.MIN_DAEMON_START_TIMEOUT_SECONDS, go_budget + 15)
        self.assertEqual(dev.START_TIMEOUT_SECONDS, go_budget + 30)

        desktop = (dev.REPO / "agents-plugin-tool/desktop/electron/daemon-launch.cjs").read_text(encoding="utf-8")
        desktop_lock = seconds(r"const SUCCESSOR_LOCK_WAIT_MS = (\d+) \* 1000;", desktop)
        desktop_cutover = seconds(r"const CUTOVER_PHASE_WAIT_MS = (\d+) \* 1000;", desktop)
        desktop_wait = seconds(r"const START_WAIT_MS = (\d+) \* 1000;", desktop)
        desktop_extra = seconds(r"const DEFAULT_START_WAIT_MS = SUCCESSOR_LOCK_WAIT_MS \+ (\d+) \* 1000;", desktop)
        self.assertEqual(desktop_lock, lock)
        self.assertEqual(desktop_cutover, cutover)
        self.assertEqual(desktop_extra, extra)
        self.assertEqual(desktop_wait, seconds(r"'--start-wait', '(\d+)s'", desktop))
        self.assertEqual(desktop_wait, 90)
        self.assertRegex(desktop, r"const GO_OBSERVER_BUDGET_MS = DEFAULT_START_WAIT_MS \+\s*"
                                  r"2 \* \(SUCCESSOR_LOCK_WAIT_MS \+ CUTOVER_PHASE_WAIT_MS \+ START_WAIT_MS\);")
        grace = seconds(r"const STARTER_TIMEOUT_MS = GO_OBSERVER_BUDGET_MS \+ (\d+) \* 1000;", desktop)
        self.assertEqual(grace, 5)
        desktop_budget = desktop_lock + desktop_extra + 2 * (desktop_lock + desktop_cutover + desktop_wait)
        self.assertEqual(desktop_budget, 1095)
        self.assertEqual(desktop_budget + grace, 1100)

    def test_unavailable_diagnoses_captured_predecessor_without_signalling(self):
        self.pid_alive.return_value = True
        def start(*args, **kwargs):
            # The endpoint is now the candidate: diagnostics must retain the
            # PID observed before invoking --replace, not read this PID back.
            self.health = None
            return self.result(1, '{"outcome":"unavailable","pid":12345}')
        self.run.side_effect = start
        with mock.patch.object(self.launcher, "daemon_absence_proven", return_value=False):
            with mock.patch.object(dev, "capture_daemon_process") as capture:
                self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 1)
        # Neither diagnostics nor failure reconciliation signals a process.
        self.assertEqual(self.now, dev.RECOVERY_SETTLE_SECONDS)
        self.pid_alive.assert_called_once_with({"pid": self.old["pid"]})
        self.assertIn("predecessor PID 54321: still alive", self.err.getvalue())
        self.assertIn("dashboard lock: held or unqueryable", self.err.getvalue())
        capture.assert_not_called()
        self.run.assert_called_once()
        self.seed.assert_not_called()
        self.assert_gate_released()

    def test_unavailable_without_predecessor_health_uses_endpoint_pid(self):
        self.health = None
        self.pid_alive.return_value = False
        self.run.side_effect = lambda *a, **kw: self.result(1, '{"outcome":"unavailable"}')
        with mock.patch.object(self.launcher, "daemon_absence_proven", return_value=True):
            self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 1)
        self.pid_alive.assert_called_once_with({"pid": self.endpoint["pid"]})
        self.assertIn("predecessor PID 12345: exited", self.err.getvalue())
        self.assertIn("dashboard lock: free", self.err.getvalue())
        self.assertEqual(self.now, dev.RECOVERY_SETTLE_SECONDS)
        self.run.assert_called_once()
        self.assert_gate_released()

    def test_staged_reuses_existing_binary_without_building_or_staging(self):
        self.binary.write_bytes(b"staged-binary")
        with mock.patch.object(dev, "check_built") as check, \
             mock.patch.object(dev, "capture_daemon_process") as capture:
            self.seed.side_effect = lambda *args: self.assertEqual(self.now, 300)
            self.assertEqual(dev.main(["rerun", "daemon", "--staged", str(self.binary)]), 0)
        self.build.assert_not_called()
        self.stage.assert_not_called()
        check.assert_called_once_with(self.launcher, self.binary)
        self.record.assert_called_once()
        self.run.assert_called_once()
        self.assertEqual(self.run.call_args.args[0][:3], [str(self.binary), "daemon-start", "--replace"])
        self.assertEqual(capture.call_args.args[1], self.expected["pid"])
        self.seed.assert_called_once_with(self.launcher, self.binary)
        self.assert_gate_released()

    def test_staged_failed_window_rolls_back_to_previous(self):
        self.binary.write_bytes(b"staged-binary")
        def health(port, timeout):
            if self.now >= 20 and self.run.call_count == 1:
                raise self.launcher.DaemonHung("wedged")
            return self.fake_health(port, timeout)

        def start(argv, **kwargs):
            if argv[0] == self.previous["executable"]:
                self.health = self.old
                return self.result()
            return self.successful_start(argv, **kwargs)

        self.rest.side_effect = health
        self.run.side_effect = start
        with mock.patch.object(dev, "capture_daemon_process") as capture, \
             mock.patch.object(self.launcher, "daemon_absence_proven", side_effect=[False, True]):
            self.assertEqual(dev.main(["rerun", "daemon", "--staged", str(self.binary), "--health-window", "40"]), 1)
        self.build.assert_not_called()
        self.stage.assert_not_called()
        capture.return_value.assert_called_once_with(15)
        self.assertEqual(self.run.call_count, 2)
        self.seed.assert_not_called()
        for call in self.run.call_args_list:
            self.assertEqual(call.kwargs["env"]["WS_MCP_LAUNCHER_START_LOCK_HELD"], "1")
            self.assertGreater(call.kwargs["timeout"], 0)
            self.assertLessEqual(call.kwargs["timeout"], dev.START_TIMEOUT_SECONDS)
        self.assertIn(f"restored version={self.old['version']}", self.err.getvalue())
        self.assert_gate_released()

    def test_staged_missing_binary_and_local_mutual_exclusion(self):
        missing = self.root / "missing.exe"
        self.assertEqual(dev.main(["rerun", "daemon", "--staged", str(missing)]), 1)
        self.assertIn("staged binary does not exist", self.err.getvalue())
        self.build.assert_not_called()
        self.stage.assert_not_called()
        self.run.assert_not_called()

        with self.assertRaises(SystemExit) as exc:
            dev.main(["rerun", "daemon", "--local", "--staged", str(self.binary)])
        self.assertEqual(exc.exception.code, 2)

    def test_run_daemon_start_timeout_with_live_replacement_skips_rollback_and_completes(self):
        probes = {"count": 0}

        def start(argv, **kwargs):
            self.advance(12.7)
            self._live_build_time = int(argv[-1])
            raise dev.subprocess.TimeoutExpired(argv, kwargs["timeout"])

        def health(port, timeout):
            probes["count"] += 1
            if probes["count"] == 1:
                return self.old
            if probes["count"] == 2:
                # Simulate replacement still finishing startup on first settle probe.
                return None
            return dict(self.expected, build_time=self._live_build_time)

        self.run.side_effect = start
        self.rest.side_effect = health
        with mock.patch.object(dev, "restore_daemon", side_effect=AssertionError("must not roll back live replacement")), \
             mock.patch.object(dev, "capture_daemon_process", return_value=None):
            self.assertEqual(dev.rerun_daemon(local=True, health_window=40), 0)
        self.run.assert_called_once()
        self.seed.assert_called_once()
        self.assertIn("daemon-start recovered", self.out.getvalue())
        self.assertIn(f"daemon after:  version={self.expected['version']}", self.out.getvalue())
        self.assert_gate_released()

    def test_run_daemon_start_timeout_with_old_daemon_still_triggers_rollback(self):
        def start(argv, **kwargs):
            if argv[0] == self.previous["executable"]:
                self.health = self.old
                return self.result()
            self.advance(12.7)
            raise dev.subprocess.TimeoutExpired(argv, kwargs["timeout"])

        self.run.side_effect = start
        with mock.patch.object(dev, "capture_daemon_process", return_value=None), \
             mock.patch.object(self.launcher, "daemon_absence_proven", return_value=True):
            self.assertEqual(dev.rerun_daemon(local=True, health_window=40), 1)
        self.assertEqual(self.run.call_count, 2)
        self.assertEqual(self.run.call_args_list[1].args[0][0], self.previous["executable"])
        self.seed.assert_not_called()
        self.assertIn(f"restored version={self.old['version']}", self.err.getvalue())
        self.assert_gate_released()

    def test_depleted_gate_budget_still_grants_minimum_daemon_start_timeout(self):
        owner = self.Lock(self.daemon_dir)
        self.assertTrue(owner.acquire())

        def sleep(seconds):
            self.advance(seconds)
            if self.now >= dev.START_TIMEOUT_SECONDS - 12.7 and owner.fd is not None:
                owner.close()
                owner.fd = None

        seen_timeouts = []

        def start(argv, **kwargs):
            seen_timeouts.append(kwargs["timeout"])
            return self.successful_start(argv, **kwargs)

        self.sleep.side_effect = sleep
        self.run.side_effect = start
        try:
            self.assertEqual(dev.rerun_daemon(local=True, health_window=0), 0)
        finally:
            if owner.fd is not None:
                owner.close()
        self.assertEqual(seen_timeouts, [dev.MIN_DAEMON_START_TIMEOUT_SECONDS])
        self.seed.assert_called_once()
        self.assert_gate_released()

    def test_restore_daemon_refuses_to_clobber_live_replacement(self):
        live_build_time = 987654321
        self.health = dict(self.expected, build_time=live_build_time)
        starter = self.Lock(self.daemon_dir)
        self.assertTrue(starter.acquire())
        try:
            with self.assertRaisesRegex(RuntimeError, "refusing rollback: replacement build is already live"):
                dev.restore_daemon(
                    self.launcher,
                    self.daemon_dir,
                    self.previous,
                    None,
                    replacement_digest=self.digest,
                    replacement_build_time=live_build_time,
                )
        finally:
            starter.close()
        self.run.assert_not_called()


class EncodingAndStagedMetadataTest(unittest.TestCase):
    def setUp(self):
        self.launcher = dev.load_launcher()
        self._tmp = tempfile.TemporaryDirectory(prefix="dev-enc-", dir=os.environ.get("DEV_TEST_TMP"))
        self.addCleanup(self._tmp.cleanup)
        self.root = Path(self._tmp.name).resolve()

    def test_remote_available_uses_utf8_replace_and_survives_non_utf8_bytes(self):
        sys_lock = self.root / "sys_lock.sh"
        sys_lock.write_text("# stub\n", encoding="utf-8")
        # Simulate subprocess.run decoding non-UTF-8/CP949 bytes via encoding="utf-8", errors="replace".
        def fake_run(argv, **kwargs):
            self.assertEqual(kwargs.get("encoding"), "utf-8")
            self.assertEqual(kwargs.get("errors"), "replace")
            decoded = b"\xb4\xc5\n" + dev.REMOTE.encode("ascii") + b"\n"
            stdout = decoded.decode(kwargs["encoding"], errors=kwargs["errors"])
            return mock.Mock(returncode=0, stdout=stdout, stderr="")

        with mock.patch.object(dev.os, "name", "nt"), \
             mock.patch.object(dev, "Path", type(self.root)), \
             mock.patch.object(dev, "SYS_LOCK", str(sys_lock)), \
             mock.patch.object(dev.shutil, "which", return_value="bash"), \
             mock.patch.object(dev.subprocess, "run", side_effect=fake_run):
            self.assertIsNone(dev.remote_available())

    def test_run_daemon_start_uses_utf8_replace(self):
        built = self.root / "ws-mcp.exe"
        built.write_bytes(b"binary")
        with mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(
            returncode=0,
            stdout="\ufffd\n{\"outcome\":\"started\"}\n",
            stderr="\ufffdstderr",
        )) as run:
            report = dev.run_daemon_start(self.launcher, built, 123)
        self.assertEqual(report, {"outcome": "started"})
        self.assertEqual(run.call_args.kwargs.get("encoding"), "utf-8")
        self.assertEqual(run.call_args.kwargs.get("errors"), "replace")

    def test_staged_checks_sibling_metadata_and_compatibility_gate(self):
        staged = self.root / "ws-mcp-dashboard-test.exe"
        staged.write_bytes(b"staged-binary")
        contract_path = self.root / "runtime.json"
        contract_path.write_text(json.dumps({"plugin_version": "0.51.1"}), encoding="utf-8")

        # Missing sibling metadata fails before starter lock or daemon-start.
        with mock.patch.object(dev, "load_launcher", return_value=self.launcher), \
             mock.patch.object(dev, "RUNTIME_CONTRACT", contract_path), \
             mock.patch.object(dev, "restart_daemon") as restart:
            with self.assertRaisesRegex(RuntimeError, "no valid hash-bound metadata"):
                dev.rerun_daemon(staged=staged, health_window=0)
            restart.assert_not_called()

        # Valid sibling metadata passes check_built and skips staging.
        self.launcher.write_runtime_metadata(staged, {"version": "0.51.1-dev", "source_commit": "dev"})
        with mock.patch.dict(os.environ, {"WS_CACHE_HOME": str(self.root / "cache"), "WS_CONFIG_HOME": str(self.root / "config")}), \
             mock.patch.object(dev, "load_launcher", return_value=self.launcher), \
             mock.patch.object(dev, "RUNTIME_CONTRACT", contract_path), \
             mock.patch.object(self.launcher, "stage_daemon_binary", side_effect=AssertionError("must not stage")), \
             mock.patch.object(dev, "current_health", side_effect=[(None, None), ({"port": 1, "pid": 11}, {"pid": 11, "content_hash": self.launcher.sha256_file(staged)})]), \
             mock.patch.object(dev, "seed_packages") as seed, \
             mock.patch.object(dev.subprocess, "run", return_value=mock.Mock(returncode=0, stdout='{"outcome":"started"}', stderr="")) as run:
            self.assertEqual(dev.rerun_daemon(staged=staged, health_window=0), 0)
        run.assert_called_once()
        self.assertEqual(run.call_args.args[0][:3], [str(staged), "daemon-start", "--replace"])
        seed.assert_called_once_with(self.launcher, staged)



class OutOfJobTest(unittest.TestCase):
    def setUp(self):
        self.job_patch = mock.patch.object(dev, '_WindowsLaunchJob')
        self.job_mock = self.job_patch.start()
        self.job_mock.return_value.__enter__.return_value.name = "test-job"
        self.addCleanup(self.job_patch.stop)

    def test_flags_and_errors(self):
        import ctypes
        kernel = mock.Mock()
        def inside(process, job, value):
            value._obj.value = True
            return 1
        kernel.IsProcessInJob.side_effect = inside
        with mock.patch.object(dev.sys, 'platform', 'win32'), mock.patch.dict(os.environ, {}, clear=True), mock.patch.object(ctypes, 'WinDLL', return_value=kernel, create=True):
            for flags, expected in [(0x2000, True), (0, False), (0x2800, False), (0x3000, False)]:
                def query(job, kind, value, size, written):
                    self.assertEqual(kind, 9)
                    value._obj.basic.flags = flags
                    return 1
                kernel.QueryInformationJobObject.side_effect = query
                self.assertEqual(_real_detection(), expected)
            kernel.QueryInformationJobObject.side_effect = None
            kernel.QueryInformationJobObject.return_value = 0
            self.assertFalse(_real_detection())
            kernel.IsProcessInJob.side_effect = OSError('denied')
            self.assertFalse(_real_detection())

    def test_override(self):
        for platform, override, expected in [('linux', '1', False), ('win32', '1', True), ('win32', '0', False)]:
            with mock.patch.object(dev.sys, 'platform', platform), mock.patch.dict(os.environ, {'WS_DEV_DAEMON_OUT_OF_JOB': override}):
                self.assertEqual(_real_detection(), expected)

    def test_capture_and_cleanup(self):
        import base64
        roots = []
        real_temp = tempfile.TemporaryDirectory
        def temp(**kwargs):
            result = real_temp(**kwargs)
            roots.append(Path(result.name))
            return result
        argv = ['C:/a b/daemon.exe', 'quote" & % !']
        def create(args, **kwargs):
            script = base64.b64decode(args[-1]).decode('utf-16-le')
            self.assertIn('Invoke-CimMethod -ClassName Win32_Process', script)
            root = roots[-1]
            payload = json.loads((root / 'input.json').read_text(encoding='utf-8'))
            self.assertEqual(payload['argv'], argv)
            self.assertEqual(payload['env']['WS_MCP_NAMESPACE'], "a'b & % !")
            self.assertEqual(payload['env']['PATH'], 'C:/harness/bin;C:/Windows/System32')
            self.assertEqual(payload['env']['CODEX_HOME'], 'C:/harness/codex\nprofile')
            self.assertEqual(payload['env']['CLAUDE_CONFIG_DIR'], '')
            self.assertIn('runner.py', script)
            (root / 'stdout').write_bytes(b'out\xff')
            (root / 'stderr').write_bytes(b'err')
            (root / 'exit').write_text('7')
            return mock.Mock(returncode=0)
        with mock.patch.dict(os.environ, {'UNRELATED_SECRET': 'secret'}), mock.patch.object(dev.tempfile, 'TemporaryDirectory', side_effect=temp), mock.patch.object(dev.subprocess, 'run', side_effect=create):
            result = dev._run_windows_out_of_job(argv, dict(os.environ,
                WS_MCP_NAMESPACE="a'b & % !",
                PATH='C:/harness/bin;C:/Windows/System32',
                CODEX_HOME='C:/harness/codex\nprofile',
                CLAUDE_CONFIG_DIR=''), 10)
        self.assertEqual((result.returncode, result.stdout, result.stderr), (7, 'out\ufffd', 'err'))
        self.assertTrue(all(not root.exists() for root in roots))
        self.job_mock.return_value.__exit__.assert_called()

    def test_full_environment_reaches_wmi_runner_payload(self):
        roots = []
        real_temp = tempfile.TemporaryDirectory
        def temp(**kwargs):
            result = real_temp(**kwargs)
            roots.append(Path(result.name))
            return result
        caller_env = {
            'PATH': 'C:/harness/bin;C:/Windows/System32',
            'CODEX_HOME': 'C:/harness/codex',
            'CLAUDE_CONFIG_DIR': 'C:/harness/claude',
        }
        def create(*args, **kwargs):
            root = roots[-1]
            payload = json.loads((root / 'input.json').read_text(encoding='utf-8'))
            self.assertEqual(payload['env'], caller_env)
            (root / 'stdout').write_bytes(b'')
            (root / 'stderr').write_bytes(b'')
            (root / 'exit').write_text('0')
            return mock.Mock(returncode=0)
        with mock.patch.object(dev.tempfile, 'TemporaryDirectory', side_effect=temp), mock.patch.object(dev.subprocess, 'run', side_effect=create):
            result = dev._run_windows_out_of_job(['daemon-start'], caller_env, 10)
        self.assertEqual(result.returncode, 0)

    def test_timeout_and_create_failure(self):
        for failure in (False, True):
            roots = []
            real_temp = tempfile.TemporaryDirectory
            def temp(**kwargs):
                result = real_temp(**kwargs)
                roots.append(Path(result.name))
                return result
            now = [0]
            def sleep(seconds):
                now[0] += seconds
            with mock.patch.object(dev.tempfile, 'TemporaryDirectory', side_effect=temp), mock.patch.object(dev.subprocess, 'run', return_value=mock.Mock(returncode=int(failure), stderr='denied')), mock.patch.object(dev.time, 'monotonic', side_effect=lambda: now[0]), mock.patch.object(dev.time, 'sleep', side_effect=sleep):
                with self.assertRaises(RuntimeError if failure else dev.subprocess.TimeoutExpired):
                    dev._run_windows_out_of_job(['harmless'], {}, .1)
            self.assertTrue(all(not root.exists() for root in roots))

    def test_reports_and_env(self):
        for code, outcome, fails in [(0, 'started', False), (1, 'unavailable', False), (2, 'unavailable', True)]:
            result = dev.subprocess.CompletedProcess([], code, json.dumps({'outcome': outcome}), 'diagnostic')
            with mock.patch.dict(os.environ, {'WS_MCP_DASHBOARD_DEV_SOURCE': 'must-not-leak'}), mock.patch.object(dev, '_needs_windows_out_of_job_launch', return_value=True), mock.patch.object(dev, '_run_windows_out_of_job', return_value=result) as run, mock.patch.object(dev.subprocess, 'run') as direct:
                if fails:
                    with self.assertRaises(RuntimeError):
                        dev.run_daemon_start(None, Path('staged.exe'), 123)
                else:
                    self.assertEqual(dev.run_daemon_start(None, Path('staged.exe'), 123), {'outcome': outcome})
                direct.assert_not_called()
                argv, env, timeout = run.call_args.args
                self.assertEqual(argv, ['staged.exe', 'daemon-start', '--replace', '--build-time', '123'])
                self.assertNotIn('WS_MCP_DASHBOARD_DEV_SOURCE', env)
                self.assertEqual(env['WS_MCP_LAUNCHER_START_LOCK_HELD'], '1')
                self.assertEqual(env['WS_RSRC_ROOT'], str(dev.DAEMON_PACKAGE / 'rsrc'))
                self.assertEqual(env['WS_SKILLS_ROOT'], str(dev.DAEMON_PACKAGE / 'skills'))
                self.assertTrue(env['WS_MCP_HOLDER_PYTHON'])

    @unittest.skipUnless(sys.platform == 'win32', 'real Windows Job runner')
    def test_runner_executes_exact_argv_and_env(self):
        self.job_patch.stop()
        real_run = dev.subprocess.run
        real_temp = tempfile.TemporaryDirectory
        roots = []
        def temp(**kwargs):
            result = real_temp(**kwargs)
            roots.append(Path(result.name))
            return result
        def create(*args, **kwargs):
            result = real_run([sys.executable, str(roots[-1] / 'runner.py')], capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            return result
        value = "quote' & % ! \" space"
        code = "import os,sys; print(sys.argv[1]); print(os.environ['WS_MCP_NAMESPACE'],file=sys.stderr); sys.exit(7)"
        with mock.patch.object(dev.tempfile, 'TemporaryDirectory', side_effect=temp), mock.patch.object(dev.subprocess, 'run', side_effect=create):
            result = dev._run_windows_out_of_job([sys.executable, '-c', code, value], dict(os.environ, WS_MCP_NAMESPACE=value), 10)
        self.assertEqual(result.returncode, 7)
        self.assertEqual(result.stdout.strip(), value)
        self.assertEqual(result.stderr.strip(), value)
        self.assertFalse(roots[0].exists())

    @unittest.skipUnless(sys.platform == 'win32', 'real WMI timeout lifecycle')
    def test_real_wmi_timeout_leaves_no_starter(self):
        import ctypes
        from ctypes import wintypes
        self.job_patch.stop()
        with tempfile.TemporaryDirectory() as outer:
            pidfile = Path(outer) / 'pid'
            code = "import os,pathlib,time; pathlib.Path(" + repr(str(pidfile)) + ").write_text(str(os.getpid())); time.sleep(60)"
            with self.assertRaises(dev.subprocess.TimeoutExpired):
                dev._run_windows_out_of_job([sys.executable, '-c', code], dict(os.environ), 4)
            self.assertTrue(pidfile.exists(), 'probe must reach the sleeping starter')
            kernel = ctypes.WinDLL('kernel32', use_last_error=True)
            kernel.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
            kernel.OpenProcess.restype = wintypes.HANDLE
            kernel.GetExitCodeProcess.argtypes = [wintypes.HANDLE, ctypes.POINTER(wintypes.DWORD)]
            kernel.CloseHandle.argtypes = [wintypes.HANDLE]
            handle = kernel.OpenProcess(0x1000, False, int(pidfile.read_text()))
            if handle:
                try:
                    status = wintypes.DWORD()
                    self.assertTrue(kernel.GetExitCodeProcess(handle, ctypes.byref(status)))
                    self.assertNotEqual(status.value, 259, 'starter must have exited before timeout returns')
                finally:
                    kernel.CloseHandle(handle)


class LiveSourceTest(unittest.TestCase):
    def assert_status_output(self, payload, expected):
        launcher = mock.Mock()
        launcher.read_daemon_endpoint.return_value = {"port": 12345, "token": "endpoint-token"}
        auth = mock.Mock(status=200)
        auth.read.return_value = b'{"name":"ws_dashboard_localhost","value":"local-cookie"}'
        status = mock.Mock(status=200)
        status.read.return_value = json.dumps(payload).encode()
        conn = mock.Mock()
        conn.getresponse.side_effect = [auth, status]
        with mock.patch.object(dev, "load_launcher", return_value=launcher), \
             mock.patch.object(dev.http.client, "HTTPConnection", return_value=conn), \
             mock.patch("sys.stdout", new_callable=io.StringIO) as out:
            self.assertEqual(dev.main(["live-source", "status"]), 0)
        self.assertEqual(out.getvalue(), expected)

    def test_status_uses_cookie_exchange_before_get(self):
        launcher = mock.Mock()
        launcher.read_daemon_endpoint.return_value = {"port": 12345, "token": "endpoint-token"}
        auth = mock.Mock(status=200)
        auth.read.return_value = b'{"name":"ws_dashboard_localhost","value":"local-cookie"}'
        status = mock.Mock(status=200)
        status.read.return_value = b'{"active":false,"generation":0}'
        conn = mock.Mock()
        conn.getresponse.side_effect = [auth, status]
        with mock.patch.object(dev, "load_launcher", return_value=launcher), \
             mock.patch.object(dev.http.client, "HTTPConnection", return_value=conn), \
             mock.patch("builtins.print"):
            self.assertEqual(dev.main(["live-source", "status"]), 0)
        self.assertEqual(conn.request.call_args_list, [
            mock.call("POST", "/auth/cookie", body=None,
                      headers={"Authorization": "Bearer endpoint-token"}),
            mock.call("GET", "/api/dev/live-source", body=None,
                      headers={"Cookie": "ws_dashboard_localhost=local-cookie"}),
        ])
        self.assertEqual(conn.close.call_count, 2)

    def test_status_prints_all_fields_for_clean_payload(self):
        self.assert_status_output({
            "active": True,
            "path": "/tmp/live-source",
            "generation": 7,
            "epoch": 3,
            "retiring": 1,
            "build": "dev",
            "swap_allowed": True,
            "swap_refusal": "",
            "ems_url": "/dev/ems",
            "held": False,
            "hold_reason": "",
            "last_error": None,
        }, (
            "active: True\n"
            "path: /tmp/live-source\n"
            "generation: 7\n"
            "epoch: 3\n"
            "retiring: 1\n"
            "build: dev\n"
            "swap_allowed: True\n"
            "held: False\n"
            "hold_reason: \n"
            "last_error: None\n"
        ))

    def test_status_prints_hold_state(self):
        self.assert_status_output({
            "active": True,
            "path": "/tmp/live-source",
            "generation": 7,
            "epoch": 3,
            "retiring": 0,
            "build": "dev",
            "swap_allowed": False,
            "swap_refusal": "git merge in progress (MERGE_HEAD)",
            "ems_url": "/dev/ems",
            "held": True,
            "hold_reason": "git merge in progress (MERGE_HEAD)",
            "last_error": "",
        }, (
            "active: True\n"
            "path: /tmp/live-source\n"
            "generation: 7\n"
            "epoch: 3\n"
            "retiring: 0\n"
            "build: dev\n"
            "swap_allowed: False\n"
            "held: True\n"
            "hold_reason: git merge in progress (MERGE_HEAD)\n"
            "last_error: \n"
        ))

    def test_status_prints_defaults_for_older_daemon(self):
        self.assert_status_output({
            "active": True,
            "path": "/tmp/live-source",
            "generation": 7,
            "build": "dev",
            "swap_allowed": True,
            "last_error": None,
        }, (
            "active: True\n"
            "path: /tmp/live-source\n"
            "generation: 7\n"
            "epoch: None\n"
            "retiring: None\n"
            "build: dev\n"
            "swap_allowed: True\n"
            "held: False\n"
            "hold_reason: \n"
            "last_error: None\n"
        ))

    def test_swap_409_surfaces_hold_reason(self):
        launcher = mock.Mock()
        launcher.read_daemon_endpoint.return_value = {"port": 12345, "token": "endpoint-token"}
        auth = mock.Mock(status=200)
        auth.read.return_value = b'{"name":"ws_dashboard_localhost","value":"local-cookie"}'
        refusal = mock.Mock(status=409)
        refusal.read.return_value = b'{"held":true,"hold_reason":"git merge in progress (MERGE_HEAD)"}'
        conn = mock.Mock()
        conn.getresponse.side_effect = [auth, refusal]
        with mock.patch.object(dev, "load_launcher", return_value=launcher), \
             mock.patch.object(dev.http.client, "HTTPConnection", return_value=conn):
            with self.assertRaisesRegex(RuntimeError, r"git merge in progress \(MERGE_HEAD\)"):
                dev.live_source_request("swap", dev.REPO)


class LiveSourceFailureTest(unittest.TestCase):
    TOKEN = "planted-endpoint-token"
    COOKIE = "planted-cookie-value"
    ROUTES = {"status": "/api/dev/live-source", "swap": "/api/dev/live-source/swap",
              "revert": "/dev/ems/revert"}

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = Path(tmp.name)
        self.requests = []
        self.reset_replies()
        test = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def serve(self):
                self.rfile.read(int(self.headers.get("Content-Length", 0)))
                test.requests.append((self.command, self.path, dict(self.headers)))
                reply = test.replies[self.path]
                if reply is None:  # drop the connection without answering
                    return
                status, body = reply
                self.send_response(status)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            do_GET = do_POST = serve

            def log_message(self, *args):
                pass

        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        server.daemon_threads = False
        thread = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.01})
        thread.start()
        self.addCleanup(thread.join)
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        self.endpoint = {"port": server.server_address[1], "token": self.TOKEN}
        launcher = mock.Mock()
        launcher.read_daemon_endpoint.return_value = self.endpoint
        patch = mock.patch.object(dev, "load_launcher", return_value=launcher)
        patch.start()
        self.addCleanup(patch.stop)

    def reset_replies(self, cookie=None):
        self.replies = {
            "/auth/cookie": (200, json.dumps(
                {"name": "ws_dashboard_localhost", "value": cookie or self.COOKIE}).encode()),
            self.ROUTES["status"]: (200, b'{"active":false}'),
            self.ROUTES["swap"]: (200, b'{"active":true}'),
            self.ROUTES["revert"]: (303, b""),
        }

    def argv(self, action):
        return [action, str(self.dir)] if action == "swap" else [action]

    def assert_no_secret(self, *texts):
        for text in texts:
            self.assertNotIn(self.TOKEN, text)
            self.assertNotIn(self.COOKIE, text)

    def assert_failure(self, action, message):
        with mock.patch("sys.stdout", new_callable=io.StringIO) as out, \
             mock.patch("sys.stderr", new_callable=io.StringIO) as err:
            code = dev.main(["live-source", *self.argv(action)])
        self.assert_no_secret(out.getvalue(), err.getvalue())
        self.assertEqual((code, out.getvalue()), (1, ""))
        self.assertIn(f"error: live-source {action} failed{message}\n", err.getvalue())
        try:
            with mock.patch("sys.stderr", new_callable=io.StringIO):
                dev.live_source_request(action, self.dir if action == "swap" else None)
        except Exception as exc:
            self.assert_no_secret("".join(traceback.format_exception(type(exc), exc, exc.__traceback__)), repr(exc))
            self.assertIsNone(exc.__context__)
            self.assertIsNone(exc.__cause__)
        else:
            self.fail("request succeeded")

    def test_invalid_header_value(self):
        # http.client names an invalid header value, credential included.
        for action in self.ROUTES:
            with self.subTest(action=action, header="Authorization"):
                self.endpoint["token"] = self.TOKEN + "\n"
                self.assert_failure(action, " (ValueError)")
                self.endpoint["token"] = self.TOKEN
            with self.subTest(action=action, header="Cookie"):
                self.reset_replies(cookie=self.COOKIE + "\n")
                self.assert_failure(action, " (ValueError)")
                self.reset_replies()

    def test_error_body_is_not_echoed(self):
        echo = f"Bearer {self.TOKEN} Cookie: ws_dashboard_localhost={self.COOKIE}".encode()
        for action, route in self.ROUTES.items():
            for target in ("/auth/cookie", route):
                for status in (403, 409, 500):
                    with self.subTest(action=action, target=target, status=status):
                        self.reset_replies()
                        self.replies[target] = (status, echo)
                        self.assert_failure(action, f": HTTP {status} (RuntimeError)")

    def test_unusable_success_body_is_not_echoed(self):
        for action in ("status", "swap"):
            with self.subTest(action=action):
                self.reset_replies()
                self.replies[self.ROUTES[action]] = (200, f"{self.TOKEN} {self.COOKIE}".encode())
                self.assert_failure(action, ": HTTP 200 (JSONDecodeError)")

    def test_connection_failure(self):
        for action, route in self.ROUTES.items():
            for target in ("/auth/cookie", route):
                with self.subTest(action=action, target=target):
                    self.reset_replies()
                    self.replies[target] = None
                    self.assert_failure(action, " (RemoteDisconnected)")

    def test_known_refusals_are_kept(self):
        for action in ("swap", "revert"):
            for refusal in dev.LIVE_SOURCE_REFUSALS:
                with self.subTest(action=action, refusal=refusal):
                    self.replies[self.ROUTES[action]] = (403, f"{refusal}\n".encode())
                    self.assert_failure(action, f": HTTP 403 (RuntimeError): {refusal}")

    def test_hold_reason_is_kept_only_without_a_credential(self):
        def held(reason):
            return 409, json.dumps({"error": f"{self.TOKEN} {self.COOKIE}", "held": True,
                                    "hold_reason": reason}).encode()

        self.replies[self.ROUTES["swap"]] = held("conflict markers in a.css (+2 more)")
        self.assert_failure("swap", ": HTTP 409 (RuntimeError): live source held: conflict markers in a.css (+2 more)")
        for reason in (f"x {self.TOKEN}", f"x {self.COOKIE}", "two\nlines", "x" * 513, 7):
            with self.subTest(reason=reason):
                self.replies[self.ROUTES["swap"]] = held(reason)
                self.assert_failure("swap", ": HTTP 409 (RuntimeError)")

    def test_swap_and_revert_send_the_cookie(self):
        for action in ("swap", "revert"):
            with self.subTest(action=action):
                self.requests.clear()
                with mock.patch("sys.stdout", new_callable=io.StringIO), \
                     mock.patch("sys.stderr", new_callable=io.StringIO):
                    self.assertEqual(dev.main(["live-source", *self.argv(action)]), 0)
                method, path, headers = self.requests[-1]
                self.assertEqual((method, path), ("POST", self.ROUTES[action]))
                self.assertEqual(headers["Cookie"], f"ws_dashboard_localhost={self.COOKIE}")


class PerfTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        patch = mock.patch.object(dev, "PERF_LOG", Path(self.tmp.name) / "perf.local.jsonl")
        patch.start()
        self.addCleanup(patch.stop)
        self.launcher = mock.Mock()
        self.launcher.read_daemon_endpoint.return_value = {"port": 123, "token": "secret"}
        self.now = 0
        patch = mock.patch.object(dev.time, "monotonic", side_effect=lambda: self.now)
        patch.start()
        self.addCleanup(patch.stop)

    def request(self, endpoint, method, route, headers=None, body=None):
        if route == "/auth/cookie":
            self.assertEqual(headers, {"Authorization": "Bearer secret"})
            return '{"name":"ws_dashboard_localhost","value":"cookie"}', 1
        if route == "/internal/user-alert":
            self.assertNotIn("Origin", headers)
            self.alert = json.loads(body)
            return '{}', 1
        if route != "/health":
            self.assertEqual(headers, {"Cookie": "ws_dashboard_localhost=cookie"})
        if route == "/debug/pprof/streams":
            return json.dumps({"file_io_total": self.now * 100, "file_io_read": self.now * 100,
                               "file_io_site:pkg/file.go:12:read": self.now * 100}), 1
        if route == "/debug/pprof/heap?debug=1":
            return '# HeapAlloc = 1048576' + chr(10) + '# HeapInuse = 2097152', 1
        return 'ok', 5

    def capture(self, line=12, duration=150):
        with mock.patch.object(dev, "perf_request", side_effect=self.request), mock.patch('sys.stdout', new_callable=io.StringIO) as out:
            watch = dev.PerfWatch(self.launcher, {"source_commit": "abcdef"}, duration, 0)
            before = dev.PERF_LOG.read_bytes() if dev.PERF_LOG.exists() else None
            watch.tick()
            self.assertEqual(dev.PERF_LOG.read_bytes() if dev.PERF_LOG.exists() else None, before)
            self.now += duration
            with mock.patch.object(dev, "perf_append", wraps=dev.perf_append) as append:
                watch.tick(end=True)
                append.assert_called_once()
            self.assertIn('PERF_DELTA', out.getvalue())
        return dev.perf_history()[-1]

    def test_parsing_cookie_single_append_and_stdout(self):
        r = self.capture()
        self.assertEqual(r['total_ops_s'], 100)
        self.assertEqual(r['sites_ops_s'], {'pkg/file.go:read': 100})
        self.assertEqual(r['heap_alloc_mb'], 1)
        self.assertEqual(r['heap_inuse_mb'], 2)
        self.assertEqual(r['ttfb_ms']['dashboard'], 5)
        self.assertFalse(r['partial'])
        self.assertEqual(self.alert['urgency'], 'normal')

    def test_previous_baseline_math_and_cli(self):
        first = self.capture()
        with mock.patch('sys.stdout', new_callable=io.StringIO):
            self.assertEqual(dev.main(['perf-baseline', '--pin', 'abc']), 0)
        second = self.capture(duration=60)
        self.assertTrue(second['partial'])
        self.assertEqual(second['previous_delta']['delta_ops_s'], 0)
        self.assertEqual(second['baseline_delta']['heap_alloc_mb'], 0)
        prev, base = dev.perf_references(dev.perf_history(), first['host'], first['os'])
        self.assertEqual(prev['id'], first['id'])
        self.assertEqual(base['id'], first['id'])
        with mock.patch('sys.stdout', new_callable=io.StringIO) as out:
            self.assertEqual(dev.main(['perf-log', '--last', '1']), 0)
            self.assertIn('abcdef', out.getvalue())
            self.assertEqual(dev.main(['perf-baseline']), 0)
            self.assertIn(first['id'], out.getvalue())
        with self.assertRaisesRegex(ValueError, 'no matching'):
            dev.perf_baseline('missing')

    def test_delta_movers_normalization_and_alarm(self):
        a = self.capture()
        b = dict(a, total_ops_s=200, heap_alloc_mb=3,
                 sites_ops_s={'pkg/file.go:read': 160}, ttfb_ms={'health': 8, 'dashboard': 9})
        d = dev.perf_compare(b, a)
        self.assertEqual((d['delta_ops_s'], d['percent'], d['heap_alloc_mb']), (100, 100, 2))
        self.assertEqual(d['ttfb_ms']['dashboard'], 4)
        self.assertEqual(d['top_movers'][0]['delta_ops_s'], 60)
        b.update(previous_delta=d, previous_ops_s=100)
        self.assertEqual(dev.perf_urgency(b), 'alarm')
        b['total_ops_s'] = 101
        self.assertEqual(dev.perf_urgency(b), 'alarm')
        b['previous_delta'] = dev.perf_compare(a, a)
        self.assertEqual(dev.perf_urgency(b), 'normal')
        with mock.patch.object(dev, 'perf_request', side_effect=self.request):
            w = dev.PerfWatch(self.launcher, {}, 200, 0)
            w.tick()
            self.now += 150
            original = w.snapshot
            def shifted():
                snap = original()
                snap['counters']['file_io_site:pkg/file.go:99:read'] = snap['counters'].pop('file_io_site:pkg/file.go:12:read')
                return snap
            # Across reload records normalization is stable despite shifted lines.
            w.snapshot = shifted
            with mock.patch('builtins.print'):
                w.tick(end=True)
        self.assertIn('pkg/file.go:read', dev.perf_history()[-1]['sites_ops_s'])

    def test_fail_open_and_warmup(self):
        for failure in (RuntimeError('HTTP 404'), OSError('network')):
            with mock.patch.object(dev, 'perf_request', side_effect=self.request):
                w = dev.PerfWatch(self.launcher, {}, 10, 30)
            self.assertEqual(w.ready, self.now + 5)
            self.now += 5
            with mock.patch.object(dev, 'perf_request', side_effect=failure), mock.patch('sys.stderr', new_callable=io.StringIO) as err:
                w.tick()
                self.assertIn('warning: perf watch', err.getvalue())
                self.assertTrue(w.failed)
        self.assertFalse(dev.PERF_LOG.exists())

    def test_alert_failure_keeps_record_and_cookie_failure_is_explicit(self):
        def request(endpoint, method, route, headers=None, body=None):
            if route == '/internal/user-alert':
                raise OSError('alert offline')
            return self.request(endpoint, method, route, headers, body)
        with mock.patch.object(dev, 'perf_request', side_effect=request), mock.patch('builtins.print'):
            w = dev.PerfWatch(self.launcher, {}, 200, 0)
            w.tick()
            self.now = 150
            w.tick(end=True)
        self.assertEqual(len(dev.perf_history()), 1)
        with mock.patch.object(dev, 'perf_request', return_value=('{}', 0)):
            with self.assertRaisesRegex(ValueError, 'cookie exchange'):
                dev.PerfWatch(self.launcher, {}, 200, 0)

    def test_watch_uses_existing_window_and_marks_early(self):
        expected = {'pid': 1}
        self.launcher.daemon_health.return_value = expected
        def sleep(seconds):
            self.now += seconds
        with mock.patch.object(dev, 'perf_request', side_effect=self.request), mock.patch.object(dev.time, 'sleep', side_effect=sleep), mock.patch('builtins.print'):
            w = dev.PerfWatch(self.launcher, expected, 40, 30)
            self.assertEqual(dev.watch_daemon(self.launcher, 123, expected, 40, w), expected)
        self.assertEqual(self.now, 40)
        self.assertEqual(dev.perf_history()[-1]['duration_s'], 20)
        self.assertTrue(dev.perf_history()[-1]['partial'])

    def test_watch_daemon_prints_progress_before_sleeping(self):
        expected = {'pid': 1}
        self.launcher.daemon_health.return_value = expected
        events = []

        def fake_print(*args, **kwargs):
            events.append(('print', ' '.join(str(a) for a in args), kwargs.get('flush', False)))

        def fake_sleep(seconds):
            events.append(('sleep', seconds))
            self.now += seconds

        with mock.patch('builtins.print', side_effect=fake_print), mock.patch.object(dev.time, 'sleep', side_effect=fake_sleep):
            self.assertEqual(dev.watch_daemon(self.launcher, 123, expected, 10), expected)
        self.assertGreaterEqual(len(events), 2)
        self.assertEqual(events[0][0], 'print')
        self.assertIn('watching daemon health for 10s', events[0][1])
        self.assertIn('--health-window 0', events[0][1])
        self.assertTrue(events[0][2])
        self.assertEqual(events[1][0], 'sleep')

        events.clear()
        with mock.patch('builtins.print', side_effect=fake_print), mock.patch.object(dev.time, 'sleep', side_effect=fake_sleep):
            self.assertEqual(dev.watch_daemon(self.launcher, 123, expected, 0), expected)
        self.assertFalse(any(kind == 'print' for kind, *_ in events))

    def test_http_transport_and_errors(self):
        conn = mock.Mock()
        response = conn.getresponse.return_value
        response.status = 200
        response.read.side_effect = [b'{', b'}']
        with mock.patch.object(dev.http.client, 'HTTPConnection', return_value=conn):
            self.assertEqual(dev.perf_request({'port': 1}, 'GET', '/')[0], '{}')
            conn.close.assert_called_once()
            response.status = 404
            response.read.side_effect = [b'n', b'o']
            with self.assertRaisesRegex(RuntimeError, 'HTTP 404'):
                dev.perf_request({'port': 1}, 'GET', '/')

    def test_pprof_environment_opt_out(self):
        with mock.patch.object(dev.subprocess, 'run', return_value=mock.Mock(returncode=0, stdout='{"outcome":"started"}', stderr='')) as run:
            dev.run_daemon_start(None, Path('binary'), 1)
            self.assertEqual(run.call_args.kwargs['env']['WS_MCP_DASHBOARD_PPROF'], '1')
            with mock.patch.dict(os.environ, {}, clear=True):
                dev.run_daemon_start(None, Path('binary'), 1, perf_watch=False)
            self.assertNotIn('WS_MCP_DASHBOARD_PPROF', run.call_args.kwargs['env'])

class ReplacementVersionTest(unittest.TestCase):
    def test_running_different_version_refuses_without_health_polling(self):
        launcher = mock.Mock()
        launcher.read_runtime_metadata.return_value = {"version": "0.55.6-dev"}
        with self.assertRaisesRegex(dev.ReplacementRefusedError, "running daemon version 0.55.7-dev.*target version 0.55.6-dev"):
            dev.check_replacement_version(launcher, Path("staged"), {
                "outcome": "running", "version": "0.55.7-dev", "pid": 42})
        launcher.daemon_health.assert_not_called()

    def test_started_or_same_version_remains_eligible_for_confirmation(self):
        launcher = mock.Mock()
        launcher.read_runtime_metadata.return_value = {"version": "0.55.6-dev"}
        for report in ({"outcome": "started", "version": "0.55.7-dev"},
                       {"outcome": "running", "version": "0.55.6-dev"},
                       {"outcome": "unavailable"}, {"outcome": "running"}):
            with self.subTest(report=report):
                dev.check_replacement_version(launcher, Path("staged"), report)


class PprofTest(unittest.TestCase):
    TOKEN = "planted-endpoint-token"
    COOKIE = "planted-cookie-value"
    HEALTH = {"pid": 4242, "version": "0.56.0-dev", "content_hash": "abc123"}

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.dir = Path(self.tmp.name)
        self.requests = []
        self.replies = {
            "/health": (200, json.dumps(self.HEALTH).encode()),
            "/auth/cookie": (200, json.dumps({"name": "ws_dashboard_localhost", "value": self.COOKIE}).encode()),
        }
        self.profile_reply = (200, b"profile-bytes")
        test = self

        class Handler(http.server.BaseHTTPRequestHandler):
            def serve(self):
                test.requests.append((self.command, self.path, dict(self.headers)))
                reply = test.replies.get(self.path, test.profile_reply)
                if reply is None:  # drop the connection without answering
                    return
                status, body, *length = reply
                self.send_response(status)
                self.send_header("Content-Length", str(length[0] if length else len(body)))
                self.end_headers()
                self.wfile.write(body)

            do_GET = do_POST = serve

            def log_message(self, *args):
                pass

        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        server.daemon_threads = False
        thread = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.01})
        thread.start()
        self.addCleanup(thread.join)
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        self.endpoint = {"port": server.server_address[1], "token": self.TOKEN}
        launcher = mock.Mock()
        launcher.read_daemon_endpoint.return_value = self.endpoint
        for patch in (mock.patch.object(dev, "load_launcher", return_value=launcher),
                      mock.patch.object(dev.tempfile, "gettempdir", return_value=self.tmp.name)):
            patch.start()
            self.addCleanup(patch.stop)

    def run_cli(self, *argv):
        with mock.patch("sys.stdout", new_callable=io.StringIO) as out, \
             mock.patch("sys.stderr", new_callable=io.StringIO) as err:
            try:
                code = dev.main(["pprof", *argv])
            except SystemExit as exc:
                code = exc.code
        return code, out.getvalue(), err.getvalue()

    def assert_no_secret(self, *texts):
        for text in texts:
            self.assertNotIn(self.TOKEN, text)
            self.assertNotIn(self.COOKIE, text)

    def assert_failure(self, message):
        target = self.dir / "out.pb.gz"
        code, out, err = self.run_cli("heap", "--out", str(target))
        self.assertEqual((code, out), (1, ""), err)
        self.assertIn(message, err)
        self.assert_no_secret(err)
        self.assertEqual(list(self.dir.iterdir()), [])
        # The exception itself and its traceback carry no credential either.
        try:
            dev._dev_pprof.fetch(dev._DEV, "heap", None)
        except RuntimeError as exc:
            self.assertIsNone(exc.__context__)
            self.assertIsNone(exc.__cause__)
            self.assert_no_secret("".join(traceback.format_exception(type(exc), exc, exc.__traceback__)), repr(exc))
        else:
            self.fail("fetch succeeded")

    def test_each_profile_name_and_path(self):
        for argv, path in ((["heap"], "/debug/pprof/heap"),
                           (["allocs"], "/debug/pprof/allocs"),
                           (["goroutine"], "/debug/pprof/goroutine"),
                           (["profile"], "/debug/pprof/profile?seconds=10")):
            with self.subTest(argv=argv):
                self.requests.clear()
                code, out, err = self.run_cli(*argv)
                self.assertEqual((code, err), (0, ""))
                self.assertEqual([request[:2] for request in self.requests],
                                 [("GET", "/health"), ("POST", "/auth/cookie"), ("GET", path)])
                self.assertEqual(self.requests[1][2]["Authorization"], f"Bearer {self.TOKEN}")
                self.assertEqual(self.requests[2][2]["Cookie"], f"ws_dashboard_localhost={self.COOKIE}")
                [written] = self.dir.glob(f"ws-pprof-{argv[0]}-4242-*Z.pb.gz")
                self.assertEqual(written.read_bytes(), b"profile-bytes")
                self.assertEqual(out, f"path={written} bytes=13 pid=4242 version=0.56.0-dev "
                                      "content_hash=abc123 status=200\n")
                self.assert_no_secret(out, str(written), written.read_bytes().decode())
                written.unlink()

    def test_seconds_bounds_and_timeout(self):
        real = dev.http.client.HTTPConnection
        for seconds in ("1", "30"):
            with self.subTest(seconds=seconds), \
                 mock.patch.object(dev.http.client, "HTTPConnection", wraps=real) as connect:
                self.assertEqual(self.run_cli("profile", "--seconds", seconds)[0], 0)
                self.assertEqual(self.requests[-1][1], f"/debug/pprof/profile?seconds={seconds}")
                self.assertEqual(connect.call_args.kwargs["timeout"], 30 + int(seconds))
        self.requests.clear()
        for seconds in ("0", "31", "-1", "1.5"):
            with self.subTest(seconds=seconds):
                self.assertEqual(self.run_cli("profile", "--seconds", seconds)[0], 2)
        self.assertEqual(self.requests, [])

    def test_unknown_name_and_free_parameters_are_refused(self):
        for argv in (["cmdline"], ["trace"], ["heap?gc=1"], ["heap", "--gc", "1"], ["heap", "--seconds", "5"]):
            with self.subTest(argv=argv):
                self.assertEqual(self.run_cli(*argv)[0], 2)
        self.assertEqual(self.requests, [])

    def test_refused_login_at_exchange_and_at_profile(self):
        self.profile_reply = (401, self.COOKIE.encode())
        self.assert_failure("the login was refused")
        self.replies["/auth/cookie"] = (401, self.TOKEN.encode())
        self.assert_failure("the login was refused")

    def test_profiling_off(self):
        self.profile_reply = (404, b"404 page not found")
        self.assert_failure("WS_MCP_DASHBOARD_PPROF is not set")

    def test_error_body_is_not_echoed(self):
        self.profile_reply = (500, f"{self.TOKEN} {self.COOKIE}".encode())
        self.assert_failure("HTTP 500")

    def test_response_carrying_a_credential_is_not_written(self):
        for secret in (self.TOKEN, self.COOKIE):
            self.profile_reply = (200, f"x {secret} y".encode())
            self.assert_failure("contains the login credential")

    def test_connection_errors_at_each_step(self):
        for route in ("/health", "/auth/cookie", "/debug/pprof/heap"):
            with self.subTest(route=route):
                saved = dict(self.replies)
                self.replies[route] = None
                self.assert_failure("RemoteDisconnected")
                self.replies = saved

    def test_library_errors_quoting_headers_are_reduced_to_their_type(self):
        # http.client names an invalid header value, credential included.
        self.endpoint["token"] = self.TOKEN + "\n"
        self.assert_failure("ValueError")
        self.endpoint["token"] = self.TOKEN
        self.replies["/auth/cookie"] = (200, json.dumps(
            {"name": "ws_dashboard_localhost", "value": self.COOKIE + "\n"}).encode())
        self.assert_failure("ValueError")

    def test_truncated_response(self):
        self.profile_reply = (200, b"short", 500)
        self.assert_failure("cut short")

    def test_oversize_body(self):
        limit = 1024
        with mock.patch.object(dev._dev_pprof, "MAX_BYTES", limit):
            self.profile_reply = (200, b"x" * (limit + 1))
            self.assert_failure("exceeds 1024 bytes")
            self.profile_reply = (200, b"x" * limit)
            self.assertEqual(self.run_cli("heap")[0], 0)
        self.assertEqual(dev._dev_pprof.MAX_BYTES, 256 * 1024 * 1024)

    def test_existing_output_file_is_kept(self):
        target = self.dir / "out.pb.gz"
        target.write_bytes(b"keep")
        code, _, err = self.run_cli("heap", "--out", str(target))
        self.assertEqual(code, 1)
        self.assertIn("already exists", err)
        self.assertEqual(self.requests, [])
        # The exclusive open holds when the file appears after the pre-check.
        with mock.patch.object(dev.os.path, "lexists", return_value=False):
            code, out, err = self.run_cli("heap", "--out", str(target))
        self.assertEqual((code, out), (1, ""))
        self.assert_no_secret(err)
        self.assertEqual(target.read_bytes(), b"keep")

    def test_failed_write_leaves_no_partial_file(self):
        target = self.dir / "out.pb.gz"
        real = dev.os.fdopen

        def failing(fd, mode):
            stream = real(fd, mode)
            wrapper = mock.MagicMock()
            wrapper.__enter__.return_value.fileno.side_effect = stream.fileno
            wrapper.__enter__.return_value.write.side_effect = OSError("disk full")
            wrapper.__exit__.side_effect = lambda *exc: stream.close()
            return wrapper

        with mock.patch.object(dev.os, "fdopen", side_effect=failing):
            code, _, err = self.run_cli("heap", "--out", str(target))
        self.assertEqual(code, 1)
        self.assertIn("disk full", err)
        self.assertFalse(target.exists())

    @unittest.skipIf(os.name == "nt", "POSIX file modes")
    def test_output_file_mode(self):
        previous = os.umask(0)
        self.addCleanup(os.umask, previous)
        target = self.dir / "out.pb.gz"
        self.assertEqual(self.run_cli("heap", "--out", str(target))[0], 0)
        self.assertEqual(target.stat().st_mode & 0o777, 0o600)


if __name__ == "__main__":
    unittest.main()
