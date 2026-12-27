---
title: wsagent 형제 TurnFailed 시작 실패 분기 failedStart 누락 수정 및 스캔 창 회귀 테스트 보강
related:
  261122-bug-ws-agent-startup-scan-double-start: follow-up
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 40772a50213477a9
sage-review-completeness-reviewed: 40772a50213477a9
promoted: 2026-12-26
completed: 2026-12-26
---

# Fix missing failedStart marking on sibling TurnFailed start-failure branches and close 261122 test gaps

## Background

`261122-bug-ws-agent-startup-scan-double-start` (merged at `895a84f5d4`) introduced `conv.failedStart *inputStamp` and `scanSkipsFailedStart` so `reconcileHolders` startup scans do not re-launch a conversation whose process start already failed and settled `TurnFailed` under the same input stamp.

Under `261122` decision `(8665)`, that fix was intentionally scoped to `kickInput`'s generic `startProcess` failure branch (`agents-plugin-tool/internal/wsagent/runner_conv_kick_input.go:161-169`, `markFailedStart` at line 169). Code audit of sibling `startProcess` failure sites confirmed two additional branches in `internal/wsagent` that settle `TurnFailed` after a start failure without calling `markFailedStart`:

1. `prepareDrainedInput` (`agents-plugin-tool/internal/wsagent/runner_queued_inbox.go:253-258`, `settleOrRetry` at line 257) — when re-ensuring a process (`c.proc == nil && !durable`, line 212) fails, it sets status, writes snapshot, notifies, and calls `settleOrRetry(TurnFailed, ..., c.sendCount())` without marking `failedStart`.
2. `holdPendingProcessStart`'s non-admission `afterRotation` failure callback (`agents-plugin-tool/internal/wsagent/runner_conv_input.go:594-599`, `settleOrRetry` at line 598; function at lines 582-604) — settles `TurnFailed` on start failure without marking `failedStart`.

Because neither branch sets `conv.failedStart`, `scanSkipsFailedStart` (`runner_startup.go:549-557`) observes `failedStart == nil` and a concurrent `reconcileHolders` processless kick (`runner_startup.go:609`) in the scan window can restart the same failed attempt and emit a duplicate failure.

Additionally, `261122`'s Result deferred three non-blocking Minor test gaps in `agents-plugin-tool/internal/wsagent/worker_holder_lifecycle_test.go`:
- Stamp-mismatch fallback (new input arrives during the scan window so the stamp diverges and the scan is permitted to retry).
- Shard-pass (`gs-` holder) scan window coverage.
- Direct observation of the `failedStart` stamp on input retry in `TestHeldWorkerInputAfterScanWindowFailureStartsOnce`.

## Decisions

- (9080) confirmed (announced, lead authorization 2026-12-26 under Owner standing directive 2026-12-26 13:08 KST; consistent with `261122` (8660)): Compatibility tier **T0 transparent**. In-memory `conv.failedStart` state and unit tests only; no `Record`, wire protocol, on-disk store, or MCP schema changes. If implementation finds it needs any of those, stop and reopen this decision.
- (9081) confirmed (technical, lead authorization 2026-12-26): Mark `failedStart` on both `prepareDrainedInput` (`runner_queued_inbox.go:253-258`) and `holdPendingProcessStart`'s non-admission `afterRotation` failure branch (`runner_conv_input.go:594-599`), each after its `settleOrRetry(TurnFailed, ...)`, over leaving either branch unmarked or introducing a parallel suppression flag — both expose the identical `reconcileHolders` scan-window double-start class already guarded by `scanSkipsFailedStart`. Grounded confinement: `holdPendingProcessStart` only defers when `rotationPending(err) != nil` (line 583), so the callback runs from `pendingRotation.finish(err, true)` (`pooled_compaction.go:278-286`), whose only callback-running call sites are all on the conversation loop — `pending_restart_admission.go:121` and `pooled_compaction.go:690` (both inside `c.do`, lines 105 and 609) and `runner_events_process.go:844` (`checkInterrupt`, loop-owned `summaryPending`); `abortRotation` (`pooled_compaction.go:288-293`) runs no callbacks. `markFailedStart`'s "runs in the loop" contract (`runner_startup.go:532-539`) therefore holds without marshaling; `failedStart` stays under `c.mu`.
- (9082) confirmed (announced, `261122` (8661) red-first discipline and its Result follow-up list): Follow red-first regression test discipline and close all three Minor test gaps recorded in `261122`'s Result (stamp-mismatch fallback, `gs-` shard-pass scan window, and input-retry `failedStart` stamp observation).
- (9083) confirmed (technical, lead authorization 2026-12-26): During implementation, audit the remaining `startProcess` / `restartProcess` failure sites and mark `failedStart` only if a site also settles `TurnFailed` on start failure with the input stamp (`c.sendCount()`) and opens the same `reconcileHolders` scan window; leave mid-turn `TurnFailed` sites (`c.turnMark` / turn-owned marks) and non-`TurnFailed` recovery paths untouched. The audit set is extended by (9085).
- (9084) confirmed (announced, Owner policy `(7569)=a` via `policy.worker-race-test-scope`): Verification scope is `go vet ./internal/wsagent` and targeted `go test -race -run '^(<touched-tests>)$' ./internal/wsagent` only (no unfiltered full-package `go test -race ./internal/wsagent`).
- (9085) confirmed (technical, auto-confirmed grounding gap): The (9083) audit set is all non-listed `startProcess` callers, not only the three named in the draft. Grounded pre-audit: `durable_turn.go:261` failure calls `durableTurnError` (`durable_turn.go:316-320`, `lastErr` + notify only, no `TurnFailed`); `runner_acp_recovery.go:109` is mid-turn ACP recovery (failure path `runner_acp_recovery.go:129-142` stops the process and settles via `processEnded` only while `c.turn`); `runner_recovery.go:423` (`restartProcess`) failure sets `lastErr` and returns the error, no `TurnFailed`; `compaction_idle.go:69` (`durableTurnError`), `compaction_idle.go:155` (`lastErr` only) and `compaction_idle_nudge.go:517` (log only) settle nothing; `compaction_idle.go:348` reaches `TurnFailed` only through `abandonStandaloneCut` (`compaction_events.go:166-176`, mark `c.turnMark`, the cut turn's continuation); `pending_restart_admission.go:120` forwards to `pendingRotation.finish(err, true)`, whose callbacks include `holdPendingProcessStart`'s (covered by (9081)). Record each exemption in `### Result`.
- (9086) confirmed (technical, auto-confirmed grounding gap): Red-first evidence for the two sibling branches may drive them directly on the loop — `c.do` + `prepareDrainedInput` as in `TestQueuedInboxPrepareFailureCompletesTurn` (`queued_inbox_test.go:195-259`), and a hand-built `pendingRotation` returned through `holdPendingProcessStart` then `finish(err, true)` inside `c.do` (construction pattern `pooled_compaction_test.go:105-118`) — and then show the duplicate start (gated scan) or the missing stamp (`scanSkipsFailedStart()` false) before the fix, over requiring an end-to-end daemon repro, because the `prepareDrainedInput` `c.proc == nil` entry needs `kickInput`'s boundary-command start skip (`runner_conv_kick_input.go:125`) superseded after the drain, and no existing test drives `holdPendingProcessStart`.
- (9087) confirmed (technical, auto-confirmed reviewer `autonomous`): The `3ed7515534` premise "a failedStart can only be set after scanDone" is checked for the rotation path during implementation, not assumed: a startup slot rotation may finish its `holdPendingProcessStart` callback before `scanDone`, setting `failedStart` early. Confirm the ordering, or state in `### Result` that the early-set case still wakes on the next input (and add a test if it does not), over assuming the `kickInput` ordering carries over.

## Constraints

- Compatibility: T0 transparent (in-memory only; zero changes to persisted `Record`, RPC/event shapes, or MCP surfaces). (9080)
- Implementation manuals:
  - `ai-docs/manuals/testing.md` — unified wait helpers (`wstestutil.Wait*`), no raw sleeps/deadlines, Windows parity static guards.
  - `ai-docs/manuals/release-compatibility.md` — T0 preservation.
  - `ai-docs/manuals/performance.md` — no extra I/O or goroutine leaks.
- Concurrency contract: `markFailedStart` (`runner_startup.go:532-539`) documents actor-loop confinement and takes `c.mu`; `holdPendingProcessStart`'s `afterRotation` callback runs on the loop (9081). Keep `failedStart` reads/writes under `c.mu` and ordered after `settleOrRetry` (as at `runner_conv_kick_input.go:165-169`), so the settlement's own record changes are not mistaken for new input.
- Guard fails closed and visible (`261122` (8666)): a stale stamp leaves held input waiting for new input with `lastErr` set, never silently dropped.
- Scope boundary: do not change admission-refusal handling (`refuseStart`, `runner_conv_input.go:507-530`, including its persistent-call `TurnFailed` settle at line 528), mid-turn `TurnFailed` callers (`runner_conv_kick_input.go:577,653`, `router_silent.go:507,525,679`, `runner_reattach.go:676`), or `reconcileHolders` holder-selection semantics.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261122-bug-ws-agent-startup-scan-double-start (2026-12-26, Decisions (8665)): "An in-memory `conv` marker is set on the generic `startProcess` failure branch that settles `TurnFailed` ... Both `reconcileHolders` passes ... check it before the processless kick" — bearing: supports
- 261122-bug-ws-agent-startup-scan-double-start (2026-12-26, Decisions (8665)): "The admission-refusal branch (`refuseStart`, `runner_conv_input.go:507-530`) already sets `wakeRefused` and is out of scope." — bearing: constrains
- 261122-bug-ws-agent-startup-scan-double-start (2026-12-26, Decisions (8666)): "The guard fails closed and visible. A wrong or stale marker leaves held input waiting for the next input ... never silently dropped; new input clears the marker." — bearing: constrains
- 261122-bug-ws-agent-startup-scan-double-start (2026-12-26, Result (3ed7515534)): "The sibling `TurnFailed` start-failure branches (`runner_queued_inbox.go:253`, `runner_conv_input.go:595`) are outside the scope set by (8665)." — bearing: supports
- 71765f46a7 (2026-12-26, commit): "failedStart is under c.mu: set via markFailedStart (loop), cleared in the single c.proc install setStatus (runner_process.go), read by scanSkipsFailedStart inside reconcileHolders' c.do." — bearing: constrains
- 3ed7515534 (2026-12-26, commit): "A failedStart can only be set after scanDone (every kickInput route passes canKick), so any input arriving after a failure wakes the loop itself" — bearing: constrains
- d812636b4c (2026-12-15, commit): "In runner_queued_inbox.go prepareDrainedInput, replaced c.settleTurn with c.completeTurn on process start failure and added TestQueuedInboxPrepareFailureCompletesTurn" — bearing: supports
- 261122-bug-ws-agent-startup-scan-double-start (2026-12-26, Decisions (8660)): "Compatibility tier **T0 transparent** vs the previous release. The fix is an internal startup-scan guard only" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | runner_queued_inbox.go, runner_conv_input.go, runner_startup.go and runner_conv.go doc comments, worker_holder_lifecycle_test.go, queued_inbox_test.go or a sibling test file, codex_lead_test.go regression run |
| scope.surface | internal | conv.markFailedStart, conv.failedStart and scanSkipsFailedStart are unexported internal/wsagent members |
| scope.new_public_symbol | no | only call sites of existing unexported markFailedStart are added |
| scope.new_type_contract | no | reuses inputStamp runner_startup.go:522-525; no Record field per 9080 |
| scope.test_surface | existing | worker_holder_lifecycle_test.go:57-152 failStartInScanWindow and scan-window tests; queued_inbox_test.go:195 TestQueuedInboxPrepareFailureCompletesTurn; codex_lead_test.go:751; agy_shard_test.go gs- shard harness |
| complexity.reuse_points | confirmed | markFailedStart runner_startup.go:534; gateScanned/failStartInScanWindow worker_holder_lifecycle_test.go:61-80; pendingRotation construction pooled_compaction_test.go:105-118; gs- shard fixture agy_shard_test.go:85 |
| complexity.side_effect_risk | moderate | a mis-set stamp suppresses the scan kick for that conversation; fails closed and visible per 261122 8666 with held input awaiting new input |
| risk.correctness | moderate | stamp must be taken after settleOrRetry on two more branches; callback loop confinement grounded in 9081 but rotation-pending ordering is untested today |
| risk.fit | low | identical pattern to runner_conv_kick_input.go:165-169 at two sibling branches |
| risk.test | moderate | no existing test drives holdPendingProcessStart; prepareDrainedInput proc nil entry needs a superseded boundary peek; gs- shard pass needs a split holder host |
| risk.security_or_contract | low | T0 in-memory only per 9080; no Record, wire, store or MCP change |

## Phases

### Phase 1: Mark failedStart on sibling start-failure TurnFailed branches and close 261122 scan-window test gaps

1. **Red-first regression test (9082, 9086):** Add a regression test reproducing a start failure at the sibling `prepareDrainedInput` (`runner_queued_inbox.go:253-258`) and `holdPendingProcessStart` `afterRotation` (`runner_conv_input.go:594-599`) paths and showing, before the fix, either a duplicate start through the gated scan window (`gateScanned`, `worker_holder_lifecycle_test.go:64`) or the missing stamp (`scanSkipsFailedStart()` false). Record the red run in `### Result`. Note for the `prepareDrainedInput` case: its failure branch does not write the drained queue back to `rec.Queued` (contrast the deferral branches at `runner_queued_inbox.go:219,230`), so a scan-kick duplicate needs residual held input (mail, reports, `rec.Queued`, or inbox text; `runner_conv_kick_input.go:101`) for the kick to start.
2. **Audit and fix sibling start-failure sites:**
   - Call `c.markFailedStart()` in `prepareDrainedInput` (`runner_queued_inbox.go`) after `settleOrRetry(TurnFailed, ...)`.
   - Call `c.markFailedStart()` in `holdPendingProcessStart`'s non-admission `afterRotation` failure branch (`runner_conv_input.go`) after `settleOrRetry(TurnFailed, ...)`. The callback already runs on the loop (9081); no marshaling is needed.
   - Check the scanDone ordering of the rotation callback per (9087): confirm `failedStart` cannot be set before `scanDone` on this path, or show that an early-set stamp still lets the next input wake and retry the start (test it if not).
   - Update the doc comments that name only `kickInput`'s branch — `conv.failedStart` (`runner_conv.go:810-818`) and `markFailedStart` (`runner_startup.go:532-533`) — to cover the sibling branches.
   - Audit the remaining `startProcess` / `restartProcess` failure sites per (9083)/(9085) (`durable_turn.go:261`, `runner_acp_recovery.go:109`, `runner_recovery.go:423`, `compaction_idle.go:69,155,348`, `compaction_idle_nudge.go:517`, `pending_restart_admission.go:120`); if any settles `TurnFailed` on start failure with the input stamp and the same processless-scan window, mark `failedStart` there too and cover it with a test; otherwise document why each is exempt in `### Result`.
3. **Close the three Minor test gaps from `261122`:**
   - **Stamp-mismatch fallback:** Drive new input into the gated scan window before the scan kick so the current input stamp diverges from `failedStart`, verifying the scan proceeds instead of skipping. Pass: `scanSkipsFailedStart()` is false for the diverged stamp, and the holder op list shows exactly two `launch`/`spawn` pairs (the failed start and one retry), never a third.
   - **Shard-pass (`gs-` holder) window:** Cover the `shardStartup` `reconcileHolders` pass (`runner_startup_run.go:384`; `startupScope.covers`, `runner_startup.go:170`) through `scanSkipsFailedStart` in the scan-window tests, reusing the `gs-` shard fixtures (`agy_shard_test.go:85`). Pass: after the shard pass, one `spawn` for the failed attempt, one failure report, and `failedStart` still equal to the conversation's input stamp.
   - **Input-retry stamp observation:** Extend `TestHeldWorkerInputAfterScanWindowFailureStartsOnce` (`worker_holder_lifecycle_test.go:106`) or a sibling test to directly observe the `failedStart` stamp transitions across failure and successful retry/install clear (clear sites `runner_process.go:799`, `runner_lead_start.go:531`). Pass: `failedStart` is non-nil and equals `inputStampLocked()` right after the failure settles, and is nil once the retry installs its process (two `launch`/`spawn` pairs total).
4. **Verification (9084):**
   - `go vet ./internal/wsagent`
   - Targeted `go test -race -run '^(<touched-tests>)$' ./internal/wsagent`, including existing `TestHeldWorkerStartFailureInScanWindowStartsOnce` (`worker_holder_lifecycle_test.go:86`), `TestHeldWorkerInputAfterScanWindowFailureStartsOnce` (line 106), `TestHeldWorkerStartDeferredToScanLaunchesOnce` (line 126), `TestCodexLeadRequiredMCPFailureInScanWindowStartsOnce` (`codex_lead_test.go:751`), `TestQueuedInboxPrepareFailureCompletesTurn` (`queued_inbox_test.go:195`), and all newly added tests.
   - Verify Windows static test guards (`TestWindowsTestStaticGuards`) if applicable to modified test files.

### Result (b5d80fb5b7) - 2026-12-26

Commits `d2f4017b16` (fix and tests) and `b5d80fb5b7` (test polish from review Minors), range `7f8cae440b..b5d80fb5b7`.

**What landed.** `prepareDrainedInput` (`runner_queued_inbox.go`) and `holdPendingProcessStart`'s non-admission `afterRotation` failure branch (`runner_conv_input.go`) now call `c.markFailedStart()` after `settleOrRetry(TurnFailed, ...)`. This matches the existing `kickInput` site (`runner_conv_kick_input.go:165-169`). The doc comments on `conv.failedStart` (`runner_conv.go`), `markFailedStart` (`runner_startup.go`) and `holdPendingProcessStart` now name all three callers and the loop-confinement and scan-gate ordering arguments. The `inputStamp` struct, misaligned since 261122, was gofmt-aligned. No Record, wire, store or MCP change (T0, 9080).

**Red-first (9082, 9086).** New tests `TestQueuedInboxPrepareFailureMarksFailedStart` and `TestPendingProcessStartFailureMarksFailedStart` (`failed_start_sibling_test.go`) drive each sibling branch directly on the loop. Before the fix both failed with `the failed start is unmarked...` because `scanSkipsFailedStart()` was false. Both pass after the fix.

**(9087) scan-gate ordering: confirmed, no early-set path.** `holdPendingProcessStart` and `prepareDrainedInput` are reached only through `kickInput`. Its production callers are `kick` (`runner_conv_input.go:495`), `runner_events.go:234` and `quota_continuation.go:503`, and all three pass `canKick`, which requires `scanDone()` whenever `Holders != nil` (`runner_conv_input.go:408`). `scanDone` is a once-closed channel. The rotation callback is registered after the gated start and runs only at `pendingRotation.finish`, always on the owning conversation's loop (`pending_restart_admission.go:121`, `pooled_compaction.go:690`, `runner_events_process.go:844`). So `failedStart` cannot be set before `scanDone`.

**Audit (9083/9085).** A repo-wide search finds exactly three `settleOrRetry(TurnFailed, ..., c.sendCount())` start-failure sites, and all three now mark `failedStart`. None of the other `startProcess`/`restartProcess` failure sites settles TurnFailed with the input stamp, so all are exempt:
- `durable_turn.go:261`: `durableTurnError`
- `runner_acp_recovery.go:109`: mid-turn, settles through `processEnded`
- `runner_recovery.go:390,423`: log or `lastErr`, then notify
- `compaction_idle.go:69,155`: `durableTurnError` or `lastErr`
- `compaction_idle.go:90,99`: `req.err`
- `compaction_idle.go:348`: `abandonStandaloneCut`, which settles with `turnMark`
- `compaction_idle_nudge.go:517`: log only
- `pending_restart_admission.go:120`: runs the `holdPendingProcessStart` callback, now marked
- `auth_refresh.go:101,215`: log only
- `runner_operations.go:560`: `Restart` returns the error to its caller
- `workflow_mode_apply.go:381`: `failWorkflowModeApply`

**261122 test gaps closed** (`worker_holder_lifecycle_test.go`, via the new helpers `failStartInScanWindowWith` and `failedStartStamp`):
- **Input-retry stamp observation:** `TestHeldWorkerInputAfterScanWindowFailureStartsOnce` checks, for claude, codex and agy, that `failedStart` equals `inputStampLocked()` after the failure and is nil after the retry installs. It expects exactly 2 launch/spawn pairs.
- **Stamp-mismatch fallback:** `TestHeldWorkerInputDivergedInScanWindowRetriesOnce` (claude, codex, agy) checks that `scanSkipsFailedStart()` is false on the diverged stamp. It expects exactly 2 launch/spawn pairs and 1 failure report.
- **Shard pass:** `TestHeldWorkerStartFailureBeforeShardPassStartsOnce` uses `runnerScanHolders` with a complete shard listing. Real failed spawns clear `HolderID`, so the test rebinds the failed worker's record to `gs-shard1-1` in the window. That leaves the shard pass, not the non-shard pass, to reach it. The test expects one spawn, one report and `failedStart` still equal to the input stamp. Since `b5d80fb5b7` it also requires exactly one new `startup scan: not restarting a failed start` log line from the shard pass. A temporary mutation that disabled `scanSkipsFailedStart` made it fail with a second launch/spawn pair.

**Verification.**
- `gofmt` clean on the touched files.
- `go vet ./internal/wsagent` ok.
- Targeted `go test -race -count=1 -run '^(...)$' ./internal/wsagent` over the new tests and every existing test Phase 1 step 4 names: ok, 26 PASS lines, 0 DATA RACE.
- After the polish commit: `go test -race -count=3` on the three touched tests ok.
- `TestWindowsTestStaticGuards` (`internal/wstestutil`) ok.

**Review.** Full review: four `:large` lenses (correctness, fit, test, performance) over `7f8cae440b..d2f4017b16`, all clean with no escalation. Minors applied in `b5d80fb5b7`: shard-pass reach assertion, and `c.do` results checked. Minors left: a shared `failStart` helper for the three start-failure tails (the copies predate this ticket), test file naming and placement, and a `runnerScanHolders.release()` helper.


## Resolution (2026-12-26)

Sibling TurnFailed start-failure branches now mark failedStart; 261122 scan-window test gaps closed. Full 4-lens review clean.
