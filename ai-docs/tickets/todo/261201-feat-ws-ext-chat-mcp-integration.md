---
title: "외부 메신저 확장 MCP 연동 (ws/ext.chat.*): 채널 opt-in 읽기·검색, 초안·원클릭 승인 제안 및 비강제 알림"
blocked-by: 261127-feat-ws-pluggable-chat-mail-client#phase3
related:
  261127-feat-ws-plugin-marketplace-python-ipc: underlying ws-ext/v1 extension host and Go SQLite WAL+FTS5 cache
  261127-feat-ws-pluggable-chat-mail-client: normalized chat schema, Capability Option Set, and Dashboard draft/approval UI
  261112-research-ws-daemon-extension-protocol-chat-adapter: future Phase 2 external WS transport and daemon_events
---

# External Messenger Extension MCP Integration (ws/ext.chat.*)

## Background

Both the Human Dashboard UI and Agent/Companion workflows need controlled
access to synced external conversations without creating parallel messenger
bridges or duplicating external connections (`2026-12-01 chat-adapter (04)=a`).
Sharing the Go-owned SQLite WAL+FTS5 cache and `ws-ext/v1` extension host from
`261127-feat-ws-plugin-marketplace-python-ipc` and the normalized domain model
from `261127-feat-ws-pluggable-chat-mail-client` lets one daemon boundary serve
both surfaces.

At the same time, exposing external chat content to LLM agents introduces four
concrete hazards that must be prevented by design:

1. **Private channel leakage:** syncing a channel for the human Dashboard must
   not automatically expose its messages to agents.
2. **Prompt injection:** external message text, display names, quoted reply
   previews, mail subjects, and attachment filenames are untrusted external
   inputs.
3. **Unauthorized external writes:** agents must never autonomously send
   messages or reactions to external workspaces.
4. **Turn hijacking:** incoming chat mentions or watched-channel traffic must
   not interrupt active coding lead turns.

## Decisions

*(All settled in `2026-12-01 chat-adapter`: `(02)=ok`, `(04)=a`, `(11)=a`, `(14)`, `(16)=a`, `(18)=ok`)*

- **First-class dual consumers with fail-closed external writes — settled `(04)=a`:**
  - **Chosen:** Support both the Human Dashboard UI and Agent/Companion MCP
    read/search/propose/notify workflows atop the shared Go SQLite WAL+FTS5
    cache, while keeping outbound external writes fail-closed by default.
  - **Rejected:** Human-UI-only isolation (forcing agents to stay blind or build
    separate bridges); agent-automation-only with minimal UI.
- **Modular `ws/ext.chat.*` MCP namespace — settled `(14)`:**
  - **Chosen:** Name the MCP tools under **`ws/ext.chat.*`**, keeping
    `ws/ext.*` clean for future domain tool groups such as `ws/ext.mail.*`.
  - **Rejected:** Flat `ws/ext_chat.*` naming.
- **Per-channel `agent_read_opt_in` (default `false`) — settled `(11)=a`:**
  - **Chosen:** Enforce a per-conversation `agent_read_opt_in` flag (default
    `false`) inside the Go daemon across all `ws/ext.chat.*` read and search
    paths. Both Companion and explicitly opted-in/subscribed leads may consume
    opted-in channels.
  - **Rejected:** Default-read access across all Dashboard-synced channels;
    Companion-only visibility excluding explicitly opted-in leads.
- **Untrusted provenance wrapping on all external text fields — settled `(11)=a`, `(18)=ok`:**
  - **Chosen:** Every `ws/ext.chat.*` read and search response wraps all
    external text fields — explicitly `text_md`, `display_name`, `reply_preview`,
    `subject`, and `attachment.filename` — with untrusted-content provenance
    metadata before returning payloads to callers.
- **Fail-closed write model (draft default, optional 1-click owner approval) — settled `(04)=a`, `(11)=a`:**
  - **Chosen:** Expose NO autonomous external send tool or endpoint.
    `ws/ext.chat.propose_message` and `ws/ext.chat.propose_reaction` validate
    against adapter capabilities and `limits`, then:
    - **Default (`mode: "draft"`):** save a **Dashboard draft** for manual
      human review and send.
    - **Optional (`mode: "approval"`):** only when explicitly permitted by
      per-channel policy, enqueue an **owner 1-click approval modal** in the
      Dashboard; actual `msg/send` / `msg/react` execution occurs only after
      explicit owner confirmation.
- **Non-waking inbound digest notifications — settled `(11)=a`:**
  - **Chosen:** Route incoming mentions and watched-channel events into a
    Go-owned **in-memory non-waking digest queue** consumed by Companion or
    explicitly subscribed leads at their next turn or digest boundary, never
    interrupting or waking an active coding lead turn.
- **Compatibility tier — T0 additive (`(02)=ok`):**
  - Introduces new optional `ws/ext.chat.*` MCP tools and an additive
    `agent_read_opt_in` column/setting (default `false`) without modifying
    existing MCP tools, `/mcp` hello, or existing stores.

## MCP Tool Contract (`ws/ext.chat.*`)

```text
ws/ext.chat.list_conversations(
  plugin_id?, workspace_id?, kind?, include_unopted?
) -> [{
  plugin_id, workspace_id, conv_id, kind, display_name,
  agent_read_opt_in, unread_count, capabilities
}]
# Never includes message previews or snippets for conversations where agent_read_opt_in is false.

ws/ext.chat.read_messages(
  plugin_id, workspace_id, conv_id,
  thread_root_id?, cursor?, limit?, backfill?
) -> { messages, next_cursor?, provenance }
# Enforces agent_read_opt_in == true. Reads Go SQLite cache first; when backfill == true and
# sync_backfill is supported, triggers ws-ext/v1 history/fetch. Wraps untrusted fields:
# text_md, display_name, reply_preview, subject, attachment.filename.

ws/ext.chat.search(
  query, plugin_id?, workspace_id?, conv_id?, remote?, limit?
) -> { hits, provenance }
# Searches agent_read_opt_in == true conversations only. Uses Go SQLite FTS5 by default;
# optionally invokes search/remote when remote == true and search_remote is supported.
# Wraps text_md, display_name, reply_preview, subject, attachment.filename.

ws/ext.chat.propose_message(
  plugin_id, workspace_id, conv_id, text_md,
  thread_root_id?, thread_broadcast?, reply_to_ext_msg_id?, mentions?,
  mode?: "draft" | "approval"
) -> { proposal_id, mode, status: "draft_saved" | "awaiting_owner_approval" }
# Validates capabilities and adapter limits. Creates Dashboard draft by default; enqueues
# owner 1-click approval modal only when channel policy permits mode == "approval".
# NEVER sends autonomously.

ws/ext.chat.propose_reaction(
  plugin_id, workspace_id, conv_id, ext_msg_id, emoji,
  mode?: "draft" | "approval"
) -> { proposal_id, mode, status: "draft_saved" | "awaiting_owner_approval" }
# Same fail-closed capability/limits validation and draft/approval policy; NEVER reacts autonomously.
```

## Constraints

- **Applicable manuals:**
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/dashboard-style.md`
- **No file I/O on read/digest hot paths:** Serve reads from the existing held
  Go SQLite connection and buffer inbound mention/watch notifications in the
  Go-owned in-memory digest queue (`ai-docs/manuals/performance.md`).
- **Strict prompt-injection & execution boundary:** Never auto-execute
  commands, tool calls, or autonomous external writes from external chat
  payloads, and never wake or interrupt active coding lead turns from inbound
  chat events.

## Phases

### Phase 1: Go MCP Tools (`ws/ext.chat.*`), Opt-In/Provenance Guardrails, Draft/Approval Queue, and Non-Waking Digest

*Depends on `261127-feat-ws-pluggable-chat-mail-client#phase3` (normalized SQLite schema, `ws-ext/v1` RPC bindings, and Dashboard draft/approval tray seam).*

1. **Go MCP tools (`ws/ext.chat.*`):**
   - Register `ws/ext.chat.list_conversations`, `ws/ext.chat.read_messages`,
     `ws/ext.chat.search`, `ws/ext.chat.propose_message`, and
     `ws/ext.chat.propose_reaction` as `T0` additive MCP tools in the Go
     daemon (`agents-plugin-tool/internal/mcp/`).
2. **Opt-in enforcement & untrusted provenance wrapping:**
   - Enforce `agent_read_opt_in == true` in Go before any message read, FTS5
     search, `history/fetch` backfill, or `search/remote` call, ensuring
     `list_conversations` never leaks previews for unopted channels.
   - Wrap all 5 external text fields (`text_md`, `display_name`, `reply_preview`,
     `subject`, `attachment.filename`) with explicit untrusted-source
     provenance metadata.
3. **Fail-closed draft/approval queue & Dashboard integration:**
   - Validate capability flags (`send`, `threads`, `thread_broadcast`,
     `quoted_replies`, `mentions`, `reactions`) and adapter `limits`
     (`max_text_bytes`, `supported_reactions`) on every `propose_*` call.
   - Persist proposals as Dashboard drafts by default, or enqueue into the
     Dashboard owner 1-click approval modal only when per-channel policy
     explicitly permits `mode: "approval"`, executing `msg/send` or `msg/react`
     only after explicit owner click.
4. **Non-waking inbound digest queue:**
   - Maintain a Go-owned in-memory digest queue for mentions and watched-channel
     events delivered to Companion or explicitly subscribed leads at their next
     turn/digest boundary without waking or interrupting active coding turns.
5. **Verification:**
   - Unit and integration tests covering:
     - `agent_read_opt_in` enforcement across `list_conversations` (no leaked
       previews), `read_messages`, and `search` (local FTS5 and `search/remote`).
     - Untrusted provenance wrapping of all 5 fields (`text_md`,
       `display_name`, `reply_preview`, `subject`, `attachment.filename`).
     - Fail-closed write guarantees (no autonomous send endpoint; `approval`
       mode rejected when channel policy disallows it; adapter `limits`
       enforcement).
     - Non-waking digest queue isolation (active coding lead turns are never
       interrupted).
     - End-to-end flow running against the Deterministic Mock Adapter from
       `261127-feat-ws-pluggable-chat-mail-client#phase4`.
