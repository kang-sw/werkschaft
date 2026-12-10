---
title: "정기 ephemeral 소형 에이전트 기반 프로젝트·티켓 자동 위생 정리 및 트리아지 보고"
related:
  261204-feat-daemon-review-patrol-two-stage-escalation: sibling daemon-managed background agent pattern (post-merge review patrol vs periodic project/ticket hygiene triage)
  261210-feat-tickets-query-ghost-lease-and-merge-release: complementary live ghost-lease detection in tickets.query that periodic triage can surface alongside stale tickets
---
# Periodic Ephemeral Small-Tier Project and Ticket Triage Agent

## Background

Developers and teams rarely run manual ticket and repository housekeeping on their own. Over time, ticket boards and workspaces accumulate stale state:
- `ready/` tickets whose implementation already landed on the base branch or whose work was superseded,
- tickets left in `ready/` awaiting manual human/visual checks or aged `## Blocked` notes,
- dead commit hash references in `todo/` or `ready/` tickets,
- stale origin leases (especially remote-clone ghosts that local `tickets.query` intentionally leaves unflagged), and
- broader project hygiene drift (stale pooled worktrees, drifted docs/notes, accumulated clutter).

Adding blocking `user-check` ledger states or mid-completion `ask-user` pauses to `worker-stop-protocol.md` / `/lead-run` risks stalling unattended overnight runs and adds unnecessary workflow ceremony. Instead, spawning a lightweight ephemeral `small`-tier agent on a recurring schedule (e.g., weekly) to audit project and ticket state and report an actionable sanitize/triage digest to a lead session keeps routine execution unblocked while preventing backlog decay.

## Decisions

- **Keep existing ticket completion and `/lead-run` flow unblocked.** Do not add a blocking `user-check` ledger state, a whiteboard-to-ticket closing gate, or a `worker-stop-protocol.md` `ask-user` stop rule for post-merge visual checks.
  - Rejected: adding a dedicated `user-check` ledger / whiteboard closing gate (YAGNI; adds cross-store coupling); adding a `worker-stop-protocol.md` `ask-user` pause for visual checks (risks stalling unattended overnight `/lead-run` loops).
- **Periodic automated ephemeral `small`-tier triage agent.** Rely on a recurring automatically spawned ephemeral `small`-tier agent that audits ticket and project hygiene and reports findings to the session rather than relying on manual human-initiated cleanup.
- **Backlog placement (`todo/`).** Captured as a `todo/` backlog ticket; architecture, trigger mechanism, cadence, scope, and mutation posture remain unsettled and must be decided via an Open Decision Queue before `ready/` promotion.

## Constraints

- **Downstream-first and project-neutral (`ai-docs/manuals/shipped-surface-boundary.md`):** shipped prompts, playbooks, config defaults, and code must work for any downstream project and must not hardcode repository-specific branch names, ticket conventions, or host paths.
- **Corporate PC file-I/O and background CPU discipline (`ai-docs/manuals/performance.md`):** bounded file/git inspection, no hot-path polling, and no overlapping or catch-up spawn storms when a previous run is pending or the host was offline.
- **Compatibility (`ai-docs/manuals/release-compatibility.md`):** target T0 (opt-in config/playbook/scheduler additions) unless a stronger compatibility boundary is explicitly approved before `ready/` promotion.
- **Non-disruptive execution:** must never disrupt active workers, stall unattended `/lead-run` queues, or silently mutate branches/tickets before mutation posture is explicitly settled.

## Unsettled Design Axes (To Settle Before `ready/` Promotion)

These choices are deliberately unsettled and must be opened as policy items before promoting this ticket to `ready/`:

1. **Scheduling and trigger layer:** daemon-managed project-scoped recurring scheduler (sibling to `261204-feat-daemon-review-patrol-two-stage-escalation`) vs. extending `ws/cron` to project scope vs. an opt-in playbook/recipe triggered from lead-scoped `ws/cron`.
2. **Default cadence and opt-in posture:** disabled by default vs. opt-in weekly schedule, configurable interval/cron expression, and cooldown / single-flight guards.
3. **Audit scope:** ticket board hygiene only (already-landed `ready/` tickets, aged `## Blocked` / visual-check-remaining tickets, dead commit refs, stale leases, `todo/`/`idea/` decay) vs. broader project hygiene (stale worktrees, drifted docs/notes, stray temp artifacts).
4. **Report delivery and mutation posture:** strictly read-only ephemeral report delivered to an active/designated lead session (whiteboard/inbox/chat) vs. optional allowlisted safe auto-cleanups.

## Phases

### Phase 1: Settle design and implement periodic ephemeral project/ticket triage agent

- Resolve the unsettled design axes above into confirmed `## Decisions` before `ready/` promotion.
- Implement the settled scheduler/trigger, ephemeral `small`-tier triage prompt/playbook, and session report delivery path.
- Verify on `w5090` with targeted automated tests covering single-flight/cooldown guards, read-only/mutation boundaries, and downstream-neutral prompt/output contracts.
