---
title: "화이트보드 스크롤·화면 전환 시 강제 레이아웃 측정과 스타일 재계산 일괄 축소"
related:
  261123-bug-ws-dashboard-webview-idle-cpu: sibling completed webview idle-frame and forced-layout fix
  261127-bug-ws-dashboard-session-reentry-freeze: sibling todo ticket covering session re-entry .centries, /audit/events, doc-frame, and Exec HUD bursts
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9fef16b79234b382
sage-review-completeness-reviewed: 9fef16b79234b382
completed: 2026-12-12
---

# Batch Whiteboard Geometry Measurements and Bound History Fill on Scroll and View Switches

## Background

Local browser profiling on the owner's corporate Windows PC (`Trace-20261212T115931.json.gz`, analyzed locally only) showed severe UI responsiveness stalls during whiteboard scrolling and view/topic switches:

- Across 84 scroll updates: median 11.9ms, p95 168ms, worst 295ms. All 10 scroll updates exceeding 100ms coincided with synchronous DOM geometry measurement; the worst 295ms update overlapped a 223ms renderer main-thread task containing 126ms style recalculation and 17ms layout (wheel handler itself <= 1.2ms). Across the 10 slow scroll updates (800ms deduplicated span), ~271ms of sampled time sat in layout/geometry measurement outside region apply (~3.6ms) with 358ms recorded in style/layout.
- Separate view/topic-switch stalls hit 682ms (new view init and card layout) and 642ms (topic reveal and history restore, 520ms style recalculation alone).

Read-only code inspection on `develop` (`665fea8b44`) identified the underlying synchronous read/write and unbounded measurement hot paths across `agents-plugin-tool/internal/wswhiteboard/assets/` (`rail.js`, `stream.js`, `stream-navigation.js`, `stream-view.js`) and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js`:

- `rail.js` measures panels only when `panelDirty` is set, rather than on every scroll. It reads visibility/width and cache keys for all panels, inserts two live cloned probes per uncached panel as one batch, measures the batch, removes it, then reads panel/parent rects and sticky-header `offsetHeight`. Root origin is read before probe insertion. Ordinary scroll candidate selection reuses cached panel geometry; dirty scroll passes can still flush layout (`agents-plugin-tool/internal/wswhiteboard/assets/rail.js#L85-L150`, `#L338-L372`).
- `stream.js` backfill already batches active histories in `progressBatch()`: up to 32 rows per operation per round, one combined fold-open/measurement/fold-close pass, then excess-row return. Loaded operations can run two rounds before continuation; the bound is not a global row budget across histories (`agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L213-L333`).
- `stream-navigation.js` `fill()` opens and measures the entire existing history tail before stopping at `WINDOW_PX`, and restore runs `kit.keep()`, row/disclosure mutations, pending-op progress, and `kept.apply()` per history, allowing cross-history read/write interleaving.
- `stream-view.js` caches ancestor overflow computed styles using a less-than-16ms timestamp check on lookup, not a timer callback; window resize also explicitly clears this cache and increments the scroller generation. It reads transforms, rects, and `scrollHeight`/`clientHeight` during viewport/visibility discovery (`agents-plugin-tool/internal/wswhiteboard/assets/stream-view.js#L123-L216`).
- `dashboard-composer-selections.js` coalesces `selectionchange` through requestAnimationFrame into `syncHostMention()` / `hostMention()`; selection traversal reads range boxes, computed styles, and per-text-node visibility (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js#L55-L112`, `#L383-L386`, `#L493-L495`).

Because replacing these paths involves shared geometry transaction ownership, cache-generation invalidation, and bounded history-fill semantics (new internal contracts), this work is tracked as Track 2 alongside the immediate Track 1 no-op JSON board retry fix (`impl/develop/fix-board-json-noop-retry`).

## Decisions

- **(3584)** (renumbered from chat `(3582)=a` on `board-csr-scroll-trace`, 2026-12-12, to avoid collision with Discussion's `(3582)`–`(3583)` on `preview-card-capture-and-watch`): Execute frontend responsiveness recovery as two parallel tracks — Track 1 immediately stops no-op JSON board retries on IME/focusout (`impl/develop/fix-board-json-noop-retry`), while Track 2 addresses scroll and view/topic-switch synchronous DOM geometry measurement and style recalculation through this tracked ticket.
- **(3585)** (confirmed `ok`, 2026-12-12): Replace per-scroll live DOM clone probes and per-history read-write interleaving with one shared read→mutate→measure→restore geometry transaction across `rail.js`, `stream.js`, `stream-navigation.js`, and `stream-view.js`, backed by `ResizeObserver` width/content-generation panel metrics (restricted to mounted/visible panels) and explicit layout-generation invalidation for the `stream-view.js` overflow/scroller cache, building directly on existing `wsWritePhase`/`ResizeObserver`/visibility-watch infrastructure.
  - Rejected: Introducing a separate parallel scheduler, retaining live DOM clone probes during scroll, or relying on 16ms time-based expiry for ancestor overflow computed styles.
  - Clarified by `(3598)`: "per-scroll live DOM clone probes" means probes inside scroll-triggered frames. The out-of-flow probe pair survives for invalidated panels in a deferred measurement transaction that avoids scroll-triggered frames except at the `(3598)` consecutive-deferral deadline; `ResizeObserver` width/content generations decide invalidation and do not replace the two-state probe measurement.
- **(3586)** (confirmed `ok`, 2026-12-12): Bound history backfill measurement incrementally from the tail up to `WINDOW_PX` in `stream-navigation.js` `fill()`, reusing width/fold-generation height caches and a single global per-frame measurement budget across active histories in `stream.js`.
  - Rejected: Opening and measuring the entire existing history tail per `fill()` round.
- **(3587)** (confirmed `a`, 2026-12-12): Keep Phase 1 strictly focused on whiteboard scroll and view/topic-switch geometry paths (`rail.js`, `stream.js`, `stream-navigation.js`, `stream-view.js`) and defer `dashboard-composer-selections.js` (`syncHostMention()` / `hostMention()`) selection-capture DOM traversal as an out-of-scope follow-up.
  - Rejected: Coupling `dashboard-composer-selections.js` selection-capture DOM traversal optimization into Phase 1.
- **(3588)** (confirmed `ok`, 2026-12-12): Keep `stream.js` edits cleanly separated from remote handed-over branch `impl/develop/feat-collapsed-panel-expand-bar` (`bf2e623a43`)'s `setPanelOpen()` expand-bar `aria-expanded` synchronization and preserve `panel-header-rows` browser acceptance contracts.
- **(3598)** (confirmed `a`, 2026-12-12; lag bound confirmed `b` on reopen, 2026-12-12): Keep the out-of-flow resting/compact clone probe pair (`7fbcb75c2b`, `36655353a3`) only for invalidated (header content/class/width cache-miss) mounted/visible panels, measured together with the open-panel rect inventory in a separate geometry transaction that does not share a scroll-triggered frame except at the deadline below. A scroll frame that finds `panelDirty` selects sticky state from the last cached `panelRows` (panels without cached metrics cannot become sticky yet), keeps the currently stuck panel's `wb-panel-stuck` class, `--wb-stuck-comp`, and pill until fresh metrics publish (`agents-plugin-tool/internal/wswhiteboard/testdata/wb-refresh.browser.cjs#L147-L157`), and queues the dirty pass from its `wsWritePhase` step to a future frame (a read queued by a read rejoins the same pass, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout-phase.js#L2-L48`). Lag bound: the dirty pass keeps deferring while scroll triggers continue; it runs on the first frame without a scroll trigger, or after a fixed number of consecutive deferred scroll frames (e.g. 6 frames, about 100ms at 60Hz) as one coalesced pass inside a scroll frame - the sole exception to the scroll-frame prohibition - bounding both sticky lag on freshly changed or revealed panels and probe frequency during continuous scroll. Explicit same-size hydration and visibility invalidation (`89c75298c1`) still mark panels dirty. Add a deterministic regression where a header cache miss coincides with scroll.
  - Rejected: (b) running the dirty probe pass in the same scroll frame as a separate measure phase - the scroll frame still pays the probe cost and, under the read/write-only scheduler, stays nearly identical to current behavior; (c) retiring probes entirely - supersedes `7fbcb75c2b` and the `36655353a3` probe-count contract with high regression risk to sticky thresholds and `--wb-stuck-comp`.
  - Rejected (lag bound, on reopen): settle-only deferral (unbounded sticky lag for newly revealed panels during continuous scroll); next-frame-only deferral (keeps a literal one-frame lag but reduces the continuous-scroll benefit to coalescing alone).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Compatibility:** Internal browser-side layout/measurement optimization only; no wire/MCP/on-disk schema changes expected (T0 transparent).
- **Out of scope (deferred per `(3587)=a`):** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js` (`syncHostMention()` / `hostMention()` selection-capture DOM traversal) is deferred to a separate follow-up and must not be modified in Phase 1.
- **Preserve existing protections:** Build on the existing `wsWritePhase` publication queue, `ResizeObserver` hooks, and visibility watches already present in `rail.js`, `stream.js`, and `stream-navigation.js`; do not introduce duplicate parallel schedulers.
- **Retire obsolete paths:** Remove clone probe insertion/measurement and the open-panel rect inventory from scroll-triggered frames in `rail.js` (the probe pair survives only in the deferred measurement transaction per `(3598)`, whose deadline pass is the sole scroll-frame exception), 16ms time-based ancestor overflow computed-style expiry in `stream-view.js`, and unbounded full-tail row measurement in `stream-navigation.js` `fill()` rather than layering workarounds beside them.
- **No local `go test`:** Routine Go and browser verification runs remotely on `w5090` via `ws/exec.locked(profile: 'w5090', ...)` (AhnLab V3 corporate PC rule).
- **Remote branch coordination:** `impl/develop/feat-collapsed-panel-expand-bar` (`bf2e623a43`) modifies `setPanelOpen()` in `internal/wswhiteboard/assets/stream.js` (expand-bar `aria-expanded` sync) and `panel-header-rows.browser.cjs`; keep Track 2 changes cleanly separated from `setPanelOpen()`'s expand-bar wiring and preserve panel-header-rows browser contracts.

## Prior Art

- `agents-plugin-tool/internal/wswhiteboard/assets/rail.js`: existing `wsWritePhase` deferred writes, size cache, and `ResizeObserver` setup (search for `wsWritePhase` and `ResizeObserver`).
- `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` and `stream-navigation.js`: existing shared backfill rounds and visibility watches.
- `261123-bug-ws-dashboard-webview-idle-cpu`: prior webview idle-frame and forced-layout elimination patterns.

## Prior Decisions

- 1c0f359b31 (2026-12-09, commit): "Lead decision Option A (mail 2026-12-08T14:55:48Z): a closed fold counts at its expanded height so the rows/gap set is identical to the pre-fold window." — bearing: constrains
- 261209-feat-wb-reply-panel-pairing (2026-12-09, commit): "Fold state reuses window.wbPanel (isOpen/setOpen) from wswhiteboard stream.js; the helper is not duplicated." — bearing: constrains
- 89c75298c1 (2026-12-08, commit): "Hydration can preserve shell dimensions, so ResizeObserver alone cannot discover restored panels; explicit refresh invalidations coalesce in the existing frame scheduler." — bearing: constrains
- 261208-feat-ws-dashboard-loaf-phase4-slicing-and-attribution (2026-12-08, commit): "Keep existing op.explicit admission semantics; separate drainWhilePaused owner continuation from automatic paused work." — bearing: constrains
- 8d924837cd (2026-12-05, commit): "Use the existing controller state when wbForm re-evaluates on the same board host and session, preserving stuck panel classes, compensation, and floating pill nodes." — bearing: constrains
- c6443421c3 (2026-12-04, commit): "Keep reserved geometry while unsized document frames await resize so readable content appears without collapsing the scroll layout." — bearing: constrains
- 36655353a3 (2026-12-04, commit): "Preserve approved zero-height-delta compensation and sticky threshold behavior; browser geometry, interaction and performance assertions all pass." — bearing: constrains
- 7fbcb75c2b (2026-12-04, commit): "Use an out-of-flow header probe to measure wrapping accurately without toggling live header geometry; remove compensation on exit and teardown." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names agents-plugin-tool/internal/wswhiteboard/assets/rail.js, stream.js, stream-navigation.js, stream-view.js |
| scope.surface | cross-module | Shared geometry ownership spans rail, history admission/restoration and viewKit |
| scope.new_public_symbol | no | Phase 1 introduces internal browser geometry coordination only |
| scope.new_type_contract | yes | Shared geometry transaction, layout generations and global measurement budget are new internal contracts in Phase 1 |
| scope.test_surface | existing | agents-plugin-tool/internal/wswhiteboard/stream_script_test.go, view_kit_test.go, rail_layout_test.go; agents-plugin-tool/internal/wsdashboard/board_scroll_update_boundary_browser_test.go |
| complexity.reuse_points | confirmed | rail.js#L338-L372 uses wsReadPhase and ResizeObserver; stream.js#L213-L333 already batches histories; stream-navigation.js#L302 uses kit.watch |
| complexity.side_effect_risk | high | Reordering fold mutations and anchor capture across histories can move reading positions or expose hidden content |
| risk.correctness | high | WINDOW_PX is 1000 at stream.js#L49; expanded fold height and whole-row admission must survive incremental measurement |
| risk.fit | moderate | Existing batching and caches must be extended without creating competing scheduling or stale geometry |
| risk.test | high | Synthetic DOM tests cannot establish real forced-layout cost; local-only owner trace is unavailable in this tree |
| risk.security_or_contract | moderate | Internal fold, visibility, lazy-fetch and anchor contracts cross modules even though no wire or store changes are planned |

## Phases

### Phase 1: Batch whiteboard geometry transactions and bound history fill measurements

**Goal:** Eliminate forced synchronous layout flushes during whiteboard scroll and topic/view switches across `agents-plugin-tool/internal/wswhiteboard/assets/` (`rail.js`, `stream.js`, `stream-navigation.js`, `stream-view.js`) while keeping sticky-panel tracking, history window restoration, reading-anchor stability, and expand-bar behavior intact.

**Scope & concrete changes:**
1. **Shared geometry transaction (`rail.js`, `stream.js`, `stream-navigation.js`, `stream-view.js`):** Coordinate read→mutate→measure→restore passes on top of existing `wsWritePhase`, `ResizeObserver`, and visibility watches so cross-history restores and scroll passes do not interleave DOM writes and synchronous layout reads.
2. **Deferred panel header measurement (`rail.js`, per `(3598)`):** Remove clone probe insertion/removal and the open-panel rect inventory from scroll-triggered frames, except the deadline pass below. Keep the out-of-flow resting/compact probe pair only for mounted/visible panels whose header cache key (header markup, panel/summary classes, tools markup) or `ResizeObserver` width generation changed. A dirty pass in a frame without a scroll trigger runs as that frame's measurement transaction; one that coincides with scroll is queued from that frame's `wsWritePhase` step to a future frame and keeps deferring while scroll triggers continue, until the first frame without a scroll trigger or a fixed consecutive-deferred-frame deadline (e.g. 6 frames), where one coalesced pass runs even inside a scroll frame. Until fresh metrics publish, sticky selection uses the last cached `panelRows`, unmeasured panels are not sticky candidates, and the currently stuck panel keeps `wb-panel-stuck`, `--wb-stuck-comp`, and pill clearance. Resize, toggle, `wbhistoryload`, `contentvisibilityautostatechange`, and explicit `refresh()` same-size hydration (`89c75298c1`) keep invalidating panels. Sticky-header and card geometry reads stay batched outside DOM write mutations.
3. **Explicit layout-generation invalidation (`stream-view.js`):** Retire the 16ms time-based ancestor overflow computed-style cache expiry in favor of explicit layout-generation invalidation driven by resize/layout changes, avoiding repeated synchronous style/geometry queries during viewport/visibility discovery.
4. **Bounded incremental history fill (`stream-navigation.js`, `stream.js`):** Change `fill()` to measure incrementally from the tail only until `WINDOW_PX` is satisfied, reuse width/fold-generation height caches, and enforce one global per-frame measurement budget across active histories in `stream.js`, leaving `setPanelOpen()` expand-bar wiring untouched.

**Verification expectations:**
- Run existing and extended browser/unit suites remotely on `w5090` (`-tags browser` where applicable; from `agents-plugin-tool/`, include `node frontend/build.mjs --install && python3 scripts/generate-package-assets.py` when running `internal/wsdashboard` browser suites):
  - `TestBoardScrollUpdateBoundaryContracts` (`agents-plugin-tool/internal/wsdashboard/board_scroll_update_boundary_test.go#L7`), `TestBoardScrollUpdateBoundaryBrowser`, `TestBoardReadingRestoreBrowser`, `TestBoardScrollStabilityBrowser` (`internal/wsdashboard`)
  - `panel_header_rows_browser_test.go`, `wb_refresh_browser_test.go` (`TestWbRefreshBrowser`), `rail_layout_test.go`, `rail_offsets_test.go`, `stream_script_test.go`, `view_kit_test.go` (`internal/wswhiteboard`)
  - `wbupdate-virtualstore-perf.test.cjs`, `board-virtualize.test.cjs`, `board-anchor.test.cjs`
- Add deterministic read/write-batching and bounded tail-measurement regressions verifying that:
  - When a header cache miss (changed header text or a newly revealed panel) coincides with scroll and scrolling continues for consecutive frames, scroll-triggered frames perform zero clone probe insertions and no open-panel rect inventory before the deadline or settle frame; at that frame (the first frame without a scroll trigger, or the deadline frame) exactly one coalesced resting/compact probe pair is inserted per invalidated panel; the currently stuck panel keeps its `wb-panel-stuck` class, `--wb-stuck-comp`, and pill throughout; and geometry reads batch without write→read interleaving. Cover both the settle case (scroll stops before the deadline) and the deadline case (scroll continues past it).
  - The existing `assertPanelMeasurementCost` contract still holds: 24 probes for 12 changed headers and 0 for a body-only refresh (`agents-plugin-tool/internal/wswhiteboard/testdata/panel-header-rows.browser.cjs#L135-L181`).
  - `stream-view.js` ancestor overflow/scroller cache invalidates on explicit layout-generation bumps rather than a 16ms timestamp expiry.
  - `stream-navigation.js` `fill()` stops once `WINDOW_PX` is met and respects the global per-frame measurement budget across multiple active histories while preserving visible window restoration and reading-anchor stability.

### Result (2654f1580c) - 2026-12-12

Commits `556a8a4807..2654f1580c` on `impl/develop/wham-tummy-maker`.

**Landed:**
- **`rail.js` (`64522660ef`):**
  - The scroll listener marks scroll-triggered frames.
  - A dirty panel pass that coincides with scroll defers for up to `DEFER_FRAMES = 6` consecutive frames. Deferred frames select sticky state from the cached `panelRows` only, with no panel rect inventory and no clone probes. The write step re-kicks while the panel inventory is still dirty.
  - The first quiet frame (settle) or the 7th consecutive scroll frame (deadline) runs one measurement transaction, in this order:
    1. inventory reads (panel and parent rects, topic head height, cache keys) and topic reads;
    2. probe insert;
    3. probe measure;
    4. probe removal and cache update;
    5. build, select and draw.
    Steps 2–5 run as a follow-up `wsReadPhase` step when the dashboard scheduler exists, and inline otherwise.
  - Keep-stuck rule: when `refresh()` has cleared `panelRows`, the connected stuck head keeps `wb-panel-stuck`, `--wb-stuck-comp` and its pill clearance until fresh metrics publish.
  - Probe cost is unchanged: one resting/compact pair per invalidated panel.
- **`stream-view.js` (`64522660ef`):**
  - The 16 ms timestamp overflow cache is retired.
  - A single `layoutGen` generation validates a per-element `{gen, className, style}` overflow entry and the scroller cache.
  - The generation bumps on window resize, on a filtered `documentElement` attribute observer (`data-max`, `data-overview`, `data-overview-live`, `data-docked`, `data-board-free`), and on an exported `kit.invalidate()`.
- **`stream.js`, `stream-hydrate.js`, `stream-navigation.js` (`d113374763`, `2654f1580c`):**
  - Global budget: `MEASURE_BUDGET = 64` rows per resume frame, counting rows inserted or fold-opened for measurement, renewed only in the `resume()` frame. Automatic ops take `min(32, grant)` and requeue through `resume(h)` when granted nothing; owner, explicit and loaded ops are unlimited. Unused grants are refunded.
  - `fill(h)` is now a wrapper over `fillBatch(list)` in `stream-hydrate.js`.
    - It walks each tail bottom-up using cached or closed heights as lower bounds and stops once `WINDOW_PX` is reached.
    - It opens and measures only the granted stale-fold rows, in one `foldOpen`/`fullHeight`/`foldShut` pass across histories.
    - It commits today's whole-row cut and resumes when it reaches an unmeasured row.
  - The resume frame progresses pending ops, then runs `fillBatch`, then one shared `progressBatch`, so a frame mixing pending and filling histories uses one admission transaction.
  - `restore()` now runs in phases: resolve every history, then one scroller snapshot and `own`, then capture all keeps, then per-history mutations, then one batched progress, then apply all keeps.
- **Tests (`3a409dbc0b`, `2654f1580c`):**
  - `rail_scroll_deferral_browser_test.go` + `testdata/rail-scroll-deferral.browser.cjs`: covers settle and deadline, with and without the dashboard layout-phase scheduler. Asserts 0 probes and 0 panel rect reads in deferred scroll frames, exactly 2 probes at the measurement frame, stuck class, comp and pill retained in every frame, and idle after settle.
  - `frontend-loaf-phase2-contracts-3.cjs`: covers the bounded tail measurement, the shared admission and fold budget with convergence, the owner exemption, batched restore, and the single mixed resume transaction.
  - `view_kit_test.go` `TestViewKitOverflowGenerationUnderNode`: the overflow cache survives elapsed time and re-reads on invalidate, resize, class, style and observed-attribute changes.
  - Changed expectation: in `frontend-history.test.js`, the 27-topic first round is now `[33,33,1…]`, and the layout-flush bound scales per 64-row round. Final exact windows are unchanged.

**Verification (w5090, `exec.locked`, at `2654f1580c`):**
- Frontend build and assets: exit 0.
- `go vet ./internal/wswhiteboard/ ./internal/wsdashboard/`: exit 0, 0 lines.
- `go test -count=1 -timeout=30m ./internal/wswhiteboard/`: ok, 974 pass, 10 skip, 0 fail. This includes `TestRailScrollDeferralBrowser`, `TestPanelHeaderRowsBrowser` (24/0 probe contract), `TestWbRefreshBrowser` and `TestViewKitOverflowGenerationUnderNode`.
- `go test -tags browser ./internal/wsdashboard/ -run 'TestBoardScrollUpdateBoundary|TestBoardReadingRestoreBrowser|TestBoardScrollStabilityBrowser|TestWbUpdateVirtualStorePerf|TestBoardVirtualizeContracts|TestBoardAnchorContracts|TestFrontendLoafPhase|TestFrontendHistoryBounded|TestFrontendLoafHotfix|TestFrontendRailLayout|TestBoardIdlePanel|TestWhiteboardPillEdges|TestFrameScriptSourceMap|TestBoardScrollController'`: ok, 17 pass.
- Bare `node --test` passes for:
  - `frontend-history` (3/3)
  - `frontend-history-cache` (6/6)
  - `frontend-interaction` (19/19)
  - `frontend-stream-message` (2/2)
  - `frontend-loaf-phase2-contracts-3` (5/5)
- Failures that also occur at base `556a8a4807` (stale extractions, unrelated):
  - `frontend-perf-1642` #2–#4; case #6, the scroller cache, passes.
  - `frontend-idle`: 4 failures.
  - `frontend-perf-switch-scroll`: 3 failures.
- `TestTopicTicketIconBrowser` failed once at base and passed at HEAD, so it is flaky and unrelated.
- Mutation checks:
  - `DEFER_FRAMES = 0` fails the rail test (2 probes where 0 are expected).
  - `MEASURE_BUDGET = 100000` fails the budget contracts (320 and 250 rows measured where at most 64 are allowed).
  - Restoring the old resume order fails the mixed-frame contract (1 anchor capture before insertion, 2 expected).
- Warnings: 0.

**Review (lite):**
- `code-review-lite` was clean.
- `code-review-performance` found 1 Important issue: a frame that mixed pending and filling histories ran two admission transactions. It is fixed in `2654f1580c`.

**Decisions:**
- `fillBatch` lives in `stream-hydrate.js` so that `stream-navigation.js` stays under the 40 KiB source guard (39,205 B); the guard itself is unchanged.
- Owner resume actions still run first, so owner materialization stays immediate.
- Accepted trade: many-history convergence now spreads over about ceil(rows/64) frames instead of parallel 32-row rounds per history.

**Caveat:**
- The overflow cache does not observe stylesheet-only or ancestor-driven `overflow-y` changes outside the filtered attributes or resize. Owners can call `kit.invalidate()`, which has no production callers yet.
