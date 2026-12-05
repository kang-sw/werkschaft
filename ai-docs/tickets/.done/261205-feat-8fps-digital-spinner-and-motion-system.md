---
title: "8fps 네이티브 디지털 스피너·링 모션 시스템 통일 (1A+2C+3D)"
related:
  261123-bug-ws-dashboard-webview-idle-cpu: "supersedes Decisions (1408)/(1411) and Verification check 3 per owner (2409)=a; retains Decision (1407) < 2% idle CPU/GPU target as a live constraint"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: d3b4ccd5b209ae6e
sage-review-design-reviewed: d3b4ccd5b209ae6e
completed: 2026-12-05
---

# 8fps Native Digital Spinner & Motion System Unification (1A+2C+3D)

## Background

Werkschaft's dashboard (`agents-plugin-tool/internal/wsdashboard/assets/`) and whiteboard (`agents-plugin-tool/internal/wswhiteboard/assets/`) accumulated 64 occurrences of `infinite` across 28 stylesheets (including `d-ov-spin` added on `develop`; counted with `rg -o infinite agents-plugin-tool/internal/wsdashboard/assets/*.css agents-plugin-tool/internal/wswhiteboard/assets/*.css`, and distinct matching paths). In macOS WKWebView / Metal profiling, continuous 60–120Hz smooth rotating and breathing animations — led by per-node `64×64` rotating conic-gradient pseudo-elements clipped under XOR masks (`.hud-ring::before`, `.xring::before`, `.hb .hbr::before`) — drove continuous compositor GPU load up to ~38.3% during active sessions.

The predecessor low-power branch (`impl/develop/perf-idle-gpu-low-power-css-raf-pacing`) has landed on `develop` at `219a35745`, halting the immediate compositor burn by freezing ambient pulses and legacy rotating conic rings to `animation: none`, stepping active spinners to `steps(6,end)`, adding `[hidden]` subtree animation-suppression guards, and introducing `agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go`. However, freezing the old conic rings leaves active agents and exec jobs without a cohesive live-motion language, retains the obsolete `64×64` XOR-masked conic ring CSS/DOM scaffolding, and leaves non-spinner active indicators split across ad-hoc timings.

This ticket rebases onto `develop` (`>= 219a35745`) to replace every retired continuous/conic indicator with a single, cohesive **8fps-native discrete CSS motion system** (`1A + 2C + 3D` plus harmonized Sec 4 tokens) built purely from CSS custom properties and `steps()` / `step-end` keyframes, with zero JS timers and zero `requestAnimationFrame` loops.

## Approved Visual Reference

- **Interactive HTML/CSS/SVG Workbench v2 (owner-settled `1A + 2C + 3D @ 8fps`):** `ai-docs/assets/mockups/261205/digital-spinner-restyle/index.html` (with companion `styles.css` and `app.js`, merged to `develop` at `5381653cf0ef56995b6c69a7f87bd0c6590fb8e6`).
- The approved combination is **Section 1 = `1A`** (Segmented Perimeter Chase), **Section 2 = `2C`** (Pure Static High-Contrast rail badges), **Section 3 = `3D`** (3-Block Micro-Pulse + 6-Segment Digital Ring hybrid), and **Section 4** harmonized discrete motion tokens at **`--fps: 8`**.
- Verification MUST capture live headless Chromium screenshots in both Dark and Light themes (covering `#agisland`/`#agpop` `.hud-node` states, `.xnode` exec HUD chip, session rail `.hb`/`.sbn`/`.ebn`/`.rs.attn`, `3D` inline spinners at 9–24px + horizontal 3-block working pills, Sec 4 indicators, and `[data-animation-paused]` / `prefers-reduced-motion: reduce` frozen active frames) and compare them side by side against `ai-docs/assets/mockups/261205/digital-spinner-restyle/index.html` configured to `1A · 2C · 3D @ 8 fps` (and `정지 (reduced-motion)`).

## Decisions

All user policy decisions are settled from whiteboard topic `digital-spinner-restyle` (counter floor `2401`):

### 1. Cadence & Power Architecture (`(2392)=a`, `(2393)=a`)
- **Decision:** Establish a unified **8fps-native discrete CSS motion token layer** anchored on `--fps: 8` with derived cadence and period tokens:
  - `--fps: 8` (primary ring/spinner/block cadence), `--fps-half: calc(var(--fps) / 2)` (`4fps`, voice/stepped frames), `--fps-slow: calc(var(--fps) / 4)` (`2Hz`, LED heartbeat, permission blink, block caret, lazy shimmer), `--fps-edge: calc(var(--fps) * 0.625)` (`5fps`, graph edge packet march).
  - Derived periods: `--T8: calc(8s / var(--fps))` (`1s`), `--T6: calc(6s / var(--fps))` (`0.75s`), `--T4: calc(4s / var(--fps))` (`0.5s`), `--Tslow: calc(1s / var(--fps-slow))` (`0.5s`), `--Tedge: calc(4s / var(--fps-edge))` (`0.8s`).
  - **100% genuine CSS `steps()` / `step-end` keyframes** for every infinite indicator animation; **zero JS timers** and **zero `requestAnimationFrame` loops** for indicator motion.
  - **Pause & reduced-motion semantics:**
    - Preserve `[hidden]` subtree zero-cost suppression (`:is([hidden], [hidden] *), :is([hidden], [hidden] *)::before, :is([hidden], [hidden] *)::after { animation: none !important; }`).
    - Honor `:root[data-animation-paused]`, `.rpop-motion-paused`, and `html.rpop-open` via `animation-play-state: paused !important;` (freezing active indicators on a visible active/tail frame). Because `animation-play-state` is not inherited and `dashboard-rail-popovers.js` applies `.rpop-motion-paused` to host elements (`.hb .hbr`, `.hud-ring`), pause rules MUST target descendants explicitly (e.g., `.rpop-motion-paused :is(.ws-ring-head, .ws-ring-tail)` and matching `html.rpop-open :is(...)` descendant selectors pinned in `usage-render-perf.test.js`, `(2410)` technical).
    - Honor `@media (prefers-reduced-motion: reduce)` (`(2404)` technical): freeze stepped SVG rings (`1A`) and `3D` spinners on a visible active/tail frame via `animation-play-state: paused !important;` (replacing `219a35745`'s `animation: none !important;` reduced-motion overrides wherever `animation: none` would hide the active ring tail or collapse visual affordance), and allow `animation: none !important;` only on indicators whose resting un-animated frame is already an explicit visible static state (e.g., solid status dot, visible caret, static dashed edge).
  - Rebase onto `develop` (`>= 219a35745`, where `perf-idle-gpu-low-power-css-raf-pacing` landed) and update `agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go` (`(2404)` technical) to permit ONLY the sanctioned discrete `steps(...)` / `step-end` motion rules, accept `animation-play-state: paused !important;` alongside visible-static `animation: none !important;` in reduced-motion blocks, permit stepped voice animations during active `recording` and `transcribing` (rejecting idle/`saturated`), and reject any regression to continuous interpolation or `64×64` conic/XOR-masked ring layers.
- **Rejected alternatives:**
  - Smooth 60–120Hz `linear` / `ease-in-out` infinite animations — drives continuous compositor load (~38.3% Metal GPU in WKWebView).
  - JS `setInterval` / `requestAnimationFrame` frame-stepping — wakes the main thread periodically and violates zero-JS-timer idle discipline.

### 2. Section 1 — Rounded-Square Harness & Exec Tile Rings: `1A` Segmented Perimeter Chase (`(2397)=a`)
- **Decision:** Replace all rounded-square active rings with **`1A` Segmented Perimeter Chase** across all three ring surfaces:
  - Agent Tree `#agisland` / `#agpop` `.hud-node` (`24×24`, `border-radius: 7px`, `18×18` emblem; `dashboard-hud.js`, `dashboard-composer.css`).
  - Exec HUD `.xnode` (`24×24`, `border-radius: 7px`; `dashboard-exec-hud.js`, `dashboard-exec-hud.css`).
  - Session Rail Lead badge `.hb` (`24×15`, ring overlay `28×19` `inset: -2px`, `r: 6.5px`) and child `.hb.sm` (`19×12`, ring overlay `23×16` `inset: -2px`, `r: 5.5px`), including `.hbr.kidorb` collapsed-child working rings (`dashboard.tmpl`, `dashboard.css`, `dashboard-rail.css`).
  - **Retire obsolete ring architecture:** completely remove all `64×64` rotating XOR-masked conic pseudo-elements and keyframes (`hud-spin`, `xh-spin`, `hbspin`, `hud-hold-breathe`, `hud-perm-pulse`, `xh-breathe`, `rail-nudge`, `-webkit-mask-composite: xor`, `mask: ... exclude` on `.hud-ring`, `.xring`, `.hb .hbr`, and the `@property --d-hud-ring-arc` / `--d-hud-ring-tip` conic gradient declarations).
  - **SVG perimeter overlay:** render a lightweight inline `<svg class="ws-ring-svg" viewBox="0 0 W H" aria-hidden="true">` with three `pathLength="80"` rounded `<rect>` tracks (`trk` static dim perimeter `opacity: .3`, `mv tail` `stroke-dasharray: 30 50; opacity: .5; animation-delay: calc(var(--ws-phase, 0ms) + var(--T8) * -6 / 8)`, and `mv head` `stroke-dasharray: 10 70; stroke-width: 2; animation-delay: var(--ws-phase, 0ms)`), animating `@keyframes ws-ring-chase { to { stroke-dashoffset: -80; } }` via `steps(8, end)` over `var(--T8)` (`8fps`) for `thinking` (`--ring-think`), `tool` / `running` (`--ring-tool`), and rail lead working (`--hb-ring`). Preserve existing `.hbr` / `.kidorb` / `.hud-ring` / `.xring` host class hooks so `rail.js`, `dashboard-animation.js`, and tests remain coherent; stamp deterministic phase continuity via `--ws-phase` custom property (`(2407)` technical) because CSS cannot add the `-6/8` tail offset onto an inherited inline `animation-delay`.
  - **Non-working states (low/zero cost):**
    - `holding`: static teal track (`opacity: 1`) + subtle static glow (`box-shadow`), 0 animation.
    - `permission` (`.hud-node[data-state="permission"]`, `.rail .hb.perm`): 2Hz `step-end` (`var(--Tslow)`) amber blink (`opacity: 1` ↔ `.3`) on the ring/outline (retiring `hud-perm-pulse` halo breathing and `rail-nudge` wobble).
    - `idle`: static dim/dashed perimeter (`opacity: .5; stroke-dasharray: 2.5 2.5`), 0 animation.
    - `failed` / `err`: static red perimeter (`opacity: 1` + subtle tint ring), 0 animation.
    - Exec `stopping`: 2Hz `step-end` (`var(--Tslow)`) red blink (`opacity: 1` ↔ `.3`), replacing continuous `xh-breathe`. Exec `ok`, `stopped`, `lost`, `nostart` remain static.
- **Rejected alternatives:**
  - `1B` (8-station LED pip) — single bright pip lacks directional tail readability in dense trees.
  - `1C` (4-corner 4fps brackets) — lower directional continuity for active work vs. perimeter chase.
  - `1D` (static ring + 2×2 corner pip) — micro corner pip competes with `.hud-badge`/`.hud-close`/`.xstop` corner controls.
  - Legacy `64×64` XOR-masked conic ring stepped to 8fps — retains per-node `64×64` compositor mask layer cost.

### 3. Section 2 — Session Rail Live Badges (`🤖 ×N` / `>_ ×N`): `2C` Pure Static High-Contrast (`(2398)=c`)
- **Decision:** Keep `.sbn` (`🤖 ×N`) and `.ebn` (`>_ ×N`) in `dashboard.tmpl` / `dashboard-rail-leads.css` **100% static high-contrast (0 animations, 0 GPU frames)**:
  - Retire `@keyframes sbn-breathe-soft`, its `animation:` declaration, and the `filter: drop-shadow(...)` glow on `.rail :is(.sbn, .ebn) .i`; rely on crisp static `--sbn-accent` (cyan) / `--ebn-accent` (amber) icons and bold `font-weight: 800` count subscripts (`.d-sbn-sub`, `.d-ebn-sub`).
  - Keep `.rs.attn` unread attention indicator and `.qdot` open-question dot pure static high-contrast per `2C` (retiring continuous `attn-breathe`, `attn-breathe-ring`, `attn-flash`, `attn-flash-ring` infinite breathing loops on `.rail .rs.attn::before` and `.rail .rs.attn .hb::after`, using a crisp static amber outline/wash so only working lead `.hb` rings use `1A` motion and `.hb.perm` uses 2Hz `step-end` blink).
- **Rejected alternatives:**
  - `2A` (static icon + 2Hz antenna pixel / terminal cursor) — adds unnecessary rail-wide tick updates when the lead `.hb` ring already signals live activity.
  - `2B` (2-step LCD opacity pulse) — still animates every subagent/exec badge continuously in the rail.
  - Legacy `sbn-breathe-soft` — 120Hz opacity interpolation with drop-shadow filter on every rail badge.

### 4. Section 3 — Inline Spinners (9px–24px): `3D` Micro-Block + 6-Segment Hybrid (`(2399)=d`)
- **Decision:** Standardize every inline spinner across dashboard and whiteboard onto **`3D` Hybrid**:
  - **Square icon/button/card slots (9px–24px):** render a crisp **6-segment digital ring** (6 discrete 44° arc segments with 16° gaps and stepped tail opacity `[1, .24, .24, .32, .5, .75]`, dim-segment floor `>= 0.24` for legibility on both Dark and Light surfaces at 9–12px) stepping via `steps(6, end)` over `var(--T6)` (`calc(6s / var(--fps))`).
    - Covers `.spin` (`11px` default, `10px` in `.sess`/`.activity`/`.brow .mk`), `.agp-act .spin` & `.tk-qspin` (`9px`), `.xbtn .xspinr` & `.wob-loading::before` (`10px`), `.wb-history-spin` & `.history-gap[data-loading] .gap-gutter::after` (`12–14px`), `.lg-spin` (`18px`), `.rs-spinner` (`18–24px`), and `.d-ov-status-dot[data-spinning="true"]::after`.
    - Implemented via a single lightweight `currentColor` CSS `mask-image` SVG data-URI (no `64×64` layer, no extra DOM nodes required for empty `<span class="spin">` / pseudo-element hosts) rotating at its exact element box size (`9–24px`).
    - **Standalone page self-containment (`(2405)` announced):** Because `login-gate` (`agents-plugin-tool/internal/wsdashboard/login_gate.go:60`, `assets/login-gate.tmpl:3`) inlines only `login-gate.css` + titlebar CSS and `companion-rig-studio` (`companion_rig_studio.go:121`, `assets/companion-rig-studio.tmpl:7`) inlines only `dashboard-companion-rig-studio.css` (neither loads `page.css` or `dashboard-motion.css`), both standalone sheets MUST include local fallback durations (`var(--T6, 0.75s)`, `var(--Tslow, 0.5s)`), local `@keyframes`, and local `3D` 6-segment SVG mask rules so `.lg-spin`, `.rs-spinner`, and `.rs-save-pulse` never resolve to `animation: none`.
    - Existing icon-button spinners that rotate an explicit SVG icon (`.wp-act-btn:disabled .wp-ic`, `.gwin .ia.busy .i`, `.gp-page .gact.busy .i`, `.gp-scan[data-scan="busy"] .gp-scan-ic .i`, `.hd-pop .hd-ibtn.hd-spin .i`, `.ep-ibtn.ep-spin .i`, `.board-audit[data-state="running"] .li`, `.wb-topic-audit[data-active] .i`, `.ibadge.busy .istop`) keep their icon glyph and rotate via the shared `steps(6, end)` at `var(--T6)`.
  - **Horizontal text pills / banners / inline working bars:** provide a reusable **3-block quantized pulse** (`.ws-spin-blocks` / 3 crisp `3×3` blocks in an `11×3` strip stepping `0 → 1 → 2 → 1` at `var(--T4)` `step-end` with dim-block floor `0.24`, zero JS) and wire it into horizontal working pills and inline status banners (e.g., composer working pill, delivery pending pill, whiteboard header/history loading pill) matching Section 5 of the approved mockup.
- **Rejected alternatives:**
  - `3A` (8-segment tick dial) — thinner ticks blur at 9–10px on non-HiDPI screens.
  - `3B` (3×3 / 2×2 dot matrix) — requires two distinct geometries across size breakpoints.
  - `3C` (vector Braille-8) — terminal aesthetic feels less cohesive inside compact material icon buttons and pills.

### 5. Section 4 — Harmonized Remaining Indicators (Technical Defaults across all 63+ Sites)
- **Decision:** Harmonize every remaining infinite indicator across `wsdashboard/assets/*.css` and `wswhiteboard/assets/*.css` onto the shared cadence tokens (eliminating every continuous `linear` / `ease` / `ease-in-out` infinite animation):
  - **Status dots (`(2408)` technical):**
    - Transient active-working / attention status dots (`.pulse`, `.xp-dot[data-st="running"]`, `.xp-foot .xlive::before`, `:is(#bgal, #conv-right-group) .gal-dot.sys[data-sys="workpanel"].wait::after` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-workpanel.css#L167-L169), `.rhc-dot`, `.rhc-live i`, `.tr-card .pulse`, `.hd-pop .hd-trace[data-on="true"] .hd-tdot`, `.wob-pulse`, `.wob-attempt-text::before`, `.gp-mode[data-mode="scanning"] .gp-mode-dot`, `.gp-page .wtsize.gp-wt-scan`, `.ws-cm-status-dot[data-state="buzz"|"approval"]`, `.rs-save-pulse`, `.tt-cmp .d-now::before`) use the **2Hz `step-end` digital LED heartbeat** (`var(--Tslow)`, `opacity: 1` ↔ `0.58` or `0.3`).
    - Always-present / ambient indicators (`.dc-grant-dot`, `.ep-trigger[data-state="on"] .ep-dot`, `.ep-st.ep-st-on::before`, `.b-dot`, `.hud-node.d-edge-hud-sync::after`, `.hud-folded.d-edge-hud-sync::after`) remain **pure static (`animation: none`)** so resting sessions stay at `0` compositor frames and uphold `261123-bug-ws-dashboard-webview-idle-cpu`'s `< 2%` idle target.
  - **Streaming carets (`.caret`, `.xout.live::after`):** `2Hz` `step-end` (`var(--Tslow)`) crisp block cursor (`opacity: 1` ↔ `0`).
  - **Voice active (`.cvox[data-state="recording"|"transcribing"]::after`, `[data-voice-span="listening"]::before`, `.cvox-cap[data-state="recording"|"transcribing"] .cvox-dot`):** stepped digital ring/dot (`var(--T4)` `step-end`) active **ONLY** while recording or transcribing (never while idle or `saturated`).
  - **Scan progress & lazy skeletons:**
    - Indeterminate progress bars (`.gp-scan[data-scan="busy"] .gp-scan-prog`, `.acc-pi-prog-bar.is-indeterminate`): quantized **6-block digital sweep** (`steps(6, end)` over `var(--T6)`).
    - Lazy loading skeletons (`.tr-card .skel i`, `.dskel i`, `.entry-body[data-lazy][data-loading]::before`): **2-step subtle shimmer** (`var(--Tslow)` `step-end`, `opacity: 1` ↔ `0.58`, retiring `wb-history-pulse` / `tr-sk` / `dash-pulse` continuous fades).
  - **Active graph edges & drag targets (`.wsv-mmd-svg .wsv-edge-active` / `wsv-edge-flow`, `.tr-card .rubber-path` / `tr-dash`, `.tr-card.dragging .dz-ok` / `tr-ready`):** `5fps` `steps(4, end)` (`var(--Tedge)`) crisp dashed packet march for active edges/rubber-band paths, and `2Hz` `step-end` (`var(--Tslow)`) for `.dz-ok` drop readiness during active drag.
  - **Board updated pill (`.oq-pill.board-updated`):** **static crisp accent highlight** (retire `@keyframes board-pill-sway` completely; zero continuous motion).

### 6. Compatibility Tier: T0 Transparent
- **Verdict:** **T0 transparent.** Changes touch only embedded frontend CSS, HTML templates, client-side SVG/DOM helpers, and Go/Chromium tests inside `agents-plugin-tool/internal/wsdashboard/` and `agents-plugin-tool/internal/wswhiteboard/`. Zero MCP tool schemas, `/mcp` hello fields, HTTP API shapes, SQLite/on-disk stores, tracker event types, or config/rsrc manifest fields change. Old and new binaries remain 100% interoperable.

### 7. Supersession of `261123-bug-ws-dashboard-webview-idle-cpu` (`(2409)=a`)
- **Decision:** Explicitly supersede `261123-bug-ws-dashboard-webview-idle-cpu` Decisions `(1408)` ("Every visible animation stays") and `(1411)` ("Rejected: replacing the ring with an SVG/border arc") as well as its pending Verification check 3 (side-by-side LOOK parity for legacy conic `hbspin`, `hud-spin-*`, `xh-spin`, `dash-spin`). Owner-settled `1A + 2C + 3D @ 8fps` (`(2392)=a`, `(2397)=a`, `(2398)=c`, `(2399)=d`) intentionally replaces those conic rings with `1A` SVG perimeter overlays and makes visible rail/board indicators (`.sbn`, `.ebn`, `.rs.attn`, `.qdot`, `.oq-pill.board-updated`) pure static. Retain `261123` Decision `(1407)` (`< 2%` idle CPU/GPU target and zero-frame quiescence when idle/hidden/paused) as a live constraint. `261123-bug-ws-dashboard-webview-idle-cpu` (whose two implementation phases already landed) is closed to `.done/` on the same branch with this supersession recorded in its resolution.
- **Rejected alternatives:**
  - Keeping `261123` open in `ready/` with an Edition voiding Verification check 3 — unnecessary once both implementation phases have landed and check 3 is superseded.
  - Preserving `261123` Decisions `(1408)`/`(1411)` — directly conflicts with owner decisions `(2397)=a` (`1A`) and `(2398)=c` (`2C`).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)

- **Implementation Conventions (read manuals before editing covered paths):**
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, Dark/Light `--wb-*` tokens, visual parity with mockup)
  - `ai-docs/manuals/performance.md` (zero forced layout/reflow, zero JS timers/rAF for indicator motion, compositor/GPU budget)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, zero flaky sleeps)
  - `ai-docs/manuals/release-compatibility.md` (confirm T0 frontend-only boundary)
  - `ai-docs/manuals/shipped-surface-boundary.md` (ensure no repo-local leaks into shipped strings/assets)
  - `ai-docs/manuals/frontend-typescript.md` (if any TypeScript module under `agents-plugin-tool/frontend/` is touched, rebuild generated assets cleanly)
- **Branch coordination (`(2404)`):** Rebase onto `develop` (`>= 219a35745`, where `impl/develop/perf-idle-gpu-low-power-css-raf-pacing` landed) before editing so changes cleanly extend its `css_animation_invariant_test.go`, `[hidden]` guards, and updated browser/unit tests without merge conflicts.
- **File size & hygiene (`(2402)` announced):** Keep every newly created or modified non-exempt source file strictly under `40,960 B` (`40 KiB`), LF-only. Pre-existing exempt >40 KiB files touched by this ticket — `dashboard.tmpl` (`170,472 B`), `dashboard.css` (`55,995 B`), and `ws-view.css` (`81,016 B`) — are handled conservatively: place new shared cadence tokens (`--fps`, `--T*`, shared `@keyframes`) in `wswhiteboard/assets/page.css` (`16,924 B`, loaded across whiteboard and dashboard) and new dashboard ring/spinner motion rules in a dedicated `wsdashboard/assets/dashboard-motion.css` (registered in `pages.go` and `css_collision_test.go`), remove retired rules from `dashboard.css`, `dashboard-composer.css`, `dashboard-exec-hud.css`, `dashboard-rail.css`, `dashboard-rail-leads.css`, and `ws-view.css` so `dashboard.css` and `ws-view.css` shrink (`net <= 0 B`), and keep the `dashboard.tmpl` addition limited to a single compact `{{define "hbr-svg"}}` helper (`< 600 B` net). Never edit `.gitattributes`.
- **CSS class collision safety:** Every new class name introduced across `dashboard-motion.css` or `page.css` must respect module prefixes so `TestCSSClassesDoNotCollideAcrossModules` passes without exceptions.
- **Zero JS animation timers:** Do NOT add `setInterval`, `setTimeout`, or `requestAnimationFrame` loops to drive spinner or ring frames; `dashboard-animation.js` may only stamp static `--ws-phase` / `animation-delay` phase alignment on mount/update (updated to match `--T8` / `--T6` periods, removing stale `holding`/`permission` entries from `ANIMATION_PERIOD_MS`, `(2407)`) with zero recurring timers.
- **Out of scope:**
  - Finite one-shot arrival/feedback animations (`wb-flash`, `wb-flash-panel`, `wb-log-arrival`, `conv-entry-flash`, `bc-flash`, `ibadge-rise`, `agp-in`, `tk-fold-in`, `gp-toast-in`, `ucmd-pop-in`, `ws-krow-jump`, `d-motion-shake`, etc.).
  - Hold-to-confirm gesture progress animations (`d-hold-radial`, `d-hold-bar`, `acc-hold-bar`, `cs-hold-bar`, `ec-hold-progress`).
  - 3D WebGL/VRM companion and gallery terrace render loops (governed separately by `performance.md` and `perf-idle-gpu-low-power-css-raf-pacing`).

## Prior Decisions

- 03fd4f982 (2026-12-05, commit): "Compositor-only #agisland sync pulse via static pseudo-element glow + opacity/transform keyframes gated on both prefers-reduced-motion and :root[data-animation-paused], keeping dashboard.css L341 v..." — bearing: constrains
- 0459e7e7a (2026-12-05, commit): "Owner approved shared navigation and Conversation launcher parity in (2366)=a and whole-page close/drag parity in (2367)=a; retain T0 frontend-only compatibility and existing v1/v2 storage formats." — bearing: constrains
- 5381653cf (2026-12-05, commit): "Sub Lead interactive mockup v2 for digital-spinner-restyle (3 files under ai-docs/assets/mockups/261205/digital-spinner-restyle/)." — bearing: supports
- 5649a9410 (2026-12-05, commit): "Section 3 dim floor raised from .12-.14 to .24" — bearing: supports
- fd808072c (2026-11-21, commit): "UI/UX peer branch (owner-approved (55)=a): deterministic clock-phase spinner animation delays and keyed HUD reconciliation to stop ring jitter on SSE tree updates." — bearing: constrains
- 261126-feat-ws-dashboard-conv-extra-motion-live-engine (2026-11-26, Decisions): "Automatically honor window.matchMedia('(prefers-reduced-motion: reduce)') and document.visibilitychange (pausing/canceling rAF immediately when hidden or reduced-motion is enabled)." — bearing: constrains
- 261123-bug-ws-dashboard-webview-idle-cpu (2026-11-23, Decisions (1407)/(1408)/(1411)): "Idle CPU/GPU target < 2% (1407); visible animations stay (1408); rejected SVG/border arc ring replacement (1411)." — bearing: constrains (1407); supersedes (1408)/(1411) and Verification check 3 per owner (2409)=a

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsdashboard/assets/*.css, dashboard.tmpl, dashboard-hud.js, dashboard-exec-hud.js, wswhiteboard/assets/page.css and page-stream.css |
| scope.surface | cross-module | shared whiteboard CSS is composed into dashboard pages; agents-plugin-tool/internal/wsdashboard/pages.go#L661 |
| scope.new_public_symbol | no | no exported Go symbol or external API addition planned |
| scope.new_type_contract | no | CSS tokens and internal SVG helpers; no new type or signature specified |
| scope.test_surface | new-files | Phase 3 adds digital-motion browser verification (including standalone login-gate and rig-studio assertions) and updates `css_animation_invariant_test.go` (landed at `219a35745`) |
| complexity.reuse_points | confirmed | dashboard-animation.js phase clock and HUD_ANIMATION_STATE_KEY in dashboard-hud.js read; mockup styles.css tokens and SVG tracks read |
| complexity.side_effect_risk | high | shared CSS changes affect dashboard and whiteboard pause, hidden, reduced-motion, and active state rendering |
| risk.correctness | high | per-state SVG replacement, `--ws-phase` tail offset, standalone sheet fallbacks, and pause/reduced-motion visibility must hold simultaneously |
| risk.fit | moderate | must reconcile `css_animation_invariant_test.go` (`219a35745`) rules and `css_collision_test.go` module ownership |
| risk.test | high | Chromium CDP captures measure update cadence and main-thread Paint self-time; macOS hardware telemetry validates WKWebView Metal GPU |
| risk.security_or_contract | moderate | CSS/DOM selector contracts are pinned in `orbit_css_test.go`, `rail_kid_busy_test.go`, `rail_test.go`, `css_collision_test.go`, `frontend-idle.test.js`, `usage-render-perf.test.js`, `testdata/spinner-phase.test.cjs`, and `testdata/rail-attention.test.cjs`; no wire or storage change |

## Phases

### Phase 1: Shared 8fps Cadence Token Layer, `1A` SVG Perimeter Rings & `2C` Static Rail Badges

Introduce the shared `--fps: 8` discrete CSS motion token layer, retire all `64×64` XOR-masked rotating conic rings (`hud-spin`, `xh-spin`, `hbspin`) in favor of `1A` lightweight rounded-rect SVG perimeter overlays, and finalize `2C` pure static high-contrast rail badges (`.sbn`/`.ebn`/`.rs.attn`/`.qdot`).

- **Scope:**
  - Define shared cadence custom properties (`--fps: 8`, `--fps-half`, `--fps-slow`, `--fps-edge`, `--T8`, `--T6`, `--T4`, `--Tslow`, `--Tedge`) and shared discrete `@keyframes` (`ws-ring-chase`, `ws-step-rot`, `ws-led-blink`, `ws-led-dim`, `ws-caret-blink`, `ws-edge-march`, `ws-block-0/1/2`) in `agents-plugin-tool/internal/wswhiteboard/assets/page.css`, plus ring color tokens (`--hb-ring`, `--ring-think`, `--ring-tool`, `--ring-hold`, `--ring-perm`, `--ring-fail`, `--ring-idle`) harmonized for both Dark and Light themes matching the approved mockup.
  - Add `agents-plugin-tool/internal/wsdashboard/assets/dashboard-motion.css` (registered in `agents-plugin-tool/internal/wsdashboard/pages.go` and `css_collision_test.go`) to host the `1A` SVG perimeter ring styles, `[data-animation-paused]` / `.rpop-motion-paused` / `prefers-reduced-motion: reduce` frozen-frame rules, and `3D` spinner primitives (keeping `dashboard.css` shrinking rather than growing).
  - Replace the `64×64` XOR-masked conic pseudo-elements on all three ring hosts with lightweight inline SVG perimeter overlays (`pathLength="80"` `<rect>` for `.ws-ring-trk`, `.ws-ring-tail`, `.ws-ring-head` stepping via `steps(8, end)` over `var(--T8)`):
    - **Agent Tree (`.hud-node`):** update `dashboard-hud.js` (`hudBuildNode`, `hudUpdateNode`, `HUD_ANIMATION_STATE_KEY`) and `dashboard-composer.css` to render a `24×24` (`r=7`) SVG overlay inside `.hud-ring`, retiring `@property --d-hud-ring-arc`, `@property --d-hud-ring-tip`, `hud-spin`, `hud-hold-breathe`, `hud-perm-pulse`, and XOR mask rules. Implement `holding` (static teal + subtle glow), `permission` (`2Hz` `step-end` amber blink), `idle` (static dashed dim), and `failed` (static red).
    - **Exec HUD (`.xnode`):** update `dashboard-exec-hud.js` and `dashboard-exec-hud.css` to render the same `24×24` (`r=7`) SVG overlay inside `.xring` for `[data-st="running"]`, retiring `xh-spin` and `xh-breathe` (`[data-st="stopping"]` uses `2Hz` `step-end` red blink; `ok`/`failed`/`stopped`/`lost`/`nostart` remain static).
    - **Session Rail Lead Badge (`.hb` / `.hb.sm` / `.hbr.kidorb`):** update `dashboard.tmpl` (`rrow` partial + reusable `hbr-svg` helper), `dashboard.css`, `dashboard-rail.css`, and `dashboard-animation.js` to render a `28×19` (`r=6.5`) SVG overlay inside `.hb .hbr` (and `23×16` `r=5.5` for `.hb.sm .hbr`), preserving `class="hbr"` and `class="hbr kidorb"` selectors, retiring `hbspin`, `rail-nudge`, and XOR mask rules. Update `.rail .hb.perm` to `2Hz` `step-end` amber blink.
  - Finalize `2C` Pure Static High-Contrast rail badges in `dashboard-rail-leads.css` and `dashboard-rail.css`: retire `@keyframes sbn-breathe-soft`, remove `filter: drop-shadow(...)` on `.rail :is(.sbn, .ebn) .i`, set crisp static accent + `font-weight: 800` counts on `.d-sbn-sub`/`.d-ebn-sub`, and retire continuous `attn-breathe`/`attn-breathe-ring`/`attn-flash`/`attn-flash-ring` infinite loops on `.rs.attn` in favor of static high-contrast amber attention outline/wash and static `.qdot`.
  - Update phase-sync periods in `dashboard-animation.js` (`ANIMATION_PERIOD_MS`) to align with `--T8` (`1000ms` for `thinking`/`tool`/`hbr`/`xring`) and `--T6` (`750ms` for `spin`), removing stale `holding: 1800` and `permission: 1150` entries (`(2407)`), with zero recurring JS timers. Stamp deterministic phase alignment on `.hbr` / `.hud-ring` / `.xring` hosts as the `--ws-phase` CSS custom property (e.g., `el.style.setProperty("--ws-phase", (-phase).toFixed(1) + "ms")`) so `.ws-ring-head` (`animation-delay: var(--ws-phase, 0ms)`) and `.ws-ring-tail` (`animation-delay: calc(var(--ws-phase, 0ms) + var(--T8) * -6 / 8)`) stay phase-aligned across remounts without losing the `-6/8` tail offset.
- **Verification:**
  - Before editing any retired selector or keyframe, grep all Go and Node/CJS tests under `agents-plugin-tool/internal/wsdashboard/` and `wswhiteboard/` (`(2406)`). Update all known pinned assertions in the same change: `orbit_css_test.go`, `rail_kid_busy_test.go`, `rail_test.go` (empty `<span class="hbr"></span>` check), `css_collision_test.go` (verbatim `:root[data-animation-paused]` list), `frontend-idle.test.js` (`.hb .hbr::before`, `hbspin`), `usage-render-perf.test.js`, `testdata/spinner-phase.test.cjs`, `testdata/rail-attention.test.cjs`, and `testdata/edge-badges.browser.cjs`.
  - `go test -race ./internal/wsdashboard -run '^(TestCSSClassesDoNotCollideAcrossModules|TestRailHarnessIcon|TestRailUnreadAttentionCSS|TestRailSubagentIconCSSContract|TestRailMarkup|TestRailBurstReadsOnlyNamedSessionAndKeepsTrailingPass|TestRail)'` and the corresponding Node/CJS unit tests (`frontend-idle.test.js`, `usage-render-perf.test.js`, `testdata/spinner-phase.test.cjs`, `testdata/rail-attention.test.cjs`).
  - `go test -race ./internal/wswhiteboard/...` confirming shared `page.css` tokens break zero whiteboard tests.

### Result (411fc09e2) - 2026-12-05

- **Landed:**
  - Added `--fps: 8`, derived cadence/period tokens (`--T8`, `--T6`, `--T4`, `--Tslow`, `--Tedge`), Dark/Light ring color tokens, `--ws-spin-ring-mask`, and shared discrete `@keyframes` in `agents-plugin-tool/internal/wswhiteboard/assets/page.css`.
  - Created `agents-plugin-tool/internal/wsdashboard/assets/dashboard-motion.css` (registered in `pages.go` and `css_collision_test.go`) hosting `1A` SVG perimeter ring overlays, descendant-aware pause/reduced-motion rules, and `3D` spinner primitives.
  - Replaced all `64×64` XOR-masked conic pseudo-elements across `#agisland`/`#agpop` `.hud-node`, Exec HUD `.xnode`, and Session Rail `.hb`/`.hb.sm`/`.hbr.kidorb` with `1A` `pathLength="80"` inline SVG perimeter overlays stamped via `--ws-phase`; retired `@property --d-hud-ring-arc`/`--d-hud-ring-tip`, `hud-spin`, `xh-spin`, `hbspin`, `hud-hold-breathe`, `hud-perm-pulse`, `xh-breathe`, and `rail-nudge`.
  - Finalized `2C` static high-contrast rail badges (`.sbn`, `.ebn`, `.rs.attn`, `.qdot`), retiring `sbn-breathe-soft`, `attn-*`, and `drop-shadow(...)`, and fixed the Home narrow-rail `animation-play-state: running !important` pause trap in `dashboard-home-rail.css`.
  - Updated `dashboard-animation.js` `ANIMATION_PERIOD_MS` (`thinking`/`tool`/`hbr`/`xring`: `1000`, `spin`: `750`) and aligned pinned Go/Node/Chromium tests.
- **Verification:**
  - `go -C agents-plugin-tool test -race ./internal/wsdashboard -run '^(TestCSSClassesDoNotCollideAcrossModules|TestDashboardAssetSourceAssembly|TestRail|TestOrbit)'`: PASS (38.19s).
  - `go -C agents-plugin-tool test -race ./internal/wswhiteboard/...`: PASS (334.56s).
  - Node suites (`frontend-idle.test.js`, `usage-render-perf.test.js`, `testdata/spinner-phase.test.cjs`, `testdata/rail-attention.test.cjs`, `testdata/loaf-hotfix.test.cjs`): PASS.
  - Chromium `TestHUDOrgChartBrowser`, `TestRailHoverUpdatesBrowser`, `TestRailRowMetaBrowser`: PASS.

### Phase 2: `3D` Hybrid Inline Spinners (9px–24px) & Harmonization of All Remaining Motion Sites

Upgrade all square inline spinners and horizontal working pills to the `3D` hybrid design and migrate all remaining active indicator animations across `wsdashboard/assets` and `wswhiteboard/assets` onto the unified `--fps: 8` discrete `steps()` / `step-end` token layer.

- **Scope:**
  - **Square `3D` 6-segment digital ring (9px–24px):** replace border-arc CSS spinners with the crisp 6-segment `currentColor` SVG-masked digital ring (`dim floor >= 0.24`, rotating via `steps(6, end)` over `var(--T6)`) across:
    - `dashboard.css` / `dashboard-motion.css`: `.spin` (`11px`, `10px` compact, `9px` in `.agp-act .spin`),
    - `tracker.css`: `.tk .tk-qspin` (`9px`),
    - `dashboard-exec-hud.css`: `.xbtn .xspinr` (`10px`),
    - `dashboard-onboarding.css`: `.wob-loading::before` (`10px`),
    - `dashboard-overview-agents.css`: `.d-ov-status-dot[data-spinning="true"]::after`,
    - `login-gate.css`: `.lg-spin` (`18px`) — self-contained with local `var(--T6, 0.75s)` fallback, local `@keyframes`, and local `3D` 6-segment SVG mask because `login-gate.tmpl` does not load `page.css` or `dashboard-motion.css` (`(2405)`),
    - `dashboard-companion-rig-studio.css`: `.rs-spinner` (`18–24px`) — self-contained with local `var(--T6, 0.75s)` / `var(--Tslow, 0.5s)` fallbacks, local `@keyframes`, and local `3D` 6-segment SVG mask because `companion-rig-studio.tmpl` does not load `page.css` or `dashboard-motion.css` (`(2405)`),
    - `wswhiteboard/assets/page-stream.css`: `.wb-history-placeholder > .wb-history-spin` (`14px`) and `.history-gap[data-loading] .gap-gutter::after` (`12px`).
  - **Icon-button spinners (`steps(6, end)` at `var(--T6)`):** harmonize `.ibadge.busy .istop` (`dashboard-composer.css`), `.wp-act-btn:disabled .wp-ic` (`dashboard-workpanel.css`), `.gwin .ia.busy .i` (`dashboard-git.css`), `.gp-page .gact.busy .i` & `.gp-scan[data-scan="busy"] .gp-scan-ic .i` (`dashboard-gitpage.css`), `.hd-pop .hd-ibtn.hd-spin .i` (`dashboard-holders.css`), `.ep-ibtn.ep-spin .i` (`dashboard-ephemeral.css`), and `.board-audit[data-state="running"] .li` / `.wb-topic-audit[data-active] .i` (`dashboard-board-audit.css`) onto the shared `var(--T6) steps(6, end)` timing.
  - **Horizontal `3D` 3-block quantized pulse:** add reusable 3-block CSS/SVG component (`.ws-spin-blocks`, `11×3` crisp blocks stepping `var(--T4) step-end` with `0.24` dim floor) and adopt it in horizontal text working pills/banners (composer working/delivery status pill in `dashboard-composer-status.js` / `dashboard-composer-delivery.js` and whiteboard header/inline loading banners where horizontal text pills render alongside a spinner).
  - **Harmonize all remaining Sec 4 indicators across `wsdashboard/assets/*.css` and `wswhiteboard/assets/*.css`:**
    - **Status dots (`(2408)`):** migrate transient active live-working/attention dots (`.pulse`, `.xp-dot[data-st="running"]`, `.xp-foot .xlive::before`, `:is(#bgal, #conv-right-group) .gal-dot.sys[data-sys="workpanel"].wait::after` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-workpanel.css#L167-L169), `.rhc-dot`, `.rhc-live i`, `.tr-card .pulse`, `.hd-pop .hd-trace[data-on="true"] .hd-tdot` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-holders.css#L123-L124), `.wob-pulse`, `.wob-attempt-text::before`, `.gp-mode[data-mode="scanning"] .gp-mode-dot` / `.gp-page .wtsize.gp-wt-scan` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-gitpage.css#L95-L144), `.ws-cm-status-dot[data-state="buzz"|"approval"]`, `.rs-save-pulse` [with local `var(--Tslow, 0.5s)` fallback per `(2405)`], `.tt-cmp .d-now::before`) to `2Hz` `step-end` (`var(--Tslow)`). Keep always-present ambient indicators (`.dc-grant-dot`, `.ep-trigger[data-state="on"] .ep-dot`, `.ep-st.ep-st-on::before`, `.b-dot`, `.hud-node.d-edge-hud-sync::after`, `.hud-folded.d-edge-hud-sync::after`) pure static (`animation: none`) so resting sessions stay at `0` compositor frames.
    - **Streaming carets:** `.caret` (`dashboard-conversation.css`) and `.xout.live::after` (`dashboard-exec-hud.css`) -> `var(--Tslow) step-end` (`2Hz` crisp block blink).
    - **Voice active:** `dashboard-voice.css` (`.cvox[data-state="recording"|"transcribing"]::after`, `[data-voice-span="listening"]::before`, `.cvox-cap[data-state="recording"|"transcribing"] .cvox-dot`) -> stepped `var(--T4) step-end` digital pulse ONLY while actively recording or transcribing; zero animation when idle or `saturated`.
    - **Scan progress & lazy skeletons:** `.gp-scan[data-scan="busy"] .gp-scan-prog` (`dashboard-gitpage.css`) & `.acc-pi-prog-bar.is-indeterminate` (`dashboard-settings-account.css`) -> quantized 6-block sweep (`var(--T6) steps(6, end)`); `.dskel i` (`dashboard-git.css`), `.tr-card .skel i` (`dashboard-settings-tiers.css`), and `.entry-body[data-lazy][data-loading]::before` (`wswhiteboard/assets/page-stream.css`) -> 2-step subtle shimmer (`var(--Tslow) step-end`).
    - **Active graph edges & drag readiness:** `.wsv-mmd-svg .wsv-edge-active` (`wswhiteboard/assets/ws-view.css`) and `.tr-card .rubber-path` (`dashboard-settings-tiers-graph.css`) -> `5fps` `steps(4, end)` (`var(--Tedge)`) crisp dashed packet march; `.tr-card.dragging .dz-ok` -> `var(--Tslow) step-end`.
    - **Board updated pill:** `.oq-pill.board-updated` (`wswhiteboard/assets/page-sticky.css`) -> static crisp accent highlight; completely remove `@keyframes board-pill-sway`.
  - **Unified pause & reduced-motion freeze (`(2404)`, `(2410)`):** verify every stylesheet with an active infinite animation honors `[hidden]` (`animation: none !important`), `:root[data-animation-paused]` / `.rpop-motion-paused` / `html.rpop-open` (`animation-play-state: paused !important;` freezing on a visible active/tail frame, targeting `.ws-ring-head` / `.ws-ring-tail` descendants under `.rpop-motion-paused` and `html.rpop-open` since `animation-play-state` does not inherit from host elements), and `@media (prefers-reduced-motion: reduce)` (`animation-play-state: paused !important;` on stepped rings and `3D` spinners so the active tail/frame stays visible — removing `219a35745`'s `animation: none !important;` reduced-motion overrides where they would hide the ring tail — or `animation: none !important;` only on indicators whose resting un-animated frame is already a visible static state).
- **Verification:**
  - `go test -race ./internal/wsdashboard/... ./internal/wswhiteboard/...` (updating any affected unit/CSS assertions in `wsdashboard` and `wswhiteboard`, including `status-badges.test.cjs` / `recap_display_test.go` / `settings_test.go`).
  - Verify `wc -c` confirms every newly created or modified non-exempt file stays `< 40,960 B`, `dashboard.css` and `ws-view.css` have `net <= 0 B` growth, and `dashboard.tmpl` (pre-existing `170,472 B` exempt template) grows by `< 600 B` (`(2402)`).

### Result (7d076d848) - 2026-12-05

- **Landed:**
  - Converted every square inline spinner (9–24px: `.spin`, `.tk-qspin`, `.xspinr`, `.wob-loading::before`, `.d-ov-status-dot[data-spinning="true"]::after`, `.wb-history-spin`, `.history-gap[data-loading] .gap-gutter::after`, plus self-contained standalone `login-gate.css` `.lg-spin` and `dashboard-companion-rig-studio.css` `.rs-spinner` with local masks, `@keyframes`, and `var(--T6, 0.75s)`/`var(--Tslow, 0.5s)` fallbacks) to the `3D` 6-segment SVG-masked ring (`var(--T6) steps(6, end)`, dim floor `>= 0.24`), and reset `-webkit-mask: none; mask: none;` on `.clive .activity[data-motion-fallback="1"] .spin`.
  - Implemented `.ws-spin-blocks` solely in `page.css` (avoiding cross-module CSS class collisions), added `animationSpinBlocks()` in `dashboard-animation.js`, wired horizontal 3-block working/delivery/history pills in `dashboard-composer-status.js`, `dashboard-composer-delivery.js`, and `wswhiteboard/assets/stream.js`, and added `.ws-spin-blocks` pause handling in `dashboard-rail-popovers.js` (`85,379 B`, `-47 B` net shrink).
  - Harmonized all Sec 4 active indicators (status dots, carets, active voice recording/transcribing/listening, scan sweeps, lazy skeletons, graph edge/rubber-band march, drag target readiness) onto discrete `steps()`/`step-end` cadence tokens, kept always-present ambient dots static, retired `@keyframes board-pill-sway`, and unified `[hidden]`/`:root[data-animation-paused]`/`.rpop-motion-paused`/`html.rpop-open`/`prefers-reduced-motion: reduce` guards (using `[class~="..."]` in `dashboard-motion.css` for whiteboard-owned classes).
- **Verification:**
  - Scoped `wsdashboard` `-race` (`TestCSSClassesDoNotCollideAcrossModules|TestDashboardAssetSourceAssembly|TestPageViewAgents|TestSettings|TestOverview|TestRecap|TestStatusBadges|TestRail|TestOrbit|TestEdgeBadges`): PASS (24.19s).
  - `go -C agents-plugin-tool test -race ./internal/wswhiteboard/...`: PASS (269.45s).
  - Node/CJS suites (`frontend-idle.test.js`, `frontend-mockup-idle.test.js`, `frontend-loaf-phase2.test.js`, `frontend-voice-phase5.test.js`, `usage-render-perf.test.js`, `testdata/spinner-phase.test.cjs`, `testdata/status-badges.test.cjs`, `testdata/rail-attention.test.cjs`, `testdata/loaf-hotfix.test.cjs`): 126/126 PASS.
  - File-size budgets verified: all non-exempt files `< 40,960 B`, `dashboard.css` (`53,297 B <= 55,887 B`), `ws-view.css` (`80,944 B <= 80,985 B`), `dashboard.tmpl` (`171,060 B`, `+588 B < 600 B`).

### Phase 3: CSS Low-Power Invariant Gate, Chromium Visual Parity & Metal GPU Sanity Verification

Harden the automated CSS low-power invariant test suite against continuous animations and legacy `64×64` conic/XOR rings, run full Dark & Light Chromium visual parity and pause/reduced-motion browser tests, and confirm Metal/compositor GPU regression budget.

- **Scope:**
  - Update `agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go` (landed on `develop` at `219a35745`, `(2404)`) to enforce all motion-system invariants across `wsdashboard/assets/*.css` and `wswhiteboard/assets/*.css`:
    - **Zero continuous infinite animations:** every rule containing `infinite` MUST appear in the explicit sanctioned allowlist AND use a discrete timing function (`steps(...)` or `step-end`) — rejecting `linear`, `ease`, `ease-in`, `ease-out`, `ease-in-out`, or `cubic-bezier(...)`.
    - **Zero legacy `64×64` conic/XOR ring layers:** assert that `hud-spin`, `xh-spin`, `hbspin`, `sbn-breathe-soft`, `board-pill-sway`, and `64px` rotating conic/XOR-masked pseudo-elements on `.hud-ring`, `.xring`, and `.hbr` do not exist anywhere in `wsdashboard/assets` or `wswhiteboard/assets`.
    - **Pause & reduced-motion coverage:** assert every stylesheet carrying a sanctioned infinite animation covers its selectors under `@media (prefers-reduced-motion: reduce)` (accepting `animation-play-state: paused !important;` for visible-tail freezing or `animation: none !important;` for visible-static indicators) and `:root[data-animation-paused]`, and preserves the `[hidden]` subtree `animation: none !important;` guard.
    - **Voice recording/transcribing gate:** update the `cvox-*` invariant check and test cases from `219a35745` so stepped voice animations bind only to active `recording`, `transcribing`, or `listening` states, rejecting idle or `saturated` states.
    - Expand `TestCSSInfiniteAnimationBudgetRejectsRegressions` unit cases for unstepped rings, `64×64` conic mask regressions, ambient rail badge breathing, `saturated` voice animation, and missing pause/reduced-motion guards.
  - Add/update headless Chromium browser verification tests (under `agents-plugin-tool/internal/wsdashboard/` & `testdata/`) covering:
    - Dark and Light themes for `1A` `.hud-node` (all 6 states), `.xnode` (`running`/`stopping`/`ok`/`failed`), `.hb`/`.hb.sm` working & permission rings, `2C` static `.sbn`/`.ebn`/`.rs.attn`/`.qdot`, `3D` 6-segment ring (9–24px) & 3-block horizontal working pill, Sec 4 active indicators, plus one standalone-page browser assertion each on `/login` (`login-gate.tmpl` `.lg-spin`) and Companion Rig Studio (`companion-rig-studio.tmpl` `.rs-spinner` / `.rs-save-pulse`) confirming standalone animation resolves without `page.css` (`(2405)`).
    - Computed-style assertions (`(2404)`, `(2410)`) confirming every running infinite animation reports a discrete stepped timing function (`/^steps\(\d+,\s*(end|start|jump-end|jump-start)\)$/` or `step-end`, accounting for Chromium serializing `step-end` as `steps(1, end)`), `0` animations on `.sbn`/`.ebn`/`.oq-pill.board-updated`/ambient static dots, visible non-zero opacity/stroke with `animationPlayState === "paused"` under both `:root[data-animation-paused]` and the popover-open path (`html.rpop-open` / `.rpop-motion-paused` hosts, verifying descendant `.ws-ring-head`/`.ws-ring-tail` rects pause), visible non-zero opacity/stroke with either `animationPlayState === "paused"` (stepped rings/spinners) or `animationName === "none"` (explicit static-fallback indicators) under `prefers-reduced-motion: reduce`, and `animationName === "none"` inside `[hidden]` subtrees.
    - Side-by-side Chromium screenshot captures compared against `ai-docs/assets/mockups/261205/digital-spinner-restyle/index.html` (`1A · 2C · 3D @ 8fps` and `정지`, Dark & Light themes).
  - Run a repeatable GPU/compositor & main-thread Paint regression sanity check (`(2403)` technical) on a fixed active workload (live session with `#agisland` 6-node mixed tree, 1 running Exec HUD `.xnode`, session rail with active `.hb .hbr` + `.sbn`/`.ebn`, and inline `3D` spinners, measured over a 10 s active window and a 10 s `[data-animation-paused]` / hidden window):
    - In headless Chromium CDP trace (CI-reproducible): assert `0` JS `rAF`/timer callbacks driving indicator motion, `0` `64×64` XOR-masked conic compositor layers, active animation frame cadence bounded to `<= 10` stepped updates/s (no continuous 60/120Hz ticks), main-thread `Paint` self-time `<= 150 ms` over the 10 s active window (explicitly measuring `1A` SVG `stroke-dashoffset` repaint cost against `261123`'s `604 ms / 5.6 s` baseline), and `0` animation updates / `0 ms` animation paint during the 10 s paused/hidden window.
    - On macOS hardware WKWebView / Metal telemetry (when available on the dev host): confirm steady-state active GPU load `< 10%` (at least `3×` below the legacy `38.3%` continuous compositor baseline) and paused/hidden GPU/renderer CPU `< 2%` (consistent with `261123-bug-ws-dashboard-webview-idle-cpu`).
- **Verification:**
  - `go test -race ./internal/wsdashboard -run '^(TestCSSInfiniteAnimationBudget|TestCSSClassesDoNotCollideAcrossModules|TestRail|TestOrbit|TestEdgeBadges|TestSettings|TestOverview)'`
  - `go test -race ./internal/wsdashboard/... ./internal/wswhiteboard/...`
  - Chromium browser tests with `WS_PLAYWRIGHT_MODULE` set (including `edge-badges.browser.cjs`, new digital-motion browser verification in Dark & Light themes + reduced-motion + `[data-animation-paused]`, and visual parity screenshot review against `ai-docs/assets/mockups/261205/digital-spinner-restyle/index.html`).
  - `GOOS=windows go vet ./...` inside `agents-plugin-tool/`.
  - If any TypeScript file under `agents-plugin-tool/frontend/` was edited, run the frontend build and unit test suite per `ai-docs/manuals/frontend-typescript.md`.

### Result (308ce1cd7) - 2026-12-05

- **Landed:**
  - Hardened `agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go` (`21,789 B`) to enforce discrete `steps()`/`step-end` timing across all `infinite` rules, forbid legacy `64×64` conic/XOR rings and retired keyframes (`hud-spin`, `xh-spin`, `hbspin`, `sbn-breathe-soft`, `board-pill-sway`), require pause/reduced-motion/`[hidden]` guards, and reject `saturated`/idle voice animations, with negative regression cases in `TestCSSInfiniteAnimationBudgetRejectsRegressions`.
  - Added `agents-plugin-tool/internal/wsdashboard/digital_motion_browser_test.go` and `testdata/digital-motion.browser.cjs` verifying Dark and Light production surfaces (session iframe, `<ws:view>` whiteboard doc frame, `/login`, `/companion/studio`, 1280px Home narrow rail, pause/popover/reduced-motion/`[hidden]` transitions, CDP 10s Paint & LayerTree & JS timer audit, and side-by-side mockup parity PNG captures).
  - Fixed reduced-motion invisible freeze on `.caret` (`dashboard-conversation.css`) and `.xout.live::after` (`dashboard-exec-hud.css`). No TypeScript files under `agents-plugin-tool/frontend/` were edited.
- **Verification:**
  - `go -C agents-plugin-tool test -race -count=1 ./internal/wsdashboard -run '^(TestCSSInfiniteAnimationBudget|TestCSSClassesDoNotCollideAcrossModules|TestDashboardAssetSourceAssembly|TestDigitalMotionBrowser)$'`: PASS (42.77s; initial CDP `activePaintMS: 132.395`, `pausedPaintMS: 0`, `steppedUpdatesPerSecond: 7.997`, `pausedUpdates: 0`, `indicatorJSCallbacks: 0`, `legacy64Layers: 0`).
  - `go -C agents-plugin-tool test -race ./internal/wstestutil/...`: PASS (25.87s); `go -C agents-plugin-tool test -race ./internal/wsdashboard -run '^(TestRail|TestOrbit|TestEdgeBadges|TestOverview)'`: PASS (42.83s); `go -C agents-plugin-tool test ./internal/wsi18n`: PASS (5.07s); `GOOS=windows go -C agents-plugin-tool vet ./...`: PASS.
  - Visual parity inspection of all 12 captured PNGs (`live-{dark,light}-{active,paused}.png` vs `mockup-{dark,light}-{active,paused}.png`, plus `standalone-{login,rig}-{dark,light}.png`): main dashboard Dark/Light and Rig Studio Dark/Light matched; `/login` exposed a CSP defect fixed in Edition `283db709a`.
  - macOS WKWebView/Metal hardware `powermetrics` telemetry omitted (requires interactive root-privileged desktop app profiling outside headless Chromium CI).
  - Pre-existing unrelated baseline failures left untouched: `TestExecHUDBrowser` line 175 (360px subagent badge width, verified identical on base `ef5683ef2`), `TestBoardHoldPillBrowser` line 51 (390px mobile scroll-root fixture assertion; all 8 desktop/tablet cases pass), and unrelated `develop` test drift in full `wsdashboard` race suite.

#### Edition (283db709a) - 2026-12-05

- Visual parity review of `standalone-login-{dark,light}.png` caught `login_gate.go:77` emitting `Content-Security-Policy: default-src 'none'; ...` without `img-src data:;`, causing Chromium to silently block `.lg-spin`'s `data:image/svg+xml` mask.
- Added `img-src data:;` to `login_gate.go` and a `securitypolicyviolation` assertion to `testdata/digital-motion.browser.cjs`.
- Re-verified `TestLocalhostAuth` + `TestDigitalMotionBrowser` (`-race`, PASS, 0 CSP violations) and re-inspected `standalone-login-{dark,light}.png`: crisp blue 6-segment `3D` ring renders visibly in both Dark and Light themes (all 12 parity PNGs match).

#### Edition (a50fa7714) - 2026-12-05

- Resolved the sole Important finding from `code-review-lite` (0 Critical, 1 Important, 0 Minor): restored `animation: none` under `@media (prefers-reduced-motion: reduce)` for finite entrance animations `.ibadge:not([hidden]), .sbadge` (`dashboard-composer.css`), sibling `.glr.gp-spot, .gp-toast` (`dashboard-gitpage.css`), and `.caret` (`dashboard.css`) while keeping `.ibadge.busy .istop` and active spinners visibly paused, with a reduced-motion-first reveal regression in `testdata/digital-motion.browser.cjs`.
- Fixed a pre-existing 120Hz `ResizeObserver` feedback loop in `wswhiteboard/assets/rail.js` (`observeLayoutTargets()` diffing observed target `Set`, cutting `wsLayoutFlush` rAF callbacks from `1,201` to `2` per 10s).
- Coalesced 8fps indicator frames in `dashboard-animation.js` by quantizing `animationPhaseOffset()` to `125ms` step multiples and anchoring `animationTimelineNow()` on `performance.timeOrigin + doc.timeline.currentTime` (aligning outer shell `.rail` and session iframe rings onto one shared beat), and updated `digital-motion.browser.cjs` to trace the unperturbed 10s exact production workload cleanly.
- Verified: Node suites (`spinner-phase.test.cjs`, `rail-attention.test.cjs`, `loaf-hotfix.test.cjs`, `frontend-idle.test.js`, `usage-render-perf.test.js`) 29/29 PASS; `-race` `TestCSSInfiniteAnimationBudget|TestCSSClassesDoNotCollideAcrossModules|TestDashboardAssetSourceAssembly|TestDigitalMotionBrowser|TestLocalhostAuth` PASS (`activePaintMS: 70.64` non-race / `96.302` under `-race`, `pausedPaintMS: 0`, `steppedUpdatesPerSecond: 7.991`, `pausedUpdates: 0`, `indicatorJSCallbacks: 0`, `legacy64Layers: 0`); `wsi18n` PASS; `-race` `wswhiteboard` Rail/Sticky/Stream PASS; `GOOS=windows go vet ./...` PASS; all modified files LF-only and within size budgets (`dashboard.css` `53,317 B <= 55,887 B`, `digital-motion.browser.cjs` `39,869 B < 40,960 B`, `wswhiteboard/assets/rail.js` `18,537 B < 40,960 B`).


## Resolution (2026-12-05)

Implemented the unified 8fps-native discrete CSS spinner and motion system (1A + 2C + 3D + Sec 4 harmonized tokens) across dashboard and whiteboard assets (commits 411fc09e2, 7d076d848, 308ce1cd7, 283db709a, a50fa7714), verified Dark & Light Chromium visual parity against the approved v2 mockup (12/12 screenshots matching), enforced low-power CSS/CDP invariants (active Paint 70.6ms non-race / 96.3ms under -race vs 604ms/5.6s baseline, 0 paused Paint, 0 indicator JS timers), and resolved the code-review-lite Important finding.
