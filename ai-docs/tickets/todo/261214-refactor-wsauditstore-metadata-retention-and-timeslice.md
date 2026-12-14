---
title: "감사 로그 메타데이터 전용 테일 복구·중복 복구 제거 및 보존 패스 타임슬라이스"
related:
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: parallel backend pprof track
  261214-refactor-wswhiteboard-generation-cache-and-cow-clone: parallel backend pprof track
---

# wsauditstore Metadata-Only Tail Recovery, Double-Recovery Elimination, and Retention Timeslicing

## Background

A live 30-second Go CPU/alloc pprof capture on the Office PC daemon (`PID 34764`) showed `internal/wsauditstore` consuming a large fraction of idle CPU, heap allocations, and Windows AhnLab V3 file-I/O during periodic `retentionPass()` sweeps on the single `Store.run()` writer goroutine:

1. **Full `Envelope` decode & `readDir` on every tail check:** `recoverTail` (`ring_recover.go:243-249`) calls `listSegments(dir)` (`readDir` at `:135`) and `recoverTailFromSegments` (`:251-285`), which reads full segment files (`:258`) and runs `r.replaySegment` (`:274`) decoding full `Envelope` payloads and rebuilding in-memory indices when `retentionState` only needs segment metadata/boundaries (`sealClosedTailState` at `retention_tail.go:55`, `retentionRecoveryPointWithTail` at `retention_segment.go:69`).
2. **Double recovery on `errDormantUncovered`:** Inside `retentionState` (`retention_stall.go:210` -> `:218`), an uncovered dormant tail triggers `sealClosedTailState` (`recoverHistoryTail`) and then immediately falls through into `retentionRecoveryPointWithTail`, running `recoverHistoryTail` a second time on the same segments instead of reusing `info.retentionHeaders` and the first pass's metadata.
3. **Unbounded single-pass `retentionPass()` stalls:** `retentionPass` (`retention_policy.go:84`) processes the full retention backlog in one unbroken run on `Store.run()`, starving concurrent writes and producing sustained CPU/V3 I/O bursts.

## Decisions

- **(3841)=a (parallel backend optimization track 2 of 3):** Optimize `wsauditstore` retention recovery and scheduling in an isolated worktree independent of `wsdashboard` and `wswhiteboard`:
  1. **Metadata-only tail recovery (`recoverTailMetadata`):** Use header/metadata-only parsing (`readMetadata`, `read_lines.go:25-44`) combined with cached `inventoryRawSegments` to skip `readDir` (`ring_recover.go:135`) and full `Envelope` decoding/indexing when retention only inspects segment headers/boundaries.
  2. **Eliminate double recovery on `errDormantUncovered`:** Reuse the scanned metadata and `info.retentionHeaders` across `sealClosedTailState` (`retention_tail.go:55`) and `retentionRecoveryPointWithTail` (`retention_segment.go:69`) so `retentionState` (`retention_stall.go:210-218`) never scans the same tail twice in one pass.
  3. **Time-slice `retentionPass()` across writer batches:** Yield/chunk `retentionPass()` work across `Store.run()` batches with a bounded per-tick budget so active writer operations stay responsive and idle CPU/V3 spikes stay flat.
  4. **Optional cold-seal summary fields in `index-%016d.jsonl`:** If cold-seal summary fields are persisted in `index-%016d.jsonl` (`index.go:23-40`) to skip re-scanning sealed dormant sessions, every new field MUST be strictly derivable/recomputable from retained RAW/archive headers or segment data.
- **Compatibility tier: T2 (recoverable overwrite) for any new `index-%016d.jsonl` fields (T0 for pure internal recovery/timeslicing with no new index fields).**
  - **Source-backed directional audit (`agents-plugin-tool/internal/wsauditstore/index.go`):**
    - *Old binary reads new index:* Safe — `openIndex` (`index.go:97`) uses `json.Unmarshal` without `DisallowUnknownFields`, silently ignoring unknown fields.
    - *Old binary writes new index:* Drops unknown fields in three paths — (1) `record` appends only old struct fields (`index.go:148-149`), (2) `openIndex`'s `keep()` replaces an older entry with a newer `Seen` old-shape entry (`index.go:74-79,101-106`), and (3) `rotate` re-marshals all carried-over entries through the old fixed-shape struct on >1 MiB rotation (`index.go:25,154,162-188`) or ≥2-file interrupted-rotation recovery (`index.go:113-127`). Therefore any new `index-%016d.jsonl` field fails T0.
    - *New binary reopens after old overwrite:* Mirrors the `Window` contract (`window.go:18-41`, `store.go:349-363`, `ring_recover.go:417-419`, `ring_history.go:25-28,62-63`, `store_history.go:176-181`, `store_writer.go:233-234`) — absent fields load as unknown/nil without defaulting, trigger deterministic reconstruction from retained RAW/archive headers/segments on recovery, and re-persist on the next index write.
  - **Mandatory manual update:** Add a concrete `wsauditstore` (`index-%016d.jsonl`) row to the scenario sheet in `ai-docs/manuals/release-compatibility.md` (`:104-113`), documenting the T2 recoverable-overwrite contract and citing the exact source lines above.
- **Rejected:** Treating new `index-%016d.jsonl` fields as T0 (false — old-binary rotation destroys unknown fields); storing non-recomputable summary state in `index-%016d.jsonl` without RAW/header backing (would degrade below T2 into unrecoverable loss on old-binary downgrade).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Every new field added to `index-%016d.jsonl` (if any) MUST have a proven deterministic recovery path from retained RAW/archive segments or headers and a round-trip test simulating old-binary rotation stripping the field followed by new-binary reopen recovery.
- Preserve torn-tail truncation safety (`index.go:130-132`), compaction `Window` preservation, and `Store.run()` single-writer safety.
- Measure before/after `readDir` / `readFile` / alloc counts in targeted benchmarks/tests per `ai-docs/manuals/performance.md`.

## Phases

### Phase 1: Metadata-Only Tail Recovery, Single-Pass Dormant Recovery, Timeslicing, and T2 Index Contract

1. **Metadata-only tail recovery (`ring_recover.go`, `read_lines.go`, `store_history.go`):**
   - Implement `recoverTailMetadata` using `readMetadata` (`read_lines.go:25-44`) and cached `inventoryRawSegments` instead of `listSegments`/`readDir` and full `Envelope` replay whenever retention only needs segment metadata and recovery boundaries.
2. **Eliminate double recovery on `errDormantUncovered` (`retention_stall.go`, `retention_tail.go`, `retention_segment.go`):**
   - Thread scanned metadata and `info.retentionHeaders` from `sealClosedTailState` (`retention_tail.go:55`) into `retentionRecoveryPointWithTail` (`retention_segment.go:69`) so `retentionState` (`retention_stall.go:210-218`) performs at most one tail metadata pass.
3. **Time-slice `retentionPass()` (`retention_policy.go`, `store.go`):**
   - Bound per-tick retention work on `Store.run()` across writer batches using deterministic cursor/budget resumption so retention yields cleanly to live writes and never stalls the writer goroutine.
4. **Cold-seal summary & `release-compatibility.md` T2 scenario row (`index.go`, `store.go`, `ai-docs/manuals/release-compatibility.md`):**
   - If adding cold-seal summary fields to `index-%016d.jsonl`, implement absent-safe loading, deterministic reconstruction from RAW/archive headers, and re-persistence on write.
   - Add the `wsauditstore` (`index-%016d.jsonl`) scenario row to `ai-docs/manuals/release-compatibility.md`.
5. **Tests and verification (`w5090`):**
   - Unit + `-race` tests covering: metadata-only recovery equivalence with full `recoverTail`, single-pass assertion on `errDormantUncovered` (no double segment read), time-sliced retention convergence across batches under concurrent appends, and simulated old-binary index rotation stripping any new fields followed by clean new-binary recovery (T2 contract).
   - Run `go vet ./...` and `go test -race ./internal/wsauditstore` on `w5090` (plus `-tags=heavy` targeted audit-store tests if applicable).
