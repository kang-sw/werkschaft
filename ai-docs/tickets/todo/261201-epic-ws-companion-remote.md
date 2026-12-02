---
title: "Werkschaft Companion Remote — 공용 원격 채팅 PWA · 대시보드 1:N 허브 · E2E 릴레이"
related:
  261118-feat-ws-remote-chat-bridge: superseded and dropped; security, T0, and dedupe invariants absorbed here and into child tickets
  261112-research-ws-daemon-extension-protocol-chat-adapter: separate ws-ext external chat ingestion track (not in this epic's scope)
---

# Werkschaft Companion Remote — Shared Remote Chat PWA, Dashboard 1:N Hub & E2E Relay

## Scope

Provide a dedicated, end-to-end encrypted remote and local 1:N conversation surface for driving eligible Werkschaft sessions away from the desk and from the desktop dashboard, split cleanly from remote physical workspace access (`261201-epic-ws-ssh-remote-workspace`, `(134)=a`) and from third-party external chat ingestion (`ws-ext`, `(1550)=a`):

- **Generalized eligible session binding (`(1550)=a`, `(1553)=c`):** Any eligible local session (Hosted Lead, Companion Brain, live/parked daemon workers, and manual-poll External CLI sessions) can be bound into a Telegram-style `m PC : n Session` remote address book and routed internally through `ws/mailbox` (`id:remote-<conv-token>`).
- **Single Shared Core UI across Mobile PWA & Desktop Drawer (`(1550)=a`, `(1554)=a`, `(1563)=a`):** One TypeScript Shared Core runs both as the standalone installable Mobile PWA (hosted on the official Werkschaft site `site/`) and inside the dashboard's single `#slot-top-right` top-right icon drawer (adding a desktop-only `Serve` tab for session binding, pairing, revocation, and guided relay setup).
- **Unified client-device broker for 1:N & cross-PC group rooms (`(1563)=a`):** Using a single backend primitive (`id:remote-<conv-token>`), the Shared Core manages both 1:1 DMs and same-PC / cross-PC group rooms (foreground WebSocket + background Web Push + reconnect cursor Flush, drag-and-drop session invites in the desktop drawer, silence-allowed provenance, `max_hops` cap, and room mute).
- **Zero-Knowledge blind relay + direct VAPID Web Push (`(1551)=a`, `(1552)=a`, `(1555)=c`):** Same `ws-remote-relay/v1` wire protocol across a `$0` Cloudflare Workers Free (SQLite Durable Objects + WebSocket Hibernation) one-click Deploy-to-Cloudflare template and a self-hostable Go relay binary; per-device high-entropy X25519 + XChaCha20-Poly1305 AEAD keys provisioned via one-time QR + copyable text URI and revoked via 1.5s hold; PC daemon sends outbound VAPID Web Push directly when a paired device is offline.

## Non-Scope

- Remote physical workspace execution, remote file exploration, or SSH PTY access (owned by `261201-epic-ws-ssh-remote-workspace`).
- External third-party chat/mail ingestion (`ws-ext/v1`, Slack/Discord/Matrix/IMAP adapters — separate `track/ws-ext` scope per `(1550)=a`).
- Phase 2 capabilities deferred by `(1557)=a`: explicit encrypted file/image push and standalone PWA `<ws:view>` client rendering.
- Commercialization, billing, user accounts, or paid hosted-relay tiers in Phase 1.
- Exposing full dashboard surfaces (whiteboard, file explorer, terminals, merge/release controls, or tool/permission approvals) inside the mobile PWA.
- Opening any new inbound HTTP/WebSocket listener on the PC daemon or sharing browser-local/LAN/hosted-MCP/provider-auth privileges with remote clients.
- Native App Store / Google Play wrapper apps in Phase 1.

## Child Tickets

- `261202-feat-ws-remote-relay-v1` (`todo/` → ready next) — Blind E2E relay protocol `ws-remote-relay/v1`, standalone Go relay binary/package, and Cloudflare Workers Free (SQLite DO + WS Hibernation) Deploy-to-Cloudflare template + wire-parity tests.
- `261202-feat-ws-mailbox-remote-peer` (`todo/` → ready next) — T0 capability-gated `ws/mailbox` virtual peer (`id:remote-<token>`), Type 3 SQLite sidecar outbox/dedupe/registry, distinct remote provenance notes (1:1 DM + turn-end status nudge / group room silence-allowed), and session eligibility + manual-poll `delivered -> consumed` receipts.
- `261202-feat-ws-remote-bridge-engine` (`todo/`, `blocked-by: 261202-feat-ws-remote-relay-v1, 261202-feat-ws-mailbox-remote-peer`) — Per-device X25519+XChaCha20-Poly1305 E2E crypto, one-time `ws-pair://v1` URI + QR SVG pairing & revocation, outbound relay WS client, direct outbound VAPID Web Push sender, and local dashboard `#slot-top-right` drawer / `Serve` API.
- `261202-feat-ws-remote-chat-pwa-and-drawer` (`todo/`, `blocked-by: 261202-feat-ws-remote-bridge-engine`) — Shared Core TypeScript UI (`m PC : n Session` Address Book + client-device group broker + drag-and-drop + Flush), standalone official-site Mobile PWA, and desktop `#slot-top-right` integrated drawer with `Serve` & Guided Cloudflare Setup tab.
- Deferred Phase 2 follow-up (not yet ticketed): Encrypted explicit file/image push and standalone PWA `<ws:view>` rendering (`(1557)=a`).

## Cross-Child Decisions

- **Generalized Companion Remote Chat, separate from `ws-ext` (`(1550)=a`):** Generalize beyond Companion Brain alone so any eligible session can be bound remotely; keep `ws-ext` external chat adapters on their own track.
  - Rejected: Companion Brain-only remote phone; merging `ws-ext` ingestion into the remote owner control bridge.
- **Blind `ws-remote-relay/v1` on Cloudflare Workers Free + Go binary (`(1551)=a`):** Use Cloudflare Workers Free (SQLite DO + WebSocket Hibernation, `$0`, no card, `*.workers.dev`, Deploy-to-Cloudflare one-click guided setup) plus a Go relay binary speaking the identical `ws-remote-relay/v1` protocol for self-hosting and local CI integration testing.
  - Rejected: Matrix homeserver pilot (`261118` `(1549)`), Cloudflare Quick/Named Tunnels (unstable URL or custom-domain requirement + no offline queue), GCP Cloud Run (WS CPU billing + 60m hard timeout + OAuth CASA wall), Firebase Spark OAuth auto-provisioning (verification/100-user cap).
- **Phase 1 direct outbound VAPID Web Push (`(1552)=a`):** PC daemon sends outbound VAPID HTTPS POST directly to the browser push endpoint when the paired device is offline on the relay; relay never holds VAPID secrets; lock-screen copy remains neutral (no session names, board titles, or message plaintext).
- **Internal `ws/mailbox` curated routing with `id:remote-<conv-token>` (`(1553)=c`, `(1556)=a`):** Inbound remote messages inject into target sessions via `ws/mailbox` with daemon-authored remote provenance (never inheriting `relation: peer` lead authority or Companion advisory note); sessions reply strictly via explicit `mailbox.send(to: "id:remote-<conv-token>")` (normal assistant chat and whiteboard updates never leak remotely). For 1:1 DM turns that end without calling `mailbox.send`, the daemon emits a neutral `turn_ended_no_reply` UI status nudge; for group rooms, silence is explicitly allowed with no warning nudge.
- **One-time QR + copyable text pairing & per-device high-entropy keys (`(1555)=c`):** Provision via 5-minute single-use `ws-pair://v1?...` URI (rendered as inline SVG QR and copyable text) establishing per-device X25519 + XChaCha20-Poly1305 AEAD keys (no master password); revoke with 1.5s hold deleting local daemon keys and purging the relay slot immediately.
- **Unified `#slot-top-right` drawer & client-device group broker (`(1554)=a`, `(1559)=a`, `(1560)=a`, `(1561)=a`, `(1563)=a`):** Single top-right icon drawer embeds the exact Shared Core used by the Mobile PWA plus desktop-only `Serve`; unbound sessions hide immediately while bound stopped sessions stay dimmed at the bottom for read-only history; manual-poll CLI/worker messages display a per-message pending badge until consumed via `mailbox.recv`; backend stays pure 1:1 `id:remote-<conv-token>` while the client core brokers both same-PC and cross-PC group rooms with foreground WS + reconnect Flush, `event_id` dedupe, `max_hops` cap (default 4), and room mute.
- **Security, Performance & T0 Compatibility invariants (absorbed from `261118`):**
  - Outbound-only daemon connectivity to relay; zero new daemon listeners and zero reuse of dashboard/LAN/MCP auth privileges by remote clients.
  - All remote registry, binding, dedupe, and durable outbox state lives in an isolated Type 3 SQLite sidecar (`ai-docs/manuals/performance.md`); zero network I/O under mailbox store locks; ACK-gated outbox deletion.
  - **T0 compatibility (`ai-docs/manuals/release-compatibility.md`):** Capability-gated (`remote_chat: v1`), disabled by default, zero schema changes to existing inbox/registry/tracker/manifest files; old daemons never receive `id:remote-*` handles and existing local `mailbox.send` calls are unaffected.

## Completion Criteria

- Done: All four Phase 1 child tickets (`261202-feat-ws-remote-relay-v1`, `261202-feat-ws-mailbox-remote-peer`, `261202-feat-ws-remote-bridge-engine`, `261202-feat-ws-remote-chat-pwa-and-drawer`) are implemented, verified end-to-end, and closed in `.done/`.
- Dropped: Owner retires the Companion Remote initiative in favor of another remote access model.
- Deferred: Phase 2 encrypted file/image push, standalone PWA `<ws:view>` rendering (`(1557)=a`), commercial hosted relay tiers, and native mobile wrapper apps.
