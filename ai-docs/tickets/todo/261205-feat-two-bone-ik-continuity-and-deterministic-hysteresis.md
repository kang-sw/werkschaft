---
title: "Two-Bone IK 솔버 기하 연속화 및 결정론적 분기 히스테리시스 통합"
---

# Two-Bone IK Solver Geometric Continuity & Deterministic Branch Hysteresis

## Background

During dogfooding of `avatarsample_m2/clips-v2/wave.clip2.json` (right-hand waving IK with `rot_of: "chest"`, `rot: [-88, ["add", 90, ["osc", 26, 1.35, 0.22]], -6]`, `pole: ["rel", "shoulder_r", -0.42, -0.3, 0.14]`, and an equidistant target arc `x: -0.31 ± 0.06`, `z: 0.32 ± 0.035`), the elbow and upper/lower arm visibly snapped ("popping") during playback.

A source-level audit of the v2 world-space solver (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-solvers.js`) identified two confirmed mathematical/geometric discontinuities and two conditional singularities (while ruling out XYZ Euler `Y = 90°` conversion itself, since `companion-clip-v2/track.ts:82` and `math.ts:57` convert Euler angles directly into continuous quaternions):

1. **Forearm half-twist 180° branch cut (definite bug, `:334` and desk-lock `:130`):** The solver computes `twist = inverse(qLower) * qHand`, canonicalizes hemisphere (`if (twist.w < 0) twist = -twist`), extracts `half = atan2(dot(twist.xyz, forearmAxis), twist.w)`, and rotates `qLower` by `half`. Crossing 180° residual flips `half` from `+89.9995°` to `-89.9995°` (a ~180° forearm snap for a 0.002° change), and lacks a conditioning guard near 180° perpendicular wrist swing (`dot ≈ 0 && w ≈ 0`).
2. **Hard-step head avoidance on unnormalized pole (definite bug, `:310`; default `avoid: true` in `compile.ts:201`):** Even when a clip authors an explicit `pole`, default avoidance adds an outward bias (`0.28`) plus a discontinuous ON/OFF head-away bias (`0.28`) strictly when `distance(target, head) < armLength * 0.65`. Crossing that spherical boundary abruptly jumps the elbow plane even on an equidistant shoulder-target arc. Adding fixed constants to an unnormalized pole also makes bias strength depend on authored pole magnitude and avatar scale.
3. **Pole projection degeneracy (`:317`):** When `p⊥ = p - dir * dot(p, dir)` drops below `1e-8` squared length, the solver abruptly swaps to world-down or world-X fallback axes; near collinearity, normalization amplifies tiny target changes into large elbow-plane swings.
4. **Unconstrained upper/lower-arm minimal swing (`:325`):** Both `qUpper` and `qLower` are constructed via `setFromUnitVectors` from the current FK bone direction rather than a pole-aligned bend-plane frame, allowing axial roll drift and antiparallel swing-axis snaps.

Additionally, Rig Studio currently evaluates preview and captured frames with stateless `scrub: true` (`dashboard-companion-rig-studio-preview.js:131`, `playback.ts:201`), whereas live playback adds frame-dependent exponential damping (`dashboard-companion-vrm-avatar.js:478`). Adding live-only hysteresis would cause Rig Studio previews and multiframe captures to diverge from live runtime playback.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** No wire protocol, MCP schema, SQLite store, or `clip2.json` schema breaking changes. Existing clips continue to compile and run with smoother, snap-free kinematics.
- **Owner `(2391)=a` — Integrated geometric continuity + shared deterministic branch hysteresis:** Fix all four deterministic geometric discontinuities first, then add deterministic previous-pose continuity/hysteresis (forearm twist unwrapping, near-degenerate pole carry-over, and multi-candidate closest-branch selection) in a shared deterministic evaluation path so Rig Studio scrubbing/multiframe capture and live companion playback match identically.
  - *Rejected alternatives:*
    - `(2391)=b` (geometry-only stateless `eval(t)`): cannot globally select a continuous half-twist branch across ±180° from instantaneous orientation alone.
    - `(2391)=c` (live-only online hysteresis): causes Rig Studio preview/capture to diverge from live playback and makes pose depend on scrub direction or playback history.

## Constraints

- **Scrub & capture determinism:** Evaluating a clip at time `t` via Rig Studio scrubbing, multiframe sequence capture, or live playback must produce identical joint orientations (independent of prior random seek history or FPS jitter).
- **Performance:** No extra file I/O or per-frame heap churn (`new THREE.Vector3`/`Quaternion` allocations inside hot evaluation loops); reuse scratch vectors/quaternions and keep per-clip deterministic trajectory/state lightweight and invalidated cleanly on clip/avatar edit.
- **No silent goal violation:** Candidate branch selection (hysteresis) must only choose among mathematically equivalent or near-degenerate valid branches (e.g., unwrapped ±2π twist branches, smooth fallback pole direction near collinearity, hemisphere-aligned quaternion continuity) — never flip to the opposite elbow side that violates an authored non-degenerate `pole`.
- **Single-file size & line endings:** Keep modified files under 40,960 bytes where applicable (split helpers cleanly if approaching limit) and preserve LF line endings; never edit `.gitattributes`.

## Phases

### Phase 1: Geometric Continuity, Conditioned Swing-Twist, and Shared Deterministic Hysteresis

1. **Fix deterministic geometric discontinuities in `createWorldSolvers().arm()` (and desk-lock parity) (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-solvers.js`):**
   - **Smooth, scale-consistent avoidance (`:310`):** Normalize the base pole direction (when non-zero) before blending avoidance biases, replace the hard step at `armLength * 0.65` with a C1 smoothstep ramp over a transition band (e.g., inner/outer radius fraction of `armLength`), and attenuate avoidance gracefully when an explicit clip `pole` is authored so authored poles remain respected while preventing head collisions smoothly.
   - **Degenerate pole continuity (`:317`):** Replace the discontinuous `1e-8` world-down/world-X jump with a smooth blending zone near collinearity that prefers the carried/previous valid orthogonal pole direction (projected onto the new target plane) before falling back to a continuous anatomical reference axis (e.g., chest-relative down/back rather than abrupt world-X).
   - **Pole-aligned bone frame construction (`:325`):** Construct upper-arm and lower-arm world orientations using a stable bend-plane frame anchored by the solved limb axis and solved elbow-bend normal (calibrated against rest-pose bone axes from the VRM rig adapter), eliminating antiparallel `setFromUnitVectors` roll snaps while preserving rest-pose T/A-pose roll alignment.
   - **Conditioned swing-twist forearm redistribution (`:334` and desk-lock `:130`):** Compute the axial twist component of `inverse(qLower) * qHand` around the forearm axis with a conditioning guard when the twist quaternion norm `sqrt(w² + proj²)` approaches zero (smoothly decaying redistribution weight near 180° perpendicular wrist swing), and compute the allocated half-twist from an **unwrapped continuous twist angle** rather than a raw principal `[-π, π]` branch cut.

2. **Shared deterministic branch continuity & multi-candidate hysteresis across Rig Studio and live playback:**
   - Introduce a lightweight per-arm solver continuity state (`prevTwistAngle`, `prevPoleDir`, `prevUpperQ`, `prevLowerQ`) passed explicitly into the solver (rather than hidden globals).
   - Implement multi-candidate branch selection for multi-valued solver choices:
     - **Twist branch candidates:** Given raw principal twist `θ ∈ (-π, π]`, evaluate unwrapped candidates `{θ - 2π, θ, θ + 2π}` (bounded to anatomically reachable forearm range) and select the candidate minimizing angular jump from `prevTwistAngle` (with hysteresis margin so oscillation near ±180° never chatters).
     - **Near-degenerate pole / frame candidates:** When pole projection falls inside the near-collinear band, evaluate candidate orthogonal normals (previous carried pole projected onto the current plane vs anatomical reference) and pick the candidate minimizing combined quaternion angular distance `2 acos(|dot(q, qPrev)|)` on upper/lower arm without violating non-degenerate authored poles.
   - **Determinism across scrub, capture, and live runtime:**
     - Ensure both Rig Studio `scrub` evaluation (`dashboard-companion-rig-studio-preview.js`, `companion-clip-v2/playback.ts`) and live playback derive continuity state deterministically from canonical fixed-step evaluation from `t = 0` (or cached fixed-step checkpoint state keyed by clip revision + avatar rest signature, e.g., every N fixed steps, stepping forward cleanly to target `t` on seek/capture) so random seeks, forward/reverse scrubbing, multiframe capture, and live playback produce identical, snap-free poses.
     - Handle loop wrap-around cleanly (reset or seam-align continuity state deterministically at loop boundary without permanent drift across repeated loops).

3. **Verification & regression tests (`agents-plugin-tool/frontend/src/lib/companion-clip-v2/`):**
   - Add real Three.js solver continuity tests reproducing the exact `wave.clip2.json` configuration (`rot_of: "chest"`, `rot: [-88, 90 ± 26, -6]`, `pole: ["rel", "shoulder_r", -0.42, -0.3, 0.14]`, equidistant arc) plus targeted stress tests for:
     - Forearm residual twist sweeping continuously across ±180° (assert max per-frame forearm angular delta stays bounded, zero ~180° snaps).
     - Target sweeping smoothly across the `armLength * 0.65` head-avoidance boundary (assert continuous elbow position and bounded angular velocity).
     - Target sweeping through near-collinear pole configuration and antiparallel rest-to-raised arm transitions (assert finite unit quaternions and bounded angular delta).
     - Determinism parity: random scrub at `t`, forward playback arriving at `t`, and repeated loop iterations at `t` produce matching elbow positions and upper/lower/hand orientations within tight tolerance.
   - Run full frontend unit tests (`npm test` in `agents-plugin-tool/frontend`), build bundles if any TS sources change, and verify Go/wsdashboard tests referencing companion clip assets pass.
