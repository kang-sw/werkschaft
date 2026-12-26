---
title: "좁은 보드의 필터 목록에서 화살표 키를 누르면 초점이 이전 항목으로 돌아가는 문제"
related:
  261227-chore-browser-test-stale-expectations-batch-3: repairs the stale tests of the same shard
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed the red; its allow-list needs this stem until the repair lands
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e892b5aaa6fe88df
sage-review-completeness-reviewed: e892b5aaa6fe88df
promoted: 2026-12-27
completed: 2026-12-27
---

# Arrow keys in the board filter list: focus jumps back to the previous option

## Background

`TestBoardStateFilterBrowser` (`board_state_filter_browser_test.go:44`,
`testdata/board-state-filter-browser.cjs:314-319`) fails in every run, and the cause is measured
(`ai-docs/ref/261227-browser-red-diagnosis-shard2.md`, section "Settling runs", run 2, at
`f5ade41063`, verified against HEAD `fcbe5ecaed`). On a narrow board (400 px) the user opens the
filter list and presses an arrow key (`cards-toolbar.js:295-305`):

1. `selectFilter` (`cards-toolbar.js:349-360`) calls `countTopics()` (`:353`), which calls
   `fitToolbar(false)` (`cards-toolbar-swap.js:158`) -> `fitToolbarPhased(null, false)` before
   `:356` moves focus to the next option.
2. `fitToolbarPhased` remembers the still-focused old option (`var active = doc.activeElement;`
   at `cards-toolbar-swap.js:17`) and schedules a phased re-fit (`pendingRefit` at `:46-70`,
   which can also start a second `fitToolbarPhased` at `:65`). Then `selectFilter` moves focus
   to the newly selected option (`cards-toolbar.js:356`).
3. One frame later (about 15 ms) `measure()`'s `wsWritePhase` sees `narrow === wasNarrow` and
   `doc.activeElement !== active`, and unconditionally puts focus back on the old option
   (`cards-toolbar-swap.js:43`).

The selected option and the focused option now differ, and the next arrow key starts from the
focused one. Measured with real keys: one press seems to do nothing, and another press skips an
option. The delayed restore is the only path since `d6ec863d75` (2026-12-13,
`feat(frontend): share bounded per-document layout scheduler`, which removed immediate
scheduling fallbacks).

Paths are under `agents-plugin-tool/internal/wsdashboard/assets/` (tests under
`agents-plugin-tool/internal/wsdashboard/`).

## Decisions

- (8683) The re-fit restores the focus only when the fitting itself lost it, that is, when the
  active element is the body or is no longer connected or rendered. If the focus moved to
  another element in the meantime, the re-fit leaves it there. Settled by the lead as a
  technical item under the standing low-risk autonomy.
  Rejected: run the re-fit before `selectFilter` moves the focus, because every other control in
  the toolbar would need the same order.
- Compatibility tier: **T0** against `v0.56.2` (browser-local toolbar focus behavior and test
  coverage only; no MCP, HTTP, or persistent store changes).

## Constraints

- The reason for the restore stays covered: a control that moves between the toolbar and its
  overflow menu during the fitting keeps the focus.
- Do not change the test's focus assertion.
- Do not modify conversation scroll code (frozen by `(2038)=a`).
- Keep modified Wave 2 split classic assets within the `<= 30,720 B` LF-only ceiling
  (`cards-toolbar-swap.js` is `21,602 B`; `cards-toolbar.js` is `20,765 B`).
- New/modified test waits must be condition-based (`ai-docs/manuals/testing.md`); use headless
  Playwright only on the Home Mac.
- Expected compatibility tier: T0 (page behavior only).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 374e0ca082 (2026-12-24, commit): "refactor(wsdashboard): split cards-toolbar, cards-gallery, tracker-render, and tracker-view-helpers; expanded only cards-toolbar.js to [cards-toolbar.js, cards-toolbar-swap.js]." — bearing: constrains
- d6ec863d75 (2026-12-13, commit): "Install one scheduler across dashboard, companion, standalone whiteboard and topic frames; remove absent-scheduler fallbacks from pill, rail, stream-view, gallery navigation, toolbar." — bearing: constrains
- ca554d5bad (2026-12-01, commit): "fix(settings): restore focus after transfer remounts toolbar; dialog dismissal finds the replacement shortcut or stable header action before restoring focus." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/cards-toolbar-swap.js, optional toolbar/pager check targets, and testdata/board-state-filter-browser.cjs |
| scope.surface | internal | client-side board toolbar focus restoration and browser test only; no HTTP, MCP, or store changes |
| scope.new_public_symbol | no | internal JS helper/condition edit inside cards-toolbar-swap.js only |
| scope.new_type_contract | no | T0 browser UI focus behavior only |
| scope.test_surface | existing | board_state_filter_browser_test.go:44, testdata/board-state-filter-browser.cjs:314-319, TestBoardToolbarCollapseBrowser, TestBoardToolbarPlacementAndCounts, TestBoardJSONGoldenParity, TestCSSClassesDoNotCollideAcrossModules, TestScriptLineStartMetadata |
| complexity.reuse_points | confirmed | fitToolbarPhased and pendingRefit in assets/cards-toolbar-swap.js:6-77; selectFilter in assets/cards-toolbar.js:349-360 |
| complexity.side_effect_risk | low | narrowing focus restore in both same-mode (:43) and mode-switch (:42) branches to focus still in the filter or lost/disconnected/unrendered preserves overflow transfer while stopping focus theft |
| risk.correctness | low | root cause directly observed in two settling runs at f5ade41063 and verified in cards-toolbar-swap.js:17,43 |
| risk.fit | low | localized to cards-toolbar-swap.js (21,602 B <= 30,720 B); independent of batch-3 test chores |
| risk.test | low | TestBoardStateFilterBrowser already reproduces deterministically on every run, plus added real-keyboard ArrowDown test |
| risk.security_or_contract | low | T0; browser-local focus behavior only |

## Phases

### Phase 1: Do not take the focus back from another option

- Change the focus restore in `assets/cards-toolbar-swap.js:40-43` as in `(8683)`:
  - in the same-mode branch (`:43`), restore `active` only when focus was lost (`doc.activeElement`
    is `null`, `doc.body`, disconnected, or unrendered), never stealing focus that moved to
    another element;
  - in the mode-switch branch (`:40-42`, `narrow !== wasNarrow`), transfer focus to the trigger
    or inline radio only when focus is still inside the filter or was lost by the layout switch,
    not if focus moved outside the filter in the meantime;
  - cover the case where a second re-fit replaces a pending one (`pendingRefit` at `:46-70`,
    seen in both settling runs where two re-fits remember the element within 1.5 ms): the
    replacing re-fit must not restore a stale earlier `active` element after focus moved away.
- Check the other toolbar and pager code for the same pattern (remember `document.activeElement`,
  restore `.focus()` in a later frame — e.g. `dashboard-board-swap.js:139,335`,
  `dashboard-bg-exec-monitor.js:85-129`, `dashboard-daemon-confirm.js:190,237`,
  `dashboard-exec-hud-peek.js:236-313`, `dashboard-exec-hud-render.js:104-160`,
  `wswhiteboard/assets/card-find.js:447`, `wswhiteboard/assets/viewer.js:422,479`), and list
  what was checked in the Result. Fix a match in this ticket only if it lives in
  `cards-toolbar-swap.js`; record any other match in the Result for a separate follow-up ticket
  so this diff stays bounded.
- Verification (run from `agents-plugin-tool/`): `TestBoardStateFilterBrowser` headless
  (`go test -tags browser -run '^TestBoardStateFilterBrowser$' ./internal/wsdashboard`
  with `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set for explicit `--- PASS`, no
  silent skips) is green for all its keys, themes and widths. Add one case with real keys sent
  to the page (`page.keyboard.press`, not `locator.press` on the checked option) that waits
  condition-based for the phased re-fit to finish between two `ArrowDown` presses (confirmed
  red before the fix) and asserts focus moves two options. Run
  `go test -tags browser -run '^(TestBoardToolbarCollapseBrowser|TestBoardToolbarPlacementAndCounts)$' ./internal/wsdashboard`
  (overflow/toolbar coverage) and
  `WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -run '^(TestBoardJSONGoldenParity|TestCSSClassesDoNotCollideAcrossModules|TestScriptLineStartMetadata)$' ./internal/wsdashboard`.
  If the browser lane's allow-list (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`)
  has landed before close, remove `TestBoardStateFilterBrowser`'s entry (otherwise note that in
  the Result).

### Result (6bf8eeea5f) - 2026-12-27

- **What landed (`6bf8eeea5f`):**
  - `agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar-swap.js` (`22,819 B <= 30,720 B` LF ceiling): updated `fitToolbarPhased` per decision `(8683)` (**T0** against `v0.56.2`). Added nested helpers (`inStateFilter`, `nodeVisible`, `focusLost`, kept inside `fitToolbarPhased` because `session-swap-layout.test.cjs` extracts only `fitToolbar` and `fitToolbarPhased`). In `measure()`'s `wsReadPhase` (when `fits && ui`), captures `activeNow`, `activeRendered`, and `activeTargetRendered` via `getClientRects()`. In `wsWritePhase`: same-mode restore runs only when `activeTargetRendered && nodeVisible(active) && focusLost(cur, activeNow, activeRendered)` (never stealing focus that moved to another visible element); mode-switch transfer (`narrow !== wasNarrow`) focuses `ui.trigger` or the checked inline radio only when `inFilter && (inStateFilter(cur) || lost)` before `ui.close(false)` (never stealing focus moved outside the filter). Superseded/replaced re-fits keep per-call local `active` and exit on `seq !== toolbarFitSeq`; `pendingRefit` starts a fresh call capturing current `doc.activeElement`.
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-state-filter-browser.cjs`: added the real-keyboard `ArrowDown` case (`pressRealArrowAndWaitRefit`, using `page.keyboard.press` + condition-based `MutationObserver` on `data-toolbar-fit` and rAF quiet settle; no numeric timeout literals) at `400 px` with the filter popover open, asserting two `ArrowDown` presses advance focus across two options (`discussing` -> `waiting` -> `reviewing`). Existing focus assertions are unchanged. Per decision `(8706)` part (a), aligned stale Overview selectors (`~422-455`) from `section.topic` to the `.d-ov-card[data-ov-topic]` overlay (commits `6b161698de` and `6d6d7a932b`), preserving eligibility, roving `tabindex`, last-entry fallback, `ArrowUp`/`ArrowDown` traversal, filter focus retention, and `Enter`-to-exit checks.
  - `agents-plugin-tool/internal/wsdashboard/testdata/session-swap-layout.test.cjs`: added 4 VM unit tests covering same-mode non-steal, same-mode lost-focus restore and closed-popover non-restore, mode-switch transfer vs non-steal when focus moved outside the filter, and `pendingRefit` chaining after focus moves away (`32/32` passing).
- **Decisions recorded:**
  - `(8683)` (lead, technical): restore focus only when fitting itself lost it; compatibility tier **T0** against `v0.56.2`.
  - `(8706)` (lead, technical):
    - (a) Aligned stale Overview selectors in `board-state-filter-browser.cjs` to `.d-ov-card[data-ov-topic]` (`6b161698de`, `6d6d7a932b`).
    - (b) Left `dashboard-board-mount.js:145` and `board-state-filter-browser.cjs:185-187` untouched: whether saved conversations expose or hide `.board-files` is a user-visible product decision owned by a follow-up ticket. This ticket closes with `filterordinary` green and `filtersaved` red on that single assertion (`board-state-filter-browser.cjs:186`, `filtersaved-dark-800-all inherited actions`: expected `4`, actual `5` with `.board-files` visible). Because fixtures run sequentially in `board-state-filter-browser.cjs`, `filterhundred`, `filterlive`, the light theme, and trailing checks do not execute after `:186`, so `TestBoardStateFilterBrowser` remains red overall and `session-swap-layout.test.cjs` is the full green gate for the focus fix until the follow-up resolves the Files-action policy (plus a separate pre-existing `filterlive` dark label-count mismatch at `:233`/`:261` observed during throwaway probing).
  - Browser-lane allow-list (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`): still in `ready/` (not landed on `develop`); per `(8706)`, leave `TestBoardStateFilterBrowser`'s allow-list entry in place until the follow-up lands.
- **Other toolbar and pager code checked (no other deferred background-refit focus-theft bugs found):**
  - `wsdashboard/assets/dashboard-board-swap.js:139,335` (`prepareSwap`/`apply`): synchronous capture/restore in same tick; `railRefocus` (`dashboard-rail.js:394-418`) already guards `(!doc.activeElement || doc.activeElement === doc.body)` across `wsReadPhase`/`wsWritePhase`.
  - `wsdashboard/assets/dashboard-bg-exec-monitor.js:85-129` (`bgRenderListFull`, `bgRowsPatch`, `bgRowPlace`): synchronous DOM reorder and restore in same call.
  - `wsdashboard/assets/dashboard-daemon-confirm.js:190,237` (`dcPlace`): synchronous reparent and restore in same call.
  - `wsdashboard/assets/dashboard-exec-hud-peek.js:236-313` (`xhTabsFull`, `xhTabDrop`, `xhTabPut`, `xhTabsPatch`, `xhPeekRender`): synchronous DOM patch and restore in same call.
  - `wsdashboard/assets/dashboard-exec-hud-render.js:104-160` (`xhLayoutNow`): phased `wsReadPhase`/`wsWritePhase` already guards focus restore (`typeof xhPendingHeldFrom === 'undefined' || doc.activeElement === xhPendingHeldFrom || !doc.activeElement || doc.activeElement === doc.body`) and `:157` refocuses `held` only if hidden/disconnected.
  - `wsdashboard/assets/overview-refresh.js:290,488-492` (`computeRefreshPlan`/`applyRefreshPlan`): same-frame read->write; `focusedControl` restore guards `(!activeNow || activeNow === doc.body || activeNow === doc.documentElement)`.
  - `wsdashboard/assets/cards-sheet.js:74,348` and `cards-unit.js:256,467`: synchronous re-insert/fold/menu handlers (`cards-sheet.js:348` guards `(!a || a === doc.body)`).
  - `wswhiteboard/assets/card-find.js:447` and `viewer.js:422,479`: explicit find-bar/modal close lifecycle restore, not background layout re-fit.
  - Baseline-only follow-ups noted during review (pre-existing, not introduced or worsened here): `cards-toolbar.js:337` (click/Enter/Space on narrow popover during synchronous wide probe can hide trigger before `close(true)` focuses it) and `cards-toolbar-swap.js:17-18` (direct `fitToolbarPhased(prepare)` at boot/session swap superseding a running probe).
- **Verification:**
  - Red repro before fix (load `19.68 17.11 14.71`): `TestBoardStateFilterBrowser` failed at `board-state-filter-browser.cjs:351` (`real ArrowDown 1 keeps focus on waiting after phased re-fit`, got `'discussing'`, expected `'waiting'`, `7.78s`).
  - `wc -c agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar-swap.js`: `22,819 B` (`<= 30,720 B` PASS).
  - `node --test internal/wsdashboard/testdata/session-swap-layout.test.cjs`: PASS (`32/32`, `0` fail).
  - `node frontend/build.mjs --install`: PASS (`106` bundles, `354ms`).
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: PASS (exit 0).
  - `env -u GOTMPDIR go test -count=1 -v -run '^TestFrontendSourceContract$' ./internal/frontendcontract`: PASS (`6.65s`).
  - `env -u GOTMPDIR go test -count=1 -v -run '^TestJSTestwaitRatchet$' ./internal/frontendcontract`: 0 findings in touched files (`board-state-filter-browser.cjs`, `session-swap-layout.test.cjs`); suite fails only on pre-existing unrelated rows in `exec-hud-review.browser.cjs` (`401,671-673,742,743,790`) and `exec-hud.browser.cjs` (`315`) (owned by `impl/develop/js-testwait-ratchet-repair`).
  - `env -u GOTMPDIR WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -v -run '^(TestBoardJSONGoldenParity|TestCSSClassesDoNotCollideAcrossModules|TestScriptLineStartMetadata)$' ./internal/wsdashboard`: PASS (`0.15s`, `0.03s`, `0.52s`; `TestScriptLineStartMetadata` ran, not skipped, compact source map `353,874` bytes).
  - `env -u GOTMPDIR ... go test -tags browser -count=1 -v -run '^TestBoardToolbarPlacementAndCounts$' ./internal/wsdashboard`: PASS (`0.12s`, load `12.26 10.87 12.42`).
  - `env -u GOTMPDIR ... go test -tags browser -count=1 -v -run '^TestBoardToolbarCollapseBrowser$' ./internal/wsdashboard`: PASS (`99.47s`, load `12.26 10.87 12.42`).
  - `env -u GOTMPDIR ... go test -tags browser -count=1 -v -run '^TestBoardStateFilterBrowser$' ./internal/wsdashboard` (load `14.04 15.24 14.01`): `filterordinary` PASS (real-keyboard `ArrowDown`, 19-key narrow loop, all 11 filters, aligned Overview overlay + last-entry fallback); fails only at `board-state-filter-browser.cjs:186` (`filtersaved` Files-action gate, `5 !== 4`, accepted per `(8706)`).
- **Review:** Full 4-partition `:large` review (`code-review-correctness:large`, `code-review-fit:large`, `code-review-test:large`, `code-review-performance:large` on `claude.large`) over `5924aec594..6bf8eeea5f`: all 4 `clean` (0 Critical, 0 Important; 3 Minor fit, 2 Minor test noted; no escalation signals).

