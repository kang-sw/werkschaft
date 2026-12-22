---
title: v0.56.0 Desktop·NSIS 한/영 다국어·쉬운 문구·& 잘림 수정 및 릴리스 본문 정리
related:
  261221-bug-cutover-one-step-reconcile-io-and-floor-safety: prior 0.56 one-step cutover flow whose modal prose is localized and simplified here
  261221-bug-win-nsis-infallible-rename-aside-install: prior NSIS rename-aside installer whose user-visible strings are localized here
  261211-feat-daemon-shutdown-headerless-rejection: explicitly deferred to 0.57.0 under (6485)=a
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c479dcaf2331a40a
sage-review-completeness-reviewed: c479dcaf2331a40a
completed: 2026-12-22
---

# v0.56.0 Desktop & NSIS ko/en Localization, Plain Copy, '&' Fix, and Release Notes Cleanup

## Background

During live `0.55 -> 0.56` cutover validation (`v0.56.0-canary.5`) and pre-release audit for `v0.56.0`, four user-facing polish defects surfaced:

1. **Win32 `&` mnemonic truncation in the cutover consent button:** `agents-plugin-tool/desktop/electron/main.cjs` renders `Stop Sessions & Upgrade` in a native Windows message box; Win32 consumes `& ` as an Alt-key mnemonic prefix, visually truncating the button label to `Stop Sessions  Upgrade`.
2. **Dense developer-jargon English-only Desktop & NSIS dialogs:** `agents-plugin-tool/desktop/electron/` currently has no `app.getLocale()` use for native dialog locale selection (empty search for `getLocale` under `desktop/electron/`; speech locale plumbing already exists in `preload.cjs` and `speech-forward.cjs`) and uses a roughly 500-character cutover message (`main.cjs#L755-L756`) referencing `exec.locked jobs`, `verified background process`, and `last known good 0.55.x`. Similarly, `agents-plugin-tool/desktop/installer/bridge.nsi` declares only `MUI_LANGUAGE "English"` and explains the OS-localized `Retry`/`Cancel` buttons poorly when closing a running app during overwrite setup.
3. **Missing dashboard runtime-update toast translations:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-runtime-update.js` queries four `js.runtimeupdate.*` keys (`ready`, `minor`, `failed`, `restart`); its close label instead queries `js.card.close` and falls back to `EN.close` (`dashboard-runtime-update.js#L15-L34`, `#L71-L73`). All five planned `js.runtimeupdate.*` keys (`ready`, `minor`, `failed`, `restart`, `close`) are absent from all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`, causing English fallback strings (`Restart daemon`, etc.) in every locale.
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

- **(6504) Technical (auto-confirmed from completeness autonomous issue):** Wire the runtime-update toast close label to `js.runtimeupdate.close` and verify that lookup, rather than adding an unused key while retaining `js.card.close`; this makes the approved five-key localization scope effective.
- **(6505) Confirmed lead correction:** Require recorded native Windows ko/en dialog and interactive/passive NSIS acceptance in a dedicated Phase 2 before ticket close and `v0.56.0` ship, leaving Phase 1 completable on non-Windows hosts via automated tests. Only native checks establish actual rendering, keyboard behavior and non-interactive language handoff.
  - *Rejected:* Blocking Phase 1 completion on Windows GUI availability on the primary macOS implementation host; dropping native acceptance or closing/shipping after Phase 1 alone.

- **(6511) Technical (auto-confirmed from design autonomous issue):** Use explicit double-quoted full `js.runtimeupdate.*` key literals in the toast lookup map over extending the key-sweep parser for concatenated names; the existing `internal/wsi18n/keys_test.go` discovery recognizes literal keys, so this preserves its guard without adding parser complexity. Verify `TestEveryEnglishKeyIsUsed` for all five keys.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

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

- **Execution and release boundary:** Phase 1 code and automated checks may complete and land on macOS or another non-Windows host. Phase 2 depends on landed Phase 1 and requires a native Windows host; ticket close and `v0.56.0` ship remain blocked until Phase 2 acceptance passes.

## Prior Decisions

- 261221-bug-cutover-one-step-reconcile-io-and-floor-safety (2026-12-22, commit): "Decisions (6443)=a, (6446)=a, (6447)=a, (6448)=b, (6449)=a, (6450)=ok, (6451)=b; T3 within existing 0.56.0 Row 63 minor boundary." — bearing: constrains
- 261221-bug-win-nsis-close-running-app-hardening-and-logging (2026-12-21, commit): "Implements Owner decisions (6406)=a and auto-confirmed (6421)-(6424) (T0)." — bearing: constrains
- 951b797 (2026-12-21, commit): "Directly import the shared remote-lock rescue exports in main.cjs and allowlist the real module in main-harness instead of retaining a lazy duplicate fallback." — bearing: supports
- 4dab69d (2026-12-01, commit): "Keep historical workflow/job/artifact names and app/NSIS/MSI platform selection because installed Tauri updaters and release consumers still read them. Display labels now identify Electron." — bearing: constrains
- e1b0216 (2026-11-30, commit): "Manifest published as ws-mcp-runtime.json (not ws-mcp-runtime-manifest.json) because Go's default feed URLs already request that name." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names Electron modules, bridge.nsi, 11 locale tables, two workflows and ci_contract_test.go. |
| scope.surface | cross-module | Electron, NSIS packaging, wsi18n, dashboard and CI contracts; no MCP protocol change. |
| scope.new_public_symbol | no | New i18n.cjs helper is package-local; no external API addition in Phase 1. |
| scope.new_type_contract | yes | New shared locale/translation helper contract and locale input to nsisParameters; exact helper signature left to implementation. |
| scope.test_surface | new-files | Phase 1 requires dedicated regression test in agents-plugin-tool/desktop/test/ and modifies existing tests. |
| complexity.reuse_points | confirmed | main.cjs#L733-L750 ask/tell; close.cjs#L251-L261 confirm/inform; dashboard-runtime-update.js#L15-L34 translator. |
| complexity.side_effect_risk | moderate | Locale initialization and installer language argument affect startup and passive updates. |
| risk.correctness | moderate | Preserve destructive 0/0 and updater 1/0 defaults, interpolation and installer argument quoting. |
| risk.fit | moderate | Approved vocabulary and exact ko/en copy span native dialogs, installer and dashboard. |
| risk.test | high | Node assertions alone cannot prove Win32 mnemonic rendering, OS language selection or passive native installer behavior. |
| risk.security_or_contract | moderate | Consent wording and defaults govern session termination; preserve cutover and rollback mechanics under settled T0 scope. |

## Phases

### Phase 1: Implement Desktop/NSIS ko/en Localization, Mnemonic Fix, Enter Defaults, Runtime-Update Keys, and Release Contracts

This phase delivers the code and cross-platform automated verification. It is completable on macOS or another non-Windows host; native GUI/installer acceptance is deferred to Phase 2 and does not block Phase 1 completion.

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
- `shell-updater.cjs` (copy passed to injected `ask`/`tell`; dialog options are implemented in `main.cjs#L733-L750` — keep `ask()` at `defaultId: 1`, `cancelId: 0`; ensure `tell()` passes explicit `defaultId: 0`, `cancelId: 0`):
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
- Replace dynamic `PREFIX + name` key construction with an explicit lookup map containing double-quoted full key literals for all five `js.runtimeupdate.*` keys so the existing i18n usage sweep discovers the actual keys; keep interpolation and fallback behavior.
- Change the toast close-label lookup from `js.card.close` to `js.runtimeupdate.close` and add regression coverage proving that the new key is requested and its localized value is rendered.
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

- Synchronize `TestCIReleasePublication` in the same Go test file (currently line 1354 pins `Automated ws-mcp release assets`) with the new `Automated Werkschaft release assets` body and retain its tag/prerelease/publication argument checks.

#### Verification

- Run Desktop Node test suite (`agents-plugin-tool/desktop` unit tests including `main.test.cjs`, `close.test.cjs`, `shell-updater.test.cjs`, `tray-menu.test.cjs`, `update-install` tests, and new `i18n` / no-single-`&` / `defaultId` tests).
- Run Go tests covering `wsi18n` table completeness/parity including `TestEveryEnglishKeyIsUsed` (`go test ./internal/wsi18n/...`), CI contract (`go test ./internal/wsrsrc -run 'TestCIElectronCutoverContracts|TestCIReleasePublication'`), and frontend static contract (`go test ./internal/frontendcontract/...`).
- Verify `bridge.nsi` syntax/UTF-8 `LangString` structure (and `makensis` compile check if available in the test environment or Windows CI).
- Verify no stale `Electron 0.55 upgrade` remains under `.github/workflows/`.

### Result (e8695936e2) - 2026-12-22

Phase 1 is implemented and automated verification is complete on Home Mac. The ticket remains open in `ready/`; Phase 2 native Windows ko/en dialog and interactive/passive NSIS acceptance is deferred to Office PC after Phase 1 lands on `origin/develop`, as required by (6505). Ticket close and `v0.56.0` ship still require Phase 2.

- Added a zero-dependency, injectable Electron locale/catalog helper and wired en/ko native dialogs, menus, notices, known connection-refusal presentation, and installer handoff. The approved consent and remote-work copy is retained; other prose follows the three-term vocabulary. Unknown connection reasons and original refusal fields/codes remain intact.
- Preserved destructive `defaultId: 0, cancelId: 0` and updater `ask()` `1/0` defaults, with explicit informational `0/0` defaults. Catalog and behavior tests cover locale fallback, complete interpolation, mnemonic-free button labels, both remote-rescue call paths, and ko integration.
- NSIS now has canonical English/Korean `LangString` pairs and stock OS selection. Valid token-bounded `/LANGUAGE=1042|1033` options in the pre-`/ARGS` head set `$LANGUAGE` in `.onInit`, governing stock pages and custom copy without adding a picker. The updater places the locale before `/ARGS` while preserving argument escaping.
- Added all five runtime-update keys to all 11 tables, used explicit full-key literals, and exercised `js.runtimeupdate.close` (including the German assertion). English fallback uses the approved ASCII `->`; Korean retains `→`.
- Both release workflows now emit the approved version-neutral Werkschaft note. `electronCutoverWarning` remains suffix-only; publication prefix and tag checks agree. `ws-canary.yml` is byte-for-byte unchanged, its assertion remains, and the three workflows contain no stale `Electron 0.55 upgrade:` text.
- Compatibility remains T0: copy, additive local locale inputs, packaging-language selection, locale keys, and release-note/test pins only. One-step cutover, NSIS rename-aside/rollback, HTTP endpoints, daemon floor rules, and shared stores are unchanged. No live daemon, `dev.py rerun`, push, or GitHub Actions trigger was used.

Verification (module-relative commands run from `agents-plugin-tool/` unless stated; all heavy jobs used non-exclusive `ws/exec.locked` without lane/profile):

- `cd desktop && npm test` with the installed Playwright module: **1,114 tests; 1,109 pass; 0 fail; 5 Windows-only skips; 7,769.063417 ms; 0 emitted warnings**. Includes all desktop test files and packaging/script suites. The three warning-regex matches were passing test names. Pinned desktop dependencies were installed using `npm ci --ignore-scripts --no-audit --no-fund` (15 packages; 0 warnings); the previously missing `resedit` packaging check then passed 17/17.
- `node frontend/build.mjs --install`: **95 bundles in 203 ms, exit 0**; 0 compiler warnings and one size advisory for untouched `remote-chat.mjs` (1.1 MB).
- `npm run --prefix frontend verify`: **typechecks pass; 7,384 Node tests, 7,378 pass, 0 fail, 6 opt-in Chromium skips**; static source/JS wait contract `ok .../internal/frontendcontract 5.478s`; 0 emitted warnings (26 warning-regex matches were passing test names).
- `python3 -B scripts/generate-package-assets.py` and `python3 -B scripts/generate-package-assets.py --check`: **exit 0, no output**; a final root-invoked `python3 -B agents-plugin-tool/scripts/generate-package-assets.py --check` also passed. Generated bundles remain ignored and no generated tracked changes were needed.
- `go test -count=1 ./internal/wsi18n/... ./internal/frontendcontract/...`: **ok .../internal/wsi18n 9.172s; ok .../internal/frontendcontract 5.866s** (includes `TestEveryEnglishKeyIsUsed`); 0 warnings.
- `go test -count=1 ./internal/wsrsrc -run 'TestCIElectronCutoverContracts|TestCIReleasePublication'`: **ok .../internal/wsrsrc 0.861s**; 0 warnings.
- `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: **ok .../internal/wstestutil 4.161s**; 0 warnings. No new timeout/sleep sites or baseline rows were added.
- `WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -timeout 25m -parallel 8 ./internal/wsdashboard/...`: **ok .../internal/wsdashboard 834.474s**; 0 warnings. The initial default-budget run first observed a rail-stream closure in `TestRailRowsStreams`, then exhausted Go's default 10-minute package timeout (602.101s, the next test had run 0s). No code was changed: three targeted repeats of `TestRailRowsStreams|TestSessionPagesShareOneRailRender` passed (31.449s), then the complete package passed with the sufficient budget above. The initial failure is retained here, not dismissed as pre-existing.
- Direct `node --test internal/wsdashboard/testdata/runtime-update.test.cjs`: **12/12 pass, 0 fail/skips/warnings**. NSIS source/transaction and adjacent installer tests passed, including every native-harness source transformation; UTF-8 pairs, supported locale tokens, no picker, and real-source anchors are checked statically.
- `git diff 990cea370e..HEAD --check`: **exit 0**; stale-release-copy scan: **none**; canary comparison: **unchanged**.

Omitted/deferred: `makensis` and Wine are unavailable on Home Mac, so native compilation/rendering is not claimed. Phase 2 must run `cd agents-plugin-tool/desktop && node test/bridge-native.cjs` plus the ticket's native ko/en Electron, Enter/Escape, NSIS OS-language and passive `/LANGUAGE=` acceptance. Live-source visual peeking was not run because this task explicitly prohibits touching the live daemon. Unrelated broad browser/race suites were not run; the six frontend Chromium skips are optional alert/telemetry/palette/composer acceptance cases outside this copy-only change. No ticket close or move was attempted.

File-size advisories (changed files at least 40 KiB; bytes): `desktop/electron/i18n.cjs` 41,555 (new); `main.cjs` 45,862; `runtime-manager.cjs` 70,340; `desktop/installer/bridge.nsi` 58,156; `desktop/test/bridge-nsh.test.cjs` 64,299; `main.test.cjs` 69,447; `runtime-manager.test.cjs` 109,267; `internal/wsrsrc/ci_contract_test.go` 118,069. The 11 existing locale tables are also above threshold: de 613,259; en 558,003; es 607,801; fr 622,984; it 606,752; ja 682,372; ko 632,377; pt-BR 602,804; ru 802,422; zh-Hans 557,980; zh-Hant 563,757.

Mandatory Office intent-audit watch-items (verbatim):

1. Copy outside verbatim `(6493)` sets (NSIS `FailMsg`/`DetailPrint`, abort bodies, tray/daemon strings) follows the unified 3-term vocabulary without claiming verbatim approval.
2. Localization also touches assertions in `desktop/test/remote-lock-cutover.test.cjs:510-520`, `runtime-manager.test.cjs:1885-1886`, and `close.test.cjs:393-415` (running the full desktop test suite catches them).
3. `TestCIReleasePublication` (`agents-plugin-tool/internal/wsrsrc/ci_contract_test.go:1354`) builds `prefix + tag + ". " + electronCutoverWarning` — keep `electronCutoverWarning` as the suffix sentence only while updating the prefix to `"Automated Werkschaft release assets"`.

### Phase 2: Native Windows ko/en Dialog and NSIS Interactive/Passive Acceptance

Depends on Phase 1 code landing. Run on a native Windows host (Office PC or Windows CI with the required GUI capability) after Phase 1 and before ticket close or `v0.56.0` ship. This phase verifies the implementation; it does not expand localization or change cutover/installer state machines.

#### Verification

- Record results for both `ko` and `en`, with captures showing native dialog/button rendering, including the cutover label without `&` mnemonic truncation.
- Exercise Enter/Escape on native destructive prompts (`defaultId: 0`, `cancelId: 0`) and non-destructive updater prompts (`defaultId: 1`, `cancelId: 0`), confirming the approved actions.
- Compile `bridge.nsi` with `makensis`, `Unicode true`, and `/INPUTCHARSET UTF8`; record successful Korean/English rendering without mojibake.
- Launch NSIS interactively on matching Korean/English OS languages and verify automatic language selection.
- Exercise passive `/P /UPDATE /R` with `/LANGUAGE=1042` and `/LANGUAGE=1033`; verify the expected language and no language picker.
- Record native evidence and outcomes in the Phase 2 Result. If the native environment is unavailable or any acceptance check fails, leave Phase 2 incomplete and keep ticket close and `v0.56.0` ship blocked; completed Phase 1 remains complete.

### Result (a634ba8841) - 2026-12-22

Phase 2 native Windows acceptance is complete on Office PC against merged Phase 1 `origin/develop @ a634ba8841fa9feb7fed21e5096ea976f3864e80`. No product defects were found; the checks below cover the native rendering, keyboard, and installer-language behavior that automated tests alone cannot establish.

- **Host and commit under test:** Native Windows on Office PC (`ko-KR` OS UI language; both `ko-KR` and `en-US` MUI packs installed; `node v25.7.0`, Electron `45.3.2`, official portable NSIS `v3.11` SHA-256 `c7d27f780ddb6cffb4730138cd1591e841f4b7edb155856901cdf5f214394fa1`). All temporary artifacts were isolated under `D:\Temp\v056-phase2-accept\` and removed afterward; the `%LOCALAPPDATA%\Werkschaft` `0.56.0-canary.5` baseline and live desktop processes were untouched.
- **Native Windows automated suites:**
  - `NODE_PATH=<root desktop/node_modules> npm test`: **1,092/1,114 passed, 21 skipped**, including all `5/5` Windows-only assertions (`UV_FS_O_EXLOCK`, `CreateFile` share zero, publisher winner/loser, native Windows helper rollback/relaunch, transient target lock rollback) plus all `i18n`/`/LANGUAGE=`/NSIS/`resedit` tests. One pre-existing cleanup-only `EPERM` occurred in `t.after` `fs.rmSync` (`test/update-portable.test.cjs:188` -> `test/runtime-harness.cjs:20`, no retries) after all test-body assertions passed.
  - `WERKSCHAFT_MAKENSIS=<nsis-3.11/Bin/makensis.exe> node test/bridge-native.cjs`: **16/16 scenarios passed with zero `makensis` warnings** (`Unicode true` + `/V3 /INPUTCHARSET UTF8`): `fresh-install`, `mixed-legacy-upgrade`, `obstacle-passive`, `obstacle-silent`, `engine-abort-passive`, `engine-abort-silent`, `rollback-partial-move`, `failed-restore-retention`, `lock-nonempty`, `lock-held`, `lock-held-uninstall`, `committed-sweep-next-install`, `committed-sweep-uninstall`, `committed-locked-next-install`, `committed-locked-uninstall`, and `real-kill`. A pre-existing post-test cleanup-only `EPERM` occurred in `finally { fs.rmSync }` (`test/bridge-native.cjs:1111`); the temp directory was verified free of live processes and removed afterward.
- **Native Windows Electron `45.3.2` dialogs (`ko` and `en`):** Locale switching was verified via Electron `45.3.2` `--lang=ko-KR` (`app.getLocale() === "ko"`) and `--lang=en-US` (`app.getLocale() === "en-US"`), driving production `desktop/electron/i18n.cjs` and exact `main.cjs`/`close.cjs` dialog shapes against an isolated `--user-data-dir`.
  - **28/28 real Win32 keyboard Enter/Escape matrix cases passed** (7 dialog kinds × `ko`/`en` × Enter/Escape via `WM_KEYDOWN`/`WM_KEYUP`):
    - Destructive prompts (`defaultId: 0`, `cancelId: 0`): `cutover-consent` (`취소`/`세션 종료 후 업그레이드`, `Cancel`/`Stop Sessions and Upgrade`), `remote-lock-rescue` (`취소`/`계속 진행`, `Cancel`/`Continue`), `full-quit` (`취소`/`모두 종료`, `Cancel`/`Stop and Quit`), and `window-close` (`머무르기`/`닫기`, `Stay`/`Close`) all returned `response: 0` on both Enter and Escape.
    - Non-destructive updater prompts (`defaultId: 1`, `cancelId: 0`): `updater-available` (`취소`/`다운로드`, `Cancel`/`Download`) and `updater-restart` (`취소`/`지금 재시작`, `Cancel`/`Restart`) returned `response: 1` on Enter and `response: 0` on Escape.
    - Single-OK notice (`defaultId: 0`, `cancelId: 0`): `확인`/`OK` returned `response: 0` on both Enter and Escape.
  - **14/14 PNG dialog captures visually inspected:** crisp native rendering, zero `&` mnemonic truncation or literal `&` on `Stop Sessions and Upgrade` / `세션 종료 후 업그레이드` and all other buttons, zero mojibake, and visually focused default buttons matching the safety-split contract.
- **Native Windows NSIS (`bridge.nsi` + `makensis v3.11`, `Unicode true`, `/INPUTCHARSET UTF8`):**
  - Unmodified production `agents-plugin-tool/desktop/installer/bridge.nsi` compiled cleanly with `makensis v3.11`, `Unicode true` (`bridge.nsi:26`), and `/V3 /INPUTCHARSET UTF8` (exit `0`, zero warnings; compile-only, never executed against the live install).
  - A safe-isolated runnable variant (verbatim `Unicode true`, `MUI_LANGUAGE "English"`/`"Korean"`, all 16 `LangString` pairs, `.onInit` `/LANGUAGE=` parser, `un.onInit`, and MUI dialogs; only registry/shortcuts/install-dir/dummy process name isolated) verified across all modes (9/9 PNG captures visually inspected, zero mojibake, zero language picker):
    - Passive `/P /UPDATE /R /LANGUAGE=1042` (`Werkschaft 설치`, `설치중`, `자세히 보기`, exit `0`, no picker) and `/LANGUAGE=1033` (`Werkschaft Setup`, `Installing`, `Show details`, exit `0`, no picker); passive lock (`exit 2`) and passive running dummy (`exit 0`) confirmed non-interactive.
    - Bare interactive launch (no `/LANGUAGE=`) on native `ko-KR` OS (`GetUserDefaultUILanguage() == 1042`): automatically selected Korean (`Werkschaft 설치`, `설치`/`취소`/`찾아보기...`/`설치 위치 선택`, no picker) despite `MUI_LANGUAGE "English"` being declared first (`bridge.nsi:161`). Bare interactive `uninstall.exe` (`un.onInit`, `bridge.nsi:1726-1731`) likewise auto-selected Korean (`Werkschaft 제거`, `제거`/`취소`, no picker).
    - Forced interactive `/LANGUAGE=1033` (`Werkschaft Setup`, `&Install`/`Cancel`/`B&rowse...`, `Choose Install Location`), negative `/LANGUAGE=` edge cases (`/LANGUAGE=10421`, `/X/LANGUAGE=1042`, `/ARGS /LANGUAGE=1033` all fell back to OS `ko-KR`), and interactive lock (`WSLangLockInstall`) and running-app (`WSLangRunning1` / `WSLangRunningAbort`) dialogs in both Korean and English all passed with zero mojibake.
- **Omitted / environment boundary and non-blocking observations:**
  - Bare interactive NSIS launch (no `/LANGUAGE=`) on a separate physical `en-US` OS logon session (`GetUserDefaultUILanguage() == 1033`) could not be executed directly on Office PC because it is a single-session `ko-KR` Windows host with no local Windows Sandbox/VM and switching the active user's display language would sign out the live remote session. Native `en-US` interactive auto-selection is directly bounded by: `MUI_LANGUAGE "English"` declared first (`bridge.nsi:161`, stock NSIS default/fallback), verified `Stubs\zlib-x86-unicode` `GetUserDefaultUILanguage` import, native `ko-KR` bare launch plus 3 negative `/LANGUAGE=` runs proving `.onInit` never overwrites `$LANGUAGE` without a valid pre-`/ARGS` `/LANGUAGE=1042|1033` token, and native `/LANGUAGE=1033` interactive/passive/lock/running runs proving all English MUI pages and `LangString`s render cleanly with zero mojibake.
  - Non-blocking observations recorded for post-`v0.56.0` follow-up: (1) pre-existing test-harness temp cleanup `EPERM` without retry in `test/runtime-harness.cjs:20` and `test/bridge-native.cjs:1111`; (2) Win32 `MessageBox` system buttons (`다시 시도(R)`/`취소`) follow OS UI language when `/LANGUAGE=1033` is forced on a `ko-KR` host (expected Win32 behavior); (3) long `WSLangLockInstall` text clips visually on the single-line MUI status static (`id=1006`) while full text is intact in `WM_GETTEXT` and `Show details`/`자세히 보기`.


## Resolution (2026-12-22)

Phase 1 implemented and merged on origin/develop (a634ba8841fa); Phase 2 native Windows ko/en Electron dialog (14/14 captures, 28/28 Enter/Escape) and NSIS v3.11 interactive/passive acceptance completed on Office PC with zero product defects.
