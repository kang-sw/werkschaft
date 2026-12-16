---
title: "보드 가상화 복원 범위 재요청 및 분리 DOM·리스너 누수 수정 ((4940)=a)"
blocked-by:
  - 261213-feat-frontend-composite-accumulation-budget-gate
related:
  261213-feat-frontend-composite-accumulation-budget-gate: follow-up-burns-down-retraversal-loading-and-detached-node-ratchet
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8c2a6dcb4b5d1007
sage-review-completeness-reviewed: 8c2a6dcb4b5d1007
---

# Fix board virtualizer restore range refetch and detached stream DOM/listener leak

## Background

**Priority: HIGH.** During calibration of `261213-feat-frontend-composite-accumulation-budget-gate` on `impl/develop/thong-line-bluff`, a 151s `optedOut` 3-cycle composite browser diagnostic run after full GC (`scratch/cardiacboundlessdiametergoldmine/composite-report-diag-D2.json`, recorded at commit `ea755afeee921620d73fb8cc06b4b9642f9331a4`) reported two compounding lifecycle defects (historical diagnostic artifact not available in the tracked tree; these measurements are not the landed real-lazy-history calibration) while connected DOM stayed flat (`10477 / 10490 / 10493`):

1. **(D1) Re-traversal range refetch:** Range-loaded whiteboard history does not survive board virtualizer topic restore (diagnostic reports `whiteboardBytes == 0` on restore), so cycles 1 and 2 each re-fetch **4 `GET /s/livesession/topic`** requests (`stream-hydrate.js` -> `rangeFill` -> `rangeAuto` -> `rangePage`) and re-show **8 loading states** (`4 .history-gap` + `4 .wb-history`) for topics within cache budget, violating the invisible-restoration invariant (`261213-epic-frontend-structural-perf-and-authoring-contract`).
2. **(D2) Unbounded detached DOM and JS event-listener leak:** Unexplained renderer nodes grow monotonically across cycles (**`10389 -> 10861 -> 11450`**, `+472` / `+589` per cycle) and JS event listeners climb (**`1766 -> 1791 -> 1816`**, `+25` per cycle). Each refetch replaces `.topic-stream` and `.history-gap` subtrees while leaving the old subtrees JS-retained after full GC:
   - `div.topic-stream`: `5 / 388 / 388 -> 9 / 716 / 569 -> 13 / 1044 / 808` (`+4` roots, `+328` nodes/cycle, `808/1044` JS-wrapped).
   - `div.history-gap`: `14 / 308 / 20 -> 18 / 396 / 24 -> 22 / 484 / 28` (`+4` roots, `+88` nodes/cycle).
   - These roots account for 416 nodes/cycle (~71–88% of the reported renderer-node increments). Their causal connection to the `+25` listeners/cycle increase remains unproven without a retainer walk; the predecessor Result explicitly leaves that walk to this ticket.

Under Owner decision `(4940)=a` (2026-12-16), `261213-feat-frontend-composite-accumulation-budget-gate` landed with temporary decrease-only ceilings frozen in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` (landed at `b8a5e518f01e664811780d2ae2f5e3051395ab36`: `ceilings.retraversalLoading = 8`, `ceilings.unexplainedGrowth = 10000`, `ceilings.unexplainedNodes = 70000`; `(5270)=a` interim targets are `650` and `12200` for growth and total unexplained nodes respectively; `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json#L172-L214`) and assigned D1 and D2 to this ticket.

Parent alignment: `261213-epic-frontend-structural-perf-and-authoring-contract` Cross-Child Decisions require invisible restoration (3776), bidirectional eviction (3743), protected residency (3744), and T0 browser-local compatibility. This follow-up implements the first without relaxing the others; the epic remains `todo`, while the composite predecessor is `done` at the verification baseline.

## Decisions

- `(4940)=a` (Owner confirmed): Fix both **(D1)** board virtualizer restore range refetch and **(D2)** unbounded detached `.topic-stream` / `.history-gap` DOM and JS listener leak in a dedicated high-priority bug ticket, and eliminate redundant within-budget loading and retained stream/listener growth as measured under (5429).
  - Rejected alternative: Blocking `261213-feat-frontend-composite-accumulation-budget-gate` until D1/D2 are resolved (rejected so the composite gate can enforce monotonic ceilings immediately on `develop` while this bug is fixed cleanly).
- (5429)=A (confirmed) Restore the (5270)=a aggregate ceilings of 12200 unexplained nodes and 650 adjacent-cycle growth. Separately enforce (4940)=a with zero growth of retained affected roots and listeners after full GC, zero redundant within-budget range refetches and zero re-traversal loading states. Rejected: zero aggregate growth across unrelated renderer fluctuations would contradict the calibrated 650 target and introduce flakiness without improving direct leak detection.
- Compatibility tier: **T0 transparent** (`ai-docs/manuals/release-compatibility.md`) — frontend whiteboard/dashboard virtualizer lifecycle fix and browser test ceiling retirement only; no MCP, daemon wire, or on-disk store changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Evidence-driven retainer fix (D2):** Capture a CDP HeapProfiler retainer walk on the reproduced scenario before finalizing the D2 fix rather than guessing at retainers. Known suspect surfaces across `agents-plugin-tool/internal/wswhiteboard/assets/stream-hydrate.js`, `stream-range.js`, `stream-navigation.js`, and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` (plus related observer owners `dashboard-board-scroll.js`, `dashboard-frames.js`, `dashboard-frame-cap.js`) include:
  - `ResizeObserver` / `IntersectionObserver` targets not unobserved when topic bodies or streams are evicted/replaced.
  - `kit.keep(h)` closures (`stream-hydrate.js`) and `plans`/`heights` geometry closures (`fillBatch`).
  - `rangeBusy` (Set) and `rangeFlights` (WeakMap) entries (`stream-range.js#L11`, `rangePage`) whose `current()` checks flight and board identity without DOM connectivity; `done()` already deletes the matching flight and busy entry and removes `data-loading`, and the action checks `gap.isConnected` (`stream-range.js#L128-L175`). Whether another path prevents settlement requires the retainer walk.
  - `unfilled` map and `saved` snapshot parameters (`rangeRestore`, `rehydrate` in `stream-range.js#L216-L232`, `#L318-L341`); `saved` is not a map. Retention of detached nodes or closures remains a hypothesis.
- **Preserve bounded residency:** Fixing D1 must preserve `boardBodyCache` bounded eviction (`virtualEvict` / `virtualHydrate` in `dashboard-board-virtual.js`) and must not disable cache eviction or introduce unbounded in-memory retention.
- Keep all browser verification host-neutral (no hardcoded machine lock profiles) and compliant with `rule.unified-test-wait-criteria`.

## Prior Decisions

- 261213-feat-frontend-composite-accumulation-budget-gate (2026-12-17, Edition 6b1b5c21c9): "unexplainedNodes interim 70000 (target 12200) and unexplainedGrowth interim 10000 (target 650)" — bearing: constrains
- 695dae36fb (2026-12-16, commit): "A missing or invalid measurement.warmupCycles fails a check and falls back to 1, so a NaN loop bound can never yield zero cycles that pass vacuously." — bearing: constrains
- 21342c2653 (2026-12-17, commit): "forceFlush: RANGE_FLUSHES 8 continuations via window.setTimeout, stops on ran() or historyEpoch change; flight.force is set by rangeApply's scheduler path." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | stream-range.js, stream-navigation.js, stream-hydrate.js, dashboard-board-virtual.js and composite testdata. |
| scope.surface | cross-module | Whiteboard stream lifecycle and dashboard virtualizer restore. |
| scope.new_public_symbol | no | Phase 1 names existing browser-local symbols only. |
| scope.new_type_contract | no | No new type/signature proposed in Phase 1. |
| scope.test_surface | existing | composite-budget.browser.cjs and composite_budget_browser_test.go; focused coverage can extend existing tests. |
| complexity.reuse_points | confirmed | boardBodyCache, virtualHydrate, rangeRestore and composite gate exist at b8a5e518f0. |
| complexity.side_effect_risk | high | Eviction and asynchronous settlement can retain nodes or discard range state. |
| risk.correctness | high | Restore must preserve loaded rows and reading anchors without redundant fetches. |
| risk.fit | moderate | Epic (3776) requires invisible restore and bounded residency; direct leak checks complement the aggregate ceilings (5429). |
| risk.test | high | Historical diagnostic artifact unavailable; new retainer proof and listener assertions required. |
| risk.security_or_contract | moderate | T0 requires preserving endpoints, relay payloads and persisted state under the epic contract. |

## Phases

### Phase 1: Fix board virtualizer restore refetch (D1), eliminate detached stream/listener leak (D2), and retire interim ceilings

1. Reproduce D1 and D2 against the landed `261213-feat-frontend-composite-accumulation-budget-gate` harness (`agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs`) and capture a CDP HeapProfiler retainer walk identifying the exact retaining roots/closures for detached `div.topic-stream`, `div.history-gap`, and leaked JS listeners.
2. Fix **(D1) Re-traversal range refetch:** Trace the cache-hit path through `virtualCollapse` / `virtualHydrate` (`dashboard-board-virtual.js#L697`, `#L930-L998`) separately from `virtualEvict` on pressure or staleness (`#L234-L250`), `restoreRows` (`stream-navigation.js#L174-L235`) / `rehydrate` (`stream-range.js#L322-L341`), and `rangeRead` / `rangeRestore` / `rangeFill` (`stream-range.js`, called from `stream-hydrate.js#L94` for `rangeFill`), so re-visiting a topic within cache budget restores its previously loaded range state invisibly with `0` redundant `GET /s/livesession/topic` refetches and `0` `.history-gap` / `.wb-history` loading states.
3. Fix **(D2) Detached DOM & listener leak:** Break every HeapProfiler-confirmed retainer path on topic eviction, stream replacement, and detached-history flight settlement (cleaning up observers, `rangeFlights`, `kit.keep` / `plans` / `heights` closures, and the `unfilled` map / `saved` snapshots across `stream-hydrate.js`, `stream-range.js`, `stream-navigation.js`, `dashboard-board-virtual.js`, and any implicated observer helper) so retained affected roots and listeners show zero growth after full GC across measured cycles.
4. In `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json`, set `retraversalLoading=0`, `unexplainedGrowth=650` and `unexplainedNodes=12200`. Retire the corresponding interim metadata and update the assertions and labels in `composite-budget.browser.cjs` together (startup consistency check at lines 1850–1853). Keep the renderer-wide checks for total nodes minus connected DOM and ledger-detached nodes and adjacent settled-cycle deltas (lines 623–625, 1479–1490, 1506–1508). Add separate failing assertions for redundant in-budget requests and growth of retained affected roots and listeners after GC over repeated equivalent visits. Current listener and detached-root diagnostics alone cannot enforce (5429). Count each affected root class and its listeners against the first measured cycle after warm-up, without retaining the measured DOM in test instrumentation.
5. Verification:
   - From `agents-plugin-tool/`, build with `node frontend/build.mjs --install`, run `npm run --prefix frontend verify` (includes `TestFrontendSourceContract*` and `TestJSTestwaitRatchet`), then `python3 scripts/generate-package-assets.py` and its `--check` mode. When post-write reads or parsing change, run only the remaining `go test -count=1 -run 'TestPostWriteRead|TestParse' ./internal/frontendcontract` checks per `frontend-authoring.md` §7. Keep `go test -count=1 ./internal/wstestutil/...` for wait and OS guards.
   - Use condition-based waits and shared budgets. Run only targeted browser checks. For the composite gate use `ws/exec.locked` with `exclusive: true`, selecting a calibration profile from `ws/config.get(key: "exec.lock_profiles")` if configured and otherwise omitting the profile. From the module root run `WS_REQUIRE_BROWSER_GATE=1 WS_PLAYWRIGHT_MODULE="<resolved module directory>" go test -tags browser -count=1 -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard` in enforcement mode.
   - Follow the FE-first live-source workflow for visual verification, obtaining explicit approval before a swap. Record commands, observed metrics and any unrun gates under `omitted:`.
   - Verify zero redundant requests and loading states when a previously loaded range remains cached. Count requests by topic, revision and range. Distinguish legitimate first loads, explicit requests, stale revisions and pressure misses. Preserve the pressure eviction checks, positive renderer coverage, warm-up checks, both companion profiles, and A -> B -> A history drains.
   - Exercise isolated restore and settlement regressions, including detached automatic and explicit flights, and compare before/after full-GC retainer paths and listener counts. Confirm `WS_COMPOSITE_INJECT=detached-leak` still fails the aggregate gate. Its classless elements have no listeners (`composite-budget.browser.cjs:363`). Add focused negative cases that independently fail each direct check, retaining an affected root without listeners and growing affected listeners with a fixed root count while staying below the aggregate ceilings. Verify clean controls pass.
   - Independent `code-review-lite` and `code-review-performance`.
