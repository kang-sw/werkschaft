---
title: 화이트보드 가상화 오프스크린 집계·열린 질문 리스·패널 동결 수선 (스윕 17)
related:
  261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze: follow-up repair for Sweep 17 graded findings S17-01..S17-07
---

# Fix Whiteboard Virtualization Residency, Open-Ask Lease Sync, and Panel Freeze Regressions (Sweep 17)

## Background

Immediate Sweep 17 (`e5ed88f9be541f7d69a123ed712ccf52d27d6521..ac86229252aeb19f7db73c052786dbab0085ae8d`, graded findings artifact `7d4dbc61-01-findings.md`) passed the full test suite on `ac86229252ae` with zero Critical findings and seven Important findings (`S17-01`..`S17-07`), all scoped to FE Perf Track 2 (`261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze`, merged at `eb3046d0f499`). Two T2-local minor follow-ups (`dashboard-board-stub.js` / `dashboard-board-virtual.js` redundant fixture-only helper fallbacks and `panel-freeze.test.cjs` separated-root reachability) sit in the same files and are included in this repair pass.

Per the Immediate Sweep repair rule, clearly bounded review repairs that enforce already-settled contracts (`(3991)`, `(3993)`, `(3995)`, `frontend-authoring.md` §§4–5) are owned autonomously to clear the review-watermark slice.

## Decisions

Inherited settled contracts from `261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze` and standing workflow policy:

- **`(3991)` (Inactive/frozen CSS containment and scroll survival):** `content-visibility: auto` applies only to inactive/frozen panes (`.gal-page:not([data-active]) .gal-pane`, `.gal-global-page:not([data-active])`, `[data-wb-frozen]`), excluding `[data-max]`, `:focus-within` on `> .bc-body`, and `[data-wb-protected]`. Deferred terminal `fit` runs once on thaw. Overflow `.gal-pbody` `scrollTop` and reading position must survive a real skip/unskip cycle.
- **`(3993)` (Batched settle, deferred post-commit work, and immediate navigation):** `stubSettleSlice` / `stubSettle` / `stubFlush` / `stubFlushAsync` use a single outer `BoardScroll.beginUpdate` batch per slice; `virtualHydrate` carries `deferPost` and propagates `manual` and `immediate` flags through uncached stub hydration; residency accounting stays accurate within the bounded one-slice lag without undercounting retained or protected DOM.
- **`(3995)` (Projection-only freeze and live protection transitions):** Freeze gates DOM projection only (stream ingestion never pauses); dirty keys coalesce and flush once in `wsWritePhase` on thaw; focused or protection-leased panels never freeze and must react when protection is acquired or released.
- **`(3807)=a` (Fast-verification-first for frontend):** Run `npm run --prefix frontend verify`, targeted Node VM suites, targeted Go unit/CSS tests, and targeted `-tags browser -run` suites rather than unfiltered `-tags browser` sweeps.
- **Compatibility tier:** `T0 transparent`. Only embedded dashboard/whiteboard frontend assets and tests change; no MCP tool, `/mcp` hello, shared store shape, tracker event, or manifest surface changes.
- **Scope boundary:** Includes all 7 Sweep 17 Important findings (`S17-01`..`S17-07`) plus the 2 T2-local minor follow-ups (`dashboard-board-stub.js` / `dashboard-board-virtual.js` fixture fallback cleanup and `panel-freeze.test.cjs` separated-root chip reachability).
- **Rejected / Deferred:** Non-T2 Sweep 17 minor follow-ups (`internal/mcp/generated_path_memory.go:84`, `internal/wslock/anchor_unix.go:206`, `internal/wsmeta/generated_path_store_test.go:207`) are kept out of scope to preserve clean repair-diff isolation for Sweep 17 T2.

## Constraints

- **Required Implementation Convention manuals:** Read and obey before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md` (especially §4 bounded residency & bounded updates, §5 zero-work off-screen/detached cleanup, and `allowlist.tsv` `DebtCeiling` invariance)
  - `ai-docs/manuals/live-ui-workflow.md`
- **Layout & rendering invariants:** Preserve `dashboard-board.css` (`contain: layout style` without `paint`), `board_frame_bands_test.go`, and `ws:view` / `ws:wref` rendering.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`):** Zero new fixed sleeps (`setTimeout` / `waitForTimeout`), zero per-test timeout literals, and zero new `jstestwait-baseline.tsv` rows.
- **Static contract & debt guard:** Keep `internal/frontendcontract` `DebtCeiling` unchanged; do not add new allowlist debt rows.
- **Asset size discipline:** Keep edits concise on files near the 40 KiB soft limit (`cards-gallery.js` ~38.5 KiB, `dashboard-board.js` ~37.7 KiB, `terminal.js` ~39.6 KiB, `dashboard-gallery.css` ~40.3 KiB) so files currently under 40 KiB stay below 40 KiB.
- **Disjoint scope:** Do not modify Sweep 16 scenery/shader-pack files (`frontend/src/scenery/*`, `frontend/src/shader-pack/*`, `dashboard-scenery-manager.js`).
- **Host-neutral test execution:** Run Go tests via configured `ws/exec.locked` profiles (never hardcode machine hostnames in tracked files or tests).

## Phases

### Phase 1: Repair Sweep 17 findings S17-01..S17-07 and T2-local follow-ups

Fix all seven Important findings (`S17-01`..`S17-07`) and the two T2-local minor follow-ups against the graded Sweep 17 artifact `7d4dbc61-01-findings.md`, without regressing 500-topic switch traversal bounds or T2 freeze performance.

#### 1. `S17-01` — Accurate retained and protected DOM residency counts
- **Defect:** In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` (`virtualCollapse` around lines 432–435, `virtualBatchCollapseSteps` around lines 810–813, `virtualSyncLeases` around lines 138–153), collapsed topics approximate retained DOM as `s.children.length + 1` (ignoring nested `.tophead` subtrees from `internal/wswhiteboard/assets/page.tmpl:45`), and cold exempt/protected topics enter lightweight sync with missing cached counts defaulting to `0` (deleting them from `surfaceItems["board"]` and zeroing `protectedTotals().nodes` in `internal/wswhiteboard/assets/residency-ledger.js:108-125,283-299,762-775`). This allows `canAutoExpand("board")` to stay `true` past `connectedNodes`.
- **Required behavior:** Cache complete retained counts (matching `countDomNodes` recursive semantics) on topic creation and structural mutations (including `.tophead` / `.wb-asks` updates) and seed protected/exempt topic counts before lightweight sync without rescanning every topic body on every reconcile pass.
- **Regression test:** Extend the 500-topic fixture in `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs` with nested `.tophead` descendants (e.g., `button > span`) and a docked off-screen topic (`t50`). Verify exact retained collapsed counts, non-zero exact protected counts for `t50`, `canAutoExpand("board") === false` when `connectedNodes` is exceeded, AND bounded `countDomNodes` traversal calls (`countCalls` bounded near `nearSet.size`).

#### 2. `S17-02` — Open-ask lease transitions on collapsed topics
- **Defect:** In `dashboard-board-virtual.js` (`virtualStashUpdate` around lines 511–531 and `virtualBatchCollapseSteps` around lines 810–822), stashing an update that adds or removes `.wb-asks` / `data-open-asks` on an already-collapsed off-screen topic updates DOM/cache without refreshing retained counts or calling `virtualSyncLeases`. Because `open-ask` is not in `virtualIsItemExempt`, subsequent reconcile passes also skip already-collapsed topics, leaving live asks unprotected or stale `open-ask` leases stuck.
- **Required behavior:** Refresh the topic's cached retained counts and synchronize its `boardLedger` leases (`open-ask` acquisition and release) and `surfaceItemNodes` on stash changes while the topic remains collapsed.
- **Regression test:** In `board-virtualize.test.cjs` (e.g., 20 topics, 3 near, off-screen collapsed `t15`), stash a new ask into collapsed `t15` and reconcile -> assert `virtualHasAskItem` is `true`, `hasLease("topic:t15", "open-ask") === true`, and retained/protected counts include it; then stash ask removal while `t15` stays collapsed -> assert `hasLease("topic:t15", "open-ask") === false` and counts update accurately.

#### 3. `S17-03` — Release detached panels and handle live moves cleanly
- **Defect:** In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-panel-freeze.js` (lines 85, 215–225, 268), `mo.observe(box, ...)` observes attributes only (making the `childList` branch unreachable), `hosts` retains strong references to removed panes/pages, and detachment sites (`cards-gallery.js:137-149` `sweepGallery`, `cards-gallery-global.js:374-389` `unmountGlobalEntry`, `cards-mount.js:322-325` `unmount`) remove non-intersecting panes without notifying `WsPanelFreeze`. Unrelated page mutations skip disconnected hosts, accumulating retained DOM, observers, and deferred callbacks.
- **Required behavior:** Track scoped insertions/removals and/or explicitly release detached panes/pages at gallery sweep, global unmount, and session unmount/reset so detached hosts are dropped from `hosts`, `IntersectionObserver`, and deferred callback maps without requiring a visibility transition. Verify connectivity after DOM moves and ensure live moved content still receives pending deferred state.
- **Regression test:** In `agents-plugin-tool/internal/wsdashboard/testdata/panel-freeze.test.cjs`, report a pane out-of-view, queue a deferred write, detach the pane without visibility change, and flush an unrelated page mutation -> assert observed host count drops and the removed pane is no longer observed; also cover repeated removals without visibility changes and live DOM moves preserving pending state.

#### 4. `S17-04` — Update frozen/protected state on dynamic protection transitions
- **Defect:** In `dashboard-panel-freeze.js` (lines 85, 147–152, 263–277), `frozenRec` returns cached `rec.frozen` without re-evaluating protection, and `mo` watches only `ATTRS`, missing dynamic protection acquisition (e.g., deferred terminal open in `cards-mount.js:61-69,115-129,399-442` -> `terminal.js:352-389` inserting `.tm-host`/`.xterm`, or grafting `.wb-asks` in `dashboard-board.js:601-609`) and protection release (removing the last ask in a docked graft). Frozen panes stay CSS-skipped under `dashboard-gallery.css:163-167` with deferred `term-fit`, or un-protected off-screen panes stay active.
- **Required behavior:** Invalidate the specific host whenever protection is acquired or released (via explicit notification from protection-mutating paths and/or scoped observation), recompute `keepAwake` / `leased` rather than returning stale `rec.frozen`, toggle `data-wb-protected` and `data-wb-frozen`, and flush deferred writes once on thaw.
- **Regression test:** In `panel-freeze.test.cjs`, test both directions without any new focus or intersection event: (a) inserting `.xterm` / `.tm-host` into an already-frozen off-screen pane clears `frozen`, sets `data-wb-protected`, and flushes deferred `term-fit` once; (b) removing the last open ask from a protected off-screen docked pane clears `data-wb-protected` and transitions it to `frozen`.

#### 5. `S17-05` — Eliminate quadratic page-to-host containment checks and redundant `data-cv-off` writes
- **Defect:** `cards-convo.js:85-101` (`cvPaint`, triggered from `cards-toolbar.js:814` on board settlement) rewrites `data-cv-off` on every inactive tab even when unchanged, and `dashboard-panel-freeze.js:271-273` walks all `hosts` calling `t.contains(host)` for every mutated page record (`O(P * H)` — measured 10,400 `contains` calls for 100 page records and 104 hosts).
- **Required behavior:** Guard `data-cv-off` mutations in `cards-convo.js` against same-value writes, and index/associate each page container (`.conv-page-panel`, `.gal-page`, etc.) directly with only its own hosts in `dashboard-panel-freeze.js` so page mutations dirty only that page's hosts without scanning unrelated hosts.
- **Regression test:** In `panel-freeze.test.cjs` (and `cards-convo` unit coverage if separate), verify zero mutation/freeze work on unchanged `cvPaint` / board settlement and local bounded work (no `O(P * H)` containment scan) across ~100 pages and 100+ hosts on tab switch.

#### 6. `S17-06` — Forward `immediate` flag through uncached `virtualHydrate` handoff
- **Defect:** `dashboard-board-virtual.js:627` forwards only `{ manual: !!(o && o.manual) }` to `boardStubWant`, dropping `immediate: !!(o && o.immediate)`. Non-manual callers (`anchorSelect` in `dashboard-board-anchor.js:272`, `boardReadingRestore`, `virtualHydrateForTarget`) therefore fail to populate `st.wantImmediate` (`dashboard-board-stub.js:95-105,182`) and fall back to paced mounting. `board-stub.test.cjs:1466` bypassed this by calling `boardStubWant` directly.
- **Required behavior:** Forward `immediate: !!(o && o.immediate)` from `virtualHydrate` to `boardStubWant` on cache miss.
- **Regression test:** Update `agents-plugin-tool/internal/wsdashboard/testdata/board-stub.test.cjs` around line 1466 to drive the uncached navigation scenario through the production entry point `virtualHydrate(t6, { immediate: true })` and assert `t6` lands in `immediateMounted` (not `pacedMounted`).

#### 7. `S17-07` — Real-Chromium reading-position and scroll-offset regression
- **Defect:** `panel-freeze.test.cjs:385-408` exercises scroll preservation only with a synthetic fake DOM (`_top`), leaving real Chromium `content-visibility: auto` skip/thaw behavior unverified — including the timing hazard where `cards-gallery.js:468` (`slide`) removes `data-active` synchronously before `dashboard-panel-freeze.js:189` (`readPass`) reads `body.scrollTop`.
- **Required behavior:** Add a focused Playwright browser regression (e.g., `TestPanelFreezeBrowser` + `internal/wsdashboard/testdata/panel-freeze.browser.cjs`, wired under `//go:build browser` in `internal/wsdashboard/panel_freeze_client_test.go` or a sibling `*_browser_test.go`) that renders a scrollable overflow `.gal-pbody` pane, scrolls to a mid-pane reference item, switches away via real gallery controls until the pane is genuinely skipped/frozen (`data-wb-frozen` / inactive `content-visibility: auto`), then switches back and asserts after thaw that both `scrollTop` and the visible reference item's relative `getBoundingClientRect().top` against `.gal-pbody` survive intact. If real Chromium exposes a pre-`readPass` `scrollTop` reset on `data-active` removal, fix the save/restore sequencing in `cards-gallery.js` / `dashboard-panel-freeze.js` so real Chromium passes cleanly. Use condition-based waits only (no fixed sleeps).

#### 8. T2-local minor follow-ups
- Remove redundant fixture-only fallbacks in `dashboard-board-stub.js:365-375` (`typeof stubHydrateMount === "function"`) and `dashboard-board-virtual.js:485` (`typeof virtualDescribeFlags === "function"`), loading the real helper in `agents-plugin-tool/internal/wsdashboard/testdata/loaf-hotfix.test.cjs:23-35` (and any affected viewport fixture tests).
- Update `agents-plugin-tool/internal/wsdashboard/testdata/panel-freeze.test.cjs:432` (`writerHarness`) to separate `#r-entries` and `#bgal` roots and demonstrate a reachable chip matching production `dashboard-wbupdate-cards.js` DOM lookup before asserting per-ID deferred refresh.

#### Verification
Run from `agents-plugin-tool/` (using configured `ws/exec.locked` profiles for Go tests):
1. `npm run --prefix frontend verify` (TypeScript typecheck + Node tests + `TestFrontendSourceContract|TestJSTestwaitRatchet`)
2. `python3 scripts/generate-package-assets.py --check`
3. `node --test internal/wsdashboard/testdata/board-virtualize.test.cjs internal/wsdashboard/testdata/board-stub.test.cjs internal/wsdashboard/testdata/panel-freeze.test.cjs internal/wsdashboard/testdata/loaf-hotfix.test.cjs`
4. `go test -count=1 -run 'TestGalleryFreezeContainmentCSS|TestBoardTopicSkipKeepsHeadsAndSheets|TestBoardAsksNeverSkippedOrContained|TestDashboardAssetSourceAssembly' ./internal/wsdashboard`
5. Targeted opt-in browser check (`-tags browser`, with `WS_PLAYWRIGHT_MODULE` + `node`, per `(3807)=a`):
   `go test -tags browser -count=1 -run '^(TestPanelFreezeContracts|TestPanelFreezeBrowser|TestBoardVirtualizeContracts|TestBoardStubContracts|TestBoardPanelFrameReuseBrowser)$' ./internal/wsdashboard`
