---
title: "원격 채팅 블라인드 E2E 릴레이 (ws-remote-relay/v1 · Cloudflare Workers DO · Go 바이너리)"
parent: 261201-epic-ws-companion-remote
---

# Blind E2E Relay (ws-remote-relay/v1 — Cloudflare Workers DO & Self-Hosted Go Binary)

## Background

Companion Remote Chat (`261201-epic-ws-companion-remote`) requires an always-available blind rendezvous and offline ciphertext queue between a user's PC daemon (`ws-mcp`, outbound-only behind NAT) and their paired Mobile PWA / remote Desktop Drawers without exposing plaintext, session labels, or room metadata to the relay.

Per owner decision `(1551)=a`, Phase 1 ships one canonical `ws-remote-relay/v1` wire protocol implemented in two interchangeable runtimes:
1. A `$0`-free-tier **Cloudflare Workers + SQLite Durable Objects (WebSocket Hibernation)** one-click Deploy-to-Cloudflare template (`*.workers.dev`, no credit card or custom domain required).
2. A **self-hosted Go relay package and CLI binary** inside `agents-plugin-tool/` speaking the exact same `ws-remote-relay/v1` wire contract, enabling zero-cloud self-hosting and deterministic zero-network Go integration tests for downstream bridge tickets (`261202-feat-ws-remote-bridge-engine`).

## Decisions

- **Canonical `ws-remote-relay/v1` blind wire protocol (`(1551)=a`):** Both the Cloudflare Workers DO template and the Go relay implement identical HTTP + WebSocket endpoints, frame schemas, auth tokens, sequence cursors, ACK pruning, and slot revocation semantics.
  - Rejected: Cloudflare Quick/Named Tunnels (unstable URL on restart or custom-domain requirement, no offline queue); Matrix homeserver pilot (`261118` `(1549)`); GCP Cloud Run (continuous WS CPU billing + 60m hard timeout + OAuth CASA wall); Firebase Spark OAuth auto-provisioning (verification/100-user cap).
- **Zero-knowledge envelope model (`(1555)=c`):** Relay accepts and queues opaque base64url/binary ciphertext envelopes (`envelope_id`, `seq`, `ciphertext`, `created_at`) keyed only by opaque `host_id` and `device_slot` bearer credentials. No plaintext text, session names, room titles, member lists, or VAPID secrets ever touch the relay.
- **Two-channel authentication & one-time pairing rendezvous (`(1555)=c`):**
  - Host PC daemon authenticates with its long-lived `host_token` (configured on deploy/start) to create/revoke `device_slot` tokens, open its outbound host WebSocket, and register short-lived (default 5 min, single-use) opaque pairing payloads.
  - Pairing client redeems a single-use `pairing_code` (HTTP POST) to deliver its encrypted/signed device public key registration request to the host; host mints and activates the `device_slot` bearer token.
  - Revoking a `device_slot` immediately disconnects active WebSockets for that slot, rejects future auth with `401`/`403`, and purges all queued envelopes for that slot.
- **Foreground WebSocket + cursor Flush + ACK pruning:**
  - Client and host connect via WebSocket with `?after_seq=<N>` (default `0`). On connect, the relay immediately replays all retained envelopes with `seq > after_seq` in ascending `seq` order (Flush), emits a `flush_complete` marker frame with `head_seq`, and then streams live envelopes.
  - Sending `{ "type": "ack", "up_to_seq": <N> }` prunes retained envelopes `<= N` for that recipient direction.
  - Bounded retention per slot direction: max `1000` envelopes and `7 days` TTL (oldest pruned on cap/expiry; explicit `gap_detected` frame emitted if `after_seq` precedes earliest retained `seq`).
- **Presence hint for direct daemon Web Push (`(1552)=a`):** Relay notifies the connected host WebSocket with lightweight device online/offline presence transitions (`device_online` / `device_offline`) so the PC daemon knows when to fire outbound VAPID Web Push directly without the relay ever holding VAPID credentials.
- **T0 compatibility (`ai-docs/manuals/release-compatibility.md`):** New standalone package/binary and deployment template; touches no existing daemon MCP tools, stores, or plugin manifests.

## Constraints

- Manuals to follow before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md` (Storage Types, minimal file I/O; Go relay uses memory + single-handle SQLite or optional in-memory test store)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, zero fixed `time.Sleep` waits, CI-aware timeouts)
  - `ai-docs/manuals/release-compatibility.md` (T0 isolated new surface)
- Keep all Go code grouped under `agents-plugin-tool/` (`internal/wsremoterelay/` and `cmd/ws-remote-relay/`); do not add loose root-level Go module files (`AGENTS.md` Architecture Rule 2).
- Keep the Cloudflare Workers template self-contained under a clean tracked directory (e.g. `agents-plugin-tool/deploy/cf-remote-relay/` or similar package-grouped path) with zero runtime secrets committed, zero external runtime dependencies beyond standard Workers/DO APIs, and WebSocket Hibernation (`state.acceptWebSocket` / `webSocketMessage` / `webSocketClose`) enabled so idle connections incur `$0` duration billing.
- Enforce strict payload size limits (e.g., max `64 KiB` per ciphertext envelope in Phase 1) and per-slot rate/buffer caps to prevent abuse on the Cloudflare Workers Free tier (`100k req/day`, `13k GB-s/day`).
- Never log ciphertext bodies, bearer tokens, or pairing codes in plaintext logs.

## Phases

### Phase 1: `ws-remote-relay/v1` specification, Go relay package/CLI, Cloudflare Workers SQLite DO template, and parity test suite

Deliver the full `ws-remote-relay/v1` blind relay contract across both the Go implementation and the Cloudflare Workers Durable Object template:

1. **Wire protocol & Go relay package (`agents-plugin-tool/internal/wsremoterelay/`):**
   - Define typed Go protocol frames, HTTP endpoints (`/v1/health`, `/v1/pair/create`, `/v1/pair/redeem`, `/v1/slots`, `/v1/slots/{slotId}` DELETE revoke), and WebSocket endpoints (`/v1/ws/host`, `/v1/ws/device?after_seq=<N>`).
   - Implement an in-process embeddable Go relay server (`httptest`-friendly for downstream integration tests) backed by a clean `Store` interface with both an in-memory implementation (for fast deterministic tests) and a durable SQLite implementation (`modernc.org/sqlite` or existing repo SQLite driver, Type 3 storage) for self-hosting.
   - Implement host<->device ciphertext envelope routing, monotonic per-direction `seq`, `?after_seq=` Flush replay + `flush_complete` + `gap_detected`, `ack(up_to_seq)` pruning, 7-day / 1,000-envelope ring cap, single-use 5-minute pairing code exchange, immediate slot revocation + active WS kick + queue purge, and `device_online`/`device_offline` presence notifications to the host WS.
   - Expose a small CLI entrypoint (`agents-plugin-tool/cmd/ws-remote-relay/`) configured via flags/env (`LISTEN_ADDR`, `HOST_TOKEN`, `DB_PATH`, `MAX_ENVELOPE_BYTES`).

2. **Cloudflare Workers + SQLite Durable Object template (`agents-plugin-tool/deploy/cf-remote-relay/`):**
   - Implement the exact same `ws-remote-relay/v1` HTTP and WebSocket contract in TypeScript/ESM using a single Durable Object class backed by DO SQLite (`ctx.storage.sql`) and WebSocket Hibernation API (`ctx.acceptWebSocket`, `webSocketMessage`, `webSocketClose`, `webSocketError`).
   - Include `wrangler.toml` (configured with SQLite DO migration for Free-tier compatibility), `package.json` (minimal/zero runtime deps), and Deploy-to-Cloudflare template metadata/README instructions matching Guided Setup expectations (`HOST_TOKEN` secret via Wrangler/Dashboard, `/v1/health` verification).

3. **Verification expectations:**
   - Go unit & integration tests (`go test -race ./internal/wsremoterelay/... ./cmd/ws-remote-relay/...`):
     - Single-use pairing code creation, redemption, expiry, and replay rejection.
     - Full bidirectional ciphertext delivery while both host and device are online.
     - Offline queuing, reconnect `?after_seq=` ordered Flush, `flush_complete`, `ack` pruning, ring-cap eviction + `gap_detected`.
     - Immediate slot revocation kicking open WebSocket, purging queued envelopes, and rejecting reconnect.
     - Presence transitions (`device_online` / `device_offline`) delivered to host WS.
     - Payload size limit rejection (`413` / WS close `1009`) and unauthenticated request rejection (`401`).
   - Cloudflare Worker contract verification: validate TypeScript/JS syntax and run a local Node/unit protocol-vector parity test exercising the Worker DO handler against the same `ws-remote-relay/v1` state-machine vectors (pairing, Flush, ACK, revoke, hibernation hooks, size limits) without requiring live Cloudflare credentials.
   - `GOOS=windows go vet ./internal/wsremoterelay/... ./cmd/ws-remote-relay/...` passes cleanly.
