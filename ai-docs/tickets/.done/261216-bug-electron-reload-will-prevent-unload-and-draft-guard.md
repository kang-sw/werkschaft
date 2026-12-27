---
title: "Electron 최상위 리로드·창 닫기·이동 beforeunload 이탈 경고(will-prevent-unload) 및 저장 중 가드 오발동 수정"
related:
  261216-feat-ext-chat-mail-hub-multi-instance-docking: .done; companion renderer/browser leave-guard ticket wiring ExtDockHub.hasUnsavedDrafts() into WsRail.leaveGuard and window.wsNativeCloseReady()
  261210-feat-electron-ctrl-r-card-routing: .done; sibling Electron ticket owning plain CmdOrCtrl+R card routing and MENU.RELOAD accelerator removal while preserving menu-clicked MENU.RELOAD and MENU.FORCE_RELOAD
  261225-feat-capture-overlay-clipboard-copy-and-paste-restore: .done; real-Electron ThinkPad acceptance surfaced silent window-close/navigation veto (lead decision (8141))
  261226-bug-electron-silent-beforeunload-veto-on-window-close: .dropped; consolidated into this ticket per Owner (7614)=a
  261224-feat-electron-renderer-freeze-and-crash-recovery-hardening: .done; owns the healthyReload()/healthyReopen() seams and decisions (7348)/(7366) routing healthy tray Force Reload, Reopen Window and Ctrl+R recovery through this ticket's guard
  261226-chore-capture-overlay-windows-harness-geometry: todo; edits the same real-Electron harness window-camera.electron.cjs (step 4 geometry assertions); no ordering dependency
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 43fe2cf47164e4a7
sage-review-completeness-reviewed: 43fe2cf47164e4a7
promoted: 2026-12-26
completed: 2026-12-26
---

# Electron Top-Level Reload, Window Close, and Navigation `beforeunload` Unsaved-Draft Leave Guard (`will-prevent-unload`)

## Background

Werkschaft Desktop protects unsaved drafts on app exit (tray Close / Full quit, user quit) and updater restarts via `close.cjs` `draftReady()` (`agents-plugin-tool/desktop/electron/close.cjs:211-222`, used by `draftsSaved()` `close.cjs:312-318`, `exit()` `close.cjs:467-491` and the updater hook `updaterDraftReady()` `close.cjs:502-515`), which calls `window.wsNativeCloseReady()` (`dashboard-lifecycle.js:217-237`) in the renderer while the document is made inert (`close.cjs:161-179`, released by `releaseDocument()` `close.cjs:224-231`). The main window's X-close hides to tray (`main.cjs:245-249`), so a dashboard `beforeunload` on window close arises from secondary windows (`openSecondary()` `main.cjs:316-328`). However, top-level reload, window close, and renderer `beforeunload` paths currently bypass or silently drop unsaved-draft protection in Electron, and the renderer draft guard transiently misfires during an in-flight save:

1. `agents-plugin-tool/desktop/electron/main.cjs:874-894` (`menuAction`) handles `MENU.RELOAD` and `MENU.FORCE_RELOAD` together: an unhealthy main dashboard goes to `recoverMain()` (`main.cjs:771-782`; recovery/local page → `retry()` `main.cjs:599-602`), a healthy main dashboard without a focused card goes to the `healthyReload()` seam (`main.cjs:734-741`, direct `reload()` / `reloadIgnoringCache()`, comment reserves it for this ticket's guard per 261224 `(7366)`), and secondary windows / focused browser cards call `reload()` / `reloadIgnoringCache()` directly (`main.cjs:887-892`) — none runs `draftReady()` or confirms unsaved drafts. Tray Force Reload reaches the same `healthyReload()` seam through `trayRecover()` (`main.cjs:839-844`); healthy Reopen Window already asks `exitCtl.draftReady({ requester: 'page' })` in `healthyReopen()` (`main.cjs:749-769`).
2. There is no `webContents.on('will-prevent-unload', ...)` handler in product code under `agents-plugin-tool/desktop/electron/` (only the acceptance harness listens: `desktop/test/acceptance/window-camera.electron.cjs:941,960`). `wireContents()` (`main.cjs:349`) wires both main and secondary dashboard webContents. When the renderer's `WsRail.leaveGuard` (`beforeunload`) calls `event.preventDefault()` because unsaved chat, mail, or extension drafts exist, Electron silently cancels close, reload, or navigation with no user confirmation dialog rather than prompting the user to stay or leave.
3. Companion ticket `261216-feat-ext-chat-mail-hub-multi-instance-docking` (`.done`, Child #3) wired `ExtDockHub.hasUnsavedDrafts()` into `WsRail.leaveGuard` and `window.wsNativeCloseReady()` while intentionally keeping `agents-plugin-tool/desktop/` out of Child #3's scope.
4. During real-Electron acceptance of `261225-feat-capture-overlay-clipboard-copy-and-paste-restore` on the ThinkPad (Windows 11, Electron 45, 125% scale), steps `4.source-close-frozen` and `4.renderer-navigation-frozen` stalled: the product correctly cancelled the frozen capture, but the secondary window never closed and a navigation never completed because Electron emitted `will-prevent-unload` with no handler. Worker attribution (2026-12-25 16:39Z; ThinkPad runs `run-tpQDnG` and `run-A8vQQh` for window close, `run-LdkfqZ` for navigation, `run-0XdQZf` for CDP listener attribution; macOS `mac-not-reached` because windowed Electron is barred on the Home Mac) established:
   - The only vetoing listener (1 of 11 across top and session realms, `run-0XdQZf`) was the `rail.js` `leaveGuard` closure registered at `dashboard-drafts-recovery.js:415`. The ExtDock listener (`dashboard-lifecycle.js:177`) reported `extDockUnsaved=false`; preview was not dirty.
   - The hold is transient: `dashboard-drafts-commit.js:232` sets `draftUnsaved=true` at the start of every draft save. A post-veto probe (`run-LdkfqZ`) found every listener quiet with the draft `{saved: true, needsDecision: false}`.
   - The replacement secondary window's composer held a `[capture:window] ` capsule (17 chars) inherited through the shared live-session draft from an earlier capture Apply step, making the transient guard observable.
   - Because no product Electron code handled `will-prevent-unload`, Electron silently cancelled the close/navigation. The capture-overlay harness temporarily confirmed Leave for `4.source-close-frozen` only under lead decision `(8141)` option A.

User-visible risk: a user who closes, reloads, or navigates a dashboard window while a draft save is in flight or while unpersisted draft content exists either loses reload protection or sees close/navigation silently do nothing.

## Decisions

- **(5373) Top-level reload/leave unsaved-draft warning must work in both browser and Electron:** Confirmed by Owner (`(5373)=a` / Office `(5312)=a`). Unsaved drafts surfaced by `WsRail.leaveGuard` (`beforeunload`) and `window.wsNativeCloseReady()` must warn the user before top-level reload or unload in Electron Desktop as well as in regular browsers.
- **Non-overlap with `261210-feat-electron-ctrl-r-card-routing` (`.done`):** That sibling ticket owns plain `CmdOrCtrl+R` keyboard routing to focused cards, removal of the `MENU.RELOAD` accelerator (`tray-menu.cjs:102`), nested-frame handling, and preview-card reload behavior, while explicitly preserving menu-clicked `MENU.RELOAD` and `MENU.FORCE_RELOAD`. This ticket must not duplicate or alter keyboard card routing; it adds Electron-level leave/unload protection for top-level reload, close, and navigation actions alongside renderer `beforeunload` guard narrowing.
- **(5394) Guard both `MENU.RELOAD` and `MENU.FORCE_RELOAD` (`CmdOrCtrl+Shift+R`) against unsaved drafts:** Confirmed by Owner (`(5394)=a`). Both `MENU.RELOAD` and `MENU.FORCE_RELOAD` must prompt with a native confirmation dialog when unsaved drafts exist; once the user confirms, immediately proceed with reload / cache-ignoring force reload. *Rejected:* leaving `MENU.FORCE_RELOAD` unguarded as an immediate bypass.
- **(5395) Implement Electron reload/unload guard via `webContents.on('will-prevent-unload')` + existing `close.cjs` `draftReady()`:** Confirmed by Owner (`(5395)=ok`). Attach a `webContents.on('will-prevent-unload', ...)` native confirmation dialog handler on dashboard webContents and coordinate `MENU.RELOAD` / `MENU.FORCE_RELOAD` with the existing `close.cjs` `draftReady()` (`window.wsNativeCloseReady()`) handshake so menu reloads, renderer reloads (`location.reload()`), window closes, and top-level navigations share one guard path without duplicate confirmation dialogs. *Rejected:* adding a separate custom reload-only IPC hook instead of `will-prevent-unload` + `draftReady()`.
- **(8142) Combine native `will-prevent-unload` confirmation with a narrowed page draft leave guard (`(7613)=c`):** Confirmed by Owner. Both (a) add the main-process `will-prevent-unload` native Leave/Stay confirmation handler so a genuine veto is never silent, and (b) narrow the page leave guard (`dashboard-drafts-recovery.js`, `dashboard-drafts-commit.js` save-state flag) so it never vetoes during an in-flight save and only vetoes for content that is not yet persisted. (Extends the original Child #3 renderer/desktop boundary to fix the transient `draftUnsaved=true` misfire in the renderer drafts guard.) *Rejected:* `(8142)` (a) adding only the native dialog while leaving spurious in-flight-save vetoes; `(8142)` (b) narrowing only the page guard while keeping silent cancel in Electron.
- **(7614) Consolidate `261216` and `261226` into one ticket (`(7614)=a`):** Confirmed by Owner. Absorb `261226-bug-electron-silent-beforeunload-veto-on-window-close` into `261216-bug-electron-reload-will-prevent-unload-and-draft-guard` and drop the duplicate `261226` ticket via `tickets.close` so `will-prevent-unload`, menu reload protection, renderer leave-guard narrowing, and real-Electron verification land together without duplicate handlers. *Rejected:* `(7614)` (b) keeping the two tickets separate.
- **(8143) Cover both `win32` and `darwin` in the fix and verification (`(7615)=ok`):** Confirmed by Owner. `will-prevent-unload` and `beforeunload` semantics are cross-platform Electron behaviour; Windows-only reproduction only reflected where windowed Electron runs are permitted. *Rejected:* a Windows-only fix.
- **(8144) Treat shared-session capture capsule inheritance across windows as expected behaviour (`(7616)=ok`):** Confirmed by Owner. Drafts are shared per session across windows; the inherited `[capture:window]` capsule in the replacement secondary window only made the transient guard observable and is out of scope for this ticket. *Rejected:* treating shared-session draft inheritance as a second bug here.
- **(8149) Healthy tray recovery actions share this ticket's guard path (announced, auto-confirmed from grounding):** Per Owner-confirmed `261224-feat-electron-renderer-freeze-and-crash-recovery-hardening` `(7348)` and `(7366)`, the guard plugs into the `healthyReload()` seam (`main.cjs:734-741`) so healthy-renderer tray Force Reload (`trayRecover()` `main.cjs:839-844`) and healthy main-window `MENU.RELOAD` / `MENU.FORCE_RELOAD` share one draft guard; healthy Reopen Window (`healthyReopen()` `main.cjs:749-769`) is folded into the same shared path per `(8151)`, while unhealthy recovery (unresponsive, crashed, failed-to-load, recovery page) keeps skipping the `draftReady` query.
- **(8150) Renderer leave-guard discriminator: veto only when the serialized draft differs from the last committed snapshot (WB `(7624)=a`):** Confirmed by Owner. `beforeunload` vetoes only when the serialized draft differs from the last committed snapshot: a same-content re-save passes without a veto even though it sets `draftUnsaved` at `dashboard-drafts-commit.js:232`; new unsaved content whose write is in flight vetoes until it commits; `draftExitHeld` (`dashboard-drafts-commit.js:365`), missing blobs and failed writes keep vetoing. This resolves the in-flight-save wording of `(8142)` (b). *Rejected:* (b) never vetoing while any write is in flight (risks losing the last keystrokes on a fast browser close/reload); (c) splitting browser and Electron main-window semantics.
- **(8151) Every not-ready answer on the healthy guard path shows the native Leave/Stay dialog; Reopen Window folds into the shared path (technical, auto-confirmed from design review):** On the healthy main-window path (`MENU.RELOAD`, `MENU.FORCE_RELOAD`, tray Force Reload, Reopen Window), any `draftReady()` result other than `true` (real unsaved draft, extension/settings-repo draft, failed persist, the 2 s `DRAFT_DEADLINE_MS` timeout, or an `executeJavaScript` failure / missing `wsNativeCloseReady`) shows the Leave/Stay dialog, matching `close.cjs` `exit()` (`close.cjs:474-477`) which asks whenever drafts are not ready. `healthyReopen()`'s silent log-and-`restoreMain()` cancel (`main.cjs:762-767`) is replaced by that dialog. *Rejected:* keeping `healthyReopen()`'s silent cancel - it contradicts `(8142)` (a) never-silent.
- **(8152) One-shot per-webContents leave-confirmed flag dedupes the `draftReady` dialog and `will-prevent-unload` (technical, auto-confirmed from design review):** After the user confirms Leave on the `draftReady` path, mark that webContents leave-confirmed immediately before `reload()` / `reloadIgnoringCache()` / close; the `will-prevent-unload` handler consumes the mark by calling `event.preventDefault()` (proceed) without a second dialog. The mark is cleared on Stay, on webContents destruction, and once the triggered unload commits or is abandoned. Secondary windows and focused cards have no `draftReady` path (`updaterDraftReady` requester `'page'` is main-only, `close.cjs:504-508`) and rely on `will-prevent-unload` alone, with dedicated tests. *Rejected:* relying on renderer state to suppress the second `beforeunload` veto.
- **(8153) The guard fails closed (technical, auto-confirmed from design review):** A dialog that cannot be shown, Esc, or the close box answers Stay (as `close.cjs` `confirm()` already does, `close.cjs:289-300`); contents destroyed mid-handshake abandon the action; `releaseDocument()` runs on every non-proceeding exit (finally), so the page is never left inert; every non-confirm exit logs one line naming the action and reason. *Rejected:* failing open (proceeding on dialog failure).
- **Compatibility tier: T0 (transparent):** Desktop main-process Electron reload/unload handling and renderer draft leave-guard state only; no MCP tool, `/mcp` hello, store schema, or wire-protocol change.

## Constraints

- Coordinate cleanly with landed `261210-feat-electron-ctrl-r-card-routing` (`agents-plugin-tool/desktop/electron/main.cjs` and `tray-menu.cjs`): do not reimplement or alter `CmdOrCtrl+R` card routing, accelerator removal, or preview-card reload logic here.
- Recovery pages and unhealthy renderers (`recoverMain()` `main.cjs:771-782` → `retry()` `main.cjs:599-602`, `killAndReload()`, `recover()`; entered from `menuAction` at `main.cjs:879-881`) have no live dashboard draft state and must continue recovering immediately without blocking on draft confirmation (`(7348)`).
- Follow Desktop/JS test rules (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`): no fixed sleep timeouts or per-test timeout literals; extend existing fake-window harnesses (`agents-plugin-tool/desktop/test/main-harness.cjs` `draftReadyCalls`/`answerDrafts` at `main-harness.cjs:134,156,210`; `main.test.cjs:610-644` reload-menu routing; `main-renderer-recovery.test.cjs:230-245` healthy vs unhealthy tray Force Reload; `close.test.cjs:22,33,177-200,210-223,334-349`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Never suppress legitimate close/reload/navigation once the user confirms discarding drafts, and never leave the document stuck inert if the user cancels.
- Real-Electron (windowed) verification runs on the ThinkPad interactive session only; never launch windowed Electron or headful browsers on the Home Mac (machine rule `rule.no-windowed-electron-on-home-mac`). Move code to the ThinkPad by git bundle or archive at a verified OID, never by pushing to origin.
- Do not loosen the capture-overlay harness `knownVeto()` check; once this lands, the `(8141)` harness Leave confirmation for `4.source-close-frozen` should be removable or turned into an assertion of the new behaviour.
- Out of scope (`(8144)` / `(7616)=ok`): changing shared-session draft inheritance of `[capture:window]` capsules into secondary windows.
- Out of scope (lead, WB `(7624)`): adding a `beforeunload` veto for in-memory settings-repo proposal drafts (`window.wsSettingsRepoDrafts`, checked only by `wsNativeCloseReady` at `dashboard-lifecycle.js:232-233`); tracked as a separate follow-up.

## Prior Decisions

- 261224-feat-electron-renderer-freeze-and-crash-recovery-hardening (2026-12-24, Decisions): "(7348) Draft guard for recovery actions (confirmed, Option a): With a healthy dashboard renderer, tray Force Reload / Reopen Window and the Ctrl+R path go through the shared reload guard path of 261216" — bearing: constrains
- 261224-feat-electron-renderer-freeze-and-crash-recovery-hardening (2026-12-24, Decisions): "(7366) ... the healthy-state recovery actions keep the current MENU.RELOAD / MENU.FORCE_RELOAD behavior ... and call into the shared guard path once it lands" — bearing: constrains
- 6eb21a879e (2026-12-24, commit): "Healthy reopen semantics: recoverMain("reopen") routes to healthyReopen() only when the main contents exist and !dashboardUnhealthy(); it calls exitCtl.draftReady({requester:"page"})" — bearing: supports
- 5f26ad91f3 (2026-12-24, commit): "Extract seven commitDraft closures into cohesive IIFE-scope helpers sharing explicit per-commit state s." — bearing: supports
- 261226-bug-electron-silent-beforeunload-veto-on-window-close (2026-12-26, Resolution): "Consolidated into 261216-bug-electron-reload-will-prevent-unload-and-draft-guard per Owner (7614)=a." — bearing: supports
- 855b3b6773 (2026-12-16, commit): "Home Discuss (id:manhuntcanningcoltcathedral) settled ODQ (5394)=a/(5395)=ok on 261216-bug-electron-reload-will-prevent-unload-and-draft-guard" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | desktop/electron/main.cjs, desktop/electron/close.cjs, wsdashboard/assets/dashboard-drafts-recovery.js, dashboard-drafts-commit.js, rail.js leaveGuard, desktop tests, railscript_test.go, acceptance harness window-camera.electron.cjs |
| scope.surface | cross-module | Electron main process (main.cjs menuAction/healthyReload/wireContents) plus dashboard renderer draft guard used by browsers and Electron |
| scope.new_public_symbol | no | reuses window.wsNativeCloseReady and exitCtl.draftReady per (5395); will-prevent-unload handler is internal to main.cjs |
| scope.new_type_contract | no | no MCP, hello, store or wire change (T0) |
| scope.test_surface | existing | main.test.cjs:610, main-renderer-recovery.test.cjs:230-245, close.test.cjs, main-harness.cjs, railscript_test.go:827,856, window-camera.electron.cjs:937-962 |
| complexity.reuse_points | confirmed | close.cjs draftReady/releaseDocument/confirm (close.cjs:211-231,291-300), healthyReload seam main.cjs:734-741, healthyReopen main.cjs:749-769 |
| complexity.side_effect_risk | moderate | changes reload, secondary close and navigation flow of every dashboard window and the browser-side beforeunload guard |
| risk.correctness | high | draft-loss vs spurious-veto trade at in-flight save; async draftReady handshake plus will-prevent-unload must not double-prompt or leave document inert |
| risk.fit | moderate | must coexist with 261210 card routing (main.cjs:883-892) and 261224 seams/(7348) unhealthy bypass |
| risk.test | moderate | will-prevent-unload is only observable in windowed Electron, which runs on the ThinkPad only; unit coverage relies on fake-window harnesses |
| risk.security_or_contract | low | T0; no auth, MCP, store or wire surface touched |

## Phases

### Phase 1: Guard Electron reloads/unloads with `will-prevent-unload` and narrow the renderer draft leave guard

- **Electron main process (`win32` and `darwin`):** Add `webContents.on('will-prevent-unload', ...)` native Leave/Stay confirmation dialog handling and coordinate `MENU.RELOAD` and `MENU.FORCE_RELOAD` with existing `close.cjs` `draftReady()` (`window.wsNativeCloseReady()`) for Desktop main and secondary windows hosting Werkschaft dashboard views, ensuring no duplicate confirmation dialogs fire when both `draftReady()` and `beforeunload` participate.
- **Renderer draft leave guard:** Narrow `WsRail.leaveGuard` / draft save-state tracking (`dashboard-drafts-recovery.js`, `dashboard-drafts-commit.js`) per `(8150)` (veto only when the serialized draft differs from the last committed snapshot) so a same-content re-save never triggers a spurious `beforeunload` veto, while genuinely unpersisted chat, mail, or extension drafts (including extension dock hub drafts wired by `261216-feat-ext-chat-mail-hub-multi-instance-docking`) still veto and prompt.
- **Behavior contract:**
  - When unpersisted drafts exist, triggering `MENU.RELOAD`, `MENU.FORCE_RELOAD`, renderer `location.reload()`, window close, or top-level navigation prompts the user with a native Leave/Stay confirmation dialog (never silent cancellation).
  - Cancel keeps the current page intact and interactive (not inert) with unsaved drafts preserved.
  - Confirm proceeds immediately with the close/reload/navigation (`reloadIgnoringCache()` for `MENU.FORCE_RELOAD`).
  - When no unpersisted drafts exist (including during a same-content re-save per `(8150)` or when a recovery page runs `retry()`), close/reload/navigation proceeds immediately with no confirmation dialog.
- **Verification:**
  - Desktop unit tests (`npm test` / `node --test` under `agents-plugin-tool/desktop/`, extending `main.test.cjs`, `main-renderer-recovery.test.cjs` and `close.test.cjs` through `main-harness.cjs`) covering `will-prevent-unload` cancel vs confirm without duplicate dialogs, `MENU.RELOAD` / `MENU.FORCE_RELOAD` dirty vs clean vs recovery `retry()` on main and secondary windows, healthy tray Force Reload going through the guard per `(8149)` (the current assertion of no `draftReady` query at `main-renderer-recovery.test.cjs:230-237` changes accordingly) while unhealthy recovery still makes no renderer query (`main-renderer-recovery.test.cjs:239-245`), and non-inert state after cancel.
  - Renderer unit tests for the draft leave-guard state machine per `(8150)` (which supersedes the "never vetoes during an in-flight save" wording of `(8142)` (b)) confirming no veto for a same-content re-save and a veto only for content that differs from the last committed snapshot: extend the drafts harness in `agents-plugin-tool/internal/wsdashboard/railscript_test.go`, where per `(8150)` the current checks `the guard asks while saving` (`railscript_test.go:827`) and `the guard asks while the restored editor is saving` (`railscript_test.go:856`) become: no veto for a re-save whose serialized content equals the last committed snapshot, a veto while changed content is being written until it commits, and continued vetoes for `draftExitHeld`, missing blobs (the pasted-image check at `railscript_test.go:835`) and failed writes, and keep `daemon_reload_browser_test.go` (`draftUnsaved` drafts slice at `daemon_reload_browser_test.go:39-68`) green.
  - Real-Electron acceptance step on the ThinkPad interactive session closing and navigating a window both during an in-flight save (proceeds without spurious veto) and with a held unpersisted draft (shows native confirmation, never silently cancels), and removing or converting the `(8141)` `4.source-close-frozen` harness Leave-once workaround (`agents-plugin-tool/desktop/test/acceptance/window-camera.electron.cjs:937-962`) without loosening `knownVeto()` (`window-camera.electron.cjs:709-715`); the harness `draftSettled()` pre-navigation/pre-reload waits (`window-camera.electron.cjs:716-725`, used at `:976,984`) are the related test-hygiene workaround for the same transient hold.

### Result (6119727203) - 2026-12-26

Landed on `impl/develop/even-stage-acid` (base `3b4f2178b2`):

- `20aeba664e` renderer: the draft leave guard is narrowed per `(8150)`. `dashboard-drafts-commit.js` tracks `draftCommittedContent` / `draftWriteContent` and builds a synchronous `draftInputSnapshot`. A re-save with the same content no longer vetoes. Changed content vetoes until its write commits. `draftExitHeld`, missing blobs, failed writes and superseded completions still veto. `8f920c21d4` serializes the draft once per snapshot.
- `187fa9680c` Electron: the new `desktop/electron/leave-guard.cjs` handles `will-prevent-unload` with a synchronous native Leave/Stay dialog (`dialog.showMessageBoxSync`).
  - Leave sets a one-shot mark, so a following unload is never asked twice. Stay fails closed and releases the document.
  - `healthyReload` / `healthyReopen` are replaced by one `healthyGuarded(action)` path (`draftReady()` first, then the same Leave/Stay sheet). It is used for `MENU.RELOAD`, `MENU.FORCE_RELOAD` and the tray Force Reload / Reopen Window.
  - Unhealthy recovery still sends no renderer query.
- `d1b15d912b` review repairs:
  - `restoreMain()` runs before the Leave/Stay dialog, so darwin never sheets onto a tray-hidden main window.
  - `render-process-gone` clears the Leave mark.
  - `menuAction` calls `healthyGuarded` directly.
  - Test helpers are shared through `main-harness.cjs`.
- `f585c99bf4`, `2e597efc8c`, `d1b15d912b` acceptance harness (`window-camera.electron.cjs`):
  - The product leave guard is attached to harness windows.
  - The `(8141)` Leave-once workaround and the `draftSettled()` waits are removed. `knownVeto()` is unchanged.
  - New steps `7.leave-guard-*` give the session frame real user activation, then check: a same-content close shows no dialog; a held draft on close and on navigation asks Stay, then Leave.
- `6119727203`: a test-only fix that makes the minimized-restore ordering assertion non-vacuous.

Decisions:
- When a chained write has different content, it nulls `draftWriteContent`.
- After Leave, a renderer that has become unresponsive is handed to `recoverMain(action)` instead of being reloaded.
- The superseded-completion veto test lives in `testdata/draft-merge.test.cjs` case 6. It is the only harness that reaches the IndexedDB stamp race.

Verification:
- `desktop npm test`: 1247 tests, 1241 pass, 0 fail, 6 skipped. `main-renderer-recovery.test.cjs` 22/22 at `6119727203`.
- `go test -tags browser -run '^(TestRailDraftRestore|TestRailDraftLeaveGuard|TestDaemonReloadToastBrowser)$' ./internal/wsdashboard` (headless): ok.
- Node testdata draft suites (draft-merge, draft-swap, session-swap-*): pass.
- `go vet -tags browser ./internal/wsdashboard`: ok.
- Real Electron on the ThinkPad (Windows 11, 125%, Electron 45, OID `6119727203`), `TestWindowCameraElectronAcceptance`:
  - 41 named checks pass, including `7.leave-guard-same-content-close` (0 dialogs), `7.leave-guard-held-close-stay-then-leave`, `7.leave-guard-held-navigation-stay-then-leave`, and `4.source-close-armed/frozen` (`leaveDialogs: 0`, no vetoing frames).
  - 1 NOT-RUN: `4.secondary-zoom-crop-geometry`, the known mac-geometry Windows-port gap owned by `261226-chore-capture-overlay-windows-harness-geometry`.
- darwin real Electron: not run (mac-not-reached; windowed Electron is barred on the Home Mac).

Review: full scope.
- Round 1: four `:large` lenses over `3b4f2178b2..20ff0666d4`. Two Important findings: the darwin hidden-window sheet, and the missing user activation in step 7. Both are fixed.
- Round 2: correctness and test lenses over `20ff0666d4..175b3f90c6`, both clean.
- Remaining Minor findings, left: the `interactive()` check after a secondary-window Stay is weak; the `releaseDrafts`-in-finally race with a concurrent tray Close fails closed (declined).
