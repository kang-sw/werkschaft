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
