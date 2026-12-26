---
title: "배지 줄에 실행 작업 칩이 나타나지 않음(원인 확인부터)"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the lane that showed these reds; its allow-list needs this stem until they are settled
  261227-chore-browser-test-stale-expectations-and-fixtures: owns the separate missing-Config fixture gap on TestHUDExecBadgesBrowser
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: fa386a7238897600
sage-review-completeness-reviewed: fa386a7238897600
promoted: 2026-12-27
---

# Exec chips do not appear in the badge strip

## Background

`TestExecHUDReviewBrowser` (`agents-plugin-tool/internal/wsdashboard/exec_hud_browser_test.go:267-276`,
`testdata/exec-hud-review.browser.cjs:199` waiting for `.xchip[data-xid="exec_t2"]`) and
`TestExecHUDChangesBadgesBrowser`
(`agents-plugin-tool/internal/wsdashboard/exec_hud_changes_browser_test.go:326-336`,
`testdata/exec-hud-changes.browser.cjs:650-654` waiting for visible `.xgroup .xmore/.xagg`
and enumerating `.xgroup .xchip[data-xid]`) fail on both hosts: the chips for running
jobs, or the chip for the rest of them, never appear. If this is real, a user does not
see running jobs in the badge strip.

It is not yet known whether the product or the fixture is wrong. Verified against HEAD
`5cc18185d409` (all paths under `agents-plugin-tool/internal/wsdashboard/` unless noted;
initial diagnosis in `ai-docs/ref/261227-browser-red-diagnosis-shard0.md`, Part A):

- `assets/dashboard-exec-hud-render.js:5-11,61-64,102-104,169-172`: `xhLayoutNow`
  increments `xhLayoutGen` and stale-generation guards cancel earlier read/write/probe
  passes; `:85-100` reads `.cbadges` width, sets `narrow`/`hideGroup`, and hides the
  group when space is short; `:126-144` applies `xhGroup.hidden = hideGroup` and removes
  `.fresh` at `:144`.
- `assets/dashboard-exec-hud.js:184-192` creates `span.xgroup.fresh` with
  `xhGroup.hidden = true` (unmount increments `xhLayoutGen` at `:447-455`; `xhPageHidden()`
  / `xhDirtyHidden` early-return path at `dashboard-exec-hud.js:404-408` and
  `dashboard-exec-hud-render.js:473-477` was added by `1ef77e4405`), and
  `assets/dashboard-exec-hud.css:156` keeps `.xgroup.fresh { visibility: hidden; }`
  until the first write pass clears `.fresh`.
- Routes: the daemon serves `/s/<reply-id>/exec/jobs` (`exec_hud.go:185-190,251-260`)
  and `agents-plugin-tool/frontend/src/exec-hud-model.ts:252-254` calls `/s/<session>/exec/jobs`
  on legacy fallback (used by `hudBrowserSvc` in `TestExecHUDReviewBrowser`, distinct from
  the review fixture's control endpoint `/jobs` at `exec_hud_browser_test.go:320-337`) or
  `/s/<session>/exec/changes` (used by `changesBrowserSvc` in `TestExecHUDChangesBadgesBrowser`,
  which also seeds a running `exec_root` before opening the page and hides/shows the frame
  before `:650`).
- Candidate product causes: repeated layouts starving the first write, wrong `avail`
  setting `hideGroup` (`dashboard-exec-hud-render.js:85-101`), `xhPageHidden()` skipping
  layout without replay (`1ef77e4405`), or jobs never reaching the model. Suspect commits
  (all verified in git history): `1ef77e4405` (ResizeObserver coalescing), `9477ae02d3`
  (HUD tooltip phases and focus), and `526378120f` (pending chip focus across coalesced
  renders).
- Known-good baseline: `.done/261212-feat-exec-hud-incremental-updates.md:630-637` records
  `TestExecHUD.*` passing in full at `0bb437d1c6` with Playwright 1.65.2 (giving a bisect
  window `0bb437d1c6..a05b23ceec` if the dumps are inconclusive; the same Result notes
  `TestExecHUDChanges*Browser` hangs under Playwright 1.60.0, so runs require Playwright
  >= 1.65.2).

## Decisions

- (8630) Separate instrumented runs decide first for both `TestExecHUDReviewBrowser` and
  `TestExecHUDChangesBadgesBrowser` (classifying each test separately). At the timeout,
  dump: `.xgroup` class, visibility, and `hidden` attribute; `.cbadges` `clientWidth`;
  `.xchip` count; `xhPageHidden()` / `xhDirtyHidden`; counts of `xhLayoutNow` calls
  against completed write passes; and the answers of `/s/<session>/exec/jobs` (for
  `TestExecHUDReviewBrowser`, not its control `/jobs`) or `/s/<session>/exec/changes`
  (for `TestExecHUDChangesBadgesBrowser`).
  Rejected: repairing the layout pass on the hypothesis alone, or dumping only four fields
  in `TestExecHUDReviewBrowser` (hidden-page suppression from `1ef77e4405` looks identical
  to a starved first write on the original four fields, and `ChangesBadges` uses a
  different route and hide/show transition).
- (8631) Fix and regression test follow the exact cause that each dump proves:
  - If a dump proves a product fault, fix that proven cause (the bounded-layout rule
    requiring the first write pass within a bounded number of layouts applies when layout
    starvation is the proven cause), keep the browser tests' expectations, and add a
    regression test reproducing the proven cause (a repeated-layout test for starvation).
  - If a dump proves a fixture/test fault for either or both tests, change only that
    fixture/test, leave the product unchanged for it, and state in the Result why the
    product is right.
  Rejected: forcing a bounded-layout fix and repeated-layout test regardless of cause,
  which cannot fix or reproduce non-starvation product faults.
- Compatibility tier: **T0** against `v0.56.2` (internal browser UI render pass or test
  fixture fix only; no MCP, HTTP, or persistent store schema change).

## Constraints

- No polling and no fixed delay in the product; follow the frame scheduling rules of the
  frontend manual (`ai-docs/manuals/frontend-authoring.md`).
- Any temporary diagnostic instrumentation added to product assets (`dashboard-exec-hud*.js`)
  for the base-run dumps in `(8630)` (`xhPageHidden()`/`xhDirtyHidden`, `xhLayoutNow` vs
  completed write-pass counts) must be removed before the final diff.
- Keep `assets/dashboard-exec-hud.js` and `assets/dashboard-exec-hud-render.js` within
  the Wave 2 fragment ceiling (`<= 30,720 B`, LF-only; `2bcc3d7fdb`) and preserve Contract 2
  (exec chips remain the lowest-priority item in the badge strip, `261122-feat-ws-exec-job-hud`).
- New/modified waits in tests are condition-based (`ai-docs/manuals/testing.md`); use
  headless Playwright only on the Home Mac.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 2bcc3d7fdb (2026-12-24, commit): "Verbatim cuts, T0: concatenated dashboardScriptFiles bytes unchanged... All 10 outputs <=27,082 B, 0 CR." — bearing: constrains
- 261122-feat-ws-exec-job-hud (2026-11-22, Decisions): "Exec chips are the lowest-priority element of the strip (Contract 2)... subagent badge and Interrupt button always keep their space." — bearing: constrains
- 6690e15bd3 (2026-12-12, commit): "Fold refresh runs in xhVisible (xhRefold -> xhFoldKey)... badge is written by xhMoreDraw without measurement." — bearing: supports
- 1a1f210bc5 (2026-11-23, commit): "Pause list pinned in css_collision_test.go left verbatim; pseudo-element pause rules added as separate rules." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/dashboard-exec-hud-render.js, assets/dashboard-exec-hud.js, assets/dashboard-exec-hud.css, and/or testdata/exec-hud-review.browser.cjs, testdata/exec-hud-changes.browser.cjs, exec-hud-strip.test.js |
| scope.surface | internal | internal browser exec HUD layout/render pass or test fixtures only; no MCP, HTTP, or store contract change |
| scope.new_public_symbol | no | internal layout pass or fixture repair only |
| scope.new_type_contract | no | T0 internal UI/test change only |
| scope.test_surface | existing | exec_hud_browser_test.go:259-276, exec_hud_changes_browser_test.go:326-336, testdata/exec-hud-review.browser.cjs:199, testdata/exec-hud-changes.browser.cjs:650-654, exec_hud_model_browser_test.go:24-40 |
| complexity.reuse_points | confirmed | xhLayoutNow/xhLayoutGen dashboard-exec-hud-render.js:5-11,85-144; hudBrowserSvc exec_hud_browser_test.go:44-82; changesBrowserSvc exec_hud_changes_browser_test.go:95-123 |
| complexity.side_effect_risk | moderate | changing xhLayoutNow write scheduling touches ResizeObserver coalescing and pending chip focus pinned by 1ef77e4405/526378120f; low if fixture-only |
| risk.correctness | moderate | whether the fault is product layout starvation or fixture setup is unsettled until the instrumented run in (8630) |
| risk.fit | low | isolated to exec HUD render/fixtures; TestHUDExecBadgesBrowser missing-Config gap is cleanly separated in 261227-chore-browser-test-stale-expectations-and-fixtures |
| risk.test | low | existing browser tests and pure-Node exec-hud-*.test.js suites cover strip, fold, and focus paths |
| risk.security_or_contract | low | T0; browser DOM/CSS layout and test fixtures only; Contract 2 badge-strip priority preserved |

## Phases

### Phase 1: Find out why the chips are missing and repair that side

Verification:

- Run targeted `go test -tags browser -run '^(TestExecHUDReviewBrowser|TestExecHUDChangesBadgesBrowser)$' ./internal/wsdashboard`
  with Playwright >= 1.65.2 (`WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set so
  tests produce explicit `--- PASS` and cannot silently skip; Playwright 1.60.0 hangs
  `TestExecHUDChanges*Browser`). Both tests pass five times in a row on the fix, and the
  Result carries the base-run diagnostic dumps (all fields from `(8630)`) and per-test
  product-vs-fixture classification.
- For any test whose dump proves a product fault: add a regression test reproducing that
  proven cause (a repeated-layout test right after the first job when layout starvation is
  the cause) that fails without the fix and passes with it.
- Regression suite passes with Playwright >= 1.65.2 (explicit `--- PASS`, no silent skips):
  `go test -tags browser -run '^(TestExecHUDBrowser|TestExecHUDChangesScaleBrowser|TestExecHUDChangesOrderingBrowser|TestExecHUDModel.*Node)$' ./internal/wsdashboard`
  (note `TestHUDExecBadgesBrowser` has a separate Config fixture gap tracked in
  `261227-chore-browser-test-stale-expectations-and-fixtures`).
- Allow-list cleanup (`261226-feat-browser-playwright-sweep-lane-and-skip-visibility`
  decision `(9369)`): if the browser sweep lane allow-list has landed before this ticket
  closes, remove the entries for `TestExecHUDReviewBrowser` and
  `TestExecHUDChangesBadgesBrowser` from it (if the allow-list has not landed yet, note
  that in the Result).
