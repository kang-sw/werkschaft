# Python extension SDK

Python 3.10+, standard library only at runtime. From this directory run:

```sh
python -m unittest discover
python -m pip install .
```

Use `ws_ext_sdk` in your own adapter or copy `template-chat-adapter` and its
vendored package. `marketplace.json` is an installable marketplace catalog;
`ws-extension.json` is the installer manifest. `manifest.json` is an identical
reference copy. Tests enforce equality of both manifests and the vendored SDK.

`NDJSONTransport` owns binary stdin/stdout on a single thread. Handlers may call
the host synchronously: the transport pumps nested inbound requests while waiting
for replies. Keep handlers bounded; schedule your own upstream work between
protocol turns. EOF ends serving, including nested calls. Shutdown replies before
exit. Reserve stdout for protocol frames and use stderr for diagnostics without
credentials. No host timeout is replaced by an SDK timer.

Frames allow 4 MiB of UTF-8 JSON excluding LF/CRLF; initialization can reduce the
bound. Capabilities serialize as a string array and limits use the host's exact
`max_attachments_per_msg` spelling. Register optional chat RPCs with
`adapter.transport.register("users/get", handler)`; unregistered and reserved
methods return JSON-RPC `-32601`. Handlers receive dictionaries and return the
protocol result dictionary. Raise `RPCError` or canonical `ExtError` values for
controlled failures; unexpected exceptions become redacted internal errors.

```python
from ws_ext_sdk import CacheUpsertBuilder
page = CacheUpsertBuilder()  # incremental pages always delta
page.add("chat.message", {"workspace_id": "w", "conv_id": "c", "ext_msg_id": "m"},
         {"text_md": "Hello", "ts_ms": 1800000000000, "seq": 1})
page.send(adapter.transport)
```

Only after retrieving the **complete conversation message set**, use
`CacheUpsertBuilder(scope={"workspace_id": "w", "conv_id": "c"},
full_conversation=True)`. This emits `replace_snapshot` with `scope.type` set to
`chat.message`. Missing messages are tombstoned by the host, including for an
empty full set. Never use that mode for a history page. Inspect `rejected` in the
host's upsert result: valid records can commit alongside rejected records.

`BlobStager.stage` requests a host staging path, writes bytes once, computes
SHA-256 and commits; failures attempt abort. It returns an opaque blob ID.
`EphemeralEmitter.emit` sends RAM-only typing/presence/live-read notifications
with TTL clamped to 1 second–5 minutes. Host cursors use `cursor_load/save`.

Compatibility is additive ws-ext/v1 (T0): no host store or wire schema is changed.
SDK builders use dictionaries so future additive fields can pass through.
