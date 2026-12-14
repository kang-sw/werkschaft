---
title: "대시보드 레일 스냅샷 캐시 보존·행 투영 캐싱 및 단일 잠금 하위 트리 조회"
related:
  261214-refactor-wsauditstore-metadata-retention-and-timeslice: parallel backend pprof track
  261214-refactor-wswhiteboard-generation-cache-and-cow-clone: parallel backend pprof track
---

# Dashboard Rail Snapshot Cache Preservation, Row Projection Cache, and Single-Lock ChildrenTree

## Background

A live 30-second Go CPU/alloc pprof capture on the Office PC daemon (`PID 34764`, ~270 active/recent sessions) identified three compounding hot-path churn loops in the dashboard session rail and agent runner:

1. **Unconditional snapshot cache invalidation on every rail render (`rail.go:141`):** `freshSnapshots` unconditionally calls `r.snapshots.Invalidate` across all ~270 sessions, plus sweep/read paths (`agent_sessions.go:429,460`, `dashboard_sessions.go:1071`, `dashboard_sessions_sweep.go:108`) bypass or drop valid cached snapshots, causing repeated disk/metadata rebuilds and negating `SnapshotCache`.
2. **Repeated full row projection and unbounded registration cache:** `Index.projectRows` recomputes the entire session row projection even when neither underlying row revision nor coarse time bucket changed, `registrationCache.entries` (`registry.go:358,404`) grows without bound, and `expireSessionForSweep` triggers unnecessary file re-stats under Windows AhnLab V3 (where every file stat costs 10–100×).
3. **N+1 locking in `seedSpawnRows` / `(*Runner).Children` (`wsagent/spawn.go:592-615`):** Walking a parent session's descendant tree acquires and releases `r.mu` once per parent node (`O(N)` lock round-trips) and allocates un-sized slices while copying open child states via `c.memoryState()`, even when spawn topology has not changed.

## Decisions

- **(3841)=a (parallel backend optimization track 1 of 3):** Implement dashboard rail snapshot cache preservation, `projectRows` caching, single-`r.mu`-BFS `(*Runner).ChildrenTree`, spawn-generation gating on `seedSpawnRows`, bounded `registrationCache.entries`, and sweep re-stat elimination in an isolated worktree independent of `wsauditstore` and `wswhiteboard`.
- **Snapshot cache preservation:**
  - Remove unconditional `r.snapshots.Invalidate` loops in `rail.go:141` (`freshSnapshots`) and redundant invalidations in sweep/read paths (`agent_sessions.go:429,460`, `dashboard_sessions.go:1071`, `dashboard_sessions_sweep.go:108`), invalidating only on actual session mutation/generation advance or TTL/eviction.
  - Add `liveHits` telemetry to `SnapshotCache.Counts()` so live canary metrics prove cache hit rate directly.
- **Row projection & registration cache:**
  - Cache `Index.projectRows` keyed by `(rowRev, timeBucket)` so repeated rail reads within the same revision and relative-time bucket reuse projected rows without recomputation.
  - Bound `registrationCache.entries` (`registry.go:358,404`) with deterministic eviction and avoid unnecessary `expireSessionForSweep` file re-stats on unchanged cached entries.
- **Single-lock `(*Runner).ChildrenTree(parent)` & spawn-gen gating:**
  - Add `(*Runner).ChildrenTree(parent string)` in `internal/wsagent/` following the exact lock discipline of `(*Runner).Children` (`spawn.go:592-615`) and `Subtree` (`exec_lifecycle.go:469-543`): perform a single BFS across `r.childrenIndex` under one `r.mu.Lock()`, collecting open `*conv` pointers and closed snapshots via `closedRecordLocked` (`runner_closed_cache.go:63`) + `memoryClosedState` (`runner_state.go:202`) while preserving the `LiveExec` parked rule; release `r.mu` **before** calling `c.memoryState()` (which acquires `c.mu` and intentionally passes `checkKey=false` to skip `LeadKeys.EnsureLead`). Never hold `r.mu` across `c.mu`.
  - Gate `seedSpawnRows` with a runner spawn-topology generation counter so unchanged subtrees skip redundant rebuilds.
- **Compatibility tier: T0 transparent.** Purely in-process daemon caching, internal Go API addition (`ChildrenTree`), and internal metrics counter (`liveHits`); zero wire, MCP schema, `/mcp` hello, on-disk store, or manifest format changes.
- **Rejected:** Holding `r.mu` while invoking `c.memoryState()` (violates `wsagent` lock ordering); combining dashboard rail, `wsauditstore`, and `wswhiteboard` into one monolithic serial ticket (slower delivery and higher merge-conflict risk).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/ws-mcp.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Strict lock ordering: no `wsagent` path may hold `r.mu` across any per-conversation `c.mu` call (`c.memoryState()`).
- Preserve `LiveExec` parked-child visibility, deterministic `(CreatedAt, ID)` sibling ordering, and live session status freshness whenever a session mutates (cache must never serve stale active/error state after a real state transition).
- Follow `ai-docs/manuals/performance.md` Windows V3 discipline: measure syscall/stat reduction and cache hit rate before/after.

## Phases

### Phase 1: Rail Cache Preservation, Row Projection Cache, and Single-Lock ChildrenTree

1. **SnapshotCache preservation & telemetry (`internal/wsdashboard/`):**
   - Audit and remove unconditional `r.snapshots.Invalidate` in `rail.go:141` and redundant invalidations in `agent_sessions.go:429,460`, `dashboard_sessions.go:1071`, `dashboard_sessions_sweep.go:108`, ensuring mutation sites invalidate only affected session keys.
   - Expose `liveHits` in `SnapshotCache.Counts()` and surface it alongside existing cache counts in metrics/diagnostics.
2. **Row projection & registration cache bounding (`internal/wsdashboard/`):**
   - Cache `Index.projectRows` per `(rowRev, timeBucket)` with safe invalidation on any row mutation.
   - Bound `registrationCache.entries` (`registry.go:358,404`) and eliminate redundant `expireSessionForSweep` `os.Stat` calls on unchanged sessions.
3. **Single-lock `ChildrenTree` and spawn-gen gating (`internal/wsagent/`, `internal/wsdashboard/`):**
   - Implement `(*Runner).ChildrenTree(parent)` doing a single `r.mu` BFS index walk + closed-child snapshot + `LiveExec` check, releasing `r.mu` before calling `c.memoryState()` on collected open `*conv` pointers, sorting deterministically by `(CreatedAt, ID)`.
   - Expose a monotonic spawn-topology generation counter on `Runner` and gate `seedSpawnRows` in `wsdashboard` so unchanged topologies skip rebuilds.
4. **Tests and verification (`w5090`):**
   - Unit + `-race` tests proving: `SnapshotCache` records `liveHits > 0` across repeated rail renders and still reflects immediate session state mutations; `projectRows` reuses cached output within `(rowRev, timeBucket)` and recomputes on revision or bucket advance; `registrationCache` stays bounded; `ChildrenTree` matches recursive `Children` output identically (including deep trees, closed children, `LiveExec` parked children, and zero lock-order violations under `-race`).
   - Run `go vet ./...` and `go test -race ./internal/wsagent ./internal/wsdashboard` on `w5090` (skipping unfiltered `-tags browser` per fast-verification policy).
