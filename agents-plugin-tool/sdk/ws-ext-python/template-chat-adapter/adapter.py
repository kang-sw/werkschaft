"""Offline starter adapter. Replace the in-memory service with your own API."""
import hashlib
from ws_ext_sdk import AdapterLimits, CacheUpsertBuilder, Capabilities, ExtAdapter, ExtError, RPCError


class ChatAdapter(ExtAdapter):
    def __init__(self, transport=None):
        super().__init__(transport, capabilities=Capabilities("chat", "channels", "send", "sync_push"),
                         limits=AdapterLimits(max_text_bytes=16384))
        self.sent = {}
        self.sent_text = {}
        self.transport.register("msg/send", self.send_message)

    def sync_now(self, params):
        batch = CacheUpsertBuilder()
        batch.add("chat.workspace", {"workspace_id": "demo"}, {"display_name": "Demo"})
        batch.add("chat.conversation", {"workspace_id": "demo", "conv_id": "general"},
                  {"kind": "channel_public", "display_name": "General"})
        batch.send(self.transport)
        return {}

    def send_message(self, params):
        if params.get("workspace_id") != "demo" or params.get("conversation_ext_id") != "general":
            raise ExtError("CONVERSATION_NOT_FOUND")
        client_id = params.get("client_msg_id")
        text = params.get("text_md")
        if not isinstance(client_id, str) or not client_id or not isinstance(text, str) or not text.strip():
            raise RPCError(-32602, "client_msg_id and text_md required")
        if len(text.encode("utf-8")) > self.limits.max_text_bytes:
            raise ExtError("MESSAGE_TOO_LONG", max_text_bytes=self.limits.max_text_bytes)
        if params.get("attachments") or params.get("thread_root_id") or params.get("reply_to_ext_msg_id") or params.get("mail_meta"):
            raise RPCError(-32602, "Unsupported send option")
        if client_id not in self.sent:
            seq = len(self.sent) + 1
            self.sent_text[client_id] = text
            self.sent[client_id] = {"ext_msg_id": "msg-" + hashlib.sha256(client_id.encode()).hexdigest()[:24],
                                    "client_msg_id": client_id, "ts_ms": 1800000000000 + seq, "seq": seq}
        result = self.sent[client_id]
        CacheUpsertBuilder().add("chat.message", {"workspace_id": "demo", "conv_id": "general",
                                "ext_msg_id": result["ext_msg_id"]},
                                {**{k: v for k, v in result.items() if k != "ext_msg_id"}, "text_md": self.sent_text[client_id], "sender_ext_id": "self", "msg_kind": "user"}).send(self.transport)
        return dict(result)


if __name__ == "__main__":
    ChatAdapter().run()
