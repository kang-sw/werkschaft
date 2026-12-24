---
title: "MCP 파일 무시·정규식 LRU 캐시 · audit_query 중복 컴파일 제거 및 rationale BM25 캐싱"
related:
  261223-refactor-wswhiteboard-view-diff-and-revision-churn: parallel daemon heap/churn T0 track 1 of 4
  261223-refactor-daemon-mailbox-spawn-and-index-idle-churn: parallel daemon heap/churn T0 track 2 of 4
  261223-refactor-wsdashboard-devassets-heap-floor: parallel daemon heap/churn T0 track 3 of 4
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ed5a394f484a1ff8
sage-review-completeness-reviewed: ed5a394f484a1ff8
completed: 2026-12-23
---

# MCP FS Ignore Hoisting, Compiled Regexp LRU Cache, audit_query Compile Dedup, and wsrationale BM25 Caching

## Background

Profiling figures below are reported incident context; the original Office capture is not attached and was not independently remeasured during ticket population. Implementation must record matched before/after evidence rather than treating these numbers or heap targets as verified acceptance results.

A 5-minute live read-only `pprof` capture plus 2-hour audit census on the Office Windows daemon (`PID 22672`, commit `09b32942eb2f`; 2h tool volume: `fs.grep = 8,674`, `fs.glob = 1,062`, `rationale.query = 491`) pinpointed **`~1.41 GB / 5m`** of tool-path allocation churn plus **`16.40 GB` cumulative BM25 index rebuilds**:

1. **`fsIgnored` per-rule `filepath.Rel` + `filepath.ToSlash` amplification (`+605.08 MB / 5m`, `33,732 MB` cum; `99.94%` `filepath.ToSlash` / Windows `replaceStringByte`):**
   - `fsIgnored` (`agents-plugin-tool/internal/mcp/fs_gitignore.go:262-281`) recomputes `filepath.Rel(scope, path)` and `filepath.ToSlash` inside the per-rule loop for every candidate path, even for dir-only rules on non-directories (checked after `Rel`) and basename-only rules (which immediately discard the relative path for `filepath.Base`).
   - `fsIgnoreParse` (`fs_gitignore.go:221-259`, `+15.02 MB / 5m`) re-parses and recompiles every `.gitignore` rule on every separate `fsWalk` / `fsGrep` / `fsGlob` call. (Note: `initialIgnore` at `:389-400` and `fsWalk` at `server_fs.go:1111` are verified disjoint at HEAD — no root double-read within a single walk.)
2. **Uncached dynamic `regexp.Compile` (`regexp/syntax.(*compiler).inst` `+800 MB / 5m`):**
   - Exhaustive non-test audit confirmed zero package-level `regexp.MatchString` sites, the incident audit attributed Chroma to `regexp2` (dependency internals not rechecked in this population), and zero calls to `(*regexp.Regexp).Longest()` exist across `internal/mcp`, `internal/wsdashboard`, `internal/execjob`, and `internal/textreader` (so shared `*regexp.Regexp` instances are concurrency-safe).
   - Dynamic per-call compile sites without cross-call caching: `fs.grep` user patterns (`internal/mcp/server_fs.go:880,1543`, incl. `(?i)` fold-case and `QuoteMeta` transforms at `:1537-1542`), `fs.grep` / `fs.glob` glob patterns (`server_fs.go:747,850,1362; basename branch at :749 calls fsBasenamePattern` → `fs_gitignore.go:149`), `internal/textreader/textreader.go:212`, `internal/execjob/hosted_ring_search.go:416`, `internal/mcp/server_exec_hosted.go:131`, and 12 static `MustCompile` calls per invocation in `internal/mcp/server_inventory.go:758,762`.
   - `internal/wsdashboard/audit_query.go:583,587,599` compiles the same search pattern twice on the regex/case-insensitive path (the case-sensitive literal fast path returns without compilation at `audit_query.go#L569-L575`) (`regexp.Compile` at `:583` plus `syntax.Parse` + `syntax.Compile` at `:587,:599`).
3. **Uncached `wsrationale` ticket scan + record assembly + BM25 index (`16,404 MB` cum across `491` calls ≈ `33 MB / call`):**
   - `wsrationalecache` (`internal/mcp/rationale_cache.go:36-46`, `server_dispatch_git_worktree.go:198-199`) caches only git commits by OID; the default/path/text `queryScan` path re-runs `scanTickets` (`internal/wsrationale/tickets.go#L71-L109`) and `buildRecords` (`rationale.go#L493-L548`) from scratch; `assemblePage` builds `newBM25` only for a nonempty tokenized text query (`rationale.go#L583-L599`, `bm25.go#L45-L88`, IDF over the full corpus). Pickaxe uses a separate path (`rationale.go#L416-L425`).

## Decisions

- **(6846)=a (Track 4 of 4 parallel daemon heap/churn T0 tickets):** Optimize `mcp/fs` ignore matching and regexp compilation, deduplicate `audit_query` regex compilation, and add bounded corpus/BM25 caching in `wsrationale` as an isolated T0 internal ticket.
- **(6856) (announced):** Compatibility tier T0 transparent & placement as 4 standalone `refactor` tickets in `todo/` (promoting to `ready/` after settlement). Citation: Owner `(6846)=a` (4 independent parallel T0 internal tickets) and `ai-docs/manuals/release-compatibility.md` (pure in-process Go caching and loop hoisting with zero wire, MCP schema, `/mcp` hello, or on-disk format changes).
- **(6872):** Hoist `filepath.Rel` + `filepath.ToSlash` per scope in `fsIgnored` and cache parsed `.gitignore` rules without bypassing `readIgnoreInput` caps or protection. Scope-grouped single `Rel` + `ToSlash` (checking dir-only rules before `Rel` and skipping `Rel`/`ToSlash` for basename-only rules, preserving last-match-wins `ignored = !negate` and outside-scope `continue`) + bounded parse cache keyed by `(absPath, scope, fileIdentity, mtime, size)` returning immutable/copied slices while still enforcing `checkTime`, `DeniesName`, files/bytes caps+halt, and `fsCheckOpened` per action. Rejected: caching raw `readIgnoreInput` results (which would bypass protection/budgets at `fs_gitignore.go:306-351`).
- **(6873):** Add a bounded compiled `*regexp.Regexp` LRU cache across dynamic compile sites (post-transform pattern key, errors uncached) and hoist `server_inventory.go:758-762` static patterns. Bounded thread-safe LRU keyed by post-transform pattern string (`QuoteMeta` / `(?i)` at `server_fs.go:1537-1542`) covering `server_fs.go:880,1543`, `fs_gitignore.go:149`, `internal/textreader/textreader.go:212`, `execjob/hosted_ring_search.go:416`, and `mcp/server_exec_hosted.go:131` (leaving compile errors uncached so exact errors stay preserved, never routing `MustCompile` panic sites through an error cache, and hoisting `server_inventory.go:758,762` static patterns to package vars). Rejected: per-call recompilation - zero `Longest()` mutation calls exist across all covered packages, so shared `*regexp.Regexp` is race-free.
- **(6874):** Deduplicate `wsdashboard/audit_query.go` double regex compile by reusing the single `syntax.Parse` + `syntax.Compile` program. Reuse the compiled `syntax.Prog` (`audit_query.go:587,599`) on every audit search request, keeping `seamMatcher`'s existing per-request memo at `:732,749-760` intact. Rejected: additionally calling `regexp.Compile` (`:583`) on every audit search request - reusing the single compiled program halves per-request compile allocations with identical match semantics.

- **(6880) (technical, auto-confirmed from fact-populator decision gap):** Give regex, ignore, and corpus caches explicit process-local owners and testable APIs. A neutral internal/regexcache package over an MCP-owned utility or duplicate per-consumer caches - textreader and execjob must not depend upward on MCP. Provide Compile(pattern) with one bounded process-wide instance and a constructor for isolated tests; overlength patterns compile without admission and errors remain uncached. Keep ignore caching private to MCP and corpus/BM25 caching in SQLite-free wsrationale, with NewCorpusCache(limits), Clear(), and optional Options.CorpusCache (nil = uncached). Daemon owns/injects one corpus cache; standalone Server lazily owns/clears its cache on Close, following mcp/rationale_cache.go:9-31,51-66. All additions are internal Go contracts, with no wire or store change. Rejected: Reverse package dependencies, independently duplicated regex residency, persistent derived BM25 stores, or new background watchers.
- **(6881) (technical, auto-confirmed from fact-populator decision gap):** Extend the existing single syntax.Prog scanner with exact first-match span semantics. A private first-match operation sharing the approved syntax.Parse/syntax.Compile program over deleting regexp.Compile without replacing its FindStringIndex consumer - audit_query.go:583-610 uses both outputs. Extend spanScan (audit_span_scan.go:42-68,130-197) to test rune-boundary starts including len(text), accept empty matches, retain original assertion context, preserve ordered-alternative and greedy/lazy priority, and reset scratch on every return. Keep eachLineMatch's nonempty semantics and seamMatcher memo/routing unchanged. Exact span and malformed-pattern error parity against regexp.Compile(...).FindStringIndex is a required test oracle, not an assumed property. Rejected: Reusing eachLineMatch unchanged, longest-match selection, or retaining a second regexp compilation.
- **(6882) (technical, auto-confirmed from fact-populator decision gap):** Use metadata as candidate indexing and current content/source equality as cache-hit validation. Strict current-byte and actual-source validation over trusting metadata or HEAD alone - retain readIgnoreInput on every action before cached rules, compare successful protected bytes exactly (a digest may accelerate lookup), and never replay rules on denied/failed/truncated reads. For corpus caching preserve fresh status-directory listings (including legacy wip/archives), per-file reads/errors/cancellation, and existing commit acquisition; validate exact ticket contents plus acquired rawCommit inputs and truncation/completeness before reusing records/statistics, or bypass uncertain entries. The confirmed (6872)/(6875) tuples remain candidate keys, with bounded retained validation content counted toward byte caps. SameFileMetadata explicitly cannot prove unchanged content (wsstate/file_identity.go:5-12; file_identity_windows.go:8-16); same HEAD does not prove unchanged shallow/source completeness (wsrationale/source.go:16-19,50-64; rationale.go:368-415). This caches parsing/record/BM25 construction without weakening current reads. Rejected: Stat-only/TTL/directory-mtime-only freshness, bypassing protection budgets, or treating HEAD as complete corpus authority.

- **(6875)=a (Owner reconfirmed 2026-12-23; office-pc-canary p1049, lead digest):** Cache built records and BM25 in a bounded process-local LRU with candidate index (root, scanSince, effective sinceUnix, scanPathspecs, scanCap); require acquired rawCommit identity, truncation/completeness, and exact ticket listing/content identity before a hit. Resolve the effective sinceUnix boundary once consistently for acquisition and caching, without any extra git rev-parse HEAD subprocess. Keep post-corpus assemblePage filters out of corpus identity and pickaxe separate; upstream filter effects still flow through scanSince/scanPathspecs. This supersedes the earlier (6875) headOID tuple because queryScan/CommitSet does not provide authoritative HEAD and sourceCommits has a wall-clock boundary (rationale.go:366-415; source.go:50-69,177-185); (6882) validation remains mandatory. Rejected: extending every internal CommitSource implementation for new HEAD data (Option B), per-query git rev-parse HEAD (Option C), metadata-only ticket freshness, and rebuilding records/BM25 for an identical acquired corpus.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Security & budget parity (`fs_gitignore.go:306-351`):** `.gitignore` caching MUST NOT bypass `DeniesName` protection, `checkTime` deadlines, per-action file/byte caps, or `fsCheckOpened` budgets, and MUST detect same-size/same-mtime file replacements via file identity (cf. `SameFileMetadata`).
- **Regexp safety:** Never mutate cached `*regexp.Regexp` instances (forbid `Longest()`), never cache compile errors, and bound LRU entry + pattern-length caps so adversarial or sentinel patterns cannot grow memory unboundedly.
- **BM25 corpus freshness (`rationale.go:355-415,583-608`):** Candidate key MUST include root, scanSince, effective sinceUnix, scanPathspecs, and mutable scanCap (mutated by tests at rationale_test.go:813+); hit validation MUST include acquired rawCommit identity, truncation/completeness, and exact live ticket listing/content identity, and MUST exclude post-BM25 `assemblePage` filters so IDF scores stay identical to uncached execution.
- **Bounded RAM residency (`ai-docs/manuals/performance.md` Rules 1 & 9):** Every new cache MUST have an explicit entry/byte ceiling and O(1) eviction.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`):** Pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.

## Prior Decisions

- `internal/mcp/rationale_cache.go` + `internal/wsrationale/source.go`: "CommitSource caches immutable commits by OID with HEAD-move guard (`selectPathCommits`) and `>scanCap+1` bail." — bearing: supports
- `internal/mcp/fs_gitignore.go:283-284`: "Read each `.gitignore` scope at most once per action while enforcing per-action protection and byte/file budgets." — bearing: constrains
- 955f90ce22ef (2026-12-17, commit): "An incomplete global window or a missing selected OID cannot establish path history. Decline the entire join and preserve bounded Git fallback while the context is live." — bearing: constrains
- 261215-bug-sweep13-rationale-cache-deadline-and-repo-cap (2026-12-15, commit): "Preserved Truncated/Omitted reporting (including truncatedAt > 0 in queryScan) and exact BM25 scoring/tie-breaking." — bearing: constrains
- 261215-bug-sweep13-r4-cancellable-flush-and-direct-stale-admission (2026-12-15, Decisions): "Nonblocking & cancellable foreground flush contract" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names mcp/fs_gitignore.go, server_fs.go, server_inventory.go, textreader/textreader.go, execjob/hosted_ring_search.go, wsdashboard/audit_query.go, and wsrationale/ under agents-plugin-tool/internal/; cmd/ws-mcp/dashboard.go and proxy.go for daemon corpus injection |
| scope.surface | cross-module | Shared regexp caching spans mcp, textreader, execjob; corpus caching spans mcp and wsrationale |
| scope.new_public_symbol | yes | (6880) adds internal regexcache.Compile and testable constructor, wsrationale.NewCorpusCache/Clear, and Options.CorpusCache; no wire symbol |
| scope.new_type_contract | yes | (6880)-(6882) specify process-local cache ownership, optional corpus injection, immutable regex sharing, and strict hit validation |
| scope.test_surface | existing | internal/mcp/fs_gitignore_test.go, internal/wsrationale/rationale_test.go, internal/wsrationale/deadline_test.go, internal/wsdashboard/audit_spans_test.go and audit_routes_test.go under agents-plugin-tool/; Phase 1 also requests new coverage |
| complexity.reuse_points | confirmed | fsPathPattern, readIgnoreInput, wsstate.SameFileMetadata, CommitSource, and seamMatcher already exist |
| complexity.side_effect_risk | moderate | Shared mutable cache state requires synchronization, eviction, and per-action protection/budget enforcement |
| risk.correctness | high | Ignore precedence, leftmost match spans, corpus freshness, and exact BM25 scores must remain identical |
| risk.fit | moderate | Cross-package owners and single-program matcher integration are specified in (6880)-(6882); exact parity remains to be verified |
| risk.test | high | Concurrent matching, replacement identity, cancellation, and cache invalidation need regression coverage |
| risk.security_or_contract | high | Ignore cache hits must retain DeniesName, opened-file checks, and action budgets; T0 requires unchanged caller behavior |

## Phases

### Phase 1: Hoist `fsIgnored`, Cache Compiled Regexps & `.gitignore`, Dedup `audit_query`, and Cache `wsrationale` BM25

1. **Hoist `fsIgnored` and cache parsed `.gitignore` rules (`agents-plugin-tool/internal/mcp/fs_gitignore.go`, `server_fs.go`):**
   - Group ignore matching by scope with single `Rel` + `ToSlash` per scope, dir-only fast check, and basename fast path, plus bounded file-identity-validated `.gitignore` rule parse caching preserving all `readIgnoreInput` caps/protection per `(6872)`.
2. **Bounded compiled `*regexp.Regexp` LRU cache and static hoisting (`agents-plugin-tool/internal/mcp/`, `internal/textreader/`, `internal/execjob/`):**
   - Introduce a bounded thread-safe compiled-regexp LRU keyed by post-transform pattern string across `fs.grep`, `fsPathPattern`, `textreader.Grep`, `execjob`, and `server_exec_hosted`, leaving compile errors uncached, and hoist `server_inventory.go:758-762` static patterns per `(6873)`.
3. **Deduplicate `audit_query` compile (`agents-plugin-tool/internal/wsdashboard/audit_query.go`):**
   - Reuse the single `syntax.Parse` + `syntax.Compile` program instead of calling `regexp.Compile` redundantly per `(6874)`.
4. **Bounded `wsrationale` corpus + BM25 cache (`agents-plugin-tool/internal/wsrationale/`, `internal/mcp/`):**
   - Add a bounded corpus/BM25 LRU with candidate index (root, scanSince, effective sinceUnix, scanPathspecs, scanCap) and acquired rawCommit/truncation/completeness plus exact ticket-content hit validation per (6875)=a and (6882). Resolve the effective boundary once consistently; no new HEAD subprocess. Preserve exact IDF/result parity and live ticket freshness.
   - Apply cache placement/lifecycle (6880), exact single-program first-match/error parity (6881), and protected current-content/actual-source hit validation (6882). Test daemon-shared versus standalone-owned cache cleanup, nil-cache fallback, same-inode/size/mtime-preserving ticket and ignore edits, source completeness/shallow-history changes at unchanged HEAD, and cancellation/read-error parity. Audit span tests cover empty input/matches, terminal anchors, a|aa / aa|a branch order, greedy/lazy quantifiers, captures, Unicode, invalid UTF-8, and existing seam behavior.
5. **Tests, benchmarks, and verification:**
   - Add unit + `-race` tests proving:
     - `fsIgnored` parity across nested scopes, negated rules, dir-only rules, basename rules, and outside-scope paths, plus `.gitignore` replacement invalidation and `DeniesName`/cap enforcement.
     - Regexp LRU hit/eviction, concurrent `-race` matching, exact compile-error preservation, and `(?i)` / `QuoteMeta` key separation.
     - `audit_query` exact search parity before/after removing redundant `regexp.Compile`.
     - `wsrationale` BM25 cache hits across differing `assemblePage` filters (`kinds`/`stems`/`paths`/`before`/`limit`), immediate invalidation on acquired commit-corpus change (including HEAD movement), effective sinceUnix change, source/shallow completeness change, working-tree ticket edit/create/delete, or scanCap change, and exact score parity vs uncached execution.
   - Add before/after alloc benchmarks for `fsIgnored`, `fsPathPattern`/`fs.grep` compile, `audit_query`, and `wsrationale.Query`.
   - Run `go vet ./...`, `GOOS=windows go vet ./...`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, and `go test -race ./internal/wsrationale ./internal/textreader ./internal/execjob` and `go test -race ./internal/wsdashboard -run AuditQuery` plus targeted `go test -race ./internal/mcp -run 'TestFS|TestGitignore|TestRationale|TestHostedExecTail|TestInventory'` from `agents-plugin-tool/`.

5. **Sage review implementation safeguards:**
   - Add daemon CorpusCache construction/injection at cmd/ws-mcp/dashboard.go and cmd/ws-mcp/proxy.go alongside the existing rationale manager; include cmd/ws-mcp in phase scope and focused compile/lifecycle verification. Keep standalone lazy ownership and Close cleanup from (6880).
   - Preserve outside-scope containment before basename rules, first-appearance scope ordering for cross-scope negation, and copy-on-return of cached rule slices before initialIgnore appends. Skip ToSlash or use equivalent containment without dropping the nested-scope boundary; failed protected reads never return cached rules.
   - Compile the single syntax.Prog before newSeamMatcher so malformed-pattern errors preserve original order; first-match scanning resets text and sentinel context on every return. Actual audit tests are audit_spans_test.go and audit_routes_test.go, not audit_query_test.go.
   - The shared regex cache covers final post-transform regexp compilation at fsPathPattern; keep glob translation and fsPathPatternMaxDepth unchanged in this ticket. Preserve equivalent ctx.Err checkpoints on corpus-cache hits, including synthetic countdown-context tests in deadline_test.go.

### Result (26f45b69f6) - 2026-12-23

The shared regexp LRU serves the final transformed expressions in MCP, textreader and execjob. Namespace patterns compile once. Ignore matching reuses relative paths by scope, and the parser cache requires protected reads, opened-file metadata and identical bytes before reuse. The audit matcher uses a single syntax program for ordinary first-match and highlight scans, retaining the separate seam memo.

The corpus LRU validates acquired commits, truncation and current ticket bytes before reusing built records and optional BM25 statistics. Default limits are 4 entries and 256 MiB of accounted data, with oversize bypass and no startup preload. Each returned page gets its own mutable slices. Git receives the resolved boundary as one raw date with an explicit +0000 offset because bare timestamps can be misinterpreted for early or future dates. The proxy and hosted CLI both receive the daemon-owned cache. Standalone servers clear their own lazy cache on Close.

T0 in both directions against 48bccb4f2d. The same MCP handler reads the same arguments (`internal/mcp/server_dispatch_git_worktree.go:144-199` on base, 144-204 here). Base `internal/mcp/fs_gitignore.go:306-351` and `internal/wsrationale/tickets.go:71-109` read files directly. The new protected read and live ticket enumeration still run before reuse (`fs_gitignore.go:362-407`, `tickets.go:82-116`, `rationale.go:377-410,453-465`). Neither version writes derived cache data to disk. Reopening rebuilds from the same files and commit sources. No wire, hello, schema or persistent store changes.

#### Verification

Native `go vet ./...` (18.816s) and `GOOS=windows go vet ./...` (27.982s) passed. TestTestwaitRatchet (1.83s, 4639 files, 979 existing exceptions) and TestWindowsTestStaticGuards (2.10s) passed. Zero new wait exceptions and zero warnings.

Race runs passed with 2520 tests and subtests across 976 top-level tests, plus 6 subtest skips. Unchanged inputs retained prior passing results.

| Package and scope | Passed | Skipped | Seconds |
|---|---:|---:|---:|
| regexcache | 12 | 0 | 1.689 |
| textreader | 4 | 0 | 1.405 |
| execjob | 1178 | 5 | 175.653 |
| wsrationale | 352 | 0 | 28.296 |
| mcp FS, Gitignore, Rationale, HostedExecTail, Inventory and NamespaceTermsSubstitution | 498 | 1 | 163.658 |
| wsdashboard AuditQuery, Search, ArchiveSearch, Seam, Span, StoredTrunc, EventSpan and EventMatch | 433 | 0 | 145.205 |
| cmd/ws-mcp proxy and hosted CLI lifecycle | 19 | 0 | 4.539 |
| wsrationalecache path and merge parity, fallback and timestamp coverage | 24 | 0 | 9.854 |

The parallel MCP rerun failed once at `rationale_query_test.go:778` before the mock runner observed the 80 ms deadline (1.14s elapsed in the test). The same candidate passed three isolated repetitions (4.196s) and the complete selector with `-parallel=1` at the unchanged budget. Skips were the Windows-only path case, missing tree and b2sum executables (four cases), and one shell-only pipeline.

Matched allocations on darwin/arm64 (M3 Max), medians of three 30-iteration runs of `go test -vet=off -run '^$' -bench '^BenchmarkChurn' -benchmem -benchtime=30x -count=3 ./internal/mcp ./internal/wsdashboard ./internal/wsrationale`. A Go overlay restored 48bccb4f2d sources and used a no-op cache option for the base, with the same fixtures on both sides. All 12 passed on both sides, including the separate audit rerun after the repair. Values are fixture evidence only. No Windows live-daemon heap, latency or file-activity trace was collected.

| Case | ns/op before → after | B/op before → after | allocs/op before → after |
|---|---|---|---|
| FS ignore matching | 1068365 → 93701 | 31360 → 560 | 1176 → 21 |
| Protected ignore reads | 1170981 → 41604 | 1496211 → 24115 | 15476 → 95 |
| FS path pattern | 19231 → 1421 | 47960 → 840 | 445 → 30 |
| FS basename pattern | 9569 → 1403 | 19512 → 736 | 239 → 37 |
| Grep glob matcher | 25401 → 1512 | 29808 → 624 | 321 → 29 |
| Grep transforms with walk | 901758 → 816501 | 201081 → 193417 | 2427 → 2367 |
| Audit regex compile | 4760 → 2238 | 9056 → 4680 | 74 → 39 |
| Audit folded literal compile | 3811 → 1833 | 7504 → 3944 | 44 → 25 |
| Audit scan | 1879697 → 2030293 | 2640 → 2496 | 18 → 9 |
| Audit anchored miss, 256 KiB | 29.17 → 40.27 | 0 → 0 | 0 → 0 |
| Rationale uncached | 9313022 → 8680057 | 7251376 → 7250420 | 59161 → 59023 |
| Rationale warm | 8961221 → 3628690 | 7255374 → 3915162 | 59161 → 24967 |

The anchored miss took 2024669 ns/op at 26f45b69f6. Repair d458c6de32 restored early rejection. The unanchored scan used half the allocations and took 8% longer in the final sample.

#### Review

Full four-lens large review covered `48bccb4f2d1ee21a699ad67e0865c12a28fc3eab..d458c6de32be8399b98f62174b93fd1e1d92dd01`. Round 1 covered the complete diff through 26f45b69f6. Round 2 reviewed repairs 2bc9e7b6c1 and d458c6de32 through the final candidate and cleared the anchored-search finding. Independent read-only receipts were recorded. No Critical or Important findings remain.

Reviewers in correctness, fit, test and performance order were id:unsafeantiquelyskimmedparmesan, id:fridaysubstancebladekitten, id:rebirthunjustlymaternitysly, id:electablemossydaintyequivocal (Round 1) and id:judomustardembargoepidural, id:throwawaysteedcorralsecluding, id:borrowinghandfulswizzletwine, id:repaintcharmmakersaddling (Round 2). The two cache assertions now check the actual substring pointer and independently warmed source variants. Minor cleanup remains in wsrationale for unused helpers, a slice equality helper and shorthand raw-date comments.
