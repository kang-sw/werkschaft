---
title: 실행 락 UI 로컬·원격 리소스 텔레메트리 백엔드 (Win32/JobObject + 무-포트 SSH stdio 스트림)
related:
  261205-research-exec-resource-governor-and-remote-sys-lock: architectural parent research for native sys_lock exec resource governor and dashboard locks UI
  261209-feat-ws-exec-locked-wave2c-sftp-hash-skip-single-file-sync-and-ux: sibling exec.locked Wave 2c improvements; no code dependency
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ff8894c14ef84a78
sage-review-completeness-reviewed: ff8894c14ef84a78
completed: 2026-12-09
---

# Exec Lock Resource Telemetry Backend (Local Win32/JobObject + Zero-Port Remote SSH stdio Stream)

## Background

The Execution Locks UI (`#locks-trigger` in the bottom-right status bar and `#lk-modal` host/slot swimlanes) currently displays lock counts and wait/run durations from `GET /api/locks` without host or per-slot resource telemetry, and remote hosts (`exec.lock_profiles`) reflect only locally initiated wakes rather than live remote host resource pressure or externally started remote locks.

We want backend telemetry supporting:
1. Local host `CPU%` and `Memory` for the bottom-right `#locks-trigger` pill while at least one local viewer tab is visible.
2. Per-host `CPU%`, `Memory`, and `Disk IO` (read/write bytes/sec) plus per-slot live `CPU%`, `Memory`, and `IO` for both the local host and configured remote profiles while `#lk-modal` is open and visible, including externally started remote locks from remote `wslock.Snapshot`.

This ticket owns the backend telemetry samplers, demand-gated HTTP contract, and remote zero-port SSH `stdio` stream. Frontend UI rendering (`dashboard-locks*.js`, `dashboard-locks.css`, `dashboard.tmpl`) is iterated separately in a live-UI preview / mockup against the locked JSON contract below and wired in a follow-up FE integration once the owner approves the layout.

## Decisions

- **Two-phase integrated backend scope (`(3017)=a`):** Deliver both Phase 1 (local OS/JobObject telemetry + demand-gated metrics endpoint) and Phase 2 (remote outbound SSH `stdio` telemetry stream + external remote lock visibility) in this ticket.
- **Backend-first parallel ticketization (`(3018)=a`, `(3020)=ok`):** Draft and promote this 2-phase backend ticket (`261209-feat-exec-lock-resource-telemetry-backend`) against the locked JSON response contract below while frontend layout/density is previewed separately via live-UI worktree (`(3019)=a`); frontend rendering (`dashboard-locks*.js/css`, `dashboard.tmpl`) is deliberately outside this ticket's edit scope.
- **Compatibility tier — `T0 transparent` (`(3021)=ok`, `release-compatibility.md`):** `GET /api/locks/metrics` is a new local-viewer-only route leaving `GET /api/locks` and `/rail/events` `"locks"` payloads unchanged; remote `ws-mcp lock-remote-telemetry` is a new subcommand on the version-keyed auto-bootstrapped remote binary (Unix `~/.cache/werkschaft/ws-mcp/<version>/ws-mcp`; Windows `%LOCALAPPDATA%\werkschaft\ws-mcp\<version>\ws-mcp.exe`, `agents-plugin-tool/cmd/ws-mcp/lock_remote_bootstrap.go#L31-L36`), degrading gracefully to per-host `unavailable` on older/unreachable remotes without breaking lock acquisition or execution.
- **Demand-gated HTTP contract (`(3022)=ok`):** Expose `GET /api/locks/metrics?scope=pill|modal` (local-viewer-only, 1s reuse cache per scope, 60s idle resource release; `scope=pill` returns local CPU/memory only, `scope=modal` adds local Disk IO, per-slot metrics, and remote host/slot metrics + external active locks).
  - *Rejected:* Continuous `/rail/events` SSE push (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js#L1-L8`) or bloating `GET /api/locks` with synchronous telemetry/SSH probes — risks idle overhead and delays lock state delivery.
- **OS & per-slot telemetry in `internal/wsostelemetry` (`(3023)=ok`):** On Windows, use in-process `GetSystemTimes` + `GlobalMemoryStatusEx` (pill + modal), lazy held `PdhAddEnglishCounterW` (`\PhysicalDisk(_Total)\Disk Read Bytes/sec` & `Disk Write Bytes/sec`, opened on the first 5s ring tick and held until daemon shutdown per `(3031)`), and `wslock`'s already-open `d.job` handles via `QueryInformationJobObject(JobObjectBasicAndIoAccountingInformation)` + `JobObjectBasicProcessIdList` + `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` + `GetProcessMemoryInfo` (with `unavailable_reason` degradation when `d.job == 0` or `job_breakaway` escapes). On Linux (local and remote), read `/proc/{stat,meminfo,diskstats}` and session/PID `/proc/<pid>/{stat,io}` in-process.
  - *Rejected:* `IOCTL_DISK_PERFORMANCE` (requires Administrator privilege), `CreateToolhelp32Snapshot` (full-system process scan), and `JobObjectMemoryUsageInformation` (Win10 SDK constant portability risk).
  - *Rationale status (`(3029)`, technical):* the Administrator-privilege and SDK-portability reasons above are not verified in-tree; the choice stands independently because PDH `_Total` aggregates every physical disk without per-device handle enumeration, and `GetProcessMemoryInfo` is already the per-process memory source this decision names. The worker records any contrary finding as a deviation rather than switching APIs.
- **Remote outbound SSH `stdio` stream lifecycle (`(3024)=ok`):** On `scope=modal`, maintain at most one outbound `ssh -T -o BatchMode=yes` child per configured profile running `ws-mcp lock-remote-telemetry --nonce <nonce> --interval 1500ms` over `wslockremote.Conn` `stdio` (1.5–2s tick: remote host CPU/Mem/Disk IO + `wslock.Snapshot` + per-slot `/proc/<pid>` metrics), returning `"connecting"` asynchronously on first open without blocking HTTP, lingering for 60s idle after the last `scope=modal` poll, and using `ServerAliveInterval` + capped exponential backoff only while modal remains active (immediate child kill on linger expiry or daemon shutdown).
  - *Rejected:* Always-on background SSH daemons (idle resource cost) and repeated 10–15s one-shot `ssh.exe` spawns (Windows V3 AV scan storm and repeated handshake stalls).
- **24-hour rotating in-memory ring buffer & remote active-job piggyback (`(3025)=a`, owner `Image #2` directive 2026-12-09):** Maintain a pre-allocated 24-hour rotating in-memory ring buffer per host (`~5s` cadence = `17,280` samples, ~415 KiB/host, zero file I/O) exposed as `hosts[id].series` in `GET /api/locks/metrics?scope=modal` (sliced to the requested window `15m|1h|6h|24h`).
  - **Local host:** Sample lightweight in-process CPU/Memory/held-PDH Disk IO every 5s into the 24h ring (upgrading to 1.5s fine ticks while `#lk-modal` is open) so the local 24h timeline graph is always populated when `#lk-modal` opens.
  - **Remote hosts:** Never keep persistent background SSH connections; record remote host samples into the 24h ring ONLY while remote slot jobs are active (piggybacking additive `T0` `ControlTelemetry` frames over existing `lock-remote-worker` `wslockremote.Conn` `stdio` at ~5s cadence, zero extra SSH connections) and while `#lk-modal` is open (`lock-remote-telemetry` stream). Disconnected spans remain explicit gaps in `series`.
  - *Rejected:* Recording local 24h graph only during lock jobs/modal open (leaves blind spots when diagnosing sudden local slowdowns).
- **Zero listening ports for remote telemetry (owner security directive, 2026-12-09):** Remote telemetry MUST use outbound SSH `stdio` pipes only (no `ssh -L`/`-R` port forwarding, no TCP/Unix listening sockets on local or remote hosts). Authentication and transport encryption stay delegated to OpenSSH key auth (`BatchMode=yes`) and `wslockremote.Conn` session nonces.
  - *Rejected:* `ssh -L`/`-R` tunnel or persistent listening socket to remote lock holder — introduces local/remote listening-port attack surface, firewall prompts, and stale socket cleanup on crash/sleep.
- **Strict zero-idle overhead (owner + `performance.md`, reconciled with `(3025)=a` by `(3031)=ok`):** The `(3025)=a` 5s local host ring sampler (host CPU/Memory/Disk IO; in-process, zero file I/O and zero subprocesses on Windows) is the one owner-approved always-on sampler (`performance.md` Rule 8). Per-slot JobObject/process sampling, the 1.5s fine tick, and remote `lock-remote-telemetry` SSH streams stay dormant while `#lk-modal` is closed and release after the 60s idle expiry. The 60s idle timer releases per-slot delta state and drops the fine tick back to the 5s cadence; it never closes the host samplers. Interactive paths MUST perform zero per-call file opens.
  - *Rejected:* Continuous per-slot or remote polling regardless of modal visibility — violates corporate-PC AV/CPU budgets (`performance.md`). Request-driven-only local sampling (withdrawn `(3028)`) — superseded by the `(3025)=a` always-populated 24h local graph.
- **Linux `/proc` sampling boundary (`(3030)=a`, owner-approved scoped `performance.md` Rule 8 exception):** Host `/proc/stat`, `/proc/meminfo`, and `/proc/diskstats` are opened once and re-read with `ReadAt(0)` (as `cpubudget.CgroupSampler` does) for the 5s ring and every host sample; no per-call open. Per-slot membership uses one `/proc` readdir pass per sample (as `cpubudget.ProcessGroupSampler` and `wslock` `linuxSessionMembers` already do), run only for `scope=modal` behind the 1s reuse cache, on the remote `lock-remote-telemetry` tick, and on the remote worker's 5s `ControlTelemetry` tick — never for `scope=pill` or the local 5s ring. `/proc` pseudo-filesystem reads are not scanned disk file touches; Windows never touches `/proc`.
  - *Rejected:* (b) walking the leader's descendants via `/proc/<pid>/task/<tid>/children` — needs `CONFIG_PROC_CHILDREN` and misses descendants reparented to init by `setsid`/daemonizing build tools, so slots under-count. (c) no local Linux per-slot metrics — drops per-slot telemetry on a local Linux daemon while the remote still scans.
- **`ControlTelemetry` capability gating (`(3032)=ok`):** The worker emits `ControlTelemetry` only when the controller advertises a telemetry capability. The controller sends no `hello` (only the worker sends `ControlHello`, `cmd/ws-mcp/lock_remote_worker.go`; the controller's first message is `start`, `fence`, or `snapshot`), so the flag rides the controller's `start` message as an additive `Features` token (`Control.Features []string` already exists and decoding ignores unknown fields, `internal/wslockremote/control.go`), and the worker gates on `HasFeature(start.Features, <telemetry token>)`. The worker's own `hello` may additionally advertise telemetry support to the controller. An older controller therefore never receives the frame, which today would fail the user's job via `unexpected remote control %q` (exit 3) in `cmd/ws-mcp/lock_remote_controller.go`.
  - *Rejected:* relying on version-keyed bootstrap pairing alone — it normally prevents a new worker meeting an old controller, but would make the `(3021)` `T0` claim depend on that pairing never breaking.
- **`external_active` item shape (`(3026)`, announced):** Each `external_active` entry is a `lockTimelineItem` (`agents-plugin-tool/internal/wsdashboard/lock_view.go`, the `GET /api/locks` `active[]` item shape) with `external: true`, `host_id` = the profile id, and `slot` = the host-local slot key, so the FE reuses its existing active-item renderer. Fields the remote snapshot cannot supply (`session_address`, `session_path`, `exec_id`, `cancelable`, `can_fence`) stay zero/omitted.
  - *Rejected:* a new telemetry-specific lock item type — duplicates `lockTimelineItem`, which already carries the `External` flag for exactly this case.
- **CPU and memory units (`(3027)`, technical):** Host `cpu_pct` is 0-100 of total host capacity (all logical CPUs). Slot `cpu_pct` uses the `internal/cpubudget` convention "one fully occupied logical core is 100 percent" (may exceed 100), so it reads in the same unit as the `cpu_budget_exceeded` breaker threshold. Slot `mem_bytes` is the sum of working-set bytes (Windows `PROCESS_MEMORY_COUNTERS.WorkingSetSize`) / resident bytes (Linux `/proc/<pid>/stat` `rss` x page size) over the slot's live processes; shared pages may be counted more than once.
  - *Rejected:* host-normalized slot CPU (diverges from the breaker unit the user already sees in `cpu_budget_exceeded`) and private bytes (no cheap Linux equivalent without per-PID `smaps_rollup` reads).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **No per-call file I/O or full-system process scans on local hot paths:** Read local per-slot metrics from `wslock`'s already-open JobObject handles (`d.job`) rather than scanning the entire process table (`CreateToolhelp32Snapshot`) or touching lock files. The only Linux exception is the `(3030)=a` `/proc` boundary.
- **Graceful degradation on elevated holders / breakaway / missing remote binary:**
  - When an unelevated daemon cannot open an elevated holder's named JobObject (`d.job == 0` / `ErrAccessDenied`), or when `job_breakaway` lets child helpers escape JobObject accounting, degrade that slot's metrics cleanly (`unavailable_reason`) without failing the response.
  - When a remote profile is unreachable, offline, or fails bootstrap/handshake, return per-host `status` / `error` without blocking local telemetry or failing `GET /api/locks/metrics`.
- **Host-neutral shipped code:** Never hardcode machine-local profile names (e.g., `w5090`) or local paths in shipped Go code or tests.
- **Verification environment:** Routine `go test` and `-race` verification run on the remote Linux build host (`w5090` via `ws/exec.locked`), plus Windows cross-compilation (`GOOS=windows go vet ./...` / `go test -c`) and targeted Windows build checks where applicable.
- **Out of scope:** Frontend UI changes in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks*` and `dashboard.tmpl` (handled after live-UI mockup approval against the contract below).

## Prior Art

- Demand-gated HTTP telemetry with reuse cache & idle eviction: `agents-plugin-tool/internal/wsdashboard/holders_metrics.go` (`GET /holders/metrics`, `holderTraceReuse = 1s`, `holderTraceIdle = 30s`).
- Locks HTTP routes, view projection, and stream: `agents-plugin-tool/internal/wsdashboard/lock_routes.go`, `lock_view.go`, `lock_stream.go`.
- Cached `wslock` lanes & held Windows JobObject handles: `agents-plugin-tool/internal/wslockview/projector.go`, `agents-plugin-tool/internal/wslock/lock.go`, `agents-plugin-tool/internal/wslock/domain_windows.go` (`d.job`; existing borrowed `JobObjectHandle()` accessor in `agents-plugin-tool/internal/wslock/domain_accounting_windows.go#L7-L14` requires readers to join before Close), `domain_linux.go` (`linuxSessionMembers`).
- Existing JobObject/PGID CPU sampler: `agents-plugin-tool/internal/cpubudget/sampler_windows.go`, `sampler_linux.go`.
- Remote `ws-mcp` bootstrap & `stdio` multiplexer: `agents-plugin-tool/cmd/ws-mcp/lock_remote_bootstrap.go`, `lock_remote_worker.go`, `lock_remote_controller.go`, `lock_remote_inspect.go`, `agents-plugin-tool/internal/wslockremote/mux.go`, `control.go`, `profile.go`.

## Locked JSON Contract (FE/BE Handoff — Confirmed `(3022)=ok`)

`GET /api/locks/metrics?scope=pill|modal` (local viewer only; `403` for non-local viewers; `scope` defaults to `pill`):

```json
{
  "collected_at": "2026-12-09T02:10:00Z",
  "scope": "modal",
  "local": {
    "status": "ok",
    "cpu_pct": 42.5,
    "mem_used_bytes": 18253611008,
    "mem_total_bytes": 34359738368,
    "mem_pct": 53.1,
    "disk_read_bps": 12451840,
    "disk_write_bps": 4194304,
    "disk_unavailable_reason": ""
  },
  "hosts": {
    "local": {
      "status": "ok",
      "sampled_at": "2026-12-09T02:10:00Z",
      "cpu_pct": 42.5,
      "mem_used_bytes": 18253611008,
      "mem_total_bytes": 34359738368,
      "mem_pct": 53.1,
      "disk_read_bps": 12451840,
      "disk_write_bps": 4194304,
      "slots": {
        "default#0": {
          "attempt_id": "uuid-...",
          "cpu_pct": 28.4,
          "mem_bytes": 2147483648,
          "io_read_bps": 8388608,
          "io_write_bps": 2097152,
          "procs": 6,
          "breakaway": false,
          "unavailable_reason": ""
        }
      }
    },
    "profile-name": {
      "status": "ok",
      "sampled_at": "2026-12-09T02:09:59Z",
      "cpu_pct": 67.2,
      "mem_used_bytes": 41231686041,
      "mem_total_bytes": 137438953472,
      "mem_pct": 30.0,
      "disk_read_bps": 52428800,
      "disk_write_bps": 16777216,
      "error": "",
      "slots": {
        "parallel#0": {
          "attempt_id": "uuid-...",
          "cpu_pct": 54.0,
          "mem_bytes": 6442450944,
          "io_read_bps": 41943040,
          "io_write_bps": 10485760,
          "procs": 14,
          "external": false,
          "unavailable_reason": ""
        }
      },
      "external_active": [],
      "series": [
        {
          "ts": 1765246200000,
          "cpu_pct": 67.2,
          "mem_pct": 30.0,
          "disk_read_bps": 52428800,
          "disk_write_bps": 16777216
        }
      ]
    }
  }
}
```

Notes on contract fields:
- For `scope=pill`, `local` populates `status`, `cpu_pct`, `mem_used_bytes`, `mem_total_bytes`, `mem_pct` only (`disk_*` omitted/zero, `hosts` omitted) so JobObject per-slot queries and remote SSH streams are never touched.
- Optional query param `window` (`15m|1h|6h|24h`, default `1h`) on `scope=modal` slices each host's 24h rotating ring buffer (`hosts[id].series`, ascending `ts` in epoch ms, capped/downsampled for large windows; gaps between disconnected remote runs remain absent so the client breaks the curve).
- `hosts[id].status` is one of `"ok" | "connecting" | "unavailable" | "error"`.
- `slots[slotKey]` keys match `lockHostView.Slots[].Key` (`lane` or `lane#N`) from `GET /api/locks`.
- `external_active` (optional, Phase 2) carries additive remote active lock items discovered via remote `wslock.Snapshot` that are absent from local in-memory wakes; each item is a `GET /api/locks` `active[]` item (`lockTimelineItem`) with `external: true` (`(3026)`).
- Host `cpu_pct` is 0-100 of total host capacity; slot `cpu_pct` is per logical core (100 = one full core, may exceed 100); slot `mem_bytes` is summed working set / RSS (`(3027)`).

## Prior Decisions

- 0514e3cfe (2026-12-09, commit): "Use the existing fetching/finish handshake to keep hold leases until local process-tree termination and wait; cover timeout and cancellation deterministically." — bearing: constrains
- 509982d86 (2026-12-09, commit): "CPU trips use existing wslock OutcomeFenced (fenced), which ValidOutcome already accepts, and additive cpu_budget_exceeded telemetry." — bearing: constrains
- 261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune (2026-12-09, Result): "a trip records outcome fenced with circuit_breaker: cpu_budget_exceeded; the accounting-failure reason is an additive telemetry string (no schema enum)." — bearing: constrains
- fc8b2c824 (2026-12-08, commit): "Preserve version-1 filenames and lenient records for T0 coexistence; unchanged generations retain peer handles and perform zero record opens." — bearing: constrains
- 248d744b2 (2026-12-07, commit): "R1-R7/G1-G3 protocol behavior remains identical to the verified prototype. API integration and file-size/test-hygiene fixes follow separately." — bearing: constrains
- 8c8cfd589 (2026-11-28, commit): "Phase 1 and the Phase 2 backend land together because holders.go mixes both; the Phase 2 UI (tree, sparklines, trace loop) follows in a later commit." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsostelemetry, internal/wslock, internal/wslockview, internal/wsdashboard, cmd/ws-mcp (lock_remote_worker.go, lock_remote_controller.go, new lock-remote-telemetry), internal/wslockremote (control.go) |
| scope.surface | public-interface | New GET /api/locks/metrics JSON contract and lock-remote-telemetry CLI subcommand |
| scope.new_public_symbol | yes | Phase 1 exposes a read-only wslock/wslockview telemetry accessor; name unspecified |
| scope.new_type_contract | yes | Locked JSON response and additive remote telemetry frames |
| scope.test_surface | new-files | New wsostelemetry package needs delta/cache tests; existing lock_routes_test.go, holders_metrics_test.go and remote transport tests also apply |
| complexity.reuse_points | confirmed | Read holders_metrics.go cache, wslock held domains, cpubudget samplers, wslockremote.Conn, profile SSHArgs and bootstrapLockRemote in HEAD via git show (source omitted from checkout) |
| complexity.side_effect_risk | high | Adds an always-on 5s local sampler goroutine and 24h rings ((3025)=a), held PDH/process handles, timers and SSH children requiring cancellation and idle cleanup |
| risk.correctness | high | Counter deltas, process identity races and multi-slot accounting require consistent snapshots |
| risk.fit | high | Linux /proc reads need the (3030)=a scoped exception; demand lifetime, always-on ring sampler and bootstrap ownership cross packages |
| risk.test | high | Windows native accounting, SSH failure recovery and timer cleanup need platform and integration coverage |
| risk.security_or_contract | high | Local-viewer access, process access rights, nonce framing and mixed-version degradation affect the new contract |

## Phases

### Phase 1: Local Host & Per-Slot Telemetry + Demand-Gated `GET /api/locks/metrics`

Implement `internal/wsostelemetry` and wire `GET /api/locks/metrics?scope=pill|modal` in `wsdashboard` for local host and local per-slot telemetry.

- **Package `internal/wsostelemetry`:**
  - Host CPU & Memory sampler (fast path for `scope=pill` and `scope=modal`):
    - Windows: `GetSystemTimes` delta for `cpu_pct` + `GlobalMemoryStatusEx` for `mem_used_bytes`/`mem_total_bytes`/`mem_pct` (zero file I/O, zero subprocesses).
    - Linux: `/proc/stat` delta + `/proc/meminfo`, both held open and re-read with `ReadAt(0)` (`(3030)=a`).
    - Darwin / unsupported OS: safe degraded fallback (`status: "unavailable"` or non-blocking lightweight fallback without spawning heavy tools).
  - Host Disk IO sampler (feeds the 5s ring and `scope=modal`; never touched by `scope=pill`):
    - Windows: `PdhOpenQueryW` + `PdhAddEnglishCounterW` for `\PhysicalDisk(_Total)\Disk Read Bytes/sec` and `\PhysicalDisk(_Total)\Disk Write Bytes/sec`, opened lazily on the first 5s ring tick and held until daemon shutdown (`(3031)=ok`); an open failure sets `disk_unavailable_reason` without failing CPU/Mem and is retried at most once per 60s.
    - Linux: `/proc/diskstats` (held open, `ReadAt(0)`) sector read/write delta (filtering physical/partition double-counting).
  - Per-slot sampler wired through `wslock` / `wslockview`:
    - Expose a read-only telemetry accessor on `wslock` / `wslockview` that queries already-open `d.job` handles on Windows (`QueryInformationJobObject(..., JobObjectBasicAndIoAccountingInformation)` for CPU/IO deltas & active process count + `JobObjectBasicProcessIdList` + `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` + `GetProcessMemoryInfo` for live working set / private bytes) and session/PID `/proc/<pid>/{stat,io}` on Linux, with membership from one `/proc` readdir pass per `scope=modal` sample (`(3030)=a`).
    - Per-slot handles are the peer domains held in `wslock.Lock.peers` (opened by `openDomain` with `JOB_OBJECT_QUERY`), which the projector's `refresh` may close when a record vanishes. Sample under the projector's (or the peer's) lock and follow the `JobObjectHandle()` borrow-before-Close rule (`internal/wslock/domain_accounting_windows.go`), so a modal sample never queries a closed or reused handle.
    - Never acquire extra lock files or run `CreateToolhelp32Snapshot`; gracefully populate `unavailable_reason` (`"access_denied"`, `"job_breakaway"`, `"no_handle"`) when `d.job == 0` or breakaway is active.
  - **24-hour rotating in-memory ring buffer (`(3025)=a`):** Pre-allocated fixed-size ring per host (~17,280 slots at 5s cadence, ~415 KiB/host, zero file I/O). A single lightweight local background goroutine appends local host CPU/Memory/held-PDH Disk IO every 5s (no subprocesses, no per-tick file touches) and feeds `hosts["local"].series` sliced by `?window=15m|1h|6h|24h`. The ring is keyed by 5s time buckets: 1.5s fine ticks (local while `#lk-modal` is open, and the remote modal stream) update only the live response values and fold into the current bucket (latest sample per bucket), never adding entries, so `window=24h` keeps 24h of coverage after long modal sessions.
- **Dashboard endpoint (`wsdashboard`):**
  - Register `GET /api/locks/metrics` (local viewer only, `scope=pill|modal`, optional `window=15m|1h|6h|24h`).
  - Implement 1s reuse cache per scope (`pill` vs `modal`) and 60s idle timer releasing per-slot delta state and dropping the 1.5s fine tick back to 5s when modal polls stop (`(3031)=ok`); the host samplers stay open.
  - Ensure `GET /api/locks` and `/rail/events` remain completely unaffected and zero-latency when `/api/locks/metrics` is not called.
- **Verification:**
  - Unit tests for delta math (CPU%, IO bytes/sec, counter wrap/first-sample handling, reuse cache, 60s idle release, elevated/missing handle degradation).
  - Ring buffer tests: wraparound at capacity, 24h coverage preserved after an extended 1.5s fine-tick period (fine ticks fold into 5s buckets), `window` slicing for `15m|1h|6h|24h` including downsampling of large windows, gaps preserved as absent samples, 5s -> 1.5s fine-tick switch on modal polls and fallback after idle, and sampler goroutine shutdown on daemon close (zero leaked goroutines).
  - Linux `go test -race` on `w5090` for `internal/wsostelemetry`, `internal/wslock`, `internal/wslockview`, `internal/wsdashboard`.
  - Windows cross-compile check (`GOOS=windows go vet ./internal/wsostelemetry/... ./internal/wslock/... ./internal/wslockview/... ./internal/wsdashboard/...` and `GOOS=windows go test -c`).

### Result (1728f967b) - 2026-12-09

- **Landed:**
  - `067458e0c`: type spine (`wsostelemetry` sample/ring types, `wsdashboard` lock-metrics response types, `wslockremote` `ControlTelemetry`, `FeatureTelemetry`, `TelemetryFrame`).
  - `b045c324f`: `internal/wsostelemetry`.
    - Linux host samplers read held `/proc/{stat,meminfo,diskstats}` with `ReadAt(0)`.
    - Windows samplers use `GetSystemTimes`, `GlobalMemoryStatusEx`, and lazily opened held PDH `_Total` disk counters, retried at most once per 60s.
    - Other operating systems report `unavailable`.
    - Delta and counter-wrap math, plus a pre-allocated 24h ring of 5s buckets that folds 1.5s fine ticks into the current bucket, with window slicing, downsampling, and gaps.
  - `e96e827f6`: read-only `wslock` `ReadUsage` over held peer domains, with `wslockview` `Projector.Usage` sampling under the projector lock.
    - Windows: JobObject basic and IO accounting, process-ID list, `GetProcessMemoryInfo`.
    - Linux: one `/proc` readdir per sample plus `/proc/<pid>/{stat,io}`.
    - Degradation: `unavailable_reason` (`no_handle`, `access_denied`) and the breakaway flag.
  - `2220a8190`: `GET /api/locks/metrics?scope=pill|modal&window=`, covering:
    - a per-scope 1s reuse cache;
    - the always-on 5s local ring sampler;
    - a 1.5s fine tick while modal polls continue;
    - 60s idle release of slot delta state;
    - a join on daemon close;
    - curl-exemption classification.
  - `1728f967b` (lite-review fixes):
    - The modal path reads `Projector.CachedState`, with zero file I/O and no refresh.
    - `accessGuard` returns `403` to non-local `/api/locks/metrics` callers before auth, and the public handler does the same.
- **Decisions:**
  - Only `/api/locks/metrics` returns the locked-contract `403`; existing `localViewer` routes keep `404`.
  - A slot affected by breakaway keeps its counters and reports `breakaway: true`.
  - `GET /api/locks` and `/rail/events` payloads are unchanged (`TestLockMetricsLeavesLocksResponseUnchanged`).
- **Verification (w5090):**
  - `exec_satirical-vanilla-krypton` at `1728f967b`, all pass:
    - gofmt clean, `go build ./...`, `go vet ./...`, and `GOOS=windows GOARCH=amd64 go vet ./...`;
    - `GOOS=windows go test -c` for `wsostelemetry`, `wslock`, `wslockview`, `wsdashboard`, `wslockremote`, and `cmd/ws-mcp`;
    - `go test -race` for `wsostelemetry`, `wslock`, `wslockview`, and `wslockremote`;
    - `TestTestwaitRatchet`.
  - `internal/wsdashboard` `-race -v -skip Browser` (`GOMAXPROCS=4`, `exec_stargazer-laziness-thinness`): 4604 PASS before the 25-minute package timeout.
  - The 813 non-browser tests after the timeout point ran separately (`exec_nautical-italicize-vacate`): 1540 PASS, counting subtests.
  - Every new `TestLockMetrics*`, `TestLockTelemetry*`, and `TestSendLockTelemetry` test passed with 0 SKIP.
  - Eight tests also fail on the base snapshot `e1af991e1`, so they predate this branch or come from the environment: `TestBgExecOutputStreamAvoidsPerSampleAuthIO`, `TestCSSClassesDoNotCollideAcrossModules`, `TestCompanionAuthoringSchemaMatchesManual`, `TestDevLiveSourceCLIStatusAuthentication`, `TestSuccessorLockWaitAndDefaultStartWaitBudgets`, `TestFrontendSettingsNav`, `TestTrackerRegistrationFrontend`, `TestCommandModalFileOpBudget`.
  - Browser tests `TestLocksTimelineBrowser`, `TestFrontendLocksNodeSuite`, `TestAuditViewPhase2Browser`, `TestAuditViewBrowser`, and `TestAppearanceUIBrowser`: 5/5 PASS after `node frontend/build.mjs --install` in the same job.
- **Not verified natively:** Windows native accounting (JobObject, PDH, `GetSystemTimes`) has only been compiled and vetted, not run on Windows.
- **Review:** lite review (`code-review-lite` + `code-review-performance:medium`) found 5 Important and 0 Critical findings, all fixed in `1728f967b`.

### Phase 2: Zero-Port Remote Outbound SSH `stdio` Telemetry Stream (`ws-mcp lock-remote-telemetry`)

Add the modal-scoped remote telemetry stream over outbound SSH `stdio` reusing `wslockremote.Conn` and auto-bootstrapped `ws-mcp`.

- **Remote subcommand (`cmd/ws-mcp`):**
  - Add `ws-mcp lock-remote-telemetry --nonce <nonce> --interval <dur>` communicating strictly over `stdin`/`stdout` via `wslockremote.Conn` (zero listening ports).
  - On each tick (default 1.5s–2s), sample in-process remote Linux host CPU/Mem/Disk IO (`internal/wsostelemetry`), active `wslock.Snapshot` across configured remote lanes, and per-slot `/proc/<pid>/{stat,io}`, emitting additive `T0` telemetry frames over `Conn`.
  - Exit cleanly on stdin EOF, cancel control frame, or keepalive watchdog expiry (preventing orphan remote processes).
  - On a Windows remote (the bootstrap also supports `%LOCALAPPDATA%\werkschaft\ws-mcp\<version>\ws-mcp.exe`), host metrics reuse the Windows `wsostelemetry` samplers, and per-slot metrics report `unavailable_reason: "unsupported_remote_os"` (this ticket does not open remote named JobObjects). Neither `lock-remote-telemetry` nor the worker piggyback fails or exits nonzero there.
- **Active remote worker piggyback (`(3025)=a`, additive `T0`):**
  - Extend `lock-remote-worker` (`cmd/ws-mcp/lock_remote_worker.go`) and `wslockremote` (`control.go`) with an additive `T0` `ControlTelemetry` control frame emitted every ~5s over the worker's already-open `ChanControl` `stdio` pipe while a remote job is running (carrying remote host CPU/Mem/Disk IO + active slot metrics, zero extra SSH connections), emitted only when the controller's `start` carries the telemetry `Features` token (`(3032)=ok`).
  - The worker stops its telemetry ticker before sending `ControlExit`. The controller accepts and drops-or-forwards `ControlTelemetry` in every phase after `start`, including after exit during the fetching/finish hold-lease handshake (0514e3cfe), so a late frame never hits `unexpected remote control`.
  - `lock-remote-controller` forwards received `ControlTelemetry` snapshots to the daemon over a separate machine-bearer ingestion route (e.g. `POST /locks/telemetry`), not `/locks/wake`. `Projector.Wake` replaces `p.wakes[domain]` wholesale, `remoteState` derives attempt state from the wake `Event`, and every wake runs `refresh()` and may record history, so a wake-shaped sample would overwrite live remote lock state and add daemon file I/O every 5s. The new route writes only into that profile's 24h ring (no `Projector.Wake`, no `refresh`, no lock history). An older daemon answers 404, which the controller ignores as `SendLockWake` already does (`T0`). The ring records curves strictly during remote job spans, leaving disconnected spans as clean gaps.
- **Daemon remote telemetry manager (`wsdashboard` + `wslockremote`):**
  - On `GET /api/locks/metrics?scope=modal`, ensure at most **one** outbound `ssh -T -o BatchMode=yes` telemetry stream per configured remote profile in `exec.lock_profiles` (reusing existing `lock_remote_bootstrap.go` binary bootstrap on cache miss).
  - Return `"status": "connecting"` immediately on first open while the SSH stream handshakes asynchronously — never block `GET /api/locks/metrics` waiting on SSH connect.
  - Feed latest cached remote host/slot telemetry and `external_active` snapshot items into `GET /api/locks/metrics?scope=modal` responses.
  - Maintain a 60s idle linger timer after the last `scope=modal` request; when expired (or on daemon shutdown), close the stream and kill the `ssh` child process immediately.
  - While modal remains active, rely on `ServerAliveInterval` + `Conn` keepalive watchdog and reconnect with capped exponential backoff (`2s -> 5s -> 15s -> 30s`) on drop.
- **Verification:**
  - Fake-stream / loopback-pipe integration tests for `lock-remote-telemetry` framing, `connecting` -> `ok` transition, external lock discovery, linger shutdown, backoff reconnect, and daemon-close cleanup (zero leaked goroutines or processes).
  - Compatibility test confirming old/missing remote subcommand degrades per-host status cleanly (`T0`) without breaking local metrics or `exec.locked`.
  - `ControlTelemetry` tests: the worker emits frames only while a remote job runs, a controller whose `start` lacks the telemetry `Features` token never receives one and its job completes normally (`(3032)=ok`), a frame interleaved with `ControlExit` and the fetching/finish handshake is accepted without failing the job, the telemetry ingestion route lands samples in that profile's ring with gaps between job spans while leaving `GET /api/locks` output and the projector's wake state unchanged, an older daemon's 404 is ignored, and a Windows remote reports host metrics with per-slot `unsupported_remote_os`.
  - `go test -race` on `w5090` across `cmd/ws-mcp`, `internal/wslockremote`, `internal/wsostelemetry`, `internal/wsdashboard` + `GOOS=windows go vet ./...`.

### Result (1728f967b) - 2026-12-09

- **Landed:**
  - `9d4468c5f`: machine-bearer `POST /locks/telemetry` ingestion.
    - Writes only into the profile's ring and slot cache, with no `Projector.Wake`, `refresh`, or lock history.
    - Accepts only profiles listed in `exec.lock_profiles` and stamps samples with the daemon's receive time.
    - The `wsdashboard.SendLockTelemetry` client maps an older daemon's `404` to `ErrLockTelemetryUnsupported`, so the controller ignores it.
  - `d79bda0cd`: worker and controller piggyback.
    - The worker emits `ControlTelemetry` about every 5s, only when `start.Features` carries `FeatureTelemetry`, a token is present, and the job is in run mode. It stops the ticker before `ControlExit`.
    - The controller adds the token only to run-mode `start` and accepts `ControlTelemetry` in every phase after `start`.
    - Frames reach the daemon through a forwarder with one request in flight and one pending frame, so control handling never waits on HTTP.
  - `a350244f3`: `ws-mcp lock-remote-telemetry --nonce --interval` over `wslockremote.Conn` stdio, with no listening ports.
    - Each tick emits host, `wslock.Snapshot`, and per-slot frames.
    - The command exits on stdin EOF, cancel, or watchdog expiry.
    - A Windows remote reports `unsupported_remote_os` per slot.
    - `wslockremote` gains a shared unsupported-subcommand sentinel.
  - `26cb760d6`: daemon per-profile stream manager.
    - At most one `ssh -T -o BatchMode=yes` child per profile; `connecting` is returned asynchronously, then moves to `ok`.
    - 60s linger and `2s->5s->15s->30s` backoff; removing a profile or closing the daemon cancels and joins the stream.
    - `external_active` items are `lockTimelineItem` values with `external: true`, deduplicated against local wakes by host and `Domain == snapshot Attempt.ID`.
  - `1728f967b` (lite-review fixes):
    - The worker samples only its own attempt, using the new `ReadUsageOf` scoped to the start lane and `Domain == Attempt.ID`.
    - A frame carrying `Lanes` replaces the host's full state. A worker frame upserts its slots with 15s per-slot freshness, and lane snapshots keep their own freshness.
    - An unavailable remote host keeps its status and adds no ring point, leaving a gap.
- **Decisions:**
  - **Bootstrap reuse through adapter wiring:** `cmd/ws-mcp` supplies an optional `LockTelemetryStreamer` capability to `wsdashboard`, instead of extracting `lock_remote_bootstrap.go` from `package main`. This avoids an import cycle and a code move.
  - **Additive `wslockremote` changes only:** new `telemetry.go` and `telemetry_errors.go` files plus one appended `Control.Telemetry` field. The worker `hello` `Features` line is untouched to avoid conflicts with the parallel Wave 2c ticket.
  - **Run mode only:** hold mode never carries the telemetry token.
- **Verification (w5090):**
  - `cmd/ws-mcp` `-race -v -run 'Lock|Telemetry'`: 253 PASS / 0 FAIL / 3 SKIP.
    - The skips are existing rsync/sftp environment skips: `TestLockRemoteControllerSyncRunFetch/rsync`, `TestLockRemoteRsyncDirectRootFiltersAndQuotedSSH`, `TestLockRemoteSftpAutoAndExplicit/auto-stall`.
    - Every new telemetry test passed with 0 SKIP.
  - A full `cmd/ws-mcp -race` run exceeds the 15-minute package timeout on both base `e1af991e1` and the branch under shared host load.
    - Failures shared with base, so predating this branch: `TestAgentWorkerPlaybookRenderMatchesConnection/hosted`, `TestHostedLauncherSurvivesReplacementAndRestartsRecordedBuild`, `TestSmokeCommandRunsExecutableChecksInOneProcess`, and the `TestMiniWiringReleasesStartupSnapshot` nil panic at `dashboard_mini.go:53`.
    - Four tests failed only on the branch under that load and pass when run alone (14 PASS / 0 FAIL / 0 SKIP): `TestLockRemoteControllerOversizedAndSendError/real-pipe-epipe-writer-error`, `TestLockRemoteHoldControllerLeaseEnds/timeout`, `TestProductionCoreMCPExec`, `TestProductionCoreWarmPathFileOperations`.
  - `internal/wslockremote` and `internal/wsostelemetry` `-race`, Linux and Windows `go vet ./...`, and Windows `go test -c` pass (the same gate as Phase 1).
  - The `internal/wsdashboard` results are recorded under Phase 1.
