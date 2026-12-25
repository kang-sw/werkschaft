---
title: "Ctrl+Shift+A 캡처 오버레이 Cmd/Ctrl+C 클립보드 복사(이미지+DOM 맥락) 및 컴포저 단일 캡처 스마트 복원"
related:
  261212-feat-desktop-status-camera: builds on Electron window-camera capture pipeline; preserves [capture:window] chip copy restriction orthogonally
  261223-feat-window-camera-instant-attach: preserves no-note-popover overlay design (note stays empty at capture time)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 98f0e0f98d9b5ef7
sage-review-completeness-reviewed: 98f0e0f98d9b5ef7
completed: 2026-12-26
---

# Window Camera Capture Overlay Clipboard Copy and Composer Smart Paste Restore

## Background

When a user freezes a window with `Ctrl+Shift+A` in the Werkschaft Desktop (Electron) shell, the capture overlay (`frontend/src/lib/window-camera-overlay.ts`) currently supports attaching the capture only to the active session (`host.attach`). Users cannot press `Cmd/Ctrl+C` inside the capture overlay to copy the captured screenshot and its structured DOM context to the OS clipboard for pasting into another Werkschaft session or an external application.

Two architectural constraints shape the solution:
1. Dashboard sessions often run on insecure LAN HTTP origins where browser `navigator.clipboard` is undefined, while Electron's `clipboard.write({ image, text })` works regardless of origin security context. Today Electron exposes only text clipboard IPC (`DUMP_COPY`, `LOGIN_COPY`) and no image+text bridge.
2. When a clipboard contains both `image/png` and a multi-kilobyte `text/plain` capture block (`<= 16 KiB` `CaptureContext`), Werkschaft's current composer paste pipeline (`pasteImages` in `dashboard-composer-images.js` + `pasteTextRef` in `dashboard-composer-textrefs.js`) attaches a plain image chip and converts the text into a `[Text #n]` reference or large-paste file attachment instead of reconstructing a native `[capture:window]` capsule. Worse, `captureBlock` (`dashboard-composer-send.js`) sends only the projected `dom` (`projection`), never raw `context`, so any restore that fails to regenerate `projection` silently drops DOM lineage on send.

## Decisions

### Confirmed User Decisions

- **(7503)=a (Owner confirmed):** Pressing `Cmd/Ctrl+C` in the Electron `Ctrl+Shift+A` capture overlay writes both `image/png` (PNG raster with any composited annotation strokes) and `text/plain` (formatted bounded capture context block) to the OS clipboard via a native Electron bridge. Pasting that single capture into a Werkschaft session composer performs single-capture smart restore (reconstructing a native `[capture:window]` capsule + image attachment). Also provide an explicit image-only copy action and shortcut (`Cmd/Ctrl+Shift+C`) for external apps that prioritize `text/plain` over `image/png`.
  - *Rejected:* `(7503)=b` (PNG public + Werkschaft-only custom format only — external apps receive no context text, and custom native clipboard MIME is not reliably readable in renderer `ClipboardEvent.clipboardData`); `(7503)=c` (PNG + `text/plain` without Werkschaft smart restore or image-only shortcut — pasting into another Werkschaft session dumps raw textref/large-paste artifacts, and text-preferring external apps cannot easily paste image-only).
- **(7504)=a (Owner confirmed):** Keep the existing bounded `CaptureContext` DOM lineage (`<= 16 KiB` via `boundedCaptureContext`, `<= 40` hits, `<= 1500` nodes) as the copied context scope. Per settled ticket `261223-feat-window-camera-instant-attach`, the `Ctrl+Shift+A` overlay has no pre-attach note popover (`note` is always `""` at capture time; users edit notes afterwards via the composer chip or beside the pasted capsule), so copied blocks carry `note: ""` without reintroducing a note input into the overlay.
  - *Rejected:* `(7504)=b` (expanding capture context to sanitized raw HTML snippets and page URL — grows payload/privacy exposure and diverges from the existing `CaptureContext` contract).

### Technical & Compatibility Decisions (Auto-Confirmed per `pref.ticket-settlement-autonomy`)

- **(7590) Compatibility tier `T0` (announced, `ai-docs/manuals/release-compatibility.md`):**
  - Cross-version surface: optional Electron IPC channel `CAMERA_COPY`, optional preload bridge method `window.wsWindowCamera.copy(payload)`, optional Desktop capability token `'capture.clipboard.v1'` in `BASE_FEATURES` (`desktop/electron/main-policy.cjs`).
  - **Bidirectional `T0`:** `isWindowCamera()` (`frontend/src/lib/window-camera.ts#L35-L39`) MUST keep its exact existing required-method list (`list`, `arm`, `cancel`, `onEvent`, `onCollect`) and NOT require `copy` (the preload object additionally exposes optional `capture`, `desktop/electron/preload.cjs#L270-L363`; `copy` follows the same optional-method pattern as `capture?` in `frontend/src/lib/window-capture-contract.ts#L54-L63`). A newer daemon-served frontend inside an older Desktop shell detects `'ready'` camera availability, checks optional `copy` + `'capture.clipboard.v1'`, and cleanly hides copy buttons / skips copy actions. An older frontend inside a newer Desktop shell ignores the extra method and capability token. Pasting a copied block into an older frontend degrades cleanly to existing `image + textref/large-paste` paste without errors.
  - Allocate the next sequential row (`>= Row 84`; HEAD `f63ee97647` tops out at Row 81, so take the next free row after any rows landed by then) dynamically in `ai-docs/manuals/release-compatibility.md` at implementation merge time (never hard-code a row number).
  - *Rejected:* Adding `copy` to `isWindowCamera()` required methods (would break `Ctrl+Shift+A` on older Desktop shells — unnecessary `T3` lockout).

- **(7591) Electron native clipboard IPC contract & security bounds:**
  - Add `CAMERA_COPY` symmetrically to both `desktop/electron/ipc-channels.cjs` and `desktop/electron/preload.cjs` (preserving exact `desktop/test/preload.test.cjs` parity).
  - Expose optional `window.wsWindowCamera.copy(payload)` in `installWindowCamera` (`desktop/electron/preload.cjs`).
  - Inject `clipboard` and `nativeImage` into `createWindowCamera` deps from `desktop/electron/native-bridges.cjs` (both already reach native-bridges at `native-bridges.cjs#L71-L72`; `createWindowCamera` deps at `window-camera.cjs#L87-L90` currently omit them) and register the handler next to the existing camera handlers (`native-bridges.cjs#L191-L200`).
  - Gate `ipcMain.handle(CHANNELS.CAMERA_COPY, ...)` with the strict pinned-dashboard top-frame trust predicate (`trusted()` / `isDashboardUrl` / pinned origin / active main window `s.owner` matching an active `'review'`-stage camera session) so arbitrary or out-of-band scripts cannot overwrite the OS clipboard.
  - Validate inputs strictly in main before calling Electron `clipboard.write`:
    - `png`: `Uint8Array` / `ArrayBuffer` passing a geometry-free PNG check per `(7596)` (`<= 10 MiB` matching frontend `CAPTURE_IMAGE_MAX_BYTES` at `frontend/src/lib/window-camera.ts#L26`, `<= 16384` px edge `MAX_EDGE`, `<= 32 Mi` pixels `MAX_PIXELS`).
    - `text`: optional `string`; when present, `Buffer.byteLength(text, 'utf8') <= 65536` and no NUL (`\u0000`) bytes.
    - Write via `clipboard.write({ image: nativeImage.createFromBuffer(buf), ...(text !== undefined ? { text } : {}) })`. In image-only mode (`text` omitted), omit the `text` key completely so the OS clipboard contains ONLY `image/png` (no empty `text/plain` slot).
  - *Rejected:* Browser `navigator.clipboard.write` (undefined on insecure LAN HTTP); Electron `clipboard.writeBuffer` custom MIME (not reliably exposed to renderer `ClipboardEvent.clipboardData` across OSes).

- **(7592) Shortcut interception on `s.owner` (`before-input-event`) for macOS menu & Win/Linux DevTools safety:**
  - In `desktop/electron/window-camera.cjs`, while a capture session is in `stage === 'review'`, intercept copy shortcuts on `s.owner` (the main dashboard window's `webContents` holding overlay focus — including when capturing a secondary window — NOT only `s.wc`), guarded by `valid(s)`, `!s.owner.isDevToolsFocused()`, `input.type === 'keyDown'`, and `!input.isAutoRepeat`:
    - `Cmd/Ctrl+C` (no Shift, no Alt) -> `event.preventDefault()`, emit `CAMERA_EVENT` `{ type: 'copy', id, mode: 'bundle' }` (discriminator per `(7597)`).
    - `Cmd/Ctrl+Shift+C` (no Alt) -> `event.preventDefault()`, emit `CAMERA_EVENT` `{ type: 'copy', id, mode: 'image-only' }`.
  - Existing facts this builds on: the active-session `before-input-event` listener is registered on `s.wc` (the capture target, `window-camera.cjs#L228`) and `input()` returns immediately in `stage === 'review'` (`#L300-L301`), so the review-stage copy listener is a new `watch(s, s.owner, 'before-input-event', ...)` registration; `watch()` pushes removal into `s.cleanup` (`#L196-L199`), which `end()` drains on every exit path (`#L157-L170`; callers include cancel IPC, invalidation, window close/hide/minimize, webContents destroyed). `isDevToolsFocused()` guards already exist at `#L268` and `#L303`.
  - Rationale: Calling `event.preventDefault()` on `s.owner`'s `before-input-event` prevents BOTH macOS `editMenu` (`tray-menu.cjs`) Copy accelerator preemption AND Chromium's built-in Win/Linux `Ctrl+Shift+C` DevTools Inspect Element hijack, strictly scoped to active review-stage captures when DevTools is unfocused.
  - Keep a matching DOM `keydown` fallback in `window-camera-overlay.ts` inside the shell-installed `view.wsCameraKey` handler (`window-camera-overlay.ts#L545-L576`; order today: IME `isComposing`/`keyCode 229`, `defaultPrevented`, Escape while busy, `annotate.handleKeyDown`, Enter), placed after the IME, `defaultPrevented`, and `annotate.handleKeyDown` guards (bailing on editable targets or non-collapsed text selections) for unit/browser harnesses where `before-input-event` does not run, without double-firing when main relays the event.
  - *Rejected:* DOM `keydown`-only interception (vulnerable to macOS `editMenu` Copy preemption and Win/Linux Chromium `Ctrl+Shift+C` DevTools hijack).

- **(7593) Overlay crop decoupling, full-window copy, toolbar UI, and post-copy close:**
  - Decouple `crop()` (`window-camera-overlay.ts#L367-L385`, already compositing strokes via `compositeStrokesOnCanvas` from `lib/capture-annotation.ts#L536`) / image production in `frontend/src/lib/window-camera-overlay.ts` from `setResult()` -> `apply("", false)` (`#L386-L399`; `completeCapture()` and `selectFull()` also call `apply("", false)` at `#L296` and `#L309`) so copy actions render the PNG `Blob` (with all current annotation strokes composited via `compositeStrokesOnCanvas`) + `boundedCaptureContext` without invoking `host.attach`.
  - Copy target selection:
    - When a selection box is settled (`sel` set, annotation toolbar active): copy the selected annotated crop and its bounded capture context.
    - When no region has been dragged yet (initial frozen view, image `ready`): copy the **full frozen window** and its bounded capture context (without auto-attaching).
    - Respect existing `!ready || drag || sending || pending` concurrency guards.
  - Visible UI buttons (shown only when optional `wsWindowCamera.copy` and `'capture.clipboard.v1'` capability are present): add compact "복사" (`bundle`, hint `Cmd/Ctrl+C`) and "이미지만 복사" (`image-only`, hint `Cmd/Ctrl+Shift+C`) actions in the overlay bar / annotation toolbar styled per `ai-docs/manuals/dashboard-style.md`.
  - Post-copy lifecycle:
    - Relay path: the shell controller's `camera.onEvent` handler (`frontend/src/lib/window-camera.ts#L385-L419`) receives main's `type: 'copy'` event and forwards it to the open review overlay; `FrozenOverlay` (`window-camera-overlay.ts#L38`, today `{ close, layer }`) gains the copy entry point.
    - On copy success: close the frozen overlay immediately (`close("copied")`; any overlay close reaches the shell's `openReview` `onClose`, which calls `release(current.id)` at `window-camera.ts#L401-L408`, canceling main's active review session cleanly without attaching) and show a concise dashboard toast distinguishing bundle copy vs image-only copy so the user can immediately switch sessions or external apps and paste without pressing `Esc`.
    - On copy failure (size limit exceeded, IPC error, invalid PNG): keep the overlay open and show inline `refuse()` alert feedback so annotations and selection are preserved.
  - *Rejected:* Keeping the full-window blocking overlay open after a successful copy (forces an extra `Esc` on every copy before the user can switch focus).

- **(7594) `text/plain` sentinel reuse & composer single-capture smart paste restore with projection regeneration:**
  - **Clipboard `text/plain` payload:** Emit canonical `windowCaptureBlock` (`frontend/src/lib/capture-serialization.ts#L69-L76`; input is a `WindowCapture` with numeric `image: 1`, `raster: "ok"`, `lineage: null`, and a required `context` — it returns `""` without one, while overlay `Result.context` is always a non-null `CaptureContext`, `window-camera-overlay.ts#L39`) with fixed slot `1` (`Window capture v1 (WxH at x,y css px) [Image #1]` / `Note (JSON): ""` / `Context (JSON): ...` / `End window capture v1`), paired with the single `image/png` clipboard image. Do **NOT** reuse `application/x-wsc-capsules+json` (preserves `261212`'s `[capture:window]` chip copy restriction at `capsules-render.js:229`).
  - **Interception point:** In `agents-plugin-tool/internal/wsdashboard/assets/capsules-render.js` (`bindClipboard` paste listener, `#L216-L271`), run the smart-restore detector after the rich `[capture:window]` block check (`#L227-L231`) and **BEFORE** the synthetic `paste` re-dispatch (`#L232-L233`) that reaches the `ctext` listeners `pasteImages` (`dashboard-composer-images.js#L433-L453`) and `pasteTextRef` (`dashboard-composer-textrefs.js#L335-L365`), so a copied capture block is never converted into a plain image chip + `[Text #n]` / large-paste file.
  - **Strict match gate (ALL conditions must hold; any failure falls through untouched to normal paste):**
    1. Raw-paste bypass (`Cmd/Ctrl+Shift+V`) is **NOT** active (the local `bypass` captured from `rawPasteState.armed` at `capsules-render.js#L219-L221`).
    2. `windowCaptureProtectionReady()` is true — evaluated through `window.WsComposer.addPreviewRegionCapture`'s own synchronous `protection-unavailable` refusal per `(7598)` (the predicate itself is private to the `dashboard-composer-send.js#L13-L15` closure and not in the `capsules.js#L82` render context).
    3. `event.clipboardData` contains **exact 1 `image/png` file** (no additional files).
    4. `event.clipboardData.getData("text/plain")` (newline-normalized per `(7599)`) trims to **exact 1 valid whole-line block** verified by strict `returnedWindowCaptureSlots` (`capture-serialization.ts#L78-L104`, called with `nums: [1]` and one non-empty placeholder image name so slot `#1` resolves; re-serialization equality check passed; `MAX_BLOCK`/`MAX_CONTEXT` enforced inside the parser — `MAX_NOTE`/`MAX_CONTEXT` stay unexported; and **zero** non-whitespace text outside the block).
  - **Projection & `lineageState` regeneration:**
    - Because `captureBlock` (`dashboard-composer-send.js#L142-L158`) transmits ONLY `projection` (`dom`) and never raw `context`, expose `projectCaptureContext` (`frontend/src/lib/capture-projection.ts#L112`) and `captureLineageState` (`capture-projection.ts#L175-L182`) on `window.WsCaptureSerialization` by re-exporting them through the `frontend/src/capture-serialization.ts` entry (today it assigns only `lib/capture-serialization.ts` exports) so smart restore synchronously regenerates `projection = projectCaptureContext(block.context)` and computes faithful `lineageState` with the same formula as the native overlay `requestFor` (`window-camera-overlay.ts#L407-L419`): `captureLineageState(projection, { answered: !context.partial, hits: context.hits.length })` -> `'ok'` when projection yields DOM items/center, `'empty'` for a complete zero-hit context, `'unavailable'` for a partial context without projected items (`'timeout'` is unreachable without `timedOut`; `returnedWindowCaptureSlots` hardcodes `lineageState: "none"`, which restore must override — never silently downgrading valid context).
    - Call `window.WsComposer.addPreviewRegionCapture(spec)` (`dashboard-composer-selections-frames.js#L103-L147`, exported at `#L242`) with `{ card: "window", rect: block.rect, image: pngBlob, raster: "ok", lineage: null, context: block.context, projection, lineageState, note: block.note }` (it rejects `lineageState: "ok"` unless a validated projection survives `boundedCapture`, `#L115`) so draft persistence, `{ capsule: true }` image attachment, `[capture:window]` capsule rendering, and outbox/send protection invariants match native `Ctrl+Shift+A` attach identically.
  - *Rejected:* Restoring with `lineageState: "none"` and no `projection` (silently loses DOM lineage on send); adding a second `text/html` carrier (rich editors prefer HTML and mutate it).

- **(7595) i18n parity across all 11 locale tables:**
  - Add all new `js.camera.*` strings (copy buttons, shortcut hints/tooltips, bundle & image-only success toasts, copy failure messages) consistently across all 11 locale JSON files in `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), passing `go test ./internal/wsi18n/...` (`keys_test.go` used/unused key parity).

### Grounding Decisions (Auto-Confirmed technical, `populate-facts` 2026-12-25)

- **(7596) Geometry-free copy PNG validation:** `CAMERA_COPY` validates the PNG with signature + IHDR parse + `MAX_EDGE`/`MAX_PIXELS` bounds and a main-side `10 MiB` byte cap mirroring frontend `CAPTURE_IMAGE_MAX_BYTES`, over calling the existing `validPng(png, g)` (`window-camera.cjs#L40-L48`) - that helper caps at `MAX_PNG = 64 MiB` (`#L14`) and requires the IHDR to match the frozen window geometry within 1 px, which a cropped/annotated copy PNG does not satisfy. Share the IHDR parse rather than duplicating it.
- **(7597) `CAMERA_EVENT` copy discriminator:** The relayed copy event is `{ type: 'copy', id, mode }`, over the drafted `{ kind: 'copy', mode }` - every existing `CaptureEvent` variant discriminates on `type` (`window-capture-contract.ts#L47-L50`), main already sends `{ type, id, reason }` (`window-camera.cjs#L157-L170`), and an older shell handler ignores unmatched `type` values (`window-camera.ts#L386-L419`). `id` lets the shell drop events for a stale review.
- **(7598) Protection gate via `addPreviewRegionCapture`:** Smart restore calls `window.WsComposer.addPreviewRegionCapture(spec)` synchronously and calls `event.preventDefault()` + returns only on `{ ok: true }`; any `{ ok: false }` (including `protection-unavailable` / `no-session`, which return before side effects at `dashboard-composer-selections-frames.js#L104-L106`) falls through to the existing synthetic re-dispatch, over exposing the private `windowCaptureProtectionReady()` closure predicate to `capsules-render.js`.
- **(7599) Newline normalization before strict matching:** The detector converts `\r\n` to `\n` in `text/plain` before calling `returnedWindowCaptureSlots`, over relying on every OS clipboard preserving LF - the parser's whole-line regex requires bare `\n` (`capture-serialization.ts#L85`) and Windows clipboard round-trips may emit CRLF (unverified; covered by acceptance). Re-serialization equality still applies to the normalized text.
- **(7600) Preload `copy` gate without user activation:** `wsWindowCamera.copy(payload)` gates on `eligible()` + payload shape only and leaves authorization to main's trusted-sender + active review-session check, over requiring `activated()` (`navigator.userActivation`, `preload.cjs#L81`) like `arm` (`#L347`) - main's `before-input-event` `preventDefault()` keeps the shortcut keydown from reaching the renderer, so the relayed path carries no renderer user activation.

### Review Decisions (Auto-Confirmed technical, design review 2026-12-25)

- **(7601) Copy shortcut matcher reuses freeze-shortcut layout rules:** The main-side copy matcher follows `shortcut()` (`window-camera.cjs#L17-L27`): bail on `isComposing`, `isAutoRepeat`, `alt`, non-`keyDown`; match the logical Latin `key` (`c`/`C`) first and fall back to the physical `code === 'KeyC'` when `key` is not a Latin letter (non-Latin / IME layouts); `Cmd` on darwin, `Ctrl` (without `meta`) elsewhere. Over modifier-only matching on `input.key` (would not fire on non-Latin layouts). The DOM fallback applies the same key/code rule. Unit test covers a non-Latin `key` with `code: 'KeyC'`.
- **(7602) Review-stage interception is fail-closed by design:** Main `preventDefault()`s the copy chords for the whole review stage regardless of frontend support. An older frontend in a newer shell ignores the relayed `type: 'copy'` event, so the chord is a no-op (the review overlay has no useful native Cmd/Ctrl+C behavior today). In a newer frontend, a copy request hitting the existing `!ready || drag || sending || pending` guards returns silently, matching how `completeCapture()` / `selectFull()` treat the same guards (`window-camera-overlay.ts#L288`, `#L302`); only an attempted copy that fails shows `refuse()`. Over adding a busy `refuse()` message (no precedent for guard refusals in the overlay).
- **(7603) Smart restore tolerates the rebound serialization module:** `captureModule()` (`dashboard-drafts.js#L75-L87`) rebinds `window.WsCaptureSerialization` to the lazily imported `frontend/src/preview-region-capture.ts` module, which already re-exports `returnedWindowCaptureSlots`, `projectCaptureContext`, and `captureLineageState` (`preview-region-capture.ts#L113-L117`). The classic entry gains the same two re-exports so both bindings match; smart restore resolves the functions at paste time and falls through when any of the three is not a function. Browser tests cover restore under both the classic binding and the rebound module.
- **(7604) Smart restore replaces an expanded selection like normal paste:** Normal paste replaces the selected range (`ops.expanded` / `ops.spliceText`, `capsules-render.js#L238-L239`), while `addPreviewRegionCapture` inserts at the caret (caret rule from 5298afd352). On a successful restore, the expanded selection is removed so the capsule replaces it; on any fall-through, no text is removed before the normal paste path runs. Ordering: capture the expanded range before calling `addPreviewRegionCapture`; only after `{ ok: true }` delete that range, shifting its offsets past the newly inserted capsule when the insertion point is at or before the range start, through the same `ops.spliceText` / change-notify path so draft persistence runs again after the capsule's own `saveDraft()` (`dashboard-composer-selections-frames.js#L132-L145`). Over removing before the call (would need an undo on `{ ok: false }`). The selection-replacement browser test covers both a caret at the range start and at the range end. Over leaving selected text in place (diverges from every other paste).
- **(7605) File-size headroom and preload placement:** `window-camera-overlay.ts` is 25,693 B against the 30 KiB split cap enforced by the split wave (94de4dcf2c); place copy production (crop/encode reuse, payload assembly, IPC call) in a new helper module under `frontend/src/lib/` (e.g. `window-camera-copy.ts`) when the overlay would otherwise exceed 30 KiB, keeping the overlay to wiring. Add `api.copy` inside the `!secondary` branch of `installWindowCamera` (`preload.cjs#L312-L357`) so secondary windows stay pure capture responders.

## Contracts & Sketches

### Electron IPC & Preload API (`T0` additive)

```ts
// desktop/electron/ipc-channels.cjs & desktop/electron/preload.cjs (must stay exact parity)
CAMERA_COPY: 'ws:camera-copy'

// desktop/electron/main-policy.cjs BASE_FEATURES addition
'capture.clipboard.v1'

// Optional method on frozen window.wsWindowCamera (NOT required by isWindowCamera())
type CameraCopyRequest = {
  png: Uint8Array | ArrayBuffer; // validated PNG <= 10 MiB, edge <= 16384, pixels <= 32 Mi
  text?: string; // optional UTF-8 <= 64 KiB, no NUL; omitted for image-only copy
};
type CameraCopyResult =
  | { ok: true }
  | { ok: false; code: 'unavailable' | 'invalid-png' | 'too-large' | 'invalid-text' | 'write-failed' };

// CAMERA_EVENT additions emitted from main (s.owner before-input-event during stage === 'review')
// Added to CaptureEvent in frontend/src/lib/window-capture-contract.ts (7597)
type CameraCopyEvent = {
  type: 'copy';
  id: string; // active review session id
  mode: 'bundle' | 'image-only';
};
```

### Composer Smart Paste Restore Flow

```text
ClipboardEvent('paste') in capsules-render.js bindClipboard
  1. application/x-wsc-capsules+json check (unchanged; still blocks [capture:window] rich chip paste)
  2. NEW single-capture smart restore (BEFORE synthetic re-dispatch to pasteImages / pasteTextRef):
     - bail if bypass (rawPasteState.armed captured at listener entry; Cmd/Ctrl+Shift+V)
     - inspect clipboard files: require files.length === 1 && file.type === 'image/png'
     - inspect text/plain: normalize CRLF -> LF (7599), require trimmed text matches exact 1 whole-line windowCaptureBlock
       via returnedWindowCaptureSlots({ text, images: [<placeholder>], nums: [1] }) (slot #1, zero surrounding non-whitespace)
     - regenerate projection = WsCaptureSerialization.projectCaptureContext(block.context)
     - lineageState = WsCaptureSerialization.captureLineageState(projection, { answered: !context.partial, hits: context.hits.length })
     - r = WsComposer.addPreviewRegionCapture({ card: 'window', rect, image: pngBlob, raster: 'ok', lineage: null, context, projection, lineageState, note })
     - if r.ok: event.preventDefault(); return   // r.ok === false (incl. protection-unavailable) falls through (7598)
  3. Otherwise fall through unchanged to synthetic paste -> pasteImages -> pasteTextRef -> plain text insert
```

## Constraints

- **Implementation manuals to read before editing:**
  - `ai-docs/manuals/release-compatibility.md` (Electron/frontend `T0` surface & dynamic compat row `>= Row 84`)
  - `ai-docs/manuals/frontend-authoring.md` (TS build/bundling, lifecycle, no per-test timeout literals or fixed sleeps)
  - `ai-docs/manuals/dashboard-style.md` (overlay toolbar button styling and dark-theme tokens)
  - `ai-docs/manuals/live-ui-workflow.md` (frontend build & asset regeneration rules)
  - `ai-docs/manuals/testing.md` (unified Go test wait criteria, OS/CI parity guards, Playwright browser test rules)
  - `ai-docs/manuals/performance.md` (bounded allocations and no redundant file I/O)
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first shipped strings)
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Hard invariants:**
  - Never weaken `isWindowCamera()` backward compatibility (`T0` mandatory).
  - Never weaken `[capture:window]` chip copy restriction in `capsules-render.js` (`261212`).
  - Never reintroduce a pre-attach note popover into `window-camera-overlay.ts` (`261223`).
  - Never call `clipboard.write` with an empty `text: ""` property in image-only mode (omit `text` entirely).
  - Keep `agents-plugin-tool/desktop/electron/ipc-channels.cjs` and `preload.cjs` channel maps strictly identical (`desktop/test/preload.test.cjs` parity).
  - No `setTimeout` sleeps or per-test timeout literals in new/modified JS/TS/Go tests.
  - Regenerate frontend/package assets cleanly if bundle outputs are tracked/generated (`node agents-plugin-tool/frontend/build.mjs`, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`).

## Prior Decisions

- 261223-feat-window-camera-instant-attach (2026-12-23, ticket): "Implemented instant-attach for all window-camera captures (shortcut `Ctrl+Shift+A`/`Cmd+Shift+A` and status-bar camera picker)" — bearing: supports
- 261212-feat-preview-capture-badge-and-secondary-electron (2026-12-12, ticket): "`(3590)=a.` Render the compact `.icapsule` capture badge chip (expandable for full path, rect, raster status, sampled DOM context/items, and linked thumbnail)" — bearing: constrains
- 261212-feat-preview-capture-badge-and-secondary-electron (2026-12-13, ticket): "`946b3e3557` restores the protected window-note JSON-size send refusal and stops trimming whitespace from window notes." — bearing: constrains
- 94de4dcf2c (2026-12-24, commit): "window-camera.ts (22,050 B) retains shell controller/mountShellCamera (allowlist.tsv:18) and re-exports openFrozenOverlay/types from lib/window-camera-overlay.ts (25,693 B, allowlist.tsv:19)" — bearing: constrains
- 5b9057b13c (2026-12-24, commit): "capsules-render.js (19,230 B, window.__WsCapsulesRender factory with explicit per-instance context" — bearing: constrains
- 5298afd352 (2026-12-24, commit): "a caret-anchored insert (no options.at) always advances the saved caret past itself (decision 7276)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | desktop/electron ipc-channels.cjs, preload.cjs, main-policy.cjs, window-camera.cjs, native-bridges.cjs; frontend/src/lib window-camera.ts, window-capture-contract.ts, window-camera-overlay.ts; frontend/src/capture-serialization.ts; wsdashboard/assets capsules-render.js; wsi18n/tables 11 JSON; ai-docs/manuals/release-compatibility.md |
| scope.surface | cross-module | Electron main/preload IPC, daemon-served frontend bundle, classic dashboard composer assets, i18n tables |
| scope.new_public_symbol | yes | CAMERA_COPY channel, window.wsWindowCamera.copy, capability token capture.clipboard.v1, WsCaptureSerialization.projectCaptureContext and captureLineageState, canCopyCapture |
| scope.new_type_contract | yes | CameraCopyRequest, CameraCopyResult, CaptureEvent copy variant in window-capture-contract.ts#L47-L50 |
| scope.test_surface | existing | desktop/test/preload.test.cjs, desktop/test/window-camera.test.cjs, desktop/test/acceptance/window-camera.electron.cjs, frontend/src/lib/window-camera.test.ts, capture-serialization.test.ts, capture-projection.test.ts, wsdashboard window_camera_browser_test.go, composer_capture_browser_test.go, inline_capsules_browser_test.go |
| complexity.reuse_points | confirmed | crop() overlay#L367-L385, compositeStrokesOnCanvas capture-annotation.ts#L536, windowCaptureBlock and returnedWindowCaptureSlots capture-serialization.ts#L69-L104, captureLineageState capture-projection.ts#L175, addPreviewRegionCapture selections-frames.js#L103, watch/end cleanup window-camera.cjs#L157-L199 |
| complexity.side_effect_risk | moderate | Writes the OS clipboard from main and preventDefaults Cmd/Ctrl+C and Cmd/Ctrl+Shift+C on the main dashboard webContents during review; paste listener ordering in capsules-render.js#L216-L271 |
| risk.correctness | moderate | Strict single-block match gate with CRLF normalization, lineageState regeneration, full-window vs selection copy target, no double-fire between relayed event and DOM fallback |
| risk.fit | moderate | window-camera-overlay.ts is 25,693 B after the 30 KiB split wave 94de4dcf2c; capsules-render.js 19,611 B; new review-stage listener on s.owner alongside existing s.wc listener |
| risk.test | moderate | Real Electron clipboard and menu-preemption checks run only under WS_ELECTRON_ACCEPTANCE=1; acceptance harness has no clipboard coverage today; Windows CRLF behavior unverified |
| risk.security_or_contract | moderate | New renderer-to-main clipboard write IPC gated by trusted sender plus active review session; three optional T0 cross-version surfaces per release-compatibility.md Row 56 precedent |

## Phases

### Phase 1: Electron Native Clipboard Bridge, Capture Overlay Copy, and Composer Smart Paste Restore

Deliver the end-to-end feature across Electron main/preload, capture overlay UI, classic composer smart-paste restore, and 11-locale i18n, plus unit, browser, and real Electron acceptance verification:

1. **Electron shell (`agents-plugin-tool/desktop/electron/`):**
   - Add `CAMERA_COPY` channel to `ipc-channels.cjs` and `preload.cjs`, optional `window.wsWindowCamera.copy(payload)` method in the `!secondary` branch of `installWindowCamera` (`(7605)`), and optional `'capture.clipboard.v1'` capability token in `main-policy.cjs` (`BASE_FEATURES`).
   - Implement `CAMERA_COPY` handler in `window-camera.cjs` (using `clipboard` and `nativeImage` newly injected via `createWindowCamera` deps from `native-bridges.cjs`, strict `trusted()` + active review session checks, geometry-free PNG check per `(7596)` <= 10 MiB / 16384 edge / 32 Mi pixels, optional UTF-8 `text` <= 64 KiB without NUL, atomic `clipboard.write`).
   - In `window-camera.cjs`, attach review-stage `before-input-event` interception on `s.owner` (guarded by `stage === 'review'`, `valid(s)`, `!s.owner.isDevToolsFocused()`, and the `(7601)` key/IME/layout rules) for `Cmd/Ctrl+C` (`mode: 'bundle'`) and `Cmd/Ctrl+Shift+C` (`mode: 'image-only'`), calling `event.preventDefault()` and emitting `CAMERA_EVENT` to the overlay. Ensure review-stage listener cleans up reliably on every exit path (cancel, attach, copy-close, window close).
   - Add/extend Electron unit tests (`desktop/test/preload.test.cjs` incl. the channel parity assertion at `#L115-L119`, `desktop/test/window-camera.test.cjs`) and real Electron acceptance verification (`desktop/test/acceptance/window-camera.electron.cjs`, which has no clipboard coverage today) confirming `Cmd/Ctrl+C` writes both `image/png` and `text/plain` without macOS menu preemption, `Cmd/Ctrl+Shift+C` writes image-only PNG without triggering DevTools Inspect, and invalid/untrusted IPC payloads are rejected.

2. **Capture overlay & serialization (`agents-plugin-tool/frontend/src/`):**
   - Keep `isWindowCamera()` unchanged (`T0`); add optional `copy?` method typing and the `copy` `CaptureEvent` variant (`(7597)`) in `window-capture-contract.ts`, and a capability helper (`canCopyCapture`, alongside `cameraAvailability` at `window-camera.ts#L68-L77`, checking `caps.has('capture.clipboard.v1')` + `typeof camera.copy === 'function'`) in `window-camera.ts`; route relayed copy events from the shell `camera.onEvent` handler to the open overlay.
   - Refactor `window-camera-overlay.ts` to decouple `crop()` / PNG production (including `compositeStrokesOnCanvas` for settled annotations) from `apply("", false)`, moving copy production into a helper module if the overlay would exceed 30 KiB (`(7605)`). Support copying either the settled annotated region or, when no selection is drawn yet, the full frozen window.
   - Wire both relayed `CAMERA_EVENT` (`type: 'copy'`, `(7597)`) and guarded DOM `keydown` fallback plus visible Copy (`bundle`) and Image-Only Copy (`image-only`) buttons (hidden when capability/method absent). On copy success, close overlay (`close("copied")`, canceling main camera session without attaching) and show dashboard toast; on failure, keep overlay open with inline `refuse()` feedback.
   - Expose `projectCaptureContext` and `captureLineageState` (both from `lib/capture-projection.ts`) via `window.WsCaptureSerialization` (`frontend/src/capture-serialization.ts` entry; the rebound `preview-region-capture.ts` module already exports both, `(7603)`) and ensure `windowCaptureBlock` (slot `#1`) round-trips cleanly through `returnedWindowCaptureSlots`.

3. **Composer single-capture smart paste restore (`agents-plugin-tool/internal/wsdashboard/assets/`):**
   - In `capsules-render.js` (`bindClipboard`), intercept single-capture pastes (1 `image/png` + exact 1 valid `windowCaptureBlock` in newline-normalized `text/plain`, zero surrounding non-whitespace) BEFORE forwarding synthetic `paste` to `pasteImages` / `pasteTextRef`, honoring Cmd/Ctrl+Shift+V raw-paste bypass and falling through whenever `addPreviewRegionCapture` refuses (incl. `protection-unavailable`, `(7598)`).
   - Regenerate `projection` and faithful `lineageState` (`ok` / `empty` / `unavailable`) via `window.WsCaptureSerialization` (functions resolved at paste time, fall through if absent, `(7603)`), invoke `addPreviewRegionCapture(spec)`, and on success replace any expanded selection (`(7604)`) so draft persistence, `{ capsule: true }` image attachment, `[capture:window]` capsule rendering, and outgoing `<ws:capture>` wire DOM lineage match native `Ctrl+Shift+A` attach.
   - Verify non-matching pastes (extra text, multiple images, malformed/truncated blocks, raw paste, image-only copy) fall through untouched to normal paste handling.

4. **i18n, compatibility record, and verification:**
   - Add new `js.camera.*` keys consistently across all 11 locale JSON tables in `agents-plugin-tool/internal/wsi18n/tables/` and verify `go test ./internal/wsi18n/...`.
   - Record the new `T0` compatibility row (`>= Row 84`, dynamic sequential numbering) in `ai-docs/manuals/release-compatibility.md`.
   - Run verification suite:
     - `node --test agents-plugin-tool/desktop/test/preload.test.cjs agents-plugin-tool/desktop/test/window-camera.test.cjs`
     - Real Electron acceptance test covering `Cmd/Ctrl+C`, `Cmd/Ctrl+Shift+C`, and clipboard contents (`desktop/test/acceptance/window-camera.electron.cjs`; not a `package.json` script — run via `WS_ELECTRON_ACCEPTANCE=1 go test -tags browser -run TestWindowCameraElectronAcceptance ./internal/wsdashboard` (`window_camera_electron_browser_test.go#L36-L57`, skips without the env) or directly `WS_ELECTRON_ACCEPTANCE=1 node test/acceptance/window-camera.electron.cjs <fixture-base>` from `desktop/`)
     - `npm run --prefix agents-plugin-tool/frontend verify` and targeted TS unit tests (`window-camera.test.ts`, `capture-serialization.test.ts`, `capture-projection.test.ts`)
     - From `agents-plugin-tool/` (Go module root): `go test ./internal/wsi18n/... ./internal/frontendcontract/...` and, separately, `go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'` (a shared `-run` filter would select no `wsi18n`/`frontendcontract` tests)
     - `go test -tags browser -run 'TestWindowCameraBrowser|TestComposerCaptureBrowser|TestInlineCapsules' ./internal/wsdashboard` (existing names: `window_camera_browser_test.go#L31`, `composer_capture_browser_test.go#L15`, `inline_capsules_browser_test.go#L60`; no `TestCapsules*` exists and `TestTextRef*` in `textref_test.go` are non-browser SSR tests; covering overlay copy buttons/shortcuts, composer smart paste restore with non-empty `dom` projection on send, raw-paste bypass, and malformed fallback)
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
   - i18n wording: new keys live under `js.camera.copy.*` (button labels, shortcut hints, bundle/image-only success toasts, failure messages); the Korean labels "복사" / "이미지만 복사" above are the reference wording, and the other 10 locales are translated at implementation.

**Acceptance checklist (Phase 1 is done when every item holds and every verification command above passes):**

- [ ] `Cmd/Ctrl+C` in review writes `image/png` (annotated crop, or full frozen window with no selection) + `text/plain` slot-1 `windowCaptureBlock` with `note: ""`; overlay closes without attaching and a bundle toast shows (real Electron acceptance, incl. macOS `editMenu` not preempting).
- [ ] `Cmd/Ctrl+Shift+C` writes only `image/png` (no `text/plain` slot), closes the overlay, shows the image-only toast, and does not open DevTools Inspect on Win/Linux (real Electron acceptance).
- [ ] Copy on a non-Latin layout (`code: 'KeyC'`) works; IME composition and auto-repeat do not trigger copy (`window-camera.test.cjs`, `(7601)`).
- [ ] Untrusted sender, no active review session, invalid/oversized PNG, oversized or NUL-containing text are rejected with the `CameraCopyResult` codes and never touch the clipboard (`window-camera.test.cjs`).
- [ ] Copy failure keeps the overlay, selection, and annotations and shows `refuse()` feedback; guard-blocked requests are silent (`window-camera.test.ts`, `(7602)`).
- [ ] Copy buttons are hidden and no copy action runs when `copy` or `capture.clipboard.v1` is absent; `isWindowCamera()` still accepts an old-shell bridge without `copy` (`window-camera.test.ts`).
- [ ] Pasting a bundle copy into a composer creates exactly one `[capture:window]` capsule + image attachment with non-empty `dom` on send when context has hits, under both the classic and rebound `WsCaptureSerialization` bindings, replacing an expanded selection (`composer_capture_browser_test.go`, `(7603)`, `(7604)`).
- [ ] A CRLF-normalized bundle block restores identically to the LF form (browser restore test with a `\r\n` clipboard fixture, `(7599)`).
- [ ] Raw paste (`Cmd/Ctrl+Shift+V`), extra surrounding text, multiple images, malformed/truncated blocks, image-only copies, and protection-unavailable drafts fall through to existing paste handling with no text removed (`composer_capture_browser_test.go` / `TestInlineCapsules*`).
- [ ] All 11 locale tables carry the new `js.camera.copy.*` keys (`go test ./internal/wsi18n/...`), and the next free `T0` row is recorded in `release-compatibility.md`.

### Result (af9a6166e0) - 2026-12-26

**Landed** on `impl/develop/smock-twirl-ecard` (`372f1c0b6a..af9a6166e0`; develop merges `d4a45fc388`, `047170126d`, `b9002f4890`, `9e25f28864` = develop `73e9544e99`):
- Spine `c6d656552c`: `CAMERA_COPY` channel, optional `wsWindowCamera.copy`, `capture.clipboard.v1` capability, `CameraCopyResult` / `copy` `CaptureEvent` contract.
- Electron `0d7a4c799d` + `0e16fb9910`: trusted, review-only `CAMERA_COPY` handler with PNG/text bounds; atomic clipboard write through the Electron 45 async `ClipboardItem` API (bundle `[text/plain, image/png]`, image-only `[image/png]`); review-stage `before-input-event` Cmd/Ctrl+C and Cmd/Ctrl+Shift+C interception with `(7601)` key/IME/repeat rules and cleanup on every exit path.
- Overlay `f3b785e547`: crop/PNG production decoupled from Apply; Copy and Image-Only Copy buttons plus the relayed/DOM shortcuts; `close("copied")` plus toast on success, `refuse()` feedback on failure; `WsCaptureSerialization` exposes `projectCaptureContext` / `captureLineageState`; `js.camera.copy.*` keys in all 11 locales.
- Smart paste `1d9c730daf`: a single-capture bundle paste restores one `[capture:window]` capsule (classic and rebound bindings, CRLF, selection replacement); every non-matching shape falls through untouched.
- Compat: T0 row in `ai-docs/manuals/release-compatibility.md`, re-homed to **Row 98** (next-row pointer 99) at `9e25f28864` after develop claimed Row 97.
- Real-Electron acceptance harness (`desktop/test/acceptance/window-camera.electron.cjs`): clipboard copy step `6.review-clipboard-copy`; macOS-hardened geometry and tolerances (`28a7a77c7f`..`2b97f464d7`); a win32 `NOT-RUN` gate for macOS-only crop geometry (`4ddf75a126`, lead (8054)); Windows Electron 45 fixes (`53bd21df47`..`af9a6166e0`): stale-apply hold and lost-ack drop intercept `postMessage` at the sender (a same-target capture listener with `stopImmediatePropagation` did not stop the page's own listener), labelled `step()` deadlines, beforeunload veto attribution, and draft-settle hygiene. No product or camera assertion was loosened.

**Verification:**
- Real Electron on Windows (ThinkPad, win32, 125% scale), lead gate (8042): runs `run-IkkQfI` and `run-ZoV4wE` at `56778f90a2` and `run-dHbmUj` at `af9a6166e0` each passed **38 named checks** across steps 1-6 (composer drop; 1.*; 2.* incl. main/secondary at zoom 0.8/1/1.25; 3.browser-card; every 4.* incl. stale-apply, source-close armed/frozen, navigation, reload, lost-receiving-session, stale cross-window reply, runtime receiver loss; 5.T0 peers x4; `6.review-clipboard-copy` bundle `[text/plain,image/png]`, image-only `[image/png]`). There was **1 NOT-RUN**: `4.secondary-zoom-crop-geometry` (mac-geometry: Windows harness port follow-up); its pinned ack/retry assertions ran and passed. Evidence: `C:\Users\ki608\smock-evidence\run-*`. Mac windowed Electron was not run per the lead's override; the retained Mac evidence never reached step 4 (mac-not-reached).
- Local: desktop `npm test` 1224 tests, 1218 pass / 0 fail / 6 skip (`af9a6166e0`); `go test ./internal/wstestutil` ok; at `b9002f4890`: frontend typecheck, frontend `npm test` 5365 tests (5362 pass / 0 fail / 3 skip), `go test ./internal/wsi18n/... ./internal/frontendcontract/...` ok, `build.mjs` ok, `generate-package-assets.py --check` ok (also after `9e25f28864`); `go test -tags browser -run 'TestWindowCameraBrowser|TestComposerCaptureBrowser|TestInlineCapsules' ./internal/wsdashboard` pass; full non-race `go test ./internal/wsdashboard` pass at `047170126d`.
- Review: FULL. The four `:large` lenses were clean over `07f9e038f6..b9002f4890` (correctness 3aa515fb-01, fit 7964322c-01, performance 0528d4ba-01, test 7d9a39fc-01), with earlier full rounds over `68d749d63a..d4a45fc388` and `81b8894fbd..047170126d`. The test-lens re-review of the harness and compat delta `b9002f4890..56778f90a2` was clean (69836045-01, 4 minor; 3 applied plus a comment in `af9a6166e0`). No escalation.

**(8141) beforeunload veto, recorded as pre-existing and out of diff:** in `4.source-close-frozen` (and `4.renderer-navigation-frozen` before the draft-settle hygiene), Electron silently cancelled the secondary window's close/navigation. A CDP pre-close probe (`run-0XdQZf`) attributes the veto to the `rail.js` `leaveGuard` closure registered at `dashboard-drafts-recovery.js:415`. It was the only vetoing listener of 11; ExtDock (`dashboard-lifecycle.js:177`) was clean and the preview was not dirty. The hold is transient: `dashboard-drafts-commit.js:232` sets `draftUnsaved = true` at the start of every draft save. The composer visibly held an inherited `[capture:window] ` capsule, which came through the shared livesession draft from the earlier secondary Apply step. The product has no `will-prevent-unload` handler. This branch does not touch any of these files. Under lead (8141) A, the harness confirms Leave once, only for that close; `knownVeto()` fails on any other vetoing handler; every other close, navigation and reload still stalls loudly.

**ThinkPad state:** global `safe.directory` entry unset; scheduled tasks `smock-twirl-ecard-electron` and `smock-twirl-ecard-probe` unregistered; `smock-dbg` and all bundles removed; no Electron processes. Retained pending the Owner's decision: clone `C:\Users\ki608\smock-twirl-ecard` (at `af9a6166e0`, clean), `C:\Users\ki608\smock-evidence`, `smock-run.cmd`, `smock-setup.log`. The clipboard was left cleared; an early probe overwrote the original text.

**Follow-ups:** (1) Windows harness geometry port for `4.secondary-zoom-crop-geometry`; (2) silent beforeunload veto on Electron window close/navigation with no `will-prevent-unload` handler, and why a fresh secondary inherits a capture-holding draft (lead drafts the ticket from the evidence above); (3) await the pre-existing `clipboard.writeText` callers under Electron 45 (`native-bridges.cjs:266,273`, `main.cjs:850`, `local-pages.cjs:218`, `trace-capture.cjs:178`); (4) minors: unit cases for `!ClipboardItem` -> `unavailable` and sync-throw -> `write-failed` in `window-camera.cjs`, `main.cjs` `ClipboardItem` wiring coverage, PNG decode on the main thread in `copy()`.



## Resolution (2026-12-26)

Landed 2caed42b85 (merge of impl/develop/smock-twirl-ecard 4f387f4972; Result af9a6166e0).
