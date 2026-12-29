---
title: 모바일 원격 PWA 이미지 전체화면 라이트박스·전체 모달 뒤로가기 닫기·암호문 IndexedDB LRU 캐시
related:
  261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers: refines (2554) at-rest attachment storage (adds sealed ciphertext IDB LRU while preserving zero plaintext at rest)
  261205-feat-remote-pwa-mobile-tablet-ux: extends mobile popstate Back handling to cover overlays before chat-to-list navigation
---

# Upgrade Mobile Remote PWA with Fullscreen Image Lightbox, Back-to-Close Across All Modals/Sheets, Ciphertext IndexedDB LRU Cache, and Active-Lease Eviction Fix

## Background

Mobile remote PWA (`site/remote` + `agents-plugin-tool/frontend/src/remote-chat/`) users experience three compounding UX and performance issues with images and overlays:

1. **Image lightbox renders as a cramped bottom sheet instead of fullscreen:** `ui-lightbox.ts:49-50` opens inside the shared modal (`host.panel()` in `ui-modals.ts:16-56`), which `ui-styles-mobile.ts:40` (`@media (max-width:767px)` + `data-layout="mobile"`) aligns to the bottom (`align-items: flex-end`) with safe-area padding, while `ui-styles-attachments.ts:76-78` caps the card at `92%`, stage at `62vh`, and image at `60vh` (without tracking `visualViewport` resizing from `ui-shell.ts:121-133`). Landscape images shrink into a small bottom box that clips pinch-zoom inside `overflow: hidden`.
2. **Mobile Back button ignores open overlays:** `ui-shell.ts:81-91` handles `popstate` only for mobile chat-to-list navigation (and pushes nothing at `>=768px` tablet/landscape widths). Pressing Back while the lightbox or another modal/sheet is open either navigates chat -> list underneath the stuck overlay or exits the PWA immediately.
3. **No persistent image cache + visible-card eviction bug:** Every full image fetches `GET {relay}/v1/blobs/{blob_id}` with `cache: "no-store"` (relay serves `private, no-store`, no ETag, 7-day TTL then 404). `AttachmentURLCache` (`attachments-cache.ts:6-29`) is memory-only (`24` entries / `64 MiB`), drops entries on conversation switch/reload, and evicts oldest `Map` entries without checking active `refs` leases (`attachments-viewer.ts:62-81,114-119`). Because `ui-attachments.ts:85-103` fetches images eagerly for all rendered cards, timelines with >24 images or >64 MiB actively evict visible cards and flip them to `"unavailable"`.

Note: Desktop dashboard remote-chat drawer (`wsdashboard/remote_chat_asset.go`) shares `frontend/src/remote-chat/` UI code, so lightbox fullscreen CSS and mobile Back history handling must remain scoped to mobile PWA mode (`data-mode="mobile"`).

## Decisions

- **Sealed ciphertext IndexedDB LRU cache + active-lease eviction fix (`(10391)=a`, refines `(2554)`):** Persist **sealed ciphertext** (raw encrypted bytes as fetched from the relay, never decrypted plaintext) in a dedicated IndexedDB LRU cache capped at `min(256 MiB, 20% of navigator.storage.estimate().quota)` to eliminate repeat relay downloads across conversation switches and reloads while honoring the zero-plaintext-at-rest posture of `(2554)` (`261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers:48`). Fix the 24-entry / 64 MiB visible-card eviction defect in the same ticket.
  - *Rejected:* Storing decrypted plaintext images in IndexedDB reversing `(2554)` (`(10391)=b`); deferring disk caching and only fixing the 24-entry / 64 MiB memory eviction bug (`(10391)=c`).
- **Pure LRU retention past relay 7-day expiry (`(10392)=a`):** Retain locally cached ciphertext blobs under pure LRU eviction (plus per-host purge on revoke/disconnect/unpair) rather than expiring them at the relay's 7-day TTL, so previously viewed images stay viewable locally even after the relay deletes them.
  - *Rejected:* Enforcing a 7-day local TTL matching the relay's retention window (`(10392)=b`).
- **Back-to-close across ALL mobile PWA modals and sheets (`(10393)=a`):** Wire mobile Back (`popstate`) closing consistently across the image lightbox AND all other mobile PWA modals and sheets (shared `createModals` host + custom room-info sheet + custom Serve Worker-delete modal), never changing the underlying chat/list pane when Back closes an overlay.
  - *Rejected:* Applying Back-to-close only to the image lightbox while leaving other mobile modals/sheets unchanged (`(10393)=b`).

## Open Decision Queue

Last ID: (10407)

- (10405) [open] [technical] Fullscreen CSS scoping, 3-surface LIFO overlay history module, separate ciphertext IDB (`ws-remote-blob-cache`) & full purge wiring, and lease-aware memory cache + viewport lazy load —
  - **Fullscreen lightbox CSS:** Tag the lightbox backdrop with `.rc-lightbox-backdrop` in `ui-lightbox.ts` and scope fullscreen styles to `.rc-root[data-mode="mobile"] .rc-modal-backdrop.rc-lightbox-backdrop` (specificity `0,4,0` beating `ui-styles-mobile.ts:40`'s `0,3,0`, covering portrait/landscape/tablet mobile PWA while leaving the desktop dashboard drawer untouched): backdrop `align-items: stretch; padding: 0; background: rgba(0, 0, 0, 0.96)`, card `width/height/max-width/max-height: 100%; border-radius: 0; overflow: hidden`, `.rc-lightbox` and `.rc-lightbox-stage` `flex: 1; min-height: 0; max-height: none`, `img` `max-width/max-height: 100%`; remove `ui-styles-attachments.ts:76-78` `62vh`/`60vh` caps over touching unscoped `.rc-modal-backdrop` rules.
  - **3-surface LIFO overlay history module (`ui-overlay-history.ts`):** Introduce a dedicated small module (`frontend/src/remote-chat/ui-overlay-history.ts`) managing a LIFO stack of active mobile overlays across ALL three independent surfaces — shared `createModals` (`ui-modals.ts`), independent conversation-info sheet (`ui-chat.ts:287-325`), and independent Serve Worker-delete modal (`ui-serve.ts:265-316`) — over growing `ui-shell.ts` (30.3 KB) / `ui-modals.ts` (17.1 KB) or covering only `createModals`. In mobile mode (any viewport width, including `>=768px` tablet/landscape), pushing an overlay calls `history.pushState({ ...history.state, rcOverlay: token })` preserving `rcView`; `popstate` checks the overlay stack BEFORE `ui-shell.ts`'s `layout === "mobile"` pane switch and closes only the topmost overlay; UI-initiated close calls `history.back()` when top token matches `history.state.rcOverlay`, swallows that single synthetic `popstate`, and defers any rapid reopen `pushState` until the pending `back()` settles; `select()` closes active overlays before programmatic navigation; `destroy()` never calls `history.back()`; forward navigation onto a stale `rcOverlay` token is ignored.
  - **Separate ciphertext IDB module (`attachments-idb-cache.ts`) & purge wiring:** Create a standalone module (`frontend/src/remote-chat/attachments-idb-cache.ts`) opening a separate IndexedDB `'ws-remote-blob-cache'` (`blobs` store keyed by `${hostId}:${blobId}` holding raw sealed ciphertext `ArrayBuffer`; `meta` store keyed by `${hostId}:${blobId}` with `usedAt` and `hostId` indexes plus a maintained running byte total for O(k) LRU eviction without full scans, over modifying `storage.ts` at 35.5 KB or bumping `ws-remote-chat` v1 schema). Budget `min(256 MiB, Math.floor(0.20 * quota))` via `navigator.storage.estimate()` (fallback `64 MiB` when `estimate()` is unavailable) plus a `1,000`-entry cap (`performance.md`); call `navigator.storage.persist()` best-effort once on first write; inject into `AttachmentViewer` via optional `diskCache` option (hit -> decrypt + sha256 verify; on decrypt/hash failure -> delete corrupt entry and refetch from relay; put verified ciphertext best-effort swallowing `QuotaExceededError`/IDB errors). Wire `purgeHost(hostId)` into every revoke/unpair/disconnect path (`adapters.ts:231-236`, `account-service.ts:151-168,264-269`, `broker-receive.ts:149-172`, `ui-serve.ts:120-137,216-220,265-345`, `storage.ts:137-144` `deleteHost`) and expose `clearAll()` for sign-out/account-clear.
  - **Lease-aware URL cache + viewport lazy load:** Make `AttachmentURLCache` lease-aware so entries with `refs > 0` are pinned and NEVER evicted while rendered (evicting only unleased entries under the 24-entry / 64 MiB cap), and gate `ui-attachments.ts` eager card resolution behind an `IntersectionObserver` with generous rootMargin (falling back to eager load when `IntersectionObserver` is unavailable in test DOM) over raising caps blindly or leaving active visible cards evictable. Update `attachments-viewer.test.ts:50-80` to verify pinned leases never evict while unleased entries obey count/byte caps.
- (10406) [open] [announced] Ticket placement, stem, `(2554)` refinement, and compatibility tier — Standalone `feat` ticket `261229-feat-remote-pwa-mobile-lightbox-back-idb-cache` drafted in `todo/` on branch `impl/develop/ticket-pwa-mobile-lightbox-cache`; explicitly refines `(2554)` (`261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers:48`) by preserving zero decrypted plaintext at rest while allowing sealed ciphertext persistence in separate regenerable IndexedDB `'ws-remote-blob-cache'`; T0 compatibility tier (`ai-docs/manuals/release-compatibility.md`, pure client PWA UI + regenerable client cache with zero relay/protocol/chat-DB schema changes).

## Constraints

- **Compatibility tier:** T0 (`ai-docs/manuals/release-compatibility.md`) — client-only mobile remote PWA changes plus a separate regenerable IndexedDB cache (`ws-remote-blob-cache`); zero relay wire protocol, `ws-remote-chat` v1 schema, MCP, or manifest changes.
- **Zero plaintext at rest (`(2554)` refinement):** Never store decrypted image bytes, plaintext thumbnails, or object URLs in IndexedDB or Cache API; persist ONLY relay-equivalent sealed ciphertext `ArrayBuffer`s in `'ws-remote-blob-cache'`, and always verify `sha256` after decryption on every cache hit.
- **Desktop drawer isolation:** `wsdashboard/remote_chat_asset.go` shares `frontend/src/remote-chat/`. Fullscreen lightbox CSS and overlay history push/popstate must be strictly gated to mobile PWA mode (`data-mode="mobile"`).
- **Bounded residency & performance (`ai-docs/manuals/performance.md`, `ai-docs/manuals/frontend-authoring.md`):**
  - Cache eviction must use indexed `usedAt` lookups and a tracked byte total (no full-table scans on hot paths).
  - All IndexedDB errors (`QuotaExceededError`, private-browsing/blocked storage, corrupt records) must fail open cleanly without breaking image viewing or touching `'ws-remote-chat'`.
  - Cleanly release `IntersectionObserver`s, object URLs, event listeners, and overlay history registrations on unmount/`destroy()`.
- **Binding manuals (`AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **No static-only sign-off:** Initial root-cause diagnosis was from source inspection only; verification MUST include real phone-viewport browser geometry checks for the fullscreen lightbox and pinch-zoom stage.

## Phases

### Phase 1: Mobile Fullscreen Lightbox, 3-Surface Back-to-Close Overlay History, Ciphertext IDB LRU Cache, and Lease-Protected URL Cache

**Target files (grounded):**
- New modules:
  - `agents-plugin-tool/frontend/src/remote-chat/ui-overlay-history.ts`
  - `agents-plugin-tool/frontend/src/remote-chat/attachments-idb-cache.ts`
- Updated modules:
  - `agents-plugin-tool/frontend/src/remote-chat/ui-lightbox.ts` (tag `.rc-lightbox-backdrop`, integrate fullscreen geometry)
  - `agents-plugin-tool/frontend/src/remote-chat/ui-styles-attachments.ts` (remove `62vh`/`60vh` caps, add `.rc-root[data-mode="mobile"] .rc-modal-backdrop.rc-lightbox-backdrop` fullscreen rules)
  - `agents-plugin-tool/frontend/src/remote-chat/ui-styles-mobile.ts` (confirm selector order/specificity compatibility)
  - `agents-plugin-tool/frontend/src/remote-chat/ui-modals.ts`, `ui-chat.ts`, `ui-serve.ts`, `ui-shell.ts` (register all 3 overlay surfaces with `ui-overlay-history.ts`, check overlays in `popstate` before pane switch, close overlays in `select()`, avoid `history.back()` on `destroy()`)
  - `agents-plugin-tool/frontend/src/remote-chat/attachments-cache.ts`, `attachments-viewer.ts`, `ui-attachments.ts` (lease-aware eviction pinning `refs > 0`, viewport-gated lazy loading via `IntersectionObserver`, `diskCache` hook before relay fetch + post-verify put + corrupt-hit delete/refetch)
  - `agents-plugin-tool/frontend/src/remote-chat/remote-chat.ts` (wire `attachments-idb-cache.ts` instance into mobile PWA viewer and revoke/disconnect paths)
  - `agents-plugin-tool/frontend/src/remote-chat/adapters.ts`, `account-service.ts`, `broker-receive.ts`, `storage.ts`, `ui-serve.ts` (invoke `purgeHost(hostId)` on every revoke/unpair/disconnect/worker-teardown/deleteHost path, plus expose `clearAll()`)
- Tests:
  - `agents-plugin-tool/frontend/src/remote-chat/ui-layout.test.ts` (popstate overlay tests across all 3 surfaces, LIFO stacking, UI close + rapid reopen race, tablet `>=768px`, programmatic `select()` notification while overlay open, `destroy()` no-back, stale forward entry ignored)
  - `agents-plugin-tool/frontend/src/remote-chat/attachments-viewer.test.ts` (pinned active leases never evicted under >24 entries / >64 MiB; unleased entries obey caps; IDB ciphertext cache hit without relay fetch; corrupt/hash-mismatch entry deleted and refetched; `QuotaExceededError` swallowed cleanly; LRU byte & 1,000-entry eviction; `purgeHost(hostId)` and `clearAll()`; `storage.persist()` called once best-effort)
  - `agents-plugin-tool/frontend/src/remote-chat/ui-attachments.test.ts` (`.rc-lightbox-backdrop` class, viewport lazy load / fallback, lightbox close & lease lifecycle)
  - Dedicated Node tests for `ui-overlay-history.ts` and `attachments-idb-cache.ts` (reusing `account-idb-fixture.test.ts` `indexedDBFixture()`)
  - Targeted phone-viewport browser test verifying fullscreen lightbox geometry (`100%` backdrop/card/stage, no `60vh` clip, pinch-zoom unobstructed, desktop drawer unaffected)

**Implementation scope:**
1. **Fullscreen mobile image lightbox:** Add `.rc-lightbox-backdrop` to the lightbox backdrop in `ui-lightbox.ts`; add `.rc-root[data-mode="mobile"] .rc-modal-backdrop.rc-lightbox-backdrop` fullscreen layout rules beating `ui-styles-mobile.ts:40`; remove `ui-styles-attachments.ts:76-78` `62vh`/`60vh` caps so the stage fills the `visualViewport`-sized root cleanly in portrait, landscape, and tablet mobile PWA modes without altering desktop dashboard drawer modals.
2. **Unified Back-to-close overlay history (`ui-overlay-history.ts`):** Register shared `createModals`, the custom room-info sheet (`ui-chat.ts`), and the custom Serve Worker-delete modal (`ui-serve.ts`) into a LIFO overlay history controller active in mobile mode at all widths. Handle `popstate` before pane navigation, synchronize UI-driven close with `history.back()` without race on fast close/reopen, close active overlays on `select()`, ignore stale forward states, and skip `history.back()` during `destroy()`.
3. **Ciphertext IndexedDB LRU cache (`attachments-idb-cache.ts`):** Separate DB `'ws-remote-blob-cache'` (`blobs` + `meta` with `usedAt` & `hostId` indexes, running byte total), cap `min(256 MiB, Math.floor(0.20 * quota))` (fallback `64 MiB`) and `1,000` entries, pure LRU (no 7-day TTL), best-effort `navigator.storage.persist()` once, hook in `AttachmentViewer.load` before relay fetch with decrypt+sha256 verification and corrupt-entry self-heal, fail-open on all storage errors, wire `purgeHost(hostId)` across all revoke/unpair/disconnect/worker-teardown/deleteHost paths + `clearAll()`.
4. **Active-lease eviction fix & viewport lazy loading:** Protect leased (`refs > 0`) object URLs in `AttachmentURLCache` from count/byte eviction while bounding unleased entries, and load attachment cards lazily near the viewport with `IntersectionObserver` (with safe eager fallback when unavailable).

## Verification

1. **Fast frontend & build gates** (from `agents-plugin-tool/`):
   - `npm run --prefix frontend verify` (runs `typecheck`, `test`, `test:node`, contract check — including new overlay history, IDB ciphertext cache, revoke purge, and lease-pinned eviction tests)
   - `node frontend/build.mjs --target=site` (verifies `site/remote/app.mjs` standalone PWA bundle builds cleanly)
   - `node frontend/build.mjs --install` and `go test ./internal/frontendcontract/...`
2. **Targeted phone-viewport & desktop-drawer browser verification:**
   - Run a targeted browser check (e.g., Playwright / `-tags browser -run`) at phone viewport (`390×844` portrait + landscape) verifying `.rc-root[data-mode="mobile"] .rc-modal-backdrop.rc-lightbox-backdrop` fills the viewport (`align-items: stretch`, `padding: 0`, stage/image unconstrained by `60vh`), Back (`history.back()`) closes lightbox and non-lightbox modals/sheets without popping chat -> list, and desktop dashboard drawer (`data-mode` non-mobile) retains its existing modal presentation.
   - Note any real-device Safari/Android gesture Back verification remaining for live post-merge Owner `[check]` in `### Result`, and record any omitted broad browser suites per `frontend-fast-verify-policy-20261213`.
