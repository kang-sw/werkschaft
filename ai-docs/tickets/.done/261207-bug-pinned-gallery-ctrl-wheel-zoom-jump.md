---
title: 고정 페이지 Ctrl+마우스 휠 줌 널뛰기(82%→200%) 회귀 수정
related:
  261207-refactor-pinned-gallery-cursor-and-session-switch-state: coordination (Phase 2 touches preview.js zoom persistence/SWR cache, not wheelZoomValue/wheelPreviewZoomVal)
completed: 2026-12-07
---

# Pinned Gallery Ctrl+Mouse-Wheel Zoom Jump Regression (82% to 200%)

## Background

Commit `ac0747038` (merged via `b333ff72f`) introduced continuous exponential trackpad zoom `base * Math.exp(-dy * 0.008)` in `agents-plugin-tool/internal/wsdashboard/assets/cards-zoom.js` (`wheelZoomValue`, L38-44) and `agents-plugin-tool/internal/wsdashboard/assets/preview.js` (`wheelPreviewZoomVal`, L238-245) without separating discrete mouse-wheel notches from continuous trackpad pinch events.

On Windows (Electron/Chromium), a single Ctrl+mouse wheel notch emits `deltaY = -120` with `deltaMode = 0`. Evaluating `0.82 * Math.exp(120 * 0.008) = 2.1416` clamps immediately to `MAX_ZOOM = 2.0` (`200%`) in one notch (`deltaY = -100` jumps `0.82 -> 182%`; `deltaMode = 1, deltaY = -3` scales to `-48px` and jumps `0.82 -> 120%`). Sandboxed HTML/mockup iframes also forward `deltaY` and `deltaMode` through `previewZoomBridgeScript` (`agents-plugin-tool/internal/wsdashboard/fs_capability.go:376`) into `cards-zoom.js:onMockupZoomMessage` and `preview.js:ensureZoomMsgListener`.

## Decisions

Settled Decision `(2865)=a` (2026-12-07):

- **Separate discrete mouse-wheel notches from continuous trackpad pinch** using the repository convention in `agents-plugin-tool/internal/wsdashboard/assets/gallery.js:29` (`RAIL_WHEEL_MOUSE_PX = 48`):
  - **Discrete mouse wheel** (`deltaMode !== 0 || Math.abs(deltaY) >= 48`): step one notch along `ZOOM_STEPS` (`[0.25, 0.33, 0.5, 0.67, 0.75, 0.9, 1, 1.25, 1.5, 2]`) via `stepZoomValue(base, dy < 0 ? 1 : -1)`, matching toolbar `-/+` and `Ctrl+0` (e.g., `0.82 -> 0.90 -> 1.00 -> 1.25`).
  - **Continuous trackpad pinch** (`deltaMode === 0 && Math.abs(deltaY) < 48`): preserve `base * Math.exp(-dy * 0.008)` clamped to `[MIN_ZOOM, MAX_ZOOM]` and fractional accumulation verbatim.
- **Raw accumulator hygiene:** update `wheelRawByKey` in `cards-zoom.js` (`wheelMockupZoom`) and `_previewZoomRaw` in `preview.js` (`_previewZoomWheel` / `setFrameZoom`) cleanly to the stepped value on discrete mouse-wheel notches so interleaved trackpad pinch and mouse wheel never snap back to a stale fractional value.
- **Single source of truth & `preview.js` 40 KiB guard:** export the wheel zoom helper from `cards-zoom.js` via `cards-mount.js` (e.g., `WsCards.wheelZoom`) and have `preview.js` delegate `wheelPreviewZoomVal` to `cards.wheelZoom` when present (with a compact standalone fallback if `WsCards.wheelZoom` is absent), so `preview.js` (currently 37,522 bytes, under the 40,960-byte guard) shrinks slightly instead of growing.
- **Compatibility tier:** `T0` transparent — client-side UI wheel math only; zero MCP, store, or wire changes.
- **Rejected alternative:** lowering the exponential multiplier globally would make trackpad pinch sluggish while still producing arbitrary non-ladder jumps on mouse wheels instead of matching the `ZOOM_STEPS` toolbar ladder.

## Constraints

Implementation Conventions matching `agents-plugin-tool/` paths in `AGENTS.md`:

| paths | manual |
|---|---|
| `agents-plugin-wsflow/`, `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
| `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |
| `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/dashboard-style.md` |

- **40 KiB asset size guard:** `agents-plugin-tool/internal/wsdashboard/assets/preview.js` must remain strictly under `40960` bytes (currently `37522` bytes) with LF line endings.
- **Out of scope:** `dashboard-ticketmap-geom.js`, `wswhiteboard/assets/viewer.js`, and non-frame preview kinds (image, video, audio, pdf, markdown, diff, text).
- **Coordination:** `261207-refactor-pinned-gallery-cursor-and-session-switch-state` (Phase 2 touches `preview.js` zoom persistence / SWR cache, not `wheelZoomValue` / `wheelPreviewZoomVal`).

## Phases

### Phase 1: Separate discrete mouse-wheel notches from continuous trackpad pinch

1. **`agents-plugin-tool/internal/wsdashboard/assets/cards-zoom.js`**
   - Update `wheelZoomValue(cur, deltaY, deltaMode)` so discrete mouse-wheel events (`deltaMode !== 0 || Math.abs(rawDy) >= 48`, matching `gallery.js:RAIL_WHEEL_MOUSE_PX = 48`) step one notch via `stepZoomValue(base, dy < 0 ? 1 : -1)` along `ZOOM_STEPS`, while continuous trackpad pinch events (`deltaMode === 0 && Math.abs(rawDy) < 48`) keep `base * Math.exp(-dy * 0.008)` clamped to `[MIN_ZOOM, MAX_ZOOM]`.
   - Ensure `wheelMockupZoom` stores the stepped value in `wheelRawByKey` (deleting when `1`) on discrete notches so subsequent trackpad pinch starts from the stepped value rather than an old fractional accumulator.
2. **`agents-plugin-tool/internal/wsdashboard/assets/cards-mount.js`**
   - Export `wheelZoom: wheelZoomValue` on `window.WsCards` alongside `normZoom` and `stepZoom`.
3. **`agents-plugin-tool/internal/wsdashboard/assets/preview.js`**
   - Delegate `wheelPreviewZoomVal(cur, deltaY, deltaMode)` to `cards.wheelZoom(cur, deltaY, deltaMode)` when available, keeping a compact standalone fallback implementing the same `48px` / `deltaMode !== 0` discrete-vs-continuous split.
   - Verify `_previewZoomWheel` / `setFrameZoom` updates `card._previewZoomRaw` to the stepped value on discrete notches and keeps `preview.js` below `40960` bytes.
4. **Tests (`agents-plugin-tool/internal/wsdashboard/testdata/html-preview-zoom.test.cjs` and `w5090` Go tests)**
   - Add unit and DOM/bridge coverage for:
     - Windows pixel notch (`deltaY = -120` and `-100`, `deltaMode = 0`) stepping `0.82 -> 0.90 -> 1.00 -> 1.25` and `+120 -> 0.75` (across `WsCards.wheelZoom`, `preview.js` pane/card wheel, and iframe `postMessage` bridge).
     - `DOM_DELTA_LINE` (`deltaMode = 1, deltaY = -3`) stepping one notch.
     - Continuous trackpad pinch (`10x` `deltaY = -2, deltaMode = 0` -> `117%`) preserved, including standalone `preview.js` fallback without `WsCards.wheelZoom`.
     - Interleaved pinch -> mouse notch -> pinch accumulator sync (`wheelRawByKey` and `_previewZoomRaw` do not snap back to stale fractional values).
     - `preview.js` byte size strictly `< 40960`.
   - Verify locally with `node --test agents-plugin-tool/internal/wsdashboard/testdata/html-preview-zoom.test.cjs` and on `w5090` with targeted `go test` for `agents-plugin-tool/internal/wsdashboard` asset/size and zoom tests.

### Result (018a17f71) - 2026-12-07

- `cards-zoom.js`: `wheelZoomValue` now separates the ticket's exact predicate — discrete (`deltaMode !== 0 || Math.abs(deltaY) >= WHEEL_MOUSE_PX`, new constant `WHEEL_MOUSE_PX = 48` mirroring `gallery.js:RAIL_WHEEL_MOUSE_PX`) steps one `ZOOM_STEPS` notch via `stepZoomValue(base, dy < 0 ? 1 : -1)`, matching the toolbar `+/-` ladder; continuous pinch (`deltaMode === 0`, `< 48px`) keeps `base * Math.exp(-dy * 0.008)` clamped to `[MIN_ZOOM, MAX_ZOOM]`. `wheelMockupZoom` stores the stepped return in `wheelRawByKey` (deleting at `1`) and `_previewZoomWheel` stores it in `card._previewZoomRaw`, so interleaved pinch/notch never snaps back to a stale fractional accumulator.
- `cards-mount.js`: exports `wheelZoom: wheelZoomValue` on `window.WsCards` alongside `normZoom`/`stepZoom`.
- `preview.js`: `wheelPreviewZoomVal` delegates to `cards.wheelZoom` when present, keeping a compact standalone fallback with the same 48px/`deltaMode` split (Phase 1 item 3). Size moves 37,522 -> 37,777 bytes: the settled decision anticipated a slight shrink, but the required standalone fallback makes it a net +255 bytes, still strictly under the 40,960-byte guard with LF.
- No `fs_capability.go` change: its `previewZoomBridgeScript` iframe bridge already forwards `deltaY`/`deltaMode`.
- Tests: `html-preview-zoom.test.cjs` now carries 9 DOM/bridge/unit/standalone tests — `WsCards.wheelZoom` unit asserts for the notch ladder (`0.82 -> 0.90 -> 1.00 -> 1.25`, `+120 -> 0.75`), line/page `deltaMode`, the 47px-continuous (~146%) vs 48px-discrete boundary, continuous pinch `10x -2 -> 117%` including escape below the 25% floor, interleaved pinch->notch->pinch accumulator sync, the standalone fallback without `WsCards`, and a new `preview.js < 40960` bytes + LF guard. New `testdata/wheel-zoom.browser.cjs` + `wheel_zoom_browser_test.go` (`TestWheelZoomBrowser`) drive real `WheelEvent`s through the real `previewZoomBridgeScript` bridge extracted from `fs_capability.go` at runtime: 9 Chromium assertions (notch up/down, line mode both directions, continuous pinch, notch-from-pinch then pinch-after-notch sync, iframe bridge notch, zero page errors).
- Verification: local `node --test testdata/html-preview-zoom.test.cjs` -> `pass 9 fail 0 skipped 0`. w5090: `go test ./internal/wsdashboard -run 'TestDashboardAssetSourceAssembly|TestHTMLPreviewZoomContracts|TestWheelZoomBrowser|TestFrameScriptSourceMapSubFiles|TestGalleryModel|TestGalleryShipsWithCards|TestFrameKind|TestFramedSessionAssets' -count=1 -v` -> all PASS, `ok ... 2.206s`, zoom TAP `pass 9 fail 0 skipped 0`, `TestWheelZoomBrowser` PASS not SKIP: `PASS: 9 wheel-zoom browser assertions, 0 skipped`. Zero failures, zero skips.
- T0 remains transparent: client-side UI wheel math only, zero MCP/store/wire changes. Independent review and merge remain with the lead; the zero-byte delegate plan stub was excluded as explicitly instructed.


## Resolution (2026-12-07)

Implemented and verified in 018a17f71; Phase 1 Result records the local DOM suite and the w5090 Go/browser gate (zero failures, zero skips).
