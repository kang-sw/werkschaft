---
title: 설정 CLI 로그인 슬롯 UX 개선 (기본 슬롯 새로고침 · 하단 계정 추가 · 헤더 정리)
related:
  261204-feat-managed-slot-relogin-oauth-refresh: prior art (managed slot in-place refresh login, Codex mode picker, localStorage ws.account.codexReauthMode)
  261128-feat-ws-settings-account-rework-and-voice-section-split: prior art (Settings -> Account purpose-group layout and slots/rename)
  261127-feat-ws-harness-account-switcher-and-slot-continuity: prior art (D15/D17/D18 default harness-auth flow)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 12b2da014d0b58ed
sage-review-completeness-reviewed: 12b2da014d0b58ed
completed: 2026-12-10
---

# Rework CLI Login Slots UX (Default-Row Refresh, Bottom Account Footer, Header Cleanup)

## Background

In Settings -> Account -> Group 1 (`dashboard-settings-account-harness.js`), each external CLI harness card (Claude Code, Codex CLI, Antigravity) currently places `로그인 (브라우저)`, `디바이스 로그인` (Codex), and `기존 폴더 추가` (Claude/Codex) in the card header alongside `다시 탐색`, while the `기본` (`default`) slot row has no `로그인 새로 고침` button. Real users repeatedly click the header browser/device login buttons expecting to refresh their expired `기본` account, inadvertently creating unwanted extra managed slots. Meanwhile, the backend has no default-account login refresh route for Claude Code or Codex CLI (`slots/sign-in/start` rejects `slot_id == "default"` with `400 invalid_slot_id`, and `harness-auth/start` currently registers only Antigravity).

Approved interactive visual reference (committed on this branch):
- `ai-docs/assets/mockups/261210/auth-slots-login-ux/index.html` (with sibling `styles.css`, `mock-api.js`, `app.js`).

## Decisions

- **(3429)=a:** Author and approve an interactive dark-theme mockup before drafting the implementation ticket (completed and committed at `ai-docs/assets/mockups/261210/auth-slots-login-ux/index.html`).
- **(3430)=a:** Rework Settings -> Account Group 1 (Claude Code, Codex CLI, Antigravity) UX and add default-account refresh support for Claude Code and Codex CLI:
  - **Card header cleanup:** Keep only `다시 탐색` (`js.settings.account.binary_rescan`, plus existing `Auto로 복원` when `isMissingOverride` from `dashboard-settings-account-binary.js`) in each harness card header (`.acc-prov-act`). Remove `로그인 (브라우저)`, `디바이스 로그인`, and `기존 폴더 추가` from the header (`dashboard-settings-account-harness.js:586-616`).
  - **`기본` (`default`) row refresh:** Add `로그인 새로 고침` (`slot_refresh_login`) to the immutable `기본` row for Claude Code, Codex CLI, and Antigravity (aligned vertically with managed slot rows via a desktop 2-column action grid `.acc-row-act`, disabled when `!loopback_peer` or another sign-in is active).
    - Claude Code `기본` row: starts default-account browser sign-in directly and opens the inline login drawer directly beneath the `기본` row.
    - Codex CLI `기본` row: opens the inline mode picker (`브라우저 로그인` / `디바이스 로그인`, sharing the existing `ws.account.codexReauthMode` preference in `localStorage`) directly beneath the `기본` row, then opens the inline login drawer beneath the `기본` row.
    - Antigravity `기본` row: starts default-account sign-in directly beneath the `기본` row and keeps the active-row auth pill (`인증됨` / `인증 필요`) and `다시 확인` (`harness-auth/reverify`).
  - **Per-row inline drawers:** Render every slot refresh drawer and Codex mode picker directly beneath its triggering slot row instead of detaching it at the bottom of `.acc-kids`.
  - **Bottom account footer:** Add a subtle footer row beneath each harness slot list containing:
    - `+ 새 계정 추가` for all three harnesses (Claude Code, Codex CLI, Antigravity) — starts a new managed slot sign-in flow (Claude/Antigravity browser drawer; Codex browser/device mode choice -> new managed slot sign-in drawer).
    - `기존 폴더 추가` (`slot_add_existing`) for Claude Code and Codex CLI only (omitted for Antigravity, where `slots/add` rejects unmanaged slots with `400 unmanaged_slot_unsupported`).
  - **Row immutability and custom slots:** Preserve `기본` row immutability (no `이름 변경` or `삭제`), preserve custom (unmanaged) rows having only `이름 변경` and 1.5s hold-to-confirm `삭제` (no `로그인 새로 고침`), and preserve 1.5s hold-to-confirm `삭제` (`holdBar` / `WsHoldConfirm`) on managed and custom rows.
  - **Rejected:** Moving login buttons without adding Claude/Codex default-row refresh backend support (leaves users unable to refresh expired default accounts from the dashboard); modifying Onboarding (`dashboard-onboarding-harness.js`), which remains a separate readiness step.
- **(3451)=a:** Approve the interactive mockup at `ai-docs/assets/mockups/261210/auth-slots-login-ux/index.html` (commit `54329db450`) as the visual and interaction target for implementation.
- **(3453)=ok [technical]:** Implement Claude Code and Codex CLI default-slot refresh by registering `claude` (`browser`) and `codex` (`browser` | `device_auth`) providers on existing `POST /api/account/harness-auth/start|cancel|complete` (targeting the D10-resolved `기본` home per the home-resolution rule below, reusing `wscred.ParseSlotLoginLine` for Codex device-auth URL/code, and using exit-0 completion without touching default Keychain backup).
  - **Rejected:** Relaxing `slots/sign-in/start` to accept `slot_id == "default"` (`account_slot_signin.go` assumes a managed slot directory under `<d.dir>/slots/<harness>` with credential-file backup/fingerprint/restore and macOS Keychain suffixed slot services at `claude_slot_cred.go:125-126`, whereas `account_harness_auth.go` already models default-account login safely, preserves the `slots/sign-in/start` `400 invalid_slot_id` invariant for `default`, and stays T0 transparent via optional `mode` defaulting to `"browser"`).
  - **Home resolution (owner-confirmed (a) on reopen):** the login refreshes the home `wscred.ResolveHarnessHome({Harness, ExplicitHome: d.planUsage.explicitHome})` returns - the same D10 chain (`wscred/account_slots.go`) that `ResolveHarnessHomeFromRegistry(..., "default", ...)` and the `config_dir_is_default` guard use. When that home equals the CLI's built-in default (`<user home>/.claude` or `<user home>/.codex`), strip `CLAUDE_CONFIG_DIR` / `CODEX_HOME` via `account_slot_env.go` (so Claude keeps the unsuffixed macOS `Claude Code-credentials` Keychain service); otherwise set the key to the resolved home.
  - **Rejected (home resolution):** Unconditionally stripping the env key to target the OS-default home - with an inherited `CODEX_HOME`/`CLAUDE_CONFIG_DIR` or an explicit daemon home it logs into a different home (and, on macOS, a different Keychain service than the suffixed `Claude Code-credentials-<hash>` that `기본` sessions read, `claude_slot_cred.go`) than the `기본` row shows, so the login reports success while the expired `기본` account stays expired; it would also require redefining the `기본` path display.
- **(3454)=ok [announced]:** Preserve `867b6a5ce` `agySignInBlocked` (`409 harness_auth_slot_active`) for Antigravity default-row refresh and add `harness_auth_slot_active` error mapping across `dashboard-settings-account-shared.js` and all 11 i18n tables.
  - Citation: commit `867b6a5ce` (`plan_usage_agy.go:620-626`) deliberately blocks `harness-auth/start` for `agy` with `409 harness_auth_slot_active` while a named `agy` slot is active so default Keychain login never conflicts with a probed named slot. Accordingly, `agy` `기본` row `로그인 새로 고침` is enabled only when `기본` is active and disabled with an explanatory tooltip when a named `agy` slot is active (Claude/Codex default refresh remains enabled regardless of active slot because their managed slots are env-isolated).
- **(3455)=ok [technical]:** Enforce sign-in mutual exclusion in the backend across both managers: `POST /api/account/harness-auth/start` returns `409 sign_in_in_progress` while `d.slotSignIn` has an active attempt, and `POST /api/account/slots/sign-in/start` returns `409 sign_in_in_progress` while `d.harnessAuth` has an active attempt (each manager keeps its own existing single-flight check). The check-and-arm must be atomic across both managers (a fixed lock order, or holding the peer manager's lock while arming its own `cancel`) so two near-simultaneous starts cannot both pass.
  - **Rejected:** Frontend-only guarding - the managers are independent (`account_harness_auth.go` and `account_slot_signin.go` each hold their own `cancel` single-flight), and the Codex CLI login server binds the fixed loopback port `1455` (`wscred/account_slots_phase2_test.go`), so a default-account Codex login and a managed-slot Codex login started from two tabs or clients would collide on that port; the reused `sign_in_in_progress` code is already handled by existing clients, so the change stays T0.
- **Compatibility tier: T0 transparent.** All HTTP API additions (new default-auth providers and optional `mode` parameter on `POST /api/account/harness-auth/start`, plus new i18n keys) are purely additive; the (3455) cross-manager exclusion reuses the existing `409 sign_in_in_progress` code clients already handle; existing slot routes, on-disk slot manifests, and `slots/sign-in/start` default-slot rejection remain unchanged.

## Constraints

- **Visual target & style guide:** Match the approved interactive mockup `ai-docs/assets/mockups/261210/auth-slots-login-ux/index.html` for visuals and interaction only: its `mock-api.js`/`app.js` wiring of the Claude/Codex `기본` refresh through `slots/sign-in/start` with `slot_id: "default"` is a mock shortcut and MUST NOT be copied; the real wiring is `harness-auth/start` with `mode` per (3453). Also follow `ai-docs/manuals/dashboard-style.md` (borderless Material dark tonal surface ladder, reuse existing `.acc-*` classes in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account.css`).
- **Live UI & frontend assets:** Settings account UI files under `agents-plugin-tool/internal/wsdashboard/assets/` are hand-written JS/CSS (the binary picker logic is authored in `agents-plugin-tool/frontend/src/harness-binary-picker.ts`; existing classic-script fragments remain JavaScript per `ai-docs/manuals/frontend-typescript.md`); follow `ai-docs/manuals/live-ui-workflow.md`.
- **Compatibility & invariants:** Follow `ai-docs/manuals/release-compatibility.md` (T0). `POST /api/account/slots/sign-in/start` MUST continue rejecting `slot_id == "default"` with `400 invalid_slot_id` for both fresh sign-in and `reauth: true`. `slots/add` MUST continue rejecting `agy` (`400 unmanaged_slot_unsupported`) and `config_dir_is_default` (`422`). `slots/rename` and `slots/remove` MUST continue rejecting `default` (`400 default_slot_immutable`).
- **i18n parity:** Every new or updated `js.settings.account.*` key MUST be added to all 11 tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`).
- **Scope boundary:** Do not alter `dashboard-onboarding-harness.js`, `dashboard-settings-account-pirpc*.js`, or `usage-popover*.js`. Preserve `dashboard-settings-account-binary.js` `다시 탐색` and `Auto로 복원` header actions and existing 1.5s `WsHoldConfirm` `holdBar` delete behavior.
- **Testing & performance:** Follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/performance.md` (no polling or extra file I/O on idle settings render).

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/mcp/config_registry_lookup.go`, `agents-plugin-tool/internal/mcp/config_tuning_catalog.go`, `agents-plugin-tool/internal/mcp/computer_use_config.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/account_harness_auth.go` — default-account sign-in state machine (`harnessAuthManager`, `handleAccountHarnessAuthStart/Cancel/Complete`, loopback replay & stdin code paste).
- `agents-plugin-tool/internal/wsdashboard/account_slot_env.go` — case-aware env stripping/replacement (`applyEnvContract`, `setEnvVarFold`, `envFoldDefault`).
- `agents-plugin-tool/internal/wscred/slot_login.go` — `SlotLoginCommandSpec`, `SlotLoginModes`, `ParseSlotLoginLine` (URL, callback port, Codex `XXXXX-XXXXX` device code + `/device` verify URL).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js` — Group 1 harness cards, `openReauthPicker`, `renderSlotDrawer`, `renderAuthDrawer`, `showSlotAddEditor`, `ws.account.codexReauthMode`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-shared.js` — `holdBar`, `errorText`, `providerBlock`.

## Prior Decisions

- 5ee90063d (2026-12-06, commit): "Pure normalization, validation, candidate labels and catalog synchronization are TypeScript compiled as a classic IIFE; existing dashboard fragments remain JavaScript." — bearing: constrains
- 22c066c4f (2026-12-04, commit): "Kept Codex re-auth mode preference (ws.account.codexReauthMode) in browser localStorage inside try/catch rather than extending account-slots.json" — bearing: supports
- 867b6a5ce (2026-11-29, commit): "harnessAuthProvider.signInBlocked makes harness-auth/start return 409 harness_auth_slot_active while a named agy slot is active" — bearing: constrains
- 1639522a9 (2026-11-29, commit): "Harness-name scan (TestCommonCodeHasNoHarnessNameBranch): the agy literal/const and resolveAgySlotLoginCmd live in adapter-owned plan_usage_agy.go" — bearing: constrains
- 9831d2c90 (2026-11-28, commit): "preserved open drawers/editors across background SSE refreshes." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/account_harness_auth.go, assets/dashboard-settings-account-harness.js, assets/dashboard-settings-account.css, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | dashboard HTTP auth contract reuses wscred login parsing and plan-usage providers |
| scope.new_public_symbol | no | proposed providers and HTTP status fields use unexported dashboard types; no new exported Go symbol is specified |
| scope.new_type_contract | yes | optional mode request field and user_code/verification_url status for harness-auth |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/frontend-settings-account-rework.test.js, testdata/account-settings.browser.cjs, account_settings_browser_test.go, account_slots_reauth_test.go |
| complexity.reuse_points | confirmed | read harnessAuthManager, applyEnvContract, ParseSlotLoginLine, openReauthPicker, renderSlotDrawer and renderAuthDrawer |
| complexity.side_effect_risk | high | external CLI login writes real default-account credentials while other sessions may use them |
| risk.correctness | high | default-home selection, mode-specific completion and concurrent login lifecycle must remain consistent |
| risk.fit | moderate | inline drawer relocation and footer actions must preserve binary picker and managed-slot behavior |
| risk.test | high | fake CLI and DOM tests cannot establish real OS Keychain and browser/device login behavior |
| risk.security_or_contract | high | default OAuth credentials, environment isolation, loopback replay and additive HTTP auth contract |

## Phases

### Phase 1: Default-Account Refresh Backend and Settings Login Slots UX Rework

#### Target layout sketch (literal)

```text
[Harness Card Header: .acc-prov-h]
  Left : Harness icon + title + subtitle (+ binary path/status line)
  Right: [다시 탐색]  (+ [Auto로 복원] only when isMissingOverride)
         (NO browser login, NO device login, NO add-existing-folder in header)

[Slot List: .acc-kids]
  Row 1 (기본 / default):
    [활성 / 사용]  기본  <default path / agy auth pill>       [로그인 새로 고침]  (empty col 2)
    └── (when active on this row) Inline mode picker (Codex) / Inline login drawer (Claude/Codex/AgY)
  Row 2 (managed slot):
    [활성 / 사용]  회사계정 [관리형]  <slot path>             [로그인 새로 고침]  [이름 변경] [삭제 (1.5s hold)]
    └── (when active on this row) Inline mode picker (Codex) / Inline login drawer
  Row 3 (custom slot):
    [활성 / 사용]  사내프록시 [사용자 지정]  <custom path>    (empty col 1)       [이름 변경] [삭제 (1.5s hold)]

[Bottom Footer Row beneath slot list]
  [+ 새 계정 추가]   (Claude Code, Codex CLI, Antigravity)
  [기존 폴더 추가]   (Claude Code, Codex CLI only — omitted for Antigravity)
  └── (when open) Inline new-account drawer (with Codex browser/device mode choice) or Add-existing-folder form
```

#### Backend work

1. Extend `account_harness_auth.go` and provider registration to support `claude` (`browser`) and `codex` (`browser` | `device_auth`) alongside `agy`:
   - Accept optional `mode` on `POST /api/account/harness-auth/start` (default `"browser"`; validate per-harness allowed modes via `wscred.SlotLoginModes`, returning `400` on unsupported mode).
   - Resolve the target home with `wscred.ResolveHarnessHome({Harness, ExplicitHome: d.planUsage.explicitHome})` per (3453): when it equals the CLI's built-in default (`<user home>/.claude` / `.codex`), strip `CLAUDE_CONFIG_DIR` (for `claude`) / `CODEX_HOME` (for `codex`) via `account_slot_env.go`; otherwise set the key to the resolved home. This holds even while a managed slot is active. Then apply `d.binaryEnvironment(harness, env)`.
   - Reuse `wscred.ParseSlotLoginLine` in `runHarnessAuth` so Codex `device_auth` surfaces `user_code` and `verification_url` (auto-opening browser only for the verify URL in device mode and rejecting paste-complete in non-browser modes, matching `account_slot_signin.go`).
   - On exit 0, complete cleanly, invalidate cached usage/choices as appropriate, and do not mutate `account_slots`.
   - Snapshot contract for the new providers: their `state()` reports no `auth_required`, `probed`, or `single_slot` (matching today's binary-only `harness_auth` entries in `account_harness_binary.go`), so out-of-scope onboarding (`dashboard-onboarding-harness.js` reads `status.harness_auth`) and the Settings single-slot fallback card (`hasHarnessAuth`) render unchanged; leave `clearHoldAndReverify` nil so `harness-auth/reverify` keeps returning `503` for `claude`/`codex`. Put the `claude`/`codex` provider literals in adapter-owned files so `TestCommonCodeHasNoHarnessNameBranch` (1639522a9) keeps passing.
   - Make the `d.harnessAuthCmd` test hook mode-aware (it currently takes only `harness`) so `device_auth` route tests can inject a fake CLI per mode.
2. Add the cross-manager `409 sign_in_in_progress` exclusion of (3455) to both `harness-auth/start` and `slots/sign-in/start`.
3. Keep `POST /api/account/slots/sign-in/start` rejecting `slot_id == "default"` (`400 invalid_slot_id`) for both fresh sign-in and `reauth: true`, and keep `agy` `409 harness_auth_slot_active` guard intact.

#### Frontend & i18n work

1. Update `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js` and `dashboard-settings-account.css`:
   - Remove header sign-in and add-existing-folder buttons; leave header actions exclusively to `binaryCtrl.renderHeaderActions`. The in-progress busy pill and Cancel currently in the header for both managers move into the triggering row's or footer's inline drawer (as in the mockup), and those drawers keep surviving background SSE refreshes (9831d2c90).
   - Add `로그인 새로 고침` to the `기본` row for Claude Code, Codex CLI, and Antigravity using a desktop 2-column action grid (`.acc-row-act`) aligned with managed slot rows.
   - Anchor inline mode pickers and login drawers directly beneath the triggering row (both `기본` and managed rows).
   - Add the subtle bottom footer row beneath each harness slot list with `+ 새 계정 추가` (all 3 harnesses, including Codex browser/device selection) and `기존 폴더 추가` (Claude Code and Codex CLI only), mounting their inline drawer/form beneath the footer.
   - Guard concurrent sign-in actions and non-loopback peer state consistently across `기본` row, managed rows, and bottom footer actions: disable every sign-in trigger while either `harness-auth` or `slots/sign-in` reports an active attempt, and map a `409 sign_in_in_progress` from either route through `errorText` (backend exclusion per (3455)).
2. Update `dashboard-settings-account-shared.js` `errorText` and all 11 i18n tables in `agents-plugin-tool/internal/wsi18n/tables/` for new labels/tooltips/error keys (e.g., `+ 새 계정 추가`, `harness_auth_slot_active` error text, Antigravity default-row disabled tooltip when a named slot is active).

#### Verification

- **Go unit/route tests (`w5090` remote `go test -race`):**
  - `internal/wsdashboard`: default-account `harness-auth/start|cancel|complete` for `claude` (browser) and `codex` (browser + `device_auth`), asserting the (3453) home resolution (env key stripped when the resolved `기본` home is the built-in default; set to the resolved home with an inherited `CLAUDE_CONFIG_DIR`/`CODEX_HOME` and with an explicit daemon home), `user_code`/`verification_url` parsing, loopback replay/cancel, invalid mode rejection, cross-manager `409 sign_in_in_progress` in both directions (harness-auth active blocks slot sign-in and vice versa) plus a concurrent-start test proving only one of two simultaneous starts arms, new-provider snapshots carrying no `auth_required`/`probed`/`single_slot` and `reverify` returning `503`, `slots/sign-in/start` continuing to reject `slot_id: "default"` for both fresh and reauth, and `agy` `409 harness_auth_slot_active`.
  - `internal/wsi18n` & `harness_binary_picker_assets_test.go`: i18n parity across all 11 tables and Settings bundle integrity.
- **Node fake-DOM tests:**
  - Update and expand `agents-plugin-tool/internal/wsdashboard/frontend-settings-account-rework.test.js` covering: header contains only binary rescan (no sign-in / add-existing buttons), bottom footer contains `+ 새 계정 추가` (all 3) and `기존 폴더 추가` (Claude/Codex only), `기본` row shows `로그인 새로 고침` for all 3 harnesses (with `agy` disabled + tooltip when a named slot is active), per-row inline drawer placement directly beneath triggering row, Codex mode picker + `localStorage` memory on `기본` and managed rows, custom rows still omitting refresh, and 1.5s hold-to-confirm delete preserved.
- **Playwright browser test & visual reference comparison:**
  - If `261209-refactor-go-test-throughput-browser-and-git-split` has landed first, `TestAccountSettingsBrowser` sits behind its opt-in browser build tag: run it with that tag (e.g. `-tags browser`).
  - Update `agents-plugin-tool/internal/wsdashboard/testdata/account-settings.browser.cjs` (`TestAccountSettingsBrowser`) to exercise the new header, `기본` row refresh (Claude direct, Codex mode picker + device_auth, AgY default), managed row inline drawer, and bottom `+ 새 계정 추가` / `기존 폴더 추가` flows.
  - Capture a rendered screenshot of Settings -> Account Group 1 and verify side-by-side against the approved mockup `ai-docs/assets/mockups/261210/auth-slots-login-ux/index.html` (header cleanup, 2-column action alignment, inline row drawer placement, bottom footer styling).

### Result (b08d87e1f0) - 2026-12-10

Landed on `impl/develop/yard-ogle-froth` (`626d19c13a..b08d87e1f0`):

- **3eddf13b8a, spine:** The harness-auth provider and the `d.harnessAuthCmd` test hook now take a mode (`resolveCmd(mode)`, `loginEnv`, `opensAuthorizeURL`). `harnessAuthSignInStatus` adds the fields `mode`, `verify_url` and `user_code`; these are additive (T0).
- **5d531612ad, backend:** Added `account_harness_auth_default.go`. Default-login providers for `claude`/`codex` are built from `wscred.SlotLoginHarnesses()`, kept only when the harness has a browser `SlotLoginCommandSpec` with an env key and `d.harnessBinary(h) != nil`. They are appended after the planUsage providers, so agy stays at index 0.
  - D10 home resolution: `wscred.ResolveHarnessHome` with `ExplicitHome` from a nil-guarded `d.planUsage`. If the result matches the built-in default (`sameSlotPath`), the env key is stripped; otherwise it is set to the resolved home. `d.binaryEnvironment` is then applied.
  - `harness-auth/start` accepts `mode` (default `browser`). A mode outside `wscred.SlotLoginModes` returns 400 `harness_auth_unsupported`.
  - `runHarnessAuth` reuses `wscred.ParseSlotLoginLine`. It auto-opens the verify URL only in `device_auth` mode, and the authorize URL only for agy (`opensAuthorizeURL`).
  - `harness-auth/complete` returns 409 `callback_not_ready` outside browser mode.
  - Cross-manager 409 `sign_in_in_progress` is enforced in both directions, with lock order `slotSignIn.mu` → `harnessAuth.mu`.
  - The new providers report no `auth_required`/`probed`/`single_slot` and leave `clearHoldAndReverify` nil, so `reverify` still returns 503.
  - Preserved: `slots/sign-in/start` returns 400 `invalid_slot_id` for `default` (fresh and reauth), and agy returns 409 `harness_auth_slot_active`.
  - Tests are in `account_harness_auth_default_test.go`, including the concurrent-start single-arm test.
- **c032295ff6, frontend:** Group 1 cards:
  - The header now holds only the binary actions.
  - Each `기본` row has `로그인 새로 고침` in the `.acc-row-act` 2-column grid. Codex opens a mode picker that shares `ws.account.codexReauthMode`. Agy's button is disabled with a tooltip while a named slot is active.
  - Mode pickers and login drawers open directly beneath the row that triggered them. The drawer helpers moved to `dashboard-settings-account-shared.js`.
  - A bottom footer offers `+ 새 계정 추가` on all 3 cards and `기존 폴더 추가` on Claude/Codex.
  - Every sign-in trigger is disabled while either manager has an attempt running, and pending attempts are adopted after a reload.
  - claude/codex no longer show a standalone card, auth pill or Re-verify.
  - `errorText` gained new keys. 15 new i18n keys were added to all 11 tables.
  - Node fake-DOM tests were expanded.
- **b66b20684b, browser test:** `testdata/account-settings.browser.cjs` covers the header, all three `기본` refresh flows (Claude direct, Codex picker + `device_auth`, agy), the managed-row drawer, footer flows, request bodies and single-flight disabling. It also captures Group 1 at 1280 px in dark and light themes.
- **b08d87e1f0, review fix:** The SSE paste-draft preservation check now forces a real re-render by changing the pending authorize URL.

Verification, run locally on macOS with all `WS_*`/`WERKSCHAFT_*` env vars unset:

- `go build ./...`, `go vet ./internal/wsdashboard/ ./internal/wscred/` and `go vet -tags browser ./internal/wsdashboard/` all pass.
- `go test ./internal/wsi18n/ ./internal/wscred/` passes. In `./internal/wsagent/`, `TestCommonCodeHasNoHarnessNameBranch` and the `TestHarnessNameScan*` tests pass.
- Targeted wsdashboard tests (`TestBrowserTagGuard` plus the HarnessAuth, SlotSignIn, DefaultLogin and PlanUsageAgy tests) pass.
- Full `go test -race ./internal/wsdashboard/ -timeout 40m` reported 0 race warnings, with 2 failures outside this change:
  - `TestCompanionRemoteBindingAndDirectoryTransitions` failed only under full-suite load; it passed 3 of 3 in isolation.
  - `TestSessionStampFoldsContactLapseFromMemory` fails intermittently even in isolation (`-race -count=3`: 2 failed). None of its inputs changed.
- `TestAccountSettingsBrowser` (`-tags browser`, Playwright Chromium) passes.
- Node `frontend-settings-account-rework.test.js` + `frontend-choices-refresh.test.js`: 17 of 20 pass. The 3 failures are identical at base `626d19c13a`: `dashboard-settings-voice.js` is 1017 lines, plus two Managed Pi PTY tests.
- Visual comparison of `account-group1-1280-dark.png` against the mockup matches on header cleanup, 2-column alignment, drawer placement under the triggering row and footer styling.
- Review (lite): `code-review-lite` found 1 Important issue, fixed in b08d87e1f0. `code-review-performance:medium` was clean.

Decisions:

- **Provider registration:** Driven by wscred data and gated on the harness binary, not by claude/codex literals in adapter-owned files. This keeps `TestCommonCodeHasNoHarnessNameBranch` green with no new harness-name exemptions.
- **JSON field name:** `verify_url` rather than `verification_url`, matching `accountSlotSignInStatus` so one shared drawer renders both managers.
- **Mockup deviations:** no label input after start, no simulate buttons, the "Last used" badge appears only after a mode is saved, and minmax grid columns. The mockup wires `기본` to `slots/sign-in/start`; that wiring was deliberately not copied.
- **Test environment:** Go tests ran locally rather than on `w5090`, per the lead's instruction.
