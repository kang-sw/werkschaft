---
title: "세션 레일 자식 실행 중 수동 절전 허용 및 리드 15분 파킹 타임아웃 부활"
---

# Session Rail Manual Sleep While Subagents Run & Restore 15-Minute Lead Auto-Parking Timeout

## Background

During hosted multi-agent sessions, a lead whose own turn is `waiting` while only child subagents are actively running currently displays the red unsafe-stop square (`#i-stop`, `d-stop-unsafe`) on the session rail and rejects normal `safe_only: true` sleep clicks (`409`). In addition, automatic idle parking for hosted leads has been disabled (`0` seconds) since commit `24275290` (even after commit `592823e4` added child-aware `keepsAwakeLocked()` protection), and `idle_timeout_seconds` is only configurable per profile rather than exposed through `wsconfig` and the Settings UI.

Source audit (`2026-12-03`) confirmed:
- **Stop vs Sleep vs Close semantics:**
  - `Stop` (`agents-plugin-tool/internal/wsagent/runner_operations.go:284-291`, `runner_events_process.go:260-335`) only stops the selected lead's backend process/holder; child subagents and hosted `ws/exec_*` holders continue running.
  - `SleepIdle` (`runner_operations.go:302-365`) uses the same process stop after checking `idleNow()` (`runner_conv.go:638-652`, `runner_events_process.go:459-491`), which rejects active children (`keepsAwakeLocked()`).
  - `CloseConversation` (`runner_operations.go:623-657,876-948`) recursively closes descendants deepest-first (stopping their execs and processes) and marks the lead permanently closed.
- **Wake coverage for an open stopped lead:**
  - Child turn-done mail (`internal/mcp/agent_report.go:13-44`), peer mail (`internal/wsdashboard/inbox_routes.go:251-271`), user chat, whiteboard nudges (`internal/mcp/whiteboard_nudges.go:522-538`), hosted exec completion (`internal/wsagent/exec_seams.go:358-443`), and daemon persistent cron (`internal/wsagent/cron_seams.go:39-51,85-117`) all wake and restart a stopped open lead via `runner_conv_input.go:15-100,280-297`.
  - **Known caveat:** Harness in-process background tasks/monitors and native in-process timers (such as AGY `schedule`) are cleared when the lead's harness process stops (`runner_events_process.go:183-200`).
- **Idle timeout current state:**
  - `agents-plugin-tool/internal/wsagent/profile.go:47-49,113-116,152-161` defaults workers to `600` seconds and leads to `0` (never); `runner_events.go:822-834` arms the idle timer only for positive values; `runner_conv.go:802-806` rechecks `idleNow()` before stopping.
  - Neither `config_registry.go` nor `config-manifest.json` / `dashboard-config-manifest.json` exposes a lead idle/parking timeout setting.

## Decisions

- **`(2072)=b` (Owner confirmed 2026-12-03):** Split manual rail sleep from automatic idle parking:
  1. **Manual rail sleep (`#i-moon`, `d-stop-safe`, `safe_only: true`):** Allow safe sleep when the lead's own turn, approval/permission waits, compaction, and in-process background tasks are idle — even when child subagents (`runningAgents > 0`) or hosted `ws/exec_*` jobs are still running — because children and hosted execs keep running and their completion notices wake the lead automatically. Keep the red unsafe-stop state (`#i-stop`, `d-stop-unsafe`) when the lead's own turn, compaction, permission wait, or in-process background work is active. Clarify in rail/sleep tooltips that active children continue and wake the lead upon completion.
  2. **Automatic lead idle parking:** Keep existing child-aware `keepsAwakeLocked()` protection (`idleNow()` requires no active children and no live hosted execs) so active subagent bursts do not suffer repeated cold restarts or lose in-process timers mid-burst; auto-park after 15 minutes of true idle once children finish.
  3. **In-process `schedule` vs daemon persistent cron (owner note on `(2072)=b`):** Because harness in-process timers (such as AGY `schedule`) are not reliably detectable across harnesses and disappear when a lead sleeps, also evaluate and document/implement steering or restricting harness-local `schedule` timers in favor of daemon persistent cron where hosted cron is available (or record clear scope boundary if deferred to a follow-up ticket during `ready/` promotion).
- **`(2073)` (Owner confirmed 2026-12-03):** Restore default lead auto-parking timeout to **15 minutes (`900` seconds)** and expose it as a configurable setting in `wsconfig` + Settings UI (allowing `0` for no auto-parking / disabled).
- **Compatibility Tier:** **T0 (transparent)** — additive config key with sensible default (`900` seconds, `0` disables) and additive safe-stop predicate refinement; older binaries ignore unknown config keys and preserve existing behavior.

## Constraints

- Maintain `ai-docs/manuals/config-settings-ui.md` parity across `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `config_proposals.go`, and i18n tables (`en.json` / `ko.json`).
- Follow `ai-docs/manuals/wsflow-mirroring.md` (run `agents-plugin-tool/scripts/generate-package-assets.py --check`), `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- Keep all edited non-exempt files under 40,960 bytes; do not add CSS `:has(` selectors or defensive `typeof` guards in production JS.
- Never allow `Stop` or `Sleep` to terminate child subagents or hosted exec holders; `Close` (`CloseConversation`) remains the sole recursive descendant teardown operation.

## Phases

### Phase 1: Manual Child-Tolerant Rail Sleep, 15-Minute Lead Auto-Parking Default, and Config/Settings Exposure

1. **Manual safe-stop predicate & rail UI (`wsdashboard` + `wsagent`):**
   - Separate the manual `safe_only` rail sleep predicate (`pageview_rail_row.go:55-64,281-322` and `runner_operations.go:444-500`) from the auto-idle predicate (`idleNow()` / `keepsAwakeLocked()` in `runner_conv.go:638-652`, `runner_events_process.go:459-491`):
     - Manual safe-sleep (`d-stop-safe` / `#i-moon` / `safe_only: true`) succeeds when the lead itself has no active turn, compaction, permission/approval wait, or in-process background task, even if child subagents (`runningAgents > 0`) or hosted exec holders are active.
     - Preserve `Busy` / running-child status indicators on the rail row so the user still sees active children clearly, and update `ko.json` / `en.json` stop/sleep tooltip copy to note that active children continue and wake the lead on completion.
   - Keep `SleepIdle` bulk action and automatic idle-timeout parking bound to full `idleNow()` (`keepsAwakeLocked()` active — waits until children and owned live execs finish before starting the idle countdown).
   - Update `rail_safe_stop_test.go` and backend `runner_operations` / `safe_only` tests to pin both behaviors (manual safe-sleep allowed with running child vs blocked during active lead turn/in-process background task; auto-idle still blocked while child runs).

2. **Lead auto-parking timeout default (`900s`) and config/Settings UI exposure:**
   - Add a config key (e.g. `hosted.lead_idle_timeout_seconds` or canonical `wsconfig` key aligned with existing `hosted.*` naming in `config_registry.go` and `wsconfig/scope.go`) defaulting to `900` (15 minutes), where `0` disables automatic lead parking.
   - Wire the resolved config value into lead profile timeout resolution (`internal/wsagent/profile.go:47-49,113-116,152-161` and `runner_events.go:822-834`), preserving explicit per-profile overrides and worker default (`600s`).
   - Register the setting across `config_registry.go`, all config manifests (`config-manifest.json`, `agy-config-manifest.json`, `dashboard-config-manifest.json`), dashboard Settings UI metadata/routes, and `en.json` / `ko.json` translations, then regenerate package assets.

3. **In-process `schedule` -> daemon persistent cron guidance / guard evaluation:**
   - Audit hosted lead instructions / prompt injection (`agents-plugin-wsflow/` / `internal/wsagent/`) to guide or restrict harness-local `schedule` timers in favor of daemon persistent cron (`ws/cron.*` or equivalent) when hosted, preventing silent timer loss across manual sleep or auto-parking. Confirm exact mechanism during `ready/` fact population.

4. **Verification:**
   - Go unit tests (`-race`) for `internal/wsagent`, `internal/wsconfig`, `internal/wsdashboard` (`TestRailSafeStop*`, config settings catalog tests), `internal/mcp`, and `GOOS=windows go vet ./...` under `agents-plugin-tool/`.
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `python3 -m unittest discover agents-plugin-wsflow/tests`.
   - Frontend build & verification (`cd agents-plugin-tool/frontend && node build.mjs --check && npm run verify`) if any frontend rail JS/i18n changes.
