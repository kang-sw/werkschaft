---
title: "데몬 리로드 BindExecJobs 전 가상 센티넬로 인한 재합류 자식 완료 보고 유실 수정"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7dfb3183975d24b4
sage-review-completeness-reviewed: 7dfb3183975d24b4
completed: 2026-12-23
---

# Fix Rejoined-Child Completion Report Drop Caused by Pre-Bind Exec Sentinel

## Background

During daemon startup/reload, `agents.ExpectExecJobs()`
(`agents-plugin-tool/cmd/ws-mcp/dashboard.go:316-319`) defers exec-job
inventory binding until `agents.BindExecJobs(...)` runs late in startup after
`StartDaemon` returns and predecessor jobs settle (`dashboard.go:700-730`).
While exec-job inventory is deferred and unbound (`deferred && !bound`),
`execLive(id)` returns a synthetic sentinel value `1` for every conversation
(`agents-plugin-tool/internal/wsagent/exec_lifecycle.go:83-99, 592-600`).

`refreshHolding()` (`agents-plugin-tool/internal/wsagent/spawn.go:640-655`)
separates the sentinel from `holdingGenuine` via `realOwnedExec()`, but still
folds broad `ownsLiveExec()` (`exec_lifecycle.go:646-655`) into `c.holding`.
When a rejoined child finishes a clean turn during the window between
`rejoined` and `BindExecJobs`:

1. `finishTurnSettlement()` (`spawn.go:417, 431`) calls `refreshHolding()` and
   evaluates `interim := decision==settlementInterim ||
   (decision==settlementUndecided && status==TurnDone && c.holding && Parent!=nil)`.
2. Because `c.holding` includes the synthetic pre-bind sentinel, the clean
   `TurnDone` is misclassified as an interim turn even when the child owns zero
   real exec jobs.
3. `stageTurnSettlement()` (`spawn.go:918-938`) irreversibly writes
   `TurnOpen=false, LastTurn=nil, Voided=max(Voided, mark)`, and parent
   completion mail is suppressed (`spawn.go:451, 493-529`).
4. When `BindExecJobs()` later binds real counts and triggers
   `execReconsider()` (`exec_lifecycle.go:176-256, 315-334`), voided interim
   turns are intentionally not re-settled (matching real-exec-job suppression
   pinned by `TestExecWorkerReportHeldWhileItsJobRuns` at
   `agents-plugin-tool/internal/wsagent/exec_lifecycle_test.go:203-228`).

Reported live dogfood incident (Office PC Canary Run `#92`, 2026-12-22,
Dogfood `#313`): a rejoined child's `turn done` arrived ~374 ms after
`rejoined` and ~1.0 s before HTTP `listening`, leaving `voided=1` in RO
`metadata.sqlite` and stranding its parent in `waiting` indefinitely without a
completion turn-report mail. (This incident timing is reported background, not
an implementation prerequisite.)

## Decisions

Confirmed by Owner decisions (6607)=ok and (6608)=ok on Home Mac WB (`p197`,
2026-12-22 22:34 KST).

- **(6607) Standalone T0 bug ticket placement (announced).** Track Dogfood
  `#313` as standalone T0 bug ticket
  `261222-bug-prebind-exec-sentinel-drops-rejoined-child-report` on
  `ticket/261222-bug-prebind-exec-sentinel-drops-rejoined-child-report` off
  `develop`, routed to `ticket-worker-elevated` per Delegation Gate
  (concurrency/lifecycle state machine; strictly T0 internal daemon settlement
  state machine with zero MCP/wire/on-disk schema change).
- **(6608) Defer `TurnDone` settlement while `deferred && !bound` and
  re-evaluate on `BindExecJobs` (technical).**
  - While exec-job inventory is deferred and unbound (`deferred && !bound`,
    matching `exec_lifecycle.go:593` and `active_time.go:64-67`), defer
    `TurnDone` interim-vs-terminal settlement instead of folding the synthetic
    pre-bind sentinel into an irreversible `Voided` interim decision.
  - Reuse the existing `pendingSettlement` / `settlementRetry` single-slot
    serialization (`spawn.go:318-378`) and `BindExecJobs` ->
    `execReconsider` / `signalInbox` wake path (`exec_lifecycle.go:176-226,
    315-334`) with no new timer or waiter so that once `BindExecJobs`
    atomically publishes real exec counts, the deferred `TurnDone` re-evaluates
    deterministically (real `execLive > 0` -> interim `Voided=mark,
    LastTurn=nil, no mail`; real `execLive == 0` with no other genuine holding -> terminal settlement
    delivering exactly 1 parent completion mail).
  - Keep direct-constructed non-expecting runners (`deferred == false`) and
    `BindExecJobs(nil)` immediate, preserve stop-before-bind flush/persistence,
    and preserve mark ordering if a successor turn or error arrives before
    bind.

- **(6612) Recover a pre-bind completion after teardown without waiting for bind
  (technical; auto-confirmed from fact-populator gap).** Preserve the original completed
  boundary, reply, turn mark and admission identity through the existing
  retained-holder/replay and record mechanisms; after restart and inventory binding,
  zero real jobs with no other genuine holding must produce exactly one terminal parent
  report, and real surviving jobs must retain interim suppression. Preserve-for-replay
  over blocking teardown until binding - shutdown may prevent binding entirely, and
  (6608) forbids premature settlement, a new waiter, or a schema change. Do not treat
  the memory-only pending slot or an advanced cursor as durable recovery. A missing
  replay boundary remains unknown rather than fabricated success; existing replay-gap
  behavior stays unchanged.

- **(6613) Preserve every genuine holding source in zero-exec examples (technical;
  auto-confirmed from autonomous design finding).** Re-run existing undecided settlement
  over treating zero exec count as sufficient for terminal reporting - background tasks
  and other genuine holding sources retain their existing suppression contract. The
  zero-job terminal examples in (6608)/(6612) assume those other sources are absent.
- **(6614) Use a retained-holder teardown/recovery fixture (technical; auto-confirmed
  from autonomous design finding).** Keep the holder and its completed-boundary records
  alive while destroying only the runner, then reconstruct the runner from retained
  state over killing both - (6612) relies on retained-holder replay and does not change
  missing-boundary behavior.

Rejected:

- Ignoring the pre-bind sentinel immediately in `refreshHolding` /
  `finishTurnSettlement` (rejected under (6608)) — would falsely emit a
  premature terminal parent completion mail whenever a rejoined child genuinely
  owns a surviving predecessor exec job across reload, breaking
  `TestExecWorkerReportHeldWhileItsJobRuns` (`exec_lifecycle_test.go:203-228`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

Manuals (read before implementing; `ai-docs/manuals/<name>.md`):

- `release-compatibility.md` — strictly **T0** (internal daemon settlement
  state machine in `internal/wsagent`; no MCP tool/schema, wire protocol, or
  on-disk format changes).
- `testing.md` — all new or modified Go tests must follow unified wait
  criteria (`wstestutil.Wait`, `WaitSignal`, `WaitContext`, `WaitDeadline`) and
  pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- `performance.md` — zero extra timers, polling loops, or hot-path disk I/O;
  piggyback on existing lifecycle signals.
- `shipped-surface-boundary.md` — preserve existing child turn-report copy and
  downstream-neutral semantics.

Verified codebase invariants and edge cases:

- **Exact sentinel predicate (`deferred && !bound`):** Check the exact
  `deferred && !bound` state (`exec_lifecycle.go:593`, `active_time.go:64-67`),
  never bare `!bound`. Direct-constructed unit-test runners that never call
  `ExpectExecJobs()` have `deferred == false` and must retain immediate
  settlement unchanged; `BindExecJobs(nil)` settles `bound = true`
  (`dashboard.go:726-730`, `exec_lifecycle.go:191`).
- **Real exec-job suppression preserved:** When a child genuinely owns a live
  exec job across reload (or in steady state), `TurnDone` must still settle
  interim (`!TurnOpen && LastTurn == nil && Voided == mark`, zero premature
  parent mail), keeping `TestExecWorkerReportHeldWhileItsJobRuns`
  (`exec_lifecycle_test.go:203-228`) green and preserving crash-admission
  guards (`spawn.go:439-448`).
- **No duplicate or lost completion mail:** On transition from unbound to
  bound with `0` real exec jobs owned by the child and no other genuine holding, exactly one parent
  completion mail must be delivered and `Voided` must not consume the
  completed turn's `TurnMark`.
- **Stop-before-bind safety:** If the conversation loop or daemon stops before
  `BindExecJobs` arrives, retain the completed boundary for post-bind recovery
  as specified in (6612), without blocking teardown or emitting an unverified
  terminal report (matching `checkpointChildTurn` / `awaitExecBound`
  checkpoint dispatch at `spawn.go:882-885` and explicit-close bind wait at
  `exec_lifecycle.go:111-164`; neither currently persists `pendingSettlement`,
  which is loop-owned at `runner_conv.go:841`) rather than
  silently dropping the child report.
- **Successor turn / death ordering:** If a rejoined child receives a new turn
  or dies/errors before `BindExecJobs` arrives, existing single-slot
  serialization (`settleOrRetry` / `pendingSettlement` / `settlementRetry` at
  `spawn.go:318-378`; inbox/events are gated at `runner_conv.go:1148-1150`
  and heartbeat retries at `runner_conv.go:1294-1309`) must preserve mark ordering so a successor turn
  or error cannot overtake or silently erase the deferred completion.
- **Activity inventory alignment:** `activityInventoryKnown` stops rejecting on exec inventory when
  `bound` becomes true, but still requires startup readiness, no replay, and
  holder scan completion where applicable (`active_time.go:60-77`), so post-bind settlement must
  remain consistent with `commitTurnHolding` union-segment settlement
  (`spawn.go:897-909`).

Source-backed teardown and replay facts (current behavior, not a recovery policy):

- Daemon quit calls `letGo()` (`agents-plugin-tool/internal/wsagent/runner_conv.go#L1275-L1277`). With `pendingSettlement` present, `letGo` skips line/cursor completion, then detaches a surviving holder and flushes the record, or stops the process and flushes (`agents-plugin-tool/internal/wsagent/runner_events_process.go#L565-L583`). The slot itself is not serialized (`runner_conv.go#L841`).
- `persistSeq` refuses cursor advancement while settlement is pending (`agents-plugin-tool/internal/wsagent/runner_reattach.go#L852-L855`). Retained holder records can therefore reconstruct a boundary: `settleReplayedTurn` classifies it and calls `settleOrRetry` (`runner_reattach.go#L443-L454`); `replayDone` handles an open turn and observed boundary (`runner_reattach.go#L551-L571`). A replay gap without a boundary is treated as running, not proof of completion (`runner_reattach.go#L587-L594`).
- `checkpointChildTurn` writes a staged record before publishing its settled result (`agents-plugin-tool/internal/wsagent/durable_settle.go#L73-L89`, `durable_settle.go#L147-L179`); `awaitExecBound` is an explicit-close wait, not a pending-result persistence mechanism (`agents-plugin-tool/internal/wsagent/exec_lifecycle.go#L126-L164`). These paths do not by themselves guarantee recovery of every deferred clean completion after teardown.

## Prior Decisions

- 96bb966fcf (2026-12-21, commit): "Broad is unchanged (residentWorkLocked || ownsLiveExec sentinel), so holding/router behavior does not move." — bearing: constrains
- 7bbf407a68 (2026-12-18, commit): "Use one actor-owned retry budget per logical turn rather than a process-lifetime retry latch." — bearing: constrains
- ad178a6f3e (2026-12-17, commit): "Provider errors take precedence over clean aborts." — bearing: constrains
- 9d5af1c2a5 (2026-12-16, commit): "Keep the prepared result and original mail key across retries" — bearing: constrains
- c05d519d52 (2026-12-16, commit): "Give each retry its own outcome so an admission or checkpoint error releases existing waiters even if the heartbeat immediately retries the same mark." — bearing: constrains
- cca8a6ca20 (2026-12-14, commit): "Preserved ExecJobsChanged reconsider set unchanged since combined live already detects user job start/stop" — bearing: constrains
- 007111c53e (2026-12-13, commit): "observedExecLive reads r.exec.live only (never the pre-bind execLive sentinel)" — bearing: supports
- be05b78ef3 (2026-11-29, commit): "T0: no record schema, wire, or tool change; only timing of a fresh start" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 internal/wsagent production settlement and regression tests |
| scope.surface | internal | Internal daemon settlement; existing BindExecJobs API retained |
| scope.new_public_symbol | no | Phase 1 introduces no public symbol |
| scope.new_type_contract | no | Decision 6608 reuses settlementRetry; no schema change |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/exec_lifecycle_test.go; child_mail_admission_test.go; steer_coverage_test.go |
| complexity.reuse_points | confirmed | spawn.go:318-378 single pendingSettlement slot; exec_lifecycle.go:176-226 bind signals |
| complexity.side_effect_risk | high | Settlement changes durable Voided and parent mail admission |
| risk.correctness | high | Bind, successor, error and shutdown ordering can lose or duplicate completion |
| risk.fit | moderate | Existing retry slot blocks inbox/events; bind wake integration must preserve actor ownership |
| risk.test | high | Reload ordering requires controlled zero-job/live-job and teardown coverage |
| risk.security_or_contract | moderate | Parent completion delivery must preserve admission and T0 record contracts |

## Phases

### Phase 1: Preserve Rejoined-Child Turn Completion Across Pre-Bind Exec Window

Goal: ensure a rejoined child whose clean turn completes during the startup
window between `ExpectExecJobs()` and `BindExecJobs()` never loses its parent
completion turn-report mail when it owns zero real exec jobs, while continuing
to hold interim reports whenever the child genuinely owns a surviving
predecessor exec job.

Scope:

- Eliminate the pre-bind synthetic-sentinel misclassification in
  `internal/wsagent` so `TurnDone` completions arriving while
  `ExpectExecJobs` is unbound are resolved against actual post-bind exec-job
  ownership without voiding genuine terminal reports or emitting premature
  mails for real surviving exec jobs.
- Handle non-expecting runners (`deferred == false`), `BindExecJobs(nil)`,
  stop-before-bind teardown, and successor turn/death ordering cleanly.
- Add targeted regression tests in `internal/wsagent` covering both zero-job
  and live-job pre-bind completions plus edge cases.

Verification:

- `go test -race` in `agents-plugin-tool/internal/wsagent` covering new
  regression tests:
  1. `ExpectExecJobs` unbound (`deferred && !bound`) + rejoined child finishes
     clean `TurnDone` with `0` real exec jobs and no other genuine holding:
     no premature voiding; on
     `BindExecJobs`, settles terminal, delivers exactly 1 parent completion
     mail, and `Voided` does not consume `TurnMark`. Re-run the zero-exec
     case with a genuine background-task hold and verify existing interim
     suppression is preserved without changing background-task settlement behavior.
  2. `ExpectExecJobs` unbound (`deferred && !bound`) + rejoined child finishes
     clean `TurnDone` while actually owning a surviving predecessor exec job:
     on `BindExecJobs`, settles interim (`Voided == mark`, `LastTurn == nil`,
     0 premature parent mail), staying interim until the real exec job ends.
  3. Non-expecting runner (`ExpectExecJobs` not called) and `BindExecJobs(nil)`
     behave identically to baseline immediate settlement.
  4. Retained-holder recovery fixture: stop before bind and destroy only the
     runner while keeping the holder and its completed-boundary records alive.
     Restore the runner from retained state and bind inventory. With zero real
     jobs and no other genuine holding, recover the original reply/mark
     and deliver exactly one terminal parent report under its original admission
     identity, including repeated reconsideration/replay. With surviving real
     jobs, recover interim suppression with no premature parent report. Do not
     rely on the old runner's memory-only pending slot; preserve existing
     unknown-boundary replay-gap behavior.
  5. Successor turn / error arriving while `TurnDone` is deferred preserves
     strict mark ordering without overtaking or losing settlement.
- Existing suites pass under `-race`: `exec_lifecycle_test.go` (including
  `TestExecWorkerReportHeldWhileItsJobRuns`), `child_mail_admission_test.go`,
  and `steer_coverage_test.go`.
- Static guards pass: from `agents-plugin-tool/`, run
  `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`
  (`internal/wstestutil/testwait_guard_test.go:98`,
  `internal/wstestutil/wstestutil_test.go:206`).

### Result (cac56ad692) - 2026-12-23

- Reportable child `TurnDone` now stays undecided in the actor's existing
  settlement slot while `deferred && !bound`. The bind wake on `spawnC`
  retries it immediately. Heartbeat shares the post-settlement logic and
  still owns failed checkpoint retries. No schema, timer or waiter changed (T0).
- Retained-holder tests cover zero jobs, live exec and background-task holds,
  nil binding, non-expecting runners, successor/error/exit ordering, and
  recovery after teardown before bind. Replaying the retained boundary again
  preserves the original mark and admission identity without duplicate mail.
  A missing boundary remains unknown.
- The lead kept broad holding and descendant wake ordering unchanged under
  (6613) and 96bb966fcf. A resident grandchild can still expose a cached
  sentinel until its own bind wake runs.
- `go vet ./internal/wsagent`, both static guards, `git diff --check` and
  44 focused tests under `-race -count=2` passed with zero warnings.
  Full `go test -race -parallel 8 -timeout 30m ./internal/wsagent` recorded
  3,623 passes, 6 skips, 2 expected fixture warnings and 2 failures, with no
  race report. Both failures passed twice under `-race -parallel 1`.
  `TestStopTreeWakeOldPreBarrierMailStaysResidual` failed at
  `stop_tree_wake_test.go:269` on base 80ff3b9ca6 as well (Go overlay,
  paired filter, `-race -parallel 8 -count=10`).
  `TestCheckoutReleaseMemoryOnlyMovesLater` hit a Git subprocess SIGSEGV
  during fixture setup at `worktree_release_test.go:78-82,945` and passed
  all seven reruns.
- Full independent review of `80ff3b9ca6..cac56ad692` found no Critical
  or Important issues across correctness, fit, tests and performance. Fit
  noted one redundant post-bind Wait assertion in `exec_lifecycle_test.go`.
