---
title: "대시보드 평시 애니메이션 GPU 합성 전환·모션 캔버스 워커 분리 및 감시자 통합"
related:
  261214-refactor-whiteboard-500-topic-switch-and-pinned-freeze: parallel frontend track 2
  261214-refactor-webgl2-scenery-offscreencanvas-worker: parallel frontend track 3
---

# Dashboard Idle GPU Compositing, Conv-Motion OffscreenCanvas Worker, and Observer Deduplication

## Background

Chrome DevTools traces of the idle Werkschaft dashboard shell document (`3891B4`) revealed ~40 `ScheduleStyleRecalculation` events/sec with zero `requestAnimationFrame` callbacks, plus 15 fps main-thread canvas repaints, 3 duplicate whole-document `MutationObserver`s, and un-backed-off WebSocket reconnect churn:

1. **Non-composited `steps()` CSS animations:** `ws-ring-chase` (`page.css:464`, `dashboard-motion.css:11-17`, `dashboard-rail.css:303-304`, `dashboard-workpanel.css:166-167`), `ws-step-rot`, `ws-wave8`, and SVG cursor blink (`xk-cursor-blink`) use `steps()` easing or SVG child animations that Blink cannot offload to the compositor. Because spinners are deliberately de-phased (`animationPhaseOffset` in `dashboard-animation.js:4-29,68-92`), every frame ticks main-thread style recalculation across the shell document.
2. **Clock chip layout invalidation:** Periodic text updates on `time.t` / `.act-t` clock chips trigger wider layout propagation because they lack CSS containment and fixed minimum inline size.
3. **Main-thread `d-conv-motion-canvas` loop:** `dashboard-conv-motion.js:962-997` runs a 15 fps main-thread loop reading `data-theme`, `data-tab`, and (in tabbed-board mode) `convoEl.getBoundingClientRect()` per frame (`:460-480`) to drive particle simulation and 2D canvas paints.
4. **Redundant whole-document observers & WS reconnect churn:** Three independent whole-document `MutationObserver` instances (`ws-overlay-broker.ts`, `overlay-maximize.ts`, `wref-hover.ts`) react separately to DOM mutations, and `dashboard-stream.js:887-891,951` lacks exponential backoff on WebSocket reconnects.

## Decisions

- **(3836)=a + (3837)=a (Frontend Track 1 of 3 — Idle CPU & Compositing):**
  1. **Hold-keyframe linear GPU-compositable animations + phase-bucket fallback:** Rewrite `ws-ring-chase`, `ws-step-rot`, `ws-wave8`, and HTML cursor blink animations to use GPU-compositable `transform`/`opacity` hold-keyframes with `linear` timing (avoiding Blink's non-composited `steps()` main-thread ticking while preserving the crisp stepped visual cadence), promoting pseudo-elements/targets cleanly with `will-change: transform` / HTML blink spans where SVG child animations cannot composite; pair with a coarse phase-bucket sync fallback in `dashboard-animation.js` for any environment/fallback case so spinners do not de-phase into 40 Hz main-thread ticks.
  2. **Clock chip containment:** Apply `contain: layout style` and a stable `min-inline-size` to `time.t` and `.act-t` clock chips so elapsed-time text updates stay strictly local without dirtying ancestor layout.
  3. **`d-conv-motion-canvas` OffscreenCanvas + Blob DedicatedWorker:** Move `stepSim` + 2D canvas `render` + particle state from `dashboard-conv-motion.js` into a DedicatedWorker owning a transferred `OffscreenCanvas` (loaded via the repo's `worker-source:` esbuild seam and Blob worker URL so zero CSP change is required). Main thread performs only event-driven DOM reads/writes (posting lightweight messages for theme, runner phase/tool/counters, canvas W/H/dpr, anchor rect, arrival geometry, visibility, reduced-motion, and pulse requests) so steady-state thinking/sway incurs **0 main-thread rAF and 0 per-frame DOM reads**. Keep automatic main-thread fallback when `OffscreenCanvas` / `transferControlToOffscreen` is unavailable.
  4. **Deduplicate 3 whole-document `MutationObserver`s:** Consolidate whole-document observation across `ws-overlay-broker.ts`, `overlay-maximize.ts`, and `wref-hover.ts` behind a single shared observer/dispatch hub (or narrow subtree targets) to cut mutation fan-out.
  5. **Exponential WebSocket reconnect backoff:** Add bounded exponential backoff with jitter to `dashboard-stream.js:887-891,951` (resetting cleanly on open/healthy stream and respecting manual reconnect/visibility recovery).
- **Compatibility tier: T0 transparent.** Embedded dashboard frontend assets only; zero wire protocol, MCP schema, `/mcp` hello, or store changes.
- **Rejected:** Leaving `steps()` animations on the main thread; moving VRM avatar rendering into this track (explicitly deferred pending post-landing trace per `(3837)=a`); external worker script URLs requiring CSP changes (use `worker-source:` Blob worker instead).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/dashboard-style.md`
- Convention: `ai-docs/manuals/frontend-authoring.md`
- Convention: `ai-docs/manuals/live-ui-workflow.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Preserve `prefers-reduced-motion` static fallback and existing `frontend-idle.test.js` / `internal/frontendcontract` invariants (update contract tests honestly if keyframe structure changes while keeping the zero-hidden-animation-tick invariant intact).
- Preserve full visual fidelity of spinners, cursor blink, and conversation activity motion (`d-conv-motion-canvas`) across light/dark themes and tab switches, with graceful main-thread fallback if `OffscreenCanvas` is unsupported.
- Follow fast-verification-first policy (`(3807)=a`): never run unfiltered `go test -tags browser` sweeps.

## Phases

### Phase 1: Composited Idle Animations, Clock Containment, Conv-Motion Worker, Observer Dedup, and WS Backoff

1. **Compositable hold-keyframe animations & phase-bucket sync:**
   - Convert `ws-ring-chase`, `ws-step-rot`, `ws-wave8`, and cursor blink animations across `page.css`, `dashboard-motion.css`, `dashboard-rail.css`, `dashboard-workpanel.css`, and templates/helpers to `linear` hold-keyframe `transform`/`opacity` animations that composite on the GPU thread.
   - Update `dashboard-animation.js` with coarse phase-bucket alignment fallback where needed and eliminate per-frame main-thread style recalculations during idle.
2. **Clock chip containment:**
   - Add `contain: layout style` and tabular/stable `min-inline-size` rules for `time.t` and `.act-t`.
3. **`d-conv-motion-canvas` OffscreenCanvas Blob worker:**
   - Extract simulation/rendering state into a worker module bundled via `worker-source:` and instantiated via Blob URL (`OffscreenCanvas` + `transferControlToOffscreen`), removing per-frame `getAttribute`/`getBoundingClientRect` reads from the steady-state loop and keeping clean lifecycle teardown + main-thread fallback.
4. **Shared whole-document MutationObserver & WS reconnect backoff:**
   - Deduplicate the 3 whole-document observers in `ws-overlay-broker.ts`, `overlay-maximize.ts`, and `wref-hover.ts`.
   - Implement bounded exponential reconnect backoff (with jitter and clean reset on connect) in `dashboard-stream.js:887-891,951`.
5. **Fast verification (`(3807)=a`):**
   - Local: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py --check`.
   - `w5090`: `go test ./internal/frontendcontract` and targeted `go test ./internal/wsdashboard` unit tests (plus unit tests for conv-motion worker message bridge/fallback, observer dedup, and WS backoff progression).
