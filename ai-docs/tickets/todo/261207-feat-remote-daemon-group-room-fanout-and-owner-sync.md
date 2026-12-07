---
title: 원격 데몬 주도 단톡방 fan-out · 소유자(PWA) 동시 열람 동기화
related:
  261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers: optional synergy for attachments in daemon-driven group rooms
---

# Daemon-Driven Group Room Fan-out and Owner (PWA) Visibility Sync

## Background

Today, multi-agent remote group rooms rely entirely on the owner's browser PWA (`frontend/src/remote-chat/broker.ts`) as the active forwarding hub: room membership exists only in browser IndexedDB (`ConversationRecord`), the wire carries member names only as a display string, and agent replies stop propagating whenever the owner closes or suspends the PWA. Meanwhile, the deployed Cloudflare v2 relay (`agents-plugin-tool/deploy/cf-remote-relay/`) already provides authenticated, E2EE-blind, offline-buffered host-to-host mesh queues (`/v1/mesh/ws`, 1,000 entries / 7-day TTL per source host) and per-slot host-to-device queues (1,000 entries / 7-day TTL per device slot), and `internal/wsremote` already verifies account-certified Ed25519 rosters and pairwise X25519 + HKDF-SHA256 + XChaCha20-Poly1305 channels between hosts and paired devices.

This ticket moves group room fan-out authority to participating daemons (`fanout_mode: "daemon"`) so agents across multiple PCs can continue collaborating in a group room while the owner's PWA is closed, while guaranteeing that the owner sees the complete conversation live (across all paired devices) and on reconnect without duplicate forwarding or runaway overnight loops.

## Decisions

1. **Origin-Host Decentralized Fan-out over Central Room Broker (Technical):**
   - Whichever daemon hosts the replying agent (the origin daemon) reads its locally replicated, versioned room manifest and fans out directly: (a) pairwise E2EE mesh `room_event` messages to peer member hosts (or local sibling mailbox delivery on the same host), and (b) pairwise E2EE `room_sync_event` (`display_only: true`) carbon copies to every paired owner device slot registered on that origin daemon.
   - Peer daemons deliver inbound `room_event` messages to their local target session(s) only and **never re-fan-out** inbound peer events.
   - Rejected: Designating a single coordinator/broker host per room creates a single point of failure whenever that PC sleeps or goes offline and requires failover election.

2. **Pairwise E2EE Reuse over New Group-Key Protocol (Technical):**
   - Reuse existing account-certified pairwise E2EE channels (`internal/wsremote/mesh_crypto.go` for host-to-host, `internal/wsremote/crypto.go` for host-to-device). Because Werkschaft group rooms contain a small number of agents and owner devices, pairwise fan-out preserves zero-knowledge blind relay semantics with zero MLS/Sender-Key rotation complexity.
   - Rejected: Shared symmetric room keys or MLS group ratchets add key-distribution, member-revocation rekeying, and recovery complexity disproportionate to typical room sizes (2–6 agents).

3. **Zero Cloudflare v2 Relay Worker Changes (Announced — existing relay architecture):**
   - `agents-plugin-tool/deploy/cf-remote-relay/` already supports `/v1/mesh/ws` offline destination-host DO queues (`src/mesh.js`, `src/mesh-store.js`) and per-slot device queues (`src/worker.js`, `src/store.js`) as an E2EE blind relay. No worker code changes or worker redeploys are needed.

4. **Single Fan-out Authority per Room + Display-Only Owner Carbon Copy (Technical):**
   - Each room carries `fanout_mode: "pwa" | "daemon"` inside its versioned manifest (`conv_id`, `manifest_rev`, `title`, `members[{host_id, session_reply_id, label, muted}]`, `hop_budget`, `paused`).
   - Only paired owner devices (PWA) may author/mutate room manifests and pause/resume controls; hosts replicate `room_manifest` via mesh and echo `room_sync_manifest` to other paired owner devices.
   - In `fanout_mode: "daemon"` rooms, PWA `broker.ts` disables client-side reply forwarding completely and treats `room_sync_event` as strictly display-only (rendered and recorded in `seen_events` by stable `origin_event_id`, never queued into forwarding waves). Because each origin daemon emits `room_sync_event` only for its own local agents' replies (never for peer `room_event`s), multi-device owner views receive exact-once carbon copies with zero amplification.
   - Human messages sent from one owner PWA carry a single stable `event_id` to participating hosts and echo to other paired owner slots (excluding the originating slot) with `event_id` deduplication.

5. **Unattended Offline Runaway Guard (Confirmed Policy `(2540)=a`):**
   - Daemon-driven rooms default to a finite hop budget (**12 hops**, reset to `0` on each human message) combined with an automatic per-room repeat/alternation/rate safety circuit breaker reusing `internal/wsremote/mesh_loop.go` primitives.
   - Rooms may explicitly opt in to Unlimited HOP (`hop_budget: 0`), while keeping the repeat/alternation/rate circuit breaker active so two agents cannot burn API credits indefinitely while the owner is offline.
   - Pressing Stop in PWA dispatches `room_control(pause)` replicated across member hosts to halt outbound peer fan-out immediately (in-flight local replies still CC to owner as `display_only`).
   - Rejected: Defaulting daemon-driven rooms to unlimited hops with only a rate breaker (`(2540)=b`).

6. **Offline Catch-up Scope (Confirmed Policy `(2541)=a`):**
   - Phase 1–2 rely on the existing Cloudflare v2 relay per-slot offline queue (7-day TTL, 1,000 envelopes per slot via `after_seq` / `flush_complete`) plus durable local room event logs on each participating daemon.
   - Long-term paged daemon-to-PWA history backfill (`room_history_pull` for gaps exceeding 7 days or 1,000 messages) is explicitly deferred to a follow-up ticket.
   - Rejected: Bundling `room_history_pull` pagination into the initial implementation (`(2541)=b`).

7. **`mesh_enabled` Opt-in Boundary & Legacy Fallback (Confirmed Policy `(2542)=a`):**
   - Daemon-driven room fan-out requires `mesh_enabled: true` and capability advertisement (`daemon_room_fanout: true`) on every participating host.
   - Any room containing a host with `mesh_enabled: false` or an older daemon/PWA cleanly stays in or falls back to legacy `fanout_mode: "pwa"` with zero breakage.
   - Rejected: Auto-enabling daemon mesh for group rooms across all account-paired hosts without explicit `mesh_enabled: true` opt-in (`(2542)=b`).

8. **Compatibility Tier: T0 (Transparent, Patch-Safe):**
   - **Mesh wire (`internal/wsremote/mesh_wire.go`):** Existing `mail` kind rejects unknown JSON fields, while unknown mesh kinds are safely ignored (`mesh_wire.go:265-301`). Therefore existing `mail` stays untouched; daemon room orchestration uses brand-new additive mesh kinds (`room_manifest`, `room_event`, `room_control`). Old daemons ignore unknown kinds cleanly.
   - **Host-to-device & device-to-host wire (`internal/wsremote/directory.go`, `frontend/src/remote-chat/types.ts`, `adapters.ts`):** Add optional capability flag (`daemon_room_fanout?: boolean` on directory/host metadata) and new additive envelope types (`room_manifest_upsert`, `room_control`, `room_sync_manifest`, `room_sync_event`). Old PWAs ignore unknown envelope types and unknown directory fields, and continue operating in `fanout_mode: "pwa"`.
   - **SQLite stores (`remote-bridge.sqlite`, `remote-mailbox.sqlite`):** Store room manifests, room event logs, and owner carbon-copy outbox rows in isolated additive tables (following the existing additive mesh-table pattern in `bridge_store_mesh.go:16-17`). Old binaries ignore unknown tables and never overwrite them.
   - **PWA IndexedDB (`frontend/src/remote-chat/storage.ts`):** Keep IndexedDB schema version `1`, persisting additive optional room metadata (`fanout_mode`, `manifest_rev`) inside existing conversation records and namespaced auxiliary rows so older PWAs reopen without migration error.

## Constraints

- **Applicable manuals:**
  - `ai-docs/manuals/release-compatibility.md` (T0 verification across old/new daemon and PWA combinations)
  - `ai-docs/manuals/performance.md` (memory-first directory/capability reads, zero per-event file I/O on interactive paths, WAL/batched SQLite writes, bounded local event-log retention)
  - `ai-docs/manuals/testing.md` (event-driven synchronization; zero new `time.Sleep` / `time.After` in Go tests)
  - `ai-docs/manuals/frontend-typescript.md` (TypeScript authoring under `agents-plugin-tool/frontend/src/remote-chat/`; never commit generated `assets/generated/*.mjs` or `site/remote/app.mjs`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-neutral user/agent strings)
- **Hygiene:** Every newly authored or modified source/test file must remain LF-only and strictly `< 40,960 B` (UTF-8 bytes); decompose helpers cleanly instead of letting `broker.ts` or `bridge.go` breach the ceiling.
- **No relay worker edits:** Keep `agents-plugin-tool/deploy/cf-remote-relay/` untouched.
- **Locale completeness:** Any new PWA UI strings must be populated across all 11 supported locales in `frontend/src/remote-chat/ui-strings.ts`.
- **Out of scope (deferred):**
  - Paged daemon-to-PWA history backfill beyond the relay's 7-day / 1,000-message queue (`room_history_pull`).
  - File/image attachments inside room events (tracked separately in `261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers`).

## Prior Art

- Pairwise mesh transport, roster verification, and additive mesh SQLite tables: `internal/wsremote/mesh_engine.go`, `mesh_engine_io.go`, `mesh_crypto.go`, `mesh_wire.go`, `mesh_store.go`, `bridge_store_mesh.go`.
- Loop/alternation circuit breaker: `internal/wsremote/mesh_loop.go`.
- Remote bridge ingress, per-device outbox delivery, and directory publishing: `internal/wsremote/bridge.go`, `ingress.go`, `hooks.go`, `directory.go`.
- PWA room storage, forwarding broker, and IndexedDB v1 namespaced rows: `frontend/src/remote-chat/types.ts`, `storage.ts`, `broker.ts`, `forwarding.ts`, `adapters.ts`.

## Phases

### Phase 1: Daemon Room Manifest Store, Origin-Host Mesh Fan-out, Owner Carbon-Copy, and Loop Safety

Implement the Go daemon-side protocol and durable storage in `internal/wsremote/` (and capability exposure in `internal/wsdashboard/remote_chat_routes.go` as needed):

1. **Additive SQLite Schema (T0):**
   - Add isolated tables for versioned room manifests (`conv_id`, `manifest_rev`, `updated_by_device`, `title`, `fanout_mode`, `members_json`, `hop_budget`, `hop_count`, `paused`, timestamps), durable room event log (bounded retention, keyed by `origin_event_id` for dedup/audit), and multi-device owner carbon-copy outbox rows (keyed per paired `device_slot_id`, distinct from single-client 1:1 reply outbox rows).
2. **Additive Mesh Kinds (`mesh_wire.go`, `mesh_engine*.go`):**
   - Add `room_manifest`, `room_event`, and `room_control` kinds without altering existing `mail` decoding.
   - Enforce `mesh_enabled: true`, active account roster verification, and room membership authorization on both send and receive (reject events from hosts/sessions not present in the verified manifest; resolve stale `manifest_rev` cleanly).
3. **Origin-Host Fan-out & Local Delivery (`bridge.go`, `hooks.go`, `ingress.go`):**
   - Expose `daemon_room_fanout: true` capability in directory/host snapshots when `mesh_enabled: true`.
   - Handle device→host `room_manifest_upsert` and `room_control` (pause/resume/reset-hops), replicating to member hosts via mesh and echoing `room_sync_manifest` to all other paired owner devices.
   - On local lead reply (`mailbox.send`) targeting a `fanout_mode: "daemon"` room:
     - Assign a stable `origin_event_id`, evaluate `paused`, `hop_budget` (default 12; `0` = unlimited), and per-room `mesh_loop` repeat/alternation/rate breaker.
     - Always emit `room_sync_event` (`display_only: true`, including `forwarding_stopped` / `stop_reason` when gated) to **every paired owner device slot** on the origin host (triggering existing Web Push for offline subscribed devices where appropriate).
     - When allowed, fan out `room_event` directly to all other active (non-muted) members (local sibling mailbox delivery for same-host members, encrypted mesh for remote hosts).
   - On inbound `room_event` from a peer host: deduplicate by `origin_event_id`, update room hop/loop state, deliver to the local target session(s) with `[relation: remote-room]` provenance and room metadata, and **never re-fan-out** or emit duplicate owner carbon copies.
   - On inbound human message for a `daemon` room: reset room `hop_count` to `0`, deliver locally, and echo a `display_only` human sync event to other paired owner device slots (excluding sender slot) so multi-device owners see their own sent messages consistently.
4. **Verification:**
   - Unit and integration tests (`go test -race ./internal/wsremote/... ./internal/wsdashboard/...`) covering: manifest replication & revocation, two-daemon + multi-device owner E2EE fan-out while PWA is offline, exact-once delivery & dedup, same-host multi-agent room delivery, 12-hop default cap, unlimited-hop + repeat/alternation circuit breaker, mid-conversation Stop/Resume across hosts, old-daemon unknown-kind ignore (T0), and `GOOS=windows go vet`.

### Phase 2: PWA Manifest Sync, Display-Only `room_sync_event` Rendering, and Mode Controls

Integrate daemon-driven rooms cleanly into `agents-plugin-tool/frontend/src/remote-chat/` while keeping legacy `fanout_mode: "pwa"` rooms intact:

1. **Capability Negotiation & Room Mode Selection (`types.ts`, `storage.ts`, `broker.ts`):**
   - Read host `daemon_room_fanout` capability from directory updates.
   - Allow creating or switching eligible rooms (all member hosts advertise `daemon_room_fanout: true`) into `fanout_mode: "daemon"`; keep/fallback mixed or legacy rooms to `fanout_mode: "pwa"` with clear UI indicator explaining why (`mesh_enabled` required on participating hosts).
   - Keep IndexedDB schema version `1`; persist `fanout_mode` and `manifest_rev` on `ConversationRecord` and preserve them across backup/import.
2. **Manifest & Control Synchronization (`adapters.ts`, `broker.ts`):**
   - Send `room_manifest_upsert` on daemon-room creation, rename, member add/remove/mute, or hop-budget change; send `room_control` on Stop/Resume.
   - Handle inbound `room_sync_manifest` to create or update rooms automatically across all paired owner devices (including rooms created on another owner device), avoiding dropping events for newly synced rooms.
3. **Display-Only Carbon-Copy Ingestion & Offline Reconnect (`broker.ts`, `adapters.ts`, `ui-chat.ts`, `ui-shell.ts`, `ui-strings.ts`):**
   - In `fanout_mode: "daemon"` rooms, disable client-side `broker.ts` reply forwarding waves and pending-flush replay prompts for `room_sync_event` messages; ingest them directly as display-only messages deduplicated by `origin_event_id`, ordered cleanly by timestamp/causal metadata, with sender attribution and optional "forwarding paused / hop limit reached" status badge.
   - When PWA reconnects after being closed, `after_seq` replay restores all missed `room_sync_manifest` and `room_sync_event` entries seamlessly with zero double-forwarding.
   - Add concise localized UI badges/toggles/explanations across all 11 locales in `ui-strings.ts`.
4. **Verification:**
   - Frontend unit/DOM tests (`npm test`, `npm run typecheck`, `npm run build -- --target=site`) covering: daemon-mode vs legacy PWA-mode routing, zero double-forwarding when PWA is online, full offline catch-up via `room_sync_manifest` + `room_sync_event`, multi-device human-message echo dedup, Stop/Resume & hop-limit badge display, legacy fallback when a host lacks `daemon_room_fanout`, IndexedDB v1 backup/import, 11/11 locale completeness, LF-only, and `< 40,960 B` per file.
