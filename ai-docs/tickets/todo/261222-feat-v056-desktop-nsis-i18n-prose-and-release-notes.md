---
title: v0.56.0 Desktop·NSIS 한/영 다국어·쉬운 문구·& 잘림 수정 및 릴리스 본문 정리
related:
  261221-bug-cutover-one-step-reconcile-io-and-floor-safety: prior 0.56 one-step cutover flow whose modal prose is localized and simplified here
  261221-bug-win-nsis-infallible-rename-aside-install: prior NSIS rename-aside installer whose user-visible strings are localized here
  261211-feat-daemon-shutdown-headerless-rejection: explicitly deferred to 0.57.0 under (6485)=a
---

# v0.56.0 Desktop & NSIS ko/en Localization, Plain Copy, '&' Fix, and Release Notes Cleanup

## Background

During live `0.55 -> 0.56` cutover validation (`v0.56.0-canary.5`) and pre-release audit for `v0.56.0`, four user-facing polish defects surfaced:

1. **Win32 `&` mnemonic truncation in the cutover consent button:** `agents-plugin-tool/desktop/electron/main.cjs` renders `Stop Sessions & Upgrade` in a native Windows message box; Win32 consumes `& ` as an Alt-key mnemonic prefix, visually truncating the button label to `Stop Sessions  Upgrade`.
2. **Dense developer-jargon English-only Desktop & NSIS dialogs:** `agents-plugin-tool/desktop/electron/` currently has zero locale detection (`app.getLocale()` is unused) and mixes six internal terms (`shell`, `app`, `runtime`, `daemon`, `background`, `plugin`) in a ~500-character cutover paragraph referencing `exec.locked jobs`, `verified background process`, and `last known good 0.55.x`. Similarly, `agents-plugin-tool/desktop/installer/bridge.nsi` declares only `MUI_LANGUAGE "English"` and explains the OS-localized `Retry`/`Cancel` buttons poorly when closing a running app during overwrite setup.
3. **Missing dashboard runtime-update toast translations:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-runtime-update.js` queries five `js.runtimeupdate.*` keys (`ready`, `minor`, `failed`, `restart`, `close`), none of which exist in any of the 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`, causing English fallback strings (`Restart daemon`, etc.) in every locale.
4. **Stale Electron 0.55 Tauri-migration release body:** `.github/workflows/ws-mcp-release.yml` and `.github/workflows/werkschaft-tauri-build.yml` still emit `"Electron 0.55 upgrade: unsent drafts and browser-local UI state do not transfer from Tauri..."` (pinned by `TestCIElectronCutoverContracts` in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`), which would publish outdated 0.55 notes on `v0.56.0`.

This ticket delivers all four pre-release polish items cleanly before `v0.56.0` ships.

## Decisions

- **(6484)=a — Full pre-release copy & ko/en localization scope:** Localize both Desktop native surfaces (`desktop/electron/` cutover, remote-lock rescue, abort notices, update prompts, close/full-quit dialogs, tray/app menus, recovery/fallback titles, daemon notice) and the Windows NSIS installer (`bridge.nsi`) into Korean and English; rewrite confusing developer-jargon prose using a unified 3-term vocabulary (`Werkschaft` / `background service` (`백그라운드 서비스`) / `session` (`세션`)); remove `&` mnemonic truncation from the cutover action button; enforce consistent Enter-key defaults; and populate missing `js.runtimeupdate.*` keys across all 11 `wsi18n` locale tables.
  - *Rejected:* Localizing Desktop only while leaving NSIS English-only; shipping a minimal `&`-only patch and deferring localization to `0.56.1`.
- **(6485)=a — Release workflow notes & `0.56.0` boundary:** Replace the stale `"Electron 0.55 upgrade"` GitHub release body in both release workflows (and update its Go CI contract test pin), keep `261211-feat-daemon-shutdown-headerless-rejection` deferred to `0.57.0`, and keep release CI `long_tests: no`.
  - *Rejected:* Turning on `long_tests: yes` for `0.56.0`; pulling `261211-feat-daemon-shutdown-headerless-rejection` into `0.56.0`.
- **(6493)=a — Approved ko/en copy and safety-split Enter-key default rule:** Adopt the side-by-side Korean & English copy specified verbatim in Phase 1 below, and keep the safety-split Enter-key policy:
  - **Destructive / session-stopping prompts** (`confirmCutoverStopHolders`, `confirmRemoteLockRescue`, `close.cjs` Close & Full Quit): `defaultId: 0`, `cancelId: 0` (Enter = Cancel / Stay).
  - **Non-destructive update prompts** (`shell-updater.cjs` `Download` and `Restart` via `ask()`): `defaultId: 1`, `cancelId: 0` (Enter = Proceed).
  - *Rejected:* Switching non-destructive update prompts (`Download`/`Restart`) to `defaultId: 0`.
- **(6495)=ok — Compatibility tier `T0` (transparent) and standalone ticket placement:** All edits are local Desktop UI/installer packaging strings, additive `wsi18n` message keys (`js.runtimeupdate.*`), and GitHub release workflow notes + Go CI contract test pin — zero MCP tool, `/mcp` hello, wire protocol, or shared store on-disk schema changes (`ai-docs/manuals/release-compatibility.md`). Keeping this ticket standalone (separate from the `v0.56.0` default-on multiplexer ticket) avoids file overlap and lets implementation start immediately.
- **(6496)=ok — Zero-dependency Electron `app.getLocale()` i18n, `&` regression guard, and NSIS `/LANGUAGE=` passive handoff:** Implement a lightweight `desktop/electron/i18n.cjs` using `app.getLocale()` (`ko*` -> `ko`, else `en`) so pre-cutover modals localize reliably before any daemon connection; add a dedicated regression test forbidding single unescaped Win32 `&` mnemonic characters in any localized dialog button label; add `MUI_LANGUAGE "Korean"` + `LangString` entries in `bridge.nsi` and pass `/LANGUAGE=1042` (ko) or `/LANGUAGE=1033` (en) from `update-install.cjs` `nsisParameters()` on `/P /UPDATE /R` so passive auto-updates never display a language picker.
  - *Rejected:* Third-party Electron i18n packages or runtime daemon locale IPC (unavailable during pre-cutover startup).

## Constraints

- **Required Implementation Convention manuals** (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
- **No cutover or installer state-machine behavior changes:** Keep the 1-step cutover flow (`261221-bug-cutover-one-step-reconcile-io-and-floor-safety`), NSIS rename-aside rollback mechanics (`261221-bug-win-nsis-infallible-rename-aside-install`), HTTP endpoints, and daemon floor rules untouched. Only copy, localization, `&` removal, explicit `defaultId`/`cancelId` consistency, `wsi18n` keys, and release workflow notes/test pins change.
- **NSIS passive non-interactivity invariant:** Adding `MUI_LANGUAGE "Korean"` alongside `"English"` MUST NOT cause a language selection dialog to block or appear during in-app passive auto-updates (`/P /UPDATE /R`). `bridge.nsi` must continue compiling cleanly with `Unicode true` and `/INPUTCHARSET UTF8` (no ANSI codepage mojibake).
- **Canary workflow contract preserved:** Updating `TestCIElectronCutoverContracts` in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` must update the release workflow assertion to the new version-neutral note while preserving the canary workflow assertion (`ws-canary.yml`) and the guard forbidding stale `Electron 0.55 upgrade:` text.
- **Unified test wait criteria:** Any new or modified Go/JS tests must follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` (no fixed sleeps or per-test timeout literals).

## Phases

### Phase 1: Localize Desktop Modals & NSIS Installer (ko/en), Add `js.runtimeupdate.*` Keys, and Update Release Notes

#### 1. Electron Main Localization & Plain Copy (`agents-plugin-tool/desktop/electron/`)

- Introduce a lightweight, zero-dependency locale helper module (`desktop/electron/i18n.cjs` or equivalent injected into `main.cjs`, `close.cjs`, `shell-updater.cjs`, `remote-lock-rescue.cjs`, `runtime-manager.cjs`, `tray-menu.cjs`, `main-policy.cjs`, `daemon-notice.cjs`) that resolves locale from `app.getLocale()` (with injectable override for tests and optional env override for deterministic testing): any `ko` / `ko-*` tag selects Korean (`ko`), all other locales fall back to English (`en`).
- Unify terminology across all Desktop surfaces to three user-facing concepts: **`Werkschaft`** (app), **`background service` / `백그라운드 서비스`** (daemon/runtime), and **`session` / `세션`** (active work).
- Preserve exact approved copy and button/default semantics literally:

**a) 0.55 -> 0.56 Cutover Consent Modal (`main.cjs` `confirmCutoverStopHolders`)**
- Buttons & defaults: `['Cancel', 'Stop Sessions and Upgrade']` (en) / `['취소', '세션 종료 후 업그레이드']` (ko); `defaultId: 0`, `cancelId: 0`. Zero `&` characters in any button label.
- **ko:**
  - Title: `실행 중인 세션을 종료하고 업그레이드할까요?`
  - Message:
    ```text
    Werkschaft {target}을(를) 시작하려면 이전 버전({prev})에서 실행 중인 세션과 작업을 먼저 종료해야 합니다.

    • 세션 종료 후 업그레이드: 실행 중인 이전 세션과 백그라운드 작업을 한 번에 종료한 뒤 {target} 업그레이드를 진행합니다.
    • 취소: 현재 세션을 그대로 유지합니다. 이전 버전으로 계속 실행되거나, 유지할 수 없으면 앱이 종료됩니다.
    ```
    (Handle Korean particle cleanly or write `Werkschaft {target} 버전을 시작하려면...` if version-agnostic phrasing reads cleaner across arbitrary `{target}` versions — ensure natural Korean grammar for `0.56.0` and future versions.)
- **en:**
  - Title: `Stop running sessions and upgrade?`
  - Message:
    ```text
    Active sessions from the previous version ({prev}) must stop before Werkschaft {target} can start.

    • Stop Sessions and Upgrade: Stops running sessions and background jobs in one step, then starts the {target} upgrade.
    • Cancel: Keeps your current sessions running. Werkschaft stays on the previous version or closes if it cannot continue.
    ```

**b) Unverified Remote Locks Modal (`main.cjs` `confirmRemoteLockRescue` & `remote-lock-rescue.cjs`)**
- Buttons & defaults: `['Cancel', 'Continue']` (en) / `['취소', '계속 진행']` (ko); `defaultId: 0`, `cancelId: 0`.
- **ko:**
  - Title: `확인되지 않은 원격 작업이 남아 있습니다`
  - Message: `완료 여부를 확인할 수 없는 원격 작업 기록이 {n}건 남아 있습니다.{profiles}\n\n계속 진행하면 원격 정리 완료를 확인하지 않고 백그라운드 서비스를 종료합니다. 원격 서버에서 작업이 계속 실행될 수 있습니다.` (with legacy/modern phrasing parity and profile summary when present).
- **en:**
  - Title: `Unverified remote jobs detected`
  - Message: `{n} remote job record(s) could not be verified as finished.{profiles}\n\nContinuing will stop the background service without confirming remote cleanup. Unverified remote work may still be running.` (singular/plural handled cleanly).

**c) Cutover Abort / Blocked Notices (`main.cjs` `cutoverNotice` & `runtime-manager.cjs`)**
- Buttons & defaults: `['OK']` (en) / `['확인']` (ko); `defaultId: 0`, `cancelId: 0`.
- **ko** titles: `Werkschaft {target} 업그레이드가 중단되었습니다` / `Werkschaft {target} 업그레이드를 시작할 수 없습니다`; **en** titles: `Werkschaft {target} upgrade stopped` / `Werkschaft {target} upgrade blocked`.
- Localize all `_notifyCutover` / `abortCutover` bodies into plain ko/en (active sessions still running after stop request; another background service started while preparing upgrade; upgrade declined and staged update kept; update did not finish starting after data format moved forward so rollback is unavailable — retry to finish forward; state changed/unreadable notices).

**d) Update Prompts, Close / Full-Quit Dialogs, Tray / App Menu, Status Titles & Daemon Notice**
- `shell-updater.cjs` (`ask`/`tell` — keep `ask()` at `defaultId: 1`, `cancelId: 0`; ensure `tell()` passes explicit `defaultId: 0`, `cancelId: 0`):
  - Localize update available (`Werkschaft v{v} 업데이트 가능`, `다운로드`/`취소`), restart ready (`업데이트를 적용하려면 재시작하세요 (v{v})`, `지금 재시작`/`취소`), up to date (`최신 버전입니다`), check/download/install failures (`RECOGNIZED_CHECK_ERRORS` + fallbacks), and busy/unavailable notices in both `ko` and `en`.
- `close.cjs` (`confirm`/`inform` — keep `defaultId: 0`, `cancelId: 0`, and add explicit `cancelId: 0` on `inform`):
  - Close window: `Werkschaft 창을 닫을까요?` (`저장하지 않은 내용이 있을 수 있습니다. 창을 닫아도 백그라운드 세션은 계속 실행됩니다.`, buttons `['머무르기', '닫기']` / `['Stay', 'Close']`).
  - Full quit: `Werkschaft와 백그라운드 세션을 모두 종료할까요?` (singular/plural/unknown count, buttons `['취소', '모두 종료']` / `['Cancel', 'Stop and Quit']`), plus incomplete stop / not connected / successor / credential error notices.
- `tray-menu.cjs`, `main-policy.cjs`, `main.cjs` (clipboard & Perfetto trace fallback), `daemon-notice.cjs`:
  - Localize tray & app menu labels (`Werkschaft 열기`, `창 닫기`, `백그라운드까지 완전 종료...`, `업데이트 확인...`, `업데이트 적용을 위해 재시작 (v{v})`, `연결`, `다시 연결`, `브라우저 로그인 링크 복사`, `보기`, `진단`, etc.), window/fallback titles, and injected notice buttons (`닫기`/`업데이트 확인`).
- Add a dedicated unit/regression test in `agents-plugin-tool/desktop/test/` verifying:
  - Both `en` and `ko` translations resolve with zero missing/empty keys and zero unexpanded placeholders.
  - **No single unescaped `&` mnemonic character** appears in any localized dialog button label across `en` and `ko`.
  - Exact `defaultId`/`cancelId` safety-split contract (`0/0` for destructive prompts, `1/0` for `ask()`).
  - Update existing string assertions in `desktop/test/main.test.cjs`, `desktop/test/close.test.cjs`, `desktop/test/shell-updater.test.cjs`, and `desktop/test/tray-menu.test.cjs` cleanly (fixing locale to `en` where asserting English strings and adding `ko` coverage).

#### 2. Windows NSIS Installer ko/en Localization & Passive Language Handoff (`agents-plugin-tool/desktop/installer/bridge.nsi` & `desktop/electron/update-install.cjs`)

- In `bridge.nsi`:
  - Add `!insertmacro MUI_LANGUAGE "Korean"` alongside `!insertmacro MUI_LANGUAGE "English"` (verify `Unicode true` and UTF-8 source handling so Korean characters compile cleanly on Windows `makensis`).
  - Convert all user-facing strings (running-app `MB_RETRYCANCEL` 1st prompt, retry prompt, close failure, abort string, and the ~8 `$WSFailMsg` / `DetailPrint` install-lock, backup-reserve, staging, and rollback messages) to `LangString` pairs (`LANG_ENGLISH` and `LANG_KOREAN`):
    - **ko running-app 1st:** `Werkschaft가 실행 중입니다.$\r$\n$\r$\n[다시 시도]를 누르면 열려 있는 Werkschaft 창을 닫고 설치를 계속합니다(실행 중인 백그라운드 세션은 유지됩니다).$\r$\n설치를 중단하려면 [취소]를 누르세요.`
    - **ko running-app retry:** `Werkschaft를 아직 닫지 못했습니다.$\r$\n$\r$\n[다시 시도]를 눌러 다시 종료를 시도하거나, [취소]를 눌러 설치를 중단하세요.`
    - **ko running-app fail:** `Werkschaft를 종료할 수 없습니다. 열려 있는 창을 직접 닫은 뒤 설치 프로그램을 다시 실행해 주세요.`
    - **en running-app 1st:** `Werkschaft is currently running.$\r$\n$\r$\nChoose Retry to close the app window and continue setup (background sessions keep running), or Cancel to stop setup.`
    - **en running-app retry:** `Werkschaft is still running.$\r$\n$\r$\nChoose Retry to try closing it again, or Cancel to stop setup.`
    - **en running-app fail:** `Could not close Werkschaft. Please close it manually and run the installer again.`
  - Ensure stock NSIS auto-selects the matching OS language on interactive launch (and respects `/LANGUAGE=<lcid>` when passed) without displaying a blocking language picker during passive `/P /UPDATE /R` runs.
- In `desktop/electron/update-install.cjs`:
  - Pass `/LANGUAGE=1042` (when Electron locale is `ko*`) or `/LANGUAGE=1033` (otherwise) in `nsisParameters()` alongside `/P /UPDATE /R /ARGS ...`, and add unit test coverage in `desktop/test/` verifying `/LANGUAGE=` placement and quoting.

#### 3. Dashboard Runtime Update Toast Translations (`agents-plugin-tool/internal/wsi18n/tables/*.json` & `dashboard-runtime-update.js`)

- Add all five `js.runtimeupdate.*` keys (`js.runtimeupdate.ready`, `js.runtimeupdate.minor`, `js.runtimeupdate.failed`, `js.runtimeupdate.restart`, `js.runtimeupdate.close`) to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json`:
  - **ko:**
    - `js.runtimeupdate.ready`: `Werkschaft 백그라운드 서비스 v{0} 준비 완료`
    - `js.runtimeupdate.minor`: `마이너 버전 변경(v{0} → v{1}): 이전 버전(v{0}) 세션은 플러그인을 업데이트하거나 재시작해야 합니다.`
    - `js.runtimeupdate.failed`: `백그라운드 업데이트 실패: {0}`
    - `js.runtimeupdate.restart`: `서비스 재시작`
    - `js.runtimeupdate.close`: `닫기`
  - **en:**
    - `js.runtimeupdate.ready`: `Werkschaft background service v{0} is ready.`
    - `js.runtimeupdate.minor`: `Minor version change (v{0} -> v{1}): sessions still on v{0} must update or restart their plugin.`
    - `js.runtimeupdate.failed`: `Background service update failed: {0}`
    - `js.runtimeupdate.restart`: `Restart service`
    - `js.runtimeupdate.close`: `Close`
  - Natural translations for the remaining 9 locales (`de`, `es`, `fr`, `it`, `ja`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) matching each table's existing style and placeholder syntax (`{0}`, `{1}`).
- Update the inline EN fallback map in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-runtime-update.js` to match the updated `en` strings.

#### 4. GitHub Release Workflow Notes & CI Contract Test Cleanup

- Replace the stale `"Electron 0.55 upgrade: ... from Tauri ..."` release body string in:
  - `.github/workflows/ws-mcp-release.yml`
  - `.github/workflows/werkschaft-tauri-build.yml`
  with the version-neutral `0.56+` text:
  ```text
  Automated Werkschaft release assets for ${PUBLISH_TAG}. When upgrading across a minor version, active sessions from the previous minor version stop during cutover while session history, workspace state, and tickets are preserved. See the dashboard release notes for full changelog details.
  ```
- Update `electronCutoverWarning` / `TestCIElectronCutoverContracts` in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go` to assert the updated version-neutral release note on both release workflows and assert that neither release workflow nor `ws-canary.yml` contains stale `Electron 0.55 upgrade:` text.

#### Verification

- Run Desktop Node test suite (`agents-plugin-tool/desktop` unit tests including `main.test.cjs`, `close.test.cjs`, `shell-updater.test.cjs`, `tray-menu.test.cjs`, `update-install` tests, and new `i18n` / no-single-`&` / `defaultId` tests).
- Run Go tests covering `wsi18n` table completeness/parity (`go test ./internal/wsi18n/...`), CI contract (`go test ./internal/wsrsrc -run TestCIElectronCutoverContracts`), and frontend static contract (`go test ./internal/frontendcontract/...`).
- Verify `bridge.nsi` syntax/UTF-8 `LangString` structure (and `makensis` compile check if available in the test environment or Windows CI).
- Verify no stale `Electron 0.55 upgrade` remains under `.github/workflows/`.
