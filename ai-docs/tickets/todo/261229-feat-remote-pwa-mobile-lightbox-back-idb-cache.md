---
title: 모바일 원격 PWA 이미지 전체화면 라이트박스·전체 모달 뒤로가기 닫기·암호문 IndexedDB LRU 캐시
related:
  261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers: refines (2554) at-rest attachment storage (adds sealed ciphertext IDB LRU while preserving zero plaintext at rest)
  261205-feat-remote-chat-tablet-mobile-ux-and-pwa-onboarding: extends mobile popstate Back handling to cover overlays before chat-to-list navigation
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

- **Mobile fullscreen lightbox, 3-surface LIFO overlay history, separate ciphertext cache, and lease-aware loading ((10405)=confirmed, autonomously settled under Owner's verified active per-topic rubber-stamp delegation):** Apply a mobile-only .rc-root[data-mode=mobile] fullscreen lightbox CSS override, leaving the desktop drawer untouched. Add a lightweight LIFO history-stack module covering all three modal/sheet surfaces: shared createModals, the ui-chat conversation-info sheet, and the ui-serve Worker-delete modal; close overlays on Back before pane navigation, auto-close them on notification room switch, and make rapid close/reopen race-safe. Use a separate ciphertext IndexedDB cache ws-remote-blob-cache (leaving the existing ws-remote-chat v1 chat DB schema untouched) with a min(256 MiB, 20% quota) budget and 1,000-entry cap, best-effort storage.persist(), corruption self-healing, and immediate per-host purge on every revoke/disconnect/unpair/reset path plus a full-cache purge helper. Protect active leases and use viewport-near lazy loading to fix the 24-image/64 MiB memory-eviction bug.
  - *Rejected:* Bloating the existing 30KB+ modules with this logic, or applying Back-close only to the shared modal instead of all three surfaces.
- **Standalone ticket placement, (2554) refinement, and compatibility tier ((10406)=confirmed, autonomously settled under Owner's verified active per-topic rubber-stamp delegation):** Keep this as the standalone feat ticket 261229-feat-remote-pwa-mobile-lightbox-back-idb-cache on impl/develop/ticket-pwa-mobile-lightbox-cache; it explicitly refines completed decision (2554) by keeping plaintext off disk and permitting only the separate ciphertext IndexedDB cache, with Compatibility Tier T0.
- **Sage and execution handoff policy ((10407)=confirmed option a, autonomously settled under Owner's verified active per-topic rubber-stamp delegation):** Proceed immediately with Sage design and completeness review, promote to ready/, and hand off execution to the Home Mac.
  - *Rejected:* Option b, parking the ticket in the todo/ backlog.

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
