---
title: "세션 레일 자식 실행 중 수동 절전 허용 및 리드 15분 파킹 타임아웃 부활"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2de7c41479f40bc4
sage-review-completeness-reviewed: 2de7c41479f40bc4
completed: 2026-12-03
---

# Session Rail Manual Sleep While Subagents Run & Restore 15-Minute Lead Auto-Parking Timeout

## Background

During hosted multi-agent sessions, a lead whose own turn is `waiting` while only child subagents are actively running currently displays the red unsafe-stop square (`#i-stop`, `d-stop-unsafe`) on the session rail and rejects normal `safe_only: true` sleep clicks (`409`). In addition, automatic idle parking for hosted leads has been disabled (`0` seconds) since commit `24275290` (even after commit `592823e4` added child-aware `keepsAwakeLocked()` protection), and `idle_timeout_seconds` is only configurable per profile rather than exposed through `wsconfig` and the Settings UI.

Source audit (`2026-12-03`) confirmed:
- **Stop vs Sleep vs Close semantics:**
  - `Stop` (`agents-plugin-tool/internal/wsagent/runner_operations.go:284-291`, `runner_events_process.go:260-335`) only stops the selected lead's backend process/holder; independently daemon-hosted child subagents and hosted `ws/exec_*` holders continue running, while native agents belonging to the stopped harness are marked ended (`agents-plugin-tool/internal/wsagent/runner_events_process.go#L203-L214`).
  - `SleepIdle` (`runner_operations.go:302-365`) uses the same process stop after checking `idleNow()` (`agents-plugin-tool/internal/wsagent/runner_events_process.go#L459-L491`; `runner_conv.go:638-652` instead defines `safeStopSelfLocked()`), which rejects active children (`keepsAwakeLocked()`).
  - `CloseConversation` (`runner_operations.go:623-657,876-948`) recursively closes descendants deepest-first (stopping their execs and processes) and marks the lead permanently closed.
- **Wake coverage for an open stopped lead:**
  - Child turn-done mail (`internal/mcp/agent_report.go:13-44`), peer mail (`internal/wsdashboard/inbox_routes.go:251-271`), user chat, whiteboard nudges (`internal/mcp/whiteboard_nudges.go:522-538`), hosted exec completion (`internal/wsagent/exec_seams.go:358-443`), and daemon persistent cron (`internal/wsagent/cron_seams.go:39-51,85-117`) provide wake-capable input to a stopped open lead via `runner_conv_input.go:15-100,280-297`; delivery remains subject to admission gates, including interactive ChatGPT plan background consent for cron (`agents-plugin-tool/internal/wsagent/cron_seams.go#L85-L117`).
  - **Known caveat:** Harness in-process background tasks/monitors are cleared when the lead's harness process stops (`agents-plugin-tool/internal/wsagent/runner_events_process.go#L183-L200`); harness-local in-process timers (such as AGY's native `schedule` tool, whose persistence is harness-internal rather than daemon-managed) are not guaranteed to survive process stop, unlike daemon persistent `ws/cron`.
- **Idle timeout current state:**
  - `agents-plugin-tool/internal/wsagent/profile.go:47-49,113-116,152-161` defaults workers to `600` seconds and leads to `0` (never); `runner_events.go:822-834` arms the idle timer only for positive values; `runner_conv.go:802-806` rechecks `idleNow()` before stopping.
  - Neither `config_registry.go` nor `config-manifest.json` / `dashboard-config-manifest.json` exposes a lead idle/parking timeout setting.

## Decisions

- **`(2072)=b` (Owner confirmed 2026-12-03):** Split manual rail sleep from automatic idle parking:
  1. **Manual rail sleep (`#i-moon`, `d-stop-safe`, `safe_only: true`):** Allow safe sleep when the lead's own turn, approval/permission waits, compaction, and in-process background tasks are idle — even when child subagents (`runningAgents > 0`) or hosted `ws/exec_*` jobs are still running — because children and hosted execs keep running and their completion notices wake the lead automatically. Keep the red unsafe-stop state (`#i-stop`, `d-stop-unsafe`) when the lead's own turn, compaction, permission wait, or in-process background work is active. Clarify in rail/sleep tooltips that active children continue and wake the lead upon completion.
  2. **Automatic lead idle parking:** Keep existing child-aware `keepsAwakeLocked()` protection (`idleNow()` requires no active children and no live hosted execs) so active subagent bursts do not suffer repeated cold restarts or lose in-process timers mid-burst; auto-park after 15 minutes of true idle once children finish.
  3. **In-process `schedule` vs daemon persistent cron (owner note on `(2072)=b`):** Because harness in-process timers (such as AGY `schedule`) are not reliably detectable across harnesses and disappear when a lead sleeps, also evaluate and document/implement steering or restricting harness-local `schedule` timers in favor of daemon persistent cron where hosted cron is available (or record clear scope boundary if deferred to a follow-up ticket during `ready/` promotion).
- **`(2073)` (Owner confirmed 2026-12-03):** Restore default lead auto-parking timeout to **15 minutes (`900` seconds)** and expose it as a configurable setting in `wsconfig` + Settings UI (allowing `0` for no auto-parking / disabled).
- **`(2077)` (Auto-confirmed `[announced]`):** Manual rail safe-sleep (`safe_only: true`, `#i-moon`) allows sleeping while **daemon-hosted child subagents** (`ws/agent.spawn`) or **hosted `ws/exec_*` jobs** are active, and continues to block (`#i-stop`, `d-stop-unsafe`) when **native harness agents** (`c.live.hasRunningNativeAgents()`) or harness in-process background tasks (`c.bgTasks > 0`) are running — citing platform constraint `agents-plugin-tool/internal/wsagent/runner_events_process.go#L203-L214` (stopping the lead harness marks its native agents ended while daemon-hosted children survive), existing `safeStopSelfLocked()` (`agents-plugin-tool/internal/wsagent/runner_conv.go#L648`), and confirmed `(2072)=b`.
- **`(2078)` (Auto-confirmed `[technical]`):** Use **`hosted.lead_idle_timeout_seconds`** (string-encoded non-negative integer seconds in `Config.Overrides`, default `"900"`, `"0"` disables, default scope `global` overridable per `project`/`repo`/`session`) over a profile-only JSON field or new top-level `Config` struct member — aligns with `hosted.plugin_package` (`agents-plugin-tool/internal/wsconfig/scope.go#L39`) and keeps persisted config strictly **T0 (transparent)**: older binaries unmarshal unknown `Overrides` map entries without error (`agents-plugin-tool/internal/wsconfig/config.go#L40, #L120-L128`), preserve them on write (`agents-plugin-tool/internal/wsconfig/preserve.go#L14-L46`), and ignore them on read.
  - *Rejected:* Adding a new top-level `Config` struct field or profile-only JSON key — breaks uniform `wsconfig` scope/Settings UI layering without benefit.
- **`(2079)=a` (Owner confirmed 2026-12-03):** Add lightweight hosted-lead prompt guidance in this ticket steering leads to prefer daemon persistent `ws/cron` (`agents-plugin-tool/internal/mcp/server_cron.go`, `agents-plugin-tool/internal/wsagent/cron_seams.go#L85-L117`) over harness-local in-process `schedule` timers when wake-across-sleep persistence is needed; defer hard native `schedule` tool removal/blocking to a separate follow-up ticket.
  - *Rejected:* Deferring prompt guidance too (leaves silent timer-loss footgun unaddressed); implementing hard native `schedule` tool removal across harness adapters in this ticket (widens blast radius).
- **Cross-ticket alignment with `(2080)=a` (`261203-feat-idle-compaction-nudge`, Owner confirmed 2026-12-03):** `IdleCompactionNudge` keeps its `25m` default and wakes a parked open lead once at minute 25 (then lets this ticket's `15m` auto-parking timer re-park it), so this ticket's `15m` (`900s`) lead auto-parking default and `idleNow()` / `keepsAwakeLocked()` semantics remain unchanged.
- **Compatibility Tier:** **T0 (transparent)** — additive string override key `hosted.lead_idle_timeout_seconds` in `Config.Overrides` (`agents-plugin-tool/internal/wsconfig/config.go#L40, #L120-L128`, `agents-plugin-tool/internal/wsconfig/preserve.go#L14-L46`) and additive safe-stop predicate refinement; older binaries preserve and ignore the unknown key and keep existing stop behavior.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Maintain `ai-docs/manuals/config-settings-ui.md` parity across `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `config_proposals.go`, and i18n tables (`en.json` / `ko.json`).
- Follow `ai-docs/manuals/wsflow-mirroring.md` (run `agents-plugin-tool/scripts/generate-package-assets.py --check`), `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- Keep all edited non-exempt files under 40,960 bytes; do not add CSS `:has(` selectors or defensive `typeof` guards in production JS.
- Never allow `Stop` or `Sleep` to terminate child subagents or hosted exec holders; `Close` (`CloseConversation`) remains the sole recursive descendant teardown operation.
- Hard native `schedule` tool removal/blocking across harness adapters is explicitly out of scope (deferred to a follow-up ticket per `(2079)=a`).

## Prior Decisions

- 003456c26 (2026-12-03, commit): "Real runner registration preserves open conversations on process exit (Hosted=Lead, HostStopped from PID, EndedAt only from ClosedAt)." — bearing: constrains
- 261203-feat-idle-compaction-nudge (2026-12-03, Decisions): "If default lead auto-parking is 15 minutes while IdleCompactionNudge defaults to 25 minutes, the lead process will already be parked when minute 25 arrives." — bearing: constrains
- 69e9f250d (2026-11-17, commit): "sleep-idle stops idle, skips one that became busy, a waiting one and an unknown id; stopped session resumes on send" — bearing: supports
- 133bce57e (2026-11-16, commit): "disable idle stop by default for Pi and Claude hosted sessions while retaining explicit timeout overrides." — bearing: constrains
- 5a44e6963 (2026-11-16, commit): "A child with background work also protects its parent." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/profile.go, runner_operations.go, agents-plugin-wsflow/config-manifest.json, dashboard-config-manifest.json |
| scope.surface | cross-module | wsagent, wsconfig, mcp config registry, dashboard settings and plugin manifests |
| scope.new_public_symbol | yes | `hosted.lead_idle_timeout_seconds` configuration key (`wsconfig.ItemHostedLeadIdleTimeoutSeconds`) |
| scope.new_type_contract | yes | New integer config contract: default 900 seconds, zero disables, explicit profile overrides preserved |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/safe_stop_test.go, lead_idle_test.go, sleep_idle_test.go, worker_background_idle_test.go, internal/wsdashboard/rail_safe_stop_test.go, config_routes_test.go |
| complexity.reuse_points | confirmed | Read safeStopSelfLocked, admitsSafeStop, idleNow, SleepIdle, Profile.IdleTimeout, DeliverCron and inboxChanged |
| complexity.side_effect_risk | high | Process retirement clears harness background state and timers; wake and child ownership must survive |
| risk.correctness | high | Manual admission and automatic idle retirement require different predicates under concurrent child and exec transitions |
| risk.fit | moderate | Config must preserve profile overrides and agree across Settings UI and three manifests |
| risk.test | high | Existing descendant-safe-stop tests enforce behavior this ticket changes; wake and countdown races need coverage |
| risk.security_or_contract | moderate | Additive persisted config and changed safe_only admission semantics require compatibility and consent review |

## Phases

### Phase 1: Manual Child-Tolerant Rail Sleep, 15-Minute Lead Auto-Parking Default, and Config/Settings Exposure

1. **Manual safe-stop predicate & rail UI (`wsdashboard` + `wsagent`):**
   - Separate the manual `safe_only` rail sleep predicate (`pageview_rail_row.go:55-64,281-322` and `runner_operations.go:444-500`) from the auto-idle predicate (`idleNow()` in `agents-plugin-tool/internal/wsagent/runner_events_process.go#L459-L491`; `safeStopSelfLocked()` in `agents-plugin-tool/internal/wsagent/runner_conv.go#L638-L652` currently includes `c.ownsLiveExec()` at `#L645`, and `admitsSafeStop` re-checks root exec counts at `runner_operations.go#L492-L498`):
     - Introduce a dedicated manual self-safe-stop predicate (used by both manual `safe_only: true` admission and `SessionMeta.SafeStop` so the rail button and backend `409` check always agree) that drops `c.ownsLiveExec()` and descendant checks while still blocking when the lead itself has an active turn, compaction, permission/approval wait, native harness agents (`hasRunningNativeAgents()`), or in-process background task (`bgTasks > 0`), allowing sleep while daemon-hosted child subagents (`ws/agent.spawn`) or hosted `ws/exec_*` holders are active (per `(2077)`). On the rail row (`pageview_rail_row.go#L320`), do not let aggregate daemon-child `row.runningAgents > 0` or `row.OwnExecJobs > 0` override `meta.SafeStop` while still respecting native harness agent safety.
     - Preserve `Busy` / running-child status indicators on the rail row so the user still sees active children clearly, and update `ko.json` / `en.json` stop/sleep tooltip copy to note that active children continue and wake the lead on completion.
   - Keep `SleepIdle` bulk action and automatic idle-timeout parking bound to full `idleNow()` (`keepsAwakeLocked()` active — waits until children and owned live execs finish before starting the idle countdown).
   - Update `rail_safe_stop_test.go` and backend `runner_operations` / `safe_only` tests to pin both behaviors (manual safe-sleep allowed with running daemon child / hosted exec vs blocked during active lead turn, native harness agent, or in-process background task; auto-idle still blocked while child runs).

2. **Lead auto-parking timeout default (`900s`) and config/Settings UI exposure:**
   - Add config key `hosted.lead_idle_timeout_seconds` (`wsconfig.ItemHostedLeadIdleTimeoutSeconds`, per `(2078)`) defaulting to `900` (15 minutes), where `0` disables automatic lead parking.
   - Wire the resolved config value into lead profile timeout resolution (`internal/wsagent/profile.go:47-49,113-116,152-161` and `runner_events.go:822-834`), preserving explicit per-profile overrides and worker default (`600s`).
   - Register the setting across `config_registry.go`, all config manifests (`config-manifest.json`, `agy-config-manifest.json`, `dashboard-config-manifest.json`), dashboard Settings UI metadata/routes, and `en.json` / `ko.json` translations, then regenerate package assets.

3. **In-process `schedule` -> daemon persistent `ws/cron` hosted-lead prompt guidance (`(2079)=a`):**
   - Add concise hosted-lead prompt guidance in daemon-injected hosted-lead instructions (`agents-plugin-tool/internal/wsagent/`, alongside existing hosted-tool guidance such as `agy.go#L161` / `agent_tools.go`, complying with `ai-docs/manuals/skill-authoring.md` and `ai-docs/manuals/shipped-surface-boundary.md`) steering hosted leads to prefer daemon persistent `ws/cron` over harness-local in-process `schedule` timers when persistent wake across manual sleep or auto-parking is needed. Do not implement hard native `schedule` tool removal/blocking in this ticket (deferred to a follow-up ticket).

4. **Verification:**
   - Go unit tests (`-race`) for `internal/wsagent`, `internal/wsconfig`, `internal/wsdashboard` (`TestRailSafeStop*`, config settings catalog tests), `internal/mcp`, and `GOOS=windows go vet ./...` under `agents-plugin-tool/`.
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `python3 -m unittest discover agents-plugin-wsflow/tests`.
   - Frontend build & verification (`cd agents-plugin-tool/frontend && node build.mjs --check && npm run verify`) if any frontend rail JS/i18n changes.

### Result (e037b65e7) - 2026-12-03

- **Landed commits (`9d406b05f..e037b65e7` on `impl/track/v0.55.1/hanky-step-wool`):**
  - `cc68655ed` — Separated manual `safe_only: true` rail sleep from auto-idle (`idleNow()` / `SleepIdle`): aligned `safeStopSelfLocked()`, `admitsSafeStop`, `SessionMeta.SafeStop`, and `State.SafeStop` on a self-only safety predicate (allowing daemon-hosted child subagents and hosted `ws/exec_*` jobs to continue running and wake the lead on completion while still blocking on own turn, approval/permission waits, compaction, `bgTasks > 0`, non-holder processes, and native harness agents); removed unused `descendantsAllowSafeStop` / `blocksParentSafeStopLocked`; updated `pageview_rail_row.go` to gate the SafeStop override on `runningNativeAgents` (`wslive.NativeAgentID`) instead of aggregate `runningAgents` / `OwnExecJobs` while preserving `Busy` / child indicators; updated `rail.stop.safe` tooltips across all 11 locale tables; updated `safe_stop_test.go` and `rail_safe_stop_test.go`.
  - `f2c55ef69`, `b63678012`, `663be332e` — Added `wsconfig.ItemHostedLeadIdleTimeoutSeconds` (`hosted.lead_idle_timeout_seconds`, default `"900"`, `"0"` disables, default scope `global` overridable per `project`/`repo`/`session`, T0 transparent in `Config.Overrides`); restored `DefaultLeadIdleTimeout = 900s` (`15m`) in `wsagent/profile.go` and wired conversation-scoped timeout resolution in `runner_lead_start.go` (preserving explicit profile `IdleTimeoutSeconds` overrides including `0` and the `600s` worker default, while keeping child-aware `idleNow()` / `keepsAwakeLocked()` active); registered the setting in `config_registry.go`, `server_config.go`, `wsconfigservice/transfer_portability.go`, `config_transfer_audit_test.go`, `dashboard-settings-catalog.json`, and all 11 locale tables under `internal/wsi18n/tables/` (adapter manifests `config-manifest.json`, `agy-config-manifest.json`, and `dashboard-config-manifest.json` remain namespace-scoped to `claude.*`, `agy.*`, and `dashboard.*` per the core-vs-adapter ownership split).
  - `e037b65e7` — Added concise, downstream-neutral hosted-lead `ws/cron` persistent-wake guidance in `wsagent/runner_instructions.go` (covering composed hosted leads and Pi RPC lead bridge without leaking into workers) and added `cron_guidance_test.go` (plus moved a pre-existing approval test to `lead_approval_test.go` to keep edited non-exempt files below 40,960 bytes). Hard native `schedule` removal/blocking was intentionally left out of scope per `(2079)=a`.
- **Verification:**
  - `go -C agents-plugin-tool test -race ./internal/wsagent` — PASS (`426.066s` at `e037b65e7`)
  - `go -C agents-plugin-tool test -race ./internal/wsagent -run 'TestSafeStop|TestSafeOnlyStop|TestLeadIdle|TestIdle|TestSleepIdle|TestProfile|TestComposeLead|TestCronGuidance|TestPiLead'` — PASS (`13.146s`)
  - `go -C agents-plugin-tool test -race ./internal/wsconfig` — PASS
  - `go -C agents-plugin-tool test -race ./internal/wstestutil -run TestTestwaitRatchet` — PASS (`7.916s`)
  - `go -C agents-plugin-tool test -race ./internal/wsdashboard -run 'TestRailSafeStop|TestConfig|TestSettings|TestCompanionConfig'` — PASS (`10.587s`)
  - `go -C agents-plugin-tool test -race ./internal/mcp -run 'TestDashboardSettingsUICatalog|TestTransferPortabilityInventoryAudit|TestConfig|TestAgentConfig|TestHostedLeadIdleTimeout|TestCron'` — PASS (`21.213s`)
  - `env -u WS_MCP_NAMESPACE GOOS=windows go -C agents-plugin-tool vet ./...` — PASS
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` — PASS
  - `python3 -m unittest discover agents-plugin-wsflow/tests` — 205/206 PASS (only pre-existing unrelated failure in `agents-plugin-tool/internal/wschat/schema.go:165,174`; all changed shipped strings passed)
  - `go -C agents-plugin-tool test -race ./internal/wsi18n` — all new/updated locale keys passed across all 11 locales (only pre-existing unrelated baseline failures on `gear.theme.auto*`, `chip.bulk.*`, `chip.open`)
  - Frontend build/verify skipped: no files under `agents-plugin-tool/frontend/` changed (and `esbuild` is not installed in this worktree).
  - Independent `code-review-lite` (`9d406b05f..e037b65e7`) — clean, zero actionable correctness/test-integrity findings (`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@45c37606/review-paths/af4c9989-01-findings.md`).
- **Decisions / deviations:**
  - `hosted.lead_idle_timeout_seconds` is registered as a core `config_registry.go` setting (like `hosted.plugin_package` and `agent.child_waiting_days`) rather than inside the namespace-scoped adapter manifests (`claude.`, `agy.`, `dashboard.`), matching `TestDashboardSettingsUICatalog` and `TestTransferPortabilityInventoryAudit`.
  - Pre-existing >40 KiB files (`config_registry.go`, `server_config.go`) received only minimal additive key entries without unrelated refactoring; `lead_runner_test.go` was kept under 40,960 bytes by extracting `TestLeadApprovalIsAnsweredOnce` into `lead_approval_test.go`.
