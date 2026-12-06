---
title: "Rig Studio 공유 FK 멀티 IK · 네이티브 4점 팔/손바닥 IK · 5손가락 팁 IK 및 뷰포트 디클러터링"
blocked-by: 261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1
---

# Rig Studio Shared-FK Multi-IK, Native Four-Point Palm IK, Fingertip IK, and Viewport Decluttering

## Background

Rig Studio needs simultaneous authoring of multiple IK targets while retaining a coherent FK pose, richer palm and fingertip control, and a viewport that exposes useful handles without a forest of fixed-size meshes. This ticket defines the transient authoring engine, native arm/palm and fingertip constraints, and the direct-manipulation/de-cluttering bundle that follows the Wave 1 selection and gizmo contract.

The feature is cosmetic Companion/Avatar authoring behavior. It must preserve existing clips, avoid runtime-store corruption, and remain safe when a clip contains fields or cues that this version does not understand.

## Decisions

- **(2515)=a, (2518)=a: Native Clip V2 four-point Arm/Palm constraint with forward-tolerant validator relaxation:** Support a palm plus object-local three-point palm binding, with the native arm/palm constraint represented by Elbow, Wrist, Index MCP, and Little MCP. Under `policy.cosmetic-avatar-max-t1`, the validator may be relaxed in a 0.55.x patch so unknown Clip V2 fields warn and are ignored instead of hard-rejected, provided the daemon and core stores remain safe.
- **(2516)=a: Core de-cluttering bundle:** Include a virtual wrist-elbow extension handle, an extended palm handlebar, a 1-DOF elbow swivel ring, focus-driven progressive disclosure with screen-constant sizing, and Cascadeur-style screen-space direct drag. FK↔IK snap, temporary World-Pin Counter-IK, and `desk#surface` snap are explicitly split to Ticket 3.
- **(2520)=a: Unified Shared-FK Transient Multi-IK Authoring Engine:** Derive handles live from the evaluated FK skeleton; solve active manipulators simultaneously against one captured Baseline FK Snapshot; commit as FK pose/bone deltas or one canonical semantic IK/palm cue. Include five-fingertip IK with progressive disclosure on hand focus/finger toggle and toggleable 20–35% soft-follow Auto-Clavicle for `leftShoulder`/`rightShoulder`.
- **Compatibility tier (T1 display-degraded):** Cosmetic Companion/Avatar/Clip V2 schema upgrades are capped at max T1 (patch-allowed) provided they cannot crash the daemon or corrupt core MCP/session/worktree/whiteboard stores. MUST keep 100% Forward compatibility for existing 0.55.0/0.55.1 clips and add forward-tolerant unknown-field relaxation (warn + ignore instead of hard-reject) in the TS/Go Clip V2 validators (`validate.ts:315-359`, `companion_pack_clips_v2.go:496-511`). Existing clips must load cleanly even when the new authoring feature is unavailable and must retain unknown fields on any supported round trip.

## Constraints

- Applicable manuals (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-typescript.md`
  - `ai-docs/manuals/companion-pet-rigging.md`
- Cosmetic Companion/Avatar/Clip V2 work is governed by Owner Directive `(2518)`, `policy.cosmetic-avatar-max-t1`: no cosmetic failure may crash the daemon or corrupt core MCP/session/worktree/whiteboard stores; an unavailable clip/handle must fall back safely.
- Forward compatibility is a hard requirement. Existing 0.55.0/0.55.1 clips load without migration, and unknown fields are warn-and-ignore rather than hard rejection in both TS and Go validators. Preserve raw/unknown data whenever a supported rewrite occurs; do not claim T2 recovery for a whole-file rewrite without that preservation.
- The shared engine must derive every handle from one evaluated FK skeleton and solve against one immutable Baseline FK Snapshot. Never solve manipulators sequentially against already-mutated FK state, which would introduce order dependence and drift.
- Guard the FK↔IK ownership hazard: `mixer.ts:285-333` and `clip-solvers.js:452-455` show that IK at weight 1 overwrites FK. Auto-retarget an existing arm IK cue or show an explicit IK-suspended/non-authoritative badge instead of silently overwriting authored FK.
- Object-local three-point palm binding must include an explicit stage/dependency-cycle guard against `stage-plan.ts:26-32,42-83`. The solver must not create a stage-plan dependency cycle.
- Use the existing VRM 1.0 normalized finger bones and per-avatar distal-direction offset. A missing finger chain, hand focus, or toggle must degrade to the existing FK pose without a crash.
- Keep every touched source file strictly below 40,960 bytes and LF-only. New handles and solver helpers belong in focused modules rather than overfilling the already-constrained stage/workspace assets.
- New labels, badges, toggles, accessibility names, and warnings require all 11 locale tables. Follow the dashboard tonal-token and dark/light legibility rules.

## Prior Art

- Palm frame basis and hand-size retargeting: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-pose.js:149-191`.
- Existing arm IK and FK ownership behavior: `agents-plugin-tool/frontend/src/lib/companion-clip-v2/mixer.ts:285-333` and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-clip-solvers.js:452-455`.
- Fixed pole offset and world-sized meshes to replace: `preview.js:164-173` and `stage-gizmos.js:567-580`.
- VRM finger list, fingertip offsets, and runtime `tip:'index'`: `vrm-pose.js:37-47`, `clip-solvers.js:361-369,411-424`.
- Existing authoring gesture path: `gizmo.ts:181-209`.

## Prior Decisions

- `261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1` is the prerequisite and owns unified selection, active cue/slot, transform mode, and direct viewport gesture routing.
- Ticket 3 `261206-feat-rig-studio-fk-ik-snap-world-pin-and-surface-snap` owns FK↔IK snap, temporary World-Pin Counter-IK, prop surface snap, and optional lower-body foot/knee IK.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | TS/Go validators, Clip V2 solvers, VRM pose helpers, authoring gizmos, stage planning, and 11 locale tables |
| scope.surface | cross-runtime cosmetic authoring | Frontend authoring and classic viewport assets plus Clip V2 validation/runtime solver paths |
| scope.new_public_symbol | no | No MCP or daemon API is required; Clip V2 additions remain cosmetic and forward-tolerant |
| scope.new_type_contract | yes | Shared-FK batch-solve state and native palm/fingertip cue contracts are internal/Clip V2 authoring contracts |
| scope.test_surface | existing plus Chromium | Validator unit tests, solver/authoring tests, and Chromium viewport E2E |
| risk.correctness | high | Baseline snapshot, FK/IK ownership, hand retargeting, and dependency-cycle safety must agree |
| risk.compatibility | high | Existing 0.55.0/0.55.1 clips and unknown fields must survive validation and supported rewrites |
| risk.test | high | Multi-manipulator order independence, five fingers, progressive disclosure, i18n, and direct drag span runtimes |

## Phases

### Phase 1: Forward-Tolerant Validation, Native Four-Point Palm IK, and Cycle Guard

- Relax TS and Go Clip V2 validators to warn + ignore unknown fields while retaining supported unknown data and preserving clean loading of existing clips.
- Implement the native Elbow/Wrist/Index MCP/Little MCP arm-palm constraint, generalized palm frame basis, object-local three-point binding, and explicit stage/dependency-cycle guard.
- Verify validator behavior against 0.55.0/0.55.1 fixtures, unknown-field fixtures, malformed-field safety cases, avatar hand-size retargeting, and cycle rejection without daemon/store mutation.

### Phase 2: Shared-FK Transient Multi-IK, Five-Fingertip IK, and Auto-Clavicle

- Capture one evaluated FK baseline per manipulation transaction; derive all active handles from it, solve simultaneously, and commit one coherent FK delta or canonical semantic cue.
- Detect or resolve FK↔IK ownership hazards with retargeting or an explicit non-authoritative UI badge. Add five-fingertip IK using normalized VRM chains, per-avatar distal offsets, planar anatomical curl with DIP approximately `0.65 * PIP`, progressive disclosure, and runtime `tip:'index'` harmony.
- Add toggleable 20–35% soft-follow Auto-Clavicle for `leftShoulder` and `rightShoulder`.
- Verify order independence, zero drift across repeated edits, FK/IK ownership behavior, missing-chain fallback, hand focus/toggle disclosure, fingertip commit semantics, and Auto-Clavicle limits.

### Phase 3: Viewport De-Cluttering, Direct Drag, Localization, and Browser Verification

- Replace the fixed `0.24` world-unit pole offset with an arm-length proportional extension handle `H = P + d*normalize(P - elbow)` and dashed tether; add the extended palm tilt/roll handlebar and a 1-DOF elbow swivel ring around the shoulder-wrist axis with a collinear fallback basis.
- Apply focus-driven disclosure (active limb full, inactive limb collapsed dot), screen-constant sizing, and Cascadeur-style camera-plane direct drag with X/Y/Z/Shift locks feeding the existing `GizmoEdit` path. Hide or minimize RGB TransformControls by default.
- Add all 11 locale strings and Chromium E2E for handles, focus disclosure, screen scaling, direct drag locks, five-fingertip toggle, and fallback poses.
