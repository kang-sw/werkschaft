---
title: "배지 줄에 실행 작업 칩이 나타나지 않음(원인 확인부터)"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem until they are settled
---

# Exec chips do not appear in the badge strip

## Background

`TestExecHUDReviewBrowser` (`testdata/exec-hud-review.browser.cjs:199`) and
`TestExecHUDChangesBadgesBrowser` (`testdata/exec-hud-changes.browser.cjs:650`) fail on
both hosts: the chips for running jobs, or the chip for the rest of them, never appear.
If this is real, a user does not see running jobs in the badge strip.

It is not yet known whether the product or the fixture is wrong. From a read-only
diagnosis (`ai-docs/ref/261227-browser-red-diagnosis-shard0.md`, Part A):

- `assets/dashboard-exec-hud-render.js`: each new layout cancels the earlier pass, and
  the group is hidden when space is short.
- `assets/dashboard-exec-hud.css:156`: the group stays hidden until the first write pass.
- Hypothesis: repeated layouts starve the first write. Suspects are `1ef77e4405`,
  `9477ae02d3` and `526378120f`.

## Decisions

- (8630) One instrumented run decides first. `TestExecHUDReviewBrowser` runs alone and at
  the timeout dumps the class and visibility of `.xgroup`, the `clientWidth` of
  `.cbadges`, the number of `.xchip` and the answers of `/exec/jobs`.
  Rejected: a repair of the layout pass on the hypothesis alone.
- (8631) If the product is wrong, the first write pass must happen within a bounded number
  of layouts, and the tests keep their expectation. If the fixture is wrong, only the
  fixture changes and the Result says why the product is right.

## Constraints

- No polling and no fixed delay in the product; follow the frame scheduling rules of the
  frontend manual.

## Phases

### Phase 1: Find out why the chips are missing and repair that side

Verification:

- Both tests pass five times in a row on the fix, and the Result carries the dump from the
  base run.
- For a product fault: a test with repeated layouts right after the first job shows that
  the chips still appear. It fails without the fix.
- The other exec HUD browser tests pass.
