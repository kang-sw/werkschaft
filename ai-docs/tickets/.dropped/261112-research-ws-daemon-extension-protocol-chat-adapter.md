---
title: "데몬 확장 프로토콜: 외부 채팅 앱을 연결하는 어댑터 WebSocket 서버에 dashboard 데몬이 접속"
related:
  261107-epic-ws-dashboard-messenger-round2: dashboard-side messaging UI; not the external bridge
  261127-feat-ws-plugin-marketplace-python-ipc: Phase 1 local stdio ws-ext/v1 host (python and exec runtimes) and reserved ext/action + host/event method slots
  261127-feat-ws-pluggable-chat-mail-client: normalized Slack-style chat/mail domain schema and Capability Option Set over ws-ext/v1
  261201-feat-ws-ext-chat-mcp-integration: agent/Companion ws/ext.chat.* MCP tools over the Go SQLite cache
  261118-feat-ws-remote-chat-bridge: transport and routing alignment target for daemon-initiated remote chat bridges
dropped: 2026-12-12
---

# Daemon extension protocol and chat adapter

## Background

User, 2026-11-12 (whiteboard topic `chat-adapter`): define a protocol that
extends the dashboard daemon. The daemon connects as a WebSocket client to
an adapter server that implements the protocol's interface; the adapter
bridges an external chat application to the daemon. The first adapter
targets the user's company chat, whose client is poor and speaks plain
HTTP: the user intends to reimplement that client in an adapter, working
from the decompiled original.

On `2026-12-01` (`chat-adapter` `(06)=a`, `(16)=a`), Phase 1 local/installed
adapter hosting (`ws-ext/v1` JSON-RPC 2.0 over daemon-spawned `stdin`/`stdout`
for `python` and `exec` runtimes) was split out into
`261127-feat-ws-plugin-marketplace-python-ipc`,
`261127-feat-ws-pluggable-chat-mail-client`, and
`261201-feat-ws-ext-chat-mcp-integration`. This research ticket narrows its
remaining scope to **Phase 2 external persistent adapter server transport**
(reusing the exact `ws-ext/v1` JSON-RPC 2.0 envelope over WebSocket/HTTP),
reserved **`daemon_events` (`host/event`)** outward notifications, reserved
`interactive_actions` (`ext/action`) transport considerations, and alignment
with `261118-feat-ws-remote-chat-bridge`.

## Topic 1: what crosses the protocol

- Outward: tracker events (the daemon event hook already delivers `v: 1`
  JSON events to local commands), session status, notifications via reserved
  `daemon_events` (`host/event`).
- Inward: chat messages and domain state via `ws-ext/v1` (`cache/upsert`,
  `event/ephemeral`, `ws/ext.chat.*` consumer path) or into the tracker.
- Identity and routing: which session or store a chat conversation maps to,
  aligning with `261118-feat-ws-remote-chat-bridge`.

## Topic 2: protocol shape

- Connection direction (daemon dials an external persistent WebSocket/HTTP
  adapter server), authentication, reconnect and backlog delivery handoff with
  Go SQLite `sync/cursor_*` watermarks, and capability negotiation.
- Reuse the single `ws-ext/v1` JSON-RPC 2.0 envelope defined in
  `261127-feat-ws-plugin-marketplace-python-ipc` as an additive (`T0`)
  transport under `ai-docs/manuals/release-compatibility.md`.

## Topic 3: boundary

- This repository ships only the generic protocol and the daemon's client
  side (Architecture Rules 1 and 4); any private/proprietary adapter lives in
  a separate external project.
- Decompiling any external client may run into its license or organizational
  security policy; the user checks that before relying on the result.

## Outcome Ledger

### Verified Findings
- The tracker daemon event hook (`tracker-hooks.json`, events with `v: 1`)
  is the existing outward extension point.
- Phase 1 local/installed adapters are standardized in
  `261127-feat-ws-plugin-marketplace-python-ipc` on `ws-ext/v1` JSON-RPC 2.0
  over UTF-8 NDJSON `stdin`/`stdout` (`runtime: "python" | "exec"`), with
  `host/event` (`daemon_events`) and `ext/action` (`interactive_actions`)
  explicitly reserved for Phase 2.

### Confirmed Decisions
- Settle the interface's scope through this research before any epic
  (user, `(577)` c).
- **`2026-12-01 chat-adapter (06)=a, (07)=a, (16)=a`:**
  - Phase 1 local/installed adapter execution is owned by
    `261127-feat-ws-plugin-marketplace-python-ipc` (`ws-ext/v1` stdio JSON-RPC
    2.0 for `python` and `exec` runtimes), paired with
    `261127-feat-ws-pluggable-chat-mail-client` (Slack-style normalized
    chat/mail schema and Capability Option Set) and
    `261201-feat-ws-ext-chat-mcp-integration` (`ws/ext.chat.*` MCP tools).
  - Remaining scope of `261112` is narrowed to **Phase 2 external persistent
    adapter server transport** (daemon dialing an external WebSocket/HTTP
    server reusing the exact same `ws-ext/v1` JSON-RPC 2.0 envelope without
    inventing a second message protocol), plus the reserved **`daemon_events`
    (`host/event`)** outward notification capability (tracker events, session
    status/notifications) and transport/routing alignment with
    `261118-feat-ws-remote-chat-bridge`.

### Proposals
- None yet.

### Open Questions
- WebSocket/HTTP client authentication and trust negotiation when the daemon
  dials an external persistent adapter server (mTLS vs. bearer token stored in
  `wscred`, explicit endpoint trust consent).
- Reconnect and backlog handoff between an external persistent adapter server
  and Go-owned SQLite `sync/cursor_*` watermarks / `history/fetch`.
- Outward `host/event` (`daemon_events`) subscription filters, delivery
  guarantees, and privacy boundaries for tracker events and session
  status/notifications.
- Transport and conversation-to-session routing alignment with
  `261118-feat-ws-remote-chat-bridge`.

### Rejected Alternatives
- Fixing scope early as outward-only (`(577)` a) or bidirectional (`(577)` b)
  before settling the adapter model.
- **`2026-12-01 chat-adapter (06)=a, (16)=a`:** Using an external WebSocket
  server as the Phase 1 primary transport instead of daemon-spawned
  `stdin`/`stdout`; inventing a second Phase 2 message envelope instead of
  reusing `ws-ext/v1` JSON-RPC 2.0; creating a new umbrella epic before Phase 1
  lands.


## Resolution (2026-12-12)

Dropped in 2026-12-12 >1-month backlog housekeeping batch ((2766)=a); non-core/low-priority/stale item older than 1 month.
