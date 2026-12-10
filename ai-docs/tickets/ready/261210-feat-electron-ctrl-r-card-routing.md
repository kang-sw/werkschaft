---
title: Electron 포커스 카드별 Ctrl+R 라우팅 (파일·탐색기·브라우저 새로고침 / 터미널 네이티브 전달 / 대시보드 Ctrl+Shift+R 전용)
sage-review-design: completed
sage-review-completeness: completed
related:
  261210-feat-file-preview-card-editing-and-save: coordination (preview card reload vs. its unsaved-edit guard)
  261210-feat-preview-card-longpress-file-tracking: coordination (shares the preview load(c, true) reload path and landing-order guard rule)
sage-review-design-reviewed: 557d334241f64c32
sage-review-completeness-reviewed: 557d334241f64c32
---

# Electron Per-Card Ctrl+R Routing (File/Explorer/Browser Reload, Native Terminal Passthrough, Ctrl+Shift+R Dashboard Reload)

## Background

In the Electron desktop app, `agents-plugin-tool/desktop/electron/tray-menu.cjs:93-94` binds `CmdOrCtrl+R` to `MENU.RELOAD` and `CmdOrCtrl+Shift+R` to `MENU.FORCE_RELOAD`. In `agents-plugin-tool/desktop/electron/main.cjs:470-485`, `menuAction` routes reload to a focused native `WebContentsView` browser card first (`focusedContents()`, `:477`), and otherwise reloads the entire dashboard `webContents` (`:482-483`).

This causes three user-facing defects:

1. Pressing `Ctrl+R` while focused inside a file preview card (`preview.js`), explorer card/inline preview (`files-dom.js`), or DOM localhost browser card (`webcard.js`) reloads the entire Electron dashboard window instead of refreshing that card.
2. Pressing `Ctrl+R` while focused inside a terminal card (`terminal.js`, xterm.js) is hijacked by the Electron menu accelerator, breaking terminal reverse-i-search (`0x12`) and composer `!` bang-history (`dashboard-composer-exec.js:1077`).
3. Pressing `Ctrl+R` outside cards accidentally reloads the whole dashboard and tears down active card state.

## Decisions

- **(3427)=a (with owner directive) — Unbind `CmdOrCtrl+R` from the Electron dashboard menu; bind whole-dashboard reload exclusively to `CmdOrCtrl+Shift+R`:**
  - Remove the `CmdOrCtrl+R` accelerator from `MENU.RELOAD` in `tray-menu.cjs:93` (keeping `Reload` clickable in the View menu without an accelerator), while retaining `CmdOrCtrl+Shift+R` on `MENU.FORCE_RELOAD` (`:94`) as the dedicated whole-dashboard (and focused native `WebContentsView` force-reload) shortcut.
  - **Terminal cards (`.xterm` / `.tm-host`) & composer bang-history (`dashboard-composer-exec.js:1077`):** With `CmdOrCtrl+R` unbound from the Electron menu and depth-0/1 frames untouched by `before-input-event`, `Ctrl+R` flows natively into xterm (`0x12` reverse-i-search) and bang-history with zero synthetic key injection.
  - **Native external browser cards (`WebContentsView`, `browser-cards.cjs`):** Intercept plain `CmdOrCtrl+R` (non-Shift, non-Alt) via `before-input-event` on the browser card's own `webContents` and call `wc.reload()` once (zero double-fire; `CmdOrCtrl+Shift+R` stays on `main.cjs:477` `reloadIgnoringCache()`).
  - **File cards (`preview`), DOM browser cards (`web`), and native browser card chrome (`webcard-native.js`):** Capture-phase `keydown` in the session frame matches plain platform `CmdOrCtrl+R` (see (3441): `Cmd+R` on macOS, `Ctrl+R` elsewhere; `!e.shiftKey && !e.altKey && e.key.toLowerCase() === 'r'`), skips terminal focus (`.xterm, .tm-host`) and editable inputs (`input, textarea, [contenteditable]`), resolves the focused card from `e.target` / `document.activeElement`, prevents default, and reloads only that card.
  - **Sandboxed HTML preview iframes (`preview.js:413` `<iframe sandbox="allow-scripts">`), PDF iframes (`agents-plugin-tool/internal/wsdashboard/assets/preview.js#L178-L199`), and DOM `web` iframes (`webcard.js:440`):** Because opaque/nested iframe key events do not bubble to the session document, attach a `before-input-event` handler on the main dashboard `webContents` (following `devtools-shortcut.cjs`) that triggers ONLY when `webContents.focusedFrame` is a card subframe (`focusedFrame.parent !== null && focusedFrame.parent !== webContents.mainFrame`, depth >= 2 — leaving depth-0 shell and depth-1 `.sframe` untouched), calls `event.preventDefault()`, and dispatches a pinned-origin IPC event (`ws:card-reload`) to the top shell. The shell forwards it to the depth-1 dashboard frame that holds focus (normally the active session iframe), which reloads the card owning that frame's `document.activeElement`. Focus inside the companion messenger frame or the command-modal mini frame is routed the same way.
  - **Outside supported cards:** Pressing `Ctrl+R` is a harmless no-op rather than triggering an accidental full-dashboard reload.
  - *Rejected:* Keeping `CmdOrCtrl+R` bound to the Electron menu and adding a main→renderer round-trip + synthetic `0x12` PTY write for terminals (more complex, breaks native composer bang-history `Ctrl+R`, and keeps accidental outside-card full reloads).
- **(3428)=a — Include `explorer` cards (`files-dom.js:685`) and inline preview panes (`.file-preview-pane`, `agents-plugin-tool/internal/wsdashboard/assets/preview.js#L686-L742`):**
  - When focus is inside `.file-preview-pane`, `Ctrl+R` reloads that inline preview file (`load(view, true)` / pane reload).
  - When focus is elsewhere inside an `explorer` card (directory tree/list), `Ctrl+R` reloads the explorer directory listing (`files-views.js:452` `refresh`).
  - *Rejected:* Restricting card reload strictly to standalone `preview`, `web`, and `terminal` cards while ignoring explorer cards and inline previews.
- **(3441) Platform-matched `CmdOrCtrl` modifier in every Ctrl+R handler:** The session-frame `keydown` predicate, the dashboard `before-input-event` subframe handler, and the native browser card `before-input-event` handler all accept exactly the platform `CmdOrCtrl` modifier: `metaKey` / `input.meta` (and not `ctrlKey` / `input.control`) on macOS, `ctrlKey` / `input.control` (and not `metaKey` / `input.meta`) elsewhere. They mirror `devtools-shortcut.cjs` `isShortcut(input, platform)` on the Electron side. The renderer detects macOS the way `isMac` in `agents-plugin-tool/frontend/src/lib/macos-word-nav.ts` does (`navigator.userAgentData.platform || navigator.platform`).
  - *Rejected:* accepting `ctrlKey || metaKey` in the renderer only. The Electron handlers already resolve `CmdOrCtrl` per platform, so on macOS `Ctrl+R` would reload a card from card DOM focus but not from a nested iframe. It would also take `Ctrl+R` away from macOS web apps and from readline-style bindings. That contradicts the Platform symmetry constraint (`Cmd+R` reloads cards on macOS).
- **(3442) Global gallery panels of kind `preview`, `web`, and `explorer` reload like their session-card counterparts:** Global panels mount inside the session frame's gallery (`cards-gallery-global.js` `buildGlobalCardShell`: `.bcard.gal-global-card[data-global-card][data-kind]`, carrying no `data-card`). They therefore sit at the same frame depth as session cards, and the existing depth-1 `keydown` / depth->=2 relay routing covers them unchanged. `reloadFocusedCard` resolves the closest `.bcard[data-card], .bcard[data-global-card]` by `data-kind`. For a global panel it reloads through the `globalMounts` handle that `mountGlobal` returned: `reload()` for `preview` (`preview.js` `mountGlobal`) and `web` (`webcard.js` `mountGlobal`), and `explorer().refresh()` for `explorer` (`files-dom.js` `mountGlobal` exposes `explorer()`).
  - *Rejected:* supporting global `preview` only. (3427) and (3428) scope reload by card kind, and a global `web` or `explorer` panel would otherwise turn `Ctrl+R` into a silent no-op inside a card identical to a session card.
- **(3444) Electron runtime acceptance for nested-frame routing, with a PDF guest fallback:** Node mocks only encode the assumption that `webContents.focusedFrame` classifies opaque `sandbox="allow-scripts"`, `wc-frame`, and PDF iframes at depth >= 2. Electron 45.3.2 is the runtime that has to prove it, and Chromium's PDF viewer may run in a separate guest `WebContents` (MimeHandlerView) that the dashboard `before-input-event` never sees.
  - Runtime check: run it in the Werkschaft-Dev dogfood build (`AppData\Local\Werkschaft-Dev`), never the installed `AppData\Local\Werkschaft`. Take a pre-change baseline that reproduces the three Background defects, then check post-change behavior (see Phase 1 Verification).
  - PDF fallback: if PDF focus does not reach the dashboard handler, attach the same plain-`CmdOrCtrl+R` handler to the PDF guest `WebContents` hosted by the dashboard and route it through the same `ws:card-reload` relay. If that guest is unreachable, record PDF as a known gap in the Result rather than widening scope.
  - *Rejected:* Node-mock-only verification, which cannot falsify the frame-depth premise or the PDF guest topology.
- **Compatibility Tier: T0 (transparent):** Additive Electron main/preload IPC notification (`ws:card-reload` pinned to top dashboard frame) and Electron menu accelerator change. No MCP tool, daemon protocol, or persisted storage schema changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Unsaved-edit guard on preview reload (`261210-feat-file-preview-card-editing-and-save` (3230); same landing-order rule as `261210-feat-preview-card-longpress-file-tracking` (3346)):** `Ctrl+R` on a session or global preview card, including the inline `.file-preview-pane`, MUST go through the same guarded reload entry point that the card's ↻ button uses, never a bare `load(card, true)` or `mountGlobal` `reload()`. A dirty card then shows the inline `저장 후 계속` / `변경 버리고 계속` / `취소` guard instead of discarding edits. Whichever of this ticket and the editing ticket lands second wires `Ctrl+R` into that guard. If this ticket lands first, it replaces the anonymous ↻ closure (`preview.js:99`, `run: function (c) { load(c, true); }`) with one named module-private function, for example `reloadCard(card)`. ↻, `Ctrl+R`, and the global-panel `mountGlobal` `reload()` all call that function, so the editing ticket's guard and the long-press ticket's short-click path ((3350)) each patch a single call site.
- **Zero double-fire invariant (`main.cjs:475-476`, commit `597f56668`):** Each shortcut triggers at most one reload. Plain `CmdOrCtrl+R` on native `WebContentsView` fires once in `browser-cards.cjs` `before-input-event`; `CmdOrCtrl+Shift+R` fires once in `main.cjs` `menuAction`.
- **Native terminal & editable passthrough:** Depth-0 (shell) and depth-1 (`.sframe`) `Ctrl+R` events MUST NOT be intercepted by Electron `before-input-event`, and the session-frame `keydown` handler MUST NOT intercept when focus is inside `.xterm`, `.tm-host`, `input`, `textarea`, or `[contenteditable]` (preserving xterm `0x12` reverse-i-search, scratchpad editing, and composer `!` bang-history `Ctrl+R`).
- **Platform symmetry:** On macOS, `Ctrl+R` (without `Cmd`) passes directly to xterm as `0x12`; `Cmd+R` (without `Shift`) reloads focused file/explorer/browser cards and is a no-op outside them (never injecting `0x12` into terminal); `Cmd+Shift+R` force-reloads the dashboard/focused native browser view. On Windows/Linux, `Ctrl+R` reloads focused file/explorer/browser cards, passes natively to terminal/composer, and is a no-op outside them; `Ctrl+Shift+R` force-reloads the dashboard/focused native browser view.
- **Pinned preload security:** Any new preload listener (`ws:card-reload` or `onCardReload` on an existing desktop bridge) MUST obey the same `isTop()` + pinned dashboard origin check used in `agents-plugin-tool/desktop/electron/preload.cjs`.
- **Secondary windows & recovery views:** `MENU.FORCE_RELOAD` (`CmdOrCtrl+Shift+R`) and menu-clicked `MENU.RELOAD` MUST continue reloading secondary windows and reconnecting non-dashboard recovery/connect views (`main.cjs:474-483`).

## Prior Art

- Subframe `before-input-event` interception: `agents-plugin-tool/desktop/electron/devtools-shortcut.cjs:3-21` and `companion-shortcut.cjs` (attached to both dashboard and browser-card `WebContents`).
- Terminal focus exemption: `agents-plugin-tool/frontend/src/lib/command-shortcut.ts:6-10` (`hasTerminalFocus`, `closest(".xterm, .tm-host")`).
- Card single-reload entrypoints: `agents-plugin-tool/internal/wsdashboard/assets/preview.js#L99`, `agents-plugin-tool/internal/wsdashboard/assets/preview.js#L508`, `agents-plugin-tool/internal/wsdashboard/assets/preview.js#L659` (`load(card, true)`; inline `createPane` starts at line 686 and has no exported reload method yet), `files-dom.js:47,282,556-685` & `files-views.js:452` (`refresh`), `webcard.js:315-317,668` (`reload(card)`), `webcard-native.js:240,323` & `dashboard-native-browser.js:207` (`bridge().reload(gid)`).
- Electron menu/reload tests: `agents-plugin-tool/desktop/test/main.test.cjs:656-694`, `agents-plugin-tool/desktop/test/tray-menu.test.cjs:178`.

## Prior Decisions

- 261210-feat-file-preview-card-editing-and-save (2026-12-10, Decisions): "Protect unsaved edits with an inline guard banner" — bearing: constrains
- 5fe702084 (2026-12-07, commit): "Phase 2 authorizes this transport consolidation on the existing implementation branch; companion Ctrl+1 and Electron companion shortcuts remain unchanged." — bearing: constrains
- 597f56668 (2026-12-05, commit): "Use one menu accelerator route for native browser views to avoid duplicate before-input-event and menu reloads." — bearing: constrains
- c0d309988 (2026-12-04, commit): "The owner requested a Frontend Dump UX hotfix with reliable clipboard access from unfocused Electron frames." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/electron/{tray-menu,main,browser-cards,preload}.cjs and internal/wsdashboard/assets/ card and shell modules |
| scope.surface | cross-module | Electron main/preload bridge to dashboard shell and session frame |
| scope.new_public_symbol | yes | onCardReload desktop bridge listener and renderer reloadFocusedCard hook proposed in Phase 1 |
| scope.new_type_contract | yes | ws:card-reload notification and unsubscribe-returning bridge callback |
| scope.test_surface | new-files | agents-plugin-tool/internal/wsdashboard/testdata/card-ctrl-r.test.cjs proposed; desktop/test/{main,tray-menu,browser-cards}.test.cjs exist |
| complexity.reuse_points | confirmed | preview.js load and mountGlobal reload; files-views.js refresh; webcard.js reload; preload.cjs start origin gate; command-shortcut.ts hasTerminalFocus read |
| complexity.side_effect_risk | high | Reload can discard active dashboard/card state and intercept terminal input |
| risk.correctness | high | Frame depth, focused card identity, platform modifiers and duplicate dispatch determine the reload target |
| risk.fit | moderate | New shortcut crosses existing Electron menu and shell/session ownership boundaries |
| risk.test | high | Node mocks must model nested opaque/PDF frame focus and native WebContents routing |
| risk.security_or_contract | moderate | New preload notification must preserve pinned-origin and top-frame isolation |

## Phases

### Phase 1: Unbind Menu CmdOrCtrl+R, Wire Card Subframe & Native-View Input Handlers, and Implement Renderer Card Reload Dispatch

#### Goals & Contract

1. **Electron menu & reload routing (`tray-menu.cjs`, `main.cjs`, `browser-cards.cjs`, `preload.cjs`, new small helper module if cleaner):**
   - `agents-plugin-tool/desktop/electron/tray-menu.cjs:93-94`: Remove the `CmdOrCtrl+R` accelerator from `MENU.RELOAD` (keep it clickable in the View menu with no accelerator); keep `CmdOrCtrl+Shift+R` on `MENU.FORCE_RELOAD`.
   - `agents-plugin-tool/desktop/electron/browser-cards.cjs` (`_wire`): Attach a `before-input-event` handler on each native `WebContentsView` browser card that catches plain `CmdOrCtrl+R` (`type === 'keyDown'`, platform `CmdOrCtrl` per (3441), `!shift && !alt`, `key.toLowerCase() === 'r'`), calls `event.preventDefault()`, and calls `wc.reload()` once.
   - `agents-plugin-tool/desktop/electron/main.cjs` (and small dedicated shortcut helper mirroring `devtools-shortcut.cjs` if helpful): Attach a `before-input-event` handler on the main dashboard `webContents` that catches plain `CmdOrCtrl+R` (`type === 'keyDown'`, platform `CmdOrCtrl` per (3441), `!shift && !alt`, `key.toLowerCase() === 'r'`) ONLY when `webContents.focusedFrame` is a nested card subframe (`focusedFrame && focusedFrame.parent && focusedFrame.parent !== webContents.mainFrame`), calls `event.preventDefault()`, and sends IPC `ws:card-reload` to `webContents` (top shell frame). Leave depth-0 (shell) and depth-1 (`.sframe`) events completely untouched so native DOM `keydown` reaches xterm, composer, and normal cards.
   - `agents-plugin-tool/desktop/electron/preload.cjs`: Expose a pinned-top-frame listener (e.g., `onCardReload(fn)` returning an unsubscribe handle on the top-frame desktop bridge, gated by `isTop()` and pinned dashboard origin) that receives `ws:card-reload`.
2. **Dashboard top-shell relay & session-frame card reload dispatcher (`dashboard-shell-host.js`, `cards-mount.js`, `preview.js`, `files-dom.js`, `webcard.js`):**
   - Top shell (`dashboard-shell-host.js`): subscribe to the preload `onCardReload` event and forward it to the reload dispatcher of the depth-1 frame that owns the focused subframe. Resolve that frame from the shell's `document.activeElement`: a same-origin `<iframe>` whose subtree holds focus, which is the active session frame (`shOn.el`) in the normal case, but can also be the companion messenger brainFrame (`dashboard-companion-messenger-control.js`, a full `/s/<rid>?frame=1&compact=1` session page) or the command-modal mini frame (`command-modal-render.ts`, `mini-frame-bridge.ts`). Never assume the active session frame. If the owning frame exposes no dispatcher, or `activeElement` is not a same-origin iframe, do nothing.
   - Session frame (`cards-mount.js` + card reload hooks on `preview`, `explorer`, `web`): implement a shared `reloadFocusedCard(targetEl)` helper invoked by BOTH (a) capture-phase `keydown` on `document` for plain platform `CmdOrCtrl+R` (per (3441); `!e.shiftKey && !e.altKey && e.key.toLowerCase() === 'r'`, skipping `.xterm, .tm-host`, `input, textarea, [contenteditable]`) and (b) the Electron subframe `ws:card-reload` relay (using `document.activeElement` — which points to the focused `<iframe sandbox="allow-scripts">`, PDF `<iframe>`, or `<iframe class="wc-frame">` inside its owning card). Each dashboard page that mounts cards installs this dispatcher.
   - Target resolution priority inside `reloadFocusedCard(el)`:
     1. Closest `.file-preview-pane` (inline preview inside an explorer card): reload that pane's file, subject to the unsaved-edit guard constraint. Neither the `preview.js` `createPane` pane handle (`panes` is not exported) nor the `files-dom.js` `inlinePreview` surface handle has a reload method, and nothing maps a `.file-preview-pane` element back to its pane. Add three things: a pane-handle reload that reuses the pane's existing load path with `reload = true`, an element-to-pane lookup exported from `WsPreview` (for example a `WeakMap` registered in `createPane` and cleared on destroy), and whatever pass-through the `inlinePreview` surface needs.
     2. Closest `.bcard[data-card], .bcard[data-global-card]` (global panels per (3442) reload through their `mountGlobal` handle):
        - `data-kind="preview"`: call the guarded `WsPreview` single-card reload, the same named entry point as the ↻ button (`reloadCard(card)` or its equivalent), per the unsaved-edit guard constraint. It wraps `load(card, true)` for session cards and the handle's `reload()` for global panels.
        - `data-kind="web"`: call `WsWeb` single-card reload (`reload(card)` — covers both localhost `wc-frame` and native browser card header chrome via `webcard-native.js` `c.reload`; global: handle `reload()`).
        - `data-kind="explorer"`: call explorer directory `refresh` (`files-views.js:452`). The explorer handle returned by `files-dom.js` `create()` has no `refresh` yet; today it is reachable only through the header button (`files-dom.js:47,282`). Add `refresh` to that handle; global panels reach it through `mountGlobal`'s `explorer().refresh()`.
        - `data-kind="terminal"` or any other kind (`panel`, `scratchpad`, etc.): return `false` (do NOT call `preventDefault()` in `keydown`).
     3. Outside any matching card/pane: return `false` (no-op; no dashboard reload).

#### Verification

- **Electron tests (`node --test` under `agents-plugin-tool/desktop/` on `w5090` or local Node):**
  - Update `agents-plugin-tool/desktop/test/tray-menu.test.cjs`: assert `MENU.RELOAD` has no accelerator and `MENU.FORCE_RELOAD` has `CmdOrCtrl+Shift+R`.
  - Update `agents-plugin-tool/desktop/test/main.test.cjs`: assert `MENU.FORCE_RELOAD` (`CmdOrCtrl+Shift+R`) and menu-clicked `MENU.RELOAD` still reload secondary windows, focused native `WebContentsView` cards, and reconnect local recovery pages; assert dashboard `before-input-event` intercepts plain `CmdOrCtrl+R` ONLY for depth >= 2 subframes (sending `ws:card-reload` and calling `preventDefault()`), while passing depth-0/1 frames and `CmdOrCtrl+Shift+R` through untouched.
  - Add/update native browser card test (`agents-plugin-tool/desktop/test/browser-cards.test.cjs` or equivalent): assert plain `CmdOrCtrl+R` on a native card's `WebContents` calls `wc.reload()` once and calls `preventDefault()`, without firing on `CmdOrCtrl+Shift+R`, non-R keys, or the non-platform modifier (`control` on `darwin`, `meta` elsewhere) per (3441).
  - Update `agents-plugin-tool/desktop/electron/ipc-channels.cjs` (DASHBOARD) with `ws:card-reload`, and add `onCardReload` to the top-frame `werkschaftDesktop` bridge following the `onCompanionShortcut` pattern (`preload.cjs`). Update `agents-plugin-tool/desktop/test/preload.test.cjs` too: it requires the `preload.cjs` `CHANNELS` list to equal `ipc-channels.cjs` DASHBOARD exactly, and pins the exact `werkschaftDesktop` key lists. Add a case showing that `onCardReload` is exposed only to the pinned-origin top frame.
- **Electron runtime acceptance (3444), recorded in the Result:**
  - Use the Werkschaft-Dev dogfood build only: stop every `werkschaft-desktop`, mirror `win-unpacked` into `AppData\Local\Werkschaft-Dev`, and launch Dev. Never touch the installed `AppData\Local\Werkschaft`.
  - Pre-change baseline: on the unmodified build, confirm that `Ctrl+R` reloads the whole dashboard from a file preview, explorer, and DOM `web` card, that it is hijacked inside a terminal and the composer, and that it reloads the whole dashboard from outside any card.
  - Post-change, press `Ctrl+R` with focus in each of these and record the observed result: a sandboxed HTML preview iframe, a PDF preview, a DOM `web` card `wc-frame`, a native browser card, an inline `.file-preview-pane`, an explorer listing, a terminal (reverse-i-search reaches the PTY, no card reload), the composer (bang-history), and outside any card (no-op, no dashboard reload). Then press `Ctrl+Shift+R` (whole-dashboard reload, or force reload of the focused native browser view).
  - If PDF focus does not reach the dashboard handler, apply the PDF guest fallback from (3444). If that guest is unreachable, record PDF as a known gap.
- **Dashboard frontend & Go asset tests (`w5090` `-race`):**
  - `go vet ./internal/wsdashboard` (Linux + `GOOS=windows`) and `go test -race -count=1 ./internal/wsdashboard -run 'TestDashboardAssetSourceAssembly|TestCardCtrlR|TestFileCardScroll|TestFiles'`.
  - Add a dedicated Node unit test `agents-plugin-tool/internal/wsdashboard/frontend-card-ctrl-r.test.js`, wired into the Go runner by a `TestCardCtrlRClient` wrapper following `files_dnd_client_test.go` (`node --test`, skip when node is absent). Cover: `preview` card reload, `preview` sandboxed HTML `<iframe>` `activeElement` reload via Electron relay, `explorer` inline `.file-preview-pane` reload, `explorer` directory list reload, `web` card & native card header reload, `terminal` card (`.xterm`/`.tm-host`) non-interception (`defaultPrevented === false`), editable input (`textarea`/`input`) non-interception, `Ctrl+Shift+R` non-interception, outside-card no-op, global `preview`/`web`/`explorer` panel reload through the `mountGlobal` handle (3442), and the platform modifier per (3441): with macOS detected, `Ctrl+R` is not intercepted and `Cmd+R` is; otherwise `Cmd`/`meta`+R is not intercepted. Also cover a dirty preview card (focus on the preview body or `.bc-edbar`) that is not reloaded without the guard: once the editing ticket's guard exists, `Ctrl+R` goes through the same entry point as ↻. Cover a shell relay whose `document.activeElement` is a non-active depth-1 frame (the messenger brainFrame or the mini frame): it dispatches into that frame, never into the active session frame. Cover `explorer` handle `refresh()` and the inline pane element-to-pane lookup.
