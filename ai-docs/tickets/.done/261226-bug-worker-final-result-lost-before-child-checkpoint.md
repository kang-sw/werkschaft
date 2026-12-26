---
title: "자식의 턴 저장보다 먼저 끝난 워커의 최종 결과가 사라지는 문제"
related:
  261216-bug-v0559-ci-run3-typed-nil-crash-test-budgets-and-ubuntu-shard: "met the same ordering in a test fixture and added a test barrier only; kept mail admission before the checkpoint"
  261226-bug-claude-reload-ws-tool-loss-recovery: "adds a held-result entry as a new holding source on the same settlement code; should start after this lands (see Constraints)"
  261226-bug-holding-sources-drop-final-result-without-wake: "split out of this ticket: checks the other holding sources for the same dead end"
  261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub: "edits neighboring runner files, no contract dependency; whichever lands second re-reads the cited lines"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: afe30c5f700d342a
promoted: 2026-12-26
completed: 2026-12-27
---

# Worker final result is lost when its last turn ends before a child's turn is checkpointed

## Background

A worker (W) that waits for a child (C) can lose its final result for good. The
lead gets no mail, W is idle and not holding, and nothing is queued that could
retry. W looks finished but never reported.

Paths are under `agents-plugin-tool/internal/wsagent/`. Citations were taken on
`develop` at `d449254716`.

1. W's first turn ends while C is open, so it is settled as interim. This is
   intended.
2. C's turn ends. `finishTurnSettlement` admits C's mail (`spawn.go:551`) before it
   checkpoints C's turn (`spawn.go:569`, then `durable_settle.go:150` writes and
   `:177` publishes). The admission wakes W at once (`child_mail.go:141`).
3. W reads the mail and starts its second turn. C still has `TurnOpen=true`.
4. W's second turn ends before C's checkpoint is published. `refreshHolding` scans
   the children (`spawn.go:707`), and C counts as active because of `TurnOpen`
   (`spawn.go:852`), so W is holding.
5. `spawn.go:471` therefore settles W's final turn as interim too: no mail,
   `LastTurn=nil` (`spawn.go:1046`), and the reply is cleared (`spawn.go:590`).
6. C's checkpoint is published and wakes W (`spawn.go:632`, `spawnC`).
   `runner_conv.go:1270` only clears the holding state. Nothing sends the suppressed
   result again, and C has no further mail that would wake W.

**How often.** Normally rare, because W's whole model turn has to finish inside C's
record write. The window is much wider when that write fails: C stays open until the
heartbeat retry (30 s by default, `wslive/snapshot.go:90`), and a W that finishes in
that time loses its result.

**Evidence (2026-12-26).** With the order forced by causal barriers on unmodified
product code, the result was lost in 10 of 10 runs, 5 with C's write held and 5 with
C's write failing once. With C's checkpoint first, 5 of 5 runs passed. Unforced,
`TestNonCollectionWorkerSupersedesInterimOnSingleChildReport` passed 50 of 50 runs.
That test had timed out once after 60 s under load. The symptom matches, but that run
recorded no worker state, so the link is inferred.

**Origin (from history, not bisected).** `865744857b` (2026-12-15) moved mail admission
before the checkpoint, on top of the admission seam added by `e7a384dfcc`.
`f91678a543` (2026-12-14) had already removed `releaseHeld`, which kept a suppressed
result and could publish it later.

## Decisions

- **(8334) [technical, auto-confirmed]** Keep the order "admit the mail, then
  checkpoint the turn". Stop counting a child as active for its own `TurnOpen` or
  unsettled send once its terminal mail for that turn is admitted.
  - Rejected: checkpoint first. A crash between the two steps would then close the
    turn with no mail, which is the loss that the admission order prevents.
  - Rejected: a barrier such as `h.settledLoop(child)` in the test. It hides the loss.
- **(8335) [technical, auto-confirmed]** The "already reported" state is in memory only
  and names one turn, by the same identity as the admission key (`childSettlementKey`,
  `spawn.go:1074`) plus the send mark that the turn covers.
  - It outlives a failed checkpoint. Each retry creates a new `settlementAttempt`
    (`spawn.go:462`), so a state tied to one attempt would be lost during the 30 s that
    matter most.
  - The scan compares the identity with the record's current turn, so a leftover state
    cannot excuse a later turn. A send above the mark counts as active at once.
  - After a daemon restart it is derived again from the durable admission witness when
    the child's record is loaded, before the child is visible to its parent. Setting it
    only when the child settles again is too late: a parent that finishes before that
    still sees `TurnOpen`.
  - Rejected: a new record field. The witness already carries the fact, so T0 holds with
    no store change.
- **(8337) [technical, auto-confirmed]** Do not set the state while the child is an
  unmailed member of a collection. Quota routing can send its mail past the collecting
  parent, and the group is then discharged only after the checkpoint
  (`spawn.go:607-616`). Until then a sibling's mail is held back and invisible to the
  parent, so excusing this child could release the parent before it reads that mail.
  - Rejected: excusing every admitted child regardless of its collection.
- **(8338) [technical, auto-confirmed]** When the scan excuses a child, the parent also
  peeks its own mailbox, even if no wake signal is pending, and holds if mail is waiting.
  The state is set before the parent is woken. Without the peek, an unrelated parent turn
  that ends between those two steps would go out as final before the child's mail is read.
  A peek error without a pending signal does not hold, because nothing would wake the
  parent afterwards.
  - Rejected: waking the parent first and setting the state afterwards. The loss window
    would become smaller but stay open.
- **(8339) [technical, auto-confirmed]** `notifyAbnormalExit`
  (`runner_finish_close.go:94`) treats a reported turn as settled. The parent can now
  finish inside the window, so closing the child there would otherwise wake it with a
  false "exited before normal settlement" notice and cause a second final mail.
  - Rejected: leaving it unchanged, because only this fix makes the case matter.
- **(8340) [technical, auto-confirmed]** The check of the other holding sources is a
  separate ticket:
  `261226-bug-holding-sources-drop-final-result-without-wake`. It is an open-ended
  search with a stop condition, and it must not delay this fix or the tickets that wait
  for it.
  - Rejected: a second phase here.

## Constraints

- **Compatibility:** T0 against `v0.56.2`. No record, mail, MCP or manifest change.
- **Interim results stay suppressed while a child really works.** A child with an
  unreported turn, a pending approval, queued input, live background work or an
  unfinished recovery still holds its parent. A restarted durable child that replays a
  turn whose mail is already admitted does not: that replay sends nothing new.
- **One mail per result.** Neither the parent nor the lead may receive a result twice,
  also across a restart.
- **No stored result.** `(4039)` in
  `261214-refactor-retire-turn-done-report-contract-and-unify-mail` keeps no suppressed
  result for later delivery. This fix does not bring that back.
- **Unchanged readers:** the idle stop (`idleNow` through `keepsAwakeLocked`), parking and
  the superseded-Core guards (`supersededHolding`) do not use this scan. Do not change
  them. An open activity segment still counts for the parent's active time until the
  child's checkpoint.
- **Locks:** set and read the state under the child's `c.mu`. Never take `r.mu` or do
  mailbox I/O while holding it.
- **Accepted remainder:** the state is set right after the admission returns. A parent
  could still lose its result only if it reads the mail and finishes its whole model turn
  between those two steps.
- **Order with `261226-bug-claude-reload-ws-tool-loss-recovery`:** a child that holds its
  result has admitted no mail, so it gets no reported state and keeps holding its parent.
  - If that ticket lands second, it re-reads `admitChildMail`, the settlement branches at
    `spawn.go:471-489` and `:533-554`, `residentWorkCachedLocked`, and the end of
    `refreshHolding`. Its delivery also admits mail before it clears its entry, so it has
    the same window and must use this state there.
  - If this ticket lands second, re-read `cheapHoldingSourcesLocked`, the interim decision
    at `spawn.go:471-489`, `reconcileChildAdmissions` and that ticket's delivery path.
- **Tests:** use causal barriers, no sleeps. Run targeted `-race` on the touched tests
  only, never the unfiltered package.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 865744857b (2026-12-15, commit): "The production mailbox witness must survive a failed record write. Keep the original turn and reply available" — bearing: constrains
- e7a384dfcc (2026-12-15, commit): "Keys use child ReplyID/OpenGen and persisted durable or turn-start identity; finalization is best effort only after caller checkpoint." — bearing: supports
- 69df18c8e6 (2026-12-14, commit): "Done turns with c.holding suppress child mail without retaining a suppressed body" — bearing: constrains
- 261217-bug-wsagent-nonreportable-compaction-holding-drops-parent-mail (2026-12-17, Decisions): "interim suppression was intended only when future report-producing or resuming work will wake `c`" — bearing: supports
- 3ea75c91a5 (2026-12-21, commit): "ActivityStartedAt never contributes to broad." — bearing: constrains
- 7cb7814f22 (2026-12-15, commit): "Enqueued publishes release readiness and records one atomic hold owner under store lock." — bearing: constrains
- 4a408d97bd (2026-12-16, commit): "preserves production mail admission before the child checkpoint. A longer timeout cannot recover a parent turn" — bearing: supports
- 17685cdafb (2026-12-26, commit): "Ordinary holding, holdingShell, holdingGenuine and the union segment are unchanged" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | child_mail.go, spawn.go, runner_conv.go, runner_conversation.go, runner_finish_close.go under agents-plugin-tool/internal/wsagent |
| scope.surface | internal | all symbols are unexported in package wsagent |
| scope.new_public_symbol | no | state is a private conv field |
| scope.new_type_contract | no | no record, mail or wire change (8335) |
| scope.test_surface | existing | children_test.go:1179, :1239; child_mail_admission_test.go:129, :169; agent_tools_test.go:153; agent_collection_quota_test.go |
| complexity.reuse_points | confirmed | childSettlementKey spawn.go:1074; HasAdmission wsmailbox/remote_admission.go:72; PeekMailSenders mcp/lead_mail.go:304; onPersistRecord test hook |
| complexity.side_effect_risk | high | the child scan is shared by parent holding, board idle and active time |
| risk.correctness | high | releasing too early sends an interim result as final; too late loses the final result |
| risk.fit | low | extends the existing resident-work predicate and admission seam |
| risk.test | moderate | needs held and failed record writes plus a restart between admission and checkpoint |
| risk.security_or_contract | low | T0, in-memory only, no new surface |

## Phases

### Phase 1: Do not let a child that has already reported suppress its parent's final result

1. **State.** Add the reported state (8335) to the child's conversation, under its lock.
2. **Set it** for turn mail that carries a settlement key, subject to (8337):
   - in `admitChildMail`, after the admission succeeds and before any wake. This includes
     an admission that was not fresh, which is what a retry and a restart see. It also
     applies when the callback transport is used instead of the store;
   - in the branch of `finishTurnSettlement` that finds the mail already admitted
     (`spawn.go:544`);
   - when a record is loaded with an open or durable turn whose key has an admission
     witness (`runner_conversation.go`, before the conversation is registered). Use
     `TurnMark` as the mark. If the lookup fails, leave the state unset.
3. **Scan.** In `residentWorkCachedLocked`, ignore `TurnOpen` and sends up to the mark
   while the state matches the current turn. Every other reason still counts.
4. **Peek.** Add the mailbox check from (8338) to `refreshHolding`, outside both locks.
   It runs only when the scan excused a child and nothing else holds.
5. **Close.** Apply (8339).
6. **Clear** the state when the turn is published.

**Verification**

- C's record write is held until W's final turn has settled: the lead gets W's final
  result exactly once.
- C's record write fails once and succeeds on the heartbeat retry: same result, and C's
  mail is not sent twice. W may finish before or after the failed attempt returns.
- The two cases above fail on the code before the fix.
- C receives a new message after its mail is admitted and before its checkpoint: W is
  still held.
- C has admitted its mail but still has another active reason, for example a live exec
  job or a queued input: W is still held.
- W's unrelated turn ends after C's state is set but before W is woken: that turn stays
  interim, W reads C's mail, and the lead gets only the final result.
- Restart between admission and checkpoint, with the production mail store. W finishes
  while C's startup settlement is still blocked: W's result arrives exactly once and C's
  mail is not repeated.
- Two children, one reported and one still working: W's result stays interim until the
  second one reports.
- A collection of two children where one child's mail is held and the other's was routed
  past W: W stays held until the group is released.
- C is closed after its mail is admitted and before its checkpoint: W gets no
  abnormal-exit notice. A child closed before it reports still causes one.
- A turn started after the checkpoint counts as active again.
- `TestNonCollectionWorkerSupersedesInterimOnSingleChildReport`,
  `TestWorkerWithSiblingsHoldsInterimOnFirstChildReport` and their durable variants stay
  as they are and pass under repetition.

### Result (1a67e66020) - 2026-12-27

A child whose terminal mail is already admitted no longer holds its parent for that
turn, so the parent's final result goes out even when the child's checkpoint is late
or fails. Commits: `d096d8cb5f` (tests first), `1a67e66020` (fix).

**What landed** (`agents-plugin-tool/internal/wsagent/`)

- `reported_turn.go` (new) holds the in-memory state: the settlement key, the send mark
  and a closed flag. It is set after admission and before the wake, also when the
  admission was not fresh, restored from the admission witness when a record is loaded,
  and cleared when the turn is published. An unmailed collection member never gets it.
- `spawn.go`: the child scan ignores `TurnOpen` and sends up to the mark while the state
  matches the current turn. When it excused a child and nothing else holds,
  `refreshHolding` peeks the parent's mailbox.
- `runner_finish_close.go`: a reported turn counts as settled for the abnormal-exit
  notice. A newer unanswered send still causes the notice.
- No record, mail, MCP or manifest change (T0).

**Decisions during the work**

- `closeIf` and `closeDurableIf` changed too, beyond the files this ticket names.
  Closing increments `OpenGen`, which is part of the settlement key, before
  `finishClose` asks for the notice. Both now sample the match in the same `c.mu` hold
  that marks the conversation closed.
- `closeDeadAtStart` (`dead_binding.go`) builds its own conversation and needs the same
  restore as a normal record load.

**Verification**

- On the base code four tests fail: checkpoint held, checkpoint fails once, restart
  before the checkpoint, closed before the checkpoint. They pass with the fix. The other
  `TestReportedChild*` tests are guards that pass on both.
- `-race -count=5` on `TestReportedChild*` and the two existing interim tests: pass
  (Linux). `go vet` for darwin and windows, the test-wait ratchet, the Windows static
  guards and `TestCommonCodeHasNoHarnessNameBranch`: pass.
- Full package on Linux: no run was fully green. The first run stopped at the fixture
  panic below after 935 passes and one failure. Two later runs had 4047 passes and one
  failed test each. The base had 4044 passes and only the four expected failures.
- FULL review (correctness, fit, test, performance, all large) over
  `a835cf8e7b..1a67e66020`: clean in one round, 16 Minor items, none fixed.

**Failures that also exist on the base**

| Failure under load | Fix | Base |
|---|---|---|
| `TestRouterExplore*`: "holder scan is not complete" | 27/2160 | 31/2160 |
| `TestPiRPCEffortRunnerSilent*`: setup wait ends with `prompts=0` | 28/3200 | 38/3200 |

- Panic "no holder gs-shard1-1": once with the fix in the first full run, twice on the
  base under load. The base stack is test code only: `piEffortFixture.onInput`
  (`pirpc_effort_fixture_test.go:355`, `:398`) calls `fakeHolders.out`
  (`lead_fake_test.go:632`) for a holder that is already gone.
- Seven other `TestPiRPC*` tests failed only with the fix in one overloaded run whose
  processes hit a 4 minute limit on both sides. With equal counts and alternating order
  they passed 64 of 64 runs each on both sides.

**Open follow-ups**

- An excused durable child does not count mail it accepted as a steer
  (`Record.DurableSteers`). If its checkpoint write failed and the parent steers it
  during the replayed turn, the parent's turn can go out as final too early, and a second
  final follows if the steer was not taken. Possible fix: count `DurableSteers` as
  resident work for a reported turn.
- Without a test: the restore in `closeDeadAtStart`, a durable child whose checkpoint
  fails in a running daemon, the peek-error rule of (8338), and a live exec job as the
  other active reason.
- The three test-fixture races above are not fixed here.
