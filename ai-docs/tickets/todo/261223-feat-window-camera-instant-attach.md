---
title: 창 캡처 노트 팝업 제거 및 메시지 즉시 첨부
---

# Window-Camera Instant Attach Without Capture-Note Popover

## Background

When capturing a Werkschaft window via `Ctrl+Shift+A` / `Cmd+Shift+A` or the status-bar window-camera button, users currently go through:
1. Window freeze + region drag (or "Full window")
2. Step-2 annotation toolbar on the frozen overlay (region drag only; "Full window" already bypasses this)
3. A separate `capture-note` popover requiring an extra **Attach** click before the image enters the message composer.

That extra note-attachment phase feels confusing for fast window screenshots, whereas HTML/image preview card captures (`preview-region.js`) intentionally keep the capture-note workflow. Removing the note-attachment popover exclusively from window-camera capture makes screenshots land directly in the composer while keeping card capture untouched.

## Decisions

- **(6678) Keep Step-2 annotation toolbar; remove only the 2nd capture-note popover.** For dragged regions, keep the on-overlay pen/eraser/undo/redo/clear/adjust toolbar; clicking its completion button (or pressing `Enter`) attaches immediately to the pinned session's message composer without opening any note popover. Clicking "Full window" continues bypassing annotation and now attaches immediately as well.
  - *Rejected:* Removing Step-2 annotation alongside the note popover (immediate attach on drag-release) — rejected to preserve quick pen markup and region adjustment on window screenshots.
- **(6679) Scope instant-attach to all window-camera captures (shortcut + status-bar picker).** Both `Ctrl+Shift+A` / `Cmd+Shift+A` and the status-bar camera picker button converge on the same frozen-window overlay (`openFrozenOverlay`) and must behave consistently with instant attach. HTML/image preview card capture remains completely untouched.
  - *Rejected:* Restricting instant-attach to the keyboard shortcut only while keeping the note popup for the status-bar picker — rejected because two different behaviors on the identical frozen-window overlay would create fresh confusion.
- **(6683) Technical defaults & T0 standalone scope (Owner-confirmed):**
  - **Composer attachment & post-attach focus:** Attach via the existing empty-note capture path (`apply('', false)` -> `host.attach(spec{card: 'window', note: ''})` -> `addPreviewRegionCapture`), preserving the image-tray thumbnail, inline capture chip (`📷 · W×H`), and window/region DOM projection context without sending the message. Explicitly focus the pinned session's composer input (`#ctext`) after attach acknowledgement so the user can type immediately. Preserve existing optional post-attach note editing when clicking an attached capture chip (`wsc:capture-edit`).
    - *Rejected:* Plain clipboard-style image paste (`addFiles` without capture capsule) — rejected because it drops region/DOM context metadata.
  - **Annotation completion button label & 11-locale i18n:** Extend `AnnotationOverlayOptions` (`createAnnotationOverlay` in `capture-annotation-ui.ts`) with optional caller-provided completion button label/title overrides, defaulting to existing `js.capture.annotate.next` / `js.capture.annotate.next.title` so HTML/image card capture (`preview-region.js`) stays completely unchanged. For window-camera capture, pass Attach semantics (reusing `js.camera.note.attach` for the button label and adding a dedicated instant-attach tooltip key across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`, avoiding the stale "Continue to memo & attach (Enter)" wording).
  - **Failure handling without note popup:** Replace note-popup-embedded `refuse()` feedback (invisible once the popover is removed) with toast notifications reusing existing localized error keys (`js.camera.apply.toolarge`, `js.companion.messenger.action_timeout`, `js.camera.apply.unsupported`, `js.camera.apply.nosession`). On `no-session`, close the overlay and show the `nosession` toast. On recoverable failures (oversize > 10 MiB, 8-image tray cap / unsupported, or 4s ack timeout), show a toast and keep the frozen overlay with the user's current selection and annotations intact so the user can adjust the crop or retry without losing markup (Esc/X still cancels cleanly).
  - **Compatibility Tier & mockup:** Compatibility Tier `T0` — purely frontend + dashboard shell/bridge assets + 11-locale tooltip string; zero Electron IPC channel changes, zero Go HTTP/wire contract changes, zero persisted schema changes (`spec.note: ''` is already valid in `addPreviewRegionCapture` and `captureBlock`). Skip `/lead-mockup` because no new layout is introduced.

## Constraints

- **HTML/image preview card capture untouched:** Do not alter `preview-region.js`, `WsComposer.openCaptureNote`, or `BoardPopupComposer`'s `capture-note` mode; HTML/image card captures must retain their "Next" annotation button, capture-note popover, voice dictation, and `Ctrl+Shift+Enter` send-and-steer unchanged.
- **Keep shared i18n keys alive:** Do not delete `js.camera.note.title`, `js.camera.note.attach`, or other keys still referenced by attached capsule labels, post-attach chip click-to-edit (`wsc:capture-edit`), or other callers.
- **Accepted UX trade-off:** Popup-only voice dictation and popup-only `Ctrl+Shift+Enter` (attach + send-and-steer) are no longer offered during window capture because the popup is removed; users retain composer voice dictation and normal send/steer immediately after attach.
- **Frontend & testing contracts:** Follow `ai-docs/manuals/frontend-authoring.md` (rebuild embedded bundles via `node frontend/build.mjs --install`, verify via `npm run --prefix frontend verify`, check embedded assets via `generate-package-assets.py --check`, no new fixed-sleep waits) and `ai-docs/manuals/testing.md` (unified wait criteria).
- **Compatibility Tier:** `T0` (additive tooltip i18n key + client-side UI flow change only; no cross-version wire, IPC, or storage change).

## Phases

### Phase 1: Instant-attach window capture without note popover

**Goal:** Remove the capture-note popover from all window-camera captures (`Ctrl+Shift+A` / `Cmd+Shift+A` and status-bar camera picker) so completing Step-2 annotation or clicking "Full window" immediately attaches the capture to the pinned session's composer and focuses `#ctext`, while keeping HTML/image preview card capture unchanged.

**Scope & Behavior:**
1. **Annotation completion label customization (`agents-plugin-tool/frontend/src/lib/capture-annotation-ui.ts`):**
   - Add optional label/title override fields (e.g., `nextLabelKey` / `nextTitleKey` or pre-translated `nextLabel` / `nextTitle`) to `AnnotationOverlayOptions`.
   - Default to existing `js.capture.annotate.next` and `js.capture.annotate.next.title` when omitted so `preview-region.js` requires no edits and keeps "Next" / "Continue to memo & attach (Enter)".
   - `Enter` key handling continues invoking `onNext` regardless of label.
2. **Window-camera instant attach & recoverable error toasts (`agents-plugin-tool/frontend/src/lib/window-camera.ts`):**
   - In `openFrozenOverlay`, pass window-camera Attach button label (`js.camera.note.attach`) and the new instant-attach tooltip key to `createAnnotationOverlay`.
   - After `produce()` / `crop()` / `setResult()` succeeds (both from Step-2 annotation completion and from "Full window"), invoke `apply('', false)` directly instead of `noteOpen()`.
   - Remove the pre-attach capture-note popover invocation from the window-camera flow (do not open `host.openCaptureNote` during window capture).
   - Update failure handling in `apply()` / `attach()`:
     - `no-session`: close overlay and show `js.camera.apply.nosession` toast.
     - Recoverable failures (oversize > 10 MiB `js.camera.apply.toolarge`, attach timeout `js.companion.messenger.action_timeout`, `unsupported` / `invalid` such as 8-image cap `js.camera.apply.unsupported`): surface a toast notification via the host/toast callback and keep the frozen overlay, selection rect, and drawn annotations intact for adjustment or retry (never reopen a removed note popover, never silently swallow the error).
   - Ensure duplicate/re-entrant clicks while an attach ack is in flight remain guarded.
3. **Shell controller & frame bridge composer focus (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-controls.js`, `dashboard-shell-bridge.js`):**
   - Ensure the window-camera shell review host wires toast reporting for instant-attach failures (and clean up any now-unused window-only pre-attach note popup wiring if no other caller uses it, while leaving `WsComposer.openCaptureNote` and `BoardPopupComposer` intact).
   - In `frameCameraAttach` (or immediately upon successful `addPreviewRegionCapture` ack when `sendAndSteer` is false), explicitly focus the composer editor (`#ctext` / rich-editor backing) after the overlay closes/acks so the user can type immediately without clicking the composer first.
4. **11-locale i18n (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add the new instant-attach annotation completion tooltip key across all 11 locale tables (e.g., English: `"Attach to message (Enter)"`, Korean: `"메시지에 첨부 (Enter)"`, plus natural translations in all remaining locales) so `TestEveryEnglishKeyIsUsed` and all `internal/wsi18n` parity checks pass.
5. **Rebuild & tests:**
   - Rebuild generated frontend bundles (`node frontend/build.mjs --install`) and verify package assets (`python scripts/generate-package-assets.py --check`).
   - Update existing window-camera unit, shell, and browser tests (search `openCaptureNote`, `window-camera.test.ts`, `window-camera-shell.test.ts`, `shell-camera*.test.cjs`, `window-camera.browser.cjs`, `capture_*_browser_test.go`) to cover:
     - Shortcut (`Ctrl+Shift+A`) + region drag -> Step-2 annotation button shows Attach label/tooltip -> click or `Enter` attaches directly with `note: ''` without opening note popover, inserts capture capsule + tray image, does not send, and focuses `#ctext`.
     - Shortcut + "Full window" attaches immediately without annotation or note popover.
     - Status-bar camera picker button uses the same instant-attach path without note popover.
     - Recoverable failures (oversize > 10 MiB, unsupported/8-image cap, ack timeout) show a toast and preserve the frozen overlay + annotations for retry; `no-session` closes with toast.
     - Post-attach clicking the `📷` capture chip in the composer still opens note editing (`wsc:capture-edit`).
     - HTML/image preview card capture (`preview-region.js`) remains untouched (still shows "Next" annotation label and opens its capture-note popover).

**Verification:**
- `node agents-plugin-tool/frontend/build.mjs --install`
- `npm run --prefix agents-plugin-tool/frontend verify`
- `python scripts/generate-package-assets.py --check`
- `go test ./internal/wsi18n ./internal/frontendcontract ./internal/wspackage` (under `agents-plugin-tool`)
- Targeted window-camera & preview-region JS/browser tests (`window-camera.test.ts`, `window-camera-shell.test.ts`, `shell-camera*.test.cjs`, `capture_*_browser_test.go`)
- Visual/interactive check of the relabeled Step-2 annotation toolbar button ("Attach") and immediate composer attachment + focus (light/dark, confirming no note popover opens on window capture while HTML card capture keeps its note popover).
