---
title: "whiteboard.execute 오류 복구용 실행기 교체 옵션(replace_executor) 추가"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1c64296e83aa8482
sage-review-completeness-reviewed: 1c64296e83aa8482
completed: 2026-12-23
---

# Add the replace_executor option for whiteboard.execute error recovery

## Background

ws/whiteboard.execute currently supports persistent board-sidecar turns, prompt-digest replacement, request reservation, CAS binding, retirement, and committed-ID-only interruption results, but its existing executor replacement guard rejects a busy executor. A stuck, poisoned, or otherwise unrecoverable whiteboard executor therefore cannot be replaced through the public recovery path without risking either a wedged board or an unsafe second writer.

This ticket adds an explicit, optional replace_executor?: boolean request parameter for that recovery case. The default remains false, so ordinary execution and existing callers retain their current behavior.

## Decisions

- **(6818) [confirmed 2026-12-23]** Target develop for implementation and launch it immediately in parallel when this ticket reaches ready; do not wait behind P0 work.
- **(6811) [confirmed 2026-12-23]** Add optional replace_executor?: boolean to ws/whiteboard.execute, defaulting to false, and permit it only for error recovery of a stuck, poisoned, or unrecoverable whiteboard executor. When replace_executor: true sees a busy executor, interrupt and drain the busy predecessor first; preserve the single-writer invariant so two executors can never mutate the board concurrently; then fresh-spawn, CAS-bind, and retire the predecessor before executing the new request on the fresh executor. Target compatibility tier: **T0 (transparent)**.
- **(6819) [confirmed 2026-12-23]** This is a standalone, single-phase T0 transparent feature. Legacy calls are unchanged. An old server refuses the undeclared argument in the argument precheck, before the handler runs and without side effects, so shipped leads pass replace_executor: true only when the whiteboard.execute schema exposes it and otherwise omit the field entirely, with schema-gated playbook wording matching the pre_review/review_gate_override precedent. Append the next compatibility scenario row in ai-docs/manuals/release-compatibility.md at merge time.
- **(6820) [confirmed 2026-12-23]** For replace_executor: true on an active/busy executor, interrupt the active owned turn and the underlying runner, then wait boundedly for active execution and the writer lock to release while retaining already committed IDs on the interrupted turn's settlement. Only then take the replacement guard, fresh-spawn, CAS-bind, and retire the predecessor, in that order; the held guard keeps the drained predecessor from writing. If the predecessor does not drain within the bound or the request context cancels, fail closed with a clear structured retryable error and never spawn a second concurrent writer. With no executor, fresh-spawn normally as a no-op replacement; with an idle executor, replace cleanly through the existing guard, CAS and retire path.
- **(6831) [confirmed 2026-12-23]** Drain at the request reservation (reserveExecution) as well as the sidecar guard. The new request waits for the predecessor request's release and takes over the reservation atomically, so a third request cannot enter between.
- **(6832) [confirmed 2026-12-23]** Interrupt the predecessor through a cancellation path that preserves result delivery, not OwnedTurn.Cancel, so its async completion mail or synchronous waiter still receives the committed IDs.
- **(6833) [confirmed 2026-12-23]** Use one 15-second overall drain budget covering loop admission, settlement and reservation release. If the interrupt has not settled at 10 seconds, stop the predecessor process. If that does not drain it within the budget either, fail closed.
- **(6834) [confirmed 2026-12-23]** A drain failure returns the existing boardExecuteResult with status failed, an error text and an additive optional retryable: true, rendered as an extra line in text format. Results without it stay byte-identical.
- **(6835) [confirmed 2026-12-23]** When a private pre-router execution or a sidecar mode change holds the same board key, wait within the same budget instead of interrupting it. Expiry returns the (6834) error.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- The public option is recovery-only. false and omission must follow the existing execute path; the implementation must not silently turn normal prompt replacement into executor replacement.
- Busy replacement is fail-closed. If the board key does not drain within the (6833) budget, or the request context is cancelled, return the (6834) retryable error and do not spawn or expose a second writer. The new request's intents must not have been dispatched when that error is returned.
- The drain wait must not hold the WhiteboardStores mutex or block the predecessor's conversation loop, because settlement and reservation release need both.
- The takeover must keep admission closed for the whole handoff. Use a pending-replacement reservation or an equivalent marker that public execution, private routing and mode changes all check, and keep the reply-ID activity count correct throughout (agents-plugin-tool/internal/mcp/whiteboard_execute.go, reserveExecution and releaseExecution).
- Reservation release can precede clearing the predecessor's owned turn on its loop, so a busy guard result right after release is not final: retry within the remaining budget, or use a loop-side drain state that still permits settlement. Recheck the predecessor's identity before a delayed interrupt or process stop so it never hits another turn.
- The interrupted predecessor's settlement must retain already committed update IDs, reach its original caller, and must not corrupt board-sidecar state. Reuse the existing interruption/result and retirement seams rather than inventing a parallel board journal.
- The T0 claim rests on the actual MCP argument precheck and call path: legacy calls remain normal, and an old server refuses the undeclared argument before any write. Shipped guidance passes the argument only when the connected schema advertises it, matching the existing schema-gated treatment of optional workflow controls. No removal or rename of an existing argument is in scope.
- tools_generated.go is generated output. Update agents-plugin-tool/internal/mcp/toolsot/08_board_tracker.d.ts#L150-L162 and regenerate with go generate ./internal/mcp from agents-plugin-tool/, using the directive in agents-plugin-tool/internal/mcp/server_schemas.go:6 (go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go). Never hand-edit generated output alone; retain its header contract at agents-plugin-tool/internal/mcp/tools_generated.go:1.
- Any shipped playbook/resource wording remains downstream-neutral. Edit canonical resources under agents-plugin-wsflow/rsrc/, update the applicable manifest/resource assets through the existing package-generation flow, and run the wsflow mirroring and manifest checks. Do not name this ticket or this repository in shipped text.
- New or modified Go tests must follow ai-docs/manuals/testing.md: use wstestutil.Wait, WaitSignal, WaitContext, or WaitDeadline for positive completion, cancellation, ordering, and lock-release waits; use a fake clock or ShortTimeoutContext/ShortTimeoutTimer (at most 2 seconds) only for intentional timeout-error paths; use a causal barrier or an adjacent // testwait:allow-negative <reason> for negative/quiescence checks; and add zero raw time.Sleep, time.After, raw timers/tickers, deadline polling loops, arbitrary context deadlines, or positive-budget WaitFor/Deadline calls.
- Required procedure references are ai-docs/manuals/ws-mcp.md, ai-docs/manuals/release-compatibility.md, ai-docs/manuals/testing.md, ai-docs/manuals/shipped-surface-boundary.md, and ai-docs/manuals/wsflow-mirroring.md. The compatibility scenario sheet receives the next sequential row at merge time; this ticket must not hardcode a colliding row number.

## Prior Art

- agents-plugin-tool/internal/mcp/whiteboard_execute.go owns argument parsing, request reservation, NewPersistentTurn, ConfigureBoardSidecar, prompt-digest replacement versus ContinueBoardSidecar, CAS binding, retirement, and active-reply tracking.
- agents-plugin-tool/internal/mcp/whiteboard_execute_result.go already reports interrupted turns while retaining only committed IDs.
- agents-plugin-tool/internal/wsagent/board_sidecar_replacement.go contains busy predicates, the replacement TryLock, and the replacement guard CAS; its current busy behavior is the seam this ticket extends (agents-plugin-tool/internal/wsagent/board_sidecar_replacement.go#L88-L160).
- agents-plugin-tool/internal/wsagent/board_sidecar_route.go#L290-L294 owns RetireBoardSidecar; it cleans up only a superseded child after the durable binding transfers by CAS.
- agents-plugin-tool/internal/wsagent/owned_turn.go:128-140 implements OwnedTurn.Cancel, which marks the turn ownedCancelled before invoking the stored cancellation function; settlement then drops the async mail and never completes a synchronous waiter. The replacement path needs the interruption without that state change. OwnedTurn.ConfigureBoardSidecar at :88-96 is the existing board-turn ownership seam.
- agents-plugin-tool/internal/mcp/whiteboard_execute.go reserveExecution refuses while another request, a private pre-router execution (agents-plugin-tool/internal/mcp/whiteboard_router.go, ReserveBoardRoute) or a sidecar mode change (ReserveWhiteboardSidecarChange) holds the board key. This check runs before the sidecar guard.
- agents-plugin-tool/internal/wsagent/board_sidecar.go cancelPersistent stops the predecessor process only when the backend interrupt returns an error; an accepted interrupt that never settles has no escalation there.
- agents-plugin-tool/internal/wsagent/acp_process.go:338-340 implements the underlying runner interrupt by sending ACP session/cancel.
- agents-plugin-tool/internal/mcp/agent_tools.go:154-166 routes the public agent.interrupt call to AgentRunner.AgentInterrupt; the whiteboard implementation must use the corresponding runner/turn cancellation seam rather than directly mutating board state.
- Current argument precheck rejects undeclared fields before the handler (agents-plugin-tool/internal/mcp/tool_arguments.go#L157-L187; agents-plugin-tool/internal/mcp/server_dispatch.go#L141). The existing whiteboard.execute schema has no replace_executor field (agents-plugin-tool/internal/mcp/toolsot/08_board_tracker.d.ts#L150-L162); schema gating must omit the field entirely on such servers, including an explicit false.
- Existing focused coverage is in whiteboard_execute_delivery_test.go, whiteboard_execute_test.go, whiteboard_execute_recovery_test.go, and board_sidecar_replacement_test.go.

## Prior Decisions

- 261222-bug-ack-check-suppress-during-whiteboard-execute (2026-12-22, commit): "Reservations are keyed by opaque session key; the secondary reply-ID count is maintained under the same store mutex in shared public/router admission and release, bounded by live reservations." — bearing: constrains
- b03061aa7e (2026-12-22, commit): "mirror rule is sync under c.mu at write time" — bearing: constrains
- 261220-feat-sidecar-prompt-digest-auto-respawn (2026-12-20, commit): "boardReplaceWriterBusyLocked shared boardModeBusy via the extracted boardModeBusyLocked (mu held)" — bearing: constrains
- 34eae0056e (2026-12-20, commit): "Empty base or match -> unchanged ContinueBoardSidecar." — bearing: supports
- 9fb20434db (2026-12-20, commit): "Preserved the 12-bullet structure, exact 342-byte raw <ws:wref> citation line, and zero XML/wb:/whiteboard.update/whiteboard.query/<ws:view> leak invariants in whiteboard-execute.md." — bearing: constrains
- 261216-feat-user-message-ephemeral-pre-router (2026-12-16, Decisions): "Keep the public `whiteboard.execute` result contract intact." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/toolsot/08_board_tracker.d.ts, agents-plugin-tool/internal/mcp/whiteboard_execute.go, agents-plugin-tool/internal/wsagent/board_sidecar_replacement.go, tests and agents-plugin-wsflow/rsrc/ guidance. |
| scope.surface | cross-module | A new MCP argument crosses schema generation, dispatch/argument parsing, persistent-turn lifecycle, runner cancellation, sidecar CAS/retirement, shipped playbook guidance, and compatibility documentation. |
| scope.new_public_symbol | yes | whiteboard.execute gains the public optional replace_executor argument; existing calls and symbols remain. |
| scope.new_type_contract | yes | The boolean argument, schema-gated shipped usage, structured retryable drain failure, committed-ID interruption settlement, and single-writer replacement ordering form a new caller-visible contract. |
| scope.test_surface | existing | whiteboard_execute_delivery_test.go, whiteboard_execute_test.go, whiteboard_execute_recovery_test.go, and board_sidecar_replacement_test.go, with generated-schema and shipped-resource checks. |
| complexity.reuse_points | confirmed | Reuses NewPersistentTurn, ConfigureBoardSidecar, the turn cancellation callback behind cancelPersistent (not OwnedTurn.Cancel, per (6832)), ACP session/cancel, existing replacement TryLock/CAS, RetireBoardSidecar, interruption result snapshots, and active-reply tracking. |
| complexity.side_effect_risk | high | Replacement interrupts an in-flight runner and transitions persistent sidecar ownership while a board writer may still be settling. |
| risk.correctness | high | The implementation must prove drain-before-spawn, preserve committed IDs, and keep CAS binding and retirement linearized. |
| risk.fit | high | Existing seams cover cancellation, interruption settlement, replacement guards, and retirement; the confirmed bounded busy-drain contract defines the implementation boundary. |
| risk.test | high | Tests must coordinate active execution, cancellation, settlement, and lock release without timer races or unbounded waits. |
| risk.security_or_contract | high | The new public MCP argument and shipped schema-gated guidance are cross-version surfaces; an old server must not receive an undeclared argument, and no second executor may gain board write authority. |

## Phases

### Phase 1: Add schema-gated error-recovery executor replacement

Add the optional replace_executor field to the TypeScript source of truth and regenerate tools_generated.go with the real go generate ./internal/mcp flow. Parse and carry the flag through whiteboard.execute; reject a non-boolean value like async does. Omission and false keep the default path, including its immediate busy refusal.

When the flag is true, handle the board key's state before dispatch:

- **No executor:** fresh-spawn normally.
- **Idle executor:** reserve the request, then use the existing guard, fresh spawn, CAS bind and retire path, regardless of whether the prompt digest matches.
- **Busy executor:** interrupt the predecessor turn through the delivery-preserving path (6832), wait for its settlement and reservation release within the (6833) budget, stop its process at 10 seconds if the interrupt has not settled, and take over the reservation atomically (6831). Then continue as for an idle executor. This also covers an executor that is busy without an active public request.
- **Private pre-router execution or sidecar mode change:** wait within the same budget without interrupting it (6835), then re-evaluate the state.

A drain expiry or cancelled request returns the (6834) retryable error before any fresh spawn. Add the optional retryable field to boardExecuteResult and its text rendering.

Update the busy-call guidance in agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md and vanilla-whiteboard-execute.md so a lead uses replace_executor: true only for executor error recovery and only when the discovered whiteboard.execute schema exposes the argument. Keep the compatibility scenario-sheet addition for merge-time sequencing rather than selecting a row number in this ticket.

Add focused tests for:

- schema and default behavior, including the unchanged busy refusal and byte-identical results without retryable;
- no-executor and idle replacement;
- busy interruption with committed IDs delivered to both an async and a synchronous predecessor caller;
- the process stop at 10 seconds, drain expiry at 15 seconds, and request cancellation, each with no fresh spawn on failure;
- atomic reservation handoff against a competing third request;
- waiting on, and never interrupting, a private pre-router execution and a mode change;
- guard, spawn, CAS-bind and retire ordering, and the invariant that no two executors can mutate the board concurrently.

Every Go test uses the unified wait criteria stated in ## Constraints, with no raw sleeps or arbitrary per-test timers; budget tests use a fake clock.

### Verification

- From agents-plugin-tool/, run go generate ./internal/mcp and compile the changed packages' tests.
- Run focused tests for internal/mcp and internal/wsagent with -count=1 and explicit -run filters covering the new cases and the existing whiteboard and sidecar replacement tests.
- Run the generated-tool freshness/catalog check and TestTestwaitRatchet.
- After the shipped resource edit, run python3 agents-plugin-tool/scripts/generate-package-assets.py --check from the repository root and the applicable wsflow resource/mirroring checks.
- At merge time, manually check that the appended release-compatibility scenario row uses the next free number and cites the source for the legacy-call, old-server refusal and schema-gating behavior.
- Confirm that omission/false retains existing behavior, old sessions can continue ordinary calls, and no busy failure path starts a replacement executor.

### Result (d04431cd2e) - 2026-12-23

Added optional `replace_executor` to the generated MCP schema and both lead guides. Omission and `false` preserve ordinary execution, including the busy refusal. Recovery atomically transfers the board reservation, retains committed IDs for the interrupted caller, and guards the old writer through fresh spawn, binding CAS and retirement. If the interrupt remains unsettled at 10 seconds, the runner stops the predecessor process. Request cancellation during drain or expiry of the 15-second budget returns a retryable failure before dispatch. Private routing and mode changes finish without interruption.

After a public predecessor releases the reservation, guard retries only wait for the sidecar to become idle. This closes the Round 1 identity gap where unrelated input could start before the first guard attempt. A busy sidecar without a public predecessor still supports interruption and escalation.

- `go generate ./internal/mcp` reproduced the committed output. Focused `go test -race -short -count=1 -timeout 40m` across MCP and wsagent passed 211 top-level tests, including the new takeover cases, legacy wire bytes, delivery, guard ordering, schema freshness, parity and TypeScript syntax. No skips or warnings.
- `go vet ./internal/mcp ./internal/wsagent`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, and short wsrsrc and wspackage tests passed. The drain tests passed five consecutive runs.
- Regenerated the resource manifest. Package asset `--check` and `--inventory` passed. Both lead guides retained their bullet counts and exact citation lines. The wsflow Python suite ran 272 tests with 5 platform or opt-in skips and no failures.
- Full independent review covered `1f4c4bdb8a..8e254d8d1c` and the repair `8e254d8d1c..d04431cd2e`. All four large reviewers recorded clean cumulative receipts for `1f4c4bdb8a..d04431cd2e`. The repair closed the handoff finding and strengthened the timer and stale-process tests. The fit review left advisory cleanup for the busy error, mode-slot predicates and duplicate test helpers.

**Proposed compatibility scenario for merge.** Replace `<next>` with the next free row number when adding this row to `ai-docs/manuals/release-compatibility.md`.

```markdown
| <next> | `whiteboard.execute` executor recovery (`261223-feat-whiteboard-execute-replace-executor`, same-minor `0.56.x`, both directions vs `1f4c4bdb8a`). No hello or stored format change. | Old callers omit `replace_executor`. On the new server both omission and `false` retain ordinary admission and results (`agents-plugin-tool/internal/mcp/toolsot/08_board_tracker.d.ts:150-167`, `whiteboard_execute.go:240-242,260,329-345,499-540`). On recovery only, a failed drain can add `retryable: true` without dispatching new intents (`whiteboard_execute.go:305-309`, `whiteboard_execute_result.go:29,347`). Both versions reuse the same binding and checkpoint formats on reopen (`internal/wsagent/board_sidecar_binding.go:45`, `board_sidecar_recovery.go:22`). | **T0 transparent.** Leads send `true` only when the schema advertises it and otherwise omit the field (`agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md:6`, `vanilla-whiteboard-execute.md:5`). At `1f4c4bdb8a`, the field is absent (`agents-plugin-tool/internal/mcp/toolsot/08_board_tracker.d.ts:150-162`). Either boolean is refused before the handler or any board write (`server_dispatch.go:141` envelope, `:467` target precheck, `:751-755` handler, `tool_arguments.go:129-187`). |
```

## Rejected Alternatives

- Hand-editing agents-plugin-tool/internal/mcp/tools_generated.go without changing its TypeScript source and generator input is rejected because the file is generated and the catalog freshness test would be stale.
- Spawning the fresh executor before the busy predecessor has drained is rejected because it violates the single-writer invariant.
- Treating replace_executor: true as a general prompt-replacement shortcut is rejected because the confirmed contract limits it to stuck/poisoned/unrecoverable executor recovery.
- Retiring the predecessor before the fresh spawn is rejected because it needs a new unbind step and loses the predecessor when the spawn fails.
- Extending only the sidecar guard is rejected because reserveExecution refuses a busy board key before the guard is reached.
- Interrupting through OwnedTurn.Cancel is rejected because it drops the predecessor's result delivery.
- Interrupt-only draining is rejected because a backend that accepts the interrupt but never settles would fail every replacement.
- A new error envelope for drain failure is rejected because the existing result shape can carry the retry signal additively.
- Interrupting a private pre-router execution or a sidecar mode change is rejected because neither is the persistent executor this option replaces.
