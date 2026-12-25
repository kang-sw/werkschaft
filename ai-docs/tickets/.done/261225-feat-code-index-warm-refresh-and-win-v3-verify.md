---
title: "코드 인덱스: Warm 갱신·SQLite 최적화 및 Windows V3 검증"
parent: 261225-epic-optimistic-layered-treesitter-symbol-grep
related:
  261225-feat-code-index-core-and-symbol-grep: landed Slice 1 (.done/)
  261225-feat-fs-grep-hybrid-usage-and-lexical-kinds: Slice 2 (ready/, landed on develop 57229b62)
  261225-feat-code-index-cpp-rust-3tier-extractor: Slice 3 (todo/, narrowed to C++-only per epic (55)=a)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 56d6b6ad7b534fcc
sage-review-completeness-reviewed: 56d6b6ad7b534fcc
completed: 2026-12-26
---

# Code Index Warm Refresh, SQLite Optimization, and Native Windows V3 Verification (Slice 4)

## Background

The Slice 1 warm definition lookup misses its `<50 ms` p95 budget on every repo measured on the Office PC. The earlier assumption of a flat `~130-200 ms` `git status` floor on every query was inaccurate; the measured picture is three distinct bottlenecks plus a benchmark-harness portability gap.

### Empirical Baselines

Office PC `C0000146`: Windows + AhnLab V3, Go 1.26.3, Core98 pack, `origin/develop @ 621977f2`, 0 V3 / SQLite lock errors. macOS baselines are from the Home Mac.

**All 4 repos FAIL `<50 ms` warm p95** (p50 / p95):

| Repo | Size | p50 / p95 |
| --- | --- | --- |
| `devenv` | 17,529 files, 144.2 MB DB+WAL, 149.8k syms | `126.2 / 145.1 ms` |
| `Repo A` | 2,280 files, 1,737 C++ | `63.1 / 67.7 ms` |
| `Repo B` | 1,974 files, 1,448 C++ | `47.0 / 89.4 ms` |
| `Repo C` | 6,262 files, 569 C++ | `59.2 / 71.4 ms` |

**Bottleneck A (universal V3 warm floor).** `Manager.Search` (`manager.go:150`, calling `refresh` at `:217`) -> `refresh` (`snapshot.go:170-183`) invokes `worktreeInfo` (`git rev-parse`, `git.go:97-105`) on EVERY warm query before the 2 s TTL check. It costs `37.5-39.5 ms` p50 / `41.6-46.8 ms` p95 regardless of repo size (75-93% of the 50 ms budget). `os.Stat(.git/index)` costs `0.00 ms` (max `0.41-0.72 ms`).

**Bottleneck B (SQLite broad-prefix scan).** Pure `sqlite_query_only` (zero git calls) takes `93.2 ms` p50 / `110.4 ms` p95 on `devenv` (`144.2 MB` DB+WAL, `149.8k` syms) and `9.7-26.4 ms` p50 / `29.4-51.3 ms` p95 on the 2k-6k-file C++ repos. Code-audit root causes:

- Default ~2 MB SQLite page cache (`storeDSN` at `store.go:137-145` sets no `cache_size`) versus a 144 MB DB+WAL; `store.go:41` only caps the journal at `storeJournalSizeLimit = 64 << 20`, and no explicit `wal_checkpoint` exists anywhere under `internal/wscodeindex`.
- BM25 `symbols_fts.rank` is computed and sorted across all trigram candidates (`ftsStatement` at `query.go:340-359`: `ORDER BY s.tier, symbols_fts.rank, wf.path, s.start_line, s.id` + `LIMIT ?` bound to `rowCap+1` = `50001` via `query.go:112` and `RowCap = 50000` at `index.go:11`).
- The 240 B `sig` (`extract.go:43`) is indexed in the default `symbols_fts` (`store.go:82-86`).

Advisory Home Mac probe (2026-12-25, copy-only `devenv` DB: 150,916 syms, 12,694 blobs, 112.3 MB DB + 31.5 MB WAL): `wal_checkpoint(TRUNCATE)` leaves a 0 B WAL; `PRAGMA cache_size=-20000` cuts warm p95 2.7-3.8x (`New` 26.9 -> 7.0 ms, `Handle` 15.1 -> 5.6 ms, `Close` 19.9 -> 16.5 ms, and 8.5 ms without BM25 rank); `symbols_fts_data` is 54.05 MB (48%), and a names-only FTS shrinks it by more than 60% to 22.0 MB. Not a V3 measurement; the Stage 2 gate still follows `(60)=a`/`(64)`.

**Bottleneck C (post-2 s-TTL synchronous `git status`).** The actual 1-file re-parse + SQLite WAL delta is only `+5.4..+8.3 ms`. 95-98% of post-TTL refresh (`143-502 ms` on V3; `git status` `106-468 ms` on V3, and `p50 231 ms / p95 263 ms` on macOS `devenv`) is the synchronous `git status --porcelain=v1 -z -uall` (`codeGit.status` at `git.go:245-290`, called from `snapshot.go:200`).

**Harness portability gap.** `agents-plugin-tool/internal/mcp/fs_symbol_timing_test.go:98-106` hardcodes Go-oriented patterns (`"New"`, `"Close"`, etc.) and `kind: ["fn","method"]` with an exact `fsSymbolDefaultLimit` row assertion. It fails on non-Go (C++) repos before printing timings.

## Deferral Gate (satisfied)

`(48)=a` (2026-12-25) kept this ticket in `todo/` until Office PC (`C0000146`) Windows V3 benchmarks identified the real pain points. The Office V3 report above satisfies the gate; promotion to `ready/` is authorized by `(54)=a`.

## Slice 1 Landed Facts

- Slice 1 (`261225-feat-code-index-core-and-symbol-grep`) is in `.done/` (merged `55076afdab`, sweep closed `cb8b726736`). Code lives in `agents-plugin-tool/internal/wscodeindex/`; grammars come from the Core98 pack through the local MIT-only `./third_party/gotreesitter-runtime`; the compatibility row is Row 88 (`ai-docs/manuals/release-compatibility.md:253`, T0).
- The warm snapshot reuse is in `internal/wscodeindex/snapshot.go` with an explicit `2 s` TTL (`snapshotTTL` at `snapshot.go:16-18`), keyed by worktree `HEAD` OID and git index mtime per `(41)=b`. Static worktree metadata comes from `gitWorktreeInfo` (`git.go:88-95`: `objectFormat`, `toplevel`, `commonDir`, `indexPath`, `head`).
- The 2 s racy-mtime re-read window lives in `indexer.go:30-32` (used by the mtime condition at `indexer.go:521-529`); `snapshot.go:30-33` is only the `snapshotNow` clock seam.
- `Manager` already owns `wg sync.WaitGroup` (`manager.go:53-58`) joined by `Close` (`manager.go:501-510`); no generation counter exists under `internal/wscodeindex`. `(*Server).Close` (`internal/mcp/process_env.go:823-835`) closes an owned manager via `closeCodeIndex` (`internal/mcp/code_index.go:24-38`); the `Server.codeIndex` field is at `internal/mcp/server.go:59-66`.

## Decisions

- `(8270)=a` — Owner WB `(7627)=a`, 2026-12-26 08:24 KST. Accept Slice 4 with a documented exception to the warm p95 target of <50 ms after the stop under `(7601)=b`. Office V3 measured 59.74 ms on devenv and 52.98 ms on Repo B. Both missed. Controls A and C passed at 41.44 and 41.49 ms. Post-idle and full post-edit passed at 30.03 and 46.17 ms, and all 23 query tests passed. Workdir-write post-edit measured 570.80 ms (advisory). The held ticket `261226-feat-code-index-scoped-staging-event-suppression` carries the remaining warm-latency and workdir-write work. This decision authorizes closure with the measured misses and leaves the 50 ms target unchanged.

- (7601)=b / (8055)=b, Owner 2026-12-26 06:55 KST via HD. For Phase 2 this supersedes the Stage 2 remedy and post-miss closure in (57), (60) and (64). Keep the Office warm p95 gate below 50 ms. Allow 1–2 days plus review for an unsorted narrow candidate read, ordering in Go with a bounded SQL fallback and batched page hydration. Limit production edits to `internal/wscodeindex/query.go` and tests to direct coverage. No schema, migration, on-disk or Row 88 changes. If any Office repo still misses, stop with measurements and return for direction. See the Phase 2 edition.

Owner-confirmed:

- `(7998)=a` (Owner `(7567)=a`, 2026-12-25) extends the `(56)=a` Rule 8 exception to **four** stable metadata checks only for packed refs and unborn HEAD. A new loose ref can override a packed one without changing `packed-refs`, so these layouts check both files plus HEAD and index. macOS wrapper counts from `1b3c94399a` measured detached 2 (1 Lstat + 1 Stat), loose and linked 3 (2 Lstat + 1 Stat), packed and unborn 4 (3 Lstat + 1 Stat). Stable hits opened zero files and launched zero Git processes. Within the 2 s racy window, a loose-ref reread took 7 operations (2 Lstat + 3 Stat + 2 opens) and returned to 3 as stamps aged. Confirm these counts on native Office Windows V3 in Phase 2.

- `(06)=a`: pure-Go optimistic layered design with 3-tier fallback stays intact; dirty overlay correctness is never traded for speed.
- `(25)=ok`: central DB stays separate from `ext-cache.sqlite` and `indexer/index.db`; cold parse cap `min(4, NumCPU)`.
- `(31)=a`: this is Slice 4; Slice 1 is landed, Slices 2 and 3 are siblings.
- `(32)=ok`: verified technical defaults (no build tags, DB at `Layout.SharedDir`, shutdown hook in `(*Server).Close`).
- `(41)=b` context: Slice 1 delivers bounded per-worktree warm snapshot reuse (worktree `HEAD` OID + git index mtime + explicit `2 s` TTL in `snapshot.go`) and conditional Tier 3 text counting.
- `(48)=a` (2026-12-25): deferral gate; satisfied by the Office PC Windows V3 + legacy C++ report (see Deferral Gate).
- `(54)=a`: advance Slice 4 before Slice 3, based on the Office PC Windows V3 + legacy C++ benchmark results (clears the `(48)=a` deferral gate).
- `(56)=a` (warm `git rev-parse` removal + Rule 8 exception): cache static worktree metadata (`toplevel`, `commonDir`, `indexPath`, `objectFormat`; per-worktree `gitDir = filepath.Dir(indexPath)`, covering both normal repos and linked worktrees) from one cold `git rev-parse`, and resolve `HEAD` in-process via 2-3 `os.Stat` calls (`gitDir/HEAD`, loose ref `commonDir/refs/heads/<branch>` or `packed-refs`, `indexPath`). Include a 2 s racy-mtime re-read (matching the indexer racy window at `indexer.go:30-32`), a `packed-refs` size cap, slow static-metadata revalidation, and automatic non-cached fallback to `git rev-parse` on any unrecognized ref layout (reftable, symref chain, target outside `refs/heads/*`, invalid OID/length, stat error, or oversized `packed-refs`). Owner-approved `performance.md` Rule 8 exception to Rule 4: 2-3 hot-path `os.Stat`s measured `0.00 ms` p50 / `0.7 ms` max on Windows V3 replace a 38-47 ms process spawn, with 0 FDs. Rejected: arming `wsdirwatch` metadata watchers (up to 3 handles/worktree) in Phase 1.
- `(57)=a` (two-stage T0 SQLite optimization + deterministic ordering + in-process warm state): keep all warm refresh stamps/metadata strictly in-process (never persisted to SQLite), preserving `storeSchemaVersion = 1` and Row 88 T0.
  - Stage 1 (mandatory, zero schema change): set `PRAGMA cache_size(-20000)` (~20 MiB/conn in `storeDSN`, `store.go:144`; explicitly NO `mmap_size` on Windows); run `PRAGMA wal_checkpoint(TRUNCATE)` after bulk cold indexing (matching `execjob/output_store.go:335-342`; the bulk finish commit is `indexer.go:686-750`); replace per-hit BM25 `symbols_fts.rank` ordering (`query.go:357`) with deterministic cheap ordering (exact-leaf -> prefix -> shorter name -> `wf.path`, `s.start_line`, `s.id`), preserving the exact `Confirmed`/`Exact` counts semantics (`fs_symbol_integration_test.go:151,210,255,278`).
  - Stage 2 (conditional, ONLY if a measured Office PC repo's warm p95 still misses `<50 ms` after Stage 1; originally `devenv`-only, widened to any Office repo by `(60)=a`): split `sig` into a separate FTS5 table (leaving the default `symbols_fts(name, qname)` trim) in a versioned cache filename (`code-index-v2.sqlite`), so older binaries keep reading/writing `code-index.sqlite` untouched without hitting `errStoreNewerSchema` fail-closed (`store.go:188-219`).
  - Rejected: in-place `storeSchemaVersion` bump on `code-index.sqlite` (downgrade break via `errStoreNewerSchema`); enabling `mmap_size` on Windows; keeping the expensive BM25 rank sort across thousands of trigram hits; persisting warm stamps to SQLite.
- `(60)=a` (Stage 2 trigger scope): Stage 2 triggers when any Office PC Windows V3 repo (`devenv` or a C++ repo) misses `<50 ms` warm p95 after Stage 1; Home Mac / WSL measurements are advisory. If any repo still misses `<50 ms` after Stage 2, record the miss in the phase `### Result` and open a follow-up ticket. Rejected: (b) `devenv`-only trigger with a documented C++ miss; (c) a hard `<50 ms` close gate across all 4 repos; (d) relaxing the trigger and pass bar to `<100 ms`.
- `(61)=a` (post-edit / post-idle latency gates): the Office V3 verification run gates on post-edit `fs.grep` p95 `<100 ms` and post-idle (`>2 s`) warm p95 `<50 ms` on `devenv` with a healthy watcher. Rejected: (b) report-only plus a follow-up; (c) a post-idle-only `<50 ms` gate with post-edit report-only.
- `(58)=a` (cross-platform `ws` dirty-hint/prefetch + Windows-only 1-handle subtree watcher):
  - Cross-platform (all OSes, 0 FDs): hook `ws/fs.edit` and `ws/fs.write` (`server_fs_write.go:173-196`: the `Written` hook composed with scratch tracking at `:173-179` is invoked by both `wsfs.Files.Write` and `Edit` at `internal/wsfs/files.go:471-476,589-594`, and the `fs.edit` branch is `:191-196`; composing without breaking scratch tracking; plus an `exec.*` completion hook if low-cost and clean — no job-finish callback exists in `internal/mcp` today, `server_exec_hosted.go:341-365,418-429` only uses `jobs.Launch`/`Tail`/`LegacyResult`) to bump a per-root atomic generation on `Manager` (recorded before `git status` starts so racing writes stay dirty) and trigger one bounded singleflight background prefetch per clone (joined on `Close` via `wg`). A same-script edit followed by `fs.grep` observes the bumped generation and refreshes synchronously, strictly preserving `(06)=a` overlay correctness. Retain the TTL backstop for external edits on macOS/Linux (0 FDs; `CGO_ENABLED=0` precludes macOS FSEvents, and O(dirs) kqueue/inotify violates `performance.md`).
  - Windows-only (`ReadDirectoryChangesW` subtree watcher): extend `internal/wsdirwatch` (today single-directory only: `watch.go:1-3,19-28`, public API `Start`/`StartFile`, and `watch_windows.go:249-258` passes `ReadDirectoryChangesW` `subtree=false`) with a Windows subtree watch mode (`WatchSubtree`, 1 handle per worktree, bounded by the 32-worktree cap at `manager.go:23`), filtering `.git/` and build-directory churn (narrowed by `(62)` to `.git/` and git-ignored paths only), and degrading cleanly to `git status` + TTL backstop on buffer overflow or unsupported paths (network/UNC, OneDrive, WSL). This re-scopes the prior freshness criterion to: zero staleness for `ws`-tool edits on all OSes (scoped by `(63)` to same-`Manager` `fs.edit`/`fs.write`) + Windows subtree watcher coverage for external edits on supported local paths + TTL backstop elsewhere.
  - Rejected: omitting the Windows subtree watcher (leaves 150-480 ms V3 stalls on external edits); adding O(dirs) kqueue/inotify watchers on macOS/Linux.

Auto-confirmed during fact grounding and Sage review (2026-12-25), acknowledged by the lead:

- `(59)`: the current FTS order leads with `s.tier` (`query.go:357`), and its keyset resume predicate/`ftsKey` carry `symbols_fts.rank` (`query.go:345-347`). Stage 1 replaces only the `symbols_fts.rank` key, keeping `s.tier` as the leading key: `s.tier -> exact-leaf -> prefix -> shorter name -> wf.path, s.start_line, s.id`, with the keyset predicate and `ftsKey` carrying exactly the computed replacement keys instead of `rank`. The exact-leaf and prefix keys compare against the plan's `exact` literal under the plan's own case-fold mode, and only when `exact` is set; for regex, multi-literal, or `match_in=signature` plans without `exact`, those two keys are dropped and the order is `s.tier, length(name), wf.path, s.start_line, s.id`. Rejected: dropping the leading `s.tier` key (changes Slice 1 tier precedence, which `(57)=a` did not address); picking an arbitrary literal from a multi-literal `ftsMatch` (`query.go:129-138,288-303`) as the reference.
- `(62)` (announced, from `(58)=a` + epic `(41)=b`, design review): on Windows, while the subtree watcher is healthy for a supported local root, warm snapshot reuse is not bounded by `snapshotTTL` and needs no synchronous `git status`; each watcher event bumps the same per-root generation as the `ws` dirty-hint and starts the singleflight prefetch. The watcher must be armed before the first `git status` whose snapshot it vouches for. Its filter may drop only `.git/` and git-ignored paths, never tracked or indexable paths. On overflow, an unsupported path, or watcher failure, the root falls back to `git status` + the `2 s` TTL. Rejected: keeping the `2 s` TTL plus synchronous `git status` on Windows with the watcher used only for in-TTL invalidation (leaves the 143-502 ms post-TTL V3 stall); filtering by build-directory name (can drop indexable paths and, once the TTL is lifted, leave results stale indefinitely, violating `(06)=a`).
- `(63)` (technical, review): dirty-hint plumbing. The `fs.write`/`fs.edit` `Written` hook passes the absolute written path to a `Manager` entry point, which maps it to a known root by path-prefix match against its existing snapshots without starting git; unknown roots are ignored (no cold index is started by a write). Prefetch runs only for roots that already hold a warm snapshot in this `Manager`, using a fresh guarded scope built from the writing session's binding (`OpenDirty` host file guard as in `fs_symbol_scope.go:412-421`, `Env`, and resolved `code_index` config); the prefetch owns that scope until it finishes and is joined by `Close` via `wg`. Update the `Manager` capability-lifetime invariant (`manager.go:50-52`, `index.go:38-44`) to state this. The freshness guarantee is scoped to same-`Manager` `fs.edit`/`fs.write`: edits through another `ws-mcp` process, `exec.*`, or Bash (for example `git checkout`) fall back to the Windows watcher or the TTL. The `exec.*` completion hook stays optional because no job-finish callback exists today. Rejected: prefetching with `Options` lacking `OpenDirty` (lets protected dirty files into the shared index); prefetching roots without a warm snapshot (unbounded cold indexing triggered by a write).
- `(64)` (technical, review; reconciled with `(60)=a`): the Stage 2 gate is decided by native Office PC Windows V3 measurements (the baseline `(57)=a` refers to): Stage 2 triggers if any Office repo (`devenv` or a C++ repo) misses `<50 ms` warm p95 after Stage 1; Home Mac or WSL measurements are advisory. Phase 1 lands Stage 1 and records the advisory measurement; if Phase 2's Office V3 run misses the gate, Stage 2 lands in Phase 2. The Row 88 note update goes with whichever phase lands Stage 2. If Stage 2 lands, the old `code-index.sqlite` (+WAL) is retained intentionally because older binaries may still use it, and the Row 88 note says so. Rejected: deciding the gate on a non-V3 machine (can skip Stage 2 and then fail the Office acceptance with no phase owning Stage 2).
- `(66)` (technical, design review round 2): path-targeted refresh. Today every non-warm refresh runs `codeGit.status` (`snapshot.go:200`, 106-468 ms on V3), which by construction misses the `(61)=a` post-edit gate. When the previous snapshot is still vouched for (inside `snapshotTTL`, or past it with a healthy watcher per `(62)`), and the only changes since it are the `(63)` hinted paths plus watcher event paths, refresh re-reads just those paths through the guarded `OpenDirty` and feeds them into the existing incremental path (`runIncremental`, `snapshot.go:211-212`) with no `git status`. The targeted `changes` set is the previous snapshot's overlay entries carried forward with their recorded actions, plus the hinted and watcher paths (classified as modified, deleted, or added from the write/event and an `os.Stat`). This matters because `runIncremental` restores every previous-overlay path missing from `changes` to its `HEAD` blob through `git ls-tree` (`indexer.go:193-205`). A targeted refresh never restores paths through `ls-tree`; only a full `git status` refresh may mark a path clean again. The snapshot's `checkedAt` stays unchanged so the TTL backstop is not silently extended. A hinted or watcher path absent from the snapshot's tracked mapping (a new or untracked file) takes the targeted path only when an in-process ignore matcher proves it is not ignored under the `(67)` sources. Otherwise it forces a full `git status` refresh, because `git status -uall` never lists ignored files, and including an unproven path could index ignored files that a healthy Windows watcher would never refresh away. It falls back to a full `git status` refresh when the targeted `changes` set exceeds `maxOverlayPaths`, when a watcher overflow is reported, or when `HEAD`/index stamps changed. In the `(61)=a` gate, "post-edit" means the next `fs.grep` issued immediately after the `fs.edit`/`fs.write` returns, as in the same `ws/do` script. Rejected: synchronous `git status` on every generation bump (fails `(61)=a` by construction); advancing `checkedAt` on a targeted refresh (extends the TTL window without a status check); passing only the hinted paths as `changes` (resets other uncommitted edits to `HEAD` and spawns `ls-tree`, violating `(06)=a`); including unknown new paths by default (indexes git-ignored files).
- `(67)` (technical, design review round 2): watcher ignore rule. The minimum correct filter drops only `.git/`. An optional in-process cached ignore matcher may also drop a path only when it matches an ignore pattern AND the path is absent from the snapshot's tracked mapping. The matcher may be conservative: a miss only causes an extra refresh, never a dropped indexable path. It never spawns git per event. The matcher covers in-tree `.gitignore` files, `info/exclude` (under `commonDir`), and the `core.excludesFile` path resolved at cold start. Changes are detected by watcher events for in-tree `.gitignore` files and by `os.Stat` stamps (reusing the `(56)` stat-stamp approach). The stamps are taken only when an ignore decision is needed for a path absent from the tracked mapping, either proving it not ignored for `(66)` or before the watcher drops an event as ignored (at most once per batch of drained events), and only for `info/exclude`, the resolved excludesFile, and, on roots without a watcher, the `.gitignore` files on that path's ancestor chain. Warm queries and targeted refreshes of tracked paths stay within the `(56)=a` 2-3-stat budget, and the stat cost never scales with the tree. Any detected change invalidates the matcher and forces the next refresh to be a full `git status` refresh. A path whose ignore status depends on a source the matcher does not cover is treated as unknown: it is never dropped from watcher events, and `(66)` sends it to a full refresh. Rejected: a bare pattern matcher (would drop tracked files matching an ignore pattern); `git check-ignore` per event (restores the spawn cost).
- `(68)` (technical, design review round 2): watcher delivery barrier. Before reusing a snapshot past `snapshotTTL`, the query drains already-completed `ReadDirectoryChangesW` notifications without blocking. The staleness window for external edits on watched roots is the watcher delivery latency, which replaces the 2 s TTL window. Tests wait causally via `wstestutil.Wait` until the watcher's delivered-event generation reflects the edit, then query, never on a fixed delay. Rejected: an undefined "appears on the next query" condition (flakes under `testing.md`).
- `(69)` (technical, design review round 2): watcher handle bound and lifetime. `maxManagerClones = 8` (`manager.go:20`) x `maxCloneSnapshots = 32` (`manager.go:23`) would imply up to 256 handles, so the `WatchSubtree` count is capped at 32 per `Manager` in total, matching the bound `(58)=a` states. Snapshots beyond the cap use `git status` + TTL and record a `(65)` fallback reason. A watcher closes when its snapshot is evicted or its clone store is closed under least-recently-used eviction, and `Close` joins it via `wg`. Rejected: 1 handle per snapshot across all clones (up to 256 handles).
- `(65)` (technical, review): both new fallback paths (in-process HEAD -> `git rev-parse`, and `WatchSubtree` -> `git status` + TTL) increment an internal per-`Manager` counter by reason, readable by tests and logged at debug level; the timing test and the Office V3 report assert or report these counters. No new MCP tool, field, or config key (T0). Rejected: silent degradation (a permanently degraded repo would quietly restore the 38-47 ms spawn or the post-TTL stall).

**Compatibility Tier: T0 transparent** (`ai-docs/manuals/release-compatibility.md`, Row 88). The amended phase preserves `code-index.sqlite` schema v1, cache names, deterministic ordering, configuration and MCP contracts. All additional query state is request-local.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/; Row 88 at `:253`)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/); Rules 4, 6, 7, 8 apply, with the explicit `(56)=a` Rule 8 exception to Rule 4 for the in-process HEAD `os.Stat`s.
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/): unified 1m/3m wait criteria, no raw `time.Sleep`, `//go:build timing` for elapsed-time measurements, Windows static guards.
- Native Windows verification follows `ai-docs/manuals/windows-dogfood.md`.
- Zero new resident processes: `core.fsmonitor=false` stays intact (`git.go:51-53`); at most 3 resident `ws-mcp` processes; no sidecar.
- `CGO_ENABLED=0` cross-build must pass for `darwin/arm64`, `linux/amd64`, and `windows/amd64`.
- Zero new `code_index.*` config keys and zero new MCP tools or fields.
- Existing `clock.advance(snapshotTTL)` tests must be updated cleanly under `testing.md` (12 sites: `integration_test.go:103`; `integrity_test.go:344,359`; `manager_test.go:96,222,297,592`; `snapshot_overlay_test.go:37`; `snapshot_test.go:289,329,368,460`, all under `internal/wscodeindex`).
- `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, `TestWindowsTestStaticGuards`, and `TestTestwaitRatchet` must pass.

## Prior Decisions

- 4625e3334a (2026-12-25, commit): "Warm path stays git-status-free and DB-free in refresh; validation moved into the query's existing deferred read tx (one indexed row lookup it already did), so a warm hit costs no extra round trip" — bearing: supports
- 4625e3334a (2026-12-25, commit): "Schema stays version 1 (unshipped, no published DB): worktrees gets revision TEXT NOT NULL without migration. Rejected: bump + migration code for a DB that exists nowhere." — bearing: constrains
- c769e1ee52 (2026-12-25, commit): "Filtering in codeGit.status is safe because worktree_files only ever holds indexablePath paths (lsTree and readChanged both filter), so non-indexable status entries never mapped, restored, or unmapped" — bearing: constrains
- c769e1ee52 (2026-12-25, commit): "Chose an explicit overlayComplete flag (zero value = not complete) over the old nil-overlay sentinel so a retained partial overlay cannot be mistaken for a complete one" — bearing: constrains
- 91c2ae51b3 (2026-12-25, commit): "Timing test: WS_CODE_INDEX_TIMING_SOURCE/GRAMMAR_DIR were stripped by the shared TestMain scrub; registered via a timing-tagged init() in inheritedWSEnvExemptions, shared TestMain untouched." — bearing: supports
- fc09a1bd02 (2026-12-25, commit): "Warm-hit condition: each round bumps the clone's index mtime so the priming call refreshes, then only calls starting within 1.5 s of the prime (inside the 2 s snapshot TTL) are sampled" — bearing: constrains
- 987971b67d (2026-12-20, commit): "Governing constraints unchanged: bounded 2-file fix ..., T0 transparent, no daemon/schema/store changes, notification stays synchronous before returning" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wscodeindex git.go snapshot.go store.go query.go indexer.go manager.go; internal/mcp server_fs_write.go fs_symbol_timing_test.go; internal/wsdirwatch watch_windows.go plus new subtree mode |
| scope.surface | cross-module | wscodeindex Manager dirty-hint consumed by internal/mcp fs.write/fs.edit hook; wsdirwatch subtree mode consumed by wscodeindex; no MCP tool or arg change |
| scope.new_public_symbol | yes | wsdirwatch WatchSubtree (current exported API only Start watch.go#L19-L40 and StartFile watch_file.go#L8-L18); a package-exported Manager generation-bump entry point for internal/mcp |
| scope.new_type_contract | yes | conditional Stage 2 code-index-v2.sqlite with a separate sig FTS5 table; Stage 1 keeps storeSchemaVersion = 1 at store.go#L22-L24 |
| scope.test_surface | existing | manager_test.go snapshot_test.go integrity_test.go integration_test.go snapshot_overlay_test.go query_test.go store_test.go under internal/wscodeindex; internal/mcp fs_symbol_timing_test.go fs_symbol_integration_test.go; wsdirwatch watch_windows_test.go; no git-spawn counting seam exists yet |
| complexity.reuse_points | confirmed | wal_checkpoint(TRUNCATE) at execjob/output_store.go#L335-L342; Manager.wg manager.go#L53-L58 joined in Close #L501-L510; Written hook wsfs/files.go#L471-L476 and #L589-L594; ReadDirectoryChangesW call watch_windows.go#L249-L258; inheritedWSEnvExemptions append fs_symbol_timing_test.go#L61-L65 |
| complexity.side_effect_risk | high | replaces the warm freshness check on every fs.grep kind query; new hook on every fs.write and fs.edit; background prefetch goroutines; Windows watcher handles up to 32 per clone |
| risk.correctness | high | in-process HEAD resolution across loose, packed, detached, unborn, linked-worktree and reftable layouts; racing-write generation must keep (06)=a overlay correctness; ordering change must keep Confirmed and Exact counts and keyset paging at query.go#L345-L347 |
| risk.fit | moderate | owner-approved performance.md Rule 8 exception per (56)=a; wsdirwatch is documented as single-directory only at watch.go#L1-L3 |
| risk.test | high | Windows-only watcher path needs native Office PC V3 verification; timing lane is opt-in via //go:build timing; 12 clock.advance(snapshotTTL) sites to migrate under TestTestwaitRatchet |
| risk.security_or_contract | moderate | Row 88 T0 at release-compatibility.md#L253; conditional code-index-v2.sqlite must avoid errStoreNewerSchema fail-closed at store.go#L204-L208; zero MCP surface change |

## Phases

### Phase 1: In-process warm HEAD/index fast path + Stage 1 T0 SQLite tuning + portable timing test

Goals:

- Implement the `(56)=a` in-process warm fast path in `internal/wscodeindex/git.go` and `snapshot.go`: one cold `git rev-parse` caches static metadata; warm queries resolve `HEAD` and the index stamp with 2-3 `os.Stat`s and fall back to `git rev-parse` on any unrecognized layout.
- Implement `(57)=a` Stage 1 in `store.go`, `query.go`, and `indexer.go`: `cache_size(-20000)`, post-bulk-index `wal_checkpoint(TRUNCATE)`, deterministic cheap ordering replacing BM25 rank.
- Make `internal/mcp/fs_symbol_timing_test.go` (`//go:build timing`; hardcoded queries `:98`, kinds `:99`, exact `len(cold.Rows) != fsSymbolDefaultLimit` check `:103-106`, `fsSymbolDefaultLimit = 20` at `fs_symbol_scope.go:23-25`) portable: dynamic discovery of a `>=20`-hit 3-rune prefix, `WS_CODE_INDEX_TIMING_QUERIES` / `WS_CODE_INDEX_TIMING_KINDS` / `WS_CODE_INDEX_TIMING_P95` env overrides registered in `inheritedWSEnvExemptions` (`server_test.go:33-38`, extended by the existing timing-tagged append at `fs_symbol_timing_test.go:61-65`), and no exact `fsSymbolDefaultLimit` row assertion on non-Go repos.
- Stage 2 gate per `(64)`: record the Stage 1 warm p95 measurement (advisory off the Office PC). If Office PC Windows V3 measurements are available in this phase and any repo (`devenv` or a C++ repo) is still `>=50 ms` per `(60)=a`, apply `(57)=a` Stage 2 here (the `sig` FTS split in `code-index-v2.sqlite` with the old-binary-safe file separation, plus the Row 88 note); otherwise Phase 2 decides it.
- Add the `(65)` fallback counters for the in-process HEAD path.
- Implementation-chosen constants (record the chosen values in the Result): `packed-refs` size cap and the static-metadata revalidation interval.

Files: `internal/wscodeindex/git.go`, `snapshot.go`, `store.go`, `query.go`, `indexer.go`, `internal/mcp/fs_symbol_timing_test.go`, and the corresponding tests (including `manager_test.go`).

HEAD edge cases to cover with tests:

1. Normal repo (branch ref, loose).
2. Linked worktree (`gitDir` separate from `commonDir`).
3. `packed-refs` branch ref.
4. Detached `HEAD`.
5. Unborn branch.
6. Reftable / unknown layout -> automatic `git rev-parse` fallback.
7. New commit bumps the loose ref mtime within the racy window -> re-read.
8. `git gc` / `git pack-refs` moves a loose ref into `packed-refs` between queries.

Verification (quantitative):

- Warm p95 `<50 ms` on `devenv` (target `<30 ms`) measured with the portable timing test; non-Office measurements are advisory and the Stage 2 gate is decided per `(64)`.
- HEAD fallback counters (`(65)`) are zero for the supported layouts and non-zero for the reftable / unknown-layout case.
- Zero `git rev-parse` process spawns on warm queries (counted in the test) and 0 new FDs. No git-spawn counting seam exists under `internal/wscodeindex` today (the only test git spawn is the `gitRepo.git` helper at `snapshot_test.go:95-105`), so the test needs one.
- Deterministic ordering tests per `(59)`: `s.tier` -> exact-leaf -> prefix -> shorter name -> `wf.path`, `s.start_line`, `s.id`, including keyset paging across windows; `Confirmed`/`Exact` counts unchanged (`fs_symbol_integration_test.go:151,210,255,278`).
- Existing TTL tests updated cleanly under `testing.md`; `storeSchemaVersion` stays `1` for Stage 1.

### Result (18e8fd4bdd) - 2026-12-25

- Implemented warm HEAD resolution and per-Manager fallback counters, Stage 1 SQLite tuning with deterministic FTS keyset paging, and a portable timing test. Packed refs are capped at 8 MiB and static metadata is revalidated after 5 minutes. The cache stays at schema v1, T0 against v0.56.2.
- On macOS, stable detached HEAD took 2 metadata checks, loose and linked refs took 3, and packed and unborn refs took 4 under `(7998)=a`. No stable hit opened a file or launched Git. A loose-ref reread inside the 2 s racy window took 7 operations and returned to 3 as stamps aged.
- The solo macOS timing run on 17,664 files measured 100 warm queries at p50 12.17 ms, p95 27.25 ms and max 29.28 ms with zero fallbacks and 83.58 process-wide counted wrapper operations per call. This is advisory. Office V3 measurements in Phase 2 decide Stage 2.
- Linux passed 232 package tests and skipped one real reftable fixture because the installed Git lacked support. That fixture passed on macOS. Mac checks also passed for focused HEAD and ordering tests, four manager race tests, six MCP counting and overlay tests, timing helpers including Python-only discovery, and the wait and Windows static guards. One SSH transport warning and zero Go warnings.
- Four independent large reviewers checked `cdb516b2969a..6503b7446455`. A fresh reviewer cleared the test repair in `18e8fd4bdd`. That repair adds coverage for an already warm layout becoming unsupported, including one fallback count and one rev-parse per observation.

### Phase 2: Cross-platform `ws` dirty-hint/prefetch + Windows `wsdirwatch` subtree watcher + native Windows V3 verification

Depends on Phase 1.

Goals:

- Implement `(58)=a` cross-platform generation bump and bounded singleflight prefetch with the `(63)` plumbing and guarded scope, plus the `(66)` path-targeted refresh that skips `git status` for hinted and watcher paths.
- Implement the Windows-only `WatchSubtree` mode with the `(62)` contract (watcher-healthy reuse past `snapshotTTL`, clean degradation), the `(67)` ignore rule, the `(68)` delivery barrier, the `(69)` handle cap and lifetime, and `(65)` fallback counters.
- Verify the revised query path on native Office Windows V3 under `ai-docs/manuals/windows-dogfood.md` and the (7601)=b decision below.

Files: `internal/mcp/server_fs_write.go`, `internal/wscodeindex/manager.go`, `index.go` (invariant comment), `snapshot.go` and `indexer.go` (`(66)` targeted refresh into the incremental path), `internal/wsdirwatch/watch*.go`, corresponding tests. The approved revision adds only `internal/wscodeindex/query.go` and its direct tests.

Verification (quantitative):

- Same-`Manager` `fs.edit` / `fs.write` followed by `fs.grep` shows the edit immediately without a TTL wait; cross-process and `exec.*` edits are covered by the Windows watcher or the TTL (`(63)`).
- Prefetch never starts for a root without a warm snapshot, and a prefetch honors the `OpenDirty` guard (a protected dirty file stays out of the index).
- Racing-write generation safety: a write landing while `git status` runs stays dirty on the next query.
- Windows `WatchSubtree` buffer overflow and unsupported-path (UNC, OneDrive, WSL) fall back to `git status` + TTL, results stay correct, and the `(65)` fallback counter records the reason.
- A same-`Manager` edit followed immediately by `fs.grep` runs no `git status` when the `(66)` targeted-refresh preconditions hold, keeps `checkedAt` unchanged, and falls back to full `git status` when the targeted `changes` set exceeds `maxOverlayPaths`, on a watcher overflow, or on a `HEAD`/index change.
- With tracked files A and B both edited, a hinted edit to A leaves B's edited content in the results, and the targeted refresh spawns no `git ls-tree`/`git status` (`(66)`).
- A `ws` write to a git-ignored file inside the worktree never appears in the results, on any OS (`(66)`); a write to a new non-ignored file appears, via the targeted path when the matcher proves it not ignored, otherwise via a full refresh.
- With the watcher healthy, a query after more than `2 s` idle runs no `git status` (`(62)`); an external edit to an indexable file appears on the first query after the watcher delivered it (`(68)` causal wait); a tracked file matching an ignore pattern is never dropped (`(67)`); a change to an in-tree `.gitignore`, `info/exclude`, or the resolved `core.excludesFile` forces a full refresh.
- At most 32 `WatchSubtree` handles per `Manager`; watchers close on snapshot eviction, clone-store eviction, and `Close` (`(69)`).
- `(61)=a` gates on the Office V3 run: post-edit `fs.grep` p95 `<100 ms`, and post-idle (`>2 s`) warm p95 `<50 ms` on `devenv` with a healthy watcher.
- Waits use unified `wstestutil.Wait*`; `CGO_ENABLED=0` cross-builds for `darwin/arm64`, `linux/amd64`, `windows/amd64` pass.
- Native Windows V3 report on the Office PC: 0 V3/SQLite lock errors, warm p95 `<50 ms` on `devenv` and each Office repo (stop on any miss under `(7601)=b`), post-TTL and post-edit latency against the `(61)=a` gates, `(65)` fallback counters, and file-op counts per `performance.md` Rule 7.
- Static, wait, and process guards pass: `TestSelfSpawnGuard`, `TestThreeProcessLiveGuard`, `TestWindowsTestStaticGuards`, `TestTestwaitRatchet`.

#### Local checkpoint at `723e5361af`

Phase 2 stays open for native Office V3. The branch includes guarded write hints and background prefetch, targeted overlays and Windows subtree watches. An admitting foreground search rechecks dirty paths that a prior guard denied. Guardless reads keep the TTL. A fake watcher reproduced the indefinite omission fixed in `73d8e20383` and `562e0f5fa8`. A separate intermittent credential-alias test failure under load passed three isolated retries. Its cause remains unconfirmed.

- Under `(8050)`, each retained watcher event still advances the root generation under `(62)`. A root can start at most one watcher-triggered background `git status` between foreground refreshes. This bounds idle Git scans during build churn. Targeted reads can continue until a batch needs another status. That batch stays pending for the next refresh. On path-list overflow the root requires a full refresh and discards the list. The refresh rechecks all prior dirty fingerprints. Write hints, guard checks and the freshness guarantees in `(06)=a`, `(62)`, `(66)` and `(67)` still apply.
- Full review covered `effeaff5ee..93ca838ae4` after integrating the usage search, C/C++ and router changes. Fresh correctness and performance reviews covered the repair in `93ca838ae4..723e5361af`.
- On macOS, 490 index and 357 MCP cases passed, plus 115 and 65 cases respectively under targeted race checks repeated five times. The unchanged directory watcher passed 26 cases and skipped one kqueue basename check. All four guards, the three target builds, Windows test compilation and Windows vet passed. No Go warnings.

The seven opt-in timing tests passed on macOS, where post-edit and post-idle targets are advisory. The final clone had 17,748 files. Each latency test ran alone. The counts below cover process-wide wrapper calls during each search. The fallback maps were empty. macOS uses the TTL without a native subtree watcher.

| Search at `723e5361af` | Samples | p50 (ms) | p95 (ms) | Counted file operations per search |
|---|---:|---:|---:|---:|
| Warm | 100 | 14.23 | 40.46 | 80.27 |
| Immediately after in-place edit | 40 | 930.60 | 1883.49 | 3.00 |
| Immediately after scoped replacement | 40 | 803.22 | 960.17 | 3.00 |
| After more than 2 s idle | 24 | 801.76 | 948.78 | 3.00 |

Warm p95 met 50 ms and missed the 30 ms stretch goal. The other three p95 values missed their respective targets in every Mac run. In the same row order, earlier p95 values in ms were 32.87, 189.52, 191.95 and 337.82 at `562e0f5fa8`, and 35.42, 532.29, 554.57 and 562.16 at `93ca838ae4`. The timings alone do not isolate the source of this variation. Office V3 decides the gates and Stage 2.

#### Edition (f2817adc68) - 2026-12-26

At `be478a193b` Office V3 warm p95 in ms was 73.13 on devenv, 45.12 on A, 76.65 on B and 42.89 on C. Healthy devenv passed post-idle (42.85) and in-place post-edit (55.34). Scoped replacement remained advisory at 557.60 under (8045). No V3/SQLite lock errors occurred. Diagnostic profiles (8056) implicated SQLite's bounded ordering tree and column conversions, plus page reads on `Res`. Precreating the config home did not reduce file operations or warm p95.

Under (7601)=b / (8055)=b the revised candidate query must keep the same FTS, worktree, parser and kind filters. Bound rows and retained bytes. Process only a complete candidate set in Go. On overflow close the probe and use the existing ordered SQL path before any Include callback. Keep one deferred read snapshot for validation, candidate reads, any fallback and one batched page fetch. Preserve tier, exact-leaf, prefix, shorter name, path, start and ID order, Include before scoped cap before RE2, exact counts, duplicate paths and paging. Check plan shape, reference parity, fallback and hydration. Rerun the unchanged Office gates after review.

#### Office V3 verification handoff

Follow `ai-docs/manuals/windows-dogfood.md` on native Windows with V3 enabled, a local fixed drive outside OneDrive for both the checkout and TEMP, Git, Go and the pinned Core98 pack. Use the reviewed branch and a dedicated PowerShell from `agents-plugin-tool`. Set `WS_CODE_INDEX_TIMING_GRAMMAR_DIR` to the pack's absolute grammar blob directory if it is outside the module cache. Run each timing test alone to keep the process-wide wrapper counters interpretable. Keep logs outside the fixture. Set `$repoA`, `$repoB` and `$repoC` to the same three Office repository paths (A and B C++, C Rust) before running. Preserve each log and exit code so a failed gate on one repository leaves the rest measurable.

```powershell
$devenv = (Resolve-Path ..).Path
$logs = Join-Path $env:TEMP ("index-v3-" + [guid]::NewGuid())
New-Item -ItemType Directory -Path $logs | Out-Null
$env:GOCACHE = (go env GOCACHE)
$env:GOMODCACHE = (go env GOMODCACHE)
$env:HOME = $logs
$env:TEMP = $env:TMP = $env:TMPDIR = $logs
$env:XDG_CONFIG_HOME = Join-Path $logs 'config'
$env:XDG_DATA_HOME = Join-Path $logs 'data'
$env:XDG_CACHE_HOME = Join-Path $logs 'cache'
$env:WS_MCP_NAMESPACE = $null
$env:WS_RSRC_DEV_CHECKOUT = $null
function Invoke-IndexVerification($label, $package, $pattern, $timeout, [switch]$Timing) {
    $options = @('-count=1', '-v', '-timeout', $timeout, '-run', $pattern)
    if ($Timing) { $options += @('-tags', 'timing') }
    $log = Join-Path $logs "$label.log"
    go test @options $package *> $log
    $code = $LASTEXITCODE
    Select-String -Path $log -Pattern '--- FAIL|DATA RACE|panic|WARN|--- SKIP|file ops|p95=|fallbacks|^ok\s'
    "$label exit=$code log=$log"
}
$repos = @($devenv, $repoA, $repoB, $repoC)
$env:CGO_ENABLED = '0'
$env:WS_CODE_INDEX_TIMING_P95 = '50ms'
$env:WS_CODE_INDEX_TIMING_QUERIES = $null
$env:WS_CODE_INDEX_TIMING_KINDS = $null
Invoke-IndexVerification subtree ./internal/wsdirwatch '^Test(WatchSubtree|Subtree|WatchReportsEntryNames)' '15m'
Invoke-IndexVerification index ./internal/wscodeindex '^Test(Head|Manager|Targeted|Dirty|Watch|Prefetch|Query)' '20m'
Invoke-IndexVerification mcp ./internal/mcp '^Test(FSSymbol|FSGrep|CodeIndex|DoFSGrepSymbol|FSWrite|FSEdit)' '50m'
$i = 0
foreach ($repo in $repos) {
    if (!$repo) { throw 'Set repoA, repoB and repoC to the Office checkouts' }
    $env:WS_CODE_INDEX_TIMING_SOURCE = (Resolve-Path $repo).Path
    Invoke-IndexVerification "warm-$i" ./internal/mcp '^TestFSSymbolWarmDefinitionLatency$' '50m' -Timing
    $i++
}
$env:WS_CODE_INDEX_TIMING_SOURCE = $devenv
Invoke-IndexVerification refresh ./internal/mcp '^TestFSSymbolRefreshLatency$' '50m' -Timing
```

- Check exits and skips for each command. Confirm `TestWatchSubtreeNativeDeliversNestedChangesDrainsAndCloses`, `TestWatchWindowsNativeExternalEdit`, watcher admission and teardown. Distinguish injected overflow coverage from any real kernel overflow observed under bulk churn in a disposable clone. Check that the MCP fixture sees external edits with live watchers. Confirm the `(7998)=a` stable 2/3/4 checks and 7-to-3 racy transition. Report V3/SQLite lock errors (expect zero), fallback counts by reason, p50/p95, wrapper-only file operations per call and before/after file activity per Rule 7. Counters exclude raw filesystem calls including the classification `Lstat`. Check for first-sample outliers after the cohort’s own `git status`, which can update the index.
- If feasible, also watch a disposable Windows worktree during a real in-tree build. For `(8050)`, trace the background `git status` count between foreground searches and record watcher fallbacks and warm p95 separately. The timing tests clone HEAD, so building in the source checkout alone does not exercise their watcher.
- Under `(7601)=b`, stop on any Office warm p95 at or above 50 ms. Report the measurements with Phase 2 open for direction.
- On devenv with a healthy watcher, require p95 below 50 ms after idle and below 100 ms after in-place edits. Report scoped replacements separately under `(8045)`. If their p95 reaches 100 ms or more, record the gap explicitly and propose registering exact staging paths before creation for watched roots only, excluding them until publication and delivery while keeping the final target visible.
- Carry this limitation into the Phase 2 Result. The watcher drops Git internals except observed `.git/info/exclude` and `.git/config` changes. All unknown and untracked paths go through Git. An external ignore source change alone can leave previously untracked paths visible or missing until a new in-root untracked or unknown path event, cold start or full status refresh. No extra warm stats are spent on external ignore files.

### Result (bc107197bd) - 2026-12-26

The Owner accepted the two warm latency misses under `(8270)=a`. Phase 2 delivered guarded write hints, bounded prefetch, targeted overlay refresh, Windows subtree watches and the query-only revision. Small, case-sensitive name-literal pages use an unsorted six-column FTS read, Go ordering and batched page hydration in one read snapshot. A probe beyond 16,384 candidates or 4 MiB of paths, or with unsupported text, falls back to ordered SQL before invoking Include. Compatibility remains T0 with no schema, cache filename or protocol change.

Native Office Windows V3 ran on `becdac93e9` with Go 1.26.3, CGO disabled, the pinned Core98 v0.59.0 pack, V3 and DLP active. Latencies are in milliseconds. Prior p95 is from `be478a193b`. File operations are process-wide wrapper counts per search.

| Cohort | n | p50 | Prior p95 | Final p95 | File ops | Outcome |
|---|---:|---:|---:|---:|---:|---|
| Warm devenv | 100 | 35.93 | 73.13 | 59.74 | 38.95 | Miss, accepted exception |
| Warm B (C++) | 100 | 31.52 | 76.65 | 52.98 | 38.97 | Miss, accepted exception |
| Warm A (C++) | 100 | 33.67 | 45.12 | 41.44 | 38.95 | Pass |
| Warm C (Rust) | 100 | 29.00 | 42.89 | 41.49 | 38.96 | Pass |
| Post-idle devenv | 24 | 25.78 | 42.85 | 30.03 | 38.96 | Pass, <50 ms |
| Full post-edit | 40 | 36.21 | 55.34 | 46.17 | 41.02 | Pass, <100 ms |
| Workdir-write post-edit | 40 | 538.07 | 557.60 | 570.80 | 40.95 | Advisory miss |

Office passed 23/23 query tests including all seven probe tests. The watcher stayed healthy, advancing three generations per full edit and eight per scoped replacement, with no generation change over idle. All six commands reported zero lock errors, warnings or skips. Manager fallback maps were empty. They do not expose per-query probe fallback. The earlier native run also passed 22 subtree, 93 index and 99 MCP cases, with four symlink-related skips across index and MCP. The isolated Mac warm cohort at `becdac93e9` measured p50/p95 10.21/24.52 ms with 83.58 wrapper operations per search.

Full review covered `f2817adc68..becdac93e9` with clean correctness, fit, test and performance receipts. The later merge of develop `9f2a5b2b2a` into `bc107197bd` left all reviewed Go paths unchanged. Local verification after that merge passed 497 index, 26 directory watcher and 101 targeted MCP cases, all four static/process guards, and targeted race checks (62 index and 9 MCP). One macOS basename test skipped because kqueue may omit entry names. Untagged vet and Windows test compilation passed for all three packages. CGO-free ws-mcp builds passed for darwin/arm64, linux/amd64 and windows/amd64. Zero Go warnings. The Office measurements above remain tied to the pre-merge reviewed commit.

The held ticket `261226-feat-code-index-scoped-staging-event-suppression` carries the remaining warm-latency and workdir-write work. Under `(67)`, changes to an external ignore source alone can leave previously untracked paths visible or missing until an in-root untracked or unknown event, cold start or full status refresh. The watcher observes in-tree ignore changes, `.git/info/exclude` and `.git/config`, and sends unknown and untracked paths through Git without extra warm stats for external ignore files.


## Resolution (2026-12-26)

Owner WB (7627)=a / (8270)=a accepted the documented Office warm p95 exception. Four clean full-review receipts cover f2817adc68..becdac93e9. Post-review merge bc107197bd kept the reviewed code unchanged. Remaining latency work is carried by 261226-feat-code-index-scoped-staging-event-suppression.
