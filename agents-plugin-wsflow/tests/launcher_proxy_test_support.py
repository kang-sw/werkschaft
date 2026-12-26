"""Shared fake daemon, proxy client, and base test case for launcher proxy tests."""

import io
import json
import os
from pathlib import Path
import socket
import stat
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest import mock

TESTS_DIR = Path(__file__).resolve().parent
if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

from launcher_test_support import LAUNCHER_PATH, load_launcher


FAKE_RUNTIME = """#!/usr/bin/env python3
import json, os, sys, time
args = sys.argv[1:]
cache = os.environ["WS_CACHE_HOME"]
daemon_dir = os.path.join(cache, "dashboard")
with open(os.path.join(cache, "fake-runtime.log"), "a", encoding="utf-8") as log:
    log.write(json.dumps({"exe": sys.argv[0], "args": args, "env_marker": os.environ.get("FAKE_MARKER", ""), "holder_python": os.environ.get("WS_MCP_HOLDER_PYTHON")}) + "\\n")
if args[:1] == ["daemon-start"]:
    try:
        target = json.load(open(os.path.join(cache, "fake-daemon.json"), encoding="utf-8"))
    except OSError:
        print("daemon-start: no fake daemon to point at", file=sys.stderr)
        sys.exit(1)
    if target.get("fail"):
        print("daemon-start: told to fail", file=sys.stderr)
        sys.exit(1)
    os.makedirs(daemon_dir, exist_ok=True)
    with open(os.path.join(daemon_dir, "endpoint.json"), "w", encoding="utf-8") as fh:
        json.dump({"port": target["port"], "pid": 4242, "version": target["version"], "token": target["token"], "started_at": "2026-11-10T00:00:00Z"}, fh)
    print(json.dumps({"outcome": "started", "port": target["port"]}))
    sys.exit(0)
if args == ["serve", "--stdio"]:
    for line in sys.stdin:
        msg = json.loads(line)
        with open(os.path.join(cache, "fake-runtime.log"), "a", encoding="utf-8") as log:
            log.write(json.dumps({"recv": msg.get("method"), "id": msg.get("id")}) + "\\n")
        if "id" in msg and "method" in msg:
            print(json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": {"served_by": "direct", "method": msg["method"]}}), flush=True)
    sys.exit(0)
if args[:2] == ["mailbox", "wait"]:
    print(json.dumps({"served_by": "direct", "args": args[2:]}))
    sys.exit(3)
sys.exit(2)
"""


def run_fake_runtime_under_python(real_run):
    """Windows cannot exec FAKE_RUNTIME's shebang: run it under this interpreter."""
    shebang = FAKE_RUNTIME.split("\n", 1)[0].encode()

    def run(args, *rest, **kwargs):
        if isinstance(args, (list, tuple)) and args:
            try:
                with open(args[0], "rb") as fh:
                    if fh.read(len(shebang)) == shebang:
                        args = [sys.executable, *args]
            except OSError:
                pass
        return real_run(args, *rest, **kwargs)
    return run


class FakeDaemon:
    """The daemon's side of /health and the MCP route, on a loopback port."""

    def __init__(self, *, version="0.48.16", build_time=2_000_000_000_000, name="daemon", refuse_reason="", slow_methods=(), slow_seconds=30.0, lan=False, cli_exit_code=7, content_hash="", drop_mcp=False, health_status=200, health_version=True):
        self.version = version
        self.health_status = health_status
        self.health_version = health_version
        self.build_time = build_time
        # content_hash: reported in /health when set. drop_mcp: an accepted
        # MCP stream is closed at once, as a daemon in a crash loop would.
        self.content_hash = content_hash
        self.drop_mcp = drop_mcp
        self.slow_seconds = slow_seconds
        self.name = name
        self.refuse_reason = refuse_reason
        self.slow_methods = set(slow_methods)
        self.lan = lan
        # None: the final frame carries no exit_code at all.
        self.cli_exit_code = cli_exit_code
        self.token = "f" * 64
        self.hellos = []
        self.requests = []  # (method, id) per hosted request
        self.conns = []
        self.lock = threading.Lock()
        self.listener = socket.socket()
        self.listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        self.listener.bind(("127.0.0.1", 0))
        self.listener.listen(8)
        self.port = self.listener.getsockname()[1]
        self.closed = False
        self.accept_thread = threading.Thread(target=self.accept_loop, daemon=True)
        self.accept_thread.start()

    def endpoint(self):
        return {"port": self.port, "pid": 4242, "version": self.version, "token": self.token, "started_at": "2026-11-10T00:00:00Z"}

    def write_endpoint(self, daemon_dir: Path):
        daemon_dir.mkdir(parents=True, exist_ok=True)
        (daemon_dir / "endpoint.json").write_text(json.dumps(self.endpoint()), encoding="utf-8")

    def accept_loop(self):
        while not self.closed:
            try:
                conn, _ = self.listener.accept()
            except OSError:
                return
            with self.lock:
                self.conns.append(conn)
            threading.Thread(target=self.handle, args=(conn,), daemon=True).start()

    def handle(self, conn):
        reader = conn.makefile("rb")
        try:
            head = reader.readline().decode()
            headers = {}
            while True:
                line = reader.readline()
                if not line or line == b"\r\n":
                    break
                key, _, value = line.decode().partition(":")
                headers[key.strip().lower()] = value.strip()
            parts = head.split()
            path = parts[1] if len(parts) > 1 else ""
            if path == "/health":
                health = {"service": "ws-dashboard", "version": self.version, "pid": 4242, "port": self.port, "started_at": "x", "lan": self.lan, "build_time": self.build_time}
                if self.content_hash:
                    health["content_hash"] = self.content_hash
                if not self.health_version:
                    health.pop("version")
                body = json.dumps(health).encode()
                conn.sendall(f"HTTP/1.1 {self.health_status} Test\r\n".encode() + b"Content-Type: application/json\r\nContent-Length: " + str(len(body)).encode() + b"\r\nConnection: close\r\n\r\n" + body)
                return
            if path != "/mcp":
                conn.sendall(b"HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n")
                return
            if headers.get("authorization") != "Bearer " + self.token:
                conn.sendall(b"HTTP/1.1 401 Unauthorized\r\nContent-Length: 0\r\n\r\n")
                return
            if headers.get("upgrade") != "ws-mcp":
                conn.sendall(b"HTTP/1.1 426 Upgrade Required\r\nContent-Length: 0\r\n\r\n")
                return
            conn.sendall(b"HTTP/1.1 101 Switching Protocols\r\nUpgrade: ws-mcp\r\nConnection: Upgrade\r\n\r\n")
            hello = json.loads(reader.readline())
            with self.lock:
                self.hellos.append(hello)
            if self.refuse_reason:
                conn.sendall(json.dumps({"ok": False, "reason": self.refuse_reason}).encode() + b"\n")
                return
            conn.sendall(json.dumps({"ok": True, "version": self.version, "pid": 4242}).encode() + b"\n")
            if hello.get("mode") == "cli":
                self.serve_cli(conn, hello)
                return
            if self.drop_mcp:
                return
            self.serve_mcp(conn, reader, hello)
        except (OSError, ValueError):
            return
        finally:
            try:
                reader.close()
                conn.close()
            except OSError:
                pass

    def serve_cli(self, conn, hello):
        conn.sendall(json.dumps({"stream": "stderr", "data": "fake: waiting\n"}).encode() + b"\n")
        result = {"served_by": self.name, "args": hello["argv"][2:], "owner_pid": hello["owner_pid"]}
        final = {"final": True, "data": json.dumps(result) + "\n"}
        if self.cli_exit_code is not None:
            final["exit_code"] = self.cli_exit_code
        conn.sendall(json.dumps(final).encode() + b"\n")

    def serve_mcp(self, conn, reader, hello):
        while True:
            line = reader.readline()
            if not line:
                return
            msg = json.loads(line)
            method = msg.get("method")
            with self.lock:
                self.requests.append((method, msg.get("id")))
            if method == "notify-me":
                conn.sendall(json.dumps({"jsonrpc": "2.0", "method": "notifications/message", "params": {"from": self.name}}).encode() + b"\n")
            if "id" not in msg or method is None:
                continue
            if method in self.slow_methods:
                time.sleep(self.slow_seconds)
            result = {"served_by": self.name, "method": method}
            if method == "initialize":
                result["serverInfo"] = {"name": "ws", "version": self.version}
            if method == "tools/list":
                result["tools"] = [{"name": "runtime.read"}] + ([{"name": "extra.tool"}] if self.version != "0.48.16" else [])
            if method == "whoami":
                result["allowed"] = hello["env"].get("WS_MCP_ALLOWED_TOOLS", "")
            conn.sendall(json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": result}).encode() + b"\n")

    def close(self):
        self.closed = True
        # shutdown wakes the blocked accept, so the port really closes now
        # rather than when that accept returns.
        for closer in (lambda: self.listener.shutdown(socket.SHUT_RDWR), self.listener.close):
            try:
                closer()
            except OSError:
                pass
        self.accept_thread.join(2)
        with self.lock:
            conns = list(self.conns)
        for conn in conns:
            try:
                conn.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
            try:
                conn.close()
            except OSError:
                pass


class ProxyClient:
    """A client of proxy_serve over pipes, run on its own thread."""

    def __init__(self, launcher, link, argv=("serve", "--stdio")):
        r_in, w_in = os.pipe()
        r_out, w_out = os.pipe()
        self.stdin = os.fdopen(r_in, "rb")
        self.stdout = os.fdopen(w_out, "wb", buffering=0)
        self.writer = os.fdopen(w_in, "wb", buffering=0)
        self.reader = os.fdopen(r_out, "rb")
        self.stderr = io.StringIO()
        self.result = {}
        self.thread = threading.Thread(
            target=lambda: self.result.__setitem__("code", launcher.proxy_serve(link, list(argv), self.stdin, self.stdout, self.stderr)),
            daemon=True,
        )
        self.thread.start()
        self.next_id = 0

    def send(self, method, *, notification=False, params=None):
        msg = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            msg["params"] = params
        if not notification:
            self.next_id += 1
            msg["id"] = self.next_id
        self.writer.write(json.dumps(msg).encode() + b"\n")
        return msg.get("id")

    def recv(self, timeout=5.0):
        box = {}

        def read():
            box["line"] = self.reader.readline()

        t = threading.Thread(target=read, daemon=True)
        t.start()
        t.join(timeout)
        if t.is_alive() or not box.get("line"):
            raise AssertionError("no line from the proxy within the timeout")
        return json.loads(box["line"])

    def close_stdin(self):
        try:
            self.writer.close()
        except OSError:
            pass

    def close(self, timeout=5.0):
        self.close_stdin()
        self.thread.join(timeout)
        if self.thread.is_alive():
            raise AssertionError("proxy_serve did not return after stdin closed")
        for stream in (self.stdin, self.stdout, self.reader):
            stream.close()
        return self.result.get("code")


class RecordingStream:
    """A stream stub that records writes and whether it was closed."""

    def __init__(self) -> None:
        self.writes: list[bytes] = []
        self.closed = False

    def write(self, data: bytes) -> None:
        self.writes.append(data)

    def close(self) -> None:
        self.closed = True


# run_main's default: capture sys.stderr (distinct from an explicit None stream).
_CAPTURED = object()


class LauncherProxyBase(unittest.TestCase):
    """Common setup, fake daemon/starter helpers, and main() harness."""

    def setUp(self):
        self.launcher = load_launcher()
        # Exercise exhaustion without spending the production 75s per test.
        self.launcher.DAEMON_RETRY_SECONDS = 0.3
        self.launcher.DAEMON_RETRY_POLL_SECONDS = 0.05
        self.launcher.DAEMON_SWAP_GRACE_SECONDS = 0.02
        # Prevent proxy_cli tests from spawning leaked POSIX parent-watch daemon threads.
        watch_patcher = mock.patch.object(self.launcher, "watch_parent_exit")
        watch_patcher.start()
        self.addCleanup(watch_patcher.stop)
        # 4242 is a protocol fixture PID, never an admission probe of the PC.
        patcher = mock.patch.object(self.launcher, "endpoint_process_alive", return_value=False)
        patcher.start()
        self.addCleanup(patcher.stop)
        for name in ("Popen", "call"):
            patcher = mock.patch.object(subprocess, name, side_effect=AssertionError("unexpected executable spawn"))
            patcher.start()
            self.addCleanup(patcher.stop)
        patcher = mock.patch.object(subprocess, "run", side_effect=self.fake_starter)
        patcher.start()
        self.addCleanup(patcher.stop)
        # Keep proxy tests focused on coordination; protocol/process ownership
        # has its own real-child tests.
        def starter(argv, env, budget, os_name, release):
            release()
            return subprocess.run(argv, env=env, timeout=budget), mock.Mock(poll=lambda: 0)
        patcher = mock.patch.object(self.launcher, "run_daemon_starter", side_effect=starter)
        patcher.start()
        self.addCleanup(patcher.stop)
        # host_os/host_arch otherwise ask platform, which may invoke cmd /c ver.
        for name, value in (("host_os", "windows" if os.name == "nt" else "linux"), ("host_arch", "amd64")):
            patcher = mock.patch.object(self.launcher, name, return_value=value)
            patcher.start()
            self.addCleanup(patcher.stop)
        self.tmp = tempfile.TemporaryDirectory(prefix="ws-launcher-proxy.")
        self.addCleanup(self.tmp.cleanup)
        # Resolved: the launcher reports real paths, and macOS's temp dir
        # is a /var symlink to /private/var.
        self.root = Path(self.tmp.name).resolve()
        self.cache = self.root / "cache"
        self.cache.mkdir()
        self.daemon_dir = self.cache / "dashboard"
        self.binary = self.root / "ws-mcp-0.48.16-abcdef123456"
        self.binary.write_text(FAKE_RUNTIME, encoding="utf-8")
        self.binary.chmod(self.binary.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)
        os.utime(self.binary, ns=(2_000_000_000_000_000_000, 2_000_000_000_000_000_000))  # build time 2_000_000_000_000 ms
        self.launcher.write_runtime_metadata(self.binary, {"version": "0.48.16"})
        self.env = {
            "PATH": os.environ.get("PATH", ""),
            "HOME": str(self.root),
            "WS_CACHE_HOME": str(self.cache),
            "WS_MCP_ALLOWED_TOOLS": "runtime.read,todo.list",
            "WS_RSRC_ROOT": str(self.root / "rsrc"),
            "WS_MCP_PROJECT_ROOT": str(self.root / "project"),
            "FAKE_MARKER": "from-launcher",
        }
        self.daemons = []

    def tearDown(self):
        for daemon in self.daemons:
            daemon.close()

    def fake_starter(self, args, **kwargs):
        self.assertEqual(args[1], "daemon-start", "only a permitted daemon starter may execute")
        with (self.cache / "fake-runtime.log").open("a", encoding="utf-8") as log:
            log.write(json.dumps({"exe": args[0], "args": args[1:], "env_marker": kwargs["env"].get("FAKE_MARKER", ""),
                                  "holder_python": kwargs["env"].get("WS_MCP_HOLDER_PYTHON")}) + "\n")
        target = json.loads((self.cache / "fake-daemon.json").read_text(encoding="utf-8"))
        if target.get("fail"):
            return subprocess.CompletedProcess(args, 1, "", "daemon-start: told to fail")
        self.daemon_dir.mkdir(parents=True, exist_ok=True)
        (self.daemon_dir / "endpoint.json").write_text(json.dumps(dict(target, pid=4242)), encoding="utf-8")
        return subprocess.CompletedProcess(args, 0, json.dumps({"outcome": "started"}) + "\n", "")

    def daemon(self, **kwargs):
        daemon = FakeDaemon(**kwargs)
        self.daemons.append(daemon)
        return daemon

    def point_start_at(self, daemon=None, *, fail=False):
        """What the fake daemon-start writes into endpoint.json."""
        payload = {"fail": True} if fail else {"port": daemon.port, "token": daemon.token, "version": daemon.version}
        (self.cache / "fake-daemon.json").write_text(json.dumps(payload), encoding="utf-8")

    def link(self, **kwargs):
        kwargs.setdefault("answer_budget", 1.0)
        kwargs.setdefault("start_budget", 3.0)
        return self.launcher.DaemonLink(self.binary, "0.48.16", "linux", self.env, **kwargs)

    def wait_for_hello(self, daemon, timeout=5.0):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if daemon.hellos:
                return
            time.sleep(0.02)
        raise AssertionError("the proxy never reconnected to the successor")

    def runtime_log(self):
        path = self.cache / "fake-runtime.log"
        if not path.is_file():
            return []
        return [json.loads(line) for line in path.read_text(encoding="utf-8").splitlines() if line]

    def daemon_start_entries(self):
        log = self.cache / "fake-runtime.log"
        entries = [json.loads(line) for line in log.read_text(encoding="utf-8").splitlines()]
        return [e for e in entries if e.get("args", [])[:1] == ["daemon-start"]]

    def run_main(self, argv, *, input_text="", input_encoding="utf-8", stdin_tty=False, stdin_buffer=None, forbid_install=False, allow_build=False, local_devenv=False, allow_lifecycle=False, lifecycle_code=0, stderr_stream=_CAPTURED):
        """stderr_stream replaces the captured sys.stderr, None included (the returned stderr bytes are then empty)."""
        stdout = io.TextIOWrapper(io.BytesIO(), encoding="utf-8")
        stderr = io.TextIOWrapper(io.BytesIO(), encoding="utf-8")
        env = dict(self.env, WS_MCP_RUNTIME_DIR=str(self.root), WS_MCP_LAUNCHER_DIRECT="1")

        class TtyStdin(io.TextIOWrapper):
            def isatty(self):
                return True

        stdin_class = TtyStdin if stdin_tty else io.TextIOWrapper
        with mock.patch.dict(os.environ, env, clear=True), \
             mock.patch.object(sys, "argv", [str(LAUNCHER_PATH), *argv]), \
             mock.patch.object(sys, "stdin", stdin_class(stdin_buffer if stdin_buffer is not None else io.BytesIO(input_text.encode("utf-8")), encoding=input_encoding)), \
             mock.patch.object(sys, "stdout", stdout), mock.patch.object(sys, "stderr", stderr if stderr_stream is _CAPTURED else stderr_stream), \
             mock.patch.object(self.launcher, "detect_project_root"), \
             mock.patch.object(self.launcher, "local_devenv_runtime_enabled", return_value=local_devenv), \
             mock.patch.object(self.launcher, "read_runtime_contract", return_value={"plugin_version": "0.48.16"}), \
             mock.patch.object(self.launcher, "runtime_binary_name", return_value=self.binary.name), \
             mock.patch.multiple(self.launcher.subprocess, run=mock.DEFAULT, Popen=mock.DEFAULT, call=mock.DEFAULT) as processes, \
             mock.patch.multiple(self.launcher.os, execv=mock.DEFAULT, execve=mock.DEFAULT, execvpe=mock.DEFAULT) as execs, \
             mock.patch.object(self.launcher, "install_runtime", side_effect=AssertionError("unexpected repair")) if forbid_install else mock.patch.object(self.launcher, "note"):
            if allow_lifecycle:
                processes["run"].return_value = subprocess.CompletedProcess([], lifecycle_code, '{"outcome":"failed"}\n' if lifecycle_code else '{"outcome":"replaced"}\n', "starter failed" if lifecycle_code else "")
            if allow_build:
                def build_timeout(command, **kwargs):
                    if command[0] == "fake-go":
                        raise self.launcher.subprocess.TimeoutExpired(command, 0.05)
                    self.assertEqual(command[0], sys.executable)
                    self.assertTrue(command[1].endswith("generate-package-assets.py"))
                    return subprocess.CompletedProcess(command, 0)
                processes["run"].side_effect = build_timeout
            code = self.launcher.main()
            for name, process in processes.items():
                if allow_build and name == "run":
                    self.assertTrue(process.called)
                    commands = [call.args[0][0] for call in process.call_args_list]
                    self.assertGreaterEqual(len(commands), 2)
                    self.assertEqual(len(commands) % 2, 0)
                    self.assertEqual(commands[::2], [sys.executable] * (len(commands) // 2))
                    self.assertEqual(commands[1::2], ["fake-go"] * (len(commands) // 2))
                    for call in process.call_args_list:
                        self.assertEqual(call.kwargs["timeout"], self.launcher.RUNTIME_BUILD_TIMEOUT)
                elif allow_lifecycle and name == "run":
                    process.assert_called_once()
                    self.assertEqual(process.call_args.args[0][1:], argv)
                else:
                    process.assert_not_called()
            for process in execs.values():
                process.assert_not_called()
        stdout.flush()
        stderr.flush()
        return code, stdout.buffer.getvalue(), stderr.buffer.getvalue()
