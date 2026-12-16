---
title: "보드 가상화 복원 범위 재요청 및 분리 DOM·리스너 누수 수정 ((4940)=a)"
blocked-by:
  - 261213-feat-frontend-composite-accumulation-budget-gate
related:
  261213-feat-frontend-composite-accumulation-budget-gate: follow-up-burns-down-retraversal-loading-and-detached-node-ratchet
---

# Fix board virtualizer restore range refetch and detached stream DOM/listener leak

## Background

**Priority: HIGH.** During calibration of `261213-feat-frontend-composite-accumulation-budget-gate` on `impl/develop/thong-line-bluff`, a 151s `optedOut` 3-cycle composite browser diagnostic run after full GC (`scratch/cardiacboundlessdiametergoldmine/composite-report-diag-D2.json`, recorded at commit `ea755afeee921620d73fb8cc06b4b9642f9331a4`) proved two compounding lifecycle defects while connected DOM stayed flat (`10477 / 10490 / 10493`):

1. **(D1) Re-traversal range refetch:** Range-loaded whiteboard history does not survive board virtualizer topic restore (diagnostic reports `whiteboardBytes == 0` on restore), so cycles 1 and 2 each re-fetch **4 `GET /s/livesession/topic`** requests (`stream-hydrate.js` -> `rangeFill` -> `rangeAuto` -> `rangePage`) and re-show **8 loading states** (`4 .history-gap` + `4 .wb-history`) for topics within cache budget, violating the invisible-restoration invariant (`261213-epic-frontend-structural-perf-and-authoring-contract`).
2. **(D2) Unbounded detached DOM and JS event-listener leak:** Unexplained renderer nodes grow monotonically across cycles (**`10389 -> 10861 -> 11450`**, `+472` / `+589` per cycle) and JS event listeners climb (**`1766 -> 1791 -> 1816`**, `+25` per cycle). Each refetch replaces `.topic-stream` and `.history-gap` subtrees while leaving the old subtrees JS-retained after full GC:
   - `div.topic-stream`: `5 / 388 / 388 -> 9 / 716 / 569 -> 13 / 1044 / 808` (`+4` roots, `+328` nodes/cycle, `808/1044` JS-wrapped).
   - `div.history-gap`: `14 / 308 / 20 -> 18 / 396 / 24 -> 22 / 484 / 28` (`+4` roots, `+88` nodes/cycle).
   - Together these account for ~80% of unexplained renderer-node growth and the `+25` listeners/cycle leak.

Under Owner decision `(4940)=a` (2026-12-16), `261213-feat-frontend-composite-accumulation-budget-gate` lands immediately with temporary decrease-only ceilings frozen in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` (re-traversal loading states `<= 8/cycle`, per-cycle unexplained renderer-node growth `<= ~600`; exact calibrated keys/values committed by that ticket) and delegates fixing both D1 and D2 and burning those ceilings back to `0` to this high-priority bug ticket.

## Decisions

- `(4940)=a` (Owner confirmed): Fix both **(D1)** board virtualizer restore range refetch and **(D2)** unbounded detached `.topic-stream` / `.history-gap` DOM and JS listener leak in a dedicated high-priority bug ticket, and burn the composite gate's temporary decrease-only ceilings (re-traversal loading states and per-cycle unexplained node/listener growth) back to `0`.
  - Rejected alternative: Blocking `261213-feat-frontend-composite-accumulation-budget-gate` until D1/D2 are resolved (rejected so the composite gate can enforce monotonic ceilings immediately on `develop` while this bug is fixed cleanly).
- Compatibility tier: **T0 transparent** (`ai-docs/manuals/release-compatibility.md`) — frontend whiteboard/dashboard virtualizer lifecycle fix and browser test ceiling retirement only; no MCP, daemon wire, or on-disk store changes.

## Constraints

- Follow `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`).
- **Evidence-driven retainer fix (D2):** Capture a CDP HeapProfiler retainer walk on the reproduced scenario before finalizing the D2 fix rather than guessing at retainers. Known suspect surfaces across `agents-plugin-tool/internal/wswhiteboard/assets/stream-hydrate.js`, `stream-range.js`, `stream-navigation.js`, and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` (plus related observer owners `dashboard-board-scroll.js`, `dashboard-frames.js`, `dashboard-frame-cap.js`) include:
  - `ResizeObserver` / `IntersectionObserver` targets not unobserved when topic bodies or streams are evicted/replaced.
  - `kit.keep(h)` closures (`stream-hydrate.js`) and `plans`/`heights` geometry closures (`fillBatch`).
  - `rangeFlights` entries (`stream-range.js` `rangePage`) whose `current()` checks flight and board identity without DOM connectivity, leaving `done()`/`settle()` unable to clean up detached containers.
  - `unfilled` / `saved` maps (`rangeRestore`, `rehydrate` in `stream-range.js`) retaining detached nodes or closures.
- **Preserve bounded residency:** Fixing D1 must preserve `boardBodyCache` bounded eviction (`virtualEvict` / `virtualHydrate` in `dashboard-board-virtual.js`) and must not disable cache eviction or introduce unbounded in-memory retention.
- Keep all browser verification host-neutral (no hardcoded machine lock profiles) and compliant with `rule.unified-test-wait-criteria`.

## Phases

### Phase 1: Fix board virtualizer restore refetch (D1), eliminate detached stream/listener leak (D2), and burn down composite-gate ceilings to 0

1. Reproduce D1 and D2 against the landed `261213-feat-frontend-composite-accumulation-budget-gate` harness (`agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs`) and capture a CDP HeapProfiler retainer walk identifying the exact retaining roots/closures for detached `div.topic-stream`, `div.history-gap`, and leaked JS listeners.
2. Fix **(D1) Re-traversal range refetch:** Trace why range-loaded history is dropped across `virtualEvict` / `virtualHydrate` (`dashboard-board-virtual.js`), `restoreRows` / `rehydrate` (`stream-navigation.js`), and `rangeRead` / `rangeRestore` / `rangeFill` (`stream-range.js`, `stream-hydrate.js`), so re-visiting a topic within cache budget restores its previously loaded range state invisibly with `0` redundant `GET /s/livesession/topic` refetches and `0` `.history-gap` / `.wb-history` loading states.
3. Fix **(D2) Detached DOM & listener leak:** Break every HeapProfiler-confirmed retainer path on topic eviction, stream replacement, and detached-history flight settlement (cleaning up observers, `rangeFlights`, `kit.keep` / `plans` / `heights` closures, and `unfilled` / `saved` maps across `stream-hydrate.js`, `stream-range.js`, `stream-navigation.js`, `dashboard-board-virtual.js`, and any implicated observer helper) so post-GC unexplained renderer nodes and JS listeners remain flat across cycles.
4. Burn down the temporary decrease-only ceilings in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` (and corresponding assertions in `composite-budget.browser.cjs`) for re-traversal loading states (`<= 8/cycle` -> `0`) and per-cycle unexplained node/listener growth (`<= ~600` -> `0` / flat budget), and add focused regression coverage for virtual restore + GC detachment.
5. Verification:
   - `npm run --prefix agents-plugin-tool/frontend verify` (including `TestFrontendSourceContract*` and `TestJSTestwaitRatchet`).
   - `go test -count=1 ./internal/frontendcontract/... ./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
   - Targeted `WS_REQUIRE_BROWSER_GATE=1` composite accumulation budget gate passing with `0` re-traversal loading states, `0` redundant topic refetches within budget, and flat post-GC unexplained renderer nodes and JS listeners across cycles.
   - Independent `code-review-lite` and `code-review-performance`.
