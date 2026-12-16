---
title: 실행 중 하위 에이전트 허위 취소(cancelled) 이탈 알림 및 반복 발송 수정
---

# Fix false and repeated cancelled abnormal-exit notices from mid-turn steer drains

## Background

Dogfood #33 produces false and repeated `child ... exited before normal settlement (cancelled)` parent notices while the child is alive, often with live background `active_exec_jobs` (`agents-plugin-tool/internal/wsagent/agent_spawn.go:676`). The notice text is built by `abnormalExitNoticeText` in `agents-plugin-tool/internal/wsagent/runner_finish_close.go:10-21` and emitted through `notifyAbnormalExit` / `prepareAbnormalExit` at `:55-119`.

The source-backed causal chain below uses paths relative to `agents-plugin-tool/internal/wsagent/`; line references are evidence, not edit targets. Locate the accounting by searching for `voidCancelled`, `steerWorker`, `steerTaken`, `steerAnswered`, `finishEndedTurn`, `settleOrRetry`, and `publishTurn`.

1. `kickInput` runs when `!c.turn` (`runner_conv_input.go:410-412`) and calls `voidCancelled` at `:570-573,716-726` when no mail, queued input, or waking reports remain. `voidCancelled` (`:1119-1137`) emits `cancelled` when the inbox is empty (`wsinbox.Held == 0`) and `c.sends > max(c.voided, c.settled.mark)`, advancing `c.voided` to `c.sends`.
2. While turn T runs, a `Steer: true` send increments `sends`: an exec-completion notice (`exec_seams.go:426-459`) or system mail (`runner_operations.go:320-347`). Mid-turn `steerWorker` (`children.go:505-536`) removes it through `wsinbox.DrainSteer` and sets `c.drained = covered`. It leaves `c.turnMark` unchanged until harness `UserTaken` / `SteerAnswer` confirmation (`children.go:627-700`, `runner_events.go:366-379`).
3. `TurnEnd` can precede late steer confirmation; the ordering is explicitly documented at `children.go:719-724`. `finishEndedTurn` calls `settleOrRetry` (`runner_events.go:771-789`), then `publishTurn` (`spawn.go:623-646`) commits the stale `c.turnMark` into `c.settled.mark`.
4. Late `steerTaken` / `steerAnswered` handling with `unsteer + kick`, or a subsequent `MCPCallEnd` inbox wake (`exec_seams.go:480-486`), runs `kickInput` with an empty inbox and `sends > max(voided, settled.mark)`. The missing settlement coverage is misclassified as a cancelled send, producing a false abnormal-exit notice.
5. `runner_finish_close.go:110-112` intentionally does not set `abnormalCloseNotified` for `reason == "cancelled"`. Subsequent exec-completion/mail sends and kicks can repeat the false notice as coverage grows, spamming the parent.

The worker-retire path already reconciles drain coverage (`worker_rejoin.go:248-272`): the comment at `:255-256` explains avoiding spurious `voidCancelled` / Close notices, and the `min(rec.Drained, rec.Sends)` fallback at `:258-260` preserves the covered-send invariant. Ordinary turn settlement and `durable_steer.go:213-217` lack equivalent reconciliation; replay/reattach `settleOrRetry` callers such as `runner_reattach.go:422,503` also require audit.

## Decisions

- Owner `(5303)=a` (2026-12-16) confirmed filing and prioritizing a formal bug fix immediately after `v0.55.10`: reconcile mid-turn steer-drain coverage on the normal turn-settlement path and prevent repeated false `cancelled` parent notifications.

## Open Decision Queue

Last ID: (5347)

### (5346) [open] [announced] Standalone bug ticket stem 261216-bug-wsagent-void-cancelled-steer-drain-false-notice (todo/ -> ready/ on settle) and Compatibility Tier T0 transparent

Citation: Owner `(5303)=a` confirmed immediate bug ticket authoring and `ready/` promotion; changes are confined to internal Go turn-settlement bookkeeping under `agents-plugin-tool/internal/wsagent/` with zero MCP tool, wire, on-disk store, or manifest changes (T0 transparent per `ai-docs/manuals/release-compatibility.md`).

### (5347) [open] [technical] Fold mid-turn steer-drain coverage into turn settlement across finishEndedTurn, durable_steer, and reattach/replay settleOrRetry callers plus per-coverage-window cancelled deduplication latch, over notice-site suppression or rewording the existing notice text

Fold steer-drain coverage at settlement boundary + per-coverage-window cancelled latch over notice-site suppression or notice-text rewording - mirrors the proven worker_rejoin.go:255-266 accounting invariant, preserves genuine page-cancellation notifications (once per unsettled coverage window), avoids breaking caller-visible notice string compatibility, and closes the durable-steer and reattach/replay siblings in one structural pass.

## Constraints

- Follow the matching `AGENTS.md` Implementation Conventions manuals for `agents-plugin-tool/internal/`: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md`.
- Every new or modified test must use the strict unified wait criteria: positive waits use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`; no new `time.Sleep` or raw timers. Follow the testing manual's timeout-error and negative-check rules; do not add baseline rows for new code. Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Preserve genuine `cancelled` abnormal-exit detection when an inbox send is actually cancelled before drain/settlement.
- Preserve rejected/unsteered entries: `requeueSteered` (`children.go:754-805`) keeps `Record.Reports` / `Mail` / `Queued` active (`spawn.go:583`). Folding drain coverage must never drop or strand unconsumed mail/reports or suppress their next wake.
- Keep the technical mechanism and T0 announcement open until settled; the phase below records the proposed implementation and verification boundary, not additional Owner-confirmed decisions.

## Phases

### Phase 1: Reconcile mid-turn steer-drain coverage at turn settlement and deduplicate cancelled notices

Resolve the open queue before implementation. Reconcile consumed coverage so late harness acceptance cannot turn a successful steer drain into a cancellation, while genuine cancellations still notify.

1. Track per-turn steer-drain coverage (`steerDrainMark`) in `steerWorker` and fold it into `turnMark` before `settleOrRetry` in `finishEndedTurn`. Audit every `settleOrRetry` caller, including replay/reattach sites in `runner_reattach.go`, and apply equivalent reconciliation in `durable_steer.go`. Use the worker-retire accounting invariant as precedent while retaining unconsumed entries.
2. Verify rejected-steer requeue safety through `requeueSteered` and `Record` active-state handling: rejected or unsteered mail, reports, and queued input must requeue and wake cleanly without loss.
3. Add a per-unsettled-coverage-window `cancelled` deduplication latch in `runner_finish_close.go`. Repeated idle kicks must not repeat the same cancellation notice; new sends must permit a later genuine cancellation to notify. Preserve the existing notice text.

Acceptance & Verification:

- Add unit and `-race` regressions controlling event ordering: late `UserTaken` / `SteerAnswer` after `TurnEnd` settlement yields zero abnormal-exit notices; durable-steer late acceptance yields zero false notices; repeated idle kicks for a genuinely cancelled send emit at most one notice per coverage window, and a subsequent genuine cancellation still notifies; rejected steer requeues and wakes cleanly.
- From `agents-plugin-tool/`, run `go test -race ./internal/wsagent/...` on the remote build host and `go vet ./internal/wsagent/...`.
- Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` using their owning package commands from `ai-docs/manuals/testing.md`. Record command output and results when implementing; this ticket-authoring change does not run Go implementation checks.
