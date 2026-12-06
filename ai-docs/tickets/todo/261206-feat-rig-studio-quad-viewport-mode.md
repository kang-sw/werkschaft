---
title: "Rig Studio 4분할(Quad View) 인터랙티브 뷰포트 토글 모드"
blocked-by: 261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1
---

# Rig Studio Interactive Four-Pane (Quad View) Viewport Toggle Mode

## Background

Rig Studio currently presents one interactive viewport at a time. After Wave 1 establishes unified selection, gizmo ownership, and viewport interaction state, authors need a Blender/Maya-style four-pane view for inspecting and manipulating a pose from orthographic and perspective directions without opening additional canvases or losing the current selection.

This ticket adds a renderer-level quad mode to the existing Rig Studio stage. It is an authoring-side viewport feature only: Clip V2 documents, daemon stores, MCP contracts, and the existing single-pane camera state remain unchanged.

## Decisions

- **(2509)=a: Full 4-Pane Interactive Quad View (Blender/Maya style):** Render Top-Left `Top`, Top-Right `Perspective`, Bottom-Left `Front`, and Bottom-Right `Right` panes. Each pane has independent OrbitControls, raycast picking, and a TransformControls binding that follows the hovered/active pane. Highlight the active pane with a subtle border. Render all four panes through four `setViewport`/`setScissor` passes on the single existing WebGLRenderer; do not create extra WebGL contexts.
- **(2510)=a: Independent 4분할 Toggle Button:** Add a dedicated toggle beside the Camera Presets button in the Rig Studio viewport toolbar. Toggling off returns cleanly to the prior single-pane camera state without losing selection or gizmos.
- **Compatibility tier (T0 transparent):** This is frontend viewport UI/renderer behavior only. It makes zero Clip V2 schema, MCP, Go API, daemon-store, or persisted camera-state changes; older documents and single-pane sessions remain readable and usable.

## Constraints

- Applicable manuals (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-typescript.md`
  - `ai-docs/manuals/companion-pet-rigging.md`
- The existing single WebGL canvas and renderer in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js` remain the only rendering context. Quad mode must use scissor/viewport passes and must not duplicate the renderer or canvas.
- The Perspective pane uses `PerspectiveCamera`; Top, Front, and Right use `OrthographicCamera`. Resize handling must synchronize each orthographic frustum and the perspective aspect ratio with its pane-local rectangle.
- OrbitControls, TransformControls, and the raycaster must switch dynamically to the active pane camera and pane-local normalized device coordinates. A hit in one pane must not be interpreted using the full-canvas rectangle or another pane's camera.
- Entering and leaving quad mode preserves the Wave 1 selection SoT, active cue/slot, transform mode, draft edits, gizmo visibility, and the previous single-pane camera pose. A pane-local camera may be reset only by an explicit camera-preset action.
- New labels, toggle text, active-pane affordances, and accessibility names require entries in all 11 locale tables. Follow `ai-docs/manuals/dashboard-style.md` for tonal surfaces, canonical tokens, and dark/light legibility.
- Keep every touched source file strictly below 40,960 bytes and LF-only. Prefer focused modules or helpers over bloating the existing stage file.

## Prior Art

- Existing single-canvas stage and renderer: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js`.
- Existing camera presets and viewport toolbar: the Rig Studio stage template and toolbar bridge under `agents-plugin-tool/internal/wsdashboard/assets/`.
- Existing Wave 1 selection/gizmo contract: `agents-plugin-tool/frontend/src/lib/companion-rig-studio-author/` and `ai-docs/tickets/ready/261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1.md`.

## Prior Decisions

- `261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1` is the prerequisite and owns the unified selection/gizmo interaction contract. This ticket consumes that contract rather than creating a second selection store.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Existing stage renderer, viewport toolbar/template, frontend interaction bridge, and 11 locale tables |
| scope.surface | frontend viewport | Four scissor passes share one WebGLRenderer; no daemon or persisted store surface |
| scope.new_public_symbol | no | No MCP, Go API, Clip V2, or persisted-store additions |
| scope.new_type_contract | internal | Pane descriptors and camera/active-pane routing remain internal to Rig Studio |
| scope.test_surface | existing plus Chromium | Rig Studio frontend tests and Chromium viewport E2E coverage |
| risk.correctness | high | Pane-local camera, NDC, resize, and control rebinding must agree |
| risk.test | high | Four panes, camera restoration, picking, gizmos, resize, 11 locales, and toggle transitions cross runtimes |

## Phases

### Phase 1: Four-Pane Scissor Renderer, Camera Set, and Dynamic Interaction Routing

- Add the four pane descriptors and render Top, Perspective, Front, and Right with four `setViewport`/`setScissor` passes on the existing renderer and canvas.
- Add the Perspective camera plus three orthographic cameras, with pane-aware resize/frustum synchronization and stable labels.
- Route hover, active-pane highlighting, raycast picking, OrbitControls, and TransformControls through the pane-local camera and NDC rectangle. Preserve the Wave 1 selection SoT and avoid duplicate gizmo ownership.
- Verify single-canvas operation, no extra WebGL contexts, correct pane orientation, resize behavior, active-pane border, and picking/transform behavior in every pane.

### Phase 2: Toolbar Toggle, Labels, Localization, and Browser Verification

- Add the independent 4분할 toggle beside Camera Presets. Enter quad mode from the current single-pane camera and restore that camera exactly when toggled off while retaining selection and gizmos.
- Add pane labels, active-pane accessibility state, all 11 locale translations, and dark/light styling consistent with the dashboard manual.
- Run focused frontend tests and Chromium E2E covering toggle transitions, camera restoration, pane-local picking, gizmo manipulation, resize, and no-context-regression assertions.
