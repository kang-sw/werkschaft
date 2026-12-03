---
title: "원격 채팅 블라인드 E2E 릴레이 (ws-remote-relay/v1 · Cloudflare Workers DO · Go 바이너리)"
parent: 261201-epic-ws-companion-remote
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0a9dc578eee2a618
sage-review-completeness-reviewed: 0a9dc578eee2a618
completed: 2026-12-02
---

# Blind E2E Relay (ws-remote-relay/v1 — Cloudflare Workers DO & Self-Hosted Go Binary)

## Background

Companion Remote Chat (`261201-epic-ws-companion-remote`) requires an always-available blind rendezvous and offline ciphertext queue between a user's PC daemon (`ws-mcp`, outbound-only behind NAT) and their paired Mobile PWA / remote Desktop Drawers without exposing plaintext, session labels, or room metadata to the relay.

Phase 1 ships one canonical `ws-remote-relay/v1` wire protocol implemented in two interchangeable runtimes:
1. A `$0`-free-tier **Cloudflare Workers + SQLite Durable Objects (WebSocket Hibernation)** one-click Deploy-to-Cloudflare (and `wrangler deploy`) template (`*.workers.dev`, no credit card or custom domain required).
2. A **self-hosted Go relay package and CLI binary** inside `agents-plugin-tool/` speaking the exact same `ws-remote-relay/v1` wire contract, enabling zero-cloud self-hosting and deterministic zero-network Go integration tests for downstream bridge tickets (`261202-feat-ws-remote-bridge-engine`).

## Decisions

- **Canonical `ws-remote-relay/v1` blind wire protocol (owner decision `(1551)=a`):** Both the Cloudflare Workers DO template and the Go relay implement identical HTTP + WebSocket endpoints, JSON text frame schemas, auth tokens, sequence cursors, ACK pruning, and slot revocation semantics, verified against a single shared JSON protocol-vector file.
  - Rejected: Cloudflare Quick/Named Tunnels (unstable URL on restart or custom-domain requirement, no offline queue); Matrix homeserver pilot (`261118` `(1549)`); GCP Cloud Run (continuous WS CPU billing + 60m hard timeout + OAuth CASA wall); Firebase Spark OAuth auto-provisioning (verification/100-user cap).
- **Multi-host tenancy via `/v1/hosts/{hostId}/...`:** One deployed relay (configured with a single `HOST_TOKEN` secret) namespaces every host route by opaque `hostId` (`[a-z0-9_-]{8,64}`), mapping 1:1 to `env.RELAY_DO.idFromName(hostId)` in Cloudflare Workers and per-`host_id` partitions in the Go relay. Multiple PCs (`m PC : n Session`) can safely share one Worker deployment without colliding or kicking each other off `/ws/host`.
  - Rejected: single-tenant global DO singleton (second PC kicks off the first PC's host WebSocket).
- **Zero-knowledge JSON text wire encoding & `envelope_id` dedupe:**
  - All WebSocket control and data frames are **JSON text frames**, with one explicit exception: the literal `"ping"` / `"pong"` heartbeat text frames (client cadence `<= 30s`) used by Cloudflare Workers `setWebSocketAutoResponse` and matched identically by the Go relay. Ciphertext payloads travel in `ciphertext` as **unpadded `base64url`** strings (max decoded ciphertext `64 KiB`, max encoded JSON frame `96 KiB`). No plaintext text, session names, room titles, member lists, or VAPID secrets ever touch the relay.
  - `envelope_id` is **sender-supplied** (`[A-Za-z0-9_-]{1,64}`, e.g. ULID/UUID). The relay enforces idempotent deduplication per `(direction, slot_id, envelope_id)` against currently retained (unpruned) envelopes: retrying an already-stored `envelope_id` returns the existing `seq` in `{"type":"accepted",...}` without duplicating storage or delivery. Note: this relay-side dedupe window ends once an envelope is pruned by `ack` (end-to-end dedupe after pruning is enforced by daemon `inbound_dedupe` and client `event_id` dedupe).
  - Rejected: mixed binary + text WebSocket frames (adds framing complexity across browsers and DO Hibernation without benefit under 64 KiB text envelopes); relay-generated `envelope_id` (cannot deduplicate sender retries after disconnect before `accepted`).
- **Browser-compatible WebSocket authentication:**
  - Device WebSockets (`/v1/hosts/{hostId}/ws/device?slot={slotId}&after_seq={N}`) carry credentials in `Sec-WebSocket-Protocol`: client sends `["ws-remote-relay.v1", "ws-auth.<base64url(slotToken)>"]`. The relay validates `sha256(slotToken)` against the active slot before completing upgrade (returning HTTP `401 Unauthorized` on missing, invalid, or revoked credentials) and echoes ONLY `"ws-remote-relay.v1"` in the response `Sec-WebSocket-Protocol` header.
  - Host WebSockets (`/v1/hosts/{hostId}/ws/host?after_seq={N}`) accept EITHER `Authorization: Bearer <HOST_TOKEN>` OR the same `Sec-WebSocket-Protocol: ws-remote-relay.v1, ws-auth.<base64url(HOST_TOKEN)>` carrier.
  - Rejected: token in URL query string (leaks secrets to proxy/access logs); browser `Authorization` header (unsupported by standard browser `WebSocket` API).
- **Pollable one-time pairing handshake with encrypted slot-token delivery (owner decision `(1555)=c`):**
  1. `POST /v1/hosts/{hostId}/pair/create` (`Authorization: Bearer <HOST_TOKEN>`) → creates a single-use `pairing_code` (5-minute TTL, `status: "pending"`) and returns `{"pairing_code","expires_at"}`.
  2. `POST /v1/hosts/{hostId}/pair/redeem` (unauthenticated; body `{"pairing_code","client_blob"}`) → validates unexpired/unused code, immediately marks it `redeemed` (single-use; replay returns `409 Conflict`, expired returns `410 Gone`), stores `client_blob`, pushes `{"type":"pair_redeemed","pairing_code","client_blob"}` to the Host WS if online (and queues it for `GET /v1/hosts/{hostId}/pair/pending` so reconnecting/offline hosts recover it within the 5-minute window), and returns `202 Accepted` with `{"status":"pending","redeem_ticket"}`.
  3. `POST /v1/hosts/{hostId}/pair/approve` (`Authorization: Bearer <HOST_TOKEN>`; body `{"pairing_code","slot_id","slot_token_hash","host_reply_blob"}`) or `POST /v1/hosts/{hostId}/pair/reject` (`{"pairing_code"}`) → registers the active device slot `(slot_id, slot_token_hash)` (relay stores only SHA-256 hash; plaintext `slot_token` is encrypted by the host inside `host_reply_blob` to the device public key and never appears in relay plaintext) and marks the pairing record `approved` (or `rejected`).
  4. `GET /v1/hosts/{hostId}/pair/status?code={pairing_code}` (`Authorization: Bearer <redeem_ticket>`) → returns `{"status":"pending"}`, `{"status":"rejected"}`, or `{"status":"approved","slot_id","host_reply_blob"}` once (consuming and deleting the temporary pairing record on terminal fetch).
  5. `GET /v1/hosts/{hostId}/slots` and `DELETE /v1/hosts/{hostId}/slots/{slotId}` (`Authorization: Bearer <HOST_TOKEN>`) → lists active slots or immediately revokes `slotId` (closes open device WS with close code `4001`, purges all queued envelopes for that slot, and rejects future auth with `401`).
  - Rejected: long-held synchronous `/pair/redeem` HTTP connection (fragile under Cloudflare Workers Hibernation timeouts and brief host disconnects); returning plaintext `slot_token` on `/pair/status`.
- **Dual monotonic `seq` spaces, host multiplexing, `accepted` receipts & per-frame errors:**
  - **Device → Host (`host_seq`):** One global monotonic `host_seq` per `hostId` across all paired devices. Host connects to `/v1/hosts/{hostId}/ws/host?after_seq={N}`, receives all unacked device→host envelopes (`{"type":"envelope","slot_id","envelope_id","seq","ciphertext","created_at"}`) with `seq > N` in ascending order, receives `{"type":"flush_complete","head_seq"}` (preceded by `{"type":"gap_detected","earliest_seq"}` if `N > 0` and `N < earliest_seq - 1`), and sends `{"type":"ack","up_to_seq"}` to prune device→host envelopes `<= up_to_seq`.
  - **Host → Device (`device_seq`):** One monotonic `device_seq` per `(hostId, slotId)`. Host sends `{"type":"send","slot_id","envelope_id","ciphertext"}` → relay validates `slot_id`, payload size, rate limit, and `(host_to_device, slot_id, envelope_id)` dedupe, stores durably, replies to Host WS with `{"type":"accepted","slot_id","envelope_id","seq"}` (giving downstream `261202-feat-ws-remote-bridge-engine` the durable trigger for `AckOutbox`), and forwards `{"type":"envelope","envelope_id","seq","ciphertext","created_at"}` to the connected device WS.
  - **Device send:** Device sends `{"type":"send","envelope_id","ciphertext"}` → relay validates size, rate limit, and `(device_to_host, slot_id, envelope_id)` dedupe, stores in host inbox with `host_seq`, replies `{"type":"accepted","envelope_id","seq"}`, and forwards to Host WS. Device sends `{"type":"ack","up_to_seq"}` to prune host→device envelopes `<= up_to_seq` for that slot.
  - **Per-frame errors (non-fatal to Host WS):** Oversized ciphertext (`payload_too_large`), unknown/revoked `slot_id` (`unknown_slot`), or rate limit exceeded (`rate_limited`) returns `{"type":"error","slot_id?","envelope_id?","code"}` without closing the shared Host WebSocket. (Only hard wire-frame abuse > `96 KiB` closes the socket with `1009`.)
  - **Bounded retention:** Max `1,000` envelopes and `7 days` TTL per queue (`host_inbox` per host, `device_inbox` per slot); oldest pruned on cap/expiry.
- **Presence & Hibernation liveness (owner decision `(1552)=a`):**
  - Relay notifies Host WS with `{"type":"device_online","slot_id"}` / `{"type":"device_offline","slot_id"}` so the PC daemon fires direct outbound VAPID Web Push when a device is offline.
  - To detect half-open mobile sockets under Cloudflare WS Hibernation without waking the DO on every heartbeat, the Worker DO configures `ctx.setWebSocketAutoResponse(new WebSocketRequestResponsePair("ping", "pong"))` (literal non-JSON `"ping"`/`"pong"` text frames; clients send `"ping"` every `<= 30s`) and arms a 60-second DO `alarm()` sweep ONLY while at least one device socket is attached (stopping re-arming as soon as no device sockets remain so idle DOs incur `$0` wakeups), checking `ctx.getWebSocketAutoResponseTimestamp(ws)` and closing sockets stale > 90s with `device_offline`. The Go relay handles the exact same literal `"ping"` → `"pong"` text frame and equivalent 90s liveness deadline.
- **Per-slot rate limits:** Token bucket of `60 envelopes/min` (burst `20`) per `slot_id` in each direction (returning `{"type":"error","code":"rate_limited"}` on WS or HTTP `429 Too Many Requests` on pairing endpoints; pairing redeem capped at `10 req/min` per host).
- **SQLite storage driver (`modernc.org/sqlite`):** Use `modernc.org/sqlite` (already pinned in `agents-plugin-tool/go.mod`, matching `internal/wssqlite/`) for the self-hosted Go relay's Type 3 durable SQLite store, preserving cgo-free Windows portability. On reopen, recover retained envelopes, `seq` watermarks, and active `device_slot` registrations directly from SQLite.
  - Rejected: adding a second SQLite driver.
- **T0 compatibility (`ai-docs/manuals/release-compatibility.md`):** New standalone package/binary and deployment template; touches no existing daemon MCP tools, stores, or plugin manifests.

## Constraints

- Manuals to follow before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md` (Type 3 SQLite single held connection, WAL mode, minimal file I/O)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, zero fixed `time.Sleep` waits, CI-aware timeouts)
  - `ai-docs/manuals/release-compatibility.md` (T0 isolated new surface)
- Keep all Go code grouped under `agents-plugin-tool/` (`internal/wsremoterelay/` and `cmd/ws-remote-relay/`); do not add loose root-level Go module files (`AGENTS.md` Architecture Rule 2).
- Keep the Cloudflare Workers template self-contained under `agents-plugin-tool/deploy/cf-remote-relay/` with zero runtime secrets committed, zero external runtime npm dependencies beyond standard Workers/DO APIs, and WebSocket Hibernation (`ctx.acceptWebSocket` / `webSocketMessage` / `webSocketClose` / `webSocketError` / `alarm`) enabled so idle connections incur `$0` duration billing.
- Never log ciphertext bodies, bearer tokens, `HOST_TOKEN`, `redeem_ticket`, or pairing codes in plaintext logs.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)

## Prior Decisions

- 261201-epic-ws-companion-remote (2026-12-02, commit): "Split implementation into 4 child tickets so independent backend tickets B1 (261202-feat-ws-remote-relay-v1) and B2 (261202-feat-ws-mailbox-remote-peer) can promote to ready/ and run in parallel while frontend UX (1562) settles in F1." — bearing: supports
- 261201-epic-ws-companion-remote (2026-12-01, Cross-Child Decisions): "Use Cloudflare Workers Free (SQLite DO + WebSocket Hibernation, $0, no card, *.workers.dev) plus a Go relay binary speaking the identical ws-remote-relay/v1 protocol." — bearing: supports
- 261202-feat-ws-remote-bridge-engine (2026-12-02, Decisions): "PC daemon connects outward only to the configured ws-remote-relay/v1 endpoint (Cloudflare Workers DO or self-hosted Go relay) with exponential backoff reconnect and cursor Flush." — bearing: constrains
- 261118-feat-ws-remote-chat-bridge (2026-12-02, Resolution): "All security, outbound-only, neutral-push, dedupe, and T0 compatibility invariants carry forward into the epic and child tickets; the transport shifted to ws-remote-relay/v1." — bearing: constrains
- 260524-feat-mcp-state-store-prune (2026-05-24, commit): "Used modernc.org/sqlite v1.30.2 to keep the Go directive at 1.23 while avoiding cgo and preserving Windows portability." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsremoterelay/, agents-plugin-tool/cmd/ws-remote-relay/, agents-plugin-tool/deploy/cf-remote-relay/ |
| scope.surface | public-interface | ws-remote-relay/v1 HTTP and WebSocket endpoints, JSON frame schemas, and the Go Store interface |
| scope.new_public_symbol | yes | embeddable Go relay server, exported Store interface, and typed protocol frames are requested; target package is absent |
| scope.new_type_contract | yes | typed Go protocol frames, Store interface, and the shared HTTP/WebSocket wire contract |
| scope.test_surface | new-files | new Go relay/CLI tests and shared protocol_vectors.json parity runner for both Go and Worker DO |
| complexity.reuse_points | confirmed | agents-plugin-tool/go.mod#L13 already pins modernc.org/sqlite; agents-plugin-tool/internal/wssqlite/ exists; golang.org/x/net websocket is already pinned |
| complexity.side_effect_risk | high | persistent SQLite queue, WebSocket sessions, slot revocation, and a deployable Cloudflare runtime change durable/network state |
| risk.correctness | high | two runtimes must preserve identical multi-host endpoint, pairing handshake, cursor Flush, accepted/ACK, gap, and revocation semantics |
| risk.fit | moderate | all implementation targets remain under agents-plugin-tool, but the relay and deployment subtrees are new |
| risk.test | high | race-enabled Go tests, shared JSON protocol-vector parity tests across Go and Node 24, payload/auth/rate-limit cases, and GOOS=windows vet are required |
| risk.security_or_contract | high | bearer authentication, Sec-WebSocket-Protocol auth, one-time pairing, ciphertext-only handling, and plaintext-secret logging prohibitions define the contract |

## Phases

### Phase 1: `ws-remote-relay/v1` specification, Go relay package/CLI, Cloudflare Workers SQLite DO template, and shared-vector parity test suite

Deliver the full `ws-remote-relay/v1` blind relay contract across both the Go implementation and the Cloudflare Workers Durable Object template:

1. **Wire protocol & Go relay package (`agents-plugin-tool/internal/wsremoterelay/`):**
   - Define typed Go protocol frames (`send`, `envelope`, `accepted`, `ack`, `flush_complete`, `gap_detected`, `device_online`, `device_offline`, `pair_redeemed`, `error`), HTTP endpoints (`/v1/health`, `/v1/hosts/{hostId}/pair/create`, `/v1/hosts/{hostId}/pair/redeem`, `/v1/hosts/{hostId}/pair/pending`, `/v1/hosts/{hostId}/pair/approve`, `/v1/hosts/{hostId}/pair/reject`, `/v1/hosts/{hostId}/pair/status`, `/v1/hosts/{hostId}/slots`, `/v1/hosts/{hostId}/slots/{slotId}` DELETE), and WebSocket endpoints (`/v1/hosts/{hostId}/ws/host?after_seq=<N>`, `/v1/hosts/{hostId}/ws/device?slot=<slotId>&after_seq=<N>`).
   - Authenticate device WS via `Sec-WebSocket-Protocol: ws-remote-relay.v1, ws-auth.<base64url(slotToken)>` (echoing only `ws-remote-relay.v1`; HTTP `401` on invalid/revoked token), and host WS via either `Authorization: Bearer <HOST_TOKEN>` or the same subprotocol carrier.
   - Implement an in-process embeddable Go relay server (`httptest`-friendly for downstream integration tests) backed by a clean `Store` interface with both an in-memory implementation (for fast deterministic tests) and a durable Type 3 SQLite implementation (`modernc.org/sqlite`, single held connection, WAL mode) recovering envelopes, `seq` watermarks, and active slots on reopen.
   - Implement multi-host isolation, dual monotonic `seq` (`host_seq` per host, `device_seq` per slot), sender-supplied `envelope_id` dedupe returning existing `seq` in `accepted`, `?after_seq=` Flush + `flush_complete` + `gap_detected`, `ack(up_to_seq)` pruning, 7-day / 1,000-envelope ring cap, per-slot rate limits (`60/min`, burst `20`), `64 KiB` ciphertext limit (`payload_too_large` per-frame error without dropping Host WS), pollable one-time 5-minute pairing handshake, immediate slot revocation (WS close `4001` + queue purge), and ping/pong liveness emitting `device_online`/`device_offline`.
   - Expose a small CLI entrypoint (`agents-plugin-tool/cmd/ws-remote-relay/`) configured via flags/env (`LISTEN_ADDR`, `HOST_TOKEN`, `DB_PATH`, `MAX_ENVELOPE_BYTES`).

2. **Cloudflare Workers + SQLite Durable Object template (`agents-plugin-tool/deploy/cf-remote-relay/`):**
   - Implement the exact same `ws-remote-relay/v1` HTTP and WebSocket contract in ESM TypeScript/JS using a single Durable Object class (`RemoteRelayDO`, routed via `env.RELAY_DO.idFromName(hostId)`) backed by DO SQLite (`ctx.storage.sql`) and WebSocket Hibernation API (`ctx.acceptWebSocket`, `webSocketMessage`, `webSocketClose`, `webSocketError`, `setWebSocketAutoResponse("ping","pong")`, and an active-only 60s `alarm()` liveness sweep > 90s stale that stops re-arming when no device sockets remain).
   - Include `wrangler.toml` (configured with SQLite DO migration for Free-tier compatibility), `package.json` (zero external runtime dependencies), and Deploy-to-Cloudflare + `wrangler deploy` README instructions matching Guided Setup (`HOST_TOKEN` secret, `/v1/health` verification).

3. **Shared parity vectors & verification expectations:**
   - Author one canonical JSON protocol-vector file at `agents-plugin-tool/internal/wsremoterelay/testdata/protocol_vectors.json` covering: single-use pairing create/redeem/pending/approve/reject/status/replay/expiry, multi-host isolation, browser `Sec-WebSocket-Protocol` auth & `401` rejection, bidirectional online delivery + `accepted` receipts, `envelope_id` retry dedupe (and post-ACK pruning window note), offline queueing + `?after_seq=` Flush + `flush_complete` + `ack` pruning + ring-cap eviction & `gap_detected`, immediate slot revocation (close `4001` + queue purge), literal `"ping"`/`"pong"` heartbeat & presence liveness (`device_online` / `device_offline` including stale heartbeat timeout and alarm disarm when idle), payload size rejection (`payload_too_large` without dropping Host WS), and rate-limit rejection (`rate_limited` / `429`).
   - Drive the exact same `protocol_vectors.json` in:
     - `go test -race ./internal/wsremoterelay/... ./cmd/ws-remote-relay/...` (covering both in-memory and reopened SQLite stores).
     - `node --test` (Node 24 built-in test runner, zero external npm dependencies) in `agents-plugin-tool/deploy/cf-remote-relay/` using an in-memory SQLite-compatible mock `ctx.storage.sql` + Hibernation `ctx` harness exercising the real Worker DO handler directly, plus syntax/type check via Node `--experimental-strip-types` (or repo `tsc --noEmit` if `.ts`).
   - `GOOS=windows go vet ./internal/wsremoterelay/... ./cmd/ws-remote-relay/...` passes cleanly.

### Result (cbbd39e8b) - 2026-12-02

Implemented and committed the complete Phase 1 delivery on
`impl/develop/kooky-wrist-jab`:

- `afc622abc`: embeddable Go `Server`/`Config` and exported atomic `Store`
  contract, memory store, cached single-connection WAL/FULL SQLite store,
  authenticated HTTP/WebSocket transport, and self-hosted CLI.
- `02b2e2c34`: protocol/API specification, CLI and concurrency/lifecycle tests,
  and 11 canonical executable cases in `testdata/protocol_vectors.json`.
  Both memory and genuinely reopened SQLite stores execute every case through
  real HTTP and masked RFC6455 clients. Forced flush/live orderings, concurrent
  dedupe/allocation, failed persistence, and joined shutdown have focused tests.
- `cbbd39e8b`: self-contained Cloudflare template with `RemoteRelayDO`, host-ID
  routing, SQLite Durable Object migration, hibernation attachment recovery,
  literal automatic ping/pong, active-only alarms, deployment instructions,
  and Node 24 parity harness. Its SQL mock independently checks statements and
  transaction results against built-in SQLite. All 11 shared cases run through
  the real Worker entrypoint and DO handlers; focused tests cover hibernation,
  storage failures, async ordering, uint64 precision, and operation counts.

Verification run and full output read by the orchestrating worker, from
`agents-plugin-tool/` unless otherwise specified:

- `go test -race -count=1 ./internal/wsremoterelay/... ./cmd/ws-remote-relay/...`:
  pass (8.085s / 1.601s; `exec_modify-bleep-tarot`).
- `GOOS=windows go vet ./internal/wsremoterelay/... ./cmd/ws-remote-relay/...`:
  pass, no output (`exec_viral-refract-verse`).
- `go build -o /private/tmp/ws-remote-relay-integrated ./cmd/ws-remote-relay`:
  pass (`exec_pecan-dutiful-bust`).
- In `deploy/cf-remote-relay/`, Node v24.22.3
  (`/private/tmp/node-v24.22.3-darwin-arm64/bin/node`) `--test`: 29/29 pass,
  zero failures/skips/cancellations and no stderr warnings
  (`exec_imaginary-antihero-hatchery`). This includes 11 shared cases,
  17 focused tests, and the harness module discovery check.
- Same Node executable `--check src/worker.js` and `--check src/store.js`:
  pass (`exec_economist-panama-attest`, `exec_gotten-gab-childhood`).
- Leaf verification also passed the shared
  `go test -short ./internal/wstestutil -run '^TestTestwaitRatchet$'` guard.
- `git diff --check 255d951a1..cbbd39e8b`: pass; implementation tree clean.

Implementation decisions and limits:

- The wire/Store spine was fixed before the serial Go and Cloudflare leaves;
  each runtime consumes the same generic operations and assertions, with no
  case-name dispatch or replacement vectors. Storage was split into
  `deploy/cf-remote-relay/src/store.js` to separate persistence from transport.
- T0 remains isolated: only new relay package/CLI/template files changed.
  Existing daemon tools, manifests, stores and launchers are untouched. The
  new CLI owns its separate `relay.sqlite` default and the new store's
  `relay_records` table (`cmd/ws-remote-relay/main.go`, `store.go:OpenSQLite`).
- The Cloudflare hibernating WebSocket API provides synchronous `send`, without
  a documented buffered-amount/drain interface. It uses platform-managed
  outbound buffering and closes send exceptions with 1013 while retaining
  replay; no additional wire flow-control protocol was introduced.
- Structural storage evidence: Go cached reads/auth/ping perform no SQL reads
  or per-action application file opens/stats. A new envelope uses one granular
  WAL transaction, not a whole-state rewrite. CF construction loads once and
  commits changed rows with a durability barrier; unchanged ACK/revoke and
  automatic heartbeats avoid SQL writes. SQLite VFS syscall counts, Windows
  antivirus baseline/latency, and deployed Cloudflare scheduler/quota/durability
  behavior were not measured. No deployment or push was performed.

Independent one-pass lite review by `id:wildlifereconveneaptlyomnivore` read the
combined implementation and tests and found no Critical or Important defects.
Full report:
`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e23500bf/review-paths/6d917dc5-01-findings.md`.
Minor observations retained in this review summary as required by lite policy:

- Go treats an ACK missing `up_to_seq` as zero; CF returns `invalid_frame`.
- An empty slot segment in `DELETE .../slots/` returns 204 in Go and 404 in CF.
- Go `pair/create` ignores its unused body; CF rejects malformed/oversized JSON.
- At the uint64 maximum Go's next head allocation wraps, while CF rejects
  exhaustion; ordinary rate-limited operation cannot reach this boundary.

No unresolved Critical/Important findings or open decisions remain. No visual
reference was linked. Omitted: live deployment and Windows/platform measurements
as stated above; no second review (one-pass lite allocation).
