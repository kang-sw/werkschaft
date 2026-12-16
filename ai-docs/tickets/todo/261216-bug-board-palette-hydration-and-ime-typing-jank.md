---
title: "검색창(Ctrl+Space) 12초 멈춤·O(N²) 버그 및 한글 타이핑 끊김 긴급 수정"
related:
  261216-feat-daemon-whiteboard-json-search-api: Track 2 structural replacement removing automatic full-board HTML hydration on palette open
  261213-epic-frontend-structural-perf-and-authoring-contract: parent frontend performance modernization context
  261215-bug-whiteboard-morphboard-selection-loss-and-hold-flag: sibling whiteboard live-update bug
---

# Fix Command Palette O(N²) Hydration Freeze, Dismissal Cancellation, Scoped IME Retry, and Single-Pass applySent

## Background

Profiling of two owner-captured Electron/Chromium traces on 2026-12-16 (`Trace-20261216T093121.json.gz` and `Trace-20261216T093407.json.gz`) on an active ~400-500-topic whiteboard revealed six compounded pre-existing client-side defects (verified not to be a regression in `c50f1a8c..c5970c72` and not a Go daemon, SSE/WebSocket, or GPU/Compositor bottleneck):

1. **12.33 s main-thread freeze (`keydown` input delay 12.38 s):** When Command Palette search hydration (`paletteHydrateOnce`) resolves lazy history for hundreds of topics, `virtualHydrateLazySearch` iterates all returned topics synchronously inside one unyielded `FireIdleCallback -> RunMicrotasks` callback (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js`). Each `boardBodyCache.set(...)` triggers `trimDroppableCaches` -> `dropOldestFromCache` (`agents-plugin-tool/internal/wswhiteboard/assets/residency-ledger.js`), which scans every cache entry and calls `virtualCacheProtected(k)`. Although `virtualCacheProtected(k)` unconditionally returns `true` while `virtualSearchActive` is true, it calls `virtualFindTopic(k)` (`querySelector`) *before* checking `virtualSearchActive`, burning ~10.55 s in ~100,000+ no-op DOM queries while evicting 0 entries, compounded by synchronous `virtualScalarMeta` walking, `outerHTML` serialization, `countDomNodes`, and `paletteRows()` in the same microtask.
2. **7 s of 85-100% CPU saturation in `wbUpdateSyncSteps` (3.57 s `querySelectorAll` / 4.09 s inclusive):** `wbUpdateSyncSteps` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-wbupdate-cards.js`) calls `api.beginPass(region("board"))` / `api.endPass()` *inside* the per-chip `for` loop, causing `indexSubtree` (`dashboard-wbupdate-state.js`) to run `board.querySelectorAll(CARD_SEL)` across the entire 500-topic board once per `.wbupdate-item-id` chip and discard the map immediately. During `boardStubSearch()`, `stubSettleTail` (`dashboard-board-stub.js`) re-invokes `wbUpdateSyncSteps()` after every 12-stub batch (34 batches in the trace).
3. **Uncancellable palette hydration after dismissal:** Closing the Command Palette (`agents-plugin-tool/frontend/src/command-modal.ts`, `frontend/src/lib/command-modal-adapters.ts`, `dashboard-tracker-palette.js`) ends search mode and clears local row caches, but supplies no cancellation token to `paletteHydrateOnce`. Outstanding stub-batch, lazy-history, and closed-page requests keep running and mutating board state after the palette closes.
4. **Korean IME typing jank (`InputLatency::Char` max 566.48 ms, p50 310.34 ms) & eager lazy-getter materialization:** `boardJsonRetry` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js`) binds globally to `focusout`, `compositionend`, and `wb:note-change`, unconditionally re-queuing board reconciliation on every unrelated Korean syllable `compositionend` whenever `boardPending` or `boardJsonReconcileDirty` is truthy. Meanwhile, staging copies in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js` copy topic properties in a way that evaluates lazy DOM getters instead of preserving property descriptors (`dashboard-board-json.js` pattern).
5. **4.25 s `applySent(true)` O(N) DOM scan during forced board swaps:** On forced swaps (`dashboard-board.js` -> `dashboard-composer-status.js`), `applySent(true)` skips `sentSig` caching and calls `boardItem(id)` (`dashboard-composer.js`, full `boardQ(...)` `querySelector`) once per sent ID instead of building one single-pass lookup `Map` as the scoped branch already does.

Track 2 (`261216-feat-daemon-whiteboard-json-search-api`) will structurally eliminate automatic 36.56 MB full-board HTML hydration on palette open. This ticket (Track 1) lands the bounded, low-risk client-side fixes immediately to eliminate the 12.33 s freeze, 7 s CPU saturation, post-dismissal background churn, and Korean IME typing jank.

## Decisions

- **(4950) Split into Track 1 (this ticket) and Track 2 (`261216-feat-daemon-whiteboard-json-search-api`):** Ship immediate, surgical client-side O(N²) bug fixes and palette-hydration cancellation first, then replace automatic full-board HTML hydration with a daemon JSON REST search API in a separate ticket.
  - **Rejected:** Bundling client O(N²) fixes and the daemon JSON search API into one combined ticket (delays immediate relief from 12.33 s freezes and 566 ms typing jank while backend search design and verification complete).
  - **Rejected:** Fixing only the client bugs and deferring the daemon JSON search API to unscheduled `todo/` backlog (client fixes alone cannot eliminate the 36.56 MB full-board HTML fetch while keeping exhaustive DOM-based search).

## Constraints

- **Implementation manuals (read before editing):**
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- **Compatibility tier: T0 (transparent).** Purely client-side JS/TS bug fixes; no wire protocol, HTTP endpoint, MCP tool, schema, or persisted format changes.
- **Built asset parity:** Any edit under `agents-plugin-tool/frontend/src/` must rebuild and commit updated bundled/embedded assets per `ai-docs/manuals/frontend-authoring.md`.
- **Unified wait criteria:** Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md`: add no fixed sleeps (`page.waitForTimeout`, fixed `setTimeout` waits, per-test timeout literals, or `node:test { timeout }` values); use condition-based waits and inherited harness defaults.
- **Host-neutral verification (`(3909)`):** Never hardcode a machine-specific remote offload profile name; check local `exec.lock_profiles` via `ws/config.get` and run local `ws/exec.locked` omitting `profile` when no remote offload profile is configured.
- **Preserved runtime invariants:**
  - `virtualCacheProtected` must preserve all residency-ledger protection guarantees (`residency-ledger.js`) once search ends; only the redundant `virtualFindTopic` DOM lookup while `virtualSearchActive` is true is short-circuited.
  - Cancelling search-only hydration batches on palette close must not cancel or break explicit selected-target jump navigation or unrelated non-search board hydration/loads.
  - Scoping `boardJsonRetry` must preserve explicit pending-pill release and deferred board reconciliation when a board-owned editor finishes composition, loses focus, or emits `wb:note-change`.
  - `wbUpdateSyncSteps` shared pass must always release `api.endPass()` inside a `try / finally` block before any async yield so stale DOM indexes never leak across frames or mutations.
  - `applySent(true)` single-pass indexing must cover the exact four item classes (`.card`, `.arow`, `.ckrow`, `.srow`), preserve first-match ordering across all board containers, and still force reapplication after DOM replacement.
- **Explicitly out of scope (deferred):**
  - Removing automatic full-board HTML hydration via a daemon JSON REST search API (Track 2: `261216-feat-daemon-whiteboard-json-search-api`).
  - Re-architecting canonical detached-DOM retention (`boardRendered`, `boardLatest.html`, `boardPaged`) beyond preserving lazy descriptors in staging copies.
  - Secondary non-P0 swap hotspots (`syncPills`, `boardDialSync` read-after-write, `capsules.js` `modalOpen` keydown) unless trivially safe and directly adjacent.

## Phases

### Phase 1: Fix palette hydration O(N²) loops, dismissal cancellation, scoped IME retry, and single-pass applySent

Deliver six surgical client-side fixes across `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, and `agents-plugin-tool/frontend/src/`, rebuild frontend bundles, and add focused regression tests:

1. **Short-circuit `virtualCacheProtected` during active search (`dashboard-board-virtual.js`):**
   - Check `virtualSearchActive` *before* calling `virtualFindTopic(k)` so `trimDroppableCaches` / `dropOldestFromCache` never execute O(N²) `querySelector` scans while search protection is active.
   - Keep all non-search protection checks (`sec`, near/wanted/mounting/landing/ledger state) unchanged.
2. **Yield-budget the post-hydration cache/metadata loop (`dashboard-board-virtual.js`):**
   - Replace the single unyielded `ns.forEach` synchronous loop in `virtualHydrateLazySearch().then(...)` (which runs `virtualScalarMeta`, `outerHTML`, `boardBodyCache.set`, and `onUpdate`) with bounded per-slice batches that yield across real task/frame boundaries.
   - Validate search generation and session ownership before processing each slice and before invoking completion/update callbacks, abandoning stale work cleanly if the palette closed or session switched.
3. **Make palette hydration cancellable on dismissal (`frontend/src/command-modal.ts`, `frontend/src/lib/command-modal-adapters.ts`, `dashboard-tracker-palette.js`, and its stub/history/closed-page hydration entrypoints):**
   - Introduce a per-session/per-open hydration generation or cancellation token passed through `ensureHydrated` / `paletteHydrateOnce`.
   - When the Command Palette closes or a newer search session supersedes it, immediately cancel subsequent search-only `boardStubSearch` batches, `hydrateHistory` / `virtual.hydrateLazySearch` slices, and `loadClosed` pagination loops, and drop stale in-flight completions.
   - Preserve pending selected-target jump navigation and unrelated non-search board loads.
4. **Share one board index pass in `wbUpdateSyncSteps` and coalesce rapid stub-batch settlement (`dashboard-wbupdate-cards.js`, `dashboard-wbupdate-state.js`, `dashboard-board-stub.js`):**
   - Hoist `api.beginPass(region("board"))` / `api.endPass()` outside the per-chip `for` loop in `wbUpdateSyncSteps`, wrapping the loop in `try { ... } finally { api.endPass(); }` so a single `querySelectorAll(CARD_SEL)` index serves every chip in that synchronous pass and is always released before yielding.
   - Coalesce redundant full-chip `wbUpdateSyncSteps` reruns across back-to-back search stub batches in `stubSettleTail` / `stubTailSteps` so 34 rapid batches do not trigger 34 full-board chip sweeps.
5. **Scope `boardJsonRetry` listeners and preserve lazy topic descriptors in staging (`dashboard-board-json.js`, `dashboard-board-staging.js`):**
   - Scope `boardJsonRetry` (`focusout`, `compositionend`, `wb:note-change`) so unrelated inputs (e.g., main chat composer Korean IME `compositionend`) do not re-queue full board reconciliation when no board editor or dirty/conflicted board key requires retry, while preserving explicit pending-pill release and board-editor deferred updates.
   - Update staging object copies in `dashboard-board-staging.js` to preserve lazy topic getters via property-descriptor copying (matching the existing descriptor-preservation pattern in `dashboard-board-json.js`) rather than eagerly evaluating getters into retained DOM nodes.
6. **Build one single-pass item-ID `Map` in `applySent(true)` (`dashboard-composer-status.js`, `dashboard-composer.js`):**
   - Replace per-ID `boardItem(id)` full-DOM `querySelector` calls in `applySent(true)` (both `index.forEach` and `prevSent` loops) with a single-pass `Map` built once over `.card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]` across board containers, preserving first-match ordering and forced reapplication after DOM replacement.

#### Verification

- Rebuild frontend assets (`npm run build` in `agents-plugin-tool/frontend`) and verify embedded asset parity (`generated_assets.go` / asset drift test).
- Add/update fast unit tests (Node test runner / JS tests per `frontend-authoring.md`) verifying:
  - `virtualCacheProtected` executes zero `virtualFindTopic`/`querySelector` lookups when `virtualSearchActive` is true, and still enforces normal protections when false.
  - `virtualHydrateLazySearch` yields across bounded slices and stops processing when search generation or session changes mid-flight.
  - Closing the Command Palette cancels remaining search-only stub/history/closed-page hydration batches without breaking an in-flight explicit target jump.
  - `wbUpdateSyncSteps` calls `beginPass`/`endPass` once per pass (including cleanup on exception) rather than once per chip, and stub settlement coalesces rapid batches.
  - `boardJsonRetry` ignores unrelated `compositionend` events outside board editors while still reconciling board-owned pending edits; staging copy preserves lazy topic descriptors without invoking getters.
  - `applySent(true)` resolves all four item classes in a single DOM pass with first-match ordering and updates both current and cleared (`prevSent`) marks.
- Run targeted verification (fast-verification-first, host-neutral via `ws/exec.locked` per local `exec.lock_profiles`): frontend typecheck/build + Node unit tests + relevant Go `wsdashboard` / `wswhiteboard` unit & browser regression tests (`go test -tags browser` for palette/board if available on host) and `go vet`.
