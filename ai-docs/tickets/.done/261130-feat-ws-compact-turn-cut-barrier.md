---
title: "리드·워커 공통 ws/compact ToolBoundary 턴 컷 및 메일 배리어"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 3ebd978cfad2df41
sage-review-completeness-reviewed: 3ebd978cfad2df41
completed: 2026-12-01
---

# Shared ws/compact turn cut and mail barrier for leads and workers

## Background

Hosted leads and spawned workers reach the same daemon runner for
`ws/compact`. External worker registrations attach hosted HTTP MCP through
`wsagent/runner_process.go:321-326,343-350`. The in-process durable worker
uses the same authenticated MCP session contract
(`wsagent/runner_process.go:323-330`). MCP dispatch forwards summary and
bare calls through `mcp/compaction.go:361-377`. `Runner.Compact` delegates
bare calls to `CompactWithSummary` (`wsagent/compaction.go:275-280`),
which resolves self or an authorized descendant, then queues on the target conversation loop
(`wsagent/compaction.go:288-390`). Source references below are relative to
`agents-plugin-tool/internal/` as of `744ad5411`.

A mid-turn request queues in `dest.compactPending`. For self requests,
`compactQueuedGuidance` asks the model to stop calling tools and end its
turn (`wsagent/compaction.go:374-400`). Continued model output or more
tool batches delay the compaction and can make its supplied continuation
summary stale. Incoming mail can still steer because `steersMail()`
checks active compaction and command state without checking the pending
request (`wsagent/runner_conv_input.go:144-173`). On ACP, an outstanding
`session/prompt` delays the mapper's turn end until its response and any
other outstanding prompts have settled (`wsagent/acp_mapper.go:579-588`).

The hard-cap path does not provide the requested below-hard cut.
`steerCompaction` emits no hard-compaction steer below hard, though its
boundary may still issue a worker milestone. At hard, Stage 2 can interrupt
after three qualifying post-steer boundaries or at 120%; certain workers
without a compaction steer escalate at the ceiling alone
(`wsagent/compaction.go:1405-1435,1835-1849`).

## Decisions

- **(1871)=c — atomic mail barrier and operator visibility.** A pending
  request makes `steersMail()` return false on the conversation loop,
  regardless of the request's origin. Mail follows the existing held-mail
  path. Compaction and its requested continuation take precedence over
  ordinary input at the idle boundary. Expose when the request is waiting
  or cutting and when compaction actually runs, using the existing
  session and diagnostic surfaces.
- **(1905)=a — one common self-compaction turn cut.** For both leads and
  workers, a self-queued mid-turn `ws/compact` requests interruption at
  the first eligible live `ToolBoundary`, once the entire current tool
  batch completes and without waiting for the context hard threshold.
  Use request ownership (`dest == own`, for example `selfQueued` on
  the loop-local request) and the session's `ItemInterrupt` capability.
  A descendant request waits for the target's current turn to end and
  retains the existing response for that case. The mail barrier also
  applies to the descendant.
- **Rejected — synchronous interruption in `CompactWithSummary`.** It
  can race delivery of the MCP response and terminate siblings in the
  same parallel batch, including `whiteboard.update`, `git.commit`, and
  `mailbox.send`. The batch tracker emits `ToolBoundary` only on the
  last tracked call's completion. Mapper turn-end cleanup can finish an
  open batch as cut short (`wsagent/stream.go:635-675`,
  `wsagent/claude_events.go:309-322`, `wsagent/codex_mapper.go:616-637`,
  `wsagent/acp_mapper_turn.go:81-87,109-116`,
  `wsagent/werk_mapper.go:101-122`). Leaving the cut to advisory prose or
  hard-cap enforcement preserves the delay this ticket addresses.
- **T0 transparent.** Both old and new callers send the same `compact`
  arguments and can read the same status/result shape. The new daemon
  changes the timing of a hosted request using in-memory state. Old and
  new daemon versions exchange the same hello and read and write the same
  persisted data. Reopening on the new version uses existing recovery;
  a recovered request has no new in-memory self-cut provenance to replay.
- **(1907) Worker visibility uses existing surfaces.** For workers,
  `State.Compacting` shows queued or running work. The existing
  `KindCompact` start/end/failure live events from the runner
  (`wsagent/compaction.go:1173-1174,1601-1602`) mark actual execution.
  The daemon diagnostic stream identifies the issued cut. No worker
  live phase is added. `PhaseCompacting` stays lead-only
  (`wslive/snapshot.go:101-103`). Rejected: a new worker-facing
  waiting/cutting/running state. (1871)=c names existing session and
  diagnostic surfaces, and Constraints keep live-event definitions
  outside the new mechanism.
- **(1908) Delivery order is preserved within each input kind.** Held
  mail keeps its `Record.Mail` order, and held child completions keep
  their `Record.Reports` order. Each kind is admitted through its existing
  continuation or next-turn path (`wsagent/compaction.go:1291-1293`).
  Rejected: one arrival order across both kinds. The two kinds are stored
  separately (`wsagent/record.go:168,232`). A cross-kind order would need
  new persisted sequencing, which Constraints and T0 transparency exclude.
- **(1909)=a — pending compaction outranks every mid-turn inbox steer.**
  While `compactPending` is set, `c.steer()` holds every inbox entry
  kind: user-marked steers, system notices and cron prompts. The interrupt,
  the clear and the context re-injection come first. Held entries are
  delivered through the existing continuation or next-turn path after
  compaction. The accepted trade-off: for a descendant request, which
  waits for the target's natural turn end, an operator steer to that
  target also waits until that turn ends and compaction finishes.
  Rejected: holding only notices and cron prompts while user steers go
  through, and leaving `c.steer()` unchanged. Either way a steer enters
  the turn about to be cut and can be missing from a summary-based
  rotation.
- **(1910) A self cut is not terminal for batch collection.** A
  collection releases only on the collected worker's one final
  settlement. That follows the "one final settlement, no false abort"
  rule in Phase 1 step 3. Rejected: letting the cut's interrupt or the
  continuation turn count as terminal. That would release the
  collection before the real result arrives.
- **(1911) The agy fallback stays disarmed through a cut.** The
  silence-watchdog fallback rearm also checks the self-cut attribution.
  Rejected: relying on `interruptAsked` alone, because the cut uses its
  own attribution.
- **(1912) A `resume: false` self cut settles with the cut turn's
  reply.** It is delivered as `TurnDone`. Rejected: a synthetic
  "compaction ended" note. It would add caller-visible wording and hide
  the pre-cut work. If the reply is empty, the existing empty-reply
  settlement applies.

### Compatibility evidence

| Surface | Existing writer and reader to preserve |
| --- | --- |
| MCP call | `mcp/compaction.go:168-176` declares the arguments, including the existing `resume` default of true for self and false for descendants (`wsagent/compaction.go:317-329`). `mcp/server_dispatch.go:472` dispatches the tool and `mcp/compaction.go:361-377` chooses the runner path. Preserve argument validation, summary/agenda support and result fields. |
| Daemon hello | `wsdashboard/proxy.go:59-85` defines the received hello and `:259-284` validates it, including the existing same-minor check. Neither the launcher hello nor the daemon acceptance or response needs a field or version change. |
| Shared store | The private `compactRequest` (`wsagent/compaction.go:186-201`) is distinct from the serialized `Record.PendingCompaction` (`wsagent/record.go:103`, `wsagent/compaction.go:63-72`). Existing worker writes use `persistWorkerPendingCompaction` (`compaction.go:165-183`), and reopening uses `restorePendingCompaction` (`:97`). Keep the serialized fields and stage values, existing record read/write paths (`record.go:444-485`), and live ring/audit schemas. Both daemon versions can read each other's records. Compaction-recovery tests already cover unknown fields and stale handoff on downgrade/reopen (`wsagent/ws_managed_compaction_test.go:1084,1552`). |
| Tracker | The tracker writes through `wstracker/tracker.go:110-115`, consumes existing ledger `Event.Type` and `Payload` (`wsledger/types.go:92-105`), and folds events through `wstracker/replay.go:131-157`. The barrier and cut add no tracker dispatch or event type, so existing history replays the same in either direction. |

## Constraints

- Follow [Release Compatibility](../../manuals/release-compatibility.md)
  for the T0 proof and retain existing downgrade/reopen behavior.
- Follow [Performance](../../manuals/performance.md) for loop-owned,
  memory-first state. The mail decision and boundary check add zero file
  operations. Reuse normal mail holds and existing compaction/recovery
  writes. Count added file operations per queue, boundary and settlement
  in verification. Keep new transient provenance out of shared records.
- Follow [Shipped Surface Boundary](../../manuals/shipped-surface-boundary.md)
  for caller guidance and diagnostics. Use generic wording that works
  in any downstream project.
- Follow [ws MCP Operations Runbook](../../manuals/ws-mcp.md) for hosted
  worker delivery and Level 1 Go/MCP verification. Keep the behavior
  behind the existing daemon entry point including the HTTP worker path.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Use the common runner and capability seam for the five registered
  adapters: Claude, Codex, agy, Werk and Pi-RPC
  (`wsagent/registration.go:203-208`). Keep zero new harness-name branches
  or allowlist exceptions.
  `TestCommonCodeHasNoHarnessNameBranch` documents and enforces the
  boundary (`wsagent/harness_name_scan_test.go:18-50,562`). Use the
  existing capability lookup under its synchronization convention.
- Keep native and ws-managed compaction strategies, summary/agenda
  handling, automatic hard-cap policy, ownership checks and durable
  recovery format in place. The descendant prohibition applies to the
  newly approved self-cut mechanism. Existing independent hard-cap
  enforcement still applies to the target's own context.
- Keep the diff focused. Baseline sizes below were measured with
  `wc -c`. Put the new turn-cut eligibility, interrupt and abort
  attribution logic in a focused helper file under `internal/wsagent/`
  with small hooks at request creation and event intake/settlement. Put
  end-to-end cases in a focused companion test file. Keep changes in
  the oversized orchestration files to wiring, and keep persisted
  record and live-event definitions outside the new mechanism.

| Baseline at or above 40,960 B | Bytes |
| --- | ---: |
| `wsagent/compaction.go` | 91,235 |
| `wsagent/runner_events.go` | 56,786 |
| `wsagent/ws_managed_compaction_test.go` | 59,591 |
| `wsagent/record.go` | 41,019 |
| `wslive/state.go` | 60,836 |

Other inspected file sizes in bytes under `wsagent/` are
`runner_conv_input.go` 35,418, `spawn.go` 19,413, `agy_watchdog.go`
28,715, `stream.go` 25,763, `harness_name_scan_test.go` 39,639,
`compaction_queued_hardcap_test.go` 9,568, `acp_mapper.go` 20,404,
`children.go` 36,810, `runner_conv.go` 35,704, `runner.go` 28,774,
`runner_state.go` 12,641, `runner_conv_state.go` 19,559,
`runner_process.go` 15,006, `runner_recovery.go` 10,228,
`durable_turn.go` 6,213, `durable_settle.go` 1,963,
`catalog.go` 26,739, `backend.go` 30,959, `werk_loop.go` 16,397,
`claude_events.go` 11,632, `codex_mapper.go` 31,884,
`acp_mapper_turn.go` 11,327, `werk_mapper.go` 7,571 and
`pirpc_mapper.go` 22,434. The inspected `wslive/ring.go` and
`wslive/snapshot.go` are 9,413 and 25,378 B, and
`mcp/compaction.go` is 15,826 B.

## Prior Decisions

- 00c3abd9a (2026-11-30, commit): "settled prompts return errCompactionSteerTurnSettled" — bearing: constrains
- 9a1334e27 (2026-11-30, commit): "Voluntary ws/compact(summary) still rotates directly." — bearing: constrains
- 261130-feat-ws-agent-spawn-batch-collect (2026-11-30, Decisions): "Default mode turn_done holds each collected child's intermediate mailbox.send messages AND automatic completion notice until its target turn generation is terminal" — bearing: constrains
- b5b1c2b83 (2026-11-28, commit): "Rejected: upgrading the queued request to resume=true when Stage 2 interrupts." — bearing: supports
- 8dae16abc (2026-11-24, commit): "On a commit failure preserve the prior turn or hold and leave waits and callbacks untouched." — bearing: constrains
- 261121-bug-compaction-advisory-followups (2026-11-22, Phase 1 Result): "Hard guidance delivery and idle compaction are separate." — bearing: supports
- 261117-feat-ws-hosted-compaction-lifecycle (2026-11-19, commit): "Harness command, lifecycle and prompt-persistence facts stay on descriptors; common code does not branch on harness names." — bearing: constrains
- dab9f6c35 (2026-11-08, commit): "Interrupt sends abort without waiting, because pi answers abort only after the run settles." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `wsagent/compaction.go`, `runner_conv_input.go`, `children.go`, `runner_events.go`, and a new helper and test file |
| scope.surface | cross-module | The common runner changes MCP caller timing, worker result settlement, and operator-visible compaction state |
| scope.new_public_symbol | no | The plan uses the existing MCP tool, private request state, and the current capability interface |
| scope.new_type_contract | no | The plan prescribes private provenance and retains the wire and persisted schemas |
| scope.test_surface | new-files | Phase 1 calls for a companion test file and reuses the queued hard-cap and managed compaction tests |
| complexity.reuse_points | confirmed | `steersMail`, `takeSteerLive`, `batchTracker.endCall`, `settleTurn`, `holdDurable`, `compactDurableContinue`, and `compactIdle` |
| complexity.side_effect_risk | high | Interrupts can cancel live tools or contend with the watchdog, manual stop, or hard-cap interruption |
| risk.correctness | high | Stale boundaries or incorrect abort attribution can cancel the wrong turn, replay durable input, or settle a worker early |
| risk.fit | high | The common path spans five adapters and both external and durable settlement, with distinct terminal events |
| risk.test | high | Verification needs real mapper ordering, parallel batches, stale events, interrupt failure, and report timing across continuation |
| risk.security_or_contract | high | Self versus descendant ownership determines interruption authority, and callers and parents rely on explicit `resume` and one final settlement |

## Phases

### Phase 1: Enforce the compaction barrier and cut self-queued turns after the tool batch

1. **Queue and hold.** Set the request's self provenance in the same
   target-loop operation that installs `compactPending`. Preserve the
   original queued request and its `resume` setting when another request
   gets the existing “already pending” result
   (`wsagent/compaction.go:326-329,347-350,366-387`). Apply the pending
   guard to `steersMail()`. It routes refused steers to the existing
   ordered `Record.Mail` hold (`wsagent/runner_conv_input.go:53-71`).
   Apply the same guard to the inbox steer path `c.steer()`
   (`wsagent/runner_conv_input.go:274-322`) for every entry kind:
   user-marked steers, system notices and cron prompts, on the lead,
   worker (`steerWorker`) and durable (`steerDurableInbox`) branches.
   Held entries stay in the inbox and go through the existing
   continuation or next-turn path after compaction (decision (1909)).
   Verify the direct child completion route as well. It calls
   `parent.takeReport` separately from mailbox drain, and the worker
   branch of `takeSteerLive` can steer it through either the durable
   or acknowledged-report path. Hold child completions behind the same
   barrier via the existing `Record.Reports` fallback
   (`wsagent/children.go:478-503,612-672`). Preserve normal delivery
   and requeue of already steered messages.
2. **Cut at the boundary.** Use the live `ToolBoundary` handler
   (`wsagent/runner_events.go:103-106`) after the last tool in the
   batch (`wsagent/stream.go:635-660`). Require an active turn, a live
   process, a pending self request and `caps.Allows(ItemInterrupt)`
   (`wsagent/catalog.go:259-271`). Treat absent capability as
   ineligible for the new cut. Ensure replay, wrap/recovery, already
   ending turns, active compaction and stale or duplicate boundaries
   cannot issue the interrupt. Latch the attempt per turn and retain
   attribution to the exact request. Coordinate with the existing
   operator, watchdog and hard-cap interruption paths so the same
   boundary has one interruption owner and later boundaries send no
   redundant steer or interrupt while a cut is in flight. Disarm
   model wait before `proc.Interrupt()`, as in
   `wsagent/compaction.go:1458-1463`. If interrupt fails, keep the
   queued request for the ordinary idle path and clear successful-cut
   attribution. For an unsupported capability or a natural turn end
   before any live boundary, let the existing idle path run.
   Verify receipt of the tool results before cancellation on each
   mapped stream and the absence of trailing work in the deterministic
   boundary fixture. The observed boundary is an adapter event. Check
   real adapter ordering where a harness can start its next step
   while the daemon is processing that event. Before interrupting,
   re-check on the conversation loop that the batch tracker still has
   no open call and that no tool start or model output for a later step
   has been taken since that boundary. A boundary overtaken by a later
   batch is stale. It issues no interrupt and leaves the request armed
   for the next all-done boundary of that later batch, or for the
   natural turn end.
3. **Complete the logical turn.** Event intake sets
   `c.summaryReason = ev.TurnReason` then calls
   `endTurn(ev.TurnError, quiet)`. The existing `interruptAsked` is
   cleared before that call and is used for lever holds, so a dedicated
   attribution or equivalent must survive until settlement
   (`wsagent/runner_events.go:154-200`). Attribute only the expected
   stop for an issued self cut. The current Claude mapper returns an
   empty error for a terminal state prefixed `aborted` without setting
   `TurnReason` (`wsagent/claude_events.go:287,292-306`). Exercise that
   mapping as well as explicit `TurnAborted` and distinguish a genuine
   natural result that wins the cancellation race. If a mapper needs
   to convey abort attribution, use the common internal event contract.
   Preserve real tool, transport, model, quota and compaction failures
   and existing user-stop behavior.
   The hard-cap continuation flag currently special-cases only its own
   abort (`runner_events.go:472-510`). The accepted request must
   reach `endTurn -> kick -> compactIdle` with its own `req.resume`
   intact (`runner_events.go:575-593`,
   `runner_conv_input.go:385-405`, `compaction.go:1100-1101,1262-1317`).
   Account for the lever gate in `canKick()`
   (`runner_conv_input.go:334-352`).

   In a parented worker, `endTurn` attempts `settleTurn` before
   `kick`. It picks `TurnFailed` from nonempty `turnErr`, while
   an empty-error abort can be treated as `TurnDone`
   (`runner_events.go:535-565`). `settleTurn` holds only a done
   result. `compactHoldsReport()` already includes a resumable queued
   request, but the hold can close `TurnOpen` and clear the reply.
   An immediate publish can close the turn and notify the parent.
   Follow the existing held/recovery lifecycle through final settlement
   (`spawn.go:251-285,298-308,322-359`, `children.go:772-790`,
   `compaction.go:2146-2148`). A requested resume keeps the logical
   work outstanding through compaction and the continued turn. Parent
   and waiters receive one final result, with coverage of the original
   work and no false abort, premature completion or report from the
   internal compaction command. With `resume: false`, complete
   compaction and settle once without a continuation prompt. The settled
   result is the cut turn's own reply, delivered as `TurnDone` on the
   existing `resume: false` settlement timing (decision (1912)). A genuine
   failure must follow the existing diagnostics and settlement path and
   must leave the worker able to settle or recover.

   Verify both external and durable settlement. In the durable path
   `kick()` chooses `resumeDurableTurn` before `compactIdle` if a
   `Record.DurableTurn` remains. The existing `holdDurable` records
   the held result and clears that input, and
   `compactDurableContinue` admits the post-compact continuation.
   Preserve those transaction and retry properties so a deferred
   report cannot accidentally replay the pre-compaction prompt
   (`runner_conv_input.go:392-405`, `durable_settle.go:8-24`,
   `durable_turn.go:101-142`).

   For agy, `disarmModelWait()` clears the armed flag, timers, and
   cancel/retry state. `interceptModelWaitTurnEnd` runs before
   `endTurn` and skips the disarmed turn. `TurnAborted` alone is
   insufficient if the watchdog is already cancelling. Check that
   the cut cannot start or rearm a watchdog retry and that a subsequent
   normal turn can still arm its watchdog
   (`agy_watchdog.go:268-275,328-345,526-551`,
   `runner_events.go:159-169`). If `261130-feat-ws-agy-worker-silence-watchdog`
   has landed, the fallback timer rearms when pending tools clear and
   is gated on `!c.interruptAsked`. Gate that rearm on the in-flight
   self-cut attribution too, so a boundary that clears pending tools
   and issues the cut leaves no armed fallback (decision (1911)).

   If `261130-feat-ws-agent-spawn-batch-collect` has landed, its
   collection tracker treats an interrupted member or a new turn
   generation as terminal. Neither the self-cut abort nor the
   post-compaction continuation turn of a collected worker may release
   its collection. The collection sees the worker's one final
   settlement only, and that settlement is not delivered again as
   follow-up mail after release (decision (1910)).
4. **Show the transition.** Keep the existing `queued` response and
   describe the wait for the tool batch for eligible self requests.
   The operator can see queued or running work from `State.Compacting`
   and the current turn. The live compact phase shows execution for
   the main conversation after the real start (`wslive/snapshot.go:101-103`).
   For workers, the existing `KindCompact` start/end/failure events mark
   execution (decision (1907)). Add no worker live phase.
   For diagnosis, identify the issued cut once using the existing daemon
   diagnostic stream and keep the turn-end record truthful. The current
   boolean covers queued and running, so use it with the live phase
   where available, and retain the existing
   start/end/failure events for actual compaction
   (`compaction.go:2342-2355`, `runner_state.go:67-75`,
   `runner_conv_state.go:94-108`, `wsdashboard/pageview_hud.go:70-75,283`,
   `wslive/state.go:410-428,529-555,1078-1093`,
   `wslive/snapshot.go:101-103`). The turn ring already carries
   `Reason` and the compact ring row represents a real terminal
   compaction. Keep queue and cut notices out of `KindCompaction`
   audit records because `wsaudit/cut.go:27-45` uses those records
   to determine model-seen context. Verify a later genuine failure
   remains visible and a queued request alone does not increment the
   completed count.

#### Verification

- For each of the five registered adapters, exercise the real
  `ToolBoundary` mapping for a parallel tool batch. Pi-RPC also sends
  tool completion through the batch tracker (`wsagent/pirpc_mapper.go:541-559`).
  Include a hosted lead and a spawned worker using the caller entry point. Below hard,
  assert that the compact call and its siblings return successfully,
  a partial batch produces no interrupt, and the first live all-done
  boundary produces one interrupt and one idle compaction. Exercise
  duplicate and stale boundaries, a naturally ended turn, an
  unavailable interrupt capability, interrupt failure and a genuine
  turn failure. Include an all-done boundary handled after the adapter
  has started the next tool batch. Assert that this boundary sends no
  interrupt, every call in the later batch completes, and the cut fires
  once at that batch's own all-done boundary. Keep idle requests working
  without a turn cut.
- Queue mail, child completions and inbox steers (a user-marked steer,
  a system notice and a cron prompt) before and after the request is
  accepted. Assert the barrier holds subsequent arrivals for lead and
  worker, including a descendant compact requested by its parent,
  preserves delivery order within each input kind (decision (1908)) and admits held input through the existing
  continuation or next-turn path after compaction. Assert the
  descendant request sends no cut, and the target compacts once on
  natural turn end. Retain independent hard-cap behavior on its own
  evidence above hard.
- Cover default and explicit `resume` for self and descendant,
  including native completion, ws-managed rotation and the durable
  path. Observe the parent and waiter before compaction, after real
  compaction, and after the continuation settles. Check one final
  settlement, preserved held input, correct failure reporting, and
  no spurious agy watchdog continuation. Check an in-flight manual
  cancel or watchdog cancel cannot be claimed by the new cut. For an
  explicit `resume: false` self cut, assert the parent receives the cut
  turn's reply as `TurnDone`, not `TurnFailed`. Where the batch-collect
  or agy-silence-watchdog tickets have landed, assert that a cut
  collected worker releases its collection once on final settlement,
  and that no agy fallback timer remains armed after the cut.
- Reuse `TestQueuedCompactSteerCapableWorkerSteersThenInterruptsThenCompactsOnce`,
  `TestQueuedCompactNoSteerWorkerInterruptsAtCeilingAndCompacts`,
  `TestQueuedCompactPromptTurnEndNeitherSteersNorInterrupts` and
  `TestQueuedCompactRestoredAfterRestartStillEnforcesHardCap`
  (`wsagent/compaction_queued_hardcap_test.go:39,114,161,198`) for
  existing hard-cap coverage. Where a fixture relies on self-queue
  continuing naturally, make the independent hard-cap fixture exercise
  a request ineligible for the new cut. Preserve the intent of
  `TestWSManagedLeadRotationAuditOrderAndChildDedup`,
  `TestWSManagedRotationFailurePreservesSessionIdentity` and
  `TestDashboardCompactFailureDeliversQueuedPrompt`
  (`wsagent/ws_managed_compaction_test.go:287,412,792`).
- Run targeted runner, mapper, MCP and live-state tests, the
  harness-name scan, and Level 1 verification from the MCP runbook.
  Check the diff for unchanged wire and persisted schemas, and
  record the file-operation count and new helper/test file sizes.

### Result (9b1f6c273) - 2026-12-01

- A queued request holds mail, child reports and all inbox steer kinds. A
  live self request can cut once when its tool batch finishes. External
  adapters recheck the observed batch before sending their interrupt.
  Werk decides at its producer boundary after every tool in the response,
  including serialized siblings, and before the next model request.
  Descendant requests retain natural turn-end handling and the independent
  hard-cap policy.
- Expected aborts preserve the native turn reason and the request's resume
  setting. External rotation, native compaction and durable continuation
  preserve one logical settlement. A durable cut records its queued handoff
  in the existing held-result transaction and saves the completed handoff
  before successor admission. A failed admission holds the result for retry
  or reopen without replaying the old prompt.
- The lite review findings were addressed in `5004102df`. `aa3b9faaa`
  adds reopened held-input coverage and synchronizes the session config
  read exposed by the race test.
- T0. The compact tool arguments and result shape, MCP hello, tracker and
  live event schemas, and persisted field and stage definitions are
  unchanged. External reopen uses the existing worker restore path.
  Reopening a durable cut uses the existing private record and the
  queued/completed PendingCompaction stages. Cut ownership and boundary
  stamps exist only in memory.
- Added file operations by path inspection. Queue and boundary add zero.
  Holding a cut reuses the durable result commit and successor admission
  reuses the durable input commit. The completed durable checkpoint adds
  one existing-store record commit, including its normal legacy projection
  when configured. The boundary emits one diagnostic on an attempted cut.
  The helper is 6,021 B and its test is 22,216 B. Oversized compaction and
  runner event source files shrank by 333 B and 196 B respectively.
- Local macOS ARM64 verification passed for scoped Level 1 lite coverage,
  isolated stdio MCP smoke, targeted runner/mapper/MCP/live-state tests
  including race coverage, native and Windows-targeted `go vet ./...`,
  and `git diff --check`. All touched text is LF-only and the diff adds
  zero CSS `:has(` selectors.
- The untouched `f5a90979d6` baseline reproduces both the harness-name scan
  failure in `plan_usage_token_matrix.go` and the intermittent child
  restore-order failure from the broader race run. The unfiltered Level 1
  lite job was stopped after 16 minutes with its MCP package still running.
  The scoped Level 1 lite command completed successfully on the final
  implementation.
