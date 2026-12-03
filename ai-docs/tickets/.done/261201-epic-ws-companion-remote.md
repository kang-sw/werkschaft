---
title: "Werkschaft Companion Remote — 공용 원격 채팅 PWA · 대시보드 1:N 허브 · E2E 릴레이"
related:
  261118-feat-ws-remote-chat-bridge: superseded and dropped; security, T0, and dedupe invariants absorbed here and into child tickets
  261112-research-ws-daemon-extension-protocol-chat-adapter: separate ws-ext external chat ingestion track (not in this epic's scope)
completed: 2026-12-03
---

# Werkschaft Companion Remote — Shared Remote Chat PWA, Dashboard 1:N Hub & E2E Relay

## Scope

Provide a dedicated, end-to-end encrypted remote and local 1:N conversation surface for driving eligible Werkschaft sessions away from the desk and from the desktop dashboard, split cleanly from remote physical workspace access (`261201-epic-ws-ssh-remote-workspace`, `(134)=a`) and from third-party external chat ingestion (`ws-ext`, `(1550)=a`):

- **Generalized eligible session binding (`(1550)=a`, `(1553)=c`):** Any eligible local session (Hosted Lead, Companion Brain, live/parked daemon workers, and manual-poll External CLI sessions) can be bound into a Telegram-style `m PC : n Session` remote address book and routed internally through `ws/mailbox` (`id:remote-<conv-token>`).
- **Single Shared Core UI across Mobile PWA & Desktop Drawer (`(1550)=a`, `(1554)=a`, `(1562)=a`, `(1563)=a`, `(1567)=ok`):** One TypeScript Shared Core runs both as the standalone installable Mobile PWA (hosted on the official Werkschaft site `site/`) and inside the dashboard's single `#slot-top-right` top-right icon drawer (adding a desktop-only `Serve` tab for session binding, pairing, revocation, and one-click relay setup), anchored on the approved 3-column v2.1 interactive mockup (`ai-docs/assets/mockups/261202/remote-chat/index.html`, `develop @ 7a5294b4c`).
- **Unified client-device broker for 1:N & cross-PC group rooms (`(1563)=a`, `(1564)=a`, `(1565)=a`, `(1566)=a`):** Using a single backend primitive (`id:remote-<conv-token>`), the Shared Core manages both 1:1 DMs and same-PC / cross-PC group rooms (foreground WebSocket + background Web Push + reconnect cursor Flush with default one-tap confirmation and per-room `Auto-Flush`, multi-level Left Session Rail drag-and-drop into local-only rooms without enabling Remote Serve, silence-allowed provenance, `max_hops` cap, room mute, and device-local IndexedDB metadata with QR/text snapshot backup).
- **Transport-agnostic E2E bridge, blind relay, one-click Cloudflare OAuth auto-deploy & direct VAPID Web Push (`(1551)=a`, `(1552)=a`, `(1555)=c`, `(1568)=c`):** A first-class `RemoteTransport` stream abstraction decouples X25519 + XChaCha20-Poly1305 E2E crypto, sequence/ACK, and mailbox bridging from HTTP/WebSocket. Phase 1 ships `RelayWSTransport` (speaking `ws-remote-relay/v1` across Cloudflare Workers Free SQLite DO + WebSocket Hibernation via one-click browser OAuth auto-deploy, or self-hosted Go `ws-remote-relay`, Tailscale Serve, Cloudflare Tunnel, or SSH `-L` via collapsed advanced direct URL) and `LocalDirectTransport` (zero-relay desktop drawer link). Per-device keys provision via one-time `ws-pair://v1` QR + copyable text URI and revoke via 1.5s hold; the PC daemon sends outbound VAPID Web Push directly when a paired device is offline.

## Non-Scope

- Remote physical workspace execution, remote file exploration, or SSH PTY access (owned by `261201-epic-ws-ssh-remote-workspace`).
- External third-party chat/mail ingestion (`ws-ext/v1`, Slack/Discord/Matrix/IMAP adapters — separate `track/ws-ext` scope per `(1550)=a`).
- Phase 2 capabilities deferred by `(1557)=a`: explicit encrypted file/image push and standalone PWA `<ws:view>` client rendering.
- Non-HTTP `RemoteTransport` concrete adapters (e.g., SSH stdio, private TCP/QUIC) — the interface keeps them cleanly pluggable without shipping them in Phase 1 (`(1568)=c`).
- Commercialization, billing, user accounts, or paid hosted-relay tiers in Phase 1.
- Exposing full dashboard surfaces (whiteboard, file explorer, terminals, merge/release controls, or tool/permission approvals) inside the mobile PWA.
- Opening any new inbound HTTP/WebSocket listener on the PC daemon or sharing browser-local/LAN/hosted-MCP/provider-auth privileges with remote clients.
- Native App Store / Google Play wrapper apps in Phase 1.

## Child Tickets

- `261202-feat-ws-remote-relay-v1` (`.done/`, merged into `develop`) — Blind E2E relay protocol `ws-remote-relay/v1`, embeddable Go relay package/CLI (`internal/wsremoterelay/`, `cmd/ws-remote-relay/`), and Cloudflare Workers Free (SQLite DO + WS Hibernation) template (`deploy/cf-remote-relay/`) + shared-vector parity suite.
- `261202-feat-ws-mailbox-remote-peer` (`.done/`, merged into `develop`) — T0 capability-gated `ws/mailbox` virtual peer (`id:remote-<token>`), Type 3 SQLite sidecar (`internal/wsremote/`, `remote-mailbox.sqlite`) outbox/dedupe/bindings/peers/attribution, sanitized remote provenance notes (1:1 DM + turn-end status nudge / group room silence-allowed), and session eligibility + manual-poll `delivered_to_mailbox -> consumed_by_cli` receipts.
- `261202-feat-ws-remote-bridge-engine` (`.done/`, merged into `develop`) — Transport-agnostic `RemoteTransport` boundary (`RelayWSTransport` + `LocalDirectTransport`), per-device X25519 + XChaCha20-Poly1305 E2E crypto, one-time `ws-pair://v1` URI + inline SVG QR pairing & revocation, one-click Cloudflare OAuth auto-deploy Serve automation + direct URL config, direct outbound VAPID Web Push, explicit `dir_name`/`branch_name` session directory metadata, and localhost dashboard `#slot-top-right` drawer / `Serve` API.
- `261202-feat-ws-remote-chat-pwa-and-drawer` (`.done/`, merged into `develop`) — Shared Core TypeScript UI anchored on the approved 3-column v2.1 interactive mockup (`(1567)=ok`), one-click Cloudflare OAuth Serve tab with collapsed advanced direct-URL drawer (`(1568)=c`), desktop `#slot-top-right` integrated drawer with multi-level Left Session Rail drag-and-drop, and standalone official-site Mobile PWA.
- Deferred Phase 2 follow-up (not yet ticketed): Encrypted explicit file/image push and standalone PWA `<ws:view>` rendering (`(1557)=a`).

## Cross-Child Decisions

- **Generalized Companion Remote Chat, separate from `ws-ext` (`(1550)=a`):** Generalize beyond Companion Brain alone so any eligible session can be bound remotely; keep `ws-ext` external chat adapters on their own track.
  - Rejected: Companion Brain-only remote phone; merging `ws-ext` ingestion into the remote owner control bridge.
- **Blind `ws-remote-relay/v1` on Cloudflare Workers Free + Go binary (`(1551)=a`):** Use Cloudflare Workers Free (SQLite DO + WebSocket Hibernation, `$0`, no card, `*.workers.dev`) plus a Go relay binary speaking the identical `ws-remote-relay/v1` protocol for self-hosting and deterministic zero-network CI integration testing.
  - Rejected: Matrix homeserver pilot (`261118` `(1549)`), Cloudflare Quick/Named Tunnels as sole relay (unstable URL or custom-domain requirement + no offline queue), GCP Cloud Run (WS CPU billing + 60m hard timeout + OAuth CASA wall), Firebase Spark OAuth auto-provisioning (verification/100-user cap).
- **One-click Cloudflare OAuth auto-deploy + transport-agnostic `RemoteTransport` + collapsed advanced direct URL (`(1568)=c`):**
  - Model the daemon's encrypted frame link behind a transport-agnostic `RemoteTransport` interface (`Connect`, `Send`, `Frames`/`Recv`, `Status`/`Health`, `Close`) operating solely on opaque encrypted envelopes so E2E crypto, sequence/ACK, outbox draining, and `ws/mailbox` bridging have zero coupling to HTTP or WebSocket.
  - Phase 1 ships `RelayWSTransport` (`ws-remote-relay/v1` over `wss://` or loopback `ws://127.0.0.1` — unifying Cloudflare Workers, self-hosted Go `ws-remote-relay`, Tailscale Serve HTTPS, Cloudflare Tunnel, reverse proxy, and SSH `-L` port-forward behind one URL) and `LocalDirectTransport` (desktop drawer direct local link). Non-HTTP stream transports (SSH stdio, private TCP/QUIC) remain pluggable via `RemoteTransport` without touching crypto, mailbox, or UI layers.
  - Desktop `Serve` tab centers on a single `[Cloudflare로 로그인 & 자동 연결]` button that drives `wrangler login` browser OAuth → high-entropy `HOST_TOKEN` generation → bundled `ws-remote-relay/v1` Worker + SQLite DO deployment → `HOST_TOKEN` secret injection → `/v1/health` verification with live step progress and zero manual URL/token copy-paste; manual `Worker URL` / `HOST_TOKEN` / self-hosted Go relay / Tailscale / Cloudflare Tunnel / SSH `-L` controls stay available inside a collapsed `고급: 직접 연결 (자가 호스팅 · 사설망 · Tunnel · SSH)` disclosure section sharing the same config schema.
  - Rejected: forcing manual Cloudflare dashboard URL/token copy-paste as the primary UX; coupling E2E crypto or mailbox bridging directly to WebSocket/HTTP frames.
- **Phase 1 direct outbound VAPID Web Push (`(1552)=a`):** PC daemon sends outbound VAPID HTTPS POST directly to the browser push endpoint when the paired device is offline on the relay; relay never holds VAPID secrets; lock-screen copy remains neutral (no session names, board titles, or message plaintext).
- **Internal `ws/mailbox` curated routing with `id:remote-<conv-token>` (`(1553)=c`, `(1556)=a`):** Inbound remote messages inject into target sessions via `ws/mailbox` with sanitized daemon-authored remote provenance (never inheriting `relation: peer` lead authority or Companion advisory note); sessions reply strictly via explicit `mailbox.send(to: "id:remote-<conv-token>")` (normal assistant chat and whiteboard updates never leak remotely). For 1:1 DM turns that end without calling `mailbox.send`, the daemon emits a neutral `turn_ended_no_reply` UI status nudge; for group rooms, silence is explicitly allowed with no warning nudge.
- **One-time QR + copyable text pairing & per-device high-entropy keys (`(1555)=c`):** Provision via 5-minute single-use `ws-pair://v1?...` URI (rendered as inline SVG QR and copyable text) establishing per-device X25519 + XChaCha20-Poly1305 AEAD keys (no master password); revoke with 1.5s hold deleting local daemon keys, revoking `wsremote` client handles, and purging the relay slot (`4001`) immediately.
- **Approved 3-column v2.1 interactive mockup UX & unified `#slot-top-right` drawer (`(1554)=a`, `(1559)=a`, `(1560)=a`, `(1561)=a`, `(1562)=a`, `(1563)=a`, `(1564)=a`, `(1565)=a`, `(1566)=a`, `(1567)=ok`):**
  - Single top-right icon drawer embeds the exact Shared Core used by the Mobile PWA plus desktop-only `Serve`, following the approved 3-column v2.1 interactive mockup (`ai-docs/assets/mockups/261202/remote-chat/index.html`, `develop @ 7a5294b4c`).
  - Session directory metadata carries explicit `dir_name` and `branch_name` so Address Book rows render 2 clean lines (`[harness badge] sessionLabel [exceptional tags]` / `dirName · branchName`), exceptional status tags only (`CLI`, `로컬전용`, `종료됨`; no redundant `원격 노출 ON` pill on remote PCs; compact green dot on local `이 PC` harness badge only), and jargon-free Chat List cards, Active Chat headers, member pills, and message metadata (stripping `1:1`, `1:N`, `로컬`, `Host #0`, `(Hosted)`, `(수동 폴링)`).
  - Left Session Rail supports multi-level drag-and-drop (Workspace headers, Branch/Worktree headers, and Session rows) keeping unbound local sessions `local_only` (Remote Serve OFF, `(1564)=a`), while Column 2 auto-switches to `채팅` on drawer dragover and surfaces the blue dashed `+ 여기에 놓아 새 채팅방 만들기` dropzone and hovered existing-card `이 채팅방에 추가` highlight (`(1567)=ok`).
  - Unbound sessions hide from the chat list immediately while bound stopped sessions stay dimmed at the bottom for read-only history; manual-poll CLI/worker messages display a per-message pending badge until `consumed_by_cli` arrives; client core brokers same-PC and cross-PC group rooms with foreground WS + default one-tap reconnect Flush confirmation (`Auto-Flush` per-room toggle), `event_id` dedupe, `max_hops` cap (default 4), room mute, and per-device IndexedDB storage with QR/text snapshot backup/import.
- **Security, Performance & T0 Compatibility invariants (absorbed from `261118`):**
  - Outbound-only daemon connectivity to relay; zero new daemon listeners and zero reuse of dashboard/LAN/MCP auth privileges by remote clients.
  - All remote mailbox state (`remote-mailbox.sqlite`) and bridge state (`remote-bridge.sqlite`) live in isolated Type 2/3 SQLite sidecars (`ai-docs/manuals/performance.md`); zero network I/O under mailbox store locks; ACK-gated outbox deletion; zero per-request `git` subprocesses.
  - **T0 compatibility (`ai-docs/manuals/release-compatibility.md`):** Disabled by default until configured; zero schema changes to existing mailbox/inbox/registry/tracker/hello/manifest files; old daemons never receive `id:remote-*` handles and existing local `mailbox.send` calls and dashboard views are unaffected.

## Completion Criteria

- Done: All four Phase 1 child tickets (`261202-feat-ws-remote-relay-v1`, `261202-feat-ws-mailbox-remote-peer`, `261202-feat-ws-remote-bridge-engine`, `261202-feat-ws-remote-chat-pwa-and-drawer`) are implemented, verified end-to-end, merged to `develop`, and closed in `.done/`.
- Dropped: Owner retires the Companion Remote initiative in favor of another remote access model.
- Deferred: Phase 2 encrypted file/image push, standalone PWA `<ws:view>` rendering (`(1557)=a`), non-HTTP `RemoteTransport` adapters (SSH stdio, private TCP/QUIC), commercial hosted relay tiers, and native mobile wrapper apps.


## Resolution (2026-12-03)

All four Phase 1 child tickets are implemented, independently reviewed, verified end-to-end, merged to `develop`, and closed in `.done/`:
- `261202-feat-ws-remote-relay-v1` (`c4fb368bd` + hardening `3adf60e05`)
- `261202-feat-ws-mailbox-remote-peer` (`586f9cfab` + hardening `06695f3ae`)
- `261202-feat-ws-remote-bridge-engine` (`2e1934954` + hardening `23da316cf` + race fix `04d23177f` + Sweep 5/7 fixes `ee899cecb`, `ae0a192c5`)
- `261202-feat-ws-remote-chat-pwa-and-drawer` (`2a90f3e5f`)

Deferred Phase 2 items (encrypted file/image push, standalone PWA `<ws:view>`, non-HTTP `RemoteTransport` adapters) remain outside Phase 1 scope per `(1557)=a` and `(1568)=c`.
