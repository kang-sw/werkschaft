---
title: 작업 관리자 성능 그래프 단조 스플라인·t=0 네온 강조·가시성 개선
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e076c18f33d52814
sage-review-completeness-reviewed: e076c18f33d52814
promoted: 2026-12-29
completed: 2026-12-29
---

# Polish Task Manager Performance Charts with Monotone Splines, N1 Neon t=0 Emphasis, and Top-Load Badges

## Background

Task Manager performance charts currently connect 2-second samples over a 60-second window with straight polylines drawn rear-to-front. On multi-core CPUs this obscures the current (`t=0`) core values behind overlapping lines, creates harsh vertical drops at the left 60-second boundary, and lets core labels collide with the `t=0` edge. The Owner approved an interactive neon comparison mockup specifying Fritsch–Carlson monotone cubic splines, N1 neon leading-tail + hot-core `t=0` emphasis across all Task Manager charts, permanent top-3 high-load core badges, and 50%/100% diagonal `t=0` reference guides without introducing animation loops or `shadowBlur`.

## Visual Reference

- Approved interactive comparison mockup:
  - `ai-docs/assets/mockups/261229/tasks-chart-polish/index.html` (with sibling `styles.css`, `app.js`, `chart-core.js`, `scenarios.js`).
- **Settled delta vs mockup default:** The mockup opens with `guides: false` for A/B comparison, whereas Owner decision `(10381)=d` requires `50%/100%` diagonal `t=0` reference guides **ON** by default in production.

## Decisions

- **Interactive mockup first (`(10329)=a`):** Visual balance (spline curvature, neon `t=0` emphasis, left fade, top-3 badges, dark/light themes, 8–64 core densities) was settled via the tracked mockup above before ticketing.
  - *Rejected:* Skipping mockup and implementing straight from static spec.
- **Apply consistently across all Task Manager charts (`(10330)=a`):** Apply monotone spline interpolation and N1 `t=0` neon emphasis uniformly to CPU 2.5D isometric chart, CPU 2D grid tiles, RAM/Disk/Network large charts, and the 4 sidebar live mini sparks (GPU remains skipped when absent).
  - *Rejected:* CPU 2.5D chart only.
- **Monotone Fritsch–Carlson cubic Hermite spline (`(10329)=a`, `(10330)=a`):**
  - Compute tangents in `(t, v)` space: secants `d[k]`; endpoint tangents `m[0] = d[0]`, `m[end] = d[last]`; interior `m[k] = 0` when `d[k-1] * d[k] <= 0` else `(d[k-1] + d[k]) / 2`; if `d[k] == 0` zero both `m[k]` and `m[k+1]`; if `a^2 + b^2 > 9` (where `a = m[k]/d[k]`, `b = m[k+1]/d[k]`) scale both by `3 / sqrt(a^2 + b^2)`.
  - Emit cubic Bezier segments with control points `(t ± h/3, v ± m * h/3)` before projecting to skewed 2.5D axes (affine invariance preserves exact sample interpolation with zero 0–100% overshoot). Split runs on gap/null; render a single-point run as a dot of radius `max(1.3, weight)`. Keep existing sample-based hover/pin hit-testing intact.
  - *Rejected:* Standard Catmull-Rom spline (overshoots 0–100% bounds by up to 7.4 pt on abrupt load changes); straight polylines.
- **N1 neon leading tail + hot-core `t=0` endpoint and lower core labels (`(10380)=a`):**
  - **2.5D N1 neon geometry:** History attenuated to `0.55` via per-core horizontal mask (`old = selected ? 1 : 0.55`, mask stops `0: 0`, `0.03: 0.1*old`, `0.115: old`, `0.78: old`, `1: 1`; unfocused cores `0.28` while any core is hovered or pinned); glow/brightness ramps over the latest `12s` (`TAIL_MS = 12000` of `WINDOW_MS = 60000`, `TAIL = 0.8`, smoothstep `u*u*(3 - 2*u)`), ending in a white-hot radial `t=0` dot (drawn only when the run reaches `t=1`; no dark ring or vertical stem). Cores remain strictly independent (no inter-core skyline connector).
  - **Static layered glow & density protection (zero `shadowBlur`, zero idle rAF):**
    - Multi-pass translucent falloff strokes `[widthPart, alpha]`: `[1, .035], [.86, .045], [.72, .055], [.59, .07], [.47, .09], [.36, .12], [.26, .17]` over 20 samples (`softTail`); `crispTail` over 20 samples (`width = 1.1 + 0.7*size`; dark theme adds white-blend `0.72` inner core from `t = 0.92`, 8 samples, `width * 0.42`, `alpha = 0.5 + 0.3*k`).
    - Radial bloom stops `0: a`, `0.3: 0.52*a`, `0.62: 0.16*a`, `1: 0` (`a = min(0.95, alpha * soft)`, `soft = 1` dark / `0.8` light); `hotDot` outer radius in ramp color + inner white blend (`0.85` dark / `0.35` light, radius `0.58*r` dark / `0.4*r` light).
    - Density scaling on 2.5D: `gap = distance(first t=0, last t=0) / (n - 1)`, `space = clamp(gap / 9, 0.28, 1)`, `size = strong ? 1 : space`; `softTail` width `(3.4 + 6.6*size)*wide`, strength `k*(0.4 + 0.6*size)`; bloom radius `strong ? 11 : (3.5 + 5.5*size)` × `wide`, alpha `0.62*k*(0.4 + 0.6*size)`; `hotDot` radius `strong ? 2.9 : (gap >= 6 ? 2.6 : gap >= 3 ? 1.7 : 1.1)`.
    - Composite soft glow layer once per frame: `additive = dark ? clamp((space - 0.28) / 0.4, 0, 1) : 0`, drawing `source-over` at `1 - additive` plus `'lighter'` at `additive` so 32/64 saturated cores do not wash out to white; light theme uses normal blending with saturated tints (`1.2x` vs dark `1.45x`, ramp stops `[0,36] cpu`, `[67,70] network`, `[70.5,90] disk`, `[90.5,100] hot`).
  - **Lower strip parity:** Same N1 leading tail + hot-core dot on 2D CPU grid tiles (skip dot when `row.y - row.top < 22` or `dx < 30`; `softTail 6`, `bloom 6.5` alpha `0.6*k`, `crisp 1.6`, `dot 1.9`), RAM/Disk/Network large charts (keep `33% -> 2%` wash; `softTail 11`, `bloom 11` alpha `0.6*k`, `crisp 2.2`, `dot 3`), and the 4 sidebar mini sparks (`history width 1.25`, `inset 4` px = `MINI_BLOOM`, `top = max(2, inset)` preventing edge bloom clipping; `softTail 4.6`, `bloom 4`, `crisp 1.6`, `dot 1.6`).
  - **Lower core labels on 2.5D:** Move core labels (`C##`) below the `t=0` diagonal floor edge: leader from `(ex + 2.5, ey + 2)` to `(ex + 6, ey + 5)`, label at `(ex + 8, ey + 9)` (replacing previous `(ex + 9, ey)`), with `'Now'` label right-aligned at `+3`.
  - *Rejected:* N2 vertical light beams (`(10380)=b`); N3 neon skyline ribbon joining separate cores with non-data slopes (`(10380)=c`); flat vertical stems + dark rings (`(10380)=d`, superseding `(10375)`).
- **Balanced glow intensity + 50%/100% diagonal guides ON by default (`(10381)=d`):**
  - Set glow intensity to **Balanced** (`k = 1.0`, `wide = 0.85 + 0.15*k`).
  - Render `0%`, `50%`, and `100%` diagonal reference guides across the `t=0` plane (front core to rear core) **ON by default**, with base alphas `0.50`, `0.34`, `0.50` scaled by `0.6`, ink color, and `'50'` / `'100'` guide labels at `x1 + 7`.
  - *Rejected:* Guides OFF by default (`(10381)=a`); Subtle (`0.55`) or Vivid (`1.5`) intensity (`(10381)=b/c`); separate 15s recency dimming toggle (superseded `(10378)`).
- **Top-3 high-load core numeric badges (`(10376)=a`):** Permanently render top-3 high-load core numeric badges at top-left of the 2.5D CPU chart (baseline `x = 6, y = 5 + 16*i`, pill `61×14`, radius `7`, `17%` load-color fill, `C##` in `--tasks-fg` at `x + 7`, right-aligned rounded `%` in `82%` load+fg mix at `x + 55`; thresholds `>90` hot, `>70` disk, `>40` network, else cpu), with 2s-tick rank-flicker hysteresis in production.
  - *Rejected:* Top-1 badge only; no permanent badges (hover/pin only).
- **Line casing OFF + light area fill + left-edge fadeout (`(10377)=a`):** Keep background-colored line casing **OFF** by default; use lighter 2.5D ridge fill (`n > 8 ? 12% : 21%`, selected `58%`, baseline `3%`) and smooth ~6s left-edge fadeout (`0..0.115` mask ramp).
  - *Rejected:* Line casing ON by default (extra stroke pass per core).

- **Production deltas — top-3 rank hysteresis, `.tasks-caveat` clearance, `n > 64` crowded neon cap, offscreen ownership, and 64-core paint budget (`(10385)=ok`):**
  - *Rank hysteresis:* Advance top-3 badge ranking ONLY when `history.latestTs` changes (never on hover/resize/theme repaints); an incumbent slot stays until a challenger exceeds it by `>= 3` percentage points OR leads for `2` consecutive 2s ticks (tie-break: lower core index; show top-3 even when idle as in mockup; sync the neon `strong` highlight set `selected || (stabilized top-3 && v > 70)` so dots and badges never disagree).
  - *`.tasks-caveat` clearance:* Measure `.tasks-caveat` height in the scheduler `read` phase when visible and shift canvas top-3 badge `y0` below it.
  - *`n > 64` crowded path (up to 512 cores):* Preserve production crowded styling (`iso-cpu.ts`: no fill, opacity `64/n`, no halo) and restrict offscreen per-core fade/neon glow passes to `strong`/selected cores only; retain `0.55` mask attenuation on 2.5D and `0.72` calm history alpha on 2D grid / RAM / Disk / Network / 4 sidebar sparks per mockup; ship 50%/100% guides always ON without adding a settings toggle (`task-manager-snapshot.md`).
  - *Offscreen canvas ownership, unit tests & paint budget:* Allocate offscreen scratch/glow canvases per chart instance via owning `document` (no module-global canvases, no `.tasks-chart`/`.tasks-spark` classes) and zero their dimensions on `release()` (preserving `performance.test.ts` zero-size cleanup checks); emit `beginPath`/`moveTo`/`bezierCurveTo` directly without `Path2D` for Node unit-test compatibility; extend `performance.test.ts` fake ctx and add unit tests covering monotone spline bounds (0–100% no overshoot), rank hysteresis, and `n > 64` cap; measure before/after 64-core `drawCPU` paint time (`524×176`, DPR 2, target `<= 8 ms/frame`) and report empirical numbers in `### Result`.
  - *Rejected:* Unsmoothed per-paint sorting; letting badges collide with `.tasks-caveat` or querying layout inside `write`; running up to 512 per-core offscreen `drawImage` + bloom passes.
- **Ticket placement, approved mockup tracking, and compatibility tier (`(10386)=ok`, `(10387)=a`):** Standalone `feat` ticket `261229-feat-tasks-chart-spline-neon-t0-polish` on branch `impl/develop/ticket-tasks-chart-polish`, tracking approved mockup files `ai-docs/assets/mockups/261229/tasks-chart-polish/{index.html,styles.css,app.js,chart-core.js,scenarios.js}` alongside the ticket; T0 compatibility tier (`ai-docs/manuals/release-compatibility.md`); approved for Sage verification, `ready/` promotion, and immediate execution handoff to Home Mac.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `ai-docs/assets/mockups/`)
- `ai-docs/manuals/task-manager-snapshot.md` (read-only snapshot wire contract; no backend/snapshot/config-toggle changes, 2s/4s polling, up to 512 cores)
- **Frontend authoring & scheduling invariants:**
  - Pure client rendering under `agents-plugin-tool/frontend/src/tasks/{charts,iso-cpu,performance}.ts`, `performance.test.ts`, and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-tasks-performance.css` (adding `--tasks-plot` and `--tasks-fg` dark/light tokens; reusing existing `js.tasks.perf.core_short` i18n key; no new i18n keys or settings toggles).
  - Strict Read -> Compute -> Write via `layoutSchedulerFor`; no layout reads inside write phase; zero standalone `requestAnimationFrame` loops; zero work when hidden/closed/off-screen; static gradients only (no `shadowBlur`).
  - Preserve `composite-budget.json` ceilings (`idleRaf <= 1`, `idleTimers <= 14`, `hiddenTimers === 0`) and `tasks-panel.browser.cjs` exact draw-count assertions (`+1` chart draw and `+4` spark draws per poll measured via `clearRect` on `.tasks-chart` / `.tasks-spark`).
- **Compatibility tier:** T0 (transparent, client rendering only; no wire, store, MCP, event, or manifest surface changes).

## Prior Decisions

- 261227-feat-task-manager-bgal-docked-panel (2026-12-27, Decisions): "(153)=a: Drop the mockup's 520ms chart slide rAF animation — perform 1 immediate step redraw per received sample" — bearing: constrains
- 261227-feat-task-manager-bgal-docked-panel (2026-12-27, Decisions): "(163)=ok, Owner Directive: Zero regression on dashboard/browser performance metrics (idle rAF, timers, DOM node ceiling, layout time, JS heap, and Canary baselines)" — bearing: constrains
- 261227-feat-task-manager-bgal-docked-panel (2026-12-27, Decisions): "(164)=ok: dynamic theme-reactive CSS/Canvas tokens (dark + light themes, zero hardcoded dark-only hex, redraw on theme change)" — bearing: constrains
- 261227-feat-task-manager-bgal-docked-panel (2026-12-27, Decisions): "(185) count sample-driven draws separately from coalesced input, resize and theme updates. Both paths must return to zero idle frames." — bearing: constrains
- 9de20bb8de (2026-12-28, commit): "Use timestamped Canvas 2D runs and point identities so mixed cadences, gaps and pin ages survive hydration." — bearing: supports
- 9de20bb8de (2026-12-28, commit): "Coalesce input, resize, theme and sample changes on the document scheduler and release observers and backing stores on suspension." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/tasks/charts.ts, iso-cpu.ts, performance.ts, performance.test.ts and internal/wsdashboard/assets/dashboard-tasks-performance.css under agents-plugin-tool |
| scope.surface | internal | Client canvas rendering inside the lazy Tasks module; no wire, store, MCP, event or manifest change per (10386) |
| scope.new_public_symbol | no | createPerformance keeps its root, update and resume shape; new helpers stay inside frontend/src/tasks |
| scope.new_type_contract | no | Only the module-internal Palette in charts.ts#L5 gains plot and fg |
| scope.test_surface | existing | frontend/src/tasks/performance.test.ts, internal/wsdashboard/tasks_panel_asset_test.go, internal/wsdashboard/tasks_panel_browser_test.go |
| complexity.reuse_points | confirmed | charts.ts trace, surface and lines; iso-cpu.ts ridge, axes, grid and coreRows; mockup chart-core.js tangents, addCurve, neonCPU, guides and badges |
| complexity.side_effect_risk | moderate | Per-core offscreen passes add paint time and canvas memory that must return to zero on release under (10385) |
| risk.correctness | moderate | Spline bounds, gap and null runs, rank hysteresis and the n > 64 path all change what is drawn under (10329), (10376) and (10385) |
| risk.fit | moderate | Offscreen canvases and token RGB resolution are new to frontend/src/tasks and must keep the scheduler read and write split |
| risk.test | moderate | The fake canvas context lacks the new calls, and paint time and visual parity need a real browser |
| risk.security_or_contract | low | T0 client rendering only; GET /api/tasks/snapshot stays unchanged |

## Phases

### Phase 1: Implement monotone spline, N1 neon t=0 emphasis, top-3 badges, and 50%/100% guides across Task Manager charts

Implement the settled rendering upgrades across `frontend/src/tasks/{charts,iso-cpu,performance}.ts`, `assets/dashboard-tasks-performance.css`, and `frontend/src/tasks/performance.test.ts` per the settled `(10385)` and `(10386)`:

- Add `--tasks-plot` and `--tasks-fg` tokens (dark + light) and extend `palette()` cleanly without violating `frontendcontract` read/write separation.
- Replace polyline rendering with Fritsch–Carlson monotone cubic Bezier interpolation across all Task Manager charts while preserving gap/null splitting, single-point dots, and hover/pin hit-testing.
- Implement N1 neon leading tail + hot-core `t=0` endpoint, Balanced intensity (`k = 1.0`), `50%/100%` diagonal `t=0` guides ON by default, 12%/21% light 2.5D fill + left-edge fadeout (casing OFF), lower `C##` core labels, top-3 badges with 2s-tick rank hysteresis and `.tasks-caveat` clearance, lower-strip parity (2D grid, RAM/Disk/Network, 4 sidebar sparks with 4px inset), density clamping + additive-to-normal blend transition, and the settled `n > 64` crowded cap and per-instance offscreen cleanup.
- Update and expand unit tests in `frontend/src/tasks/performance.test.ts` for monotone tangents, rank hysteresis, `n > 64` cap, and zero-sized release cleanup. The fake context has no `bezierCurveTo`, `createRadialGradient`, `drawImage` or `getImageData`, the trace test pins straight `lineTo` positions, and the release test pins `canvases.length === 6`, so all three need updating with the new curves and offscreen canvases.

Settled details from review:

- **Focus dimming:** Follow the `strong` formula in `(10385)`. While a core is hovered or pinned, non-strong cores use the mockup's glow dim `0.2` and dot dim `0.4`.
- **`n > 64` on 2.5D:** Non-strong cores keep the direct production draw at `64/n` opacity with no mask, left fade, `crispTail`, bloom or `hotDot`. The mask and neon apply only to strong or selected cores. Cover this in the `n > 64` test.
- **Rank state:** Advance ranking once per new `latestTs` in `update()`, whatever metric or projection is showing. Drop incumbents whose latest value is `null` or whose index is out of range at once, reset on a backward clock, and apply the same hysteresis rule when two incumbents swap order. Cover these cases in the hysteresis test.
- **Caveat clearance:** `render()` writes the caveat in the write phase, after the read phase has measured it. Create the caveat hidden and observe it with the existing leased `ResizeObserver`, in its own branch because the final `else` treats any other target as a spark. When its size changes while the 2.5D CPU chart is showing, queue one pass, and let that pass's read phase measure the height per `(10385)`. A first paint or poll that leaves the caveat size unchanged draws the chart once. Give the unit test's fake observer a caveat case, and test that a caveat appearing on a later sample causes exactly one extra pass.
- **Short plots:** If the shifted badge stack reaches the 2.5D `100%` axis label, omit that label. Keep all three badges per `(10376)`.
- **Token RGB canvas:** If RGB values come from a 1x1 canvas as in the mockup, create it from the owning `document`, resolve once per palette so a theme change refreshes it, and zero it on `release()` like the other offscreen canvases. Size and draw it outside the read phase.
- **Sidebar spark bloom:** Alpha is `0.6*k`, the same as the large charts.

**Verification:**
- Fast quantitative gates: `node agents-plugin-tool/frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify` (includes `internal/frontendcontract`), then from `agents-plugin-tool/`: `python scripts/generate-package-assets.py`, `go test ./internal/frontendcontract/...`, `go test ./internal/wsdashboard -run '^TestTasksPanel(LazyModule|ModuleDevRootAndRoute)$'`, and one targeted browser run (`-tags browser -run '^TestTasksPanelBrowser$'`, required because it asserts the `+1` chart / `+4` spark draw counts and the zero-sized release; run `TestCompositeAccumulationBudgetBrowser` only if scheduling changes beyond the existing paint job; never run unfiltered browser suites, and record omitted broad suites in `### Result`).
- Performance measurement: record before/after `drawCPU` paint time at 64 cores (`524×176`, DPR 2) per settled `(10385)` in `### Result`, with the host and browser used. `<= 8 ms/frame` is a target: if the after number misses it, report the miss as an unresolved finding in `### Result`.
- Visual verification: capture live Task Manager charts (dark and light themes, 16-core and dense/64-core if mocked/captured, plus CPU 2D grid, RAM/Disk/Network, and 4 sidebar sparks) and perform a side-by-side comparison against `ai-docs/assets/mockups/261229/tasks-chart-polish/index.html` configured to N1 + Balanced + `50%/100%` guides ON. Top-3 emphasis while another core is hovered or pinned is an expected difference: the mockup highlights only the active core.

### Result (771c049833) - 2026-12-29

Implemented the T0 chart changes on `impl/develop/brush-amid-filth`. Time/value Fritsch–Carlson tangents drive both history and the last valid run's 12-second N1 tail. Gaps and nulls break the path. Hover and pins still address real samples. Ranking advances in `update()` and follows each pair over distinct sample times. The existing leased paint job measures caveat clearance, and caveat-only resize batches outside visible CPU iso schedule no work.

- One lease owns the RGB probe, scratch and glow canvases and zeroes all three on release. Projected ridges share translated masked stroke/fill patterns. This avoids repeated scratch copies per core. With zero additive weight the soft pass paints directly in source-over order. Above 64 cores only the selection and stabilized top three over 70% receive the mask and neon.
- The snapshot endpoint, polling, schema, settings, translations and manifests are unchanged. Package asset generation produced no tracked delta. Frontend bundles remain ignored as required.

#### Verification

- `node agents-plugin-tool/frontend/build.mjs --install` passed, 109 bundles, two size warnings for unchanged gallery-scenery and remote-chat. `npm run --prefix agents-plugin-tool/frontend verify` passed on rerun, including both TypeScript configs, 5,713 unit passes with three skips, 5,563 and 322 Node passes with three further skips, and frontend contracts. Zero warnings beyond the two build size warnings. The first run failed a navigation assertion in `internal/wsdashboard/frontend-history.test.js:21`. Lines 8–15 load only whiteboard fixtures and scripts, outside this diff. All three tests in that file passed in isolation and the full rerun passed without edits.
- From `agents-plugin-tool/`, `python3 scripts/generate-package-assets.py`, `go test ./internal/frontendcontract/...` (8.881s) and `go test ./internal/wsdashboard -run '^TestTasksPanel(LazyModule|ModuleDevRootAndRoute)$' -v` (both passed, 3.898s) succeeded.
- `go test -tags browser ./internal/wsdashboard -run '^TestTasksPanelBrowser$' -count=1 -v` passed with the stock fixture. Five polls drew five charts and 20 sparks, zero pending jobs and zero lease rAF. Both themes had zero overflow in all tested widths. Six transfer cycles reported zero detached nodes. Hidden and closed quiescence, release and retry checks passed.

```text
--- PASS: TestTasksPanelBrowser (58.14s)
    --- PASS: TestTasksPanelBrowser/render (36.99s)
    --- PASS: TestTasksPanelBrowser/visibility (21.14s)
PASS
ok   github.com/kang-sw/devenv/internal/wsdashboard  60.525s
```

- 64-core `drawCPU` at 524×176 CSS px, DPR 2 (1048×352 backing), on `kang-swui-MacBookPro.local`, Apple M3 Max, macOS 26.6.2 (25G83), Playwright 1.65.2 headless Chromium 159.0.8154.6. Timed synchronous calls with `performance.now()` once per frame, excluding surface setup, GPU completion and presentation, for the same 30 mixed readings with 20 warmups and 90 measured calls per revision. Base `a9d0a9129aa5e3a4ef10fcb9cbee7f8a10d3d7dc` before edits averaged 0.77 ms (median 0.80, p95 0.90). Final code `771c0498338a520a53ef8695ed2978f01a2175f4` averaged 3.92 ms (median 3.90, p95 4.20), within 8 ms.
- Compared `dark16.png`, `light16.png`, `dark64.png` and `light64.png` vs `ai-docs/assets/mockups/261229/tasks-chart-polish/index.html` (N1, Balanced, 50/100 guides on) — match. Headless Playwright used an isolated dashboard fixture and the mockup's mixed data with fresh history per density. Both themes matched the fade, guide positions, lowered labels and bright endpoints. The three badges showed C10/C05/C01 at 16 and C53/C26/C21 at 64. Dense traces retained distinct colors. CPU grid, RAM, Disk, Network and the four unclipped sparks matched at 16. Production uses localized labels and a 484px docked plot versus the 524px mockup hero. During focus the hot ranked cores intentionally stay emphasized. Capture sheets and benchmark scripts are outside the worktree in `/Users/kang-sw/.cache/ws@kang-sw-devenv/scratch/presetexitcobwebautomaker/261229-feat-tasks-chart-spline-neon-t0-polish/`.
- Omitted unfiltered browser suites per the ticket. No scheduling change beyond the existing paint job, so the opt-in composite budget suite did not apply. No live daemon access or swap.

#### Review and handoff

Full review of `a9d0a9129aa5e3a4ef10fcb9cbee7f8a10d3d7dc..771c0498338a520a53ef8695ed2978f01a2175f4` completed in one round. The reviewed code head is `771c0498338a520a53ef8695ed2978f01a2175f4`. Four independent same-daemon read-only large reviewers recorded clean receipts with no findings. The receipt API identifies them by `reviewer_reply_id`, timestamp and range. Findings are under `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/`.

| Lens | Reviewer receipt identity | UTC on 2026-12-29 | Findings |
| --- | --- | --- | --- |
| Correctness | pamphletexcavatorcoercejanitor | 10:04:29 | ddd98b37-01-findings.md |
| Fit | unimpededdeletionshorteremote | 10:01:24 | e717d25a-01-findings.md |
| Test | massesplastercommodityonward | 10:00:40 | 9ec6e70f-01-findings.md |
| Performance | aflutterearflapaneurismcarol | 10:04:29 | 2ac731f2-01-findings.md |

The worktree was clean at review completion with no `.verification.local/` residue. The closing commit only records this result and moves the ticket to `.done/`. The lead retains merge authority.
