---
title: "ws/exec.locked 폴더 큐 락·원격 SSH 오프로드·우하단 큐 UI 통합 구현"
related:
  261205-research-exec-resource-governor-and-remote-sys-lock: derived Wave 1 actionable implementation ticket from confirmed research decisions (2525)-(2692) and Stage 2 empirical verification
  261204-feat-daemon-review-patrol-two-stage-escalation: shares daemon-level heavy-command concurrency governance goals
  261122-feat-werkschaft-tray-notifications-full-quit: its landed StopAll full quit and survivor check must fence and count locked-job domains
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6889ff1c885156c2
sage-review-completeness-reviewed: 6889ff1c885156c2
---

# `ws/exec.locked` Folder-Queue Lock, Remote SSH Offload, and Bottom-Right Queue UI

## Background

When multiple leads and workers run heavy builds or test suites concurrently (`go test`, `cargo`, `npm run build`, Chromium/Playwright suites) across local pooled worktrees or shared remote build hosts, unconstrained parallelism saturates CPU/disk I/O and degrades interactive responsiveness. Today, hosted `ws/exec.shell` and `ws/exec.run` enforce only a flat admission cap (`HostedMaxJobs = 200`) with no queueing, cross-process mutual exclusion, remote host offload, or live queue visibility.

Through research (`261205-research-exec-resource-governor-and-remote-sys-lock`), an adversarial formal audit (`claude.xlarge`, R1–R7 / G1–G6), and full Stage 2 empirical verification on both macOS APFS and real Windows NTFS (`impl/develop/wslock-stage2-prototype @ 400f0e3e4d`), we proved a shared-nothing, zero-central-RPC folder-queue lock engine (`internal/wslock`) that unifies local and remote SSH mutual exclusion under a single lock directory per target host.

This ticket delivers Wave 1 as a dedicated additive MCP tool (`ws/exec.locked`), reusing the existing hosted `execjob` lifecycle (`exec_id`, `tail`, `stop`, `list`, `stdin_write`, completion wakeup), paired with single-SSH-session remote offload + incremental directory sync and a memory-only bottom-right Lock Queue UI in the dashboard.

## Decisions

- **`(2676)=a` (superseding `(2525)=a` entry point) — Dedicated `ws/exec.locked` MCP tool; Wave 1 scope vs Wave 2 OS throttling:**
  - Add a separate `ws/exec.locked` MCP tool instead of expanding `ws/exec.shell` / `ws/exec.run` schemas or adding implicit heavy-command auto-matching. `ws/exec.locked` reuses the existing hosted `execjob` job lifecycle (`exec_id`, `tail`, `stop`, `list`, `stdin_write`, completion notification).
  - Wave 1 covers: (1) `internal/wslock` folder-queue engine + `ws/exec.locked` + `ws-mcp lock` CLI helper, (2) remote SSH offload profiles with `sync_dirs` / `fetch_paths`, and (3) bottom-right Lock Queue UI + per-session Exec HUD `Queued #N` status.
  - Wave 2 (`(2526)=a`: OS process priority demotion, CPU affinity, Job CPU-rate control, and `GOMAXPROCS`/`CARGO_BUILD_JOBS` caps) is explicitly deferred out of scope for a follow-up ticket.
  - **Rejected:** Adding `lock` directly onto `ws/exec.shell`/`ws/exec.run` (bloats high-frequency tool schemas); automatic pattern-matching on `exec.shell`/`exec.run`; bundling OS priority/affinity into Wave 1.

- **`(2674)=a` + `(2687)=a` + `(2688)=a` — Shared-Nothing Folder-Queue Lock Protocol (R1–R7 / G1–G6) & Real-Machine Safety Boundaries:**
  - **R1 Held Gate:** Transition `waiting` → publish immutable `held` → re-scan directory (twice on macOS) → if another `held` exists, the lower-priority attempt retreats to `waiting` while the higher-priority attempt waits for peer retreat before entering the critical section.
  - **R3/R4 OS Containment Domains:**
    - **Windows:** Named `Global\wslock-<uuid>` Job Object (`KILL_ON_JOB_CLOSE`, **without** `JOB_OBJECT_LIMIT_BREAKAWAY_OK` per `(2688)=a`), **assigning the supervisor process itself** before resuming it. Proven by Stage 2 real-Windows verification (`400f0e3e4d`), `Fence(ctx)` MUST verify **both** `JobObjectBasicAccountingInformation.ActiveProcesses == 0` (`Empty()`) **and** context-bounded `WaitForSingleObject` signaling of the identity-verified supervisor process handle (`d.proc`) on every success path (normal `TerminateJobObject` and access-error/already-empty recovery). Normal graceful completion MUST also drain/fence the private domain (`Fence(ctx)`) before calling `Lease.Release()` so stray grandchildren are reaped and the ~1–2 ms Windows kernel job-accounting rundown finishes without weakening `Release()`'s `Empty()` invariant.
    - **Unix:** Pre-spawn supervisor as a `Setsid` session leader (`SID == PID` recorded immediately in the initial lock file; eliminates fork→`setpgid` orphan race), paired with Linux `PR_SET_CHILD_SUBREAPER` + `pidfd` and macOS `kqueue` + atomic `sysctl kern.proc`.
  - **R5 No Auto-Kill of Live Holders:** Heartbeat uses mtime-change tokens + 3 s gap reset + Windows `QueryUnbiasedInterruptTime` (immune to sleep and Modern Standby S0 where Session 1 suspends while Session 0 OpenSSH stays active). Automatic peer fencing applies **only** to OS-proven dead holders (`Liveness == Dead`). Live unresponsive holders are never auto-killed; they are fenced only via explicit operator authority (Dashboard 1-click manual fence or `Lock.Fence`).
  - **R6 Suspect Waiter Bypass:** Suspect waiters are bypassed safely without killing them.
  - **R7 Immediate Identity & Zero-Open Steady State:** Lock filenames (`v1_<boot>_<ticket:020d>_<uuid>_<generation:020d>_<phase>`) encode version, boot ID, target-host ticket computed as the current visible maximum plus one (it may restart after cleanup and ties use UUID ordering; `400f0e3e4d:agents-plugin-tool/internal/wslock/lock.go#L79-L81`, `400f0e3e4d:agents-plugin-tool/internal/wslock/lock.go#L458-L467`), UUID, generation, and phase; JSON payload (`{version: 1, identity}`) is published atomically from `.tmp/` via handle-relative `FileRenameInformationEx` (no-close rename, with Windows Server 2016 class-10 fallback) on Windows and `os.Rename` on Unix (`400f0e3e4d:agents-plugin-tool/internal/wslock/platform_unix.go#L73-L78`). Normal steady-state polling performs **0 file opens**.
  - **G2 Release & G3 Dead-Attempt Peer GC:** Release requires proven domain emptiness (`Empty() == true`), publishes `done`, unlinks prior generations, and unlinks `done` last. Peers garbage-collect OS-proven dead attempts so obsolete records do not accumulate with completed acquisitions; live directory entries scale with concurrent attempts (`400f0e3e4d:agents-plugin-tool/internal/wslock/lock.go#L559-L584`).
  - **Same-User Security Boundary & UAC Guidance (`(2688)=a`):** Locks operate within a single OS user boundary; when an unprivileged (Medium-IL) local session attempts to fence an elevated (High-IL) SSH holder and receives `ERROR_ACCESS_DENIED`, surface explicit UAC elevation guidance in the UI rather than silently failing or escalating automatically.
  - **Path & Filesystem Defenses:** Lock root is anchored to OS-queried user home (`passwd` `/.ws/locks` on Unix; `FOLDERID_LocalAppData\ws\locks` on Windows) — never environment variables (`$HOME`/`%LOCALAPPDATA%`), eliminating GUI vs OpenSSH path drift. The prototype still falls back to environment-based `os.UserHomeDir()` when `user.Current()` fails, so Phase 1 must close that gap (`400f0e3e4d:agents-plugin-tool/internal/wslock/platform_unix.go#L49-L60`). Reject unsafe network/virtual filesystems (NFS, SMB, 9p/WSL `/mnt/c`, FUSE, OneDrive).
  - **Rejected:** Client-clock filenames (vulnerable to Mac↔Windows clock skew); 1-minute `choosing` / delayed-PID grace window (eliminated by R7 + R1); auto-killing live unresponsive holders (risks killing normal local work during Windows Modern Standby); omitting G3 dead-attempt peer GC (causes unbounded directory growth and AV slowdown); allowing `BREAKAWAY_OK` on Windows lock Jobs (breaks domain-emptiness proof).

- **`(2674)=a` + `(2675)=a` — Single-SSH-Session Remote Offload, Go-Only Helper & `rsync`-First Incremental Sync:**
  - Remote execution uses the single Go binary (`ws-mcp` built-in `lock` / remote-worker subcommand; hash-verified binary push to bare remote hosts; **zero shell-script lock implementations**).
  - A **single SSH session** runs the full remote wait → execute → cleanup lifecycle using nonce-framed control messages (**no PTY**), remote output spooling, and a controller silence keepalive defaulting to `M=60s` (configurable per profile).
  - `sync_dirs` uses `rsync` when available and automatically falls back to SSH-piped incremental `tar` + hash-delta on hosts without `rsync` (such as default Windows OpenSSH). Optional `fetch_paths` pulls requested build/test artifacts back after completion. Directory sync executes inside the acquired critical section (or staged + atomically swapped inside the critical section) so concurrent jobs never race on a remote workspace directory. With parallel lanes under (2703), the remote workspace keying in (2708) is what keeps this guarantee.
  - Machine-local remote profiles live in global-only config (`wsconfig` global scope via string-valued JSON in `Overrides map[string]string`, never tracked `.ws-workflow/config.json`) so hostnames, IPs, and remote paths never leak into tracked repository files.
  - **Rejected:** Per-poll repeated SSH reconnections (triggers Windows AV and SSH handshake overhead); `rsync`-only requirement (fails on stock Windows OpenSSH); shell-script lock wrapper on remote hosts.

- **`(2527)=a` + `(2676)=a` + `(2687)=a` + `(2688)=a` — Bottom-Right `#slot-bot-right` Lock Queue UI & Session Exec HUD:**
  - Insert a compact global status pill (`[Lock N/K +Q]`) inside `#slot-bot-right` between `#ephemeral-trigger` and `#holders-trigger` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`), driven by memory-only `/rail/events` SSE revision wakes (following the `ephemeral-calls` local-only SSE pattern) and localhost/Origin-guarded HTTP routes (no background polling loop).
  - The global Lock Queue drawer reuses the existing Holders / Ephemeral drawer tonal surface styling (`ai-docs/manuals/dashboard-style.md`): displays active holders (lane/profile, host, owner session, PID/domain, elapsed/ETA) and queued waiters, supports **1-click manual fencing** (with confirmation) for live unresponsive holders, cancellation of queued jobs, and explicit **Medium→High UAC elevation guidance** on `ERROR_ACCESS_DENIED`.
  - Extend per-session Exec HUD (`/exec/jobs` + `execjobs` SSE revision) so waiting jobs display an inline `queued` state (`Queued #N`, lane/profile, ETA) without stalling silently during the 30 s synchronous window or adding a second transport.
  - **Rejected:** Session-only Exec HUD tab without global drawer; static Settings-only controls; polling-based lock status refresh.

- **Parameter & API Sketch (evolved from `(2525)=a` and `(2676)=a`, preserved literally):**
  ```ts
  // MCP tool: ws/exec.locked (agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts)
  ws.exec_locked(args: {
    session_key: string;
    cmd?: string;              // shell line (mutually exclusive with exe)
    exe?: string;              // argv program without shell (mutually exclusive with cmd)
    args?: string[];           // argv when exe is set
    cwd?: string;              // working directory (defaults to worktree root)
    env?: Record<string, string>;
    stdin?: string;
    stdin_open?: boolean;
    async?: boolean;
    max_bytes?: number;
    lane?: string;             // named lock lane (defaults to "default")
    profile?: string | null;   // null/omitted = local host; string = named global remote SSH profile
    eta?: string;              // optional duration hint (e.g. "15m", "150m") for UI display
    sync_dirs?: string[];      // remote profile only: relative paths to incrementally sync before run
    fetch_paths?: string[];    // remote profile only: remote paths to pull back after run
  }): Record<string, unknown>;
  ```
  *(Exact `ws/exec.locked` return shape aligns with `ws/exec.shell` / `ws/exec.run` so `exec_id`, `ws/exec.tail`, `ws/exec.stop`, `ws/exec.write`, and `ws/exec.list` work identically, plus additive `lock_state` / `queue_position` / `lane` / `profile` metadata when queued or running.)*

- **Compatibility Tier: T0 (Transparent):**
  - `ws/exec.locked` is a new additive MCP tool in `toolsot/02_execution.d.ts` (regenerated into `tools_generated.go` via `ws-toolgen`); existing `ws/exec.shell` and `ws/exec.run` contracts are unchanged (`internal/mcp/server_exec_hosted.go`).
  - Remote SSH profiles use a new global-only key stored as a JSON string inside the existing `Overrides map[string]string` (`internal/wsconfig/config.go:44-54`), which older binaries ignore transparently without losing data.
  - `/exec/jobs` and `/rail/events` add optional additive JSON fields (`lock_state`, `queue_position`, `lock_lane`, `lock_profile`, `lock_eta`, `lock_notice`) and an additive SSE event (`locks`), ignored transparently by older clients.
  - Field mapping across surfaces: the `ws/exec.locked` result (and `exec.list`/`exec.tail` views of a locked job) carry `lock_state`, `queue_position`, `lane`, `profile`, `eta`, `lock_notice`, matching the tool's argument names; `/exec/jobs` carries the same values as `lock_state`, `queue_position`, `lock_lane`, `lock_profile`, `lock_eta`, `lock_notice`, prefixed because that payload also describes unlocked jobs.
  - `internal/wslock` pins explicit `v1_` filename and JSON `version: 1` format markers so future lock-protocol upgrades can detect version boundaries cleanly.
  - The persisted `HostedStore` job row gains additive start-metadata fields for a locked job (domain UUID, `lane`, `profile`, `eta`). An older daemon that re-attaches such a job's holder ignores them and still settles the job, only without a lock view (Phase 1 verifies this).
  - The per-PC `~/.werkschaft/sys_lock_profile.json` (2703) is a new machine-local file read forward-tolerantly (unknown fields ignored, Wave 2 fields reserved and clamped), so a Wave 2 profile loads under a Wave 1 binary without failing.
  - (2706) The "older binaries ignore transparently" claims are plan-level (supported by prior decision `0136f0f3b` and the `Overrides map[string]string` storage contract), not executed evidence: Phase 2 and Phase 3 verification carry the T0 round-trip checks that prove them.
    - **Rejected:** Treating the T0 claim as already proven without a round-trip test - no historical binary round trip was executed.

- **(2703)=a - Wave 1 lane capacity: exclusive per lane, driven by an opaque per-PC target-host profile:**
  - Callers stay fully opaque: they pass only a `lane` (any name, for example `light` or `heavy`) to `ws/exec.locked` or `ws-mcp lock` and never specify slot counts or core limits.
  - The target PC owns its own profile at `~/.werkschaft/sys_lock_profile.json`, with `~` resolved through the same OS-anchored, non-environment home lookup as the lock root (Unix `passwd` home; Windows `FOLDERID_Profile`), never `$HOME`/`USERPROFILE`. Local runs read the local file; remote-profile runs read the remote host's own file, inside the remote worker.
  - A missing file means zero setup: every lane is exclusive (`max_concurrent: 1`). The schema `{ "lanes": { "<name>": { "max_concurrent": <int>, "max_cores": <reserved>, "priority": <reserved> } } }` is parsed forward-tolerantly: unknown fields are ignored, and `max_cores`/`priority` are reserved for Wave 2. An unreadable or malformed file is treated as absent and produces the same non-fatal notice; Wave 1 behavior is identical either way.
  - Wave 1 always enforces the verified single-holder protocol: one holder per lane, while separate lanes run in parallel. A profile with `max_concurrent > 1` or `max_cores` does not fail the run: Wave 1 emits a non-fatal notice (in the `ws/exec.locked` result metadata, on `ws-mcp lock` stderr, and relayed from the remote worker over the framed stream) and clamps concurrency to `1`.
  - Pill `[Lock N/K +Q]`: `N` = lanes currently held, `K` = lanes with a live attempt, `Q` = queued waiters.
  - **Deferred to Wave 2:** true K-slot `max_concurrent > 1` (needs a `rank < K` rollback, a `K=2, N=4` model check, and real-Windows re-verification), live slot-limit changes, `max_cores` OS CPU throttling (Windows `JobObjectCpuRateControl`, Linux `taskset`/cgroup, macOS QoS plus best-effort env caps), force-start, and queue reorder.
  - **Rejected:** K-slot lanes in Wave 1 (would invalidate the R1/G2 proofs and the Stage 2 verification); `K` redefined as a per-lane cap on queued waiters (adds config surface without parallelism); caller-specified slot or core counts on `ws/exec.locked` (leaks target-host capacity policy into callers).

- **(2704) Dashboard visibility of standalone `ws-mcp lock` and other controllers - on-demand snapshot plus event wakes, no watcher, no idle loop:**
  - The daemon's lock projection is memory-only: the domain UUIDs of its own hosted locked jobs (recorded in job metadata at launch) joined with a `wslock` lane snapshot of the local lock root (directory listing; identities already cached are not reopened). A snapshot is taken on `GET /api/locks`, on its own jobs' lifecycle transitions (launch, exit, stop), and on each controller wake; the `locks` revision bumps only when the observed set changes. After a daemon restart the projection is rebuilt from the re-attached jobs plus a fresh snapshot.
  - Every lock controller, the standalone `ws-mcp lock` and the per-job controller that hosted `ws/exec.locked` runs under its holder alike, sends a best-effort, fire-and-forget localhost wake to a running daemon on publish, acquire, and release. The wake follows the existing machine-wake pattern (`POST`, loopback, no Origin, endpoint bearer, exempted in `accessExempt` like `/nudge` and `companionChangedPath` in `internal/wsdashboard/localhost_auth.go`). Lock correctness never depends on that wake or on the daemon being up.
  - Consequence: an external change with no controller wake (for example a third-party process using the lock root, or a dropped wake) becomes visible at the next drawer `GET`. Remote-profile lanes are visible only while this daemon has an active remote-worker session on that profile; the worker reports the remote lane snapshot over its framed stream.
  - **Rejected:** An OS directory watcher (`fsnotify`/kqueue/`ReadDirectoryChangesW`) - a new dependency with three OS backends on a directory Windows AV already scans, for a display-only gain; a periodic daemon-side background scan - adds an idle timer that runs with no waiter at all, while the only timer this ticket accepts is the `wslock` waiter's own directory poll inside a waiting controller (prototype `Options.Poll`, 50 ms default, 0 opens per tick); routing CLI acquisition through a daemon governor endpoint - breaks the shared-nothing protocol (the CLI must work with the daemon down).

- **(2708)=a + (2709)=a - Remote workspaces keyed per (source worktree, lane) in a two-tier layout:**
  - Remote workspaces are keyed by (source worktree, lane), so parallel lanes stay race-free with warm incremental sync and build caches and no extra workspace lock.
  - Layout under the profile's `remote_root` (exposed to the remote command as `WS_SYS_LOCK_CACHE_PATH`):
    - Project shared directory, one per project per remote host, persisting across worktrees, lanes, and runs: `<remote_root>/Common/<ProjName>/`, exposed as `WS_SYS_LOCK_COMMON_DIR`. It is created if absent, never duplicated per lane or worktree, never a sync target, and never removed by any per-workspace cleanup.
    - Isolated workspace per (worktree, lane): `<remote_root>/Projects/<ProjName>/<WorktreeKey>__<Lane>/`, exposed as `WS_SYS_LOCK_WORK_DIR`. `sync_dirs`, `cwd`, and `fetch_paths` map relative to this directory.
  - `<ProjName>`, `<WorktreeKey>`, and `<Lane>` are validated, sanitized single path segments under the same traversal-rejection rules as Phase 2 path mapping. `<WorktreeKey>` is the sanitized worktree directory name plus a short hash of the local worktree's absolute path, so same-named worktrees from different parents never share a workspace. `<ProjName>` is the sanitized ws project name.
  - Wave 1 (2709) creates both directories automatically and injects the three variables into the remote command environment. Wave 1 does not populate or lock `Common/<ProjName>`: jobs on parallel lanes may use it at the same time, so remote commands must treat it as a shared, concurrency-safe location (for example, tool caches that tolerate concurrent writers).
  - **Deferred to Wave 2 (2709):** automatic project-level `common_sync_dirs` and `prepare` pre-run hooks, serialized under a `common:<ProjName>` lock; automatic cleanup of `Projects/<ProjName>/<WorktreeKey>__<Lane>/` workspaces left behind by removed or relocated worktrees.
  - Known Wave 1 limitation: those orphaned workspaces accumulate on the remote. Correctness is unaffected; operators remove stale `<WorktreeKey>__<Lane>` directories under `Projects/<ProjName>/` by hand, never `Common/<ProjName>/`.
  - **Rejected:** One workspace per worktree plus a whole-run workspace lock - serializes lanes that share a worktree; a fresh workspace per job - loses warm incremental sync and build caches, against `(2675)=a`.

- **Lock controller placement - per-job holder, not the daemon (design-review fix):**
  - The lock controller (`Acquire`, lease heartbeat, `Fence`, `Release`) for a hosted `ws/exec.locked` job runs as the job holder's child (`ws-mcp lock` in controller mode), the same code as the standalone CLI. The daemon only projects state. Every holder-stop path fences the domain before the holder exits.
  - **Rejected:** A daemon-resident lock coordinator - the prototype `Lease` heartbeat and record handle live only in the acquiring process and cannot be taken over, so a daemon restart would wedge held lanes (R5 forbids auto-fencing a live holder) and orphan queued `exec_id`s, which breaks the hosted-job restart survival that `(2676)=a` reuses.

- **(2705) `rsync` and `tar`/hash-delta transfers share the single SSH session as framed sub-channels:**
  - The remote worker's nonce-framed protocol carries multiplexed byte sub-channels next to control and output frames. For `rsync`, the local controller runs `rsync -e <ws-mcp bridge>`, whose stdio the controller forwards as a sub-channel; the remote worker spawns the matching `rsync --server` and pipes its stdio into that sub-channel. The `tar`/hash-delta fallback and `fetch_paths` use the same sub-channel mechanism. No second SSH connection is opened.
  - Uncertainty: `rsync`'s remote-shell argv handling through a bridge command needs an early Phase 2 spike on macOS and Windows clients; if the bridge proves unworkable, that is a `revise` trigger, not a licence to open a second SSH session.
  - **Rejected:** SSH `ControlMaster` multiplexing - unsupported by the Windows OpenSSH client; a separate short-lived SSH connection for `rsync` - contradicts the confirmed single-SSH-session decision `(2675)=a`.

## Constraints

- **Required Manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first: zero devenv-specific hostnames, ThinkPad/w5090 names, or `D:/sys_lock.sh` assumptions in shipped code, schemas, UI, or playbooks)
  - `ai-docs/manuals/wsflow-mirroring.md` (if touching `agents-plugin-wsflow/` config manifests or playbooks)
  - `ai-docs/manuals/ws-mcp.md` (MCP tool schemas, `toolsot` codegen, holder/exec operational invariants)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification for MCP, config, SSE, and lock format)
  - `ai-docs/manuals/performance.md` (memory-only queue projections in daemon, no idle daemon-side timer, 0-open steady-state lock scans, bounded lock directory GC; the `wslock` waiter directory poll inside a waiting controller is the one accepted timer)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, zero `time.Sleep` test flakes)
  - `ai-docs/manuals/config-settings-ui.md` (settings catalog, global-only scope registration, all 11 i18n locale tables)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, canonical CSS tokens, zero hardcoded hex colors)
- **Out of Scope (Deferred to Wave 2):** OS process priority demotion (`BELOW_NORMAL_PRIORITY_CLASS`, `nice`, `taskpolicy -b`), CPU core affinity, Job CPU-rate limits, and `GOMAXPROCS`/`CARGO_BUILD_JOBS` env injection (`(2526)=a`); K-slot lanes (`max_concurrent > 1`), live slot-limit changes, `max_cores` throttling, force-start, and queue reorder (2703); project-level `common_sync_dirs` and `prepare` pre-run hooks for `Common/<ProjName>`, and automatic cleanup of orphaned remote workspaces (2709).
- **Stage 2 Prototype Reuse:** Commit `400f0e3e4daef20cd233233433bbaf01f347b1a9` on local branch `impl/develop/wslock-stage2-prototype` already contains the Stage 2 verified `agents-plugin-tool/internal/wslock/` package (15 Go files, ~6,920 LOC) passing:
  - APFS 3,000,000 scans / 7,890,000 churn ops (0 misses)
  - NTFS 500,000 scans / 1,375,442 churn ops on Windows 10.0.26300.9974 (0 misses)
  - `FileRenameInformationEx` vs hostile non-`FILE_SHARE_DELETE` scanner (2,000/2,000 PASS, 20,012 retries, 0 errors)
  - `Global\wslock-*` Job self-assign, child containment, `CREATE_BREAKAWAY_FROM_JOB` denial, post-exit cleanup (PASS)
  - `N=3` BFS model checker (375,152 states, `genCapHits=0`, 0 violations; negative controls B/D/E/F/G all detected)
  - 1,000-acquisition GC/IO budget (peak 2 directory entries, 0 steady-state opens)
  - macOS `-race -count=3` PASS and real ThinkPad Windows `-test.v -test.count=5` **130/130 top-level + 220/220 subtests PASS (0 FAIL, 0 SKIP)**
  Phase 1 should absorb this verified `internal/wslock` implementation directly rather than rewriting the protocol from scratch.
  (2707) These figures are sourced from the `### Verified Findings` ledger of `261205-research-exec-resource-governor-and-remote-sys-lock` (raw run logs are not tracked); the prototype file count and size were independently confirmed at `400f0e3e4d`. Phase 1 re-runs the package suite on `develop` rather than relying on them.
- **No Machine-Local Leaks:** Remote SSH host profiles MUST be global-only (`wsconfig` `ScopeGlobal`) and rejected on repo/project scope writes (`internal/wsconfig/resolver.go`).

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/mcp/config_registry_lookup.go`, `agents-plugin-tool/internal/mcp/config_tuning_catalog.go`, `agents-plugin-tool/internal/mcp/computer_use_config.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)

## Prior Art

- **Hosted Exec Pipeline:** `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`, `internal/mcp/server_schemas.go` (`go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go`), `internal/mcp/server_dispatch.go` (`callExec`), `internal/mcp/server_exec_hosted.go`, `internal/execjob/hosted.go` (`HostedLaunch`, `HostedView`), `internal/execjob/hosted_launch.go`, `internal/execjob/hosted_ops.go` (`Stop`, `Write`, `Tail`, `ReadSlice`, `List`).
- **Native CLI Subcommands:** `agents-plugin-tool/cmd/ws-mcp/main.go` early native switch (`holderMain` pattern) before hosted CLI fallback.
- **Global-Only JSON Profile Config Precedent:** `internal/mcp/config_registry.go` (`config.tune` JSON-object validation + lead authority), `internal/wsconfig/scope.go` (global-only registration), `internal/wsconfig/config.go` (`Overrides map[string]string`).
- **Bottom-Right Status Pills, SSE & Exec HUD:** `internal/wsdashboard/assets/dashboard.tmpl` (`#slot-bot-right`, `#ephemeral-trigger`, `#holders-trigger`), `internal/wsdashboard/ephemeral_calls.go` & `sse.go` (`ephemeral-calls` local-only SSE wake on `/rail/events`), `internal/wsdashboard/assets/dashboard-holders.js` & `daemon_http.go` (Holders drawer & routes), `internal/wsdashboard/exec_hud.go` & `assets/dashboard-exec-hud*.js` (`/exec/jobs` + `execjobs` SSE revision).

## Prior Decisions

- 261205-research-exec-resource-governor-and-remote-sys-lock (2026-12-07, commit 008312b2c): "Owner approved (2692)=a to promote ws/exec.locked to ready/ immediately after ThinkPad real-Windows verification passed" — bearing: supports
- 0136f0f3b (2026-12-06, commit): "T0: a new scalar overrides-map key (wsconfig/config.go:44-47,121) preserves the existing storage contract; old readers ignore the unused key. No protocol/schema boundary added." — bearing: supports
- 261020-feat-worktree-profiles (2026-10-20, commit 1cdd2f6f7): "structured_overrides is a separate member because an older ws decodes overrides as map[string]string and would fail the whole resolution on an object" — bearing: constrains
- e73ed082b (2026-09-17, commit): "Global-only items bypass the repo overlay via getGlobalOnly, unchanged." — bearing: constrains
- 260619-feat-ws-layered-config-scope-substrate (2026-06-19, commit 6b3ea8002): "Generic overlay: Overrides map[string]string per Lead Decision 4." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslock/, internal/execjob/, internal/mcp/, internal/wsconfig/, internal/wsdashboard/, cmd/ws-mcp/ (all under agents-plugin-tool/) |
| scope.surface | cross-module | New public MCP exec.locked, native CLI lock and remote worker, HTTP/SSE fields, global profile config, and shared filesystem lock protocol |
| scope.new_public_symbol | yes | ws/exec.locked; ws-mcp lock; Snapshot helper planned in Phase 1 |
| scope.new_type_contract | yes | exec.locked argument sketch; queued HostedView metadata; remote profiles and nonce-framed remote-worker messages |
| scope.test_surface | new-files | Prototype wslock/*_test.go at 400f0e3e4d to import; new contention, remote transport and browser acceptance tests required by Phases 1–3 |
| complexity.reuse_points | confirmed | Read prototype lock.go, platform.go and OS domain code at 400f0e3e4d; current server_exec_hosted.go, hosted_ops.go, ephemeral_calls.go and sse.go provide lifecycle and revision patterns |
| complexity.side_effect_risk | high | Fencing terminates process trees; remote sync and fetch mutate workspaces and artifacts |
| risk.correctness | high | Cross-process exclusion, PID identity, cancellation and domain emptiness must hold across three operating systems |
| risk.fit | high | Standalone CLI and remote-host locks must become visible in a memory-only daemon projection; Wave 1 capacity is exclusive per lane, read from a per-PC profile (2703) |
| risk.test | high | Native Windows containment and filesystem churn plus real SSH cancellation cannot be established by loopback tests alone |
| risk.security_or_contract | high | Remote bootstrap, sync traversal, read-only authority, manual process termination and cross-version protocol/config contracts |

## Phases

### Phase 1: `internal/wslock` Integration, `ws-mcp lock` CLI, and Local `ws/exec.locked` MCP Tool

Land the Stage 2 verified `internal/wslock` folder-queue engine onto `develop`, expose a standalone `ws-mcp lock` CLI subcommand, and wire local `ws/exec.locked` through the hosted `execjob` lifecycle.

**Scope:**
1. **Land `internal/wslock`:** Absorb the verified `agents-plugin-tool/internal/wslock/` package from `impl/develop/wslock-stage2-prototype` (`400f0e3e4d`), ensuring clean package-level doc comments, lane subdirectory scoping beneath the anchored lock root (`<lock-root>/<sanitized-lane>/`, rejecting path traversal), and exported inspection/snapshot helpers (`Snapshot()` returning active holders, queued waiters, boot/identity metadata, and liveness without breaking 0-open steady-state scans). Remove the prototype's environment-based `os.UserHomeDir()` fallback when `user.Current()` fails: fail closed instead, per the OS-anchored lock root decision.
   - **Per-PC lane profile reader (2703):** read `~/.werkschaft/sys_lock_profile.json` through the same OS-anchored home lookup. A missing, unreadable, or malformed file falls back to exclusive defaults. Parsing ignores unknown fields and reserves `max_cores`/`priority`. When the file asks for `max_concurrent > 1` or sets `max_cores`, surface a non-fatal notice and clamp to `1`. The reader is shared by the lock controller (hosted and standalone `ws-mcp lock`) and (Phase 2) the remote worker.
   - **API gaps to close while landing:** export domain start/open so `cmd/ws-mcp` can drive them, with domain start accepting a caller-supplied domain UUID; keep one `Lock` instance per attempt (the prototype returns `ErrBusy` on a second `Acquire`); let `Fence` act on a peer not yet loaded by this instance by loading it through `Snapshot` first (the prototype returns `os.ErrNotExist`); give the supervisor's start signal its own channel, never the payload's stdin, which `stdin_open`/`exec.write` own.
2. **Lock Controller under the Hosted Holder (`cmd/ws-mcp`, `internal/execjob`):**
   - The lock controller (`Acquire`, lease heartbeat, `Fence`, `Release`) runs in the per-job holder process, as the holder's child running `ws-mcp lock` in controller mode. It never runs in the daemon, so a locked job outlives a daemon restart or upgrade exactly like an `exec.shell`/`exec.run` job (`internal/execjob/hosted.go`: one holder per job; `Start` re-attaches predecessors' jobs).
   - `HostedLaunch` pre-generates the domain UUID, records it with `lane`/`profile`/`eta` in the job's start metadata, and passes it to the controller. A queued job receives a standard `exec_id` immediately, and `HostedView` reports `lock_state` (`queued` with `queue_position` derived from the (2704) lane snapshot, then `running`, then `done`/`stopped`). Completion and cancellation wake the caller exactly as `exec.shell`/`exec.run` do.
   - Enforce the real-Windows-proven lifecycle inside the controller: spawn the contained domain supervisor before `Lock.Acquire`, run the payload inside the domain, and on normal exit or stop explicitly `Fence(ctx)`/drain the domain before `Lease.Release()`. A stop while queued cancels `Acquire` without entering the critical section; a stop while running fences the domain, then releases.
   - **Every holder-stop path must fence first:** the controller handles the holder's stop signal (SIGTERM on Unix, the holder's stop path on Windows) by running `Fence` then `Release` before it exits, because the `Setsid` supervisor does not receive the holder's `killpg`. Holder escalation to SIGKILL waits for that fence within a bounded grace. This covers `exec.stop`, `Start` stopping an exec holder no job owns, and the `StopAll` full quit of `261122-feat-werkschaft-tray-notifications-full-quit`, whose survivor check must count a locked job's non-empty domain as a survivor so an incomplete stop is reported.
   - The daemon keeps only the memory-only (2704) projection plus a revision counter (zero per-tick disk writes) and rebuilds it after a restart.
3. **MCP Tool & Codegen (`ws/exec.locked`):**
   - Declare `exec.locked` in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` matching the agreed literal parameter sketch (`cmd`/`exe`/`args`/`cwd`/`env`/`stdin`/`stdin_open`/`async`/`max_bytes`/`lane`/`profile`/`eta`/`sync_dirs`/`fetch_paths`; reject `profile != null` with a clear structured "Phase 2 not yet enabled" or implementer-safe validation until Phase 2 lands; enforce mutually exclusive `cmd` vs `exe` and read-only worker authority checks matching `exec.shell`/`exec.run`).
   - Run `go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go` (no hand-editing `tools_generated.go`) and wire dispatch in `server_dispatch.go` + `server_exec_hosted.go`.
4. **Native CLI Subcommand (`ws-mcp lock`):**
   - Add `lock` to the early native switch in `cmd/ws-mcp/main.go` (independent of hosted CLI fallback) so external scripts and native-Bash workflows can acquire the same `<lock-root>/<lane>/` folder queue and run a command inside a contained OS domain with identical mutual exclusion.
   - Per (2704), the controller (standalone or hosted) sends a best-effort, fire-and-forget localhost wake to a running daemon on publish, acquire, and release; a missing or unreachable daemon is ignored and never changes lock behavior. The receiving route lands in Phase 3; until then the wake is a harmless no-op.

**Verification:**
- `cd agents-plugin-tool && go test -race ./internal/wslock/... ./internal/execjob/... ./internal/mcp/... ./cmd/ws-mcp/...`
- Verify `ws-toolgen -check` and re-running `go generate ./internal/mcp` produces zero diff.
- Multi-process contention tests covering: queued job cancellation via `exec.stop`, running job fencing via `exec.stop`, sequential FIFO handoff across two concurrent `ws/exec.locked` callers, `ws-mcp lock` contending with hosted `ws/exec.locked` on the same lane, `ws-mcp lock` running to completion with no daemon reachable, and `GOOS=windows go vet ./...`.
- T0 store check: a `HostedStore` row carrying the new locked-job fields decodes under the pre-change row shape, and the re-attach path settles the job normally when the lock fields are ignored.
- Daemon replacement test: with one locked job queued and another running on the same lane, replace the daemon; both `exec_id`s settle normally, the queued job acquires after the running one releases, and the restarted daemon's projection shows both correctly.
- Holder-stop tests: `exec.stop`, an unowned-holder stop at `Start`, and `StopAll` each leave the locked job's domain empty (no surviving payload grandchild) and its lane released; `StopAll` reports a survivor if a domain cannot be fenced.
- Native Windows acceptance (recorded in the Result): the `internal/wslock` suite and the locked-job contention, replacement, and holder-stop tests pass on a real Windows host, including a `wslock` named job nested inside the holder's unnamed `KILL_ON_JOB_CLOSE` job (`internal/wsholder/holder.py`).
- The full `internal/wslock` package suite passes on `develop` (not only at `400f0e3e4d`), including a lock-root resolution test that fails closed when the OS user lookup fails.
- Profile reader unit tests (2703): absent file means exclusive defaults with no notice; a valid file with `max_concurrent: 1` loads cleanly; `max_concurrent > 1` or `max_cores` load without error, emit the notice, and clamp to `1`; unknown fields alone load silently with no notice; a malformed file falls back to defaults with the notice. A contention test confirms that two holders on one lane are still serialized while two different lanes run in parallel, even when the profile asks for `max_concurrent: 2`.

### Result (0c0fdbab2) - 2026-12-07

**Landed** (`50b52ac78..0c0fdbab2`):

- `248d744b2`: verbatim absorb of `agents-plugin-tool/internal/wslock/` from `400f0e3e4d`.
- `d51f8916e`: API spine.
  - Lock root and lanes:
    - `Root()` fails closed with no `os.UserHomeDir()` fallback; its OS lookup is injectable for the fail-closed test.
    - `NormalizeLane`/`ValidateLane`/`LaneDir`/`ListLanes`: `""`→`default`, case fold, `[a-z0-9._-]{1,64}`, no leading or trailing `.`, no Windows reserved names.
  - `StartDomain(cmd, id)`/`OpenDomain`/`InitializeSupervisor`.
  - `Lock.Snapshot` keeps 0 opens and 0 reads in steady state; only the mtime stats used for suspicion remain.
  - `Lock.Fence(ctx, id)` loads an unseen peer through `Snapshot`.
  - `ErrAccessDenied` wraps Windows `ERROR_ACCESS_DENIED` and Unix `EPERM`.
  - `StartGate`: a separate start channel (`WSLOCK_START_CHANNEL`, `ExtraFiles` / an inheritable Windows handle), never the payload's stdin.
  - `SupervisorMain`.
  - Profile reader (2703): `ProfilePath`/`LoadProfile`/`Profile.Effective`.
- `acb6a792f`: CLI, supervisor, and wake.
  - Commands:
    - `ws-mcp lock [--lane] [--eta] [--domain] [--lock-root] [--profile-file] -- PROGRAM [ARGS...]`
    - Hidden `ws-mcp lock-supervisor`.
    - Both live in the early native switch.
  - Controller order: supervisor before `Acquire`, then `Fence` before `Release` on both normal exit and stop.
  - Exit codes:
    - The payload's code passes through.
    - Stop: Unix 128+signo, Windows 1.
    - Usage, root, or lane errors: 2. Protocol or fence errors: 3.
  - Best-effort `POST /locks/wake` (`wsdashboard.SendLockWake`, 250 ms per request, 800 ms final flush); the route lands in Phase 3.
  - `wslock.(*Lock).ReapIfDead`.
- `cf71a0592`/`a775c97e8`/`18d9afe10`/`eecd32366`: hosted `ws/exec.locked`.
  - `execjob.LockSpec`/`HostedLaunch.Lock`.
  - Additive `HostedJobRow` columns `LockDomain/LockLane/LockProfile/LockETA/LockNotice` (`user_version` unchanged).
  - `HostedView.LockState/QueuePosition`.
  - `HostedOptions.LockBinary/LockRoot/LockProfileFile/Locks`.
  - New memory-only projector `internal/wslockview` (2704). It has no ticker and no watcher, and its revision bumps only on change.
  - MCP `exec.locked`: `toolsot/02_execution.d.ts`, regenerated; schema 1260 B, under the 1450 B cap.
  - A non-null `profile`, and `sync_dirs`/`fetch_paths` without a profile, are refused with a structured message until Phase 2.
- `323386009`/`ceffe40be`: holder-stop fencing.
  - Lock identity is kept in the holder session.
  - An unowned holder is stopped at `Start`, with `Untrack`→`ReapIfDead` applied only on OS-proven Dead.
  - Detached legacy stops get identity-guarded TERM grace.
  - `StopAll` survivor check: optional `SetDomainSurvivors` on `holderhub.Hub` and `wsholder.Manager`, read-only `Projector.DomainEmpty`, and additive `remaining[].lock_domain`.
  - Separate fix: `stopGone` no longer drops orphan identity on `ErrUnknownHolderIncomplete`.
- `0c0fdbab2`: Windows portability of `TestHostedLockWrapsOnlyTheSpawn`. The payload is now the test binary, because Windows has no `echo` executable.

**Verification** (full output read):

- `go test -race -count=1 -timeout 30m ./internal/wslock/... ./internal/wslockview/... ./internal/execjob/... ./internal/wsholder/... ./internal/holderhub/... ./cmd/ws-mcp/...`: PASS at `ceffe40be`.
  - Times: wslock 10.5 s, wslockview 1.5 s, execjob 51.2 s, wsholder 22.4 s, holderhub 9.3 s, cmd/ws-mcp 383.6 s.
  - `0c0fdbab2` re-ran `-race -run TestHostedLock ./internal/execjob/`: PASS.
- `./internal/mcp/...` full race: 1114.8 s.
  - The only failure was `TestImplMergeCleanupFailureSurfacesDiagnostic`: the host `git rev-parse` subprocess crashed with SIGSEGV. It passes in isolation.
  - Earlier full runs showed the same host git SIGSEGV in other unrelated tests (`TestMergeSizeAttributeOverrides`, `TestReleaseWorktreeLegacyAndVanishedProfile`); each passes in isolation. This is an environmental flake, and no unrelated tests were edited.
- `go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go -check`: rc 0. `go generate ./internal/mcp && git diff --exit-code`: zero diff.
- `GOOS=windows go vet ./...`, `GOOS=linux go vet`, native vet, and `go build ./...`: PASS.
- Timer-debt guard (`wstestutil` short, with CI unset and `CI=1`): PASS, with zero new `time.Sleep`/`time.After`.
- `scripts/ci-test-shard.sh verify` (full and lite): no gaps.
- LF-only, and every authored file is under 40,960 B (largest 35,074 B).
- Contention coverage:
  - Native CLI (L2): FIFO sentinel; cross-lane rendezvous under a `max_concurrent: 2` clamp; TERM while queued and while running; background grandchildren fenced; no-daemon completion.
  - Hosted (L3a): FIFO and cancellation.
  - `TestHostedLockedStandaloneCLIContention`: CLI → hosted → CLI.
  - `TestHostedLockedDaemonReplacement`.
  - `TestHostedLockedUnownedHolderAtStart`.
  - `TestHostedLockedStopAllDomains`.
  - `TestHostedLockedStopAllReportsDomainSurvivor`.
  - T0: `TestHostedLockStoreT0OldReaderSettles`.
- Native Windows acceptance (ThinkPad, Windows 10.0.26200, Go 1.26.2, isolated scratch directories):
  - At `ceffe40be`: `go test -count=1 ./internal/wslock/... ./internal/wslockview/... ./internal/holderhub/...` PASS.
  - At `ceffe40be`: `go test -count=1 -run Lock -v ./cmd/ws-mcp/` PASS. This includes all six real-Core-holder lifecycle tests, which run the `wslock` named `Global\wslock-<uuid>` job nested inside the holder's unnamed `KILL_ON_JOB_CLOSE` job.
  - At `0c0fdbab2`: `go test -count=1 -run Lock -v ./internal/execjob/` PASS (all lock tests, 0.994 s).

**Decisions:**

- Production holders are the Go Core (`holderhub`), so the nested-job acceptance ran against the Core's unnamed job, not `holder.py`, which stayed untouched (legacy). Unix-only CLI tests and `holder.py` tests stay build-gated to Unix.
- The row's `Argv`/`Display` hold the payload. Only the holder spawn argv is wrapped as `ws-mcp lock --domain … --`, so approvals and listings show the user's command.
- The 1450 B per-tool schema cap was kept, and the descriptions were shortened instead.
- Trailing-dot lanes are rejected: Win32 strips trailing dots, so `heavy.` would alias `heavy`.
- The full `internal/wsdashboard` suite showed a load-only flake (`TestBoardItemStatesEventsTouchNoFiles` passes 3/3 in isolation). Phase 3 re-verifies that suite with a longer `-timeout`.

#### Edition (119cc9c42) - 2026-12-07

- Hosted lock wiring from this phase disabled all hosted exec when the lock root or projection failed to open. On native Windows this made `TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement` fail.
- `119cc9c42` corrects this: only `exec.locked` and the projection degrade. Hosted exec stays available, with a logged notice.
- Covered by `TestHostedExecOpensWithoutLockProjection`.

### Phase 2: Global-Only Remote SSH Profiles, Single-Session Remote Worker & `sync_dirs`/`fetch_paths`

Extend `ws/exec.locked` (when `profile` is set) to execute against named machine-local SSH hosts using a single SSH session, the built-in Go remote worker (no shell scripts), and `rsync`-first incremental directory sync with SSH-piped tar/hash-delta fallback.

**Scope:**
1. **Global-Only Remote Profile Config (`internal/wsconfig`, `internal/mcp`):**
   - Register a global-only config key (e.g. `exec.lock_profiles`) in `config_registry.go` and `wsconfig/scope.go` storing a validated JSON map of named profiles (`host`, `user`, `port`, `identity_file`, `remote_root`, `keepalive_sec` defaulting to `60`, `remote_bin_path`, `sync_excludes`, `os_hint`) inside `Overrides map[string]string` (T0).
   - Reject writes to repo/project/worktree scopes; keep validation strict: no shell metacharacters in profile fields used for argv, no value beginning with `-` in `host`, `user`, or `identity_file` (blocks `-oProxyCommand=…` option injection), and `--` always passed before the SSH destination.
   - Update `config_tuning_catalog.go`, dashboard config routes/settings metadata, and all 11 `internal/wsi18n/tables/*.json` locale tables per `ai-docs/manuals/config-settings-ui.md`.
2. **Built-in Go Remote Worker & Hash-Verified Bootstrap (`cmd/ws-mcp`, `internal/wslock`):**
   - Add a native `ws-mcp lock-remote-worker` (or `ws-mcp lock --remote-worker`) subcommand communicating over stdin/stdout with nonce-framed JSON control messages and multiplexed byte sub-channels per (2705) (**no PTY**, no second SSH connection): handles target-host lock acquisition (`internal/wslock`), heartbeat/keepalive (`M=60s` default silence watchdog), critical-section directory sync/swap, command execution with remote output spooling + streaming back to the local `execjob` ring, artifact fetch, and guaranteed domain fence + release on cancel/disconnect.
   - The remote worker reads the remote host's own `~/.werkschaft/sys_lock_profile.json` (2703) through the shared Phase 1 reader, never the controller's local file, and relays any clamp notice over the framed stream.
   - Support automatic hash-verified binary push to bare remote hosts when a matching `ws-mcp` is absent (cached under the remote user's cache dir). "Matching" means the same release version and framed-protocol version, not the local file hash: the controller obtains the remote's `ws-mcp-<os>-<arch>` through the launcher's existing release download and verifies it against `SHA256SUMS` (`ai-docs/manuals/ws-mcp.md`, release assets), then confirms the hash again on the remote after the push. A source-built or unreleased controller version has no release asset: fail with guidance to set `remote_bin_path` instead of pushing the local binary to a different OS.
3. **Incremental `sync_dirs` & `fetch_paths` Engine:**
   - Start with a spike proving `rsync -e <ws-mcp bridge>` through a framed sub-channel (2705) on macOS and Windows controllers; a failed spike is a `revise` trigger for this phase.
   - Implement `rsync` transport when `rsync` is detected on both local and remote hosts.
   - Implement automatic fallback to SSH-piped incremental `tar` + content-hash delta manifest for hosts without `rsync` (including stock Windows OpenSSH).
   - Execute sync inside the remote critical section (or stage outside + atomically swap inside the critical section) and retrieve `fetch_paths` before releasing the remote lock. The remote workspace that sync targets is keyed per (2708).
   - **Remote layout (2708)/(2709):** before sync, the remote worker creates `<remote_root>/Common/<ProjName>/` and `<remote_root>/Projects/<ProjName>/<WorktreeKey>__<Lane>/` if absent, rejects any token that is not a single safe path segment, and injects `WS_SYS_LOCK_CACHE_PATH`, `WS_SYS_LOCK_COMMON_DIR`, and `WS_SYS_LOCK_WORK_DIR` into the remote command's environment. Sync never writes to or deletes from `Common/<ProjName>`.
   - **Path mapping and traversal rules:** `cwd`, `sync_dirs`, and `fetch_paths` are relative to the local worktree root and mirror to the same relative paths under `WS_SYS_LOCK_WORK_DIR`; a fetched path lands at the same relative path under the local worktree. Reject absolute paths, `..` segments, and any symlink or archive entry that resolves outside the tree, on both the sending and the receiving side, for `rsync`, the `tar`/hash-delta fallback, and `fetch_paths` alike.
   - Wire remote lock status (`queued`, `syncing`, `running`, `fetching`, remote holder identity) and the remote lane snapshot (2704) into the job's lock view: the holder-run controller includes them in its (2704) wake payload, and the daemon caches them in memory until the job exits. After a daemon restart a remote job's lock detail is refreshed by its next wake.
   - A dashboard fence of a remote holder (Phase 3) opens one SSH session that runs the remote worker's fence command for that attempt.

**Verification:**
- Unit and loopback/fake-SSH-transport integration tests covering: global-only config rejection on repo scope, nonce framing against noisy remote stdout/stderr, controller silence keepalive timeout cleanup, `rsync` path + `tar`/hash-delta fallback parity (adds, edits, deletes, excludes, `fetch_paths`), remote cancellation while queued and while running, path-mapping rejections (absolute paths, `..`, escaping symlinks and archive entries on both sides, for sync and fetch), SSH profile values beginning with `-` rejected, remote layout (2708)/(2709) (both directories auto-created on first run; `Common/<ProjName>` shared and persisted across two worktrees and two lanes, and untouched by sync deletes; separate `<WorktreeKey>__<Lane>` workspaces for different lanes and for same-named worktrees from different parents; the three `WS_SYS_LOCK_*` variables present in the remote command environment; unsafe `<ProjName>`/`<WorktreeKey>`/`<Lane>` tokens rejected), two parallel lanes syncing the same worktree without touching each other's workspace, binary bootstrap selecting and verifying the remote OS/arch release asset (and failing with `remote_bin_path` guidance for an unreleased build), the remote worker applying the remote host's own lane profile (not the controller's) and relaying its clamp notice, `rsync` and fallback traffic sharing one SSH session (no second connection), a T0 round trip proving a config file carrying the profile key loads under the pre-change `Overrides map[string]string` decoder and keeps the key on save (2706), and `wsi18n` 11-locale key parity.
- `cd agents-plugin-tool && go test -race ./internal/wsconfig/... ./internal/wslock/... ./internal/execjob/... ./internal/mcp/... ./internal/wsi18n/... ./cmd/ws-mcp/...`
- `GOOS=windows go vet ./...`
- Native remote acceptance (recorded in the Result, because loopback and fake-SSH tests cannot establish it): over real SSH from a macOS or Linux controller to a stock Windows OpenSSH remote, and to a Unix remote, demonstrate binary bootstrap, the `rsync` path where available and the `tar`/hash-delta fallback on Windows, cancellation while queued and while running, controller disconnect mid-run (remote domain fenced and lane released), and `fetch_paths` retrieval.

### Result (119cc9c42) - 2026-12-07

**Landed** (`ff1538089..119cc9c42`):

- `0d4f20558`: global-only `exec.lock_profiles`.
  - A JSON map of named profiles stored as a string in `Overrides`.
  - Fields: `host`, `user`, `port`, `identity_file`, `remote_root`, `keepalive_sec` (default 60), `remote_bin_path`, `sync_excludes`, `os_hint`.
  - Writes to repo, project, and worktree scope are refused.
  - Argv fields refuse shell metacharacters. `host`, `user`, and `identity_file` refuse a leading `-`, and `--` always precedes the SSH destination.
  - Settings catalog, config routes, and all 11 locales updated.
  - The key is excluded from config transfer.
  - T0 round trip: the pre-change `Overrides map[string]string` decoder loads the key and keeps it on save.
- `450dd8899`: framed transport in the new `internal/wslockremote` package.
  - A nonce-framed mux over one connection: control, output, and multiplexed byte sub-channels.
  - Noisy stdout and stderr before the nonce are tolerated.
  - The `ws-mcp lock-bridge --socket S --token T` sub-channel bridge.
  - (2705) spike: `rsync -e "<ws-mcp> lock-bridge …"` passed on macOS and native Windows controllers, so no revise was triggered.
- `3cb71cb32` and `951174e0b`: confined sync and fetch engine.
  - Transfers: `rsync` sub-channel, or `tar` plus a content-hash delta manifest (`tar_push`). Fetch always uses `tar_pull`.
  - On both sides it rejects absolute paths, `..`, escaping symlinks, escaping archive entries, and absolute symlink targets. Symlink targets travel in slash form.
  - Parity tests cover rsync vs fallback for adds, edits, deletes, excludes, and fetch.
- `b9e569ab0`: `ws-mcp lock-remote-worker`.
  - Acquires the lane on the remote, reading the remote host's own `sys_lock_profile.json` and relaying its clamp notice.
  - Uses the (2708)/(2709) layout: `<remote_root>/Projects/<proj>/<WorktreeKey>__<lane>` and `<remote_root>/Common/<proj>`. `WorktreeKey` is the sanitized basename plus 8 hex digits of the path hash.
  - Injects `WS_SYS_LOCK_CACHE_PATH`, `WS_SYS_LOCK_COMMON_DIR`, and `WS_SYS_LOCK_WORK_DIR`.
  - Runs sync and fetch inside the critical section.
  - The silence watchdog fences and releases on cancel or disconnect.
- `7b210cd3e`: controller `ws-mcp lock --profile P --project X [--worktree] [--cwd] [--sync]… [--fetch]… [--shell] [--lane] [--eta] -- payload` over one SSH session.
  - Exit codes: payload passthrough; 2 usage; 3 connection or protocol; signal 128+N.
- `c68505abc` and `2f01abcd7`: hash-verified bootstrap.
  - Probes the remote OS and arch.
  - Downloads `ws-mcp-<os>-<arch>` from release tag `v<controller version>`, or from the `WS_MCP_RELEASE_BASE_URL` mirror, and checks it against `SHA256SUMS`.
  - Copies with `scp -O` to a temp file, re-hashes on the remote (`sha256sum` / `certutil`), then renames into the remote user cache.
  - A dev or unreleased controller fails with `remote_bin_path` guidance.
  - Machine-local host-platform hint cache.
- `1ed37538c` and `3dbd00b05`: hosted remote wiring.
  - MCP `exec.locked` accepts `profile`, `sync_dirs`, and `fetch_paths`, validated before approval. The schema stays under 1450 B; generated files were regenerated.
  - `LockSpec` gains Sync, Fetch, Project, Worktree, RemoteCwd, and Shell.
  - `POST /locks/wake` (endpoint bearer, loopback, no Origin, 1 MiB bound, old bodies accepted) landed here, ahead of Phase 3.
  - The projector gains `State.Remote` (per-profile lanes and attempts). Its status values are queued(pos), syncing, running, and fetching.
  - `Daemon.LockService()` gains `RemoteFence` and `RemoteSnapshot`. `wslockremote.ErrAccessDenied` exists so Phase 3 can map it.
- `65f225cb4` (Windows fix): bootstrap caches and `file://` mirrors are read by OS path. `lockFileURLPath` handles drive and UNC forms. Test: `TestLockBootstrapFileURLPaths`.
- `119cc9c42` (fix to Phase 1 wiring): hosted exec stays available when the lock root or projection cannot open; only `exec.locked` and the projection degrade.
  - Found on native Windows, where `TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement` failed at head but passed at base.
  - New test: `TestHostedExecOpensWithoutLockProjection`.

**Verification** (full output read):

- `go test -race` per package:

  | Package | Result |
  |---|---|
  | execjob | 51.6 s |
  | wslockremote | 6.8 s |
  | wsconfig | 30.9 s |
  | wsi18n | 82.6 s (11-locale parity) |
  | wslockview | 1.6 s |
  | wsdashboard `Lock\|Remote\|Wake\|Exec` | 74.7 s |
  | cmd/ws-mcp | 316.7 s |
  | full `./internal/mcp/...` | 900.0 s |

  All PASS after mechanical refreshes of stale `exec.locked` description fixtures.
- At `119cc9c42`, these re-ran race and PASS: `TestHostedExecOpensWithoutLockProjection`, `TestWerkRejoins…`, `TestHostedExecLinkAcks`, and the bootstrap tests.
- Other gates, all PASS:
  - `ws-toolgen -check` / `go generate` zero diff.
  - `GOOS=windows go vet ./...`, native vet, and build.
  - `wstestutil` timer-debt guard with CI unset and `CI=1`; zero new `time.Sleep`/`time.After`.
  - `scripts/ci-test-shard.sh verify` (87 packages).
  - LF-only; every authored file under 40,960 B. Generated `tools_generated.go` and `tools_golden.json` are exempt.
  - `git diff --check`.
- Native Windows (ThinkPad, Windows 10.0.26200, Go 1.26.2, isolated scratch directories):
  - `wslockremote` spike, parity, and overlapped-pipe tests PASS at `951174e0b`. The worker passed at `b9e569ab0` and the controller at `7b210cd3e`.
  - At `65f225cb4`: `wslockremote`, `wslockview`, wsdashboard lock/remote/wake/exec tests, and MCP `ExecLocked` PASS.
  - At `119cc9c42`: `TestWerkRejoins…` and `TestHostedExecOpensWithoutLockProjection` PASS.
  - Two remaining failures also fail at base `50b52ac78` and are not caused by this branch:
    - `TestWindowsScriptStdinAndParameters`: the host environment has no `/bin/bash`.
    - `TestSmokeCommandRunsExecutableChecksInOneProcess`: the test archive lacks `ai-docs/AGENTS.md`.
- Native remote acceptance, over real SSH from a macOS controller:
  - Controller built with `-X main.version=0.0.1-canary.77`, using a `file://` release mirror with `SHA256SUMS` and an isolated `WS_CONFIG_HOME`.
  - **Unix remote** (user-mode OpenSSH sshd on loopback):
    - Bootstrap ran probe → download and verify `ws-mcp-darwin-arm64` → `mkdir` → `scp -O` → remote `sha256sum` → `chmod`/rename → worker.
    - Sync took the `rsync` path (`rsync -a --delete -e '<ws-mcp> lock-bridge --socket … --token …' ./src/ wslock:src/`) on the same session.
    - Layout `Projects/accproj/wt-<hash>__acc` plus `Common/accproj` was created, and the three `WS_SYS_LOCK_*` variables were correct.
    - The relative symlink was preserved, and `fetch_paths` returned `out/result.txt`.
    - Steady state: one ssh session per run.
    - Cancellation:
      - Queued run, SIGINT: exit 130; the payload never ran.
      - Running run, SIGTERM: exit 143; the remote heartbeat file stopped growing, and no remote payload process remained.
      - The next run on the lane acquired in 0 s.
    - Disconnect: `kill -9` of the ssh child mid-run gave exit 3 (`remote worker connection lost`). The remote payload stopped, and the next run acquired in 0 s (domain fenced, lane released).
  - **Stock Windows OpenSSH remote** (AMD64, cmd.exe shell):
    - Bootstrap ran probe → download and verify `ws-mcp-windows-amd64.exe` → `if not exist … mkdir` → `scp -O` → `certutil -hashfile` → `move /Y` → worker. The worker was cached under `%LOCALAPPDATA%\werkschaft\ws-mcp\<version>\`.
    - The `tar`/hash-delta fallback ran, with 0 rsync invocations.
    - Layout and `WS_SYS_LOCK_*` were correct, the symlink resolved, and `fetch_paths` returned `out\result.txt`.
    - Steady state: one session.
    - Cancellation:
      - Queued run, SIGINT: 130; never ran.
      - Running run, SIGTERM: 143; the heartbeat stopped.
    - Disconnect: exit 3; the remote payload stopped, and the next run acquired in 1 s. No `ws-mcp.exe` or payload process survived.
  - All scratch caches, host hints, and remote directories were removed afterwards.

**Decisions:**

- Remote code lives in a dedicated `internal/wslockremote` package. The existing `wsremote` package is unrelated.
- New locale strings went into a supplemental i18n file instead of `tables/*.json`. This is a cosmetic deviation; 11-locale parity is enforced.
- `fetch_paths` always uses `tar_pull`; `rsync` is used only for pushing `sync_dirs`.
- Windows remotes never advertise `rsync`, so they always use `tar_push`. MSYS2/Cygwin `rsync` cannot create a symlink before its target and exits 23.
- The release tag `v<controller version>` takes precedence over `runtime.json` `release_tag` when choosing the bootstrap asset.
- If lock setup fails, only `exec.locked` and the lock projection degrade; hosted exec stays available (`119cc9c42`).

**Unresolved (minor):**

- First contact without `os_hint`: the first attempt runs the Unix cache path before probing, and the remote shell's error leaks to stderr (zsh "no such file", or localized cmd.exe "not recognized"). The run then proceeds normally. This is cosmetic.
- Native Windows `TestHostedLockedStopAllReportsDomainSurvivor` failed once under cold-start load (8.08 s). It passed on a full rerun and at `-count=8`, so it is a load flake.

### Phase 3: Bottom-Right `#slot-bot-right` Lock Queue Drawer UI, 1-Click Manual Fencing & Session Exec HUD

Surface machine-global lock slots, active holders, waiting queues, 1-click manual fencing, UAC guidance, and per-session queued badges in the Werkschaft dashboard.

**Scope:**
1. **Daemon HTTP & SSE Surface (`internal/wsdashboard`):**
   - Emit lightweight memory-only `locks` SSE revision wakes on `/rail/events` (matching `ephemeral-calls` local-only pattern — zero polling), driven by the (2704) snapshot sources: `GET /api/locks`, its own jobs' lifecycle transitions, and controller wakes.
   - Add the controller wake route following the machine-wake pattern of `/nudge` and `companionChangedPath`: `POST`, loopback, no Origin, endpoint bearer, listed in `accessExempt` (`internal/wsdashboard/localhost_auth.go`). It triggers a snapshot, caches any remote lock detail in the payload, and bumps the revision only on change. A CLI caller has no browser cookie, so this route must not sit behind the browser Origin/login guard.
   - Add localhost/Origin-guarded HTTP endpoints (`GET /api/locks`, `POST /api/locks/fence`, `POST /api/locks/cancel`) registered in `daemon_http.go`.
   - `POST /api/locks/fence` invokes `Lock.Fence(ctx, attemptID)` (local or via remote profile) with explicit operator authority; when Windows returns `ERROR_ACCESS_DENIED` (e.g. Medium-IL local daemon attempting to fence a High-IL OpenSSH holder), return a structured `uac_elevation_required` code with actionable guidance instead of an opaque 500 error.
   - Extend `/exec/jobs` (`exec_hud.go`) with additive `lock_state`, `queue_position`, `lock_lane`, `lock_profile`, `lock_eta`, and `lock_notice` fields so existing `execjobs` SSE wakes refresh per-session HUD state automatically.
2. **Bottom-Right Pill & Global Lock Queue Drawer (`assets/dashboard.tmpl`, `assets/dashboard-locks.js`, `assets/dashboard-locks.css`, `assets/dashboard-stream.js`):**
   - Insert `#locks-trigger` (`[Lock N/K +Q]` with `N` = lanes currently held, `K` = lanes with a live attempt, `Q` = queued waiters per (2703); hidden or muted when idle) inside `#slot-bot-right` between `#ephemeral-trigger` and `#holders-trigger`.
   - Build the borderless tonal Lock Queue drawer matching existing Holders / Ephemeral drawer tokens (`ai-docs/manuals/dashboard-style.md`): shows per-lane/profile active holders (host, owner session link, PID/domain, elapsed/ETA) and ordered queued waiters.
   - Provide **1-click manual fence** (with inline confirmation guard so accidental clicks cannot kill a live build) for live holders, **cancel** button for queued waiters, and a clear localized **UAC elevation banner** when `uac_elevation_required` is returned.
   - Update per-session Exec HUD (`assets/dashboard-exec-hud.js`, `assets/dashboard-exec-hud-peek.js`) to render inline `Queued #N · <lane/profile>` badges for waiting locked jobs.
   - Add all new UI strings to all 11 `internal/wsi18n/tables/*.json` locale tables.

**Verification:**
- `cd agents-plugin-tool && go test -race ./internal/wsdashboard/... ./internal/wsi18n/...`
- T0 (2706): a test decoding the extended `/exec/jobs` payload with the pre-change struct shape succeeds, and the pre-change `/rail/events` client handler ignores the `locks` event.
- A `ws-mcp lock` holder started with no hosted locked job present appears in the drawer through its wake alone: a test proves that the wake route, unauthenticated by browser cookie, bumps the `locks` revision without any `GET`. A separate test covers the dropped-wake fallback at the next drawer `GET`.
- The T0 decode test covers every additive `/exec/jobs` field listed in the Compatibility Tier.
- Headless Chromium browser acceptance tests (mobile + desktop viewports, light + dark themes) verifying: `#slot-bot-right` pill layout alongside `#ephemeral-trigger` and `#holders-trigger` with zero overlap/overflow, live SSE update on enqueue/acquire/release, 1-click manual fence confirmation flow, `uac_elevation_required` guidance rendering, and session Exec HUD `Queued #N` badge display.
- Frontend bundle build (`node frontend/build.mjs --install` if TS modules touched) + `node --check` on all changed JS files + `GOOS=windows go vet ./internal/wsdashboard/...` + zero-file-op steady-state check on idle `/api/locks` SSE path.
