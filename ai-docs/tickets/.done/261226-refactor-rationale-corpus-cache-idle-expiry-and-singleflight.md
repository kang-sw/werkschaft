---
title: rationale 코퍼스 캐시 유휴 만료·단일 비행 공유 빌드 및 메트릭 카운터 노출
related:
  261223-refactor-mcp-fs-regexp-and-rationale-bm25-churn: introduced wsrationale.CorpusCache (4 entries / 256 MiB)
  261226-feat-daemon-memory-step-attribution-and-pprof-dump: companion memory ticket (Ticket D, unlanded sibling draft); both extend /api/self/metrics
  261226-refactor-live-snapshot-publish-single-parse-sharing: companion memory refactor (Ticket B, unlanded sibling draft)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0ff9cc3f7aea129e
sage-review-completeness-reviewed: 0ff9cc3f7aea129e
promoted: 2026-12-26
completed: 2026-12-26
---

# Add Idle Expiry, Single-Flight Build Sharing, and Metrics Counters to Rationale Corpus Cache

## Background

Live `pprof` heap profiling of the Home Mac `0.57.0-dev` daemon (PID 37596) showed 3 resident `wsrationale.CorpusCache` entries holding ~225 MiB live heap (populated by 3 cold `rationale.query` calls from separate worktrees).

Distinguish the two caches clearly: `wsrationale.CorpusCache` (`agents-plugin-tool/internal/wsrationale/corpus_cache.go:19-22,52-67`) holds parsed in-RAM commits, tickets, records, and `*bm25` (max 4 entries, 256 MiB; created in daemon at `cmd/ws-mcp/dashboard.go:186`, injected at `cmd/ws-mcp/proxy.go:833`, `hosted_cli.go:102`; standalone lazy at `mcp/rationale_cache.go:44-53`), whereas `wsrationalecache.Manager` holds SQLite commit rows (`wsdashboard/rationale_warm.go` warms ONLY SQLite, never the RAM corpus).

Today `CorpusCache` has no idle expiry TTL/timer, no per-key single-flight build deduplication for concurrent misses (`rationale.go:450-528`), and no exported metrics counter method wired into `/api/self/metrics` (it tracks internal `hits`, `misses`, `stores`, `bypasses`, `evictions`, `accountedBytes` under `c.mu` at `corpus_cache.go:52-67`, read only by a test helper at `corpus_cache_test.go:79-84`, and `rationaleCorpusCache` is not passed into `wsdashboard.DaemonOptions`).

Scope note: this refactor lowers steady resident heap (~225 MiB) and eliminates duplicate concurrent corpus builds; it does NOT claim to explain or fix the separate unexplained 2026-12-26 12:17Z RSS step.

## Decisions

- (9450) **Keep 4-entry / 256 MiB caps and add incremental idle expiry (default 5 min):** Retain existing 4-entry and 256 MiB hard limits (`corpus_cache.go:19-22`). Add a configurable idle TTL (default 5 minutes, with injectable clock/timer seam for deterministic tests without wall sleeps per `rule.unified-test-wait-criteria`). Maintain expiry incrementally with generation-guarded timers (following `wsrationalecache/pool.go:271-298`, no periodic O(N) sweep per `ai-docs/manuals/performance.md:76-83`). Refresh an entry's idle deadline on `lookup` hit and `put`. The TTL is an in-code `CorpusCacheLimits` field whose zero value selects the 5-minute default, like the existing fields; no user config key or env var. The clock/timer seam stays unexported. A removed entry must not stay reachable through its timer: every removal path (same-key replacement in `put`, `evictLocked`, idle expiry, `Clear`) and every re-arm stops the old timer (cf. `stopIdle`, `wsrationalecache/pool.go:104-111`), and the callback captures only the key and a cache-wide monotonic generation, never the entry; a per-entry counter could match a same-key replacement and expire it early. Rejected: a generation guard alone, because a pending callback that captures the entry pins superseded corpora outside `accountedBytes` and the 256 MiB cap for up to one TTL.
- (9451) **Stdlib per-key single-flight build deduplication for concurrent misses:** `go.mod` has no `golang.org/x/sync`; implement a minimal stdlib per-key `inflight` map inside `CorpusCache` while preserving `CorpusCache.mu` as a leaf lock never held across disk reads, parsing, build, or scoring (`corpus_cache.go:43-46`). Enforce all seven invariants:
  1. Every waiting caller MUST revalidate the shared entry against its OWN `commits` and `ticket` bytes (`validateCorpus`, `corpus_cache.go:302-327`, which also compares `truncatedAt`), falling back to an independent build if inputs differ.
  2. Leader context cancellation MUST NOT fail waiting callers (detach shared build from leader cancel while waiters remain, or hand off cleanly).
  3. Oversize / non-admitted corpora leave nothing cached, wake waiters cleanly, and never leak `inflight` entries.
  4. Lazy BM25 construction on cache hits (`rationale.go:464-475`, first-wins `putStats` `corpus_cache.go:269`) and page detachment (`detachPageRecords` `corpus_cache.go:399`) stay intact.
  5. A miss re-checks `entries` and joins or registers the flight in one `mu` critical section, then validates any entry found there outside the lock. `lookup` runs before the full ticket read (`rationale.go:452-453`), so a leader may store and finish in between. An entry already known stale to this caller is not re-validated and does not block joining or registering; if a different entry is found and fails validation, the caller re-enters this step treating it as known stale.
  6. Every flight exit, including panic, removes the `inflight` entry and wakes waiters through a deferred cleanup. A detached build goroutine also recovers a panic into an error, because the request-level recovery (`mcp/server.go:486-500`) does not cover it and an unrecovered panic would end the daemon.
  7. A waiter selects on its own context and returns its own `ctx.Err()`, so `classifyScanError` (`rationale.go:243-261`) keeps working. A detached build is bounded by the same scan timeout and is cancelled once its last interested caller leaves; the `mu` section that decides to cancel also removes the flight from `inflight`. A waiter whose own context is still live retries or builds independently when the flight ends with a context error. The warmed-hit path keeps its current `ctx.Err` call count (pinned at `corpus_cache_test.go:578-582`).
- (9452) **Expose rationale corpus counters (`store`, `evict`, `bytes`, etc.) on `/api/self/metrics` via `CounterSource`:** Add nil-safe `func (c *CorpusCache) Counters() map[string]int64` on `wsrationale.CorpusCache` snapshotting under `c.mu`: `entries`, `bytes` (`accountedBytes`), `stores`, `evictions`, `idle_evictions`, `hits`, `misses`, `bypasses`, `singleflight_shared`. Semantics, recorded in the `CorpusCache` doc comment: `evictions` stays capacity-only and `idle_evictions` counts idle expiry only; every caller that reaches the build path without a hit counts exactly one miss, including the leader, a waiter and a waiter that falls back, while a query cancelled during warmed-entry validation still counts neither; `singleflight_shared` increments only when a waiter reuses the shared build after its own revalidation succeeds; an entry found by the invariant 5 re-check that validates counts as a hit. Pass `rationaleCorpusCache` (`cmd/ws-mcp/dashboard.go:186`) into a new `wsdashboard.DaemonOptions` field (beside `RationaleCache`, `wsdashboard/daemon.go:158-163`; set in the `StartDaemon` literal at `cmd/ws-mcp/dashboard.go:460,495`) typed `wsdashboard.CounterSource` (`wsdashboard/stream_stats.go:44-46`), avoiding any direct `wsdashboard -> wsrationale` import (a transitive one already exists through `wsrationalecache`), and expose it under `subsystems.rationale_corpus` in `wsdashboard/self_metrics.go:101-105` and its builder `selfMetricsSubsystems` (`:272-289`) (returning `{}` when nil; update exact subsystem-key assertions in `wsdashboard/self_metrics_test.go:113-118`). Note standalone non-daemon servers (`mcp/rationale_cache.go:44-53`) are not visible to the daemon endpoint.
- (9453) **Document user-visible cold-after-idle latency trade-off with real-repo measurement:** Idle expiry trades steady RAM for a slower first `rationale.query` after 5 minutes of inactivity (fixture benchmarks in `.done/261223:29,152-153` showed ~8.7 ms / ~7.3 MB alloc uncached vs ~3.6 ms / ~3.9 MB warm; ~33 MB per call was the separate live-profile figure at `:29`, with no recorded real-repo build time yet). Measure real-repo cold corpus build time using `wsrationale/measure_timing_test.go:17` (`-tags timing`, `WS_RATIONALE_MEASURE_ROOT`) and record it in Phase 1 Result.
- (9454) **Defer cross-worktree commit sharing:** `corpusKey` (`corpus_cache.go:108-116`, built at `rationale.go:435-436`) includes worktree `root` (and `sinceUnix` may include time-of-day at `wsrationalecache/pool.go:307-308`). Keep worktree-scoped keys in Phase 1; cross-worktree commit sharing is explicitly out of scope as an optional later phase/ticket.
- (9455) **Compatibility tier T0:** `/api/self/metrics` and its `subsystems` object already ship in `v0.56.2` (only the row 106 memory-class fields of `release-compatibility.md` are unreleased); adding the `subsystems.rationale_corpus` key is purely additive (T0: the only in-repo reader, `scripts/live-session-probe.mjs:205`, reads named `streams` keys), and internal `CorpusCache` changes alter no wire/store format. No new compat table row needed unless review flags one.
- (9456) **Verification and before/after profiling gate:** Require deterministic fake-clock tests (no real sleeps per `rule.unified-test-wait-criteria`), targeted `go test -race -run '^...'`, real-repo cold-build timing (`measure_timing_test.go`), and before/after `python3 scripts/dev.py pprof heap` + `/api/self/metrics` evidence, all recorded in the Phase 1 Result. Expected outcome on a daemon running the candidate build: after one idle TTL without corpus queries, `rationale_corpus.entries` and `bytes` read 0, `idle_evictions` has advanced, and a heap profile taken after the next GC no longer shows the retained corpus.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- `CorpusCache.mu` must remain a leaf lock (never held across disk/parse/build/score).
- `wsdashboard` must NOT directly import `wsrationale` (wire via `wsdashboard.CounterSource`).
- Follow `policy.worker-race-test-scope`: targeted `go test -race -run '^...'` on touched `wsrationale`, `wsdashboard`, `mcp`, `cmd/ws-mcp` tests; no unfiltered full-package `-race` on mega-packages without lead sign-off.
- Out of scope: cross-worktree commit sharing, SQLite `wsrationalecache` warm behavior, `pickaxe`/`site` bypass (`rationale.go:227-233`), and the 12:17Z RSS step root cause.

## Prior Decisions

- 261223-refactor-mcp-fs-regexp-and-rationale-bm25-churn (2026-12-23, Decisions): "(6875)=a: Cache built records and BM25 in a bounded process-local LRU with candidate index (root, scanSince, effective sinceUnix, scanPathspecs, scanCap)" — bearing: constrains
- 261223-refactor-mcp-fs-regexp-and-rationale-bm25-churn (2026-12-23, Decisions): "(6882): validate exact ticket contents plus acquired rawCommit inputs and truncation/completeness before reusing records/statistics, or bypass uncertain entries" — bearing: constrains
- 261223-refactor-mcp-fs-regexp-and-rationale-bm25-churn (2026-12-23, Decisions): "(6880): Daemon owns/injects one corpus cache; standalone Server lazily owns/clears its cache on Close" — bearing: supports
- 1d432db063 (2026-12-23, commit): "No lock is held across I/O, validation, sizing, snapshot, or assembly; putStats measures the IDF walk before taking mu" — bearing: constrains
- 1d432db063 (2026-12-23, commit): "queryScanCached returns ctx.Err() on a canceled validation instead of falling through to parse" — bearing: constrains
- da90820a2b (2026-12-23, commit): "Cache state is observable only in-package (hits/misses/stores/bypasses/evictions counters, entries map, accountedBytes, per-entry size); no public test-only API" — bearing: constrains (`Counters()` serves production metrics and is not a test-only API; the clock/timer seam stays unexported)
- c77435f988 (2026-12-10, commit): "The additive HTTP route is T0: existing HTTP routes, MCP tools, stored formats, and old calls remain unchanged" — bearing: supports
- 52021d9e38 (2026-12-26, commit): "Release-compat row 106, T0 (9182); 105 belongs to 261213." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsrationale/corpus_cache.go, agents-plugin-tool/internal/wsrationale/rationale.go, agents-plugin-tool/internal/wsdashboard/daemon.go, agents-plugin-tool/internal/wsdashboard/self_metrics.go, agents-plugin-tool/cmd/ws-mcp/dashboard.go |
| scope.surface | cross-module | CorpusCache.Counters feeds wsdashboard.DaemonOptions through CounterSource; adds a key to GET /api/self/metrics |
| scope.new_public_symbol | yes | CorpusCache.Counters, idle TTL setting on CorpusCacheLimits or equivalent, one DaemonOptions field |
| scope.new_type_contract | yes | subsystems.rationale_corpus JSON object with nine counter keys |
| scope.test_surface | existing | wsrationale/corpus_cache_test.go, mcp/rationale_cache_test.go, cmd/ws-mcp/do_state_test.go, wsdashboard/self_metrics_test.go |
| complexity.reuse_points | confirmed | wsrationalecache/pool.go:271-298 generation-guarded timer, wsdashboard.CounterSource, validateCorpus |
| complexity.side_effect_risk | moderate | the daemon-wide cache is shared by every proxy and hosted CLI server (cmd/ws-mcp/proxy.go:833, hosted_cli.go:102) |
| risk.correctness | high | single-flight cancellation, waiter revalidation, timer and Clear races on shared state |
| risk.fit | moderate | must keep the leaf-lock and exact-validation contracts of 261223 |
| risk.test | high | concurrency and expiry need deterministic clock and barrier seams with no real sleeps |
| risk.security_or_contract | moderate | additive key on a released loopback endpoint; numeric counters only |

## Phases

### Phase 1: Idle Expiry, Single-Flight Sharing, and /api/self/metrics Counters

1. Add configurable idle TTL (default 5 min) + injectable clock/timer seam + generation-guarded per-entry incremental expiry, with timers stopped on every removal and re-arm, to `wsrationale.CorpusCache` (`corpus_cache.go`), keeping 4-entry / 256 MiB caps and `Clear()` counter preservation (`:79-88`).
2. Implement stdlib per-key single-flight build coalescing in `queryScanCached` (`rationale.go:450-528`) / `CorpusCache`, obeying all seven invariants in (9451) and the leaf lock.
3. Export `CorpusCache.Counters() map[string]int64`, wire `rationaleCorpusCache` (`cmd/ws-mcp/dashboard.go:186`) into `wsdashboard.DaemonOptions` via `wsdashboard.CounterSource`, expose `subsystems.rationale_corpus` in `wsdashboard/self_metrics.go`, and update `wsdashboard/self_metrics_test.go:113-118`.
4. Verification: unit + targeted `-race` tests in `wsrationale/corpus_cache_test.go`, `mcp/rationale_cache_test.go`, `cmd/ws-mcp/do_state_test.go`, `wsdashboard/self_metrics_test.go`, including fake-timer checks that no timer stays armed after replace, evict and `Clear`, and barrier-driven single-flight checks for sharing, input mismatch, leader and waiter cancellation, last-caller cancellation, oversize, error, panic and the re-check on join; real-repo cold-build measurement via `wsrationale/measure_timing_test.go`; before/after `python3 scripts/dev.py pprof heap` and `/api/self/metrics` verification.

### Result (9913744afb) - 2026-12-26

- The 4-entry, 256 MiB LRU now expires each entry after five idle minutes by default. A lookup or store rearms its timer. Removal stops the timer, and callbacks check a cache-wide generation. Active readers keep their snapshots through eviction. A stale callback cannot evict a replacement.
- A miss rechecks the entry and joins or registers a build in one critical section. Validation and building happen after unlocking. Waiters validate their own commits, truncation and ticket bytes. A live waiter can take over after leader cancellation. A waiter with mismatched inputs or a refused entry builds uncached. The leader runs synchronously, with deferred cleanup on errors and panics. Once a build succeeds, the cache can retain it even if its caller cancels during scoring. `Clear` detaches outstanding builds and preserves cumulative counters. Lazy first-wins BM25 and page detachment remain intact.
- Lead ruling (8501) limits the daemon to one concurrent cold `buildCorpus` call across all keys, after per-key sharing. `cmd/ws-mcp/dashboard.go` constructs one cache for proxy and hosted CLI servers. Direct `rationale.query` and `ws/do` use the same server dispatch. Only standalone servers create a lazy cache. Waiting observes the caller's context. No cache lock is held across slot waits or builds. Git acquisition, live ticket reads, validation, warm hits and per-query scoring remain outside the slot.
- Lead ruling (8502) extends (9452) to ten counters under `subsystems.rationale_corpus` via `CounterSource` (T0 additive, no compatibility row). `build_waits` increments once when a build finds the slot taken, including later cancellations. Callers that only join a flight are excluded. Worktree keys, SQLite warming and the direct Git scan cap are unchanged.
- Lead ruling (8504) keeps the 20 s limit on the whole query to bound elapsed time even without a parent deadline. The timings below suggest that 3–7 overlapping cold keys could exhaust the budget after a reload. This is an estimate because build plus assembly differs from the time actually spent holding the slot. A deadline during the caller's own slot wait now explains that other history indexes are being built and suggests retrying shortly. Deadlines during acquisition, building and scoring retain their existing guidance. A caller that times out waiting for the same key's shared result still sees the original guidance even if the leader is queued. Revisit excluding slot waits from the budget if `build_waits` and queue timeout errors in live use point to recurring contention.

#### Measurements and verification

- The lead's three isolated Linux rounds with 1,150 MiB live heap and two cold roots ended at 3,822 / 3,742 / 3,758 MiB in parallel and 3,706 / 3,302 / 3,326 MiB serially. Serial builds saved 116 to 440 MiB (116 / 440 / 432 MiB) and took 15–16 s per pair versus 12–13 s. These measurements support a conservative planning estimate of about 100 MiB. The 12:17Z RSS step remains unexplained. The 13:18Z step is only a candidate for further investigation.
- After five minutes of inactivity, the next query must rebuild the corpus. On the real checkout at `b629221a2b`, under shared load (one-minute load average 30.37 to 25.16), `TestMeasureUncachedScanSplit` with `-tags timing` and `WS_RATIONALE_MEASURE_ROOT` took 8.731 / 9.199 / 13.565 s. Build and assembly accounted for 3.211 / 3.809 / 5.324 s. Direct Git truncated at 20,000 commits as on `6341ae0d8e`, with 2,486 tickets and 120,462 records. The SQLite source can serve longer history, consistent with the separate 31,404-commit observation.
- On the same checkout, an isolated process running a cold text query took 8.8405 s. The 10 ms samples peaked at 485,659,056 B of Go heap and total allocations increased by 2,512,494,152 B. With the production timer and a four-second test TTL, `entries / bytes / idle_evictions` changed from `1 / 212778646 / 0` to `0 / 0 / 1`. Post-GC heap fell from 187,600,336 B to 742,072 B (691,672 B baseline). The second heap profile showed no retained corpus allocation sites. Live `/api/self/metrics` and `python3 scripts/dev.py pprof heap` before/after evidence is **to be captured by the lead after the next reload**. Confirm that `stores` rises, check `bypasses` and verify whether the larger SQLite corpus fits the byte limit.
- `GOMAXPROCS=2 go test -race -count=5` passed with anchored filters for corpus cache, BM25 and scan cancellation in `internal/wsrationale` (49 tests), self metrics in `internal/wsdashboard` (11), rationale cache ownership, deadlines and direct/`ws/do` parity in `internal/mcp` (11) and proxy/hosted CLI sharing in `cmd/ws-mcp` (1). The `wsrationale` short suite (152 tests), `go vet`, wait ratchet, Windows static guards, formatting and `git diff --check` passed. Zero Go warnings or skips. The five final remote runs each emitted one SSH transport warning.
- Full review of `6341ae0d8e..b629221a2b` covered correctness, fit, tests and performance at large. The performance review raised the effect of queueing on the scan budget. Ruling (8504) and `9913744afb` addressed it. Fresh correctness and test reviewers at large cleared `b629221a2b..9913744afb` with no open Critical or Important items. The repair tests cover expiry during a slot wait, handoff, a successful retry after release, and expiry inside the query's own build.
