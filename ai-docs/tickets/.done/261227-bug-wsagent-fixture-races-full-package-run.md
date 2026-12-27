---
title: "wsagent 테스트 픽스처의 시점 경쟁 3건으로 전체 패키지 실행이 가끔 실패함"
related:
  261226-bug-worker-final-result-lost-before-child-checkpoint: its worker measured these races on its branch and on the base
  261214-refactor-legacy-go-testwait-baseline-burndown: owns Phase 2 internal/wsagent testwait baseline cleanup (including lead_fake_test.go (*fakeHolders).call); do not regress its baseline row
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: dc064c8546d088a7
sage-review-completeness-reviewed: dc064c8546d088a7
promoted: 2026-12-27
completed: 2026-12-27
---

# Three fixture races make the full wsagent package run fail now and then

## Background

Three full runs of `agents-plugin-tool/internal/wsagent` on Linux were never fully green:
each had one failed test, or stopped at a panic, out of about 4,050. The worker of
`261226-bug-worker-final-result-lost-before-child-checkpoint` repeated the failures on its
branch and on the base with equal counts. They occur on both sides at about the same rate, so
they are faults of the fixtures or of what they start, and not of that fix.

| Race | Rate, branch / base |
|---|---|
| `TestRouterExplore*`: "holder scan is not complete" | 27/2160, 31/2160 |
| `TestPiRPCEffortRunnerSilent*`: the setup wait ends with `prompts=0` | 28/3200, 38/3200 |
| Panic "no holder gs-shard1-1"; the stack is only in test code | 1 (first full run), 2 (base under load) |

Effect: a range sweep that runs the full suite can go red with no fault in the range, and each
such red costs a rerun and a comparison with the base. Furthermore, grounding showed that Races 1
and 2 stem from a real **production scan-gate gap** in `router_silent.go` (not just a test
fixture omission): if a user triggers a silent explore or pre-route immediately after daemon
startup or restart while the asynchronous holder scan is still running, the silent router turn
can fail immediately with `"holder scan is not complete"` on the router card and revoke the
silent worker instead of waiting for the scan to finish as normal turns do. Expected
compatibility tier: **T0** (internal startup-scan deferral and test-fixture synchronization only;
no API, wire, or persisted-store change).

Grounded at HEAD `f5ade41063` after `9d8bfef6bb` (`(7752)` shared-host pool split):

- `git diff 9d8bfef6bb^1 HEAD` is empty for `router_silent.go`, `runner_process.go`,
  `runner_startup.go`, `runner_startup_run.go`, `pirpc_effort_fixture_test.go`,
  `lead_fake_test.go`, `router_silent_test.go`, `pirpc_effort_runner_test.go`, and
  `agy_shard_test.go`. None of the three race sites changed or disappeared; `gs-shard%d-%d`
  naming in `agy_shard_test.go#L65-L110` is unchanged (shard profiles now include `role`, so
  lead and worker use separate `shardN` buckets, with `gs-shard1-1` still the first child of
  the first bucket).
- Race 1 (`TestRouterExplore*`: `"holder scan is not complete"`): tests live in
  `pirpc_degeneration_router_test.go#L250,#L268,#L294,#L322,#L381`,
  `router_silent_test.go#L203,#L228,#L549`, and `router_render_test.go#L55`. The error string
  comes from product code `runner_process.go#L400-L403` when
  `c.r.opts.Holders != nil && !attach && !c.r.scanDone()`; `markScanned()` runs asynchronously
  in `runner_startup_run.go#L347-L358`. Both production callers — `runExplore`
  (`router_roster.go#L174-L176`) and `boardRoute.run` (`router_board.go#L104,#L359`, which
  checks `startupReady()` only) — reach `spawnRouterWorker` without checking `scanDone()`.
  Unlike the normal loop (`canKick` `runner_conv_input.go#L408`, lead start gate
  `runner_conv_kick_input.go#L130-L135`, `releaseScan := c.r.scanned` `runner_conv.go#L1190`),
  `router_silent.go` has no `scanDone()` gate: `startRouterTurn` (`router_silent.go#L481-L510`)
  clears `s.prompt`, calls `startProcessOnce`, settles as `TurnFailed`, and `settleRouterTurn`
  revokes the worker (`router_silent.go#L536-L539`). This is a production gap, not just a test
  fixture omission.
- Race 2 (`TestPiRPCEffortRunnerSilent*`: `prompts=0`): tests live in
  `pirpc_effort_runner_test.go#L481,#L502,#L520,#L578`. `newPiEffortSilentFixture`
  (`pirpc_effort_fixture_test.go#L753-L795`) calls `s.start()` then `runRouterExplore`, then
  waits for `f.prompts.Load() >= 1` (`#L788-L793`) without checking `f.receipt` or waiting for
  `scanDone()`. `prompts` is incremented in `piEffortSilentChild.write` (`#L695-L715`) only
  after `piEffortSilentBackend.Start` (`#L655-L664`) succeeds, so an early `TurnFailed` from
  Race 1 leaves the wait stuck at `prompts=0`.
- Race 3 (panic `"no holder gs-shard1-1"`): `fakeHolders.out` (`lead_fake_test.go#L627-L637`,
  panic at `#L632`). The base stack recorded in
  `261226-bug-worker-final-result-lost-before-child-checkpoint` is `piEffortFixture.onInput`
  (`pirpc_effort_fixture_test.go#L355,#L398`) -> `fakeHolders.out` (`lead_fake_test.go#L632`).
  `fakeHolders.Input` (`lead_fake_test.go#L538-L541`) releases `f.mu` before calling `onInput`,
  and `onInput` spawns goroutines calling `f.holders.out` after `promptAckGate`/`abortGate`.
  Specifically, `waitPiEffortSendLeg` (`pirpc_effort_runner_test.go#L680-L689`) calls
  `f.releaseSecondPromptAck()` without waiting for the async ack goroutine (`#L398`) to finish
  writing; `TestPiRPCEffortRunnerCancelSendFailedAbortRetiresProcess` (`#L806`) and
  `TestPiRPCEffortRunnerCancelSendAbortBeforeAnyStartRetiresProcess` (`#L816`) then release
  abort and retire the process, calling `fakeHolders.Stop` (`lead_fake_test.go#L605-L625`,
  `delete(f.holders, id)`) before the late ack writes. Also, gate-release cleanups registered
  before `h.start()` run after `drain` and `Runner.Close`.

All paths above are under `agents-plugin-tool/internal/wsagent/`.

## Decisions

- (8650) Repair the race in the fixture, or in the product if the wait exposes a real gap.
  Rejected: a retry around the tests or a longer wait, because both hide the next real fault.
- Compatibility tier: **T0** (internal `router_silent.go` scan-gate deferral and test-fixture
  synchronization only; no external API, protocol, or persisted-store surface change).

## Constraints

- Causal barriers only, no sleeps and no longer budgets, as the testing manual says.
- Targeted runs only; the unfiltered package runs once at the end, without `-race`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261226-bug-worker-final-result-lost-before-child-checkpoint (2026-12-27, ticket): "Panic \"no holder gs-shard1-1\": once with the fix in the first full run, twice on the base under load. The base stack is test code only: piEffortFixture.onInput calls fakeHolders.out..." — bearing: supports
- 42b2d2a0fa (2026-12-26, commit): "Runner.onScanned is set only before Start (harness start/startAt copy leadHarness.onScanned); it is test-only and never written after Start, so the startup goroutine reads it without a lock." — bearing: supports
- b03061aa7e (2026-12-22, commit): "ticket decision (6473) rejects taking c.mu in mailChanged/steersMail/canKick and sibling loop paths — contradicts the documented lock-free reader contract and risks lock-ordering..." — bearing: constrains
- 0dff1ba454 (2026-12-19, commit): "fixture options holdSecondPromptAck/blockAbort/failAbort hold only acks asynchronously (serial onInput returns so the abort line can run), agent_start emits first..." — bearing: constrains
- 64fbb271a2 (2026-12-15, commit): "generalize the Core generation and failed-placeholder helpers across gc- and gs- while explicitly excluding gc-, gs-, and gp- child prefixes from failed placeholder classification..." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsagent/{router_silent.go,runner_conv.go,router_silent_test.go,pirpc_degeneration_router_test.go,pirpc_effort_fixture_test.go,pirpc_effort_runner_test.go,lead_fake_test.go}` |
| scope.surface | internal | Unexported `router_silent.go` / `routerLoop` startup-scan gate (per (8650)) and internal `wsagent` test fixtures; no exported API changes |
| scope.new_public_symbol | no | No new exported symbols required |
| scope.new_type_contract | no | No new type, protocol, or store contract |
| scope.test_surface | existing | Existing `TestRouterExplore*`, `TestPiRPCEffortRunnerSilent*`, and `TestPiRPCEffortRunner*` suites in `internal/wsagent` |
| complexity.reuse_points | confirmed | `wstestutil.Wait`/`WaitSignal` (`internal/wstestutil/wait.go#L178-L200`), `scanDone()` (`runner_startup.go#L732-L742`), `fakeHolders.scanHook` (`worktree_release_test.go#L747,#L852`), `leadHarness.gateScan`/`gateScanned` (`lead_fake_test.go#L1378-L1393`) |
| complexity.side_effect_risk | moderate | Modifies concurrent `fakeHolders` harness (`Input`/`Stop`/`out`) and potentially `router_silent.go` startup-scan gating under lock-free loop contracts |
| risk.correctness | moderate | Three distinct concurrency/ordering paths; wrong synchronization can mask real bugs or deadlock under load |
| risk.fit | moderate | Must respect `(6473)` lock-free loop reader contract in `router_silent.go` and async `onInput` ack sequencing in `pirpc_effort_fixture_test.go` |
| risk.test | moderate | Must use causal barriers per `testing.md` without regressing the `testwait` ratchet (`lead_fake_test.go` baseline row) and prove 3,000-rep stability under load |
| risk.security_or_contract | low | Test-fixture synchronization and internal scan gating only; no external API, auth, or persisted-store contract touched |

## Phases

### Phase 1: Remove the three races

1. **Race 1 (`TestRouterExplore*` — product scan gate per (8650)):**
   - Do not mask this with a fixture-only `scanDone()` wait. Defer `startRouterTurn` in
     `router_silent.go` until `c.r.scanDone()` is true (when `c.r.opts.Holders != nil`),
     adding a wake on `c.r.scanned` in `routerLoop` (mirroring `canKick` / `releaseScan` in
     the normal loop, and clearing the `r.scanned` select channel once closed so `routerLoop`
     does not spin).
   - Keep `s.prompt` and receipt intact while waiting; still honor revoke, `r.quit`, and
     lead-generation expiry; take no `c.mu` on the loop path (`(6473)`).
   - Add a deterministic regression test holding the startup scan (via `fakeHolders.scanHook`
     before `start()`, as in `worktree_release_test.go#L747,#L852`, or a `leadHarness.gateScan`
     setup): hold the scan, launch the explore, assert that no process start and no failure
     occur while held, release the scan, and assert exactly one start.
2. **Race 2 (`TestPiRPCEffortRunnerSilent*` — shared launch path):**
   - Confirm whether `prompts=0` is caused by Race 1 by checking/surfacing `f.receipt` on
     early settlement in `newPiEffortSilentFixture` (`pirpc_effort_fixture_test.go#L788-L793`)
     so any failed start reports the receipt error immediately instead of stalling until
     timeout. Fix any remaining fixture race only if a second cause reproduces after Race 1
     is fixed.
3. **Race 3 (panic `"no holder gs-shard1-1"` in `piEffortFixture` / `fakeHolders.out`):**
   - Synchronize `waitPiEffortSendLeg` (`pirpc_effort_runner_test.go#L680-L689`) and
     `piEffortFixture` so releasing the held prompt ack waits for the ack write to finish (or
     joins the ack goroutine) before the test releases abort and retires the process
     (`TestPiRPCEffortRunnerCancelSendFailedAbortRetiresProcess`,
     `TestPiRPCEffortRunnerCancelSendAbortBeforeAnyStartRetiresProcess`).
   - Join all fixture-spawned ack/abort goroutines in cleanup before `Runner.Close` /
     `fakeHolders` teardown (ensuring cleanup order does not leave unjoined goroutines
     running after `drain` / `Runner.Close`).
   - In `fakeHolders.out` (`lead_fake_test.go#L627-L637`), distinguish a holder removed by
     an expected `Stop` (drop or return an error cleanly rather than panicking, and never
     call `t.Errorf`/`t.Fatalf` from an unjoined goroutine after test end) from a holder that
     never existed (fail with a readable message).

Verification:

- Deterministic regression tests pass locally:
  - Race 1: startup-scan gate regression test (`fakeHolders.scanHook` / `leadHarness.gateScan`) proves deferred start without failure while scan is
    held and exactly one start on release.
  - Race 3: causal forced-interleaving reproduction (hold the ack goroutine until after
    `Stop`) shows the panic on the base and passes after the fix; calling `fakeHolders.out`
    for a never-created holder fails with a readable message.
- Under-load repetition comparison (record exact `-count` / `-parallel` / competing load):
  - Race 1 (`TestRouterExplore*`) and Race 2 (`TestPiRPCEffortRunnerSilent*`): each group
    passes 3,000 repetitions under load on the same host and with the same load as a base run
    that reproduces the failure; Race 3 (`TestPiRPCEffortRunnerCancelSend*`) passes targeted
    repetitions alongside the causal reproduction above.
  - Host note: base rates were recorded on Linux (`wsl-build`, closed during quiet hours).
    macOS is acceptable for the before/after repetition check if the base reproduces the
    failure there; otherwise keep the Linux repetition check and Linux full-package run open
    until `wsl-build` reopens.
- One unfiltered full package run of `./internal/wsagent` (without `-race`) is green.
- `testwait` ratchet and `go vet` pass without regressing `lead_fake_test.go`'s baseline row.

### Result (b1db96a522) - 2026-12-27

Landed on `impl/develop/five-hunk-royal` (`d4cb6bd25f3f5441dcd32f35827f80add2e7cd74..b1db96a522358e3793c7198faf5bdc1364791ca7`):

- **`a307afbfd1` (Race 1 — production scan gate):** `router_silent.go` defers `startRouterTurn` when `c.r.opts.Holders != nil && !c.r.scanDone()`, preserving `s.prompt` and receipt without taking `c.mu`; `routerLoop` arms `scannedC = c.r.scanned` when `Holders != nil` and clears `scannedC = nil` once closed so the loop never spins. `runner_startup.go` explicitly skips `c.silent != nil` in `reconcileHolders` (explicit counterpart to `conv.do`'s silent refusal). `router_silent_test.go` adds `newGatedScanSilentFixture` (via `fakeHolders.scanHook`) and `TestRouterExploreDefersStartUntilHolderScanCompletes`.
- **`819bdcdd47` (Races 2 & 3 — fixture synchronization & `fakeHolders.out`):** `pirpc_effort_fixture_test.go` surfaces early `f.receipt` settlement inside `newPiEffortSilentFixture`'s wait (confirming Race 2's root cause was Race 1), tracks async ack/abort goroutines via `sync.WaitGroup` + `promptAckDone`, adds `waitSecondPromptAck`, and registers release+join cleanup both after `h.start()` (before `drain`/`Runner.Close`) and before `h.start()`. `pirpc_effort_runner_test.go` synchronizes `waitPiEffortSendLeg` and `TestPiRPCEffortRunnerCancelSendLateStartAfterCancel`, and adds `TestPiRPCEffortRunnerCancelSendLateAckAfterStopDoesNotPanic` (causal forced interleaving after `fakeHolders.Stop`) and `TestFakeHoldersOutDistinguishesStoppedFromNeverCreated`. `lead_fake_test.go` tracks `stopped` holder IDs in `fakeHolders.Stop` so `fakeHolders.out` drops silently for stopped holders and reports an error (`f.t.Errorf`, no panic) for unknown IDs while leaving `(*fakeHolders).call` and its `261214` testwait baseline row untouched.
- **`b1db96a522` (Lead-added extra scope — `TestPermissionSelectionLoweringRecovery`):** `permission_runner_test.go` now calls `waitReplaySettled(t, h, st.ID)` after `h.restart()` instead of only `h.quiesce(st.ID)`, ensuring startup scan/reattach completes before `h.runner.Restart(st.ID)`.

Verification (at `b1db96a522`):

- Mandatory guards (macOS):
  - `go vet ./internal/wsagent/...` -> PASS
  - `go test ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'` -> PASS (1.23s)
  - `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` -> PASS (977 exact legacy exceptions; no new rows; `lead_fake_test.go (*fakeHolders).call` untouched)
- Deterministic regression tests (macOS):
  - `TestRouterExploreDefersStartUntilHolderScanCompletes` -> PASS (3/3 subtests)
  - `TestPiRPCEffortRunnerCancelSendLateAckAfterStopDoesNotPanic` -> PASS
  - `TestFakeHoldersOutDistinguishesStoppedFromNeverCreated` -> PASS
  - `TestPermissionSelectionLoweringRecovery` -> PASS
- Under-load repetition comparison (Linux `wsl-build`, 16 concurrent test processes):
  - Base `d4cb6bd25f` (`exec_down-canary-expiring`): `TestRouterExplore*` (16×`-count=25` = 400 group / 3,600 top-level) had 12 `"holder scan is not complete"` errors (22 FAIL lines); `TestPiRPCEffortRunnerSilent*` (16×`-count=50` = 800 group / 3,200 top-level, `WS_TEST_WAIT_TIMEOUT=3s`) had 5 `prompts=0` failures.
  - Fixed `b1db96a522` (`exec_rework-clobber-uncrown`, `exec_purchase-ergonomic-preview`): `TestRouterExplore*` (16×`-count=25` = 400 group / 4,000 top-level) -> 0 failures (16/16 procs PASS); `TestPiRPCEffortRunnerSilent*` (16×`-count=50` = 800 group / 3,200 top-level, `WS_TEST_WAIT_TIMEOUT=3s`) -> 0 failures (16/16 procs PASS); `TestPiRPCEffortRunnerCancelSend*` (16×`-count=10` = 160 group / 960 top-level) -> 0 failures, 0 panics (16/16 procs PASS); `TestPermissionSelectionLoweringRecovery` (`-race`, 16×`-count=10` = 160 runs) -> 0/160 failures (16/16 procs PASS).
- Unfiltered full package runs (`./internal/wsagent` on `wsl-build`, at `b1db96a522`):
  - Non-race (`exec_jacket-humpback-prissy`, 290s): all ~4,050 runtime tests PASS, 0 panics; sole failure is pre-existing unrelated `TestConvRecStaticGuard` (`ws_tool_loss.go:425`, from `9a3a717f62` prior to base `d4cb6bd25f`).
  - `-race` (`exec_purchase-ergonomic-preview`, 645s): 0 DATA RACES, 0 panics, 0 failures in Race 1/2/3 or `TestPermissionSelectionLoweringRecovery`; 2 unrelated failures: pre-existing `TestConvRecStaticGuard` (`ws_tool_loss.go:425`) and one-off flake `TestBoardSidecarCompactionReplacementBlockedByNudgeAndRotation/rotation` (passed 10/10 isolated under `-race`, 9.192s, `exec_vanilla-thread-unhappily`).
- Pre-review: full 4-lens `:large` read-only review (`correctness`, `fit`, `test`, `performance`) over `d4cb6bd25f..b1db96a522` — all 4 clean (0 Critical, 0 Important, 0 escalation signals; receipts recorded on `b1db96a522`). Optional Minor notes retained from review: `router_silent_test.go:717` (`lead generation expiry while scan held` cascades via `CloseConversation` before scan release rather than testing stale `OpenGen` on scan wake) and `:647` (barrier could also wait for `len(c.inboxC) == 0`); `lead_fake_test.go:639` wording (`"never created"` also matches holders removed outside `Stop`); `newGatedScanSilentFixture` duplication (`router_silent_test.go:598`); explicit `c.silent != nil` skip comment (`runner_startup.go:588`); moving `fakeHolders` self-test to `lead_fake_test.go`.
- Compatibility tier: **T0** (unchanged).
