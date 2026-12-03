import hashlib
import importlib.util
import io
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from ws_ext_sdk import *

ROOT = Path(__file__).resolve().parents[1]


class Host:
    def __init__(self, responses=None):
        self.handlers, self.calls = {}, []
        self.responses = responses or {}

    def register(self, method, handler):
        self.handlers[method] = handler

    def call(self, method, params):
        self.calls.append((method, params))
        value = self.responses.get(method, {})
        if isinstance(value, Exception):
            raise value
        return value

    def notify(self, method, params):
        self.calls.append((method, params))


def load_adapter(host):
    spec = importlib.util.spec_from_file_location("template_adapter", ROOT / "template-chat-adapter/adapter.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.ChatAdapter(host)


class FramingTests(unittest.TestCase):
    def test_boundary_crlf_eof_and_unicode(self):
        for suffix in (b"\n", b"\r\n", b""):
            self.assertEqual(NDJSONTransport(io.BytesIO(b'"abc"' + suffix), io.BytesIO(), 5).read(), "abc")
        with self.assertRaises(FrameTooLarge):
            NDJSONTransport(io.BytesIO(b'"abcd"\n'), io.BytesIO(), 5).read()
        with self.assertRaises(EOFError):
            NDJSONTransport(io.BytesIO(), io.BytesIO()).read()
        output = io.BytesIO()
        transport = NDJSONTransport(writer=output)
        transport.write({"text": "한글"})
        self.assertEqual(json.loads(output.getvalue()), {"text": "한글"})
        with self.assertRaises(FrameTooLarge):
            NDJSONTransport(writer=io.BytesIO(), max_frame_bytes=4).write("abc")

    def test_real_four_mib_bound(self):
        frame = b'"' + b'x' * (MAX_FRAME_BYTES - 2) + b'"\r\n'
        self.assertEqual(len(NDJSONTransport(io.BytesIO(frame), io.BytesIO()).read()), MAX_FRAME_BYTES - 2)
        with self.assertRaises(FrameTooLarge):
            NDJSONTransport(io.BytesIO(b'x' * (MAX_FRAME_BYTES + 1)), io.BytesIO()).read()

    def test_router_errors_and_notification(self):
        frames = [b'{bad', b'[]', b'{"jsonrpc":"2.0","id":1,"method":"missing"}',
                  b'{"jsonrpc":"2.0","id":2,"method":"ok","params":[]}',
                  b'{"jsonrpc":"2.0","method":"ok"}']
        output = io.BytesIO()
        transport = NDJSONTransport(io.BytesIO(b'\n'.join(frames) + b'\n'), output)
        seen = []
        transport.register("ok", lambda p: seen.append(p))
        transport.serve()
        self.assertEqual([json.loads(line)["error"]["code"] for line in output.getvalue().splitlines()],
                         [-32700, -32600, -32601, -32602])
        self.assertEqual(seen, [{}])

    def test_nested_host_request_during_call(self):
        reader = io.BytesIO(b'{"jsonrpc":"2.0","id":9,"method":"ext/ping"}\n'
                            b'{"jsonrpc":"2.0","id":"py:1","result":{"applied":1}}\n')
        writer = io.BytesIO()
        transport = NDJSONTransport(reader, writer)
        ExtAdapter(transport)
        self.assertEqual(transport.call("cache/upsert", {}), {"applied": 1})
        self.assertEqual(json.loads(writer.getvalue().splitlines()[1]), {"jsonrpc": "2.0", "id": 9, "result": {}})
        self.assertEqual(transport.pending, {})


class BuilderTests(unittest.TestCase):
    def test_handshake(self):
        adapter = ExtAdapter(Host(), capabilities=Capabilities("chat", send=True), limits=AdapterLimits(10))
        result = adapter.initialize({"protocol": "ws-ext/v1", "config_secrets": {"key": "secret"},
                                     "runtime_session": {"id": 1100000000000000001}})
        self.assertEqual(result["capabilities"], ["chat", "send"])
        self.assertEqual(result["limits"]["max_text_bytes"], 10)
        self.assertEqual(adapter.context["runtime_session"]["id"], 1100000000000000001)
        self.assertNotIn("secret", json.dumps(result))
        with self.assertRaises(RPCError):
            adapter.initialize({"protocol": "wrong"})

    def test_delta_snapshot_and_tombstone(self):
        key = {"workspace_id": "w", "conv_id": "c", "ext_msg_id": "m"}
        delta = CacheUpsertBuilder().add("chat.message", key, {"text_md": "page"})
        self.assertEqual(delta.to_wire()["mode"], "delta")
        scope = {"workspace_id": "w", "conv_id": "c"}
        snapshot = CacheUpsertBuilder(scope=scope, full_conversation=True).add("chat.message", key, tombstone=True)
        self.assertEqual(snapshot.to_wire()["mode"], "replace_snapshot")
        self.assertEqual(snapshot.to_wire()["scope"], {"type": "chat.message", **scope})
        self.assertTrue(snapshot.to_wire()["records"][0]["tombstone"])
        for invalid in ({}, {"workspace_id": "w"}):
            with self.assertRaises(ValueError):
                CacheUpsertBuilder(scope=invalid, full_conversation=True)
        with self.assertRaises(ValueError):
            snapshot.add("chat.message", {**key, "conv_id": "other"})
        with self.assertRaises(ValueError):
            snapshot.add("chat.user", key)

    def test_blob_hash_commit_abort(self):
        with tempfile.TemporaryDirectory() as directory:
            path = str(Path(directory) / "stage")
            host = Host({"blob/prepare": {"path": path, "blob_token": "t", "max_size_bytes": 10},
                         "blob/commit": {"blob_id": "b"}})
            self.assertEqual(BlobStager(host).stage(b"abc", ext_ref="image", mime="image/png"), "b")
            self.assertEqual(Path(path).read_bytes(), b"abc")
            self.assertEqual(host.calls[-1], ("blob/commit", {"blob_token": "t", "size_bytes": 3,
                                                           "sha256": hashlib.sha256(b"abc").hexdigest()}))
            host.responses["blob/commit"] = RPCError(-32000, "failure")
            with self.assertRaises(RPCError):
                BlobStager(host).stage(b"abc", ext_ref="image", mime="image/png")
            self.assertEqual(host.calls[-1], ("blob/abort", {"blob_token": "t"}))
            with self.assertRaises(ExtError):
                BlobStager(host).stage(b"x" * 11, ext_ref="image", mime="image/png")
            self.assertEqual(host.calls[-1][0], "blob/abort")

    def test_auth_and_ephemeral(self):
        host = Host()
        adapter = ExtAdapter(host)
        adapter.reauth_required("step1", [{"key": "otp", "type": "secret"}], challenge_asset_blob_id="image")
        adapter.save_session({"token": "new", "id": 1100000000000000001})
        self.assertEqual(host.calls[-1], ("auth/session_save", {"runtime_session": {"token": "new", "id": 1100000000000000001}}))
        adapter.clear_session()
        self.assertEqual(host.calls[-1], ("auth/session_clear", {}))
        adapter.ephemeral.emit("typing", ttl_ms=1)
        self.assertEqual(host.calls[-1][1]["ttl_ms"], 1000)
        self.assertEqual(adapter.auth_state, "reauth_required")
        self.assertEqual(ExtError.rate_limited(100).to_wire()["data"], {"code": "RATE_LIMITED", "retry_after_ms": 100})
        self.assertTrue(ExtError.auth_expired().data["reauth_required"])
        with self.assertRaises(ValueError):
            ExtError.rate_limited(0)


class TemplateTests(unittest.TestCase):
    def test_chat_sync_send_retry(self):
        host = Host({"cache/upsert": {"applied": 1, "rejected": []}})
        adapter = load_adapter(host)
        adapter.sync_start({})
        self.assertEqual(host.calls[-1][1]["records"][1]["key"]["conv_id"], "general")
        params = {"workspace_id": "demo", "conversation_ext_id": "general", "client_msg_id": "c1", "text_md": "hello"}
        first = adapter.send_message(params)
        self.assertEqual(first, adapter.send_message(params))
        adapter.send_message({**params, "text_md": "changed on retry"})
        self.assertEqual(host.calls[-1][1]["records"][0]["data"]["text_md"], "hello")
        self.assertNotIn("ext_msg_id", host.calls[-1][1]["records"][0]["data"])
        self.assertEqual(host.calls[-1][1]["mode"], "delta")
        self.assertEqual(host.calls[-1][1]["records"][0]["data"]["client_msg_id"], "c1")
        with self.assertRaises(ExtError):
            adapter.send_message({**params, "text_md": "한" * 6000})
        with self.assertRaises(ExtError):
            adapter.send_message({**params, "conversation_ext_id": "missing"})

    def test_vendored_copy_and_manifest(self):
        for source in (ROOT / "ws_ext_sdk").glob("*.py"):
            self.assertEqual(source.read_bytes(), (ROOT / "template-chat-adapter/ws_ext_sdk" / source.name).read_bytes())
        manifest = json.loads((ROOT / "template-chat-adapter/ws-extension.json").read_text())
        self.assertEqual(manifest, json.loads((ROOT / "template-chat-adapter/manifest.json").read_text()))
        self.assertEqual(manifest["runtime"], "python")
        self.assertTrue((ROOT / "template-chat-adapter" / manifest["entrypoint"]).is_file())
        self.assertEqual(json.loads((ROOT / "marketplace.json").read_text())["schema"], "ws-extension-marketplace/v1")

    def test_standalone_process(self):
        frames = [{"jsonrpc": "2.0", "id": 1, "method": "ext/initialize", "params": {"protocol": "ws-ext/v1"}},
                  {"jsonrpc": "2.0", "id": 2, "method": "ext/shutdown"}]
        result = subprocess.run([sys.executable, "adapter.py"], cwd=ROOT / "template-chat-adapter",
                                input=b"".join(json.dumps(f).encode() + b'\n' for f in frames), capture_output=True, timeout=5)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(result.stdout.splitlines()), 2)
        self.assertEqual(json.loads(result.stdout.splitlines()[0])["result"]["protocol"], "ws-ext/v1")


class AuthFlowTests(unittest.TestCase):
    def test_multistep_submit_save_before_authenticated(self):
        class Interactive(ExtAdapter):
            def auth_submit(self, params):
                if params.get("challenge_id") != "otp":
                    raise RPCError(-32602, "Challenge mismatch")
                if params.get("action") == "cancel":
                    return {"status": "failed"}
                if params.get("values", {}).get("otp") != "123":
                    return {"status": "challenge", "challenge_id": "otp",
                            "fields_schema": [{"key": "otp", "type": "secret"}]}
                self.save_session({"token": "session"})
                self.auth_state = "authenticated"
                return {"status": "authenticated"}
        host = Host()
        adapter = Interactive(host)
        adapter.reauth_required("otp", [{"key": "otp", "type": "secret"}])
        submit = host.handlers["auth/submit"]
        self.assertEqual(submit({"challenge_id": "otp", "action": "submit"})["status"], "challenge")
        self.assertEqual(submit({"challenge_id": "otp", "action": "cancel"})["status"], "failed")
        self.assertEqual(submit({"challenge_id": "otp", "action": "submit", "values": {"otp": "123"}}),
                         {"status": "authenticated"})
        self.assertEqual(host.calls[-1][0], "auth/session_save")
        with self.assertRaises(RPCError):
            submit({"challenge_id": "stale"})
