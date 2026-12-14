---
title: "원격 exec.locked 빈 sync_dirs 무음 실행 방지 및 동기화 생략 경고"
---

# Fail-Closed Guard for Explicit `sync_mode` with Empty `sync_dirs` and Implicit Empty-Sync Notice

## Background

During `v0.55.8` pre-cut validation on `w5090`, `ship-handler` acquired a reused pooled worktree (`ascend-exhaust-enactment`, `reused: true`) and invoked `ws/exec.locked(profile: "w5090", sync_mode: "incremental", cwd: "agents-plugin-tool", ...)` omitting `sync_dirs`. Because `sync_dirs` was omitted, every layer (MCP `lockedLaunchSpec`, `execjob`, `ws-mcp lock`, `prepareLockRemote`, and `wslockremote` tar `PushSync`) treated the empty directory list as a legal no-op: zero files were transferred and zero per-directory delete diffs ran. Meanwhile, `WorktreeKey` derives from the pooled worktree's stable basename and absolute path, and remote incremental directories survive across leases until TTL prune (`prune_ttl_hours` default 168h). As a result, the remote job silently built and tested stale files from a previous lease (72 frontend bundles instead of 74) with no error and no warning.

The root cause is that omitting `sync_dirs` performs an empty no-op sync even when the caller explicitly requested a sync mode (`incremental` or `ephemeral`), and provides no diagnostic notice when `sync_mode` is omitted on a remote run that reuses an existing remote workspace.

## Decisions

- `(3830)=a` (confirmed 2026-12-14):
  1. When `sync_mode` (`incremental` or `ephemeral`) is explicitly provided on a remote `run`-mode `ws/exec.locked` (or `ws-mcp lock --sync-mode`) call while `sync_dirs` / `--sync` is omitted or empty, **reject the call with an actionable validation error** before lock acquisition or remote execution (explaining that explicit `sync_mode` requires at least one `sync_dirs` entry and that empty `sync_dirs` would sync nothing against potentially stale remote workspace state).
  2. When `sync_mode` is omitted and `sync_dirs` is omitted/empty on a remote `run`-mode call, **continue accepting the call** for backward compatibility with slot-governance-only callers, and emit a **prominent diagnostic notice** stating that no directories are synced and the existing remote workspace is reused as-is.
- `Rejected:`
  - Defaulting omitted `sync_dirs` to `["."]` — would silently multiply sync volume and change semantics across large repositories.
  - Rejecting all empty-`sync_dirs` remote `exec.locked` runs regardless of whether `sync_mode` was specified (`(3830)` option b) — would break callers intentionally using `exec.locked(profile)` purely for remote slot governance without file sync.
  - Emitting warnings only without rejecting explicit `sync_mode` + empty `sync_dirs` (`(3830)` option c) — leaves the highest-risk silent stale-build trap unblocked.

## Constraints

- **Implementation convention manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Untouched surfaces:**
  - Unlocked remote inspection tools (`ws/exec.shell`, `ws/exec.run` with `profile`) intentionally run without syncing against an existing remote workspace and must remain unchanged.
  - `mode: "hold"` and read-only authority modes already forbid `sync_dirs` and `sync_mode`; preserve existing validation error precedence (verify against `agents-plugin-tool/internal/mcp/server_exec_locked_test.go`).
  - Remote workspace invalidation or cleanup on `ws/worktree.acquire` reuse is explicitly out of scope for this ticket.
- **Caller inventory (verified 2026-12-14):**
  - Zero live callers in `agents-plugin-wsflow/`, `scripts/`, `agents-plugin-tool/frontend/src/`, or `ai-docs/manuals/` invoke `sync_mode` without `sync_dirs`.
  - Two archived historical docs (`ai-docs/.plans/2026-12/12-1225-fix-board-json-noop-retry.md`, `ai-docs/tickets/.done/261212-feat-ws-mcp-dashboard-two-process-consolidation.md`) mention the old shape and are not live callers.

## Open Decision Queue

Last ID: (3833)

- `(3831) [open] [policy]` Settle the compatibility tier and target release branch for rejecting explicit `sync_mode` with empty `sync_dirs`.
  - Context: The implicit-empty-sync diagnostic notice is T0 additive. Strictly refusing explicit `sync_mode` with omitted/empty `sync_dirs` rejects a previously accepted argument combination on `ws/exec.locked` and `ws-mcp lock`: under `ai-docs/manuals/release-compatibility.md` (`:65, :83-88, :93-97`), tightening validation without an alias grades as T3 (minor bump on `track/0.56` + explicit owner approval), unless the owner approves a bug-fix exception because the empty shape was never documented as supported (`agents-plugin-wsflow/rsrc/exec-locked-setup.md` defines `incremental` as transferring changes) and zero live repo callers use it.
  - Options:
    - `a`: Land on `develop` (`0.55.x` patch) with an explicit Owner bug-fix exception recorded in `## Decisions` (zero live callers rely on the broken shape; eliminates a severe silent stale-build trap immediately).
    - `b`: Classify as a T3 compatibility boundary and isolate implementation on `track/0.56` for the next minor bump.
    - `c`: Split into two steps — ship the T0 diagnostic notice on `develop` (`0.55.x`) now, and isolate the strict explicit-`sync_mode` refusal as T3 on `track/0.56`.
  - Recommendation: `a` — no documented or live caller relies on specifying `sync_mode` without `sync_dirs`; shipping the fail-closed fix on `develop` immediately protects releases and agents without breaking valid workflows.
- `(3832) [open] [technical]` Enforce the explicit `sync_mode` + empty `sync_dirs` refusal at both `lockedLaunchSpec` (`internal/mcp/server_exec_locked.go`) and `prepareLockRemote` (`cmd/ws-mcp/lock_remote_controller_options.go`), leaving worker-side `ValidateStart` unchanged, over MCP-only or worker-side enforcement — dual entry-point validation gives synchronous agent-facing errors before lock acquisition and keeps CLI `ws-mcp lock` parity without adding wire-protocol refusals for older controllers. Update existing permissive test fixtures in `cmd/ws-mcp/lock_remote_controller_protocol_test.go` and `internal/execjob/hosted_lock_remote_test.go` (if `execjob` mirrors the check).
- `(3833) [open] [announced]` Ticket placement and promotion workflow: cited from `AGENTS.md` (`## Ticket System` and `### Delegation Gate`) — create in `todo/` now with this Open Decision Queue; once `(3831)` is answered and `(3832)`–`(3833)` are acknowledged, settle decisions, remove `## Open Decision Queue`, and promote to `ready/` via `ticket-handler`.

## Phases

### Phase 1: Fail-closed explicit `sync_mode` guard and implicit empty-sync notice

1. **Explicit `sync_mode` + empty `sync_dirs` refusal:**
   - Reject remote `run`-mode invocations where `sync_mode` (`--sync-mode`) is explicitly set and `sync_dirs` (`--sync`) is omitted or empty, returning a clear, actionable error before lock acquisition and before remote execution.
   - Preserve existing error precedence for `mode: "hold"`, read-only authority restrictions, missing `profile`, and invalid `sync_mode` values.
2. **Implicit empty-sync diagnostic notice:**
   - When a remote `run`-mode invocation omits both `sync_mode` and `sync_dirs`, continue executing normally and emit a clear diagnostic notice (surfaced to the caller / job output) stating that no `sync_dirs` were specified and the job is running against the existing remote workspace without syncing.
3. **Documentation and tests:**
   - Update affected Go test fixtures (`lock_remote_controller_protocol_test.go`, `hosted_lock_remote_test.go` if applicable) and add dedicated unit tests covering:
     - Explicit `sync_mode: "incremental"` and `"ephemeral"` with omitted/empty `sync_dirs` rejected at MCP and controller layers.
     - Explicit `sync_mode` with non-empty `sync_dirs` still accepted.
     - Omitted `sync_mode` + omitted `sync_dirs` still accepted with the diagnostic notice emitted.
     - Existing `hold` / read-only / invalid-value error precedence preserved.
   - Verify via `go vet ./...` and targeted `go test -race` on `w5090` covering `./internal/mcp`, `./internal/execjob`, and `./cmd/ws-mcp`.
