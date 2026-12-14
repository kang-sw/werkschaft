---
title: "화이트보드 500토픽 전환 레이아웃 최적화 및 오프스크린 고정 패널 동결"
related:
  261214-refactor-dashboard-idle-gpu-compositing-and-motion-worker: parallel frontend track 1
  261214-refactor-webgl2-scenery-offscreencanvas-worker: parallel frontend track 3
---

# Whiteboard 500-Topic Switch Layout Optimization and Off-Screen Pinned/Docked Panel Freeze

## Background

Chrome DevTools traces when switching to a session with ~500 whiteboard topics revealed multi-second main-thread layout thrashing and redundant lease/virtualization churn in the session document (`?frame=1`) and card/panel residency layer:

1. **Mid-loop DOM read/write thrashing in `applyFree` (`dashboard-board-free-canvas.js:52-64`):** Calling `virtualHasSelection` / `virtualSyncLeases` inside the per-card layout loop interleaves forced layout reads with style writes across hundreds of cards.
2. **Multi-commit churn in `stubSettleSlice` / `stubFlush` (`dashboard-board-stub.js:91-114`):** Settling topic stubs performs repeated DOM commits per slice instead of batching into a single commit per slice.
3. **Scroller measurement misses in `rangeHold` (`stream-range.js:618-629`):** Re-measuring scroller geometry instead of reusing the scroller cache forces extra synchronous reflows during switch/scroll hydration.
4. **Heavy lease sync during 500-topic reconcile (`dashboard-board-virtual.js:735-834`):** Reconciling a 500-topic board runs full lease sync work instead of a lightweight reconcile pass.
5. **Unfrozen off-screen pinned/docked panels:** HTML panels cannot move to `OffscreenCanvas`, but off-screen pinned/docked panels (note: `"pinned"` in `residency-ledger.js:32` currently has no acquirer — pinned/docked panels ride `"docked"` at `dashboard-frame-cap.js:253-257` and `dashboard-board-virtual.js:173-175,236`) continue accumulating layout/paint/update cost when scrolled off-screen or tucked in hidden tabs/columns, competing on the same main thread as the 500-topic board.

## Decisions

- **(3836)=a + (3837)=a (Frontend Track 2 of 3 — 500-Topic Switch & Pinned/Docked Freeze):**
  1. **Pre-loop exemption snapshot in `applyFree` (`dashboard-board-free-canvas.js:52-64`):** Compute the full exemption/selection snapshot once **before** entering the card loop so `applyFree` never calls `virtualHasSelection` or `virtualSyncLeases` mid-loop, eliminating O(N) read-write layout thrash.
  2. **Single-commit-per-slice in `stubSettleSlice` / `stubFlush` (`dashboard-board-stub.js:91-114`):** Batch DOM reads first and apply mutations in one single commit per settle slice.
  3. **Scroller-cache reuse in `rangeHold` (`stream-range.js:618-629`):** Reuse the cached scroller geometry/metrics inside `rangeHold` instead of triggering fresh layout reads.
  4. **Lightweight reconcile lease sync (`dashboard-board-virtual.js:735-834`):** During 500-topic board reconciliation, run only lightweight lease bookkeeping and defer heavy DOM/iframe measurement until cards actually approach the active viewport.
  5. **Off-screen update freeze & virtualization for pinned/docked panels:** Wire explicit residency/visibility freeze (`content-visibility: auto` / `contain` respecting maximized/popover exclusions, plus pausing non-visible DOM/stream update work until visible) for off-screen pinned/docked panels, reconciling the existing `"docked"` residency acquirer (`dashboard-frame-cap.js:253-257`, `dashboard-board-virtual.js:173-175,236`) and `"pinned"` ledger reason (`residency-ledger.js:32`).
- **Compatibility tier: T0 transparent.** Embedded dashboard frontend assets only; zero wire, MCP schema, `/mcp` hello, or store format changes.
- **Rejected:** Attempting to render HTML pinned/docked panels via `OffscreenCanvas` (impossible on the web platform — DOM/text/focus/hit-testing cannot render to `OffscreenCanvas`); deferring pinned/docked freeze to a separate fourth track.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/dashboard-style.md`
- Convention: `ai-docs/manuals/frontend-authoring.md`
- Convention: `ai-docs/manuals/live-ui-workflow.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Preserve documented `contain` / `content-visibility` caveats: never clip maximized panels or popovers (e.g., `.wb-treply` keeps `contain: layout style` without `paint` so popovers remain visible), and preserve active text selection and focus inside exempted/visible cards.
- Preserve existing `ws:view` sandboxed frame host behavior (already merged on `develop` via `20747203`) and all card residency/pin/dock interactions (`cards-mount.js`, `cards-gallery-global.js`, `cards-convo.js`, `dashboard-workpanel.js`).
- Follow fast-verification-first policy (`(3807)=a`): no unfiltered `go test -tags browser` sweeps; run targeted unit/contract tests and optional targeted `-run` synthetic 500-topic timing check if needed.

## Phases

### Phase 1: 500-Topic Switch Reflow Elimination and Off-Screen Pinned/Docked Freeze

1. **Eliminate mid-loop thrash in `applyFree` (`dashboard-board-free-canvas.js:52-64`):**
   - Snapshot selection/lease exemptions once prior to the loop and batch read/write phases cleanly.
2. **Single-commit slice settling (`dashboard-board-stub.js:91-114`) & scroller-cache reuse (`stream-range.js:618-629`):**
   - Refactor `stubSettleSlice` / `stubFlush` to perform a single batched DOM commit per slice.
   - Reuse cached scroller metrics inside `rangeHold` without redundant synchronous reflows.
3. **Lightweight 500-topic reconcile lease sync (`dashboard-board-virtual.js:735-834`):**
   - Split lightweight lease reconciliation from viewport-driven hydration so switching to a 500-topic board avoids synchronous full-board DOM work.
4. **Off-screen pinned/docked panel freeze & virtualization (`residency-ledger.js`, `dashboard-frame-cap.js`, `dashboard-board-virtual.js`, `cards-*.js`):**
   - Track visibility/viewport intersection for pinned/docked panels (reconciling `"docked"` / `"pinned"` residency accounting), freeze off-screen update work and apply safe containment/virtualization, and thaw/flush dirty updates immediately when scrolled into view or focused.
5. **Fast verification (`(3807)=a`):**
   - Local: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py --check`.
   - Add unit tests covering: pre-loop `applyFree` exemption snapshot (verifying zero mid-loop `virtualHasSelection`/`virtualSyncLeases` calls), single-commit `stubSettleSlice`, `rangeHold` cache hit, lightweight 500-topic reconcile cost, and off-screen pinned/docked freeze + thaw on visibility change.
   - `w5090`: `go test ./internal/frontendcontract` and targeted `go test ./internal/wsdashboard ./internal/wswhiteboard` unit tests.
