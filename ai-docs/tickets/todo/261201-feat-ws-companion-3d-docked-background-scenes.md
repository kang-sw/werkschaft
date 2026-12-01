---
title: "컴패니언 240×280 도킹 3D 배경 씬 시스템 (claude.xlarge 프로토타입 기반)"
related:
  261201-epic-ws-companion-clip-v2-animation-system: sequenced right after Child #2 (Rig Studio v2 co-authoring) lands
---

# Companion 240x280 Docked 3D Background Scenes (Based on `claude.xlarge` Prototype)

## Background

During the 2026-12-01 3D companion look-dev showcase (`companion-3d-scene-showcase`), three independent prototypes were reviewed live on the whiteboard. The `claude.xlarge (opus/xhigh)` prototype (`b85824051`, tracked at `ai-docs/assets/mockups/261201/companion-3d-scene-claude/index.html`) achieved the target visual quality with two scenes (Colosseum 3-level panoramic glass elevator and Moraine Lake Ten Peaks with half-resolution HDR planar water reflection), custom anime-film GLSL lighting/grading, MToon VRM lighting synchronization, and a built-in 240x280 docked framing mode.

The owner confirmed `(1880)=a`: capture this track in `todo/` now and integrate it into the live Werkschaft companion stage right after Child #2 (`261201-feat-ws-companion-rig-studio-v2-coauthor`) finishes.

## Decisions

- **Visual baseline (`(1880)=a`)**: Adopt `ai-docs/assets/mockups/261201/companion-3d-scene-claude/index.html` (`b85824051`) as the canonical visual reference for companion 3D background scenes (Colosseum glass elevator + Moraine Lake HDR planar water reflection + anime-film GLSL shading + MToon VRM lighting sync + 240x280 docked framing).
  - Rejected: `ai-docs/assets/mockups/261201/companion-3d-scene-upgrade/` (Moraine Lake failed look-dev; Colosseum aesthetically weak) and `ai-docs/assets/mockups/261201/companion-3d-scene-codex/` (aesthetically weaker than the Claude look-dev).
- **Sequencing (`(1880)=a`)**: Capture in `todo/` now and defer `ready/` promotion and implementation until Child #2 (`261201-feat-ws-companion-rig-studio-v2-coauthor`) lands.

## Constraints

- **Visual reference**: `ai-docs/assets/mockups/261201/companion-3d-scene-claude/index.html` (tracked at `b85824051`). Verification at implementation time must compare live docked 240x280 and expanded captures side by side against this reference.
- **Performance priority (`ai-docs/manuals/performance.md`)**: Strictly respect `File Access > CPU/GPU > Memory`. Always-on 240x280 docked rendering must operate within an explicit low-overhead GPU/CPU/memory budget (DPR cap, idle/background frame throttling, toggleable/off default or quality tier, zero background file I/O, clean WebGL resource disposal on scene switch or hide).
- **Applicable manuals**: `ai-docs/manuals/performance.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/shipped-surface-boundary.md`.
- **File size & compatibility**: Keep all non-exempt source files strictly under `40,960` bytes; maintain T0 compatibility with existing companion packs and dashboard settings.

## Phases

### Phase 1: Integrate 240x280 Docked 3D Background Scene System into Live Companion Stage

Bring the `claude.xlarge` 3D scene renderer and scene presets (Colosseum glass elevator, Moraine Lake) into the live Werkschaft VRM companion stage with VRM MToon lighting synchronization, scene/time-of-day/session-state selection controls, and strict docked GPU/CPU/memory budgets.

*(Detailed UX/config knobs — default on/off posture, quality tier presets, and time-of-day vs session-state binding — will be settled through the Open Decision Queue when promoting this ticket from `todo/` to `ready/`.)*

- **Verification expectations**:
  - Real VRM 0.x and VRM 1.0 rendering QA in Playwright headless Chromium against the live companion 240x280 docked stage.
  - Side-by-side visual comparison of live captures against `ai-docs/assets/mockups/261201/companion-3d-scene-claude/index.html`.
  - Measurable GPU/frame-budget and clean WebGL disposal verification (no leaked buffers/textures across scene switches, zero file I/O on interactive ticks).
