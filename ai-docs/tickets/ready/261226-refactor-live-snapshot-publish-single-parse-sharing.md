---
title: 라이브 스냅샷 퍼블리시 단일 파싱·불변 공유로 중복 할당 절감
related:
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: concurrent ready/ ticket touching snapshot_cache.go and mcp/dashboard_sessions.go; keep parse-once sharing orthogonal to LiveHits and sweep skip
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 572b727915bcb565
sage-review-completeness-reviewed: 572b727915bcb565
promoted: 2026-12-26
---

# Share One Immutable Parsed Live Snapshot Across Daemon and Session Caches

## Background

Live `pprof` alloc profiling of the Home Mac `0.57.0-dev` daemon (PID 37596) showed live snapshot publish parsing accounting for ~22.6 GB of cumulative allocations over 28 minutes (~9% of 248.6 GB total allocs).

Each live publish currently goes through `wsagent/snapshot_throttle.go:78-81` -> `publishSnapshotToSlot` (`:405-414`) -> `daemonLiveSlot.Publish` (`agents-plugin-tool/internal/wsdashboard/live_hosted.go:240-267`), which writes into two independent `SnapshotCache` instances while holding daemon-wide `d.live.mu`: first `d.snapshots.setLive` (`live_hosted.go:249`), then `h.SetLiveSnapshot` (`live_hosted.go:251`) -> `wsdashboard/agent_sessions.go:676-679` -> `mcp/dashboard_sessions.go:1045-1046` (`src.snapshots.SetLive`).

Other `Publish` callers: `mcp/do_tool.go:757`, `live_snapshot_intake.go:450`, `summary_owner.go:81`, `wsagent/record_live.go:276`, `snapshot_throttle.go:291,402`.

Because `d.snapshots` (`daemon.go:754`, initialized at `daemon_start.go:325`) and `src.snapshots` (`mcp/dashboard_sessions.go:978`) do not share parsed results, every publish runs 2 beat marshals and every non-heartbeat publish runs 2 full `parseSnapshot` cycles (each = 2 `json.Unmarshal` + 1 `json.Marshal` in `snapshot_cache.go:109-125`), all under `d.live.mu`.

Scope note: this refactor reduces steady-state allocation churn and `d.live.mu` hold time; it does NOT claim to explain or fix the separate unexplained 2026-12-26 12:17Z RSS step.

## Decisions

- (9465) **Parse once and share an immutable parsed payload across both caches:** Compute the beat marshal and `parseSnapshot` once on the publish path (producing an immutable shared parsed payload holding `snap wslive.Snapshot`, `canonical []byte`, `docOK bool`, and `beat []byte` with all fields finalized before publication) and pass it into both `d.snapshots` and the `LiveSnapshotHolder` (`live_hosted.go:89-92` -> `agent_sessions.go:676-679` -> `mcp/dashboard_sessions.go:1045-1046`) so the second cache skips re-marshaling and re-parsing on non-heartbeat publishes. Rejected: merging daemon and MCP `SnapshotCache` into a single shared cache instance (would couple independent `prev` comparisons, `usageSeq`, `outputRates`, and sweep/invalidation lifecycles).
- (9466) **Strict post-publish immutability and per-cache wrapper isolation:** Finalize all shared payload fields before publishing any pointer. The second cache must NEVER mutate `UpdatedAt`, `folded`, or `InProcessLive` on a shared `parsedSnapshot` pointer (`snapshot_cache.go:259-261`). Preserve the `folded` distinction (`d.snapshots` uses slot `folded` flag; `src.snapshots` uses `folded=false` via `SetLive`) by storing a small per-cache wrapper (or value copy of metadata fields) referencing the shared immutable payload, while each cache maintains its own `prev` compare, `usageSeq`, `outputRates.Remember` (`wslive/output_rate.go:332-345`), and `liveMu`.
- (9467) **Exclude live-snapshot publish rate-limiting/throttling changes:** Changing publish frequency or adding size-based throttling in `wsagent/snapshot_throttle.go` is explicitly out of scope (separate policy question if ever revisited). Keep publish cadence and wire JSON format identical.
- (9468) **Compatibility tier T0 (internal Go refactor):** Zero wire protocol, HTTP API, MCP tool, or on-disk store format changes. `LiveSnapshotHolder` and `SnapshotCache` are internal Go surfaces inside `agents-plugin-tool/internal/`. No `release-compatibility.md` cross-version row is needed unless review identifies an external surface.
- (9469) **Preserve lock ordering and keep orthogonal to sibling ticket `261214`:** Preserve `ownerLock` -> `d.live.mu` -> `SnapshotCache.liveMu` (short leaf lock, one cache at a time; never acquire two cache locks concurrently). Keep changes orthogonal to `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree` (`LiveHits` in `SnapshotCache.read`, rail invalidation, and `expireSessionForSweep` in `mcp/dashboard_sessions.go`).
- (9470) **Verification and before/after measurement gate:** Prove parse count drops from 2 to 1 per non-heartbeat publish using the existing `SnapshotCache.parse` seam (`snapshot_cache.go:48-51`), verify concurrent read/publish safety under targeted `-race`, and record before/after allocation benchmarks. Before/after `python3 scripts/dev.py pprof heap` (or allocs) and `/api/self/metrics` evidence is added when deployed/measured and does not gate phase closure.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Audit all readers of `parsedSnapshot` before sharing pointers (including `snapshotResult` overlays at `snapshot_cache.go:378-394`, which copy the wrapper and clone changed containers in `wslive/observed.go:260-284`; `lastKnown` `:179-198`; `FreshSnapshot` `:154-173`; `withCtxBreakdown` at `pageview_ctxbreakdown.go:163-177`; and `readLiveStoresClock` in `agent_sessions.go`, the only snapshot read of `src.snapshots`, reached from `mcp/dashboard_sessions_sweep.go:112`) to confirm zero post-publish mutation of shared slices/maps/structs. The companion watches (`companion_director.go:445`, `companion_puppeteer.go:209`) observe the writer's `snap` passed by `Publish`, not the cached parse, and only read it.
- Follow `policy.worker-race-test-scope`: run targeted `go test -race -run '^...'` for touched `wsdashboard` and `mcp` snapshot tests (never unfiltered full-package `-race` on mega-packages without lead sign-off).
- Out of scope: publish rate-limiting/throttling, merging the two `SnapshotCache` instances, `261214` rail `LiveHits`/sweep changes, and the separate 12:17Z RSS step investigation.

## Prior Decisions

- 7916c06ce1 (2026-12-12, commit): "Heartbeat reuse publishes a new shallow parsedSnapshot wrapper, preserving retained readers across setLive with zero extra parses." — bearing: supports
- 7916c06ce1 (2026-12-12, commit): "Overlay reads copy their wrapper; helpers clone changed containers. FileCache mutable validation/access metadata remains under its mutex." — bearing: supports
- 9f2828d9b3 (2026-11-29, commit): "when the bytes equal the held copy's, reuses the held parse and restamps updatedAt, InProcessLive, and folded. Change reporting and served values are unchanged" — bearing: constrains
- edb6f8a276 (2026-11-11, commit): "Slot ownership is per session with takeover: a re-hosted session's new server owns the copy; the older slot's publish and close become no-ops." — bearing: constrains
- 261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree (2026-12-14, Decisions): "Add an additive `SnapshotCache.LiveHits() int64` accessor." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/snapshot_cache.go, live_hosted.go, agent_sessions.go; agents-plugin-tool/internal/mcp/dashboard_sessions.go |
| scope.surface | cross-module | LiveSnapshotHolder is declared in internal/wsdashboard and implemented by agentSessions and by DashboardSessionSource in internal/mcp |
| scope.new_public_symbol | yes | a parsed payload crossing from internal/wsdashboard to internal/mcp needs an exported Go type because parsedSnapshot is unexported |
| scope.new_type_contract | yes | shared immutable parsed payload passed through LiveSnapshotHolder; internal Go only, no wire or store type |
| scope.test_surface | existing | wsdashboard/snapshot_cache_beat_test.go, snapshot_cache_pointer_test.go, hosted_observed_fold_test.go; mcp/dashboard_live_reread_test.go |
| complexity.reuse_points | confirmed | shallow wrapper copy and beat comparison in SnapshotCache.setLive; SnapshotCache.parse seam; beatSnapshot and BenchmarkSetLiveIdleHeartbeat fixtures |
| complexity.side_effect_risk | moderate | the publish path feeds page renders, rail, change detection and closed-usage skips for every hosted session |
| risk.correctness | moderate | a shared field written after publication would race readers of both caches; per-cache change reporting must stay identical |
| risk.fit | low | extends the immutable wrapper pattern of 7916c06ce1 along the existing LiveSnapshotHolder path |
| risk.test | moderate | needs a two-cache parse-count test plus targeted race and allocation evidence |
| risk.security_or_contract | low | no wire, HTTP, MCP or on-disk change; InProcessLive stays json-excluded in wslive/snapshot.go |

## Phases

### Phase 1: Parse-Once Immutable Snapshot Sharing Across Daemon and Session Caches

1. Audit all consumers of `parsedSnapshot` (`wsdashboard/snapshot_cache.go`, `pageview_ctxbreakdown.go`, `companion_director.go`, `companion_puppeteer.go`, `mcp/dashboard_sessions.go`) to verify immutability of shared `wslive.Snapshot`, `canonical`, and `beat` fields (clone on write if any path mutates).
2. Introduce a shared immutable parsed snapshot representation (or `setLive` returning the finalized immutable payload/entry) and extend `LiveSnapshotHolder` (`live_hosted.go:89-92`), the `agent_sessions.go:676-679` forwarder, and `mcp/dashboard_sessions.go:1045-1046` to pass the pre-parsed immutable snapshot into `src.snapshots` without re-marshaling or re-parsing.
   - The holder path takes the shared parsed payload plus the current publish's `UpdatedAt` and `InProcessLive`, as a small per-publish value that references the payload. Each cache copies these into its own wrapper and never writes them to the shared payload; `folded` stays per cache and is not handed over. `internal/mcp` tests build this value through an exported constructor from a `wslive.Snapshot`; no raw-snapshot holder entry point stays, since it would keep the second parse path alive.
   - On a marshal or parse failure, hand nothing to the holder, so both caches keep their prior copies as today. With a nil `d.snapshots` (`setLive` returns true today), still build the payload and hand it to the holder.
   - Both holder call sites use optional runtime type assertions, so add compile-time `LiveSnapshotHolder` assertions for `agentSessions` and `*DashboardSessionSource`; a drifted signature must fail the build instead of silently dropping copies.
3. Ensure heartbeat-equal updates (`beat` match in `setLive:242-246`) and non-heartbeat updates both avoid duplicate `parseSnapshot` and preserve per-cache `UpdatedAt`/`folded`/`InProcessLive`/`usageSeq`/`outputRates`/change-detection semantics without mutating shared memory. On a beat-identical publish the daemon cache hands over its retained payload, with the current publish's `UpdatedAt` and `InProcessLive`, so `src.snapshots` stores it without parsing even when its own entry is absent or differs, and serves the new timestamp. Tests assert that `src.snapshots` serves the heartbeat's `UpdatedAt` and an `InProcessLive` flip while a previously returned pointer keeps its old values.
4. Update/add tests across `wsdashboard/snapshot_cache_beat_test.go`, `wsdashboard/snapshot_cache_pointer_test.go`, `wsdashboard/hosted_observed_fold_test.go`, and `mcp/dashboard_live_reread_test.go`:
   - Regression test asserting `daemonLiveSlot.Publish` invokes `parse` exactly once (not twice) across both caches on non-heartbeat publish and zero times on beat-identical heartbeat publish. `SnapshotCache.parse` is unexported and `internal/mcp` imports `internal/wsdashboard`, so this test lives in package `wsdashboard` with a fake `LiveSnapshotHolder` source that owns a second counting `SnapshotCache`, reached through the `agentSessions` forwarder; the `internal/mcp` test covers `DashboardSessionSource` storing the shared payload.
   - Immutability & fold-isolation test verifying `d.snapshots` (`folded=true`) and `src.snapshots` (`folded=false`) do not race or alias mutable wrapper fields.
   - Targeted `go test -race -run '^...'` across touched snapshot publish/read/overlay tests.
   - Microbenchmark (`go test -bench ... -benchmem`) comparing before vs after `B/op` and `allocs/op` on the two-cache publish path, recorded in Result. The benchmark and tests close the phase. Live evidence does not gate closure: Result gives instructions for capturing `python3 scripts/dev.py pprof heap` (or `allocs`) and `/api/self/metrics` before and after the deployment, and includes the captures if they were taken.
