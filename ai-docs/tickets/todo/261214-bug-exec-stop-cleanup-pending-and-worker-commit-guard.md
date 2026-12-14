---
title: "exec.stop 정리 대기 정상 상태 반환 및 워커 하위 에이전트 보고 커밋 실존 검증 가드 추가"
---

# Surface exec.stop cleanup_pending as non-error stopping status and add worker child-commit verification guard

## Background

Live dogfooding during a review-sweep fix worker run surfaced two recurring contract and guard warts:

1. **`exec.stop` returns MCP `isError: true` on expected Windows `cleanup_pending` drain:** `exec.stop` (`agents-plugin-tool/internal/mcp/server_exec_hosted.go:71-88`) calls `execjob.Hosted.Stop` (`internal/execjob/hosted_ops.go:35-150`) → `wsholdergo.terminate` (`internal/wsholdergo/child.go:615-683`). On Windows, `SignalTree("TERM")` is unsupported (`process_windows.go:211-216`) and falls through to `TerminateJobObject` KILL (`:217-227`) with a 2 s post-KILL drain budget (`child.go:337-391`; `process.go:100-123`). Slow process trees or AV inspection exceeding 2 s return `cleanup_pending: owned child has not completed cleanup` (`child.go:679-681`). By design, `finishStopAttempt` retains stop authority and transitions the job to `HostedStopped`/`Cancelled` once exit arrives (`hosted_ops.go:112-133`; locked by `hosted_cleanup_pending_test.go:13-100` and `stop_cleanup_pending_test.go:20-65`). Because `server_exec_hosted.go:81-88` surfaces this error via `toolTextResponse(id, "", err)` (`isError: true`), callers misread an expected in-flight stop as a failure.
2. **Worker playbooks lack a commit-existence verification guard for delegated child reports:** Worker parents (`ParentConversation`, `agents-plugin-tool/internal/wsagent/agent_tools.go:94-109`) receive child turn-end reports via `deliverLater`/`takeSteerLive` (`internal/wsagent/children.go:433-501, 632-692`) verbatim with no validation of model completion claims (`runner_events.go:764-771`, `spawn.go:291-295`). When a lightweight delegate implementer leaf hallucinates a premature `end_turn` citing a non-existent commit SHA, an elevated worker trusting the report without checking worktree git state risks overlapping edits or acting on phantom commits.

## Decisions

- **(3871)=a** *(owner confirmed 2026-12-14)*: Implement both lightweight improvements together:
  1. Surface `exec.stop`'s `cleanup_pending` at the MCP layer as a non-error `"stopping"` / cleanup-in-progress status (preserving retained stop authority and clear follow-up guidance, and updating the `exec.stop` tool description and tests accordingly) instead of returning `isError: true`.
  2. Add a concise, host-neutral completion-verification guard to the shipped worker playbook(s) instructing workers to verify reported commit SHAs / expected diffs against actual worktree git state before accepting a delegated child implementer's claimed completion or proceeding with dependent steps.
- **Rejected:**
  - Fixing only `exec.stop` while skipping the worker playbook guard (`(3871)` option b).
  - Closing without changes (`(3871)` option c).
- **Compatibility Tier:** **T0 transparent** (cross-version MCP response surface `exec.stop`: inspect exact `server_exec_hosted.go:71-88` response contract, `exec.stop` tool description, and any callers during promotion/implementation; converting `cleanup_pending` from `isError: true` text error to a non-error stopping response keeps old callers working safely with zero required request-argument changes; worker playbook text edit is purely additive guidance).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Read `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- Preserve holder/execjob stop-authority retention invariants (`finishStopAttempt` keeping stop authority through `cleanup_pending` until exit lands as `HostedStopped`/`Cancelled`; keep `wsholdergo` internal `cleanup_pending` contract and `hosted_cleanup_pending_test.go` / `stop_cleanup_pending_test.go` guarantees intact while updating MCP-layer mapping and tests).
- Shipped playbook wording MUST be strictly downstream-first and host-neutral (per `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/skill-authoring.md`: concise, never naming specific models, this repository, or internal incident IDs; mirror across wsflow packaging if required by `ai-docs/manuals/wsflow-mirroring.md`).
- Verify Go tests on `w5090` (`go test -race ./internal/mcp/... ./internal/execjob/... ./internal/wsholdergo/...` plus playbook/wsflow mirroring contract tests).

## Phases

### Phase 1: Map exec.stop cleanup_pending to non-error stopping response and add worker playbook commit-existence guard

1. **Map `cleanup_pending` to a non-error stopping response in MCP `exec.stop` (`agents-plugin-tool/internal/mcp/server_exec_hosted.go:71-88`):**
   - Inspect the exact `server_exec_hosted.go:71-88` response contract, `exec.stop` tool schema/description, and existing callers/tests.
   - When `execjob.Hosted.Stop` reports `cleanup_pending`, return a non-error (`isError: false`) `"stopping"` / cleanup-in-progress response with retained stop authority and clear follow-up guidance (e.g., polling `exec.list`/`exec.tail` until stopped), while continuing to return `isError: true` for genuine stop errors.
   - Update the `exec.stop` tool description and MCP-layer tests without altering `wsholdergo`'s internal `cleanup_pending` contract or `finishStopAttempt` stop-authority retention (`hosted_cleanup_pending_test.go`, `stop_cleanup_pending_test.go`).
2. **Add host-neutral child-commit verification guard to shipped worker playbook(s):**
   - Identify the shipped worker playbook(s) governing delegated child implementer completion handling and add a concise, host-neutral guard requiring the worker to verify reported commit SHAs / expected diffs against actual worktree git state before accepting claimed completion or proceeding with dependent steps.
   - Keep wording downstream-first and mirror across `agents-plugin-wsflow/` packaging if required by `ai-docs/manuals/wsflow-mirroring.md`.
3. **Verification (on `w5090`):**
   - Add/update MCP unit tests verifying `exec.stop` maps `cleanup_pending` to a non-error stopping response while genuine stop failures still return `isError: true`, and keeping `hosted_cleanup_pending_test.go` / `stop_cleanup_pending_test.go` green.
   - Run `go vet ./internal/mcp/... ./internal/execjob/... ./internal/wsholdergo/...` and `go test -race ./internal/mcp/... ./internal/execjob/... ./internal/wsholdergo/...` on `w5090`, plus playbook and `wsflow` mirroring contract tests.
