---
title: "근거 검색이 티켓 본문을 모두 메모리에 올려 데몬 메모리가 크게 늘어나는 문제"
related:
  261226-refactor-daemon-steady-ram-darwin-watcher-and-gogc: the wider work on the daemon's resident memory
  261226-refactor-rationale-corpus-cache-idle-expiry-and-singleflight: landed the RAM CorpusCache, per-key single-flight, and 1-at-a-time buildSlot already present in c091fb0982
  261227-bug-audit-compaction-window-memory-unbounded: the same kind of evidence gate for the audit reader
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a4b6715705401371
sage-review-completeness-reviewed: a4b6715705401371
promoted: 2026-12-27
completed: 2026-12-27
---

# Rationale search spikes daemon heap with per-query loads and cache churn

## Background

The automatic heap profiles of the live daemon (PID 48049, `c091fb0982`) recorded three memory
steps on 2026-12-26. Canary #94 (`canary-94/report.md:40-110`) compared each step against the
same 17:04:12Z baseline (so the two step diffs are not additive):

| Step | RSS | Positive flat growth in rationale and related paths (vs 17:04Z baseline) |
|---|---|---|
| 17:36:48Z | 2274.61 to 2613.58 MiB | `stringslite.Clone` 71.58 MB, `readTicketFiles` 50.60 MB, `buildRecords` 43.07 MB (94.61 MB cum), `regexp.ReplaceAllString` 41.53 MB, `sqlite.(*conn).columnText` 20.07 MB, `stripTrailerBlock` 8.01 MB, `wsrationalecache.decodePaths` 7.03 MB, `tokenize.func1` 7.00 MB, `cloneStrings` 6.54 MB (38.04 MB cum) |
| 17:45:13Z | 2745.91 to 2947.91 MiB | `readTicketFiles` 94.45 MB (94.95 MB cum), `stringslite.Clone` 62.56 MB, `buildRecords` 61.22 MB (130.80 MB cum), `regexp.ReplaceAllString` 57.54 MB (61.05 MB cum), `sqlite.(*conn).columnText` 28.59 MB, `wsrationalecache.decodePaths` 7.10 MB, `cloneStrings` 6.53 MB (33.03 MB cum), `stripTrailerBlock` 6.01 MB |

Canary #95 on the same live daemon (PID 48049, `c091fb0982`; files under
`/Users/kang-sw/.cache/ws@kang-sw-devenv/scratch/chemoupstairsicypreachy/canary-95/`:
`heap-diff-vs-220414.txt`, `20261226T225050.019Z-*.txt`, `heap-top15-inuse_space.txt`)
recorded at least a third step that names `readTicketFiles` and `buildRecords`:

| Step | RSS | Positive flat growth (`inuse_space`, vs 22:04:14.042Z baseline) |
|---|---|---|
| 22:50:45.018Z to 22:50:50.019Z | 2977.62 to 3186.09 MiB (+208.50; not released 15 s later, +0.06) | `stringslite.Clone` +74.08 MB, `wsrationale.readTicketFiles` +49.97 MB, `regexp.ReplaceAllString` +48.53 MB, `wsrationale.buildRecords` +43.07 MB (+97.11 MB cum), `json.literalStore` +24.91 MB, `wsauditstore.cacheSegment` +18.60 MB, `wsrationale.cloneStrings` +5.52 MB (+29.53 MB cum) |

Before that jump (manual pprof at 22:49:27Z), `readTicketFiles` already held 98.24 MB flat.
Audit-store follow-up on Canary #95: the two `ws/do` calls right next to the 22:50:45Z RSS
step contained no `rationale.query` (one was `agent.list` plus a 60 s `agent.interrupt`, the
other 11 `fs.read`), whereas three `rationale.query` calls ran 77–119 s earlier
(`22:48:49.015Z` 2,410 ms, `22:49:11.449Z` 1,710 ms, `22:49:27.107Z` 5,501 ms), followed by a
`HeapAlloc` peak of 1547.2 MiB at `22:49:55Z` and the RSS step later at `22:50:45Z–22:50:50Z`.
Because sidecars store only top-level tool names, inner tools for the earlier three steps are
unknown; the profile names `readTicketFiles` and `buildRecords`, while exact trigger causation
remains unproven.

How much of flat `stringslite.Clone` and `regexp.ReplaceAllString` comes from rationale vs other
daemon callers is not proven by the flat table alone (within these two packages, `strings.Clone`
is called only by `corpus_cache.go:488,513-518` and `regexp.ReplaceAllString` only by `collapse`
at `extract.go:13-14,162,190`). The profiles support the rationale code as a major contributor;
they do not prove the whole cause of either RSS step. The step at 17:00:22Z has no earlier
baseline and says nothing about this code.

RSS stayed near 2970 MiB until the last sample at 19:33Z although the live heap fell to
685.03 MiB at 19:04Z, so a short peak leaves a lasting mark on macOS.

### Source grounding (HEAD `fcbe5ecaed`, identical to profiled `c091fb0982`)

The initial draft assumed no shared build or RAM cache existed. Source inspection shows a RAM
`CorpusCache` (`internal/wsrationale/corpus_cache.go:19-23`: 4 entries, 256 MiB cap, 5 min idle
TTL), per-key single-flight (`corpus_flight.go:43-108`), and a 1-at-a-time `buildSlot`
(`corpus_flight.go:165-200`) **already exist** (from
`261226-refactor-rationale-corpus-cache-idle-expiry-and-singleflight`, commits `1d432db063`,
`7021b81c6b`, `9913744afb`) and were active in `c091fb0982`. The heap spike happens for four
specific reasons in the current design:

1. **Per-query pre-cache loads (cold AND warm, unshared across concurrent callers):** SQLite
   (`rationale-cache-v3.db`, `internal/wsrationalecache/store.go:66-72`) caches commits and the
   path dictionary only — never tickets or derived records. In `queryScanCached`
   (`internal/wsrationale/rationale.go:385-470`), EVERY default/path/text query independently
   loads all commits from SQLite (`store.load` -> `loadWindow`, `store.go:760-815`, plus
   `git rev-list` of ~31,958 HEAD commits and `decodePaths` at `store.go:807,882-905`) AND reads
   all 2,528 ticket files (`47,928,690 B` across `idea/`, `todo/`, `ready/`, `.done/`,
   `.dropped/`, `readTicketFiles` at `tickets.go:91-130`, allocating both `[]byte` and
   `string(raw)`) **before** `validateCorpus` (`corpus_cache.go:435-460`), single-flight, and
   `buildSlot`. Concurrent callers waiting on a flight or build slot each retain their own full
   commit slice and 47.9 MiB of ticket text in heap.
2. **Retained raw snapshots for byte-exact validation:** `buildCorpus`
   (`rationale.go:506-539`) retains `entry.tickets` (all 47.9 MiB of ticket text) and deep-copies
   commits via `snapshotRawCommits` (`corpus_cache.go:482-523`, calling `strings.Clone` and
   `cloneStrings`) so `validateCorpus` (`corpus_cache.go:435-460`) can compare every commit field
   and every ticket's bytes on later hits. During a retained build, raw commit text exists twice
   in memory alongside the newly built `records`.
3. **Near-zero live cache hit rate and capacity churn:** Live daemon metrics from PID 48049
   (`canary-94/metrics-1.json` and `-3.json`) show `hits: 1, misses: 39, stores: 39,
   evictions: 30 (capacity), idle_evictions: 8, entries: 1, bytes: 96,136,277, build_waits: 1,
   singleflight_shared: 0` (then `misses: 40, stores: 40, idle_evictions: 9`). `CorpusCache`
   keys on `(root [worktree], scanSince, sinceUnix, pathspecs, cap)` (`corpus_cache.go:185-194`),
   so queries with different `paths:` globs or worktrees miss and evict the previous entry under
   the 256 MiB cap (also, a `since` query without text tokens includes current `H:M:S` in
   `sinceUnix` via `SinceFilterUnix`, rotating the key every second).
4. **Build and scoring allocations:** On each miss, `buildRecords`
   (`rationale_assemble.go:30-100`) runs `stripTrailerBlock` (`trailers.go:23-49`, whose
   stripped commit body is kept alive by stem substrings from `glob.go:20-35`) and `collapse`
   (`extract.go:13-14,162,190`, `regexp.ReplaceAllString`); ticket record extraction
   (`tickets.go:143,145,164,194,255,283` — `ticketTitle`, `ticketBodyPaths`, `collectSections`)
   also slices `Section`, `Subject`, and `Paths` directly from the full raw ticket body string,
   pinning the 47.9 MiB raw ticket text in heap even if `entry.tickets` is dropped; and
   `bm25.score` (`bm25.go:93-117`) re-tokenizes candidate records on every text query.

Code: `agents-plugin-tool/internal/wsrationale/`, `agents-plugin-tool/internal/wsrationalecache/`,
`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go:144-261`.

## Decisions

- (8701) First measure, then change: the ticket sets a memory budget for one search from a
  benchmark on this repository's tickets and history. Settled by the lead as a technical item
  under the standing low-risk autonomy.
  Rejected: lower GOGC for the whole daemon, because that is a separate open question (9482).
- (8686) Keep Owner-reconfirmed exact-content cache freshness (`(6875)=a`, the rest of
  `(6882)`, the live-read freshness rule in `da90820a2b`, and `(9451)` invariant 1): no stat,
  mtime, or HEAD-only freshness; every query still reads all current tickets and its own commits
  before a hit. Allowed: computing a cryptographic digest (SHA-256) over a length-delimited
  encoding of the complete content while reading as the content identity — satisfying the "exact
  ticket listing/content identity" of `(6875)=a`/`(6882)` and the "ticket bytes" check of
  `(9451)` invariant 1 — so `CorpusCache` need not retain raw ticket text (`entry.tickets`) or a
  second deep-copied slice of commits (`snapshotRawCommits`). This decision explicitly
  **supersedes**: (i) the `"digest-only commit validation"` rejection in `da90820a2b` together
  with the owned raw-snapshot retention in `1d432db063`, and (ii) the phrase `"with bounded
  retained validation content counted toward byte caps"` in `(6882)` as far as raw validation
  content is concerned. Reason: the retained copies are now a measured memory cost (~48 MiB of
  ticket text per entry plus the commit copies), which was not known when those choices were
  made. Settled by the lead as a technical item (option A, amended with explicit supersession).
  Rejected: hold the ticket for an Owner decision to relax freshness (because retained copies
  and allocations can shrink without weakening freshness); option B (keep the raw snapshots,
  because it keeps the larger part of the retained bytes that this ticket exists to remove).
- (8687) Keep `scanPathspecs` in the candidate key (`(6875)=a`) and keep Git, ticket reads, and
  validation outside `buildSlot` (`7021b81c6b`, `9913744afb`). Settled by the lead as a
  technical item (option A), preserving existing decisions unchanged.
  Rejected: sharing one base corpus across different path filters or moving I/O inside
  `buildSlot`.
- Compatibility tier: **T0** against `v0.56.2` (internal in-memory cache content-digest
  validation and allocation reductions only; `ws/rationale.query` output and SQLite
  `rationale-cache-v3.db` on-disk schema stay unchanged).

## Constraints

- The results of `ws/rationale.query` stay the same: same hits, same order, same text.
- Out of scope: any relaxed freshness check (stat, mtime, or HEAD-only) and sharing one corpus
  across several path filters (`scanPathspecs`). The lead will bring those options to the Owner
  with the measured numbers if the pass budget below cannot be met inside `(8686)` and `(8687)`.
- The durable SQLite cache (`rationale-cache-v3.db`, `wsrationalecache/store.go:66-72`) keeps
  its on-disk shape. If a change needs a new shape, stop and ask the lead about the
  compatibility tier.
- Preserve existing `CorpusCache` bounds (`maxEntries`, `maxBytes`, idle TTL) and `buildSlot`
  serialization (`ai-docs/manuals/performance.md`).
- Real-repo heap/timing benchmarks belong under `//go:build timing` (`ai-docs/manuals/testing.md`,
  extending `measure_timing_test.go`), so default `go test` remains fast and deterministic.
- Expected compatibility tier: T0.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261223-refactor-mcp-fs-regexp-and-rationale-bm25-churn (2026-12-23, Decisions): "(6875)=a (Owner reconfirmed 2026-12-23): Cache built records and BM25 in a bounded process-local LRU with candidate index (root, scanSince, effective sinceUnix, scanPathspecs, scanCap); require acquired rawCommit identity, truncation/completeness, and exact ticket listing/content identity before a hit; rejected metadata-only ticket freshness and per-query git rev-parse HEAD." — bearing: constrains
- 261223-refactor-mcp-fs-regexp-and-rationale-bm25-churn (2026-12-23, Decisions): "(6882): Use metadata as candidate indexing and current content/source equality as cache-hit validation; rejected stat-only/TTL/directory-mtime-only freshness or treating HEAD as complete corpus authority (note: its raw retained-validation-content wording is superseded by (8686), while live-read freshness remains)." — bearing: constrains
- da90820a2b (2026-12-23, commit): "cached queries still acquire commits and live-read every ticket file exactly like the uncached path; a hit only skips ticket parsing, record building, and BM25 construction (note: its 'digest-only commit validation' rejection is explicitly superseded by (8686))." — bearing: constrains
- 261226-refactor-rationale-corpus-cache-idle-expiry-and-singleflight (2026-12-26, Decisions): "(9451) invariant 1: Every waiting caller MUST revalidate the shared entry against its OWN commits and ticket bytes (validateCorpus), falling back to an independent build if inputs differ." — bearing: constrains
- 7021b81c6b (2026-12-26, commit): "feat(wsrationale): build cold corpora one at a time per cache; per-key flight is acquired first, so waiters and warm hits take no slot, while leader, mismatch and bypass builds all do." — bearing: constrains
- 9913744afb (2026-12-26, commit): "Lead ruling (8504): slot waits stay inside the existing 20 s whole-query budget and any earlier caller deadline. The bound, the single slot, parallelism and counters are unchanged." — bearing: constrains
- 1d432db063 (2026-12-23, commit): "refactor(wsrationale): retain corpus once over owned snapshot, exact raw-date since filter; bounded-cache rules (note: owned raw-snapshot retention for validation is explicitly superseded by (8686); bounded-cache and single-build rules remain)." — bearing: constrains
- a0d22c0f16 (2026-12-15, commit): "Skipped stemCommitPaths donation when len(c.paths) > highFanoutPaths (50) in buildRecords while keeping c.paths on the commit's own records, avoiding Phase 2 SQLite cache schema changes." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsrationale/rationale.go, corpus_cache.go, corpus_flight.go, tickets.go, rationale_assemble.go, extract.go, trailers.go, source.go, internal/wsrationalecache/store.go, plus tests/timing benchmarks |
| scope.surface | cross-module | touches internal/wsrationale and potentially internal/wsrationalecache (called by internal/mcp) without changing MCP or SQLite schema contracts |
| scope.new_public_symbol | no | internal SHA-256 content-digest validation and allocation reductions only |
| scope.new_type_contract | no | T0; query results and rationale-cache-v3.db schema unchanged |
| scope.test_surface | existing | internal/wsrationale/corpus_cache_test.go, corpus_flight_test.go, corpus_slot_test.go, corpus_idle_test.go, measure_timing_test.go, churn_bench_test.go; internal/wsrationalecache/parity_test.go, measure_timing_test.go |
| complexity.reuse_points | confirmed | CorpusCache, corpus_flight.go single-flight and buildSlot, measure_timing_test.go, TestQueryParityCachedVsUncached |
| complexity.side_effect_risk | moderate | changes touch cache validation digesting, accounted byte sizing, and record/string lifetimes in the live daemon while keeping (6875)=a, (6882), (9451), and buildSlot boundaries intact |
| risk.correctness | moderate | switching raw retained snapshots to SHA-256 content digests and trimming string/record allocations must preserve exact invalidation on ticket edits (including same-size/same-mtime), commit order/paths/truncation, and identical query results |
| risk.fit | low | extends landed 261226-refactor-rationale-corpus-cache-idle-expiry-and-singleflight under (8686)-(8687) without altering SQLite schema, candidate key, or MCP API |
| risk.test | low | existing parity, concurrency, flight, slot, and timing-measure tests cover correctness, peak heap, and entry bytes directly |
| risk.security_or_contract | low | T0; read-only rationale query output, exact freshness guarantees, and durable cache shape stay identical |

## Phases

### Phase 1: Measure and bound rationale search heap

- Measure allocated bytes, peak live heap above idle, retained bytes per cache entry after a
  build, and wall latency on this repository's real tickets (~2,528 files, 47.9 MiB) and
  git/SQLite history (~31,958 commits) via `//go:build timing` measurements (`measure_timing_test.go`)
  for:
  1. one cold search,
  2. one warm same-key search,
  3. sequential distinct-`paths:` searches (reproducing the live 1/39 miss/eviction churn), and
  4. four concurrent searches (both same-key and with different path filters),
  breaking out pre-cache acquisition (`SQLite load`/`decodePaths` + `readTicketFiles`) from
  `buildCorpus` (`snapshotRawCommits` + `buildRecords` + `newBM25`). Record the before/after
  baseline numbers in the Result.
- Reduce peak and retained heap strictly inside `(8686)` and `(8687)` where measurement
  justifies it:
  - replace retained raw ticket text (`entry.tickets`) and deep-copied commit snapshots
    (`snapshotRawCommits` / `strings.Clone` / `cloneStrings`) in `CorpusCache` with a
    cryptographic digest (SHA-256) computed while reading, under three required invariants:
    1. **Complete length-delimited coverage:** the digest covers a length-delimited encoding of
       everything `validateCorpus` compares today — ticket listing in order, status and path,
       content, and read errors or missing files as it treats them now; for commits, every field
       it compares now, order, paths, truncation, and completeness. Record the full list of
       compared fields in the Result.
    2. **Same-bytes build provenance:** the digest stored with an entry is computed over the
       same bytes its records were built from. If a build reads a ticket a second time, those
       bytes are digested again and must match, else the result is not stored.
    3. **Uncovered errors never cache or match:** anything the digest cannot cover (read error,
       cancellation, truncated read) preserves today's behavior — on a read error or
       cancellation, the query returns the error as today (never falling back to a partial
       ticket set); nothing is stored and it never counts as equal.
  - detach retained record strings from raw backing buffers so dropping `entry.tickets` and raw
    commit snapshots actually frees heap rather than keeping backing buffers pinned: require
    retained records to own their strings (clone or intern small fields, specifically ticket
    record `Section`/`Subject`/`Paths` sliced from raw ticket bodies by `collectSections`,
    `ticketTitle`, and `ticketBodyPaths` in `tickets.go`, plus commit stem substrings from
    `stripTrailerBlock` / `glob.go`);
  - update `preflight` (`corpus_cache.go:319-328`) together with `corpusEntrySize`
    (`corpus_cache.go:604-611`) so admission estimates stop charging raw snapshots after the
    digest switch and match actual retained entry size without false bypasses;
  - trim hot read, build, and scoring allocations where measurements show them dominant
    (e.g., avoiding duplicate `[]byte`/`string(raw)` copies in `readTicketFiles`, and trimming
    `buildRecords`, `extract.go` `collapse`, `wsrationalecache.decodePaths`, and `bm25.score`
    allocations);
  - `SinceFilterUnix` H:M:S key drift may be fixed as a candidate optimization only if exact
    results are proven identical; otherwise record it as a note in the Result.
  - Pre-cache read sharing, if attempted, is permitted for same-key callers only and only if
    each caller still validates against its own inputs as `(9451)` invariant 1 requires.
- **Pass condition** (same host and same repository state, before vs after):
  - (a) peak live heap above idle in **four concurrent searches with different path filters**
    falls by **at least 40%**, AND
  - (b) **live heap measured after GC** retained by **one cache entry after a build** falls by
    **at least 40%**, with `corpusEntrySize` accounted size cross-checked against the measured
    live-heap delta (so under-counting cannot hide pinned backing strings or admit oversized
    entries past the 256 MiB cap; record both measured live-heap delta and `corpusEntrySize` in
    the Result),
  - with **no measured scenario slower than 1.2x its baseline**.
  - If measurement shows this target cannot be reached inside `(8686)` and `(8687)`, land the
    reductions proven safe, record the before/after numbers and the remaining dominant cause in
    the Result, and mail the lead; do **not** loosen `(8686)`/`(8687)` and do **not** lower the
    target itself.
- Verification (run from `agents-plugin-tool/`):
  - Before/after `//go:build timing` measurements on this repository confirming the pass
    condition (reporting both post-GC live-heap delta and `corpusEntrySize` for `(b)`, or
    documenting the fallback report to the lead per the rule above).
  - Targeted `go test -race` tests in `./internal/wsrationale` and `./internal/wsrationalecache`
    covering:
    - SHA-256 content-identity validation with **one test per compared field class** (including
      a **same-size, same-mtime ticket edit** proving exact invalidation with no stale hit,
      ticket order/status/path/missing-file changes, commit field/order/paths/truncation/
      completeness changes, re-read mismatch refusing to store, and read-error/cancellation/
      truncated-read handling returning the error as today without storing or matching),
    - `preflight` admission estimates and `corpusEntrySize` accounting (including verifying that
      retained records own their strings and do not pin raw ticket/commit body buffers), and
    - `(9451)` single-flight / `buildSlot` invariants (verifying that any same-key sharing still
      validates every caller against its own inputs per `(9451)` invariant 1, and that
      Git/ticket reads stay outside `buildSlot` per `(8687)`).
  - Parity tests (`TestQueryParityCachedVsUncached` plus a fixed query set covering text,
    `paths:`, `since:`, `stems:`, and ticket edits) proving identical hits, order, and text.

### Result (a0a5da4fc9) - 2026-12-27

Landed on `impl/develop/gonad-hedge-tried` across 6 code commits (`d4cb6bd25f..a0a5da4fc9`):

- `14b3451d30`: added real-repo `//go:build timing` measurement harnesses (`TestMeasureCorpusBuildBreakout` in `internal/wsrationale/measure_timing_test.go` and `TestMeasureRationaleHeapScenarios` in `internal/wsrationalecache/measure_timing_test.go`).
- `7f26fe5203`: added length-delimited SHA-256 content digest spine (`internal/wsrationale/corpus_digest.go`) and optional unexported `oidCommitSource` interface (`internal/wsrationale/source.go`).
- `1b61188ba5`: refactored `internal/wsrationale` to validate `CorpusCache` entries by SHA-256 digests instead of retained raw ticket/commit snapshots, detach and intern all retained record strings, filter ticket records by literal pathspec prefixes when `len(pathspecs) > 0`, use `oidCommitSource` on path-filtered queries, and eliminate hot-path regex/split/tokenization allocations (`collapse`, single-pass ticket section/path parsing, streaming `newBM25`/`bm25.score`, `stripTrailerBlock`).
- `88216b5870`: implemented `CommitsByOIDs` on `internal/wsrationalecache` (`manager.go`, `sync.go`, `store.go`, `oids_test.go`) with exact-capacity `decodePaths` so path-filtered queries load only git-matched OIDs from SQLite without scanning all ~32k commits.
- `54b0c57dd4`: calibrated `corpusEntrySize` (`allocSize` matching Go runtime size classes) and `preflight` against post-GC live heap, and added `internal/wsrationale/corpus_digest_test.go` plus expanded `internal/wsrationalecache/parity_test.go`.
- `a0a5da4fc9`: Round 1 performance review repair — moved all ticket disk I/O outside `buildSlot` per `(8687)` (cold misses with no flight perform a single `readParsedTickets` walk outside the slot; stale/waiter rebuilds re-read outside the slot before `withBuildSlot`; `buildCorpusParsed` performs zero disk I/O), unified `tokenize` onto `forEachToken`, removed unused helpers/fields, and added `IOOutsideBuildSlot`, `SecondReadError`, tokenizer/collapse parity, and trailer-only stem path donation tests.

#### SHA-256 Content-Digest Coverage & Invariants `(8686)`

Every field previously compared by `validateCorpus` is covered by length-delimited SHA-256 digests:

- **Commit digest (`wsrationale.commits.v1`, `digestCommits`):** domain separator string, `truncatedAt` (`int64`, encoding truncation/completeness), commit count (`uint64`), and in exact commit order for every `rawCommit`: `hash`, `date`, `committerUnix` (`int64`), `parentCount` (`int64`), `subject`, `body`, `len(paths)` (`uint64`), and each path string in order.
- **Ticket digest (`wsrationale.tickets.v1`, `walkTicketFiles` / `digestTicketFiles` / `ticketBatcher`):** domain separator string, then in canonical `ticketStatusDirs` (`idea/`, `todo/`, `ready/`, `.done/`, `.dropped/`) and `os.ReadDir` lexical order for each `.md` file: file entry tag (`1`), `statusDir`, `status`, filename `name`, `stem`, and raw file bytes; terminated by end-of-stream sentinel tag (`0`), total file count (`uint64`), and total raw byte length (`int64`).
- **Same-bytes build provenance (invariant 2):** `parsedTicketBatch.digest` is computed over the exact bytes parsed into `parsedTicketBatch.tickets`. When a stale-entry or waiter rebuild reads tickets a second time outside `buildSlot`, `buildCorpusParsed` sets `entry.unstoreable = (tickets.digest != in.ticketDigest)`, refusing to store or share a mismatched build.
- **Uncovered errors (invariant 3):** context cancellation, non-`ErrNotExist` `ReadDir` errors, and file open/read errors abort immediately and return the error without storing, sharing, or matching.

#### Before vs After `//go:build timing` Measurements (Home Mac, real repo)

Repository state: 2,533 live ticket files (45.86 MiB raw), 32,037 baseline / 32,043 after SQLite commits, 20,000 git-capped commits. Commands run uncontended locally with `env -u WS_MCP_NAMESPACE -u GOTMPDIR WS_RATIONALE_MEASURE_ROOT=<worktree>`.

**End-to-end scenarios (`TestMeasureRationaleHeapScenarios`):**

| Scenario | Baseline Peak Live | After (`a0a5da4`) Peak Live | Peak Live Delta | Baseline Retained After GC | After (`a0a5da4`) Retained After GC | Retained Delta | Baseline Wall | After (`a0a5da4`) Wall | Wall Ratio |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| `breakout_sqlite_load` | 55.80 MiB | 51.37 MiB | -7.9% | 53.39 MiB | 51.37 MiB | -3.8% | 282.69 ms | 235.92 ms | 0.83x |
| `cold_default_1entry` | 285.76 MiB | 142.06 MiB | -50.3% | 214.46 MiB | 95.90 MiB | **-55.3%** | 3.314 s | 0.847 s | 0.26x |
| `cold_text_1entry` | 279.71 MiB | 148.08 MiB | -47.1% | 220.01 MiB | 100.98 MiB | **-54.1%** | 5.387 s | 1.237 s | 0.23x |
| `warm_same_key` | 97.11 MiB | 47.68 MiB | -50.9% | +0.01 MiB | +0.00 MiB | — | 1.241 s | 0.548 s | 0.44x |
| `seq_distinct_paths_6` | 263.10 MiB | 112.50 MiB | -57.2% | 200.55 MiB | 76.94 MiB | -61.6% | 20.116 s | 5.106 s | 0.25x |
| `concurrent_4_same_key` | 585.95 MiB | 382.28 MiB | -34.8% | 219.96 MiB | 100.85 MiB | -54.2% | 11.465 s | 1.976 s | 0.17x |
| `concurrent_4_distinct_paths` | 408.78 MiB | 120.13 MiB | **-70.6%** | 141.30 MiB (1 entry) | 102.03 MiB (4 entries) | -27.8% | 7.472 s | 1.897 s | 0.25x |

**`corpusEntrySize` vs post-GC live-heap cross-check:**

| Measurement | Baseline Live | Baseline `corpusEntrySize` (Ratio) | After (`a0a5da4`) Live | After `corpusEntrySize` (Ratio) |
|---|---:|---:|---:|---:|
| `buildCorpus(retain=true,bm25=true)` | 179.81 MiB (188,543,952 B) | 205.20 MiB (215,165,164 B, 1.14) | 79.50 MiB (83,360,264 B) | 82.23 MiB (86,225,966 B, 1.03) |
| `cold_default_1entry` | 214.46 MiB (224,876,264 B) | 248.60 MiB (260,681,117 B, 1.16) | 95.90 MiB (100,560,752 B) | 98.32 MiB (103,095,350 B, 1.03) |
| `cold_text_1entry` | 220.01 MiB (230,694,936 B) | 254.82 MiB (267,195,674 B, 1.16) | 100.98 MiB (105,885,336 B) | 104.53 MiB (109,611,258 B, 1.04) |

**Build breakout (`TestMeasureCorpusBuildBreakout`):**

| Step | Baseline Alloc / Retained / Wall | After (`a0a5da4`) Alloc / Retained / Wall |
|---|---|---|
| `readTicketFiles` (uncached ref) | 100.69 MiB / 49.48 MiB / 98.50 ms warm (391.03 ms cold) | 51.20 MiB / 49.47 MiB / 70.73 ms |
| `parseLiveTicketsCtx` (uncached ref) | 77.95 MiB / — / 548.67 ms | 2.58 MiB / — / 34.80 ms |
| `digestTicketFiles` (new cached path) | n/a | 1.57 MiB / 0.00 MiB / 56.70 ms |
| `digestCommits` (new cached path) | n/a (replaced `snapshotRawCommits`: 52.64 MiB / 52.64 MiB / 17.32 ms) | 0.00 MiB / 0.00 MiB / 23.45 ms |
| `buildRecords` (~121.2k records) | 514.04 MiB / 72.35 MiB / 1.630 s | 109.29 MiB / 74.72 MiB / 259.97 ms |
| `newBM25` (~100.7k terms) | 831.47 MiB / 5.28 MiB / 971.79 ms | 19.28 MiB / 4.79 MiB / 243.51 ms |
| `buildCorpus(retain=true,bm25=true)` | 1480.18 MiB / 179.81 MiB / 3.123 s | 141.54 MiB / 79.50 MiB / 596.92 ms |

**Pass condition `(8701)`:** all three criteria pass with wide margin — (a) `concurrent_4_distinct_paths` peak live heap `-70.6%` (target `>=40%`), (b) single-entry post-GC retained heap `-55.3%` default / `-54.1%` text with `corpusEntrySize`/live ratio `1.03–1.04` (target `>=40%`, no under-counting), (c) wall time `0.17x–0.83x` across all scenarios (target `<=1.2x`).

#### Verification & Review

- `gofmt -l internal/wsrationale internal/wsrationalecache`: clean (empty)
- `go vet ./internal/wsrationale/... ./internal/wsrationalecache/... ./internal/mcp/...`: exit 0
- `go vet -tags timing ./internal/wsrationale/... ./internal/wsrationalecache/...`: exit 0
- `GOOS=windows go build ./internal/wsrationale ./internal/wsrationalecache`: exit 0
- `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`: PASS (6.91s)
- `go test -count=1 -run '^Test.*Rationale' ./internal/mcp`: PASS (10.61s)
- `go test -race -count=1 ./internal/wsrationale`: PASS (29.43s, Home Mac)
- `go test -race -count=1 ./internal/wsrationalecache`: PASS (39.67s, `wsl-build`)
- Pre-review (`full`, `d4cb6bd25f..a0a5da4fc9`): Round 1 (`d4cb6bd25f..54b0c57dd4`) `correctness:large` clean (2 minor), `fit:medium` clean (5 minor, clamped from `:large` under Codex outage `(8702)`), `test:medium` clean (3 minor, clamped under `(8702)`), `performance:large` 1 Important (ticket re-read inside `buildSlot`, fixed in `a0a5da4fc9`). Round 2 (`54b0c57dd4..a0a5da4fc9`): fresh `performance:large` clean (1 minor, receipt recorded at `a0a5da4fc9`) and fresh `correctness:large` clean (1 minor, receipt recorded at `a0a5da4fc9`). Zero escalation signals.

#### Decisions & Known Limits

- **Unlistable ticket status directory (`walkTicketFiles`):** `walkTicketFiles` skips only `os.ErrNotExist` and now returns non-`ErrNotExist` `os.ReadDir` errors (such as `EACCES`/`ENOTDIR`) instead of silently ignoring them as base `readTicketFiles` did. This enforces invariant 3 (never return or cache a partial ticket set on read error) and is pinned by `TestCorpusCacheUncoveredErrors/readdir_error`.
- **`SinceFilterUnix` H:M:S key drift:** left unchanged (not needed to meet `(8701)` targets and avoids changing exact `since:` cutoff semantics).
- **Same-key cold concurrency peak (`382.28 MiB`):** moving all ticket I/O outside `buildSlot` means 4 simultaneous cold arrivals that all observe `entry == nil && !hasFlight` before any reaches `acquire` each parse tickets once concurrently before 3 join the leader's flight. Peak live heap is still 34.8% below baseline (585.95 MiB) and 5.8x faster (1.98s vs 11.47s).
- **Remaining optional Minor items from review:** `rationale.go:466` still performs a second ticket walk on a retained stale entry whose `commitDigest` already differs; stale comments remain in `rationale_test.go` and `deadline_test.go`; and `wsrationalecache/sync.go` has a small duplicated refusal-handling block.

