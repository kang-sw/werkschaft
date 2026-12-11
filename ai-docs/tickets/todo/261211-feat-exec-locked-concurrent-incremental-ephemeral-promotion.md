---
title: "exec.locked 동일 워크트리 동시 incremental 잡의 ephemeral 자동 승격"
related:
  261209-feat-exec-locked-remote-storage-watermark-lru-and-df-guard: sibling remote-storage prune, watermark LRU, and candidate accounting contract
  261209-feat-locks-remote-declared-lanes-and-lane-visual-separation: sibling remote lane capacity and Locks window visibility
  261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune: established remote sync_mode ephemeral layout, cleanup, and 24h crash TTL prune
---

# Auto-Promote Concurrent Same-Worktree `exec.locked` Incremental Jobs to Ephemeral

## Background

Every `ws/exec.locked` remote job gets its own UUID lock domain and its own SSH worker process (`agents-plugin-tool/internal/execjob/hosted_lock.go`, `agents-plugin-tool/cmd/ws-mcp/lock_remote_tunnel.go`), while `sync_mode: "incremental"` maps every job from the same `(project, WorktreeKey, lane)` to a single shared remote directory `<RemoteRoot>/Projects/<Project>/<WorktreeKey>__<Lane>` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go`).

Because remote lanes admit multiple concurrent slots (e.g., elastic capacity >= 2) and rsync runs with `--delete*` (`agents-plugin-tool/internal/wslockremote/rsync_argv.go`), two concurrent `incremental` jobs from the same worktree (such as a long test gate and a parallel fix/verify run) execute rsync and payload commands against the exact same remote workspace directory, overwriting or deleting each other's in-flight files.

## Decisions

- **Concurrent same-worktree `incremental` auto-promotion (`(3530)=b`):** When a remote `exec.locked` job using `sync_mode: "incremental"` enters a workspace already occupied by another active job for the same remote incremental directory, automatically promote the incoming job to an isolated `sync_mode: "ephemeral"` directory instead of racing on the shared directory.
  - Rejected: `(3530)=a` per-workspace serialization lock blocking the 2nd job; `(3530)=c` per-slot incremental directory replication (`<WorktreeKey>__<Lane>__slotN`, multiplies build-cache footprint by slot count); `(3530)=d` hard error refusing concurrent incremental requests.

## Constraints

- **Required manuals (from `AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- **Out-of-scope modes:** `mode: "hold"` and `probe` continue to reject `sync_mode`/sync/fetch, and read-only sessions continue to reject `sync_dirs`.
- **Verification environment:** Routine Go tests run remotely on `w5090` via `ws/exec.locked(profile: "w5090", ...)` (never routine local `go test` on Windows under AhnLab V3).

## Open Decision Queue

Last ID: (3539)

- (3534) [open] [policy] Auto-promotion surfacing to callers and dashboard UI
  - Context: Today `formatHostedLock` (`internal/mcp/server_exec_locked.go`) and `LockWakeBody` (`internal/wsdashboard/lock_wake.go`) carry `lock_notice` / `Notice` via the existing `ControlNotice` -> stderr -> wake chain, and neither exposes a dedicated `sync_mode` field.
  - Option a: Surface auto-promotion through the existing `ControlNotice` -> `lock_notice:` response line / stderr / wake notice only (zero MCP schema or dashboard UI change).
  - Option b: Add an additive `effective_sync_mode` field to `formatHostedLock`, `LockWakeBody`, and Locks window job badges (T0/T1 additive; expands dashboard UI scope).
  - Recommendation: a — callers and logs immediately see why a job ran in ephemeral mode (e.g., `sync_mode promoted: incremental -> ephemeral (concurrent workspace job active)`) with zero schema or UI churn.

- (3535) [open] [technical] Remote-worker-side atomic per-workspace flock claim over client-side flock or wslock snapshot inspection
  - Remote-worker-side non-blocking `TryLock` on a per-workspace marker file under `<RemoteRoot>/Projects/<Project>/.ws-prune/<WorktreeKey>__<Lane>.inuse.lock` over client-side local flock or wslock snapshot inspection — covers multi-host and CLI callers targeting the same remote root without wslock ticket-tie races (`internal/wslock/lock.go`), keys by the actual resolved remote directory, and relies on OS flock release on worker exit or crash.

- (3536) [open] [technical] Acquire the incremental workspace claim after wslock slot admission (in `BeforeRun` before `syncing`) over acquiring before queueing
  - Acquire `TryLock` in `BeforeRun` right after slot admission (holding it until after fetch completes) over acquiring at worker startup before slot admission — prevents long-queued waiting jobs from pinning the incremental directory while idle; when `TryLock` fails, allocate `.ws-ephemeral/<WorktreeKey>__<Lane>__<rand>` on demand and defer `removeRemoteEphemeral`.

- (3537) [open] [technical] Propagate `effective_sync_mode: "ephemeral"` on the `syncing` control state frame so controller `syncPlan.SyncMode` and `WS_SYNC_MODE` match
  - Additive optional `effective_sync_mode` field on the `syncing` state frame over leaving controller `syncPlan.SyncMode` as `"incremental"` while `RemoteWorkdir` points to an ephemeral directory — keeps SFTP full-pack (`internal/wslockremote/sync_sftp.go`) and external sync driver `WS_SYNC_MODE` (`internal/wslockremote/syncdriver.go`) consistent while older controllers ignore unknown JSON fields (`internal/wslockremote/control.go`).

- (3538) [open] [technical] Reuse existing ephemeral prune shielding, 24h crash TTL, and last-use touch while excluding claim lock files from workspace deletion and size accounting
  - Keep `remoteWorkspaceTouch` and live-set workspace-identity shielding, and store claim lock files under `.ws-prune/` excluded from workspace deletion and size accounting over introducing a separate claim GC sweep — stays compatible with `261209-feat-exec-locked-remote-storage-watermark-lru-and-df-guard`.

- (3539) [open] [announced] Compatibility tier T0 transparent, scope covering both default and explicit `incremental` requests (2nd, 3rd, ... concurrent jobs), with explicit `ephemeral` untouched
  - Cited `ai-docs/manuals/release-compatibility.md` and Owner `(3530)=b`: no MCP tool schema change (`sync_mode` already exists), worker promotion reuses existing `.ws-ephemeral` + `WorkDir` + `ControlNotice`, older controllers ignore additive `effective_sync_mode` (`internal/wslockremote/control.go`), and older remote workers simply continue existing behavior; explicit `sync_mode: "ephemeral"` bypasses the incremental claim entirely.

## Phases

### Phase 1: Concurrent incremental workspace claim, on-demand ephemeral promotion, and tests

Prevent concurrent same-worktree remote `incremental` jobs from sharing `<RemoteRoot>/Projects/<Project>/<WorktreeKey>__<Lane>` by promoting incoming overlapping jobs to isolated `ephemeral` directories once the Open Decision Queue items `(3534)`–`(3539)` are settled.

Verification expectations:
- Unit and integration tests under `agents-plugin-tool/cmd/ws-mcp/` and `agents-plugin-tool/internal/wslockremote/` proving:
  1. Single `incremental` job acquires and uses `<WorktreeKey>__<Lane>` as before and releases the claim cleanly on completion.
  2. Two (and three) concurrent same-worktree `incremental` jobs run concurrently without sharing a remote directory: the first uses incremental, incoming overlapping jobs are promoted to disjoint `.ws-ephemeral/<WorktreeKey>__<Lane>__<rand>` directories, and promoted directories are cleaned up after fetch completes.
  3. Explicit `sync_mode: "ephemeral"` never acquires or blocks the incremental claim.
  4. Crash/early-cancel of an incremental holder releases the claim so the next job reuses incremental cleanly.
  5. Remote prune tests confirm claim files under `.ws-prune/` do not interfere with prune sweeps or crash-TTL reclamation.
- Remote verification via `w5090` (`go test -race -count=1 ./cmd/ws-mcp/... ./internal/wslockremote/... ./internal/mcp/...`).
