---
title: "Companion VRM clip/v2.1 스키마 · Go T0 저장/로더 · 공용 평가기/5-슬롯 믹서 · 내장 모션 포팅"
parent: 261201-epic-ws-companion-clip-v2-animation-system
---

# Companion VRM clip/v2.1 Schema, Go T0 Storage/Loader, Unified Evaluator & Built-in Motion Porting

## Background

Today the Companion VRM live dashboard runtime (`dashboard-companion-vrm-avatar.js`, `vrm-colead.js`, `vrm-pose.js`, `vrm-phone-tap.js`, `vrm-ik.js`, `vrm-clip.js`) and Control Rig Studio (`dashboard-companion-rig-studio-stage.js`, `model.js`, `timeline.js`) run separate animation stacks with three incompatible IK solvers. `vrm-ik.js` caches `chestPos` at load time, `ws-companion-clip/v1` ignores `prop` and `socket_handoff` in JS, built-in gesture IDs (`wave`, `point`, `headrub`, `coffee`, `dangle`) have no VRM pose implementation, and Rig Studio caps keyframes at 8 while destructively coercing clip JSON on save.

This first implementation child of `261201-epic-ws-companion-clip-v2-animation-system` establishes the complete `ws-companion-clip/v2` (battle-hardened v2.1) runtime foundation: schema contract + shared Go/JS conformance corpus, T0-safe Go `clips-v2/` storage/validator/transitive-closure loader, unified TypeScript evaluator + 5-slot layer stack mixer + `v1 -> v2` adapter, bundled `std` asset library + built-in motion porting, live runtime wiring, and a non-destructive AST guard in Rig Studio (leaving the full interactive Rig Studio v2 co-authoring UI redesign to Child #2).

## Decisions

### 1. Compatibility Tier: T0 Transparent (`(1854)=a`)

- **Decision**: Store authoritative v2 clips exclusively in `<pack>/clips-v2/<key>.clip2.json` and expose additive optional v2 routes/catalog fields (`clips_v2` / `/clips-v2/...`), leaving legacy `<pack>/clips/<key>.clip.json` untouched and continuing to support v1 packs through an in-memory `v1 -> v2` adapter.
- **Source-backed T0 verdict**:
  - In existing `0.54.0` binaries, `companion_pack_clips.go:494-504` rejects any file in `clips/` whose `schema` is not `ws-companion-clip/v1` and omits it from the loaded clip map and revision (`companion_pack_clips.go:724-747`), while legacy `PUT` (`companion_pack_clip_routes.go:422`) overwrites `clips/<key>.clip.json` and legacy `DELETE` (`companion_pack_clip_routes.go:454`) deletes both `clips/<key>.clip.json` and `<key>.vrma`. Storing v2 in `clips/` would therefore be T3 (destructive overwrite on downgrade-edit-return).
  - By isolating v2 files under `clips-v2/<key>.clip2.json`, old `0.54.0` daemons never scan, reject, strip, or overwrite `clips-v2/` during normal reads, v1 edits, or v1 deletes; pack directory traversal/export must preserve `clips-v2/` intact, and reopening with the new daemon reads `clips-v2/` cleanly while still playing legacy `clips/*.clip.json` via the `v1 -> v2` adapter.
- **Rejected**: Same-path `clips/<key>.clip.json` with a T3 minor bump (`v0.55.0`); rejected by owner `(1854)=a` so v2 ships safely on `develop` (`0.54.x`).

### 2. Compact Instruction JSON Grammar (`ws-companion-clip/v2`, v2.1) (`(1849)=a`, `(1850)=a`, `(1851)=a`)

- **Header**:
  ```json
  {
    "schema": "ws-companion-clip/v2",
    "key": "phone_check",
    "mask": "touched",
    "blend": "override",
    "dur": 2.5,
    "fade": [0.22, 0.30],
    "loop": [0.85, 2.20],
    "steps": [ ... ]
  }
  ```
  - `schema`: literal `"ws-companion-clip/v2"`.
  - `key`: logical clip key matching safe key pattern (no path separators, no `..`).
  - `mask`: `"touched"` (default) | `"full"` | `"upper"` | `"arms"` | `"head"` | `"hands"` | `"face"` | string array of whitelisted VRM humanoid bone names / channel domains.
  - `blend`: `"override"` (default) | `"add"` (single spelling; `"additive"` rejected).
  - `dur`: optional positive finite number (seconds); defaults to `max(cue.t + cue.dur)` when omitted; required when `loop` is absent/false and all cues have `dur == 0` with waveforms or blends.
  - `fade`: optional `[fadeInSec, fadeOutSec | "hold"]` (default `[0.22, 0.22]`).
  - `loop`: optional `false` | `true` (loop `[0, dur]`, requires positive finite `dur`) | `[tIn, tOut]` (`0 <= tIn < tOut`).
- **Timebase & Timeline**:
  - Persisted format allows **canonical absolute `["at", t]` only** (`t >= 0`, non-decreasing). Convert seconds to an **integer millisecond timebase** (`Math.round(t * 1000)` / exact decimal validation) at parse time to prevent `0.1 + 0.2` binary float drift.
  - Reject persisted relative `["+", dt]` (Studio UI may offer relative shift tools in Child #2, always serializing canonical `["at", t]`).
  - Inside a loop `[tIn, tOut]`, any cue starting in `[tIn, tOut)` with `t + dur > tOut` is a **validator hard error**.
- **Unified Opcode Arity — `[op, ...requiredArgs, { opts }?]`**:
  - `["at", t]` — sets current cue timestamp (`t` literal finite non-negative number).
  - `["mark", name]` — named timeline marker (`name` literal non-empty string). Half-open forward edge-trigger `[t_prev, t_curr)` during playback firing host `onMark(name)`; silent during scrubbing; if `mark == tOut`, fires on loop wrap exit without double-firing at `tIn`.
  - `["bone", boneName, rx, ry, rz, opts?]` — VRM 1.0 normalized Euler `XYZ` degrees (`rx/ry/rz` ValueExpr scalars). `opts`: `{ dur?, ease? }`.
  - `["pose", { "<boneName>": [rx, ry, rz], ... }, opts?]` — lowered at compile time into individual named `bone` channels; duplicate same-cue direct writes to the same bone after lowering are rejected. `opts`: `{ dur?, ease? }`.
  - `["hips", posExpr, rotExpr?, opts?]` — `posExpr` (`Point` or `Vec3` scaled by `hipsHeight` ratio), optional `rotExpr` (`[rx, ry, rz]`). `opts`: `{ dur?, ease?, arc?, via?, offset? }`.
  - `["ik", effector, targetExpr, opts?]` — `effector`: `"hand_l" | "hand_r" | "head"` (`"foot_l" | "foot_r"` reserved and rejected with clear diagnostic in v2.1). `targetExpr`: `Point` ValueExpr or `["pin"]` (capture pos+rot in `hips` space at `t_cue-`). `opts`: `{ dur?, ease?, w?, rot?, rot_of?, aim?, pole?, split?, tip?, solver?, avoid?, arc?, via?, offset? }`.
    - Mutually exclusive orientation sources: `rot_of` and `aim` cannot both be set on the same cue; `rot` composes locally on top of `rot_of`/`aim` (or stands alone).
    - `tip`: `"wrist"` (default) | `"index"` (index fingertip target for phone tapping).
    - `solver`: `"two_bone"` (default) | `"phone_tap"` | `"desk_reach"` | `"desk_lock"` (closed-loop native solvers invoked inside `L3a`).
    - `split`: `[0..1]` scalar for `ik head` neck/head distribution in `L3b`.
    - `arc`: `[dx, dy, dz]` parabolic bulge `4u(1-u)*arc` during transition; `via`: `Point` quadratic Bezier midpoint (mutually exclusive with `arc`).
    - `offset`: `[dx, dy, dz]` gizmo bias added in target frame so Studio edits patch one literal without growing AST depth.
  - `["ik_off", effector, opts?]` — dedicated disable opcode (`opts`: `{ dur?, ease? }`). Freezes the `t_start-` target while ramping weight to `0` so simultaneous `prop hide` never yanks the limb toward `[0,0,0]`.
  - `["prop", propId, placement, opts?]` — `placement`: `["attach", socket]` | `["world", pointExpr]` | `["detach"]`. `opts`: `{ show?, dur?, ease?, pos?, rot?, rot_of?, aim?, offset?, w?, arc?, via? }`. Supports computed palm sockets `palm_l` / `palm_r` and anchor sockets (`desk#spot`, `hand_l`, `hand_r`, `head#*`).
  - `["look", targetExpr, opts?]` — eye gaze target (`Point` or `["dir", yaw, pitch]` or `"camera"`). `opts`: `{ dur?, ease?, w? }`.
  - `["expr", exprName, weightExpr, opts?]` — facial expression weight `[0..1]`. `opts`: `{ dur?, ease? }`.
  - `["reflex", channel, state, opts?]` — `channel`: `"blink" | "saccade" | "lipsync" | "spring"`; `state`: `"auto" | "on" | "off"`. `opts`: `{ w? }`. Arbitrated by highest active weight `> 0.5` (tie-break `off > on > auto`).
  - `["blend", assetRef, opts?]` — `assetRef` literal string (`"std:..."` or pack clip key). `opts`: `{ id?, mode?, side?, mirror?, w?, speed?, dur?, ease?, loop? }`.
    - `id`: explicit instance handle; when omitted on `mode: "override"`, implicit slot `(mask, side)` supersedes any prior instance in the same slot with crossfade `dur`.
    - `side` (`"left" | "right"`) and `mirror: true` are **mutually exclusive** (validator rejects both together).
    - `mode`: `"override"` (default) | `"add"`. Internal `mode: "add"` blends route strictly to `L2 Additive` so they never pollute `L1` `mask: "touched"`.
  - `["blend_off", handleOrRef, opts?]` — dedicated disable opcode targeting an explicit `id` handle or `(assetRef, side?)` slot (`opts`: `{ id?, side?, dur?, ease? }`).
  - **Easing enum**: `"linear" | "ease_in" | "ease_out" | "ease_in_out" | "ease_out_back" | "spring" | "step"`.
  - **Unknown opcodes**: Validator warns/rejects strictly in Go/JS conformance tests; parser defines a single deterministic policy across Go and JS (reject unknown opcodes in schema v2 validation; forward unknown header fields are forbidden by strict schema validation so malformed LLM output fails loud at write time).
  - **Rejected**: Variadic trailing keyword tuples (`["w", 0.2], ["w", 0.8], ["off"]`), Lua, text DSL, string expression parser, `mod` opcode.

### 3. Uniform Value Graph & Static Type System (`(1853)=a`)

- **Static structure vs dynamic value boundary**: `at`, `loop`, `blend` asset key, `id`, `mark`, `bone` name, `effector`, `propId`, `exprName`, `reflex` channel/state, `solver`, `tip`, `ease`, `mode`, `side`, `mirror` are compile-time literals. Every numeric/vector/point value slot accepts a Uniform Value Graph node (`<= 64` AST nodes per expression).
- **3 static types**: `Scalar`, `Vec3` (displacement/direction/Euler), `Point` (position in world/eval space).
  - `["add", a, b]`: `Scalar+Scalar -> Scalar`, `Vec3+Vec3 -> Vec3`, `Point+Vec3 -> Point`, `Vec3+Point -> Point`. **`Point + Point` is a static validator error.**
  - `["sub", a, b]`: `Scalar-Scalar -> Scalar`, `Vec3-Vec3 -> Vec3`, `Point-Point -> Vec3`, `Point-Vec3 -> Point`.
  - `["mul", a, b]`: `Scalar*Scalar -> Scalar`, `Vec3*Scalar -> Vec3`, `Scalar*Vec3 -> Vec3` (both operands accept arbitrary expressions).
  - `["lerp", a, b, u]`: matching endpoint types (`Scalar`/`Vec3`/`Point`), `u: Scalar`.
  - `["clamp", x, lo, hi]`, `["abs", x]`, `["min", a, b]`, `["max", a, b]`, `["remap", x, inLo, inHi, outLo, outHi]` (clamped linear remap): `Scalar`.
  - `["x", v]`, `["y", v]`, `["z", v]` (`Vec3`/`Point` -> `Scalar`); `["vec", x, y, z]` (`Scalar x 3` -> `Vec3`).
  - `["pos_of", anchor]` -> `Point`; `["uv_of", surfaceAnchor, u, v, lift?]` -> `Point`; `["rel", anchor, x, y, z]` -> `Point` (anchored to live bone/stage frame; `shoulder_l`/`shoulder_r` use `chest` orientation frame to prevent clavicle IK feedback loops; arm lengths normalized by `upperArm + lowerArm`).
  - `["local", anchor, x, y, z]` -> `Vec3` (`anchor.rot * [x, y, z]`) so `["add", ["uv_of", ...], ["local", "phone#screen", 0, 0, ["osc", ...]]]` or `["add", ["pos_of", anchor], ["local", anchor, ...]]` offsets cleanly in rotated anchor frames.
  - `["osc", amp, hz, phase?]` -> `Scalar`: `phase` is in **cycles `[0..1]`**. During live playback, each `osc` node maintains a 1-float accumulated phase (`accPhase += eval(hz) * dt`) so dynamic signal-driven `hz` has zero phase jump; during Rig Studio scrubbing with pinned constant signals, `∫ hz dt == hz * t` matches deterministically.
  - `["pulse", amp, hz, duty?, phase?]` -> `Scalar` (duty `(0, 1)`, phase in cycles `[0..1]`).
  - `["noise", amp, hz, seed?]` -> `Scalar` (stateless deterministic hash of `(t_total, seed)`).
  - `["clock", name, mult?, offset?]` -> `Scalar` (engine-owned harmonic phase carrier, e.g. `"typing"`, `"breath"`, `"idle"`).
  - `["sig", signalName]` -> `Scalar` (registered host signals such as `mood.energy`, `speech.amp`, `speech.env`, `rail.vel`, `rail.vel.smooth`, `working.weight`; unknown signals fail validation or resolve via registry missing-value policy = `0` when registered optional).
  - Every computed numeric result is guarded with `Number.isFinite` (non-finite runtime results like `mul(1e200, 1e200)` fail safely / clamp to `0`).

### 4. Exact 5-Slot Layer Stack & Frame Execution Order (`(1852)=a`)

Every live dashboard tick and Rig Studio preview tick evaluates the same pipeline in strict order:
1. **`L0 Base`**: Full-body base pose (`std:colead` native generator or exclusive `.vrma`).
2. **`L1 Action`**: Override pose tracks. For `mask: "touched"`, each track's mask weight is `0` before its first cue and ramps `0 -> 1` over its first cue's `dur` (blending from live `L0` pose); when an `ik` effector targets an arm, its touched set includes clavicle, upper arm, lower arm, and hand.
3. **`L2 Additive`**: Additive clips plus all internal `blend(mode: "add")` outputs routed here (never leaking into `L1` mask). Clips with `blend: "add"` forbid `ik`, `prop`, `look`, and `reflex` opcodes at validation time. Additive quaternions apply VRM 0.x `(-x, y, -z, w)` conjugation on 0.x rigs.
4. **`L3a Body/World IK & Props`**: Topological sort of active `L3a` IK & prop nodes (`<= 8` nodes; cycles within a stage rejected at compile time or broken via `t_start-` snapshot on handoffs). Evaluates arm IK (`two_bone`, `phone_tap`, `desk_reach`, `desk_lock`, `tip: "index"`, soft reach clamp `0.94..0.995`, 50% forearm twist transfer, auto-clavicle, default anti-singularity elbow pole, torso/head forearm clearance) and world/body-attached props with ref-counted ownership across crossfading clips.
5. **`L3b Head/Neck Gaze`**: `ik head` (`split`) — reads post-`L3a` prop/hand anchors (e.g., `phone#screen`) accurately.
6. **`L3c Head-Anchored IK & Props`**: IK & props anchored to `head#*` (e.g., `head#chin`, `head#cheek`, glasses adjust) so head rotation never detaches self-contact.
7. **`L4 Face & Physics`**:
   1. Expression updates (including host fallback recipes & auto-neutral)
   2. VRM SpringBone update (on scrub jumps `|Δt| > 0.1s` or backward seek, reset SpringBones + run 8–12 settle ticks)
   3. Eye-only `lookAt`
   4. Near-distance eye convergence
   5. `Fcl_EYE_Joy` / eye-smile morph
- Live runtime feeds the stack output into the existing engine-owned per-bone smoothing follower; Rig Studio previews the pre-filter pose deterministically given `(t_total, t_release, stagedInputs, captureCtx)`.
- Dual-clock playback contract: `eval(t_total, t_release)` wraps cue clocks inside `[tIn, tOut)` while continuous waveforms (`osc`/`pulse`/`noise`) and looping child `blend` instances run on unwrapped `t_total`; mid-loop stop sets `t_release` and shifts outro cues to blend smoothly from `eval(t_release-)`.
- Channel cue lookup compiles into sorted per-channel segment tables searched in `O(log N)`.

### 5. Reference Example (`phone_check`)

```json
{
  "schema": "ws-companion-clip/v2",
  "key": "phone_check",
  "mask": "touched",
  "blend": "override",
  "fade": [0.22, 0.30],
  "loop": [0.85, 2.20],
  "steps": [
    ["at", 0.00],
    ["prop", "phone", ["attach", "desk#spot"], { "show": true, "rot_of": "desk#spot" }],
    ["blend", "fx/breath-calm", { "id": "breath", "mode": "add" }],

    ["at", 0.15],
    ["ik", "hand_l", ["pos_of", "phone#grip"], { "rot_of": "phone#grip", "arc": [0, 0.06, 0], "dur": 0.25, "ease": "ease_out" }],
    ["blend", "hand/phone-grip", { "side": "left", "dur": 0.20 }],

    ["at", 0.42], ["mark", "grab"],
    ["prop", "phone", ["attach", "palm_l"], { "dur": 0.10 }],
    ["ik", "hand_l", ["rel", "chest", 0.18, -0.14, 0.34], { "dur": 0.35, "ease": "spring" }],
    ["ik", "head", ["pos_of", "phone#screen"], { "split": 0.48, "dur": 0.30 }],
    ["look", ["pos_of", "phone#screen"], { "dur": 0.25 }],
    ["expr", "curious", 0.5, { "dur": 0.25 }],

    ["at", 0.85], ["mark", "tap_loop"],
    ["ik", "hand_r", ["uv_of", "phone#screen", 0.45, 0.52, ["add", 0.025, ["pulse", -0.022, 3.2, 0.35]]], { "tip": "index", "solver": "phone_tap", "dur": 0.28, "ease": "spring" }],
    ["blend", "hand/point", { "side": "right", "dur": 0.20 }],

    ["at", 2.20], ["mark", "putdown"],
    ["ik_off", "hand_r", { "dur": 0.28 }],
    ["blend_off", "hand/point", { "side": "right", "dur": 0.20 }],
    ["prop", "phone", ["attach", "desk#spot"], { "rot_of": "desk#spot", "dur": 0.25 }],
    ["ik_off", "hand_l", { "dur": 0.30 }]
  ]
}
```

### 6. Engine Boundary & v1 Adapter

- **Kept outside clip format**: beat state machines (`dizzy`/`knock`/yawn timers; clips emit `mark` -> `onMark`), global smoothing followers, `std:colead` base pose solver, DOM breakout/scroll-bounce/SpringBone kick, expression fallback recipes, eye convergence, glow/accent/laptop variant.
- **`v1 -> v2` adapter**: converts legacy `ws-companion-clip/v1` `.clip.json` in memory at load time, preserving v1's off-by-1 segment easing semantics, `ease_out_back`, `duration_s`, `fade: [0.22, 0.22]` / `"hold"`, and `mark` -> `onMark`.
- **Sub-clip preloading**: Go loads the transitive closure of `blend` refs (depth `<= 4`, cycle check, pinned file opens, invalid local key fails without silently falling back to `std`), and JS preloads the full closure before activating a clip so initial frames never pop.

## Constraints

- **Required Implementation Conventions manuals** (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/frontend-typescript.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/companion-pet-rigging.md` (VRM companion manifest & Control Rig Studio contract)
- **Performance & File-Touch Budget (`performance.md`)**: Keep live pack/clip state in memory, avoid extra disk touches on interactive frame ticks, bound file size to `256 KiB` per clip, `<= 64` AST nodes per ValueExpr, `<= 4` `blend` DAG depth, `<= 32` active expanded blend instances, `<= 8` active `L3` IK/prop nodes per frame.
- **File size & bundle budgets**:
  - Non-exempt source files `< 40,960 B` (split cleanly by responsibility across small TS/Go modules).
  - Test files `< 3,000` lines.
  - Frontend bundle gzip budgets: dashboard VRM bundle `<= 300 KiB`, Rig Studio bundle `<= 360 KiB`.
  - Zero `:has(` CSS selectors; never edit `.gitattributes` or `dashboard.tmpl` directly.
- **Tauri preservation**: Keep Tauri intact throughout `0.54.x`.
- **Verification expectations**:
  - Go: `go test ./internal/wsdashboard/... -count=1` and `GOOS=windows go vet ./...`.
  - Node/JS: `npm run build` in `agents-plugin-tool/frontend/` (checking gzip budgets) and full Node suite with `env -u WS_PLAYWRIGHT_MODULE`.
  - Shared Go + JS golden conformance corpus tests pass identically on both runtimes.
  - T0 compatibility tests verify downgrade-edit-return (legacy v1 PUT/DELETE does not overwrite or remove `clips-v2/<key>.clip2.json`) and pack export/reinstall preservation.
  - Real-VRM Playwright visual QA on both VRM 1.0 (`AvatarSample_M2.vrm`, `ws-vrm-boy.vrm`) and VRM 0.x (`6493143135142452442.vrm`) exercising idle, `wave`, `phone_check`, `coffee`, `headrub`, and Rig Studio v2 non-destructive preview with zero console/page errors and visual inspection of captured PNGs.

## Prior Art

- Go pack & clip storage/routes: search for `companion_pack_clips.go`, `companion_pack_clip_routes.go`, `companion_pack_schema.go`, `companion_pack_file_unix.go`, `companion_pack_file_windows.go` under `agents-plugin-tool/internal/wsdashboard/`.
- Frontend VRM runtime & Rig Studio: search for `dashboard-companion-vrm-*.js` and `dashboard-companion-rig-studio-*.js` under `agents-plugin-tool/internal/wsdashboard/assets/` and TypeScript sources under `agents-plugin-tool/frontend/`.

## Phases

### Phase 1: Schema v2.1 Contract, Golden Conformance Corpus & Go T0 `clips-v2/` Storage, Validator & Closure Loader

- **Goal**: Establish the canonical `ws-companion-clip/v2` validation contract shared by Go and JS, implement T0-isolated `clips-v2/<key>.clip2.json` storage/loading/authoring routes in `internal/wsdashboard`, and lock down security, caps, and T0 backward compatibility with tests.
- **Deliverables**:
  1. Shared golden conformance test corpus (`testdata/companion-clip-v2-conformance.json` or equivalent directory readable by both Go and Node tests) containing positive and negative fixtures for: opcode arity & mutually exclusive options, duplicate JSON keys, NaN/Infinity literals & overflow expressions, bone whitelist, `Point + Point` rejection, `["local", ...]` typing, `t + dur > tOut` loop violation, `side + mirror` mutual exclusion, `ik`/`prop`/`look`/`reflex` forbidden inside `blend: "add"`, `dur` requirement for zero-dur waveform clips, `../` key traversal, `blend` DAG cycles, depth `> 4`, instance fan-out `> 32`, and `256 KiB` byte cap.
  2. Go v2 validator & schema dispatcher (`companion_pack_clips_v2.go` or cleanly split files `< 40,960 B`) implementing strict JSON duplicate-key checks, finite number checks, bone whitelist, ValueExpr type/node-cap (`<= 64`) checks, and integer-ms timeline checks without breaking `ws-companion-clip/v1`.
  3. Go T0-isolated `clips-v2/` storage & pinned transitive-closure loader reusing `openCompanionPackFile`: loads pack-local `clips-v2/<key>.clip2.json` and transitive `blend` closure (`depth <= 4`, cycle check, pack byte budget; invalid local key fails explicitly without falling through to `std`), exposes additive optional `clips_v2` catalog metadata and version-isolated v2 GET/PUT/DELETE routes, verifies `If-Match` against both pack revision and on-disk bytes of the target clip/dependencies, and ensures pack export/archive/reinstall preserves `clips-v2/`.
- **Verification**:
  - Go tests pass all golden conformance fixtures, pinned-open path-traversal checks, transitive-closure/cycle/fan-out checks, `If-Match` on-disk drift 409 checks, and T0 downgrade-edit-return + export/reinstall preservation tests.
  - `GOOS=windows go vet ./...` passes cleanly.

### Phase 2: Shared `clip/v2` Compiler, Uniform Value Graph Evaluator, 5-Slot Layer Stack Mixer & `v1 -> v2` Adapter

- **Goal**: Build the modular TypeScript `ws-companion-clip/v2` engine shared by live Dashboard and Rig Studio, passing the identical golden conformance corpus and providing deterministic O(log N) evaluation, dual-clock loops, 5-slot L0..L4(`L3a`/`L3b`/`L3c`) mixing, and lossless `v1 -> v2` adaptation.
- **Deliverables**:
  1. Cleanly split TypeScript modules under `agents-plugin-tool/frontend/` (compiled via the `frontend-typescript.md` pipeline into `internal/wsdashboard/assets/generated/`, each file `< 40,960 B`):
     - Validator & segment compiler (100% pass on the shared golden conformance corpus; own-key maps; integer ms ticks; `pose` lowering + same-cue duplicate write rejection; compile-time mirroring with VRM 1.0 XYZ Euler -> quaternion shortest-arc `slerp`, finger curl sign flip, never mirroring props/`uv_of`/world anchors).
     - Uniform Value Graph evaluator (`Point`/`Vec3`/`Scalar`, `<= 64` nodes, `local`/`pos_of`/`uv_of`/`rel` chest-aligned shoulder frame, live 1-float `osc` phase integration + constant-signal scrub determinism, `pulse`, stateless seeded `noise`, `clock`, `sig`, `x/y/z/vec/add/sub/mul/lerp/clamp/abs/min/max/remap`, finite-result guard).
     - Dual-clock loop & outro evaluator (`eval(t_total, t_release)`, `O(log N)` per-channel segment lookup, `mark` half-open `[t_prev, t_curr)` `onMark` edge triggers, `blend` `(mask, side)` / `id` supersede, DAG depth `<= 4` & active instance cap `<= 32`, closure preloader).
     - 5-slot layer stack mixer implementing exact `L0 -> L1 (per-track touched mask incl. full arm chain on IK) -> L2 (internal add blends routed here; VRM 0.x quaternion conjugation) -> L3a (topo-sorted IK+props `<= 8`, `arc`/`via`/`offset`, `ik_off` frozen target, `pin` hips-relative pos+rot capture, soft reach `0.94..0.995`, 50% forearm twist, auto-clavicle, default pole, torso/head clearance, `phone_tap`/`desk_reach`/`desk_lock` & `tip: "index"`, ref-counted prop ownership & `palm_l`/`palm_r` sockets) -> L3b (`ik head` split gaze) -> L3c (head-anchored IK & props) -> L4 (expr fallbacks -> SpringBone with scrub reset/settle -> eye lookAt -> eye convergence -> `Fcl_EYE_Joy`; discrete `reflex` arbitration)`.
     - In-memory `v1 -> v2` adapter preserving v1 easing off-by-1 shift, `ease_out_back`, `duration_s`, `fade: [0.22, 0.22]` / `"hold"`, and `mark` -> `onMark`.
- **Verification**:
  - Node unit tests pass the shared golden conformance corpus identically to Go and cover dual-clock loop/interrupt, `osc` dynamic-`hz` phase continuity vs scrub determinism, `L1` touched-mask & internal `add` -> `L2` routing, `L3a`/`L3b`/`L3c` topo-sort (chin-rest + gaze, 2-hand prop handoff, `ik_off` + `prop hide`), mirroring, VRM 0.x/1.0 conjugation, `v1 -> v2` parity, and fan-out caps.
  - Frontend build succeeds within gzip budgets (`<= 300 KiB` dashboard / `<= 360 KiB` Rig Studio).

### Phase 3: Bundled `std` Asset Library, Built-in Motion Porting, Live Runtime Wiring & Rig Studio Non-Destructive Guard

- **Goal**: Author the bundled `std` clip/v2 asset library, port built-in Companion motions and previously empty gesture IDs onto `clip/v2`, wire the live Dashboard VRM runtime to the unified evaluator/mixer, and protect v2 clips from destructive edits in existing Rig Studio until Child #2's UI redesign lands.
- **Deliverables**:
  1. Bundled `std` v2 library (`std:hand/open`, `std:hand/phone-grip`, `std:hand/point`, `std:hand/fist`, `std:hand/peace`, `std:fx/breath-calm`, `std:fx/nod`, `std:fx/headshake`, `std:pose/idle-relaxed`) and ported built-in Companion gesture/activity clips (`wave`, `point`, `headrub`, `coffee`, `dangle`, `phone_check`, `laptop_work` overlay, `nod`, `shake`, `cheer`) validated against the v2.1 schema.
  2. Live Dashboard Companion VRM runtime integration: wire `vrm-avatar`, `vrm-clip`, `vrm-colead` (`std:colead` `L0` base generator), `vrm-props`, and `vrm-expr` onto the unified 5-slot mixer while keeping beat state machines, global smoothing followers, breakout/scroll-bounce, and expression fallback recipes cleanly in the engine layer; eliminate `vrm-ik.js` load-time `chestPos` freeze bug.
  3. Rig Studio non-destructive v2 AST guard: detect `ws-companion-clip/v2` clips in `rig-studio-model.js`, `rig-studio-timeline.js`, and `rig-studio-stage.js`; preview v2 clips through the shared v2 evaluator (including SpringBone scrub settle ticks and `manifest.expressionMap` resolution); preserve raw `steps` AST verbatim (never coerce `loop` arrays to booleans, never assume `keyframes.length`, never flatten expressions via snapshot) and guard v2 saves with `If-Match` / read-only timeline notice until Child #2's full co-authoring editor ships.
  4. Update `ai-docs/manuals/companion-pet-rigging.md` to document the `ws-companion-clip/v2` T0 `clips-v2/` namespace and schema summary alongside existing v1 documentation.
- **Verification**:
  - `go test ./internal/wsdashboard/... -count=1` and `GOOS=windows go vet ./...` pass.
  - Full Node suite (`env -u WS_PLAYWRIGHT_MODULE`) passes with zero regressions; frontend bundle gzip stays `<= 300 KiB` (dashboard) / `<= 360 KiB` (Rig Studio).
  - Real-VRM Playwright visual QA on VRM 1.0 (`AvatarSample_M2.vrm`, `ws-vrm-boy.vrm`) and VRM 0.x (`6493143135142452442.vrm`) verifies idle, `wave`, `phone_check`, `coffee`, `headrub`, legacy v1 clip playback, and Rig Studio v2 preview with zero console/page errors and visually verified screenshots.
