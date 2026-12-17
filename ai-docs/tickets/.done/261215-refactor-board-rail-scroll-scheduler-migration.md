---
title: "보드·레일 스크롤 레이아웃 읽기 스케줄러 마이그레이션 및 #bcol 래칫 제거 ((3804)=a·(4936)=a·(4937)=a 후속)"
blocked-by:
  - 261213-feat-frontend-composite-accumulation-budget-gate
related:
  261213-feat-frontend-composite-accumulation-budget-gate: follow-up-retires-board-rail-ratchet
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c62ae8296bf505b7
sage-review-completeness-reviewed: c62ae8296bf505b7
completed: 2026-12-17
---

# Migrate board and whiteboard rail scroll paths to `wsLayoutScheduler` and retire `#bcol` ratchets

## Background

The layout-scheduler migration (`0731b1f9d3`) completed 3 of 5 forced-layout hotspots and deferred the remaining board (`dashboard-board-gesture.js`, `dashboard-board-scroll.js`) and whiteboard rail (`wswhiteboard/assets/rail.js`, plus the `(3777)` sticky-header check) scroll bypasses to a follow-up ticket under Owner decision `(3804)=a` (the earlier C4 board migration attempt was reverted `eeb45ef9e0 -> 1a691e2dbe`).

The composite gate landed under (4259)=c, decision (3986) in `261213-feat-frontend-composite-accumulation-budget-gate`. It isolates attributed scroll work under decrease-only limits. Unattributed forced layouts have a hard limit of zero. The static contract's `DebtCeiling` is 278 at `agents-plugin-tool/internal/frontendcontract/allowlist.go#L11-L12`.

During calibration of `261213-feat-frontend-composite-accumulation-budget-gate`, Owner settled two addendum decisions (`(4936)=a` and `(4937)=a`, 2026-12-16) assigning the remaining `#bcol` decrease-only ceilings to this ticket:

- **`(4936)=a`:** `#bcol` deferred gesture-scroll-loop forced layouts (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js` `flush`/`frame`) and the `#bcol` `bcolSchedulerFlush` decrease-only ratchet (`32` -> `<= 1`).
- **`(4937)=a`:** 3 non-gesture `#bcol` forced-layout sites:
  1. `agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js` history height measurement (`.history-live` `getBoundingClientRect().height`, ~4 layouts),
  2. `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` `readyHeight` (`getBoundingClientRect()` / `getClientRects()`, ~4 layouts),
  3. `about:srcdoc` card-content initialization forced layout (~4 layouts).
  (`virtualHasSelection` 2 sites are fixed directly inside `261213-feat-frontend-composite-accumulation-budget-gate` and are not part of this ticket.)

This follow-up ticket tracks migrating the board/rail scroll paths and the three non-gesture `#bcol` sites onto `wsLayoutScheduler`, removing their `allowlist.tsv` debt rows, and burning down the `#bcol` forced-layout and `bcolSchedulerFlush` decrease-only ratchets in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` to hard `0` forced layouts and `<= 1` read-pass flush.

Verified baseline: `b8a5e518f01e664811780d2ae2f5e3051395ab36`. The landed keys are `boardRailForced=26`, `bcolNonDeferredForced=12`, and `bcolSchedulerFlush=32`; `schedulerReadPassFlush=1` is the separate strict `#convo` limit (`agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json#L185-L190`). The pure-scroll assertions require hard layouts `=== 0`, count distinct non-ambient scheduler flushes, and enforce the deferred and site-specific caps separately (`agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs#L1599-L1616`). Scheduler read/post-write-read layouts remain a separate charged bucket, so the target is zero deferred/non-deferred forced layouts with at most one scheduled read-pass flush, as the owner decisions specify.

At this baseline, the exact non-gesture classifier matches are history-height stacks with `init` and `virtualHydrate` callers, `readyHeight` with `fillBatch`, and `about:srcdoc` `layout` with `initBody` and `init` (`agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs#L77-L81`). The ~4 counts above are historical calibration observations, not three individually enforced caps. Gesture `flush`/`frame` stacks, including gesture work nested inside scheduler steps, are charged to the deferred bucket (`agents-plugin-tool/internal/wsdashboard/testdata/composite-classify.cjs#L64-L92`).

The remaining exact debt rows for the named scroll files are the gesture `raf schedule` row and eight whiteboard rail rows (`raf (top)`, `read-phase-unresolved setup`, `setup.readInset`, `read-phase-write setup.measurePanels`, `setup.measurePanels.item.probes`, `setup.observeLayoutTargets`, `setup.readPanels`, and `scroll-listener setup`); there is no `dashboard-board-scroll.js` row (`agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv#L48`, `#L133`, `#L159-L160`, `#L183-L186`, `#L242`; bounded exact-filename search). Migration of that file remains required by `(3804)=a` despite the absence of a debt row.

The linked composite ticket's later `(4985)=a` also assigns `ambientRefitFlush=2 -> 0` to this member. Its classifier is the shell `agents-plugin-tool/internal/wsdashboard/assets/rail.js` `botOver`, and only a flush containing exclusively that refit is ambient (`agents-plugin-tool/internal/wsdashboard/testdata/composite-classify.cjs#L5-L35`); the assertion applies to each pure-scroll surface (`agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs#L1606`). See `botWatch` / `phasedFit` at `agents-plugin-tool/internal/wsdashboard/assets/rail.js#L1445-L1498`.

The parent of the scheduler and composite tickets is `261213-epic-frontend-structural-perf-and-authoring-contract` (todo). Its no-visible-UX-change, invisible restoration, and T0 invariants still apply. Its Child Tickets and Completion Criteria retain the original four-child framing; the landed composite Decisions narrow that framing with the owner-approved follow-up ratchets. This member has no explicit `parent:` field.

## Decisions

- `(3804)=a` & `(4259)=c` (Owner confirmed): Keep the board/rail scroll migration in a dedicated follow-up ticket so `261213-feat-frontend-composite-accumulation-budget-gate` can enforce hard `0` forced layouts on every other surface immediately without reversing `(3804)=a`.
- `(4936)=a` (Owner confirmed): This ticket also owns burning down the composite gate's decrease-only `#bcol` ceilings for deferred gesture-scroll-loop forced layouts (`dashboard-board-gesture.js` `flush`/`frame`) and `#bcol` `bcolSchedulerFlush` (`32` -> `<= 1`).
- `(4937)=a` (Owner confirmed): This ticket also owns eliminating the 3 non-gesture `#bcol` forced-layout sites (`stream-navigation.js` history height, `wswhiteboard/assets/stream.js` `readyHeight`, and `about:srcdoc` card-content init) and retiring their composite-gate ceilings (`virtualHasSelection` 2 sites remain in `261213-feat-frontend-composite-accumulation-budget-gate`).
- (5427) Include the shell bottom-bar refit on both pure-scroll surfaces. Owner (4985)=a in `261213-feat-frontend-composite-accumulation-budget-gate` assigns this ticket `ambientRefitFlush` retirement from 2 to 0. Preserve the separate (4939) visible idle allowance and strict treatment of mixed flushes.
- Compatibility tier: **T0 transparent** (`ai-docs/manuals/release-compatibility.md`) — frontend asset scheduling refactor, static contract allowlist tightening, and test ratchet retirement only; no MCP, daemon wire, or on-disk store changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Scope covers:
  1. The three deferred scroll files (`dashboard-board-gesture.js` including `flush`/`frame`, `dashboard-board-scroll.js`, `wswhiteboard/assets/rail.js`, plus the `(3777)` sticky-header check),
  2. The 3 non-gesture `#bcol` sites (`wswhiteboard/assets/stream-navigation.js` history height, `wswhiteboard/assets/stream.js` `readyHeight`, and the `about:srcdoc` card-content init site — confirm the exact script origin inside rendered `srcdoc` HTML from the composite-gate stack trace rather than assuming a standalone filename),
  3. Shell `wsdashboard/assets/rail.js` bottom-bar refit and the `ambientRefitFlush` ceiling, separate from the whiteboard sticky rail,
  4. The migrated `allowlist.tsv` debt entries and `DebtCeiling` tightening, and
  5. Retiring the `#bcol` forced-layout and `bcolSchedulerFlush` (`32` -> `<= 1`) decrease-only ratchets in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` / `composite-budget.browser.cjs`.
- Out of scope: `virtualHasSelection` (2 sites, fixed directly in `261213-feat-frontend-composite-accumulation-budget-gate`), `#convo` `dashboard-convo-scroll.js` (`261216-refactor-convo-scroll-read-write-phase-split`), and board virtualizer restore refetch / detached DOM leak (`261216-bug-board-virtual-restore-range-refetch-and-detached-stream-leak`).
- Investigate and avoid repeating the regressions that caused the C4 board revert (`eeb45ef9e0 -> 1a691e2dbe`), preserving board drag/pan/scroll gesture fidelity and whiteboard rail sticky-header behavior.
- Keep browser tests host-neutral (no hardcoded machine lock profiles) and compliant with `rule.unified-test-wait-criteria`.

## Prior Decisions

- 21342c2653 (2026-12-17, commit): "pageSettle returns a write closure (or null); holds are absolute targets measured from the post-insertion layout" — bearing: constrains
- 84189d4682 (2026-12-16, commit): "a scheduler flush whose every forced layout has top frame botOver in wsdashboard/assets/rail.js counts toward ambientFlushes" — bearing: constrains
- 261216-feat-whiteboard-realtime-inplace-update-and-motion (2026-12-16, Decisions): "Make `261215-refactor-board-rail-scroll-scheduler-migration` a hard `blocked-by:` prerequisite" — bearing: constrains
- 7089365e68 (2026-12-15, commit): "Owner confirmed (4259)=c to isolate deferred (3804)=a board/rail forced layouts behind a decrease-only ratchet referencing this dedicated follow-up ticket." — bearing: supports
- 83ef4d0017 (2026-12-05, commit): "Preserved develop Overview translucent overlay exclusions, sticky-header 0-dH fixes, flowJump + bootFrameGen/resetCol/wsReadPhase, LoAF stubSettle batching, and navNow MOUNTING guard." — bearing: constrains
- c2c4646a9f (2026-12-03, commit): "Enforced pure MEASURE -> COMPUTE -> APPLY -> PUBLISH frame pipeline" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Board gesture/scroll, whiteboard rail/stream, allowlist and composite budgets. |
| scope.surface | cross-module | Existing per-document wsLayoutScheduler used by dashboard and whiteboard. |
| scope.new_public_symbol | no | Phase 1 migrates existing callers; no new exported symbol specified. |
| scope.new_type_contract | no | Existing scheduler contract reused; no new signature specified. |
| scope.test_surface | existing | Existing composite-budget.browser.cjs and frontendcontract gates. |
| complexity.reuse_points | confirmed | wsLayoutScheduler, wsReadPhase/wsWritePhase and composite classifiers. |
| complexity.side_effect_risk | high | Phase timing affects gesture anchors, sticky placement and card sizing. |
| risk.correctness | high | Prior C4 revert and nested gesture layouts require preserving same-frame behavior. |
| risk.fit | moderate | Shell refit shares the pure-scroll gate with the board and conversation. |
| risk.test | high | Quantitative cross-document browser gate and same-frame sticky-header assertions. |
| risk.security_or_contract | moderate | T0 requires unchanged relay/storage contracts and iframe sandbox behavior. |

## Phases

### Phase 1: Migrate board/rail scroll and non-gesture `#bcol` sites onto `wsLayoutScheduler` and retire `#bcol` composite ratchets

1. Inspect the reverted C4 migration (`eeb45ef9e0 -> 1a691e2dbe`), every remaining debt entry in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` for `dashboard-board-gesture.js`, `dashboard-board-scroll.js`, and `wswhiteboard/assets/rail.js`, and the composite-gate stack traces for the 3 non-gesture `#bcol` sites (`stream-navigation.js` `.history-live` height, `wswhiteboard/assets/stream.js` `readyHeight`, and `about:srcdoc` card-content init).
2. Batch geometry reads and DOM writes through `wsLayoutScheduler` across `dashboard-board-gesture.js` (`flush`/`frame`), `dashboard-board-scroll.js`, `wswhiteboard/assets/rail.js` (including the `(3777)` sticky-header check), and the 3 non-gesture `#bcol` sites, driving `#bcol` forced layouts to `0` and `#bcol` `bcolSchedulerFlush` from `32` down to `<= 1` without breaking gesture latency, sticky-header pinning, or `srcdoc` card sizing.
   - Retire the independent gesture rAF loop. Preserve open batches across same-task scheduler flushes, synchronous nested boot behavior, no-rAF fixtures, and the zero-box versus padded-box distinction documented in `1a691e2dbe`. Preserve the existing board anchor and scroll ownership for (5251), including page-settle holds.
   - Replace read-phase rail mutations with invalidation-only probe writes, next-frame reads and write-phase cleanup/drawing. Use cached measurements for same-frame steady scrolling (3777). Trace the rendered frame against the candidate `wswhiteboard/assets/panel-diff.js#L359-L383` in `wswhiteboard/render_assets.go#L288` before changing its layout path.
   - Eliminate forced shell refit flushes while preserving compact and expanded usage-label fit. Remove obsolete refit work and any retired adapter entry. Adapter rows do not count toward the debt ceiling.
3. Remove the migrated debt rows from `allowlist.tsv` (tightening `DebtCeiling` in `agents-plugin-tool/internal/frontendcontract/allowlist.go`) and retire the temporary `#bcol` forced-layout and `bcolSchedulerFlush` ratchets in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` / `composite-budget.browser.cjs`.
4. Verification:
   - From `agents-plugin-tool/`, build with `node frontend/build.mjs --install`, run `npm run --prefix frontend verify` (includes `TestFrontendSourceContract*` and `TestJSTestwaitRatchet`), then `python3 scripts/generate-package-assets.py` and its `--check` mode. When post-write reads or parsing change, run only the remaining `go test -count=1 -run 'TestPostWriteRead|TestParse' ./internal/frontendcontract` checks per `frontend-authoring.md` §7. Keep `go test -count=1 ./internal/wstestutil/...` for wait and OS guards.
   - Use condition-based waits and shared budgets. Run only targeted browser checks. For the composite gate use `ws/exec.locked` with `exclusive: true`, selecting a calibration profile from `ws/config.get(key: "exec.lock_profiles")` if configured and otherwise omitting the profile. From the module root run `WS_REQUIRE_BROWSER_GATE=1 WS_PLAYWRIGHT_MODULE="<resolved module directory>" go test -tags browser -count=1 -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard` in enforcement mode.
   - Follow the FE-first live-source workflow for visual verification, obtaining explicit approval before a swap. Record commands, observed metrics and any unrun gates under `omitted:`.
   - Require `boardRailForced=0`, `bcolNonDeferredForced=0`, `bcolSchedulerFlush <= 1` and `ambientRefitFlush=0`. Preserve `schedulerReadPassFlush=1`, `convoScrollForced=14` or stricter landed values and hard zero for other layouts. Keep classifier coverage for pure and mixed refits and nested gestures. Exercise `TestCompositeClassifierCases`, `TestBoardScrollUpdateBoundaryBrowser` and `TestBoardScrollStabilityBrowser` in `./internal/wsdashboard` and `TestRailScrollDeferralBrowser` in `./internal/wswhiteboard` with focused `-tags browser -run` filters. Update `internal/wswhiteboard/testdata/rail-scroll-deferral.browser.cjs:76-105` to replace the same-pump completion assertion. Check one probe pair for the changed header, stable cached sticky geometry through the extra measurement frame, and no pending callbacks or further probes after cleanup. Preserve same-frame placement during steady scroll. Run `TestRailLayoutReadsBeforeWrites` in `./internal/wswhiteboard` and `TestBoardIdlePanelBrowser` in `./internal/wsdashboard` with the applicable targeted filters. Verify anchor stability, gestures, frame sizing and bottom-bar fit.
   - Independent `code-review-lite` and `code-review-performance`.

### Result (3ab1686832) - 2026-12-17

The board now schedules geometry and gesture work through the document layout queue. It preserves same-task batches, synchronous nested boot, the no-rAF fallback, zero versus padded boxes, and absolute page-settle holds. The sticky rail stages invalidated probes outside the topic, reuses cached positions through measurement and updates steady scroll in the same frame. Shell usage labels fit from observed widths.

History height and refill work use visible rolling reads, retaining pending cached heights through hidden boot. Passive scroll ownership waits for skipped streams to render. Loading gutters keep their boxes through request completion. The rendered `about:srcdoc:4746` stack matched `panel-diff.js:360`. Diff gutters and document frame sizing now follow resize observation. This is T0 and leaves storage, wire formats, frame sandboxing, and the board virtualizer unchanged.

- Removed nine debt rows from the landed ceiling of 277 (the background's 278 predates `a2ef229e51`). The new ceiling is 268. `stream-navigation.js` is 48,344 bytes against 49,152.
- Enforced hard board, rail, non-gesture and ambient limits of zero and one scheduled read-pass flush per surface. Preserved nested gesture and mixed refit attribution, the conversation limit of 14, zero re-traversal loading and the 12,200 unexplained-node bound. With lead approval, warm-up expands only closed runs so it cannot close open history. Every lazy load, measured cycle, pressure step and budget remains enforced.

Verification on `3ab1686832` from `agents-plugin-tool/` used isolated Chromium and the frontend build. No live-source swap was authorized or performed.

- `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py` and its `--check` passed. Frontend tests recorded 6,743 passes, three unrelated composer Chromium cases skipped by the Node harness, and one existing 1.1 MB remote-chat bundle warning.
- `go test -count=1 -run 'TestPostWriteRead|TestParse' ./internal/frontendcontract`, `go test -count=1 ./internal/wstestutil/...`, focused whiteboard contracts including `TestRailLayoutReadsBeforeWrites`, 134 Node cases, and 16 targeted Go browser tests passed. These include the composite classifier, board update boundary, stability, center anchor, idle panel, Quick Look sizing, bottom-bar fit, rail deferral, panel diff and history anchors. No additional warnings or skips.
- Exclusive `WS_REQUIRE_BROWSER_GATE=1 go test -tags browser -count=1 -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard` failed two idle timing checks out of 275 checks. In both profiles hard, board/rail, non-gesture and ambient counts were zero. Board scheduler flushes were 1/1, conversation scheduler flushes 0/0 and conversation forced counts 4/0. Loading was zero in all six cycles with connected peaks 15,717/15,806/15,809 and 15,902/15,991/15,994.
- Opted-in idle callback time reached 590.6 ms against 300 ms and the slowest callback took 77.6 ms against 50 ms. Host load averages went from 11.71/10.22/10.56 to 13.22/11.94/11.06. The companion accounted for 125 of 127 animation callbacks. The report does not attribute the maximum to a specific callback. The lead requires independent quiet-host verification before integration. Both ceilings remain enforced.
- Supplemental SnapDeck 0512, Feel and P4 checks and history auto-fold row counts also failed with the original assets from `19f17cbae1`. Auto-fold anchors moved zero pixels in both versions. No constraints were relaxed.

Full independent correctness, fit, test and performance review covered all 57 files in `19f17cbae1..3ab1686832`. No Critical or Important findings remained. Minor notes covered the tray clip-path transition, shared Playwright timeout setup in two fixtures and the lack of a committed loading-toggle regression. A separate Chromium probe observed no additional layouts on the loading transition. Per lead direction the two timing failures remain open for verification before integration.
