---
title: /api/self/metrics current 스냅샷에 Go 런타임 힙·GC 세부 지표 추가 (#479)
related:
  261225-bug-darwin-wslock-sysctl-churn-and-canary-heap-diagnosis: canary heap observability follow-up
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 755130f90403cd31
sage-review-completeness-reviewed: 755130f90403cd31
completed: 2026-12-25
---

# Add compact Go runtime heap and GC breakdown to `/api/self/metrics` `current` snapshot (#479)

## Background

During Home Canary #79/#81 heap diagnosis (`261225-bug-darwin-wslock-sysctl-churn-and-canary-heap-diagnosis`), `/api/self/metrics` exposed only `heap_alloc_bytes` (`/memory/classes/heap/objects:bytes`) and `goroutines` (`/sched/goroutines:goroutines`) in its `current` snapshot (`agents-plugin-tool/internal/wsostelemetry/self_runtime.go:8-21`, `agents-plugin-tool/internal/wsdashboard/self_metrics.go:106-124`). When daemon RSS (~2.5 GiB) and `phys_footprint` (~1.9 GiB) exceeded `HeapAlloc` (~865 MB), canary probes could not distinguish live heap objects from span fragmentation (`unused`), retained unscavenged arenas (`free`), `MADV_FREE`-released spans (`released`), goroutine stack heap (`stacks`), or GC target/activity (`goal`, `cycles`) without resorting to `pprof` or OS-level tools.

The daemon already uses stop-the-world-free `runtime/metrics` (`agents-plugin-tool/internal/wsostelemetry/self_runtime.go:3-21`), and Go 1.23.12 (`agents-plugin-tool/go.mod:3-4`) exposes all required heap-class and GC counters as `metrics.KindUint64`. Extending the `current` snapshot with a compact runtime heap/GC breakdown—while keeping the 72-byte 24-hour ring buffer layout untouched—gives every canary and local probe zero-STW, zero-allocation visibility into Go arena residency with strict T0 additive compatibility.

## Decisions

- **(7969) [announced] Scope and T0 compatibility tier:** Extend `/api/self/metrics` `current` JSON object with 6 additive `uint64` fields only. Preserve all existing `root` (8 keys), `capabilities` (7 keys), `current` (17 existing keys), `totals` (5 keys), `subsystems` (3 keys), `top_file_io_sites` (2 keys), and `series` (16 keys) fields, types, units, route (`/api/self/metrics`), and localhost-auth behavior unchanged.
  - **Compatibility Tier: T0 (transparent)** (`ai-docs/manuals/release-compatibility.md:53-72`).
  - *Writer:* new `ws-mcp` daemon (`agents-plugin-tool/internal/wsdashboard/self_metrics.go:106-124,186-215`) emits 6 additive `uint64` keys on `current` in its read-only HTTP JSON response; zero on-disk persistence or 24-hour ring layout changes.
  - *Reader:* existing consumers (`scripts/live-session-probe.mjs:142-143,191-206`, Go `encoding/json` without `DisallowUnknownFields`, curl/jq probes) ignore unknown JSON object members and continue working normally; new readers querying an older daemon see absent keys decode as zero/undefined. No recovery or migration step is needed, and no `release-compatibility.md` scenario row is required.
- **(7970) [technical] STW-free `runtime/metrics` collection inside `RuntimeStats`:** Extend `wsostelemetry.RuntimeStats` (`self_runtime.go:5-21`) to preallocate all 8 `metrics.Sample` entries in `NewRuntimeStats()` and read them in a single `metrics.Read(r.samples)` call with zero heap allocations (`testing.AllocsPerRun == 0`) and zero-on-non-`KindUint64` fallback (preserving unknown-metric safety).
  - *Rejected:* `runtime.ReadMemStats` (triggers a stop-the-world pause on every 5s tick); reading `runtime/metrics` directly inside the HTTP handler (`RuntimeStats` is documented not safe for concurrent use, and handler-time reads would skew against the sampled `current.ts_ms` tick).
- **(7971) [technical] Exact 6 additive fields and `runtime/metrics` mapping:**
  - Read these 8 `KindUint64` `runtime/metrics` keys in `RuntimeStats`:
    - `/memory/classes/heap/objects:bytes` (existing -> `HeapAllocBytes` / `heap_alloc_bytes`)
    - `/memory/classes/heap/unused:bytes`
    - `/memory/classes/heap/free:bytes`
    - `/memory/classes/heap/released:bytes`
    - `/memory/classes/heap/stacks:bytes`
    - `/gc/heap/goal:bytes`
    - `/gc/cycles/total:gc-cycles`
    - `/sched/goroutines:goroutines` (existing -> `Goroutines` / `goroutines`)
  - Populate `SelfRuntime` and `selfMetricsCurrent` with exact arithmetic:
    - `HeapInuseBytes` (`heap_inuse_bytes`) = `objects + unused`
    - `HeapIdleBytes` (`heap_idle_bytes`) = `free + released` (matching Go runtime `runtime/mstats.go:530-531`)
    - `HeapReleasedBytes` (`heap_released_bytes`) = `released`
    - `HeapStacksBytes` (`heap_stacks_bytes`) = `stacks`
    - `GCHeapGoalBytes` (`gc_heap_goal_bytes`) = `goal`
    - `GCCyclesTotal` (`gc_cycles_total`) = `cycles`
  - Missing or non-`KindUint64` samples contribute `0` to their respective fields/sums without error.
  - *Rejected:* Exposing `heap_unused_bytes` and `heap_free_bytes` separately as redundant duplicates (both remain exactly recoverable via `heap_inuse_bytes - heap_alloc_bytes` and `heap_idle_bytes - heap_released_bytes`); naming `/memory/classes/heap/stacks:bytes` `stack_inuse_bytes` (which in `MemStats` includes non-heap OS stacks).
- **(7972) [technical] Preserve 72-byte `selfEntry` 24-hour ring layout via atomic single latest-runtime field on `SelfRing`:** Keep `selfEntry` (`self_ring.go:9-15`) strictly at 72 bytes (`unsafe.Sizeof(selfEntry{}) == 72` pinned at `self_core_test.go:61-63`) and leave the 24-hour `[]selfEntry` array and `series` points completely unchanged. Store a single `latestRuntime SelfRuntime` value (one struct per `SelfRing` instance, not per ring slot) inside `SelfRing`, protected by `SelfRing.mu`:
  - Add `SelfRing.PutWithRuntime(sample SelfSample, rt SelfRuntime)` (existing `SelfRing.Put(sample)` delegates to `PutWithRuntime(sample, SelfRuntime{HeapAllocBytes: sample.HeapAllocBytes, Goroutines: sample.Goroutines})`).
  - Add `SelfRing.LatestWithRuntime() (SelfSample, SelfRuntime, bool)` reading both values under a single `SelfRing.mu.RLock()` (existing `SelfRing.Latest() (SelfSample, bool)` remains unchanged).
  - Update `SelfSampler.Sample()` (`self_sampler.go:35-52`) to call `s.ring.PutWithRuntime(sample, rt)` with the exact `rt` read on that tick, and add `SelfSampler.LatestWithRuntime() (SelfSample, SelfRuntime, bool)` delegating to `s.ring.LatestWithRuntime()`.
  - Lock ordering remains strictly `SelfSampler.mu` -> `SelfRing.mu.Lock()` on write and `SelfRing.mu.RLock()` on read; zero heap allocations on `Sample()` and `LatestWithRuntime()`.
  - *Rejected:* Widening `selfEntry` beyond 72 bytes (violates the size pin and increases 24-hour ring footprint across all buckets); storing `latestRuntime` under a separate lock/atomic on `SelfSampler` (risks cross-tick skew where `current.heap_alloc_bytes` and `current.heap_inuse_bytes` come from different ticks).
- **(7973) [technical] Cold-endpoint and same-bucket semantics:** Before the first post-baseline sample (`written == false`, including after the initial baseline tick when `SelfDeltas.Next` returns `ok == false`), `LatestWithRuntime()` returns `(SelfSample{}, SelfRuntime{}, false)`, so cold `/api/self/metrics` continues returning `ts_ms == 0` and zero values for all sample-derived fields (including the 6 new fields) while preserving live `totals`, `top_file_io_sites`, and `subsystems`. When `PutWithRuntime` accumulates within the same 5-second bucket, `latestRuntime` updates to the newest sample's `rt` alongside existing latest-gauge semantics.
- **(7976) [technical] `latestRuntime` write/read guards mirror `newest` semantics (auto-confirmed from design review):** `PutWithRuntime` writes `latestRuntime` only when the sample's bucket `idx >= r.newest` or on the first write (`!r.written`); the stale-idx early return (`self_ring.go:58-60`) and out-of-order in-capacity samples (`idx < r.newest`, stored in their slot without advancing `newest`, `self_ring.go:61-70`) leave `latestRuntime` untouched. `LatestWithRuntime` reuses `Latest()`'s guards (`!r.written` or `entries[slot(newest)].idx != newest`, `self_ring.go:78-84`) and returns `(SelfSample{}, SelfRuntime{}, false)` in both cases, so a stale `rt` is never paired with a different bucket's `SelfSample`.
  - *Rejected:* Writing `latestRuntime` on every `PutWithRuntime` call (an out-of-order sample would pair `Latest()`'s newest-bucket `SelfSample` with an older tick's runtime — the cross-tick skew (7972) rejects).
- **(7974) [announced] Test updates and verification contract:** Update the strict `current` key-set assertion in `agents-plugin-tool/internal/wsdashboard/self_metrics_test.go` from 17 to 23 keys (keeping `root`, `capabilities`, `totals`, `subsystems`, `top_file_io_sites`, and `series` exact key-set assertions unchanged); update unkeyed `SelfRuntime{88, 7}` literals in `agents-plugin-tool/internal/wsostelemetry/self_core_test.go` to keyed literals; ensure `TestSelfRuntime` exercises unknown-metric fallback across all 8 preallocated samples with `AllocsPerRun == 0`; add coverage for arithmetic invariants, 72-byte `selfEntry` pin, cold zero values, and concurrent `Sample`/`LatestWithRuntime` under `-race`.
- **(7975) [announced] Placement:** Standalone actionable `feat` ticket (`261225-feat-self-metrics-runtime-heap-gc-breakdown`) promoted to `ready/` for queued `/lead-run`.

## Constraints

- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/) — zero STW pauses, zero per-tick allocations in `RuntimeStats.Read()` / `SelfSampler.Sample()`, fixed 72-byte 24-hour ring `selfEntry` untouched.
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/) — strict T0 additive JSON fields on `/api/self/metrics` `current` only; no existing key/type/unit/route/auth change; no persisted schema change.
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/) — unified test wait criteria; no new `time.Sleep`/raw timers; OS/CI-parity static guards.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/) — no repo-specific assumptions in shipped binaries or telemetry strings.
- **Out of scope:** Adding the 6 new heap/GC fields to the 24-hour `series` ring, adding dashboard UI charts for `/api/self/metrics`, modifying `scripts/live-session-probe.mjs`, or modifying `BoardDB` memory residency (tracked separately).

## API / Type Sketches

### `agents-plugin-tool/internal/wsostelemetry/self.go`

```go
type SelfRuntime struct {
	HeapAllocBytes    uint64
	HeapInuseBytes    uint64
	HeapIdleBytes     uint64
	HeapReleasedBytes uint64
	HeapStacksBytes   uint64
	GCHeapGoalBytes   uint64
	GCCyclesTotal     uint64
	Goroutines        uint64
}
```

### `agents-plugin-tool/internal/wsostelemetry/self_ring.go` & `self_sampler.go`

```go
func (r *SelfRing) PutWithRuntime(s SelfSample, rt SelfRuntime)
func (r *SelfRing) LatestWithRuntime() (SelfSample, SelfRuntime, bool)

func (s *SelfSampler) LatestWithRuntime() (SelfSample, SelfRuntime, bool)
```

### `agents-plugin-tool/internal/wsdashboard/self_metrics.go` (`selfMetricsCurrent` additive fields)

```go
	RSSBytes             uint64 `json:"rss_bytes"`
	HeapAllocBytes       uint64 `json:"heap_alloc_bytes"`
	HeapInuseBytes       uint64 `json:"heap_inuse_bytes"`
	HeapIdleBytes        uint64 `json:"heap_idle_bytes"`
	HeapReleasedBytes    uint64 `json:"heap_released_bytes"`
	HeapStacksBytes      uint64 `json:"heap_stacks_bytes"`
	GCHeapGoalBytes      uint64 `json:"gc_heap_goal_bytes"`
	GCCyclesTotal        uint64 `json:"gc_cycles_total"`
	Goroutines           uint64 `json:"goroutines"`
```

## Prior Decisions

- 261210-feat-daemon-self-cpu-io-inmemory-ring (2026-12-10, Decisions): "**(3378) Go runtime stats source (technical):** `runtime/metrics.Read` with a preallocated `[]metrics.Sample` (`/memory/classes/heap/objects:bytes` for `heap_alloc_bytes`, `/sched/goroutines:goroutine" — bearing: supports
- 73af8d4958 (2026-12-10, commit): "Read Go gauges with reusable runtime/metrics samples instead of runtime.ReadMemStats; injected collectors keep platform integration separate." — bearing: supports
- 73af8d4958 (2026-12-10, commit): "Use 72-byte preallocated entries and saturating audit counts to bound memory while retaining same-bucket events; downsampling preserves peaks alongside averages." — bearing: constrains
- 5c4d574130 (2026-12-10, commit): "handleSelfMetrics holds m.mu only for the closed check and the sampler reads (Latest/Capabilities/Window); audit counters, file-I/O counters, top sites, subsystems, tenth() rounding, and writeJSON/HEA" — bearing: constrains
- 261213-feat-session-record-cache-revalidation-and-sweep-stat-dedup (2026-12-13, Decisions): "**Compatibility Tier — T0 transparent:** Pure process-local cache revalidation/eviction, in-process sweep parameter passing, and additive `/api/self/metrics` fields." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsostelemetry/self.go, self_runtime.go, self_ring.go, self_sampler.go, self_core_test.go; wsdashboard/self_metrics.go, self_metrics_test.go |
| scope.surface | public-interface | 6 additive JSON keys on local HTTP /api/self/metrics current (self_metrics.go:106-124); Go symbols stay in internal/ packages |
| scope.new_public_symbol | yes | exported SelfRing.PutWithRuntime, SelfRing.LatestWithRuntime, SelfSampler.LatestWithRuntime, 6 SelfRuntime fields (internal package) |
| scope.new_type_contract | yes | SelfRuntime struct widened (self.go:66-70); selfMetricsCurrent +6 json fields |
| scope.test_surface | existing | wsostelemetry/self_core_test.go TestSelfRuntime :48-59 and TestSelfRing :60; wsdashboard/self_metrics_test.go TestSelfMetricsSchemaAndHead key-set at :104 |
| complexity.reuse_points | confirmed | RuntimeStats preallocated samples (self_runtime.go:5-21); SelfRing.mu RWMutex (self_ring.go:18-24); selfMetricsKeys helper (self_metrics_test.go:59) |
| complexity.side_effect_risk | moderate | touches 5s sampler hot path (self_sampler.go:36-52) and SelfRing.Put lock section (self_ring.go:54-71) shared with series Window reads |
| risk.correctness | moderate | SelfRing.Put drops stale idx (self_ring.go:58-60) and Latest returns newest bucket only (self_ring.go:75-86); latestRuntime update must stay coherent with that newest sample |
| risk.fit | low | extends existing runtime/metrics pattern from 261210 (3378) and same-file layout |
| risk.test | moderate | wsdashboard fixture has no runtime injection seam (self_metrics.go:31-41 passes no Runtime, self_sampler.go:29-31 defaults to NewRuntimeStats().Read) so warm HTTP values come from the live Go runtime; -race concurrency and AllocsPerRun checks required |
| risk.security_or_contract | low | additive-only JSON keys; localViewer guard (self_metrics.go:145-148) and route unchanged; 17 existing current keys asserted at self_metrics_test.go:104 |

## Phases

### Phase 1: Expose compact runtime heap and GC breakdown in `/api/self/metrics` `current`

1. **`wsostelemetry` runtime collection & atomic latest snapshot:**
   - Extend `SelfRuntime` (`self.go`) with the 6 additive `uint64` fields (`HeapInuseBytes`, `HeapIdleBytes`, `HeapReleasedBytes`, `HeapStacksBytes`, `GCHeapGoalBytes`, `GCCyclesTotal`).
   - Extend `NewRuntimeStats()` and `RuntimeStats.Read()` (`self_runtime.go`) to preallocate all 8 `runtime/metrics` samples and compute `HeapInuseBytes = objects + unused` and `HeapIdleBytes = free + released` with zero allocations and `KindUint64`-only reads (leaving non-`KindUint64` / unknown metrics at `0`).
   - Add a single `latestRuntime SelfRuntime` field on `SelfRing` (keeping `selfEntry` strictly 72 bytes), implement `PutWithRuntime` and `LatestWithRuntime` under `SelfRing.mu` with the (7976) write/read guards, have `Put` delegate to `PutWithRuntime`, wire `SelfSampler.Sample()` to call `s.ring.PutWithRuntime(sample, rt)`, and expose `SelfSampler.LatestWithRuntime()`.
2. **`wsdashboard` `/api/self/metrics` `current` wiring:**
   - Add the 6 JSON fields (`heap_inuse_bytes`, `heap_idle_bytes`, `heap_released_bytes`, `heap_stacks_bytes`, `gc_heap_goal_bytes`, `gc_cycles_total`) to `selfMetricsCurrent` (`self_metrics.go`).
   - Read `s, rt, _ := m.sampler.LatestWithRuntime()` in `(*Daemon).handleSelfMetrics` (replacing `s, _ := m.sampler.Latest()` at `self_metrics.go:198`, inside the existing `m.mu` sampler-read section) and populate the 6 new fields from `rt` while keeping `HeapAllocBytes` and all existing fields sourced identically from `s` (cold/empty ring returns `0` for all 6 new fields alongside `ts_ms == 0`; `series`, `capabilities`, `totals`, `subsystems`, and `top_file_io_sites` remain unchanged).
3. **Tests & verification:**
   - Update unkeyed `SelfRuntime{88, 7}` literals in `wsostelemetry/self_core_test.go` to keyed literals.
   - Update `TestSelfRuntime` to verify all 8 preallocated metrics read with `testing.AllocsPerRun == 0`, real runtime values satisfy `HeapInuseBytes >= HeapAllocBytes > 0`, `HeapIdleBytes >= HeapReleasedBytes`, `HeapStacksBytes > 0`, `GCHeapGoalBytes > 0`, and mutating every sample name to `"/unknown"` yields a zero `SelfRuntime{}`.
   - Add tests verifying `unsafe.Sizeof(selfEntry{}) == 72` remains intact, `PutWithRuntime`/`LatestWithRuntime` returns exact coherent `(SelfSample, SelfRuntime, true)` (and zero + `false` before first write, plus latest `rt` on same-bucket accumulation; an out-of-order in-capacity `PutWithRuntime` and a stale-idx `PutWithRuntime` both leave the newest bucket's `rt` unchanged per (7976)), and concurrent `Sample()` / `LatestWithRuntime()` passes under `-race` with zero allocations on `Sample()`.
   - Update the strict `current` key-set assertion in `wsdashboard/self_metrics_test.go` to expect the exact 23 keys while leaving `root`, `capabilities`, `totals`, `subsystems`, `top_file_io_sites`, and `series` assertions unchanged; assert cold `/api/self/metrics` returns `0` for all 6 new fields and warm `/api/self/metrics` populates them from the sampler's runtime source (fact: `selfMetricsFixture` builds the manager via `newSelfMetricsManager`, which passes no `Runtime` source, so the sampler defaults to the live `NewRuntimeStats().Read` — `self_metrics.go:31-41`, `self_sampler.go:29-31`).
   - Run `go test -race ./internal/wsostelemetry/... ./internal/wsdashboard/...` (or targeted `-run` plus full package `-race` per `testing.md`).

### Result (9d993c0592) - 2026-12-25

- **Landed:** `ab430722aa` (prod) adds 6 STW-free `SelfRuntime` fields. `RuntimeStats` now reads 8 preallocated `runtime/metrics` samples in one `metrics.Read`, with index constants and a `KindUint64`-only `u64` helper. `SelfRing` holds a single `latestRuntime`, written only when `!written || idx >= newest` (7976). It also adds `PutWithRuntime`/`LatestWithRuntime`; `Put` delegates to `PutWithRuntime`. `SelfSampler.Sample` reads `rt` once and passes it to `PutWithRuntime`. `SelfSampler.LatestWithRuntime` is new. `handleSelfMetrics` now calls `LatestWithRuntime()` inside the existing `m.mu` section, and `current` emits `heap_inuse_bytes`, `heap_idle_bytes`, `heap_released_bytes`, `heap_stacks_bytes`, `gc_heap_goal_bytes` and `gc_cycles_total`. `9d993c0592` (tests) updates `TestSelfRuntime` (8 samples, invariants, all-unknown → zero, 0 allocs). It adds `TestSelfRingRuntime` (cold, coherent pair, same-bucket, out-of-order, stale, `Put` delegation, 72-byte pin, 0 allocs), `TestSelfSamplerRuntime` and `TestSelfSamplerRuntimeCoherent`. The dashboard schema test now expects 23 `current` keys, zeros when cold, and live-runtime invariants when warm.
- **Verification (local exec.shell):** `go vet ./internal/wsostelemetry/ ./internal/wsdashboard/` OK; `go test -count=1 ./internal/wsostelemetry/` ok; `go test -race -count=1 -run '^(TestSelfRing.*|TestSelfSampler.*|TestSelfRuntime|TestSelfDeltas)$' ./internal/wsostelemetry/` ok (targeted per Owner policy 7569); `go test -count=1 -run '^(TestSelfMetrics.*)$' ./internal/wsdashboard/` ok (0 FAIL/RACE/panic).
- **Review:** lite (lead decision) over `cdb516b296..9d993c0592`: `code-review-lite` came back clean with 2 minor notes, and `code-review-performance:medium` came back clean. Neither emitted an escalation signal.
- **Compatibility:** T0 additive JSON keys only; no persisted or ring layout change and no release-compatibility row.


## Resolution (2026-12-25)

6 additive runtime heap/GC keys on /api/self/metrics current (T0).
