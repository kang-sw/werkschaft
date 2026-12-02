---
title: "공용 원격 채팅 PWA 코어 · 대시보드 우상단 드로어(3컬럼 v2.1 · 다단계 드래그 · Cloudflare OAuth Serve)"
parent: 261201-epic-ws-companion-remote
blocked-by:
  - 261202-feat-ws-remote-bridge-engine
---

# Shared Remote Chat PWA Core & Dashboard Top-Right Integrated Drawer (3-Column v2.1, Multi-Level DnD & One-Click OAuth Serve)

## Background

Companion Remote Chat (`261201-epic-ws-companion-remote`) delivers one reusable TypeScript Shared Core UI that runs both as:
1. A standalone installable **Mobile PWA** hosted on the official Werkschaft site (`site/`), supporting iOS 16.4+ and Android Web Push, foreground WebSocket + reconnect cursor Flush, and client-side X25519 + XChaCha20-Poly1305 E2E decryption over `ws-remote-relay/v1`.
2. An integrated **Desktop Dashboard top-right single icon drawer** (`#slot-top-right` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`) reusing the exact same Shared Core plus a desktop-only `Serve` view (one-click Cloudflare OAuth auto-deploy, collapsed advanced direct-URL setup, session remote-binding toggles, 1-time QR/text pairing, and 1.5s hold-to-revoke) and multi-level Left Session Rail drag-and-drop into 1:N group rooms.

**Approved visual reference (3-column v2.1 interactive mockup, owner decision `(1567)=ok`):** `ai-docs/assets/mockups/261202/remote-chat/index.html` (`develop @ 7a5294b4c`, with `app.js`, `mock-api.js`, `styles.css`).

## Decisions

- **Approved 3-column drawer shell + v2.1 UX refinements (`(1562)=a`, `(1567)=ok`):**
  - Keep the 3-column desktop drawer layout (`52px` far-left icon rail `채팅 | 주소록` at top and `PC 추가 | Serve` at bottom, `260px` middle list/directory/Serve panel, and `1fr` active chat timeline); Mobile PWA collapses cleanly to stacked navigation with `Serve` hidden.
  - **Refinement 1 — Clean status signaling (no redundant `원격 노출 ON` pill):** Remove the redundant `원격 노출 ON` pill from remote PC Address Book rows; display status tags **only** for exceptional states (`CLI`, `로컬전용`, `종료됨`). In Address Book under local `이 PC`, indicate `remote_bound` solely via a compact green dot on the harness badge. On the main dashboard Left Session Rail, control `remote_bound` via right-click context menu (or `⋯` trigger, synced with `Serve`) and indicate `remote_bound` via green fill inside Hosted session icons (`#i-hosted`, `#56d364` dark / `#2ea043` light) and a matching compact green dot on non-Hosted (`External CLI` / `Worker`) harness badges; `local_only` never lights the remote indicator.
  - **Refinement 2 — 2-line Address Book session rows & desktop `이 PC` collapse:** Render every Address Book session row in 2 lines using explicit `dir_name` and `branch_name` fields from `261202-feat-ws-remote-bridge-engine` (never parsing labels):
    - Line 1: `[harness badge (+ local remote dot)] sessionLabel [optional exceptional tag: CLI / 로컬전용 / 종료됨]`
    - Line 2: `dirName · branchName` (with repo/branch icons).
    - Keep paired remote PCs expanded by default and local `이 PC` collapsed by default on Desktop Drawer (avoiding duplication with the main Left Session Rail while keeping keyboard/a11y access); Mobile PWA expands all PCs by default.
  - **Refinement 3 — Jargon-free Chat List, Active Chat headers, member pills & message metadata:** Strip internal jargon (`1:1`, `1:N`, `로컬`, `Host #0`, `(Hosted)`, `(수동 폴링)`) from Chat List cards, Active Chat headers, member pills, and message metadata:
    - 1:1 DM shows `dirName · branchName` for local sessions and `hostName · dirName / branchName` for remote sessions.
    - Group rooms show room title + `N명` + member pills/tooltips carrying `dirName · branchName` (and `hostName · dirName` for remote members).
  - **Refinement 4 — Multi-level Left Session Rail drag-and-drop (`(1564)=a`, `(1567)=ok`):** Workspace headers (`.wsbar`), Branch/Worktree headers (`.wthd`), AND Session rows (`.rs`) on the main dashboard Left Session Rail are all draggable (`application/x-ws-drag` payload carrying `kind: 'workspace' | 'branch' | 'session'` and active non-stopped `sessionIds`). Dragging a workspace or branch batch-adds its active sessions while keeping any unbound local session `local_only` (Remote Serve OFF until explicitly toggled by the user).
  - **Refinement 5 — Column 2 (Chat List) drag-detect UX:** Starting a Left Session Rail drag auto-switches Column 2 to `채팅` on drawer dragover, reveals the blue dashed `+ 여기에 놓아 새 채팅방 만들기` drop placeholder at the top of Column 2 (showing the dragged label and session count), and highlights hovered active existing chat cards with `이 채팅방에 추가` (upgrading a 1:1 DM into a group room or adding members to an existing group room), alongside Column 3 timeline/member-bar drop support and an accessible `+ 멤버 추가` picker fallback.
  - Rejected: 2-column drawer hiding Address Book behind `New Chat...`; showing local `이 PC` expanded by default in Desktop Address Book; auto-enabling Remote Serve on drag-and-drop; parsing `dirName`/`branchName` from display labels.

- **One-click Cloudflare OAuth auto-deploy Serve tab + collapsed advanced direct URL (`(1568)=c`):**
  - Primary `Serve` tab centers on a single **`[Cloudflare로 로그인 & 자동 연결]`** one-click OAuth auto-deploy button backed by B3's `/api/remote/serve/cf-deploy/{start,status,cancel}` endpoints, displaying live step progress (preflight → browser OAuth with clickable/copyable URL fallback → deploy Worker + SQLite DO → save `HOST_TOKEN` → `/v1/health` 200 OK → connected) with zero manual URL/token copy-paste, plus clean retry/cancel and actionable missing `node`/`npx` guidance.
  - Collapse manual `Worker URL`, `HOST_TOKEN`, and self-hosted Go `ws-remote-relay` / Tailscale Serve / Cloudflare Tunnel / SSH `-L` (`ws://127.0.0.1`) configuration + `GET /v1/health` test inside an expandable **`고급: 직접 연결 (자가 호스팅 · 사설망 · Tunnel · SSH)`** disclosure section (collapsed by default so non-technical users see the one-click OAuth flow first while advanced/self-hosted users retain full direct-URL control via B3's `PUT /api/remote/serve/config` & `POST /api/remote/serve/health`).
  - Retain one-time `ws-pair://v1` inline SVG QR + copyable text URI with 5-minute countdown, paired device list with 1.5-second hold-to-revoke (`WsHoldConfirm` pattern per `ai-docs/manuals/dashboard-style.md`: pointer + `Space`/`Enter` + `Escape`/`blur`/`pointerleave` cancel + `prefers-reduced-motion: reduce` fallback), and local session remote-exposure toggles synced with the Left Session Rail.
  - Rejected: exposing raw `Worker URL` and `HOST_TOKEN` inputs as the primary uncollapsed setup UX.

- **Single Shared Core TypeScript bundle & dual transport adapters (`(1550)=a`, `(1554)=a`, `(1563)=a`, `(1568)=c`):**
  - Author the Shared Core in TypeScript (`strict: true`, `erasableSyntaxOnly`, `.ts` relative imports per `ai-docs/manuals/frontend-typescript.md`) under `agents-plugin-tool/frontend/src/remote-chat/` with top-level entry `agents-plugin-tool/frontend/src/remote-chat.ts` compiling via `agents-plugin-tool/frontend/build.mjs` into git-ignored `agents-plugin-tool/internal/wsdashboard/assets/generated/remote-chat.mjs` (served lazily via `generatedAsset("remote-chat.mjs")`) and into the standalone `site/` Mobile PWA bundle.
  - Implement two frontend `HostAdapter` implementations matching B3's transport split:
    - `LocalDaemonHostAdapter` (connects to B3's `LocalDirectTransport` at `/api/remote/local/ws` for `이 PC` with zero relay setup).
    - `RemoteRelayHostAdapter` (connects directly to `ws-remote-relay/v1` `/v1/hosts/{hostId}/ws/device?slot={slotId}&after_seq={N}` via `Sec-WebSocket-Protocol: ws-remote-relay.v1, ws-auth.<base64url(slotToken)>`, literal `"ping"`/`"pong"` heartbeats `<= 30s`, client-side X25519 + HKDF-SHA256 + XChaCha20-Poly1305 E2E decryption/encryption, reconnect cursor Flush, and explicit `up_to_seq` ACK).
  - Consume B3's explicit `dir_name` and `branch_name` fields across Address Book, Chat List, Active Chat header, member pills, and group-creation / add-member pickers.

- **Client-device group broker, one-tap Flush, visibility & local persistence (`(1556)=a`, `(1559)=a`, `(1560)=a`, `(1561)=a`, `(1563)=a`, `(1565)=a`, `(1566)=a`):**
  - Unbound local sessions hide from the chat list immediately; bound `stopped` sessions remain dimmed in a bottom read-only archived section (`종료됨 (읽기 전용)`).
  - `+ PC 추가` opens the inbound `ws-pair://v1` pairing modal (QR scan / URI paste) on both desktop and mobile; issuing pairing tokens for this PC lives in `Serve`.
  - Manual-poll (`External CLI` / `Worker`) user messages show a per-message pending badge (`대기열 보관 · 미수신`) until `consumed_by_cli` arrives (`CLI 수신 확인`).
  - Client broker enforces `event_id` idempotency/dedupe, consecutive agent-to-agent `max_hops` cap (default `4`, auto-pause banner with `+4 hops 계속` and room Mute toggle), and neutral 1:1 turn-end divider (`turn_ended_no_reply`, never shown for silent group-room members).
  - Reconnect Flush displays missed group-room agent responses with a top one-tap confirmation bar (`전달하기` / `건너뛰기`) by default, plus a per-room `Auto-Flush` toggle (`(1565)=a`).
  - Persist Hosts, Contacts, Conversations, messages, `event_id` dedupe state, `max_hops`/Mute/Auto-Flush preferences, and delivery receipts locally per device in IndexedDB with one-click QR/text snapshot backup & import (`(1566)=a`).
  - Deferred to Phase 2 (`(1557)=a`): encrypted explicit file/image push UI and standalone PWA `<ws:view>` client rendering.

- **T0 compatibility (`ai-docs/manuals/release-compatibility.md`):**
  - Additive `#slot-top-right` drawer mount, lazy ES module (`remote-chat.mjs`), `wsi18n` keys, and standalone `site/` PWA entry. Touches no existing config manifests, legacy JS globals, or existing dashboard storage shapes; older daemons render `#slot-top-right` empty as before, and clean checkouts without a frontend build continue to compile and pass `go test` via `assets/generated/PLACEHOLDER` (`frontend-typescript.md`).

## Constraints

- Manuals to read and follow before editing:
  - `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go` — strict ESM TypeScript, `erasableSyntaxOnly`, `.ts` relative imports, `npm run verify`, tracked `generatedAssetFrom` test, never commit generated files other than `PLACEHOLDER`)
  - `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/` — borderless Material tonal surface ladder, `--wb-*` dark/light tokens, 1.5s hold-to-revoke with `prefers-reduced-motion: reduce`, scoped CSS class prefix so `TestCSSClassesDoNotCollideAcrossModules` passes)
  - `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/` — `## Frontend Minimal Updates`: key-based DOM patching instead of full `innerHTML` rebuilds on message arrival, zero idle frame scheduling, `transform`/`opacity`-only motion, batch writes before layout reads)
  - `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Localization (`wsi18n`): register all new dashboard UI strings across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`) and verify `go test ./internal/wsi18n/...`.
- Approved visual reference: `ai-docs/assets/mockups/261202/remote-chat/index.html` (`develop @ 7a5294b4c`). Verification must compare rendered desktop drawer (dark & light) and mobile PWA captures side-by-side against this approved 3-column v2.1 interactive mockup.

## Phases

### Phase 1: Shared Core TypeScript UI, Desktop `#slot-top-right` Integrated Drawer (v2.1 + Multi-Level DnD + One-Click OAuth Serve), and Official-Site Installable Mobile PWA

1. **Shared Core, E2E WebCrypto & Client Broker (`agents-plugin-tool/frontend/src/remote-chat/`, `agents-plugin-tool/frontend/src/remote-chat.ts`):**
   - Implement `HostAdapter` with `LocalDaemonHostAdapter` (consuming B3's `LocalDirectTransport` at `/api/remote/local/ws`) and `RemoteRelayHostAdapter` (speaking `ws-remote-relay/v1` with `Sec-WebSocket-Protocol` auth, literal `"ping"`/`"pong"`, X25519 + HKDF-SHA256 + XChaCha20-Poly1305 E2E crypto, reconnect `?after_seq=` Flush, and explicit `up_to_seq` ACK).
   - Implement IndexedDB persistence for Hosts, Contacts, Conversations (1:1 DM & Group Rooms), messages, `event_id` dedupe, `max_hops` (= 4) / Mute / `Auto-Flush` state, per-member delivery receipts (`queued`, `delivered_to_mailbox`, `consumed_by_cli`, `turn_ended_no_reply`), and QR/text snapshot backup/import.
   - Implement the approved 3-column v2.1 layout (`rc-*` scoped CSS classes, key-based incremental DOM patching per `performance.md`) consuming explicit `dir_name` & `branch_name` session metadata with all five `(1567)=ok` refinements (exceptional-only tags, 2-line Address Book rows with desktop `이 PC` collapsed, jargon-free cards/headers/member pills, multi-level DnD payload handling, and Column 2 drag-detect auto-switch + blue dashed new-room dropzone + existing-card drop highlight).
2. **Desktop Dashboard `#slot-top-right` Drawer, Left Session Rail Integration & `Serve` Tab (`agents-plugin-tool/internal/wsdashboard/`, `agents-plugin-tool/internal/wsi18n/`):**
   - Mount single top-right icon trigger with unread badge in `#slot-top-right` (`assets/dashboard.tmpl`) and lazy-load `generatedAsset("remote-chat.mjs")` (with tracked `generatedAssetFrom` unit test).
   - Add Left Session Rail multi-level drag-and-drop (`.wsbar` workspace, `.wthd` branch/worktree, `.rs` session rows — batch-adding active sessions as `local_only` with Serve OFF), right-click / `⋯` remote-exposure toggle, and `remote_bound` visual indicators (Hosted `#i-hosted` green fill, non-Hosted compact green dot).
   - Implement desktop-only `Serve` tab centered on **`[Cloudflare로 로그인 & 자동 연결]`** one-click OAuth auto-deploy with live step progress (cancel/retry/URL fallback/missing `node` guidance), collapsed **`고급: 직접 연결 (자가 호스팅 · 사설망 · Tunnel · SSH)`** disclosure for direct URL + `HOST_TOKEN` + `/v1/health`, one-time `ws-pair://v1` inline SVG QR + copyable URI + 5m timer, 1.5s hold-to-revoke (`WsHoldConfirm` + `prefers-reduced-motion: reduce`), and synced local session toggles.
   - Add all dashboard remote-chat labels to all 11 `internal/wsi18n/tables/*.json` files.
3. **Standalone Installable Mobile PWA (`site/`):**
   - Wire `frontend/build.mjs` to emit the standalone Shared Core PWA bundle alongside `assets/generated/remote-chat.mjs` and mount the installable PWA entry under `site/` (Web App Manifest, Service Worker handling RFC 8291 neutral Web Push notifications and client focus/open routing, offline shell cache, and stacked mobile viewport with `Serve` hidden).
4. **Verification expectations:**
   - Frontend TypeScript & unit tests: `npm run verify` and `node build.mjs --check` in `agents-plugin-tool/frontend/` (covering client E2E crypto vectors matching B3, group broker `event_id` dedupe, `max_hops` pause/continue, one-tap Flush vs `Auto-Flush`, multi-level DnD batch-add preserving `local_only`, and key-based DOM update cost assertions).
   - Go dashboard & i18n tests: `go test -race ./internal/wsdashboard/... ./internal/wsi18n/...` including `TestCSSClassesDoNotCollideAcrossModules`, `TestRailMarkupHostedSessions`, `generatedAssetFrom` loading test, and `GOOS=windows go vet ./...`.
   - Live Chromium browser tests verifying:
     - Desktop Drawer open/close via `#slot-top-right`, 3-column layout, desktop `이 PC` collapsed by default, 2-line Address Book rows with explicit `dir_name · branch_name`, and exceptional-only tags (no `원격 노출 ON` pill on remote rows; zero `1:1`/`1:N`/`로컬`/`Host #0`/`(Hosted)`/`(수동 폴링)` jargon).
     - Multi-level Left Session Rail drag-and-drop (workspace, branch, and session drags): Column 2 auto-switches to `채팅`, blue dashed `+ 여기에 놓아 새 채팅방 만들기` dropzone appears, hovering an existing card shows `이 채팅방에 추가`, dropping upgrades DM or adds to group while keeping unbound local sessions `local_only` (Serve OFF).
     - `Serve` tab primary `[Cloudflare로 로그인 & 자동 연결]` OAuth progress/cancel/error flow, collapsed `고급: 직접 연결 (자가 호스팅 · 사설망 · Tunnel · SSH)` expansion & `/v1/health` check, one-time QR/URI generation, and 1.5s hold-to-revoke (pointer + keyboard + reduced-motion).
     - Mobile PWA viewport (`390×844`): stacked navigation, `Serve` hidden, inbound `ws-pair://v1` pairing, E2E decryption, manual-poll pending → `consumed_by_cli` badge transition, neutral 1:1 turn-end notice, and reconnect one-tap Flush bar.
     - Side-by-side visual capture comparison (Desktop dark/light + Mobile PWA) against the approved 3-column v2.1 interactive mockup (`ai-docs/assets/mockups/261202/remote-chat/index.html`, `develop @ 7a5294b4c`).
