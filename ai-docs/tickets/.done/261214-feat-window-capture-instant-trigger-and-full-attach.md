---
title: 데스크톱 창 캡처 즉시 실행(상시 Ctrl+Shift+A · 팝업 클릭) 및 전체 창 바로 첨부
related:
  261212-feat-desktop-status-camera: extends the Electron Desktop window camera flow, superseding two-step-only arming Decision (07) and idle-only shortcut Decision (17) for app-owned Electron windows
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 2d05177e06a18435
completed: 2026-12-14
---

# Electron Desktop window capture instant trigger and full-window attach

## Background

In Electron Desktop (`capture.window.v1`), the status-bar `#camera` button (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:156`) currently requires a mandatory two-step flow: opening `#wcam-pop` (`agents-plugin-tool/frontend/src/lib/window-camera.ts:244-251`), clicking a `.wcam-opt` window entry to `arm()` that window (`window-camera.ts:320`) for up to 120 s (`ARM_MS`), and then pressing `Ctrl+Shift+A` (`⌘⇧A` on macOS) via a temporary `before-input-event` listener attached only while armed (`agents-plugin-tool/desktop/electron/window-camera.cjs:208`).

Once `openFrozenOverlay()` (`window-camera.ts:454-846`) displays the frozen screenshot, users must also drag a crop rectangle (`MIN_SELECTION = 4`) before reaching the note/attach composer (`openCaptureNote` -> `addPreviewRegionCapture`); there is no action to attach the entire frozen window without dragging.

Because `window-camera.cjs` captures app-owned Electron windows (`main` and `secondary`) via `webContents.capturePage()`, supporting always-on in-app `Ctrl+Shift+A` capture, one-click `#wcam-pop` capture, and a full-window attach action inside `openFrozenOverlay` removes unnecessary friction while preserving `FrozenDOM` context, `:root[data-camera-chrome="hidden"]`, `BrowserCards` forwarding, and Electron security boundaries.

## Decisions

- `(3865)` **App-window instant capture in Electron Desktop (`capture.window.v1`):**
  - **Always-on in-app `Ctrl+Shift+A` (`⌘⇧A` on macOS):** Keep a persistent `before-input-event` capture shortcut listener attached on eligible app-owned Electron dashboard windows (`main` and `secondary`, plus forwarded input from embedded `BrowserCards` `WebContentsView`s via `browser-cards.cjs`). Pressing `Ctrl+Shift+A` while idle immediately transitions `idle -> collecting -> chromeHide -> capturePage() + collectFrozenDOM() -> openFrozenOverlay` for the currently focused eligible Werkschaft window, skipping `#wcam-pop` and the `armed` wait state.
    - Preserve safety and focus guards: ignore key repeats, IME composition, `Alt` held, DevTools focused (`isDevToolsFocused()`), destroyed/hidden/minimized/loading/untrusted windows, and re-entrant triggers while a capture is already `collecting` or a frozen capture overlay is already open.
    - Do **not** register an OS-level `globalShortcut` and do **not** introduce external OS screen/display capture (`desktopCapturer` / `getDisplayMedia`). Standalone browser mode remains unchanged (`"absent"`).
  - **One-click `#wcam-pop` window capture:** Clicking a `.wcam-opt` entry in `#wcam-pop` immediately captures that selected Werkschaft window instead of arming it for `Ctrl+Shift+A`. When capturing the main window hosting `#wcam-pop`, set `:root[data-camera-chrome="hidden"]` and wait 2 `requestAnimationFrame` ticks before `capturePage()` + `collectFrozenDOM()` so `#wcam-pop` and `#camera` do not appear in the frozen screenshot. Clicking a secondary window captures its compositor surface immediately via `webContents.capturePage()` + `collectFrozenDOM()`.
  - **Rejected:** Expanding to OS-wide external-app display capture (`desktopCapturer` / native screen grab), popup-click-only without always-on in-app `Ctrl+Shift+A`, and keeping the mandatory two-step arm-then-shortcut flow.
- `(3866)` **Full-window attach button in `openFrozenOverlay`:**
  - Add an **"Attach full window"** (`ko`: `"전체 창 바로 첨부"`, `en`: `"Attach full window"`) button inside `.wcam-bar` of `openFrozenOverlay()` alongside the existing drag-to-crop region selection.
  - Clicking it selects the full frozen window frame (`0, 0, naturalWidth, naturalHeight` / full viewport rect) and opens the existing `openCaptureNote` -> `addPreviewRegionCapture` flow without requiring a manual drag rectangle, preserving `IMG_BYTES` (10 MiB) protection and bounded `regionContext` extraction.
  - Existing drag-to-crop (`MIN_SELECTION = 4`), resize handles, `reselect`, and `Escape` cancel continue to work identically.
  - **Rejected:** Requiring a manual region drag for every full-window attach.
- `(3902)` **Shortcut-from-idle trigger protocol (technical):** Electron main does not capture on its own when `Ctrl+Shift+A` / `⌘⇧A` fires from idle. It emits an additive `wsWindowCamera.onEvent` event `{ type: "shortcut", target }` (the focused eligible window id) to the main dashboard renderer only. The shell (`dashboard-shell-controls.js`) handles it exactly like a `.wcam-opt` click: pin the live session frame via `shCamPin()` first, lazily import the module through the existing `data-preview-region-module` path if `shCamCtl` is not mounted yet, then call the instant-capture method. With no live receiver (`shCamPin()` returns `null`), or with `#camera` state `unavailable`, it shows the existing `js.camera.nosession` / `js.camera.unavailable` toast and captures nothing. If the controller is not `idle` (`collecting` / `review`), the shortcut is ignored.
  - Renderer-initiated over main-initiated unsolicited `frozen` - `validFrozen()` (`window-camera.ts:96`) and the `onEvent`/`onCollect` handlers (`window-camera.ts:355`, `:387`) accept only frames matching a request the renderer made, and the receiver pin must be taken before capture (`shCamToggle` comment in `dashboard-shell-controls.js`). One request path keeps both triggers on the same guards.
  - Lazy import on first shortcut over eager controller mount at shell boot - keeps the bounded-residency/lazy-module contract of `frontend-authoring.md`. The cost is first-press latency (one module import).
- `(3903)` **Instant-capture API shape (technical):** Add `capture(id, target)` to the `wsWindowCamera` preload object (`preload.cjs`) and the `WindowCamera` type (`window-capture-contract.ts`), using the same `(id, target)` parameters as `arm(id, target)`. It travels on the new DASHBOARD IPC channel `ws:window-camera:capture` in `ipc-channels.cjs`, gated by the same sender predicate as `ws:window-camera:arm`. The main-side handler runs `collecting -> chromeHide -> capturePage() + collectFrozenDOM() -> frozen` immediately and emits the same `frozen` / `failed` / `cancelled` events as the armed path. The renderer capability check (`isWindowCamera`, `window-camera.ts:38`, and `shCamAvail`) keeps the five original keys required; `capture` is optional, and when it is absent the renderer falls back to `arm`. `preload.test.cjs` key pins and `ipc-channels.cjs` key pins are updated to include the new key and channel.
  - Mirror `arm(id, target)` over a new parameter shape - one request contract, reuses `validFrozen()` id/target/source matching.
- `(3877)=a` **Oversized crop/full-window PNG (owner-confirmed policy, 2026-12-14):** No downscaling or re-encoding. Full-window attach is the degenerate full-frame selection, so it goes through the same `crop()` -> `toBlob("image/png")` path as drag-to-crop. Before calling `addPreviewRegionCapture`, `window-camera.ts` checks `image.size > IMG_BYTES` (10 MiB, `dashboard-composer-images.js` `IMG_BYTES`). For both crop and full-window results, it shows a new size-specific toast `js.camera.apply.toolarge` and keeps the note open (the user can `reselect` a smaller region), instead of falling through to `js.camera.apply.unsupported`.
  - **Rejected:** (b) automatic downscaling or re-encoding of oversized results - it would silently change capture fidelity. Decision `(3866)` requires preserving `IMG_BYTES` protection. Also rejected: keeping the existing generic refusal - `addFiles` drops >`IMG_BYTES` files and `addPreviewRegionCapture` then reports `invalid` -> `js.camera.apply.unsupported` ("cannot be attached yet"), which misstates the cause.
- **Compatibility tier:** **T0 (transparent).**
  - Additive Electron preload/IPC instant-capture trigger keeping existing `wsWindowCamera` methods (`list`, `arm`, `cancel`, `onEvent`, `onCollect`) backward-compatible so mixed older/newer Electron shell and dashboard assets degrade gracefully (newer renderer checks for instant-capture capability and falls back cleanly if absent; older renderer calling `arm` still works). Client-side overlay button and additive `wsi18n` keys require no MCP tool/argument, `/mcp` hello, ring storage, or config manifest changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Before editing, read all matching `AGENTS.md` implementation convention manuals: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, and `ai-docs/manuals/live-ui-workflow.md`.
- Keep `window-camera.ts` and `preview-region-capture.ts` compliant with `ai-docs/manuals/frontend-authoring.md` (clean listener disposal on window/overlay teardown, bounded residency, zero polling timers, zero hot-path disk I/O).
- Preserve `261212-feat-desktop-status-camera` security and size bounds (`trusted()`, `isCaptureSender`, `MAX_PNG = 64 MiB`, `MAX_EDGE = 16384`, `MAX_PIXELS = 32M`, `IMG_BYTES = 10 MiB`, protected capture draft IndexedDB `ws.dashboard.recovery.capture`).
- Keep the frozen-image flow cleanly structured as an entry stage into `openFrozenOverlay` (region crop or full-window attach -> `openCaptureNote` -> `addPreviewRegionCapture`) so a follow-up shared vector-stroke drawing annotation overlay can integrate cleanly without reworking capture triggers.
- Style the `.wcam-bar` full-window attach button using `ai-docs/manuals/dashboard-style.md` borderless Material tonal surface tokens with verified dark/light contrast.
- Add/update capture UI copy and the full-window attach label across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).

## Prior Decisions

- 261212-feat-desktop-status-camera (2026-12-13, Result): "Desktop adds the capabilities capture.window.v1 and capture.region-context.v1 and the ws:window-camera:* channels with their own sender predicate." — bearing: constrains
- 261212-feat-preview-capture-badge-and-secondary-electron (2026-12-13, Resolution): "Phase 1 landed on impl/develop/clad-guise-wince (7e8725bd12..7de039fe32); lite review clean; owner visual check pending after integration." — bearing: supports
- 0966daa506 (2026-12-13, commit): "Owner approval (2804)=a and parent lead explicitly requested merging 6ee02949f7 into this implementation branch; Home Main retains develop integration. No push or merge to develop." — bearing: supports
- 383ef16c06 (2026-12-12, commit): "Keep the frozen UI bridge additive. Legacy capture and unrelated IPC stay main-only, while post-login tracked documents can answer a single correlated collection." — bearing: constrains
- 73a11c7b0f (2026-12-12, commit): "Checkpoint 1a of the Desktop status camera: source-first frontend UI only; no HTTP, Go data/boot or backend changes; DOM collector and protected storage are later leaves" — bearing: supports
- 212c5ce579 (2026-12-13, commit): "Owner P0 hotfix sprint (2026-12-13 10:45 KST): fix proven inert click-freeze and top confirmed session-switch lag stalls from Office Discussion handoff." — bearing: supports
- aa35d8f5df (2026-12-13, commit): "Match window-camera.cjs MAX_PNG (64 MiB) in the shell camera-frozen validator without touching Electron main.cjs or widening IPC." — bearing: constrains
- 4a9d6a39c4 (2026-12-11, commit): "WS_PREVIEW_REGION_SHOT_DIR added to the TestMain env allowlist so visual captures survive the WS_* strip." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/electron/{window-camera,preload,main,browser-cards}.cjs, agents-plugin-tool/frontend/src/lib/window-camera.ts, agents-plugin-tool/internal/wsdashboard/assets/{dashboard-shell-controls.js,dashboard-shell-bridge.js,dashboard-ide-shell.css}, agents-plugin-tool/internal/wsi18n/tables/*.json |
| scope.surface | cross-module | Electron main/preload wsWindowCamera and IPC channels, frontend window-camera overlay/controller, dashboard shell controls/bridge/CSS, and 11 wsi18n locale tables |
| scope.new_public_symbol | yes | new instant-capture method on window.wsWindowCamera in agents-plugin-tool/desktop/electron/preload.cjs#L290-L296 and WindowCamera in agents-plugin-tool/frontend/src/lib/window-capture-contract.ts#L50-L55 |
| scope.new_type_contract | yes | new IPC instant-capture channel/method alongside ws:window-camera:arm at agents-plugin-tool/desktop/electron/ipc-channels.cjs#L21-L28 and new wsi18n key for full-window attach |
| scope.test_surface | existing | existing agents-plugin-tool/desktop/test/{window-camera,preload,browser-cards}.test.cjs, agents-plugin-tool/frontend/src/lib/window-camera.test.ts, agents-plugin-tool/internal/wsdashboard/testdata/{window-camera.browser.cjs,shell-camera.test.cjs} |
| complexity.reuse_points | confirmed | createWindowCamera at agents-plugin-tool/desktop/electron/window-camera.cjs#L87, browser-cards.cjs onCameraInput at #L420-L421, mountShellCamera and openFrozenOverlay in window-camera.ts#L159,#L454, openCaptureNote and addPreviewRegionCapture in dashboard-composer-selections.js#L608,#L640 |
| complexity.side_effect_risk | high | persistent before-input-event listeners across main, secondary, and BrowserCards webContents share input dispatch and T0 preload/IPC surface |
| risk.correctness | high | always-on Ctrl+Shift+A from idle and one-click picker capture must coordinate chromeHide 2-rAF sequencing, re-entrancy guards, and clean listener disposal without colliding with Ctrl+R routing |
| risk.fit | moderate | extends mountShellCamera, openFrozenOverlay, and .wcam-bar UI while keeping entry structured for follow-up annotation overlay |
| risk.test | high | requires Electron unit mocks for persistent before-input-event, input/DevTools guards, 2-rAF chromeHide timing, T0 fallback, and browser/wsi18n parity |
| risk.security_or_contract | high | widens window-camera shortcut triggers across trusted main/secondary/BrowserCards webContents while preserving trusted(), isCaptureSender, MAX_PNG, IMG_BYTES, and T0 preload compatibility |

## Phases

### Phase 1: Electron always-on in-app shortcut, one-click picker capture, and full-window attach button

1. **Electron main & preload instant capture (`agents-plugin-tool/desktop/electron/window-camera.cjs`, `preload.cjs`, `main.cjs`, `browser-cards.cjs`):**
   - Attach persistent in-app `before-input-event` listeners on eligible `main` and `secondary` dashboard `webContents` (and retain `browser-cards.cjs` forwarding for embedded browser cards) so `Ctrl+Shift+A` / `⌘⇧A` immediately triggers capture of the focused eligible window directly from `idle` (via the `shortcut` event of Decision `(3902)`), with clean listener teardown on window close/destroy.
   - Preserve input/state guards: ignore repeats, IME composing, `Alt` held, DevTools focused (`isDevToolsFocused()`), ineligible/minimized/loading/untrusted windows, and re-entrant triggers while `collecting` or while a frozen capture overlay is already open in the renderer.
   - Add the instant-capture trigger API per Decision `(3903)`: `wsWindowCamera.capture(id, target)` over DASHBOARD channel `ws:window-camera:capture`, alongside the existing `arm(id, target)` for T0 backward compatibility. It immediately runs `collecting -> chromeHide -> capturePage() + collectFrozenDOM() -> frozen` for the target app window.
   - On an eligible shortcut press from idle, emit `{ type: "shortcut", target }` to the main dashboard renderer per Decision `(3902)` instead of capturing directly.
2. **Dashboard shell & frozen overlay (`agents-plugin-tool/frontend/src/lib/window-camera.ts`, `internal/wsdashboard/assets/dashboard-shell-controls.js`, `dashboard-shell-bridge.js`, `dashboard-ide-shell.css`):**
   - Handle the `shortcut` event in `dashboard-shell-controls.js` per Decision `(3902)`: pin via `shCamPin()`, lazy-import/mount `shCamCtl` if needed, then use the same instant-capture path as a `.wcam-opt` click. Show the `nosession` / `unavailable` toast when there is no receiver, and ignore the event while the controller is not `idle`.
   - Before `addPreviewRegionCapture`, refuse crop and full-window results larger than `IMG_BYTES` with the `js.camera.apply.toolarge` toast per Decision `(3877)`, keeping the note open for `reselect`.
   - Update `.wcam-opt` click handling in `#wcam-pop` to invoke instant capture (falling back to `arm` if talking to an older Electron preload without the instant-capture method), ensuring `:root[data-camera-chrome="hidden"]` hides `#wcam-pop` and `#camera` for 2 `requestAnimationFrame` ticks before `capturePage()` when capturing the main window.
   - Update `#wcam-pop` hint text to reflect one-click capture and always-on `Ctrl+Shift+A` / `⌘⇧A`.
   - Signal overlay open/close state (or guard re-entrancy cleanly) so `Ctrl+Shift+A` does not trigger a nested capture while `openFrozenOverlay` is open.
   - Add the **"Attach full window"** button inside `.wcam-bar` in `openFrozenOverlay()`, styled per `dashboard-style.md`, feeding the full frozen PNG (respecting `IMG_BYTES`) and bounded full-window `regionContext` into `openCaptureNote` -> `addPreviewRegionCapture` while preserving drag-to-crop, `reselect`, and `Escape` cancel.
3. **Localization (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add the full-window attach label key (`en`: `"Attach full window"`, `ko`: `"전체 창 바로 첨부"`) and the `js.camera.apply.toolarge` key (Decision `(3877)`), and update `#wcam-pop` shortcut/instruction text across all 11 locale tables.
4. **Verification:**
   - Add Electron unit tests covering always-on `Ctrl+Shift+A` / `⌘⇧A` from idle (main window, secondary window, forwarded browser card), guard skips (repeat, IME, Alt, DevTools focused, ineligible window, already collecting/overlay open), the `shortcut` event reaching only the main dashboard renderer, one-click `capture(id, target)` on main and secondary windows, `ws:window-camera:capture` sender-predicate rejection and updated preload/IPC key pins, listener disposal on window close, and T0 `arm()` compatibility.
   - Add frontend unit tests (`window-camera` tests) covering `#wcam-pop` one-click capture + T0 fallback (no `capture` key -> `arm`), the shell `shortcut` event (lazy mount on first press, `nosession` toast with no receiver, ignored while not idle), the >`IMG_BYTES` `toolarge` refusal for crop and full-window results, 2-rAF chrome-hide sequencing, full-window attach button producing full-frame payload to `openCaptureNote` -> `addPreviewRegionCapture`, and unchanged drag-to-crop / `reselect` / `Escape` behavior.
   - Run `node frontend/build.mjs --install` (0 warnings), `npm run --prefix frontend typecheck`, `npm run --prefix frontend test`, Electron desktop unit tests, `python scripts/generate-package-assets.py --check`, `go test ./internal/wsi18n/... ./internal/frontendcontract/...`, and targeted `wsdashboard` asset/shell tests.

### Result (753115c) - 2026-12-14

Landed in four commits on `impl/develop/mouth-skype-gains` (`df2bfc1217..753115c`):

- `210b870` contract spine: optional `WindowCamera.capture?(id, target)` and `CaptureEvent { type: "shortcut", target }` in `window-capture-contract.ts`. `ipc-channels.cjs` and `preload.cjs` gain `CAMERA_CAPTURE` (`ws:window-camera:capture`).
- `f0437b6` Electron: `window-camera.cjs` attaches one persistent `before-input-event` listener per trusted dashboard `webContents` in `ready()` and removes it on `destroyed` or `dispose()`. `idleShortcut` keeps the repeat, IME, Alt, DevTools, eligibility and re-entrancy guards, and forwarded browser cards still go through `cardInput`. A shortcut press from idle emits `shortcut` to the main renderer only. `capture(id, target)` reuses the arm path's `begin()` and `collect()` without the 120 s arm timer. It refuses while collecting or in review and supersedes an armed session. A late `true` never releases the live armed or review id. `native-bridges.cjs` registers `DASHBOARD.CAMERA_CAPTURE` with the sender predicate and calls `camera.dispose()`. `preload.cjs` exposes `capture` plus a 5 s single-use, target-matched shortcut grant.
- `e8efe81` shell: `mountShellCamera` gains `capture(target, entry)`. `.wcam-opt` calls `select()`, which uses instant capture when `camera.capture` exists and falls back to `arm()` otherwise (T0). `reset` bumps `armSeq`. `dashboard-shell-controls.js` adds `shCamMount`/`shCamShortcut` and one page-lifetime `onEvent` subscription. `js.camera.shortcut.instant` is added in 11 locales.
- `753115c` overlay: `button.wcam-full` sits in `.wcam-bar` before `.wcam-x`, disabled until the image loads, and its listener is registered through `listen()`. Full-window attach is the degenerate full-frame selection through the shared `selectRegion()` entry, the same seam drag settle uses and where the annotation sibling will slot in. It then runs the same `crop()`/`toBlob` path. `CAPTURE_IMAGE_MAX_BYTES` (10 MiB, equal to `IMG_BYTES`) is checked at Apply before `addPreviewRegionCapture`: an oversized result shows the `js.camera.apply.toolarge` toast and keeps the note open, with no downscaling. The `.wcam-layer .wcam-full` tonal pill has text contrast of 5.80:1 in dark and 5.68:1 in light. `js.camera.overlay.full` and `js.camera.apply.toolarge` are added in 11 locales. There is a new browser scenario `full`.

Decisions:

- The shortcut is accepted while the controller is `idle` or `picking`, and in `picking` it closes the picker. The plan said `idle` only; `picking` was widened because the picker is a pre-capture state with nothing in flight.
- The preload shortcut grant is needed because main `preventDefault`s the key, so the page gets no user activation for the follow-up `capture()`.
- The renderer resolves label and source for the shortcut target via `list()`, so the event stays `{ type, target }` and frozen-request matching is unchanged.
- The old `js.camera.shortcut` hint is kept for the T0 arm fallback.
- The shell shortcut vm runner is `//go:build browser` because `TestBrowserTagGuard` requires Node-subprocess tests to carry the browser tag.

Verification (integrated at `753115c`):

- `node frontend/build.mjs --install`: 76 bundles, 0 warnings.
- `npm run --prefix frontend verify`: 3890/3890 pass, frontendcontract ok.
- `python3 scripts/generate-package-assets.py --check`: no drift.
- `go test ./internal/wsi18n/... ./internal/frontendcontract/...`: ok.
- `go test -tags browser -run 'TestWindowCameraBrowser|TestShellCameraShortcutContracts|TestBrowserTagGuard' ./internal/wsdashboard`: ok, all window-camera scenarios including `full` and `flow`. The dark and light overlay-bar captures were inspected: single row, 24px pills aligned with `.wcam-src`/`.wcam-x`.
- Desktop `npm test`: 708 pass and 7 fail. Every failure is `Cannot find module 'resedit'` in the Windows packaging tests, because `desktop/node_modules` is not installed in this worktree. That gap comes from the environment, not this change; the window-camera, preload and native-bridges tests pass.
- Full `go test ./internal/wsdashboard/`: the first run hit Go's 10m default timeout at 601 s and failed `TestExecJobsChangedReachesTheRailStream` (SSE budget). The rerun with `-timeout 40m` took 797 s and failed only `TestSwitchReadFreshValidation`. Each passes in isolation (the second 3/3), and neither touches the camera surface.

Review (lite): code-review-lite found no Critical or Important issues. One Minor was left as is: the title of the `window-camera-shell.test.ts` test about `capture` being ignored lists `armed`, a state that test does not exercise. code-review-performance:medium was clean.


## Resolution (2026-12-14)

Electron always-on Ctrl+Shift+A / Cmd+Shift+A instant capture, one-click picker capture with T0 arm fallback, and full-window attach with 10 MiB size refusal landed (210b870..753115c).
