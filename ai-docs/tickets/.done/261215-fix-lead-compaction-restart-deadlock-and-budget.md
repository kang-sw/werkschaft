---
title: "데몬 재시작 시 리드 압축 리플레이 영구 데드록·queued 유실 차단 및 재시작 요약 예산 단축"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9665bc49a791cfc1
sage-review-completeness-reviewed: 9665bc49a791cfc1
completed: 2026-12-15
---

# Fix Lead Compaction Restart Deadlock, Lost Queued Compaction, and Restart Summary Budget

## Background

Three P0 backend bugs in `agents-plugin-tool/internal/wsagent/` break hosted lead recovery across daemon restarts when compaction is queued, replaying, or mid-summary:

1. **Permanent deadlock on stale replayed compactions for leads (Case B):**
   - During holder replay (`runner_events.go:123-124`), quiet `wslive.KindCompact` events call `replayCompactionSeq` (`compaction_recovery.go:16-31`), which sets `c.compacting = true` on `CompactStart` (`:21-22`).
   - If the surviving lead process's native compaction ends or fails without emitting `compact_boundary` (`CompactEnd`) or `CompactFailed` (for example, Claude emits `TurnStart` + `CompactStart` on `status: "compacting"` at `claude_events.go:160-162`, then closes with `result` / `state: idle` at `:146-152` or a `CommandError`), quiet replay skips clearing `c.compacting` in both `ev.CommandError != ""` (`runner_events.go:373-388`, gated by `!quiet` at `:375, :383`) and `endTurn` (`runner_events.go:611-637`, gated by `!quiet` at `:619, :623`), even though `endTurn` clears `c.turn = false` (`:658`).
   - At replay completion, `replayDone` (`runner_reattach.go:385-387`) skips `reconcileWorkerCompactionReplay` whenever `c.rec.Lead` is true, and `reconcileWorkerCompactionReplay` (`compaction.go:2105-2108`) also returns early for leads.
   - Additionally, `armCompactWatchdog` (`compaction.go:1919-1924`) is only called when dispatching a compact command (`compaction.go:1267`, `runner_process.go:36`), never when reattaching to an in-flight replayed compaction.
   - As a result, a lead can finish replay with `c.compacting = true`, `c.turn = false`, `c.compactCommand = false`, and no watchdog armed, permanently blocking all subsequent input and mail at `compactIdle` (`compaction.go:1066`) and `steersMail` (`runner_conv_input.go:173`). Even when compaction is genuinely still running across restart, the missing watchdog means a hung harness never times out.

2. **Accepted queued `ws/compact` for leads is silently dropped across daemon restart:**
   - In `compactSession` (`compaction.go:465-467`), accept-time persistence of `PendingCompaction{Stage: compactStageQueued}` is restricted to workers (`!dest.rec.Lead && !dest.r.durableProcess(dest.rec.Backend) && dest.compactPending == req && req.resume`).
   - For a non-durable lead that queues `ws/compact` mid-turn (before the turn boundary / `retireBeforeSummary` at `compaction.go:526-545`), `dest.compactPending` exists only in RAM and vanishes on daemon restart.
   - At boot restore, `restorePendingCompaction` (`compaction.go:130`) also excludes non-durable leads (`if pc.Stage == compactStageQueued && (!c.rec.Lead || c.compactCutResume)`).

3. **Worst-case 105-minute silent stall on `retired_summary_restart`:**
   - When the daemon restarts after retiring a holder mid-summary (`PendingCompaction.Stage == compactStageRetired`), `restorePendingCompaction` (`compaction.go:114-128`) stages a processless rotation with `triggerPath: retiredSummaryTriggerPath` (`"retired_summary_restart"`, `compaction.go:61`).
   - `startPooledRotation` (`pooled_compaction.go:523, 558-576`) applies the full normal summary ladder (`compaction_overflow.go:92-103`, `pooled_compaction.go:19-20`): 5 passes × 2 attempts/pass × (`30s` response-start + `600s` inference) = **105 minutes** (`6300s`).
   - Throughout this window, `c.summaryPending != nil`, `c.compactCommand = true`, and `c.compacting = true` block all input and mail at `compactIdle` (`compaction.go:1066`) and `steersMail` (`runner_conv_input.go:173`). If the summary pool is degraded or slow after a restart, the session stalls silently for up to 105 minutes before falling back to its deterministic checkpoint.

### Werk / Durable Backend Isolation Audit

All three fixes are isolated from the durable in-process (Werk) backend (`c.r.durableProcess(c.rec.Backend)`):
- **Bug 1:** Werk has no external session holder and no holder-ring replay; post-replay reconciliation keeps the `c.r.durableProcess(c.rec.Backend)` early return (`compaction.go:2106`).
- **Bug 2:** Werk's cut-resume path persists `PendingCompaction{Stage: compactStageQueued, Resume: true}` in `holdDurable` (`durable_settle.go:19-21`), restores `c.compactCutResume` at `runner_conversation.go:258-259`, and starts the durable loop at `compaction.go:1101`. Fix 2 targets non-durable leads (`!dest.r.durableProcess(dest.rec.Backend)`) and preserves `c.compactCutResume` untouched.
- **Bug 3:** `retiresFirst` (`compaction.go:518-521`) returns `false` for durable backends, so Werk never enters `compactStageRetired` / `retired_summary_restart`. Werk's in-process ladder (`werk_compaction_summary.go:20-48, 103-125`) keeps its own budgets and watchdog invariant.

## Decisions

- **Scope (`(4162)=b`):** Fix all three backend P0 items in this single T0 bugfix ticket. Explicitly defer the following to a follow-up ticket:
  - Exposing `summaryPending` start time / current pass in `State` (`runner_state.go:86`) and dashboard UI.
  - Adding a dashboard "skip summary" control calling `interruptRetiredSummary` (`runner_events_process.go:275`).
  - Persisting/caching an accepted ladder summary result before respawn.
- **Host-neutral verification (`(3909)=a`):** All verification commands use host-neutral `ws/exec.shell` and `ws/exec.locked` without hardcoding machine-local `exec.lock_profiles` names.
- **Compatibility Tier: T0 transparent (patch-safe).**
  - **Surface touched:** Existing persisted `Record.PendingCompaction` JSON object (`record.go:117`, `compaction.go:71-85`). Zero new JSON fields, zero schema version changes, zero MCP/wire/tracker/manifest changes.
  - **Source-backed directional audit against `v0.55.8`:**
    - In `v0.55.8`, `Record.PendingCompaction` already defines every field used here (`note`, `restore_bundle`, `resume`, `resume_internal`, `origin`, `rotated_after_sends`, `stage`, `after_seq`, `hint`) and `compactStageQueued = "queued"` (`v0.55.8:agents-plugin-tool/internal/wsagent/compaction.go:51, 71-85`).
    - **Forward (`v0.55.8` -> new):** Existing records deserialize identically; worker `queued`/`running`/`completed` and lead `retired`/`completed` records follow the exact same paths as before.
    - **Backward (new -> `v0.55.8` downgrade) — mandatory T0 safety invariant:** In `v0.55.8`, `restorePendingCompaction` (`v0.55.8:compaction.go:130-182`) skips the `compactStageQueued` branch when `c.rec.Lead && !c.compactCutResume` and falls through to lines `157-181`. If a new daemon wrote `RestoreBundle: true` (as `persistWorkerPendingCompaction` does at `compaction.go:221`), a downgraded `v0.55.8` binary would set `c.compactNote = compactionRestoreMarker` and `c.compactResume = pc.Resume`, causing `postCompact` (`v0.55.8:compaction.go:1305`) to immediately send a bogus continuation prompt before any compaction ran. Therefore, persisting a lead's `Stage: "queued"` record **MUST write `Note: ""` and `RestoreBundle: false`**. Under `Note: ""` + `RestoreBundle: false`:
      - `v0.55.8` sets `c.compactNote = ""` (`v0.55.8:compaction.go:165`), so `postCompact` (`:1305`: `c.compactResume && c.compactNote != ""`) does not fire a bogus continuation.
      - `v0.55.8` rewrites preserve all known `PendingCompaction` fields (`v0.55.8:record.go:351-404`).
      - If `v0.55.8` runs any new turn, `rec.Sends` advances past `RotatedAfterSends` (`v0.55.8:runner_conversation.go:260`), so reopening with the new binary cleanly drops the stale queued compaction.
      - If no turn ran on `v0.55.8`, reopening with the new binary recovers and runs the queued compaction intact.
      - Accepted downgrade-only residual: on a `v0.55.8` downgrade prior to any turn, `v0.55.8` does not run the lead's queued compaction (same as pre-fix behavior) and skips setting `restartRestoreMarker` because `rec.PendingCompaction != nil` (`v0.55.8:runner_conversation.go:275`).
- **(4169) Replay-termination parity:** `handleACPDeadSession`'s `c.replaying` branch (`runner_acp_recovery.go:70-72`) calls `reconcileCompactionReplay` unconditionally, exactly like `replayDone`. Both are replay-termination points; keeping the `!c.rec.Lead` guard there would leave the same lead wedge reachable through the dead-ACP path, and any watchdog re-armed there is stopped by the subsequent `stopProcess` (`runner_events_process.go:339`).
  - Rejected: keeping the `!c.rec.Lead` guard at `runner_acp_recovery.go:70` (two divergent replay-termination paths; lead wedge survives on the ACP path).
- **(4170) Quiet lead settlement is silent; stale reconcile always fails:** Quiet `endTurn` / `CommandError` clear a lead's `c.compacting` without setting `replayCompactEnded`/`replayCompactFailed`, emitting `CompactEnd`, or calling `recordInferredCompaction`, matching `replayCompactionSeq`'s existing `!c.rec.Lead` gating (`compaction_recovery.go:26, 29`) and `TestReplayCompactionOnlyRestoresCrossingFrontier`. Because every clean end-of-command boundary is already settled during quiet replay, the `reconcileCompactionReplay` stale branch (`c.compacting && !c.turn && !c.compactCommand`) has no completion evidence and always emits `CompactFailed`.
  - Rejected: a `CommandEndConfirms` → `CompactEnd` + `recordInferredCompaction` sub-branch in the stale reconcile (unreachable after quiet settlement; would record an inferred compaction for a historical lead event).
- **Rejected alternatives:**
  - *Reusing `persistWorkerPendingCompaction` directly for leads:* rejected because it sets `RestoreBundle: hasRestore` (violating the `v0.55.8` downgrade safety invariant above) and hardcodes `Resume: true` instead of faithfully persisting `req.resume`.
  - *Unconditionally failing `c.compacting == true` at `replayDone`:* rejected because a compaction genuinely in flight across a restart (`c.turn == true` or `c.compactCommand == true`, covered by `TestRejoinCompactionSpanningSwap` at `compaction_recovery_test.go:85`) must complete normally while protected by a re-armed compaction watchdog.
  - *Slicing `summaryPasses[:2]` for `retired_summary_restart`:* rejected because when `Primary == nil` and only `Large != nil` (Passes 4-5), slicing to Passes 1-2 would skip every pass and never attempt `Large`. Capping non-skipped attempted passes (`MaxPasses`) attempts Passes 1-2 when `Primary != nil` and falls through to 2 attempts on `Large` when `Primary == nil`.
  - *Shortening the normal (non-restart) pooled summary ladder:* rejected; normal rotations retain their existing 5-pass, `30s`/`600s` budgets (pinned by `pooled_compaction_test.go:135` and `ws_managed_compaction_test.go:1610`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Shipped surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):** Any new diagnostic string emitted by `wsagent` (such as `CompactFailed` text) must be downstream-neutral and contain no devenv-only references.
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`):** Maintain T0 transparency as specified in `## Decisions`. Never add unguarded fields or set `RestoreBundle: true` / non-empty `Note` on lead `Stage: "queued"` records.
- **Performance (`ai-docs/manuals/performance.md`):** `PendingCompaction` uses the existing Type 2 SQLite/record `c.update(...)` path only on rare control transitions (`ws/compact` accept, transition, clear); zero extra disk I/O on hot streaming paths. Fix 3 strictly reduces worst-case ephemeral process spawns and stall time on restart.
- **No harness-name branches (`TestCommonCodeHasNoHarnessNameBranch` in `harness_name_scan_test.go:18, 599`):** Common files (`compaction.go`, `compaction_recovery.go`, `compaction_overflow.go`, `pooled_compaction.go`, `runner_reattach.go`, `runner_events.go`, `runner_conversation.go`) must never branch on harness name constants or literals; use `CompactionProtocol()` (`CommandEndConfirms`) and `c.r.durableProcess(c.rec.Backend)`.
- **Testing & unified wait criteria (`ai-docs/manuals/testing.md`, `rule.unified-test-wait-criteria`):**
  - Every new or modified Go test MUST use `wstestutil.Wait`, `wstestutil.WaitSignal`, `wstestutil.WaitContext`, or `wstestutil.WaitDeadline`, and injected fake timers/clocks (`Options.Timer`, `Options.Now`, or test-overridable budget vars) or `wstestutil.ShortTimeoutContext`/`ShortTimeoutTimer` (`<= 2s`).
  - Zero new `time.Sleep`, `time.After`, raw `time.NewTimer`/`NewTicker`/`Tick`/`AfterFunc`, `time.Now().Add` deadline loops, non-browser `context.WithTimeout`/`WithDeadline`, or positive-budget `WaitFor`/`Deadline`.
  - Never add rows to `internal/wstestutil/testdata/testwait-baseline/*.tsv`.
  - Pass `TestTestwaitRatchet`, `TestWindowsTestStaticGuards` (Go 1.23 API compatibility — no `t.Context()`, handle cleanup before `TempDir`, no raw `runtime.GOROOT()`, no unguarded POSIX `.Perm()` checks), and `GOOS=windows go vet`.

## Prior Art

- `agents-plugin-tool/internal/wsagent/compaction_recovery_test.go`: `TestReplayCompactionOnlyRestoresCrossingFrontier`, `TestRejoinCompactionSpanningSwap`, `TestWorkerResumeCompactionSurvivesDaemonRestart`.
- `agents-plugin-tool/internal/wsagent/retire_first_compaction_test.go`: `TestRetireFirstRestartCompletesFromPendingCompaction`, `TestRetireFirstLeadExplicitResumeSurvivesNaturalTurnEnd`.
- `agents-plugin-tool/internal/wsagent/retire_first_compaction_ui_test.go`: `TestRetireFirstQuitMidSummaryKeepsRetiredHandoff`.
- `agents-plugin-tool/internal/wsagent/compaction_hint_pending_test.go`: `TestPendingCompactionHintlessJSONByteIdentical`, `TestCompactHintRetiredRestartEmitsHint`.
- `agents-plugin-tool/internal/wsagent/pooled_compaction_test.go`: normal pooled summary budget contract (`pooledSummaryResponseStartBudget == 30s`, `pooledSummaryInferenceBudget == 600s`).

## Prior Decisions

- 261213-feat-compaction-medium-lever-and-transcript-search (2026-12-14, commit): "Actor/capture-boundary invariant: rotateExternalSession now does only the following on the actor. It drains the capture pipeline under compactionCaptureDrainBudget (2 s)." — bearing: constrains
- 261214-bug-compaction-hard-cap-latch-and-post-cap-drain (2026-12-14, commit): "Governing contract: ticket 261214-bug-compaction-hard-cap-latch-and-post-cap-drain decision (2917) and Axis 2 require compaction failures to allow restaging at the next turn boundary" — bearing: constrains
- 89a090558c668359 (2026-12-14, commit): "Lead follow-up A required a root-cause fix per testing.md, not a bigger wait. The wait already used wstestutil.Wait (CI-scaled), so the production hot spots were fixed" — bearing: supports
- 261214-feat-worker-compaction-steer-reliability-and-wording (2026-12-14, commit): "Decision (2975): the deferred re-run calls steerWorkerMilestone only, never steerCompaction(true): an MCP call end is not a tool boundary" — bearing: constrains
- 261214-bug-compaction-badge-split-after-slow-rotation (2026-12-14, commit): "finishExternalSessionRotation now refreshes cut.At from c.r.opts.Now() (fallback time.Now) after start(fresh) succeeds, right before commitAuditCheckpoint and CompactEnd" — bearing: constrains
- 9e73fd8f4d9dfe48 (2026-12-13, commit): "User requires Pure T0 P0 fixes across self compaction admission, checkpoints, standalone interruption, and ACP freshness. No persisted schema, config schema, or required MCP argument" — bearing: supports
- 9f002f66e155f699 (2026-11-27, commit): "T0 wire/disk compatibility: Record.PendingCompaction adds optional stage and after_seq JSON fields" — bearing: supports
- 261117-feat-ws-hosted-compaction-lifecycle (2026-11-21, Result (3ddcb14c)): "Compact completion and daemon restart share an in-memory restore marker. Compact delivery remains consume-once before ordinary work; restart delivery is queued only for records loaded by" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/runner_events.go, runner_reattach.go, runner_acp_recovery.go, runner_conversation.go, compaction.go, compaction_overflow.go, pooled_compaction.go |
| scope.surface | internal | unexported conv methods, package-level budget vars, and existing PendingCompaction JSON shape; no new exported MCP/wire surface |
| scope.new_public_symbol | no | reconcileCompactionReplay, MaxPasses on summaryLadder, and retiredSummaryRestart vars are all unexported |
| scope.new_type_contract | no | existing PendingCompaction JSON struct and CompactionProtocol unchanged; summaryLadder.MaxPasses is an unexported field |
| scope.test_surface | existing | compaction_recovery_test.go, retire_first_compaction_test.go, compaction_hint_pending_test.go, pooled_compaction_test.go, ws_managed_compaction_test.go |
| complexity.reuse_points | confirmed | replayCompactionSeq, reconcileWorkerCompactionReplay, runSummaryLadder, clearPendingCompactionResume, armCompactWatchdog, finishExternalSessionRotation |
| complexity.side_effect_risk | high | touches quiet replay turn/compaction settlement, PendingCompaction T0 persistence/cleanup, and retired_summary_restart ladder timeouts across daemon restarts |
| risk.correctness | high | race-sensitive replay/reattach state machine, T0 downgrade safety invariant on PendingCompaction, and watchdog/ladder context cancellation separation |
| risk.fit | moderate | compaction.go is 78889 bytes near 81920-byte merge threshold; must preserve Werk durable isolation and TestCommonCodeHasNoHarnessNameBranch |
| risk.test | high | requires deterministic -race and GOMAXPROCS=2 restart/replay/timeout tests compliant with unified wait criteria |
| risk.security_or_contract | moderate | T0 backward-compatibility invariant requires Note=="" and RestoreBundle==false on lead Stage=="queued" records to prevent bogus v0.55.8 continuations |

## Phases

### Phase 1: Reconcile replayed lead compactions, persist lead queued compaction, and bound retired_summary_restart budget

#### 1. Close stale replayed compactions & re-arm watchdog for both leads and workers

- **Replay-opened lifecycle guard (`compaction_recovery.go:16-31`):** Quiet settlement below applies only to a compaction lifecycle that replay itself opened, never to `compacting`/`compactCommand` that `restorePendingCompaction` set from a worker `Stage: running` record (`compaction.go:147-155`). Holder replay marks every record up to `rec.HolderSeq` quiet, and the pre-dispatch worker `TurnEnd` sits above `TurnStartSeq` but at or below `pc.AfterSeq` (`runCommand` never calls `setPromptBoundary`, `runner_process.go:22-39`), so an unguarded quiet clear would drop the restored running compaction and swallow the later live `compact_boundary` as a duplicate end (`compaction.go:2000`).
  - Add an unexported `replayOpenedCompaction bool` on `conv`: `replayCompactionSeq` sets it on a `CompactStart` that passes its existing `seq <= pc.AfterSeq` frontier guard (`compaction_recovery.go:17`) and clears it on `CompactEnd`/`CompactFailed`; replay termination (`replayDone`, `handleACPDeadSession`'s `c.replaying` branch) resets it after reconciliation.
  - Every quiet clear in `endTurn` and `CommandError` below requires `c.replayOpenedCompaction`; it then clears the flag.
- **Quiet replay settlement (`runner_events.go:373-388`, `:611-637`):**
  - In `endTurn(turnErr, quiet)` when `quiet` is true (and `c.replayOpenedCompaction`):
    - If `c.summaryPending == nil`, clear `c.compactCommand = false`.
    - If `c.compacting` is true (for both leads and workers), clear `c.compacting = false` without writing live ring entries or calling `compactEvent` (preserving `TestReplayCompactionOnlyRestoresCrossingFrontier`: historical quiet compactions must never queue a restore on rejoin).
    - For workers (`!c.rec.Lead`), record the replay outcome flags using the same protocol rule as the live branch (`p := c.r.opts.Backends[c.rec.Backend].CompactionProtocol()`): if `turnErr == "" && c.summaryReason != wslive.TurnAborted && p.CommandEndConfirms && (compactCommand || c.turn)`, set `c.replayCompactEnded, c.replayCompactFailed = true, false`; otherwise set `c.replayCompactFailed, c.replayCompactEnded = true, false`.
  - In `ev.CommandError != ""` (`runner_events.go:373-388`) when `quiet` is true (and `c.replayOpenedCompaction`):
    - If `c.compactCommand && c.summaryPending == nil`, clear `c.compactCommand = false`.
    - If `c.compacting`, clear `c.compacting = false` and for workers set `c.replayCompactFailed, c.replayCompactEnded = true, false`.
- **Post-replay reconciliation (`runner_reattach.go:385-387`, `runner_acp_recovery.go:70-72`, `compaction.go:2105-2138`):**
  - Generalize `reconcileWorkerCompactionReplay` into `reconcileCompactionReplay` and invoke it unconditionally from `replayDone` and from `handleACPDeadSession`'s `c.replaying` branch (`runner_acp_recovery.go:70-72`, per `(4169)`) for both leads and workers (keeping `if c.r.durableProcess(c.rec.Backend) { return }` inside).
  - Keep the existing worker-only branches for `c.replayCompactFailed`, `c.replayCompactEnded`, and `pc.Stage == compactStageRunning && !c.compacting` intact.
  - After those branches, if `c.compacting` is still `true` (for **both** leads and workers):
    - **Stale/orphaned replayed compaction (`!c.turn && !c.compactCommand`):** No active turn and no compaction command remain to finish it.
      - Emit `CompactFailed` (per `(4170)`: no completion evidence remains at this point) (`c.compactEvent(CompactFailed)` + `c.apply(CompactFailed, Text: "compaction ended before daemon reattached")`) so `c.compacting`, live `PhaseCompacting`, and `SessionMeta.Compacting` all clear cleanly and `replayDone`'s subsequent `c.kick()` (`runner_reattach.go:468`) immediately unblocks queued input and mail.
    - **Still-in-flight replayed compaction (`c.turn || c.compactCommand`):** Compaction is legitimately running across the restart (e.g., `TestRejoinCompactionSpanningSwap` or worker `Stage: running`). Do not abort it; call `c.armCompactWatchdog()` so a permanently stalled harness is recovered by `compactTimedOut` (`compaction.go:1933`) instead of hanging indefinitely.
  - Call `c.publishCompaction(false)` so `c.cmpActive` / `SessionMeta.Compacting` is synchronized with the reconciled state.

#### 2. Persist accepted queued `ws/compact` for non-durable leads across restart

- **Accept-time persistence (`compaction.go:465-467`):**
  - When `compactSession` accepts a request that remains queued (`req.err == nil && dest.compactPending == req`) on a non-durable lead (`dest.rec.Lead && !dest.r.durableProcess(dest.rec.Backend)`), persist `PendingCompaction` via `dest.update(...)` with:
    - `Stage: compactStageQueued`
    - `Note: ""` and `RestoreBundle: false` (mandatory T0 downgrade safety invariant — see `## Decisions`)
    - `Resume: req.resume`
    - `ResumeInternal: req.resume && req.internal`
    - `Origin`: `wslive.TriggerAuto` if `req.auto`, else `wslive.TriggerManual`
    - `RotatedAfterSends: &sends` (capturing current `rec.Sends`)
    - `AfterSeq: dest.seq`
    - `Hint: req.hint`
  - Existing worker accept-time persistence (`!dest.rec.Lead && !dest.r.durableProcess(dest.rec.Backend) && dest.compactPending == req && req.resume`) remains intact (and may share a helper that omits `Note`/`RestoreBundle` for `compactStageQueued` while preserving `Resume: req.resume`).
  - Lead-draft (`lead`, `compaction.go:347`) and `forceRotate` (`runner_companion.go:178`) request fields are not persisted (T0: zero new fields). Such a request restores after restart as a plain manual (or `auto`) request with `resume`, `internal`, and `hint` kept, matching the existing lossy worker queued restore: a lead's own draft is replaced by a pooled summary, and a `forceRotate` request on a native-mode lead becomes a native `/compact`.
  - Hint coalescing (`coalesceCompactHint` -> `persistPendingCompactionHint`, `compaction.go:235-248, 511`) already rewrites `Hint` when `pc.Stage == compactStageQueued`, so coalesced hints on a lead's queued compaction survive restart automatically.
- **Boot restore (`runner_conversation.go:255-275`, `compaction.go:130-146`):**
  - Widen `restorePendingCompaction` (`compaction.go:130`) so `pc.Stage == compactStageQueued` restores `c.compactPending` for non-durable leads as well as workers and durable `compactCutResume` sessions, preserving `resume`, `internal`, `auto`, `triggerPath`, `hint`, and `c.compactOrigin`.
  - Widen the stale-stage guard at `runner_conversation.go:260` so a non-durable lead with `rec.HolderID == ""` and `pc.Stage == compactStageQueued` drops the dead queued handoff (just like a worker whose holder exited while the daemon was down) and falls through to normal `restartRestoreMarker`. Durable `c.compactCutResume` sessions remain exempt and unchanged.
- **Lifecycle cleanup (prevent stale `Stage: "queued"` lingering on lead records):**
  - **Invariant:** a lead's persisted `Stage: "queued"` record never outlives a dropped or failed request, and is never deleted while `c.compactPending` still holds the request. Delete it only where the request is dropped (`compactPending` set to `nil` without being carried forward), failed through `req.err`, dispatched as native `/compact`, or satisfied by a crossing `CompactEnd`. For a ws-managed rotation, do not delete it when `compactIdle` consumes `compactPending`; leave it until `retireBeforeSummary` replaces it with `retired`, or `finishExternalSessionRotation` / the `deferCompactRotation` failure path replaces or clears it, so a restart inside the capture-drain window re-runs the rotation against the still-live holder. Every site listed below applies this invariant.
  - `retireBeforeSummary` (`compaction.go:541-543`) already atomically replaces `Stage: "queued"` with `Stage: "retired"`, and `finishExternalSessionRotation` (`compaction.go:1738`) replaces it with `Stage: "completed"`.
  - When a native-mode lead dispatches `/compact` in `compactIdle` (`compaction.go:1296`), clear `rec.PendingCompaction = nil` if `Stage == compactStageQueued` so a subsequent restart mid-native-compaction does not re-queue a second `/compact` (in-flight recovery is owned by Fix 1).
  - Clear `rec.PendingCompaction = nil` when `pc.Stage == compactStageQueued` (for both leads and workers) on each cancellation, failure, no-process, zero-delta drop, or native-auto-satisfied path that drops or fails the request per the invariant above:
    - `clearPendingCompactionResume` (`compaction.go:184-203`, called from `cancelTurn`, `stopProcess`, `processExitedWithoutRecovery`, `settleNativeReconcile` at `compaction_native_reconcile.go:58`, `postCompact` send/start errors): when `c.compactPending != nil` still holds the request (e.g. `settleNativeReconcile` only sets `req.resume = false`, `compaction_native_reconcile.go:55-58`), keep the queued record and rewrite `Resume`/`ResumeInternal` to `false`, following the existing lead branch (`compaction.go:191-202`); delete it only once `compactPending` is `nil`.
    - `compactIdle` early-abort/error/zero-delta paths (`compaction.go:1150-1159, 1169-1176, 1223-1238, 1271-1295`)
    - `deferCompactRotation` failure callback (`pooled_compaction.go:741-743`)
    - `compactEvent(CompactFailed)` (`compaction.go:1990`, preserving `quitKeepsRetiredHandoff`): clear a lead queued record only if `c.compactPending == nil` (`CompactFailed` leaves `compactPending` untouched, `compaction.go:1983-1995`, so a mid-turn native failure or Fix 1's stale-reconcile `CompactFailed` must not delete a queued record whose request is still pending). `compactEvent(CompactEnd)` clears it when dropping a satisfied `crossing` `compactPending` (`compaction.go:2013-2016`).
  - Never clear a lead's `Stage == compactStageCompleted` handoff note on cancel/error, and never clear `Stage == compactStageRetired` during daemon quit (`quitKeepsRetiredHandoff`).

#### 3. Bound `retired_summary_restart` summary budget

- **Parameterized ladder pass cap (`compaction_overflow.go:110-201`):**
  - Add optional `MaxPasses int` to `summaryLadder` (`<= 0` runs all passes in `summaryPasses`).
  - Track executed (non-skipped) passes in `runSummaryLadder` and stop once `l.MaxPasses > 0 && attemptedPasses >= l.MaxPasses`, returning the current `summaryLadderResult` cleanly so the caller lands on deterministic fallback.
  - Counting non-skipped passes ensures that when `Primary == nil` and `Large != nil`, `MaxPasses: 2` still attempts up to 2 passes on `Large` (Passes 4-5) rather than exiting with zero attempts.
- **Tight restart budget with deterministic test seams (`pooled_compaction.go:18-23, 522-577`):**
  - Keep normal (non-restart) `pooledSummaryResponseStartBudget` (`30s`), `pooledSummaryInferenceBudget` (`600s`), and full 5-pass `summaryLadderBudget` completely unchanged.
  - Define package-level restart budget variables (matching the existing `pooledSummary*` / `werkPooledSummary*` test-override pattern):
    - `retiredSummaryRestartMaxPasses = 2`
    - `retiredSummaryRestartResponseStartBudget = 30 * time.Second`
    - `retiredSummaryRestartInferenceBudget = 2 * time.Minute`
    - `retiredSummaryRestartWallClockBudget = 5 * time.Minute`
  - In `startPooledRotation`, when `req.triggerPath == retiredSummaryTriggerPath`:
    - Select `responseBudget = retiredSummaryRestartResponseStartBudget`, `inferenceBudget = retiredSummaryRestartInferenceBudget`, `maxPasses = retiredSummaryRestartMaxPasses`.
    - Compute the ladder timeout capped at `retiredSummaryRestartWallClockBudget`:
      `ladderBudget := min(summaryLadderBudgetForPasses(maxPasses, responseBudget, inferenceBudget), retiredSummaryRestartWallClockBudget)` (where `summaryLadderBudgetForPasses(n, r, i)` is `time.Duration(n*summaryLadderAttemptsPerPass) * (r + i)`).
    - Apply `ladderCtx, cancelLadder := context.WithTimeout(ctx, ladderBudget)` around `runSummaryLadder` (passing `MaxPasses: maxPasses`).
    - `stopped:ladder_deadline` is emitted by the existing top-of-loop `ctx.Err()` check in `runSummaryLadder` (`compaction_overflow.go:152-161`, `reason = "ladder_deadline"` on `context.DeadlineExceeded`). Place the new `MaxPasses` stop check after that existing `ctx.Err()` check so a deadline that expires mid-ladder is still logged as `stopped:ladder_deadline` rather than masked by the pass cap.
  - Verify outer `ctx` is untouched on `ladderCtx` expiry so `superseded` (`pooled_compaction.go:601`) remains false, `finishExternalSessionRotation` runs cleanly on the deterministic fallback checkpoint (`in.summaryPass == 0` retains `<dialog>` at `compaction.go:1489`), emits `CompactEnd`, clears `PendingCompaction{Stage: "retired"}`, respawns the replacement holder, and delivers held input/mail.

#### Deferred Scope

- UI progress exposure (`summaryPending` start time / current pass in `runner_state.go:86`) and dashboard "skip summary" button calling `interruptRetiredSummary` (`runner_events_process.go:275`) — deferred to a follow-up ticket per `(4162)=b`.
- Persisting/caching an accepted pooled summary before respawn — out of scope per `(4162)=b`.

#### Verification & Deterministic Regression Tests

Add deterministic unit/integration tests under `agents-plugin-tool/internal/wsagent/` (all compliant with `rule.unified-test-wait-criteria` — zero raw sleeps/timers, using `wstestutil.Wait*`, fake `Options.Timer` / `Options.Now`, controlled summary pools, and package-level restart budget overrides):

1. **Bug 1 regression tests:**
   - Lead quiet replay of `CompactStart` + `TurnEnd` (without `compact_boundary`), quiet replay of `CompactStart` + `CommandError`, and `replayDone` with `c.compacting == true && !c.turn && !c.compactCommand`: verify `c.compacting` and `SessionMeta.Compacting` clear, no duplicate `RestoreCompaction` is queued for historical quiet compactions, and subsequent user input and mailbox mail are delivered without deadlocking.
   - Lead restart mid-compaction (`status: "compacting"` with open turn, no `TurnEnd` yet): verify `c.compacting` remains `true` on reattach AND the injected `Options.Timer` compaction watchdog is armed; firing the fake watchdog emits `CompactFailed`, clears `c.compacting`, stops the stalled process, and unblocks subsequent input.
   - Protocol-driven `CommandEndConfirms: true` replay case (without harness-name branching): verify clean `TurnEnd` settles compaction without wedging.
   - After every lead reattach case above, also assert the lead's live phase is not `PhaseCompacting` (`wslive/state.go:484, :662` clear `compactStartedAt` only on `CompactEnd`/`CompactFailed`/`TurnStart`). If it fails, clear the projection's compact start without a ring entry or any `CompactEnd`/inferred-compaction side effect, keeping `(4170)` intact.
   - Worker `Stage: running` guard: a worker restored from `PendingCompaction{Stage: running}` whose pre-dispatch `TurnEnd` sits in the quiet ring keeps `compacting`/`compactCommand`, and resumes after a live `compact_boundary` (extends `TestWorkerResumeCompactionSurvivesDaemonRestart/running_across_restart`).
2. **Bug 2 regression tests:**
   - Non-durable lead accepts mid-turn `ws/compact` (covering `resume=true`, `resume=false`, and coalesced `hint`): verify `PendingCompaction` is persisted with `Stage == compactStageQueued`, `Note == ""`, `RestoreBundle == false`; restart daemon before turn end; finish turn on surviving holder -> verify ws-managed rotation (and native `/compact` subcase) executes, respects `resume`, preserves `hint`, and clears `PendingCompaction`.
   - Dead holder on boot (`HolderID == ""`) drops lead `Stage: "queued"` and falls back to `restartRestoreMarker`.
   - `Interrupt`, `Stop`, and `processExited` clear lead `Stage: "queued"` exactly when they drop `compactPending` (otherwise rewrite `Resume`/`ResumeInternal` to `false`), without removing `Stage: "completed"` handoff notes.
   - Queued-record invariant: lead queues `ws/compact` mid-turn, then a mid-turn native `CompactFailed` (and, separately, a `settleNativeReconcile` settle), then a daemon restart before the turn ends; the queued compaction still runs after the turn ends, with `resume=false` where `settleNativeReconcile` cleared it.
   - Lossy restore: a lead-draft or `forceRotate` queued request restores as a plain request with `resume` and `hint` kept.
   - T0 downgrade-safety test: marshal a new-daemon lead `Stage: "queued"` `PendingCompaction`, assert `Note == ""` and `RestoreBundle == false`, and assert `v0.55.8`'s fallthrough behavior produces an empty `compactNote` (no premature continuation).
   - Confirm existing durable (Werk) `compactCutResume` tests continue passing unchanged.
3. **Bug 3 regression tests:**
   - `retired_summary_restart` pass cap: restart from `PendingCompaction{Stage: "retired"}` against a failing pool; verify normal rotation attempts all 5 passes while `retired_summary_restart` attempts at most `retiredSummaryRestartMaxPasses` (2) non-skipped passes (including a `Primary == nil, Large != nil` subcase attempting 2 large passes), then lands cleanly on deterministic fallback, clears `Stage: "retired"`, respawns, and delivers held input/mail.
   - `retired_summary_restart` wall-clock cap: override `retiredSummaryRestartWallClockBudget` / `retiredSummaryRestartInferenceBudget` to short test durations (`<= 200ms`) with a blocking pool that honors `ctx.Done()`; verify `stopped:ladder_deadline` is logged, rotation completes on deterministic fallback (not aborted), `SessionMeta.Compacting` clears, and held input is delivered.

Run verification from `agents-plugin-tool/` (host-neutral, no hardcoded lock profile names):

```bash
# Fast targeted checks (ws/exec.shell)
env -u WS_MCP_NAMESPACE go test -count=1 -run 'TestReplayCompaction|TestRejoinCompaction|TestWorkerResumeCompaction|TestRetireFirst|TestPendingCompaction|TestCompactHint|TestCommonCodeHasNoHarnessNameBranch|TestLeadCompactionRestart|TestRetiredSummaryRestart' ./internal/wsagent
env -u WS_MCP_NAMESPACE go test -count=1 -short ./internal/wstestutil
env -u WS_MCP_NAMESPACE GOOS=windows go vet ./internal/wsagent/...

# Race & 2-vCPU contention stress (ws/exec.locked, host-neutral)
env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 -run 'TestReplayCompaction|TestRejoinCompaction|TestWorkerResumeCompaction|TestRetireFirst|TestLeadCompactionRestart|TestRetiredSummaryRestart' ./internal/wsagent
env -u WS_MCP_NAMESPACE go test -short -race -count=1 ./internal/wsagent
```

### Result (d1f8d05447) - 2026-12-15

- Quiet replay clears the compaction it opened and the live phase without appending history or scheduling a lead restore. Both replay exits fail orphaned compactions and arm the watchdog for surviving work. A worker’s persisted sequence number protects commands dispatched after historical turn ends.
- Non-durable leads persist queued compactions through capture and restore the accepted resume setting and hints. Cancellation and dispatch preserve completed lead notes, retired handoffs on quit, and durable cut recovery. The T0 queued record uses the existing JSON fields with an empty note and disabled restore flag. Drafts and force-rotation flags remain transient.
- A held send can advance the send count before dispatch. A regression test reproduced a persisted count of 2 with a stale marker of 1. Existing writes now refresh the queued lead’s marker on a private copy. Boot still rejects stale records after an older daemon advanced the count.
- Retired-summary restart runs at most two available passes with 30 seconds to start a response, two minutes for inference and a five-minute overall deadline. Expiry leaves the outer rotation able to respawn, deliver the fallback dialog and drain input and mail. Normal and Werk budgets are unchanged.
- Performance review found no issues. Correctness review found that a saved holder ID could outlive the holder. Three tests at `a09fa9dd5c` reproduced missing restart context after disappearance, attachment failure and exit during rejoin. All passed after `d1f8d05447` cleared the stale request and reinstated restart context before input delivery.
- The ticket’s focused suite, short wstestutil and wslive suites, actor callback checks, durable cut, pooled, Werk and rejoin regressions, local and Windows wsagent vet, and five two-core race repetitions passed. The pooled I/O fixture now points at the existing record.go:532 creation site and still requires six operations. Formatting and diff checks passed. compaction.go measured 80,156 bytes.
- The final full run `GOMAXPROCS=4 go test -short -race -count=1 -timeout 20m ./internal/wsagent` passed in 486.784s with no exclusions or warnings. Earlier runs hit macOS Git subprocess failures, approval and parked-child timing failures, and the ten-minute package deadline on two cores. The affected cases passed in isolation. No Go data races were reported.
