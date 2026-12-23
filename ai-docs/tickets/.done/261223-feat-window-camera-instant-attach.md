---
title: 창 캡처 노트 팝업 제거 및 메시지 즉시 첨부
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: bb508ed9b9c16525
sage-review-design-reviewed: bb508ed9b9c16525
completed: 2026-12-23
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

- **(6720) Preserve unchanged capture result and request identity across completion retries (technical, auto-confirmed from autonomous design issue).** Reuse the existing result and attach request when selection/annotations are unchanged after a lost acknowledgement, for both annotation completion and Full window; invalidate them only on a real capture mutation. This preserves existing receiver deduplication and first-success-only draft insertion.
  - *Rejected:* Re-running `produce()` unconditionally on retry, which clears `retry` and creates a new Blob/request identity (`window-camera.ts:813-852`), risking duplicate insertion.
- **(6721) Show recoverable-error notifications in the capture modal visible layer (technical, auto-confirmed from autonomous design issue).** Render failure notifications inside the active capture modal while preserving overlay and annotations; after overlay closure, use the normal shell toast for `no-session`.
  - *Rejected:* Relying solely on the existing `shCamToast` body-mounted toast stack while the fullscreen modal remains open: `toast.js:32-40` appends under `document.body`, below the modal top layer.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **HTML/image preview card capture untouched:** Do not alter `preview-region.js`, `WsComposer.openCaptureNote`, or `BoardPopupComposer`'s `capture-note` mode; HTML/image card captures must retain their "Next" annotation button, capture-note popover, voice dictation, and `Ctrl+Shift+Enter` send-and-steer unchanged.
- **Keep shared i18n keys alive:** Do not delete `js.camera.note.title`, `js.camera.note.attach`, or other keys still referenced by attached capsule labels, post-attach chip click-to-edit (`wsc:capture-edit`), or other callers.
- **Accepted UX trade-off:** Popup-only voice dictation and popup-only `Ctrl+Shift+Enter` (attach + send-and-steer) are no longer offered during window capture because the popup is removed; users retain composer voice dictation and normal send/steer immediately after attach.
- **Frontend & testing contracts:** Follow `ai-docs/manuals/frontend-authoring.md` (rebuild embedded bundles via `node frontend/build.mjs --install`, verify via `npm run --prefix frontend verify`, check embedded assets via `python scripts/generate-package-assets.py --check` from `agents-plugin-tool/` (generator: `agents-plugin-tool/scripts/generate-package-assets.py`), no new fixed-sleep waits) and `ai-docs/manuals/testing.md` (unified wait criteria).
- **Compatibility Tier:** `T0` (additive tooltip i18n key + client-side UI flow change only; no cross-version wire, IPC, or storage change).

## Prior Decisions

- 2da94199 (2026-12-17, commit): "Isolated layer.close(), layer.remove(), and restoreFocus() in close() so an exception during teardown or focus restoration cannot prevent URL.revokeObjectURL or o.onClose() native capture release." — bearing: constrains
- 5c919688 (2026-12-17, commit): "Only the first successful insertion can flush a draft." — bearing: constrains
- 261216-bug-desktop-capture-overlay-outer-shell-top-layer (2026-12-17, Result): "Apply validates the pinned document, receiver and generation before insertion." — bearing: constrains
- 261214-feat-capture-shared-drawing-annotation (2026-12-14, Decisions): "`(3947)` **Full-window attach bypasses Step 2 (announced):**" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names window-camera.ts, capture-annotation-ui.ts, dashboard-shell-controls.js, dashboard-shell-bridge.js, 11 locale JSON tables and existing tests. |
| scope.surface | cross-module | Shared annotation options are consumed by window-camera.ts and preview-region.js; shell/frame attach bridges the pinned receiver. |
| scope.new_public_symbol | no | No new public entry point planned; extend existing AnnotationOverlayOptions and reuse createAnnotationOverlay. |
| scope.new_type_contract | yes | Optional completion label/title overrides extend exported AnnotationOverlayOptions in agents-plugin-tool/frontend/src/lib/capture-annotation-ui.ts#L38-L46. |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/lib/window-camera.test.ts; window-camera-shell.test.ts; agents-plugin-tool/internal/wsdashboard/window_camera_browser_test.go; preview_region_browser_test.go. |
| complexity.reuse_points | confirmed | apply/attach/requestFor at agents-plugin-tool/frontend/src/lib/window-camera.ts#L962-L1024; existing shell toast callback at agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-controls.js#L119-L121. |
| complexity.side_effect_risk | moderate | Successful insertion mutates composer draft/tray; overlay teardown restores focus and releases native capture resources. |
| risk.correctness | high | Retry identity, stale pinned receiver validation and overlay teardown/focus ordering must survive lost acknowledgements and repeated completion. |
| risk.fit | moderate | Shared annotation UI must accept window-only Attach semantics while preserving preview-region.js defaults and capture-note editing. |
| risk.test | moderate | Existing unit/shell/browser surfaces need updated success, retry, focus and unchanged card-capture coverage; browser tests require the browser tag. |
| risk.security_or_contract | moderate | Preserve pinned document/receiver/generation checks in agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-bridge.js#L780-L807; no new IPC, HTTP or persisted contract is planned. |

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
   - After `produce()` / `crop()` / `setResult()` succeeds (both from Step-2 annotation completion and from "Full window"), invoke `apply('', false)` directly instead of `noteOpen()`. Completion retries for an unchanged capture must reuse the current result and request identity rather than unconditionally calling `produce()` again (decision 6720).
   - Remove the pre-attach capture-note popover invocation from the window-camera flow (do not open `host.openCaptureNote` during window capture).
   - Update failure handling in `apply()` / `attach()`:
     - `no-session`: close overlay and show `js.camera.apply.nosession` toast.
     - Recoverable failures (oversize > 10 MiB `js.camera.apply.toolarge`, attach timeout `js.companion.messenger.action_timeout`, `unsupported` / `invalid` such as the shared 8-attachment image/text cap (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-images.js#L258-L261`) `js.camera.apply.unsupported`): surface a toast notification in the active capture modal visible layer (decision 6721) and keep the frozen overlay, selection rect, and drawn annotations intact for adjustment or retry (never reopen a removed note popover, never silently swallow the error).
   - Ensure duplicate/re-entrant clicks while an attach ack is in flight remain guarded. After a lost acknowledgement, both annotation completion and Full window must reuse the same unchanged capture result/request; selection or annotation mutations invalidate it so a changed crop is never sent with stale identity.
3. **Shell controller & frame bridge composer focus (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-controls.js`, `dashboard-shell-bridge.js`):**
   - Adapt failure reporting so recoverable-error notifications render in the active capture modal visible layer; the already-wired `toast: shCamToast` callback (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-controls.js#L119-L121`) alone mounts under `document.body` and cannot provide visible feedback above the modal. Reuse the normal shell toast after overlay closure for `no-session` (and clean up any now-unused window-only pre-attach note popup wiring if no other caller uses it, while leaving `WsComposer.openCaptureNote` and `BoardPopupComposer` intact).
   - In `frameCameraAttach` (or immediately upon successful `addPreviewRegionCapture` ack when `sendAndSteer` is false), explicitly focus the composer editor (`#ctext` / rich-editor backing) after the overlay closes/acks so the user can type immediately without clicking the composer first.
4. **11-locale i18n (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add the new instant-attach annotation completion tooltip key across all 11 locale tables (e.g., English: `"Attach to message (Enter)"`, Korean: `"메시지에 첨부 (Enter)"`, plus natural translations in all remaining locales) so `TestEveryEnglishKeyIsUsed` and all `internal/wsi18n` parity checks pass.
5. **Rebuild & tests:**
   - From `agents-plugin-tool/`, rebuild generated frontend bundles (`node frontend/build.mjs --install`) and verify package assets (`python scripts/generate-package-assets.py --check`; generator: `agents-plugin-tool/scripts/generate-package-assets.py`).
   - Update existing window-camera unit, shell, and browser tests (search `openCaptureNote`, `window-camera.test.ts`, `window-camera-shell.test.ts`, `shell-camera*.test.cjs`, `window-camera.browser.cjs`, `window_camera_browser_test.go`, `preview_region_browser_test.go`; browser wrappers are under `agents-plugin-tool/internal/wsdashboard/`, while `capture_*_browser_test.go` covers companion capture) to cover:
     - Shortcut (`Ctrl+Shift+A`) + region drag -> Step-2 annotation button shows Attach label/tooltip -> click or `Enter` attaches directly with `note: ''` without opening note popover, inserts capture capsule + tray image, does not send, and focuses `#ctext`.
     - Shortcut + "Full window" attaches immediately without annotation or note popover.
     - Status-bar camera picker button uses the same instant-attach path without note popover.
     - Recoverable failures (oversize > 10 MiB, unsupported/8-image cap, ack timeout) show a visible notification above/within the active modal and preserve the frozen overlay + annotations for retry; `no-session` closes with toast. Verify actual notification visibility while the modal remains open and during retry.
     - Lost-ack retries through both Step-2 completion and Full window reuse the existing unchanged capture result/request identity and insert exactly one capsule/tray image; mutations invalidate that identity and preserve stale-receiver guards.
     - Post-attach clicking the `📷` capture chip in the composer still opens note editing (`wsc:capture-edit`).
     - HTML/image preview card capture (`preview-region.js`) remains untouched (still shows "Next" annotation label and opens its capture-note popover).

**Verification:**
- `node agents-plugin-tool/frontend/build.mjs --install`
- `npm run --prefix agents-plugin-tool/frontend verify`
- `python agents-plugin-tool/scripts/generate-package-assets.py --check` (from repository root; generator supports `--check` at `agents-plugin-tool/scripts/generate-package-assets.py#L229-L232`)
- `go test ./internal/wsi18n ./internal/frontendcontract ./internal/wspackage` (under `agents-plugin-tool`)
- Targeted window-camera & preview-region JS/browser tests (`window-camera.test.ts`, `window-camera-shell.test.ts`, `shell-camera*.test.cjs`, `window_camera_browser_test.go`, `preview_region_browser_test.go` under `agents-plugin-tool/internal/wsdashboard/`)
- Visual/interactive check of the relabeled Step-2 annotation toolbar button ("Attach") and immediate composer attachment + focus, including recoverable-error notification visibility inside the open modal and on retry (light/dark, confirming no note popover opens on window capture while HTML card capture keeps its note popover).

### Result (0dbf0703) - 2026-12-23

Implemented instant-attach for all window-camera captures (shortcut `Ctrl+Shift+A`/`Cmd+Shift+A` and status-bar camera picker) across commits `4f8c9b6b` and `0dbf0703` (`2e42bd83..0dbf0703`):

- **Annotation completion customization (`agents-plugin-tool/frontend/src/lib/capture-annotation-ui.ts`):** Added optional `nextLabel` / `nextTitle` overrides to `AnnotationOverlayOptions` (defaulting to `js.capture.annotate.next` / `js.capture.annotate.next.title` so `preview-region.js` stays unchanged) and extended `setProducing(true)` to disable all toolbar buttons, guard pointer drawing, and consume `Ctrl/Cmd+Z/Y` without mutating strokes while keeping `Escape` active.
- **Window-camera instant attach, retry identity, and top-layer modal alerts (`agents-plugin-tool/frontend/src/lib/window-camera.ts`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ide-shell.css`):** Passed `js.camera.note.attach` and `js.camera.annotate.attach.title` to `createAnnotationOverlay`, removed the pre-attach capture-note popover from window capture, preserved unchanged crop result and `requestId` across recoverable timeout retries for both Step-2 and Full window (Decision 6720), rendered recoverable failures (`toolarge`, `action_timeout`, `unsupported`/8-image cap) inside the open top-layer `dialog.wcam-layer` via a styled `.wcam-feedback[role="alert"]` pill with modal focus restoration for keyboard retry (Decision 6721), and skipped opener focus restoration on `reason === "applied"`.
- **Shell composer focus & cleanup (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-controls.js`):** Removed unused window-camera pre-attach `BoardPopupComposer` wiring from `shCamReview` while leaving `WsComposer.openCaptureNote`, `BoardPopupComposer`, and `preview-region.js` untouched, and focused the pinned session iframe and `#ctext` composer after `dialog.wcam-layer` closes on `reason === "applied"` (when `sendAndSteer` is false).
- **11-locale i18n (`agents-plugin-tool/internal/wsi18n/tables/*.json`, `agents-plugin-tool/internal/wsi18n/keys_test.go`):** Added `js.camera.annotate.attach.title` across all 11 locale tables and retained retired keys `js.camera.note.{reselect,thumb,to}` in the T0 compatibility switch.
- **Tests & verification:** Updated `capture-annotation.test.ts`, `window-camera.test.ts`, `shell-camera-shortcut.test.cjs`, `window-camera.browser.cjs`, and `desktop/test/acceptance/window-camera.electron.cjs`. Passed `node agents-plugin-tool/frontend/build.mjs --install` (99 bundles), `npm run --prefix agents-plugin-tool/frontend verify` (exit 0), `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, `go test ./internal/wsi18n ./internal/frontendcontract ./internal/wspackage`, full 19/19 `TestWindowCameraBrowser` (plus 6 affected scenarios re-verified after Round 1 repair), and light/dark Chromium visual screenshot inspection. Pre-existing `TestPreviewRegionBrowser` `/api/config/snapshot` HTTP 500 in `startGalleryFixture` (disjoint from this diff; all capture/annotation/note-popover assertions before end-of-test console-error check passed) was left untouched per lead guidance.
- **Review:** Full 4-lens independent `read-only` `:large` review (`code-review-fit`, `code-review-performance`, `code-review-test`, `code-review-correctness` R1 + R2) cleared cleanly over `2e42bd83..0dbf0703`.
