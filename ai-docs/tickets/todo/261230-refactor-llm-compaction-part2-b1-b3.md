---
title: 기계 압축 폴백 2부 — B1 실행기·B2 네이티브/ACP 복구·B3 컴패니언 핸드오프 LLM 우선 전환
related:
  261230-bug-whiteboard-sidecar-toggle-llm-compaction: Part 1 (landed at 0511a9589e; establishes pooled LLM-first with mechanical fallback pattern)
---

# LLM-First Compaction Part 2: B1 Executor Handoff, B2 Native/ACP Recovery, and B3 Companion Handoff

## Background

Part 1 (`261230-bug-whiteboard-sidecar-toggle-llm-compaction`, landed at `0511a9589e`) converted whiteboard sidecar ON/OFF rotations to use the pooled LLM summarizer first with mechanical fallback. Three remaining mechanical-only handoff/recovery paths identified in the compaction audit (`llm-compaction-fallback-audit-261230`) still bypass LLM summarization even when a compaction summary pool is wired:

- **B1 — Whiteboard executor route handoff (`ContinueBoardSidecar`):** explicitly excluded at `wsagent/compaction_rotate.go` (`req.target.sidecar != nil`) because `whiteboard_execute` runs with a 60-second synchronous wait timer and request-scoped validation context.
- **B2 — Native / ACP session recovery (`queueNativeRecoveryRestore` / `queueACPRecoveryRestore`):** builds an in-memory mechanical checkpoint synchronously on the actor loop without invoking the summary pool, risking degraded continuity after missing native or dead ACP sessions.
- **B3 — Companion handoff (`CompanionHandoffCarry` in `cmd/ws-mcp/companion_runtime.go` `launchWorkLocked`):** builds a mechanical handoff preamble synchronously under `workLaunchMu` on spec change, obsolete/misplaced prompt, or crashed predecessor.

Per Owner decision `(10538)=b`, all three paths (B1, B2, and B3) will be converted to LLM-first with deterministic mechanical fallback, while B4 (restart-replayed summary cap fallback) and zero-delta reuse remain untouched.

## Decisions

- **(10538) Convert all three paths B1, B2, and B3 to LLM-first (`b`, confirmed 2026-12-30; Home `(10511)`):** Convert B1 (whiteboard executor route handoff, separating the 60s synchronous wait budget and updating affected tests), B2 (native/ACP session recovery), and B3 (companion handoff) to attempt pooled LLM summarization first and fall back deterministically to mechanical compaction when the pool is unwired, budgets expire, or summarization fails. Keep B4 (restart-replayed summary cap fallback) and zero-delta reuse unchanged.
  - *Rejected:* Option `a` (converting only B2+B3 while keeping B1 mechanical); Option `c` (keeping B1–B4 mechanical).

- **(10552) [technical] B1 whiteboard executor route-handoff detached continuation & budget split (confirmed 2026-12-30):** Detach continuation on a turn/drain-scoped context (releasing reservation cleanly on async rotation error), instead of dropping the `req.target.sidecar == nil` guard inline. Removing the guard alone would block `dispatchBoardExecution` before the 60s timer (stalling both sync callers and `async: true`), fail `p.validate` when request-scoped `wait` ctx cancels, block `replace_executor` while `p.dispatched` is false, and abort on holder exit / turn-epoch supersession instead of falling back to mechanical. Apply a dedicated short summary budget cap (response start / inference / wall cap) with mechanical fallback on timeout or supersession, keep `async: true` returning `in_flight` immediately and sync `async: false` returning `in_flight` (with completion mail) if summary + execution exceeds 60s (preserving `whiteboard_execute` `T0` contract), and update pool-wired `TestWhiteboardExecuteRecoveryRotation` (`internal/mcp/whiteboard_execute_recovery_test.go`) while keeping unwired tests synchronous mechanical.
  - *Rejected:* Dropping the `req.target.sidecar == nil` guard inline without detached continuation and the dedicated budget split, because it would stall callers, fail request-context validation, and lose deterministic mechanical fallback on holder exit or supersession.
- **(10553) [technical] B2 native/ACP session recovery persisted off-actor pooled rotation (confirmed 2026-12-30):** Route recovery restores (`recoverMissingNativeSession`, `handleMissingNativeSession`, conversation-open `NativeDiscardedAt` recovery, `handleACPDeadSession`) through the existing persisted off-actor `compactStageRetired` / `retireBeforeSummary` pooled rotation when a summary pool is wired, falling back synchronously to existing mechanical `queueNativeRecoveryRestore` / `queueACPRecoveryRestore` when no pool is wired or on budget/error expiry. Hold inbox/kick while preserving `resumeInputs` / `dead.acceptedInput`, the `TurnOpen` boundary, and retry latches (`resumeFallbackRetried`, `acpRecoveryRetried`), and keep `rememberDeadACP` teardown non-blocking.
  - *Rejected:* Blocking the actor loop on pooled inference or storing an in-memory-only checkpoint instead of using persisted off-actor rotation.
- **(10554) [technical] B3 companion handoff unlocked bounded pooled fold (confirmed 2026-12-30):** In `cmd/ws-mcp/companion_runtime.go` (`launchWorkLocked`), snapshot/stop `prev` cleanly before releasing `workLaunchMu` so `GET /api/companion/brain` and `Start()` are never stalled and in-flight messages on `prev` are not dropped during inference. Run an off-actor bounded pooled `runSummaryFold` with a tight timeout and runtime-close cancellation that falls back to mechanical `CompanionHandoffCarry`, keeping `companionCarryHistory` unchanged and updating stale "zero-LLM mechanical" comments on already-pooled persona/switch paths.
  - *Rejected:* Summarizing under `workLaunchMu`, because it would stall `GET /api/companion/brain` and `Start()` and risk dropping in-flight predecessor messages.
- **(10555) [announced] Placement, `T0` compatibility, and explicit out-of-scope fence (confirmed 2026-12-30):** Track this as standalone `refactor` ticket `261230-refactor-llm-compaction-part2-b1-b3` (`T0`), explicitly fencing B4 (`retiredSummaryRestart*` restart-replay cap fallback) and zero-delta reuse untouched; author and promote to `ready/` locally on Office PC per standing hub-role boundary, then push the ticket branch + RTM to Home Mac Main.
  - *Rejected:* Folding B4 or zero-delta reuse into this ticket, or leaving the B1-B3 placement and compatibility decision implicit rather than tracking it as a standalone `T0` refactor ticket.

## Constraints

- **Out of Scope (Explicit Fence):**
  - **B4:** Keep `retiredSummaryRestart*` bounded restart-replay fallback caps (`internal/wsagent/pooled_compaction.go`, `compaction.go`) untouched.
  - **Zero-delta reuse:** Keep `startPooledRotation`'s zero-delta short-circuit untouched.
  - **Companion chat carry:** Keep `companionCarryHistory` unchanged.
- **Compatibility (T0):** Preserve all MCP tool result shapes (`whiteboard_execute` sync/async/`in_flight`), HTTP APIs (`/api/companion/brain`), and store schemas (any new persisted field for B2 recovery staging must be additive `omitempty`). Unwired summary pool must continue taking the synchronous mechanical path cleanly so existing unwired unit tests remain deterministic.
- **Concurrency & Determinism (`ai-docs/manuals/testing.md`, `AGENTS.md`):** Never block the actor loop or `workLaunchMu` on LLM inference. Wire outer cancellation/shutdown to summary contexts with guaranteed reservation/lock cleanup. Use `wstestutil.Wait*`, fake clock (`s.whiteboardExecuteTimer`), and channel barriers (`controlledSummaryPool` / `installPooledSummary`) — zero raw sleeps, zero new ratchet baselines, and keep `TestCommonCodeHasNoHarnessNameBranch` green.
- **Telemetry & Audit:** Emit structured compaction summary telemetry (`compaction summary <step>: <class>`) and audit cut metadata (`mode`, `trigger`, `trigger_path`) consistent with Part 1 (`0511a9589e`).

## Prior Art

- `261230-bug-whiteboard-sidecar-toggle-llm-compaction` (`0511a9589e`) — Part 1 pooled rotation guard, `rotationFallback`, `startPooledRotation`, `controlledSummaryPool` / `installPooledSummary` test harness (`wsagent/pooled_summary_fixture_test.go`, `board_sidecar_settings_test.go`).
- `internal/wsagent/compaction.go` (`compactStageRetired` / `retireBeforeSummary`) — existing persisted off-actor rotation pattern reusable for B2.
- `internal/wsagent/session_migration_snapshot.go` (`foldMigration` / `runSummaryFold`) — existing off-actor bounded pooled fold reusable for B3.

## Phases

### Phase 1: Convert B1 (Executor Handoff), B2 (Native/ACP Recovery), and B3 (Companion Handoff) to LLM-First with Mechanical Fallback

With `(10552)`–`(10555)` confirmed on 2026-12-30 and recorded in `## Decisions`, this phase defines the exact budgets, lifecycle hooks, and test updates for `ready/` promotion:

1. **B1 — Whiteboard executor route handoff:** Enable pooled LLM compaction on `ContinueBoardSidecar` route changes with detached turn/drain-scoped continuation, dedicated short summary budget cap, mechanical fallback on timeout/holder-exit/supersession, preserved 60s sync / immediate `async: true` `in_flight` behavior, and updated `TestWhiteboardExecuteRecoveryRotation` + new timeout/cancel/supersession fallback tests.
2. **B2 — Native / ACP session recovery:** Route native missing-session and ACP dead-session recovery restores through persisted off-actor pooled rotation when a summary pool is wired (falling back cleanly to mechanical on unwired pool, budget expiry, or error), preserving queued inputs, `TurnOpen` boundary, retry latches, and non-blocking `rememberDeadACP` teardown.
3. **B3 — Companion handoff:** Decouple companion handoff summarization from `workLaunchMu` with clean `prev` snapshot/stop ordering and bounded off-actor pooled `runSummaryFold` (mechanical `CompanionHandoffCarry` fallback on timeout/error/close), preserving `companionCarryHistory` and refreshing stale comments.
4. **Verification:** Targeted `go test` across `internal/wsagent`, `internal/mcp`, and `cmd/ws-mcp` covering pooled LLM-first success, timeout/error/cancel/supersession mechanical fallback, unwired-pool sync determinism, race detector (`-race`) on new concurrency paths, and `TestWindowsTestStaticGuards` / `TestCommonCodeHasNoHarnessNameBranch`.
