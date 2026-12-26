---
title: "만료된 실행 작업의 알림에 '출력 보기' 버튼이 계속 보이는 문제"
related:
  261227-bug-lan-viewer-requests-local-only-routes: repaired the LAN part of the same browser test and found this
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list entry for TestExecCompletionRowBrowser points here until this lands
---

# The notice of an expired exec job keeps its View output button

## Background

Clicking the notice of a finished exec job opens it in the popover `#d-conv-pop` since
`0d778f3225` (`dashboard-audit-rows-sync.js:492`, `dashboard-audit-rows-pop.js:110-130`). The
popover shows the output, and View output still opens the live tail (`#bgpop`). The code that marks a
job as expired still looks for the old inline form, `details.exec-notice[open]` and its `toggle`
event (`dashboard-bg-exec-monitor.js:621`, `dashboard-bg-exec-monitor-state.js:287`). The popover
never sets `[open]`, so for a job whose output has been removed (found by code reading, not
measured in a browser):

1. Opening its notice still shows an active View output button instead of the "expired" line
   (`.exec-row-expired`). A job that expires while the popover is open does not update it either.
2. Clicking View output closes the popover (`dashboard-icapsule-pop.js:174-182`) and marks only the
   hidden transcript row (`dashboard-bg-exec-monitor-state.js:274`, `:565`). The user sees nothing
   happen until the notice is clicked again.

`TestExecCompletionRowBrowser` is red at `testdata/exec-completion-row.browser.cjs:102`: its
localhost part (`:101-161`) still expects the inline expansion.

## Decisions

- (8725) The expired state follows the popover. Opening an exec notice in `#d-conv-pop` checks the
  retention state of its job, and a change of that state updates the transcript row and an open
  popover of the same job. The two `details.exec-notice[open]` / `toggle` checks go away if nothing
  else opens an exec notice inline.
  Rejected: opening the notice inline again, because the popover is the intended form since
  `0d778f3225`.
- (8726) View output on an expired job keeps the popover open and shows the expired line in it.
- (8727) The localhost part of the browser test checks the popover instead of the inline expansion
  and keeps every behavior it checks today; it gains the two expired cases above, each red before
  the change.

## Constraints

- Tier T0: page script only, no route or stored shape changes.
- Do not modify conversation scroll code (frozen by `(2038)=a`).
- New or modified test waits are condition-based, with no per-call timeouts and no new baseline
  rows (`ai-docs/manuals/testing.md`).

## Phases

### Phase 1: Show the expired state where the notice opens

- First reproduce both cases in an isolated headless fixture. If one does not reproduce, say so in
  the Result and leave its code alone.
- Apply `(8725)` and `(8726)`, then `(8727)`.
- Verification: `TestExecCompletionRowBrowser` headless passes and does not skip; the exec chip
  tests `TestExecHUDBrowser`, `TestExecHUDReviewBrowser` and `TestExecHUDChangesScaleBrowser` pass;
  `TestJSTestwaitRatchet`, `TestCSSClassesDoNotCollideAcrossModules` and
  `TestScriptLineStartMetadata` pass on the final head. If the lane's allow-list has landed, remove
  the entry.
