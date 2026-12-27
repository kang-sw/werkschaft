---
title: "작업 관리자 V1 백엔드 수집기·프로세스 트리·로컬 API"
related:
  261227-feat-task-manager-bgal-docked-panel: frontend consumer of the V1 snapshot JSON contract
  261216-epic-global-panel-drawer-docking: adjacent docking scope under (158), no backend dependency
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f3487279c12dd493
sage-review-completeness-reviewed: f3487279c12dd493
promoted: 2026-12-27
completed: 2026-12-28
---

# Task Manager V1 Backend Collector, Process Tree, and Local Snapshot API

## Background

The Werkschaft dashboard needs a live Task Manager panel (`#bgal` global docking, confirmed interactive mockup at `ai-docs/assets/mockups/261227/task-manager-panel/index.html`, `develop` `47e754f462`) that surfaces host resource telemetry and a hierarchical process tree highlighting `ws-mcp`, hosted agents, and `exec` children across Windows, Linux, and macOS.

`wsdashboard/lock_metrics_sampler.go#L13-L18` and `#L120-L175` sample aggregate CPU, memory and supported disk rates every 5s, switching to 1.5s during modal activity. The 24h ring always uses 5s buckets. `wsostelemetry/types.go#L24-L65` and `self.go#L76-L132` do not supply the V1 per-core, swap, network, uptime, thread, descriptor or attributed process data. `wsproctree.Snapshot` returns rooted subtrees (`proctree.go#L34-L40`). On Darwin it runs `ps` via PATH and filters its output (`snapshot_darwin.go#L20-L27`). The owner requires zero regression in steady-state RSS, CPU, FDs, goroutines, file I/O, latency and Canary baselines.

This ticket delivers the CGO-free V1 backend collector, zero-spawn process tree, local-viewer HTTP snapshot endpoint, and structural performance non-regression test gates. Frontend UI integration is tracked separately in `261227-feat-task-manager-bgal-docked-panel`.

## Decisions

- **(148)=a, (150)=a:** Deliver Task Manager as a new `#bgal` Global Docking panel backed by local daemon APIs (frontend integration in `261227-feat-task-manager-bgal-docked-panel`).
- **(149)=a:** Preserve `CGO_ENABLED=0` across all 6 release targets. V1 core metrics include host aggregate + per-core CPU, RAM/swap, full process tree with `ws-mcp`/agent/exec attribution, host network throughput, and Windows/Linux host disk throughput. macOS host disk throughput and GPU/VRAM telemetry are deferred to V2 and reported via explicit unsupported capability flags.
- **(151)=b, (152)=a:** Confirmed high-density v2 interactive mockup (`ai-docs/assets/mockups/261227/task-manager-panel/index.html`, `develop` `47e754f462`) establishes the V1 metric surface (CPU/per-core, RAM/swap, Disk throughput, Network throughput, GPU marked V2-unavailable, hierarchical process list with per-row CPU%, memory, disk I/O, handles/FDs, PID/PPID, and `ws-mcp`/agent/exec grouping).
- **(154)=a:** On-demand pull-only collection — zero incremental daemon work, goroutines, or collector buffers when no viewer is open. Backfill aggregate host CPU, RAM, and Windows/Linux disk history from the existing `wsostelemetry` 24h 5s host ring on first open, while per-core CPU and host network time-series accumulate from open time.
- **(156)=a:** Strict read-only V1 API (no process terminate/kill/signal endpoint) and omit `cmdline`/`argv` completely (expose process name, PID, PPID, state, role badge, and resource metrics only).
- **(157)=a:** Zero-spawn macOS process collection via `sysctl("kern.proc.all")` + `libproc` (`proc_pid_rusage`/`proc_pidinfo`) — list all host processes (including other-user/root PID, PPID, and name) with unavailable cross-user metric fields returned as nullable (`null` on `EPERM`, rendered as `—` by the UI), while current-user and all `ws-mcp`/agent/exec trees report full metrics. Retires `/bin/ps` spawning for Task Manager collection.
- **(158)=ok:** Two standalone tickets (`261227-feat-task-manager-backend-collector-and-api` -> `261227-feat-task-manager-bgal-docked-panel`, `blocked-by` frontend -> backend, `related` to `261216-epic-global-panel-drawer-docking`, no new epic) so Go OS-syscall/API work and the JSON contract lock before frontend UI implementation.
- **(159)=ok:** Pull-only HTTP polling endpoint `GET /api/tasks/snapshot` designed for 2s host cadence and 4s process-tree cadence (supporting a host-only mode when process refresh is not due), a 1s server-side single-flight reuse window across concurrent callers/tabs, and a 30s idle-release one-shot timer that releases ephemeral collector buffers/caches back to `nil`.
- **(160)=ok:** Bounded server residency (`<= 256 KiB` total ring-buffer capacity) and a strict 200-row cap after full-tree aggregation, unconditionally retaining all `ws-mcp`, hosted agent, and `exec` job subtrees as specified by (166), returning `total_processes` and a `truncated` flag.
- **(161)=ok:** Metric conventions & scope — normalize per-process CPU% to total host capacity (`0–100%`, matching Windows Task Manager and the host CPU% summary) using a `(PID, start_time)` delta cache to prevent PID-reuse spikes; report memory as RSS; report Disk as I/O throughput (`MB/s` R/W; volume capacity deferred to V2); local daemon host only (no remote host fan-out); no config toggle (opening the panel is the opt-in).
- **(162)=ok:** Security boundary & release compatibility tier — register `/api/tasks/snapshot` on `wsdashboard/access.go`'s non-local refusal list (never `accessExempt`, never exposed to LAN/remote viewers); enforce `localViewer` login cookie + GET-only + cross-site `Origin` refusal + `Cache-Control: no-store`. Compatibility tier: **T0 (transparent)** against baseline `v0.57.0` (`ai-docs/manuals/release-compatibility.md`), leaving existing `/api/self/metrics`, `/api/locks/metrics`, `HostSample`, and `SeriesPoint` untouched.
- **(163)=ok, Owner Directive (2026-12-27 21:46 KST):** Non-regression on existing daemon steady-state performance metrics is a first-class design constraint and mandatory verification gate (all 9 backend verification gates below).
- **(166)=a:** Preserve the strict 200-row cap in (160), including summary rows. When tagged subtrees alone exceed 200 processes, aggregate overflow within the tagged subtrees into summary rows with explicit child counts and rolled-up resource totals. Set `truncated=true` and report the full process count.
- **(167)=a:** For gate 9, compare closed and open workloads on an isolated Canary build. Model the open panel with authenticated `GET /api/tasks/snapshot` requests every 2s, including processes every 4s. Repeat with the live UI during acceptance of `261227-feat-task-manager-bgal-docked-panel` to preserve landing order under (158).
- **(168)=a:** Fill remaining untagged slots by descending CPU%, using descending RSS on cold samples and ascending PID for ties. This follows the mockup's default CPU order (`app.js#L37`, `#L182-L194`) and keeps snapshot selection independent of each tab's sort.
- **(169) [technical]** Keep selected rows reachable when the parent is absent. Expose the real PPID and treat the row as a display root. Rank null CPU or RSS last for the active sort key so measured zeros remain distinguishable.
- **(170) [technical]** Supplement holder and job roots with OS domain membership for reparented descendants. Without a lock domain, preserve observed process identities and disclose when membership cannot be established.
- **(171) [technical]** Release collector-owned native handles on idle and shutdown. Fence in-flight work so late completions cannot restore released state.
- **(172) [announced]** Verify the six CGO-free release links and both macOS execution targets per the cross-compile and CI constraints. Vet alone misses linker failures.
- **(173) [announced]** Record native timing and fixture timings separately with the host and mode. The Windows baseline in `ai-docs/manuals/performance.md#L143-L156` accounts for file scanning costs.
- **(174) [technical]** Expose per-metric availability and attribution quality. A failed or warming measurement must be distinguishable from a valid zero.
- **(175) [announced]** Fail reproducible steady-state regressions under (163). Report incremental open-panel costs separately under (167).
- **(176) [announced]** Include nullable per-process FD or handle counts per (151), (152) and (157).
- **(177) [technical]** Derive explicit test ceilings from the locked response dimensions and measured allocation baselines to make gates 5 and 6 repeatable.
- **(178) [technical]** Compute Unix session membership for all concurrent jobs from the same process snapshot. One scan keeps process collection independent of the number of domain enumerations.
- **(179) [technical]** Request bounded history with `history=1` on open. Ordinary polls omit series so repeated 2s updates share current samples without retransmitting history.
- **Rejected:**
  - Invoking fencing enumerators per job (178) or sending all history on every tick (179).
  - Dropping selected orphans or converting null sort keys to zero (169), and relying on PPID alone after reparenting (170).
  - Retaining idle native handles or accepting late writes after cleanup (171).
  - Encoding failed samples as measured zeros or treating unavailable attribution as complete (174).
  - Checking response size and allocations without numeric assertions (177).
  - Enabling CGO for OS telemetry or `libproc` — breaks the 6-target `CGO_ENABLED=0` release pipeline (`agents-plugin-tool/scripts/build-release-assets.sh`).
  - Mutating or extending the always-on `wsostelemetry.HostSample` / `SeriesPoint` 24h ring or calling `/api/locks/metrics?scope=modal` — would add permanent always-on sampling cost and trigger remote lock fan-out.
  - Keeping an always-on 60s background ring for per-core CPU/network (`(154)` options `b`/`c`) — adds permanent daemon sampling overhead while no viewer is open.
  - Exposing `cmdline`/`argv` or adding V1 process termination (`(156)` options `b`/`c`) — introduces credential-leak risk and `TrustedWrite`/protection-guardrail scope.
  - Filtering macOS process list to current-user only or retaining `/bin/ps` spawning (`(157)` options `b`/`c`) — hides host processes or violates zero-spawn hygiene.
  - Combining backend and frontend into one monolithic ticket or adding under epic `261216` (`(158)`) — mixes Go OS/API verification with TS/browser work and breaks `261216`'s Tracker/Chat/Mail scope.
  - WebSocket/SSE push transport (`(159)`) — consumes SSE connection slots and requires persistent push subscription state.
  - Unbounded history rings or uncapped process payloads (`(160)`).
  - Dropping excess tagged processes with only an omission count or exceeding the row cap for tagged subtrees (166).
  - Requiring a combined UI build for backend acceptance (167).
  - Ranking untagged processes by RSS on warm samples or using each viewer's current UI sort for server-side selection (168).
  - Single-core `>100%` CPU% scale, remote host fan-out, or adding a separate settings toggle (`(161)`).
  - Including macOS host disk throughput, disk volume capacity, or GPU/VRAM telemetry in V1 — deferred to V2.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for ai-docs/assets/mockups/)
- **Visual reference.** Check the metric surface against `ai-docs/assets/mockups/261227/task-manager-panel/index.html`. The side-by-side capture of the rendered panel against this mockup belongs to `261227-feat-task-manager-bgal-docked-panel` under (158) and (164). The mock data includes `command` (`mock-api.js#L103-L109`, `app.js#L171-L177`), excluded from V1 by (156).
- **Cross-compile (`CGO_ENABLED=0`):** Release builds compile 6 targets (`linux/{amd64,arm64}`, `darwin/{amd64,arm64}`, `windows/{amd64,arm64}`) with `CGO_ENABLED=0` (find via `CGO_ENABLED=0` in `agents-plugin-tool/scripts/build-release-assets.sh`; claim evidence `:62,:75-80`). All OS-specific syscalls/DLL bindings must compile cleanly under `CGO_ENABLED=0` with `*_other.go` fallbacks.
- **Zero-regression & bounded residency.** `ai-docs/manuals/performance.md#L20-L23`, `#L48-L49` and `#L76-L83` require byte and entry bounds, the three-resident-process budget and no full-collection threshold sweeps. Apply the 256 KiB total to new history rings under (160). The existing 17,280 × 24-byte ring is separate (`wsostelemetry/types.go#L61-L65`, `ring.go#L9-L14`). Keep the new collector free of `os/exec` imports and external spawns. Preserve both existing metrics endpoints and their sampling cadences.
- **Security & compatibility (`T0` vs `v0.57.0`):** `/api/tasks/snapshot` is strictly local-viewer only (`wsdashboard/access.go` non-local refusal list, `localViewer` plus the localhost login cookie checked by `localhostAuthenticated`, GET-only, cross-site `Origin` refusal, `Cache-Control: no-store`, never `accessExempt`). Additive route is **T0 (transparent)** against `v0.57.0`.
- **CI OS parity blind spot:** `.github/workflows/ws-mcp-ci.yml` runs Go tests on Ubuntu and Windows only (claim evidence `:136-165`; macOS appears only in the desktop tests job `:583-591`). Darwin `arm64`/`amd64` syscall struct layouts and runtime behavior require mandatory recorded local macOS verification before merge.
- **Test hygiene:** Follow `ai-docs/manuals/testing.md` (`wstestutil.Wait*`, fake clock / `ShortTimeout*`, causal barriers for negative assertions, `//go:build timing` for elapsed latency budgets, `TestWindowsTestStaticGuards` compliance, no Go 1.24-only APIs).
- **Deferred to V2:** macOS host disk throughput (return explicit unsupported capability flag), disk volume capacity, GPU/VRAM telemetry (return explicit unsupported capability flag), remote-host telemetry, `cmdline` exposure, and process termination.

## Prior Art

- `agents-plugin-tool/internal/wsostelemetry/` — existing CGO-free host and self samplers (`HostSample` / `SeriesPoint`, Mach `host_statistics64`, `/proc/stat|meminfo|diskstats`, Windows `GetSystemTimes` / `GlobalMemoryStatusEx` / PDH `PhysicalDisk(_Total)`, self collector `AllocsPerRun` precedent in `self_darwin_test.go#L18-L30`).
- `agents-plugin-tool/internal/cpubudget/sampler_darwin.go#L85-L90` and `wsostelemetry/host_darwin.go#L67-L68`, `self_darwin.go#L97-L98` show `syscall.syscall6` and dynamic imports for `proc_pid_rusage` and `mach_timebase_info`. `wsfs/mutation_acl_darwin.go#L54-L59` uses `syscall.syscall` and `syscall.syscallPtr`.
- `agents-plugin-tool/internal/wsproctree/cutover_darwin.go#L33-L60` enumerates `unix.SysctlKinfoProcSlice("kern.proc.all")`. Its cutover-specific argument inspection (`#L143-L158`) is outside (156). The new collector bypasses the `ps` call in `snapshot_darwin.go#L23`. Existing holder consumers keep their current behavior.
- `agents-plugin-tool/internal/wsdashboard/holders_metrics.go#L84-L143`, `#L161-L184` and `#L241-L260` show `holderTrace.sample`, shared PID exclusions, rooted sampling and reparented child handling. Its PID-only CPU deltas differ from (161).
- `agents-plugin-tool/internal/wsdashboard/daemon_http.go#L168-L185` registers and wraps metrics routes. `access.go#L228-L252` and `#L319-L323` separate non-local denial from loopback peer and Host checks. The guard accepts a localhost login or a screenshot render cookie (`localhost_auth.go#L71-L81`, `daemon_screenshot.go#L147-L170`). Only the login satisfies (162). `localhost_auth.go#L95-L104` exempts loopback self metrics. `lock_metrics.go#L17-L30` shows GET, cross-site, Origin and no-store checks.
- `agents-plugin-tool/internal/wsdashboard/lock_telemetry.go#L113-L135` ingests remote telemetry. Local activity uses `lock_metrics.go#L126-L165` and `wslockview/usage.go`. `wslock/usage.go#L23-L32` supplies a process count without member PIDs. `execjob/hosted_ops.go#L465-L485` exposes in-memory `RunningRows()` and `execjob/hosted.go#L930-L952` distinguishes child PID and lock payload PID. `holderhub/operations_retire.go#L647-L674` returns shared process IDs.
- `agents-plugin-tool/internal/wsdashboard/lock_metrics_sampler.go#L84-L95` owns the local ring. `wsostelemetry/ring.go#L74-L155` provides `WindowStep` and `Window` with downsampling and gaps. The default limit is 720 points. Only CPU and memory percentages and disk rates are stored, without RAM bytes or disk availability (`wsostelemetry/types.go#L49-L67`). `wsdashboard/lock_metrics.go#L65-L75` starts remote work on modal requests.

## Prior Decisions

- 790b648685 (2026-12-27, commit): "Rollback stops HTTP before any store closes and never waits on done channels of loops that start only after publication." — bearing: constrains
- e8d67ba4f7 (2026-12-14, commit): "serveTimed replaces next.ServeHTTP only in accessGuard's authenticated branches (localhost cookie/screenshot auth, LAN query token, LAN cookie)" — bearing: constrains
- c77435f988 (2026-12-10, commit): "The additive HTTP route is T0: existing HTTP routes, MCP tools, stored formats, and old calls remain unchanged." — bearing: supports
- 26cb760d6f (2026-12-09, commit): "Keep exactly one transport owner per configured profile." — bearing: constrains
- 2220a81907 (2026-12-09, commit): "Return 403 to non-local metrics viewers as the locked contract requires, while existing locks and holders 404 behavior and GET cross-site/Origin status codes stay intact." — bearing: supports
- 261227-feat-task-manager-bgal-docked-panel (2026-12-27, Decisions): "Standalone 2-ticket split (`blocked-by: 261227-feat-task-manager-backend-collector-and-api`, `related: 261216-epic-global-panel-drawer-docking`, no new epic)" — bearing: constrains
- 1caa91ad91 (2026-12-27, commit): "Owner confirmed v2 mockup via (152)=a and added a top-priority performance non-regression directive on 2026-12-27 21:46 KST." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | New OS-specific collector files, wsdashboard/daemon_http.go and wsdashboard/access.go |
| scope.surface | cross-module | Dedicated Go collector feeds wsdashboard and the snapshot contract consumed by 261227-feat-task-manager-bgal-docked-panel |
| scope.new_public_symbol | yes | GET /api/tasks/snapshot under (159) and (162) |
| scope.new_type_contract | yes | Phase 1 snapshot JSON with capabilities, history, nullable process metrics, counted summary rows with totals, total_processes and truncated |
| scope.test_surface | new-files | New collector package tests and timing-tagged gates, with wsdashboard/lock_metrics_test.go as the route precedent |
| complexity.reuse_points | confirmed | wsostelemetry/ring.go#L74-L155, wsdashboard/lock_metrics_sampler.go#L84-L95 and wsdashboard/lock_metrics.go#L17-L30 |
| complexity.side_effect_risk | high | OS handles, Mach allocations, shared requests and 30s idle cleanup across concurrent tabs, gates 1–3 and 7 |
| risk.correctness | high | Six OS and architecture combinations, PID reuse, permission failures, full-tree aggregation and host-normalized rates |
| risk.fit | moderate | Local ring backfill must preserve lock sampling and avoid modal fan-out in wsdashboard/lock_metrics.go#L65-L75 |
| risk.test | high | Nine performance gates include native Darwin checks and explicit timing runs outside default CI |
| risk.security_or_contract | high | Host-wide process data requires login, origin checks, no argv and non-local denial under (156) and (162) |

## Phases

### Phase 1: CGO-free V1 Telemetry Collector, Process Tree, Local Snapshot API, and Performance Guard Suite

Build a dedicated, isolated backend collector package and local-viewer dashboard HTTP endpoint (`GET /api/tasks/snapshot`) delivering V1 host metrics and hierarchical process snapshots with zero idle overhead and full zero-regression verification gates.

- **On-demand pull-only collector & lifecycle (`(154)=a`, `(159)=ok`, `(160)=ok`):**
  - Strictly pull-only: allocate no ring buffers, delta caches, or background goroutines at daemon startup or while idle.
  - Enforce a 1s server-side single-flight reuse window across concurrent callers/tabs, and support host-only vs host+process queries (matching the frontend's 2s host / 4s process cadence) so 2s host ticks do not trigger 4s process-tree sweeps.
  - Backfill aggregate host CPU% and RAM% plus Windows/Linux disk rate history from the existing `wsostelemetry` 24h 5s host ring on open with `history=1` without mutating `HostSample`/`SeriesPoint`; accumulate per-core CPU and host network series from open time inside a bounded ring whose total capacity is `<= 256 KiB`.
  - Run a 30s idle-release one-shot timer (injectable fake clock for tests) that clears ephemeral rings and `(PID, start_time)` delta caches back to `nil` after 30s without requests. Release all collector-owned resources, including native handles such as PDH queries, on expiry and on daemon shutdown (`wsdashboard/daemon_runtime.go#L431`). Fence in-flight collections so cleanup is safe and a late result cannot repopulate released state (171).
- **OS samplers (`CGO_ENABLED=0` across Darwin, Linux, Windows + `*_other.go` fallback; `(149)=a`, `(156)=a`, `(157)=a`, `(161)=ok`):**
  - Host aggregate + per-core CPU (Darwin `host_processor_info` + `vm_deallocate`; Linux `/proc/stat` `cpuN` lines; Windows `NtQuerySystemInformation`/PDH), RAM + swap (Darwin `vm.swapusage`; Linux `/proc/meminfo` `SwapTotal`/`SwapFree`; Windows pagefile API without confusing commit limit `TotalPageFile`), host network throughput (Darwin `NET_RT_IFLIST2`; Linux `/proc/net/dev`; Windows `GetIfTable2`), host uptime, Windows/Linux host disk throughput (`MB/s` R/W; Darwin returns explicit unsupported capability flag), and GPU/VRAM marked unsupported for V2.
  - Self daemon metrics augmentation for Task Manager view: thread count and open FD/handle count where supported per OS.
  - Full host process enumeration with zero `os/exec` imports: Darwin uses `sysctl("kern.proc.all")` + `libproc` (`proc_pid_rusage`/`proc_pidinfo`), listing all host processes (PID, PPID, name, state) and returning nullable (`null`) unavailable metrics on cross-user `EPERM` while populating full metrics for current-user and all `ws-mcp`/agent/exec trees; Linux reads `/proc/<pid>`; Windows reads Toolhelp/Win32 process APIs.
  - Omit `cmdline`/`argv` everywhere; provide no terminate/kill/signal routes.
  - Normalize per-process CPU% to total host capacity (`0–100%`) using a `(PID, start_time)` delta cache; report RSS memory, disk I/O throughput (`MB/s` R/W) and per-process FD or handle counts, nullable where unavailable under (151), (152) and (157).
  - Attribute `ws-mcp`, hosted agents, and active `exec` jobs using live holder, shared-process and job identities. For local lock domains, match Unix session membership with process start checks (`wslock/domain_linux.go#L651-L668`, `wslock/domain_darwin.go#L785-L806`) or Windows Job Object members (`wslock/usage_windows.go#L146-L155`). Use read-only membership data. For Unix, classify session IDs once from the collector's single process pass across all jobs (178). The cited fencing helpers perform their own enumeration and retries, so use only their identity checks as reference. Without a domain, trace live ancestry and previously observed `(PID, start_time)` membership for the active job. A descendant reparented before observation may have no provable link. Report degraded attribution when membership evidence or a hook is unavailable (170, 174).
  - Aggregate the full tree before selecting at most 200 rows. Retain `ws-mcp`, hosted agent and `exec` subtrees first. When tagged processes alone exceed 200, fold overflow into counted summary rows within tagged subtrees, including child counts and rolled-up metrics within the same row cap (166). Fill remaining untagged slots by descending CPU% or, on cold samples, descending RSS, sorting nulls last for the selected metric and breaking ties by ascending PID (168, 169). Treat selected rows with missing parents as display roots and retain the real PPID. Return `total_processes` before selection and set `truncated=true` when processes are omitted or folded.
- **Local-viewer HTTP route & JSON contract lock (`(162)=ok`):**
  - Expose `GET /api/tasks/snapshot` registered on `wsdashboard/access.go`'s non-local refusal list (never `accessExempt`), enforcing both `localViewer` and `localhostAuthenticated`, GET-only, cross-site `Origin` refusal, and `Cache-Control: no-store`.
  - With `history=1`, include bounded aggregate backfill and available per-core/network points alongside the current snapshot. After idle release, aggregate history remains available and per-core/network history starts fresh with no points from the expired collector. Without the flag, return only the current snapshot for the requested mode, even after idle release. Select history per request independently of the shared 1s sample (179).
  - Document and test the concrete JSON contract (capabilities object, host metadata, aggregate + per-core time-series, RAM/swap, disk throughput, network throughput, process tree rows with nullable metrics including FD or handle counts, identifiable summary rows with explicit child counts and rolled-up totals, `total_processes`, `truncated`) so `261227-feat-task-manager-bgal-docked-panel` consumes it directly without schema rework. Specify absent-parent and null ordering semantics (169), degraded attribution, and per-metric status for unsupported, warming and failed samples (174). Flag backfilled disk history as lacking validity information where the existing ring cannot distinguish unavailable readings from zero.
- **Verification (`(163)=ok`):**
  - Unit tests across OS parsers/collectors, `(PID, start_time)` PID-reuse protection, `ws-mcp`/agent/exec subtree retention under truncation, and auth/Origin/non-local refusal gates including screenshot-only requests. See `wsdashboard/lock_metrics_test.go#L81-L113` and `#L194-L225` for direct and full-handler guards.
  - Include fixtures for absent parents with preserved PPID, null CPU and RSS versus measured zero, nullable FD/handle counts, unavailable hooks, failed and warming metrics, and ambiguous historical disk zeros. Verify that a grandchild remains tagged after its intermediate shell exits using OS membership, and exercise the no-domain limit (169, 170, 174, 176).
  - Mandatory 9 zero-regression performance gates:
    1. 1h fake-clock no-viewer test asserts 0 collector calls, 0 added goroutines, and `nil` buffers.
    2. `N` concurrent single-flight requests within the 1s reuse window trigger exactly 1 collection. Mix requests of the same mode with and without `history=1`, verify the correct series inclusion per caller, and check fresh history after idle release (179).
    3. Post-30s idle timer (fake clock) releases buffers and delta caches to `nil`. Test idle and shutdown with in-flight work, checking native handle closure and no state resurrection after completion (171).
    4. Static/import test proves the new collector package does not import `os/exec`, and Darwin process collection test passes with empty `PATH`.
    5. Assert total new ring capacity `sum(sizeof(entry) * cap) <= 256 KiB`, a numeric serialized-byte ceiling derived and recorded from the bounded row, string and series sizes of the locked schema and `<= 200` rows on 5,000-process inputs. Check tagged retention at and below 200 tagged processes. Above 200 tagged processes, include summaries in the cap and verify child counts, rolled-up totals without double counting, `total_processes` and `truncated=true` (166). Verify warm CPU order, cold RSS order and ascending PID ties for remaining slots (168).
    6. Use `testing.AllocsPerRun` for host ticks and process passes. Derive and record numeric allocation ceilings from a measured baseline for each fixed fixture and assert them in tests.
    7. 1,000 consecutive collections leave process FD/handle/Mach-port counts flat (no leaks, including `vm_deallocate` on Darwin).
    8. `//go:build timing` latency budget tests (`<= 1ms` host tick, `<= 20ms` p95 at 1,000 processes). Include several concurrent jobs in the 1,000-process fixture and assert one Unix enumeration per process pass (178). Record machine, OS, workload, process count and native versus fixture mode for each run. Report native Windows baseline measurements separately from fixture timings under (173). Run explicitly with `go test -tags timing` for the affected packages (`ai-docs/manuals/testing.md#L321-L335`).
    9. `CGO_ENABLED=0 go vet` on affected packages and `CGO_ENABLED=0 go build ./cmd/ws-mcp` from `agents-plugin-tool/` across all 6 release targets (`linux/{amd64,arm64}`, `darwin/{amd64,arm64}`, `windows/{amd64,arm64}`), recorded local macOS layout and runtime tests for `darwin/arm64` and `darwin/amd64` (native or via Rosetta for amd64), and before/after comparison on an isolated Canary build (167). Measure closed with no snapshot requests and open with authenticated `GET /api/tasks/snapshot` every 2s, requesting `history=1` on open and alternating host+process and host-only requests for a 4s process cadence. Record baseline, RSS, CPU, FDs/handles, goroutines, file I/O and latency under `ai-docs/manuals/performance.md#L143-L156`. Compare the same workload on the baseline and candidate builds. Repeat noisy measurements on the same host and fail any reproducible steady-state regression under (163). Report incremental open-panel costs separately and enforce gates 1–8. Repeat the comparison with the live panel during `261227-feat-task-manager-bgal-docked-panel` acceptance.

### Result (960165c025) - 2026-12-28

Implemented the CGO-free, pull-only `internal/wstasks` collector, attributed process tree and authenticated `GET /api/tasks/snapshot`. See [the V1 wire contract](../../manuals/task-manager-snapshot.md) for the panel. This is an additive T0 change against `v0.57.0` for the 0.57.1 development line (Scenario Sheet row 133). The self and lock metrics handlers, sampling cadences, `HostSample` and `SeriesPoint` are unchanged.

- **(189)** `history=1` reads the local host ring with `Window(now, time.Minute, 12)`. `TestTaskHistoryAggregate` and `TestTaskSnapshotHistoryNativeBuckets` verify the native five-second buckets in the trailing 60 seconds. The HTTP test seeded 84 distinct points and returned exactly the 12 points in that window with original values. It triggered neither 120-second averaging nor remote work. Gaps stay absent. Historical disk zeros can mean unavailable.
- **(162)** Non-local callers get 403. A loopback peer and Host, localhost login, GET and same-origin checks protect the route. Screenshot-only access fails. Responses use `no-store`. The authorized in-process `daemon.curl` GET follows the same local policy as lock metrics. The API omits command lines, process controls and remote collection.
- Each process pass joins live holder and job identities to the same OS snapshot and cached local lock evidence. A missing hook or uncertain membership degrades attribution. The delta cache tracks up to 16,384 PID/start pairs. Display roots preserve PPID and negative summary IDs represent disjoint folded totals. Missing member measurements make those totals partial.
- Darwin uses 64-bit `net.link.generic.ifalldata` counters and `hw.tbfrequency` for process CPU under Rosetta. Windows process I/O includes network and device traffic. The backend matches the mockup's V1 metrics with explicit unsupported capabilities for Darwin host disk and for GPU/VRAM. Visual comparison belongs to the panel ticket.

#### Verification

Focused Go tests ran for `internal/wstasks`, `internal/wslock`, `internal/wslockview`, `internal/wsdashboard`, `cmd/ws-mcp` and the static guards in `internal/wstestutil`. The selection covered `^TestTask`, both lock metrics guard tests, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`. Targeted `-race` passed across the five production packages for the collector, snapshot, domain, attribution and composer tests. No warnings or skips in the selected runs.

1. The one-hour fake-clock idle test saw no sources, timers, buffers or goroutine growth. The closed Canary runs below also exercise daemon startup.
2. Concurrent requests shared one pass within 1s. History inclusion stayed per caller, and host-only polls skipped the process scan.
3. A fake clock covered 30s expiry, delayed timer delivery, slow arming, shutdown and in-flight retirement. The last in-flight request closes the detached source. A later request starts with fresh live history.
4. The static spawn check examined all OS files and local imports. Darwin enumeration passed with an empty PATH.
5. The live ring occupied 64,320 bytes. At 5,000 processes the test kept at most 200 rows, including counted summaries. It covered tagged retention and overflow totals, warm CPU and cold RSS selection, nulls last and PID ties. Host, full and full with history encoded to 3,755, 251,343 and 442,663 bytes against ceilings of 4,096, 272,384 and 466,944 bytes.
6. Over 100 fixture requests, the 16-core host used 19 allocations, 1,000 processes used 48, and 5,000 with folding used 83 against limits of 30, 100 and 200.
7. In 1,000 Darwin passes, FDs and Mach host references stayed flat. Port names rose by 3 on arm64 and 5 on Rosetta amd64. VM grew 64 and 44 KiB respectively, within the leak limits. An additional 10,000 core reads passed the Mach reference and VM checks.
8. `CGO_ENABLED=0 go test -tags timing -count=1 -run '^TestTaskBudget' ./internal/wstasks` measured the following on the Mac below. The fixture used 16 cores, 1,000 processes, eight concurrent jobs and three agents. Both modes checked one enumeration per process pass. Native process counts varied, so only the fixed workload enforces the 20 ms process p95. Host p95 stayed under 1 ms in both modes.

| Darwin target | Fixture host / full p95 µs | Native host / full p95 µs | Native processes |
|---|---|---|---|
| arm64 | 0.6 / 302.2 | 18.1 / 3570.5 | 900 |
| amd64 under Rosetta | 1.0 / 508.2 | 25.8 / 3355.5 | 895–897 |

9. With `CGO_ENABLED=0`, both `go vet` and `go build ./cmd/ws-mcp` passed for Darwin, Linux and Windows on arm64 and amd64. Vet covered the five production packages plus `internal/wsagent`. Both Darwin targets passed runtime and layout tests. Linux and Windows coverage is limited to portable fixtures and cross-compilation. Native Windows runtime and timing on the ThinkPad remain deferred under the overnight local-only directive. The frontend ticket repeats the comparison with a rendered panel.

#### Isolated Canary

Ran four pairs in alternating order on Apple M3 Max (Mac15,9, 16 logical CPUs, macOS 26.6.2 arm64, Go 1.26.2). Each CGO-free `wsdev` daemon used fresh canonical home and cache paths. Compared `a708b0341e85` (SHA-256 prefix `ee47a4dba9d8`) with `960165c025` (`d4927b8b38df`). After startup, each ran for 32s without task requests and 32s with authenticated loopback GETs every 2s, history on open and processes every 4s. The same requests returned 404 on base. Values below average four runs, using per-run medians for RSS, FDs, goroutines and HTTP latency, peak sampled RSS, `proc_pid_rusage` CPU and disk counters, and self-metrics file operations.

| 32s workload | RSS / peak MiB | CPU % of one core | FDs / goroutines | file ops | read / write bytes | self probe ms | full / host ms |
|---|---|---|---|---|---|---|---|
| Base closed | 194.94 / 195.21 | 0.0514 | 64 / 92 | 3 | 0 / 9453568 | 0.407 | — |
| Candidate closed | 198.01 / 198.27 | 0.0529 | 64 / 92 | 3 | 6144 / 9453568 | 0.433 | — |
| Base open (404) | 195.83 / 195.98 | 0.0396 | 64 / 91 | 16 | 0 / 45056 | 0.248 | 0.349 / 0.357 |
| Candidate open (902–935 processes) | 203.14 / 205.06 | 0.1564 | 64 / 91 | 16 | 0 / 45056 | 0.278 | 3.896 / 0.520 |

No reproducible closed regression surfaced across the pairs. Candidate closed RSS was lower in three of four pairs, with a 16.59 MiB increase in the other. CPU and self latency differences changed sign on reversal. File operations matched throughout, with 0–16 KiB of closed physical reads on candidate. Median startup was 359 ms on base and 366 ms on candidate, including a 2,857 ms first candidate launch followed by 327–376 ms. Startup reads ranged from 0 to 135,168 bytes on base and 0 to 8,192 on candidate. The candidate's open workload added 5.13 MiB and 0.104 CPU percentage points over its closed workload. First open averaged 3.77 ms.

#### Review

Four large reviewers covered `a708b0341e85..317db76bb9`. The fit reviewer identified a failing `TestCommonCodeHasNoHarnessNameBranch`. Reproduced and fixed in `960165c025` with an exact persisted-name entry under (1881) and a fixture for older holders. The same repair excludes exited child PIDs, bounds Windows test waits and verifies authenticated in-process GETs. Fresh fit and correctness reviewers cleared `317db76bb9..960165c025` after focused checks, race tests, the static guards and all six vet and link checks passed again. The unchanged collector timing and leak checks above carry forward.

Minor follow-ups deferred by the lead include filtering Windows membership queries to relevant cached attempts, a populated projector integration fixture, a daemon-start idle assertion and two additional file citations in row 133.
