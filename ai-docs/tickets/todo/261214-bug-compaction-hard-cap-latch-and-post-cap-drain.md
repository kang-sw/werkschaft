---
title: 하드캡 영구 래치 회귀(fe146aa04a)·실패/중단 래치 고착·3회 상한 후 묵은 알림 재기동 차단 및 ACP 압축 steer 관측성 보강
related:
  261214-bug-compaction-ui-status-indicator: related (overlaps on pooled_compaction.go abort paths and compaction.go CompactFailed handling; coordinate merge)
  261214-feat-trim-compaction-mechanical-context: related (touches wsagent compaction rotation paths; coordinate merge)
---

# Fix Hard-Cap Permanent Latch Regression, Failure/Stop Latch Leaks, Post-Cap Stale Inbox Drain, and ACP Compaction Steer Observability

## Background

During live operation on daemon `b6d0434352e3` (whose compaction, inbox, and ACP code is identical to `develop` `HEAD`), worker `id:curvykennelcannabisoutpour` (`agy.medium`, `gemini-4-hydrogen`) reached `484,340 / 300K (161%)` without compacting. Cross-correlating the session's `audit`/`ring` timeline with `agents-plugin-tool/internal/wsagent/` and `internal/wsinbox/` confirmed four interacting P0 defects affecting both leads and workers:

1. **Permanent hard-cap latch regression (`fe146aa04a` on 2026-12-13):**
   - `9e73fd8f4d` added `c.resetHardOverflow()` inside `kickInput()`'s `if ordinary` block, and 25 minutes later `fe146aa04a` replaced it with only `c.compactNoShrink = 0; c.compactPostRotationCheck, c.compactPostRotationNoShrink = false, 0` (`runner_conv_input.go:1001-1004`) to avoid clearing `c.compactFloorCheck`.
   - As a result, `compactHardHandled`, `compactHardIssued`, `compactHardSteered`, and Stage 2/zero-tool latches survive subsequent genuine owner/parent input. Once usage is `>= hard` without compaction, usage can never drop below hard (`disarmCompactionLatches`), so all automatic compaction paths (`stageHardCompaction` at `compaction.go:1376,1386`, `canSteerCompaction` at `:1937`, `escalateZeroToolOverflow` at `compaction_zero_tool.go:31`) stay permanently dead until manual `ws/compact` or process restart.
   - Furthermore, `kick()` (`runner_conv_input.go:491-515`) calls `c.compactIdle()` **before** `c.kickInput()`, and `if ordinary` runs **after** `sendNativePrompt`/`admitDurableTurn`, so clearing latches only after send still allows new input to enter an already-over-hard session without pre-turn compaction.
2. **Stuck latches on failure and turn cancellation:**
   - `compactHardIssued` is never cleared on `CompactFailed` (`compaction.go:2318-2326`), `compactIdle` nil-process/sync-rotation/standalone-prompt errors (`:1146-1154,1209-1231,1264-1287`), or pooled rotation abort/failure (`pooled_compaction.go:585-592,690-708`).
   - `cancelTurn()` (`runner_events_process.go:582-603`) sets `compactHardHandled = true` on `hadCompactIntent` without clearing `compactHardIssued`, `compactHardSteered`, `compactHardSteerID`, or zero-tool steer state.
   - `escalateHardOverflow` (`compaction.go:1468-1498`) does not check `compactHardHandled`, allowing repeated 3-boundary interrupts while turn-end compaction is latched off.
3. **Post-cap stale inbox drain & 34-minute trapped `capabilityGrantNotice`:**
   - `capabilityGrantNotice` (`capability_grant.go:540-549`) delivers via `r.Deliver` -> `sendFrom` -> `sendAdmitted` (`runner_operations.go:314`), writing a plain `wsinbox.Entry` with `Steer: false, EventID: ""`. Mid-turn workers only drain `Steer: true` entries (`children.go:576-600`, where the comment at `:595` is stale), and `compactIdle()` runs before inbox drain (`runner_conv_input.go:511-513`), trapping the grant notice across 3 automatic rotations for 34 minutes.
   - When Epoch 3 hit `compactTurnRotations >= 3` and aborted (`compaction_zero_tool.go:52-68`, `runner_events.go:676-680`), `finishEndedTurn` called `kick()` 8ms later. `compactIdle()` returned early on `compactHardHandled`, and `kickInput()` immediately drained the 34-minute-old `Capability grant g1` into a fresh unprotected turn on the uncompacted `>330K` session, riding to `484,340 (161%)`.
4. **ACP compaction steer observability gap:**
   - `acpProcess.steerCompaction` (`acp_process.go:310-331`) registers `m.steerText[id] = ""` (`acp_mapper.go:364-376`), intentionally suppressing `SteerAnswer` / `UserTaken` / `RingUser`, and `deliverCompactionSteer` logs nothing on success (`compaction.go:2010-2027`), leaving zero audit/log evidence of whether ACP compaction steers were sent, accepted, or refused.

## Decisions

- **(2912)=a — Core P0 4-axis bug fix scope:**
  - Fix all four verified P0 mechanisms together in one standalone bug ticket:
    1. Restore hard-cap latch clearing on genuine new owner/parent input (`fe146aa04a` regression fix, preserving `compactFloorCheck` and `compactNativeFallbackPercent`) and guarantee pre-turn compaction when an active session is already at or above hard.
    2. Fix failure/stop latch consistency across `CompactFailed`, rotation/pooled errors, `cancelTurn()`, and `escalateHardOverflow`.
    3. Block stale/system inbox notices from auto-restarting a worker after a 3-rotation cap abort (`compaction rotation cap reached`), and fix `capabilityGrantNotice` delivery so daemon grant notices do not sit trapped across compaction rotations.
    4. Add T0 audit/log observability for ACP compaction steer send, acceptance, and refusal without breaking ACP prompt-replacement or `RingUser` suppression.
  - *Rejected:* Bundling `agy` Stage 2 (3-boundary / 120% = 360K) tuning and `subagent-soft-compaction-steer-nudge` (`(2906)`) soft-steer work into this P0 ticket; splitting Axis 4 observability into a separate patch.
- **(2916)=ok — Compatibility Tier T0, standalone `bug` ticket placement, and `compaction.go` 80 KiB split coordination (`(3805)=a`):**
  - Compatibility tier: **T0 (transparent)** per `ai-docs/manuals/release-compatibility.md` — adding optional `SystemNotice bool` (`json:"systemNotice,omitempty"`) to `wsinbox.Entry` is ignored by older binaries per `wsinbox/inbox.go:72`, adding optional `SystemNotice bool` (`json:"system_notice,omitempty"`) to `QueuedInput` is ignored on decode, and `wsaudit.KindSystem` observability envelopes carry zero wire/store/UI breaking changes.
  - Standalone `bug` ticket `261214-bug-compaction-hard-cap-latch-and-post-cap-drain`, coordinated with `(3805)=a` and `git_merge_size.go:35,68` (`81,920`-byte hard merge-size limit; `compaction.go` is currently `92,714` bytes) by extracting hard-cap enforcement & mid-turn compaction steering (~14–15 KiB, `compaction.go:1367-1498` and `:1907-2128`) into a sibling file (e.g. `compaction_hardcap.go` or `compaction_steer.go`) so `compaction.go` drops comfortably below `81,920` bytes while keeping `finishExternalSessionRotation` and `compactEvent` in place to minimize merge overlap with `261214-bug-compaction-ui-status-indicator` and `261214-feat-trim-compaction-mechanical-context`.
- **(2917)=ok — Pre-turn latch clearing before `sendNativePrompt` (keeping `compactFloorCheck`), `CompactFailed`/`CommandError` loop guard, and `cancelTurn`/`escalateHardOverflow` alignment:**
  - Add `resetHardOverflowKeepFloor()` (clearing `compactHardHandled`, `compactHardIssued`, `compactHardSteered`, `compactHardSteerID`, `compactHardSteerAt`, `compactHardAtStart`, `compactHardBoundaries`, `compactHardStepPending`, `compactHardInterrupt`, `compactHardAbort`, `compactHardForce`, and `compactZeroTool*` while preserving `compactFloorCheck` and `compactNativeFallbackPercent`) and call it in `kickInput()` **after** `nextTurn(queue)` confirms genuine external ordinary input and **before** `sendNativePrompt`/`admitDurableTurn` (re-queuing drained inputs in `c.rec.Queued` and running `stageHardCompaction(false, false)` + `compactIdle()` when `c.proc != nil && c.compactNote == "" && c.compactUsageFresh && c.aboveCompactHard()`, plus keeping post-send clear inside `if ordinary` and clearing latches on genuine mid-turn non-notice steer).
  - Clear `compactHardIssued = false` in `compactEvent(CompactFailed)` and pre-`CompactStart`/pooled error-abort paths (with native `/compact` `CommandError` on live `c.aboveCompactHard()` setting `compactHardHandled = true` until next `TurnStart` or genuine ordinary input to prevent a tight `CommandError -> kick() -> /compact` retry loop).
  - Clear `compactHardIssued`, `compactHardSteered`, `compactHardSteerID`, and zero-tool state in `cancelTurn()` (keeping `compactHardHandled = true` only until next genuine ordinary input), and guard `escalateHardOverflow` on `!c.compactHardHandled || pendingFallbackRotate`.
  - *Rejected:* Clearing latches only inside `if ordinary` after `sendNativePrompt` (misses the current turn's `compactIdle()` check and still injects input into an already-overflowed session); clearing `compactFloorCheck` on ordinary input; allowing `CommandError` to re-trigger `/compact` in a tight loop.
- **(2918)=ok — Worker cap-abort fence draining/dropping stale notices (avoiding parent `keepsAwakeLocked` pin), `capabilityGrantNotice` `Steer: true` + `SystemNotice: true`, and T0 ACP steer audit envelopes:**
  - Record a worker cap-abort fence (`compactCapAborted`, timestamp, send watermark) on `compaction rotation cap reached`; when `!c.rec.Lead && c.compactCapAborted` and `kick()`/`kickInput()` finds only system notices (`SystemNotice || EventID != "" || Cron != nil`) or pre-abort stale inbox items (no genuine post-abort owner/parent recovery message or `ws/compact`), drain and drop those stale/system entries without calling `startProcess()` or resetting `compactTurnRotations`, and advance `voidCancelled()`.
  - Mark `capabilityGrantNotice` with `Steer: true` and `SystemNotice: true` (excluding `SystemNotice` from `workerInstruction`, respecting `holdsNotices(ctl)` on both workers and leads, calling `c.signalInbox()` when `postCompact` begins a turn with `c.held > 0`, and fixing the stale comment at `children.go:595`).
  - Keep `acpProcess.steerCompaction` returning `""` with `m.steerText[id] = ""` (preserving Stage 2 boundary counting and `RingUser` suppression) while tracking `compactionSteers` IDs in `acpMapper` (`acp_mapper.go`) and emitting T0 `wsaudit.KindSystem` envelopes (`compaction_steer_sent`, `compaction_steer_accepted`, `compaction_steer_refused`) + concise daemon logs via `auditSyntheticRecorder` and `c.r.opts.Log`.
  - *Rejected:* Leaving stale/system notices held in `c.inbox` after worker cap-abort (leaves `c.held > 0` / `c.sends > c.settled.mark`, keeping `keepsAwakeLocked()` true and pinning the parent awake indefinitely); writing non-empty text to `m.steerText[id]` (would emit fake `RingUser` chat bubbles and break ACP Stage 2 boundary counting).

## Constraints

- **Required manuals (read before editing matching paths per `AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/` — event-driven synchronization, zero `time.Sleep`, `TestTestwaitRatchet`, `-race`)
- **File size limit:** `agents-plugin-tool/internal/wsagent/compaction.go` is currently `92,714` bytes (`>= 81,920`-byte `defaultMergeSizeHardBytes` in `internal/mcp/git_merge_size.go:35,68`). Any edit to `compaction.go` must leave it under `81,920` bytes via cohesive extraction without moving `finishExternalSessionRotation`.
- **Landing overlap:** `261214-bug-compaction-ui-status-indicator` edits `pooled_compaction.go:585-609` and `compaction.go:2318-2326` (`CompactStart`/`CompactFailed` emission), and `261214-feat-trim-compaction-mechanical-context` edits `wsagent` compaction rotation paths. Ensure `pooled_compaction.go` `CompactFailed` routes through `compactEvent(CompactFailed)` and rebase cleanly against whichever lands first.
- **Deliberately untouched scope:**
  - Do not change `agy` Stage 2 `SingleHardCompactionSteer`, 3-boundary, or `120%` (`native_fallback_percent`) threshold policy.
  - Do not bundle `subagent-soft-compaction-steer-nudge` (`(2906)`) soft pre-hard worker steer changes.
  - Preserve `compactFloorCheck` progression across reload and restore delivery (`compaction_floor.go`, `compaction_delivery.go`).
  - Preserve ACP `steerCompaction` returning `""` with empty `m.steerText[id]` so Stage 2 boundary counting and `RingUser` suppression stay intact.

## Phases

### Phase 1: Fix hard-cap latch survival, failure/stop latch consistency, post-cap stale drain, capability-grant delivery, and ACP steer observability

1. **Extract hard-cap / steer helpers from `compaction.go` and fix Axis 1 (`fe146aa04a` regression + pre-turn compaction):**
   - Extract hard-cap enforcement and mid-turn compaction steer helpers (`compaction.go:1367-1498`, `:1907-2128`) into a sibling file in `internal/wsagent/` so `compaction.go` drops below `81,920` bytes while keeping `finishExternalSessionRotation` and `compactEvent` in place.
   - Implement `resetHardOverflowKeepFloor()` and wire pre-turn clearing + `stageHardCompaction(false, false)` / `compactIdle()` in `runner_conv_input.go` before `sendNativePrompt`/`admitDurableTurn` on genuine external ordinary input, plus post-send clear and genuine mid-turn steer clear while preserving `compactFloorCheck` and `compactNativeFallbackPercent`.
2. **Fix Axis 2 (failure/stop latch consistency):**
   - Clear `compactHardIssued` in `compactEvent(wslive.CompactFailed)` (`compaction.go:2318-2326`), `compactIdle` nil-process/sync/standalone error branches (`compaction.go:1146-1154,1209-1231,1264-1287`), and `pooled_compaction.go` abort/error paths (`:585-592,690-708`), guarding live native `/compact` `CommandError` (`runner_events.go:380-396`) against tight retry loops.
   - Update `cancelTurn()` (`runner_events_process.go:582-603`) to clear `compactHardIssued`, `compactHardSteered`, `compactHardSteerID`, and zero-tool steer state while retaining `compactHardHandled = true` only until next genuine ordinary input.
   - Guard `escalateHardOverflow` (`compaction.go:1468-1498`) with `compactHardHandled` (allowing `pendingFallbackRotate`).
3. **Fix Axis 3 (worker cap-abort fence + `capabilityGrantNotice` delivery):**
   - Add T0 `SystemNotice bool` to `wsinbox.Entry` (`wsinbox/inbox.go`) and `QueuedInput` (`runner_queued_inbox.go`), excluding system notices from `workerInstruction` (`runner_conv_input.go:747`, `children.go:612`) and guarding lead `steer()` (`runner_inbox_steer.go:38`) against replacing active MCP calls for system notices.
   - Record the worker cap-abort fence on `compaction rotation cap reached` (`compaction_zero_tool.go:52-68`, `runner_events.go:676-695`); drain/drop stale pre-abort and system-notice-only inbox entries without waking the worker or resetting `compactTurnRotations`, advancing `voidCancelled()` so the parent is not pinned awake, while allowing genuine post-abort parent/owner recovery or `ws/compact` to clear the fence and compact cleanly.
   - Update `capabilityGrantNotice` (`capability_grant.go:540-549`) to deliver with `Steer: true` and `SystemNotice: true`, signal inbox after `postCompact` when `c.held > 0`, and correct the stale comment at `children.go:595`.
4. **Fix Axis 4 (T0 ACP compaction steer observability):**
   - Track `compactionSteers map[string]bool` in `acpMapper` (`acp_mapper.go`, cleanup in `promptDropped`, `acp_mapper_session.go`, `acp_mapper_turn.go`) and emit `compactSteerReply` on prompt-replacement takeover, self-steer completion, or JSON-RPC refusal without emitting `SteerAnswer` / `UserTaken` / `RingUser`.
   - Record `wsaudit.KindSystem` envelopes (`compaction_steer_sent`, `compaction_steer_accepted`, `compaction_steer_refused`) via `auditSyntheticRecorder` and concise daemon log lines via `c.r.opts.Log`.
5. **Verification:**
   - Update and add `-race` tests across `internal/wsagent/` (`compaction_hardcap_test.go`, `compaction_budget_regression_test.go`, `compaction_checkpoint_retention_test.go`, `compaction_zero_tool_test.go`, `compaction_queued_hardcap_test.go`, grant delivery test file, `acp_recovery_test.go`, `acp_steer_turn_end_test.go`) and `internal/wsinbox/inbox_test.go` covering all four axes, `compactFloorCheck` survival, `keepsAwakeLocked` release after dropped stale notices, and `CommandError` non-looping.
   - Confirm `compaction.go` is `< 81,920` bytes; run `gofmt`, `go vet`, `GOOS=windows go vet`, `TestTestwaitRatchet`, and package `-race` suites (`internal/wsagent/...`, `internal/wsinbox/...`) via `ws/exec.locked` (without `lane`).
