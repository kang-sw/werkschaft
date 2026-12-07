---
title: "컴패니언 v3 렉·6fps 복귀 시 머리카락(SpringBone) 튐 수정 — 고정 서브스텝 및 reset 연결"
blocked-by:
  - 261207-refactor-companion-v3-full-authority-and-colead-retirement
---

# Companion v3 SpringBone lag-spike and 6fps-wake whip fix: fixed substepping and reset wiring

## Background

Companion v3 exhibits severe hair (SpringBone) whipping on frame-rate stalls, 6 fps idle wakeups (`VRM_IDLE_FPS` -> `VRM_ACTIVE_FPS` / `VRM_BREAKOUT_FPS`), and discontinuous world-root snaps. Three compounding root causes in the live VRM runtime path produce this regression:

1. **Un-normalized variable-`dt` Verlet solver fed raw `clampedDt` up to `0.1` s.**
   In `@pixiv/three-vrm@3.6.0` (`agents-plugin-tool/internal/wsdashboard/assets/companion-vrm-runtime.mjs:5158`, `VRMSpringBoneJoint.update(i)`), velocity is computed as `this._currentTail - this._prevTail` without `dt / prevDt` normalization, `(1 - this.settings.dragForce)` is applied once per call regardless of `dt`, and `stiffness * dt` and `gravityPower * dt` scale linearly with `dt`. Live `renderTick` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js:358`) passes raw un-substepped `clampedDt` up to `0.1` s (100 ms), causing ~12.8x less drag over 100 ms and a 3x–6x instantaneous velocity explosion on the following 60 fps (16.7 ms) frame — even during a normal 6 fps idle (`VRM_IDLE_FPS = 6`, `dashboard-companion-stage-signals.js:11-14`; `dt` clamped to `200` ms in idle mode at `dashboard-companion-stage.js:730`) -> 30 fps / 60 fps wake.
2. **Clip V2 `followPose` has zero slerp damping.**
   Commit `f09799b61` removed `followPose` slerp damping (`1 - exp(-8.5 * dt)`) for Clip V2 poses (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js:524-536`, `node.quaternion.copy(tq)`), while Companion v3 moved 100% of steady, idle, and reaction poses (including hips world translation such as `sleepy_deep` and 60 ms crossfades / 0.27 s `wakeup_jolt`) onto Clip V2, removing the 43%–65% single-frame snap buffer.
3. **Missing `springBoneManager.reset()` wiring on `step.reset`, large stalls, and root snaps.**
   Live `spring(step)` in `renderClip` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js:285-296`) ignores `step.reset`, and discontinuous world-root snaps (`abortBreakoutViewport` at `dashboard-companion-vrm-viewport.js:555-580`, `setBustSink` at `dashboard-companion-vrm-avatar.js:244-253`, and large unhidden stalls `rawDt > 0.25` s) never call `vrm.springBoneManager?.reset?.()`.

## Decisions

- **Settled (2867)=a (2026-12-07) — Track B scheduling:** Land as a bounded `todo/` bug ticket `blocked-by` Stage 2 (`261207-refactor-companion-v3-full-authority-and-colead-retirement`) so it builds cleanly after Stage 2 frees byte budget in `dashboard-companion-stage.js` (40,793 / 40,960 B) and `dashboard-companion-vrm.js` (39,769 / 40,960 B) and moves breakout into `createBreakoutActuator` (`dashboard-companion-vrm-actuators.js`).
- **Compatibility tier: T0 transparent.** Client-side VRM runtime loop only; zero MCP, store, wire, or manifest changes.

## Constraints

- `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`): preserve T0 compatibility; no wire/store/manifest surface changes.
- `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`): zero per-frame heap allocations in the SpringBone substepping path; reuse existing `springSnapshots`.
- `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`): tests must be deterministic and event-driven with no real-time sleeps.
- `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`): N/A for physics/runtime loop changes (no CSS or visual styling changes).
- Do not edit the generated `agents-plugin-tool/internal/wsdashboard/assets/companion-vrm-runtime.mjs` bundle.
- Keep all modified JS asset files under the 40,960-byte asset guard.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-preview.js:110-113` already honors `reset` (`if (reset) vrm.springBoneManager?.reset?.()`) and steps physics in `1 / 60` increments.

## Phases

### Phase 1: Fixed-step SpringBone substepping and reset wiring

1. **Fixed-step SpringBone substepping (`dashboard-companion-vrm.js`):**
   - Clamp physics `dt` to `<= 0.05` s with `MAX_SPRING_STEP = 1 / 60` and `maxSubsteps = 3` (or `4` so `subDt <= 1 / 60` holds across the full `0.05` s clamp).
   - Avoid double-updating non-SpringBone systems: `VRM.update(dt)` (`companion-vrm-runtime.mjs:5158`, `OA.update` / `FA.update`) internally calls `humanoid.update()`, `lookAt?.update(dt)`, `expressionManager?.update()`, `nodeConstraintManager?.update()`, `springBoneManager?.update(dt)`, and `materials.forEach(e => e.update?.(dt))`. Run `humanoid`, `lookAt` (when `autoUpdate` is true), `expressionManager`, `nodeConstraintManager`, and `materials` once per frame, and substep only `vrm.springBoneManager?.update(subDt)` (wrapping the substep loop with the bounded `kick` gravity impulse and restoring in `finally`).
   - On normal 60 fps ticks (`dt <= 1 / 60`), invoke `springBoneManager.update(dt)` once with the actual `dt`.
2. **Wire `springBoneManager?.reset?.()`:**
   - Honor `step.reset` in `clipRig` `spring(step)` (`dashboard-companion-vrm.js`).
   - Call `vrm.springBoneManager?.reset?.()` on large unhidden stalls (`rawDt > 0.25` s before clamping in `renderTick`).
   - Call `vrm.springBoneManager?.reset?.()` on discontinuous world-root snaps: in post-Stage-2 `createBreakoutActuator` (`dashboard-companion-vrm-actuators.js`) when breakout aborts/snaps back to docked, and in `setBustSink` (`dashboard-companion-vrm-avatar.js`) when `|dy|` jumps discontinuously.
3. **Deferred optional fallback:**
   - Do **not** add a head/neck/hips angular-velocity cap unless post-substep verification still shows hair whip on 60 ms crossfades.
4. **Verification:**
   - Focused Node/JS unit tests verifying:
     - (a) 50 ms / 100 ms / 250 ms / 500 ms stalls and 6 fps -> 60 fps wake invoke `springBoneManager.update` with `subDt <= 1 / 60` and capped substep count (never a raw `> 1 / 60` step);
     - (b) `rawDt > 0.25` s, `step.reset`, and breakout-abort / `setBustSink` snaps invoke `springBoneManager.reset()`;
     - (c) normal 60 fps tick calls `springBoneManager.update` once with actual `dt`;
     - (d) `humanoid`, `expressionManager`, `lookAt`, `nodeConstraintManager`, and `materials` are not double-stepped across substeps.
   - 40 KiB asset byte-guard tests and targeted w5090 companion Go/browser tests pass.
