---
title: "감사 로그 메타데이터 전용 테일 복구·중복 복구 제거 및 보존 패스 타임슬라이스"
related:
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: parallel backend pprof track
  261214-refactor-wswhiteboard-generation-cache-and-cow-clone: parallel backend pprof track
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ce0249bc9c79468e
sage-review-completeness-reviewed: ce0249bc9c79468e
completed: 2026-12-14
---

# wsauditstore Metadata-Only Tail Recovery, Double-Recovery Elimination, and Retention Timeslicing

## Background

A live 30-second Go CPU/alloc pprof capture on the Office PC daemon (`PID 34764`) showed `internal/wsauditstore` consuming a large fraction of idle CPU, heap allocations, and Windows AhnLab V3 file-I/O during periodic `retentionPass()` sweeps on the single `Store.run()` writer goroutine:

1. **Full `Envelope` decode & `readDir` on every tail check:** `recoverTail` (`ring_recover.go:243-249`) calls `listSegments(dir)` (`readDir` at `:135`) and then `recoverTailFromSegments` (`:251-285`). That reads full segment files (`:258`) and runs `r.replaySegment` (`:274`), which decodes full `Envelope` payloads and rebuilds in-memory indices. `retentionState` needs only segment metadata/boundaries (`sealClosedTailState` at `retention_tail.go:55`, `retentionRecoveryPointWithTail` at `retention_segment.go:69`).
2. **Double recovery on `errDormantUncovered`:** Inside `retentionState` (`retention_stall.go:210` -> `:218`), an uncovered dormant tail triggers `sealClosedTailState` (`recoverHistoryTail`) and then falls straight through into `retentionRecoveryPointWithTail`. That runs `recoverHistoryTail` a second time on the same segments instead of reusing `info.retentionHeaders` and the first pass's metadata.
3. **Unbounded single-pass `retentionPass()` stalls:** `retentionPass` (`retention_policy.go:41-263`) processes the full retention backlog in one unbroken run on `Store.run()`, starving concurrent writes and producing sustained CPU/V3 I/O bursts. `Store.run()` invokes it at `store_writer.go:47,65` via `runRetention` (`retention_policy.go:18-26`).

## Decisions

- **(3841)=a (parallel backend optimization track 2 of 3):** Optimize `wsauditstore` retention recovery and scheduling in an isolated worktree independent of `wsdashboard` and `wswhiteboard`:
  1. **Metadata-only tail recovery (`recoverTailMetadata`):** When retention only inspects segment headers/boundaries, use header/metadata-only parsing (`readMetadata`, `read_lines.go:25-44`) combined with cached `inventoryRawSegments`. This skips `readDir` (`ring_recover.go:135`) and full `Envelope` decoding/indexing.
  2. **Eliminate double recovery on `errDormantUncovered`:** Reuse the scanned metadata and `info.retentionHeaders` across `sealClosedTailState` (`retention_tail.go:55`) and `retentionRecoveryPointWithTail` (`retention_segment.go:69`). `retentionState` (`retention_stall.go:210-218`) then never scans the same tail twice in one pass.
  3. **Time-slice `retentionPass()` across writer batches:** Spread `retentionPass()` work across `Store.run()` batches with a bounded per-slice budget. Active writer operations stay responsive, and idle CPU/V3 spikes stay flat.
- **(3861) Metadata-only line shape:** Extend `readMetadata` (`read_lines.go#L25-L44`) with the scalar boundary and loss fields of `line` (`ring.go#L55-L66`): `src`, `seq`, `n`, `at`, `reason`. `recoverTailMetadata` can then replay `fin`/`loss` lines in one metadata-only decode per line.
  - `sealClosedTailState` (`retention_tail.go#L55`) and `retentionRecoveryPointWithTail` (`retention_segment.go#L69`) switch to `recoverTailMetadata`.
  - `historyRing` and every other read path that serves `Envelope` payloads stay on the full `recoverTail`.
  - `recoverTailMetadata` must rebuild the same ledger as the full path. `sealClosedTailState` reads `r.led.bounds` through `dormantSealCovered` (`retention_dormant.go#L107`), and its seal write emits a `headerState` built from the ledger (`ring_write.go#L98-L100`). So the metadata path seeds `Boundaries`/loss/`LostFloor` from headers (`ring_recover.go#L360-L385`) in addition to replaying `fin`/`loss` lines.
  - It mirrors `replaySegment`'s edge handling (`ring_recover.go#L310-L357`): stop at a torn final line, treat invalid JSON at EOF as torn, skip damaged mid-file lines, and refuse newer formats.
  - Age evidence: `inventoryRawSegments` supplies cached `rawSize`/`sealTime`, while `listSegments` uses live size/mtime, and `sealClosedTailState` takes the last segment's modified time as age evidence (`retention_tail.go#L73-L77`). The metadata path stats the tail segment for that evidence, unless the implementation proves cached `sealTime` equals live mtime for unsealed tails.
  - Rejected: a separate sibling metadata struct (it costs a second decode pass per line for the same scalars).
- **(3860) `retentionPass()` time slice:** The per-slice budget counts `retentionState` recoveries that miss the RAM-only `info.retentionMetadata` cache. It is a fixed constant, tuned by benchmark. The resumption cursor is that existing cache (`ab95d3afc5`, `retention_stall.go#L218-L223`), so a resumed pass hits the cache for sessions it already recovered and recovers none twice.
  - `retentionPass` is a sequence of global oldest-first phases, not a per-session loop: RAW-cap freeze, age eviction, and two total-cap rounds (`retention_policy.go#L98-L242`). The budget counts only cold disk recoveries.
  - An exhausted slice stops at the next uncached `retentionState` and keeps the evictions it already completed. It skips `stallRetention` (`retention_stall.go#L227`) and leaves `retentionPending` set. Today `retentionPending` is cleared and `retentionPasses` is incremented at pass entry (`retention_policy.go#L46-L47`). Both move to pass completion.
  - Forward progress is guaranteed: each slice completes at least one new session recovery that the current pass cycle has not already recovered. A slice therefore cannot spend its whole budget re-recovering sessions whose keys keep changing.
  - Resumption runs at the next `Store.run()` batch boundary (`store_writer.go#L47`) and on idle/sweep ticks (`store_writer.go#L65`). If retention is still pending with no further writes and both timers disabled, the store self-wakes so a cycle never strands. The self-wake never blocks the writer goroutine: use the existing non-blocking wake signal (`store_writer.go#L26-L33`) or an equivalent coalescing flag that the loop checks before blocking, never a blocking send on the writer's own job channel from inside `Store.run()`.
  - `jobBarrier`/`Flush`/`Close`/shutdown (`store_writer.go#L65,L170-L175`, `store_evict.go#L122`) keep draining retention synchronously and unbounded until no slice remains pending (`f19d03a4d8`).
  - `retentionPasses` (`retention_policy.go#L47`) counts completed passes only, and a new `retentionSlices` counter counts every slice.
  - Rejected: a wall-clock duration budget (clock-dependent, so tests cannot assert it deterministically).
- **(3859) No new `index-%016d.jsonl` fields; compatibility tier T0:** The drafted optional cold-seal summary fields are deferred. This ticket adds no field to `indexEntry` (`index.go#L29-L35`) and changes no persisted, wire, or cross-version surface. Per-session recovery metadata stays RAM-only (`205ad71ebf`).
  - Because no cross-version surface changes, no `ai-docs/manuals/release-compatibility.md` scenario row is added. The directional audit recorded under `## Constraints` stays as the binding precondition for any future index field.
  - Rejected: persisting cold-seal summary fields now. That reverses `205ad71ebf`, moves the index to T2 recoverable overwrite, and adds cross-version risk while items 1-3 already remove the measured cost (`966d0aaeca`). Reopen as a separate ticket with a measured residual cost if cold dormant re-scans still dominate after this ticket lands.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Out of scope (3859): cold-seal summary fields in `index-%016d.jsonl`, plus any other new `indexEntry` field.
- Precondition for any future `index-%016d.jsonl` field: the change is T2 (recoverable overwrite), never T0. It needs a concrete `release-compatibility.md` scenario row, a deterministic recovery path from retained RAW/archive segments or headers, and a round-trip test that simulates old-binary rotation stripping the field followed by new-binary reopen recovery. The directional audit in `agents-plugin-tool/internal/wsauditstore/index.go` shows why:
  - *Old binary reads new index:* safe. `openIndex` (`index.go:97`) uses `json.Unmarshal` without `DisallowUnknownFields`, so unknown fields are silently ignored.
  - *Old binary writes new index:* unknown fields are dropped in three paths, so any new field fails T0:
    1. `record` appends only old struct fields (`index.go:148-149`).
    2. `openIndex`'s `keep()` replaces an older entry with a newer `Seen` old-shape entry (`index.go:74-79,101-106`).
    3. `rotate` re-marshals all carried-over entries through the old fixed-shape struct on >1 MiB rotation (`index.go:25,154,162-188`) or on ≥2-file interrupted-rotation recovery (`index.go:113-127`).
  - *New binary reopens after old overwrite:* must mirror the `Window` contract (`window.go:18-41`, `store.go:349-363`, `ring_recover.go:417-419`, `ring_history.go:25-28,62-63`, `store_history.go:157-161,194-197,233-240,303-308`, `store_writer.go:233-234`). Absent fields load as unknown/nil without defaulting, trigger deterministic reconstruction from retained RAW/archive headers/segments on recovery, and re-persist on the next index write.
- Preserve torn-tail truncation safety (`index.go:130-132`), compaction `Window` preservation, and `Store.run()` single-writer safety.
- Preserve the pass-scoped RAW-header/verified-archive proof cache lifetime (`173843db1a`) and the coverage-deferral `retentionMetadata` semantics (`ab95d3afc5`) across time slices.
- Measure before/after `readDir` / `readFile` / alloc counts in targeted benchmarks/tests per `ai-docs/manuals/performance.md`.

## Prior Decisions

- f19d03a4d8 (2026-12-10, commit): "Flush/jobBarrier still runs runRetention synchronously; the writer loop batch boundary still runs runRetention after any batch, including after a read barrier reply." — bearing: constrains
- 966d0aaeca (2026-12-12, commit): "wsauditstore retentionState 9.05 GB alloc / 2.04s CPU / 53/s read_dir / 31/s read_file from 6,268 RAW session dirs (4,043 <=64KB stubs) calling recoverHistoryTail twice per cold session" — bearing: supports
- fd3cbec736 (2026-12-12, commit): "Track snapshotBytes on openIndex and rotate, and rotate only when (l.size - l.snapshotBytes + len(raw)) > indexRotateBytes." — bearing: constrains
- c976b5a1a6 (2026-12-12, commit): "Reuse the recovery point metadata already inspected by a pass to distinguish the lone header-only stub, adding no cold-file reads to hot triggers." — bearing: supports
- ab95d3afc5 (2026-12-12, commit): "Coverage deferrals are valid protected retentionMetadata states, not evictFailed; unchanged passes neither recover nor rescan. Freeze entry points require a current validated dormant state" — bearing: constrains
- 173843db1a (2026-12-09, commit): "Only active scopes can read/store RAW-header or verified-archive proofs, and outermost exit releases the complete cache. Direct validation outside a pass reads disk fresh." — bearing: constrains
- 205ad71ebf (2026-12-09, commit): "Per-session validated recovery/protection metadata is RAM-only. Rejected persisted caches and whole-store cache invalidation, which would add format/I/O cost or restore cold-session probing." — bearing: constrains (kept by (3859))
- c4955c176c (2026-12-09, commit): "No API, wire, persisted schema, or segment-retention semantic changes; index.go checkpoint write ordering remains intact." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsauditstore/{ring_recover.go,read_lines.go,store_history.go,retention_stall.go,retention_tail.go,retention_segment.go,retention_policy.go,store_writer.go} |
| scope.surface | internal | internal wsauditstore recovery and scheduling only; index-%016d.jsonl shape unchanged per (3859) |
| scope.new_public_symbol | no | planned recoverTailMetadata is package-private; no exported wsauditstore symbol requested |
| scope.new_type_contract | no | indexEntry (index.go:29-35) unchanged per (3859); readMetadata extension is package-private |
| scope.test_surface | existing | agents-plugin-tool/internal/wsauditstore/{retention_stall_test.go,retention_dormant_gate_test.go,retention_tail_test.go,window_recovery_test.go,retention_test.go} |
| complexity.reuse_points | confirmed | readMetadata at read_lines.go:25-44, inventoryRawSegments at store_history.go:110-125, info.retentionHeaders at retention_header_cache.go:43-90, info.retentionMetadata cache at retention_stall.go:218-223 |
| complexity.side_effect_risk | high | touches Store.run single-writer loop, crash-safe recovery tail selection, and dormant seal coverage |
| risk.correctness | high | partial metadata recovery and time-sliced retention cursors risk losing recovery boundaries or skipping overdue segments if state shifts mid-cycle |
| risk.fit | moderate | must preserve single-writer invariants, pass-scoped rawHeaderCache invalidation, and Window/historyEvidence preservation |
| risk.test | moderate | requires -race concurrency tests and FileIOCounters allocation/IO benchmarks |
| risk.security_or_contract | low | T0: no persisted, wire, or cross-version surface change per (3859) |

## Phases

### Phase 1: Metadata-Only Tail Recovery, Single-Pass Dormant Recovery, and Timeslicing

1. **Metadata-only tail recovery (`ring_recover.go`, `read_lines.go`, `store_history.go`):**
   - Implement `recoverTailMetadata` using `readMetadata` (`read_lines.go:25-44`), extended with the scalar `fin`/`loss` fields per (3861), plus cached `inventoryRawSegments`. Whenever retention only needs segment metadata and recovery boundaries, it replaces `listSegments`/`readDir` and full `Envelope` replay.
2. **Eliminate double recovery on `errDormantUncovered` (`retention_stall.go`, `retention_tail.go`, `retention_segment.go`):**
   - Thread scanned metadata and `info.retentionHeaders` from `sealClosedTailState` (`retention_tail.go:55`) into `retentionRecoveryPointWithTail` (`retention_segment.go:69`). `retentionState` (`retention_stall.go:210-218`) then performs at most one tail metadata pass.
3. **Time-slice `retentionPass()` (`retention_policy.go`, `store_writer.go`):**
   - Bound per-slice retention work on `Store.run()` per (3860):
     - The budget counts uncached `retentionState` recoveries, and work resumes through the `info.retentionMetadata` cache.
     - Barriers drain unbounded.
     - `retentionPasses` counts completed passes, and `retentionSlices` counts every slice.
4. **Index shape guard (`index.go`):**
   - Per (3859), leave `indexEntry` and `index-%016d.jsonl` unchanged. Confirm in review that the diff adds no persisted field. No `release-compatibility.md` row is added.
5. **Tests and verification (`w5090`):**
   - Unit + `-race` tests covering:
     - Metadata-only recovery equivalence with full `recoverTail`, including `fin` boundary and `loss` count replay, header-seeded ledger state, and torn/damaged/newer-format lines. The resulting seal header must be byte-identical to the one the full path writes.
     - A single-pass assertion on `errDormantUncovered`, with no double segment read.
     - Time-sliced retention convergence across batches under concurrent appends, including forward progress while keys keep churning and self-wake completion with no further writes.
     - Unbounded drain on `jobBarrier`/`Flush`/`Close`.
     - `retentionPasses`/`retentionSlices` accounting.
   - A `FileIOCounters` before/after measurement of `readDir`/`readFile`/alloc counts on a cold-dormant fixture.
   - Run `go vet ./...` and `go test -race ./internal/wsauditstore` from `agents-plugin-tool` on `w5090`, plus targeted `-tags=heavy` audit-store tests if applicable.

### Result (1715898f99) - 2026-12-14

- **Landed (`418fa63ee2`, `5116623342`, `1715898f99`):**
  1. **Metadata-only tail recovery (`ring_recover.go`, `read_lines.go`, `fileops.go`, `store_history.go`):** Extended `readMetadata` with the scalar `fin`/`loss` fields per `(3861)`, added bounded 32 KiB streaming `recoverTailMetadata` / `recoverTailMetadataFromSegments` / `recoverHistoryTailMetadata` via `openTailReader` seam + cached `inventoryRawSegments` (with `f.Stat()` on the open newest tail handle for unsealed age evidence and one-shot fallback to `recoverTailMetadata` on `ENOENT`), while keeping `historyRing` and `Envelope`-serving read paths on full `recoverTail`.
  2. **Single-pass `errDormantUncovered` elimination (`retention_stall.go`, `retention_tail.go`, `retention_segment.go`):** Added `keepRAW` to `sealedTailState`, kept `info.retentionHeaders` active across `sealClosedTailState` -> `retentionRecoveryPointWithTail` in `computeRetentionState`, and reused `sealed.keepRAW` + `info.cachedRawHeader` so uncovered dormant tails perform at most one metadata pass.
  3. **Time-sliced `retentionPass()` (`retention_policy.go`, `store.go`, `store_writer.go`, `store_evict.go`):** Added `defaultRetentionSliceBudget = 16` counting cold disk `retentionState` misses, `retentionSlices` vs `retentionPasses` accounting, writer-owned stateful `retentionCycle` carrying phase/snapshot/entry cursor across slices (`O(S + M log M)` total), non-blocking self-wake on `s.wake`, forward progress (`newCycleRecoveries >= 1`), and unbounded `drainRetention()` on `jobBarrier`/`Flush`/`Close`/`enforceCaps`.
  4. **Per-dir inventory indexing & review fixes (`archive_inventory.go`, `archive_freeze.go`, `compaction_baseline.go`, `retention_policy.go`, `retention_stall.go`, `store_history.go`):** Addressed all Critical/Important findings from `code-review-lite` and `code-review-performance:medium`: added `segmentInventory.byDir` secondary index (`O(segs_in_dir)` for `snapshot(dir)`, `rawSnapshot(dir)`, `inventoryRawSegments`, `removeSession`, and zero-alloc `maxRawSeq`); carried `retentionCycle` across slices (`O(1)` store-wide snapshots per cycle); guarded `refreshRetentionMetadataKey` on `m.key.dormant != key.dormant || m.key.alive != key.alive` (clearing cache on transitions); lazily opened slice-scoped `info.retentionHeaders` via `ensureValidationPass` only on cache misses or freezes (preserving `cold_prewarmed` `readHead=17` across 16 freezes).
  5. **Compatibility & T0 guard (`index.go`, `release-compatibility.md`):** Left `indexEntry`, `index-%016d.jsonl`, and `release-compatibility.md` untouched per `(3859)`.
- **Decisions & deviations:**
  - Verified locally via `ws/exec.locked` with no `profile` (local `exec.lock_profiles` is `""` per `(3909)=a`).
  - Retained `readMetadata.Event.Meta.Request` (performance review Minor #2) per decision `(3861)` rejecting a separate sibling metadata struct.
  - Updated existing probe/safety/stall tests (`retention_recovery_probe_test.go`, `retention_safety_test.go`, `retention_test.go`, `retention_stall_candidate_test.go`) to intercept `openTailReader` alongside `readFile` and reflect eliminated `readDir`/`readFile` calls; added `retention_metadata_recovery_test.go` and `retention_timeslice_test.go`.
- **Verification & benchmarks (all exit 0):**
  - `go vet ./...` and `GOOS=windows go vet ./...` — pass
  - `go test -count=1 -short ./internal/wstestutil` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`) — pass (5.4s)
  - `go test -tags=heavy -count=1 -run 'TestRetention|TestArchive|TestDormant' ./internal/wsauditstore` — pass (4.9s; `cold_prewarmed` `readHead=17`)
  - `go test -race -count=1 ./internal/wsauditstore` — pass (92.1s)
  - `GOMAXPROCS=2 go test -race -count=5 -run 'TestRetentionTimeslice|TestRefreshRetentionMetadataKey|TestDormantUncoveredSinglePass|TestRecoverTailMetadata|TestColdDormantFileIOAndAllocBeforeAfter' ./internal/wsauditstore` — pass (16.8s)
  - `BenchmarkRecoverTailFullVsMetadata`: `5.22-6.75ms / 1,312,237 B/op / 1,021 allocs` -> `1.73-3.69ms / 41,394 B/op (-96.8%) / 617 allocs (-39.6%)`
  - `TestColdDormantFileIOAndAllocBeforeAfter`: `14,141 allocs, 288 read_dir, 288 read_file` -> `5,088 allocs (-64.0%), 0 read_dir, 0 read_file`
  - `BenchmarkRetentionSliceBudgets` (`sessions=256`): `budget=4` (64 slices) `118.1 MB / 102,592 allocs` vs `budget=16` (16 slices) `118.2 MB / 102,693 allocs` vs `budget=256` (1 slice) `118.2 MB / 102,289 allocs` (+0.3% across 64 slices)

