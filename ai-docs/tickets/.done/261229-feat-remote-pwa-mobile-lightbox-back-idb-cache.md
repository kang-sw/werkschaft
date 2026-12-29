---
title: 모바일 원격 PWA 이미지 전체화면 라이트박스·전체 모달 뒤로가기 닫기·암호문 IndexedDB LRU 캐시
related:
  261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers: refines (2554) at-rest attachment storage (adds sealed ciphertext IDB LRU while preserving zero plaintext at rest)
  261205-feat-remote-chat-tablet-mobile-ux-and-pwa-onboarding: extends mobile popstate Back handling to cover overlays before chat-to-list navigation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d3e052d858dbb855
sage-review-completeness-reviewed: d3e052d858dbb855
promoted: 2026-12-29
completed: 2026-12-29
---

# Upgrade Mobile Remote PWA with Fullscreen Image Lightbox, Back-to-Close Across All Modals/Sheets, Ciphertext IndexedDB LRU Cache, and Active-Lease Eviction Fix

## Background

Mobile remote PWA (`site/remote` + `agents-plugin-tool/frontend/src/remote-chat/`) users experience three compounding UX and performance issues with images and overlays:

1. **Image lightbox renders as a cramped bottom sheet instead of fullscreen:** `ui-lightbox.ts:49-50` opens inside the shared modal (`host.panel()` in `ui-modals.ts:16-56`), which `ui-styles-mobile.ts:40` (`@media (max-width:767px)` + `data-layout="mobile"`) aligns to the bottom (`align-items: flex-end`) with safe-area padding, while `ui-styles-attachments.ts:76-78` caps the card at `92%`, stage at `62vh`, and image at `60vh` (over base caps of card `94%` / `min(960px,100%)`, stage `72vh`, and image `70vh` at `ui-styles-attachments.ts:34,38,40`, which still apply at `>=768px`). `vh` units do not follow the `visualViewport`-sized mount element (`ui-shell.ts:121-133`). Landscape images shrink into a small bottom box that clips pinch-zoom inside `overflow: hidden`.
2. **Mobile Back button ignores open overlays:** `ui-shell.ts:81-91` handles `popstate` only for mobile chat-to-list navigation (and pushes nothing at `>=768px` tablet/landscape widths). Pressing Back while the lightbox or another modal/sheet is open either navigates chat -> list underneath the stuck overlay or exits the PWA immediately.
3. **No persistent image cache + visible-card eviction bug:** Every full image fetches `GET {relay}/v1/blobs/{blob_id}` with `cache: "no-store"` (relay serves `private, no-store`, no ETag, 7-day TTL then 404). `AttachmentURLCache` (`attachments-cache.ts:6-29`) is memory-only (`24` entries / `64 MiB`), drops entries on conversation switch/reload, and evicts oldest `Map` entries without checking active `refs` leases (`attachments-viewer.ts:62-81,114-119`). Because `ui-attachments.ts:85-86` resolves every rendered image card eagerly (files resolve only on download), timelines with >24 images or >64 MiB actively evict visible cards and flip them to `"unavailable"`. `release()` also revokes the object URL as soon as `refs` reaches zero (`attachments-viewer.ts:74-82`), so no unleased entry is retained today.

Note: The shared tree has three backdrop/dialog implementations (`ui-modals.ts:16-56`, `ui-chat.ts:287-325`, `ui-serve.ts:265-347`). `createServe` runs only when `capabilities.serve` is set, which defaults to desktop mode (`ui-shell.ts:40,147`), so a mobile mount reaches the Worker-delete modal only through a `capabilities.serve` override.

Note: Desktop dashboard remote-chat drawer (`wsdashboard/remote_chat_asset.go`) shares `frontend/src/remote-chat/` UI code, so lightbox fullscreen CSS and mobile Back history handling must remain scoped to mobile PWA mode (`data-mode="mobile"`).

## Decisions

- **Sealed ciphertext IndexedDB LRU cache + active-lease eviction fix (`(10391)=a`, refines `(2554)`):** Persist **sealed ciphertext** (raw encrypted bytes as fetched from the relay, never decrypted plaintext) in a dedicated IndexedDB LRU cache capped at `min(256 MiB, 20% of navigator.storage.estimate().quota)` to eliminate repeat relay downloads across conversation switches and reloads while honoring the zero-plaintext-at-rest posture of `(2554)` (`261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers:48`). Fix the 24-entry / 64 MiB visible-card eviction defect in the same ticket.
  - *Rejected:* Storing decrypted plaintext images in IndexedDB reversing `(2554)` (`(10391)=b`); deferring disk caching and only fixing the 24-entry / 64 MiB memory eviction bug (`(10391)=c`).
- **Pure LRU retention past relay 7-day expiry (`(10392)=a`):** Retain locally cached ciphertext blobs under pure LRU eviction (plus per-host purge only on the host-invalidation/revoke/unpair paths listed in (10441), not on transient transport disconnects or adapter resets) rather than expiring them at the relay's 7-day TTL, so previously viewed images stay viewable locally even after the relay deletes them.
  - *Rejected:* Enforcing a 7-day local TTL matching the relay's retention window (`(10392)=b`).
- **Back-to-close across ALL mobile PWA modals and sheets (`(10393)=a`):** Wire mobile Back (`popstate`) closing consistently across the image lightbox AND all other mobile PWA modals and sheets (shared `createModals` host + custom room-info sheet + custom Serve Worker-delete modal), never changing the underlying chat/list pane when Back closes an overlay.
  - *Rejected:* Applying Back-to-close only to the image lightbox while leaving other mobile modals/sheets unchanged (`(10393)=b`).

- **Mobile fullscreen lightbox, 3-surface LIFO overlay history, separate ciphertext cache, and lease-aware loading ((10405)=confirmed, autonomously settled under Owner's verified active per-topic rubber-stamp delegation):** Apply a mobile-only .rc-root[data-mode=mobile] fullscreen lightbox CSS override, leaving the desktop drawer untouched. Add a lightweight LIFO history-stack module covering all three modal/sheet surfaces: shared createModals, the ui-chat conversation-info sheet, and the ui-serve Worker-delete modal; close overlays on Back before pane navigation, close overlays on notification room switch except the approvals panel, and make rapid close/reopen race-safe. Use a separate ciphertext IndexedDB cache ws-remote-blob-cache (leaving the existing ws-remote-chat v1 chat DB schema untouched) with a min(256 MiB, 20% quota) budget and 1,000-entry cap, best-effort storage.persist(), corruption self-healing, and immediate per-host purge only on the host-invalidation/revoke/unpair paths listed in (10441), not on transient transport disconnects or adapter resets plus a full-cache purge helper. Protect active leases and use viewport-near lazy loading to fix the 24-image/64 MiB memory-eviction bug.
  - *Rejected:* Bloating the existing 30KB+ modules with this logic, or applying Back-close only to the shared modal instead of all three surfaces.
- **Standalone ticket placement, (2554) refinement, and compatibility tier ((10406)=confirmed, autonomously settled under Owner's verified active per-topic rubber-stamp delegation):** Keep this as the standalone feat ticket 261229-feat-remote-pwa-mobile-lightbox-back-idb-cache on impl/develop/ticket-pwa-mobile-lightbox-cache; it explicitly refines completed decision (2554) by keeping plaintext off disk and permitting only the separate ciphertext IndexedDB cache, with Compatibility Tier T0.
- **Sage and execution handoff policy ((10407)=confirmed option a, autonomously settled under Owner's verified active per-topic rubber-stamp delegation):** Proceed immediately with Sage design and completeness review, promote to ready/, and hand off execution to the Home Mac.
  - *Rejected:* Option b, parking the ticket in the todo/ backlog.
- **Purge triggers follow host invalidation, not transport disconnects ((10441)=confirmed, auto-confirmed announced):** `purgeHost(hostId)` runs when a host record is invalidated: relay close `4001` revoke (`adapters.ts:231-236`, `broker-receive.ts:162-173`), account-roster revoke (`account-service.ts:151-157` through `onHostChanged`), `deleteHost` (`storage.ts:141,402`, no production caller today), and the Serve disconnect / Worker-teardown success paths (`ui-serve.ts:120-133,317-345`) when a cache instance exists. The Serve trigger drops unleased in-memory entries only: its host is the local adapter, stored with status `local` (`remote-chat.ts:84`), so (10446) never lets a disk entry for it persist. The transient `SocketHostAdapter.disconnect()` (`adapters-base.ts:226`), which gap resync (`ui-shell.ts:116`), adapter replacement, and `broker.close()` call on healthy paired hosts, never purges. Purging there would defeat the `(10391)=a` goal of no repeat downloads across reloads. The "reset" in (10405) maps to no additional trigger: the only reset in the tree, `resetAdapterState` (`broker-receive.ts:88-91`), runs on adapter replacement. `clearAll()` is a tested helper with no production caller in this ticket.
- **Off-screen cards release their lease ((10442)=confirmed, auto-confirmed technical):** An image card that leaves the near-viewport margin releases its lease and returns to its thumbnail placeholder at the same height; re-entry resolves again from the unleased memory LRU or the ciphertext cache. Pinning `refs > 0` would otherwise make decrypted-blob memory grow with timeline length, which `frontend-authoring.md` section 4 (bounded protection leases) forbids.
  - *Rejected:* Holding every card's lease until its row is swept - pinned leases would be unbounded.
- **The approvals panel survives `select()` ((10443)=confirmed, auto-confirmed announced):** `select()` closes every open overlay except the approvals panel (`ui-approvals.ts:118`). Approval notifications open that panel together with a room selection (`remote-chat.ts:100-114,123-129`), sometimes before the room exists, and `notification-routing.test.ts:130-166` pins the panel staying open.
- **The overlay module owns history sequencing ((10444)=confirmed, auto-confirmed technical):** All `pushState`/`replaceState`/`back` calls for overlays and pane navigation go through `ui-overlay-history.ts`, which defers a chat push until any pending overlay pop has settled. Required end states: after close-then-select (`ui-modals.ts:208`) or `select()` over an open overlay, history is `[list, chat]` and Back returns to the list; when the approvals panel stays open over a new selection, Back closes the panel first and then returns chat to list.
  - *Rejected:* Calling `history.back()` per close and pushing chat state immediately - the asynchronous traversal then removes the new chat entry and lands on the list.
- **Memory cap semantics, cache key, and in-memory purge ((10445)=confirmed, auto-confirmed technical):** The 24-entry / 64 MiB caps count all entries, but eviction removes only unleased ones, so leased entries may exceed the caps temporarily and nothing unleased is retained while they do. The IndexedDB primary key is `[hostId, blobId]`. `purgeHost(hostId)` also drops that host's unleased in-memory entries; leased ones go on release.
  - *Rejected:* Counting only unleased entries - total decrypted memory would exceed the documented 64 MiB more often; keying by `blobId` alone - it cannot separate hosts for purge.
- **Purge cannot be undone or lost ((10446)=confirmed, auto-confirmed technical):** A put commits only if the host is still `paired` and no purge for it started after the fetch began. Opening the cache sweeps entries whose host is absent from the store or not `paired`, which also retries a purge that failed earlier.
  - *Rejected:* Trigger-only purge - an in-flight put or a failed delete would leave revoked-host ciphertext until LRU eviction.
- **One warning per failure kind ((10447)=confirmed, auto-confirmed technical):** Cache failures (open blocked, quota, corrupt record, failed purge) emit one `console.warn` per kind per mount, without host ids, blob ids, or file names.
  - *Rejected:* Silent fail-open - a disabled cache or failed purge would look healthy; a new Settings row - it needs strings in all 11 locales for a developer signal.

## Constraints

- **Compatibility tier:** T0 (`ai-docs/manuals/release-compatibility.md`) — client-only mobile remote PWA changes plus a separate regenerable IndexedDB cache (`ws-remote-blob-cache`); zero relay wire protocol, `ws-remote-chat` v1 schema, MCP, or manifest changes.
- **Zero plaintext at rest (`(2554)` refinement):** Never store decrypted image bytes, plaintext thumbnails, or object URLs in IndexedDB or Cache API; persist ONLY relay-equivalent sealed ciphertext `ArrayBuffer`s in `'ws-remote-blob-cache'`, and always verify `sha256` after decryption on every cache hit. Limit of this guarantee: attachment descriptors, including `cek`, already persist on message records in `ws-remote-chat` (`(2560)`), so ciphertext and keys share one browser profile. The cache keeps decrypted bytes off disk; it does not protect against someone who can read the profile, and `(10392)=a` extends that exposure past the relay's 7-day deletion.
- **Desktop drawer isolation:** `wsdashboard/remote_chat_asset.go` shares `frontend/src/remote-chat/`. Fullscreen lightbox CSS and overlay history push/popstate must be strictly gated to mobile PWA mode (`data-mode="mobile"`).
- **Bounded residency & performance (`ai-docs/manuals/performance.md`, `ai-docs/manuals/frontend-authoring.md`):**
  - Cache eviction must use indexed `usedAt` lookups and a tracked byte total (no full-table scans on hot paths).
  - All IndexedDB errors (`QuotaExceededError`, private-browsing/blocked storage, corrupt records) must fail open cleanly without breaking image viewing or touching `'ws-remote-chat'`, with the (10447) warning as the only signal.
  - Cleanly release `IntersectionObserver`s, object URLs, event listeners, and overlay history registrations on unmount/`destroy()`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`)
- **No static-only sign-off:** Initial root-cause diagnosis was from source inspection only; verification MUST include real phone-viewport browser geometry checks for the fullscreen lightbox and pinch-zoom stage.

## Prior Decisions

- 261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers (2026-12-08, Decisions): "decrypted bytes and previews live only in a bounded in-memory object-URL LRU (auto-confirmed technical `(2554)`" — bearing: constrains
- 261207-feat-remote-pwa-attachments-ws-attach-and-approved-transfers (2026-12-08, Decisions): "PWA IndexedDB remains schema version `1` with no new object store" — bearing: constrains
- 0160f25a2a (2026-12-08, commit): "Defer pointer capture until pan or pinch and retain the initial image hit for touch taps." — bearing: constrains
- 49b5b90657 (2026-12-08, commit): "Keep the image CSS-fitted and transform it to avoid natural-size layout jumps." — bearing: constrains
- e3ee35f2b7 (2026-12-08, commit): "Leases are released per row: reconcileKeyedChildren removes nodes silently, so cards.sweep(timeline) runs after each reconcile" — bearing: constrains
- 261206-feat-account-shared-relay-mobile-approver-and-agent-mesh (2026-12-06, Decisions): "PWA account state uses a separate IndexedDB database" — bearing: supports
- aff68344cc (2026-12-05, commit): "Use event-driven, coalesced animation frames with explicit cleanup so keyboard resizing and scrolling create no idle frame loop." — bearing: constrains
- 261205-feat-remote-chat-tablet-mobile-ux-and-pwa-onboarding (2026-12-05, Phase 2): "Back pops cleanly to the list." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/remote-chat.ts, agents-plugin-tool/frontend/src/remote-chat/, agents-plugin-tool/internal/wsdashboard/ browser test |
| scope.surface | cross-module | shell, modals, chat, attachments viewer, broker/account revoke seams, mobile bootstrap |
| scope.new_public_symbol | yes | module exports of ui-overlay-history.ts and attachments-idb-cache.ts, both absent from the tree |
| scope.new_type_contract | yes | disk-cache interface consumed by AttachmentViewer options, overlay registration handle, ws-remote-blob-cache record shape |
| scope.test_surface | new-files | overlay-history and idb-cache Node tests plus one browser geometry test; existing attachments-viewer.test.ts, ui-attachments.test.ts |
| complexity.reuse_points | confirmed | view-frame.ts#L294-L320 IntersectionObserver, storage.ts IndexedDB open pattern, blob-crypto.ts openBlob/sha256Hex, account-idb-fixture.test.ts |
| complexity.side_effect_risk | high | browser history shared with chat pane navigation; revoke paths gain a cache side effect; shared desktop drawer code |
| risk.correctness | high | async history.back/popstate races, lease and eviction lifecycle, IndexedDB transaction ordering |
| risk.fit | moderate | extends shared createModals and AttachmentViewer used by both mounts, gated to mobile mode |
| risk.test | high | fixture lacks cursors and key ranges; needs real-browser phone geometry; device Back gesture stays a manual check |
| risk.security_or_contract | high | sealed bytes persist at rest under the (2554) refinement; purge on revoke; no wire or v1 schema change |

## Phases

### Phase 1: Mobile Fullscreen Lightbox, 3-Surface Back-to-Close Overlay History, Ciphertext IDB LRU Cache, and Lease-Protected URL Cache

**Target files (grounded):**
- New modules:
  - `agents-plugin-tool/frontend/src/remote-chat/ui-overlay-history.ts`
  - `agents-plugin-tool/frontend/src/remote-chat/attachments-idb-cache.ts`
- Updated modules:
  - `agents-plugin-tool/frontend/src/remote-chat/ui-lightbox.ts` (tag `.rc-lightbox-backdrop`, integrate fullscreen geometry)
  - `agents-plugin-tool/frontend/src/remote-chat/ui-styles-attachments.ts` (remove the mobile `92%`/`62vh`/`60vh` caps, override the base `94%`/`960px`/`72vh`/`70vh` caps in mobile mode, add `.rc-root[data-mode="mobile"] .rc-modal-backdrop.rc-lightbox-backdrop` fullscreen rules)
  - `agents-plugin-tool/frontend/src/remote-chat/ui-styles-mobile.ts` (confirm selector order/specificity compatibility)
  - `agents-plugin-tool/frontend/src/remote-chat/ui-modals.ts`, `ui-chat.ts`, `ui-serve.ts`, `ui-shell.ts` (register all 3 overlay surfaces with `ui-overlay-history.ts`, check overlays in `popstate` before pane switch, close overlays in `select()` except the approvals panel per (10443), sequence history per (10444), avoid `history.back()` on `destroy()`)
  - `agents-plugin-tool/frontend/src/remote-chat/attachments-cache.ts`, `attachments-viewer.ts`, `ui-attachments.ts` (lease-aware eviction pinning `refs > 0`, viewport-gated lazy loading via `IntersectionObserver`, `diskCache` hook before relay fetch + post-verify put + corrupt-hit delete/refetch)
  - `agents-plugin-tool/frontend/src/remote-chat.ts`, `agents-plugin-tool/frontend/src/remote-chat/ui-attachments-mount.ts` (create the `attachments-idb-cache.ts` instance for the mobile bootstrap only and pass it to the `AttachmentViewer` constructed at `ui-attachments-mount.ts:17`; the desktop drawer builds the same viewer and gets no disk cache)
  - `agents-plugin-tool/frontend/src/remote-chat/adapters.ts`, `account-service.ts`, `broker-receive.ts`, `storage.ts`, `broker.ts`, `ui-serve.ts` (invoke `purgeHost(hostId)` on the paths listed in (10441), plus expose `clearAll()`)
- Tests:
  - New `agents-plugin-tool/frontend/src/remote-chat/ui-overlay-history.test.ts` (holds every new overlay case, because `ui-layout.test.ts` is 39,665 B against the 40,960 B `git.merge_size_soft_bytes` guard and stays unchanged; use a history fake whose `back()`/`go()` deliver `popstate` asynchronously, since the `ui-layout.test.ts:351-353` fake is synchronous and hides the race; cover popstate across all 3 surfaces, with the Serve modal mounted through a `capabilities.serve` override, LIFO stacking, UI close + rapid reopen race, tablet `>=768px`, programmatic `select()` notification while overlay open, picker close-then-select landing on the new chat with Back returning to the list, approvals panel surviving `select()`, `destroy()` no-back, stale forward entry ignored)
  - `agents-plugin-tool/frontend/src/remote-chat/attachments-viewer.test.ts` (pinned active leases never evicted under >24 entries / >64 MiB; unleased entries obey caps; IDB ciphertext cache hit without relay fetch; corrupt/hash-mismatch entry deleted and refetched; `QuotaExceededError` swallowed cleanly; LRU byte & 1,000-entry eviction; `purgeHost(hostId)` and `clearAll()`; `storage.persist()` called once best-effort)
  - `agents-plugin-tool/frontend/src/remote-chat/ui-attachments.test.ts` (`.rc-lightbox-backdrop` class, viewport lazy load / fallback, lightbox close & lease lifecycle)
  - Existing `agents-plugin-tool/frontend/src/remote-chat/notification-routing.test.ts:130-166` passes unchanged
  - New `agents-plugin-tool/frontend/src/remote-chat/attachments-idb-cache.test.ts` (put refused after a purge or for a non-paired host, open-time sweep, one warning per failure kind; reusing `account-idb-fixture.test.ts` `indexedDBFixture()`, which has no cursors, key ranges, or `clear()` today and must be extended for ordered `usedAt` lookups)
  - New `-tags browser` test in `agents-plugin-tool/internal/wsdashboard/` (reuse the esbuild + Playwright harness of `remote_chat_group_sender_browser_test.go` and `testdata/remote-chat-group-sender.browser.cjs`) verifying fullscreen lightbox geometry (`100%` backdrop/card/stage, no `60vh` clip; at 2x zoom the transformed image spans the full stage and is clipped only by the viewport-sized stage; desktop drawer unaffected) and Back closing the lightbox and one non-lightbox modal over an open chat without returning to the list

**Implementation scope:**
1. **Fullscreen mobile image lightbox:** Add `.rc-lightbox-backdrop` to the lightbox backdrop in `ui-lightbox.ts`; add `.rc-root[data-mode="mobile"] .rc-modal-backdrop.rc-lightbox-backdrop` fullscreen layout rules beating `ui-styles-mobile.ts:40`; remove the `ui-styles-attachments.ts:76-78` caps and override the base caps at `:34,38,40` in mobile mode so the stage fills the `visualViewport`-sized root cleanly in portrait, landscape, and tablet mobile PWA modes without altering desktop dashboard drawer modals.
2. **Unified Back-to-close overlay history (`ui-overlay-history.ts`):** Register shared `createModals`, the custom room-info sheet (`ui-chat.ts`), and the custom Serve Worker-delete modal (`ui-serve.ts`) into a LIFO overlay history controller active in mobile mode at all widths. Handle `popstate` before pane navigation, synchronize UI-driven close with `history.back()` without race on fast close/reopen, close active overlays on `select()` except the approvals panel (10443), own all history sequencing between overlay closes and pane navigation (10444), ignore stale forward states, and skip `history.back()` during `destroy()`.
3. **Ciphertext IndexedDB LRU cache (`attachments-idb-cache.ts`):** Separate DB `'ws-remote-blob-cache'` (`blobs` + `meta` keyed by `[hostId, blobId]` with `usedAt` & `hostId` indexes, running byte total), cap `min(256 MiB, Math.floor(0.20 * quota))` (fallback `64 MiB`) and `1,000` entries, pure LRU (no 7-day TTL), best-effort `navigator.storage.persist()` once, hook in `AttachmentViewer.load` before relay fetch with decrypt+sha256 verification and corrupt-entry self-heal, fail-open on all storage errors with the (10447) warning, guard puts and sweep on open per (10446), wire `purgeHost(hostId)` across the paths listed in (10441) + `clearAll()`.
4. **Active-lease eviction fix & viewport lazy loading:** Protect leased (`refs > 0`) object URLs in `AttachmentURLCache` from count/byte eviction while retaining released entries as a bounded unleased LRU with the (10445) cap semantics, and load image cards lazily near the viewport with `IntersectionObserver`, releasing the lease when a card leaves that margin per (10442) (with safe eager fallback when unavailable; `view-frame.ts:294-320` is the in-tree near-viewport precedent).

## Verification

1. **Fast frontend & build gates** (from `agents-plugin-tool/`):
   - `npm run --prefix frontend verify` (runs `typecheck`, `test`, `test:node`, contract check — including new overlay history, IDB ciphertext cache, revoke purge, and lease-pinned eviction tests)
   - `node frontend/build.mjs --target=site` (verifies `site/remote/app.mjs` standalone PWA bundle builds cleanly)
   - `node frontend/build.mjs --install` and `go test ./internal/frontendcontract/...`
2. **Targeted phone-viewport & desktop-drawer browser verification:**
   - Run a targeted browser check (e.g., Playwright / `-tags browser -run`) at phone viewport (`390×844` portrait + landscape) verifying `.rc-root[data-mode="mobile"] .rc-modal-backdrop.rc-lightbox-backdrop` fills the viewport (`align-items: stretch`, `padding: 0`, stage/image unconstrained by `60vh`), Back (`history.back()`) closes lightbox and non-lightbox modals/sheets without popping chat -> list, and desktop dashboard drawer (`data-mode` non-mobile) retains its existing modal presentation.
   - Note any real-device Safari/Android gesture Back verification remaining for live post-merge Owner `[check]` in `### Result`, and record any omitted broad browser suites per `frontend-fast-verify-policy-20261213`.

### Result (a11d931f8d) - 2026-12-29

The mobile PWA now fills the visual viewport with the lightbox. A single history controller closes shared modals, room info and Serve worker deletion in LIFO order before pane navigation. Selecting a chat preserves approvals. The desktop drawer retains its modal layout and history behavior.

Mobile attachments use a separate, regenerable `ws-remote-blob-cache` database. Only sealed payloads and cache metadata persist. The viewer decrypts and verifies SHA-256 on each disk hit, removes corrupt entries and falls back to the relay. Indexed recency orders ties. Limits are 1,000 entries and the smaller of 256 MiB or 20% of quota, with a 64 MiB fallback. The opening sweep and committed host invalidations remove stale data. A shared generation fences in-flight writes across connections, conservatively skipping older writes even for unaffected hosts while deleting only the target host. Transient transport disconnects leave paired data intact. Compatibility stays T0 with `ws-remote-chat` v1 and relay contracts unchanged.

Near-viewport image cards and open lightboxes pin their URLs. Released URLs share the 24-entry, 64 MiB memory budget. Full review identified completed file downloads that could pin URLs until row disposal. Commit `a11d931f8d` releases each lease after browser handoff and resolves repeat saves on demand. Headless Chromium delivered five downloads under each of two limits, retaining at most one URL at a one-entry limit and zero oversized URLs at a one-byte limit.

- Focused Node tests passed 155/155. Isolated suites passed for overlay history (12), IndexedDB (44), invalidation (21), viewer (28), attachment UI (17) and notification routing (10). Chromium probes covered cross-mount reuse, corruption recovery, same-tick LRU, zero quota and purge across close and reopen.
- `TestRemoteChatLightboxBrowser` passed without skips under `-tags browser`. Matched stage sizes changed from 338×506 to 390×844 in portrait, 788×216 to 844×390 in landscape and 928×538 to 1024×768 on tablet. The desktop drawer stayed 764×625 at 1440×900. The test checked 2× zoom clipping, Back closing overlays above chat, and desktop history.
- `npm run --prefix frontend verify` passed both typechecks, 5,827/5,827 frontend tests, Node groups (5,563 passed with 3 optional skips and 322/322), and contracts. The three Chromium cases passed in a separate 21/21 run. Site and install builds passed (1 and 109 bundles). All three esbuild size flags also appeared on base `45627b8829`. No new warnings.
- Full `frontendcontract`, both wait ratchets with zero new baselines, Windows static guards, CSS class collision and browser tag guards passed. `go vet ./...` passed for Darwin, Linux and Windows with and without the browser tag. `git diff --check` passed.
- Four large read-only reviewers covered `45627b8829..0d31705640`. Four fresh large reviewers checked the repair through `a11d931f8d` with no Critical or Important findings left.
- Broad browser suites were omitted under `frontend-fast-verify-policy-20261213`. The Owner's live post-merge check remains for real-device Mobile Safari and Android Back gestures.
