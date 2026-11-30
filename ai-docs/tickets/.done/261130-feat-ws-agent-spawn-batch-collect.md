---
title: "ws/agent.spawn_batch 및 소비-필터 수집 배리어(collection_release)"
related:
  261130-feat-ws-agent-spawn-inline-playbook: Lands first and supplies the playbook-item parser and launch path
  261130-feat-ws-explore-playbook-first-class: Independent hosted exploration resource and read-only collection use case
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 725548bf51f1a7f4
sage-review-completeness-reviewed: 725548bf51f1a7f4
completed: 2026-12-01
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
  Per-item partial success (1854)=a: failed items do not roll back live successful siblings; successful siblings enroll when collection is requested. All failures leave no dangling collection. Existing admission is in `agents-plugin-tool/internal/wsagent/agent_spawn.go:24-105,112-145`.
- Install membership around launch and seal it before completion can release the barrier: fast children must never escape collection, and callers need no separate end call. Return the collection identity needed for manual release when collecting.
- Call shape: `collect` defaults to false, so spawn_batch without it is exactly N independent spawns with ordered results. `mode` defaults to turn_done and is ignored without `collect`. `timeout_sec` omitted means no timeout; when given it must be a positive integer. An empty `agents` array is rejected as an invalid argument. The response carries a top-level `collection: {id, mode, members: [child ids], timeout_sec?}` beside `results[]` only when `collect` is true and at least one item launched; otherwise the field is absent. Opt-in over default-on - spawn and collection stay independently composable and a plain batch matches legacy single-spawn delivery.
- **Timeout clock (1938).** The `timeout_sec` clock starts when the collection is sealed, after the last item's launch admission. The response echoes `timeout_sec`, and the compaction summary's deadline is fixed at sealing. Expiry cannot release held entries while siblings are still launching. Seal-start over admission-start: the barrier cannot release before sealing anyway, so an admission-start clock would need a separate expire-at-seal path. A seal-start clock bounds an early child's extra hold to the enrollment duration plus `timeout_sec`. Enrollment is bounded by per-item launch admission and does not wait for child turns. Rejected: starting the clock at batch admission.
- **Empty release (1939).** Every release, whether by satisfaction, timeout, or `collection_release`, wakes the parent at most once and not at all when nothing is held. If every held entry was consumed by explicit pulls (1934), or every member ended without mail or a report, the release removes the collection silently. Silent over a synthetic "collection released" notice: a plain spawn delivers nothing to the parent in these cases, so silence matches legacy delivery and adds no new input type to either delivery path under T0. A parent that pulled explicitly is already active. Rejected: a synthetic release notice.
- collection_release: an unknown id, an id owned by another parent, and an already released or expired id all return the same not-found error, so the tool leaks no other parent's collection existence; a successful release flushes held entries in one parent wakeup and removes the RAM entry.
- any_mail release: each sealed member is satisfied by its first delivered mailbox.send to the parent, its automatic completion notice, or reaching a terminal state (failed, interrupted, closed) without mail; the barrier releases once every member is satisfied, flushing all held entries in one parent wakeup. After release, later mail and notices from members deliver normally. Per-member over any-member release - the owner wording is "at least one mail per member".
- turn_done holds a member's question to the parent until its turn ends, so a member that blocks waiting for a parent reply stalls until timeout_sec or collection_release. Shipped guidance steers interactive children to any_mail or a timeout_sec.
- Default mode turn_done holds each collected child's intermediate mailbox.send messages AND automatic completion notice until its target turn generation is terminal; release all accumulated entries/notices together in ONE parent wakeup once every sealed member is satisfied under (1933): terminal, with that generation's completion notice queued or none expected. any_mail supports peer-lead/single-reply workflows where at least one mail per member suffices. Optional timeout_sec fails open on expiry: held entries flush in one parent wakeup and later member mail and notices deliver normally. collection_release manually releases/cancels an active barrier and immediately flushes held mail/reports to the parent.
- Runner owns RAM membership, target turn/generation fencing, and independent terminal tracking using actual sender identity and parent-child relationship, never textual "agent:" labels. Later follow-up turns must not contaminate closed collections. Existing report ownership/generation foundations: `agents-plugin-tool/internal/wsagent/spawn.go:316-367` for parent ownership and settled turns and `agents-plugin-tool/internal/wsagent/runner_events.go:1572-1575` for the close-time completion fence.
- Filter at consumption across BOTH durable mailbox and PendingReports delivery paths, leaving envelopes untouched in their existing queues. Evidence: `agents-plugin-tool/internal/mcp/agent_report.go:13-36` and `agents-plugin-tool/internal/wsmailbox/memstore.go:349-357` for the automatic system-mail path, `agents-plugin-tool/internal/mcp/mailbox_tools.go:59-74,177-193`, `agents-plugin-tool/internal/wsagent/spawn.go:313-367`, and `agents-plugin-tool/internal/wsagent/children.go:446-498,610-636`. Apply filtering at lead-mail consumption (`agents-plugin-tool/internal/mcp/lead_mail.go:175-180` and the shared destructive claim in `agents-plugin-tool/internal/mcp/mailbox_tools.go:249-258`), conversation mail (`agents-plugin-tool/internal/wsagent/runner_conv_input.go:24-65`), and conversation report admission. Suppressing wswake.Mailbox.Wake alone cannot work: shared hub wakes and polling recheck queued mail (`agents-plugin-tool/internal/wsmailbox/wait.go:100-130`). Unrelated user/peer/non-member inputs remain immediate and leave the member barrier active.
- Collection terminal handling is independent of holdsReport, which holds the parent's upward completion (`agents-plugin-tool/internal/wsagent/children.go:772-805`) and is bypassed for failed turns (`agents-plugin-tool/internal/wsagent/spawn.go:254-275`). Observe close directly: it emits no turn_done (`agents-plugin-tool/internal/wsagent/runner_events.go:1564-1617`). Count failed/interrupted/closed children as terminal; raw backend errors undergoing quota failover are not terminal (`agents-plugin-tool/internal/wsagent/runner_events.go:517-529`). PendingReports startup retry (`agents-plugin-tool/internal/wsagent/runner_startup.go:299-300` calls `deliverPending` in `agents-plugin-tool/internal/wsagent/children.go:507-532`) and reportLast post-callback stamping (`agents-plugin-tool/internal/wsagent/spawn.go:392-424`) must be idempotent.
- **Entry provenance (1932).** Correlate held entries through a RAM side index in the collection, keyed by the queued entry's identity and recorded at enqueue on the authenticated path: the runner's own completion-report post (`agents-plugin-tool/internal/mcp/agent_report.go:13-36`) records (member, ReportID), and a member's `mailbox.send` records (member reply-id, current turn generation) from the authenticated sender key. The consumption filter matches only indexed entries. The display label is never parsed. The index is idempotent on ReportID, so the append-before-stamp duplicate (`agents-plugin-tool/internal/wsagent/spawn.go:392-424`) and startup retries cannot double-count. Restart drops the index and fails open with the membership. Side index over new envelope `From`/correlation fields, because durable envelope formats stay unchanged under T0 (`agents-plugin-tool/internal/wsmailbox/store.go:86-96`). Implementation must confirm that both the lead memstore and the conversation report paths expose a stable entry identity at enqueue. If one does not, record the correlation at that path's hand-off instead of adding an envelope field. Known limitation: a plain-spawn item whose prompt came from an explicit worker-role render, including the legacy fallback route, also holds a render-minted lead-scoped key whose parent is the collecting lead. Mail sent under that second key is not indexed, so it bypasses the hold and does not satisfy any_mail. Shipped guidance sends mail with the spawn key. A test documents this limitation.
- **turn_done satisfaction (1933).** A turn_done member is satisfied when its target generation is terminal AND that generation's automatic completion notice has been queued, or when none will come (failed, interrupted, or closed with no report). A successful terminal turn whose report is still held, by its own awake children (`agents-plugin-tool/internal/wsagent/children.go:772-805`) or the asynchronous callback and admission hand-off (`agents-plugin-tool/internal/wsagent/spawn.go:257-274,383-387`), keeps the member pending until the report queues. `timeout_sec` and `collection_release` bound the wait. Terminal-plus-report over terminal-only: terminal-only would release without the report and deliver it as a second wakeup, breaking the one-wakeup collection the owner settled in (1852). This reads report publication, not holdsReport, so the holdsReport independence above stands. A report handed off past the collecting parent by exhaustion routing (`agents-plugin-tool/internal/wsagent/spawn.go:403-415`, `agents-plugin-tool/internal/wsagent/quota_hop.go:106-140,307-340`) counts as none coming, so the member is satisfied.
- **Explicit pulls (1934).** The barrier gates automatic delivery and wakeups only: hosted lead-mail injection (`agents-plugin-tool/internal/mcp/lead_mail.go:175-180`), conversation mail and report admission, and wake/polling rechecks. An explicit parent pull bypasses it. This covers `mailbox.recv` through the shared `claimMail` (`agents-plugin-tool/internal/mcp/mailbox_tools.go:249-258`, filtered by caller, not inside the claim) and a conversation parent's wait on a member, which skips or removes the PendingReport (`agents-plugin-tool/internal/wsagent/spawn.go:360-365`, `agents-plugin-tool/internal/wsagent/children.go:1003-1013`). An entry or report consumed this way leaves the held set, counts toward that member's satisfaction, and is not redelivered at release. Bypass over hiding: (1852) coalesces wakeups, and an explicit pull is not a wakeup. Hiding queued entries from `mailbox.recv` would misreport the queue, and blocking a parent's explicit wait until release would turn the parent's own request into a stall.
- RAM-only collection membership disappears on daemon restart, allowing existing durable queues/reports to deliver normally (fail-open). Active collection summaries must be visible after compaction in RestoreBundle/workflow state; the existing restore hook is `agents-plugin-tool/internal/wsagent/compaction.go:2462-2481`. A summary lists the collection id, mode, deadline when set, each member id with its pending/satisfied/terminal state, and the held entry count.
- **Item dispatch, owner (1906)=a.** Select the validator by presence of the `playbook` key, even when its value is empty, null, or invalid. With that key, reuse the `agent.spawn_playbook` parser and launch path from 261130-feat-ws-agent-spawn-inline-playbook, including bare `<stem>`, colon elevation `<stem>:<size>`, optional authority, and the plan-reserving and sublead exclusions (pending 261130-feat-ws-agent-spawn-inline-playbook). Reject `tier`, `system_prompt_path`, `system_prompt`, and `playbook_context` on this branch. Without the key, reuse the existing `agent.spawn` parser and launch behavior, including required `tier`, `authority`, and `prompt` (`agents-plugin-tool/internal/mcp/agent_tools.go:218-240,443-459` and `agents-plugin-tool/internal/wsagent/agent_spawn.go:24-34,52-55` and `agents-plugin-tool/internal/wsagent/agent_tools.go:609-613`). Authentication and response formatting are batch-envelope concerns. The shared parsers expose an item mode that refuses `session_key` and `format` in an item with that item's own error, identically on both branches. Refuse over ignore, consistent with strict argument checking and the no-fall-through rule. Both paths run the same per-child admission as their standalone tools. An invalid item produces its own error without falling through to plain spawn.
- **Compatibility and fallback.** Use batch only when advertised. If unavailable or a stale forwarding target definitively refuses the operation before launch, spawn the items individually without collection. Use `agent.spawn_playbook` for playbook items when available and the companion's explicit render + plain spawn fallback on a pre-feature target. Plain items use plain spawn throughout. A partial result or an ambiguous transport failure cannot trigger whole-batch replay. A definitive refusal is the typed capability miss of (1931) in 261130-feat-ws-agent-spawn-inline-playbook: the tool absent from discovery, the MCP unknown-tool default, or the old daemon's HTTP 404 `unknown agent route` (`agents-plugin-tool/internal/wsagent/agent_delivery.go:882-883`; the old decode tolerates the batch body, `agents-plugin-tool/internal/wsagent/http.go:517-532`), which the new forwarder maps to a stable unsupported-operation error. Any other `daemonRefusal`, status, or transport failure surfaces unchanged without fallback. Typed match over any-404 - an unrelated refusal must never cause individual relaunch.
- **Schema budget.** Keep the `agents[]` item schema a compact object with a short description of key-based dispatch. Share validation with the standalone tools. The budget is `toolSchemaByteCap = 1450` bytes for the serialized tool name, description, and input schema (`agents-plugin-tool/internal/mcp/tool_schema_size_test.go:16-21,57-62,91-108,143-145`). The nested pair's final size depends on the standalone playbook definition (pending 261130-feat-ws-agent-spawn-inline-playbook). Verify `agent.spawn_batch` and `agent.collection_release` are listed where authorized and each fits on ws-lead, wsflow-lead and forwarding-worker.
- **Companion order.** Runner work can proceed in parallel. Land 261130-feat-ws-agent-spawn-inline-playbook first per (1858), and require both this ticket's implementation and the merged 261130-feat-ws-agent-spawn-inline-playbook implementation at the initial public batch landing (1930). 261130-feat-ws-explore-playbook-first-class ships independently via render + plain spawn and is not a landing gate (1930). Its prospective inline syntax at `6e59a6d1e` predates (1881)=a. The ticket is `ready/` on `impl/develop/ticket-explore-playbook` and absent from HEAD. For collection, use read-only playbook items such as `{playbook: "explore", prompt: "<question>", authority: "read-only"}` or `explore:medium` for a broader question. Keep its single-key and final-report contract (pending 261130-feat-ws-explore-playbook-first-class). The office WIP checkpoints `cure-relay-dean` (`fb7db3327`) and `manor-quit-water` (`6c1a2f1e9`) predate (1881)=a and are superseded by implementation against these revised tickets.
- **Compatibility tier: T0 transparent.** Old 0.54.x callers and forwarders keep the plain spawn request and routing (`agents-plugin-tool/internal/mcp/agent_tools.go:84-99,158-181,218-240,443-459`). New callers use tool discovery and the fallback above with pre-feature 0.54.x daemons, which refuse unsupported operations before launch. MCP dispatch can refuse at the profile gate or the unknown-tool default (`agents-plugin-tool/internal/mcp/server_dispatch.go:121-126,506-507`). An authenticated worker-token call with a valid body reaches the unknown-agent-route HTTP 404 (`agents-plugin-tool/internal/wsagent/children.go:380-383`, `agents-plugin-tool/internal/wsagent/agent_delivery.go:864-884`). The forwarder retains the HTTP status and text internally and surfaces errors through `agentFailure` (`agents-plugin-tool/internal/mcp/worker_forward.go:82-96`, `agents-plugin-tool/internal/mcp/agent_tools.go:175-176,243-249`). Collection state is RAM-only, and existing durable queues and reports retain their formats and delivery contracts (source paths above). On restart or downgrade, held entries become ordinarily deliverable, with no migration needed on reopen. The existing major.minor launcher and hello checks still apply (`agents-plugin/bin/ws-mcp-launcher.py:1839-1847`, `agents-plugin-tool/internal/wsdashboard/proxy.go:281-284`).

## Constraints

Applicable AGENTS.md Implementation Conventions (read before implementation):

- `ai-docs/manuals/shipped-surface-boundary.md` for `agents-plugin/`, `agents-plugin-wsflow/`, and `agents-plugin-tool/`: shipped instructions remain downstream-resolvable.
- `ai-docs/manuals/skill-authoring.md` for changed rsrc, skills, and embedded conventions: apply the invariant checklist to changed Invariants/Constraints lines.
- `ai-docs/manuals/wsflow-mirroring.md` for shared playbooks and wsflow: regenerate mirrors and verify product-mode guidance and shims.
- `ai-docs/manuals/ws-mcp.md` for `agents-plugin-tool/internal/mcp/`: preserve dispatch, authorization, schema, and forwarding contracts.
- `ai-docs/manuals/release-compatibility.md` for `agents-plugin-tool/internal/`: verify directional compatibility against the final code.
- `ai-docs/manuals/performance.md` for `agents-plugin-tool/`: interactive state stays in memory; count file operations per action before/after.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin/`, `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/skill-authoring.md (declared for `agents-plugin/rsrc/`, `agents-plugin/skills/`, `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin/rsrc/`, `agents-plugin/skills/`, `agents-plugin/hooks/`, `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

Owner verification rule: run Go tests remotely on `w5090`; do not run local `go test` on the Windows V3 PC. Ticket files themselves are Type 5 Git-tracked files; feature state adds no persisted storage type or disk schema.

Additional performance contract: collection membership, timers, terminal fences, release, and summary access add zero disk files and zero extra file touches; use existing durable mail/report storage unchanged.

## Prior Decisions

- 68e08d40 (2026-11-30, commit): "Owner (1852)=a: terminal-turn collection by default, optional any_mail and fail-open timeout/manual release." — bearing: supports
- 261130-feat-ws-agent-spawn-inline-playbook (2026-11-30, commit c780c6ae): "A separate agent.spawn_playbook preserves the agent.spawn schema and supplies the shared playbook-item parser for batch dispatch." — bearing: supports
- 261117-feat-ws-agent-tools-mailbox-routing (2026-11-17, Decisions): "Report-hold rule kept. A child's final report is an automatic system mail to its parent, held while the child's own children are awake." — bearing: constrains
- bba7dd6b (2026-11-29, commit): "Child completion audit: the runtime report path (wsagent/children.go takeReport/steered/unsteer) sends each report once" — bearing: constrains
- 3cbd752a (2026-11-27, commit): "Lock order r.mu then c.mu; c.wmu before c.mu in sendFrom; maybePark holds wmu." — bearing: constrains
- 3d380a90 (2026-11-20, commit): "Codex children with inner subagents lost their first final report: kick() cleared the held completed turn (hold(nil)) when the inner child report opened the successor turn" — bearing: constrains
- f39622d0 (2026-11-22, commit): "deliver now runs the parent's take step inside a step of the child's loop that waits for it, which keeps the in-one-step handover the parent relies on (holdsReport)." — bearing: constrains
- e82eaeb9 (2026-11-18, commit): "a spawned agent's server forwards each call on its capability token to /agents/by-token/<tool>." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/ (agent_spawn.go, spawn.go, children.go, runner_events.go, runner_conv_input.go, compaction.go), internal/mcp/ (agent_tools.go, lead_mail.go, mailbox_tools.go), internal/wsmailbox/ |
| scope.surface | cross-module | new MCP tools agent.spawn_batch and agent.collection_release spanning wsagent, mcp, and wsmailbox consumption paths |
| scope.new_public_symbol | yes | ws/agent.spawn_batch and ws/agent.collection_release (neither exists: rg for spawn_batch, collection_release, SpawnBatch in agents-plugin-tool/internal returned no matches) |
| scope.new_type_contract | yes | spawn_batch agents[] item and results[] union, collection identity returned for release, collection summary in RestoreBundle |
| scope.test_surface | existing | wsagent/agent_spawn_test.go covers tier, depth, width, and launch admission; mcp/agent_tools_test.go covers local dispatch, authorization, listing, and token forwarding; Phases 1 and 2 require new cases |
| complexity.reuse_points | unconfirmed | plain AgentSpawn, the mailbox claim, and PendingReports hand-off are present; the shared agent.spawn_playbook parser and launch path are pending 261130-feat-ws-agent-spawn-inline-playbook |
| complexity.side_effect_risk | high | filters both durable mailbox and PendingReports consumption paths and must not disturb holdsReport, quota failover, or report ordering |
| risk.correctness | high | concurrent enrollment, terminal generation fences, release races, and duplicate report callbacks in shared Runner state |
| risk.fit | moderate | additive tools with RAM-only state fit the existing Runner and spawn plumbing but add a new consumption filter across three layers |
| risk.test | high | race-sensitive behavior requires remote w5090 verification across enrollment, delivery, and mixed-version fallback scenarios |
| risk.security_or_contract | moderate | parent authorization on collection_release and per-item authority admission; T0 additive, no legacy wire or store schema change |

## Phases

### Phase 1: Runner collector and delivery filtering

Implement RAM collection ownership, launch-time enrollment/sealing, terminal generation fences, and release coordination in wsagent. Filter mail/report consumption before destructive claiming or conversation admission so held entries stay in their existing durable locations. Cover terminal/exhaustion routing, close, interrupted/failed turns, quota retries, report callback races, startup retries, timeout/manual release, and compaction restore summaries. Do not use holdsReport as the collection completion detector.

Verification: remotely on w5090 run focused go test -race for Runner, mailbox, and collection delivery. Exercise fast completion during enrollment; multiple intermediate mails then terminal notices; unrelated inputs while collecting; any_mail per-member satisfaction (first mail, completion notice, or terminal without mail) and normal delivery of post-release member mail; failed/interrupted/closed members; successful quota continuation; later follow-up generations; simultaneous timeout/release/completion; duplicate report callbacks and startup PendingReports retries; a terminal member whose report is still held by its own children (1933); explicit `mailbox.recv` and conversation-parent wait during an active collection (1934); member mail and completion correlation through the side index, with no label parsing, plus the documented second-key limitation (1932); a member report handed off past the parent by exhaustion routing (1933). With a timeout shorter than a deliberately slow enrollment, assert no release before the seal and that expiry fires no earlier than the full `timeout_sec` after the seal (1938). An admission-start timer would fail this check. Assert at most one release wakeup, and zero when nothing is held (1939), no premature delivery via shared wakes/polling or either report path, no losses/duplicate collection release, and fail-open restart with unchanged durable envelopes. Confirm compaction summaries carry the fields listed in Decisions with accurate pending state, and count zero additional file operations. Public MCP exposure waits for Phase 2.

### Result (a1be0c3d3) - 2026-12-01

- The Runner enrolls successful launches before sealing. It tracks terminal
  generations and published output separately from upward report holds. Queue
  slots and ReportIDs correlate output through authenticated sender identity.
  Automatic consumption filters held entries in place. Explicit pulls still
  consume their entries, and a daemon restart makes existing entries eligible
  for ordinary delivery. Compaction shows the active collection, deadline,
  member state, and held count.
- Independent lite review found four Critical and four Important findings.
  `5bd870554` preserves held mail under queue pressure and queued completion
  reports through child close, filters the named-inbox hook, and limits the
  quota routing exception to active collections. It also strengthens the
  wake-count, live enrollment, deferred report, quota, compaction, and
  compatibility fixtures. `2fab65371` exercises manual release before a
  collected exhaustion report routes to a hosted lead and verifies legacy
  parking without an immediate turn or lead report.
- Local Darwin arm64 `-race` coverage passed for the collection and mailbox
  tests. It covers seal-start timeout and early publication, concurrent
  manual release, expiry and completion, any-mail satisfaction and the
  render-key bypass, explicit pulls, deferred reports, quota retry and
  handoff, compaction summaries, and restart. The release test counts wake
  requests before hub coalescing. A populated release requests one parent
  wakeup, and a release with no held entries requests zero.
- File-operation accounting by code path shows zero additional file touches
  for registration, filtering, timers, release, and summary reads. The
  enqueue, claim, and pending-report writes use their existing durable
  paths. Collection state and correlation stay in RAM under T0. No
  system-wide tracing was used.

### Phase 2: Batch/release MCP surfaces and workflow guidance

Depends on Phase 1. At public landing, use the merged `agent.spawn_playbook` validator/parser and the existing `agent.spawn` validator/parser with the key-presence dispatch above. Expose both batch tools through local and worker-forwarded paths with parent authorization. Return ordered per-item results. Enroll successful children, preserve live siblings on errors, and close an empty collection when all launches fail.

Verify on w5090 with focused MCP integration tests under `go test -race`. Exercise local and forwarded mixed batches with plain spawn, default/elevated playbook sizes, invalid playbook values and incompatible fields, item-level `session_key`/`format` refused on both branches, successful and denied siblings, width saturation, invalid worktrees/authority, all failures, empty `agents`, omitted `collect`, fast children, and manual release. Verify legacy single spawns, equal not-found errors for unknown/foreign/released IDs, and both new schemas on ws-lead, wsflow-lead and forwarding-worker under `TestListedToolSchemasFitByteCap`. Exercise pre-feature fallback for both item types and stale forwarding-target refusal. Assert that only the typed capability miss (1931) triggers fallback, and that other refusals and transport failures do not. Update applicable workflow guidance and wsflow mirrors, including the `any_mail`/timeout steer for interactive children, and run mirror and contract tests. Record lead-call and wakeup counts and file operations. An N-child collection takes one spawn call and, when its release has held entries, one parent wakeup (zero when nothing is held, per (1939)), with zero additional file operations.

### Result (a1be0c3d3) - 2026-12-01

- `agent.spawn_batch` dispatches by playbook key presence into the merged
  standalone validators and admission paths. It returns ordered per-item
  results and an optional collection owned by the caller. An N-child batch
  uses one lead spawn call. Local and forwarded `agent.collection_release`
  enforce parent ownership and use the Runner's delivery path.
- Local Darwin arm64 `-race` coverage passed for mixed local and
  worker-forwarded batches, per-item validation and admission, width and
  failure cases, legacy standalone calls, and release. The fallback tests
  exercised standalone playbook spawn and explicit render followed by plain
  spawn on older targets. Only a definitive capability miss permits
  fallback. Tests preserve other refusals and transport errors without a
  replay.
- The listed batch and release definitions are 915 and 350 bytes for ws and
  wsflow leads and 943 and 378 bytes for forwarding workers. All fit the
  1,450-byte cap. Updated hosted guidance steers interactive children to
  any-mail or an explicit timeout. The wsflow package tests passed with
  two skips. Resource mirrors, package contract checks, wording goldens,
  native `go vet ./...`, and `GOOS=windows go vet ./...` passed.
- The execution instruction moved Go verification to local Darwin arm64.
  A focused `-race` comparison with an untouched `48c250291d` archive
  reproduced all six `TestCommonCodeHasNoHarnessNameBranch` diagnostics
  in the usage token matrix and all 24
  `TestTicketDesignReviewExplorationBindings` subtest failures. The same
  three expected phrases were missing eight times each on both trees.
  The broader local Go run also reported CLI inventory and dashboard
  failures. Focused tests on both trees reproduced the four extra
  `memo.*` tools and the two missing `sessionActive` fixture references.
- The full `go test -race -count=1 -timeout 30m ./internal/wsagent/...
  ./internal/wsmailbox/... ./internal/mcp/...` comparison found zero
  branch-only failures and no race reports on either tree. Mailbox
  passed on both. Runner and MCP reproduced the 30 matching baseline
  diagnostics above. The base also failed
  `TestPiRPCProtocolRoundTripAndControls` with `dialogCancel=false`.
  The branch passed that case. Closure proceeds under the lead's
  authorization for verified baseline failures.
