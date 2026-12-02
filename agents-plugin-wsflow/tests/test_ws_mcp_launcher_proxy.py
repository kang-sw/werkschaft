"""The launcher as a proxy to the daemon-hosted MCP server.

A fake daemon speaks the daemon's side of the MCP route (the /health answer,
the HTTP Upgrade, the hello and accept lines, then newline JSON-RPC) and a
fake runtime binary plays `daemon-start`, direct `serve --stdio`, and direct
`mailbox wait`, so each path the launcher takes is observable without a Go
build: daemon present, absent, unanswering, cross-minor, replaced under a
live session, and gone with no successor.
"""

import io
import json
import os
from pathlib import Path
import socket
import sys
import tempfile
import time
import unittest
from unittest import mock

TESTS_DIR = Path(__file__).resolve().parent
if str(TESTS_DIR) not in sys.path:
    sys.path.insert(0, str(TESTS_DIR))

from launcher_proxy_test_support import (
    LauncherProxyBase,
    ProxyClient,
    RecordingStream,
    load_launcher,
)


class LauncherProxyTest(LauncherProxyBase):
    # --- the paths before traffic -------------------------------------------------

    def test_a_present_daemon_hosts_the_session_without_running_the_binary(self):
        daemon = self.daemon()
        daemon.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link())
        init_id = client.send("initialize", params={"clientInfo": {"name": "t"}})
        self.assertEqual(client.recv()["id"], init_id)
        client.send("notifications/initialized", notification=True)
        client.send("whoami")
        answer = client.recv()
        self.assertEqual(answer["result"]["served_by"], "daemon")
        self.assertEqual(answer["result"]["allowed"], "runtime.read,todo.list")
        client.send("notify-me")
        self.assertEqual(client.recv()["method"], "notifications/message")
        self.assertEqual(client.recv()["id"], 3)
        self.assertEqual(client.close(), 0)
        hello = daemon.hellos[0]
        self.assertEqual(hello["protocol"], 1)
        self.assertEqual(hello["mode"], "mcp")
        self.assertEqual(hello["argv"], ["serve", "--stdio"])
        self.assertEqual(hello["owner_pid"], os.getpid())
        self.assertEqual(hello["project_root"], str(self.root / "project"))
        self.assertEqual(hello["env"]["FAKE_MARKER"], "from-launcher")
        self.assertEqual(hello["version"], "0.48.16")
        self.assertEqual(hello["cwd"], os.getcwd())
        self.assertEqual(self.runtime_log(), [], "the runtime binary ran although a daemon was present")
        self.assertEqual(client.stderr.getvalue(), "")

    def test_an_absent_daemon_is_started_from_the_staged_copy_then_hosts(self):
        daemon = self.daemon()
        self.point_start_at(daemon)
        client = ProxyClient(self.launcher, self.link())
        client.send("initialize")
        self.assertEqual(client.recv()["result"]["served_by"], "daemon")
        self.assertEqual(client.close(), 0)
        runs = self.runtime_log()
        self.assertEqual(len(runs), 1)
        staged = self.daemon_dir / "bin" / self.launcher.staged_daemon_name(self.binary)
        self.assertEqual(runs[0]["exe"], str(staged), "daemon-start must run from the staged copy, not the plugin binary")
        self.assertEqual(runs[0]["args"], ["daemon-start", "--build-time", "2000000000000"])
        self.assertEqual(runs[0]["env_marker"], "from-launcher")
        self.assertEqual(self.launcher.read_runtime_metadata(staged)["version"], "0.48.16")
        self.assertEqual(sorted(p.name for p in (self.daemon_dir / "bin").iterdir()), sorted([staged.name, staged.name + ".metadata.json"]))

    def test_only_an_older_numeric_core_is_replaced(self):
        for version, build_time, want_start in [("0.48.15", 5000, True), ("0.48.16", 1999999999999, False), ("0.48.16", 2000000000000, False), ("0.48.16-dev", 1, False), ("0.48.16-dev", 2000000000000, False), ("0.48.20", 1, False)]:
            with self.subTest(version=version, build_time=build_time):
                health = {"version": version, "build_time": build_time}
                self.assertEqual(self.link().needs_start(health), want_start)

    def test_a_newer_same_minor_daemon_with_extra_tools_is_accepted(self):
        daemon = self.daemon(version="0.48.20")
        daemon.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link())
        client.send("tools/list")
        self.assertEqual([t["name"] for t in client.recv()["result"]["tools"]], ["runtime.read", "extra.tool"])
        self.assertEqual(client.close(), 0)
        self.assertEqual(self.runtime_log(), [])

    def test_a_cross_minor_daemon_errors_without_a_second_server(self):
        daemon = self.daemon(version="0.49.0")
        daemon.write_endpoint(self.daemon_dir)
        stderr = io.StringIO()
        code = self.launcher.proxy_serve(self.link(), ["serve", "--stdio"], io.BytesIO(), io.BytesIO(), stderr)
        self.assertEqual(code, 1)
        self.assertIn("dashboard daemon not reachable", stderr.getvalue())
        self.assertIn("the shared daemon is version 0.49.0, a newer minor than this plugin (0.48.16); "
                      "update this plugin and restart this session", stderr.getvalue())
        self.assertEqual(self.runtime_log(), [])
        self.assertEqual(stderr.getvalue().count("\n"), 1)
        self.assertEqual(daemon.hellos, [])

    def test_a_newer_minor_daemon_fails_requests_at_once_until_a_same_minor_one_returns(self):
        # A budget no assertion below could meet: every failure must be at once.
        self.launcher.DAEMON_RETRY_SECONDS = 30.0
        newer = self.daemon(name="newer", version="0.49.0")
        newer.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link())
        started = time.monotonic()
        init_id = client.send("initialize")
        answer = client.recv()
        self.assertLess(time.monotonic() - started, 2.0)
        self.assertEqual(answer["id"], init_id)
        self.assertEqual(answer["error"]["code"], -32000)
        self.assertIn("a newer minor than this plugin (0.48.16); update this plugin and restart this session",
                      answer["error"]["message"])
        # Recovery keeps probing every poll, but the reason is logged once.
        time.sleep(0.5)
        self.assertEqual(client.stderr.getvalue().count("newer minor"), 1, client.stderr.getvalue())
        self.assertEqual(newer.hellos, [], "a newer minor is refused before any hello")
        same = self.daemon(name="same")
        same.write_endpoint(self.daemon_dir)
        self.wait_for_hello(same)
        # The hello lands before the proxy takes the stream: a ping in that
        # window still fails fast, so retry until the reconnect completes.
        deadline = time.monotonic() + 2.0
        while True:
            ping_id = client.send("ping")
            answer = client.recv()
            self.assertEqual(answer["id"], ping_id)
            if "result" in answer or time.monotonic() >= deadline:
                break
            self.assertIn("newer minor", answer["error"]["message"])
            time.sleep(0.05)
        self.assertEqual(answer["result"]["served_by"], "same")
        self.assertEqual(client.close(), 0)
        self.assertEqual(self.runtime_log(), [], "an older plugin never starts or replaces a newer daemon")

    def test_a_newer_minor_successor_mid_session_fails_requests_at_once(self):
        self.launcher.DAEMON_RETRY_SECONDS = 30.0
        old = self.daemon(name="old")
        old.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link())
        client.send("initialize")
        client.recv()
        newer = self.daemon(name="newer", version="0.49.0")
        newer.write_endpoint(self.daemon_dir)
        old.close()
        deadline = time.monotonic() + 5.0
        while "newer minor" not in client.stderr.getvalue() and time.monotonic() < deadline:
            time.sleep(0.02)
        started = time.monotonic()
        ping_id = client.send("ping")
        answer = client.recv()
        self.assertLess(time.monotonic() - started, 2.0)
        self.assertEqual(answer["id"], ping_id)
        self.assertIn("update this plugin and restart this session", answer["error"]["message"])
        self.assertEqual(client.close(), 1)
        self.assertEqual(newer.hellos, [])
        self.assertEqual(self.runtime_log(), [])

    def test_a_refused_hello_errors_without_exe_fallback(self):
        daemon = self.daemon(refuse_reason="hello carries no WS_RSRC_ROOT")
        daemon.write_endpoint(self.daemon_dir)
        stderr = io.StringIO()
        self.assertEqual(self.launcher.proxy_serve(self.link(), ["serve", "--stdio"], io.BytesIO(), io.BytesIO(), stderr), 1)
        self.assertIn("hello carries no WS_RSRC_ROOT", stderr.getvalue())
        self.assertEqual(self.runtime_log(), [])

    def test_an_unanswering_daemon_errors_within_the_budget(self):
        silent = socket.socket()
        silent.bind(("127.0.0.1", 0))
        silent.listen(1)
        self.addCleanup(silent.close)
        self.daemon_dir.mkdir(parents=True)
        (self.daemon_dir / "endpoint.json").write_text(json.dumps({"port": silent.getsockname()[1], "pid": 1, "version": "0.48.16", "token": "t" * 64}), encoding="utf-8")
        self.point_start_at(fail=True)
        stderr = io.StringIO()
        started = time.monotonic()
        self.assertEqual(self.launcher.proxy_serve(self.link(answer_budget=0.5), ["serve", "--stdio"], io.BytesIO(), io.BytesIO(), stderr), 1)
        # The answer budget alone: a wedged daemon holds the lock, so a start
        # would only add the whole start budget before the same fallback.
        self.assertLess(time.monotonic() - started, 2.0)
        self.assertIn("dashboard daemon not reachable", stderr.getvalue())
        self.assertIn("did not answer within 0s", stderr.getvalue())
        self.assertEqual(self.runtime_log(), [], "no daemon-start against a daemon that is alive but wedged")

    def test_a_start_that_leaves_the_older_daemon_answering_errors(self):
        # M1: daemon-start reports success, but the daemon answering is still
        # the older numeric core (it refused to stop, or won the lock race). The
        # launcher must not settle on it.
        old = self.daemon(version="0.48.15", build_time=1_000_000_000_000)
        old.write_endpoint(self.daemon_dir)
        self.point_start_at(old)
        stderr = io.StringIO()
        self.assertEqual(self.launcher.proxy_serve(self.link(), ["serve", "--stdio"], io.BytesIO(), io.BytesIO(), stderr), 1)
        self.assertIn("was not replaced", stderr.getvalue())
        self.assertEqual([r["args"][0] for r in self.runtime_log()], ["daemon-start"])
        self.assertEqual(old.hellos, [], "the older daemon never hosted the session")

    def test_a_same_version_daemon_of_the_same_content_is_kept_whatever_its_build_time(self):
        # Ordinary equal-core startup never authorizes replacement.
        digest = self.launcher.sha256_file(self.binary)
        same = self.daemon(build_time=1_000_000_000_000, content_hash=digest)
        same.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link())
        client.send("initialize")
        self.assertEqual(client.recv()["result"]["served_by"], "daemon")
        self.assertEqual(client.close(), 0)
        self.assertEqual(self.runtime_log(), [], "same content: no replacement")
        link = self.link()
        self.assertFalse(link.needs_start({"version": "0.48.16", "build_time": 1_000_000_000_000, "content_hash": digest}))
        self.assertFalse(link.needs_start({"version": "0.48.16", "build_time": 1_000_000_000_000, "content_hash": "0" * 64}), "different content: kept")
        self.assertFalse(link.needs_start({"version": "0.48.16", "build_time": 1_000_000_000_000}), "missing hash: kept")
        self.assertFalse(link.needs_start({"version": "0.48.16", "build_time": 2_000_000_000_000, "content_hash": "0" * 64}), "an equal build is never replaced")
        self.assertFalse(link.needs_start({"version": "0.48.17", "build_time": 1, "content_hash": "0" * 64}), "a newer version is never replaced")

    def test_a_dev_daemon_at_the_contract_core_is_kept_for_a_newer_build(self):
        # Suffixes and hashes do not authorize equal-core replacement.
        digest = self.launcher.sha256_file(self.binary)
        link = self.link()
        self.assertFalse(link.needs_start({"version": "0.48.16-dev", "build_time": 1_000_000_000_000, "content_hash": "0" * 64}), "-dev daemon, older build of other content: kept")
        self.assertFalse(link.needs_start({"version": "0.48.16-dev", "build_time": 1_000_000_000_000, "content_hash": digest}), "-dev daemon of the same content: kept")
        self.assertFalse(link.needs_start({"version": "0.48.16", "build_time": 1_000_000_000_000, "content_hash": digest}), "same version, same content: kept")
        self.assertTrue(link.needs_start({"version": "0.48.15-dev", "build_time": 3_000_000_000_000, "content_hash": "0" * 64}), "an older core: replaced")
        self.assertFalse(link.needs_start({"version": "0.48.17-dev", "build_time": 1, "content_hash": "0" * 64}), "a newer core: kept")

    def test_a_dev_daemon_that_daemon_start_keeps_is_used_not_fallen_back_from(self):
        # A bare release runtime directly reuses an equal-core dev daemon.
        dev = self.daemon(version="0.48.16-dev", build_time=1_000_000_000_000, content_hash="0" * 64)
        dev.write_endpoint(self.daemon_dir)
        self.point_start_at(dev)
        client = ProxyClient(self.launcher, self.link())
        client.send("initialize")
        self.assertEqual(client.recv()["result"]["served_by"], "daemon")
        self.assertEqual(client.close(), 0)
        self.assertEqual(self.runtime_log(), [])
        self.assertEqual(len(dev.hellos), 1)

    # --- the paths under traffic --------------------------------------------------

    def test_a_replaced_daemon_is_reconnected_with_initialize_replayed(self):
        old = self.daemon(name="old")
        old.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link())
        init_id = client.send("initialize", params={"capabilities": {}})
        self.assertEqual(client.recv()["id"], init_id)
        client.send("notifications/initialized", notification=True)
        ping_id = client.send("ping")
        self.assertEqual(client.recv()["id"], ping_id)
        # The successor is up before the old daemon drops the connection.
        new = self.daemon(name="new", build_time=2_000_000_000_001)
        new.write_endpoint(self.daemon_dir)
        old.close()
        self.wait_for_hello(new)
        ping_id = client.send("ping")
        answer = client.recv()
        self.assertEqual(answer["id"], ping_id)
        self.assertEqual(answer["result"]["served_by"], "new")
        self.assertEqual(client.close(), 0)
        replayed = [m for m, _ in new.requests]
        self.assertEqual(replayed[:2], ["initialize", "notifications/initialized"])
        self.assertTrue(str(new.requests[0][1]).startswith("ws-mcp-launcher-replay-"), new.requests[0])
        self.assertEqual(new.hellos[0]["owner_pid"], os.getpid())
        self.assertEqual(self.runtime_log(), [], "a reconnect to a successor must not run the binary")

    def test_a_replaced_daemon_errors_the_requests_in_flight(self):
        old = self.daemon(name="old", slow_methods={"slow"})
        old.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link())
        client.send("initialize")
        client.recv()
        slow_id = client.send("slow")
        time.sleep(0.2)
        new = self.daemon(name="new", build_time=2_000_000_000_001)
        new.write_endpoint(self.daemon_dir)
        old.close()
        answer = client.recv()
        self.assertEqual(answer["id"], slow_id)
        self.assertEqual(answer["error"]["code"], -32000)
        self.assertEqual(answer["error"]["message"], "dashboard daemon not reachable; the request did not complete")
        # Lost calls fail immediately, before recovery. Wait for the successor
        # before expecting the ping to succeed; unsent calls wait during the gap.
        self.wait_for_hello(new)
        # The replayed initialize answer is dropped: the next line is the ping's.
        ping_id = client.send("ping")
        answer = client.recv()
        self.assertEqual(answer["id"], ping_id)
        self.assertEqual(answer["result"]["served_by"], "new")
        self.assertEqual(client.close(), 0)
        self.assertEqual([m for m, _ in old.requests].count("slow"), 1)
        self.assertNotIn("slow", [m for m, _ in new.requests])

    def test_a_daemon_that_dies_with_no_successor_is_restarted(self):
        old = self.daemon(name="old")
        old.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link(answer_budget=0.02))
        self.addCleanup(client.close)
        client.send("initialize")
        client.recv()
        new = self.daemon(name="new", build_time=2_000_000_000_001)
        self.point_start_at(new)  # daemon-start will point the endpoint at it
        old.close()
        self.wait_for_hello(new)
        client.send("ping")
        self.assertEqual(client.recv()["result"]["served_by"], "new")
        self.assertEqual(client.close(), 0)
        self.assertEqual([r["args"][0] for r in self.runtime_log()], ["daemon-start"])
        self.assertEqual([m for m, _ in new.requests][:1], ["initialize"])

    def test_three_quick_closes_never_spawn_exe_and_can_recover(self):
        daemon = self.daemon(drop_mcp=True)
        daemon.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link())
        init_id = client.send("initialize")
        lost = client.recv(timeout=10.0)
        self.assertEqual(lost["id"], init_id)
        self.assertEqual(lost["error"]["code"], -32000)
        deadline = time.monotonic() + 12
        while len(daemon.hellos) < 3 and time.monotonic() < deadline:
            ping_id = client.send("side-effect")
            answer = client.recv(timeout=3.0)
            self.assertEqual(answer["id"], ping_id)
            self.assertIn("dashboard daemon not reachable", answer["error"]["message"])
            time.sleep(0.1)
        self.assertGreaterEqual(len(daemon.hellos), 3)
        self.assertEqual(self.runtime_log(), [])
        healthy = self.daemon(name="recovered")
        healthy.write_endpoint(self.daemon_dir)
        self.wait_for_hello(healthy)
        ping_id = client.send("ping")
        self.assertEqual(client.recv()["id"], ping_id)
        self.assertEqual(client.close(), 0)
        self.assertNotIn("side-effect", [method for method, _ in healthy.requests])
        self.assertEqual(self.runtime_log(), [])

    def test_reconnect_failure_fails_requests_without_replaying_side_effects(self):
        old = self.daemon(name="old", slow_methods={"slow"})
        old.write_endpoint(self.daemon_dir)
        self.point_start_at(fail=True)
        client = ProxyClient(self.launcher, self.link(start_budget=1.0))
        client.send("initialize")
        client.recv()
        client.send("notifications/initialized", notification=True)
        slow_id = client.send("slow")
        time.sleep(0.2)
        old.close()
        lost = client.recv(timeout=10.0)
        self.assertEqual(lost["id"], slow_id)
        self.assertIn("error", lost)
        client.send("ping")
        answer = client.recv(timeout=10.0)
        self.assertEqual(answer["id"], client.next_id)
        self.assertIn("dashboard daemon not reachable", answer["error"]["message"])
        self.assertEqual(client.close(), 1)
        self.assertTrue(all(r["args"][0] == "daemon-start" for r in self.runtime_log() if "args" in r))
        self.assertEqual([r for r in self.runtime_log() if "recv" in r], [])

    def test_unsent_tools_list_waits_for_endpoint_after_three_attempts(self):
        self.launcher.DAEMON_RETRY_SECONDS = 3.0
        old = self.daemon(name="old")
        old.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link(allow_start=False))
        client.send("initialize")
        client.recv()
        client.send("notifications/initialized", notification=True)
        (self.daemon_dir / "endpoint.json").unlink()
        successor = self.daemon(name="successor")
        attempts = []
        original = self.launcher.read_daemon_endpoint
        def discover(directory):
            value = original(directory)
            if value is None:
                attempts.append(True)
                if len(attempts) == 3:
                    successor.write_endpoint(directory)
            return value
        with mock.patch.object(self.launcher, "read_daemon_endpoint", side_effect=discover):
            old.close()
            time.sleep(0.1)
            list_id = client.send("tools/list")
            call_id = client.send("tools/call")
            answer = client.recv()
            call_answer = client.recv()
        self.assertEqual(call_answer["id"], call_id)
        self.assertEqual(call_answer["result"]["served_by"], "successor")
        self.assertEqual(answer["id"], list_id)
        self.assertIn("tools", answer["result"])
        self.assertGreaterEqual(len(attempts), 3)
        self.assertEqual([r for r in successor.requests if r[0] == "tools/call"], [("tools/call", call_id)])
        self.assertEqual(client.close(), 0)

    def test_initial_initialize_waits_without_replaying_the_unsent_original(self):
        self.launcher.DAEMON_RETRY_SECONDS = 3.0
        daemon = self.daemon()
        attempts = []
        original = self.launcher.read_daemon_endpoint
        def discover(directory):
            attempts.append(True)
            if len(attempts) == 3:
                daemon.write_endpoint(directory)
            return original(directory)
        with mock.patch.object(self.launcher, "read_daemon_endpoint", side_effect=discover):
            client = ProxyClient(self.launcher, self.link(allow_start=False))
            init_id = client.send("initialize")
            answer = client.recv()
        self.assertEqual(answer["id"], init_id)
        self.assertIn("serverInfo", answer["result"])
        client.send("tools/list")
        self.assertIn("tools", client.recv()["result"])
        self.assertEqual(client.close(), 0)
        self.assertEqual([r for r in daemon.requests if r[0] == "initialize"], [("initialize", init_id)])

    def test_tools_list_exhaustion_keeps_stdio_alive_for_later_reconnect(self):
        old = self.daemon()
        old.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link(allow_start=False))
        client.send("initialize")
        client.recv()
        (self.daemon_dir / "endpoint.json").unlink()
        old.close()
        time.sleep(0.1)
        started = time.monotonic()
        request_id = client.send("tools/list")
        call_id = client.send("tools/call")
        answers = {reply["id"]: reply for reply in (client.recv(), client.recv())}
        self.assertLess(time.monotonic() - started, 0.55, "concurrent calls must not wait two budgets")
        self.assertIn("waited 0.3s", answers[call_id]["error"]["message"])
        answer = answers[request_id]
        self.assertEqual(answer["id"], request_id)
        self.assertEqual(answer["error"]["message"],
                         "dashboard daemon not reachable; request was not sent (waited 0.3s for the dashboard daemon)")
        self.assertTrue(client.thread.is_alive())
        successor = self.daemon(name="successor")
        successor.write_endpoint(self.daemon_dir)
        self.wait_for_hello(successor)
        client.send("tools/list")
        self.assertIn("tools", client.recv()["result"])
        self.assertEqual(client.close(), 0)

    def test_stdin_close_ends_the_session(self):
        daemon = self.daemon()
        daemon.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link())
        client.send("initialize")
        client.recv()
        self.assertEqual(client.close(), 0)
        deadline = time.monotonic() + 3
        while time.monotonic() < deadline and any(not c._closed for c in daemon.conns):
            time.sleep(0.05)
        self.assertTrue(all(c._closed for c in daemon.conns), "the daemon saw the session end")
        self.assertEqual(len(daemon.conns), 2, "one /health probe and one session")

    def test_stdin_close_still_delivers_the_answers_in_flight(self):
        # M6: the client closes its side while a call runs; the proxy
        # half-closes, so the answer still comes through before the end.
        daemon = self.daemon(slow_methods={"slow"}, slow_seconds=0.5)
        daemon.write_endpoint(self.daemon_dir)
        client = ProxyClient(self.launcher, self.link())
        client.send("initialize")
        client.recv()
        slow_id = client.send("slow")
        client.close_stdin()
        answer = client.recv(timeout=5.0)
        self.assertEqual(answer["id"], slow_id)
        self.assertEqual(answer["result"]["served_by"], "daemon")
        client.thread.join(5.0)
        self.assertFalse(client.thread.is_alive())
        self.assertEqual(client.result.get("code"), 0)
        self.assertEqual(client.close(), 0)


class LauncherProxyReviewTest(unittest.TestCase):
    """Fixes from the lite review: relative paths in the hello, a client that
    leaves during a reconnect, and the compatibility probe's executable."""

    def setUp(self) -> None:
        self.launcher = load_launcher()
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.binary = Path(self.tmp.name) / "ws-mcp-0.48.16-abcdef123456"
        self.binary.write_bytes(b"#!/bin/sh\nexit 0\n")
        self.binary.chmod(0o755)

    def test_hello_env_makes_path_values_absolute_against_the_cwd(self) -> None:
        cwd = os.path.abspath(os.path.join(os.sep, "work", "plugin"))
        env = {
            "WS_MCP_CONFIG_MANIFESTS": "./config-manifest.json;" + os.pathsep.join(["dash/d.json", ""]) + ";",
            "WS_CACHE_HOME": "cache",
            "WS_CONFIG_HOME": "",
            "WS_RSRC_ROOT": os.path.join(cwd, "rsrc"),
            "HOME": "relative-home-is-not-ours",
        }
        out = self.launcher.hello_env(env, cwd)
        self.assertEqual(out["WS_MCP_CONFIG_MANIFESTS"], ";".join([os.path.join(cwd, "config-manifest.json"), os.path.join(cwd, "dash", "d.json")]))
        self.assertEqual(out["WS_CACHE_HOME"], os.path.join(cwd, "cache"))
        self.assertEqual(out["WS_CONFIG_HOME"], "", "an empty value stays empty")
        self.assertEqual(out["WS_RSRC_ROOT"], os.path.join(cwd, "rsrc"), "an absolute value is unchanged")
        self.assertEqual(out["HOME"], "relative-home-is-not-ours", "only ws path keys are touched")
        self.assertEqual(env["WS_CACHE_HOME"], "cache", "the launcher's own environment is not modified")
        hello = self.launcher.proxy_hello("mcp", ["serve", "--stdio"], {"WS_MCP_CONFIG_MANIFESTS": "./m.json"}, "0.48.16")
        self.assertEqual(hello["env"]["WS_MCP_CONFIG_MANIFESTS"], os.path.join(os.getcwd(), "m.json"))

    def test_replay_into_ends_the_session_when_the_client_already_left(self) -> None:
        proxy = self.launcher.McpProxy(None, {}, io.BytesIO(), io.BytesIO(), io.StringIO())
        proxy.initialize = {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {}}
        proxy.initialized = b'{"jsonrpc":"2.0","method":"notifications/initialized"}\n'
        proxy.inflight = {"n:7": 7}
        proxy.stdin_closed = True
        stream = RecordingStream()
        proxy.replay_into(stream)
        self.assertTrue(stream.closed, "nobody else will close the successor stream")
        self.assertEqual(stream.writes, [], "no replay into a session the client left")
        self.assertEqual(proxy.inflight, {})
        self.assertIs(proxy.stream, stream)

        # With the client still attached the replay goes through.
        proxy.stdin_closed = False
        proxy.inflight = {"n:7": 7}
        live = RecordingStream()
        proxy.replay_into(live)
        self.assertFalse(live.closed)
        self.assertEqual(len(live.writes), 2)
        self.assertIn(self.launcher.PROXY_REPLAY_ID_PREFIX.encode(), live.writes[0])

    def test_no_executable_probe_or_direct_stream_remains(self) -> None:
        for name in ("compat_probe_binary", "run_binary", "ProcessStream", "proxy_disabled"):
            self.assertFalse(hasattr(self.launcher, name), name)


class WhiteboardSummaryForwardingTest(unittest.TestCase):
    def test_appended_summary_and_old_prefix_lines_survive_byte_for_byte(self):
        launcher = load_launcher()
        prefix = "ids: (01)\nfull: /workspace/board/index.html\nembed: board-01.html\n"
        text = prefix + "topic added: rollout (state: discussing, default)\n"
        envelope = {"isError": False, "content": [{"type": "text", "text": text}], "_meta": {"fixture": "whiteboard"}}
        request = {"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": {"name": "whiteboard.update", "arguments": {"commands": '<wb:topic name="rollout"><wb:log>Ready</wb:log></wb:topic>'}}}
        request_line = json.dumps(request).encode() + b"\n"
        # Non-default JSON spacing also detects parse-and-reserialize forwarding.
        response_line = json.dumps({"jsonrpc": "2.0", "id": 7, "result": envelope}, separators=(",", ":")).encode() + b"\n"
        stdout = io.BytesIO()
        proxy = launcher.McpProxy(mock.Mock(), {}, io.BytesIO(), stdout, io.StringIO())
        proxy.stream = mock.Mock()
        proxy.stream.write.return_value = True
        with proxy.lock:
            proxy.forward(request_line, request)
        proxy.stream.write.assert_called_once_with(request_line)
        self.assertIn(launcher.json_id_key(7), proxy.inflight)
        self.assertTrue(proxy.deliver(response_line))
        self.assertEqual(proxy.inflight, {})
        self.assertTrue(proxy.output(response_line))
        self.assertEqual(stdout.getvalue(), response_line)
        result = json.loads(stdout.getvalue())["result"]
        self.assertEqual(result, envelope)
        self.assertEqual(result["content"][0]["text"].encode(), text.encode())
        self.assertEqual(result["content"][0]["text"][:len(prefix)].encode(), prefix.encode())


if __name__ == "__main__":
    unittest.main()
