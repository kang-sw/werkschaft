---
title: 하단 쿼터 상태바 단일 바(사용량·추세·소모속도 rev2 별도 행) 시각화 개선 및 1100px 하단바 폭 테스트 보정
related:
  261224-feat-weekly-usage-probe-daily-burn-rate: prior art; weekly dailyBurnPct projection and burn colour rule this ticket extends to five_hour
  261114-feat-ws-dashboard-usage-footer-meter: prior art; current text-column footer handle being replaced
  261128-feat-ws-dashboard-ide-shell-overhaul: prior art; 26px Global Bottom Status Bar and rail.js botWatch staging
  261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown: soft link; frozen waitForTimeout rows in ide-shell-phase2.browser.cjs burned down here when touched
  261226-feat-unified-updates-popover-shell-and-harness-helper: landing-order sibling; its labelled #upbtn in #slot-bot-left shrinks the same 1100px bottom-bar budget, so whichever lands second re-runs ide-shell-phase2 block 2b (9231)
  261226-bug-footer-left-right-overlap-narrow-breakpoints: follow-up; folds the other left footer labels through the measured stage hook this ticket adds (7746)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5df8105c071117df
sage-review-completeness-reviewed: 5df8105c071117df
promoted: 2026-12-26
completed: 2026-12-26
---

# Quota Footer Single-Bar Meter (rev2 Separate-Row Layout) and 1100px Bottom-Bar Fit Repair

## Background

The bottom-right plan-usage handle in the 26px Global Bottom Status Bar
(`#shell-bottom #slot-bot-right .usage-toggle`, `assets/dashboard.tmpl:177`)
renders every quota window as text columns: window key + `NN%` + signed pace
delta, and for weekly windows a `m.n%/d` burn value
(`usage-icons.js` `drawFooter`, :215-333; `usage.css` :22-47, :48-61). With
four providers the handle reaches ~513px. The numbers are hard to scan, and the
handle competes with the locks capsule and the insights entry for the right
cell. `rail.js` `botWatch` (:457-588) then collapses it in two stages:
`.bu-base` hides the burn text, and `.bu` leaves only the mini icon.

The Owner approved replacing the text columns with one compact bar meter per
window. The meter shows usage, time pace, burn speed and the safe burn rate
graphically. Numbers move to the hover tooltip and the popover. The approved
visual is the **rev2 separate-row** mockup:

- rev2 spec (authoritative):
  `git show 61659f2b6c:ai-docs/assets/mockups/261226/quota-footer-single-bar-meter/{index.html,styles.css,app.js}`
- Tracked mockup at HEAD (rev3; keeps the rev2 layout as its `layer: "row"`
  comparison mode, `app.js:113-117`):
  `ai-docs/assets/mockups/261226/quota-footer-single-bar-meter/`

Today only weekly windows carry a burn rate (`dailyBurnPct`,
`plan_usage.go:41-42`, computed by `plan_usage_burn.go`). This ticket adds the
five-hour counterpart so both window kinds get the same meter.

This ticket also folds in the pre-existing red `develop` dogfood **#584**.
`TestIdeShellPhase2Browser` fails at
`testdata/ide-shell-phase2.browser.cjs:365-366` (verified on clean `develop`
`a469e5f3d3`). The 1100px "wide pill stays expanded" check measured 694px
available against 812px required. The 812px is the synthetic 560px pill, the
216px locks capsule, the 24px insights icon and the 6px gaps. The check was
written before the locks capsule and insights entry joined `#slot-bot-right`
(`dashboard.tmpl:177`). Its premise, "a pill wider than half the bar fits at
1100px" (:338-342, :365), can no longer hold. At 1100px the right cell now
leaves at most ~442px (694 − 252) for the usage handle. The new handle will
not repair this check by itself. The 2b block must be rewritten (see `(9223)`).

## Decisions

- `(7714)=b` Pure bar-only footer. For each quota window the bottom-bar handle
  shows only the provider badge, the window tag (`5h` / `7d`, the weekly tag
  taken from the existing `js.usage.keyweekly` key), and the compact mini bar.
  Numeric percentages, deltas and rates live only in the hover tooltip and the
  popover.
  - Rejected: inline numeric text in the footer (the current `.usage-number` /
    `.usage-pace` / `.usage-burn` columns, and any `NN%` label beside the bar).
  - Partly superseded by `(7747)=a`: in the %-only stage the handle shows each
    window's current % in place of its bar. Everything else holds: no number
    beside a bar in any stage, and pace, burn and safe rate stay in the tooltip
    and the popover.
- `(7715)=a` One unified bar meter per window replaces the previous
  multi-element footer representation. It serves both window kinds: `seven_day`
  uses the existing `dailyBurnPct` (%/d), and `five_hour` uses a new backend
  hourly burn rate (%/h, working name `hourlyBurnPct`; final field shape in
  `(9220)`).
- `(7719)=a` Default mini-bar width is `56px`. In the rev2 measurement this
  gives a ~475px handle against ~513px for the current text handle
  (rev2 `app.js:78` `barw: 56`, measured by `renderHero` :427-435).
- `(7720)=a` When less than one unit (1h for 5h, 1d for 7d) remains before
  reset, the burn strip keeps its full `+1 unit` length, clamped to the track
  width. Its colour comes from reset-exhaustion risk. It is red when
  `burn × remainingUnits > max(0, 100 − used)` and green otherwise. It is
  neutral when the burn rate or the reset time is unknown. This is the existing
  rule (`usage.js` `burnState` :73-77, over the `plan_usage_burn.go` rate).
- `(7722)=a` The burn strip fills **right to left** from the 100% wall,
  covering `[100 − burn, 100]`. A bottom upward equilateral-style triangle
  cursor (`▲`) marks the recommended rate, also measured from the right wall.
  This supersedes the earlier `(7713)` / `(7721)` left-to-right "used% → right"
  strip.
  - Rejected: the rev1 left-to-right burn strip starting at used% (rev2
    `app.js:181-184` `ltr` comparison mode).
- `(7723)=a` The `▲` position uses the dynamic safe rate
  `safe = (100 − used) / remainingUnits`: the sustainable burn per unit that
  avoids exhausting the window before reset. It sits at `100 − min(100, safe)`
  % from the left (rev2 `app.js:97`, :126-129). A burn strip extending left
  past `▲` means "over the safe rate". This matches the red colour of `(7720)`.
  - Rejected: a fixed uniform `▲` (`100 / windowUnits`, rev2 `app.js:98` `fixed`
    mode). It ignores the time remaining, so crossing and colour disagree
    (rev2 `mismatchText` :165-167).
- `(7730)=c` Adopt the **rev2 separate-row layout**. It is a 4-layer stack in
  a 20px handle box at footer y 3–23 inside the 26px footer:
  - `▼` 4px top time-pace marker at y 4–8, showing elapsed window share from
    0% at the left;
  - `7px` main usage bar at y 8–15, filled 0 → used%;
  - `1px` gap at y 15–16;
  - `3px` right-to-left burn strip row at y 16–19;
  - `▲` 4px bottom dynamic safe-rate marker at y 19–23.

  That is 19px of stack in the 20px box (rev2 `app.js:81-86` `layout()` with
  `thick: 7`; rev3 `app.js:116-117` `layer: "row"`).
  - Rejected: the rev3 embedded variant, a 9px main bar whose bottom 1/3 holds
    a translucent burn band with encroachment colour modes A–D (rev3 HEAD
    `app.js:13-23`, :105 `layer: "embed"`).
  - Rejected: the rev2 `6px (18px stack)` thickness option (rev2 `index.html:44`).
- `(7739)=a` (Owner, 2026-12-26; the answer to the `(9231)` escalation) When the
  bar runs short, hide the non-quota text (OpenRouter balance, Werk tokens)
  together with the switch to compact meters. If the compact meters still do not
  fit, fold the `#upbtn` label. The label folds on a measured shortage, never at
  a fixed width, so a bar where everything fits keeps it. Accessible names and
  tooltips stay, and the provider mark carries the hidden value. This narrows
  `(7701)` of `261226-feat-unified-updates-popover-shell-and-harness-helper`,
  which showed the label at every width above 600px.
- `(7746)=a` (Owner, 2026-12-26) Left footer labels fold by measurement and the
  meters win over them: labels fold before the bars are dropped. Here this
  covers `#upbtn` only; the other left labels belong to
  `261226-bug-footer-left-right-overlap-narrow-breakpoints`.
- `(7747)=a` (Owner, 2026-12-26) Add a %-only stage after the `#upbtn` fold and
  before the mini icon. Final order:

  | stage | the bar shows |
  |---|---|
  | 1 | 56px meters, non-quota text, all labels |
  | 2 | 36px meters; non-quota text hidden |
  | 3 | as 2, with the `#upbtn` label folded to its icon |
  | 4 | as 3, with each bar replaced by its current %: mark + window tag + `NN%`; a non-quota provider is its mark alone |
  | 5 | `.bu` mini icon |

  In stage 4 the bar's warning colour moves to the % number. The level is never
  colour-only: the window's `title` and `aria-label` keep it, as in the bar
  stages. The colour must be readable as text in both themes.

**Overflow stages and the measured hook** (implements `(7739)`, `(7746)` and
`(7747)`; `rail.js` `BOT_STAGES`, `botLabelRoom`, `botRoom`, `botWatch`)

- **Measured:** ResizeObserver sizes of the bar, the left and right cells, the
  room track, every handle part, and the parts of each foldable left button.
  Anything a stage hides stays out of the flow but keeps its own width, so it
  can still be measured. There is no synchronous layout read and no trial
  layout.
- **Computed:** for each stage, the px it gives back in the handle and in the
  left cell. The natural handle and left-cell widths are the measured widths
  plus what the stages now applied give back.
- **Returned:** the first stage whose handle fits the room, applied as
  cumulative classes on `.shell-bottom`. The choice depends on natural widths
  only, never on the stage in effect, so it cannot flap at a boundary.
- **Extending it:** a stage is one `BOT_STAGES` entry plus its CSS. The entry's
  `labels` selector names the left-cell buttons that fold in that stage.
  `261226-bug-footer-left-right-overlap-narrow-breakpoints` reuses this hook by
  widening that selector to the other left labels, so they all fold together at
  stage 3. It adds no second measurement and no width breakpoint.
- **Limits of the hook as landed:** `botLabelRoom` assumes that a folded button
  is the 22px icon. That holds for Home, both settings buttons and `#upbtn`.
  Memo keeps its count badge when folded (about 41.5px), so the follow-up must
  give `botLabelRoom` its folded width as well as widening the selector. The
  follow-up also adds its own return margin (its `(9281)`) and its visible-alert
  exception (its `(9289)`). The hook here does neither: the margin makes the
  choice depend on the stage in effect, and the exception needs `bu-percent`
  without `bu-upicon`, while the stage classes are cumulative.

- Compatibility tier: **T0**. `hourlyBurnPct` (plus its window-span companion,
  per `(9220)`) is an additive, `omitempty`, response-only field on the
  `GET /rail/usage` `entries[].windows[]` payload. It is set only on response
  copies, as `withDailyBurn` does (`plan_usage_burn.go:113-200`,
  `plan_usage_runtime.go:518-520`), and never on stored windows. So
  `plan-usage.json` and every history file keep their persisted shape, and an
  older reader ignores the unknown key. The dashboard assets that read it ship
  in the same daemon binary. The whole burn-field family is also post-release:
  `dailyBurnPct` is absent from `v0.56.2` `plan_usage.go`, so it is exempt from
  T0–T3 under `release-compatibility.md` "Released Baseline". The grade is still
  recorded as T0. No hello, protocol, MCP or store surface changes.

Technical and announced settlements `(9220)`–`(9229)`. The lead settled these
on 2026-12-26 under the Owner's `pref.ticket-settlement-autonomy`, within the
Owner decisions above:

- `(9220)` [technical, settled] 5h burn wire shape. Add `HourlyBurnPct *float64
  json:"hourlyBurnPct,omitempty"` and `HourlyBurnWindowMs int64
  json:"hourlyBurnWindowMs,omitempty"` to `planUsageWindow`
  (`plan_usage.go:28-43`), set only on `five_hour` windows. These mirror
  `dailyBurnPct` / `dailyBurnWindowMs`: %/h, rounded to 0.1, never negative
  (`roundDailyBurn` semantics). No backend `burnUnitPct` / `safeRatePct` /
  `elapsedPct` fields. The `▼` elapsed share, the `▲` safe rate and the burn
  colour depend on wall-clock "now", and `usage.js` already derives them from
  `percent` / `resetsAt` / `asOf` (`pace` :64-69, `burnRestDays` :72,
  `burnState` :73-77). Server-computed copies would go stale between the
  5-minute polls (`usage-popover.js:345`).
  - Rejected: server-side `safeRatePct` / `elapsedPct` / `burnUnitPct` fields
    (they go stale between polls and duplicate client math). Rejected:
    reusing `dailyBurnPct` on `five_hour` windows (it mixes the %/d and %/h
    units under one key).
- `(9221)` [technical, settled] 5h rate computation. Generalize
  `dailyBurnRate(samples, cur)` (`plan_usage_burn.go:32-76`) into one
  parameterized helper (lookback, floor, unit). Keep the identical
  continuous-segment rules: a `ResetsAt` change or a percent drop breaks the
  segment, `cur` replaces equal-`AsOf` samples, and fewer than 2 points gives no
  rate. `(9233)` The series key (`dailyBurnSeriesKey{agy, harness, group}`,
  `plan_usage_burn.go:87-90`) gains the window kind and the memo source, so
  Codex `seven_day` (`s.hist`) and Codex `five_hour` (`s.codexHist`), and AgY
  5h and 7d in one group, never share a series. Each kind computes its own
  lookback cut-off (`lo`) from its own lookback.
  - `seven_day`: keep 6h lookback / 1h floor / 24h unit.
  - `five_hour`: use 1h lookback / 10min floor / 1h unit. The `+1 unit` strip
    then reads "last hour's burn", and 1h is 20% of the window.

  Enrich both kinds in one `s.mu` memo pass. Rename `withDailyBurn` to a
  neutral `withBurnRates` covering `seven_day` and `five_hour`. It reads only
  in-memory memos: `s.hist` (Claude `five_hour` + all `seven_day`,
  `plan_usage_history.go:91-98`), `s.codexHist` (Codex `five_hour`,
  `plan_usage.go:107`, `plan_usage_history.go:71-90`) and `s.agyHist` (AgY
  both kinds, memo field `plan_usage.go:141`, selected in `withDailyBurn` at
  `plan_usage_burn.go:162`; sample validator `plan_usage_agy.go:96-101`). It
  never reads from disk.
  - Rejected: a separate `withHourlyBurn` pass, which takes `s.mu` twice and
    duplicates the segment logic. Rejected: the 6h weekly lookback on 5h
    windows, which exceeds the window itself.
- `(9222)` [technical, settled] Codex badge harmonization. The usage popover
  defs use `short: "Cx"` (`usage-charts.js:4`). The footer `.hb` badge
  (`dashboard.css:238`, :244), the token matrix (`usage-token-matrix.js:4`) and
  remote chat (`agents-plugin-tool/frontend/src/remote-chat/ui-strings.ts:367`)
  all render `Co`.
  Change the popover to `Co` so the footer badge and its popover/tooltip agree.
  - Rejected: renaming the global badge to `Cx`, which touches every harness
    badge surface outside this ticket.
- `(9223)` [technical, settled] #584 resolution. Rewrite block 2b of
  `testdata/ide-shell-phase2.browser.cjs` (:338-414) around the measured
  right-cell budget instead of the stale "560px > half of a 1100px bar"
  premise (:365):
  - (a) Seed the fixture with realistic plan-usage entries, at minimum Claude
    `seven_day`, Codex `seven_day`, and AgY `five_hour` + `seven_day` with
    burn fields. Assert the real bar-only handle stays expanded or at stage 1
    (per `(9224)`), never `.bu`, at 1100px with the locks capsule and insights
    entry visible.
  - (b) Size the synthetic filler from the measured room, with both stage
    budgets taken from the meter count `n` and the `(9226)` width tokens
    (`(9230)`):
    - natural budget: the pill at `available − siblings − 1` stays
      expanded (stage 0);
    - stage-1 case: a pill past the natural budget but within the compact
      budget (natural width − `n × (--qm-w − --qm-w-compact)`) reaches
      `bu-compact`, not `.bu`, so the new stage is exercised in the browser;
    - `.bu` case: at `+24px` past the compact budget it collapses to `.bu`.
  - (a′) `(9231)` Measure the budget from the live `#slot-bot-left` contents
    rather than an implied ~442px. If
    `261226-feat-unified-updates-popover-shell-and-harness-helper` has landed
    first, its `#upbtn` (icon + label + badge, which that ticket adds to the
    single-line footer markup at `dashboard.tmpl:177`; absent at HEAD) is part
    of that measurement. Whichever of the two tickets lands second re-runs
    block 2b. If the real 4-provider handle cannot stay at stage 1 or better
    at 1100px with both changes in place, stop and escalate to the lead; do
    not retune widths or the breakpoint silently.
  - Amended by `(7739)=a` and `(7747)=a`: the escalation in (a′) was raised and
    answered. The real handle at 1100px may rest at any stage before `.bu`, and
    the `.bu` case in (b) is a pill past the budget of every earlier stage.
  - (c) Keep the wide-`#talert` collapse/restore, 520px collapse, 0px
    overflow and no-collision assertions.
  - (d) Replace every `page.waitForTimeout` in the touched block with
    condition waits (`page.waitForFunction` on the bar classes or the measured
    boxes). Block 2b holds six waits (:344 `160`, :357 `200`, :371 `220`,
    :391 `220`, :409 `220`, :413 `200`). The file's frozen rows in
    `internal/frontendcontract/testdata/jstestwait-baseline.tsv` are
    :1031-1053 (`legacy-js-playwright-burndown`), keyed by call text plus
    per-file ordinal rather than line, and the `160`/`200`/`220` keys are
    shared with waits outside the block. Delete the rows whose per-key count
    drops (the highest ordinals of `page.waitForTimeout(160)`, `(200)` and
    `(220)`, matching the waits removed); never add rows.

  Rejected:
  - widening the check to 1280px, which hides the 1100px regression;
  - hiding the locks/insights siblings in the fixture, which masks the real
    budget;
  - a bare threshold edit, which keeps an unexplained magic number.
- `(9224)` [technical, settled] Overflow staging. Replace stage 1 `.bu-base`.
  It hid the burn text, which no longer exists (`dashboard-ide-shell.css`
  :182-191, `rail.js` :477-488 and :517-543 `burns` / `.usage-burn-v`). The
  replacement stage 1 shrinks every meter from 56px to a compact width of
  36px (rev2 `app.js:35` `COMPACT_W`, :409-415), keeping stage 2 `.bu` as the
  mini icon. Without it, the ~475px 4-provider handle exceeds the ~442px
  1100px budget measured in #584 (a pre-`#upbtn` figure; `(9231)` measures the
  live budget) and would collapse straight to the icon. With
  36px meters it drops by about 20px per meter and fits. `botWatch` keeps the
  ResizeObserver arithmetic with no trial layout (it observes the meter boxes
  instead of `.usage-burn-v`). `(9232)` Because the observed meters are
  themselves 36px while stage 1 is applied, `botWatch` rebuilds the natural
  width as measured + `count × (W − W_compact)`, reading both token widths in
  its read phase, so the stages do not flap; still no trial layout. Its
  `full = 14` padding/gap constants (:515-526) are retuned to the new handle
  CSS. `(9234)` The stage class is renamed from `bu-base` to `bu-compact`
  (avoids the `.bub` chat-bubble class, see `## Prior Decisions`).
  - Rejected: dropping stage 1 entirely (the icon-only collapse at 1100px
    whenever locks are shown).
  - Partly superseded by `(7739)=a` and `(7747)=a`: compact no longer leads
    straight to `.bu`; the `#upbtn` fold and the %-only stage come between, and
    compact also hides the non-quota text. Still in force: the 36px compact
    width, the `bu-compact` class name, `.bu` as the last stage, and the
    observed-size arithmetic with no trial layout. The `(9232)` rebuild now adds
    back what every applied stage gives, not only the meter difference. Older
    text numbers the stages 0 (natural), 1 (compact) and 2 (`.bu`); these are
    stages 1, 2 and 5 of the `(7747)=a` table.
- `(9225)` [technical, settled] Meter edge geometry, taken from the rev2
  mockup:
  - **Burn strip.** Draw it only when the burn rate is > 0, known, and
    used < 100. It spans `x0 = round(max(0, 100 − burn) × W / 100)` to `W`.
    Its minimum visible width is 3px, anchored at the right wall (`MINW`, rev2
    `app.js:33`, :177-180). When burn > 100 %/unit, `x0` clamps to 0 and a
    1×4px left-wall cap in the strip colour marks the clamp (:180, :209).
  - **`▲` cursor.** It sits at column `clamp(round(pos × W / 100), 0, W − 1)`.
    When `safe ≥ 100` it pins at the 0% column. When used ≥ 100, `safe = 0`
    and it pins at the 100% wall. With an unknown reset it is omitted.
  - **`▼` cursor.** Same column rule from elapsed%. Omitted when `resetsAt` is
    unknown.
  - **Overage hatch.** A hatch fills only `[▼, used]` when `used > elapsed`
    (rev2 :174, `.qm-hatch` `styles.css:210`).
  - Rejected: fixed-percentage `▲` clamps. `▲` follows the live safe-rate
    column and is clamped only to the track edges as above, so the `(7723)`
    crossing and the `(7720)` colour always agree. Rejected: hiding the strip
    when it is narrower than 3px (a slow burn would vanish).
- `(9226)` [technical, settled] Integer-pixel layout. All meter geometry is
  integer px at 1× (`Math.round(pct × W / 100)`). The cursors are 5×4 SVG
  triangles with the tip centred on a pixel column (rev2 `app.js:192-195`).
  Vertical offsets inside the 20px meter box are fixed: pad 1, `▼` 1–5, bar
  5–12, gap 12–13, strip 13–16, `▲` 16–20. They are expressed as CSS
  tokens on the handle, e.g. `--qm-w: 56px` and `--qm-w-compact: 36px`.
  Meter colour tokens (`--q-track`, `--q-fill`, `--q-hatch`, `--q-tri`) are
  defined for dark and light themes from `--wb-*` tokens (rev2
  `styles.css:25-28`, :43). Verification measures the rendered boxes as
  integers relative to the footer top, as rev2 `measureStack` does
  (`app.js:388-396`). The stack is `▼` 4 + bar 7 + gap 1 + strip 3 + `▲` 4 =
  19px in the 20px handle box of the 26px footer.
  - Rejected: percentage or fractional-px positioning. Sub-pixel edges blur
    the 1px gap and the 3px strip at 1× DPR.
- `(9227)` [technical, settled] Tooltip and popover delivery.
  - Keep the single `<button class="usage-toggle">` that opens the existing
    unified `.rpop.usage-pop`. Its call sites stay intact:
    `dashboard-rail-popovers.js:391`,
    `dashboard-rail-interactions-drag.js:67`, :75,
    `dashboard-rail-worktree-actions.js:474`, and the test clicks in
    `ide-shell-phase2.browser.cjs` (:216, :284).
  - Per-window numbers go in native `title` + `aria-label` on each window
    meter. The existing column pattern is `usage-icons.js:306-320`. The text
    gives used %, pace delta, burn (%/h or %/d) with its window, the `▲` safe
    rate (`js.usage.burn_budget`), and the time until reset.
  - The popover number cell renders the 5h burn as well as the 7d burn
    (`usage-popover-render.js:88-90`), plus the safe rate in its title.
  - Rejected (out of scope; a follow-up only if the Owner asks): the mockup's
    per-provider `role="button"` groups (`.qh`), custom floating tooltip
    element and per-provider mini popover (`qpop`; rev2 `app.js:347-361`,
    :506-612). They would nest interactive elements inside the toggle
    button and rewire four call sites.
- `(9228)` [announced, settled] Non-quota and degraded entries.
  - Bar-only applies to percent quota windows. OpenRouter balance and
    `werk_openai` token entries keep their compact key + value text beside the
    badge, as the mockup keeps `.qor` (rev2 `app.js:352-353`).
  - Sign-in, key-rejected and empty states keep their `.usage-empty` text.
  - A stale window (>30 min, `usage.js:62-63`) renders its meter muted and
    keeps the clock mark (`usage-icons.js:324`).
  - A window with no reading renders an empty track with no cursors.
  - The unframed-render header host (`.tcen > .usage-toggle`, defined at
    `dashboard.tmpl:241` and included at :61, :573) renders the same meter. Its text-only
    `.tcen .usage-*` rules are retired.
  - Rejected: forcing a bar onto non-percent entries (no quota scale exists).
    Rejected: dropping the header host (unframed renders would lose usage).
  - Partly superseded by `(7739)=a`: the non-quota key + value text shows at
    stage 1 only. From stage 2 the provider mark stands alone and carries the
    value in its `title` and accessible name.
- `(9229)` [technical, settled] Dual-window width. When one provider shows
  both `5h` and `7d`, both meters use the same 56px width (rev2 default
  `dual: "same"`, `app.js:78`, :356). The `(9224)` 36px compact stage
  applies uniformly to every meter.
  - Rejected: the ×0.7 shrink option (rev2 `index.html:41`), which makes
    two otherwise identical scales unequal.

## Constraints

- Compatibility: T0 additive, response-only wire field (see Decisions). No
  persisted store, history file, hello, protocol or MCP schema change.
- Out of scope: per-provider mini popover (`qpop`), custom floating
  tooltips and per-provider button groups (`(9227)`); the rev3 embedded
  burn band (`(7730)=c`).
- Binding `AGENTS.md` Implementation Conventions rows for the touched paths
  (read every manual before editing):

  | paths | manual |
  |---|---|
  | `agents-plugin-wsflow/`, `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
  | `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
  | `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
  | `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |
  | `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/dashboard-style.md` |
  | `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go` | `ai-docs/manuals/frontend-authoring.md` |
  | `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/live-ui-workflow.md` |

- Shipped surface: dashboard tooltip, aria and i18n strings must not name a
  ticket stem, a commit hash or this repository's layout
  (`shipped-surface-boundary.md` Rules).
- Performance: the burn enrichment reads only the in-memory history memos
  under one `s.mu` acquisition per request and never touches disk. That is the
  existing `TestDailyBurnLegacyJSONStoreReadsNoFile` contract, extended to
  `five_hour`.
- Frontend runtime (`frontend-authoring.md` §3, §5, §6):
  - Read → Compute → Write. No layout reads inside write callbacks.
  - `botWatch` stays ResizeObserver-driven, with no synchronous trial
    expansion.
  - `drawFooter` stays signature-gated (`footerSig`, `usage-icons.js:178-214`).
    The signature includes every input that moves a meter pixel or a colour:
    used, elapsed column, burn, safe column and state. Unchanged data
    rebuilds no DOM.
  - No new per-second timers. Cursors move on the existing 5-minute refresh
    and reset timer (`usage-popover.js:345`, `armReset`).
  - Hidden-document zero-work rules hold.
- Style (`dashboard-style.md`): only tokenized `--wb-*` colours and
  `color-mix()` washes; no bordered boxes around meters. The burn colours use
  the existing `--wb-ok` / `--wb-fail`, and neutral uses `--wb-muted-fg`.
  Dark and light themes are both first-class.
- i18n: reuse the existing `js.usage.*` keys where they fit (`burn_rate`,
  `burn_budget`, `key5h`, `keyweekly`, `fivehour`, `weekly`). Every new key
  lands in all 11 `internal/wsi18n/tables/*.json` locales (de, en, es, fr, it,
  ja, ko, pt-BR, ru, zh-Hans, zh-Hant), with the parity tests green.
- `rule.unified-test-wait-criteria`. Go positive waits use `wstestutil.Wait*`.
  No new raw sleep, timer, ticker or deadline loops. Timeout paths use a fake
  clock or `ShortTimeout*` (≤2s). Negative checks use a causal barrier or
  `// testwait:allow-negative <reason>`. JS/Playwright uses condition-based
  waits only. No new ratchet baseline rows; burn down the
  `jstestwait-baseline.tsv` rows of any touched block.
- `policy.worker-race-test-scope`. The backend change takes `s.mu`, so run a
  targeted `go test -race -run '^(TestDailyBurn|TestHourlyBurn|TestBurnRate|TestPlanUsageDailyBurn)'`
  (anchored to the touched tests) on `./internal/wsdashboard`. Never run an
  unfiltered full-package `-race` on `internal/wsdashboard`.
- `rule.no-windowed-electron-on-home-mac`. Visual verification uses headless
  Playwright (`chrome-headless-shell`) only, dark and light. No windowed
  Electron or headful browser on the Home Mac.
- Browser gates are targeted only (`go test -tags browser -run '^(...)$'`).
  Never run an unfiltered `-tags browser ./internal/wsdashboard` sweep
  (`live-ui-workflow.md` §5, `frontend-authoring.md` §8).

## Prior Decisions

- 261224-feat-weekly-usage-probe-daily-burn-rate b21b2449d9 (2026-12-24, commit): "governed by (7284) 1h floor, (7322) response-projection only, (7323) active-slot filter, T0 and zero-disk-I/O constraints." — bearing: supports
- b03f33d222 (2026-12-24, commit): "Use isAgySlotHarness because the adapter-owned helper is semantically identical to the former direct comparison and keeps the harness name out of common code." — bearing: constrains
- 261224-feat-weekly-usage-probe-daily-burn-rate 3c41ecf5cb (2026-12-24, commit): "Stage-1 class is `bu-base`, not the lead-suggested `bub`: `.bub` is the chat-bubble class" — bearing: constrains
- 261224-feat-weekly-usage-probe-daily-burn-rate d1c618e063 (2026-12-24, commit): "Color: over iff rate*restDays > remaining quota (no division); neutral without resetsAt or restDays<=0." — bearing: supports
- 261224-feat-weekly-usage-probe-daily-burn-rate d1c618e063 (2026-12-24, commit): "footerSig includes burn text/state/window so footer redraws on burn-only change" — bearing: supports
- 858ad51620 (2026-12-25, commit): "CSS-only separator rule .shell-bottom .usage-pace + .usage-burn > .usage-burn-v::before with content \00b7" — bearing: constrains
- c9e2a5668e (2026-11-28, commit): "let the bottom usage pill use free middle space before collapsing to .bu" — bearing: constrains
- 61659f2b6c (2026-12-26, commit): "Home Discuss quota-footer-single-bar-meter rev2 interactive mockup after Owner (7719)=a 56px, (7720)=a, (7722)=a, (7723)=a." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | plan_usage.go, plan_usage_burn.go, assets/usage.js, usage-icons.js, usage.css, rail.js, dashboard-ide-shell.css, usage-popover-render.js, usage-charts.js, wsi18n tables, about 14 test files, jstestwait-baseline.tsv |
| scope.surface | cross-module | internal/wsdashboard Go + assets, internal/wsi18n tables, internal/frontendcontract baseline; GET /rail/usage response |
| scope.new_public_symbol | yes | wire fields hourlyBurnPct and hourlyBurnWindowMs on /rail/usage windows; new window.WsUsage meter helpers |
| scope.new_type_contract | yes | planUsageWindow gains HourlyBurnPct and HourlyBurnWindowMs, additive omitempty response-only (plan_usage.go#L28-L43) |
| scope.test_surface | existing | plan_usage_burn_test.go, usage.test.js, ide_shell_browser_test.go, ide_shell_phase2_browser_test.go plus testdata/*.browser.cjs; no TestHourlyBurn or TestBurnRate yet (empty search) |
| complexity.reuse_points | confirmed | dailyBurnRate plan_usage_burn.go#L32-L76, withDailyBurn #L113-L200, burnState usage.js#L73-L77, footerSig usage-icons.js#L178-L214, botWatch rail.js#L457-L588 |
| complexity.side_effect_risk | moderate | footer DOM rewrite breaks retired-selector reads in 13 test files and changes botWatch staging shared by the 26px bottom bar |
| risk.correctness | moderate | segment-rule generalisation across three history memos and integer-px clamp geometry for two cursors and the burn strip |
| risk.fit | moderate | 1100px right-cell budget about 442px vs about 475px natural handle relies on the unmeasured 36px compact stage (9224); ready sibling 261226-feat-unified-updates-popover-shell-and-harness-helper adds #upbtn to #slot-bot-left and shrinks that budget (9231) |
| risk.test | moderate | #584 red TestIdeShellPhase2Browser block 2b rewrite plus jstestwait ordinal-keyed row burn-down at baseline #L1031-L1053 |
| risk.security_or_contract | low | T0 additive omitempty response-only field never stored; burn-field family post-release per release-compatibility.md Released Baseline |

## Phases

### Phase 1: Five-hour burn rate, rev2 single-bar footer meter, and 1100px fit repair

One cohesive worker pass. The backend field is small and only the meter
consumes it, so splitting it into its own phase would leave a dead wire field
between landings.

**Backend (`internal/wsdashboard`)**

- Generalize `dailyBurnRate` and `withDailyBurn` (`plan_usage_burn.go`) per
  `(9221)`, and add the `(9220)` fields to `planUsageWindow` (`plan_usage.go`).
- Keep the single `body["entries"]` enrichment call last in the `/rail/usage`
  body build (`plan_usage_runtime.go:518-520`).
- Tests (extend `plan_usage_burn_test.go`):
  - the `five_hour` rate across Claude `s.hist`, Codex `s.codexHist` and AgY
    `s.agyHist`;
  - the 1h lookback and 10min floor;
  - segment break on a `ResetsAt` change;
  - copy-only behaviour (stored windows untouched);
  - no disk read;
  - a T0 response-only compat case beside
    `TestPlanUsageDailyBurnT0CompatResponseOnly`.

**Frontend (`internal/wsdashboard/assets`)**

- `usage.js`:
  - Generalize `burnValue` / `burnText` / `burnRestDays` / `burnState`
    (:70-77) to both kinds: unit 1h or 1d, `%/h` or `%/d`.
  - Add pure helpers for the meter derivation: elapsed%, safe rate, `▲`
    position, and the burn span with the `(9225)` clamps.
  - Export the helpers on `window.WsUsage` so the node tests can reach them.
- `usage-icons.js` `drawFooter` (:215-333):
  - For each quota window, emit the badge, the window tag and the rev2 meter
    (track, fill, hatch, `▼`, burn strip, `▲`), with the window's
    `title` / `aria-label` per `(9227)`.
  - Non-quota and degraded entries follow `(9228)`.
  - Extend `footerSig` (:178-214) with the meter inputs.
- `usage.css`:
  - New meter rules and the `(9226)` tokens.
  - Retire the bottom-bar text-column rules that no longer have DOM:
    `.shell-bottom .usage-column` / `.usage-current` / `.usage-number` /
    `.usage-key` / `.usage-percent` / `.usage-pace` / `.usage-burn` (:33-38),
    the mid-dot rule (:39-43), and `.tcen .usage-number` / `.usage-pace` /
    `.usage-burn` (:14-16, :60).
  - Keep `.usage-pace` / `.usage-burn` state colours only while the popover
    still uses them (`up-nc-b`, `usage-popover-render.js:88-90`).
- `dashboard-ide-shell.css` and `rail.js`:
  - Replace `.bu-base` / `burns` / `.usage-burn-v` staging with the five
    measured stages of "Overflow stages and the measured hook"
    (`dashboard-ide-shell.css:182-191`; `rail.js:457-488`, :495-588).
  - Retune the `full` padding and gap constants.
  - Update the `botOver` / `botFit` comments.
- `usage-popover-render.js` (:88-90): render the 5h burn cell, with the safe
  rate in its title.
- `usage-charts.js:4`: apply `(9222)`.
- `wsi18n/tables/*.json`: add only the keys the tooltip needs that are not
  already covered, all 11 locales.

**Tests**

- `usage.test.js`. Rewrite the footer and burn cases, which pin the retired
  text columns: :288-323, :633-723 (including "bottom bar mid-dot", :703).
  New cases cover:
  - meter geometry for the rev2 gallery fixtures (rev2 `app.js:440-455`):
    overlapping green, high-usage red, wide gap but red, over-pace hatch +
    3px minimum, the AgY low-burn `▲` pinned at 0%, exhausted, and no data;
  - the `(7720)` less-than-one-unit case;
  - the `(9225)` clamps;
  - 5h `%/h` tooltip text;
  - signature-gated redraw.
- `ide_shell_browser_test.go` `TestIdeShellPhase2BottomBarJS` (:17-308;
  subtests `botWatch` :148-203 and `botWatchBurn` :204-302): replace the
  `.bu-base` / `.usage-burn` botFit cases with the compact-stage cases.
- `testdata/ide-shell-phase2.browser.cjs` block 2b (driven by
  `TestIdeShellPhase2Browser`, `ide_shell_phase2_browser_test.go:28`):
  apply `(9223)`.
- Update the selectors that still name retired footer parts:
  - `testdata/usage-footer.browser.cjs` (rebase its look capture on the rev2
    mockup instead of the 261127 Variant D handle);
  - `composer-controls-and-meter.browser.cjs`;
  - `shell-topbar.browser.cjs`;
  - `session-reset-retention.test.cjs`;
  - `usage-openrouter-quota.browser.cjs`;
  - `usage-openrouter-quota.test.js`;
  - `settings-root.browser.cjs`;
  - `usage-agy.browser.cjs`;
  - `composite-budget.browser.cjs`;
  - `codex-resets.browser.cjs` (:442 `.usage-toggle .usage-harness .usage-number`);
  - `ide-shell-phase3.browser.cjs` (:108 `#shell-bottom .usage-number`);
  - `window-camera.browser.cjs` (:1124 `.usage-number`);
  - `usage-slots.test.js` (:750 non-quota `.usage-number` `$7.00`; keep the
    selector valid if `(9228)` keeps that class on the non-quota text,
    else update it).

**Retire (no dead code left)**

- In `drawFooter`: the `.usage-column` / `.usage-current` / `.usage-number` /
  `.usage-percent` / `.usage-pace` / `.usage-burn` / `.usage-burn-v` footer
  DOM.
- The `.bu-base` class and its CSS (`dashboard-ide-shell.css:182-191`).
- In `rail.js` `botWatch`: the `burns` set and the `.usage-burn-v`
  observation.
- `botFit`'s `.usage-burn` guard (`rail.js:485-486`). `(9235)` The
  synchronous no-ResizeObserver fallback (`botFit`, `rail.js:477-488`) keeps
  the stages: it adds each stage class in the `(7747)=a` order, re-checks
  `botOver` after each, and stops at the first that fits. The
  no-trial-layout rule binds `botWatch` only.
- The CSS rules listed under `usage.css` above.
- Any comment that still describes "weekly m.n%/d burn spans" in the
  bottom bar.

**Deferred**

- The per-provider mini popover and custom tooltip (out of scope per
  `(9227)`).
- The rev3 embedded band and its colour modes (rejected).

**Verification**

- `go test ./internal/wsdashboard -run '^(TestDailyBurn|TestHourlyBurn|TestBurnRate|TestPlanUsageDailyBurn|TestHistorySampleFitsActiveSlot)'`,
  plus the targeted `-race` run on the same anchored pattern (Constraints).
- `node --test internal/wsdashboard/usage.test.js internal/wsdashboard/usage-openrouter-quota.test.js`.
- `node frontend/build.mjs --install`, `npm run --prefix frontend verify`,
  `python3 scripts/generate-package-assets.py`, and
  `go test ./internal/frontendcontract/...` (jstestwait ratchet: only rows
  removed).
- The `wsi18n` parity tests, if any key was added.
- Targeted browser run:
  `go test -tags browser -run '^(TestIdeShellPhase2Browser|TestIdeShellPhase2BottomBarJS)$' ./internal/wsdashboard`,
  100% green at 1100px (closes #584).
- The touched usage browser tests by anchored `-run` only.
- Headless `chrome-headless-shell` captures in dark and light at 1440, 1100
  and 900px, side by side with the rev2 mockup (`61659f2b6c`, default toggles:
  rtl / safe / 56px / same / 7px). Each capture records:
  - the measured integer-px stack (`▼` 4–8, bar 8–15, strip 16–19, `▲` 19–23
    relative to the footer top);
  - the natural handle width against the pre-change handle on the same
    fixture;
  - the stage reached at 1100px with the locks capsule visible.

### Result (5b1ed9f54f) - 2026-12-26

**Landed**

- Backend: `hourlyBurnPct` and `hourlyBurnWindowMs` on `GET /rail/usage`
  windows (T0, response-only), from the in-memory history (`1613b92019`).
- Footer: the rev2 single-bar meter for every quota window, and the popover burn
  cell for both window kinds (`c62b0a01a8`, `c855f101ad`).
- The five overflow stages of `(7747)=a` and the measured hook described under
  Decisions (`b0bb7f9ae4`, `3eb9bcf208`).
- Review repairs (`f32f6821fd`, `b0fbc23d09`, `5b1ed9f54f`): the stage 4 number
  takes its colour from the 36px bar it replaces, and the OpenRouter key label
  hides from stage 2.

**Footer at 1100px** (four providers, locks capsule visible, headless Chromium)

| locale, state | stage | handle |
|---|---|---|
| en | 2 | 359.00px |
| ko | 2 | 343.67px |
| de | 4 | 294.77px |
| en, two updates waiting | 3 | 359.00px |
| de, every window at 100% | 4 | 320.08px (3.65px to spare) |

The full handle is 488.41px in en, against 568.97px before the change on the same
fixture. Contrast of the stage 4 number, at rest and hovered, is at least 4.82 in
light and 6.31 in dark.

**Verification**

- Browser, 6 of 6 with no skips: `TestIdeShellPhase2BottomBarJS`,
  `TestIdeShellPhase2Browser` (closes #584), `TestIdeShellPhase3Browser`,
  `TestShellTopbarBrowser`, `TestUpdatesPopoverBrowser`,
  `TestUsageOpenRouterQuotaBrowser`. `TestComposerControlsAndMeterBrowser` passed
  at `41ea424ced`, before the review repairs.
- Burn tests with `-race` on Linux: 25 pass. Frontend `test:node`: no failures.
  Generated assets: no diff.
- Node usage tests: 4 failures, all of which also occur at base `ee724f1a47`.
- Captures against the rev2 mockup: match at 1440px and at the 36px stage, in both
  themes. They were taken at `41ea424ced`. The later repairs change only the zero-burn number
  and OpenRouter key slots, and neither is in those fixtures.
- Review: four lenses in round 1 (3 Important, all fixed). Round 2 re-checked
  correctness, fit and test over the repairs, and all three were clean.

**Limits**

- The usage button's `aria-label` ("Plan usage", `dashboard.tmpl`) overrides its
  children, so the button's own accessible name does not carry the levels. It
  predates this ticket and gets its own.
- When a bar shows both the red pace hatch and a green burn strip, the stage 4
  number is green: the forecast outranks the pace. No decision above states this;
  `usage.test.js` pins it.
- Below about 700px the left buttons still overlap the usage button in some
  locales. In the settings footer matrix this branch fails 96 checks and base
  fails 122, and all 96 also fail at base.
  `261226-bug-footer-left-right-overlap-narrow-breakpoints` owns this.
