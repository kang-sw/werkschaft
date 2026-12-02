---
title: "데몬 원격 채팅 브리지 엔진 (X25519+AEAD E2E · 1회용 페어링 · VAPID Web Push · 로컬 드로어 API)"
parent: 261201-epic-ws-companion-remote
blocked-by:
  - 261202-feat-ws-remote-relay-v1
  - 261202-feat-ws-mailbox-remote-peer
---

# Daemon Remote Bridge Engine (X25519+AEAD E2E, One-Time Pairing, Direct VAPID Web Push & Local Drawer API)

## Background

With `261202-feat-ws-remote-relay-v1` (blind relay protocol + Go/CF runtimes) and `261202-feat-ws-mailbox-remote-peer` (`id:remote-*` mailbox virtual peer + Type 3 SQLite outbox/dedupe/receipts) landed, the PC daemon (`ws-mcp`) needs the bridging engine that connects them securely and exposes local management APIs for the desktop dashboard's `#slot-top-right` drawer and `Serve` tab.

## Decisions

- **Per-device X25519 + XChaCha20-Poly1305 AEAD E2E crypto (`(1555)=c`):**
  - Host PC daemon generates and persists a host X25519 identity keypair in the isolated Type 3 SQLite sidecar.
  - Each paired device generates its own X25519 keypair during pairing; pairwise symmetric keys are derived via X25519 + HKDF-SHA256 and every envelope is authenticated-encrypted with `XChaCha20-Poly1305` (random nonce + AAD binding `host_id`, `device_id`, `seq`). No master password.
- **One-time QR + copyable text pairing & 1.5s revocation (`(1555)=c`):**
  - Daemon mints a 5-minute single-use `ws-pair://v1?...` URI containing `relay_url`, `host_id`, `host_pubkey`, and `pairing_code` (via `POST /v1/hosts/{hostId}/pair/create`), plus a deterministic inline SVG QR payload (no external URLs, matching `#e7e7e4`/`#141518` quiet-zone styling) and copyable text string. On `pair_redeemed` (or reconnect recovery via `GET /v1/hosts/{hostId}/pair/pending`), the daemon mints a non-reserved `dev-<random>` `client_id` and `slot_token`, encrypts `slot_token` inside `host_reply_blob` to the device's X25519 public key, and calls `POST /v1/hosts/{hostId}/pair/approve` with `sha256(slot_token)`.
  - Revoking a device deletes its key/authorization in local SQLite, revokes its `id:remote-*` virtual peer handles, and calls `DELETE /v1/hosts/{hostId}/slots/{slotId}` on the relay so active remote WebSockets disconnect (`4001`) and queued ciphertexts purge immediately.
- **Outbound-only relay client (`(1551)=a`, absorbed `261118` invariant):**
  - PC daemon connects outward only to `/v1/hosts/{hostId}/ws/host?after_seq={N}` on the configured `ws-remote-relay/v1` endpoint (Cloudflare Workers DO or self-hosted Go relay) with exponential backoff reconnect and cursor Flush.
  - Drains `261202-feat-ws-mailbox-remote-peer` outbox rows, encrypts per device, sends over host WS with sender-supplied `envelope_id`, and calls `AckOutbox` only upon relay `accepted{slot_id, envelope_id, seq}` (retrying with backoff without calling `AckOutbox` on non-fatal per-frame `error` frames such as `rate_limited` or `payload_too_large`).
  - Decrypts inbound device envelopes, verifies sender device authorization (rejecting unknown, revoked, or key-mismatched devices), and admits into `RemoteIngress.AdmitInbound`.
- **Direct outbound VAPID Web Push (`(1552)=a`):**
  - Daemon generates and stores its own VAPID P-256 keypair in the local sidecar; paired PWA devices upload their encrypted Web Push subscription (`endpoint`, `p256dh`, `auth`) over the E2E channel.
  - Whenever an outbound reply arrives for a device currently marked offline by relay presence, the PC daemon sends a standards-based RFC 8291/8292 VAPID HTTPS POST directly to the browser push endpoint with neutral lock-screen payload only (no session labels, board titles, or message text). The relay never sees VAPID secrets or push subscriptions.
- **Local Dashboard `#slot-top-right` Drawer & `Serve` API (`(1554)=a`, `(1563)=a`):**
  - Expose localhost-only dashboard API routes (behind existing dashboard localhost auth — zero new listeners, zero LAN/remote privilege sharing) for:
    - `local-daemon` (`Host #0`) direct WebSocket stream and session list/eligibility status so local 1:N communication works with zero relay setup.
    - `Serve` tab operations: relay configuration & `/v1/health` connectivity test + Deploy-to-Cloudflare guided setup URL metadata, per-session `BindingMode` (`unbound | local_only | remote_bound`) management, one-time pairing token/QR issuance, and paired device list + revoke endpoint.
- **T0 compatibility (`ai-docs/manuals/release-compatibility.md`):** Disabled by default until the user configures `Serve` or opens local drawer chat; all state isolated in the Type 3 SQLite sidecar.

## Constraints

- Manuals to read and follow before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md` (Type 3 SQLite sidecar, zero file I/O on hot message paths)
  - `ai-docs/manuals/testing.md`
- Never open a new inbound HTTP/WS port on the daemon; local drawer endpoints mount on the existing `127.0.0.1` dashboard mux with the same localhost origin/token guards.
- Never log plaintext messages, private X25519/VAPID keys, bearer tokens, or Web Push `auth` secrets.

## Phases

### Phase 1: E2E crypto, one-time pairing/revocation, outbound relay bridge, direct VAPID Web Push, and local dashboard drawer/`Serve` API

1. **Crypto & Pairing (`internal/wsremote/crypto.go`, `pairing.go`):**
   - Implement X25519 keygen, HKDF-SHA256 session key derivation, `XChaCha20-Poly1305` envelope seal/open with AAD validation, `ws-pair://v1` URI encoding/parsing, inline SVG QR generation, and 5-minute single-use pairing redemption + immediate revocation.
2. **Outbound Relay Bridge & Direct VAPID Web Push (`internal/wsremote/bridge.go`, `webpush.go`):**
   - Persistent outbound WS client to `ws-remote-relay/v1` with reconnect backoff, `?after_seq=` Flush, `ack`, outbox draining, inbound admission, and device presence tracking.
   - Standards-compliant RFC 8291/8292 VAPID Web Push sender firing neutral push payloads directly from daemon when target device is offline (with injectable HTTP client for deterministic tests).
3. **Local Dashboard Drawer & `Serve` Routes (`internal/wsdashboard/remote_chat_routes.go`):**
   - Localhost-authenticated routes for `Host #0` (`local-daemon`) WS streaming, session eligibility/binding toggle, pairing token/QR generation, device listing & revocation, relay config save & health check, and Guided Cloudflare Setup metadata.
4. **Verification expectations:**
   - End-to-end Go integration test (`go test -race ./internal/wsremote/... ./internal/wsdashboard/...`) wiring the real in-process Go `ws-remote-relay/v1` server (`261202-feat-ws-remote-relay-v1`) + real `ws/mailbox` remote peer (`261202-feat-ws-mailbox-remote-peer`) + mock Web Push endpoint:
     - New device pairing via one-time `ws-pair://v1`, bidirectional encrypted round-trip, decryption across daemon restart without re-enrollment.
     - Tampered ciphertext, wrong device key, and revoked device rejected immediately.
     - Offline device triggers direct VAPID Web Push (verifying neutral payload, zero plaintext leakage) and receives missed envelopes via `?after_seq=` Flush upon reconnect.
     - Localhost drawer API rejects cross-origin/unauthenticated requests and supports local 1:N chat without any relay configured.
   - `GOOS=windows go vet ./...` passes cleanly.
