---
title: "계정 관리 탭 관리형 하네스 슬롯 '로그인 갱신'(OAuth 재인증) 추가"
---

# Account Management: Add "Refresh Login" (OAuth Re-Authentication) to Managed Harness Slots

## Background

In the dashboard Account Management tab (`/settings?section=account`), default harness rows expose a `"Recheck"` action, whereas non-default managed harness slots (`claude`, `codex`, `agy`, e.g., `ki6080@gmail.com [Managed]`) currently render only `"Rename"` (`slots/rename`) and `"Delete"` (`slots/remove`). Meanwhile, `pi-rpc` already provides per-slot re-login (`dashboard-settings-account-pirpc.js:458-470`).

Because OAuth tokens have a finite TTL and periodically expire or enter auth hold, users need a `"Refresh login"` action directly on managed harness slots that re-opens the OAuth sign-in flow against the existing slot directory without deleting/re-creating the slot or wiping existing credentials if the refresh is cancelled or fails.

## Grounded Codebase Surface

*(Starting points to verify and expand at `ready/` fact-population.)*

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-harness.js:446-525`: non-default harness slots (`claude`, `codex`, `agy`) currently render only Rename (`slots/rename`) and Delete (`slots/remove`); `pi-rpc` already renders per-slot re-login (`dashboard-settings-account-pirpc.js:458-470`).
- `agents-plugin-tool/internal/wsdashboard/account_slot_signin.go:133-278,280-470`: `handleAccountSlotSignInStart` currently rejects existing slots (`409 slot_exists` at `:182-185`), unconditionally creates a new directory (`CreateManagedSlotDirUnder` at `:223`), and deletes `slotDir` via `os.RemoveAll(slotDir)` on cancel/error (`:294-299`) — re-auth **must** skip `os.RemoveAll(slotDir)` and `AddSlot` so cancelled or failed refreshes never wipe valid credentials.
- `agents-plugin-tool/internal/wscred/slot_login.go:113-215`, `slot_login_agy.go:46-105`, `plan_usage_agy.go:528-547` (`clearAgyAuthHoldAndReverify`), `sysopen_route.go:106-121`.

## Constraints

- **Never wipe existing slot credentials on cancel/error:** In re-auth mode, `account_slot_signin.go` must never call `os.RemoveAll(slotDir)` on failure/cancellation and must never call `AddSlot` to duplicate or clobber an existing slot entry.
- **No accidental slot-label overwrite:** Confirm `(2099)` so user-renamed labels on `agy` (or other harness) slots are preserved unless explicitly requested.
- **Compatibility:** Extending existing sign-in endpoints or adding an additive route must preserve **T0** compatibility per `ai-docs/manuals/release-compatibility.md`.
- **11-locale parity & Settings catalog:** Add localized strings (`"Refresh login"` button, drawer title/status, error states) across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables and obey `ai-docs/manuals/config-settings-ui.md`.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)

## Phases

*(Tentative — pending settlement of `## Open Decision Queue` items `(2096)`–`(2100)` before `ready/` promotion.)*

### Phase 1: Backend Re-Auth Sign-In Flow & Harness Slot "Refresh Login" UI

**Goal:** Allow users to trigger OAuth re-authentication on existing harness slots from the Account Management tab, safely overwriting tokens in place without risking slot directory deletion on cancel/error.

**Tentative Scope:**
1. Update `account_slot_signin.go` (and `wscred` login helpers if needed per `(2097)`/`(2100)`) to support re-auth against an existing slot's `config_dir` (`slot_id` lookup, skipping `slot_exists`, `CreateManagedSlotDirUnder`, `AddSlot`, and `os.RemoveAll(slotDir)` on cancel/failure).
2. Wire post-reauth handling for `agy` (`(2099)` — label preservation, `clearAgyAuthHoldAndReverify` + usage re-probe) and Codex login mode (`(2098)`).
3. Add `"Refresh login"` action button and re-auth drawer flow in `dashboard-settings-account-harness.js` (per eligibility `(2096)`), reusing `d.slotSignIn` and `renderSlotDrawer` where settled, plus 11-locale strings in `internal/wsi18n/tables/*.json`.

**Verification:**
- Go unit/integration tests for `account_slot_signin.go` verifying: (a) successful re-auth against an existing slot updates credentials without duplicating the slot, (b) cancel/error during re-auth preserves `slotDir` and existing credential files (`os.RemoveAll` never invoked), and (c) `agy` active-slot auth-hold clearing + label preservation per `(2099)`.
- CLI check / test coverage confirming `codex login`, `claude auth login`, and `agy acp --gemini-dir ... --login` overwrite behavior (`(2100)`).
- Frontend/Playwright check verifying `"Refresh login"` button visibility, OAuth drawer open/poll/cancel states, and live account status refresh.

## Open Decision Queue

Last ID: (2100)

- (2096) [open] [policy] Slot eligibility for the "Refresh login" action.
  - a) **(Recommended)** Managed (`slot.Managed`) slots only across `claude`, `codex`, and `agy` (matching the managed OAuth lifecycle; custom `config_dir` slots manage auth externally).
  - b) Both managed (`slot.Managed`) slots and custom `config_dir` (`!slot.Managed`) slots for `codex` / `claude` (allowing in-place OAuth refresh into user-specified `config_dir`s too).
- (2097) [open] [policy] Backend API shape for slot re-authentication.
  - a) **(Recommended)** Extend `POST /api/account/slots/sign-in/start` with additive `reauth: true` (T0 compatible; reuses existing `d.slotSignIn` state machine, polling/cancel endpoints, and `renderSlotDrawer` UI).
  - b) Add a dedicated `POST /api/account/slots/sign-in/reauth` endpoint separate from `start`.
- (2098) [open] [policy] Codex login mode when refreshing an existing slot.
  - a) Launch `browser` OAuth directly (1-click refresh, skipping mode selection).
  - b) **(Recommended)** Show the `browser` / `device_auth` picker in the re-auth drawer (or remember the slot's last login mode with a toggle to switch), supporting headless/remote setups too.
- (2099) [open] [policy] `agy` post-reauth label preservation and active-slot auth-hold recovery.
  - a) **(Recommended)** Always preserve the existing slot label (never overwrite a user-customized label with `ReadAgySlotEmail`), and automatically call `clearAgyAuthHoldAndReverify` + re-probe usage when refreshing the active slot (or any slot currently in `agyAuthHold`).
  - b) Refresh `ReadAgySlotEmail` as label if the label currently equals the old email (updating only when email changed and no custom nickname was set), and require manual Recheck for usage.
- (2100) [open] [policy] CLI overwrite behavior and active-session token propagation.
  - a) **(Recommended)** Verify during `ready/` fact-population that `codex login`, `claude auth login`, and `agy acp --gemini-dir ... --login` cleanly overwrite existing/expired tokens without interactive "already logged in" prompts (passing `--force`/equivalent flags if needed), and document/display a subtle note that already-running subprocesses pick up refreshed tokens on next turn or restart.
  - b) Require stopping/pausing active sessions using that slot before running re-auth.
