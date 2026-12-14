---
title: 하드캡 영구 래치 회귀(fe146aa04a)·실패/중단 래치 고착·3회 상한 후 묵은 알림 재기동 차단 및 ACP 압축 steer 관측성 보강
related:
  261214-bug-compaction-ui-status-indicator: related (overlaps on pooled_compaction.go abort paths and compaction.go CompactFailed handling; coordinate merge)
  261214-feat-trim-compaction-mechanical-context: related (touches wsagent compaction rotation paths; coordinate merge)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8f27ad7461c91b12
sage-review-completeness-reviewed: 8f27ad7461c91b12
completed: 2026-12-14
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
   - `capabilityGrantNotice` (`capability_grant.go:540-549`) delivers via `r.Deliver` -> `sendFrom` -> `sendAdmitted` (`runner_operations.go:314`), writing a plain `wsinbox.Entry` with `Steer: false, EventID: ""`. Mid-turn workers only drain `Steer: true` entries (`children.go:576-600`, where the comment at `:593-594` is stale), and `compactIdle()` runs before inbox drain (`runner_conv_input.go:511-513`), trapping the grant notice across 3 automatic rotations for 34 minutes.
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
  - Standalone `bug` ticket `261214-bug-compaction-hard-cap-latch-and-post-cap-drain`, coordinated with `(3805)=a` and `git_merge_size.go:36,68` (`80 * 1024` = `81,920`-byte merge-size hard threshold — `git.merge` only warns, the limit is enforced by `(3805)=a` policy; `compaction.go` is currently `92,714` bytes) by extracting hard-cap enforcement & mid-turn compaction steering (~14–15 KiB, `compaction.go:1367-1498` and `:1907-2128`) into a sibling file (e.g. `compaction_hardcap.go` or `compaction_steer.go`) so `compaction.go` drops comfortably below `81,920` bytes while keeping `finishExternalSessionRotation` and `compactEvent` in place to minimize merge overlap with `261214-bug-compaction-ui-status-indicator` and `261214-feat-trim-compaction-mechanical-context`.
- **(2917)=ok — Pre-turn latch clearing before `sendNativePrompt` (keeping `compactFloorCheck`), `CompactFailed`/`CommandError` loop guard, and `cancelTurn`/`escalateHardOverflow` alignment:**
  - Add `resetHardOverflowKeepFloor()` (clearing `compactHardHandled`, `compactHardIssued`, `compactHardSteered`, `compactHardSteerID`, `compactHardSteerAt`, `compactHardAtStart`, `compactHardBoundaries`, `compactHardStepPending`, `compactHardInterrupt`, `compactHardAbort`, `compactHardForce`, and `compactZeroTool*` while preserving `compactFloorCheck` and `compactNativeFallbackPercent`) and call it in `kickInput()` **after** `nextTurn(queue)` confirms genuine external ordinary input and **before** `sendNativePrompt`/`admitDurableTurn` (re-queuing drained inputs in `c.rec.Queued` and running `stageHardCompaction(false, false)` + `compactIdle()` when `c.proc != nil && c.compactNote == "" && c.compactUsageFresh && c.aboveCompactHard()`, plus keeping post-send clear inside `if ordinary` and clearing latches on genuine mid-turn non-notice steer).
  - Clear `compactHardIssued = false` in `compactEvent(CompactFailed)` and pre-`CompactStart`/pooled error-abort paths (with native `/compact` `CommandError` (`runner_events.go:370-391`) arriving while a native `/compact` is pending setting a dedicated `compactNativeFailed` flag, cleared on the next `TurnStart` or genuine ordinary input; while it is set, `compactIdle`/`stageHardCompaction` do not restage native `/compact`, which prevents a tight `CommandError -> kick() -> /compact` retry loop, while the next turn's fresh usage sample still restages compaction if the session remains above hard — so compaction fires at each turn boundary while over hard, never repeatedly within one turn).
  - Clear `compactHardIssued`, `compactHardSteered`, `compactHardSteerID`, and zero-tool state in `cancelTurn()` (keeping `compactHardHandled = true` only until next genuine ordinary input), and guard `escalateHardOverflow` on `!c.compactHardHandled || pendingFallbackRotate`.
  - Reopened and re-confirmed by the owner (2026-12-14): the guard trigger changed from live `c.aboveCompactHard()` to `compactNativeFailed`, because `aboveCompactHard()` requires `compactUsageFresh`, which `compactEvent(CompactStart)` clears (`compaction.go:2315`) before native `/compact` runs, leaving the original trigger dead code.
  - *Rejected:* Clearing latches only inside `if ordinary` after `sendNativePrompt` (misses the current turn's `compactIdle()` check and still injects input into an already-overflowed session); clearing `compactFloorCheck` on ordinary input; allowing `CommandError` to re-trigger `/compact` in a tight loop; keying the `CommandError` guard on live `c.aboveCompactHard()` (dead after `CompactStart` clears `compactUsageFresh`).
- **(2918)=ok — Worker cap-abort fence draining/dropping stale notices (avoiding parent `keepsAwakeLocked` pin), `capabilityGrantNotice` `Steer: true` + `SystemNotice: true`, and T0 ACP steer audit envelopes:**
  - Record a worker cap-abort fence (`compactCapAborted`, timestamp, send watermark) on `compaction rotation cap reached`; when `!c.rec.Lead && c.compactCapAborted` and `kick()`/`kickInput()` finds only system notices (`SystemNotice || EventID != "" || Cron != nil`) or pre-abort stale inbox items (no genuine post-abort owner/parent recovery message or `ws/compact`), drain and drop those stale/system entries without calling `startProcess()` or resetting `compactTurnRotations`, and advance `voidCancelled()`.
  - Mark `capabilityGrantNotice` with `Steer: true` and `SystemNotice: true` (excluding `SystemNotice` from `workerInstruction`, respecting `holdsNotices(ctl)` on both workers and leads, calling `c.signalInbox()` when `postCompact` begins a turn with `c.held > 0`, and fixing the stale comment at `children.go:593-594`).
  - Keep `acpProcess.steerCompaction` returning `""` with `m.steerText[id] = ""` (preserving Stage 2 boundary counting and `RingUser` suppression) while tracking `compactionSteers` IDs in `acpMapper` (`acp_mapper.go`) and emitting T0 `wsaudit.KindSystem` envelopes (`compaction_steer_sent`, `compaction_steer_accepted`, `compaction_steer_refused`) + concise daemon logs via `auditSyntheticRecorder` and `c.r.opts.Log`.
  - *Rejected:* Leaving stale/system notices held in `c.inbox` after worker cap-abort (leaves `c.held > 0` / `c.sends > c.settled.mark`, keeping `keepsAwakeLocked()` true and pinning the parent awake indefinitely); writing non-empty text to `m.steerText[id]` (would emit fake `RingUser` chat bubbles and break ACP Stage 2 boundary counting).
- **(2933) [technical] — Pre-turn reset also restarts the rotation budget on genuine external input:**
  - On genuine external ordinary input (the same `nextTurn(queue)` gate as `(2917)`), the pre-turn reset also sets `compactTurnRotations = 0` and `compactNoShrink = 0` **before** `stageHardCompaction(false, false)`, so a session capped by `compaction rotation cap reached` can compact before the new input is sent; this matches the existing rule that only external input or explicit parent recovery starts another budget. The re-queue → `compactIdle()` path is one-shot per input batch: when staging produces no `compactPending` (`compactionBudgetError` at `compaction.go:1388-1393` or the `compactUnsupported` note path at `:1394-1404`), the drained input is delivered on the current session instead of being re-queued again.
  - *Rejected:* Resetting `compactTurnRotations` only in the post-send `if ordinary` block (`runner_conv_input.go:1001`) — `compactionBudgetError` would re-latch `compactHardHandled` before staging, so the input either rides into the overflowed session (the bug) or re-enters `kickInput` and spins.
- **(2934) [technical] — Cap-abort fence coverage beyond the inbox:**
  - The `(2918)` fence classifies every wake source `kickInput` uses: inbox entries and `c.rec.Mail` follow the same rule (system notices and items that arrived before the abort watermark are drained through the normal drain bookkeeping and dropped; items arriving after the abort are genuine recovery). `wsmeeting` `Deliver` entries (`wsmeeting/hub.go:320`) are ordinary, non-system entries subject to the same watermark rule. Non-parked child reports (`c.rec.Reports`, `reportsWake`) are deliverables, not stale chatter: they are retained without starting a turn and delivered on the next genuine recovery turn (they do not hold `keepsAwakeLocked()` at `agent_admission.go:193-196`, whereas retained `c.rec.Mail` would).
  - The fence runs only after `compactIdle()` has returned without holding the inbox, so the `049c21d9c6` rule (inbox held while `summaryPending`/`compactCommand` is set) is preserved. Dropping goes through the normal drain so `held`/`heldExec` are decremented (keeping `04593eed5f` exec-held report admission from staying pinned), and every dropped entry is recorded in a concise daemon log line plus a `wsaudit.KindSystem` envelope (`compaction_cap_fence_dropped`) naming its kind and sender. Because `c.rec.Mail` has no send counter, its pre-abort set is the mail identities snapshotted into the fence at abort time; dropped mail is still settled through the remote-chat hook (`submittedRemoteMail` → `RemoteMail.SubmittedMail`, `remote_mail.go:30-36`, as `runner_conv_input.go:995-998` does for mail taken into a turn) so a remote-chat sender's message does not stay pending.
  - *Rejected:* Dropping pre-abort child reports (loses delivered work); retaining pre-abort mail (keeps `len(c.rec.Mail) > 0` and pins the parent awake, the failure `(2918)` rejected).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/; event-driven synchronization, zero `time.Sleep`, `TestTestwaitRatchet`, `-race`)
- **File size limit:** `agents-plugin-tool/internal/wsagent/compaction.go` is currently `92,714` bytes (`>= 81,920`-byte `defaultMergeSizeHardBytes` in `internal/mcp/git_merge_size.go:36,68`; `git.merge` emits an advisory warning, and `(3805)=a` makes staying under it binding). Any edit to `compaction.go` must leave it under `81,920` bytes via cohesive extraction without moving `finishExternalSessionRotation`.
- **Landing overlap:** `261214-bug-compaction-ui-status-indicator` edits `pooled_compaction.go:585-609` and `compaction.go:2318-2326` (`CompactStart`/`CompactFailed` emission), and `261214-feat-trim-compaction-mechanical-context` edits `wsagent` compaction rotation paths. Ensure `pooled_compaction.go` `CompactFailed` routes through `compactEvent(CompactFailed)` and rebase cleanly against whichever lands first. Whichever of this ticket and `261214-bug-compaction-ui-status-indicator` lands second re-checks that `compaction.go` stays under `81,920` bytes (about 4 KB headroom after the planned extraction) and that every new early-start abort exit (including the indicator ticket's `CompactStart` before `retireBeforeSummary`) passes through `compactEvent(CompactFailed)` so the `compactHardIssued` clear covers it.
- **`fe146aa04a` latch rationale:** `compactNativeFallbackPercent` is a config value loaded in `compaction_fallback.go:29-38` that `resetHardOverflow` never touched, so preserving it is a no-op; the commit's "retained native-fallback" concern may instead live in a latch `resetHardOverflowKeepFloor` clears (e.g. `compactHardIssued` suppressing a repeated `compactUnsupported` note or `lastErr`). Before finalizing the clear list, run the `fe146aa04a`-era suites (`compaction_fallback_test.go`, `compaction_zero_tool_test.go`, `compaction_checkpoint_retention_test.go`) with the new reset in place, and keep any latch whose clearing breaks them out of the list.
- **Line anchors** cite pre-extraction `develop` positions; after the `compaction.go` split and either related ticket landing, the named functions/symbols are authoritative.
- **Deliberately untouched scope:**
  - Do not change `agy` Stage 2 `SingleHardCompactionSteer`, 3-boundary, or `120%` (`native_fallback_percent`) threshold policy.
  - Do not bundle `subagent-soft-compaction-steer-nudge` (`(2906)`) soft pre-hard worker steer changes.
  - Preserve `compactFloorCheck` progression across reload and restore delivery (`compaction_floor.go`, `compaction_delivery.go`).
  - Preserve ACP `steerCompaction` returning `""` with empty `m.steerText[id]` so Stage 2 boundary counting and `RingUser` suppression stay intact.

## Prior Decisions

- 04593eed5f (2026-12-14, commit): "Bug B1: wsagent/runner_conv_input.go & children.go keep report admission held while sibling open children, active exec, or compaction remain active; policy ask (2892) stays open for owner decision." — bearing: constrains
- 049c21d9c6 (2026-12-14, 261213-feat-compaction-medium-lever-and-transcript-search): "Preserved: compactCommand, summaryPending and cmpActive stay set and the inbox stays held across retire, read, summarize and respawn." — bearing: constrains

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | wsagent compaction.go, runner_conv_input.go, runner_events_process.go, pooled_compaction.go, capability_grant.go, acp_*.go; wsinbox/inbox.go |
| scope.surface | cross-module | wsinbox.Entry gains SystemNotice (wsinbox/inbox.go:206 Steer field neighbor); wsagent QueuedInput |
| scope.new_public_symbol | yes | wsinbox.Entry.SystemNotice exported field; none present yet (empty grep) |
| scope.new_type_contract | yes | Entry.SystemNotice, QueuedInput.SystemNotice, acpMapper.compactionSteers, compactCapAborted |
| scope.test_surface | existing | compaction_hardcap_test.go, compaction_queued_hardcap_test.go, compaction_zero_tool_test.go, acp_recovery_test.go; new compaction_hardcap/steer sibling files absent |
| complexity.reuse_points | confirmed | auditSyntheticRecorder/audit_capture.go KindSystem, resetHardOverflow compaction.go:1453, steerWorker children.go |
| complexity.side_effect_risk | high | latch lifecycle, inbox drain and keepsAwakeLocked agent_admission.go:193 affect every lead and worker |
| risk.correctness | high | interacting latches across kick, cancelTurn, CommandError and pooled rotation; loop-guard needed |
| risk.fit | moderate | compaction.go is 92714 bytes over 81920 limit; extraction must avoid overlap with the ui-status-indicator ticket |
| risk.test | high | concurrency paths need event-driven -race tests per testing.md; no sleeps |
| risk.security_or_contract | moderate | T0 optional wire fields; grant notice delivery semantics change |

## Phases

### Phase 1: Fix hard-cap latch survival, failure/stop latch consistency, post-cap stale drain, capability-grant delivery, and ACP steer observability

1. **Extract hard-cap / steer helpers from `compaction.go` and fix Axis 1 (`fe146aa04a` regression + pre-turn compaction):**
   - Extract hard-cap enforcement and mid-turn compaction steer helpers (`compaction.go:1367-1498`, `:1907-2128`) into a sibling file in `internal/wsagent/` so `compaction.go` drops below `81,920` bytes while keeping `finishExternalSessionRotation` and `compactEvent` in place.
   - Implement `resetHardOverflowKeepFloor()` and wire pre-turn clearing + `stageHardCompaction(false, false)` / `compactIdle()` in `runner_conv_input.go` before `sendNativePrompt`/`admitDurableTurn` on genuine external ordinary input, plus post-send clear and genuine mid-turn steer clear while preserving `compactFloorCheck` and `compactNativeFallbackPercent`; the pre-turn reset also restarts the rotation budget (`compactTurnRotations`, `compactNoShrink`) and the re-queue path is one-shot per `(2933)`.
2. **Fix Axis 2 (failure/stop latch consistency):**
   - Clear `compactHardIssued` in `compactEvent(wslive.CompactFailed)` (`compaction.go:2318-2326`), `compactIdle` nil-process/sync/standalone error branches (`compaction.go:1146-1154,1209-1231,1264-1287`), and `pooled_compaction.go` abort/error paths (`:585-592,690-708`), guarding native `/compact` `CommandError` (`runner_events.go:370-391`) against tight retry loops per the `(2917)` `compactNativeFailed` trigger.
   - Update `cancelTurn()` (`runner_events_process.go:582-603`) to clear `compactHardIssued`, `compactHardSteered`, `compactHardSteerID`, and zero-tool steer state while retaining `compactHardHandled = true` only until next genuine ordinary input.
   - Guard `escalateHardOverflow` (`compaction.go:1468-1498`) with `compactHardHandled` (allowing `pendingFallbackRotate`).
3. **Fix Axis 3 (worker cap-abort fence + `capabilityGrantNotice` delivery):**
   - Add T0 `SystemNotice bool` to `wsinbox.Entry` (`wsinbox/inbox.go`) and `QueuedInput` (`runner_queued_inbox.go`), excluding system notices from `workerInstruction` (`runner_conv_input.go:744-753`, `children.go:609-619`) and guarding lead `steer()` (`runner_inbox_steer.go:38`) against replacing active MCP calls for system notices.
   - Record the worker cap-abort fence on `compaction rotation cap reached` (`compaction_zero_tool.go:52-68`, `runner_events.go:676-695`); drain/drop stale pre-abort and system-notice-only inbox entries without waking the worker or resetting `compactTurnRotations`, advancing `voidCancelled()` so the parent is not pinned awake, while allowing genuine post-abort parent/owner recovery or `ws/compact` to clear the fence and compact cleanly; apply the fence to `c.rec.Mail`, `wsmeeting` entries, and child reports and log/audit drops per `(2934)`.
   - Update `capabilityGrantNotice` (`capability_grant.go:540-549`) to deliver with `Steer: true` and `SystemNotice: true`, signal inbox after `postCompact` when `c.held > 0`, and correct the stale comment at `children.go:593-594` ("Every Runner.Send to this worker is marked for steering").
4. **Fix Axis 4 (T0 ACP compaction steer observability):**
   - Track `compactionSteers map[string]bool` in `acpMapper` (`acp_mapper.go`, cleanup in `promptDropped`, `acp_mapper_session.go`, `acp_mapper_turn.go`) and emit `compactSteerReply` on prompt-replacement takeover, self-steer completion, or JSON-RPC refusal without emitting `SteerAnswer` / `UserTaken` / `RingUser`.
   - Record `wsaudit.KindSystem` envelopes (`compaction_steer_sent`, `compaction_steer_accepted`, `compaction_steer_refused`) via `auditSyntheticRecorder` and concise daemon log lines via `c.r.opts.Log`.
5. **Verification:**
   - Update and add `-race` tests across `internal/wsagent/` (`compaction_hardcap_test.go`, `compaction_budget_regression_test.go`, `compaction_checkpoint_retention_test.go`, `compaction_zero_tool_test.go`, `compaction_queued_hardcap_test.go`, grant delivery test file, `acp_recovery_test.go`, `acp_steer_turn_end_test.go`) and `internal/wsinbox/inbox_test.go` covering all four axes, `compactFloorCheck` survival, `keepsAwakeLocked` release after dropped stale notices, and `CommandError` non-looping.
   - Acceptance scenarios (each a `-race` test with event-driven synchronization):
     - Axis 1: a latched session at or above hard receives genuine owner/parent input → compaction is staged and completes before that input is sent, and the input then lands on the compacted session; `compactFloorCheck` is unchanged.
     - Axis 1 / `(2933)`: cap abort (`compactTurnRotations >= 3`) → genuine parent message → pre-turn rotation runs → input delivered on the new session; with compaction unavailable, input is delivered once without re-queue spin.
     - Axis 2: `CompactFailed`, pooled abort, and `cancelTurn` each leave `compactHardIssued`/steer state cleared so the next turn boundary can restage; native `/compact` `CommandError` sets `compactNativeFailed` and does not re-issue `/compact` before the next `TurnStart` or genuine input, while a fresh above-hard usage sample on the next turn restages compaction (one attempt per turn boundary); `escalateHardOverflow` does not interrupt while `compactHardHandled` is set (except `pendingFallbackRotate`).
     - Axis 3: after a worker cap abort, a pre-abort grant notice, exec notice, and pre-abort mail are dropped without `startProcess()` (dropped remote-chat mail is settled through the remote-chat hook, not left pending), `compactTurnRotations` is unchanged, `keepsAwakeLocked()` turns false, and a drop log/audit record exists; a pre-abort child report is retained and delivered on the next genuine recovery turn; a mid-turn `capabilityGrantNotice` is steered into the running worker turn and not recorded as a worker instruction.
     - Axis 4: an ACP compaction steer yields `compaction_steer_sent` and then exactly one of `compaction_steer_accepted`/`compaction_steer_refused`, with no `SteerAnswer`/`UserTaken`/`RingUser` emitted.
   - Run the `fe146aa04a`-era suites named under Constraints with the new reset.
   - Confirm `compaction.go` is `< 81,920` bytes; run `gofmt`, `go vet`, `GOOS=windows go vet`, `TestTestwaitRatchet`, and package `-race` suites (`internal/wsagent/...`, `internal/wsinbox/...`) via `ws/exec.locked` (without `lane`).

### Result (a5122c1c8e) - 2026-12-14

Landed on `impl/develop/wand-same-till` (`7f35c21e10..a5122c1c8e`):

**Extraction (`a75ea30baa`).** Hard-cap enforcement moved to `compaction_hardcap.go` and mid-turn steering to `compaction_steer.go`, as pure moves. `finishExternalSessionRotation` and `compactEvent` stay in `compaction.go`, which is now 78,284 bytes (under 81,920).

**Shared base (`67fc4e1671`).** Added `resetHardOverflowKeepFloor`, `noteGenuineExternalInput` and `genuineExternalInput`. Added the conv fields `compactPreTurnStaged` and `compactCapAborted`, plus the hold flag later renamed `compactFailHold`. Added T0 optional `SystemNotice` to `wsinbox.Entry` (`systemNotice`) and `QueuedInput` (`system_notice`); `Normalize` copies it.

**Axis 1 (`f4c0f0bd30`).** kickInput now calls `preTurnHardCompaction` after `nextTurn`, before anything is sent. On genuine external input it:
- restarts the hard-cap budget (latches, `compactTurnRotations` and `compactNoShrink`; `compactFloorCheck` is kept);
- stages the hard compaction and re-queues the input behind it, once per batch. If no compaction can be staged (rotation budget, unsupported), the input goes out once on the current session.

Genuine mid-turn steers (`steeredGenuine`: not a system, exec or cron notice) also reset the budget, except while a daemon hard interrupt or abort owns the turn.

**Axis 2 (`f4c0f0bd30` and `065b1d5984`).**
- Every compaction failure or abort exit now calls `holdFailedCompaction()`. It clears `compactHardIssued` and sets `compactFailHold`. The covered exits:
  - `compactEvent(CompactFailed)`;
  - the `compactIdle` nil-process, released-input and rotate-error exits;
  - all five `pooled_compaction.go` aborts, including `failEarlyCompactStart`, which handles the early `CompactStart` before `retireBeforeSummary`;
  - the `deferCompactRotation` error callback;
  - native `/compact` `CommandError`.
- `compactFailHold` replaces the planned `compactNativeFailed`. It stops `stageHardCompaction` from restaging until `CompactStart`, the next `TurnStart`, or genuine input clears it. A failed compaction therefore restages once per turn boundary and never loops inside an idle period, which keeps `TestCompactionFailureLatchesUntilExplicitRetry` passing unchanged.
- `cancelTurn` clears issued/steered/steer-ID and zero-tool steer state but keeps `compactHardHandled`.
- `escalateHardOverflow` does nothing while `compactHardHandled` is set, unless `pendingFallbackRotate`.

**Axis 3 (`50c4412f81`).**
- A non-durable worker turn that ends at the rotation cap (`hardAbort` or the budget-error turn end) records the fence `{at, sends, mail snapshot}`.
- While the fence is set, kickInput's `applyCapAbortFence` runs after `compactIdle` and drains and drops pre-abort or system input:
  - covered input: held inbox entries, queued input, orphan claims and snapshot mail;
  - bookkeeping stays normal: `held`/`heldExec` drain, claims are acknowledged, and remote-chat mail is settled;
  - `voidCancelled` runs before the record write, so `keepsAwakeLocked` releases;
  - there is no `startProcess` and no budget change;
  - each drop is logged and audited (`compaction_cap_fence_dropped`).
- Child reports are kept and do not wake the worker. Genuine post-abort input (or a parent `ws/compact`, via `compactSession`) lifts the fence, and everything is delivered behind the Axis 1 compaction.
- `capabilityGrantNotice` now delivers `Steer` + `SystemNotice` through `Delivery.SystemNotice`. System notices are left out of worker instructions and are held by `holdsNotices` for both leads and workers.
- `postCompact` signals the inbox when `held > 0`. The stale `children.go` comment is fixed.

**Axis 4 (`04b685f9bc`).**
- `acpMapper.compactionSteers` emits exactly one `compactSteerReply` per ACP compaction steer: on self-steer success or refusal, on takeover through `steerOrder`, or as an "unanswered" refusal at turn end or session reset.
- `steerCompaction` still returns `""` with `steerText[id] = ""`, so no `SteerAnswer`, `UserTaken` or `RingUser` is emitted.
- The conv side logs and audits `compaction_steer_sent`, `compaction_steer_accepted` and `compaction_steer_refused` through `recordSystemAudit`. `acpProcess` gets `auditSyntheticRecorder` by embedding `*streamProcess`.

**Review fixes.**
- `ea34586d2c` (code-review-lite, Important): the post-send reset clears latches only for genuine input. Notice-only or report-only ordinary turns keep the latches and reset only the rotation budget, as before.
- `a5122c1c8e`: `TestCompactCutHostedLeadAndHeldInput` was updated for the intended change that held steers now join the continuation turn after its prompt.

**Decisions.**
- `resetHardOverflow` is unchanged.
- Fences for durable (Werk) workers and leads are out of scope.
- When stale and genuine input are mixed under the fence, all of it is delivered.
- New conv fields sit in their own block to avoid gofmt churn.
- The `compactNativeFailed` → `compactFailHold` rename reflects that the hold now covers every failure, not only native ones.

**Verification.**
- `compaction.go`: 78,284 bytes.
- `gofmt -l`: clean except two files that were already unformatted (`runner_final_reply_test.go`, `wsinbox/steer_admission_test.go`).
- `go build ./...`: ok.
- `go vet` and `GOOS=windows go vet` on wsagent and wsinbox: 0 warnings.
- `TestTestwaitRatchet`: ok.
- `go test -race ./internal/wsinbox/...`: ok.
- fe146aa04a-era suites (fallback, zero-tool, checkpoint-retention, budget-regression, hardcap, queued-hardcap): pass with the new reset.
- Full `go test -race -count=1 -timeout 40m ./internal/wsagent/...` under `ws/exec.locked`, run three times. Each run failed at most a few tests, all unrelated to this change; all other tests passed:
  - `TestCheckoutReleaseReachesSubmoduleCwdAndServesFromMemory`: the `git config` subprocess segfaulted. It passes 3/3 in isolation.
  - `TestPhase3ClaudeSlotPreflightTranscriptMigrationAnd2aRejection`: passes 3/3 in isolation.
  - `TestChildWaitingExpiryRetriesAfterFailedClose`: failed once in 5 isolated runs at HEAD, then 0 failures in 80 runs at both base and HEAD.
  - `TestDurableRunnerResumesOriginalTurnAfterExecBinding`: a ThreadSanitizer `CHECK failed` and `git rev-parse` exit 66 during setup. It shows 0 failures in 40 runs at both base and HEAD.
  - Base runs used `go test -overlay` built from `git show 7f35c21e10:`. To confirm the overlay reflects base, the two changed compaction tests were run through it and passed with their base expectations.
- Mutation-checked: `compaction_latch_reset_test.go` (Axis 1/2 guards, the `compactFailHold` set, the genuine-input gate) and `acp_steer_turn_end_test.go` (the takeover emit, the sent audit, the turn-end emit). The Axis 3 tests in `compaction_cap_fence_test.go` and `capability_grant_notice_test.go` passed `-race -count=5`; `wsinbox/inbox_test.go` passed in the wsinbox race suite.

**Review.** code-review-performance:medium came back clean. code-review-lite had 1 Important, fixed in `ea34586d2c`. Its Minor findings were not fixed:
- `compactPreTurnStaged` is cleared only on a successful send, so a dropped re-queued batch makes the next genuine batch skip pre-turn compaction once.
- A parent message sent in the same millisecond as the abort is classified as stale.
- Dropped inbox `deliverySenders` stay until the next turn (cosmetic).
- One ACP finding ("untracked steer without an outstanding prompt") was a false positive: `beginCompactionSteerLocked` returns `active = false`, so no sent audit is written.
