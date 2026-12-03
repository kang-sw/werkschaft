---
title: "공통 채팅·메일 클라이언트 인터페이스 및 플러그인 어댑터 확장"
blocked-by: 261127-feat-ws-plugin-marketplace-python-ipc#phase3
related:
  261127-feat-ws-plugin-marketplace-python-ipc: provides ws-extension-marketplace/v1, ws-ext/v1 extension host, and Go SQLite WAL+FTS5 cache
  261201-feat-ws-ext-chat-mcp-integration: agent and Companion MCP tools (ws/ext.chat.*) layered atop this schema and Dashboard draft/approval UI
  261112-research-ws-daemon-extension-protocol-chat-adapter: Phase 2 external WebSocket transport and reserved interactive_actions / daemon_events hooks
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: f6e7c60d8d1e36eb
sage-review-design-reviewed: f6e7c60d8d1e36eb
completed: 2026-12-03
---

# Common Chat & Mail Client Interface and Pluggable Adapter Extension

## Background

Users want unified visibility and interaction across external chat and mail
systems from within the Werkschaft dashboard, including rich structured
messages and local full-text search. However, per `AGENTS.md` Architecture Rules
1 and 4 and `ai-docs/manuals/shipped-surface-boundary.md`, `devenv` is a
downstream-neutral meta-workflow product: proprietary or corporate-internal
HTTP-hooking chat/mail adapters must never be embedded inside this repository.

By building atop the extension marketplace, `ws-ext/v1` stdio JSON-RPC host
(`agents-plugin-tool/internal/wsext/`), and Go-owned SQLite WAL+FTS5 cache
(`ext-cache.sqlite`) defined in `261127-feat-ws-plugin-marketplace-python-ipc`,
Werkschaft ships a generic Slack-style Chat & Mail client core UI/API,
fine-grained capability negotiation contract, and progressive-enhancement
rendering pipeline while keeping environment-specific adapters external.

## Decisions

*(Settled on whiteboard `(1737)=a`, refined by `2026-12-01 chat-adapter`
`(05)=a`, `(07)=a`, `(09)=ok`, `(15)=a`, `(18)=ok`, and finalized by
`2026-12-02 chat-drawer` `(39)=a`, `(40)=ok`, `(41)=a`, `(42)=a`, `(43)=a`,
`(44)=a`, plus ready-promotion review items `(45)` (auto-confirmed technical),
`(46)=ok`, `(47)=a`)*

- **Drawer `domain` semantics — settled `(46)=ok`:**
  - **Chosen:** A drawer's `domain` (`chat` | `mail`) selects only its handle
    icon, its unread/mention badge source (`mail`: unread messages in
    `mail_folder` conversations; `chat`: unread across non-mail
    conversations), and its default landing rail tab (`Mail` / `Chat`). Rail
    tabs stay gated by plugin capabilities alone, so a `chat` drawer on a
    chat+mail plugin still shows `Mail` and vice versa. One plugin may back
    several drawers of any domain mix. `POST /api/ext/chat/drawers` rejects
    (`400`) a `domain` the plugin does not declare when `capabilities_known` is
    true; when capabilities are unknown it accepts, and a drawer whose plugin
    later proves not to declare that domain renders a "domain not supported by
    this plugin" empty state with the remove action. Evidence: the approved
    mockup `app.js` gates rail tabs only on `caps.has(t.cap)` and uses drawer
    `kind` only for the handle badge and initial `activeTab`; `(39)` requires
    multiple user-labeled plugin instances.
  - **Rejected:** Letting `domain` hide rail tabs (a `mail` drawer hiding
    `Chat`/`Contacts`), which contradicts the approved mockup; one drawer per
    plugin.
- **Mail compose target via `folder_role` — settled `(47)=a`:**
  - **Chosen:** Add optional `folder_role`
    (`inbox | sent | drafts | trash | archive | junk | ''`, default `''`) to
    `chat.conversation` (`Columns`, JSON schema, and `chat_conversations`
    projection column). The Mail composer sends new mail and replies with
    `conversation_ext_id` = the workspace's `folder_role == "sent"` folder,
    falling back to the currently selected folder when no folder declares
    `sent`; the optimistic pending row lives in that target folder and the
    echo-merge path is unchanged.
  - **Rejected:** (b) empty `conversation_ext_id` with an adapter-chosen
    folder returned in the response (needs a host "Outbox" pending list,
    cross-conversation echo-merge by `client_msg_id`, and a response-shape
    change); (c) always sending to the currently selected folder (mail sent
    while viewing Inbox lands in Inbox, contradicting the mockup).

- **Downstream-neutral core vs. external adapters — settled `(1737)=a`:**
  - **Chosen:** Keep **only** the generic, downstream-neutral architecture in
    `devenv`:
    1. Unified Chat & Mail client core UI and daemon API.
    2. Per-adapter **Capability Option Set** enabling graceful feature
       degradation across chat, mail, directory/org tree, threading, reactions,
       and attachment capabilities.
    3. Go-owned local **SQLite WAL+FTS5 cache DB** (`ext-cache.sqlite`) for fast
       offline/local search and timeline rendering without multi-process SQLite
       contention.
    4. **`<wsext:.../>` in-band progressive-enhancement extension tags** for
       rich cross-client payloads that degrade cleanly to plain text/links when
       unsupported by a target adapter or viewer.
    External or private adapters stay strictly outside `devenv` as external
    plugins installed through `ws-extension-marketplace/v1`.
  - **Rejected:** Bundling organization-specific chat/mail scrapers or
    proprietary adapters inside `agents-plugin-tool/`.
- **Slack-style conceptual chat topology + `mail` retention — settled `(05)=a`, `(09)=ok`:**
  - **Chosen:** Refine the vendor-neutral domain model around Slack's
    conceptual chat topology (`workspace` -> `conversation` ->
    `thread`/`message` + `users` + optional `org_node`) while retaining `mail`
    (`mail_folder`, `mail_meta`) and adapter-specific features through the
    Capability Option Set and `<wsext:.../>`.
  - **Rejected:** Emulating literal Slack HTTP/WebSocket wire APIs; dropping
    `mail` from the unified model.
- **Generalized top-right drawer `+` menu & per-instance drawer handles — settled `(39)=a`, `(44)=a`:**
  - **Chosen:** Generalize the Variant D top-right `#tkadd` (`+`) button into a
    universal Plugin/Drawer add popover (`New Chat Plugin`,
    `New Tracker Repository`, `New Mail Adapter`, and a `Settings -> Extensions`
    link) while preserving full backward compatibility with existing Tracker
    stores. Each added chat/mail plugin instance mounts a `26px` labeled pill
    handle in the top-right drawer strip (`#tkhandles`) alongside Tracker
    handles (icon, user-editable label, connection dot, unread/mention badge,
    active fold chevron) opening a drop-down drawer sheet matching `.tk-drawer`
    geometry. Approved visual reference:
    `ai-docs/assets/mockups/261202/chat-drawer-client/index.html` (commit
    `664ac26fc`).
  - **Rejected:** Adding a separate top-level sidebar/page outside the top-right
    drawer strip; hardcoding a single global "Chat" button that cannot host
    multiple user-labeled plugin instances; replacing `#tkadd` with a
    chat-only launcher that breaks Tracker registration.
- **`ext-cache.sqlite` storage architecture (uniform wire + atomic Go projection, T0 transparent) — settled `(40)=ok`:**
  - **Chosen:** Keep the adapter-facing `cache/upsert` wire contract uniform
    through `CacheStore.RegisterRecordType` and `CacheStore.Upsert`
    (`ext_records` + `ext_records_fts`) for `chat.workspace`,
    `chat.conversation`, `chat.message`, `chat.user`, and `chat.org_node`. Add
    an atomic same-transaction Go projection hook (`RecordProjector`) in
    `CacheStore` writing additive `CREATE TABLE IF NOT EXISTS` tables
    (`chat_workspaces`, `chat_conversations`, `chat_messages`,
    `chat_messages_fts`, `chat_users`, `chat_org_nodes`,
    `chat_conversation_host_prefs`, `chat_proposals`, `chat_drawers`) while
    keeping `meta.schema_version = 1` (`CacheSchemaVersion = 1` in
    `agents-plugin-tool/internal/wsext/cache.go`). Host-owned settings
    (`agent_read_opt_in` default `0`, `allow_approval_mode` default `0`,
    `local_last_read_ext_msg_id`, `local_last_read_ts_ms`, `pinned_local`) live
    strictly in `chat_conversation_host_prefs` so adapter `cache/upsert`
    snapshots can never clobber host-owned opt-in or local read markers.
  - **Rejected:** Bumping `meta.schema_version` to `2` (would trigger
    `ErrCacheNewerSchema` on older binaries — unnecessary T3 boundary); storing
    host-owned opt-in/read markers inside adapter-written `ext_records.data_json`
    (vulnerable to `replace_snapshot` clobber); querying unindexed JSON blobs
    from `ext_records` directly for timeline pagination; opening a second SQLite
    connection (blocked by `PRAGMA locking_mode=EXCLUSIVE` in `cache.go`).
- **Projector schema validation = per-record pre-write rejection — auto-confirmed technical `(45)`:**
  - **Chosen:** `RecordProjector.Validate` runs on each merged non-tombstone
    record before the `ext_records` write; a failure becomes one
    `CacheUpsertRejection` and the rest of the batch commits, matching the
    existing per-record contract of `CacheStore.Upsert`
    (`agents-plugin-tool/internal/wsext/cache.go`, doc comment on `Upsert`).
    The `mail_meta.subject` key (a string, possibly empty) is required whenever
    `mail_meta` is present, checked on the message record itself.
  - **Rejected:** Aborting the whole `cache/upsert` transaction on a projector
    validation failure (one malformed record would drop every valid record in
    the batch, contradicting the existing per-record contract); validating
    inside `OnUpsert` after the `ext_records` write (leaves `ext_records` and
    `chat_*` divergent for the rejected record); requiring `mail_meta.subject`
    via a `chat_conversations.kind == 'mail_folder'` lookup (fails spuriously
    when a message arrives before its conversation record); requiring a
    non-empty subject (rejects legitimate empty-subject mail).
- **Default unsupported-feature UI policy = Hide — settled `(41)=a`:**
  - **Chosen:** Unsupported navigation tabs (`Contacts`, `Org Chart`, `Mail`,
    `#Channels` when `channels: false`) and unsupported message/composer actions
    default to **hidden** (allowing an optional disabled+tooltip placeholder
    only where hiding would break layout predictability). Group-chat-only
    adapters (`channels: false, mpim: true, dm: true`) render group/DM rooms
    cleanly without fabricating `#channels`.
  - **Rejected:** Showing every disabled button and empty tab by default across
    minimal adapters (visual clutter on Lv.1 and group-chat-only adapters);
    fabricating synthetic `#general` channels when `channels: false`.
- **Drawer internal navigation = left `60px` vertical icon+label rail — settled `(42)=a`:**
  - **Chosen:** Use a Slack-style `60px` left vertical rail inside the drop-down
    drawer (`Chat`, `Contacts`, `Org Chart`, `Mail`, `Search`) so the top drawer
    header stays slim like `.tk-title` and vertical message viewport height is
    maximized.
  - **Rejected:** Horizontal secondary tab strip stacked below the drawer
    header (reduces timeline height and crowds narrow viewports); burying
    Contacts/Org/Mail inside a dropdown menu.
- **Optional `org_tree` capability & `org/tree` RPC with automatic fallback — settled `(43)=a`:**
  - **Chosen:** Add `org_tree` to the `conversations` / directory capability
    group, define the `org/tree` RPC and `chat.org_node` record type
    (hierarchical departments, `parent_org_node_ext_id`, `sort_order`,
    `member_count`), and automatically fall back to a flat `department`-grouped
    view built from `chat_users` when `user_directory` is supported without
    `org_tree`.
  - **Rejected:** Requiring every adapter to synthesize a hierarchy; omitting
    native org charts for adapters whose upstream APIs expose tree nodes.
- **Fine-grained Capability Option Set & local FTS5 baseline — settled `(09)=ok`, `(18)=ok`:**
  - **Chosen:** Declare explicit capabilities across Domains, Conversations,
    Messages, and Sync & Auth (exact set below). Local Go SQLite FTS5 search is
    always available regardless of whether an adapter advertises
    `search_remote`.
  - **Rejected:** Coarse capability tiers on the wire (Lv.1–Lv.4 are test/UI
    presets only, never wire protocol enums).
- **Read-state split, thread vs. reply distinction & lazy directory RPCs — settled `(09)=ok`, `(18)=ok`:**
  - **Chosen:** Track both `last_read_ext_msg_id` / `last_read_ts_ms` (for the
    "New messages" divider and monotonic `msg/mark_read`) AND server-reported
    `unread_count` + `unread_mention_count`. Keep `thread_root_id` +
    `thread_broadcast` strictly distinct from `reply_to_ext_msg_id` +
    `reply_preview`. Provide lazy RPCs `users/get`, `users/search`, `org/tree`,
    `conversation/members`, `conversation/open_dm`, multi-attachment `msg/send`
    (allowing empty text when attachments are present), and
    `sync/now(conversation_ext_id?)` on drawer/room open.
  - **Rejected:** Folding quoted replies into thread roots; eager full-org user
    sync at startup.
- **Phase 1 read-only `<wsext:.../>` tags & lazy `<wsext:image>` resolution — settled `(07)=a`, `(18)=ok`:**
  - **Chosen:** Phase 1 rich payloads use Markdown + `<wsext:.../>` read-only
    progressive-enhancement tags with plain-text fallback, resolving
    `<wsext:image ref="..."/>` lazily through `Supervisor.BlobFetch` (`blob/fetch`
    with in-flight dedup) so cookie-gated inline images never require direct
    browser fetches. Reserve `interactive_actions` (`ext/action`) for Phase 2.
  - **Rejected:** Full Block Kit AST + interactive modals in Phase 1; deferring
    all cards to Phase 4 iframes; allowing direct browser fetches to upstream
    image URLs.
- **Phase 4 reference deliverables — settled `(15)=a`:**
  - **Chosen:** Ship a **Deterministic Mock Adapter (full `ws-ext/v1` protocol
    simulator)** and a **stdlib-first Python Adapter SDK/Template** strictly
    under `agents-plugin-tool/` as the Phase 4 downstream-clean deliverables. Do
    not ship an undogfooded Slack adapter inside `devenv`; real service adapters
    live as external marketplace plugins.
  - **Rejected:** Shipping an undogfooded Slack Socket Mode adapter in `devenv`;
    IMAP/SMTP-only reference; placing SDK/mock code in loose root directories.
- **Compatibility tier — T0 transparent (`ai-docs/manuals/release-compatibility.md`):**
  - **Verdict:** **T0 transparent** (patch-eligible).
  - **Source-backed evidence:**
    - `agents-plugin-tool/internal/wsext/cache.go` checks `meta.schema_version > CacheSchemaVersion` (`CacheSchemaVersion = 1`) in `CacheStore.migrate` and ignores unrelated tables. Keeping `CacheSchemaVersion = 1` and creating all `chat_*` tables with `CREATE TABLE IF NOT EXISTS` ensures an older binary opens `ext-cache.sqlite` cleanly, continues reading/writing `ext_records`/`ext_records_fts`/`sync_cursors`/`ext_blobs`, and leaves additive `chat_*` tables untouched (an older binary registers no `chat.*` record types, so it cannot write `chat.*` records). The one downgrade drift — an uninstall on an older binary deleting `ext_records` but leaving `chat_*` rows — is repaired by the orphan purge in `RegisterProjector`/`Migrate` when the newer binary reopens the DB.
    - `agents-plugin-tool/internal/wsext/state.go` (`extensions-state.json`) is not structurally changed because per-instance drawer bindings live in `ext-cache.sqlite`'s additive `chat_drawers` table.
    - All new HTTP/SSE endpoints live under the new `/api/ext/chat/*` prefix; existing `/api/extensions/*`, `/api/ext/{id}/webhook/*`, `/api/ext/{id}/oauth/callback`, and Tracker `/tracker/*` routes keep identical wire semantics.
    - All new `ws-ext/v1` methods (`msg/*`, `users/*`, `org/tree`, `conversation/*`, `search/remote`) are optional capability-gated RPCs atop existing `ProtocolV1 = "ws-ext/v1"` (`agents-plugin-tool/internal/wsext/protocol.go`); the only change to existing core params is the additive optional `workspace_id,omitempty` on `SyncNowParams` / `HistoryFetchParams`, which older adapters ignore; existing `/mcp` hello and MCP tools are unchanged.

## Domain Model & Wire Contracts

### Capability Option Set

Adapters advertise a flat string array in `InitializeResult.Capabilities`
(`agents-plugin-tool/internal/wsext/protocol.go`). The canonical chat/mail
capability identifiers are grouped conceptually as follows:

```yaml
domains:
  - chat                  # chat rooms (channels / dm / mpim / feed)
  - mail                  # mail folders (kind: "mail_folder") & mail_meta headers
conversations:
  - channels              # channel_public / channel_private rooms
  - dm                    # 1:1 direct messages
  - mpim                  # multi-party direct / group chats
  - open_dm               # supports conversation/open_dm RPC
  - member_roster         # supports conversation/members RPC
  - user_directory        # supports users/search RPC & Contacts rail tab
  - org_tree              # supports org/tree RPC & chat.org_node hierarchical Org Chart
  - threads               # supports thread_root_id replies
  - thread_broadcast      # supports thread_broadcast: true also-send-to-channel
  - quoted_replies        # supports reply_to_ext_msg_id + reply_preview
  - presence              # emits event/ephemeral kind="presence"
  - typing                # emits event/ephemeral kind="typing"
messages:
  - send                  # supports msg/send RPC
  - edit                  # supports msg/edit RPC
  - delete                # supports msg/delete RPC
  - reactions             # supports msg/react RPC
  - mentions              # supports structured mentions[] on send/receive
  - attachments_in        # incoming attachments[] + blob/fetch
  - attachments_out       # outbound attachments[] on msg/send
  - read_receipts         # per-message read_receipt metadata
  - pin                   # pinned message/conversation metadata
  - search_remote         # supports search/remote RPC (local FTS5 is ALWAYS enabled)
  - rich_ext_tags         # emits <wsext:.../> in-band progressive-enhancement tags
  - interactive_actions   # reserved protocol stage 2 (MethodExtAction = "ext/action")
sync_and_auth:
  - sync_push             # long-lived sync/start push loop
  - sync_backfill         # supports history/fetch pagination
  - webhook_ingress       # receives loopback webhook via ext/http_request
  - interactive_auth      # supports auth/reauth_required + auth/submit
  - daemon_events         # reserved protocol stage 2 (MethodHostEvent = "host/event")
```

**Host-owned capabilities (never declared by adapters):**
- Local SQLite FTS5 search (`chat_messages_fts`) is always active regardless of
  `search_remote`.
- Per-conversation `agent_read_opt_in` (default `false`),
  `allow_approval_mode` (default `false`), and the Dashboard draft / 1-click
  approval tray (`chat_proposals`, consumed by
  `261201-feat-ws-ext-chat-mcp-integration`) are host-owned controls enforced by
  the Go daemon for every chat/mail adapter. (The HTML mockup exposes them as
  preview toggles only for visual demonstration.)

### `RecordTypeSpec` Definitions (`wsext.CacheStore`)

All five chat/mail record types are registered with `CacheStore.RegisterRecordType`
(`agents-plugin-tool/internal/wsext/cache.go`) by `internal/wschat` at daemon
startup. Every spec satisfies `cache.go`'s compiled invariants:
- `Name` matches `^[a-z][a-z0-9_.-]{0,63}$`.
- All `KeyFields`, `Columns`, and `IndexedFields` match `^[a-zA-Z][a-zA-Z0-9_]{0,63}$`.
- `plugin_id` is supplied by the supervisor to `CacheStore.Upsert(ctx, pluginID, params)`
  and stored in `ext_records.plugin_id` — it is never placed in `KeyFields` or `Columns`.
- `SnapshotScopeFields`, when non-empty, is a prefix of `KeyFields`
  (`compileRecordTypeSpec` rejects a non-prefix scope; an empty scope compiles but
  `replace_snapshot` then requires at least one key-prefix field and is refused,
  `agents-plugin-tool/internal/wsext/cache.go#L456-L465`,
  `agents-plugin-tool/internal/wsext/cache.go#L703`). Every spec below declares a
  non-empty scope.
- `IndexedFields` is strictly a subset of `Columns ∪ KeyFields`.
- Unknown keys in `rec.Data` are rejected per-record by `validateRecordData` while
  valid records in the same `cache/upsert` batch still commit atomically.

| `Name` | `KeyFields` | `SnapshotScopeFields` (prefix of `KeyFields`) | `Columns` (allowed keys in `rec.Data`) | `IndexedFields` (for `ext_records_fts`) |
|---|---|---|---|---|
| `chat.workspace` | `["workspace_id"]` | `["workspace_id"]` | `["display_name", "icon_ext_ref", "icon_blob_id", "raw_meta_json"]` | `["display_name"]` |
| `chat.conversation` | `["workspace_id", "conv_id"]` | `["workspace_id"]` | `["kind", "display_name", "parent_ext_id", "folder_role", "topic", "is_archived", "is_muted", "is_pinned", "last_activity_ts_ms", "last_read_ext_msg_id", "last_read_ts_ms", "unread_count", "unread_mention_count", "member_count", "raw_meta_json"]` | `["display_name", "topic"]` |
| `chat.message` | `["workspace_id", "conv_id", "ext_msg_id"]` | `["workspace_id", "conv_id"]` | `["client_msg_id", "ts_ms", "seq", "sort_key", "msg_kind", "sender_ext_id", "thread_root_id", "thread_broadcast", "reply_to_ext_msg_id", "reply_preview", "text_md", "plain_fallback", "ext_tags_json", "mentions", "reactions", "attachments", "read_receipt", "mail_meta", "edited_ts_ms", "deleted_at_ms", "raw_meta_json"]` | `["plain_fallback", "text_md"]` |
| `chat.user` | `["workspace_id", "ext_user_id"]` | `["workspace_id"]` | `["display_name", "handle", "email", "department", "title", "org_node_ext_id", "avatar_ext_ref", "avatar_blob_id", "is_bot", "is_self", "raw_meta_json"]` | `["display_name", "handle", "email", "department", "title"]` |
| `chat.org_node` | `["workspace_id", "org_node_ext_id"]` | `["workspace_id"]` | `["parent_org_node_ext_id", "display_name", "sort_order", "member_count", "leader_ext_user_id", "raw_meta_json"]` | `["display_name"]` |

**Snapshot scope rules:**
- `replace_snapshot` on `chat.conversation`, `chat.user`, or `chat.org_node`
  supplies `scope: { "type": "<name>", "workspace_id": "<ws>" }` to reconcile all
  live rows of that type within one workspace.
- `replace_snapshot` on `chat.message` supplies
  `scope: { "type": "chat.message", "workspace_id": "<ws>", "conv_id": "<conv>" }`
  to replace the **full cached message set** of that conversation: the
  `CacheStore.Upsert` sweep tombstones every live `chat.message` row under that
  prefix that the batch does not list, including older pages fetched by
  `history/fetch`. Paging windows (latest-N, `history/fetch` pages) and
  incremental sync therefore always use `mode: "delta"`; the Python SDK's
  `CacheUpsertBuilder` and the Deterministic Mock Adapter follow this rule.
- A `chat.message` row with `tombstone = 1` (explicit delta tombstone or a
  snapshot sweep) means "absent upstream" and is **hidden** from timelines and
  threads; a user-visible deletion is signalled by `deleted_at_ms > 0` and
  renders as "Message deleted".
- Because `cache.go` requires at least one key-prefix field for `replace_snapshot`,
  removing a workspace uses `mode: "delta"` with `tombstone: true` on
  `{ "type": "chat.workspace", "key": { "workspace_id": "<ws>" }, "tombstone": true }`.
  The projector does not cascade-tombstone child rows (they stay consistent
  with `ext_records`); instead every `internal/wschat` list/search query
  excludes rows whose `(plugin_id, workspace_ext_id)` has a tombstoned
  `chat_workspaces` row, and a `chat_drawers` row bound to that
  `workspace_ext_id` renders a "workspace removed" empty state with the
  overflow-menu remove action. A later non-tombstone upsert of the workspace
  makes its children visible again.
- Host-owned fields (`agent_read_opt_in`, `allow_approval_mode`,
  `local_last_read_ext_msg_id`, `local_last_read_ts_ms`, `pinned_local`) are
  intentionally excluded from `chat.conversation` `Columns`; any adapter
  attempting to send them is rejected per-record by `validateRecordData`.

**Field-name mapping across layers:**
- `ext_records` `KeyFields` and `261201-feat-ws-ext-chat-mcp-integration` MCP
  arguments use `workspace_id` and `conv_id`.
- `ws-ext/v1` core RPCs (`SyncNowParams`, `HistoryFetchParams` in `protocol.go`)
  and chat RPCs use `conversation_ext_id` (mapping 1:1 to `conv_id`) and
  optional `workspace_id` (mapping 1:1 to `workspace_ext_id`).
- Additive SQLite projection tables use `workspace_ext_id` and
  `conversation_ext_id` as column names to prevent ambiguity with Werkschaft's
  own workspace/conversation entities.

### Normalized Record JSON Schemas

In `cache/upsert`, each `CacheUpsertRecord` carries `{ type, key, data, tombstone? }`.
Required fields must be non-empty on initial insert; omitted optional fields
default to empty string, `0`, `false`, or `[]`/`null` as shown. In `mode: "delta"`,
`CacheStore.Upsert` shallow-merges top-level keys of `data` (whole-field
replacement for arrays/objects such as `reactions[]` and `attachments[]`).

#### 1. `chat.workspace`

```json
{
  "type": "chat.workspace",
  "key": { "workspace_id": "string (required, non-empty scalar)" },
  "data": {
    "display_name": "string (required)",
    "icon_ext_ref": "string? (optional; resolved via blob/fetch purpose=avatar)",
    "icon_blob_id": "string? (optional; committed blob_id)",
    "raw_meta_json": "string? (optional; opaque JSON object string, <= 16 KiB)"
  }
}
```

#### 2. `chat.conversation`

```json
{
  "type": "chat.conversation",
  "key": {
    "workspace_id": "string (required)",
    "conv_id": "string (required)"
  },
  "data": {
    "kind": "channel_public | channel_private | dm | mpim | mail_folder | feed (required)",
    "display_name": "string (required)",
    "parent_ext_id": "string? (optional; parent folder/category ext_id for mail_folder or channel groups)",
    "folder_role": "inbox | sent | drafts | trash | archive | junk | '' (optional, default ''; meaningful only for kind=='mail_folder'; the Mail composer targets the 'sent' folder)",
    "topic": "string? (optional, default '')",
    "is_archived": "boolean (optional, default false)",
    "is_muted": "boolean (optional, default false)",
    "is_pinned": "boolean (optional, default false; remote pin state)",
    "last_activity_ts_ms": "int64 (optional, default 0; UTC epoch ms)",
    "last_read_ext_msg_id": "string? (optional; remote read cursor)",
    "last_read_ts_ms": "int64 (optional, default 0; remote read cursor timestamp)",
    "unread_count": "int64 (optional, default 0; server-reported unread count)",
    "unread_mention_count": "int64 (optional, default 0; server-reported mention count)",
    "member_count": "int64 (optional, default 0)",
    "raw_meta_json": "string? (optional, <= 16 KiB)"
  }
}
```

#### 3. `chat.message`

```json
{
  "type": "chat.message",
  "key": {
    "workspace_id": "string (required)",
    "conv_id": "string (required)",
    "ext_msg_id": "string (required)"
  },
  "data": {
    "client_msg_id": "string? (optional; idempotency & optimistic echo-merge key)",
    "ts_ms": "int64 (required; UTC epoch ms, >= 0)",
    "seq": "int64 (optional, default 0; monotonic tie-breaker within same ts_ms)",
    "sort_key": "string? (optional; <= 128 UTF-8 bytes; host synthesizes '%020d:%020d' from ts_ms,seq when empty)",
    "msg_kind": "user | system | bot | notice (optional, default 'user')",
    "sender_ext_id": "string? (optional; references chat.user.ext_user_id)",
    "thread_root_id": "string? (optional; non-empty only for thread replies, distinct from quoted replies)",
    "thread_broadcast": "boolean (optional, default false; true if thread reply also broadcasts to main timeline)",
    "reply_to_ext_msg_id": "string? (optional; quoted-reply target, distinct from thread_root_id)",
    "reply_preview": {
      "sender_name": "string",
      "snippet": "string"
    },
    "text_md": "string (optional, default ''; Markdown with optional <wsext:.../> tags)",
    "plain_fallback": "string (optional; when empty, the Phase 2 Go parser derives it from text_md; until Phase 2 lands the projector stores text_md verbatim)",
    "ext_tags_json": "string? (optional; overwritten/validated by the Phase 2 Go parser; stored as '' until Phase 2 lands)",
    "mentions": [
      { "ext_user_id": "string (required)", "display_name": "string?", "offset": "int?" }
    ],
    "reactions": [
      { "emoji": "string (required)", "count": "int (required, >= 0)", "reacted_by_self": "boolean" }
    ],
    "attachments": [
      {
        "ext_ref": "string (required)",
        "filename": "string (required)",
        "mime": "string (required)",
        "size_bytes": "int64 (required, >= 0)",
        "thumb_ext_ref": "string?",
        "blob_id": "string?"
      }
    ],
    "read_receipt": {
      "read_count": "int",
      "unread_count": "int",
      "read_by_ext_ids": ["string"]
    },
    "mail_meta": {
      "subject": "string (key required whenever mail_meta is present; may be empty)",
      "to": ["string (required)"],
      "cc": ["string"],
      "bcc": ["string"],
      "in_reply_to": "string?",
      "is_starred": "boolean"
    },
    "edited_ts_ms": "int64 (optional, default 0)",
    "deleted_at_ms": "int64 (optional, default 0; non-zero marks soft-deleted message tombstone)",
    "raw_meta_json": "string? (optional, <= 16 KiB)"
  }
}
```

#### 4. `chat.user`

```json
{
  "type": "chat.user",
  "key": {
    "workspace_id": "string (required)",
    "ext_user_id": "string (required)"
  },
  "data": {
    "display_name": "string (required)",
    "handle": "string (optional, default '')",
    "email": "string? (optional)",
    "department": "string? (optional; used for fallback org grouping when org_tree is unsupported)",
    "title": "string? (optional)",
    "org_node_ext_id": "string? (optional; references chat.org_node.org_node_ext_id)",
    "avatar_ext_ref": "string? (optional; resolved via blob/fetch purpose=avatar)",
    "avatar_blob_id": "string? (optional; committed blob_id)",
    "is_bot": "boolean (optional, default false)",
    "is_self": "boolean (optional, default false)",
    "raw_meta_json": "string? (optional, <= 16 KiB)"
  }
}
```

#### 5. `chat.org_node`

```json
{
  "type": "chat.org_node",
  "key": {
    "workspace_id": "string (required)",
    "org_node_ext_id": "string (required)"
  },
  "data": {
    "parent_org_node_ext_id": "string? (optional; empty or null for root nodes)",
    "display_name": "string (required)",
    "sort_order": "int64 (optional, default 0)",
    "member_count": "int64 (optional, default 0)",
    "leader_ext_user_id": "string? (optional; references chat.user.ext_user_id)",
    "raw_meta_json": "string? (optional, <= 16 KiB)"
  }
}
```

### Additive SQLite Projection Schema & Reconcile Semantics (`ext-cache.sqlite`)

#### Same-Transaction `RecordProjector` Hook & Shared Handle

`CacheStore` (`agents-plugin-tool/internal/wsext/cache.go`) holds the sole
`PRAGMA locking_mode=EXCLUSIVE` (`MaxOpenConns=1`) SQLite connection for
`ext-cache.sqlite`. To preserve single-connection locking and T0 transparency:

1. Add a domain-neutral hook interface to `package wsext`:
   ```go
   type ProjectedRecord struct {
       Type      string
       Key       map[string]string
       Data      map[string]any // merged post-upsert record data
       UpdatedAt int64
   }

   type RecordProjector interface {
       Migrate(ctx context.Context, tx *sql.Tx) error
       // Validate runs before the ext_records write; a non-nil error rejects
       // only this record (CacheUpsertRejection, JSONRPCInvalidParams).
       Validate(recordType string, key map[string]string, mergedData map[string]any) error
       // OnUpsert/OnTombstone return domain events (e.g. message.upsert,
       // message.reconciled) instead of publishing them.
       OnUpsert(ctx context.Context, tx *sql.Tx, pluginID string, rec ProjectedRecord) ([]ProjectionEvent, error)
       OnTombstone(ctx context.Context, tx *sql.Tx, pluginID, recordType string, key map[string]string, nowMs int64) ([]ProjectionEvent, error)
       OnDeletePlugin(ctx context.Context, tx *sql.Tx, pluginID string) error
       // AfterCommit receives the events of the committed attempt only.
       AfterCommit(pluginID string, events []ProjectionEvent)
   }
   ```
   `ProjectionEvent` is an opaque `{Kind string; Payload any}` pair. Because
   `CacheStore.Upsert` runs its body under `cacheRetry` (which may roll back and
   replay the transaction), `CacheStore` buffers events per attempt, discards
   the buffer on rollback/retry, and calls `AfterCommit` only after
   `tx.Commit` succeeds — no SSE event is ever emitted for an uncommitted or
   duplicated write. `AfterCommit` runs after `CacheStore.mu` is released, so
   an SSE builder may call back into `WithReadTx` without deadlocking.
2. `CacheStore.RegisterProjector(ctx, projector)` runs `projector.Migrate(ctx, tx)`
   inside a single transaction while keeping `meta.schema_version = 1`
   (`CacheSchemaVersion = 1`). On first migration against a pre-existing DB
   whose `chat_*` tables are empty while `ext_records` already holds live
   `chat.*` rows, the chat projector performs an idempotent same-transaction
   backfill from `ext_records`. Every `Migrate` run also purges orphaned
   `chat_*` rows (including `chat_conversation_host_prefs`, `chat_proposals`,
   and `chat_drawers`) whose `plugin_id` is absent from the installed-plugin set
   the `wschat` projector is constructed with (read from
   `agents-plugin-tool/internal/wsext/state.go`'s installed state) — the state
   left when an older binary without the projector ran
   `DeletePluginData` on uninstall. The installed set is a snapshot the daemon
   loads from `extensions-state.json` before calling `RegisterProjector`; the
   purge runs only at registration, so plugins installed later are never
   affected. The purge is skipped entirely (logged) when the state file is
   missing, fails to decode, or yields an empty installed set, so unreadable
   install state can never delete user-authored drawers or proposals. The daemon calls `RegisterRecordType` for
   all five `chat.*` types and `RegisterProjector` **before** any
   `wsext.Supervisor` starts, so no `chat.*` upsert ever skips projection.
3. **Schema validation is per-record, before any write:** after
   `validateRecordData` and the delta merge, `CacheStore.Upsert` calls every
   registered projector's `Validate` on the merged record (non-tombstone records
   only). The chat projector enforces the Normalized Record JSON Schemas below
   (required non-empty fields on initial insert, `ts_ms >= 0`, `count >= 0`,
   `size_bytes >= 0`, enum values for `kind` / `msg_kind` / `folder_role`, `sort_key` <= 128
   UTF-8 bytes, `raw_meta_json` <= 16 KiB, and a present string
   `mail_meta.subject` key — possibly empty, since real mail may carry an empty
   subject — whenever `mail_meta` is present). A failure appends a
   `CacheUpsertRejection{Index, Code: JSONRPCInvalidParams, Message}` and skips
   that record entirely (neither `ext_records` nor `chat_*` is written), while
   valid records in the same batch still commit — the existing per-record
   contract of `CacheStore.Upsert`. `OnUpsert` / `OnTombstone` returning an
   error is reserved for SQL faults and aborts the whole transaction (retried by
   `cacheRetry`). The `Migrate` backfill skips (and logs) any `ext_records` row
   that fails `Validate` instead of failing migration.
4. `CacheStore.Upsert` invokes every registered projector's `OnUpsert` /
   `OnTombstone` (including every row tombstoned by a `replace_snapshot` sweep)
   inside the **same SQLite transaction** as the `ext_records` write.
5. `CacheStore.DeletePluginData` invokes every projector's `OnDeletePlugin`
   inside the same transaction as `DELETE FROM ext_records/sync_cursors/ext_blobs`,
   ensuring uninstall purges all `chat_*` rows atomically.
6. `CacheStore.WithTx(ctx, fn)` (write, schedules idle WAL checkpoint) and
   `CacheStore.WithReadTx(ctx, fn)` (read-only) allow `internal/wschat` to read
   projection tables and mutate host-owned tables (`chat_conversation_host_prefs`,
   `chat_proposals`, `chat_drawers`, and optimistic pending/failed rows in
   `chat_messages`) through the single held connection under `CacheStore.mu`
   with `cacheRetry`.
7. **Single source for committed adapter data:** `ext_records` is the only
   source the projector reads. Every host-side change to a **committed**
   message after a successful RPC (`msg/send` RPC-first commit, `msg/edit`,
   `msg/delete`, `msg/react`, `msg/mark_read` remote cursor fields, users and
   conversations returned by `users/*`, `org/tree`, `conversation/*`) is
   written through `CacheStore.Upsert(ctx, pluginID, {mode: "delta", ...})`
   under the plugin's ID, never by direct `UPDATE chat_messages` /
   `chat_conversations`. Otherwise a later adapter delta would merge against
   stale `ext_records.data_json` and revert the edit, un-delete the text, or
   leave a committed row that `replace_snapshot` sweeps and the `Migrate`
   backfill cannot see. Only `pending:` / `failed` optimistic rows (which have
   no `ext_records` counterpart) are written to `chat_messages` directly.

#### Additive Table & Index DDL (`meta.schema_version = 1`)

```sql
CREATE TABLE IF NOT EXISTS chat_workspaces (
    plugin_id        TEXT NOT NULL,
    workspace_ext_id TEXT NOT NULL,
    display_name     TEXT NOT NULL DEFAULT '',
    icon_ext_ref     TEXT NOT NULL DEFAULT '',
    icon_blob_id     TEXT NOT NULL DEFAULT '',
    raw_meta_json    TEXT NOT NULL DEFAULT '',
    tombstone        INTEGER NOT NULL DEFAULT 0,
    updated_at_ms    INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, workspace_ext_id)
);

CREATE TABLE IF NOT EXISTS chat_conversations (
    plugin_id            TEXT NOT NULL,
    workspace_ext_id     TEXT NOT NULL,
    conversation_ext_id  TEXT NOT NULL,
    kind                 TEXT NOT NULL,
    display_name         TEXT NOT NULL DEFAULT '',
    parent_ext_id        TEXT NOT NULL DEFAULT '',
    folder_role          TEXT NOT NULL DEFAULT '', -- inbox | sent | drafts | trash | archive | junk | ''
    topic                TEXT NOT NULL DEFAULT '',
    is_archived          INTEGER NOT NULL DEFAULT 0,
    is_muted             INTEGER NOT NULL DEFAULT 0,
    is_pinned            INTEGER NOT NULL DEFAULT 0,
    last_activity_ts_ms  INTEGER NOT NULL DEFAULT 0,
    last_read_ext_msg_id TEXT NOT NULL DEFAULT '',
    last_read_ts_ms      INTEGER NOT NULL DEFAULT 0,
    unread_count         INTEGER NOT NULL DEFAULT 0,
    unread_mention_count INTEGER NOT NULL DEFAULT 0,
    member_count         INTEGER NOT NULL DEFAULT 0,
    raw_meta_json        TEXT NOT NULL DEFAULT '',
    tombstone            INTEGER NOT NULL DEFAULT 0,
    updated_at_ms        INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, workspace_ext_id, conversation_ext_id)
);
CREATE INDEX IF NOT EXISTS chat_conversations_list_idx
    ON chat_conversations (plugin_id, workspace_ext_id, tombstone, is_archived, last_activity_ts_ms DESC);

CREATE TABLE IF NOT EXISTS chat_messages (
    rowid                INTEGER PRIMARY KEY AUTOINCREMENT,
    plugin_id            TEXT NOT NULL,
    workspace_ext_id     TEXT NOT NULL,
    conversation_ext_id  TEXT NOT NULL,
    ext_msg_id           TEXT NOT NULL,
    client_msg_id        TEXT NOT NULL DEFAULT '',
    delivery_state       TEXT NOT NULL DEFAULT 'committed', -- committed | sending | failed
    delivery_error       TEXT NOT NULL DEFAULT '',
    ts_ms                INTEGER NOT NULL DEFAULT 0,
    seq                  INTEGER NOT NULL DEFAULT 0,
    sort_key             TEXT NOT NULL,
    msg_kind             TEXT NOT NULL DEFAULT 'user',
    sender_ext_id        TEXT NOT NULL DEFAULT '',
    thread_root_id       TEXT NOT NULL DEFAULT '',
    thread_broadcast     INTEGER NOT NULL DEFAULT 0,
    reply_to_ext_msg_id  TEXT NOT NULL DEFAULT '',
    reply_preview_json   TEXT NOT NULL DEFAULT '',
    text_md              TEXT NOT NULL DEFAULT '',
    plain_fallback       TEXT NOT NULL DEFAULT '',
    ext_tags_json        TEXT NOT NULL DEFAULT '',
    mentions_json        TEXT NOT NULL DEFAULT '[]',
    reactions_json       TEXT NOT NULL DEFAULT '[]',
    attachments_json     TEXT NOT NULL DEFAULT '[]',
    attachment_names     TEXT NOT NULL DEFAULT '',
    read_receipt_json    TEXT NOT NULL DEFAULT '',
    mail_meta_json       TEXT NOT NULL DEFAULT '',
    mail_subject         TEXT NOT NULL DEFAULT '',
    edited_ts_ms         INTEGER NOT NULL DEFAULT 0,
    deleted_at_ms        INTEGER NOT NULL DEFAULT 0,
    raw_meta_json        TEXT NOT NULL DEFAULT '',
    tombstone            INTEGER NOT NULL DEFAULT 0,
    updated_at_ms        INTEGER NOT NULL,
    UNIQUE (plugin_id, workspace_ext_id, conversation_ext_id, ext_msg_id)
);
CREATE INDEX IF NOT EXISTS chat_messages_timeline_idx
    ON chat_messages (plugin_id, workspace_ext_id, conversation_ext_id, sort_key, ext_msg_id);
CREATE INDEX IF NOT EXISTS chat_messages_thread_idx
    ON chat_messages (plugin_id, workspace_ext_id, conversation_ext_id, thread_root_id, sort_key, ext_msg_id);
CREATE INDEX IF NOT EXISTS chat_messages_client_id_idx
    ON chat_messages (plugin_id, workspace_ext_id, conversation_ext_id, client_msg_id)
    WHERE client_msg_id != '';

CREATE VIRTUAL TABLE IF NOT EXISTS chat_messages_fts USING fts5(
    plain_fallback,
    text_md,
    mail_subject,
    attachment_names,
    content='chat_messages',
    content_rowid='rowid',
    tokenize='unicode61'
);
CREATE TRIGGER IF NOT EXISTS chat_messages_ai AFTER INSERT ON chat_messages BEGIN
    INSERT INTO chat_messages_fts(rowid, plain_fallback, text_md, mail_subject, attachment_names)
    VALUES (new.rowid, new.plain_fallback, new.text_md, new.mail_subject, new.attachment_names);
END;
CREATE TRIGGER IF NOT EXISTS chat_messages_ad AFTER DELETE ON chat_messages BEGIN
    INSERT INTO chat_messages_fts(chat_messages_fts, rowid, plain_fallback, text_md, mail_subject, attachment_names)
    VALUES ('delete', old.rowid, old.plain_fallback, old.text_md, old.mail_subject, old.attachment_names);
END;
CREATE TRIGGER IF NOT EXISTS chat_messages_au AFTER UPDATE ON chat_messages BEGIN
    INSERT INTO chat_messages_fts(chat_messages_fts, rowid, plain_fallback, text_md, mail_subject, attachment_names)
    VALUES ('delete', old.rowid, old.plain_fallback, old.text_md, old.mail_subject, old.attachment_names);
    INSERT INTO chat_messages_fts(rowid, plain_fallback, text_md, mail_subject, attachment_names)
    VALUES (new.rowid, new.plain_fallback, new.text_md, new.mail_subject, new.attachment_names);
END;

CREATE TABLE IF NOT EXISTS chat_users (
    plugin_id        TEXT NOT NULL,
    workspace_ext_id TEXT NOT NULL,
    ext_user_id      TEXT NOT NULL,
    display_name     TEXT NOT NULL DEFAULT '',
    handle           TEXT NOT NULL DEFAULT '',
    email            TEXT NOT NULL DEFAULT '',
    department       TEXT NOT NULL DEFAULT '',
    title            TEXT NOT NULL DEFAULT '',
    org_node_ext_id  TEXT NOT NULL DEFAULT '',
    avatar_ext_ref   TEXT NOT NULL DEFAULT '',
    avatar_blob_id   TEXT NOT NULL DEFAULT '',
    is_bot           INTEGER NOT NULL DEFAULT 0,
    is_self          INTEGER NOT NULL DEFAULT 0,
    raw_meta_json    TEXT NOT NULL DEFAULT '',
    tombstone        INTEGER NOT NULL DEFAULT 0,
    updated_at_ms    INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, workspace_ext_id, ext_user_id)
);
CREATE INDEX IF NOT EXISTS chat_users_dept_idx
    ON chat_users (plugin_id, workspace_ext_id, tombstone, department, display_name);
CREATE INDEX IF NOT EXISTS chat_users_org_node_idx
    ON chat_users (plugin_id, workspace_ext_id, tombstone, org_node_ext_id, display_name);

CREATE TABLE IF NOT EXISTS chat_org_nodes (
    plugin_id              TEXT NOT NULL,
    workspace_ext_id       TEXT NOT NULL,
    org_node_ext_id        TEXT NOT NULL,
    parent_org_node_ext_id TEXT NOT NULL DEFAULT '',
    display_name           TEXT NOT NULL DEFAULT '',
    sort_order             INTEGER NOT NULL DEFAULT 0,
    member_count           INTEGER NOT NULL DEFAULT 0,
    leader_ext_user_id     TEXT NOT NULL DEFAULT '',
    raw_meta_json          TEXT NOT NULL DEFAULT '',
    tombstone              INTEGER NOT NULL DEFAULT 0,
    updated_at_ms          INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, workspace_ext_id, org_node_ext_id)
);
CREATE INDEX IF NOT EXISTS chat_org_nodes_parent_idx
    ON chat_org_nodes (plugin_id, workspace_ext_id, tombstone, parent_org_node_ext_id, sort_order, display_name);

-- Strictly host-owned: NEVER written or clobbered by adapter cache/upsert.
CREATE TABLE IF NOT EXISTS chat_conversation_host_prefs (
    plugin_id                  TEXT NOT NULL,
    workspace_ext_id           TEXT NOT NULL,
    conversation_ext_id        TEXT NOT NULL,
    agent_read_opt_in          INTEGER NOT NULL DEFAULT 0, -- 0=false (fail-closed default for 261201)
    allow_approval_mode        INTEGER NOT NULL DEFAULT 0, -- 0=draft-only; 1=permits mode:"approval"
    local_last_read_ext_msg_id TEXT NOT NULL DEFAULT '',
    local_last_read_ts_ms      INTEGER NOT NULL DEFAULT 0,
    pinned_local               INTEGER NOT NULL DEFAULT 0,
    updated_at_ms              INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, workspace_ext_id, conversation_ext_id)
);

-- Shared draft & 1-click owner approval queue aligned with 261201-feat-ws-ext-chat-mcp-integration.
CREATE TABLE IF NOT EXISTS chat_proposals (
    proposal_id          TEXT PRIMARY KEY,
    plugin_id            TEXT NOT NULL,
    workspace_ext_id     TEXT NOT NULL,
    conversation_ext_id  TEXT NOT NULL,
    kind                 TEXT NOT NULL, -- 'message' | 'reaction'
    mode                 TEXT NOT NULL, -- 'draft' | 'approval'
    status               TEXT NOT NULL, -- 'draft_saved' | 'awaiting_owner_approval' | 'sent' | 'dismissed' | 'failed'
    proposer_session_key TEXT NOT NULL DEFAULT '',
    proposer_label       TEXT NOT NULL DEFAULT '',
    payload_json         TEXT NOT NULL,
    result_ext_msg_id    TEXT NOT NULL DEFAULT '',
    error_text           TEXT NOT NULL DEFAULT '',
    created_at_ms        INTEGER NOT NULL,
    updated_at_ms        INTEGER NOT NULL,
    resolved_at_ms       INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS chat_proposals_pending_idx
    ON chat_proposals (plugin_id, workspace_ext_id, conversation_ext_id, status, created_at_ms DESC);

-- Host-owned top-right drawer instance handles (avoids modifying extensions-state.json).
CREATE TABLE IF NOT EXISTS chat_drawers (
    drawer_id        TEXT PRIMARY KEY,
    plugin_id        TEXT NOT NULL,
    domain           TEXT NOT NULL, -- 'chat' | 'mail'
    workspace_ext_id TEXT NOT NULL DEFAULT '',
    label            TEXT NOT NULL,
    icon             TEXT NOT NULL DEFAULT '',
    accent           TEXT NOT NULL DEFAULT '', -- blue | green | amber | purple | teal
    sort_order       INTEGER NOT NULL DEFAULT 0,
    hidden           INTEGER NOT NULL DEFAULT 0,
    created_at_ms    INTEGER NOT NULL,
    updated_at_ms    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS chat_drawers_order_idx
    ON chat_drawers (hidden, sort_order, created_at_ms);
```

*(Note on `chat_messages_fts`: on soft-delete (`deleted_at_ms > 0`) or
`tombstone = 1`, the projector clears `plain_fallback`, `text_md`,
`mail_subject`, and `attachment_names` to `''` on the `chat_messages` row so
deleted/tombstoned content never matches FTS5 queries. A `deleted_at_ms > 0`
row stays in the timeline as "Message deleted"; a `tombstone = 1` row is kept
only for reconcile bookkeeping and is hidden from timelines and threads (see
Snapshot scope rules).)*

#### Deterministic `sort_key` & `client_msg_id` Optimistic Echo-Merge Lifecycle

1. **Deterministic `sort_key` rules:**
   - When the adapter supplies a non-empty `sort_key` (<= 128 UTF-8 bytes), the
     projector stores it verbatim.
   - When `sort_key` is omitted or empty, the projector synthesizes a fixed-width
     41-byte ASCII lexicographic key:
     `fmt.Sprintf("%020d:%020d", max(0, ts_ms), max(0, seq))`.
   - All timeline and thread queries order strictly by `(sort_key, ext_msg_id)`
     via `chat_messages_timeline_idx` / `chat_messages_thread_idx`.
2. **Optimistic echo-merge lifecycle:**
   - **Send initiation:** Before calling `msg/send`, the host mints a UUIDv4
     `client_msg_id` (`"cmsg_<uuid>"`) when omitted by the caller and writes a
     local pending row into `chat_messages` (`ext_msg_id = "pending:" + client_msg_id`,
     `delivery_state = "sending"`, synthesized `sort_key` from host clock),
     immediately broadcasting SSE `message.upsert`.
   - **Echo-first race (`cache/upsert` arrives before `msg/send` replies):**
     Inside `OnUpsert` for `chat.message`, whenever `client_msg_id != ""`, the
     projector deletes any non-committed (`ext_msg_id LIKE 'pending:%'` or
     `delivery_state != 'committed'`) row matching
     `(plugin_id, workspace_ext_id, conversation_ext_id, client_msg_id)` and
     upserts the authoritative server row with `delivery_state = "committed"` in
     the **same transaction**, returning a `message.reconciled` event that
     `AfterCommit` publishes over SSE once the transaction commits.
   - **RPC-first path (`msg/send` replies before `cache/upsert` arrives):**
     Host writes the committed message through
     `CacheStore.Upsert(ctx, pluginID, {mode: "delta"})` as a `chat.message`
     record under the returned `ext_msg_id` (with `ts_ms`/`seq`/`sort_key`, the
     sent `text_md`/`mentions`/`attachments`/`mail_meta`, and `client_msg_id`).
     The same `OnUpsert` `client_msg_id` rule then removes the
     `"pending:" + client_msg_id` row in that transaction, so both orderings
     share one code path; any later `cache/upsert` echo updates the same
     `(plugin_id, workspace_ext_id, conversation_ext_id, ext_msg_id)` row cleanly
     with zero duplicates.
     - The host skips this write when a committed row with the same
       `client_msg_id` already exists (the echo won the race), and it writes
       only keys it actually has (`sort_key` only when the response supplied
       one), so it never overwrites a fresher adapter echo.
     - Outbound attachments are mapped to schema-valid records:
       `{ext_ref: "blob:<blob_id>", blob_id, filename, mime, size_bytes}`. The
       projector and blob-resolve route treat a `blob:`-prefixed `ext_ref` that
       carries a committed `blob_id` as already resolved (served from
       `BlobStore`, no `blob/fetch`); a later adapter echo replaces the whole
       `attachments[]` with upstream refs.
     - Adapter contract (SDK template, mock adapter): `msg/send` commits into,
       and echoes under, the **requested** `conversation_ext_id`, so the echo
       always matches the pending row's folder or room.
   - **Failure & idempotent retry:** If `msg/send` fails, the pending row
     transitions to `delivery_state = "failed"` with `delivery_error` populated.
     The host never retries automatically. Retry is a user action: the failed
     bubble shows a `Retry` control (disabled until `retry_after_ms` elapses for
     `RATE_LIMITED`) that re-POSTs the message route with the same
     `client_msg_id`; the host reuses the failed row (back to `sending`) so the
     upstream adapter can dedup. The Phase 4 `fault-rate-limit` E2E drives this
     re-POST.

### Adapter RPC Contracts (`ws-ext/v1`)

All chat/mail/org RPCs are Host -> Ext JSON-RPC 2.0 requests invoked via
`Supervisor.Call` (`agents-plugin-tool/internal/wsext/supervisor.go`). All
domain failures use `JSONRPCExtensionError (-32000)` with one of the 7 canonical
`wsext.ExtError` codes (`AUTH_EXPIRED`, `RATE_LIMITED` with `retry_after_ms > 0`,
`PERMISSION_DENIED`, `MESSAGE_TOO_LONG` with `max_text_bytes`,
`ATTACHMENT_TOO_LARGE` with `max_attachment_bytes`, `CONVERSATION_NOT_FOUND`,
`NETWORK_TRANSIENT`); invalid arguments use `JSONRPCInvalidParams (-32602)`;
unimplemented optional methods return `JSONRPCMethodNotFound (-32601)`.

| Method | Required Capability | Request JSON (`params`) | Response JSON (`result`) | Host Pre-Validation & Notes |
|---|---|---|---|---|
| `msg/send` | `send` (+ `threads` / `thread_broadcast` / `quoted_replies` / `mentions` / `attachments_out` / `mail` if corresponding fields present) | `{"workspace_id":"string?","conversation_ext_id":"string","client_msg_id":"string","text_md":"string","thread_root_id":"string?","thread_broadcast":false,"reply_to_ext_msg_id":"string?","mentions":[{"ext_user_id":"string","display_name":"string?","offset":0}],"attachments":[{"blob_id":"string","path":"string","filename":"string","mime":"string","size_bytes":0}],"mail_meta":{"subject":"string","to":["string"],"cc":["string"],"bcc":["string"],"in_reply_to":"string?"}}` | `{"ext_msg_id":"string","ts_ms":0,"seq":0,"sort_key":"string?","client_msg_id":"string"}` | Empty `text_md` allowed iff `len(attachments) > 0`. Host checks `limits.max_text_bytes`, `limits.max_attachments_per_msg`, `limits.max_attachment_bytes`. Outbound `attachments[].path` points strictly to committed `<ext-blobs>/<plugin_id>/<blob_id>` (never base64 in JSON-RPC frame). |
| `msg/edit` | `edit` | `{"workspace_id":"string?","conversation_ext_id":"string","ext_msg_id":"string","text_md":"string","mentions":[{"ext_user_id":"string","display_name":"string?","offset":0}]}` | `{"ext_msg_id":"string","edited_ts_ms":0}` | Non-empty `text_md`; checks `limits.max_text_bytes`. Host writes `text_md`, `mentions`, `edited_ts_ms` through `CacheStore.Upsert` (`delta`); the projector emits SSE `message.upsert` after commit. |
| `msg/delete` | `delete` | `{"workspace_id":"string?","conversation_ext_id":"string","ext_msg_id":"string"}` | `{"ext_msg_id":"string","deleted_at_ms":0}` | Host writes `deleted_at_ms` through `CacheStore.Upsert` (`delta`); the projector clears FTS text on the row and emits SSE `message.deleted` after commit. |
| `msg/react` | `reactions` | `{"workspace_id":"string?","conversation_ext_id":"string","ext_msg_id":"string","emoji":"string","action":"add \| remove \| toggle"}` | `{"ext_msg_id":"string","reactions":[{"emoji":"string","count":0,"reacted_by_self":false}]}` | When `limits.supported_reactions` is non-empty, host rejects unlisted emoji with `400`. Response replaces whole `reactions[]` array, written through `CacheStore.Upsert` (`delta`). |
| `msg/mark_read` | *(optional; degrades to local-only on `-32601`)* | `{"workspace_id":"string?","conversation_ext_id":"string","up_to_ext_msg_id":"string","up_to_ts_ms":0}` | `{"last_read_ext_msg_id":"string","last_read_ts_ms":0,"unread_count":0,"unread_mention_count":0}` | Host enforces monotonicity on `chat_conversation_host_prefs.local_last_read_*` even if remote call fails or returns `-32601`. Remote cursor fields are written through `CacheStore.Upsert` (`delta`) only when the conversation already has an `ext_records` row; otherwise only the local cursor advances. |
| `users/get` | *(always allowed; cache-miss hydration)* | `{"workspace_id":"string?","ext_user_ids":["string"]}` | `{"users":[{"workspace_id":"string","ext_user_id":"string","display_name":"string","handle":"string?","email":"string?","department":"string?","title":"string?","org_node_ext_id":"string?","avatar_ext_ref":"string?","avatar_blob_id":"string?","is_bot":false,"is_self":false}],"missing_ids":["string"]}` | Max `100` IDs per call. Host upserts returned users via `CacheStore.Upsert` (`mode: "delta"`). |
| `users/search` | `user_directory` | `{"workspace_id":"string?","query":"string","department":"string?","limit":25,"cursor":"string?"}` | `{"users":[/* same user shape */],"next_cursor":"string \| null"}` | `limit` clamped to `1..100` (default `25`). Host caches returned users. |
| `org/tree` | `org_tree` | `{"workspace_id":"string?","root_org_node_ext_id":"string?","include_members":false}` | `{"nodes":[{"workspace_id":"string","org_node_ext_id":"string","parent_org_node_ext_id":"string?","display_name":"string","sort_order":0,"member_count":0,"leader_ext_user_id":"string?","raw_meta_json":"string?"}],"users":[/* optional */],"snapshot":true}` | When `snapshot: true` and `root_org_node_ext_id` is empty, host reconciles `chat.org_node` via `replace_snapshot` scoped to `workspace_id`; otherwise `delta`. When `org_tree` is unsupported, host synthesizes a flat `department`-grouped view from `chat_users`. |
| `conversation/members` | `member_roster` | `{"workspace_id":"string?","conversation_ext_id":"string","cursor":"string?","limit":100}` | `{"members":[{"ext_user_id":"string","role":"owner \| admin \| member \| guest","joined_at_ms":0}],"users":[/* optional profiles */],"total_count":0,"next_cursor":"string \| null"}` | `limit` clamped to `1..500` (default `100`). |
| `conversation/open_dm` | `open_dm` (+ `mpim` if `len(ext_user_ids) >= 2`) | `{"workspace_id":"string?","ext_user_ids":["string"]}` | `{"conversation":{"workspace_id":"string","conv_id":"string","kind":"dm \| mpim","display_name":"string","last_activity_ts_ms":0,"member_count":0}}` | Requires `len(ext_user_ids) >= 1` (max `32`). Host immediately upserts returned conversation into `CacheStore`. |
| `search/remote` | `search_remote` | `{"workspace_id":"string?","conversation_ext_id":"string?","query":"string","domain":"chat \| mail \| ''","limit":25,"cursor":"string?"}` | `{"hits":[{"workspace_id":"string","conv_id":"string","ext_msg_id":"string","ts_ms":0,"sender_ext_id":"string?","snippet":"string","message":{/* optional chat.message data */}}],"next_cursor":"string \| null"}` | `limit` clamped to `1..100` (default `25`). Host merges with local FTS5 hits and deduplicates by `(workspace_id, conv_id, ext_msg_id)`. |

**Adapter limits, ephemeral gating & HTTP error mapping:**
- `limits.*` keys are exactly `wsext.AdapterLimits` in `protocol.go`:
  `max_text_bytes`, `max_attachments_per_msg`, `max_attachment_bytes`,
  `supported_reactions` (zero / empty means "no host-side limit").
- Ephemeral kinds are the canonical `wsext` set (`typing`, `presence`,
  `read_cursor_live`). The UI renders `typing` only with the `typing`
  capability, `presence` only with `presence`, and `read_cursor_live` only with
  `read_receipts`; ungated kinds are dropped from the SSE bridge.
- `/api/ext/chat/*` maps adapter errors to HTTP status with body
  `{ "error": "<code>", "message": "...", "retry_after_ms"?, "max_text_bytes"?, "max_attachment_bytes"? }`:
  `AUTH_EXPIRED` -> `401`, `PERMISSION_DENIED` -> `403`,
  `CONVERSATION_NOT_FOUND` -> `404`, `MESSAGE_TOO_LONG` /
  `ATTACHMENT_TOO_LARGE` -> `413`, `RATE_LIMITED` -> `429` (+ `Retry-After`
  seconds, rounded up), `NETWORK_TRANSIENT` -> `503`, `-32602` invalid params
  and host pre-validation failures -> `400`, `-32601` method not found (or an
  undeclared capability) -> `501`, a stopped/unavailable adapter -> `503`.

**Chat/Mail usage of existing `ws-ext/v1` core RPCs (`protocol.go` & `supervisor.go`):**
- **Additive `workspace_id` on core params:** `conv_id` is unique only within a
  workspace (`chat.conversation` `KeyFields = [workspace_id, conv_id]`), so
  Phase 1 adds an optional `WorkspaceID string \`json:"workspace_id,omitempty"\``
  to `SyncNowParams` and `HistoryFetchParams` in `protocol.go` and extends the
  `Supervisor.SyncNow` / `Supervisor.HistoryFetch` wrappers to pass it
  (additive omitempty JSON field; older adapters ignore it, so T0 holds). The
  Deterministic Mock Adapter and Python SDK read it.
- `sync/now` (`Supervisor.SyncNow`, `SyncNowParams{WorkspaceID, ConversationExtID}`): called
  with empty `conversation_ext_id` when opening a drawer or clicking refresh
  (workspace/conversation list sync), and with `workspace_id` +
  `conversation_ext_id` when switching into a room.
- `history/fetch` (`Supervisor.HistoryFetch`, `HistoryFetchParams{WorkspaceID, ConversationExtID, Cursor, Limit, Direction}`):
  called when `sync_backfill` is declared on scroll-to-top (`direction: "older"`,
  default `limit: 50`) or reconnect catch-up (`direction: "newer"`). Adapter
  writes pages via `cache/upsert` (`mode: "delta"`) and returns
  `HistoryFetchResult{NextCursor, Fetched}`.
- `blob/fetch` (`Supervisor.BlobFetch`, `BlobFetchParams{ExtRef, Purpose}`):
  called lazily with in-flight deduplication on `(pluginID, extRef, purpose)`
  for `<wsext:image ref="..."/>`, `attachments[].ext_ref`,
  `attachments[].thumb_ext_ref`, `users.avatar_ext_ref`, and
  `workspace.icon_ext_ref`. Adapter stages bytes via `blob/prepare` -> write
  file -> `blob/commit` (`BlobStore`, Type 5 files under
  `<daemon state dir>/ext-blobs/<plugin_id>/<blob_id>`) and returns `blob_id`.

## Progressive-Enhancement Markup (`<wsext:.../>` Phase 1 Read-Only Spec)

### Tag Vocabulary & Plain-Text Fallback

All Phase 1 `<wsext:.../>` tags are read-only progressive enhancements embedded
in `text_md`. Five tags are strictly self-closing (`<wsext:name .../>`);
`<wsext:card>` may be self-closing or paired with a plain-text body
(`<wsext:card ...>body</wsext:card>`). Interactive actions (`ext/action`) are
reserved for protocol stage 2 and are not parsed in Phase 1.

| Tag | Required Attributes | Optional Attributes | Plain-Text Fallback | Rendering Behavior |
|---|---|---|---|---|
| `<wsext:image/>` | `ref` (opaque adapter `ext_ref`, <= 512 B) | `alt` (<= 256 chars), `width` (`1..4096`), `height` (`1..4096`) | `[Image: <alt>]` or `[Image]` | Lazy `<img>` resolved via `/api/ext/chat/plugins/{plugin_id}/blobs/resolve?ext_ref=...&purpose=full` (daemon `blob/fetch`, never direct upstream URL). |
| `<wsext:mention/>` | `user` (`ext_user_id`, <= 128 chars) | `label` (<= 128 chars) | `@<label>` (or `@<user>`) | Styled inline mention chip resolving display name from `chat_users` when `label` omitted; clicking opens user profile popover. |
| `<wsext:channel/>` | `id` (`conv_id`, <= 128 chars) | `label` (<= 128 chars) | `#<label>` (or `#<id>`) | Styled inline channel chip resolving name from `chat_conversations`; clicking switches active conversation if present. |
| `<wsext:file/>` | `ref` (opaque `ext_ref`, <= 512 B), `name` (display filename, <= 256 chars) | `mime` (<= 128 chars), `size` (`>= 0` bytes) | `[File: <name>]` | Tonal attachment pill showing filename + formatted size; clicking downloads lazily via daemon `blob/fetch` with `Content-Disposition: attachment`. |
| `<wsext:quote/>` | `msg` (`ext_msg_id`, <= 128 chars) | `author` (<= 128 chars) | `> [Quote: <author>]` or `> [Quoted message]` | Tonal inline quote block referencing cached message snippet in the same conversation; clicking scrolls to target message if loaded. |
| `<wsext:card/>` | `title` (<= 256 chars) | `subtitle` (<= 512 chars), `url` (allowlisted URL <= 2048 chars), optional plain-text body (<= 2048 chars) | `<title>` + optional ` — <subtitle>`, ` (<url>)`, `\n<body>` | Borderless tonal card (`--wb-muted` inside `--wb-card`); link opens with `rel="noopener noreferrer" target="_blank"` only when `url` passes scheme allowlist. |

### Sanitization Allowlist & Parser Bounds

1. **Strict Go parser (`internal/wschat/wsext_markup.go`):** Tokenizes
   `<wsext:...>` with a bounded state-machine scanner (never regex-only, never
   raw HTML passthrough). Runs in Go during `OnUpsert` (and optimistic send) to
   populate `ext_tags_json` and fill `plain_fallback` when the adapter left it
   empty.
2. **URL scheme allowlist:** Both `<wsext:card url="...">` and Markdown links
   are parsed via `net/url.Parse` after stripping ASCII control characters. Only
   `https`, `http`, and `mailto` schemes are permitted. Any other scheme
   (`javascript:`, `data:`, `vbscript:`, `file:`, protocol-relative `//`) is
   rejected: the `url` attribute is omitted from the AST and rendered as escaped
   text rather than a hyperlink.
3. **HTML escaping & DOM construction:** Outside `<wsext:...>` nodes, raw HTML
   in `text_md` is strictly HTML-escaped (no raw `<script>`, `<iframe>`,
   `<style>`, `on*=` attributes, or `<svg>` injection). The frontend renders the
   `ext_tags_json` AST exclusively with `document.createElement` and
   `textContent` (never `innerHTML` with untrusted content).
4. **Hard resource bounds per message:**
   - Max `<wsext:...>` tags per message: `64`.
   - Max nesting depth: `1` (tags inside `<wsext:card>...</wsext:card>` body are
     treated as literal escaped text, never nested).
   - Max attributes per tag: `8`; max attribute value length: `2048` bytes.
   - Max serialized `ext_tags_json`: `64 KiB`.
   - Any tag exceeding bounds, carrying an unknown tag name (including reserved
     stage-2 tags), missing a required attribute, or containing malformed syntax
     degrades cleanly to escaped plain text inside a `text` AST node without
     failing ingestion.

### `ext_tags_json` AST Schema

```json
{
  "version": 1,
  "nodes": [
    { "kind": "text", "text": "Build summary: " },
    { "kind": "image", "ref": "img_01", "alt": "Coverage", "width": 640, "height": 360 },
    { "kind": "mention", "user": "u_minsu", "label": "Minsu" },
    { "kind": "channel", "id": "c_release", "label": "release-ops" },
    { "kind": "file", "ref": "file_02", "name": "notes.pdf", "mime": "application/pdf", "size": 24576 },
    { "kind": "quote", "msg": "m_100", "author": "Haeun" },
    { "kind": "card", "title": "v0.54.2", "subtitle": "All checks passed", "url": "https://example.dev/rel", "body": "Ready to tag." }
  ],
  "plain_fallback": "Build summary: [Image: Coverage] @Minsu #release-ops [File: notes.pdf] > [Quote: Haeun] v0.54.2 — All checks passed (https://example.dev/rel)\nReady to tag."
}
```

## Dashboard HTTP/SSE API & UI Architecture

### Local-Viewer HTTP & SSE Endpoints (`/api/ext/chat/*`)

Every route under `/api/ext/chat/*` enforces `localViewer(r)` and
`Cache-Control: private, no-store` (matching `extension_routes.go`). All
mutating `POST`/`PATCH`/`DELETE` routes also enforce the daemon's same-origin /
CSRF write guard (`TrustedWrite(r)` = `localViewer(r)` + `sameOrigin(r)`,
`agents-plugin-tool/internal/wsdashboard/access.go#L313-L315`; the
`companionTrustedPost` helper in `companion_pack_install_routes.go#L40-L57` is
POST-only, so `PATCH`/`DELETE` routes call `TrustedWrite` directly; no
`companionWriteMethod` or exported `SameOrigin` exists in the tree). No endpoint ever
returns `config_secrets` or `runtime_session`.

| Method & Path | Purpose | Key Request / Response Contract |
|---|---|---|
| `GET /api/ext/chat/drawers` | List configured drawer instances + installed chat/mail plugins | Resp: `{ drawers: [ChatDrawerView], available_plugins: [{plugin_id, name, domains, capabilities, capabilities_known, limits, status, enabled}] }`. `ChatDrawerView` = the `chat_drawers` row fields (`drawer_id`, `plugin_id`, `domain`, `workspace_ext_id`, `label`, `icon`, `accent`, `sort_order`, `hidden`) plus derived `plugin_status`, `auth_state`, `unread_count`, `unread_mention_count`, and `workspace_removed`. `domains`/`capabilities`/`limits` come from the running adapter's `InitializeResult` (the marketplace manifest declares none); a stopped, disabled, or never-initialized plugin is still listed with `capabilities_known: false` and empty `domains`, shown in both add modals under an "unknown until started" group. |
| `POST /api/ext/chat/drawers` | Add a new chat or mail drawer handle instance | Req: `{ plugin_id, domain: "chat"\|"mail", workspace_ext_id?, label, accent? }` -> `201 { drawer }`; `400` when `capabilities_known` and the plugin does not declare `domain` (decision `(46)`); a plugin may back any number of drawers |
| `PATCH /api/ext/chat/drawers/{drawer_id}` | Rename, recolor, reorder, or hide a drawer handle | Req: `{ label?, accent?, sort_order?, hidden? }` -> `200 { drawer }` |
| `DELETE /api/ext/chat/drawers/{drawer_id}` | Remove a drawer handle (keeps plugin & cache intact) | `204 No Content` |
| `GET /api/ext/chat/plugins/{plugin_id}/workspaces` | List workspaces + runtime snapshot for a plugin | Resp: `{ workspaces, status, auth_state, active_challenge?, capabilities, limits }` |
| `GET /api/ext/chat/plugins/{plugin_id}/conversations` | List conversations joined with `chat_conversation_host_prefs` | Query: `workspace_id`, `kind?`, `include_archived?` -> Resp: `{ conversations }` (includes `agent_read_opt_in`, `allow_approval_mode`, `local_last_read_*`, `pinned_local`, `unread_count`, `unread_mention_count`) |
| `POST /api/ext/chat/plugins/{plugin_id}/conversations/open-dm` | Open or resolve DM / MPIM via `conversation/open_dm` | Req: `{ workspace_id?, ext_user_ids: [...] }` -> `200 { conversation }` |
| `GET /api/ext/chat/plugins/{plugin_id}/conversations/{conv_id}/members` | Lazy roster via `conversation/members` | Query: `workspace_id`, `cursor?`, `limit?` -> `{ members, users, total_count, next_cursor? }` |
| `PATCH /api/ext/chat/plugins/{plugin_id}/conversations/{conv_id}/prefs` | Update host-owned conversation prefs | Req: `{ workspace_id, agent_read_opt_in?, allow_approval_mode?, pinned_local? }` -> `200 { prefs }` |
| `GET /api/ext/chat/plugins/{plugin_id}/conversations/{conv_id}/messages` | Paginated timeline or thread view from `chat_messages` | Query: `workspace_id`, `before_sort_key?`, `after_sort_key?`, `thread_root_id?`, `limit?` -> `{ messages, has_more_older, local_last_read_ext_msg_id, local_last_read_ts_ms }` |
| `POST /api/ext/chat/plugins/{plugin_id}/conversations/{conv_id}/messages` | Optimistic send + `msg/send` (supports multi-attachment + `mail_meta`) | JSON or `multipart/form-data` (files staged via `BlobStore.StageDirect` with `limits` check) -> `200 { message }` |
| `PATCH /api/ext/chat/plugins/{plugin_id}/conversations/{conv_id}/messages/{ext_msg_id}` | Edit message via `msg/edit` | Req: `{ workspace_id, text_md, mentions? }` -> `200 { ext_msg_id, edited_ts_ms }` |
| `DELETE /api/ext/chat/plugins/{plugin_id}/conversations/{conv_id}/messages/{ext_msg_id}` | Delete message via `msg/delete` | Query: `workspace_id` -> `200 { ext_msg_id, deleted_at_ms }` |
| `POST /api/ext/chat/plugins/{plugin_id}/conversations/{conv_id}/messages/{ext_msg_id}/reactions` | Add/remove/toggle reaction via `msg/react` | Req: `{ workspace_id, emoji, action: "add"\|"remove"\|"toggle" }` -> `200 { ext_msg_id, reactions }` |
| `POST /api/ext/chat/plugins/{plugin_id}/conversations/{conv_id}/mark-read` | Monotonically advance local + remote read cursor | Req: `{ workspace_id, up_to_ext_msg_id, up_to_ts_ms? }` -> `200 { last_read_ext_msg_id, last_read_ts_ms, unread_count, unread_mention_count }` |
| `POST /api/ext/chat/plugins/{plugin_id}/sync-now` | Trigger `Supervisor.SyncNow` on drawer/room open or refresh | Req: `{ workspace_id?, conversation_ext_id? }` (`workspace_id` required with `conversation_ext_id`) -> `200 { ok: true }` |
| `POST /api/ext/chat/plugins/{plugin_id}/conversations/{conv_id}/backfill` | Trigger `Supervisor.HistoryFetch` when `sync_backfill` declared | Req: `{ workspace_id, cursor?, limit?, direction: "older"\|"newer" }` -> `200 { next_cursor, fetched }` |
| `GET /api/ext/chat/plugins/{plugin_id}/blobs/resolve` | Resolve `ext_ref` via deduped `Supervisor.BlobFetch` & serve safely | Query: `ext_ref`, `purpose?` -> serves committed blob with `safeInlineBlobImageMIME` (`png/jpeg/webp/gif` inline; all else `attachment`), `X-Content-Type-Options: nosniff`, `Content-Security-Policy: default-src 'none'; sandbox` |
| `GET /api/ext/chat/plugins/{plugin_id}/users` | Read/search directory (`chat_users` + optional `users/search` / `users/get`) | Query: `workspace_id`, `q?`, `ids?`, `department?`, `remote?`, `limit?`, `cursor?` -> `{ users, next_cursor? }` |
| `GET /api/ext/chat/plugins/{plugin_id}/org-tree` | Serve hierarchical `chat_org_nodes` or automatic `department` fallback | Query: `workspace_id`, `refresh?` -> `{ nodes, users, fallback_mode: "native"\|"department_group" }` |
| `GET /api/ext/chat/search` | Unified local FTS5 (`chat_messages_fts`) + optional `search/remote` | Query: `q`, `plugin_id?`, `workspace_id?`, `conv_id?`, `domain?`, `remote?`, `limit?`, `cursor?` -> `{ hits, next_cursor?, remote_supported }` |
| `GET /api/ext/chat/proposals` | List pending agent/Companion drafts & 1-click approval items | Query: `plugin_id?`, `workspace_id?`, `conv_id?`, `status?` -> `{ proposals }` |
| `PATCH /api/ext/chat/proposals/{proposal_id}` | Edit a saved draft proposal before sending | Req: `{ payload }` -> `200 { proposal }` |
| `POST /api/ext/chat/proposals/{proposal_id}/approve` | Explicit owner 1-click send (`msg/send` or `msg/react`) | Executes validated RPC, marks `status = "sent"` (or `"failed"`), emits SSE `proposal.updated` |
| `POST /api/ext/chat/proposals/{proposal_id}/dismiss` | Dismiss a pending draft or approval proposal | Marks `status = "dismissed"`, emits SSE `proposal.updated` |
| `GET /api/ext/chat/events` | Live SSE stream (`text/event-stream`) | Query: `plugin_id?`. Streams `message.upsert`, `message.reconciled`, `message.deleted`, `conversation.updated`, `workspace.updated`, `ephemeral` (RAM-only `EphemeralBus` `typing`/`presence`/`read_cursor_live`), `plugin.status`, `proposal.created`, `proposal.updated`, `drawer.changed`. |

**Go Service Seam for `261201-feat-ws-ext-chat-mcp-integration`:**
- `internal/wschat.Service` exposes `CreateProposal(ctx, CreateProposalInput)` so
  `ws/ext.chat.propose_message` and `ws/ext.chat.propose_reaction` share the
  exact same capability/limits validation, fail-closed `allow_approval_mode`
  check (`mode: "approval"` rejected unless `chat_conversation_host_prefs.allow_approval_mode == 1`),
  SQLite persistence in `chat_proposals`, and SSE `proposal.created` broadcast.

### Generalized Top-Right Drawer Strip, Navigation & UI Layout

- **Approved visual reference:**
  `ai-docs/assets/mockups/261202/chat-drawer-client/index.html` (commit
  `664ac26fc`).
- **Generalized `#tkhandles` & `#tkadd` (`+`) popover:**
  - Refactor `agents-plugin-tool/internal/wsdashboard/assets/tracker-render.js`
    and `tracker-mount.js` surgically so `#tkhandles` hosts both Tracker store
    handles and registered Chat/Mail drawer handles (`26px` labeled pills:
    domain icon, user-editable label, connection dot, unread/mention badge,
    active fold chevron) with mutual exclusion when opening/closing the shared
    drop-down drawer geometry (`.tk-drawer`).
  - Clicking `#tkadd` (`+`) opens the unified add popover:
    - `New Chat Plugin` -> modal selecting an installed `chat`-domain plugin,
      optional workspace filter, custom label, and accent color.
    - `New Tracker Repository` -> invokes existing Tracker `AD.register` flow
      unchanged (zero regression for existing Tracker users and tests).
    - `New Mail Adapter` -> modal selecting an installed `mail`-domain plugin,
      custom label, and accent color.
    - `Manage Extensions (Settings -> Extensions)` -> navigates directly to the
      Extensions settings view.
- **Left `60px` vertical icon+label rail:**
  - Inside each Chat/Mail drawer sheet, render a `60px` vertical left rail
    (`Chat`, `Contacts`, `Org Chart`, `Mail`, `Search`), keeping the top bar
    slim like `.tk-title` (drawer title, workspace selector when multi-workspace
    — a drawer with empty `workspace_ext_id` spans all of the plugin's
    workspaces, the selector picks the one shown, and `ChatDrawerView` unread
    counts aggregate across them; a non-empty `workspace_ext_id` pins one
    workspace and hides the selector,
    connection/re-auth pill, overflow `...` menu for rename/refresh/capabilities
    inspector/remove).
- **Capability-gated Hide policy (default):**
  - Hide `Contacts` when `user_directory` is absent; hide `Org Chart` when both
    `org_tree` and `user_directory` are absent (when `user_directory` is present
    without `org_tree`, render the automatic `department`-grouped view); hide
    `Mail` when `mail` domain is absent; hide `#Channels` section when
    `channels: false` (group-chat-only adapters with `mpim`/`dm` render rooms
    directly without fabricating `#channels`).
  - Hide unsupported message actions (`edit`, `delete`, `reactions`, `threads`,
    `quoted_replies`, `pin`, `attachments_out`) by default; allow disabled +
    explanatory tooltip only where hiding breaks layout predictability (e.g.,
    search mode toggle showing "Local FTS5 only" when `search_remote` is absent).
- **Mail view & composer (when `mail` domain declared):**
  - Folder sidebar (`mail_folder` hierarchy via `parent_ext_id`), message list
    with `subject`, sender/recipients summary, and `is_starred` indicator,
    detail pane showing `Subject`, `To`, `Cc`, `Bcc`, attachments, and
    `<wsext:.../>` / Markdown body, plus Mail composer supporting `subject`,
    `to`, `cc`, `bcc`, `in_reply_to`, and multi-attachment sends via `msg/send`
    with `mail_meta`.
  - **Compose target (decision `(47)`):** new mail and replies are sent with
    `conversation_ext_id` = the workspace's `folder_role == "sent"` folder,
    falling back to the currently selected folder when none declares `sent`
    (when several non-archived, non-tombstoned folders declare `sent`, the one
    with the byte-wise lowest `conversation_ext_id` wins; archived or
    tombstoned folders never count);
    the optimistic pending row is written into that target folder and the
    view switches to it, matching the mockup's move to the Sent folder.
- **Drawer `domain` (decision `(46)`):** the drawer's `domain` sets only the
  handle icon, the badge source (`mail`: unread `mail_folder` messages; `chat`:
  unread non-mail conversations), and the landing rail tab (`Mail` / `Chat`);
  rail tab visibility follows plugin capabilities only. A drawer whose plugin
  does not declare its `domain` shows a "domain not supported by this plugin"
  empty state with the remove action.
- **Chat timeline & draft/approval tray:**
  - Unread & mention badges, "New messages" divider driven by
    `local_last_read_ext_msg_id` / `local_last_read_ts_ms`, monotonic
    `msg/mark_read` on viewport settle, thread side panel strictly separate from
    inline quoted replies (`reply_preview`), composer pre-send `limits`
    validation (character/byte counter, attachment count/size check), per-room
    `agent_read_opt_in` toggle pill (with clear visual state, default OFF), and
    draft / 1-click owner approval banner/tray for `chat_proposals`.
- **Frontend TypeScript authoring (`ai-docs/manuals/frontend-typescript.md`):**
  - Author all new Chat/Mail UI logic in strict ESM TypeScript (`strict: true`,
    `erasableSyntaxOnly`, `.ts` relative imports):
    - Top-level entry: `agents-plugin-tool/frontend/src/ext-chat-drawer.ts` ->
      bundled by `agents-plugin-tool/frontend/build.mjs` into git-ignored
      `agents-plugin-tool/internal/wsdashboard/assets/generated/ext-chat-drawer.mjs`
      and served through `generatedAsset("ext-chat-drawer.mjs")` (behind the
      local-viewer guard, with a tracked `generatedAssetFrom` Go test).
    - Supporting modules under `agents-plugin-tool/frontend/src/ext-chat/`
      (`api.ts`, `state.ts`, `capabilities.ts`, `wsext-render.ts`, `rail.ts`,
      `chat-view.ts`, `mail-view.ts`, `contacts-org-view.ts`, `search-view.ts`,
      `proposal-tray.ts`, `popover-add.ts`) + unit tests `*.test.ts` verified by
      `npm run verify`.
    - Stylesheet: `agents-plugin-tool/internal/wsdashboard/assets/ext-chat-drawer.css`.
  - **11-locale `wsi18n` parity:** Add all `js.extchat.*` keys across all 11
    tables in `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`,
    `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), verified by
    `go test ./internal/wsi18n/...`.

## Constraints

- **Applicable manuals (from `AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/shipped-surface-boundary.md` — zero corporate-internal
    endpoints, vendor names, or proprietary HTTP-hooking adapters anywhere in
    `agents-plugin-tool/`, `agents-plugin-wsflow/`, or `ai-docs/`.
  - `ai-docs/manuals/performance.md` — single held `EXCLUSIVE` SQLite connection
    in `CacheStore` (Rule 4), memory-only `event/ephemeral` (`EphemeralBus`,
    zero SQLite/disk writes), Type 5 blob storage outside SQLite, and keyed
    incremental DOM updates (no full-list `innerHTML` rebuilds).
  - `ai-docs/manuals/dashboard-style.md` — borderless Material tonal surface
    ladder (`--wb-bg` / `--wb-card` / `--wb-muted`), canonical `--wb-*` tokens,
    and compact icon controls matching the approved mockup.
  - `ai-docs/manuals/frontend-typescript.md` — author new frontend modules in
    `agents-plugin-tool/frontend/src/`, never commit compiled `.mjs` files under
    `assets/generated/`, and verify via `npm run verify` + `node build.mjs`.
  - `ai-docs/manuals/release-compatibility.md` — maintain T0 additive
    compatibility (`CacheSchemaVersion = 1`, additive tables and routes, zero
    breaking changes to Tracker or `extensions-state.json`).
  - `ai-docs/manuals/testing.md` — event-driven synchronization and bounded
    waits in all Go tests (no arbitrary sleeps).
  - `ai-docs/manuals/ws-mcp.md` — keep daemon/MCP lifecycle invariants intact.
- **Grouped package layout (`AGENTS.md` Architecture Rule 2):** All Go, frontend
  TypeScript, mock adapter, and Python SDK deliverables live strictly under
  `agents-plugin-tool/`; do not add loose root-level directories.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/)

## Prior Decisions

- 261127-feat-ws-plugin-marketplace-python-ipc (2026-11-27, Decisions): "Cache record model ownership — settled `(34)=ok`: This ticket owns the generic `ext-cache.sqlite` store, the `cache/upsert` envelope, and a record-type registry ..." — bearing: supports
- d23d1dee (2026-12-01, commit): "Keep ext-cache.sqlite as a sibling single-connection EXCLUSIVE WAL+FTS5 store with meta.schema_version=1 (refusing newer schemas with ErrCacheNewerSchema) per Compatibility tier rule 4 and performance.md Rule 4." — bearing: constrains
- d23d1dee (2026-12-01, commit): "Keep cache record types generic via RecordTypeSpec registration (key fields, columns, FTS5 indexed fields, snapshot scope prefix) so domain schemas remain in consumer tickets ..." — bearing: supports
- d23d1dee (2026-12-01, commit): "Keep event/ephemeral strictly in RAM with clamped TTL [1s, 5m] (default 30s) so high-frequency typing/presence bursts produce zero SQLite WAL growth." — bearing: constrains
- d23d1dee (2026-12-01, commit): "Stage Type 5 blobs under <state-dir>/ext-blobs/.staging/ with single-write + sha256 verify + atomic rename to opaque blob_id paths ... deduplicating concurrent blob/fetch calls in flight on (plugin, ext_ref, purpose)." — bearing: supports
- 84040e4f (2026-12-01, commit): "Sandboxed panel HTML and static assets serve over a disjoint loopback-only capability prefix (/api/ext-panel/{cap}/{path...}) with strict CSP (no manifest entryDir interpolation, connect-src 'none') ..." — bearing: constrains
- 261112-research-ws-daemon-extension-protocol-chat-adapter (2026-11-12, Confirmed Decisions): "2026-12-01 chat-adapter (06)=a, (07)=a, (16)=a: Phase 1 local/installed adapter execution is owned by 261127-feat-ws-plugin-marketplace-python-ipc (`ws-ext/v1` stdio JSON-RPC 2.0 ...)" — bearing: supports
- c74c37bf (2026-11-17, commit): "Keep embedded and development readers on the assembled single-IIFE source and preserve its asset identity." (tracker.js fragments incl. tracker-render.js / tracker-mount.js; asset_source_test.go#L46) — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsext/cache.go, new internal/wschat/, wsdashboard/ext_chat_routes.go, assets/tracker-render.js, assets/tracker-mount.js, frontend/src/ext-chat/, wsi18n/tables/*.json (11), cmd/ws-ext-mock-chat/, sdk/ws-ext-python/ |
| scope.surface | cross-module | new exported wsext.RecordProjector hook plus wschat.Service consumed by 261201-feat-ws-ext-chat-mcp-integration, new /api/ext/chat/* routes, tracker-render.js shared handle strip |
| scope.new_public_symbol | yes | RecordProjector, ProjectedRecord, CacheStore.RegisterProjector, CacheStore.WithTx, CacheStore.WithReadTx, wschat.Service.CreateProposal (none exist today: grep of wsext found no match) |
| scope.new_type_contract | yes | RecordProjector interface, five chat.* RecordTypeSpec schemas, 11 ws-ext/v1 RPC param/result shapes, ext_tags_json AST |
| scope.test_surface | new-files | internal/wschat/ does not exist (Glob returned nothing); existing wsext/phase3_test.go, supervisor_test.go and wsdashboard/extension_routes_test.go are extended, plus new wschat, mockadapter, frontend *.test.ts and Python unittest files |
| complexity.reuse_points | confirmed | CacheStore.RegisterRecordType/Upsert/DeletePluginData (cache.go), Supervisor.Call/SyncNow/HistoryFetch/BlobFetch (supervisor.go), BlobStore.StageDirect (blobs.go), EphemeralBus (ephemeral.go), safeInlineBlobImageMIME and TrustedWrite (wsdashboard) all read in the tree |
| complexity.side_effect_risk | high | projector hooks run inside the single EXCLUSIVE MaxOpenConns=1 transaction of every cache/upsert and uninstall (cache.go#L166, #L184), and tracker handle strip is shared with existing Tracker UI |
| risk.correctness | high | atomic same-transaction projection, replace_snapshot tombstone sweep fan-out, optimistic echo-merge in both orderings, and one-time backfill must all hold at once |
| risk.fit | moderate | blocker 261127-feat-ws-plugin-marketplace-python-ipc is done and the mockup is approved, but new surfaces thread through assembled tracker.js fragments and the pages.go asset list |
| risk.test | high | 11 mock-adapter E2E scenarios, Chromium layout comparison against the mockup, fuzz parser, and 11-locale i18n parity across four phases |
| risk.security_or_contract | high | untrusted adapter markup rendered in a local dashboard, blob serving of adapter bytes, host-owned opt-in isolation from adapter writes, and an on-disk cache schema older binaries must still open (T0) |

## Phases

### Phase 1: Capability Option Set, `CacheStore` `RecordProjector`, Normalized SQLite Projection Schema & Adapter RPC Bindings

*Depends on `261127-feat-ws-plugin-marketplace-python-ipc#phase3` (`internal/wsext` Supervisor, `CacheStore`, `BlobStore`, `EphemeralBus`).*

1. **`CacheStore` `RecordProjector` & shared-handle transactions (`agents-plugin-tool/internal/wsext/cache.go`):**
   - Add `RecordProjector`, `RegisterProjector`, `WithTx`, and `WithReadTx` to
     `CacheStore` while keeping `CacheSchemaVersion = 1` (`meta.schema_version = 1`).
   - Invoke registered projectors atomically inside `Upsert` (for both upserts
     and `tombstone` / `replace_snapshot` sweeps) and `DeletePluginData`.
   - Call `RecordProjector.Validate` per merged record before the `ext_records`
     write, mapping failures to per-record `CacheUpsertRejection` entries.
   - Buffer `ProjectionEvent`s per `cacheRetry` attempt and deliver them via
     `AfterCommit` only after `tx.Commit` succeeds.
   - Add optional `workspace_id,omitempty` to `SyncNowParams` /
     `HistoryFetchParams` (`protocol.go`) and pass it through the
     `Supervisor.SyncNow` / `Supervisor.HistoryFetch` wrappers.
2. **Domain package & SQLite projection tables (`agents-plugin-tool/internal/wschat/`):**
   - Register the 5 exact `RecordTypeSpec`s (`chat.workspace`,
     `chat.conversation`, `chat.message`, `chat.user`, `chat.org_node`) and
     implement the additive `CREATE TABLE IF NOT EXISTS` DDL + indexes +
     `chat_messages_fts` triggers + idempotent one-time backfill from
     `ext_records` + orphaned-plugin purge, registering types and the projector
     before any `wsext.Supervisor` starts.
   - Route every post-RPC change to committed adapter data through
     `CacheStore.Upsert` (`delta`); write only `pending:`/`failed` optimistic
     rows to `chat_messages` directly.
   - Hide `tombstone = 1` messages from timeline/thread queries and exclude
     rows of tombstoned workspaces from every list/search query.
   - Implement host-owned `chat_conversation_host_prefs` (strictly isolated from
     `cache/upsert`), `chat_proposals` (`CreateProposal`, list, edit, approve,
     dismiss), and `chat_drawers` CRUD.
   - Implement deterministic `sort_key` synthesis (`%020d:%020d` fallback) and
     `client_msg_id` optimistic echo-merge across both echo-first and RPC-first
     orderings.
3. **Capability Option Set & `ws-ext/v1` RPC client bindings:**
   - Implement capability/limits parsing & validation helpers (including
     `org_tree` and `department`-group fallback), plus typed Go RPC wrappers
     over `Supervisor.Call` for `msg/send`, `msg/edit`, `msg/delete`,
     `msg/react`, `msg/mark_read`, `users/get`, `users/search`, `org/tree`,
     `conversation/members`, `conversation/open_dm`, and `search/remote`, plus
     wiring to `Supervisor.SyncNow`, `Supervisor.HistoryFetch`, and
     `Supervisor.BlobFetch`.
4. **Verification:**
   - Go unit & integration tests (`go test ./internal/wsext/... ./internal/wschat/...`):
     - `RecordTypeSpec` validation & `replace_snapshot` prefix reconciliation
       never clobbering `chat_conversation_host_prefs`.
     - Projector `Validate` rejection: a batch mixing valid records with one
       schema-invalid record (e.g. negative `ts_ms`, oversized `raw_meta_json`,
       `mail_meta` without `subject`) returns exactly that record in
       `Rejected`, writes it to neither `ext_records` nor `chat_*`, and commits
       the valid records.
     - T0 compatibility: opening a DB with `meta.schema_version = 1`, creating
       `chat_*` tables idempotently, backfilling pre-existing `ext_records`,
       purging all `chat_*` rows on `DeletePluginData`, and purging orphaned
       `chat_*` rows of an uninstalled plugin left by an old-binary uninstall.
     - Host write path: after a host `msg/edit` / `msg/delete` / `msg/react`
       write, a later adapter `cache/upsert` delta touching only another field
       (e.g. `reactions`) does not revert `text_md`, reset `deleted_at_ms`, or
       restore deleted text to `chat_messages_fts`; an RPC-first committed row
       is present in `ext_records`.
     - RPC-first send **with attachments** passes `Validate` (`blob:<blob_id>`
       refs) and clears the pending row; an echo-first send followed by the
       RPC reply leaves the adapter's echoed fields untouched; `mark_read` on a
       conversation without an `ext_records` row advances only the local
       cursor.
     - Orphan purge removes rows of an uninstalled plugin, keeps rows of
       installed plugins, and is skipped when the state file is missing,
       undecodable, or empty; `AfterCommit` may call `WithReadTx` without
       deadlock.
     - `replace_snapshot` on `chat.message` tombstones unlisted older rows and
       hides them (not "Message deleted"); delta pages never tombstone.
     - Projector events: a forced `cacheRetry` replay publishes each event
       exactly once, and a rolled-back attempt publishes none.
     - Workspace tombstone hides its conversations, messages, users, and org
       nodes from queries; re-upserting the workspace restores them.
     - `SyncNowParams` / `HistoryFetchParams` carry `workspace_id` to the
       adapter, and the field is omitted from the JSON when empty.
     - Until Phase 2 lands, `plain_fallback` is stored as supplied (or
       `text_md` verbatim when empty) and `ext_tags_json` as `''`; FTS
       assertions use that baseline.
     - Deterministic `(sort_key, ext_msg_id)` ordering, `client_msg_id`
       echo-merge (echo-first, RPC-first, and retry after failure),
       `chat_messages_fts` search (including `mail_subject` and
       `attachment_names`, excluding deleted/tombstoned rows), `org_tree`
       fallback, and capability/`limits` rejection across all RPCs.

### Result (94a8c6e) - 2026-12-02

Implemented Phase 1 in `cbfeeae746786880b6dff5004d3c05542b5f3efa` and
`94a8c6e298ab9a919abcef0dd3a74c4ffe8d20fc`.

- Added `RecordProjector`, registration, and shared-handle read/write transactions
  to `CacheStore`. Validation precedes raw writes; projection changes share the
  raw-record transaction. Retry attempts isolate events, and `AfterCommit` runs
  after releasing the cache mutex. Snapshot tombstones and uninstall cleanup use
  the same transaction.
- Added the five exact record specs, normalized projection tables, FTS triggers,
  typed queries, deterministic ordering, backfill, guarded installed-plugin purge,
  and host drawers/preferences/proposals. Types and projector register before
  supervisor startup. `CacheSchemaVersion` and `meta.schema_version` remain 1;
  existing raw records remain authoritative and additive tables are ignored by
  older binaries (T0).
- Added capability/limit validation and typed adapter/core RPC bindings. Committed
  mutations pass through raw-record deltas. A same-transaction conditional upsert
  preserves authoritative echo data across both send orderings and failed retries.
  Missing read timestamps resolve from cached committed messages before advancing
  the local cursor; unresolved timestamps fail before RPC.
- Parser-derived fields retain the stipulated Phase 1 baseline. Parser, HTTP/SSE,
  UI, mock adapter, and SDK work remain in Phases 2-4.

Verification (all Go commands ran on `w5090`, never local Windows):

- `go test -race -count=1 ./internal/wsext ./internal/wschat`: passed
  (`wsext` 5.864s, `wschat` 4.943s; `exec_ladder-triumph-dynamic`).
- `go test -race -count=1 ./internal/wsdashboard -run
  "Test(Daemon(Chat|ExtCache)|Extension)"`: passed, 4.954s (same job).
- `go vet ./internal/wsext ./internal/wschat ./internal/wsdashboard`,
  `GOOS=windows GOARCH=amd64 go build ./...`, and
  `GOOS=windows GOARCH=amd64 go test -c -o /dev/null ./internal/wsext ./internal/wschat`:
  passed (`exec_nautical-voter-undaunted`, exit 0). Frontend and package assets
  were generated before the full build.
- After the review fix, `go test -race -count=1 ./internal/wschat` passed in
  5.161s; `go vet ./internal/wschat`, the full Windows build, and Windows
  `wschat` test compilation passed (`exec_unmoving-progeny-liability`, exit 0).
  Unchanged `wsext` and dashboard inputs retain the preceding evidence.
- `go test -count=1 ./internal/wstestutil -run "^TestTestwaitRatchet$"` failed
  on seven pre-existing sleep sites in unchanged `internal/wsext/supervisor_test.go`
  (lines 45, 94, 98, 141, 183, 213, 1019); no baseline entries cover those sites.
  Neither that file nor the ratchet differs from the starting commit. No newly
  edited test was reported. This baseline failure remains unresolved.
- Gofmt, `git diff --check`, and byte checks passed; all 27 changed Go files have
  `crlf=0`. No UI comparison applies to this backend-only phase. No Windows
  security-software file-activity/latency measurement was performed; the new
  projection reuses the existing held SQLite handle and transaction rather than
  opening a separate application data file per action.

Independent `code-review-lite` report `3eaf69d5-01-findings.md` found no Critical
issues and one Important issue (omitted read timestamp), fixed with a regression
test in `94a8c6e`. Per the lite allocation there was no second review. Minor
observations remain: snapshot rejection paths disagree on whether a prior key is
seen; send dedup does not filter tombstoned committed rows; mutations of uncached
messages may fail local validation after remote success; one projection rollback
assertion is redundant with stronger cache tests; optional explicit null values
and duplicate projector registration need clarification; proposal payloads retain
resolved local attachment paths. These are recorded without expanding this phase.

Phases 2-4 remain unresolved. Keep this implementation branch; do not close the
ticket, merge, or push.

### Phase 2: `<wsext:.../>` In-Band Parser, Sanitizer & Lazy Blob Resolve Route

*Depends on Phase 1.*

1. **Strict Go parser & sanitizer (`agents-plugin-tool/internal/wschat/wsext_markup.go`):**
   - Implement the bounded state-machine parser for `<wsext:image/>`,
     `<wsext:mention/>`, `<wsext:channel/>`, `<wsext:file/>`, `<wsext:quote/>`,
     and `<wsext:card>` emitting the versioned `ext_tags_json` AST and deriving
     `plain_fallback` when omitted by the adapter.
   - Enforce URL scheme allowlist (`https:`, `http:`, `mailto:` only), HTML
     escaping, max tag count (`64`), max depth (`1`), attribute bounds, and
     graceful plain-text degradation for malformed, oversized, unknown, or
     reserved stage-2 tags.
   - Hook parser into the Phase 1 `chat.message` projector so `ext_tags_json`
     and `plain_fallback` are always sanitized before persistence.
2. **Lazy `<wsext:image>` & `<wsext:file>` resolution pipeline:**
   - Phase 2 owns and lands the `GET /api/ext/chat/plugins/{plugin_id}/blobs/resolve`
     route (in `agents-plugin-tool/internal/wsdashboard/ext_chat_routes.go`,
     behind `localViewer(r)` and `Cache-Control: private, no-store`) wired
     through `Supervisor.BlobFetch` (in-flight dedup) and existing
     `safeInlineBlobImageMIME` + `nosniff` + sandbox CSP response headers,
     together with its tests. Phase 3 adds the remaining routes to the same
     file and does not re-implement this one.
3. **Verification:**
   - Go unit + fuzz tests (`FuzzParseWsextMarkup`) covering malformed tags,
     nested tag rejection, XSS/`javascript:`/`data:` URL rejection, max-tag
     truncation, plain-text fallback equivalence, and deduped lazy `blob/fetch`
     resolution for `<wsext:image ref="..."/>`.
   - Blob-resolve route tests: `localViewer` 404 for non-local viewers, inline
     only for `png/jpeg/webp/gif`, `attachment` for every other MIME,
     `X-Content-Type-Options: nosniff`, and the sandbox CSP header.


### Result (250d36dd3) - 2026-12-02

Implemented Phase 2 in `250d36dd3846de1a4678d64a615684e08cf54785` and
`0bd5d37ca7f8587a7fdde55cf76b4dd569508aea`.

- Added the six read-only tags, version-1 AST, deterministic fallback, strict
  quoted-attribute scanner, 64-tag/one-level/8-attribute/2048-byte value limits,
  per-field bounds, and 64 KiB serialized-AST budget. Invalid, reserved, nested,
  and oversized syntax becomes escaped display text. Oversized ASTs become
  explicitly marked text previews; the full sanitized `text_md` remains in the
  projection and FTS, and raw adapter data remains unchanged in `ext_records`.
- Validate decoded URLs through `net/url` with only HTTP, HTTPS and mailto.
  Decode only terminated entities once at the markup boundary, preserving literal
  query parameters such as `&region=`. Goldmark identifies inline/reference/
  autolink destinations; unsafe-link segments and direct Markdown images degrade
  to literal Markdown. Ordinary safe Markdown remains available.
- Parse committed projection rows and optimistic sends, ignore adapter-supplied
  ASTs, sanitize supplied fallback, upgrade live Phase 1 rows whose AST is empty,
  and clear derived ASTs on soft deletion and tombstones. Host-owned preference
  tables and the schema-version-1 cache contract remain unchanged (T0).
- Registered the local-only GET/HEAD blob-resolve route in
  `ext_chat_routes.go`. It reuses `Supervisor.BlobFetch` in-flight dedup,
  purpose-scoped metadata cache reads, and plugin-owned `BlobStore.OpenBlob`.
  Cached and committed `blob:<id>` refs work offline. The shared byte-serving
  helper preserves the existing four-raster MIME allowlist, attachment fallback,
  `nosniff`, sandbox CSP and private/no-store headers; `download=1` forces an
  attachment even for raster bytes.

Verification (Go commands ran only on `w5090`, through an admitted
`parallel-run` slot with `--sync` inside the slot):

- Final job `exec_duration-recycling-bartender` exited 0:
  - `go test -short -count=1 ./internal/wschat -run "Test(ParseWsext|Markup)"`:
    passed, 0.136s.
  - `go test -short -count=1 ./internal/wsdashboard -run "TestExtChatBlob"`:
    passed, 0.138s. Tests include local-viewer refusal, safe/unsafe MIME,
    forced download, ownership, HEAD, offline/purpose-scoped cache, real lazy
    adapter staging, and four concurrent route callers sharing one fetch.
  - `go test ./internal/wschat -run "^$" -fuzz "^FuzzParseWsextMarkup$"
    -fuzztime=10s -parallel=2`: passed, 43,248 executions, 89 new interesting
    inputs, 11.032s.
  - `go vet ./internal/wsext ./internal/wschat ./internal/wsdashboard`: passed.
  - `go test -race -count=1 ./internal/wsext ./internal/wschat`: passed
    (`wsext` 5.585s, `wschat` 5.574s).
  - `go test -race -count=1 ./internal/wsdashboard -run
    "Test(Daemon(Chat|ExtCache)|Extension|ExtChatBlob)"`: passed, 4.960s.
  - `GOOS=windows GOARCH=amd64 go build ./...` and
    `GOOS=windows GOARCH=amd64 go test -c -o /dev/null
    ./internal/wschat ./internal/wsdashboard`: passed.
  - Package assets were generated before dashboard tests; the frontend bundles
    were built before the full Windows build. Ignored assets were not committed.
- Earlier targeted job `exec_attitude-unfair-stinging` passed. The initial
  compile-only test-fixture failure (promoted fields in a `SendParams` literal)
  was diagnosed as a test mistake and corrected before that passing run.
- Gofmt, LF byte checks (`crlf=0` for all nine changed Go files), commit trailer
  checks (no co-author trailer), and `git diff --check` passed. This phase adds
  no UI; the approved drawer mockup comparison belongs to Phase 3.
- Storage reuses Type 4 metadata on the held SQLite connection and Type 5 blob
  files. A cache hit adds no application-state file opens: byte serving retains
  one `Lstat`, one open and one close, with no duplicate validation `Lstat`.
  These are source-level operation counts; Windows security-software tracing
  and visible-latency measurements were not performed.

Independent `code-review-lite` artifact `065c80a3-01-findings.md` found no
Critical issues and one Important issue (double/legacy entity decoding in URLs).
The Important issue and Minor fallback-entity, full-text truncation, concurrent
route dedup and parser-derived-expectation observations were fixed in
`0bd5d37ca` and verified by the final gate. An unterminated attribute quote may
literalize later tags within the bounded 20 KiB scanner window; this safe,
bounded degradation is retained. Per the lite allocation there was no re-review.
The previously recorded Phase 1 timer-ratchet baseline was not rerun or changed.

Phases 3-4 remain unresolved and out of scope. Keep the implementation branch
and this ticket in `ready/`; do not close, merge, or push.

### Phase 3: Generalized Top-Right Drawer Strip, Dashboard HTTP/SSE API & Unified Chat/Mail UI

*Depends on Phase 1 and Phase 2.*

1. **Dashboard HTTP & SSE routes (`agents-plugin-tool/internal/wsdashboard/ext_chat_routes.go`):**
   - Register all `/api/ext/chat/*` endpoints (drawer CRUD, workspaces,
     conversations, host prefs, messages, threads, multi-attachment send with
     `BlobStore.StageDirect`, edit/delete/react/mark-read, `sync-now`,
     `backfill`, users, org-tree with fallback, unified
     FTS5 + optional remote search, draft/approval proposals, and live SSE
     stream bridged to `EphemeralBus` and projector/status/proposal events).
   - Enforce `localViewer(r)`, `Cache-Control: private, no-store`, and write
     origin/CSRF guards across all endpoints.
2. **Generalized top-right drawer strip & TypeScript Chat/Mail client UI:**
   - Surgically generalize `#tkhandles` and `#tkadd` in `tracker-mount.js` /
     `tracker-render.js` so Tracker handles and Chat/Mail drawer handles
     coexist seamlessly with mutual drawer exclusion and the unified `+`
     popover (`New Chat Plugin`, `New Tracker Repository`, `New Mail Adapter`,
     `Settings -> Extensions`).
   - Author the Chat/Mail client in TypeScript under
     `agents-plugin-tool/frontend/src/ext-chat-drawer.ts` and
     `agents-plugin-tool/frontend/src/ext-chat/` (compiled via `build.mjs` into
     `assets/generated/ext-chat-drawer.mjs`, served via `generatedAsset`), plus
     `agents-plugin-tool/internal/wsdashboard/assets/ext-chat-drawer.css`
     matching `ai-docs/manuals/dashboard-style.md` and the approved mockup
     `ai-docs/assets/mockups/261202/chat-drawer-client/index.html`:
     - `26px` pill handles with unread/mention badges, connection dot, and fold
       chevron; `.tk-drawer` drop-down sheet geometry.
     - `60px` left vertical rail (`Chat`, `Contacts`, `Org Chart`, `Mail`,
       `Search`) with default **Hide** policy for unsupported capabilities and
       clean group-chat-only (`channels: false`) rendering.
     - Timeline with "New messages" divider, monotonic `msg/mark_read`,
       distinct thread panel vs. quoted reply preview, DOM-safe `<wsext:.../>`
       AST renderer (zero untrusted `innerHTML`), Mail folder/header view &
       composer, `agent_read_opt_in` toggle pill, failed-send bubble with a
       user `Retry` control (same `client_msg_id`, disabled until
       `retry_after_ms` elapses), and draft / 1-click owner approval tray.
     - Keyed incremental DOM updates (`performance.md`) and 11-locale `wsi18n`
       parity (`js.extchat.*`).
3. **Verification:**
   - Go route/SSE/security tests (`localViewer` 404, `TrustedWrite` guard on
     every `POST`/`PATCH`/`DELETE`, adapter-error -> HTTP status mapping,
     proposal approval/dismissal, SSE events published only after commit,
     `generatedAssetFrom` test, `wsi18n` parity).
   - **Phase 3 data source:** route, UI, and browser tests run without the
     Phase 4 mock adapter, against a `CacheStore` seeded through
     `CacheStore.Upsert` plus a fake supervisor/runtime snapshot that reports
     the Lv.1–Lv.4 and group-chat-only capability sets and answers the chat RPCs
     deterministically.
   - Frontend `npm run verify` (`tsc` + `node:test`) and `node build.mjs`.
   - Existing Tracker regression tests (confirming `#tkadd` -> Tracker
     registration and Tracker drawer behavior remain unbroken).
   - Playwright Chromium browser verification comparing rendered layout,
     `#tkhandles` / `#tkadd` popover, `60px` rail, capability Hide behavior
     (Lv.1–Lv.4 + group-chat-only), Mail view, `<wsext:.../>` cards, and
     proposal tray against
     `ai-docs/assets/mockups/261202/chat-drawer-client/index.html`: capture
     result screenshots of the implemented dashboard and screenshots of the
     mockup at the same viewport and state, and compare each pair side by side.
   - Drawer `domain` and mail compose tests: a `chat` drawer and a `mail`
     drawer on the same chat+mail plugin both show every capability-backed
     rail tab, differ only in icon, badge source, and landing tab;
     `POST /api/ext/chat/drawers` returns `400` for an undeclared domain when
     capabilities are known; a composed mail targets the `sent`-role folder
     (pending row in that folder) and falls back to the selected folder when no
     folder declares `sent`.

### Result (815dff1c0) - 2026-12-03

Integrated the seven Phase 3 commits through `7c7226a36` onto develop
`e65d9ab18175` in merge checkpoint `2f9fef85e`; fixture repairs are in
`815dff1c04f7284bef5dfc4efe1616475d469914`, per owner decision (50)=a.

- Added the local-only HTTP/SSE client surface, generalized Tracker/Chat/Mail
  handles and universal add menu, capability-driven TypeScript drawer, safe AST
  rendering, Mail folders/composer, proposals, incremental updates and translations.
  Kept develop's shell capability replay, caption inset, remote-chat asset coverage,
  fullscreen overlay coverage and all existing locale values during conflict resolution.
- All eleven locales contain the same 86 `js.extchat.*` keys; every pre-existing
  develop key/value was checked and retained. Existing Phase 1/2 stores and raw
  records remain authoritative; no schema/protocol boundary is introduced (T0).
- Finding A: optimistic Mail DOM presence preceded the POST/RPC record. Await the
  successful fallback-send response before asserting its Inbox target.
- Finding B: the lead confirmed the historical log predates `04ccbd1a0`, which
  added resolved HTTP persistence polling before leaving the room. It does not
  reproduce on this tree. Both JavaScript cursor checks and the final Go prefs
  assertion pass; observed persisted cursor was 1800000000000. The SQL upsert
  advances only for a greater timestamp, and `/live` updates message projection,
  not host preferences. No product assertion was weakened or store change needed.
- Finding C: develop also had the stale three-button shell expectation. Include
  the rendered memo control between Home and global settings.

Verification ran on w5090 through admitted parallel-run slots with sync inside
the slot; no Go build/test ran on local Windows.

- Job `exec_blanching-rhyme-prewar`:
  `node frontend/build.mjs --install`, package asset generation, and
  `npm run --prefix frontend verify` passed (typechecks, 645 tests).
  `go test -v -count=1 -timeout 5m -run
  'Test(ExtChatDrawerBrowser|ShellTopbarBrowser|Ext|Tracker)' ./internal/wsdashboard`
  passed (63.070s; drawer browser 38.30s, shell browser 6.27s).
  `go test -count=1 ./internal/wsi18n ./internal/wschat`: wschat passed
  (0.773s); wsi18n failed on historical fixture references to
  `gear.theme.auto` and `gear.theme.auto.sub`. Both keys were already absent
  at `5a8761df4`, `e65d9ab18175`, and `2f9fef85e`; left unchanged.
- Final job `exec_alright-grill-outer`:
  `go test -count=1 -run '^TestTestwaitRatchet$' ./internal/wstestutil`
  passed (1.089s), confirming zero new timer violations.
  `go test -race -count=1 ./internal/wsext ./internal/wschat ./internal/wscred
  ./internal/wsi18n`: wsext (5.839s), wschat (6.136s), wscred (3.062s)
  passed; wsi18n retained the same baseline failure.
  `go test -race -short -count=1 ./internal/wsdashboard` failed (204.305s)
  on unchanged `audit_routes_test.go:626` (17 allocations for a 1 MiB seam)
  and the pre-existing `css_collision_test.go:345` dashboard/whiteboard
  `.close` collision. Neither file was edited.
  `GOOS=windows go build ./...` passed. The shell ran these commands
  separately; its exit 0 reflects the successful build, not a green test gate.
- Eight screenshot pairs were refreshed from the tested final code at 1440x1000:
  lv1-rail, lv2-rail, lv3-rail, group-rail, lv4-chat, rich-proposal, popover,
  and Mail. All actual/reference pairs were inspected side by side, including
  the recaptured Mail reader and composer; zero `failure.actual.png`.
  Structure, capability Hide behavior and tonal styling align; fixture content,
  language and shell geometry differ, so this is not pixel equality.
- Local frontend bundles were regenerated; package asset `--check` passed
  after regeneration. LF checks report CR=0 and `git diff --check` passes.
  Read-only merge-tree against develop is clean.
- Removed local `D:/Temp/wschat-p3-captures`, `D:/Temp/wschat-p3-fresh`,
  the new final capture directory and all remote `/tmp/wschat-p3-*` plus
  the temporary capture export. No binary captures were committed.

No new independent review was requested for this integration; imported review
fixes remain included. No Windows V3 syscall/latency measurements were performed.
The broader suite failures remain visible for lead follow-up; they do not justify
unrelated edits in this assignment. Phase 4 remains unresolved. Keep the ticket in
`ready/`; do not merge, push, close the ticket or release the worktree.

### Phase 4: Deterministic Mock Adapter (`ws-ext/v1` Simulator) & Python Adapter SDK/Template

*Depends on Phase 3.*

1. **Deterministic Mock Adapter (`agents-plugin-tool/internal/wschat/mockadapter/` + CLI `agents-plugin-tool/cmd/ws-ext-mock-chat/`):**
   - Implement a zero-network, deterministic `ws-ext/v1` stdio JSON-RPC adapter
     executable with explicit CLI flags:
     - `--scenario <name>`: `lv1-basic`, `lv2-standard`, `lv3-full-org`,
       `lv4-chat-mail` (mail folders declare `folder_role` `inbox`, `sent`,
       `drafts`, `trash`; one extra folder with `''`), `group-chat-only` (`channels: false, mpim: true, dm: true`),
       `fault-rate-limit` (`RATE_LIMITED` + `retry_after_ms` recovering on
       idempotent `client_msg_id` retry), `fault-reauth` (multi-step
       `auth/reauth_required` with `challenge_asset_blob_id` -> `auth/submit`),
       `fault-offline` (`NETWORK_TRANSIENT` with local FTS5 cache continuity),
       `echo-race` (`cache/upsert` echo arriving before `msg/send` reply),
       `ephemeral-burst` (`typing`/`presence`/`read_cursor_live` TTL verification
       with 0 SQLite writes), and `blob-lazy` (`blob/fetch` -> `blob/prepare` ->
       `blob/commit` for `<wsext:image/>`, thumbnails, and attachments).
     - `--seed <int>` (default `42`), `--max-text-bytes <int>`,
       `--max-attachments <int>`, `--max-attachment-bytes <int>`,
       `--ephemeral-interval-ms <int>` (default `0`), `--delay-ms <int>`.
2. **Python Adapter SDK & Template (`agents-plugin-tool/sdk/ws-ext-python/`):**
   - `ws_ext_sdk/`: stdlib-only Python 3.10+ package providing 4 MiB-bounded
     NDJSON stdio framing, JSON-RPC 2.0 request/notification router, `ExtAdapter`
     base class, `Capabilities` & `AdapterLimits` builders, `CacheUpsertBuilder`
     (emits `mode: "delta"` for message pages and incremental sync;
     `replace_snapshot` on `chat.message` only for a full conversation set),
     `BlobStager` (`blob/prepare` -> SHA-256 -> `blob/commit` / `blob/abort`),
     `EphemeralEmitter`, and canonical `ExtError` helpers.
   - `template-chat-adapter/`: downstream-clean installable
     `ws-extension-marketplace/v1` plugin (`manifest.json` with `config_schema`
     and 2-tier `wscred` secret declarations, `adapter.py`, `README.md`). The
     template and `README.md` show mail adapters populating
     `chat.conversation.folder_role` so the host composer can target the Sent
     folder.
   - `tests/`: Python `unittest` suite covering framing, handshake, upsert,
     blobs, auth, and chat RPCs.
3. **Verification:**
   - Automated Go E2E suite spawning the Deterministic Mock Adapter under
     `wsext.Supervisor` across all 11 scenarios (`lv1-basic` through `blob-lazy`)
     exercising the full Dashboard HTTP/SSE API, SQLite projection/FTS5,
     `<wsext:.../>` rendering, lazy blobs, and proposal approval flow with zero
     external network dependencies.
   - Python SDK unit tests (`python -m unittest discover`) and Go supervisor
     smoke test against `template-chat-adapter` (skipped cleanly only when no
     Python 3 interpreter is present in the test environment).

### Result (566bdcb763) - 2026-12-03

Implemented Phase 4 in `566bdcb763002d08882f650b194c65f4cc1a657c`.

- Added the zero-network Go `ws-ext-mock-chat` CLI and reusable
  `wschat/mockadapter` simulator with all eleven scenarios, seeded fixtures,
  capability presets, configurable limits/delays, idempotent rate-limit retry,
  two-step reauthentication with staged challenge image, offline cache continuity,
  echo-before-reply ordering, RAM ephemeral bursts and lazy image/thumbnail/file
  staging. Mail fixtures include Inbox, Sent, Drafts, Trash and an unclassified
  folder. All sends acknowledge their cache echo before returning.
- Added the stdlib Python 3.10+ SDK with bounded binary NDJSON, a reentrant
  synchronous JSON-RPC router, lifecycle/auth/cursor helpers, capabilities and
  limits builders, delta/full-conversation snapshot builder, blob staging with
  SHA-256 and abort cleanup, ephemeral emitter and canonical errors. The
  installable marketplace template vendors the SDK, declares configurable
  secrets, and documents two-tier wscred ownership and Sent `folder_role`.
  Tests enforce vendored-source and manifest equality.
- Added supervisor/dashboard E2E coverage for all eleven scenarios through real
  isolated stdio processes, HTTP/SSE, projection/FTS, mail folder roles, rich AST
  and lazy blob routes, approval, rate-limit deduplication and ephemeral TTL
  expiry with zero SQLite changes. Python template supervisor smoke skips only
  when no Python 3 interpreter is available. Mock unit/protocol tests cover
  validation, deterministic seeds, framing, bidirectional calls and send limits.
- No existing production files or protected parallel-review files changed.
  This is additive T0 reference code: it uses the existing `ws-ext/v1` handlers,
  schema-version-1 cache and host-owned Type 4 metadata/Type 5 blobs.

Verification ran on w5090 through admitted parallel-run slots with sync inside
slots; no Go test or build ran locally on Windows.

- Final job `exec_maternity-valid-coyness` exited 0 with fail-fast shell semantics:
  - `python3 -m unittest discover -v` in `sdk/ws-ext-python`: 12 passed (0.071s).
  - `go test -race -count=1 -timeout 5m ./internal/wschat/mockadapter
    ./internal/wsext ./internal/wschat`: passed (1.082s, 5.795s, 5.687s).
  - `go test -race -count=1 -timeout 5m -run
    'Test(ChatMock|DaemonChat|ExtChatBlob)' ./internal/wsdashboard`: passed
    (17.126s), including all eleven simulator scenarios.
  - `go test -count=1 -run '^TestTestwaitRatchet$' ./internal/wstestutil`:
    passed (1.150s).
  - `python3 scripts/generate-package-assets.py --check` and
    `GOOS=windows go build ./...`: passed.
- Targeted dashboard iteration `exec_ecard-keenness-sepia` passed all scenarios
  (0.623s). Initial `exec_unmasked-chain-confidant` compiled and passed the
  Python supervisor smoke but exposed an absolute executable path in the new
  dashboard fixture; fixed the fixture to link/copy a plugin-relative executable.
  No production launcher guard was changed.
- Remote frontend/package preparation `exec_qualify-passable-refract` passed.
  New Go files were formatted remotely and retrieved. All 21 implementation and
  plan files have CR=0; `git diff --check` passes.

No independent review or new browser screenshot run was requested for this
phase; the Go E2E checks existing rich rendering AST and byte routes. The Python
transport deliberately has one thread and requires bounded handlers. Callers
must unblock abstract nonclosable readers when cancelling the Go simulator.
No Windows security-software syscall/latency measurement was performed.
Keep this ticket in `ready/`; lead review/merge/closing remains outstanding.

Read-only `git merge-tree --write-tree HEAD develop` passed against the current
`develop` tip with no conflicts. `ws/tickets.verify` passed with the existing
Sage digest freshness warning; this update only appends implementation evidence
and leaves the settled decisions and phase plans unchanged.


## Resolution (2026-12-03)

All 4 phases (Phases 1-2 at e65d9ab18175, Phase 3 at 8ce917dbd82a, Phase 4 at f9a5829fd75d) and Review Sweep 10 Important fixes (5cad62d98755, 7db85d478c1d) landed and verified on develop; closed per owner confirmation (59)=ok.
