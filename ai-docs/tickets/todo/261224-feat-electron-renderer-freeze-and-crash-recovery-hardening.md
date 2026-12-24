---
title: Electron 렌더러 먹통·프리로드·타이틀바 크래시 복구 및 트레이 탈출구 강화
related:
  261210-feat-electron-ctrl-r-card-routing: coordinates Ctrl+R main-process fallback when dashboard renderer is dead or unresponsive
  261215-feat-frontend-whitescreen-crash-detection-and-recovery: extends prior render-process-gone recovery to unresponsive hangs, preload errors, titlebar view, and tray actions
---

# Harden Electron renderer freeze, preload, titlebar, and tray recovery paths

## Background

When the Electron frontend page freezes or fails without cleanly terminating its OS renderer process, users can be left completely stuck with no in-window or tray escape hatch:

1. **No recovery for persistent `unresponsive` hangs (`agents-plugin-tool/desktop/electron/main.cjs:384-387, 325-328`):** Current `develop` handles hard `render-process-gone` exits (auto-reloading and escalating to the local recovery card on the 3rd loss in 60s, `main.cjs:400-419`), **but** `win.on('unresponsive')` only flushes crash breadcrumbs (`onRendererIncident`) and performs zero reload, prompt, reconnect, or recovery-card escalation.
2. **No recovery for `preload-error` (`main.cjs:389-391`):** Preload failures also only record diagnostics and never reload or transition to the recovery card.
3. **No tray recovery actions & unprotected Windows custom titlebar (`tray-menu.cjs:86-96`, `window-chrome.cjs:111-120, 134-145, 240-251, 415-419`):** On Windows/Linux unified chrome, the native menu bar is hidden and the custom title strip runs in a separate `WebContentsView` with no `render-process-gone` / `unresponsive` / `did-fail-load` / `preload-error` recovery listener (only load-failure logging); Alt/F10 menu opening relies on `before-input-event`. Meanwhile, the system tray context menu only exposes Show, Update Check, Diagnostics, Close, and Full Quit — offering no Reload, Force Reload, or Reopen Window action when the page or custom titlebar freezes.
4. **Interaction with `261210-feat-electron-ctrl-r-card-routing` (`tray-menu.cjs:113`, `card-reload-shortcut.cjs:113-137`):** Removing the plain `CmdOrCtrl+R` native application-menu accelerator for card-level routing leaves plain `Ctrl+R` dependent on live `before-input-event` / renderer routing; if the dashboard renderer is dead, unresponsive, or on the recovery card, plain `Ctrl+R` does nothing unless main-process fallback intercepts it (`Ctrl+Shift+R` alone remained native).
5. **Diagnostics gap on `child-process-gone` (`crash-diagnostics.cjs:132-140`):** Utility/GPU child-process losses are logged without recovery hooks.

## Decisions

- **(7279) Implement all four Electron crash/freeze recovery layers together as a standalone T0 ticket:**
  1. **Staged recovery for sustained `unresponsive` hangs:** When `win.on('unresponsive')` persists beyond a bounded threshold (e.g. 10–15s, cancelled immediately if `responsive` fires first), display an OS-native Electron dialog (`dialog.showMessageBox`) offering explicit user choices — **Force Reload**, **Reopen Window (recreate renderer)**, or **Keep Waiting** — so users can recover immediately without force-killing the app and without silently discarding in-progress drafts during transient stalls.
  2. **`preload-error` and unified custom titlebar recovery:** Route `webContents.on('preload-error')` through the same bounded retry + recovery-card escalation path as `render-process-gone`. Attach `render-process-gone` / `unresponsive` / `did-fail-load` recovery to the unified title-strip `WebContentsView` (`window-chrome.cjs`) so a crashed titlebar recreates cleanly and falls back to exposing the native menu bar if repeated recreation fails.
  3. **Always-available system tray recovery actions:** Add **Force Reload (`Ctrl+Shift+R`)** and **Reopen Window (Recreate Renderer)** items to the tray context menu (`tray-menu.cjs:86-96`) so users always have a 2-click mouse recovery escape hatch even when both the dashboard page and custom titlebar are frozen.
  4. **Main-process `Ctrl+R` fallback for unhealthy dashboard states:** Coordinate with `261210-feat-electron-ctrl-r-card-routing` so that whenever the dashboard `webContents` is crashed, unresponsive, failed-to-load, or showing the local recovery card, plain `CmdOrCtrl+R` (in addition to `CmdOrCtrl+Shift+R`) is handled by the main process to trigger full dashboard recovery instead of dying inside the unresponsive renderer.
  - **Rejected:**
    - `(b)` Minimal tray + preload-error only (leaving `unresponsive` hangs and custom titlebar crashes without guided/automatic recovery).
    - `(c)` Silent automatic force-reload on `unresponsive` after a timeout without asking the user (risks destroying unsaved user drafts during temporary main-thread stalls).
- **(7280) Schedule post-`v0.56.2` cut:** Per settled cut decision `(7200)`, keep `v0.56.2` locked to the 4 agreed bug/security fixes and queue this ticket as the top-priority post-`v0.56.2` desktop stabilization item in `todo/`.
  - **Rejected:** `(b)` Adding as a 5th gate inside `v0.56.2` (delays the urgent `v0.56.2` patch release).

## Constraints

- **Compatibility tier:** `T0` transparent (Electron desktop shell main-process/menu/window-chrome logic only; no MCP wire protocol, daemon HTTP API, or on-disk storage schema changes).
- **Conventions:**
  - `ai-docs/manuals/desktop-canary.md`
  - `ai-docs/manuals/testing.md` (no fixed sleeps/timeouts in tests; use injectable clocks/timers for unresponsive threshold tests)
- **Safety invariants:**
  - Never silently auto-reload an `unresponsive` window without explicit user consent from the native dialog (preserve unsaved drafts on transient pauses).
  - Deduplicate native unresponsive dialogs (at most one active dialog per window; dismiss or suppress cleanly if `responsive` fires or the window closes).
  - Do not disturb or restart the background `ws-mcp` daemon when Force Reload or Reopen Window runs from the tray or recovery dialog.
  - Preserve `261215` bounded 3-in-60s crash-recovery latch behavior so reload loops never spin indefinitely.
  - Keep tray/dialog labels localized across all supported desktop locale tables (or existing desktop i18n mechanism).

## Phases

### Phase 1: Add unresponsive dialog recovery, preload/titlebar recovery, tray escape actions, and unhealthy-state Ctrl+R fallback

- **Goal:** Guarantee that a hung renderer, preload failure, dead custom titlebar, or crashed dashboard page can always be recovered cleanly in 1–2 actions without force-killing Electron or losing the daemon.
- **Required changes:**
  1. **Sustained `unresponsive` recovery controller (`main.cjs` + helper module):**
     - Start a bounded injectable timer on `win.on('unresponsive')` (cancelled immediately on `win.on('responsive')`, `closed`, or `render-process-gone`).
     - When the threshold elapses while still unresponsive, open one non-duplicated native `dialog.showMessageBox` offering **Force Reload** (`reloadIgnoringCache` / `recover({reload:true})`), **Reopen Window** (recreate `BrowserWindow` attached to the same live daemon without restarting daemon), and **Keep Waiting** (re-arms timer once or stays silent until next transition).
  2. **`preload-error` and custom titlebar recovery (`main.cjs`, `window-chrome.cjs`):**
     - Route `webContents.on('preload-error')` through the bounded retry + 3-in-60s crash-recovery card path (preserving breadcrumb capture).
     - Wire `render-process-gone`, `unresponsive`, and `did-fail-load` listeners onto the unified title-strip `WebContentsView` in `window-chrome.cjs`: recreate/reload the strip with a bounded retry cap, falling back to revealing the native application menu bar (`setMenuBarVisibility(true)`) if strip recovery fails repeatedly.
  3. **System tray recovery menu items (`tray-menu.cjs`, `main.cjs`):**
     - Add localized **Force Reload** and **Reopen Window** actions to the tray context menu, wired to the active/main window recovery handlers without affecting the live daemon.
  4. **Main-process `Ctrl+R` unhealthy-state fallback (`main.cjs`, `tray-menu.cjs`, `card-reload-shortcut.cjs` when `261210` is present):
     - Ensure that when the dashboard `webContents` is crashed, unresponsive, failed-to-load, or on the local recovery page, plain `CmdOrCtrl+R` routes through main-process recovery rather than relying on the dead/frozen renderer, while preserving `261210` card-level `Ctrl+R` routing whenever the dashboard is healthy.
- **Verification:**
  - Add automated Node unit tests covering:
    1. `unresponsive` -> `responsive` before threshold cancels prompt (no dialog shown).
    2. Sustained `unresponsive` triggers one deduplicated dialog; Force Reload calls recovery reload; Reopen Window recreates the window against the existing daemon; Keep Waiting leaves window intact.
    3. `preload-error` triggers bounded retry and escalates to crash-recovery card on repeated failures.
    4. Unified title-strip `WebContentsView` crash recreates the strip and falls back to visible native menu bar after retry cap.
    5. Tray menu exposes Force Reload and Reopen Window and invokes the main-process recovery handlers without restarting the daemon.
    6. Unhealthy/crashed/recovery-page state allows main-process recovery on `Ctrl+R` and `Ctrl+Shift+R`.
  - Run `agents-plugin-tool/desktop` unit test suite + any affected JS checks.
