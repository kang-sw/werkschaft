---
title: v0.55.9 CI Run 2 동기 exec 활성 동기화 결함 및 레거시 홀더 드레인 테스트 수정
related:
  - 261214-refactor-retire-turn-done-report-contract-and-unify-mail
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 13bd7f92fc52f9f1
sage-review-completeness-reviewed: 13bd7f92fc52f9f1
completed: 2026-12-16
---

# Fix synchronous hosted exec liveness publication race and legacy holder drain test sync

## Background

[v0.55.9 CI Run 2](https://github.com/kang-sw/werkschaft/actions/runs/49593334699) on `release/0.55.9` (`82446df5730f8a2cad0c13f681fc79ed9810fbcd`) passed all 20 Windows shards (including `rest-1`), all 3 Desktop legs, and all 3 split Ubuntu shards (`mcp`, `wsagent`, `rest`), failing only on two Ubuntu `cmd/ws-mcp` tests. Both `long` jobs were skipped. The relevant launch, settlement and fixture files match `develop` (`e5b616f2a20c`). Line references below use `develop`, where holder code has shifted. The logs establish the symptoms. The following interleavings explain how each failure can occur.

1. **Production ordering race — `TestWerkLiveFixtureWithScriptedProvider` (Ubuntu `ws-mcp` job `152719090552`, `agents-plugin-tool/cmd/ws-mcp/werk_live_test.go:327`, 180.18s timeout after `process stopped: idle_timeout`):**
   - When a synchronous hosted `exec.shell` (`Notify == false`) exits, `HolderEvent` (`agents-plugin-tool/internal/execjob/hosted.go:967-985`) marks the job terminal and calls `endAtLocked` (`:1136-1176`, closing `j.done` and updating the HUD index under `h.mu` via `hosted_hud_journal.go:101-116,185-199`), unlocks `h.mu`, and then executes `h.deliver(j)`, `h.noticeStopped(j)`, `h.save(j, row, rev)` (disk I/O), and only afterwards calls `h.runningChanged()` → `OnRunning` → `agents.ExecJobsChanged` (same ordering in `endFromExit` at `:797-825`).
   - Meanwhile, `Hosted.Launch` (`agents-plugin-tool/internal/execjob/hosted_launch.go:33-39,479-489,508-513`) can observe `<-j.done` and return `OutcomeDone` to the worker while the runner's cached running-owner map (`agents-plugin-tool/internal/wsagent/exec_lifecycle.go:269-310,592-599,646-654`) still reports count `1`.
   - If the worker finishes its turn in that window (amplified by the immediate scripted fourth response in `werk_live_test.go:313-314`), `finishTurnSettlement` → `refreshHolding` (`agents-plugin-tool/internal/wsagent/spawn.go:361-369,496-556`) observes stale `ownsLiveExec() == true` and classifies the final answer as `interim`.
   - Target #1 (`261214-refactor-retire-turn-done-report-contract-and-unify-mail`, decision `4039`, commit `d60949fac397` / `a5e506251c`) intentionally removed `HeldTurn` / fallback mail so genuinely held turns never synthesize parent mail. In this single-job fixture, `Notify == false` schedules no follow-up. An interim reply is consumed without parent mail (`spawn.go:388-437`). A later refresh can clear the hold and allow the worker to stop at its default 10s idle timeout (`internal/wsagent/profile.go:49,481`) without recovering the reply.
   - In addition, `werk_live_test.go:88` blocks on bare `awaitWerkFixture(t, f.mails, "worker mail")` without emitting sanitized progress/settlement diagnostics on timeout.

2. **Test-only synchronization defect — `TestDashboardHoldersDrainPreCutoverNamespace` (Ubuntu `lite` job `152719088651`, `agents-plugin-tool/cmd/ws-mcp/holder_legacy_drain_test.go:160`, 0.01s, `pre-cutover holders not retired: core=closed pty=draining`):**
   - `agents-plugin-tool/internal/wsholdergo/server_transport.go:395-401,636-638` writes the shutdown RPC reply (`writeFull` at `:395`) before running `v.after()` (`s.releaseCloseHold` queued via `c.send` at `:171-186,636-638`) to release the server close hold, so `hub.StopAllFenced()` (`agents-plugin-tool/internal/holderhub/operations.go:412,541-558`) can legitimately return before `agents-plugin-tool/internal/wsholdergo/server.go:339-344,347-358,380-385` transitions `State()` (`:92`) from `draining` to `closed` (`s.state = "closed"` at `:358`, closing `s.done` asynchronously at `:377`).
   - Commit `5b70aabad443` already fixed this exact race in sibling legacy-drain tests (`agents-plugin-tool/internal/holderhub/legacy_drain_test.go:297-365` via `waitRetired` at `agents-plugin-tool/internal/holderhub/generation_retirement_test.go:82-90`; see also `agents-plugin-tool/internal/wsholdergo/protocol_test.go:252-265` waiting on `s.Done()`/`c.Done()`), but missed `cmd/ws-mcp/holder_legacy_drain_test.go:159-160`.

## Decisions

- **(4567) Keep runner-side serialization.** `OnRunning()` carries no snapshot. Callbacks may overlap, but `BindExecJobs` and `ExecJobsChanged` take `r.exec.mu` before reading `RunningOwners()` and keep it through the cache stores (`internal/wsagent/exec_lifecycle.go:89-93,176-192,269-288`, `internal/execjob/hosted.go:419-433`). The fixture binds this callback directly (`cmd/ws-mcp/werk_exec_replacement_test.go:306-317`). Production refreshes the runner first, then the dashboard increments an opaque revision and wakes readers (`cmd/ws-mcp/dashboard.go:642-648`, `internal/wsdashboard/daemon_runtime.go:205-227`).
  - Rejected: a second publication mutex or generation in `execjob`. A delayed callback rereads current counts. It cannot overwrite a newer runner snapshot with a previously captured map.
- **(4568) Refresh before successful synchronous return.** Apply the boundary exactly when `err == nil && v.Outcome == OutcomeDone && v.Terminal() && !v.Notify`. Include fast exits and conversion attempts that find a terminal row. Preserve error paths, including cancellation (`hosted_launch.go:486-493`), and leave actual async and converted outcomes unchanged.
- **(4569) Use `h.hudChanged()` before returning, even while terminal persistence is pending.** The HUD index already reflects the terminal row under `h.mu`. Invoke the observer synchronously outside Hosted locks so it can read that index. Leave the exit path's existing save and lifecycle publication intact.
  - Rejected: calling `runningChanged()` from the return path. It invokes `syncLockJobs()` and could untrack lock domains early (`hosted.go:467-471`, `hosted_lock.go:247-277`). `hudChanged()` reconciles cached HUD changes and calls the observer without lifecycle work (`hosted_hud_locks.go:56-71`).
  - **Preserve existing contracts:**
    - Keep async and converted jobs on their existing notice paths. Preserve notice admission before the ending job's own running-count wake when eligible, and deferred delivery while `OnConvert` publishes the ID (`hosted_launch.go:497-547`, `hosted_notice.go:10-31`) (`agents-plugin-tool/internal/execjob/hosted_test.go:2619-2623,2697-2723`).
    - Genuinely live background jobs must continue classifying interim `TurnDone` without synthesizing fallback mail (`TestDurableExecHoldClearsWithoutFallbackMail` at `internal/wsagent/runner_durable_test.go:356-405` and `TestWerkReconcilesSettlementAcrossDaemonReplacement` at `internal/wsagent/werk_test.go:961,1073-1087`).
  - *Rejected:* Restoring `HeldTurn` or idle fallback mail (reverses settled Target #1 decision `4039`); inserting sleeps into `TestWerkLiveFixtureWithScriptedProvider` or enlarging timeouts (masks a real production race).
- **(4570) Protect overlapping notice admission (04593eed5f, Bug A).** A wake for one job rereads all owners. Another job can become terminal (`hosted.go:1161-1175`) before `Sessions.Notify` reaches the runner's `heldExec` increment (`hosted_notice.go:10-24`, `cmd/ws-mcp/exec_hosted.go:188-196`, `internal/wsagent/exec_seams.go:426-445`). Protect that interval in the in-memory owner counts read by the observer. The synchronous job must disappear at return while an overlapping notifying job continues to hold its owner through its initial admission attempt.
  - Rejected: a bare `hudChanged()` on synchronous return. Even a perfectly serialized reader can see a zero count during this gap and cause premature parent mail (`spawn.go:366-369,514-515`). Do not block a launch on another job's notification.
- **Deterministic regression test (`agents-plugin-tool/internal/execjob/hosted_test.go`):** Add a causal regression test using existing `memHostedStore.beforePut`, `fakeExecHolders.onSpawn`/`exit`, and `hostedFixture.onRunning` seams to hold the terminal save while a synchronous job exits, proving that `Hosted.Launch` returns `OutcomeDone` (`Notify == false`) only after `onRunning` has already observed owner count `0`, and verifying zero completion notices once the save is released. Zero applies to the single-job case. Other live jobs owned by that worker must remain counted.
- **Sanitized timeout diagnostics (`agents-plugin-tool/cmd/ws-mcp/werk_live_test.go`):** Replace the bare wait at `werk_live_test.go:88` with a `wstestutil.Wait` loop polling `f.mails` non-blockingly and formatting sanitized progress diagnostics on timeout (provider request count, last HTTP status, completed tool steps, runner live-exec owner count, and durable turn/settlement summary — excluding provider payloads and credentials).
- **Legacy holder drain test closure barrier (`agents-plugin-tool/cmd/ws-mcp/holder_legacy_drain_test.go`):** After `hub.StopAllFenced()` and before `:159-160`, wait for both `coreSvc.Done()` and `ptySvc.Done()` via `wstestutil.WaitSignal`, retaining the existing `State() == closed` and directory/generation assertions unchanged.
  - *Rejected:* Altering `wsholdergo` shutdown RPC ordering (shutdown protocol intentionally replies before closing the transport; `TestShutdownRetirementReplyCloseOrdering` already synchronizes on `Done()`).
- **Compatibility Tier — T0 transparent:** Purely in-process observer publication ordering in `internal/execjob` and test-only fixes in `cmd/ws-mcp`. No MCP tool/argument, `/mcp` hello, shared-store on-disk shape, tracker event, or config/rsrc manifest changes. Target a clean cherry-pick onto `release/0.55.9` (`82446df5730f`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Keep edits tightly scoped to `agents-plugin-tool/internal/execjob/`, `agents-plugin-tool/cmd/ws-mcp/werk_live_test.go`, and `agents-plugin-tool/cmd/ws-mcp/holder_legacy_drain_test.go` so the merge commit cherry-picks cleanly onto `release/0.55.9` (`82446df5730f`).
- Maintain Go 1.23.0 module compatibility (`agents-plugin-tool/go.mod:3`), follow `rule.unified-test-wait-criteria` (zero new raw sleeps/timers/timeout literals or `testwait-baseline` rows), and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Follow `policy.exec-locked-discipline` (never pass `lane`; use `exec.shell`/`exec.run` for narrow targeted `-run` checks and `exec.locked` for `-race` suites).
- Keep review focused on practical impact per `pref.lead-cut-codex-edgecase-loops`. For this ticket, obtain one clean independent `code-review-lite` pass before reporting `done` and `next: merge`.

## Prior Decisions

- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (decision 4039, `d60949fac397` on develop and `a5e506251c` on release/0.55.9) — constrains. A held successful turn emits no parent auto-mail and retains no fallback payload.
- 0a343e6347 (2026-12-15, commit): "Perf I1 bounded production leaf for 261214-refactor-retire-turn-done-report-contract-and-unify-mail. Keep the existing Type 1 mailbox ring and Record schema, leave Target #2 quota auto-failover removed" — bearing: constrains
- 261214-refactor-hot-package-test-wait-migration (2026-12-15, Result): "Exempted WS_TEST_WAIT_TIMEOUT across all 6 TestMain WS_* env-scrubbing allowlists" — bearing: supports
- 04593eed5f (2026-12-14, commit): "Bug A: execjob/hosted.go & hosted_ops.go invoke deliver/noticeStopped before runningChanged, and wsagent tracks in-memory pending <ws:exec> notices (heldExec) plus restart startup wake" — bearing: constrains
- 261213-bug-agent-alive-exec-wait-and-active-descendants (2026-12-13, Decisions): "(2852)=a: Fix both liveness gaps together in a single T0 bug ticket: (1) include live child-exec ownership across Alive, worktree liveness snapshots, dashboard overview/HUD/whiteboard projections" — bearing: constrains
- b4bb080554 (2026-12-13, commit): "Reuse identity-checked holder stop and its joined stopAttempt instead of raw PID tree termination. The first stop sets user/deadline intent; deadline stops owe normal completion notices" — bearing: constrains
- feb0b59a0c (2026-12-13, commit): "keep production holders isolated under <dir>/live/holders-go (immunity vs pre-64e1cf37 stale test binaries) but make v0.55.6 -> v0.55.7 forward T0 by drain-only discovery" — bearing: constrains
- 3f25473125 (2026-12-12, commit): "Terminal-only out-of-admission pruning flushes remote proof deletions under lockMu, then calls hudChanged after releasing it. Stop-notice-only changes also call hudChanged." — bearing: supports
- 261122-feat-ws-exec-job-hud (2026-11-23, Result): "Important 5, start time wake: fixed. OnRunning (the revision) now also fires once the job is spawned and saved, so no refetch keeps a zero start." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/execjob/` (`hosted_launch.go`, `hosted.go`, notice handling and `hosted_test.go`), `cmd/ws-mcp/werk_live_test.go`, `cmd/ws-mcp/holder_legacy_drain_test.go` |
| scope.surface | cross-module | `execjob.Hosted.Launch` and `OnRunning` observer contract consumed by `wsagent.Runner.ExecJobsChanged` and `cmd/ws-mcp` |
| scope.new_public_symbol | no | Modifies existing `Hosted.Launch`/`hudChanged` behavior and existing tests only |
| scope.new_type_contract | no | Preserves existing `HostedOptions.OnRunning` and `Hosted.Launch` signatures |
| scope.test_surface | existing | Adds regression tests in `internal/execjob/hosted_test.go` and updates `cmd/ws-mcp/werk_live_test.go`, `holder_legacy_drain_test.go` |
| complexity.reuse_points | confirmed | Reuses `Hosted.hudChanged`/`OnRunning`, `memHostedStore.beforePut`, `fakeExecHolders`, `fakeExecSessions.beforeNotify`, `wstestutil.Wait`/`WaitSignal` |
| complexity.side_effect_risk | moderate | Overlap with initial notice admission before `Launch` return interacts with `Hosted.mu`, `HolderEvent`/`endFromExit` save order, `syncLockJobs`, and `Runner.ExecJobsChanged` |
| risk.correctness | high | Concurrency race across `Launch`, `HolderEvent`/`endFromExit`, `convert`, `stopHolderOf`, `OnRunning`, and `wsagent.refreshHolding` |
| risk.fit | moderate | Must keep `OnRunning` lock-free outside `h.mu`/`h.lockMu`, cherry-pick cleanly onto `release/0.55.9`, and preserve Target #1 |
| risk.test | moderate | Adds causal `beforePut` and overlapping `beforeNotify` regression tests and upgrades `werk_live_test.go` and `holder_legacy_drain_test.go` under `-race -count=5` |
| risk.security_or_contract | moderate | Must exclude provider payloads and credentials from `werk_live_test.go` diagnostics and preserve `Notify` before `OnRunning` |

## Phases

### Phase 1: Fix synchronous exec liveness publication race, add regression & diagnostics, and synchronize legacy holder drain test

1. **Synchronous exec liveness publication (`agents-plugin-tool/internal/execjob/`):**
   - At the common `Hosted.Launch` return boundary (`hosted_launch.go:33-35`), call `h.hudChanged()` synchronously under the exact (4568) condition after `launchForPlatform` releases its locks. Cover both the direct return and already-ended `convert` branches (`:479-489,508-513`). Return the original view and error.
   - Reuse the existing runner serialization in (4567). Keep `HolderEvent`, `endFromExit` and `stopHolderOf` responsible for lifecycle work. Do not wait for terminal storage or add an early lock resync.
   - For (4570), account for each owed first notice in memory under `h.mu` when the terminal transition removes the job from the running index. Include that contribution in owner liveness snapshots until the first notice attempt returns. Keep origin counts consistent and terminal rows terminal. Use bounded accounting for in-flight jobs, with no history scan, persistent fields or lock held across external calls.
   - Hand off to the existing completion and user-stop paths (`hosted_notice.go:10-39`, `hosted_hud.go:316-401`). Preserve ID-before-notice when conversion is publishing (`hosted_launch.go:508-547`). Release each contribution once, including suppression, deferral or error, and ensure a subsequent observer refresh even if the original exit wake already ran. Preserve existing retry behavior. Jobs owing no notice acquire no hold. Preserve Target #1's no-fallback-mail contract.
2. **Deterministic regression & fixture diagnostics:**
   - In `agents-plugin-tool/internal/execjob/hosted_test.go`, name the regression with prefix `TestHostedSync`. Install `fx.onRunning` before `fx.open` (`:479-480,505-524`). Use `onSpawn` to capture the holder ID and wait for the post-spawn running callback (`hosted_launch.go:469`, distinct from admission at `:636`) before driving exit on another goroutine. Otherwise the existing spawn wake can mask the bug. Block terminal `beforePut`, capture the synchronized observer state at launch return, and require a terminal non-notifying `OutcomeDone` with the observed count already zero while persistence remains gated. Release the gate even on failure, join the exit callback, then assert zero notices. Use unified waits for positive barriers.
   - Add a second `TestHostedSync` case with two jobs for one owner. Once both have spawned, pause the async exit inside `fakeExecSessions.beforeNotify` (`hosted_test.go:443-463`, before the notice is recorded). Drive the synchronous exit with only its terminal save gated. Require the observer to see one remaining contribution at synchronous return and no intervening zero while admission is blocked. Release notification and join the async exit. Require one async notice before the observer reaches zero, then release and join the synchronous save and verify no extra notice. Ensure failure cleanup unblocks both gates.
   - In `agents-plugin-tool/cmd/ws-mcp/werk_live_test.go:88`, use a nonblocking receive in `wstestutil.Wait`. Report only request/status/step counters (`:137-139`), `open.runner.ExecLiveCounts()[id]` and sanitized durable settlement fields (turn mark/open, voided mark, last-turn presence/status). Keep store reads outside the polling predicate, e.g. use a failure-only deferred diagnostic with `f.readRecord` (`werk_turn_replacement_test.go:64-85`). Report unavailable state without raw errors, records, provider payloads or credentials. Preserve the mail and tool assertions for both providers.
3. **Legacy holder drain test synchronization (`agents-plugin-tool/cmd/ws-mcp/holder_legacy_drain_test.go`):**
   - Wait on `coreSvc.Done()` and `ptySvc.Done()` using `wstestutil.WaitSignal` after `hub.StopAllFenced()`, `release()` and the survivor check, before `:159-160`, preserving all existing assertions.
4. **Verification (from `agents-plugin-tool/`):**
   - `gofmt -l` on touched Go files; `go vet ./internal/execjob/... ./internal/wsagent/... ./cmd/ws-mcp/...` and `GOOS=windows go vet ./internal/execjob/... ./internal/wsagent/... ./cmd/ws-mcp/...`.
   - `go test -race -count=5 -v -run '^(TestHostedSync|TestHostedRunningOwners|TestHostedNotifyBeforeOnRunningOnExit|TestHostedConvert)' ./internal/execjob` (including the new deterministic regression test) and full `go test -race -count=1 ./internal/execjob`.
   - `go test -race -count=1 -run '^(TestDurableExecHoldClearsWithoutFallbackMail|TestWerkReconcilesSettlementAcrossDaemonReplacement)$' ./internal/wsagent`.
   - `go test -race -count=5 -v -run '^(TestWerkLiveFixtureWithScriptedProvider|TestDashboardHoldersDrainPreCutoverNamespace)$' ./cmd/ws-mcp` (verify zero skips and clean passes across repeated runs).
   - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`.
   - Verify backport cleanliness against `release/0.55.9` (`82446df5730f`) via `git merge-tree --write-tree -Xno-renames --merge-base=<base> 82446df5730f HEAD` with `<base>` set to the pre-implementation commit (or report the exact cherry-pick command if a dry run is unavailable).
   - Obtain one clean independent `code-review-lite` pass on the complete diff before closing the ticket and reporting `done` + `next: merge`.

### Result (d26eb55449) - 2026-12-16

- The new regression tests in `e1b606e00c` reproduced the stale observer before the fix. With the synchronous save blocked, one completed job still counted as one. Both overlap cases counted two jobs while one async notice awaited admission.
- `e457bc8e94` refreshes the observer before a successful, terminal, non-notifying synchronous return (`internal/execjob/hosted_launch.go:34–41`). The exit path still owns persistence and lock tracking. A per-job flag keeps an owed first notice counted by owner and origin until admission returns. Release uses the ordinary exit wake or a later notice wake when publication delays admission. Startup and shutdown reuse their existing job passes. HUD rows remain terminal and retries acquire no new hold.
- T0 holds in both directions. The flag lives on `hostedJob` (`hosted.go:236–239`). Both builds load and save the same `HostedJobRow` shape (`hosted.go:327–345,1207–1222`). Reopening requires no migration. Runner serialization and the no-fallback-mail rule remain unchanged.
- `5526dd0229` adds in-memory mail progress, a failure-only sanitized settlement summary, and waits for both legacy services to close. `d26eb55449` also covers conversion, deferred admission, user stops and shutdown during ID publication.

Verification on macOS passed with zero compiler or test warnings.

- Formatting and whitespace checks, native and Windows-targeted vet for all three package trees, and both unified wait and Windows static guards passed.
- The focused execjob race selection passed five times (45 top-level passes, 60 subtest passes). The full `go test -race -count=1 ./internal/execjob` passed in 155.441s. Both runner settlement tests passed under the race detector.
- The two cmd/ws-mcp race targets passed five times each with zero test skips. Each scripted run delivered one mail. The fixture logged its existing permission and native-tool advisories. No live provider was used.
- `git merge-tree --write-tree -Xno-renames --merge-base=bd1576d591 82446df5730f d26eb55449` produced clean tree `903cbda619dc`.
- Independent `code-review-lite` and `code-review-performance:medium` reviews of `bd1576d591..d26eb55449` were clean. No findings remain.
