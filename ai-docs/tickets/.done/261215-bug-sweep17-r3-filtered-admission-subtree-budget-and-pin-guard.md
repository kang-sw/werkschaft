---
title: "화이트보드 가상화 스윕 17 R3 — 필터링 초기 집계·500토픽 스캔 제한·서브트리 예산·핀 재큐잉·롤링 테스트 수선"
blocked-by:
  - 261215-bug-sweep17-r2-virtual-residency-and-freeze-hardening
  - 261215-bug-sweep17-whiteboard-virtual-residency-and-panel-freeze
related:
  261215-bug-sweep17-r2-virtual-residency-and-freeze-hardening: Sweep 17 R2 cumulative repair branch (impl/develop/rule-sauna-clean @ 0392040737b2b45c9049ac17c87aa5fd1dff2d54, where R2 is .done/; ready/ on develop) targeted by this R3 follow-up
  261215-bug-sweep17-whiteboard-virtual-residency-and-panel-freeze: Sweep 17 R1 repair ticket (.done/ on impl/develop/rule-sauna-clean; ready/ on develop)
  261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze: originating FE Perf Track 2 refactor
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9130a140773c9b29
sage-review-completeness-reviewed: 9130a140773c9b29
completed: 2026-12-15
---
# Fix Sweep 17 R3 Filtered History Ownership, 500-Topic Admission Count Bound, Subtree Growth Recovery, Docked Pin Requeue, and Rolling Recount Guard

## Background

Targeted re-review of Immediate Review Sweep 17 (`e5ed88f9be541f7d69a123ed712ccf52d27d6521..ac86229252aeb19f7db73c052786dbab0085ae8d`) R2 repair commits (`5e1e3c01debe982d402557bea992d9f0c8d1a3da..0392040737b2b45c9049ac17c87aa5fd1dff2d54` on unmerged cumulative branch `impl/develop/rule-sauna-clean`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f5a06e21/review-paths/82381e11-01-findings.md`) confirmed `S17-04` and both prior local Minors closed, but returned `outcome: fix` for:

- Five independently reproduced Important findings: `S17-01` (filtered histories lose their connected row count before first publication), `S17-12` (synchronous filtered admission triggers 498 full-body counts during 500-topic boot/remount), `S17-08` (temporary subtree growth reservation raises ledger above its entire ceiling and triggers synchronous full-board reconciliation), `S17-09` (redundant unchanged `aria-pressed` pin writes during `decorate` requeue every docked topic for draft scans), and `S17-10` (rolling regression test only wraps `ledger.countDomNodes`, missing the new `virtualRetainedNodes` structural recount path).
- Two local Minor follow-ups: `dashboard-board-virtual.js:68` (share the direct row predicate with the structural walk at line 226) and `testdata/board-virtualize.test.cjs:256` (verify cross-topic selection lease transitions and release).
- One Critical suite failure (`S17-11`): `TestConvoWidthBrowser` failed twice on `0392040737b2` with `ReferenceError: sample is not defined` (independently diagnosed as an unrelated test-harness omission: `testdata/convo-width.browser.cjs` loads `cards.js` without `wb/layout-phase.js` after `d6ec863d75` + `c6f940c120`, failing identically on `develop`), and one rerun flake on `TestLaunchResolvesABareCommandOnTheEnvironPATH` (already fixed separately on `develop` at `b441f84cbc72`).

Per the Immediate Sweep repair rule, these bounded repairs restore already-settled contracts (`(3993)`, `(3995)`, `(4131)`, `(4132)`, `(4510)=a`, `frontend-authoring.md` §§3–5) cumulatively on `impl/develop/rule-sauna-clean` before re-running targeted `review-handler` (`Stamp: return`) with full-suite verification to close Sweep 17.

## Decisions

Inherited settled contracts from `261215-bug-sweep17-r2-virtual-residency-and-freeze-hardening`, `261215-bug-sweep17-whiteboard-virtual-residency-and-panel-freeze`, and `261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze`:

- **`(3993)` (Batched settle and one-slice residency lag bound):** Residency accounting stays accurate from admission through publication and under multi-node bursts without either undercounting filtered connected histories or inflating temporary reservations into global full-board recovery.
- **`(4131)` & `(4132)` (Complete retained-head counting, traversal ceiling, and creation-to-removal lifecycle):** Count every connected topic's retained subtree and open-ask/row residency with exactly one connected owner from initial tracking through first publication (including publication without a DOM mutation), keep full-body traversal calls strictly within `countCalls <= nearSet.size + 2` (including 500-topic saved-filter boot and remount), and remove counts/leases cleanly on reset and removal while retaining them for docked panes.
- **`frontend-authoring.md` §§3–5 (Bounded residency, bounded per-frame updates, zero-work off-screen/unchanged paths):** Temporary subtree growth reservations must not trigger synchronous full-board reconciliation across all 500 topics; unchanged decoration/pin attribute writes must not requeue docked topics for `O(topics * drafts)` scans; single-row rolling exchanges must avoid both `ledger.countDomNodes` and `virtualRetainedNodes` full walks.
- **`(4510)=a` (Asset size limits):** Keep `dashboard-board-virtual.js` strictly below `81,920` bytes (currently `65,361` B at `0392040737b2`) and every other touched asset/test file strictly below `40,960` bytes.
- **Compatibility tier — `T0 transparent`:** Only embedded classic JS assets and test files change; zero MCP tool, `/mcp` hello, shared store shape, tracker event, or manifest changes.
- **Scope boundary & `S17-11` posture:**
  - Fixes `S17-01`, `S17-12`, `S17-08`, `S17-09`, `S17-10`, and both local Minor follow-ups cumulatively on `impl/develop/rule-sauna-clean` (`0392040737b2b45c9049ac17c87aa5fd1dff2d54`, where R1 and R2 are `.done/`).
  - `S17-11` (`TestConvoWidthBrowser` missing `wb/layout-phase.js` from `d6ec863d75` + `c6f940c120`, and `TestLaunchResolvesABareCommandOnTheEnvironPATH` fixed on `develop` at `b441f84cbc72`) is an unrelated test-harness defect handled separately on `develop`, NOT waived or deferred: `S17-11` remains Critical until the post-repair targeted `review-handler` obtains a clean passing declared full suite.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Layout & rendering invariants:** Preserve `.wb-treply` containment in `dashboard-board.css:93` (`contain: layout style` without `paint`), `board_frame_bands_test.go`, `S17-04` held-frame release behavior, and `ws:view` / `ws:wref` rendering.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`):** Zero new fixed sleeps (`setTimeout` / `waitForTimeout`), zero per-test timeout literals, and zero new `jstestwait-baseline.tsv` or `TestTestwaitRatchet` baseline rows.
- **Static contract & debt guard:** Keep `internal/frontendcontract` `DebtCeiling` unchanged; add zero allowlist debt rows.
- **File size discipline (`git_merge_size.go` + `(4510)=a`):**
  - Keep `dashboard-board-virtual.js` (65,361 B at `0392040737b2`) strictly `< 81,920` B.
  - Keep `dashboard-board-anchor.js` (21,791 B), `cards-unit.js` (34,551 B), `dashboard-panel-freeze.js` (23,185 B), `dashboard-board.js` (38,034 B), `dashboard-board-staging.js` (37,502 B), `cards-gallery.js` (38,733 B), `terminal.js` (39,646 B), `dashboard-gallery.css` (40,253 B), and `testdata/board-virtualize.test.cjs` (39,060 B) strictly `< 40,960` B each.
  - Because `testdata/board-virtualize.test.cjs` has only 1,900 B remaining below `40,960` B, place new R3 regression tests in a new sibling `testdata/board-virtualize-r3.test.cjs` file (and wire it into the `TestBoardVirtualizeContracts` in `agents-plugin-tool/internal/wsdashboard/board_snap_deck_test.go:60-66` so it executes automatically alongside `board-virtualize.test.cjs`).
- **Disjoint scope:** Do not modify Sweep 16 scenery/shader-pack files or Sweep 18 files (`frontend/src/conv-motion/*`, `dashboard-conv-motion.js`, `dashboard.css`, `dashboard-conversation.css`).
- **Cumulative repair branch target:** Dispatch on `impl/develop/rule-sauna-clean` (`0392040737b2b45c9049ac17c87aa5fd1dff2d54`, where R1 and R2 are already `.done/`) with only the R3 draft and promotion commits cherry-picked on top. Do not merge unrelated `develop` commits; leave R1 and R2 `.done/` tickets untouched. All line citations below target `0392040737b2`.

## Prior Decisions

- 12fbd57eda (2026-12-15, commit): "stubHydrateMount must honor st.want independently of st.manual and track st.wantImmediate per key so jump/search/anchor targets bypass residency pause without forcing immediate hydration when unrequested." — bearing: constrains
- c5ea47d38b (2026-12-15, commit): "Pre-loop applyFree snapshot: virtualExemptSnapshot() (classic-script local, no window export) resolves selection anchor/focus, doc.activeElement (with .tophead form-tag guard), virtualComposing" — bearing: constrains
- 261215-bug-sweep17-r2-virtual-residency-and-freeze-hardening (2026-12-15, commit): "Promote 261215-bug-sweep17-r2-virtual-residency-and-freeze-hardening to ready/ after Owner (4510)=a and both Sage reviews passed (ec8d239f70d24acf)." — bearing: constrains
- 261215-bug-sweep17-whiteboard-virtual-residency-and-panel-freeze (2026-12-15, commit): "Integrated Office Main promoted-ticket RTM origin/impl/develop/ticket-sweep17-t2-repair @ 5092a87f3dc011a3858f502b5d421d37eca96832 via linear_docs." — bearing: supports
- 261213-feat-frontend-dom-residency-ledger-and-rolling-eviction (2026-12-13, commit): "Ledger #7: protected node/frame totals are maintained incrementally per owner (recomputed only for the owner whose leases change), and syncOwnerLeases sends one notification per reconcile." — bearing: constrains
- 1dda32a645 (2026-12-12, commit): "Batched reads before writes across place() (decorate before paintGallery), floatToolbar (routed through wsReadPhase/wsWritePhase), toolbarRowFits (reuse actsRect)" — bearing: constrains
- b70b6cff57 (2026-12-09, commit): "Reuse capture/resolve and the viewport node jump so async geometry keeps the live held center anchor; use owner-settled tab-local 50-session LRU rather than numeric scroll offsets" — bearing: supports
- 261202-refactor-ws-dashboard-board-viewport-controller (2026-12-03, commit): "Implemented Option B ((2052)=a) single-owner prefix-sum variable-height virtual list (BoardViewport) across the existing classic script fragments without editing pages.go or dashboard-session-swap.js." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js`, `dashboard-board-anchor.js`, `cards-unit.js`, `agents-plugin-tool/internal/wsdashboard/board_snap_deck_test.go`, `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs`, `board-virtualize-r3.test.cjs` |
| scope.surface | internal | Internal `wsdashboard` classic-script helpers (`virtualTopicCounts`, `virtualRetainedNodes`, `virtualReserveGrowth`, `virtualRecordChanges`, `decorateTopicNode`) and test fixtures; no new exported symbol or wire surface |
| scope.new_public_symbol | no | Repairs existing internal classic-script functions and tests without adding exported Go, TS, or `window.*` symbols |
| scope.new_type_contract | no | T0 embedded classic JS and test changes only; zero MCP, wire, store, or Go type contract changes |
| scope.test_surface | new-files | Adds sibling `testdata/board-virtualize-r3.test.cjs` wired into `TestBoardVirtualizeContracts` alongside existing `board-virtualize.test.cjs` |
| complexity.reuse_points | confirmed | Reuses `wsResidencyLedger` (`countDomNodes`, `surfaceItemNodes`, `syncOwnerLeases`, `canAutoExpand`), `virtualRetainedNodes`, `virtualRollingChange`, `wsWritePhase`, and `stream.js` `_wbRollingOwner` totals |
| complexity.side_effect_risk | high | Modifies filtered topic admission, 500-topic boot/remount traversal, temporary subtree reservation recovery, observer pin invalidation, and rolling recount guards |
| risk.correctness | high | Undercounted unpublished filtered histories, ceiling overshoot from temporary reservations, stale pin requeues, or broken rolling guards violate `(3993)`, `(4131)`, and `(4132)` |
| risk.fit | moderate | Must keep `dashboard-board-virtual.js` below 81,920 B and nine other watched files below 40,960 B per `(4510)=a` with zero `DebtCeiling` or `jstestwait-baseline.tsv` additions |
| risk.test | moderate | Requires `frontend verify`, `generate-package-assets.py --check`, targeted Node VM suites, Go CSS/contract/testwait tests, targeted `-tags browser` tests, and full-suite pass to clear `S17-11` |
| risk.security_or_contract | low | T0 embedded dashboard JS and test changes only; preserves `.wb-treply` containment, `ws:view`/`ws:wref` rendering, and zero MCP/wire/store changes |

## Phases

### Phase 1: Fix Sweep 17 R3 Findings (`S17-01`, `S17-12`, `S17-08`, `S17-09`, `S17-10`) and Local Minors

Verify R1 and R2 are in `.done/` on the implementation checkout before starting. Repair all five Important findings and both local Minor follow-ups from `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f5a06e21/review-paths/82381e11-01-findings.md` on `impl/develop/rule-sauna-clean`.

#### 1. `S17-01` — Filtered histories lose connected row count before first publication
- **Defect (at `0392040737b2`):** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js:196-212,239-268,290` and `dashboard-board-anchor.js:335-338`. Under a saved Cards filter restored before `dashboard-lifecycle.js:44-54` runs `wbForm` and calls `anchorInit` via `boardRestoreReload` (`dashboard-board-staging.js:262`), `stream.js:333-338` assigns `_wbRollingOwner` while `stream.js:192-195` and `stream-navigation.js:831-837` skip publication while filtered. The partition excludes all direct rows and spacers from board ownership whenever the rolling owner exists, leaving connected row nodes only in the lease subtotal (`6/36` connected on cold boot or after ask closure; `13` connected vs `38` protected and `43` actual nodes with an open ask, allowing expansion past ceiling). Repeated admissions check owner identity and leave the undercount in place.
- **Required behavior:** Keep exactly one connected owner for rows from initial tracking through first publication, including publication that occurs without a DOM mutation (neither double-counting nor dropping unpublished rolling rows).
- **Regression test (in `testdata/board-virtualize-r3.test.cjs`):** Exercise real stream initialization combined with `savedCardsFilter` and scheduler drains on cold boot, ask closure, unfilter (first publication with and without DOM mutation), remount, removal, and reset. Assert exact connected and protected totals after each transition. With connected nodes at the limit, assert `canAutoExpand("board", 1) === false`. With the limit one below the actual count, assert `canAutoExpand("board") === false`. The zero-estimate check alone permits equality when protected nodes remain below the limit (`agents-plugin-tool/internal/wswhiteboard/assets/residency-ledger.js:762-775`, `testdata/board-virtualize.test.cjs:362-364`).

#### 2. `S17-12` — Synchronous filtered admission exceeds full-body traversal limit on 500-topic boot/remount
- **Defect (at `0392040737b2`):** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-anchor.js:335-338` and `dashboard-board-virtual.js:261-268,944-951,1030`. The synchronous filtered admission drain describes every excluded hydrated body: combining `savedCardsFilter` with the 500-topic setup (`testdata/board-virtualize.test.cjs:311-331`) produced zero navigation targets, `498` full-body counts, and `500` descriptions on both `anchorInit` and cold full reconcile, violating `countCalls <= nearSet.size + 2`.
- **Required behavior:** Preserve `countCalls <= nearSet.size + 2` for full-body traversals during 500-topic saved-filter boot and remount (for example, reusing measured admission subtotals or integrating counting with collapse while preserving protected bodies and keeping expansion safe during any bounded deferred work).
- **Regression test (in `testdata/board-virtualize-r3.test.cjs`):** Combine `savedCardsFilter` with the 500-topic setup on both cold `anchorInit` and remount / cold full reconcile; instrument BOTH `ledger.countDomNodes` and `virtualRetainedNodes` (or structural counting helper) and assert `countCalls <= nearSet.size + 2`, accurate connected/protected totals, and safe expansion gating.

#### 3. `S17-08` — Temporary subtree growth reservation triggers full-board synchronous reconciliation
- **Defect (at `0392040737b2`):** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js:39-43,87-90,114,289-291,708-721`. Reserving multi-node subtree insertions (such as Cards buttons containing `<svg><use>` created by `cards.js:105-118` and inserted by `cards-unit.js:22-30,49-53`) raises the ledger above its entire ceiling; releasing that artificial reservation below the real ceiling triggers synchronous full reconciliation, stub cleanup, and global history scheduling (`stream.js:1038-1040`), causing `997` descriptions and `500` slot visits when 49 of 500 stub heads append a button with SVG+path (`4,000 -> 4,147` actual residency vs `24,000` ceiling).
- **Required behavior:** Keep the first-write expansion gate when pending growth could cross the ceiling, without triggering global full-board reconciliation when releasing temporary reservations below the real ceiling (resume only deferred owners with bounded per-frame work or separate temporary blocking from global ceiling recovery).
- **Regression test (in `testdata/board-virtualize-r3.test.cjs`):** Append multi-node nested controls (e.g., button + `<svg>` + `<path>`) to 49 of 500 stub heads BOTH below the real ceiling (asserting bounded per-frame descriptions and zero 500-slot full-board resume through full scheduler quiescence) AND crossing the real ceiling (asserting `canAutoExpand("board") === false` after the first write, exact final totals, and bounded per-slice settlement).

#### 4. `S17-09` — Unchanged `aria-pressed` pin writes during `decorate` requeue docked topics
- **Defect (at `0392040737b2`):** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js:74-96,107-111,257-259,346-365` and `cards-unit.js:43-57,139-144`. Before prune, `dashboard-board.js:613-621` calls settle through `cards-mount.js:548` and `cards-toolbar.js:807-817`, visiting every gallery/conversation topic; `cards-unit.js:43-57,139-144` writes `aria-pressed` on each current panel pin even when unchanged. The observer queues every such docked owner for draft scans (`100` descriptions and `10,000` lookups for 100 current panels × 100 unrelated drafts).
- **Required behavior:** Prevent redundant unchanged `aria-pressed` writes on panel pins from requeuing docked topics (guard redundant attribute writes in `cards-unit.js` and/or restrict `aria-pressed` invalidation in `dashboard-board-virtual.js` to applicable option controls), while preserving invalidation when an option control's `aria-pressed` state genuinely changes.
- **Regression test (in `testdata/board-virtualize-r3.test.cjs`):** Run production `decorate(null, true)` with observer delivery for 100 current docked panels and 100 unrelated drafts; assert zero redundant `aria-pressed` requeues and bounded/near-zero draft lookups after draining, AND include a positive test proving genuine option-control `aria-pressed` transitions still invalidate and refresh leases.

#### 5. `S17-10` — Rolling regression test misses the new `virtualRetainedNodes` full-recount path
- **Defect (at `0392040737b2`):** `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs:763-791` and `assets/dashboard-board-virtual.js:217-229,263-267`. The rolling test wraps only `ledger.countDomNodes`, so forcing `virtualRollingChange` to return `false` caused 1 section walk + 80 row walks in `virtualRetainedNodes` per exchange while the test still passed reporting zero calls.
- **Required behavior:** Instrument BOTH `ledger.countDomNodes` AND the structural recount path (`virtualRetainedNodes`), forward the history argument cleanly, and include a positive control (e.g., structural gap insertion or forced slow-path check) proving the test fails when full-section/per-row recounts occur, while keeping exact aggregate and lease assertions.
- **Regression test:** Update the rolling guard assertion (`testdata/board-virtualize.test.cjs` only within its 1,900 B headroom, or add the full dual-walker + positive-control regression test in `testdata/board-virtualize-r3.test.cjs`).

#### 6. Local Minor follow-ups
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js:68`: Share the direct rolling-row predicate with the structural walk at line 226.
- `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs:256` (or `testdata/board-virtualize-r3.test.cjs` to keep `board-virtualize.test.cjs` < 40,960 B): Exercise selection moving between two counted owners and clearing, with exact lease and refresh assertions.

#### Verification
Run from `agents-plugin-tool/` (using `ws/exec.locked` without `lane` for heavy Go checks). Verify all touched file sizes with `wc -c` (`dashboard-board-virtual.js` < 81,920 B; every other touched file < 40,960 B) and `git diff --check` clean.
1. `npm run --prefix frontend verify`
2. `python3 scripts/generate-package-assets.py --check`
3. `node --test internal/wsdashboard/testdata/board-virtualize.test.cjs internal/wsdashboard/testdata/board-virtualize-r3.test.cjs internal/wsdashboard/testdata/board-stub.test.cjs internal/wsdashboard/testdata/board-scalar-residency.test.cjs internal/wsdashboard/testdata/panel-freeze.test.cjs internal/wsdashboard/testdata/loaf-hotfix.test.cjs internal/wsdashboard/frontend-viewport-first-switch.test.js`
4. `go test -count=1 -run 'TestGalleryFreezeContainmentCSS|TestBoardTopicSkipKeepsHeadsAndSheets|TestBoardAsksNeverSkippedOrContained|TestDashboardAssetSourceAssembly' ./internal/wsdashboard`
5. `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
6. Targeted browser check (`-tags browser`, with `NODE_PATH` / `WS_PLAYWRIGHT_MODULE` / `PLAYWRIGHT_BROWSERS_PATH` / `WS_REQUIRE_FRONTEND_BUILD=1`):
   `go test -tags browser -count=1 -run '^(TestPanelFreezeContracts|TestPanelFreezeBrowser|TestBoardVirtualizeContracts|TestBoardStubContracts|TestFrontendViewportFirstSwitchContracts|TestBoardPanelFrameReuseBrowser)$' ./internal/wsdashboard`
7. Run independent pre-closure reviews (`code-review-lite` + `code-review-performance:medium`), record `### Result`, and close to `.done/` on `impl/develop/rule-sauna-clean`.

### Result (39411b4650) - 2026-12-15

- `e442a1962d` added the sibling R3 suite, shared the virtualizer harness and wired both suites into `TestBoardVirtualizeContracts`. Six of 32 tests failed on the original implementation as expected. The rolling guard now measures both full-walk paths, with a structural gap as the positive control. A separate test moves selection across two owners and clears it.
- `aebc8f2c55` seeded connected direct rows and spacers under the stream's existing rolling key. Publication replaces the seed even without a mutation. The shared predicate and per-row counts keep exchanges incremental. Cold filtered admission collapses ordinary excluded bodies before measuring, keeps protected bodies and limits idle retention to 20. Overflow uses demand stubs. A 500-topic simulated loader probe made zero hidden requests, restored three near bodies in bounded mode and restored all 500 in flow mode.
- `1fc342dd92` reserved measured subtree changes during the scheduled write, settling shrinking owners first. The burst of 49 controls over 500 topics stayed within 16 owner refreshes per slice through quiescence and blocked expansion on the first write when crossing the real limit. Guarding unchanged panel pin writes eliminated redundant invalidations while preserving genuine option changes.
- `a15b3002bc` supplied the new exclusion dependency and attribute lookup in the isolated viewport fixture. Existing assertions are unchanged. T0 remains transparent. No changes to stream APIs, release gates, wait baselines or debt allowances.
- `660c111dd2` reproduced three flow-mode failures. `39411b4650` switched automatic reloads to the existing loader, one batch of at most 12 after settlement. Navigation and manual loads keep priority. A paused or refiltered board leaves outstanding automatic responses collapsed. In a 500-topic probe, five consecutive reconciles issued one request and queued zero automatic entries in `want`, down from 100. Lowering the limit from 24,000 to 1,039 held the board at 20 live bodies. The 480 manual load buttons brought the measured total to 1,520, equal to the DOM. Recovery restored all 500 bodies and 2,000 connected nodes.

#### Verification evidence

1. Frontend build passed (80 bundles, one existing `remote-chat.mjs` size warning). Post-repair frontend verify passed both TypeScript checks, 4,147/4,147 tests with Playwright, and the source and JS wait guards.
2. Package asset check passed.
3. Seven named Node files passed 147/147.
4. Four dashboard containment and assembly tests passed.
5. Both Go wait and Windows static guards passed.
6. All six browser-tagged checks passed with Playwright and zero skips. Checks 1–6 emitted no other warnings.
7. Fresh read-only reviews on `54f7358ac7..a15b3002bc` completed. Performance (`1cc7d033-01-findings.md`) raised one Important about automatic requests bypassing the pause. The two follow-up commits above resolved it and covered the flow-mode Minor from code review (`b8dcc5ca-01-findings.md`). The remaining Minor concerns a permanent regression for cross-topic subtree moves. Separate VM probes exercised moves and nested edits, while the committed burst regression exercises additions. Lite calls for one review pass.
8. `git diff --check` passed. `dashboard-board-virtual.js` measured 74,861 bytes and all other touched files at most 35,263 bytes. R1 and R2 closures stayed intact.

The lead retains the separate S17-11 Critical gate until the targeted post-repair review passes the full suite with the test-only fixes. Neither unrelated test file changed here.
