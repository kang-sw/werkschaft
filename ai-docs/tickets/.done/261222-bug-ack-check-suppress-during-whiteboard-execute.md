---
title: "비동기 whiteboard.execute 실행 중 Dashboard answer check 오발동 억제"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5023db798e509e50
sage-review-completeness-reviewed: 5023db798e509e50
completed: 2026-12-22
---

# Suppress False Dashboard Answer Check Nudges During In-Flight `whiteboard.execute`

## Background

When a lead receives an owner's `<wb:answers>` batch and immediately dispatches
an async `whiteboard.execute` call (`async: true`, or a call that detaches into
`status: in_flight` after 60s), the lead finishes its turn while the persistent
whiteboard-executor child is still committing `<wb:answer>` to the board.

Currently, `wsdashboard`'s `ackChecker` (`ack_check.go:59-73, 285-428`) uses a
1-second coalescing timer (`ackCheckDelay = 1s`, wired at
`daemon_start.go:653-663`) on session, runner, snapshot, and ring changes; the check then gates on
a live adapter, an idle lead, a settled ring turn, and no queued inbox items
(agents-plugin-tool/internal/wsdashboard/ack_check.go#L39-L55, #L285-L352). `ackChecker` has no visibility into
`whiteboard.execute` in-flight reservations. The Owner reported repeated
false-positive `Dashboard answer check` nudges ~1–20s later while
`whiteboard.execute` was actively committing `<wb:answer>` (live dogfood,
e.g., `(6591)=a` and `(6594)=a` on 2026-12-22); this timing is reported
background, not code-verified behavior or an implementation prerequisite.

Owner directive (2026-12-22 21:49 KST): eliminate false-positive
`Dashboard answer check` nudges while an async `whiteboard.execute` is still
`in_flight` committing `<wb:answer>` (suppress while in-flight and/or apply a
debounce), without losing genuine missed-answer detection once execution
finishes.

## Decisions

Confirmed by Owner decisions (6600)=ok and (6601)=ok on Home Mac WB (`p193`,
2026-12-22 22:07 KST).

- **(6600) Standalone T0 bug ticket placement (announced).** Track this fix as
  standalone ticket `261222-bug-ack-check-suppress-during-whiteboard-execute`
  on `ticket/261222-bug-ack-check-suppress-during-whiteboard-execute` off
  `develop`, strictly T0 (internal daemon wiring only; no wire/MCP/on-disk
  change; per Owner directive 2026-12-22 21:49 KST, Home Main routing
  2026-12-22 21:55 KST, Delegation Gate, and `release-compatibility.md` T0).
- **(6601) Exact `whiteboard.execute` in-flight suppression + post-unlock
  re-poke retaining 1s `ackCheckDelay` (technical).**
  - Maintain an O(1) `replyID`-indexed active-execution count/lookup on
    `WhiteboardStores` (keyed by deterministic `wsmailbox.ReplyID(p.boardKey)`
    under `b.mu`, updated atomically in `reserveExecution` / `releaseExecution`)
    and expose a read-only `ExecutionActiveForReplyID(replyID string) bool`
    method + post-unlock `SetExecutionReleased(fn func(replyID string))`
    callback invoked strictly after `b.mu.Unlock()` in `releaseExecution`
    (`whiteboard_execute.go:100-109`).
  - Add an optional `BoardExecutionActive func(replyID string) bool` seam on
    `wsdashboard.DaemonOptions` and a `PokeAnswerCheck(replyID string)` trigger
    on `*wsdashboard.Daemon`; wire both in `cmd/ws-mcp/dashboard.go:422-485`.
  - In `Daemon.checkAnswers` (`ack_check.go:285-352`), when
    `BoardExecutionActive != nil && BoardExecutionActive(replyID)` is true,
    return early without recording/marking the answer batch as nudged; once
    `releaseExecution` completes, its post-unlock callback calls
    `d.PokeAnswerCheck(replyID)`, arming `ackChecker` for the normal 1s settle
    check.

Rejected:

- Blunt 5-minute leading-edge timer bump (`ackCheckDelay`) in `ack_check.go`
  (rejected under (6601)) — delays genuine missed-answer nudges by 5 minutes
  and `poke()`'s leading-edge coalescing (`ack_check.go:404-419`) still does
  not track actual `whiteboard.execute` in-flight state.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

Manuals (read before implementing; `ai-docs/manuals/<name>.md`):

- `testing.md` — all new or modified Go tests must use unified wait criteria
  (`wstestutil.Wait`, `WaitSignal`, `WaitContext`, `WaitDeadline`) and pass
  `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`; do **not** copy the
  legacy `waitFor` (`time.Now` + `time.Sleep`) helper at
  `internal/wsdashboard/index_test.go:498-507`.
- `performance.md` — O(1) in-memory check on the hot `checkAnswers` path; zero
  extra file I/O or lock contention.
- `release-compatibility.md` — strictly **T0** (internal daemon wiring and
  in-memory state only; no MCP tool/schema, wire protocol, or on-disk format
  changes).
- `ws-mcp.md` — daemon startup and whiteboard store operational invariants.
- `shipped-surface-boundary.md` — preserve existing `ackNudgeFormat` copy and
  downstream-neutral semantics.

Verified codebase seams and invariants:

- **Package import direction:** `internal/mcp` already imports
  `internal/wsdashboard` (`internal/mcp/whiteboard_registry.go:14-15`), while
  production `internal/wsdashboard` has no `internal/mcp` import (bounded
  `rg` over non-test Go imports); external-package tests do import it. Any bridge must stay
  acyclic (callback/interface wired at `cmd/ws-mcp/dashboard.go:150-156,
  361-367, 422-485` and `wsdashboard.DaemonOptions`).
- **Key-domain boundary (critical):**
  - `ackChecker` / `Daemon.checkAnswers` is keyed by dashboard **`replyID`**
    (`internal/wsdashboard/ack_check.go:285-300, 404-428`).
  - `WhiteboardStores.executions` is keyed by opaque **`ws session_key`**
    (`boardExecution.boardKey`, `internal/mcp/whiteboard_registry.go:20-31`,
    `agents-plugin-tool/internal/mcp/whiteboard_execute.go#L73-L86, #L186-L201`).
  - Canonical conversion is deterministic via `wsmailbox.ReplyID(session_key)`
    (`internal/wsmailbox/replyid.go:21-30`; already called at
    `agents-plugin-tool/internal/mcp/whiteboard_execute.go#L233-L237`). A direct `executions[replyID]`
    lookup would silently miss every normal execution.
- **Lock ordering (critical):**
  - `reserveExecution` (`whiteboard_execute.go:73-86`) acquires
    `WhiteboardStores.mu` to insert `executions[p.boardKey]`.
  - `releaseExecution` (`agents-plugin-tool/internal/mcp/whiteboard_execute.go#L100-L109`) acquires/releases
    `p.mu`, then acquires `WhiteboardStores.mu`, deletes
    `executions[p.boardKey]`, and unlocks `WhiteboardStores.mu` at line 108.
  - Following the `SetChanged` post-unlock contract
    (`internal/mcp/whiteboard_registry.go:141-143, 217-242`), any execution-
    release re-poke callback **must** run strictly after `b.mu.Unlock()` so it
    cannot deadlock with `ackChecker`.
- **No false-consumed batch on suppression:** suppressing a check while
  `whiteboard.execute` is in flight must leave the answer batch unconsumed so
  a subsequent post-release check still nudges if `<wb:answer>` was genuinely
  omitted.
- **No regression on non-execute paths:** if a lead finishes a turn without
  having an active `whiteboard.execute` reservation and leaves answered items
  open, `ackChecker` must still fire normally.

## Prior Decisions

- f687cd7a389e97e7b3c4205d47c1c4623a39e891 (2026-12-17, commit): "Phase 3 of 261216-feat-user-message-ephemeral-pre-router shares execution admission with public dispatch and setting changes so the same board has one writer through settlement." — bearing: constrains
- c0045dcc36fb41e7df64c1188d6a1a9a7ed9d382 (2026-12-17, commit): "Phase 2 decision (5279) requires original input attribution through timeout and async delivery." — bearing: constrains
- 118a0790b1704d381c920ac1870d16b51cda5daa (2026-11-16, commit): "T0: no wire, store, pruning or output contract changes." — bearing: constrains
- bf4e1be1853051b24a34174dec7d1f61a37fd4c7 (2026-11-14, commit): "turnStart refuses a turn with no duration (Decision 4), and newestTurn never falls back to an older turn, so a restart-lost start cannot count a mid-turn chip early." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/whiteboard_execute.go; internal/mcp/whiteboard_registry.go; internal/wsdashboard/ack_check.go; internal/wsdashboard/daemon.go; cmd/ws-mcp/dashboard.go, relative to agents-plugin-tool/ |
| scope.surface | cross-module | WhiteboardStores to wsdashboard.DaemonOptions, wired in cmd/ws-mcp/dashboard.go |
| scope.new_public_symbol | yes | Exported Go methods ExecutionActiveForReplyID, SetExecutionReleased, PokeAnswerCheck; internal packages only |
| scope.new_type_contract | yes | BoardExecutionActive func(replyID string) bool; SetExecutionReleased callback func(replyID string) |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/ack_check_test.go; agents-plugin-tool/internal/mcp/whiteboard_execute_test.go |
| complexity.reuse_points | confirmed | ackChecker.poke; reserveExecution/releaseExecution; wsmailbox.ReplyID; SetChanged post-unlock precedent |
| complexity.side_effect_risk | moderate | Release callbacks cross store and dashboard locks and schedule timer work |
| risk.correctness | high | Wrong key mapping or consumed Through cursor can suppress genuine missed-answer detection |
| risk.fit | moderate | Must preserve confirmed internal T0 design and shared execution admission lifecycle |
| risk.test | moderate | Race and callback ordering need causal synchronization and existing static guards |
| risk.security_or_contract | moderate | Preserve answer-batch provenance and shared admission semantics; confirmed T0 memory/callback wiring only |

## Phases

### Phase 1: Suppress `ackChecker` During In-Flight `whiteboard.execute` and Re-Poke on Release

Goal: prevent false-positive `Dashboard answer check` nudges whenever a lead
has an active in-flight `whiteboard.execute` reservation, while still catching
genuinely unrecorded `<wb:answer>` items promptly after execution settles.

Scope:

- Bridge active `whiteboard.execute` state from `internal/mcp` (`WhiteboardStores`)
  to `internal/wsdashboard` (`ackChecker` / `Daemon.checkAnswers`) via acyclic
  callbacks wired in `cmd/ws-mcp/dashboard.go`, matching sessions accurately
  across the `session_key` <-> `replyID` key boundary.
- Ensure suppression skips nudging without consuming/marking the pending answer
  batch, and invoke a post-unlock re-poke callback when `releaseExecution`
  clears the reservation so any genuinely missed `<wb:answer>` is checked
  immediately after execution finishes.
- Keep existing `ack_check.go` behavior intact when no `whiteboard.execute`
  reservation is active (including `BoardExecutionActive == nil` unit-test
  defaults).

Verification:

- Unit and integration tests under `go test -race` covering:
  1. In-flight `whiteboard.execute` suppresses `Dashboard answer check` while
     the lead is idle with still-open answered board items (nudge count stays 0
     across multiple pokes).
  2. When `whiteboard.execute` commits `<wb:answer>` before `releaseExecution`,
     the post-release re-poke sees the items closed and emits 0 nudges.
  3. When `whiteboard.execute` finishes (`releaseExecution`) **without**
     closing an answered item (e.g., partial/failed/omitted `<wb:answer>`), the
     post-release re-poke evaluates the unconsumed batch and emits the single
     expected `Dashboard answer check` nudge.
  4. Key-domain mapping test proving an opaque `session_key` execution in
     `WhiteboardStores.executions` suppresses and re-pokes the corresponding
     `wsmailbox.ReplyID(session_key)` in `ackChecker`.
  5. Lock-ordering / race test proving invoking a re-poke callback that calls
     back into `ExecutionActiveForReplyID` (or `checkAnswers`) during
     `releaseExecution` cannot deadlock under `-race`.
- Static guards: `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass
  (all new/modified tests use `wstestutil.Wait` / `WaitSignal` / `WaitContext`).

### Result (cb048a8bc8) - 2026-12-22

Implemented exact execution suppression and release-driven answer checks in
`cb048a8bc879b6a9285a0b169fe253617c9dde6c`.

- Shared public/router admission maintains an O(1) reply-ID reservation count
  under the store mutex. Only a matching reservation release decrements it and
  publishes the callback; callback registration is synchronized, and invocation
  follows both request and store unlocks.
- Daemon startup and command wiring pass the optional activity lookup and
  schedule the normal one-second checker after release. Activity gates before
  reads and before committing the check preserve `Through` and the unconsumed
  answer batch. Nil seams retain existing behavior; disabled/closed checkers
  ignore release pokes. Internal memory and callbacks only: T0, unchanged MCP,
  wire, persisted record, and nudge text.
- Added independent tests for repeated suppressed pokes, both release outcomes,
  actual board-to-daemon reply-ID wiring, activity starting before commit,
  reentrant callbacks, concurrent callback registration, stale/duplicate
  releases, replacement reservations, and disabled/closed checkers. New waits
  use `wstestutil.Wait` or `WaitSignal`; existing legacy tests are unchanged.

Verification (all passed, zero warnings):

- `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 ./internal/wsdashboard -run '^(TestAnswerCheck|TestAckBatch|TestAckNudge|TestPokeAnswerCheck)'`
  (94.661s package runtime).
- `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 ./internal/mcp -run '^(TestWhiteboardExecution|TestWhiteboardExecute(ForwardsLiteralIntents|Partial|FailedAdmission|Refused|Reuse)|TestWhiteboardRouter(Pre|Direct))'`
  (150.979s package runtime).
- `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' -count=1`.
- `go test ./cmd/ws-mcp -run '^$'` compiled command-package tests; execution
  intentionally selected no tests.
- `git diff --check`.

Completed review scope: **full**, one round of four independent read-only
`:large` lenses (correctness, fit, test, performance), covering the entire
candidate range
`e61261c179f0cfa7036b71b70379c8dc7cda25c6..cb048a8bc879b6a9285a0b169fe253617c9dde6c`.
All lenses were clean on material issues and recorded same-daemon clean receipts
for the pinned candidate head. All findings artifacts were read; none emitted
an escalation. Fit noted only a minor `whiteboard_execution_*_test.go` filename
prefix difference from the existing `whiteboard_execute_*_test.go` convention.
No repair round was needed. Broad unfiltered race suites remain with CI and
integration; focused suites cover this bounded change and its shared contracts.
