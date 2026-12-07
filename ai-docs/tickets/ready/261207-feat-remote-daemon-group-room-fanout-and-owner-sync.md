---
title: 원격 데몬 주도 단톡방 fan-out · 소유자(PWA) 동시 열람 동기화
related:
  261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers: optional synergy for attachments in daemon-driven group rooms
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: b2615652233d98ce
sage-review-design-reviewed: b2615652233d98ce
---

# Daemon-Driven Group Room Fan-out and Owner (PWA) Visibility Sync

## Background

Today, multi-agent remote group rooms rely entirely on the owner's browser PWA (`frontend/src/remote-chat/broker.ts`) as the active forwarding hub: room membership exists only in browser IndexedDB (`ConversationRecord`), the wire carries member names only as a display string, and agent replies stop propagating whenever the owner closes or suspends the PWA. Meanwhile, the Cloudflare v2 relay source (`agents-plugin-tool/deploy/cf-remote-relay/`) already provides authenticated, E2EE-blind, offline-buffered host-to-host mesh queues (`/v1/mesh/ws`, 1,000 entries / 7-day TTL per source host) and per-slot host-to-device queues (1,000 entries / 7-day TTL per device slot), and `internal/wsremote` already verifies account-certified Ed25519 rosters and pairwise X25519 + HKDF-SHA256 + XChaCha20-Poly1305 channels between hosts and paired devices.

This ticket moves group room fan-out authority to participating daemons (`fanout_mode: "daemon"`) so agents across multiple PCs can continue collaborating in a group room while the owner's PWA is closed, while guaranteeing that the owner sees the conversation live on every capability-advertising account device (Decisions 9-10) and on reconnect within the relay's offline retention (Decision 12), without duplicate forwarding or runaway overnight loops.

## Decisions

1. **Origin-Host Decentralized Fan-out over Central Room Broker (Technical):**
   - Whichever daemon hosts the replying agent (the origin daemon) reads its locally replicated, versioned room manifest and fans out directly: (a) pairwise E2EE mesh `room_event` messages to peer member hosts (or local sibling mailbox delivery on the same host), and (b) pairwise E2EE `room_sync_event` (`display_only: true`) carbon copies to every eligible owner device slot (Decisions 9-10) registered on that origin daemon.
   - Peer daemons deliver inbound `room_event` messages to their local target session(s) only and **never re-fan-out** inbound peer events.
   - Rejected: Designating a single coordinator/broker host per room creates a single point of failure whenever that PC sleeps or goes offline and requires failover election.

2. **Pairwise E2EE Reuse over New Group-Key Protocol (Technical):**
   - Reuse existing account-certified pairwise E2EE channels (`internal/wsremote/mesh_crypto.go` for host-to-host, `internal/wsremote/crypto.go` for host-to-device). Because Werkschaft group rooms contain a small number of agents and owner devices, pairwise fan-out preserves zero-knowledge blind relay semantics with zero MLS/Sender-Key rotation complexity.
   - Rejected: Shared symmetric room keys or MLS group ratchets add key-distribution, member-revocation rekeying, and recovery complexity disproportionate to the expected small room sizes (a design assumption of roughly 2–6 agents, not measured usage).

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
   - **Room-wide hop accounting (auto-confirmed technical `(2556)`):** every `room_event` carries an integer `hop`. The origin emits `hop = room hop_count + 1` and skips peer fan-out (owner copy still sent, `stop_reason: hop_limit`) when that exceeds a non-zero `hop_budget`. A receiver sets its room `hop_count = max(local hop_count, received hop)`, so the budget bounds the room as a whole rather than 12 per host. A human message carries its `event_id` to every participating host, and each host resets `hop_count` to `0` on it and records that `event_id` as the room's `reset_event_id`. Every `room_event` also carries the origin's current `reset_event_id`; a receiver applies the max-merge only when it matches its own, so an event sent before a human reset but delivered after it (for example from the relay offline queue) is still delivered but cannot raise the post-reset count. Concurrent replies on different hosts may each spend the same hop number; the budget is approximate by that margin. Over: independent per-host counters - a room could run 12 x N hops; and counting forwarding waves as `broker.ts` does - daemons have no shared wave boundary.
   - Rejected: Defaulting daemon-driven rooms to unlimited hops with only a rate breaker (`(2540)=b`).

6. **Offline Catch-up Scope (Confirmed Policy `(2541)=a`):**
   - Phase 1–2 rely on the existing Cloudflare v2 relay per-slot offline queue (7-day TTL, 1,000 envelopes per slot via `after_seq` / `flush_complete`) plus durable local room event logs on each participating daemon.
   - Long-term paged daemon-to-PWA history backfill (`room_history_pull` for gaps exceeding 7 days or 1,000 messages) is explicitly deferred to a follow-up ticket.
   - Rejected: Bundling `room_history_pull` pagination into the initial implementation (`(2541)=b`).

7. **`mesh_enabled` Opt-in Boundary & Legacy Fallback (Confirmed Policy `(2542)=a`):**
   - Daemon-driven room fan-out requires `mesh_enabled: true` and capability advertisement (`daemon_room_fanout: true`) on every participating host.
   - Any room containing a host with `mesh_enabled: false` or an older daemon (no `daemon_room_fanout`) cleanly stays in or falls back to legacy `fanout_mode: "pwa"` with zero breakage.
   - **Eligibility depends only on member-host capabilities (confirmed policy `(2555)=a`):** an older owner PWA (no `room_sync` in `device_capabilities`) never downgrades a daemon-mode room. It is excluded from `room_sync_*` traffic (Decision 9) and does not show daemon rooms until it updates, while every updated owner device keeps working.
   - Rejected: letting any owner device without `room_sync` keep or return rooms to PWA mode (`(2555)=b`). Daemons cannot author manifest changes (Decision 4) and recognize an old device only by its silence, so one stale device would stop unattended forwarding indefinitely and bring back multi-device PWA-hub double forwarding.
   - Rejected: Auto-enabling daemon mesh for group rooms across all account-paired hosts without explicit `mesh_enabled: true` opt-in (`(2542)=b`).

8. **Compatibility Tier: T0 (Transparent, Patch-Safe):**
   - **Mesh wire (`internal/wsremote/mesh_wire.go`):** Existing `mail` kind rejects unknown JSON fields, while unknown mesh kinds are safely ignored (`mesh_wire.go:265-301`). Therefore existing `mail` stays untouched; daemon room orchestration uses brand-new additive mesh kinds (`room_manifest`, `room_event`, `room_control`). Old daemons ignore unknown kinds cleanly.
   - **Host-to-device & device-to-host wire (`internal/wsremote/directory.go`, `frontend/src/remote-chat/types.ts`, `adapters.ts`):** Add optional capability flag (`daemon_room_fanout?: boolean` on directory/host metadata) and new additive envelope types (`room_manifest_upsert`, `room_control`, `room_sync_manifest`, `room_sync_event`). Current PWAs accept additional directory fields but reject unknown host envelope types in `hostEnvelope` before emit, cursor persistence, and ACK (`agents-plugin-tool/frontend/src/remote-chat/adapters.ts` `hostTypes` / `hostEnvelope`), so the socket fails and the same envelope replays on reconnect. New host-to-device envelope types are therefore sent only to slots that advertised support (Decision 9). The daemon's device-to-host `admitRemote` switch acks unknown envelope types without action (`agents-plugin-tool/internal/wsremote/bridge.go` `admitRemote` `default:` branch), so new device-to-host types are safe toward old daemons.
   - **SQLite stores (`remote-bridge.sqlite`, `remote-mailbox.sqlite`):** Store room manifests, room event logs, and owner carbon-copy outbox rows in isolated additive tables (following the existing additive mesh-table pattern in `bridge_store_mesh.go:16-17`). Old binaries ignore unknown tables and never overwrite them.
   - **PWA IndexedDB (`frontend/src/remote-chat/storage.ts`):** Keep IndexedDB schema version `1`, persisting additive optional room metadata (`fanout_mode`, `manifest_rev`) as optional fields inside existing conversation records (no new object store; `storage.ts` has no dedicated namespaced-row mechanism today) so older PWAs reopen without migration error.

9. **Per-Slot Device Capability Advertisement Gates New Host-to-Device Envelopes (Technical, auto-confirmed `(2546)`):**
   - On every relay connect, a new PWA sends an additive device-to-host `device_capabilities` envelope (`{v: 1, type: "device_capabilities", features: string[]}`); this ticket contributes the `room_sync` feature. The daemon keeps the latest feature set per device slot in memory, persists it in the additive `remote_device_capabilities(slot_id PRIMARY KEY, features_json, updated_at)` table in `remote-bridge.sqlite` behind `BridgeStore` accessors (shared storage location, auto-confirmed technical `(2565)`), and emits `room_sync_manifest` / `room_sync_event` only to slots whose set contains `room_sync`. Slots that never advertised (old PWAs) receive no room-sync envelopes and no legacy `reply` envelopes for daemon-mode room traffic, so they neither wedge on unknown types nor re-forward replies.
   - The mechanism is shared with `261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers` (its approval envelopes need the same gate): whichever ticket lands first introduces the envelope and per-slot store; the other only adds its feature string.
   - **Disclosed T0 residual (auto-confirmed technical `(2558)`):** a device that advertised `room_sync` and then falls back to a cached pre-feature PWA build keeps its stale feature set. Room-sync envelopes already queued for that slot make the old build fail and replay on reconnect until the device reloads the current PWA. `ai-docs/manuals/release-compatibility.md` treats downgrade windows as disclosed residuals; record this one in the ticket's compatibility evidence rather than adding a version epoch.
   - Over: down-converting room-sync traffic into legacy `reply` envelopes for old PWAs - an old PWA treats a `reply` as forwardable and would double-forward in a daemon room; and inferring support from a PWA build/version string - no such field exists on the wire today.

10. **Owner Device Scope = Account-Certified Device Slots (Announced, auto-confirmed `(2547)`):**
   - Manifest authorship, `room_control`, carbon copies, and human-message echoes cover only device slots holding a valid account certificate; host-scoped (guest or cross-account single-host) pairing slots are not owner devices and never receive daemon-room traffic.
   - Citation: `261206-feat-account-shared-relay-mobile-approver-and-agent-mesh` (`.done/`) gives every account device a slot grant from each account host without extra pairing, and `fanout_mode: "daemon"` already requires every member host to be on the account mesh (Decision 7). An account device is therefore paired with every origin host, and pairwise E2EE (Decision 2) reaches it from each origin directly. The alternative, having peer daemons re-CC replies to devices not paired with the origin, contradicts Decision 1's no-re-fan-out rule and its exactly-once carbon-copy guarantee.

11. **Manifest Concurrent-Revision Resolution: Deterministic Last-Writer-Wins (Technical, auto-confirmed `(2548)`):**
   - An authoring device sets `manifest_rev` to one more than the highest revision it has seen and stamps `updated_by_device` (slot id). Every replica (host and device) totally orders candidate manifests by `(manifest_rev, updated_by_device)` (lexicographic tie-break) and keeps the greatest. A host that receives a lower-or-equal candidate drops it and echoes its current manifest as `room_sync_manifest` to the authoring slot, so all replicas converge without coordination.
   - Over: compare-and-set against a base revision - CAS needs a single authoritative replica, which Decision 1 rejects (no per-room coordinator).

12. **Reconnect Catch-up Is Bounded by Relay Retention, with an Explicit Gap Marker (Announced, auto-confirmed `(2549)`):**
   - A reconnecting PWA restores missed `room_sync_manifest` / `room_sync_event` entries through `after_seq` replay only within the relay per-slot queue (7 days / 1,000 envelopes). When the adapter emits `gap_detected`, each affected daemon-mode room renders a localized "earlier messages unavailable on this device" marker instead of claiming completeness.
   - Citation: Decision 6 / confirmed policy `(2541)=a` defers paged history backfill (`room_history_pull`).

13. **Peer Host Capability via Additive Mesh `host_capabilities` (Technical, auto-confirmed `(2557)`):**
   - Hosts learn each other's features from a new additive mesh kind `host_capabilities` (`features: string[]`; this ticket contributes `daemon_room_fanout`, present only while `mesh_enabled: true`). A new daemon sends it to each peer immediately before every `directory_snapshot` (`MeshEngine.sendSnapshot` in `agents-plugin-tool/internal/wsremote/mesh_engine_io.go`). A receiver that gets a peer's `directory_snapshot` with no `host_capabilities` since that peer's previous snapshot clears the peer's features, which covers a peer that was downgraded or restarted on an old binary. Peer features persist in the additive `mesh_peer_capabilities(host_id PRIMARY KEY, features_json, updated_at)` table in `remote-bridge.sqlite` (`(2565)`).
   - Before fanning out, the origin skips any member host that lacks `daemon_room_fanout` and records `stop_reason: peer_unsupported` (naming the host label) in the owner `room_sync_event`, so the owner sees the gap instead of events disappearing.
   - The kind is shared with `261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers` (feature `attachments`): whichever ticket lands first introduces the kind, its table, and the snapshot pairing; the other adds its feature string.
   - Over: a capability field on mesh `directory_snapshot` entries - `DecodeMeshPayload` decodes recognized kinds with `DisallowUnknownFields`, so every old peer would reject the snapshot.

14. **Lead Reply Routing into a Daemon Room (Technical, auto-confirmed `(2559)`):**
   - Delivering an inbound `room_event` or daemon-room human message to a local session issues the usual remote reply handle (`id:remote-<hex>`, `agents-plugin-tool/internal/wsremote/ingress.go`) bound to the room's `conv_id`. A `mailbox.send` to a handle whose `conv_id` resolves to a `fanout_mode: "daemon"` manifest becomes origin fan-out (Phase 1 step 3), not a `reply` to one device. A handle whose `conv_id` has no daemon manifest keeps today's 1:1 reply path.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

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
  - File/image attachments inside room events (tracked separately in `261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers`, its Decisions 9-10 / `(2553)`, `(2564)`). This ticket always ships a guard: until the group-room attachment integration lands (that ticket's Phase 2 room path, or its deferred follow-up), a daemon-room send that carries `<ws:attach>` toward a remote-host member fails with a structured error rather than forwarding a sender-local path (auto-confirmed technical `(2563)`). The integration that lands later removes the guard.

## Prior Art

- Pairwise mesh transport, roster verification, and additive mesh SQLite tables: `internal/wsremote/mesh_engine.go`, `mesh_engine_io.go`, `mesh_crypto.go`, `mesh_wire.go`, `mesh_store.go`, `bridge_store_mesh.go`.
- Loop/alternation circuit breaker: `internal/wsremote/mesh_loop.go`.
- Remote bridge ingress, per-device outbox delivery, and directory publishing: `internal/wsremote/bridge.go`, `ingress.go`, `hooks.go`, `directory.go`.
- PWA room storage and forwarding broker use IndexedDB v1 stores (agents-plugin-tool/frontend/src/remote-chat/storage.ts); forwarding is implemented in `agents-plugin-tool/frontend/src/remote-chat/broker.ts`, alongside `types.ts`, `storage.ts`, and `adapters.ts`; no `forwarding.ts` exists (search: rg --files agents-plugin-tool/frontend/src/remote-chat -g forwarding.ts).

## Prior Decisions

- bf342df7a (2026-12-06, commit): "Unknown payload kinds return MeshIgnore; recognized kinds reject invalid metadata, missing/null members, duplicates, unknown members" — bearing: constrains
- de82bd01b (2026-12-06, commit): "Keep user_version at 1 and preserve every legacy table." — bearing: constrains
- 1c2fe3726 (2026-12-03, commit): "Commit messages, room state and replay markers together before transport ACK; serialize decrypt/persistence across reconnects." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsremote/, agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go, agents-plugin-tool/frontend/src/remote-chat/ |
| scope.surface | cross-module | Daemon, dashboard capability snapshots, and PWA share new room wire contracts. |
| scope.new_public_symbol | yes | New externally exchanged room_manifest, room_event, room_control, room_sync_manifest and room_sync_event envelope kinds. |
| scope.new_type_contract | yes | Versioned manifest member identities, fanout_mode, manifest_rev, and display_only event contracts. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsremote/mesh_wire_test.go, mesh_engine_test.go; agents-plugin-tool/frontend/src/remote-chat/broker.test.ts, storage.test.ts, adapters.test.ts |
| complexity.reuse_points | confirmed | Read mesh_crypto.go, crypto.go, mesh_loop.go, bridge_store_mesh.go, broker.ts and storage.ts under agents-plugin-tool/. |
| complexity.side_effect_risk | high | Autonomous cross-host mailbox delivery and durable outboxes can amplify messages and persist incorrect membership. |
| risk.correctness | high | Distributed revision ordering, deduplication, hop accounting and pause propagation must survive reconnect and crashes. |
| risk.fit | moderate | Reuses pairwise transport and additive stores but introduces room authority across daemon and PWA boundaries. |
| risk.test | high | Requires multi-host, multi-device, restart, offline replay, race and mixed-version verification. |
| risk.security_or_contract | high | Authenticated manifest authorship, membership revocation and old-PWA unknown-envelope rejection affect delivery safety and T0 claims. |

## Phases

### Phase 1: Daemon Room Manifest Store, Origin-Host Mesh Fan-out, Owner Carbon-Copy, and Loop Safety

Implement the Go daemon-side protocol and durable storage in `internal/wsremote/` (and capability exposure in `internal/wsdashboard/remote_chat_routes.go` as needed):

1. **Additive SQLite Schema (T0):**
   - Add isolated tables for versioned room manifests (`conv_id`, `manifest_rev`, `updated_by_device`, `title`, `fanout_mode`, `members_json`, `hop_budget`, `hop_count`, `paused`, timestamps), durable room event log (bounded retention, keyed by `origin_event_id` for dedup/audit), and multi-device owner carbon-copy outbox rows (keyed per paired `device_slot_id`, distinct from single-client 1:1 reply outbox rows).
2. **Additive Mesh Kinds (`mesh_wire.go`, `mesh_engine*.go`):**
   - Add `room_manifest`, `room_event`, and `room_control` kinds without altering existing `mail` decoding.
   - Enforce `mesh_enabled: true`, active account roster verification, and room membership authorization on both send and receive (reject events from hosts/sessions not present in the verified manifest; resolve stale `manifest_rev` cleanly).
3. **Origin-Host Fan-out & Local Delivery (`bridge.go`, `hooks.go`, `ingress.go`):**
   - Expose `daemon_room_fanout: true` capability in host→device directory/host snapshots when `mesh_enabled: true`, and to peers through mesh `host_capabilities` (Decision 13; introduce the kind and `mesh_peer_capabilities` unless the attachments ticket already did).
   - Handle device→host `device_capabilities` (Decision 9) in `admitRemote`: keep the per-slot feature set in memory, persist it additively, and use it as the sole gate for emitting new host→device envelope types (unless `261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers` already introduced the mechanism, in which case add the `room_sync` feature only).
   - Handle device→host `room_manifest_upsert` and `room_control` (pause/resume/reset-hops) from account-certified slots only (Decision 10), resolving concurrent revisions by Decision 11 last-writer-wins, replicating to member hosts via mesh, and echoing `room_sync_manifest` to all other eligible owner device slots.
   - On local lead reply (`mailbox.send`) targeting a `fanout_mode: "daemon"` room:
     - Reject with a structured error a send carrying `<ws:attach>` toward a remote-host member (Constraints, out of scope; `(2563)`).
     - Resolve the room from the reply handle's `conv_id` (Decision 14).
     - Assign a stable `origin_event_id`, evaluate `paused`, `hop_budget` (default 12; `0` = unlimited) using the room-wide `hop` rule (Decision 5, `(2556)`), the per-room `mesh_loop` repeat/alternation/rate breaker, and each member host's `daemon_room_fanout` capability (Decision 13).
     - Always emit `room_sync_event` (`display_only: true`, including `forwarding_stopped` / `stop_reason` when gated) to **every eligible owner device slot** (account-certified and advertising `room_sync`; Decisions 9-10) on the origin host (triggering existing Web Push for offline subscribed devices where appropriate).
     - When allowed, fan out `room_event` directly to all other active (non-muted) members (local sibling mailbox delivery for same-host members, encrypted mesh for remote hosts).
   - On inbound `room_event` from a peer host: deduplicate by `origin_event_id`, update room hop/loop state (`hop_count = max(local, received hop)` when the event's `reset_event_id` matches the local one), deliver to the local target session(s) with `[relation: remote-room]` provenance and room metadata, and **never re-fan-out** or emit duplicate owner carbon copies.
   - On inbound human message for a `daemon` room: reset room `hop_count` to `0`, deliver locally, and echo a `display_only` human sync event to other eligible owner device slots (excluding sender slot) so multi-device owners see their own sent messages consistently.
4. **Verification:**
   - Unit and integration tests (`go test -race ./internal/wsremote/... ./internal/wsdashboard/...`) covering: manifest replication & revocation, concurrent manifest upserts from two devices converging by `(manifest_rev, updated_by_device)` on every replica, no room-sync envelope (and no legacy `reply` for daemon-room traffic) emitted to a slot that never sent `device_capabilities`, host-scoped (non-account) slots excluded from carbon copies and manifest authorship, old daemon acking an unknown `device_capabilities` envelope without effect, room-wide hop budget across three hosts (receiver max-merge; human message resets every host; a pre-reset event delivered after the reset does not raise the count), peer whose snapshot arrives without `host_capabilities` losing `daemon_room_fanout` and being skipped with `stop_reason: peer_unsupported`, reply-handle routing by `conv_id` to fan-out vs 1:1 reply, `<ws:attach>` toward a remote member rejected, two-daemon + multi-device owner E2EE fan-out while PWA is offline, exact-once delivery & dedup, same-host multi-agent room delivery, 12-hop default cap, unlimited-hop + repeat/alternation circuit breaker, mid-conversation Stop/Resume across hosts, old-daemon unknown-kind ignore (T0), and `GOOS=windows go vet`.

### Phase 2: PWA Manifest Sync, Display-Only `room_sync_event` Rendering, and Mode Controls

Integrate daemon-driven rooms cleanly into `agents-plugin-tool/frontend/src/remote-chat/` while keeping legacy `fanout_mode: "pwa"` rooms intact:

1. **Capability Negotiation & Room Mode Selection (`types.ts`, `storage.ts`, `broker.ts`, `adapters.ts`):**
   - Send `device_capabilities` with the `room_sync` feature on every relay connect (Decision 9), and accept `room_sync_manifest` / `room_sync_event` in `hostTypes` / `hostEnvelope`.
   - Read host `daemon_room_fanout` capability from directory updates.
   - Allow creating or switching eligible rooms (all member hosts advertise `daemon_room_fanout: true`) into `fanout_mode: "daemon"`; keep/fallback mixed or legacy rooms to `fanout_mode: "pwa"` with clear UI indicator explaining why (`mesh_enabled` required on participating hosts). Eligibility ignores the owner's other devices (`(2555)=a`).
   - Keep IndexedDB schema version `1`; persist `fanout_mode` and `manifest_rev` on `ConversationRecord` and preserve them across backup/import.
2. **Manifest & Control Synchronization (`adapters.ts`, `broker.ts`):**
   - Send `room_manifest_upsert` on daemon-room creation, rename, member add/remove/mute, or hop-budget change; send `room_control` on Stop/Resume.
   - Author manifests with `manifest_rev` = highest seen + 1 and `updated_by_device`, and apply inbound `room_sync_manifest` by Decision 11 ordering (keep the greatest `(manifest_rev, updated_by_device)`).
   - Handle inbound `room_sync_manifest` to create or update rooms automatically across all eligible owner devices (including rooms created on another owner device), avoiding dropping events for newly synced rooms.
3. **Display-Only Carbon-Copy Ingestion & Offline Reconnect (`broker.ts`, `adapters.ts`, `ui-chat.ts`, `ui-shell.ts`, `ui-strings.ts`):**
   - In `fanout_mode: "daemon"` rooms, disable client-side `broker.ts` reply forwarding waves and pending-flush replay prompts for `room_sync_event` messages; ingest them directly as display-only messages deduplicated by `origin_event_id`, ordered cleanly by timestamp/causal metadata, with sender attribution and optional "forwarding paused / hop limit reached" status badge.
   - When PWA reconnects after being closed, `after_seq` replay restores missed `room_sync_manifest` and `room_sync_event` entries within relay retention with zero double-forwarding; on `gap_detected`, render the Decision 12 gap marker in each affected daemon-mode room.
   - Add concise localized UI badges/toggles/explanations across all 11 locales in `ui-strings.ts`.
4. **Verification:**
   - Frontend unit/DOM tests (`npm test`, `npm run typecheck`, `npm run build -- --target=site`) covering: daemon-mode vs legacy PWA-mode routing, zero double-forwarding when PWA is online, offline catch-up via `room_sync_manifest` + `room_sync_event` within the replay window, gap marker on `gap_detected`, `device_capabilities` sent on each connect, concurrent-manifest convergence, multi-device human-message echo dedup, Stop/Resume & hop-limit badge display, legacy fallback when a host lacks `daemon_room_fanout`, a daemon-mode room staying daemon-mode while an older owner device is connected, IndexedDB v1 backup/import, 11/11 locale completeness, LF-only, and `< 40,960 B` per file.
