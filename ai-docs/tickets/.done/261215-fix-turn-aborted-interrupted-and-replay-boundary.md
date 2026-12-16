---
title: "자식 턴 중단(TurnAborted) TurnInterrupted 정산 및 리플레이된 자체 컴팩션 컷 이어가기 재개"
blocked-by: [261214-refactor-retire-turn-done-report-contract-and-unify-mail]
related:
  261214-refactor-retire-turn-done-report-contract-and-unify-mail: retires settleTurn/PendingReports and unifies child turn-end auto-mail and minimal LastTurn stub; this bug fix lands on its post-refactor TurnResult/auto-mail contract
  261215-fix-daemon-swap-start-backend-cancel-and-defer: sibling child-lifecycle fix for unstarted daemon-swap handshakes (TurnFailed/deferral)
  261214-bug-reattach-premature-child-turn-done: introduced the replayDone `!lost && !boundary` guard and deliberately left inner sub-turn boundaries settling; Gap B extends that guard
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c80c03482bd3617c
sage-review-completeness-reviewed: c80c03482bd3617c
completed: 2026-12-17
---

# Settle Aborted Child Turns (TurnAborted) as TurnInterrupted and Resume Replayed Owned Continuation Cuts

## Background

Hosted child turns that abort cleanly (user/system interrupt or cancellation with `TurnReason == wslive.TurnAborted` and `TurnError == ""`) or replay partial/non-terminal turn boundaries after a daemon restart can currently settle falsely as `TurnDone` (`"(no final message)"`). Two concrete gaps were verified in `agents-plugin-tool/internal/wsagent/`:

1. **Gap A — `TurnReason == wslive.TurnAborted && TurnError == ""` settles as `TurnDone` in both live and quiet-replay paths:**
   - All five backend mappers emit `Event{TurnEnd: true, TurnReason: wslive.TurnAborted}` with `TurnError == ""` on clean cancellation/interruption:
     - **Claude** (`internal/wsagent/claude_events.go:337-352,361-372`, and deferred `m.states` flush at `:146-152`): `strings.HasPrefix(l.TerminalState, "aborted")` sets `reason = wslive.TurnAborted`, while `claudeResultError(l)` explicitly returns `""` (`:362-363`).
     - **Codex** (`internal/wsagent/codex_mapper.go:708-720`): `case "interrupted": end.TurnReason = wslive.TurnAborted` (`:710-711`), leaving `end.TurnError == ""`.
     - **ACP / Agy** (`internal/wsagent/acp_mapper_turn.go:115-136`): `case r.StopReason == "cancelled": ev.TurnReason = wslive.TurnAborted` (`:128-129`), leaving `ev.TurnError == ""`.
     - **Pi-RPC** (`internal/wsagent/pirpc_mapper.go:639-649`): `if ev.Aborted { turnEnd.TurnReason = wslive.TurnAborted }` (`:645-647`), leaving `turnEnd.TurnError` (`m.turnErr`) as `""` when no assistant `ErrorMessage` accompanied the abort.
     - **Werk** (`internal/wsagent/werk_mapper.go:118-122`): `case werk.ReasonAborted: end.TurnReason = wslive.TurnAborted` (`:120-121`), leaving `end.TurnError == ""`.
   - **Live path:** `c.handle` (`internal/wsagent/runner_events.go:266-270`) stores `c.summaryReason = ev.TurnReason` around `c.endTurn(ev.TurnError, quiet)` and clears it at `:270`, but `finishEndedTurn` (`:755-796`, specifically `:779-783`) only checks `if turnErr != ""` to pick `TurnFailed` and otherwise settles `TurnDone`.
   - **Quiet-replay paths:** `endTurn` (`internal/wsagent/runner_events.go:678-680`) captures only `c.replayTurnError = turnErr` (while `conv` at `internal/wsagent/runner_conv.go:478-489` has no `replayTurnReason` field and drops `c.summaryReason` at `runner_events.go:270`). As a result, `replayDone` (`internal/wsagent/runner_reattach.go:408-414`), `processExitedWithoutRecovery` (`internal/wsagent/runner_events_process.go:56-62`), and `handleACPDeadSession` (`internal/wsagent/runner_acp_recovery.go:58-65`) all check only `if c.replayTurnError != ""` and fall back to `TurnDone`.
   - **Partial-reply preservation:** `settleTurn` (`internal/wsagent/spawn.go:296-300`) copies `c.reply` into `res.Message` only for `status == TurnDone || status == TurnFailed`, discarding any assistant text accumulated before a `TurnInterrupted` abort. Once `261214-refactor-retire-turn-done-report-contract-and-unify-mail` replaces `settleTurn` / `reportBody()` with `TurnResult` + unified turn-end auto-mail, `c.reply` preservation on `TurnInterrupted` must align identically across live and replay settlement.

2. **Gap B — A replayed daemon-owned continuation cut settles the open child turn instead of resuming it:**
   - During quiet holder replay (`ev.Replay == true`, `c.replaying == true`, `c.rec.Parent != nil`), `runner_events.go:215-218` skips `ev.Seq <= c.rec.TurnStartSeq` and latches `c.replayBoundary` for every later `ev.TurnEnd` before calling `c.endTurn(ev.TurnError, quiet)` (a later `TurnStart` latches at `:208`).
   - `startConvWithCursor` (`runner_conversation.go:400-403`) seeds `c.turn=true` for every rejoining child with `TurnOpen`, and `reattach()` has no other caller. So the first replayed `TurnEnd` always matches the open turn. An unmatched `TurnEnd` (`!c.turn`, `runner_events.go:662-664`) can only follow a boundary that has already latched, so it changes no settlement outcome. fe6e7e0fd3 marks the `!lost && !boundary` branch of `replayDone` (`runner_reattach.go:395-408`) defensive for this reason; see `(4350)`.
   - The reachable false settle is a daemon-owned continuation cut (owned compaction `cut`, Stage-2 hard-cap) whose continuation had not resumed before the daemon restarted. The replay shows the owned-cut `TurnEnd` (`TurnAborted`), then the compaction `TurnStart`/`TurnEnd`, and the first two records already latch `replayBoundary`. Replay cannot recognize the cut as owned: `consumeCompactCut` returns false when `quiet` (`compaction_turn_cut.go:164`), and `c.compactCommand` is daemon memory that replay does not rebuild. `replayDone` (`runner_reattach.go:394-415`) therefore enters its `else` branch and settles the child turn `TurnDone` with an empty `c.reply` (`"(no final message)"`); under `(4170)=a` alone it would settle `TurnInterrupted` and send terminal parent auto-mail instead. In both cases the owned continuation is lost.

## Decisions

- **`(4170)=a` — Settle `TurnReason == wslive.TurnAborted && TurnError == ""` as `TurnInterrupted` with non-empty default error and aligned `c.reply` preservation:**
  - When a reportable child turn ends with `TurnReason == wslive.TurnAborted` and `TurnError == ""` (excluding daemon-owned continuation interrupts such as owned compaction cuts or Stage-2 hard-cap rotations that continue without settling), settle it as `TurnInterrupted` with a default non-empty error string (such as `"turn aborted"`) instead of `TurnDone`.
  - Keep `TurnFailed` precedence whenever `TurnError != ""` (including `TurnReason == wslive.TurnAborted` paired with a non-empty provider/model error such as Pi-RPC `m.turnErr != ""`), cleanly separating user/system aborts (`TurnInterrupted`) from model/tool failures (`TurnFailed`).
  - Align `c.reply` preservation for `TurnInterrupted` alongside `TurnDone` and `TurnFailed` (`spawn.go:298-300` / post-`261214` `TurnResult` and turn-end auto-mail construction) across live `finishEndedTurn` (`runner_events.go:755-796`) and quiet replay `replayDone` (`runner_reattach.go:408-414`), `processExitedWithoutRecovery` (`runner_events_process.go:56-62`), and `handleACPDeadSession` (`runner_acp_recovery.go:58-65`).
  - *Rejected:* `(4170)` Option B — settling `TurnAborted` with empty `TurnError` as `TurnFailed`, which misclassifies clean user/system aborts as model/tool failures.

- **Track `replayTurnReason` across quiet replay and resume replayed owned continuation cuts (Gap B):**
  - Record `replayTurnReason` on `conv` (`runner_conv.go:478-489`) during quiet replay `endTurn` (`runner_events.go:678-680`). Clear it in `beginTurn` (`runner_events.go:587`) alongside `c.reply` and `c.replayTurnError`, and on replay teardown. Evaluate it consistently in `replayDone` (`runner_reattach.go:408-414`), `processExitedWithoutRecovery` (`runner_events_process.go:56-62`), and `handleACPDeadSession` (`runner_acp_recovery.go:58-65`).
  - **`(4351)=a`:** When a rejoin replay with a live holder (`replayDone`) shows that the task turn's last `TurnEnd` was a daemon-owned continuation cut, recognize the cut from persisted evidence. That evidence is the `rec.PendingCompaction` stage and `compactResume`, as reconciled by `reconcileCompactionReplay` → `reconcileWorkerCompactionReplay` (`runner_reattach.go:387`) before settlement. Restart the owned continuation through the existing restart path for its persisted stage, and keep the child turn open: no settlement and no parent auto-mail. The `running`/`completed` stages restart via `queueRestore(RestoreCompaction)` (`reconcileWorkerCompactionReplay`). The `queued` stage is already rebuilt as `compactPending` by `restorePendingCompaction` (`compaction.go:112-147`), which `startConvWithCursor` (`runner_conversation.go:287`) calls before replay. `replayDone` only skips settlement and keeps the turn open while `compactPending` is set, and the normal kick runs the compaction. It must not call `restorePendingCompaction` again, and must not substitute a bare `RestoreCompaction`, which would deliver a restore note without compacting. All three stages count as owned-cut evidence. Counting `queued` over requiring only `running`/`completed` is deliberate: `queued` is the state an owned cut leaves when the daemon dies before compaction starts, and excluding it would settle the commonest owned-cut crash window as `TurnInterrupted`. Accepted residual: `compactCut.issued` lives only in daemon memory. So a user/parent interrupt whose `TurnAborted` `TurnEnd` the old daemon never processed (it crashed in between), while a `queued` `PendingCompaction` was persisted, resumes instead of settling `TurnInterrupted`. Record that window in the Result. Where persisted evidence is missing (Stage-2 `hardInt` / `c.compactHardInterrupt` is not persisted), or the holder is dead (`processExitedWithoutRecovery`, `handleACPDeadSession`), fall back to the shared classification (`TurnAborted` → `TurnInterrupted`). *Rejected:* (b) settling every replayed owned cut as `TurnInterrupted`, which makes the parent re-steer work the daemon owns; (c) settling `TurnDone` with the preserved reply, which loses the continuation.
  - **`(4350)`:** Leave `replayBoundary` latching (`runner_events.go:208,218`) and the defensive `!lost && !boundary` guard unchanged. *Rejected:* gating the latch on unmatched or compaction sub-turn `TurnEnd`. On the rejoin path the unmatched case is unreachable (fe6e7e0fd3), and in the owned-cut window the cut `TurnEnd` and compaction `TurnStart` have already latched, so the gate changes nothing.

- **Daemon-exited interrupts carry the partial reply too:** `interrupted()` (`spawn.go:527-543`, also reached from the `else` branch of `processExitedWithoutRecovery`) settles `TurnInterrupted` ("the dashboard daemon exited while the turn ran"); with reply alignment it also carries any replayed partial `c.reply`. Including it over excluding it keeps one `TurnInterrupted` body rule matching `261214`'s "terminal status + error line plus any final message" format.

- **Compatibility tier: T0 (transparent)** per `ai-docs/manuals/release-compatibility.md`:
  - Purely in-memory/event settlement inside `internal/wsagent/`. `TurnInterrupted` (`"interrupted"`) is already a settled `TurnResult.Status` constant (`spawn.go:34`), handled in `worker_rejoin.go:190` (`downgradeSettledChild`), `runner_conversation.go:371`, `runner_closed_cache.go:135`, `agent_spawn.go:695`, `internal/mcp/whiteboard_explore.go:132`, and `261214`'s minimal `LastTurn` `{Mark, Result: {Status}}` stub (pending 261214-refactor-retire-turn-done-report-contract-and-unify-mail).
  - Zero MCP tool/argument changes, zero `/mcp` hello changes, zero persisted `Record` schema or `wsmeta.SchemaVersion` changes, and zero new tracker event types. Older and newer `0.55.x` binaries read and write identical persisted records.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- **Line citations are pre-`261214`:** `settleTurn` and the cited line numbers move when `261214-refactor-retire-turn-done-report-contract-and-unify-mail` lands; locate each site by symbol.
- **Sequencing (`blocked-by`):** Execute after `261214-refactor-retire-turn-done-report-contract-and-unify-mail` lands; target its post-refactor turn-end settlement and unified auto-mail path while preserving `261214`'s retired `PendingReports`/`HeldTurn`/`settleTurn` removal, unconditional `TurnInterrupted`/`TurnFailed` terminal auto-mail + immediate `flushParentChildMail`, minimal `LastTurn` `{Mark, Result: {Status}}` stub, `OwnedTurn` (`owned_turn.go`), and `CloseAfterReport`.
- **Preserve daemon-owned compaction and watchdog continuations:** Owned mid-turn aborts — `cut` in `compaction_turn_cut.go:158-169`, Stage-2 `hardInt` (`c.compactHardInterrupt`) in `compaction_hardcap.go:61-65` / `runner_events.go:691-707` when `c.compactContinueAtIdle` is true, and `agy_watchdog.go:588-601` `interceptModelWaitTurnEnd` retries — must continue rotating/resuming without settling `TurnInterrupted` or emitting terminal auto-mail to the parent (preserving `TestHardCapClaudeWorkerCeilingRespectsCompactingAndHoldsReport`). External/user interrupts that clear `compactHardInterrupt` (`TestExternalInterruptCancelsStage2BeforeTurnEnd`) settle as `TurnInterrupted`.
- **`rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`):** Every new or modified Go test must use `wstestutil.Wait*` / `ShortTimeout*` or a fake clock (zero new raw `time.Sleep`, `time.After`, `NewTimer`, `context.WithTimeout`, or positive-budget `WaitFor`/`Deadline`). `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- Preserve Go 1.23.0 module compatibility (no Go 1.24+ APIs such as `t.Context()`).

## Prior Decisions

- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-14, Decisions): "Retain `LastTurn` as a minimal stub carrying only `mark` and `result.status` (`TurnDone`/`TurnFailed`/`TurnInterrupted`), stripping all report payload fields..." — bearing: constrains
- 261214-bug-reattach-premature-child-turn-done (2026-12-14, Result): "One candidate is a replayed boundary that belongs to an inner harness sub-turn (`boundary == true`), which this ticket deliberately leaves settling." — bearing: constrains
- 579c18ff22 (2026-12-14, commit): "Immediate stop: stopsAtToolBoundary (explicit self ws/compact, triggerPath manual, target nil, harness without ItemInterrupt, hosted non-durable ws-managed) ends the turn at the tool boundary..." — bearing: constrains
- 2cecabaa53 (2026-12-14, commit): "conv.replayDone settled any child with rec.TurnOpen && !c.turn as TurnDone with an empty reply, even when the replay was complete (!lost) and showed no TurnStart/TurnEnd boundary for the open turn" — bearing: constrains
- fe6e7e0fd3 (2026-12-14, commit): "Review (lite + perf) found the !lost && !boundary branch unreachable on the sole rejoin entry: startConvWithCursor (runner_conversation.go:397-402) sets c.turn=true for a held child with TurnOpen..." — bearing: constrains
- a6b8773d51 (2026-12-02, commit): "Resolves both Important review followups from 9c4b4c522 develop sweep: veal-dinginess-ipod (TurnInterrupted -> existing failed lifecycle event, T0, no schema change)" — bearing: constrains
- f22379c012 (2026-11-26, commit): "finishedIdleChild is evaluated at letGo (after finishLine/persistSeq) and at replayDone (after the ring replay), never on the persisted record alone." — bearing: constrains
- 8f9f1fa667 (2026-11-19, commit): "Requiring c.summaryReason != wslive.TurnAborted at runner_events.go:274 ensures cancelled compactions fail cleanly without queueing a restore note or starting a resume turn." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/{runner_events,runner_conv,runner_reattach,runner_events_process,runner_acp_recovery,spawn,compaction_*}.go and wsagent tests |
| scope.surface | internal | unexported conv settlement and replayBoundary logic in package wsagent |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/{worker_rejoin_open_turn_test,compaction_hardcap_test,standalone_compaction_interrupt_test,worker_rejoin_test,acp_recovery_test}.go |
| complexity.reuse_points | confirmed | wslive.TurnAborted across 5 mappers, wsagent.TurnInterrupted in spawn.go:34, c.summaryReason in runner_events.go:266, c.replayBoundary and c.replayTurnError in runner_conv.go:479-489, c.consumeCompactCut in compaction_turn_cut.go:158-169 |
| complexity.side_effect_risk | moderate | modifies live finishEndedTurn, endTurn, and 3 replay paths interacting with compaction continuations and post-261214 auto-mail |
| risk.correctness | high | must distinguish genuine TurnAborted from owned cut/hardInt continuations and recognize replayed owned continuation cuts from persisted PendingCompaction/compactResume evidence and restart them instead of settling |
| risk.fit | moderate | lands on unlanded 261214-refactor-retire-turn-done-report-contract-and-unify-mail TurnResult and unified auto-mail contract |
| risk.test | moderate | requires deterministic regression tests under TestTestwaitRatchet for live aborts, Stage-2/cut continuations, 3 replay paths, and replayed owned continuation cuts |
| risk.security_or_contract | moderate | preserves T0 compatibility, existing TurnInterrupted contract, owned compaction continuations, and post-261214 TurnResult/auto-mail contract |

## Phases

### Phase 1: Settle Aborted Turns (`TurnAborted`) as `TurnInterrupted` and Resume Replayed Owned Continuation Cuts

1. **Introduce shared settlement classification and align `c.reply` preservation (`(4170)=a`):**
   - Extract a single helper (e.g., classifying `(turnErr, turnReason)` -> `(status, errText)`) shared by live `finishEndedTurn` (`runner_events.go:755-796`) and the quiet-replay settlement paths (`replayDone`, `processExitedWithoutRecovery`, `handleACPDeadSession`):
     - When `turnErr != ""` -> `(TurnFailed, turnErr)`.
     - Else when `turnReason == wslive.TurnAborted` (and not a daemon-owned compaction cut/hard-cap continuation) -> `(TurnInterrupted, "turn aborted")`.
     - Else -> `(TurnDone, "")`.
   - Pass the helper the turn reason captured when `endTurn` ran, not `c.summaryReason` read inside `finishEndedTurn`: the quota-failover `afterRotation` callback (`runner_events.go:722-729`) calls `finishEndedTurn` after `handle` has already cleared `c.summaryReason` (`runner_events.go:270`).
   - Ensure live `finishEndedTurn` does not settle `TurnInterrupted` on daemon-owned continuation cuts (`cut` / `hardInt` with `c.compactContinueAtIdle` or pending `resume` rotation), while settling genuine user/system aborts (`TurnAborted`, `TurnError == ""`) as `TurnInterrupted` and updating `c.lastErr` (`State.Error`) cleanly.
   - Align `c.reply` preservation on `TurnInterrupted` alongside `TurnDone` and `TurnFailed` in `TurnResult` / post-`261214` turn-end auto-mail construction (`spawn.go:298-300` counterpart), keeping `"(no final message)"` restricted to empty `TurnDone` so empty `TurnInterrupted` delivers `[subagent ...] turn interrupted: turn aborted` cleanly and non-empty `c.reply` preserves the partial reply. This includes the daemon-exited `interrupted()` path (`spawn.go:527-543`).

2. **Propagate `replayTurnReason` and resume replayed owned continuation cuts:**
   - Add `replayTurnReason string` alongside `replayTurnError` on `conv` (`runner_conv.go:478-489`), populate it in `endTurn` when `c.replaying && c.rec.Parent != nil` (`runner_events.go:678-680`), clear it in `beginTurn` (`runner_events.go:587`) and replay teardown (`spawn.go:541`, `replayDone`, `handleACPDeadSession`), and route `replayDone` (`runner_reattach.go:408-414`), `processExitedWithoutRecovery` (`runner_events_process.go:56-62`), and `handleACPDeadSession` (`runner_acp_recovery.go:58-65`) through the shared classification helper.
   - Implement `(4351)=a` in `replayDone`: after `reconcileCompactionReplay`, when the replayed task-turn `TurnEnd` is an owned continuation cut recognized from persisted `rec.PendingCompaction` / `compactResume` evidence, restart the owned continuation through the existing path for its persisted stage and keep the child turn open: `RestoreCompaction` for `running`/`completed`; for `queued`, the `compactPending` that `startConvWithCursor` already rebuilt (no second `restorePendingCompaction`). Do not settle and send no parent auto-mail. Keep it open only while the continuation is actually queued or the holder's compaction is still running, so the child never waits for a `TurnEnd` that cannot come. Without persisted evidence (Stage-2 `hardInt`), and in the dead-holder paths (`processExitedWithoutRecovery`, `handleACPDeadSession`), route through the shared classification (`TurnInterrupted`). Leave `replayBoundary` latching (`runner_events.go:208,218`) and the defensive `!lost && !boundary` guard (`runner_reattach.go:395-408`) unchanged (`(4350)`).

3. **Verification:**
   - Run `internal/wsagent` race suite via `ws/exec.locked` (check `ws/config.get` for `exec.lock_profiles`; omit `profile` to run locally when none is configured):
     ```bash
     go test -race -count=1 ./internal/wsagent/...
     ```
   - Run static guards and vet via `ws/exec.shell`:
     ```bash
     env -u WS_MCP_NAMESPACE go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil
     go vet ./...
     GOOS=windows go vet ./...
     ```
   - Add targeted unit/regression tests (following `rule.unified-test-wait-criteria` with `wstestutil.Wait*` / fake clock; zero raw `time.Sleep`/`time.After`):
     1. **Live `TurnAborted` -> `TurnInterrupted` across mapper outputs:** child turns ending with `Event{TurnEnd: true, TurnReason: wslive.TurnAborted}` (empty `TurnError`) settle as `TurnInterrupted` with non-empty default error (`"turn aborted"`), preserve accumulated `c.reply` in `TurnResult.Message` and parent auto-mail, omit `"(no final message)"` when `c.reply == ""`, and still settle as `TurnFailed` when `TurnError != ""`.
     2. **Compaction cut / Stage-2 hard-cap vs external interrupt:** owned `cut` and Stage-2 `hardInt` continuations rotate and resume without premature `TurnInterrupted` settlement/auto-mail, while an external interrupt clearing `compactHardInterrupt` settles `TurnInterrupted`.
     3. **Quiet replay `TurnAborted` settlement across all 3 rejoin paths:** `replayDone`, `processExitedWithoutRecovery`, and `handleACPDeadSession` settle replayed `TurnAborted` (`TurnError == ""`) as `TurnInterrupted` with default error and preserved `c.reply` (never `TurnDone`), and `beginTurn` clears `replayTurnReason` between replayed turns; the daemon-exited `interrupted()` path carries the replayed partial `c.reply`.
     4. **Replayed owned continuation cut (`(4351)=a`):** if a rejoin replay's last task-turn `TurnEnd` is an owned compaction cut and persisted `PendingCompaction`/`compactResume` evidence exists, the continuation restarts through its stage's path and the child turn stays open: `RestoreCompaction` for `running`/`completed`, and for `queued` a real compaction via `compactPending` rather than a bare restore note. No parent auto-mail is sent: no `TurnDone` `"(no final message)"` and no `TurnInterrupted`. The same replay settles `TurnInterrupted` when persisted evidence is missing (Stage-2 `hardInt`) or the holder is dead (`processExitedWithoutRecovery` / `handleACPDeadSession`).

### Result (ad178a6f3e68) - 2026-12-17

- Clean child aborts now settle as `TurnInterrupted` with `turn aborted` in live execution and all three replay exits. Provider errors retain `TurnFailed`. `finishTurnSettlement` preserves partial replies for interrupted turns, including daemon exit, so the existing `childMailBody` renders them through the normal `OwnedTurn` path. The current rotation callback calls `endTurn` directly.
- Live rejoin reconciles persisted compaction evidence before settlement. A queued cut runs the actual compactor even with no post-cut dialog delta. Running or completed compactions use the existing continuation path. Replay keeps the task outcome across the command turn for failed recovery. The replay boundary and no-boundary guards are unchanged. T0, with no new persisted fields.
- Accepted crash window from (4351). If a queued resume is persisted and the daemon crashes before processing a user or parent interrupt, replay can resume that work. Only the old daemon's memory recorded whether it issued the cut.
- Focused abort, compaction, holder restart, watchdog, Werk and mail regressions passed. The initial race run hit the 10-minute timeout and exposed stale expectations in three tests. After updating those assertions, `env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout 30m -parallel 8 ./internal/wsagent/...` passed in 569.750s. Both `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passed, as did `go vet ./...`, `GOOS=windows go vet ./...`, formatting and whitespace checks. Final verification emitted zero warnings.
- The lead requested independent four-lens review before closure. The ticket remains in `ready/` for that review.

#### Edition (0193e2239cec) - 2026-12-17

- ABORT-01 through ABORT-04. Interrupting a recovered native command now settles the open child once with its partial reply. Direct Stop fails the turn and covers outstanding sends. A queued cut can be acknowledged on either side of replay completion. Older compaction failures cannot invalidate the request. Accepting the continuation advances the replay boundary and clears the handoff together, preserving the task start time and send mark across a second restart. The accepted (4351) window is unchanged.
- ABORT-M1 through ABORT-M3. Documented both ways to recognize a replayed command and covered automatic zero-delta compaction and duplicate watchdog expiry during an active command.
- Fourteen focused race tests passed, including cancellation, parking and independent account-slot rotation. Both static guards, native and Windows vet, gofmt and whitespace checks passed. Full race verification remains blocked. After the initial run exposed a rotation regression and a premature parking assertion, the corrected runs hit Apple Git subprocess crashes, a foreign-session migration fixture failure and a timeout in the checkout fixture's Git initialization. All seven affected tests from those runs passed together with `-race -parallel 1`. No Go data race was reported.

#### Edition (04b8bc17ffba) - 2026-12-17

- ABORT-01 and ABORT-M4. A held Agy worker keeps the original task open with its start time and send mark through native command dispatch and continuation acceptance. Held ACP tests cover Interrupt, Stop and successful restore. A synchronized input log survives holder teardown and verifies that cancellation writes only the task and `/compact` on both Agy and Claude.
- ABORT-02 and ABORT-03. A mapped provider error revokes a queued task resume on either side of replay completion. Independent account-slot rotation remains covered. If the persisted holder cursor lags the accepted continuation, buffered events through `TurnStartSeq` cannot start, answer or end that task. The next real reply settles once.
- ABORT-05. Clean holder EOF after `CompactEnd` and before command completion retires the handoff and fails the open task once with its partial reply. Tests check parent mail, Wait, send coverage, watchdog idempotence and parking. T0 and the accepted (4351) crash window remain unchanged.
- The six focused race tests passed in 21.933s. With only Apple Git installed, `env -u WS_MCP_NAMESPACE go test -race -count=1 -timeout 30m -parallel 2 ./internal/wsagent/...` passed in 727.003s. Both static guards, native and Windows vet, gofmt and whitespace checks passed with zero warnings. The ticket remains in `ready/` for independent lead review.

#### Edition (d3206a5b90eb) - 2026-12-17

- ABORT-06. A second graceful restart during Agy `/compact` now matches the outstanding ACP prompt using the running command's `AfterSeq`, including the cancellation line when dispatch precedes `LineEnd`. The reportable task retains its own boundary. Bare and usage-prefixed responses disarm the watchdog, send one restore and produce one final success. Existing fields preserve T0.
- ABORT-M5 and ABORT-M6. The fake clock advances before rejoin to expose timestamp rewrites. A buffered final reply at `TurnStartSeq` with `Replay=false` stays out of the later result and parent mail.
- The first broad race run timed out starting Git during idle-nudge fixture setup. That test passed alone. The serial race selection passed in 184.533s and the full non-race wsagent suite passed in 373.076s. Both static guards, native and Windows wsagent vet, gofmt and whitespace checks passed with zero warnings.


## Resolution (2026-12-17)

Landed turn_aborted/interrupted settlement and replay-boundary fixes through d3206a5b90eb (Edition 94b765f816ad); R1-R3 full 4-lens review cleared ABORT-01..06 and M1..M6 with T0 intact; R3 edge-case ABORT-07 deferred as tracked follow-up per pref.lead-cut-codex-edgecase-loops.
