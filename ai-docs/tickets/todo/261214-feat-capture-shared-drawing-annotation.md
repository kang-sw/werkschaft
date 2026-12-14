---
title: "창 캡처·파일 카드 캡처 공용 벡터 드로잉(펜·획 지우개·실행 취소) 추가"
related:
  261214-feat-window-capture-instant-trigger-and-full-attach: sibling (also edits window-camera.ts; preserve instant full-window attach shortcut)
---

# Shared Vector-Stroke Drawing Annotation for Window Capture and File-Card Capture

## Background

Werkschaft provides two in-app region capture flows that attach cropped PNG snapshots to chat/composer notes:
1. **Window capture (`openFrozenOverlay` in `agents-plugin-tool/frontend/src/lib/window-camera.ts`):** freezes the shell/window into a fixed full-viewport overlay (`dashboard-ide-shell.css:892-948`), lets the user drag/resize a selection box, and opens the capture-note popover (`openCaptureNote`).
2. **HTML / file-card preview region capture (`agents-plugin-tool/internal/wsdashboard/assets/preview-region.js` + geometry module `agents-plugin-tool/frontend/src/preview-region-capture.ts`):** overlays the preview card (`dashboard-preview-region.css:9-37`), clamps selection bounds to the visible content/ancestor frame rect, and opens the same capture-note popover (`dashboard-composer-selections.js:608-631` / `board-popup-composer.js`).

Today, neither capture flow lets users draw quick visual callouts (circles, arrows, underlines, highlights) directly on the captured area before attaching it. Verified codebase traps discovered during pre-ticket exploration:
- Both flows currently call `openCaptureNote` immediately upon selection release (`regionUp -> regionProduce -> regionNoteOpen` in `preview-region.js:630-688,795-817`, and `window-camera.ts:726-745`), which auto-focuses `.bpc-input` (`board-popup-composer.js:1438-1495`). Leaving `.bpc-input` focused while drawing on `.pv-rc-layer` (which calls `e.preventDefault()` on `pointerdown` at `preview-region.js:589`) causes `Ctrl+Z`/`Ctrl+Y` to hit native textarea undo/redo instead of drawing undo/redo, and causes `BoardPopupComposer._onDocKeyDown` (`board-popup-composer.js:967-985`) to intercept `Escape` and tear down the entire capture session.
- Both flows treat any pointer press inside the selection box as a fallback move drag (`window-camera.ts:588-592`, `preview-region.js:593-598`) alongside the centered 24×24px `.pv-rc-grip` and 8 straddling 10×10px resize handles (`dashboard-preview-region.css:21-37`), and both overlay layers use `overflow: hidden` (`dashboard-preview-region.css:9`, needed for the `0 0 0 9999px` dimming box-shadow). When a user selects a full-window or edge-touching region, external margin is `0`, clipping any strictly-outside handles.
- Rig Studio's existing pencil tool is raster-based and cannot support clean stroke-unit erasing or lossless region resizing.

## Decisions

- **Owner directive (confirmed 2026-12-14) — Shared vector-stroke drawing engine for both capture surfaces:**
  - Build one shared, pure-TypeScript vector-stroke drawing annotation engine (new module under `agents-plugin-tool/frontend/src/`, distinct from Rig Studio's raster pencil) and integrate it into **both** window capture (`window-camera.ts`) and HTML/file-card capture (`preview-region.js`).
  - Core annotation tools:
    - **Pen tool** with selectable ink colors (high-contrast callout palette suitable for both dark and light captured content) and stroke-width presets/control.
    - **Stroke-unit eraser** (clicking or dragging across a vector stroke removes the entire intersecting stroke cleanly, rather than raster pixel erasing).
    - **Undo / Redo** (`Ctrl+Z`, `Ctrl+Y`, `Ctrl+Shift+Z`, plus toolbar buttons) and **Clear all** (undoable as a single history step).
  - **Lossless source & PNG baking:** Maintain vector strokes non-destructively in capture/content coordinate space during editing so undoing, erasing, or adjusting the selection box never degrades the underlying captured image; composite the vector strokes onto the cropped export canvas at full export/DPR resolution when generating the attached PNG (and its note-popover thumbnail).
- **`(3874)=b` (confirmed 2026-12-14) — 2-step capture flow (Select region -> Dedicated Drawing/Annotation step -> Next to Memo & Attach):**
  - Releasing a valid selection drag enters the **dedicated Step 2 drawing/annotation stage** with the capture-note popover (`s.note` / `openCaptureNote`) kept **closed** while annotating.
  - Because `s.note` is closed during Step 2, `Ctrl+Z` / `Ctrl+Y` / `Ctrl+Shift+Z` and `Escape` route cleanly to the drawing stage without conflicting with `.bpc-input` textarea focus or `BoardPopupComposer._onDocKeyDown`.
  - Clicking **Next (Memo & Attach)** (or pressing `Enter` when not editing text) composites the current annotated selection into the PNG result and opens the capture-note popover (`openCaptureNote`) with the annotated thumbnail ready to attach (supporting fast 1-click/Enter passthrough when no strokes are drawn).
  - Preserve the sibling instant 1-click full-window attach shortcut (`261214-feat-window-capture-instant-trigger-and-full-attach`) if present on `develop`.
- **`(3904)=a` (confirmed 2026-12-14) — Default Draw mode + explicit toolbar 'Adjust region' mode toggle:**
  - Entering Step 2 defaults immediately to **Draw mode**:
    - The entire interior of the selection box is dedicated to drawing/erasing (interior fallback move drag is disabled in Draw mode).
    - The centered 24×24px move grip (`.pv-rc-grip`) and 8 resize handles are hidden/inactive in Draw mode so drawing stays completely unobstructed, including on full-window or edge-touching selections where outside margin is `0`.
  - Clicking the toolbar **Adjust region** toggle switches into **Adjust mode**, restoring the existing box move (interior drag + center grip) and 8-direction resize handles (`nw/n/ne/e/se/s/sw/w`).
  - Clicking **Pen** / **Eraser** (or toggling Adjust off) returns to **Draw mode** with all existing vector strokes preserved and anchored in source/content coordinates so moving or resizing the selection box keeps strokes aligned to the underlying image content.
  - Toolbar chrome uses Werkschaft's borderless tonal surface styling (`dashboard-style.md`), clamps safely inside the visible viewport/layer bounds so it is never clipped by `overflow: hidden` on edge or full-window selections, and is exempt from overlay pointerdown capture.
- **Compatibility tier: T0 (transparent).**
  - Pure frontend/UI enhancement within `agents-plugin-tool/frontend/src/`, `agents-plugin-tool/internal/wsdashboard/assets/`, and `agents-plugin-tool/internal/wsi18n/tables/*.json`.
  - Zero changes to MCP tool schemas/arguments, `/mcp` hello, shared ring/SQLite on-disk schemas, tracker events, or config manifests.
- **Rejected:**
  - `(3874)` option `a` (opening the capture-note popover simultaneously with drawing right after region drag) — introduces focus, `Escape`, and `Ctrl+Z`/`Ctrl+Y` conflicts with `.bpc-input` and `BoardPopupComposer._onDocKeyDown`.
  - `(3904)` option `b` (simultaneous mode-less interaction with a strictly-outside move handle above the box + always-draw interior) — incompatible with `overflow: hidden` dimming layers when selections touch the top/viewport edge or cover the full window (zero outside margin clips external handles or forces overlapping inside-flip complexity).
  - Reusing Rig Studio's raster canvas pencil — does not support clean stroke-unit erasing or lossless region adjustment.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Bounded residency & teardown (`ai-docs/manuals/frontend-authoring.md`):** Cleanly dispose canvas elements, pointer/keyboard listeners, and stroke history buffers on capture cancel, apply, window close, or card unmount so repeated captures leak zero DOM nodes or listeners.
- **Zero extra disk I/O (`ai-docs/manuals/performance.md`):** Keep all drawing state, undo/redo stacks, and export compositing strictly in browser memory.
- **Localization:** Add localized tooltips/labels for all new drawing toolbar controls (Pen, Eraser, Color, Width, Undo, Redo, Clear, Adjust region, Next / Memo & Attach) across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
- **Frontend fast-verification & remote Go tests:** Run `node agents-plugin-tool/frontend/build.mjs --install` (0 warnings), `npm run --prefix agents-plugin-tool/frontend verify`, `python agents-plugin-tool/scripts/generate-package-assets.py --check`, and run targeted Go tests (`./internal/frontendcontract`, `./internal/wsi18n`, and affected `./internal/wsdashboard` unit tests) on `w5090` via `ws/exec.locked(profile: "w5090", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with `export PATH="$HOME/sdk/go/bin:$PATH"; GOMAXPROCS=8` and `go test -p 2 -parallel 4`. Never run unfiltered `-tags browser` sweeps; use targeted unit/DOM tests for vector geometry, hit-testing, undo/redo, mode transitions, and PNG compositing.

## Prior Art

- `agents-plugin-tool/frontend/src/lib/window-camera.ts:449-821` (`openFrozenOverlay`, selection render, move/resize pointer bindings, note open/apply, `resultSeq` invalidation).
- `agents-plugin-tool/frontend/src/preview-region-capture.ts:3-48` (shared region geometry `Handle`, `MIN_SELECTION`, `adjustRect`, `rectFromPoints`, `intersectRect`, `imageContentRect`).
- `agents-plugin-tool/internal/wsdashboard/assets/preview-region.js:9,343-817` (file/HTML card region capture overlay, `regionVisibleRect`, `regionDown`/`regionUp`, `regionProduce`, `regionNoteOpen`, `regionTeardown`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-preview-region.css:9-37` & `dashboard-ide-shell.css:892-948` (shared overlay layer, box, handles, grip, `wcam-bar`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js:157-169,608-631` & `agents-plugin-tool/internal/wswhiteboard/assets/board-popup-composer.js:908-1025,1438-1495,1693-1760` (capture-note popover anchoring, focus, `Escape` handling, and `data-bpc-exempt`).

## Phases

### Phase 1: Shared Vector-Stroke Annotation Engine and 2-Step Capture Drawing UX

**Goal:** Deliver a shared vector-stroke drawing overlay (pen colors/width, stroke-unit eraser, undo/redo/clear, full-resolution PNG baking) integrated into both window capture and HTML/file-card preview capture under the 2-step flow (`(3874)=b`) and default-Draw + Adjust-region toggle model (`(3904)=a`).

**Scope:**
1. **Shared vector-stroke annotation engine (`agents-plugin-tool/frontend/src/`):**
   - Implement a pure-TypeScript, dependency-free vector-stroke engine & overlay controller module reusable by both `window-camera.ts` and `preview-region.js` (exposed cleanly to the dashboard preview bundle without duplicating logic).
   - Model strokes in content/image coordinates with point smoothing (e.g., quadratic midpoint smoothing), color, and width; support stroke-unit hit-testing for the eraser (point-to-segment distance with zoom/DPR-aware tolerance so clicking or dragging across a stroke removes the entire stroke), bounded undo/redo history (covering draw, erase, and clear), and high-DPI canvas rendering plus final export compositing onto the cropped target canvas.
2. **2-step flow & Draw/Adjust mode integration in Window Capture (`agents-plugin-tool/frontend/src/lib/window-camera.ts`, `dashboard-ide-shell.css`) and File/HTML Card Capture (`agents-plugin-tool/internal/wsdashboard/assets/preview-region.js`, `dashboard-preview-region.css`):**
   - On selection drag completion (valid box >= `MIN_SELECTION`), transition into Step 2 **Draw mode** with `openCaptureNote` deferred (kept closed while annotating): mount the shared drawing canvas aligned to the selection/content rect, hide `.pv-rc-grip` and resize handles, disable interior fallback move drag, and display the clamped borderless tonal annotation toolbar (Pen, Eraser, color swatches, stroke width, Undo, Redo, Clear, **Adjust region** toggle, and **Next** button).
   - In **Adjust mode**, hide/suspend drawing pointer capture and restore existing interior move drag, `.pv-rc-grip`, and 8 resize handles while continuing to render existing strokes anchored to content coordinates; invalidate stale capture results (`resultSeq`) cleanly when region or strokes change.
   - Route Step 2 keyboard shortcuts cleanly: `Ctrl+Z` (undo), `Ctrl+Y` / `Ctrl+Shift+Z` (redo), `Enter` (Next -> open capture-note popover with baked PNG), and `Escape` (exit Step 2 / cancel cleanly without fighting `BoardPopupComposer._onDocKeyDown`).
   - Clicking **Next** composites active strokes clipped to the selected rect into the exported PNG blob/data URL and opens `openCaptureNote` with the annotated preview; closing/tearing down disposes all listeners, canvases, and stroke buffers.
   - Keep `261214-feat-window-capture-instant-trigger-and-full-attach` full-window instant attach compatibility intact if merged.
3. **Localization & styling (`agents-plugin-tool/internal/wsi18n/tables/*.json`, `dashboard-preview-region.css`, `dashboard-ide-shell.css`):**
   - Style the annotation toolbar and active tool states per `dashboard-style.md` (dark and light themes, viewport/edge clamping without `overflow: hidden` clipping).
   - Add all new toolbar labels/tooltips across all 11 locale tables.
4. **Verification:**
   - Frontend unit tests (`npm run --prefix agents-plugin-tool/frontend verify`): vector stroke creation/serialization, stroke-unit eraser hit-testing (click and drag), undo/redo/clear stacks, coordinate preservation across box move/resize, PNG export compositing (verifying pixels rendered onto cropped canvas at DPR scale), Step 2 Draw/Adjust mode state machine, and listener/DOM teardown.
   - Build & parity gates: `node agents-plugin-tool/frontend/build.mjs --install` (0 warnings), `python agents-plugin-tool/scripts/generate-package-assets.py --check`.
   - Remote Go gates on `w5090` (`sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]`, `sync_mode: "incremental"`, `GOMAXPROCS=8`, `go test -p 2 -parallel 4`): `./internal/frontendcontract`, `./internal/wsi18n`, and affected `./internal/wsdashboard` unit tests.
   - Record `### Result` and report `next: merge`.
