---
title: "wsagent 스폰 이벤트 슬라이스 사전 할당 및 seedSpawnRows 스크래치 재사용"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 82afcfdd987f16c5
sage-review-completeness-reviewed: 82afcfdd987f16c5
promoted: 2027-01-01
---

# Preallocate SpawnAgentEvents and Reuse Bounded Scratch in seedSpawnRows

## Background

Lead-supplied Canary #144 memory profiling on Home Mac (`0.57.3-dev @ eabdff54c418`) flagged recurring transient allocations in `wsagent` spawn-event projection (original measurement artifact not independently re-run during ticket authoring). Source grounding at ticket worktree HEAD `39ed99d9f4ae` (byte-identical to `v0.57.1` `60208b08d968` for `internal/wsagent/spawn_live.go`, `spawn_projection.go`, `spawn_seed.go`, `idle_churn_test.go`, `record_batch_test.go`, and `internal/mcp/worker_live.go`) confirmed two avoidable allocation sites in `agents-plugin-tool/internal/wsagent/spawn_live.go`:

1. **`SpawnAgentEvents` slice growth (`spawn_live.go:92-108`):** Initializes the output slice with capacity `1` and grows via `append` over `Observations`, triggering intermediate slice reallocations. The current implementation returns an independent event-slice backing array; external callers at `agents-plugin-tool/internal/mcp/worker_live.go:30,44` consume it. This does not imply deep ownership of every nested pointer.
2. **Per-tick allocations in `seedSpawnRows` (`spawn_live.go:192-362`):** Runs on the owning conversation loop or before it starts (`spawn_live.go:190-191`). Clean or throttled calls return first (`:193-204`); eligible passes allocate fresh intermediate maps, slices, and event buffers before reaching the identical-projection fast path (`spawn_live.go:349`).

Existing storage declarations identify the owner sites: `conv` is defined in `agents-plugin-tool/internal/wsagent/runner_conv.go:31`, with spawn scheduling fields at `:632-636`; retained seed projection fields are on `liveWriter` in `record_live.go:39-46`. `spawn_seed.go:13-35` declares only per-pass `spawnNode` metadata, not a persistent scratch owner. Existing callback wiring is `runner_conversation.go:489` -> `record_live.go:25-26` -> `snapshot_throttle.go:70-71`. Decision (11004) permits exactly one private scratch field beside spawnTimer in runner_conv.go; all other cited owner/callback sites remain read-only.

## Decisions

- **Strict T0 compatibility against `v0.57.1` (`60208b08d968`):** Pure internal allocation-reduction refactor within `agents-plugin-tool/internal/wsagent/`. Preserve exact projected event content, ordering, deduplication, equality semantics, immutable evidence from `spawn_projection.go:25`, reducer-retained `Observed`/`RawMessage` ownership, and all wire/on-disk formats.
- **Exact-capacity preallocation for public `SpawnAgentEvents` (`spawn_live.go:92-108`):** Preallocate exact capacity `1 + len(Observations)` (or exact needed length) and return a freshly allocated, caller-owned slice so external callers (`mcp/worker_live.go:30,44`) keep independent event-slice backing arrays while preserving existing nested-pointer and value semantics.
  - **Rejected:** Returning a pooled or scratch-backed slice from public `SpawnAgentEvents` — breaks ownership isolation for callers retaining or mutating returned slices.
- **Internal append-into helper and bounded cleared scratch reuse for `seedSpawnRows` (`spawn_live.go:192-362`):**
  - Factor out an internal append-into helper (e.g., `appendSpawnAgentEvents`) used by both `SpawnAgentEvents` (passing an exact-preallocated fresh slice) and `seedSpawnRows` (passing conversation-loop-owned scratch storage).
  - Reuse a conversation-loop-owned scratch struct across `seedSpawnRows` ticks, clearing retained element references (`clear(...)` before slicing to `[:0]` and clearing maps) after each tick so no pointers, strings, or evidence remain pinned.
  - Bound scratch retention with separate explicit descendant-sized and kept-row/event-sized steady-state limits per (11005), dropping/replacing containers after oversized bursts so one-time spikes never pin oversized scratch storage for the conversation's lifetime.
  - Never mutate immutable evidence (`spawn_projection.go:25`) or alias scratch storage into reducer-retained state (`Observed`, `RawMessage`, stored projection rows): reuse only outer event storage per (11008). Preserve fresh payloads and the existing independent evidence snapshots; copy only where mutable scratch would otherwise escape into retained state. The identical-projection fast path (`spawn_live.go:349`) reduces reusable-container allocations while retained state stays isolated from mutable scratch.
  - **Rejected:** Process-wide `sync.Pool` across conversations (adds cross-conversation data-leak risk and pool overhead where `seedSpawnRows` already executes on one conversation loop) or uncapped scratch reuse (violates `performance.md` bounded retention).
- **Warmed `seedSpawnRows` benchmark verification:** Measure allocation reduction on a warmed `seedSpawnRows` identical-projection benchmark (building on or complementing `idle_churn_test.go:98`), not solely `record_batch_test.go:58`.

- **(11004), confirmed:** Add only one unexported private scratch field on `conv` beside `spawnTimer` in `agents-plugin-tool/internal/wsagent/runner_conv.go:632-636`. Keep the scratch type and all scratch/helper logic in `spawn_live.go`, optional `spawn_seed.go`, or new internal scratch/test files. The lead confirmed zero collision with all active/queued siblings, including Track C #2; this exception permits no other `runner_conv.go` edits.
  - **Rejected:** Option B, a field on `liveWriter` in `record_live.go` — overlaps Track C #2's optional edit scope.
  - **Rejected:** Option C, dropping cross-tick reuse — defeats the required `seedSpawnRows` allocation reduction.

- **(11005), technical:** Use separate explicit retention limits for descendant-sized containers (`nodes`, `seen`, `queue`, `keep`, `protectedKeep`, `relevant`) and kept-row/event-sized containers (`known`, `rows`, `order`, `events`). Treat the existing 2,000-descendant `BenchmarkIdleSeedSpawnRows` fixture as steady state for descendant-container reuse, rather than as an oversized burst. Record the concrete per-family limits and warmed/burst evidence in the implementation result. Reject/drop containers that exceed their family's limit after a burst; for maps, track the observed entry high-water mark rather than assuming Go exposes bucket capacity.
  - **Rejected:** One cap sized only for kept rows — the named fixture has 2,000 descendants and few retained rows, so descendant buffers would be discarded on every eligible pass.
- **(11006), technical:** Reduce allocations from reusable intermediate containers on eligible identical-projection passes; do not require zero allocations from `AgentRows`, `memoryState`, evidence snapshots, or fresh batch JSON.
  - **Rejected:** Claiming elimination of all map/slice/event allocations on the warm path — unchanged functions outside the edit set still allocate.
- **(11007), technical:** Keep the current `collectSpawnNodes(root)` and `selectSpawnNodes(nodes, known)` call shapes as wrappers if scratch-aware internal variants are introduced. Existing direct-call tests remain unchanged.
  - **Rejected:** Changing those existing signatures to require scratch — `spawn_io_test.go:148,166-167` calls them directly.
- **(11008), technical:** Reuse the outer event slice only; keep fresh `Batches` arrays, `RawMessage` bytes and `Observed` values out of mutable scratch. Preserve the current comparison/reducer ownership behavior. Clear scratch after comparison or after `applyQuietBatch` and `storeSeedProjection` finish, including the `keptCount == 0`, identical-projection and ordinary apply exits.
  - **Rejected:** An unconditional additional deep copy on every changed projection — existing `storeSeedProjection` allocates independent evidence and snapshots pointer values; only mutable scratch aliases require isolation.

- **(11009), technical:** Descendant retention limits must accommodate the steady-state fixture's actual retained capacities, including the queue's root sentinel and append-growth headroom. The warmed 2,000-child fixture must not repeatedly discard its descendant containers; either size storage predictably or provide sufficient retention headroom within the explicit bounded limits.
  - **Rejected:** Deriving the retained-capacity ceiling solely from 2,000 logical descendants — `spawn_seed.go:55,76` starts the queue with a root entry and appends, so allocated capacity can exceed logical length.

## Constraints

- **Binding manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep canary/incident IDs and repo ticket refs out of emitted diagnostics.
  - `ai-docs/manuals/release-compatibility.md` — strict T0 against `v0.57.1` (`60208b08d968`).
  - `ai-docs/manuals/performance.md` — bounded scratch retention (shrink/drop above steady ceiling), zero stale pointer retention, measurable warmed allocation reduction.
  - `ai-docs/manuals/testing.md` — deterministic tests, zero raw sleeps, targeted `-race` verification.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Strict file-disjointness with parallel Track C tickets (especially #2):** Confine edits strictly to `agents-plugin-tool/internal/wsagent/spawn_live.go`, optional `agents-plugin-tool/internal/wsagent/spawn_seed.go` ONLY if required for scratch storage/wiring, and new internal scratch helper + new alloc/ownership/race test files under `agents-plugin-tool/internal/wsagent/`. The sole additional exception under (11004) is one unexported private scratch field beside `spawnTimer` in `runner_conv.go`; no other edits to that file and no scratch type/helper logic there. Do **not** touch `snapshot_throttle.go`, `runner_park.go`, `live_writer.go`, `record_live.go`, `runner_conversation.go`, `internal/wslive/`, `internal/mcp/`, `internal/wsmailbox/`, `internal/wslock/`, `internal/wslockview/`, `internal/wsostelemetry/`, or `internal/wsdashboard/`.
- **Ownership & immutability invariants:** Never mutate `spawn_projection.go:25` evidence or reducer-retained `Observed`/`RawMessage`; never return scratch-backed public slices or retain mutable scratch aliases in reducer/comparison state; the scratch owner alone may retain cleared containers across ticks.

## Prior Decisions

- 61c05b100c (2026-12-23, commit): "The warm-hit comparison reuses the pass's top-of-pass AgentRows snapshot (rows map) instead of a second AgentRows call; evicted/restoreMiss force a real apply." — bearing: constrains
- 261223-refactor-daemon-mailbox-spawn-and-index-idle-churn (2026-12-23, Constraints): "Never hold `r.mu` across any per-conversation `c.mu` call" — bearing: constrains
- 261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree (2026-12-27, Decisions): "Former Deliverable 3 is dropped" — bearing: constrains
- 15c0409b18 (2026-11-17, commit): "Rejected: skipping writes on the Replay flag alone." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names spawn_live.go, optional spawn_seed.go, new internal scratch/tests, and exactly one private conv field in runner_conv.go under confirmed decision 11004. |
| scope.surface | internal | Existing exported SpawnAgentEvents signature and MCP callers remain unchanged; agents-plugin-tool/internal/wsagent/spawn_live.go#L92-L108; agents-plugin-tool/internal/mcp/worker_live.go#L30-L48. |
| scope.new_public_symbol | no | Phase 1 introduces an internal append-into helper and internal scratch only; SpawnAgentEvents remains the existing exported entry point. |
| scope.new_type_contract | yes | Decisions require a new private scratch struct with clear, capacity-bound and independent retained-state ownership rules. |
| scope.test_surface | new-files | Constraints restrict new allocation/ownership/race tests to new wsagent test files; existing spawn_seed_test.go#L52-L343 and idle_churn_test.go#L94-L118 are read-only reference surfaces. |
| complexity.reuse_points | confirmed | collectSpawnNodes at spawn_seed.go#L48-L104, selectSpawnNodes at #L206-L247, spawnMaterializationOrder at #L262-L321; warmed fixture newIdleChurnSpawnParent at idle_churn_test.go#L30-L92. |
| complexity.side_effect_risk | moderate | seedSpawnRows performs eviction, restoration, hydration and compaction seeding before its equality check; spawn_live.go#L233-L349. Scratch cleanup must preserve these operations and reducer retention. |
| risk.correctness | high | Observed/numeric pointers and fresh Batches cross projection/reducer boundaries; spawn_live.go#L49-L82 and #L99-L105; spawn_projection.go#L25-L30 and #L74-L91. |
| risk.fit | moderate | Confirmed decision 11004 permits one private conv field beside spawnTimer at runner_conv.go#L632-L636; type and logic remain in allowed spawn files. The lead verified zero sibling collision; record_live.go and callback sites remain excluded. |
| risk.test | moderate | Existing warm benchmark forces eligible passes; idle_churn_test.go#L94-L118. New tests must cover backing-array isolation, all return paths, reference clearing and burst-capacity release without changing existing fixture files. |
| risk.security_or_contract | moderate | Strict T0 against v0.57.1 60208b08d968 preserves event shape, shared-value semantics, nil/empty distinction and lock ordering; spawn_projection.go#L115-L120; spawn_seed.go#L43-L81. |

## Phases

### Phase 1: Preallocate SpawnAgentEvents and add bounded cleared scratch reuse for seedSpawnRows

- **Goals:**
  1. Refactor `SpawnAgentEvents` (`spawn_live.go:92-108`) to preallocate exact capacity `1 + len(Observations)` via an internal append-into helper while preserving independent caller ownership (`mcp/worker_live.go:30,44`).
  2. Add a conversation-loop-owned bounded scratch struct for `seedSpawnRows` (`spawn_live.go:192-362`) that reduces reusable intermediate-container allocations on eligible identical-projection passes (`:349`), keeps existing collector/selector call shapes through wrappers per (11007), clears references on every return path, applies separate descendant/kept-row limits per (11005), and prevents mutable scratch aliases from entering retained state per (11008). Attach scratch through the single private conv field permitted by confirmed decision (11004); keep its type and all logic in the authorized spawn/helper files.
  3. Preserve immutable `spawn_projection.go:25` evidence, reducer-retained `Observed`/`RawMessage` ownership, exact event ordering/semantics, and strict file-disjointness from Track C #2.
- **Verification:**
  1. New unit, ownership-isolation, benchmark, and `-race` tests in `agents-plugin-tool/internal/wsagent/` covering:
     - Exact output equivalence for `SpawnAgentEvents` and `seedSpawnRows` across empty, single, multi-observation, identical-projection, and changed-projection runs.
     - Ownership isolation: mutating a slice returned by `SpawnAgentEvents` or running subsequent `seedSpawnRows` ticks never alters previously retained reducer projections, `Observed`, `RawMessage`, or `spawn_projection.go:25` evidence.
     - Scratch clearing and oversized-burst shrink/drop behavior for each container family: the 2,000-descendant warmed fixture remains within the descendant steady-state reuse limit; above-limit bursts drop retained storage back within each family's bound. Include the queue sentinel and actual append-grown capacities when checking steady-state reuse per (11009). Check zero stale references after the keptCount-zero, identical-projection and apply exits.
     - Warmed `seedSpawnRows` identical-projection benchmark in a new test file (reusing or complementing `idle_churn_test.go:30,98` without editing that file) proving reduced `allocs/op` and `B/op`.
  2. Existing `./internal/wsagent` spawn/projection tests pass unchanged using a targeted anchored `-run` selector under `-race` via `exec.locked` (`wsl-build` with `sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]` or local `exec.locked`). Include `TestSeedSpawnRowsIdenticalBatchSkipsApply`, `TestSeedSpawnRowsExternalEvictionAndChangeReenter`, `TestSeedSpawnRowsIdenticalSkipStillSeedsCompactions`, `TestClosedHydrationIdenticalSkipReschedules`, `TestSeedSpawnRowsBatchesEmptyClearsNilKeeps`, `TestSpawnSeedProjectionCacheBudgetAndParity`, and `TestSeedSpawnRowsConcurrentNodeSnapshots`, plus new touched tests. Record before/after warmed `allocs/op` and `B/op` with `-benchmem`; benchmark measurements are separate from race correctness checks.
