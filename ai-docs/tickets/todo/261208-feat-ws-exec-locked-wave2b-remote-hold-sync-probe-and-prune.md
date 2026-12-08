---
title: "ws/exec.locked Wave 2b — 원격 hold · ControlTransport/SyncDriver · exec.probe CPU 서킷 · 격리 prune"
blocked-by:
  - 261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat
related:
  261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui: Wave 1 foundation (done)
  261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat: Wave 2a prerequisite (per-host N-slots, OS QoS, user priority, job_breakaway)
  261205-research-exec-resource-governor-and-remote-sys-lock: origin research
---

# `ws/exec.locked` Wave 2b: Remote `hold`, `ControlTransport`/`SyncDriver`, `ws/exec.probe` CPU Circuit Breaker & Remote Auto-`prune`

## Background

Wave 1 (`261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui`) delivered the shared-nothing folder-queue lock (`internal/wslock`), `ws/exec.locked`, single-SSH-session remote offload, and the 12h timeline UI. Wave 2a (`261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat`) adds per-host N-slots (`WS_LOCK_SLOT`), OS QoS protection, `user` front-of-queue priority, and opt-in Windows `job_breakaway`.

Per owner decision `(2888)=a`, Wave 2b delivers the remaining remote-offload, transport/sync, unlocked probe, and workspace lifecycle capabilities without delaying Wave 2a's immediate local/remote unblocking:

1. Remote `hold` mode sharing the remote `wslock` SoT without claiming a local slot, guarded against self-deadlocking nested `run` calls.
2. 2-layer `ControlTransport` + `SyncDriver` refactoring with `sftp`/`tar`/`rsync`/`none` core drivers (plus a decoupled adapter boundary keeping SMB out of Werkschaft Core) and sync schema upgrades (`.` full worktree, `**` excludes, `ephemeral` sync mode, `symlink_policy`).
3. Dedicated `ws/exec.probe` T0 MCP tool with a process-tree CPU usage circuit breaker allowing long low-CPU polling while tripping sustained high CPU usage.
4. Isolated remote workspace auto-`prune` (TTL/LRU) preserving `Common/<ProjName>` and `/storage/*`.

## Decisions

- **`(2884)=a` — One-Shot + `hold` Mode & 2-Layer `ControlTransport` + `SyncDriver`:**
  - **Remote `hold` mode:** Acquire a remote slot on the target SSH profile (`wslock` on the remote host as single SoT) while running the payload command **locally**, **without** claiming a local host slot. Propagate a hold-context sentinel into the held local environment and enforce a strict **nesting guard** rejecting any nested `ws/exec.locked` / `ws-mcp lock` `run` targeting the same `(profile, lane)` inside a held session to prevent self-deadlock.
  - **2-layer transport/sync architecture:** Separate `ControlTransport` (SSH control framing) from `SyncDriver` (`sftp`, `tar`, `rsync`, `none` core drivers). Keep any SMB sync helper strictly outside Werkschaft Core as a decoupled external adapter/hook rather than embedding SMB mounting/auth logic in Core.
  - **Sync schema upgrades:** Support `.` (full worktree root sync), `**` recursive glob patterns in `sync_excludes`, an `ephemeral` sync mode for disposable per-run sandboxes, and explicit `symlink_policy` (`skip` / `preserve` / `error`).
  - **Rejected:** Claiming both local and remote slots during `hold` (starves local builds while waiting on remote RPC/GPU work); embedding SMB credentials/mount logic in Core; `rsync`-only or `tar`-only transport coupling.

- **`(2886)=c` — Dedicated `ws/exec.probe` T0 Tool & Process-Tree CPU Circuit Breaker:**
  - Add a dedicated `ws/exec.probe(profile, ...)` T0 MCP tool (not a flag overloaded onto `ws/exec.locked`) for unlocked, non-blocking, no-sync remote inspection/status commands (e.g., `nvidia-smi`, log tailing, process/service checks) when heavy build slots are saturated.
  - Enforce a **process-tree CPU usage circuit breaker** rather than a naive short wall-clock kill:
    - **Linux:** Measure process-tree CPU usage delta via PGID/cgroup `cpu.stat` (`usage_usec`).
    - **Windows:** Measure JobObject `JobObjectBasicAccountingInformation` (`TotalUserTime + TotalKernelTime`) delta.
    - Long, low-CPU polling/log-tailing commands stay allowed; sustained high CPU utilization trips the circuit breaker and fences the probe domain so `ws/exec.probe` cannot be abused to bypass heavy build locks.
  - **Rejected:** Short fixed wall-clock timeout (breaks legitimate `nvidia-smi dmon` / remote build log tailing); overloading `ws/exec.locked` with an unlocked mode.

- **`(2888)=a` — Split into Wave 2b + Remote Workspace Auto-`prune`:**
  - Isolate Wave 2b behind `261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat`.
  - Automate TTL/LRU cleanup of stale isolated remote workspaces (`<remote_root>/Projects/<ProjName>/<WorktreeKey>__<Lane>/`) while:
    - Never pruning any `(worktree, lane)` that has an active holder or queued waiter in the remote lock directory.
    - Strictly preserving `<remote_root>/Common/<ProjName>/` and `/storage/*` (shared caches/datasets).

- **Plan-Level Compatibility Expectations (T0 Transparent — to be source-verified at `ready/` promotion):**
  - `ws/exec.probe` is a new additive T0 MCP tool; `hold`, `SyncDriver`, sync schema fields, and `prune` profile fields extend schemas additively without breaking Wave 1 or Wave 2a callers or configs. All concrete T0/T1 verdicts must be source-verified per `ai-docs/manuals/release-compatibility.md` before `ready/` promotion.

- **Open Questions to Settle at `ready/` Promotion:**
  - Exact `hold` sentinel env format (`WS_LOCK_HOLD_CONTEXT` / JSON list of active `(profile, lane)` pairs) and nested rejection UX (`exec.locked` error code/message).
  - Exact `ControlHello.Features` negotiation and `sftp` staging chunking vs SSH pipe fallback for Windows OpenSSH `rcvd adjust` behavior (`lock_remote_controller.go:187-191`).
  - Exact CPU circuit-breaker default thresholds (rolling sample window, sustained CPU% trip threshold, max wall-clock ceiling) and `ws/exec.probe` read-only/write-authority rules.
  - Exact default `prune` TTL, disk-budget cap, and `exec.lock_profiles` / `config_registry.go` + `dashboard-settings-catalog.json` + 11-locale i18n keys.

## Constraints

- **Required Manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first: zero devenv-specific hostnames or repo paths in shipped code/schemas/UI)
  - `ai-docs/manuals/release-compatibility.md` (source-backed T0 verification for `ws/exec.probe`, `ControlStart`, `exec.lock_profiles`, and `sys_lock_profile.json`)
  - `ai-docs/manuals/performance.md` (0-open steady-state lock scans, bounded CPU circuit-breaker sampling, memory-first projection)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, zero `time.Sleep` test flakes)
  - `ai-docs/manuals/config-settings-ui.md` (`exec.lock_profiles`, `config_registry.go`, `dashboard-settings-catalog.json`, 11 `wsi18n` locales)
  - `ai-docs/manuals/ws-mcp.md` (`toolsot/*.d.ts` + `go generate ./internal/mcp`, compact text output conventions)
- **Safety Invariants:**
  - Remote `hold` must NOT claim a local slot and must strictly reject nested `run` targeting the held `(profile, lane)`.
  - `ws/exec.probe` must never execute `sync_dirs`, must never acquire a heavy build slot, and must fence its domain on CPU circuit-breaker trip.
  - Remote `prune` must never delete active/queued workspaces, `<remote_root>/Common/<ProjName>/`, or `/storage/*`.

## Prior Art

- Wave 1 foundation: `261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui`
- Wave 2a prerequisite: `261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat`
- Origin research: `261205-research-exec-resource-governor-and-remote-sys-lock`

## Phases

### Phase 1: Remote `hold` Mode & Strict Nesting Guard

Support acquiring a remote `wslock` slot while running a local orchestration command (`hold` mode) without consuming a local slot, with a strict nesting guard against self-deadlock.

### Phase 2: 2-Layer `ControlTransport` + `SyncDriver` & Sync Schema Upgrades

Refactor remote SSH sync into `ControlTransport` + `SyncDriver` (`sftp`, `tar`, `rsync`, `none`, with SMB decoupled outside Core), and add `.` full-worktree sync, `**` excludes, `ephemeral` mode, and `symlink_policy`.

### Phase 3: `ws/exec.probe` T0 MCP Tool & Process-Tree CPU Circuit Breaker

Implement `ws/exec.probe(profile, ...)` bypassing heavy build queues, enforced by a Linux PGID/cgroup `cpu.stat` and Windows JobObject `BasicAccountingInformation` delta CPU circuit breaker.

### Phase 4: Isolated Remote Workspace Auto-`prune`

Add configurable TTL/LRU auto-`prune` for isolated remote `<WorktreeKey>__<Lane>` directories with active/queued exclusion and unconditional preservation of `Common/<ProjName>` and `/storage/*`, plus settings catalog and 11-locale i18n parity.

## Promotion Notes (from Wave 2a Sage Review)

Forward engineering gaps and verification requirements to settle before promoting Wave 2b to `ready/`:

1. **`hold` mode `WS_LOCK_SLOT` forwarding:** Wave 2a injects `WS_LOCK_SLOT*` only through the remote supervisor's `StartGate` into remote payloads. For Wave 2b `hold` mode, `lock-remote-worker` must send the remote-assigned slot metadata (`slot`, `slots`, `capacity`, `exclusive`, `priority`) back to the local controller (e.g., via `ControlState`) so local `hold` scripts receive `WS_LOCK_SLOT*` in their environment.
2. **`ws/exec.probe` must forbid `job_breakaway`:** Because the CPU circuit breaker relies on Windows JobObject `JobObjectBasicAccountingInformation` accounting (and Linux PGID/cgroup `cpu.stat`), `ws/exec.probe` MUST reject/forbid `job_breakaway` so probed processes cannot escape CPU accounting.
3. **Lock record workspace identity for active `prune` exclusion:** Wave 1/2a `wslock` protocol records carry only `Identity` + slot/priority fields (no `(worktree_key, project)` identity). Wave 2b `prune` requires an additive T0 field on `wslock` records (or remote worker side metadata) identifying the `(project, worktree_key, lane)` so active/queued remote workspaces are reliably excluded from TTL/LRU deletion.
4. **Per-phase verification & acceptance suite:** Before `ready/` promotion, populate a top-level `## Verification` section and concrete per-phase acceptance tests covering remote `hold` nesting-guard & local-slot non-consumption, `SyncDriver` (`sftp`/`tar`/`rsync`/`none`), `ws/exec.probe` CPU circuit breaker (tripping sustained high CPU while allowing long low-CPU polling), and `prune` preservation of active slots, `Common/<ProjName>/`, and `/storage/*`.
