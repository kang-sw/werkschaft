---
title: "창 캡처·파일 카드 캡처 공용 벡터 드로잉(펜·획 지우개·실행 취소) 추가"
related:
  261214-feat-window-capture-instant-trigger-and-full-attach: sibling (also edits window-camera.ts; preserve instant full-window attach shortcut)
blocked-by:
  - 261214-feat-window-capture-instant-trigger-and-full-attach
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 64deddf7b018c7b8
completed: 2026-12-15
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
  - Preserve the sibling instant 1-click full-window attach shortcut (`261214-feat-window-capture-instant-trigger-and-full-attach`), which lands first (Decision `(3938)`).
- **`(3904)=a` (confirmed 2026-12-14) — Default Draw mode + explicit toolbar 'Adjust region' mode toggle:**
  - Entering Step 2 defaults immediately to **Draw mode**:
    - The entire interior of the selection box is dedicated to drawing/erasing (interior fallback move drag is disabled in Draw mode).
    - The centered 24×24px move grip (`.pv-rc-grip`) and 8 resize handles are hidden/inactive in Draw mode so drawing stays completely unobstructed, including on full-window or edge-touching selections where outside margin is `0`.
  - Clicking the toolbar **Adjust region** toggle switches into **Adjust mode**, restoring the existing box move (interior drag + center grip) and 8-direction resize handles (`nw/n/ne/e/se/s/sw/w`).
  - Clicking **Pen** / **Eraser** (or toggling Adjust off) returns to **Draw mode** with all existing vector strokes preserved and anchored in source/content coordinates so moving or resizing the selection box keeps strokes aligned to the underlying image content.
  - Toolbar chrome uses Werkschaft's borderless tonal surface styling (`dashboard-style.md`), clamps safely inside the visible viewport/layer bounds so it is never clipped by `overflow: hidden` on edge or full-window selections, and is exempt from overlay pointerdown capture.
- `(3944)` **Produce at Next (technical):** Releasing a valid selection only enters Step 2; the surface's produce hook (window `crop()`, image crop, frame `regionFrameProduce` incl. `regionLiveCapture` and lineage) runs when Next is pressed, against the final region, and its raster is composited with the strokes. For frame cards, `regionChromeHide` hides the layer (drawing canvas and toolbar included) before the native capture, so the page raster is captured clean and the strokes are baked on top.
  - Produce at Next over produce at release - region and strokes are final only at Next; a release-time raster would be stale after any Adjust-mode move/resize and would cost a wasted native capture IPC per adjustment. Uncertainty: animated frame content may differ between drawing time and Next; accepted.
- `(3945)` **Raster-less frame sessions skip Step 2 (technical):** When `regionCaptureHost()` reports no `capture.rect.v1` host (`unavailable`, `secondary-window`, `older-shell`) the frame card keeps today's flow (release -> produce -> note with DOM lineage only); Step 2 is not offered. A runtime `capture-failed` raster at Next opens the note with the existing omitted-raster notice and drops the strokes.
  - Skip over allowing drawing - strokes are only ever baked onto a raster (Owner directive), so drawing with no raster would be silently discarded.
- `(3946)` **Delivery boundary (technical):** The stroke engine and the shared Step 2 controller (canvas mount, toolbar DOM, Draw/Adjust state, keyboard routing, teardown) live in new TS modules under `agents-plugin-tool/frontend/src/lib/` and are re-exported from `preview-region-capture.ts`. `window-camera.ts` imports them directly; `preview-region.js` reaches them through the already lazily imported `data-preview-region-module` bundle (`s.mod`).
  - Re-export over a new `build.mjs` chunk or classic global - reuses the existing lazy module path both surfaces already load, no new template attribute or asset entry; one toolbar implementation keeps both surfaces identical.
- `(3947)` **Full-window attach bypasses Step 2 (announced):** The sibling `.wcam-bar` "Attach full window" button (`261214-feat-window-capture-instant-trigger-and-full-attach` Decision `(3866)`) keeps opening `openCaptureNote` directly with the full-frame result, without Step 2. Citation: this ticket's `(3874)=b` bullet "Preserve the sibling instant 1-click full-window attach shortcut" and sibling `(3866)` ("opens the existing `openCaptureNote` -> `addPreviewRegionCapture` flow"). Annotating the full window remains possible by dragging a full-window selection.
- `(3936)` **Tool parameters (technical):** Palette: red `#FF3B30` (default), yellow `#FFD60A`, green `#34C759`, blue `#0A84FF`, white `#FFFFFF`, black `#000000`. Width presets: 2 / 4 (default) / 8 CSS px at the scale where the stroke is drawn, stored in content/image units so export scales with DPR. Undo history bounded to 100 entries (oldest dropped). Tool, color, and width reset per capture session (no persistence).
  - Fixed six-swatch palette and three width presets over a free color picker/slider - covers dark and light content with high contrast, keeps the toolbar small, and needs no storage (Constraint: zero extra disk I/O).
- `(3937)` **Oversize check stays at Attach (announced):** The sibling `(3877)=a` `image.size > IMG_BYTES` refusal (`js.camera.apply.toolarge`) runs on the baked PNG before `addPreviewRegionCapture`, at Attach in the note, keeping the note open. Citation: sibling `261214-feat-window-capture-instant-trigger-and-full-attach` Decision `(3877)=a` ("Before calling `addPreviewRegionCapture` ... keeps the note open").
- `(3948)=c` **Escape in Step 2 (confirmed 2026-12-14):** With the note closed, `Escape` in Adjust mode returns to Draw mode; in Draw mode it closes the whole capture session (strokes discarded). A drag in progress still swallows `Escape` as today.
- `(3935)=b` **Note `reselect` returns to Step 2 (confirmed 2026-12-14):** The capture note's `.pv-rc-reselect` button closes the note and returns to Step 2 Draw mode with region and strokes preserved; it is relabeled "Back to edit" (`ko`: "편집으로 돌아가기") in all 11 locales. The full-window-attach note (Decision `(3947)`) has no Step 2 state and keeps today's reselect (clear region, back to drag-to-select) and label.
- `(3938)` **Sibling lands first (technical, confirmed 2026-12-14):** `blocked-by: 261214-feat-window-capture-instant-trigger-and-full-attach` is recorded alongside the `related:` entry. The sibling is `ready/` but unimplemented (`window-camera.ts` unchanged on `origin/develop` @ `a1b18d648d`); both tickets rewrite `openFrozenOverlay` / `.wcam-bar`, and Decisions `(3947)` / `(3937)` build on its `(3866)` / `(3877)` behavior.
  - `blocked-by` over `related:`-only - avoids a conflicting parallel rewrite of `openFrozenOverlay`. Cost: dispatch waits until the sibling is `.done/`.
- **Compatibility tier: T0 (transparent).**
  - Pure frontend/UI enhancement within `agents-plugin-tool/frontend/src/`, `agents-plugin-tool/internal/wsdashboard/assets/`, and `agents-plugin-tool/internal/wsi18n/tables/*.json`.
  - Zero changes to MCP tool schemas/arguments, `/mcp` hello, shared ring/SQLite on-disk schemas, tracker events, or config manifests.
- **Rejected:**
  - `(3874)` option `a` (opening the capture-note popover simultaneously with drawing right after region drag) — introduces focus, `Escape`, and `Ctrl+Z`/`Ctrl+Y` conflicts with `.bpc-input` and `BoardPopupComposer._onDocKeyDown`.
  - `(3904)` option `b` (simultaneous mode-less interaction with a strictly-outside move handle above the box + always-draw interior) — incompatible with `overflow: hidden` dimming layers when selections touch the top/viewport edge or cover the full window (zero outside margin clips external handles or forces overlapping inside-flip complexity).
  - Reusing Rig Studio's raster canvas pencil — does not support clean stroke-unit erasing or lossless region adjustment.
  - `(3948)` option `a` (`Escape` closes the whole capture from both modes) — makes Adjust an irreversible exit path; option `b` (`Escape` returns to Step 1 discarding region and strokes) — adds a second stage to the established single-key cancel.
  - `(3935)` option `a` (note `reselect` clears region and strokes back to Step 1) — one click discards annotation work while Step 2 already offers Adjust region and Clear all; option `c` (both "Back to edit" and "Reselect" buttons) — redundant with Step 2's Adjust region.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Bounded residency & teardown (`ai-docs/manuals/frontend-authoring.md`):** Cleanly dispose canvas elements, pointer/keyboard listeners, and stroke history buffers on capture cancel, apply, window close, or card unmount so repeated captures leak zero DOM nodes or listeners.
- **Zero extra disk I/O (`ai-docs/manuals/performance.md`):** Keep all drawing state, undo/redo stacks, and export compositing strictly in browser memory.
- **Localization:** Add localized tooltips/labels for all new drawing toolbar controls (Pen, Eraser, Color, Width, Undo, Redo, Clear, Adjust region, Next / Memo & Attach) and the note's relabeled "Back to edit" button (Decision `(3935)`) across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).
- **Frontend fast-verification & Go tests:** Run `node agents-plugin-tool/frontend/build.mjs --install` (0 warnings), `npm run --prefix agents-plugin-tool/frontend verify`, `python agents-plugin-tool/scripts/generate-package-assets.py --check`, and run targeted Go tests (`./internal/frontendcontract`, `./internal/wsi18n`, and affected `./internal/wsdashboard` unit tests) through `ws/exec.locked` with `go test -p 2 -parallel 4`. Check the host's `exec.lock_profiles` (`ws/config.get`) / local machine context for a remote offload profile and use it with `sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]`, `sync_mode: "incremental"`; when none is configured, run local `ws/exec.locked` without `profile`. Never run unfiltered `-tags browser` sweeps; use targeted unit/DOM tests for vector geometry, hit-testing, undo/redo, mode transitions, and PNG compositing.

## Prior Art

- `agents-plugin-tool/frontend/src/lib/window-camera.ts:449-846` (`openFrozenOverlay`, selection render, move/resize pointer bindings, note open/apply, `resultSeq` invalidation).
- `agents-plugin-tool/frontend/src/preview-region-capture.ts:3-48` (shared region geometry `Handle`, `MIN_SELECTION`, `adjustRect`, `rectFromPoints`, `intersectRect`, `imageContentRect`).
- `agents-plugin-tool/internal/wsdashboard/assets/preview-region.js:9,343-925` (file/HTML card region capture overlay, `regionVisibleRect`, `regionDown`/`regionUp`, `regionProduce`, `regionNoteOpen`, `regionTeardown`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-preview-region.css:9-37` & `dashboard-ide-shell.css:892-948` (shared overlay layer, box, handles, grip, `wcam-bar`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js:157-169,608-631` & `agents-plugin-tool/internal/wswhiteboard/assets/board-popup-composer.js:908-1025,1438-1495,1693-1760` (capture-note popover anchoring, focus, `Escape` handling, and `data-bpc-exempt`).

## Prior Decisions

- 261212-feat-desktop-status-camera (2026-12-13, Result): "Desktop adds the capabilities capture.window.v1 and capture.region-context.v1 and the ws:window-camera:* channels with their own sender predicate." — bearing: constrains
- 261212-feat-preview-capture-badge-and-secondary-electron (2026-12-13, Result): "Phase 1 landed on impl/develop/clad-guise-wince (7e8725bd12..7de039fe32); lite review clean; owner visual check pending after integration." — bearing: supports
- 261210-feat-preview-card-region-capture-and-dom-lineage (2026-12-11, commit): "Lifecycle invariants: one session per card at card._pvRegion; its single .pv-rc-layer lives in card.body and body carries data-pv-capture only while it is open." — bearing: constrains
- 662fd8179b83 (2026-12-12, commit): "Bounded intersecting structure also applies to existing HTML and SVG previews. Keep their timing and old capture contracts." — bearing: constrains
- 73a11c7b0f4a (2026-12-12, commit): "Fit and crop use the PNG natural size against the viewport because Electron capturePage PNGs equal viewport x devicePixelRatio; the host suppresses card views while frozen" — bearing: constrains
- 1f63f0ba667c (2026-12-11, commit): "Hide overlay and note popup through the existing nested chrome helpers, wait two animation frames, and restore in finally." — bearing: constrains
- 261214-bug-v0558-ci-test-parity-and-windows-shards (2026-12-14, commit): "Prebuilt-bundle loading invariant: clean CI go-test shards download only assets/generated/*.mjs without frontend/node_modules" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/{new drawing module,lib/window-camera.ts,preview-region-capture.ts}, agents-plugin-tool/internal/wsdashboard/assets/{preview-region.js,dashboard-ide-shell.css,dashboard-preview-region.css}, agents-plugin-tool/internal/wsi18n/tables/*.json |
| scope.surface | cross-module | shared TypeScript drawing engine in frontend/src/, window-camera.ts frozen overlay, classic preview-region.js card capture overlay, dashboard CSS, and 11 wsi18n locale tables |
| scope.new_public_symbol | yes | new shared vector-stroke engine and overlay controller export under agents-plugin-tool/frontend/src/ consumed by window-camera.ts and preview-region.js |
| scope.new_type_contract | yes | new vector-stroke model, drawing mode/toolbar state contract, and additive wsi18n keys across 11 locale tables |
| scope.test_surface | new-files | new unit test file alongside the shared drawing module plus existing window-camera.test.ts, preview-region-capture.test.ts, and targeted wsdashboard/wsi18n/frontendcontract tests |
| complexity.reuse_points | confirmed | openFrozenOverlay in window-camera.ts#L454-L846, preview-region-capture.ts#L1-L118, preview-region.js#L343-L925, openCaptureNote in dashboard-composer-selections.js#L608-L631, and data-bpc-exempt in board-popup-composer.js#L10 |
| complexity.side_effect_risk | moderate | deferring openCaptureNote until Next alters pointer, Escape/Enter/Ctrl+Z routing, resultSeq invalidation, and listener/canvas teardown across two capture overlays with zero disk I/O |
| risk.correctness | high | coordinate transforms across CSS zoom, DPR scaling, objectFit contain, stroke hit-testing, resultSeq race invalidation, and frame live capture deferred to Next under regionChromeHide (Decision (3944)) |
| risk.fit | moderate | bridges ESM TypeScript window-camera.ts and classic preview-region.js without duplicating logic and preserves compatibility with sibling 261214-feat-window-capture-instant-trigger-and-full-attach |
| risk.test | moderate | pure TS stroke/compositing/state tests run in Node while DOM/canvas interactions, 2-step keyboard routing, and frame vs image capture behavior require targeted browser/asset tests |
| risk.security_or_contract | moderate | preserves data-bpc-exempt, iframe/window origin boundaries, IMG_BYTES/MAX_PNG caps, and T0 compatibility without touching MCP/IPC/store schemas |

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
   - Route Step 2 keyboard shortcuts cleanly: `Ctrl+Z` (undo), `Ctrl+Y` / `Ctrl+Shift+Z` (redo), `Enter` (Next -> open capture-note popover with baked PNG), and `Escape` (Adjust -> Draw mode; Draw mode closes the whole capture, per Decision `(3948)=c`, without fighting `BoardPopupComposer._onDocKeyDown`).
   - The capture note's `.pv-rc-reselect` button becomes "Back to edit" and returns to Step 2 Draw mode with region and strokes preserved (Decision `(3935)=b`); the full-window-attach note keeps today's reselect.
   - Clicking **Next** runs the surface's produce hook on the final region (Decision `(3944)`; frame cards hide the layer via `regionChromeHide` before the native capture), composites active strokes clipped to the selected rect into the exported PNG blob/data URL, and opens `openCaptureNote` with the annotated preview; closing/tearing down disposes all listeners, canvases, and stroke buffers.
   - Frame cards without a `capture.rect.v1` host keep today's release -> note flow without Step 2 (Decision `(3945)`). The full-window attach button bypasses Step 2 (Decision `(3947)`); the `IMG_BYTES` refusal runs on the baked PNG at Attach (Decision `(3937)`).
   - Shared engine/controller delivery per Decision `(3946)`; palette, width presets, and history cap per Decision `(3936)`.
   - Build on the landed `261214-feat-window-capture-instant-trigger-and-full-attach` implementation (`blocked-by`, Decision `(3938)`): keep its instant triggers, full-window attach button, and `(3877)` size refusal intact.
3. **Localization & styling (`agents-plugin-tool/internal/wsi18n/tables/*.json`, `dashboard-preview-region.css`, `dashboard-ide-shell.css`):**
   - Style the annotation toolbar and active tool states per `dashboard-style.md` (dark and light themes, viewport/edge clamping without `overflow: hidden` clipping).
   - Add all new toolbar labels/tooltips across all 11 locale tables.
4. **Verification:**
   - Frontend unit tests (`npm run --prefix agents-plugin-tool/frontend verify`): vector stroke creation/serialization, stroke-unit eraser hit-testing (click and drag), undo/redo/clear stacks, coordinate preservation across box move/resize, PNG export compositing (verifying pixels rendered onto cropped canvas at DPR scale), Step 2 Draw/Adjust mode state machine including `Escape` (`(3948)`) and note "Back to edit" (`(3935)`), full-window attach bypassing Step 2 (`(3947)`), raster-less frame skip (`(3945)`), and listener/DOM teardown.
   - Build & parity gates: `node agents-plugin-tool/frontend/build.mjs --install` (0 warnings), `python agents-plugin-tool/scripts/generate-package-assets.py --check`.
   - Go gates via `ws/exec.locked` (`go test -p 2 -parallel 4`, remote offload profile from `exec.lock_profiles` when configured with `sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]`, `sync_mode: "incremental"`, else local without `profile`): `./internal/frontendcontract`, `./internal/wsi18n`, and affected `./internal/wsdashboard` unit tests.
   - Record `### Result` and report `next: merge`.

### Result (5f9a2d25) - 2026-12-15

Landed in seven commits on `impl/develop/spree-moody-clone` (`db7247d1..5f9a2d25`, 24 files changed, +3704 / -122):

- `eeee70da` spine: added pure-TypeScript, dependency-free vector-stroke engine `agents-plugin-tool/frontend/src/lib/capture-annotation.ts` (content/image-space strokes, 6-color high-contrast palette `#FF3B30`/`#FFD60A`/`#34C759`/`#0A84FF`/`#FFFFFF`/`#000000`, 2/4/8 CSS px width presets scaled to source units, quadratic midpoint smoothing, stroke-unit eraser hit-testing with zoom/DPR tolerance and single-undo drag gestures, 100-entry bounded undo/redo/clear history, `clampToolbarPosition`, high-DPI overlay rendering, and DPR-preserving `compositeStrokesOnCanvas`), shared Step 2 controller `agents-plugin-tool/frontend/src/lib/capture-annotation-ui.ts` (`createAnnotationOverlay`, borderless tonal toolbar with `data-bpc-exempt`, Draw/Adjust state machine, `Ctrl+Z`/`Ctrl+Y`/`Ctrl+Shift+Z`/`Enter`/`Escape` routing per `(3948)=c`, full DOM/listener/history teardown), and re-exports in `agents-plugin-tool/frontend/src/preview-region-capture.ts` (Decision `(3946)`). Both new TS modules use zero `requestAnimationFrame` calls and zero `scroll` listeners.
- `2fa3333d` integration: integrated Step 2 Draw/Adjust flow into `agents-plugin-tool/frontend/src/lib/window-camera.ts` (`44px` topSafe for `.wcam-bar`, `crop()` + `openCaptureNote` deferred to Next per `(3874)=b`/`(3944)`, `CAPTURE_IMAGE_MAX_BYTES` check preserved at Attach per `(3937)`, `.pv-rc-reselect` relabeled "Back to edit" preserving region and strokes per `(3935)=b`, `selectFull()` bypassing Step 2 per `(3947)`) and `agents-plugin-tool/internal/wsdashboard/assets/preview-region.js` (via `s.mod`, `regionLiveCapture` deferred to Next under `regionChromeHide`, raster-less frame hosts skipping Step 2 per `(3945)`, runtime `capture-failed` falling back to omitted-raster note with strokes dropped), plus dark/light tonal styling in `dashboard-preview-region.css` and `dashboard-ide-shell.css` hiding `.pv-rc-grip` and resize handles in Draw mode (`(3904)=a`).
- `f2b7a6fd` fix: closed any open full-window capture note before entering Step 2 on handle resize in `window-camera.ts`.
- `c9f02291` i18n: added 20 `js.capture.annotate.*` keys across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (including `ko.json` `"편집으로 돌아가기"` for `js.capture.annotate.back`), preserving `js.camera.note.reselect`, `js.preview.capture.reselect`, and `js.preview.capture.reselect.title` for full-window attach and raster-less frame notes.
- `dc5f9b21` unit tests: added `capture-annotation.test.ts` and expanded `window-camera.test.ts` and `preview-region-capture.test.ts`.
- `bebfa07e` browser tests: updated `window_camera_browser_test.go`, `window-camera.browser.cjs`, and `preview_region_browser_test.go` for Step 2 and added `annotate`, `image_annotate`, and `frame_annotate` acceptance scenarios.
- `5f9a2d25` visual/clamp fix: clamped the Step 2 toolbar position and `max-width` against visible ancestor-clipped viewport bounds (`visibleBoundsClient` computed in `regionPlace`'s READ phase only while `annotate.isActive()` so Step 1 `coalesced_drag` keeps zero extra reads), scoped `.pv-rc-abtn:hover` to `:not([aria-pressed='true'])` with active hover tint so pressed button state remains readable, and aligned `flow` and `frame_electron` browser tests with Step 2.

Decisions:

- Toolbar clamping accepts an optional ancestor-clipped `visibleBoundsClient` rect computed only while Step 2 is active, fixing clipping inside `overflow: hidden/clip` preview containers without adding any layout reads during Step 1 drag.
- `js.camera.note.reselect`, `js.preview.capture.reselect`, and `js.preview.capture.reselect.title` remain intact alongside the new `js.capture.annotate.back` key so full-window attach (`(3947)`) and raster-less frame notes (`(3945)`) retain their original reselect semantics and labels.

Verification (integrated at `5f9a2d25`):

- `node agents-plugin-tool/frontend/build.mjs --install`: built 76 bundles, 0 warnings.
- `npm run --prefix agents-plugin-tool/frontend verify`: `tsc` (`tsconfig.json` + `tsconfig.test.json`), 3904 pass / 0 fail / 3 pre-existing skipped, `TestFrontendSourceContract` pass.
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: exit 0 (no drift).
- `ws/exec.locked` (`exec_handball-art-retreat`, local — `exec.lock_profiles` empty):
  - `go test -p 2 -parallel 4 -count=1 ./internal/wsi18n/... ./internal/frontendcontract/...`: pass (`wsi18n` 11.71s, `frontendcontract` 6.49s).
  - `go test -count=1 -short -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`: pass (4.53s).
  - `GOOS=windows go vet ./...`: pass (exit 0).
  - `go test -p 2 -parallel 4 -count=1 -run 'TestPreviewRegion|TestWindowCamera|TestCaptureSerialization|TestShellCamera' ./internal/wsdashboard`: pass (1.61s).
  - `go test -tags browser -c -o /dev/null ./internal/wsdashboard`: pass (exit 0).
- Chromium Playwright acceptance (`NODE_PATH=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules`): all 15 `TestWindowCameraBrowser` scenarios (14 passed at `bebfa07e`, updated `flow` + `annotate` verified pass at `5f9a2d25`) and all 32 `TestPreviewRegionBrowser` scenarios (30 passed at `bebfa07e`, updated `frame_electron` + `frame_clip` + `coalesced_drag` + `image_annotate` + `frame_annotate` verified pass at `5f9a2d25`).
- Dark & light Chromium visual inspection (window capture draw/adjust/edge-clamped/note + preview region draw/adjust/note): verified borderless tonal toolbar contrast, active hover tint, edge clamping, baked PNG note thumbnails, and `ko` `"편집으로 돌아가기"` label.

Review (lite):

- `code-review-lite` (`id:tavernstoogesiltscoring`): clean — zero Critical, Important, or Minor findings across all 24 changed files and callers.
- `code-review-performance:medium` (`id:gritrenewedbonelessconjure`): clean with 4 Minor observations noted only (no Critical/Important): synchronous full-overlay redraw on raw `pointermove >= 0.5px`; `annotate.enter('draw')` called immediately before `regionRender(s)` on discrete transitions in `preview-region.js`; `blurToolbarIfFocused()` immediately before `opts.readLayout()` on `pointerdown`; and double `createImageBitmap` decode on one-shot annotated frame export (both bitmaps closed cleanly).


## Resolution (2026-12-15)

Shared pure-TS vector-stroke annotation engine and Step 2 Draw/Adjust capture flow landed across window capture and preview-card capture with 11-locale i18n, unit and Chromium Playwright coverage, and clean lite/performance reviews (eeee70da..5f9a2d25).
