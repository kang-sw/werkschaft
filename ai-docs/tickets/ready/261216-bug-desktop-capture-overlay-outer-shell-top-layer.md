---
title: "Ctrl+Shift+A 데스크톱 캡처·드로잉 오버레이를 아우터 셸 최상위 레이어로 이동"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b1fce6d7e903dfc6
sage-review-completeness-reviewed: b1fce6d7e903dfc6
---

# Move Desktop Ctrl+Shift+A Capture and Drawing Overlay to Outer Shell Top Layer

## Background

Desktop window capture (`Ctrl+Shift+A` / `Cmd+Shift+A`) is orchestrated by Electron main (`agents-plugin-tool/desktop/electron/window-camera.cjs#L17-L21; capture entry #L250; readback #L316-L348`) and the outer dashboard shell (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-controls.js#L79-L88; #L116-L141`; `agents-plugin-tool/frontend/src/lib/window-camera.ts:389, 422`), which captures the **full outer window** (`webContents.capturePage()`).

However, `host.deliver` forwards `camera-frozen` into the pinned session iframe (`dashboard-shell-controls.js#L79-L86`, `dashboard-shell-bridge.js#L652-L687`), where `openFrozenOverlay` (`window-camera.ts#L512-L525; #L979`) mounts an ordinary `<div role="dialog">` on the iframe's `document.body`. Because the iframe container `.frames` stops `26px` above the bottom (`bottom: var(--botbar-h, 26px)`, `dashboard-ide-shell.css#L63-L68`), mounting the review overlay inside the iframe causes four structural defects:

1. **Bottom shell bar remnants and double bottom bar:** The iframe overlay cannot cover the outer shell's live 26px bottom bar while the captured full-window PNG already contains that bar.
2. **Reported preview blur during `contain` downscaling.** Fitting a full-window screenshot into a 26px-shorter iframe (`window-camera.ts#L619-L628`, `dashboard-ide-shell.css#L908`) forces fractional downscaling.
3. **Stacking below outer-shell modals:** The settings dialog (`dashboard-shell-host.js#L204`) uses the outer document's top layer (`showModal()`), so raising CSS `z-index` inside the iframe cannot place the overlay above it.
4. **Coupled UI/attachment boundary:** `ComposerLike` (`window-camera.ts:488`) mixes `openCaptureNote()` UI rendering with synchronous `addPreviewRegionCapture()` draft insertion (`dashboard-composer-selections.js:640-681`), tying review UI directly to the iframe document.

## Decisions

- **Owner direction `(5302)=a` & ODQ `(5360)`–`(5362)` confirmed (2026-12-16 20:53 KST):**
  - Move the `Ctrl+Shift+A` capture and drawing overlay structurally from the inner session iframe to the outer shell's topmost layer (not CSS/z-index workarounds inside the iframe) as standalone bug ticket `261216-bug-desktop-capture-overlay-outer-shell-top-layer`.
  - **Compatibility tier (`(5360)`):** **T0 transparent** — preserve Electron main/preload `ws:window-camera:capture` / `cancel` IPC contracts; only dashboard shell frontend assets and shell↔iframe `postMessage` review/attachment handoff change within the same served daemon bundle.
  - **Outer `<dialog showModal()>` host & guarded attachment ack (`(5361)`):** Host both the capture/drawing overlay and capture-note UI inside an outer-shell full-viewport `<dialog showModal()>` (resetting default margins/borders/padding/max-sizing and wiring into `dashboard-desktop-caps.js:116` modal tracking), and replace `camera-frozen` iframe overlay mounting with a guarded shell→pinned-frame attachment request/ack message (`{captureId, requestId, rid, gen, spec}` → `{ok, reason}`) validated in `shell.js:171` and `dashboard-shell-bridge.js:694`, keeping existing Desktop-only live-session-composer scope (whiteboard direct insertion and clipboard output remain out of scope).
    - *Rejected:* Outer `<div>` overlay (cannot stack above existing outer `showModal()` top-layer dialogs) or calling iframe `openCaptureNote()` (renders behind the top layer in an inert iframe).
  - **Concurrent outer-shell modal policy (`(5362)=a`):** Defer or block new outer-shell modal opens (e.g., settings or search) while capture review is active, restoring prior focus/modal state cleanly on capture close.
    - *Rejected:* Auto-cancelling capture review when another outer modal opens (`(5362)` option b — risks accidental loss of in-progress crop/annotations).

  - **Bounded, idempotent attachment (`(5366)`).** Bound the acknowledgement wait and reuse one request ID when retrying the same Apply in the pinned generation. A completed request returns its saved result. Each successful composer call creates a fresh image and capsule key (`dashboard-composer-selections.js:657-683`).
    - *Rejected:* An indefinite wait can strand native suppression. Retrying with a new ID after a lost reply can duplicate the capture.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Follow `ai-docs/manuals/live-ui-workflow.md` (TypeScript source edits require `npm run build`; Trap 4 identifies non-live surfaces requiring a Go rebuild and daemon reload, `ai-docs/manuals/live-ui-workflow.md#L88-L103`).
- Follow `ai-docs/manuals/frontend-authoring.md` (TypeScript strictness, clean lifecycle/Blob URL cleanup, shared wait helpers, regression gates).
- Follow `ai-docs/manuals/dashboard-style.md` (tonal borderless surface tokens for overlay chrome and note dialog).
- Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`; no `page.waitForTimeout` sleeps).
- Follow `ai-docs/manuals/performance.md` and `ai-docs/manuals/release-compatibility.md` (keep Electron preload/main IPC backward-compatible where possible; T0).
- Follow `ai-docs/manuals/shipped-surface-boundary.md`.
- Keep coordinate mapping strictly in the **captured target's** coordinate system (`window-camera.ts#L629-L635`) so both same-window (full 1:1 viewport without 26px shrink) and different-sized secondary-window captures export exact crops.

## Prior Decisions

- f0437b6dcc (2026-12-14, commit): "Shared session creation/watchers (begin) and collect(s) avoid duplicating invalidation lists across arm and capture; T0 arm/list/cancel/onEvent/onCollect contracts stay unchanged" — bearing: constrains
- 73a11c7b0f (2026-12-12, commit): "Fit and crop use the PNG natural size against the viewport because Electron capturePage PNGs equal viewport x devicePixelRatio" — bearing: constrains
- 23fd703900 (2026-12-16, commit): "Preserved all existing routine develop fast-verification-first and browser-tag policies." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names frontend/src/lib/window-camera.ts and internal/wsdashboard/assets shell, bridge, schema and CSS files under agents-plugin-tool/. |
| scope.surface | cross-module | Electron capture controller, shell document and session iframe exchange capture state; native IPC is preserved. |
| scope.new_public_symbol | no | Phase 1 adds internal shell/frame messages; no external API addition specified. |
| scope.new_type_contract | yes | Phase 1 request and reply schemas add captureId/requestId correlation and asynchronous attachment acknowledgement. |
| scope.test_surface | existing | Existing window-camera.test.ts, window-camera-shell.test.ts, shell_camera_shortcut_test.go and window_camera_browser_test.go. |
| complexity.reuse_points | confirmed | openFrozenOverlay, shCamAlive, composer.addPreviewRegionCapture and desktop modal tracking exist at the cited anchors. |
| complexity.side_effect_risk | moderate | Moving review to the outer top layer changes focus, modality and capture cleanup across documents. |
| risk.correctness | high | Pinned receiver generations, bounded acknowledgement, duplicate-free retry and crop geometry must remain correct through cancellation and session changes. |
| risk.fit | moderate | Shared overlay currently requires synchronous ComposerLike attachment and iframe capture-note rendering. |
| risk.test | high | Chromium and opt-in Electron fixtures must verify top-layer hit testing and DPR/zoom geometry. |
| risk.security_or_contract | moderate | New postMessage attachment transfer requires origin/source validation and stale receiver rejection while preserving native IPC. |

## Phases

### Phase 1: Outer-Shell Top-Layer Capture Overlay, Guarded Frame Attachment Handoff, and Acceptance Tests

#### Goals

1. **Outer-shell top-layer review host (`frontend/src/lib/window-camera.ts`, `internal/wsdashboard/assets/dashboard-shell-controls.js`, `dashboard-ide-shell.css`, `dashboard-desktop-caps.js`):**
   - Mount `openFrozenOverlay` in the outer shell document using a full-viewport `<dialog showModal()>` (`margin: 0; padding: 0; border: 0; max-width: none; max-height: none; width: 100vw; height: 100vh`) covering the shell bottom bar and stacking above already-open outer `showModal()` popups (settings, companion, search).
   - Integrate with `dashboard-desktop-caps.js:116` Linux titlebar modal tracking and defer or block new outer-shell modal opens while capture review is active, restoring prior focus/modal state cleanly on capture close (per `(5362)=a`).
   - Keep both drawing controls and the shared capture-note UI inside the outer `<dialog>` so neither is hidden behind the top layer or trapped in an inert iframe.
   - Maintain `{rid, ent, gen}` receiver pinning and `shCamAlive` liveness checks throughout review and Apply, preserving native `cancel(id)`, native browser-card suppression release, Blob URL revocation, focus restoration, and Escape/annotation keyboard handling in the outer dialog.
   - Preserve exact captured-target coordinate mapping (`window-camera.ts#L629-L635`) for both same-window captures (eliminating the 26px contain shrink/blur and double bottom bar) and secondary-window captures.
2. **Decoupled, validated attachment handoff (`dashboard-shell-controls.js`, `dashboard-shell-bridge.js`, `shell.js`):**
   - Separate capture-note UI from `ComposerLike` (`window-camera.ts:488`); remove iframe-side `camera-frozen` overlay mounting in `dashboard-shell-bridge.js#L652-L687`.
   - Add a validated shell→pinned-frame attachment request/reply schema in `shell.js:171` and origin/source-validated handler in `dashboard-shell-bridge.js:694`:
     - Request: `{captureId, requestId, rid, gen, spec}` (PNG Blob, rect, context, projection, note text)
     - Reply: `{captureId, requestId, ok, reason}`
   - On Apply, await a validated success acknowledgement from the pinned frame before reporting success and closing review. Keep the 10 MiB check, stale-recipient rejection and explicit refusal feedback. Bound the wait so a missing reply returns control with retry and cancel available. Ensure cancellation or teardown releases native capture and suppression even if no acknowledgement arrives.
   - For the same Apply, retry the same `{captureId, requestId, rid, gen}` and payload. Validate the source, origin and pinned generation before replaying a completed result. Deduplicate within that generation so only one successful `composer.addPreviewRegionCapture` call inserts the image, capsule and draft. Ignore late replies for closed or superseded requests. Keep result tracking bounded and release it on generation teardown.
3. **Unit, Chromium browser, and Electron acceptance tests:**
   - Update unit suites (`frontend/src/lib/window-camera.test.ts`, `frontend/src/lib/window-camera-shell.test.ts`) for outer `<dialog showModal()>` host, local capture-note UI, and async attachment ack/rejection/stale-receiver paths.
   - Test explicit rejection, a lost acknowledgement after successful insertion, and a late acknowledgement separately. Verify a bounded wait, one image and one capsule after retry, no stale completion of another request, and native suppression release on cancel or close.
   - Update Chromium browser tests (`internal/wsdashboard/window_camera_browser_test.go`, `shell_camera_shortcut_test.go`) and Electron acceptance (`desktop/test/acceptance/window-camera.electron.cjs`, `desktop/test/window-camera.test.cjs`, `internal/wsdashboard/window_camera_electron_browser_test.go`) to assert outer-shell top-layer mounting instead of `iframe.sframe.on`, covering:
     - Full outer viewport coverage (zero uncovered 26px bottom bar, 1:1 same-window preview geometry, DPR/zoom coordinate fidelity).
     - Top-layer precedence and hit-testing over an open outer `showModal()` settings dialog.
     - Shortcut entry from session iframe, outer shell controls, and settings modal; Escape/annotation focus handling; attachment ack + stale-recipient rejection.

#### Verification

- From `agents-plugin-tool/frontend/`: `npm run build` and `npm test` (including `window-camera.test.ts` and `window-camera-shell.test.ts`).
- From `agents-plugin-tool/desktop/`: run `node --test test/window-camera.test.cjs` for Electron unit tests.
- From `agents-plugin-tool/`:
  - `go test -race -count=1 ./internal/wsdashboard -run 'TestShellCameraShortcut|TestWindowCamera'`
  - Browser lane (`//go:build browser` with `WS_PLAYWRIGHT_MODULE`, `NODE_PATH`, `PLAYWRIGHT_BROWSERS_PATH`): `TestWindowCameraBrowser`.
  - For local Electron acceptance when available, run `WS_ELECTRON_ACCEPTANCE=1 go test -tags browser -count=1 -timeout 6m ./internal/wsdashboard -run '^TestWindowCameraElectronAcceptance$' -v` after the frontend build and Desktop dependency install (`window_camera_electron_browser_test.go:27-36`).
  - Run `go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`.
