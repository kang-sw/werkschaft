---
title: "대시보드 레일 스냅샷 캐시 보존·행 투영 비용 절감 및 단일 잠금 하위 트리 조회"
related:
  261214-refactor-wsauditstore-metadata-retention-and-timeslice: parallel backend pprof track
  261214-refactor-wswhiteboard-generation-cache-and-cow-clone: parallel backend pprof track
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: fdd53229fd5c5a13
sage-review-completeness-reviewed: fdd53229fd5c5a13
---

# Dashboard Rail Snapshot Cache Preservation, Row Projection Cost Reduction, and Single-Lock ChildrenTree

## Background

A live 30-second Go CPU/alloc pprof capture on the Office PC daemon (`PID 34764`, ~270 active/recent sessions) identified three compounding hot-path churn loops in the dashboard session rail and agent runner:

1. **Unconditional snapshot cache invalidation on `freshSnapshots` and sweep/read paths (`agents-plugin-tool/internal/wsdashboard/rail.go#L139-L143`):**
   - When `r.freshSnapshots` is set, `railBaseView` unconditionally calls `r.snapshots.Invalidate` across all indexed sessions. The flag is set by initial document reads (`page_routes.go#L484`), fragment switches (`fragment_switch_read.go#L17`), fresh SSE renders (`sse.go#L406`), and the hiring roster `sessionRoster` (`session_hire_routes.go#L226`). SSE `railPageSource` (`rail.go#L342-L344`) keeps it false.
   - Sweep and read paths also invalidate `SnapshotCache` validation (`FileCache.InvalidateUnder`) unconditionally, forcing repeated stat/revalidation work: `agents-plugin-tool/internal/wsdashboard/agent_sessions.go#L429,L460`, `agents-plugin-tool/internal/mcp/dashboard_sessions.go#L1071`, `agents-plugin-tool/internal/mcp/dashboard_sessions_sweep.go#L108`.
2. **Repeated full row projection and unbounded registration cache:**
   - `Index.projectRows` (`agents-plugin-tool/internal/wsdashboard/index.go#L1216-L1226`) recomputes the entire session row projection on every `Sessions()` / `sessionRows()` call (`#L1142,L1213`). This is by design per `#L1208-L1209`.
   - `registrationCache.entries` (`agents-plugin-tool/internal/wsdashboard/registry.go#L279-L282,L358-L361,L403-L406`) grows without bound.
   - `expireSessionForSweep` (`agents-plugin-tool/internal/mcp/dashboard_sessions.go#L1051-L1077`, called from `dashboard_sessions_sweep.go#L46`) marks shared records expired and invalidates caches. That triggers file re-stats under Windows AhnLab V3, where every file stat costs 10–100×.
3. **N+1 locking in `seedSpawnRows` / `(*Runner).Children` (`agents-plugin-tool/internal/wsagent/spawn.go#L591-L617`, `spawn_live.go#L134-L150,L154-L327`):** Walking a parent session's descendant tree via `SpawnTree(..., c.r.Children)` (`spawn_live.go#L193`) acquires and releases `r.mu` once per parent node (`O(N)` lock round-trips). The walk also allocates un-sized slices while copying open child states via `c.memoryState()` (`runner_conv_state.go#L92`).

## Decisions

- **(3841)=a (parallel backend optimization track 1 of 3):** Implement these changes in an isolated worktree independent of `wsauditstore` and `wswhiteboard`: dashboard rail snapshot cache preservation, `projectRows` per-row cost reduction, single-`r.mu`-BFS `(*Runner).ChildrenTree`, bounded `registrationCache.entries`, and hosted-only sweep re-stat elimination. (3854), (3855), (3856), and (3858) narrow the drafted scope as recorded below.
- **Snapshot cache preservation:**
  - **(3854) Narrowed `freshSnapshots` rail invalidation:** A dedicated reader flag, set only by the hiring roster (`session_hire_routes.go#L226`), keeps the all-session read-through at `rail.go#L139-L143`. This preserves `9f2b1a14c2` / `TestHiringRoster`.
    - Initial document reads (`page_routes.go#L484`), fragment switches (`fragment_switch_read.go#L17`), and fresh SSE renders (`sse.go#L406`) stop invalidating every rail session. They invalidate only the target session (`page_reader.go#L78-L80`), and rail rows reuse the version-validated `railInputs`.
    - Accepted latency: after this change, a non-target rail row written by an external standalone `ws-mcp` is no longer force-refreshed on page load. It converges through a nudge, the `RefreshKnown` directory-stamp backstop (`DefaultPollInterval`, `index.go#L19-L20,L587-L605`), or a sweep, the same path SSE renders already use. Record this latency in the Result.
    - Rejected: removing the rail invalidation entirely (reverses `9f2b1a14c2`); leaving `rail.go#L139-L143` untouched (keeps the all-session invalidation on every page load and session switch).
  - **(3856) Hosted-only sweep invalidation skip:** Sweep reads (`agent_sessions.go#L425-L429`, `mcp/dashboard_sessions.go#L1051-L1077`) skip `SnapshotCache.Invalidate`, and any other sweep expiry proven redundant below, only for hosted sessions.
    - "Hosted" means a live slot owned by this daemon at sweep time: the `agentSessions` hosted callback (`agent_sessions.go#L406-L408,L430`), wired to `d.live.hasOwner` (`daemon_start.go#L435`, `live_hosted.go#L151-L157`). It does not mean the persisted `Registration.Hosted` flag (`registry.go#L114-L118`). A handed-off or stopped hosted lead keeps `Hosted=true` with no live slot, and an external `ws-mcp` may then write its snapshot (`mcp/live_snapshot.go#L1187-L1200`). The sweep path passes this predicate down into `ReadSessionSweep`, including to the MCP-layer `expireSessionForSweep`, which has no slot table of its own.
    - The skip applies only in sweep context (`sweep != nil`). `agentSessions.readSession` (`agent_sessions.go#L429`) also runs for non-sweep reads, and those keep their invalidation.
    - Precondition, proved per cache: the implementation proves that every hosted write reaching that cache also reaches `ReadLiveSession`/`Invalidate` (`agent_sessions.go#L460`, `mcp/dashboard_sessions_sweep.go#L108`) or an equivalent nudge. Any cache that fails the proof keeps its sweep expiry. `expireSessionForSweep` (`mcp/dashboard_sessions.go#L1055-L1077`) touches shared session records, `records.InvalidateUnder`, `ticketDirs`, and `images` in addition to `SnapshotCache`. The expected outcome is that only `SnapshotCache.Invalidate`/`FileCache` revalidation is skipped for hosted sessions. The cheap expire-only record, `ticketDirs`, and `images` expiry stays, because a hosted agent may move tickets or write images through shell/file tools without a nudge.
    - Non-hosted sessions, including external standalone `ws-mcp` writers, keep the `(3789)`/`(3795)` stat revalidation from `261213-feat-session-record-cache-revalidation-and-sweep-stat-dedup` unchanged.
    - Rejected: removing sweep invalidation for all sessions (supersedes `(3789)`/`(3795)`, and external-writer changes would go undetected until a nudge); leaving the sweep paths untouched.
  - **(3853) `liveHits` telemetry:** Add an additive `SnapshotCache.LiveHits() int64` accessor. It counts `SnapshotCache.read` calls served from the in-memory `SetLive` snapshot (`snapshot_cache.go#L127-L134`) without touching `FileCache`.
    - Publish it under new metric keys: `snapshot_cache_live_hits` (`self_metrics.go#L255`, `stream_stats.go#L77`) and `source_snapshot_cache_live_hits` (`mcp/dashboard_sessions.go#L1039`).
    - `Counts() (hits, misses int64)` (`snapshot_cache.go#L448-L453`) and the existing metric keys stay unchanged.
    - Rejected: widening `Counts()` to three results (rewrites all three call sites and their existing key assignments for no added information).
- **Row projection & registration cache:**
  - **(3855) `projectRows` stays uncached:** `Index.projectRows` (`index.go#L1216-L1226`) keeps deriving effective closure, `OwnedLive`, `Live`, and `Lifecycle` on every call (`5b93f526a9`, `index.go#L1208-L1209`).
    - Its per-row cost drops instead. For example, `effective` (`index.go#L220-L228`) formats `now` once per `sessionRows()` call instead of once per owned-live row. Allocations are measured before and after.
    - Rejected: an exact deadline-bounded cache keyed by a new Runner closure revision (reverses `5b93f526a9` for an unmeasured gain); the drafted coarse `(rowRev, timeBucket)` cache (serves stale `Live`/`Lifecycle` inside a bucket).
  - **(3857) Registration cache bound:** Bound `registrationCache.entries` (`registry.go#L279-L282,L358-L361,L403-L406`) by membership. The live entry count then tracks the on-disk registry size, not every path ever read.
    - Drop entries whose session directory `PruneRegistrations`/`RemoveRegistration` removed (existing `forgetRegistration` calls, `registry.go#L299-L304,L518,L535,L599`, `session_archive.go#L361`).
    - Drop entries the `Index` forgot. This needs a new hook: Index row removal (`index_registration.go#L61-L67`) and the daemon session-forget hook (`daemon_runtime.go#L46-L64`) do not touch `registrationCache` today.
    - A full `ReadRegistrations` scan drops entries it did not see. `registrationCache` is one process-global map keyed by full path across every state dir, so the drop is limited to entries under the scanned dir's `sessions/` prefix. It happens only on full scans, never on name-subset reads such as `readRegistrationsDetailedNames`.
    - Rejected: a fixed-size LRU cap (`ReadRegistrations` reads every registration, so any cap below the registry size thrashes and re-parses on every scan).
- **Single-lock `(*Runner).ChildrenTree(parent)`:**
  - Add `(*Runner).ChildrenTree(parent string)` in `agents-plugin-tool/internal/wsagent/`, following the lock discipline of `(*Runner).Children` (`spawn.go#L591-L617`) and `Subtree` (`exec_lifecycle.go#L469-L543`):
    - Under one `r.mu.Lock()`, perform a single BFS across `r.childrenIndex`. Collect open `*conv` pointers and closed snapshots via `closedRecordLocked` (`runner_closed_cache.go#L63`) + `memoryClosedState` (`runner_state.go#L202`), preserving the `LiveExec` parked rule.
    - Release `r.mu` **before** calling `c.memoryState()` (`runner_conv_state.go#L92`). It acquires `c.mu` and intentionally passes `checkKey=false` to skip `LeadKeys.EnsureLead`. Never hold `r.mu` across `c.mu`.
  - `ChildrenTree` inherits these behaviors of the current per-node walk:
    - Closed children evicted past the 256-entry cold cap are silently omitted (`runner_closed_cache.go#L63-L69`, `runner_state.go#L202-L213`; both are memory-only, so one `r.mu` across the BFS is safe, as in `Subtree`).
    - Kept closed children still trigger `scheduleClosedHydration` (`spawn_live.go#L287-L289`).
    - Siblings stay sorted by `(CreatedAt, ID)` (`spawn.go#L610-L615`).
  - `seedSpawnRows` (`spawn_live.go#L154-L327`) replaces its per-node `SpawnTree(..., c.r.Children)` walk (`spawn_live.go#L193`) with `ChildrenTree`.
  - **(3858) No new topology gate:** `seedSpawnRows` stays gated by the existing `c.spawnDirty` flag and its 1-second trailing throttle (`spawn_live.go#L155-L172`). `spawnDirty` is set on every child event, including status-only transitions (`runner_conv.go#L873`, `runner_conv_state.go#L629`).
    - Rejected: a topology-only gate on `Runner.descendantRev` (`runner.go#L567`), which would skip child `Status`/`LiveExec`/`Held` updates.
    - Rejected: caching the descendant ID tree keyed by `descendantRev` (saves little once `ChildrenTree` makes the walk one lock round-trip).
- **Compatibility tier: T0 transparent.** The changes are purely in-process daemon caching, internal Go API additions (`ChildrenTree`, `LiveHits`), and additive internal diagnostics metric keys. There are zero wire, MCP schema, `/mcp` hello, on-disk store, or manifest format changes.
- **Rejected:** Holding `r.mu` while invoking `c.memoryState()` (violates `wsagent` lock ordering); combining dashboard rail, `wsauditstore`, and `wswhiteboard` into one monolithic serial ticket (slower delivery and higher merge-conflict risk).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Strict lock ordering: no `wsagent` path may hold `r.mu` across any per-conversation `c.mu` call (`c.memoryState()`).
- Preserve `LiveExec` parked-child visibility, deterministic `(CreatedAt, ID)` sibling ordering, and live session status freshness whenever a session mutates. No cache may serve stale active/error state after a real state transition.
- Landing-order coordination: `261212-feat-session-index-hot-archive-buckets-and-lazy-load` Phase 2 retires `PruneRegistrations` in favor of indexed expiry deletion. Whichever of the two tickets lands second makes that new deletion path call `forgetRegistration`, so the (3857) membership bound holds.
- Preserve the hiring roster's all-session read-through (`9f2b1a14c2`) and non-hosted sweep stat revalidation (`(3789)`/`(3795)`).
- Follow `ai-docs/manuals/performance.md` Windows V3 discipline: measure syscall/stat reduction and cache hit rate before/after.

## Prior Decisions

- 261213-feat-session-record-cache-revalidation-and-sweep-stat-dedup (2026-12-13, Decisions): "For periodic safety-sweep reads (ReadSessionSweep), replace pre-read sessionRecordCache deletion with expire-only invalidation (expireSessionForSweep); SnapshotCache.Invalidate stays on sweep reads unchanged." — bearing: constrains (narrowed to hosted sessions only by (3856))
- 5b93f526a9 (2026-12-12, commit): "Project and ReplyID are the complete stable sort key; never cache effective closure, OwnedLive, Live or Lifecycle." — bearing: constrains (kept by (3855))
- 261213-bug-agent-alive-exec-wait-and-active-descendants (2026-12-14, Result): "A new in-process State.LiveExec (json:\"-\") feeds SpawnAgentEvent.Alive and seedSpawnRows; r.subtreeSummary is a single cycle-safe BFS" — bearing: constrains
- b9469c415c (2026-12-12, commit): "Bounded seedSpawnRows to known rows, protected rows plus ancestors, and the newest FinishedAgentCap remaining open rows." — bearing: constrains
- 25cc60f480 (2026-12-08, commit): "Adds closed/unviewed idle TTL (15m) + LRU cap (128) on SnapshotCache.files protecting hosted/fresh/index-active/viewed snapshots with zero disk I/O on cleanup/active reads and no rail reload storms" — bearing: constrains
- d2655ebf71 (2026-11-29, commit): "Batched wslive.Batch retain fixpoint skip in seedSpawnRows (15.3x faster), scrubber.scrub pre-check, and SnapshotCache.setLive idle-heartbeat dedupe (12.9x faster). Zero growth to wslive/state.go." — bearing: supports
- 794512e4e5 (2026-11-28, commit): "ReadRegistration stats the file on every call and reuses the parsed row by metadata; WriteRegistration, RemoveRegistration and PruneRegistrations drop the entry explicitly." — bearing: constrains
- 9f2b1a14c2 (2026-11-17, commit): "TestHiringRoster failed when its explicit freshSnapshots query was served by the incremental input cache. Honor fresh read-through for that query instead of trusting stale admission evidence." — bearing: constrains (kept by (3854))

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/rail.go, page_reader.go, session_hire_routes.go, agent_sessions.go, registry.go, index.go, index_registration.go, daemon_runtime.go, snapshot_cache.go, self_metrics.go, stream_stats.go; agents-plugin-tool/internal/mcp/dashboard_sessions.go, dashboard_sessions_sweep.go; agents-plugin-tool/internal/wsagent/spawn.go, spawn_live.go |
| scope.surface | cross-module | SnapshotCache, Index, registrationCache, pageReader in internal/wsdashboard; DashboardSessionSource in internal/mcp; Runner.ChildrenTree in internal/wsagent |
| scope.new_public_symbol | yes | Runner.ChildrenTree in internal/wsagent; SnapshotCache.LiveHits in internal/wsdashboard (3853) |
| scope.new_type_contract | no | Counts() signature unchanged (3853); no new persisted or wire type |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/file_cache_test.go, index_rows_cache_test.go, rail_test.go, registration_cache_test.go; agents-plugin-tool/internal/mcp/dashboard_sessions_sweep_test.go; agents-plugin-tool/internal/wsagent/spawn_io_test.go, spawn_selection_test.go, record_batch_test.go |
| complexity.reuse_points | confirmed | Runner.Subtree BFS lock pattern in exec_lifecycle.go, closedRecordLocked in runner_closed_cache.go, memoryClosedState in runner_state.go, memoryState in runner_conv_state.go, FileCache.Counts in file_cache.go, page_reader.go target-only invalidation |
| complexity.side_effect_risk | high | alters snapshot invalidation on page/fragment reads, hosted sweep freshness, and wsagent r.mu/c.mu lock ordering |
| risk.correctness | high | r.mu vs c.mu lock ordering in ChildrenTree; a hosted snapshot write path that bypasses ReadLiveSession would go stale without sweep invalidation |
| risk.fit | moderate | spans internal/wsdashboard, internal/mcp, and internal/wsagent across existing FileCache, Index, and SpawnTree seams |
| risk.test | moderate | requires -race concurrency tests for ChildrenTree plus Windows V3 stat-reduction assertions on w5090 |
| risk.security_or_contract | moderate | rail.go freshSnapshots serves sessionRoster admission checks and sweep invalidation guards external registration/snapshot freshness |

## Phases

### Phase 1: Rail Cache Preservation, Row Projection Cost, and Single-Lock ChildrenTree

1. **SnapshotCache preservation & telemetry (`agents-plugin-tool/internal/wsdashboard/`, `agents-plugin-tool/internal/mcp/`):**
   - Add the hiring-roster-only all-session read-through flag per (3854). Page, fragment-switch, and fresh SSE reads invalidate only their target session.
   - Per (3856), pass the daemon-owned-live-slot predicate into `ReadSessionSweep`. Audit, cache by cache, whether every hosted write to that cache reaches `ReadLiveSession`/`Invalidate` or a nudge. Then, in sweep context only and for hosted sessions only, skip `SnapshotCache.Invalidate` and every other expiry that passed the audit (`agent_sessions.go#L425-L429`, `mcp/dashboard_sessions.go#L1051-L1077`). Non-hosted sessions and unproven caches keep the current behavior.
   - Add `SnapshotCache.LiveHits()` per (3853). Publish `snapshot_cache_live_hits` (`self_metrics.go#L255`, `stream_stats.go#L77`) and `source_snapshot_cache_live_hits` (`mcp/dashboard_sessions.go#L1039`) next to the existing hit/miss keys, leaving `Counts()` unchanged.
2. **Row projection cost & registration cache bounding (`agents-plugin-tool/internal/wsdashboard/`):**
   - Reduce `Index.projectRows` (`index.go#L1216-L1226`) per-row cost without caching its derived fields (3855). For example, format `now` once per call in `effective` (`index.go#L220-L228`).
   - Bound `registrationCache.entries` by membership per (3857). Entries for paths that were pruned or removed, that the `Index` forgot, or that a full scan did not see are dropped.
3. **Single-lock `ChildrenTree` (`agents-plugin-tool/internal/wsagent/`):**
   - Implement `(*Runner).ChildrenTree(parent)`:
     - Under one `r.mu`, walk the index once by BFS, take closed-child snapshots, and apply the `LiveExec` check.
     - Release `r.mu`, then call `c.memoryState()` on the collected open `*conv` pointers.
     - Sort siblings deterministically by `(CreatedAt, ID)`.
   - Switch `seedSpawnRows` (`spawn_live.go#L193`) to `ChildrenTree`, keeping the existing `spawnDirty` gate and throttle unchanged (3858).
4. **Tests and verification (`w5090`):**
   - Unit + `-race` tests proving:
     - `LiveHits() > 0` across repeated rail renders, and rail rows still reflect immediate session state mutations.
     - The hiring roster still reads every rail session through (`TestHiringRoster`), while page/fragment-switch reads invalidate only their target.
     - A non-target external write still surfaces through the nudge or `RefreshKnown` stamp path.
     - Sessions with a daemon-owned live slot perform no snapshot stat on sweep.
     - Non-hosted sessions, and `Hosted=true` sessions without a live slot, still detect an external on-disk snapshot write on the next sweep.
     - Hosted sessions still pick up ticket/image changes made without a nudge.
     - `projectRows` output is identical before and after the cost reduction, with a benchmark showing the allocation drop.
     - `registrationCache` size tracks registry membership across prune, remove, Index forget, and full scans, and a full scan of one dir never drops another dir's entries.
     - `ChildrenTree` matches recursive `Children` output identically, including deep trees, closed children, and `LiveExec` parked children, with zero lock-order violations under `-race`.
   - Measure stat counts and cache hit rates before/after per `ai-docs/manuals/performance.md`.
   - Run `go vet ./...` and `go test -race ./internal/wsagent ./internal/wsdashboard ./internal/mcp` from `agents-plugin-tool` on `w5090`. Unfiltered `-tags browser` runs stay skipped per the fast-verification policy.
