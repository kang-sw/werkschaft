---
title: "wsdoc ticketRefCache 루트별 엔트리·바이트·유휴 상한 및 소멸 파일 정리 추가"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2d0ba83086b9a904
sage-review-completeness-reviewed: 2d0ba83086b9a904
promoted: 2026-12-26
completed: 2026-12-26
---

# Bound wsdoc ticketRefCache by Entries, Bytes, and Idle TTL with Stale-Path Pruning

## Background

During Home Mac Canary #89 diagnosis (2026-12-26), the pprof heap diff showed `loadTicketMapRef` retaining +15.2 MiB (+100,843 objects).

Grounded code facts:

- `agents-plugin-tool/internal/wsdoc/tickets_map.go:28-31` sets `ticketMapRootCap = 4` (root count only); `tickets_map.go:206-211` defines the process-global `ticketRefCache { sync.Mutex; files map[string]ticketCacheEntry }`, keyed by absolute path.
- Each `ticketCacheEntry` (`tickets_cache.go:33-40`) retains `size`, `modTime`, full `TicketInfo` (`tickets.go:98-119`), and `doc *ticketDoc` including `Terms map[string]*termStat` (`tickets_map_text.go:27-35`).
- `loadTicketMapRef` (`tickets_map.go:463-518`; sole production caller `loadTicketMap` at `:408`) probes `.done` then `.dropped` via `lstatTicketFile` (`:470-481`), revalidates non-symlinks by size+mtime (`:482-489`), and inserts entries whose mtime is older than `ticketCacheRacyWindow` (2s, `tickets_cache.go:14-19`; age read via `time.Since` at `:508`) at `:508-512`.
- Missing lstat paths at `:472-477` simply skip without removing stale cached entries from `ticketRefCache.files`, and `evictTicketMapRoots` (`:315-355`, prefix sweep of `ticketRefCache.files` at `:347-353`) only removes entries when an entire root is evicted under the 4-root cap. Within an active root, closed-ref cache entries grow without entry cap, byte cap, idle TTL, or stale-file pruning, violating `ai-docs/manuals/performance.md` Rule 1 (bounded caches) and Rule 9 (no O(N) full-collection rescans for cap/expiry checks).

## Decisions

- **(9170) [announced, performance.md Rule 1 + Rule 9]:** Bound `ticketRefCache` by both entry count and estimated retained bytes plus idle TTL eviction, using O(1) tracked accounting and LRU/expiry metadata with bounded eviction work (no O(N) full-map scans or sorts on hot lookup/insert).
- **(9171) [technical, auto-confirmed under `pref.ticket-settlement-autonomy`; binding scope settled by (9174)]:** Choose concrete per-root and/or process-global bounds (e.g. per-root entry cap 256 / process cap 512, estimated retained-byte cap 8 MiB per root / 16 MiB process-wide, idle TTL 15 min, with explicit heap-retention byte estimation covering `TicketInfo` strings/slices and `ticketDoc.Terms` rather than raw `stat.Size()` alone, and avoiding source-buffer substring pinning via `strings.Clone` where parsed strings slice raw file buffers). *Rejected:* bounding only by stat.Size() (undercounts parsed `TicketInfo`/`Terms` heap residency) or only by root count (leaves active roots unbounded).
- **(9172) [technical, auto-confirmed under `pref.ticket-settlement-autonomy`]:** Delete stale cache entries explicitly when `loadTicketMapRef` observes `os.ErrNotExist` / non-regular path on lstat (or symlink transition), without ever modifying or deleting durable ticket files on disk; preserve the existing 2s `ticketCacheRacyWindow` non-memoization guard and symlink no-cache behavior.
- **(9174) [technical, auto-confirmed from design review]:** Binding scope for (9171): one process-global LRU across all roots with entry cap 512, estimated retained-byte cap 16 MiB, and idle TTL 15 min; no separate per-root caps, because `ticketMapRootCap = 4` already bounds root count and any per-root cap of 256 entries / 8 MiB could never bind under the global cap (4 x 256 = 1024 > 512; 4 x 8 MiB = 32 MiB > 16 MiB). Root eviction still drops that root's entries and must update the global accounting. *Rejected:* per-root caps alongside the global cap (the per-root cap never binds) or per-root caps alone (worst-case residency becomes 4x the per-root cap).
- **(9175) [technical, auto-confirmed from design review]:** Every eviction path (cap, byte, idle TTL, stale-path delete) fails open: an evicted or deleted entry only causes a later re-read and re-parse from disk, never an error or a dangling result. The only diagnostic surface is the internal cache stats (entries, estimated bytes, evictions by cause). Check that `TestTicketMapTouchBudget` (`tickets_map_touch_test.go:100`) still holds its read/lstat budgets under the new caps; its fixtures are far below 512 entries.
- **(9173) [announced, `release-compatibility.md`]:** Compatibility tier T0 (transparent) — purely internal in-memory cache residency fix; `GET /s/<rid>/tickets/graph` JSON (`TicketMapResult`), MCP schemas, and on-disk ticket files are unchanged.

## Constraints

- Manuals: `ai-docs/manuals/performance.md` (Rule 1 bounded caches, Rule 9 O(1)/bounded eviction, Measuring section), `ai-docs/manuals/release-compatibility.md` (T0), and `ai-docs/manuals/testing.md` (unified test waits — inject a fake clock for idle TTL tests; no raw sleeps).
- Preserve thread-safety under concurrent `loadTicketMap` / `evictTicketMapRoots` calls (`go test -race -run '^TestTicketMap'` and `'^TestTicketCache'`).
- Never delete or mutate durable ticket files on disk.
- Root eviction (`evictTicketMapRoots`) must keep dropping all closed-ref entries under an evicted root and keep the new accounting (entries, estimated bytes, LRU/expiry metadata) consistent with that removal.
- Test helpers that touch `ticketRefCache` directly must move with the new shape: reset at `internal/wsdoc/tickets_map_test.go:41-43` (`ticketRefCache.files = map[string]ticketCacheEntry{}`) and inspection at `internal/wsdoc/tickets_map_evict_test.go:36-42`.
- Precedent: `agents-plugin-tool/internal/wsdoc/tickets_cache.go:93`, `:220`, and `TestTicketCacheEvictionMetadataBounded` (`tickets_cache_test.go:130`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 59bde59ba4 (2026-11-20, commit): "Root LRU eviction strips docs from ticketCache entries and drops ticketRefCache entries under the evicted root; parsed TicketInfo stays." — bearing: constrains
- 469a78ebd3 (2026-11-20, commit): "fix(wsdoc): ticket map root eviction swaps doc-free cache maps instead of writing shared ones" — bearing: constrains
- dcf9c5b7e8 (2026-11-22, commit): "scanStatusEntries now skips a listed file whose read returns ErrNotExist and returns a vanished flag; loadTicketMapRef treats a lstat..." — bearing: constrains
- ae3e2a02f0 (2026-12-13, commit): "Repeated eviction across 1000 directories now bounds every directory-indexed cache map at 12 entries." — bearing: supports
- 261212-bug-daemon-resident-memory-watchers-and-lead-parking (2026-12-12, Decisions; dropped): "(3616)=a. Split daemon performance remediation into three independent, non-overlapping parallel tickets across disjoint packages" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsdoc/tickets_map.go plus optional sibling accounting file and tests tickets_map_test.go, tickets_map_evict_test.go, new cache tests |
| scope.surface | internal | ticketRefCache and loadTicketMapRef are unexported; sole production caller loadTicketMap at tickets_map.go:408 |
| scope.new_public_symbol | no | only unexported cache stats/clock seam inside package wsdoc |
| scope.new_type_contract | no | TicketMapResult JSON and MCP schemas unchanged per (9173) |
| scope.test_surface | existing | TestTicketMap* and TestTicketCache* in internal/wsdoc; new cap/TTL/stale tests extend the same files or a sibling _test.go |
| complexity.reuse_points | confirmed | ticketCache dir bound at tickets_cache.go:93 and :220; TestTicketCacheEvictionMetadataBounded at tickets_cache_test.go:130 |
| complexity.side_effect_risk | moderate | shared process-global cache under concurrent loadTicketMap and evictTicketMapRoots; eviction changes reload counts asserted by TestTicketMapTouchBudget |
| risk.correctness | moderate | stale-entry deletion and LRU/TTL must preserve racy-window and symlink no-cache semantics and memo stability flags |
| risk.fit | low | follows existing bounded ticketCache pattern in the same package |
| risk.test | moderate | fake clock seam needed for idle TTL; race tests on shared global cache |
| risk.security_or_contract | low | in-memory only; never touches durable ticket files; T0 per (9173) |

## Phases

### Phase 1: Add bounded residency, idle eviction, stale-path pruning, and tests to ticketRefCache

Implement O(1)-tracked entry cap, estimated retained-byte cap, idle TTL (injectable clock seam), LRU eviction, and explicit stale-path deletion on vanished/symlinked refs in `ticketRefCache` (`internal/wsdoc/tickets_map.go` and a sibling helper/accounting file if cleanest).

Ensure parsed cached strings do not retain oversized backing buffers and byte estimation accounts for `TicketInfo` plus `ticketDoc.Terms`, not raw stat.Size() alone. Expose internal/testable cache stats (entries, estimated bytes, evictions) for verification and before/after measurement per `performance.md`.

Verification:

- Unit tests (with a fake clock and no raw sleep): entry-cap eviction plus reload after eviction; byte-cap eviction; idle-TTL eviction; stale-path removal on a vanished/moved closed ticket; symlink/racy-window non-memoization preserved; and metadata maps staying bounded after eviction (parallel to `TestTicketCacheEvictionMetadataBounded`).
- Existing suites remain green: `go test -race -run '^TestTicketMap|^TestTicketCache' ./internal/wsdoc/...`, including `TestTicketMapTouchBudget` read/lstat budgets per (9175).
- A unit test shows an evicted or stale-deleted entry reloads from disk on the next build with the same `TicketMapResult` (fail-open per (9175)).
- Record before/after measurement on a representative large closed-ticket history (resident entries, estimated bytes, evictions, and lookup latency) in `### Result` per `performance.md`.

### Result (5c349727bc) - 2026-12-26

Landed on `impl/develop/axis-goes-uncut`: 6b652eec50 (bounded cache + stale pruning), 460b37e417 (review repair: cyclic-scan admission control), 5c349727bc ((8324) byte cap).

- `ticketRefCache` (`internal/wsdoc/tickets_map_refcache.go`) is one process-global LRU: entry cap 512, estimated retained-byte cap 48 MiB, idle TTL 15 min. It uses O(1) counters and amortized back-of-list eviction, and keeps a single generation-fenced idle sweep (`ticketRefCacheAfterFunc`), so an idle daemon releases the cache without another build. `ticketRefCacheNow` is the fake-clock seam. Root eviction (`dropPrefix`) walks at most 512 entries, and only on root eviction.
- Build-epoch admission (`beginBuild` per `loadTicketMap` ref pass): a store never evicts an item the current build already used. It declines the new entry instead, so the same-order ref scan of an oversized board keeps a stable cached subset (hit rate about cap/working-set) instead of 0%.
- (9172): `loadTicketMapRef` drops the cached entry on lstat `ErrNotExist`, a directory, a symlink, a read `ErrNotExist`, and a reread that is not recached (racy window). The symlink/racy no-cache semantics and the `!symlink` gate are unchanged (parity with `tickets_cache.go`). Ticket files are never touched.
- `estimateTicketRefBytes` covers TicketInfo strings and collections, plus ticketDoc Headings/Mentions/Preview, Terms map slots (256-slot prealloc floor) and slab chunks. Parsed strings were already detached by `strings.Clone` upstream (`detachTicketInfo`, `buildTicketDoc`).
- Internal stats: entries, estimated bytes, evictions by cause (entries/bytes/idle/stale/root), and declined admissions. T0 per (9173): no payload, MCP or on-disk change.
- (8324) byte cap 16 -> 48 MiB, recalibrating the auto-confirmed (9174); entry cap and TTL unchanged; compacting closed-ref Terms is deferred to a Home Discuss follow-up chore.

Verification:

- `go vet ./internal/wsdoc`: ok (0 warnings).
- `go test -race -count=1 -run '^(TestTicketRefCache|TestTicketMap|TestTicketCache)' ./internal/wsdoc` at 5c349727bc: ok, 69 tests, 0 races. This includes `TestTicketMapTouchBudget` and new tests for entry cap, byte cap, estimate, idle TTL and sweep, early-sweep re-arm, concurrency, cyclic-scan subset, vanished/moved refs, path turned directory, racy rewrite and symlink, fail-open reload (byte-identical JSON), root-eviction accounting, and the two-root working set.
- Review: full four-lens `:large` round 1 over 63bd61e68c..6b652eec50. Performance raised 1 Important (cyclic-scan 0% hit cliff), fixed in 460b37e417. Round 2 (correctness and performance `:large`) over 6b652eec50..5c349727bc: clean.

Measurement (temporary harness; heap retained by the ref cache after GC, and warm build = rebuild with the memo dropped; Home Mac):

| shape | before 63bd61e68c | after 6b652eec50 (16 MiB, plain LRU) | after 5c349727bc (48 MiB + admission) |
|---|---|---|---|
| synthetic 2000 closed refs, 1 root | 2000 entries, 116.0 MiB, warm 85 ms | 305 entries, 17.7 MiB (est 16.0), warm 316-371 ms | 512 entries, 29.7 MiB (est 26.8), 0 evictions / 8928 declined, warm 270 ms |
| synthetic 300 refs x 4 roots | 1200 entries, 69.6 MiB, warm 11 ms | 305 entries, 17.7 MiB, warm 47 ms | 512 entries, 29.7 MiB, warm 48 ms (cross-root eviction, accepted) |
| real devenv board (144 refs) | 13.5 MiB, warm 11.4 ms | 13.6 MiB (est 13.6), warm 11.1-11.8 ms | 13.6 MiB (est 13.6), warm 11.7 ms, 0 evictions |

A real closed ref estimates about 95 KiB (Terms dominates). Two devenv worktree roots (2 x 13.6 MiB) now stay resident; `TestTicketMapRefCacheTwoRootWorkingSetStaysResident` pins zero rereads for 2 x 144 term-rich refs (over 16 MiB estimated).
