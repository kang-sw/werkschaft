---
title: Electron 렌더러 먹통·프리로드·타이틀바 크래시 복구 및 트레이 탈출구 강화
related:
  261210-feat-electron-ctrl-r-card-routing: coordinates Ctrl+R main-process fallback when dashboard renderer is dead or unresponsive
  261215-feat-frontend-whitescreen-crash-detection-and-recovery: extends prior render-process-gone recovery to unresponsive hangs, preload errors, titlebar view, and tray actions
  261216-bug-electron-reload-will-prevent-unload-and-draft-guard: overlapping reload path (todo/; guards MENU.RELOAD and MENU.FORCE_RELOAD with a draftReady native confirmation in main.cjs)
  261122-feat-werkschaft-tray-notifications-full-quit: overlapping tray surface (ready/; edits tray-menu.cjs and main.cjs tray wiring)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: acf0d70013846761
sage-review-completeness-reviewed: acf0d70013846761
completed: 2026-12-24
---

# Harden Electron renderer freeze, preload, titlebar, and tray recovery paths

## Background

When the Electron frontend page freezes or fails without cleanly terminating its OS renderer process, users can be left completely stuck with no in-window or tray escape hatch:

1. **No recovery for persistent `unresponsive` hangs (`agents-plugin-tool/desktop/electron/main.cjs:381-392, 325-328`):** Current `develop` handles hard `render-process-gone` exits (auto-reloading and escalating to the local recovery card on the 3rd loss in 60s, `main.cjs:404-423`, `main-policy.cjs:282` `recordRendererCrash`), **but** `win.on('unresponsive')` only flushes crash breadcrumbs (`onRendererIncident`) and performs zero reload, prompt, reconnect, or recovery-card escalation.
2. **No recovery for `preload-error` (`main.cjs:393-395`):** Preload failures also only record diagnostics and never reload or transition to the recovery card.
3. **No tray recovery actions & unprotected Windows custom titlebar (`tray-menu.cjs:86-96`, `window-chrome.cjs:111-120, 134-145, 240-251, 415-416`):** On Windows/Linux unified chrome, the native menu bar is hidden and the custom title strip runs in a separate `WebContentsView` with no `render-process-gone` / `unresponsive` / `did-fail-load` / `preload-error` recovery listener (only load-failure logging); Alt/F10 menu opening relies on `before-input-event`. Meanwhile, the system tray context menu only exposes Show, Update Check, Diagnostics, Close, and Full Quit — offering no Reload, Force Reload, or Reopen Window action when the page or custom titlebar freezes.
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
- **(7349) Force Reload kills the hung renderer before reloading (technical, auto-confirmed from design review):** The unresponsive-dialog and tray Force Reload call `webContents.forcefullyCrashRenderer()` and then reload, so the reload runs in a fresh renderer process (`recover({reload:true})` ends at `main.cjs:649` `contents.reloadIgnoringCache()` inside the same process). Mark the kill as user-initiated before crashing so the `render-process-gone` handler (`main.cjs:404-423`) neither auto-reloads a second time nor counts the loss in `policy.recordRendererCrash` toward the 3-in-60s latch. The marker is consumed by the matching `render-process-gone` event and cleared when the window or contents is destroyed without that event, so a later real crash is never treated as user-initiated.
  - **Rejected:** `reloadIgnoringCache()` alone on a hung renderer - it reloads inside the same blocked process.
- **(7360) Per-platform titlebar fallback (technical, auto-confirmed from design review):** After the strip retry cap, call `setMenuBarVisibility(true)` only where it is effective, and keep the dashboard-contents Alt/F10 `Menu.popup` path (`window-chrome.cjs:240-251`, dashboard `before-input-event` listener at `:251`) as the in-window fallback on frameless Linux (`frame:false`, custom caption buttons `customCaps`, `:128`) and hidden-titlebar Windows (`window-chrome.cjs:26-29`). The tray actions remain the guaranteed escape hatch.
- **(7361) Dedicated tray dispatch branches (technical, auto-confirmed from design review):** New tray kinds for Force Reload and Reopen Window get their own branches in `menuAction` (`main.cjs:685-692`), which today sends every tray kind other than `show` / `check-updates` to `exitCtl.exit(tray.exit)` / `quitNow()`.
- **(7362) Reopen Window semantics (technical, auto-confirmed from design and completeness review):** Reopen Window creates a new main window via `createMainWindow` (`main.cjs:179-236`) with the old window's bounds and the pinned dashboard URL, then destroys (not closes; the `close` handler hides to the tray) the old `BrowserWindow`, attaching bridges, strip, BrowserCards and breadcrumbs exactly once for the new window. Secondary windows stay open and untouched. The fresh `host.crashes` ring resetting the latch window is accepted for this user-initiated action.
- **(7364) Numeric bounds (technical, auto-confirmed from completeness review):** Unresponsive threshold defaults to 10 s through an injectable clock/timer option. The title-strip recovery cap is 3 recreations within 60 s before the fallback in (7360). `preload-error` shares the main window crash ring (`state.main.crashes`, `policy.recordRendererCrash`) with `render-process-gone`, per (7279) item 2 "same bounded retry + recovery-card escalation path".
- **(7365) Verification additions (technical, auto-confirmed from design and completeness review):** Add tests that (a) healthy-dashboard plain `Ctrl+R` still reaches `261210` card routing (`attachDashboardCardReload` sending `DASHBOARD.CARD_RELOAD`), (b) tray Force Reload / Reopen Window clicks never reach `exitCtl.exit` or `quitNow`, (c) new tray and dialog label keys exist in both `i18n-en.cjs` and `i18n-ko.cjs`, and (d) a user-initiated forced crash triggers exactly one reload and no latch count.

- **(7347) Keep Waiting behavior (confirmed):** Keep Waiting re-arms the threshold timer once; if the window is still unresponsive when it expires, the dialog appears one more time, and a second Keep Waiting stays silent until the next `unresponsive` transition (tray recovery actions stay available). Bounds prompts to two per episode.
  - **Rejected:** Staying silent after the first Keep Waiting until the next transition (abandons a long hang to the tray only).
- **(7348) Draft guard for recovery actions (confirmed, Option a):** With a healthy dashboard renderer, tray Force Reload / Reopen Window and the `Ctrl+R` path go through the shared reload guard path of `261216-bug-electron-reload-will-prevent-unload-and-draft-guard` ((5394) `draftReady` confirmation, once it lands). When the renderer is unhealthy (unresponsive, crashed, failed-to-load, or on the recovery page), skip the `draftReady` IPC query; the explicit native dialog choice or tray click is the consent, and the dialog text warns that unsaved changes may be lost.
  - **Rejected:** `(b)` Always attempting `draftReady` with a short bounded timeout; `(c)` never consulting the draft guard for these actions.
- **(7366) Healthy-state path before `261216` lands (technical, auto-confirmed from completeness review):** Until the `261216` guard exists, the healthy-state recovery actions keep the current `MENU.RELOAD` / `MENU.FORCE_RELOAD` behavior (`main.cjs:698-715`, direct reload with no draft prompt) and call into the shared guard path once it lands; this ticket does not block on `261216`.
- **(7363) Secondary windows scope (confirmed, Option a):** The unresponsive dialog, `preload-error` escalation, and Reopen Window apply to the main dashboard window only; secondary windows keep their current behavior (reload on `render-process-gone`, log-only on hangs).
  - **Rejected:** `(b)` Applying the unresponsive dialog to secondary windows.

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
  - Secondary windows are out of scope for the unresponsive dialog, `preload-error` escalation, and Reopen Window per (7363).
  - Keep tray/dialog labels localized across all supported desktop locale tables (or existing desktop i18n mechanism). Evidence: desktop tables are `agents-plugin-tool/desktop/electron/i18n-en.cjs` and `i18n-ko.cjs` (loaded via `i18n.cjs`); `tray.reload` / `tray.forceReload` keys already exist at `i18n-en.cjs:138-139`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- e453711a97 (2026-12-24, commit): "Removed CmdOrCtrl+R accelerator from MENU.RELOAD while preserving clickable MENU.RELOAD and CmdOrCtrl+Shift+R MENU.FORCE_RELOAD so terminal 0x12 and composer bang-history receive native Ctrl+R." — bearing: constrains
- 261215-feat-frontend-whitescreen-crash-detection-and-recovery (2026-12-15, Decisions): "(4463)=a (Owner confirmed 2026-12-15, scheduled as v0.55.9 Target #3, T0 patch-safe, disjoint from Targets #1 and #2): Build full frontend white-screen/crash detection and auto-recovery scope" — bearing: supports
- 2c26cddc3f (2026-12-15, commit): "BrowserCards wires render-process-gone, unresponsive, and responsive per child WebContents without touching main crash counters, guards late dead-renderer events" — bearing: constrains
- a751a932a4 (2026-12-15, commit): "Owning views alone trigger Type 5 snapshots to avoid duplicate app-level flushes." — bearing: constrains
- 8357cdcd36 (2026-12-15, commit): "Bind the refresh to the latched incident, host and recorded local card. The updater can defer presentation, and refreshing via showRecovery preserves the current navigation." — bearing: constrains
- ab67f5683c (2026-12-23, commit): "never probe/enumerate/signal real live processes — all verification used injected synthetic spawn seams only" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/desktop/electron/main.cjs, window-chrome.cjs, tray-menu.cjs, card-reload-shortcut.cjs, i18n-en.cjs, i18n-ko.cjs, plus a new helper module and desktop/test files |
| scope.surface | internal | Electron desktop shell main-process, menu, and window-chrome logic only; T0 constraint excludes MCP, daemon HTTP, and storage changes |
| scope.new_public_symbol | no | New tray menu ids and helper module exports stay internal to agents-plugin-tool/desktop/electron |
| scope.new_type_contract | no | No wire, IPC schema, or store shape change named by the phase |
| scope.test_surface | new-files | Phase adds helper-module unit tests; existing desktop/test/tray-menu.test.cjs, window-chrome.test.cjs, main.test.cjs, main-crash-recovery-async.test.cjs, main-harness.cjs |
| complexity.reuse_points | confirmed | recover main.cjs:595, latchCrashRecovery main.cjs:516, onRendererIncident main.cjs:325, policy.recordRendererCrash main-policy.cjs:282, MENU.FORCE_RELOAD tray-menu.cjs:114, attachDashboardCardReload card-reload-shortcut.cjs:125 |
| complexity.side_effect_risk | high | Reopen Window recreates the BrowserWindow and main-process Ctrl+R interception overlaps 261210 terminal and card Ctrl+R routing and the 3-in-60s latch |
| risk.correctness | high | Timer, dialog dedupe, and responsive, closed, and render-process-gone races plus titlebar retry cap and latch interplay |
| risk.fit | moderate | Must coordinate with landed 261210 card routing, todo 261216 reload draft guard, and ready 261122 tray work on the same files |
| risk.test | moderate | Node unit tests with injectable timers cover logic; real hangs and titlebar crashes are only exercised via stubs and main-harness.cjs |
| risk.security_or_contract | low | T0 desktop-local change with no MCP, daemon HTTP, or storage surface per Constraints |

## Phases

### Phase 1: Add unresponsive dialog recovery, preload/titlebar recovery, tray escape actions, and unhealthy-state Ctrl+R fallback

- **Goal:** Guarantee that a hung renderer, preload failure, dead custom titlebar, or crashed dashboard page can always be recovered cleanly in 1–2 actions without force-killing Electron or losing the daemon.
- **Required changes:**
  1. **Sustained `unresponsive` recovery controller (`main.cjs` + helper module):**
     - Start a bounded injectable timer on `win.on('unresponsive')` (cancelled immediately on `win.on('responsive')`, `closed`, or `render-process-gone`).
     - When the threshold (10 s default, injectable, per (7364)) elapses while still unresponsive, open one non-duplicated native `dialog.showMessageBox` offering **Force Reload** (`forcefullyCrashRenderer()` then reload, marked user-initiated per (7349)), **Reopen Window** (recreate `BrowserWindow` attached to the same live daemon without restarting daemon, per (7362)), and **Keep Waiting** (re-arms the timer once, shows the dialog one more time if still unresponsive, then stays silent until the next transition, per (7347)). Applies to the main dashboard window only per (7363). Before Force Reload / Reopen Window, apply the (7348) draft-guard rule (unhealthy renderer: no `draftReady` query, dialog warns about unsaved changes).
  2. **`preload-error` and custom titlebar recovery (`main.cjs`, `window-chrome.cjs`):**
     - Route `webContents.on('preload-error')` through the bounded retry + 3-in-60s crash-recovery card path (preserving breadcrumb capture).
     - Wire `render-process-gone`, `unresponsive`, and `did-fail-load` listeners onto the unified title-strip `WebContentsView` in `window-chrome.cjs`: recreate/reload the strip with a bounded retry cap (3 within 60 s per (7364)), falling back to revealing the native application menu bar (`setMenuBarVisibility(true)`) where effective and the dashboard Alt/F10 `Menu.popup` path otherwise, per (7360), if strip recovery fails repeatedly.
  3. **System tray recovery menu items (`tray-menu.cjs`, `main.cjs`):**
     - Add localized **Force Reload** and **Reopen Window** actions to the tray context menu, wired to the active/main window recovery handlers without affecting the live daemon, through dedicated `menuAction` branches per (7361), applying the (7348) draft-guard rule (healthy: shared `261216` guard path; unhealthy: skip `draftReady`).
  4. **Main-process `Ctrl+R` unhealthy-state fallback (`main.cjs`, `tray-menu.cjs`, `card-reload-shortcut.cjs`; `261210` has landed in `.done/`):**
     - Ensure that when the dashboard `webContents` is crashed, unresponsive, failed-to-load, or on the local recovery page, plain `CmdOrCtrl+R` routes through main-process recovery rather than relying on the dead/frozen renderer, while preserving `261210` card-level `Ctrl+R` routing whenever the dashboard is healthy.
- **Verification:**
  - Add automated Node unit tests covering:
    1. `unresponsive` -> `responsive` before threshold cancels prompt (no dialog shown).
    2. Sustained `unresponsive` triggers one deduplicated dialog; Force Reload calls recovery reload; Reopen Window recreates the window against the existing daemon; Keep Waiting leaves window intact.
    3. `preload-error` triggers bounded retry and escalates to crash-recovery card on repeated failures.
    4. Unified title-strip `WebContentsView` crash recreates the strip and, after the retry cap, applies the per-platform fallback from (7360) (native menu bar where effective, dashboard Alt/F10 `Menu.popup` on frameless Linux and hidden-titlebar Windows).
    5. Tray menu exposes Force Reload and Reopen Window and invokes the main-process recovery handlers without restarting the daemon.
    6. Unhealthy/crashed/recovery-page state allows main-process recovery on `Ctrl+R` and `Ctrl+Shift+R`.
    7. Keep Waiting re-arms once and shows the dialog a second time, then stays silent until the next transition (7347); healthy-state tray Force Reload goes through the draft-guard path while unhealthy-state recovery skips `draftReady` (7348); secondary-window hangs do not open the dialog (7363).
    8. The (7349) user-initiated marker is cleared on window/contents destruction, so a later real crash still auto-reloads and counts toward the latch.
    9. The (7365) additions: healthy plain `Ctrl+R` still reaches `261210` card routing; tray recovery clicks never reach exit/quit; new label keys exist in `i18n-en.cjs` and `i18n-ko.cjs`; a user-initiated forced crash reloads exactly once without a latch count.
  - Run `agents-plugin-tool/desktop` unit test suite (`npm test --prefix agents-plugin-tool/desktop`, which runs `node --test "test/*.test.cjs" ...` per `desktop/package.json:9`) + any affected JS checks.

### Result (6eb21a879e) - 2026-12-24

What landed (`agents-plugin-tool/desktop/`, range `5f5de23c01..6eb21a879e`):
- `e19110876a`: new pure module `electron/renderer-recovery.cjs`. It holds `createUnresponsiveWatch` and `createFailureCap`. The watch is deduped per window with states idle/armed/prompting/silent, a 10 s injectable threshold and at most 2 prompts per episode (7347). Its AbortController lives in the module so `responsive`, a crash or close dismisses the native dialog, and a late answer is ignored. `createFailureCap` allows 3 recreations in 60 s; the 4th failure falls back. Also in this commit:
  - `card-reload-shortcut.cjs` gains `isReloadShortcut`. `attachDashboardCardReload` gains `isUnhealthy`/`onUnhealthyReload` and runs ahead of the unchanged 261210 card routing.
  - The tray gains `TRAY.FORCE_RELOAD` / `TRAY.REOPEN_WINDOW` with action kinds `force-reload` / `reopen-window`.
  - New en/ko keys: `tray.reopenWindow` and `recovery.unresponsive.*`.
- `d0eb2beccb`: `window-chrome.cjs` title-strip recovery.
  - A strip renderer that dies or fails to load is reloaded with `loadFile`, capped at 3 in 60 s.
  - A strip hang past the threshold gets `forcefullyCrashRenderer`, and the crash that follows does the counting.
  - Past the cap, the strip is detached for good and its webContents closed. `setMenuBarVisibility(true)` runs only where `nativeMenuBarEffective` holds; with today's owned-strip options that is always false, and the hook is kept for (7360). Otherwise the dashboard Alt/F10 path pops the application submenu with `Menu.popup`.
- `6b15182ce5`: `main.cjs` integration.
  - The main window only (7363) shows the native unresponsive dialog: Keep Waiting, Force Reload, Reopen Window, with an unsaved-changes warning.
  - The (7349) `userKill` marker is consumed first in `render-process-gone`: exactly one recovery, no `recordRendererCrash` entry. It is cleared on `closed`/`destroyed`.
  - `preload-error` shares the main crash ring and latch through the extracted `lost()` helper.
  - `dashboardUnhealthy()` covers unresponsive, renderer gone, load failed, latched card, or a non-Dashboard page. `recoverMain()` routes to the kill path, `retry()`, `recover({reload:true})` or `healthyReload()`.
  - `healthyReload()` is the single 261216 seam (7366).
  - Tray dispatch has dedicated branches (7361) and never reaches `exitCtl.exit`/`quitNow`.
  - Reopen Window (7362) disposes the old strip (it owns global ipc handles) and closes the old cards, then runs `createMainWindow({bounds,...})`, then calls `destroy()` on the old window, then reattaches to the pin without `runtime.recover()`.
  - When the dashboard is unhealthy, main-process Ctrl+R / Ctrl+Shift+R and the View menu reloads run main-process recovery.
  - `test/main-harness.cjs` core allowlist now includes `./renderer-recovery.cjs`.
- `6eb21a879e` (review R1 repairs):
  - A healthy Reopen Window now goes through the `healthyReopen()` draft guard (`exitCtl.draftReady({requester:'page'})`, re-entrancy guarded); unhealthy and dialog Reopen skip it (7348).
  - `loadFailed` is cleared only on a main-frame `did-navigate`.
  - Reopen keeps normal bounds, maximized and fullscreen state.
  - The strip webContents is closed on failover.
  - The matcher is deduplicated, the i18n groups are tidied, and test gaps are filled.

Verification:
- `npm test` (desktop) at `6eb21a879e`: 1208 tests, 1194 pass, 8 fail, 6 skipped. All 8 failures are `Cannot find module 'resedit'` in `package-win.test.cjs` / `windows-version-info.test.cjs`: `node_modules` is absent in the pooled worktree. A `git archive` export of base `5f5de23c01` gives the same 18 tests / 10 pass / 8 fail for those two files.
- `go test ./internal/frontendcontract -run 'JS|Js|Wait'` (JS testwait ratchet): ok.
- Review: full (lead-selected).
  - Round 1 over `5f5de23c01..6b15182ce5` with correctness, fit, test and performance at `:large`: 1 Important (healthy Reopen bypassed the draft guard), now fixed, plus Minors.
  - Round 2 correctness at `:large` over repair `6b15182ce5..6eb21a879e` (full `5f5de23c01..6eb21a879e`): clean.
  - No escalation signals.

Decisions:
- Strip "recreate" means `loadFile` on the same WebContentsView: a fresh renderer that keeps the ipc and listener registrations.
- A plain Ctrl+R on an unresponsive dashboard is the user's consent to kill and reload (7348 item 4).
- Main-process recovery tests live in the new `test/main-renderer-recovery.test.cjs`, because `main.test.cjs` is already ~79 KB.
- Not addressed, and outside the required changes: background item 5 (`child-process-gone` recovery hooks). Also deferred: two performance Minors, `bridges.attachAttention` keeping one tiny closure per Reopen (off-diff) and the `forcefullyCrashRenderer` process-sharing note.
