---
title: "/api/self/metrics에 Go runtime/metrics 전체 메모리 클래스 노출"
related:
  261225-feat-self-metrics-runtime-heap-gc-breakdown: prior compact 8-sample /api/self/metrics runtime breakdown (precedent for T0 zero-alloc STW-free design)
  261226-bug-wsdoc-ticketrefcache-per-root-budget-and-pruning: sibling Canary #89 follow-up
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 5fee6084e4db14db
sage-review-design-reviewed: 5fee6084e4db14db
promoted: 2026-12-26
completed: 2026-12-26
---

# Expose Full Go Runtime Memory Classes on /api/self/metrics

## Background

During Home Mac Canary #89 diagnosis (2026-12-26), approximately 754 MiB of macOS `VM_ALLOCATE` footprint delta could not be attributed from `/api/self/metrics` alone because the current endpoint (from `.done/261225-feat-self-metrics-runtime-heap-gc-breakdown`) exposes only 8 compact `runtime/metrics` samples (`heap_alloc_bytes`, `heap_inuse_bytes`, `heap_idle_bytes`, `heap_released_bytes`, `heap_stacks_bytes`, `gc_heap_goal_bytes`, `gc_cycles_total`, `goroutines`) and omits the remaining Go runtime memory classes (`Sys`/total, `HeapSys`, `MSpan`, `MCache`, `GCSys`/metadata-other, OS stacks, profiling buckets, and other sys).

Grounded seams:

- Producer: `agents-plugin-tool/internal/wsostelemetry/self_runtime.go:5-39,49-65` (index consts + `runtimeSampleNames`, preallocated `metrics.Sample` slice, STW-free `metrics.Read`, non-`KindUint64` -> 0 via `u64` at `:41-47`; `AllocsPerRun == 0` asserted in `TestSelfRuntime` at `self_core_test.go:48-67`), and `self.go:66-77`.
- Storage: `SelfRing.latestRuntime` (`self_ring.go:24-27`) holds one `SelfRuntime` per ring, not per slot, so `selfEntry` stays 72 bytes (`TestSelfRingRuntime`, `self_core_test.go:69-72`) and widening `SelfRuntime` does not scale with `RingCapacity`.
- HTTP mapping and route: `agents-plugin-tool/internal/wsdashboard/self_metrics.go:18,44-68,106-130,204-237` (`GET /api/self/metrics`; `LatestWithRuntime` at `:204`, `current` assembly at `:213-223`; `localViewer` loopback-only auth at `localhost_auth.go:95-105,133-135` and `access.go:225-249,318-324`).
- Existing strict JSON key test: `agents-plugin-tool/internal/wsdashboard/self_metrics_test.go:111`.
- Consumer: `scripts/live-session-probe.mjs:191-206` stores `current` as an opaque object and tolerates additive JSON fields.

## Decisions

- **(9180) [announced, precedent `261225-feat-self-metrics-runtime-heap-gc-breakdown`]:** Expand the existing preallocated `runtime/metrics` sample slice in `wsostelemetry/self_runtime.go`; keep STW-free, zero-allocation reads (`AllocsPerRun == 0`) and never call `runtime.ReadMemStats` or `runtime.GC()`.
- **(9181) [technical, auto-confirmed under `pref.ticket-settlement-autonomy`]:** Add the remaining Go `runtime/metrics` memory-class samples and expose corresponding additive snake_case `*_bytes` JSON fields on `/api/self/metrics` `current`:
  - `/memory/classes/total:bytes` -> `runtime_total_bytes` (equivalent to `MemStats.Sys`)
  - derived `heap_sys_bytes` (`heap_inuse_bytes + heap_idle_bytes`)
  - `/memory/classes/metadata/mspan/inuse:bytes` -> `mspan_inuse_bytes` and `/memory/classes/metadata/mspan/free:bytes` -> `mspan_free_bytes`
  - `/memory/classes/metadata/mcache/inuse:bytes` -> `mcache_inuse_bytes` and `/memory/classes/metadata/mcache/free:bytes` -> `mcache_free_bytes`
  - `/memory/classes/metadata/other:bytes` -> `metadata_other_bytes` (GC metadata / GCSys equivalent)
  - `/memory/classes/os-stacks:bytes` -> `os_stacks_bytes`
  - `/memory/classes/profiling/buckets:bytes` -> `profiling_buckets_bytes` (BuckHashSys equivalent)
  - `/memory/classes/other:bytes` -> `other_sys_bytes`

  Preserve unknown-metric zero fallback (for forward/Go-version tolerance) and verify arithmetic consistency (sum of classes versus `runtime_total_bytes`). *Rejected:* calling `runtime.ReadMemStats` (STW pause per sampling tick) or exposing raw slash-delimited `runtime/metrics` strings as JSON keys (breaks the snake_case convention in `self_metrics.go:106-130`).
- **(9183) [technical, auto-confirmed from design review]:** The class-sum invariant is `runtime_total_bytes == heap_inuse_bytes + heap_idle_bytes + heap_stacks_bytes + mspan_inuse_bytes + mspan_free_bytes + mcache_inuse_bytes + mcache_free_bytes + metadata_other_bytes + os_stacks_bytes + profiling_buckets_bytes + other_sys_bytes`. That is `heap_sys_bytes + heap_stacks_bytes` plus the metadata, OS, profiling and other classes; `heap_released_bytes` and `heap_alloc_bytes` are already inside `heap_idle_bytes` / `heap_inuse_bytes`. Unit tests assert it exactly on one real `Read()` (all `/memory/classes/*` leaves come from one consistent `metrics.Read` snapshot, Go 1.16+, `go.mod` go 1.23.0) only when every sample in the sum is `KindUint64`. The unknown-metric fallback test (all names `/unknown`) asserts the all-zero struct instead. Production code never checks or fails on the invariant. *Rejected:* a hard invariant check in production or on fallback samples (zero fallback on older or unknown runtimes would fail it spuriously).
- **(9182) [announced, `release-compatibility.md`]:** Compatibility tier T0 (transparent) — strictly additive optional fields on loopback-only `GET /api/self/metrics` `current` JSON; existing fields remain unchanged and existing consumers (`live-session-probe.mjs`) tolerate additive fields.

## Constraints

- Manuals: `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md` (T0), and `ai-docs/manuals/testing.md`.
- Zero allocations per sample (`TestSelfRuntime` / `AllocsPerRun == 0` at `self_core_test.go:48-67`) must stay green; its sample-count assertion `len(r.samples) != 8` at `:58` must track the new count.
- Positional `SelfRuntime{...}` composite literals in `internal/wsostelemetry/self_core_test.go` (`:77`, `:84`, `:90`, `:228`, `:241`) stop compiling when fields are added; convert them to keyed literals or extend them.
- `selfEntry` stays 72 bytes (`TestSelfRingRuntime`, `self_core_test.go:70`, `:118`); new fields live only in `SelfRuntime` / `SelfRing.latestRuntime`, never in per-slot ring entries.
- Loopback-only `localViewer` access control at `localhost_auth.go` / `access.go` / `self_metrics.go` remains untouched.
- Update the strict JSON key assertion at `internal/wsdashboard/self_metrics_test.go:111` to cover the new fields cleanly; the `series` key set at `:126` stays unchanged (new fields are `current`-only).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- ab430722aa (2026-12-25, commit): "SelfRuntime gains 6 STW-free runtime/metrics fields; RuntimeStats reads all 8 samples in one metrics.Read with zero allocations; non-KindUint64 samples read 0." — bearing: supports
- ab430722aa (2026-12-25, commit): "SelfRing.latestRuntime is one value per ring (selfEntry stays 72 bytes); PutWithRuntime writes it only when idx >= newest or first write" — bearing: constrains
- 261225-feat-self-metrics-runtime-heap-gc-breakdown (2026-12-25, Decisions): "(7971) [technical] Exact 6 additive fields and runtime/metrics mapping: Read these 8 KindUint64 runtime/metrics keys in RuntimeStats" — bearing: supports
- 261213-feat-session-record-cache-revalidation-and-sweep-stat-dedup (2026-12-13, Decisions): "Compatibility Tier — T0 transparent: Pure process-local cache revalidation/eviction, in-process sweep parameter passing, and additive /api/self/metrics fields." — bearing: supports
- 73af8d4958 (2026-12-10, commit): "Read Go gauges with reusable runtime/metrics samples instead of runtime.ReadMemStats; injected collectors keep platform integration separate." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsostelemetry/self_runtime.go, self.go, self_core_test.go, wsdashboard/self_metrics.go, self_metrics_test.go |
| scope.surface | public-interface | additive JSON fields on GET /api/self/metrics current; exported SelfRuntime struct gains fields |
| scope.new_public_symbol | yes | new exported fields on wsostelemetry.SelfRuntime; no new exported types or functions |
| scope.new_type_contract | no | additive optional fields on existing selfMetricsCurrent response; T0 per (9182) |
| scope.test_surface | existing | TestSelfRuntime self_core_test.go:48 and TestSelfMetricsSchemaAndHead self_metrics_test.go:86 |
| complexity.reuse_points | confirmed | existing runtimeSampleNames, u64 fallback and Read derivation in self_runtime.go |
| complexity.side_effect_risk | low | read-only runtime/metrics sampling; per-ring single SelfRuntime copy at self_ring.go:27; no per-slot growth |
| risk.correctness | low | runtime/metrics documents /memory/classes/total as the sum of all /memory/classes leaves within one metrics.Read |
| risk.fit | low | direct extension of 261225 precedent sampler and mapping |
| risk.test | low | deterministic zero-alloc and key-set assertions; positional SelfRuntime test literals need updating |
| risk.security_or_contract | low | loopback-only localViewer route unchanged; additive fields only; sole external consumer live-session-probe.mjs stores current opaquely |

## Phases

### Phase 1: Add full Go runtime/metrics memory classes to wsostelemetry and /api/self/metrics

Extend `self_runtime.go`'s preallocated sample slice and `self.go`'s runtime struct with the full Go memory classes plus derived `heap_sys_bytes`. Map the new fields in `wsdashboard/self_metrics.go` response assembly.

Update unit tests in `internal/wsostelemetry/self_core_test.go` (zero-allocation check, unknown-metric fallback, and class-sum arithmetic invariants) and `internal/wsdashboard/self_metrics_test.go` (strict JSON key coverage and non-negative class values).

Verification:

- Run `go test -run '^TestSelf' ./internal/wsostelemetry/... ./internal/wsdashboard/...` and targeted `-race` on touched sampler tests.
- Verify `AllocsPerRun == 0` and the arithmetic invariant exactly as defined in (9183) on a real `Read()`, plus the all-zero result under the unknown-metric fallback.

### Result (52021d9e38) - 2026-12-26

Landed 9 new runtime/metrics samples (17 total) and 10 additive `SelfRuntime` fields mapped to `/api/self/metrics` `current`; release-compat row 106 (T0). Tests: exact 13-leaf class sum on a real Read, zero-alloc preserved, unknown-fallback all-zero, JSON key set. Verification: gofmt, go vet, `go test -count=1 -run '^TestSelf'` on wsostelemetry and wsdashboard ok. `-race` skipped (no shared mutable state). Lite review clean over 954d09bc61..52021d9e38. Decision: positional SelfRuntime test literals replaced by a keyed `testRuntime(n)` helper.
