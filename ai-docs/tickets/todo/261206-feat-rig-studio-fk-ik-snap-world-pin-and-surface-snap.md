---
title: "Rig Studio FK↔IK 1클릭 스냅 · 상체 임시 월드 핀(Counter-IK) · 소품 표면 스냅 및 발 IK"
blocked-by: 261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter
---

# Rig Studio FK↔IK One-Click Snap, Temporary World-Pin Counter-IK, Prop Surface Snap, and Foot IK

## Background

This Wave 4 follow-up captures the authoring helpers deliberately split from the multi-IK and de-cluttering bundle. Authors need a one-click way to match FK and IK representations, a temporary world-space lock while repositioning the upper body, magnetic prop placement against a desk surface, and an optional lower-body foot/knee IK path. These operations must remain authoring-time helpers and must not be confused with the runtime hips-relative pin cue.

## Decisions

- **Wave 4 split from (2516)=a and (2520)=a:** Keep the following as a separate backlog ticket after the shared-FK and de-cluttering work: (1) one-click FK→IK and IK→FK snap matching; (2) authoring-time Temporary World-Pin Counter-IK; (3) Prop Surface Magnetic Snap; and (4) optional Lower-Body Foot/Knee IK.
- **FK↔IK one-click snap:** Match the current authored pose in both directions using the existing bone-gizmo and authoring-controller paths (`bone-gizmo.ts:43-73`, `authoring-controller.ts:329-346`), preserving the active cue identity and draft/history semantics.
- **Temporary World-Pin Counter-IK:** During authoring, lock selected hands/elbows in world space while the author drags hips, spine, or chest. This is a temporary counter-IK mode and is distinct from the runtime hips-relative `[pin]` behavior at `track.ts:105-120`.
- **Prop Surface Magnetic Snap:** Populate `desk#surface` dimensions in `dashboard-companion-vrm-clip-rig.js:113-119` so the `uv_of` value path (`value.ts:124-139`) can resolve a prop's surface-relative placement and snap it magnetically at authoring time.
- **Optional Lower-Body Foot/Knee IK:** Add an optional `UpperLeg`/`LowerLeg`/`Foot` chain with knee control, retaining a safe FK fallback when the avatar lacks the required chain or the author leaves the feature disabled.
- **Compatibility tier (T0 transparent for authoring helpers):** The authoring-side helpers and optional `desk#surface` anchor dimensions are additive and do not change MCP, daemon-store, or required Clip V2 semantics. Any cosmetic Companion/Avatar presentation behavior remains capped at max T1 under Owner Directive `(2518)` and must not crash the daemon or corrupt core stores.

## Constraints

- Applicable manuals (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-typescript.md`
  - `ai-docs/manuals/companion-pet-rigging.md`
- Preserve Wave 1's unified selection/gizmo state and Ticket 2's shared-FK transaction semantics. Snap, pin, surface, and foot IK controls must use the existing authoring gesture/history path rather than introducing a second draft store.
- World-Pin Counter-IK is temporary and authoring-only. Do not serialize it as the runtime hips-relative `[pin]` cue, and clear it deterministically when the author exits the mode, changes target scope, or commits the edit.
- `desk#surface` dimensions are optional. Missing, malformed, or cyclic anchor data must leave the prop in its prior valid pose and must not create a stage-plan dependency cycle.
- Foot/knee IK is optional and must degrade to authored FK if any required humanoid bone, solver basis, or target is unavailable. It must not mutate unrelated upper-body or finger cues.
- New labels, mode badges, snap affordances, and warnings require all 11 locale tables. Follow dashboard tonal-token, focus, and dark/light legibility rules.
- Keep every touched source file strictly below 40,960 bytes and LF-only. Put new snap/pin/foot helpers in focused modules instead of bloating constrained stage or workspace assets.

## Prior Art

- FK/IK gizmo matching and authoring controller: `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/bone-gizmo.ts:43-73` and `authoring-controller.ts:329-346`.
- Runtime hips-relative pin handling: `agents-plugin-tool/frontend/src/lib/companion-clip-v2/track.ts:105-120`.
- Desk surface rig dimensions: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-clip-rig.js:113-119`.
- Surface-relative value evaluation: `agents-plugin-tool/frontend/src/lib/companion-clip-v2/value.ts:124-139`.

## Prior Decisions

- `261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1` establishes the unified selection/gizmo interaction contract.
- `261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter` is the prerequisite and owns the shared-FK transient multi-IK engine, native palm/fingertip IK, and viewport de-cluttering bundle.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Authoring controller/gizmo modules, Clip V2 track/value paths, prop rig dimensions, lower-body solver, and 11 locale tables |
| scope.surface | authoring-side helpers | Optional dimensions and helper state; no required daemon or MCP surface |
| scope.new_public_symbol | no | No new MCP or daemon API is required |
| scope.new_type_contract | internal/additive | Snap/pin mode state and optional surface/foot bindings remain authoring contracts |
| scope.test_surface | existing plus Chromium | Authoring/controller tests, solver fixtures, and Chromium viewport interaction E2E |
| risk.correctness | high | Pose matching, world-space preservation, anchor resolution, and FK fallback must agree |
| risk.compatibility | moderate | Runtime `[pin]` semantics and existing clips must remain unchanged |
| risk.test | high | Cross-mode transitions, history/draft behavior, malformed anchors, optional chains, i18n, and browser gestures span runtimes |

## Phases

### Phase 1: FK↔IK Snap and Temporary World-Pin Counter-IK

- Implement one-click FK→IK and IK→FK matching through the existing bone-gizmo and authoring-controller paths, preserving cue identity, active selection, draft history, and undo/redo behavior.
- Add temporary world-space hand/elbow locks while hips/spine/chest are dragged. Solve counter-IK against a captured authoring baseline, show the active temporary-pin state, and clear it at the settled lifecycle boundaries without writing runtime `[pin]`.
- Verify round-trip pose matching, orientation/position tolerances, draft/history restoration, multi-target pin behavior, exit/commit cleanup, and no runtime-pin serialization.

### Phase 2: Prop Surface Magnetic Snap and Optional Foot/Knee IK

- Add optional `desk#surface` dimensions and `uv_of` surface-relative resolution with safe missing/malformed/cycle handling. Snap props magnetically only when the author enables the surface target and preserve the prior pose otherwise.
- Add optional UpperLeg/LowerLeg/Foot plus knee IK with safe FK fallback and no unrelated cue mutation.
- Add all 11 locale strings and Chromium E2E for snap preview/commit, temporary pin manipulation, malformed-anchor fallback, foot/knee enable/disable, and FK↔IK round trips.
