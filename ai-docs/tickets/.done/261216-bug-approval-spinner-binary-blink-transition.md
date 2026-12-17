---
title: "승인 대기(Permission) 스피너 3개 프로덕션 표면 B1 1Hz 바이너리 점멸 전환 및 목업 .hbr 글리치 수정"
related:
  261216-feat-harness-badge-shading-appearance-preset: related UI mockup (.hbr glitch in harness-badge-shading mockup)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1fc2a4c62b7cfe94
sage-review-completeness-reviewed: 1fc2a4c62b7cfe94
completed: 2026-12-17
---

# Transition production approval-waiting spinning rings to B1 1Hz binary blink and fix harness-badge-shading mockup .hbr glitch

## Background

During mockup review of `harness-badge-shading`, an entire rounded-rectangle border (`.hbr`) was observed rotating around a non-square rectangular badge (`ai-docs/assets/mockups/261216/harness-badge-shading/index.html:976-993`). Auditing the production dashboard CSS revealed:

- Production **running** badges already separate a stationary SVG rounded-rectangle perimeter from rotating sweep children (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L642-L643`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-motion.css:2-20`), so they do not exhibit the tumbling rectangle glitch.
- However, production **approval-waiting (permission)** indicators still reuse stepped spinning rings (`ws-ring-chase`) across three distinct surfaces:
  1. **Session Rail approval-waiting badge:** `.rail .hb.perm::after` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css:379-382`) — rotates an elliptical (`border-radius: 50%`) conic-gradient pseudo-element around production rectangular (`24x15` / `19x12`) badges (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.css#L223-L224`); the `22x22` square badge is a reference mockup size (`ai-docs/assets/mockups/261216/approval-binary-blink/index.html#L150-L154`).
  2. **Composer Agent HUD permission node:** `.hud-node[data-state="permission"]` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css:122-129`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-motion.css:14-18`) — uses the permission sweep ring with `ws-ring-chase` on a production `24x24` node (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css#L114`); the `32x32` HUD node is a reference mockup size (`ai-docs/assets/mockups/261216/approval-binary-blink/index.html#L408-L410`).
  3. **Workpanel rail-slot approval wait:** `.gal-dot...wait::after` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-workpanel.css:161-167`) — rotates a small circular conic-gradient ring with stepped `ws-ring-chase`.

Replacing rotation with a stationary stepped binary blink gives approval-waiting indicators an immediately distinct motion grammar from the blue running sweep, eliminates elliptical-over-rectangle distortion in the session rail, and removes the `.hbr` tumbling glitch from the `harness-badge-shading` reference mockup.

## Decisions

- **Scope across all 3 production approval-waiting spinning surfaces + mockup `.hbr` fix (`(5398)=a`):**
  - Replace the rotating ring animation with a stationary binary-blink indicator on all three production approval-waiting surfaces:
    1. Session Rail `.rail .hb.perm::after` (`dashboard-rail.css:379-382`)
    2. Composer Agent HUD `.hud-node[data-state="permission"]` (`dashboard-composer.css:122-129`, `dashboard-motion.css:14-18`)
    3. Workpanel rail slot `.gal-dot...wait::after` (`dashboard-workpanel.css:161-167`)
  - Keep the blue **running** SVG rounded-rectangle chase (`dashboard.tmpl#L642-L643`, `dashboard-motion.css:2-20`) unchanged as the active-execution motion grammar.
  - Leave already-static approval surfaces (`.rs.attn` row wash, rail approval chips, `.apcard`/`.apneed`/`.permwait`, overview permission dot, session-hire modal, daemon confirmation banner) and the pulsing companion messenger dot (`ws-wave8`) unchanged.
  - Fix the `.hbr` tumbling-border glitch in `ai-docs/assets/mockups/261216/harness-badge-shading/index.html:976-993` so its running/permission badge previews match production stationary-perimeter geometry.
- **Approved binary-blink variant — B1 (`(5402)=a`):**
  - Adopt **Variant B1 (Standard 1Hz binary ring blink)** from the approved visual comparison mockup: `ai-docs/assets/mockups/261216/approval-binary-blink/index.html` (landed on `develop` at `5a76092d714d28a2261986828438bcb3338a6144`).
  - Literal B1 CSS motion contract:
    ```css
    @keyframes ws-perm-blink {
      0%   { opacity: 1; }
      50%  { opacity: 0.18; }
      100% { opacity: 1; }
    }
    ```
    - Timing: `1.0s steps(1, end) infinite` (hard 1Hz binary switch, 50% ON at `opacity: 1` / 50% OFF dim track at `opacity: 0.18` so the perimeter stays anchored against borderless tonal surfaces).
    - Geometry follows the selected B1 variant in (5402), recorded in `4114ed1e58`. Use stationary rounded-rectangle rings matching the rail and HUD corners. For the Workpanel corner indicator, B1 specifies a circular 7px amber dot with a 1.5px card cutout halo (about 10×10 overall). This surface-specific detail follows the approved mockup (`approval-binary-blink/index.html:577-597`, auto-confirmed). The full slot ring belongs to rejected B4. Remove rotation from all three permission indicators.
    - Reduced motion: under `@media (prefers-reduced-motion: reduce)`, disable blink animation and render each stationary permission indicator at full static visibility (`animation: none; opacity: 1`).
  - *Rejected alternatives:*
    - Variant B2 (`1.3s steps(1,end)` double-pulse avionics beacon) — rejected in favor of B1 (`(5402)=a`).
    - Variant B3 (`0.85s steps(1,end)` full `1 ↔ 0` ON/OFF terminal cursor) — rejected in favor of B1's anchored 18% dim track (`(5402)=a`).
    - Variant B4 (`0.95s steps(1,end)` stationary ring + synchronized `5px`/`6px` corner dot) — rejected in favor of B1's restrained single-ring look (`(5402)=a`).
    - Keeping production spinning rings or fixing only `.hbr` in the mockup — rejected under `(5398)=a`.
- **Unread approval rows (auto-confirmed).** Preserve both indicators required by (5398). An unread row can also have a pending approval (`rail.js:812-814,861-867`, `dashboard.tmpl:643`). The more specific `.rail .rs.attn .hb::after` currently overrides the permission geometry (`dashboard-rail.css:404-408`). Give the static unread outline and blinking approval perimeter separate layers so the blink leaves the unread wash and outline steady.
- **Intake staging (`(5403)=ok`):** Stage as a single `todo/` ticket under Drain-First (`pref.drain-first-and-dogfood-batch-triage`).
- **Compatibility Tier:** **T0 (transparent — CSS/UI visual asset change only).** No MCP tool schema, API, or persisted store format changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Follow all matching repository manuals before editing:
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal tokens, dark `#141518` & light `#f3f3f0` theme parity, `prefers-reduced-motion` compliance)
  - `ai-docs/manuals/frontend-authoring.md` (CSS/asset build parity and composite-budget / animation rules — `opacity`-only stepped animation avoids layout/paint thrash)
  - `ai-docs/manuals/live-ui-workflow.md` (pure `assets/` CSS edits support live-source swap verification)
  - `ai-docs/manuals/performance.md` & `ai-docs/manuals/testing.md` (unified wait criteria, no fixed sleeps in Playwright checks)
  - `ai-docs/manuals/shipped-surface-boundary.md`
- Approved visual reference mockup: `ai-docs/assets/mockups/261216/approval-binary-blink/index.html` (Variant B1).
- Do NOT alter the blue running SVG rounded-rectangle chase animation (`dashboard.tmpl#L642-L643`, `dashboard-motion.css:2-20`) or the shared `ws-ring-chase` keyframe used by running sweeps (`agents-plugin-tool/internal/wswhiteboard/assets/page.css:464`).
- Preserve Squad Leader crown clearance on square `22x22` badges, compact/mini `19x12` child badge legibility, and both dark and light dashboard themes.

## Prior Decisions

- 199a8eade5 (2026-12-16, commit): "docs(mockups): add harness badge shading visual mockup (S0-S7)" — bearing: supports
- 5a76092d71 (2026-12-16, commit): "Pure visual mockup under ai-docs/assets/mockups/261216/approval-binary-blink/index.html (Chromium/Playwright dark+light verified)." — bearing: supports
- 2e1427204e (2026-12-11, commit): "Keep each infinite rail animation next to its same-fragment reduced-motion guard so the invariant checker can verify the split assets independently." — bearing: constrains
- 7b7c8fa59b (2026-12-08, commit): "Keep the rounded-square perimeter stationary and rotate only oversized conic sweeps inside separate masks." — bearing: supports
- 7d076d848d (2026-12-05, commit): "Reuse page.css cadence/keyframes and the currentColor six-segment SVG mask rather than keeping local border-arc rotations." — bearing: constrains
- 261116-bug-ws-dashboard-frontend-idle-and-switch-cost (2026-11-16, Result): "Source inventory identified infinite rail orbit/blink/approval, spin/pulse/Pi badges, composer busy spinner/caret, drawer skeleton, tracker query spinner and board-update sway." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-motion.css, dashboard-rail.css, dashboard-composer.css, dashboard-workpanel.css under agents-plugin-tool/internal/wsdashboard/assets/; ai-docs/assets/mockups/261216/harness-badge-shading/index.html |
| scope.surface | internal | Embedded dashboard CSS and reference HTML; no exported API signature changes |
| scope.new_public_symbol | no | CSS keyframe ws-perm-blink only; no public Go or MCP symbol |
| scope.new_type_contract | no | No type or signature changes in Phase 1 |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go; digital_motion_browser_test.go; composite_budget_browser_test.go |
| complexity.reuse_points | confirmed | dashboard-motion.css#L7-L18 stationary masks; approval-binary-blink/index.html#L305-L309 B1 opacity keyframe |
| complexity.side_effect_risk | moderate | dashboard-motion.css#L16-L18 shares HUD permission selectors with stopping-state execution rings |
| risk.correctness | moderate | Three selector families must retain geometry and full-opacity reduced-motion fallback |
| risk.fit | moderate | B1 Workpanel dot needs a clear halo in both layouts per ai-docs/assets/mockups/261216/approval-binary-blink/index.html#L577-L589 |
| risk.test | moderate | Live permission fixtures, dark/light captures and reduced-motion checks needed across three surfaces |
| risk.security_or_contract | low | Phase 1 changes CSS and reference HTML only; no protocol, persistence or permission authorization behavior |

## Phases

### Phase 1: Apply B1 1Hz binary blink to all 3 production approval-waiting surfaces and fix harness-badge-shading mockup .hbr glitch

1. **Shared B1 binary-blink keyframe (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-motion.css`):**
   - Add the B1 stepped keyframe (`ws-perm-blink`: `0% { opacity: 1; } 50% { opacity: 0.18; } 100% { opacity: 1; }`, driven at `1.0s steps(1, end) infinite`) and `@media (prefers-reduced-motion: reduce)` static fallback (`animation: none; opacity: 1`) without disturbing `ws-ring-chase` or running SVG sweeps. Split the HUD permission rules from the shared `[data-st="stopping"] .xring` selectors in `dashboard-motion.css:16-18` so Exec stopping keeps its current sweep. Retain pause guards and same-fragment reduced-motion overrides for each animated selector.

2. **Convert the 3 production approval-waiting surfaces:**
   - **Session Rail (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css:379-382`):** Replace `.rail .hb.perm::after`'s elliptical (`border-radius: 50%`) conic-gradient/radial-mask `ws-ring-chase` spinner with a stationary rounded-rectangle permission border matching the badge's corner radius (`24x15`, `19x12` and the `22x22` reference fixture) animated with B1 `ws-perm-blink 1.0s steps(1, end) infinite`. Separate the static unread outline from the blinking layer when `.rs.attn` and `.hb.perm` coexist. Ensure reduced-motion shows a crisp static ring.
   - **Composer Agent HUD (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css:122-129`, `dashboard-motion.css:14-18`):** Replace `.hud-node[data-state="permission"]`'s `ws-ring-chase` sweep with the stationary B1 rounded-rect ring (production `24x24` node per `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css#L114`, plus the `32x32` reference mockup scale per `ai-docs/assets/mockups/261216/approval-binary-blink/index.html#L408-L410`) using `ws-perm-blink 1.0s steps(1, end) infinite` and reduced-motion static ring.
   - **Workpanel rail slot (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-workpanel.css:161-167`):** Replace `.gal-dot...wait::after`'s rotating conic-gradient ring with the stationary B1 blinking circular dot (`~10x10` footprint with card cutout halo, matching vertical rail and 1-col horizontal strip layouts) using `ws-perm-blink 1.0s steps(1, end) infinite` and reduced-motion static state.

3. **Fix `.hbr` glitch in `harness-badge-shading` mockup (`ai-docs/assets/mockups/261216/harness-badge-shading/index.html:976-993`):**
   - Replace the tumbling non-square `.hbr` element rotation so running rings use stationary perimeter + sweep geometry (matching production) and any permission ring uses the stationary B1 binary blink.

4. **Verification:**
   - Update and run the existing motion assertions in `orbit_css_test.go`, `css_animation_invariant_test.go`, `testdata/digital-motion.browser.cjs` and `testdata/indicator-compositing.browser.cjs` under `agents-plugin-tool/internal/wsdashboard/`. Replace only the obsolete permission chase expectations. Add a combined `.rs.attn .hb.perm` fixture alongside `testdata/indicator-compositing.browser.cjs:52`. Verify that the wash and outline remain static through both blink states and that clearing unread leaves the approval indicator in place. Check both half-cycles of the computed 1s step animation, pause/resume, unchanged running and Exec stopping, and the compositing budget. Inspect the corrected shading mockup alongside production to verify a stationary perimeter through the running sweep and B1 permission blink without changing the shading recipes.
   - Capture Playwright screenshots (dark and light themes, plus `prefers-reduced-motion: reduce`) of the live dashboard rendering all three approval-waiting surfaces alongside a running badge, and perform a **side-by-side visual comparison** against Variant B1 in `ai-docs/assets/mockups/261216/approval-binary-blink/index.html` confirming:
     - Zero rotation (`animation-name` is `ws-perm-blink`, not `ws-ring-chase`/`ws-spin`) on all 3 permission surfaces.
     - Blue running badge still runs the unchanged SVG rounded-rect chase.
     - Check rail `24x15` and `19x12`, crown clearance, HUD `24x24` and the Workpanel `~10x10` dot and halo in both themes. Also exercise production CSS on `22x22` crowned rail and `32x32` HUD reference fixtures, without resizing production controls.
     - `prefers-reduced-motion: reduce` freezes all 3 permission surfaces at static `opacity: 1`.

### Result (9bd693248df4) - 2026-12-17

- Applied B1 to the rail and Agent HUD perimeters and the Workpanel dot in both layouts. The 1 Hz opacity step alternates between 1 and 0.18. Reduced motion keeps every indicator at full opacity. A separate outline keeps unread attention steady. Running and Exec stopping retain their sweeps. Only the clipped running arcs rotate in the shading mockup.
- Compatibility remains T0. The existing rail template, HUD and Workpanel state handlers still supply the same selectors. The shipped changes affect five CSS fragments and leave authorization, protocol and stored data unchanged.
- Chromium passed `TestDigitalMotionBrowser` and `TestIndicatorCompositingBrowser` across 66 compositor cases. The production fixture checked both blink plateaus and transitions at 0/499/500/999/1000 ms, unread clearing, pause and resume. Active paint took 3.956 ms over 10 seconds. Paused paint, updates and indicator callbacks were zero. Compared 18 temporary captures of the production fixture, shading preview and approved B1 in dark and light at 0 ms, 500 ms and reduced motion. All matched for badge sizes, crown clearance, HUD rings and both dot layouts. Removed the temporary captures after review.
- Frontend build and generated asset parity passed with one existing bundle size warning. Frontend verification passed 6,822 tests with six unrelated skips. Focused rail, Workpanel and animation tests and all three wait and platform guards passed. The browser fixture drains the shell and session layout queues before tracing and uses a static success specimen because successful Exec jobs leave the strip immediately.
- Lead independent full four-lens review of `4c7a574491..9bd693248d` returned `clear` in round 1 (`c9e9e8ed-01-findings.md`), with no candidate findings. Independent Chromium checks measured 3.91 ms active paint and zero paused paints.
- Four pre-existing Minor follow-ups remain separate. BASE-1 covers the live popover handler omitting both Workpanel dots from its pause list (`dashboard-rail-popovers.js:613`). The fixture checks explicit class application. BASE-2 through BASE-4 cover the crown drop shadow, retired voice LED keyframe and existing `:has()` selectors in `frontend-idle.test.js:87,149,283`. All three failures also reproduced on the base commit.
