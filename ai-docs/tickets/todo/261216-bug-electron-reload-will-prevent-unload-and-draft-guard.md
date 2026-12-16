---
title: Electron 최상위 리로드 및 beforeunload 미저장 초안 이탈 경고(will-prevent-unload) 보강
related:
  261216-feat-ext-chat-mail-hub-multi-instance-docking: Companion renderer/browser leave-guard ticket wiring ExtDockHub.hasUnsavedDrafts() into WsRail.leaveGuard and window.wsNativeCloseReady()
  261210-feat-electron-ctrl-r-card-routing: Sibling Electron ticket owning plain CmdOrCtrl+R card routing and MENU.RELOAD accelerator removal while preserving menu-clicked MENU.RELOAD and MENU.FORCE_RELOAD
---

# Electron Top-Level Reload and `beforeunload` Unsaved-Draft Leave Guard (`will-prevent-unload`)

## Background

Werkschaft Desktop protects unsaved drafts on window close, app quit, and updater restarts via `close.cjs` `draftReady()` (`agents-plugin-tool/desktop/electron/close.cjs:143,245,306,342`), which calls `window.wsNativeCloseReady()` in the renderer. However, top-level reload and renderer `beforeunload` paths currently bypass or silently drop unsaved-draft protection in Electron:

1. `agents-plugin-tool/desktop/electron/main.cjs:683-699` handles `MENU.RELOAD` and `MENU.FORCE_RELOAD` together by invoking `reload()` / `reloadIgnoringCache()` directly on the focused window/card without running `draftReady()` or confirming unsaved drafts.
2. There is no `webContents.on('will-prevent-unload', ...)` handler anywhere under `agents-plugin-tool/desktop/`. When the renderer's `WsRail.leaveGuard` (`beforeunload`) calls `event.preventDefault()` because unsaved chat, mail, or extension drafts exist, Electron silently cancels unload with no user confirmation dialog rather than prompting the user to stay or reload.
3. Companion ticket `261216-feat-ext-chat-mail-hub-multi-instance-docking` (Child #3) wires `ExtDockHub.hasUnsavedDrafts()` into `WsRail.leaveGuard` and `window.wsNativeCloseReady()` while intentionally keeping `agents-plugin-tool/desktop/` out of Child #3's scope.

## Decisions

- **(5373) Top-level reload/leave unsaved-draft warning must work in both browser and Electron:** Confirmed by Owner (`(5373)=a` / Office `(5312)=a`). Unsaved drafts surfaced by `WsRail.leaveGuard` (`beforeunload`) and `window.wsNativeCloseReady()` must warn the user before top-level reload or unload in Electron Desktop as well as in regular browsers.
- **Clean two-part scope split with Child #3 (`261216-feat-ext-chat-mail-hub-multi-instance-docking`):** Child #3 owns renderer/browser draft registration (`WsRail.leaveGuard` + `window.wsNativeCloseReady()`) and does not touch `agents-plugin-tool/desktop/`; this ticket owns the Electron Desktop reload and `will-prevent-unload` handling.
- **Non-overlap with `261210-feat-electron-ctrl-r-card-routing`:** That sibling `ready/` ticket owns plain `CmdOrCtrl+R` keyboard routing to focused cards, removal of the `MENU.RELOAD` accelerator (`tray-menu.cjs:102`), nested-frame handling, and preview-card reload behavior, while explicitly preserving menu-clicked `MENU.RELOAD` and `MENU.FORCE_RELOAD`. This ticket must not duplicate or alter keyboard card routing; it adds Electron-level leave/unload protection for top-level reload actions and renderer `beforeunload` events.
- **(5394) Guard both `MENU.RELOAD` and `MENU.FORCE_RELOAD` (`CmdOrCtrl+Shift+R`) against unsaved drafts:** Confirmed by Owner (`(5394)=a`). Both `MENU.RELOAD` and `MENU.FORCE_RELOAD` must prompt with a native confirmation dialog when unsaved drafts exist; once the user confirms, immediately proceed with reload / cache-ignoring force reload. *Rejected:* leaving `MENU.FORCE_RELOAD` unguarded as an immediate bypass.
- **(5395) Implement Electron reload guard via `webContents.on('will-prevent-unload')` + existing `close.cjs` `draftReady()`:** Confirmed by Owner (`(5395)=ok`). Attach a `webContents.on('will-prevent-unload', ...)` native confirmation dialog handler on dashboard webContents and coordinate `MENU.RELOAD` / `MENU.FORCE_RELOAD` with the existing `close.cjs` `draftReady()` (`window.wsNativeCloseReady()`) handshake so menu reloads, renderer reloads (`location.reload()`), and top-level navigations share one guard path without duplicate confirmation dialogs. *Rejected:* adding a separate custom reload-only IPC hook instead of `will-prevent-unload` + `draftReady()`.
- **Compatibility tier: T0 (transparent):** Desktop-local main-process Electron reload/unload handling only; no MCP tool, `/mcp` hello, store schema, or wire-protocol change.

## Constraints

- Coordinate cleanly with `261210-feat-electron-ctrl-r-card-routing` (which edits `agents-plugin-tool/desktop/electron/main.cjs` and `tray-menu.cjs`): do not reimplement `CmdOrCtrl+R` card routing, accelerator removal, or preview-card reload logic here.
- Recovery pages (`retry()` branch in `main.cjs:683-699`) have no live dashboard draft state and must continue retrying immediately without blocking on draft confirmation.
- Follow Desktop/JS test rules (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`): no fixed sleep timeouts or per-test timeout literals; extend existing fake-window harnesses (`agents-plugin-tool/desktop/test/main.test.cjs:556`, `close.test.cjs:22,99,132,237`).
- Never suppress legitimate reload/navigation once the user confirms discarding drafts, and never leave the document stuck inert if the user cancels reload.

## Phases

### Phase 1: Guard Electron top-level reloads and renderer `beforeunload` against unsaved drafts

- Add `webContents.on('will-prevent-unload', ...)` native confirmation dialog handling and coordinate `MENU.RELOAD` and `MENU.FORCE_RELOAD` with existing `close.cjs` `draftReady()` (`window.wsNativeCloseReady()`) for Desktop main/secondary windows hosting Werkschaft dashboard views, ensuring no duplicate confirmation dialogs fire when both `draftReady()` and `beforeunload` participate.
- Ensure that when `WsRail.leaveGuard` (`beforeunload`) or `window.wsNativeCloseReady()` reports unsaved drafts (including extension dock hub drafts wired by `261216-feat-ext-chat-mail-hub-multi-instance-docking`), triggering `MENU.RELOAD`, `MENU.FORCE_RELOAD`, renderer `location.reload()`, or top-level navigation prompts the user with a native confirmation dialog:
  - Cancel keeps the current page intact and interactive (not inert) with unsaved drafts preserved.
  - Confirm proceeds immediately with the reload/navigation (`reloadIgnoringCache()` for `MENU.FORCE_RELOAD`).
- Ensure that when no unsaved drafts exist (or when a recovery page runs `retry()`), reloads proceed immediately with no confirmation dialog.
- Add unit tests under `agents-plugin-tool/desktop/test/` (`main.test.cjs` / `close.test.cjs`) covering:
  - `will-prevent-unload` prompt cancel vs confirm behavior (preventing vs allowing unload without duplicate dialogs).
  - `MENU.RELOAD` and `MENU.FORCE_RELOAD` with dirty drafts (cancel vs confirm) vs clean state vs recovery page `retry()`.
  - Canceling reload leaves the document interactive rather than permanently inert.
- Verify with the Desktop test suite (`node --test` under `agents-plugin-tool/desktop/`).

