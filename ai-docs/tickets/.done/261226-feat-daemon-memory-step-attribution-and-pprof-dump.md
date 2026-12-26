---
title: 데몬 메모리 스텝 귀속 관측성(GC·할당 이력 및 프로파일링 시 자동 힙 덤프)
related:
  261226-refactor-rationale-corpus-cache-idle-expiry-and-singleflight: companion memory ticket (Ticket A); owns rationale_corpus counters in /api/self/metrics
  261226-bug-audit-call-archive-scan-and-latency-observability: owns HTTP serverLatencyEntry and latencyWriter extensions (9242); keep Ticket D orthogonal to latency_log_middleware.go
  261225-feat-self-metrics-runtime-heap-gc-breakdown: its (7972) kept selfEntry at 72 bytes and the series unchanged; (9495) supersedes that part
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f441ae8e9864d859
sage-review-completeness-reviewed: f441ae8e9864d859
promoted: 2026-12-26
completed: 2026-12-26
---

# Make Future Daemon Memory Steps Attributable via GC/Alloc History and Opt-In Heap Dumps

## Background

During the 2026-12-26 Home Mac canary #89/#90 diagnosis, a +651 MiB RSS step at 12:17Z (leaving ~200 MiB live) could not be attributed. Three gaps caused this. Paths below are relative to `agents-plugin-tool/`; line numbers are evidence at the drafting HEAD, so locate code by symbol.

1. **Metrics history is too thin.** `selfEntry` (`internal/wsostelemetry/self_ring.go:10-15`) and `SelfSeriesPoint` (`internal/wsostelemetry/self.go:111-128`) keep only `rss_bytes` and `heap_alloc_bytes`, at a 5 s cadence in a 17,280-bucket 24 h ring (`RingBucket`, `RingCapacity` in `internal/wsostelemetry/types.go`). Downsampling averages both, which blurs a sudden spike. `gc_heap_goal_bytes` is current-only (`selfMetricsCurrent`, `internal/wsdashboard/self_metrics.go:106-140`). Live bytes after GC (`/gc/heap/live:bytes`) and cumulative allocated bytes (`/gc/heap/allocs:bytes`) are not collected (`runtimeSampleNames`, `internal/wsostelemetry/self_runtime.go:27-45`).
2. **No profile survives a step.** Even with profiling on (`WS_MCP_DASHBOARD_PPROF`, `internal/wsdashboard/pprof_route.go:17,40-46`, `cmd/ws-mcp/dashboard.go:487`), nothing saves a heap profile when RSS jumps, so the evidence is gone before a manual `dev.py pprof` pull.
3. **No call context.** Nothing records which MCP tool calls overlapped the step.

## Decisions

- **(9495) Extend the STW-free metrics and the ring history.** Keep using `runtime/metrics` only.
  - Collect `/gc/heap/live:bytes` and `/gc/heap/allocs:bytes`. Both exist as `KindUint64` in the pinned Go 1.23.12 toolchain; an unsupported metric reads 0, as today (`RuntimeStats.u64`).
  - Expose `gc_heap_live_bytes` and `alloc_bytes_total` in `selfMetricsCurrent`.
  - Add `gc_heap_goal_bytes`, `gc_heap_live_bytes`, `alloc_bytes_delta` and `rss_max_bytes` to `SelfSeriesPoint`.
  - `selfEntry` gains three `uint64` slots (goal, live, alloc delta): 72 to 96 bytes, +414,720 bytes over the full ring. `rss_max_bytes` needs no slot: `Window` takes the maximum of the members' stored `rss`, the way it already derives `CPUPctMax`.
  - Downsampling: goal and live average like `heap_alloc_bytes`; `alloc_bytes_delta` sums like the audit deltas, including the same-bucket accumulation in `PutWithRuntime`; `rss_max_bytes` is the peak.
  - `alloc_bytes_delta` is computed in `SelfDeltas.Next` with the guarded `selfDelta`. It is 0 when either reading of the metric is 0.
  - This supersedes the part of `261225-feat-self-metrics-runtime-heap-gc-breakdown` (7972) that kept `selfEntry` at 72 bytes and left `series` unchanged. That ticket needed only a current snapshot; attributing a past step needs history, and the added footprint is about 405 KiB. The rest of (7972), including `latestRuntime` and `LatestWithRuntime`, stays.
- **(9496) Automatic capture runs only when `DaemonOptions.Pprof` is true.** When it is false (the default), start no writer goroutine, build no detector, and create no directory or file. `TestSelfMetricsRunZeroFileIOAndNilAudit` (`internal/wsdashboard/self_metrics_test.go`) passes untouched.
- **(9497) RSS step detector.** It runs in `selfMetricsManager.run` after `SelfSampler.Sample` returns, so `SelfSampler.mu` is already released.
  - Skip a sample when `ok` is false, `RSSBytes == 0` (a failed read) or `Capabilities().RSS` is false.
  - Trigger when the latest RSS exceeds the minimum of the previous three valid samples (a 15 s span) by more than 200 MiB. Drop window samples older than 30 s, so a host sleep is not compared across.
  - After an accepted step capture, a 5-minute cooldown applies to further step triggers. An accepted baseline or follow-up does not start it. The handoff to the writer never blocks; if the writer is busy the capture is dropped and the cooldown does not start, so the detector can trigger again on the next tick while a pre-step sample is still in the window.
  - Count dropped step triggers. The next capture's sidecar records the count as `dropped_triggers`, and the writer goroutine logs it. A missed step must not look like no step.
  - When several captures are due on one tick, offer them in the order step, follow-up, baseline.
  - `SelfSample` carries no GC data. Read GC cycles, goal, live and alloc totals through `SelfSampler.LatestWithRuntime()` on the same tick.
- **(9502) Heap profile timing.** A Go heap profile is not live: it shows the state as of a completed GC and may be up to two GC cycles old (`runtime.MemProfile` documentation). A background GC publishes, at its mark termination, the snapshot of the previous mark termination. Only an explicit `runtime.GC()` publishes the current one early (`mProf_PostSweep`, called only from `runtime/mgc.go:534` in Go 1.23.12). Timing corrected by (8505).
  - The dump taken at the trigger can therefore predate the step. It is still useful as the closest "before" picture.
  - Each accepted step capture arms one follow-up. Per (8505), the follow-up runs on the first sample tick where `gc_cycles_total` is at least the trigger's count plus 2. An idle daemon runs a forced GC about every 2 minutes, so this can be about 4 minutes after the step; a pending follow-up has no time limit. It is exempt from the cooldown and stays armed until the writer accepts it or the daemon stops. Only one follow-up is armed at a time: a newer accepted step replaces it, because a profile taken after the newer step also covers the earlier one.
  - The sidecar records the GC cycle count at the trigger and at the capture, so a reader can judge how fresh the profile is.
  - Never call `runtime.GC()`. Rejected (8505): capturing one tick after the first GC advance, the original rule. A 100 MiB burst allocated between two GCs showed as 0, 0 and 100 MiB at 0, 1 and 2 GCs after the trigger, on go1.23.12 and go1.26.2, so that profile would silently miss the step.
- **(9503) Baseline cadence.** The same writer saves a baseline 5 minutes after the manager starts and every 60 minutes after that, judged on sample timestamps with no extra timer. If the writer is busy, the baseline stays due and is offered again on the next tick; the 60-minute schedule does not shift. `go tool pprof -base <baseline> <step>` compares the two, but only when both come from the same daemon process. `profiles/` outlives a restart, so the sidecar identifies the process (9498). Rejected: a baseline at the first sample, which would capture startup hydration and add file writes to every short-lived profiling test.
- **(9504) Storage.** The profiles are regenerable diagnostics, not a recovery store.
  - Write under `profiles/` in the daemon's own state directory (`d.dir`, from `DaemonOptions.Dir`). It equals `wsdashboard.Dir("")` in production, and tests get their isolated directory.
  - Create the directory at `0700` on the first write. Write each file as a restricted temporary file and rename it, reusing the sequence in `writePrivateFileWithRestrict` (`internal/wsdashboard/endpoint.go:113-141`), which also covers Windows. Use `pprof.Lookup("heap").WriteTo(f, 0)`; a non-zero debug level would call `runtime.ReadMemStats`.
  - A capture is one profile plus its `.meta.json` sidecar. The pair is counted and deleted together.
  - After every write, prune oldest first to at most 12 step and follow-up captures, at most 4 baselines, and 64 MiB in total. The byte cap never removes the capture just written or the newest baseline. Pruning touches only names this writer creates, including its own leftover temporary files.
  - One dedicated goroutine does all of this. It is joined at shutdown as part of `selfMetrics.done` (`internal/wsdashboard/daemon_runtime.go:475-478`). A write error is logged and does not affect sampling.
- **(9498) Credential hygiene.** A heap profile holds Go symbols, source file and line, and allocation counts and bytes. It never holds object contents, cookies, tokens or payloads. No code under `cmd/` or `internal/` sets pprof labels (`pprof.Do`, `Labels`, `SetGoroutineLabels`). The sidecar contains only the daemon's PID, start time, version and build time, the capture and trigger timestamps, the capture reason, `dropped_triggers`, RSS window and delta, GC cycles, goal, live and alloc totals, and the call summaries of (9499). It never contains arguments, file contents, URLs, query strings, headers, cookies, environment variables, session keys or raw client strings. Files stay in the local cache.
- **(9499) MCP call attribution, with per-call allocated bytes omitted.**
  - *Allocated bytes per call are omitted.* Go has no per-goroutine allocation counter. `runtime.ReadMemStats` is process-wide and stops the world. `/gc/heap/allocs:bytes` is also process-wide, so it would mix concurrent calls, and reading it on every call adds cost before the call is known to be large. A misleading number is worse than none.
  - *HTTP routes are untouched.* `internal/wsdashboard/latency_log_middleware.go` already records slow routes, and `261226-bug-audit-call-archive-scan-and-latency-observability` (9242) owns extending it.
  - *Tracked point.* Wrap only the outer `callTool` (`internal/mcp/server_dispatch.go:16-18`). Inner `ws/do` and `ws/call` re-entries go through `callToolInternal` and are not tracked, so such work appears under its outer tool name.
  - *Cost.* With no tracker the path is one nil check, with no allocation and no lock.
  - *Contents.* An in-flight table (`tool_name`, `start_unix_ms`, `req_bytes`) and a fixed ring of 64 completed calls that took at least 1 s or returned at least 1 MiB (adding `end_unix_ms`, `resp_bytes`). An entry leaves the in-flight table by `defer`, so a panicking handler does not leak one.
  - *Known limit.* A call that starts and ends between two samples, takes under 1 s and returns under 1 MiB is not recorded, and Code Mode work appears only as `do`. Inner `ws/do` calls already reach the audit log (`internal/mcp/do_tool.go:683-716`), so a reader correlates the sidecar timestamps with it. An empty call list does not prove that no call ran.
  - Rejected: sending every call to `debugRing` in `internal/mcp/process_env.go`, which allocates a map per event.
- **(9505) Tracker wiring and field meaning.**
  - `internal/mcp` imports `internal/wsdashboard`, so the dashboard cannot import the tracker. `cmd/ws-mcp/dashboard.go` creates one tracker per daemon only when profiling is on. It passes the tracker to hosted servers through `mcp.ServerOptions`, in both `proxyHost.mcpOptions` (`cmd/ws-mcp/proxy.go:815`) and `hostedCLI.serverOptions` (`cmd/ws-mcp/hosted_cli.go`), and passes a snapshot function to `wsdashboard.DaemonOptions`.
  - `tool_name` is the canonical name of a registered tool, or the constant `unknown`. The name in a request is client text and is never copied as is.
  - The canonical name is known only inside `callToolInternal`, after `req.Params` is decoded and aliases are mapped (`internal/mcp/server_dispatch.go:155-172`). `callTool` therefore passes a tracker handle in `dispatchOptions`. The handle starts as `unknown` and is filled in once, after the name is confirmed as registered. A `ws/call` re-entry reuses the same `opts` (`internal/mcp/server_dispatch.go:266`), so it must not overwrite the name. Rejected: decoding `req.Params` a second time in the wrapper, which costs more on large arguments.
  - `req_bytes` is `len(req.Params)`. `resp_bytes` is the summed length of the text and image data in the in-memory result. It is not the wire size: the response is encoded only after `callTool` returns (`internal/mcp/server.go:508`), and encoding it twice would allocate the very memory being measured.
  - Every capture, including baselines and follow-ups, carries its own call snapshot. It is taken when the capture is offered to the writer (for a step, when the detector fires), not when the file is written. A follow-up's sidecar also carries the trigger timestamp of its step, which links the two.
- **(9500) Compatibility tier T0, with scenario row 118.** The change adds JSON fields to the loopback-only `GET /api/self/metrics` and writes opt-in local cache files that no other version reads. The route itself shipped in `v0.56.2`, so this is an additive change to a released surface. Row 106 recorded the previous additive fields on the same route; row 118 records these, marked *Unreleased as of `v0.56.2`*. Row 106 says `series` keys are unchanged and `selfEntry` stays 72 bytes, so row 118 states that it changes both.
- **(9501) Deterministic verification.** Use injectable clock, profile-writer and directory seams, with no real sleeps. The checks are listed in Phase 1.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Never call `runtime.ReadMemStats` or `runtime.GC()` in production metrics or detector paths.
- `RuntimeStats.Read` and `SelfSampler.Sample` keep zero allocations per call.
- Keep all file I/O off `SelfSampler.Sample`, `SelfSampler.mu` and the sampling goroutine.
- Do not modify `internal/wsdashboard/latency_log_middleware.go` or `serverLatencyEntry`, and do not add rationale corpus counters here (Ticket A owns them).
- Ticket A also edits `internal/wsdashboard/self_metrics.go` and the key assertions in `self_metrics_test.go`. The changes are independent; whichever lands second keeps both key sets.
- Use targeted `go test -race -run '^...'` on the touched `wsostelemetry`, `wsdashboard`, `mcp` and `cmd/ws-mcp` tests. Do not run a full-package `-race` on `internal/mcp` or `internal/wsdashboard` without lead approval; run approved heavy jobs on `wsl-build`.
- Out of scope: a dashboard chart for the new fields, a route or `dev.py` command that lists or downloads the saved profiles, and any GOGC or GOMEMLIMIT change.

## Prior Decisions

- 261225-feat-self-metrics-runtime-heap-gc-breakdown (2026-12-25, Decisions (7972)): "Widening `selfEntry` beyond 72 bytes (violates the size pin and increases 24-hour ring footprint across all buckets)" — bearing: contradiction-candidate
- 261225-feat-self-metrics-runtime-heap-gc-breakdown (2026-12-25, Decisions (7970)): "`runtime.ReadMemStats` (triggers a stop-the-world pause on every 5s tick)" — bearing: supports
- 52021d9e38 (2026-12-26, commit): "SelfRuntime grows by 10 fields but lives once per ring (selfEntry stays 72 B); zero-alloc Read preserved." — bearing: constrains
- 52021d9e38 (2026-12-26, commit): "Release-compat row 106, T0 (9182); 105 belongs to 261213." — bearing: supports
- 7bf917f00d (2026-12-10, commit): "downsampling averages rates/gauges, keeps *_max peaks, sums audit deltas." — bearing: supports
- c77435f988 (2026-12-10, commit): "Reuse SelfSampler and the lock-metrics clock seam to avoid new storage, per-query sampling, and per-tick file-map allocations." — bearing: constrains
- 8466bde780 (2026-11-10, commit): "Set in StartDaemon only when opts.Pprof is on, beside the existing route opt-in, so the default daemon pays nothing." — bearing: supports
- a4ef8668b9 (2026-12-04, commit): "Use one authoritative dispatch pipeline with a side-effect-free preflight mode rather than copying a script-specific subset of security gates." — bearing: constrains

The first entry is reversed on purpose; (9495) states the supersession.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsostelemetry self_runtime.go, self_ring.go, self_deltas.go, self.go; internal/wsdashboard self_metrics.go, daemon.go, daemon_start.go; internal/mcp server_dispatch.go, process_env.go; cmd/ws-mcp dashboard.go, proxy.go, hosted_cli.go |
| scope.surface | cross-module | wsostelemetry sampler consumed by wsdashboard; tracker crosses mcp, cmd/ws-mcp and wsdashboard |
| scope.new_public_symbol | yes | new SelfRuntime, SelfSample and SelfSeriesPoint fields; new ServerOptions and DaemonOptions fields |
| scope.new_type_contract | yes | additive JSON on /api/self/metrics current and series; sidecar JSON |
| scope.test_surface | new-files | detector, writer and tracker tests; existing wsostelemetry/self_core_test.go and wsdashboard/self_metrics_test.go change |
| complexity.reuse_points | confirmed | runtimeSampleNames, selfDelta, LatestWithRuntime, writePrivateFileWithRestrict, lockMetricsClock, doContentBlocks |
| complexity.side_effect_risk | moderate | wraps every outer MCP tool call and adds a goroutine to daemon shutdown |
| risk.correctness | moderate | profile staleness, cooldown and prune ordering can each lose the evidence |
| risk.fit | moderate | extends the sampler loop and adds one callback across packages |
| risk.test | moderate | fake clock and writer seams plus causal barriers for the single-flight handoff |
| risk.security_or_contract | moderate | local profile files and sidecar privacy; additive HTTP fields on a released route |

## Phases

### Phase 1: GC/Alloc Metrics History, Profiling-Gated Auto Heap Dump, and Lightweight MCP Attribution

1. **Metrics.** Extend `internal/wsostelemetry` (`self_runtime.go`, `self_deltas.go`, `self_ring.go`, `self.go`) and `internal/wsdashboard/self_metrics.go` per (9495).
2. **Capture.** Add the detector, the follow-up, the baseline cadence and the single writer goroutine per (9496), (9497), (9502), (9503) and (9504), built only when `DaemonOptions.Pprof` is true.
3. **Attribution.** Add the call tracker and its wiring per (9499) and (9505), and write its snapshot into the sidecar per (9498).
4. **Documentation.** Add scenario row 118 to `ai-docs/manuals/release-compatibility.md` (9500). Extend the `WS_MCP_DASHBOARD_PPROF` entry in `ai-docs/manuals/ws-mcp.md` with the automatic profiles, their location and their caps, the rule that `-base` pairs profiles of one process only, and the attribution limit in (9499).

Verification:
- **Metrics:** new fields in `current` and `series`; the exact key assertions in `TestSelfMetricsSchemaAndHead`; the size pin in `TestSelfRingRuntime` and `TestSelfRing` moves from 72 to 96; the sample-count and all-unknown checks in `TestSelfRuntime` still pass; a one-bucket RSS spike survives 1 h and 24 h downsampling in `rss_max_bytes`; `alloc_bytes_delta` sums across merged and same-bucket samples.
- **Profiling off:** no goroutine, directory or file, with `TestSelfMetricsRunZeroFileIOAndNilAudit` untouched.
- **Detector:** a rise above 200 MiB within 15 s triggers; a slower rise, a zero-RSS sample and a jump across a long sample gap do not; the cooldown holds; a baseline or follow-up does not start it; a dropped handoff does not start it and appears as `dropped_triggers` in the next sidecar; a step and a baseline due on the same tick save the step first.
- **Follow-up:** it does not run at 0 or 1 GC cycles after the trigger, runs once at 2 (8505), and stays armed while the writer is busy; a newer accepted step replaces an armed one.
- **Writer:** baseline at 5 and 65 minutes on the fake clock; a refused baseline is retried on the next tick; the sidecar carries the process identity; count and byte pruning keep the newest baseline and the new capture; pairs are removed together; foreign files are untouched; `0700` and `0600` on Unix; shutdown during a write joins cleanly.
- **Tracker:** the nil path allocates nothing (`testing.AllocsPerRun`); a panicking handler leaves no in-flight entry; an unregistered tool name is stored as `unknown`; a `ws/call` keeps its outer name; a sidecar built from calls with secret-looking names and arguments contains none of that text.
- **Race:** targeted `-race` runs over the detector, writer and tracker tests.
- **Live check** with `WS_MCP_DASHBOARD_PPROF=1`: the baseline appears with the expected permissions, `/api/self/metrics` shows the new fields, and `go tool pprof` reads the file.

### Result (98fe649c89) - 2026-12-26

Landed in `145ad1a1fa`, `7fc72899eb`, `315688d44a`, `c47e37b54d`, `6965bd340c`, `7166fa76eb`, `74c608dbc4` and `355ce96140`; `98fe649c89` integrates develop `9b330261a4`.

- **Metrics:** `/api/self/metrics` keeps GC count, allocation delta and bucket RSS peak in history, next to the rationale cache counters from develop.
- **Capture:** with `WS_MCP_DASHBOARD_PPROF=1` the daemon writes a baseline, a step and a follow-up heap profile, each with a JSON sidecar, through one writer goroutine. With profiling off it creates no goroutine, directory or file.
- **Attribution:** the sidecar lists in-flight and recent MCP calls by registered tool name, times and sizes only.
- **Documentation:** scenario row 118 and the Automatic Heap Profiles section in `ws-mcp.md`.

Decision: the follow-up runs at the second GC after the trigger (8505). A 100 MiB burst showed 0, 0 and 100 MiB in the heap profile at trigger +0, +1 and +2 GCs on go1.23.12 and go1.26.2.

Verification:
- Targeted `-race` on `98fe649c89` over `wsostelemetry`, `wsdashboard`, `mcp` and `cmd/ws-mcp`: pass, no skips. Compat tests in `internal/mcp` and the test guards in `wstestutil`: pass. `go vet` for the host and for Windows: clean.
- Live check on an isolated daemon before the merge: a 2 s `do` script raised RSS by 230 MiB, the step was saved within one sample and its sidecar listed the `do` call. At `7166fa76eb` the step was at GC 22 and the follow-up at GC 24; the profile attributed 86% of allocated bytes to `goja.allocByteSlice`. Directory `0700`, files `0600`.
- Review: four lenses on `7166fa76eb`, a second round on the repairs and a check of the merge, all clean.

Known limits:
- Only RSS growth triggers a step, so a burst that reuses resident memory is visible in `alloc_bytes_delta` but saves no profile.
- After a large backward wall-clock change, the follow-up can be late, a new capture can be pruned early and baselines pause until the old due time.
- The on/off wiring in `cmd/ws-mcp/dashboard.go` is covered by the live check only.
