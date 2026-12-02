---
title: "데몬 ws/mailbox 원격 가상 피어(id:remote-*) · Type 3 아웃박스/중복제거 · 수신 영수증"
parent: 261201-epic-ws-companion-remote
related:
  261202-feat-ws-remote-relay-v1: sibling independent relay protocol ticket
---

# Daemon `ws/mailbox` Remote Virtual Peer (`id:remote-*`), Type 3 Outbox/Dedupe & Receipts

## Background

Companion Remote Chat (`261201-epic-ws-companion-remote`) routes every remote 1:1 DM and client-brokered group room through Werkschaft's internal `ws/mailbox` (`(1553)=c`, `(1556)=a`, `(1563)=a`). Sessions receive curated remote messages in their mailbox and reply explicitly via `mailbox.send(to: "id:remote-<conv-token>")`, keeping internal tool logs and whiteboard chatter separate from curated human-facing replies.

Codebase investigation against `develop` established four structural gaps that this ticket resolves cleanly before the E2E transport bridge (`261202-feat-ws-remote-bridge-engine`) wires in:
1. `internal/wsmailbox/address.go` currently accepts only 1–36 lowercase ASCII letters after `id:`, rejecting `id:remote-<token>` (hyphen/digits).
2. `wsmailbox` has no virtual-peer sink registry; `QueueHold` runs under the store lock and forbids network I/O, so outbound replies require a **Type 3 durable SQLite outbox** with ACK-based deletion and `event_id` deduplication.
3. Unknown `id:` senders default to `relation: peer` (peer lead authority) in `internal/wsagent/agent_delivery.go`; inbound remote mail must carry distinct daemon-authored provenance notes (`1:1 DM` vs `group room` with silence-allowed rule).
4. Session eligibility and wake behavior differ by session kind: Hosted Leads, Companion Brain, and live/parked daemon workers auto-wake/steer on `wswake.Mailbox`, whereas External CLI leads are `manual-poll` (`mailbox.recv`) and require explicit `delivered_to_mailbox` → `consumed_by_cli` receipt events (`(1561)=a`). In addition, 1:1 DM turns that end without calling `mailbox.send(to: "id:remote-...")` require a neutral `turn_ended_no_reply` status event (`(1556)=a`).

## Decisions

- **Virtual peer address grammar (`(1553)=c`, `(1563)=a`):** Extend `internal/wsmailbox` address parsing (capability-gated behind daemon feature `remote_chat: v1`) to accept `id:remote-<token>` where `<token>` is `8–24` lowercase ASCII letters/digits (`[a-z0-9]{8,24}`, total handle length ≤ 34 chars, no nested hyphens or spaces). Support both scalar `mailbox.send` and fan-out (`to[]`, `cc`, `bcc`) through the common delivery seam.
  - Rejected: overloading named `name@scope` addresses (different presence namespace); routing via `wsinbox` + `wslive` SSE HTML (`261118` legacy approach superseded by `(1553)=c`).
- **Per-(client, conversation) handle isolation (`(1563)=a`):** Map `(client_id, conv_id, target_session_reply_id) <-> id:remote-<token>` in a daemon-owned remote peer registry. A single local session participating simultaneously in a 1:1 DM and multiple group rooms receives distinct `id:remote-<token>` reply handles so `mailbox.send` responses never cross-contaminate conversations.
- **Distinct daemon-authored provenance notes (`(1553)=c`, `(1556)=a`, `(1563)=a`):** Never let inbound remote mail inherit `relation: peer` lead authority or Companion Brain advisory notes. Stamp a daemon-authored provenance header before the message body:
  - **1:1 DM:** `[ws note: message from paired remote owner (1:1 remote chat). Reply with mailbox.send(to: "id:remote-<token>"). Ordinary assistant replies and whiteboard updates are not delivered there.]`
  - **Group room:** `[ws note: group room "<title>" (members: <members>). Sender: <sender>. Reply to the room with mailbox.send(to: "id:remote-<token>"). Ordinary assistant replies and whiteboard updates are not posted to the room. You may choose not to reply — staying silent is completely fine if you have nothing new to add.]`
- **Strict explicit reply + neutral 1:1 turn-end nudge (`(1556)=a`):** Ordinary assistant text and whiteboard updates never route to remote clients. When a hosted/worker session woken by a `1:1 DM` remote mail completes its turn without sending any `mailbox.send` to that `id:remote-<token>`, emit a lightweight neutral status event (`turn_ended_no_reply`) to the remote outbox/observer. For `group` rooms, silence is expected and emits no warning nudge.
- **Session eligibility & manual-poll receipts (`(1559)=a`, `(1561)=a`):**
  - Classify local sessions into `auto-wake` (`hosted-lead`, `companion-brain`, `daemon-worker`, parked workers) and `manual-poll` (`external-cli`), rejecting ineligible/hidden/stopped sessions visibly with typed error codes (`session_not_bound`, `session_stopped`, `session_ineligible`).
  - For `manual-poll` sessions, record `delivered_to_mailbox` on enqueue and emit a `consumed_by_cli` receipt event keyed by `event_id` when the session actually drains that message via `mailbox.recv`.
- **Type 3 SQLite sidecar store (`ai-docs/manuals/performance.md`):** Keep all remote peer registrations, session bindings (`bound | unbound`), inbound `event_id` dedupe ledger, and durable outbound outbox rows in an isolated Type 3 SQLite sidecar database (single held connection, WAL mode, delta writes only). Never perform network I/O inside `wsmailbox` store locks; write outbox rows durably and wake an asynchronous outbound consumer channel after commit, deleting/marking rows sent only on explicit ACK.
- **T0 release compatibility (`ai-docs/manuals/release-compatibility.md`):**
  - Old callers invoking `mailbox.send` with local addresses against the new daemon work unchanged (T0).
  - New remote handles (`id:remote-*`) are only minted/exposed when the daemon advertises `remote_chat: v1` and remote bindings are active; existing `wsmailbox` store/history/inbox/registry/manifest schemas gain zero breaking fields.
  - Because the sidecar store is isolated, rolling back to an older daemon leaves existing local mailbox operation intact and reopening the new daemon recovers pending outbox/dedupe state cleanly from the sidecar.

## Constraints

- Manuals to read and follow before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md` (T0 proof & compatibility test coverage)
  - `ai-docs/manuals/performance.md` (Type 3 SQLite storage, held handle, zero file I/O on read/hot paths, no network I/O under mailbox lock)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, no `time.Sleep` polling)
- Do not modify `ws/mailbox.send` external MCP argument names or break existing `id:<1-36 letters>` and `name@scope` validation tests.
- Remote inbound messages must never trigger slash commands, whiteboard mutations, local file references, or tool/permission approvals directly; they enter strictly as authenticated `ws/mailbox` messages.
- Do not open any new HTTP/WebSocket listeners in this ticket; expose clean Go interfaces (`RemoteIngress`, `OutboxConsumer`, `ReceiptObserver`, `BindingManager`) for `261202-feat-ws-remote-bridge-engine` to wire.

## Phases

### Phase 1: `id:remote-*` mailbox grammar, Type 3 SQLite sidecar (bindings/peers/dedupe/outbox), provenance injection, wake/receipts, and turn-end status nudge

1. **Address grammar & delivery seam (`internal/wsmailbox/` & `internal/mcp/`):**
   - Extend `id:` address validation in `internal/wsmailbox/address.go` to parse and distinguish `id:remote-<token>` (`[a-z0-9]{8,24}`) while preserving all existing local `id:` and `name@scope` rules and rejections.
   - Add a daemon-internal remote sink hook on the common `mailbox.send` delivery seam (covering scalar and fan-out sends) that validates registered `id:remote-<token>` handles, rejects unknown/revoked remote handles with a clear error, records normal sent history, and enqueues into the Type 3 durable outbox outside the mailbox mutex (or atomically commits outbox intent + signals async consumer after lock release).
   - Ensure `mailbox.lookup_peers` and `wsagent/agent_delivery.go` classify `id:remote-*` explicitly as remote owner/room peers (never `relation: peer` lead authority and never requiring a fake session key).

2. **Isolated Type 3 SQLite sidecar (`internal/wsremote/` or `internal/wsremotemail/`):**
   - Schema & store with single held SQLite connection:
     - `remote_bindings(session_reply_id, scope, enabled, updated_at)` (`scope`: `local_only` vs `remote_bound`).
     - `remote_peers(handle, client_id, conv_id, conv_kind, room_title, session_reply_id, created_at, revoked_at)`.
     - `inbound_dedupe(client_id, event_id, session_reply_id, status, created_at)` (unique `(client_id, event_id)` preventing duplicate turn creation across retries/restarts).
     - `outbound_outbox(seq, event_id, client_id, conv_id, handle, kind, payload_json, created_at, acked_at)` (`kind`: `reply | receipt | turn_status | system_notice`).
   - Provide `OutboxConsumer` subscription + `AckOutbox(seq)` API and bounded retention cleanup for acknowledged rows.

3. **Inbound admission, provenance, eligibility, receipts, and turn-end nudge:**
   - Implement `AdmitInbound(ctx, InboundRequest)`: verifies binding & live session eligibility (`auto-wake` vs `manual-poll`), checks `inbound_dedupe` (idempotent return on replay without double-enqueuing), resolves/registers the `(client_id, conv_id, session)` virtual handle, formats the daemon-authored DM or Group provenance note, enqueues into the target's reply-ID queue, signals `wswake.Mailbox`, and records/emits `delivered_to_mailbox`.
   - Hook `mailbox.recv` / `claimMail` so when a `manual-poll` session claims a remote-origin envelope carrying `event_id`, the daemon emits a `consumed_by_cli` receipt into the outbox.
   - Hook hosted/worker turn completion so if a turn triggered by a `1:1 DM` remote envelope ends without any `mailbox.send` targeting that `id:remote-<token>`, the daemon emits a neutral `turn_ended_no_reply` event into the outbox (never emitted for `group` rooms where silence is expected).
   - Route system refusal notices (e.g., session closed/wake refused) for remote handles back into the outbox as `system_notice`.

4. **Verification expectations:**
   - Unit & integration tests (`go test -race ./internal/wsmailbox/... ./internal/wsremote/... ./internal/mcp/...`):
     - `id:remote-<token>` valid/invalid grammar tests (scalar + fan-out + rejection of malformed/unregistered/revoked handles + unchanged local `id:` validation).
     - Duplicate `event_id` replay produces exactly one mailbox enqueue and zero duplicate wakes across store reopen/restart.
     - Provenance verification: `1:1 DM` vs `group` room provenance notes stamped accurately; `agent_delivery` never assigns peer-lead authority to `id:remote-*`.
     - Auto-wake hosted/worker round-trip: inbound admit → `mailbox.send(to: "id:remote-...")` → outbox row persisted across SQLite reopen → deleted/marked only on `AckOutbox`.
     - Turn-end nudge: 1:1 DM turn ending without `mailbox.send` emits `turn_ended_no_reply`; 1:1 DM turn that calls `mailbox.send` emits no nudge; group room turn ending silently emits no nudge.
     - Manual-poll CLI flow: admit emits `delivered_to_mailbox`, explicit `mailbox.recv` emits `consumed_by_cli` for the exact `event_id`.
     - T0 check: existing `internal/wsmailbox` and `internal/mcp` mailbox tests pass without regression when remote bindings are disabled.
   - `GOOS=windows go vet ./...` passes cleanly.
