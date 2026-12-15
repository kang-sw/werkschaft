---
title: v0.55.9 CI Run 2 동기 exec 활성 동기화 결함 및 레거시 홀더 드레인 테스트 수정
---

# Fix synchronous hosted exec liveness publication race and legacy holder drain test sync

## Background

[v0.55.9 CI Run 2](https://github.com/kang-sw/werkschaft/actions/runs/49593334699) on `release/0.55.9` (`82446df5730f8a2cad0c13f681fc79ed9810fbcd`) passed all 20 Windows shards (including `rest-1`), all 3 Desktop legs, and all 3 split Ubuntu shards (`mcp`, `wsagent`, `rest`), failing only on two Ubuntu `cmd/ws-mcp` tests. Independent `xlarge` diagnoses confirmed both affect `develop` (`e5b616f2a20c`) identically:

1. **Production ordering race — `TestWerkLiveFixtureWithScriptedProvider` (Ubuntu `ws-mcp` job `152719090552`, `agents-plugin-tool/cmd/ws-mcp/werk_live_test.go:327`, 180.18s timeout after `process stopped: idle_timeout`):**
   - When a synchronous hosted `exec.shell` (`Notify == false`) exits, `agents-plugin-tool/internal/execjob/hosted.go:979-985` runs `endAtLocked` (marking the job terminal and closing `j.done`), unlocks `h.mu`, and then executes `h.deliver(j)`, `h.noticeStopped(j)`, `h.save(j, row, rev)` (disk I/O), and only afterwards calls `h.runningChanged()` → `OnRunning` → `agents.ExecJobsChanged` (same ordering in `endFromExit` at `:797-825`).
   - Meanwhile, `Hosted.Launch` (`agents-plugin-tool/internal/execjob/hosted_launch.go:473-485`) unblocks immediately on `<-j.done` and returns `OutcomeDone` to the worker while the runner's cached running-owner map (`agents-plugin-tool/internal/wsagent/exec_lifecycle.go:269-310,592-599,646-654`) still reports count `1`.
   - If the worker finishes its turn in that window (amplified by the immediate scripted fourth response in `werk_live_test.go:315-316`), `endTurn` → `refreshHolding` (`agents-plugin-tool/internal/wsagent/spawn.go:361-369,496-556`) observes stale `ownsLiveExec() == true` and classifies the final answer as `interim`.
   - Target #1 (`261214-refactor-retire-turn-done-report-contract-and-unify-mail`, decision `4039`, commit `d60949fac397` / `a5e506251c`) intentionally removed `HeldTurn` / fallback mail so genuinely held turns never synthesize parent mail. Because `Notify == false` generates no follow-up turn, the worker's final reply is permanently suppressed, `h.runningChanged()` later clears the hold, the worker stops normally after its 10s `idle_timeout`, and the parent (and test fixture) never receive worker mail.
   - In addition, `werk_live_test.go:88` blocks on bare `awaitWerkFixture(t, f.mails, "worker mail")` without emitting sanitized progress/settlement diagnostics on timeout.

2. **Test-only synchronization defect — `TestDashboardHoldersDrainPreCutoverNamespace` (Ubuntu `lite` job `152719088651`, `agents-plugin-tool/cmd/ws-mcp/holder_legacy_drain_test.go:160`, 0.01s, `pre-cutover holders not retired: core=closed pty=draining`):**
   - `agents-plugin-tool/internal/wsholdergo/server_transport.go:353-360,581-582` writes the shutdown RPC reply before releasing the server close hold, so `hub.StopAllFenced()` (`agents-plugin-tool/internal/holderhub/operations.go:494-503`) can legitimately return before `agents-plugin-tool/internal/wsholdergo/server.go:331-342,364` transitions `State()` from `draining` to `closed`.
   - Commit `5b70aabad443` already fixed this exact race in sibling legacy-drain tests (`agents-plugin-tool/internal/wsholdergo/protocol_test.go:252-265` waits for server closure), but missed `cmd/ws-mcp/holder_legacy_drain_test.go:159-160`.

## Decisions

- **Synchronous hosted exec liveness publication boundary (`agents-plugin-tool/internal/execjob/`):** Before `Hosted.Launch` returns a successful synchronous terminal result (`err == nil && v.Outcome == OutcomeDone && v.Terminal() && !v.Notify` — covering both the normal `<-j.done` path and any fast-exit or convert-already-ended path that yields a non-notifying terminal `OutcomeDone`), publish the updated running-owner state through the existing observer path (`OnRunning` / `hudChanged`) so the runner's cached `ownsLiveExec()` already reflects job completion before the caller can finish its turn.
  - **Concurrent publication monotonicity:** Verify whether concurrent calls to `hudChanged()` / `OnRunning` (for example, `Hosted.Launch` returning on job A while `onExit`/`endFromExit` runs `h.runningChanged()` or job B launches concurrently) can deliver an older `RunningOwners()` snapshot over a newer one into `agents.ExecJobsChanged`. If concurrent callers can reorder snapshots, serialize or sequence `OnRunning` delivery (keeping locking outside `h.mu` or using a dedicated publication mutex / monotonic generation so a stale snapshot never overwrites a newer one).
  - **Preserve existing contracts:**
    - Async and converted jobs (`Notify == true`) must keep admitting their completion notice BEFORE publishing the decremented running-owner count (`agents-plugin-tool/internal/execjob/hosted_test.go:2619-2623,2697-2723`).
    - Genuinely live background jobs must continue classifying interim `TurnDone` without synthesizing fallback mail (`TestDurableExecHoldClearsWithoutFallbackMail` at `internal/wsagent/runner_durable_test.go:356-405` and `TestWerkReconcilesSettlementAcrossDaemonReplacement` at `internal/wsagent/werk_test.go:961,1073-1087`).
  - *Rejected:* Restoring `HeldTurn` or idle fallback mail (reverses settled Target #1 decision `4039`); inserting sleeps into `TestWerkLiveFixtureWithScriptedProvider` or enlarging timeouts (masks a real production race).
- **Deterministic regression test (`agents-plugin-tool/internal/execjob/hosted_test.go`):** Add a causal regression test using existing `memHostedStore.beforePut`, `fakeExecHolders.onSpawn`/`exit`, and `hostedFixture.onRunning` seams to hold the terminal save while a synchronous job exits, proving that `Hosted.Launch` returns `OutcomeDone` (`Notify == false`) only after `onRunning` has already observed owner count `0`, and verifying zero completion notices once the save is released. Also add a concurrent-publication monotonicity test if a serialization/sequence guard is added.
- **Sanitized timeout diagnostics (`agents-plugin-tool/cmd/ws-mcp/werk_live_test.go`):** Replace the bare wait at `werk_live_test.go:88` with a `wstestutil.Wait` loop polling `f.mails` non-blockingly and formatting sanitized progress diagnostics on timeout (provider request count, last HTTP status, completed tool steps, runner live-exec owner count, and durable turn/settlement summary — excluding provider payloads and credentials).
- **Legacy holder drain test closure barrier (`agents-plugin-tool/cmd/ws-mcp/holder_legacy_drain_test.go`):** After `hub.StopAllFenced()` and before `:159-160`, wait for both `coreSvc.Done()` and `ptySvc.Done()` via `wstestutil.WaitSignal`, retaining the existing `State() == closed` and directory/generation assertions unchanged.
  - *Rejected:* Altering `wsholdergo` shutdown RPC ordering (shutdown protocol intentionally replies before closing the transport; sibling tests already synchronize on `Done()`).
- **Compatibility Tier — T0 transparent:** Purely in-process observer publication ordering in `internal/execjob` (plus optional in-process observer serialization) and test-only fixes in `cmd/ws-mcp`. No MCP tool/argument, `/mcp` hello, shared-store on-disk shape, tracker event, or config/rsrc manifest changes. Suitable for clean cherry-pick onto `release/0.55.9` (`82446df5730f`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Keep edits tightly scoped to `agents-plugin-tool/internal/execjob/` (and `agents-plugin-tool/internal/wsagent/exec_lifecycle.go` only if observer monotonicity cannot be enforced cleanly inside `internal/execjob`), `agents-plugin-tool/cmd/ws-mcp/werk_live_test.go`, and `agents-plugin-tool/cmd/ws-mcp/holder_legacy_drain_test.go` so the merge commit cherry-picks cleanly onto `release/0.55.9` (`82446df5730f`).
- Maintain Go 1.23.0 module compatibility (`agents-plugin-tool/go.mod:3`), follow `rule.unified-test-wait-criteria` (zero new raw sleeps/timers/timeout literals or `testwait-baseline` rows), and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Follow `policy.exec-locked-discipline` (never pass `lane`; use `exec.shell`/`exec.run` for narrow targeted `-run` checks and `exec.locked` for `-race` suites).
- Follow `pref.lead-cut-codex-edgecase-loops`: obtain one clean independent `code-review-lite` pass before reporting `done` and `next: merge`.

## Phases

### Phase 1: Fix synchronous exec liveness publication race, add regression & diagnostics, and synchronize legacy holder drain test

1. **Synchronous exec liveness publication (`agents-plugin-tool/internal/execjob/`):**
   - Audit `Hosted.Launch` (`hosted_launch.go`), `onExit` / `endFromExit` (`hosted.go`), and `hudChanged` / `runningChanged` (`hosted_hud_locks.go`) for every path returning a synchronous terminal non-notifying `OutcomeDone`, and for concurrent `OnRunning` snapshot ordering.
   - Ensure `Hosted.Launch` publishes up-to-date running-owner liveness to `OnRunning` before returning any successful synchronous terminal `OutcomeDone` (`!v.Notify`), with concurrent `OnRunning` delivery serialized or monotonically guarded so a lagging goroutine cannot overwrite a newer owner count with a stale snapshot.
   - Preserve async/converted notice-before-owner-count ordering (`Notify == true`) and Target #1's no-fallback-mail contract for genuinely held turns.
2. **Deterministic regression & fixture diagnostics:**
   - In `agents-plugin-tool/internal/execjob/hosted_test.go`, add a causal regression test using `memHostedStore.beforePut` to pause terminal persistence during synchronous exit and assert `onRunning` already received owner count `0` before `Hosted.Launch` returns, with zero completion notices after releasing `beforePut` (plus a concurrent-publication monotonicity test if publication serialization/sequencing is added).
   - In `agents-plugin-tool/cmd/ws-mcp/werk_live_test.go`, upgrade the mail wait at `:88` to a `wstestutil.Wait` loop reporting sanitized request/status/tool/exec-owner/settlement diagnostics on failure.
3. **Legacy holder drain test synchronization (`agents-plugin-tool/cmd/ws-mcp/holder_legacy_drain_test.go`):**
   - Wait on `coreSvc.Done()` and `ptySvc.Done()` using `wstestutil.WaitSignal` after `hub.StopAllFenced()` and before `:159-160`, preserving all existing assertions.
4. **Verification (from `agents-plugin-tool/`):**
   - `gofmt -l` on touched Go files; `go vet ./internal/execjob/... ./internal/wsagent/... ./cmd/ws-mcp/...` and `GOOS=windows go vet ./internal/execjob/... ./internal/wsagent/... ./cmd/ws-mcp/...`.
   - `go test -race -count=5 -v -run '^(TestHostedSync|TestHostedRunningOwners)' ./internal/execjob` (including the new deterministic regression test) and full `go test -race -count=1 ./internal/execjob`.
   - `go test -race -count=1 -run '^(TestDurableExecHoldClearsWithoutFallbackMail|TestWerkReconcilesSettlementAcrossDaemonReplacement)$' ./internal/wsagent`.
   - `go test -race -count=5 -v -run '^(TestWerkLiveFixtureWithScriptedProvider|TestDashboardHoldersDrainPreCutoverNamespace)$' ./cmd/ws-mcp` (verify zero skips and clean passes across repeated runs).
   - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`.
   - Verify backport cleanliness against `release/0.55.9` (`82446df5730f`) via `git merge-tree --write-tree -Xno-renames --merge-base=<base> 82446df5730f HEAD` (or report exact cherry-pick command).
   - Obtain one clean independent `code-review-lite` pass on the complete diff before closing the ticket and reporting `done` + `next: merge`.
