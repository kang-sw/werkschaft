---
title: "ws/agent.spawn_batch 및 소비-필터 수집 배리어(collection_release)"
related:
  261130-feat-ws-agent-spawn-inline-playbook: Independent companion; share the spawn spec parser if inline rendering lands first
---
# Batch child spawning and a consumption-filtered collection barrier

## Background

Launch N children in one lead turn and collect their output into one parent wakeup without losing intermediate mail or automatic reports. Keep spawn and collection independently composable. This ticket can land in parallel with or after 261130-feat-ws-agent-spawn-inline-playbook; it has no hard dependency on inline rendering.

## Decisions

- Owner confirmations (1851)=a, (1852)=a, (1853)=a, (1854)=a, (1856)=a: park ws/code; ws/agent.execute is out of scope and deferred to a separate future topic.
- Add these MCP primitives under ws/agent.*:
  ```text
  ws/agent.spawn_batch(session_key, agents: [...], collect?: bool,
                       mode?: "turn_done"|"any_mail", timeout_sec?: int)
  ws/agent.collection_release(session_key, id)
  results[]: {ok: true, id, ...} | {ok: false, error}
  ```
  Each agents[] item uses standard spawn specification parsing and admission, naturally including playbook when available. Per-item partial success (1854)=a: failed items do not roll back live successful siblings; successful siblings enroll when collection is requested. All failures leave no dangling collection. Existing admission is in `agents-plugin-tool/internal/wsagent/agent_spawn.go:64-105,112-145`.
- Install membership around launch and seal it before completion can release the barrier: fast children must never escape collection, and callers need no separate end call. Return the collection identity needed for manual release when collecting.
- Default mode turn_done holds each collected child's intermediate mailbox.send messages AND automatic completion notice until its target turn generation is terminal; release all accumulated entries/notices together in ONE parent wakeup once every sealed member is terminal. any_mail supports peer-lead/single-reply workflows where at least one mail per member suffices. Optional timeout_sec fails open on expiry. collection_release manually releases/cancels an active barrier and immediately flushes held mail/reports to the parent.
- Runner owns RAM membership, target turn/generation fencing, and independent terminal tracking using actual sender identity and parent-child relationship, never textual "agent:" labels. Later follow-up turns must not contaminate closed collections. Existing report ownership/generation foundations: `agents-plugin-tool/internal/wsagent/spawn.go:313-367` and `agents-plugin-tool/internal/wsagent/runner_events.go:1572-1575`.
- Filter at consumption across BOTH durable mailbox and PendingReports delivery paths, leaving envelopes untouched in their existing queues. Evidence: `agents-plugin-tool/internal/wsmailbox/memstore.go:349-357`, `agents-plugin-tool/internal/mcp/mailbox_tools.go:59-74,177-193`, `agents-plugin-tool/internal/wsagent/spawn.go:313-367`, and `agents-plugin-tool/internal/wsagent/children.go:446-498,610-636`. Apply filtering at lead-mail consumption (`agents-plugin-tool/internal/mcp/lead_mail.go:175-180`), conversation mail (`agents-plugin-tool/internal/wsagent/runner_conv_input.go:24-65`), and conversation report admission. Suppressing wswake.Mailbox.Wake alone cannot work: shared hub wakes and polling recheck queued mail (`agents-plugin-tool/internal/wsmailbox/wait.go:100-130`). Unrelated user/peer/non-member inputs remain immediate and leave the member barrier active.
- Collection terminal handling is independent of holdsReport, which holds the parent's upward completion (`agents-plugin-tool/internal/wsagent/children.go:766-805`) and is bypassed for failed turns (`agents-plugin-tool/internal/wsagent/spawn.go:254-275`). Observe close directly: it emits no turn_done (`agents-plugin-tool/internal/wsagent/runner_events.go:1564-1613`). Count failed/interrupted/closed children as terminal; raw backend errors undergoing quota failover are not terminal (`agents-plugin-tool/internal/wsagent/runner_events.go:517-529`). PendingReports startup retry (`agents-plugin-tool/internal/wsagent/children.go:501-503`) and reportLast post-callback stamping (`agents-plugin-tool/internal/wsagent/spawn.go:389-417`) must be idempotent.
- RAM-only collection membership disappears on daemon restart, allowing existing durable queues/reports to deliver normally (fail-open). Active collection summaries must be visible after compaction in RestoreBundle/workflow state; the existing restore hook is `agents-plugin-tool/internal/wsagent/compaction.go:2510-2513`.
- Compatibility is T0: additive tools, RAM-only collection state, zero on-disk store/event schema changes; legacy callers and single agent.spawn behavior are unaffected. Existing queue/report persistence remains authoritative (source paths above); reopening delivers retained entries with no collection migration.

## Constraints

Applicable AGENTS.md Implementation Conventions (read before implementation):

- `ai-docs/manuals/shipped-surface-boundary.md` for `agents-plugin/`, `agents-plugin-wsflow/`, and `agents-plugin-tool/`: shipped instructions remain downstream-resolvable.
- `ai-docs/manuals/skill-authoring.md` for changed rsrc, skills, and embedded conventions: apply the invariant checklist to changed Invariants/Constraints lines.
- `ai-docs/manuals/wsflow-mirroring.md` for shared playbooks and wsflow: regenerate mirrors and verify product-mode guidance and shims.
- `ai-docs/manuals/ws-mcp.md` for `agents-plugin-tool/internal/mcp/`: preserve dispatch, authorization, schema, and forwarding contracts.
- `ai-docs/manuals/release-compatibility.md` for `agents-plugin-tool/internal/`: verify directional compatibility against the final code.
- `ai-docs/manuals/performance.md` for `agents-plugin-tool/`: interactive state stays in memory; count file operations per action before/after.

Owner verification rule: run Go tests remotely on `w5090`; do not run local `go test` on the Windows V3 PC. Ticket files themselves are Type 5 Git-tracked files; feature state adds no persisted storage type or disk schema.

Additional performance contract: collection membership, timers, terminal fences, release, and summary access add zero disk files and zero extra file touches; use existing durable mail/report storage unchanged.

## Phases

### Phase 1: Runner collector and delivery filtering

Implement RAM collection ownership, launch-time enrollment/sealing, terminal generation fences, and release coordination in wsagent. Filter mail/report consumption before destructive claiming or conversation admission so held entries stay in their existing durable locations. Cover terminal/exhaustion routing, close, interrupted/failed turns, quota retries, report callback races, startup retries, timeout/manual release, and compaction restore summaries. Do not use holdsReport as the collection completion detector.

Verification: remotely on w5090 run focused go test -race for Runner, mailbox, and collection delivery. Exercise fast completion during enrollment; multiple intermediate mails then terminal notices; unrelated inputs while collecting; any_mail; failed/interrupted/closed members; successful quota continuation; later follow-up generations; simultaneous timeout/release/completion; duplicate report callbacks and startup PendingReports retries. Assert one release wakeup, no premature delivery via shared wakes/polling or either report path, no losses/duplicate collection release, and fail-open restart with unchanged durable envelopes. Confirm compaction shows accurate pending summaries and count zero additional file operations. Public MCP exposure waits for Phase 2.

### Phase 2: Batch/release MCP surfaces and workflow guidance

Depends on Phase 1. Expose spawn_batch and collection_release schemas, dispatch, worker forwarding, and parent authorization. Reuse standard spawn parsing and per-item width/authority/worktree admission. Return ordered per-item success/error results and collection identity; enroll only successful children, preserve live siblings on errors, and close empty collections when all launches fail. Reuse inline playbook support if present without making it a prerequisite.

Verification: remotely on w5090 run affected MCP integration tests with go test -race for local and forwarded paths, mixed successful/denied items, width saturation, invalid worktrees/authority, all failures, fast children, and manual release. Verify normal single-spawn and legacy callers remain unchanged and unauthorized parents cannot release collections. Update workflow manual/tool guidance and applicable wsflow mirrors; run mirror/contract tests. Record batch lead-turn reduction and per-action file counts.
