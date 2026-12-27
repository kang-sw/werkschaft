---
summary: Wire contract, polling, caching, status semantics, and platform limits for GET /api/tasks/snapshot
---

# Task Manager Snapshot API (`GET /api/tasks/snapshot`)

Developer reference for the local-viewer JSON contract implemented by
`agents-plugin-tool/internal/wstasks/` and
`agents-plugin-tool/internal/wsdashboard/task_snapshot.go` (`task_attribution.go`).
Introduced on `develop` (`0.57.1`, **T0** vs tag `v0.57.0`; see
[release-compatibility.md](release-compatibility.md) Scenario Sheet Row 133).

Strictly read-only: no process termination/signal endpoint, no `cmdline`/`argv`
fields, no config toggle, no remote-host fan-out, and no `os/exec` spawns.

## Endpoint, Auth, and Errors

- **Route:** `GET /api/tasks/snapshot` (`wsdashboard.TaskSnapshotPath`), mounted in
  `wsdashboard/daemon_http.go` and listed on the non-local refusal list in
  `wsdashboard/access.go` (never `accessExempt`).
- **Response headers:** `Cache-Control: no-store`,
  `X-Content-Type-Options: nosniff`, `Content-Type: application/json`.
- **Auth parity:** Enforces both `localViewer(r)` (loopback peer and loopback
  `Host`) and `d.localhostAuthenticated(r)` (the localhost login cookie),
  matching `GET /api/locks/metrics` signed-in local-viewer parity, including
  existing authorized in-process `daemon.curl` GETs. A screenshot render cookie
  alone is rejected even though `accessGuard` admits it.
- **No old route in `v0.57.0`:** `git grep` on tag `v0.57.0` finds zero matches
  for `TaskSnapshotPath`, `/api/tasks/snapshot`, or `wstasks`. On `v0.57.0`,
  `access.go:247` refuses only `LockMetricsPath`, `SelfMetricsPath`, and
  `ServerLatencyLogPath`, so unauthenticated non-local requests hit
  `loginRequired` (`401` JSON `{"error":"login_required"}` when `!d.lan`, or
  LAN token `401`), while authenticated requests fall through to terminal `"/"`
  (`daemon_http.go:179`) -> `handleIndex` (`page_routes.go:19-22`) -> `404`.

Error responses use `lockError` (`{"code":"..."}`) except `login_required`
(`{"error":"login_required"}`):

| HTTP | Body | Condition |
|---|---|---|
| `403` | `{"code":"forbidden"}` | Non-local peer or non-loopback `Host` (even with LAN token or local cookie) |
| `401` | `{"error":"login_required"}` | Missing/invalid localhost cookie, or screenshot-render cookie only |
| `405` | `{"code":"method_not_allowed"}` (+ `Allow: GET`) | Method != `GET` (including `HEAD`, `POST`), `Sec-Fetch-Site` other than `""`/`same-origin`/`none`, or non-empty `Origin` not matching `http://<Host>` |
| `400` | `{"code":"bad_processes"}` / `{"code":"bad_history"}` | Query flag value other than `""`, `"0"`, or `"1"` |
| `503` | `{"code":"unavailable"}` | Collector closed (`wstasks.ErrClosed`, during/after daemon `Close` or startup rollback) |

Tests: `TestTaskSnapshotGuards`, `TestTaskSnapshotPublicHandler`,
`TestTaskSnapshotStartupRollback`.

## Query Flags and Polling Cadence

Both flags accept `""` (absent/empty = default), `"0"`, or `"1"`. They are
independent:

| Flag | Default | Effect when `"0"` | Effect when `"1"` |
|---|---|---|---|
| `processes` | `1` | Host-only response; omits all 6 process-tree fields (`processes`, `total_processes`, `truncated`, `attribution`, `process_status`, `process_ts`) and skips process enumeration/attribution | Includes the process-tree fields |
| `history` | `0` | Omits `history` | Includes `history` (`aggregate`, `aggregate_step_ms`, `disk_validity_known`, `live`) |

Recommended sibling-panel polling cadence:

- **On open:** `GET /api/tasks/snapshot?history=1` (includes processes and trailing 60s history).
- **2s host tick:** `GET /api/tasks/snapshot?processes=0`.
- **4s host + process tick:** `GET /api/tasks/snapshot` (defaults to `processes=1&history=0`).

## Cache, Single-Flight, and Idle Lifecycle

- **Pull-only:** Zero value of `wstasks.Collector` holds nothing — no background
  goroutines, no ring buffers, no native handles until the first request.
- **1s reuse window & single-flight:** `reuseWindow = 1s`, checked against
  completion times (`asked.Sub(done) <= 1s`) for `hostDone` and `treeDone`
  separately. Concurrent requests entering while a collection runs serialize on
  `view.gate` and share the result. `history` is assembled per caller outside
  the reuse decision, so mixed `history=0` / `history=1` requests share the same
  1s sample while returning only what each caller asked for.
- **30s idle release:** A one-shot timer (`idleRelease = 30s`) resets on each
  request. After 30s idle, the active `view` (`hostRates`, `processStateCache`,
  `liveRing`, native `source`) is detached and closed when its last in-flight
  caller leaves. Late completions cannot repopulate a detached view, and
  `Close()` prevents reopening.
- **Post-idle history:** After idle release, `history.aggregate` remains
  available from the daemon's always-on `wsostelemetry.Ring`, while
  `history.live` starts fresh with only the newly opened view's sample(s).
- **Reading the lock ring:** `localHostRing()` reads
  `m.hosts[lockMetricsLocalHost].ring` directly under `m.mu` without triggering
  a lock-metrics sample, waking modal cadence, or contacting remote hosts.

Tests: `TestTaskCollectorIdle`, `TestTaskCollectorSingleFlight`,
`TestTaskCollectorReuse`, `TestTaskCollectorExpiry`,
`TestTaskCollectorInFlight`, `TestTaskCollectorSlowArming`,
`TestTaskCollectorLateExpiry`, `TestTaskCollectorLateExpiryInFlight`,
`TestTaskSnapshotHistoryNativeBuckets`.

## History Series

### `history.aggregate` (native 5s buckets over trailing 60s)

- Reads the existing `wsostelemetry.Ring` (`RingBucket = 5s`,
  `RingCapacity = 17,280` for 24h) via `ring.Window(now, 60s, 12)` and
  `ring.WindowStep(now, 60s, 12)` (`(189)`).
- Covers `(now - 60s, now]`, oldest first, with **at most 12 points** and
  `aggregate_step_ms: 5000`.
- **No averaging/downsampling:** Each entry is one native 5s bucket (contrast
  with the 24h lock-metrics view that averages 120s groups).
- **Gaps:** Missing buckets are not filled, so fewer than 12 points may be
  returned. `gap_before: true` is emitted (`omitempty`) on a point when the gap
  since the previous written bucket exceeds `20,000 ms` (`> 20s`).
- **Disk ambiguity:** `disk_validity_known` is always `false` because
  `wsostelemetry.Ring` stores unavailable disk rates as `0` in `float32` without
  a validity bit. Consumers must not treat `0` in `history.aggregate` disk
  fields as a proven zero.
- When `d.lockMetrics == nil`, `aggregate` is `[]` and `aggregate_step_ms` is
  `5000`.

### `history.live` (per-core CPU and network since view open)

- Backed by `liveRing` (`livePoints = 60`, covering `(now - 60s, now]`, oldest
  first), allocated on first host sample and released on idle.
- Appends one `LivePoint` on every new host sample (at 2s polling ~30 points
  fill 60s; never more than 60).
- Core percentages are stored quantized to `uint16` hundredths of a percent
  (`math.MaxUint16` sentinel = `null`), capped at `maxCores = 512` (`< 64 KiB`
  ring capacity).
- If wall clock jumps backwards (`p.TS <= last.ts`), `liveRing` clears and
  restarts from the new point.

Tests: `TestTaskHistoryAggregate`, `TestTaskHistoryLive`,
`TestTaskHistoryBounds`, `TestTaskSnapshotHistoryNativeBuckets`.

## Wire Schema Reference

All timestamps are Unix epoch milliseconds (`int64`). No `cmdline` or `argv`
field exists anywhere.

### Top-level `Snapshot`

| Field | Type | Omitted | Notes |
|---|---|---|---|
| `capabilities` | `object` | never | Platform capability flags |
| `host` | `object` | never | Latest host sample |
| `processes` | `Process[]` | `processes=0` | Selected rows (max 200, including summaries) |
| `total_processes` | `int` | `processes=0` | Deduplicated host process count before selection |
| `truncated` | `bool` | `processes=0` | `true` when any process is omitted or folded |
| `attribution` | `string` | `processes=0` | `"complete"` or `"degraded"` |
| `process_status` | `string` | `processes=0` | `"ok"`, `"failed"`, or `"unsupported"` |
| `process_ts` | `int64` | `processes=0` | Start timestamp (epoch ms) of the process pass |
| `history` | `object` | `history=0` / omitted | Trailing 60s series (`omitempty`) |

### `capabilities`

| Field | Type | Values / Notes |
|---|---|---|
| `disk` | `bool` | `true` on `linux`/`windows`; `false` on `darwin` and others |
| `gpu` | `bool` | Always `false` in V1 (deferred to V2) |
| `vram` | `bool` | Always `false` in V1 (deferred to V2) |
| `handles` | `string` | `"handle"` on `windows`; `"fd"` on `darwin`, `linux`, and others |

### `host` (embeds `LivePoint`)

| Field | Type | Unit / Notes | Nullable |
|---|---|---|---|
| `os` | `string` | `runtime.GOOS` | no |
| `core_count` | `int` | Last known online logical CPUs (`0` if never read; uncapped) | no |
| `daemon_pid` | `int` | Daemon PID | no |
| `daemon_threads` | `int \| null` | Count | yes |
| `daemon_handles` | `int \| null` | FD count (Unix) or handle count (Windows) | yes |
| `uptime_s` | `uint64 \| null` | Whole seconds | yes |
| `cpu_pct` | `float64 \| null` | `%` of total host capacity (`0–100`) | yes |
| `mem_pct` | `float64 \| null` | `%` | yes |
| `mem_used_bytes` | `uint64 \| null` | Bytes | yes |
| `mem_total_bytes` | `uint64 \| null` | Bytes | yes |
| `swap_used_bytes` | `uint64 \| null` | Bytes (no swap/pagefile = measured `0`) | yes |
| `swap_total_bytes` | `uint64 \| null` | Bytes (no swap/pagefile = measured `0`) | yes |
| `disk_read_bps` | `float64 \| null` | Bytes/s | yes |
| `disk_write_bps` | `float64 \| null` | Bytes/s | yes |
| `ts` | `int64` | Sample timestamp (epoch ms) | no |
| `core_pct` | `(float64 \| null)[]` | Per-core `%` (`0–100`, 0.01% step), max 512 slots; `[]` when no online core read; offline/cold/reset slots are `null` | elements yes |
| `net_rx_bps` | `float64 \| null` | Whole bytes/s (rounded) | yes |
| `net_tx_bps` | `float64 \| null` | Whole bytes/s (rounded) | yes |
| `status` | `object` | Map of `cpu`, `cores`, `memory`, `swap`, `disk`, `network`, `uptime`, `threads`, `handles` -> `"ok" \| "warming" \| "failed" \| "unsupported"` | no |

### `history` and `SeriesPoint`

| Field | Type | Omitted | Unit / Notes |
|---|---|---|---|
| `history.aggregate` | `SeriesPoint[]` | never | Native 5s buckets, max 12, oldest first |
| `history.aggregate_step_ms` | `int64` | never | Always `5000` |
| `history.disk_validity_known` | `bool` | never | Always `false` |
| `history.live` | `LivePoint[]` | never | Accumulated since view open, max 60, oldest first |
| `aggregate[].gap_before` | `bool` | when `false` (`omitempty`) | `true` if gap from previous written bucket `> 20s` |
| `aggregate[].ts` | `int64` | never | Bucket start (epoch ms, multiple of `5000`) |
| `aggregate[].cpu_pct` | `float64` | never | `%` (`float32` precision in ring) |
| `aggregate[].mem_pct` | `float64` | never | `%` (`float32` precision in ring) |
| `aggregate[].disk_read_bps` | `float64` | never | Bytes/s (`float32`; `0` may mean unavailable) |
| `aggregate[].disk_write_bps` | `float64` | never | Bytes/s (`float32`; `0` may mean unavailable) |

`LivePoint` has `{ ts, core_pct, net_rx_bps, net_tx_bps }` with the same types
and units as in `host`.

### `processes[]` (`Process`) and `status` (`ProcessStatus`)

| Field | Type | Omitted | Unit / Notes |
|---|---|---|---|
| `pid` | `int` | never | Real PID; negative synthetic ID `-(owner*4 + roleOrdinal)` for summaries (`roleOrdinal`: `1=ws-mcp`, `2=agent`, `3=exec`) |
| `ppid` | `int` | never | Real parent PID; see [Parents, Display Roots, and Ordering](#parents-display-roots-and-ordering) |
| `root` | `bool` | when `false` (`omitempty`) | `true` when no listed row is its parent |
| `name` | `string` | never | Valid UTF-8, clipped to 128 bytes; equals `role` on summaries |
| `state` | `string` | never | Valid UTF-8, clipped to 24 bytes; `""` on Windows and summaries |
| `role` | `string` | never | `""`, `"ws-mcp"`, `"agent"`, or `"exec"` |
| `summary` | `bool` | never | `true` for folded summary rows |
| `child_count` | `int` | never | `0` for real processes; folded process count for summaries |
| `cpu_pct` | `float64 \| null` | never | `%` of total host capacity (clamped `0–100` for real rows; unclamped sum for summaries) |
| `rss_bytes` | `uint64 \| null` | never | Bytes |
| `io_read_bps` | `float64 \| null` | never | Bytes/s |
| `io_write_bps` | `float64 \| null` | never | Bytes/s |
| `handles` | `int \| null` | never | FD count (Unix) or handle count (Windows) |
| `status` | `object` | never | `{ cpu, rss, io, handles }` -> `"ok" \| "warming" \| "failed"` (`io` covers both read and write) |

Tests: `TestTaskSnapshotShape`, `TestTaskTreeText`, `TestTaskBudgetJSON`.

## Sample Age

There is no separate `age_ms` field. Compute sample age on the client from
`host.ts` (host sample timestamp) and `process_ts` (process pass start
timestamp). Because `hostDone` and `treeDone` reuse independently within 1s,
`host.ts` and `process_ts` in one response can differ.

## Nullable Metrics, Status Reliability, and Platform Limits

Never coerce `null` to `0`: a measured `0` carries status `"ok"` and value `0`
(e.g., idle CPU, no swap/pagefile), while `"warming"`, `"failed"`, and
`"unsupported"` emit `null`.

- **Host status rules:** On supported OSes (`darwin`, `linux`, `windows`),
  unmeasured values report `"failed"` unless explicitly `"warming"` or
  `"unsupported"`; other OSes report `"unsupported"`. `host.status.cores` is
  `"ok"` once at least one core produces a monotonic delta (individual
  offline/new/reset core slots remain `null`). A counter rollback resets that
  metric back to `"warming"` for one sample.
- **Process status rules:** Delta metrics (`cpu_pct`, `io_read_bps`,
  `io_write_bps`) require a prior `(pid, start)` entry with monotonic counters
  and `elapsed > 0`; otherwise they are `"warming"` (or `"failed"` if
  unreadable or `start == 0`). `processStateCache` caps tracked entries at
  `16,384` (tagged rows kept first); overflow untagged processes stay
  `"warming"`.
- **darwin:** Host disk throughput is deferred (`capabilities.disk: false`,
  `status.disk: "unsupported"`). CPU ticks use `hw.tbfrequency` so Rosetta
  matches native mode. Network uses `net.link.generic.ifalldata` (64-bit
  counters, excluding `vmenet`/`feth` and non-physical types) instead of
  `NET_RT_IFLIST2`. Process enumeration uses `sysctl("kern.proc.all")` +
  `libproc` with zero spawns; other-user/root rows retain PID, PPID, name,
  state, and `getsid`, returning `null` metrics on `EPERM`. `p_stat` reports
  `SRUN` (`"running"`) for most live processes. PID 0 (`kernel_task`) skips
  per-process queries. Start time re-check guards against PID reuse.
- **linux:** Reads held `/proc/{stat,meminfo,net/dev,self/stat}` handles and
  `/proc/<pid>` via `openat` (`O_PATH` pins PID identity against reuse).
  `hidepid=1` keeps unreadable rows with `getsid` and `null` metrics.
  Other-user `/proc/<pid>/io` (and `/proc/<pid>/fd` on older kernels) may
  refuse and report `null`. FD counts use `statx` dir size on Linux 6.2+ with
  `getdents` fallback. Network prefers hardware links (`/sys/class/net/<n>/device`
  without a hardware master), falling back to non-virtual links in containers
  (retaining `tap`).
- **windows:** `Toolhelp` supplies no process state (`state: ""`) and no Unix
  SID (`sid: 0`). Per-process I/O (`GetProcessIoCounters`) combines file,
  network, and device transfers — not disk bytes alone. `K32EnumPageFilesW`
  reads pagefiles directly (not commit limit). `NtQuerySystemInformationEx`
  queries every processor group. `GetIfTable2` prefers non-filter hardware
  rows, falling back to non-filter Ethernet/WLAN rows on guests without
  hardware rows. Missing DLL exports degrade to unavailable instead of
  panicking. Creation time (`FILETIME`) vs snapshot bounds guards PID reuse.
  Refused processes keep identity only (`null` metrics).
- **Other OSes:** Host falls back to `wsostelemetry` with other fields
  `"unsupported"`; `processes()` returns `ErrUnsupported` (`process_status:
  "unsupported"`, `attribution: "degraded"`, `processes: []`).

Tests: `TestTaskHostRates`, `TestTaskHostOfflineCores`,
`TestTaskHostUnavailable`, `TestTaskHostCapabilities`, `TestTaskTreeRates`,
`TestTaskTreePIDReuse`, `TestTaskTreePartialMetrics`,
`TestTaskDarwinCrossUser`, `TestTaskDarwinABI`, `TestTaskDarwinCPUUnits`,
`TestTaskDarwinFDCount`, `TestTaskDarwinInterfaces`, `TestTaskLinuxHost`,
`TestTaskLinuxProcessFixtures`, `TestTaskLinuxLinks`, `TestTaskWinHost`,
`TestTaskWinRefused`, `TestTaskWinNetwork`, `TestTaskWinMissingExports`,
`TestTaskWinPagefiles`, `TestTaskWinPIDReuse`, `TestTaskCollectorProcessFailure`.

## Attribution and Degradation

Tagging order in one process pass (`attribution.go`):

1. **Direct identities:** Daemon PID and `Shared` PIDs -> `"ws-mcp"`; job
   controller/payload roots -> `"exec"` (never overriding `"ws-mcp"`); agent
   holder PIDs (`lead`, `agent-worker`, `pi-worker`) -> `"agent"` (if untagged).
2. **Domain membership:** Windows Job Object `Members` (`pid` -> creation
   `FILETIME`), then proven Unix session (`sid` with leader start check and
   `r.start >= job.LeaderStart` or `r.start == 0`).
3. **Prior pass:** `(pid, start)` remembered for an active job ID.
4. **Inheritance:** Nearest tagged ancestor in parent-first topological order
   (requires both `start != 0`; otherwise the parent link is cut and
   `attribution` becomes `"degraded"`).

Remote jobs (`LockProfile != ""` or `ProbeProfile != ""`) clear `PayloadPID`
and never query local lock domains.

`attribution` is `"degraded"` when any of: missing holder capability
(`Snapshot` + `SharedProcessPIDs`), `listing.Incomplete`, detached agent holder
(`Child == nil`), missing `RunningRows()` capability, degraded local lock
domain (e.g., Windows breakaway allowed or exited job), a job with neither
proven Unix session nor Windows `Members`, missing `start == 0` for a member or
inherited edge, or a failed process enumeration.

Tests: `TestTaskAttributionAgents`, `TestTaskAttributionJobs`,
`TestTaskAttributionHooks`, `TestTaskAttributionPrecedence`,
`TestTaskAttributionSessions`, `TestTaskAttributionConcurrentSessions`,
`TestTaskAttributionWindowsMembers`, `TestTaskAttributionWithoutDomain`,
`TestTaskAttributionMissingHook`, `TestTaskAttributionUnprovenParent`,
`TestTaskDomainsReadCachedPeersOnly`, `TestTaskVerifiedMembers`,
`TestTaskDomainsWindowsJobMembers`, `TestTaskMembersWindowsBreakaway`,
`TestTaskMembersWindowsUnavailable`, `TestTaskDomainsCachedLanesOnly`,
`TestTaskComposerExecRunningRows`.

## Summaries, Partial Totals, and No Double Counting

- Cap is **200 rows total**, including summary rows (`maxRows = 200`).
- **Tagged `<= 200`:** Every tagged process is kept; remaining slots
  (`200 - tagged`) go to top untagged processes.
- **Tagged `> 200`:** Overflow inside tagged subtrees folds into summary rows
  (`summary: true`, `child_count: N`, `name: role`, `state: ""`). Each real
  tagged process is either shown or counted in exactly one summary below its
  nearest kept ancestor (no double counting).
- **Partial totals:** Each summary metric sums only its `"ok"` members
  (`null` only if zero members were `"ok"`). Summary `status.<metric>` keeps the
  worst status seen (`"failed"` > `"warming"` > `"ok"`), so a partial sum with
  missing or warming children is never labeled `"ok"`. Summary `cpu_pct` is not
  clamped to `100`.
- **Stable synthetic IDs:** `pid = -(owner*4 + roleOrdinal)` (`1=ws-mcp`,
  `2=agent`, `3=exec`), never colliding with real PIDs.

Tests: `TestTaskTreeCap`, `TestTaskTreeFoldsSubtrees`,
`TestTaskTreeFoldsManyRoots`, `TestTaskTreeSummaryStatus`.

## Parents, Display Roots, and Ordering

- **Real PPID preserved:** Every real row keeps its kernel `ppid`, even when
  its parent is missing, filtered out, PID `0` (kernel/idle), self-parented,
  part of a PID cycle, or failed the start-time check (PID reuse). In all those
  cases `root: true` is emitted so the UI treats the row as a display root.
- **Summary PPID:** For an owned summary, `ppid` is the owner's PID. For a
  top-level summary (`owner == 0`, `root: true`), `ppid` is the common parent
  PID, or `0` if folded subtrees have different parents.
- **Untagged selection order** (independent of UI sort):
  - **Warm pass** (at least one process has a measured CPU rate): descending
    `cpu_pct`.
  - **Cold pass** (no process has a measured CPU rate yet): descending
    `rss_bytes`.
  - **Nulls last:** Unmeasured/unavailable active sort keys rank strictly below
    measured `0`.
  - **Tie-breaker:** Ascending `pid`.
- Selected real rows are emitted in ascending `pid` order before folded
  summaries; consumers apply their own display sort and tree reconstruction
  using `pid`, `ppid`, and `root`.

Tests: `TestTaskTreeOrder`, `TestTaskTreeParents`, `TestTaskTreeListing`,
`TestTaskTreeTopUntagged`, `TestTaskTreeCacheBound`.

## Verified Budgets

Verified by unit and timing tests (no build/test run required for doc changes):

- **No-spawn guard (`TestTaskBudgetNoSpawn`):** Scans `wstasks` and local
  imports across all platforms (including assembly); forbids `os/exec`, `C`,
  `plugin`, `StartProcess`, `ForkExec`, `Exec`, `posix_spawn`, `execve`,
  `CreateProcess`, `ShellExecute`, `WinExec`.
- **Serialized size ceilings (`TestTaskBudgetJSON`, 5,000-process worst-case
  schema bounds, rounded up to whole KiB):**
  - Host only: `3,992 B` max (ceiling `4 KiB`).
  - Host + processes: `272,353 B` max (ceiling `266 KiB`).
  - Host + processes + history: `466,185 B` max (ceiling `456 KiB`).
- **Allocation ceilings (`TestTaskBudgetAllocations`, `darwin/arm64`, 16 cores):**
  - Host request: ceiling `30` allocs (baseline 19 on Go 1.26.2, 17 on Go 1.23.12).
  - 1,000 processes (8 jobs x 12, 3 agents): ceiling `100` (baseline 48 / 41).
  - 5,000 processes folded (8 jobs x 240, 3 agents): ceiling `200` (baseline 83 / 59).
- **Latency budgets (`//go:build timing`):** `TestTaskBudgetFixtureLatency`
  enforces `<= 1ms` p95 host tick and `<= 20ms` p95 at 1,000 processes;
  `TestTaskBudgetNativeLatency` enforces `<= 1ms` p95 host tick and records
  native process time without a fixed cap.
- **No leaks:** `TestTaskDarwinNoLeaks`, `TestTaskLinuxNoLeaks`,
  `TestTaskWinNoLeaks`.
