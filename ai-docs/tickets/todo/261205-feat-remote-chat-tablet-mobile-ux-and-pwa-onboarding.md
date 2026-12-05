---
title: "원격 채팅 태블릿(PC 공용)·모바일 2레이아웃 개편, Scan-to-Open QR 온보딩 및 UX 하드닝"
related:
  261201-epic-ws-companion-remote: extends shipped Phase 1 foundation
  261202-feat-ws-remote-chat-pwa-and-drawer: redesigns UI shell, drawer geometry, QR onboarding, and hardens UX gaps
  261202-feat-ws-remote-bridge-engine: adds optional custom PWA origin override and HTTPS #pair= URL payload alongside ws-pair://v1
  261203-feat-ws-remote-cf-verify-and-worker-teardown: preserves Cloudflare verify, disconnect, and worker teardown flows in redesigned Serve pane
---

# Remote Chat Tablet (PC Shared) & Mobile Two-Layout Redesign, Scan-to-Open QR Onboarding, and UX Hardening

## Background

Phase 1 of Companion Remote Chat (`261201-epic-ws-companion-remote`) landed end-to-end E2EE messaging, Cloudflare/Go blind relays, the static PWA shell (`site/remote/`), and the desktop `#slot-top-right` drawer. However, dogfooding and code review uncovered three major usability blockers before mobile field testing:

1. **QR onboarding friction:** The Serve QR currently encodes a raw `ws-pair://v1?...` custom-scheme URI rather than an HTTPS PWA launch link, so scanning with a phone camera cannot open the hosted PWA directly. Users must manually open the PWA URL first and paste or rescan the URI inside a modal.
2. **Rigid desktop footprint and cramped UI:** The desktop drawer forces a fixed almost-full-height overlay (`height = 100vh - 74px`) with a `640px` minimum width and rigid `52px + 260px + flex` columns, wrapping text-pill headers, a barren top-aligned empty state, and Serve forms crammed into the `260px` middle column.
3. **Four concrete Phase 1 UX gaps:** Broker `gap_detected` events are never surfaced to users; standalone mobile theme toggles do not persist across reloads or sync `<meta name="theme-color">`; service-worker registration failures are silently swallowed; and mobile/desktop bootstrap failures collapse into generic retry text regardless of cause.

This ticket replaces the ad-hoc desktop/mobile chrome with a unified two-layout (`tablet` + `mobile`) architecture driven by declarative `hostCapabilities`, upgrades QR pairing to Scan-to-Open HTTPS `#pair=...` links backed by the official static PWA host (with custom URL override), and closes all four diagnosed UX gaps.

## Approved Visual Reference

- **Interactive HTML Mockup (approved by owner `(2295)=ok`):** `ai-docs/assets/mockups/261205/remote-chat-tablet-mobile/index.html` (with companion `styles.css`, `mock-api.js`, and `app.js`, merged to `develop` in `ca5c1002ad864edbcefbf7a46e258a09f5c2f1b4`).
- Verification MUST capture live Chromium screenshots across Desktop Daemon Drawer, Tablet PWA, and Mobile PWA (covering empty state, active conversation, retention-gap banner, Serve pane, and both Dark and Light themes) and compare them side by side against this tracked mockup.

## Decisions

### 1. Official Static HTTPS PWA Hosting + Optional Custom URL Override (`(2292)=a`)
- **Decision:** Keep the static PWA hosted on the official HTTPS GitHub Pages path `https://kang-sw.github.io/werkschaft/remote/` (built via `node build.mjs --target=site` into `site/remote/` and deployed by `.github/workflows/pages.yml`), and add an optional **Custom PWA Host URL override** (`pwa_origin`) in the daemon's Serve configuration with a one-click reset back to the official default.
- **Validation:** `pwa_origin`, when non-empty, must parse as an `https://` URL (or `http://127.0.0.1` / `http://localhost` for local E2E/dev testing when explicitly validated by the same local-loopback helper used by relay tests), stripped of trailing query/fragment and normalized to a clean base directory URL without credentials. Empty string resolves to `https://kang-sw.github.io/werkschaft/remote/`.
- **Rejected alternatives:**
  - Serving PWA static assets from the Cloudflare Relay Worker — couples stateless relay infrastructure to frontend UI releases and complicates Wrangler deployment.
  - Self-hosting only with no official default — breaks zero-setup mobile onboarding.

### 2. Scan-to-Open HTTPS `#pair=...` QR Deep Link with Full `ws-pair://v1` Compatibility (`(2293)=a`)
- **Decision:** Generate QR codes using an HTTPS Scan-to-Open URL whose fragment carries the pairing payload:
  ```text
  <normalized-pwa-origin>/#pair=<base64url-unpadded(ws-pair://v1?relay=...&host=...&pk=...&code=...&name=...)>
  ```
  - Because `#pair=...` stays strictly in the URL fragment, the one-time pairing code and host public key are never transmitted to static-host HTTP logs, CDNs, or `Referer` headers.
  - On PWA boot (`agents-plugin-tool/frontend/src/remote-chat.ts`), detect `#pair=...` in `window.location.hash`, **immediately clear the fragment via `window.history.replaceState(null, "", window.location.pathname + window.location.search)`** before any network call, decode and validate the inner `ws-pair://v1?...` URI, and enter the pairing confirmation/connect flow directly.
  - Both Go `ParsePairURI` (`internal/wsremote/pairing.go`) and the TypeScript pairing URI parser MUST continue accepting legacy raw `ws-pair://v1?...` strings AND the new `https://.../#pair=...` URL form seamlessly (for manual paste, older clients, and existing tests).
  - Daemon pairing API responses preserve the existing `uri` (`ws-pair://v1?...`) field unchanged and add additive `pwa_pair_url` and `pwa_origin` fields; the daemon's QR SVG encodes `pwa_pair_url`.
- **Rejected alternatives:**
  - Keeping raw `ws-pair://v1?...` QR payloads only — mobile OS cameras cannot launch a web PWA from an unregistered custom URI scheme.
  - Passing credentials in a query string (`?pair=...`) — exposes one-time codes and host keys to HTTP server logs and `Referer` headers.

### 3. Strictly Two Visual Layouts (`tablet` | `mobile`) + Orthogonal `hostCapabilities` (`(2294)`, `(2295)=ok`)
- **Decision:** Separate visual layout selection (`"tablet"` vs `"mobile"`) from host environment features via a declarative capability contract instead of branching layout structure on `desktop` vs `mobile`:
  ```ts
  export type RemoteLayoutMode = "tablet" | "mobile";

  export interface RemoteHostCapabilities {
    serve: boolean;             // Desktop daemon drawer: true; standalone PWA: false
    railDragDrop: boolean;      // Desktop daemon drawer: true; standalone PWA: false
    closeDrawer: boolean;       // Desktop daemon drawer: true; standalone PWA: false
    pwaOriginOverride: boolean; // Desktop daemon drawer: true; standalone PWA: false
  }
  ```
  - **Desktop Daemon Drawer** renders the `"tablet"` layout component with `{ serve: true, railDragDrop: true, closeDrawer: true, pwaOriginOverride: true }`.
  - **Standalone PWA** selects `"tablet"` at viewport width `>= 768px` and `"mobile"` at `< 768px`, with `{ serve: false, railDragDrop: false, closeDrawer: false, pwaOriginOverride: false }`.
  - **Desktop Drawer Geometry & Left Session Rail Preservation:**
    - Scope drawer width to `min(820px, calc(100vw - var(--rail-w, 248px) - 24px))` (removing the rigid `min-width: 640px` that collided with the rail on medium windows).
    - Anchor the drawer backdrop/scrim to the right of the left Dashboard Session Rail (`left: calc(var(--rail-w, 248px) + 8px)` when the rail is visible) so the entire left Session Rail stays un-dimmed, unobstructed, and directly draggable into the drawer to start 1:1 DMs or add members to group rooms. Clicking the scrim dismisses the drawer; `Escape` and `Alt+R` continue to toggle cleanly.
    - Anchor the global drawer close button (`×`) at the top-right corner of the drawer with reserved right padding on right-pane headers so it never collides with middle-column actions or disappears in Serve/Empty views.
  - **Tablet 3-Column Composition (Desktop Drawer & Tablet PWA):**
    - `52px` slim icon rail (Chats, Address Book, Serve when `capabilities.serve`, utility icons) + `248px` middle pane + flexible right pane.
    - When `capabilities.serve` is enabled and Serve is active, split Serve cleanly across the 3-column geometry: paired devices and local session remote-exposure toggles in the `248px` middle column; Scan-to-Open QR SVG, copyable link/URI, Custom PWA Host URL override/reset, and Cloudflare OAuth/verify/disconnect/teardown controls in the flexible right pane.
    - Clicking a session in Address Book immediately opens/focuses its 1:1 DM in the right pane while keeping the Address Book tab active in tablet mode (avoiding a stranded selection next to an empty pane).
    - Center the Empty State vertically and horizontally in the right pane with clear onboarding guidance and action triggers.
  - **Mobile 3-Tier Vertical Push/Pop Messenger (`< 768px`):**
    - Thin top titlebar header + scrollable main content + bottom safe-area tab bar (`Chats`, `Address Book`, `Settings`).
    - Opening a conversation (from Chats or Address Book) pushes a dedicated full-screen active-chat view (top bar with Back button + compact actions, message timeline, auto-growing bottom composer); Back pops cleanly to the list.
  - **Design System Alignment:** Follow `ai-docs/manuals/dashboard-style.md` borderless Material tonal surfaces and canonical `--wb-*` CSS tokens; replace wrapping text-pill header rows with compact icon actions and remove hardcoded internal shadows/radii.
- **Rejected alternatives:**
  - Maintaining three separate layouts (Desktop, Tablet, Mobile) — duplicates UI maintenance and diverges desktop/tablet UX unnecessarily.
  - Moving Remote Chat to a detached browser window — breaks direct drag-and-drop from the dashboard's left Session Rail.

### 4. Phase 1 UX Gap Hardening
- **Decision:** Close all four concrete UX defects identified in the `develop` code audit:
  1. **Visible `gap_detected` Retention-Gap Banner:** Subscribe to broker `gap_detected` events in the UI shell/chat controller and render a dismissible inline banner above the conversation timeline explaining that missed messages expired from relay retention, with a reload/sync hint.
  2. **Persistent Mobile Theme & Chrome Sync:** Persist standalone PWA theme changes (`light` / `dark`) to `localStorage` on toggle (matching startup restoration in `site/remote/index.html`) and update `<meta name="theme-color">` dynamically so browser/PWA status bars stay synchronized across toggles and reloads.
  3. **Explicit Service-Worker Registration Error Notice:** Stop silently ignoring `navigator.serviceWorker.register('./sw.js')` rejections in `site/remote/index.html`; record and display a non-blocking notice in the PWA UI explaining that offline caching and push notifications are unavailable in the current browser context.
  4. **Typed Bootstrap / Load Error States:** Classify and surface distinct, localized recovery messages for (a) IndexedDB/storage failures, (b) offline/network module fetch failures, and (c) runtime initialization errors in both `site/remote/index.html` and `dashboard-remote-chat.js`.

### 5. Compatibility Tier: T0 Transparent
- **Verdict:** **T0 transparent** across every cross-version surface touched:
  - **Bridge store / Serve config (`pwa_origin`):** Additive optional column/field defaulting to `""` (resolved to `https://kang-sw.github.io/werkschaft/remote/`). Older daemon binaries ignore unknown JSON fields and unused nullable/defaulted SQLite columns without failing or overwriting existing serve config fields.
  - **Dashboard HTTP API (`/api/remote-chat/...`):** Additive optional JSON fields (`pwa_pair_url`, `pwa_origin`) while preserving existing `uri` (`ws-pair://v1?...`) and all existing Cloudflare verify/disconnect/teardown endpoints unchanged.
  - **Pairing URI format:** Additive parser support for `https://.../#pair=...` while retaining full `ws-pair://v1?...` compatibility.
  - **Relay protocol (`ws-remote-relay/v1`):** Zero wire, Durable Object, or HTTP schema changes.

## Constraints

- **Implementation Conventions (read manuals before editing covered paths):**
  - `ai-docs/manuals/dashboard-style.md` (dashboard/whiteboard tonal surface system, canonical `--wb-*` tokens, dark/light parity)
  - `ai-docs/manuals/frontend-typescript.md` (TypeScript authoring, `build.mjs` bundles for both dashboard and `--target=site`, generated asset discipline)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, no wall-clock sleeps)
  - `ai-docs/manuals/performance.md` (memory-first state, zero extra file ops on interactive paths)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification across bridge store and HTTP payloads)
  - `ai-docs/manuals/ws-mcp.md` (dashboard asset embedding and launcher expectations)
- **File size & hygiene:** Every non-exempt source file MUST stay strictly under `40,960 B` (`40 KiB`), LF-only line endings. Split new styles/renderers cleanly across modular files under `agents-plugin-tool/frontend/src/remote-chat/` rather than bloating `ui-styles.ts` or `ui-shell.ts`. Never edit `.gitattributes`.
- **i18n completeness:** Any new `wsi18n` keys added for the desktop drawer, Serve PWA origin override, retention-gap banner, SW error notice, or typed bootstrap errors MUST be added across all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`) and pass `go test ./internal/wsi18n/...`.
- **Out of scope (deferred to separate Phase 2 follow-up tickets):** File/image attachments, voice messages, `<ws:view>` rich rendering inside Remote Chat PWA, backup QR SVG export, and physical iOS/Android APNs/FCM push field verification.

## Phases

### Phase 1: Daemon Custom PWA Origin Override & Scan-to-Open HTTPS `#pair=` Pairing Contract

Implement the additive T0 backend contract for official + custom PWA origin resolution and Scan-to-Open `#pair=...` QR/URL generation while preserving full `ws-pair://v1?...` compatibility.

- **Scope:**
  - Define canonical default constant `DefaultPWAOrigin = "https://kang-sw.github.io/werkschaft/remote/"` and URL validator/normalizer in `internal/wsremote` (accepting `https://` URLs and loopback `http://127.0.0.1` / `http://localhost` for local tests; rejecting non-HTTPS schemes, credentials, queries, or fragments).
  - Persist optional `pwa_origin` override in `BridgeStore` (additive T0 schema migration with default `""`, returning both stored override and resolved effective `pwa_origin` in serve status).
  - Expose additive Serve config endpoint / payload support in `internal/wsdashboard/remote_chat_routes.go` to read, update, and reset `pwa_origin` (empty string resets to `DefaultPWAOrigin`).
  - Add `FormatPWAPairURL(pwaOrigin, pairURI string) (string, error)` and extend `ParsePairURI` in `internal/wsremote/pairing.go` to accept both raw `ws-pair://v1?...` and `https://.../#pair=<base64url>` inputs (rejecting malformed base64/fragments or mismatched schemes).
  - Update `PairingManager.Create` and the pairing HTTP response to keep `uri` (`ws-pair://v1?...`) unchanged, return additive `pwa_pair_url` and `pwa_origin`, and generate the QR SVG from `pwa_pair_url`.
- **Verification:**
  - `go test -race ./internal/wsremote/... ./internal/wsdashboard -run '^(TestRemote|TestPairing|TestBridgeStore)'`
  - Unit tests covering default vs custom `pwa_origin` persistence & reset, URL validation rejections, `FormatPWAPairURL` + `ParsePairURI` round-trip for both `#pair=...` and legacy `ws-pair://v1?...`, QR payload verification, and T0 backward-compatibility on pre-migration `BridgeStore` DBs.
  - `GOOS=windows go vet ./...` inside `agents-plugin-tool/`.

### Phase 2: Two-Layout (`tablet` | `mobile`) UI Redesign, Desktop Drawer Geometry, PWA Hardening & Visual Verification

Rebuild the shared Remote Chat frontend (`agents-plugin-tool/frontend/src/remote-chat/`), desktop drawer shell (`dashboard-remote-chat.css/.js`), and static PWA bootstrap (`site/remote/index.html`, `remote-chat.ts`) to match the approved mockup (`ai-docs/assets/mockups/261205/remote-chat-tablet-mobile/index.html`) and close all four Phase 1 UX gaps.

- **Scope:**
  - Introduce `RemoteLayoutMode` (`"tablet"` | `"mobile"`) and `RemoteHostCapabilities` (`{ serve, railDragDrop, closeDrawer, pwaOriginOverride }`) across the shared TypeScript client; retire old rigid 3-column desktop-only width rules and wrapping text-pill headers.
  - Refactor desktop drawer CSS/controller (`dashboard-remote-chat.css`, `dashboard-remote-chat.js`): responsive width `min(820px, calc(100vw - var(--rail-w, 248px) - 24px))`, scrim anchored right of the left Session Rail so rail drag-and-drop stays unobstructed, outside-scrim click dismissal, global top-right `×` close button, and smooth transitions honoring `prefers-reduced-motion`.
  - Implement Tablet 3-column layout (`52px` rail + `248px` middle + flex right pane) shared identically by Desktop Daemon Drawer and Tablet PWA (`>= 768px`), including the split Serve pane (middle: paired devices & local session exposure switches; right: Scan-to-Open QR SVG, copyable link/URI, Custom PWA Host URL override + Reset, and existing Cloudflare OAuth/verify/disconnect/teardown flows), immediate Address Book 1:1 DM open/focus, and centered Empty State card.
  - Implement Mobile 3-tier vertical push/pop messenger (`< 768px`): thin top titlebar, scrollable view, bottom safe-area tab bar (`Chats`, `Address Book`, `Settings`), and push/pop active chat screen with auto-growing composer.
  - Implement Scan-to-Open `#pair=...` ingestion in `remote-chat.ts` with immediate `history.replaceState` fragment scrubbing before any network request, plus dual-format paste support (`#pair=...` and `ws-pair://v1?...`) in the Add PC modal.
  - Close all 4 Phase 1 UX gaps:
    1. Dismissible `gap_detected` retention-gap banner in the active chat timeline.
    2. `localStorage` persistence of standalone PWA theme + dynamic `<meta name="theme-color">` updates.
    3. Non-blocking UI notice when `navigator.serviceWorker.register('./sw.js')` fails in `site/remote/index.html`.
    4. Typed, localized bootstrap error classification (storage/IndexedDB vs network/offline vs initialization) in `site/remote/index.html` and `dashboard-remote-chat.js`.
  - Update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` and rebuild both dashboard bundles (`node build.mjs`) and static site bundle (`node build.mjs --target=site`).
  - Split CSS/UI modules as needed so every touched file remains strictly `< 40,960 B`.
- **Verification:**
  - `cd agents-plugin-tool/frontend && npm run verify && node build.mjs && node build.mjs --target=site` (including new unit tests for `hostCapabilities` rendering, `#pair=` parsing + hash scrub, `gap_detected` banner, theme persistence, SW failure notice, and typed bootstrap errors).
  - `go test -race ./internal/wsi18n/... ./internal/wsdashboard -run '^(TestRemoteChat|TestRemoteSessionDirectory|TestRemoteLifecycle|TestRemoteTeardown|TestRemoteVerify|TestRemotePair)'`
  - Headless Chromium browser acceptance (`TestRemoteChatBrowser`, `TestRemoteChatE2EBrowser`, `TestRemoteChatShortcut`) covering Desktop Drawer (rail unobstructed & draggable, scrim dismiss, split Serve + custom PWA URL override), Tablet PWA (`>= 768px`), Mobile PWA (`< 768px` push/pop, theme persistence across reload, `#pair=` auto-ingest + hash cleared, `gap_detected` banner), and Dark/Light themes — with side-by-side visual verification screenshots compared against `ai-docs/assets/mockups/261205/remote-chat-tablet-mobile/index.html`.
  - `GOOS=windows go vet ./...` inside `agents-plugin-tool/`.
