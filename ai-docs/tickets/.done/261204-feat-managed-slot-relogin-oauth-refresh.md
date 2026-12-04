---
title: "계정 관리 탭 관리형 하네스 슬롯 '로그인 갱신'(OAuth 재인증) 추가"
related:
  - 261127-feat-ws-harness-account-switcher-and-slot-continuity
  - 261129-feat-ws-pi-rpc-account-ui-and-pty-login
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: b3e9b56d48b42a11
sage-review-design-reviewed: b3e9b56d48b42a11
completed: 2026-12-04
---

# Account Management: Add "Refresh Login" (OAuth Re-Authentication) to Managed Harness Slots

## Background

In the dashboard Account Management tab (`/settings?section=account`), the row owning the probed auth slot exposes `"Re-verify"`; default-account `"Sign in"` / `"Sign in again"` is offered only when that auth row is default and its auth state permits it. Non-default managed harness slots (`claude`, `codex`, `agy`) render `"Rename"` (`slots/rename`) and `"Remove"` (`slots/remove`), plus `"Re-verify"` when they own the auth row (agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js#L499-L525). Meanwhile, `pi-rpc` already provides per-slot re-login (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-pirpc.js:458-470`).

Because OAuth tokens have a finite TTL and periodically expire or enter auth hold, users need a `"Refresh login"` action directly on managed harness slots that re-opens the OAuth sign-in flow against the existing managed slot directory without deleting/re-creating the slot or wiping existing credentials if the refresh is cancelled or fails.

## Grounded Codebase Surface

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js:446-525`: non-default harness slots (`claude`, `codex`, `agy`) render Rename (`slots/rename`) and Remove (`slots/remove`), plus Re-verify on the row owning the probed auth slot (agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js#L499-L525); `pi-rpc` already renders per-slot re-login (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-pirpc.js:458-470`).
- `agents-plugin-tool/internal/wsdashboard/account_slot_signin.go:133-278,280-470`:
  - `handleAccountSlotSignInStart` (`:133-278`) rejects existing slots (`409 slot_exists` at `:182-185`), allocates a directory with `wscred.CreateManagedSlotDirUnder` (`:223`), and calls `_ = os.RemoveAll(slotDir)` on AgY `geminiDir` setup failure (`:241`).
  - `runSlotSignIn` (`:280-470`) calls `_ = os.RemoveAll(slotDir)` in its deferred cleanup whenever `!registered` (`:294-299`), derives an AgY label from `wscred.ReadAgySlotEmail(slotDir)` when `labelFromEmail` is set (`:439-443`), and registers the slot via `d.accountSlots.AddSlot(...)` (`:444-454`).
  - Re-auth **must** skip `CreateManagedSlotDirUnder`, both `os.RemoveAll(slotDir)` sites (`:241` and `:294-299`), `ReadAgySlotEmail` label overwrite (`:439-443`), and `AddSlot` (`:444-454`) so cancelled or failed refreshes never wipe valid credentials or clobber existing slot metadata.
- `agents-plugin-tool/internal/wsdashboard/account_slots_routes.go:121-175`: `handleAccountSlotsRemove` guards `pi-rpc` with `d.piLoginBusyForSlot(harness, slotID)` (`:140-143`) and deletes managed `slot.ConfigDir` only after successful removal when the slot exists, `body.DeleteDir` is true, the path is non-empty, and `withinDir(slot.ConfigDir, managedRoot)` succeeds (agents-plugin-tool/internal/wsdashboard/account_slots_routes.go#L161-L166); it needs the equivalent guard for an in-progress `d.slotSignIn` re-auth targeting `(harness, slotID)`.
- `agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go:528-547`: `clearAgyAuthHoldAndReverify()` clears `agyAuthHold` / `agyStatusSignInRequired`, resets `agyLastProbe`, and triggers an immediate `refreshAgy()` re-probe (also used after default-account login in `agents-plugin-tool/internal/wsdashboard/account_harness_auth.go:381-385`).
- `agents-plugin-tool/internal/wscred/slot_login.go:113-236`: `SlotLoginCommandSpec` (`:113-137`) and `SlotAuthReady` (`:173-236`).
- `agents-plugin-tool/internal/wscred/slot_login_agy.go:46-139`: `AgySlotLoginSpec` (`:46-57`), `agySlotAuthReady` (`:85-105`), `RestrictAgySlotToken` (`:109-119`), and `ReadAgySlotEmail` (`:124-139`).

## Decisions

- **(2096)=a — Managed slots only:** Expose `"Refresh login"` exclusively on managed (`slot.Managed == true`, `slot.ID != "default"`) slots across `claude`, `codex`, and `agy`. Exclude custom `config_dir` (`!slot.Managed`) slots so slot-directory ownership and cancel/failure safety boundaries stay uniform. Backend rejects `reauth: true` on non-managed slots with `400 unmanaged_slot_unsupported`.
  - Rejected: Supporting re-auth on custom `config_dir` (`!slot.Managed`) slots (mixes user-managed directory lifecycles with daemon-managed OAuth flows).
- **(2097)=a — Additive `reauth: true` on existing sign-in endpoint:** Extend `POST /api/account/slots/sign-in/start` (`account_slot_signin.go:133-278`) with additive `reauth: true` (and additive `reauth,omitempty` on `accountSlotSignInStatus`), reusing the existing `d.slotSignIn` state machine, polling/complete/cancel endpoints, and `renderSlotDrawer` UI.
  - Rejected: Adding a separate `POST /api/account/slots/sign-in/reauth` endpoint (duplicates sign-in lifecycle plumbing and frontend state handling).
- **(2098)=b — Codex re-auth mode picker (`browser` / `device_auth`):** For multi-mode harnesses (`codex`, whose `slot_login_modes` includes `browser` and `device_auth`), clicking `"Refresh login"` opens an inline mode picker drawer showing both `Browser` and `Device login` options and remembering the last-used Codex re-auth mode in browser `localStorage` (UI-only preference, no `account-slots.json` schema change) so both local and remote/headless users can refresh cleanly. Single-mode harnesses (`claude`, `agy`) launch `browser` re-auth directly.
  - Rejected: Launching `browser` OAuth directly for Codex without offering `device_auth` (breaks headless/remote refresh workflows).
- **(2099)=a — Preserve existing slot label & auto-recover `agy` auth hold:** Always preserve the existing slot label (never overwrite a user-renamed label via `wscred.ReadAgySlotEmail` at `wscred/slot_login_agy.go:124`). On `agy` re-auth success for the active `agy` slot, automatically invoke `d.planUsage.clearAgyAuthHoldAndReverify()` (`wsdashboard/plan_usage_agy.go:528-547`) before `d.accountChanged()` so `agyAuthHold` clears and usage re-probes immediately without manual Recheck.
  - Rejected: Overwriting the label with `ReadAgySlotEmail` when it matches a prior email or requiring a manual `"Re-verify"` click after re-auth.
- **(2100)=a — In-place CLI overwrite without pausing active sessions:** Verify during implementation that `codex login` / `codex login --device-auth`, `claude auth login`, and `agy acp --gemini-dir <slotDir>/.gemini --login` overwrite tokens cleanly in the existing managed slot directory without interactive "already logged in" prompts and without wiping existing credentials on cancel/failure (local `--help` output for all three CLIs exposes no `--force` flag). Consistent with `261127-feat-ws-harness-account-switcher-and-slot-continuity` D2 (long-lived `wsholder` subprocesses do not swap auth mid-process), do not force-pause or stop active sessions using the slot; display a subtle note in the re-auth drawer that already-running subprocesses pick up refreshed tokens on subprocess restart (or next newly spawned turn).
  - Rejected: Requiring active sessions bound to that slot to be paused or stopped before refreshing OAuth tokens.
- **Compatibility tier: T0 (transparent).** `reauth` is an additive optional boolean on `POST /api/account/slots/sign-in/start` (`account_slot_signin.go:134-141`, defaulting to `false` for legacy callers) and an additive `omitempty` field on `accountSlotSignInStatus` (`account_slot_signin.go:41-55`, ignored by older JS viewers). No MCP tool, `/mcp` hello, or on-disk store schema (`account-slots.json` in `wscred/account_slots.go:48-55`) changes; the remembered Codex re-auth mode stays in browser `localStorage`.

## Constraints

- **Never wipe existing slot credentials on cancel/error:** In re-auth mode (`reauth: true`), `account_slot_signin.go` must never call `os.RemoveAll(slotDir)` at either cleanup site (`:241` on AgY `geminiDir` setup error or `:294-299` in `runSlotSignIn`'s deferred cleanup), must never call `CreateManagedSlotDirUnder` to allocate a new path, and must never call `AddSlot` (`:444-454`) to duplicate or clobber an existing slot entry.
- **Preserve existing slot labels:** Re-authentication must always retain the slot's existing label (including user-renamed labels on `agy`, `claude`, and `codex`) and must never call `wscred.ReadAgySlotEmail` (`wscred/slot_login_agy.go:124`) to overwrite it.
- **Guard concurrent slot removal during re-auth:** `handleAccountSlotsRemove` (`account_slots_routes.go:140`) must reject deletion (`409 login_in_progress`) while `d.slotSignIn` has an active attempt targeting `(harness, slotID)`, and the UI must disable Remove/Rename on that slot row during active re-auth.
- **Compatibility:** Preserve **T0** compatibility per `ai-docs/manuals/release-compatibility.md` (no changes to `account-slots.json` on-disk schema, MCP tools, or existing `reauth: false` behavior).
- **11-locale parity & Settings catalog:** Add localized strings (`"Refresh login"` button, re-auth drawer copy, Codex mode picker labels, running-session note, and mapped error text) across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables and obey `ai-docs/manuals/config-settings-ui.md` and `ai-docs/manuals/dashboard-style.md`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

## Prior Decisions

- 1b62b84da (2026-11-30, commit): "slots/sign-in/start accepts opt-in additive activate bool (defaults false, preserving existing behavior)" — bearing: constrains
- 867b6a5ce (2026-11-29, commit): "renders the auth pill and Re-verify on the row owning the active slot and offers default Keychain Sign in only when default is active." — bearing: constrains
- 1639522a9 (2026-11-29, commit): "Failed sign-in publishes state=failed before runSlotSignIn's deferred cleanup (RemoveAll, temp-deny release); tests must poll for cleanup, not assert immediately." — bearing: constrains
- 261127-feat-ws-harness-account-switcher-and-slot-continuity (2026-11-28, Decisions): "Long-lived child processes managed by `wsholder` (`codex app-server`, `claude -p --input-format stream-json`, `agy acp`) cannot swap auth mid-process." — bearing: constrains (re-auth does not force-pause active sessions; refreshed tokens apply on subprocess restart / newly spawned turns)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | account_slot_signin.go, account_slots_routes.go, assets/dashboard-settings-account-harness.js, assets/dashboard-settings-account-shared.js, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | wsdashboard reuses wscred CLI login and slot registry contracts |
| scope.new_public_symbol | no | proposed slotSignInBusyForSlot and status fields belong to unexported dashboard types |
| scope.new_type_contract | yes | optional reauth request and status fields on /api/account/slots/sign-in/start |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/account_slots_routes_test.go, account_slots_agy_signin_test.go, account_slots_phase3_test.go, frontend-settings-account-rework.test.js |
| complexity.reuse_points | confirmed | read d.slotSignIn, renderSlotDrawer, SlotLoginCommandSpec, AgySlotLoginSpec and clearAgyAuthHoldAndReverify |
| complexity.side_effect_risk | high | existing credential directories are passed to external CLI login while sessions may use them |
| risk.correctness | high | failure cleanup must preserve existing credentials and avoid removal races |
| risk.fit | moderate | adds mode picker and drawer states to existing account UI |
| risk.test | high | real CLI overwrite and cancellation behavior requires empirical verification beyond fake CLI tests |
| risk.security_or_contract | high | OAuth credentials, directory ownership and additive HTTP contract |

## Phases

### Phase 1: Backend Re-Auth Sign-In Flow & Managed Harness Slot "Refresh Login" UI

**Goal:** Enable users to refresh OAuth tokens in place on existing managed harness slots (`claude`, `codex`, `agy`) from `/settings?section=account`, preserving slot metadata and existing credentials on cancel/failure and auto-clearing `agy` auth hold on success.

**Changes:**
1. **Backend re-auth path (`agents-plugin-tool/internal/wsdashboard/account_slot_signin.go`, `account_slots_routes.go`):**
   - Extend `handleAccountSlotSignInStart` request JSON with `Reauth bool \`json:"reauth"\`` and `accountSlotSignInStatus` with `Reauth bool \`json:"reauth,omitempty"\``.
   - When `body.Reauth` is `true`:
     - Require an explicit, valid non-default `body.SlotID` (do not call `deriveSlotID`; reject missing/invalid/default with `400 invalid_slot_id`).
     - Resolve the existing slot via `d.accountSlots.ResolveSlot(harness, slotID)`: return `404 account_slot_not_found` if absent, `400 unmanaged_slot_unsupported` if `!existing.Managed`.
     - Validate `existing.ConfigDir` is non-empty and contained within `<d.dir>/slots/<harness>` (`withinDir`), ensuring the directory exists with owner-only permissions (`os.MkdirAll` + `wscred.RestrictPrivateDir`) without calling `CreateManagedSlotDirUnder`. Keep `wscred.RegisterTempSlotDir(slotDir)` (`:229`) and its deferred release as refcounted defense-in-depth alongside registered slot deny paths.
     - Preserve `label = existing.Label` (falling back to `existing.ID`) and force `labelFromEmail = false` so `wscred.ReadAgySlotEmail` (`wscred/slot_login_agy.go:124`) is never called to overwrite the label.
     - Gate **both** `os.RemoveAll(slotDir)` cleanup sites (`account_slot_signin.go:241` and `:294-299`) with `!reauth` so failed, timed-out, or cancelled attempts never delete existing slot files.
     - Before launching the login subprocess in re-auth mode, compute a SHA-256 fingerprint (never logging raw token bytes) of the harness credential file (`auth.json`, `.credentials.json`, or `.gemini/antigravity-cli/antigravity-oauth-token`) if present; after exit 0 and `wscred.SlotAuthReady(harness, slotDir)` (`:425`), fail with `auth_not_ready` if a previously existing credential file is byte-for-byte unchanged (catching no-op "already logged in" exits).
     - Skip `d.accountSlots.AddSlot(...)` (`:444-454`) and silently ignore `body.Activate` (skip `SetActive` at `:456-464` unconditionally) in re-auth mode so the slot entry is neither duplicated nor unexpectedly switched.
     - On `agy` re-auth success: if `slotID` is the active `agy` slot, call `d.planUsage.clearAgyAuthHoldAndReverify()` (`wsdashboard/plan_usage_agy.go:528-547`) before `d.accountChanged()` to clear `agyAuthHold` and trigger an immediate usage re-probe.
   - Add a `slotSignInBusyForSlot(harness, slotID string) bool` guard and enforce it in `handleAccountSlotsRemove` (`account_slots_routes.go:140`, returning `409 login_in_progress`) so a slot undergoing re-auth cannot be removed concurrently.
2. **CLI overwrite verification & credential-file safeguard (`agents-plugin-tool/internal/wscred/slot_login.go`, `slot_login_agy.go`, `account_slot_signin.go`):**
   - Confirm empirically against a pre-populated disposable slot directory that `codex login` / `codex login --device-auth`, `claude auth login`, and `agy acp --gemini-dir <slotDir>/.gemini --login` overwrite existing/expired tokens cleanly without interactive "already logged in" prompts and leave prior tokens intact on cancel/failure; adjust command specs only if a CLI requires an explicit non-interactive flag.
   - If empirical testing shows any CLI clears or truncates its credential file on login start or cancel, take an in-memory backup of the pre-existing credential file bytes before launch (never logged) and atomically restore it with owner-only (`0o600` / `RestrictPrivateFile`) permissions on a non-success finish **only when the current credential file is missing, empty, or fails `wscred.SlotAuthReady(harness, slotDir)`** — leaving any valid file rotated by a concurrent running session untouched so backup restoration never rolls back a freshly rotated refresh token.
3. **Frontend UI & 11-locale parity (`dashboard-settings-account-harness.js`, `dashboard-settings-account-shared.js`, `internal/wsi18n/tables/*.json`):**
   - Render a `"Refresh login"` action button on managed non-default slot rows (`slot.id !== "default" && slot.managed`), disabled when `slotBusy || anySignActive || !nav.status?.loopback_peer`. Disable Rename and Remove on the slot row actively undergoing re-auth.
   - For single-mode harnesses (`claude`, `agy`), clicking `"Refresh login"` calls `POST /api/account/slots/sign-in/start` with `{harness, slot_id: slot.id, mode: "browser", reauth: true}` directly.
   - For `codex` (`modes` includes `browser` and `device_auth`), clicking `"Refresh login"` opens an inline mode picker drawer (`acc-drawer`) with `Browser` and `Device login` actions plus Cancel, remembering the last-used mode in browser `localStorage` (highlighting it as default while keeping both modes one click away). Ensure `closeEditors()` dismisses the picker.
   - Reuse `d.slotSignIn` polling and `renderSlotDrawer`: when `slotSignIn.reauth` is true, display re-auth status copy (naming the target slot) and a subtle note that already-running subprocesses pick up refreshed tokens on subprocess restart (or newly spawned turns), without force-pausing active sessions. On re-auth completion (`slotSignIn?.harness === harness && slotSignIn.reauth && slotSignIn.state === "succeeded"`), surface a visible confirmation notice in `block.noticeSlot` (`dashboard-settings-account-harness.js:546-557`) so success does not silently close the drawer without feedback.
   - Map `unmanaged_slot_unsupported` and `sign_in_in_progress` in `dashboard-settings-account-shared.js` `errorText`.
   - Add all new i18n keys (including the re-auth success notice) across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` files.

**Verification:**
- Go tests (`agents-plugin-tool/internal/wsdashboard/account_slots_routes_test.go`, `account_slots_agy_signin_test.go`, `account_slots_phase3_test.go`) covering:
  - Successful `reauth: true` against existing managed `codex` (both `browser` and `device_auth`), `claude`, and `agy` slots: updates credentials in place, does not duplicate the slot, preserves existing label (never overwritten by `ReadAgySlotEmail`), and ignores `activate: true` (does not switch the active slot).
  - Unchanged-credential detection: a fake CLI exiting 0 without modifying the pre-existing credential file fails with `auth_not_ready` rather than reporting false success.
  - Rejection cases: `404 account_slot_not_found` for unknown `slot_id`, `400 invalid_slot_id` for empty or `"default"` `slot_id`, `400 unmanaged_slot_unsupported` for custom `config_dir` (`!slot.Managed`) slots, and `409 login_in_progress` when `slots/remove` targets a slot with an active re-auth.
  - Cancel, timeout, CLI failure, `auth_not_ready`, and AgY `geminiDir` setup error paths during `reauth: true`: assert `slotDir` and pre-existing credential files remain intact on disk (neither `os.RemoveAll` site fires; if the backup-restore safeguard is implemented for a truncating CLI, also verify it restores a missing/invalid file and does **not** overwrite a valid file rotated concurrently during the attempt).
  - `agy` active-slot re-auth clears `agyAuthHold` via `clearAgyAuthHoldAndReverify` and triggers an immediate usage re-probe; inactive `agy` slot re-auth does not spuriously clear the active slot's hold.
- Frontend JS unit tests (`agents-plugin-tool/internal/wsdashboard/frontend-settings-account-rework.test.js`) and Playwright browser check verifying `"Refresh login"` visibility (managed slots only, hidden on custom/default slots), Codex mode picker + `localStorage` memory, re-auth drawer copy + running-session note, visible `"login refreshed"` confirmation notice on re-auth success, cancel/complete/poll flow, and disabled Rename/Remove during active re-auth.
- i18n parity check across all 11 `internal/wsi18n/tables/*.json` files (`go test ./internal/wsi18n ./internal/wsdashboard` on w5090).
- CLI overwrite check confirming `codex login`, `claude auth login`, and `agy acp --gemini-dir ... --login` overwrite existing tokens cleanly without interactive prompts (`(2100)=a`).

### Result (871b594) - 2026-12-04

**What landed:**
- **Backend re-auth & non-overwriting backup-restore safety net** (`5ac179e`, `871b594`):
  - `agents-plugin-tool/internal/wscred/private_file_other.go`: exported `RestrictPrivateFile(name string) error` (`os.Chmod(name, 0o600)`) to match Windows's `private_file_windows.go` owner-only DACL contract.
  - `agents-plugin-tool/internal/wsdashboard/account_slot_signin.go`, `account_slots_routes.go`, `daemon.go`:
    - Added additive T0 `Reauth bool` on `POST /api/account/slots/sign-in/start` (`json:"reauth"`) and `accountSlotSignInStatus` (`json:"reauth,omitempty"`).
    - Validated explicit non-default managed slots (`400 invalid_slot_id`, `404 account_slot_not_found`, `400 unmanaged_slot_unsupported`, `400 invalid_config_dir` via Windows-prefix-normalized `withinDir`), serialized start preparation against `slots/remove` with `mutationMu` plus `slotSignInBusyForSlot` (`409 login_in_progress`), preserved existing labels (skipping `ReadAgySlotEmail`), ignored `activate: true`, skipped `AddSlot`/`SetActive`, and gated both `os.RemoveAll(slotDir)` sites with `!reauth`.
    - Implemented pre/post SHA-256 unchanged-credential detection (`auth_not_ready` on no-op exit 0) and an unconditional `!SlotAuthReady`-guarded in-memory backup-restore safety net (scrubbed via `clear(backupBytes)` on exit) running before `finishSlotSignIn` using non-overwriting exclusive publication (`os.Link` with `O_CREATE|O_EXCL` fallback) and private sibling quarantine-and-validate recovery so a valid concurrent token rotation is never clobbered.
    - Verified `/complete` and `completeAgySlotSignIn` preserve `reauth: true` end-to-end; on active managed `agy` slot re-auth success, invoke `d.planUsage.clearAgyAuthHoldAndReverify()` before `finishSlotSignIn` and `accountChanged()` (leaving active hold intact when re-authenticating an inactive slot).
  - `agents-plugin-tool/internal/wsdashboard/account_slots_reauth_test.go`: deterministic fake-CLI + real-fixture tests (`wstestutil.Wait`, zero raw `time.Sleep`) covering `codex` (`browser` & `device_auth`), `claude`, and `agy` (`/complete`) re-auth, unchanged-credential rejection, rejection matrix, non-destructive cancel/fail/timeout/preflight/setup-error recovery, late concurrent rotation race preservation, and active-only `agy` auth hold clearing.
- **11-locale i18n parity** (`cf71127`): added 9 alphabetically ordered `js.settings.account.*` keys (`slot_refresh_login`, `slot_reauth_in_progress`, `slot_reauth_picker_title`, `slot_reauth_picker_help`, `slot_reauth_started`, `slot_reauth_running_note`, `slot_reauth_succeeded`, `slot_unmanaged_unsupported`, `slot_sign_in_in_progress`) with exact `{0}` placeholder parity across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` files.
- **Frontend UI & tests** (`22c066c`):
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-shared.js`: mapped `unmanaged_slot_unsupported` and `sign_in_in_progress` in `errorText`.
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js` (842 lines / 38,645 bytes, within 1,000-line / 40 KiB guardrails): added managed-only `"Refresh login"` (`data-slot-refresh`), direct single-mode dispatch (`claude`/`agy`), Codex inline `acc-drawer` mode picker (`data-slot-reauth-picker`) with `localStorage["ws.account.codexReauthMode"]` memory and capture-phase `Escape`/Cancel/`closeEditors()` dismissal, re-auth drawer copy + running-session note + busy pill, disabled Rename/Remove (`data-slot-remove`) during active re-auth, `refreshStatus()` on direct `/complete` success, and `"ok"` completion notice in `block.noticeSlot`.
  - `agents-plugin-tool/internal/wsdashboard/frontend-settings-account-rework.test.js` & `testdata/account-settings.browser.cjs`: unit tests (13/13) and Playwright Chromium end-to-end coverage.

**Verification (on `w5090` after final code commit `871b594`):**
- `node --test internal/wsdashboard/frontend-settings-account-rework.test.js`: PASS (13/13, 299.9ms).
- `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wscred ./internal/wstestutil ./internal/wsi18n`: PASS (`wscred` 1.496s, `wstestutil`/ratchet 4.675s, `wsi18n` 6.987s).
- `env -u WS_MCP_NAMESPACE go test -race -count=1 ./internal/wsdashboard -run "TestAccountSlot|TestAgySlot|TestPhase3"`: PASS (14.924s).
- `env -u WS_MCP_NAMESPACE go test -count=1 ./internal/wsdashboard -run "TestAccountSettingsBrowser"`: PASS (Playwright Chromium, 25.722s).
- `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wscred ./internal/wsdashboard ./internal/wsi18n`: PASS (clean).
- Independent `code-review-lite` (`68d044de-01-findings.md`): 0 Critical, 1 Important (concurrent rotation window during rollback), 0 Minor; Important fixed in `871b594` and re-verified on `w5090`.

**Decisions & Smoke Notes:**
- Added `mutationMu` on `accountSlotSignIn` (ordered strictly outside `s.mu`, never taken by `runSlotSignIn`/`finishSlotSignIn`) to close the start-vs-remove TOCTOU window before `s.cancel` is armed.
- Implemented the `!SlotAuthReady`-guarded `0600` in-memory backup-restore safety net unconditionally with non-overwriting exclusive publication and sibling quarantine validation, per lead Flag 2.
- **Post-reload owner smoke check (`(2100)=a`):** Interactive real-browser OAuth against live providers (`codex login`, `codex login --device-auth`, `claude auth login`, `agy acp --gemini-dir <slotDir>/.gemini --login`) was intentionally not executed during this automated worker run; verify once against real managed slots after daemon reload.

#### Edition (6810cb1) - 2026-12-04

Addressed both Important findings from post-fix `code-review-lite` (`b51ccb46-01-findings.md`):
- Removed the unconditional `wsstate.AtomicReplaceFile` fallback in quarantine recovery (`account_slot_signin.go`): unified `restoreSlotCredentialFile` + `quarantineExistingSlotCredential` around a bounded non-overwriting exclusive-publish loop (`os.Link` with `O_CREATE|O_EXCL` fallback) where any displaced valid rotation supersedes the prior candidate.
- Retained the private `0700` quarantine directory holding a validated concurrent winner on any non-`ErrExist` publish error, quarantine error, or retry exhaustion unless the destination itself is confirmed `SlotAuthReady`.
- Added deterministic regressions in `account_slots_reauth_test.go` across `codex`, `claude`, and `agy` for internal winner-recovery newer rotation preservation, incomplete-file discard, publish-error winner retention, and retry-exhaustion winner retention.
- Verified on `w5090`: `go test -count=1 ./internal/wscred ./internal/wstestutil` (1.396s / 3.724s), `go test -race -count=1 ./internal/wsdashboard -run "TestAccountSlot|TestAgySlot|TestPhase3"` (14.590s), and `GOOS=windows go vet ./internal/wscred ./internal/wsdashboard` (PASS).

#### Edition (e2f8f28) - 2026-12-04

Addressed the final Important finding from `code-review-lite` (`7631037a-01-findings.md`):
- Removed all pathname `os.Remove(dstPath)` error cleanups from the `O_CREATE|O_EXCL` copy fallback in `publishPrivateFileExclusive` (`account_slot_signin.go`) and switched non-Windows fallback permission enforcement to fd-based `f.Chmod(0o600)`, eliminating any TOCTOU window that could unlink a newer concurrently rotated credential at `dstPath`.
- Guarded non-`ErrExist` publish error recovery in `restoreSlotCredentialFile` with `slotCredentialDiffers(credPath, candidate.path)` so a distinct valid concurrent replacement completes cleanly while an unsynced self-write after `sync`/`close` failure still reports error and retains any quarantined external winner directory.
- Added `TestAccountSlotReauthCopyFallbackErrorPreservesConcurrentReplacement` (`account_slots_reauth_test.go`) forcing the internal hard-link fallback across `codex`, `claude`, and `agy` for fallback success, `restrict`/`write`/`sync`/`close` faults with concurrent atomic rename replacement, and quarantined-winner sync failure without replacement.
- Verified on `w5090`: `go test -count=1 ./internal/wstestutil` (4.496s), `go test -race -count=1 ./internal/wsdashboard -run "TestAccountSlot|TestAgySlot|TestPhase3"` (15.112s), and `GOOS=windows go vet ./internal/wsdashboard` (PASS).
