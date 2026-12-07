---
title: "유저 커맨드 · 컴패니언 설정 꾹 누르기 방사형 채움(circle 75% / scale 1.4) 0.3초 조기 만충 회귀 수정"
completed: 2026-12-07
---

# Radial hold-confirm fill reaches full before the hold completes

## Background

The radial hold-to-confirm fill on User Commands buttons (`.ucmd-ibtn.is-hold`, `.uc-tbtn.is-hold`) reaches full coverage roughly 0.21–0.33s before the 1000 ms hold finishes and `.d-hold-ready` is applied. The user sees a fully filled button that does nothing for that gap. The companion settings radial holds (`.cs-panel .d-hold-btn[data-hold-mode="radial"]`) have the same class of defect: they overshoot with `scale(1.4)`.

Regression from `a90139ea3` (2026-11-30), which replaced the scale-based fill with `clip-path: circle(...)`. The earlier scale-based geometry was fixed by `c06651772` (2026-11-27) and is the reference to restore.

**Track B** — confirmed by owner decision `(2722)=a` (2026-12-07) as a trivial CSS and test regression fix. Handed directly to Main for lightweight delegation and closed with a citing commit. No Sage review is required for Track B `todo/` tickets.

**Compatibility tier: T0.** CSS animation geometry and JS test assertions only. No Go, wire, store, or manifest changes.

## Root Cause & Regression History

Verified against `HEAD` (`5235672ab`) with `git show`. This worktree is a sparse checkout (`ai-docs` only), so source paths were read from git objects, not the disk. Paths below are relative to `agents-plugin-tool/internal/wsdashboard/`.

**Hold timing (correct, not the defect).**
- `assets/dashboard-composer-ucmd.js:25` sets `UCMD_HOLD_MS = 1000`, passed as `duration` at `:501`.
- `assets/hold-confirm.js` `startHold` sets `--d-hold-dur` from `opts.duration` (`:80`). After `dur` ms it adds `.d-hold-ready` and calls `onReady` (`:94–95`).

**Regression commit `a90139ea3`** (2026-11-30, `feat(dashboard): redesign User Commands popover as 40px rows with Instance and Edit drawers`).
- `assets/dashboard-composer-ucmd.css` changed both radial fills from scale to clip-path:
  - `.ucmd-ibtn.is-hold::before` (`:686–709`): `clip-path: circle(0% at 50% 50%)` → `circle(75% at 50% 50%)` on `.d-hold-active` (`:699`) and `.d-hold-ready` (`:708`).
  - `.uc-tbtn.is-hold::before` (`:711–734`): same change at `:719`, `:724`, `:733`.
- `testdata/hold-confirm.test.cjs:538–568` was rewritten to assert `clip-path: circle(0%)` / `circle(75%)` in place of the earlier `transform: scale(1)` checks.

**Earlier fix `c06651772`** (2026-11-27, merged as `2f72f4f20`, `fix(wsdashboard): sync radial hold fill geometry with button borders`).
- Replaced `border-radius: 50%; transform: scale(1.6)` with `inset: 0; border-radius: inherit; transform: scale(0)` → `scale(1)` in `dashboard-composer-ucmd.css`, `dashboard-rail.css`, and `dashboard-settings-account.css`.
- `a90139ea3` undid this for the User Commands popover.

**Geometry (26×26 px button, `border-radius: 7px`, `overflow: hidden`, `.ucmd-ibtn` at `:603–620`).** For `circle()`, percentages resolve against the reference box diagonal ÷ √2, which is 26 px here.
- `circle(50%)` = 13 px reaches all four edge midpoints at 50/75 × 1000 ≈ **667 ms** (0.33 s early).
- `circle(59.6%)` ≈ 15.49 px (corner reach of a 7 px radius: 6√2 + 7) covers the rounded corners at ≈ **794 ms** (0.21 s early).
- From ~794 ms to 1000 ms the button is visually full with no state change.

**Companion sibling (`assets/dashboard-settings-companion.css:276–309`), missed by `c06651772`.**
- `[data-hold-mode="radial"]::before` (`:276–279`) uses `border-radius: 50%; transform: scale(0)`.
- `.d-hold-ready::before` (`:296–297`) and `@keyframes cs-hold-radial` (`:305`) end at `scale(1.4)`.
- Reduced-motion `.d-hold-active::before` (`:308`) uses `scale(1.2)`.
- The callers (`assets/dashboard-settings-companion-memory-queue.js:258`, `-packs.js:413`, `-sources.js:292`) pass `mode: "radial"` with no `duration`. They therefore use `DEFAULT_DURATION = 1500` (`hold-confirm.js:2`), not 1000 ms.
- At 1500 ms, `scale(1)` (edge midpoints) is reached at 1500/1.4 ≈ 1071 ms (≈ 0.43 s early), and the `scale(1.4)` end state overshoots the box. The overshoot is the defect. Do not apply the 1000 ms timing above to the companion case.

**Healthy references to match.**
- `assets/dashboard-rail.css:426–430` (`.rail .rforget.d-hold-active/.d-hold-ready::before`).
- `assets/dashboard-settings-account.css:415–426` (`.account-icon.d-hold-btn::before`, `.d-hold-active`, `.d-hold-ready`).
- Pattern: `inset: 0; border-radius: inherit; transform: scale(0)` → `scale(1)`.

## Constraints

- Keep `UCMD_HOLD_MS = 1000` and `DEFAULT_DURATION = 1500` unchanged. Only the fill geometry changes; the timing contract stays.
- Do not add `border-radius: 50%`, negative `inset`, or any `scale(>1)` to the radial hold `::before` rules.
- The fill must be complete exactly when `.d-hold-ready` is applied (scale 1 at end of `--d-hold-dur`), not before.
- Sparse checkout: implementation must happen in a worktree with the full `agents-plugin-tool/` tree. This ticket's worktree cannot build or test it.

## Prior Art

- `assets/dashboard-rail.css:426–430` and `assets/dashboard-settings-account.css:415–426`: the `inset: 0; border-radius: inherit; transform: scale(0)` → `scale(1)` radial pattern to copy.

## Decisions

- `(2722)=a` (2026-12-07): include the companion settings bonus fix with the User Commands regression. Track B `todo/` handoff to Main for lightweight delegation, closed with a citing commit. No Sage review for Track B `todo/`.
- Last decision ID: `(2722)`. Open decisions: none.

## Phases

### Phase 1: Unify radial hold fill to scale(0→1) and lock with tests

**Goal.** Radial hold fills in the User Commands popover and the companion settings panel grow with `transform: scale(0 → 1)` over `--d-hold-dur`, reaching full coverage exactly at `.d-hold-ready`. No clip-path, no `border-radius: 50%`, no overshoot.

**Changes (in order).**

1. `assets/dashboard-composer-ucmd.css:686–735`: replace the `clip-path` declarations on `.ucmd-ibtn.is-hold::before` and `.uc-tbtn.is-hold::before` with:
   - Base: `inset: 0; border-radius: inherit; transform-origin: center; transform: scale(0)`.
   - Active: `transform: scale(1)` with `transition: transform var(--d-hold-dur, 1000ms) linear, opacity .12s ease-out`.
   - Ready: `transform: scale(1); opacity: 1`.
   - Idle release: `transition: transform .12s ease-out, opacity .12s ease-out`.
   - Reduced motion block (`:959–964`): keep `transition: none !important`. Active fill is static at `transform: scale(1); opacity: .38`, matching the rail pattern.
2. `assets/dashboard-settings-companion.css:276–309`:
   - `[data-hold-mode="radial"]::before`: `inset: 0; border-radius: inherit` (remove `border-radius: 50%`).
   - `@keyframes cs-hold-radial`: `to { transform: scale(1) }` (remove `scale(1.4)`).
   - `.d-hold-ready::before` (`:296–297`): `transform: scale(1)`.
   - Reduced-motion `:308`: `transform: scale(1)` (remove `scale(1.2)`).
   - Leave the bar-mode `scaleX` rules (`:265–293`, `:304`) unchanged.
3. Tests.
   - `testdata/hold-confirm.test.cjs:538–568`: replace the clip-path assertions with the scale contract. Assert `inset: 0`, `border-radius: inherit`, `transform: scale(0)` on base, and `transform: scale(1)` on `.d-hold-active::before` and `.d-hold-ready::before`. Keep `assertNoOvershoot`. Add checks that neither ucmd `is-hold::before` rule contains `clip-path: circle(`. Add a companion check over `dashboard-settings-companion.css` that `[data-hold-mode="radial"]` and `cs-hold-radial` contain no `border-radius: 50%`, `scale(1.4)`, or `scale(1.2)`.
   - `testdata/composer-usercmd-compact.test.cjs:691–697`: update the comment and the `before`/`d-hold-active` assertions from clip-path to the scale contract. Keep the `var(--d-hold-dur, 1000ms) linear` assertion at `:695`.
   - `testdata/composer-usercmd-compact.test.cjs:922–973` (Chromium): replace the `clip-path` radius sampling with the computed `transform` matrix scale on `::before`. Mid-hold sample (e.g. ~500 ms): `0 < scale < 1`. Late-hold sample (e.g. ~900 ms, before ready): `scale < 1`. After ready: `scale == 1`. Keep the reduced-motion path static at `scale(1)`.

**Verification.**
- Targeted node tests: `testdata/hold-confirm.test.cjs` and `testdata/composer-usercmd-compact.test.cjs`. Run both on `w5090` with the remote-build recipe (`D:/sys_lock.sh remote w5090 parallel-run ... --sync`, Node on `$HOME/.local/node/bin`). Use `-run` to target changed tests while iterating; one broader run as the final gate.
- Chromium test (`composer-usercmd-compact.test.cjs:922`) on `w5090` with `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set per the w5090 Playwright note.
- CSS collision check: `rg` over `agents-plugin-tool/internal/wsdashboard/assets` must find zero matches for `clip-path: circle(` on `is-hold` selectors, `scale(1.4)` or `scale(1.2)` in companion radial rules, and `border-radius: 50%` in `[data-hold-mode="radial"]`.
- Timing check (manual or Chromium): the fill reaches `scale(1)` within one frame of `.d-hold-ready` for both ucmd (1000 ms) and companion (1500 ms).



## Resolution (2026-12-07)

Landed in 3be901720b02030732dc5827103750e947669870 (branch impl/develop/fix-hold-confirm-radial-fill @ 7724023ed; w5090 Chromium 28/28 PASS, code-review-lite CLEAN 7eb1cf84-01-findings.md).
