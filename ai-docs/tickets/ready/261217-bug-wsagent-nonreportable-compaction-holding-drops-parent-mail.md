---
title: "손자 자동 컴팩션·비보고 내부 턴 중 holding 오판으로 부모 완료 메일 누락 수정"
related:
  261216-bug-wsagent-void-cancelled-steer-drain-false-notice: touches spawn.go finishTurnSettlement/refreshHolding and Voided coverage accounting
  261214-refactor-retire-turn-done-report-contract-and-unify-mail: decisions (4039), (4045), (4080) define interim suppression and holding semantics
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: dbf7c87c3d6c6ed1
sage-review-completeness-reviewed: dbf7c87c3d6c6ed1
---

# Fix non-reportable grandchild compaction holding that drops a child's terminal parent mail

## Background

Dogfood #30 reported this P0 Category-[A] bug twice live on 2026-12-17 and on an earlier occasion. A waiting parent received no completion mail when its child finished during a resident grandchild's post-turn auto-compaction. No live trace is attached. The advisory path below follows the source at `ff257774b32a`. The native variant needs independent regression coverage.

Paths below are relative to `agents-plugin-tool/internal/wsagent/`; line references are current-checkout evidence, not edit targets. Let `p` be the parked/waiting parent, `c` be `p`'s child finishing its final turn, and `k` be `c`'s resident direct child (and `p`'s grandchild).

1. `k` completes and reports a normal turn, then enters post-turn auto-compaction. `sendCompactionNudge` (`compaction.go:2025-2026`) sets `k.compactInternalTurn = true; k.beginTurn(false)`, making `k.turn == true` (`runner_events.go:608-622`) without opening `rec.TurnOpen` (`runner_events.go:644-653`). Native auto-compaction can set `k.compacting` (`compaction.go:1125,2113`). That flag alone leaves holding clear (`holding_state_test.go:404`). Reconciliation can request or withdraw a resume (`compaction_native_reconcile.go:13-59`). An idle worker can hold on `compactCutResume`, `summaryPending`, a pending resume request or a compaction stage with `compactResume` (`spawn.go:603-609`).
2. `hasActiveResidentChild` (`spawn.go:646-675`) treats `k` as active whenever `k.rec.TurnOpen || k.turn || k.bgTasks > 0 || k.holding || k.spawnPending || (!k.wakeRefused && (len(k.rec.Queued) > 0 || len(k.rec.Mail) > 0 || hasReports || k.sends > max(k.settled.mark, k.voided)))` (`spawn.go:667-668`). It does not distinguish reportable child work from non-reportable internal/compaction turns. Consequently `c.refreshHolding()` (`spawn.go:581-642`) sets `c.holding = true`.
3. If `c` finishes its own final `TurnDone` during that window, `finishTurnSettlement` (`spawn.go:379-403`) calls `c.refreshHolding()` and classifies `interim := decision == settlementInterim || (decision == settlementUndecided && status == TurnDone && c.holding && c.rec.Parent != nil)` (`spawn.go:403`). For a fresh completion with no prior admission (`spawn.go:409-421`) and a successful checkpoint, `terminal` is false and `send` is false (`spawn.go:423,465`), `stageTurnSettlement` clears `LastTurn` and advances `Voided` (`spawn.go:715-730`), `publishTurn` advances `c.voided` (`spawn.go:733-736`), and no retry is scheduled. The terminal parent mail is silently dropped.
4. When `k`'s auto-compaction ends, `finishEndedTurn` computes `wasCompactInternal := c.compactInternalTurn` (`runner_events.go:805`) and `reportable := ran && !keepOpen && !c.replaying && !compactCommand && !wasCompactInternal && (c.rec.Parent == nil || c.rec.TurnOpen)` (`runner_events.go:814`). Here the method receiver `c` denotes `k`. On `wasCompactInternal`, the branch at `runner_events.go#L831-L834` clears `compactInternalTurn` and `reply` and calls `watched()`, skipping reportable settlement. Shared cleanup still runs `unsteer`, idle-compaction handling, `kick()`, and a local holding refresh (`runner_events.go#L864-L890`); `watched()` emits state (`spawn.go:896-900`). If no genuine input or continuation is admitted by that cleanup, the internal turn supplies no terminal mail to wake `c`. Clearing `k`'s activity does not restore the result already discarded as interim; `c.holding` is derived again only on a refresh (`spawn.go#L581-L642`), with no retained-result fallback (`holding_state_test.go#L910-L952`).

## Decisions

- **P0 Category-[A] and autonomy:** File and prioritize this formal bug fix under the standing dogfood autonomy directive `pref.drain-first-and-dogfood-batch-triage`. This is a pure deviation/blind spot in originally agreed `(4039)`/`(4045)`/`(4080)` settlement semantics: interim suppression was intended only when future report-producing or resuming work will wake `c`. Zero open policy or ODQ items.
- **Compatibility tier: strictly T0 transparent:** All changes are confined to purely in-memory derived runtime state under `agents-plugin-tool/internal/wsagent/` with zero `Record`, JSON, wire, on-disk store, or manifest/schema changes (`ai-docs/manuals/release-compatibility.md`). Both versions write the same settlement fields (`spawn.go:715-729`, `record.go:287-293,345`) and read the same coverage for parking (`runner_park.go:53-57`). Reopening requires no migration and cannot recover a previously discarded reply.
- **Fix placement:** Prefer new helper/predicate logic in `spawn.go` (or a dedicated small file if needed) and tests in `holding_state_test.go` or a new `*_test.go`. Keep `compaction.go` untouched or minimal because it already exceeds the 80 KiB `size_hard_limit` (currently 82,305 bytes).
- **Clause audit scope:** Do not patch only `k.turn`; audit every non-waking clause in `hasActiveResidentChild` and `refreshHolding` so no non-reportable internal/compaction state can hold a parent indefinitely:
  - (a) Exclude non-reportable internal/compaction turns (`k.compactInternalTurn`, `k.compactCommand`, harness non-reportable auto-compaction such as `k.compacting` without a reportable/resuming turn) and non-reporting compaction-only `k.holding` from keeping parent `c` holding. A child must count active only for work that can still produce a parent wake/mail or genuinely resume a reportable turn.
  - (b) Verify self-compaction holding clauses (`spawn.go:607-609`: `summaryPending != nil`, `compactPending != nil && compactPending.resume`, `(compacting || compactCommand || compactNote != "") && compactResume`) suppress `TurnDone` only when compaction will genuinely resume a reportable turn (`compactResume`/`compactCutResume`), preserving `(4080)` mid-turn cut protection; non-resuming post-turn/harness compaction must not drop the parent report.
  - (c) Audit `k.sends > max(k.settled.mark, k.voided)` (`spawn.go:668`) and `PeekMailSenders` error stickiness (`spawn.go:618-626`, where `otherHold = err != nil || len(senders) > 0`) so non-reportable/internal turns never leave a parent permanently holding.
  - (d) Preserve genuine holding while a reportable child turn or resuming compaction can still wake the parent.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Strictly T0: no `Record`/`LastTurn`/`Voided` JSON or persisted shape changes, no wire/schema changes; only in-memory derived holding/activity predicates.
- Preserve `(4039)` unconditional `!holding` `TurnDone` auto-mail, `(4045)` derived `State.Holding`/`HoldingShell` semantics (scoped to `!c.rec.Lead`), and `(4080)` interim suppression for self-compaction cuts that genuinely resume.
- Every new or modified test must use the unified wait criteria: positive waits use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`; no new `time.Sleep` or raw timers. Follow timeout-error and negative-check rules; do not add baseline rows for new code. Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Keep the resident scan under the existing lock discipline (`spawn.go:578-581,644-674`). Read only safely published child state across loops. Taking `k.mu` alone cannot synchronize loop-owned compaction fields (`runner_conv.go:236-240,279-290`).
- Keep shared text host-neutral. Do not add host-specific paths or commands to runtime behavior.

## Prior Decisions

- 261215-fix-turn-aborted-interrupted-and-replay-boundary (2026-12-17, commit): "The recovered command retains the task reply until cancellation or successful restore." — bearing: constrains
- 04b8bc17ff (2026-12-17, commit): "Held Agy commands and their restore prompts share the original open task." — bearing: constrains
- 261214-refactor-retire-turn-done-report-contract-and-unify-mail (2026-12-15, commit): "Cap-abort fence sets kickInput reportsWake=false" — bearing: supports
- 73f18603c0 (2026-12-15, commit): "Rejected consuming mailC or altering mailWaitingLocked so parking, expiry, worktree release, and armed debounce guards keep identical semantics." — bearing: constrains
- 0d4d2efc16 (2026-12-15, commit): "refreshHolding clears holding while c.turn is true" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 changes predicates in agents-plugin-tool/internal/wsagent/spawn.go and regression tests. |
| scope.surface | internal | conv.refreshHolding and conv.hasActiveResidentChild are internal runtime helpers. |
| scope.new_public_symbol | no | Phase 1 specifies internal helpers only. |
| scope.new_type_contract | no | In-memory predicates only; Decisions exclude Record, wire and schema changes. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/holding_state_test.go has TestDerivedHoldingEdges and TestDerivedHoldingLoopTransitions; a new file is optional. |
| complexity.reuse_points | confirmed | Existing refreshHolding, hasActiveResidentChild and deterministic holding fixtures. |
| complexity.side_effect_risk | high | Holding controls terminal parent-mail suppression and ongoing work visibility. |
| risk.correctness | high | Misclassification can lose final mail or expose pre-compaction output. |
| risk.fit | moderate | Helper must preserve genuine child, mail, exec and compaction continuation holds. |
| risk.test | high | Requires controlled three-generation turn ordering and native compaction variants under race detection. |
| risk.security_or_contract | moderate | T0 requires unchanged stored and wire shapes while preserving unified-mail settlement semantics. |

## Phases

### Phase 1: Exclude non-reportable internal/compaction work from parent holding and add regressions

1. Refactor the child-activity predicate used by `hasActiveResidentChild` and the compaction clauses in `refreshHolding` into a small audited helper that distinguishes reportable/resuming work from non-reportable internal/compaction state. Exclude `compactInternalTurn`, `compactCommand`, non-reportable harness auto-compaction, and compaction-only `holding` from keeping the parent holding while preserving active reportable turns, pending mail/queued/reports, unsettled sends, shell/exec work, and resuming self-compaction cuts.
2. Audit `PeekMailSenders` errors and `k.sends > max(k.settled.mark, k.voided)` for holds attributable to internal work. Preserve the conservative mail check in `73f18603c0` and genuine uncovered sends. Leave steer-drain accounting and cancellation delivery to `261216-bug-wsagent-void-cancelled-steer-drain-false-notice`.
3. Add deterministic unit and `-race` regressions for the following cases.
   - Let `c` consume `k`'s first report and synchronize with its checkpoint. Hold `k` in an advisory turn while `c` finishes. Verify one terminal mail from `c` reaches `p` before releasing `k`. Check `c`'s terminal `LastTurn` after publication and no duplicate after cleanup.
   - Exercise Claude's `TurnStart` then `CompactStart` (`claude_events.go:159-162`) and Codex's standalone `contextCompaction` event (`codex_mapper.go:629-635`). Establish `TurnOpen` and actual reportability for each sequence (`runner_events.go:644-653,814`). Expect one terminal mail from `c` during non-reporting, non-resuming compaction or command work. Preserve holding for a genuine open task spanning compaction and an advisory promoted by genuine input (`compaction_hardcap.go:215-243`, `(4081)`).
   - Verify a reportable grandchild suppresses `c`'s interim mail until follow-up work completes. Preserve genuine holds when mixed with internal activity. Cover settled versus outstanding sends and stale versus pending mail, including peek failure and subsequent successful revalidation (`runner_mail_debounce_test.go:726`).
   - Verify self-compaction with `compactResume`/`compactCutResume` still suppresses pre-compaction cut output per `(4080)` while non-resuming post-turn compaction does not drop the parent report.

#### Verification

- Reconcile the `child live turn` and `summaryPending` fixtures in `TestDerivedHoldingEdges` with the reportable and non-resuming cases. Preserve coverage of actual cuts (`retire_first_compaction_test.go:144-159`) and reportable continuations even when `turnDaemonInternal` is true (`compaction.go:1502-1509`).
- From `agents-plugin-tool/`, run `go test -race -count=1 ./internal/wsagent/...` and `GOOS=windows go vet ./...`.
- Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` using their owning package commands from `ai-docs/manuals/testing.md`.
- Confirm all new regressions are independently runnable with self-contained setup and no shared-state/order dependence.
