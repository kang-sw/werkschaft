---
title: 좁은 뷰포트(601~901px) 대시보드 푸터 좌·우 요소 겹침 수정
blocked-by: [261226-feat-quota-footer-single-bar-meter]
related:
  261226-feat-quota-footer-single-bar-meter: hard landing prerequisite; rewrites the right-hand usage handle, fixes the stale label counts, and adds the measured #upbtn collapse hook this ticket extends
  261226-feat-unified-updates-popover-shell-and-harness-helper: added the labelled #upbtn that introduced the 901px collision and widened the 601px one
  261212-feat-desktop-status-camera: added the camera-only 884px container query and the window-camera fit scenario
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a0962f4d2d889ffa
sage-review-completeness-reviewed: a0962f4d2d889ffa
promoted: 2026-12-26
completed: 2026-12-27
---

# Fix Dashboard Footer Left/Right Overlap at Narrow Widths (601-901px)

## Background

In the 26px bottom status bar, the left action group (`#slot-bot-left`: Home,
Memo, Werkschaft settings, UI settings, Updates, camera, and a Desktop
trace-recording button while a capture runs) and the right group
(`#slot-bot-right`: usage handle, insights, locks and optional triggers) draw
over each other between 601px and 901px. Two browser tests are red on
`develop`, and both report overlap that a user can see.

### Cause

- The left grid track is `minmax(max-content, auto)`
  (`assets/dashboard-ide-shell.css`, `.shell-bottom`), so the left group never
  shrinks below its labels.
- The right group has a floor as well. `rail.js` `botWatch` can only collapse
  the usage handle to its 24px mini trigger (`.bu`). The other controls keep
  their width.
- Labels turn icon-only at two places only:
  - `@media (max-width: 600px)` in `dashboard-ide-shell.css`, for every bar;
  - `@container shb (max-width: 884px)` (a 900px viewport) in
    `dashboard-ide-shell-handles.css`, only while the camera is visible.
- Between those limits and the real content width, both groups are at their
  floor and overlap.

### Reproduction evidence (Home Main, base `ee724f1a47`)

The failures are not caused by the quota-footer branch.

- `TestWindowCameraBrowser/fit` at `de/Win32/901` fails identically on base and
  on the quota-footer head. The left group ends at 658.66px and `usage-toggle`
  starts at 616.77px, about 41.9px of overlap. It passes with `#upbtn` hidden,
  so the unified Updates popover Phase 1 introduced this collision.
- `TestSettingsAndEmptyRootBrowser` stops earlier on base, at
  `testdata/settings-root.browser.cjs:61`, with `5 !== 4`: the expected label
  count was never updated for `#upbtn`. A second stale count sits at `:321`.
- With the counts fixed, as on the quota-footer branch (`74f4ab66cf`), that
  test fails at `en@601` with 141.5px of overlap. It still overlaps by 65px
  with `#upbtn` hidden, so part of the 601px collision predates `#upbtn`.
- A width probe also shows overlap at 640px and 700px (`en`, `de`, `fr`) and at
  601px and 640px (`ko`).

### Width budget (drafting measurement)

A headless probe rendered the real footer markup and CSS from this worktree
(`b4f526f14f`) on macOS. It reproduces the test figures above: 450.28px (`en`),
and 650.66px for `de` armed, which ends at 658.66px after the 8px bar padding.

Natural `#slot-bot-left` width in px, all labels shown:

| locale | without `#upbtn` | with `#upbtn` | + update count | + armed camera (`Ctrl+Shift+A`), no count |
|---|---:|---:|---:|---:|
| en | 373.81 | 450.28 | 472.95 | 556.44 |
| ko | 285.84 | 354.41 | 377.08 | 460.56 |
| de | 468.03 | 544.50 | 567.17 | 650.66 |
| fr | 458.38 | 554.41 | 577.08 | 660.56 |
| es | 396.16 | 513.00 | 535.67 | 619.16 |
| it | 438.03 | 548.94 | 571.61 | 655.09 |
| ja | 317.48 | 413.98 | 436.66 | 520.14 |
| pt-BR | 474.23 | 574.70 | 597.38 | 680.86 |
| ru | 436.23 | 536.45 | 559.13 | 642.61 |
| zh-Hans, zh-Hant | 318.25 | 370.75 | 393.42 | 476.91 |

In the test fixtures the right group's floor is 276.23px (24px mini trigger plus
252.23px of insights, locks and gaps). The bar also spends 16px on padding and
16px on its two column gaps. Zero overlap with no clipped control needs:

```text
viewport width >= left width + 276.23 + 32
```

Boxes start to intersect 16px below that limit. Inside that band
`#slot-bot-right` (`overflow: hidden`) already clips its own controls.
The formula predicts every reproduced failure. It also predicts failures that
the `fit` loop never reaches, because it aborts at `de`: at 901px armed, `fr`
needs 968.8px and `es` needs 927.4px.

The fixture floor is lower than a live bar's. The optional `#ephemeral-trigger`
and `#holders-trigger` measure 58.2px and 57.7px with a two-digit count. With
gaps they add about 128px, and neither test covers them. The Desktop
`#trace-rec` button (`dashboard-frontend-dump.js`) also joins the left group
while a trace records; the table above does not include it.

Smallest viewport at which all left labels fit, camera absent, `#upbtn` shown,
no count, usage handle at its 24px floor (derived from the table):

| locale | fixture bar | + both optional triggers |
|---|---:|---:|
| ko | 663 | 791 |
| zh-Hans, zh-Hant | 679 | 807 |
| ja | 723 | 851 |
| en | 759 | 887 |
| es | 822 | 950 |
| ru | 845 | 973 |
| de | 853 | 981 |
| it | 858 | 986 |
| fr | 863 | 991 |
| pt-BR | 883 | 1011 |

"Fit" here means the usage handle is already reduced to its mini icon. The
settled order collapses labels earlier, once the compact handle no longer fits
beside them. The lead reports a four-provider compact handle of 359.00px at
1100px (`en`, OpenRouter balance text hidden), inside the 365.48px that
`0d26007f5d` measured there. Labels plus that handle then need about 998px in
`ko`, 1094px in `en` and 1218px in `pt-BR` (derived), and less with fewer
providers.

## Decisions

- `(9280)=D` (Owner, `(7746)=a`, `(7739)=a`, `(7747)=a`, 2026-12-26) Measured
  collapse in which the quota meters outlast the button labels. The footer
  gives way in this order, and recovers in reverse:
  1. Full meters: 56px bar, window tag, non-quota text.
  2. Compact meters: 36px bar and window tag; non-quota text such as the
     OpenRouter balance is hidden.
  3. All left button labels collapse to icons together, on actual collision.
  4. `%`-only handle: provider mark, window tag and current percentage, no bar.
  5. Mini icon (`.bu`).

  Stages are cumulative. From stage 3 on, the handle never returns to full
  meters while labels are collapsed, even if the freed room would hold them.

  Collapsed buttons keep their accessible names and tooltips (`aria-label`,
  `title`).
  - Rejected: a fixed icon-only limit (1100px or 1024px), which drops labels
    that still fit in short locales. Rejected: dropping labels only after the
    mini icon, which hides the meters first. Rejected: dropping labels one group
    at a time, which adds states and moves buttons repeatedly.
- Split of work (confirmed): `261226-feat-quota-footer-single-bar-meter` owns
  stages 1, 2, 4 and 5, and a measured collapse hook that covers `#upbtn` only.
  This ticket stays blocked by it and extends that same hook to every left
  label at stage 3. It adds no second measurement mechanism. The prerequisite
  turns `TestIdeShellPhase2Browser` green itself. Its ticket text does not yet
  record stage 4 or the hook (pending
  `261226-feat-quota-footer-single-bar-meter`); read its landed Result first.
  If the hook or stage 4 is missing there, stop and report; do not build either
  one here.
- `(9281)` [technical, confirmed] The trigger is a `ResizeObserver` state class
  in `rail.js`, reusing the prerequisite's hook.
  - It compares widths that do not depend on the current stage: natural left
    width, right-side siblings, compact handle, padding and gaps, plus a
    visible `#talert`, which from 1100px uses the symmetric grid and takes its
    width before the right cell.
  - Collapsed labels stay measurable, as `.bu` does for the usage handle.
  - Labels return only with about 16px to spare, so live right-side widths do
    not toggle them.
  - The 600px media rule stays as a hard floor and as the fallback without
    `ResizeObserver`. The measured class replaces the camera-only 884px rule.
  - The `#slot-bot-left .bot-btn` selector outranks the armed-camera,
    `.trace-rec[data-trace-phase]` and `.memo-count` width rules. Exclude the
    camera as the 884px rule does, and keep the other two readable.
  - Rejected: a `@container` query, which cannot compare two content widths.
- `(9286)` [technical, confirmed] Hide the armed-camera shortcut text
  (`.wcam-kbd`) when the icon-only bar still does not fit after stage 5. The
  `title` keeps the shortcut, as at 600px today. Icon-only with an armed Windows
  camera and both optional triggers needs about 680px; hiding the
  text saves about 82px, which leaves about 3px at 601px. The `width > 600`
  shortcut assertion changes for that case only. An active `#trace-rec` still
  would not fit there; report it, do not hide a control.
  - Rejected: leaving the overlap at 601px.
- supersedes 261226-feat-unified-updates-popover-shell-and-harness-helper
  (`(7701)`, collapse limit only): `#upbtn` keeps its desktop label, but
  collapses on measured collision instead of only at 600px and below.
- supersedes 3532acd313 (`(1703)=a` / `(1704)=a`, label visibility only): the
  settings labels stay visible while they fit, not at every width above 600px.
- supersedes 11c5ed142a: camera-less bars now collapse above 600px too, and the
  armed shortcut text no longer always stays at 601-900px (`(9286)`).
- supersedes 100d940ef8: labels are no longer guaranteed from 901px.
- supersedes 854b08b0e2 (`(9288)`, yield order only): labels now collapse before
  the handle goes below compact meters; the `minmax(max-content, ...)` track
  stays.
- `(9289)` [technical, confirmed] Exception to the `(9280)` stage order. From
  1100px with a visible `#talert`, the symmetric grid caps the right cell at half
  of what the alert leaves. When that cap, not the left group, squeezes the
  handle, the labels stay and the handle goes to `%`-only or mini.
  - Rejected: collapsing the labels first, which frees no room there.
- The overlap assertions stay as strict as they are. They report real, visible
  overlap.
- Compatibility tier: **T0** against `v0.56.2`. The change is frontend CSS and
  layout plus browser tests. No API, store, protocol or manifest changes.
- `(9282)` [technical, auto-confirmed] Badges in the icon-only layout. The
  `#upcnt` dot style (`.up-cnt`, `dashboard-ide-shell.css`) and the
  `.memo-count` auto width (`memo.css`) follow the same trigger as the labels.
  Both apply at 600px and below only today. In the camera-only layout at 800px,
  the memo badge runs 4.75px and the `#upcnt` count 6.59px past their 22px
  buttons, into the next button. As a dot, the update count stays in the
  accessible name; add it to the `title` too.
  - Rejected: leaving them at 600px, which keeps that spill.
- `(9283)` [technical, auto-confirmed] Test expectations that encode the old
  limits move to the measured `(9280)` trigger and stay exact on each side of
  it. Compute the expected state from independently measured widths, not from
  the state class. Inside the 16px return band the state depends on the resize
  direction, so test it in both directions. Both scripts read label visibility through `display` only;
  update that, because collapsed labels stay measurable. Stub
  `/api/locks/metrics`, because live load changes the locks capsule width.
  - `settings-root.browser.cjs:352` requires labels at every width above 600px.
  - `window-camera.browser.cjs:1195-1196` requires icon-only up to 900px and at
    least one visible label above it, including at 901px.
  - Rejected: dropping the label-visibility assertions, which would let labels
    vanish at any width unnoticed.
- `(9284)` [technical, auto-confirmed] The overlap matrix runs over all 11
  locales. `settings-root` covers `en`, `ko`, `de`, `fr`; `fit` covers `en`,
  `ko`, `de`, `fr`, `es`, `ja`. Neither includes `pt-BR`, the widest.
  - Rejected: keeping the current subsets, which miss the worst case.
- `(9285)` [technical, auto-confirmed] Add one case with `#ephemeral-trigger`
  and `#holders-trigger` visible. `(9286)` covers its narrow end.
  - Rejected: hiding a right-side control to make room.
- `(8506)=a` (Owner, 2026-12-26) When a quota bar shows both the pace hatch and a green burn strip, the stage 4 `%` number is green (the forecast wins), as `261226-feat-quota-footer-single-bar-meter` already does; keep it and its test.

## Constraints

- Leave the centred-alert grid query
  `@media (max-width: 600px), (min-width: 1100px)` unchanged; it is pinned in
  `ide_shell_test.go` (`TestIdeShellPhase2AssetsAndUnframedFallback`).
- Do not change the usage handle, its meter widths, or how stages 1, 2, 4 and 5
  look; the prerequisite ticket owns them. The shared hook may change only to
  widen stage 3 from `#upbtn` to all left labels, with its margin and alert
  inputs, to keep the handle compact while labels are collapsed, and to add the
  `(9286)` step.
- The Updates popover's own 600px placement limit (`NARROW_PX` in
  `frontend/src/updates-popover.ts`) is separate and stays.
- `css_collision_test.go:327` pins the literal
  `.shell-bottom .bot-btn.memo-count { width: auto; padding: 0 5px; }` rule to
  exactly one occurrence in `memo.css`. Update it with the rule.
- Update the CSS comments that describe the 600px and 900px limits, or that say
  the usage pill yields before the labels, when that behavior changes.
- JS and Playwright waits are condition-based only. Add no ratchet baseline
  rows. Never run an unfiltered `-tags browser` sweep.
- Use headless Playwright only on the Home Mac.
- Read every matching manual before editing:

  | paths | manual |
  |---|---|
  | `agents-plugin-wsflow/`, `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
  | `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
  | `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
  | `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |
  | `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/dashboard-style.md` |
  | `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go` | `ai-docs/manuals/frontend-authoring.md` |
  | `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/live-ui-workflow.md` |

## Prior Decisions

- 261226-feat-unified-updates-popover-shell-and-harness-helper (2026-12-26, Decisions): "desktop displays icon + `업데이트` label + count badge (hidden when 0); at `<=600px`, existing `.bot-btn` rules collapse it to icon-only." — bearing: contradiction-candidate (superseded above)
- 3532acd313 (2026-11-29, commit): "The #gear label is no longer hidden under data-can-control in the shell bottom bar" — bearing: constrains
- 11c5ed142a (2026-12-12, commit): "Rejected: widening the 600px media query globally (changes camera-hidden layout); editing right-side controls." — bearing: contradiction-candidate (superseded above)
- 100d940ef8 (2026-12-12, commit): "fit widths add 901 (first width above the rule, labels must remain)" — bearing: contradiction-candidate (superseded above)
- 854b08b0e2 (2026-11-29, commit): "minmax(max-content, ...) on the left bottom-bar track is what stops silent clipping" — bearing: contradiction-candidate (yield order superseded above; the track rule still constrains)
- af1e4fa57c (2026-11-29, commit): "Tried `max-width: 44vw` on .bot-center to bound the auto middle track; it regressed ide-shell-phase3" — bearing: constrains
- 1b52bb28d7 (2026-12-08, commit): "Decision: bar tiers use container queries on the bar itself (container-type:inline-size on .lk-bar) rather than JS width checks" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-ide-shell.css, dashboard-ide-shell-handles.css, memo.css, css_collision_test.go, settings-root, window-camera and ide-shell-phase2 browser scripts, rail.js, ide_shell_browser_test.go |
| scope.surface | internal | dashboard footer CSS and rail.js layout state only; no route, store or MCP symbol |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | TestSettingsAndEmptyRootBrowser settings_browser_test.go:17, TestWindowCameraBrowser window_camera_browser_test.go:31, TestIdeShellPhase2AssetsAndUnframedFallback ide_shell_test.go:78 |
| complexity.reuse_points | confirmed | container shb dashboard-ide-shell.css:97, icon-only rules :244-251 and dashboard-ide-shell-handles.css:279-287, botWatch rail.js:495 |
| complexity.side_effect_risk | moderate | the same bar hosts camera, trace, memo and update badges and the botWatch usage stages |
| risk.correctness | moderate | widths vary by 11 locales, camera state, counts, alert and optional triggers; the trigger must not depend on its own state |
| risk.fit | moderate | extends a measured hook that the unlanded prerequisite still has to add (pending 261226-feat-quota-footer-single-bar-meter) |
| risk.test | moderate | exact label expectations in two browser scripts change, and the prerequisite edits the same scripts |
| risk.security_or_contract | low | T0 frontend layout and tests; no API, store, protocol or manifest change |

## Phases

### Phase 1: Collapse left footer labels before the groups collide

Paths are relative to `agents-plugin-tool/internal/wsdashboard/`.

**Behavior**

- The left and right footer groups never overlap or clip in the covered widths
  and locales, with the camera absent, idle or armed. Two reported
  exceptions stay open: an active `#trace-rec` at the narrow end (`(9286)`), and
  a wide alert at 1100px with both optional triggers visible.
- When the labels and the compact quota handle no longer fit together, every
  left action shows its icon only and keeps `aria-label` and `title`. When they
  fit, labels show as today. At 600px and below the bar is always icon-only.
- Labels collapse before the handle reaches its `%`-only or mini stage, except
  under the alert cap in `(9289)`, where they stay. The handle does not return to
  full meters while labels are collapsed.
- A small live change in a right-side width does not toggle the labels.
- The memo count stays readable, and the update indicator stays visible with its
  number in the accessible name. Both stay inside their own buttons.
- Nothing is clipped, the bar does not scroll, and right-side controls stay
  reachable.

**Work**

- Measure the left and right widths again on the landed quota footer.
- Extend the prerequisite's collapse hook in `assets/rail.js` to all left
  labels per `(9281)`, then add the `(9286)` step.
- Apply the state class in `assets/dashboard-ide-shell.css`,
  `assets/dashboard-ide-shell-handles.css` (retiring the 884px rule) and
  `assets/memo.css`, with the `(9282)` badge styles.
- Extend the fake-`ResizeObserver` `botWatch` cases of
  `TestIdeShellPhase2BottomBarJS` (`ide_shell_browser_test.go`): stage order,
  both sides of the trigger, the 16px return margin, and a visible alert
  with and without the `(9289)` cap.
- Update `testdata/settings-root.browser.cjs` and
  `testdata/window-camera.browser.cjs` to the measured trigger.
- Re-derive the stage expectations in `testdata/ide-shell-phase2.browser.cjs`
  from its landed version. Collapsing all labels frees far more room than
  `#upbtn` alone, so cases that expected `.bu` may now stop at stage 3.
- Fix the `#upbtn` label counts in `settings-root.browser.cjs` (`:61`, `:321`,
  and the expected label lists) only if the prerequisite has not landed them.
- Assert zero overlap and no clipping at 601, 640, 700 and 901px in all 11
  locales, on both sides of the settled trigger, and at 1100px with a visible
  `#talert`.
- Run the `(9285)` case, with both optional triggers visible, without an alert.
  At 1100px with an alert wider than about 260px, the right group does not fit
  its capped cell even at the mini stage. Report that combination; do not fix it
  here.

**Verification** (commands run from `agents-plugin-tool/`)

- `go test -tags browser -run '^TestWindowCameraBrowser$/^fit$' ./internal/wsdashboard`
  passes, including `de/Win32/901`.
- `go test -tags browser -run '^TestSettingsAndEmptyRootBrowser$' ./internal/wsdashboard`
  passes, including `en@601`.
- The multi-locale, multi-width overlap assertion passes with zero overlap.
- `go test -run '^TestIdeShellPhase2AssetsAndUnframedFallback$' ./internal/wsdashboard`
  and `go test -tags browser -run '^(TestIdeShellPhase2BottomBarJS|TestIdeShellPhase2Browser)$' ./internal/wsdashboard`
  pass.
- `node frontend/build.mjs --install`, `npm run --prefix frontend verify`,
  `python3 scripts/generate-package-assets.py` and
  `go test ./internal/frontendcontract/...` pass.
- Headless captures of the bar in dark and light, on both sides of the settled
  trigger.

### Result (d883db026c) - 2026-12-27

Paths are relative to `agents-plugin-tool/internal/wsdashboard/`. Commits: `35bc70f47d`, `16d3a834ce`, `361f166389`, `cb34542e8c`, `b76e385a17`, `d883db026c` on `impl/develop/roman-clay-radio`, base `86d74e5a4d`.

**Landed**

- `assets/rail.js`: the prerequisite's stage `bu-upicon` is now `bu-icons` and folds every left label together. New last stage `bu-nokbd` hides the armed camera shortcut `(9286)`. `botPick` holds the 16px return margin `(9281)` and the alert-cap exception `(9289)`; the exception applies only while the labels leave the right cell some room.
- CSS: the 884px camera rule is retired. The update dot and the memo count follow the stage class `(9282)`. The 600px rule stays as the floor.
- `frontend/src/updates-popover.ts`: the `#upbtn` title names the update count `(9282)`.
- Tests: `testdata/bottom-bar-stages.browser.cjs` compares the watcher with trial layouts. The new `testdata/footer-fit.cjs` computes the expected state from measured widths. `settings-root` and `window-camera` `fit` cover all 11 locales `(9284)`, both optional triggers `(9285)` and alerts.

**Measured triggers** (macOS, usage handle of the fixture; smallest viewport that shows labels: no counts / counts / counts and both optional triggers)

| locale | px |
|---|---|
| en | 973 / 1014 / 1142 |
| ko | 867 / 908 / 1036 |
| de | 1070 / 1111 / 1238 |
| fr | 1091 / 1132 / 1260 |
| es | 1049 / 1090 / 1218 |
| it | 1076 / 1117 / 1245 |
| ja | 929 / 970 / 1098 |
| pt-BR | 1111 / 1152 / 1280 |
| ru | 1067 / 1108 / 1236 |
| zh-Hans, zh-Hant | 885 / 926 / 1054 |

**Verification** (macOS)

- On `d883db026c`: `TestWindowCameraBrowser/fit` (16.7s, 12 runs in four lanes), `TestIdeShellPhase2BottomBarJS`, `TestIdeShellPhase2Browser`, `TestIdeShellPhase2AssetsAndUnframedFallback`, the CSS and collision tests, `TestJSTestwaitRatchet` and `go vet -tags browser` pass.
- Before the review, with no change under `frontend/` since: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `generate-package-assets.py`, `go test ./internal/frontendcontract/...`, `TestUpdatesPopoverBrowser` and `TestDesktopUpdateBrowser` pass.
- Headless captures in dark and light on both sides of the trigger show no overlap. They were taken on Linux before `d883db026c`.

**Deviation**

- `TestSettingsAndEmptyRootBrowser` stays red at one assertion, `testdata/settings-root.browser.cjs:480` (line 474 before `d883db026c`): the composer stores a second newline in modifier-send mode. The same failure reproduces on base `86d74e5a4d` and is tracked in `261227-bug-composer-enter-double-newline-modifier-send`. The assertion stays strict. The footer matrix in that test passes in all 11 locales, including `en@601`. On `b76e385a17`, with that assertion temporarily replaced by a log, the rest of the test passed, including the denied-storage case.

**Review**

- Scope full. Round 1 on `86d74e5a4d..b76e385a17`: fit, test and performance clean; correctness found one Important, an endless fold and unfold beside an alert that leaves the right cell 0px. `d883db026c` fixes it, with a live case that fails without the fix.
- Round 2 on `b76e385a17..d883db026c`: correctness and test clean.

**Open**

- An active `#trace-rec` at the narrow end `(9286)`: it fits at 601px with both optional triggers, but at 560px it clips 13.7px, and 23.7px with an armed camera as well (Linux fonts).
- A wide alert at 1100px with both optional triggers `(9285)`: a 265px alert fits; 319px overlaps by 0.6px, 367px by 24.5px and 460px by 71.1px (Linux fonts).
- At 600px and below a visible alert overlaps the right controls, with identical positions on base. The tests leave out only the right-side place checks there.
- `261227-bug-window-resize-cancels-armed-capture`: the `fit` scenario holds back repeated `ready` messages (`testdata/window-camera.browser.cjs:1115-1121` and `:1135`) until that is fixed.
