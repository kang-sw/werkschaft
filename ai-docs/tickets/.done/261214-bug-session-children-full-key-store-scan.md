---
title: "하위 세션 조회(session.children) 전수 키 파일 스캔 및 전역 잠금 병목 제거"
related:
  261214-bug-bound-parked-convs-eval-symlinks-cache: companion Windows V3 file-I/O reduction (separate wsagent path)
  260619-feat-ws-session-lineage-children: original full-scan implementation
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: companion daemon session-tree optimization
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: dd90a79b29d0c4b2
sage-review-design-reviewed: dd90a79b29d0c4b2
completed: 2026-12-14
---

# Eliminate Full Key-Store Scan and Lock Hold in session.children

## Background

During live dogfooding on the Office PC Windows daemon (`PID 11284`, `0.55.8-dev`, ~5,000+ historical/parked session key records under AhnLab V3 `ASDSvc`), a single `ws/session.children` call (default `depth=1`) took **162,952 ms (163 s)** and hit the `ws/do` script hard deadline timeout.

Source investigation verified four compounding causes inside `agents-plugin-tool/internal/mcp/`:

1. **Full key-store scan on every call:** `sessionStore.children` (`agents-plugin-tool/internal/mcp/session_auth.go:515-594`) calls `s.listKeys(d)` (`session_layout.go:572-599`, two `ReadDir` calls across split + legacy roots) and reads **every** `key.json` in the store (`session_auth.go:531-536`) to construct a full parent→children adjacency map — even for `depth=1` and even though most keys in the store are parentless runner/lead keys (`agent_keys.go:44-54,94-108`).
2. **LRU thrashing under Windows V3:** The daemon-shared `SessionRecordCaches` (`cmd/ws-mcp/dashboard_session_records.go:12-17`, `internal/mcp/session_record_cache.go:43-66`) defaults to `LRU maxEntries=2048`, `16 MiB`, `TTL=3s`. With ~5,000+ keys, >2,950 keys miss/evict on every call (stat + `ReadFile` + post-stat = 3 ops/key), generating ~10–15k V3-hooked file operations per call.
3. **Store-wide mutex held across all I/O:** `s.mu.Lock()` (`session_auth.go:521-522`) is held for the entire scan, stalling concurrent `mintWithCompanionRole` (`:301`, called by `mintWithPolicyParent` at `:275`), `getOverride` (`:631`), `listOverrideKeys` (`:736`), `mutateRecordPartsObserved` (`session_state.go:632`), and `maybePrune` (`session_prune.go:67`) for the full scan duration.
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
- **(3867)** *(technical, auto-confirmed; refines `(3852)` item 1)* The daemon in-RAM fast path is the lineage index's daemon-resident layer, held once per key-store root in the daemon-shared `SessionRecordCaches` (`cmd/ws-mcp/dashboard_session_records.go:12-17`, `internal/mcp/session_record_cache.go:36-79`) so every hosted server reuses it. `session.children` never short-circuits on runner or `wsagent` conversation state: keys minted through `ws.ferrule(parent_session_key: ...)`, direct `Mint`, or workers stopped after `DefaultIdleTimeout` exist only in the key store, so a runner-sourced answer would drop subtree members and break `(3852)` item 3. No `WorktreeChildrenReader`-style runner seam is added (`(3852)` item 1 makes it conditional: "where needed"). The per-child `live` check moves from raw `os.Stat` (`session_auth.go:579`) to `wsstate.Stat`, deduplicated per unique `record.Root`, so Phase 1's `wsstate.FileIOCounters()` regression counts it.
  - *Rejected:* Answering daemon `depth=1` calls from runner/conversation family edges (`Registration.ParentReplyID`, `a7e96b3f8c`) - incomplete for key-store-only children.
- **(3868)** *(technical, auto-confirmed; answers `(3852)` item 2's cross-process reconciliation)* Key-set membership (and the parent->children edges) revalidates against the `keyStoreMods` root stamps of `sessions/` and `legacy/` (`internal/mcp/dashboard_sessions.go:1222-1237`; a stamp inside the racy window counts as changed). A changed stamp triggers one re-listing (`listKeys`, two `ReadDir`) and a diff: only newly listed keys have their `key.json` read, and vanished keys drop out. This is sound because `sessionRecord.Parent` is written only at claim (`session_auth.go:294`, `agent_keys.go:211`), and claim, prune and legacy->split migration each add or remove a root entry. A listed key whose `key.json` is not yet readable (claim in progress) stays pending and is retried on every validation, because its later `key.json` write does not move a root stamp. Mutable child fields (`Root`, `Scope`, `Note`) are read only for visited subtree members, through the existing per-record cache revalidation, so a nested atomic `key.json` replace is caught by that file's own metadata.
  - *Rejected:* A `sessions/` directory-mtime check for record contents - rejected by `261208-feat-daemon-shared-session-store-and-hot-stat-elimination` because a nested `key.json` replace does not move the root mtime. That rejection covers contents, not membership, which is the only thing this stamp gates.
- **(3869)** *(answers `(3852)` item 2 storage)* The key-store lineage index is a dedicated non-exclusive WAL SQLite side-index file beside the key store (e.g. `session-lineage.db`; `busy_timeout`, normal locking, never `wsmeta`), placed at the cache root as a sibling of `sessions/` and `legacy/` (the `cacheRoot` both come from in `sessionStore.dirs`, `session_layout.go:176-184`) and never inside either, so its own and its `-wal`/`-shm` churn never moves a `(3868)` root stamp, following the dedicated-file precedent of `261204-feat-ws-do-sqlite-local-global-state` (`do-state.db`) and `performance.md` Type 2 ("session key store" -> SQLite). It is a self-healing cache of `key -> parent (+layout)` rows; `key.json` stays authoritative. Rows are upserted on mint and dropped on prune, and the `(3868)` listing diff repairs out-of-band changes (mints/prunes by other processes or older binaries). A cold process (daemon restart, standalone `--stdio`) reads the index plus one listing diff instead of every `key.json`. The daemon keeps an in-RAM adjacency layer over it per `(3867)`, with its residency bound per `(3874)`. T0: older binaries never open the file. A missing, corrupt, or older-schema index is rebuilt from the key store. A newer-schema index is treated as unavailable and left untouched: that process falls back to listing plus `key.json` reads, following the `wsdostate` reject-newer precedent (`internal/wsdostate/store.go:134`), so mixed-version processes never rebuild against each other. `children` stays correct throughout.
  - *Rejected:* An in-memory-only index per process - every daemon restart and every standalone `--stdio` process would still read all `key.json` once on its first call, missing `(3852)` item 2's "scale with subtree size" requirement.
- **(3873)** *(technical, auto-confirmed from design review; refines `(3869)` write path)* The cold rebuild (first call after upgrade, or after the index is deleted or corrupted) commits rows in batches, outside `s.mu`. A call that times out keeps its committed work, and the next call's listing diff reads only keys still missing from the index. Mint and prune write through to the in-RAM layer and upsert/delete SQLite rows best-effort after releasing `s.mu`, and only when the process already has the index open. A short-lived CLI or standalone mint never opens the DB, and any miss is repaired by the `(3868)` listing diff. The in-RAM layer's residency bound is `(3874)`.
- **(3874)** *(refines `(3852)` item 1's "O(hundreds) in RAM" bound)* The daemon in-RAM lineage layer keeps the lightweight `key -> parent` edge map resident for every key in the store, plus the `(3868)` pending set. It holds key strings only (~5,000 keys, under 1 MiB), is bounded by key count, and never evicts edges. Full session record bodies stay in the existing byte/entry-bounded record LRU (`session_record_cache.go:57-66`), so `(3852)` item 1's bounded-residency intent still governs the heavy record bodies. Keeping the edges resident means a mint or prune never forces a full SQLite rescan or a `key.json` reread of known keys on the next listing diff.
  - *Rejected:* Keeping RAM at the O(hundreds) hot set and reading the known-key set from SQLite on every root-stamp change - it costs one full-table read per membership change, roughly one per `children` call after any mint.
- **(3870)** *(owner policy; part of `(3869)`'s storage lifecycle)* This ticket bounds the side-index's on-disk dead space as well as its rows. Rows are deleted on prune per `(3869)`. The DB is created with `PRAGMA auto_vacuum=INCREMENTAL`, and reclaims free pages with `PRAGMA incremental_vacuum` followed by `PRAGMA wal_checkpoint(TRUNCATE)`, following the `internal/execjob/output_store.go:100,335-337` precedent. Compaction triggers when the free-page ratio (`freelist_count / page_count`) crosses a threshold, or when about a month has passed since the last compaction (timestamp kept in the index's meta table), whichever comes first. It runs off the `children` hot path and outside `s.mu`, is best-effort (a busy lock or checkpoint skips the pass and retries at the next trigger), and never blocks mint or `children`. Because `auto_vacuum` applies only to a fresh file or through a `VACUUM`, the `(3869)` rebuild path depends on the file's state:
  - An older-schema file that opens cleanly: drop the old tables, run `PRAGMA auto_vacuum=INCREMENTAL; VACUUM` in place (under SQLite's own locking), then recreate.
  - A corrupt file: remove the DB and its `-wal`/`-shm`, then reopen.
  - Other processes may hold the shared index open: Windows refuses the remove, and on POSIX the file is unlinked from under a live connection. A failed remove therefore marks the index unavailable for that process, which falls back to listing plus `key.json` reads. The rebuild is retried at a later trigger, not on every call, and never loops or surfaces an error to `children`. For "skip on busy" to hold despite `(3869)`'s `busy_timeout`, compaction runs on its own goroutine and connection with a zero or short busy timeout, and the best-effort mint/prune upsert of `(3873)` uses a short per-statement timeout (or queues), so it never waits the full `busy_timeout` behind a checkpoint. The implementer decides which processes run the trigger; short-lived standalone processes may skip it.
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
- **Out of scope - raw key-file expiry GC:** Expiring or deleting the ~5,000 historical session key files themselves (`sessions/<key>/`, `legacy/`) is split to a separate follow-up ticket, to be scoped after the session retention/archive policy is verified (owner decision `(3870)`). This ticket only bounds the side-index's rows, RAM, and dead space, and leaves `session_prune.go` retention behavior unchanged.
- **Verification routing:** Run routine Go test suites on `w5090` (`ws/exec.locked(profile: "w5090", ...)`), not locally on Office PC Windows.

## Prior Decisions

- 261208-feat-daemon-shared-session-store-and-hot-stat-elimination (2026-12-08, Decisions): "The full sessions/<key>/{key,agenda,todos}.json -> wsmeta SQLite cutover is T3: wsmeta opens with PRAGMA locking_mode=EXCLUSIVE (internal/wsmeta/store.go:162)" — bearing: constrains
- 261212-bug-daemon-hotpath-cache-alloc-and-tracker-poll (2026-12-12, Decisions): "Replace sessionRecordCache's 3s blind TTL reread + double json.Unmarshal and sessionStore.children's 7k full-store scan with a write-through in-memory parent-child index, DirStamp/stat revalidation" — bearing: supports
- 261204-feat-ws-do-sqlite-local-global-state (2026-12-05, commit): "Preserve compatibility tier T0: use the dedicated do-state.db and verify wsmeta schema v1 and its actual metadata.sqlite file remain untouched; do not extend metadata/store schemas." — bearing: constrains
- a7e96b3f8c (2026-12-02, commit): "Use Registration.ParentReplyID and the runner's RAM metadata for family edges. The plan's suggested sessionStore.children actually scans key directories and files (session_auth.go)" — bearing: supports
- 261116-feat-ws-subagent-worktree-lease (2026-11-30, Result): "Ancestor release: sessionStore.isAncestor walks walkLineage (Parent, then policy parent, with no mtime touch). Policy-parent ancestry is required because agent.spawn children hold parentless delegate keys." — bearing: constrains
- 261128-refactor-ws-daemon-wake-driven-stat-invalidation (2026-11-29, commit): "Implemented ticket 261128-refactor-ws-daemon-wake-driven-stat-invalidation with the settled T0 5-second fallback and explicit writer-side invalidation." — bearing: constrains
- 261007-bug-session-record-cross-process-write-race (2026-11-10, Result): "The lock timeout and the replace function are sessionStore fields (lockTimeout, replace) so tests can set them per store." — bearing: constrains
- 260619-feat-ws-session-lineage-children (2026-06-19, Decisions): "session.children returns child key strings (credentials): keys are lead-private, the caller already holds the parent key that minted them, and re-threading after compaction is the feature's purpose." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/session_auth.go, session_layout.go, session_record_cache.go, session_state.go, session_prune.go, dashboard_sessions.go, cmd/ws-mcp/dashboard_session_records.go |
| scope.surface | cross-module | internal/mcp sessionStore + SessionRecordCaches (daemon-shared layer wired in cmd/ws-mcp/dashboard_session_records.go); no runner seam per (3867) |
| scope.new_public_symbol | no | (3867) adds no runner reader interface; the lineage index stays package-internal to internal/mcp behind existing SessionRecordCaches |
| scope.new_type_contract | yes | (3869) new on-disk SQLite side-index schema (session-lineage.db), a cross-version store shape under release-compatibility.md (T0: ignored by older binaries, self-rebuilding) |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/session_children_scope_test.go, session_prune_test.go, session_layout_test.go |
| complexity.reuse_points | confirmed | SessionRecordCaches in session_record_cache.go, keyStoreMods in dashboard_sessions.go, wsdostate do-state.db open pattern, wsstate.FileIOCounters |
| complexity.side_effect_risk | high | cross-process key mint/prune consistency, lock ordering around s.mu, auth revocation safety, and parent-only touch invariant |
| risk.correctness | high | must preserve BFS depth/order, stale external-write visibility, cycle guard, and parent-only touch across daemon and standalone paths |
| risk.fit | low | (3867)-(3870), (3873), (3874) settle storage, membership reconciliation, and daemon layer; aligns with T0 key.json layout and performance.md Type 2 |
| risk.test | high | requires FileIOCounters regression under thousands of unrelated keys, root-stat dedup, concurrency with mint/mutate, and standalone cross-process checks |
| risk.security_or_contract | high | direct keyed auth revocation guarantees and T0 compatibility with older binaries and standalone ws-mcp serve --stdio must stay intact |

## Phases

### Phase 1: Hybrid In-Memory Hot Set and Lightweight Key-Store Lineage Index

1. **Eliminate full-store scan and lock-held I/O in `sessionStore.children`:**
   - Implement the confirmed `(3852)` hybrid design: a SQLite side-index of `key -> parent (+layout)` rows per `(3869)` (upserted on mint, dropped on prune, rebuilt from the key store when missing, corrupt, or older-schema; a newer-schema index is treated as unavailable and left untouched), with a daemon-resident in-RAM layer over it shared via `SessionRecordCaches` per `(3867)`, with the key-count-bounded edge map of `(3874)` (no edge eviction), so `session.children` no longer reads every `key.json` in the store on each call.
   - Move all filesystem/database I/O (`listKeys`, record loads, index hydration/refresh, and `os.Stat(record.Root)`) outside `s.mu.Lock()`.
   - Deduplicate the `live` root check by unique `record.Root` path within a single `children` query, so many children sharing one repository/worktree root cost a single stat. Route it through `wsstate.Stat` per `(3867)`.
   - Reconcile key-set membership by `keyStoreMods` root stamps plus listing diff per `(3868)`; never answer from runner/conversation state alone (`(3867)`).
   - Bound the side-index's dead space per `(3870)`: create it with `auto_vacuum=INCREMENTAL`, and run threshold- or age-triggered `incremental_vacuum` plus `wal_checkpoint(TRUNCATE)` off the hot path and outside `s.mu`.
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
     - An index-seam counter (listing diffs, rows read, and queries per call) shows that, with root stamps unchanged, steady-state `children` performs no listing diff and no full-table read. `wsstate.FileIOCounters()` does not see `modernc.org/sqlite` VFS I/O.
     - The side-index and its `-wal`/`-shm` files live outside `sessions/` and `legacy/`, and an index write or checkpoint leaves `keyStoreMods` unchanged. A newer-schema index file is left byte-identical while `children` still answers correctly. A standalone mint with no open index creates no DB file.
     - Side-index compaction (`(3870)`): after pruning enough keys to cross the free-page threshold, the next compaction pass shrinks `freelist_count`. An injected clock past the age trigger runs a pass with no prune. A pass that meets a busy lock is skipped without error, and neither `children` nor mint waits on it. After a rebuild of a corrupt or older-schema index, `PRAGMA auto_vacuum` reads `2` (INCREMENTAL).
     - A cold `sessionStore` (fresh process) with a populated side-index answers `children` without reading unrelated keys' `key.json`; a deleted, corrupt, or older-schema side-index is rebuilt and the answer stays correct (a newer-schema index takes the fallback and stays untouched, per the bullet above); a child claimed whose `key.json` lands after its directory was first listed appears on a later call (`(3868)` pending retry).
     - Multi-depth BFS, `include_dead`, `scope`, `unnoted_only`, and parent-only touch (`session_prune_test.go:179`) remain unchanged.

### Result (61e37b380f) - 2026-12-14

Landed on `impl/develop/down-bonus-skies` (`431cc40b28..61e37b380f`):

- `f0bd3d9db2` spine: `internal/mcp/session_lineage.go` / `session_lineage_db.go` contracts, `sessionStore.ownLineage`, `sessionRecordCache.lineageIndex`, `SessionRecordCaches.Close`.
- `12ab7a4a3f` side-index `session-lineage.db` (cache-root sibling of `sessions/` and `legacy/`): schema v1 (`meta`, `edges(key, parent, legacy)`), `auto_vacuum=INCREMENTAL` + WAL on create; newer schema detected with read-only statements only and left byte-identical; older/foreign schema dropped + `VACUUM`ed in place; corrupt file removed with `-wal`/`-shm`/`-journal` and recreated; failed remove -> unavailable; ratio/age-triggered `incremental_vacuum` + `wal_checkpoint(TRUNCATE)` on its own goroutine and connection with `busy_timeout=0` (busy -> skipped, nil). 12 `TestLineageDB*` tests.
- `43856e0f4e` RAM lineage index (`validate` single-flight refresh on `keyStoreMods` stamps with the racy-window rule, listing diff reading only new/pending keys in 256-key batches, DB merge once per cold store with RAM winning, synchronous flush with 250ms busy and re-queue); `sessionStore.children` rewritten: parent record first (unreadable -> empty, no build), BFS over the index with per-child record reads, Parent-mismatch -> `repairEdge` + skip, `wsstate.Stat` live check deduplicated per root, no `s.mu`, parent-only touch; mint write-through via `claimKeyWithPolicyParent` (covers `AgentKeyStore.ensure`); prune -> `invalidate`; `cmd/ws-mcp/dashboard.go` closes the daemon's shared records. 5 `TestLineageWiring*` tests.
- `bb1be04165` 14 `TestLineage*` regressions covering every bullet of item 3 (2000 unrelated keys -> warm walk bounded by subtree + roots with no listing; cold store over a populated index reads no unrelated `key.json`; per-root stat dedup; mint/mutate not blocked by a held cold build; standalone cross-process mint/prune/out-of-band delete; steady state with no listing/index load; DB placement leaves `keyStoreMods` unchanged; newer schema untouched while answers stay correct; deleted/corrupt/older index rebuilt; pending pickup; racy stamp; BFS/`include_dead`/`scope`/`unnoted_only`/parent-only touch).
- `586d1d66d8` `ai-docs/manuals/ws-mcp.md` `### Session key store`: lineage index and `session-lineage.db` operations paragraph.
- `61e37b380f` review fixes: a failed index write ends index use for that refresh (one busy wait per refresh); failed non-corrupt flushes back off 30s with ops queued; refresh landing deferred (panic cannot wedge the single-flight slot); a closed persistent lineage never reopens its handle; pending-key backoff (below).

Verification (Home Mac, local; no `w5090` profile on this host):

- `go vet ./internal/mcp/... ./cmd/ws-mcp/...` and `GOOS=windows go vet ./internal/mcp/ ./cmd/ws-mcp/`: pass, 0 warnings.
- `go test -race -count=1 -timeout 40m ./internal/mcp/...` on `61e37b380f`: every test passed except `TestWatermarkOverrideStrictValidation/nudge/blank_reason`, which failed on a ThreadSanitizer runtime `CHECK failed: tsan_rtl.cpp:94` crash (exit 66) inside a `git rev-parse` step, unrelated to this change; rerun alone `-race -count=3`: pass. `internal/mcp/toolgen`: pass.
- `go test -count=1 ./cmd/ws-mcp/`: pass.
- Leaf-level: `-race -run 'TestLineage|Children|Prune'` pass; new tests pass singly and with `-count=3 -race`.

Decisions:

- Prune write-through is `invalidate` (re-list on next call) rather than targeted row deletes, so a split/legacy layout union never drops a still-present key.
- The standalone (no shared records) lineage is non-persistent: it opens the DB only inside a refresh that needs it and closes it before returning, never compacts, and a standalone mint opens nothing (Windows `TempDir` cleanup stays possible). The daemon's persistent instance keeps one handle and runs compaction, closed through `SessionRecordCaches.Close`.
- `(3868)` pending-retry refinement (performance review, Important): a pending key is re-read on every validation within `lineagePendingGrace` (= `wsdashboard.FileCacheRacyWindow`, 2s) of its first sighting, then at most once per `lineagePendingRetryAfter` (30s). A claim writes `key.json` right after its `mkdir` under the record lock, so a real claim in progress is always inside the grace; only crash-cut or malformed directories back off, and they no longer force a refresh on every `children` call.
- Review (lite): `code-review-lite` and `code-review-performance:medium`, one Important each, both fixed in `61e37b380f`. Minor findings left as is: the queued-op list grows while the index stays unavailable (cache warmth only, bounded by mints/prunes during the outage); a root-stamp change costs one O(N) listing diff partly under `l.mu` (CPU only, no I/O); RAM edges scale with all retained keys (~150-250 B/key, per `(3874)`); a prune-driven flush opens the compaction connection even when no trigger is due; `close()` with no open handle drops queued ops (cache warmth only).


## Resolution (2026-12-14)

session.children walks a RAM key->parent lineage index backed by the self-healing session-lineage.db side-index; no full key-store scan or s.mu-held I/O.
