---
title: "자식의 턴 저장보다 먼저 끝난 워커의 최종 결과가 사라지는 문제"
related:
  261216-bug-v0559-ci-run3-typed-nil-crash-test-budgets-and-ubuntu-shard: "met the same ordering in a test fixture and added a test barrier only; kept mail admission before the checkpoint"
  261226-bug-claude-reload-ws-tool-loss-recovery: "adds a held-result entry as a new holding source on the same settlement code; should start after this lands"
  261226-bug-reload-worker-turn-recovery-and-gotmpdir-scrub: "edits neighboring runner files, no contract dependency; whichever lands second re-reads the cited lines"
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

**Origin (from history, not bisected).** `e7a384dfcc` moved mail admission before the
checkpoint. `f91678a543` had already removed `releaseHeld`, which kept a suppressed
result and could publish it later.

## Decisions

- **(8334) [technical, auto-confirmed]** Keep the order "admit the mail, then
  checkpoint the turn". Stop counting a child as active for its own `TurnOpen` or
  unsettled send once its terminal mail for that turn is admitted.
  - Rejected: checkpoint first. A crash between the two steps would then close the
    turn with no mail, which is the loss that the admission order prevents.
  - Rejected: a barrier such as `h.settledLoop(child)` in the test. It hides the loss.
- **(8335) [technical, auto-confirmed]** The "already reported" state is in memory
  only and belongs to one settlement attempt. A new turn of the same child counts as
  active again at once. After a daemon restart between admission and checkpoint, the
  path that finds the mail already admitted sets the state again.
  - Rejected: a new record field. The durable admission witness already carries the
    fact, so T0 holds with no store change.
- **(8336) [technical, auto-confirmed]** After the fix, check every other holding
  source for the same dead end: a source that suppresses a worker's final result and
  then clears without any mail, report or prompt that starts another turn.
  - Rejected: fixing only the observed order and assuming that the other sources are
    safe. Step 6 has no recovery for any of them.

## Constraints

- **Compatibility:** T0 against `v0.56.2`. No record, mail, MCP or manifest change.
- **Interim results stay suppressed while a child really works.** A child with a
  running turn, a pending approval, queued input, live background work or an
  unfinished recovery still holds its parent.
- **One mail per result.** Neither the parent nor the lead may receive a result twice,
  also across a restart.
- **Tests:** use causal barriers, no sleeps. Run targeted `-race` on the touched tests
  only, never the unfiltered package.

## Phases

### Phase 1: Do not let a child that has already reported suppress its parent's final result

1. Record on the child's conversation, under its lock, which settlement attempt has
   had its terminal mail admitted. Set it after the admission succeeds and before the
   parent is woken (`child_mail.go`, `admitChildMail`), for keyed turn mail only.
2. Set the same state in the branch of `finishTurnSettlement` that finds the mail
   already admitted, just above `spawn.go:551`.
3. In the scan that decides whether a child is active (`spawn.go`,
   `residentWorkCachedLocked`), ignore `TurnOpen` and the unsettled send of that
   attempt. Every other reason still counts.
4. Clear the state when the turn is published, and never apply it to a later turn.

**Verification**

- C's record write is held until W's final turn has settled: the lead gets W's final
  result exactly once.
- C's record write fails once and succeeds on the heartbeat retry: same result, and C's
  mail is not sent twice.
- C starts a new turn right after its mail is admitted and before its checkpoint: W is
  still held.
- C has admitted its mail but still has another active reason, for example a live exec
  job or a queued input: W is still held.
- A restart between admission and checkpoint, with W finishing before C's retry: W's
  result arrives exactly once.
- With two children, one reported and one still working: W's result stays interim until
  the second one reports.
- The first two cases fail on the code before the fix.
- `TestNonCollectionWorkerSupersedesInterimOnSingleChildReport` and
  `TestWorkerWithSiblingsHoldsInterimOnFirstChildReport` stay as they are and pass
  under repetition.

### Phase 2: Check the other holding sources for the same loss

Depends on Phase 1, because the check runs against the corrected scan.

1. List every source that can make a worker's settlement interim
   (`cheapHoldingSourcesLocked`, the child scan, background shells, and any other input
   of `refreshHolding`).
2. For each source, show what starts the worker's next turn after the source clears.
   Include the endings without mail: a background job that exits without a
   notification, a child that is closed, interrupted or deleted, and a child whose
   mail was refused.
3. Add a test for every source where nothing starts that turn, and fix it if the fix
   stays inside the holding and settlement code.
4. **Stop condition:** if a fix would need to keep a suppressed result and send it
   later, stop and report the case with its options. `f91678a543` removed that
   behavior on purpose, so bringing it back needs a decision.

**Verification**

- `### Result` has the list of sources, each with its wake path or its test.
- Each fixed source has a test that fails before the fix.
