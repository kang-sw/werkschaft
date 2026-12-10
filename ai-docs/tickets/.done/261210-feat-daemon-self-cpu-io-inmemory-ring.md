---
title: 데몬 자체 CPU%·OS 파일 I/O 카운트 무디스크 인메모리 링 및 auth-less 루프백 진단 HTTP 엔드포인트
related:
  261111-bug-ws-dashboard-daemon-idle-cpu-windows: direct motivation — daemon idle CPU spikes on Windows under AhnLab V3
  261117-research-ws-daemon-file-touch-map: background analysis of daemon file-syscall amplification under V3
  261209-feat-exec-lock-resource-telemetry-backend: prior art for wsostelemetry 5s/24h fixed ring, ParseWindow downsampling, and daemon sampler lifecycle
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 302ac9a76bd58adb
sage-review-completeness-reviewed: 302ac9a76bd58adb
completed: 2026-12-10
---

# Daemon Self CPU% and OS File I/O In-Memory Ring with Auth-Less Loopback Diagnostic Endpoint

## Background

During live performance investigations of sudden daemon CPU/I/O spikes ("cliff" events where the dashboard daemon runs quietly and then jumps to 8–10% self CPU and 3,500–6,500 I/O ops/s, driving AhnLab V3 `ASDSvc` above 13% CPU), diagnosing the onset timestamp and offending subsystem currently requires running external OS tracing scripts after the fact.

The codebase already has host-wide telemetry (`internal/wsostelemetry` behind `/api/locks/metrics`), per-PID CPU/RSS helpers and JobObject usage accounting (`agents-plugin-tool/internal/wsproctree/snapshot_windows.go#L62-L79`, `agents-plugin-tool/internal/wslock/usage_windows.go#L42-L133`), an in-memory file-I/O call-site counter (`wsstate.FileIOCounters`), and an opt-in pprof streams dump (`/debug/pprof/streams`), but **no continuous self-process CPU%/OS process I/O rolling history** exists in the daemon telemetry package; its existing zero-disk-I/O ring stores host metrics (`agents-plugin-tool/internal/wsostelemetry/types.go#L23-L37`, `agents-plugin-tool/internal/wsostelemetry/ring.go#L17-L43`). This ticket adds a lightweight, always-on, zero-disk-I/O in-memory ring buffer sampling the daemon's own process CPU%, OS file/process I/O counters, memory/Go runtime stats, and internal subsystem counters, exposed solely through an auth-less loopback HTTP endpoint for agent and diagnostic tooling inspection.

## Decisions

- **(3366)=b (owner confirmed 2026-12-10):** Implement the backend zero-disk-I/O in-memory ring and lightweight diagnostic HTTP endpoint only. Exclude dashboard UI charts, HUD badges, modals, and frontend visualization (intended for agent/diagnostic inspection, not human UI viewing).
  - *Rejected:* Adding dashboard UI charts/HUD widgets or mockups (`(3366)=a`); deferring behind other work (`(3366)=c`).
- **Auth-less loopback HTTP endpoint only, zero new MCP tools (owner directive 2026-12-10):** Do **not** register any new MCP tool (keep `tools/list` and `tool-catalog` footprint unchanged). Expose the ring exclusively over a loopback-only auth-less GET/HEAD HTTP route on the dashboard daemon, following `/health`'s `accessExempt` + `localViewer` precedent and registering the path in `daemonCurlAccessExemptPolicy` so agents can query it via existing `daemon.curl` or direct loopback HTTP `curl`.
  - *Rejected:* Adding a new MCP tool (`ws/runtime.*` or `ws/daemon.*`).
- **Compatibility Tier — T0 (transparent, `ai-docs/manuals/release-compatibility.md`):** Purely additive loopback HTTP route and in-memory daemon sampler. Zero changes to MCP tool schemas, `/mcp` hello, on-disk stores, tracker events, or config manifests. Old binaries/clients ignore the new route; no migration or minor bump is required.
- **(3368) Method handling (announced):** The exemption stays `read && loopbackExemptCaller(r)`, the `/health` precedent and the GET/HEAD-only constraint below. A non-GET/HEAD request is not exempt: an unauthenticated one is refused by `accessGuard` before the route (login refusal, 401); a cookie-authenticated loopback one reaches the handler, which answers `405` with `Allow: GET, HEAD`.
  - *Rejected:* an any-method loopback exemption with the route answering 405 itself (the `ProxyHTTPPath` shape) - it widens the auth-less surface beyond reads for no diagnostic gain.
- **(3369) Local-only enforcement (announced):** Mirror `LockMetricsPath` (`accessGuard` in `access.go`, `handleLockMetrics` in `lock_metrics.go`): `accessGuard` answers `403 forbidden` with `Cache-Control: no-store` for a non-`localViewer` request to `/api/self/metrics` before any LAN authentication, so a valid LAN token or cookie never reaches the handler; the handler re-checks `localViewer` (403) and rejects a cross-site fetch or foreign `Origin` the same way `handleLockMetrics` does.
- **(3370) `cpu_pct` unit (announced):** Single-core percent (100 = one fully busy core; may exceed 100), with `num_cpu` at the top level. This is the project's existing per-process convention: lock-metrics slot `CPUPct` (`lock_metrics_slots_test.go` asserts 150) and `cpubudget.CPUPercent` (175 in tests).
  - *Rejected:* host-normalized percent (0-100 over all cores).
- **(3371) Linux byte counters (technical):** `rchar`/`wchar` over `read_bytes`/`write_bytes` - they count every read/write syscall transfer including page-cache hits, matching Windows `IO_COUNTERS` transfer semantics and pairing with the `syscr`/`syscw` op counts; storage-layer bytes miss cached reads that still cost kernel and antivirus work. Linux has no "other" I/O counter: `io_other_*` stay 0 with `capabilities.os_io_other: false`.
  - *Rejected:* `read_bytes`/`write_bytes`.
- **(3372) macOS collector (technical):** `proc_pid_rusage(getpid(), RUSAGE_INFO_V2, ...)` bound without cgo through the `go:cgo_import_dynamic` + assembly-trampoline pattern already used by `wsostelemetry/host_darwin.go` and `host_darwin.s`. `ri_user_time`/`ri_system_time` are Mach absolute-time units: convert with `mach_timebase_info`, read once at collector start. Capabilities: `os_cpu`, `rss` (`ri_resident_size`), and `os_io_bytes` (`ri_diskio_bytesread`/`ri_diskio_byteswritten`) true; `os_io_ops` and `os_io_other` false. Uncertainty: no native darwin runner exercises it in this phase; the gate is a `GOOS=darwin` vet plus the build-tagged smoke test wherever darwin runs.
  - *Rejected:* `syscall.Getrusage` (fallback or primary) - it reports only peak `maxrss` and block-op counts, not current RSS or bytes.
- **(3373) I/O byte semantics flag (technical, knock-on of (3371)/(3372)):** `capabilities.io_bytes_kind` is `"transfer"` (Windows, Linux), `"storage"` (darwin), or `""` (unavailable), so agents never compare unlike byte rates across platforms.
- **(3374) Response bounds (technical):** `max_points` defaults to 240 and clamps to `[10, 720]` (720 = `wsostelemetry.SeriesMaxPoints`, the `/api/locks/metrics` cap), keeping the worst-case body well under `daemon.curl`'s 512 KiB `daemonCurlMaxRespBytes`; a non-integer value answers `400 bad_max_points`. `top_file_io_sites` is the top 20 sites by count, ties by site name.
  - *Rejected:* an unbounded or uncapped client-chosen point count - it would truncate through `daemon.curl`.
- **(3375) Audit counters (technical):** `Counters()` reads only atomics: the writer-owned `retentionPasses` becomes an `atomic.Uint64`; the cumulative atomic `dropped` (it already includes queue-full drops) is exposed as `audit_dropped`; `audit_queue_drops` is removed from `totals` because `queueDrops` is a pending-log counter the writer resets (`store_writer.go` `queueDrops.Swap(0)`).
  - *Rejected:* adding a second cumulative queue-drop counter - `dropped` already accumulates it.
- **(3376) `ring_reloads` definition (technical):** Counts each successful `r.recover()` completion in `Store.info` (`store_writer.go`), for pre-existing and newly created session rings alike (both list and read the ring directory); a failed recovery is not counted (it already surfaces as an error and log line). Cold-view replays (`coldRead`/`replayCold`) are excluded - their disk reads already appear per site in `wsstate.FileIOCounters`.
- **(3377) HEAD semantics (technical):** HEAD returns the same status and headers as GET with an empty body (`net/http` discards HEAD bodies); the JSON-schema assertion applies to GET only.
- **(3378) Go runtime stats source (technical):** `runtime/metrics.Read` with a preallocated `[]metrics.Sample` (`/memory/classes/heap/objects:bytes` for `heap_alloc_bytes`, `/sched/goroutines:goroutines`) over `runtime.ReadMemStats` - it needs no stop-the-world, which settles the unmeasured STW-cost question instead of bounding it.
  - *Rejected:* `runtime.ReadMemStats`.
- **(3379) Linux CPU time source (technical):** `syscall.Getrusage(RUSAGE_SELF)` (`Utime` + `Stime`, microsecond resolution, no file open) over converting `/proc/self/stat` `utime`/`stime` USER_HZ ticks - cgo-free Go has no `sysconf(_SC_CLK_TCK)`, so the tick conversion would rest on an assumed 100 Hz. `/proc/self/stat` stays open for RSS only.
  - *Rejected:* `/proc/self/stat` ticks with an assumed `CLK_TCK = 100`.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

- **Implementation manuals (read before editing):**
  - `ai-docs/manuals/performance.md` — strict zero disk I/O per sample and per HTTP query; fixed preallocated in-memory ring; Linux must keep `/proc/self/stat` and `/proc/self/io` file descriptors open for the sampler lifetime and re-read via `ReadAt(0)` (never open/close per tick, matching `internal/wsostelemetry/host_linux.go:11-37`); Windows must use direct `GetCurrentProcess()` kernel calls (`GetProcessTimes`, `GetProcessIoCounters`, `K32GetProcessMemoryInfo`); macOS must avoid cgo (`proc_pid_rusage` / `getrusage` / `task_info`).
  - `ai-docs/manuals/testing.md` — event-driven and fake-clock / injected-collector tests (no real-time sleeps); assert zero `wsstate.FileIOCounters` growth across steady-state sampler ticks and HTTP GET queries.
  - `ai-docs/manuals/release-compatibility.md` — T0 additive contract; zero new MCP tools.
  - `ai-docs/manuals/shipped-surface-boundary.md` — no repository-specific assumptions in shipped code or responses.
- **Security & loopback boundary (`internal/wsdashboard/access.go:19-26, 222-273`, `localhost_auth.go:95-133`, `daemon_http.go:164-168`):**
  - Auth-less exemption must be strictly `GET`/`HEAD` and gated by `loopbackExemptCaller(r)` (`localViewer`: loopback peer IP **and** loopback `Host` header) and independently enforce the same local-only boundary at the route or guard: an exemption returning false falls through to LAN authentication, whose valid token/cookie can otherwise reach the handler (`agents-plugin-tool/internal/wsdashboard/access.go#L222-L273`, `agents-plugin-tool/internal/wsdashboard/access.go#L314-L316`).
  - Responses must set `Cache-Control: no-store`, `Content-Type: application/json`, and `X-Content-Type-Options: nosniff`.
  - Must be always active on the running daemon and must **not** depend on `WS_MCP_DASHBOARD_PPROF`.
- **AST policy guard (`internal/wsdashboard/daemon_curl_test.go:20-23`):** Any path added to `accessExempt` must be explicitly classified in `daemonCurlAccessExemptPolicy` (`internal/wsdashboard/daemon_curl.go:48-82`). Classify the new self-metrics route as `true` (allowed for in-process `daemon.curl`).
- **No external dependencies:** Reuse existing `golang.org/x/sys v0.30.0` (`agents-plugin-tool/go.mod:14`) and standard library only.

## Prior Art

- `internal/wsostelemetry/types.go:1-6, 46-65` & `ring.go:27-186` — preallocated fixed-capacity ring (`RingBucket = 5s`, `RingCapacity = 17280` = 24 h), `ParseWindow`, downsampling.
- `internal/wsostelemetry/host_linux.go:11-37, 55-58` — persistent-FD `ReadAt(0)` zero-open Linux sampling pattern.
- `internal/wsproctree/snapshot_windows.go:62-80` & `internal/wslock/usage_windows.go:43-135` — Windows `GetProcessTimes` and `K32GetProcessMemoryInfo` patterns.
- `agents-plugin-tool/internal/wsdashboard/daemon_http.go#L43-L169`, `agents-plugin-tool/internal/wsdashboard/localhost_auth.go#L95-L133` — `/health` auth-less loopback precedent; `writeJSON` is at `agents-plugin-tool/internal/wsdashboard/daemon_http.go#L445-L450`.
- `internal/wsdashboard/lock_metrics_sampler.go:121-191`, `daemon_start.go:594-605`, `daemon_runtime.go:369-406` — background sampler start/stop and clean shutdown join pattern.
- `internal/wsdashboard/stream_stats.go:15-90` — aggregating `wsstate.FileIOCounters()`, `streamStats`, `CounterSource`, and `wstrackerhost.ReloadStats`.
- `internal/wsauditstore/store.go:236-249` — internal diagnostic fields: `retentionPasses` is writer-owned non-atomic state; `scanErrors` and `dropped` are atomic; `queueDrops` is atomic pending-drop state reset by the writer, so a concurrent cumulative snapshot needs additional synchronization/accounting (`agents-plugin-tool/internal/wsauditstore/store.go#L236-L249`, `agents-plugin-tool/internal/wsauditstore/store_writer.go#L61-L63`).

## Prior Decisions

- 0203f4f42 (2026-12-10, commit): "Discussion lead handoff from branch impl/develop/fix-exec-locks-telemetry-zoom-gap (a6fdb74bb26fea5e199e84651a757750c9eee692, owner (3246)=a, T0 additive)." — bearing: constrains
- 06ed012b0 (2026-12-10, commit): "fix(wsdashboard,ci): backport v0.55.5 CI pass-3 test fixes and hudTierCache shutdown join" — bearing: constrains
- 9d4468c5f (2026-12-09, commit): "telemetry must leave admission, leases, wake state, history and file I/O untouched." — bearing: constrains
- 4b9fef36c (2026-12-08, commit): "Watch and snapshot caches are bounded and all native goroutines/handles join on Daemon.Close." — bearing: constrains
- 51b3c19e1 (2026-12-02, commit): "preserve auth rotation semantics, and keep /board/ref at zero additional file/store operations beyond common auth." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsostelemetry/, agents-plugin-tool/internal/wsauditstore/, agents-plugin-tool/internal/wsdashboard/ |
| scope.surface | public-interface | New GET/HEAD /api/self/metrics JSON HTTP contract, shared across internal packages |
| scope.new_public_symbol | yes | Proposed exported wsauditstore.Store.Counters() |
| scope.new_type_contract | yes | Injectable self collector and new HTTP capabilities/current/series schema |
| scope.test_surface | new-files | Build-tagged self collector tests are new; existing ring_test.go, daemon_curl_test.go and lock_metrics_sampler_test.go provide precedents |
| complexity.reuse_points | confirmed | Read wsostelemetry.Ring/ParseWindow, lockMetricsManager.run/close, streamStats.snapshot/CounterSource, accessExempt and daemonCurlAccessExemptPolicy |
| complexity.side_effect_risk | high | Always-on OS sampling, runtime/metrics reads, concurrent audit counters and daemon shutdown lifecycle |
| risk.correctness | high | Platform counter units, reset handling, cold recovery accounting, peak aggregation and fixed memory require coordinated implementation |
| risk.fit | moderate | Backend-only scope is confirmed; collection and response semantics are settled in (3368)-(3379) |
| risk.test | high | Fake-clock/race coverage plus Windows/Linux/macOS collection and auth boundaries; wrapper counters alone cannot prove no OS I/O |
| risk.security_or_contract | high | Auth-less diagnostics require explicit local-only enforcement including authenticated LAN requests and strict method handling |

## Phases

### Phase 1: Zero-Disk-I/O Daemon Self-Telemetry Ring and Auth-Less Loopback Endpoint

#### Goals & Contract

1. **Cross-platform self-process OS sampler (zero per-sample file opens):**
   - Implement a build-tagged self-process sampler (e.g., `self_windows.go`, `self_linux.go`, `self_darwin.go`, `self_other.go` in `internal/wsostelemetry` or a dedicated internal package) behind an injectable interface for deterministic unit tests:
     - **Windows (`//go:build windows`):** `windows.GetCurrentProcess()` + `windows.GetProcessTimes` (kernel + user CPU durations) + a direct kernel32 `GetProcessIoCounters` binding (Read/Write/Other operation counts and transfer byte counts; `golang.org/x/sys/windows` v0.30.0 has no `GetProcessIoCounters` wrapper: `rg -n GetProcessIoCounters <Go module cache>/golang.org/x/sys@v0.30.0/windows` returned no matches) + `K32GetProcessMemoryInfo` (`WorkingSetSize` as `rss_bytes`). All capabilities true; `io_bytes_kind: "transfer"`.
     - **Linux (`//go:build linux`):** CPU from `syscall.Getrusage(RUSAGE_SELF)` per (3379); keep open `/proc/self/stat` (RSS pages only) and `/proc/self/io` (`syscr`/`syscw` as read/write ops, `rchar`/`wchar` as read/write bytes per (3371); `os_io_other: false`, `io_bytes_kind: "transfer"`) handles for sampler lifetime and re-read via `ReadAt(0)`; close handles cleanly on sampler `Close()`. If `/proc/self/io` cannot be opened at collector start (task I/O accounting off, sandbox), the I/O capabilities report false at runtime and `io_bytes_kind` is `""`, while CPU and RSS still sample.
     - **macOS (`//go:build darwin`):** No-cgo `proc_pid_rusage(getpid(), RUSAGE_INFO_V2)` via the `host_darwin.go`/`host_darwin.s` trampoline pattern, CPU times converted from Mach absolute time with `mach_timebase_info` read once at start, `ri_resident_size` as `rss_bytes`, `ri_diskio_bytesread`/`ri_diskio_byteswritten` as read/write bytes (per (3372)); `os_io_ops: false`, `os_io_other: false`, `io_bytes_kind: "storage"`.
     - **Other (`!windows && !linux && !darwin`):** Graceful stub returning `os_cpu: false, os_io_ops: false, os_io_other: false, os_io_bytes: false, rss: false, io_bytes_kind: ""` while Go runtime and internal counters still populate.
   - Also capture lightweight Go runtime stats via `runtime/metrics.Read` on a preallocated `[]metrics.Sample` (`/sched/goroutines:goroutines`, `/memory/classes/heap/objects:bytes` as `heap_alloc_bytes`) per (3378); no `runtime.ReadMemStats`.

2. **Fixed preallocated in-memory ring & subsystem counter deltas:**
   - Preallocate a fixed-size ring matching `wsostelemetry` sizing defaults: `5s` sample bucket, `17280` capacity (24 h retention; memory is `RingCapacity` × one fixed-size value sample with no per-sample heap allocation; zero disk writes).
   - Add a read-only `Counters()` snapshot method on `wsauditstore.Store` returning `retention_passes` (the field made atomic), `scan_errors`, `dropped`, and a new atomic `ring_reloads` counter, all read from atomics (per (3375)); `ring_reloads` increments on each successful `r.recover()` in `Store.info` (`store_writer.go`), per (3376).
   - On each 5 s tick, compute non-negative monotonic per-second rates from previous-sample cumulative deltas (guarding against negative deltas on counter wrap/clock step):
     - `cpu_pct` (single-core percent: 100 = one fully busy core, per (3370); `num_cpu` at top level)
     - `io_read_ops_s`, `io_write_ops_s`, `io_other_ops_s`, `io_read_bytes_s`, `io_write_bytes_s`, `io_other_bytes_s` (0 where the matching capability is false)
     - `rss_bytes`, `heap_alloc_bytes`, `goroutines`
     - `ws_file_io_ops_s` (delta of the `file_io_total` counter — do **not** store per-site maps inside each of the 17,280 ring slots; prefer an allocation-free total accessor in `wsstate` over building the whole `FileIOCounters()` site map every tick)
     - `audit_retention_passes`, `audit_ring_reloads` (per-bucket deltas from `wsauditstore.Counters()`)
   - **Spike-preserving downsampling:** When downsampling longer windows (`6h`, `24h`) into fewer response buckets, preserve peak values (`cpu_pct_max`, `io_ops_s_max`, `ws_file_io_ops_s_max`) alongside bucket averages so sudden 10–30 s load cliffs are never smoothed away. `io_ops_s_max` is the peak of per-sample `io_read_ops_s + io_write_ops_s + io_other_ops_s`. Per-bucket count deltas (`audit_retention_passes`, `audit_ring_reloads`) are summed across a downsampled group, never averaged; rates and gauges average.
   - Start the sampler goroutine in `daemon_start.go` alongside `d.lockMetrics.run(d.stop)` and join/close it cleanly in `Daemon.Close()` (`daemon_runtime.go:369-406`).

3. **Auth-less loopback HTTP endpoint (`GET` / `HEAD /api/self/metrics`):**
   - Register `/api/self/metrics` on `Daemon.Handler()` (`internal/wsdashboard/daemon_http.go`) — always enabled (independent of `WS_MCP_DASHBOARD_PPROF`).
   - Add `case "/api/self/metrics": return read && loopbackExemptCaller(r)` in `accessExempt` (`localhost_auth.go:95-129`), have the handler answer a non-GET/HEAD request that passed authentication with `405` and `Allow: GET, HEAD` (per (3368)), add the `LockMetricsPath`-style non-`localViewer` `403` in `accessGuard` before LAN authentication plus the handler's `localViewer` and cross-site/foreign-`Origin` checks (per (3369)), set `Cache-Control: no-store`, and classify `"/api/self/metrics": true` in `daemonCurlAccessExemptPolicy` (`daemon_curl.go:48-82`).
   - Query parameters:
     - `window`: parsed via `wsostelemetry.ParseWindow` (default `1h`, supporting `15m`, `1h`, `6h`, `24h`; return `400 Bad Request` JSON error on invalid window).
     - `max_points`: optional integer, default `240`, clamped to `[10, 720]` (`wsostelemetry.SeriesMaxPoints`); a non-integer answers `400` `bad_max_points` (per (3374)).
   - Literal JSON response shape (snake_case):
     ```json
     {
       "pid": 5752,
       "num_cpu": 16,
       "started_at": "2026-12-10T06:00:00Z",
       "sample_interval_ms": 5000,
       "window": "1h",
       "capabilities": {
         "os_cpu": true,
         "os_io_ops": true,
         "os_io_other": true,
         "os_io_bytes": true,
         "io_bytes_kind": "transfer",
         "rss": true,
         "audit": true
       },
       "current": {
         "ts_ms": 1765350000000,
         "cpu_pct": 8.4,
         "io_read_ops_s": 1204.2,
         "io_write_ops_s": 412.0,
         "io_other_ops_s": 2110.5,
         "io_read_bytes_s": 8388608,
         "io_write_bytes_s": 1048576,
         "io_other_bytes_s": 65536,
         "rss_bytes": 268435456,
         "heap_alloc_bytes": 134217728,
         "goroutines": 142,
         "ws_file_io_ops_s": 185.0,
         "audit_retention_passes": 12,
         "audit_ring_reloads": 3,
         "totals": {
           "file_io_total": 982140,
           "audit_retention_passes": 512,
           "audit_ring_reloads": 84,
           "audit_scan_errors": 0,
           "audit_dropped": 0
         },
         "top_file_io_sites": [
           { "site": "file_io_site:wsauditstore/example.go:42:read_file", "count": 412000 }
         ],
         "subsystems": {
           "streams": {},
           "sessions": {},
           "tracker": {}
         }
       },
       "series": [
         {
           "ts_ms": 1765349995000,
           "cpu_pct": 8.4,
           "cpu_pct_max": 12.1,
           "io_read_ops_s": 1204.2,
           "io_write_ops_s": 412.0,
           "io_other_ops_s": 2110.5,
           "io_ops_s_max": 4890.0,
           "io_read_bytes_s": 8388608,
           "io_write_bytes_s": 1048576,
           "rss_bytes": 268435456,
           "heap_alloc_bytes": 134217728,
           "goroutines": 142,
           "ws_file_io_ops_s": 185.0,
           "ws_file_io_ops_s_max": 410.0,
           "audit_retention_passes": 12,
           "audit_ring_reloads": 3
         }
       ]
     }
     ```
   - Semantics to document in the handler/schema comments: `io_*` counts all process I/O the OS attributes to the daemon, including its own HTTP/SSE sockets and pipes, not only files; `ws_file_io_ops_s` and `top_file_io_sites` are the file-only signal. Rates are rounded to one decimal before encoding (the `tenth` helper in `holders_metrics.go`, used by `lock_metrics.go`) so a 720-point body stays compact.
   - With no sampler (a test daemon built without start, or after `Close`), the handler answers `503` `unavailable`, as `handleLockMetrics` does. A nil `AuditStore()` never disables the endpoint (`openAudit` in `audit.go` lets the dashboard run without one): the sampler accepts nil audit counters, the response reports `capabilities.audit: false`, and the `audit_*` fields stay 0.
   - Note: `top_file_io_sites` is computed on demand during HTTP serving from `wsstate.FileIOCounters()` (top 20 sites by count, ties by site name, per (3374)) so ring memory stays flat; `subsystems` reuses the same counter snapshot helpers as `stream_stats.go:69-90` without requiring pprof.

#### Verification

- **Unit & ring tests (fake clock + injected collector, zero real-time sleep):**
  - Ring wraparound past capacity preserves newest entries with fixed allocation.
  - Monotonic delta calculation produces accurate rates and handles zero/negative deltas safely.
  - Spike-preserving downsampling retains peak `cpu_pct_max` / `io_ops_s_max` / `ws_file_io_ops_s_max` across compressed buckets.
  - Steady-state sampler ticks and `GET /api/self/metrics` produce **zero** `wsstate.FileIOCounters` increments (a regression guard only: the OS collector bypasses `wsstate` wrappers, so the smoke test below is the evidence for no per-tick opens).
  - Downsampling sums per-bucket count deltas and averages rates; `io_ops_s_max` equals the peak combined ops/s.
- **Platform collector smoke test:** Build-tagged test verifying the real OS self-collector initializes, samples twice without error, returns non-negative RSS/CPU/IO counters (according to platform capabilities), opens no file after initialization (Linux: the collector takes its file opener as an injectable function used only at start; the test counts its calls - exactly the two `/proc/self` opens at start, zero across ticks - since an fd-count check cannot see an open/close inside one tick), and closes cleanly without leaking handles (the `/proc/self/fd` count stays a leak check only).
- **Existing tests:** Update the direct `retentionPasses` comparisons in `wsauditstore` retention tests (`retention_policy_test.go`, `retention_runtime_test.go`, `retention_stall_test.go`) for the atomic field.
- **HTTP, auth & `daemon.curl` tests:**
  - Loopback `GET` and `HEAD` to `/api/self/metrics` succeed without localhost auth cookie (`200`, `Cache-Control: no-store`, `Content-Type: application/json`, `X-Content-Type-Options: nosniff`) even when `DaemonOptions.Pprof == false`; GET's body validates against the schema, HEAD's body is empty (per (3377)).
  - A running daemon with a nil audit store answers `200` with `capabilities.audit: false` and zero `audit_*` fields; a daemon without a sampler answers `503`.
  - Invalid `window` returns `400`; non-integer `max_points` returns `400`; out-of-range `max_points` clamps to `[10, 720]`.
  - Unauthenticated loopback `POST` is refused by `accessGuard` (not exempt); cookie-authenticated loopback `POST` returns `405` with `Allow: GET, HEAD` (per (3368)).
  - Non-loopback peer IP or non-loopback `Host` header gets `403` in both local mode and LAN mode, including a LAN request carrying a valid LAN token or cookie (per (3369)); a foreign `Origin` or cross-site fetch is rejected as in `handleLockMetrics`.
  - `TestDaemonCurlAccessExemptClassificationComplete` passes and in-process `DaemonCurl` succeeds on `GET /api/self/metrics`.
- **`wsauditstore` counter test:** Verify `Counters()` reports accurate `retention_passes` and `ring_reloads` deltas across a retention pass and a ring recovery through `Store.info`, that a cold-view replay does not increment `ring_reloads`, and that `Counters()` is race-free against the writer under `-race`.
- **Gate:** `go test -race` on affected packages (`internal/wsostelemetry`, `internal/wsauditstore`, `internal/wsdashboard`) + Linux `go vet` + `GOOS=windows go vet` + `GOOS=darwin go vet` (covering the trampoline binding of (3372)) on `w5090`.

### Result (5c4d57413) - 2026-12-10

Landed on `impl/develop/gory-skied-try`, range `debf7db51..5c4d57413`:

- `7bf917f00`: contract types in `internal/wsostelemetry/self.go` (`SelfCollector`, `SelfCapabilities`, `SelfReading`, `SelfCounters`, `SelfRuntime`, `SelfSample`, `SelfSeriesPoint`).
- `73af8d495`: delta math, `runtime/metrics` gauges, a fixed preallocated 5 s / 24 h ring, and `SelfSampler`. Downsampling averages rates, keeps the `*_max` peaks, and sums the audit count deltas.
- `a94cf19df`: platform collectors:
  - Linux keeps its two `/proc/self` descriptors open and re-reads them with `ReadAt(0)`.
  - Windows binds the `kernel32` entry points once at construction and uses the current-process pseudo-handle, so no handle is opened per read.
  - darwin uses a no-cgo `proc_pid_rusage` trampoline with 128-bit timebase math.
  - Other platforms get a stub that reports no capabilities.
  - Build-tagged smoke tests cover each collector.
- `48b7e49cf`: `wsstate.FileIOTotal()` (an allocation-free atomic), plus `wsauditstore.Store.Counters()`. `retentionPasses` is now atomic, and the new `ringReloads` counts only `Store.info` recoveries. The retention tests were updated for the atomic field.
- `c77435f98`: GET/HEAD `/api/self/metrics`. Lifecycle:
  - The sampler starts with the daemon and joins on `Close`.
  - Without a sampler the endpoint answers `503`.
  - A nil audit store gives `capabilities.audit: false`.
  - Auth:
    - Loopback GET/HEAD needs no cookie.
    - Any request from a non-loopback peer or with a non-loopback `Host` gets `403` before LAN auth.
    - Other methods go through `accessGuard`.
  - `daemon.curl` classification and the access-exempt completeness test cover the new path.
- `5c4d57413`: performance-review repairs.
  - The handler now holds the manager mutex only for the closed check and the sampler reads, so a stalled client write can no longer block `close()` or daemon shutdown. `TestSelfMetricsCloseDuringStalledWrite` covers this.
  - The darwin collector now owns its `rusage` scratch buffer, so a sample no longer allocates. `TestSelfCollectorDarwinReadAllocs` covers this; it is compiled only.

Verification (w5090 unless noted):

- `internal/wsostelemetry`: full package passes with and without `-race`.
- Collector checks:
  - Linux `ReadAt` steady reads allocate 0, with exactly two opens at construction and none across ticks.
  - The native Windows `TestSelfCollector` passes locally.
- `go vet` passes for Linux, Windows, darwin arm64/amd64 and FreeBSD. `go test -c` cross-builds for darwin arm64/amd64.
- `internal/wsstate`: full package passes with `-race`.
- `internal/wsauditstore`:
  - Full package passes without `-race`.
  - Every new or changed test passes under `-race` (`TestCounters*|TestRetention*`, `-timeout 3m`).
- `internal/wsdashboard`:
  - The targeted `SelfMetrics|DaemonCurl|LockMetrics|AccessExempt` tests pass with and without `-race`.
  - The full ordinary package passes (723.8 s) with browser opt-in unset.
  - The repair targeted tests pass with and without `-race`.
- `TestTestwaitRatchet` passes.
- Warnings: 0 across all runs.

Review: `code-review-lite` came back clean. `code-review-performance:medium` raised two Important findings, both fixed in `5c4d57413`; neither review was re-run.

Decisions and limits:

- The full-package `wsauditstore` `-race` run was not completed. A pre-existing `wsredact` regex workload is slow under `-race` (one run was stopped at 49m36s with 0 data-race reports), so the targeted `-race` gate above stands in for it.
- darwin has no native runner, so the darwin collector is covered only by `go vet` and cross-compiled tests.
- An optional Chromium-enabled full `wsdashboard` run failed: 30 browser acceptance failures before its 30m timeout. The base commit reproduced the 3 failures sampled; the other 27 were not baseline-checked.
- A local-mode foreign `Host` is still refused by the existing `hostGuard` with its plain-text 403.
