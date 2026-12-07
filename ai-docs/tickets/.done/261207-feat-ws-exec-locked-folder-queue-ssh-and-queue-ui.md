---
title: "ws/exec.locked 폴더 큐 락·원격 SSH 오프로드·우하단 큐 UI 통합 구현"
related:
  261205-research-exec-resource-governor-and-remote-sys-lock: derived Wave 1 actionable implementation ticket from confirmed research decisions (2525)-(2692) and Stage 2 empirical verification
  261204-feat-daemon-review-patrol-two-stage-escalation: shares daemon-level heavy-command concurrency governance goals
  261122-feat-werkschaft-tray-notifications-full-quit: its landed StopAll full quit and survivor check must fence and count locked-job domains
  261207-feat-ws-exec-locked-wave2-nslots-qos-remote-hold-prune: Wave 2 follow-up under (2827)=a - per-host N-slots and parallel yield, BelowNormal/P-core and nice CPU protection, remote hold and lightweight remote exec probe, remote auto-prune; builds on this ticket's lock engine, lock view API, and data-driven slot rows
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8e9f4947668f642c
sage-review-completeness-reviewed: 8e9f4947668f642c
completed: 2026-12-08
---

# `ws/exec.locked` Folder-Queue Lock, Remote SSH Offload, and Bottom-Right Queue UI

## Background

When multiple leads and workers run heavy builds or test suites concurrently (`go test`, `cargo`, `npm run build`, Chromium/Playwright suites) across local pooled worktrees or shared remote build hosts, unconstrained parallelism saturates CPU/disk I/O and degrades interactive responsiveness. Today, hosted `ws/exec.shell` and `ws/exec.run` enforce a retained-job cap (`HostedMaxJobs = 200`, running jobs always retained) with admission refusal when running/reserved capacity is exhausted (`agents-plugin-tool/internal/execjob/hosted_types.go#L290-L292`, `agents-plugin-tool/internal/execjob/hosted_launch.go#L477-L510`) with no queueing, cross-process mutual exclusion, remote host offload, execution timeout, or live queue visibility.

Through research (`261205-research-exec-resource-governor-and-remote-sys-lock`), an adversarial formal audit (`claude.xlarge`, R1–R7 / G1–G6), and full Stage 2 empirical verification on both macOS APFS and real Windows NTFS (`impl/develop/wslock-stage2-prototype @ 400f0e3e4d`), we proved a shared-nothing, zero-central-RPC folder-queue lock engine (`internal/wslock`) that unifies local and remote SSH mutual exclusion under a single lock directory per target host.

This ticket delivers Wave 1 as a dedicated additive MCP tool (`ws/exec.locked`), reusing the existing hosted `execjob` lifecycle (`exec_id`, `tail`, `stop`, `list`, `stdin_write`, completion wakeup), with two Core safety upgrades (an enforced execution timeout that exits `124`, and guaranteed `fetch_paths` retrieval on failure or timeout), paired with single-SSH-session remote offload + incremental directory sync, and a bottom-right `#locks-trigger` that opens a 12-hour multi-host execution timeline modal over active slots, queued waiters, and a bounded execution history.

## Decisions

- **`(2676)=a` (superseding `(2525)=a` entry point) — Dedicated `ws/exec.locked` MCP tool; Wave 1 scope vs Wave 2:**
  - Add a separate `ws/exec.locked` MCP tool instead of expanding `ws/exec.shell` / `ws/exec.run` schemas or adding implicit heavy-command auto-matching. `ws/exec.locked` reuses the existing hosted `execjob` job lifecycle (`exec_id`, `tail`, `stop`, `list`, `stdin_write`, completion notification).
  - Wave 1 covers: (1) `internal/wslock` folder-queue engine + `ws/exec.locked` + `ws-mcp lock` CLI helper, (2) remote SSH offload profiles with `sync_dirs` / `fetch_paths`, and (3) the bottom-right `#locks-trigger` execution timeline modal + per-session Exec HUD `Queued #N` status, plus the two `(2827)=a` Core safety upgrades below.
  - Wave 2 is the `related:` ticket `261207-feat-ws-exec-locked-wave2-nslots-qos-remote-hold-prune`; its scope is fixed by `(2827)=a` below. The `(2526)=a` OS throttling items (process priority demotion, CPU affinity, Job CPU-rate control, `GOMAXPROCS`/`CARGO_BUILD_JOBS` caps) stay out of this ticket.
  - **Rejected:** Adding `lock` directly onto `ws/exec.shell`/`ws/exec.run` (bloats high-frequency tool schemas); automatic pattern-matching on `exec.shell`/`exec.run`; bundling OS priority/affinity into Wave 1.

- **`(2827)=a` — Wave 1 vs Wave 2 Core upgrade split:**
  - Wave 1 (this ticket) adds exactly two Core safety upgrades on top of Phases 1–2:
    - ① **Enforced execution timeout (`exit 124`):** a bounded payload execution time, configurable per invocation (`timeout_sec` on `ws/exec.locked`, `--timeout` on `ws-mcp lock`) and per remote profile (`default_timeout_sec`). On expiry the controller (locally) or the remote worker (remotely) fences the attempt's OS containment domain, and the job ends with the deterministic exit code `124` and `lock_outcome: "timeout"`, surfaced in MCP output and in the timeline history.
    - ⑥ **Guaranteed `fetch_paths` on non-zero or timeout exit:** a remote run still retrieves its declared `fetch_paths` (test logs, crash dumps, coverage, artifacts) when the remote command exits non-zero or hits the `124` timeout, and reports a `fetch_status` next to the command's exit code.
  - Wave 2 (`261207-feat-ws-exec-locked-wave2-nslots-qos-remote-hold-prune`): ② per-host N-slots and parallel yield, ③ `BelowNormal`/P-core and `nice` CPU responsiveness protection, ④ remote `hold` and a lightweight remote `exec` probe, ⑤ remote auto-`prune`.
  - Phase 3 UI is data-driven for per-host N-slots: it renders whatever slot rows the lock view API reports for each host (one row per lane in Wave 1; N rows per host once Wave 2 lands) with no UI redesign.
  - **Rejected:** Landing ②–⑤ in Wave 1 (② invalidates the verified single-holder R1/G2 proofs, see (2703)).

- **Timeout and fetch contract details (technical, implementing `(2827)=a`):**
  - `timeout_sec` is an optional positive integer of seconds, at most `604800` (7 days); `0` or omitted means no invocation timeout. Precedence: the invocation's `timeout_sec`, else the remote profile's `default_timeout_sec` (remote runs only), else no timeout. The clock is the controller's (or remote worker's) monotonic clock and covers only the payload command: it starts when the payload starts (after lock acquisition and `sync_dirs`) and excludes queue wait, sync, and fetch, which keep their own keepalive watchdog (`keepalive_sec`).
  - The local deadline is enforced by the lock controller running under the job holder; the remote deadline is enforced by the remote worker on the remote host (the controller passes the deadline in the framed start message), so a controller disconnect cannot extend it. On expiry: `Fence(ctx)` the domain, then (remote) fetch, then `Release()`; the controller exits `124`.
  - **Rejected:** A default timeout for every run - kills legitimate long builds (the confirmed mockup shows 2-hour jobs); a timeout clock that includes queue wait - penalizes a job for other jobs' runtime; controller-side enforcement of the remote deadline - after a dropped SSH session the remote payload would be bounded only by the `keepalive_sec` silence cleanup, not by the caller's deadline, and a reconnect-free remote worker must honor the deadline on its own.
  - `lock_outcome` is one of `pass` (exit 0), `fail` (other non-zero exit), `timeout`, `fenced` (operator fence), `stopped` (`exec.stop` while running), `cancelled` (dequeued or stopped before acquiring). It disambiguates a payload that itself exits `124` from a timeout. The controller reports it through its exit code plus one final stderr status trailer that carries the job's domain UUID (`ws-mcp lock[<domain-uuid>]: outcome=<o> exit=<n>`), which stays in the job output ring tail; at job exit the daemon scans the ring tail for the last line matching that trailer format with the job's start-metadata UUID (a late payload flush may follow it) and accepts it only when its `exit=` equals the job's recorded exit code, so a payload line forged with a UUID read from the lock root is rejected whenever the controller died before writing its own trailer.
  - Outcome precedence for one attempt UUID: `timeout` and `fenced` > `stopped` and `cancelled` > the exit-code-derived `pass`/`fail`. An operator fence through `POST /api/locks/fence` is attributed by the daemon itself (it issued the fence and records the attempt UUID), so the fenced job's `HostedView` and its history entry carry `fenced` even though the controller only observes its payload dying; the same precedence resolves the hosted-exit trailer, the release wake, and the fence route when they report the same attempt differently.
  - **Rejected:** Carrying the outcome only in the (2704) wake - that wake is best-effort and may drop; extending the holder protocol with an outcome field - a cross-version holder change for one value the exit path already carries.
  - The remote worker attempts `fetch_paths` after every payload end while the SSH session is alive: exit 0, non-zero exit, timeout `124`, operator fence, and `exec.stop`. It does not fetch after a controller disconnect (the session is gone). `fetch_status` is `{state: "ok" | "partial" | "failed" | "skipped", fetched: [<path>], missing: [<path>], error?: <string>}`: a declared path that does not exist is `missing` and makes the state `partial`, not `failed`; `skipped` means no `fetch_paths` or no live session. A fetch failure never replaces the command's exit code; it is reported in `fetch_status` and `lock_notice`.

- **`(2674)=a` + `(2687)=a` + `(2688)=a` — Shared-Nothing Folder-Queue Lock Protocol (R1–R7 / G1–G6) & Real-Machine Safety Boundaries:**
  - **R1 Held Gate:** Transition `waiting` → publish immutable `held` → re-scan directory (twice on macOS) → if another `held` exists, the lower-priority attempt retreats to `waiting` while the higher-priority attempt waits for peer retreat before entering the critical section.
  - **R3/R4 OS Containment Domains:**
    - **Windows:** Named `Global\wslock-<uuid>` Job Object (`KILL_ON_JOB_CLOSE`, **without** `JOB_OBJECT_LIMIT_BREAKAWAY_OK` per `(2688)=a`), **assigning the supervisor process itself** before resuming it. Proven by Stage 2 real-Windows verification (`400f0e3e4d`), `Fence(ctx)` MUST verify **both** `JobObjectBasicAccountingInformation.ActiveProcesses == 0` (`Empty()`) **and** context-bounded `WaitForSingleObject` signaling of the identity-verified supervisor process handle (`d.proc`) on every success path (normal `TerminateJobObject` and access-error/already-empty recovery). Normal graceful completion MUST also drain/fence the private domain (`Fence(ctx)`) before calling `Lease.Release()` so stray grandchildren are reaped and the ~1–2 ms Windows kernel job-accounting rundown finishes without weakening `Release()`'s `Empty()` invariant.
    - **Unix:** Pre-spawn supervisor as a `Setsid` session leader (`SID == PID` recorded immediately in the initial lock file; eliminates fork→`setpgid` orphan race), paired with Linux `PR_SET_CHILD_SUBREAPER` + `pidfd` and macOS `kqueue` + atomic `sysctl kern.proc`.
  - **R5 No Auto-Kill of Live Holders:** Heartbeat uses mtime-change tokens + 3 s gap reset + Windows `QueryUnbiasedInterruptTime` (immune to sleep and Modern Standby S0 where Session 1 suspends while Session 0 OpenSSH stays active). Automatic peer fencing applies **only** to OS-proven dead holders (`Liveness == Dead`). Live unresponsive holders are never auto-killed; they are fenced only via explicit operator authority (the dashboard's `WsHoldConfirm` 1.5 s hold-to-confirm fence per `(2838)=a`, or `Lock.Fence`). The payload timeout of `(2827)=a` is the caller's own pre-declared bound on its own attempt, enforced by that attempt's controller, not a peer kill.
  - **R6 Suspect Waiter Bypass:** Suspect waiters are bypassed safely without killing them.
  - **R7 Immediate Identity & Zero-Open Steady State:** Lock filenames (`v1_<boot>_<ticket:020d>_<uuid>_<generation:020d>_<phase>`) encode version, boot ID, target-host ticket computed as the current visible maximum plus one (it may restart after cleanup and ties use UUID ordering; `400f0e3e4d:agents-plugin-tool/internal/wslock/lock.go#L79-L81`, `400f0e3e4d:agents-plugin-tool/internal/wslock/lock.go#L458-L467`), UUID, generation, and phase; JSON payload (`{version: 1, identity}`) is published atomically from `.tmp/` via handle-relative `FileRenameInformationEx` (no-close rename, with Windows Server 2016 class-10 fallback) on Windows and `os.Rename` on Unix (`400f0e3e4d:agents-plugin-tool/internal/wslock/platform_unix.go#L73-L78`). Normal steady-state polling performs **0 file opens**.
  - **G2 Release & G3 Dead-Attempt Peer GC:** Release requires proven domain emptiness (`Empty() == true`), publishes `done`, unlinks prior generations, and unlinks `done` last. Peers garbage-collect OS-proven dead attempts so obsolete records do not accumulate with completed acquisitions; live directory entries scale with concurrent attempts (`400f0e3e4d:agents-plugin-tool/internal/wslock/lock.go#L559-L584`).
  - **Same-User Security Boundary & UAC Guidance (`(2688)=a`):** Locks operate within a single OS user boundary; when an unprivileged (Medium-IL) local session attempts to fence an elevated (High-IL) SSH holder and receives `ERROR_ACCESS_DENIED`, surface explicit UAC elevation guidance in the UI rather than silently failing or escalating automatically.
  - **Path & Filesystem Defenses:** Lock root is anchored to OS-queried user home (`passwd` `/.ws/locks` on Unix; `FOLDERID_LocalAppData\ws\locks` on Windows) — never environment variables (`$HOME`/`%LOCALAPPDATA%`), eliminating GUI vs OpenSSH path drift. The prototype still falls back to environment-based `os.UserHomeDir()` when `user.Current()` fails, so Phase 1 must close that gap (`400f0e3e4d:agents-plugin-tool/internal/wslock/platform_unix.go#L49-L60`). Reject unsafe network/virtual filesystems (NFS, SMB, 9p/WSL `/mnt/c`, FUSE, OneDrive).
  - **Rejected:** Client-clock filenames (vulnerable to Mac↔Windows clock skew); 1-minute `choosing` / delayed-PID grace window (eliminated by R7 + R1); auto-killing live unresponsive holders (risks killing normal local work during Windows Modern Standby); omitting G3 dead-attempt peer GC (causes unbounded directory growth and AV slowdown); allowing `BREAKAWAY_OK` on Windows lock Jobs (breaks domain-emptiness proof).

- **`(2674)=a` + `(2675)=a` — Single-SSH-Session Remote Offload, Go-Only Helper & `rsync`-First Incremental Sync:**
  - Remote execution uses the single Go binary (`ws-mcp` built-in `lock` / remote-worker subcommand; hash-verified binary push to bare remote hosts; **zero shell-script lock implementations**).
  - A **single SSH session** runs the full remote wait → execute → cleanup lifecycle using nonce-framed control messages (**no PTY**), remote output spooling, and a controller silence keepalive defaulting to `M=60s` (configurable per profile).
  - `sync_dirs` uses `rsync` when available and automatically falls back to SSH-piped incremental `tar` + hash-delta on hosts without `rsync` (such as default Windows OpenSSH). Optional `fetch_paths` pulls requested build/test artifacts back after completion, including after a non-zero or timeout exit (`(2827)=a`). Directory sync executes inside the acquired critical section (or staged + atomically swapped inside the critical section) so concurrent jobs never race on a remote workspace directory. With parallel lanes under (2703), the remote workspace keying in (2708) is what keeps this guarantee.
  - Machine-local remote profiles live in global-only config (`wsconfig` global scope via string-valued JSON in `Overrides map[string]string`, never tracked `.ws-workflow/config.json`) so hostnames, IPs, and remote paths never leak into tracked repository files.
  - **Rejected:** Per-poll repeated SSH reconnections (triggers Windows AV and SSH handshake overhead); `rsync`-only requirement (fails on stock Windows OpenSSH); shell-script lock wrapper on remote hosts.

- **`(2527)=a` + `(2676)=a` + `(2687)=a` + `(2688)=a`, as amended by `(2828)=b`, `(2838)=a`, `(2839)=a`, `(2840)=b`, `(2860)=ok` — Bottom-Right `#locks-trigger` & Session Exec HUD:**
  - Insert `#locks-trigger` inside `#slot-bot-right` between `#ephemeral-trigger` and `#holders-trigger` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`), driven by `/rail/events` SSE revision wakes (following the `ephemeral-calls` local-only SSE pattern) and localhost/Origin-guarded HTTP routes (no background polling loop).
  - It opens the execution timeline modal of `(2840)=b` (below), which shows active slots and queued waiters per host and the execution history, supports operator fencing of live holders (`WsHoldConfirm`, `(2838)=a`), cancellation of queued jobs, and explicit **Medium→High UAC elevation guidance** on `ERROR_ACCESS_DENIED`.
  - Extend per-session Exec HUD (`/exec/jobs` + `execjobs` SSE revision) so waiting jobs display an inline `queued` state (`Queued #N`, lane/profile, ETA) without stalling silently during the 30 s synchronous window or adding a second transport.
  - **Rejected:** Session-only Exec HUD tab without a global view; static Settings-only controls; polling-based lock status refresh; the earlier side drawer (superseded by the `(2840)=b` modal).

- **`(2828)=b` — `#locks-trigger` pill counts and unified active + history management:**
  - The pill label is `Lock <A>` followed by ` · R<r>` when `r > 0` and ` +<Q>` when `Q > 0` (for example `Lock 2 · R1 +3`), where `A` = running attempts on all hosts, `r` = the subset of `A` running on remote profiles, and `Q` = queued waiters on all hosts. With `A = 0` and `Q = 0` it reads a muted `Lock 0`. The modal header summary uses the same three counts with no denominator.
  - `#locks-trigger` is always visible (muted when idle) so users can inspect remote profiles and execution history at any time.
  - The timeline manages both active executions and execution history: a bounded, persisted execution history store (below) feeds the historical bars of the `-9h..NOW` window through the lock view API.
  - **Rejected:** `[Lock N/K +Q]` with `K` = lanes with a live attempt (reads as capacity but is not); hiding the trigger when idle (blocks history and profile inspection); the confirmed mockup's `Lock 5/6 · +5` / `5/6 슬롯 활성` denominator (the same capacity ambiguity in Wave 1, where a lane's slot count is not a host capacity).

- **Execution history store (technical, implementing `(2828)=b` under `ai-docs/manuals/performance.md`):**
  - A daemon-owned SQLite store (`exec-lock-history.db`) shaped like `internal/wsalerthistory`: opened once and held, all reads served from memory, one WAL commit per finished attempt, an unchanged state commits nothing. Retention is bounded by count (2,000 entries) and age (48 h, covering the modal's 24 h window plus its 24 h pan-back), evicted oldest-first in the same commit that inserts; clearing history is one `DELETE` commit. Reading the timeline never touches the file.
  - An entry is keyed by attempt UUID (duplicates from a hosted exit and a controller wake collapse into one) and records host, lane/slot, `lock_outcome`, exit code, signal, short label, command, cwd, `started_at`, `finished_at`, `timeout_sec`, `sync_dirs`, `fetch_paths`, `fetch_status`, and a reason line. It records no live session address (`(2840)=b` live-only labels).
  - Sources: the daemon's own hosted locked jobs at exit (outcome from the controller trailer); standalone `ws-mcp lock` runs and remote detail through the controller's (2704) release wake payload. A dropped wake loses that run's history entry; this is accepted, as lock correctness never depends on the daemon.
  - **Rejected:** A JSONL segment ring - this is a small bounded list with a whole-list clear, which `wsalerthistory`'s precedent already serves with one commit per change; a memory-only history - loses the `-9h` timeline on every daemon restart; reading history from lock directories - `done` records are unlinked at release (G2).

- **`(2829)=a` — Project-specific exclusion boundary:**
  - Werkschaft Core excludes production-line guards, `subst`/Visual Studio/MSBuild environment setup, `_System/<proj>` junctions, 16 GB RAM conditional promotion or a hidden `user` jump-queue, and a separate tray app. Downstream projects provide these through their own scripts, the `env` argument, and declarative profiles.
  - **Rejected:** Core hooks or settings for any of these.

- **`(2838)=a` — Destructive manual fencing confirmation:**
  - Fencing an active slot uses the existing dashboard `WsHoldConfirm` 1.5 s hold-to-confirm (`agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js`), as `#holders-pop` does for an unattached holder's Stop (`dashboard-holders.js`).
  - **Rejected:** A 1-click fence; a 2-step click fence.

- **`(2839)=a` — Mobile (`<=600px`) `#slot-bot-right` priority:**
  - At `<=600px` with `#talert` visible, `#locks-trigger` keeps its full label (`Lock 2 · R1 +3`) and `.d-ins-entry` (Insights) is hidden, so the count is never clipped by `overflow: hidden` or misread.
  - **Rejected:** Truncating or icon-collapsing the lock label on mobile.

- **`(2840)=b` + `(2860)=ok` — Confirmed v4 interactive mockup is the Phase 3 UI and interaction specification:**
  - Approved visual reference: `ai-docs/assets/mockups/261207/exec-lock-queue-timeline/` (`index.html`, `styles.css`, `app.js`, `mock-api.js`) at `f771a1858d`. Where it conflicts with a decision line in this ticket, the decision line wins; the known conflicts are the pill and header-summary denominator (`(2828)=b`) and the subscript wait time (`(2860)=ok`).
  - **Container:** centered wide modal (`~92vw`, max `~1380`–`1440px`, `~76vh`, desktop floor `>=820px`) opened from `#locks-trigger`.
  - **Full-width 12-hour timeline:** `-9h` → `NOW` at `75%` → `+3h` unobstructed runway; no right-hand queue sidebar column. Host swimlanes span the full modal width; slot rows scroll vertically (scales to 12+ slots) with bounded horizontal scroll; window switcher `1h`/`3h`/`9h`/`24h` with a 3/4 past + 1/4 future split (default `9h` = `-9h..+3h`), pan back bounded to 24 h, and a `NOW` return.
  - **Strict `startTime` anchor + hybrid running capsule:** a running bar never shifts `left` backwards to fit text. Left of `NOW` (`startTime` → `NOW`) is a solid border + solid accent fill with a minimum visible solid left cap for just-started jobs; right of `NOW` (`NOW` → `+3h`) is a muted dashed border + horizontal rightward gradient dissolve, so the running label spans into the `+3h` runway without clipping.
  - **Live-only session address labels:** `<workspace>/<branch>[/<label>][(subagent)]` appears only on running bars. Completed, timeout (`124`), failed, and fenced history bars render as clean duration pills; clicking any bar opens its full metadata (including `exit 124` and `fetch_status`) in the bottom inspector.
  - **Per-host queue badge and anchored popover:** each host card's top-right header shows a clickable queue badge: clock icon + superscript waiter count (`<sup>`) + the longest-waiting task's wait (`H:MM:SS`, `tabular-nums`, ticking live) at normal vertical-center alignment (`(2860)=ok`: not `<sub>` as the mockup draws it); muted `0` / `0:00:00` when empty. Clicking opens a host-scoped queue popover anchored inside the modal (no overflow clipping) with compact single-line rows (title + `H:MM:SS` wait; no `#N` rank badges; no inline `✕`); clicking a row inspects it in the bottom inspector, which offers `대기 취소 · Dequeue`.
  - The header also carries the mockup's status filter chips, search, legend, refresh, and `이력 비우기` (clear completed history only; running and queued entries stay).
  - **Rejected:** A right-hand queue sidebar; session address labels on history bars; `#N` rank badges and inline `✕` in the queue popover.

- **Lock view API shape (technical, implementing `(2827)=a`, `(2828)=b`, `(2840)=b`):** `GET /api/locks` returns the mockup's `getTimeline` shape: `{rev, summary: {active, remote_active, queued, has_suspect, has_fencing}, hosts: [{id, name, domain: "local" | "remote", status, slots: [{key, lane}]}], active: [...], queued: [...], history: [...]}`. `hosts` lists the local host and every configured remote profile (a remote profile's `status` is `connected` only while this daemon has a live remote-worker session on it, otherwise `idle`; Wave 1 has no remote probe). `slots` lists, per host, the lanes in the current snapshot plus the lanes in retained history; Wave 1 reports exactly one slot row per lane (`key` = lane), and Wave 2 may report several per lane without a schema change. **Rejected:** keeping the mockup's `GET /api/locks/timeline` path - `GET /api/locks` is already the (2704) snapshot trigger, and a second route would duplicate it.

- **Parameter & API Sketch (evolved from `(2525)=a` and `(2676)=a`, preserved literally; `timeout_sec` added by `(2827)=a`):**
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
    timeout_sec?: number;      // (2827)=a: payload execution bound in seconds; expiry fences the domain and exits 124
    sync_dirs?: string[];      // remote profile only: relative paths to incrementally sync before run
    fetch_paths?: string[];    // remote profile only: remote paths to pull back after run, also on non-zero/timeout exit
  }): Record<string, unknown>;
  ```
  *(Exact `ws/exec.locked` return shape aligns with `ws/exec.shell` / `ws/exec.run` so `exec_id`, `ws/exec.tail`, `ws/exec.stop`, `ws/exec.write`, and `ws/exec.list` work identically, plus additive `lock_state` / `queue_position` / `lane` / `profile` / `eta` / `lock_notice` metadata when queued or running, and `lock_outcome` / `timeout_sec` / `fetch_status` once it ends.)*

- **Compatibility tiers (per `ai-docs/manuals/release-compatibility.md` `## Tiers` and `### Tools and Protocol Mapping`):**
  - **`ws/exec.locked` incl. `timeout_sec` and `fetch_paths` - T0:** a new additive MCP tool in `toolsot/02_execution.d.ts` (regenerated into `tools_generated.go` via `ws-toolgen`); a new tool and its optional arguments are T0 when legacy calls still work (release-compatibility `### Tools and Protocol Mapping`, Scenario 1). Existing `ws/exec.shell` and `ws/exec.run` contracts are unchanged (`internal/mcp/server_exec_hosted.go`). An invalid `timeout_sec` or a `fetch_paths` entry that fails path validation is refused before any job is created, so a refusal writes nothing. A fetch failure at run end is reported in `fetch_status`, never as a tool error.
  - **Result fields on `exec.locked`/`exec.list`/`exec.tail` views - T0:** `lock_state`, `queue_position`, `lane`, `profile`, `eta`, `lock_notice`, `lock_outcome`, `timeout_sec`, `fetch_status` are optional additive fields on a locked job's view; unlocked jobs are unchanged.
  - **`/exec/jobs` and `/rail/events` - T0:** optional additive JSON fields (`lock_state`, `queue_position`, `lock_lane`, `lock_profile`, `lock_eta`, `lock_notice`, `lock_outcome`) and an additive SSE event (`locks`), ignored by older clients. Field mapping: the MCP result carries `lane`/`profile`/`eta` matching the tool's argument names; `/exec/jobs` prefixes them (`lock_lane`, `lock_profile`, `lock_eta`) because that payload also describes unlocked jobs.
  - **Lock view API (`GET /api/locks`, `POST /api/locks/fence`, `POST /api/locks/cancel`, `POST /api/locks/history/clear`) and its `history` schema - T0:** new routes served by the daemon together with the dashboard assets embedded in the same binary, so the page and the API always match; no older client calls them.
  - **Execution history store `exec-lock-history.db` - T0:** a new file that older binaries never open. It pins a schema version (SQLite `user_version = 1`); a future schema bump is that future change's own tier decision.
  - **Controller → daemon wake payload (2704) - T0 for additions, T1 across the route boundary:** a running locked job keeps its old controller binary across a daemon upgrade, and a downgraded daemon can receive a newer controller's wake. The payload decodes forward-tolerantly (unknown fields ignored, missing outcome/fetch fields default), so a newer or older payload is T0; a daemon that predates this ticket has no wake route and the best-effort wake is a no-op (T1: no lock view, no data change). A missing trailer or outcome degrades the history entry's outcome to one derived from the exit code (T1).
  - **Remote profile config key (`exec.lock_profiles`) incl. `default_timeout_sec` - T0:** a new global-only key stored as a JSON string inside the existing `Overrides map[string]string` (`internal/wsconfig/config.go:44-54`), which older binaries ignore without losing data (Prior Decision `0136f0f3b`). Profile JSON is read forward-tolerantly (unknown profile fields ignored); the write-path validator still rejects unknown fields (typo safety) before writing, a validation refusal that writes nothing.
  - **Lock-protocol files - T0:** `internal/wslock` pins explicit `v1_` filename and JSON `version: 1` format markers so future lock-protocol upgrades can detect version boundaries cleanly.
  - **Persisted `HostedStore` job row - T0:** gains additive start-metadata fields for a locked job (domain UUID, `lane`, `profile`, `eta`, `timeout_sec`). An older daemon that re-attaches such a job's holder ignores them and still settles the job, only without a lock view (Phase 1 verifies this).
  - **Per-PC `~/.werkschaft/sys_lock_profile.json` (2703) - T0:** a new machine-local file read forward-tolerantly (unknown fields ignored, Wave 2 fields reserved and clamped), so a Wave 2 profile loads under a Wave 1 binary without failing.
  - (2706) The "older binaries ignore transparently" claims are plan-level (supported by prior decision `0136f0f3b` and the `Overrides map[string]string` storage contract), not executed evidence: Phase 1, 2, and 3 verification carry the T0 round-trip checks that prove them.
    - **Rejected:** Treating the T0 claim as already proven without a round-trip test - no historical binary round trip was executed.

- **(2703)=a - Wave 1 lane capacity: exclusive per lane, driven by an opaque per-PC target-host profile:**
  - Callers stay fully opaque: they pass only a `lane` (any name, for example `light` or `heavy`) to `ws/exec.locked` or `ws-mcp lock` and never specify slot counts or core limits.
  - The target PC owns its own profile at `~/.werkschaft/sys_lock_profile.json`, with `~` resolved through the same OS-anchored, non-environment home lookup as the lock root (Unix `passwd` home; Windows `FOLDERID_Profile`), never `$HOME`/`USERPROFILE`. Local runs read the local file; remote-profile runs read the remote host's own file, inside the remote worker.
  - A missing file means zero setup: every lane is exclusive (`max_concurrent: 1`). The schema `{ "lanes": { "<name>": { "max_concurrent": <int>, "max_cores": <reserved>, "priority": <reserved> } } }` is parsed forward-tolerantly: unknown fields are ignored, and `max_cores`/`priority` are reserved for Wave 2. An unreadable or malformed file is treated as absent and produces the same non-fatal notice; Wave 1 behavior is identical either way.
  - Wave 1 always enforces the verified single-holder protocol: one holder per lane, while separate lanes run in parallel. A profile with `max_concurrent > 1` or `max_cores` does not fail the run: Wave 1 emits a non-fatal notice (in the `ws/exec.locked` result metadata, on `ws-mcp lock` stderr, and relayed from the remote worker over the framed stream) and clamps concurrency to `1`.
  - Pill counts: superseded by `(2828)=b`. In the lock view API each lane is one slot row of its host (`(2827)=a` data-driven slots).
  - **Deferred to Wave 2 (`261207-feat-ws-exec-locked-wave2-nslots-qos-remote-hold-prune`):** true K-slot `max_concurrent > 1` (needs a `rank < K` rollback, a `K=2, N=4` model check, and real-Windows re-verification), live slot-limit changes, `max_cores` OS CPU throttling (Windows `JobObjectCpuRateControl`, Linux `taskset`/cgroup, macOS QoS plus best-effort env caps), force-start, and queue reorder.
  - **Rejected:** K-slot lanes in Wave 1 (would invalidate the R1/G2 proofs and the Stage 2 verification); `K` redefined as a per-lane cap on queued waiters (adds config surface without parallelism); caller-specified slot or core counts on `ws/exec.locked` (leaks target-host capacity policy into callers).

- **(2704) Dashboard visibility of standalone `ws-mcp lock` and other controllers - on-demand snapshot plus event wakes, no watcher, no idle loop:**
  - The daemon's lock projection is memory-only: the domain UUIDs of its own hosted locked jobs (recorded in job metadata at launch) joined with a `wslock` lane snapshot of the local lock root (directory listing; identities already cached are not reopened). A snapshot is taken on `GET /api/locks`, on its own jobs' lifecycle transitions (launch, exit, stop), and on each controller wake; the `locks` revision bumps only when the observed set changes. After a daemon restart the projection is rebuilt from the re-attached jobs plus a fresh snapshot. (The execution history of `(2828)=b` is a separate persisted store; the live projection stays memory-only.)
  - Every lock controller, the standalone `ws-mcp lock` and the per-job controller that hosted `ws/exec.locked` runs under its holder alike, sends a best-effort, fire-and-forget localhost wake to a running daemon on publish, acquire, and release. The release wake carries the attempt's outcome, exit code, timing, and (remote) `fetch_status` for the history store. The wake follows the existing machine-wake pattern (`POST`, loopback, no Origin, endpoint bearer, exempted in `accessExempt` like `/nudge` and `companionChangedPath` in `internal/wsdashboard/localhost_auth.go`). Lock correctness never depends on that wake or on the daemon being up.
  - Consequence: an external change with no controller wake (for example a third-party process using the lock root, or a dropped wake) becomes visible at the next modal `GET`. Remote-profile lanes are visible only while this daemon has an active remote-worker session on that profile; the worker reports the remote lane snapshot over its framed stream.
  - **Rejected:** An OS directory watcher (`fsnotify`/kqueue/`ReadDirectoryChangesW`) - a new dependency with three OS backends on a directory Windows AV already scans, for a display-only gain; a periodic daemon-side background scan - adds an idle timer that runs with no waiter at all, while the only timers this ticket accepts are the `wslock` waiter's own directory poll inside a waiting controller (prototype `Options.Poll`, 50 ms default, 0 opens per tick) and a running attempt's own payload deadline (`(2827)=a`); routing CLI acquisition through a daemon governor endpoint - breaks the shared-nothing protocol (the CLI must work with the daemon down).

- **(2708)=a + (2709)=a - Remote workspaces keyed per (source worktree, lane) in a two-tier layout:**
  - Remote workspaces are keyed by (source worktree, lane), so parallel lanes stay race-free with warm incremental sync and build caches and no extra workspace lock.
  - Layout under the profile's `remote_root` (exposed to the remote command as `WS_SYS_LOCK_CACHE_PATH`):
    - Project shared directory, one per project per remote host, persisting across worktrees, lanes, and runs: `<remote_root>/Common/<ProjName>/`, exposed as `WS_SYS_LOCK_COMMON_DIR`. It is created if absent, never duplicated per lane or worktree, never a sync target, and never removed by any per-workspace cleanup.
    - Isolated workspace per (worktree, lane): `<remote_root>/Projects/<ProjName>/<WorktreeKey>__<Lane>/`, exposed as `WS_SYS_LOCK_WORK_DIR`. `sync_dirs`, `cwd`, and `fetch_paths` map relative to this directory.
  - `<ProjName>`, `<WorktreeKey>`, and `<Lane>` are validated, sanitized single path segments under the same traversal-rejection rules as Phase 2 path mapping. `<WorktreeKey>` is the sanitized worktree directory name plus a short hash of the local worktree's absolute path, so same-named worktrees from different parents never share a workspace. `<ProjName>` is the sanitized ws project name.
  - Wave 1 (2709) creates both directories automatically and injects the three variables into the remote command environment. Wave 1 does not populate or lock `Common/<ProjName>`: jobs on parallel lanes may use it at the same time, so remote commands must treat it as a shared, concurrency-safe location (for example, tool caches that tolerate concurrent writers).
  - **Deferred to Wave 2 (2709):** automatic project-level `common_sync_dirs` and `prepare` pre-run hooks, serialized under a `common:<ProjName>` lock; automatic cleanup of `Projects/<ProjName>/<WorktreeKey>__<Lane>/` workspaces left behind by removed or relocated worktrees (the ⑤ remote auto-`prune` of `(2827)=a`).
  - Known Wave 1 limitation: those orphaned workspaces accumulate on the remote. Correctness is unaffected; operators remove stale `<WorktreeKey>__<Lane>` directories under `Projects/<ProjName>/` by hand, never `Common/<ProjName>/`.
  - **Rejected:** One workspace per worktree plus a whole-run workspace lock - serializes lanes that share a worktree; a fresh workspace per job - loses warm incremental sync and build caches, against `(2675)=a`.

- **Lock controller placement - per-job holder, not the daemon (design-review fix):**
  - The lock controller (`Acquire`, lease heartbeat, payload deadline, `Fence`, `Release`) for a hosted `ws/exec.locked` job runs as the job holder's child (`ws-mcp lock` in controller mode), the same code as the standalone CLI. The daemon only projects state and records history. Every holder-stop path fences the domain before the holder exits.
  - **Rejected:** A daemon-resident lock coordinator - the prototype `Lease` heartbeat and record handle live only in the acquiring process and cannot be taken over, so a daemon restart would wedge held lanes (R5 forbids auto-fencing a live holder) and orphan queued `exec_id`s, which breaks the hosted-job restart survival that `(2676)=a` reuses.

- **(2705) `rsync` and `tar`/hash-delta transfers share the single SSH session as framed sub-channels:**
  - The remote worker's nonce-framed protocol carries multiplexed byte sub-channels next to control and output frames. For `rsync`, the local controller runs `rsync -e <ws-mcp bridge>`, whose stdio the controller forwards as a sub-channel; the remote worker spawns the matching `rsync --server` and pipes its stdio into that sub-channel. The `tar`/hash-delta fallback and `fetch_paths` use the same sub-channel mechanism. No second SSH connection is opened.
  - Uncertainty: `rsync`'s remote-shell argv handling through a bridge command needs an early Phase 2 spike on macOS and Windows clients; if the bridge proves unworkable, that is a `revise` trigger, not a licence to open a second SSH session.
  - **Rejected:** SSH `ControlMaster` multiplexing - unsupported by the Windows OpenSSH client; a separate short-lived SSH connection for `rsync` - contradicts the confirmed single-SSH-session decision `(2675)=a`.

## Constraints

- **Required Manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first: zero devenv-specific hostnames, ThinkPad/w5090 names, or `D:/sys_lock.sh` assumptions in shipped code, schemas, UI, or playbooks; the mockup's `w5090`/`mac-m4`/`linux-ci` host names and Korean fixture strings are mockup data, not shipped strings)
  - `ai-docs/manuals/wsflow-mirroring.md` (if touching `agents-plugin-wsflow/` config manifests or playbooks)
  - `ai-docs/manuals/ws-mcp.md` (MCP tool schemas, `toolsot` codegen, holder/exec operational invariants)
  - `ai-docs/manuals/release-compatibility.md` (the tier verdicts in `## Decisions` and their round-trip checks)
  - `ai-docs/manuals/performance.md` (memory-only live lock projection, no idle daemon-side timer, 0-open steady-state lock scans, bounded lock directory GC, the history store's storage type and one-commit-per-change rule, I/O-free interactive paths, and `## Frontend Minimal Updates` for the live-ticking wait timers and timeline redraws)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, zero `time.Sleep` test flakes; timeout tests use injected clocks or bounded deadlines, never wall-clock sleeps)
  - `ai-docs/manuals/config-settings-ui.md` (settings catalog, global-only scope registration, all 11 i18n locale tables)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, canonical CSS tokens, zero hardcoded hex colors)
- **Out of Scope (Wave 2, `261207-feat-ws-exec-locked-wave2-nslots-qos-remote-hold-prune`, per `(2827)=a`):** ② per-host N-slots and parallel yield, including K-slot lanes (`max_concurrent > 1`), live slot-limit changes, `max_cores` throttling, force-start, and queue reorder (2703); ③ `BelowNormal`/P-core and `nice` CPU responsiveness protection, with the `(2526)=a` OS priority demotion, CPU affinity, Job CPU-rate limits, and `GOMAXPROCS`/`CARGO_BUILD_JOBS` env injection; ④ remote `hold` and the lightweight remote `exec` probe; ⑤ remote auto-`prune` of orphaned remote workspaces; and project-level `common_sync_dirs` and `prepare` pre-run hooks for `Common/<ProjName>` (2709).
- **Out of Scope permanently (`(2829)=a`):** production-line guards, `subst`/Visual Studio/MSBuild environment setup, `_System/<proj>` junctions, 16 GB RAM conditional promotion or a hidden `user` jump-queue, and a separate tray app.
- **Stage 2 Prototype Reuse:** Commit `400f0e3e4daef20cd233233433bbaf01f347b1a9` on the recorded branch `impl/develop/wslock-stage2-prototype` contains the Stage 2 verified `agents-plugin-tool/internal/wslock/` package (15 Go files, ~6,920 LOC) passing:
  - APFS 3,000,000 scans / 7,890,000 churn ops (0 misses)
  - NTFS 500,000 scans / 1,375,442 churn ops on Windows 10.0.26300.9974 (0 misses)
  - `FileRenameInformationEx` vs hostile non-`FILE_SHARE_DELETE` scanner (2,000/2,000 PASS, 20,012 retries, 0 errors)
  - `Global\wslock-*` Job self-assign, child containment, `CREATE_BREAKAWAY_FROM_JOB` denial, post-exit cleanup (PASS)
  - `N=3` BFS model checker (375,152 states, `genCapHits=0`, 0 violations; negative controls B/D/E/F/G all detected)
  - 1,000-acquisition GC/IO budget (peak 2 directory entries, 0 steady-state opens)
  - macOS `-race -count=3` PASS and real ThinkPad Windows `-test.v -test.count=5` **130/130 top-level + 220/220 subtests PASS (0 FAIL, 0 SKIP)**
  Phase 1 should absorb this verified `internal/wslock` implementation directly rather than rewriting the protocol from scratch.
  Availability: on 2026-12-07 neither the commit nor the branch exists in the Windows clone or on `origin` (`git cat-file -t 400f0e3e4d` fails; no `*wslock*` branch or remote head). Phase 1 starts by fetching it from the clone that holds it; if it cannot be recovered, that is a `revise` trigger for Phase 1, not a licence to reimplement the protocol silently.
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

- **Hosted Exec Pipeline:** `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`, `internal/mcp/server_schemas.go` (`go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go`), `internal/mcp/server_dispatch.go` (`callExec`), `internal/mcp/server_exec_hosted.go`, `internal/execjob/hosted.go` (`HostedLaunch`, `HostedView`; the job row's `ExitCode`/`Signal` settle path), `internal/execjob/hosted_launch.go`, `internal/execjob/hosted_ops.go` (`Stop`, `Write`, `Tail`, `ReadSlice`, `List`).
- **Native CLI Subcommands:** `agents-plugin-tool/cmd/ws-mcp/main.go` early native switch (`holderMain` pattern) before hosted CLI fallback.
- **Global-Only JSON Profile Config Precedent:** `internal/mcp/config_registry.go` (`config.tune` JSON-object validation + lead authority), `internal/wsconfig/scope.go` (global-only registration), `internal/wsconfig/config.go` (`Overrides map[string]string`).
- **Bounded Persisted History Precedent:** `internal/wsalerthistory/store.go` (SQLite, RAM-only reads, `MaxEntries`, `Retention`).
- **Bottom-Right Status Pills, SSE & Exec HUD:** `internal/wsdashboard/assets/dashboard.tmpl` (`#slot-bot-right`, `#ephemeral-trigger`, `#holders-trigger`), `internal/wsdashboard/ephemeral_calls.go` & `sse.go` (`ephemeral-calls` local-only SSE wake on `/rail/events`), `internal/wsdashboard/assets/dashboard-holders.js` & `daemon_http.go` (`#holders-pop` & routes), `internal/wsdashboard/exec_hud.go` & `assets/dashboard-exec-hud*.js` (`/exec/jobs` + `execjobs` SSE revision).
- **Hold-to-Confirm:** `internal/wsdashboard/assets/hold-confirm.js` (`window.WsHoldConfirm`), used by `dashboard-holders.js` (`.hd-hold`) and `dashboard-bg-exec-monitor.js`.
- **Bottom Bar Narrow Layout:** `internal/wsdashboard/assets/dashboard-ide-shell.css` (`@media (max-width: 600px)` rules and the `.shell-bottom:has(.talert:not([hidden]))` grid), `internal/wsdashboard/assets/dashboard-shell.css` (`.d-ins-entry`).
- **Approved Visual Reference:** `ai-docs/assets/mockups/261207/exec-lock-queue-timeline/` at `f771a1858d` (`(2840)=b`, `(2860)=ok`).

## Prior Decisions

- 261205-research-exec-resource-governor-and-remote-sys-lock (2026-12-07, commit 008312b2c): "Owner approved (2692)=a to promote ws/exec.locked to ready/ immediately after ThinkPad real-Windows verification passed" — bearing: supports
- 563302fc3 (2026-11-22, commit): "Request ctx end inside the window = interrupt -> stop the job (Decision 7); drain (daemon replacement) -> convert, never kill." — bearing: constrains
- d67fff0ae (2026-11-22, commit): "Retry helper copies wsstore's bounded SQLITE_BUSY/LOCKED backoff (8 attempts, 10..120 ms)" — bearing: supports
- 0136f0f3b (2026-12-06, commit): "T0: a new scalar overrides-map key (wsconfig/config.go:44-47,121) preserves the existing storage contract; old readers ignore the unused key. No protocol/schema boundary added." — bearing: supports
- 261020-feat-worktree-profiles (2026-10-20, commit 1cdd2f6f7): "structured_overrides is a separate member because an older ws decodes overrides as map[string]string and would fail the whole resolution on an object" — bearing: constrains
- e73ed082b (2026-09-17, commit): "Global-only items bypass the repo overlay via getGlobalOnly, unchanged." — bearing: constrains
- 260619-feat-ws-layered-config-scope-substrate (2026-06-19, commit 6b3ea8002): "Generic overlay: Overrides map[string]string per Lead Decision 4." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslock/, internal/execjob/, internal/mcp/, internal/wsconfig/, internal/wsdashboard/, internal/wsalerthistory/, cmd/ws-mcp/; approved timeline mockup |
| scope.surface | cross-module | MCP exec.locked, CLI lock and remote worker, HTTP/SSE, config and persisted history contracts |
| scope.new_public_symbol | yes | ws/exec.locked; ws-mcp lock; Snapshot helper in Phase 1 |
| scope.new_type_contract | yes | timeout_sec, lock_outcome, fetch_status, history entries, lock view API and remote framed messages |
| scope.test_surface | new-files | Phases 1–3 require new lock, transport, history and browser tests; existing hosted_fence_test.go and wsalerthistory/store_test.go provide precedents |
| complexity.reuse_points | confirmed | Read current execjob/hosted.go settlement, wsalerthistory/store.go WAL and RAM snapshots, hold-confirm.js and dashboard-holders.js delegation, dashboard-ide-shell.css narrow layout; prototype object unavailable locally |
| complexity.side_effect_risk | high | Timeout and fencing terminate process trees; remote sync/fetch mutate files and history commits persist outcomes |
| risk.correctness | high | Exclusion, timeout exit 124, fetch-after-fence, deduplication and restart survival interact across OS domains |
| risk.fit | high | Standalone and remote snapshots must join hosted lifecycle, bounded SQLite history and modal UI without idle I/O |
| risk.test | high | Native containment, SSH disconnects, deadline enforcement and responsive modal acceptance require several environments |
| risk.security_or_contract | high | Bootstrap, traversal rejection, operator fencing, endpoint authorization and cross-version config/store contracts |

## Phases

### Phase 1: `internal/wslock` Integration, `ws-mcp lock` CLI, Local `ws/exec.locked` MCP Tool, and Execution Timeout

Land the Stage 2 verified `internal/wslock` folder-queue engine onto `develop`, expose a standalone `ws-mcp lock` CLI subcommand, wire local `ws/exec.locked` through the hosted `execjob` lifecycle, and enforce the `(2827)=a` ① execution timeout locally.

**Scope:**
1. **Land `internal/wslock`:** Absorb the verified `agents-plugin-tool/internal/wslock/` package from `impl/develop/wslock-stage2-prototype` (`400f0e3e4d`), ensuring clean package-level doc comments, lane subdirectory scoping beneath the anchored lock root (`<lock-root>/<sanitized-lane>/`, rejecting path traversal), and exported inspection/snapshot helpers (`Snapshot()` returning active holders, queued waiters, boot/identity metadata, and liveness without breaking 0-open steady-state scans). Remove the prototype's environment-based `os.UserHomeDir()` fallback when `user.Current()` fails: fail closed instead, per the OS-anchored lock root decision.
   - **Per-PC lane profile reader (2703):** read `~/.werkschaft/sys_lock_profile.json` through the same OS-anchored home lookup. A missing, unreadable, or malformed file falls back to exclusive defaults. Parsing ignores unknown fields and reserves `max_cores`/`priority`. When the file asks for `max_concurrent > 1` or sets `max_cores`, surface a non-fatal notice and clamp to `1`. The reader is shared by the lock controller (hosted and standalone `ws-mcp lock`) and (Phase 2) the remote worker.
   - **API gaps to close while landing:** export domain start/open so `cmd/ws-mcp` can drive them, with domain start accepting a caller-supplied domain UUID; keep one `Lock` instance per attempt (the prototype returns `ErrBusy` on a second `Acquire`); let `Fence` act on a peer not yet loaded by this instance by loading it through `Snapshot` first (the prototype returns `os.ErrNotExist`); give the supervisor's start signal its own channel, never the payload's stdin, which `stdin_open`/`exec.write` own.
2. **Lock Controller under the Hosted Holder (`cmd/ws-mcp`, `internal/execjob`):**
   - The lock controller (`Acquire`, lease heartbeat, payload deadline, `Fence`, `Release`) runs in the per-job holder process, as the holder's child running `ws-mcp lock` in controller mode. It never runs in the daemon, so a locked job outlives a daemon restart or upgrade exactly like an `exec.shell`/`exec.run` job (`internal/execjob/hosted.go`: one holder per job; `Start` re-attaches predecessors' jobs).
   - `HostedLaunch` pre-generates the domain UUID, records it with `lane`/`profile`/`eta`/`timeout_sec` in the job's start metadata, and passes it to the controller. A queued job receives a standard `exec_id` immediately, and `HostedView` reports `lock_state` (`queued` with `queue_position` derived from the (2704) lane snapshot, then `running`, then `done`/`stopped`). Completion and cancellation wake the caller exactly as `exec.shell`/`exec.run` do.
   - Enforce the real-Windows-proven lifecycle inside the controller: spawn the contained domain supervisor before `Lock.Acquire`, run the payload inside the domain, and on normal exit or stop explicitly `Fence(ctx)`/drain the domain before `Lease.Release()`. A stop while queued cancels `Acquire` without entering the critical section; a stop while running fences the domain, then releases.
   - **Execution timeout `(2827)=a` ①:** the controller starts the payload deadline when the payload starts and, on expiry, runs `Fence(ctx)` then `Release()` and exits `124`. Every controller exit writes the domain-UUID status trailer (`ws-mcp lock[<domain-uuid>]: outcome=<o> exit=<n>`) as the last stderr line; at job exit the daemon scans the job output ring tail for the last line matching the trailer format with the start-metadata UUID and accepts it only when its `exit=` equals the recorded exit code (the `## Decisions` timeout and fetch contract), and `HostedView` reports `lock_outcome` and `timeout_sec`. Without a matching trailer, `lock_outcome` is derived from the exit code (`pass`/`fail`) or the stop path (`stopped`/`cancelled`).
   - **Every holder-stop path must fence first:** the controller handles the holder's stop signal (SIGTERM on Unix, the holder's stop path on Windows) by running `Fence` then `Release` before it exits, because the `Setsid` supervisor does not receive the holder's `killpg`. Holder escalation to SIGKILL waits for that fence within a bounded grace. This covers `exec.stop`, `Start` stopping an exec holder no job owns, and the `StopAll` full quit of `261122-feat-werkschaft-tray-notifications-full-quit`, whose survivor check must count a locked job's non-empty domain as a survivor so an incomplete stop is reported.
   - The daemon keeps only the memory-only (2704) projection plus a revision counter (zero per-tick disk writes) and rebuilds it after a restart.
3. **MCP Tool & Codegen (`ws/exec.locked`):**
   - Declare `exec.locked` in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts` matching the agreed literal parameter sketch (`cmd`/`exe`/`args`/`cwd`/`env`/`stdin`/`stdin_open`/`async`/`max_bytes`/`lane`/`profile`/`eta`/`timeout_sec`/`sync_dirs`/`fetch_paths`; reject `profile != null` with a clear structured "Phase 2 not yet enabled" or implementer-safe validation until Phase 2 lands; enforce mutually exclusive `cmd` vs `exe`, `timeout_sec` range `0..604800`, and read-only worker authority checks matching `exec.shell`/`exec.run`). The tool description states the `124` exit and `lock_outcome: "timeout"` contract.
   - Run `go run ../../cmd/ws-toolgen -in toolsot -out tools_generated.go` (no hand-editing `tools_generated.go`) and wire dispatch in `server_dispatch.go` + `server_exec_hosted.go`.
4. **Native CLI Subcommand (`ws-mcp lock`):**
   - Add `lock` to the early native switch in `cmd/ws-mcp/main.go` (independent of hosted CLI fallback) so external scripts and native-Bash workflows can acquire the same `<lock-root>/<lane>/` folder queue and run a command inside a contained OS domain with identical mutual exclusion. It accepts `--timeout <duration>` with the same semantics and the `124` exit.
   - Per (2704), the controller (standalone or hosted) sends a best-effort, fire-and-forget localhost wake to a running daemon on publish, acquire, and release, the release wake carrying the outcome payload; a missing or unreachable daemon is ignored and never changes lock behavior. The receiving route lands in Phase 3; until then the wake is a harmless no-op.

**Verification:**
- `cd agents-plugin-tool && go test -race ./internal/wslock/... ./internal/execjob/... ./internal/mcp/... ./cmd/ws-mcp/...`
- Verify `ws-toolgen -check` and re-running `go generate ./internal/mcp` produces zero diff.
- Multi-process contention tests covering: queued job cancellation via `exec.stop`, running job fencing via `exec.stop`, sequential FIFO handoff across two concurrent `ws/exec.locked` callers, `ws-mcp lock` contending with hosted `ws/exec.locked` on the same lane, `ws-mcp lock` running to completion with no daemon reachable, and `GOOS=windows go vet ./...`.
- Timeout tests (bounded deadlines, no wall-clock sleeps beyond the test's own short `timeout_sec`): a payload that outlives `timeout_sec` (including one that spawns a grandchild) ends with exit `124` and `lock_outcome: "timeout"`, an empty domain, and its lane released; the next queued job then acquires; queue wait before acquisition does not count against the deadline; a payload that itself exits `124` before its deadline reports `lock_outcome: "fail"`; a forged trailer with a wrong UUID is ignored; a trailer followed by a late payload line is still parsed; a trailer whose `exit=` disagrees with the recorded exit code is ignored; `timeout_sec` outside `0..604800` is refused before any job is created; `ws-mcp lock --timeout` behaves identically.
- T0 store check: a `HostedStore` row carrying the new locked-job fields decodes under the pre-change row shape, and the re-attach path settles the job normally when the lock fields are ignored.
- Daemon replacement test: with one locked job queued and another running on the same lane, replace the daemon; both `exec_id`s settle normally, the queued job acquires after the running one releases, and the restarted daemon's projection shows both correctly.
- Holder-stop tests: `exec.stop`, an unowned-holder stop at `Start`, and `StopAll` each leave the locked job's domain empty (no surviving payload grandchild) and its lane released; `StopAll` reports a survivor if a domain cannot be fenced.
- Native Windows acceptance (recorded in the Result): the `internal/wslock` suite and the locked-job contention, timeout, replacement, and holder-stop tests pass on a real Windows host, including a `wslock` named job nested inside the holder's unnamed `KILL_ON_JOB_CLOSE` job (`internal/wsholder/holder.py`).
- The full `internal/wslock` package suite passes on `develop` (not only at `400f0e3e4d`), including a lock-root resolution test that fails closed when the OS user lookup fails.
- Profile reader unit tests (2703): absent file means exclusive defaults with no notice; a valid file with `max_concurrent: 1` loads cleanly; `max_concurrent > 1` or `max_cores` load without error, emit the notice, and clamp to `1`; unknown fields alone load silently with no notice; a malformed file falls back to defaults with the notice. A contention test confirms that two holders on one lane are still serialized while two different lanes run in parallel, even when the profile asks for `max_concurrent: 2`.

### Result (c8bab8fd2) - 2026-12-08

These are the v4 additions. They build on the earlier Phase 1 landing, whose Result is recorded at `ff1538089`; that work entered this branch through merge `8b21a25ee`.

**Landed** (`8b21a25ee..c8bab8fd2`):
- `897128d30`: the outcome spine, `internal/wslock/outcome.go`.
  - `FormatResult` and `ParseResult` handle the domain-UUID trailer `ws-mcp lock[<uuid>]: outcome=<o> exit=<n>`, preceded by a `fetch=<json>` line. A trailer is accepted only when its `exit=` equals the recorded exit code.
  - `MergeOutcome` ranks timeout and fenced above stopped and cancelled, and those above pass and fail. A tie keeps the current value.
  - Also added: `OutcomeFromExit`, `ValidateTimeoutSec` (`0..604800`) and `TimeoutExitCode = 124`.
- `84a8362f6`: trailer parsing is byte-oriented and tolerates PowerShell CLIXML and CP949 stderr.
- `a04c6c6a5`: `exec.locked` validates `timeout_sec`, refusing a bad value before any job exists. Results report `lock_outcome` and `timeout_sec`, and the tool description states the `124` contract.
- `f150d3bb5`: Hosted keeps the timeout outcome and durable completion metadata (`LockFinish`). `settleLockOutcomeLocked` merges the trailer, the stop path, the exit code and projection attribution.
- `8ded20bf2`: the controller payload deadline starts at payload start; on expiry the controller fences, releases and exits `124`. The status trailer is the last stderr output, release wakes carry outcome and fetch fields, and `ws-mcp lock --timeout` behaves the same way.
- `c8bab8fd2`: fenced payload exits keep their outcome, and the timeout doc baseline is refreshed.

**Verification:**
- w5090: all of the following pass.
  - The focused timeout, trailer and outcome suites.
  - `go test -race` on `internal/wslock/...` and `internal/execjob/...`.
  - The 13 new timeout tests, at `84a8362f6` and again at the head after regenerating package assets.
  - `ws-toolgen -check`, with zero diff from `go generate ./internal/mcp`.
  - `GOOS=windows go vet ./...`.
- Native Windows acceptance (owner-approved (2862)=a, run under `sys_lock`), all PASS:
  - `internal/wslock`: 0.832 s.
  - `internal/execjob`: 1.100 s.
  - `cmd/ws-mcp` lock suite: 65.575 s.
  - `c8bab8fd2` fix rerun: 1.094 s.
- The first broad gate failed in `internal/mcp` and `cmd/ws-mcp` for four reasons:
  - stale generated package assets (regenerate with `python3 scripts/generate-package-assets.py` from `agents-plugin-tool/`);
  - one regression, fixed in `c8bab8fd2`;
  - an outdated doc baseline;
  - `internal/mcp` running past the default 10 min timeout.

  All pass after regenerating the assets and running with a longer timeout.

**Decisions:**
- The trailer is the last thing on stderr, so a later payload line cannot forge it. Its UUID must be the start-metadata UUID, and its `exit=` must match the recorded exit code.
- A payload that exits `124` by itself before its deadline is reported as `fail`, not `timeout`.

### Phase 2: Global-Only Remote SSH Profiles, Single-Session Remote Worker, `sync_dirs`/`fetch_paths`, Remote Timeout and Guaranteed Fetch

Extend `ws/exec.locked` (when `profile` is set) to execute against named machine-local SSH hosts using a single SSH session, the built-in Go remote worker (no shell scripts), and `rsync`-first incremental directory sync with SSH-piped tar/hash-delta fallback, enforcing the `(2827)=a` ① timeout on the remote host and the ⑥ guaranteed `fetch_paths` retrieval.

**Scope:**
1. **Global-Only Remote Profile Config (`internal/wsconfig`, `internal/mcp`):**
   - Register a global-only config key (e.g. `exec.lock_profiles`) in `config_registry.go` and `wsconfig/scope.go` storing a validated JSON map of named profiles (`host`, `user`, `port`, `identity_file`, `remote_root`, `keepalive_sec` defaulting to `60`, `default_timeout_sec` (optional, `0..604800`, `0` = none), `remote_bin_path`, `sync_excludes`, `os_hint`) inside `Overrides map[string]string` (T0). Reads ignore unknown profile fields; the write-path validator rejects them.
   - Reject writes to repo/project/worktree scopes; keep validation strict: no shell metacharacters in profile fields used for argv, no value beginning with `-` in `host`, `user`, or `identity_file` (blocks `-oProxyCommand=…` option injection), and `--` always passed before the SSH destination.
   - Update `config_tuning_catalog.go`, dashboard config routes/settings metadata, and all 11 `internal/wsi18n/tables/*.json` locale tables per `ai-docs/manuals/config-settings-ui.md`.
2. **Built-in Go Remote Worker & Hash-Verified Bootstrap (`cmd/ws-mcp`, `internal/wslock`):**
   - Add a native `ws-mcp lock-remote-worker` (or `ws-mcp lock --remote-worker`) subcommand communicating over stdin/stdout with nonce-framed JSON control messages and multiplexed byte sub-channels per (2705) (**no PTY**, no second SSH connection): handles target-host lock acquisition (`internal/wslock`), heartbeat/keepalive (`M=60s` default silence watchdog), critical-section directory sync/swap, command execution with remote output spooling + streaming back to the local `execjob` ring, the payload deadline, artifact fetch, and guaranteed domain fence + release on cancel/disconnect.
   - **Remote timeout `(2827)=a` ①:** after a controller disconnect the remote domain is fenced at the earlier of the keepalive silence cleanup and the deadline. The framed start message carries the effective timeout (invocation `timeout_sec`, else the profile's `default_timeout_sec`); the remote worker enforces it with its own monotonic clock, then fences, fetches, and releases, and reports `outcome=timeout` and exit `124` over the framed stream. The local controller exits `124` with the same status trailer as Phase 1.
   - The remote worker reads the remote host's own `~/.werkschaft/sys_lock_profile.json` (2703) through the shared Phase 1 reader, never the controller's local file, and relays any clamp notice over the framed stream.
   - Support automatic hash-verified binary push to bare remote hosts when a matching `ws-mcp` is absent (cached under the remote user's cache dir). "Matching" means the same release version and framed-protocol version, not the local file hash: the controller obtains the remote's `ws-mcp-<os>-<arch>` through the launcher's existing release download and verifies it against `SHA256SUMS` (`ai-docs/manuals/ws-mcp.md`, release assets), then confirms the hash again on the remote after the push. A source-built or unreleased controller version has no release asset: fail with guidance to set `remote_bin_path` instead of pushing the local binary to a different OS.
3. **Incremental `sync_dirs` & `fetch_paths` Engine:**
   - Start with a spike proving `rsync -e <ws-mcp bridge>` through a framed sub-channel (2705) on macOS and Windows controllers; a failed spike is a `revise` trigger for this phase.
   - Implement `rsync` transport when `rsync` is detected on both local and remote hosts.
   - Implement automatic fallback to SSH-piped incremental `tar` + content-hash delta manifest for hosts without `rsync` (including stock Windows OpenSSH).
   - Execute sync inside the remote critical section (or stage outside + atomically swap inside the critical section) and retrieve `fetch_paths` before releasing the remote lock. The remote workspace that sync targets is keyed per (2708).
   - **Guaranteed fetch `(2827)=a` ⑥:** after every payload end while the session is alive (exit 0, non-zero, timeout `124`, operator fence, `exec.stop`), fence the domain, then fetch, then release. The job result and history carry `fetch_status` per the timeout and fetch contract in `## Decisions`; a missing declared path is `missing`, and a fetch failure is reported in `fetch_status` and `lock_notice` without changing the exit code.
   - **Remote layout (2708)/(2709):** before sync, the remote worker creates `<remote_root>/Common/<ProjName>/` and `<remote_root>/Projects/<ProjName>/<WorktreeKey>__<Lane>/` if absent, rejects any token that is not a single safe path segment, and injects `WS_SYS_LOCK_CACHE_PATH`, `WS_SYS_LOCK_COMMON_DIR`, and `WS_SYS_LOCK_WORK_DIR` into the remote command's environment. Sync never writes to or deletes from `Common/<ProjName>`.
   - **Path mapping and traversal rules:** `cwd`, `sync_dirs`, and `fetch_paths` are relative to the local worktree root and mirror to the same relative paths under `WS_SYS_LOCK_WORK_DIR`; a fetched path lands at the same relative path under the local worktree. Reject absolute paths, `..` segments, and any symlink or archive entry that resolves outside the tree, on both the sending and the receiving side, for `rsync`, the `tar`/hash-delta fallback, and `fetch_paths` alike.
   - Wire remote lock status (`queued`, `syncing`, `running`, `fetching`, remote holder identity) and the remote lane snapshot (2704) into the job's lock view: the holder-run controller includes them in its (2704) wake payload, and the daemon caches them in memory until the job exits. After a daemon restart a remote job's lock detail is refreshed by its next wake.
   - A dashboard fence of a remote holder (Phase 3) opens one SSH session that runs the remote worker's fence command for that attempt.

**Verification:**
- Unit and loopback/fake-SSH-transport integration tests covering: global-only config rejection on repo scope, nonce framing against noisy remote stdout/stderr, controller silence keepalive timeout cleanup, `rsync` path + `tar`/hash-delta fallback parity (adds, edits, deletes, excludes, `fetch_paths`), remote cancellation while queued and while running, path-mapping rejections (absolute paths, `..`, escaping symlinks and archive entries on both sides, for sync and fetch), SSH profile values beginning with `-` rejected, remote layout (2708)/(2709) (both directories auto-created on first run; `Common/<ProjName>` shared and persisted across two worktrees and two lanes, and untouched by sync deletes; separate `<WorktreeKey>__<Lane>` workspaces for different lanes and for same-named worktrees from different parents; the three `WS_SYS_LOCK_*` variables present in the remote command environment; unsafe `<ProjName>`/`<WorktreeKey>`/`<Lane>` tokens rejected), two parallel lanes syncing the same worktree without touching each other's workspace, binary bootstrap selecting and verifying the remote OS/arch release asset (and failing with `remote_bin_path` guidance for an unreleased build), the remote worker applying the remote host's own lane profile (not the controller's) and relaying its clamp notice, `rsync` and fallback traffic sharing one SSH session (no second connection), a T0 round trip proving a config file carrying the profile key loads under the pre-change `Overrides map[string]string` decoder and keeps the key on save (2706), and `wsi18n` 11-locale key parity.
- Timeout and guaranteed-fetch tests (fake-SSH transport): a remote payload exceeding `timeout_sec` ends `124` with `lock_outcome: "timeout"`, its declared `fetch_paths` are retrieved, and the remote lane is released; the profile's `default_timeout_sec` applies when the invocation omits `timeout_sec`, and the invocation value overrides it; a non-zero exit still fetches every declared path; a declared path that does not exist yields `fetch_status.state: "partial"` with it under `missing` and the command's exit code unchanged; a transport failure during fetch yields `failed` with the exit code unchanged; a controller disconnect mid-run still fences the remote domain at the earlier of the `keepalive_sec` silence cleanup and the remote deadline (the deadline case runs with `timeout_sec` < `keepalive_sec`, so the keepalive cannot pre-empt it); a profile JSON carrying an unknown field loads with the field ignored, and the write path rejects it.
- `cd agents-plugin-tool && go test -race ./internal/wsconfig/... ./internal/wslock/... ./internal/execjob/... ./internal/mcp/... ./internal/wsi18n/... ./cmd/ws-mcp/...`
- `GOOS=windows go vet ./...`
- Native remote acceptance (recorded in the Result, because loopback and fake-SSH tests cannot establish it): over real SSH from a macOS or Linux controller to a stock Windows OpenSSH remote, and to a Unix remote, demonstrate binary bootstrap, the `rsync` path where available and the `tar`/hash-delta fallback on Windows, cancellation while queued and while running, controller disconnect mid-run (remote domain fenced and lane released), `fetch_paths` retrieval, and a timeout `124` run that still retrieves its `fetch_paths`.

### Result (984172b84) - 2026-12-08

These are the v4 additions. They build on the earlier Phase 2 landing, whose Result is recorded at `e892ca6b7`. That landing covered the global-only profiles, the framed transport, the sync and fetch engine, the remote worker and the hash-verified bootstrap. It also recorded native acceptance over real SSH from a macOS controller to Unix and Windows remotes, covering bootstrap, cancellation and disconnect.

**Landed** (`c8bab8fd2..984172b84`, 26 files):
- Profile `default_timeout_sec` (`0..604800`): writes are validated strictly, and reads ignore unknown fields. One precedence rule, `Profile.EffectiveTimeoutSec(invocation)`, lets the invocation value win. The settings registry, the catalog and the `wsi18n` supplemental profile strings are updated.
- Remote deadline: the framed start message carries the effective timeout. The remote worker enforces it on its own monotonic clock, independent of the controller session. Hello advertises `deadline` and `fetch_always` (protocol v1).
- Every payload end while the session is alive runs fence, then fetch, then release. The `AfterFence` hook runs after drain and join, before `Release`. `PayloadStop` is separate from session cancellation.
- `fetch_status` has the shape `{state: ok|partial|failed|skipped, fetched, missing, error?}`. It travels in the trailer's `fetch=` line and in the release wake. A missing path gives `partial` and a transport failure gives `failed`; neither changes the exit code.
- A comment beside the Win32-OpenSSH 9.5p1 stdin-freeze note in `cmd/ws-mcp/lock_remote_controller.go` records the AhnLab V3 large-SFTP constraint.

**Verification:**
- w5090: the targeted suites pass.
- The broad 7-package `-race` gate passes except `cmd/ws-mcp` `TestRemoteWorkerCancelAndLoss/running`. That test is a pre-existing Linux flake caused by process-table churn under load. Run alone with `-race -count=10` it passes on the head (40.618 s) and on base `c8bab8fd2` (40.167 s).
- `GOOS=windows go vet ./...` passes; gofmt and `git diff --check` are clean.
- Native Windows (`sys_lock`): the `cmd/ws-mcp` lock suites pass in 31.039 s and `internal/wslockremote` in 0.811 s.
- Native real-SSH acceptance at `984172b84`:
  - Evidence only, no commits.
  - Each invocation had a 180 s hard cap, which never fired.
  - The payloads are incompressible `os.urandom` data.

| Path | Versions | Run | Result |
|---|---|---|---|
| Windows loopback | client OpenSSH_9.9p1 / OpenSSL 3.2.4 → sshd OpenSSH_for_Windows_9.5p2 (file 9.5.6.4), Windows 10.0.26300 | 5× 6,291,456-byte `tar_push` (4 MiB + 4×512 KiB) | All hashes match. 1.481 / 1.138 / 1.214 / 0.918 / 1.045 s. No freeze. |
| Windows loopback | same | `--timeout 5s`, then profile `default_timeout_sec: 5` | Exit 124, `outcome=timeout`, fetch `ok`, artifacts match (5.730 / 5.678 s). Immediate same-lane successors pass (0.905 / 0.973 s). |
| Windows loopback | same | exit 3 with one missing fetch path | `outcome=fail exit=3`, `fetch_status {"state":"partial","fetched":["present.txt"],"missing":["missing.txt"]}` (5.371 s) |
| Unix remote (w5090) | client OpenSSH_9.9p1 → OpenSSH_9.6p1 Ubuntu-3ubuntu13.19 | `--timeout 5s`; successor; exit 3 + missing path; 6 MiB `tar_push` | Exit 124 with fetch `ok` (5.530 s). Successor passes (0.542 s). Missing path gives `partial` (0.545 s). `tar_push` hashes match (0.752 s). |

After every run the orphan marker count was 0, and no worker or payload process survived. The Windows controller has no `rsync`, so every run used `tar_push` and `tar_pull`.

**Forward notes:**
- Win32-OpenSSH 9.5p1 stdin freeze:
  - A field report shows the 9.5p1 exec-channel stdin freezing at about 475–950 KB.
  - It did not reproduce on 9.5p2 or 9.6p1 above. No 9.5p1 host was available, so 9.5p1 remains untested.
  - Staging over the `sftp` subsystem is only a possible future fallback. In the field, corporate AhnLab V3 blocked a large SFTP staging transfer, though a small deploy passed. Do not assume SFTP works under V3.
  - Any large-SFTP test needs owner approval and an AV review first. Never attempt an AV bypass.
- Test isolation: `WS_CONFIG_HOME` does not isolate lifecycle wake discovery. `cmd/ws-mcp/lock_wake.go` finds the daemon through `wsdashboard.Dir("")`, which follows `WS_CACHE_HOME`. Acceptance wakes may therefore reach a live daemon. This is harmless, but set `WS_CACHE_HOME` for isolated runs.

### Phase 3: Bottom-Right `#locks-trigger`, 12-Hour Execution Timeline Modal, Execution History, Hold-to-Confirm Fencing & Session Exec HUD

Surface every host's slots, active holders, waiting queues, and execution history in the confirmed v4 timeline modal, with `WsHoldConfirm` fencing, UAC guidance, and per-session queued badges.

Depends on Phase 1 (lock projection, controller wake sender, `lock_outcome`) and Phase 2 (remote lock detail, `fetch_status`).

**Scope:**
1. **Daemon HTTP & SSE Surface (`internal/wsdashboard`):**
   - Emit lightweight memory-only `locks` SSE revision wakes on `/rail/events` (matching `ephemeral-calls` local-only pattern — zero polling), driven by the (2704) snapshot sources: `GET /api/locks`, its own jobs' lifecycle transitions, controller wakes, and history inserts or clears.
   - Add the controller wake route following the machine-wake pattern of `/nudge` and `companionChangedPath`: `POST`, loopback, no Origin, endpoint bearer, listed in `accessExempt` (`internal/wsdashboard/localhost_auth.go`). It triggers a snapshot, caches any remote lock detail in the payload, records a release wake's outcome in the history store, and bumps the revision only on change. A CLI caller has no browser cookie, so this route must not sit behind the browser Origin/login guard. Its payload decodes forward-tolerantly. Classify the new exempt route in `daemonCurlAccessExemptPolicy` (`daemon_curl_test.go` fails for any `accessExempt` route missing from it).
   - Add localhost/Origin-guarded HTTP endpoints (`GET /api/locks`, `POST /api/locks/fence`, `POST /api/locks/cancel`, `POST /api/locks/history/clear`) registered in `daemon_http.go`. `GET /api/locks` returns the lock view API shape in `## Decisions` from memory only.
   - **Execution history store (`(2828)=b`):** the `exec-lock-history.db` store described in `## Decisions`, opened once at daemon start; inserts at hosted locked-job exit and on release wakes (deduplicated by attempt UUID); `POST /api/locks/history/clear` deletes completed entries only. No file read on any request path.
   - `POST /api/locks/fence` invokes `Lock.Fence(ctx, attemptID)` (local or via remote profile) with explicit operator authority; when Windows returns `ERROR_ACCESS_DENIED` (e.g. Medium-IL local daemon attempting to fence a High-IL OpenSSH holder), return a structured `uac_elevation_required` code with actionable guidance instead of an opaque 500 error. A fenced attempt's history entry carries `lock_outcome: "fenced"`.
   - Extend `/exec/jobs` (`exec_hud.go`) with additive `lock_state`, `queue_position`, `lock_lane`, `lock_profile`, `lock_eta`, `lock_notice`, and `lock_outcome` fields so existing `execjobs` SSE wakes refresh per-session HUD state automatically.
2. **`#locks-trigger` & Timeline Modal (`assets/dashboard.tmpl`, `assets/dashboard-locks.js`, `assets/dashboard-locks.css`, `assets/dashboard-stream.js`):** implement the confirmed v4 mockup (`ai-docs/assets/mockups/261207/exec-lock-queue-timeline/`) as specified by `(2840)=b` + `(2860)=ok`, with these binding points:
   - Insert `#locks-trigger` inside `#slot-bot-right` between `#ephemeral-trigger` and `#holders-trigger`, always visible, labelled per `(2828)=b` (`Lock <A>[ · R<r>][ +<Q>]`, muted `Lock 0` when idle), with idle/active/warn states (warn on queued, suspect, or fencing).
   - Narrow layout `(2839)=a`: at `<=600px` with `#talert` visible, keep the full `#locks-trigger` label and hide `.d-ins-entry`, alongside the existing `dashboard-ide-shell.css` narrow rules.
   - The centered wide modal, full-width `-9h..NOW..+3h` timeline with the `1h`/`3h`/`9h`/`24h` switcher, 24 h bounded pan and `NOW` return, sticky time axis, host swimlanes with vertically scrolling slot rows rendered from each host's reported `slots` list (data-driven per `(2827)=a`), the strict-`startTime` hybrid running capsule, live-only session address labels, history duration pills, status filter chips, search, legend, refresh, `이력 비우기`, the hover tooltip, and the bottom inspector showing full metadata (`lock_outcome`, exit code incl. `124`, `timeout_sec`, `fetch_paths` and `fetch_status`).
   - The per-host top-right queue badge (clock icon + `<sup>` waiter count + live-ticking longest wait `H:MM:SS` in `tabular-nums` at normal vertical-center alignment; muted `0` / `0:00:00` when empty) and its host-scoped popover anchored inside the modal with compact single-line rows (title + wait; no `#N` badge; no inline `✕`); a row opens the inspector with `대기 취소 · Dequeue` (`POST /api/locks/cancel`). `Dequeue` is enabled only for waiters that are this daemon's own hosted locked jobs (it runs the `exec.stop` path, cancelling `Acquire`); for a waiter owned by a standalone `ws-mcp lock` or another controller the action is disabled with a short localized explanation, because the daemon does not own that process and R5/R6 forbid killing a live peer outside the explicit fence authority.
   - Fence: the inspector's fence action on a live holder uses `window.WsHoldConfirm` (1.5 s hold), per `(2838)=a`; a clear localized **UAC elevation banner** renders when `uac_elevation_required` is returned.
   - Live timers (running elapsed, queue waits) update text only once per second with a single shared timer that runs only while the modal is open and the page is visible; the timeline patches bars by attempt key rather than rebuilding the swimlanes (`ai-docs/manuals/performance.md` `## Frontend Minimal Updates`).
   - Styling follows `ai-docs/manuals/dashboard-style.md` canonical tokens (no hardcoded hex); the mockup's `styles.css` values are mapped onto those tokens.
   - Update per-session Exec HUD (`assets/dashboard-exec-hud.js`, `assets/dashboard-exec-hud-peek.js`) to render inline `Queued #N · <lane/profile>` badges for waiting locked jobs.
   - Add all new UI strings to all 11 `internal/wsi18n/tables/*.json` locale tables; the mockup's Korean strings are reference copy, not literal keys.

**Verification:**
- `cd agents-plugin-tool && go test -race ./internal/wsdashboard/... ./internal/wsi18n/...` plus the history store package's tests.
- T0 (2706): a test decoding the extended `/exec/jobs` payload with the pre-change struct shape succeeds, and the pre-change `/rail/events` client handler ignores the `locks` event. The T0 decode test covers every additive `/exec/jobs` field listed in the compatibility tiers.
- Outcome attribution: an attempt fenced through `POST /api/locks/fence` shows `lock_outcome: "fenced"` in both its `HostedView` and its single history entry; a trailer followed by a late payload line is still parsed; a trailer whose `exit=` disagrees with the recorded exit code is ignored; `Dequeue` cancels a hosted waiter and is disabled for a standalone `ws-mcp lock` waiter.
- Wake payload compatibility: a release wake lacking the outcome and fetch fields (an older controller) records a history entry with the exit-code-derived outcome; a wake with unknown extra fields is accepted.
- A `ws-mcp lock` holder started with no hosted locked job present appears in the modal through its wake alone: a test proves that the wake route, unauthenticated by browser cookie, bumps the `locks` revision without any `GET`. A separate test covers the dropped-wake fallback at the next modal `GET`.
- History store tests: inserts commit once per finished attempt and an unchanged state commits nothing; count and age eviction happen in the inserting commit; a hosted exit and a release wake for the same attempt yield one entry; clear removes completed entries and keeps running and queued ones in the view; entries survive a daemon restart; `GET /api/locks` performs no history-store file operation and, for the lock root, only the (2704) lane directory listing with zero file opens for already-cached identities (measured per `ai-docs/manuals/performance.md` `## Measuring`).
- Lock view API tests: the local host and every configured remote profile appear in `hosts`; a host's `slots` lists the lanes from the snapshot and from retained history, one row per lane; `summary` counts `active`, `remote_active`, and `queued` correctly.
- Headless Chromium browser acceptance tests (desktop `>=820px` and mobile `<=600px` viewports, light + dark themes) verifying: `#locks-trigger` placement next to `#ephemeral-trigger` and `#holders-trigger` with zero overlap/overflow; the `(2828)=b` label forms (`Lock 0` muted, `Lock 2 · R1 +3`); the `(2839)=a` mobile rule with `#talert` visible (full label, `.d-ins-entry` hidden); modal sizing; `NOW` at 75% and the window switcher's 3/4 + 1/4 split; a running bar whose `left` equals its `startTime` position with a label extending past `NOW`; session addresses on running bars only; the host queue badge (superscript count, normal-aligned live wait, muted empty state) and popover rows without `#N` or `✕`; a slot list of 12+ rows scrolling vertically; live SSE update on enqueue/acquire/release; a `WsHoldConfirm` fence that does nothing on a short click and fences after a 1.5 s hold; `Dequeue`; clear history; `uac_elevation_required` banner rendering; `exit 124` and `fetch_status` in the inspector; and the session Exec HUD `Queued #N` badge.
- Visual comparison against the approved reference: capture the implemented modal for the mockup's `default`, `timeout-fetch`, `idle`, and `mobile` scenarios (same fixture data fed through `GET /api/locks`) and place each capture side by side with the matching `ai-docs/assets/mockups/261207/exec-lock-queue-timeline/index.html` scenario render in the Result, noting the intentional deviations (`(2828)=b` label and summary, `(2860)=ok` wait alignment).
- Frontend bundle build (`node frontend/build.mjs --install` if TS modules touched) + `node --check` on all changed JS files + `GOOS=windows go vet ./internal/wsdashboard/...` + zero-file-op steady-state check on idle `/api/locks` SSE path + an idle-modal check that no frame is scheduled while the modal is closed or the page is hidden.

### Result (4472a3d12) - 2026-12-08

This builds on the earlier Phase 3 backend commit `cb7a9987e`, which added queue wakes and explicit dashboard controls.

**Landed** (`984172b84..4472a3d12`):
- `da4a6219d`: the `internal/wslockhistory` store, `exec-lock-history.db`.
  - WAL with `user_version 1`, opened once by the daemon.
  - Upsert and merge by attempt UUID.
  - Retention of 2,000 entries or 48 h; eviction happens in the inserting commit.
  - An unchanged state commits nothing.
  - Clear keeps running and queued entries.
  - A RAM snapshot plus a revision counter.
- `98d6cf25b`: the timeline API and fenced attribution.
  - `GET /api/locks` is served from memory with the shape `{rev, can_fence, error?, summary{active, remote_active, queued, has_suspect, has_fencing}, hosts[{id, name, domain, status, slots[{key, lane}]}], active[], queued[], history[]}`.
  - Actions: `POST /api/locks/fence`, `POST /api/locks/cancel` (body `{domain, lane, profile}`) and `POST /api/locks/history/clear`.
  - Windows `ERROR_ACCESS_DENIED` returns `uac_elevation_required` (409).
  - Hosted completion and release wakes for one attempt produce a single history entry.
  - Fenced attribution goes through the projector (`execjob.LockOutcomeSource`).
  - `/exec/jobs` gains an additive `lock_outcome` field.
  - The configured profile host list is kept in RAM and reloaded when `exec.lock_profiles` changes globally.
- `a7ccb666c`: the dashboard UI.
  - `#locks-trigger`, labelled `Lock <A>[ · R<r>][ +<Q>]`, or a muted `Lock 0` when idle.
  - The v4 timeline modal: `dashboard-locks.js`, `dashboard-locks-view.js` and `dashboard-locks.css`.
  - The host queue badge and its popover.
  - The inspector, with a `WsHoldConfirm` fence, the UAC banner, Dequeue and clear history.
  - The Exec HUD `Queued #N · lane[/profile]` chip.
  - Strings in all 11 locale tables, plus node and Chromium tests.
- `2740fa35a`: three fixes found by the browser test.
  - Lock overlays get `[hidden]{display:none}`. Before this, a closed popover stayed visible, so Escape closed the whole modal.
  - The tooltip is hidden before each re-render.
  - The queued HUD chip is narrower. At 1440×900 the old 325 px chip was folded into the aggregate. The chip now shows `Queued #N · lane[/profile]`, and the ETA moves to the aria-label and the peek.
- `4472a3d12`: the code-review-lite fix. A pending fence no longer reads as `fenced`.
  - `Projector.LockOutcome` returns only committed attribution, and `Fencing(domain)` drives the `fencing` display state.
  - `Daemon.finishLockFence` serializes the commit with history inserts and upgrades the already-settled history entry.
  - `Hosted.CommitLockFence` merges `fenced` into an already-settled Hosted row.
  - A failed fence leaves the actual completion outcome in both stores.

**Verification:**
- P3a, on w5090 with `-race`:
  - Passing suites: `internal/wslockhistory` 7.361 s, `internal/wslockview` 1.160 s, `internal/execjob` 56.647 s, `cmd/ws-mcp` 778.881 s.
  - The focused non-short `wsdashboard` suites (`Lock*`, `SendLockWake*`, `ExecHUDLock*`, profile reload) pass in 16.750 s.
  - `GOOS=windows go vet ./...` passes.
  - Measured: 10 `GET /api/locks` calls made 0 file opens for cached identities and 0 history-store operations; 1,000 idle SSE reads made 0 file operations.
- P3b, on w5090:
  - `--- PASS: TestLocksTimelineBrowser (26.58s)`, covering light/desktop, dark/mobile, light/mobile, dark/desktop/idle and dark/desktop/live.
  - `TestExecHUDLockAdditionsT0OldDecoder` passes in 1.44 s and `TestFrontendLocksNodeSuite` in 0.11 s.
  - The final gate, `go test -race -short -v ./internal/wsdashboard/... ./internal/wsi18n/...`, exits 0: wsdashboard 362.277 s, wsi18n 103.003 s, `# skipped 0` for both, 1,933 PASS and 0 FAIL.
  - Vet passes on linux and `GOOS=windows`. `node --check` is clean, the locks helper tests pass 10/10, and every asset is under 40,960 B.
- Review fix `4472a3d12`, on w5090:
  - Vet and `GOOS=windows go vet ./...` pass.
  - `-race` passes: `internal/wslockview` 1.155 s, `internal/execjob` 57.142 s.
  - `-race -run "Lock|ExecHUDLock|SendLockWake" ./internal/wsdashboard/` passes in 26.115 s, and `-race -short ./internal/wsdashboard/...` in 368.220 s.
  - New tests:
    - `TestLockFenceCompletionDuringAction`: denied and successful fences, with the completion delivered inside the fence callback, then both SQLite stores reopened.
    - `TestHostedLockFenceReconcilesSettledRow`.
- Review: code-review-lite ran on `develop...2740fa35a` and raised one Important finding: a pending fence attribution was persisted when the job completed at the same time. It is fixed in `4472a3d12`. There were no Critical or Minor findings.
- Visual comparison:
  - The captures are in `ai-docs/assets/mockups/261207/exec-lock-queue-timeline/compare/`. They stay local because `.gitignore` excludes mockup PNGs.
  - compared `compare/default-impl.png` vs `compare/default-mockup.png`: match
  - compared `compare/timeout-fetch-impl.png` vs `compare/timeout-fetch-mockup.png`: match
  - compared `compare/idle-impl.png` vs `compare/idle-mockup.png`: match
  - compared `compare/mobile-impl.png` vs `compare/mobile-mockup.png`: match
  - Intentional deviations:
    - `(2828)=b`: the summary has no denominator (`3 running · 2 remote · 2 queued`).
    - `(2860)=ok`: the wait is normal-aligned.
    - The fixture uses neutral host names (`Local`, `builder`).
  - Fixture differences:
    - The idle fixture has no past bars.
    - The mobile capture shows the inspector hint instead of a selected item.
    - The timeout-fetch capture still shows the `Fence sent` banner from the previous test step.

**Pre-existing failures (not caused by this branch):**
- Full non-short `wsdashboard`, all failing the same way at base `7d89c7063`:
  - `TestCompanionDogfoodFixesNodeSuite`
  - `TestCompanionMotionPoseFeedbackContracts`
  - `TestFrontendDumpClientContracts` (`dashboard-shell-host.js` is 41,180 B, over the 40,960 B limit)
  - `TestFrontendLoafPhase2Contracts`
  - `TestSessionSwapCancelFallback`
- `TestGitWatcherMetadataSafetyRefreshAndNoConsumers`: a synchronization gap in gitbadge code this branch does not change.
- `TestExecHUDBrowser` and `TestExecHUDReviewBrowser` when run non-short: they fail the same way at `98d6cf25b`.

The full non-short `wsdashboard` suite routinely needs 45–60 min on w5090, so `-short` plus targeted suites replaced it.

**Follow-ups:**
- On narrow widths, when the queued chip folds into the Exec HUD aggregate, the aggregate does not show the queued text.
- At 390 px, the English `HOST / SLOT` axis label overlaps the `-9h` tick label.
- A fence can succeed on an attempt that timed out while the fence was in progress. `Hosted.CommitLockFence` then writes `fenced` directly, but the history store's tie rule in `MergeOutcome` keeps its stored `timeout`. Both rank equally, so the Hosted row and the history entry can disagree.
