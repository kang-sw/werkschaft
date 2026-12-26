---
title: "좁은 보드의 필터 목록에서 화살표 키를 누르면 초점이 이전 항목으로 돌아가는 문제"
related:
  261227-chore-browser-test-stale-expectations-batch-3: repairs the stale tests of the same shard
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed the red; its allow-list needs this stem until the repair lands
---

# Arrow keys in the board filter list: focus jumps back to the previous option

## Background

`TestBoardStateFilterBrowser` fails in every run, and the cause is measured
(`ai-docs/ref/261227-browser-red-diagnosis-shard2.md`, section "Settling runs", run 2, at
`f5ade41063`). On a narrow board (400 px) the user opens the filter list and presses an arrow
key:

1. `selectFilter` selects the next option and moves the focus to it.
2. The new filter changes the toolbar, so the toolbar is fitted again. The re-fit remembered the
   focused element before step 1 moved it (`cards-toolbar-swap.js:17`).
3. One frame later (about 15 ms) the re-fit puts the focus back on the old option
   (`cards-toolbar-swap.js:43`).

The selected option and the focused option now differ, and the next arrow key starts from the
focused one. Measured with real keys: one press seems to do nothing, and another press skips an
option. The delayed restore is the only path since `d6ec863d75` (2026-12-13).

Paths are under `agents-plugin-tool/internal/wsdashboard/assets/`.

## Decisions

- (8683) The re-fit restores the focus only when the fitting itself lost it, that is, when the
  active element is the body or is no longer connected or rendered. If the focus moved to
  another element in the meantime, the re-fit leaves it there. Settled by the lead as a
  technical item under the standing low-risk autonomy.
  Rejected: run the re-fit before `selectFilter` moves the focus, because every other control in
  the toolbar would need the same order.

## Constraints

- The reason for the restore stays covered: a control that moves between the toolbar and its
  overflow menu during the fitting keeps the focus.
- Do not change the test's focus assertion.
- Expected compatibility tier: T0 (page behavior only).

## Phases

### Phase 1: Do not take the focus back from another option

- Change the restore step as in (8683), also for the case that a second re-fit replaces a
  pending one (seen in both runs: two re-fits remember the element within 1.5 ms).
- Look for the same pattern (remember the focus, restore it in a later frame) in the other
  toolbar and pager code, and list what was checked.
- Verification: `TestBoardStateFilterBrowser` headless is green for all its keys, themes and
  widths. Add one case with real keys that are sent to the page and not to the checked option:
  two presses of ArrowDown move two options. The toolbar tests that cover the overflow menu,
  `TestBoardJSONGoldenParity`, `TestCSSClassesDoNotCollideAcrossModules` and
  `TestScriptLineStartMetadata` with `WS_REQUIRE_FRONTEND_BUILD=1` pass.
