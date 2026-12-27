---
title: "보류 사유가 후속 턴 없이 풀리면 워커의 최종 결과가 사라지는 다른 경로 점검"
blocked-by:
  - 261226-bug-worker-final-result-lost-before-child-checkpoint
related:
  261226-bug-worker-final-result-lost-before-child-checkpoint: "fixes the observed order; this ticket was split out of it and checks the corrected scan"
  261226-bug-claude-reload-ws-tool-loss-recovery: "adds another holding source with its own delivery rules"
  261217-bug-wsagent-nonreportable-compaction-holding-drops-parent-mail: "earlier audit of the same clauses for compaction work"
---

# Holding sources that clear without waking the worker drop its final result

## Background

When a worker's turn ends while something still holds it, the result is treated as
interim: no mail, and the reply is discarded. This is correct only if the source later
starts another turn. If it clears silently, the worker is idle, nothing is queued, and
its parent never hears from it.

`261226-bug-worker-final-result-lost-before-child-checkpoint` fixes one such case. The
candidates below come from reading `develop` at `1c6c1ebaf3`. None is reproduced yet.
Paths are under `agents-plugin-tool/internal/wsagent/`.

- **Background task ends without a follow-up turn.** `bgTasks` holds the worker, then the
  grace timer, whose expiry only refreshes the flags (`runner_conv.go:1328`). `(4039)` in
  `261214-refactor-retire-turn-done-report-contract-and-unify-mail` rejected a fallback
  report here on purpose.
- **Child mail routed past the parent.** Quota routing sends the child's mail to an
  ancestor, so the parent's hold clears at the checkpoint with no mail for it.
- **Child closed after an interim result.** `notifyAbnormalExit`
  (`runner_finish_close.go:94`) sends no notice when the child has no open turn and no
  unsettled send, even if the child was itself still holding.
- **Stale mail signal or peek error.** `mailSignalHolds` (`spawn.go:796`) holds, then an
  empty drain clears it (`runner_conv_input.go:98`).
- **Steered child that failed its checkpoint** (added 2026-12-27, from the review of the first
  ticket). A durable child that has reported is excused even if it accepted mail as a steer
  (`DurableSteers`, `spawn.go:862`). If its checkpoint write failed and the parent steered it
  during the replayed turn, the parent's final can go out too early and a second one can
  follow. This breaks the rule that queued input still holds.

## Decisions

- **(8336) [technical, auto-confirmed]** Check every holding source for this dead end: a
  source that suppresses a worker's final result and then clears without any mail, report
  or prompt that starts another turn.
  - Rejected: fixing only the observed order and assuming that the other sources are
    safe. None of them has a recovery.

## Constraints

- **Compatibility:** T0 against `v0.56.2`.
- **Tests:** use causal barriers, no sleeps. Run targeted `-race` on the touched tests
  only, never the unfiltered package.

## Phases

### Phase 1: Check the other holding sources for the same loss

1. List every source that can make a worker's settlement interim
   (`cheapHoldingSourcesLocked`, the child scan, exec jobs, the mail signal, and any
   other input of `refreshHolding`).
2. For each source, show what starts the worker's next turn after the source clears.
   Include the endings without mail: a background job that exits without a notification,
   a child that is closed, interrupted or deleted, and a child whose mail was refused or
   routed elsewhere.
3. Add a test for every source where nothing starts that turn, and fix it if the fix
   stays inside the holding and settlement code.
4. **Stop condition:** if a fix would need to keep a suppressed result and send it later,
   stop and report the case with its options. `f91678a543` and `(4039)` removed that
   behavior on purpose, so bringing it back needs a decision.

**Verification**

- `### Result` has the list of sources, each with its wake path or its test.
- Each fixed source has a test that fails before the fix.
