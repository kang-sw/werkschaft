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
- `(3831)=a` (confirmed 2026-12-14): **Compatibility tier & target branch** — land on `develop` (`0.55.x` patch) under an explicit Owner bug-fix exception rather than isolating on `track/0.56`.
  - The implicit-empty-sync diagnostic notice is T0 additive (old binaries ignore or omit it with no data impact).
  - Strictly rejecting explicit `sync_mode` with omitted/empty `sync_dirs` tightens argument validation at entry points (`agents-plugin-tool/internal/mcp/server_exec_locked.go` and `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller_options.go`) with zero on-disk format or worker wire-protocol change; under `ai-docs/manuals/release-compatibility.md` (`:65, :83-88, :93-97`) tightening validation without an alias normally grades as T3, so this ships on `develop` via explicit Owner bug-fix exception because `agents-plugin-wsflow/rsrc/exec-locked-setup.md` never documented empty `sync_dirs` with explicit `sync_mode` as supported and zero live callers use that shape.
- `(3832)=ok` (confirmed 2026-12-14): Enforce the explicit `sync_mode` + empty `sync_dirs` refusal at **both** `lockedLaunchSpec` (`agents-plugin-tool/internal/mcp/server_exec_locked.go`) and `prepareLockRemote` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_controller_options.go`), leaving worker-side `ValidateStart` unchanged. This yields synchronous agent-facing errors before lock acquisition and preserves CLI `ws-mcp lock` parity without introducing wire-protocol refusals for older controllers. Update affected permissive test fixtures (`cmd/ws-mcp/lock_remote_controller_protocol_test.go`, and `internal/execjob/hosted_lock_remote_test.go` if `execjob` mirrors the check).
- `(3833)=ok` (confirmed 2026-12-14): Ticket workflow — drafted in `todo/`, settled via Open Decision Queue, and promoted to `ready/` through `ticket-handler`.
- `Rejected:`
  - Defaulting omitted `sync_dirs` to `["."]` — would silently multiply sync volume and change semantics across large repositories.
  - Rejecting all empty-`sync_dirs` remote `exec.locked` runs regardless of whether `sync_mode` was specified (`(3830)` option b) — would break callers intentionally using `exec.locked(profile)` purely for remote slot governance without file sync.
  - Emitting warnings only without rejecting explicit `sync_mode` + empty `sync_dirs` (`(3830)` option c) — leaves the highest-risk silent stale-build trap unblocked.
  - Classifying the refusal as a T3 boundary on `track/0.56` (`(3831)` option b) or splitting notice (`0.55.x`) from refusal (`track/0.56`, `(3831)` option c) — unnecessary delay for an undocumented silent stale-build bug with zero live callers.
  - MCP-only validation or worker-side `ValidateStart` enforcement (`(3832)` alternatives) — MCP-only breaks CLI `ws-mcp lock` parity, while worker-side enforcement adds wire-protocol refusals for older controllers and fails only after lock acquisition.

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
