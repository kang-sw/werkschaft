# Plan: `Ctrl+1` Companion Chat Toggle (Electron + Dashboard) and `Ctrl+Space` Global Hook No-Op

## Context & Owner Decisions
- Owner decision `(2010)=a` (2026-12-02):
  1. Add `Ctrl+1` (macOS `Cmd+1` where `CmdOrCtrl` applies in Electron, or `ctrlKey && !altKey && !metaKey && !shiftKey` + `code === "Digit1"` / `key === "1"` in web/Electron) to toggle Companion Chat via `companionShortcut()` -> `window.WsCompanionMessenger.keyboardToggle()`, intercepted both in the Electron desktop host (`before-input-event` + IPC to dashboard renderer) and in dashboard `keydown` handlers (shell, session frame, settings frame, `doc-frame` iframes).
  2. Keep existing `Shift+Space` companion toggle intact as the regular browser-tab fallback (where browsers reserve `Ctrl+1..9` for tab switching).
  3. Keep the `Ctrl+Space` global interception hook (`e.preventDefault()`, `.xterm` passthrough preserved, cross-frame forwarding intact) while disconnecting `Ctrl+Space` from the search palette/dialog (`#tkqpop` / `tkSearch()` / `qOpen()` / `focusSearch()`) so its default action is a clean no-op dispatching an extensible cancelable `CustomEvent("ws-ctrl-space", { cancelable: true })` for a future replacement UI. Keep `Ctrl+K` / `Cmd+K` / `/` search shortcuts intact.
- Compatibility tier: T0 (client-side UI/desktop shortcut behavior only; no MCP/store/wire-protocol breaking changes).

## Required Manuals
Read before editing matching paths:
- `ai-docs/manuals/dashboard-style.md` (if touching dashboard assets)
- `ai-docs/manuals/performance.md` (no extra file I/O; keep event listeners lightweight)
- `ai-docs/manuals/testing.md` (event-driven synchronization; routine Go tests run ONLY remotely on `w5090`)

## Scope & Files to Inspect and Update

### 1. Electron Desktop Host (`agents-plugin-tool/desktop/electron/`)
- Inspect `main.cjs`, `window-chrome.cjs`, `preload.cjs` (and `browser-cards.cjs` if embedded browser card `WebContentsView`s exist and receive keyboard input).
- Intercept `Ctrl+1` (`input.type === 'keyDown'`, `(input.control || (process.platform === 'darwin' && input.meta)) && !input.alt && !input.shift && (input.code === 'Digit1' || input.key === '1')`) in Electron `before-input-event` across all platforms (not Windows-only!) on the dashboard `webContents` (and title strip / embedded browser card `WebContentsView`s if present so `Ctrl+1` toggles companion even when a card or strip has focus):
  - Call `event.preventDefault()`.
  - Send an IPC event to the dashboard renderer (or call into the dashboard bridge exposed via `preload.cjs`) that triggers `companionShortcut()` -> `window.WsCompanionMessenger.keyboardToggle()`.
  - Ensure `Ctrl+1` does NOT fire twice when both Electron `before-input-event` and DOM `keydown` are present (`event.preventDefault()` in `before-input-event` prevents Chromium/DOM `keydown` from seeing it, which avoids double-toggle — verify this explicitly!).
- Also verify whether Electron needs a `Ctrl+Space` `before-input-event` pass or if DOM `keydown` already receives `Ctrl+Space` cleanly (avoid interfering with `.xterm` terminal `Ctrl+Space`).

### 2. Dashboard Frontend & Whiteboard `doc-frame`
- **`Ctrl+1` Companion Toggle (`keydown` + cross-frame bridge):**
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-bridge.js`:
    - Add a clean helper (e.g. `isCompanionKey(e)`) matching both existing `Shift+Space` (outside text inputs / `.xterm`) and `Ctrl+1` (`e.ctrlKey && !e.altKey && !e.metaKey && !e.shiftKey && (e.code === "Digit1" || e.key === "1")`, outside `.xterm` — note: check whether `Ctrl+1` should ALSO work while focus is inside `<input>`/`<textarea>` such as the chat composer or companion composer so the owner can open/close companion chat smoothly with `Ctrl+1` from anywhere except `.xterm`! YES: unlike `Shift+Space` which users type while writing prose, `Ctrl+1` is never a typed character and the owner specifically wants to open/close companion chat with `Ctrl+1` even from inputs! Keep `Shift+Space` blocked inside editable inputs as before, and allow `Ctrl+1` inside editable inputs while excluding `.xterm` / `.tm-host`).
    - Wire the Electron preload IPC callback (if `window.wsDesktop` / desktop bridge exposes it) directly to `companionShortcut()`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings.js`: add `Ctrl+1` forwarding `{ key: "companion" }` alongside `Shift+Space`.
  - `agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js`: add `Ctrl+1` posting `{ wbDoc: "companion" }` alongside `Shift+Space`.
  - Check any tooltip/help text or i18n strings mentioning `Shift+Space` — only update if needed/in-scope; do not break i18n parity tests across the 11 locales.
- **`Ctrl+Space` Global Hook (No-Op Default, Search Disconnected):**
  - `agents-plugin-tool/internal/wsdashboard/assets/tracker-render.js`: remove `Ctrl+Space` from `qShortcut(e)` so `tracker-mount.js` and `dashboard-tracker-palette.js` no longer open `#tkqpop` on `Ctrl+Space` (keep `Ctrl+K`, `Cmd+K`, `/`).
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.js`: remove `Ctrl+Space` from `palette` / `focusSearch()` (keep `Ctrl+K` / `Cmd+K` / `/` if present), and let `Ctrl+Space` invoke the global hook instead.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-bridge.js`, `dashboard-shell-host.js`, `dashboard-frames.js`, `agents-plugin-tool/internal/wswhiteboard/assets/doc-frame.js`:
    - Keep `Ctrl+Space` `keydown` interception (`e.preventDefault()`, outside `.xterm`) and cross-frame forwarding (e.g. `{ wbDoc: "ctrl-space" }` / `wsShell: "ctrl-space"` or dedicated `shCtrlSpace()` so `shSearch()` remains clean for explicit search actions).
    - In the shell/top handler, dispatch `document.dispatchEvent(new CustomEvent("ws-ctrl-space", { cancelable: true }))` (or `window.dispatchEvent`) and do nothing else by default (no `tkSearch()`, no `qOpen()`, no `focusSearch()`).
    - Verify `shSearch()` / `tkSearch()` / `Ctrl+K` / `/` / search button click still open the search palette cleanly.

## Verification
1. **Electron / Node unit tests** (local `node --test` is fine; wrap heavy runs under `D:/sys_lock.sh run` if needed):
   - Add/update tests in `agents-plugin-tool/desktop/electron/` verifying `before-input-event` intercepts `Ctrl+1` (`event.preventDefault()` called and IPC dispatched), ignores `Ctrl+2`/`Alt+1`/`Shift+Ctrl+1`, and does not regress existing Alt/F10 title-strip menu handling.
   - Add/update dashboard JS tests (`agents-plugin-tool/frontend/` or existing `node --test` suites under `agents-plugin-tool/internal/wsdashboard/` / `wswhiteboard/`) verifying:
     - `Ctrl+1` toggles companion via `companionShortcut()` (including from `<input>`/`<textarea>`, excluding `.xterm`) and `Shift+Space` still works outside inputs.
     - `Ctrl+Space` calls `preventDefault()`, dispatches `ws-ctrl-space` `CustomEvent`, and does NOT open `#tkqpop` / `tkSearch` / `focusSearch`.
     - `Ctrl+K` / `Cmd+K` / `/` still trigger search (`qShortcut`).
2. **Remote Go verification on `w5090`** (NEVER run `go test` / `go build` locally on Windows):
   - Recipe: `bash D:/sys_lock.sh remote w5090 run <who> 15 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\flyaway-fifteen-judgingly' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`
   - Run `go test -short ./internal/wsdashboard/... ./internal/wswhiteboard/...` and `go build ./cmd/ws-mcp`.
   - Launch remote commands asynchronously and wait for completion notices — NEVER poll `exec.tail` or `sys_lock status` in a loop.
3. **Commit & handoff:**
   - Commit all changed files + this unchanged plan file via `ws/git.commit` on `impl/develop/ctrl-shortcuts-companion-and-space` (NO `Co-Authored-By` trailer).
   - Keep worktree clean and retained; do NOT release worktree or merge into `develop`.
