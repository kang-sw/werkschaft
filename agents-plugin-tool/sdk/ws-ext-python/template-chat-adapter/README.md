# Chat adapter starter

Requires Python 3.10+. This directory is self-contained; its vendored
`ws_ext_sdk` needs no pip installation or PYTHONPATH. Run `python adapter.py`
for NDJSON stdio operation. The offline demo declares chat/channels/send/sync_push,
seeds workspace `demo` and room `general` on sync, and echoes sends with stable
IDs for retries of the same `client_msg_id` during this process lifetime.
Production adapters must deduplicate against durable upstream IDs across restarts.

To install, copy this directory into your marketplace repository, keep
`ws-extension.json` at its root, and list it in that repository's
`marketplace.json`:

```json
{"schema":"ws-extension-marketplace/v1","name":"My Adapters","extensions":[{"id":"template-chat-adapter","name":"Chat Adapter Template","version":"0.1.0","path":"template-chat-adapter"}]}
```

Add that repository URL in Settings → Extensions, select the template, review
trust consent, then enable it. Rename the ID consistently in both manifests and
the catalog when publishing your own adapter. The adjacent `manifest.json` is a
reference copy; the installer reads `ws-extension.json`.

`config_schema.fields` declares `api_token` as `secret` and `session_bootstrap`
as `multiline_secret`. These are user-managed tier-1 `config_secrets`, delivered
only through `ext/initialize`. Nonsecret `service_url` arrives in `config`.
The demo does not use or transmit these values. Tier-2 `runtime_session` is an
opaque object delivered in the same handshake: refresh it with
`adapter.save_session({...})` and clear it with `adapter.clear_session()`.
There is no separate runtime-session manifest field; the host owns wscred
storage. Never write tier-1 secrets using `auth/session_save` or log credentials.
For interactive auth, emit `reauth_required` with a challenge ID and fields,
register `auth/submit`, validate the challenge/action, and save the runtime
session **before** returning `{"status":"authenticated"}`. Intermediate steps
return `status: challenge`; cancellation returns `failed`.

Mail adapters should declare `mail` and populate folders explicitly:

```python
batch.add("chat.conversation", {"workspace_id": "w", "conv_id": "sent"},
          {"kind": "mail_folder", "display_name": "Sent", "folder_role": "sent"})
batch.add("chat.conversation", {"workspace_id": "w", "conv_id": "inbox"},
          {"kind": "mail_folder", "display_name": "Inbox", "folder_role": "inbox"})
```

Other roles are `drafts`, `trash`, `archive`, `junk`, or the empty string. The
host composer targets the workspace's Sent-role folder and falls back to the
selected folder when none declares Sent. Send mail using that
`conversation_ext_id`; include `mail_meta.subject` even when empty. The demo
itself advertises chat only. Integrate your own upstream API, honor the handshake
proxy/CA/TLS settings, and implement only advertised optional RPCs.
