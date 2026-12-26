"""main(), credential stdin, cold install/build, and recovery launcher proxy tests."""

import io
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import threading
import time
import unittest
from unittest import mock

TESTS_DIR = Path(__file__).resolve().parent
if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

from launcher_proxy_test_support import LauncherProxyBase, ProxyClient
from launcher_test_support import LAUNCHER_PATH, patch_thread_clock


class LauncherProxyMainTest(LauncherProxyBase):
    def test_run_main_ignores_an_active_local_devenv_marker(self):
        plugin_dir = self.root / "marked-plugin"
        plugin_dir.mkdir()
        (self.root / "cmd" / "ws-mcp").mkdir(parents=True)
        (plugin_dir / ".local-devenv-runtime").write_text(json.dumps({
            "schema_version": 1, "source_root": str(self.root),
            "tool_dir": str(self.root), "go": str(self.binary),
        }), encoding="utf-8")
        self.assertTrue(self.launcher.local_devenv_runtime_enabled(plugin_dir, self.launcher.host_os()))
        daemon = self.daemon()
        daemon.write_endpoint(self.daemon_dir)
        payload = '{"jsonrpc":"2.0","id":"marked","method":"initialize"}\n'
        with mock.patch.object(self.launcher, "__file__", str(plugin_dir / "bin" / "ws-mcp-launcher.py")), \
             mock.patch.object(self.launcher, "compatibility_stamp_current", return_value=False):
            code, output, _ = self.run_main(["serve", "--stdio"], input_text=payload, forbid_install=True)
        self.assertEqual(code, 0)
        self.assertEqual(json.loads(output)["id"], "marked")
        self.assertEqual(self.runtime_log(), [])
        # The helper's default must not leak into explicit local-devenv cases.
        self.assertTrue(self.launcher.local_devenv_runtime_enabled(plugin_dir, self.launcher.host_os()))

    def test_standalone_stdio_serve_prints_the_deprecation_notice_once_on_stderr_only(self):
        daemon = self.daemon()
        daemon.write_endpoint(self.daemon_dir)
        payload = ('{"jsonrpc":"2.0","id":"first","method":"initialize"}\n'
                   '{"jsonrpc":"2.0","id":"second","method":"tools/list"}\n')
        code, stdout, stderr = self.run_main(["serve", "--stdio"], input_text=payload, forbid_install=True)
        self.assertEqual(code, 0)
        notice = self.launcher.STANDALONE_DEPRECATION_NOTICE.encode("utf-8")
        self.assertEqual(stderr.count(notice), 1, stderr)
        self.assertEqual(stderr.count(b"deprecated"), 1, stderr)
        self.assertIn(b"https://kang-sw.github.io/werkschaft/", notice)
        # stdout stays pure JSON-RPC: every line is one frame, none is the notice.
        self.assertNotIn(b"deprecated", stdout)
        frames = [json.loads(line) for line in stdout.decode("utf-8").splitlines()]
        self.assertEqual([frame["id"] for frame in frames], ["first", "second"])

    def test_cli_and_lifecycle_modes_never_print_the_deprecation_notice(self):
        daemon = self.daemon(cli_exit_code=0)
        daemon.write_endpoint(self.daemon_dir)
        for argv in (["tools"], ["mailbox", "wait", "--session-key", "k"], ["daemon-start"]):
            with self.subTest(argv=argv):
                code, stdout, stderr = self.run_main(argv, forbid_install=True)
                self.assertEqual(code, 0)
                self.assertNotIn(b"deprecated", stderr)
                self.assertNotIn(b"deprecated", stdout)

    def test_broken_stderr_never_changes_the_stdio_handshake_or_exit_code(self):
        daemon = self.daemon()
        daemon.write_endpoint(self.daemon_dir)

        class BrokenStderr(io.StringIO):
            def write(self, _text):
                raise BrokenPipeError("stderr closed")

        closed = io.StringIO()
        closed.close()
        payload = '{"jsonrpc":"2.0","id":"handshake","method":"initialize"}\n'
        for broken in (BrokenStderr(), closed, None):
            with self.subTest(stderr=type(broken).__name__):
                code, stdout, _ = self.run_main(["serve", "--stdio"], input_text=payload,
                                                forbid_install=True, stderr_stream=broken)
                self.assertEqual(code, 0)
                self.assertEqual(json.loads(stdout)["id"], "handshake")

    def test_main_never_restores_direct_bypass_or_catch_all_exec(self):
        daemon = self.daemon(cli_exit_code=0)
        daemon.write_endpoint(self.daemon_dir)
        for argv in (["tools"], ["call", "runtime.read", "{}"], ["git", "status"], ["unknown"]):
            with self.subTest(argv=argv):
                code, stdout, _ = self.run_main(argv, forbid_install=True)
                self.assertEqual(code, 0)
                self.assertEqual(json.loads(stdout)["served_by"], "daemon")
        hello = daemon.hellos[-1]
        self.assertEqual(hello["env"]["WS_MCP_HARNESS_PID"], str(os.getppid()))
        self.assertIn("ws-mcp-launcher.py", hello["env"]["WS_MCP_CLI_NAME"])
        self.assertNotEqual(hello["env"]["WS_MCP_CLI_NAME"], str(self.binary))

    def test_compatible_older_daemon_needs_no_local_binary_or_metadata(self):
        daemon = self.daemon(cli_exit_code=0)
        daemon.write_endpoint(self.daemon_dir)
        self.binary.unlink()
        self.launcher.runtime_metadata_path(self.binary).unlink()
        code, stdout, _ = self.run_main(["tools"], forbid_install=True)
        self.assertEqual(code, 0)
        self.assertEqual(json.loads(stdout)["served_by"], "daemon")

    def test_forced_local_install_is_skipped_for_wait_and_hook_with_a_usable_daemon(self):
        # The local binary is newer than the daemon's build: even daemon-start's
        # repair path must not run for these short-lived CLI consumers.
        daemon = self.daemon(cli_exit_code=0, build_time=1)
        daemon.write_endpoint(self.daemon_dir)
        with mock.patch.object(self.launcher, "runtime_install_forced", return_value=True), \
             mock.patch.object(self.launcher, "local_devenv_source_fingerprint", return_value="changed-source"), \
             mock.patch.object(self.launcher, "compatibility_stamp_current", return_value=False), \
             mock.patch.object(self.launcher, "runtime_fully_compatible", return_value=False) as compatible, \
             mock.patch.object(self.launcher, "clear_compatibility_stamp") as clear_stamp:
            for argv, payload in ((["mailbox", "wait", "--session-key", "test-key"], ""),
                                  (["mailbox", "codex-stop-hook"], '{"stop_hook_active":true}')):
                with self.subTest(argv=argv):
                    code, stdout, _ = self.run_main(argv, input_text=payload, forbid_install=True, local_devenv=True)
                    self.assertEqual(code, 0)
                    self.assertEqual(json.loads(stdout)["served_by"], "daemon")
                    self.assertEqual(daemon.hellos[-1]["argv"], argv)
            compatible.assert_not_called()
            clear_stamp.assert_not_called()
        self.assertEqual(self.runtime_log(), [])
        self.assertFalse((self.daemon_dir / "bin").exists())

    def test_cold_cli_main_never_repairs_stages_or_starts(self):
        self.binary.unlink()
        self.launcher.runtime_metadata_path(self.binary).unlink()
        with mock.patch.object(self.launcher, "bootstrap_runtime_forced", return_value=True), \
             mock.patch.object(self.launcher, "runtime_install_forced", return_value=True), \
             mock.patch.object(self.launcher, "stage_daemon_binary", side_effect=AssertionError("CLI staged")), \
             mock.patch.object(self.launcher, "clear_compatibility_stamp", side_effect=AssertionError("CLI repaired")), \
             mock.patch.object(self.launcher.DaemonLink, "start_daemon", side_effect=AssertionError("CLI started")):
            for argv in (["mailbox", "wait", "--session-key", "k"],
                         ["mailbox", "wait", "--session-key", "k", "--stream"],
                         ["tools"], ["call", "tickets.create_empty", "{}"], ["mailbox", "codex-stop-hook"]):
                with self.subTest(argv=argv):
                    code, _, stderr = self.run_main(argv, forbid_install=True, local_devenv=True)
                    self.assertEqual(code, 0 if argv[1:2] == ["codex-stop-hook"] else 1)
                    self.assertIn(b"daemon not running", stderr)
        self.assertFalse((self.daemon_dir / "bin").exists())
        self.assertFalse((self.daemon_dir / "launcher-start.lock").exists())

    def test_stale_source_reuses_compatible_runtime_for_interactive_stdio(self):
        daemon = self.daemon()
        daemon.write_endpoint(self.daemon_dir)
        with mock.patch.object(self.launcher, "runtime_install_forced", return_value=True), \
             mock.patch.object(self.launcher, "local_devenv_source_fingerprint", return_value="changed-source"), \
             mock.patch.object(self.launcher, "compatibility_stamp_current", return_value=False), \
             mock.patch.object(self.launcher, "runtime_fully_compatible", return_value=True), \
             mock.patch.object(self.launcher, "write_compatibility_stamp"), \
             mock.patch.object(self.launcher, "install_runtime") as install, \
             mock.patch.object(self.launcher, "proxy_serve", return_value=0) as serve:
            code, _, stderr = self.run_main(["serve", "--stdio"], local_devenv=True)
            self.assertEqual(code, 0)
            install.assert_not_called()
            self.assertEqual(stderr.count(b"python3 scripts/dev.py rerun daemon"), 1)
            self.assertTrue(serve.call_args.args[0].allow_start)
            self.assertFalse(serve.call_args.args[0].needs_start({"version": "0.48.16-dev", "build_time": 1}))

    def test_lifecycle_explicit_replace_bypasses_the_healthy_daemon_shortcut(self):
        daemon = self.daemon(build_time=1, content_hash=self.launcher.sha256_file(self.binary))
        daemon.write_endpoint(self.daemon_dir)
        code, stdout, _ = self.run_main(["daemon-start"], forbid_install=True)
        self.assertEqual(code, 0)
        self.assertEqual(json.loads(stdout)["outcome"], "kept")
        for flag in ("--replace", "--replace=true", "-replace"):
            with self.subTest(flag=flag):
                code, _, _ = self.run_main(["daemon-start", flag, "--build-time", "123"], forbid_install=True, allow_lifecycle=True)
                self.assertEqual(code, 0)

    def test_failed_lifecycle_forwards_json_and_starter_exit_code(self):
        for code in (2, 7):
            with self.subTest(code=code):
                actual, stdout, stderr = self.run_main(["daemon-start"], forbid_install=True,
                                                      allow_lifecycle=True, lifecycle_code=code)
                self.assertEqual(actual, code)
                self.assertEqual(json.loads(stdout), {"outcome": "failed"})
                self.assertIn(b"starter failed", stderr)
                self.assertTrue((self.root / "last-launch-error").is_file())

    def test_equal_core_build_hash_and_suffix_matrix_never_requests_replacement(self):
        digest = self.launcher.sha256_file(self.binary)
        link = self.link()
        for version in ("0.48.16", "0.48.16-dev", "0.48.16-other"):
            for build_time in (None, 0, 1, 3_000_000_000_000):
                for content_hash in (None, "", digest, "other"):
                    with self.subTest(version=version, time=build_time, hash=content_hash):
                        self.assertFalse(link.needs_start({"version": version, "build_time": build_time, "content_hash": content_hash}))

    def test_version_inspection_never_starts_or_probes_a_ws_process(self):
        code, stdout, _ = self.run_main(["version"], forbid_install=True)
        self.assertEqual((code, stdout.strip()), (0, b"0.48.16"))
        self.assertFalse((self.daemon_dir / "bin").exists())
        daemon = self.daemon(version="0.48.20")
        daemon.write_endpoint(self.daemon_dir)
        self.binary.unlink()
        code, stdout, _ = self.run_main(["version"], forbid_install=True)
        self.assertEqual((code, stdout.strip()), (0, b"0.48.20"))

    def test_new_launcher_uses_older_daemon_hello_without_version_endpoint(self):
        for options in ({"health_status": 404}, {"health_version": False}):
            with self.subTest(options=options):
                daemon = self.daemon(**options)
                daemon.write_endpoint(self.daemon_dir)
                client = ProxyClient(self.launcher, self.link())
                client.send("tools/list")
                self.assertIn("tools", client.recv()["result"])
                self.assertEqual(client.close(), 0)
                self.assertGreaterEqual(len(daemon.hellos), 2)
        self.assertEqual(self.runtime_log(), [])

    def test_explicit_legacy_codex_stop_cli_call_keeps_daemon_and_stdin_compatibility(self):
        # Pinned ws installs can still call the CLI; wsflow ships no hook.
        daemon = self.daemon(cli_exit_code=0)
        daemon.write_endpoint(self.daemon_dir)
        payload = '{"cwd":"my-worktree","stop_hook_active":true}'
        code, _, _ = self.run_main(["mailbox", "codex-stop-hook"], input_text=payload, forbid_install=True)
        self.assertEqual(code, 0)
        self.assertEqual(daemon.hellos[-1]["stdin"], payload)
        self.assertEqual(daemon.hellos[-1]["argv"], ["mailbox", "codex-stop-hook"])
        daemon.close()
        self.point_start_at(fail=True)
        stderr = io.BytesIO()
        self.assertEqual(self.launcher.proxy_cli(self.link(), ["mailbox", "codex-stop-hook"], io.BytesIO(), stderr, payload), 0)
        self.assertIn(b"dashboard daemon not reachable", stderr.getvalue())
        self.assertTrue(all(row["args"][0] == "daemon-start" for row in self.runtime_log()))

    def test_daemon_down_answers_each_request_with_original_id_without_exe_child(self):
        stderr, stdout = io.StringIO(), io.BytesIO()
        requests = b'{"jsonrpc":"2.0","id":"first","method":"initialize"}\n{"jsonrpc":"2.0","id":7,"method":"tools/call"}\n'
        failed = self.launcher.subprocess.CompletedProcess([], 1, "", "starter refused")
        with mock.patch.object(self.launcher.subprocess, "run", return_value=failed) as starter, \
             mock.patch.object(self.launcher.subprocess, "Popen") as child:
            self.assertEqual(self.launcher.proxy_serve(self.link(), ["serve", "--stdio"], io.BytesIO(requests), stdout, stderr), 1)
            child.assert_not_called()
            self.assertTrue(all(call.args[0][1] == "daemon-start" for call in starter.call_args_list))
        replies = [json.loads(line) for line in stdout.getvalue().splitlines()]
        self.assertCountEqual([reply["id"] for reply in replies], ["first", 7])
        self.assertTrue(all("dashboard daemon not reachable" in reply["error"]["message"] for reply in replies))
        self.assertIn("starter refused", stderr.getvalue())
        self.assertEqual(self.runtime_log(), [])

    def test_all_valid_stdio_flag_shapes_preserve_mcp_ids_and_root(self):
        daemon = self.daemon()
        daemon.write_endpoint(self.daemon_dir)
        root = str(self.root / "explicit-root")
        payload = '{"jsonrpc":"2.0","id":"init","method":"initialize"}\n{"jsonrpc":"2.0","id":22,"method":"tools/list"}\n'
        for argv in (["serve", "--root", root, "--stdio"], ["serve", "-stdio", "-root", root],
                     ["serve", "--stdio=true", "--root=" + root], ["serve", "-root=" + root, "-stdio=1"]):
            with self.subTest(argv=argv):
                code, output, _ = self.run_main(argv, input_text=payload, forbid_install=True)
                self.assertEqual(code, 0)
                replies = [json.loads(line) for line in output.splitlines()]
                self.assertEqual([reply["id"] for reply in replies], ["init", 22])
                self.assertIn("tools", replies[1]["result"])
                self.assertEqual(daemon.hellos[-1]["project_root"], root)
        for argv in (["serve", "--stdio=false"], ["serve", "--stdio=invalid"], ["serve", "--unknown", "--stdio"]):
            self.assertEqual(self.launcher.proxy_mode(argv), "cli")

    def test_cli_stdin_is_utf8_even_under_a_non_utf8_windows_wrapper(self):
        daemon = self.daemon(cli_exit_code=0)
        daemon.write_endpoint(self.daemon_dir)
        for argv, payload in ((["git", "commit", "--description-file", "-"], "한글 commit body — café"),
                              (["mailbox", "codex-stop-hook"], '{"cwd":"D:/작업/저장소","stop_hook_active":true}')):
            with self.subTest(argv=argv):
                code, _, _ = self.run_main(argv, input_text=payload, input_encoding="cp1252", forbid_install=True)
                self.assertEqual(code, 0)
                self.assertEqual(daemon.hellos[-1]["stdin"], payload)

    def test_credential_set_forwards_its_stdin_but_other_credential_commands_do_not(self):
        daemon = self.daemon(cli_exit_code=0)
        daemon.write_endpoint(self.daemon_dir)
        key = "fixture-key-0001 \n"
        code, _, _ = self.run_main(["credential", "set", "openrouter"], input_text=key, input_encoding="cp1252", forbid_install=True)
        self.assertEqual(code, 0)
        self.assertEqual(daemon.hellos[-1]["argv"], ["credential", "set", "openrouter"])
        self.assertEqual(daemon.hellos[-1]["stdin"], key)
        for argv in (["credential", "show"], ["credential", "remove", "openrouter"]):
            with self.subTest(argv=argv):
                code, _, _ = self.run_main(argv, input_text=key, forbid_install=True)
                self.assertEqual(code, 0)
                self.assertNotIn("stdin", daemon.hellos[-1])

    def test_credential_set_forwards_only_the_first_line_of_a_held_open_pipe(self):
        daemon = self.daemon(cli_exit_code=0)
        daemon.write_endpoint(self.daemon_dir)
        read_fd, write_fd = os.pipe()
        os.write(write_fd, b"fixture-key-0003\nsecond line that stays behind\n")
        result = {}

        class PipeReader(io.RawIOBase):
            # Reads the pipe without owning it, so the stdin wrapper run_main
            # builds closes nothing and leaves no unclosed-file warning.
            def readable(self):
                return True

            def readinto(self, buffer):
                data = os.read(read_fd, len(buffer))
                buffer[:len(data)] = data
                return len(data)

        def run():
            result["code"] = self.run_main(["credential", "set", "openrouter"], stdin_buffer=io.BufferedReader(PipeReader()), forbid_install=True)[0]

        worker = threading.Thread(target=run, daemon=True)
        worker.start()
        worker.join(10)
        hung = worker.is_alive()
        os.close(write_fd)  # Unblocks a read to EOF, so a failure does not hang.
        worker.join(10)
        os.close(read_fd)
        self.assertFalse(hung, "the launcher read a held-open pipe to EOF")
        self.assertEqual(result.get("code"), 0)
        self.assertEqual(daemon.hellos[-1]["stdin"], "fixture-key-0003\n")

    def test_credential_set_reads_a_terminal_without_echo(self):
        daemon = self.daemon(cli_exit_code=0)
        daemon.write_endpoint(self.daemon_dir)
        with mock.patch.object(self.launcher.getpass, "getpass", return_value="fixture-key-0002") as prompt:
            code, _, _ = self.run_main(["credential", "set", "openrouter"], input_text="ignored", stdin_tty=True, forbid_install=True)
        self.assertEqual(code, 0)
        prompt.assert_called_once()
        self.assertEqual(daemon.hellos[-1]["stdin"], "fixture-key-0002")
        with mock.patch.object(self.launcher.getpass, "getpass") as prompt:
            code, _, _ = self.run_main(["mailbox", "codex-stop-hook"], input_text="{}", stdin_tty=True, forbid_install=True)
        prompt.assert_not_called()
        self.assertEqual(daemon.hellos[-1]["stdin"], "{}")

    def test_cold_stalled_download_reaches_framed_mcp_errors(self):
        silent = socket.socket()
        silent.bind(("127.0.0.1", 0))
        silent.listen(8)
        self.addCleanup(silent.close)
        self.env["WS_MCP_BOOTSTRAP_URL"] = f"http://127.0.0.1:{silent.getsockname()[1]}/runtime"
        self.binary.unlink()
        self.launcher.runtime_metadata_path(self.binary).unlink()
        payload = '{"jsonrpc":"2.0","id":"cold","method":"initialize"}\n{"jsonrpc":"2.0","id":3,"method":"tools/call"}\n'
        started = time.monotonic()
        # Inject the network timeout: local proxy/AV state is not this contract.
        with mock.patch.object(self.launcher, "RUNTIME_DOWNLOAD_TIMEOUT", 0.05), \
             mock.patch("urllib.request.urlopen", side_effect=TimeoutError("timed out")):
            code, output, stderr = self.run_main(["serve", "--stdio"], input_text=payload)
        self.assertLess(time.monotonic() - started, 2)
        self.assertEqual(code, 1)
        replies = [json.loads(line) for line in output.splitlines()]
        self.assertCountEqual([reply["id"] for reply in replies], ["cold", 3])
        self.assertTrue(all("dashboard daemon not reachable" in reply["error"]["message"] for reply in replies))
        self.assertIn(b"timed out", stderr)

    def test_cold_build_timeout_reaches_framed_mcp_errors(self):
        self.binary.unlink()
        self.launcher.runtime_metadata_path(self.binary).unlink()
        def build(*args, **kwargs):
            self.launcher.build_local_devenv_runtime(self.root, self.binary, {"plugin_version": "0.48.16"},
                {"tool_dir": self.root, "go": Path("fake-go")}, "linux")
        payload = '{"jsonrpc":"2.0","id":"build","method":"initialize"}\n'
        with mock.patch.object(self.launcher, "install_runtime", side_effect=build), \
             mock.patch.object(self.launcher, "source_runtime_metadata", return_value={"version": "0.48.16"}):
            code, output, stderr = self.run_main(["serve", "--stdio"], input_text=payload, allow_build=True)
        self.assertEqual(code, 1)
        self.assertEqual(json.loads(output)["id"], "build")
        self.assertIn("dashboard daemon not reachable", json.loads(output)["error"]["message"])
        self.assertIn(b"timed out", stderr)

    def test_recovery_repairs_missing_runtime_only_when_start_becomes_needed(self):
        source = self.root / "repair-source"
        self.launcher.copy_runtime(self.binary, source)
        self.binary.unlink()
        self.launcher.runtime_metadata_path(self.binary).unlink()
        for transient_initial_failure in (False, True):
            with self.subTest(transient_initial_failure=transient_initial_failure):
                attempts = []
                def repair():
                    attempts.append(True)
                    if transient_initial_failure and len(attempts) == 1:
                        return False
                    self.launcher.copy_runtime(source, self.binary)
                    return True
                old = self.daemon(name="old", slow_methods={"side-effect"})
                successor = self.daemon(name="repaired")
                self.point_start_at(successor)
                if not transient_initial_failure:
                    old.write_endpoint(self.daemon_dir)
                else:
                    (self.daemon_dir / "endpoint.json").unlink(missing_ok=True)
                client = ProxyClient(self.launcher, self.link(answer_budget=0.02, repair_runtime=repair))
                self.addCleanup(client.close)
                client.send("initialize")
                client.recv()
                if not transient_initial_failure:
                    self.assertEqual(attempts, [], "healthy old daemon needs no local upgrade")
                    lost_id = client.send("side-effect")
                    time.sleep(0.1)
                    old.close()
                    self.assertEqual(client.recv()["id"], lost_id)
                self.wait_for_hello(successor, timeout=8)
                ping_id = client.send("ping")
                reply = client.recv()
                self.assertEqual(reply["id"], ping_id)
                self.assertEqual(reply["result"]["served_by"], "repaired")
                self.assertEqual(client.close(), 0)
                self.assertTrue(attempts)
                self.assertNotIn("side-effect", [method for method, _ in successor.requests])
                self.assertTrue(all(row["args"][0] == "daemon-start" for row in self.runtime_log()))
                self.binary.unlink()
                self.launcher.runtime_metadata_path(self.binary).unlink()
                successor.close()


class LauncherFrontendBuildRepairTest(LauncherProxyBase):
    """main() -> repair_runtime -> local source build, with nothing mocked in between."""

    FAILURES = ("nonzero_exit", "timeout", "unstartable", "missing_node")

    def setUp(self):
        super().setUp()
        source_root = self.root / "source"
        self.tool_dir = source_root / "source-tool"
        self.plugin_dir = source_root / "plugin"
        self.go = source_root / "go"
        contract = {"plugin_version": "0.48.16", "mcp_protocol": "2025-03-26"}
        for path, content in (
            (self.tool_dir / "cmd" / "ws-mcp" / "main.go",
             'var version = "0.48.16"\nvar sourceCommit = "fixture"\n'),
            (self.tool_dir / "internal" / "mcp" / "server.go", 'const ProtocolVersion = "2025-03-26"\n'),
            (self.tool_dir / "frontend" / "build.mjs", "// fixture\n"),
            (self.go, "#!/bin/sh\nexit 1\n"),
            (self.plugin_dir / "runtime.json", json.dumps(contract) + "\n"),
            # Present, so the MCP path does not wait for the tree to appear.
            (self.plugin_dir / "rsrc" / "manifest.json", "{}\n"),
            (self.plugin_dir / ".local-devenv-runtime", json.dumps({
                "schema_version": 1, "source_root": str(source_root),
                "tool_dir": str(self.tool_dir), "go": str(self.go),
            })),
        ):
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content, encoding="utf-8")
        self.go.chmod(0o755)
        self.runtime_dir = self.root / "runtime"
        self.runtime_dir.mkdir()
        self.breadcrumb = self.runtime_dir / "last-launch-error"
        os_name = self.launcher.host_os()
        self.installed = self.runtime_dir / self.launcher.runtime_binary_name(
            contract, self.plugin_dir / "runtime.json", os_name)
        self.node = str(self.root / "node")
        self.failure = None
        self.commands = []

    def seed_runtime(self, version):
        self.installed.write_bytes(b"runtime " + version.encode())
        self.launcher.write_runtime_metadata(self.installed, {"version": version})

    def runtime_files(self):
        return {path.name: path.read_bytes() for path in (
            self.installed, self.launcher.runtime_metadata_path(self.installed))}

    def fake_build_process(self, command, **kwargs):
        self.commands.append(command[0])
        if command[0] == sys.executable:
            self.assertTrue(command[1].endswith("generate-package-assets.py"))
        elif command[0] == self.node:
            if self.failure == "nonzero_exit":
                raise subprocess.CalledProcessError(2, command)
            if self.failure == "timeout":
                raise subprocess.TimeoutExpired(command, 120)
            if self.failure == "unstartable":
                raise OSError("permission denied")
        elif command[0] == str(self.go):
            self.assertIsNone(self.failure, "go build ran after a failed frontend step")
            Path(command[command.index("-o") + 1]).write_bytes(b"rebuilt runtime")
        elif command[1:2] == ["daemon-start"]:
            return self.fake_starter(command, **kwargs)
        else:
            self.fail(f"unexpected process: {command}")
        return subprocess.CompletedProcess(command, 0)

    def launch(self, argv, stdout, stderr, input_text=""):
        env = dict(self.env, WS_MCP_RUNTIME_DIR=str(self.runtime_dir), WS_MCP_LAUNCHER_DIRECT="1")
        launcher = self.launcher
        with mock.patch.dict(os.environ, env, clear=True), \
             mock.patch.object(launcher, "__file__", str(self.plugin_dir / "bin" / LAUNCHER_PATH.name)), \
             mock.patch.object(sys, "argv", [str(LAUNCHER_PATH), *argv]), \
             mock.patch.object(sys, "stdin", io.TextIOWrapper(io.BytesIO(input_text.encode("utf-8")), encoding="utf-8")), \
             mock.patch.object(sys, "stdout", stdout), mock.patch.object(sys, "stderr", stderr), \
             mock.patch.object(launcher.shutil, "which",
                               side_effect=lambda *a, **k: None if self.failure == "missing_node" else self.node), \
             mock.patch.object(launcher.subprocess, "run", side_effect=self.fake_build_process):
            self.assertNotIn("WS_MCP_LAUNCHER_DEBUG", os.environ)
            return launcher.main()

    def assert_real_cause(self, text):
        # A temp directory may itself be non-ASCII; only the launcher's text counts.
        text.replace(str(self.tool_dir), "<tool_dir>").encode("ascii")
        self.assertNotIn("runtime repair failed: 1", text)
        self.assertNotIn("no compatible local runtime", text)
        if self.failure in ("nonzero_exit", "timeout"):
            self.assertIn("node frontend/build.mjs --install", text)
            self.assertIn(str(self.tool_dir), text)
            self.assertIn("exit 2" if self.failure == "nonzero_exit" else "timed out", text)
        else:
            self.assertIn("not found on PATH" if self.failure == "missing_node" else "permission denied", text)

    def assert_failure_reported(self, stderr):
        stderr.flush()
        # With the colon: the lines that carry a cause, not the daemon link's
        # follow-up "no verified runtime" line.
        causes = [line for line in stderr.buffer.getvalue().decode("utf-8").splitlines()
                  if "runtime repair failed: " in line]
        self.assertTrue(causes, stderr.buffer.getvalue())
        for line in causes:
            self.assert_real_cause(line)
        self.assert_real_cause(self.breadcrumb.read_text(encoding="utf-8"))
        self.assertNotIn(str(self.go), self.commands)

    def prepare_failure(self, failure):
        self.failure = failure
        self.commands = []
        self.breadcrumb.unlink(missing_ok=True)
        self.seed_runtime("0.1.0")
        return self.runtime_files()

    def streams(self):
        return (io.TextIOWrapper(io.BytesIO(), encoding="utf-8"),
                io.TextIOWrapper(io.BytesIO(), encoding="utf-8"))

    def test_lifecycle_start_reports_the_frontend_build_failure(self):
        for failure in self.FAILURES:
            with self.subTest(failure=failure):
                before = self.prepare_failure(failure)
                stdout, stderr = self.streams()
                with self.assertRaises(SystemExit) as exited:
                    self.launch(["daemon-start"], stdout, stderr)
                self.assertEqual(exited.exception.code, 1)
                self.assert_failure_reported(stderr)
                self.assertEqual(self.runtime_files(), before)

    def test_mcp_serve_reports_the_frontend_build_failure(self):
        payload = '{"jsonrpc":"2.0","id":"build","method":"initialize"}\n'
        for failure in self.FAILURES:
            with self.subTest(failure=failure):
                before = self.prepare_failure(failure)
                stdout, stderr = self.streams()
                self.assertEqual(self.launch(["serve", "--stdio"], stdout, stderr, payload), 1)
                stdout.flush()
                reply = json.loads(stdout.buffer.getvalue())
                self.assertEqual(reply["id"], "build")
                self.assertIn("dashboard daemon not reachable", reply["error"]["message"])
                self.assert_failure_reported(stderr)
                self.assertEqual(self.runtime_files(), before)

    def run_session(self, session):
        """Run main() in MCP mode with session(link, stderr) standing in for the request loop."""
        stdout, stderr = self.streams()
        served = []

        def serve(link, *args):
            served.append(True)
            session(link, stderr)
            return 0

        with mock.patch.object(self.launcher, "proxy_serve", side_effect=serve):
            self.assertEqual(self.launch(["serve", "--stdio"], stdout, stderr), 0)
        self.assertTrue(served)

    def test_later_successful_rebuild_clears_the_frontend_failure_record(self):
        self.prepare_failure("nonzero_exit")

        def session(link, stderr):
            self.assertFalse(link.repair_runtime())
            self.assert_failure_reported(stderr)
            self.failure = None
            self.now += self.launcher.FRONTEND_RETRY_BACKOFF_INITIAL
            self.assertTrue(link.repair_runtime())
            self.assertIn(str(self.go), self.commands)
            self.assertEqual(self.installed.read_bytes(), b"rebuilt runtime")
            self.assertFalse(self.breadcrumb.exists())

        with self.fake_clock():
            self.run_session(session)

    def fake_clock(self):
        self.now = 1000.0
        return patch_thread_clock(self.launcher.time, monotonic_fn=lambda: self.now)

    def test_frontend_failure_backs_off_until_a_rebuild_succeeds(self):
        self.prepare_failure("nonzero_exit")

        def assert_suppressed(link, stderr):
            self.commands = []
            self.breadcrumb.unlink(missing_ok=True)
            stderr.flush()
            reported = len(stderr.buffer.getvalue())
            self.assertFalse(link.repair_runtime())
            stderr.flush()
            self.assertEqual(self.commands, [])
            self.assert_real_cause(stderr.buffer.getvalue()[reported:].decode("utf-8"))
            self.assert_real_cause(self.breadcrumb.read_text(encoding="utf-8"))

        def assert_attempted(link):
            self.commands = []
            self.assertFalse(link.repair_runtime())
            self.assertIn(self.node, self.commands)

        def session(link, stderr):
            assert_attempted(link)
            for delay in (30.0, 60.0, 120.0, 240.0, 300.0, 300.0):
                with self.subTest(delay=delay):
                    assert_suppressed(link, stderr)
                    self.now += delay - 1.0
                    assert_suppressed(link, stderr)
                    self.now += 1.0
                    assert_attempted(link)
            self.now += self.launcher.FRONTEND_RETRY_BACKOFF_MAX
            self.failure = None
            self.assertTrue(link.repair_runtime())
            self.assertFalse(self.breadcrumb.exists())
            # Success resets the backoff: the next failure starts over.
            self.failure = "nonzero_exit"
            self.seed_runtime("0.1.0")
            assert_attempted(link)
            self.now += self.launcher.FRONTEND_RETRY_BACKOFF_INITIAL
            assert_attempted(link)

        with self.fake_clock():
            self.run_session(session)

    def test_compatible_binary_ends_the_cooldown_of_a_forced_repair(self):
        # Incompatible at launch, so this session's repair is forced.
        self.prepare_failure("nonzero_exit")

        def session(link, stderr):
            self.assertFalse(link.repair_runtime())
            self.assert_failure_reported(stderr)
            self.seed_runtime("0.48.16")
            self.commands = []
            self.assertTrue(link.repair_runtime())
            self.assertEqual(self.commands, [])
            self.assertFalse(self.breadcrumb.exists())

        with self.fake_clock():
            self.run_session(session)

    def test_later_successful_lifecycle_start_clears_the_frontend_failure_record(self):
        self.prepare_failure("nonzero_exit")
        stdout, stderr = self.streams()
        with self.assertRaises(SystemExit):
            self.launch(["daemon-start"], stdout, stderr)
        self.assert_failure_reported(stderr)
        self.failure = None
        self.point_start_at(self.daemon())
        stdout, stderr = self.streams()
        self.assertEqual(self.launch(["daemon-start"], stdout, stderr), 0)
        self.assertEqual(len(self.daemon_start_entries()), 1)
        self.assertFalse(self.breadcrumb.exists())

    def test_concurrent_sessions_both_report_a_failed_frontend_build(self):
        before = self.prepare_failure("nonzero_exit")
        # The loser must outwait the winner rather than exhaust its budget.
        self.launcher.DAEMON_RETRY_SECONDS = 30.0
        contended = threading.Event()
        real_acquire = self.launcher.LauncherStartLock.acquire
        real_build_process = self.fake_build_process

        def acquire(lock):
            acquired = real_acquire(lock)
            if not acquired:
                contended.set()
            return acquired

        def build_process(command, **kwargs):
            # Hold the starter lock until the other session is waiting on it.
            if command[0] == self.node:
                self.assertTrue(contended.wait(10), "the sessions never contended")
            return real_build_process(command, **kwargs)

        self.fake_build_process = build_process
        links = []

        def second_session(link, stderr):
            links.append(link)
            errors = []

            def run(session_link):
                try:
                    session_link.ensure_healthy()
                except BaseException as exc:
                    errors.append(exc)

            threads = [threading.Thread(target=run, args=(each,), daemon=True) for each in links]
            for thread in threads:
                thread.start()
            for thread in threads:
                thread.join(20)
            self.assertFalse(any(thread.is_alive() for thread in threads), "a session hung")
            self.assertEqual([type(exc) for exc in errors], [self.launcher.DaemonUnavailable] * 2, errors)
            stderr.flush()
            self.assertEqual(stderr.buffer.getvalue().count(b"runtime repair failed: "), 2)
            self.assert_failure_reported(stderr)

        def first_session(link, stderr):
            links.append(link)
            self.run_session(second_session)

        with mock.patch.object(self.launcher.LauncherStartLock, "acquire", acquire):
            self.run_session(first_session)
        self.assertTrue(contended.is_set())
        starter = self.launcher.LauncherStartLock(self.daemon_dir)
        try:
            self.assertTrue(starter.acquire(), "the starter lock was left held")
        finally:
            starter.close()
        self.assertEqual(self.runtime_files(), before)
        self.assertEqual({path.name for path in self.runtime_dir.iterdir()},
                         set(before) | {self.breadcrumb.name})
        self.assertFalse((self.daemon_dir / "bin").exists())

    def test_later_compatible_binary_clears_the_frontend_failure_record(self):
        # Compatible at launch, so repair is not forced and may accept a binary
        # that another process installs after this session's build failed.
        self.failure = "nonzero_exit"
        self.seed_runtime("0.48.16")

        def session(link, stderr):
            self.seed_runtime("0.1.0")
            self.assertFalse(link.repair_runtime())
            self.assert_failure_reported(stderr)
            self.seed_runtime("0.48.16")
            self.commands = []
            self.assertTrue(link.repair_runtime())
            self.assertEqual(self.commands, [])
            self.assertFalse(self.breadcrumb.exists())

        self.run_session(session)


if __name__ == "__main__":
    unittest.main()
