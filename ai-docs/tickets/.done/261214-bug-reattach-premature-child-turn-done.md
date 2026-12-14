---
title: "데몬 재시작 시 실행 중인 자식 에이전트 조기 완료 오탐(replayDone) 수정"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 61d1db1dcc630ccb
completed: 2026-12-14
---

# Fix Premature Child Turn-Done Wake in `conv.replayDone` on Daemon Restart

## Background

When the Werkschaft daemon restarts while a hosted child subagent/worker is actively mid-turn inside a live detached holder (`c.rec.TurnOpen == true`, `!c.rec.Lead && c.rec.Parent != nil`), `conv.replayDone(lost bool)` (`agents-plugin-tool/internal/wsagent/runner_reattach.go:373-458`, child block `:388-404`) can falsely conclude that the child's turn already completed with an empty reply, send a premature `TurnDone` wake to the parent, and then trigger `c.finishedIdleChild()` (`runner_reattach.go:438-441`) which can sleep the still-running child and stop its live holder.

Verified root cause on `develop` (`77def82db968`):
1. `startWorker` sets `spec.Holder.skipTo = rec.HolderSeq` (`agents-plugin-tool/internal/wsagent/runner_process.go:389-392`).
2. During holder replay, `holderChild.event` feeds events with `ev.Seq <= h.skipTo` with `replay = true` (`quiet = true`) (`agents-plugin-tool/internal/wsagent/holder.go:394`).
3. In `agents-plugin-tool/internal/wsagent/runner_events.go:200-216`, `ev.TurnStart` returns early when `quiet && c.rec.Parent != nil && ev.Seq <= c.rec.TurnStartSeq`, leaving `c.turn == false`.
4. Unlike sibling recovery paths in `agents-plugin-tool/internal/wsagent/runner_events_process.go:52` and `agents-plugin-tool/internal/wsagent/runner_acp_recovery.go:58`, `conv.replayDone` checks `if c.rec.TurnOpen && !c.turn` at `runner_reattach.go:395` **without gating on `boundary`** (`c.replayBoundary`, saved at `runner_reattach.go:375`) or checking whether the holder is still live and running the in-flight turn (`!lost` with no replayed `TurnEnd`). As a result, when replay finishes without a `TurnEnd` boundary and no `acpReplay{promptOpen: true}` re-marked `c.turn = true`, `replayDone(false)` calls `c.settleTurn(TurnDone, "", c.turnMark)` with an empty `c.reply` while the child process is still working.

## Decisions

- **`(3854)=a` (confirmed 2026-12-14):** Fix the premature child turn-done wake on daemon restart as a formal bug ticket (alongside the separate sibling bug ticket `261214-bug-ticket-index-packed-refs-lock-retry` for ticket-index `packed-refs.lock` handling; keep the read-only merge-simulation block unchanged as an intentional security policy).
  - Do not settle an open child turn (`c.rec.TurnOpen`) in `conv.replayDone` as `TurnDone` when the holder is still alive (`!lost`) and no turn-end boundary was observed during replay; keep the child marked in-flight (`c.turn = true` or equivalent active turn state) so the parent is notified only when the live turn actually emits `TurnEnd` (or fails/exits), and prevent `finishedIdleChild()` from prematurely sleeping/stopping the active holder.
  - Preserve legitimate settlement when a `TurnEnd` boundary *was* replayed during `replayDone` (`boundary == true`) or when the holder was genuinely lost and preserve lead-session / ACP replay recovery semantics. "Lost" here covers both a replay that dropped ring records (`lost == true`) and a holder that exited while the daemon was down; see `(3900)` for how each is handled.
- **`(3900)` (auto-confirmed technical, 2026-12-14):** Leave the existing `lost == true` branch unchanged: `replayDone(lost)` (`lost = ev.ReplayLost || c.replayGap`, ring records dropped from a still-attached holder; `runner_reattach.go#L374`, `holder.go#L462-L465`) keeps entering `c.wrapHold` + `c.probeWorkerRecovery()` (`runner_reattach.go#L389-L394`, `#L484-L522`) even when `boundary == true`. Exited or vanished holders keep settling through `c.processGone()` (`runner_reattach.go#L341`, `runner_events_process.go#L99-L124`) and `c.processExitedWithoutRecovery()` (`runner_events_process.go#L50-L61`). The fix only changes the `!lost` child branch at `runner_reattach.go#L395`.
  - Keep the probe path for `lost && boundary`, rather than settling directly at `#L395`. After a ring gap, a replayed `TurnEnd` may belong to an earlier turn, not the open one. `probeWorkerRecovery()` checks the harness's live RPC state (`TurnRunning()` / `recoveryReply`) and can tell the two apart, while the replayed boundary cannot. This keeps the change confined to the observed bug. Uncertainty: harnesses without `controlsFor(c.proc).recovery` still fail through `recoveryFailed`, as they do today.
- **`(3901)` (auto-confirmed technical, 2026-12-14):** For a child with `c.rec.TurnOpen && !c.turn && !lost && !boundary`, restore the in-flight state with `c.beginTurn(true)`.
  - Use `c.beginTurn(true)` rather than a bare `c.setStatus(func() { c.turn = true })`. The ACP sibling recovery path uses the same idiom (`runner_acp_recovery.go`, `pending && !c.turn` → `c.beginTurn(true)`). Quiet mode stops idle/bg-grace timers and resets turn-gen bookkeeping without clearing `lastErr`, firing `notifyLeadBusy`, or rewriting `rec.TurnOpen`/`TurnStartSeq`. The later `!lost && TurnOpen` → `c.armModelWait()` and `c.steer()` calls then see an active turn, and `finishedIdleChild()` already refuses while `rec.TurnOpen` (`runner_events_process.go#L434`).
  - Uncertainty: `beginTurn` clears `c.reply`/`c.replayTurnError`, so the worker must confirm that reply text accumulated from quietly replayed events is not lost from the final `TurnDone` payload. Preserve it across the call if regression test 1 shows truncation. The worker must also confirm that `c.apply(KindTurnStart, quiet=true)` emits no duplicate live turn-start event.
- **Compatibility tier:** **T0 (transparent).**
  - Purely in-memory daemon rejoin state-machine fix in `internal/wsagent/`; zero changes to persisted session records, holder wire protocol, MCP tools/arguments, `/mcp` hello, or config manifests.
- **Rejected:**
  - Parking the bug in backlog without fixing (`(3854)` option c) — causes parent leads to misread still-running workers as completed across routine daemon reloads and risks killing active child holders.
  - Settling `lost && boundary` directly at `runner_reattach.go#L395` (`(3900)`): after a ring gap, the replayed boundary cannot be tied to the open turn.
  - Bare `c.setStatus(func() { c.turn = true })` for the in-flight restore (`(3901)`): it skips the idle/bg-grace timer stops and turn-gen bookkeeping that `beginTurn(true)` performs.
  - Bundling the unrelated `wsindex` `packed-refs.lock` fix into the same branch/package scope — splitting keeps each concurrency/locking change small, focused, and independently reviewable.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Event-driven Go tests (`ai-docs/manuals/testing.md`):** Use deterministic synchronization/channels and bounded waits in all new concurrency/reattach tests; add zero raw `time.Sleep` waits or new timer debt.
- **Zero extra disk I/O (`ai-docs/manuals/performance.md`):** Keep the fix purely inside the in-memory replay/reattach state machine without adding synchronous file/SQLite reads on hot paths.
- **Remote test execution:** Run Go builds and `-race` tests on `w5090` via `ws/exec.locked(profile: "w5090", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with `export PATH="$HOME/sdk/go/bin:$PATH"; GOMAXPROCS=8` and `go test -p 2 -parallel 4`.

## Prior Art

- `agents-plugin-tool/internal/wsagent/runner_reattach.go:373-458` (`conv.replayDone`, `c.replayBoundary`, `c.finishedIdleChild` call at `:438-441`, implemented in `agents-plugin-tool/internal/wsagent/runner_events_process.go:421-444`).
- `agents-plugin-tool/internal/wsagent/runner_events.go:77-84,200-216,593-600` (`ev.TurnStart` / `ev.TurnEnd` replay skip logic).
- `agents-plugin-tool/internal/wsagent/runner_events_process.go:52` and `agents-plugin-tool/internal/wsagent/runner_acp_recovery.go:58` (existing `replayBoundary`-gated settlement paths).
- `agents-plugin-tool/internal/wsagent/worker_holder_recovery_test.go:260-392`, `worker_rejoin_test.go`, `acp_recovery_test.go`.

## Prior Decisions

- 261126-bug-win-worktree-remove-cwd-lock-and-async-trash (2026-11-26, Result): "Finished-idle workers sleep across replacement (runner_events.go, runner_reattach.go, holder.go). finishedIdleChild (non-lead child, idle, no open/held turn, queue, mail, reports, approvals..." — bearing: constrains
- 261122-feat-ws-agy-lead-only-harness (2026-11-22, Result): "Correction to the Result. 'Such a record opens no turn' is wrong. A profile-created parentless worker can run a user turn. Its record keeps TurnStartedAt but never TurnOpen, which is persisted only for..." — bearing: constrains
- 261120-refactor-ws-agent-workers-under-holders (2026-11-20, Decisions): "Re-upgrade silently retires only a downgrade-fenced open child of a conversation parent whose turn predates the parent's settlement. Before checkReattach requests holder replay in holdersScanned..." — bearing: constrains
- 04593eed (2026-12-14, commit): "Owner standing auto-merge directive (3788)=a on develop; T0 in-memory runtime hold/delivery ordering fix with zero on-disk/MCP/wire schema changes." — bearing: supports
- 020c08e2 (2026-12-09, commit): "Bypass sendApproval's durable answered-ID tracking for folded answers and restart denials. Pending operations, nonces, timers, and retry state never enter Record, Profile, keys, registration, SQLite..." — bearing: constrains
- 18e958e5 (2026-11-30, commit): "Preserve the logical worker boundary so recovery cannot publish an intermediate failure or duplicate a committed result; cap automatic continuation at one per logical turn..." — bearing: constrains
- 370fb1df (2026-12-13, commit): "Selection advances cursors, replayDone, audit queue, and sentThrough before unlocking. Existing sentThrough/coalescing guards prevent any selected record from being coalesced, including after detach..." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/runner_reattach.go, runner_events.go, and wsagent tests |
| scope.surface | internal | unexported conv methods in package wsagent only |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/worker_holder_recovery_test.go, worker_rejoin_test.go, acp_recovery_test.go |
| complexity.reuse_points | confirmed | c.replayBoundary in runner_reattach.go#L375, runner_events_process.go#L52, runner_acp_recovery.go#L58 |
| complexity.side_effect_risk | moderate | replayDone drives settleTurn, wrapHold, probeWorkerRecovery, recoverACPAfterReplay, finishedIdleChild, and kick |
| risk.correctness | moderate | must separate live !lost && !boundary turns from boundary==true completion and lost==true ring-wrap across harnesses |
| risk.fit | moderate | must align with runner_events_process.go#L52, runner_acp_recovery.go#L58, runner_events.go#L77-L84, and finishedIdleChild |
| risk.test | moderate | needs deterministic fake-holder replay tests for skipped TurnStart, boundary==true, and ring-wrap/exited-holder cases |
| risk.security_or_contract | low | T0 in-memory fix preserving admitWorkerRecord, capability/MCP restore, and cross-harness retirement guards |

## Phases

### Phase 1: Prevent Premature Child Turn-Done Settlement in `conv.replayDone` Across Daemon Restart

**Goal:** Ensure a hosted child with an open turn (`c.rec.TurnOpen`) reattaching to a still-running holder across daemon restart stays in-flight until its real `TurnEnd` (or exit/error), without sending an empty premature `TurnDone` wake to its parent or prematurely sleeping/stopping its holder.

**Scope:**
1. **Fix `conv.replayDone` reattach state handling (`agents-plugin-tool/internal/wsagent/runner_reattach.go`, and `runner_events.go` if needed):**
   - Audit `conv.replayDone(lost bool)` (`runner_reattach.go:373-458`) alongside `runner_events.go:200-216`, `runner_events_process.go:52`, and `runner_acp_recovery.go:58`.
   - When `!c.rec.Lead && c.rec.Parent != nil && c.rec.TurnOpen && !c.turn`:
     - If `!lost && !boundary` (holder is still live and replay observed no `TurnEnd` boundary for the open turn): restore the active turn state with `c.beginTurn(true)` (`(3901)`) instead of calling `c.settleTurn(TurnDone, ...)`, and ensure `c.finishedIdleChild()` does not sleep the child or stop its holder while the turn is active.
     - If `boundary` was observed during replay (the turn genuinely finished while the daemon was down), preserve proper turn settlement / failure reporting without hanging the parent. When `lost` is true (`ev.ReplayLost || c.replayGap`, meaning ring records wrapped/dropped on a still-attached holder, `runner_reattach.go#L374`, `holder.go#L462-L465`), preserve the existing `c.wrapHold` / `c.probeWorkerRecovery()` path (`runner_reattach.go#L389-L394`, `#L484-L522`), while exited/vanished holders continue to settle via `c.processGone()` (`runner_reattach.go#L341`, `runner_events_process.go#L99-L124`) or `c.processExitedWithoutRecovery()` (`runner_events_process.go#L50-L61`).
   - Verify all harnesses (Claude/Codex stream holders and ACP holders) remain consistent when replay ends mid-turn vs. post-`TurnEnd` vs. on `lost == true`.
2. **Regression tests (`agents-plugin-tool/internal/wsagent/`):**
   - Add deterministic unit/recovery tests covering:
     1. Child with `TurnOpen == true` reattaching to a live holder (`lost == false`, `TurnStart` skipped because `ev.Seq <= TurnStartSeq`, no `TurnEnd` yet): parent receives NO premature `TurnDone`, holder stays alive, and parent receives the real `TurnDone` with final reply only after the subsequent `TurnEnd` arrives.
     2. Child whose `TurnEnd` *did* occur during daemon downtime (`boundary == true` during replay): parent still receives `TurnDone` cleanly on `replayDone`.
     3. Child whose replay had ring-wrap/gap (`lost == true`, `holder.go#L462-L465`, `runner_reattach.go#L374`) while `TurnOpen == true` reconciles via `c.probeWorkerRecovery()` (`runner_reattach.go#L389-L394`, `#L484-L522`), and a child whose holder exited while down settles via `processGone()` / `processExitedWithoutRecovery()` (`runner_reattach.go#L341`, `runner_events_process.go#L50-L61,L99-L124`) rather than hanging.
     4. Existing `TestHeldWorkersCompleteAcrossRunnerReplacement`, `worker_rejoin_test.go`, and `acp_recovery_test.go` stay green.
3. **Verification:**
   - Run `go test -race -p 2 -parallel 4 ./internal/wsagent/...` and `go vet ./internal/wsagent/...` on `w5090` via `ws/exec.locked` with explicit `sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]`.
   - Record `### Result` and report `next: merge`.

### Result (fe6e7e0f) - 2026-12-14

**Landed** (`fda129d35f..fe6e7e0f`):
- `2cecabaa`: in `conv.replayDone` (`runner_reattach.go`), a child (`!rec.Lead && rec.Parent != nil`) with `rec.TurnOpen && !c.turn && !lost && !boundary` now restores the in-flight turn with `c.beginTurn(true)`, instead of settling an empty `TurnDone`. `c.reply` is saved and restored across the call, because `beginTurn` clears it. `replayTurnError` needs no such handling: only a quiet `endTurn` sets it, so it is non-empty only when `boundary` is true. `boundary == true` and `lost` (dead-ACP) still settle as before, and `lost && TurnOpen` still takes `wrapHold` + `probeWorkerRecovery`.
- `d224abe6`: `worker_rejoin_open_turn_test.go` adds two tests:
  - `TestHeldChildOpenTurnReattachWithoutBoundaryStaysInFlight` has subtests `claude/absent_turn_start`, `claude/skipped_turn_start_preserves_quiet_reply`, `claude/direct_replay_done_turn_false_stays_in_flight` and `codex/absent_turn_start`.
  - `TestHeldChildOpenTurnLostReplayAndDeadHolderSettle` has subtests `replay_lost_enters_probe_worker_recovery/{trim,gap}`, `exited_holder_while_down_settles` and `vanished_holder_while_down_settles`.
- `fe6e7e0f`: the comment now marks the guard as defensive.

**Finding: the root-cause chain in the Background is incomplete.** On `develop`, `startConvWithCursor` (`runner_conversation.go:397-402`, present since `b259dcba`/`e09f5f20`) already sets `c.turn = true` for a held child with `TurnOpen` before `reattach()`. `reattach()` has one caller (`runner_conversation.go:406`). During replay, `c.turn` is cleared only by `endTurn`, which sets `replayBoundary`, or by process-exit paths. A skipped `TurnStart` (`seq <= TurnStartSeq`) therefore leaves `c.turn` true, and no production rejoin reaches the old empty settle with `!boundary`. The end-to-end subtests pass both before and after the fix. Only `direct_replay_done_turn_false_stays_in_flight`, which forces `c.turn = false` and calls `replayDone(false)`, fails before the fix and passes after it. Both reviewers confirmed this. The fix stays as a defensive alignment with the `processExited` boundary gate (`runner_events_process.go:52`). If a premature child `TurnDone` on restart was actually observed, its cause is still unknown. One candidate is a replayed boundary that belongs to an inner harness sub-turn (`boundary == true`), which this ticket deliberately leaves settling.

**Verification:**
- `go vet ./internal/wsagent/...`: pass.
- `go test -race -p 2 -parallel 4 -count=1 -timeout 40m ./internal/wsagent/...`: ok (371s).
- `gofmt -l internal/wsagent/` lists only pre-existing, untouched `backend.go` and `runner_final_reply_test.go`.
- These ran locally through `ws/exec.locked`, because the `w5090` remote profile is not configured on this machine.
- Review (lite, plus performance:medium): clean, with only minor findings (reachability and the comment, now addressed).
