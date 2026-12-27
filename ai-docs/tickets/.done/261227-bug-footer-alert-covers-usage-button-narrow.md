---
title: "좁은 화면(600px 이하)에서 푸터 알림이 사용량 버튼과 잠금 표시를 가리는 문제"
blocked-by: [261226-bug-footer-left-right-overlap-narrow-breakpoints]
related:
  261226-bug-footer-left-right-overlap-narrow-breakpoints: hard landing prerequisite (ready; work in progress on impl/develop/roman-clay-radio; fixes the left and right groups via .bu-icons and pins the alert grid unchanged)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: eea122ff4440a2d2
sage-review-completeness-reviewed: eea122ff4440a2d2
promoted: 2026-12-27
completed: 2026-12-27
---

# The footer alert covers the usage button at 600 px and below

## Background

This ticket covers two live user-visible accessibility defects on the footer
plan-usage button (`.usage-toggle`) and one layout hardening fix for the
currently dormant footer alert slot (`#talert`) at 600 px and below. **Only the
usage button's accessible name (`aria-label`) and the `.usage-wtag` contrast
are visible to users today** — no production JS/TS currently fills `#talert`
(only CSS, template markup, and browser tests populate it):

- **Live defect (user-visible) — usage button accessible name:**
  `.usage-toggle` has a static hardcoded English `aria-label="Plan usage"` that
  hides the usage levels from screen readers.
- **Live defect (user-visible) — 9 px window tag contrast:** `.usage-wtag`
  ("5h" / "wk") fails WCAG AA `4.5:1` in the light theme (`4.46:1` rest,
  `3.96:1` hover).
- **Dormant `#talert` narrow-width collision (hardening, not currently user-visible):**
  Whenever `#talert` is shown at a window width of 600 px and below, the
  symmetric alert grid squeezes `.bot-right`
  (`overflow: hidden; justify-content: flex-end`,
  `dashboard-ide-shell.css:176-186`) below its content width, clipping
  `.usage-toggle` and colliding with `#locks-trigger` so the button can be
  neither read nor clicked.

Measured with headless Chromium at `86d74e5a4d`, identical in `en` and `pt-BR`,
in CSS pixels from the left:

| Width | Left group ends | Alert | Right cell | Usage button | Locks capsule |
|---|---|---|---|---|---|
| 600 | 145.5 | 185.28-449.28 | 489.08-592 | 344.52-368.52 | 374.52-592 |
| 560 | 145.5 | 194.09-440.48 | 489.08-552 | 304.52-328.52 | 334.52-552 |

Verified code facts (paths under `agents-plugin-tool/internal/wsdashboard/`
unless noted, checked at develop `54418a0ed8` and prerequisite branch
`impl/develop/roman-clay-radio` `361f166389`):

- **Alert grid cause:** `assets/dashboard-ide-shell.css:141-149` shares
  `@media (max-width: 600px), (min-width: 1100px)` for the symmetric alert grid
  (`grid-template-columns: minmax(max-content, 1fr) minmax(0, auto) minmax(0, 1fr)`
  and `.bot-usage-room { grid-column: 3 / 4; inset-inline-start: 0; }`, pinned
  literally at `ide_shell_test.go:85`). At `<= 600px`, the `auto` middle track
  claims up to `44vw` and squeezes the right `1fr` cell below the width of
  `.usage-toggle` (24 px `.bu`) + `#locks-trigger` (217.5 px at 560–600 px),
  clipping `.usage-toggle` out of the left edge of `.bot-right`. Meanwhile the
  base grid (`dashboard-ide-shell.css:99`) is already
  `minmax(max-content, auto) minmax(0, 1fr) minmax(0, auto)`, which gives the
  right cell its content width and gives the middle track the remaining room.
- **`botWatch` interaction:** On `impl/develop/roman-clay-radio`, `assets/rail.js`
  `botWatch` detects the symmetric grid via
  `getComputedStyle(room).gridColumnStart === "3"` (`phasedFit`) and passes
  `symmetric` to `botRoom`, whose non-symmetric branch (`rail.js:524`) ignores
  `#talert`, and `bind()` (`rail.js:680-703`) observes the bar, room, and left/right
  cell parts but not `#talert`. When `<= 600px` leaves the symmetric grid,
  `.bot-usage-room` stays on columns `2/4` so showing or hiding `#talert` may
  not resize any currently observed element when `.d-ins-entry` is absent; and
  measuring `#talert`'s truncated `1fr` box would make the stage depend on
  itself and flap (violating `b0bb7f9ae4`). Instead, per `(8579)`, `botWatch`
  also observes `#talert` (so show/hide triggers a pass even at fixed width
  without `.d-ins-entry`) and always compacts `.usage-toggle` to `.bu` (24 px)
  at `<= 600px` whenever `#talert` is visible, preventing alert starvation and
  keeping `TestIdeShellPhase2Browser`'s 360 px `.bu` alert case
  (`testdata/ide-shell-phase2.browser.cjs:574`) green. At 390 px and 360 px,
  `#locks-trigger` shrinks via `@container shb`
  (`assets/dashboard-locks-timeline.css:106-107`, dropping `mem` at `<= 540px`
  and `.lk-tele` at `<= 440px`), leaving space for `#talert` beside `.bu`
  (24 px) and the icon-only left group (~137.5 px).
- **`#talert` text & ellipsis:** `#talert` currently has **no production JS/TS
  producer**, no `title`, and no click/hover target — only CSS
  (`dashboard-ide-shell.css:266-286`), template (`dashboard.tmpl:178,244`), and
  tests set `textContent` and `hidden`. Today the full alert text exists only in
  `#talert`'s `textContent`. Also `.shell-bottom .talert` currently uses
  `display: inline-flex` with `text-overflow: ellipsis`, where Chromium does
  not paint an ellipsis on a bare text node without a block/inline-block text
  box.
- **Usage button accessible name:** The footer usage button and footer `#talert`
  are on `assets/dashboard.tmpl:178` (line `244` is the unframed `tcen` header
  template; `rfoot` has a third static button). All carry static hardcoded
  English `aria-label="Plan usage" title="Plan usage"` and
  `<span class="usage-empty">Plan usage</span>`. `assets/usage-icons.js`
  `drawFooter` (`:312-399`) rebuilds button children but never updates the
  button's own `aria-label`, hiding the usage levels from screen readers.
- **9 px tag contrast (verified):** `.usage-wtag` (`assets/usage.css:68`) uses
  `color: var(--wb-muted-fg)`. Against the shell button surface (light
  `#e7e7e2` / dark `#111216` mixed with 4% rest or 10% hover `--wb-fg`, tokens
  at `wswhiteboard/assets/page.css:19-23,75-78,107-110` and
  `dashboard-ide-shell.css:7,22,27`), `--wb-muted-fg` measures **4.46:1** light
  rest and **3.96:1** light hover (both `< 4.5:1`), and 7.08:1 / 6.09:1 dark.

## Decisions

- `(8574)` [technical, auto-confirmed] At `<= 600px`, keep the right cell at
  the width of its content and let `#talert` take the remaining middle track
  with CSS ellipsis truncation, over keeping the alert symmetrically centered:
  - Split `@media (max-width: 600px), (min-width: 1100px)` in
    `dashboard-ide-shell.css:141-149` to `@media (min-width: 1100px)` only (and
    update the literal pin in `ide_shell_test.go:85`), so `<= 600px` uses the
    base `minmax(max-content, auto) minmax(0, 1fr) minmax(0, auto)` grid while
    `> 600px` is completely unchanged.
  - Scope the `.shell-bottom .talert` ellipsis display change (block/inline-block
    text layout rather than bare text inside `inline-flex`) strictly inside
    `@media (max-width: 600px)` so `> 600px` rendering is literally unchanged,
    while leaving `#talert.textContent` intact in the DOM (no JS producer or
    click target exists today, so full text remains in DOM `textContent`).
  - Update `assets/rail.js` `botWatch` per `(8579)` (stage-independent rule so
    the handle cannot flap per `b0bb7f9ae4`, keeping
    `ide-shell-phase2.browser.cjs:574` green).
  - Rejected: keeping the symmetric `1fr auto 1fr` grid at `<= 600px` — a
    clipped/unreachable usage button is worse than an alert sitting slightly
    off-center.
- `(8575)` [technical, auto-confirmed] Set the usage button's `aria-label` in
  `assets/usage-icons.js` `drawFooter` to state the localized base label plus
  each shown provider and its shown levels (e.g., `<Plan usage>: <provider> 5h <N>% / wk <M>%`
  or non-quota balance using existing localized keys, and stale/unavailable/empty
  fallback when no levels are shown), updating all 11 locale tables in
  `agents-plugin-tool/internal/wsi18n/tables/` and localizing the initial static
  button labels in `assets/dashboard.tmpl` (`:178`, `:244`, and `rfoot`).
  - Rejected: adding a second hidden `aria-live` region — usage levels refresh
    periodically and must not announce themselves unprompted.
- `(8576)` [technical, auto-confirmed, refined from code] Raise `.usage-wtag`
  (`assets/usage.css:68`) contrast using
  `color-mix(in srgb, var(--wb-muted-fg) 80%, var(--wb-fg))` — the exact
  existing-token mix already used on `assets/usage.css:97` for
  `.usage-pct.none, .usage-stale .usage-pct` — over enlarging the 9 px tag or
  using bare `--wb-fg`. Verified WCAG contrast ratios: **5.54:1** light rest,
  **4.93:1** light hover, **8.22:1** dark rest, **7.07:1** dark hover (all
  `>= 4.5:1`), keeping subtle visual hierarchy against primary `--wb-fg` text
  with zero raw colors (`dashboard-style.md`).
  - Rejected: enlarging the 9 px tag (alters button width and footer fit);
    bare `--wb-fg` (12.61:1 light rest flattens tag-vs-value hierarchy when the
    existing 80/20 token mix already clears 4.5:1 on hover).
- `(8578)` [policy, confirmed] `supersedes af1e4fa57c (<= 600px symmetric alert grid only)`:
  `af1e4fa57c` kept the symmetric `1fr auto 1fr` alert grid at `<= 600px` only
  so `TestIdeShellPhase2Browser`'s 360 px alert case would compact via `.bu`,
  while leaving `.bot-right` clipped at `<= 600px` (and collapsed to 0 px at
  360 px with a long alert). Switching `<= 600px` to the base grid under
  `(8574)` + `(8579)` keeps `.usage-toggle` unclipped while keeping
  `TestIdeShellPhase2Browser`'s 360 px alert case (`testdata/ide-shell-phase2.browser.cjs:574`)
  green. `af1e4fa57c`'s `44vw` cap and `601–1099px` rules stay in force.
  - Rejected: keeping `af1e4fa57c`'s symmetric grid at `<= 600px` — the
    symmetric grid itself is the cause of the right-cell clipping.
- `(8579)` [technical, confirmed] At `<= 600px` (`off === true`) with a visible
  `#talert`, always compact `.usage-toggle` to `.bu` (24 px) in `assets/rail.js`
  `botWatch`, observe `#talert` in `botWatch`'s `bind()` (`rail.js:680-703`) so
  showing or hiding `#talert` at a fixed width triggers a pass even when
  `.d-ins-entry` is absent, and update `testdata/bottom-bar-stages.browser.cjs:228`
  (`"icon-only viewport, alert"`) expectations accordingly. This rule is
  stage-independent (cannot flap per `b0bb7f9ae4`), keeps
  `TestIdeShellPhase2Browser`'s 360 px `.bu` alert case (`:574`) green, and
  matches the measured 560/600 px bar.
  - Rejected: reserving a fixed pixel width for `#talert` or measuring
    `#talert`'s live `1fr` box — measuring the truncated `1fr` box makes the
    stage depend on itself and reintroduces flapping (`b0bb7f9ae4`).
- `(8580)` [policy, confirmed] Keep all three fixes in a single Phase 1
  blocked by `261226-bug-footer-left-right-overlap-narrow-breakpoints` (which
  is in its final run and landing shortly), reframing the `#talert` layout work
  as hardening of a dormant slot that no production code fills today and stating
  plainly that only the `aria-label` and `.usage-wtag` contrast fixes are
  visible to users now.
  - Rejected: splitting the two live accessibility fixes (`aria-label` +
    contrast) into a separate unblocked ticket or phase — saves nothing given
    `261226`'s imminent landing.
- Compatibility tier: **T0** against `v0.56.2`. Frontend CSS, template, JS, and
  i18n keys only; no API, store, MCP, or manifest change.

## Constraints

- Lands after `261226-bug-footer-left-right-overlap-narrow-breakpoints`
  (`blocked-by:`); its `.bu-icons` label stages and overflow rules stay as they
  are.
- Above 600 px nothing changes (including `@media (min-width: 1100px)`
  symmetric alert centering and `601–1099px` layout).
- `(2839)=a` stays: at `<= 600px` with `#talert` visible, `.d-ins-entry`
  remains hidden and `#locks-trigger` keeps its label
  (`dashboard-ide-shell.css:262`).
- `(8506)=a` stays: green-forecast percentage color precedence (`usage-icons.js:284-294`,
  `usage.css:95-97`) and forecast marks (`meterNode`) are untouched.
- Dashboard styling follows `ai-docs/manuals/dashboard-style.md`: tokens only,
  no new raw colors.
- All 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` get
  any new i18n keys (`wsi18n/keys_test.go` enforces full parity and placeholder
  matching). Keep English fallback text `"Plan usage"` compatible with
  `usage.test.js:563`.
- Known narrow-width limit with optional right-side triggers: `#ephemeral-trigger`
  and `#holders-trigger` add ~128 px combined (measured in
  `261226-bug-footer-left-right-overlap-narrow-breakpoints`), which together
  with the 145.5 px left group and 217.5 px locks capsule requires ~553 px
  before `#talert` receives any width just above the 540 px capsule step; record
  this as a known limit and cover the standard footer + one optional-trigger
  check without hiding any right-side control.
- Update the literal media-query assertion in `ide_shell_test.go:85`
  (`TestIdeShellPhase2AssetsAndUnframedFallback`) from
  `@media (max-width: 600px), (min-width: 1100px) {` to
  `@media (min-width: 1100px) {`.
- Waits in tests are condition-based (`ai-docs/manuals/testing.md`); use
  headless Playwright only on the Home Mac.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-07, Decisions): "(2839)=a — At <=600px with #talert visible, #locks-trigger keeps its full label and .d-ins-entry (Insights) is hidden" — bearing: constrains
- 261226-feat-quota-footer-single-bar-meter (2026-12-26, commit c855f101ad): "DOM contract: .usage-harness > .usage-mark (+ .usage-group-label) + .usage-meter[data-kind=five_hour|seven_day][title][aria-label](.usage-stale) > .usage-wtag + .qm ..." — bearing: constrains
- b0bb7f9ae4 (2026-12-26, commit): "The stage is a pure function of the natural handle and natural left cell, rebuilt from measured sizes plus what the current classes give back, so it cannot flap." — bearing: constrains
- af1e4fa57c (2026-11-29, commit): "Tried max-width: 44vw on .bot-center to bound the auto middle track; it regressed ide-shell-phase3 ... The symmetric talert grid is kept at <=600px only because TestIdeShellPhase2Browser requires the 360px bar to compact via .bu" — bearing: contradiction-candidate (explicitly superseded for <=600px symmetric alert grid only by (8578); 44vw cap and 601-1099px rules still constrain)
- 35bc70f47d (2026-12-26, commit): "(8506)=a: green forecast wins the percentage colour; no code change" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/dashboard-ide-shell.css, assets/rail.js, assets/usage.css, assets/usage-icons.js, assets/dashboard.tmpl, wsi18n/tables/*.json (11), ide_shell_test.go, usage.test.js, browser tests |
| scope.surface | cross-module | internal/wsdashboard assets/templates/tests plus internal/wsi18n locale tables |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | T0; CSS/markup/accessible-name/i18n keys only |
| scope.test_surface | existing | ide_shell_test.go:78-131, ide_shell_browser_test.go:17, testdata/bottom-bar-stages.browser.cjs:200-228, testdata/ide-shell-phase2.browser.cjs:238-324,494-591, testdata/settings-root.browser.cjs:326-362, usage.test.js:318,563, wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | base 3-track grid dashboard-ide-shell.css:99, 80/20 token mix usage.css:97, footerWindowTitle/localizedEntryName usage-icons.js:198-240, levelContrast helper testdata/ide-shell-phase2.browser.cjs:238-324, botWatch assets/rail.js |
| complexity.side_effect_risk | moderate | changes <=600px alert grid and botWatch alert handling alongside 261226-bug-footer-left-right-overlap-narrow-breakpoints and updates all 11 i18n tables |
| risk.correctness | moderate | must prevent right-cell clipping and alert starvation across 360-600px widths and locales while keeping >=601px and >=1100px symmetric centering intact |
| risk.fit | moderate | builds directly on unlanded prerequisite 261226-bug-footer-left-right-overlap-narrow-breakpoints (.bu-icons, botRoom/botPick) |
| risk.test | moderate | extends existing Playwright browser matrices (bottom-bar-stages, ide-shell-phase2, settings-root) plus contrast and i18n key parity checks |
| risk.security_or_contract | low | T0; no auth, MCP, store, or wire protocol change |

## Phases

### Phase 1: Fix usage button accessibility and harden narrow-width `#talert` layout

Acceptance:

- **Live fix — accessible name:** `.usage-toggle`'s accessible name
  (`aria-label`) states the localized label, shown providers, and shown levels,
  updates on every `drawFooter` redraw (including `.bu` mini mode and
  stale/unavailable/empty states), and is translated across all 11 locale
  tables (with localized initial markup in `assets/dashboard.tmpl`).
- **Live fix — tag contrast:** `.usage-wtag` reaches at least `4.5:1` contrast
  in both light and dark themes, at rest and on hover, using existing tokens
  only (`(8576)`).
- **Dormant `#talert` hardening (`<= 600px`):** At 600, 560, 390, and 360 px,
  with both short (`"Approval waiting"`) and long
  (`"Approval waiting for a tool call that has been running in another session"`)
  `#talert` text, in `en`, `pt-BR`, `de`, and `ko`: `.usage-toggle` compacts to
  `.bu` per `(8579)` (and toggling `#talert` on and off at a fixed `<= 600px`
  width with `.d-ins-entry` absent transitions into `.bu` on show and restores
  the normal stage on hide); `#talert` overlaps neither `#slot-bot-left`, nor
  `.usage-toggle`, nor `#locks-trigger`; `.usage-toggle` is not clipped out of
  `.bot-right`; a click at the center of `.usage-toggle` reaches the button
  (and opens the usage popover); `#talert` truncates with a visible CSS
  ellipsis when narrower than its text while leaving `> 600px` unchanged
  (`601–1099px` and `>= 1100px` rules intact per `(8578)`); and
  `TestIdeShellPhase2Browser`'s 360 px `.bu` alert case
  (`testdata/ide-shell-phase2.browser.cjs:574`) continues to pass.
- Full `#talert` text remains intact in `#talert.textContent` (no JS producer
  or click/tooltip target exists today; never mutate `textContent` to truncate).

Verification:

- Add unit tests in `usage.test.js` for `.usage-toggle` `aria-label` across
  populated, multi-provider, non-quota, stale, unavailable, and empty states
  (keeping English fallback compatibility at `:563`).
- Extend `levelContrast` in `testdata/ide-shell-phase2.browser.cjs:238-324` to
  check `.usage-wtag` `>= 4.5:1` in light and dark themes at rest and on hover.
- Extend the footer browser tests from
  `261226-bug-footer-left-right-overlap-narrow-breakpoints`
  (`testdata/bottom-bar-stages.browser.cjs` / `ide_shell_browser_test.go`,
  updating the `"icon-only viewport, alert"` case at `:228` to expect `.bu` per
  `(8579)`; `testdata/ide-shell-phase2.browser.cjs`, keeping the 360 px `.bu`
  alert case at `:574` passing per `(8578)`; and
  `testdata/settings-root.browser.cjs`) with `#talert` visible (short + long)
  at 600, 560, 390, and 360 px across `en`, `pt-BR`, `de`, and `ko`, asserting
  zero overlap, non-clipped hit-test / click at `.usage-toggle` center,
  ellipsis overflow on long text, intact `601–1099px` and `>= 1100px` centered
  alert behavior, a fixed-width (`<= 600px`) toggle of `#talert` in both
  directions (show and hide) with `.d-ins-entry` absent verifying `.bu`
  transitions both ways, plus one optional-trigger check at 600 px with both
  `#ephemeral-trigger` and `#holders-trigger` visible (above the documented
  ~553 px threshold where `#talert` begins receiving width) verifying no
  right-side control is clipped or hidden.
- Update `ide_shell_test.go:85` (`TestIdeShellPhase2AssetsAndUnframedFallback`)
  for `@media (min-width: 1100px) {`.
- Run `go test ./internal/wsi18n/...`,
  `go test -run '^TestIdeShellPhase2AssetsAndUnframedFallback$' ./internal/wsdashboard`,
  `go test -tags browser -run '^(TestIdeShellPhase2BottomBarJS|TestIdeShellPhase2Browser|TestSettingsAndEmptyRootBrowser)$' ./internal/wsdashboard`,
  and `node --test internal/wsdashboard/usage.test.js`.

### Result (ba07a25a64) - 2026-12-27

- Localized both existing usage buttons and the provider and level summary across all 11 locales. The template has no third usage button in `rfoot`. The summary follows redraws, including mini mode and restricted credits. The 9 px window tag uses the existing 80/20 token mix. Chromium measured light rest/hover at 5.49:1 and 4.88:1 and dark at 8.27:1 and 7.02:1.
- At 600 px and below, a visible alert selects the mini button independently of the alert's measured width. The base grid reserves room for controls and truncates the alert with a CSS ellipsis while retaining the full text. The slot still has no production writer. The symmetric layout at 1100 px and above remains unchanged, including its known long-alert limit. With both optional triggers, the alert can still run out of space near the 540 px capsule step (about 553 px required).
- The 560 and 600 px reproduction missed the button on `2f49422528` and hit it with zero clipping on the candidate. All 32 locale/width/text combinations and the 600 px optional-trigger case passed center clicks and hit tests one pixel inside all four edges. The 360 px capture showed the ellipsis. Fixed-width show and hide restored the normal stage without Insights.
- Mac verification passed the frontend build, package generation and check, frontend verify (6 skips), all 41 wsi18n tests, the shell and rail localization contracts, `TestBoardJSONGoldenParity`, `TestCSSClassesDoNotCollideAcrossModules`, `TestWindowCameraBrowser/fit`, `TestIdeShellPhase2BottomBarJS`, and `TestIdeShellPhase2Browser`. `TestSettingsAndEmptyRootBrowser` passed on `ba07a25a64` after an earlier failure in the unchanged composer newline assertion tracked by `261227-bug-composer-enter-double-newline-modifier-send`. No warnings.
- All three new usage tests passed. The full `usage.test.js` run passed 54 of 55. For node-test ticket 261213, all three existing failures reproduced on base `2f49422528` — the explicit-state selector guard on `usage-werk.css:162` (`:has`), and the `usage-render-perf.test.js` backdrop-filter check at line 142 and undefined `railVirtualRow` at line 190.
- Full review of `2f49422528..ba07a25a64` cleared correctness, fit, tests and performance with four independent large reviewers. No Critical or Important findings.
