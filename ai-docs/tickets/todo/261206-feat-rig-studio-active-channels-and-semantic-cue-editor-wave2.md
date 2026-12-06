---
title: "Rig Studio 뷰·포즈 피드백: 활성 채널 요약 · 타임라인 레인 · 실시간 어니언스킨 (Wave 2)"
related:
  261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1: completed in .done/; prerequisite Wave 1 unified selection SoT, gizmos, rotation, pole, ESC, and Quick Wins
  261206-feat-rig-studio-quad-viewport-mode: parallel related viewport work; does not defer /lead-mockup under (2541)=a
  261206-feat-rig-studio-multi-ik-4pt-palm-fingertip-and-declutter: parallel related IK/decluttering work; does not defer /lead-mockup under (2541)=a
---

# Rig Studio View and Pose Feedback: Active-Channel Summary, Timeline Lanes, and Live Onion-Skin (Wave 2)

## Background

During the 2026-12-06 systematic Rig Studio UX & Viewport-Inspector Parity sweep (`develop @ 004448487`), the original Wave 2 backlog combined active-channel visibility, semantic JSON editing, timeline lanes, live onion-skin, and calibration controls. Owner decision `(2541)=a` re-scopes this ticket to view and pose feedback only:

- Human editing stays focused on 3D IK and pose manipulation.
- Detailed JSON property and CRUD authoring remains owned by the Studio AI agent through MCP.
- `/lead-mockup` starts immediately in parallel with the related Quad View and 4-pt Multi-IK tickets; those tickets remain visible here for coordination but do not defer the mockup under `(2541)=a`.

## Scope kept

1. **Timeline channel lanes, duration bars, and frame-grid snapping**:
   - Render `ik`, `prop`, `look`, `expr`, and `blend` lanes.
   - Show `dur` duration bars.
   - Support read, scrub, and click-to-jump interactions with frame-grid snapping.
2. **Read-only Active Now compact context summary**:
   - Include cues inherited from earlier timestamp groups at playhead `t`.
   - Explicitly explain why an `ik`, `prop`, or `look` channel is active, read-only, or blocked at the current playhead, directly answering “왜 여기서 IK 편집이 안 되지?”
   - Click through to the authored `@t` or focus the corresponding 3D handle.
3. **Lightweight live viewport onion-skin toggle**:
   - Default OFF.
   - Show a ±1–2 frame skeleton/wireframe ghost overlay for arc and timing inspection.
   - Never duplicate skinned meshes.

## Scope dropped

The following are explicitly out of scope for the human-facing editor and remain Studio AI agent work through MCP:

- Semantic property form editors: `expr` blendshape sliders; `prop` attach/world/detach/show forms; `reflex` forms; and `ik`/`look`/`blend` optional field adders.
- Per-cue CRUD: add, delete, duplicate, reset, mute, and solo.
- Calibration `R` scale gizmo.

## Decisions

- **(2503)=a**: Wave 2 was split from Wave 1 so the larger structural work could receive dedicated UI/UX design.
- **(2541)=a**: Re-scope Wave 2 to view and pose feedback only. Keep timeline lanes, `dur` bars, frame snapping, read-only Active Now diagnostics, and lightweight onion-skin; leave semantic property forms, per-cue CRUD, and the calibration `R` scale gizmo to the Studio AI agent through MCP. Start `/lead-mockup` immediately in parallel; Quad View and 4-pt Multi-IK remain related coordination work, not mockup blockers.
- **Compatibility tier**: **T0 frontend-only**. This ticket changes no Clip V2 schema, MCP contract, daemon store, or session/worktree/whiteboard store. Existing clips and single-pane sessions remain readable and usable.

## Constraints

- Wave 1 (`261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1`) is complete in `.done/`; build on its unified Selection SoT and contextual strip.
- `/lead-mockup` is an immediate parallel design step under `(2541)=a`; do not defer it until Quad View or 4-pt Multi-IK lands. Ready promotion follows the approved view-only mockup and normal ticket fact-population/review gates.
- Human-facing controls must remain view/pose feedback controls. Do not reintroduce JSON property forms, per-cue CRUD, or calibration scale editing into the UI scope.
- Follow `ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/companion-pet-rigging.md`, `ai-docs/manuals/testing.md`, and the 40,960-byte single-file source limit.
- Onion-skin is a display-only overlay: default OFF, at most two neighboring frames per side, skeleton/wireframe only, and zero skinned-mesh duplication. A failure must fall back to the normal viewport safely.

## Phases

### Phase 1: View-Only UX Contract and Mockup (Pre-`ready/` Promotion)

Define and mock up the view-only Active Now summary, channel-lane timeline, `dur` bars, frame-grid snapping, and default-OFF onion-skin toggle. The Active Now summary must show inherited cues and the current reason each relevant channel is active, read-only, or blocked, with authored-`@t` and 3D-handle focus links. Record the dropped semantic forms, per-cue CRUD, and calibration `R` gizmo as explicit non-goals. Start `/lead-mockup` immediately in parallel with the related Quad View and 4-pt Multi-IK work.

### Phase 2: Timeline and Active-Channel View

Implement the read/scrub/click-to-jump timeline with `ik`/`prop`/`look`/`expr`/`blend` lanes, frame-grid snapping, `dur` bars, and a compact read-only Active Now context derived from all cues inherited at playhead `t`. Preserve the Wave 1 Selection SoT and route authored-time and 3D-handle focus through it. Do not add property-field editing or per-cue CRUD.

### Phase 3: Live Onion-Skin and Verification

Add the lightweight default-OFF ±1–2 frame skeleton/wireframe ghost overlay without duplicating skinned meshes. Verify inherited-channel explanations, blocked/read-only states, timeline interactions, handle focus, safe fallback when the overlay is unavailable, T0 compatibility, locale/style requirements, LF-only sources, and the per-file byte limit.
