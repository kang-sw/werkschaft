---
title: "비리드 부모 워커의 자식 메일 대기 중 유휴 프로세스 종료 및 재개"
related:
  261216-bug-worktree-release-settlement-barrier: verify sleeping non-lead parent with running children and pendingSettlement preserves worktree release occupancy safety
dropped: 2026-12-26
---

# Allow Idle Non-Lead Parent Workers to Stop Their OS Process While Awaiting Child Mail

## Background

During the `holder-process-leak-audit` on 2026-12-16, non-lead parent workers (such as `ticket-worker-elevated`, `review-handler`, and `ticket-handler`) that had already completed their own turn and were purely waiting for child subagent mail remained resident as heavy OS processes for 75–98 minutes.

In `agents-plugin-tool/internal/wsagent/runner_events_process.go:568-601`, `idleNow()` suppresses `stopProcess("idle_timeout")` whenever any direct child satisfies `keepsAwakeLocked()` (`agent_admission.go:184-205`). Because normal idle expiration calls `stopProcess("idle_timeout")` (`runner_conv.go:946-950`) — detaching the event stream and stopping only that conversation's OS process without closing the conversation or its ws children (`runner_events_process.go:392-424`) — a quiet non-lead parent worker can release its OS process after `DefaultIdleTimeout` (`10s`, `profile.go:47-52`), stay open and logically waiting (`AgentWaiting` / `SessionChildWaiting`, `agent_tools.go:316-329`, `runner_conv_state.go:158-159`) with its daemon conversation loop resident, and resume its session/thread cleanly when child mail arrives (`runner_conv_input.go:61-111, 594-601`, `runner_process.go:333-334`).

## Decisions

- **Owner approval (`holder-process-leak-audit` Proposal B, 2026-12-16 20:03 KST):** Proceed with allowing quiet non-lead parent workers to stop their OS process while waiting solely for child mail, without touching core `wsholdergo` / holder internals.
- **No holder changes:** All changes remain strictly in daemon `internal/wsagent` (and any `worktree_release` safety regression coverage if needed); do not modify `wsholdergo` holder internals.

## Open Decision Queue

Last ID: (5352)

- (5350) [open] [announced] Standalone feature ticket stem `261216-feat-wsagent-non-lead-parent-idle-process-sleep` (`todo/` -> `ready/` on settle) with T0 transparent compatibility tier.
  Citation: `AGENTS.md` `### Compatibility Tiers` and `ai-docs/manuals/release-compatibility.md` — changes are strictly in-memory runner idle process-stop gating with no on-disk store, wire protocol, or MCP schema modification; old and new binaries read and write identical session records and resume metadata.
- (5351) [open] [technical] Separate a dedicated non-lead process-sleep eligibility check from logical `idleNow()` over weakening `idleNow()`, `workingLocked()`, or `keepsAwakeLocked()`.
  Dedicated `canStopIdleProcessLocked` check over relaxing `idleNow()`/`workingLocked()`/`keepsAwakeLocked()` - `idleNow()` has five other callers (`auth_refresh.go:208`, `runner_recovery.go:358`, `runner_events_process.go:482`, `runner_operations.go:427`, `compaction_idle_nudge.go:190-273`) that require its existing conservative meaning, and `idleNow()` alone does not inspect unread `rec.Mail`, queued input, pending/persisted steers, approvals, control channels, armed mail debounce (`runner_mail_debounce.go:160-164`), or non-child local holding reasons (`spawn.go:514-524`). Separating process-sleep eligibility preserves logical holding (`c.holding`), interim-result suppression (`spawn.go:361-388`), top-level lead descendant visibility (`agent_admission.go:194-204`), and worktree occupancy safety while requiring every own-work guard (`pendingSettlement != nil`, active `turn`, `replaying`, `bgTasks > 0`, `bgGraceTimer != nil`, `compacting`, `compactCommand`, `ownsLiveExec()`, unread mail, queued input, pending steers/approvals/control ops, armed mail debounce, non-child local holding) to be clear before stopping the OS process.
- (5352) [open] [technical] Scope idle child-wait process sleep strictly to non-lead open parents (`!rec.Lead`) using `DefaultIdleTimeout` (`10s`) while leaving hosted top-level leads (`rec.Lead`), full parking (`runner_park.go:428-450`), and Werk durable-process handling (`runner_durable.go:14-15`) unchanged.
  Non-lead `!rec.Lead` process-less resident waiting over modifying hosted lead timeouts, parking parents with active children, or changing Werk durable-process lifecycle - `runner_park.go:428-450` intentionally forbids full parking while open resident children exist, hosted top-level leads rely on `hosted.lead_idle_timeout_seconds` and direct-child awake visibility, and branching strictly on record/profile lead status (never playbook/handler names) keeps multi-level sub-lead trees (`ticket-worker-elevated`, `review-handler`, `ticket-handler`) uniform and safe.

## Constraints

- Follow `ai-docs/manuals/performance.md` (reduce idle OS process / memory residency without adding hot-path file I/O).
- Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`: condition-based `wstestutil` waits, no raw `time.Sleep`/`time.After`; pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
- Follow `ai-docs/manuals/release-compatibility.md` (preserve T0 transparent compatibility).
- Follow `ai-docs/manuals/shipped-surface-boundary.md` (applicable to `agents-plugin-tool/`).
- Zero edits to `wsholdergo` holder internals. Preserve Go 1.23.0 module compatibility.

## Phases

### Phase 1: Non-Lead Child-Wait Idle Process Sleep and Safety Regressions

#### Goals

1. **Dedicated process-sleep eligibility gate (`agents-plugin-tool/internal/wsagent/runner_events_process.go`):**
   - Introduce a narrow process-sleep eligibility predicate used by the idle-timeout stop path (`runner_conv.go:946-950`) without altering `idleNow()`'s conservative semantics for its other callers (`auth_refresh.go:208`, `runner_recovery.go:358`, `runner_events_process.go:482`, `runner_operations.go:427`, `compaction_idle_nudge.go:190-273`).
   - Admit stopping the OS process on `idle_timeout` for non-lead parents (`!rec.Lead`) whose only active hold reason is live ws child conversations, while strictly refusing when ANY own-work guard is active: `pendingSettlement != nil`, active `turn`, `replaying`, `bgTasks > 0`, `bgGraceTimer != nil`, `compacting`, `compactCommand`, `ownsLiveExec()`, unread `rec.Mail`, queued input, pending/persisted steers, pending approvals, active control channels, armed mail debounce (`runner_mail_debounce.go:160-164`), non-child local holding (`spawn.go:514-524`), or Werk durable-process retention (`runner_durable.go:14-15`).
   - Keep `rec.Lead` hosted leads on their existing direct-child veto and `hosted.lead_idle_timeout_seconds` behavior.
   - Keep logical holding (`c.holding`), `workingLocked()`, `keepsAwakeLocked()`, interim-result suppression (`spawn.go:361-388`), and `runner_park.go:428-450` resident-child parking prohibitions unchanged.
   - Update the timeout documentation comment at `agents-plugin-tool/internal/wsagent/profile.go:481` to match the settled behavior.
2. **Wake-on-mail, worktree-occupancy, and settlement safety tests:**
   - Update `agents-plugin-tool/internal/wsagent/child_sleep_test.go:236` (`TestHeldTurnKeepsAWorkerAwakeUntilItsChildReports` or add matching non-lead sleep + hosted-lead retention tests) to prove a quiet non-lead parent worker stops its OS process after idle timeout while waiting for a running child, does NOT emit a premature completion/failure report or cancel/orphan its child, retains logical holding and `AgentWaiting` / `SessionChildWaiting` state, and wakes with retained session/thread identity when child mail arrives.
   - Preserve hosted-lead and own-exec awake invariants (`agents-plugin-tool/internal/wsagent/exec_lifecycle_test.go:105-146`), plus verify unread mail, queued input, pending steer, armed mail debounce, `bgTasks > 0` / `bgGraceTimer`, and `pendingSettlement != nil` all keep the parent process awake.
   - Add worktree-release regression coverage (`worktree_release_test.go` / `worktree_release_idle_test.go`) proving: (a) a sleeping non-lead parent with a running child/grandchild in the target checkout still blocks ordinary `worktree.release`, (b) a sleeping parent with `pendingSettlement != nil` cannot be quietly closed by idle release, and (c) a sleeping parent with no active children in the checkout still allows normal owned-idle release.

#### Verification

- From `agents-plugin-tool/`:
  - `go test -race -count=1 ./internal/wsagent`
  - `go test -race -count=1 ./internal/mcp -run 'TestWorktreeRelease'`
  - Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.


## Resolution (2026-12-26)

Owner (7677)=a (2026-12-26): ticket targets stopping non-lead parent OS processes while waiting on live child conversations; dropped per Owner condition to avoid risk and shrink backlog.
