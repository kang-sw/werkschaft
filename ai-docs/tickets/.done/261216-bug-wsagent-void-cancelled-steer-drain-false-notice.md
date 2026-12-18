---
title: 실행 중 하위 에이전트 허위 취소(cancelled) 이탈 알림 및 반복 발송 수정
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 7fa75872fce059c6
sage-review-completeness-reviewed: 7fa75872fce059c6
completed: 2026-12-17
---

# Fix false and repeated cancelled abnormal-exit notices from mid-turn steer drains

## Background

Dogfood #33 reported false and repeated `child ... exited before normal settlement (cancelled)` parent notices while the child is alive, often with live background `active_exec_jobs` (`agents-plugin-tool/internal/wsagent/agent_spawn.go:676` reports the observed job count). The incident has no attached runtime trace. The notice text is built by `abnormalExitNoticeText` in `agents-plugin-tool/internal/wsagent/runner_finish_close.go:10-21` and emitted through `notifyAbnormalExit` / `prepareAbnormalExit` at `:55-119`.

The source-backed causal chain below uses paths relative to `agents-plugin-tool/internal/wsagent/`; line references are evidence, not edit targets. Locate the accounting by searching for `voidCancelled`, `steerWorker`, `steerTaken`, `steerAnswered`, `finishEndedTurn`, `settleOrRetry`, and `publishTurn`.

1. `kickInput` is gated by `canKick`, including `!c.turn`, replay, and pending-steer guards (`runner_conv_input.go#L386-L412`); it also defers pending settlement (`runner_conv_input.go#L506-L511`), and calls `voidCancelled` at `:570-573,716-726` when no mail, queued input, or waking reports remain. `voidCancelled` (`:1119-1137`) emits `cancelled` when the inbox is empty (`wsinbox.Held` succeeds and `len(held) == 0`, `runner_conv_input.go#L1124-L1136`) and `c.sends > max(c.voided, c.settled.mark)`, advancing `c.voided` to `c.sends`.
2. While turn T runs, a `Steer: true` send increments `sends`: an exec-completion notice (`exec_seams.go:426-459`) or system mail (`runner_operations.go:320-347`). Mid-turn `steerWorker` (`children.go:505-536`) removes it through `wsinbox.DrainSteer` and sets `c.drained = covered`. It leaves `c.turnMark` unchanged until harness `UserTaken` acceptance; `SteerAnswer` handles refusal and idle wake rather than advancing coverage (`children.go#L627-L700`, `runner_events.go#L366-L379`).
3. `TurnEnd` can precede late steer confirmation; the ordering is explicitly documented at `children.go:719-724`. `finishEndedTurn` calls `settleOrRetry` (`runner_events.go:771-789`), then `publishTurn` (`spawn.go#L652-L658`) publishes the result mark supplied through `settleOrRetry` (`spawn.go#L303-L307`), which can still be the stale `c.turnMark`.
4. Late `steerTaken` updates `turnMark` without republishing settlement or kicking (`children.go#L665-L700`); `steerAnswered` invokes `unsteer + kick` when idle and not replaying (`children.go#L656-L659`). That kick, or a subsequent MCP-call end closure inbox wake (`exec_seams.go#L467-L486`), can run `kickInput` with an empty inbox and `sends > max(voided, settled.mark)`. The missing settlement coverage is misclassified as a cancelled send, producing a false abnormal-exit notice.
5. `runner_finish_close.go:110-112` intentionally does not set `abnormalCloseNotified` for `reason == "cancelled"`. Advancing `voided` already prevents a repeated idle kick at the same send count from issuing another notice. Each new uncovered exec-completion or mail send can reopen the gap.

`DrainSteer` selects only steered entries (`../wsinbox/inbox_drain.go:78-81`). The ordinary worker snapshots all sends as `covered` (`children.go:509-520`), even if other input remains held. The durable path checks for a covered prefix before advancing (`durable_steer.go:70-77`). At durable settlement, `stageDurableSettlement` requeues unaccepted steers and clears the journal entries (`durable_settle.go:9-14`, `durable_steer.go:226-244`). A receipt for a removed ID returns immediately (`durable_steer.go:206-210`).

The worker-retire path already reconciles drain coverage (`worker_rejoin.go:248-272`): the comment at `:255-256` explains avoiding spurious `voidCancelled` / Close notices, and the `min(rec.Drained, rec.Sends)` fallback at `:258-260` preserves the covered-send invariant. Ordinary turn settlement and `durable_steer.go:213-217` lack equivalent reconciliation; replay/reattach `settleOrRetry` callers such as `runner_reattach.go:422,503` also require audit.

## Decisions

- **Owner `(5303)=a` (2026-12-16) & standing dogfood autonomy directive (2026-12-16 20:53 KST, `pref.drain-first-and-dogfood-batch-triage`):** Confirmed filing and prioritizing a formal bug fix immediately after `v0.55.10`; `(5346)` and `(5347)` settled autonomously as a pure deviation/blind spot in originally agreed turn-settlement behavior (zero design/policy change).
- **Placement & compatibility tier (`(5346)`):** Standalone bug ticket `261216-bug-wsagent-void-cancelled-steer-drain-false-notice` with **T0 transparent** compatibility tier — changes are confined to internal Go turn-settlement bookkeeping under `agents-plugin-tool/internal/wsagent/` with zero MCP tool, wire, on-disk store, or manifest changes (`ai-docs/manuals/release-compatibility.md`).
- **Settlement-boundary reconciliation + per-window cancelled deduplication latch (`(5347)`):** Fold mid-turn steer-drain coverage into turn settlement across `finishEndedTurn`, `durable_steer`, and reattach/replay `settleOrRetry` callers (mirroring `worker_rejoin.go:255-266`) plus add a per-unsettled-coverage-window `cancelled` deduplication latch in `runner_finish_close.go`, preserving genuine cancellation notices once per unsettled window and preserving existing notice text verbatim.
  - *Rejected:* Notice-site suppression or rewording the existing abnormal-exit notice text (would mask genuine cancellations or break caller-visible notice string compatibility without fixing the underlying settlement-coverage mismatch across `finishEndedTurn`, `durable_steer`, and `runner_reattach`).
- **Consumed send prefix (`(5365)`, clarifies `(5347)`):** Only the contiguous prefix proven taken by the turn can advance its settlement mark. `Runner.Wait` targets all sends at call time (`spawn.go:904-911`, `children.go:923-939`). A raw drain snapshot can include held input or a steer later refused. `TestDurableSettlementCommitsBeforeWaitAndReport` (`runner_durable_test.go:226-257`) keeps the first mark at 2 while mark 3 requeues.
- **Cancellation delivery (`(5366)`, clarifies `(5347)`):** Key the delivery latch to the captured `voided` watermark for each genuine cancellation window. `voidCancelled` already prevents reclassification at the same send count (`runner_conv_input.go:1124-1136`). The independent close latch must remain available for a later abnormal close (`runner_finish_close.go:86-117`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Every new or modified test must use the strict unified wait criteria: positive waits use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`; no new `time.Sleep` or raw timers. Follow the testing manual's timeout-error and negative-check rules; do not add baseline rows for new code. Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Preserve genuine `cancelled` abnormal-exit detection when an inbox send is actually cancelled before drain/settlement.
- Preserve rejected/unsteered entries: `requeueSteered` (`children.go:754-805`) keeps `Record.Reports` / `Mail` / `Queued` active (`spawn.go#L591-L597`). Folding drain coverage must never drop or strand unconsumed mail/reports or suppress their next wake.

## Prior Decisions

- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-15, commit): "Added conv.abnormalCloseNotified guarded by c.mu and set only inside prepareAbnormalExit's returned send closure for non-cancelled closes" — bearing: constrains
- 887f7826c9 (2026-12-15, commit): "Retain only loop-local status, diagnostic, mark and reporting decision." — bearing: constrains
- 261214-bug-compaction-hard-cap-latch-and-post-cap-drain (2026-12-14, commit): "Capability-grant notices are now Steer+SystemNotice: a running worker takes them mid-turn instead of on the next turn." — bearing: constrains
- f8467b8863 (2026-11-13, commit): "Gate the child's loop until the token send has been cancelled, then release it." — bearing: supports
- aea71e61f2 (2026-12-14, commit): "Track unread exec completion notices in memory via conv.heldExec" — bearing: constrains
- 0489d65ee4 (2026-12-16, commit): "Wait for a synchronized persisted closed-turn snapshot before reading results because mail admission precedes turn commit" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | children.go, runner_events.go, durable_steer.go, runner_reattach.go, runner_finish_close.go under agents-plugin-tool/internal/wsagent/ |
| scope.surface | internal | Internal runner settlement and parent-notice accounting; existing notice text preserved. |
| scope.new_public_symbol | no | Phase 1 adds internal coverage and latch bookkeeping only. |
| scope.new_type_contract | no | No new exported type, signature, wire field, or stored field is specified. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/children_test.go:981 TestCancelledMessageLeavesNoChildOpen; new ordering regressions requested in Phase 1. |
| complexity.reuse_points | confirmed | worker_rejoin.go:255-266 coverage invariant; requeueSteerEntries in children.go:768-805. |
| complexity.side_effect_risk | moderate | Coverage changes affect idle wake, requeue, and parent cancellation eligibility. |
| risk.correctness | high | Late acceptance and rejected-steer ordering can incorrectly settle or strand pending work. |
| risk.fit | moderate | Reconciliation must preserve retry marks and worker-retire accounting without covering unconsumed entries. |
| risk.test | high | Requires controlled TurnEnd, acceptance, refusal, replay, and durable-steer ordering. |
| risk.security_or_contract | moderate | Preserve genuine cancellation detection and caller-visible parent notice text under the confirmed T0 decision. |

## Phases

### Phase 1: Reconcile mid-turn steer-drain coverage at turn settlement and deduplicate cancelled notices

Reconcile consumed coverage so late harness acceptance cannot turn a successful steer drain into a cancellation, while genuine cancellations still notify once per unsettled coverage window.

1. Track candidate per-turn steer-drain coverage (`steerDrainMark`) in `steerWorker`. Before `settleOrRetry` in `finishEndedTurn`, fold only the proven consumed prefix into `turnMark`. Keep held, unconfirmed, refused and requeued sends outside that prefix, including when a steer overtakes ordinary input. Reconcile late acceptance against its originating settlement before an idle kick can misclassify it. Preserve the mark captured for each pending retry and keep successor turns separate. Audit every `settleOrRetry` caller, including replay/reattach in `runner_reattach.go`, against the same invariant.
   Apply the consumed-prefix rule in `durable_steer.go`. Preserve requeue at the settlement checkpoint and ignore receipts for IDs already requeued.
2. Verify rejected-steer requeue safety through `requeueSteered` and `Record` active-state handling: rejected or unsteered mail, reports, and queued input must requeue and wake cleanly without loss.
3. In `runner_finish_close.go`, capture the eligible `voided` watermark when preparing a `cancelled` notice. Deduplicate delivery under `c.mu` for that watermark only. Keep `abnormalCloseNotified` independent, permit later genuine cancellations at higher watermarks, and preserve the existing notice text.

#### Verification

Add unit and `-race` regressions with controlled event ordering and causal barriers.

- Exercise `TurnEnd` before late `SteerAnswer` and `UserTaken`, then trigger an idle inbox wake. Expect zero false notices across successive steers. Verify late acceptance covers only the originating turn's consumed prefix, including replay/reattach and settlement retry.
- Mix held ordinary input with an overtaking steer and separately refuse a steer after `TurnEnd`. Assert that `Wait` for the outstanding send cannot return the earlier turn. Verify that retained or requeued work wakes, runs once and satisfies the wait when consumed.
- Check durable acceptance before settlement and a stale receipt after requeue. The latter must leave the original mark and queued work intact, with no duplicate delivery or false cancellation.
- Cancel a genuine undrained send. Repeated idle kicks and duplicate delivery attempts at the same captured watermark yield exactly one notice. A later genuine cancellation yields one more, and an independently eligible abnormal close still notifies.

Run the following checks.

- From `agents-plugin-tool/`, run `go test -race -count=1 ./internal/wsagent/...` and `go vet ./internal/wsagent/...`.
- Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` using their owning package commands from `ai-docs/manuals/testing.md`.

### Result (f744d26ce3) - 2026-12-17

Ordinary and durable worker turns now settle only the contiguous prefix of sends proven consumed. Late receipts extend the originating result across retries, replay and harness-initiated successor turns. Held and refused sends remain eligible for the next turn. Genuine cancellations notify once per captured `Voided` watermark and leave the independent abnormal-close notice available. Notice text and stored record shape are unchanged.

The lead accepted one T0 recovery limit. If T1 covers send 2 and the daemon restarts after T2 ends but before its receipt for send 3, the record holds only one `LastTurn`. Replay preserves T1's terminal status at 2 and retires send 3 through `Voided`. `Wait` cannot recover T2's reply in this case. Live execution and restart while T2 is open preserve receipt ownership.

The lead's independent four-lens full review finished **clear** at `f744d26ce3`. R1 identified lost coverage across a successor and a nested test wait. R2 verified both fixes (STEER-1 and STEER-2) with no open findings.

- Targeted race tests passed 86 cases, including all 12 successor cases. The full disjoint `wsagent` race run covered all 3,039 top-level tests with 6,799 passes including subtests, eight helper or opt-in skips, two expected compaction fixture warnings and no race diagnostics. A macOS Git subprocess crashed before execution in one group. The affected test passed twice in isolation and the entire group passed in three smaller partitions.
- Native and Windows-targeted `go vet`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, ticket verification and `git diff --check` passed.
