---
title: "ws/agent.spawn_batch 및 소비-필터 수집 배리어(collection_release)"
related:
  261130-feat-ws-agent-spawn-inline-playbook: Lands first and supplies the playbook-item parser and launch path
  261130-feat-ws-explore-playbook-first-class: Independent hosted exploration resource and read-only collection use case
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 57f9094e54e8f706
sage-review-completeness-reviewed: 57f9094e54e8f706
---
# Batch child spawning and a consumption-filtered collection barrier

## Background

Launch N children in one lead turn and collect their output into one parent wakeup without losing intermediate mail or automatic reports. Keep spawn and collection independently composable. Collector work can proceed alongside 261130-feat-ws-agent-spawn-inline-playbook. Owner direction (1858) lands the dedicated playbook spawn tool before batch MCP exposure.

## Decisions

- Owner confirmations (1851)=a, (1852)=a, (1853)=a, (1854)=a, (1856)=a: park ws/code; ws/agent.execute is out of scope and deferred to a separate future topic.
- Add these MCP primitives under ws/agent.*:
  ```text
  ws/agent.spawn_batch(session_key, agents: [...], collect?: bool,
                       mode?: "turn_done"|"any_mail", timeout_sec?: int)
  ws/agent.collection_release(session_key, id)
  results[]: {ok: true, id, ...} | {ok: false, error}
  ```
  Per-item partial success (1854)=a: failed items do not roll back live successful siblings; successful siblings enroll when collection is requested. All failures leave no dangling collection. Existing admission is in `agents-plugin-tool/internal/wsagent/agent_spawn.go:64-105,112-145`.
- Install membership around launch and seal it before completion can release the barrier: fast children must never escape collection, and callers need no separate end call. Return the collection identity needed for manual release when collecting.
- Call shape: `collect` defaults to false, so spawn_batch without it is exactly N independent spawns with ordered results. `mode` defaults to turn_done and is ignored without `collect`. `timeout_sec` omitted means no timeout; when given it must be a positive integer. An empty `agents` array is rejected as an invalid argument. The response carries a top-level `collection: {id, mode, members: [child ids], timeout_sec?}` beside `results[]` only when `collect` is true and at least one item launched; otherwise the field is absent. Opt-in over default-on - spawn and collection stay independently composable and a plain batch matches legacy single-spawn delivery.
- collection_release: an unknown id, an id owned by another parent, and an already released or expired id all return the same not-found error, so the tool leaks no other parent's collection existence; a successful release flushes held entries in one parent wakeup and removes the RAM entry.
- any_mail release: each sealed member is satisfied by its first delivered mailbox.send to the parent, its automatic completion notice, or reaching a terminal state (failed, interrupted, closed) without mail; the barrier releases once every member is satisfied, flushing all held entries in one parent wakeup. After release, later mail and notices from members deliver normally. Per-member over any-member release - the owner wording is "at least one mail per member".
- turn_done holds a member's question to the parent until its turn ends, so a member that blocks waiting for a parent reply stalls until timeout_sec or collection_release. Shipped guidance steers interactive children to any_mail or a timeout_sec.
- Default mode turn_done holds each collected child's intermediate mailbox.send messages AND automatic completion notice until its target turn generation is terminal; release all accumulated entries/notices together in ONE parent wakeup once every sealed member is terminal. any_mail supports peer-lead/single-reply workflows where at least one mail per member suffices. Optional timeout_sec fails open on expiry: held entries flush in one parent wakeup and later member mail and notices deliver normally. collection_release manually releases/cancels an active barrier and immediately flushes held mail/reports to the parent.
- Runner owns RAM membership, target turn/generation fencing, and independent terminal tracking using actual sender identity and parent-child relationship, never textual "agent:" labels. Later follow-up turns must not contaminate closed collections. Existing report ownership/generation foundations: `agents-plugin-tool/internal/wsagent/spawn.go:313-367` and `agents-plugin-tool/internal/wsagent/runner_events.go:1572-1575`.
- Filter at consumption across BOTH durable mailbox and PendingReports delivery paths, leaving envelopes untouched in their existing queues. Evidence: `agents-plugin-tool/internal/wsmailbox/memstore.go:349-357`, `agents-plugin-tool/internal/mcp/mailbox_tools.go:59-74,177-193`, `agents-plugin-tool/internal/wsagent/spawn.go:313-367`, and `agents-plugin-tool/internal/wsagent/children.go:446-498,610-636`. Apply filtering at lead-mail consumption (`agents-plugin-tool/internal/mcp/lead_mail.go:175-180`), conversation mail (`agents-plugin-tool/internal/wsagent/runner_conv_input.go:24-65`), and conversation report admission. Suppressing wswake.Mailbox.Wake alone cannot work: shared hub wakes and polling recheck queued mail (`agents-plugin-tool/internal/wsmailbox/wait.go:100-130`). Unrelated user/peer/non-member inputs remain immediate and leave the member barrier active.
- Collection terminal handling is independent of holdsReport, which holds the parent's upward completion (`agents-plugin-tool/internal/wsagent/children.go:766-805`) and is bypassed for failed turns (`agents-plugin-tool/internal/wsagent/spawn.go:254-275`). Observe close directly: it emits no turn_done (`agents-plugin-tool/internal/wsagent/runner_events.go:1564-1613`). Count failed/interrupted/closed children as terminal; raw backend errors undergoing quota failover are not terminal (`agents-plugin-tool/internal/wsagent/runner_events.go:517-529`). PendingReports startup retry (`agents-plugin-tool/internal/wsagent/children.go:507-532`, `deliverPending`; lines 501-503 are the `takeReport` hand-off inside `deliver`) and reportLast post-callback stamping (`agents-plugin-tool/internal/wsagent/spawn.go:389-417`) must be idempotent.
- RAM-only collection membership disappears on daemon restart, allowing existing durable queues/reports to deliver normally (fail-open). Active collection summaries must be visible after compaction in RestoreBundle/workflow state; the existing restore hook is `agents-plugin-tool/internal/wsagent/compaction.go:2510-2513`. A summary lists the collection id, mode, deadline when set, each member id with its pending/satisfied/terminal state, and the held entry count.
- **Item dispatch, owner (1906)=a.** Select the validator by presence of the `playbook` key, even when its value is empty, null, or invalid. With that key, reuse the `agent.spawn_playbook` parser and launch path from 261130-feat-ws-agent-spawn-inline-playbook, including bare `<stem>`, colon elevation `<stem>:<size>`, optional authority, and the plan-reserving and sublead exclusions. Reject `tier`, `system_prompt_path`, `system_prompt`, and `playbook_context` on this branch. Without the key, reuse the existing `agent.spawn` parser and launch behavior, including required `tier`, `authority`, and `prompt`. Authentication and response formatting are batch-envelope concerns. Both paths run the same per-child admission as their standalone tools. An invalid item produces its own error without falling through to plain spawn.
- **Compatibility and fallback.** Use batch only when advertised. If unavailable or a stale forwarding target definitively refuses the operation before launch, spawn the items individually without collection. Use `agent.spawn_playbook` for playbook items when available and the companion's explicit render + plain spawn fallback on a pre-feature target. Plain items use plain spawn throughout. A partial result or an ambiguous transport failure cannot trigger whole-batch replay.
- **Schema budget.** Keep the `agents[]` item schema a compact object with a short description of key-based dispatch. Share validation with the standalone tools. A nested pair of full tool schemas would exceed `toolSchemaByteCap = 1450` (`mcp/tool_schema_size_test.go:21,91`). Verify `agent.spawn_batch` and `agent.collection_release` are listed where authorized and each fits on ws-lead, wsflow-lead and forwarding-worker.
- **Companion order.** Runner work can proceed in parallel. Land 261130-feat-ws-agent-spawn-inline-playbook first per (1858), and require both branches at the initial public batch landing. 261130-feat-ws-explore-playbook-first-class ships independently via render + plain spawn. Its prospective inline syntax at `6e59a6d1e` predates (1881)=a. For collection, use read-only playbook items such as `{playbook: "explore", prompt: "<question>", authority: "read-only"}` or `explore:medium` for a broader question. Keep its single-key and final-report contract. The office WIP branches `cure-relay-dean` and `manor-quit-water` predate (1881)=a and are superseded by implementation against these revised tickets.
- **Compatibility tier: T0 transparent.** Old 0.54.x callers and forwarders keep the plain spawn request and routing (`mcp/agent_tools.go:84-99,158-181,218-240,443-459`). New callers use tool discovery and the fallback above with pre-feature 0.54.x daemons, which refuse unknown tools or token operations before launch (`mcp/server_dispatch.go:507`, `wsagent/agent_delivery.go:864-884`). Collection state is RAM-only, and existing durable queues and reports retain their formats and delivery contracts (source paths above). On restart or downgrade, held entries become ordinarily deliverable, with no migration needed on reopen. The existing major.minor launcher and hello checks still apply (`agents-plugin/bin/ws-mcp-launcher.py:1839-1847`, `wsdashboard/proxy.go:281-284`).

## Constraints

Applicable AGENTS.md Implementation Conventions (read before implementation):

- `ai-docs/manuals/shipped-surface-boundary.md` for `agents-plugin/`, `agents-plugin-wsflow/`, and `agents-plugin-tool/`: shipped instructions remain downstream-resolvable.
- `ai-docs/manuals/skill-authoring.md` for changed rsrc, skills, and embedded conventions: apply the invariant checklist to changed Invariants/Constraints lines.
- `ai-docs/manuals/wsflow-mirroring.md` for shared playbooks and wsflow: regenerate mirrors and verify product-mode guidance and shims.
- `ai-docs/manuals/ws-mcp.md` for `agents-plugin-tool/internal/mcp/`: preserve dispatch, authorization, schema, and forwarding contracts.
- `ai-docs/manuals/release-compatibility.md` for `agents-plugin-tool/internal/`: verify directional compatibility against the final code.
- `ai-docs/manuals/performance.md` for `agents-plugin-tool/`: interactive state stays in memory; count file operations per action before/after.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

Owner verification rule: run Go tests remotely on `w5090`; do not run local `go test` on the Windows V3 PC. Ticket files themselves are Type 5 Git-tracked files; feature state adds no persisted storage type or disk schema.

Additional performance contract: collection membership, timers, terminal fences, release, and summary access add zero disk files and zero extra file touches; use existing durable mail/report storage unchanged.

## Prior Decisions

- 68e08d40 (2026-11-30, commit): "Owner (1852)=a: terminal-turn collection by default, optional any_mail and fail-open timeout/manual release." — bearing: supports
- 68e08d40 (2026-11-30, commit): "Owner (1854)=a: batch per-item partial success preserves live successful siblings and enrolls only successes." — bearing: supports
- 261117-feat-ws-agent-tools-mailbox-routing (2026-11-17, Decisions): "Report-hold rule kept. A child's final report is an automatic system mail to its parent, held while the child's own children are awake." — bearing: constrains
- bba7dd6b (2026-11-29, commit): "Child completion audit: the runtime report path (wsagent/children.go takeReport/steered/unsteer) sends each report once; the duplicate reports seen come from children calling mailbox.send in addition to the automatic turn-end report" — bearing: constrains
- 3cbd752a (2026-11-27, commit): "Lock order r.mu then c.mu; c.wmu before c.mu in sendFrom; maybePark holds wmu." — bearing: constrains
- 3d380a90 (2026-11-20, commit): "Codex children with inner subagents lost their first final report: kick() cleared the held completed turn (hold(nil)) when the inner child report opened the successor turn" — bearing: constrains
- 31939350 (2026-11-16, commit): "Reuse existing spawn notifications and synchronized child turn/send-coverage/held-result state rather than adding a config key, activity abstraction, or changing report delivery and parent wakeups." — bearing: constrains
- 261112-feat-ws-mcp-pi-spawn-recursion (2026-11-12, Decisions): "A worker's report waits for its children. While a Pi worker has a direct child whose report it has not yet received, the worker's own settled turns are not reported upstream" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/ (agent_spawn.go, spawn.go, children.go, runner_events.go, runner_conv_input.go, compaction.go), internal/mcp/ (agent_tools.go, lead_mail.go, mailbox_tools.go), internal/wsmailbox/ |
| scope.surface | cross-module | new MCP tools agent.spawn_batch and agent.collection_release spanning wsagent, mcp, and wsmailbox consumption paths |
| scope.new_public_symbol | yes | ws/agent.spawn_batch and ws/agent.collection_release (neither exists: grep for spawn_batch, collection_release, SpawnBatch in agents-plugin-tool/internal returned nothing) |
| scope.new_type_contract | yes | spawn_batch agents[] item and results[] union, collection identity returned for release, collection summary in RestoreBundle |
| scope.test_surface | new-files | existing wsagent/agent_spawn_test.go and mcp/agent_tools_test.go cover single spawn only; Phase 1 and 2 verification names new collection delivery tests |
| complexity.reuse_points | confirmed | AgentSpawn admission at wsagent/agent_spawn.go#L64-L145 read; conv.publish and PendingReports at wsagent/spawn.go#L313-L367 read |
| complexity.side_effect_risk | high | filters both durable mailbox and PendingReports consumption paths and must not disturb holdsReport, quota failover, or report ordering |
| risk.correctness | high | concurrent enrollment, terminal generation fences, release races, and duplicate report callbacks in shared Runner state |
| risk.fit | moderate | additive tools with RAM-only state fit the existing Runner and spawn plumbing but add a new consumption filter across three layers |
| risk.test | high | race-sensitive behavior verified only remotely on w5090 with many timing scenarios |
| risk.security_or_contract | moderate | parent authorization on collection_release and per-item authority admission; T0 additive, no legacy wire or store schema change |

## Phases

### Phase 1: Runner collector and delivery filtering

Implement RAM collection ownership, launch-time enrollment/sealing, terminal generation fences, and release coordination in wsagent. Filter mail/report consumption before destructive claiming or conversation admission so held entries stay in their existing durable locations. Cover terminal/exhaustion routing, close, interrupted/failed turns, quota retries, report callback races, startup retries, timeout/manual release, and compaction restore summaries. Do not use holdsReport as the collection completion detector.

Verification: remotely on w5090 run focused go test -race for Runner, mailbox, and collection delivery. Exercise fast completion during enrollment; multiple intermediate mails then terminal notices; unrelated inputs while collecting; any_mail per-member satisfaction (first mail, completion notice, or terminal without mail) and normal delivery of post-release member mail; failed/interrupted/closed members; successful quota continuation; later follow-up generations; simultaneous timeout/release/completion; duplicate report callbacks and startup PendingReports retries. Assert one release wakeup, no premature delivery via shared wakes/polling or either report path, no losses/duplicate collection release, and fail-open restart with unchanged durable envelopes. Confirm compaction summaries carry the fields listed in Decisions with accurate pending state, and count zero additional file operations. Public MCP exposure waits for Phase 2.

### Phase 2: Batch/release MCP surfaces and workflow guidance

Depends on Phase 1. At public landing, use the merged `agent.spawn_playbook` validator/parser and the existing `agent.spawn` validator/parser with the key-presence dispatch above. Expose both batch tools through local and worker-forwarded paths with parent authorization. Return ordered per-item results. Enroll successful children, preserve live siblings on errors, and close an empty collection when all launches fail.

Verify on w5090 with focused MCP integration tests under `go test -race`. Exercise local and forwarded mixed batches with plain spawn, default/elevated playbook sizes, invalid playbook values and incompatible fields, successful and denied siblings, width saturation, invalid worktrees/authority, all failures, empty `agents`, omitted `collect`, fast children, and manual release. Verify legacy single spawns, equal not-found errors for unknown/foreign/released IDs, and both new schemas on ws-lead, wsflow-lead and forwarding-worker under `TestListedToolSchemasFitByteCap`. Exercise pre-feature fallback for both item types and stale forwarding-target refusal. Update applicable workflow guidance and wsflow mirrors, including the `any_mail`/timeout steer for interactive children, and run mirror and contract tests. Record lead-call and wakeup counts and file operations. An N-child collection takes one spawn call and one parent wakeup, with zero additional file operations.
