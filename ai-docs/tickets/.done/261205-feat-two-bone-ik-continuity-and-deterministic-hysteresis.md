---
related:
  - 261205-feat-rig-studio-multiframe-sequence-capture: related
  - 261126-feat-ws-companion-vrm-engine: predecessor
title: "Two-Bone IK 솔버 기하 연속화 및 결정론적 분기 히스테리시스 통합"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e0e6a05d24ab54f7
sage-review-completeness-reviewed: e0e6a05d24ab54f7
completed: 2026-12-05
---

# Two-Bone IK Solver Geometric Continuity & Deterministic Branch Hysteresis

## Background

The cited dogfood fixture `avatarsample_m2/clips-v2/wave.clip2.json` is absent from this checkout (`rg -n --glob '*.json' --glob '*.ts' --glob '*.js' 'rot_of.*chest|shoulder_r.*-0.42|wave\.clip2\.json|avatarsample_m2' .` found no matching fixture; only test/mockup references), so the stated right-hand waving configuration and observed elbow/upper/lower-arm popping are unverified here.

A source-level audit of the v2 world-space solver (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-solvers.js#L295-L338`) identified two confirmed mathematical/geometric discontinuities and two conditional singularities (while ruling out XYZ Euler `Y = 90°` conversion itself, since `agents-plugin-tool/frontend/src/lib/companion-clip-v2/track.ts#L82-L97` and `agents-plugin-tool/frontend/src/lib/companion-clip-v2/math.ts#L57-L69` convert Euler angles directly to quaternion components):

1. **Forearm half-twist 180° branch cut (definite bug, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-solvers.js#L334-L338` and desk-lock `#L130-L136`):** The solver computes `twist = inverse(qLower) * qHand`, canonicalizes hemisphere (`if (twist.w < 0) twist = -twist`), extracts `half = atan2(dot(twist.xyz, forearmAxis), twist.w)`, and rotates `qLower` by `half`. Analytically, crossing 180° residual flips `half` from `+89.9995°` to `-89.9995°` (a ~180° forearm snap for a 0.002° change), and lacks a conditioning guard near 180° perpendicular wrist swing (`dot ≈ 0 && w ≈ 0`).
2. **Hard-step head avoidance on unnormalized pole (definite bug, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-solvers.js#L310-L315`; default `avoid: true` in `agents-plugin-tool/frontend/src/lib/companion-clip-v2/compile.ts#L194-L203`):** Even when a clip authors an explicit `pole`, default avoidance adds an outward bias (`0.28`) plus a discontinuous ON/OFF head-away bias (`0.28`) strictly when `distance(target, head) < armLength * 0.65`. Crossing that spherical boundary abruptly jumps the elbow plane even on an equidistant shoulder-target arc. Adding fixed constants to an unnormalized pole also makes bias strength depend on authored pole magnitude and avatar scale.
3. **Pole projection degeneracy (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-solvers.js#L317-L320`):** When `p⊥ = p - dir * dot(p, dir)` drops below `1e-8` squared length, the solver abruptly swaps to world-down or world-X fallback axes; near collinearity, normalization amplifies tiny target changes into large elbow-plane swings.
4. **Unconstrained upper/lower-arm minimal swing (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-solvers.js#L325-L332`):** Both `qUpper` and `qLower` are constructed via `setFromUnitVectors` from the current FK bone direction rather than a pole-aligned bend-plane frame, allowing axial roll drift and antiparallel swing-axis snaps.

Additionally, Rig Studio preview currently evaluates with stateless `scrub: true` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-preview.js#L131-L134`, `agents-plugin-tool/frontend/src/lib/companion-clip-v2/playback.ts#L201-L216`), whereas live playback adds frame-dependent exponential damping (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js#L478-L494`). The captured-frame portion is pending `261205-feat-rig-studio-multiframe-sequence-capture`. Adding live-only hysteresis would cause Rig Studio previews and multiframe captures to diverge from live runtime playback.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** No wire protocol, MCP schema, SQLite store, or `clip2.json` schema breaking changes. Existing clips continue to compile and run with smoother kinematics. The internal solver change adds no persisted or cross-version surface.
- **Owner `(2391)=a` — Integrated geometric continuity + shared deterministic branch hysteresis:** Fix all four deterministic geometric discontinuities first, then add deterministic previous-pose continuity/hysteresis (forearm twist unwrapping, near-degenerate pole carry-over, and multi-candidate closest-branch selection) in a shared deterministic evaluation path so Rig Studio scrubbing/multiframe capture and live companion playback match identically.
  - *Rejected alternatives:*
    - `(2391)=b` (geometry-only stateless `eval(t)`): cannot globally select a continuous half-twist branch across ±180° from instantaneous orientation alone.
    - `(2391)=c` (live-only online hysteresis): causes Rig Studio preview/capture to diverge from live playback and makes pose depend on scrub direction or playback history.

- (2405) Technical: Use arm-length-normalized smoothstep avoidance with tunable inner/outer band and explicit-pole attenuation, selected by continuity and authored-pole regression tests. Rejected: fixed world-unit thresholds, which vary across avatar scales.
- (2406) Technical: Use dimensionless pole-projection conditioning thresholds, projected prior pole, then chest-relative rest-pose anatomical reference; tune the blend band with singularity tests. Rejected: abrupt world-axis fallback, which recreates the discontinuity.
- (2407) Technical: Calibrate bone-local longitudinal and bend axes from immutable avatar rest transforms, keyed by avatar rest signature; preserve T/A-pose roll alignment. Rejected: calibration from animated FK, which makes results history-dependent.
- (2408) Technical: Rank equivalent twist branches by prior unwrapped angle with a tested hysteresis margin; do not impose new anatomical joint limits absent authored limits. Extend candidate centers around the previous winding rather than limiting all history to one principal turn. Rejected: arbitrary reachable-range clamps, which change authored motion.
- (2409) Technical: Use a canonical fixed-step trajectory from zero with optional checkpoints that preserve exactly the same recurrence; keys include clip revision, avatar rest signature, solver version and all pose-affecting evaluation inputs. Exact final-time sampling must derive from the canonical preceding step without mutating checkpoints. Rejected: frame-delta-driven continuity, which fails seek/FPS parity. Choose step size and checkpoint spacing through convergence and bounded-work measurements.

- (2410) Confirmed technical/announced: Use smooth loop-aware twist redistribution retaining authored hand orientation and pole. For odd 2π wrist winding, exact 50% forearm allocation yields to continuous one-cycle periodic poses because both are mathematically incompatible. Rejected: seam jumps, doubled pose period, and dropping loop support.
- (2411) Confirmed announced default: Deterministic solver parity covers fixed authored inputs or identical supplied input trajectories; preserve existing live dynamic-signal integration (engine.test.ts:68–77; value.ts:114–121). Different input histories need not match. Rejected: trajectory recording infrastructure and freezing live reactive semantics.

## Constraints

- **Scrub & capture determinism:** Evaluating a clip at time `t` via Rig Studio scrubbing, multiframe sequence capture, or live playback must produce identical solver joint orientations for fixed authored inputs or identical supplied input trajectories (independent of prior random seek history or FPS jitter). Different dynamic-input histories are outside this equality contract; preserve live oscillator integration. Host presentation damping is outside solver-pose equality; tests compare the shared solved pose before that follower.
- **Performance:** No extra file I/O or per-frame heap churn (`new THREE.Vector3`/`Quaternion` allocations inside hot evaluation loops); reuse scratch vectors/quaternions and keep per-clip deterministic trajectory/state lightweight and invalidated cleanly on clip/avatar edit.
- **No silent goal violation:** Candidate branch selection (hysteresis) must only choose among mathematically equivalent or near-degenerate valid branches; loop-aware redistribution may adjust the forearm share as explicitly permitted by (2410) (e.g., unwrapped twist candidates subject to the loop redistribution rule (2410), smooth fallback pole direction near collinearity, hemisphere-aligned quaternion continuity) — never flip to the opposite elbow side that violates an authored non-degenerate `pole`.
- **Single-file size & line endings:** Keep modified files under 40,960 bytes where applicable (split helpers cleanly if approaching limit) and preserve LF line endings; never edit `.gitattributes`.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

## Prior Decisions

- 261126-feat-ws-companion-vrm-engine (2026-11-27, Result (5ee670eb)): "Implemented pure analytical 2-bone shoulder-elbow-hand IK with elbow pole vectors, VRM 0.x/1.0 parity, and zero-allocation hot-path scratch pools." — bearing: supports
- 261205-feat-rig-studio-multiframe-sequence-capture (2026-12-05, Decisions): "Agent MCP scope only; no user-facing `Strip` UI button; this ticket extends the agent-invoked `studio.capture` path and frontend offscreen sequence compositor." — bearing: constrains
- 7ae5be46d (2026-12-01, commit): "Keep Co-Lead pose, breakout, gestures, speech, and the live follower as host behavior. Compose legacy targets through the in-memory sampler and keep .vrma exclusive." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-solvers.js; agents-plugin-tool/frontend/src/lib/companion-clip-v2/{track.ts,math.ts,compile.ts,playback.ts}; agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-preview.js; agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js |
| scope.surface | cross-module | solver, companion-clip-v2 evaluator, Rig Studio preview, VRM rig adapter, and live avatar runtime; no public endpoint or MCP symbol |
| scope.new_public_symbol | no | no new exported/public symbol is named; Phase 1 proposes internal continuity state |
| scope.new_type_contract | yes | Phase 1 item 2 proposes explicit per-arm state (`prevTwistAngle`, `prevPoleDir`, `prevUpperQ`, `prevLowerQ`) shared across solver, preview/capture, and live playback |
| scope.test_surface | new-files | Phase 1 item 3 adds real Three.js continuity/stress tests under agents-plugin-tool/frontend/src/lib/companion-clip-v2/; existing tests include scrub-determinism.test.ts and engine.test.ts |
| complexity.reuse_points | confirmed | existing `createWorldSolvers().arm()` and desk-lock solver (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-solvers.js#L204-L227`, `#L255-L343`), clip `playback.eval` (`agents-plugin-tool/frontend/src/lib/companion-clip-v2/playback.ts#L201-L216`), Rig Studio `rig.frame` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-preview.js#L131-L134`), and shared rig adapter `solvers.arm`/`mixer.frame` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-rig.js#L298-L320`) |
| complexity.side_effect_risk | high | shared solver changes alter upper/lower/hand orientations and continuity state across preview, capture, loop wrap, and live playback |
| risk.correctness | high | four geometric discontinuities, twist/pole branch selection, and exact cross-path pose parity are all in scope |
| risk.fit | moderate | the change reuses existing solver/playback/rig boundaries but introduces explicit continuity state across JS and TypeScript paths |
| risk.test | high | Phase 3 requires Three.js stress tests, random-seek/forward/loop parity, frontend tests, and Go/wsdashboard asset tests |
| risk.security_or_contract | low | the ticket records T0 and explicitly excludes wire protocol, MCP schema, SQLite store, and clip2 schema changes |

## Phases

### Phase 1: Geometric Continuity, Conditioned Swing-Twist, and Shared Deterministic Hysteresis

1. **Fix deterministic geometric discontinuities in `createWorldSolvers().arm()` (and desk-lock parity) (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-solvers.js`):**
   - **Smooth, scale-consistent avoidance (`:310`):** Normalize the base pole direction (when non-zero) before blending avoidance biases, replace the hard step at `armLength * 0.65` with a C1 smoothstep ramp over a transition band (e.g., inner/outer radius fraction of `armLength`), and attenuate avoidance gracefully when an explicit clip `pole` is authored so authored poles remain respected while preventing head collisions smoothly.
   - **Degenerate pole continuity (`:317`):** Replace the discontinuous `1e-8` world-down/world-X jump with a smooth blending zone near collinearity that prefers the carried/previous valid orthogonal pole direction (projected onto the new target plane) before falling back to a continuous anatomical reference axis (e.g., chest-relative down/back rather than abrupt world-X).
   - **Pole-aligned bone frame construction (`:325`):** Construct upper-arm and lower-arm world orientations using a stable bend-plane frame anchored by the solved limb axis and solved elbow-bend normal (calibrated against rest-pose bone axes from the VRM rig adapter), eliminating antiparallel `setFromUnitVectors` roll snaps while preserving rest-pose T/A-pose roll alignment.
   - **Conditioned swing-twist forearm redistribution (`:334` and desk-lock `:130`):** Compute the axial twist component of `inverse(qLower) * qHand` around the forearm axis with a conditioning guard when the twist quaternion norm `sqrt(w² + proj²)` approaches zero (smoothly decaying redistribution weight near 180° perpendicular wrist swing), and compute the allocated forearm share from an **unwrapped continuous twist angle**, using a nominal half share and smooth loop-aware redistribution under (2410) rather than a raw principal `[-π, π]` branch cut.

2. **Shared deterministic branch continuity & multi-candidate hysteresis across Rig Studio and live playback:**
   - Introduce a lightweight per-arm solver continuity state (`prevTwistAngle`, `prevPoleDir`, `prevUpperQ`, `prevLowerQ`) passed explicitly into the solver (rather than hidden globals).
   - Implement multi-candidate branch selection for multi-valued solver choices:
     - **Twist branch candidates:** Center candidates on the previous winding as settled in (2408). Given raw principal twist `θ ∈ (-π, π]`, compute `k = round((prevTwistAngle - θ) / (2π))` and evaluate unwrapped candidates `{θ + 2π(k-1), θ + 2πk, θ + 2π(k+1)}` (without introducing new anatomical clamps) and select the candidate minimizing angular jump from `prevTwistAngle` (with hysteresis margin so oscillation near ±180° never chatters).
     - **Near-degenerate pole / frame candidates:** When pole projection falls inside the near-collinear band, evaluate candidate orthogonal normals (previous carried pole projected onto the current plane vs anatomical reference) and pick the candidate minimizing combined quaternion angular distance `2 acos(|dot(q, qPrev)|)` on upper/lower arm without violating non-degenerate authored poles.
   - **Determinism across scrub, capture, and live runtime:**
     - Ensure both Rig Studio `scrub` evaluation (`dashboard-companion-rig-studio-preview.js`, `companion-clip-v2/playback.ts`) and live playback derive continuity state deterministically from canonical fixed-step evaluation from `t = 0` (or cached fixed-step checkpoint state keyed by clip revision + avatar rest signature, e.g., every N fixed steps, stepping forward cleanly to target `t` on seek/capture) so random seeks, forward/reverse scrubbing, multiframe capture, and live playback produce identical, snap-free solved poses under (2411). Preserve the existing live oscillator integration contract; replay identical supplied input trajectories where available, and use fixed authored inputs for stateless scrub parity. Do not infer historical input from a current-value cache key. Keep host presentation damping separate from the shared solved pose.
     - Handle loop wrap-around cleanly (use smooth loop-aware redistribution and deterministic seam alignment as settled in (2410), including odd-winding loops, without drift across repeated loops; preserve authored hand orientation and pole while relaxing exact 50% forearm allocation where required).

3. **Verification & regression tests (`agents-plugin-tool/frontend/src/lib/companion-clip-v2/`):**
   - Add an in-repository synthetic fixture encoding the reported parameters below (the external dogfood asset is unavailable), and real Three.js solver continuity tests reproducing the `wave.clip2.json` configuration (`rot_of: "chest"`, `rot: [-88, 90 ± 26, -6]`, `pole: ["rel", "shoulder_r", -0.42, -0.3, 0.14]`, equidistant arc) plus targeted stress tests for:
     - Forearm residual twist sweeping continuously across ±180° (assert max per-frame forearm angular delta stays bounded, zero ~180° snaps).
     - Target sweeping smoothly across the `armLength * 0.65` head-avoidance boundary (assert continuous elbow position and bounded angular velocity).
     - Target sweeping through near-collinear pole configuration and antiparallel rest-to-raised arm transitions (assert finite unit quaternions and bounded angular delta).
     - Determinism parity: random scrub at `t`, forward playback arriving at `t`, and repeated loop iterations at `t` under fixed inputs or identical supplied trajectories produce matching elbow positions and upper/lower/hand orientations within tight tolerance. Include odd 2π wrist-winding loops and verify seam continuity with unchanged authored hand orientation/pole; test distinct live input histories retain their existing behavior rather than asserting false cross-history parity.
   - Run full frontend unit tests (`npm test` in `agents-plugin-tool/frontend`), build bundles if any TS sources change, and verify Go/wsdashboard tests referencing companion clip assets pass.

### Result (1804fe513) - 2026-12-05

Landed in `c945b7125..1804fe513` (`9a2c0376a`, `a05738d09`, `4f1347e38`, `2f52a38c6`, `1804fe513`).

- **Solver (`dashboard-companion-vrm-clip-solvers.js`):** `createClipWorldSolvers` now returns `createArmState`/`copyArmState`/`restSignature`, and `C.clipSolverVersion = 2`. Each arm takes an explicit `ArmContinuity` state (`twist`/`twistBranch`/`twistBias`, `pole`, `upper`/`lower`). Biases are added to a normalized pole, and head avoidance uses a smoothstep over 0.55–0.75 arm lengths. An authored pole scales the biases by 0.35. Pole projection is conditioned dimensionlessly (band 0.04/0.22). In the near-degenerate band, the solver ranks the projected prior pole against a chest-relative anatomical reference by frame quaternion distance, using a hemisphere-aligned blend. Upper and lower orientations come from bend-plane frames calibrated from the rest offsets, so the `setFromUnitVectors` swings are gone. Forearm twist is unwrapped by lifting it across three candidates with a 0.15 rad hysteresis margin. Redistribution gain is a smoothstep from 0.05 to 0.2. The lift is retained exactly where the gain is positive, after review fix `4f1347e38`. Desk lock shares the same twist helper.
- **Shared deterministic path (`dashboard-companion-vrm-clip-rig.js`):** `rig.frame` accepts `config.continuity = {key, inputs?, time, duration, loop, at}`. With a descriptor, canonical fixed steps run with h = 1/30 s. A checkpoint is kept every 15 steps, capped at 128 with deterministic thinning. Replays use a separate mixer whose prop, grip and expression side effects are restored afterwards. The final sample uses a peek of the preceding step, so checkpoints are never mutated. Reset is keyed on descriptor key, `inputs` identity, rest signature and solver version, and never on per-frame targets (review fix `2f52a38c6`). Looping clips reduce time to the first cycle and add the per-cycle winding W. Odd winding uses a continuous `twistBias` ramp (2410), so poses repeat exactly once per cycle. A scrub frame without a descriptor is stateless. Live frames without a descriptor carry state forward from the last canonical peek.
- **Wiring:** `player.ts` `continuity()` covers the active slot only and returns null when the slot is released or fading. It also returns null for reactive programs: `ValueProgram.dynamic` and `CompiledClip/Program.reactive` mark `sig`/`clock` usage, and those clips keep online carry instead of history rebuilt from current values (review fix `1804fe513`, Decision 2411). Live `renderClip` (`dashboard-companion-vrm.js`) and the Rig Studio preview both pass descriptors. Studio supplies its constant neutral targets as `inputs`.
- **Tests:** `ik-continuity.test.ts` and `ik-determinism.test.ts` drive real Three.js with an in-repo synthetic wave fixture (`rot_of: chest`, `rot [-88, 90±26, -6]`, `pole ["rel","shoulder_r",-0.42,-0.3,0.14]`, equidistant arc). They cover:
  - twist sweeps across ±180° and through the singular band;
  - the head-avoid boundary;
  - explicit pole side;
  - near-collinear and antiparallel arm sweeps;
  - rest roll;
  - scrub, forward, reverse and loop parity at ≤1e-6;
  - odd-winding seam (0.00314 rad per 2 ms) and exact periodicity;
  - random-seek twist (max step 0.00785 rad);
  - FPS-jitter live parity with fresh targets on every frame;
  - a reactive signal-frequency IK clip crossing 10 principal cuts without a snap;
  - replay leaving props untouched;
  - bounded replay work.
- **Measurements:** wave poses at 30, 60 and 120 Hz were identical (maximum elbow and quaternion difference 0). Replay frames per seek: cold seek to 20 s 600, warm forward 2, back-scrub 7, thinned back-scrub after a 600 s seek 152. In live jitter, 179 warm frames needed 112 replay steps, at most 2 per frame.
- **Verification:**
  - `npm run verify`: 1096 tests, 1094 pass, 0 fail, 2 existing optional skips.
  - `node build.mjs`: pass.
  - Classic `frontend-companion-phone-grip` + `clip-v2-runtime`: 14/14 pass.
  - `go test ./internal/wsdashboard/ -run 'Clip|Rig|Asset' -count=1`: ok.
  - `GOOS=windows go vet ./internal/wsdashboard/...`: OK.
  - The broad classic `frontend-companion-*` suite has 10 failures (messenger, entry and stage layout). The same suite on a base `c945b7125` archive has 14 failures, a superset that includes the VRM stage narrow-pause test.
  - The full `go test ./internal/wsdashboard/` run has 9 failures (gesture catalog, icons, conversation, whiteboard). Their test files and the source they exercise are unchanged since base.
- **Review:** `code-review-lite` returned 3 Important findings and 0 Critical (`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@e5e1c8ca/review-paths/7a09d4ae-01-findings.md`). All three are fixed, in `4f1347e38`, `2f52a38c6` and `1804fe513`.
- **Decisions:**
  - T0: no wire, schema or store change.
  - Reactive (`sig`/`clock`) live clips are deliberately outside canonical replay, per 2411. Their odd-winding loops therefore keep continuous online twist without the periodic bias.
  - Loop redistribution covers the root clip loop only.
  - Inside the near-degenerate band, live pole carry is sampled from live frames.
  - `dashboard-companion-vrm.js` is 39,186 bytes, close to the 40,960 limit.
