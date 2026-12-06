---
title: 컴패니언 물리 기반 2차 관성 스프링-댐퍼 블렌딩 리서치
related:
  261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter: sequence dependency; this research is deferred behind it
  261201-epic-ws-companion-clip-v2-animation-system: Clip V2 mixer and pin/IK pipeline this work hooks into
---

# Companion physics-based secondary motion and inertial spring-damper blending

## Background

Companion VRM avatars move only through authored Clip V2 poses plus
VRM SpringBone hair/skirt simulation. Torso, head, and free limbs have no
inertia, so a pose change snaps into place with no follow-through, overshoot,
or settle unless an agent keyframes it by hand. The owner approved direction
`(2614)=a`: research a pin-safe, math-only angular spring-damper layer with
hierarchical inertial coupling instead of a rigid-body ragdoll engine.

This ticket records the approved direction and the verified code facts it rests
on. It does not authorize implementation; promotion to `todo/`/`ready/` needs
the open questions below settled first.

## Verified code facts (current `develop`)

The dashboard code is read from `git show HEAD:<path>` (this worktree is a
sparse `ai-docs` checkout). Asset paths are under
`agents-plugin-tool/internal/wsdashboard/assets/`.

### Cadence and `dt`

- Frame rates: `VRM_BREAKOUT_FPS = 60`, `VRM_ACTIVE_FPS = 30`,
  `VRM_IDLE_FPS = 6`, `VRM_IDLE_AFTER_MS = 5000`
  (`dashboard-companion-stage-signals.js:11-14`).
- The stage picks `targetFps` from breakout/idle/active and computes
  `dt = clamp(stamp - S.last, 0, S.vrmIdleMode ? 200 : 50)` in **milliseconds**
  (`dashboard-companion-stage.js:718-732`); `schedule()` repeats the same
  fps selection (`dashboard-companion-stage.js:791-802`). So idle `dt` can reach
  200 ms.
- The VRM layer clamps again, in seconds:
  `clampedDt = min(max(dt, 0.001), 0.1)` (1-100 ms,
  `dashboard-companion-vrm.js:376-390`). On tab wake `onVisibilityChange` resets
  `lastSeconds = 0` so the next frame does not see a huge `dt`
  (`dashboard-companion-vrm.js:132-143`).

### Clip V2 mixer order

- Source of truth is `agents-plugin-tool/frontend/src/lib/companion-clip-v2/mixer.ts`:
  `host.pose(pose)` (line 321) -> `host.prop` (328/337) -> `host.expressions`
  (371) -> `host.spring({ dt, reset, settleTicks, state })` (375) ->
  `host.eyes` (376) -> `host.convergence` (377) -> `host.eyeSmile` (378).
- `host.spring` already receives a `reset` flag and `settleTicks: 10` on reset,
  so a reset path exists to extend for velocity zeroing.
- The requested coordinates `generated/companion-clip-v2.mjs:1825-1946` could
  **not** be verified: `generated/` is untracked build output (only
  `PLACEHOLDER` is tracked). Cite `mixer.ts` instead.
- IK/pin stages are applied by the rig host, not inside `mixer.ts`; the exact
  point between `host.pose()` and the IK/pin solve is an open question (below).

### Existing math and SpringBone helpers

- Analytical critically-damped scalar spring `stepSpring`
  (`dashboard-companion-vrm-motion.js:61-85`): closed-form `exp(-w*dt)`, `dt`
  capped at 0.2 s, non-finite guarded, `snapSpring` zeroes velocity. This is
  stable at idle `dt` and is the template for the new layer, which needs an
  underdamped quaternion variant.
- Exponential smoothing, not dynamics: `followPose` uses
  `alpha = 1 - exp(-8.5*dt)` on Euler triples
  (`dashboard-companion-vrm-avatar.js:517-558`); head follow uses
  `1 - exp(-5.2*dt)` (`dashboard-companion-vrm-avatar.js:631-635`).
- VRM SpringBone rail kick: `updateVrm(dt, kick)` temporarily adds a bounded
  impulse to every joint's gravity vector, calls `S.vrm.update(dt)`, then
  restores (`dashboard-companion-vrm.js:247-282`). Precedent for injecting an
  external impulse into SpringBones without forking them.

### Contact / pin anchors

- FK writes local quaternions per bone, and hips world position is converted to
  local via `hips.parent.worldToLocal` (`dashboard-companion-vrm-clip-rig.js:202-208`);
  `worldHips` is rebuilt from `hipsRest` each frame
  (`dashboard-companion-vrm-clip-rig.js:667-670`); world solvers are created at
  `:26-38`.
- Two-Bone IK writes results via `setWorld`: parent-world-inverse times the
  world target, slerped by weight (`dashboard-companion-vrm-clip-solvers.js:359-365`);
  solver setup at `:253-262`. Pin effector/anchor reconstruction lives in the
  mixer's anchor handling (`mixer.ts` `propAnchor`/`stageAnchors`); the
  requested `generated/...mjs:1406-1425` is unverifiable for the same reason as
  above.
- Desk/laptop metrics: `deskPlaneY = typingProp ? typingProp.bottomY : null`
  (`dashboard-companion-vrm-props.js:456-462`; declared at `:19-24`) and
  `readKeyboardWorld` returns the laptop deck world position
  (`dashboard-companion-vrm-props.js:638-646`).
- `desk#surface` is **framing-derived** (`bustSpan`, `centerX`, `chestY`;
  `dashboard-companion-vrm-clip-rig.js:143-150`), so free-limb contact clamping
  must use `deskPlaneY` / the keyboard anchor, not `desk#surface`.

## Direction (`(2614)=a`)

### 1. Pin-safe angular spring-damper plus hierarchical coupling, not a ragdoll

Full rigid-body ragdoll (Rapier/Ammo WASM) loses because:

- It fights IK/pin: physics torques oppose pinned hands on the keyboard/desk.
- It needs per-VRM collider authoring.
- WASM adds CPU and bundle cost, against the `File Access > CPU > Memory`
  priority.

The chosen approach is pure math, estimated at ~150 LOC and <0.05 ms/frame
(estimate, not measured): a slightly underdamped second-order quaternion spring
per chain with parameters frequency `f`, damping ratio `zeta`, response `r`,
plus a parent-to-child angular-acceleration counter-torque. This yields
follow-through, overshoot, and settle without agent keyframe tuning.

### 2. Two-stage pin-safe pipeline hook

- **Stage A, core body inertia** (`spine -> chest -> upperChest -> neck -> head`,
  `shoulders`): after `host.pose()`, before Multi-IK and `pin` solve. Torso and
  head carry inertia while pinned hands stay glued to keyboard/desk because the
  IK/pin solve runs afterward on the inertial pose.
- **Stage B, free-limb follow-through** (unpinned arms/wrists): after IK/pin,
  weighted `1 - pinWeight`, clamped above the real `deskPlaneY`/keyboard plane.
- **Downstream amplification:** the final pose feeds `host.spring()`
  (`vrm.update(dt)`), so hair/skirt SpringBones inherit the inertial motion.

### 3. Bonus: interactive poke/impulse

A one-shot `delta-omega` impulse injected into the `head`/`chest` springs gives
a physical poke/startle bounce with no ragdoll engine. The SpringBone kick in
`updateVrm` is the precedent for impulse injection.

### 4. Guardrails

- **Idle stability:** idle runs at 6 FPS with `dt` up to 200 ms. Use a fixed
  16 ms substep or analytical exponential integration (as `stepSpring` does);
  never explicit Euler on the raw frame `dt`.
- **Velocity reset (`omega = 0`)** on hidden-tab wake, avatar swap, and Rig
  Studio timeline scrubbing (scrub determinism must hold; see
  `scrub-determinism.test.ts`). The existing `host.spring` `reset` flag is the
  natural carrier.
- **Compatibility:** T0/T1 maximum per `policy.cosmetic-avatar-max-t1`: runtime
  and optional pack physics presets only, no breaking schema change, existing
  clips must load unchanged, parse forward-tolerantly.
- **Sequencing:** deferred behind
  `261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter` and the
  current animation release.

## Outcome Ledger

### Verified Findings

- Cadence is 60/30/6 FPS; stage `dt` clamps 0-50 ms (0-200 ms idle) and the VRM
  layer clamps 1-100 ms; tab wake resets the clock.
- `mixer.ts` calls `host.pose` before props/expressions and `host.spring`
  (with a `reset`/`settleTicks` payload) before eyes, convergence, eye smile.
- An analytical, idle-stable scalar spring and a SpringBone impulse-injection
  pattern already exist in the codebase.
- `desk#surface` is framing-derived; `deskPlaneY` and the keyboard deck world
  position are the real contact references.
- `generated/companion-clip-v2.mjs` is untracked build output; line citations
  into it could not be verified and were replaced by `mixer.ts` sources.

### Confirmed Decisions

- `(2614)=a`: pursue the pin-safe 2nd-order angular spring-damper with
  hierarchical inertial coupling, not a Rapier/Ammo rigid-body ragdoll.
- Two-stage hook: Stage A (core body) before IK/pin, Stage B (free limbs) after
  IK/pin weighted `1 - pinWeight`, final pose feeding `host.spring()`.
- Compatibility ceiling T0/T1 (`policy.cosmetic-avatar-max-t1`).
- Sequenced behind `261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter`.

### Proposals

- ~150 LOC, <0.05 ms/frame budget (unmeasured estimate; benchmark first).
- Poke/impulse input on `head`/`chest` springs.

### Open Questions

- Per-pack preset override versus global defaults for `f`, `zeta`, `r`.
- Rig Studio: live preview toggle and bake-to-clip, versus pure runtime-only.
- Exact free-limb desk collision clamp bounds relative to `deskPlaneY`/keyboard.
- Exact insertion point of Stage A between `host.pose()` and the rig host's
  IK/pin solve, and who owns the call (mixer host versus rig).
- Whether the scrub/determinism contract admits runtime-only inertia, or forces
  bake-to-clip.

### Rejected Alternatives

- Rapier/Ammo WASM rigid-body ragdoll: IK/pin torque fighting, per-VRM collider
  authoring, WASM CPU and bundle cost.
