---
title: "승인 대기(Permission) 스피너 3개 프로덕션 표면 B1 1Hz 바이너리 점멸 전환 및 목업 .hbr 글리치 수정"
related:
  261216-feat-harness-badge-shading-appearance-preset: related UI mockup (.hbr glitch in harness-badge-shading mockup)
---

# Transition production approval-waiting spinning rings to B1 1Hz binary blink and fix harness-badge-shading mockup .hbr glitch

## Background

During mockup review of `harness-badge-shading`, an entire rounded-rectangle border (`.hbr`) was observed rotating around a non-square rectangular badge (`ai-docs/assets/mockups/261216/harness-badge-shading/index.html:976-993`). Auditing the production dashboard CSS revealed:

- Production **running** badges already separate a stationary SVG rounded-rectangle perimeter from rotating sweep children (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:638-639`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-motion.css:2-20`), so they do not exhibit the tumbling rectangle glitch.
- However, production **approval-waiting (permission)** indicators still reuse stepped spinning rings (`ws-ring-chase`) across three distinct surfaces:
  1. **Session Rail approval-waiting badge:** `.rail .hb.perm::after` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css:379-382`) — rotates an elliptical (`border-radius: 50%`) conic-gradient pseudo-element around rectangular (`24x15` / `19x12`) and square (`22x22`) badges.
  2. **Composer Agent HUD permission node:** `.hud-node[data-state="permission"]` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css:122-129`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-motion.css:14-18`) — uses the permission sweep ring with `ws-ring-chase`.
  3. **Workpanel rail-slot approval wait:** `.gal-dot...wait::after` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-workpanel.css:161-167`) — rotates a small circular conic-gradient ring with stepped `ws-ring-chase`.

Replacing rotation with a stationary stepped binary blink gives approval-waiting indicators an immediately distinct motion grammar from the blue running sweep, eliminates elliptical-over-rectangle distortion in the session rail, and removes the `.hbr` tumbling glitch from the `harness-badge-shading` reference mockup.

## Decisions

- **Scope across all 3 production approval-waiting spinning surfaces + mockup `.hbr` fix (`(5398)=a`):**
  - Replace the rotating ring animation with a stationary binary-blink indicator on all three production approval-waiting surfaces:
    1. Session Rail `.rail .hb.perm::after` (`dashboard-rail.css:379-382`)
    2. Composer Agent HUD `.hud-node[data-state="permission"]` (`dashboard-composer.css:122-129`, `dashboard-motion.css:14-18`)
    3. Workpanel rail slot `.gal-dot...wait::after` (`dashboard-workpanel.css:161-167`)
  - Keep the blue **running** SVG rounded-rectangle chase (`dashboard.tmpl:638-639`, `dashboard-motion.css:2-20`) unchanged as the active-execution motion grammar.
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
    - Geometry: stationary rounded-rectangle ring matching each surface's corner radius (rail rectangular `24x15` / mini `19x12` / square `22x22` with Squad Leader crown clearance, HUD `24x24` / `32x32` node, Workpanel `~10x10` corner indicator) — no `rotate()` / `ws-ring-chase` on permission rings.
    - Reduced motion: under `@media (prefers-reduced-motion: reduce)`, disable blink animation and render the stationary permission ring at full static visibility (`animation: none; opacity: 1`).
  - *Rejected alternatives:*
    - Variant B2 (`1.3s steps(1,end)` double-pulse avionics beacon) — rejected in favor of B1 (`(5402)=a`).
    - Variant B3 (`0.85s steps(1,end)` full `1 ↔ 0` ON/OFF terminal cursor) — rejected in favor of B1's anchored 18% dim track (`(5402)=a`).
    - Variant B4 (`0.95s steps(1,end)` stationary ring + synchronized `5px`/`6px` corner dot) — rejected in favor of B1's restrained single-ring look (`(5402)=a`).
    - Keeping production spinning rings or fixing only `.hbr` in the mockup — rejected under `(5398)=a`.
- **Intake staging (`(5403)=ok`):** Stage as a single `todo/` ticket under Drain-First (`pref.drain-first-and-dogfood-batch-triage`).
- **Compatibility Tier:** **T0 (transparent — CSS/UI visual asset change only).** No MCP tool schema, API, or persisted store format changes.

## Constraints

- Follow all matching repository manuals before editing:
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal tokens, dark `#141518` & light `#f3f3f0` theme parity, `prefers-reduced-motion` compliance)
  - `ai-docs/manuals/frontend-authoring.md` (CSS/asset build parity and composite-budget / animation rules — `opacity`-only stepped animation avoids layout/paint thrash)
  - `ai-docs/manuals/live-ui-workflow.md` (pure `assets/` CSS edits support live-source swap verification)
  - `ai-docs/manuals/performance.md` & `ai-docs/manuals/testing.md` (unified wait criteria, no fixed sleeps in Playwright checks)
  - `ai-docs/manuals/shipped-surface-boundary.md`
- Approved visual reference mockup: `ai-docs/assets/mockups/261216/approval-binary-blink/index.html` (Variant B1).
- Do NOT alter the blue running SVG rounded-rectangle chase animation (`dashboard.tmpl:638-639`, `dashboard-motion.css:2-20`) or the shared `ws-ring-chase` keyframe used by running sweeps (`agents-plugin-tool/internal/wswhiteboard/assets/page.css:464`).
- Preserve Squad Leader crown clearance on square `22x22` badges, compact/mini `19x12` child badge legibility, and both dark and light dashboard themes.

## Phases

### Phase 1: Apply B1 1Hz binary blink to all 3 production approval-waiting surfaces and fix harness-badge-shading mockup .hbr glitch

1. **Shared B1 binary-blink keyframe (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-motion.css`):**
   - Add the B1 stepped keyframe (`ws-perm-blink`: `0% { opacity: 1; } 50% { opacity: 0.18; } 100% { opacity: 1; }`, driven at `1.0s steps(1, end) infinite`) and `@media (prefers-reduced-motion: reduce)` static fallback (`animation: none; opacity: 1`) without disturbing `ws-ring-chase` or running SVG sweeps.

2. **Convert the 3 production approval-waiting surfaces:**
   - **Session Rail (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css:379-382`):** Replace `.rail .hb.perm::after`'s elliptical (`border-radius: 50%`) conic-gradient/radial-mask `ws-ring-chase` spinner with a stationary rounded-rectangle permission border matching the badge's corner radius (`24x15`, `19x12`, `22x22`) animated with B1 `ws-perm-blink 1.0s steps(1, end) infinite`. Ensure reduced-motion shows a crisp static ring.
   - **Composer Agent HUD (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css:122-129`, `dashboard-motion.css:14-18`):** Replace `.hud-node[data-state="permission"]`'s `ws-ring-chase` sweep with the stationary B1 rounded-rect ring (`24x24` and `32x32` HUD scales) using `ws-perm-blink 1.0s steps(1, end) infinite` and reduced-motion static ring.
   - **Workpanel rail slot (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-workpanel.css:161-167`):** Replace `.gal-dot...wait::after`'s rotating conic-gradient ring with the stationary B1 binary-blink indicator (`~10x10` footprint with card cutout halo, matching vertical rail and 1-col horizontal strip layouts) using `ws-perm-blink 1.0s steps(1, end) infinite` and reduced-motion static state.

3. **Fix `.hbr` glitch in `harness-badge-shading` mockup (`ai-docs/assets/mockups/261216/harness-badge-shading/index.html:976-993`):**
   - Replace the tumbling non-square `.hbr` element rotation so running rings use stationary perimeter + sweep geometry (matching production) and any permission ring uses the stationary B1 binary blink.

4. **Verification:**
   - Run relevant Go asset/dashboard tests and frontend/CSS checks (including any composite-budget or browser tests touching dashboard rail/HUD/workpanel).
   - Capture Playwright screenshots (dark and light themes, plus `prefers-reduced-motion: reduce`) of the live dashboard rendering all three approval-waiting surfaces alongside a running badge, and perform a **side-by-side visual comparison** against Variant B1 in `ai-docs/assets/mockups/261216/approval-binary-blink/index.html` confirming:
     - Zero rotation (`animation-name` is `ws-perm-blink`, not `ws-ring-chase`/`ws-spin`) on all 3 permission surfaces.
     - Blue running badge still runs the unchanged SVG rounded-rect chase.
     - Crisp rounded-rect corner alignment on `24x15`, `19x12`, `22x22` (with crown), HUD `24x24`/`32x32`, and Workpanel `~10x10` indicator in both dark and light themes.
     - `prefers-reduced-motion: reduce` freezes all 3 permission surfaces at static `opacity: 1`.
