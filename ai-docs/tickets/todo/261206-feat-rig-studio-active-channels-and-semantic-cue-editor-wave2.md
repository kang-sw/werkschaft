---
title: "Rig Studio 활성 채널 통합 Inspector · 시맨틱 큐 에디터 · 타임라인 레인 및 실시간 어니언스킨 (Wave 2)"
related:
  261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1: prerequisite (Wave 1 unified selection SoT, gizmos, rotation, pole, ESC, and Quick Wins)
---

# Rig Studio Active-Channel Inspector, Semantic Cue Editor, Timeline Lanes, and Live Onion-Skin (Wave 2)

## Background

During the 2026-12-06 systematic Rig Studio UX & Viewport-Inspector Parity sweep (`develop @ 004448487`), owner decisions `(2502)=a`, `(2503)=a`, and `(2504)=a` split Rig Studio improvements into two waves:

- **Wave 1** (`261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1`): unified Selection & Gizmo SoT, Eye-menu cleanup, contextual bar, co-rendered IK pole handle, `prop`/`ik` rotation gizmo, `ESC` deselect, edit-away-from-cue-time unification, and Inspector semantic labels / modifier scrubbing / keyboard Quick Wins.
- **Wave 2 (this ticket)**: larger structural Inspector and Timeline upgrades that require dedicated UI design (and likely a `/lead-mockup` pass before `ready/` promotion):

1. **Active-channel Inspector vs latest-group-only view**:
   - Currently `timeline.ts:37-45` and `workspace.ts:270,344-348` show only the cues declared in the latest timestamp group at or before the playhead. Long-lived `ik`, `prop`, or `look` cues authored in an earlier timestamp group (e.g., `t=0.0s`) remain active in playback at `t=1.2s` yet disappear from the Inspector and lose selection.
2. **Semantic cue editors & per-cue CRUD**:
   - Currently `inspector.ts:92-265` edits existing numeric leaves only. Changing non-numeric options or adding/removing cues forces animators back into raw JSON source editing:
     - `expr`: expression selector + facial blendshape slider panel.
     - `prop`: `attach(socket)` / `world(Point)` / `detach` mode switch, socket picker, and `show` boolean toggle.
     - `reflex`: channel (`blink`/`saccade`/`lipsync`/`spring`) and state (`auto`/`on`/`off`) toggles.
     - `ik` / `ik_off` / `look` / `blend` / `blend_off`: effector/solver/camera-or-anchor/clip selectors and optional field insertion (`pole`, `rot`, `aim`, `arc`, `via`).
     - Per-cue add, delete, duplicate, reset, mute/solo, and search/filter controls, plus preserving expanded/collapsed state per cue across timestamp-group navigation (`inspector.ts:62-74`).
3. **Timeline channel lanes, duration bars & frame snapping**:
   - Currently `authoring-timeline.ts:24-54` renders one marker per timestamp group without per-channel lanes, cue duration (`dur`) bars, or frame-grid snapping during scrubbing/retiming.
4. **Live viewport onion-skin / ghost motion preview**:
   - `skeletal_trace` (`capture-controller.ts:271-283`) is strictly an offline capture overlay; there is no live viewport ghost/onion-skin toggle for inspecting arcs and timing during timeline scrubbing.
5. **Calibration-strip scale gizmo (optional)**:
   - Prop calibration exposes `offset`, `rotation`, and `scale` (`calibration-strip.ts:122,275-328`) via sliders only; consider `R` scale gizmo parity for calibration mode (`prop` Clip V2 cues themselves have no `scale` schema field).

## Decisions

- **(2503)=a**: Deferred out of Wave 1 into this standalone backlog ticket so Wave 1 lands quickly and safely while Wave 2 gets dedicated UI/UX design before implementation.
- **Compatibility tier**: Expected **T0 frontend-only** (no Clip V2 schema breaking changes); confirm at `ready/` promotion.

## Constraints

- Depends on Wave 1 (`261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1`) landing first so Wave 2 builds directly on the unified Selection SoT and contextual strip.
- Visual/layout design for the Active-Channel Inspector, Semantic Cue Editor, and Timeline Channel Lanes should go through `/lead-mockup` before promoting to `ready/`.
- Follow `ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/companion-pet-rigging.md`, `ai-docs/manuals/testing.md`, and the 40,960-byte single-file source limit.

## Phases

### Phase 1: Design & Scope Breakdown (Pre-`ready/` Promotion)

Before moving to `ready/`, settle policy questions on:
1. Active-channel Inspector layout (combined "Active now" section vs "Current group + Inherited active" split).
2. Priority order of semantic cue editors (`expr` sliders + `prop` attach/show + `ik` field adders vs full CRUD).
3. Timeline channel lanes & live viewport onion-skin scope (frame count, performance budget under WebGL2).
4. Whether calibration-strip `scale` gizmo (`R`) is included.
