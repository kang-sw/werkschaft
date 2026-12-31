---
title: 화이트보드 인라인 업데이트 시 상·하단 플로팅 미결 배지 및 상단 툴바 토픽 개수 동기화 수정
related:
  261230-refactor-wb-realtime-scroll-stability: preserves reading-center scroll anchor and deferred fold/order behavior
  261216-feat-whiteboard-realtime-inplace-update-and-motion: extends realtime in-place board update post-commit sync
  261224-refactor-split-dashboard-virtual-and-companion-assets: targets split dashboard-board-virtual* hand-authored assets
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a27e4cb9281f5776
sage-review-completeness-reviewed: a27e4cb9281f5776
promoted: 2026-12-31
completed: 2026-12-31
---

# Fix Whiteboard Inline Update Open-Badge Sync (Floating Edge Pills and Toolbar Topic Counts)

## Background

During live dogfooding on `0.57.3-dev @ f1e9c4f835f2` (which includes the 2026-12-30 realtime whiteboard inline-update and scroll-stability merge `1f376b631585`), top and bottom "미결" (open/unanswered) badges on the main whiteboard did not reflect updated counts after inline board updates. A read-only source audit against both f1e9c4f835f2 and develop HEAD (c1051dba1c09, zero diff across the relevant files) identified two concrete client-side control-flow defects:

1. **Bug A — Offscreen virtualized topic fast-path skips floating TOP/BOTTOM "미결" pill refresh & redraw:**
   - The main whiteboard's floating top and bottom "미결" pills are `.oq-wrap.wb-oq-top` and `.oq-wrap.wb-oq-bot` (`agents-plugin-tool/internal/wswhiteboard/assets/pill-ui.js:34-99`, `js.pill.open` = `미결`). By definition, they count **offscreen** open asks (above/below the viewport) from live ask-item DOM nodes cached in `items` (`ASK_SELECTOR` selects policy cards, answer rows and non-assumed checklist rows at `pill.js:29-30`) (`pill.js:29-30`, `pill-ui.js:240-268`).
   - Offscreen topics are virtualized by `virtualCollapse` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js:293-325`), which retains live ask-bearing children (`.wb-asks`). When an inline `board_json_v1` delta updates an offscreen virtualized topic (adding or answering an ask, changing encoded held state in an ask branch, or closing/reopening the topic — changed non-header branches or closed state reject header-only optimization at `agents-plugin-tool/frontend/src/board-json/patch-morph.ts:77-94`), `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json-apply.js:273-290` takes the full `virtualStashUpdate(section, assembledSection)` fast path (`dashboard-board-virtual.js:461-498`).
   - Full `virtualStashUpdate` syncs server attributes (`virtualSyncAttrs:392-399`), removes all existing non-header live children (`:488`), clones incoming ask-bearing children back into the section (`:489`), and calls only the partial binder `vpBindSec(live)` (`:490`; `dashboard-board-virtual-state.js:24` calls `wbBindBoard` when available, falling back to `wbForm` only when that binder is absent). Immediately afterward, `dashboard-board-json-apply.js:290` executes `return` inside the per-topic handler without incrementing local `mutations`, `insertedTotal`, or `anyItemsChanged` (`:313-335`).
   - When a delta affects only virtualized offscreen topic(s) and `shellChanged`/`reconcileDirty`/`framePending` are false, the post-loop gates at `dashboard-board-json-apply.js:384-391` are bypassed completely: neither `window.wbForm()` (`:385`, which re-invokes `pill.js:22-24` -> `st.refresh()` to rescan the live DOM and rebind observers) nor `window.wbPill.update()` (`:391`) executes. In this delta path, newly added offscreen asks do not enter `items`, and replaced answered/closed ask nodes remain detached in `items` until another lifecycle path rescans (freezing displayed counts or miscounting still-open siblings on subsequent scroll redraws).
   - The adjacent cold-stub seed path at `dashboard-board-json-apply.js:295-305` can also update section metadata through `virtualStashUpdate(section, full, true)` before returning when hydration defers or fails. The same before/after presented-metadata comparison must survive this exit.
   - *(Boundary note: ordinary mounted/non-virtualized topic add/answer/hold updates DO set `anyItemsChanged` -> call `window.wbForm()` -> `pill.js:22-24` -> `st.refresh()` and rescan normally.)*

2. **Bug B — Inline topic patches omit top-toolbar "미결" topic-count recount:**
   - The top toolbar's "미결" badge (`.board-state-radio[data-filter=asks] .board-state-count`, popup `.board-state-option .board-state-count`, and responsive trigger `.board-state-count`; `cards-toolbar.js:243-277`, `cards-toolbar-swap.js:122-189`) counts deduplicated topics matching `section[data-open-asks=true]` across the board, gallery and conversation pages (plus other topic-state totals, registry cards and unloaded closed-topic remainder; `cards-toolbar-swap.js:130-157`). Held asks remain included in this topic membership (`internal/wswhiteboard/view.go:448-482`), whereas held items leave the floating open segment. Hold/unhold tests must assert each surface's correct value, which need not change together.
   - Existing-topic inline patches call `wbForm()`/`syncChips()`/`wbPill.update()` but never trigger toolbar recounting (`cards-unit.js:135-136` returns early from scoped `decorate(scope)` before reaching `countTopics()`). When an existing topic transitions `0 -> 1` or `1 -> 0` open asks (or changes filter-relevant state/closed attributes) via inline delta without a filter click or full layout refresh, the top toolbar topic counts remain stale.

## Decisions

- **(10852) Unified T0 client-side structural fix for Bug A + Bug B with Playwright regression coverage** *(settled autonomously under verified active rubber-stamp on whiteboard topic `wb-inline-open-badge-sync-261231`, `e12799`)*: Fix both the offscreen virtualized topic floating-pill invalidation gap (Bug A) and the inline top-toolbar topic-count recount omission (Bug B) together in one T0 client-side ticket, backed by headless Playwright browser regression tests verifying `.wb-oq-top`, `.wb-oq-bot`, and top-toolbar `.board-state-count` separately across mounted and far virtualized topics.
  - *Rejected:* Splitting Bug B into a separate follow-up ticket; running a standalone reproduction probe before ticketing while both control-flow defects are already confirmed in source.

- **(10853) Side-effect-safe count-only toolbar sync helper for inline patches** *(technical, settled under active rubber-stamp and `clone:pref.ticket-settlement-autonomy`)*: Extract and expose a dedicated count-only recount helper from `cards-toolbar-swap.js:122-189` (e.g., on `window.WsCards` alongside existing `countTopics`) that recomputes and updates all top-toolbar badge counts, attributes, and labels across inline `.board-state-radio`, popup `.board-state-option`, and the responsive trigger `.board-state-count` from the currently presented topic DOM — **without** re-applying topic/card hiding (`:136,152,159`), layout/popover/anchor settling (`fitToolbar`/`placeStatePop`/`anchor.settle` at `:192-195`), or starting a competing `beginUpdate`/`commitUpdate` filter scroll transaction (`:123,:197`). Invoke this count-only sync after committed inline board-json patches whenever any topic (mounted or virtualized) changes filter-relevant presented metadata (`data-open-asks`, `data-open-tickets`, state attributes/classes, `.closed`) or when topics are added/removed.
  - *Rejected:* Calling full `window.WsCards.countTopics()` or `decorate(null)` on every inline patch, because `countTopics()` re-applies card visibility filtering and runs its own scroll-anchor transaction, risking regressions against `261230-refactor-wb-realtime-scroll-stability` (deferred fold/order while reading).

- **(10854) Propagate virtualized offscreen stash mutations into post-commit pill refresh and badge reconciliation** *(technical, settled under active rubber-stamp and `clone:pref.ticket-settlement-autonomy`)*: Keep `virtualStashUpdate(...)`'s existing boolean return contract intact (`internal/wsdashboard/testdata/board-virtualize.test.cjs:521,525`), and record virtual fast-path mutation outcomes in `dashboard-board-json-apply.js:273-290` (comparing presented topic metadata before/after and distinguishing full stash from safe header-only stash). Whenever a virtualized topic takes the full `virtualStashUpdate` path (replacing/cloning live ask DOM at `dashboard-board-virtual.js:488-490`, or updating `.closed`/`data-open-asks`/`data-open-tickets`/state attributes), propagate dirty flags out of the per-topic handler so the post-loop reconciliation block (`dashboard-board-json-apply.js:384-395`) runs even on virtual-only deltas (`shellChanged === false`, zero mounted mutations):
  1. Refresh floating pills via `window.wbPill?.refresh?.()` (or equivalent full pill DOM rescan + observer rebind + topic bar/title sync + TOP/BOTTOM redraw at `pill-ui.js:509-546`) whenever live ask DOM nodes were replaced, added, removed, or changed open/held/settled/closed state.
  2. Reconcile chip/sent/update state (`applySent(true)`, `syncChips()`, `syncWbUpdateItems()`) when ask state changed so unsent drafts and chips stay accurate.
  3. Trigger the side-effect-safe toolbar count sync (per (10853)) whenever filter-relevant presented metadata changed on either mounted or virtualized topics.
  4. Preserve the efficiency of safe header-only virtual updates (`virtualStashUpdate(section, inc, true)`, where `patch-morph.ts:77-94` guarantees unchanged asks and unchanged `closed`): skip unnecessary full pill DOM rescans when asks are untouched, while still syncing toolbar counts if filter-relevant header state changed.
  - *Rejected:* Only replacing `wbPill.update()` with `wbPill.refresh()` at `dashboard-board-json-apply.js:391`, because the early `return` at `:290` leaves `mutations`/`anyItemsChanged` untouched so both `:384` and `:391` can be skipped completely on virtual-only deltas.

- **(10855) Compatibility Tier: T0 transparent** *(announced)*: All changes are confined to hand-authored classic client JS assets (`internal/wsdashboard/assets/`, `internal/wswhiteboard/assets/`) and Go/Node/Playwright tests; zero Go wire envelope, SSE protocol, Go template struct, MCP tool, config manifest, or durable store changes. No Compatibility Ledger row is required.

- **(10856) Preserve existing hold-all callback ownership** *(technical, auto-confirmed for the design reviewer's autonomous hold-all issue)*: Keep `onBulkHoldState` as the hold-all synchronization path instead of adding a duplicate `syncHoldAll()` call to the count-only helper. The pill rescan ends in `retitle()` -> `notifyBulkHold()` -> registered `syncHoldAll` (`pill-ui.js:3-7,545`; `cards-toolbar.js:3-8`). Header-only passes with unchanged asks keep their existing notification behavior.
  - Rejected: Duplicating hold-all synchronization inside every count-only recount; this repeats an existing notification on ask-changing passes without updating count semantics.

- **(10857) Reconcile sent/held state before one pill rescan** *(technical, auto-confirmed for the design reviewer's autonomous ordering issue)*: Apply `applySent(true)` before the required full pill DOM rescan; reuse the rescan supplied by `wbForm()` when it already runs instead of also calling `wbPill.refresh()` in the same committed pass (`pill.js:22-24`; `pill-ui.js:509-546`).
  - Rejected: Refreshing before final sent/held classes or running both full rescan paths; either creates an interim count pass or repeats DOM scans and observer rebinding.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)

- **Implementation Conventions (binding manuals):**
  - `agents-plugin-tool/` -> `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`
  - `agents-plugin-tool/internal/` -> `ai-docs/manuals/release-compatibility.md`
  - `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/` -> `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`
- **Authoring source ownership:** `dashboard-board-json-apply.js`, `dashboard-board-virtual.js`, `dashboard-board-virtual-state.js`, `cards-toolbar.js`, `cards-toolbar-swap.js`, `cards-unit.js`, `cards-mount.js` (`internal/wsdashboard/pages.go:72,78-79,560-561,567,570`) and `pill.js`, `pill-ui.js` (`internal/wswhiteboard/render_assets.go:88-92,407-413`) are **hand-authored classic JS assets**, not TypeScript build outputs. Edit the source JS files directly (not `assets/generated/*.mjs`), and run `node frontend/build.mjs --install` followed by a generated-output-only diff check against the pre-build baseline (exclude intended source/ticket edits) plus `python3 scripts/generate-package-assets.py --check` to keep generated artifacts clean.
- **Scroll stability & state preservation:** Must not break reading-center scroll anchoring, deferred fold/order presentation while reading (`261230-refactor-wb-realtime-scroll-stability`), unsent local answer drafts, hold states (`pill.js:43-58,354-364`), or `virtualStashUpdate`'s boolean return value (`board-virtualize.test.cjs:521,525`).
- **Standalone vs dashboard isolation:** Shared `pill.js`/`pill-ui.js` still serves standalone `.wrap` whiteboard pages without `#bcol` virtualization; keep any shared changes safe for both hosts.
- **Test wait & browser discipline:** Follow `rule.unified-test-wait-criteria` (condition-based waits only; no raw sleeps, timers, or new ratchet baselines) and `rule.no-windowed-electron-on-home-mac` (headless `chrome-headless-shell` only).

## Prior Decisions

- 261230-refactor-wb-realtime-scroll-stability (2026-12-30, commit 750e619174): "Reuse the existing board update transaction and protected edit retries." — bearing: constrains
- f5abccfb34 (2026-12-30, commit): "Passive visibility, scrolling, wheel and drag continue to honor overlap." — bearing: constrains
- 261227-bug-wb-topic-composer-order-on-virtual-rehydrate (2026-12-27, commit 37a6067c6c): "untouched full-section hydrate branch (dashboard-board-virtual-reconcile.js:123-132) could keep orphaned retained asks above appended content." — bearing: constrains
- e41f719630 (2026-12-24, commit): "dashboard-board-json-apply.js after" — bearing: supports
- 261224-refactor-split-dashboard-cards-tracker-rem-wave2 (2026-12-24, commit 374e0ca082): "All 4 allowlist.tsv rows (:36,185,186,237) remain in cards-toolbar.js Part 1 (L1..410), so allowlist.tsv is untouched." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names dashboard-board-json-apply.js, cards-toolbar-swap.js, cards-mount.js and regression tests. |
| scope.surface | cross-module | Dashboard patch orchestration calls shared whiteboard pill state through window.wbPill; dashboard-board-json-apply.js#L384-L391 and pill-ui.js#L509-L546. |
| scope.new_public_symbol | yes | Decision (10853) exposes a new count-only helper on window.WsCards; existing countTopics export is in cards-mount.js. This is a browser-local integration symbol under T0, not a daemon API. |
| scope.new_type_contract | no | Decisions (10854)-(10855) preserve virtualStashUpdate boolean returns and all wire, template, MCP, config and store contracts. |
| scope.test_surface | unknown | Existing VM and browser suites are named; Phase 1 permits either a new board_inline_badge_sync_browser_test.go driver or integration into existing board_json_live_browser_test.go. Final file placement is not specified. |
| complexity.reuse_points | confirmed | virtualStashUpdate and vpBindSec; existing countTopics aggregation; wbPill.refresh rescan and observer rebinding at pill-ui.js#L509-L546. |
| complexity.side_effect_risk | high | Full stash replaces live ask children at dashboard-board-virtual.js#L488-L490; existing countTopics changes visibility and opens a scroll transaction at cards-toolbar-swap.js#L122-L197. |
| risk.correctness | high | Phase 1 must preserve drafts, held asks, deferred folding and reading-center position while refreshing replaced ask identities. |
| risk.fit | moderate | Count aggregation and DOM label writes share countTopics with filter and layout effects; cards-toolbar-swap.js#L122-L197. |
| risk.test | high | Phase 1 requires real far-virtualized topics above and below the viewport, mounted transitions and popup/responsive count coverage; current proposed badge-sync test is not yet implemented. |
| risk.security_or_contract | moderate | T0 leaves protocol and stores unchanged, but Phase 1 must preserve the existing boolean helper contract and unsent local answer state; virtualStashUpdate and pill.js. |

## Phases

### Phase 1: Reconcile Virtualized Inline Badge Refresh, Side-Effect-Safe Toolbar Recount, and Browser Regression Coverage

#### Scope & Deliverables

1. **Bug A — Post-commit reconciliation for offscreen virtualized inline deltas (`internal/wsdashboard/assets/dashboard-board-json-apply.js`, `dashboard-board-virtual.js` if needed):**
   - Snapshot filter-relevant presented metadata on the target section before the `:273-290` virtual fast-path and before mounted `ctrl.patchTopic` (`:313`): `data-open-asks`, `data-open-tickets`, state attribute/class, and `.closed`.
   - Distinguish header-only virtual updates (`virtualStashUpdate(section, inc, true)`) from full virtual stash updates (`virtualStashUpdate(section, assembledSection)` that replace/clone live ask DOM at `dashboard-board-virtual.js:488-490`).
   - Propagate virtual full-stash / ask-DOM-replacement and metadata-change flags out of the `:273-290` branch instead of silently returning without flagging post-loop reconciliation. Include metadata changes in the adjacent `:295-305` cold-stub seed branch when `virtualHydrate(section, { immediate: true })` returns false.
   - In the post-loop reconciliation block (`:384-395`), ensure that on virtual-only deltas (even when `mutations === 0`, `shellChanged === false`, `reconcileDirty === false`, `framePending === false`):
     - Full virtual stash ask replacements/changes trigger `window.wbPill?.refresh?.()` (rescanning live DOM, rebinding observers, syncing topic bars/title, and redrawing both `.wb-oq-top` and `.wb-oq-bot`), alongside `applySent(true)`, `syncChips()`, and `syncWbUpdateItems()` as needed to keep drafts/chips coherent.
     - Apply `applySent(true)` before the single full pill rescan required for replaced ask nodes. If `wbForm()` already performs that rescan, do not also call `wbPill.refresh()` for the same committed pass. Assert the scan sees the final sent/held classes.
     - Safe header-only unchanged-ask virtual updates avoid redundant full pill DOM rescans while still running toolbar count sync if filter-relevant header state changed.
   - Keep `virtualStashUpdate`'s boolean return contract unchanged for existing tests.

2. **Bug B — Side-effect-safe top-toolbar count sync (`internal/wsdashboard/assets/cards-toolbar-swap.js`, `cards-mount.js`, `dashboard-board-json-apply.js`):**
   - Factor the badge counting and DOM label/span update logic out of `countTopics()` (`cards-toolbar-swap.js:122-189`) into a pure count-sync helper (e.g. `syncTopicCounts()` / `recountTopics()` exported on `WsCards`) that updates:
     - Inline filter radios (`.board-state-radio .board-state-count`, attributes, and aria/title labels),
     - Popup filter options (`.board-state-option .board-state-count`),
     - Responsive trigger (`.board-state-count` and label),
     strictly from the currently presented topic DOM — without calling visibility-hiding loops, `fitToolbar`/`placeStatePop`, `anchor.settle`, or `beginUpdate`/`commitUpdate`.
   - Preserve hold-all synchronization through the existing `onBulkHoldState` callback; the count-only helper adds no duplicate `syncHoldAll()` call. `retitle()` notifies it after a full pill rescan (`pill-ui.js:3-7,545`); unchanged-ask header-only passes need no extra notification. The existing direct helper has zero layout reads (`board-hold-all.test.cjs:426`). Skipping `fitToolbar` leaves its previous `toolbarFit.contentSig` until the existing resize/refit path; do not trigger layout from this inline count-only pass.
   - Keep existing `countTopics()` delegating its badge-update step to that shared helper so there is a single source of truth for count semantics.
   - Call the count-only helper in `dashboard-board-json-apply.js` after committed inline patches whenever any topic (mounted or virtualized) changed filter-relevant presented metadata (`data-open-asks`, `data-open-tickets`, state, `.closed`) or when topics were added/removed.

3. **Unit & Headless Browser Regression Coverage:**
   - **Classic JS unit/orchestration tests (`internal/wsdashboard/testdata/`):** Extend `board-virtualize.test.cjs` / `board-apply-resilience.test.cjs` / `board-scroll-update-boundary.test.cjs` (or add focused `.test.cjs` cases) asserting:
     - Virtual-only full stash update (with `shellChanged === false`, no mounted topic changes) invokes `wbPill.refresh()` and toolbar count-only sync without invoking full `countTopics()` filter/scroll-anchor side effects.
     - Safe header-only virtual update with unchanged asks does not needlessly call `wbPill.refresh()`, yet updates toolbar counts when header state changes.
     - Cold-stub header metadata changes still invoke toolbar count-only sync when hydration returns false; full-stash paths apply sent/held classes before exactly one pill rescan, including a path where `wbForm()` provides the scan.
     - Existing mounted topic `data-open-asks` `0 -> 1` and `1 -> 0` transitions trigger toolbar count-only sync.
   - **Headless Playwright browser regression tests (`internal/wsdashboard/`):** Add focused browser test coverage (new `board_inline_badge_sync_browser_test.go` + `testdata/board-inline-badge-sync.browser.cjs`, or cleanly integrated alongside `board_json_live_browser_test.go`) asserting `.oq-wrap.wb-oq-top .oq-seg.open .n`, `.oq-wrap.wb-oq-bot .oq-seg.open .n`, AND top-toolbar `.board-state-radio[data-filter=asks] .board-state-count` (plus popup/responsive counts) independently across:
     - Assert that the real pill refresh and count-only helper symbols exist and execute on their applicable paths, as well as checking the resulting DOM counts; optional chaining or VM stubs must not turn a missing integration into a passing regression.
     1. Far virtualized offscreen topic **above** viewport and **below** viewport receiving virtual-only `board_json_v1` deltas: new ask added, ask answered, ask held/unheld, topic closed/reopened — verifying both floating edge pills and top toolbar counts update immediately without scroll/click nudges.
     2. Mounted existing topic transitioning `0 -> 1` and `1 -> 0` open asks via keyed inline delta (no filter click, no full `decorate(null)` rebuild), verifying top toolbar count updates immediately while reading-center scroll position and deferred fold/order remain intact.
     3. Unsent local answer draft & hold state preserved across concurrent offscreen virtualized inline deltas.

#### Verification

- Run the following commands from `agents-plugin-tool/`; these are implementation acceptance checks, not results of ticket promotion.
- `node frontend/build.mjs --install`; compare only generated outputs against the pre-build baseline, excluding intended source and ticket edits (the same check described under Authoring source ownership).
- `python3 scripts/generate-package-assets.py --check`
- `npm run --prefix frontend verify` (typecheck, frontend unit tests, classic Node suites, and source/testwait contracts; `ai-docs/manuals/frontend-authoring.md:210-226`).
- Targeted Go and Playwright checks use `WS_PLAYWRIGHT_MODULE`, `PLAYWRIGHT_BROWSERS_PATH`, `WS_REQUIRE_FRONTEND_BUILD=1`, and canonicalized isolated `TMPDIR`/`HOME`; never XDG-isolate `internal/wsdashboard`.
  - `go test -count=1 ./internal/wswhiteboard -run '^(TestPillSegments|TestPillPendingCountIgnoresObserverDelivery|TestPillReadsFarItemsByTheirTopic|TestPillTitleDefersToTheDashboard)$'`
  - `go test -count=1 ./internal/wsdashboard -run '^TestBoardStateFilter'` (includes existing filter variants).
  - `go test -tags browser -count=1 ./internal/wsdashboard -run '^(TestBoardJSONLiveBrowser|TestBoardStateFilterBrowser|TestBoardHoldPillBrowser|TestBoardInlineBadgeSync)$'` (implement proposed `TestBoardInlineBadgeSync`, or use the exact existing test name where its cases are integrated; report zero unexpected skips).
  - `go test -count=1 ./internal/frontendcontract -run '^(TestFrontendSourceContract|TestJSTestwaitRatchet)'` (already covered by `frontend verify`; no duplicate run required).
  - `go test -count=1 ./internal/wstestutil -run '^TestWindowsTestStaticGuards$'`
  - `go test -count=1 ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'` (actual guard package: `internal/wsagent/harness_name_scan_test.go:614`).
- These client JS/UI changes do not require `-race`; add targeted race checks only if implementation touches Go concurrency or shared mutable state (`ai-docs/manuals/testing.md:712-715`).

### Result (4549d05631) - 2026-12-31

Inline JSON updates now compare the filter membership visible in the DOM across mounted patches, virtual stashes and deferred cold hydration. Full stashes that replace ask nodes reconcile sent marks before a single pill rescan. Mixed updates use the existing form rescan. The shared toolbar counter updates inline, popup and trigger badges without refiltering, refitting or starting another scroll transaction. Hold-all remains owned by the pill callback.

The new browser scenario reuses the private hold-pill stream and verifies 14 deltas across both virtual edges and a mounted topic, including draft, held and reading state. All 14 targeted browser-tagged Go tests and 316 focused Node tests passed without skips. Frontend verification passed, including nine contract tests. All six opt-in Chromium cases passed separately. The build reproduced 111 bundles unchanged with two existing size warnings. Package asset checks, four pill tests, nine dashboard checks, four wait and Windows guards, the harness-name guard and all six default/browser vet runs on Darwin, Linux and Windows passed.

The CSS collision guard still reports `.wb-stamp-body` in `dashboard-overview.css` and `page-sticky.css`. Both rules are present on base `1c34cde47c85`, and this change leaves CSS and that guard untouched. Reported separately to the lead.

T0 transparent. No wire, store or manifest changes and no ledger row.

All four independent large reviews of `1c34cde47c85..4549d05631c5` were clean. No repairs were needed.

--- END TICKET CONTENT ---
