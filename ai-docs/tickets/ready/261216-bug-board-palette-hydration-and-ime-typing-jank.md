---
title: "검색창(Ctrl+Space) 12초 멈춤·O(N²) 버그 및 한글 타이핑 끊김 긴급 수정"
related:
  261216-feat-daemon-whiteboard-json-search-api: Track 2 structural replacement removing automatic full-board HTML hydration on palette open
  261213-epic-frontend-structural-perf-and-authoring-contract: parent frontend performance modernization context
  261215-bug-whiteboard-morphboard-selection-loss-and-hold-flag: sibling whiteboard live-update bug
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 481028ccc699f47e
sage-review-completeness-reviewed: 481028ccc699f47e
---

# Fix Command Palette O(N²) Hydration Freeze, Dismissal Cancellation, Scoped IME Retry, and Single-Pass applySent

## Background

The owner reported the following findings from two Electron/Chromium traces on 2026-12-16 (`Trace-20261216T093121.json.gz` and `Trace-20261216T093407.json.gz`) on an active ~400-500-topic whiteboard (traces unavailable in this checkout). Timings, counts, payload size, exclusion of daemon, transport and GPU bottlenecks, and attribution outside `c50f1a8c..c5970c72` are reported evidence only. Source inspection confirms the following client-side work.

1. **12.33 s main-thread freeze (`keydown` input delay 12.38 s):** When Command Palette search hydration (`paletteHydrateOnce`) resolves lazy history for hundreds of topics, `virtualHydrateLazySearch` iterates all returned topics synchronously inside one unyielded `FireIdleCallback -> RunMicrotasks` callback (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js`). Each `boardBodyCache.set(...)` triggers `trimDroppableCaches` -> `dropOldestFromCache` (`agents-plugin-tool/internal/wswhiteboard/assets/residency-ledger.js`), which scans every cache entry and calls `virtualCacheProtected(k)`. Although `virtualCacheProtected(k)` unconditionally returns `true` while `virtualSearchActive` is true, it calls `virtualFindTopic(k)` (`querySelector`) *before* checking `virtualSearchActive`, burning ~10.55 s in ~100,000+ no-op DOM queries while evicting 0 entries, compounded by synchronous `virtualScalarMeta` walking, `outerHTML` serialization, `countDomNodes`, and `paletteRows()` in the same microtask.
2. **7 s of 85-100% CPU saturation in `wbUpdateSyncSteps` (3.57 s `querySelectorAll` / 4.09 s inclusive):** `wbUpdateSyncSteps` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-wbupdate-cards.js`) calls `api.beginPass(region("board"))` / `api.endPass()` *inside* the per-chip `for` loop, causing `indexSubtree` (`dashboard-wbupdate-state.js`) to run `board.querySelectorAll(CARD_SEL)` across the entire 500-topic board once per `.wbupdate-item-id` chip and discard the map immediately. `STUB_BATCH` is 12, but `stubSettleTail` creates a resumable `stubTailSteps` iterator only when `!st.tail && st.reconcile`, rather than unconditionally after every batch (`dashboard-board-stub.js#L5`, `#L136-L141`). The reported 34 sweeps require trace verification.
3. **Uncancellable palette hydration after dismissal:** Closing the Command Palette (`agents-plugin-tool/frontend/src/command-modal.ts`, `frontend/src/lib/command-modal-adapters.ts`, `dashboard-tracker-palette.js`) ends search mode and clears local row caches, but supplies no cancellation token to `paletteHydrateOnce`. Outstanding stub-batch, lazy-history, and closed-page requests keep running and mutating board state after the palette closes.
4. **Korean IME typing jank (`InputLatency::Char` max 566.48 ms, p50 310.34 ms) & eager lazy-getter materialization:** `boardJsonRetry` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json.js`) binds globally to `focusout`, `compositionend`, and `wb:note-change`, unconditionally re-queuing board reconciliation on every unrelated Korean syllable `compositionend` whenever `boardPending` or `boardJsonReconcileDirty` is truthy. Meanwhile, staging copies in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-staging.js` copy topic properties in a way that evaluates lazy DOM getters instead of preserving property descriptors (`dashboard-board-json.js` pattern).
5. **4.25 s `applySent(true)` O(N) DOM scan during forced board swaps:** On forced swaps (`dashboard-board.js` -> `dashboard-composer-status.js`), `applySent(true)` skips `sentSig` caching and calls `boardItem(id)` (`dashboard-composer.js`, full `boardQ(...)` lookup) once per sent ID instead of building one single-pass lookup `Map` as the scoped branch already does.

The planned Track 2 companion (`261216-feat-daemon-whiteboard-json-search-api`) independently targets removal of automatic 36.56 MB full-board HTML hydration on palette open. This ticket (Track 1) lands the bounded, low-risk client-side fixes immediately to eliminate the 12.33 s freeze, 7 s CPU saturation, post-dismissal background churn, and Korean IME typing jank.

## Decisions

- (4988) Share one chip index per bounded synchronous slice. Commit `2faf6aeafd` requires resumable chip and detached-history work within the existing settlement budget. A whole-loop pass would span yields or remove that bound.

- **(4950) Split into Track 1 (this ticket) and Track 2 (`261216-feat-daemon-whiteboard-json-search-api`):** Ship immediate, surgical client-side O(N²) bug fixes and palette-hydration cancellation first, then replace automatic full-board HTML hydration with a daemon JSON REST search API in a separate ticket.
  - **Rejected:** Bundling client O(N²) fixes and the daemon JSON search API into one combined ticket (delays immediate relief from 12.33 s freezes and 566 ms typing jank while backend search design and verification complete).
  - **Rejected:** Fixing only the client bugs and deferring the daemon JSON search API to unscheduled `todo/` backlog (client fixes alone cannot eliminate the 36.56 MB full-board HTML fetch while keeping exhaustive DOM-based search).

- (4989) Preserve untouched lazy getters and use independent data properties for staged overrides. Rejected: assigning through copied setters, which share the canonical node closure in `boardJsonLazyTopic` (`dashboard-board-json.js:86-91`).
- (4990) Cancel search continuations by owner and retain shared fills for other consumers. Rejected: aborting a shared request on dismissal, which breaks the single-fill search/jump contract in `board-stub.test.cjs:449-464`.
- (4991) Exercise scoped listeners with explicit event targets and retain direct conflict-dismissal retry. Rejected: relying on targetless event fixtures, which cannot distinguish composer and board events.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Compatibility tier: T0 (transparent).** Purely client-side JS/TS bug fixes; no wire protocol, HTTP endpoint, MCP tool, schema, or persisted format changes.
- **Built asset parity:** Any edit under `agents-plugin-tool/frontend/src/` must rebuild generated modules locally and regenerate tracked package assets; `internal/wsdashboard/assets/generated/` is git-ignored and only `PLACEHOLDER` is tracked (`ai-docs/manuals/frontend-authoring.md#L31-L48`, `#L103`).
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

## Prior Decisions

- 261213-feat-frontend-dom-residency-ledger-and-rolling-eviction (2026-12-13, commit): "droppable caches are budgeted against cacheBytes minus never-dropped whiteboard row bytes, with a 25% cacheBytes reserve" — bearing: constrains
- 261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze (2026-12-15, commit): "Governing constraints: decision 3995 (freeze covers DOM projection only), 3992 (residency untouched), and the L4a WsPanelFreeze contract (unchanged)." — bearing: constrains
- 2faf6aeafd (2026-12-12, commit): "Include chip synchronization and detached history in the same budget rather than appending a whole-board tail; coalesce reconciliation until outstanding fills drain." — bearing: constrains
- b18bf6b6b6 (2026-12-12, commit): "Preserve matching native editor nodes and selection" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names dashboard assets, whiteboard residency ledger and frontend TS bridge. |
| scope.surface | cross-module | WsBoardPaletteBridge connects command-modal TS with classic board hydration. |
| scope.new_public_symbol | unknown | Generation/token mechanism is specified but its bridge members are unsettled. |
| scope.new_type_contract | yes | BoardIndexCache.ensureHydrated and BoardPaletteBridge hydration signatures must carry cancellation ownership. |
| scope.test_surface | existing | frontend/src/lib/command-modal-adapters.test.ts and internal/wsdashboard/testdata/board-virtualize.test.cjs exist; focused regressions required. |
| complexity.reuse_points | confirmed | Existing scoped applySent Map, descriptor preservation in dashboard-board-json.js, and stub generation slices. |
| complexity.side_effect_risk | high | Cancellation and cache protection affect live board mutations and explicit target navigation. |
| risk.correctness | high | Must preserve selected-target jumps, IME edits, stale completion rejection and first-match item ordering. |
| risk.fit | moderate | Sharing the index requires replacing per-chip yields with bounded slices while preserving generation checks. |
| risk.test | high | Trace timings unavailable; cancellation and IME need causal regressions across TS/classic bridge. |
| risk.security_or_contract | moderate | Browser bridge signature changes must retain T0 endpoint, persistence and no-Node delivery invariants. |

## Phases

### Phase 1: Fix palette hydration O(N²) loops, dismissal cancellation, scoped IME retry, and single-pass applySent

Deliver six surgical client-side fixes across `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, and `agents-plugin-tool/frontend/src/`, rebuild frontend bundles, and add focused regression tests:

1. **Short-circuit `virtualCacheProtected` during active search (`dashboard-board-virtual.js`):**
   - Check `virtualSearchActive` *before* calling `virtualFindTopic(k)` so `trimDroppableCaches` / `dropOldestFromCache` never execute O(N²) `querySelector` scans while search protection is active.
   - Keep the existing non-search checks (`sec` exemption/open asks and `stubState.want`) unchanged (`dashboard-board-virtual.js#L242-L246`); preserve ledger protection guarantees separately.
2. **Yield-budget the post-hydration cache/metadata loop (`dashboard-board-virtual.js`):**
   - Replace the single unyielded `ns.forEach` synchronous loop in `virtualHydrateLazySearch().then(...)` (which runs `virtualScalarMeta`, `outerHTML`, `boardBodyCache.set`, and viewport invalidation; `onUpdate` belongs to the caller in `dashboard-tracker-palette.js#L292-L332`) with bounded per-slice batches that yield across real task/frame boundaries.
   - Validate search generation and session ownership before processing each slice and before invoking completion/update callbacks, abandoning stale work cleanly if the palette closed or session switched.
3. **Make palette hydration cancellable on dismissal (`frontend/src/command-modal.ts`, `frontend/src/lib/command-modal-adapters.ts`, `dashboard-tracker-palette.js`, and its stub/history/closed-page hydration entrypoints):**
   - Introduce a per-session/per-open hydration generation or cancellation token passed through `ensureHydrated` / `paletteHydrateOnce`.
   - When the Command Palette closes or a newer search session supersedes it, immediately cancel subsequent search-only `boardStubSearch` batches, `hydrateHistory` / `virtual.hydrateLazySearch` slices, and `loadClosed` pagination loops, and drop stale in-flight completions.
   - Pass the token through the wrapped `hydrateLazySearch` in `dashboard-board-stub.js:594-598`, including its nested stub search. Preserve close-before-pick ordering in `command-modal.ts:792-806`. Keep shared `st.load` fills and deduplicated history requests (`wswhiteboard/assets/stream.js:776-827`) usable by target jumps, reopened searches and unrelated loads. Suppress stale search callbacks and writes even when shared transport completes.
4. **Share one board index per synchronous slice in `wbUpdateSyncSteps` and coalesce rapid stub-batch settlement (`dashboard-wbupdate-cards.js`, `dashboard-wbupdate-state.js`, `dashboard-board-stub.js`):**
   - Replace per-chip yields and indexing in `wbUpdateSyncSteps` with bounded synchronous batches within the existing stub settlement budget. Open `api.beginPass(region("board"))` once per nonempty slice requiring lookup, share `querySelectorAll(CARD_SEL)` across chips, and release in `finally` before each yield, return or exception. Resume with a fresh index and preserve group state, held groups, detached history traversal and stale-generation cancellation.
   - Coalesce redundant full-chip `wbUpdateSyncSteps` reruns across back-to-back search stub batches in `stubSettleTail` / `stubTailSteps` so 34 rapid batches do not trigger 34 full-board chip sweeps.
5. **Scope `boardJsonRetry` listeners and preserve lazy topic descriptors in staging (`dashboard-board-json.js`, `dashboard-board-staging.js`):**
   - Scope `boardJsonRetry` (`focusout`, `compositionend`, `wb:note-change`) so unrelated inputs (e.g., main chat composer Korean IME `compositionend`) do not re-queue full board reconciliation when no board editor or dirty/conflicted board key requires retry, while preserving explicit pending-pill release and board-editor deferred updates.
   - Keep direct `onConflictDismissed` retries (`dashboard-board-json.js:32-37`) independent of DOM event filtering.
   - Replace the eager `Object.assign` topic copy in `boardStageSnap` with descriptor copying for untouched topics. Define independent data properties for owner, held and docked overrides (`dashboard-board-staging.js:491,512,524`) without invoking copied setters or changing the canonical revision in `boardLatest`.
6. **Build one single-pass item-ID `Map` in `applySent(true)` (`dashboard-composer-status.js`, `dashboard-composer.js`):**
   - Replace per-ID `boardItem(id)` full-DOM `boardQ` lookups in `applySent(true)` (both `index.forEach` and `prevSent` loops) with a single-pass `Map` built once over `.card[data-id], .arow[data-id], .ckrow[data-id], .srow[data-id]` across board containers, preserving first-match ordering and forced reapplication after DOM replacement.

#### Verification

- From `agents-plugin-tool/`, run `node frontend/build.mjs --install` and `npm run --prefix frontend verify` (includes `internal/frontendcontract`), then run `python3 scripts/generate-package-assets.py` and its `--check` mode from `agents-plugin-tool/` for tracked package asset parity (`ai-docs/manuals/testing.md#L317`). Generated modules remain git-ignored.
- Add/update fast unit tests (Node test runner / JS tests per `frontend-authoring.md`) verifying:
  - `virtualCacheProtected` executes zero `virtualFindTopic`/`querySelector` lookups when `virtualSearchActive` is true, and still enforces normal protections when false.
  - `virtualHydrateLazySearch` yields across bounded slices and stops processing when search generation or session changes mid-flight.
  - Closing the Command Palette cancels remaining search-only stub/history/closed-page hydration batches without breaking an in-flight explicit target jump. Exercise close-before-pick, a single shared fill, and dismissal followed by immediate reopening with delayed old completions. Only the current search may publish rows.
  - `wbUpdateSyncSteps` calls `beginPass`/`endPass` once per lookup slice with multiple chips (including cleanup on exception), releases before yielding, refreshes after a between-slice mutation, preserves bounded/unbounded equivalence, and stub settlement coalesces rapid batches.
  - `boardJsonRetry` ignores unrelated `compositionend` events outside board editors while still reconciling board-owned pending edits; direct conflict dismissal still retries. Update the exact listener instrumentation in `board-json-live.browser.cjs:75-76` and pass realistic composer and board event targets in `wbupdate-virtualstore-perf.test.cjs:992-1008`.
  - Staging does not invoke untouched getters. Holding a changed topic preserves its incoming canonical value and pending-pill release applies that revision.
  - `applySent(true)` resolves all four item classes in a single DOM pass with first-match ordering and updates both current and cleared (`prevSent`) marks.
- Run targeted verification (fast-verification-first, host-neutral via `ws/exec.locked` per local `exec.lock_profiles`): run a live visual check of palette dismissal, selected-target navigation and Korean IME input per `live-ui-workflow.md`, plus relevant Go `wsdashboard` / `wswhiteboard` unit & browser regression tests (targeted `go test -tags browser -run <specific-test>` only for palette/board; never unfiltered package sweeps, per `ai-docs/manuals/testing.md#L605-L631`) and `go vet`.
