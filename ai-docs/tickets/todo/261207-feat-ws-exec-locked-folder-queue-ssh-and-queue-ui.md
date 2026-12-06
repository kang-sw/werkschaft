---
title: "ws/exec.locked 폴더 큐 락·원격 SSH 오프로드·우하단 큐 UI 통합 구현"
related:
  261205-research-exec-resource-governor-and-remote-sys-lock: derived Wave 1 actionable implementation ticket from confirmed research decisions (2525)-(2692) and Stage 2 empirical verification
  261204-feat-daemon-review-patrol-two-stage-escalation: shares daemon-level heavy-command concurrency governance goals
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
  - **R7 Immediate Identity & Zero-Open Steady State:** Lock filenames (`v1_<boot>_<ticket:020d>_<uuid>_<generation:020d>_<phase>`) encode version, boot ID, target-host monotonic ticket (`max+1`), UUID, generation, and phase; JSON payload (`{version: 1, identity}`) is published atomically from `.tmp/` via handle-relative `FileRenameInformationEx` (no-close rename, with Windows Server 2016 class-10 fallback) on Windows and `renameat` on Unix. Normal steady-state polling performs **0 file opens**.
  - **G2 Release & G3 Dead-Attempt Peer GC:** Release requires proven domain emptiness (`Empty() == true`), publishes `done`, unlinks prior generations, and unlinks `done` last. Peers garbage-collect OS-proven dead attempts so directory entry count stays `O(1)` (preventing Windows AV scan degradation).
  - **Same-User Security Boundary & UAC Guidance (`(2688)=a`):** Locks operate within a single OS user boundary; when an unprivileged (Medium-IL) local session attempts to fence an elevated (High-IL) SSH holder and receives `ERROR_ACCESS_DENIED`, surface explicit UAC elevation guidance in the UI rather than silently failing or escalating automatically.
  - **Path & Filesystem Defenses:** Lock root is anchored to OS-queried user home (`passwd` `/.ws/locks` on Unix; `FOLDERID_LocalAppData\ws\locks` on Windows) — never environment variables (`$HOME`/`%LOCALAPPDATA%`), eliminating GUI vs OpenSSH path drift. Reject unsafe network/virtual filesystems (NFS, SMB, 9p/WSL `/mnt/c`, FUSE, OneDrive).
  - **Rejected:** Client-clock filenames (vulnerable to Mac↔Windows clock skew); 1-minute `choosing` / delayed-PID grace window (eliminated by R7 + R1); auto-killing live unresponsive holders (risks killing normal local work during Windows Modern Standby); omitting G3 dead-attempt peer GC (causes unbounded directory growth and AV slowdown); allowing `BREAKAWAY_OK` on Windows lock Jobs (breaks domain-emptiness proof).

- **`(2674)=a` + `(2675)=a` — Single-SSH-Session Remote Offload, Go-Only Helper & `rsync`-First Incremental Sync:**
  - Remote execution uses the single Go binary (`ws-mcp` built-in `lock` / remote-worker subcommand; hash-verified binary push to bare remote hosts; **zero shell-script lock implementations**).
  - A **single SSH session** runs the full remote wait → execute → cleanup lifecycle using nonce-framed control messages (**no PTY**), remote output spooling, and a controller silence keepalive defaulting to `M=60s` (configurable per profile).
  - `sync_dirs` uses `rsync` when available and automatically falls back to SSH-piped incremental `tar` + hash-delta on hosts without `rsync` (such as default Windows OpenSSH). Optional `fetch_paths` pulls requested build/test artifacts back after completion. Directory sync executes inside the acquired critical section (or staged + atomically swapped inside the critical section) so concurrent jobs never race on a remote workspace directory.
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
  - `/exec/jobs` and `/rail/events` add optional additive JSON fields (`lock_state`, `queue_position`, `lock_lane`, `lock_profile`) and an additive SSE event (`locks`), ignored transparently by older clients.
  - `internal/wslock` pins explicit `v1_` filename and JSON `version: 1` format markers so future lock-protocol upgrades can detect version boundaries cleanly.

## Constraints

- **Required Manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first: zero devenv-specific hostnames, ThinkPad/w5090 names, or `D:/sys_lock.sh` assumptions in shipped code, schemas, UI, or playbooks)
  - `ai-docs/manuals/wsflow-mirroring.md` (if touching `agents-plugin-wsflow/` config manifests or playbooks)
  - `ai-docs/manuals/ws-mcp.md` (MCP tool schemas, `toolsot` codegen, holder/exec operational invariants)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification for MCP, config, SSE, and lock format)
  - `ai-docs/manuals/performance.md` (memory-only queue projections in daemon, zero polling loops, 0-open steady-state lock scans, O(1) lock directory GC)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, zero `time.Sleep` test flakes)
  - `ai-docs/manuals/config-settings-ui.md` (settings catalog, global-only scope registration, all 11 i18n locale tables)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, canonical CSS tokens, zero hardcoded hex colors)
- **Out of Scope (Deferred to Wave 2):** OS process priority demotion (`BELOW_NORMAL_PRIORITY_CLASS`, `nice`, `taskpolicy -b`), CPU core affinity, Job CPU-rate limits, and `GOMAXPROCS`/`CARGO_BUILD_JOBS` env injection (`(2526)=a`).
- **Stage 2 Prototype Reuse:** Commit `400f0e3e4daef20cd233233433bbaf01f347b1a9` on local branch `impl/develop/wslock-stage2-prototype` already contains the Stage 2 verified `agents-plugin-tool/internal/wslock/` package (15 Go files, ~6,920 LOC) passing:
  - APFS 3,000,000 scans / 7,890,000 churn ops (0 misses)
  - NTFS 500,000 scans / 1,375,442 churn ops on Windows 10.0.26300.9974 (0 misses)
  - `FileRenameInformationEx` vs hostile non-`FILE_SHARE_DELETE` scanner (2,000/2,000 PASS, 20,012 retries, 0 errors)
  - `Global\wslock-*` Job self-assign, child containment, `CREATE_BREAKAWAY_FROM_JOB` denial, post-exit cleanup (PASS)
  - `N=3` BFS model checker (375,152 states, `genCapHits=0`, 0 violations; negative controls B/D/E/F/G all detected)
  - 1,000-acquisition GC/IO budget (peak 2 directory entries, 0 steady-state opens)
  - macOS `-race -count=3` PASS and real ThinkPad Windows `-test.v -test.count=5` **130/130 top-level + 220/220 subtests PASS (0 FAIL, 0 SKIP)**
  Phase 1 should absorb this verified `internal/wslock` implementation directly rather than rewriting the protocol from scratch.
- **No Machine-Local Leaks:** Remote SSH host profiles MUST be global-only (`wsconfig` `ScopeGlobal`) and rejected on repo/project scope writes (`internal/wsconfig/resolver.go`).

## Prior Art

- **Hosted Exec Pipeline:** `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`, `internal/mcp/server_schemas.go` (`go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go`), `internal/mcp/server_dispatch.go` (`callExec`), `internal/mcp/server_exec_hosted.go`, `internal/execjob/hosted.go` (`HostedLaunch`, `HostedView`), `internal/execjob/hosted_launch.go`, `internal/execjob/hosted_ops.go` (`Stop`, `Write`, `Tail`, `ReadSlice`, `List`).
- **Native CLI Subcommands:** `agents-plugin-tool/cmd/ws-mcp/main.go` early native switch (`holderMain` pattern) before hosted CLI fallback.
- **Global-Only JSON Profile Config Precedent:** `internal/mcp/config_registry.go` (`config.tune` JSON-object validation + lead authority), `internal/wsconfig/scope.go` (global-only registration), `internal/wsconfig/config.go` (`Overrides map[string]string`).
- **Bottom-Right Status Pills, SSE & Exec HUD:** `internal/wsdashboard/assets/dashboard.tmpl` (`#slot-bot-right`, `#ephemeral-trigger`, `#holders-trigger`), `internal/wsdashboard/ephemeral_calls.go` & `sse.go` (`ephemeral-calls` local-only SSE wake on `/rail/events`), `internal/wsdashboard/assets/dashboard-holders.js` & `daemon_http.go` (Holders drawer & routes), `internal/wsdashboard/exec_hud.go` & `assets/dashboard-exec-hud*.js` (`/exec/jobs` + `execjobs` SSE revision).

## Phases

### Phase 1: `internal/wslock` Integration, `ws-mcp lock` CLI, and Local `ws/exec.locked` MCP Tool

Land the Stage 2 verified `internal/wslock` folder-queue engine onto `develop`, expose a standalone `ws-mcp lock` CLI subcommand, and wire local `ws/exec.locked` through the hosted `execjob` lifecycle.

**Scope:**
1. **Land `internal/wslock`:** Absorb the verified `agents-plugin-tool/internal/wslock/` package from `impl/develop/wslock-stage2-prototype` (`400f0e3e4d`), ensuring clean package-level doc comments, lane subdirectory scoping beneath the anchored lock root (`<lock-root>/<sanitized-lane>/`, rejecting path traversal), and exported inspection/snapshot helpers (`Snapshot()` returning active holders, queued waiters, boot/identity metadata, and liveness without breaking 0-open steady-state scans).
2. **Daemon Lock Coordinator (`internal/execjob`):**
   - Integrate locked-job acquisition with `HostedLaunch` / `HostedView` so a queued job immediately receives a standard `exec_id`, reports `lock_state: "queued"` (with `queue_position`, `lane`, `profile`, `eta`), wakes on completion/cancellation identically to `exec.shell`/`exec.run`, and transitions `queued → running → done/stopped`.
   - Enforce the real-Windows-proven lifecycle: spawn the contained domain supervisor before `Lock.Acquire`, run payload inside the domain, on normal exit or `Stop` explicitly `Fence(ctx)`/drain the domain before calling `Lease.Release()`, and propagate `Stop` cleanly while queued (aborting `Acquire` context without entering the critical section) or while running (fencing the domain and releasing the lock).
   - Maintain a memory-only coordinator state snapshot + revision counter for Phase 3 dashboard visibility (zero per-tick disk writes).
3. **MCP Tool & Codegen (`ws/exec.locked`):**
   - Declare `exec.locked` in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` matching the agreed literal parameter sketch (`cmd`/`exe`/`args`/`cwd`/`env`/`stdin`/`stdin_open`/`async`/`max_bytes`/`lane`/`profile`/`eta`/`sync_dirs`/`fetch_paths`; reject `profile != null` with a clear structured "Phase 2 not yet enabled" or implementer-safe validation until Phase 2 lands; enforce mutually exclusive `cmd` vs `exe` and read-only worker authority checks matching `exec.shell`/`exec.run`).
   - Run `go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go` (no hand-editing `tools_generated.go`) and wire dispatch in `server_dispatch.go` + `server_exec_hosted.go`.
4. **Native CLI Subcommand (`ws-mcp lock`):**
   - Add `lock` to the early native switch in `cmd/ws-mcp/main.go` (independent of hosted CLI fallback) so external scripts and native-Bash workflows can acquire the same `<lock-root>/<lane>/` folder queue and run a command inside a contained OS domain with identical mutual exclusion and visibility.

**Verification:**
- `cd agents-plugin-tool && go test -race ./internal/wslock/... ./internal/execjob/... ./internal/mcp/... ./cmd/ws-mcp/...`
- Verify `ws-toolgen -check` and re-running `go generate ./internal/mcp` produces zero diff.
- Multi-process contention tests covering: queued job cancellation via `exec.stop`, running job fencing via `exec.stop`, sequential FIFO handoff across two concurrent `ws/exec.locked` callers, `ws-mcp lock` contending with hosted `ws/exec.locked` on the same lane, and `GOOS=windows go vet ./...`.

### Phase 2: Global-Only Remote SSH Profiles, Single-Session Remote Worker & `sync_dirs`/`fetch_paths`

Extend `ws/exec.locked` (when `profile` is set) to execute against named machine-local SSH hosts using a single SSH session, the built-in Go remote worker (no shell scripts), and `rsync`-first incremental directory sync with SSH-piped tar/hash-delta fallback.

**Scope:**
1. **Global-Only Remote Profile Config (`internal/wsconfig`, `internal/mcp`):**
   - Register a global-only config key (e.g. `exec.lock_profiles`) in `config_registry.go` and `wsconfig/scope.go` storing a validated JSON map of named profiles (`host`, `user`, `port`, `identity_file`, `remote_root`, `keepalive_sec` defaulting to `60`, `remote_bin_path`, `sync_excludes`, `os_hint`) inside `Overrides map[string]string` (T0).
   - Reject writes to repo/project/worktree scopes; keep validation strict (no shell metacharacters in profile fields used for argv).
   - Update `config_tuning_catalog.go`, dashboard config routes/settings metadata, and all 11 `internal/wsi18n/tables/*.json` locale tables per `ai-docs/manuals/config-settings-ui.md`.
2. **Built-in Go Remote Worker & Hash-Verified Bootstrap (`cmd/ws-mcp`, `internal/wslock`):**
   - Add a native `ws-mcp lock-remote-worker` (or `ws-mcp lock --remote-worker`) subcommand communicating over stdin/stdout with nonce-framed JSON control messages (**no PTY**): handles target-host lock acquisition (`internal/wslock`), heartbeat/keepalive (`M=60s` default silence watchdog), critical-section directory sync/swap, command execution with remote output spooling + streaming back to the local `execjob` ring, artifact fetch, and guaranteed domain fence + release on cancel/disconnect.
   - Support automatic hash-verified binary push to bare remote hosts when the matching `ws-mcp` binary version/hash is absent (cached under the remote user's cache dir).
3. **Incremental `sync_dirs` & `fetch_paths` Engine:**
   - Implement `rsync` transport when `rsync` is detected on both local and remote hosts.
   - Implement automatic fallback to SSH-piped incremental `tar` + content-hash delta manifest for hosts without `rsync` (including stock Windows OpenSSH).
   - Execute sync inside the remote critical section (or stage outside + atomically swap inside the critical section) and retrieve `fetch_paths` before releasing the remote lock.
   - Wire remote lock status (`queued`, `syncing`, `running`, `fetching`, remote holder identity) into the local daemon's memory-only lock coordinator and `execjob` view.

**Verification:**
- Unit and loopback/fake-SSH-transport integration tests covering: global-only config rejection on repo scope, nonce framing against noisy remote stdout/stderr, controller silence keepalive timeout cleanup, `rsync` path + `tar`/hash-delta fallback parity (adds, edits, deletes, excludes, `fetch_paths`), remote cancellation while queued and while running, and `wsi18n` 11-locale key parity.
- `cd agents-plugin-tool && go test -race ./internal/wsconfig/... ./internal/wslock/... ./internal/execjob/... ./internal/mcp/... ./internal/wsi18n/... ./cmd/ws-mcp/...`
- `GOOS=windows go vet ./...`

### Phase 3: Bottom-Right `#slot-bot-right` Lock Queue Drawer UI, 1-Click Manual Fencing & Session Exec HUD

Surface machine-global lock slots, active holders, waiting queues, 1-click manual fencing, UAC guidance, and per-session queued badges in the Werkschaft dashboard.

**Scope:**
1. **Daemon HTTP & SSE Surface (`internal/wsdashboard`):**
   - Emit lightweight memory-only `locks` SSE revision wakes on `/rail/events` (matching `ephemeral-calls` local-only pattern — zero polling).
   - Add localhost/Origin-guarded HTTP endpoints (`GET /api/locks`, `POST /api/locks/fence`, `POST /api/locks/cancel`) registered in `daemon_http.go`.
   - `POST /api/locks/fence` invokes `Lock.Fence(ctx, attemptID)` (local or via remote profile) with explicit operator authority; when Windows returns `ERROR_ACCESS_DENIED` (e.g. Medium-IL local daemon attempting to fence a High-IL OpenSSH holder), return a structured `uac_elevation_required` code with actionable guidance instead of an opaque 500 error.
   - Extend `/exec/jobs` (`exec_hud.go`) with additive `lock_state`, `queue_position`, `lock_lane`, `lock_profile`, and `lock_eta` fields so existing `execjobs` SSE wakes refresh per-session HUD state automatically.
2. **Bottom-Right Pill & Global Lock Queue Drawer (`assets/dashboard.tmpl`, `assets/dashboard-locks.js`, `assets/dashboard-locks.css`, `assets/dashboard-stream.js`):**
   - Insert `#locks-trigger` (`[Lock N/K +Q]`, hidden or muted when idle) inside `#slot-bot-right` between `#ephemeral-trigger` and `#holders-trigger`.
   - Build the borderless tonal Lock Queue drawer matching existing Holders / Ephemeral drawer tokens (`ai-docs/manuals/dashboard-style.md`): shows per-lane/profile active holders (host, owner session link, PID/domain, elapsed/ETA) and ordered queued waiters.
   - Provide **1-click manual fence** (with inline confirmation guard so accidental clicks cannot kill a live build) for live holders, **cancel** button for queued waiters, and a clear localized **UAC elevation banner** when `uac_elevation_required` is returned.
   - Update per-session Exec HUD (`assets/dashboard-exec-hud.js`, `assets/dashboard-exec-hud-peek.js`) to render inline `Queued #N · <lane/profile>` badges for waiting locked jobs.
   - Add all new UI strings to all 11 `internal/wsi18n/tables/*.json` locale tables.

**Verification:**
- `cd agents-plugin-tool && go test -race ./internal/wsdashboard/... ./internal/wsi18n/...`
- Headless Chromium browser acceptance tests (mobile + desktop viewports, light + dark themes) verifying: `#slot-bot-right` pill layout alongside `#ephemeral-trigger` and `#holders-trigger` with zero overlap/overflow, live SSE update on enqueue/acquire/release, 1-click manual fence confirmation flow, `uac_elevation_required` guidance rendering, and session Exec HUD `Queued #N` badge display.
- Frontend bundle build (`node frontend/build.mjs --install` if TS modules touched) + `node --check` on all changed JS files + `GOOS=windows go vet ./internal/wsdashboard/...` + zero-file-op steady-state check on idle `/api/locks` SSE path.
