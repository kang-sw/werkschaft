---
title: "공용 원격 채팅 PWA 코어 · 대시보드 우상단 드로어(1:N 단톡방 · Serve · 가이드 릴레이)"
parent: 261201-epic-ws-companion-remote
blocked-by:
  - 261202-feat-ws-remote-bridge-engine
---

# Shared Remote Chat PWA Core & Dashboard Top-Right Integrated Drawer (1:N Hub, Serve & Guided Relay)

## Background

Companion Remote Chat (`261201-epic-ws-companion-remote`) delivers one reusable TypeScript Shared Core UI that runs both as:
1. A standalone installable **Mobile PWA** hosted on the official Werkschaft site (`site/`), supporting iOS 16.4+ and Android Web Push, foreground WebSocket + reconnect cursor Flush, and client-side X25519 + XChaCha20-Poly1305 E2E decryption.
2. An integrated **Desktop Dashboard top-right single icon drawer** (`#slot-top-right` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`) reusing the exact same Shared Core plus a desktop-only `Serve` view (session remote-binding toggles, 1-time QR/text pairing, 1.5s hold-to-revoke, and Deploy-to-Cloudflare Guided Relay setup) and local session drag-and-drop into 1:N group rooms.

Initial interactive mockup (v1): `ai-docs/assets/mockups/261202/remote-chat/index.html` (to be revised to the finalized 3-column drawer + session-rail green-fill v2 mockup).

## Decisions

- **3-column drawer shell + desktop Address Book layering + session-rail remote indicator (`(1562)=a`):**
  - Keep the narrow far-left navigation rail (`Chat | Address Book` at top; `+ Add PC` and desktop-only `Serve` at bottom), middle active conversation list / Address Book panel, and right active chat timeline; mobile PWA collapses cleanly to stacked navigation.
  - On Desktop Drawer's `Address Book`, expand paired remote PCs by default and keep the local PC (`Host #0`) section collapsed by default (or via `+ Add Member` / drag-and-drop) to avoid duplicating the main dashboard session rail while preserving a keyboard/a11y entry point.
  - Control per-session remote exposure (`remote_bound`) from the main dashboard session rail's right-click context menu (alongside `Serve`), visually indicating `remote_bound` sessions via green fill inside Hosted session icons (`#56d364` / theme green) and a matching green remote badge on non-Hosted (`External CLI` / `Worker`) session icons; local-only group membership (`local_only`) never lights the remote indicator.
  - Rejected: 2-column drawer hiding Address Book behind `New Chat...`; showing local sessions expanded by default in Desktop Address Book.

- **Layer separation for local drag-and-drop vs remote `Serve` (`(1564)=a`):** Dragging an unbound local session into a Desktop Drawer group room joins it as local-only (leaving `Serve` remote exposure OFF until explicitly toggled by the user).
  - Rejected: auto-enabling `Serve` remote binding on drag-and-drop.
- **One-tap confirmation Flush for missed group room messages (`(1565)=a`):** When Mobile PWA reconnects and flushes missed agent responses in a group room, display them in the timeline and show a top one-tap confirmation bar (`Forward N missed messages`) by default, with a per-room `Auto-Flush` toggle.
  - Rejected: immediate unconditional auto-flush on app open.
- **Phase 1 device-local Address Book & room metadata (`(1566)=a`):** Store Hosts, Contacts, and Group Room definitions locally per device in IndexedDB with one-click QR/text snapshot export-import; defer cross-device encrypted metadata sync.
  - Rejected: Phase 1 automatic multi-device encrypted room-list sync through the local daemon.

- **Single Shared Core reused in Mobile PWA and `#slot-top-right` drawer (`(1550)=a`, `(1554)=a`):** One TypeScript module (`agents-plugin-tool/frontend/`) compiles into both the dashboard bundle (`generated_assets.go`) and the standalone `site/` Mobile PWA bundle; `Serve` is desktop-drawer-only.
- **Telegram-style `m PC : n Session` Address Book + visibility rules (`(1553)=c`, `(1559)=a`, `(1560)=a`, `(1561)=a`):**
  - Unbound local sessions hide from the chat list immediately; bound `Stopped` sessions remain dimmed in a bottom archived section for read-only history (`(1559)=a`).
  - `+ Add PC / Device` opens the inbound pairing modal (QR scan / `ws-pair://v1` URI paste) on both desktop and mobile; issuing tokens for this PC lives in `Serve` (`(1560)=a`).
  - Manual-poll (`External CLI` / `Worker`) messages show an explicit per-message pending badge (`대기열 보관 / 미수신`) until `consumed_by_cli` arrives (`(1561)=a`).
- **Unified client-device broker for 1:N & cross-PC group rooms (`(1563)=a`):**
  - Shared Core owns the Address Book, 1:1 DMs, and group rooms across `Host #0` (`local-daemon`) and paired `remote-relay` PCs using `conv_id` routing.
  - Desktop drawer supports dragging local sessions from the dashboard's left session rail into a new or existing group room (with accessible `+ Add Member` picker fallback).
  - Enforces `event_id` idempotency/dedupe, consecutive agent-to-agent `max_hops` cap (default `4`, auto-pause with `+4 hops` continue button), and room Mute toggle.
- **1:1 neutral turn-end status nudge (`(1556)=a`):** Display a neutral inline status notice when a 1:1 DM session finishes a turn without calling `mailbox.send`; never show a warning nudge for silent members in group rooms.
- **Guided Deploy-to-Cloudflare Setup & 1.5s hold-to-revoke (`(1551)=a`, `(1555)=c`):** Desktop `Serve` tab provides step-by-step Deploy-to-Cloudflare button, Worker URL / token paste + live `/v1/health` verification, one-time QR + copyable text URI issuance, and 1.5-second hold-to-revoke (pointer + Space/Enter + Escape/blur/leave cancel + reduced-motion fallback per `dashboard-style.md`).
- **Deferred to Phase 2 (`(1557)=a`):** Encrypted explicit file/image push UI and standalone PWA `<ws:view>` client rendering.

## Constraints

- Manuals to read and follow before editing:
  - `ai-docs/manuals/frontend-typescript.md` (TypeScript authoring under `agents-plugin-tool/frontend/`, esbuild pipeline -> `generated_assets.go`)
  - `ai-docs/manuals/dashboard-style.md` (borderless tonal hierarchy, dark/light tokens, 1.5s hold-to-revoke, reduced-motion, no CSS class collisions across modules)
  - `ai-docs/manuals/performance.md` (`## Frontend Minimal Updates`)
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/testing.md`
- This ticket must remain in `todo/` until the approved 3-column v2 mockup under `ai-docs/assets/mockups/261202/remote-chat/` is linked as the visual verification reference and `261202-feat-ws-remote-bridge-engine` lands.

## Phases

### Phase 1: Shared Core TypeScript UI, Desktop `#slot-top-right` Integrated Drawer (`Serve` + Drag-and-Drop 1:N Hub), and Official-Site Installable Mobile PWA

1. **Shared Core & Client Broker (`agents-plugin-tool/frontend/remote-chat/`):**
   - Implement `HostAdapter` (`LocalDaemonHostAdapter` for `Host #0` + `RemoteRelayHostAdapter` for WebCrypto/X25519+XChaCha20-Poly1305 E2E foreground WS + reconnect Flush + ACK).
   - Implement IndexedDB persistence for Hosts, Contacts, Conversations (1:1 DM & Group Rooms), messages, `event_id` dedupe, `max_hops`/Mute state, and per-member delivery receipts (`queued`, `delivered_to_mailbox`, `consumed_by_cli`, `turn_ended_no_reply`).
   - Implement the finalized 3-column drawer layout (far-left icon rail `Chat | Address Book` + bottom `+ | Serve`, middle list/directory, right timeline) with responsive stacked navigation in Mobile PWA, plus session-rail right-click remote toggle and Hosted green-fill / non-Hosted green-badge remote indicator.
2. **Desktop Dashboard `#slot-top-right` Drawer (`agents-plugin-tool/internal/wsdashboard/`):**
   - Mount single icon trigger with unread badge in `#slot-top-right`.
   - Wire dashboard left session rail drag-and-drop into drawer rooms + desktop-only `Serve` view (session bindings, 1-time QR/text pairing, 1.5s hold-to-revoke, Deploy-to-Cloudflare Guided Setup).
3. **Standalone Mobile PWA (`site/`):**
   - Build and mount installable PWA entry (Web App Manifest, Service Worker with RFC 8291 Web Push notification handler + focus/open routing, offline shell cache) sharing the exact Shared Core bundle.
4. **Verification expectations:**
   - TypeScript typecheck/build + `go test ./internal/wsdashboard/...` including `TestCSSClassesDoNotCollideAcrossModules` and `TestRailMarkupHostedSessions`.
   - Live Chromium browser tests verifying Desktop Drawer open/close, local 1:N drag-and-drop group room creation + broadcast + hop-cap pause, `Serve` pairing/1.5s revoke, Mobile PWA viewport pairing/Flush/decryption, and side-by-side visual parity against the approved 2-column v2 mockup.
