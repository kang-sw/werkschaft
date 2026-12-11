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
- **Auto-promotion surfacing via existing `ControlNotice` chain only (`(3534)=a`):** Surface auto-promotion through the existing `ControlNotice` -> `lock_notice:` response line / stderr / wake notice only (e.g., `sync_mode promoted: incremental -> ephemeral (concurrent workspace job active)`) with zero MCP schema or dashboard UI change.
  - Rejected: `(3534)=b` additive `effective_sync_mode` field in `formatHostedLock`, `LockWakeBody`, and Locks window badges.
- **Remote-worker-side atomic per-workspace `flock` claim (`(3535)=ok`):** Use remote-worker-side non-blocking `TryLock` on a per-workspace marker file under `<RemoteRoot>/Projects/<Project>/.ws-prune/<WorktreeKey>__<Lane>.inuse.lock` so multi-host and CLI callers targeting the same remote root share one atomic claim keyed by the resolved remote directory without wslock ticket-tie races (`internal/wslock/lock.go`), with OS flock release on worker exit or crash.
  - Rejected: client-side local flock or wslock snapshot inspection.
- **Acquire workspace claim after wslock slot admission (`(3536)=ok`):** Acquire `TryLock` in `BeforeRun` right after slot admission (holding it until after fetch completes) rather than at worker startup before queueing, so waiting jobs do not pin the incremental directory while idle; on `TryLock` contention, allocate `.ws-ephemeral/<WorktreeKey>__<Lane>__<rand>` on demand and defer `removeRemoteEphemeral`.
  - Rejected: acquiring the claim before slot admission.
- **Propagate additive `effective_sync_mode: "ephemeral"` on `syncing` control state frame (`(3537)=ok`):** Include an additive optional `effective_sync_mode` field on the `syncing` control state frame so controller `syncPlan.SyncMode` and external sync driver `WS_SYNC_MODE` (`internal/wslockremote/sync_sftp.go`, `internal/wslockremote/syncdriver.go`) match the promoted ephemeral directory while older controllers ignore unknown JSON fields (`internal/wslockremote/control.go`).
  - Rejected: leaving controller `syncPlan.SyncMode` as `"incremental"` while `RemoteWorkdir` points to an ephemeral directory.
- **Reuse existing ephemeral prune shielding and exclude claim lock files under `.ws-prune/` (`(3538)=ok`):** Keep `remoteWorkspaceTouch`, live-set workspace-identity shielding, and 24h crash TTL while storing claim lock files under `.ws-prune/` excluded from workspace deletion and size accounting so it remains compatible with `261209-feat-exec-locked-remote-storage-watermark-lru-and-df-guard`.
  - Rejected: introducing a separate claim GC sweep.
- **Compatibility tier T0 transparent and full `incremental` scope (`(3539)=ok`):** Tier `T0` per `ai-docs/manuals/release-compatibility.md` (no MCP tool schema change; additive `effective_sync_mode` on `syncing` frame is ignored by older controllers at `internal/wslockremote/control.go`; older remote workers continue existing behavior). Applies to both default and explicit `incremental` requests across 2nd, 3rd, … concurrent jobs; explicit `sync_mode: "ephemeral"` bypasses the incremental claim entirely.

## Constraints

- **Required manuals (from `AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- **Out-of-scope modes:** `mode: "hold"` and `probe` continue to reject `sync_mode`/sync/fetch, and read-only sessions continue to reject `sync_dirs`.
- **Verification environment:** Routine Go tests run remotely on `w5090` via `ws/exec.locked(profile: "w5090", ...)` (never routine local `go test` on Windows under AhnLab V3).

## Phases

### Phase 1: Concurrent incremental workspace claim, on-demand ephemeral promotion, and tests

Prevent concurrent same-worktree remote `incremental` jobs from sharing `<RemoteRoot>/Projects/<Project>/<WorktreeKey>__<Lane>`:
1. **Remote-worker claim & on-demand ephemeral promotion (`cmd/ws-mcp/`):** In `BeforeRun` right after wslock slot admission, attempt non-blocking `TryLock` on `<RemoteRoot>/Projects/<Project>/.ws-prune/<WorktreeKey>__<Lane>.inuse.lock` for default or explicit `incremental` requests (skipping the claim for explicit `ephemeral`). Hold the claim until fetch completes. On contention, allocate `.ws-ephemeral/<WorktreeKey>__<Lane>__<rand>` on demand, defer `removeRemoteEphemeral`, emit a `ControlNotice` (`sync_mode promoted: incremental -> ephemeral (concurrent workspace job active)`), and send additive `effective_sync_mode: "ephemeral"` on the `syncing` control state frame.
2. **Controller & prune integration (`internal/wslockremote/`):** Update the controller to apply additive `effective_sync_mode` from the `syncing` frame to `syncPlan.SyncMode` and `WS_SYNC_MODE`, preserve `remoteWorkspaceTouch` / live-set shielding / 24h crash TTL, and ensure `.ws-prune/*.inuse.lock` claim files are excluded from workspace deletion and size accounting.
3. **Tests:** Verify single incremental reuse, 2–3 concurrent incremental jobs getting disjoint ephemeral directories with post-fetch cleanup, explicit ephemeral bypass, crash/cancel claim release, and prune coexistence.

Verification expectations:
- Unit and integration tests under `agents-plugin-tool/cmd/ws-mcp/` and `agents-plugin-tool/internal/wslockremote/` proving:
  1. Single `incremental` job acquires and uses `<WorktreeKey>__<Lane>` as before and releases the claim cleanly on completion.
  2. Two (and three) concurrent same-worktree `incremental` jobs run concurrently without sharing a remote directory: the first uses incremental, incoming overlapping jobs are promoted to disjoint `.ws-ephemeral/<WorktreeKey>__<Lane>__<rand>` directories, and promoted directories are cleaned up after fetch completes.
  3. Explicit `sync_mode: "ephemeral"` never acquires or blocks the incremental claim.
  4. Crash/early-cancel of an incremental holder releases the claim so the next job reuses incremental cleanly.
  5. Remote prune tests confirm claim files under `.ws-prune/` do not interfere with prune sweeps or crash-TTL reclamation.
- Remote verification via `w5090` (`go test -race -count=1 ./cmd/ws-mcp/... ./internal/wslockremote/... ./internal/mcp/...`).
