---
title: "VRM 하이브리드 IK/FK 애니메이션 포맷(clip/v2) · 공용 평가기 · 협업 리깅 스튜디오 에픽"
sage-review-design: required
---

# VRM Hybrid IK/FK Animation Format (clip/v2), Unified Evaluator, and Co-Authoring Rig Studio

## Scope

Unify the Companion VRM live dashboard runtime and Control Rig Studio onto a single declarative animation format (`ws-companion-clip/v2`), a single 5-slot layer stack mixer, and a shared evaluator so built-in animations, pack clips, and AI-authored motions render identically across surfaces.

This epic delivers:
1. The hardened `ws-companion-clip/v2` (v2.1) compact time-ordered JSON instruction schema, Uniform Value Graph, Go T0-isolated `clips-v2/` storage/validation/transitive-closure loader, shared evaluator + 5-slot mixer + `v1 -> v2` adapter, built-in `std` asset library, built-in motion porting, and Rig Studio non-destructive AST guard.
2. A follow-up interactive Control Rig Studio v2 co-authoring UI redesign (live agent-to-studio hot reload without VRM remount, AST-preserving gizmo `offset` editing, Expression Pills with explicit Bake to Literal, signal pinning, and structured human-to-agent patch/snapshot feedback).
3. A follow-up Phase 2 `.vrma` -> `ws-companion-clip/v2` tolerance-decimated importer with optional IK/prop overlay authoring and read-only dense-mocap base fallback.

## Non-Scope

- Modifying or breaking Tauri desktop builds/packaging during `0.54.x` (`track/electron` stays isolated).
- Embedding an imperative scripting VM (Lua, JavaScript `eval`, or custom text/string expression DSL) inside clips.
- Moving engine-owned stateful runtime systems into the clip format: beat state machines (`dizzy`/`knock`/yawn scheduling), global bone/eye/expression smoothing followers, the `std:colead` multi-weight base pose generator, DOM breakout/scroll-bounce/SpringBone gravity kick, expression fallback recipes, near-distance eye convergence, or lower-body locomotion terrain IK (`foot_l`/`foot_r` names are reserved only).
- Breaking, mutating, or dropping `ws-companion-clip/v1` `.clip.json` packs or forcing a T3 minor version bump.

## Child Tickets

- `261201-feat-ws-companion-clip-v2-schema-evaluator-porting` - Child #1 (`.done/`, `cd123b6e2`): `ws-companion-clip/v2` (v2.1) schema contract & shared golden conformance corpus, Go T0 `clips-v2/` storage/validator/transitive-closure loader, shared evaluator & L0..L4(`L3a`/`L3b`/`L3c`) 5-slot mixer + `v1 -> v2` adapter, `std` asset library & built-in motion porting, and Rig Studio non-destructive v2 AST guard.
- `261201-feat-ws-companion-rig-studio-v2-coauthor` - Child #2 (depends on Child #1): File-first Rig Studio v2 agent co-authoring workspace (dedicated Studio hosted session with `Cwd` = active local pack dir, zero-polling agent-write/turn-end SSE hot reload preserving playhead/camera + Undo/Redo, official pack fork-to-local & `std:` unpack rail, responsive hybrid chat docking, AST-preserving per-parameter numeric fine-tuning chips, non-destructive gizmo `opts.offset` patching, and `ws-companion-anim-clip` convention).
- Planned: `feat-ws-companion-vrma-to-clip-v2-importer` - Child #3 (depends on Child #1): Phase 2 `.vrma` -> `ws-companion-clip/v2` tolerance-based SLERP/position decimation converter with IK/prop overlay authoring and read-only dense-mocap fallback.

## Cross-Child Decisions

- **Compact JSON instruction format (`(1849)=a`, `(1850)=a`, `(1851)=a`)**: Clips are pure JSON using `[op, ...requiredArgs, { opts }?]` plus dedicated disable opcodes (`blend_off`, `ik_off`) and canonical absolute timestamps `["at", t]` (internal integer millisecond timebase). Cue semantics use `at` + `dur` (with `ease`, `arc`/`via`, `offset`, `loop: [tIn, tOut]`, dual-clock `eval(t_total, t_release)`). Rejected: Lua, custom text DSL, variadic keyword-tuple soup, persisted relative `["+", dt]`.
- **Uniform Value Graph (`(1853)=a`)**: Static compile-time structure slots (`at`, `loop`, `blend` asset key, `id`, `mark`) are literals; all dynamic value slots accept a uniform pure S-expr graph (`<= 64` nodes, static 3-type `Point`/`Vec3`/`Scalar` with `Point + Point` rejected, `["local", anchor, x, y, z]`, `["clock", name]`, live 1-float phase integration on `osc` matching deterministic constant-signal scrub). Rejected: string expression parser, `mod` opcode.
- **2-layer split & 5-slot layer stack (`(1852)=a`, 3-model red-team hardened)**: Clip assets own mask/blend/fade; the runtime mixer evaluates strictly in `L0 Base -> L1 Action (per-track touched mask) -> L2 Additive (clip L2 + internal add blends) -> L3a Body/World IK & Props (topo-sorted) -> L3b Head/Neck Gaze -> L3c Head-Anchored IK & Props -> L4 Face & Physics (expression fallbacks -> SpringBone -> eye lookAt -> convergence -> Fcl_EYE_Joy)`.
- **Asset composition over hardcoded presets (`(1851)=a`)**: Motions compose via `["blend", ref, { ... }]` DAG (depth `<= 4`, active instance cap `<= 32`, `(mask, side)` / `id` slot supersede) backed by a bundled `std` library and Go pinned transitive-closure loading.
- **Compatibility tier: T0 transparent (`(1854)=a`)**: Authoritative v2 clip files live strictly in `<pack>/clips-v2/<key>.clip2.json` outside legacy `clips/<key>.clip.json` mutation targets, with additive optional catalog fields and an in-memory `v1 -> v2` adapter so `0.54.x` patch releases remain T0-safe without a minor bump.
- **Authoritative AST in Rig Studio**: Every child touching Rig Studio must treat the raw `steps` AST as authoritative, never flattening ValueExpr nodes or coercing `loop` ranges to booleans on save, and validating `If-Match` against touched clip bytes on disk.
- **Coordinate & VRM version invariance**: Author rotations in VRM 1.0 normalized Euler `XYZ`, convert to quaternions at load for shortest-arc `slerp`, apply compile-time mirroring only to explicitly sided targets (never props/`uv_of`/world anchors), and apply VRM 0.x conjugation `[-x, y, -z]` (and `(-x, y, -z, w)` for L2 quaternions) after blending.

## Completion Criteria

- Done: Child #1, Child #2, and Child #3 are all moved to `.done/` (or any explicitly superseded child moved to `.dropped/`), live Dashboard and Rig Studio render built-in and pack animations through the shared `clip/v2` evaluator and 5-slot mixer, and T0 backward compatibility with existing v1 packs is verified on both VRM 0.x and VRM 1.0 avatars.
- Dropped: Companion VRM animation abandons declarative JSON clips in favor of a fundamentally different runtime architecture.
- Deferred: Lower-body terrain/locomotion IK (`foot_l`/`foot_r`), exact Verlet SpringBone replay snapshots for arbitrary scrub jumps, and runtime user-authored scripting.
