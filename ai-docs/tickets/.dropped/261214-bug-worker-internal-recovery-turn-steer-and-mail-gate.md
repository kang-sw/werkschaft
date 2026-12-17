---
title: "워커 내부 복구 턴 메일·steer 승격 및 children.go:588 보류 메일 게이트 정리"
dropped: 2026-12-14
---

# Promote worker internal compaction recovery turns on steer and untangle children.go mail gate

## Background

Commit `7bf26afa18fd` fixed mid-turn steer blocking for **lead** post-compaction continuation turns (`agents-plugin-tool/internal/wsagent/compaction.go:1362`, clearing `compactInternalTurn` when `c.rec.Lead` is true), while deliberately keeping worker (subagent) internal recovery turns non-steerable (`TestCompactionWorkerAdvisoryContinuationRemainsInternal`, `compaction_test.go:2119-2191`) because worker `compactInternalTurn` currently couples two distinct concerns:

1. **Non-reportability:** preserving the worker's prior settled parent report (`LastTurn` / `ReportID` / `heldRes` / collection membership) by skipping `discardCollectionTurn()`, `hold(nil)`, and `rec.TurnOpen = true` in `beginTurn()` (`runner_events.go:593-604`) and skipping `settleTurn(...)` in `finishEndedTurn()` (`runner_events.go:747, 763-766`) and `processExited()` (`runner_events_process.go:147-169`).
2. **Non-steerability:** returning early from both `steer()` (`runner_inbox_steer.go:12`) and `steersMail()` (`runner_conv_input.go:173`) whenever `c.compactInternalTurn == true`.

As a result, when a worker enters a standalone compaction advisory (`sendCompactionNudge`, `compaction.go:1893-1917`; preserved as the `compactWorkerBand == 0` fallback in `e9a33d800259`) or its post-compaction continuation (`postCompact:`, `compaction.go:1332-1377`), any mid-turn `ws/mailbox.send` from its lead is queued in `rec.Mail` and delayed until the entire recovery turn ends.

Two tightly coupled worker paths compound this:
- **Secondary worker inbox steer gate (`children.go:588`):** `steerWorker()` (`children.go:577-630`) returns early whenever `len(c.rec.Mail) > 0`, blocking all worker inbox steers (user-promoted steers, exec notices, daemon system notices) while any mail remains queued in `rec.Mail`.
- **Post-advisory 429 quota slot failover (`account_slot_failover.go:162, 311-344`, `runner_events.go:710-744`):** `executeQuotaSlotFailover` propagates `internal := c.compactInternalTurn || c.idleNudge.nudgeTurn || c.idleNudge.lastTurnNonReportable` to `sendRestoredSlotContinuation`, which re-sets `c.compactInternalTurn = true` (`L337`). Failover across a standalone advisory or promoted worker recovery turn must stay consistent with the new promotion lifecycle.

## Decisions

- **Scope split from lead T0 hotfix (`(2972)=a`):** Keep the landed lead-only fix (`7bf26afa18fd`) intact and address the worker internal recovery turn steer/mail promotion (`TurnOpen`/`TurnStartSeq`/`hold`/collection-discard parent-report contract cleanup), the `children.go:588` (`len(c.rec.Mail) > 0`) secondary gate, and the post-advisory quota failover edge case together in this dedicated ticket.
- **Compatibility Tier — T0 (transparent):** All changes remain inside in-memory `wsagent` runner turn-lifecycle logic and existing `Record` fields (`TurnOpen`, `TurnStartSeq`, `TurnStartedAt`, `HeldTurn`, `Mail`, `LastTurn`). No wire protocol, MCP tool schema, or persistent store format changes.
- **Test contract boundary:** Update `TestCompactionWorkerAdvisoryContinuationRemainsInternal` (`compaction_test.go:2119-2191`) for steer-capable workers once promotion lands, while keeping non-`ItemSteer` backend deferral coverage and preserving `TestCompactionSteerCapableWorkerTurnEndAdvisory` (`compaction_test.go:924`) for unpromoted advisory turns (prior `rec.LastTurn` remains intact when no promoting input arrives).

## Open Decision Queue

Last ID: (3977)

- (3975) [open] [policy] Which incoming inputs should promote a worker's `compactInternalTurn` into a reportable turn?
  - Context: Promoting a worker internal turn discards prior collection state and opens a new reportable turn (`TurnOpen = true`, `hold(nil)`, replacing `LastTurn` on settle).
  - Options:
    - a) Genuine external inputs only — lead/peer mail (`mailChanged`/`steerMail`) and user-promoted inbox steers — keeping routine exec/daemon system notices queued until turn end unless the turn is already reportable.
    - b) Any input admitted through `steerMail` or `steerWorker` (including exec and daemon system notices) promotes the internal turn.
  - Recommendation: a — avoids unnecessarily replacing a worker's settled parent report (`LastTurn`) when only a background exec/system notice arrives during a silent standalone compaction advisory, while immediately delivering lead/user redirections.
- (3976) [open] [policy] How should `steerWorker()` (`children.go:588`) handle `len(c.rec.Mail) > 0`?
  - Context: `children.go:588` currently returns early if `len(c.rec.Mail) > 0`, blocking all worker inbox steers until `kickInput()` drains `rec.Mail` at turn end. Simply dropping the check could let inbox steers overtake queued `rec.Mail` and advance `rec.Drained` out of order.
  - Options:
    - a) Attempt `steerMail` flush first so steerable `rec.Mail` is delivered in order before inbox entries; retain the block only when undelivered `rec.Mail` cannot currently be steered (e.g., non-`ItemSteer` backend or steer busy/failed).
    - b) Remove `len(c.rec.Mail) > 0` from `children.go:588` unconditionally and allow inbox steers to overtake queued `rec.Mail`.
    - c) Keep `children.go:588` unchanged and rely solely on `compactInternalTurn` promotion to reduce how long `rec.Mail` sits queued.
  - Recommendation: a — removes the stale worker inbox deadlock whenever mail is steerable while strictly preserving FIFO causality and `rec.Drained` ordering when mail cannot be steered.
- (3977) [open] [technical] Atomic promotion on steer acceptance and pre/post-429 quota failover parity
  - Execute the reportable-turn transition (`discardCollectionTurn()`, `hold(nil)`, `rec.TurnOpen = true`, `rec.HeldTurn = nil`, `rec.TurnStartSeq`, `rec.TurnStartedAt`, `c.compactInternalTurn = false`, and `heldInternalWorker` boundary persistence) only after `admitInput` / `ctl.reports.Steer` succeeds, over mutating turn state before steer admission — prevents corrupting `LastTurn` and `TurnOpen` when a steer fails. Enforce parity in `sendRestoredSlotContinuation` (`account_slot_failover.go:315, 336-342`) and `onIdleCompactionTurnEnd` (`compaction_idle_nudge.go:128-147`) for both pre-429 promotion (`TurnOpen == true`, `compactInternalTurn == false`) and post-429 promotion on the replacement slot.

## Constraints

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Parent-report integrity:** When NO promoting input arrives during a worker's standalone compaction advisory or internal post-compaction continuation, `rec.LastTurn` / `ReportID` / collection state MUST remain untouched (matching `2c2f7eef75` and `TestCompactionSteerCapableWorkerTurnEndAdvisory`).
- **Concurrency & ordering:** Preserve `rec.Drained` monotonicity and lock discipline across `mailChanged`, `steerMail`, `steerWorker`, `beginTurn`, `endTurn`, and `processExited`.
- **Host-neutral verification (`(3909)=a`):** Never hardcode machine-specific `exec.lock_profiles` names. Use `ws/exec.shell` for targeted single-test checks and host-neutral `ws/exec.locked` (checking local `exec.lock_profiles` and omitting `profile` when none is configured) for full package `-race` runs.

## Phases

### Phase 1: Decouple worker internal-turn steerability, resolve children.go:588 gate, and verify failover parity

*(Finalize exact mechanism details after settling Open Decision Queue `(3975)`–`(3977)` before `ready/` promotion.)*

1. **Worker internal-turn promotion (`compaction.go`, `runner_process.go`, `runner_inbox_steer.go`, `runner_conv_input.go`, `runner_events.go`, `runner_events_process.go`):**
   - Decouple worker `compactInternalTurn` steer admission from non-reportability for inputs selected by `(3975)`.
   - Perform atomic promotion to a reportable turn (`discardCollectionTurn()`, `hold(nil)`, `rec.TurnOpen = true`, `rec.HeldTurn = nil`, `rec.TurnStartSeq`, `rec.TurnStartedAt`, `c.compactInternalTurn = false`, boundary update for `heldInternalWorker`) only upon accepted steer/mail admission per `(3977)`.
   - Preserve exact non-reportable settle behavior when no promoting input arrives.
2. **Worker inbox secondary gate (`children.go:588`):**
   - Implement the settled `(3976)` behavior for `len(c.rec.Mail) > 0` in `steerWorker()`.
3. **Post-advisory 429 quota failover parity (`account_slot_failover.go`, `compaction_idle_nudge.go`, `runner_events.go`):**
   - Verify both pre-429 promoted turns (`TurnOpen == true`, `compactInternalTurn == false`) and post-429 replacement-slot internal turns (still promotable on the new slot without losing failover recovery invariants).
4. **Regression tests (`compaction_test.go`, `account_slot_failover_test.go`, worker steer tests):**
   - Update `TestCompactionWorkerAdvisoryContinuationRemainsInternal` for steer-capable workers while keeping non-`ItemSteer` deferral coverage.
   - Add deterministic tests covering:
     - Worker internal recovery turn promoted by mid-turn lead mail (and settling as a reportable turn with parent report delivery).
     - Worker internal recovery turn with steer failure leaving `compactInternalTurn` / `LastTurn` uncorrupted.
     - `children.go:588` (`len(c.rec.Mail) > 0`) ordering and steer delivery per `(3976)`.
     - Post-advisory 429 quota failover before and after promotion.
   - Run targeted tests via `ws/exec.shell` and `go test -race ./internal/wsagent` via host-neutral `ws/exec.locked` (omitting `profile` unless a local `exec.lock_profiles` entry is configured).


## Resolution (2026-12-14)

Superseded by 261214-refactor-retire-turn-done-report-contract-and-unify-mail per owner decision (3979)=a to retire the turn_done report contract instead of patching worker recovery turn workarounds.
