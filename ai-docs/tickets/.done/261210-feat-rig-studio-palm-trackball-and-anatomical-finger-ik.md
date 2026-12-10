---
title: "Rig Studio 연보라 손등 핸들바(palmTilt/palmRoll) 시점 독립 트랙볼 교체 및 4손가락·엄지 해부학적 각도 제약"
related:
  261201-epic-ws-companion-clip-v2-animation-system: "Rig Studio direct-limb multi-IK authoring layer"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 5e94dee1b8f26e00
completed: 2026-12-11
---

# Rig Studio view-independent palm trackball and strict anatomical finger/thumb IK constraints

## Background

During Rig Studio dogfooding (`ws-vrm-boy`, head-on camera facing the fingertips), two severe hand-manipulation defects surfaced:

1. **Back-of-hand lavender T-handlebar (`palmTilt` / `palmRoll`) collapses to X-axis rotation:**
   - The center knob (`palmTilt`, `limb-viewport.ts:313-318`, `limb-handle-math.ts:86-88,146-148`) projects pointer movement onto the camera plane (`delta`) and swings the back-of-hand stem `s = knobStart - pivot` toward `s + delta`.
   - When the camera looks roughly along the forearm/hand (camera forward `≈ X`, initial stem `s = (0, L, 0)`), every camera-plane delta lies in the YZ plane (`delta = (0, dy, dz)`), forcing `s × (s + delta) = (L * dz, 0, 0)` — collapsing all horizontal drags into X-axis rotation while eliminating pitch/flexion freedom. Dragging along the stem merely stretches it until reaching the MCP pivot triggers `unit()`'s `+X` fallback (a 90° swing from `+Y` in this example), then passing it reverses the stem and produces a 180° swing (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/ik-geometry.ts#L8-L21`).
   - Additionally, the side roll knobs (`palmRoll`, `limb-viewport.ts:294-301,320-322`, `limb-handle-math.ts:54-72`) default an undefined initial press angle to literal `0` (creating an arbitrary first-frame jump on the first valid sample), switch projection planes discontinuously across `abs(rayDirection·axis) < 0.05`, and compute the forearm axis from `MCP midpoint - elbow` instead of `wrist - elbow`.
2. **Impossible finger and thumb IK bends (`solveFinger`, `multi-ik-solve.ts:95-137`):**
   - `mcp` flexion/extension (`:129`) and `abduction`/splay (`:117`) have no anatomical clamps; rearward targets can drive splay toward `±180°`, while MCP uses nonnegative `radial = hypot(gx, gz)` and subtracts the coupled curl angle (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/multi-ik-solve.ts#L116-L130`).
   - PIP/DIP lateral bending and axial twist are unconstrained when converting independent world swings to local quaternions (`:132-137`).
   - The thumb (`fk-baseline.ts:35-38`) shares the identical 4-finger curl model instead of an anatomical CMC opposition cone + MCP/IP hinge model.
   - Flexion axes derive from the currently posed proximal segment (`:109-115`) rather than rest-relative anatomical joint axes, and root local rotation is reconstructed against `hand.worldRotation` (`:137`) instead of the captured root `parentWorldRotation` (`fk-baseline.ts:55`).
   - Outside the exact-tip no-op check (`:105`), the first 3 px movement immediately replaces an arbitrary pre-existing FK finger pose with `pip ∈ [0, 2.3], DIP = 0.65 * PIP`, causing an abrupt pose jump.

## Decisions

- **Unified 2-Phase ticket scope (`(2692)=a`):** Fix both the lavender palm T-handlebar (`Phase 1`) and strict anatomical 4-finger + thumb IK constraints (`Phase 2`) in one sequenced ticket because both modify `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` and rebuild `agents-plugin-tool/internal/wsdashboard/assets/generated/companion-rig-studio-author.mjs`.
  - *Rejected:* Splitting palm handlebar into a separate delegate while deferring finger/thumb limits (`(2692)` option `b` — shared hand/rest frame and bundle rebuild risk duplicate work and merge conflicts).

- **Phase 1 — View-independent `palmTilt` trackball & `palmRoll` fixes:**
  - Replace `palmTilt`'s camera-plane point-swing (`swing(s, s + delta)`) with a **view-independent 2-DOF virtual trackball / arcball rotation** around captured initial hand orientation (deriving two orthogonal screen-space rotation axes from camera right and camera up so horizontal and vertical screen drags ALWAYS produce two independent, well-conditioned palm tilt directions regardless of camera angle, with exact identity at press and no zero-vector pivot singularity).
  - Fix `palmRoll`:
    1. Defer initial reference angle `a0` until the first valid ray sample instead of defaulting undefined `a0` to `0`.
    2. Lock the chosen projection mode (`ringPlane` vs continuous screen-space fallback) at gesture start so crossing `abs(rayDirection·axis) = 0.05` mid-drag never causes an angular discontinuity.
    3. Compute the roll axis from `unit(wrist - elbow)` (falling back gracefully only if degenerate) instead of `MCP midpoint - elbow`.
  - Preserve existing world-space premultiplication, VRM 0.x/1.0 basis removal in `cueHandRotation()`, and `retargetIKCue()` / `orientPalm()` behavior.
  - **Shared ring helper fix (technical):** The `a0` deferral and projection-mode lock land in the shared `ring` closure (`limb-viewport.ts`, `const ring = (basis`) and `ringAngle()` (`limb-handle-math.ts`), so the elbow swivel ring inherits the same continuity repair; the `wrist - elbow` axis change stays palmRoll-only.
    - *Rejected:* A palmRoll-only special case — the swivel ring has the identical `?? 0` and `.05` fallback defect, and patching one caller leaves a divergent copy.

- **Phase 2 — Strict anatomical 4-finger & dedicated Thumb IK constraints:**
  - **Rest-relative anatomical joint frames:** Cache per-avatar rest-pose local axes, palm normal, handedness sign (left vs right), segment lengths, and actual captured `parentWorldRotation` per finger root (never derive the flexion plane from the currently posed proximal segment or assume `hand.worldRotation` equals root parent).
  - **4-finger anatomical limits (enforced on final local joint quaternions, zero lateral bend/axial twist on PIP/DIP):**
    | Joint | Allowed anatomical range | Blocked |
    |---|---|---|
    | MCP flexion / extension | `[-15°, +90°]` | Hyperextension `< -15°`, over-flexion `> +90°` |
    | MCP splay (abduction / adduction) | `[-15°, +15°]`, scaled smoothly down toward `0°` as MCP flexion approaches `+90°` | Rear-target `±180°` wrap, axial twist (`0°`) |
    | PIP flexion (1-axis hinge) | `[0°, +105°]` | Hyperextension `< 0°`, lateral bend, axial twist |
    | DIP flexion (1-axis hinge) | `[0°, +75°]` (coupled preference with PIP, clamped strictly) | Hyperextension `< 0°`, lateral bend, axial twist |
  - **Dedicated Thumb anatomical model (CMC / MCP / IP — separate from 4-finger curl):**
    | Joint | Allowed anatomical range | Blocked |
    |---|---|---|
    | Thumb CMC (Metacarpal) | Anatomical opposition / palmar abduction / flexion cone (`flexion [-15°, +55°]`, `abduction [0°, +60°]`, coupled opposition roll) oriented per left/right handedness | Rearward/dorsal bend through palm, 4-finger plane collapse |
    | Thumb MCP | 1-axis hinge flexion `[-5°, +55°]` (minimal natural adduction) | Hyperextension, backward fold, twist |
    | Thumb IP | 1-axis hinge flexion `[-10°, +75°]` | Extreme hyperextension, lateral bend, twist |
  - **Feasible clamping & activation continuity:** Unreachable fingertip targets (including behind the hand or across the palm) MUST resolve smoothly to the nearest anatomically feasible pose. Seed joint angles from the captured FK baseline and choose the nearest feasible solution so the first 3 px movement from a valid curled FK pose produces a smooth incremental update rather than an abrupt jump.
    - **"Nearest feasible" metric (technical):** Joint bounds are hard constraints. The objective minimizes fingertip position error, plus a small joint-space damping term toward the seed (`λ·|θ - θ_seed|²`, `λ` small enough that reachable targets still converge within the solver tolerance). The seed is the captured FK baseline on the first move and the previous frame's solution afterwards; among equal-error solutions the one closest to the seed wins.
      - *Rejected:* Pure minimum tip error with no seed term — redundant DOFs and unreachable targets let the solution jump between branches across frames, which brings back the activation snap. A soft limit penalty — it lets limits be exceeded, contradicting the strict-bounds contract.
    - **Out-of-range FK baseline (technical):** If a joint's captured baseline angle lies outside its anatomical range (for example, a user-authored FK pose), that joint gets a per-gesture widened bound `[min(lo, θ0), max(hi, θ0)]`. The bound tightens monotonically as the solved angle moves back toward the range, so the joint never moves further out. Once the angle is inside the range, the strict bound applies for the rest of the gesture. In-range baselines (all rest poses, since rest-relative 0° lies in every range) always use the strict bounds.
      - *Rejected:* Snap-clamping at activation — it reintroduces the first-3 px jump this ticket removes and destroys the authored pose on touch. Refusing IK for that finger — it leaves a dead handle with no feedback.
  - Consolidate singular-branch XYZ serialization threshold between `normalizedBoneRotation()` (`bone-gizmo.ts:84-87`) and `quatToEulerXYZ()` (`rotation-writeback.ts:17-22`) at the clip writeback boundary while keeping all intermediate solving in quaternions.

- **Compatibility Tier: `T0` transparent:**
  - Purely Rig Studio frontend authoring interaction and solver math (`companion-rig-studio-author/` -> `generated/companion-rig-studio-author.mjs`). No `clip/v2` schema, MCP tool, daemon store, or runtime playback contract changes; existing clips load and evaluate identically (well within `policy.cosmetic-avatar-max-t1`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

- **Required implementation manuals (read before editing matching paths):**
  - `ai-docs/manuals/companion-pet-rigging.md` (VRM companion manifests, Clip V2 defaults, Rig Studio authoring)
  - `ai-docs/manuals/frontend-typescript.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`)
  - `ai-docs/manuals/live-ui-workflow.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
- **VRM 0.x & 1.0 parity:** Preserve existing normalized-bone conjugation (`bone-gizmo.ts:78-82`) and single right-side VRM0 hand basis removal (`ik-commit.ts:70-80`); test both left and right hands across VRM 1.0 (externally supplied `AvatarSample_M2.vrm`, `ws-vrm-boy.vrm`; neither basename occurs in `git ls-tree -r --name-only HEAD agents-plugin-tool`) and VRM 0.x conventions.
- **Keep quaternion math pure during drag:** Never round-trip through Euler angles inside the drag/solve loop; serialize to XYZ Euler only at clip cue writeback.
- **Rebuild generated bundle:** Always rebuild `agents-plugin-tool/internal/wsdashboard/assets/generated/companion-rig-studio-author.mjs` and verify asset consistency tests pass.

## Prior Art

- Rig Studio direct-limb authoring modules: `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/{limb-handle-math.ts,limb-viewport.ts,limb-transaction.ts,multi-ik-solve.ts,fk-baseline.ts,ik-geometry.ts,ik-commit.ts,bone-gizmo.ts,rotation-writeback.ts}`.
- Existing solver test fixture & browser tests: `multi-ik-fixture.ts`, `multi-ik-solve.test.ts`, and Rig Studio Playwright/unit tests.

## Prior Decisions

- 261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter (2026-12-07, commit): "Every limb drag goes through workspace.limbs begin/move/end so preview equals runtime; no direct bone or document writes from the viewport layer." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/limb-handle-math.ts, limb-viewport.ts, multi-ik-solve.ts, fk-baseline.ts, limb-baseline.ts, bone-gizmo.ts, rotation-writeback.ts |
| scope.surface | cross-module | Exported palmTilt, palmRoll, BaselineSource/BaselineSnapshot and quaternion writeback connect viewport, capture, solver and cue authoring modules |
| scope.new_public_symbol | no | No new external API named; phases repair existing authoring exports |
| scope.new_type_contract | yes | Phase 2 extends baseline capture with rest-relative anatomical axes, palm normal and handedness |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/multi-ik-solve.test.ts, limb-handle-math.test.ts, limb-viewport.test.ts; agents-plugin-tool/internal/wsdashboard/companion_rig_studio_limb_handles_browser_test.go |
| complexity.reuse_points | confirmed | Shared quaternion math, baseline capture, workspace.limbs transactions, cueHandRotation and existing Node/browser fixtures |
| complexity.side_effect_risk | moderate | Shared ring helper also serves elbow swivel; quaternion serialization affects other authoring rotations |
| risk.correctness | high | Joint-frame reconstruction, constrained thumb opposition and gesture continuity must agree across handedness and VRM versions |
| risk.fit | moderate | Nearest-feasible objective and baseline feasibility policy need precise acceptance criteria |
| risk.test | high | Head-on degeneracies, posed baselines, joint bounds and real-avatar browser coverage span math and viewport integration |
| risk.security_or_contract | moderate | Preserve FK/IK ownership, raw clip AST and VRM basis/writeback behavior; no new daemon or MCP surface |

## Phases

### Phase 1: View-independent `palmTilt` trackball and `palmRoll` axis/continuity repair

**Goals:**
- Replace `palmTilt` camera-plane point-swing in `limb-handle-math.ts` and `limb-viewport.ts` with a view-independent 2-DOF virtual trackball/arcball rotation anchored to the captured initial hand orientation, guaranteeing two orthogonal rotational DOFs even when the camera faces the fingertips head-on (camera forward aligned with forearm/hand) and eliminating the pivot-crossing `180°` flip.
- Repair `palmRoll`: defer initial `a0` capture to the first valid ray intersection, lock projection mode per gesture to eliminate the `0.05` threshold discontinuity, and compute the roll axis from `wrist - elbow` rather than `MCP midpoint - elbow`.
- Rebuild `agents-plugin-tool/internal/wsdashboard/assets/generated/companion-rig-studio-author.mjs`.

**Deferred to Phase 2:**
- `solveFinger` rest-relative anatomical frames, 4-finger limits, and dedicated Thumb kinematics.

**Verification:**
- Unit tests in `companion-rig-studio-author/` explicitly asserting:
  - Head-on camera view (`cameraForward ≈ forearm/hand`, `stem ⊥ cameraForward`): horizontal and vertical drags of center `palmTilt` produce two linearly independent rotation axes (NOT collapsed onto X), zero rotation on stationary press, and smooth bounded rotation when dragging across the projected MCP pivot (no `180°` flip).
  - `palmRoll`: undefined press ray followed by valid move ray yields smooth near-zero initial delta (not `angle - 0` snap); crossing `abs(ray·axis) = 0.05` stays continuous; roll axis matches `unit(wrist - elbow)`.
  - Elbow swivel ring regression: same undefined-press deferral and `0.05` crossing continuity through the shared ring helper.
  - Both left and right hands, transient FK mode and active IK cue retargeting mode.
- From `agents-plugin-tool/frontend/`, run `npm run typecheck`, `npm test` (Node test runner), and `npm run build` separately (`agents-plugin-tool/frontend/package.json` scripts). Verify Go asset routes with `TestCompanionRigStudioAuthorAssetDevRoot` and `TestCompanionRigStudioAuthorModuleRoutes` in `agents-plugin-tool/internal/wsdashboard/companion_rig_studio_author_asset_test.go`.

### Result (c13fd087cf) - 2026-12-11

- `palmTilt(start, delta, forward, radius)` (`limb-handle-math.ts`) is now a view-independent trackball. Only the camera-plane part of the knob displacement counts. The rotation axis is `unit(cross(deltaScreen, forward))`, so horizontal drags rotate about camera up and vertical drags about camera right. The angle is `min(π, |deltaScreen| / stemLength)`, premultiplied in world space. A zero delta returns `start` exactly, and the gesture no longer uses a pivot point. `limb-viewport.ts` still applies axis/plane locks to the knob delta through `dragPosition`.
- The shared ring closure (elbow swivel and palmRoll) now:
  - locks `ringMode()` (`"ring"` when `|pressRay·axis| ≥ .05`, otherwise `"screen"`) once at press;
  - passes the locked mode to every `ringAngle()` call;
  - defers `a0` to the first valid sample, so the first emitted delta is exactly 0.
- `rollAxis(wrist, elbow, palm, stem)` returns `unit(wrist − elbow)` and falls back to the palm direction and then the stem only when that is degenerate. palmRoll uses it. `cueHandRotation()`, `retargetIKCue()` and the transaction routing are unchanged.
- Tests (`limb-handle-math.test.ts`, `limb-viewport.test.ts`, `limb-palm-frame.test.ts`) cover:
  - head-on camera along the forearm, where horizontal and vertical drags give independent rotation axes, neither on X;
  - identity on a stationary press;
  - continuous, bounded rotation across the projected MCP pivot;
  - undefined-press deferral and `.05` crossings in both directions, for roll and swivel;
  - a roll axis equal to `wrist − elbow` with an offset MCP midpoint;
  - left and right hands, with transient and cue-owned handles;
  - real-fixture owned-cue writeback in VRM1 and VRM0 cue space.
  The old point-swing tilt assertions were replaced because they encoded the superseded contract.
- Verification:
  - `npm run typecheck`: PASS.
  - `npm test`: PASS (2982 passed, 3 Chromium/acceptance skips unrelated to this change).
  - `npm run build`: PASS (bundle rebuilt).
  - `go test ./internal/wsdashboard -run 'TestCompanionRigStudioAuthorAssetDevRoot|TestCompanionRigStudioAuthorModuleRoutes' -count=1` (WS_/WERKSCHAFT_ env stripped): PASS.

### Phase 2: Rest-relative anatomical 4-finger and dedicated Thumb IK constraints

**Goals:**
- Extend `fk-baseline.ts` and `limb-baseline.ts` to capture rest-relative anatomical joint axes, palm normal, and handedness sign, and use the already captured actual per-finger-root `parentWorldRotation` (`agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/fk-baseline.ts#L47-L56`; `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/limb-baseline.ts#L36-L48`).
- Refactor `solveFinger` in `multi-ik-solve.ts` into:
  1. A **4-finger anatomical solver** enforcing final local joint limits (MCP flexion `[-15°, +90°]`, flexion-scaled splay `[-15°, +15°]`, zero MCP twist; PIP 1-axis hinge `[0°, +105°]`; DIP 1-axis hinge `[0°, +75°]`; zero PIP/DIP lateral bend or twist).
  2. A **dedicated Thumb solver** modeling CMC opposition/abduction/flexion cone + MCP `[-5°, +55°]` + IP `[-10°, +75°]` with left/right handedness parity.
  3. Baseline-seeded smooth activation continuity (no abrupt snap on first 3 px drag from an arbitrary valid FK curl) and nearest-feasible clamping for unreachable/behind-hand targets.
- Unify the near-singular XYZ Euler branch threshold between `normalizedBoneRotation()` (`bone-gizmo.ts`) and `quatToEulerXYZ()` (`rotation-writeback.ts`).
- Rebuild `agents-plugin-tool/internal/wsdashboard/assets/generated/companion-rig-studio-author.mjs`.

**Verification:**
- Unit tests covering:
  - Impossible/behind-hand/sideways targets for index, middle, ring, little, and thumb on BOTH left and right hands — verifying every output local joint angle remains strictly within its anatomical bounds and PIP/DIP have zero lateral bend or axial twist.
  - Thumb opposition arc (touching index/pinky tip vs extended open thumb) stays anatomically natural and distinct from 4-finger curl.
  - Tiny 3 px first drag from an existing curled FK pose produces continuous small joint deltas without snapping.
  - Out-of-range FK baseline (e.g. MCP hyperextended past `-15°`): the first small drag produces a continuous delta, the joint never moves further outside its range, and it stays within strict bounds once it has re-entered the range.
  - Non-hand parent frame test verifying root local rotation uses captured `parentWorldRotation` rather than assuming `hand.worldRotation`.
  - VRM 0.x and VRM 1.0 basis preservation + unified Euler boundary test.
- Full frontend build/unit suite + Rig Studio browser smoke verification (testing head-on palm tilt/roll and finger/thumb drags on externally supplied VRM `ws-vrm-boy.vrm` / `AvatarSample_M2.vrm` (not tracked under `agents-plugin-tool/`; provision before browser acceptance)).

### Result (f3891c4df1) - 2026-12-11

Commits: 1a6526c0f0 (type spine), 9d0ddf4c55 (rest capture), 69f5e36fdf (solver), b3270059e8 (browser smoke), f3891c4df1 (review fix).

- **Rest frames (`fk-baseline.ts`, `limb-baseline.ts`):**
  - `BaselineSnapshot.hands[side]` holds a `HandRest`: handedness (+1 left, −1 right), plus a unit `palmNormal` and an `across` axis (index → little) in the hand's rest-aligned frame.
  - `HandRest.fingers[f].segments` holds rest child translations: middle in root, distal in middle, tip in distal.
  - Both paths use one shared `deriveHandRest()`:
    - `palmNormal = −handedness · unit(cross(unit(first + last knuckle), unit(last − first)))`. This gives palms-down for VRM1 and VRM0, left and right.
    - `captureBaseline` derives the frame from pose-invariant local translations, or takes `BaselineSource.rest` when present.
    - `limbBaseline` caches it once per humanoid from `node.position`, only when the finger roots are direct children of the hand. Otherwise capture derives it from world positions.
  - Fewer than two knuckles leaves the side absent.
- **Solver (`finger-ik.ts`; `solveFinger` in `multi-ik-solve.ts` delegates to it):**
  - It solves in the captured root `parentWorldRotation` frame and writes local quaternions directly, so a non-hand parent is handled.
  - Anatomical joint angles are the solver's coordinates, and output quaternions are composed only from axis-angle products. Clip Euler serialization stays at writeback.
  - Each joint uses a right-handed frame (flexion F, splay S, rest direction D) with `q = R(F,b)·R(S,a)·R(D,c)`. Splay is the middle angle, so flexion up to 105° decodes uniquely.
  - Four-finger bounds, in degrees:
    - MCP: flexion [−15, 90], splay ±15·cos(max(0, flexion)), twist 0.
    - PIP: [0, 105]. DIP: [0, 75]. Lateral bend and twist are 0 on both.
  - Thumb:
    - CMC: palmar abduction [0, 60] and flexion toward the little finger [−15, 55], with coupled pronation roll 0.4·abd + 0.3·max(0, flex). The roll sign turns the ulnar side toward −n′, so the pad faces the fingers. It is mirrored by handedness.
    - MCP [−5, 55] and IP [−10, 75] are strict one-axis hinges, flexing toward 30° palmar from the ulnar direction.
  - The optimizer is bounded projected Levenberg–Marquardt with an analytic Jacobian. The objective is tip error / chain length² + 1e-9 · |θ − θ_seed|²_W, where W prefers DIP ≈ .65·PIP.
  - A bounded 5⁴ coarse escape search runs only for moves longer than 3% of chain length that the local solve leaves unreached.
  - Seeds:
    - `limb-transaction.ts` passes the last accepted solution as `SolveOptions.seed`. A finger without one seeds from the baseline.
    - Bounds widen per solve to `[min(lo, θ_seed), max(hi, θ_seed)]`.
    - Coupled splay widens only by the seed's excess over its envelope.
    - Together these mean an out-of-range FK joint never moves further out and stays strict once back inside.
  - An unchanged or already-converged goal returns the seed quaternions bit-exactly. This keeps the 5040-order transaction test exact.
  - `fingerIKAvailable()` gates fingertip handle availability on a valid rest frame.
- **Euler threshold:** `quaternionEulerXYZ()` in `bone-gizmo.ts` is the single XYZ extractor, with a clamped `m13` and the singular branch at |m13| ≥ 1 − 1e-12. Both `normalizedBoneRotation()` (VRM0 x/z conjugation kept) and `quatToEulerXYZ()` call it.
- **Review fix (lite, Important):** locking the Phase 1 ring mode let a drag cross grazing incidence and flip roll or swivel by π. `RingMode` now records the side the press ray faced, and `ringAngle` skips samples from the other side, which holds the last angle.
- **Tests:**
  - `hand-rest.test.ts` and `limb-stage.test.ts` cover derivation, pose invariance, the cache and the Euler boundary.
  - `finger-ik.test.ts` (71 tests) covers:
    - all five fingers on both hands, for VRM1, VRM0 and a non-hand parent;
    - targets behind the hand, through the palm, sideways and far away, which stay inside strict bounds with zero hinge bend/twist and come within a 5° brute-force grid optimum;
    - reachable targets within 1e-8 m;
    - thumb opposition versus an open thumb, with mirrored parity;
    - 3 px continuity from a curled FK pose with DIP ≠ .65·PIP;
    - an MCP baseline at −25° and the excess-splay case;
    - bit-exact re-solve.
  - Updated `multi-ik-solve.test.ts`: feasible-target reach replaces the superseded planar DIP = .65·PIP test, and the abduction test now uses 12°.
  - Grazing-crossing tests for roll and swivel on both hands fail without the guard.
  - The browser test gained head-on palm tilt and roll, plus index and thumb tip drags, for both hands.
- **Verification:**
  - `npm run typecheck`: PASS.
  - `npm test`: PASS (3066 tests, 3063 passed, 0 failed, 3 existing Chromium acceptance skips).
  - `npm run build`: PASS (54 bundles, 0 warnings).
  - `go test ./internal/wsdashboard -run 'TestCompanionRigStudioAuthorAssetDevRoot|TestCompanionRigStudioAuthorModuleRoutes' -count=1` (WS_/WERKSCHAFT_ stripped): PASS.
  - `go test -tags browser ./internal/wsdashboard -run '^TestCompanionRigStudioLimbHandlesBrowser$'` (Playwright 1.65.2, synthetic VRM): PASS, 21/21 scenarios.
- **Not run:** browser acceptance on the real `ws-vrm-boy.vrm` / `AvatarSample_M2.vrm` avatars, which are not available on this machine. It is still open.
