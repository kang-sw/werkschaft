---
title: 기계 압축 폴백 2부 — B1 실행기·B2 네이티브/ACP 복구·B3 컴패니언 핸드오프 LLM 우선 전환
related:
  261230-bug-whiteboard-sidecar-toggle-llm-compaction: Part 1 (landed at 0511a9589e; establishes pooled LLM-first with mechanical fallback pattern)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 0656f20460987921
sage-review-design-reviewed: 0656f20460987921
promoted: 2026-12-30
completed: 2026-12-30
---

# LLM-First Compaction Part 2: B1 Executor Handoff, B2 Native/ACP Recovery, and B3 Companion Handoff

## Background

Part 1 (`261230-bug-whiteboard-sidecar-toggle-llm-compaction`, landed at `0511a9589e`) converted whiteboard sidecar ON/OFF rotations to use the pooled LLM summarizer first with mechanical fallback. Three remaining mechanical-only handoff/recovery paths identified in the compaction audit (`llm-compaction-fallback-audit-261230`) still bypass LLM summarization even when a compaction summary pool is wired:

- **B1 — Whiteboard executor route handoff (`ContinueBoardSidecar`):** explicitly excluded at `agents-plugin-tool/internal/wsagent/compaction_rotate.go` (`rotateExternalSession` calls `startPooledRotation` only when `req.target == nil || req.target.sidecar == nil`) because `whiteboard_execute` runs with a 60-second synchronous wait timer and request-scoped validation context.
- **B2 — Native / ACP session recovery (`queueNativeRecoveryRestore` / `queueACPRecoveryRestore`):** builds an in-memory mechanical checkpoint synchronously on the actor loop without invoking the summary pool, risking degraded continuity after missing native or dead ACP sessions.
- **B3 — Companion handoff (`CompanionHandoffCarry`, called by `launchWorkLocked` in `agents-plugin-tool/cmd/ws-mcp/companion_runtime.go`):** builds a mechanical handoff preamble synchronously under `workLaunchMu` on spec change, obsolete/misplaced prompt, or crashed predecessor.

Per Owner decision `(10538)=b`, all three paths (B1, B2, and B3) will be converted to LLM-first with deterministic mechanical fallback, while B4 (restart-replayed summary cap fallback) and zero-delta reuse remain untouched.

## Decisions

- **(10538) Convert all three paths B1, B2, and B3 to LLM-first (`b`, confirmed 2026-12-30; Home `(10511)`):** Convert B1 (whiteboard executor route handoff, separating the 60s synchronous wait budget and updating affected tests), B2 (native/ACP session recovery), and B3 (companion handoff) to attempt pooled LLM summarization first and fall back deterministically to mechanical compaction when the pool is unwired, budgets expire, or summarization fails. Keep B4 (restart-replayed summary cap fallback) and zero-delta reuse unchanged.
  - *Rejected:* Option `a` (converting only B2+B3 while keeping B1 mechanical); Option `c` (keeping B1–B4 mechanical).

- **(10552) [technical] B1 whiteboard executor route-handoff detached continuation & budget split (confirmed 2026-12-30):** Detach continuation on a turn/drain-scoped context (releasing reservation cleanly on async rotation error), instead of dropping the `req.target.sidecar == nil` guard inline. Removing the guard alone would block `dispatchBoardExecution` before the 60s timer (stalling both sync callers and `async: true`), fail `p.validate` when request-scoped `wait` ctx cancels, block `replace_executor` while `p.dispatched` is false, and abort on holder exit / turn-epoch supersession instead of falling back to mechanical. Apply a dedicated short summary budget cap (response start / inference / wall cap) with mechanical fallback on timeout or supersession, keep `async: true` returning `in_flight` immediately and sync `async: false` returning `in_flight` (with completion mail) if summary + execution exceeds 60s (preserving `whiteboard_execute` `T0` contract), and update pool-wired `TestWhiteboardExecuteRecoveryRotation` (`internal/mcp/whiteboard_execute_recovery_test.go`) while keeping unwired tests synchronous mechanical. Refined later: `(10572)` sets the budget value, and `(10575)` and `(10576)` define which events abort and which fall back.
  - *Rejected:* Dropping the `req.target.sidecar == nil` guard inline without detached continuation and the dedicated budget split, because it would stall callers, fail request-context validation, and lose deterministic mechanical fallback on holder exit or supersession.
- **(10553) [technical] B2 native/ACP session recovery persisted off-actor pooled rotation (confirmed 2026-12-30):** Route recovery restores (`recoverMissingNativeSession`, `handleMissingNativeSession`, conversation-open `NativeDiscardedAt` recovery, `handleACPDeadSession`) through the existing persisted off-actor `compactStageRetired` / `retireBeforeSummary` pooled rotation when a summary pool is wired, falling back synchronously to existing mechanical `queueNativeRecoveryRestore` / `queueACPRecoveryRestore` when no pool is wired or on budget/error expiry. Hold inbox/kick while preserving `resumeInputs` / `dead.acceptedInput`, the `TurnOpen` boundary, and retry latches (`resumeFallbackRetried`, `acpRecoveryRetried`), and keep `rememberDeadACP` teardown non-blocking. Refined later: `(10577)` excludes holder-retirement failure from the error fallback.
  - *Rejected:* Blocking the actor loop on pooled inference or storing an in-memory-only checkpoint instead of using persisted off-actor rotation.
- **(10554) [technical] B3 companion handoff unlocked bounded pooled fold (confirmed 2026-12-30):** In `cmd/ws-mcp/companion_runtime.go` (`launchWorkLocked`), snapshot/stop `prev` cleanly before releasing `workLaunchMu` so `GET /api/companion/brain` and `Start()` are never stalled and in-flight messages on `prev` are not dropped during inference. Run an off-actor bounded pooled `runSummaryFold` with the `(10572)` budget that falls back to mechanical `CompanionHandoffCarry` on timeout or fold error. Runtime close, companion disable and an explicit session close cancel the handoff and launch nothing (corrected and confirmed 2026-12-30). Buffered messages stay stored on runtime close and otherwise follow the existing queued-input rules of a closed session. Keep `companionCarryHistory` unchanged and update stale "zero-LLM mechanical" comments on already-pooled persona/switch paths.
  - *Rejected:* Summarizing under `workLaunchMu`, because it would stall `GET /api/companion/brain` and `Start()` and risk dropping in-flight predecessor messages.
- **(10555) [announced] Placement, `T0` compatibility, and explicit out-of-scope fence (confirmed 2026-12-30):** Track this as standalone `refactor` ticket `261230-refactor-llm-compaction-part2-b1-b3` (`T0`), explicitly fencing B4 (`retiredSummaryRestart*` restart-replay cap fallback) and zero-delta reuse untouched; author and promote to `ready/` locally on Office PC per standing hub-role boundary, then push the ticket branch + RTM to Home Mac Main.
  - *Rejected:* Folding B4 or zero-delta reuse into this ticket, or leaving the B1-B3 placement and compatibility decision implicit rather than tracking it as a standalone `T0` refactor ticket.
- **(10571) [policy] B3 visible state during handoff: predecessor stays `ready: true`, messages are buffered (`a`, confirmed 2026-12-30):** While the handoff summary runs with `workLaunchMu` released, `GET /api/companion/brain` keeps returning `ready: true` with the previous session metadata. Messages sent in that window are buffered and forwarded to the replacement session once it is ready, so the user sees no error panel and loses no message. The stop-first order of `(10554)` stands, so buffered messages must not restart the stopped `prev`.
  - *Rejected:* Option `b` (`ready: false` until the replacement is published), because the retry panel would flash on every handoff; Option `c` (keep `prev` live and answering until the replacement is ready), because it reverses the stop-first order in `(10554)`.
- **(10572) [policy] One summary budget for B1, B2 and B3 (`b`, confirmed 2026-12-30):** All three paths use response start 30s, inference 2m, 3 passes and a 5m total wall-clock cap. The existing B4 constants stay untouched, and the new budget is defined separately so a later B4 change does not move it. It is also the B3 timeout named in `(10554)`. This sets the value of the dedicated B1 budget named in `(10552)`; that budget is dedicated in that it differs from the ordinary pooled budget, not in being shorter than B2 and B3. Owner rationale: an overly tight LLM timeout on B1 risks hitting backoff and retries and then always falling back to mechanical compaction, while a B1 sync delay that falls through to `in_flight` async completion is harmless.
  - *Rejected:* Option `a` (15s / 45s / 1 pass / 60s wall for B1 only) and Option `c` (the same tight budget for all three), because of the B1 fallback risk above.
- **(10573) [technical] Persist unacknowledged B2 recovery input (confirmed 2026-12-30):** Add an `omitempty` field to the persisted compaction state that carries the pending unanswered input (`resumeInputs`, `dead.acceptedInput()`) across a daemon restart during B2 summarization.
  - *Rejected:* Relying on `UnansweredInputs`, because an unfrozen journal is discarded once the stage is `retired`, so a restart would lose the input.
- **(10574) [technical] Late B1 launch failure is a `failed` board result (confirmed 2026-12-30):** A launch failure found after the detached summary (changed target, executor busy, launch refusal) settles as a `failed` board result: inline if the sync caller is still waiting, or by completion mail if `in_flight` was already returned.
  - *Rejected:* Returning it as a dispatch error, because the call may already have answered `in_flight`.
- **(10578) [technical] B1 request is durable before any `in_flight` answer (auto-confirmed from design review, 2026-12-30):** Persist the board request and its interruption report before `whiteboard_execute` returns `in_flight`, although the summary has not finished. A daemon restart during the summary then settles the call with the existing interrupted report instead of losing it silently. The post-summary send accepts a record that holds its own request ID and still refuses any other (`W/board_sidecar.go#L143-L148`). Abort and late-failure settlement clear the early record, so the executor does not stay busy.
  - *Rejected:* Persisting only in `sendPersistent` after the summary, because `async: true` and the 60s fallthrough would acknowledge a request that no record holds.
- **(10579) [technical] B3 buffered messages are durable and a failed launch is visible (auto-confirmed from design review, 2026-12-30):** Messages buffered under `(10571)` are persisted, so they survive a daemon restart. If the replacement launch fails (`CreateLead`, minted key, remote binding handoff), keep them for the next attempt and return to the existing `ready: false` plus error contract.
  - *Rejected:* An in-memory buffer or an unconditional `ready: true` after a failed launch, because either would lose messages or hide the failure, against `(10571)`.
- **(10580) [technical] B2 rechecks user intent before resuming (auto-confirmed from design review, 2026-12-30):** Repeat the interrupt, close and quit checks after the summary and before sending recovery input. An interrupt during the summary suppresses the automatic continuation. Clear the `(10573)` field exactly once, when its input is accepted or withdrawn.
  - *Rejected:* Relying on the checks made before the summary, because work the user stopped meanwhile would resume.
- **(10575) [policy] B1 abort versus mechanical fallback (`a`, confirmed 2026-12-30):** For executor handoffs (`target.sidecar`) only, summary timeout, fold error, holder exit and a new turn epoch fall back to the mechanical checkpoint and continue. Explicit interrupt, caller cancellation, close and quit abort without launching and settle once with the existing interrupted result. The tool handler returning after `in_flight` is not caller cancellation and leaves the summary running. Sidecar ON/OFF toggles keep the Part 1 abort rule, although both cases share one branch today (`W/pooled_compaction.go#L641-L658`).
  - supersedes 9dc7afef9cd0: executor route changes are no longer the local-checkpoint exception, because detached continuation keeps the async return and the 60s timer independent of inference.
  - supersedes 219d5c75d447: executor admission no longer has to finish a local checkpoint before the async response and the inline timer, for the same reason.
  - *Rejected:* Option `b` (also abort on holder exit and a new turn epoch), because it reverses part of `(10552)`.
- **(10576) [technical] `replace_executor` during a B1 summary (confirmed 2026-12-30):** It cancels the summary at once, settles the predecessor call once as interrupted and frees its reservation within the existing 15s drain budget. A predecessor that is itself an undispatched replacement keeps its immediate busy refusal.
  - *Rejected:* Waiting for the summary, because an interrupt on an unbound turn is only recorded today and replacement would time out repeatedly for up to 5 minutes.
- **(10577) [announced] B2 holder-retirement failure stays an error (confirmed 2026-12-30):** When `retireHolder` fails, report the error and start no replacement. Mechanical fallback covers only an unwired pool, budget expiry and summary failure. Citation: `retireHolder` states that on error "its process may still run, and no new one starts" (`W/runner_lead_start.go#L680-L707`), and today's mechanical recovery also stops there (`W/native_session_recovery.go#L147-L178`).

## Constraints

- **Out of Scope (Explicit Fence):**
  - **B4:** Keep `retiredSummaryRestart*` bounded restart-replay fallback caps (`agents-plugin-tool/internal/wsagent/pooled_compaction.go`, `agents-plugin-tool/internal/wsagent/compaction.go`) untouched.
  - **Zero-delta reuse:** Keep `startPooledRotation`'s zero-delta short-circuit untouched.
  - **Companion chat carry:** Keep `companionCarryHistory` unchanged.
- **Compatibility (T0):** Preserve all MCP tool result shapes (`whiteboard_execute` sync/async/`in_flight`), HTTP APIs (`/api/companion/brain`), and store schemas (any new persisted field for B2 recovery staging or B3 buffered messages must be additive `omitempty`). Unwired summary pool must continue taking the synchronous mechanical path cleanly so existing unwired unit tests remain deterministic.
- **Concurrency & Determinism (`ai-docs/manuals/testing.md`, `AGENTS.md`):** Never block the actor loop or `workLaunchMu` on LLM inference. Wire outer cancellation/shutdown to summary contexts with guaranteed reservation/lock cleanup. Use `wstestutil.Wait*`, fake clock (`s.whiteboardExecuteTimer`), and channel barriers (`controlledSummaryPool` / `installPooledSummary`) — zero raw sleeps, zero new ratchet baselines, and keep `TestCommonCodeHasNoHarnessNameBranch` green.
- **Telemetry & Audit:** Emit structured compaction summary telemetry (`compaction summary <step>: <class>`) and audit cut metadata (`mode`, `trigger`, `trigger_path`) consistent with Part 1 (`0511a9589e`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/internal/wsagent/, agents-plugin-tool/internal/mcp/, agents-plugin-tool/cmd/ws-mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/wsagent/, agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/internal/wsagent/, agents-plugin-tool/internal/mcp/, agents-plugin-tool/cmd/ws-mcp/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/internal/wsagent/, agents-plugin-tool/internal/mcp/, agents-plugin-tool/cmd/ws-mcp/)

## Prior Art

- `261230-bug-whiteboard-sidecar-toggle-llm-compaction` (`0511a9589e`) — Part 1 pooled rotation guard, `rotationFallback`, `startPooledRotation`, `controlledSummaryPool` / `installPooledSummary` test harness (`agents-plugin-tool/internal/wsagent/pooled_summary_fixture_test.go`, `agents-plugin-tool/internal/wsagent/board_sidecar_settings_test.go`; package-private, so `internal/mcp` and `cmd/ws-mcp` tests need their own pool).
- `agents-plugin-tool/internal/wsagent/compaction.go` (`compactStageRetired` / `retireBeforeSummary`) — existing persisted off-actor rotation pattern reusable for B2.
- `agents-plugin-tool/internal/wsagent/session_migration_snapshot.go` (`foldMigration`) and `agents-plugin-tool/internal/wsagent/compaction_fold.go` (`runSummaryFold`) — existing off-actor bounded pooled fold reusable for B3. Both are unexported; `cmd/ws-mcp` has no exported wrapper today.

## Grounding Evidence

Static source reading at `9eeafee6d4` on 2026-12-30; no test was run. `W/` = `agents-plugin-tool/internal/wsagent/`, `M/` = `agents-plugin-tool/internal/mcp/`, `C/` = `agents-plugin-tool/cmd/ws-mcp/`.

**B1**
- Order today: `dispatchBoardExecution`, then `p.dispatched`, then the async return, then the one-minute timer (`M/whiteboard_execute.go#L383-L413`). `ContinueBoardSidecar` blocks in `awaitRotation` (`W/board_sidecar.go#L72-L98`); its only production caller is `M/whiteboard_execute.go#L540`.
- `validate` returns the request context error first (`M/whiteboard_execute.go#L504-L513`) and runs again in `sendPersistent`, after a rotation (`W/board_sidecar.go#L125-L132`).
- Sidecar rotations never retire first (`W/compaction.go#L711-L714`). Holder exit, cancellation or a new turn epoch therefore aborts them, and `abortRotation` skips the `after` callbacks (`W/pooled_compaction.go#L288-L293`, `#L641-L658`; `W/runner_events_process.go#L31`). Fold failure or budget expiry alone keeps the prepared mechanical summary (`W/pooled_compaction.go#L659-L671`).
- Narrower than `(10552)` states: `replace_executor` is refused at once only when the undispatched predecessor is itself a replacement. An ordinary predecessor gets an interrupt that is only recorded until the turn binds, and the successor waits within a 15s drain budget (`M/whiteboard_execute_drain.go#L127-L200`, `W/owned_turn.go#L178-L226`).
- `TestWhiteboardExecuteRecoveryRotation` wires a pool and asserts zero pool calls during route dispatch (`M/whiteboard_execute_recovery_test.go#L583-L642`). `controlledSummaryPool.checkBudgets` rejects budgets other than the ordinary and restart sets (`W/pooled_summary_fixture_test.go#L51-L78`).

**B2**
- `queueNativeRecoveryRestore` only sets `compactNote` (`W/native_session_recovery.go#L45-L83`); `queueACPRecoveryRestore` wraps it (`W/runner_acp_recovery.go#L31-L33`). The live native and ACP paths launch the replacement and resend input in the same call (`W/native_session_recovery.go#L141-L167`, `W/runner_acp_recovery.go#L91-L118`).
- The conversation-open `NativeDiscardedAt` restore runs before the actor loop starts (`W/runner_conversation.go#L446-L448`). `restorePendingCompaction` is the existing pre-loop way to queue a retired rotation (`W/compaction.go#L101-L136`), and it selects the restart budgets.
- `rememberDeadACP` runs on the process-stop path before `proc.Close()` (`W/runner_events_process.go#L579`). `handleACPDeadSession` returns early while `compacting` or `compactCommand` is set (`W/runner_acp_recovery.go#L44-L52`).
- `PendingCompaction` has no recovery-input field (`W/compaction.go#L62-L76`). An unfrozen `UnansweredInputs` journal is not current at stage `retired` and is discarded on reopen (`W/unanswered_recovery.go#L41-L64`, `#L69-L95`).
- A failure to retire the holder returns an error without mechanical fallback (`W/pooled_compaction.go#L534-L537`).
- None of `W/native_session_recovery_test.go`, `W/native_recovery_evidence_test.go` and `W/acp_recovery_test.go` wires a summary pool.

**B3**
- `EnsureBrainSession` (GET), `Start` and `OnCompanionDisabled` all take `workLaunchMu`; `launchWorkLocked` holds it from carry through `CreateLead`, publication and closing `prev` (`C/companion_runtime.go#L136-L158`, `#L266-L278`, `#L391-L398`, `#L485-L580`).
- Handoff triggers: spec mismatch, obsolete prompt, misplaced root, crashed predecessor (`C/companion_runtime.go#L429-L473`, `#L237-L257`). An explicit close starts fresh without a carry.
- Shutdown has `stopCh`, `closedRuntime` and `wg`, but no context reaches the handoff (`C/companion_runtime.go#L81-L84`, `#L160-L172`). `foldMigration` returns outer cancellation as an error, not a mechanical fallback (`W/session_migration_snapshot.go#L889-L891`).
- The Messenger treats any response that is not `ready` with a `replyId` as its retry panel (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-messenger-control.js#L611-L630`).
- Stale comments: `C/companion_runtime.go#L597-L598`, `#L637-L638`; `W/companion_prompt_source.go#L126-L138`.

**Shared**
- Budgets: pooled 30s / 600s, restart 30s / 2m / 3 passes / 5m wall (`W/pooled_compaction.go#L19-L25`); 8 passes (`W/compaction_fold.go#L19`); total = 12s + passes * (2 * (start + inference) + 2m) (`W/compaction_fold.go#L73-L87`).
- Zero-delta return: `W/pooled_compaction.go#L492-L495`. Telemetry: `#L581-L583`. Audit cut: `W/compaction_rotate.go#L174-L180`.
- Guards: `W/harness_name_scan_test.go#L614`; `agents-plugin-tool/internal/wstestutil/wstestutil_test.go#L206-L208`.
- Relation `261230-bug-whiteboard-sidecar-toggle-llm-compaction` is `.done/`; there is no `blocked-by`.

## Prior Decisions

- 261230-bug-whiteboard-sidecar-toggle-llm-compaction (2026-12-30, Decisions): "Interrupt, holder/turn supersession, and actual runner quit/loop termination abort an in-flight toggle without committing a mechanical checkpoint or the new sidecar flag." — bearing: constrains
- 9dc7afef9cd0 (2026-12-30, commit): "Retain target.sidecar as the sole local-checkpoint exception because executor admission precedes the async return and inline wait timer." — bearing: contradiction-candidate, superseded by (10575)
- 261218-feat-session-inplace-clone-and-llm-compaction (2026-12-18, Decisions): "Real LLM Compaction by Default Across Clone, Move, and In-Place Fork" — bearing: supports
- 219d5c75d447 (2026-12-17, commit): "Executor admission precedes the async response and the inline timer." — bearing: contradiction-candidate, superseded by (10575)
- 69335af0d78b (2026-12-17, commit): "A local checkpoint keeps the transition on the lead loop without external inference." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsagent, internal/mcp and cmd/ws-mcp sources and tests |
| scope.surface | cross-module | whiteboard_execute dispatch, runner recovery and companion runtime |
| scope.new_public_symbol | yes | cmd/ws-mcp needs an exported runner entry; foldMigration and runSummaryFold are unexported |
| scope.new_type_contract | yes | additive omitempty recovery-input field on the persisted compaction state, per (10573) |
| scope.test_surface | existing | whiteboard_execute_recovery_test.go, native_session_recovery_test.go, acp_recovery_test.go, companion_brain_test.go |
| complexity.reuse_points | confirmed | startPooledRotation, retireBeforeSummary, runSummaryFold, rotationFallback |
| complexity.side_effect_risk | high | reservation, held input and predecessor lifetime now span off-actor inference |
| risk.correctness | high | late completion, supersession, restart and shutdown interleave with recovery and dispatch |
| risk.fit | moderate | existing pooled path fits, but sidecar rotations abort on supersession and the open path runs before the loop |
| risk.test | high | controlled timeout, cancel, supersession and restart cases plus race runs in three packages |
| risk.security_or_contract | moderate | T0 tool, HTTP and store shapes must hold; recovery input is persisted in the compaction state |

## Phases

### Phase 1: Convert B1 (Executor Handoff), B2 (Native/ACP Recovery), and B3 (Companion Handoff) to LLM-First with Mechanical Fallback

This phase implements `(10552)`–`(10555)` and `(10571)`–`(10580)` in `## Decisions`. All three paths share the `(10572)` summary budget (30s response start, 2m inference, 3 passes, 5m wall):

1. **B1 — Whiteboard executor route handoff:** Enable pooled LLM compaction on `ContinueBoardSidecar` route changes with detached turn/drain-scoped continuation, the `(10572)` budget, mechanical fallback on timeout, fold error, holder exit or a new turn epoch, abort without launch on explicit interrupt, caller cancellation, close or quit `(10575)`, immediate summary cancellation on `replace_executor` `(10576)`, preserved 60s sync / immediate `async: true` `in_flight` behavior, late launch failures settled as a `failed` board result inline or by completion mail `(10574)`, the request persisted before any `in_flight` answer `(10578)`, and updated `TestWhiteboardExecuteRecoveryRotation` + new timeout/cancel/supersession tests. Sidecar ON/OFF toggles keep the Part 1 abort rule.
2. **B2 — Native / ACP session recovery:** Route native missing-session and ACP dead-session recovery restores through persisted off-actor pooled rotation when a summary pool is wired (falling back cleanly to mechanical on unwired pool, budget expiry, or summary failure), preserving queued inputs, persisting unacknowledged recovery input in an additive `omitempty` field so it survives a daemon restart `(10573)`, and keeping the `TurnOpen` boundary, retry latches, and non-blocking `rememberDeadACP` teardown. Recheck interrupt, close and quit after the summary `(10580)`; a holder-retirement failure returns an error and starts no replacement `(10577)`.
3. **B3 — Companion handoff:** Decouple companion handoff summarization from `workLaunchMu` with clean `prev` snapshot/stop ordering and bounded off-actor pooled `runSummaryFold` (mechanical `CompanionHandoffCarry` fallback on timeout or fold error). Until the replacement is published, `GET /api/companion/brain` returns the predecessor with `ready: true`, and messages sent meanwhile are buffered durably and delivered to the replacement `(10571)`. A failed launch keeps them and returns `ready: false` with the error `(10579)`. Runtime close, companion disable and an explicit session close cancel the handoff and launch nothing `(10554)`. Expose the bounded fold to `cmd/ws-mcp` through an exported `internal/wsagent` entry. Keep `companionCarryHistory` unchanged and refresh stale comments.
4. **Verification:** Targeted `go test` across `internal/wsagent`, `internal/mcp`, and `cmd/ws-mcp` covering pooled LLM-first success, mechanical fallback on timeout, fold error, B1 holder exit and new turn epoch, abort without launch on B1 interrupt, caller cancellation, close and quit, unchanged Part 1 toggle abort, B2 holder-retirement error, unwired-pool sync determinism, late B1 launch failure inline and by mail, daemon restart during a B2 summary without input loss, daemon restart during a B1 summary settling as interrupted, immediate `async: true` `in_flight` and the sync 60s fallthrough through `s.whiteboardExecuteTimer`, `replace_executor` during a B1 summary, a later B1 call not refused as busy after an abort or late failure, user interrupt during a B2 summary, B2 `TurnOpen` / retry-latch / non-blocking `rememberDeadACP` invariants, B3 GET, `Start()` and message delivery during a handoff, B3 failed launch and daemon restart with buffered messages, B3 close and disable during a handoff, telemetry and audit cut metadata, race detector (`-race`) on new concurrency paths, and `TestWindowsTestStaticGuards` / `TestCommonCodeHasNoHarnessNameBranch`.

### Result (fb0dedb9d0) - 2026-12-30

All three handoffs use pooled LLM summaries when configured and retain mechanical fallback.

- B1 persists the request before returning `in_flight` and runs the executor handoff outside the actor. The sync wait still falls through after 60 seconds. Holder exit or epoch change uses the mechanical checkpoint. Cancellation or replacement settles the previous request once, and late launch errors reach the board result or completion mail.
- B2 uses retire-first pooled rotation for native and ACP recovery. Unacknowledged input has one in-memory owner and one optional top-level wire receipt. An unrelated v0.57.1 rewrite preserves the receipt. Restore checks the pending handoff, restore identity, generation, turn and target before accepting it. Ordinary restart retains the input. An explicit stop, interrupt, close or accepted Full Quit withdraws the continuation. Terminal launch or send failure clears the receipt, preserves separate queued input and settles the waiting parent once. Retirement failure never starts a replacement.
- B3 holds the predecessor and its input durably during a bounded fold with full audit reads outside both the launch and runner locks. The brain endpoint serves the predecessor until publication. Failed launches keep the queue and any staged recipient for retry. Disable, close and shutdown cancel pending work. Publication checks disable under the runtime mutex. A final atomic mailbox transfer after source close delivers remaining messages to the held target before activation, including after restart.
- All three paths have 30 seconds for response start, two minutes for inference, three passes and five minutes total. B4 restart limits, zero-delta reuse, Part 1 toggle rules and `companionCarryHistory` retain their existing contracts. Compatibility remains T0 against v0.57.1.

Go 1.23.12 verification on `fb0dedb9d0` passed 377 focused top-level tests across `internal/wsagent`, `internal/mcp`, `cmd/ws-mcp` and `internal/wstestutil`, including `TestTestwaitRatchet`, `TestWindowsTestStaticGuards` and `TestCommonCodeHasNoHarnessNameBranch`. Anchored `-race -count=5` checks passed 390 top-level runs across the three production packages (280, 45 and 65 respectively). `go vet ./...` passed for Darwin, Linux and Windows. No tests were skipped and Go emitted no warnings. Four remote jobs each emitted one SSH transport warning. `git diff --check` passed.

Four independent reviewers examined `3d593c3c97..d11ae4ea22`. The targeted second round covered `d11ae4ea22..fb0dedb9d0` and confirmed closure of all four Important findings. All four reviewers recorded clean receipts for `3d593c3c97..fb0dedb9d0`. Three minor fit observations and one runtime test counter issue remain. The runner tests independently verify audit cuts on publication and their absence on cancellation.
