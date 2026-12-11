---
title: "exec.locked 동일 워크트리 동시 incremental 잡의 ephemeral 자동 승격"
related:
  261209-feat-exec-locked-remote-storage-watermark-lru-and-df-guard: sibling remote-storage prune, watermark LRU, and candidate accounting contract
  261209-feat-locks-remote-declared-lanes-and-lane-visual-separation: sibling remote lane capacity and Locks window visibility
  261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune: established remote sync_mode ephemeral layout, cleanup, and 24h crash TTL prune
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 8f4b302debe50244
sage-review-design-reviewed: 8f4b302debe50244
completed: 2026-12-11
---

# Auto-Promote Concurrent Same-Worktree `exec.locked` Incremental Jobs to Ephemeral

## Background

Every `ws/exec.locked` remote job gets its own UUID lock domain and its own SSH worker process (`agents-plugin-tool/internal/execjob/hosted_lock.go`, `agents-plugin-tool/cmd/ws-mcp/lock_remote_tunnel.go`), while `sync_mode: "incremental"` maps every job from the same `(project, WorktreeKey, lane)` to a single shared remote directory `<RemoteRoot>/Projects/<Project>/<WorktreeKey>__<Lane>` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_layout.go`).

Because remote lanes admit multiple concurrent slots (e.g., elastic capacity >= 2) and rsync runs with `--delete*` (`agents-plugin-tool/internal/wslockremote/sync_rsync.go#L80`), two concurrent `incremental` jobs from the same worktree (such as a long test gate and a parallel fix/verify run) execute rsync and payload commands against the exact same remote workspace directory, overwriting or deleting each other's in-flight files.

## Decisions

- **Concurrent same-worktree `incremental` auto-promotion (`(3530)=b`):** When a remote `exec.locked` job using `sync_mode: "incremental"` enters a workspace already occupied by another active job for the same remote incremental directory, automatically promote the incoming job to an isolated `sync_mode: "ephemeral"` directory instead of racing on the shared directory.
  - Rejected: `(3530)=a` per-workspace serialization lock blocking the 2nd job; `(3530)=c` per-slot incremental directory replication (`<WorktreeKey>__<Lane>__slotN`, multiplies build-cache footprint by slot count); `(3530)=d` hard error refusing concurrent incremental requests.
- **Auto-promotion surfacing via existing `ControlNotice` chain only (`(3534)=a`):** Surface auto-promotion through the existing `ControlNotice` -> `lock_notice:` response line / stderr / wake notice only (e.g., `sync_mode promoted: incremental -> ephemeral (concurrent workspace job active)`) with zero MCP schema or dashboard UI change.
  - Rejected: `(3534)=b` additive `effective_sync_mode` field in `formatHostedLock`, `LockWakeBody`, and Locks window badges.
- **Remote-worker-side atomic per-workspace `flock` claim (`(3535)=ok`):** Use remote-worker-side non-blocking `TryLock` on a per-workspace marker file under `<RemoteRoot>/Projects/<Project>/.ws-prune/<WorktreeKey>__<Lane>.inuse.lock` so multi-host and CLI callers targeting the same remote root share one atomic claim keyed by the resolved remote directory without wslock ticket-tie races (`internal/wslock/lock.go`), with OS flock release on worker exit or crash.
  - Rejected: client-side local flock or wslock snapshot inspection.
- **Acquire workspace claim after wslock slot admission (`(3536)=ok`):** Acquire `TryLock` in `BeforeRun` right after slot admission (holding it until after fetch completes) rather than at worker startup before queueing, so waiting jobs do not pin the incremental directory while idle; on `TryLock` contention, allocate `.ws-ephemeral/<WorktreeKey>__<Lane>__<rand>` on demand and defer `removeRemoteEphemeral`.
  - Rejected: acquiring the claim before slot admission.
- **Propagate additive `effective_sync_mode: "ephemeral"` on `syncing` control state frame (`(3537)=ok`):** Include an additive optional `effective_sync_mode` field on the `syncing` control state frame so controller `syncPlan.SyncMode` and external sync driver `WS_SYNC_MODE` (`internal/wslockremote/sync_sftp.go`, `internal/wslockremote/syncdriver.go`) match the promoted ephemeral directory while older controllers ignore unknown JSON fields (`agents-plugin-tool/internal/wslockremote/mux.go#L231-L236`).
  - Rejected: leaving controller `syncPlan.SyncMode` as `"incremental"` while `RemoteWorkdir` points to an ephemeral directory.
- **Reuse existing ephemeral prune shielding and exclude claim lock files under `.ws-prune/` (`(3538)=ok`):** Keep `remoteWorkspaceTouch`, live-set workspace-identity shielding, and 24h crash TTL while storing claim lock files under `.ws-prune/` excluded from workspace deletion and size accounting so it remains compatible with `261209-feat-exec-locked-remote-storage-watermark-lru-and-df-guard`.
  - Rejected: introducing a separate claim GC sweep.
- **Late-bind the promoted workdir through the start-gate payload (`(3553)`, technical, auto-confirmed from design review):** The payload supervisor is spawned before slot admission with `work` already baked into `remoteEnv` (`WS_SYS_LOCK_WORK_DIR`), `cwd`, `argvPayload` (`lock-remote-payload <work> <cwd>`), `newRemoteRun` (`r.work`), the `session.prepare` closure, and `opts.Cwd`/`opts.Env`/`opts.Payload` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_worker.go`; `runLockControllerCore` waits for `gate.Started()` before `AcquireWithOptions` and opens the gate after `hooks.BeforeRun`, `agents-plugin-tool/cmd/ws-mcp/lock.go`). Carry the promoted workdir/cwd as an additive override on the private controller-to-supervisor `wslock.StartGatePayload` (`agents-plugin-tool/internal/wslock/supervisor.go`, already used for the final slot environment per dc0a24847), applied by the `lock-remote-payload` adapter and payload-side link/cwd/env preparation when the gate opens; resolve the promoted directory through `remoteLayout` (single workspace resolver per a6f0c86fe); update `r.work` before `r.window(ctx, "syncing", ...)` and register the promoted-directory cleanup there.
  - Rejected: re-spawning the supervisor after admission - discards the pre-started supervisor/start-gate handshake that exists precisely so payload launch after admission is bounded; resolving the claim before admission - contradicts `(3536)`. Both endpoints are the same remote binary, so the private gate payload field carries no cross-version surface.
- **Claim lifetime covers the payload domain via an inheritable payload lock (`(3551)`, technical, auto-confirmed from delta design review):** The `(3535)` worker claim is a worker-only flock (Go opens files `O_CLOEXEC`), released by the OS the moment the worker dies, while on Linux the supervisor runs with `Setsid` and `Pdeathsig = SIGKILL` (`agents-plugin-tool/internal/wslock/domain_unix.go`, `domain_linux.go`): worker death SIGKILLs only the supervisor, and re-parented payload descendants keep writing the shared directory. So a non-promoted job's post-gate `lock-remote-payload` adapter also takes an exclusive flock on `<RemoteRoot>/Projects/<Project>/.ws-prune/<WorktreeKey>__<Lane>.inuse.payload.lock` opened without `O_CLOEXEC`, so every payload descendant inherits it and it is released only when the last payload process exits. An incoming `incremental` job counts as uncontended only when its `BeforeRun` `TryLock` acquires both the worker claim and the payload lock (releasing its probe of the payload lock before opening the gate, while still holding the worker claim, so its own adapter can take it); otherwise it is promoted and immediately releases whichever of the two locks it did acquire. The adapter re-acquires the payload lock with non-blocking `TryLock` and fails the payload on contention (covering a worker death between gate open and re-acquire, when another job could take both locks), never waiting for it. The inheritance argument is Unix flock semantics; on Windows remotes `LockFileEx` locks are not inherited, so there the guarantee rests on the wslock domain Job object's `KILL_ON_JOB_CLOSE` containment (`agents-plugin-tool/internal/wslock/domain_windows.go`, `qos_windows.go`), which verification item 4 must cover on the Windows path.
  - Rejected: relying on `lock-supervisor` parent-death fencing - it cannot fence orphaned payload descendants; holding only the worker claim - lets a new job reuse the shared directory under an orphaned payload.
- **`job_breakaway` incremental runs on Windows remotes always promote (`(3552)`, technical, auto-confirmed from delta design review):** `job_breakaway: true` reaches the remote worker run path (`agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_run.go`) and sets `BREAKAWAY_OK` (`agents-plugin-tool/internal/wslock/qos_windows.go`), so breakaway descendants escape `KILL_ON_JOB_CLOSE` and the `(3551)` Windows guarantee; on a Windows remote, an `incremental` job with `job_breakaway` therefore never takes the incremental claim and is always promoted to an ephemeral directory (with the same `ControlNotice` and `effective_sync_mode`), so a surviving breakaway orphan can only write its own throwaway directory.
  - Rejected: accepting the limitation - leaves the shared incremental directory exposed to exactly the orphan-write race this ticket closes.
- **Compatibility tier T0 transparent and full `incremental` scope (`(3539)=ok`):** Tier `T0` per `ai-docs/manuals/release-compatibility.md` (no MCP tool schema change; additive `effective_sync_mode` on `syncing` frame is ignored by older controllers at `agents-plugin-tool/internal/wslockremote/mux.go#L231-L236`; older remote workers continue existing behavior). Applies to both default and explicit `incremental` requests across 2nd, 3rd, … concurrent jobs; explicit `sync_mode: "ephemeral"` bypasses the incremental claim entirely.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Required manuals (from `AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- **Out-of-scope modes:** `mode: "hold"` and `probe` continue to reject `sync_mode`/sync/fetch, and read-only sessions continue to reject `sync_dirs`.
- **Verification environment:** Routine Go tests run remotely on `w5090` via `ws/exec.locked(profile: "w5090", ...)` (never routine local `go test` on Windows under AhnLab V3).

## Prior Decisions

- 261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune (2026-12-08, commit): "Cleanup runs after joined remoteRun transfers and fetch, using confined RemoveAll and empty-parent-only removal; cleanup failures are notices and preserve the payload result." — bearing: constrains
- a6f0c86fe (2026-12-08, commit): "remoteLayout remains the single workspace resolver for B3." — bearing: constrains
- b9e569ab0 (2026-12-07, commit): "Use asynchronous ServeOpen dispatch only inside the sync/fetch windows; seal each window before joining active transfers, including cancellation, so no transfer can mutate the workspace after Release." — bearing: constrains
- dc0a24847 (2026-12-08, commit): "Forward asynchronous QoS notices serially to diagnostics, hooks, and merged wakes; pass final slot environment and resolved nice over the bounded start gate." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/cmd/ws-mcp/lock_remote_worker.go, lock_remote_worker_run.go, lock_remote_controller.go, lock.go; agents-plugin-tool/internal/wslockremote/control.go; agents-plugin-tool/internal/wslock/supervisor.go |
| scope.surface | cross-module | Control syncing frames cross controller/remote worker and SyncPlan driver boundaries |
| scope.new_public_symbol | yes | Planned exported Control field for effective_sync_mode |
| scope.new_type_contract | yes | Optional effective_sync_mode on syncing control frames; private workdir/cwd override on wslock.StartGatePayload |
| scope.test_surface | existing | agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_flow_test.go, lock_remote_worker_stop_test.go, lock_remote_prune_test.go; agents-plugin-tool/internal/wslockremote/syncdriver_test.go |
| complexity.reuse_points | confirmed | remoteLayout, removeRemoteEphemeral, remoteRun.hooks BeforeRun/AfterFence; flock.TryLock already used by lock_remote_prune.go#L250-L251 |
| complexity.side_effect_risk | high | Concurrent remote sync and recursive cleanup can mutate another active job's workspace |
| risk.correctness | high | Claim lifetime must cover sync, payload fencing, joined transfers and fetch across cancellation |
| risk.fit | moderate | On-demand layout must update workdir, environment and controller SyncPlan consistently with existing prune admission |
| risk.test | high | Requires deterministic overlapping workers, crash release and prune interleavings beyond existing explicit-ephemeral coverage |
| risk.security_or_contract | high | Cross-version control frames, external WS_SYNC_MODE hooks and confined cleanup share the promoted path |

## Phases

### Phase 1: Concurrent incremental workspace claim, on-demand ephemeral promotion, and tests

Prevent concurrent same-worktree remote `incremental` jobs from sharing `<RemoteRoot>/Projects/<Project>/<WorktreeKey>__<Lane>`:
1. **Remote-worker claim & on-demand ephemeral promotion (`cmd/ws-mcp/`, `internal/wslock/`):** In `BeforeRun` right after wslock slot admission, attempt non-blocking `TryLock` on `<RemoteRoot>/Projects/<Project>/.ws-prune/<WorktreeKey>__<Lane>.inuse.lock` for default or explicit `incremental` requests (skipping the claim for explicit `ephemeral`). Also `TryLock` the payload lock `.ws-prune/<WorktreeKey>__<Lane>.inuse.payload.lock` and treat the workspace as uncontended only when both locks are acquired (Decision `(3551)`); for a non-promoted job, the `lock-remote-payload` adapter re-acquires the payload lock without `O_CLOEXEC` after the gate opens so payload descendants inherit it. Open both lock files with the same `remotePruneConfined`/Lstat confinement checks `remoteWorkspaceTouch` applies to `.ws-prune`, creating `.ws-prune` when the startup touch failed only as a notice. Hold the claim until fetch completes. On contention, resolve `.ws-ephemeral/<WorktreeKey>__<Lane>__<rand>` through `remoteLayout`, update `r.work` before the `syncing` window, register `removeRemoteEphemeral` for the promoted directory there, deliver the promoted workdir/cwd to the already-spawned payload supervisor via the additive `wslock.StartGatePayload` override (Decision `(3553)`) so the payload's cwd, `WS_SYS_LOCK_WORK_DIR`, links, and executable resolution all use the promoted directory, emit a `ControlNotice` (`sync_mode promoted: incremental -> ephemeral (concurrent workspace job active)`), and send additive `effective_sync_mode: "ephemeral"` on the `syncing` control state frame (its `WorkDir` already carries the promoted path).
2. **Controller & prune integration (`cmd/ws-mcp/lock_remote_controller.go`, `internal/wslockremote/`):** The controller already sets `syncPlan.RemoteWorkdir` from the syncing frame's `WorkDir`; add only the application of additive `effective_sync_mode` (new optional field on `wslockremote.Control`) to `syncPlan.SyncMode` and `WS_SYNC_MODE`. Preserve `remoteWorkspaceTouch` / live-set shielding / 24h crash TTL. `.ws-prune/*.inuse.lock` / `*.inuse.payload.lock` files are already structurally outside prune scope (`remotePruneCandidates` collects only workspace-named and `.ws-ephemeral` child directories; no sweep unlinks `.ws-prune` entries, `agents-plugin-tool/cmd/ws-mcp/lock_remote_prune.go`, `lock_remote_prune_paths.go`); keep them excluded from workspace deletion and size accounting and lock that in with a regression test.
3. **Tests:** Verify single incremental reuse, 2–3 concurrent incremental jobs getting disjoint ephemeral directories with post-fetch cleanup, explicit ephemeral bypass, crash/cancel claim release, and prune coexistence.

Verification expectations:
- Unit and integration tests under `agents-plugin-tool/cmd/ws-mcp/` and `agents-plugin-tool/internal/wslockremote/` proving:
  1. Single `incremental` job acquires and uses `<WorktreeKey>__<Lane>` as before and releases the claim cleanly on completion.
  2. Two (and three) concurrent same-worktree `incremental` jobs run concurrently without sharing a remote directory: the first uses incremental, incoming overlapping jobs are promoted to disjoint `.ws-ephemeral/<WorktreeKey>__<Lane>__<rand>` directories, and promoted directories are cleaned up after fetch completes.
  3. Explicit `sync_mode: "ephemeral"` never acquires or blocks the incremental claim.
  4. Crash/early-cancel of an incremental holder releases the claim so the next job reuses incremental cleanly, and a crashed worker cannot let a new incremental job take the claim while an un-fenced payload of the dead worker can still write the shared directory (the inherited payload lock of Decision `(3551)` keeps the workspace contended while any orphaned payload descendant survives worker death, so the next job is promoted until that payload exits, then reuses incremental; a promoted job releases any lock it acquired; the adapter fails rather than waits on a contended payload lock; on the Windows path, Job-object `KILL_ON_JOB_CLOSE` leaves no orphaned payload writing the shared directory after worker death and a `job_breakaway` incremental job is always promoted per Decision `(3552)`, verified with Windows-only tests run locally via `ws/exec.locked(...)` under the Windows-only exception).
  5. Payload-side late binding: a promoted job's payload process runs with cwd and `WS_SYS_LOCK_WORK_DIR` inside the promoted ephemeral directory, never the shared incremental directory.
  6. Remote prune regression tests confirm claim and payload lock files under `.ws-prune/` do not interfere with prune sweeps or crash-TTL reclamation.
- Remote verification via `w5090` (`go test -race -count=1 ./cmd/ws-mcp/... ./internal/wslock/... ./internal/wslockremote/... ./internal/mcp/...`).

### Result (d2da520c06) - 2026-12-11

- **Landed:**
  - Spine `8819bca0df`: additive `wslockremote.Control.EffectiveSyncMode` (`effective_sync_mode`, syncing frame only, T0); `lockControllerHooks.StartPayload` mutates the `wslock.StartGatePayload` right before the gate opens; the controller applies only `ephemeral` to `syncPlan.SyncMode` / `WS_SYNC_MODE`; `remoteWorkspaceSidecar` factored out of `remoteWorkspaceTouch` (shared `.ws-prune` ensure + `remotePruneConfined` checks); claim contracts in `cmd/ws-mcp/lock_remote_claim.go`.
  - Implementation `152e55b887` (+ comment fix `a083fb3907`): non-blocking claim locks (Unix `flock` with `O_NOFOLLOW`, `O_CLOEXEC` except the adapter; Windows no-follow `CreateFile` + `LockFileEx`, reparse/non-regular refused). After the preSyncCheck guard and before the syncing window, the worker takes `.ws-prune/<WorktreeKey>__<Lane>.inuse.lock`, then probes `.inuse.payload.lock`; contention, claim I/O errors, or (on Windows) effective `job_breakaway` promote through `remoteLayout(ephemeral)`, update `r.work` under the run mutex, send the `ControlNotice`, and mark the syncing frame `effective_sync_mode: "ephemeral"`. The probe is released right before the gate opens; the claim is released and the promoted dir removed in a worker defer that runs after session close and fetch. The promoted workdir/cwd is late-bound through start-gate env (`WS_SYS_LOCK_WORK_DIR` plus private `WS_LOCK_REMOTE_PAYLOAD_ROOT` / `_CWD`); an unpromoted job's adapter re-takes the payload lock non-blocking from private `WS_LOCK_REMOTE_PAYLOAD_LOCK`, exits 126 on contention, and on Unix hands it to the payload as fd 3 (`cmd.ExtraFiles`). Private keys are stripped from the payload env and from `remoteEnv`.
  - Tests `d2da520c06`: 17 tests (`TestRemoteClaim*`, `TestPruneRemoteClaim*`, controller effective-mode propagation through a real external sync hook, `Control` JSON round-trip/omitempty) covering verification items 1-6, including three-worker disjoint promotion with post-fetch cleanup, explicit-ephemeral bypass, cancel/prepare-failure release, adapter contention/override/private env, Unix fd-3 descendant inheritance and orphan contention, prune accounting, and Windows-only breakaway promotion and worker-death containment.
- **Verification:**
  - w5090 `go test -race -count=1 -timeout=60m ./cmd/ws-mcp/... ./internal/wslock/... ./internal/wslockremote/... ./internal/mcp/...`: `cmd/ws-mcp` ok (1242.9s), `internal/wslock` ok (48.2s), `internal/wslockremote` ok (102.6s), `internal/mcp/toolgen` ok; `internal/mcp` failed only `TestHarnessWordingGolden`, which is pre-existing at base `6cb29b5f1c` (explore wording changed in `426962b68a` without a golden update; fixed on `develop` by `b79650b2b9`) and outside this diff. No data-race reports.
  - Local Windows-only exception: `go test -count=1 -run '^TestRemoteClaimWindows' ./cmd/ws-mcp/` 3 passes; `GOOS=windows|linux|darwin go vet ./cmd/ws-mcp/` clean, 0 warnings.
  - Review (lite): `code-review-lite` and `code-review-performance:medium`, both clean with no findings.
- **Decisions:**
  - Decision `(3553)` is realized through the existing `StartGatePayload.Env` map (merged case-insensitively by the supervisor), so `internal/wslock` needed no new field.
  - Claim I/O errors promote instead of failing the job; the claim is taken before the probe so a contended job never touches the payload lock.
  - Promoted jobs keep the supervisor cwd in the shared dir; only the adapter changes into the promoted dir (the shared dir exists and stays live-shielded).
  - A concurrent incremental job that also skips sync is promoted to an empty ephemeral dir, as scoped.
  - Unix inheritance uses `cmd.ExtraFiles` (fd 3) because `exec.Cmd` only guarantees standard descriptors and `ExtraFiles` to the child.
- **Known unrelated failure:** `agents-plugin-tool/internal/werk/direct_file_approval_test.go:30,34` trips `TestWindowsTestStaticGuards` (raw `filepath.EvalSymlinks(t.TempDir())`); pre-existing, not touched here.
