---
title: "컴패니언 v3 렉·6fps 복귀 시 머리카락(SpringBone) 튐 수정 — 고정 서브스텝 및 reset 연결"
blocked-by:
  - 261207-refactor-companion-v3-full-authority-and-colead-retirement
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 73090c2cc47e1e49
sage-review-completeness-reviewed: 73090c2cc47e1e49
completed: 2026-12-08
---

# Companion v3 SpringBone lag-spike and 6fps-wake whip fix: fixed substepping and reset wiring

## Background

Companion v3 exhibits severe hair (SpringBone) whipping on frame-rate stalls, 6 fps idle wakeups (`VRM_IDLE_FPS` -> `VRM_ACTIVE_FPS` / `VRM_BREAKOUT_FPS`), and discontinuous world-root snaps. Three compounding root causes in the live VRM runtime path produce this regression. The symptom severity and the numeric magnitudes below (12.8x drag, 3x–6x velocity, 43%–65% snap buffer) and the completeness of the Clip V2 pose migration with its cited clip timings are unverified analytical estimates (decision 2882): they motivate the fix and are not acceptance thresholds.

1. **Un-normalized variable-`dt` Verlet solver fed raw `clampedDt` up to `0.1` s.**
   In `@pixiv/three-vrm@3.6.0` (`agents-plugin-tool/internal/wsdashboard/assets/companion-vrm-runtime.mjs:5158`, `VRMSpringBoneJoint.update(i)`), velocity is computed as `this._currentTail - this._prevTail` without `dt / prevDt` normalization, `(1 - this.settings.dragForce)` is applied once per call regardless of `dt`, and `stiffness * dt` and `gravityPower * dt` scale linearly with `dt`. Live `renderTick` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js#L496-L517`) passes raw un-substepped `clampedDt` up to `0.1` s (100 ms), causing ~12.8x less drag over 100 ms and a 3x–6x instantaneous velocity explosion on the following 60 fps (16.7 ms) frame — even during a normal 6 fps idle (`VRM_IDLE_FPS = 6`, `dashboard-companion-stage-signals.js#L11-L14`; `dt` clamped to `200` ms in idle mode at `dashboard-companion-stage.js#L709-L723`) -> 30 fps / 60 fps wake.
2. **Clip V2 `followPose` has zero slerp damping.**
   Commit `f09799b61` removed `followPose` slerp damping (`1 - exp(-8.5 * dt)`) for Clip V2 poses (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js#L506-L525`, `node.quaternion.copy(tq)`), while Companion v3 moved 100% of steady, idle, and reaction poses (including hips world translation such as `sleepy_deep` and 60 ms crossfades / 0.27 s `wakeup_jolt`) onto Clip V2, removing the 43%–65% single-frame snap buffer.
3. **Missing `springBoneManager.reset()` wiring on `step.reset`, large stalls, and root snaps.**
   Live `spring(step)` in `renderClip` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js#L417-L427`) ignores `step.reset` (the mixer sets `reset` only on `time.scrub === true`, `agents-plugin-tool/frontend/src/lib/companion-clip-v2/mixer.ts:374`, which only the rig-studio preview passes, so honoring it live is defensive parity, not the visible fix), and discontinuous world-root snaps (`abortBreakoutViewport` at `dashboard-companion-vrm-viewport.js#L557-L581; called by dashboard-companion-vrm-actuators.js#L39-L49`, `setBustSink` at `dashboard-companion-vrm-avatar.js#L234-L243`, and stalls) never call `vrm.springBoneManager?.reset?.()`; `renderTick` currently receives `dt`, with no `rawDt`, and the stage already clamps elapsed time to 50 ms active / 200 ms idle (agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js#L496-L517; agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js#L721-L723).

## Decisions

- **Settled (2867)=a (2026-12-07) — Track B scheduling:** Land as a bounded `todo/` bug ticket `blocked-by` Stage 2 (`261207-refactor-companion-v3-full-authority-and-colead-retirement`) so it builds cleanly after Stage 2, now landed in b6e41ef03; current `dashboard-companion-stage.js` is 39,700 / 40,960 B and `dashboard-companion-vrm.js` is 40,657 / 40,960 B (`wc -c agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-{stage,vrm}.js`), and breakout now lives in `createBreakoutActuator` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-actuators.js#L28-L142).
- **(2879) `setBustSink` reset trigger (auto-confirmed technical, 2026-12-08):** call `vrm.springBoneManager?.reset?.()` on every applied non-zero `dy` (after the existing `dy === 0` early return). Its only callers are VRM load (`setBustSink(0)`), `autoFrameBust`, and the once-per-framing calibration at `calibFrames === 0` in `dashboard-companion-vrm-avatar.js`; none is per-frame, so every applied `dy` is a single-frame root teleport. Rejected: a `|dy|` magnitude threshold - an untestable magic number with no caller that needs it.
- **(2878) Stall-reset signal (confirmed 2026-12-08):** measure the wall-clock gap between executed VRM `renderTick` calls (`performance.now()`) and call `vrm.springBoneManager?.reset?.()` when it exceeds 250 ms. The stage clamps elapsed time to 50 ms active / 200 ms idle before `S.now` and `view.render(seconds)` (`dashboard-companion-stage.js`, `const dt = S.last ? clamp(stamp - S.last, ...)`), so a raw elapsed value never reaches `renderTick`; the VRM-local gap needs no stage/layout contract change, also resets after the `docHidden` / `paused` / rail-hidden early returns (stale hair state after resume), and 6 fps idle (~167 ms) stays below the threshold. Accepted consequence: a visible tab throttled below 4 fps resets every frame and the hair holds its rest pose. Rejected: threading raw elapsed from the stage through `extra` - a cross-module contract change for a signal the VRM side can measure itself.
- **(2880) Substep count (confirmed 2026-12-08):** clamp physics `dt` to 0.05 s, then `n = Math.min(4, Math.ceil(dt / MAX_SPRING_STEP))` with `MAX_SPRING_STEP = 1 / 60` and `subDt = dt / n`. Frame time above 0.05 s (6 fps idle frames, clamped to 0.1 s by `renderTick`) is dropped from physics, not simulated. Rejected: a cap of 3 - it holds `subDt <= 1 / 60` at exactly 0.05 s only in exact arithmetic; cap 4 survives floating-point rounding at the clamp boundary and costs nothing on the common path.
- **(2881) Byte-budget placement (confirmed 2026-12-08):** `dashboard-companion-vrm.js` has 303 B headroom (40,657 / 40,960 B). Move `updateVrm`, `springSnapshots`, the substep loop and the stall detector into a new module `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-spring.js` exposing `C.vrmSpring.createSpringStepper(...)`, loaded before `dashboard-companion-vrm.js` in the `pages.go` asset list and the `asset_source_test.go` order list (the rig studio list in `companion_rig_studio.go` does not load `dashboard-companion-vrm.js` and stays unchanged), and test it in a new `frontend-companion-vrm-spring.test.js` registered with `runNodeTestSuite` in `frontend_node_suites_test.go`. `dashboard-companion-vrm.js` keeps only the stepper construction, the `spring(step)` / `renderTick` call sites and the `step.reset` hook. Rejected: appending to `dashboard-companion-vrm-actuators.js` (breakout-only controller; physics stepping there blurs ownership) and trimming `dashboard-companion-vrm.js` in place (303 B cannot hold the change). Same split Stage 2 used for `createBreakoutActuator`.
- **(2882) Unverified Background estimates (confirmed 2026-12-08):** keep them in Background, labeled as unverified analytical estimates. No phase step or verification item depends on their values. Rejected: deleting them (loses the motivation) and measuring them before promotion (Phase 1 verification checks the substep/reset call contracts, not those magnitudes). `@pixiv/three-vrm@3.6.0` is verified: `agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs` pins `"@pixiv/three-vrm": "3.6.0"`.
- **Compatibility tier: T0 transparent.** Client-side VRM runtime loop only; zero MCP, store, wire, or manifest changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`): preserve T0 compatibility; no wire/store/manifest surface changes.
- `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`): zero per-frame heap allocations in the SpringBone substepping path; reuse existing `springSnapshots`.
- `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`): tests must be deterministic and event-driven with no real-time sleeps.
- `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`): N/A for physics/runtime loop changes (no CSS or visual styling changes).
- Do not edit the generated `agents-plugin-tool/internal/wsdashboard/assets/companion-vrm-runtime.mjs` bundle.
- Keep all modified JS asset files under the 40,960-byte asset guard.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-preview.js#L123-L137` honors `reset` (`if (reset) vrm.springBoneManager?.reset?.()`) when spring state is not off, runs settling ticks in `1 / 60` increments, and passes ordinary playback `dt` directly to `vrm.update(dt)` when there are no settling ticks.

## Prior Decisions

- e20a7752f (2026-12-08, commit): "Owner-approved (2629)=a: strict T0 local runtime changes only; no MCP, manifest, schema or persisted-store changes." — bearing: constrains
- 261201-feat-ws-companion-clip-v2-schema-evaluator-porting (2026-12-01, Decisions): "On scrub jumps `|Δt| > 0.1s` or backward seek, reset SpringBones" — bearing: supports
- 341e9f8b0 (2026-11-30, commit): "Preserves physical floor-attached 0px-bleed aperture, 1:1 zero-lag scroll lock on window/camera elevation (elev = D/apH) with damped companion SpringBone physics" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js, new dashboard-companion-vrm-spring.js, dashboard-companion-vrm-avatar.js, dashboard-companion-vrm-viewport.js; pages.go, asset_source_test.go, frontend_node_suites_test.go, testdata/companion-vrm-test-support.cjs (decision 2881) |
| scope.surface | cross-module | VRM loop, avatar root placement and breakout actuator share runtime state |
| scope.new_public_symbol | no | no new public API; the new `C.vrmSpring` namespace is dashboard-internal (decision 2881) |
| scope.new_type_contract | no | uses existing spring step reset and VRM manager methods |
| scope.test_surface | existing | Node `node:test` suites `agents-plugin-tool/internal/wsdashboard/frontend-companion-*.test.js` (e.g. `frontend-companion-breakout-actuator.test.js`) on `testdata/companion-vrm-test-support.cjs` (`loadCompanion`, `makeFakeVrmRuntime`), registered via `runNodeTestSuite` in `frontend_node_suites_test.go`; browser coverage in companion_vrm_browser_test.go |
| complexity.reuse_points | confirmed | updateVrm and springSnapshots read at agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js#L342-L377; preview reset at dashboard-companion-rig-studio-preview.js#L123-L137 |
| complexity.side_effect_risk | moderate | splitting VRM.update can alter expression, lookAt, constraints and material update order |
| risk.correctness | high | variable-dt solver and reset timing interact with animated root transforms |
| risk.fit | moderate | only 303 bytes remain in dashboard-companion-vrm.js under the guard; decision 2881 moves the stepping logic into a new module |
| risk.test | high | stub call counts alone cannot establish visible hair stability after wake and root snaps |
| risk.security_or_contract | low | Phase 1 changes local physics only; Decisions exclude MCP, store, wire and manifests |

## Phases

### Phase 1: Fixed-step SpringBone substepping and reset wiring

1. **Fixed-step SpringBone substepping (new `dashboard-companion-vrm-spring.js`, decision 2881):**
   - Create `C.vrmSpring.createSpringStepper(...)` holding the moved `updateVrm` logic and `springSnapshots`; register the module before `dashboard-companion-vrm.js` in `pages.go`, the `asset_source_test.go` order list, and the `loadCompanion` asset list in `agents-plugin-tool/internal/wsdashboard/testdata/companion-vrm-test-support.cjs` (add `"vrm-spring"` before `"vrm"`, or every Node suite that builds a VRM rig fails), and replace `updateVrm` in `dashboard-companion-vrm.js` (both the `renderClip` `spring(step)` hook and the `renderTick` non-clip path) with calls into the stepper.
   - Clamp physics `dt` to `0.05` s, then step `n = Math.min(4, Math.ceil(dt / MAX_SPRING_STEP))` times with `MAX_SPRING_STEP = 1 / 60` and `subDt = dt / n` (decision 2880).
   - Avoid double-updating non-SpringBone systems: `VRM.update(dt)` (`agents-plugin-tool/internal/wsdashboard/assets/companion-vrm-runtime.mjs#L4225`, `OA.update` / `FA.update`) internally calls `humanoid.update()`, `lookAt?.update(dt)`, `expressionManager?.update()`, `nodeConstraintManager?.update()`, `springBoneManager?.update(dt)`, and `materials.forEach(e => e.update?.(dt))`. Replace the `vrm.update(dt)` call with that same sequence in that order, each non-SpringBone call exactly once per frame with the frame `dt`, and substep only `vrm.springBoneManager?.update(subDt)` in its slot (wrapping the substep loop with the bounded `kick` gravity impulse and restoring in `finally`). Call `lookAt?.update(dt)` unconditionally, as `VRM.update` does: `VRMLookAt.update` gates target tracking on `autoUpdate` itself but still applies the current yaw/pitch through its applier, which the clip `spring(step)` path (it sets `autoUpdate = false` before updating) relies on today.
   - On normal 60 fps ticks (`dt <= 1 / 60`), invoke `springBoneManager.update(dt)` once with the actual `dt`.
2. **Wire `springBoneManager?.reset?.()`:**
   - Honor `step.reset` in `clipRig` `spring(step)` (`dashboard-companion-vrm.js`): reset, then step the frame `dt` through the stepper as usual. `step.settleTicks` is not honored live: the mixer emits `reset` / settle ticks only on scrub, which live playback never does, so this hook is defensive parity with the rig-studio preview, not the visible fix.
   - Stall reset (decision 2878): every executed `renderTick` passes its existing `performance.now()` reading (`phaseAt`) to a stepper `mark(now)` call before any physics, whether or not physics steps that frame (clip `spring: off` frames included); `mark` resets SpringBones when the gap since the previous mark exceeds 250 ms. The clock is a parameter, so tests inject it.
   - Call `vrm.springBoneManager?.reset?.()` on discontinuous world-root snaps only: in `abortBreakoutViewport` (`dashboard-companion-vrm-viewport.js`, called by post-Stage-2 `createBreakoutActuator.abort()` in `dashboard-companion-vrm-actuators.js`) when `changed || was` holds (the value it already uses to fire `onRenderModeChange`, i.e. a non-docked render mode or an active breakout world offset was actually cleared), and in `setBustSink` (`dashboard-companion-vrm-avatar.js`) on every applied non-zero `dy` (decision 2879). An abort while already docked (declared `docked` edges, `trigger("docked")`, `resetBreakoutDedupe`) does not reset.
3. **Deferred optional fallback:**
   - Do **not** add a head/neck/hips angular-velocity cap unless post-substep verification still shows hair whip on 60 ms crossfades.
4. **Verification:**
   - Focused Node/JS unit tests verifying:
     - (a) 50 ms / 100 ms / 250 ms / 500 ms stalls and 6 fps -> 60 fps wake invoke `springBoneManager.update` with `subDt <= 1 / 60` and capped substep count (never a raw `> 1 / 60` step);
     - (b) a > 250 ms gap between `mark(now)` calls (injected clock, not real time; also across a run of `spring: off` frames that still mark), `step.reset`, breakout abort from bleed/roam to docked, and an applied non-zero `setBustSink` `dy` invoke `springBoneManager.reset()`; a ~167 ms 6 fps idle gap, an abort while already docked, and `setBustSink` with `dy === 0` do not;
     - (c) normal 60 fps tick calls `springBoneManager.update` once with actual `dt`;
     - (d) per frame, `humanoid.update`, `lookAt.update(dt)` (also with `autoUpdate === false`), `expressionManager.update`, `nodeConstraintManager.update`, and each material `update(dt)` run exactly once, in `VRM.update` order with the SpringBone substeps in their slot, regardless of substep count.
   - The new suite lives in `frontend-companion-vrm-spring.test.js` (registered via `runNodeTestSuite` in `frontend_node_suites_test.go`); the breakout-abort reset and its already-docked negative case are covered by a Node test that drives the real `abortBreakoutViewport` (`dashboard-companion-vrm-viewport.js`) via `loadCompanion` with a fake VRM whose `springBoneManager.reset` is counted.
   - 40 KiB asset byte-guard tests, the `asset_source_test.go` load-order test, and targeted w5090 companion Go/browser tests pass.

### Result (4eb189a8e) - 2026-12-08

- Implemented decisions (2878)–(2882): the new `vrmSpring` stepper caps physics at 50 ms, divides it into at most four steps no larger than 1/60 s, preserves three-vrm subsystem order and frame dt for other systems, and restores kick gravity in `finally`. Disposal clears snapshots and the frame-gap clock.
- Wired live `step.reset`, strict >250 ms executed-frame gaps (including spring-off frames), applied bust sink translations, and actual breakout aborts. Kept already-docked and zero-translation operations reset-free. Dynamic scissor and breakout projection remain intact.
- Registered the asset and Node suite in all four required loading/test surfaces. Updated the fake VRM's subsystem methods to match the real runtime contract. Fixed the browser fixture's missing lock projection after its final HTTP audit exposed `/api/locks` 503; no production fallback was added.
- Verification on w5090 (full output read): `go test -v -race -count=1 -timeout 10m ./internal/wsdashboard -run 'TestFrontendCompanionVrmSpringContracts|TestCompanionBreakoutActuatorContracts|TestDashboardAssetSourceAssembly|TestCompanionVrmBrowser$'` PASS, 77.446s, zero skipped. Spring suite 13/13 and breakout suite 5/5; browser exercised VRM 0/1, ten switches, active 29.27 fps / idle 5.96 fps and zero hidden frames. Earlier `TestCompanionVrmRailDockBrowser` PASS, 22.56s. Remote frontend build/package asset generation passed; generated outputs remain untracked/ignored.
- Byte guard PASS: VRM 39,643 B, avatar 34,291 B, viewport 32,413 B, spring 2,280 B, all <40,960 B. Local focused Node suite 13/13, zero skipped; `git diff --check` clean.
- Independent one-pass lite review CLEAN: `bd01a532-01-findings.md` (reviewer cache artifact); no Critical or Important findings.
- Residual: initial `TestCompanionVrmStep4Phase1Browser` fails at `companion-vrm-step4-phase1.browser.cjs:200` because its beside-silhouette sample hits the resize slider. This exact baseline is documented in the prerequisite ticket Result (VrmStep4Phase1: resize target); no layout/pointer changes were made here. The passing focused browser/contract gate establishes runtime and call contracts, not a visual hair-stability measurement on a production avatar. No optional angular cap added.
- Decisions: T0 local runtime only; no MCP/store/manifest changes. Checkpoints: `4eb189a8e`, `8f65ff3d7`.
- omitted: optional angular cap (deferred by plan), production-avatar visual hair measurement, and linked-reference comparison (no approved visual reference linked).
