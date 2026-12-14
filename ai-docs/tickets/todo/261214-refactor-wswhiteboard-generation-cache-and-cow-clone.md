---
title: "화이트보드 세대 캐시 상태 이벤트·CoW 스냅샷 복제 및 토픽별 타임라인 캐시"
related:
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: parallel backend pprof track
  261214-refactor-wsauditstore-metadata-retention-and-timeslice: parallel backend pprof track
---

# wswhiteboard Generation-Cached State Events, CoW TopicDoc Clone, and Per-Topic Timeline Cache

## Background

A live 30-second Go CPU/alloc pprof capture on the Office PC daemon (`PID 34764`) identified heavy redundant scanning, deep slice cloning, and full-board projection rebuilds in `internal/wswhiteboard` on large boards (~500 topics):

1. **Repeated full-board scans on `stateEvents()` and `PeekNotify`:** Calling `(*State).stateEvents()` (`topic_state.go:80-95`) and `BoardDB.PeekNotify` triggers up to 6× full-board scans per nudge and forces `ensureFullLocked` even when the board generation has not changed.
2. **Full deep slice copies on every write (`State.clone()` / `BoardDB.UpdateWithBundles`):** `board_db_write.go:76,90` deep-clones every `TopicDoc.Entries` slice across all ~500 topics even when a write mutates only a single topic, creating multi-megabyte heap churn per whiteboard update.
3. **Full `timelineViewFacts` and `displayProjectionLocked` recomputation:** Board queries and renders recompute `timelineViewFacts` and full display projections across every topic instead of caching per-topic facts keyed by topic revision/generation and updating projections incrementally.

## Decisions

- **(3841)=a (parallel backend optimization track 3 of 3):** Implement generation-cached `stateEvents`/`PeekNotify`, copy-on-write (CoW) immutable `TopicDoc.Entries` slices, and per-topic cached `timelineViewFacts` + incremental `displayProjectionLocked` in an isolated worktree independent of `wsdashboard` and `wsauditstore`.
- **Generation-cached `stateEvents` and `PeekNotify`:**
  - Cache derived `stateEvents` and `PeekNotify` results on `BoardDB` keyed by the board's monotonic generation counter (invalidated incrementally on writes).
  - Avoid calling `ensureFullLocked` on `PeekNotify` when cached notification state already covers the current generation.
- **Copy-on-Write (CoW) `TopicDoc.Entries`:**
  - Treat committed `TopicDoc.Entries` slices (and immutable entry structs within them) as shared immutable backing slices in `State.clone()` and `BoardDB.UpdateWithBundles` (`board_db_write.go:76,90`).
  - Only allocate/copy the `Entries` slice (with clipped capacity `entries[:len:len]` so `append` never aliases across snapshots!) for the specific topic(s) actually mutated in an update transaction.
- **Per-topic `timelineViewFacts` and incremental `displayProjectionLocked`:**
  - Cache `timelineViewFacts` per topic keyed by that topic's revision/entry count, and update `displayProjectionLocked` incrementally for changed topics rather than scanning all 500 topics on every update.
- **Compatibility tier: T0 transparent.** Purely in-memory Go caching and CoW slice sharing inside `internal/wswhiteboard`; SQLite schema, JSON/XML wire output, MCP `whiteboard.query`/`whiteboard.update` contracts, and rendered HTML/JSON stay byte-identical.
- **Rejected:** Mutable in-place updates without `entries[:len:len]` capacity clipping (risks silent cross-snapshot slice aliasing on rollback/failed batch); changing whiteboard SQLite schema or external wire format.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- **CoW rollback safety:** Failed or partial `UpdateWithBundles` transactions MUST leave the committed `State` and all shared `TopicDoc.Entries` slices completely untouched (enforce 3-index slice capacity clipping `s[:n:n]` and verify with mutation/rollback `-race` tests).
- Preserve exact deterministic ordering and byte-for-byte output parity of `stateEvents`, `PeekNotify`, `queryEntriesLocked`, `timelineViewFacts`, and `displayProjectionLocked` across all existing whiteboard golden/contract tests.

## Phases

### Phase 1: Generation-Cached Events/PeekNotify, CoW Cloning, and Incremental Topic Projections

1. **Generation-cached `stateEvents` and `PeekNotify` (`internal/wswhiteboard/`):**
   - Add generation-keyed caches on `BoardDB` for `stateEvents` and `PeekNotify`, avoiding `ensureFullLocked` and 6× full-board rescans when board generation is unchanged.
   - Maintain cache validity across write commits, batch updates, and `whiteboard.load` / reload paths.
2. **CoW `TopicDoc.Entries` sharing (`board_db_write.go:76,90`, `topic_state.go` / clone helpers):**
   - Share immutable `TopicDoc.Entries` slices across `State.clone()` using 3-index full-slice expressions (`[:len:len]`) so unmutated topics incur zero entry-slice allocation and mutated topics copy only their own slice before mutation.
   - Audit every in-place mutation of `TopicDoc` fields and entry elements to guarantee copy-before-mutate safety on both commit and rollback paths.
3. **Per-topic `timelineViewFacts` cache and incremental `displayProjectionLocked`:**
   - Cache `timelineViewFacts` per topic by topic revision and update `displayProjectionLocked` incrementally for dirty topics on commit (falling back to full rebuild on load/schema reset).
4. **Tests, benchmarks, and verification (`w5090`):**
   - Unit + `-race` tests verifying: `PeekNotify` and `stateEvents` hit cache without `ensureFullLocked` on unchanged generation and immediately reflect mutations; CoW clone rollback leaves prior snapshot immutable under concurrent reads (`-race`); incremental `displayProjectionLocked` / `timelineViewFacts` match full-recompute output identically across a 500-topic fixture; benchmark confirming major alloc/op and ns/op reduction on 500-topic single-topic update and `PeekNotify`.
   - Run `go vet ./...` and `go test -race ./internal/wswhiteboard` on `w5090` (skipping unfiltered `-tags browser` per fast-verification policy).
