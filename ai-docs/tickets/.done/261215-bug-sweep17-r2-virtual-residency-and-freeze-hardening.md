---
title: "화이트보드 가상화 스윕 17 R2 — 필터링 집계·프레임 보호 해제·버스트·도킹 재스캔·롤링 재계산 수선"
blocked-by:
  - 261215-bug-sweep17-whiteboard-virtual-residency-and-panel-freeze
related:
  261215-bug-sweep17-whiteboard-virtual-residency-and-panel-freeze: Sweep 17 R1 cumulative repair branch (impl/develop/rule-sauna-clean @ 5e1e3c01debe) targeted by this R2 follow-up
  261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze: originating FE Perf Track 2 refactor
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ec8d239f70d24acf
sage-review-completeness-reviewed: ec8d239f70d24acf
completed: 2026-12-15
---
# Fix Sweep 17 R2 Filtered Residency Admission, Held-Frame Release, Burst Cap, Docked Prune Rescan, and Rolling Row Recount

## Background

Targeted re-review of Immediate Sweep 17 (`e5ed88f9be54..ac86229252ae`) R1 repair commits (`e4501e603abf..5e1e3c01debe` on unmerged cumulative branch `impl/develop/rule-sauna-clean`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f5a06e21/review-paths/9340a580-01-findings.md`) confirmed `S17-02`, `S17-03`, `S17-05`, `S17-06`, and `S17-07` resolved, but returned `outcome: fix` for five independently reproduced Important findings (`S17-01`, `S17-04`, `S17-08`, `S17-09`, `S17-10`), two local Minor items (`dashboard-board-virtual.js:35`, `panel-freeze.test.cjs:518`), and one Critical suite failure (`S17-11`, non-MCP lite shard failed twice with different tests, cause unproven).

Per the Immediate Sweep repair rule, bounded repairs enforcing already-settled contracts (`(3993)`, `(3995)`, `(4131)`, `(4132)`, `frontend-authoring.md` §§4–5) are owned autonomously on the cumulative repair branch `impl/develop/rule-sauna-clean` before re-running targeted `review-handler` (`Stamp: return`) with full-suite verification to clear `S17-11` and close Sweep 17.

## Decisions

Inherited settled contracts from `261215-bug-sweep17-whiteboard-virtual-residency-and-panel-freeze` and `261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze`:

- **`(3993)` (Batched settle and one-slice residency lag bound):** Residency accounting stays accurate within the bounded one-slice allowance without undercounting retained or protected DOM so optional auto-expansion respects `connectedNodes`.
- **`(3995)` (Projection-only freeze and live protection transitions):** Freeze gates DOM projection only; off-screen panels must release protection and freeze promptly when their last protection source ends.
- **`(4131)` & `(4132)` (Complete retained-head counting and creation-to-removal lifecycle):** Count every connected topic's retained subtree (including server-rendered stubs and stream-inserted/replaced topics) without loosening `countCalls <= nearSet.size + 2` for full-body traversals, and remove counts/leases on reset and removal while retaining them for docked panes.
- **`frontend-authoring.md` §§4–5 (Bounded residency, bounded updates, zero-work off-screen/unchanged paths):** Unrelated stream updates must not rescan every docked topic body (`O(topics * drafts)`), and single-row rolling exchanges must not trigger full-topic plus per-row recounts when the rolling owner already publishes its total.
- **`(3807)=a`, `(3909)=a`:** Fast-verification-first frontend checks and host-neutral execution.
- **Compatibility tier:** `T0 transparent`. Only embedded dashboard/whiteboard classic JS assets and test suites change; no MCP tool, `/mcp` hello, shared store shape, tracker event, or manifest surface changes.
- **(4510)=a (Asset size limits):** Keep `dashboard-board-virtual.js` below 81,920 bytes. It already measures 60,992 bytes at R1 and 56,931 on `develop` at `e6df8855e004`. The default 40,960-byte warning applies on a crossing from below (`agents-plugin-tool/internal/mcp/git_merge_size.go:24-35,97-101`). The other six watched assets stay below 40,960 bytes each.
- **Rejected:** (4510) Option B, applying 40,960 bytes to all seven assets. Defer splitting the virtualizer because it would expand the five repairs to asset assembly and direct-loading fixtures.
- **Scope boundary & `S17-11` posture:**
  - Fixes `S17-01`, `S17-04`, `S17-08`, `S17-09`, `S17-10`, and the two local Minor follow-ups (`dashboard-board-virtual.js:35`, `panel-freeze.test.cjs:518`) cumulatively on `impl/develop/rule-sauna-clean` (mandatory R1 dependency at pinned base `5e1e3c01debe982d402557bea992d9f0c8d1a3da`). The lead cherry-picks only the R2 draft and promotion ticket commits onto that base to isolate the targeted re-review.
  - `S17-11` (declared full suite failed twice on `5e1e3c01debe`) is NOT waived or deferred; it remains Critical until the post-repair targeted `review-handler` obtains a clean passing full suite over the repaired snapshot.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Layout & rendering invariants:** Preserve `.wb-treply` containment in `dashboard-board.css:93` (`contain: layout style` without `paint`), `board_frame_bands_test.go`, and `ws:view` / `ws:wref` rendering.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`):** Zero new fixed sleeps (`setTimeout` / `waitForTimeout`), zero per-test timeout literals, and zero new `jstestwait-baseline.tsv` rows.
- **Static contract & debt guard:** Keep `internal/frontendcontract` `DebtCeiling` unchanged; add zero allowlist debt rows.
- **Asset size discipline (`git_merge_size.go` 40,960 B soft / 81,920 B hard limit):** Keep `dashboard-panel-freeze.js` (23,167 B at `5e1e3c01debe`), `dashboard-board.js` (38,034 B), `dashboard-board-staging.js` (37,502 B), `cards-gallery.js` (38,733 B), `terminal.js` (39,646 B), and `dashboard-gallery.css` (40,253 B) strictly below 40,960 bytes each. Keep `dashboard-board-virtual.js` strictly below 81,920 bytes per (4510)=a.
- **Disjoint scope:** Do not modify Sweep 16 scenery/shader-pack files (`frontend/src/scenery/*`, `frontend/src/shader-pack/*`, `dashboard-scenery-manager.js`) or Sweep 18 files (`frontend/src/conv-motion/*`, `dashboard-conv-motion.js`, `dashboard.css`, `dashboard-conversation.css`).
- **Cumulative repair branch target:** Before implementation, the lead cherry-picks only the R2 draft (`e6df8855e004`) and then the R2 promotion commit onto `impl/develop/rule-sauna-clean` at `5e1e3c01debe982d402557bea992d9f0c8d1a3da`. Do not merge unrelated `develop` commits. Leave the R1 `.done/` ticket untouched. The R1 ticket is complete on that branch and still ready on `develop` at `e6df8855e004` (merge base `e4501e603abf`). Phase 1 citations and `TestPanelFreezeBrowser` refer to R1. The browser test is absent from that `develop` snapshot.

## Prior Decisions

- 261215-bug-sweep17-whiteboard-virtual-residency-and-panel-freeze (2026-12-15, Decisions): "boardLedger.countDomNodes stays reserved for hydrated or exempt topic bodies, so the existing countCalls <= nearSet.size + 2 bound covers full-body traversals and is not loosened." — bearing: constrains
- 261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze (2026-12-15, commit): "Governing constraints: decision 3995 (freeze covers DOM projection only), 3992 (residency untouched), and the L4a WsPanelFreeze contract (unchanged)." — bearing: constrains
- 12fbd57eda (2026-12-15, commit): "stubHydrateMount must honor st.want independently of st.manual and track st.wantImmediate per key so jump/search/anchor targets bypass residency pause without forcing immediate hydration when unrequested." — bearing: constrains
- c5ea47d38b (2026-12-15, commit): "Lightweight reconcile & collapse: virtualBatchCollapseSteps, virtualReclaim, virtualCollapse pre-check, virtualHydrate pause-gate, and virtualIsNearNode use virtualDescribeFlags()." — bearing: constrains
- 05c8fd283b (2026-12-14, commit): "Constraints: preserve existing DOM hooks (.wb-treply-editor/well/input/mic/mention/apply/send/clear/imgs, data-has-text) used by tests and dashboard-composer-selections.js" — bearing: constrains
- 261213-feat-frontend-dom-residency-ledger-and-rolling-eviction (2026-12-13, commit): "Ledger #7: protected node/frame totals are maintained incrementally per owner (recomputed only for the owner whose leases change), and syncOwnerLeases sends one notification per reconcile." — bearing: constrains
- 5c2b5ef11c (2026-12-08, commit): "Addresses whiteboard sticky topic/panel 1-row collapse regression and top-pill offset overlap reported by owner." — bearing: supports
- 261212-feat-session-index-hot-archive-buckets-and-lazy-load (2026-12-15, Resolution (2026-12-15)): "Phase 1 (archive storage) and Phase 2 (rail Load More + gradual retention expiry) landed on impl/develop/step-badly-envy." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/assets/{dashboard-board-virtual.js,dashboard-panel-freeze.js}`, `agents-plugin-tool/internal/wsdashboard/testdata/{board-virtualize.test.cjs,board-scalar-residency.test.cjs,panel-freeze.test.cjs}` |
| scope.surface | internal | Internal `wsdashboard` classic-script helpers (`virtualDescribeNode`, `virtualTopicCounts`, `WsPanelFreeze`) and test fixtures; no new exported symbol or wire surface |
| scope.new_public_symbol | no | Repairs existing classic-script/controller behaviors without adding new exported Go, TS, or `window.*` symbols |
| scope.new_type_contract | no | T0 embedded classic JS and test changes only; no MCP, wire, store, or Go type contract changes |
| scope.test_surface | existing | Extends existing `board-virtualize.test.cjs`, `board-scalar-residency.test.cjs`, and `panel-freeze.test.cjs` |
| complexity.reuse_points | confirmed | Reuses `wsResidencyLedger` (`countDomNodes`, `surfaceItemNodes`, `hasLease`), `virtualDescribeFlags`, `virtualHasHeldFrame`, `wsWritePhase`, and `stream.js` `_wbRollingOwner` totals |
| complexity.side_effect_risk | high | Modifies filtered topic admission, burst slice residency accounting, MutationObserver/graft protection release, docked-body rescan gating, and rolling history recount behavior |
| risk.correctness | high | Missed filtered stubs/asks, stuck `data-wb-protected` after `frameReveal`, multi-slice burst overshoot, or inaccurate composite history totals break residency or freeze transitions |
| risk.fit | moderate | Must keep the virtualizer below 81,920 B and six other watched assets below 40,960 B per (4510)=a, keep `DebtCeiling` and `jstestwait-baseline.tsv` unchanged, and keep Sweep 16/18 files untouched |
| risk.test | moderate | Requires `frontend verify`, `generate-package-assets.py --check`, targeted Node VM suites, Go CSS/contract/testwait tests, targeted `-tags browser` tests, and full-suite pass to clear `S17-11` |
| risk.security_or_contract | low | T0 embedded dashboard JS and test changes only; preserves `ws:view`/`ws:wref` rendering and zero MCP/wire/store changes |

## Phases

### Phase 1: Fix Sweep 17 R2 Findings (S17-01, S17-04, S17-08, S17-09, S17-10) and Local Minors

Repair all five Important findings and two local Minor items from `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f5a06e21/review-paths/9340a580-01-findings.md` on `impl/develop/rule-sauna-clean`.

#### 1. `S17-01` — Filtered connected topics skip initial residency registration
- **Defect (at `5e1e3c01debe`):** `internal/wsdashboard/assets/dashboard-board-virtual.js:869-875,930-963` uses `anchorCards(true)` (`dashboard-board-anchor.js:214`), which excludes `data-state-filtered` sections (restored on cold load/swap by `cards-toolbar.js:249-250,504,524,816` and `cards-mount.js:384,439` before virtualization starts). Prune seeds only external sections, and the observer attaches only after a count, leaving filtered connected stubs and hydrated open-ask sections uncounted and unleased (probe counted 0/14 nodes, no open-ask lease, expansion allowed at ceiling 10).
- **Required behavior:** Seed missing connected sections on admission independently of `anchorCards` eligibility, even when there are zero navigation targets. Reuse keyed counts, avoid forced hydration, and preserve the 500-topic traversal bound (`countCalls <= nearSet.size + 2`).
- **Regression test:** Extend `internal/wsdashboard/testdata/board-virtualize.test.cjs` using separate stub and hydrated open-ask sections under a saved Cards filter (`filtered`/`topicHidden`): test filtered cold boot, remount, unfiltering, removal, and reset alongside the 500-topic traversal bound.

#### 2. `S17-04` — Ending a frame graft leaves an off-screen pane protected
- **Defect (at `5e1e3c01debe`):** `internal/wsdashboard/assets/dashboard-panel-freeze.js:31-32,310-315,334-339`. When the last ask in an inactive docked topic closes during a frame graft (`dashboard-board.js:605-609`, `dashboard-board-staging.js:170-228`), `virtualHasHeldFrame` (`dashboard-board-virtual.js:286-292`) holds protection during the ask mutation; when `frameReveal` clears `wbNext` and removes the old iframe carrying `wbOut`, the property change is invisible to the observer and `iframe.doc-frame` is missing from the protection selector, leaving `data-wb-protected` stuck and `frozen === false` until a future intersection event.
- **Required behavior:** Invalidate only the affected host on held-frame acquisition and release (including `iframe.doc-frame` insertion and removal) so removing the last ask plus deferred `frameReveal` clears `data-wb-protected` and transitions the inactive pane to `frozen` without requiring another focus or intersection event.
- **Regression test:** Extend `internal/wsdashboard/testdata/panel-freeze.test.cjs` exercising combined ask removal and deferred `frameReveal` using real `virtualDescribeFlags`, `virtualHasHeldFrame`, `frameNext`, and `frameReveal` without any subsequent focus or intersection report.

#### 3. `S17-08` — Burst of retained-header changes bypasses expansion limit across multiple slices
- **Defect (at `5e1e3c01debe`):** `internal/wsdashboard/assets/dashboard-board-virtual.js:47-73,187-202` publishes at most 16 dirty keys per write without reserving pending growth, and `layout-phase.js:169-192` defers writes queued inside a write to a later flush. A >16-topic burst (e.g., 49 stub heads in one observer batch) lets `canAutoExpand` stay `true` past `connectedNodes` across multiple flushes (violating `(3993)`'s one-slice allowance).
- **Required behavior:** Publish retained deltas within the allowed slice or reserve pending increases before the next optional expansion so `canAutoExpand` reflects the residency ceiling after the first write while preserving exact final totals and bounded per-slice work.
- **Regression test:** Extend `internal/wsdashboard/testdata/board-virtualize.test.cjs` with a multi-key burst (>16 counted stub heads updated in one observer batch) using the real layout scheduler and residency ledger; assert `canAutoExpand("board") === false` after the first write, exact final totals, and bounded work.

#### 4. `S17-09` — Unrelated stream updates rescan every docked body
- **Defect (at `5e1e3c01debe`):** `internal/wsdashboard/assets/dashboard-board-virtual.js:872-875,963,982,1017` and `dashboard-board.js:618-622` call `virtualDescribeNode` -> `virtualDescribeFlags` -> `virtualHasActiveEdit` (`:278-284`, `board-popup-composer.js:299-307`) on every docked topic during synchronous prune on any unrelated board change (measured 100 descriptions and 10,000 `data-id` queries for 100 docked topics × 100 unrelated drafts).
- **Required behavior:** Separate live-key membership tracking from lease/description refresh; seed only new or moved owners and refresh only owners whose protection or content changed, avoiding `O(topics * drafts)` scans on repeated prune or unrelated updates.
- **Regression test:** Extend `internal/wsdashboard/testdata/board-virtualize.test.cjs` with 100 docked topics and 100 unrelated drafts; assert description and descendant `data-id` query counts remain bounded (near zero for unchanged docked topics) on repeated prune and single-topic updates.

#### 5. `S17-10` — Changing one rolling row recounts the entire topic and every mounted row
- **Defect (at `5e1e3c01debe`):** `internal/wsdashboard/assets/dashboard-board-virtual.js:54-69,144-165,187-202`. When scrolling across a spacer exchanges one row, `internal/wswhiteboard/assets/stream.js:114-144,247-277` already maintains row counts and publishes the rolling owner's total, yet the observer invalidates the entire section and triggers a full topic subtree walk plus per-row recount of every mounted row and spacer (measured 1 full topic walk + 80 individual row counts for a single row replacement).
- **Required behavior:** Distinguish rolling row-only mutations from board structural changes and reuse the rolling owner's published total for lease accounting without re-walking the entire topic and all mounted rows, keeping composite totals exact across eviction and restoration.
- **Regression test:** Extend `internal/wsdashboard/testdata/board-virtualize.test.cjs` with a tracked history owner and 80 mounted rows performing row eviction and restoration; assert traversal counters avoid full-topic and per-row recounts while composite residency totals stay exact.

#### 6. Local Minor follow-ups
- `internal/wsdashboard/assets/dashboard-board-virtual.js:35`: Remove the fixture-only global invalidation branch, pass the memo key in `internal/wsdashboard/testdata/board-scalar-residency.test.cjs:137`, and update stale epoch fixture wording.
- `internal/wsdashboard/testdata/panel-freeze.test.cjs:518`: Assert `reset` empties observations and a fresh boot observes replacement panels and flushes only the new deferred write.

#### Verification
Run from `agents-plugin-tool/` (using configured `ws/exec.locked` profiles for Go tests). Check the seven file sizes in Constraints with `wc -c` against (4510)=a.
1. `npm run --prefix frontend verify` (TypeScript typecheck + Node tests + `TestFrontendSourceContract|TestJSTestwaitRatchet`)
2. `python3 scripts/generate-package-assets.py --check`
3. `node --test internal/wsdashboard/testdata/board-virtualize.test.cjs internal/wsdashboard/testdata/board-stub.test.cjs internal/wsdashboard/testdata/board-scalar-residency.test.cjs internal/wsdashboard/testdata/panel-freeze.test.cjs internal/wsdashboard/testdata/loaf-hotfix.test.cjs internal/wsdashboard/frontend-viewport-first-switch.test.js`
4. `go test -count=1 -run 'TestGalleryFreezeContainmentCSS|TestBoardTopicSkipKeepsHeadsAndSheets|TestBoardAsksNeverSkippedOrContained|TestDashboardAssetSourceAssembly' ./internal/wsdashboard`
5. `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`
6. Targeted browser check (`-tags browser`, with `WS_PLAYWRIGHT_MODULE` + `node`, per `(3807)=a`):
   `go test -tags browser -count=1 -run '^(TestPanelFreezeContracts|TestPanelFreezeBrowser|TestBoardVirtualizeContracts|TestBoardStubContracts|TestFrontendViewportFirstSwitchContracts|TestBoardPanelFrameReuseBrowser)$' ./internal/wsdashboard`

### Result (b73ec7e6f2) - 2026-12-15

- R2 corrects the R1 coverage gaps for filtered admission and frame release. The anchor walk records excluded sections and boot registers them even with zero navigation targets. The virtualizer separates membership from changed-owner refresh and tracks pending mutations per section. The panel observer now recognizes document iframe insertion and removal in the affected host.
- Count writes process at most 16 keys. Outstanding leaf growth uses a separate ledger entry to avoid collisions with topic names. Unmeasured subtree bursts can pause optional expansion conservatively until measured. Direct rolling row exchanges reuse published history totals. Structural edits and unpublished history use a partitioned walk.
- Regression fixtures use keyed memo invalidation, exercise reset and replacement-panel boot, and share extracted VM helpers to avoid duplicate test registration and file-size warnings. No Sweep 16 or 18 changes, debt ceiling changes or wait baseline additions. T0 remains unchanged.
- The initial probes reproduced missed filtered leases, two writes of excess admission, 10,000 draft queries, full history recounts and missed frame invalidation. The repaired tests cover cold boot and remount, the 500-topic traversal bound, first-write gating across 49 updates, zero descriptions or draft queries on unchanged docked passes, 80-row eviction and restoration without a full topic walk, and refreezing after deferred reveal.
- All six Phase 1 commands passed on the integrated code. Frontend verify passed both typechecks, 4,147 tests and eight source and wait contracts. Package asset parity passed. The six Node files passed 135 tests. Go passed four dashboard tests, two wait and OS guards, and all six browser-tagged tests. The first browser launch missed Chromium under isolated HOME. Setting PLAYWRIGHT_BROWSERS_PATH to the absolute cache directory fixed the rerun. Panel scrollTop stayed 938 and offset stayed 223. Zero skips and zero warnings in the six checks. The prerequisite build emitted one existing size warning for remote-chat.mjs.
- `wc -c` returned 65,361 B for the virtualizer and 23,185 / 38,034 / 37,502 / 38,733 / 39,646 / 40,253 B for the other six assets in Constraints order. `git diff --check` passed. Independent `code-review-lite` and `code-review-performance:medium` both returned clean for `5cb541196a..b73ec7e6f2`.
- An extra standalone `frontend-perf-switch-scroll.test.js` probe had the same four failures with both original and repaired assets (missing virtualDescribeFlags, far-card expectation, missing wsReadPhase and tracker measure extraction). This fixture is outside the six checks. S17-11 remains Critical pending Home Main's targeted review and declared full suite before integration.
