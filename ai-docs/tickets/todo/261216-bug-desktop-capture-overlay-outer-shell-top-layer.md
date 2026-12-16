---
title: "Ctrl+Shift+A 데스크톱 캡처·드로잉 오버레이를 아우터 셸 최상위 레이어로 이동"
---

# Move Desktop Ctrl+Shift+A Capture and Drawing Overlay to Outer Shell Top Layer

## Background

Desktop window capture (`Ctrl+Shift+A` / `Cmd+Shift+A`) is orchestrated by Electron main (`agents-plugin-tool/desktop/electron/window-camera.cjs:17, 262, 316-348`) and the outer dashboard shell (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-controls.js:79, 116-141`; `agents-plugin-tool/frontend/src/lib/window-camera.ts:389, 422`), which captures the **full outer window** (`webContents.capturePage()`).

However, `host.deliver` forwards `camera-frozen` into the pinned session iframe (`dashboard-shell-controls.js:79`, `dashboard-shell-bridge.js:652-677`), where `openFrozenOverlay` (`window-camera.ts:521, 979`) mounts an ordinary `<div role="dialog">` on the iframe's `document.body`. Because the iframe container `.frames` stops `26px` above the bottom (`bottom: var(--botbar-h, 26px)`, `dashboard-ide-shell.css:62, 88`), mounting the review overlay inside the iframe causes four structural defects:

1. **Bottom shell bar remnants and double bottom bar:** The iframe overlay cannot cover the outer shell's live 26px bottom bar while the captured full-window PNG already contains that bar.
2. **`contain` downscale preview blur:** Fitting a full-window screenshot into a 26px-shorter iframe (`window-camera.ts:619`, `dashboard-ide-shell.css:902`) forces fractional downscaling.
3. **Stacking below outer-shell modals:** Outer settings (`dashboard-shell-host.js:204`), companion, and search popups use the outer document's top layer (`showModal()`), so raising CSS `z-index` inside an inner iframe can never stack the capture overlay above them.
4. **Coupled UI/attachment boundary:** `ComposerLike` (`window-camera.ts:488`) mixes `openCaptureNote()` UI rendering with synchronous `addPreviewRegionCapture()` draft insertion (`dashboard-composer-selections.js:640-681`), tying review UI directly to the iframe document.

## Decisions

- **Owner direction `(5302)=a` (2026-12-16):** Move the `Ctrl+Shift+A` capture and drawing overlay structurally from the inner session iframe to the outer shell's topmost layer (not CSS/z-index workarounds inside the iframe).

## Open Decision Queue

Last ID: (5362)

- (5360) [open] [announced] Standalone bug ticket stem `261216-bug-desktop-capture-overlay-outer-shell-top-layer` (`todo/` -> `ready/` on settle) with T0 transparent compatibility tier (preserving Electron IPC `ws:window-camera:capture` / `cancel` and preload contracts).
  Citation: `AGENTS.md` `### Compatibility Tiers` and `ai-docs/manuals/release-compatibility.md` — Electron main/preload capture IPC stays unchanged; only dashboard shell frontend assets and shell↔iframe `postMessage` review/attachment handoff change within the same served daemon bundle.
- (5361) [open] [technical] Host the capture/drawing overlay AND capture-note UI inside an outer-shell full-viewport `<dialog showModal()>` (resetting default margins/borders/padding/max-sizing and wiring into `dashboard-desktop-caps.js:116` modal tracking), and replace `camera-frozen` iframe overlay mounting with a guarded shell→pinned-frame attachment request/ack message (`{captureId, requestId, rid, gen, spec}` → `{ok, reason}`) validated in `shell.js:171` and `dashboard-shell-bridge.js:694`, keeping existing Desktop-only live-session-composer scope (whiteboard direct insertion and clipboard output remain out of scope).
  Outer `<dialog showModal()>` + async attachment ack over an outer `<div>` overlay or calling iframe `openCaptureNote()` - only `<dialog showModal()>` sits in the browser top layer above existing outer `showModal()` dialogs (settings/companion/search), keeping capture-note UI inside the outer dialog prevents it from rendering behind the top layer in an inert iframe, and awaiting validated `{ok, reason}` from the pinned `{rid, ent, gen}` receiver before closing/cancelling native review preserves the 10 MiB limit, stale-recipient rejection, and retry/refusal semantics (`window-camera.ts:900`).
- (5362) [open] [policy] If another outer-shell modal (e.g., settings or search) attempts to open while capture review is active, how should capture review behave?
  Context: Opening capture's `<dialog showModal()>` last stacks it above already-open outer dialogs, but HTML top-layer stacking places any *subsequently* opened `showModal()` dialog on top of earlier ones regardless of CSS `z-index`.
  Options:
  - a: Defer or block new outer-shell modal opens while capture review is active (restoring prior focus/modal state cleanly on capture close). (Recommended)
  - b: Auto-cancel capture review and release focus when another outer modal opens.
  Recommendation: a — prevents accidental loss of an in-progress crop/annotation if an async modal trigger fires during review.

## Constraints

- Follow `ai-docs/manuals/live-ui-workflow.md` (note TypeScript source edits under `frontend/src/` require `npm run build` + Go embedded asset refresh per Trap 4).
- Follow `ai-docs/manuals/frontend-authoring.md` (TypeScript strictness, clean lifecycle/Blob URL cleanup, shared wait helpers, regression gates).
- Follow `ai-docs/manuals/dashboard-style.md` (tonal borderless surface tokens for overlay chrome and note dialog).
- Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`; no `page.waitForTimeout` sleeps).
- Follow `ai-docs/manuals/performance.md` and `ai-docs/manuals/release-compatibility.md` (keep Electron preload/main IPC backward-compatible where possible; T0).
- Follow `ai-docs/manuals/shipped-surface-boundary.md`.
- Keep coordinate mapping strictly in the **captured target's** coordinate system (`window-camera.ts:631`) so both same-window (full 1:1 viewport without 26px shrink) and different-sized secondary-window captures export exact crops.

## Phases

### Phase 1: Outer-Shell Top-Layer Capture Overlay, Guarded Frame Attachment Handoff, and Acceptance Tests

#### Goals

1. **Outer-shell top-layer review host (`frontend/src/lib/window-camera.ts`, `internal/wsdashboard/assets/dashboard-shell-controls.js`, `dashboard-ide-shell.css`, `dashboard-desktop-caps.js`):**
   - Mount `openFrozenOverlay` in the outer shell document using a full-viewport `<dialog showModal()>` (`margin: 0; padding: 0; border: 0; max-width: none; max-height: none; width: 100vw; height: 100vh`) covering the shell bottom bar and stacking above already-open outer `showModal()` popups (settings, companion, search).
   - Integrate with `dashboard-desktop-caps.js:116` Linux titlebar modal tracking and apply the settled concurrent-modal policy (`(5362)`).
   - Keep both drawing controls and the shared capture-note UI inside the outer `<dialog>` so neither is hidden behind the top layer or trapped in an inert iframe.
   - Maintain `{rid, ent, gen}` receiver pinning and `shCamAlive` liveness checks throughout review and Apply, preserving native `cancel(id)`, native browser-card suppression release, Blob URL revocation, focus restoration, and Escape/annotation keyboard handling in the outer dialog.
   - Preserve exact captured-target coordinate mapping (`window-camera.ts:631`) for both same-window captures (eliminating the 26px contain shrink/blur and double bottom bar) and secondary-window captures.
2. **Decoupled, validated attachment handoff (`dashboard-shell-controls.js`, `dashboard-shell-bridge.js`, `shell.js`):**
   - Separate capture-note UI from `ComposerLike` (`window-camera.ts:488`); remove iframe-side `camera-frozen` overlay mounting in `dashboard-shell-bridge.js:652-677`.
   - Add a validated shell→pinned-frame attachment request/reply schema in `shell.js:171` and origin/source-validated handler in `dashboard-shell-bridge.js:694`:
     - Request: `{captureId, requestId, rid, gen, spec}` (PNG Blob, rect, context, projection, note text)
     - Reply: `{captureId, requestId, ok, reason}`
   - On Apply, await the pinned frame's `{ok, reason}` acknowledgement (calling `composer.addPreviewRegionCapture` -> `addFiles` + draft save) before closing the overlay and releasing native capture; retain 10 MiB validation, stale-recipient/generation rejection, and retry/error feedback on failure.
3. **Unit, Chromium browser, and Electron acceptance tests:**
   - Update unit suites (`frontend/src/lib/window-camera.test.ts`, `frontend/src/lib/window-camera-shell.test.ts`) for outer `<dialog showModal()>` host, local capture-note UI, and async attachment ack/rejection/stale-receiver paths.
   - Update Chromium browser tests (`internal/wsdashboard/window_camera_browser_test.go`, `shell_camera_shortcut_test.go`) and Electron acceptance (`desktop/test/acceptance/window-camera.electron.cjs`, `desktop/test/window-camera.test.cjs`, `internal/wsdashboard/window_camera_electron_browser_test.go`) to assert outer-shell top-layer mounting instead of `iframe.sframe.on`, covering:
     - Full outer viewport coverage (zero uncovered 26px bottom bar, 1:1 same-window preview geometry, DPR/zoom coordinate fidelity).
     - Top-layer precedence and hit-testing over an open outer `showModal()` settings dialog.
     - Shortcut entry from session iframe, outer shell controls, and settings modal; Escape/annotation focus handling; attachment ack + stale-recipient rejection.

#### Verification

- From `agents-plugin-tool/frontend/`: `npm run build` and `npm test` (including `window-camera.test.ts` and `window-camera-shell.test.ts`).
- From `agents-plugin-tool/desktop/`: run `desktop/test/window-camera.test.cjs` (and Electron acceptance if available locally).
- From `agents-plugin-tool/`:
  - `go test -race -count=1 ./internal/wsdashboard -run 'TestShellCameraShortcut|TestWindowCamera'`
  - Browser lane (`//go:build browser` with `WS_PLAYWRIGHT_MODULE`, `NODE_PATH`, `PLAYWRIGHT_BROWSERS_PATH`): `TestWindowCameraBrowser`.
  - Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
