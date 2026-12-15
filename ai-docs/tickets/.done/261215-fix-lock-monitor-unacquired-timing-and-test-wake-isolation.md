---
title: "Lock Monitor 미획득 취소 타이밍·슬롯 #0 합성 및 테스트 wake 격리 누수 수정"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 969378d2b769d14d
sage-review-completeness-reviewed: 969378d2b769d14d
completed: 2026-12-15
---

# Fix Lock Monitor Unacquired Cancellation Timing, #0 Slot Synthesis, and Test Wake Leakage

## Background

Live Lock Monitor traces (`40d7c115`) surfaced two defects that produce misleading overlap timelines and pollute `exec-lock-history.db` during test runs:

1. **Anomaly 1 — Unacquired cancelled attempt timing & `#0` slot synthesis (`40d7c115` false exclusive-overlap appearance):**
   - **Timing corruption across arrival orders:** `agents-plugin-tool/internal/execjob/hosted_launch.go:356` (and `:312` when waiting on permission checks) sets `j.row.StartedAt` to holder-process launch time before spawning `ws-mcp lock`. When cancelled while queued (`SIGTERM`), `ws-mcp lock` (`agents-plugin-tool/cmd/ws-mcp/lock.go:600-605`) calls `wakes.finish("canceled", outcome, code, lockSignal(ctx))` with `OutcomeCancelled` (`"cancelled"`), `EnqueuedAt` from `"waiting"` (`agents-plugin-tool/cmd/ws-mcp/lock_wake.go:146-166`), `StartedAt = 0`, `FinishedAt` (`:171-173`), and `ReleaseTiming: true` (`agents-plugin-tool/internal/wsdashboard/lock_wake_route.go:128-134`). Meanwhile `Hosted` (`agents-plugin-tool/internal/execjob/hosted_lock_outcome.go:100-123` `lockFinish`) forwards `StartedAt = time.UnixMilli(row.StartedAt)` to `Daemon.RecordLockFinished` (`agents-plugin-tool/internal/wsdashboard/lock_history.go:105-119`) with `ReleaseTiming: false`.
   - `merge()` in `agents-plugin-tool/internal/wslockhistory/store.go:402-404` checks `if out.StartedAt == 0 || next.ReleaseTiming && next.StartedAt != 0 { out.StartedAt = next.StartedAt }`. Because `next.StartedAt == 0` on a `canceled` wake, `merge()` retains `Hosted`'s holder-spawn `StartedAt` when `RecordLockFinished` arrives first and overwrites `0` with `Hosted`'s `StartedAt` when the `canceled` wake arrives first. Downstream, this yields `started < enqueued` (e.g., ~8ms earlier), bogus `run=41s` (`DurationMS = max(0, e.FinishedAt-e.StartedAt)` at `agents-plugin-tool/internal/wsdashboard/lock_view.go:494-496`), and suppressed `wait=` (`agents-plugin-tool/frontend/src/lock-trace-dump.ts:376-378` requires `item.enqueued_at && startedTs && startedTs >= item.enqueued_at`).
   - **Write-time `#0` slot synthesis:** `handleLockWake` (`agents-plugin-tool/internal/wsdashboard/lock_wake_route.go:118-127`) sets `SlotIndex = &body.Slot` (`&0` when `body.Slot == 0 && body.Capacity > 1`) whenever `len(body.Slots) == 0 && (body.Slot > 0 || body.Capacity > 1)`, assigning `SlotIndex = &0` to unacquired `canceled` attempts on elastic/multi-slot lanes (such as `Capacity == 6 > 1`).
   - **Projection-time `#0` slot synthesis:** `locksViewWithHistory` (`agents-plugin-tool/internal/wsdashboard/lock_view.go:531-547`) defaults `idx := 0` and unconditionally assigns `h.SlotIndex = &idx` and `h.Slot = fmt.Sprintf("%s#%d", h.Lane, idx)` (plus `h.Slots = lockSlotRange(cap)` when `h.Exclusive && len(h.Slots) == 0` at `:537-539`) for every history row on `cap > 1` lanes when `SlotIndex` and `Slots` are empty, regardless of `Outcome` or whether a slot was ever acquired.

2. **Anomaly 2 — Unit-test wake leakage into live Lock Monitor history (`exec-lock-history.db`):**
   - `newLockedMCPFixture` (`agents-plugin-tool/internal/mcp/server_exec_locked_test.go:125-169`) sets `WS_CACHE_HOME` to `t.TempDir()` (`:136`) without isolating `HOME`, `USERPROFILE`, `XDG_CACHE_HOME`, or `LOCALAPPDATA`. Under `TestExecLockedReadOnlyPayloadPolicy` (`:210-268`), `readOnlyEnvironment` (`agents-plugin-tool/internal/execjob/readonly_policy.go:706-750`) preserves `HOME` (and `USERPROFILE`/`LOCALAPPDATA` on Windows) while stripping `WS_CACHE_HOME`. The spawned `ws-mcp lock` process then resolves `lockRuntime.cacheHome()` (`agents-plugin-tool/cmd/ws-mcp/lock_runtime.go:123-133`) via `r.home()` to `<real HOME>/.cache/ws@...` and `wsdashboard.Dir` (`agents-plugin-tool/internal/wsdashboard/endpoint.go:41,68-84`) to `<real HOME>/.cache/ws@.../dashboard/endpoint.json`, HTTP-POSTing test wakes to any live daemon's `/locks/wake`. Sibling callers of `newLockedMCPFixture` include `TestExecLockedLegacyLaneTolerance` (`server_exec_locked_test.go:403`), `TestExecLockedReasonEndToEndPrecedenceAndLaunchOnlyHint` (`server_exec_locked_test.go:551`), `TestDoExecLockedLargeStdoutKeepsPreview` (`do_budget_capped_readers_test.go:248`), `TestExecProbeHostedWriteLaunch` (`server_exec_probe_test.go:115`), and `server_exec_readonly_confine_test.go:50` (which already calls `isolateFSProviderEnv(t)` at `:43`).
   - Sibling exposure in `agents-plugin-tool/cmd/ws-mcp/*_test.go`:
     - **Subprocess fixtures passing `os.Environ()` without per-fixture cache/home isolation:** `newLockLifecycleFixture` (`exec_locked_lifecycle_test.go:81-140`, passing `os.Environ()` at `:138`), `newExecLockedFixture` (`exec_locked_unix_test.go:32-79`, passing `os.Environ()` at `:77`), and `startNativeLockWithFlags` (`lock_unix_test.go:116-125`, passing `os.Environ()` at `:123`).
     - **In-process `lockMain` callers (`cmd/ws-mcp/lock.go:52-86`):** `lockMain` snapshots `processLockRuntime()` (`os.Environ()`, `os.Getwd()`) at `:53` and populates an explicit `Runtime: &rt` in `runLockCommand` (`:86`). Argument-validation callers exit `2` before `newLockWakes` (`lock_cli_help_test.go:16`, `lock_remote_controller_protocol_test.go:104,110`, `lock_remote_hold_test.go:360,365`, `lock_remote_probe_test.go:55,63`, `lock_remote_sync_excludes_test.go:56`, `lock_timeout_test.go:179`, `lock_wave2a_test.go:29`), whereas execution callers (`lock_remote_controller_unix_test.go:41`, `lock_timeout_test.go:196`) reach `runLockController`/`newLockWakes` using that `processLockRuntime()` snapshot of `os.Environ()`.
     - **Direct `lockControllerOptions` callers with `opts.Runtime == nil`:** `opts.lockRuntime()` (`lock_runtime.go:47-59`) and `newLockWakes` (`lock_wake.go:28-39`) fall back to `processLockRuntime()` (reading `os.Environ()`, even when `opts.Env` is `[]string{}`). Callers without an explicit per-test endpoint override are `runLockControllerCore` in `lock_admitted_test.go:57` (`Env: os.Environ()`), `lock_anchor_test.go:28,83,123` (`Env: []string{}`), `lock_anchor_windows_test.go:44` (`Env: []string{}`), `lock_elastic_test.go:33,70` (`Env: os.Environ()`), `lock_remote_guard_runtime_test.go:201-202` (`Env: os.Environ()`), `lock_timeout_test.go:42,48` (`Env: os.Environ()`), `lock_wave2a_test.go:73,81` (`append(os.Environ(), ...)`), and `lock_lane_fallback_test.go:104` (exits before `newLockWakes` at `Resolved`); `runLockController` in `lock_remote_controller_unix_test.go:55` and `lock_remote_hold_test.go:408` (`Env: append(os.Environ(), ...)`); and `runLockRemoteControllerWith` in `lock_remote_controller_test.go:326,369` (`Env: append(os.Environ(), ...)`). Callers that already invoke `telemetryDaemonEndpoint(t, ...)` (`lock_remote_telemetry_controller_test.go:62-85`, which sets `WS_CACHE_HOME` to a per-test `t.TempDir()` serving a mock `dashboard/endpoint.json` while leaving `opts.Runtime == nil`) are `lock_abandon_test.go:19,47`, `lock_lane_fallback_test.go:28,49,62`, `lock_result_retained_test.go:62,85`, and `lock_remote_telemetry_controller_test.go:93`.
     - **Package `TestMain` fallback (`cmd/ws-mcp/main_test.go:99-125`):** `testHomeOverrides` sets process-wide `HOME` and `WS_CACHE_HOME` under `TestMain`, but sets `USERPROFILE`/`LOCALAPPDATA`/`APPDATA` only on Windows (`:113-118`) and unsets `XDG_*` only when already present (`:119-123`), with no per-fixture isolation if `WS_CACHE_HOME` is stripped or `HOME` is mutated.

## Decisions

Owner decision `(4400)=a` covers the combined fix and compatibility tier.

- **Single T0 bugfix ticket covering both anomalies:**
  - Fix Anomaly 1 and Anomaly 2 together in one T0-compatible change while keeping `wslockhistory` schema `user_version=1` (`agents-plugin-tool/internal/wslockhistory/store.go:128`) and `Entry.SlotIndex *int` (`json:"slot_index,omitempty"`, `store.go:62`) unchanged.
  - **Rejected alternatives (`(4400)`):**
    - Option B (rejected): Split Anomaly 1 and Anomaly 2 into separate tickets, adding coordination overhead for two anomalies co-observed in the same live Lock Monitor trace.
    - Option C (rejected): Introduce a T3 schema/protocol bump (bumping `user_version` or breaking `Entry`/wake wire compatibility) instead of preserving T0 compatibility with `user_version=1` and `omitempty` fields.

- **Anomaly 1 — Preserve `StartedAt == 0`, omit `SlotIndex`, and render `wait=` for unacquired cancellations:**
  - (4410) In `Daemon.RecordLockFinished`, omit the holder clock when `f.Outcome == wslock.OutcomeCancelled`. A Hosted completion alone cannot prove acquisition. Keep the original job row and `execjob.lockFinish` unchanged. In `wslockhistory.merge`, give controller evidence precedence in either order. A cancelled wake with no start or acquired slots must clear a prior holder clock and prevent later Hosted enrichment from refilling it. Preserve a positive controller start and genuine slot data even for `OutcomeCancelled` after acquisition (`cmd/ws-mcp/lock.go:613-618,715-717,753`). Keep partial-release enrichment and `wslock.MergeOutcome` precedence intact.
    - Rejected: Changing the shared Hosted job clock would alter unrelated consumers. Clearing all cancelled rows in the store would erase real acquisition times.
  - Never let `Hosted`'s holder-spawn `StartedAt` populate `Entry.StartedAt` for unacquired cancelled attempts (`OutcomeCancelled` or terminal `canceled` wake with `StartedAt == 0`). Update `wslockhistory.merge()` (`store.go:402-404`, and `RecordLockFinished` / single-record handling where applicable) so `Hosted`'s `StartedAt` is cleared or ignored in **both** arrival orders (`RecordLockFinished` before `canceled` wake, and `canceled` wake before `RecordLockFinished`), resulting in `StartedAt == 0` and `DurationMS == 0`. Preserve `StartedAt > 0` for attempts that actually acquired a slot before stopping or cancelling.
  - Do not synthesize `SlotIndex = &0` in `handleLockWake` (`lock_wake_route.go:116-127`) for unacquired/cancelled attempts: record `SlotIndex` only when a slot was acquired (e.g., `event == "released"` or explicit non-empty `Slots`, never on `waiting`/`canceled` wakes without acquisition).
  - Do not synthesize `<lane>#0` (or `lockSlotRange(cap)` at `lock_view.go:537-539`) in `lock_view.go` (`:531-547`) when a history row never acquired a slot (`OutcomeCancelled` / `StartedAt == 0` with empty `Slots` and `SlotIndex == nil`); leave `h.Slot = h.Lane` and `h.SlotIndex = nil`.
  - (4411) In the history view only, also treat a persisted `OutcomeCancelled` row with `StartedAt == 0`, empty `Slots` and a stored index of zero as unassigned. Project the bare lane, nil index and no slot range even for exclusive rows. Leave the raw record intact. Preserve existing behavior for positive starts, nonempty slot lists and nonzero indices.
    - Rejected: Keeping every non-nil index visible would perpetuate false overlap until old records expire.
  - Update `agents-plugin-tool/frontend/src/lock-trace-dump.ts` (`:374-390`) so `kind === "history"` rows with `enqueued_at` and `finished_at` (`>= enqueued_at`) render `wait=${fmtDuration(item.finished_at - item.enqueued_at)}` when `started_at` is absent/`0`, and suppress bogus `run=` when `!startedTs && (!item.duration_ms || item.duration_ms === 0)` (noting `LockHistoryFields.DurationMS` in `lock_view.go:140` serializes `duration_ms: 0` without `omitempty`).

  - (4414) Keep unassigned cancellations in history for trace dumps, but exclude them from missing-slot synthesis in `frontend/src/lock-pool.ts` (`groupLockView:75-82`). For the projected cancellation with no start, no index, no slots and the bare lane, the lane identifies the queue only. Preserve genuine observations outside a resized layout.
    - Rejected: Adding the bare lane as another row fabricates a slot. Dropping the history item loses the cancellation record.
  - (4415) Exclude that same unassigned history from occupancy in `internal/wsdashboard/assets/dashboard-locks-view.js` (`lkHostGroup`, `lkSlotRows`, `lkExclCovers`). It must draw neither a history bar on a matching lane nor an exclusive span on any current or retired row. Preserve acquired exclusive spans and active work.
    - Rejected: Relying on empty slot lists alone still paints every slot via `lkExclCovers` and uses enqueue time as the start (`:778-781,840-845,1081-1095`).

- **Anomaly 2 — Full cache/home isolation across `internal/mcp` and `cmd/ws-mcp` lock tests:**
  - Isolate `HOME`, `USERPROFILE`, `XDG_CACHE_HOME`, and `LOCALAPPDATA` inside `newLockedMCPFixture` (`agents-plugin-tool/internal/mcp/server_exec_locked_test.go:125-169`, matching `isolateFSProviderEnv` in `internal/mcp/server_fs_test.go:27-40`, while keeping `sharedExecLockedTestBin(t)` and `server_exec_readonly_confine_test.go:48`'s `TMPDIR`/git-init ordering intact) so `TestExecLockedReadOnlyPayloadPolicy` and all sibling callers stay isolated even after `readOnlyEnvironment` strips `WS_CACHE_HOME`.
  - Harden `cmd/ws-mcp/main_test.go` (`TestMain` / `testHomeOverrides`) to default isolated temp directories for `WS_CACHE_HOME`, `HOME`, `USERPROFILE`, `XDG_CACHE_HOME`, and `LOCALAPPDATA` on every OS while preserving `GOCACHE`, `GOMODCACHE`, `PATH`, and explicit per-test overrides, and add explicit per-fixture isolation in `newLockLifecycleFixture`, `newExecLockedFixture`, `startNativeLockWithFlags`, and the in-process `runLockControllerCore`/`runLockController`/`lockMain` test suites.

  - (4412) Give each `cmd/ws-mcp` fixture an isolated home and cache. Pass explicit environments to hosted launches and native subprocesses, applying intentional test overrides last. For direct controllers, isolate discovery through `lockControllerOptions.Runtime` while preserving the child `Env` contract, including intentionally empty blocks. Preserve fixture executable, working directory, fake SSH variables and intentional telemetry endpoints. Never mutate process state in parallel tests.
    - Rejected: A blanket `t.Setenv` helper cannot safely serve parallel callers. Setting only child `Env` leaves controller discovery ambient (`cmd/ws-mcp/lock_runtime.go:47-68`).
  - (4413) Keep real `lockMain` coverage. In serial execution tests, apply scoped `t.Setenv` before the process snapshot (`lock.go:52-86`). Validation-only exits before wake creation are covered by TestMain. Existing `telemetryDaemonEndpoint` fixtures already provide a per-test cache. Preserve their mock endpoint and isolate fallback home paths too.
    - Rejected: Substituting `runLockCommand` would bypass CLI environment capture. Overriding the mock cache would disconnect intentional telemetry assertions.

- **Compatibility tier:** **T0 (transparent).** Both versions read the same entry JSON and separate `release_timing` flag (`internal/wslockhistory/store.go:175-205`) and upsert those fields by attempt ID (`:519-531`). Zero start and absent slot index already decode. Reopening preserves the stored values without conversion. An old writer can still reproduce the original bug on a new merge. Schema `user_version=1` (`wslockhistory/store.go:128`), `Entry.SlotIndex *int` (`omitempty`), `LockWakeBody`, and `/api/locks` JSON payloads stay backward- and forward-compatible with no store migration or old-binary refusal.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Obey `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`): all new or modified Go and JS/TS tests must use `internal/wstestutil` / `internal/wstestutil/js/` wait primitives with zero new unbaselined raw timers or sleeps (`TestTestwaitRatchet`, `TestJSTestwaitRatchet`, and `TestWindowsTestStaticGuards` must pass), and preserve `go.mod` `go 1.23.0` compatibility.

## Prior Decisions

- 1ad02635fc (2026-12-15, commit): "Resolves Sweep 10 Critical suite finding S-1 (and identical Sweep 11 S11-C1 / Sweep 13 S13-F1) where ee88807e's unit test scrubbed live TestMain isolation env vars and leaked host ~/.ws/config.json" — bearing: constrains
- 24f95ff053 (2026-12-15, commit): "Owner standing decision (3788)=a (auto-merge on develop) and (4021)=a (exec.locked reason + SQLite lock-history persistence)." — bearing: supports
- 7693a143c7 (2026-12-12, commit): "Keep default OS lookup represented by a nil lookup seam so production PATH scanning and Darwin fallback remain active, while custom lookup stubs stay host-independent." — bearing: constrains
- 261209-feat-locks-remote-declared-lanes-and-lane-visual-separation (2026-12-11, Result): "Non-exclusive history whose recorded index (`SlotIndex`, else `Slots[0]`) is `>= visibleSlots` keeps that index and lands on a sparse `<lane>#<idx>` row placed after the lane's active rows" — bearing: constrains
- 7fd88c68ca (2026-12-10, commit): "Keep the version-1 SQLite schema, JSON and merge contract; only retention grows to seven days/10000 entries." — bearing: constrains
- 67f917917d (2026-12-08, commit): "Discard invalid history slot pointers rather than fabricating a valid assignment; tests cover merging, copies, old rows, and malformed indices." — bearing: supports
- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-08, Result): "Test isolation: `WS_CONFIG_HOME` does not isolate lifecycle wake discovery. `cmd/ws-mcp/lock_wake.go` finds the daemon through `wsdashboard.Dir("")`, which follows `WS_CACHE_HOME`." — bearing: supports
- da4a6219d3 (2026-12-07, commit): "Use wslock.MergeOutcome and fill missing metadata; release payload clocks override hosted launch clocks, including later enrichment from an older partial wake. The attempt UUID is the sole upsert key." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslockhistory/store.go, store_test.go, internal/wsdashboard/lock_history.go, lock_wake_route.go, lock_wake_route_test.go, lock_view.go, lock_view_test.go, internal/wsdashboard/assets/dashboard-locks-view.js, locks_timeline_browser_test.go, testdata/locks-declared-lanes.browser.cjs, frontend/src/lock-pool.ts, lock-pool.test.ts, frontend/src/lock-trace-dump.ts, frontend/src/lock-trace-dump.test.ts, internal/mcp/server_exec_locked_test.go, cmd/ws-mcp/main_test.go, exec_locked_lifecycle_test.go, exec_locked_unix_test.go, lock_unix_test.go, and cmd/ws-mcp controller test suites |
| scope.surface | cross-module | wslockhistory.Entry merge and record across execjob and wsdashboard, /api/locks history projection, pool grouping, timeline rendering, lock-trace-dump.ts formatting, and internal/mcp plus cmd/ws-mcp test fixtures |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-tool/internal/wslockhistory/store_test.go, internal/wsdashboard/lock_wake_route_test.go, lock_view_test.go, locks_timeline_browser_test.go, testdata/locks-declared-lanes.browser.cjs, frontend/src/lock-pool.test.ts, frontend/src/lock-trace-dump.test.ts, internal/mcp/server_exec_locked_test.go, cmd/ws-mcp/*_test.go |
| complexity.reuse_points | confirmed | wslockhistory.merge and Store.Record in store.go, handleLockWake in lock_wake_route.go, locksViewWithHistory in lock_view.go, groupLockView in lock-pool.ts, lkHostGroup and lkSlotRows in dashboard-locks-view.js, buildLockTraceDump in lock-trace-dump.ts, isolateFSProviderEnv in server_fs_test.go, testHomeOverrides in cmd/ws-mcp/main_test.go, telemetryDaemonEndpoint in lock_remote_telemetry_controller_test.go |
| complexity.side_effect_risk | moderate | alters history merge timing and slot assignment for cancelled attempts across arrival orders and updates TestMain plus per-fixture environment isolation in cmd/ws-mcp and internal/mcp |
| risk.correctness | moderate | must distinguish unacquired OutcomeCancelled with StartedAt 0 from acquired-then-cancelled attempts with StartedAt > 0 across both arrival orders and preserve go build caches during HOME isolation |
| risk.fit | low | localized fixes in existing merge, wake route, projection, grouping, timeline, trace-dump, and test-fixture isolation helpers preserving T0 schema and API shapes |
| risk.test | moderate | requires deterministic arrival-order, projection, timeline occupancy, trace-dump, and sentinel-HOME wake-isolation tests across Go and TS suites under unified wait ratchets |
| risk.security_or_contract | low | T0 transparent fix with no schema migration, wire break, or production access-control surface changes |

## Phases

### Phase 1: Fix Unacquired Cancellation Timing, #0 Slot Synthesis, and Lock Test Wake Isolation

1. **Anomaly 1 fixes (`wslockhistory`, `wsdashboard`, `frontend/src/lock-trace-dump.ts`):**
   - Apply (4410) in the dashboard sink and history merge. Ensure unacquired cancelled attempts (`OutcomeCancelled` / `canceled` wake with `StartedAt == 0`) do not inherit `Hosted`'s holder-spawn `StartedAt` in `wslockhistory.merge()` (both `RecordLockFinished`-first and `canceled`-wake-first arrival orders) or `RecordLockFinished`, yielding `StartedAt == 0` and `DurationMS == 0` while preserving `StartedAt > 0` for acquired attempts.
   - Remove write-time `SlotIndex = &0` synthesis in `agents-plugin-tool/internal/wsdashboard/lock_wake_route.go` for unacquired/cancelled wakes, and remove projection-time `<lane>#0` / `lockSlotRange(cap)` synthesis in `agents-plugin-tool/internal/wsdashboard/lock_view.go` for unacquired history entries (`OutcomeCancelled` / `StartedAt == 0` with empty `Slots` and `SlotIndex == nil`). Apply (4411) before slot assignment to hide synthetic zero on previously persisted cancellations without mutating the store.
   - Update `agents-plugin-tool/frontend/src/lock-trace-dump.ts` so unacquired `history` rows render `wait=` from `finished_at - enqueued_at` when `started_at` is `0`/absent and omit bogus `run=` when `!startedTs && (!item.duration_ms || item.duration_ms === 0)`.
   - Apply (4414) and (4415) in pool grouping and the timeline renderer. Prevent synthetic rows, history bars and exclusive spans for unassigned cancellations while keeping these items available for trace export.
2. **Anomaly 2 test-isolation fixes (`internal/mcp`, `cmd/ws-mcp`):**
   - Isolate `HOME`, `USERPROFILE`, `XDG_CACHE_HOME`, and `LOCALAPPDATA` (matching `isolateFSProviderEnv`) inside `newLockedMCPFixture` (`agents-plugin-tool/internal/mcp/server_exec_locked_test.go`) covering `TestExecLockedReadOnlyPayloadPolicy` and all sibling callers without breaking `go build` cache resolution or `TMPDIR` ordering.
   - Apply (4412) and (4413) to subprocess, direct-controller and ambient CLI fixtures. Default isolated temp `WS_CACHE_HOME`, `HOME`, `USERPROFILE`, `XDG_CACHE_HOME`, and `LOCALAPPDATA` across all platforms in `agents-plugin-tool/cmd/ws-mcp/main_test.go` (`TestMain` / `testHomeOverrides`) while preserving `GOCACHE`, `GOMODCACHE`, `PATH`, and explicit per-test overrides, and add explicit per-fixture isolation in `newLockLifecycleFixture`, `newExecLockedFixture`, `startNativeLockWithFlags`, and the `cmd/ws-mcp` in-process lock controller tests.
3. **Regression tests:**
   - Add deterministic tests in `internal/wslockhistory`, `internal/wsdashboard`, and `frontend/src/lock-trace-dump.test.ts` verifying both arrival orders of `RecordLockFinished` vs `canceled` wake yield `StartedAt == 0`, `SlotIndex == nil`, no `<lane>#0` in `locksView`, `DurationMS == 0`, and accurate `wait=` without spurious `run=`.
   - Test a Hosted-only cancellation, a wake-only cancellation and both orders with a reopen between writes. Include a non-cancelled holder result followed by a cancelled wake, the reverse order, a real acquired slot zero with positive controller start and cancelled outcome, an exclusive waiter and a partial release followed by full controller timing.
   - Project legacy cancelled rows with a stored index of zero, with and without exclusivity. Assert the lane remains bare and the stored index remains zero on reopen. Include controls for positive starts, explicit slots and nonzero indices.
   - Extend `frontend/src/lock-pool.test.ts` and `TestLocksDeclaredLanesBrowser` (`internal/wsdashboard/locks_timeline_browser_test.go`, `testdata/locks-declared-lanes.browser.cjs`). Reproduce a cancelled wait on a multi-slot lane, including an exclusive wait with a legacy zero index, and on a single-slot lane. Check history retention, unchanged row keys, and no matching history bar or exclusive span even after expanding retired rows. Keep the genuine out-of-range bars and acquired exclusive spans asserted at `:198,207`.
   - Add deterministic isolation tests proving `TestExecLockedReadOnlyPayloadPolicy` and `cmd/ws-mcp` lock tests never POST wakes to a sentinel `HOME` daemon endpoint (including when `WS_CACHE_HOME` is stripped by `readOnlyEnvironment`).
4. **Verification:**
   - From `agents-plugin-tool/`, run `gofmt -l` on all modified Go files, `go vet ./...`, and `GOOS=windows go vet ./...`.
   - Run `go test -count=1 -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil`.
   - Run `go test -count=1 ./internal/wslockhistory/... ./internal/wsdashboard/... ./internal/execjob/...`.
   - Run `go test -count=1 -run 'TestExecLocked|TestDoExecLocked|TestExecProbe|TestExecReadOnlyConfine' ./internal/mcp` and `go test -count=1 ./cmd/ws-mcp` (plus targeted `-race` on new/modified tests).
   - Run `node frontend/build.mjs --install && npm run --prefix frontend verify` and `python3 scripts/generate-package-assets.py --check`.
   - After the frontend build, run `go test -tags browser -count=1 -v -run '^TestLocksDeclaredLanesBrowser$' ./internal/wsdashboard` with `WS_PLAYWRIGHT_MODULE` set to the installed Playwright module and `WS_REQUIRE_FRONTEND_BUILD=1`. Verify the test runs without a skip.

### Result (f399025a6d) - 2026-12-15

Controller timing now wins over the Hosted spawn clock in either write order,
including after SQLite reopen. A cancelled waiter or queued disconnect retains
its outcome and wait without acquiring a start, duration or slot. Legacy zero
indices are hidden only in the cancellation view. Partial releases keep their
recorded slot at capacity one, and genuine starts and explicit slots still win.
The trace and open inspector show completed waits when timestamps are valid. Grouping and timeline rows
omit unassigned work while retaining its history for export.

Serial, hosted, native, remote and read-only test fixtures isolate home and
cache discovery. Remote attempts capture runtime overrides immediately before
launch and preserve explicit runtime and child environments. Sentinel endpoint
checks run after worker shutdown. No production discovery change was needed.

T0 remains unchanged. Both versions read entry JSON and the release flag in
`internal/wslockhistory/store.go:171–205` and upsert by attempt ID
(`:523–552` at the result commit). Zero start and nil index survive reopen.
The old writer can still reproduce the original bug during a later merge.
No schema, wire or migration changes were required.

Verification ran from `agents-plugin-tool/` on macOS.

- `git diff --check` and `gofmt -l` on changed Go files were clean.
  `go vet ./...`, `GOOS=windows go vet ./...`, `TestTestwaitRatchet`,
  `TestWindowsTestStaticGuards`, `TestJSTestwaitRatchet` and
  `python3 scripts/generate-package-assets.py --check` passed.
- `node frontend/build.mjs --install && npm run --prefix frontend verify`
  passed with 3,974 passes and three unrelated browser skips (mounted alerts,
  delayed SSE and Remote Chat palette). One pre-existing 1.1 MB size warning
  for `remote-chat.mjs`. No lock bundle warnings.
- `go test -tags browser -count=1 -v -run '^TestLocksDeclaredLanesBrowser$' ./internal/wsdashboard`
  passed without skips in Chromium, dark and light, with the installed
  Playwright module and required frontend build. Inspected screenshots of
  the timeline and selected history with 0:02:05 cancelled and 0:01:05 failed
  waits. No run fields or fabricated slot appeared.
- `go test -count=1 -run 'TestExecLocked|TestDoExecLocked|TestExecProbe|TestExecReadOnlyConfine' ./internal/mcp`
  passed. The bootstrap, layered sync excludes, telemetry, deadline and
  sentinel checks passed. Windows and Linux guard runtime cases were excluded
  on macOS. Windows vet covered the guarded code statically.
- `go test -count=1 ./internal/wslockhistory/... ./internal/wsdashboard/... ./internal/execjob/...`
  passed history and execjob. The dashboard package reached the 10-minute
  deadline during TestDevRecoveryReturnTo. TestDevLiveRemintErrors had a
  deadline-clamped 100 ms wait and passed in isolation.
  The dedicated `go test -v -count=1 -timeout 60m ./internal/wsdashboard/...`
  finished in 1546.571s with 7,456 passes including all 109 Lock/ExecHUDLock
  parents, 29 platform or opt-in skips and one failure. The unrelated
  `TestInsightsWatermarkRestartEmptyModifiedAndNoop` flaked before the lock
  tests at `insights_watermark_test.go:82` on a process-wide file I/O counter.
  Its ring, registration and commit checks had passed. All ten isolated
  `go test -v -count=10 -run '^TestInsightsWatermarkRestartEmptyModifiedAndNoop$' ./internal/wsdashboard`
  iterations passed with zero file-open and read deltas. The lead accepted
  this evidence and stopped further full reruns. No Insights code changed.
- The default CLI package deadline also clamped the last fixture waits.
  `go test -v -count=1 -timeout 60m ./cmd/ws-mcp` passed in 883.792s
  with 1,538 passes and 13 platform, dependency or opt-in skips. Every
  remote test that failed near the original deadline passed.
- Targeted `go test -race -v -count=1` passed 109 tests and subtests across
  wslockhistory, wsdashboard and mcp (timing, projection and read-only payload
  policy) and 61 in cmd/ws-mcp (155.114s, including bootstrap, sync excludes,
  native, hosted, deadline, telemetry and sentinel fixtures). Zero skips and
  zero warnings. Go, static and asset checks emitted zero warnings.

The initial worker lite and performance reviews (`c7548736`, `986245c1`)
and lead performance review (`d94a81b2`) were clean. Lead lite `3ca6879b`
found four Important issues. The repair range `fec647c180..f399025a6d`
addressed late runtime overrides, queued failures, selected wait details
and remaining worker discovery. Lead delta lite `d94abd64` verified all four
resolved. Delta performance `baa36c84` was clean. Both reported zero Critical,
Important or Minor findings.
