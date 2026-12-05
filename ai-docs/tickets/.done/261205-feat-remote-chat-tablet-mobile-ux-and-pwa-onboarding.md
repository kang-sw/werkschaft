---
title: "원격 채팅 태블릿(PC 공용)·모바일 2레이아웃 개편, Scan-to-Open QR 온보딩 및 UX 하드닝"
related:
  261201-epic-ws-companion-remote: extends shipped Phase 1 foundation
  261202-feat-ws-remote-chat-pwa-and-drawer: redesigns UI shell, drawer geometry, QR onboarding, and hardens UX gaps
  261202-feat-ws-remote-bridge-engine: adds optional custom PWA origin override and HTTPS #pair= URL payload alongside ws-pair://v1
  261203-feat-ws-remote-cf-verify-and-worker-teardown: preserves Cloudflare verify, disconnect, and worker teardown flows in redesigned Serve pane
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8596c15474161194
sage-review-completeness-reviewed: 8596c15474161194
completed: 2026-12-05
---

# Remote Chat Tablet (PC Shared) & Mobile Two-Layout Redesign, Scan-to-Open QR Onboarding, and UX Hardening

## Background

Phase 1 of Companion Remote Chat (`261201-epic-ws-companion-remote`) landed end-to-end E2EE messaging, Cloudflare/Go blind relays, the static PWA shell (`site/remote/`), and the desktop `#slot-top-right` drawer. However, dogfooding and code review uncovered three major usability blockers before mobile field testing:

1. **QR onboarding friction:** The Serve QR currently encodes a raw `ws-pair://v1?...` custom-scheme URI rather than an HTTPS PWA launch link, so scanning with a phone camera cannot open the hosted PWA directly. Users must manually open the PWA URL first and paste or rescan the URI inside a modal (agents-plugin-tool/internal/wsremote/pairing.go#L349-L371; agents-plugin-tool/frontend/src/remote-chat/ui-serve.ts#L140-L155).
2. **Rigid desktop footprint and cramped UI:** The desktop drawer forces a fixed overlay bounded by `top: calc(var(--toph, 36px) + 4px)` and `bottom: calc(var(--botbar-h, 26px) + 8px)`, with width `min(860px, calc(100vw - var(--rail-w, 280px) - 24px))` and minimum width `min(640px, calc(100vw - 16px))` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-remote-chat.css#L9-L11) and rigid `52px + 260px + flex` columns (agents-plugin-tool/frontend/src/remote-chat/ui-styles.ts#L20-L20), wrapping text-pill headers, a barren top-aligned empty state, and Serve forms crammed into the `260px` middle column.
3. **Four concrete Phase 1 UX gaps:** Broker `gap_detected` events are never surfaced to users; standalone mobile theme toggles do not persist across reloads or sync `<meta name="theme-color">`; service-worker registration failures are silently swallowed; and mobile/desktop bootstrap failures collapse into generic retry text regardless of cause (agents-plugin-tool/frontend/src/remote-chat/ui-shell.ts#L78-L82, agents-plugin-tool/frontend/src/remote-chat/ui-shell.ts#L130-L142; site/remote/index.html#L44-L63; agents-plugin-tool/internal/wsdashboard/assets/dashboard-remote-chat.js#L38-L65).

This ticket replaces the ad-hoc desktop/mobile chrome with a unified two-layout (`tablet` + `mobile`) architecture driven by declarative `hostCapabilities`, upgrades QR pairing to Scan-to-Open HTTPS `#pair=...` links backed by the official static PWA host (with custom URL override), and closes all four diagnosed UX gaps.

## Approved Visual Reference

- **Interactive HTML Mockup (approved by owner `(2295)=ok`):** `ai-docs/assets/mockups/261205/remote-chat-tablet-mobile/index.html` (with companion `styles.css`, `mock-api.js`, and `app.js`, merged to `develop` in `ca5c1002ad864edbcefbf7a46e258a09f5c2f1b4`).
- Verification MUST capture live Chromium screenshots across Desktop Daemon Drawer, Tablet PWA, and Mobile PWA (covering empty state, active conversation, retention-gap banner, Serve pane, and both Dark and Light themes) and compare them side by side against this tracked mockup.

## Decisions

### 1. Official Static HTTPS PWA Hosting + Optional Custom URL Override (`(2292)=a`)
- **Decision:** Keep the static PWA hosted on the official HTTPS GitHub Pages path `https://kang-sw.github.io/werkschaft/remote/` (built via `node build.mjs --target=site` into `site/remote/` and deployed by `.github/workflows/pages.yml`), and add an optional **Custom PWA Host URL override** (`pwa_origin`) in the daemon's Serve configuration with a one-click reset back to the official default.
- **Validation:** `pwa_origin`, when non-empty, must parse as an `https://` URL — or plaintext `http://` strictly for literal loopback IP addresses (`127.0.0.1`, `[::1]`) using the same `netip.ParseAddr(u.Hostname()).IsLoopback()` check as `ValidateRelayURL` (agents-plugin-tool/internal/wsremote/transport.go#L234-L247; agents-plugin-tool/internal/wsremote/transport_test.go#L84-L94), rejecting hostname `localhost` so DNS/hosts changes cannot move origins off-host. Reject inputs containing userinfo credentials, queries, fragments, or opaque parts (matching `ValidateRelayURL`, agents-plugin-tool/internal/wsremote/transport.go#L238, #L251-L253). Normalize valid non-empty inputs by trimming whitespace and ensuring a single trailing `/` on the path (e.g., `https://example.com/remote` -> `https://example.com/remote/`). Empty string resets/resolves to `https://kang-sw.github.io/werkschaft/remote/`.
- **Rejected alternatives:**
  - Serving PWA static assets from the Cloudflare Relay Worker — couples stateless relay infrastructure to frontend UI releases and complicates Wrangler deployment.
  - Self-hosting only with no official default — breaks zero-setup mobile onboarding.
  - Silently stripping queries/fragments from `pwa_origin` or allowing plaintext `http://localhost` — contradicts `ValidateRelayURL` (`transport.go#L234-L253`), masks paste errors (such as pasting a `#pair=` URL), and weakens the literal-loopback security boundary.

### 2. Scan-to-Open HTTPS `#pair=...` QR Deep Link with Full `ws-pair://v1` Compatibility (`(2293)=a`)
- **Decision:** Generate QR codes using an HTTPS Scan-to-Open URL whose fragment carries the pairing payload:
  ```text
  <normalized-pwa-origin>#pair=<base64url-unpadded(ws-pair://v1?relay=...&host=...&pk=...&code=...&name=...)>
  ```
  - Because `<normalized-pwa-origin>` always ends with `/`, the formatted link is `<origin>/#pair=...` (e.g., `https://kang-sw.github.io/werkschaft/remote/#pair=...`) with no double slash. Because `#pair=...` stays strictly in the URL fragment, the one-time pairing code and host public key are never transmitted to static-host HTTP logs, CDNs, or `Referer` headers.
  - **Early capture, hash scrub, retry preservation & SW cache update:** Capture `#pair=...` once at the top of `site/remote/index.html` into an in-memory variable (never persisted to `localStorage` or re-appended to the URL) and **immediately clear the fragment via `window.history.replaceState(null, "", window.location.pathname + window.location.search)`** before `import('./app.mjs')` or any network call, then pass `initialPairPayload` into `bootstrapMobileRemoteChat(...)` on every `boot()` / Retry attempt (keeping a fallback hash read + `replaceState` in `remote-chat.ts` for direct mounts outside `index.html`). Bump the Service Worker shell cache key in `site/remote/sw.js` (`ws-remote-shell-v1` -> `ws-remote-shell-v2`) so installed PWAs evict pre-redesign cached `app.mjs` bundles that lack `#pair=` handling.
  - **Non-standalone browser tab guidance:** When `#pair=...` opens outside standalone display mode (`!matchMedia('(display-mode: standalone)').matches && !(navigator as { standalone?: boolean }).standalone`), still open the pairing confirmation flow in the current tab AND show an inline non-blocking notice advising mobile users (particularly iOS Safari users whose installed home-screen PWA keeps isolated storage and exclusive Web Push support) that they can either pair here or tap a one-tap **"Copy pairing link for installed app"** button (reading from the in-memory captured payload) to paste into **Add PC** inside the installed PWA.
  - Both Go `ParsePairURI` (`internal/wsremote/pairing.go`) and the TypeScript pairing URI parser MUST continue accepting legacy raw `ws-pair://v1?...` strings AND the new `https://.../#pair=...` (plus literal-loopback `http://.../#pair=...` for local E2E tests) URL form seamlessly (for manual paste, older clients, and existing tests).
  - Daemon pairing API responses preserve the existing `pair_uri` (`ws-pair://v1?...`) field unchanged (agents-plugin-tool/internal/wsremote/pairing.go#L308-L313; agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go#L423-L438) and add additive `pwa_pair_url` and `pwa_origin` fields; the daemon's QR SVG encodes `pwa_pair_url`.
- **Rejected alternatives:**
  - Keeping raw `ws-pair://v1?...` QR payloads only — mobile OS cameras cannot launch a web PWA from an unregistered custom URI scheme.
  - Passing credentials in a query string (`?pair=...`) — exposes one-time codes and host keys to HTTP server logs and `Referer` headers.

### 3. Strictly Two Visual Layouts (`tablet` | `mobile`) + Orthogonal `hostCapabilities` (`(2294)`, `(2295)=ok`)
- **Decision:** Separate visual layout selection (`"tablet"` vs `"mobile"`) from host environment features via a declarative capability contract instead of conflating layout with `desktop` vs `mobile` host mode:
  ```ts
  export type RemoteLayoutMode = "tablet" | "mobile";

  export interface RemoteHostCapabilities {
    serve: boolean;                // Desktop daemon drawer: true; standalone PWA: false
    railDragDrop: boolean;         // Desktop daemon drawer: true; standalone PWA: false
    closeDrawer: boolean;          // Desktop daemon drawer: true; standalone PWA: false
    pwaOriginOverride: boolean;    // Desktop daemon drawer: true; standalone PWA: false
    pushNotifications: boolean;    // Desktop daemon drawer: false; standalone PWA: true (when pushController present)
    themeToggle: boolean;          // Desktop daemon drawer: false (inherits dashboard theme); standalone PWA: true
    localDaemon: boolean;          // Desktop daemon drawer: true; standalone PWA: false
    deviceKind: "desktop" | "pwa"; // Desktop daemon drawer: "desktop"; standalone PWA: "pwa"
  }
  ```
  - **Entry Points & Public Contract Preservation:** Keep `bootstrapDesktopRemoteChat` / `mountDesktopDrawer` and `bootstrapMobileRemoteChat` / `mountMobilePwa`, preserve `MountedRemoteChat.mode: "desktop" | "mobile"` (`types.ts:295`) and `element.dataset.remoteChatMode` (`ui-shell.ts:85`) for dashboard/test callers, and expose live layout state via `element.dataset.remoteChatLayout = layoutMode` (`"tablet" | "mobile"`).
  - **Host vs Layout Separation:**
    - **Desktop Daemon Drawer** locks `"tablet"` layout with `{ serve: true, railDragDrop: true, closeDrawer: true, pwaOriginOverride: true, pushNotifications: false, themeToggle: false, localDaemon: true, deviceKind: "desktop" }`.
    - **Standalone PWA** selects `"tablet"` at viewport width `>= 768px` and `"mobile"` at `< 768px` with `{ serve: false, railDragDrop: false, closeDrawer: false, pwaOriginOverride: false, pushNotifications: true, themeToggle: true, localDaemon: false, deviceKind: "pwa" }`. Thus Tablet PWA (`>= 768px`) keeps its Push toggle, Theme toggle, and `deviceKind: "pwa"` while sharing the exact 3-column visual composition of the Desktop Drawer.
    - Layout-driven behaviors (3-column split vs push/pop active chat, auto-selecting the first conversation when none is selected, starting directory groups expanded) follow `RemoteLayoutMode === "tablet"` vs `"mobile"`. Host-driven behaviors (Serve pane, rail drag-and-drop, drawer close button, `pwa_origin` override, push controller/toggle, theme toggle/persistence, local daemon bootstrap, pairing `deviceKind`) follow `RemoteHostCapabilities`.
  - **Live Resize & Orientation Switching (`768px` Breakpoint):** Standalone PWA observes `matchMedia('(min-width: 768px)')` live (cleaned up on `destroy()`), switching `RemoteLayoutMode` dynamically on window resize or phone rotation while preserving state:
    - `mobile` -> `tablet`: an open pushed conversation stays selected in the right pane; if on a list with no selection and rooms exist, auto-select the first room; if on the mobile `Settings` tab, map to `Chats` (with theme/push/backup accessible in the tablet utility rail).
    - `tablet` -> `mobile`: if a conversation is selected, display it in the pushed active-chat view so rotating a phone never kicks the user out of an active chat; if no conversation is selected, show the active list tab.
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
  3. **Explicit Service-Worker Registration Error Notice:** Stop silently ignoring `navigator.serviceWorker.register('./sw.js')` rejections in `site/remote/index.html`; capture the error state (`swRegistrationError`) and pass it to `bootstrapMobileRemoteChat` to display a localized non-blocking notice in the PWA UI explaining that offline caching and push notifications are unavailable in the current browser context.
  4. **Typed Bootstrap / Load Error States & Dual Localization Path:** Classify and surface distinct, localized recovery messages for (a) IndexedDB/storage failures, (b) offline/network module fetch failures, and (c) runtime initialization errors in both `site/remote/index.html` and `dashboard-remote-chat.js`. Because the static PWA (`site/remote/index.html`) does not load daemon `wsi18n` tables, pass `locale: navigator.language || "en"` into `bootstrapMobileRemoteChat`, register every new UI key in `agents-plugin-tool/frontend/src/remote-chat/ui-strings.ts`'s embedded `english` map (updating `translator()` so `ko` locales use Korean source keys and non-`ko` locales fall back to `english[key] ?? key`), and include a compact inline `ko`/`en` lookup in `site/remote/index.html` for pre-module bootstrap errors that render before or without `app.mjs`.

### 5. Compatibility Tier: T0 Transparent
- **Verdict:** **T0 transparent** across every cross-version surface touched:
  - **Bridge store (`pwa_origin` persistence):** Keep `PRAGMA user_version = 1` and the 6-column `bridge_serve` table untouched (`agents-plugin-tool/internal/wsremote/bridge_store.go#L159-L165, #L456-L461`, where `OpenBridgeStore` rejects `user_version > 1` and older writers execute positional `INSERT INTO bridge_serve VALUES(1,?,?,?,?,?)`). Persist the optional custom `pwa_origin` override in a new additive singleton table `bridge_pwa_config (singleton INTEGER PRIMARY KEY CHECK (singleton = 1), pwa_origin TEXT NOT NULL DEFAULT '')` created via `CREATE TABLE IF NOT EXISTS` on every `OpenBridgeStore` and cached in RAM on `BridgeStore` (matching `bridge_cf_deploy` at `agents-plugin-tool/internal/wsremote/bridge_store.go#L174-L181, #L211-L219` from commit `8af77634`). Older binaries ignore `bridge_pwa_config` completely and continue reading/writing `bridge_serve` positionally without error or data loss; reopening with the new binary preserves the stored override.
  - **Dashboard HTTP API (`/api/remote/...`; agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go#L23-L23):** Add `PUT /api/remote/serve/pwa-origin` (`{"pwa_origin": "..."}`, empty string resets to `DefaultPWAOrigin`, returning updated `ServeStatusView` without disturbing active relay connections) and additive optional JSON fields (`pwa_origin` resolved effective URL and `pwa_origin_override` stored custom override on `ServeStatusView`; `pwa_pair_url` and `pwa_origin` on `PairingCreateResult`) while preserving existing `pair_uri` (`ws-pair://v1?...`; agents-plugin-tool/internal/wsremote/pairing.go#L308-L313), `PUT /api/remote/serve/config`, and all existing Cloudflare verify/disconnect/teardown endpoints unchanged.
  - **Pairing URI format:** Additive parser support for `https://.../#pair=...` (and literal-loopback `http://.../#pair=...`) while retaining full `ws-pair://v1?...` compatibility.
  - **Relay protocol (`ws-remote-relay/v1`):** Zero wire, Durable Object, or HTTP schema changes.
- **Rejected alternatives:**
  - Adding a 7th column to `bridge_serve` or bumping `PRAGMA user_version` — breaks older binaries' positional `INSERT INTO bridge_serve VALUES(1,?,?,?,?,?)` and `user_version > 1` check (T3 boundary; violates `8af77634`).
  - Folding `pwa_origin` changes solely into `PUT /api/remote/serve/config` — unnecessarily triggers `resetRemote` transport reconnection when changing only the PWA launch URL.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- **Implementation Conventions (read manuals before editing covered paths):**
  - `ai-docs/manuals/dashboard-style.md` (dashboard/whiteboard tonal surface system, canonical `--wb-*` tokens, dark/light parity)
  - `ai-docs/manuals/frontend-typescript.md` (TypeScript authoring, `build.mjs` bundles for both dashboard and `--target=site`, generated asset discipline)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, no wall-clock sleeps)
  - `ai-docs/manuals/performance.md` (memory-first state, zero extra file ops on interactive paths)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification across bridge store and HTTP payloads)
  - `ai-docs/manuals/ws-mcp.md` (dashboard asset embedding and launcher expectations)
- **File size & hygiene:** Every non-exempt source file MUST stay strictly under `40,960 B` (`40 KiB`), LF-only line endings. Split new styles/renderers cleanly across modular files under `agents-plugin-tool/frontend/src/remote-chat/` rather than bloating `ui-styles.ts` or `ui-shell.ts`. Never edit `.gitattributes`.
- **i18n completeness (Dashboard + Standalone PWA):** Any new UI string keys added for the desktop drawer, Serve PWA origin override, retention-gap banner, non-standalone pairing guidance, SW error notice, or typed bootstrap errors MUST be added to (a) all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` (`js.remote.text.*`: de.json, en.json, es.json, fr.json, it.json, ja.json, ko.json, pt-BR.json, ru.json, zh-Hans.json, zh-Hant.json — passing `go test ./internal/wsi18n/...`), (b) the embedded `english` map in `agents-plugin-tool/frontend/src/remote-chat/ui-strings.ts` for the standalone PWA runtime, and (c) the inline `ko`/`en` table in `site/remote/index.html` for pre-module load errors.
- **Out of scope (deferred to separate Phase 2 follow-up tickets):** File/image attachments, voice messages, `<ws:view>` rich rendering inside Remote Chat PWA, backup QR SVG export, and physical iOS/Android APNs/FCM push field verification.

## Prior Decisions

- 8af77634 (2026-12-03, commit): "Kept bridge_serve at six columns and PRAGMA user_version=1; created bridge_cf_deploy on every open so v1 stores upgrade without a schema boundary." — bearing: constrains (honored by keeping `bridge_serve` at 6 columns and `PRAGMA user_version = 1`, persisting `pwa_origin` in a separate additive `bridge_pwa_config` table)
- 69d33c3c (2026-12-03, commit): "Kept remote-mailbox.sqlite (store.go, ingress.go, hooks.go) completely untouched for T0 compatibility and parallel-branch conflict avoidance." — bearing: constrains
- e7355ff8 (2026-12-03, commit): "Keep pairing above transports, coalesce live and pending approvals by code, retain successful results for five minutes in a bounded cache" — bearing: constrains
- ca5c1002 (2026-12-05, commit): "Lands Art Lead's remote-chat tablet and mobile interactive mockup v1 under ai-docs/assets/mockups/261205/remote-chat-tablet-mobile/ (docs-only, zero runtime impact)." — bearing: supports
- 261202-feat-ws-remote-chat-pwa-and-drawer (2026-12-03, Result): "Shared Core, E2E Crypto, QR & Client Broker" — bearing: supports
- 261201-epic-ws-companion-remote (2026-12-03, Resolution): "`261202-feat-ws-remote-chat-pwa-and-drawer` (`2a90f3e5f`)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsremote/, agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go, agents-plugin-tool/frontend/src/remote-chat/, site/remote/ |
| scope.surface | cross-module | Go pairing/config API, shared TypeScript client and static PWA |
| scope.new_public_symbol | yes | DefaultPWAOrigin, FormatPWAPairURL, RemoteLayoutMode, RemoteHostCapabilities |
| scope.new_type_contract | yes | RemoteHostCapabilities and additive pairing/config response fields |
| scope.test_surface | existing | frontend/src/remote-chat/*.test.ts, internal/wsremote/pairing_test.go, internal/wsremote/bridge_store_test.go, internal/wsdashboard/remote_chat_routes_test.go under agents-plugin-tool/ |
| complexity.reuse_points | confirmed | PairingManager.Create, RenderQRSVG, BridgeStore, UI shell, build.mjs site target and site/remote/sw.js read |
| complexity.side_effect_risk | high | Persistent configuration, pairing credentials and startup ordering cross daemon/browser boundaries |
| risk.correctness | high | Additive bridge_pwa_config table must preserve 6-column bridge_serve and user_version=1; hash scrubbing must precede startup networking |
| risk.fit | high | Shared layout/capability split spans daemon drawer, tablet and mobile PWA |
| risk.test | high | Requires downgrade/reopen tests and Chromium visual acceptance across three hosts and two themes |
| risk.security_or_contract | high | Pairing code fragments, custom origin validation and backward compatibility require contract review |

## Phases

### Phase 1: Daemon Custom PWA Origin Override & Scan-to-Open HTTPS `#pair=` Pairing Contract

Implement the additive T0 backend contract for official + custom PWA origin resolution and Scan-to-Open `#pair=...` QR/URL generation while preserving full `ws-pair://v1?...` compatibility.

- **Scope:**
  - Define canonical default constant `DefaultPWAOrigin = "https://kang-sw.github.io/werkschaft/remote/"` and URL validator/normalizer (`ValidatePWAOrigin`) in `internal/wsremote` (accepting `https://` URLs and literal loopback IP `http://127.0.0.1` / `http://[::1]` via `netip.ParseAddr(u.Hostname()).IsLoopback()`; rejecting `http://localhost`, non-HTTPS schemes, userinfo credentials, queries, fragments, and opaque URLs; normalizing valid inputs by trimming whitespace and ensuring a trailing `/`).
  - Persist optional `pwa_origin` override in `BridgeStore` via a new additive singleton table `bridge_pwa_config (singleton INTEGER PRIMARY KEY CHECK (singleton = 1), pwa_origin TEXT NOT NULL DEFAULT '')` created on every `OpenBridgeStore` (keeping `PRAGMA user_version = 1` and 6-column `bridge_serve` untouched), with RAM-cached `PWAOrigin()` / `SetPWAOrigin(raw)` helpers and additive `pwa_origin` (resolved effective URL) + `pwa_origin_override` (stored override, `""` when default) fields on `ServeStatusView`.
  - Expose additive `PUT /api/remote/serve/pwa-origin` (`{"pwa_origin": "..."}`, empty string resets to `DefaultPWAOrigin`) in `internal/wsdashboard/remote_chat_routes.go` returning updated `ServeStatusView` without disturbing active relay connections.
  - Add `FormatPWAPairURL(pwaOrigin, pairURI string) (string, error)` (producing `<normalized-pwa-origin>#pair=<base64url-unpadded(...)>` with no double slash) and extend `ParsePairURI` in `internal/wsremote/pairing.go` to accept both raw `ws-pair://v1?...` and `https://.../#pair=<base64url>` (plus literal-loopback `http://.../#pair=<base64url>`) inputs (rejecting malformed base64/fragments or invalid origins/schemes).
  - Update `PairingManager.Create` and the pairing HTTP response to keep `pair_uri` (`ws-pair://v1?...`) unchanged (agents-plugin-tool/internal/wsremote/pairing.go#L308-L313), return additive `pwa_pair_url` and `pwa_origin`, and generate the QR SVG from `pwa_pair_url`.
- **Verification:**
  - `go test -race ./internal/wsremote/... ./internal/wsdashboard -run '^(TestRemote|TestPairing|TestBridgeStore)'`
  - Unit tests covering default vs custom `pwa_origin` persistence & reset, URL validation rejections (including `http://localhost`, query/fragment, userinfo, non-HTTPS), `FormatPWAPairURL` + `ParsePairURI` round-trip for both `#pair=...` and legacy `ws-pair://v1?...`, QR payload verification, and T0 downgrade/reopen regression (legacy positional `INSERT INTO bridge_serve VALUES(1,?,?,?,?,?)` succeeds under `PRAGMA user_version = 1` and preserves `bridge_pwa_config.pwa_origin`).
  - `GOOS=windows go vet ./...` inside `agents-plugin-tool/`.

### Result (c56dd615b) - 2026-12-05

- **Landed:** Implemented the additive T0 backend contract across `agents-plugin-tool/internal/wsremote/{pwa_origin.go,bridge_store.go,bridge.go,pairing.go,pwa_origin_test.go}` and `agents-plugin-tool/internal/wsdashboard/{remote_chat_routes.go,remote_pwa_origin_test.go}` (`c56dd615b`, with bare `?`/`#` & scheme-case polish in `0e96ab54d` and Go/TS loopback parity coverage in `68667a98b`):
  - Added `DefaultPWAOrigin = "https://kang-sw.github.io/werkschaft/remote/"`, `ValidatePWAOrigin`, and `FormatPWAPairURL` enforcing `https://` or literal loopback `http://` via `netip.ParseAddr(...).IsLoopback()` (rejecting `http://localhost`, userinfo, queries, fragments, and opaque URLs).
  - Persisted optional overrides in singleton table `bridge_pwa_config` (`PRAGMA user_version = 1` and 6-column `bridge_serve` preserved untouched) with RAM-cached `PWAOrigin()` / `PWAOriginOverride()` / `SetPWAOrigin(raw)` and additive `pwa_origin` / `pwa_origin_override` on `ServeStatusView`.
  - Exposed `PUT /api/remote/serve/pwa-origin` returning updated `ServeStatusView` without disturbing active relay connections.
  - Extended `ParsePairURI` to unwrap both `#pair=<base64url>` HTTPS/loopback URLs and legacy `ws-pair://v1?...`, kept `PairingCreateResult.PairURI` unchanged, added `PWAPairURL` and `PWAOrigin`, and encoded `pwa_pair_url` into the generated QR SVG.
- **Verification:**
  - `cd agents-plugin-tool && go test -race -count=1 ./internal/wsremote/...` — PASS (`ok 37.439s`; targeted PWA tests after `68667a98b`: `ok 1.668s`).
  - `cd agents-plugin-tool && go test -race -count=1 ./internal/wsdashboard -run '^(TestRemote|TestPairing|TestBridgeStore)'` — PASS (`ok 6.994s`).
  - `cd agents-plugin-tool && GOOS=windows go vet ./...` — PASS (exit 0).
- **Decisions / Deviations:**
  - Confirmed `netip.Addr.IsLoopback()` accepts IPv4 `127.0.0.0/8`, IPv6 `::1`, and IPv4-mapped IPv6 loopback (`::ffff:127.0.0.0/104`), and mirrored that exact boundary in Phase 2 TypeScript validation so daemon-accepted custom origins always round-trip cleanly in the PWA.

### Phase 2: Two-Layout (`tablet` | `mobile`) UI Redesign, Desktop Drawer Geometry, PWA Hardening & Visual Verification

Rebuild the shared Remote Chat frontend (`agents-plugin-tool/frontend/src/remote-chat/`), desktop drawer shell (`dashboard-remote-chat.css/.js`), and static PWA bootstrap (`site/remote/index.html`, `remote-chat.ts`) to match the approved mockup (`ai-docs/assets/mockups/261205/remote-chat-tablet-mobile/index.html`) and close all four Phase 1 UX gaps.

- **Scope:**
  - Introduce `RemoteLayoutMode` (`"tablet"` | `"mobile"`) and complete `RemoteHostCapabilities` (`{ serve, railDragDrop, closeDrawer, pwaOriginOverride, pushNotifications, themeToggle, localDaemon, deviceKind }`) across the shared TypeScript client while preserving `MountedRemoteChat.mode` and `element.dataset.remoteChatMode` (adding `element.dataset.remoteChatLayout`); retire old rigid 3-column desktop-only width rules and wrapping text-pill headers.
  - Refactor desktop drawer CSS/controller (`dashboard-remote-chat.css`, `dashboard-remote-chat.js`): responsive width `min(820px, calc(100vw - var(--rail-w, 248px) - 24px))`, scrim anchored right of the left Session Rail so rail drag-and-drop stays unobstructed, outside-scrim click dismissal, global top-right `×` close button, and smooth transitions honoring `prefers-reduced-motion`.
  - Implement Tablet 3-column layout (`52px` rail + `248px` middle + flex right pane) shared by Desktop Daemon Drawer and Tablet PWA (`>= 768px`), with Desktop Drawer showing the split Serve pane (middle: paired devices & local session exposure switches; right: Scan-to-Open QR SVG, copyable link/URI, Custom PWA Host URL override + Reset, and existing Cloudflare OAuth/verify/disconnect/teardown flows) and Tablet PWA keeping Push/Theme toggles and `deviceKind: "pwa"`; include immediate Address Book 1:1 DM open/focus and centered Empty State card.
  - Implement Mobile 3-tier vertical push/pop messenger (`< 768px`): thin top titlebar, scrollable view, bottom safe-area tab bar (`Chats`, `Address Book`, `Settings`), and push/pop active chat screen with auto-growing composer; wire live `matchMedia('(min-width: 768px)')` switching preserving the active conversation across resize/orientation changes.
  - Implement Scan-to-Open `#pair=...` ingestion: capture once and scrub `window.location.hash` via `history.replaceState` at the top of `site/remote/index.html` before any network call (preserving `initialPairPayload` in memory across boot retries, with fallback scrub in `remote-chat.ts`), bump `site/remote/sw.js` cache to `ws-remote-shell-v2`, show non-standalone browser guidance + one-tap copy button in the pairing confirmation modal when outside installed standalone mode, and support dual-format paste (`#pair=...` and `ws-pair://v1?...`) in the Add PC modal.
  - Close all 4 Phase 1 UX gaps:
    1. Dismissible `gap_detected` retention-gap banner in the active chat timeline.
    2. `localStorage` persistence of standalone PWA theme + dynamic `<meta name="theme-color">` updates.
    3. Non-blocking localized UI notice when `navigator.serviceWorker.register('./sw.js')` fails in `site/remote/index.html`.
    4. Typed, localized bootstrap error classification (storage/IndexedDB vs network/offline vs initialization) in `site/remote/index.html` (inline `ko`/`en` pre-module map + passing `navigator.language` into `bootstrapMobileRemoteChat`) and `dashboard-remote-chat.js`.
  - Update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` plus `ui-strings.ts` (including non-`ko` fallback to `english`), and rebuild both dashboard bundles (`node build.mjs`) and static site bundle (`node build.mjs --target=site`).
  - Split CSS/UI modules as needed so every touched file remains strictly `< 40,960 B`.
- **Verification:**
  - `cd agents-plugin-tool/frontend && npm run verify && node build.mjs && node build.mjs --target=site` (including new unit tests for `hostCapabilities` rendering across Desktop Drawer / Tablet PWA / Mobile PWA, live `768px` layout switching preserving active chat, `#pair=` early capture + hash scrub + retry retention + non-standalone guidance, `gap_detected` banner, theme persistence, SW failure notice, PWA `translator()` fallback, and typed bootstrap errors).
  - `go test -race ./internal/wsi18n/... ./internal/wsdashboard -run '^(TestRemoteChat|TestRemoteSessionDirectory|TestRemoteLifecycle|TestRemoteTeardown|TestRemoteVerify|TestRemotePair)'`
  - Headless Chromium browser acceptance (`TestRemoteChatShellBrowser` (agents-plugin-tool/internal/wsdashboard/remote_chat_browser_test.go#L11-L11), `TestRemoteChatE2EBrowser`, `TestRemoteChatShortcut`) covering Desktop Drawer (rail unobstructed & draggable, scrim dismiss, split Serve + custom PWA URL override), Tablet PWA (`>= 768px`), Mobile PWA (`< 768px` push/pop, theme persistence across reload, `#pair=` auto-ingest + hash cleared, `gap_detected` banner), and Dark/Light themes — with side-by-side visual verification screenshots compared against `ai-docs/assets/mockups/261205/remote-chat-tablet-mobile/index.html`.
  - `GOOS=windows go vet ./...` inside `agents-plugin-tool/`.

### Result (68667a98b) - 2026-12-05

- **Landed:** Delivered the shared two-layout (`tablet` | `mobile`) Remote Chat redesign, desktop drawer scrim & responsive geometry, static PWA hardening, 11-locale i18n coverage, Chromium E2E acceptance, visual parity polish, and lite-review fixes (`17cd45198`, `65cffeb3f`, `0e96ab54d`, `754c89c7b`, `45974d718`, `b2978f075`, `0ac6538df`, `792bd00b5`, `68667a98b`):
  - **Shared frontend (`agents-plugin-tool/frontend/src/remote-chat*`):** Introduced `RemoteLayoutMode` and orthogonal `RemoteHostCapabilities` preserving `MountedRemoteChat.mode` / `dataset.remoteChatMode` and adding `dataset.remoteChatLayout`; wired live `matchMedia('(min-width: 768px)')` switching preserving active chat and mapping `settings` to `chats`; built the split Serve pane with custom PWA Host URL override/reset, global top-right `.rc-drawer-close`, Mobile 3-tier push/pop messenger + Settings tab, Scan-to-Open confirmation modal with non-standalone home-screen guidance and one-tap link copy, dual-format `parsePairURI` with Go-parity loopback validation, dismissible `gap_detected` retention-gap banner, standalone theme persistence (`localStorage` `'theme'` + deduplicated `<meta name="theme-color">` `#111216`/`#e7e7e2`), non-blocking SW failure notice, non-`ko` fallback to `english`, and cleared mount-container loading text before mounting `.rc-root`.
  - **Desktop drawer & static PWA (`dashboard.tmpl`, `dashboard-remote-chat.{css,js}`, `site/remote/{index.html,sw.js}`, `internal/wsi18n/tables/*.json`):** Added `#rc-scrim` positioned right of the Session Rail (`>= 1600px` and `:root.rail-open` `< 1600px`), responsive `.rc-drawer` width `min(820px, calc(100vw - var(--rail-w, 248px) - 24px))`, scrim-click dismiss, and typed localized bootstrap errors across all 11 locale tables (`js.remote.error.{storage,network,init}` and new `js.remote.text.*` keys). Placed `#pair=` capture + `history.replaceState` in a synchronous `<head>` script before `<link>` tags (retaining `initialPairPayload` in module closure across retries and deleting the temporary window handoff slot) and bumped `site/remote/sw.js` cache to `ws-remote-shell-v2`. Rebuilt dashboard (27) and static site (1) bundles cleanly without tracking generated `.mjs`.
  - **Browser acceptance & review:** Updated `remote-chat.browser.cjs`, `remote-chat-e2e.browser.cjs`, `remote-chat-shortcut.test.cjs` (including `shFrameEscape` VM helper), and `remote_chat_e2e_browser_test.go` (`261205/remote-chat-tablet-mobile`), and added `remote-chat-redesign.browser.cjs` covering split Serve, custom/reset origin without relay disconnect, pre-network `#pair=` scrub + encrypted roundtrip, live `768px` resize, theme persistence, real relay stale-cursor `gap_detected` banner, and 14 paired live-vs-mockup visual captures.
- **Verification:**
  - `cd agents-plugin-tool/frontend && npm run verify && node build.mjs && node build.mjs --target=site` — PASS (875/875 tests, 27 dashboard bundles + 1 site bundle built).
  - `cd agents-plugin-tool && go test -race -count=1 ./internal/wsi18n/... ./internal/wsremote/... && go test -race -count=1 ./internal/wsdashboard -run '^(TestRemote|TestPairing|TestBridgeStore)' && GOOS=windows go vet ./...` — PASS (`wsi18n` 74.468s, `wsremote` 37.439s, `wsdashboard` 6.994s; post-fix `wsremote` PWA race + Windows vet PASS).
  - `cd agents-plugin-tool && WS_PLAYWRIGHT_MODULE=... go test -v -count=1 ./internal/wsdashboard -run '^(TestRemoteChatShellBrowser|TestRemoteChatE2EBrowser)$'` — PASS (`TestRemoteChatShellBrowser` 8.51s, `TestRemoteChatE2EBrowser` 17.77s).
  - Visual parity comparison against `ai-docs/assets/mockups/261205/remote-chat-tablet-mobile/index.html` across all 14 paired captures (28 PNGs: Desktop Drawer `1440x900` active dark/light, empty dark, serve dark, gap dark; Tablet PWA `1024x768` active dark/light, empty dark, gap dark; Mobile PWA `390x844` list dark, chat dark/light, settings dark, gap dark) — 14/14 match after fixing the PWA boot loading-text leak (`0ac6538df`) and 6 CSS polish gaps (`792bd00b5`).
  - Independent lite review (`0c20f33c-01-findings.md`): 0 Critical, 2 Important (head `#pair=` scrub ordering before `<link>` tags; Go/TS literal loopback parity) — both resolved and re-verified in `68667a98b`.
  - Hygiene: `git diff --check` clean, LF-only, zero added `time.Sleep` in Go diff, all 37 non-exempt modified/new files `< 40,960 B` (`dashboard.tmpl` and 11 `internal/wsi18n/tables/*.json` tables use baseline size exemptions), zero tracked generated `.mjs` or `.plans/` files.
- **Decisions / Deviations:**
  - Widened `.rc-shell` icon rail from `52px` to `58px` (`792bd00b5`) to prevent awkward mid-syllable Korean label wrapping (`백업/가져오기`) on Tablet PWA while preserving `248px` middle pane and responsive drawer clearance.
  - Preserved single-element `<article class="rc-msg-row">` keyed reconciliation and guarded optional DOM methods (`createElementNS`/`classList`) in `ui-icons.ts` for compatibility with lightweight DOM unit-test stubs.


## Resolution (2026-12-05)

Completed both phases on `impl/develop/zap-zen-rage` (`a4893ea93..68667a98b`): T0 additive custom PWA origin override and Scan-to-Open `#pair=` pairing contract, shared two-layout (`tablet` | `mobile`) Remote Chat UI redesign with orthogonal host capabilities, unobstructed desktop drawer scrim & responsive geometry, static PWA hardening (synchronous `<head>` `#pair=` scrub before resource links, `ws-remote-shell-v2`, typed localized errors across all 11 locales), and all 4 Phase 1 UX gaps. Verified across frontend (`875/875`), Go `-race` (`wsi18n`, `wsremote`, `wsdashboard`), `GOOS=windows go vet ./...`, Chromium shell/E2E acceptance, 14/14 side-by-side live-vs-mockup visual comparisons, and independent lite review with all findings resolved.
