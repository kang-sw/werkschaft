---
title: "하위 세션 조회(session.children) 전수 키 파일 스캔 및 전역 잠금 병목 제거"
related:
  261214-bug-bound-parked-convs-eval-symlinks-cache: companion Windows V3 file-I/O reduction (separate wsagent path)
  260619-feat-ws-session-lineage-children: original full-scan implementation
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: companion daemon session-tree optimization
---

# Eliminate Full Key-Store Scan and Lock Hold in session.children

## Background

During live dogfooding on the Office PC Windows daemon (`PID 11284`, `0.55.8-dev`, ~5,000+ historical/parked session key records under AhnLab V3 `ASDSvc`), a single `ws/session.children` call (default `depth=1`) took **162,952 ms (163 s)** and hit the `ws/do` script hard deadline timeout.

Source investigation verified four compounding causes inside `agents-plugin-tool/internal/mcp/`:

1. **Full key-store scan on every call:** `sessionStore.children` (`agents-plugin-tool/internal/mcp/session_auth.go:515-594`) calls `s.listKeys(d)` (`session_layout.go:572-599`, two `ReadDir` calls across split + legacy roots) and reads **every** `key.json` in the store (`session_auth.go:531-536`) to construct a full parent→children adjacency map — even for `depth=1` and even though most keys in the store are parentless runner/lead keys (`agent_keys.go:44-54,94-108`).
2. **LRU thrashing under Windows V3:** The daemon-shared `SessionRecordCaches` (`cmd/ws-mcp/dashboard_session_records.go:12-17`, `internal/mcp/session_record_cache.go:43-66`) defaults to `LRU maxEntries=2048`, `16 MiB`, `TTL=3s`. With ~5,000+ keys, >2,950 keys miss/evict on every call (stat + `ReadFile` + post-stat = 3 ops/key), generating ~10–15k V3-hooked file operations per call.
3. **Store-wide mutex held across all I/O:** `s.mu.Lock()` (`session_auth.go:521-522`) is held for the entire scan, stalling concurrent `mintWithPolicyParent` (`:301`), `getOverride` (`:631`), `listOverrideKeys` (`:736`), `mutateRecordPartsObserved` (`session_state.go:632`), and `maybePrune` (`session_prune.go:67`) for the full scan duration.
4. **Repeated per-child root `os.Stat`:** `session_auth.go:579-581` calls `os.Stat(record.Root)` once per visited child even when hundreds of children share the same repository/worktree root.

This bottleneck is distinct from `261214-bug-bound-parked-convs-eval-symlinks-cache` (`internal/wsagent` `boundParkedConvs` `eval_symlinks`), so fixing that ticket does not resolve `session.children` latency.

Verified lifecycle context from source: in the dashboard/runner layer, lead sessions remain protected in the hot set (`DefaultLeadIdleTimeout=15m`, archive ladder tiers 5/3/4 with ≥24h dormancy protection in `internal/wsdashboard/session_archive_ladder.go`), while worker/delegate sessions stop after `DefaultIdleTimeout=10s`, go stale at `LiveWindow=5m`, and evict first when the hot working set exceeds `archiveHotTarget=500` (`session_archive_migrate.go:14`). Meanwhile, standalone (`ws-mcp serve --stdio`) and cross-process CLI keys have no daemon/runner lifecycle and rely solely on the shared `key.json` store (`cmd/ws-mcp/main.go:110-116`, `session_auth.go:170-179`).

## Decisions

- **(3852)** *(supersedes `(3848)`)* **Hybrid in-memory hot set + lightweight key-store lineage index (T0):**
  1. Keep hot/active session lineage accessible in memory on the daemon path (bounded to active/parked leads and hot working-set workers, O(hundreds) in RAM, wired cleanly via an optional read-only seam following the `WorktreeChildrenReader` pattern in `internal/mcp/process_env.go:174-176` where needed) so routine daemon-hosted `session.children` queries complete without full-store disk scans or lock-held I/O.
  2. Pair it with a lightweight key-store lineage index (incremental parent→children index or SQLite side-index aligned with `performance.md` Type 2 storage guidance for the session key store) so standalone (`--stdio`) servers, keys minted by other processes/worktrees, and historical/`include_dead`/`depth=0` queries scale with subtree size instead of scanning all 5,000+ `key.json` files while keeping the key store authoritative across processes.
  3. **Compatibility tier: T0 transparent.** Preserve existing `session.children` wire format, tool schema, default subtree completeness, and `live` semantics (`os.Stat(record.Root)` directory-existence check) without breaking existing callers or on-disk `key.json` files.
  - *Rejected:* Narrowing default `session.children` to only daemon-resident active sessions and redefining `live` to active runner liveness — silently changes the documented subtree/`live` contract for external callers and leaves a slow disk-scan fallback for standalone/CLI keys.
  - *Rejected:* Key-store-only indexing with no daemon hot-set acceleration — misses the zero-I/O in-RAM fast path for daemon-hosted hot sessions.
- **(3849)** Track and fix this bottleneck in a standalone bug ticket separate from `261214-bug-bound-parked-convs-eval-symlinks-cache`, because the two issues live in different packages (`internal/mcp` key-store scan vs `internal/wsagent` worktree-occupancy `eval_symlinks`) with independent correctness invariants.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- **Compatibility tier: T0 transparent.** No MCP tool argument/schema removal, no `/mcp` hello change, no wire-format break, and no breaking change to on-disk `key.json` layout. Old binaries must continue reading/writing `key.json` normally; any newly introduced side-index or cache file must be transparently ignored by older binaries and self-healing against out-of-band `key.json` writes/deletions.
- **Auth revocation safety:** Direct keyed auth lookups (`session_auth.go:377-384`) must retain their existing revocation/revalidation guarantees; enumeration indexing must not weaken keyed lookup validation.
- **Parent-only touch invariant:** Preserve `session_prune_test.go:179` — `session.children` must touch only the queried parent's record (`session_auth.go:548`), never mutating scanned children's access/mtime metadata.
- **No lock-held I/O:** Do not hold `s.mu` across filesystem (`ReadDir`, `Stat`, `ReadFile`) or database I/O during index hydration, refresh, or per-child root checks.
- **Bounded startup and residency (`performance.md`):** Do not eagerly preload all historical `key.json` records at daemon startup; bound in-RAM state and keep cold/historical records lazy. Deduplicate `os.Stat(record.Root)` by unique root path within a `children` call.
- **Standalone and cross-process correctness:** `ws-mcp serve --stdio` (no runner/daemon) and keys minted or pruned by other processes/worktrees must remain accurate.
- **Verification routing:** Run routine Go test suites on `w5090` (`ws/exec.locked(profile: "w5090", ...)`), not locally on Office PC Windows.

## Phases

### Phase 1: Hybrid In-Memory Hot Set and Lightweight Key-Store Lineage Index

1. **Eliminate full-store scan and lock-held I/O in `sessionStore.children`:**
   - Implement the confirmed `(3852)` hybrid design: combine a bounded daemon hot-path lineage/working-set acceleration with a lightweight key-store lineage index (maintained incrementally on mint/record mutation/prune and reconciled safely with cross-process disk updates) so `session.children` no longer reads every `key.json` in the store on each call.
   - Move all filesystem/database I/O (`listKeys`, record loads, index hydration/refresh, and `os.Stat(record.Root)`) outside `s.mu.Lock()`.
   - Deduplicate `os.Stat(record.Root)` calls by unique `record.Root` path within a single `children` query so many children sharing one repository/worktree root perform a single stat.
2. **Preserve contracts and boundaries:**
   - Keep `session.children` output format, `depth`, `include_dead`, `scope`, `unnoted_only`, `live` directory-existence semantics, direct keyed-auth revalidation, and parent-only touch behavior unchanged (T0).
   - Deliberately untouched scope: changing `live` semantics to active holder liveness (deferred per `(3852)`), `wsagent` `boundParkedConvs` (`261214-bug-bound-parked-convs-eval-symlinks-cache`), and breaking changes to `key.json`.
3. **Verification (on `w5090`):**
   - `go vet ./internal/mcp/... ./cmd/ws-mcp/...`
   - `go test -race ./internal/mcp/...` (including existing `session_children_scope_test.go` and `session_prune_test.go`)
   - Add deterministic regression tests covering:
     - Steady-state `session.children` `wsstate.FileIOCounters()` stays O(subtree + unique roots) rather than O(total store keys) when thousands of unrelated keys exist in the store.
     - Repeated children sharing a single root directory deduplicate `os.Stat(record.Root)`.
     - Concurrent `mint` / record state mutations do not block behind a cold index build.
     - Standalone (non-daemon) calls and out-of-band cross-process key mints/deletions remain accurate.
     - Multi-depth BFS, `include_dead`, `scope`, `unnoted_only`, and parent-only touch (`session_prune_test.go:179`) remain unchanged.
