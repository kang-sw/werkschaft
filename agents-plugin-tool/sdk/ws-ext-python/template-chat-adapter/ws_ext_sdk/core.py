"""Bidirectional, reentrant synchronous JSON-RPC over bounded binary stdio."""
import copy
import hashlib
import json
import sys
from dataclasses import asdict, dataclass, field

MAX_FRAME_BYTES = 4 * 1024 * 1024


class FrameTooLarge(ValueError):
    pass


class RPCError(Exception):
    def __init__(self, code, message, data=None):
        super().__init__(message)
        self.code, self.message, self.data = code, message, data

    def to_wire(self):
        result = {"code": self.code, "message": self.message}
        if self.data is not None:
            result["data"] = self.data
        return result


class ExtError(RPCError):
    CODES = frozenset("AUTH_EXPIRED RATE_LIMITED PERMISSION_DENIED MESSAGE_TOO_LONG ATTACHMENT_TOO_LARGE CONVERSATION_NOT_FOUND NETWORK_TRANSIENT".split())

    def __init__(self, code, message=None, **metadata):
        if code not in self.CODES:
            raise ValueError("unknown extension error code")
        if code == "RATE_LIMITED" and metadata.get("retry_after_ms", 0) <= 0:
            raise ValueError("RATE_LIMITED requires positive retry_after_ms")
        super().__init__(-32000, message or code, {"code": code, **metadata})

    @classmethod
    def auth_expired(cls, message=None):
        return cls("AUTH_EXPIRED", message, reauth_required=True)

    @classmethod
    def rate_limited(cls, retry_after_ms, message=None):
        return cls("RATE_LIMITED", message, retry_after_ms=retry_after_ms)


class NDJSONTransport:
    """Single-thread owner. Nested host calls pump requests while awaiting replies.

    Use binary streams; stdout is exclusively protocol traffic. EOF propagates to
    the owner, including during an outstanding call. No reader thread is needed.
    """
    def __init__(self, reader=None, writer=None, max_frame_bytes=MAX_FRAME_BYTES):
        if not 0 < max_frame_bytes <= MAX_FRAME_BYTES:
            raise ValueError("invalid frame bound")
        self.reader = reader if reader is not None else sys.stdin.buffer
        self.writer = writer if writer is not None else sys.stdout.buffer
        self.max_frame_bytes = max_frame_bytes
        self.handlers = {}
        self.pending = {}
        self.next_id = 0
        self.stopped = False

    def register(self, method, handler):
        self.handlers[method] = handler
        return handler

    def write(self, frame):
        raw = json.dumps(frame, ensure_ascii=False, separators=(",", ":"), allow_nan=False).encode("utf-8")
        if len(raw) > self.max_frame_bytes:
            raise FrameTooLarge("ws-ext/v1 frame exceeds limit")
        self.writer.write(raw + b"\n")
        self.writer.flush()

    def read(self):
        raw = self.reader.readline(self.max_frame_bytes + 3)
        if not raw:
            raise EOFError()
        if raw.endswith(b"\n"):
            raw = raw[:-1]
        if raw.endswith(b"\r"):
            raw = raw[:-1]
        if len(raw) > self.max_frame_bytes:
            raise FrameTooLarge("ws-ext/v1 frame exceeds limit")
        try:
            return json.loads(raw.decode("utf-8"), parse_constant=lambda _: (_ for _ in ()).throw(ValueError()))
        except (ValueError, UnicodeError):
            raise RPCError(-32700, "Parse error") from None

    def notify(self, method, params=None):
        self.write({"jsonrpc": "2.0", "method": method, "params": params or {}})

    def call(self, method, params=None):
        if method in ("ext/action", "host/event"):
            raise RPCError(-32601, "Reserved method")
        self.next_id += 1
        request_id = "py:" + str(self.next_id)
        self.pending[request_id] = None
        try:
            self.write({"jsonrpc": "2.0", "id": request_id, "method": method, "params": params or {}})
            while self.pending[request_id] is None:
                self.pump()
            frame = self.pending[request_id]
            if "error" in frame:
                error = frame["error"]
                raise RPCError(error["code"], error["message"], error.get("data"))
            return frame.get("result")
        finally:
            self.pending.pop(request_id, None)

    def pump(self):
        try:
            frame = self.read()
        except RPCError as error:
            self.write({"jsonrpc": "2.0", "id": None, "error": error.to_wire()})
            return
        if not isinstance(frame, dict) or frame.get("jsonrpc") != "2.0":
            self.write({"jsonrpc": "2.0", "id": None, "error": RPCError(-32600, "Invalid request").to_wire()})
            return
        if "method" not in frame:
            request_id = frame.get("id")
            if isinstance(request_id, (str, int)) and request_id in self.pending:
                self.pending[request_id] = frame
            return
        request_id = frame.get("id")
        response = {"jsonrpc": "2.0", "id": request_id}
        try:
            method = frame["method"]
            if not isinstance(method, str):
                raise RPCError(-32600, "Invalid method")
            if method in ("ext/action", "host/event") or method not in self.handlers:
                raise RPCError(-32601, "Method not found")
            params = frame.get("params", {})
            if not isinstance(params, dict):
                raise RPCError(-32602, "Expected object params")
            response["result"] = self.handlers[method](params)
        except RPCError as error:
            response["error"] = error.to_wire()
        except Exception:
            # Never return exception text: it may contain credentials.
            response["error"] = RPCError(-32603, "Internal error").to_wire()
        if request_id is not None:
            self.write(response)

    def serve(self):
        try:
            while not self.stopped:
                self.pump()
        except EOFError:
            pass


class Capabilities:
    def __init__(self, *names, **options):
        self.names = set()
        self.enable(*names)
        self.enable(*(name for name, enabled in options.items() if enabled))

    def enable(self, *names):
        for name in names:
            if not isinstance(name, str) or not name or name.strip() != name:
                raise ValueError("capability must be a nonempty identifier")
            self.names.add(name)
        return self

    def to_wire(self):
        return sorted(self.names)


@dataclass
class AdapterLimits:
    max_text_bytes: int = 0
    max_attachments_per_msg: int = 0
    max_attachment_bytes: int = 0
    supported_reactions: list = field(default_factory=list)

    def to_wire(self):
        for value in (self.max_text_bytes, self.max_attachments_per_msg, self.max_attachment_bytes):
            if value < 0:
                raise ValueError("limits must be nonnegative")
        return asdict(self)


class CacheUpsertBuilder:
    def __init__(self, *, scope=None, full_conversation=False):
        self.scope = copy.deepcopy(scope or {})
        if full_conversation:
            self.scope.setdefault("type", "chat.message")
            if set(self.scope) != {"type", "workspace_id", "conv_id"} or self.scope["type"] != "chat.message":
                raise ValueError("snapshot requires exact message conversation scope")
        self.full_conversation = full_conversation
        self.records = []
        if full_conversation and (not self.scope.get("workspace_id") or not self.scope.get("conv_id")):
            raise ValueError("full message snapshot requires workspace_id and conv_id")

    def add(self, record_type, key, data=None, *, tombstone=False):
        if self.full_conversation:
            if record_type != "chat.message" or any(key.get(k) != v for k, v in self.scope.items() if k != "type"):
                raise ValueError("snapshot must contain only messages in its conversation")
        record = {"type": record_type, "key": copy.deepcopy(key)}
        if data is not None:
            record["data"] = copy.deepcopy(data)
        if tombstone:
            record["tombstone"] = True
        self.records.append(record)
        return self

    def to_wire(self):
        return copy.deepcopy({"mode": "replace_snapshot" if self.full_conversation else "delta",
                              "scope": self.scope, "records": self.records})

    def send(self, transport):
        return transport.call("cache/upsert", self.to_wire())


class BlobStager:
    """Type 5 bytes: one host-allocated file open/write/close, no SQLite access."""
    def __init__(self, transport):
        self.transport = transport

    def stage(self, data, *, ext_ref, mime, filename="", purpose="full"):
        slot = self.transport.call("blob/prepare", {"ext_ref": ext_ref, "mime": mime,
                                   "size_hint": len(data), "filename": filename, "purpose": purpose})
        try:
            if len(data) > slot["max_size_bytes"]:
                raise ExtError("ATTACHMENT_TOO_LARGE", max_attachment_bytes=slot["max_size_bytes"])
            with open(slot["path"], "wb") as output:
                output.write(data)
            return self.transport.call("blob/commit", {"blob_token": slot["blob_token"],
                                       "sha256": hashlib.sha256(data).hexdigest(), "size_bytes": len(data)})["blob_id"]
        except BaseException:
            try:
                self.transport.call("blob/abort", {"blob_token": slot["blob_token"]})
            except Exception:
                pass
            raise


class EphemeralEmitter:
    def __init__(self, transport):
        self.transport = transport

    def emit(self, kind, *, workspace_id="", conv_id="", ext_user_id="", data=None, ttl_ms=30000):
        if kind not in ("typing", "presence", "read_cursor_live"):
            raise ValueError("unknown ephemeral kind")
        self.transport.notify("event/ephemeral", {"kind": kind, "workspace_id": workspace_id,
                              "conv_id": conv_id, "ext_user_id": ext_user_id, "data": data or {},
                              "ttl_ms": max(1000, min(300000, ttl_ms))})


class ExtAdapter:
    def __init__(self, transport=None, *, capabilities=None, limits=None):
        self.transport = transport if transport is not None else NDJSONTransport()
        self.capabilities = capabilities if capabilities is not None else Capabilities()
        self.limits = limits if limits is not None else AdapterLimits()
        self.context = None
        self.auth_state = "authenticated"
        self.blobs = BlobStager(self.transport)
        self.ephemeral = EphemeralEmitter(self.transport)
        for method, handler in {"ext/initialize": self.initialize, "ext/ping": lambda p: {},
                                "ext/shutdown": self.shutdown, "ext/test_connection": self.test_connection,
                                "sync/start": self.sync_start, "sync/stop": self.sync_stop,
                                "sync/now": self.sync_now, "auth/submit": self.auth_submit}.items():
            self.transport.register(method, handler)

    def initialize(self, params):
        if params.get("protocol") != "ws-ext/v1":
            raise RPCError(-32602, "Unsupported protocol")
        self.context = copy.deepcopy(params)
        hint = params.get("limits_hint", {}).get("max_frame_bytes", MAX_FRAME_BYTES)
        if hint > 0:
            self.transport.max_frame_bytes = min(hint, MAX_FRAME_BYTES)
        return {"protocol": "ws-ext/v1", "capabilities": self.capabilities.to_wire(),
                "limits": self.limits.to_wire(), "auth_state": self.auth_state}

    def test_connection(self, params):
        return {"ok": self.auth_state == "authenticated", "state": "connected" if self.auth_state == "authenticated" else "reauth_required"}

    def sync_start(self, params):
        return self.sync_now(params)

    def sync_now(self, params):
        return {}

    def sync_stop(self, params):
        return {}

    def shutdown(self, params):
        self.transport.stopped = True
        return {}

    def auth_submit(self, params):
        raise RPCError(-32601, "Interactive authentication unavailable")

    def reauth_required(self, challenge_id, fields_schema, **extras):
        self.auth_state = "reauth_required"
        return self.transport.call("auth/reauth_required", {"status": "challenge", "challenge_id": challenge_id,
                                   "fields_schema": fields_schema, **extras})

    def save_session(self, runtime_session):
        return self.transport.call("auth/session_save", {"runtime_session": runtime_session})

    def clear_session(self):
        return self.transport.call("auth/session_clear", {})

    def cursor_load(self, scope):
        return self.transport.call("sync/cursor_load", {"scope": scope})["cursor"]

    def cursor_save(self, scope, cursor):
        return self.transport.call("sync/cursor_save", {"scope": scope, "cursor": cursor})

    def status(self, state, **extras):
        self.transport.notify("ext/status", {"state": state, **extras})

    def run(self):
        self.transport.serve()
