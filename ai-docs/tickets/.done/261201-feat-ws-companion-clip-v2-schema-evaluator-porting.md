---
title: "Companion VRM clip/v2.1 스키마 · Go T0 저장/로더 · 공용 평가기/5-슬롯 믹서 · 내장 모션 포팅"
parent: 261201-epic-ws-companion-clip-v2-animation-system
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 39f8b4308cd5a749
sage-review-completeness-reviewed: 39f8b4308cd5a749
completed: 2026-12-01
---

# Companion VRM clip/v2.1 Schema, Go T0 Storage/Loader, Unified Evaluator & Built-in Motion Porting

## Background

Today the Companion VRM live dashboard runtime (`dashboard-companion-vrm-avatar.js`, `vrm-colead.js`, `vrm-pose.js`, `vrm-phone-tap.js`, `vrm-ik.js`, `vrm-clip.js`) and Control Rig Studio (`dashboard-companion-rig-studio-stage.js`, `model.js`, `timeline.js`) have separate playback paths that share the v1 sampler and arm-chain utilities (`assets/dashboard-companion-vrm-clip.js#L179-L189`, `assets/dashboard-companion-rig-studio-timeline.js#L301-L308`). Both cache arm-chain `chestPos` at avatar load (`assets/dashboard-companion-vrm-avatar.js#L584`, `assets/dashboard-companion-rig-studio-stage.js#L562-L566`). The v1 sampler omits `prop` and `socket_handoff` (`assets/dashboard-companion-vrm-clip.js#L83-L109`). The live avatar invokes registered gesture handlers when present (`assets/dashboard-companion-vrm-avatar.js#L843-L859`), while procedural activity code already includes a coffee reach cue (`assets/dashboard-companion-vrm-motion.js#L306`). Rig Studio caps keyframe creation at 8 and preserves unknown fields in its v1 PUT payload while normalizing `duration_s` and `loop` (`assets/dashboard-companion-rig-studio-model.js#L175-L181`, `assets/dashboard-companion-rig-studio-model.js#L263-L270`).

This first implementation child of `261201-epic-ws-companion-clip-v2-animation-system` establishes the complete `ws-companion-clip/v2` (battle-hardened v2.1) runtime foundation: schema contract + shared Go/JS conformance corpus, T0-safe Go `clips-v2/` storage/validator/transitive-closure loader, unified TypeScript evaluator + 5-slot layer stack mixer + `v1 -> v2` adapter, bundled `std` asset library + built-in motion porting, live runtime wiring, and a non-destructive AST guard in Rig Studio (leaving the full interactive Rig Studio v2 co-authoring UI redesign to Child #2).

## Decisions

### 1. Compatibility Tier: T0 Transparent (`(1854)=a`)

- **Decision**: Store authoritative v2 clips exclusively in `<pack>/clips-v2/<key>.clip2.json` and expose additive optional v2 routes/catalog fields (`clips_v2` / `/clips-v2/...`), leaving legacy `<pack>/clips/<key>.clip.json` untouched and continuing to support v1 packs through an in-memory `v1 -> v2` adapter.
- **Source-backed T0 verdict**:
  - In existing `0.54.0` binaries, `companion_pack_clips.go:494-504` rejects a catalog-referenced `.clip.json` whose `schema` is not `ws-companion-clip/v1` and omits it from the loaded clip map and revision (`v0.54.0:companion_pack_clips.go#L494-L504`, `v0.54.0:companion_pack_clips.go#L724-L763`), while legacy `PUT` (`companion_pack_clip_routes.go:422`) overwrites `clips/<key>.clip.json` and legacy `DELETE` (`companion_pack_clip_routes.go:454`) deletes both `clips/<key>.clip.json` and `<key>.vrma`. Storing v2 in `clips/` would therefore be T3 (destructive overwrite on downgrade-edit-return).
  - By isolating v2 files under `clips-v2/<key>.clip2.json`, old `0.54.0` daemons leave `clips-v2/` alone during local reads, v1 edits, and v1 deletes (`v0.54.0:companion_pack_clips.go#L768-L786`, `v0.54.0:companion_pack_clip_routes.go#L698-L739`). The old ZIP importer rejects nested files (`v0.54.0:companion_pack_zip.go#L295-L324`), and the old same-ID install guard checks the loaded v1 catalog and clips before a directory swap (`v0.54.0:companion_pack_install.go#L484-L492`, `v0.54.0:companion_pack_install.go#L540-L566`, `v0.54.0:companion_pack_clips.go#L118-L120`). Pack directory operations (load, revision, same-ID install guard) must leave `clips-v2/` intact, and the new daemon must read `clips-v2/` while still playing legacy `clips/*.clip.json` via the `v1 -> v2` adapter.
- **Archive & same-ID install boundary (`(1855)`, announced)**: Graded exactly as the existing `clips/` precedent, `release-compatibility.md` Scenario Sheet row 18 (owner `(1786)=a`): (a) there is no companion pack export route, and both the old and the current ZIP importers refuse any file in a nested directory before writing (`companion_pack_zip.go`, search `files in nested directories are not allowed`), so a ZIP can carry neither `clips/` nor `clips-v2/`; ZIP carriage of authored clips stays out of scope, exactly as for v1 `clips/` (`(1866)`); (b) on a downgraded daemon, a same-ID zip re-upload over a local pack whose only authored content is `clips-v2/` may replace the directory and drop `clips-v2/` — the same accepted downgrade-only data-loss residual, patch-safe. The new daemon must close that path on its own side: its Studio-authored install guard (`companionClipCatalog.authored`, used by `companion_pack_install.go`) also counts any `clips-v2/*.clip2.json` file as authored content and refuses a same-ID replace. The change adds its own Scenario Sheet row recording this grading.
- **v2 catalog storage (`(1864)`, technical)**: v2 catalog metadata lives in a new top-level optional `pack.json` key `clips_v2`, never inside the v1 `actions`/`sentinels` arrays: `"clips_v2": { "actions": [ ... ], "sentinels": { "<sentinelKey>": { ... } } }`, each entry using the v1 entry field set (`key`, `description`, `expression`, `prop`, `expose`, `loop`, `duration_s`) minus `kind`/`file`; the file is always derived as `clips-v2/<key>.clip2.json` (request input never names a file). v2 actions join the dynamic `<<<ACTIONS>>>` catalog, and a v2 sentinel entry may override the same sentinel keys v1 can (`companionSentinelKeys`). Separate key over v1-array entries - the v0.54.0 v1 parser drops a malformed `actions` entry with a warning and derives the file under `clips/`, so v2 entries there would surface as warnings on an old daemon and could be lost by an old Studio catalog rewrite; an unknown top-level key is ignored by the old validator and kept byte-for-byte by its Studio write (row 18).
- **v1/v2 key collision (`(1865)`, technical)**: a key is unique across both namespaces. The new daemon's v2 PUT refuses (409) a key that already exists as a v1 catalog entry or `clips/` file, and every route that creates a v1 key (v1 PUT and `POST /{id}/clips/import-vrma?key=`) refuses a key present in `clips_v2` or `clips-v2/`. When both exist on load (only reachable by a downgraded daemon creating a v1 clip under a key the old side cannot see), v2 wins deterministically, the v1 entry is reported as a `ClipWarning` naming the shadowed key, and its bytes stay untouched so deleting the v2 clip restores it. Pack-local `blend` refs resolve with the same precedence (v2, else v1 through the adapter) in Go and JS; the corpus carries this case. v2 over v1 - Decision 1 makes v2 the authoritative store, and keeping the v1 bytes untouched keeps the downgrade edit recoverable.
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
  - Persisted format allows **canonical absolute `["at", t]` only** (`t >= 0`, non-decreasing). Convert seconds to an **integer millisecond timebase** at parse time to prevent `0.1 + 0.2` binary float drift.
  - **Exact-ms validation (`(1856)`, technical)**: every time literal (`at` `t`, header `dur`, `fade` seconds, `loop` bounds, cue `opts.dur`) converts as `ms = round(t * 1000)` (IEEE-754 double in both Go and JS; values are non-negative so Go `math.Round` and JS `Math.round` agree) and is valid only when `|t * 1000 - ms| <= 1e-6`; a sub-millisecond value is a validator error. Cue ordering, `loop` `0 <= tIn < tOut`, and the `t + dur > tOut` check all compare the integer `ms` values. Studio and agent serializers emit ms-rounded seconds. Reject over silent rounding - matches the fail-loud-at-write-time stance this grammar takes for unknown opcodes/fields, and rounding would let two distinct literals collapse onto one tick and reorder silently.
  - **Time range bound (`(1862)`, technical)**: every time literal and every cue end `t + dur` must be `<= 600` s (`600000` ms) - a validator error otherwise. Both sides check the bound on the float before conversion, so the integer tick values (and any sum of two) stay far inside JS safe-integer and Go `int64` range and Go/JS agree on ordering and loop crossings. 600 s far exceeds any authored clip (v1 caps `duration_s` at 30 s; long ambient motion loops).
  - **Timing slots are literals (`(1857)`, announced)**: header `dur`, `fade`, `loop`, and cue `opts.dur` are compile-time literal numbers, not ValueExpr nodes. Forced by confirmed decisions: the `t + dur > tOut` loop rule is a validator hard error (needs static `dur`), and Decision 4 compiles cues into sorted per-channel segment tables at load time.
  - Reject persisted relative `["+", dt]` (Studio UI may offer relative shift tools in Child #2, always serializing canonical `["at", t]`).
  - Inside a loop `[tIn, tOut]`, any cue starting in `[tIn, tOut)` with `t + dur > tOut` is a **validator hard error**.
- **Unified Opcode Arity — `[op, ...requiredArgs, { opts }?]`**:
  - `["at", t]` — sets current cue timestamp (`t` literal finite non-negative number).
  - `["mark", name]` — named timeline marker (`name` literal non-empty string). Half-open forward edge-trigger `[t_prev, t_curr)` during playback firing host `onMark(name)`; silent during scrubbing.
    - **Loop/release mark semantics (`(1860)`, technical)**: on an ordinary wrap the frame's cue-clock interval splits into `[t_prev, tOut)` and `[tIn, t_curr)`, so a mark with `tIn <= m < tOut` fires exactly once per cycle (a mark at `tIn` fires on each re-entry, never twice per wrap) and a mark at `m >= tOut` never fires while looping. A mark at exactly `tOut` (e.g. `putdown`) is an outro marker: it fires once, when the cue clock first crosses `tOut` - on release (the outro starts at `t_release`, Decision 4, and loop-body marks between the release point and `tOut` are skipped) or on natural exit of a non-looping clip. Fire-on-release over fire-on-every-wrap - the reference example puts the `putdown` outro marker at `tOut`, and per-wrap firing would tell the host "putdown" each tap cycle.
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
  - **Unknown opcodes, fields, and option keys**: one deterministic policy in Go and JS - reject. Unknown opcodes, unknown header fields, and unknown `opts` keys fail schema v2 validation so malformed LLM output fails loud at write time.
  - **Rejected**: Variadic trailing keyword tuples (`["w", 0.2], ["w", 0.8], ["off"]`), Lua, text DSL, string expression parser, `mod` opcode.

### 3. Uniform Value Graph & Static Type System (`(1853)=a`)

- **Static structure vs dynamic value boundary**: `at`, `loop`, `blend` asset key, `id`, `mark`, `bone` name, `effector`, `propId`, `exprName`, `reflex` channel/state, `solver`, `tip`, `ease`, `mode`, `side`, `mirror` are compile-time literals, as are the timing slots of `(1857)` and the other literal options listed in the `(1859)` table below (e.g. `blend` `speed`). Every other numeric/vector/point value slot accepts a Uniform Value Graph node (`<= 64` AST nodes per expression).
- **Slot type & default table (`(1859)`, technical)** - the single contract both validators enforce:
  - **Node shape rule**: an array whose first element is a string is an operator node; any other array in a `Vec3` slot must have exactly 3 elements, each a `Scalar` expression (a `Vec3` literal, e.g. `[0, 0.06, 0]` or `[0, 0, ["osc", 0.01, 2]]`). A bare triple is always `Vec3`, never `Point`: `Point` slots require a `Point`-typed expression (`pos_of`, `uv_of`, `rel`, `add`/`sub`/`lerp` yielding `Point`), keeping `Point + Point` detectable. A bare number is a `Scalar` literal.
  - **Literal options**: `dur` (seconds, default `0`), `ease` (enum, default `"ease_in_out"`, the v1 sampler's default), `rot_of` (anchor string), `tip`, `solver`, `mode`, `side` (enums), `id` (string), `mirror` (bool, default `false`), `show` (bool; absent keeps the prop's current visibility, a prop starts hidden), `avoid` (bool, default `true`: torso/head forearm clearance on), `speed` (positive number, default `1`; literal so child sub-clip time stays deterministic under scrub), `blend.loop` (same shape as header `loop`; absent inherits the asset header's `loop`).
  - **ValueExpr options**: `w` (`Scalar`, clamped `[0, 1]` at runtime, default `1`), `split` (`Scalar`, clamped `[0, 1]`, default `0.5`), `rot` (`Vec3` Euler XYZ degrees), `aim` (`Point`), `pole` (`Point` elbow hint; default the built-in anti-singularity pole), `arc` (`Vec3`), `via` (`Point`), `offset` (`Vec3`; Studio writes it as a 3-number literal), `prop` `pos` (`Vec3`, socket-local).
  - **ValueExpr positional args**: `bone`/`pose` angles (`Scalar`), `hips` `posExpr` (`Point` or `Vec3`) and `rotExpr` (`Vec3`), `ik`/`look`/`world` targets (`Point`; `look` also `["dir", yaw, pitch]` with `Scalar` angles or `"camera"`), `expr` weight (`Scalar`, clamped `[0, 1]`), every operator argument per the typing rules below except anchor/signal/clock names, which are literal strings.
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
  - Every computed numeric result is guarded with `Number.isFinite`.
  - **Non-finite policy (`(1858)`, technical)**: (a) Static: both validators (Go and JS) constant-fold literal-only subtrees and reject a clip whose folded result is non-finite (e.g. `["mul", 1e200, 1e200]`), which is what the corpus `overflow expressions` fixtures exercise. (b) Runtime (JS evaluator only; Go never evaluates): a non-finite value at any node marks the whole expression invalid for that frame; the owning channel holds its last finite sample, or contributes weight `0` (falls through to the lower layer) when it has none yet. Hold-last over clamp-to-`0` - a zeroed `Point`/`Vec3` snaps IK and prop targets toward the eval-space origin, the same yank `ik_off`'s frozen target exists to prevent.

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
    ["blend", "std:fx/breath-calm", { "id": "breath", "mode": "add" }],

    ["at", 0.15],
    ["ik", "hand_l", ["pos_of", "phone#grip"], { "rot_of": "phone#grip", "arc": [0, 0.06, 0], "dur": 0.25, "ease": "ease_out" }],
    ["blend", "std:hand/phone-grip", { "side": "left", "dur": 0.20 }],

    ["at", 0.42], ["mark", "grab"],
    ["prop", "phone", ["attach", "palm_l"], { "dur": 0.10 }],
    ["ik", "hand_l", ["rel", "chest", 0.18, -0.14, 0.34], { "dur": 0.35, "ease": "spring" }],
    ["ik", "head", ["pos_of", "phone#screen"], { "split": 0.48, "dur": 0.30 }],
    ["look", ["pos_of", "phone#screen"], { "dur": 0.25 }],
    ["expr", "curious", 0.5, { "dur": 0.25 }],

    ["at", 0.85], ["mark", "tap_loop"],
    ["ik", "hand_r", ["uv_of", "phone#screen", 0.45, 0.52, ["add", 0.025, ["pulse", -0.022, 3.2, 0.35]]], { "tip": "index", "solver": "phone_tap", "dur": 0.28, "ease": "spring" }],
    ["blend", "std:hand/point", { "side": "right", "dur": 0.20 }],

    ["at", 2.20], ["mark", "putdown"],
    ["ik_off", "hand_r", { "dur": 0.28 }],
    ["blend_off", "std:hand/point", { "side": "right", "dur": 0.20 }],
    ["prop", "phone", ["attach", "desk#spot"], { "rot_of": "desk#spot", "dur": 0.25 }],
    ["ik_off", "hand_l", { "dur": 0.30 }]
  ]
}
```

### 6. Engine Boundary & v1 Adapter

- **Kept outside clip format**: beat state machines (`dizzy`/`knock`/yawn timers; clips emit `mark` -> `onMark`), global smoothing followers, `std:colead` base pose solver, DOM breakout/scroll-bounce/SpringBone kick, expression fallback recipes, eye convergence, glow/accent/laptop variant.
- **`v1 -> v2` adapter**: converts legacy `ws-companion-clip/v1` `.clip.json` in memory at load time, preserving v1's source-keyframe segment easing, `ease_out_back`, `duration_s`, 0.22 s player crossfade, and host-controlled `holdLast`; v2 adds `mark` -> `onMark` (`assets/dashboard-companion-vrm-clip.js#L25-L29`, `assets/dashboard-companion-vrm-clip.js#L83-L109`, `assets/dashboard-companion-vrm-clip.js#L174-L190`, `assets/dashboard-companion-vrm-clip.js#L230`).
- **Sub-clip preloading**: Go loads the transitive closure of `blend` refs (depth `<= 4`, cycle check, pinned file opens, invalid local key fails without silently falling back to `std`), and JS preloads the full closure before activating a clip so initial frames never pop.
- **Single `std` source (`(1863)`, technical)**: the `std` library is one set of files, `agents-plugin-tool/internal/wsdashboard/assets/companion/clip-std/<group>/<name>.clip2.json` (`std:hand/point` -> `hand/point.clip2.json`), embedded by Go with its own `//go:embed` (the existing `assets/companion/...` pattern) and served to JS by a read-only GET of the same embedded bytes. Go resolves `std:` refs against that embedded index - an unknown `std:` name is a validation error - and walks `std` clips when counting depth, cycles, and fan-out, so Go and JS accept the same closures. Go's resolver takes the `std` index as an injectable source so Phase 1 tests run against fixture `std` entries in `testdata/` before Phase 3 authors the production assets. One embedded source over JS-only assets - a Go side that treats `std:` as opaque leaves would accept a `std:` typo or a cap overrun that the JS preloader later rejects, leaving a saved clip that never plays.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/companion-pet-rigging.md (VRM companion manifest & Control Rig Studio contract; read before editing companion pack, clip, or Rig Studio code)
- **Performance & File-Touch Budget (`performance.md`)**: Keep live pack/clip state in memory, avoid extra disk touches on interactive frame ticks, bound file size to `256 KiB` per clip, `<= 64` AST nodes per ValueExpr, `<= 4` `blend` DAG depth, `<= 32` active expanded blend instances, `<= 8` active `L3` IK/prop nodes per frame.
- **File size & bundle budgets**:
  - Non-exempt source files `< 40,960 B` (split cleanly by responsibility across small TS/Go modules).
  - Test files `< 3,000` lines.
  - Frontend bundle gzip budgets: dashboard VRM vendor bundle `<= 300 KiB`, Rig Studio vendor bundle `<= 360 KiB` (both measured by `build-companion-vrm-runtime.mjs`, which covers only the three/three-vrm vendor bundles).
  - Clip v2 engine budget (`(1867)`, technical): each surface's generated clip/v2 engine payload (`assets/generated/` output of the Phase 2 TypeScript) is `<= 64 KiB` gzip, measured per surface as the sum of the distinct generated files that surface loads (dashboard and Rig Studio each checked on their own, a shared engine counted once per surface), enforced by a Node test, because the vendor-bundle gate never sees them. A separate budget over adding them to the vendor gate - the vendor gate is a rebuild-time script, and the engine modules change on every frontend build.
  - Zero `:has(` CSS selectors; never edit `.gitattributes` or `dashboard.tmpl` directly.
- **Tauri preservation**: Keep Tauri intact throughout `0.54.x`.
- **Verification expectations**:
  - Go: `go test ./internal/wsdashboard/... -count=1` and `GOOS=windows go vet ./...`.
  - Node/JS: `npm run build` in `agents-plugin-tool/frontend/` plus VRM gzip checks with `node agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs` from the repo root (`agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs#L26-L27`, `agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs#L126-L128`) and full Node suite with `env -u WS_PLAYWRIGHT_MODULE`.
  - Shared Go + JS golden conformance corpus tests pass identically on both runtimes.
  - T0 compatibility tests verify downgrade-edit-return (legacy v1 PUT/DELETE does not overwrite or remove `clips-v2/<key>.clip2.json`, and a v1 catalog rewrite keeps the `clips_v2` key byte-for-byte) and the same-ID install refusal for a pack holding `clips-v2/` (no export route exists; ZIP carriage is out of scope, `(1866)`).
  - Real-VRM Playwright visual QA on both VRM 1.0 (`AvatarSample_M2.vrm`, `ws-vrm-boy.vrm`) and VRM 0.x (`6493143135142452442.vrm`) exercising idle, `wave`, `phone_check`, `coffee`, `headrub`, and Rig Studio v2 non-destructive preview with zero console/page errors and visual inspection of captured PNGs. The model binaries are untracked local fixtures (owner machine: `~/Downloads/`), supplied through the existing `WS_VRM0_SAMPLE` / `WS_VRM1_SAMPLE` browser-test environment variables (search `WS_VRM1_SAMPLE` under `internal/wsdashboard/*_browser_test.go`); run one pass per VRM 1.0 model.

## Prior Art

- Go pack & clip storage/routes: search for `companion_pack_clips.go`, `companion_pack_clip_routes.go`, `companion_pack_schema.go`, `companion_pack_file_unix.go`, `companion_pack_file_windows.go` under `agents-plugin-tool/internal/wsdashboard/`.
- Frontend VRM runtime & Rig Studio: search for `dashboard-companion-vrm-*.js` and `dashboard-companion-rig-studio-*.js` under `agents-plugin-tool/internal/wsdashboard/assets/` and TypeScript sources under `agents-plugin-tool/frontend/`.

## Prior Decisions

- 261201-epic-ws-companion-clip-v2-animation-system (2026-12-01, Cross-Child Decisions): "Authoritative v2 clip files live strictly in `<pack>/clips-v2/<key>.clip2.json` outside legacy `clips/<key>.clip.json` mutation targets" — bearing: supports
- 261128-feat-ws-companion-control-rig-studio-and-action-catalog (2026-11-28, Resolution (2026-11-28)): "Phase 1 (a1f0aab88, pack clip schema, authoring write API, reserved schema preservation, dynamic <<<ACTIONS>>> catalog, T0 compatibility record)" — bearing: supports
- 261130-feat-ws-companion-puppeteer-opt-in-override-layers (2026-11-30, Decisions): "Partial Puppeteer override preserves live rule-based posture & gaze" — bearing: constrains
- b3002bf0 (2026-11-29, commit): "Resolves all 6 Art-owned Important review-sweep defects (f356a7a8e Control-Rig Studio and VRM clip/VRMA runtime) plus 4 Minor polish fixes identified in review-sweep-1e23f57f delta re-review." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Go pack loader and routes, shared TypeScript evaluator, dashboard and Studio assets, and conformance fixtures |
| scope.surface | cross-module | Go storage and HTTP catalog/CRUD contract, TypeScript evaluation, and two JS runtime consumers |
| scope.new_public_symbol | yes | Caller-visible `clips_v2` catalog field and `/clips-v2/...` routes |
| scope.new_type_contract | yes | Persisted `ws-companion-clip/v2` grammar and shared `Scalar`, `Vec3`, and `Point` expression types |
| scope.test_surface | new-files | Shared `testdata/companion-clip-v2-conformance.json` (or equivalent), plus existing `companion_pack_clip_routes_test.go` and `frontend-companion-vrm-clip.test.js` coverage |
| complexity.reuse_points | confirmed | `companion_pack_clips.go#L768-L786` shows pinned directory loading and `assets/dashboard-companion-vrm-clip.js#L83-L109` shows the v1 sampler |
| complexity.side_effect_risk | high | Clip mutations coordinate pack revisions, dependency bytes, catalog state, and install replacement |
| risk.correctness | high | The shared evaluator must agree on timing, layer order, expression typing, and v1 parity |
| risk.fit | high | The mixer must preserve live host behavior and Studio preview across separate runtime entry points |
| risk.test | high | Go/JS golden parity, downgrade/edit/reopen, and real VRM 0.x/1.0 interaction need coverage |
| risk.security_or_contract | high | Untrusted clip files and dependencies cross filesystem and HTTP write boundaries |

## Phases

### Phase 1: Schema v2.1 Contract, Golden Conformance Corpus & Go T0 `clips-v2/` Storage, Validator & Closure Loader

- **Goal**: Establish the canonical `ws-companion-clip/v2` validation contract shared by Go and JS, implement T0-isolated `clips-v2/<key>.clip2.json` storage/loading/authoring routes in `internal/wsdashboard`, and lock down security, caps, and T0 backward compatibility with tests.
- **Deliverables**:
  1. Shared golden conformance test corpus (`testdata/companion-clip-v2-conformance.json` or equivalent directory readable by both Go and Node tests) containing positive and negative fixtures for: opcode arity & mutually exclusive options, duplicate JSON keys, NaN/Infinity literals & overflow expressions, bone whitelist, `Point + Point` rejection, `["local", ...]` typing, `t + dur > tOut` loop violation, `side + mirror` mutual exclusion, `ik`/`prop`/`look`/`reflex` forbidden inside `blend: "add"`, `dur` requirement for zero-dur waveform clips, `../` key traversal, `blend` DAG cycles, depth `> 4`, instance fan-out `> 32`, `256 KiB` byte cap, sub-millisecond time literals (`(1856)`), time literals and cue ends past `600` s (`(1862)`), non-finite constant-folded literal subtrees (`(1858)`), the slot type/shape table including bare-triple-in-`Point`-slot rejection and unknown `opts` keys (`(1859)`), unknown `std:` names (`(1863)`), and a pack-local `blend` ref whose key exists in both namespaces (`(1865)`).
  2. Go v2 validator & schema dispatcher (`companion_pack_clips_v2.go` or cleanly split files `< 40,960 B`) implementing strict JSON duplicate-key checks, finite number checks, bone whitelist, ValueExpr type/node-cap (`<= 64`) checks, and integer-ms timeline checks without breaking `ws-companion-clip/v1`.
  3. Go T0-isolated `clips-v2/` storage & pinned transitive-closure loader reusing `openCompanionPackEntry` through `companionPackOpen` and `readCompanionLocalFile` (`companion_pack_file_unix.go#L15`, `companion_pack_file_windows.go#L15`, `companion_pack_store.go#L239-L246`): loads pack-local `clips-v2/<key>.clip2.json` and transitive `blend` closure (`depth <= 4`, cycle check, pack byte budget; invalid local key fails explicitly without falling through to `std`; `std:` refs resolved and walked through the injectable embedded `std` index of `(1863)`, with fixture entries in `testdata/` for this phase), exposes the top-level `clips_v2` `pack.json` catalog of `(1864)` and version-isolated v2 GET/PUT/DELETE routes, enforces the cross-namespace key uniqueness and v2-wins load precedence of `(1865)` (both v1 and v2 PUT), verifies `If-Match` against both pack revision and on-disk bytes of the target clip/dependencies, and leaves `clips-v2/` untouched through every v1 route and directory operation. Also adds the embedded `assets/companion/clip-std/` directory, its `//go:embed`, and the read-only `std` GET route (seeded with at least one asset so the route and embed are exercised; Phase 3 fills the library).
  4. Same-ID install guard (`(1855)`): the Studio-authored check (`companionClipCatalog.authored` / `companion_pack_install.go`) treats any `clips-v2/*.clip2.json` as authored content, so a same-ID install refuses to replace a local pack holding v2 clips.
  5. Append a `release-compatibility.md` Scenario Sheet row for the `clips-v2/` namespace and `clips_v2` catalog field, graded per Decision 1 (T0 read/edit/delete path; row-18-style accepted downgrade-only same-ID re-upload residual), with old-side and new-side source evidence and the preserving tests.
- **Verification**:
  - Go tests pass all golden conformance fixtures, pinned-open path-traversal checks, transitive-closure/cycle/fan-out checks, `If-Match` on-disk drift 409 checks, T0 downgrade-edit-return tests (v1 PUT/DELETE leaves `clips-v2/` bytes untouched; a v1-style `actions` rewrite keeps the `clips_v2` key byte-for-byte), cross-namespace key-collision 409s (v2 PUT, v1 PUT, and v1 `import-vrma`) and v2-wins load with a `ClipWarning`, and a same-ID install refusal test for a pack whose only authored content is `clips-v2/`.
  - `GOOS=windows go vet ./...` passes cleanly.

### Result (688dc4899) - 2026-12-01

- Added the pure Go v2.1 validator and shared corpus in `69c428bfe` with 102 standalone and 12 closure cases. The Go loader serves revision-pinned pack clips from `clips-v2/` and embeds the first shared asset, `std:hand/open`.
- Added version-isolated GET/HEAD, PUT and DELETE routes, v2 metadata in `clips_v2`, cross-namespace collision checks, v2-first catalog and dependency resolution, and the same-ID install guard. PUT accepts `{clip?, entry}` with `If-Match`. Static library GET serves the same embedded bytes the closure loader validates.
- Recorded T0 in release-compatibility scenario 33. A cold pack scan probes the new directory once and warm clip GETs serve memory. Legacy catalog rewrites preserve the raw `clips_v2` value and legacy clips remain recoverable after removal of a shadowing v2 clip.
- Fixed all three lite review findings in `a17799c5e`. Writes validate dependency bytes covered by the published revision, preserve unchanged clip files during rollback, and restore the previous file mode when rolling back a changed clip. Added fault-injection and concurrent-writer coverage.
- `go test ./internal/wsdashboard -run 'TestCompanion(Clip|Pack)' -count=1` and `GOOS=windows go vet ./...` passed. The full `go test ./internal/wsdashboard/... -count=1` run (`exec_reentry-sullen-decompose`) failed the following same 12 tests reproduced at the untouched base `423182235` (`exec_radiantly-pesticide-evict`). The lead accepted the base comparison for this phase.
  - `TestBoardExportHandoffContracts`
  - `TestCSSClassesDoNotCollideAcrossModules`
  - `TestDesktopPathClickOpensMenuAndModifiedClickPreviews`
  - `TestFilesExplorerInstances`
  - `TestFreshSessionLoadClient`
  - `TestGalleryLayoutModes`
  - `TestGalleryModel`
  - `TestLinkMenuOpensWithSystem`
  - `TestOutsideLinkClickPath`
  - `TestToolbarFloatingGeometry`
  - `TestUserCommandClientSuites`
  - `TestWideExplorerRouting`

### Phase 2: Shared `clip/v2` Compiler, Uniform Value Graph Evaluator, 5-Slot Layer Stack Mixer & `v1 -> v2` Adapter

- **Goal**: Build the modular TypeScript `ws-companion-clip/v2` engine shared by live Dashboard and Rig Studio, passing the identical golden conformance corpus and providing deterministic O(log N) evaluation, dual-clock loops, 5-slot L0..L4(`L3a`/`L3b`/`L3c`) mixing, and lossless `v1 -> v2` adaptation.
- **Deliverables**:
  1. Cleanly split TypeScript modules under `agents-plugin-tool/frontend/` (compiled via the `frontend-typescript.md` pipeline into `internal/wsdashboard/assets/generated/`, each file `< 40,960 B`):
     - Validator & segment compiler (100% pass on the shared golden conformance corpus; own-key maps; integer ms ticks; `pose` lowering + same-cue duplicate write rejection; compile-time mirroring with VRM 1.0 XYZ Euler -> quaternion shortest-arc `slerp`, finger curl sign flip, never mirroring props/`uv_of`/world anchors).
     - Uniform Value Graph evaluator (`Point`/`Vec3`/`Scalar`, `<= 64` nodes, `local`/`pos_of`/`uv_of`/`rel` chest-aligned shoulder frame, live 1-float `osc` phase integration + constant-signal scrub determinism, `pulse`, stateless seeded `noise`, `clock`, `sig`, `x/y/z/vec/add/sub/mul/lerp/clamp/abs/min/max/remap`, finite-result guard with the `(1858)` hold-last-finite / weight-`0` runtime policy).
     - Dual-clock loop & outro evaluator (`eval(t_total, t_release)`, `O(log N)` per-channel segment lookup, `mark` half-open `[t_prev, t_curr)` `onMark` edge triggers with the `(1860)` wrap/release rules, `blend` `(mask, side)` / `id` supersede, DAG depth `<= 4` & active instance cap `<= 32`, closure preloader).
     - 5-slot layer stack mixer implementing exact `L0 -> L1 (per-track touched mask incl. full arm chain on IK) -> L2 (internal add blends routed here; VRM 0.x quaternion conjugation) -> L3a (topo-sorted IK+props `<= 8`, `arc`/`via`/`offset`, `ik_off` frozen target, `pin` hips-relative pos+rot capture, soft reach `0.94..0.995`, 50% forearm twist, auto-clavicle, default pole, torso/head clearance, `phone_tap`/`desk_reach`/`desk_lock` & `tip: "index"`, ref-counted prop ownership & `palm_l`/`palm_r` sockets) -> L3b (`ik head` split gaze) -> L3c (head-anchored IK & props) -> L4 (expr fallbacks -> SpringBone with scrub reset/settle -> eye lookAt -> eye convergence -> `Fcl_EYE_Joy`; discrete `reflex` arbitration)`.
     - In-memory `v1 -> v2` adapter preserving v1 source-keyframe easing, `ease_out_back`, `duration_s`, 0.22 s player crossfade, and host-controlled `holdLast`, with `mark` -> `onMark` for v2 (`assets/dashboard-companion-vrm-clip.js#L83-L109`, `assets/dashboard-companion-vrm-clip.js#L174-L190`).
- **Verification**:
  - Node unit tests pass the shared golden conformance corpus identically to Go and cover dual-clock loop/interrupt, `(1860)` marks (a loop-body mark fires once per cycle, a `tOut` mark never fires on wrap and fires exactly once on release), `osc` dynamic-`hz` phase continuity vs scrub determinism, `L1` touched-mask & internal `add` -> `L2` routing, `L3a`/`L3b`/`L3c` topo-sort (chin-rest + gaze, 2-hand prop handoff, `ik_off` + `prop hide`), mirroring, VRM 0.x/1.0 conjugation, `v1 -> v2` parity, fan-out caps, and a runtime non-finite expression (e.g. `sig`-driven overflow) holding the channel's last finite sample instead of snapping to the origin.
  - Frontend build succeeds, the Companion VRM bundler's vendor gzip budgets still hold (`<= 300 KiB` dashboard / `<= 360 KiB` Rig Studio, `agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs#L26-L27`, `agents-plugin-tool/scripts/build-companion-vrm-runtime.mjs#L126-L128`), and the new Node budget test keeps each surface's generated clip/v2 engine payload `<= 64 KiB` gzip (`(1867)`).

### Result (3b516895e) - 2026-12-01

The shared TypeScript engine compiles both bundled and pack-local v2 closures and adapts v1 clips in memory. It ships as one lazy generated module through an authenticated content-addressed route used by both surfaces. Standalone validator and v1 sampler commits are `054341baf` and `ae141589a`.

Lite review fixes landed in `39191a1d8`. The mixer preflights stage dependencies before committing the pose and can derive a handoff grip on the first scrub frame. Override replacement pairs share one weighted contribution. Prop visibility carries forward as authored and release samples the loop body at the release boundary. Effective IK contributions determine arm ownership. Derived clocks saturate at the safe-integer horizon with up to 256 mark callbacks per evaluation. The player drops its outgoing slot when the combined expanded closures exceed 32 and preserves the classic v1 early-stop fade.

- `npm run verify` passed 145 tests, including all 102 shared standalone and 12 closure cases and the review regressions. `npm run build` built three frontend entries. The focused Go asset, route, and embedding suite passed with `WS_REQUIRE_FRONTEND_BUILD=1`.
- The full dashboard Node suite with `env -u WS_PLAYWRIGHT_MODULE` passed 646 of 650 tests. All four failures reproduced on untouched base `423182235`: “cards toolbar scrolls coalesce, reuse scroller, and read before writing”, “#2 overview filter avoids duplicate relayout and cards countTopics guards redundant DOM writes and fitToolbar probes”, “cards.js floatToolbar ignores #bcol scroll events outside Overview and updates when overview toggles”, and “dashboard-voice.css uses tonal tokens, compositor-only animations, multi-line #cvox-cap fallback, and zero :has()”.
- Engine gzip gates measured 22,617 B on each surface under the 64 KiB caps. Vendor rebuild measured 248,108 B for Dashboard and 257,443 B for Rig Studio under the 300 and 360 KiB caps.

### Phase 3: Bundled `std` Asset Library, Built-in Motion Porting, Live Runtime Wiring & Rig Studio Non-Destructive Guard

- **Goal**: Author the bundled `std` clip/v2 asset library, port built-in Companion motions and previously empty gesture IDs onto `clip/v2`, wire the live Dashboard VRM runtime to the unified evaluator/mixer, and protect v2 clips from destructive edits in existing Rig Studio until Child #2's UI redesign lands.
- **Deliverables**:
  1. Bundled `std` v2 library in the single embedded `assets/companion/clip-std/` source of `(1863)` (`std:hand/open`, `std:hand/phone-grip`, `std:hand/point`, `std:hand/fist`, `std:hand/peace`, `std:fx/breath-calm`, `std:fx/nod`, `std:fx/headshake`, `std:pose/idle-relaxed`) and ported built-in Companion gesture/activity clips (`wave`, `point`, `headrub`, `coffee`, `dangle`, `phone_check`, `laptop_work` overlay, `nod`, `shake`, `cheer`) validated against the v2.1 schema.
  2. Live Dashboard Companion VRM runtime integration: wire `vrm-avatar`, `vrm-clip`, `vrm-colead` (`std:colead` `L0` base generator), `vrm-props`, and `vrm-expr` onto the unified 5-slot mixer while keeping beat state machines, global smoothing followers, breakout/scroll-bounce, and expression fallback recipes cleanly in the engine layer; keep the Puppeteer partial-override compositing (`261130-feat-ws-companion-puppeteer-opt-in-override-layers`: a command without `scenario` patches only its own channels over live rule-based posture and gaze) working on top of the new stack; eliminate `vrm-ik.js` load-time `chestPos` freeze bug.
  3. Rig Studio non-destructive v2 AST guard: detect `ws-companion-clip/v2` clips in `rig-studio-model.js`, `rig-studio-timeline.js`, and `rig-studio-stage.js`; preview v2 clips through the shared v2 evaluator (including SpringBone scrub settle ticks and `manifest.expressionMap` resolution); preserve raw `steps` AST verbatim (never coerce `loop` arrays to booleans, never assume `keyframes.length`, never flatten expressions via snapshot). **Read-only v2 in Studio (`(1861)`, technical)**: until a co-authoring editor replaces this guard (planned Child #2), Studio issues no write for a v2 clip - timeline edits, keyframe operations, save, and delete are disabled for v2 clips behind a read-only timeline notice; v2 clips are written only through the Phase 1 v2 routes (agent authoring), which carry the `If-Match` check. Studio's v1 saves keep the `clips_v2` key and `clips-v2/` untouched. Read-only over an unchanged-AST metadata save - a second v2 write path would need its own tests and is replaced by Child #2 anyway.
  4. Update `ai-docs/manuals/companion-pet-rigging.md` to document the `ws-companion-clip/v2` T0 `clips-v2/` namespace and schema summary alongside existing v1 documentation.
- **Verification**:
  - `go test ./internal/wsdashboard/... -count=1` and `GOOS=windows go vet ./...` pass, including a Go test that validates every bundled `std` asset and every ported built-in clip against the v2.1 validator.
  - Full Node suite (`env -u WS_PLAYWRIGHT_MODULE`) passes with zero regressions; vendor bundle gzip stays `<= 300 KiB` (dashboard) / `<= 360 KiB` (Rig Studio) and each surface's clip/v2 engine payload stays `<= 64 KiB` gzip (`(1867)`).
  - A Studio test opens a v2 clip, asserts the read-only notice, asserts no PUT/DELETE is issued for it, and asserts a v1 save leaves `clips-v2/` bytes and the `clips_v2` key unchanged (`(1861)`).
  - Real-VRM Playwright visual QA on VRM 1.0 (`AvatarSample_M2.vrm`, `ws-vrm-boy.vrm`) and VRM 0.x (`6493143135142452442.vrm`) verifies idle, `wave`, `phone_check`, `coffee`, `headrub`, legacy v1 clip playback, and Rig Studio v2 preview with zero console/page errors and visually verified screenshots.

### Result (2526f19c1) - 2026-12-01

Dashboard and Rig Studio use the shared evaluator for v2 and adapted v1 clips. The bundled library adds 19 validated assets, including 10 built-in motions. Rig Studio previews v2 read-only and keeps v2 clip bytes and catalog entries intact when saving v1. The rigging manual documents the T0 namespace and revision-pinned routes.

Live playback uses the current chest transform and the authored anchor basis on both VRM versions. The Phase 3 lite review fixes in `8c1ac5433` preserve exclusive VRMA playback, reuse the native desk solvers, keep Studio gaze deterministic when scrubbing, arbitrate live saccades, and supply named clocks to both surfaces. The head-anchor VM fixture loads the shared solver in `2526f19c1`.

- `WS_REQUIRE_FRONTEND_BUILD=1 go test ./internal/wsdashboard -run 'Test(Companion|GeneratedAssetEmbedSmoke|DashboardAssetSource)' -count=1` and `GOOS=windows go vet ./...` passed. Bundled asset coverage validates every clip and resolves its dependency closure. The full `go test ./internal/wsdashboard/... -count=1` run (`exec_glance-veal-colonial`) reproduced the 12 untouched-base failures listed in the Phase 1 result.
- `npm run verify` passed 145 tests and `npm run build` built three entries. The full dashboard Node suite with `env -u WS_PLAYWRIGHT_MODULE` passed 655 of 659 tests and reproduced the four untouched-base failures listed in the Phase 2 result. The engine measured 22,617 B gzip on each surface. Dashboard and Studio vendors measured 248,108 B and 257,443 B gzip.
- Two `TestCompanionClipV2Browser` runs covered VRM 0.x `6493143135142452442.vrm` and VRM 1.0 `AvatarSample_M2.vrm` and `ws-vrm-boy.vrm` with zero console or page errors. Playwright verified idle, wave, phone check and release, coffee, head rub, legacy v1 playback, and a scrubbed Studio v2 preview. The test observed no v2 writes from Studio and compared v2 bytes and `clips_v2` after an actual v1 save. Inspected 28 screenshots in `/private/tmp/ws-clip-v2-qa-m2-reviewed/` and `/private/tmp/ws-clip-v2-qa-boy-reviewed/`. The laptop and sleeves partly obscure the handheld props at docked scale.
- `TestCompanionPuppeteerCompactMessengerBrowser` passed with real VRM 0.x and 1.0 samples. The largest changed source is 40,732 B and the largest changed test is 1,237 lines.

#### Edition (907586eeb) - 2026-12-01

- Resolved all seven independent cross-model review (`agy.large`) findings (4 Important, 3 Minor) with regression tests and re-review PASS:
  - Kept `mask: "touched"` ownership persistent across loop wraps while preserving outro-only track ramps on release (`playback.ts`).
  - Threaded `pose` (`touched` / `full`) into `afterPose` so active FK clips (`wave`, `cheer`, full-mask) suppress `keyboardReach` and `deskArmLock` on owned arms without disturbing idle or non-arm overlays.
  - Guarded `L1` `touched` updates against `blend(mode: "add")` and mirrored `hips` rotation under `source.mirror` (`mixer.ts`).
  - Applied effective mirrored effector and bone-local anchor mapping to mirrored IK `["pin"]`, staging, and evaluation while keeping props/`uv_of`/world unmirrored (`value.ts`, `track.ts`, `mixer.ts`, `stage-plan.ts`).
  - Raised `clips_v2` catalog `duration_s` max validation to `600` seconds, returned a distinct conflict error for pre-existing uncatalogued `clips-v2/` files, and fixed stray gesture indentation.
- Verification: `npm run verify` (150/150), `npm run build` (engine 23,063 B gzip per surface, vendors 248,108 / 257,443 B gzip), dashboard Companion Node tests (201/201), focused Companion Go tests, and `GOOS=windows go vet ./...` all passed. Real VRM 0.x and 1.0 Playwright verified `wave` during typing and `phone_check`/`laptop_work` wrap weights with zero browser errors; Art Lead visually inspected 6 captures under `/private/tmp/ws-clip-v2-edition-qa/`. Largest changed source remained 40,732 B (< 40,960 B).
