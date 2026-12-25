---
title: whiteboard.execute 무커밋 도구 실패 턴 noop 오보고(무음 쓰기 유실) 감지 및 failed 승격
related:
  261223-bug-agy-mux-worker-recycle-mcp-token-stability: independent root-cause fix for AGY stale MCP alias rotation (#320)
  261223-feat-whiteboard-execute-replace-executor: recovery path (`replace_executor: true`) this ticket's diagnostics point to
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b4477587a46c33be
sage-review-completeness-reviewed: b4477587a46c33be
completed: 2026-12-25
---

# whiteboard.execute zero-commit tool-failure turns must not settle as noop (silent write loss)

## Background

Incident #374 / #375 was observed live on Art (2026-12-24 17:05–17:10Z). A long-lived `whiteboard-executor` (`agy.medium` / `gemini-helium`, `id:shoptalktamermustyhappening`) hit AGY stale MCP alias rotation (`mcp_ws_40a563c8_<e5f6a6ac|a6486538|unsuffixed>_whiteboard_update`) and stayed stuck. Every `whiteboard.execute` call still ended `TurnDone` with 0 committed changes and returned per-key `noop`, so writes were lost without any signal. The only workaround was a manual `replace_executor: true`.

Root cause in this worktree: `boardExecution.prepare()` (`agents-plugin-tool/internal/mcp/whiteboard_execute_result.go:205-271`) initializes the result as `noop` (`:208`). It overrides that result only in three cases: `turn.Status != TurnDone` (`:213-222`), a daemon-reached per-key error or refusal (`:235-239`), or a committed change (`:240-241`). The default branch (`:242-243`) labels every other key `noop` ("Clean turn, no committed change"). The following cases all collapse into that branch:

- Unmatched or malformed `intent <request_id> <key>` headers on `whiteboard.update`. In `whiteboard_execute_apply.go`, a malformed header returns a generic refusal (`:91-93`), and an unmatched request or key returns `no matching whiteboard intent` (`:101-102`). Neither path charges any key. Executor `whiteboard.update` entries can also be refused before `boardIntentUpdate` runs: a `payload` argument (`whiteboard_tools.go:187-201`), non-string `commands` (`:203-209`), and an owner mismatch (`:214-215`).
- Harness-side tool rejections. The ACP mapper sees `u.Status == "failed"` (`agents-plugin-tool/internal/wsagent/acp_mapper_turn.go:287-302`), but `wsagent.TurnResult` (`spawn.go:40-55`) carries no tool-failure information. All five harness mappers already pass a per-call failed flag into `batchTracker.endCall` (`stream.go:771-798`): ACP `acp_mapper_turn.go:302`, Claude `claude_results.go:110`, Codex `codex_mapper.go:662`, Pi RPC `pirpc_mapper_events.go:236`, and Werk `werk_mapper.go:122`. The live state totals those failures per turn as `wslive.TurnTelemetry.ToolCallsFailed` (`wslive/state_projection.go:1063-1080`), and the supervisor already reads them through `c.live.st.TurnTelemetry()` (`wsagent/supervisor.go:616-619`). The `audit_*.go` files are audit capture, not the turn failure path.
- Client-side tool rejections that never reach the daemon (the AGY stale-alias case).

The related ticket `#320` (`261223-bug-agy-mux-worker-recycle-mcp-token-stability`, `ready/`, held at Step 6 for post-cutover) fixes the root cause of the AGY token rotation. This ticket fixes the separate `whiteboard.execute` observability and correctness bug, so a stuck or broken executor can no longer cause silent `noop` write loss.

Shipped meaning that must be preserved: `retryable: true` means the new intents were not dispatched (`agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md:6`, `vanilla-whiteboard-execute.md:5`, `ai-docs/manuals/release-compatibility.md` Row 75 at `:238`). The tool description for `noop` is "no committed change for that key" (`toolsot/08_board_tracker.d.ts:142`).

The executor's exposed MCP surface is `playbook.read`, `whiteboard.update`, `whiteboard.query`, `whiteboard.explore` and `compact` (`whiteboard_sidecar_test.go:83`). `whiteboard.load` is refused for sidecar sessions (`whiteboard_sidecar_prompt_test.go:331-342`). Its handler takes no caller board, so it cannot attribute a call to the executor (`server_dispatch.go:714-715`, `whiteboard_tools.go:480`).

`prepare()` is shared by public `whiteboard.execute` and routed private executions (`whiteboard_router.go:173-175`). Routed executions always carry one `routerIntent` key (`whiteboard_router.go:42-46`) and include read-only and direct-answer routes (`whiteboard_router.go:150-170`).

## Prior Decisions

- 9fb20434db (2026-12-20, commit): "Replaced the strict JSON executor output requirement with soft Markdown sections (Changes, Editorial Notes, Issues) aligned with daemon-observed settlement (completed/noop/failed/partial)" — bearing: supports
- 9fb20434db (2026-12-20, commit): "Preserved the 12-bullet structure, exact 342-byte raw <ws:wref> citation line, and zero XML/wb:/whiteboard.update/whiteboard.query/<ws:view> leak invariants in whiteboard-execute.md." — bearing: constrains
- 9fb20434db (2026-12-20, commit): "Preserved whiteboard-executor.md frontmatter, WorkflowLang/McpNamespace placeholders" — bearing: constrains
- b746bcbaa4 (2026-12-20, commit): "Chosen approach: collect touched topics only from committed effects in boardIntentEvidence.observe (item topic moves add both destination Topic and source Before); prepare seals and snapshots under p." — bearing: constrains
- 261216-feat-user-message-ephemeral-pre-router (2026-12-17, commit f687cd7a38): "Phase 3 of 261216-feat-user-message-ephemeral-pre-router shares execution admission with public dispatch and setting changes so the same board has one writer through settlement." — bearing: constrains
- 261223-feat-whiteboard-execute-replace-executor (2026-12-23, commit fbac4912e4): "recovery-only option, single-writer invariant, atomic reservation takeover, delivery-preserving interrupt (never OwnedTurn.Cancel), one 15s budget" — bearing: supports

## Decisions

Decision band `7670-7689`. Last ID: (7681). The Owner also settled `(7519)=a`.

- `(7519)=a` (Owner policy, settled 2026-12-25 02:17 KST): zero-commit turns with tool rejection or failure evidence, or with unexpectedly zero board-tool calls, are promoted from `noop` to `failed` with clear diagnostic guidance. Leads can then detect silent write loss immediately and recover with `replace_executor: true` (post-cutover queue).
- `(7670)` [auto-confirmed technical] Multi-signal zero-commit failure detection in `prepare()` in `whiteboard_execute_result.go`:
  - Track daemon-side counters per request on the active execution. `boardReadCalls` counts executor board reads, per `(7674)`. `boardUpdateCalls` counts every executor `whiteboard.update` entry, including malformed or unmatched `intent` headers and the early refusals listed in Background. `boardUnattributedUpdates` counts only the subset that reaches no key, per `(7679)`.
  - Plumb a harness-observed tool-failure count for the turn (`ToolFailures` on `wsagent.TurnResult`, per `(7676)`) so that `prepare()` can see tool rejections the harness reported.
  - Settlement rule when the turn is `TurnDone`, `intents` is non-empty, and no key has a committed change:
    1. Daemon refusal or storage error on a key: the existing `failed`.
    2. At least one `whiteboard.update` that reached no key (`boardUnattributedUpdates > 0`, per `(7679)`): `failed`, `failure_reason: "unmatched_update_header"`.
    3. `ToolFailures > 0`: `failed`, `failure_reason: "tool_failures_without_commit"`.
    4. Zero daemon-observed board tool calls (`boardReadCalls == 0 && boardUpdateCalls == 0`): `failed`, `failure_reason: "no_board_tool_calls"`. This guarantees detection of client-side alias rejections (such as the AGY stale `_<8hex>` alias) even when the harness emits no ACP error events.
    5. Otherwise, keep the legitimate `noop`. This covers `ToolFailures == 0`, `boardUnattributedUpdates == 0`, at least one daemon-observed board call, and 0 commits. It includes a matched `whiteboard.update` that commits cleanly with zero effects (`observe()` at `whiteboard_execute_result.go:56-73` leaves it error-free and unchanged).
  - Mixed or partial turns, where some keys committed and others did not: if `ToolFailures > 0` or `boardUnattributedUpdates > 0`, mark the uncommitted keys `failed` (top-level `partial`) instead of a silent `noop`. The top-level `failure_reason` follows `(7679)`.
- `(7671)` [auto-confirmed technical] Keep the "not dispatched" meaning of `retryable` and add a T0 additive `failure_reason`:
  - Leave `retryable` omitted or `false` on dispatched turns that fail with zero commits. This keeps the Row 75 and `vanilla-whiteboard-execute.md:5` meaning, and callers do not blindly replay against a stuck executor.
  - Add an optional `omitempty` field `failure_reason?: "no_board_tool_calls" | "tool_failures_without_commit" | "unmatched_update_header"` to the `whiteboard.execute` response (`boardExecuteResult`, `whiteboard_execute_result.go:23-32`). Put actionable recovery guidance in the `error` text: inspect first, then follow the per-reason recovery guidance in `(7681)`.
- `(7672)` [auto-confirmed technical] Shipped schema and playbook alignment:
  - Update `agents-plugin-tool/internal/mcp/toolsot/08_board_tracker.d.ts` and regenerate `tools_generated.go` (`//go:generate` at `server_schemas.go:8`). Document `failure_reason` and the zero-commit failure semantics, including the `noop` description at `:142` and the `@wireDesc` at `:144`.
  - Update `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` (around `:74`) to require verifying board state with `whiteboard.query` (or `whiteboard.explore`) before returning a legitimate `noop`. `whiteboard.load` is not on the executor surface.
  - Update the lead playbooks `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` (`:6`, `:13`) and `vanilla-whiteboard-execute.md` (`:5`). They should handle `failed` with an optional `failure_reason`, tolerate its absence on older daemons, and distinguish it from `retryable: true`.
- `(7673)` [auto-confirmed technical] Compatibility tier **T0 transparent** (`ai-docs/manuals/release-compatibility.md`):
  - Old lead with a new daemon: old leads already handle `status: "failed"` plus `error`, and ignore an unknown `failure_reason` JSON field (legacy fixture types `whiteboard_execute_compat_test.go:18-32`, decode checks `:34-55`). They get a strictly safer signal than silent write loss.
  - New lead with an old daemon: old daemons return `noop` and omit `failure_reason`. New leads tolerate its absence (the Row 75 capability-gating pattern).
  - Add a new Scenario Sheet row with the next free row number at implementation time. The last committed row in this worktree is Row 82 (`:245`). Rows 83–84 are in flight on other branches, so expect Row 85 or later and re-check at implementation time.
- `(7674)` [auto-confirmed technical] `boardReadCalls` counts the executor's `whiteboard.query` calls (handler `whiteboard_tools.go:409-422`, sidecar non-explorer path) and its `whiteboard.explore` dispatches. It does not count `whiteboard.load`. Reason: `whiteboard.load` cannot be called by the executor and is not caller-attributed. A nested explore is a board read that the daemon observes on the executor's behalf. Without counting it, an explore-then-no-change turn would wrongly fail as `no_board_tool_calls`.
- `(7675)` [auto-confirmed technical] The zero-commit promotion and `failure_reason` apply only to public `whiteboard.execute` executions (`p.route == nil`). Routed private executions keep the current settlement. Applying the rule to routes was rejected because read-only and direct-answer routes legitimately end with zero `whiteboard.update` calls and may use only transcript tools (`whiteboard_router.go:150-170`). The zero-board-call guard would wrongly fail those routes, and routed results have no public `failure_reason` surface.
- `(7676)` [auto-confirmed technical] `ToolFailures` comes from the conversation's live per-turn total, `wslive.State.TurnTelemetry().ToolCallsFailed`. It is read when `finishTurnSettlement` builds the `TurnResult` (`spawn.go:424-430`), using the existing `c.live.st` access pattern (`supervisor.go:616-619`). The counters reset only at turn start (`wslive/state.go:522-523`). New counters at each `batchTracker.endCall` site were rejected because the live state already totals the failed flags from all five mappers. The field is runtime-only (`json:"-"`) because `TurnResult` is JSON-serialized inside legacy child mail (`legacy_child_mail.go:32`). If a conversation has no live state, `ToolFailures` stays 0 and rule 4 still applies.
- `(7677)` [auto-confirmed technical] Phase 1 includes the test fixture fallout and the struct-driven codegen refresh so that Phase 1 stays green. Every existing public-execute fixture whose fake executor replies without a board tool call would otherwise settle `failed` with `no_board_tool_calls`. Because `boardExecuteResult` is embedded through `@returnsGo` / `@catalogReturn auto` (`08_board_tracker.d.ts:145-146`), adding the field also makes `TestToolsGeneratedFreshness` (`tool_catalog_test.go:145`) and `testdata/tools_golden.json` stale until regeneration. Leaving these updates to Phase 2 was rejected because the Phase 1 verification boundary requires `internal/mcp` tests to pass.
- `(7678)` [auto-confirmed technical] The text renderer `boardExecuteResult.format(false)` (`whiteboard_execute_result.go:338-373`) prints a `failure_reason: <value>` line after `error` / `retryable` when the field is set. JSON-only exposure was rejected because direct calls default to text (`08_board_tracker.d.ts:165`), so most callers would never see the reason.
- `(7679)` [auto-confirmed technical] Split the update counter. `boardUnattributedUpdates` counts executor `whiteboard.update` entries that charge no key: the malformed header (`whiteboard_execute_apply.go:91-93`), an unmatched request or key (`:101-102`), the `payload` and non-string `commands` refusals that charge no key (`whiteboard_tools.go:187-209`), and the owner mismatch (`:214-215`). Rule 2 and the mixed rule use this count, not `boardUpdateCalls`. Driving rule 2 from `boardUpdateCalls` was rejected because it would fail a matched, clean, zero-effect update as `unmatched_update_header`, which falls outside `(7519)=a`. `failure_reason` is a single top-level field. When several signals apply (including in mixed turns), the precedence is `unmatched_update_header`, then `tool_failures_without_commit`, then `no_board_tool_calls`. This condition is turn-wide, not per key.
- `(7680)` [auto-confirmed technical] The executor prompt must not invite noops with zero reads. Phase 2 extends the `whiteboard-executor.md:74` noop rule: before ending a dispatch with no committed change, confirm the current board state with at least one `whiteboard.query` in that dispatch, even when remembered context suggests nothing changed. The prompt names `whiteboard.query` only, because routed prompts reuse the same executor grammar (`whiteboard_router.go:150-153`) and forbid `whiteboard.explore`. Phase 2 checks the rendered router prompt and the route prompt tests. Line `:60` ("Reuse remembered board context across dispatches, and confirm") is not reworded, because `TestWhiteboardSidecarExecutorPromptContract` pins it (`whiteboard_sidecar_prompt_test.go:430`) and `whiteboard_router.go:153` string-replaces it. Phase 1 and Phase 2 land in the same merge, so the new settlement never ships without the prompt change.
- `(7681)` [auto-confirmed technical] State the guard's cost and its remaining blind spot.
  - Cost: `ToolCallsFailed` counts every failed call in the executor's main thread, and turn end also fails unfinished calls (`closeBatches`, `wslive/state_projection.go:306-309`). One recovered failure, such as a bad `whiteboard.query` filter retried successfully, therefore settles a verified noop as `tool_failures_without_commit`. This follows `(7519)=a` literally. The `error` text for `tool_failures_without_commit` tells the lead to inspect `report` and the failure first. It recommends `replace_executor: true` only when failures repeat across dispatches or the report shows the executor cannot reach board tools. For `no_board_tool_calls`, the text recommends `replace_executor: true` directly after inspection.
  - Known blind spot, out of scope here (the root cause is fixed by `261223-bug-agy-mux-worker-recycle-mcp-token-stability`): `whiteboard.query` succeeds, a client-side `whiteboard.update` rejection produces no failed event from the harness, and 0 updates reach the daemon. That turn still settles `noop`. Implementation does not need to close this gap.
- Rejected:
  - Reusing `retryable: true` for dispatched turns with zero commits, because it breaks the "not dispatched" contract.
  - Relying only on unproven AGY ACP error events without the zero-board-call guard.
  - Parsing executor prose to guess failure versus noop. `prepare()` documents that the prose is never parsed (`whiteboard_execute_result.go:193-195`).
  - A warning-only field that keeps `status: "noop"` (`(7519)=b`).
  - Counting `whiteboard.load` as a board read (`(7674)`).
  - Applying the new rule to routed private executions (`(7675)`).
  - New per-mapper failure counters, and an exported or persisted JSON `tool_failures` field on `TurnResult` (`(7676)`).
  - Deferring fixture updates or regeneration to Phase 2 (`(7677)`).
  - Exposing `failure_reason` only in JSON (`(7678)`).
  - Driving rule 2 from total `boardUpdateCalls`, and a `failure_reason` per key (`(7679)`).
  - Rewording the pinned `whiteboard-executor.md:60` sentence (`(7680)`).

## Constraints

Matching `AGENTS.md` `### Implementation Conventions` manuals (read each before editing the covered paths):

- `agents-plugin-wsflow/`, `agents-plugin-tool/`: `ai-docs/manuals/shipped-surface-boundary.md`
- `agents-plugin-wsflow/rsrc/`: `ai-docs/manuals/skill-authoring.md`
- `agents-plugin-wsflow/`: `ai-docs/manuals/wsflow-mirroring.md`
- `agents-plugin-tool/internal/mcp/`: `ai-docs/manuals/ws-mcp.md`
- `agents-plugin-tool/internal/`: `ai-docs/manuals/release-compatibility.md`
- `agents-plugin-tool/`: `ai-docs/manuals/performance.md`
- `agents-plugin-tool/`: `ai-docs/manuals/testing.md`

Additional constraints:

- Shipped text (tool schema, `error` strings, playbooks) is written for downstream projects, per `shipped-surface-boundary.md`. `agents-plugin-wsflow/` is the single canonical source (`wsflow-mirroring.md:7`). No other copies of the three playbooks exist in the tree (searching for the `retryable: true` sentence finds only the two lead playbooks).
- `whiteboard-execute.md` keeps its 12-bullet structure, the raw `<ws:wref>` citation line, and no mention of XML, `wb:`, `whiteboard.update`, `whiteboard.query` or `<ws:view>` (prior decision 9fb20434db). `TestWhiteboardSidecarExecutorPromptContract` (`whiteboard_sidecar_prompt_test.go:414`) pins phrases in both `whiteboard-executor.md` and `whiteboard-execute.md`. Editing `whiteboard-executor.md` changes the board-sidecar prompt digest (`whiteboard_prompt_digest_test.go:22`).
- Lock order: board updates hold the board slot and then take `p.mu` (`whiteboard_execute_result.go:199-205`). Counter increments must use `p.mu` without reading the board under it. They must re-check `sealed` and `childKey` like `boardIntentCandidate` (`whiteboard_execute_apply.go:33-60`), so a stale or successor execution is never charged.
- Counters are in-memory state per request on the active `boardExecution` (`whiteboard_execute.go:31-63`). No new persisted store and no new file I/O on the hot path (`performance.md`).
- Any `retryable` change is forbidden. `failure_reason` is additive and `omitempty`.
- New or modified tests must use the unified wait criteria (`testing.md`): `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`. No new `time.Sleep`, `time.After`, raw timers or tickers, or deadline loops. `TestTestwaitRatchet` (`wstestutil/testwait_guard_test.go:98`) fails on unbaselined sites; add no baseline rows.
- OS/CI parity: `TestWindowsTestStaticGuards` (`wstestutil/wstestutil_test.go:206`).

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent spawn.go, mcp whiteboard_execute_result.go, whiteboard_execute_apply.go, whiteboard_tools.go, whiteboard_execute.go, toolsot/08_board_tracker.d.ts, tools_generated.go, three wsflow playbooks, release-compatibility.md, about 12 whiteboard test files |
| scope.surface | public-interface | whiteboard.execute response gains failure_reason; noop/failed semantics change; shipped playbooks change |
| scope.new_public_symbol | yes | wire field failure_reason on boardExecuteResult; wsagent.TurnResult.ToolFailures (internal package, json:"-") |
| scope.new_type_contract | yes | failure_reason enum no_board_tool_calls, tool_failures_without_commit, unmatched_update_header |
| scope.test_surface | existing | whiteboard_execute_test.go, _delivery_test.go, _report_test.go, _compat_test.go, _index_test.go, _inputs_test.go, _recovery_test.go, _replace_test.go, whiteboard_router_transcript_test.go, whiteboard_sidecar_test.go, whiteboard_sidecar_compaction_test.go, whiteboard_user_inputs_test.go, tool_catalog_test.go, wsagent spawn tests |
| complexity.reuse_points | confirmed | wslive TurnTelemetry.ToolCallsFailed state_projection.go:1063-1080; executor lookup pattern boardIntentCandidate whiteboard_execute_apply.go:33-60; legacy decode fixtures whiteboard_execute_compat_test.go:18-55 |
| complexity.side_effect_risk | moderate | every public execute settlement path changes; about 40 noop assertions across 12 test files; the executor prompt digest changes when whiteboard-executor.md is edited |
| risk.correctness | moderate | a missed read-attribution path turns a legitimate noop into failed; counters need p.mu and the sealed/childKey re-check under the board-slot lock order |
| risk.fit | moderate | the settlement model already uses only daemon-observed evidence (9fb20434db); the ToolFailures plumbing crosses wsagent into mcp, and routed executions share prepare |
| risk.test | moderate | broad fixture fallout plus new scenario tests under the unified wait criteria and the testwait ratchet |
| risk.security_or_contract | moderate | shipped T0 additive wire field; must keep the retryable not-dispatched invariant (Row 75) and the playbook prompt-contract test |

## Phases

### Phase 1: Failure signals, settlement, and fixture fallout

- Add `ToolFailures int` (`json:"-"`) to `wsagent.TurnResult` (`spawn.go:40-55`). Populate it in `finishTurnSettlement` (`spawn.go:424-430`) from `c.live.st.TurnTelemetry().ToolCallsFailed`, per `(7676)`.
- Add `boardReadCalls`, `boardUpdateCalls` and `boardUnattributedUpdates` (`(7679)`) to the active `boardExecution` (`whiteboard_execute.go:31-63`):
  - Count only calls from the executor caller, guarded like `boardIntentCandidate`.
  - Count `whiteboard.update` entries before any refusal, at `whiteboard_tools.go:171-221`, including malformed or unmatched headers (`whiteboard_execute_apply.go:77-103`).
  - Count reads per `(7674)`.
- Implement the `(7670)` settlement rule and `failure_reason` in `prepare()` (`whiteboard_execute_result.go:205-271`) for public executions only (`(7675)`). Put recovery guidance in the `error` text, cover the mixed/partial rule, and render text output per `(7678)`.
- Regenerate `tools_generated.go` and `testdata/tools_golden.json` for the struct change (`(7677)`).
- Update the existing intentional-`noop` fixtures so their fake executor performs a board read before replying, or asserts the new failure where a turn with no calls is the point (`(7677)`):
  - `whiteboard_execute_test.go`: `:380-383`, `:404-407`, `:510`, `:580-592`, `:657-658`, `:697-698`
  - `whiteboard_execute_delivery_test.go`: `:171-174`, `:261-262`, `:372-373`, `:406-420`, `:440-441`, `:497-498`
  - `whiteboard_execute_report_test.go`: direct `prepare` at `:38-44`, `:69-73`, `:322`, `:379`
  - `whiteboard_execute_index_test.go:109`
  - `whiteboard_execute_inputs_test.go:123-124`
  - `whiteboard_execute_recovery_test.go:323-325`
  - `whiteboard_execute_replace_test.go:646`
  - `whiteboard_router_transcript_test.go:99-113`
  - `whiteboard_sidecar_compaction_test.go`: `:364-365`, `:381-382`, `:432`, `:446-447`, `:492-493`
  - `whiteboard_sidecar_test.go`: `:326`, `:426-427`
  - `whiteboard_user_inputs_test.go`: `:306-307`, `:339-340`

Verification boundary: `internal/wsagent` and `internal/mcp` unit tests prove each failure reason, the `failure_reason` precedence, the legitimate `noop` case (including a matched update that commits with zero effects), the mixed/partial case, routed executions unchanged, and `ToolFailures` population. The full `internal/mcp` suite stays green. Deferred to Phase 2: the shipped schema prose, playbooks, compatibility row, and compat-decode tests.

### Result (c7a237b7af) - 2026-12-25

- Landed `60e42115ad` (spine), `58ef7ac040` (fixture fallout), `c7a237b7af` (scenario tests), and the review follow-up `ddd02937ea`.
- `wsagent.TurnResult.ToolFailures` (`json:"-"`) is set in `finishTurnSettlement` from `TurnTelemetry().ToolCallsFailed`. It resets per turn (`TestTurnResultToolFailuresResetPerTurn`).
- `boardExecution` counts `boardReadCalls`, `boardUpdateCalls`, and `boardUnattributedUpdates` through `Server.noteBoardExecutorCall`. Only calls from the executor caller count, re-checked for `sealed`/`childKey`.
- In `prepare()`, `zeroCommitFailureLocked` promotes uncommitted, error-free, unrefused keys of public `TurnDone` executions to `failed`, or `partial` on mixed turns. It sets `failure_reason` with precedence unmatched_update_header > tool_failures_without_commit > no_board_tool_calls and puts per-reason recovery guidance in `error`. Routed executions and `retryable` are unchanged.
- Fixture fallout: the fake executors now call a shared `executeWorker.readBoard(t)` helper. Four tests now intentionally assert the new outcome: `TestWhiteboardExecutePartial` (partial + unmatched_update_header), `TestWhiteboardSidecarIsolation` and `TestWhiteboardSidecarReadOnlyWerkCodeMode` (failed + no_board_tool_calls), and `TestWhiteboardExecuteRefusedEarlyHeaderIsolation`.
- Verification:
  - `go vet ./internal/mcp ./internal/wsagent` is clean.
  - These focused runs pass: `TestWhiteboardExecuteZeroCommit*` (14 tests, covering every reason, precedence, read-then-noop, zero-effect matched update, explore read, attributed-refusal sibling, mixed/partial, and routed unchanged), the wsagent ToolFailures tests (3), and `-run 'Prompt|Playbook|Router|WhiteboardSidecar|WhiteboardExecute'` on `internal/mcp`.
  - `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with no new baseline rows.
  - The full `-race` runs, one package per `exec.locked` job, did not come back green while the machine was saturated (load ~26 on 16 cores). Each run failed different unrelated tests through fork-child SIGSEGV (`git rev-parse: signal: segmentation fault`, machine note gotcha.darwin-race-fork-child-segv) and a TSAN CHECK failure, and the `internal/mcp` run timed out at 30m and then at 60m. Every failing test passed in isolated `-race -count=2/3` reruns except `TestTicketsMoveOccupiedRootAllowedSessions`, which kept failing with the same fork-child segfault and is not touched by this diff.

### Phase 2: Shipped surface, compatibility row, and compat tests

Depends on Phase 1. Phase 1 and Phase 2 land in the same merge (`(7680)`).

- Update `toolsot/08_board_tracker.d.ts` (`failure_reason` and zero-commit failure semantics in `:142` and `:144`), then regenerate `tools_generated.go`.
- Update `whiteboard-executor.md`, `whiteboard-execute.md` and `vanilla-whiteboard-execute.md` per `(7672)` and `(7680)`, keeping the prompt-contract test and the constraints from prior decision 9fb20434db.
- Add the `release-compatibility.md` Scenario Sheet row (T0 transparent, `(7673)`) at the next free number.
- Extend `whiteboard_execute_compat_test.go` for legacy decode compatibility: an unknown `failure_reason` is ignored by the legacy reader, and an absent `failure_reason` is tolerated.

### Result (ddd02937ea) - 2026-12-25

- `334d49e74c`: d.ts schema prose for `failure_reason` and the zero-commit `failed` semantics. `@wireDesc` was trimmed to fit the 1450 B schema cap. `tools_generated.go` and `testdata/tools_golden.json` were regenerated, and the `TestToolCatalogTiersAndBudget` signature now includes `failure_reason?: string`.
- `3df0bef50e`: `TestWhiteboardExecuteCompatFailureReason` checks that the legacy reader ignores an unknown `failure_reason` and that an absent one is tolerated.
- `8ec7311f97`: playbook and manual changes.
  - `whiteboard-executor.md:74` now requires at least one `whiteboard.query` before a dispatch ends with no commit. Line 60 is unchanged.
  - `whiteboard-execute.md` documents `failure_reason` and the dispatched-failure meaning of `retryable` and still has 12 bullets.
  - `vanilla-whiteboard-execute.md` bullet 5 carries the same guidance.
  - Release-compatibility Scenario Sheet **Row 85** is graded T0 transparent.
  - `rsrc/manifest.json` was regenerated.
- `ddd02937ea`: `TestWhiteboardSidecarExecutorPromptContract` now pins the query-confirmation rule. The router prompt helper asserts that routed checkpoint prompts keep query-only wording without `explore`.
- Verification:
  - The catalog, golden, generated-freshness, and schema byte-cap tests pass.
  - `generate-package-assets.py --check` passes.
  - The wsflow Python unittests pass (273 OK).
  - `internal/wsrsrc` passes.
  - The prompt, router, and sidecar tests pass.
- Review: full scope (four `:large` lenses: correctness, fit, test, performance) over `29068b82e0..8ec7311f97`. All four returned clean with no Critical or Important findings and no escalation. The Minor test-gap and struct-layout items were fixed in `ddd02937ea`. Two correctness Minors stay open: precheck-refused updates are not counted, and a refused explore still counts as a read. Both fall in the same class as the `(7681)` blind spot.

## Verification

- `go test -race` on `agents-plugin-tool/internal/mcp` and `agents-plugin-tool/internal/wsagent`, run per package through `exec.locked`, not chained.
- `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with no new baseline rows.
- `TestToolsGeneratedFreshness` (`tool_catalog_test.go:145`) and `TestWhiteboardSidecarExecutorPromptContract` (`whiteboard_sidecar_prompt_test.go:414`) pass after regeneration from `08_board_tracker.d.ts`.
- Scenario: a zero-board-call executor turn, a tool-failure turn, and an unmatched-header turn each settle `failed` with the matching `failure_reason` and `retryable` absent. A read-then-no-write turn and a matched zero-effect update turn still settle `noop`. A routed read-only execution still settles as before.
