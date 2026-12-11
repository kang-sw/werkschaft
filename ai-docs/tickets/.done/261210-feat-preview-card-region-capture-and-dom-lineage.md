---
title: "프리뷰 카드 카메라 영역 캡처 · 노트 멘션 · HTML DOM 계보 첨부"
related:
  261210-feat-file-preview-card-editing-and-save: 'shares WSA/preview.js header actions() / createPane toolbar and 360px zero-wrap @container budget; editing keeps kind:"frame" non-editable ((3256))'
  261110-feat-ws-dashboard-file-preview: "origin of file preview cards (preview.js)"
  261117-feat-ws-dashboard-wide-explorer-preview-pane: "origin of explorer split preview pane (createPane)"
  261203-feat-pinned-gallery-inline-split-file-preview: "pinned/global gallery preview card hosting"
  261209-refactor-go-test-throughput-browser-and-git-split: coordination (opt-in build tag for *_browser_test.go)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 46d59e0934f659ad
sage-review-completeness-reviewed: 46d59e0934f659ad
completed: 2026-12-11
---

# Preview Card Region Capture, Floating Note Mention, and HTML DOM Lineage

## Background

- Users inspecting HTML/SVG mockups or images inside Werkschaft file preview cards (`internal/wsdashboard/assets/preview.js` across session explorer, session gallery, and global gallery) currently have no direct way to select a specific sub-region, annotate it, and mention it into the chat composer with both a cropped screenshot and exact file/DOM context.
- Sandboxed HTML/SVG preview frames (`sandbox="allow-scripts"`, no `allow-same-origin`, `fs_capability.go`) cannot be canvas-captured from the parent document, so desktop live pixel capture requires Electron's `webContents.capturePage(rect)` IPC (`desktop/electron/capture.cjs`, which already parses optional `rect` in main process but lacks preload pass-through and a declared capability feature), while DOM lineage must be collected inside the sandboxed frame via the existing CSP-legal injected bridge + `postMessage` pattern (`fs_capability.go:376,526-545`).
- Approved visual/interaction reference: `ai-docs/assets/mockups/261210/preview-region-capture/index.html` (committed `195d62a4ab`, approved under `(3312)=ok` with the inline chat-flow badge requirement below).

## Decisions

- **`(3303)` Independent deliverable & approved mockup reference**:
  - Deliver region capture & DOM lineage as an independent feature ticket separate from long-press file tracking.
  - Visual/interaction reference: `ai-docs/assets/mockups/261210/preview-region-capture/index.html` (commit `195d62a4ab`): camera toggle button in the preview card top-right header action bar -> crosshair drag overlay -> resizable/movable dashed bounding box with 8 edge/corner handles + drag interior -> floating note popover anchored beneath the selection -> attach to chat composer.
- **`(3304)` Electron live pixel capture vs non-Electron browser fallback (T0 transparent)**:
  - **Image cards (`kind: "image"`)**: same-origin daemon URL (`preview.js:386-391`) — crop directly via client-side `<canvas>` (`drawImage` + `toBlob("image/png")`) in **both** Electron and regular browsers, using intrinsic-pixel intersection scaling (zero out-of-bounds failures).
  - **HTML/SVG frame cards (`kind: "frame"`) in Electron**: extend `desktop/electron/preload.cjs:204-210` (`wsDaemonNativeCapture.capture(opts)`) to forward optional `{rect: {x, y, width, height}}` to existing `ws:capture` (`desktop/electron/capture.cjs:22-38,51-73`, `webContents.capturePage(request.rect)`), and declare `'capture.rect.v1'` in `BASE_FEATURES` (`desktop/electron/main-policy.cjs:13-16`). Renderer checks `window.WsDesktopCaps.has('capture.rect.v1')` (`dashboard-desktop-caps.js`) and sends the selection as page CSS px; the main process converts it to view coordinates for shell zoom (`(3340)`), and the renderer derives only the DPR scale from the returned PNG size vs the requested rect when cropping/displaying.
  - **HTML/SVG frame cards in non-Electron browsers (or older Electron shells without `'capture.rect.v1'`)**: gracefully fall back to attaching **DOM lineage + absolute file path + selection rect + user note only** (omit raster screenshot; show clear browser-fallback notice badge in the popover and serialized payload).
  - **Rejected:** `(3304)` alternatives requiring `allow-same-origin` on sandboxed preview frames or bundled `html2canvas` DOM-to-canvas approximations — rejected to preserve the opaque-origin security boundary (`fs_capability.go:21-113`) and pixel fidelity.
- **`(3305)` v1 target card surface**:
  - Apply v1 to **file preview cards (`internal/wsdashboard/assets/preview.js`)** for `kind: "image"` and `kind: "frame"` (HTML/SVG) across session explorer split panes (`createPane` in `files-dom.js` / `dashboard-board-mount.js`), session gallery cards, and global gallery cards (`cards-gallery-global.js`).
  - Defer whiteboard mockup panels (`wswhiteboard` frames) to a follow-up ticket.
- **`(3312)` Shared floating note popover & inline chat-flow mention badge**:
  - Reuse Werkschaft's existing shared floating note popover (`BoardPopupComposer.shared(...)` from `internal/wswhiteboard/assets/board-popup-composer.js` + `page-bpc.css`, already bundled into dashboard via `answers.js` and `pageStyleFiles`) with a dedicated capture-note kind (showing path/rect chips, crop thumbnail or browser-fallback badge, live HTML/SVG DOM lineage preview, recessed textarea, `Esc` cancel, `Cmd/Ctrl+Enter` attach).
  - **Inline chat composer flow integration (mandatory owner directive from `(3312)`)**: Do NOT render region-capture mentions only in a disconnected standalone attachment drawer above the input. Integrate them as **inline `wsc-capsule` mention badges** inside the `WsCapsules` contenteditable chat editor (`internal/wsdashboard/assets/capsules.js:367,765,822`, wired in `dashboard-composer.js:8`), mixing inline with user text and sibling mention badges (`@file`, `{{p1}}`, `[ticket:stem]`, `pick`, `console`).
  - Expose a clean `window.WsComposer` entry point (e.g., `addPreviewRegionCapture(...)`) that: (1) when a PNG capture `File`/`Blob` is present, routes it through the existing `addFiles` `[Image #N]` thumbnail/upload pipeline (capsule-owned image, no separate visible marker; see `(3342)`) (`dashboard-composer-images.js:209-241`, `dashboard-composer-delivery.js:588-610`), and (2) inserts an inline capture mention capsule referencing the file path, rect, linked `[Image #N]` (or omitted-raster fallback), DOM lineage summary, and note, serializing deterministically in `inlineSend()` (`dashboard-composer-delivery.js:11-44`).
- **DOM lineage bridge for sandboxed frames**:
  - Extend the existing CSP-legal capability iframe injection pattern (`internal/wsdashboard/fs_capability.go:376,526-545,580-587`, currently `previewZoomBridgeScript` for `.html`/`.htm`) to handle parent-to-iframe `postMessage` DOM-lineage queries for a given iframe-relative rect (validating `e.source === item.frame.contentWindow` against `previewFrames`, matching `preview.js:337-358`), computing semantic selector chain (`tag#id.class` ancestry + primary target element + compact text excerpt) inside the sandbox without `allow-same-origin`.
  - Extend injection safely to `.svg` capability frames (e.g., SVG `<script>` splice or graceful SVG element-chain fallback when XML-safe) so `framedFile` (`.html/.htm/.svg`, `fs_routes.go:169-173`) is consistently covered.
- **Compatibility Tier (T0 transparent)**:
  - `desktop/electron/capture.cjs:22-38` already accepts `{}` and `{rect}`; no caller sends `rect` today (`preload.cjs:206` always sends `{}`), so defining `rect` as page CSS px scaled by the main process (`(3340)`) changes no existing behaviour. Forwarding optional `rect` in `preload.cjs` and declaring `'capture.rect.v1'` in `BASE_FEATURES` (`main-policy.cjs:13-16`) preserves legacy `capture()` calls verbatim (`release-compatibility.md:76-79`). Older desktop shells simply omit `'capture.rect.v1'`, so newer daemons fall back cleanly to browser DOM-lineage-only mode for frames. No `/mcp` hello or wire protocol change.
- **`(3336)` DOM-lineage request correlation and stale-response handling**:
  - Request (parent -> frame): `item.frame.contentWindow.postMessage({wsPreviewLineage: {id, rect: {x, y, width, height}}}, "*")`, where `id` is a page-monotonic integer and `rect` is in the frame's own client CSS px (the card's preview zoom transform reversed). Response (frame -> parent): `{wsPreviewLineage: {id, ok, chain, target, text}}`.
  - The parent accepts a response only when `e.source === item.frame.contentWindow` for the card's registered `previewFrames` entry (same check as the existing `wsPreviewZoom` listener) AND `id` equals that card's single pending request id. A newer selection, card close, frame reload, or camera-mode exit supersedes the pending id; superseded responses are dropped.
  - No response within a bounded UI deadline (or `ok: false`) -> the capture still attaches path + rect + note (+ raster when available) with lineage marked unavailable.
  - Technical over source-only matching - without the id, a late reply from a previous selection on the same frame would attach the wrong lineage.
- **`(3337)` DOM-lineage payload bounds (untrusted sandbox content)**:
  - Frame side: target = the element at the rect centre (`document.elementFromPoint`), chain = its ancestors to `html`, at most 12 segments, each segment `tag#id.class` with at most 3 classes and 120 chars; `text` = whitespace-collapsed excerpt of the target, at most 200 chars.
  - Parent side re-validates types and re-applies the same caps before display or serialization, dropping any non-conforming field; it never trusts frame-side truncation. The serialized rect is clamped to the card content bounds (intrinsic image px for `kind: "image"`, frame CSS px for `kind: "frame"`).
  - Technical over unbounded lineage - the frame is author-controlled HTML and the payload lands in the persisted composer draft and the outgoing message.
- **`(3338)` Capture capsule kind, attachment removal lifecycle, and serialization**:
  - Register a new `capture` kind in `WsCapsules` `kinds` (`capsules.js:5`) inserted through the generic insert path; its payload holds only bounded metadata (absolute path, card kind, rect, linked image number or `null`, sanitized lineage, note), never the image bytes.
  - Removing the capture capsule (Backspace/Delete, cut, or its remove affordance) also drops its linked image through the existing image removal path (`dropImg` + `deleteMarkers(n)`). Removing the linked image (its thumbnail remove control) keeps the capsule and downgrades it to the omitted-raster state; path, rect, lineage, and note remain.
  - `inlineSend()` replaces each capture capsule anchor with a fixed-order block: header line (path, card kind, rect with unit, `[Image #N]` or the raster-omitted notice), then `DOM:` lineage line (or lineage-unavailable), then `Note:` line when non-empty. Same input -> byte-identical output.
  - Technical over removing the capsule when its image is removed - lineage, path, and note stay useful without pixels, matching the browser-fallback shape from `(3304)`.
- **`(3339)` TypeScript module for pure region-capture logic; classic composer serializer**:
  - `agents-plugin-tool/frontend/src/preview-region-capture.ts` (+ `.test.ts`) holds selection-rect normalize/clamp, intrinsic-pixel intersection, capture-scale derivation (returned PNG size vs requested rect), and lineage-response sanitization (`(3337)`). `preview.js` lazy-imports the generated `.mjs` when camera mode first opens, the pattern classic scripts already use (`dashboard-composer-pickers.js:181`, `dashboard-companion-state-machine.js:239`).
  - The capsule block serializer (`(3338)`) stays in classic `dashboard-composer-delivery.js` next to `selectionBlock`. `inlineSend()` is synchronous and capture capsules restore from drafts after a reload, before any preview card has loaded the module.
  - The frame-side lineage responder stays an injected script string in `fs_capability.go`, like `previewZoomBridgeScript`.
  - **Rejected:** all region-capture logic in classic `preview.js` - `ai-docs/manuals/frontend-typescript.md` requires new pure frontend logic in TypeScript; the serializer inside the async TS module - synchronous `inlineSend()` and draft-restored capsules would depend on an async import.
- **`(3340)` `capture.rect.v1` rect is page CSS px; the main process applies shell zoom**:
  - The desktop shell sets a user-adjustable zoom on dashboard webContents (`main.cjs` `applyZoom` -> `setZoomFactor(zoom.current())`), and `capturePage(rect)` reads `rect` in view (DIP) coordinates, while the renderer measures the selection with `getBoundingClientRect` in CSS px. `capture.cjs` multiplies a supplied rect by `webContents.getZoomFactor()` (rounded outward to whole DIP) before `capturePage`; `capture.test.cjs` covers zoom 1 and a non-1 zoom.
  - Technical over renderer-side conversion - the renderer cannot reliably separate shell zoom from screen DPR (`devicePixelRatio` folds both), and deriving scale from the returned PNG fixes only output density, not the capture origin.
- **`(3341)` Live-capture hygiene for `kind: "frame"`**:
  - Intersect the selection with the visible card body and the window viewport before capturing (a scrolled card or gallery must not capture neighbouring UI); an empty intersection disables attach.
  - Hide the overlay chrome (dashed box, handles, dimming) and keep the note popover outside the rect, wait for a painted frame (`requestAnimationFrame` twice), capture, then restore the chrome.
  - Capture when a selection drag/resize/move ends (that capture fills the popover thumbnail); a later resize/move recaptures and supersedes the earlier raster; attach uses the latest raster.
  - Captures are serialized per card: while one is in flight, a newer request waits and then captures the latest rect; a shell `{ok: false, error: 'busy'}` (`capture.cjs` single-flight is window-wide, so the holder may be another capture) is retried with backoff, bounded by the same UI deadline as `(3336)`, and abandoned when camera mode exits or the selection is replaced; after the deadline the capture falls back to the omitted-raster state.
  - Technical over capturing at attach time only - the popover thumbnail from `(3303)`/`(3312)` needs the raster before attach.
- **`(3342)` Capture image is owned by the capsule, not by a visible marker**:
  - `addPreviewRegionCapture` adds the PNG through `addFiles` with a capsule-owned target (no `[Image #N]` text inserted into the composer), the same way a selection mention carries `images` in its payload (`dashboard-composer-selections.js:381,389`). `allNums()` (`dashboard-composer-images.js:51-59`) also counts the linked image numbers of capture capsules, so `syncMarkers` keeps the image while its capsule exists, and draft restore re-links it.
  - The `(3338)` send block names `[Image #N]` exactly once.
  - Removing the linked image (thumbnail remove -> `unattach` -> `deleteMarkers(n)`) also sets every capture capsule's linked image number `n` to `null` (via `deleteMarkers` or a capture-specific hook next to the `bselections`/`mpend` cleanup), so the next `syncMarkers()` does not restore it from `imgTrash` and the `(3338)` omitted-raster downgrade sticks.
  - Technical over inserting a visible marker next to the capsule - the image would be named twice on send, and two inline items would represent one capture.
- **`(3343)` Capture-note content in the shared popover**:
  - Add an additive, target-level content slot to `BoardPopupComposer` (`internal/wswhiteboard/assets/board-popup-composer.js` + `page-bpc.css`): a `capture-note` target may supply a content node (path/rect chips, thumbnail or fallback badge, lineage preview) rendered between header and editor; targets that omit it render exactly as today (whiteboard behaviour unchanged).
  - The capture note is plain text: the `capture-note` branch of the composer's `attachEditor` hook (`dashboard-composer-selections.js:155-172`) disables capsule/mention insertion and image paste (no `imagePaste`, no paste -> `addFiles` listener), so nothing is flattened when it is stored in the `(3338)` payload and no orphan `[Image #N]` marker enters the note.
  - Technical over a separate dashboard-only popover - `(3312)` requires reusing the shared popover.
- **`(3344)` No composer target**:
  - Hide the camera action when `window.WsComposer.addPreviewRegionCapture` is not a function, and disable it with a tooltip (`wsT`) while no session is active (global gallery cards stay live across session swaps, `preview.js` `sessionActive`); an open capture whose session goes away is cancelled with a notice instead of being lost silently.
  - Technical over letting attach fail at send time - the capture would be silently dropped.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Manual specifics: release-compatibility T0 transparent (see Compatibility Tier); dashboard-style `--z-popovers: 60`, 10px popover radius, `6-7px` `.ibtn`, `999px` capsules, borderless Material tonal surfaces; frontend-typescript: existing classic `.js` assets are not migrated, new independent modules and new pure frontend logic use TypeScript under `agents-plugin-tool/frontend/src/`; live-ui-workflow FE live-source loop for UI work.
- **Security invariant**: NEVER add `allow-same-origin` or relax `connect-src 'none'` on capability preview iframes (`fs_capability.go:313-321`).
- **Header coexistence**: Keep preview card header single-row / zero-wrap at 360px alongside `261210-feat-file-preview-card-editing-and-save`'s Eye/save controls (`preview.js:94-101`, `createPane`). That ticket is in `ready/` and unimplemented; it is not a prerequisite, and whichever ticket lands second fits its controls into the other's header.
- **Browser-test build tag:** `261209-refactor-go-test-throughput-browser-and-git-split` (ready) puts `*_browser_test.go` behind an opt-in build tag. Whichever ticket lands second tags this ticket's new Playwright tests accordingly and runs them on `w5090` with that tag.
- **Shared popover**: `board-popup-composer.js` and `page-bpc.css` also serve the whiteboard; changes there are additive (`(3343)`) and leave existing targets' behaviour unchanged.
- **i18n**: All user-facing UI strings use `wsT("js....")` and stay synchronized across all 11 locale tables (`internal/wsi18n/tables/*.json`, verified by `wsi18n/keys_test.go`).
- **Preload channel list**: Keep `desktop/electron/preload.cjs` channel/expose lists synchronized with `desktop/test/preload.test.cjs`.

## Prior Decisions

- 195d62a4a (2026-12-10, commit): "Root cause of false out-of-bounds message: .pv-sand (display: flex) and .pv-img (display: grid) lacked [hidden] { display: none !important; }" — bearing: supports
- 73a6efc21 (2026-12-10, commit): "Follows settled decisions (3303)=a, (3304)=a, (3305)=a: omits raster capture in browser HTML fallback with inline notice while retaining DOM lineage, absolute path, and note." — bearing: supports
- f1fdc794b (2026-12-10, commit): "Keep restoration event-driven and bounded instead of declaring success after two animation frames; suppress clamped progress while a target is pending." — bearing: constrains
- ac0747038 (2026-12-06, commit): "T0 additive bridge fields preserve the existing wsPreviewZoom direction and reset payloads; omitted deltas retain ladder behavior." — bearing: constrains
- 0e6d96db9 (2026-11-27, commit): "Matched postMessage senders against target iframe.contentWindow so cross-card zoom wheel and Ctrl/Cmd+0 reset events apply only to the originating HTML iframe." — bearing: constrains
- 261110-feat-ws-dashboard-file-preview (2026-11-11, Result): "Unpinning a preview card makes it the slot and closes the other unpinned preview card." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/electron/preload.cjs, main-policy.cjs; internal/wsdashboard/fs_capability.go and assets/preview.js; composer and locale tables |
| scope.surface | cross-module | Electron preload/main capabilities, sandbox bridge, preview and composer integration |
| scope.new_public_symbol | yes | window.WsComposer.addPreviewRegionCapture; capture.rect.v1 |
| scope.new_type_contract | yes | Optional capture rect, DOM-lineage request/response, capture capsule serialization |
| scope.test_surface | existing | agents-plugin-tool/desktop/test/preload.test.cjs, capture.test.cjs; internal/wsdashboard/fs_capability_test.go; internal/wsi18n/keys_test.go; browser test filenames unspecified |
| complexity.reuse_points | confirmed | createCapturer/parseCaptureRequest; previewFrames source validation; BoardPopupComposer.shared; addFiles; inlineSend; WsCapsules |
| complexity.side_effect_risk | high | Changes shared popup ownership, inline attachment lifecycle and sandbox message handling |
| risk.correctness | high | Selection coordinates cross zoom, DPR, clipping and iframe coordinate spaces |
| risk.fit | moderate | Approved overlay must fit shared header and inline composer with sibling editing work pending |
| risk.test | high | Requires Electron capture, opaque iframe, SVG injection, browser fallback and composer lifecycle coverage |
| risk.security_or_contract | high | Untrusted sandbox messages and XML injection must preserve capability CSP and source validation |

## Phases

### Phase 1: Electron Rect Capture IPC, Capability DOM-Lineage Bridge, Preview Region Overlay, and Inline Composer Mention Integration

1. **Electron shell (`desktop/electron/`)**: add optional `rect` pass-through in `preload.cjs:204-210`, scale a supplied rect by `webContents.getZoomFactor()` in `capture.cjs` (`(3340)`), add `'capture.rect.v1'` to `BASE_FEATURES` (`main-policy.cjs:13-16`), update `desktop/test/preload.test.cjs` and `desktop/test/capture.test.cjs`.
2. **Capability iframe DOM-lineage bridge (`internal/wsdashboard/fs_capability.go`)**: add DOM-lineage `postMessage` responder alongside `previewZoomBridgeScript` (HTML/HTM + safe SVG support) implementing the `(3336)` id-echo contract and `(3337)` frame-side caps, with unit tests verifying CSP unchanged and the lineage response contract. The SVG responder is an SVG-namespace `<script>` with its body in a CDATA section (the existing bridge contains bare `&&`, which is not well-formed XML); tests assert an injected SVG still parses as XML and an SVG where injection is not safe is served unmodified (lineage then resolves to unavailable per `(3336)`).
3. **Preview card region capture overlay & shared popover (`internal/wsdashboard/assets/preview.js` + CSS + i18n)**: camera button on `image` and `frame` cards (session explorer, session gallery, global gallery), crosshair drag + 8+1 handle resize/move box, image `<canvas>` cropper, Electron `capturePage(rect)` vs browser fallback with `(3341)` capture hygiene, `BoardPopupComposer.shared(...)` note popover with the `(3343)` additive content slot (`internal/wswhiteboard/assets/board-popup-composer.js` + `page-bpc.css`), `(3344)` camera-action availability, 11-locale i18n keys. Pure geometry/scale/lineage-sanitization logic lives in `agents-plugin-tool/frontend/src/preview-region-capture.ts` (+ `.test.ts`), lazy-imported as the generated `.mjs` by `preview.js` on first camera-mode open (`(3339)`).
4. **Inline chat composer integration (`internal/wsdashboard/assets/capsules.js`, `dashboard-composer*.js|css`)**: `window.WsComposer.addPreviewRegionCapture(...)` routing optional image `File` through `addFiles` as a capsule-owned image counted by `allNums()` (`(3342)`) and inserting an inline `capture`-kind `wsc-capsule` mention badge (`(3338)`) into `div.wsc-editor` with click-to-edit note, the `(3338)` capsule/image removal lifecycle, and the `(3338)` deterministic `inlineSend()` block.

### Result (3672c2e9dd) - 2026-12-11

Landed on `impl/develop/thud-pound-carat` (`b30bfca530..3672c2e9dd`). The leaves shared one contract (spine S1–S6: rect units/scaling, lineage request/response, TS exports, composer API, capsule payload and send block, i18n/bundle placement).

- **Electron shell** (`052ad45aa3`): `capture.cjs` `captureRect` scales a supplied integer page-CSS-px rect by `getZoomFactor()` with outward floor/ceil rounding (`(3340)`). The `{}` full-page path is unchanged. Preload forwards `{rect:{x,y,width,height}}` only for a plain-object rect. `capture.rect.v1` is added to `BASE_FEATURES`. Preload, capture, and main tests were updated.
- **Capability DOM-lineage bridge** (`28c16916a7`): `fs_capability.go` adds the `(3336)` id-echo responder with the `(3337)` frame-side caps. HTML gets it before `</body>`. SVG gets an SVG-namespace `<script>` with a CDATA body, after `encoding/xml` validation; an unsafe SVG is served unmodified. CSP and sandbox are unchanged: no `allow-same-origin`, and `connect-src 'none'` stays. `fs_capability_lineage_test.go` covers the contract, the CSP, and XML well-formedness.
- **Pure geometry module** (`41469c5875`, `5ec81ba1b2`): `frontend/src/preview-region-capture.ts` (+ `.test.ts`) provides rect clamp/adjust, outward rounding, intrinsic crop, capture scale, frame translation, and `(3337)` lineage sanitization. `5ec81ba1b2` re-applies the 3-class/120-char segment cap parent-side. The hashed `.mjs` is served through `preview_region_asset.go` and exposed as `data-preview-region-module` on the session and index pages (`(3339)` lazy import).
- **Inline composer** (`e69f5ea7c1`): `WsComposer.addPreviewRegionCapture` and `WsComposer.openCaptureNote`, plus the `capture`-kind `wsc-capsule`. Its image is capsule-owned: counted by `allNums()`, with no `[Image #N]` marker text (`(3342)`). Removing the capsule drops its image, and removing the image downgrades the capsule to `image-removed`. The deterministic S5 `inlineSend()` block is implemented (`(3338)`). `BoardPopupComposer` gains the additive `target.content` slot (`.bpc-content`) and the plain-text `capture-note` kind, which refuses image paste (`(3343)`). All 11 locale tables are updated.
- **Preview overlay** (`4a9d6a39c4`, `1f63f0ba66`): `assets/preview-region.js` and `dashboard-preview-region.css` are new bundle parts.
  - Camera action on image and frame cards, hidden or disabled without a composer target (`(3344)`).
  - Crosshair draw plus 8 handles and move.
  - Image cards crop intrinsic pixels to PNG.
  - Frame cards use Electron `capturePage(rect)` when the host has `capture.rect.v1`, otherwise the browser fallback badge.
  - Frame lineage is correlated by pending id and capped.
  - Native capture is serialized under a 2000 ms deadline with busy retry and cancellation, chrome is hidden during capture, and the latest-rect raster wins (`(3341)`).
- **Review fixes** (`3672c2e9dd`): pointermove rendering is coalesced to one animation frame, with a read-then-write geometry snapshot. Capture clipping now walks every ancestor up to the document root, per axis, and across embedding frames. A cleared capture note stays cleared on reselect. The `.bpc-pop dashboard,whiteboard` CSS overlap is allowlisted with its rationale.

Verification:
- `cd agents-plugin-tool/desktop && npm test`: 667 tests, 664 pass, 0 fail, 3 skipped, at `052ad45aa3`. The desktop files are unchanged since then.
- `cd agents-plugin-tool/frontend && npm run verify`: 2968 tests, 2965 pass, 0 fail, 3 skipped. `npm run build` built 55 bundles. `frontend/src` is unchanged since then.
- At `3672c2e9dd`, with `WS_*`/`WERKSCHAFT_*` stripped (`env -i`):
  - `go vet ./internal/wsdashboard` (default and `-tags browser`): clean.
  - `go test -count=1 ./internal/wsdashboard`: ok (682.8s).
  - `go test -race -count=1 ./internal/wsdashboard -run 'Capability|Lineage|PreviewRegion|Asset|SessionPage|Page'`: ok (161.9s).
- At `1f63f0ba66`: `wswhiteboard` ok (299.8s) and `wsi18n` ok (6.8s). Neither package changed afterward.
- Browser tests (`-tags browser`, Playwright 1.65.2), selector `PreviewRegion|ComposerCapture|BoardPopupComposer|PreviewEdit`: 22/22 region scenarios and 25/25 preview-edit scenarios pass, as do composer-capture and the live and standalone popup tests. Region coverage includes:
  - image crop and HTML/SVG lineage
  - stale or oversized replies dropped
  - browser fallback badge and hidden chrome
  - a rapid second adjustment winning
  - ancestor clipping
  - camera availability
  - capsule and image removal lifecycle
  - byte-identical serialization
  - draft restore
  - image paste refused in the note
  - the existing whiteboard popover targets unchanged
- Visual comparison: `/tmp/preview-region-leaf6/region-draw.png` and `/tmp/preview-region-leaf6/region-crop-note.png` vs `ai-docs/assets/mockups/261210/preview-region-capture/index.html`: match, except for two wording differences recorded below.

Decisions:
- Image cards emit no `DOM:` line (spine S5).
- Global-gallery HTML cards render as source, because `classifyFSPreview` needs a session root, so they get no camera.
- The rect chip reads `x, y · W×H unit`.
- `TestSessionPageFollowsTheLanguageChoice` was repaired. Its "no `lang`" assertion went stale when base `df0c1c4138` intentionally added `lang`; it now asserts the locale matches `lang`.
- The four pre-existing `Files*` browser harness failures (stubs missing `cards.icon`) are left alone. They are fixed on `develop` (`14404359c2`, `cfe594055d`).

Minor visual drift, left open:
- The note popover title is the file name; the mockup says "캡처 메모" ("capture note").
- The Korean capsule badge reads "캡처" ("capture"); the mockup says "영역 멘션" ("region mention").

## Verification

- Side-by-side visual & interaction comparison of the implemented overlay, floating `.bpc-pop` note popover, and capture flow against the approved mockup `ai-docs/assets/mockups/261210/preview-region-capture/index.html` (plus verifying the `(3312)` production delta: inline `wsc-capsule` mention badge mixed inside the chat editor flow).
- `cd agents-plugin-tool/desktop && npm test` (preload, capture, native-bridges, main tests), with `capture.test.cjs` asserting the `(3340)` zoom scaling of a supplied rect and the unchanged `{}` full-page path.
- `cd agents-plugin-tool/frontend && npm run verify` (`preview-region-capture.test.ts` covering rect clamp, intrinsic-pixel intersection, capture-scale derivation, and `(3337)` lineage sanitization).
- `w5090` Go tests & `-race`: `internal/wsdashboard` (capability injection, CSP, asset/i18n integrity, browser tests covering image canvas crop, HTML iframe DOM lineage bridge, browser fallback badge, stale/superseded lineage responses dropped per `(3336)`, oversized lineage payloads capped per `(3337)`, capture-capsule removal dropping its image and image removal downgrading the capsule per `(3338)`, byte-identical inline `wsc-capsule` serialization naming `[Image #N]` once, the capsule-owned image surviving marker sync and draft restore and a removed linked image staying removed per `(3342)`, a rapid second adjustment yielding the latest-rect raster per `(3341)`, image paste refused in the capture note per `(3343)`, overlay chrome absent from the frame capture per `(3341)`, the camera action hidden/disabled without a composer target per `(3344)`, and existing whiteboard popover targets unchanged per `(3343)`) and `internal/wsi18n` (`keys_test.go`).


## Resolution (2026-12-11)

Phase 1 landed: Electron rect capture, capability DOM-lineage bridge, preview region overlay, inline composer capture capsule; lite review findings fixed.
