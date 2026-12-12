---
title: "화이트보드 스크롤·화면 전환 시 강제 레이아웃 측정과 스타일 재계산 일괄 축소"
related:
  261123-bug-ws-dashboard-webview-idle-cpu: sibling completed webview idle-frame and forced-layout fix
  261127-bug-ws-dashboard-session-reentry-freeze: sibling todo ticket covering session re-entry .centries, /audit/events, doc-frame, and Exec HUD bursts
---

# Batch Whiteboard Geometry Measurements and Bound History Fill on Scroll and View Switches

## Background

Local browser profiling on the owner's corporate Windows PC (`Trace-20261212T115931.json.gz`, analyzed locally only) showed severe UI responsiveness stalls during whiteboard scrolling and view/topic switches:

- Across 84 scroll updates: median 11.9ms, p95 168ms, worst 295ms. All 10 scroll updates exceeding 100ms coincided with synchronous DOM geometry measurement; the worst 295ms update overlapped a 223ms renderer main-thread task containing 126ms style recalculation and 17ms layout (wheel handler itself <= 1.2ms). Across the 10 slow scroll updates (800ms deduplicated span), ~271ms of sampled time sat in layout/geometry measurement outside region apply (~3.6ms) with 358ms recorded in style/layout.
- Separate view/topic-switch stalls hit 682ms (new view init and card layout) and 642ms (topic reveal and history restore, 520ms style recalculation alone).

Read-only code inspection on `develop` (`665fea8b44`) identified the underlying synchronous read/write and unbounded measurement hot paths across `agents-plugin-tool/internal/wswhiteboard/assets/` (`rail.js`, `stream.js`, `stream-navigation.js`, `stream-view.js`) and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js`:

- `rail.js` checks visibility/width per panel and, on cache miss during scroll, inserts two live cloned DOM probes, measures both, removes them, and immediately reads root/panel/parent rects and sticky-header `offsetHeight` (write-then-read flush); scroll passes also read card rects and sticky-header heights.
- `stream.js` backfill inserts up to 32 rows per active history, opens folds, measures all rows, closes folds, and returns excess rows (write-then-read per round).
- `stream-navigation.js` `fill()` opens and measures the entire existing history tail before stopping at `WINDOW_PX`, and restore runs `kit.keep()`, row/disclosure mutations, pending-op progress, and `kept.apply()` per history, allowing cross-history read/write interleaving.
- `stream-view.js` caches ancestor overflow computed styles on a 16ms timer rather than explicit layout invalidation and reads transforms, rects, and `scrollHeight`/`clientHeight` during viewport/visibility discovery.
- `dashboard-composer-selections.js` reads range boxes, computed styles, and per-text-node visibility on `selectionchange` via `syncHostMention()` / `hostMention()`.

Because replacing these paths involves shared geometry transaction ownership, cache-generation invalidation, and bounded history-fill semantics (new internal contracts), this work is tracked as Track 2 alongside the immediate Track 1 no-op JSON board retry fix (`impl/develop/fix-board-json-noop-retry`).

## Decisions

- **(3584)** (renumbered from chat `(3582)=a` on `board-csr-scroll-trace`, 2026-12-12, to avoid collision with Discussion's `(3582)`–`(3583)` on `preview-card-capture-and-watch`): Execute frontend responsiveness recovery as two parallel tracks — Track 1 immediately stops no-op JSON board retries on IME/focusout (`impl/develop/fix-board-json-noop-retry`), while Track 2 addresses scroll and view/topic-switch synchronous DOM geometry measurement and style recalculation through this tracked ticket.
- **(3585)** (confirmed `ok`, 2026-12-12): Replace per-scroll live DOM clone probes and per-history read-write interleaving with one shared read→mutate→measure→restore geometry transaction across `rail.js`, `stream.js`, `stream-navigation.js`, and `stream-view.js`, backed by `ResizeObserver` width/content-generation panel metrics (restricted to mounted/visible panels) and explicit layout-generation invalidation for the `stream-view.js` overflow/scroller cache, building directly on existing `wsWritePhase`/`ResizeObserver`/visibility-watch infrastructure.
  - Rejected: Introducing a separate parallel scheduler, retaining live DOM clone probes during scroll, or relying on 16ms time-based expiry for ancestor overflow computed styles.
- **(3586)** (confirmed `ok`, 2026-12-12): Bound history backfill measurement incrementally from the tail up to `WINDOW_PX` in `stream-navigation.js` `fill()`, reusing width/fold-generation height caches and a single global per-frame measurement budget across active histories in `stream.js`.
  - Rejected: Opening and measuring the entire existing history tail per `fill()` round.
- **(3587)** (confirmed `a`, 2026-12-12): Keep Phase 1 strictly focused on whiteboard scroll and view/topic-switch geometry paths (`rail.js`, `stream.js`, `stream-navigation.js`, `stream-view.js`) and defer `dashboard-composer-selections.js` (`syncHostMention()` / `hostMention()`) selection-capture DOM traversal as an out-of-scope follow-up.
  - Rejected: Coupling `dashboard-composer-selections.js` selection-capture DOM traversal optimization into Phase 1.
- **(3588)** (confirmed `ok`, 2026-12-12): Keep `stream.js` edits cleanly separated from remote handed-over branch `impl/develop/feat-collapsed-panel-expand-bar` (`bf2e623a43`)'s `setPanelOpen()` expand-bar `aria-expanded` synchronization and preserve `panel-header-rows` browser acceptance contracts.

## Constraints

- **Required manuals (from `AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Compatibility:** Internal browser-side layout/measurement optimization only; no wire/MCP/on-disk schema changes expected (T0 transparent).
- **Out of scope (deferred per `(3587)=a`):** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js` (`syncHostMention()` / `hostMention()` selection-capture DOM traversal) is deferred to a separate follow-up and must not be modified in Phase 1.
- **Preserve existing protections:** Build on the existing `wsWritePhase` publication queue, `ResizeObserver` hooks, and visibility watches already present in `rail.js`, `stream.js`, and `stream-navigation.js`; do not introduce duplicate parallel schedulers.
- **Retire obsolete paths:** Remove per-scroll live DOM clone probe insertion/measurement in `rail.js`, 16ms time-based ancestor overflow computed-style expiry in `stream-view.js`, and unbounded full-tail row measurement in `stream-navigation.js` `fill()` rather than layering workarounds beside them.
- **No local `go test`:** Routine Go and browser verification runs remotely on `w5090` via `ws/exec.locked(profile: 'w5090', ...)` (AhnLab V3 corporate PC rule).
- **Remote branch coordination:** `impl/develop/feat-collapsed-panel-expand-bar` (`bf2e623a43`) modifies `setPanelOpen()` in `internal/wswhiteboard/assets/stream.js` (expand-bar `aria-expanded` sync) and `panel-header-rows.browser.cjs`; keep Track 2 changes cleanly separated from `setPanelOpen()`'s expand-bar wiring and preserve panel-header-rows browser contracts.

## Prior Art

- `agents-plugin-tool/internal/wswhiteboard/assets/rail.js`: existing `wsWritePhase` deferred writes, size cache, and `ResizeObserver` setup (search for `wsWritePhase` and `ResizeObserver`).
- `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` and `stream-navigation.js`: existing shared backfill rounds and visibility watches.
- `261123-bug-ws-dashboard-webview-idle-cpu`: prior webview idle-frame and forced-layout elimination patterns.

## Phases

### Phase 1: Batch whiteboard geometry transactions and bound history fill measurements

**Goal:** Eliminate forced synchronous layout flushes during whiteboard scroll and topic/view switches across `agents-plugin-tool/internal/wswhiteboard/assets/` (`rail.js`, `stream.js`, `stream-navigation.js`, `stream-view.js`) while keeping sticky-panel tracking, history window restoration, reading-anchor stability, and expand-bar behavior intact.

**Scope & concrete changes:**
1. **Shared geometry transaction (`rail.js`, `stream.js`, `stream-navigation.js`, `stream-view.js`):** Coordinate read→mutate→measure→restore passes on top of existing `wsWritePhase`, `ResizeObserver`, and visibility watches so cross-history restores and scroll passes do not interleave DOM writes and synchronous layout reads.
2. **Mounted/visible panel metrics (`rail.js`):** Retire per-scroll live DOM clone probe insertion/removal and measure panel geometry from `ResizeObserver` width/content-generation caches restricted to mounted/visible panels, batching sticky-header and card geometry reads outside DOM write mutations.
3. **Explicit layout-generation invalidation (`stream-view.js`):** Retire the 16ms time-based ancestor overflow computed-style cache expiry in favor of explicit layout-generation invalidation driven by resize/layout changes, avoiding repeated synchronous style/geometry queries during viewport/visibility discovery.
4. **Bounded incremental history fill (`stream-navigation.js`, `stream.js`):** Change `fill()` to measure incrementally from the tail only until `WINDOW_PX` is satisfied, reuse width/fold-generation height caches, and enforce one global per-frame measurement budget across active histories in `stream.js`, leaving `setPanelOpen()` expand-bar wiring untouched.

**Verification expectations:**
- Run existing and extended browser/unit suites remotely on `w5090` (`-tags browser` where applicable; include `node frontend/build.mjs --install && python3 scripts/generate-package-assets.py` when running `internal/wsdashboard` browser suites):
  - `TestBoardScrollUpdateBoundary`, `TestBoardScrollUpdateBoundaryBrowser`, `TestBoardReadingRestoreBrowser`, `TestBoardScrollStabilityBrowser` (`internal/wsdashboard`)
  - `panel_header_rows_browser_test.go`, `rail_layout_test.go`, `rail_offsets_test.go`, `stream_script_test.go`, `view_kit_test.go` (`internal/wswhiteboard`)
  - `wbupdate-virtualstore-perf.test.cjs`, `board-virtualize.test.cjs`, `board-anchor.test.cjs`
- Add deterministic read/write-batching and bounded tail-measurement regressions verifying that:
  - Scroll passes perform zero live DOM clone probe insertions and batch geometry reads without write→read interleaving.
  - `stream-view.js` ancestor overflow/scroller cache invalidates on explicit layout-generation bumps rather than a 16ms timer.
  - `stream-navigation.js` `fill()` stops once `WINDOW_PX` is met and respects the global per-frame measurement budget across multiple active histories while preserving visible window restoration and reading-anchor stability.
