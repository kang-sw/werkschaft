# Delegation Brief: Optional `ext/config_updated` RPC (T0) with Auto-Restart Fallback & Settings UI Feedback

## Context & Owner Decision
- Owner settled `(94)=b` on `chat-adapter`:
  - Give running (`enabled: true`) extensions primary control over how config & secret saves take effect via an optional host -> extension JSON-RPC method **`ext/config_updated`** (T0 backward-compatible).
  - When a running extension does not implement `ext/config_updated` (JSON-RPC `-32601` Method Not Found), automatically fall back to host `Restart()` so simple/legacy adapters immediately receive the saved config & secrets without an extra manual click.
  - Surface structured extension-chosen feedback (`applied`, `retry_recommended`, `restart_required`, `reauth_required`, `restarted`) in Settings -> Extensions.
- Branch: `impl/develop/wsext-config-updated-rpc`
- Worktree: `D:\Workspace\Repos\.ws-worktrees\devenv\atlantic-refurbish-envoy`
- Worker session key: `jitters-floral-excusably`

## Mandatory Manuals to Read Before Editing
Read all matching implementation convention manuals in this checkout before editing:
- `ai-docs/manuals/release-compatibility.md` (T0 compatibility rules)
- `ai-docs/manuals/performance.md` (in-memory runtime hints, zero extra disk writes)
- `ai-docs/manuals/testing.md` (event-driven sync, no real-time flakiness)
- `ai-docs/manuals/dashboard-style.md` (borderless tonal Material surface system, CSS tokens)

## Required Changes

### 1. Protocol Contract (`agents-plugin-tool/internal/wsext/protocol.go`) — T0 Additive
- Add `MethodExtConfigUpdated = "ext/config_updated"` in host -> extension method constants.
- Define `ConfigUpdatedParams`:
  - `Protocol string` (`json:"protocol"`)
  - `PluginID string` (`json:"plugin_id"`)
  - `InstanceID string` (`json:"instance_id"`)
  - `Config map[string]any` (`json:"config,omitempty"`)
  - `ConfigSecrets map[string]string` (`json:"config_secrets,omitempty"`) — revealed secrets from `wscred` (never log values)
  - `ChangedKeys []string` (`json:"changed_keys,omitempty"`) — sorted non-secret keys supplied/updated
  - `ChangedSecretKeys []string` (`json:"changed_secret_keys,omitempty"`) — sorted secret keys set or cleared (key names only, NEVER values)
- Define `ConfigUpdatedResult` and action constants:
  - `ConfigUpdateActionApplied = "applied"`
  - `ConfigUpdateActionRetryRecommended = "retry_recommended"`
  - `ConfigUpdateActionRestartRequired = "restart_required"`
  - `ConfigUpdateActionReauthRequired = "reauth_required"`
  - `Action string` (`json:"action"`), `Message string` (`json:"message,omitempty"`) — bound/sanitize `Message` consistently with `ext/status` and validate `Action` against the 4 known values.

### 2. Supervisor Runtime Control (`agents-plugin-tool/internal/wsext/supervisor.go`)
- Add `ConfigApplyOutcome` struct (JSON-serializable, `omitempty` fields):
  - `Action string` (`json:"action"`) — `"applied"`, `"retry_recommended"`, `"restart_required"`, `"reauth_required"`, `"restarted"`, `"not_running"`
  - `Message string` (`json:"message,omitempty"`)
  - `Restarted bool` (`json:"restarted,omitempty"`)
  - `Fallback bool` (`json:"fallback,omitempty"`)
  - `Error string` (`json:"error,omitempty"`)
- Add in-memory runtime hint fields on runner and `PluginSnapshot` (`omitempty` JSON tags, ZERO disk persistence):
  - `ConfigRestartRequired bool` (`json:"config_restart_required,omitempty"`)
  - `ConfigApplyAction string` (`json:"config_apply_action,omitempty"`)
  - `ConfigApplyMessage string` (`json:"config_apply_message,omitempty"`)
- Add `Supervisor.NotifyConfigUpdated(ctx context.Context, pluginID string, changedKeys, changedSecretKeys []string) ConfigApplyOutcome`:
  - Must be called AFTER both non-secret config (`SetConfig`) and `wscred` secrets/clears have been persisted, so both `ext/config_updated` and fallback `Restart()` observe the complete updated config + secrets.
  - If the plugin is NOT currently running (disabled / stopped / standby / no active transport): return `{Action: "not_running"}` without starting the process.
  - If running: build `ConfigUpdatedParams` (reusing the same non-secret + `CredStore.ExtensionPluginConfigSecrets` lookup helper logic as `buildInitializeParams`) and call `ext/config_updated` with a bounded RPC timeout.
  - Handle responses:
    1. `applied`: clear `ConfigRestartRequired` / `ConfigApplyAction` / `ConfigApplyMessage`; return `{Action: "applied", Message: res.Message}`.
    2. `retry_recommended`: clear `ConfigRestartRequired`; set `ConfigApplyAction = "retry_recommended"`, `ConfigApplyMessage = res.Message`; return `{Action: "retry_recommended", Message: res.Message}`.
    3. `restart_required`: set `ConfigRestartRequired = true`, `ConfigApplyAction = "restart_required"`, `ConfigApplyMessage = res.Message`; return `{Action: "restart_required", Message: res.Message}`.
    4. `reauth_required`: clear `ConfigRestartRequired`; set `ConfigApplyAction = "reauth_required"`, `ConfigApplyMessage = res.Message`; update auth/status state consistently with `reauth_required` handling (`handleInboundNotification` / `ext/status`); return `{Action: "reauth_required", Message: res.Message}`.
    5. JSON-RPC `-32601` (`METHOD_NOT_FOUND` — inspect exact error type returned by `internal/wsext/transport.go`): automatically call `s.Restart(ctx, pluginID)`.
       - On success: clear config-apply hints and return `{Action: "restarted", Restarted: true, Fallback: true}`.
       - On failure: set `ConfigRestartRequired = true`, `ConfigApplyAction = "restart_required"`, `ConfigApplyMessage = err.Error()`, and return `{Action: "restart_required", Fallback: true, Error: err.Error()}`.
    6. Any other RPC/transport/validation error (timeout, unknown action, broken pipe): do NOT fail the already-persisted config save; set `ConfigRestartRequired = true`, `ConfigApplyAction = "restart_required"`, `ConfigApplyMessage = err.Error()`, and return `{Action: "restart_required", Error: err.Error()}`.
- Clear `ConfigRestartRequired` / `ConfigApplyAction` / `ConfigApplyMessage` on `Restart`, `SetEnabled`, `OnUpgrade`. Also clear `retry_recommended` when `TestConnection` succeeds (`ok == true`).
- Emit snapshot/status notification when these runtime hints change (same pattern as `handleInboundNotification`).
- Inspect lock ordering carefully in `Supervisor` and `extension_routes.go` (`d.extLifecycleMu`) so calling `NotifyConfigUpdated` / fallback `Restart()` cannot deadlock!

### 3. Dashboard HTTP Handler (`agents-plugin-tool/internal/wsdashboard/extension_routes.go`)
- In `handleExtensionConfig` (`POST /api/extensions/{id}/config`):
  - Collect sorted `changedKeys` (from `req.Config`) and `changedSecretKeys` (union of `req.Secrets` and `req.ClearSecrets` key names only).
  - Persist non-secret config + secrets/clears as today.
  - Call `d.extSupervisor.NotifyConfigUpdated(r.Context(), id, changedKeys, changedSecretKeys)` (verify `d.extLifecycleMu` locking compatibility with `Restart()`).
  - Rebuild snapshot/view AFTER `NotifyConfigUpdated` and return `{state, auth, runtime, config_apply}` (T0 additive JSON field).

### 4. Settings -> Extensions UI & i18n
- Files:
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-extensions.js`
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-extensions.css` (follow `dashboard-style.md` borderless tonal styling; ensure zero CSS class collisions with other modules!)
  - All 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json`
- Behavior:
  - After `POST /api/extensions/{id}/config` succeeds, show context-aware notice from `resp.config_apply`:
    - `restarted`: config saved and extension automatically restarted to apply changes
    - `applied`: config applied live to running extension (+ extension message if present)
    - `retry_recommended`: config saved, extension recommends testing/retrying connection (+ extension message)
    - `restart_required`: config saved, restart required to apply changes (+ extension message)
    - `reauth_required`: config saved, re-authentication required (+ extension message)
    - `not_running` / absent: existing saved notice
  - Render persistent card-level tonal banner from `rt.config_restart_required` / `rt.config_apply_action` / `rt.config_apply_message` on card render (including after `refresh()` or reopening Settings):
    - For `restart_required` (or `rt.config_restart_required === true`): tonal warning banner + inline one-click `[Restart]` button that triggers `/restart` and refreshes.
    - For `retry_recommended`: tonal accent/info banner + inline one-click `[Test Connection]` button that triggers `/test-connection` and refreshes.
    - Avoid duplicating the crash `manual_restart_required` banner if both are present (or display cleanly without overlap).
  - Add all new i18n keys to EVERY locale table in `agents-plugin-tool/internal/wsi18n/tables/` (all 11 JSON files).

### 5. Protocol Docs / Mock Adapter (if applicable)
- Check if any in-repo protocol doc or mock adapter/test fixture under `internal/wsext/` or `scripts/` enumerates `ws-ext/v1` methods; update cleanly if small and directly relevant. Do not touch unrelated packages.

## Verification Requirements (STRICT)
- **NEVER run `go test` locally** (Windows AhnLab V3 rule). Run ALL Go & Playwright tests on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run`:
  ```bash
  D:/sys_lock.sh remote w5090 parallel-run ext-cfg-upd 25 --sync 'D:\Workspace\Repos\.ws-worktrees\devenv\atlantic-refurbish-envoy' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright; cd agents-plugin-tool && go vet ./internal/wsext/... ./internal/wsdashboard/... ./internal/wsi18n/... && go test -race ./internal/wsext/... && go test -run "TestExtension|TestCSSClassesDoNotCollideAcrossModules" ./internal/wsdashboard/... && go test ./internal/wsi18n/...'
  ```
- Write thorough unit tests in `internal/wsext/` covering all 6 outcomes (`applied`, `retry_recommended` + clear on `TestConnection`, `restart_required` + clear on `Restart`, `reauth_required`, `-32601` auto-restart fallback verifying subprocess receives new config & secrets, not-running no-op, and RPC error/invalid action fallback to `restart_required`).
- Write HTTP route tests in `internal/wsdashboard/extension_routes_test.go` covering `POST /api/extensions/{id}/config` `config_apply` outcomes & snapshot state.
- Add/extend browser regression test in `TestExtensionSettingsBrowser` (`extension-settings.browser.cjs`) verifying the `restart_required` / `retry_recommended` banner & inline action button and `restarted` fallback notice render and work in real Chromium.
- Note: if `wsi18n` `TestEveryUsedKeyIsInTheEnglishTable` reports a pre-existing unrelated failure (e.g., `js.loading` in `overview.js`), verify explicitly that ZERO of your new keys fail and report the exact output.

## Commit & Handoff Rules
- Commit all changes cleanly on `impl/develop/wsext-config-updated-rpc` using `ws/git.commit` (explicit `paths`, concise title, `## AI Context` explaining T0 compatibility & design choices).
- **Attribution rule:** Do NOT add any `Co-Authored-By` trailer (non-Claude worker).
- Do NOT merge into `develop`, do NOT push, and do NOT release the worktree. Leave the worktree clean on the committed branch and report exact commit hash, modified files, test results, and any edge cases back to the lead.
