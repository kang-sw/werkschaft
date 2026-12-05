---
title: "네이티브 sys_lock Exec 리소스 거버너(동시성·우선순위·원격 SSH 오프로드·대시보드 UI) 리서치"
related:
  261204-feat-daemon-review-patrol-two-stage-escalation: also raises daemon-level concurrency slot governance alongside external D:/sys_lock.sh test routing
  261111-bug-ws-dashboard-daemon-idle-cpu-windows: references external D:/sys_lock.sh and D:/sys_lock_remote.py Windows build/test tooling outside ws
---

# Native `sys_lock` Exec Resource Governor (Concurrency, OS Priority/Affinity, Remote SSH Offload, and Dashboard UI)

## Background

When multiple leads and workers operate concurrently across pooled worktrees, heavy builds and test suites (`go test`, `cargo`, `npm run build`, Playwright/Chromium suites) compete for CPU, disk I/O, and memory—causing leads to throttle parallelism conservatively or degrading desktop responsiveness.

Today, the owner mitigates this on their office Windows machine with an external wrapper script (`D:/sys_lock.sh` / `D:/sys_lock_remote.py` / PowerShell wrapper) that:
- bounds concurrent heavy command execution to a small fixed number of slots (e.g., 1–3),
- lowers child process priority and constrains CPU core affinity so interactive work stays smooth, and
- coordinates locks on remote SSH-accessible build hosts, including automatic content sync and remote build/test execution.

This research ticket captures the current Werkschaft `execjob` / `wsholder` / Dashboard Exec HUD baseline, records the owner's confirmed design directions (`(2525)=a`, `(2526)=a`, `(2527)=a`) including the initial `lock` parameter sketch on `ws/exec.run` / `ws/exec.shell`, and frames the remaining office-script details to be settled after inspecting the actual office `sys_lock` scripts.

## Current Codebase Baseline

Evidence collected from the repository on 2026-12-05:

- **No native `sys_lock` governor exists today:** Repository mentions of `sys_lock` refer solely to external user scripts (`D:/sys_lock.sh`, `D:/sys_lock_remote.py`, and `scripts/dev.py` remote runner helpers).
- **Single hosted execution chokepoint (`execjob` + `wsholder`):**
  - Hosted MCP execution (`exec.shell`, `exec.run`, stop, tail, list, stdin write) routes through `agents-plugin-tool/internal/mcp/server_exec_hosted.go:48-57,114-184` and public schemas in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts:41-230`.
  - Hosted launches go through `agents-plugin-tool/internal/execjob/hosted_launch.go:313-365` via `wsholder.Spawn`, with a 30s synchronous window (`hosted_types.go:257-297`) and a hard admission cap (`HostedMaxJobs = 200`, `hosted_launch.go:412-489`) that rejects immediately with no queue, resource class, priority, or CPU affinity.
  - Process containment already exists at the holder/process-group boundary: POSIX `Setpgid` (`execjob/process_unix.go:13`, `wsholdergo/bootstrap_unix.go:57`, `wsholdergo/process_unix.go:64`, `wsholder/kill_unix.go:16-24`) and Windows `CREATE_NEW_PROCESS_GROUP` + `NORMAL_PRIORITY_CLASS` (`wsholder/spawn_windows.go:20-35`).
- **Existing OS priority & subtree telemetry hooks:**
  - `internal/wsdashboard/priority_windows.go:16-31` only clears inherited EcoQoS for the daemon itself; no per-job `nice`/`setpriority`, Linux `sched_setaffinity`, macOS `taskpolicy`, or Windows `SetProcessAffinityMask`/Job CPU-rate hook exists yet.
  - `internal/wsproctree/` (`snapshot_windows.go`, `snapshot_darwin.go`, `snapshot_linux.go`) and `internal/wsdashboard/holders_metrics.go:14-66` already collect per-holder subtree CPU% and RSS across all three OSes.
- **Existing Dashboard Exec HUD & SSE transport:**
  - `internal/wsdashboard/exec_hud.go:23-40,214-224,421-452` serves memory-only `/exec/jobs`, triggered by opaque `execjobs` revision wakes on SSE (`sse.go:868-877`, `daemon_runtime.go:106-124`).
  - `assets/dashboard-exec-hud.js` and `assets/dashboard-exec-hud-peek.js` render the upward peek drawer above the composer; a separate machine-global Holders drawer also exists (`ai-docs/manuals/ws-mcp.md:2141-2147`).

## Design Space & Office Script Parity

### 1. Local Concurrency Slots & OS Throttling (Confirmed Direction: `(2526)=a`)
- Lightweight read commands (`git status`, `ls`, `rg`, etc.) must stay on an unqueued fast path so agents never stall behind long builds.
- Governed heavy jobs acquire a slot from a daemon-owned semaphore/FIFO queue (configurable max slots, live-adjustable without restart).
- When a job waits for a slot, the execution API and HUD must surface an explicit `queued` state (queue position, lane/target, current holder) rather than appearing hung during the 30s synchronous execution window.
- OS-specific throttling per platform:
  - **Windows:** `BELOW_NORMAL_PRIORITY_CLASS` / `IDLE_PRIORITY_CLASS`, optional `SetProcessAffinityMask`, and/or Windows Job Object `JOB_OBJECT_CPU_RATE_CONTROL` (inherited by nested compiler/test descendants; reconcile with restart-safe holder breakaway semantics documented in `ai-docs/manuals/ws-mcp.md:2023-2024`).
  - **Linux:** `setpriority(PRIO_PGRP)` (`nice`), `ionice` best-effort/idle class, and `sched_setaffinity` (inherited across `fork`/`exec`).
  - **macOS (Apple Silicon / Darwin):** Because macOS lacks Linux-style core pinning, combine `nice` + `setiopolicy_np(IOPOL_THROTTLE)` + background QoS (`taskpolicy -b` / `PRIO_DARWIN_BG` to steer heavy builds onto Efficiency cores) with optional build-tool parallelism env caps (`GOMAXPROCS`, `CARGO_BUILD_JOBS`, `MAKEFLAGS`).

### 2. Entry Path, `lock` Parameter Sketch & Remote SSH Offload (Confirmed Direction: `(2525)=a`)
The owner confirmed the unified entry scope (`(2525)=a`: `ws/exec.*` explicit `lock` parameter + auto-match rules + CLI wrapper + remote SSH lock/content-sync build offload) and shared an initial draft sketch for the `lock` parameter:

```ts
ws.exec.run(..., lock: {
  profile?: "remote-pc-3", // default = null = local
  eta: "150m",
  dist_dir?: "..",
  ...
})
```

Key capabilities to unify under the same daemon queue and Dashboard UI:
- **Local vs remote profile selection:** `profile?: string | null` defaults to `null` (local machine governor) and selects a named machine-local remote host profile (e.g., `"remote-pc-3"`) when set.
- **Lease/duration budget (`eta`):** Explicit duration hint (e.g., `"150m"`) for queue display, stale-lock recovery, and remote host reservation.
- **Content/artifact directory (`dist_dir`):** Optional directory sync / output-target parameter (exact semantics to confirm against the office `sys_lock` scripts).
- **Remote host lock coordination & SSH offload:** Preventing multiple local agents or workstations from colliding on a shared SSH build host (such as `w5090`), routing SSH execution through the same daemon job lifecycle (output streaming, tail, stop, Exec HUD visibility), and handling automatic workspace/content sync before build/test execution.

Exact field names, validation rules, and phase decomposition are deferred until inspecting the actual office `sys_lock` implementation.

### 3. Dashboard Global Control + Session HUD Visibility (Confirmed Direction: `(2527)=a`)
- **Global Resource Governor Drawer** (standalone or extending the global Holders drawer), opened from a compact top/bottom status pill (e.g., `Lock 2/2 (+3)`):
  - Displays live running slots (with `wsproctree` subtree CPU%/RSS, owner session, lane/host) and waiting queue.
  - Allows real-time slot limit adjustment (`1..N`), throttle preset switching (`Quiet` / `Balanced` / `Full`), force-start (queue bypass), reorder/promote, and cancellation.
- **Per-Session Exec HUD Integration:**
  - Extends existing `/exec/jobs` + `execjobs` SSE revision wakes so each session's Exec HUD pill/peek drawer clearly displays `Queued #N` and the blocking lane/host without adding a second transport or polling loop.

## Next Research Session (Office Script Audit)

When resuming at the office with access to the owner's actual `sys_lock` scripts (`D:/sys_lock.sh`, `D:/sys_lock_remote.py`, PowerShell wrapper):
1. Inventory every subcommand, lock scope (local vs remote host, named lock keys/lanes, exclusive vs N-slot), and timeout/stale-lock recovery rule in the office scripts.
2. Inventory how remote sync works (rsync/tar/git-delta, exclude lists, remote scratch paths, artifact/log retrieval, cancellation cleanup on SSH disconnect).
3. Finalize the `lock` parameter schema (evolving from the owner's `profile?` / `eta` / `dist_dir?` draft sketch) and split concrete actionable tickets (confirming compatibility tier T0 for additive `exec.*` parameters and `/exec/jobs` fields).

## Outcome Ledger

### Verified Findings
- No dedicated `sys_lock` feature ticket exists in `ai-docs/tickets/`; all existing references point to external scripts (`D:/sys_lock.sh`, `D:/sys_lock_remote.py`).
- All hosted `ws/exec.shell` and `ws/exec.run` invocations share a single launch path in `agents-plugin-tool/internal/mcp/server_exec_hosted.go:48-57,114-184` and `agents-plugin-tool/internal/execjob/hosted_launch.go:313-365` via `wsholder.Spawn`.
- `execjob` currently enforces only a fixed admission cap (`HostedMaxJobs = 200`, `hosted_launch.go:412-489`) with immediate rejection and no queueing, lanes, priority, or CPU affinity.
- `wsholder` already owns cross-platform process-group containment (POSIX `Setpgid` in `wsholdergo/bootstrap_unix.go:57` & `wsholdergo/process_unix.go:64`; Windows `CREATE_NEW_PROCESS_GROUP` + `NORMAL_PRIORITY_CLASS` in `wsholder/spawn_windows.go:20-35`).
- `wsproctree` + `internal/wsdashboard/holders_metrics.go:14-66` already collects subtree CPU% and RSS on Windows, macOS, and Linux.
- Dashboard Exec HUD (`internal/wsdashboard/exec_hud.go`, `assets/dashboard-exec-hud.js`, `assets/dashboard-exec-hud-peek.js`) already runs on memory-only `/exec/jobs` with opaque `execjobs` SSE revision wakes (`sse.go:868-877`).
- No per-job OS priority (`nice`/Win priority class) or CPU affinity (`sched_setaffinity`/`SetProcessAffinityMask`) hook currently exists in `agents-plugin-tool`.

### Confirmed Decisions
- **`(2525)=a` — Unified `exec.*` `lock` parameter + auto-match + CLI wrapper + remote SSH lock/sync build scope:** Unify local and remote execution governance under `ws/exec.shell` / `ws/exec.run` (explicit `lock` parameter), configurable heavy-command auto-matching, a CLI wrapper sharing the daemon queue, and remote SSH lock + content-sync build offload (detailed field/protocol spec pending office `sys_lock.sh` audit). Owner's initial draft sketch preserved verbatim:
  ```ts
  ws.exec.run(..., lock: {
    profile?: "remote-pc-3", // default = null = local
    eta: "150m",
    dist_dir?: "..",
    ...
  })
  ```
- **`(2526)=a` — Bounded concurrency slots + OS priority demotion + core/build-parallelism cap:** Local resource governance combines bounded concurrency slots with OS-level throttling (Windows BelowNormal/Affinity/Job CPU%, macOS `nice` + E-core `taskpolicy -b`, Linux `nice`/`sched_setaffinity`) and optional tool parallelism env caps (`GOMAXPROCS`, `CARGO_BUILD_JOBS`).
- **`(2527)=a` — Global Resource Drawer + Session Exec HUD badge integration:** Surface machine-global slot/preset controls and queue management (adjust slots live, `Quiet/Balanced/Full`, force-start, cancel) in a global drawer (or Holders drawer extension) paired with a compact status pill (`Lock 2/2 +3`), while each session's Exec HUD shows inline `Queued #N` status.

### Proposals
*(Non-authoritative candidates — not actionable until settled)*
- Evolve the owner's additive `lock` object on `ws/exec.shell` and `ws/exec.run` (`profile?` defaulting to `null` for local, `eta`, `dist_dir?`, plus optional lane/priority overrides) as a T0 additive parameter so older callers omit `lock` unchanged.
- Provide a thin CLI shim (`ws-mcp lock -- <cmd>`) talking to the daemon's localhost governor endpoint so native-Bash agents and external scripts share the same queue and Dashboard UI.
- Return an explicit `queued` job state (queue index, target lane/host, ETA) so waiting heavy commands do not appear stalled to agents during the 30s synchronous execution window.
- Preserve `ai-docs/manuals/performance.md` constraints: keep queue state and HUD projections memory-only (no per-tick disk writes; reuse opaque `execjobs` SSE revision wakes).

### Open Questions
*(Non-authoritative — carry forward to office script audit; whiteboard counter floor: 2527)*
- What exact fields and semantics belong in `lock: { profile?, eta, dist_dir?, ... }` (e.g., whether `dist_dir` maps to sync source/target or artifact pull-back, required vs optional `eta`, named local lanes alongside remote profiles)?
- What exact remote-host lock protocol, lease/heartbeat timeout, stale-lock recovery, and worktree sync semantics (excludes, incremental sync, artifact fetch, SSH auth) do the owner's office `D:/sys_lock.sh` and `D:/sys_lock_remote.py` implement?
- Should remote build host profiles live in machine-local config (preserving `AGENTS.md` / `*.local.md` machine-local boundary so hostnames/IPs never leak into tracked repo files)?
- How should Windows Job Object CPU-rate/affinity interact with restart-safe `wsholder` `CREATE_BREAKAWAY_FROM_JOB` behavior (`ai-docs/manuals/ws-mcp.md:2023-2024`)?
- What default slot counts, lane names, and auto-match patterns should ship downstream-first (honoring `ai-docs/manuals/shipped-surface-boundary.md` with zero devenv-specific hostnames or script assumptions)?

### Rejected Alternatives
- **Excluding remote SSH offload from the research scope or relying on explicit `lock` alone without auto-matching/CLI wrapper:** Rejected by `(2525)=a` — the target design integrates local and remote SSH lock/sync builds alongside explicit `lock`, auto-matching, and CLI sharing.
- **Slot queue only (no OS priority or core/parallelism throttling):** Rejected by `(2526)=a` — bounding job count alone still lets a single multi-threaded `cargo`/`go test` saturate all P-cores and starve interactive desktop UI.
- **Slot queue + OS priority only (no core affinity or build-parallelism cap):** Rejected by `(2526)=a` — macOS Apple Silicon and Windows multi-core saturation benefit from combining priority demotion with core/CPU% and env parallelism caps.
- **Session Exec HUD tab only (no global drawer) or Settings-only static controls:** Rejected by `(2527)=a` — resource locks are machine-global across all leads/worktrees and require live slot/queue intervention, not only per-session or static configuration.
