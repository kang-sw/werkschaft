---
title: "track/0.56 풀 스위트 베이스 부채(wsdashboard 18·wsagent 2) 및 wslock/ws-mcp 좀비 회수 수선"
parent: 261217-epic-consolidate-adapter-shards-into-core-holder
blocked-by:
  - 261219-bug-core-holder-windows-runtime-and-test-parity
  - 261217-feat-three-process-guards-and-standalone-shard-cleanup
related:
  261219-bug-core-holder-windows-runtime-and-test-parity: prior track/0.56 stabilization ticket whose base-debt inventory motivated Owner (6109)=a
  261217-feat-three-process-guards-and-standalone-shard-cleanup: live three-process guard verification impacted by <defunct> direct children
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0ecd42dbef225043
sage-review-completeness-reviewed: 0ecd42dbef225043
completed: 2026-12-19
---

# Resolve track/0.56 Base Full-Suite Failures and Unix Zombie-Reaping Leaks

## Background

Go paths abbreviated below are relative to `agents-plugin-tool/`; verification commands run from that module root.

At the lead-reported diagnostic baseline `track/0.56` `9ad4c763d72361452f0a071a349dd1718febfcc4`, all three implementation children of `261217-epic-consolidate-adapter-shards-into-core-holder` plus the budget prerequisite (parent epic `## Child Tickets`) and native Windows 11 Core Holder parity (`261219-bug-core-holder-windows-runtime-and-test-parity`) have landed. Before closing epic `261217` and promoting `track/0.56` to `develop` (T3 `0.55 -> 0.56` minor boundary), Owner ruling `(6109)=a` requires resolving the three pre-existing base full-suite debt clusters below. Reproduction at `9ad4c763d723` and equivalence to `e70b086c91` are lead-reported; the Windows parity ticket Result independently records the earlier base comparison and its limits:

1. **`internal/wsdashboard` (18 leaf failures + 1 parent across 3,802 top-level tests):**
   - **17 first-crossing preflight failures** (`holder cutover preflight: records: holder association <ID> has no authoritative agent record` at `internal/wsdashboard/holder_cutover_records.go#L145-L146`):
     - 13 in `internal/wsdashboard/bootstrap_prompt_test.go` (`leadsession`, seeded at `#L241-L244` with `Hosted: true`, unset `HostStopped`/`EndedAt`, and no `wsmeta` agent record).
     - 3 using `closedLifecycleFixture` (`internal/wsdashboard/session_lifecycle_test.go#L151-L194`): `TestCompanionLiveClosedMetadataOmitted` (`companion_live_context_test.go#L380`), `TestRailClosedMetadataLeavesActiveListAndMailboxTags` (`rail_test.go#L1846`), and `TestSessionHireClosedMetadataRosterAndRequester` (`session_hire_test.go#L909`), which intentionally seed stale disk registrations with `HostPID: 123` and in-memory stub records (no `wsmeta` disk record) to test in-memory closed-session projection (`closedfalsefalsefalse`).
     - 1 in `internal/wsdashboard/whiteboard_only_route_test.go#L79-L103` (`TestWhiteboardOnlyRouteAndSSEPropagation`, seeding `leadwb`/`childwb`/`closedwb` with `Hosted: true`, unset `HostStopped`/`EndedAt`, and in-memory stub meta only).
     - All 17 start a test daemon via `startIndexedDaemonWithPricing` (`internal/wsdashboard/index_test.go#L485`, `Version: "1.0.0"`) in a fresh `TempDir` with no `daemon-minor-floor`, triggering first-crossing (`>= 0.56`) cutover preflight (`holder_cutover_start.go#L50-L58`, `daemon_start.go#L115-L127`). The lead-reported released `v0.55.12` graceful-close baseline (not independently tag/runtime-verified during fact population) writes `{Hosted: true, EndedAt: <valid>, HostStopped: true, HostPID: 0, SharedHolderID: ""}` with an agent record and reportedly passes preflight; these 17 failures are stale pre-cutover test fixtures, not a production preflight bug.
   - **1 synthetic minor-floor retry failure:** `TestRunningExecutableFailureDoesNotPublishEndpoint` (`internal/wsdashboard/running_executable_test.go#L92-L110`) starts first with `Version: "0.50.7"` (failing at `recordRunningExecutable` after pre-publish minor-floor write `0.50` at `daemon_start.go#L128-L135`), then retries at `#L105` with empty `Version: ""`, which `checkMinorFloorForIntent` (`minor_floor.go#L165-L168`) rejects (`cannot verify candidate version "" against minor floor 0.50`). Live callers enforce `ValidateCommandVersion` (`holder_cutover_start.go#L61-L70`) and cannot pass an empty version.
2. **`internal/wsagent` (2 deterministic failures):**
   - **`TestLeadRowTakenWhileNoDaemonRan` (`internal/wsagent/lead_handoff_test.go#L178-L223`, failing at `#L220-L221` with `HolderID: "h1"`, want `""`):** Deterministic production startup-ordering bug. `startConvWith` (`runner_startup.go#L395-L402`, `runner_conversation.go#L467-L562`) detects the foreign terminal row, spawns `go c.loop()`, and blocks startup in `c.do(empty)` while `settle() -> release()` (`runner_conv.go#L928`, `#L1148-L1149`; `runner_conv_state.go#L553-L595`) calls `retireHolder()` BEFORE `runner_startup.go#L454` launches the holder scan goroutine (`markScanned`). Because `scanDone()` (`runner_startup.go#L1021-L1028`) is structurally `false`, `retireHolder` (`runner_lead_start.go#L577-L578`) returns `ErrUnknownHolderIncomplete` before clearing `HolderID`; `release()` only logs the error, persists `HandedOffAt`, marks `closed = true`, and exits the loop without retrying. Contrast: the loop's hidden-branch (`runner_conv.go#L896-L901`) already gates `retireHolder` on `scanDone()`.
   - **`TestCommonCodeHasNoHarnessNameBranch` (`internal/wsagent/harness_name_scan_test.go#L654`):** Scattered `BackendPi` comparisons in common code violate the `(1881)` harness-name guard across 4 files: `runner_closed_cache.go` (1 site, `#L178`), `runner_core_expiry.go` (2 sites, `#L138`, `#L429`), `runner_park.go` (8 sites, `#L258`, `#L271`, `#L291`, `#L351`, `#L618`, `#L672`, `#L681`, `#L689`), and `runner_startup.go` (3 sites `#L265`, `#L738`, `#L1015` vs allowlisted 2 at `harness_name_scan_test.go#L145`, plus 1 site missing a `"Retained name check"` comment).
3. **`internal/wslock` and `cmd/ws-mcp` (14 `<defunct>` direct children breaking full-suite three-process guards, plus secondary zombie-reaping leaks):**
   - **Source-verified missing reaping; candidate attribution for the 14 observed `<defunct>` children:** `internal/wslock/domain_darwin.go#L162-L214` (`startDomainWithOptions`, `cmd.Start()` at `#L174`) and its Linux mirror `internal/wslock/domain_linux.go#L278-L321` (`cmd.Start()` at `#L292`) do not store `*exec.Cmd` or call `cmd.Wait()` (nor do their pre-return error paths `#L180`, `#L186`, `#L192` / `#L298`, `#L303-L304`), and `internal/wslock/domain.go#L31-L37` leaves reaping ownership undocumented. While `StartAnchor` (`anchor_unix.go#L86-L103`) reaps via its own goroutine, direct callers such as `lockRemoteWorkerWithClock` (`cmd/ws-mcp/lock_remote_worker.go`) never call `Wait()`. The lead enumerated 10 in-process `lockRemoteWorkerWithClock` tests with 14 candidate invocations (`TestLockRemoteHoldWorkerDeadline`, `TestLockRemoteSyncGuardSilentWorker` x3, `TestLockRemoteSyncGuardPayloadBudget`, `TestLockRemoteTelemetryCommandFrames`, `TestRemoteTelemetryCollectorHeldSlots`, `TestRemoteTelemetryCollectorWindowsSlots`, `TestRemoteTelemetryCollectorDeltas`, `TestRemoteTelemetryCollectorOwnAttemptOnly` x2, `TestLockRemoteWorkerTelemetryLifecycle` x2, `TestLockRemoteWorkerTelemetryOldController`). The retained `/tmp/ws-windows-parity-cmd-race.jsonl` independently contains 14 unique `<defunct>` direct-child PIDs (parent PID 75282), but does not map those PIDs to these launches or establish their `ZN` state. The Windows parity ticket Result explicitly leaves their creator unproved. Because `internal/wsproctree/proctree.go` and `internal/wsproctree/snapshot_darwin.go` snapshot descendants via `ps`, those 14 zombies appear in the failure diagnostics of `TestThreeProcessLiveGuard` (`three_process_guard_test.go#L1482`) and `TestThreeProcessStandaloneSelectionRejected` (`three_process_guard_test.go#L1718`).
   - **Source-verified additional reaping/cleanup gaps in `cmd/ws-mcp` (runtime leak occurrence remains unverified):**
     - `cmd/ws-mcp/lock_remote_prune_worker.go#L42-L45` (`startRemotePrune`) calls `cmd.Start()` followed by `cmd.Process.Release()`, providing no waiter for a direct Unix child after exit while the parent lives (`#L36-L45`). The in-process guard fixture at `lock_remote_guard_runtime_test.go#L1,#L52` is Linux/Windows build-tagged; it is not macOS execution evidence.
     - Source-verified cleanup sites (successful waits must remain single-owner): `cmd/ws-mcp/daemon_cutover_test.go#L134-L141` kills and closes pipes without a wait; `cmd/ws-mcp/daemon_start_serve_test.go#L90,#L169,#L1023-L1027,#L1105-L1109` registers Kill-only cleanup, although successful paths can call `waitExit` (`#L97`) or `waitDaemonCmdExit` (`#L1121`; waiter at `#L528-L535`). `cmd/ws-mcp/dashboard_heavy_test.go` has six `Start()` sites (`#L36,#L95,#L171,#L238,#L373,#L443`) without immediate cleanup joins, but normal paths already call `waitExit` at `#L58,#L143,#L204,#L285,#L479`, and the `#L373` child is synchronously waited at `#L379` before fallible assertions. These are early-return hygiene candidates, not six proven successful-path zombie leaks. `cmd/ws-mcp/lock_remote_worker_test.go#L178-L228` and `cmd/ws-mcp/lock_remote_telemetry_cmd_test.go#L128-L147` start their waiters and register cleanup only after fallible `c.Start`. `cmd/ws-mcp/lock_remote_worker_stdio_unix_test.go#L221-L247` already starts a waiter, joins it on failure, and joins it on success at `#L325`; its conditional cleanup alone does not prove an un-waited-child leak.
     - `cmd/ws-mcp/main_test.go#L33-L102` has no Unix post-`m.Run()` zombie-leak guard.

Retained-log verification (2026-12-19): `/tmp/ws-windows-parity-dashboard-race.jsonl` contains 3,759 top-level passes, 18 failures, and 25 skips (3,802 outcomes), with 17 distinct tests reporting missing authoritative holder-association records. `/tmp/ws-windows-parity-dashboard-base.jsonl` repeats those 18 targeted failures; `/tmp/ws-windows-parity-agent-base.jsonl` records the two named deterministic failures (plus two passes). `/tmp/ws-windows-parity-cmd-base.jsonl` has six passes and no failures in its narrow selection, so it does not prove broad command-suite failure reproduction on base. The broad race logs report 1,842.304s for dashboard and 1,588.249s for cmd/ws-mcp. These retained results corroborate the Windows parity ticket `### Result (39013da575aa) - 2026-12-19`, especially `#### Verification limits and remaining base debt`; they are historical evidence, not a fresh candidate run or proof of the lead-reported 9ad4c763d723 diagnostic run.

## Decisions

- **Compatibility tier: T0 transparent within `track/0.56`.** This ticket introduces no MCP tool/argument, `/mcp` hello, shared-store schema, tracker-event, or manifest changes. It preserves the Owner-approved `(5792)=a` T3 `0.55 -> 0.56` cutover boundary and fail-closed `holder_cutover_records.go` preflight intact.
- **Owner sequencing (`(6109)=a`, 2026-12-19):** Resolve these three `track/0.56` base full-suite debt clusters on `track/0.56` (keeping `track/0.56` isolated from `develop` `0.55.13-dev`) before closing epic `261217` and promoting `track/0.56 -> develop`. Under `pref.low-risk-autonomy-ci-soak-and-sweeps`, the internal stabilization choices below are settled technical decisions:
- **`internal/wsdashboard` (fixture-only fixes; no production preflight weakening):**
  - Update the 17 failing pre-cutover fixtures (`bootstrap_prompt_test.go`, `session_lifecycle_test.go` `closedLifecycleFixture`, `whiteboard_only_route_test.go`) cleanly according to each fixture's intent (e.g., pre-seeding `daemon-minor-floor` `"0.56"` for post-cutover dashboard projection/prompt/whiteboard route tests, or seeding matching stopped `wsmeta` records where fixture intent exercises disk records).
  - Update `running_executable_test.go#L105` to pass explicit `Version: "0.50.7"` on retry instead of empty `""`.
  - Rejected: weakening `holder_cutover_records.go` fail-closed preflight checks or weakening `checkMinorFloorForIntent` to accept empty candidate versions when a floor exists.
- **`internal/wsagent` (production startup-release fix + single persisted-boundary helper):**
  - Fix `release()` / `settle()` in `runner_conv_state.go` / `runner_conv.go` so that when `retireHolder()` refuses with `ErrUnknownHolderIncomplete` (or while `!scanDone()`), `release()` defers finalizing `HandedOffAt` / closing the conversation loop and retries once `r.scanned` closes (mirroring the loop's hidden-branch at `runner_conv.go#L896-L901`), ensuring `HolderID` is cleared before handoff finalization completes. Add a deterministic `gateScan()` regression test in `lead_handoff_test.go`.
  - Collapse all scattered `BackendPi` checks across `runner_park.go`, `runner_core_expiry.go`, `runner_closed_cache.go`, and `runner_startup.go` behind one persisted-boundary helper (with the required `"Retained name check"` boundary comment) and update the single matching allowlist entry in `harness_name_scan_test.go`.
  - Rejected: weakening `lead_handoff_test.go#L220`, bypassing `ErrUnknownHolderIncomplete`, or adding 12+ new allowlist rows in `harness_name_scan_test.go` for scattered checks.
- **`internal/wslock` and `cmd/ws-mcp` (single-owner Unix `cmd.Wait()` + zombie hygiene):**
  - Internalize single-owner `cmd.Wait()` reaping inside `startDomainWithOptions` on Unix (`domain_darwin.go` and `domain_linux.go`) and document the ownership contract in `domain.go`:
    1. Launch one waiter goroutine (`waitErr = cmd.Wait(); close(waitDone)`) AFTER identity capture (`registerDarwinExitWatch` + `queryDarwinProc` on Darwin; `PidfdOpen` on Linux) so immediate-exit `SZOMB` capture is not raced.
    2. On Darwin `Probe()`, OR `waitDone` closed with the existing kqueue poll under `d.mu` using a single idempotent `markDead` latch closing `kq` once (immune to any kqueue-vs-reap delivery ordering); keep `openDomain` peer domains (no `cmd`/waiter) using kqueue as today.
    3. On pre-waiter error paths (`domain_darwin.go#L180,#L186,#L192`; `domain_linux.go#L298,#L303-L304`), pair `Kill` with synchronous `cmd.Wait()`.
    4. In `Close()`, join the descendant watcher as today and drain `waitDone` non-blockingly only if already dead (never block `Close()` on a live supervisor; the waiter goroutine reaps when the supervisor exits).
    5. Migrate `anchor_unix.go#L94-L96` to consume the domain's internal waiter via an unexported package-internal accessor (zero double-`Wait`). Audit all Unix `StartDomain` / `StartDomainWithOptions` / `startDomain` callers and wrapper users, including the fixture inventory in Phase 1; switch `platform_unix_test.go`'s intentional-zombie test to an un-owned/peer `openDomain` fixture. External-package fixtures use existing public lifecycle contracts and preserve pipe/read joins; do not expose the package-internal waiter accessor. Preserve caller-owned waits for ordinary `cmd.Start` children and Windows-owned domains.
  - Keep `domain_windows.go` runtime behavior unchanged in this ticket (document Windows caller-must-Wait ownership in `domain.go`; defer Windows success-path handle ownership to a separate native-Windows-verified follow-up if needed).
  - Replace `cmd.Process.Release()` at `cmd/ws-mcp/lock_remote_prune_worker.go#L45` with `go func() { _ = cmd.Wait() }()` so detached hourly prune children are reaped without accumulating zombies.
  - Fix the enumerated Kill-only / conditional un-waited test cleanups in `cmd/ws-mcp` (`daemon_cutover_test.go`, `daemon_start_serve_test.go`, `dashboard_heavy_test.go`, `lock_remote_worker_test.go`, `lock_remote_telemetry_cmd_test.go`, `lock_remote_worker_stdio_unix_test.go`).
  - Add a Unix build-tagged post-`m.Run()` direct-child zombie check in `cmd/ws-mcp/main_test.go` (`syscall.Wait4(-1, &ws, syscall.WNOHANG, nil)` drain failing non-zero with PID diagnostics if any leaked direct child is reaped; fixture subprocesses `os.Exit` before `TestMain` or inside fixture helpers so they are unaffected). Finish all expected test-owned waiter and pipe/read joins before this audit so `Wait4` cannot steal a legitimate child from its `cmd.Wait()` owner.
  - Rejected: filtering `<defunct>` out of `wsproctree` or `three_process_guard_test.go` to hide unreaped zombies; rejected leaving `startDomainWithOptions` caller-reaped and patching only `lockRemoteWorkerWithClock` (which would leave the undocumented contract and Darwin kqueue-vs-reap race intact).

- **Auto-confirmed (6124) [technical] — complete Unix waiter migration inventory:** Audit every owned-domain caller and helper user over limiting migration to the three originally named wslock test files — the settled zero-double-`Wait` contract also covers lock/snapshot, nice, payload/supervisor, wslockview, and dashboard fixtures. Preserve ordinary-child and Windows caller-owned waits, existing external-package lifecycle APIs, and expected waiter/pipe joins before the post-suite `Wait4` audit. This implements the design reviewer's autonomous inventory issue. Rejected: migrating only the initial three test files and leaving duplicate wait owners elsewhere.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Implementation conventions manuals (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- Unified test wait criteria (`ai-docs/manuals/testing.md`): zero new unbaselined wait sites; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- Windows cross-compilation parity: `GOOS=windows go build ./...` and `GOOS=windows go test -c ./internal/wslock ./internal/wsagent ./internal/wsdashboard ./cmd/ws-mcp` must succeed cleanly.
- Multiplexer guardrail: never enable `codex.app_server_multiplexer` or `agy.acp_multiplexer` (both remain `false`).
- Preserve all production security/cutover/guard invariants (`holder_cutover_records.go`, `checkMinorFloorForIntent`, `retireHolder` incomplete-census refusal, `lead_handoff_test.go#L220`, `three_process_guard_test.go`, `self_spawn_guard_test.go`).
- Full `internal/wsdashboard` runs exceed Go's default 10m timeout (~13m non-race, longer under `-race`); always pass an explicit `-timeout` (e.g., `-timeout 20m`) when running full-package `wsdashboard` tests, and run full-package suites via `ws/exec.locked` without a `lane` parameter.
- Keep `track/0.56` isolated from `develop` until this ticket lands on `track/0.56`.

## Prior Decisions

- 261219-bug-core-holder-windows-runtime-and-test-parity (2026-12-19, Result): "The following track/0.56 full-suite debt remains outside this eight-failure ticket:" — bearing: supports
- 261217-feat-adapter-shard-routing-core-holder-cutover (2026-12-19, commit): "Under dashboard.lock, durable floor write and verification (daemon_start.go:117-124) precede BindSessions, wsmeta.Open, startAgents, and writeEndpoint" — bearing: constrains
- 60abf8de5a (2026-12-18, commit): "Constraints: no global test-cycle registration hook; concrete holder association evidence only; fail-closed read-only preflight; preserve historical completed fixtures; no untrusted text in errors" — bearing: constrains
- 261217-chore-sync-develop-into-track-056 (2026-12-18, commit): "Preserved 0.56.0 T3 manifests, deleted legacy file store/entrypoints, nullable v1 board_sidecar, SQLite agenda publication/rollback, both disabled multiplexers" — bearing: constrains
- 261217-bug-compaction-boundary-unanswered-steer-carryover (2026-12-17, commit): "Rebind the accepted snapshot during the existing queued, running, retired and completed checkpoints." — bearing: constrains
- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-15, commit): "Guard removal by conversation pointer to protect a rehydrated replacement." — bearing: constrains
- 261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat (2026-12-08, commit): "Preserve version-1 filenames and lenient records for T0 coexistence; unchanged generations retain peer handles and perform zero record opens." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wsagent, wsdashboard, wslock and cmd/ws-mcp files |
| scope.surface | cross-module | exported wslock.StartDomainWithOptions reaping ownership and wsagent startup lifecycle |
| scope.new_public_symbol | no | existing exported entry points retained; proposed waiter accessor is unexported |
| scope.new_type_contract | no | existing StartDomainWithOptions signature retained; Unix Wait ownership changes behavior without a new type |
| scope.test_surface | new-files | existing named tests plus Unix build-tagged zombie guard and cross-platform TestMain integration |
| complexity.reuse_points | confirmed | scanDone, r.scanned, gateScan harness, kqueue, pidfd and wstestutil waits |
| complexity.side_effect_risk | high | reaping changes process ownership and races kernel exit notification |
| risk.correctness | high | startup retry must avoid deadlock and clear holder identity before finalization |
| risk.fit | moderate | broad cleanup overlaps accepted orphan-process ticket; preserve settled stabilization scope |
| risk.test | high | whole-package process census and Unix exit ordering require integration coverage |
| risk.security_or_contract | high | preserve fail-closed cutover and incomplete holder census refusal while changing Wait ownership |

## Phases

### Phase 1: Resolve track/0.56 base full-suite failures and Unix zombie-reaping leaks

Implement all three workstreams cleanly on `track/0.56` and verify zero regressions:

1. **Workstream A — `internal/wsdashboard` (18 fixture failures):**
   - Update `bootstrap_prompt_test.go`, `session_lifecycle_test.go` (`closedLifecycleFixture`, covering `companion_live_context_test.go`, `rail_test.go`, `session_hire_test.go`), and `whiteboard_only_route_test.go` so all 17 tests pass with unmodified production `holder_cutover_records.go` preflight.
   - Update `running_executable_test.go#L105` to pass explicit `Version: "0.50.7"` on retry so `TestRunningExecutableFailureDoesNotPublishEndpoint` passes with unmodified `checkMinorFloorForIntent`.
2. **Workstream B — `internal/wsagent` (2 deterministic failures):**
   - Fix `release()` / `settle()` in `runner_conv_state.go` / `runner_conv.go` to defer handoff finalization when `retireHolder` returns `ErrUnknownHolderIncomplete` (or `!scanDone()`) and retry once `r.scanned` closes; add a deterministic `gateScan()` regression test in `lead_handoff_test.go` while keeping `TestLeadRowTakenWhileNoDaemonRan` assertions intact.
   - Collapse the 12+ scattered `BackendPi` comparisons across `runner_park.go`, `runner_core_expiry.go`, `runner_closed_cache.go`, and `runner_startup.go` into one persisted-boundary helper with the required `"Retained name check"` comment, and update `harness_name_scan_test.go` so `TestCommonCodeHasNoHarnessNameBranch` passes cleanly.
3. **Workstream C — `internal/wslock` and `cmd/ws-mcp` (Unix zombie reaping & leak guard):**
   - Implement single-owner `cmd.Wait()` reaping in `internal/wslock/domain_darwin.go` and `internal/wslock/domain_linux.go`, document ownership in `domain.go`, update Darwin `Probe()` to OR `waitDone` with kqueue via an idempotent `markDead` latch, pair pre-waiter error `Kill`s with synchronous `cmd.Wait()`, keep `Close()` non-blocking on live supervisors, and migrate `anchor_unix.go` plus all owned-domain fixture callers and wrapper users to avoid any double-`Wait`. Add unit coverage in `internal/wslock` proving direct `StartDomainWithOptions` callers leave zero `<defunct>` children after exit and proving `Probe()` reports dead regardless of reap-vs-kqueue ordering.
   - Unix caller inventory (Go paths relative to `agents-plugin-tool/`; search all wrappers again at implementation): `internal/wslock/{domain_darwin_test,supervisor_test,supervisor_unix_test,platform_unix_test,nice_unix_test,start_payload_test,lock_unix_test,lock_test,snapshot_test}.go`, `internal/wslockview/{watch_test,projector_test}.go`, and `internal/wsdashboard/lock_routes_test.go`. In `lock_test.go`, migrate `startSupervisor` and its `s.cmd.Wait` users, including `snapshot_test.go`; retain ordinary `cmd.Start` workers' caller-owned waits. Preserve Windows-owned waits in shared test files. External-package fixtures must preserve pipe/read joins through existing public lifecycle APIs; keep the waiter accessor package-internal.
   - Replace `cmd.Process.Release()` with a waiter goroutine in `cmd/ws-mcp/lock_remote_prune_worker.go#L45` (verifying `self_spawn_guard_test.go` passes).
   - Fix Kill-only / conditional un-waited test cleanups in `cmd/ws-mcp` (`daemon_cutover_test.go`, `daemon_start_serve_test.go`, `dashboard_heavy_test.go`, `lock_remote_worker_test.go`, `lock_remote_telemetry_cmd_test.go`, `lock_remote_worker_stdio_unix_test.go`).
   - Add the Unix build-tagged post-`m.Run()` `Wait4(WNOHANG)` zombie-leak guard in `cmd/ws-mcp/main_test.go`, after all expected test-owned waiter and pipe/read joins have finished so the audit cannot race legitimate `cmd.Wait()` owners.
   - Check `TestLockRemoteControllerWindowsExitAndDisconnect/int32-negative-c0000005` (`cmd/ws-mcp/lock_remote_controller_env_cancel_test.go#L439-L448`, observed once as a flake during baseline diagnosis) with `-count=5`; stabilize only if reproducibly failing, otherwise record the clean run.
4. **Verification (all from `agents-plugin-tool/`):**
   - `go test -race -count=1 ./internal/wslock ./internal/wslockview` (via `exec.locked`) — 100% pass, 0 zombies; exercise migrated cross-package fixture lifecycle and zero-double-`Wait` ownership.
   - `go test -race -count=1 ./internal/wsagent` (via `exec.locked`) — 100% pass (including `TestLeadRowTakenWhileNoDaemonRan`, new `gateScan()` regression, and `TestCommonCodeHasNoHarnessNameBranch`).
   - Targeted `-race -count=1` on all 18 fixed `internal/wsdashboard` tests + full `go test -count=1 -timeout 20m ./internal/wsdashboard` (via `exec.locked`) — 0 failures, with passes and skips reported separately (the prior baseline had 3,802 top-level outcomes including skips; see the Windows parity ticket Result).
   - Full `go test -count=1 -timeout 15m ./cmd/ws-mcp` (via `exec.locked`) — 100% pass including `TestThreeProcessLiveGuard`, `TestThreeProcessStandaloneSelectionRejected`, `TestSelfSpawnGuard*`, `TestLockRemoteControllerWindowsExitAndDisconnect` (`-count=5` targeted too), and the new post-`m.Run()` `Wait4(WNOHANG)` zombie guard reporting 0 unreaped children.
   - Static guards & cross-compile parity: `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./...` and `GOOS=windows go build ./...` + `GOOS=windows go test -c ./internal/wslock ./internal/wsagent ./internal/wsdashboard ./cmd/ws-mcp` (clean up compiled `.test` binaries afterward).

### Result (196077345b) - 2026-12-19

- The three dashboard fixture paths write the 0.56 floor through `updateMinorFloor`. The endpoint retry supplies 0.50.7. Production preflight and version enforcement are unchanged.
- Foreign-row handoff keeps its holder identity until retirement succeeds. The loop still serves startup requests during the scan. The offline handoff, gated scan regression and harness-name guard passed. One persisted-record check now identifies the retained Pi backend.
- Unix domains own the supervisor wait after identity capture. Anchors join that waiter. The caller migration includes `reap_test.go`, which the initial inventory missed. The intentional zombie fixture uses a raw child and peer domain. Detached prune has a tracked waiter and command fixtures join their children and readers before the Unix suite audit. Production lock callers already used anchors. The original 14 defunct processes cannot be attributed to a single launcher from the prior log.
- Compatibility remains T0 within track/0.56. Windows callers still wait on their own children. Runtime checks ran on Darwin. Linux wslock and Windows builds were compile-only.

Darwin arm64, Go 1.26.2. Counts are top-level passes / skips / failures, with subtests listed separately.

| Check | Top level | Subtests |
|---|---:|---:|
| `-race -count=1` wslock | 217 / 1 / 0 | 376 / 0 / 0 |
| `-race -count=1` wslockview | 64 / 0 / 0 | 67 / 0 / 0 |
| `-race -count=1` wsagent | 3193 / 8 / 0 | 4149 / 0 / 0 |
| `-race -count=1` dashboard baseline failures | 18 / 0 / 0 | 1 / 0 / 0 |
| `-count=1 -timeout 20m` full wsdashboard | 3777 / 25 / 0 | 4562 / 4 / 0 |
| `-count=1 -timeout 15m` full cmd/ws-mcp | 766 / 9 / 0 | 942 / 4 / 0 |
| Windows exit/disconnect controller `-count=5` | 5 / 0 / 0 | 60 / 0 / 0 |

- All 18 previously failing dashboard cases passed in the full run. The command audit reported **0 leaked direct children**. Both three-process guards and the self-spawn guard passed. The negative exit-code case passed five times, so the controller stayed unchanged.
- Focused `GOMAXPROCS=2 -race -count=5` runs passed 40 lock, 10 handoff and 25 command tests, with no skips or failures. Both static guards passed. Each of the two filtered `./...` runs recorded 102 passing packages, 6 without tests and 101 no-match warnings. The agent suite emitted 33 expected compaction and rotation warning lines. No other warnings.
- `GOOS=windows go build ./...` and `GOOS=windows go test -c` for all four required packages passed. Temporary test binaries were removed.
- Full review covered `0f29473aae..196077345b` and the Darwin test repair `196077345b..555973578a`. The only finding was a coverage gap. The repaired test observes an owned domain's kqueue exit while its waiter is blocked. A separate case closes the kernel watch before exit to require waiter-only detection. All 15 focused race runs passed without skips or failures. The full wslock race suite, both static guards and `go vet ./internal/wslock` passed again. Unchanged suite results above were reused. The four final reviews were clean.
