---
title: "공통 채팅·메일 클라이언트 인터페이스 및 플러그인 어댑터 확장"
blocked-by: 261127-feat-ws-plugin-marketplace-python-ipc#phase3
related:
  261127-feat-ws-plugin-marketplace-python-ipc: provides ws-extension-marketplace/v1, ws-ext/v1 extension host, and Go SQLite WAL+FTS5 cache
  261201-feat-ws-ext-chat-mcp-integration: agent and Companion MCP tools (ws/ext.chat.*) layered atop this schema and Dashboard draft/approval UI
  261112-research-ws-daemon-extension-protocol-chat-adapter: Phase 2 external WebSocket transport and reserved interactive_actions / daemon_events hooks
---

# Common Chat & Mail Client Interface and Pluggable Adapter Extension

## Background

Users want unified visibility and interaction across external chat and mail
systems from within the Werkschaft dashboard, including rich structured
messages and local full-text search. However, per `AGENTS.md` Architecture Rules
1 and 4 and `ai-docs/manuals/shipped-surface-boundary.md`, `devenv` is a
downstream-neutral meta-workflow product: proprietary or corporate-internal
HTTP-hooking chat/mail adapters must never be embedded inside this repository.

By building atop the extension marketplace, `ws-ext/v1` stdio JSON-RPC host,
and Go-owned SQLite WAL+FTS5 cache defined in
`261127-feat-ws-plugin-marketplace-python-ipc`, Werkschaft can ship a clean,
generic Slack-style Chat & Mail client core UI/API, fine-grained capability
negotiation contract, and progressive-enhancement rendering pipeline while
keeping environment-specific adapters external.

## Decisions

*(Settled on whiteboard `(1737)=a`, refined by `2026-12-01 chat-adapter` `(05)=a`, `(07)=a`, `(09)=ok`, `(15)=a`, `(18)=ok`)*

- **Downstream-neutral core vs. external adapters — settled `(1737)=a`:**
  - **Chosen:** Keep **only** the generic, downstream-neutral architecture in
    `devenv`:
    1. Unified Chat & Mail client core UI and daemon API.
    2. Per-adapter **Capability Option Set** enabling graceful feature
       degradation across chat, mail, threading, reactions, and attachment
       capabilities.
    3. Go-owned local **SQLite WAL+FTS5 cache DB** (via
       `261127-feat-ws-plugin-marketplace-python-ipc`) for fast offline/local
       search and timeline rendering without multi-process SQLite contention.
    4. **`<wsext:.../>` in-band progressive-enhancement extension tags** for
       rich cross-client payloads that degrade cleanly to plain text/links when
       unsupported by a target adapter or viewer.
    External or private adapters stay strictly outside `devenv` as external
    plugins installed through `ws-extension-marketplace/v1`.
  - **Rejected:** Bundling organization-specific chat/mail scrapers or
    proprietary adapters inside `agents-plugin-tool/`.
- **Slack-style conceptual chat topology + `mail` retention — settled `2026-12-01 chat-adapter (05)=a, (09)=ok`:**
  - **Chosen:** Refine the vendor-neutral domain model around Slack's
    conceptual chat topology (`workspace` -> `conversation` ->
    `thread`/`message` + `users`) while retaining `mail` (`mail_folder`,
    `mail_meta`) and adapter-specific features through the Capability Option Set
    and `<wsext:.../>`.
  - **Rejected:** Emulating literal Slack HTTP/WebSocket wire APIs; dropping
    `mail` from the unified model.
- **Fine-grained Capability Option Set & local FTS5 baseline — settled `2026-12-01 chat-adapter (09)=ok, (18)=ok`:**
  - **Chosen:** Declare explicit capabilities across Domains, Conversations,
    Messages, and Sync & Auth (exact set in `## Domain Model & Capabilities`
    below). Local Go SQLite FTS5 search is always available regardless of
    whether an adapter advertises `search_remote`.
- **Normalized domain schema, read-state split, thread vs. reply distinction & lazy directory RPCs — settled `2026-12-01 chat-adapter (09)=ok, (18)=ok`:**
  - **Chosen:**
    - Hierarchy `plugin_id` -> `workspace` -> `conversation` -> `message` +
      `users` with deterministic ordering `(ts_ms, seq, ext_msg_id)` (or
      `(sort_key, ext_msg_id)` when `sort_key` is provided) and `client_msg_id`
      for idempotent send and optimistic echo merge in `cache/upsert`.
    - **Read-state split:** track both `last_read_ext_msg_id` /
      `last_read_ts_ms` (for the "New messages" divider and monotonic
      `msg/mark_read(conversation_ext_id, up_to_ext_msg_id)`) AND
      server-reported `unread_count` + `unread_mention_count`.
    - **Threads vs. quoted replies:** keep `thread_root_id` +
      `thread_broadcast` strictly distinct from `reply_to_ext_msg_id` +
      `reply_preview: {sender_name, snippet}`.
    - **Lazy org directory & DM creation RPCs:** `users/get`, `users/search`,
      `conversation/members`, `conversation/open_dm`, multi-attachment
      `msg/send` (allowing empty text when attachments are present), and
      `sync/now(conversation_ext_id?)` on room open/refresh.
- **Phase 1 read-only `<wsext:.../>` tags & lazy `<wsext:image>` resolution — settled `2026-12-01 chat-adapter (07)=a, (18)=ok`:**
  - **Chosen:** Phase 1 rich payloads use Markdown + `<wsext:.../>` read-only
    progressive-enhancement cards with plain-text fallback, including
    `<wsext:image ref="..."/>` resolved lazily via host `blob/fetch` (so
    cookie-gated inline images never require direct browser fetch). Reserve
    `interactive_actions` (`ext/action` callback) for Phase 2.
  - **Rejected:** Full Block Kit AST + interactive modals in Phase 1;
    deferring all cards to Phase 4 iframes.
- **Phase 4 reference deliverables — settled `2026-12-01 chat-adapter (15)=a` (superseding earlier IMAP/SMTP-or-mock phrasing):**
  - **Chosen:** Ship a **Deterministic Mock Adapter (full `ws-ext/v1` protocol
    simulator)** + a **clean Python Adapter SDK/Template** inside `devenv` as
    the Phase 4 downstream-clean reference deliverables. Do NOT ship an
    undogfooded Slack adapter inside `devenv`; real service adapters live as
    external marketplace plugins.
  - **Rejected:** Shipping an undogfooded Slack Socket Mode adapter in
    `devenv`; IMAP/SMTP-only reference.
- **Compatibility tier — T0 additive:**
  - Introduces new additive dashboard client surfaces, adapter RPC contracts,
    and SQLite cache tables without modifying existing wire protocols, `/mcp`
    hello, or existing dashboard conversation/board stores.

## Domain Model & Capabilities

### Capability Option Set

```yaml
domains:
  - chat
  - mail
conversations:
  - channels
  - dm
  - mpim
  - open_dm
  - member_roster
  - user_directory
  - threads
  - thread_broadcast
  - quoted_replies
  - presence
  - typing
messages:
  - send
  - edit
  - delete
  - reactions
  - mentions
  - attachments_in
  - attachments_out
  - read_receipts
  - pin
  - search_remote
  - rich_ext_tags
  - interactive_actions   # reserved Phase 2 (ext/action)
sync_and_auth:
  - sync_push
  - sync_backfill
  - webhook_ingress
  - interactive_auth
  - daemon_events         # reserved Phase 2 (host/event)
# Note: Local Go SQLite FTS5 search is always available regardless of search_remote.
```

### Normalized Slack-Style Domain Schema

Hierarchy: `plugin_id` -> `workspace` -> `conversation` -> `message` + `users`.

```json
// workspace
{
  "plugin_id": "string",
  "workspace_id": "string",
  "display_name": "string",
  "icon_ext_ref": "string?",
  "icon_blob_id": "string?"
}

// conversation
{
  "plugin_id": "string",
  "workspace_id": "string",
  "conv_id": "string",
  "kind": "channel_public | channel_private | dm | mpim | mail_folder | feed",
  "display_name": "string",
  "parent_ext_id": "string?",
  "topic": "string?",
  "is_archived": false,
  "is_muted": false,
  "is_pinned": false,
  "last_activity_ts_ms": 0,
  "last_read_ext_msg_id": "string?",
  "last_read_ts_ms": 0,
  "unread_count": 0,
  "unread_mention_count": 0
}

// message — composite key (plugin_id, workspace_id, conv_id, ext_msg_id)
// ordering key: (ts_ms, seq, ext_msg_id), or (sort_key, ext_msg_id) when sort_key is provided
{
  "plugin_id": "string",
  "workspace_id": "string",
  "conv_id": "string",
  "ext_msg_id": "string",
  "client_msg_id": "string?",
  "ts_ms": 0,
  "seq": 0,
  "sort_key": "string?",
  "msg_kind": "user | system | bot | notice",
  "sender_ext_id": "string?",
  "thread_root_id": "string?",
  "thread_broadcast": false,
  "reply_to_ext_msg_id": "string?",
  "reply_preview": { "sender_name": "string", "snippet": "string" },
  "text_md": "string",
  "plain_fallback": "string",
  "ext_tags_json": "string?",
  "mentions": [
    { "ext_user_id": "string", "display_name": "string?", "offset": 0 }
  ],
  "reactions": [
    { "emoji": "string", "count": 0, "reacted_by_self": false }
  ],
  "attachments": [
    {
      "ext_ref": "string",
      "filename": "string",
      "mime": "string",
      "size_bytes": 0,
      "thumb_ext_ref": "string?",
      "blob_id": "string?"
    }
  ],
  "read_receipt": {
    "read_count": 0,
    "unread_count": 0,
    "read_by_ext_ids": ["string"]
  },
  "mail_meta": {
    "subject": "string",
    "to": ["string"],
    "cc": ["string"],
    "bcc": ["string"],
    "in_reply_to": "string?",
    "is_starred": false
  },
  "edited_ts_ms": 0,
  "deleted_at_ms": 0,
  "raw_meta_json": "string?"
}

// users (live presence stays in-memory via event/ephemeral)
{
  "plugin_id": "string",
  "workspace_id": "string",
  "ext_user_id": "string",
  "display_name": "string",
  "handle": "string",
  "email": "string?",
  "department": "string?",
  "title": "string?",
  "avatar_ext_ref": "string?",
  "avatar_blob_id": "string?",
  "is_bot": false,
  "is_self": false
}
```

### Adapter Chat/Mail RPCs (over `ws-ext/v1`)

| Direction | Method | Purpose |
|---|---|---|
| Host -> Ext | `users/get` | Fetch user profiles by `ext_user_ids[]` on cache miss |
| Host -> Ext | `users/search` | Lazy organization/user directory lookup for compose/DM picker |
| Host -> Ext | `conversation/members` | Lazy fetch of conversation member roster |
| Host -> Ext | `conversation/open_dm` | Open or resolve DM/MPIM conversation for target `ext_user_ids[]` |
| Host -> Ext | `msg/send` | Send message (`conversation_ext_id`, `client_msg_id`, `text_md`, `thread_root_id?`, `thread_broadcast?`, `reply_to_ext_msg_id?`, `mentions?`, `attachments[]`; empty text allowed when `attachments[]` non-empty) |
| Host -> Ext | `msg/edit` | Edit existing message when `edit` capability is declared |
| Host -> Ext | `msg/delete` | Delete message when `delete` capability is declared |
| Host -> Ext | `msg/react` | Toggle/add/remove reaction when `reactions` capability is declared |
| Host -> Ext | `msg/mark_read` | Monotonically advance remote read cursor `(conversation_ext_id, up_to_ext_msg_id)` |
| Host -> Ext | `search/remote` | Optional server-side search when `search_remote` is declared |

## Constraints

- **Repo & shipped-surface boundary (`AGENTS.md` Architecture Rules 1 & 4; `ai-docs/manuals/shipped-surface-boundary.md`):**
  - Zero corporate-internal endpoints, vendor names, or proprietary HTTP-hooking
    adapters in `agents-plugin-tool/` or `ai-docs/`. Any reference deliverable
    in the repository must be a downstream-clean **Deterministic Mock Adapter**
    (`ws-ext/v1` simulator) or **Python Adapter SDK/Template**.
- **Performance & Windows AV (`ai-docs/manuals/performance.md`):**
  - Store normalized messages in the Go-owned SQLite WAL+FTS5 cache (single held
    connection, Rule 4), keep live `presence`/`typing`/`read_cursor_live` in
    memory via `event/ephemeral`, and store large binary attachments as
    hash/ID-keyed Type 5 files outside SQLite. Render lists via
    keyed/incremental DOM updates rather than full-list `innerHTML` rebuilds.
- **Visual design (`ai-docs/manuals/dashboard-style.md`):**
  - Style the unified Chat & Mail client views, capability-gated toolbars, and
    `<wsext:.../>` progressive-enhancement cards using Werkschaft's borderless
    Material tonal surface ladder (`--wb-bg` / `--wb-card` / `--wb-muted`),
    `--wb-*` tokens, and compact icon controls.
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`):**
  - T0 additive surface; preserve backward compatibility across existing
    dashboard views and `ws-ext/v1` protocol versions.

## Phases

### Phase 1: Capability Option Set Contract & Normalized Slack-Style Chat/Mail Schema

*Depends on `261127-feat-ws-plugin-marketplace-python-ipc#phase3` (extension host + Go SQLite WAL+FTS5 cache).*

1. **Capability Option Set contract:**
   - Implement negotiation and storage of the fine-grained Capability Option Set
     across Domains (`chat`, `mail`), Conversations (`channels`, `dm`, `mpim`,
     `open_dm`, `member_roster`, `user_directory`, `threads`,
     `thread_broadcast`, `quoted_replies`, `presence`, `typing`), Messages
     (`send`, `edit`, `delete`, `reactions`, `mentions`, `attachments_in`,
     `attachments_out`, `read_receipts`, `pin`, `search_remote`, `rich_ext_tags`,
     reserved `interactive_actions`), and Sync & Auth (`sync_push`,
     `sync_backfill`, `webhook_ingress`, `interactive_auth`, reserved
     `daemon_events`), ensuring graceful UI/API degradation for unsupported
     features while keeping local SQLite FTS5 search always enabled.
2. **Normalized SQLite WAL+FTS5 schema & reconcile semantics:**
   - Implement Go-owned SQLite tables and FTS5 indexes matching the exact
     `workspace`, `conversation` (with read-state split `last_read_ext_msg_id` /
     `last_read_ts_ms` plus `unread_count` / `unread_mention_count`),
     `message` (composite key, `(ts_ms, seq, ext_msg_id)` / `sort_key`
     ordering, `client_msg_id` echo merge, `thread_root_id` + `thread_broadcast`
     distinct from `reply_to_ext_msg_id` + `reply_preview`, full-replacement
     `reactions[]`, lazy `attachments[]`, `read_receipt`, `mail_meta`,
     `edited_ts_ms`, `deleted_at_ms` tombstone, `raw_meta_json`), and `users`
     schema, plus per-conversation `agent_read_opt_in` metadata defaulting to
     `false` for `261201-feat-ws-ext-chat-mcp-integration`.
   - Implement `cache/upsert` `delta` / `replace_snapshot` reconciliation and
     the adapter RPC bindings (`users/get`, `users/search`,
     `conversation/members`, `conversation/open_dm`, `msg/send` with
     multi-attachment & empty-text support, `msg/edit`, `msg/delete`,
     `msg/react`, `msg/mark_read`, `search/remote`).
3. **Verification:**
   - Schema migration, FTS5 search, deterministic ordering/`client_msg_id` echo
     merge, tombstone/reaction replacement, capability negotiation, and graceful
     degradation tests across minimal vs. full capability sets.

### Phase 2: `<wsext:.../>` In-Band Progressive-Enhancement Parser & Renderer

*Depends on Phase 1 schema & contract.*

1. **Safe in-band tag parser/sanitizer:**
   - Implement a strict parser and sanitizer for Phase 1 read-only
     `<wsext:.../>` extension tags embedded in message bodies, extracting
     structured payload metadata into `ext_tags_json` with clean
     `plain_fallback` equivalence when stripped, unsupported, or viewed in
     plain-text surfaces.
2. **Progressive-enhancement card & lazy `<wsext:image>` renderer:**
   - Render supported `<wsext:.../>` blocks as sanitized tonal cards in the
     dashboard client while keeping untrusted markup sandboxed (no raw HTML/JS
     injection).
   - Resolve `<wsext:image ref="..."/>` lazily through the Go daemon's
     `blob/fetch` pipeline (with in-flight dedup) so cookie-gated inline images
     never require direct browser fetches. Reserve `interactive_actions`
     (`ext/action`) for Phase 2 of the extension protocol.
3. **Verification:**
   - Fuzz/unit tests for malformed tags, XSS/script injection rejection,
     `<wsext:image ref="..."/>` daemon-mediated lazy resolution, and plain-text
     fallback equivalence.

### Phase 3: Unified Dashboard Chat & Mail Client Surface & Extension Hook Bindings

*Depends on Phase 1 and Phase 2.*

1. **Daemon API & extension hook bindings:**
   - Add daemon routes bridging the dashboard client to cached SQLite
     conversations/threads/messages, `sync/now(conversation_ext_id?)` on room
     open/refresh, lazy org directory & DM creation (`users/search`,
     `conversation/members`, `conversation/open_dm`), live send/edit/delete/react
     actions validated against adapter `limits` and Capability Option Set,
     monotonic `msg/mark_read`, lazy Type 5 blob/thumbnail routes, and
     in-memory `event/ephemeral` SSE/push updates (`typing`, `presence`,
     `read_cursor_live`).
   - Expose the Dashboard draft & 1-click owner approval tray seam consumed by
     `261201-feat-ws-ext-chat-mcp-integration` (`ws/ext.chat.propose_message` /
     `ws/ext.chat.propose_reaction`).
2. **Dashboard Chat & Mail UI:**
   - Build the unified Chat & Mail client view following
     `ai-docs/manuals/dashboard-style.md` (workspace/conversation sidebar with
     unread & mention badges, message timeline with "New messages" unread
     divider, thread drawer distinct from quoted replies, FTS5 + optional
     `search_remote` search bar, capability-gated compose/reply bar supporting
     multi-attachment sends and `limits` pre-send validation, `<wsext:.../>`
     card rendering, and draft/1-click-approval tray) with full `wsi18n`
     localization and keyed incremental DOM updates.
3. **Verification:**
   - End-to-end Go + frontend tests verifying send/echo-merge/receive/search,
     unread divider & `msg/mark_read`, capability gating (disabled/hidden
     unsupported actions), `limits` pre-send validation, lazy blob/thumbnail
     delivery, draft/approval tray hooks, and keyed DOM updates.

### Phase 4: Deterministic Mock Adapter (`ws-ext/v1` Simulator) & Python Adapter SDK/Template

*Depends on Phase 3.*

1. **Deterministic Mock Adapter (full `ws-ext/v1` simulator):**
   - Ship a downstream-clean Deterministic Mock Adapter package implementing
     the full `ws-ext/v1` contract: channels (`channel_public`,
     `channel_private`), DM/MPIM + `open_dm`, threads + `thread_broadcast` +
     quoted replies, reactions, multi-attachments + thumbnails, `<wsext:.../>`
     cards + `<wsext:image ref="..."/>`, simulated `RATE_LIMITED` +
     `retry_after_ms`, multi-step `auth/reauth_required` -> `auth/submit`
     challenges, `history/fetch` backfill, `sync/cursor_*`, and
     `event/ephemeral` streams.
2. **Python Adapter SDK / Template:**
   - Provide a clean stdlib-first Python Adapter SDK/Template demonstrating
     `ws-extension-marketplace/v1` packaging, `ws-ext/v1` NDJSON framing,
     `config_schema` + 2-tier `wscred` usage, Capability Option Set
     declaration, `cache/upsert`, and Type 5 blob staging for downstream plugin
     authors.
3. **Verification:**
   - Automated E2E integration suite installing and running the Deterministic
     Mock Adapter over the `ws-ext/v1` stdio JSON-RPC host exercising the full
     dashboard and schema flows with zero external network or corporate
     dependencies.
